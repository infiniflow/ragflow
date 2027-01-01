//
//  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
//
//  Licensed under the Apache License, Version 2.0 (the "License");
//  you may not use this file except in compliance with the License.
//  You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
//  Unless required by applicable law or agreed to in writing, software
//  distributed under the License is distributed on an "AS IS" BASIS,
//  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
//  See the License for the specific language governing permissions and
//  limitations under the License.
//

// Package tree implements the "tree" variant of KnowledgeCompiler: a
// recursive abstractive summarization tree (RAPTOR). It builds a clustering of
// chunk embeddings and summarizes each cluster with the LLM, recursing upward
// until a single root summary remains.
//
// Clustering uses a single method, watershed (raptor.go::watershed): a 1D
// watershed over the document-ordered embeddings. The granularity of each
// level's clustering is controlled by the "tree_order" integer parameter
// (raptor.go::resolveTreeOrder) — the branching factor of the RAPTOR tree
// (the B+ tree "order"): the average chunk count per level-0 cluster. It
// defaults to DefaultTreeOrder.
package tree

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"go.uber.org/zap"

	rfcommon "ragflow/internal/common"
	"ragflow/internal/ingestion/component/knowledge_compiler/common"
	"ragflow/internal/tokenizer"
)

// Run executes the tree variant.
func Run(ctx context.Context, deps common.Deps, param common.Param, inputs common.Inputs) (common.Outputs, error) {
	if deps.Embed == nil {
		return common.Outputs{}, fmt.Errorf("tree: embedder required")
	}
	if deps.Chat == nil {
		return common.Outputs{}, fmt.Errorf("tree: chat model required")
	}
	docID := common.FirstNonEmpty(inputs.DocID, deps.DatasetID)
	if docID == "" {
		docID = "unknown"
	}
	llmID := common.FirstNonEmpty(param.LLMID, inputs.LLMID)
	tenantID := deps.TenantID

	treeOrder := resolveTreeOrder(param)
	taskPrompt := resolveRaptorPrompt(param)

	// Build leaf summary products (one per cluster) and recursively summarize up,
	// collecting every node into a plain slice. The component merges these into
	// the upstream chunk stream. buildTree reads the texts, ids, and embeddings
	// directly from the source chunks.
	var products []common.Product
	var claimsByChunk map[string][]Claim
	if err := buildTree(ctx, deps, llmID, tenantID, docID, inputs.Chunks, treeOrder, taskPrompt, param, &products, &claimsByChunk); err != nil {
		return common.Outputs{}, err
	}

	deps.Progress.Sub(2, 5).Report(ctx, 1)
	// Rename duplicate summary titles whose descriptions differ, BEFORE the
	// graph projection: titles are
	// the entity names and the relation endpoints, so two nodes sharing a
	// title would render as one ambiguous node. Best-effort — a rewrite
	// failure must not cost us the tree.
	rewriteDuplicateTreeNames(ctx, deps, llmID, products)
	deps.Progress.Sub(3, 5).Report(ctx, 1)

	// Project the RAPTOR tree onto the {entities, relations} structure-graph
	// shape and persist it as entity/relation rows
	// plus per-row entity/relation rows (knowledge_graph_kwd="entity"|
	// "relation"), so the
	// document-structure /structure/graph endpoint can serve the tree. A failure
	// here must not abort the whole tree compile — the summary nodes are already
	// valid on their own — so it is best-effort and surfaced as a log.
	if graphProds, err := buildTreeGraph(ctx, deps, docID, products); err != nil {
		rfcommon.Warn("tree: graph projection failed, continuing", zap.Error(err))
	} else {
		products = append(products, graphProds...)
	}

	// Claims become their own searchable rows so global KNN can hit them
	// directly instead of only reaching them through beam descent. Also
	// best-effort: a failure here must not cost us the tree.
	if claimProds, err := buildTreeClaimProducts(ctx, deps, docID, claimsByChunk, param.TemplateID); err != nil {
		rfcommon.Warn("tree: claim rows failed, continuing", zap.Error(err))
	} else {
		products = append(products, claimProds...)
	}

	out := common.Outputs{
		Products: products,
	}

	return out, nil
}

// resolveTreeOrder reads the watershed "tree_order" parameter (an integer
// branching factor, the B+ tree "order", in [MinTreeOrder, MaxTreeOrder]) from
// the component extra map, defaulting to DefaultTreeOrder when absent or invalid.
func resolveTreeOrder(param common.Param) int {
	raw, ok := param.Extra["tree_order"]
	if !ok {
		return DefaultTreeOrder
	}
	v, ok := rfcommon.ToInt(raw)
	if !ok || v < MinTreeOrder || v > MaxTreeOrder {
		return DefaultTreeOrder
	}
	return v
}

const (
	raptorMaxRetries       = 3
	raptorDefaultMaxToken  = 512
	raptorDefaultMaxErrors = 3
)

// raptorTruncationMarkerRE strips model truncation notices that some LLMs emit
// when a response is cut short.
var raptorTruncationMarkerRE = regexp.MustCompile(
	strings.Repeat("\u00b7", 6) + "\n由于长度的原因，回答被截断了，要继续吗？|For the content length reason, it stopped, continue?",
)

// resolveMaxToken returns the target summary length and the input truncation
// budget. It is a soft output-size guideline, not a provider max_tokens cap.
// It honours an extra["max_token"] override, applying the same 512 floor.
func resolveMaxToken(param common.Param) int {
	if v, ok := param.Extra["max_token"]; ok {
		if n, ok := rfcommon.ToInt(v); ok && n > 0 {
			if n < raptorDefaultMaxToken {
				return raptorDefaultMaxToken
			}
			return n
		}
	}
	return raptorDefaultMaxToken
}

// resolveMaxErrors returns the per-tree error ceiling before RAPTOR aborts. It
// defaults to 3 and skips individual failed clusters below that threshold.
func resolveMaxErrors(param common.Param) int {
	if v, ok := param.Extra["max_errors"]; ok {
		if n, ok := rfcommon.ToInt(v); ok && n > 0 {
			return n
		}
	}
	return raptorDefaultMaxErrors
}

// buildTree summarizes each cluster (level 0) and recurses upward: each parent
// node is the LLM summary of its child cluster's texts. The root is a single
// "tree" product with a stable id. Every node is appended to products (a
// caller-owned slice), and only the deepest-level summaries are retained for the
// root synthesis. buildTree reads the source texts, ids, and embeddings directly
// from the passed chunks; when the embeddings are missing or incomplete, it
// embeds the texts itself. Every summary node is embedded here too, so the caller
// never calls the embedder directly. treeOrder drives both the top-level
// clustering (performed inside buildTree via watershed) and the recursive
// sub-clustering, so the same method is used at every level of the tree.
//
// claimOut, when non-nil, receives the extracted claims keyed by chunk id so the
// caller can persist them as their own rows (see buildTreeClaimProducts). It is
// an out-param rather than a return value so buildTree keeps a single error
// return for its existing callers.
func buildTree(ctx context.Context, deps common.Deps, llmID, tenantID, docID string, chunks []common.Chunk, treeOrder int, taskPrompt string, param common.Param, products *[]common.Product, claimOut *map[string][]Claim) error {
	maxToken := resolveMaxToken(param)
	maxErrors := resolveMaxErrors(param)
	var errorCount atomic.Int64
	texts := chunkTexts(chunks)
	if len(texts) == 0 {
		return nil
	}
	chunkIDs := chunkIDsOf(chunks)
	// Reuse the embeddings already carried on the source chunks when they are
	// complete; only re-embed the texts as a fallback (e.g. the caller has not
	// pre-embedded, or some rows lack a vector).
	embeddings := chunkVectors(chunks)
	if !embeddingsReady(embeddings, len(texts)) {
		vectors, err := deps.Embed.Encode(ctx, texts)
		if err != nil {
			return err
		}
		embeddings = toFloat64Matrix(vectors)
	}
	deps.Progress.Sub(0, 5).Report(ctx, 1)
	// Extract claims before clustering so each cluster can be summarised from
	// its members' claims instead of their truncated raw text. Claims are far
	// more compact than the source, so the per-chunk truncation in
	// buildClusterContent no longer discards content, and the abstraction is
	// guaranteed to agree with the claims attached to the same cluster.
	//
	// The gate mode comes from the template config; the extraction toggle and the
	// template-declared extraction contract come from the template's raptor
	// section.
	var claimsByChunk map[string][]Claim
	if resolveExtractClaims(param) {
		claimsByChunk = ExtractClaimsForChunks(ctx, deps, llmID, chunks,
			ParseEvidenceGateMode(param.Extra["evidence_gate_mode"]), resolveClaimPrompt(param))
		if len(claimsByChunk) > 0 {
			rfcommon.Info("tree: extracted claims", zap.Int("chunks_with_claims", len(claimsByChunk)), zap.Int("chunks", len(chunks)))
		}
	}
	deps.Progress.Sub(1, 5).Report(ctx, 1)
	if claimOut != nil {
		*claimOut = claimsByChunk
	}

	// Claim-view clustering vectors: each chunk is represented to the clustering
	// layer by the embedding of its claims + verbatim evidence, not by its
	// raw-text vector. Claims are the chunk's
	// semantics stripped of layout noise, so topic clusters form around what
	// the chunks actually assert. Chunks without claims keep their raw vector,
	// and a claim vector whose dimension disagrees with the chunk vectors is
	// ignored rather than fed into clustering (mixed-model guard).
	if len(claimsByChunk) > 0 {
		digestIDs := make([]string, 0, len(claimsByChunk))
		digests := make([]string, 0, len(claimsByChunk))
		for _, cid := range chunkIDs {
			claims, ok := claimsByChunk[cid]
			if !ok || len(claims) == 0 {
				continue
			}
			digest := ClaimDigest(claims)
			if strings.TrimSpace(digest) == "" {
				continue
			}
			digestIDs = append(digestIDs, cid)
			digests = append(digests, digest)
		}
		if len(digests) > 0 {
			if claimVecs, err := deps.Embed.Encode(ctx, digests); err != nil {
				rfcommon.Warn("tree: claim-view embedding failed, clustering on raw chunk vectors", zap.Error(err))
			} else {
				claimView := make(map[string][]float32, len(digestIDs))
				for i, cid := range digestIDs {
					if i < len(claimVecs) && len(claimVecs[i]) > 0 {
						claimView[cid] = claimVecs[i]
					}
				}
				replaced := 0
				for i, cid := range chunkIDs {
					view, ok := claimView[cid]
					if !ok {
						continue
					}
					if len(embeddings[i]) > 0 && len(view) != len(embeddings[i]) {
						continue // mixed-model guard: never feed mixed dimensions in
					}
					embeddings[i] = toFloat64Slice(view)
					replaced++
				}
				rfcommon.Info("tree: clustered on claim-view embeddings", zap.Int("replaced", replaced), zap.Int("chunks", len(chunkIDs)))
			}
		}
	}

	labels, err := watershed(embeddings, treeOrder)
	if err != nil {
		return err
	}
	n := len(labels)
	// Group point indices by cluster label.
	groups := map[int][]int{}
	for i := 0; i < n; i++ {
		groups[labels[i]] = append(groups[labels[i]], i)
	}

	rootID := common.StableRowID(tenantID, docID, string(common.VariantTree), "root")
	var (
		maxLevel      = -1
		topLevelTexts []string
	)

	type nodeTask struct {
		pointIdxs []int
		parentID  string
		level     int
	}
	type summaryResult struct {
		summary string
		err     error
	}

	currentLevel := make([]nodeTask, 0, len(groups))
	for _, k := range sortedGroupKeys(groups) {
		currentLevel = append(currentLevel, nodeTask{pointIdxs: groups[k], parentID: rootID, level: 0})
	}

	// Process the tree level by level in three phases so LLM summarization runs
	// concurrently on the shared compilerPool while deps.Embed.Encode is NEVER
	// called from inside a runBatches worker (which would risk nested-pool
	// deadlock because Embed.Encode may submit to the same compilerPool).
	for len(currentLevel) > 0 {
		// Phase 1: summarize all clusters at this level concurrently.
		results := make([]summaryResult, len(currentLevel))
		waveCtx, cancelWave := context.WithCancel(ctx)
		var (
			abortMu  sync.Mutex
			abortErr error
		)

		runOne := func(i int) error {
			if err := waveCtx.Err(); err != nil {
				return err
			}
			task := currentLevel[i]
			// Gather the source text for this cluster's points and truncate each
			// text to a per-chunk token budget so the cluster fits the LLM context;
			// the budget is (max_length - max_token) / len(texts).
			//
			// At the bottom level, prefer the members' claims: BuildClaimContent
			// returns "" when a cluster has none, so we fall through to the raw
			// text path. Upper levels keep using raw text — they re-cluster the
			// same original points, so claim-feeding them would only repeat what
			// the level-0 summaries already compressed.
			content := ""
			if task.level == 0 {
				content = BuildClaimContent(texts, chunkIDs, task.pointIdxs, claimsByChunk)
			}
			if content == "" {
				content = buildClusterContent(texts, task.pointIdxs, deps.ModelContextLen, maxToken)
			}
			system := raptorSystemHelper + strings.Replace(taskPrompt, "{cluster_content}", content, 1)
			summary, err := summarizeTexts(waveCtx, deps, llmID, system, raptorTitleInstruction, maxToken)
			if err != nil {
				if cErr := waveCtx.Err(); cErr != nil {
					return cErr
				}
				results[i] = summaryResult{err: err}
				if errorCount.Add(1) >= int64(maxErrors) {
					abortMu.Lock()
					if abortErr == nil {
						abortErr = err
					}
					abortMu.Unlock()
					cancelWave()
					return err
				}
				return nil
			}
			results[i] = summaryResult{summary: summary}
			return nil
		}

		var waveErr error
		if len(currentLevel) == 1 {
			waveErr = runOne(0)
		} else {
			jobs := make([]func() error, len(currentLevel))
			for i := range currentLevel {
				i := i
				jobs[i] = func() error {
					return runOne(i)
				}
			}
			waveErr = runBatches(waveCtx, jobs)
		}
		cancelWave()

		abortMu.Lock()
		aErr := abortErr
		abortMu.Unlock()
		if aErr != nil {
			return fmt.Errorf("tree: aborted after %d summarization errors: %w", maxErrors, aErr)
		}
		if waveErr != nil {
			return waveErr
		}

		// Phase 2: batch-embed all successful summaries on the main goroutine
		// after runBatches has returned and released all compilerPool workers.
		succeededIdxs := make([]int, 0, len(currentLevel))
		summaries := make([]string, 0, len(currentLevel))
		for i, res := range results {
			if res.err != nil {
				rfcommon.Warn("tree: skipping cluster due to summarization error", zap.Error(res.err))
				continue
			}
			succeededIdxs = append(succeededIdxs, i)
			summaries = append(summaries, res.summary)
		}

		var embeddingsBatch [][]float32
		if len(summaries) > 0 {
			var err error
			embeddingsBatch, err = deps.Embed.Encode(ctx, summaries)
			if err != nil {
				return err
			}
			if len(embeddingsBatch) != len(summaries) {
				return fmt.Errorf("tree: embedding count mismatch: got %d vectors for %d summaries", len(embeddingsBatch), len(summaries))
			}
		}

		// Phase 3: assemble products in deterministic order and build nextLevel.
		var nextLevel []nodeTask
		for j, idx := range succeededIdxs {
			task := currentLevel[idx]
			summary := summaries[j]
			vec := embeddingsBatch[j]

			nodeID := common.StableRowID(tenantID, docID, string(common.VariantTree),
				fmt.Sprintf("L%d", task.level), summary)
			*products = append(*products, common.Product{
				ID:       nodeID,
				DocID:    docID,
				TenantID: tenantID,
				Variant:  common.VariantTree,
				Content:  summary,
				Vector:   vec,
				ParentID: task.parentID,
				Meta: map[string]any{
					"title":            titleOf(summary),
					"kind":             "summary",
					"level":            task.level,
					"source_chunk_ids": collectIDs(chunkIDs, task.pointIdxs),
				},
			})
			// Track the deepest-level summaries for the root synthesis: only those
			// are fed to the root, so the root summarises the top of the tree
			// rather than re-summarising every leaf.
			if task.level > maxLevel {
				maxLevel = task.level
				topLevelTexts = topLevelTexts[:0]
			}
			if task.level == maxLevel {
				topLevelTexts = append(topLevelTexts, summary)
			}

			// Recurse: re-cluster this cluster's points and enqueue sub-clusters
			// under this node. The sub-clustering uses the same watershed pass as the
			// top-level (treeOrder is carried through), so every level of the tree is
			// built with the same method. Recursion terminates because the
			// sub-clustering is only re-enqueued when it actually splits the cluster
			// into more than one group (the degenerate single-label guard after the
			// watershed call); once a cluster cannot be split further it stops, and a
			// cluster is always driven down to single-point leaves, so depth is
			// naturally bounded by log_2(len(embeddings)).
			subEmb := make([][]float64, 0, len(task.pointIdxs))
			for _, pi := range task.pointIdxs {
				subEmb = append(subEmb, embeddings[pi])
			}
			subLabels, err := watershed(subEmb, treeOrder)
			if err != nil {
				return err
			}
			subGroups := map[int][]int{}
			for i, li := range subLabels {
				subGroups[li] = append(subGroups[li], task.pointIdxs[i])
			}
			// Only recurse when the sub-cluster was actually split into more than
			// one group. If clustering returns a single label covering every point
			// (the degenerate case — e.g. a corpus whose vectors all share one sign
			// so the watershed never cuts), the subGroups map has exactly one entry
			// equal to task.pointIdxs. Re-enqueuing that same work item at level+1
			// would loop forever with no progress and OOM. A single group means the
			// cluster is already atomic, so stop.
			if len(subGroups) > 1 {
				for _, k := range sortedGroupKeys(subGroups) {
					idxs := subGroups[k]
					if len(idxs) <= 1 {
						continue
					}
					nextLevel = append(nextLevel, nodeTask{pointIdxs: idxs, parentID: nodeID, level: task.level + 1})
				}
			}
		}
		currentLevel = nextLevel
	}

	// Root product ties the tree together. The root summary is the synthesis of
	// the highest-level summaries (the leaves of the upper tree) using the same
	// standard task prompt applied to every cluster — NOT a separate
	// "Synthesize the overall theme" prompt, and NOT the union of all leaf
	// summaries (which would just re-summarize the same text repeatedly).
	if len(topLevelTexts) == 0 {
		// No summaries survived (e.g. every deepest cluster failed while the
		// error budget was not yet exhausted). Return the partial tree without a
		// root node — the Go tree drops the root in this case
		// rather than crashing.
		rfcommon.Warn("tree: no top-level summaries produced, skipping root node")
		return nil
	}
	rootContent := buildClusterContent(topLevelTexts, allIndices(len(topLevelTexts)), deps.ModelContextLen, maxToken)
	rootSummary, err := summarizeTexts(ctx, deps, llmID,
		raptorSystemHelper+strings.Replace(taskPrompt, "{cluster_content}", rootContent, 1),
		raptorTitleInstruction, maxToken)
	if err != nil {
		// A failed root must not abort the whole tree: the legacy
		// implementation drops the root node and returns the rest of the tree.
		rfcommon.Warn("tree: root synthesis failed, skipping root node", zap.Error(err))
		return nil
	}
	embedding, err := deps.Embed.Encode(ctx, []string{rootSummary})
	if err != nil {
		rfcommon.Warn("tree: root embedding failed, skipping root node", zap.Error(err))
		return nil
	}
	if len(embedding) == 0 {
		rfcommon.Warn("tree: root embedding returned no vectors, skipping root node")
		return nil
	}
	*products = append(*products, common.Product{
		ID:       rootID,
		DocID:    docID,
		TenantID: tenantID,
		Variant:  common.VariantTree,
		Content:  rootSummary,
		Vector:   embedding[0],
		ParentID: "",
		Meta:     map[string]any{"title": titleOf(rootSummary), "kind": "root", "level": -1},
	})
	return nil
}

// summarizeTexts asks the LLM for a summary and normalises the response:
//   - retries up to raptorMaxRetries times with linear backoff;
//   - strips a reasoning-model preamble up to the final </think> / </think:6124c78e> tag;
//   - treats a "**ERROR**" marker as a transient failure, retried like any other
//     LLM error;
//   - strips model truncation notices;
//   - trims surrounding whitespace.
//
// systemText is the fully-built system prompt (helper + filled task template) and
// userText is the user turn; the title instruction and soft length guideline are
// passed as the user turn so the model emits a one-line title on the first line
// of the summary. maxToken is deliberately not sent as MaxTokens: the provider
// controls its own output budget, while the prompt guides the target length.
// summarizeBackoff returns the per-attempt backoff unit for summarizeTexts
// retries. A ctx carrying common.WithRetryDelay shortens it so failure-path
// tests need not wait out the real ~1s-per-attempt budget.
func summarizeBackoff(ctx context.Context) time.Duration {
	if d, ok := common.RetryDelayFromCtx(ctx); ok {
		return d
	}
	return time.Second
}

func summarizeTexts(ctx context.Context, deps common.Deps, llmID, systemText, userText string, maxToken int) (string, error) {
	userPrompt := fmt.Sprintf("%s Keep the summary concise and target approximately %d tokens.", userText, maxToken)
	for attempt := 0; attempt < raptorMaxRetries; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return "", ctx.Err()
			case <-time.After(time.Duration(attempt+1) * summarizeBackoff(ctx)):
			}
		}
		req := common.ChatRequest{
			LLMID:           llmID,
			SystemPrompt:    systemText,
			UserPrompt:      userPrompt,
			DisableThinking: true,
		}
		resp, err := deps.Chat.Chat(ctx, req)
		if err != nil {
			continue
		}
		content := resp.Content
		// Strip reasoning preamble up to the final thinking close tag. The
		// else-if keeps the vendor-specific </think:6124c78e> fallback
		// active only when no standard </think> is present, preserving
		// the original control flow.
		if strings.Contains(content, "</think>") {
			content = rfcommon.StripThinkTrailing(content)
		} else if i := strings.LastIndex(content, "</think:6124c78e>"); i >= 0 {
			content = content[i+len("</think:6124c78e>"):]
		}
		// Treat the "**ERROR**" marker as a retryable error.
		if strings.Contains(content, "**ERROR**") {
			continue
		}
		// Strip model truncation notices.
		content = raptorTruncationMarkerRE.ReplaceAllString(content, "")
		return strings.TrimSpace(content), nil
	}
	return "", fmt.Errorf("raptor: summarization failed after %d attempts", raptorMaxRetries)
}

// titleOf returns the first line of a summary completion.
func titleOf(summary string) string {
	if i := strings.IndexByte(summary, '\n'); i >= 0 {
		return summary[:i]
	}
	return summary
}

// buildClusterContent joins the selected texts with a single newline and
// truncates each text to a per-chunk token budget so the whole cluster fits the
// LLM context window; the budget is (modelContextLen - maxToken) / len(idxs),
// clamped to a minimum of one token. The
// token budget uses the cl100k_base encoder (token-level, not character-level).
func buildClusterContent(texts []string, idxs []int, modelContextLen, maxToken int) string {
	if len(idxs) == 0 {
		return ""
	}
	if modelContextLen <= 0 {
		modelContextLen = common.DefaultLLMContextLength
	}
	per := (modelContextLen - maxToken) / len(idxs)
	if per < 1 {
		per = 1
	}
	parts := make([]string, 0, len(idxs))
	for _, i := range idxs {
		parts = append(parts, tokenizer.TrimContentToTokenLimit(texts[i], per))
	}
	return strings.Join(parts, "\n")
}

// allIndices returns [0, 1, ..., n-1] so a whole slice can be fed to
// buildClusterContent without copying.
func allIndices(n int) []int {
	idxs := make([]int, n)
	for i := range idxs {
		idxs[i] = i
	}
	return idxs
}

// sortedGroupKeys returns the sorted integer keys of a cluster label map so
// wave enqueueing and product assembly stay deterministic across runs.
func sortedGroupKeys(groups map[int][]int) []int {
	keys := make([]int, 0, len(groups))
	for k := range groups {
		keys = append(keys, k)
	}
	sort.Ints(keys)
	return keys
}

// chunkTextOf returns the text of a chunk, preferring Text over Content.
func chunkTextOf(c common.Chunk) string {
	return common.FirstNonEmpty(c.Text, c.Content)
}

// chunkHasText reports whether a chunk carries non-blank text. Empty chunks
// contribute nothing to clustering or summarization and are skipped uniformly
// across chunkTexts, chunkIDsOf, and chunkVectors.
func chunkHasText(c common.Chunk) bool {
	return strings.TrimSpace(chunkTextOf(c)) != ""
}

func chunkTexts(chunks []common.Chunk) []string {
	var out []string
	for _, c := range chunks {
		if !chunkHasText(c) {
			continue
		}
		out = append(out, chunkTextOf(c))
	}
	return out
}

// chunkIDsOf returns the id of every non-empty chunk, parallel to chunkTexts.
// When a chunk lacks an id, a synthetic positional id is used so source
// provenance is still recoverable.
func chunkIDsOf(chunks []common.Chunk) []string {
	var out []string
	for i, c := range chunks {
		if !chunkHasText(c) {
			continue
		}
		id := c.ID
		if id == "" {
			id = fmt.Sprintf("chunk-%d", i)
		}
		out = append(out, id)
	}
	return out
}

// chunkVectors returns the pre-computed embedding of every non-empty chunk, in
// document order and parallel to chunkTexts/chunkIDsOf. A chunk without a
// Vector yields a nil entry; buildTree re-embeds the texts when any entry is
// missing so the caller can choose whether to pre-embed.
func chunkVectors(chunks []common.Chunk) [][]float64 {
	out := make([][]float64, 0, len(chunks))
	for _, c := range chunks {
		if !chunkHasText(c) {
			continue
		}
		out = append(out, toFloat64Slice(c.Vector))
	}
	return out
}

// toFloat64Slice converts a float32 vector to float64, returning nil for an
// empty input (so a missing embedding is distinguishable from a zero vector).
func toFloat64Slice(v []float32) []float64 {
	if len(v) == 0 {
		return nil
	}
	out := make([]float64, len(v))
	for i, x := range v {
		out[i] = float64(x)
	}
	return out
}

// embeddingsReady reports whether emb is a complete, usable embedding set for
// n points: exactly n rows, none empty.
func embeddingsReady(emb [][]float64, n int) bool {
	if len(emb) != n {
		return false
	}
	for _, e := range emb {
		if len(e) == 0 {
			return false
		}
	}
	return true
}

// collectIDs returns the chunk ids at the given point indices, de-duplicated
// and in stable order.
func collectIDs(chunkIDs []string, pointIdxs []int) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(pointIdxs))
	for _, pi := range pointIdxs {
		if pi < 0 || pi >= len(chunkIDs) {
			continue
		}
		id := chunkIDs[pi]
		if seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

func toFloat64Matrix(vecs [][]float32) [][]float64 {
	out := make([][]float64, len(vecs))
	for i, v := range vecs {
		row := make([]float64, len(v))
		for j, x := range v {
			row[j] = float64(x)
		}
		out[i] = row
	}
	return out
}

// defaultRaptorPrompt is the summary task template.
const defaultRaptorPrompt = "Please summarize the following paragraphs. Be careful with the numbers, do not make things up. Paragraphs as following:\n      {cluster_content}\nThe above is the content you need to summarize."

// raptorSystemHelper is the leading "You're a helpful assistant.\n\nHelp me with
// the following task.\n\n" wrapper prepended to the task prompt.
const raptorSystemHelper = "You're a helpful assistant.\n\nHelp me with the following task.\n\n"

// raptorTitleInstruction is sent as the user turn so the model also emits a
// one-line title on the first line of the summary.
const raptorTitleInstruction = "Beside the summarization, give a title at the first line of your summarization. Must be in the same language as the paragraphs."

// templateRaptorString reads a string field from the template config's
// "raptor" section (tree.yaml's raptor: block) and returns "" when absent.
func templateRaptorString(param common.Param, key string) string {
	cfg, ok := param.TemplateConfig["raptor"].(map[string]any)
	if !ok {
		return ""
	}
	return strings.TrimSpace(cfgStr(cfg[key]))
}

// templateRaptorBool reads a boolean field from the template config's "raptor"
// section, reporting presence so callers can distinguish unset from false.
func templateRaptorBool(param common.Param, key string) (bool, bool) {
	cfg, ok := param.TemplateConfig["raptor"].(map[string]any)
	if !ok {
		return false, false
	}
	b, ok := cfg[key].(bool)
	return b, ok
}

func cfgStr(v any) string {
	s, _ := v.(string)
	return s
}

// resolveRaptorPrompt returns the summary task template, honouring in order an
// extra["prompt"] caller override, the template's raptor.prompt, and the
// built-in default.
func resolveRaptorPrompt(param common.Param) string {
	if raw, ok := param.Extra["prompt"]; ok {
		if s, ok := raw.(string); ok && strings.TrimSpace(s) != "" {
			return s
		}
	}
	if s := templateRaptorString(param, "prompt"); s != "" {
		return s
	}
	return defaultRaptorPrompt
}

// resolveClaimPrompt returns the claim-extraction system prompt, honouring in
// order an extra["claim_prompt"] caller override and the template's
// raptor.claim_prompt. An empty result means "use the built-in contract" — the
// same None-fallback the template applies.
func resolveClaimPrompt(param common.Param) string {
	if raw, ok := param.Extra["claim_prompt"]; ok {
		if s, ok := raw.(string); ok && strings.TrimSpace(s) != "" {
			return s
		}
	}
	return templateRaptorString(param, "claim_prompt")
}

// resolveExtractClaims reports whether claim harvesting is enabled: claim
// harvesting is on unless the template (or a caller override) turns it off, in
// which case clusters summarise from raw chunk text.
func resolveExtractClaims(param common.Param) bool {
	if raw, ok := param.Extra["extract_claims"]; ok {
		if b, ok := raw.(bool); ok {
			return b
		}
	}
	if b, ok := templateRaptorBool(param, "extract_claims"); ok {
		return b
	}
	return true
}

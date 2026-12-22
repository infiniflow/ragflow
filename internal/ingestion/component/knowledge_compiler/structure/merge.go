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

package structure

import (
	"context"
	"fmt"
	"strings"
	"sync"

	appcommon "ragflow/internal/common"
	"ragflow/internal/ingestion/component/knowledge_compiler/common"
	"ragflow/internal/tokenizer"

	"go.uber.org/zap"
)

// maxWindowUsage is the fraction of the model's limits a single
// DecideBatch sub-call may consume — applied both to the combined
// (input+output) budget (fraction of content_length) and to the output budget
// (fraction of max_output). The reply is an array of per-pair
// {"duplicated","merged"} objects, and each merged object is roughly the size of
// the longer of the two inputs, so the batch is split so the summed estimate
// stays under this cap. 0.2 is deliberately conservative (smaller than the
// default 0.6) so each sub-call stays well inside the window and generation cap
// even for models with tight limits, at the cost of more, smaller sub-calls.
const maxWindowUsage = 0.2

// Merge prompts used by the LLM duplicate judge. The merge is driven by
// the user-supplied prompts; the decision instruction lets us branch on the
// LLM's verdict via GenJSON.
const mergeSystemPrompt = `You are an intelligent data merging assistant.
You will merge two JSON objects representing the same entity: Item A (existing) and Item B (incoming).

Merge strategy:
1. Combine information from both items.
2. If fields conflict, use your best judgment to pick the more detailed or recent-looking value.
3. If one item has a null/missing value and the other has data, keep the data.
4. For list fields, combine unique elements from both.
5. Do not invent new information not present in the inputs.
6. A merge must never lose a specific: keep every number, count, date, duration, name, title and unit that either item states. When the two items assert different values for the same field, keep both values in the merged field instead of discarding one.
7. Only merge items that state the same claim or describe the same entity. Two different claims that happen to share a subject stay separate items.
8. Return the result in the exact JSON format of the input items.`

const mergeUserPrompt = "Item A (existing):\n%s\n\nItem B (incoming):\n%s"

const mergeDecisionInstruction = `First decide whether Item A and Item B refer to the same logical entity (for entities) or the same logical relation (for relations). Use the merge strategy above only if they are the same.

Return ONLY a JSON object with this exact structure (no markdown fences, no commentary):
{
  "duplicated": <true | false>,
  "merged": <merged JSON object using the same keys as the inputs when duplicated=true; otherwise null>
}`

// batchMergeDecisionInstruction mirrors mergeDecisionInstruction but for many
// pairs at once: the model judges every pair in a single round-trip and returns
// an array (wrapped under "pairs") so the consumer can fold an entire batch of
// (existing, incoming) groups without one LLM call per pair.
const batchMergeDecisionInstruction = `You are judging several (Item A, Item B) pairs at once. For each pair decide whether they refer to the same logical entity (for entities) or the same logical relation (for relations), and merge them only if they are the same.

Return ONLY a JSON object with exactly one key "pairs", whose value is a JSON array with one element per pair, in the same order as listed. Each element MUST have this exact structure (no markdown fences, no commentary):
{
  "index": <the integer pair number from the input>,
  "duplicated": <true | false>,
  "merged": <merged JSON object using the same keys as the inputs when duplicated=true; otherwise null>
}`

// mergeJudgeTemperature mirrors gen_conf for merge judging
// (_struct_merge_pair uses temperature 0.0).
var mergeJudgeTemperature = 0.0

// MergeDecision is the variant-level decision a MergeDecider returns for one
// incoming product against its best in-run match.
type MergeDecision int

const (
	// DecisionKeepBoth keeps the incoming product as a new entry.
	DecisionKeepBoth MergeDecision = iota
	// DecisionDropIncoming discards the incoming product (duplicate).
	DecisionDropIncoming
	// DecisionMerge replaces the existing entry with the returned product
	// (identity preserved via the existing id).
	DecisionMerge
)

// MergeDecider decides how to treat an incoming product given its best
// in-run cosine match. When it returns DecisionMerge it also returns the
// merged replacement product; for other decisions the product is ignored.
type MergeDecider interface {
	Decide(ctx context.Context, existing, incoming common.Product, bestScore float64) (MergeDecision, common.Product, error)
}

// CosineDecider drops the incoming product when its best cosine match meets
// (>=) Threshold. It performs no LLM call, so it is safe under the store lock.
type CosineDecider struct{ Threshold float64 }

func (d CosineDecider) Decide(_ context.Context, _, _ common.Product, bestScore float64) (MergeDecision, common.Product, error) {
	if bestScore >= d.Threshold {
		return DecisionDropIncoming, common.Product{}, nil
	}
	return DecisionKeepBoth, common.Product{}, nil
}

// LLMMergeDecider mirrors local-dedup judge (_struct_merge_pair)
// pairs above Threshold are adjudicated by the LLM; on a duplicated verdict
// the merged payload replaces the existing row (re-embedded, provenance
// unioned, id preserved). Entity merges record aliases so relation endpoints
// can be rewritten afterwards (mirrors _struct_local_dedup's entity_aliases).
type LLMMergeDecider struct {
	Chat      common.ChatInvoker
	LLMID     string
	Embed     common.Embedder
	Threshold float64

	// maxBatchTotal caps the estimated combined size (prompt input + JSON reply)
	// of a single DecideBatch sub-call. It guards the model's context window
	// (content_length): a chunk starts a fresh one when adding a pair would push
	// (input+output) past modelContentLength*maxWindowUsage. When 0 the
	// whole batch is sent in one call (historic behavior).
	maxBatchTotal int
	// maxBatchOutput caps the estimated reply (output) size of a single
	// DecideBatch sub-call. It guards the model's generation cap (max_output):
	// each merged reply is roughly the size of the longer of the two inputs in a
	// pair, so the batch is also split so the sum of per-pair output estimates
	// stays within modelMaxOutput*maxWindowUsage. A sub-call must satisfy
	// BOTH this cap and maxBatchTotal.
	maxBatchOutput int

	// submit runs LLM sub-batches off the shared knowledge-compilation pool.
	// When nil each sub-batch runs inline (sequentially). It is injected by the
	// knowledge_compile package so every stage shares one process-wide,
	// vCPU-sized concurrency bound.
	submit func(ctx context.Context, jobs []func() error) error

	// SourceMember and TargetMember are the configured endpoint field names
	// (e.g. from relation_members config) so BuildReplacement and
	// relation rewrites preserve custom endpoint schema fields.
	SourceMember string
	TargetMember string

	mu      sync.Mutex
	aliases map[string]string
}

// NewLLMMergeDecider constructs the decider used by the structure variant.
func NewLLMMergeDecider(chat common.ChatInvoker, llmID string, embed common.Embedder, threshold float64) *LLMMergeDecider {
	return &LLMMergeDecider{Chat: chat, LLMID: llmID, Embed: embed, Threshold: threshold, aliases: map[string]string{}}
}

// SetRelationMembers sets the configured source and target endpoint member
// field names (e.g. from relation_members config) so BuildReplacement and
// relation rewrites preserve custom endpoint schema fields.
func (d *LLMMergeDecider) SetRelationMembers(src, tgt string) {
	d.SourceMember = strings.TrimSpace(src)
	d.TargetMember = strings.TrimSpace(tgt)
}

// SetMaxBatchTokens sets the two token budgets that bound a single DecideBatch
// sub-call, derived from the model's two limits:
//   - modelContentLength: the model's context window (content_length); the
//     effective combined budget is modelContentLength*maxWindowUsage, i.e.
//     a sub-call may not exceed that many tokens of (prompt input + JSON reply).
//   - modelMaxOutput: the model's generation cap (max_output); the effective
//     reply budget is modelMaxOutput*maxWindowUsage.
//
// modelContentLength <= 0 disables both budgets (historic whole-batch behavior);
// modelMaxOutput <= 0 falls back to combined-budget-only batching. splitByTokens
// then keeps every sub-call inside BOTH the combined budget and the output
// budget, so a large candidate set can never overflow the window nor the
// generation cap.
func (d *LLMMergeDecider) SetMaxBatchTokens(modelContentLength, modelMaxOutput int) {
	d.maxBatchOutput = 0
	if modelContentLength <= 0 {
		d.maxBatchTotal = 0
		return
	}
	totalBudget := int(float64(modelContentLength) * maxWindowUsage)
	if totalBudget <= 0 {
		d.maxBatchTotal = 0
		return
	}
	d.maxBatchTotal = totalBudget
	if modelMaxOutput > 0 {
		outputBudget := int(float64(modelMaxOutput) * maxWindowUsage)
		if outputBudget > 0 {
			d.maxBatchOutput = outputBudget
		}
	}
}

// SetSubmitter injects the shared knowledge-compilation pool so DecideBatch can
// run its token-bounded sub-batches concurrently. A nil submitter (the default)
// falls back to running sub-batches sequentially. The submitter must enqueue
// all jobs on a bounded pool, wait for them, and return the first error.
func (d *LLMMergeDecider) SetSubmitter(submit func(ctx context.Context, jobs []func() error) error) {
	d.submit = submit
}

// Decide implements MergeDecider.
func (d *LLMMergeDecider) Decide(ctx context.Context, existing, incoming common.Product, bestScore float64) (MergeDecision, common.Product, error) {
	// Entity names are the graph's endpoint identity.  A type is descriptive
	// metadata, not a second node identity; otherwise relations that only carry
	// endpoint names become ambiguous when the same name is emitted with two
	// different types.
	if sameEntityName(existing, incoming) {
		merged := mergeEntitiesByName(existing, incoming)
		replacement, err := d.BuildReplacement(ctx, existing, incoming, merged)
		if err != nil {
			return DecisionKeepBoth, common.Product{}, err
		}
		return DecisionMerge, replacement, nil
	}
	// An exact (from,type,to) match is the relation's logical identity, even
	// when the two payloads describe the same edge differently. Collapse it
	// deterministically instead of leaving it to the vector/LLM judge: the
	// doc-level row ID hashes the whole payload, so two descriptions of one
	// triple would otherwise become two graph edges.
	if d.sameRelationTriple(existing, incoming) {
		merged := mergeRelationsByTriple(existing, incoming)
		replacement, err := d.BuildReplacement(ctx, existing, incoming, merged)
		if err != nil {
			return DecisionKeepBoth, common.Product{}, err
		}
		return DecisionMerge, replacement, nil
	}
	if bestScore < d.Threshold {
		return DecisionKeepBoth, common.Product{}, nil
	}
	merged, err := mergePair(ctx, d.Chat, d.LLMID, existing.Content, incoming.Content)
	if err != nil {
		return DecisionKeepBoth, common.Product{}, err
	}
	if merged == nil {
		return DecisionKeepBoth, common.Product{}, nil
	}
	replacement, err := d.BuildReplacement(ctx, existing, incoming, merged)
	if err != nil {
		return DecisionKeepBoth, common.Product{}, err
	}
	return DecisionMerge, replacement, nil
}

func sameEntityName(existing, incoming common.Product) bool {
	if kind, _ := existing.Meta["kind"].(string); kind != "entity" {
		return false
	}
	if kind, _ := incoming.Meta["kind"].(string); kind != "entity" {
		return false
	}
	name := normalizedEntityName(entityNameValue(existing))
	return name != "" && name == normalizedEntityName(entityNameValue(incoming))
}

func normalizedEntityName(name string) string {
	return strings.ToLower(strings.Join(strings.Fields(name), " "))
}

func preferredEntityType(existing, incoming string) string {
	existing = strings.TrimSpace(existing)
	incoming = strings.TrimSpace(incoming)
	if existing == "" || strings.EqualFold(existing, "other") {
		if incoming != "" && !strings.EqualFold(incoming, "other") {
			return incoming
		}
	}
	if existing != "" {
		return existing
	}
	return incoming
}

func mergeEntitiesByName(existing, incoming common.Product) map[string]any {
	merged := parsePayload(existing.Content)
	if merged == nil {
		merged = map[string]any{}
	}
	existingPayload := parsePayload(existing.Content)
	incomingPayload := parsePayload(incoming.Content)
	for key, value := range incomingPayload {
		if _, exists := merged[key]; !exists || strings.TrimSpace(stringOf(merged[key])) == "" {
			merged[key] = value
		}
	}
	merged["type"] = preferredEntityType(stringOf(existingPayload["type"]), stringOf(incomingPayload["type"]))
	mergePayloadDescriptions(merged, existingPayload, incomingPayload)
	merged["aliases"] = unionOrdered(toStrings(merged["aliases"]), toStrings(incomingPayload["aliases"]))
	return merged
}

// mergePayloadDescriptions concatenates distinct descriptions in first-seen
// order, mirroring the dataset-level merge's description fold.
func mergePayloadDescriptions(merged, existingPayload, incomingPayload map[string]any) {
	left := strings.TrimSpace(stringOf(existingPayload["description"]))
	right := strings.TrimSpace(stringOf(incomingPayload["description"]))
	switch {
	case left != "" && right != "" && !strings.EqualFold(left, right):
		merged["description"] = left + "\n" + right
	case left != "":
		merged["description"] = left
	case right != "":
		merged["description"] = right
	}
}

// relationTripleValue returns the normalized (from,type,to) identity of a
// relation product. Meta columns are authoritative; payload aliases are the
// fallback for products that have not gone through buildRows.
func relationTripleValue(p common.Product, srcMember, tgtMember string) string {
	from := strings.TrimSpace(stringOf(p.Meta["from"]))
	to := strings.TrimSpace(stringOf(p.Meta["to"]))
	typ := strings.TrimSpace(stringOf(p.Meta["relation_type"]))
	payload := parsePayload(p.Content)
	if payload != nil {
		if from == "" {
			from = relationEndpoint(payload, srcMember, sourceEndpointAliases...)
		}
		if to == "" {
			to = relationEndpoint(payload, tgtMember, targetEndpointAliases...)
		}
		if typ == "" {
			typ = relationType(payload)
		}
	}
	from, to, typ = normalizedEntityName(from), normalizedEntityName(to), normalizedEntityName(typ)
	if from == "" || to == "" || typ == "" {
		return ""
	}
	return from + "\x00" + typ + "\x00" + to
}

// sameRelationTriple reports whether both rows describe the same logical edge
// within one document.
func (d *LLMMergeDecider) sameRelationTriple(existing, incoming common.Product) bool {
	if existing.DocID != "" && incoming.DocID != "" && existing.DocID != incoming.DocID {
		return false
	}
	return d.sameRelationTripleIdentity(existing, incoming)
}

// sameRelationTripleIdentity ignores document provenance: dataset-level merges
// intentionally fold the same edge contributed by different documents.
func (d *LLMMergeDecider) sameRelationTripleIdentity(existing, incoming common.Product) bool {
	if kind, _ := existing.Meta["kind"].(string); kind != "relation" {
		return false
	}
	if kind, _ := incoming.Meta["kind"].(string); kind != "relation" {
		return false
	}
	left := relationTripleValue(existing, d.SourceMember, d.TargetMember)
	return left != "" && left == relationTripleValue(incoming, d.SourceMember, d.TargetMember)
}

// mergeRelationsByTriple folds two same-triple relation payloads into one:
// distinct descriptions are concatenated and source_chunk_ids are unioned so
// the surviving doc-level row keeps all evidence.
func mergeRelationsByTriple(existing, incoming common.Product) map[string]any {
	merged := parsePayload(existing.Content)
	if merged == nil {
		merged = map[string]any{}
	}
	existingPayload := parsePayload(existing.Content)
	incomingPayload := parsePayload(incoming.Content)
	// Capture provenance before the scalar-fill loop: stringOf returns "" for
	// list values, so the loop would otherwise replace the existing list.
	existingChunkIDs := toStrings(merged["source_chunk_ids"])
	for key, value := range incomingPayload {
		if _, exists := merged[key]; !exists || strings.TrimSpace(stringOf(merged[key])) == "" {
			merged[key] = value
		}
	}
	mergePayloadDescriptions(merged, existingPayload, incomingPayload)
	if ids := unionOrdered(existingChunkIDs, toStrings(incomingPayload["source_chunk_ids"])); len(ids) > 0 {
		merged["source_chunk_ids"] = ids
	}
	return merged
}

// buildReplacement folds an LLM-merged payload back into a replacement Product
// for the existing row: aliases are recorded (entities), merge invariants are
// applied (relations), provenance is unioned, and the payload is re-embedded.
// Shared by Decide (single pair) and the batched judge so both paths produce
// identical merged rows.
func (d *LLMMergeDecider) BuildReplacement(ctx context.Context, existing, incoming common.Product, merged map[string]any) (common.Product, error) {
	kind, _ := existing.Meta["kind"].(string)
	if kind == "entity" {
		oldName := entityNameValue(existing)
		incomingName := entityNameValue(incoming)
		canonical := entityName(merged)
		if canonical == "" {
			canonical = oldName
		}
		for _, alias := range []string{oldName, incomingName} {
			if alias != "" && alias != canonical {
				d.recordAlias(alias, canonical)
			}
		}
	}
	merged = applyMergeInvariants(existing, merged, d.SourceMember, d.TargetMember)

	chunkIDs := unionOrdered(common.MetaStringSlice(existing.Meta, "source_chunk_ids"), common.MetaStringSlice(incoming.Meta, "source_chunk_ids"))
	texts := []string{payloadDescription(merged)}
	vecs, err := d.Embed.Encode(ctx, texts)
	if err != nil {
		return common.Product{}, err
	}
	if len(vecs) == 0 {
		return common.Product{}, fmt.Errorf("knowledge_compiler: re-embed of merged payload returned no vector")
	}

	meta := map[string]any{}
	for k, v := range existing.Meta {
		meta[k] = v
	}
	meta["source_chunk_ids"] = chunkIDs
	refreshMetaFromPayload(meta, kind, merged, d.SourceMember, d.TargetMember)
	return common.Product{
		ID:       existing.ID,
		DocID:    existing.DocID,
		TenantID: existing.TenantID,
		Variant:  existing.Variant,
		Content:  payloadJSON(merged),
		Vector:   vecs[0],
		Meta:     meta,
	}, nil
}

// MergePairInput is one (existing, incoming) pair fed to the batched judge.
type MergePairInput struct {
	Index    int
	Existing string
	Incoming string
	// Optional full rows; when set, exact relation triples are collapsed
	// deterministically before the LLM batch runs.
	ExistingProduct *common.Product
	IncomingProduct *common.Product
}

// BatchMergeResult is the judge's verdict for one pair.
type BatchMergeResult struct {
	Index      int
	Duplicated bool
	Merged     map[string]any
}

// DecideBatch judges every pair and returns the verdicts in input order. It is
// the batched counterpart of Decide's single-pair judge. Besides deciding each
// duplicate pair it also performs the actual merge: for a pair the LLM judges as
// duplicated, mergePairsBatch has the model emit the combined payload (merged),
// which the caller re-embeds and persists in place of the existing row. When a
// token budget is configured it splits the pairs into sub-batches bounded by
// BOTH the model's combined (input+output) budget and its output cap, each
// sub-batch still judged in a single LLM call (preserving pair order), so a
// large candidate set can never overflow the context window nor the generation
// cap.
func (d *LLMMergeDecider) DecideBatch(ctx context.Context, pairs []MergePairInput) ([]BatchMergeResult, error) {
	if len(pairs) == 0 {
		return nil, nil
	}
	out := make([]BatchMergeResult, len(pairs))
	pending := make([]MergePairInput, 0, len(pairs))
	slots := make([]int, 0, len(pairs))
	for i, p := range pairs {
		if p.ExistingProduct != nil && p.IncomingProduct != nil &&
			d.sameRelationTripleIdentity(*p.ExistingProduct, *p.IncomingProduct) {
			out[i] = BatchMergeResult{
				Index:      p.Index,
				Duplicated: true,
				Merged:     mergeRelationsByTriple(*p.ExistingProduct, *p.IncomingProduct),
			}
			continue
		}
		pending = append(pending, p)
		slots = append(slots, i)
	}
	if len(pending) == 0 {
		return out, nil
	}
	judged, err := d.decideBatchLLM(ctx, pending)
	if err != nil {
		return nil, err
	}
	for j, result := range judged {
		out[slots[j]] = result
	}
	return out, nil
}

func (d *LLMMergeDecider) decideBatchLLM(ctx context.Context, pairs []MergePairInput) ([]BatchMergeResult, error) {
	if d.maxBatchTotal <= 0 && d.maxBatchOutput <= 0 {
		return mergePairsBatch(ctx, d.Chat, d.LLMID, pairs)
	}
	chunks := splitByTokens(pairs, d.maxBatchTotal, d.maxBatchOutput)
	// The merge decisions are LLM-bounded, not CPU-bounded: run the token-bounded
	// sub-batches concurrently on the injected shared pool (vCPU-sized) when more
	// than one chunk exists. Order is preserved by writing each chunk's verdicts
	// into its own slot (the model echoes the global pair index, so callers still
	// key by input index regardless of execution order).
	if len(chunks) == 1 || d.submit == nil {
		out := make([]BatchMergeResult, 0, len(pairs))
		for _, chunk := range chunks {
			sub, err := mergePairsBatch(ctx, d.Chat, d.LLMID, chunk)
			if err != nil {
				return nil, err
			}
			out = append(out, sub...)
		}
		return out, nil
	}
	results := make([][]BatchMergeResult, len(chunks))
	jobs := make([]func() error, 0, len(chunks))
	for i, chunk := range chunks {
		i, chunk := i, chunk
		jobs = append(jobs, func() error {
			sub, err := mergePairsBatch(ctx, d.Chat, d.LLMID, chunk)
			if err != nil {
				return err
			}
			results[i] = sub
			return nil
		})
	}
	// Submit the complete batch in one call. The shared pool owns fan-out and
	// bounded concurrency; the caller only waits for the pool's futures.
	if err := d.submit(ctx, jobs); err != nil {
		return nil, err
	}
	out := make([]BatchMergeResult, 0, len(pairs))
	for _, sub := range results {
		out = append(out, sub...)
	}
	return out, nil
}

// splitByTokens groups pairs into contiguous chunks bounded by BOTH the model's
// combined budget (prompt input + JSON reply, guarding content_length) and its
// output budget (guarding max_output). The prompt size of a pair is roughly
// existing+incoming; the merged reply for a pair is roughly the longer of the
// two inputs (the merge emits the union of both objects). So a chunk starts a
// fresh one when adding a pair would push either the combined (input+output)
// estimate past totalBudget or the output estimate past outputBudget — keeping
// every sub-call inside the context window AND the generation cap. The original
// (global) Index of every pair is preserved — the model echoes it back — so
// callers can still key verdicts by the input index. A single pair that alone
// exceeds either budget is sent on its own (the model may still truncate, but we
// never silently drop it).
func splitByTokens(pairs []MergePairInput, totalBudget, outputBudget int) [][]MergePairInput {
	var chunks [][]MergePairInput
	cur := make([]MergePairInput, 0, len(pairs))
	usedTotal := 0
	usedOutput := 0
	flush := func(usedTotal, usedOutput int) {
		// Diagnostic: expose each chunk's realized budget utilization so the
		// split can be tuned. usedTotal = Σ(input+output) and usedOutput = Σ
		// (longer input) of the chunk's pairs; both must stay ≤ their budget for
		// the sub-call to fit the model. "final" marks the last chunk flushed.
		appcommon.Info("knowledge_compiler: merge batch split flush",
			zap.Int("pairs", len(cur)),
			zap.Int("total_budget", totalBudget),
			zap.Int("output_budget", outputBudget),
			zap.Int("used_total", usedTotal),
			zap.Int("used_output", usedOutput))
	}
	appcommon.Info("knowledge_compiler: merge batch split start",
		zap.Int("pairs", len(pairs)),
		zap.Int("total_budget", totalBudget),
		zap.Int("output_budget", outputBudget))
	for _, p := range pairs {
		// The pair contents dominate the prompt size; the "Pair N:" wrappers
		// are a negligible constant overhead per pair, ignored here. Each input
		// is tokenized once and reused for both the prompt and the output
		// estimate.
		estExisting := tokenizer.NumTokensFromString(p.Existing)
		estIncoming := tokenizer.NumTokensFromString(p.Incoming)
		estPrompt := estExisting + estIncoming
		// The merged reply for a pair is at most the size of its longer input
		// (we keep all existing fields and union in the incoming ones).
		estOutput := estExisting
		if estIncoming > estOutput {
			estOutput = estIncoming
		}
		overOutput := outputBudget > 0 && usedOutput+estOutput > outputBudget
		overTotal := totalBudget > 0 && usedTotal+estPrompt+estOutput > totalBudget
		if len(cur) > 0 && (overOutput || overTotal) {
			flush(usedTotal, usedOutput)
			chunks = append(chunks, cur)
			// Fresh backing array: cur[:0] shares the buffer with the chunk we
			// just appended, so the next iteration would overwrite it.
			cur = make([]MergePairInput, 0, len(pairs))
			usedTotal = 0
			usedOutput = 0
		}
		cur = append(cur, p)
		usedTotal += estPrompt + estOutput
		usedOutput += estOutput
	}
	if len(cur) > 0 {
		flush(usedTotal, usedOutput)
		chunks = append(chunks, cur)
	}
	return chunks
}

// mergePairsBatch mirrors mergePair but judges every pair in one LLM call and
// returns the verdicts in input order. Pairs whose inputs are unparseable or
// whose verdict is missing are reported as not-duplicated (mirrors the
// per-pair skip behavior: logs and keeps both)
func mergePairsBatch(ctx context.Context, chat common.ChatInvoker, llmID string, pairs []MergePairInput) ([]BatchMergeResult, error) {
	if len(pairs) == 0 {
		return nil, nil
	}
	var b strings.Builder
	for _, p := range pairs {
		b.WriteString(fmt.Sprintf("Pair %d:\nItem A (existing):\n%s\n\nItem B (incoming):\n%s\n\n", p.Index, p.Existing, p.Incoming))
	}
	res, err := common.GenJSON(ctx, chat, common.ChatRequest{
		LLMID:        llmID,
		SystemPrompt: mergeSystemPrompt + "\n\n" + batchMergeDecisionInstruction,
		UserPrompt:   b.String(),
		Temperature:  &mergeJudgeTemperature,
	})
	if err != nil {
		return nil, err
	}
	arr, ok := res["pairs"].([]any)
	if !ok {
		// Model returned no array: treat every pair as not duplicated rather
		// than failing the whole batch.
		out := make([]BatchMergeResult, len(pairs))
		for i, p := range pairs {
			out[i] = BatchMergeResult{Index: p.Index}
		}
		return out, nil
	}
	byIndex := make(map[int]BatchMergeResult, len(arr))
	for _, el := range arr {
		obj, ok := el.(map[string]any)
		if !ok {
			continue
		}
		idx, _ := obj["index"].(float64)
		dup, _ := obj["duplicated"].(bool)
		var merged map[string]any
		if m, ok := obj["merged"].(map[string]any); ok {
			merged = m
		}
		byIndex[int(idx)] = BatchMergeResult{Index: int(idx), Duplicated: dup, Merged: merged}
	}
	out := make([]BatchMergeResult, len(pairs))
	for i, p := range pairs {
		if r, ok := byIndex[p.Index]; ok {
			out[i] = r
		} else {
			out[i] = BatchMergeResult{Index: p.Index}
		}
	}
	return out, nil
}

// recordAlias adds one alias→canonical mapping (thread-safe).
func (d *LLMMergeDecider) recordAlias(alias, canonical string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.aliases[alias] = canonical
}

// Aliases returns the accumulated alias→canonical map (a copy).
func (d *LLMMergeDecider) Aliases() map[string]string {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make(map[string]string, len(d.aliases))
	for k, v := range d.aliases {
		out[k] = v
	}
	return out
}

// mergePair mirrors _struct_merge_pair: LLM-judged merge of two payload JSON
// documents. It returns the merged payload when the pair is a duplicate, nil
// when not (including unparseable inputs, which logs and skips)
func mergePair(ctx context.Context, chat common.ChatInvoker, llmID, existingContent, incomingContent string) (map[string]any, error) {
	existingPayload := parsePayload(existingContent)
	incomingPayload := parsePayload(incomingContent)
	if existingPayload == nil || incomingPayload == nil {
		return nil, nil
	}
	res, err := common.GenJSON(ctx, chat, common.ChatRequest{
		LLMID:        llmID,
		SystemPrompt: mergeSystemPrompt + "\n\n" + mergeDecisionInstruction,
		UserPrompt:   fmt.Sprintf(mergeUserPrompt, payloadJSON(existingPayload), payloadJSON(incomingPayload)),
		Temperature:  &mergeJudgeTemperature,
	})
	if err != nil {
		return nil, err
	}
	if dup, _ := res["duplicated"].(bool); !dup {
		return nil, nil
	}
	merged, ok := res["merged"].(map[string]any)
	if !ok {
		return nil, nil
	}
	return merged, nil
}

// applyMergeInvariants mirrors _struct_apply_merge_invariants: for relations,
// force the source/target fields back to the existing payload's values —
// from_entity_kwd / to_entity_kwd must not change across a merge.
// Configured relation member field names (e.g. from relation_members config)
// and any endpoint fields detected on existingPayload are preserved across the merge.
func applyMergeInvariants(existing common.Product, mergedPayload map[string]any, memberFields ...string) map[string]any {
	kind, _ := existing.Meta["kind"].(string)
	if kind != "relation" {
		return mergedPayload
	}
	existingPayload := parsePayload(existing.Content)
	if existingPayload == nil {
		return mergedPayload
	}

	var srcMember, tgtMember string
	if len(memberFields) > 0 {
		srcMember = strings.TrimSpace(memberFields[0])
	}
	if len(memberFields) > 1 {
		tgtMember = strings.TrimSpace(memberFields[1])
	}

	from := strings.TrimSpace(stringOf(existing.Meta["from"]))
	if from == "" {
		from = relationEndpoint(existingPayload, srcMember, sourceEndpointAliases...)
	}
	srcAliases := endpointAliasesWithMember(sourceEndpointAliases, srcMember)
	if from != "" {
		setEndpointField(mergedPayload, srcAliases, from)
	}

	to := strings.TrimSpace(stringOf(existing.Meta["to"]))
	if to == "" {
		to = relationEndpoint(existingPayload, tgtMember, targetEndpointAliases...)
	}
	tgtAliases := endpointAliasesWithMember(targetEndpointAliases, tgtMember)
	if to != "" {
		setEndpointField(mergedPayload, tgtAliases, to)
	}
	return mergedPayload
}

func endpointAliasesWithMember(base []string, explicitMember string) []string {
	var aliases []string
	seen := map[string]bool{}
	if explicitMember != "" {
		aliases = append(aliases, explicitMember)
		seen[explicitMember] = true
	}
	for _, a := range base {
		if !seen[a] {
			aliases = append(aliases, a)
			seen[a] = true
		}
	}
	return aliases
}

// setEndpointField updates every endpoint alias already present in payload.
// When none is present, it writes the canonical (first) alias.
func setEndpointField(payload map[string]any, aliases []string, value string) {
	found := false
	for _, field := range aliases {
		if _, ok := payload[field]; ok {
			payload[field] = value
			found = true
		}
	}
	if !found && len(aliases) > 0 {
		payload[aliases[0]] = value
	}
}

// resolveAlias mirrors _struct_resolve_entity_alias: follow the alias chain
// until a non-aliased name, tolerating cycles (stop at the first repeat).
func resolveAlias(name string, aliases map[string]string) string {
	current := strings.TrimSpace(name)
	seen := map[string]bool{}
	for {
		next, ok := aliases[current]
		if !ok || seen[current] {
			return current
		}
		seen[current] = true
		current = next
	}
}

// rewriteRelationPayload mirrors _struct_rewrite_relation_payload: resolve
// the relation's endpoint fields through the alias map in place. Returns
// whether anything changed.
func rewriteRelationPayload(payload map[string]any, aliases map[string]string, memberFields ...string) bool {
	changed := false
	var srcMember, tgtMember string
	if len(memberFields) > 0 {
		srcMember = strings.TrimSpace(memberFields[0])
	}
	if len(memberFields) > 1 {
		tgtMember = strings.TrimSpace(memberFields[1])
	}
	srcAliases := endpointAliasesWithMember(sourceEndpointAliases, srcMember)
	tgtAliases := endpointAliasesWithMember(targetEndpointAliases, tgtMember)
	for _, fields := range [][]string{srcAliases, tgtAliases} {
		for _, field := range fields {
			v, ok := payload[field]
			if !ok || v == nil {
				continue
			}
			old := strings.TrimSpace(stringOf(v))
			if old == "" {
				continue
			}
			if newName := resolveAlias(old, aliases); newName != old {
				payload[field] = newName
				changed = true
			}
		}
	}
	return changed
}

// refreshMetaFromPayload re-derives the name/type/endpoint meta keys of a
// merged row from its new payload (mirrors the column re-derivation in
// _struct_rebuild_doc_storage_doc).
func refreshMetaFromPayload(meta map[string]any, kind string, payload map[string]any, memberFields ...string) {
	if kind == "entity" {
		if name := entityName(payload); name != "" {
			meta["name"] = name
		} else {
			delete(meta, "name")
		}
		if typ := strings.TrimSpace(stringOf(payload["type"])); typ != "" {
			meta["entity_type"] = typ
		}
		if desc := strings.TrimSpace(stringOf(payload["description"])); desc != "" {
			meta["description"] = desc
		}
		return
	}
	var srcMember, tgtMember string
	if len(memberFields) > 0 {
		srcMember = strings.TrimSpace(memberFields[0])
	}
	if len(memberFields) > 1 {
		tgtMember = strings.TrimSpace(memberFields[1])
	}
	if strings.TrimSpace(stringOf(meta["from"])) == "" {
		if from := relationEndpoint(payload, srcMember, sourceEndpointAliases...); from != "" {
			meta["from"] = from
		}
	}
	if strings.TrimSpace(stringOf(meta["to"])) == "" {
		if to := relationEndpoint(payload, tgtMember, targetEndpointAliases...); to != "" {
			meta["to"] = to
		}
	}
	if typ := relationType(payload); typ != "" {
		meta["relation_type"] = typ
	}
}

// entityNameValue reads an entity row's canonical name (payload first, then
// the meta stamp), mirroring _struct_entity_name.
func entityNameValue(p common.Product) string {
	if payload := parsePayload(p.Content); payload != nil {
		if name := entityName(payload); name != "" {
			return name
		}
	}
	name, _ := p.Meta["name"].(string)
	return strings.TrimSpace(name)
}

// unionOrdered mirrors _common.union_ordered: concatenated, deduped,
// first-seen order preserved.
func unionOrdered(lists ...[]string) []string {
	var out []string
	for _, lst := range lists {
		out = appcommon.AppendUnique(out, lst)
	}
	return out
}

// MergeStats accumulates dedup outcomes across a run.
type MergeStats struct {
	Inserted          int
	Updated           int
	DuplicatesDropped int
	survivorID        string
}

// MergeIntoStore folds the incoming rows into store, using DedupeAdd so the
// check-then-act is atomic and the decider (which may call the LLM) runs
// outside the store lock. It returns counts of inserted/merged/dropped rows.
//
// When a row is dropped as a duplicate, its source_chunk_ids are still merged
// into the surviving entry's source_chunk_ids (order-preserving union), so an
// entity that appears across multiple chunks accumulates provenance from all
// of them — mirroring _struct_merge_graph_entities
func MergeIntoStore(ctx context.Context, store *common.MemStore, decider MergeDecider, rows []common.Product) (MergeStats, error) {
	var stats MergeStats
	for _, row := range rows {
		var droppedExisting common.Product
		var dropped bool
		var survivorID string
		action, err := store.DedupeAdd(row, 0, func(existing common.Product, score float64) (common.KeepAction, common.Product, error) {
			survivorID = existing.ID
			d, replacement, e := decider.Decide(ctx, existing, row, score)
			if e != nil {
				return common.KeepAdd, common.Product{}, e
			}
			switch d {
			case DecisionDropIncoming:
				// Capture the existing entry so we can fold the incoming
				// source_chunk_ids into it after the drop (provenance union,
				// mirroring _struct_merge_graph_entities)
				droppedExisting = existing
				dropped = true
				return common.KeepDrop, common.Product{}, nil
			case DecisionMerge:
				return common.KeepMerge, replacement, nil
			default:
				return common.KeepAdd, common.Product{}, nil
			}
		})
		if err != nil {
			return stats, err
		}
		switch action {
		case common.KeepDrop:
			stats.DuplicatesDropped++
			stats.survivorID = droppedExisting.ID
			// Fold the incoming source_chunk_ids into the surviving entry.
			if dropped && droppedExisting.ID != "" {
				if ids := common.MetaStringSlice(row.Meta, "source_chunk_ids"); len(ids) > 0 {
					store.MergeSourceChunkIDs(droppedExisting.ID, ids)
				}
			}
		case common.KeepMerge:
			stats.Updated++
			stats.DuplicatesDropped++
			stats.survivorID = survivorID
		default:
			stats.Inserted++
			stats.survivorID = row.ID
		}
	}
	return stats, nil
}

// GroupedDeduper keeps entities in one semantic candidate pool while tracking
// exact names separately. Exact-name matches take precedence over vectors, so
// same-name entities always merge regardless of their emitted type; different
// names retain the existing alias/similarity dedupe behavior.
type GroupedDeduper struct {
	decider MergeDecider

	mu           sync.Mutex
	order        []string
	stores       map[string]*common.MemStore
	entityByName map[string]string
	stats        MergeStats
}

// NewGroupedDeduper constructs a deduper around the given decider.
func NewGroupedDeduper(decider MergeDecider) *GroupedDeduper {
	return &GroupedDeduper{decider: decider, stores: map[string]*common.MemStore{}, entityByName: map[string]string{}}
}

// groupKey returns the graph identity used by the in-run deduper. Relations
// are bucketed by the full normalized triple so different predicate types on
// the same endpoints never enter the same candidate pool.
func groupKey(row common.Product) string {
	if kind, _ := row.Meta["kind"].(string); kind == "entity" {
		return "entity"
	}
	from, _ := row.Meta["from"].(string)
	to, _ := row.Meta["to"].(string)
	typ, _ := row.Meta["relation_type"].(string)
	return "relation\x00" + normalizedEntityName(from) + "\x00" + normalizedEntityName(typ) + "\x00" + normalizedEntityName(to)
}

// Add folds one row into its endpoint bucket. Safe for concurrent use, but
// callers that need deterministic merge outcomes (mirroring
// sequential _struct_local_dedup) should call it sequentially in batch order.
func (g *GroupedDeduper) Add(ctx context.Context, row common.Product) error {
	key := groupKey(row)
	g.mu.Lock()
	store, ok := g.stores[key]
	if !ok {
		store = common.NewMemStore()
		g.stores[key] = store
		g.order = append(g.order, key)
	}
	g.mu.Unlock()

	var action common.KeepAction
	var err error
	var candidateID string
	if kind, _ := row.Meta["kind"].(string); kind == "entity" {
		name := normalizedEntityName(entityNameValue(row))
		g.mu.Lock()
		candidateID = g.entityByName[name]
		g.mu.Unlock()
		if candidateID != "" {
			action, err = store.DedupeAddByID(row, candidateID, func(existing common.Product, _ float64) (common.KeepAction, common.Product, error) {
				d, replacement, e := g.decider.Decide(ctx, existing, row, 1)
				if e != nil {
					return common.KeepAdd, common.Product{}, e
				}
				switch d {
				case DecisionDropIncoming:
					return common.KeepDrop, common.Product{}, nil
				case DecisionMerge:
					return common.KeepMerge, replacement, nil
				default:
					return common.KeepAdd, common.Product{}, nil
				}
			})
			if err == nil && action == common.KeepDrop {
				store.MergeSourceChunkIDs(candidateID, common.MetaStringSlice(row.Meta, "source_chunk_ids"))
			}
		} else {
			var stats MergeStats
			stats, err = MergeIntoStore(ctx, store, g.decider, []common.Product{row})
			candidateID = stats.survivorID
			action = common.KeepAdd
			if stats.Updated > 0 {
				action = common.KeepMerge
			} else if stats.DuplicatesDropped > 0 {
				action = common.KeepDrop
			}
		}
	} else {
		var stats MergeStats
		stats, err = MergeIntoStore(ctx, store, g.decider, []common.Product{row})
		action = common.KeepAdd
		if stats.Updated > 0 {
			action = common.KeepMerge
		} else if stats.DuplicatesDropped > 0 {
			action = common.KeepDrop
		}
	}
	if err != nil {
		return err
	}
	if action == common.KeepAdd {
		candidateID = row.ID
	}
	g.mu.Lock()
	if kind, _ := row.Meta["kind"].(string); kind == "entity" {
		name := normalizedEntityName(entityNameValue(row))
		if candidateID != "" {
			g.entityByName[name] = candidateID
		} else if action == common.KeepAdd && row.ID != "" {
			g.entityByName[name] = row.ID
		}
	}
	switch action {
	case common.KeepMerge:
		g.stats.Updated++
		g.stats.DuplicatesDropped++
	case common.KeepDrop:
		g.stats.DuplicatesDropped++
	default:
		g.stats.Inserted++
	}
	g.mu.Unlock()
	return nil
}

// Stats returns the accumulated dedup counters.
func (g *GroupedDeduper) Stats() MergeStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.stats
}

// Rows concatenates every bucket's surviving rows in first-seen bucket order.
func (g *GroupedDeduper) Rows() []common.Product {
	g.mu.Lock()
	defer g.mu.Unlock()
	var out []common.Product
	for _, key := range g.order {
		out = append(out, g.stores[key].Snapshot()...)
	}
	return out
}

// RewriteRelations mirrors the alias-rewrite tail of _struct_local_dedup:
// when entity merges recorded aliases, every relation row's endpoints are
// resolved through them (re-embedding the changed payloads, preserving row
// ids), then ALL relation rows are re-folded through the deduper so relations
// that became identical collapse ( second pass with
// rewrite_relations=False). It is a no-op without aliases.
func (g *GroupedDeduper) RewriteRelations(ctx context.Context, aliases map[string]string, embed common.Embedder) error {
	if len(aliases) == 0 {
		return nil
	}

	// Detach every relation row from its bucket (entity rows stay put).
	g.mu.Lock()
	var relations []common.Product
	keptOrder := make([]string, 0, len(g.order))
	for _, key := range g.order {
		store := g.stores[key]
		var remaining []common.Product
		for _, row := range store.Snapshot() {
			if kind, _ := row.Meta["kind"].(string); kind == "relation" {
				relations = append(relations, row)
			} else {
				remaining = append(remaining, row)
			}
		}
		if len(remaining) == len(store.Snapshot()) {
			keptOrder = append(keptOrder, key)
			continue
		}
		delete(g.stores, key)
		if len(remaining) > 0 {
			fresh := common.NewMemStore()
			for _, row := range remaining {
				fresh.Add(row)
			}
			g.stores[key] = fresh
			keptOrder = append(keptOrder, key)
		}
	}
	g.order = keptOrder
	g.mu.Unlock()

	if len(relations) == 0 {
		return nil
	}

	// Rewrite endpoints; re-embed only the rows whose payload changed
	// (mirrors _struct_rewrite_relation_doc). Row ids are preserved.
	var srcMember, tgtMember string
	if dec, ok := g.decider.(*LLMMergeDecider); ok && dec != nil {
		srcMember = dec.SourceMember
		tgtMember = dec.TargetMember
	}
	var changedIdx []int
	for i, row := range relations {
		payload := parsePayload(row.Content)
		if payload == nil {
			continue
		}
		if !rewriteRelationPayload(payload, aliases, srcMember, tgtMember) {
			continue
		}
		row.Content = payloadJSON(payload)
		if row.Meta == nil {
			row.Meta = map[string]any{}
		}
		if from := relationEndpoint(payload, srcMember, sourceEndpointAliases...); from != "" {
			row.Meta["from"] = from
		}
		if to := relationEndpoint(payload, tgtMember, targetEndpointAliases...); to != "" {
			row.Meta["to"] = to
		}
		relations[i] = row
		changedIdx = append(changedIdx, i)
	}
	if len(changedIdx) > 0 {
		texts := make([]string, len(changedIdx))
		for i, idx := range changedIdx {
			texts[i] = payloadDescription(parsePayload(relations[idx].Content))
		}
		vecs, err := embed.Encode(ctx, texts)
		if err != nil {
			return err
		}
		if len(vecs) != len(changedIdx) {
			return fmt.Errorf("knowledge_compiler: re-embed after relation rewrite returned %d vectors for %d rows", len(vecs), len(changedIdx))
		}
		for i, idx := range changedIdx {
			relations[idx].Vector = vecs[i]
		}
	}

	// Second dedup pass over the rewritten relation set.
	for _, row := range relations {
		if err := g.Add(ctx, row); err != nil {
			return err
		}
	}
	return nil
}

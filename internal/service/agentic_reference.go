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

package service

import (
	"context"
	"fmt"
	"maps"
	"strings"

	"go.uber.org/zap"

	"ragflow/internal/agentic_rag"
	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/engine"
	enginetypes "ragflow/internal/engine/types"
	"ragflow/internal/entity"
	"ragflow/internal/permission"
)

type agenticDraft struct {
	blocks []turnBlock
	answer string
}

func (d *agenticDraft) rewrite(transform func(string) string) {
	for i := range d.blocks {
		block := &d.blocks[i]
		if block.Text != "" {
			block.Text = transform(block.Text)
		}
	}
	d.answer = transform(d.answer)
}

func (d *agenticDraft) content() string {
	var reasoning strings.Builder
	for _, block := range d.blocks {
		if block.Kind == "reasoning" {
			reasoning.WriteString(block.Text)
		}
	}
	if reasoning.Len() == 0 {
		return d.answer
	}
	return agentSessionMessageContent("\n\n"+d.answer, reasoning.String())
}

// buildAgenticReference turns the answer's citations into the reference payload
// the naive pipeline ships, and rewrites the answer's markers to that payload's
// numbering. The answer cites the run's evidence handles ([ID:n], the numbering
// the model was shown); an answer that named passages by raw chunk_id instead
// (a document-level question has no handle to write) falls back to that path.
// Web passages resolve from the run's registry; only corpus ids reach the index.
func (s *ChatPipelineService) buildAgenticReference(ctx context.Context, datasetIDs, docIDs []string, draft *agenticDraft, registry *agentic_rag.EvidenceRegistry) map[string]any {
	// Normalize the answer's markers BEFORE anything reads them. A reasoning
	// model parks the whole answer inside <think>, so the normalization covers
	// the entire text rather than a post-`</think>` tail: a handle sitting in
	// the thinking stretch is cited exactly like one in the visible prose.
	//
	// Two shapes need repair, and both are invisible to every scanner
	// downstream — this package's `\[ID:(\d+)\]` and the client's marker regex
	// each stop at the first non-digit:
	//   - a near-canonical marker ("(ID:47)", "[ID: 47]", "【ID:47】"), and
	//   - several handles compressed into one marker ("[ID:47, ID:115]").
	size := len(registry.IDs())
	draft.rewrite(func(text string) string {
		return agentic_rag.ExpandCommaCitations(RepairBadCitationFormats(text), size)
	})
	normalized := draft.content()
	// A model may cite a web result with a Markdown link instead of its
	// handle. Only links to sources actually shown during this run qualify.
	linkedURLs := make(map[string]bool)
	for n, id := range registry.IDs() {
		web, ok := registry.WebResult(id)
		if !ok || linkedURLs[web.URL] {
			continue
		}
		linkedURLs[web.URL] = true
		marker := fmt.Sprintf("[ID:%d]", n)
		if !strings.Contains(normalized, marker) {
			linkEnd := "](" + web.URL + ")"
			if strings.Contains(normalized, linkEnd) {
				draft.rewrite(func(text string) string { return strings.ReplaceAll(text, linkEnd, linkEnd+" "+marker) })
				normalized = draft.content()
			}
		}
	}

	// Preferred: the answer's own [ID:n] handles, resolved against the run's
	// evidence registry — the same numbering the model was shown, so a marker
	// can only name a passage that actually reached the context.
	cited := agentic_rag.CitedIDsFromMarkers(normalized, registry)
	byHandles := len(cited) > 0
	if !byHandles {
		// Fallback: an answer that named passages by raw chunk_id. A
		// document-level question has no [ID:n] handle to write.
		cited = agentic_rag.ExtractCitedChunkIDs(normalized)
	} else {
		seen := make(map[string]bool, len(cited))
		for _, id := range cited {
			seen[id] = true
		}
		for _, id := range agentic_rag.ExtractCitedChunkIDs(normalized) {
			if !seen[id] {
				cited = append(cited, id)
				seen[id] = true
			}
		}
	}
	if len(cited) == 0 {
		draft.rewrite(stripCitations)
		return map[string]any{}
	}
	// Keep only ids that actually resolved, preserving first-appearance
	// order: the marker number IS the chunk's position in the payload array.
	byID := make(map[string]map[string]interface{}, len(cited))
	var corpusIDs []string
	for _, id := range cited {
		if web, ok := registry.WebResult(id); ok {
			title := web.Title
			if title == "" {
				title = web.URL
			}
			byID[id] = map[string]interface{}{
				"id": id, "doc_id": web.URL, "docnm_kwd": title,
				"content_with_weight": web.Content, "url": web.URL,
				"kb_id": []interface{}{}, "img_id": "", "positions": []interface{}{},
			}
		} else {
			corpusIDs = append(corpusIDs, id)
		}
	}
	citationCtx := agentic_rag.WithDocumentScope(ctx, docIDs)
	rows := fetchChunksByIDs(citationCtx, datasetIDs, corpusIDs)
	for _, r := range rows {
		if id, ok := r["id"].(string); ok {
			byID[id] = r
		}
	}
	resolved := make([]string, 0, len(cited))
	for _, id := range cited {
		if _, ok := byID[id]; ok {
			resolved = append(resolved, id)
		}
	}
	// A web passage cited by url (the FOS web shape) joins the payload after the corpus
	// chunks. It is the model's own claim: nothing in the turn records what a search
	// served, so url/title/snippet are taken from the answer as written.
	for _, w := range agentic_rag.ExtractCitedWebSources(normalized) {
		if _, dup := byID[w.URL]; dup {
			continue
		}
		title := w.Title
		if title == "" {
			title = w.URL
		}
		byID[w.URL] = map[string]interface{}{
			"id": w.URL, "doc_id": w.URL, "docnm_kwd": title,
			"content_with_weight": w.Snippet, "url": w.URL,
			"kb_id": []interface{}{}, "img_id": "", "positions": []interface{}{},
		}
		resolved = append(resolved, w.URL)
	}
	if len(resolved) == 0 {
		draft.rewrite(stripCitations)
		return map[string]any{}
	}
	ordered := make([]map[string]interface{}, 0, len(resolved))
	index := make(map[string]int, len(resolved))
	for i, id := range resolved {
		ordered = append(ordered, byID[id])
		index[id] = i
	}
	draft.rewrite(func(text string) string {
		if byHandles {
			text, _ = agentic_rag.ResolveCitations(text, registry, resolved)
		}
		return agentic_rag.RewriteProvenance(text, index)
	})
	common.InfoCtx(ctx, "agentic citations built",
		zap.Int("cited", len(cited)),
		zap.Int("resolved", len(resolved)),
		zap.Bool("by_handle", byHandles),
		zap.Int("final_bytes", len(draft.answer)))
	return map[string]interface{}{
		"chunks":   chunksFormat(ordered),
		"doc_aggs": agenticDocAggs(ordered),
	}
}

// datasetAccessCheck is the permission predicate a citation scope is filtered
// with. It takes the caller explicitly because the scope is resolved before the
// turn's context necessarily carries an identity, and it is a parameter so the
// filtering itself can be exercised without a database.
type datasetAccessCheck func(ctx context.Context, userID, datasetID string, operation permission.Operation) error

// checkDatasetAccess authorizes a dataset for an explicit caller.
//
// The policy reads the caller from the context, so the id is attached here; the
// active tenant is preserved as-is because CheckResource derives the effective
// tenant from the dataset itself.
func checkDatasetAccess(ctx context.Context, userID, datasetID string, operation permission.Operation) error {
	return permission.CheckDatasetAccess(ctx, dao.DB, userID, datasetID, operation)
}

// filterAuthorizedDatasetIDs keeps the ids the caller may use as a citation
// scope, in their original order and deduped.
//
// An unauthorized id is dropped rather than failing the turn: the binding is
// deployment or assistant configuration, and one stale or over-broad entry must
// not take an answer down. Dropping it is also what makes the exclusion safe —
// with every id dropped the scope is empty, and fetchChunksByIDs resolves
// nothing, so no chunk outside the caller's reach can enter the reference.
func filterAuthorizedDatasetIDs(ctx context.Context, check datasetAccessCheck, userID string, datasetIDs []string) []string {
	out := make([]string, 0, len(datasetIDs))
	seen := make(map[string]bool, len(datasetIDs))
	for _, datasetID := range datasetIDs {
		datasetID = strings.TrimSpace(datasetID)
		if datasetID == "" || seen[datasetID] {
			continue
		}
		if err := check(ctx, userID, datasetID, permission.OperationUse); err != nil {
			common.WarnCtx(ctx, "agentic reference: knowledge dataset not authorized",
				zap.String("dataset_id", datasetID), zap.Error(err))
			continue
		}
		seen[datasetID] = true
		out = append(out, datasetID)
	}
	return out
}

var citationDocEngine = engine.Get

// FetchChunksByIDs exposes the citation chunk loader to the ontology service.
func FetchChunksByIDs(ctx context.Context, datasetIDs, ids []string) []map[string]interface{} {
	return fetchChunksByIDs(ctx, datasetIDs, ids)
}

// fetchChunksByIDs loads the cited chunks from the indexes holding the given
// datasets, keeping the engine row shape (chunk_id / content_with_weight /
// docnm_kwd / doc_id / kb_id / img_id / position_int) so chunksFormat can
// normalize it. The indexes come from the datasets themselves, exactly like the
// agent's retrieval tools: a team-shared dataset lives in the sharing tenant's
// index, not the chat's.
//
// An empty dataset scope resolves nothing. kb_id is what confines the lookup to
// the datasets the answer was allowed to read, and an absent kb_id term drops
// out of the engine query, so looking up an id without a scope would resolve a
// chunk from any dataset in the tenant — the one outcome a citation must never
// produce.
func fetchChunksByIDs(ctx context.Context, datasetIDs, ids []string) []map[string]interface{} {
	de := citationDocEngine()
	// An empty dataset scope must resolve nothing: without a kb_id term the
	// engine query would answer from any dataset in the tenant.
	if de == nil || len(ids) == 0 || len(datasetIDs) == 0 {
		return nil
	}
	docIDs := agentic_rag.DocumentScope(ctx)
	if docIDs != nil && len(docIDs) == 0 {
		return nil
	}
	req := &enginetypes.SearchRequest{
		IndexNames:   agentic_rag.IndexNamesFor(ctx, datasetIDs),
		KbIDs:        datasetIDs,
		Filter:       map[string]interface{}{"id": ids},
		SelectFields: []string{"id", "mom_id", "content_with_weight", "docnm_kwd", "doc_id", "kb_id", "img_id", "extra", "position_int"},
		Limit:        len(ids),
	}
	if docIDs != nil {
		req.Filter["doc_id"] = docIDs
	}
	res, err := de.Search(ctx, req)
	if err != nil {
		common.WarnCtx(ctx, "agentic citation chunk fetch failed", zap.Error(err))
		return nil
	}

	if res == nil {
		return nil
	}
	// Resolve hidden image owners in one scoped read. Keep the cited child ID
	// for marker lookup and expose the parent ID with its full display text.
	children := make(map[string][]int)
	for i, row := range res.Chunks {
		if id := common.FirstEngineString(row["mom_id"]); id != "" {
			children[id] = append(children[id], i)
		}
	}
	if len(children) == 0 {
		return res.Chunks
	}
	parents := make([]string, 0, len(children))
	for id := range children {
		parents = append(parents, id)
	}
	parentReq := *req
	parentReq.IncludeUnavailable = true
	parentReq.Filter = map[string]any{"id": parents}
	if docIDs != nil {
		parentReq.Filter["doc_id"] = docIDs
	}
	parentReq.Limit = len(parents)
	found, err := de.Search(ctx, &parentReq)
	if err != nil || found == nil {
		return res.Chunks
	}
	for _, parent := range found.Chunks {
		id := common.FirstEngineString(parent["id"])
		if len(entity.StoredChunkImageRefs(parent)) == 0 {
			continue
		}
		for _, i := range children[id] {
			child := res.Chunks[i]
			doc := common.FirstEngineString(child["doc_id"])
			kb := common.FirstEngineString(child["kb_id"])
			if doc == "" || kb == "" || common.FirstEngineString(parent["doc_id"]) != doc || common.FirstEngineString(parent["kb_id"]) != kb {
				continue
			}
			row := maps.Clone(parent)
			row["id"], row["chunk_id"] = child["id"], id
			res.Chunks[i] = row
		}
	}
	return res.Chunks
}

// agenticDocAggs aggregates the fetched chunks per document - the doc_aggs
// shape the UI's citation popover resolves documents from (doc_id + doc_name,
// plus a chunk count for parity with the naive payload).
func agenticDocAggs(chunks []map[string]interface{}) []interface{} {
	order := make([]string, 0, len(chunks))
	agg := make(map[string]map[string]interface{}, len(chunks))
	for _, ck := range chunks {
		docID, _ := ck["doc_id"].(string)
		if docID == "" {
			continue
		}
		if _, ok := agg[docID]; !ok {
			order = append(order, docID)
			agg[docID] = map[string]interface{}{
				"doc_id":   docID,
				"doc_name": ck["docnm_kwd"],
				"count":    0,
			}
			if url, _ := ck["url"].(string); url != "" {
				agg[docID]["url"] = url
			}
		}
		if n, ok := agg[docID]["count"].(int); ok {
			agg[docID]["count"] = n + 1
		}
	}
	out := make([]interface{}, 0, len(order))
	for _, docID := range order {
		out = append(out, agg[docID])
	}
	return out
}

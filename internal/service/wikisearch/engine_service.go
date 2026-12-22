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

package wikisearch

import (
	"context"
	"fmt"
	"strings"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/engine"
	"ragflow/internal/engine/types"
	"ragflow/internal/entity"
	"ragflow/internal/service/nlp"
)

// compileKWDWikiPage identifies the wiki page role.
const compileKWDWikiPage = "wiki_page"

// tenantIndexName returns the tenant-scoped chunk index name
// ("ragflow_<tenantID>"), matching how the rest of the stack derives the index
// (internal/handler/dataset.go). The dataset IDs are passed as KB filters, NOT
// used as index names.
func tenantIndexName(tenantID string) string {
	return fmt.Sprintf("ragflow_%s", tenantID)
}

// engineWikiService is the concrete compiled-wiki search service, backed
// directly by the document engine.
//
//   - Every operation derives the chunk index from the tenantID
//     (ragflow_<tenantID>) and passes dataset IDs only as KB filters, so scope
//     can never cross tenants.
//   - QueryPages issues an engine Search restricted to compile_kwd="wiki_page"
//     (+ supported kinds) so ordinary source chunks are never relabeled as wiki
//     pages; the raw rows also carry source_chunk_ids, which are emitted for
//     P7/R3 evidence backfill.
//   - BackfillChunks fetches original chunks by id via GetChunk, scoped to the
//     tenant index + dataset IDs.
type engineWikiService struct {
	engine engine.DocEngine // may be nil -> degrade
}

// NewEngineService builds the concrete wiki search service from the document
// engine (engine.Get() in production; nil disables all operations gracefully).
func NewEngineService(docEngine engine.DocEngine) Service {
	return &engineWikiService{engine: docEngine}
}

func (s *engineWikiService) AvailableFor(ctx context.Context, tenantID string, datasetIDs []string) bool {
	if s.engine == nil || tenantID == "" || len(datasetIDs) == 0 {
		return false
	}
	// "Wiki available" must mean the bound KBs actually carry wiki pages, not
	// merely that a chunk store exists (a non-wiki KB would otherwise trigger a
	// needless empty wiki-query/fallback round trip). Do a bounded existence
	// search (Limit=1) filtered to compile_kwd="wiki_page", returning true if
	// any page row exists.
	res, err := s.engine.Search(ctx, &types.SearchRequest{
		IndexNames: []string{tenantIndexName(tenantID)},
		KbIDs:      datasetIDs,
		Limit:      1,
		Filter: map[string]interface{}{
			"type_kwd":      compileKWDWikiPage,
			"available_int": 1,
		},
	})
	if err != nil {
		return false
	}
	return res != nil && len(res.Chunks) > 0
}

// ES and OpenSearch use whitespace analyzers on the token columns. Build
// the query in the same language as the merged pages. Other engines keep
// their native text analysis.
func (s *engineWikiService) pageMatch(ctx context.Context, datasetIDs []string, text string, topN int) *types.MatchTextExpr {
	backend := engine.Type(s.engine)
	if backend != engine.EngineElasticsearch && backend != engine.EngineOpenSearch {
		return &types.MatchTextExpr{
			Fields:       []string{"content_with_weight^2", "title_tks^5", "content_ltks"},
			MatchingText: text,
			TopN:         topN,
		}
	}

	match := &types.MatchTextExpr{MatchingText: text}
	if qb := nlp.GetQueryBuilder(); qb != nil {
		match, _ = qb.Question(text, "", 0, wikiQueryLanguage(ctx, datasetIDs))
		if match == nil || strings.TrimSpace(match.MatchingText) == "" {
			return nil
		}
	}
	// A wiki page has no question or important-keyword fields. Override
	// only this expression, leaving the shared builder's defaults alone.
	match.Fields = []string{"title_tks^5", "title_sm_tks^2", "content_ltks^2", "content_sm_ltks"}
	match.TopN = topN
	return match
}

func wikiQueryLanguage(ctx context.Context, datasetIDs []string) string {
	if dao.DB == nil {
		return ""
	}
	kbs, err := dao.NewKnowledgebaseDAO().GetByIDs(ctx, dao.DB, datasetIDs)
	if err != nil {
		return ""
	}
	return entity.KnowledgebasesLanguage(kbs)
}

func (s *engineWikiService) QueryPages(ctx context.Context, tenantID string, datasetIDs []string, query, keywords string, topN int) (SearchResult, error) {
	if s.engine == nil || tenantID == "" || len(datasetIDs) == 0 || strings.TrimSpace(query) == "" {
		return SearchResult{Chunks: []map[string]interface{}{}, DocAggs: []map[string]interface{}{}}, nil
	}
	if topN <= 0 {
		topN = 12
	}
	text := query
	if kw := strings.TrimSpace(keywords); kw != "" {
		text = query + " " + kw
	}
	match := s.pageMatch(ctx, datasetIDs, text, topN)
	if match == nil {
		return SearchResult{Chunks: []map[string]interface{}{}, DocAggs: []map[string]interface{}{}}, nil
	}
	req := &types.SearchRequest{
		IndexNames: []string{tenantIndexName(tenantID)},
		KbIDs:      datasetIDs,
		Limit:      topN,
		// Select the exact projection we consume. Infinity's default projection
		// omits slug_kwd and source_chunk_ids (chunk.go:736-748); without them
		// the page slug is blank and P7 evidence backfill has no provenance.
		SelectFields: []string{
			"id", "kb_id", "doc_id", "docnm_kwd", "content_with_weight",
			"slug_kwd", "source_chunk_ids",
		},
		// Page roles exclude sections and internal wiki state.
		Filter: map[string]interface{}{
			"type_kwd":      compileKWDWikiPage,
			"available_int": 1,
		},
		MatchExprs: []interface{}{match},
	}
	res, err := s.engine.Search(ctx, req)
	if err != nil || res == nil || len(res.Chunks) == 0 {
		return SearchResult{Chunks: []map[string]interface{}{}, DocAggs: []map[string]interface{}{}}, nil
	}
	out := SearchResult{Chunks: []map[string]interface{}{}, DocAggs: []map[string]interface{}{}}
	seenDoc := map[string]bool{}
	for _, row := range res.Chunks {
		// Engine raw rows carry the chunk id under "id" (shimmed to _id) and the
		// dataset under "kb_id". Normalize explicitly to the agent chunk shape
		// (chunk_id/dataset_id) so a stable id and KB scope are never lost.
		id := common.FirstEngineString(row["id"])
		datasetID := common.FirstEngineString(row["kb_id"])
		content := common.FirstEngineString(row["content_with_weight"])
		if id == "" && content == "" {
			continue
		}
		docID := common.FirstEngineString(row["doc_id"])
		chunk := map[string]interface{}{
			"chunk_id": id, "content_with_weight": content,
			"doc_id": docID, "docnm_kwd": common.FirstEngineString(row["docnm_kwd"]),
			"dataset_id":    datasetID,
			"wiki_slug_kwd": common.FirstEngineString(row["slug_kwd"]),
		}
		if src := stringArray(row["source_chunk_ids"]); len(src) > 0 {
			chunk["source_chunk_ids"] = src
		}
		out.Chunks = append(out.Chunks, chunk)
		if docID != "" && !seenDoc[docID] {
			seenDoc[docID] = true
			out.DocAggs = append(out.DocAggs, map[string]interface{}{"doc_id": docID, "doc_name": common.FirstEngineString(row["docnm_kwd"])})
		}
	}
	return out, nil
}

func (s *engineWikiService) BackfillChunks(ctx context.Context, tenantID string, datasetIDs []string, chunkIDs []string) ([]map[string]interface{}, error) {
	if s.engine == nil || tenantID == "" || len(chunkIDs) == 0 {
		return nil, nil
	}
	const maxBackfill = 16
	seen := map[string]bool{}
	ids := make([]string, 0, len(chunkIDs))
	for _, id := range chunkIDs {
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
		if len(ids) >= maxBackfill {
			break
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	out := make([]map[string]interface{}, 0, len(ids))
	for _, id := range ids {
		raw, err := s.engine.GetChunk(ctx, tenantIndexName(tenantID), id, datasetIDs)
		if err != nil {
			continue
		}
		m, ok := raw.(map[string]interface{})
		if !ok {
			continue
		}
		// GetChunk rows also carry id/kb_id (ES shims id to _id; source["id"]
		// set in chunk.go:1991). Normalize to the agent chunk shape.
		out = append(out, map[string]interface{}{
			"chunk_id": common.FirstEngineString(m["id"]), "content_with_weight": common.FirstEngineString(m["content_with_weight"]),
			"doc_id": common.FirstEngineString(m["doc_id"]), "docnm_kwd": common.FirstEngineString(m["docnm_kwd"]),
			"dataset_id": common.FirstEngineString(m["kb_id"]),
		})
	}
	return out, nil
}

func stringArray(v interface{}) []string {
	if raw, ok := v.([]string); ok {
		return raw
	}
	arr, ok := v.([]interface{})
	if !ok {
		return nil
	}
	out := make([]string, 0, len(arr))
	for _, item := range arr {
		if s, ok := item.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

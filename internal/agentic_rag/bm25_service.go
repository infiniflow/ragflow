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

package agentic_rag

import (
	"cmp"
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"ragflow/internal/agent/runtime"
	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/engine"
	enginetypes "ragflow/internal/engine/types"
	"ragflow/internal/entity"
)

// Bm25Adapter backs search_bm25_chunks with pure lexical full-text (BM25)
// ranking: it issues engine Search requests carrying only a MatchTextExpr over
// the default tokenized fields (title_tks^2, title_sm_tks^2, important_*,
// question_tks^20, content_ltks^2, content_sm_ltks) — no dense vector, no
// fusion — so engines score with native BM25. Like GrepAdapter it is stateless
// and safe to share across goroutines.
type Bm25Adapter struct {
	docEngine engine.DocEngine
	// queryTokenizer, when set, converts each raw query into a TOKENIZED
	// MatchTextExpr before it reaches the engine. This mirrors the ingestion
	// side: content_ltks/content_sm_ltks are indexed with the ragflow NLP
	// tokenizer's stemmed/subword tokens ("mineralization" -> "mineraliza
	// tion"), while the fields' search analyzers are plain whitespace — a raw
	// query word whose stemmed form differs from its raw form ("mineralizer",
	// "mineralization") can therefore NEVER match its own indexed token
	// without this tokenization step.
	queryTokenizer QueryTokenizer
}

// QueryTokenizer converts a raw query string into a tokenized match
// expression over the tokenized fields, using the dataset language ("" =
// English). Implemented by the service/nlp QueryBuilder (the same tokenizer
// family the ingestion pipeline used).
type QueryTokenizer interface {
	Question(txt string, tbl string, minMatch float64, language string) (*enginetypes.MatchTextExpr, []string)
}

// datasetLanguages resolves the whole scope once per tool call. A single
// language is enough for engines with native analysis. Whitespace indexes
// need the same word forms that each dataset used at ingestion.
func (b *Bm25Adapter) datasetLanguages(ctx context.Context, ids []string) map[string]string {
	if b.queryTokenizer == nil || dao.DB == nil || len(ids) == 0 {
		return nil
	}
	kbs, err := dao.NewKnowledgebaseDAO().GetByIDs(ctx, dao.DB.Select("id", "language"), ids)
	if err != nil {
		return nil
	}

	languages := make(map[string]string, len(kbs))
	switch engine.Type(b.docEngine) {
	case engine.EngineElasticsearch, engine.EngineOpenSearch:
		for _, kb := range kbs {
			if kb != nil && kb.Language != nil {
				languages[kb.ID] = strings.TrimSpace(*kb.Language)
			}
		}
	default:
		language := entity.KnowledgebasesLanguage(kbs)
		for _, id := range ids {
			languages[id] = language
		}
	}
	return languages
}

type bm25QueryScope struct {
	ids   []string
	match *enginetypes.MatchTextExpr
}

// queryScopes tokenizes once per language. Different analyzers often emit
// the same expression (e.g. for a product number). Share the search in that
// case, preserving the caller's dataset order for ties.
func (b *Bm25Adapter) queryScopes(q string, topN int, ids []string, languages map[string]string) []bm25QueryScope {
	if len(ids) < 2 || len(languages) == 0 {
		language := ""
		if len(ids) == 1 {
			language = languages[ids[0]]
		}
		return []bm25QueryScope{{ids: ids, match: b.buildMatchExpr(q, topN, language)}}
	}
	// The tool accepts at most ten datasets. Compare the full expression,
	// including boosts and options, before sharing an engine request.
	var scopes []bm25QueryScope
	byLanguage := make(map[string]int)
	for _, id := range ids {
		lang := languages[id]
		key := strings.ToLower(lang)
		if key == "" {
			key = "english" // tokenizer.New defaults to English
		}
		pos, ok := byLanguage[key]
		if !ok {
			match := b.buildMatchExpr(q, topN, lang)
			pos = slices.IndexFunc(scopes, func(s bm25QueryScope) bool {
				return reflect.DeepEqual(s.match, match)
			})
			if pos < 0 {
				pos = len(scopes)
				scopes = append(scopes, bm25QueryScope{match: match})
			}
			byLanguage[key] = pos
		}
		scopes[pos].ids = append(scopes[pos].ids, id)
	}
	return scopes
}

// SetQueryBuilder attaches the query tokenizer. Called at boot, after
// nlp.InitQueryBuilderFromTokenizer has run.
func (b *Bm25Adapter) SetQueryBuilder(qt QueryTokenizer) {
	if b == nil {
		return
	}
	b.queryTokenizer = qt
}

// NewBm25Adapter wraps a doc engine behind the Bm25Service interface.
func NewBm25Adapter(docEngine engine.DocEngine) *Bm25Adapter {
	return &Bm25Adapter{docEngine: docEngine}
}

// SearchBm25 runs each query as an independent BM25 text match, then merges
// results by chunk id (first occurrence wins, preserving BM25-best order) and
// drops knowledge-compiled products and graph payloads, mirroring the other
// retrieval tools so the model always reads original document prose.
func (b *Bm25Adapter) SearchBm25(ctx context.Context, req runtime.Bm25Request) ([]runtime.RetrievalChunk, error) {
	if b == nil || b.docEngine == nil {
		return nil, runtime.ErrBm25ServiceMissing
	}
	queries := nonEmptyStrings(req.Queries)
	if len(queries) == 0 {
		return nil, fmt.Errorf("search_bm25_chunks: queries must contain at least one non-empty query")
	}
	topN := req.TopN
	if topN <= 0 {
		topN = searchChunksDefaultTopN
	}
	if topN > 50 {
		topN = 50
	}

	filter := map[string]interface{}{
		"available_int": 1,
		"must_not":      map[string]interface{}{"exists": "compile_kwd"},
	}
	if len(req.DocScope) > 0 {
		filter["doc_id"] = req.DocScope
	}

	// Use a derived engine context with no per-query timeout, same rationale
	// as Grep.
	ectx, ecancel := engineCallContext(ctx)
	defer ecancel()

	languages := b.datasetLanguages(ctx, req.DatasetIDs)
	tenants := DatasetTenants(ctx, req.DatasetIDs)
	seen := map[string]struct{}{}
	var merged []runtime.RetrievalChunk
	for _, q := range queries {
		scopes := b.queryScopes(q, topN, req.DatasetIDs, languages)
		rows, err := b.searchScopes(ectx, scopes, tenants, filter, topN)
		if err != nil {
			return nil, fmt.Errorf("search_bm25_chunks: query %q failed: %w", q, err)
		}
		for _, raw := range rows {
			if enginetypes.IsRetiredPageIndexRow(raw) {
				continue
			}
			id := runtime.FirstStringFromMap(raw, "id", "_id")
			if _, dup := seen[id]; dup {
				continue
			}
			content := contentWithWeightFromRaw(raw)
			if content == "" || isGraphChunkContent(content) {
				continue
			}
			seen[id] = struct{}{}
			merged = append(merged, runtime.RetrievalChunk{
				ID:           id,
				Content:      content,
				DocumentID:   runtime.StringFromMap(raw, "doc_id"),
				DocumentName: runtime.StringFromMap(raw, "docnm_kwd"),
				DatasetID:    runtime.StringFromMap(raw, "kb_id"),
				ChunkIndex:   runtime.IntFromMap(raw, "chunk_order_int"),
				PageNum:      runtime.IntFromMap(raw, "page_num_int"),
				Score:        floatFromMap(raw, "_score"),
			})
		}
	}
	return merged, nil
}

// searchScopes returns one ranked window per input query. Only the
// whitespace engines can produce multiple scopes, each with native BM25
// scores. Resolve indexes separately so a group's IDs stay with their owners.
func (b *Bm25Adapter) searchScopes(ctx context.Context, scopes []bm25QueryScope, tenants map[string]string, filter map[string]interface{}, topN int) ([]map[string]interface{}, error) {
	var rows []map[string]interface{}
	for _, scope := range scopes {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		indexes := indexNamesForTenants(tenants, scope.ids)
		if len(indexes) == 0 && len(scopes) > 1 {
			// An unresolved tenant must not suppress other, resolved scopes.
			continue
		}
		res, err := b.docEngine.Search(ctx, &enginetypes.SearchRequest{
			IndexNames:   indexes,
			KbIDs:        scope.ids,
			Limit:        topN,
			MatchExprs:   []interface{}{scope.match},
			Filter:       filter,
			SelectFields: grepChunksSelectFields,
		})
		if err != nil {
			return nil, err
		}
		if len(scopes) == 1 {
			return res.Chunks, nil
		}
		rows = append(rows, res.Chunks...)
	}
	// Stable ties keep the first scope and the engine order within it.
	slices.SortStableFunc(rows, func(a, b map[string]interface{}) int {
		return cmp.Compare(floatFromMap(b, "_score"), floatFromMap(a, "_score"))
	})
	return rows[:min(topN, len(rows))], nil
}

// floatFromMap returns m[key] as float64 when present and numeric.
func floatFromMap(m map[string]interface{}, key string) float64 {
	f, _ := common.ToFloat(m[key])
	return f
}

// buildMatchExpr converts a raw query into the match expression SearchBm25
// sends to the engine: tokenized via the attached QueryTokenizer when one is
// registered, otherwise the historical raw-text match.
func (b *Bm25Adapter) buildMatchExpr(q string, topN int, language string) *enginetypes.MatchTextExpr {
	if b == nil || b.queryTokenizer == nil {
		return &enginetypes.MatchTextExpr{MatchingText: q, TopN: topN}
	}
	expr, _ := b.queryTokenizer.Question(q, "", 0.0, language)
	if expr == nil {
		return &enginetypes.MatchTextExpr{MatchingText: q, TopN: topN}
	}
	// Question() hardcodes a topN of 100 for its own retrieval path; the
	// caller's topN governs here.
	expr.TopN = topN
	return expr
}

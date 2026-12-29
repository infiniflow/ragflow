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

package nlp

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/engine"
	"ragflow/internal/engine/types"
	"ragflow/internal/entity"
	"ragflow/internal/entity/models"
	"ragflow/internal/observability"
	"ragflow/internal/permission"
	"ragflow/internal/tokenizer"

	"go.uber.org/zap"
)

// Retrieval-side model failure markers: a gp- failover caller uses these to
// attribute an invocation failure to the model member behind the group rather
// than to the document engine or the request itself. Only model-side failures
// may flip a group member inactive.
var (
	// ErrEmbeddingModelSide wraps query-embedding failures from GetVector.
	ErrEmbeddingModelSide = errors.New("embedding model call failed")
	// ErrRerankModelSide wraps rerank scoring failures from Retrieval.
	ErrRerankModelSide = errors.New("rerank model call failed")
)

// RetrievalService provides retrieval search functionality
type RetrievalService struct {
	docEngine   engine.DocEngine
	documentDAO *dao.DocumentDAO
}

// NewRetrievalService creates a new RetrievalService with the given doc engine
func NewRetrievalService(docEngine engine.DocEngine, documentDAO *dao.DocumentDAO) *RetrievalService {
	return &RetrievalService{docEngine: docEngine, documentDAO: documentDAO}
}

// RetrievalRequest request for retrieval search
type RetrievalRequest struct {
	EvidenceQuery     string // Original question before expansion. Empty disables evidence ranking.
	DiversifyDatasets bool
	Question          string
	TenantIDs         []string
	KbIDs             []string
	DocIDs            []string
	// DocumentPermissionsChecked indicates the caller already scoped DocIDs.
	DocumentPermissionsChecked bool
	Page                       int
	PageSize                   int
	RerankCandidatesCount      *int
	KNNTopK                    *int
	KNNNumCandidates           *int
	SimilarityThreshold        *float64
	VectorSimilarityWeight     *float64
	RankFeature                *map[string]float64
	RerankModel                *models.RerankModel
	EmbeddingModel             *models.EmbeddingModel
	Aggs                       *bool
	Highlight                  *bool
	AllowDenseFallback         *bool
	Filter                     map[string]interface{}
	// VectorOnly, when true, runs the dense leg alone: no text match expression
	// and no fusion expression reach the engine, so the search is a pure kNN
	// whose filter is the scope conditions only. Set by callers that need to
	// bridge a wording gap the query's own words cannot cross; the scoring pass
	// then uses the engine's kNN score directly instead of re-scoring tokens.
	VectorOnly bool
	// SelectFields adds columns to the engine's _source projection, on top of the
	// defaults the search builds for itself. It EXTENDS rather than replaces: the
	// default list carries what the rerank pass and the result projection read
	// (content_with_weight, content_ltks, docnm_kwd, ...), so a replacement would
	// blank the text a caller displays and re-score every candidate as if no term
	// had matched. Callers use it for columns their own reader reads off the
	// returned chunk maps — e.g. the ontology digest's compiled-row columns,
	// which the default projection does not carry.
	SelectFields []string
	// Language is the dataset language ("" = English); diacritic-folding
	// languages (Slovak, Czech) fold the query so its tokens match index tokens.
	Language string
	// PromoteParents groups matching children before pagination in dataset search.
	PromoteParents bool
}

// appendSelectFields returns base plus the extra columns, keeping base's order
// and dropping duplicates: the engine receives this list as its _source filter,
// where a repeated column only inflates the request.
func appendSelectFields(base, extra []string) []string {
	if len(extra) == 0 {
		return base
	}
	seen := make(map[string]struct{}, len(base)+len(extra))
	out := make([]string, 0, len(base)+len(extra))
	for _, name := range append(append([]string{}, base...), extra...) {
		if name == "" {
			continue
		}
		if _, ok := seen[name]; ok {
			continue
		}
		seen[name] = struct{}{}
		out = append(out, name)
	}
	return out
}

func diversifyDatasets(indices []int, ids []string, fields map[string]map[string]any) []int {
	seen := make(map[string]bool)
	var rest []int
	first := indices[:0]
	for _, i := range indices {
		if i >= len(ids) {
			continue
		}
		id := common.FirstEngineString(fields[ids[i]]["kb_id"])
		if id == "" || seen[id] {
			rest = append(rest, i)
			continue
		}
		seen[id] = true
		first = append(first, i)
	}
	return append(first, rest...)
}

// Reuse the authorized search's keywords, which come from a map. Sort a
// copy before limiting them and include raw words for unstemmed indexes.
func evidenceTerms(question string, keywords []string) []string {
	// A standalone number can be an identifier. Keep it intact without
	// promoting incidental numbers extracted from longer questions.
	query := strings.TrimSpace(question)
	if query != "" && strings.IndexFunc(query, func(r rune) bool { return !unicode.IsDigit(r) }) < 0 {
		return []string{query}
	}
	tokens := slices.Clone(keywords)
	slices.Sort(tokens)
	var terms []string
	// Leave room for unstemmed words even on long questions: the analyzer
	// pass stops at eight tokens and the raw pass fills up to ten terms.
	add := func(text string, cap int) bool {
		term := strings.ToLower(strings.TrimSpace(text))
		switch term {
		case "制度", "标准", "规定", "公司", "员工", "请问", "帮我", "请帮", "请帮我", "一下", "查询", "查找", "帮忙", "请教", "please", "find", "show", "me",
			"多少", "有哪些", "介绍", "怎么办", "相关", "问题", "怎么做", "如何", "怎么", "什么", "哪些", "怎样", "是否", "可以", "需要", "the", "how", "what", "where", "can", "and", "for", "are", "with", "does", "from", "to", "is", "do", "my", "of", "in", "on":
			return false
		}
		if len(terms) >= cap || utf8.RuneCountInString(term) < 2 || !strings.ContainsFunc(term, unicode.IsLetter) || slices.Contains(terms, term) {
			return len(terms) >= cap
		}
		terms = append(terms, term)
		return len(terms) >= cap
	}
	for _, token := range tokens {
		if add(token, 8) {
			break
		}
	}
	// Analyze stems English words (company -> compani). Raw words recover the
	// unstemmed forms; CJK questions stay a single raw word here, with their
	// segmented vocabulary already covered by the analyzer tokens above.
	for _, word := range strings.FieldsFunc(question, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}) {
		if add(word, 10) {
			break
		}
	}
	return terms
}

// evidenceIndex matches whole words in space-delimited text while allowing
// matches inside continuous Han, kana and Hangul text.
func evidenceIndex(text, term string) int {
	if term == "" {
		return -1
	}
	word := func(r rune) bool {
		return (unicode.IsLetter(r) || unicode.IsDigit(r)) && !unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul)
	}
	first, _ := utf8.DecodeRuneInString(term)
	last, _ := utf8.DecodeLastRuneInString(term)
	for start := 0; start < len(text); {
		i := strings.Index(text[start:], term)
		if i < 0 {
			break
		}
		i += start
		before, _ := utf8.DecodeLastRuneInString(text[:i])
		after, _ := utf8.DecodeRuneInString(text[i+len(term):])
		if !(word(first) && word(before)) && !(word(last) && word(after)) {
			return i
		}
		start = i + 1
	}
	return -1
}

// evidenceText returns the lowercased text an evidence term is matched
// against. Elasticsearch/OpenSearch store analyzer tokens (stemmed, space
// separated) in content_ltks and title_tks, so matching the query's
// analyzed query terms against those fields keeps stemming consistent.
// Infinity maps the same fields to the raw text; an unchanged value falls back
// to the raw field.
func evidenceText(raw, analyzed string) string {
	if analyzed != "" && analyzed != raw {
		return strings.ToLower(analyzed)
	}
	return strings.ToLower(raw)
}

// evidenceBoost is applied only to the ordering score, never to the reported
// similarity or its threshold.
const evidenceBoost = 0.5

// evidenceRank boosts supported candidates without changing the reported
// similarity or its threshold. Exact questions take priority over partial hits.
// The caller supplies both analyzer tokens and unstemmed words, so backends
// that store analyzed tokens (Elasticsearch/OpenSearch) and backends that alias
// them to the raw text (Infinity) match the same vocabulary. Candidates with
// no lexical support keep their original score instead of being discarded.
func evidenceRank(question string, terms []string, chunk map[string]any, score float64) (float64, bool) {
	rawBody, _ := chunk["content_with_weight"].(string)
	rawTitle, _ := chunk["docnm_kwd"].(string)
	bodyTokens, _ := chunk["content_ltks"].(string)
	titleTokens, _ := chunk["title_tks"].(string)
	body := strings.ToLower(rawBody)
	evidenceBody := evidenceText(rawBody, bodyTokens)
	evidenceTitle := evidenceText(rawTitle, titleTokens)
	hits, early := 0, 0.0
	for _, term := range terms {
		if evidenceIndex(evidenceBody, term) >= 0 || evidenceIndex(evidenceTitle, term) >= 0 {
			hits++
			if pos := evidenceIndex(body, term); pos >= 0 {
				// Give a term at byte 64 half the weight of a heading match.
				early += 64 / float64(64+pos)
			}
		}
	}
	query := strings.ToLower(strings.TrimSpace(question))
	exact := evidenceIndex(body, query) >= 0
	if hits == 0 && !exact {
		return score, false
	}
	// Prefer matches visible near the start of a compact passage, but never
	// let the majority gate remove a semantically relevant vector hit.
	rank := score + evidenceBoost
	if len(terms) > 0 {
		rank += early / float64(len(terms))
	}
	if exact {
		return rank + 3, true
	}
	// Analyzers may split a short section label into single characters.
	// Prefer the most specific heading over the shared document title.
	var label string
	for line := range strings.SplitSeq(body, "\n") {
		if !strings.HasPrefix(line, "#") {
			break
		}
		fields := strings.Fields(line)
		if len(fields) > 1 {
			label = fields[len(fields)-1]
		}
	}
	if utf8.RuneCountInString(label) >= 2 && evidenceIndex(query, label) >= 0 {
		rank++
	}
	return rank, true
}

// SplitRetrievalDocIDs separates explicitly selected dataset products from
// ordinary document IDs. An empty document selection includes each selected
// dataset's products alongside its readable documents.
func SplitRetrievalDocIDs(datasetIDs, requestedIDs []string) (documentIDs, datasetProductIDs []string) {
	datasetSet := make(map[string]struct{}, len(datasetIDs))
	for _, datasetID := range datasetIDs {
		if datasetID != "" {
			datasetSet[datasetID] = struct{}{}
		}
	}

	if len(requestedIDs) == 0 {
		seenProducts := make(map[string]struct{}, len(datasetIDs))
		for _, datasetID := range datasetIDs {
			if datasetID == "" {
				continue
			}
			if _, seen := seenProducts[datasetID]; !seen {
				datasetProductIDs = append(datasetProductIDs, datasetID)
				seenProducts[datasetID] = struct{}{}
			}
		}
		return nil, datasetProductIDs
	}

	documentIDs = make([]string, 0, len(requestedIDs))
	seenDocuments := make(map[string]struct{}, len(requestedIDs))
	seenProducts := make(map[string]struct{}, len(requestedIDs))
	for _, requestedID := range requestedIDs {
		if requestedID == "" {
			continue
		}
		if _, isDatasetProduct := datasetSet[requestedID]; isDatasetProduct {
			if _, seen := seenProducts[requestedID]; !seen {
				datasetProductIDs = append(datasetProductIDs, requestedID)
				seenProducts[requestedID] = struct{}{}
			}
			continue
		}
		if _, seen := seenDocuments[requestedID]; !seen {
			documentIDs = append(documentIDs, requestedID)
			seenDocuments[requestedID] = struct{}{}
		}
	}
	return documentIDs, datasetProductIDs
}

// RetrievalResult result from retrieval search
type RetrievalResult struct {
	VectorDimension int `json:"-"` // Dimension of the embedding used for this query.
	Chunks          []map[string]interface{}
	DocAggs         []map[string]interface{} // Aggregated document counts, sorted by count desc
	Total           int64                    // Threshold-valid matches across the retrieval candidate set
}

// Retrieval window limits. They bound the candidate set one request may ask the
// shared doc engine (and the reranker) to score, so an oversized request cannot
// exhaust shared retrieval resources. The KNN limits mirror the HTTP validation
// in internal/handler/dataset.go, which only covers the dataset endpoints; this
// is the contract every other entry point (chat, agent tools, saved search
// configs) shares. maxRerankCandidates is 1024 because Dify retrieval defaults
// its window to top_k, which is itself capped at 1024.
const (
	maxRerankCandidates = 1024
	maxKNNTopK          = 2048
	maxKNNNumCandidates = 10000
)

// Retrieval performs hybrid search + reranking + pagination
// - Retrieve candidates for reranking
// - Perform reranking via scoreSearchResult()
// - Sort indices by score descending and filter by threshold
// - Require the page start offset to fall within RerankCandidatesCount
// - Support only the first page when a rerank model is configured
// - Calculate pagination to extract actual page returned from reranked results
// - Build chunks
// - Build document aggregation if specified
func (s *RetrievalService) Retrieval(ctx context.Context, req *RetrievalRequest) (result *RetrievalResult, err error) {
	defer observability.BeginRetrieval("retrieval")(&err)
	common.InfoCtx(ctx, "Retrieval START", zap.String("question", req.Question), zap.Int("page", req.Page), zap.Int("pageSize", req.PageSize))
	if req.Question == "" {
		return &RetrievalResult{Chunks: []map[string]interface{}{}, DocAggs: []map[string]interface{}{}, Total: 0}, nil
	}
	if !req.DocumentPermissionsChecked && permission.UserIDFromContext(ctx) != "" && len(req.KbIDs) > 0 {
		candidateDocIDs, datasetProductIDs := SplitRetrievalDocIDs(req.KbIDs, req.DocIDs)
		readableDocIDs, err := permission.ListReadableDocumentIDs(ctx, dao.DB, req.KbIDs, candidateDocIDs)
		if err != nil {
			return nil, fmt.Errorf("resolve readable documents: %w", err)
		}
		req.DocIDs = append(readableDocIDs, datasetProductIDs...)
		if len(req.DocIDs) == 0 {
			return &RetrievalResult{Chunks: []map[string]interface{}{}, DocAggs: []map[string]interface{}{}, Total: 0}, nil
		}
	}

	// Apply default values
	if req.KNNTopK == nil {
		req.KNNTopK = func() *int { v := 1024; return &v }()
	}
	if req.KNNNumCandidates == nil {
		req.KNNNumCandidates = func() *int { v := 2048; return &v }()
	}
	if req.SimilarityThreshold == nil {
		req.SimilarityThreshold = func() *float64 { v := 0.2; return &v }()
	}
	if req.VectorSimilarityWeight == nil {
		// A vector-only search is scored by vector similarity alone: no tokens
		// of the query are reliable signals there (the query is a description,
		// not a term list), so the default 0.3 vector weight would let token
		// coincidence re-rank a pure-vector result set.
		if req.VectorOnly {
			req.VectorSimilarityWeight = func() *float64 { v := 1.0; return &v }()
		} else {
			req.VectorSimilarityWeight = func() *float64 { v := 0.3; return &v }()
		}
	}
	if req.RankFeature == nil {
		req.RankFeature = &map[string]float64{"pagerank_fea": 10.0}
	}
	if req.Aggs == nil {
		req.Aggs = func() *bool { v := true; return &v }()
	}

	if req.Page <= 0 {
		req.Page = 1
	}
	if req.PageSize <= 0 {
		req.PageSize = 1
	}
	if req.RerankCandidatesCount == nil {
		req.RerankCandidatesCount = func() *int { v := 64; return &v }()
	}

	pageSize := req.PageSize
	rerankCandidatesCount := *req.RerankCandidatesCount
	// The page is valid while its start offset still falls inside the candidate
	// pool, i.e. (page-1)*pageSize < rerankCandidatesCount. Express that as a
	// division rather than a multiplication: req.Page-1 <= (rerankCandidatesCount-
	// 1)/pageSize. The previous form `page > rerankCandidatesCount/pageSize`
	// floored and rejected the last partial page; a multiplication form
	// `(page-1)*pageSize >= rerankCandidatesCount` would admit the partial page
	// but could overflow on an absurdly large page and then slice validIdx with
	// a negative offset (panic). The division form has neither problem.
	if rerankCandidatesCount <= 0 || req.Page-1 > (rerankCandidatesCount-1)/pageSize {
		return nil, fmt.Errorf("page(%d) * page_size(%d) exceeds rerank_candidates_count(%d); the requested page starts at or beyond the candidate pool", req.Page, pageSize, rerankCandidatesCount)
	}
	if rerankCandidatesCount > maxRerankCandidates {
		return nil, fmt.Errorf("rerank_candidates_count(%d) must not exceed %d", rerankCandidatesCount, maxRerankCandidates)
	}
	if *req.KNNTopK > maxKNNTopK {
		return nil, fmt.Errorf("knn_top_k(%d) must not exceed %d", *req.KNNTopK, maxKNNTopK)
	}
	if *req.KNNNumCandidates > maxKNNNumCandidates {
		return nil, fmt.Errorf("knn_num_candidates(%d) must not exceed %d", *req.KNNNumCandidates, maxKNNNumCandidates)
	}
	if req.RerankModel != nil && req.Page != 1 {
		return nil, fmt.Errorf("Pagination is not supported when rerank_mdl is specified. Please set page=1 to retrieve the top %d results.", pageSize)
	}
	// Request-scoped pool size (chat settings / tool arguments): without it a
	// shortfall is indistinguishable from a search that simply matched less.
	engineType := ""
	if s.docEngine != nil {
		engineType = s.docEngine.GetType()
	}
	common.InfoCtx(ctx, "Retrieval candidates",
		zap.Int("page", req.Page),
		zap.Int("pageSize", pageSize),
		zap.Int("rerankCandidatesCount", rerankCandidatesCount),
		zap.Int("knnTopK", *req.KNNTopK),
		zap.Int("knnNumCandidates", *req.KNNNumCandidates),
		zap.Float64("similarityThreshold", *req.SimilarityThreshold),
		zap.Float64("vectorSimilarityWeight", *req.VectorSimilarityWeight),
		zap.String("engine", engineType),
		zap.Bool("vectorOnly", req.VectorOnly))

	// Execute search via Search()
	searchReq := &RetrievalSearchRequest{
		TenantIDs:              req.TenantIDs,
		Question:               req.Question,
		KbIDs:                  req.KbIDs,
		DocIDs:                 req.DocIDs,
		Page:                   1,
		PageSize:               rerankCandidatesCount,
		KNNTopK:                *req.KNNTopK,
		KNNNumCandidates:       *req.KNNNumCandidates,
		RankFeature:            *req.RankFeature,
		EmbeddingModel:         req.EmbeddingModel,
		SimilarityThreshold:    *req.SimilarityThreshold,
		VectorSimilarityWeight: req.VectorSimilarityWeight,
		Highlight:              req.Highlight,
		AllowDenseFallback:     req.AllowDenseFallback,
		promoteParents:         req.PromoteParents,
		VectorOnly:             req.VectorOnly,
		Filter:                 req.Filter,
		SelectFields:           req.SelectFields,
		Language:               req.Language,
	}
	searchResult, err := s.Search(ctx, searchReq)
	if err != nil {
		if req.PromoteParents {
			if errors.Is(err, ErrEmbeddingModelSide) {
				return nil, &datasetSearchError{message: "query embedding failed", cause: err}
			}
			common.Warn("Failed to retrieve dataset candidates", zap.Error(err))
			return nil, &datasetSearchError{message: "candidate search failed, restart the search from page one", cause: err}
		}
		return nil, fmt.Errorf("search failed: %w", err)
	}
	// Prune deleted chunks
	searchResult, err = s.PruneDeletedChunks(ctx, searchResult)
	if err != nil {
		return nil, fmt.Errorf("PruneDeletedChunks failed: %w", err)
	}
	if searchResult.Total == 0 || len(searchResult.IDs) == 0 {
		return &RetrievalResult{Chunks: []map[string]interface{}{}, DocAggs: []map[string]interface{}{}, Total: 0}, nil
	}
	// Generated image descriptions must pass owner visibility before they are
	// sent to a remote reranker. Dropping an unverified family would change
	// page boundaries in promoted dataset searches.
	if err := s.filterImageDescriptionsBeforeScoring(ctx, searchResult, req.PromoteParents); err != nil {
		return nil, &datasetSearchError{message: "parent lookup failed, restart the search from page one", cause: err}
	}
	if searchResult.Total == 0 || len(searchResult.IDs) == 0 {
		return &RetrievalResult{Chunks: []map[string]interface{}{}, DocAggs: []map[string]interface{}{}, Total: 0}, nil
	}

	sim, termSimilarity, vectorSimilarity, err := s.scoreSearchResult(ctx, req, searchResult)
	if err != nil {
		return nil, err
	}
	if len(sim) == 0 {
		return &RetrievalResult{Chunks: []map[string]interface{}{}, DocAggs: []map[string]interface{}{}, Total: 0}, nil
	}

	// Sort indices (positions into search results) by score descending
	// After sorting by score descending, we process chunks in relevance order
	type idxScore struct {
		idx   int
		score float64
	}
	idxScores := make([]idxScore, 0, len(sim))
	var terms []string
	if req.EvidenceQuery != "" {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		terms = evidenceTerms(req.EvidenceQuery, searchResult.Keywords)
	}
	for i, s := range sim {
		if len(terms) > 0 && i < len(searchResult.IDs) {
			chunk := searchResult.Field[searchResult.IDs[i]]
			s, _ = evidenceRank(req.EvidenceQuery, terms, chunk, s)
		}
		idxScores = append(idxScores, idxScore{idx: i, score: s})
	}
	// Use SliceStable for deterministic ordering when scores are tied
	sort.SliceStable(idxScores, func(i, j int) bool {
		return idxScores[i].score > idxScores[j].score
	})

	// When vector_similarity_weight is 0, similarity_threshold is not meaningful for term-only scores
	postThreshold := *req.SimilarityThreshold
	if *req.VectorSimilarityWeight <= 0 {
		postThreshold = 0.0
	}
	// A VECTOR-ONLY search has already been floored by the engine's own kNN
	// similarity filter, so re-applying a threshold here buys nothing — and
	// costs everything when the score is the one this pipeline reads back: a
	// similarity that comes out 0 (absent from the hit's map, say) sends the
	// whole candidate set through the floor and the tool reports "0 hits" for a
	// corpus that certainly has neighbours. The engine's ranking is the truth
	// for this leg; keep it.
	if req.VectorOnly {
		postThreshold = 0.0
	}

	// Get valid indices where score >= postThreshold
	validIdx := make([]int, 0)
	for _, is := range idxScores {
		if sim[is.idx] >= postThreshold {
			validIdx = append(validIdx, is.idx)
		}
	}
	if len(validIdx) == 0 {
		return &RetrievalResult{Chunks: []map[string]interface{}{}, DocAggs: []map[string]interface{}{}, Total: 0}, nil
	}

	// A multi-dataset question can have disjoint vocabulary in each source.
	// Promote the first qualifying hit per requested dataset before slicing.
	if req.DiversifyDatasets {
		validIdx = diversifyDatasets(validIdx, searchResult.IDs, searchResult.Field)
	}

	dim := 0
	if searchResult.QueryVector != nil {
		dim = len(searchResult.QueryVector)
	}
	zeroVector := make([]float64, dim)
	for j := 0; j < dim; j++ {
		zeroVector[j] = 0.0
	}

	buildChunk := func(i int) map[string]any {
		if i < 0 || i >= len(searchResult.IDs) {
			return nil
		}
		chunkID := searchResult.IDs[i]
		chunk, exists := searchResult.Field[chunkID]
		if !exists {
			return nil
		}

		resultChunk := make(map[string]interface{})
		resultChunk["chunk_id"] = searchResult.storedID(chunkID)
		if v, ok := chunk["content_ltks"]; ok {
			resultChunk["content_ltks"] = v
		}
		if v, ok := chunk["content_with_weight"]; ok {
			resultChunk["content_with_weight"] = v
		}
		if v, ok := chunk["doc_id"]; ok {
			resultChunk["doc_id"] = v
		}
		if v, ok := chunk["docnm_kwd"]; ok {
			resultChunk["docnm_kwd"] = v
		}
		if v, ok := chunk["kb_id"]; ok {
			resultChunk["kb_id"] = v
		}
		if kind := common.FirstEngineString(chunk["compile_kwd"]); kind != "" {
			resultChunk["compile_kwd"] = kind
		}
		if ids := firstStringSlice(chunk["source_doc_ids"]); len(ids) > 0 {
			resultChunk["source_doc_ids"] = ids
		}
		if v, ok := chunk["important_kwd"]; ok {
			resultChunk["important_kwd"] = v
		}
		if v, ok := chunk["img_id"]; ok {
			resultChunk["image_id"] = v
		} else {
			resultChunk["image_id"] = ""
		}
		if refs, source := entity.StoredChunkImages(chunk); source != "" {
			resultChunk["source_image_id"] = source
		} else if len(refs) > 0 {
			resultChunk[entity.ChunkImageRefsKey] = refs
		}
		if v, ok := chunk["position_int"]; ok && v != nil {
			resultChunk["positions"] = v
		} else {
			resultChunk["positions"] = []interface{}{}
		}
		if v, ok := chunk["doc_type_kwd"]; ok && v != nil {
			if s, ok := v.(string); ok {
				if s == "" {
					// Infinity's whitespace-# analyzer returns empty string as [] in Python SDK
					// but as "" in Go SDK. Both Infinity and Elasticsearch paths normalize
					// to None on the Python side (the test converts [] to None), so use nil
					// here for parity instead of []interface{}{}.
					resultChunk["doc_type_kwd"] = nil
				} else {
					resultChunk["doc_type_kwd"] = s
				}
			} else if sliceVal, ok := v.([]interface{}); ok {
				if len(sliceVal) == 0 {
					resultChunk["doc_type_kwd"] = nil
				} else {
					resultChunk["doc_type_kwd"] = sliceVal
				}
			} else {
				resultChunk["doc_type_kwd"] = nil
			}
		} else {
			resultChunk["doc_type_kwd"] = nil
		}
		// row_id: row identifier (for structured data like tables)
		if v, ok := chunk["row_id()"]; ok {
			resultChunk["row_id"] = v
		}
		resultChunk["similarity"] = sim[i]
		resultChunk["term_similarity"] = termSimilarity[i]
		resultChunk["vector_similarity"] = vectorSimilarity[i]

		// Always set these fields even if empty, to match Python response format
		if v, ok := chunk["important_kwd"]; ok {
			resultChunk["important_kwd"] = v
		} else {
			resultChunk["important_kwd"] = []string{}
		}
		if v, ok := chunk["mom_id"]; ok {
			resultChunk["mom_id"] = v
		} else {
			resultChunk["mom_id"] = ""
		}
		if v, ok := chunk["row_id()"]; ok {
			resultChunk["row_id"] = v
		} else {
			resultChunk["row_id"] = nil
		}
		// Retrieval select fields omit tag_kwd, so the engine never returns it
		// here; keep the response key present as an empty slice.
		resultChunk["tag_kwd"] = []string{}

		vectorColumn := common.VectorColumnName(dim)
		if v, ok := chunk[vectorColumn]; ok {
			resultChunk["vector"] = v
		} else {
			resultChunk["vector"] = zeroVector
		}

		if searchResult.Highlight != nil {
			if highlightText, ok := searchResult.Highlight[chunkID]; ok {
				resultChunk["highlight"] = highlightText
			}
		}
		// A caller that projected extra columns asked the engine for them and must
		// get them back. The field-by-field view above mirrors the Python response
		// shape, so it would otherwise silently drop columns the engine did return:
		// the ABox digest reads type_kwd, name_kwd, prop_kwd, attr and
		// source_chunk_ids out of these rows, and losing them there empties the
		// digest's assertions and its citation counts. Only columns the caller
		// projected are passed through, so the default view is unchanged.
		for _, field := range req.SelectFields {
			if _, present := resultChunk[field]; present {
				continue
			}
			if v, ok := chunk[field]; ok {
				resultChunk[field] = v
			}
		}
		return resultChunk
	}

	var parents map[int]*datasetParent
	if req.PromoteParents {
		// Preserve the first valid family hit in evidence or dataset order.
		keepOrder := req.EvidenceQuery != "" || req.DiversifyDatasets
		validIdx, parents, err = s.rankDatasetParents(ctx, req.TenantIDs, searchResult, validIdx, sim, keepOrder)
		if err != nil {
			common.Warn("Failed to resolve dataset parents", zap.Error(err))
			return nil, &datasetSearchError{message: "parent lookup failed, restart the search from page one", cause: err}
		}
	}

	total := int64(len(validIdx))
	begin := min((req.Page-1)*pageSize, len(validIdx))
	end := min(begin+pageSize, len(validIdx))
	var filteredChunks []map[string]any
	for _, i := range validIdx[begin:end] {
		if parent, ok := parents[i]; ok {
			children := make([]map[string]any, 0, len(parent.children))
			for _, idx := range parent.children {
				children = append(children, buildChunk(idx))
			}
			var chunk map[string]any
			if parent.direct >= 0 {
				chunk = buildChunk(parent.direct)
			} else {
				chunk = parentChunk(searchResult.parentKey(i), parent.row)
			}
			if parent.matches != nil {
				maps.Copy(chunk, parent.matches)
			} else if refs := entity.StoredChunkImageRefs(parent.row); len(refs) > 0 {
				chunk[entity.ChunkImageRefsKey] = refs
			}
			if visibleImageOwner(chunk, parent.row) {
				selectBestImageHit(chunk, children)
			} else {
				aggregateParent(chunk, parent.row, children, engine.Type(s.docEngine) == engine.EngineElasticsearch)
			}
			filteredChunks = append(filteredChunks, chunk)
		} else if chunk := buildChunk(i); chunk != nil {
			filteredChunks = append(filteredChunks, chunk)
		}
	}
	common.InfoCtx(ctx, "Pagination result info", zap.Int("totalValid", len(validIdx)), zap.Int("begin", begin),
		zap.Int("end", end), zap.Int("chunkCount", len(filteredChunks)), zap.Float64("postThreshold", postThreshold))

	docAggs := []map[string]interface{}{}
	if req.Aggs != nil && *req.Aggs {
		docAggs = aggregateDocuments(searchResult, validIdx)
	}

	return &RetrievalResult{
		VectorDimension: dim,
		Chunks:          filteredChunks,
		DocAggs:         docAggs,
		Total:           total,
	}, nil
}

// aggregateDocuments groups all matching chunks independently of pagination.
func aggregateDocuments(searchResult *RetrievalSearchResult, validIdx []int) []map[string]interface{} {
	type docAggKey struct {
		docID   string
		docName string
	}
	docAggsMap := make(map[docAggKey]struct {
		docName string
		count   int
	})
	for _, i := range validIdx {
		if i < 0 || i >= len(searchResult.IDs) {
			continue
		}
		chunkID := searchResult.IDs[i]
		chunk, exists := searchResult.Field[chunkID]
		if !exists {
			continue
		}
		docName := ""
		docID := ""
		if v, ok := chunk["docnm_kwd"].(string); ok {
			docName = v
		}
		if v, ok := chunk["doc_id"].(string); ok {
			docID = v
		}
		if kbID, _ := chunk["kb_id"].(string); docID != "" && docID == kbID {
			continue
		}
		key := docAggKey{docID: docID}
		if docID == "" {
			// Preserve name-based grouping for chunks without a document ID.
			key.docName = docName
		}
		if entry, exists := docAggsMap[key]; exists {
			entry.count++
			docAggsMap[key] = entry
		} else {
			docAggsMap[key] = struct {
				docName string
				count   int
			}{docName: docName, count: 1}
		}
	}

	// Sort by count descending
	type docAggEntry struct {
		docName string
		docID   string
		count   int
	}
	docAggsList := make([]docAggEntry, 0, len(docAggsMap))
	for key, entry := range docAggsMap {
		docAggsList = append(docAggsList, docAggEntry{docName: entry.docName, docID: key.docID, count: entry.count})
	}
	sort.Slice(docAggsList, func(i, j int) bool {
		return docAggsList[i].count > docAggsList[j].count
	})

	docAggs := make([]map[string]interface{}, 0, len(docAggsList))
	for _, entry := range docAggsList {
		docAggs = append(docAggs, map[string]interface{}{
			"doc_name": entry.docName,
			"doc_id":   entry.docID,
			"count":    entry.count,
		})
	}
	return docAggs
}

type completeKNNScorer interface {
	CompleteKNNScores(ctx context.Context, chunks []map[string]any, queryVector []float64, topK int) (map[string]any, error)
}

// scoreSearchResult computes the per-chunk term, vector, and fused
// similarity scores for a search result, reranking through the configured
// model when the engine does not fuse natively.
func (s *RetrievalService) scoreSearchResult(ctx context.Context, req *RetrievalRequest, searchResult *RetrievalSearchResult) ([]float64, []float64, []float64, error) {
	// sim = tkWeight*tsim + vtWeight*vsim
	vtWeight := *req.VectorSimilarityWeight
	tkWeight := 1.0 - vtWeight
	qb := GetQueryBuilder()
	useInfinity := s.docEngine.GetType() == string(engine.EngineInfinity)
	useOceanBase := engine.IsOceanBaseFamily(s.docEngine.GetType())
	// Vastbase fusion returns a single fused score per chunk, so the
	// tsim/vsim decomposition below needs the local rerank — same as OB.
	useVastbase := engine.IsVastbase(s.docEngine.GetType())

	if req.RerankModel != nil && searchResult.Total > 0 {
		sim, tsim, vsim, rerankErr := RerankByModel(
			ctx,
			req.RerankModel,
			searchResult.Chunks,
			searchResult.IDs,
			searchResult.Field,
			req.Question,
			tkWeight,
			vtWeight,
			"content_ltks",
			qb,
			*req.RankFeature,
			req.Language,
		)
		if rerankErr != nil {
			// Attribute the failure to the rerank model, not to the document
			// engine: a gp- failover caller uses the marker to decide whether
			// a group member should be flipped.
			return sim, tsim, vsim, fmt.Errorf("%w: rerank failed: %w", ErrRerankModelSide, rerankErr)
		}
		return sim, tsim, vsim, nil
	}

	if useInfinity {
		sim := make([]float64, len(searchResult.IDs))
		for i, id := range searchResult.IDs {
			if chunk, ok := searchResult.Field[id]; ok {
				if score, ok := chunk["_score"].(float64); ok {
					sim[i] = score
				} else if score, ok := chunk["SCORE"].(float64); ok {
					sim[i] = score
				} else if score, ok := chunk["SIMILARITY"].(float64); ok {
					sim[i] = score
				}
			}
		}
		return sim, sim, sim, nil
	}

	if useOceanBase || useVastbase || (s.docEngine.GetType() == string(engine.EngineOpenGauss) && !req.VectorOnly) {
		sim, tsim, vsim := RerankStandard(
			searchResult.Chunks,
			nil,
			searchResult.QueryVector,
			req.Question,
			tkWeight,
			vtWeight,
			"content_ltks",
			qb,
			*req.RankFeature,
			req.Language,
		)
		return sim, tsim, vsim, nil
	}

	if req.VectorOnly {
		// The engine's kNN search already ranked these chunks by vector
		// similarity, so the second-pass KNNScores round trip would recompute
		// exactly the same numbers — one extra search request per query for
		// nothing. Report the engine score as the similarity, term similarity
		// as zero (there is no term signal in a vector-only request), and let
		// the caller's sort keep the engine order.
		//
		// The score is read from the CHUNK maps, not from searchResult.Field:
		// Field carries only the requested SelectFields (the engine's GetFields
		// copies exactly those), so a "_score" lookup there yields nothing and
		// every similarity would come out 0 — which the caller's threshold then
		// filters away wholesale (observed as a 0-hit pure-vector search over a
		// corpus that certainly holds neighbours).
		scores := make(map[string]float64, len(searchResult.Chunks))
		for _, chunk := range searchResult.Chunks {
			id, _ := chunk["id"].(string)
			if id == "" {
				if alt, ok := chunk["_id"].(string); ok {
					id = alt
				}
			}
			if id == "" {
				continue
			}
			for _, key := range []string{"_score", "SCORE", "SIMILARITY"} {
				if score, ok := chunk[key].(float64); ok {
					scores[id] = score
					break
				}
			}
		}
		sim := make([]float64, len(searchResult.IDs))
		for i, id := range searchResult.IDs {
			sim[i] = scores[id]
		}
		// A dense-only request has no scored bool query, so the engine never
		// applies its rank_feature clauses; the rank features have to be added
		// here to reach the similarity at all.
		// The boost mutates sim, so vector_similarity is sampled first.
		rawSim := slices.Clone(sim)
		sim = applyRankFeatureScoresForIDs(searchResult.IDs, searchResult.Field, sim, *req.RankFeature)
		return sim, make([]float64, len(sim)), rawSim, nil
	}

	// Switching to local scores between pages can change which children pass the threshold.
	scorer, supportsCompleteKNN := s.docEngine.(completeKNNScorer)
	requireCompleteKNN := req.PromoteParents && supportsCompleteKNN
	var knnScores map[string]float64
	// Keyword-only promoted retrieval has no vector signal to score. Keep
	// the term scores and zero vector contribution without a second KNN pass.
	if !requireCompleteKNN || len(searchResult.QueryVector) > 0 {
		scoreKNN := s.docEngine.KNNScores
		if requireCompleteKNN {
			scoreKNN = scorer.CompleteKNNScores
		}
		knnResult, err := scoreKNN(ctx, searchResult.Chunks, searchResult.QueryVector, len(searchResult.IDs))
		if err != nil {
			if requireCompleteKNN {
				return nil, nil, nil, &datasetSearchError{message: "candidate scoring failed, restart the search from page one", cause: err}
			}
			common.Warn("KNNScores failed for ES, falling back to local computation", zap.Error(err))
			sim, tsim, vsim := RerankStandard(
				searchResult.Chunks,
				nil,
				searchResult.QueryVector,
				req.Question,
				tkWeight,
				vtWeight,
				"content_ltks",
				qb,
				*req.RankFeature,
				req.Language,
			)
			return sim, tsim, vsim, nil
		}
		knnScores = s.docEngine.GetScores(knnResult)
		if requireCompleteKNN {
			for _, id := range searchResult.IDs {
				score, ok := knnScores[id]
				if !ok || math.IsNaN(score) || math.IsInf(score, 0) {
					return nil, nil, nil, &datasetSearchError{
						message: "candidate scoring failed, restart the search from page one",
						cause:   errors.New("incomplete KNN scores: missing or invalid candidate score"),
					}
				}
			}
		}
	}
	sim, tsim, vsim := RerankWithKNN(
		ctx,
		searchResult.Chunks,
		searchResult.IDs,
		searchResult.Field,
		knnScores,
		req.Question,
		tkWeight,
		vtWeight,
		"content_ltks",
		qb,
		*req.RankFeature,
		req.Language,
	)
	return sim, tsim, vsim, nil
}

// RetrievalSearchRequest is the request struct for RetrievalService.Search()
type RetrievalSearchRequest struct {
	Question            string
	TenantIDs           []string
	KbIDs               []string
	DocIDs              []string
	KNNTopK             int
	KNNNumCandidates    int
	Page                int
	PageSize            int
	Sort                bool
	Highlight           *bool
	SimilarityThreshold float64
	// VectorOnly runs the dense leg alone (see RetrievalRequest.VectorOnly):
	// no text match expression and no fusion expression are sent, so the
	// engine's kNN filter carries the scope conditions only.
	VectorOnly             bool
	RankFeature            map[string]float64
	Filter                 map[string]interface{}
	EmbeddingModel         *models.EmbeddingModel
	VectorSimilarityWeight *float64
	AllowDenseFallback     *bool
	promoteParents         bool
	// SelectFields extends the engine's _source projection; see
	// RetrievalRequest.SelectFields for the contract.
	SelectFields []string
	// Language is the dataset language ("" = English).
	Language string
}

func buildInfinityFusionExpr(topn int, vectorSimilarityWeight *float64) *types.FusionExpr {
	vectorWeight := 0.3
	if vectorSimilarityWeight != nil {
		vectorWeight = *vectorSimilarityWeight
	}
	termWeight := math.Round((1.0-vectorWeight)*10000) / 10000

	return &types.FusionExpr{
		Method: "weighted_sum",
		TopN:   topn,
		FusionParams: map[string]interface{}{
			"weights": fmt.Sprintf("%g,%g", termWeight, vectorWeight),
		},
	}
}

func buildRetrievalFusionExpr(docEngineType string, topn int, vectorSimilarityWeight *float64) *types.FusionExpr {
	if docEngineType == string(engine.EngineInfinity) {
		return buildInfinityFusionExpr(topn, vectorSimilarityWeight)
	}

	// Every backend except Infinity uses this fixed pair so the first search
	// acts as a vector recall pass and the caller's vector_similarity_weight is
	// applied afterwards by RerankWithKNN (tkWeight = 1-vw, vtWeight = vw).
	// Feeding vector_similarity_weight in here would rank the window by BM25
	// and cut a different top-N candidate set.
	return &types.FusionExpr{
		Method: "weighted_sum",
		TopN:   topn,
		FusionParams: map[string]interface{}{
			"weights": esFusionWeights,
		},
	}
}

// esFusionWeights is the fixed fusion weight pair used for every non-Infinity
// backend. 0.001 rather than 0 keeps a lexical leg for engines that reject a
// zero weight.
const esFusionWeights = "0.001,1"

// minMatch returns 0 when vector_similarity_weight >= 0.8 and withMatch
// otherwise: a search that is almost entirely vector-weighted asks the text
// leg for nothing in particular, so its keyword query matches on any term
// instead of a share of them (0.3 first, 0.1 on the looser retry).
func minMatch(vectorSimilarityWeight *float64, withMatch float64) float64 {
	if vectorSimilarityWeight != nil && *vectorSimilarityWeight >= 0.8 {
		return 0.0
	}
	return withMatch
}

type RetrievalSearchResult struct {
	originalIDs map[string]string                 // Maps dataset-scoped hit keys back to public chunk IDs.
	Chunks      []map[string]interface{}          // Search results
	Total       int64                             // Total number of matches
	QueryVector []float64                         // Query vector (for hybrid search, used in reranking)
	Highlight   map[string]string                 // Highlighted snippets (chunk_id -> highlighted text)
	Field       map[string]map[string]interface{} // ID -> chunk mapping
	IDs         []string                          // Ordered list of chunk IDs
	Keywords    []string                          // Keywords from query
	Aggregation []map[string]interface{}          // Doc aggregation by field
	Options     map[string]interface{}            // Engine-specific options (e.g., total from get_total)
	IndexNames  []string                          // Index names for second-pass queries (e.g., KNN scores)
}

func (r *RetrievalSearchResult) storedID(key string) string {
	if original, ok := r.originalIDs[key]; ok {
		return original
	}
	return key
}

// scopeDatasetHits gives duplicate chunk IDs distinct keys for ranking, filtering
// and highlighting. Keep the stored IDs for citations in the API response.
func scopeDatasetHits(chunks []map[string]interface{}) ([]map[string]interface{}, map[string]string) {
	counts := make(map[string]int, len(chunks))
	for _, chunk := range chunks {
		id, _ := chunk["id"].(string)
		counts[id]++
	}
	if len(counts) == len(chunks) {
		return chunks, nil
	}
	hits := slices.Clone(chunks)
	originals := make(map[string]string)
	for i, chunk := range chunks {
		id, _ := chunk["id"].(string)
		if counts[id] > 1 {
			key := common.FirstEngineString(chunk["kb_id"]) + "\x00" + id
			hits[i] = maps.Clone(chunk)
			hits[i]["id"] = key
			originals[key] = id
		}
	}
	return hits, originals
}

// Search performs search based on question and EmbeddingModel:
// - Empty question: list data matching filters, optionally sorted
// - Non-empty question, no EmbeddingModel: fulltext search only
// - Non-empty question, with EmbeddingModel: hybrid search (fulltext + vector + fusion)
//
// Hybrid search path retries with lower thresholds if no results found.
func (s *RetrievalService) Search(ctx context.Context, req *RetrievalSearchRequest) (*RetrievalSearchResult, error) {
	if req.Highlight == nil {
		req.Highlight = func() *bool { v := false; return &v }()
	}
	if req.AllowDenseFallback == nil {
		req.AllowDenseFallback = new(true)
	}
	filters := req.GetFilters()
	if _, ok := filters["available_int"]; !ok {
		filters["available_int"] = 1
	}
	pg := max(req.Page-1, 0)
	knnTopK := req.KNNTopK
	if knnTopK <= 0 {
		knnTopK = 1024
	}
	numCandidates := req.KNNNumCandidates
	if numCandidates <= 0 {
		numCandidates = 2048
	}
	// Result pagination is independent of the KNN candidate pool size.
	pageSize := req.PageSize
	if pageSize <= 0 {
		pageSize = common.DefaultPageSize
	}
	limit := pageSize

	// Build Source field list
	src := []string{
		"docnm_kwd", "content_ltks", "kb_id", "img_id", "extra", "title_tks", "important_kwd", "position_int",
		"doc_id", "chunk_order_int", "page_num_int", "top_int", "create_timestamp_flt", "type_kwd", "knowledge_graph_kwd",
		// Fields the projection below reads off each chunk. This list IS the ES
		// _source filter, so omitting one returns it empty even though the
		// document carries it: content_with_weight is the text the caller
		// displays, doc_type_kwd marks image/table chunks, mom_id is what promotes
		// child fragments to their parent, row_id() the table row identity.
		"content_with_weight", "doc_type_kwd", "mom_id", "row_id()",
		"compile_kwd", "scope_kwd", "source_doc_ids", "toc_kwd",
		// Generated questions: question_tks feeds the reranker's term input (×6),
		// question_kwd is what the dataset search API reports as "questions".
		"question_tks", "question_kwd",
		// Rank-feature inputs. The reranker reads them off searchResult.Field,
		// which is the engine's projection of exactly this list, so leaving them
		// out would score every chunk at pagerank 0 and drop the tag-feature
		// weight entirely.
		common.PAGERANK_FLD, common.TAG_FLD,
		"_score",
	}
	// Caller-requested columns ride along with the defaults; see
	// RetrievalRequest.SelectFields for why this extends rather than replaces.
	src = appendSelectFields(src, req.SelectFields)

	kwds := make(map[string]struct{})

	// Build base engine request with common fields.
	searchRequest := &types.SearchRequest{
		IndexNames:           buildIndexNames(req.TenantIDs),
		KbIDs:                req.KbIDs,
		Offset:               pg * pageSize,
		Limit:                limit,
		Filter:               filters,
		SelectFields:         src,
		RejectPartialResults: req.promoteParents,
	}

	// queryVector tracks the query vector for reranking
	var engineResult *types.SearchResult
	var queryVector []float64
	var err error

	if req.Question == "" {
		// Empty question
		if req.Sort {
			searchRequest.OrderBy = &types.OrderByExpr{}
			searchRequest.OrderBy.Asc("chunk_order_int").Asc("page_num_int").Asc("top_int").Desc("create_timestamp_flt")
		}
		searchRequest.MatchExprs = []interface{}{}
		engineResult, err = s.docEngine.Search(ctx, searchRequest)
		if err != nil {
			return nil, fmt.Errorf("search failed: %w", err)
		}
	} else {
		// Non-empty question

		// Compute keywords via QueryBuilder
		matchText, keywords := GetQueryBuilder().Question(req.Question, "", minMatch(req.VectorSimilarityWeight, 0.3), req.Language)
		for _, k := range keywords {
			kwds[k] = struct{}{}
		}

		// Check if EmbeddingModel is available
		if req.EmbeddingModel == nil {
			// Keyword-only search
			searchRequestWithRank := *searchRequest
			searchRequestWithRank.MatchExprs = []interface{}{matchText}
			searchRequestWithRank.RankFeature = req.RankFeature

			engineResult, err = s.docEngine.Search(ctx, &searchRequestWithRank)
			if err != nil {
				return nil, fmt.Errorf("search failed: %w", err)
			}
			queryVector = nil
		} else {
			// Compute question vector via GetVector
			similarityForGetVector := req.SimilarityThreshold
			if similarityForGetVector <= 0 {
				similarityForGetVector = 0.1
			}
			matchDense, err := s.GetVector(ctx, req.Question, req.EmbeddingModel, knnTopK, numCandidates, similarityForGetVector)
			if err != nil {
				return nil, fmt.Errorf("GetVector failed: %w", err)
			}
			denseTemplate := cloneDenseExpr(matchDense)

			// Execute search with fusion — unless this is a VECTOR-ONLY
			// request, which must reach the engine as a dense-only search: an
			// empty text expression is what keeps the BM25 clause out of the
			// kNN's filter (see the engine's query builder), and no fusion
			// expression means no weighted-sum step over a leg that does not
			// exist.
			var fusionExpr *types.FusionExpr
			if !req.VectorOnly {
				fusionExpr = buildRetrievalFusionExpr(s.docEngine.GetType(), knnTopK, req.VectorSimilarityWeight)
			}

			// Non-Infinity engines need the stored vector for local rerank scoring;
			// Infinity ranks via SIMILARITY and projects vectors only when requested.
			searchSrc := make([]string, len(searchRequest.SelectFields))
			copy(searchSrc, searchRequest.SelectFields)
			driverType := s.docEngine.GetType()
			if driverType == string(engine.EngineElasticsearch) || driverType == string(engine.EngineOpenSearch) || engine.IsOceanBaseFamily(driverType) || engine.IsVastbase(driverType) || driverType == string(engine.EngineOpenGauss) {
				searchSrc = append(searchSrc, matchDense.VectorColumnName)
			}

			searchRequest.SelectFields = searchSrc
			if req.VectorOnly || matchText == nil {
				// Dense leg alone. The engine then builds a kNN query whose
				// filter is the scope conditions only — no BM25 clause, so the
				// result set is not restricted to chunks that contain the
				// query's words.
				searchRequest.MatchExprs = []interface{}{matchDense}
			} else {
				searchRequest.MatchExprs = []interface{}{matchText, matchDense, fusionExpr}
			}
			searchRequest.RankFeature = req.RankFeature

			engineResult, err = s.docEngine.Search(ctx, searchRequest)
			if err != nil {
				return nil, fmt.Errorf("search failed: %w", err)
			}
			// If the result is empty, retry with relaxed conditions. Every leg
			// keeps at least one MATCH expression: without one Infinity cannot
			// project a score (error 3013) and every similarity reads back as 0.0.
			//
			// No filter-only fallback, deliberately, even for a document scope:
			// unscored rows carry no relevance and were fed to an LLM as context.
			// Callers that want a document's chunks use ChunkService.List.
			if engineResult.Total == 0 {
				if req.VectorOnly || matchText == nil {
					if *req.AllowDenseFallback {
						common.Debug("Retrieval dense-only fallback after empty initial search")
						engineResult, err = s.searchDenseOnly(ctx, searchRequest, denseTemplate)
						if err != nil {
							return nil, fmt.Errorf("dense-only fallback failed: %w", err)
						}
					}
				} else {
					// Retry with lower min_match (0.1 vs default 0.3) and lower
					// vector similarity threshold (0.17 vs default 0.1-0.2).
					// This provides a second chance for queries that were too
					// strict on the first attempt.
					relaxedText, _ := GetQueryBuilder().Question(req.Question, "qa", minMatch(req.VectorSimilarityWeight, 0.1), req.Language)
					matchDense = cloneDenseExpr(denseTemplate)
					matchDense.ExtraOptions["similarity"] = 0.17
					if relaxedText == nil {
						searchRequest.MatchExprs = []interface{}{matchDense}
					} else {
						searchRequest.MatchExprs = []interface{}{relaxedText, matchDense, fusionExpr}
					}
					searchRequest.RankFeature = req.RankFeature

					engineResult, err = s.docEngine.Search(ctx, searchRequest)
					if err != nil {
						return nil, fmt.Errorf("search retry failed: %w", err)
					}
					// Zero-only by design: any lexical hit keeps the existing hybrid candidate semantics.
					if engineResult.Total == 0 && relaxedText != nil && *req.AllowDenseFallback {
						common.Debug("Retrieval dense-only fallback after empty hybrid retries")
						engineResult, err = s.searchDenseOnly(ctx, searchRequest, denseTemplate)
						if err != nil {
							return nil, fmt.Errorf("dense-only fallback failed: %w", err)
						}
					}
				}
			}

			queryVector = matchDense.EmbeddingData
		}

		// Build kwds from keywords with fine-grained tokenization
		tok := tokenizer.New(req.Language)
		for _, k := range keywords {
			kwds[k] = struct{}{}
			fgToken, _ := tok.FineGrainedTokenize(k)
			for kk := range strings.FieldsSeq(fgToken) {
				if len(kk) < 2 {
					continue
				}
				if _, ok := kwds[kk]; ok {
					continue
				}
				kwds[kk] = struct{}{}
			}
		}
	}

	searchResult := engineResult
	// The window the engine was asked for vs what it returned, together with what
	// it was asked FOR: a shortfall is indistinguishable from a narrower query
	// without both, and it is what a caller sees as a thin candidate pool (the ES
	// backend is asked for rerankCandidatesCount candidates, see "Retrieval
	// candidates"). The query is read off MatchExprs — the expressions that
	// actually went to the engine — so the retries that re-ask with a lower
	// minimum_should_match are reported as issued.
	if searchResult != nil {
		engineQuery := ""
		if len(searchRequest.MatchExprs) > 0 {
			if mt, ok := searchRequest.MatchExprs[0].(*types.MatchTextExpr); ok && mt != nil {
				engineQuery = mt.MatchingText
			}
		}
		knnTopN, knnExtra := 0, map[string]interface{}(nil)
		if len(searchRequest.MatchExprs) > 1 {
			if de, ok := searchRequest.MatchExprs[1].(*types.MatchDenseExpr); ok && de != nil {
				knnTopN, knnExtra = de.TopN, de.ExtraOptions
			}
		}
		common.InfoCtx(ctx, "Search window",
			zap.Int("limit", limit), zap.Int("offset", pg*pageSize),
			zap.Int("engineChunks", len(searchResult.Chunks)), zap.Int64("engineTotal", searchResult.Total),
			zap.Strings("indexNames", searchRequest.IndexNames),
			zap.Int("matchExprs", len(searchRequest.MatchExprs)),
			zap.String("query", engineQuery),
			zap.Any("searchFilters", filters),
			zap.Any("requestFilter", req.Filter),
			zap.Strings("docIDs", req.DocIDs),
			zap.Int("knnTopN", knnTopN), zap.Any("knnExtra", knnExtra))
	}
	// Python PageIndex TOC chunks were stored as unavailable, but an older
	// document status update may have made them searchable.
	hitCount := len(searchResult.Chunks)
	searchResult.Chunks = slices.DeleteFunc(searchResult.Chunks, types.IsRetiredPageIndexRow)
	searchResult.Total = max(0, searchResult.Total-int64(hitCount-len(searchResult.Chunks)))
	hits := searchResult.Chunks
	var originalIDs map[string]string
	engineType := engine.Type(s.docEngine)
	infinityPage := req.promoteParents && engineType == engine.EngineInfinity
	if infinityPage || engineType == engine.EngineOpenGauss {
		hits, originalIDs = scopeDatasetHits(hits)
	}
	if infinityPage && originalIDs != nil {
		// Infinity ranks hits before returning them. Keep the first row for
		// each table-local ID before GetFields can overwrite its score.
		seen := make(map[string]bool, len(hits))
		hits = slices.DeleteFunc(hits, func(hit map[string]any) bool {
			id, _ := hit["id"].(string)
			if seen[id] {
				return true
			}
			seen[id] = true
			return false
		})
	}
	ids := s.docEngine.GetChunkIDs(hits)
	common.Info("GetChunkIDs result", zap.Int("count", len(ids)), zap.Strings("ids", ids))

	// Build Keywords list from kwds set
	keywordsList := make([]string, 0, len(kwds))
	for k := range kwds {
		keywordsList = append(keywordsList, k)
	}

	fieldMap := s.docEngine.GetFields(hits, src)
	common.Info("GetFields result", zap.Int("count", len(fieldMap)), zap.Strings("keys", func() []string {
		keys := make([]string, 0, len(fieldMap))
		for k := range fieldMap {
			keys = append(keys, k)
		}
		return keys
	}()), zap.Strings("ids_from_GetDocIDs", ids))

	// Build Aggregation
	aggregation := s.docEngine.GetAggregation(hits, "docnm_kwd")

	// Build Highlight using GetHighlight
	highlight := make(map[string]string)
	if *req.Highlight {
		highlight = s.docEngine.GetHighlight(hits, keywordsList, "content_with_weight")
	}

	return &RetrievalSearchResult{
		Chunks:      hits,
		originalIDs: originalIDs,
		Total:       searchResult.Total,
		QueryVector: queryVector,
		Highlight:   highlight,
		Field:       fieldMap,
		IDs:         ids,
		Keywords:    keywordsList,
		Aggregation: aggregation,
		IndexNames:  searchRequest.IndexNames,
	}, nil
}

// searchDenseOnly re-runs the request with the dense leg alone and the vector
// floor dropped to 0.17. Unlike a filter-only query, a lone MATCH VECTOR still
// projects a score.
func (s *RetrievalService) searchDenseOnly(ctx context.Context, searchRequest *types.SearchRequest, denseTemplate *types.MatchDenseExpr) (*types.SearchResult, error) {
	matchDense := cloneDenseExpr(denseTemplate)
	matchDense.ExtraOptions["similarity"] = 0.17
	searchRequest.MatchExprs = []any{matchDense}
	return s.docEngine.Search(ctx, searchRequest)
}

func cloneDenseExpr(source *types.MatchDenseExpr) *types.MatchDenseExpr {
	clone := *source
	clone.EmbeddingData = slices.Clone(source.EmbeddingData)
	clone.ExtraOptions = maps.Clone(source.ExtraOptions)
	return &clone
}

// GetVector computes query vector and returns MatchDenseExpr for hybrid search
func (s *RetrievalService) GetVector(ctx context.Context, txt string, embModel *models.EmbeddingModel, knnTopK, numCandidates int, similarity float64) (result *types.MatchDenseExpr, err error) {
	defer observability.BeginRetrieval("retrieval_embedding")(&err)
	embeddingConfig := &models.EmbeddingConfig{
		Dimension: 0,
	}
	// Query: true selects the asymmetric query encoding (Cohere search_query /
	// Voyage query / Jina retrieval.query / NVIDIA query). Embedding the search
	// text as a document would place the query vector in the wrong space for
	// those providers.
	embeddings, err := embModel.Embed(ctx, models.EmbedRequest{Texts: []string{txt}, Query: true}, embeddingConfig, nil)
	if err != nil {
		return nil, fmt.Errorf("%w: query embedding failed: %w", ErrEmbeddingModelSide, err)
	}

	if len(embeddings) != 1 || len(embeddings[0].Embedding) == 0 {
		return nil, fmt.Errorf("%w: query embedding is empty", ErrEmbeddingModelSide)
	}
	vector := embeddings[0].Embedding
	vectorSize := len(vector)
	vectorColumnName := common.VectorColumnName(vectorSize)

	return &types.MatchDenseExpr{
		VectorColumnName:  vectorColumnName,
		EmbeddingData:     vector,
		EmbeddingDataType: "float",
		DistanceType:      "cosine",
		TopN:              knnTopK,
		ExtraOptions:      map[string]interface{}{"similarity": similarity, "num_candidates": numCandidates},
	}, nil
}

// GetFilters builds metadata filter map from RetrievalSearchRequest
func (r *RetrievalSearchRequest) GetFilters() map[string]interface{} {
	filters := make(map[string]interface{})

	if len(r.KbIDs) > 0 {
		filters["kb_id"] = r.KbIDs
	}
	if len(r.DocIDs) > 0 {
		filters["doc_id"] = r.DocIDs
	}
	for _, key := range []string{"knowledge_graph_kwd", "available_int", "entity_kwd", "from_entity_kwd", "to_entity_kwd", "removed_kwd"} {
		if val, ok := r.Filter[key]; ok && val != nil {
			filters[key] = val
		}
	}
	for key, val := range r.Filter {
		if _, exists := filters[key]; !exists && val != nil {
			filters[key] = val
		}
	}
	return filters
}

// Dataset handlers send Error() to clients. Keep the underlying cause available to errors.Is.
type datasetSearchError struct {
	message string
	cause   error
}

func (e *datasetSearchError) Error() string { return e.message }
func (e *datasetSearchError) Unwrap() error { return e.cause }

type parentKey struct {
	momID string
	docID string
	kbID  string
}

type datasetParent struct {
	row      map[string]any
	children []int
	matches  map[string]any
	direct   int
	score    float64
}

func (r *RetrievalSearchResult) parentKey(i int) parentKey {
	row := r.Field[r.IDs[i]]
	return parentKey{
		momID: common.FirstEngineString(row["mom_id"]),
		docID: common.FirstEngineString(row["doc_id"]),
		kbID:  common.FirstEngineString(row["kb_id"]),
	}
}

// rankDatasetParents keeps the first hit of each resolved family as its
// representative for pagination and document counts. Only text children can
// stand alone when their parent disappears.
func (s *RetrievalService) rankDatasetParents(ctx context.Context, tenantIDs []string, result *RetrievalSearchResult, valid []int, scores []float64, keepOrder bool) ([]int, map[int]*datasetParent, error) {
	groups := make(map[parentKey]*datasetParent)
	var keys []parentKey
	for _, i := range valid {
		key := result.parentKey(i)
		if key.momID == "" || key.docID == "" || key.kbID == "" {
			continue
		}
		if groups[key] == nil {
			groups[key] = &datasetParent{direct: -1}
			keys = append(keys, key)
		}
		groups[key].children = append(groups[key].children, i)
		if groups[key].matches == nil && entity.SourceImageID(result.Field[result.IDs[i]]) != "" {
			groups[key].matches = make(map[string]any)
		}
	}
	if len(groups) == 0 {
		return valid, nil, nil
	}

	if err := s.loadDatasetParents(ctx, buildIndexNames(tenantIDs), keys, groups); err != nil {
		return nil, nil, err
	}
	// Recheck image ownership against the fetched body before counting or
	// ranking. A stale description must not claim the family's first position.
	for _, parent := range groups {
		if parent.matches != nil {
			parent.children = attachImageMatches(parent.matches, parent.row, parent.children, func(i int) (string, string) {
				row := result.Field[result.IDs[i]]
				text, _ := row["content_with_weight"].(string)
				return entity.SourceImageID(row), text
			})
		}
	}
	parents := make(map[int]*datasetParent)
	ranked := valid[:0]
	for _, i := range valid {
		key := result.parentKey(i)
		direct := key.momID == ""
		if direct {
			key.momID = result.storedID(result.IDs[i])
		}
		parent := groups[key]
		if parent == nil || parent.row == nil || len(parent.children) == 0 {
			if entity.SourceImageID(result.Field[result.IDs[i]]) == "" {
				ranked = append(ranked, i)
			}
			continue
		}
		indices := parent.children
		visible := visibleImageOwner(parent.matches, parent.row)
		if direct && visible {
			// Image offsets from the parent reread must refer to the scored passage.
			body := common.FirstEngineString(result.Field[result.IDs[i]]["content_with_weight"])
			if body != common.FirstEngineString(parent.row["content_with_weight"]) {
				return nil, nil, errors.New("image owner text changed during retrieval")
			}
			parent.direct = i
		}
		if parents[indices[0]] != nil || (!direct && i != indices[0]) || (direct && !keepOrder && !visible) {
			continue
		}
		ranked = append(ranked, indices[0])
		parents[indices[0]] = parent
		if visible {
			// Similarity order puts the winning passage or description first.
			parent.score = scores[i]
		} else if !keepOrder {
			values := make([]float64, len(indices))
			for j, i := range indices {
				values[j] = scores[i]
			}
			parent.score = common.PairwiseSum(values) / float64(len(indices))
		}
	}
	if len(ranked) < len(valid) && !keepOrder {
		score := func(i int) float64 {
			if parent, ok := parents[i]; ok {
				return parent.score
			}
			return scores[i]
		}
		sort.SliceStable(ranked, func(i, j int) bool { return score(ranked[i]) > score(ranked[j]) })
	}
	return ranked, parents, nil
}

func (s *RetrievalService) loadDatasetParents(ctx context.Context, indices []string, keys []parentKey, groups map[parentKey]*datasetParent) error {
	var keySets [][]parentKey
	switch engine.Type(s.docEngine) {
	case engine.EngineOceanBase, engine.EngineSeekDB, engine.EngineSereneDB, engine.EngineVastbase:
		// These stores support flat filters. Keep the row limit local to
		// each tenant table, where the chunk ID normally identifies one row.
		for _, index := range indices {
			if err := s.loadParentBatch(ctx, []string{index}, keys, groups, true); err != nil {
				return err
			}
		}
		return nil
	case engine.EngineInfinity:
		// Infinity can hide a failed table read when another dataset returns hits.
		byDataset := make(map[string][]parentKey)
		for _, key := range keys {
			byDataset[key.kbID] = append(byDataset[key.kbID], key)
		}
		for _, kbID := range slices.Sorted(maps.Keys(byDataset)) {
			keySets = append(keySets, byDataset[kbID])
		}
	default:
		keySets = [][]parentKey{keys}
	}
	for _, set := range keySets {
		// Bound the number of boolean clauses (ES expands id to id OR _id).
		for batch := range slices.Chunk(set, 128) {
			if err := s.loadParentBatch(ctx, indices, batch, groups, false); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *RetrievalService) loadParentBatch(ctx context.Context, indices []string, keys []parentKey, groups map[parentKey]*datasetParent, flat bool) error {
	kbs := make(map[string]bool)
	filter := make(map[string]any)
	if flat {
		ids := make([]string, 0, len(keys))
		docs := make(map[string]bool)
		for _, key := range keys {
			ids = append(ids, key.momID)
			docs[key.docID], kbs[key.kbID] = true, true
		}
		filter["id"], filter["doc_id"] = ids, slices.Sorted(maps.Keys(docs))
	} else {
		// Match each identity before LIMIT so a legacy parent in another
		// dataset cannot consume a different parent's slot.
		clauses := make([]map[string]any, 0, len(keys))
		for _, key := range keys {
			clauses = append(clauses, map[string]any{"id": key.momID, "doc_id": key.docID, "kb_id": key.kbID})
			kbs[key.kbID] = true
		}
		filter["or"] = clauses
	}
	result, err := s.docEngine.Search(ctx, &types.SearchRequest{
		IndexNames:           indices,
		KbIDs:                slices.Sorted(maps.Keys(kbs)),
		Filter:               filter,
		IncludeUnavailable:   true,
		RejectPartialResults: true,
		Limit:                len(keys),
		SelectFields:         []string{"id", "doc_id", "kb_id", "docnm_kwd", "content_with_weight", "img_id", "position_int", "doc_type_kwd", "extra", "available_int", "chunk_order_int"},
	})
	if err != nil {
		if len(keys) == 1 || ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return err
		}
		// A combined filter can fail even when individual reads work.
		// Try each family once. A failed single read invalidates page offsets.
		for i := range keys {
			if err := s.loadParentBatch(ctx, indices, keys[i:i+1], groups, flat); err != nil {
				return err
			}
		}
		return nil
	}
	if result == nil {
		return nil
	}
	for _, row := range result.Chunks {
		key := parentKey{
			momID: common.FirstEngineString(row["id"]),
			docID: common.FirstEngineString(row["doc_id"]),
			kbID:  common.FirstEngineString(row["kb_id"]),
		}
		if group := groups[key]; group != nil && group.row == nil {
			group.row = row
		}
	}
	// Duplicate stored rows (Infinity or older SQL tables) can fill a
	// batch before every requested parent is seen. Only a full batch can
	// mask another match. Halve the batch bound even if no row matched.
	if len(keys) == 1 || len(result.Chunks) < len(keys) {
		return nil
	}
	var missing []parentKey
	for _, key := range keys {
		if groups[key].row == nil {
			missing = append(missing, key)
		}
	}
	for batch := range slices.Chunk(missing, (len(keys)+1)/2) {
		if err := s.loadParentBatch(ctx, indices, batch, groups, flat); err != nil {
			return err
		}
	}
	return nil
}

const ImageDescriptionPrefix = "\nGenerated image description: "

// ImageEvidence renders the ranked matches for tools that return plain text.
func ImageEvidence(chunk map[string]any) string {
	descriptions, _ := chunk["matched_image_descriptions"].([]string)
	if len(descriptions) == 0 {
		return ""
	}
	return ImageDescriptionPrefix + strings.Join(descriptions, ImageDescriptionPrefix)
}

// Check description candidates before paging so an unavailable passage
// cannot displace a valid hit. Grouping rechecks ownership when reading the body.
func (s *RetrievalService) filterImageDescriptionsBeforeScoring(ctx context.Context, result *RetrievalSearchResult, rejectPartial bool) error {
	hasDescriptions := false
	for _, id := range result.IDs {
		if entity.SourceImageID(result.Field[id]) != "" {
			hasDescriptions = true
			break
		}
	}
	if !hasDescriptions {
		return nil
	}
	ranked := make([]int, len(result.IDs))
	for i := range ranked {
		ranked[i] = i
	}
	valid, err := s.filterImageDescriptions(ctx, result, ranked, rejectPartial)
	if err != nil {
		return err
	}
	keep := make(map[int]struct{}, len(valid))
	for _, i := range valid {
		keep[i] = struct{}{}
	}
	ids := make([]string, 0, len(valid))
	chunks := make([]map[string]interface{}, 0, len(valid))
	fields := make(map[string]map[string]interface{}, len(valid))
	rawChunks := make(map[string]map[string]interface{}, len(result.IDs))
	for i, id := range result.IDs {
		if i < len(result.Chunks) {
			rawChunks[id] = result.Chunks[i]
		}
	}
	for i, id := range result.IDs {
		if _, ok := keep[i]; !ok {
			continue
		}
		ids = append(ids, id)
		if chunk, ok := rawChunks[id]; ok {
			chunks = append(chunks, chunk)
		}
		if chunk, ok := result.Field[id]; ok {
			fields[id] = chunk
		}
	}
	result.IDs = ids
	result.Chunks = chunks
	result.Field = fields
	result.Total = int64(len(ids))
	return nil
}

func (s *RetrievalService) filterImageDescriptions(ctx context.Context, result *RetrievalSearchResult, ranked []int, rejectPartial bool) ([]int, error) {
	type match struct{ doc, owner, image string }
	pending := make(map[string]map[match]int)
	rejected := make(map[int]bool)
	for _, i := range ranked {
		row := result.Field[result.IDs[i]]
		if row["extra"] == nil {
			continue
		}
		id := entity.SourceImageID(row)
		if id == "" {
			continue
		}
		rejected[i] = true
		parent := common.FirstEngineString(row["mom_id"])
		kb := common.FirstEngineString(row["kb_id"])
		doc := common.FirstEngineString(row["doc_id"])
		if kb == "" || doc == "" || parent == "" || common.FirstEngineString(row["content_with_weight"]) == "" {
			continue
		}
		if pending[kb] == nil {
			pending[kb] = make(map[match]int)
		}
		key := match{doc, parent, id}
		if _, seen := pending[kb][key]; !seen {
			pending[kb][key] = i
		}
	}
	for kb, candidates := range pending {
		owners := make(map[string]bool)
		for key := range candidates {
			owners[key.owner] = true
		}
		for ids := range slices.Chunk(slices.Collect(maps.Keys(owners)), 512) {
			ownerIDs := make(map[string]struct{}, len(ids))
			for _, id := range ids {
				ownerIDs[id] = struct{}{}
			}
			err := engine.WalkRows(ctx, s.docEngine, &types.SearchRequest{
				IndexNames: result.IndexNames, KbIDs: []string{kb}, IncludeUnavailable: true,
				RejectPartialResults: rejectPartial,
				SelectFields:         []string{"id", "doc_id", "kb_id", "extra", "available_int", "chunk_order_int"},
				Filter:               map[string]any{"id": ids},
			}, func(rows []map[string]any) error {
				for _, row := range rows {
					if _, ok := ownerIDs[common.FirstEngineString(row["id"])]; !ok || common.FirstEngineString(row["kb_id"]) != kb || disabledImageOwner(row) {
						continue
					}
					if isHiddenParent(row) {
						enabled, childErr := s.hasEnabledTextChild(ctx, result.IndexNames, kb, row, rejectPartial)
						if childErr != nil && rejectPartial {
							return childErr
						}
						if !enabled {
							continue
						}
					}
					key := match{doc: common.FirstEngineString(row["doc_id"]), owner: common.FirstEngineString(row["id"])}
					for _, ref := range entity.StoredChunkImageRefs(row) {
						key.image = ref.ImageID
						if i, ok := candidates[key]; ok {
							delete(rejected, i)
						}
					}
				}
				return nil
			})
			// Ordinary retrieval can still use other verified matches.
			if err != nil && rejectPartial {
				return nil, err
			}
		}
	}
	if len(rejected) == 0 {
		return ranked, nil
	}
	return slices.DeleteFunc(ranked, func(i int) bool { return rejected[i] }), nil
}

func isHiddenParent(row map[string]any) bool {
	order, _ := common.GetInt(row["chunk_order_int"])
	return order >= common.ParentChunkOrderBase
}

func (s *RetrievalService) hasEnabledTextChild(ctx context.Context, indexes []string, kb string, parent map[string]any, rejectPartial bool) (bool, error) {
	parentID := common.FirstEngineString(parent["id"])
	docID := common.FirstEngineString(parent["doc_id"])
	if parentID == "" || docID == "" {
		return false, nil
	}
	enabled := false
	err := engine.WalkRows(ctx, s.docEngine, &types.SearchRequest{
		IndexNames: indexes, KbIDs: []string{kb}, IncludeUnavailable: true,
		RejectPartialResults: rejectPartial,
		SelectFields:         []string{"id", "extra", "available_int"},
		Filter:               map[string]any{"doc_id": docID, "mom_id": parentID}, Limit: 256,
	}, func(children []map[string]any) error {
		for _, child := range children {
			if entity.SourceImageID(child) != "" {
				continue
			}
			available, ok := common.GetInt(child["available_int"])
			if !ok || available != 0 {
				enabled = true
				return nil
			}
		}
		return nil
	})
	if err != nil {
		return false, err
	}
	return enabled, nil
}

func disabledImageOwner(row map[string]any) bool {
	order, _ := common.GetInt(row["chunk_order_int"])
	available, ok := common.GetInt(row["available_int"])
	return ok && available == 0 && order < common.ParentChunkOrderBase
}

// RetrievalByChildren aggregates child chunks into parent chunks
func RetrievalByChildren(chunks []map[string]interface{}, tenantIDs []string, docEngine engine.DocEngine, ctx context.Context) []map[string]interface{} {
	return retrievalByChildren(chunks, tenantIDs, docEngine, ctx, false)
}

// RetrievalByChildrenKeepingOrder aggregates child chunks into parent chunks
// while keeping the caller's order; evidence-ranked pages must not be
// re-sorted by the children's average similarity during parent expansion.
func RetrievalByChildrenKeepingOrder(chunks []map[string]interface{}, tenantIDs []string, docEngine engine.DocEngine, ctx context.Context) []map[string]interface{} {
	return retrievalByChildren(chunks, tenantIDs, docEngine, ctx, true)
}

func retrievalByChildren(chunks []map[string]interface{}, tenantIDs []string, docEngine engine.DocEngine, ctx context.Context, keepOrder bool) []map[string]interface{} {
	common.Info("RetrievalByChildren started", zap.Int("chunks", len(chunks)), zap.Strings("tenantIDs", tenantIDs))

	indexNames := buildIndexNames(tenantIDs)
	if len(chunks) == 0 || len(indexNames) == 0 {
		return chunks
	}

	// Group child chunks by parent identity and document. The document scope is
	// required both for new parent IDs and for safe fallback when reading legacy
	// rows that used hash(mom) without document scope.
	// Store input positions so each owner occupies its earliest valid hit.
	momChunks := make(map[parentKey][]int)
	direct := make(map[parentKey]int)
	remainingChunks := make([]map[string]any, len(chunks))

	for i, ck := range chunks {
		momID, _ := ck["mom_id"].(string)
		kbID, _ := ck["kb_id"].(string)
		docID, _ := ck["doc_id"].(string)
		if momID == "" || docID == "" {
			if ck["source_image_id"] != nil {
				continue
			}
			if id, _ := ck["chunk_id"].(string); id != "" && ck[entity.ChunkImageRefsKey] != nil {
				direct[parentKey{id, docID, kbID}] = i
			}
			remainingChunks[i] = ck
			continue
		}
		key := parentKey{momID: momID, docID: docID, kbID: kbID}
		momChunks[key] = append(momChunks[key], i)
	}

	compact := func() []map[string]any {
		return slices.DeleteFunc(remainingChunks, func(hit map[string]any) bool { return hit == nil })
	}
	if len(momChunks) == 0 {
		common.Info("RetrievalByChildren finished", zap.Int("momChunks", len(momChunks)), zap.Int("resultChunks", len(chunks)))
		return compact()
	}

	// Fetch parent chunks and aggregate
	useElasticsearch := docEngine.GetType() == string(engine.EngineElasticsearch)
	vectorSize := 1024
	var parentFields []string
	switch engine.Type(docEngine) {
	case engine.EngineInfinity, engine.EngineVastbase:
		parentFields = []string{
			"id",
			"content_with_weight",
			"doc_id",
			"docnm_kwd",
			"kb_id",
			"img_id",
			"position_int",
			"doc_type_kwd",
			"extra",
			"available_int",
			"chunk_order_int",
		}
	}
	for key, indices := range momChunks {
		momID := key.momID
		var parentMap, group map[string]any
		pos, found := direct[key]
		if found {
			parentMap = remainingChunks[pos]
			group = maps.Clone(parentMap)
		} else {
			parentResult, err := docEngine.Search(ctx, &types.SearchRequest{
				SelectFields:       parentFields,
				IndexNames:         indexNames,
				KbIDs:              []string{key.kbID},
				Limit:              1,
				IncludeUnavailable: true,
				Filter: map[string]interface{}{
					"id":     momID,
					"doc_id": key.docID,
				},
			})
			if err != nil {
				common.Warn("Failed to get parent chunk", zap.String("momID", momID), zap.Error(err))
			}
			if err != nil || parentResult == nil || len(parentResult.Chunks) == 0 {
				for _, i := range indices {
					if chunks[i]["source_image_id"] == nil {
						remainingChunks[i] = chunks[i]
					}
				}
				continue
			}
			parentMap = parentResult.Chunks[0]
			group = parentChunk(key, parentMap)
		}
		indices = attachImageMatches(group, parentMap, indices, func(i int) (string, string) {
			id, _ := chunks[i]["source_image_id"].(string)
			text, _ := chunks[i]["content_with_weight"].(string)
			return id, text
		})
		if len(indices) == 0 {
			continue
		}
		first := indices[0]
		if found {
			remainingChunks[pos] = nil
			first = min(first, pos)
		}
		remainingChunks[first] = group
		childList := make([]map[string]any, 0, len(indices))
		for _, i := range indices {
			childList = append(childList, chunks[i])
		}

		if visibleImageOwner(group, parentMap) {
			selectBestImageHit(group, childList)
			continue
		}
		aggregateParent(group, parentMap, childList, useElasticsearch)
		if engine.Type(docEngine) == engine.EngineOpenGauss {
			group["vector"] = openGaussParentVector(parentMap, chunkVector(childList[0]))
			continue
		}
		if group["matched_image_descriptions"] != nil {
			if vector := chunkVector(childList[0]); vector != nil {
				group["vector"] = vector
			}
			continue
		}
		group["vector"] = make([]float64, vectorSize)
		// Get vector from first child if available
	childVecLoop:
		for _, c := range childList {
			if vec, ok := chunkVector(c).([]float64); ok {
				group["vector"] = vec
				vectorSize = len(vec)
				break childVecLoop
			}
		}
	}

	remainingChunks = compact()
	if !keepOrder {
		sort.SliceStable(remainingChunks, func(i, j int) bool {
			simI, _ := remainingChunks[i]["similarity"].(float64)
			simJ, _ := remainingChunks[j]["similarity"].(float64)
			return simI > simJ
		})
	}
	common.Info("RetrievalByChildren finished", zap.Int("momChunks", len(momChunks)), zap.Int("resultChunks", len(remainingChunks)))
	return remainingChunks
}

func parentChunk(key parentKey, parentMap map[string]any) map[string]any {
	return map[string]any{
		"chunk_id":            key.momID,
		"doc_id":              key.docID,
		"kb_id":               key.kbID,
		"content_with_weight": parentMap["content_with_weight"],
		"docnm_kwd":           parentMap["docnm_kwd"],
		"positions":           parentMap["position_int"],
		"image_id":            common.FirstEngineString(parentMap["img_id"]),
		"doc_type_kwd":        common.FirstEngineString(parentMap["doc_type_kwd"]),
	}
}

func visibleImageOwner(group, parentMap map[string]any) bool {
	// A visible passage competes with its descriptions as a single hit.
	// Configured hidden parents keep the usual sibling aggregation.
	return group["matched_image_descriptions"] != nil && !isHiddenParent(parentMap)
}

func selectBestImageHit(group map[string]any, childList []map[string]any) {
	best := childList[0]
	score, _ := best["similarity"].(float64)
	for _, child := range childList[1:] {
		if v, ok := child["similarity"].(float64); ok && v > score {
			best, score = child, v
		}
	}
	if own, ok := group["similarity"].(float64); !ok || score > own {
		for _, field := range []string{"similarity", "term_similarity", "vector_similarity", "vector", "content_ltks", "important_kwd"} {
			group[field] = best[field]
		}
		group["vector"] = chunkVector(best)
	}
}

func aggregateParent(group, parentMap map[string]any, childList []map[string]any, useElasticsearch bool) {
	// Calculate average similarity
	simBuf := make([]float64, 0, len(childList))
	for _, c := range childList {
		if sim, ok := c["similarity"].(float64); ok {
			simBuf = append(simBuf, sim)
		}
	}
	totalSim := common.PairwiseSum(simBuf)
	avgSim := totalSim / float64(len(childList))
	avgTermSim, avgVectorSim := avgSim, avgSim
	if useElasticsearch {
		termSimBuf := simBuf[:0]
		vectorSimBuf := make([]float64, 0, len(childList))
		for _, c := range childList {
			if sim, ok := c["term_similarity"].(float64); ok {
				termSimBuf = append(termSimBuf, sim)
			}
			if sim, ok := c["vector_similarity"].(float64); ok {
				vectorSimBuf = append(vectorSimBuf, sim)
			}
		}
		avgTermSim = common.PairwiseSum(termSimBuf) / float64(len(childList))
		avgVectorSim = common.PairwiseSum(vectorSimBuf) / float64(len(childList))
	}

	// Collect content_ltks from children
	var contentParts []string
	for _, c := range childList {
		if ltks, ok := c["content_ltks"].(string); ok {
			contentParts = append(contentParts, ltks)
		}
	}
	contentLTKS := strings.Join(contentParts, " ")

	// Collect important_kwd from children
	allImportantKwd := []string{}
	for _, c := range childList {
		if kwd, ok := c["important_kwd"].([]interface{}); ok {
			for _, k := range kwd {
				if ks, ok := k.(string); ok {
					allImportantKwd = append(allImportantKwd, ks)
				}
			}
		}
	}

	group["content_ltks"] = contentLTKS
	group["important_kwd"] = allImportantKwd
	group["similarity"], group["term_similarity"], group["vector_similarity"] = avgSim, avgTermSim, avgVectorSim
	if hl := parentHighlight(parentMap, childList); hl != "" {
		group["highlight"] = hl
	}
}

func chunkVector(chunk map[string]any) any {
	if vector := chunk["vector"]; vector != nil {
		return vector
	}
	for key, value := range chunk {
		if common.IsVectorColumn(key) {
			return value
		}
	}
	return nil
}

// Keep only matches belonging to the current owner. Retrieval rank and
// document order are independent, so annotate each reference in place.
func attachImageMatches(group, owner map[string]any, indices []int, description func(int) (string, string)) []int {
	refs := entity.DecodeChunkImageRefs(owner)
	if len(refs) > 0 {
		group[entity.ChunkImageRefsKey] = refs
	}
	disabled := disabledImageOwner(owner)
	var descriptions []string
	indices = slices.DeleteFunc(indices, func(index int) bool {
		id, text := description(index)
		if id == "" {
			return false
		}
		i := slices.IndexFunc(refs, func(ref entity.ChunkImageRef) bool { return ref.ImageID == id })
		if disabled || i < 0 || refs[i].MatchRank != 0 || text == "" {
			return true
		}
		descriptions = append(descriptions, text)
		refs[i].MatchRank = len(descriptions)
		return false
	})
	if len(descriptions) > 0 {
		group["matched_image_descriptions"] = descriptions
	}
	return indices
}

// A tenant table can contain vectors from several embedding models. Use the
// query dimension when available, otherwise accept one unambiguous stored vector.
func openGaussParentVector(parent map[string]any, childVector any) []float64 {
	var dim int
	switch v := childVector.(type) {
	case []float64:
		dim = len(v)
	case []any:
		dim = len(v)
	}
	var stored []float64
	var count int
	for key, value := range parent {
		vec, ok := value.([]float64)
		columnDim, isVector := common.VectorColumnDim(key)
		if !ok || !isVector || len(vec) != columnDim || common.IsZeroVector(vec) {
			continue
		}
		if columnDim == dim {
			return vec
		}
		count++
		stored = vec
	}
	if count != 1 {
		return nil
	}
	return stored
}

// PruneDeletedChunks keeps source-backed chunks and dataset compilation chunks.
func (s *RetrievalService) PruneDeletedChunks(ctx context.Context, result *RetrievalSearchResult) (*RetrievalSearchResult, error) {
	if s.documentDAO == nil {
		return nil, fmt.Errorf("documentDAO is not initialized")
	}
	// Collect source document IDs from the ordered candidates.
	chunkDocIDs := make([]string, 0, len(result.IDs))
	for _, chunkID := range result.IDs {
		chunk := result.Field[chunkID]
		if len(chunk) == 0 || isDatasetCompilationChunk(chunk) {
			continue
		}
		if docID := strings.TrimSpace(common.FirstEngineString(chunk["doc_id"])); docID != "" {
			chunkDocIDs = append(chunkDocIDs, docID)
		}
	}

	// Deduplicate source IDs before the batch lookup.
	uniqueDocIDs := make([]string, 0, len(chunkDocIDs))
	seen := make(map[string]struct{}, len(chunkDocIDs))
	for _, id := range chunkDocIDs {
		if _, exists := seen[id]; !exists {
			seen[id] = struct{}{}
			uniqueDocIDs = append(uniqueDocIDs, id)
		}
	}

	// Get existing document IDs
	docs, err := s.documentDAO.GetByIDs(ctx, dao.DB, uniqueDocIDs)
	if err != nil {
		return nil, fmt.Errorf("GetByIDs failed: %w", err)
	}

	existingDocIDs := make(map[string]struct{}, len(docs))
	for _, doc := range docs {
		existingDocIDs[doc.ID] = struct{}{}
	}

	// Validate every candidate, including ghosts and chunks without a source ID.
	filteredIDs := make([]string, 0, len(result.IDs))
	filteredField := make(map[string]map[string]interface{}, len(result.IDs))
	filteredHighlight := make(map[string]string)
	removed := 0

	for _, chunkID := range result.IDs {
		chunk := result.Field[chunkID]
		if len(chunk) == 0 {
			removed++
			continue
		}
		if !isDatasetCompilationChunk(chunk) {
			docID := strings.TrimSpace(common.FirstEngineString(chunk["doc_id"]))
			if _, docExists := existingDocIDs[docID]; docID == "" || !docExists {
				removed++
				continue
			}
		}
		filteredIDs = append(filteredIDs, chunkID)
		filteredField[chunkID] = chunk
		if result.Highlight != nil {
			if hl, ok := result.Highlight[chunkID]; ok {
				filteredHighlight[chunkID] = hl
			}
		}
	}

	if removed == 0 {
		return result, nil
	}

	// Preserve raw engine fields needed by KNN and local scoring.
	chunksByID := make(map[string]map[string]interface{}, len(result.Chunks))
	for _, chunk := range result.Chunks {
		ids := s.docEngine.GetChunkIDs([]map[string]interface{}{chunk})
		if len(ids) == 1 {
			chunksByID[ids[0]] = chunk
		}
	}
	filteredChunks := make([]map[string]interface{}, 0, len(filteredIDs))
	for _, chunkID := range filteredIDs {
		if chunk, ok := chunksByID[chunkID]; ok {
			filteredChunks = append(filteredChunks, chunk)
		}
	}

	common.Warn("Pruned chunks without an existing source document", zap.Int("removed", removed))

	return &RetrievalSearchResult{
		Chunks:      filteredChunks,
		Total:       int64(len(filteredIDs)),
		QueryVector: result.QueryVector,
		Highlight:   filteredHighlight,
		Field:       filteredField,
		IDs:         filteredIDs,
		originalIDs: result.originalIDs,
		Keywords:    result.Keywords,
		Aggregation: result.Aggregation,
		Options:     result.Options,
		IndexNames:  result.IndexNames,
	}, nil
}

func isDatasetCompilationChunk(chunk map[string]interface{}) bool {
	docID, _ := chunk["doc_id"].(string)
	kbID, _ := chunk["kb_id"].(string)
	compileKind, _ := chunk["compile_kwd"].(string)
	return chunk["scope_kwd"] == "dataset" && compileKind != "" && docID != "" && docID == kbID
}

// buildIndexNames creates one index name per distinct tenant ID.
// Each tenantID may be a comma-separated list.
func buildIndexNames(tenantIDs []string) []string {
	var indexNames []string
	seen := make(map[string]bool)
	for _, tid := range tenantIDs {
		for part := range strings.SplitSeq(tid, ",") {
			part = strings.TrimSpace(part)
			if part != "" && !seen[part] {
				seen[part] = true
				indexNames = append(indexNames, fmt.Sprintf("ragflow_%s", part))
			}
		}
	}
	return indexNames
}

// FetchChunkVectors returns q_{dim}_vec for the given chunk IDs.
// Missing or wrong-dimension chunks get a zero vector.
func (s *RetrievalService) FetchChunkVectors(ctx context.Context, chunkIDs []string, tenantIDs []string, kbIDs []string, dim int) (map[string][]float64, error) {
	if dim <= 0 {
		return nil, fmt.Errorf("FetchChunkVectors: dim must be > 0, got %d", dim)
	}
	if len(chunkIDs) == 0 {
		return map[string][]float64{}, nil
	}

	vecField := common.VectorColumnName(dim)
	idxNames := buildIndexNames(tenantIDs)

	req := &types.SearchRequest{
		IndexNames:   idxNames,
		KbIDs:        kbIDs,
		Limit:        len(chunkIDs),
		Offset:       0,
		SelectFields: []string{"id", vecField},
		Filter:       map[string]interface{}{"id": chunkIDs},
		MatchExprs:   []interface{}{},
	}

	result, err := s.docEngine.Search(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("FetchChunkVectors: engine search failed: %w", err)
	}

	out := make(map[string][]float64, len(chunkIDs))
	for _, cid := range chunkIDs {
		out[cid] = make([]float64, dim)
	}

	for _, chunk := range result.Chunks {
		cid, _ := chunk["id"].(string)
		if cid == "" {
			continue
		}
		var vec []float64
		switch v := chunk[vecField].(type) {
		case []float64:
			vec = v
		case []interface{}:
			vec = make([]float64, len(v))
			for i, val := range v {
				if f, ok := val.(float64); ok {
					vec[i] = f
				} else if f32, ok := val.(float32); ok {
					vec[i] = float64(f32)
				}
			}
		case string:
			// Tab-separated floats when Infinity returns vectors as a string.
			parts := strings.Split(v, "\t")
			vec = make([]float64, 0, len(parts))
			for _, p := range parts {
				if f, err := strconv.ParseFloat(strings.TrimSpace(p), 64); err == nil {
					vec = append(vec, f)
				}
			}
		}
		if len(vec) != dim {
			vec = make([]float64, dim)
		}
		out[cid] = vec
	}

	return out, nil
}

var emTermPattern = regexp.MustCompile(`(?i)<em>([^<]+)</em>`)

func parentHighlight(parent map[string]interface{}, children []map[string]interface{}) string {
	if hl, ok := parent["highlight"].(string); ok && strings.Contains(strings.ToLower(hl), "<em>") {
		return hl
	}
	content, _ := parent["content_with_weight"].(string)
	return markKnownTerms(content, emTerms(children))
}

func emTerms(chunks []map[string]interface{}) []string {
	seen := map[string]struct{}{}
	var terms []string
	for _, chunk := range chunks {
		hl, _ := chunk["highlight"].(string)
		for _, match := range emTermPattern.FindAllStringSubmatch(hl, -1) {
			term := strings.TrimSpace(match[1])
			if term == "" {
				continue
			}
			key := strings.ToLower(term)
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			terms = append(terms, term)
		}
	}
	return terms
}

func markKnownTerms(content string, terms []string) string {
	if content == "" || len(terms) == 0 {
		return ""
	}
	ordered := append([]string(nil), terms...)
	sort.Slice(ordered, func(i, j int) bool {
		return len(ordered[i]) > len(ordered[j])
	})
	parts := make([]string, 0, len(ordered))
	for _, term := range ordered {
		if strings.TrimSpace(term) == "" {
			continue
		}
		parts = append(parts, regexp.QuoteMeta(term))
	}
	if len(parts) == 0 {
		return ""
	}
	pattern := regexp.MustCompile(`(?i)(?:` + strings.Join(parts, "|") + `)`)
	spans := pattern.FindAllStringIndex(content, -1)
	if len(spans) == 0 {
		return ""
	}
	var b strings.Builder
	cursor := 0
	lastEnd := 0
	accepted := false
	for _, span := range spans {
		if span[0] < lastEnd || !matchIsUnmarkedText(content, span[0], span[1]) {
			continue
		}
		accepted = true
		b.WriteString(content[cursor:span[0]])
		b.WriteString("<em>")
		b.WriteString(content[span[0]:span[1]])
		b.WriteString("</em>")
		cursor = span[1]
		lastEnd = span[1]
	}
	if !accepted && !emTermPattern.MatchString(content) {
		return ""
	}
	b.WriteString(content[cursor:])
	return b.String()
}

func matchIsUnmarkedText(content string, start, end int) bool {
	inTag, emDepth := markupState(content, start)
	if inTag || emDepth > 0 {
		return false
	}
	inTag, _ = markupState(content, end)
	return !inTag
}

func markupState(content string, pos int) (bool, int) {
	emDepth := 0
	for i := 0; i < pos; {
		if content[i] != '<' {
			i++
			continue
		}
		tagEnd := htmlTagEnd(content, i)
		if tagEnd < 0 {
			if i+1 >= len(content) || isTagStart(content[i+1]) {
				return true, emDepth
			}
			i++
			continue
		}
		if tagEnd >= pos {
			return true, emDepth
		}
		switch htmlTagName(content, i, tagEnd) {
		case "em":
			emDepth++
		case "/em":
			if emDepth > 0 {
				emDepth--
			}
		}
		i = tagEnd + 1
	}
	return false, emDepth
}

func isTagStart(next byte) bool {
	return (next >= 'A' && next <= 'Z') || (next >= 'a' && next <= 'z') || next == '/' || next == '!'
}

func htmlTagEnd(content string, start int) int {
	if start+1 >= len(content) {
		return -1
	}
	next := content[start+1]
	if !isTagStart(next) {
		return -1
	}
	quote := byte(0)
	for i := start + 1; i < len(content); i++ {
		ch := content[i]
		if quote != 0 {
			if ch == quote {
				quote = 0
			}
			continue
		}
		if ch == '"' || ch == '\'' {
			quote = ch
			continue
		}
		if ch == '>' {
			return i
		}
	}
	return -1
}

func htmlTagName(content string, start, tagEnd int) string {
	body := strings.TrimSpace(strings.ToLower(content[start+1 : tagEnd]))
	if strings.HasPrefix(body, "/") {
		body = "/" + strings.TrimLeft(body[1:], " \t")
	}
	var name strings.Builder
	for _, ch := range body {
		if (ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') || ch == '/' {
			name.WriteRune(ch)
			continue
		}
		break
	}
	return name.String()
}

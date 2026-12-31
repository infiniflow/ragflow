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

package types

import (
	"errors"
	"fmt"
	"maps"

	"ragflow/internal/common"
)

var ErrDocumentNotFound = errors.New("document not found")

// ErrIndexNotFound marks operations against a document-engine index that does
// not exist yet (e.g. no chunks were ever indexed). Callers may treat it as a
// tolerable no-op.
var ErrIndexNotFound = errors.New("index does not exist")

// ScopedCondition copies a SQL mutation filter and binds it to the target dataset.
func ScopedCondition(condition map[string]any, kind, datasetID string) map[string]any {
	scoped := make(map[string]any, len(condition)+1)
	maps.Copy(scoped, condition)
	switch kind {
	case "memory":
		scoped["memory_id"] = datasetID
	case "chunk":
		scoped["kb_id"] = datasetID
	}
	return scoped
}

// RejectChunkObjects prevents stores without dedicated object columns from
// flattening inserts or silently dropping part of an update.
func RejectChunkObjects(engine, kind string, rows ...map[string]any) error {
	if kind != "chunk" {
		return nil
	}
	for _, key := range ChunkObjectColumns() {
		for i, row := range rows {
			if _, ok := row[key]; ok {
				return fmt.Errorf("%s: chunk %d column %q: %w", engine, i, key, errors.ErrUnsupported)
			}
		}
	}
	return nil
}

// SearchRequest unified search request for all engines
type SearchRequest struct {
	// Search target
	IndexNames []string // For ES: index names; For Infinity: treated as table name prefixes
	KbIDs      []string // Knowledge base IDs filter

	// Pagination
	Offset int // Offset for pagination (0-based)
	Limit  int // Limit for pagination

	// Source fields (for ES: fields to return)
	SelectFields []string // List of field names to return

	// IncludeVectors asks the engine to return dense-vector columns even where
	// the store omits them from _source (Elasticsearch 9.x returns dense_vector
	// only through the search `fields` projection). Engines that keep vectors
	// in _source ignore it. It never narrows the returned source fields.
	IncludeVectors bool

	// IncludeCompilationMarkers asks the engine to add the compilation marker
	// columns to its default projection, keeping them out of ordinary searches
	// whose tables may predate those columns.
	IncludeCompilationMarkers bool

	// Filtering
	Filter             map[string]interface{} // Filters for search
	IncludeUnavailable bool                   // Do not add the retrieval-only available_int=1 default

	// Match expressions
	MatchExprs []interface{} // List of match expressions: [matchText, matchDense, fusionExpr]

	// Sorting and ranking
	OrderBy     *OrderByExpr       // Order by expression (asc/desc on fields)
	RankFeature map[string]float64 // Rank features for learning to rank
	// TrackScores asks the engine to compute relevance scores even when an
	// explicit sort is given. ES and OpenSearch drop _score (report null) once a
	// field sort is applied unless tracking is requested, so any caller that
	// reads the per-hit relevance after sorting — memory's per-arm fusion, for
	// one — must set this. It costs the scoring pass, so it stays opt-in.
	TrackScores bool
}

// SearchResult unified search result for all engines
type SearchResult struct {
	Chunks []map[string]interface{} // Search results
	Total  int64                    // Total number of matches
}

// RegexpSearchRequest is a regex-match-only search over chunk content. It is
// intentionally decoupled from SearchRequest (which carries text/dense/fusion
// match expressions) because regex matching is a distinct retrieval mode with
// no vector or text relevance scoring.
type RegexpSearchRequest struct {
	// IndexNames are the physical chunk indexes searched, one per dataset
	// tenant (e.g. ragflow_<tenant>). Mapping a dataset to its tenant index is
	// the caller's job, exactly as it is for SearchRequest.IndexNames.
	IndexNames []string
	// KbIDs are the knowledge base IDs to filter the search to.
	KbIDs []string // Knowledge base IDs filter

	// Pattern is the regex to match against chunk content. ES engines use
	// Lucene regexp syntax; other engines may reject or fall back.
	Pattern string

	// Filter carries additional scope filters (e.g. available_int, doc_id).
	Filter map[string]interface{}

	// Sort, when set, orders the results by the given fields (e.g. a document's
	// reading order: chunk_order_int, page_num_int, top_int) instead of the
	// default _score.
	Sort *OrderByExpr

	// SelectFields limits the _source fields ES returns for each hit. When empty
	// the full document is returned. Callers that only need doc_id, page_num_int
	// and chunk_order_int (plus content) can narrow the payload this way.
	SelectFields []string
	// ReturnAll disables the default grep cap for scoped deep reads. It is an
	// internal read mode; ordinary regexp searches remain capped at 30.
	ReturnAll bool
}

// SearchMetadataResult unified search result for metadata indices
type SearchMetadataResult struct {
	MetadataRecords []map[string]interface{} // Metadata search results
	Total           int64                    // Total number of matches
}

// SearchMetadataRequest unified search request for metadata indices
type SearchMetadataRequest struct {
	TenantID     string                 // Tenant ID (index name derived: ragflow_doc_meta_{tenantID})
	Offset       int                    // Pagination offset
	Limit        int                    // Pagination limit
	SelectFields []string               // List of field names to return (nil means all fields)
	Filter       map[string]interface{} // Filters for search
	OrderBy      *OrderByExpr           // Order by expression
}

type OrderByExpr struct {
	Fields []OrderByField
}

// OrderByField represents a single field ordering.
type OrderByField struct {
	Field  string
	Type   OrderByType
	Stored bool
}

// OrderByType represents ascending or descending order.
type OrderByType int

const (
	// SortAsc represents ascending order.
	SortAsc OrderByType = 0
	// SortDesc represents descending order.
	SortDesc OrderByType = 1
)

// Asc adds an ascending order field.
func (o *OrderByExpr) Asc(field string) *OrderByExpr {
	o.Fields = append(o.Fields, OrderByField{Field: field, Type: SortAsc})
	return o
}

// AscStored adds a sort on a field the caller knows is mapped in the index.
func (o *OrderByExpr) AscStored(field string) *OrderByExpr {
	o.Fields = append(o.Fields, OrderByField{Field: field, Type: SortAsc, Stored: true})
	return o
}

// Desc adds a descending order field.
func (o *OrderByExpr) Desc(field string) *OrderByExpr {
	o.Fields = append(o.Fields, OrderByField{Field: field, Type: SortDesc})
	return o
}

// MatchTextExpr represents a text match expression
type MatchTextExpr struct {
	Fields       []string // Field names to search (with optional boost, e.g., "title_tks^10")
	MatchingText string   // Text to match
	// KeepCase disables the query_string lowercase fold the ES/OpenSearch
	// engine applies by default. The fold exists because the *_tks/*_ltks
	// token fields store pre-lowercased tokens while the whitespace search
	// analyzer does not lowercase the query, so an unlowered proper noun
	// silently matched nothing. A wildcard over keyword fields is the opposite
	// case: keyword values are case-sensitive, so folding "*AURORA*" into
	// "*aurora*" empties the result set on a real index even though the value
	// exists. Default false keeps today's behaviour.
	KeepCase     bool
	TopN         int                    // Number of results to return
	ExtraOptions map[string]interface{} // Additional options (e.g., minimum_should_match, filter)
}

// MatchDenseExpr represents a dense vector match expression
type MatchDenseExpr struct {
	VectorColumnName  string
	EmbeddingData     []float64
	EmbeddingDataType string
	DistanceType      string
	TopN              int
	ExtraOptions      map[string]interface{}
}

// FusionExpr represents a fusion expression for hybrid search
type FusionExpr struct {
	Method       string                 // Fusion method (e.g., "weighted_sum")
	TopN         int                    // TopK for fusion
	FusionParams map[string]interface{} // Fusion parameters (e.g., {"weights": "0.05,0.95"})
}

// LogSearchRequest logs SearchRequest in debug mode
func LogSearchRequest(engineName string, req *SearchRequest) {
	if !common.IsDebugEnabled() {
		return
	}

	var matchExprsStr string
	for i, expr := range req.MatchExprs {
		switch e := expr.(type) {
		case *MatchTextExpr:
			matchExprsStr += fmt.Sprintf("    [%d] MatchTextExpr: fields=%v, matchingText=%s, topN=%d, extraOptions=%v\n", i, e.Fields, e.MatchingText, e.TopN, e.ExtraOptions)
		case *MatchDenseExpr:
			matchExprsStr += fmt.Sprintf("    [%d] MatchDenseExpr: vectorColumn=%s, vectorSize=%d, topN=%d, extraOptions=%v\n", i, e.VectorColumnName, len(e.EmbeddingData), e.TopN, e.ExtraOptions)
		case *FusionExpr:
			matchExprsStr += fmt.Sprintf("    [%d] FusionExpr: method=%s, topN=%d, fusionParams=%v\n", i, e.Method, e.TopN, e.FusionParams)
		default:
			matchExprsStr += fmt.Sprintf("    [%d] unknown type\n", i)
		}
	}

	common.Debug(fmt.Sprintf("Search request:\n"+
		"    indexNames=%v\n"+
		"    KbIDs=%v\n"+
		"    offset=%d, limit=%d\n"+
		"    SelectFields=%v\n"+
		"    Filter=%v\n"+
		"    MatchExprs:\n%s    orderBy=%v\n"+
		"    RankFeature=%v",
		req.IndexNames, req.KbIDs, req.Offset, req.Limit, req.SelectFields, req.Filter, matchExprsStr, req.OrderBy, req.RankFeature))
}

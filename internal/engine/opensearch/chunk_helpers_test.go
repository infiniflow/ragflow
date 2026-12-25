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

package opensearch

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"ragflow/internal/engine/internal/esoscommon"
	"ragflow/internal/engine/types"
)

func TestBuildQueryStringQueryMapsSkillFieldsToTokenFields(t *testing.T) {
	query := esoscommon.BuildQueryStringQuery(&types.MatchTextExpr{
		MatchingText: "test",
		Fields:       []string{"name^10", "tags^5", "description^3", "content^1"},
	}, true, false)

	queryString, ok := query["query_string"].(map[string]interface{})
	if !ok {
		t.Fatalf("query_string missing from %#v", query)
	}
	assertEqual(t, queryString["fields"], []string{"name_tks^10", "tags_tks^5", "description_tks^3", "content_tks^1"})
	assertEqual(t, queryString["query"], "test")
}

func TestBuildQueryStringQueryKeepsDocumentFieldsUnchanged(t *testing.T) {
	query := esoscommon.BuildQueryStringQuery(&types.MatchTextExpr{
		MatchingText: "test",
		Fields:       []string{"name^10"},
	}, false, false)

	queryString, ok := query["query_string"].(map[string]interface{})
	if !ok {
		t.Fatalf("query_string missing from %#v", query)
	}
	assertEqual(t, queryString["fields"], []string{"name^10"})
}

func TestBuildQueryStringQueryLowercasesMatchingText(t *testing.T) {
	// The *_tks/*_ltks fields are whitespace-analyzed and store lowercase
	// tokens; a capitalized query term must not silently match nothing.
	query := esoscommon.BuildQueryStringQuery(&types.MatchTextExpr{
		MatchingText: "Isabel Wood co-lead Ross Feldner Bob Musil Bird Watch Wonder Program",
	}, false, false)

	queryString, ok := query["query_string"].(map[string]interface{})
	if !ok {
		t.Fatalf("query_string missing from %#v", query)
	}
	assertEqual(t, queryString["query"],
		"isabel wood co-lead ross feldner bob musil bird watch wonder program")
}

func TestBuildQueryStringQueryKeepsBooleanOperators(t *testing.T) {
	// Only AND/OR/NOT are operators, and only in upper case: a folded "or" is a
	// term clause, which re-bases minimum_should_match and turns a 94-hit search
	// into a 32-hit one (see lowerCaseQueryText).
	query := esoscommon.BuildQueryStringQuery(&types.MatchTextExpr{
		MatchingText: `(病毒 OR 勒索)^0.3 (系统)^0.2 ("系统 因为 勒索"~2)^1.5 OR ("MES"^0.7)`,
	}, false, false)

	queryString, ok := query["query_string"].(map[string]interface{})
	if !ok {
		t.Fatalf("query_string missing from %#v", query)
	}
	assertEqual(t, queryString["query"],
		`(病毒 OR 勒索)^0.3 (系统)^0.2 ("系统 因为 勒索"~2)^1.5 OR ("mes"^0.7)`)
}

// OpenSearch expresses KNN as a query sub-clause
// ({"knn": {<field>: {vector, k, filter}}}) with no num_candidates knob, so the
// configured TopN becomes k and the structural scope must survive in the knn
// filter.
func TestSearchUsesConfiguredKNNTopN(t *testing.T) {
	var searchQuery map[string]interface{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&searchQuery); err != nil {
			t.Errorf("decode search query: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"hits":{"total":{"value":0},"hits":[]}}`))
	}))
	defer server.Close()

	engine := newTestEngine(t, server.URL)
	_, err := engine.Search(t.Context(), &types.SearchRequest{
		IndexNames: []string{"ragflow_tenant"},
		KbIDs:      []string{"kb-1"},
		Limit:      30,
		Filter: map[string]interface{}{
			"doc_id":        []string{"doc-1"},
			"available_int": 1,
			"category_kwd":  "allowed",
		},
		MatchExprs: []interface{}{&types.MatchDenseExpr{
			VectorColumnName: "q_2_vec",
			EmbeddingData:    []float64{0.1, 0.2},
			TopN:             128,
			ExtraOptions:     map[string]interface{}{"num_candidates": 4096},
		}},
	})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	query, ok := searchQuery["query"].(map[string]interface{})
	if !ok {
		t.Fatalf("query missing from %#v", searchQuery)
	}
	knn, ok := query["knn"].(map[string]interface{})
	if !ok {
		t.Fatalf("KNN query missing from %#v", searchQuery)
	}
	knnClause, ok := knn["q_2_vec"].(map[string]interface{})
	if !ok {
		t.Fatalf("KNN clause missing from %#v", knn)
	}
	if knnClause["k"] != float64(128) {
		t.Fatalf("KNN k = %v, want 128", knnClause["k"])
	}
	if _, hasNumCandidates := knnClause["num_candidates"]; hasNumCandidates {
		t.Fatalf("OpenSearch KNN has no num_candidates knob: %#v", knnClause)
	}
	filterJSON, err := json.Marshal(knnClause["filter"])
	if err != nil {
		t.Fatal(err)
	}
	filter := string(filterJSON)
	for _, scope := range []string{"kb-1", "doc-1", "available_int", "category_kwd", "allowed"} {
		if !strings.Contains(filter, scope) {
			t.Fatalf("KNN filter %s lost scope %q", filter, scope)
		}
	}
	if strings.Contains(filter, "query_string") {
		t.Fatalf("dense-only KNN filter contains lexical predicate: %s", filter)
	}
}

func TestSearchKNNFilterCarriesMustNot(t *testing.T) {
	var searchQuery map[string]interface{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&searchQuery); err != nil {
			t.Errorf("decode search query: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"hits":{"total":{"value":0},"hits":[]}}`))
	}))
	defer server.Close()

	engine := newTestEngine(t, server.URL)
	_, err := engine.Search(t.Context(), &types.SearchRequest{
		IndexNames: []string{"ragflow_tenant"},
		KbIDs:      []string{"kb-1"},
		Limit:      10,
		Filter: map[string]interface{}{
			"doc_id":   []string{"doc-1"},
			"must_not": map[string]interface{}{"doc_type_kwd": "excluded"},
		},
		MatchExprs: []interface{}{&types.MatchDenseExpr{
			VectorColumnName: "q_2_vec",
			EmbeddingData:    []float64{0.1, 0.2},
			TopN:             32,
		}},
	})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	knn, ok := searchQuery["query"].(map[string]interface{})["knn"].(map[string]interface{})
	if !ok {
		t.Fatalf("KNN query missing from %#v", searchQuery)
	}
	filterJSON, err := json.Marshal(knn["q_2_vec"].(map[string]interface{})["filter"])
	if err != nil {
		t.Fatal(err)
	}
	filter := string(filterJSON)
	if !strings.Contains(filter, "must_not") || !strings.Contains(filter, "excluded") {
		t.Fatalf("KNN filter %s lost the must_not exclusion, so the vector leg can return docs the text leg rejects", filter)
	}
}

func TestSearchPureVectorAppliesCosineMinScore(t *testing.T) {
	tests := []struct {
		name            string
		extraOptions    map[string]interface{}
		orderBy         *types.OrderByExpr
		wantMinScore    *float64
		wantTrackScores bool
	}{
		{
			name:         "similarity option maps cosine threshold to cosinesimil score",
			extraOptions: map[string]interface{}{"similarity": 0.2},
			wantMinScore: ptrFloat64(0.6),
		},
		{
			name:         "min_score option supported for knowledge_compile reader",
			extraOptions: map[string]interface{}{"min_score": 0.8},
			wantMinScore: ptrFloat64(0.9),
		},
		{
			name:         "threshold string option supported",
			extraOptions: map[string]interface{}{"threshold": "0.5"},
			wantMinScore: ptrFloat64(0.75),
		},
		{
			name:         "zero similarity omits min_score",
			extraOptions: map[string]interface{}{"similarity": 0.0},
			wantMinScore: nil,
		},
		{
			name:         "negative similarity omits min_score",
			extraOptions: map[string]interface{}{"similarity": -0.2},
			wantMinScore: nil,
		},
		{
			name:         "absent similarity omits min_score",
			extraOptions: nil,
			wantMinScore: nil,
		},
		{
			name:            "explicit sort with min_score enables track_scores",
			extraOptions:    map[string]interface{}{"similarity": 0.6},
			orderBy:         (&types.OrderByExpr{}).Desc("create_timestamp_flt"),
			wantMinScore:    ptrFloat64(0.8),
			wantTrackScores: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var searchQuery map[string]interface{}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if err := json.NewDecoder(r.Body).Decode(&searchQuery); err != nil {
					t.Errorf("decode search query: %v", err)
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"hits":{"total":{"value":0},"hits":[]}}`))
			}))
			defer server.Close()

			engine := newTestEngine(t, server.URL)
			_, err := engine.Search(t.Context(), &types.SearchRequest{
				IndexNames: []string{"ragflow_tenant"},
				KbIDs:      []string{"kb-1"},
				Limit:      16,
				OrderBy:    tc.orderBy,
				MatchExprs: []interface{}{&types.MatchDenseExpr{
					VectorColumnName: "q_2_vec",
					EmbeddingData:    []float64{1.0, 0.0},
					TopN:             64,
					ExtraOptions:     tc.extraOptions,
				}},
			})
			if err != nil {
				t.Fatalf("Search: %v", err)
			}

			knn := searchQuery["query"].(map[string]interface{})["knn"].(map[string]interface{})["q_2_vec"].(map[string]interface{})
			if knn["k"] != float64(64) {
				t.Fatalf("knn k = %v, want 64 (must keep top-k instead of radial search)", knn["k"])
			}
			if _, hasClauseMinScore := knn["min_score"]; hasClauseMinScore {
				t.Fatalf("pure vector knn clause must not emit radial min_score: %#v", knn)
			}

			gotMin, hasMin := searchQuery["min_score"]
			if tc.wantMinScore == nil {
				if hasMin {
					t.Fatalf("unexpected top-level min_score = %v", gotMin)
				}
			} else {
				gotFloat, ok := gotMin.(float64)
				if !hasMin || !ok || gotFloat < *tc.wantMinScore-1e-9 || gotFloat > *tc.wantMinScore+1e-9 {
					t.Fatalf("top-level min_score = %#v, want %v", gotMin, *tc.wantMinScore)
				}
			}

			gotTrack, _ := searchQuery["track_scores"].(bool)
			if gotTrack != tc.wantTrackScores {
				t.Fatalf("track_scores = %v, want %v", gotTrack, tc.wantTrackScores)
			}
		})
	}
}

func TestSearchChunkHybridLeavesTopKRecallUnfiltered(t *testing.T) {
	var searchQuery map[string]interface{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&searchQuery); err != nil {
			t.Errorf("decode search query: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"hits":{"total":{"value":0},"hits":[]}}`))
	}))
	defer server.Close()

	engine := newTestEngine(t, server.URL)
	_, err := engine.Search(t.Context(), &types.SearchRequest{
		IndexNames: []string{"ragflow_tenant"},
		KbIDs:      []string{"kb-1"},
		Limit:      64,
		MatchExprs: []interface{}{
			&types.MatchTextExpr{Fields: []string{"content_ltks"}, MatchingText: "hello", TopN: 64},
			&types.MatchDenseExpr{
				VectorColumnName: "q_2_vec",
				EmbeddingData:    []float64{1.0, 0.0},
				TopN:             1024,
				ExtraOptions:     map[string]interface{}{"similarity": 0.5},
			},
			&types.FusionExpr{Method: "weighted_sum", TopN: 64, FusionParams: map[string]interface{}{"weights": "0.001,1"}},
		},
	})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if _, hasTopMin := searchQuery["min_score"]; hasTopMin {
		t.Fatalf("chunk hybrid search must not set top-level min_score (would filter BM25 leg): %#v", searchQuery)
	}
	queries := searchQuery["query"].(map[string]interface{})["hybrid"].(map[string]interface{})["queries"].([]interface{})
	knn := queries[1].(map[string]interface{})["knn"].(map[string]interface{})["q_2_vec"].(map[string]interface{})
	if knn["k"] != float64(1024) {
		t.Fatalf("chunk hybrid knn k = %v, want 1024", knn["k"])
	}
	if _, hasClauseMin := knn["min_score"]; hasClauseMin {
		t.Fatalf("chunk hybrid knn clause must not switch to radial min_score: %#v", knn)
	}
}

func TestSearchMemoryPreservesLongMessageIDs(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"hits":{"total":{"value":1},"hits":[{"_id":"mem-1_1700000000000000002","_index":"memory_tenant","_source":{"message_id":1700000000000000002,"source_id":1700000000000000001,"message_type_kwd":"memory_facts","valid_at_flt":1767600000,"q_2_vec":[0.1,0.2]}}]}}`))
	}))
	defer server.Close()

	engine := newTestEngine(t, server.URL)
	result, err := engine.Search(t.Context(), &types.SearchRequest{
		IndexNames: []string{"memory_tenant"},
		Filter:     map[string]interface{}{"memory_id": []string{"mem-1"}},
		Limit:      1,
	})
	if err != nil || len(result.Chunks) != 1 {
		t.Fatalf("search = %+v, err=%v", result, err)
	}
	chunk := result.Chunks[0]
	assertEqual(t, chunk["message_id"], int64(1700000000000000002))
	assertEqual(t, chunk["source_id"], int64(1700000000000000001))
	assertEqual(t, chunk["valid_at_flt"], float64(1767600000))
	assertEqual(t, chunk["content_embed"], []interface{}{0.1, 0.2})
}

func TestSearchMemoryHybridAppliesVectorMinScore(t *testing.T) {
	tests := []struct {
		name            string
		similarity      float64
		wantHybrid      bool
		wantClauseMin   *float64
		wantClauseK     *float64
		wantKeywordOnly bool
	}{
		{
			name:          "positive threshold switches memory knn leg to min_score",
			similarity:    0.2,
			wantHybrid:    true,
			wantClauseMin: ptrFloat64(0.6),
		},
		{
			name:          "cosine 1.0 clamps to highest valid knn clause min_score",
			similarity:    1.0,
			wantHybrid:    true,
			wantClauseMin: ptrFloat64(maxOpenSearchKNNClauseMinScore),
		},
		{
			name:        "zero similarity keeps top-k knn leg",
			similarity:  0.0,
			wantHybrid:  true,
			wantClauseK: ptrFloat64(5),
		},
		{
			name:            "similarity above 1.0 drops impossible knn leg and runs keyword query",
			similarity:      1.2,
			wantKeywordOnly: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var searchQuery map[string]interface{}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if r.Method == http.MethodHead {
					w.WriteHeader(http.StatusOK)
					return
				}
				if strings.HasSuffix(r.URL.Path, "/_mapping") {
					_, _ = w.Write([]byte(`{"memory_tenant":{"mappings":{"properties":{"q_2_vec":{"type":"knn_vector","dimension":2,"space_type":"cosinesimil"}}}}}`))
					return
				}
				if err := json.NewDecoder(r.Body).Decode(&searchQuery); err != nil {
					t.Errorf("decode search query: %v", err)
				}
				_, _ = w.Write([]byte(`{"hits":{"total":{"value":0},"hits":[]}}`))
			}))
			defer server.Close()

			engine := newTestEngine(t, server.URL)
			_, err := engine.Search(t.Context(), &types.SearchRequest{
				IndexNames: []string{"memory_tenant"},
				Limit:      5,
				Filter:     map[string]interface{}{"memory_id": []string{"mem-1"}, "status": 1},
				OrderBy:    (&types.OrderByExpr{}).Desc("valid_at"),
				MatchExprs: []interface{}{
					&types.MatchTextExpr{Fields: []string{"content"}, MatchingText: "hello", TopN: 100},
					&types.MatchDenseExpr{
						VectorColumnName: "q_2_vec",
						EmbeddingData:    []float64{1.0, 0.0},
						TopN:             5,
						ExtraOptions:     map[string]interface{}{"similarity": tc.similarity},
					},
					&types.FusionExpr{Method: "weighted_sum", TopN: 5, FusionParams: map[string]interface{}{"weights": "0.7,0.3"}},
				},
			})
			if err != nil {
				t.Fatalf("Search: %v", err)
			}
			if _, hasTopMin := searchQuery["min_score"]; hasTopMin {
				t.Fatalf("memory hybrid search must not set top-level min_score: %#v", searchQuery)
			}

			query := searchQuery["query"].(map[string]interface{})
			if tc.wantKeywordOnly {
				if _, hasHybrid := query["hybrid"]; hasHybrid {
					t.Fatalf("expected keyword-only query when similarity > 1.0, got %#v", query)
				}
				if _, hasBool := query["bool"]; !hasBool {
					t.Fatalf("expected bool keyword query, got %#v", query)
				}
				return
			}

			queries := query["hybrid"].(map[string]interface{})["queries"].([]interface{})
			knn := queries[1].(map[string]interface{})["knn"].(map[string]interface{})["q_2_vec"].(map[string]interface{})
			if tc.wantClauseMin != nil {
				if _, hasK := knn["k"]; hasK {
					t.Fatalf("knn clause must omit k when min_score is set: %#v", knn)
				}
				gotMin, ok := knn["min_score"].(float64)
				if !ok || gotMin < *tc.wantClauseMin-1e-9 || gotMin > *tc.wantClauseMin+1e-9 {
					t.Fatalf("knn min_score = %#v, want %v", knn["min_score"], *tc.wantClauseMin)
				}
			}
			if tc.wantClauseK != nil {
				if _, hasMin := knn["min_score"]; hasMin {
					t.Fatalf("unexpected knn min_score = %v", knn["min_score"])
				}
				if knn["k"] != *tc.wantClauseK {
					t.Fatalf("knn k = %v, want %v", knn["k"], *tc.wantClauseK)
				}
			}
		})
	}
}

func ptrFloat64(v float64) *float64 {
	return &v
}

func TestDeleteChunksRequiresDatasetID(t *testing.T) {
	engine := newTestEngine(t, "http://127.0.0.1:1")
	if _, err := engine.DeleteChunks(t.Context(), map[string]interface{}{"id": []string{"a"}}, "ragflow_tenant", ""); err == nil {
		t.Fatal("DeleteChunks with empty datasetID = nil error, want refusal: the tenant index is shared by every dataset")
	}
}

func TestDeleteChunksScopesToDataset(t *testing.T) {
	var deleteQuery map[string]interface{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodHead:
			w.WriteHeader(http.StatusOK)
		case http.MethodPost:
			if err := json.NewDecoder(r.Body).Decode(&deleteQuery); err != nil {
				t.Errorf("decode delete query: %v", err)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"deleted":1}`))
		default:
			t.Errorf("method=%s", r.Method)
			http.Error(w, "unexpected method", http.StatusMethodNotAllowed)
		}
	}))
	defer server.Close()
	engine := newTestEngine(t, server.URL)
	condition := map[string]interface{}{"source_doc_ids": []string{"doc-a"}}
	if _, err := engine.DeleteChunks(t.Context(), condition, "ragflow_tenant", "kb-1"); err != nil {
		t.Fatalf("DeleteChunks: %v", err)
	}
	if _, mutated := condition["kb_id"]; mutated {
		t.Fatal("DeleteChunks mutated the caller's condition map")
	}
	body, err := json.Marshal(deleteQuery)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), `"kb_id":"kb-1"`) {
		t.Fatalf("delete body %s is not scoped to the dataset: a missing kb_id would hit every dataset", body)
	}
}

func TestElideQueryVectorRedactsOpenSearchKNNBody(t *testing.T) {
	body := []byte(`{"query":{"knn":{"q_2_vec":{"vector":[0.1,0.2],"k":3}}}}`)
	elided := esoscommon.ElideQueryVector(body, esoscommon.VectorFieldName)
	if strings.Contains(elided, "0.1") {
		t.Fatalf("ElideQueryVector left the embedding in %s", elided)
	}
	if !strings.Contains(elided, `"vector":"<elided>"`) {
		t.Fatalf("ElideQueryVector = %s, want the vector replaced", elided)
	}
}

func TestKNNScoresSearchesAllCandidateIndices(t *testing.T) {
	searches := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		searches++
		if r.URL.Path != "/ragflow_a,ragflow_b/_search" {
			t.Errorf("KNN search path = %s, want both candidate indices once", r.URL.Path)
		}
		var query map[string]interface{}
		if err := json.NewDecoder(r.Body).Decode(&query); err != nil {
			t.Error(err)
		}
		knn, _ := query["query"].(map[string]interface{})["knn"].(map[string]interface{})
		filter, _ := json.Marshal(knn["q_2_vec"].(map[string]interface{})["filter"])
		if string(filter) != `{"terms":{"id":["a1","a2","b1"]}}` {
			t.Errorf("KNN candidate filter = %s, want candidates from both indices", filter)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"hits":{"hits":[{"_id":"a1","_score":0.9},{"_id":"a2","_score":0.8},{"_id":"b1","_score":0.7}]}}`))
	}))
	defer server.Close()
	eng := newTestEngine(t, server.URL)
	chunks := []map[string]interface{}{
		{"_id": "a1", "_index": "ragflow_a"},
		{"_id": "a2", "_index": "ragflow_a"},
		{"_id": "b1", "_index": "ragflow_b"},
	}
	result, err := eng.KNNScores(t.Context(), chunks, []float64{0.1, 0.2}, 3)
	if err != nil {
		t.Fatal(err)
	}
	if got := eng.GetScores(result); !reflect.DeepEqual(got, map[string]float64{"a1": 0.9, "a2": 0.8, "b1": 0.7}) {
		t.Fatalf("KNN scores = %v, want scores from both indices", got)
	}
	result, err = eng.KNNScores(t.Context(), []map[string]interface{}{{"_id": "unscoped"}}, []float64{0.1, 0.2}, 1)
	if err == nil || result != nil || searches != 1 {
		t.Fatalf("missing index: result = %v, err = %v, searches = %d, want fallback without a cluster-wide query", result, err, searches)
	}
}

func TestUpdateSingleMemoryMessageWaitsForRefresh(t *testing.T) {
	var gotRefresh string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/memory_tenant/_update/memory-1_42" {
			t.Errorf("path=%s, want /memory_tenant/_update/memory-1_42", r.URL.Path)
			http.Error(w, "unexpected request path", http.StatusNotFound)
			return
		}
		gotRefresh = r.URL.Query().Get("refresh")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"result":"updated"}`))
	}))
	defer server.Close()

	engine := newTestEngine(t, server.URL)
	if err := engine.updateSingleMemoryMessage(t.Context(), "memory_tenant", "memory-1_42", map[string]interface{}{"forget_at": "2026-07-27 10:00:00"}); err != nil {
		t.Fatalf("updateSingleMemoryMessage: %v", err)
	}
	if gotRefresh != "wait_for" {
		t.Fatalf("refresh=%q, want wait_for", gotRefresh)
	}
}

func TestDeleteChunksPreservesStringSliceCondition(t *testing.T) {
	var deleteQuery map[string]interface{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodHead:
			w.WriteHeader(http.StatusOK)
		case http.MethodPost:
			if r.URL.Path != "/ragflow_tenant/_delete_by_query" {
				t.Errorf("path=%s, want /ragflow_tenant/_delete_by_query", r.URL.Path)
				http.Error(w, "unexpected request path", http.StatusNotFound)
				return
			}
			if err := json.NewDecoder(r.Body).Decode(&deleteQuery); err != nil {
				t.Errorf("decode delete query: %v", err)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"deleted":3}`))
		default:
			t.Errorf("method=%s", r.Method)
			http.Error(w, "unexpected method", http.StatusMethodNotAllowed)
		}
	}))
	defer server.Close()
	engine := newTestEngine(t, server.URL)
	deleted, err := engine.DeleteChunks(t.Context(), map[string]interface{}{
		"kb_id":          "kb-1",
		"source_doc_ids": []string{"doc-a", "doc-b"},
	}, "ragflow_tenant", "kb-1")
	if err != nil {
		t.Fatalf("DeleteChunks: %v", err)
	}
	if deleted != 3 {
		t.Fatalf("deleted=%d, want 3", deleted)
	}

	query, ok := deleteQuery["query"].(map[string]interface{})
	if !ok {
		t.Fatalf("delete query missing query: %#v", deleteQuery)
	}
	boolQuery, ok := query["bool"].(map[string]interface{})
	if !ok {
		t.Fatalf("delete query missing bool: %#v", query)
	}
	must, ok := boolQuery["must"].([]interface{})
	if !ok || len(must) != 1 {
		t.Fatalf("delete query must=%#v, want one terms clause", boolQuery["must"])
	}
	terms := must[0].(map[string]interface{})["terms"].(map[string]interface{})
	assertEqual(t, terms["source_doc_ids"], []interface{}{"doc-a", "doc-b"})
}

// TestDeleteChunksIDStringSlice guards against the id filter being dropped when
// the caller passes a typed []string. Without a dedicated []string branch in
// the id handling, the generic loop skips the "id" key and DeleteChunks would
// build a match_all query and delete every document in the index.
func TestDeleteChunksIDStringSlice(t *testing.T) {
	var deleteQuery map[string]interface{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodHead:
			w.WriteHeader(http.StatusOK)
		case http.MethodPost:
			if r.URL.Path != "/ragflow_tenant/_delete_by_query" {
				t.Errorf("path=%s, want /ragflow_tenant/_delete_by_query", r.URL.Path)
				http.Error(w, "unexpected request path", http.StatusNotFound)
				return
			}
			if err := json.NewDecoder(r.Body).Decode(&deleteQuery); err != nil {
				t.Errorf("decode delete query: %v", err)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"deleted":2}`))
		default:
			t.Errorf("method=%s", r.Method)
			http.Error(w, "unexpected method", http.StatusMethodNotAllowed)
		}
	}))
	defer server.Close()
	engine := newTestEngine(t, server.URL)
	if _, err := engine.DeleteChunks(t.Context(), map[string]interface{}{
		"id": []string{"doc-a", "doc-b"},
	}, "ragflow_tenant", "kb-1"); err != nil {
		t.Fatalf("DeleteChunks: %v", err)
	}

	query, ok := deleteQuery["query"].(map[string]interface{})
	if !ok {
		t.Fatalf("delete query missing query: %#v", deleteQuery)
	}
	boolQuery, ok := query["bool"].(map[string]interface{})
	if !ok {
		t.Fatalf("delete query missing bool: %#v", query)
	}
	must, ok := boolQuery["must"].([]interface{})
	if !ok || len(must) != 1 {
		t.Fatalf("delete query must=%#v, want one id terms clause (match_all would be a bug)", boolQuery["must"])
	}
	terms, ok := must[0].(map[string]interface{})["terms"].(map[string]interface{})
	if !ok {
		t.Fatalf("must[0] missing terms clause: %#v", must[0])
	}
	assertEqual(t, terms["id"], []interface{}{"doc-a", "doc-b"})
}

// TestUpdateChunksPreservesStringSliceCondition guards the document
// availability switch: the doc-service caller of UpdateChunks
// (updateDocumentChunkAvailability) passes a typed []string id list, and a
// builder that only understands []interface{} silently drops the id clause,
// widening the update-by-query to every chunk of the dataset (kb_id is then the
// only remaining filter).
func TestUpdateChunksPreservesStringSliceCondition(t *testing.T) {
	var updateQuery map[string]interface{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodHead:
			w.WriteHeader(http.StatusOK)
		case http.MethodPost:
			if r.URL.Path != "/ragflow_tenant/_update_by_query" {
				t.Errorf("path=%s, want /ragflow_tenant/_update_by_query", r.URL.Path)
				http.Error(w, "unexpected request path", http.StatusNotFound)
				return
			}
			if err := json.NewDecoder(r.Body).Decode(&updateQuery); err != nil {
				t.Errorf("decode update query: %v", err)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"updated":2}`))
		default:
			t.Errorf("method=%s", r.Method)
			http.Error(w, "unexpected method", http.StatusMethodNotAllowed)
		}
	}))
	defer server.Close()

	engine := newTestEngine(t, server.URL)
	if err := engine.UpdateChunks(t.Context(),
		map[string]interface{}{"id": []string{"chunk-a", "chunk-b"}},
		map[string]interface{}{"available_int": 1, "source_doc_ids": []string{"doc-a"}},
		"ragflow_tenant", "kb-1"); err != nil {
		t.Fatalf("UpdateChunks: %v", err)
	}

	query, ok := updateQuery["query"].(map[string]interface{})
	if !ok {
		t.Fatalf("update query missing query: %#v", updateQuery)
	}
	boolQuery, ok := query["bool"].(map[string]interface{})
	if !ok {
		t.Fatalf("update query missing bool: %#v", query)
	}
	filter, ok := boolQuery["filter"].([]interface{})
	if !ok {
		t.Fatalf("update query missing filter: %#v", boolQuery)
	}
	var gotIDs, gotKB interface{}
	for _, raw := range filter {
		clause, ok := raw.(map[string]interface{})
		if !ok {
			continue
		}
		if terms, ok := clause["terms"].(map[string]interface{}); ok {
			if ids, ok := terms["id"]; ok {
				gotIDs = ids
			}
		}
		if term, ok := clause["term"].(map[string]interface{}); ok {
			if kb, ok := term["kb_id"]; ok {
				gotKB = kb
			}
		}
	}
	if gotIDs == nil {
		t.Fatalf("update filter dropped the id terms clause (would hit the whole dataset): %#v", filter)
	}
	assertEqual(t, gotIDs, []interface{}{"chunk-a", "chunk-b"})
	assertEqual(t, gotKB, "kb-1")

	script, ok := updateQuery["script"].(map[string]interface{})
	if !ok {
		t.Fatalf("update query missing script: %#v", updateQuery)
	}
	source, _ := script["source"].(string)
	if !strings.Contains(source, "ctx._source.available_int=1;") {
		t.Fatalf("script source=%q, want available_int assignment", source)
	}
	if !strings.Contains(source, "ctx._source.source_doc_ids=params.pp_source_doc_ids;") {
		t.Fatalf("script source=%q, want typed []string value assignment", source)
	}
	scriptParams, ok := script["params"].(map[string]interface{})
	if !ok {
		t.Fatalf("update script missing params: %#v", script)
	}
	assertEqual(t, scriptParams["pp_source_doc_ids"], []interface{}{"doc-a"})
}

// TestUpdateChunksPreservesMustNotCondition locks the exclusion half of the
// condition contract. A dropped must_not widens the update to exactly the rows
// the caller asked to exclude (e.g. hybrid_search's
// must_not={"exists":"compile_kwd"} excluding compiled products).
func TestUpdateChunksPreservesMustNotCondition(t *testing.T) {
	var updateQuery map[string]interface{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodHead:
			w.WriteHeader(http.StatusOK)
		case http.MethodPost:
			if r.URL.Path != "/ragflow_tenant/_update_by_query" {
				t.Errorf("path=%s, want /ragflow_tenant/_update_by_query", r.URL.Path)
				http.Error(w, "unexpected request path", http.StatusNotFound)
				return
			}
			if err := json.NewDecoder(r.Body).Decode(&updateQuery); err != nil {
				t.Errorf("decode update query: %v", err)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"updated":1}`))
		default:
			t.Errorf("method=%s", r.Method)
			http.Error(w, "unexpected method", http.StatusMethodNotAllowed)
		}
	}))
	defer server.Close()

	engine := newTestEngine(t, server.URL)
	exclusion := []interface{}{
		map[string]interface{}{"exists": map[string]interface{}{"field": "compile_kwd"}},
	}
	if err := engine.UpdateChunks(t.Context(),
		map[string]interface{}{
			"doc_id":   "doc-1",
			"must_not": map[string]interface{}{"exists": "compile_kwd"},
		},
		map[string]interface{}{"available_int": 0},
		"ragflow_tenant", "kb-1"); err != nil {
		t.Fatalf("UpdateChunks: %v", err)
	}
	boolQuery := mustBoolQuery(t, updateQuery)
	assertEqual(t, boolQuery["must_not"], exclusion)
	if _, ok := boolQuery["filter"]; !ok {
		t.Fatalf("update query lost the positive filter: %#v", boolQuery)
	}

	// A must_not-only condition is an explicit "everything except" scope rather
	// than a dropped filter, so it is accepted and forwarded. DeleteChunks
	// behaves the same way.
	if err := engine.updateChunksByQuery(t.Context(), "ragflow_tenant",
		map[string]interface{}{"must_not": map[string]interface{}{"exists": "compile_kwd"}},
		map[string]interface{}{"available_int": 0}); err != nil {
		t.Fatalf("updateChunksByQuery must_not only: %v", err)
	}
	boolQuery = mustBoolQuery(t, updateQuery)
	assertEqual(t, boolQuery["must_not"], exclusion)
	if _, ok := boolQuery["filter"]; ok {
		t.Fatalf("must_not-only update should carry no positive filter: %#v", boolQuery)
	}
}

// mustBoolQuery extracts query.bool from a captured update-by-query body.
func mustBoolQuery(t *testing.T, body map[string]interface{}) map[string]interface{} {
	t.Helper()
	query, ok := body["query"].(map[string]interface{})
	if !ok {
		t.Fatalf("update query missing query: %#v", body)
	}
	boolQuery, ok := query["bool"].(map[string]interface{})
	if !ok {
		t.Fatalf("update query missing bool: %#v", query)
	}
	return boolQuery
}

// TestUpdateChunksByQueryRejectsUnfilteredUpdate locks the guard: a non-empty
// condition whose keys all get dropped must fail instead of rewriting every row
// of the index.
func TestUpdateChunksByQueryRejectsUnfilteredUpdate(t *testing.T) {
	engine := &Engine{}
	err := engine.updateChunksByQuery(t.Context(), "ragflow_tenant",
		map[string]interface{}{"unsupported_field": struct{}{}},
		map[string]interface{}{"available_int": 1})
	if err == nil {
		t.Fatal("updateChunksByQuery accepted a condition that yields no filter clause")
	}
	if !strings.Contains(err.Error(), "unfiltered update") {
		t.Fatalf("err=%v, want unfiltered update refusal", err)
	}
}

// TestUpdateChunksByQueryFailsOnVersionConflicts locks the conflicts=proceed
// guard: a document skipped by a version conflict still returns 200, and the
// caller must see the incomplete update instead of a success.
func TestUpdateChunksByQueryFailsOnVersionConflicts(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodHead:
			w.WriteHeader(http.StatusOK)
		default:
			if r.URL.Path != "/ragflow_tenant/_update_by_query" {
				t.Errorf("path=%s, want /ragflow_tenant/_update_by_query", r.URL.Path)
				http.Error(w, "unexpected request path", http.StatusNotFound)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"updated":1,"version_conflicts":3}`))
		}
	}))
	defer server.Close()

	engine := newTestEngine(t, server.URL)
	err := engine.updateChunksByQuery(t.Context(), "ragflow_tenant",
		map[string]interface{}{"kb_id": "kb-1"},
		map[string]interface{}{"available_int": 1})
	if err == nil || !strings.Contains(err.Error(), "version conflicts") {
		t.Fatalf("updateChunksByQuery error = %v, want a version-conflict failure", err)
	}
}

// An update-by-query that timed out or reported failures still answers 200;
// the update is incomplete and the caller must see an error.
func TestUpdateChunksByQueryFailsOnIncompleteResponse(t *testing.T) {
	cases := []struct {
		name string
		body string
		want string
	}{
		{name: "timed_out", body: `{"updated":1,"timed_out":true}`, want: "timed out"},
		{name: "failures", body: `{"updated":1,"failures":[{"cause":"mapping error"}]}`, want: "1 failure(s)"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.Method {
				case http.MethodHead:
					w.WriteHeader(http.StatusOK)
				default:
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(tc.body))
				}
			}))
			defer server.Close()

			engine := newTestEngine(t, server.URL)
			err := engine.updateChunksByQuery(t.Context(), "ragflow_tenant",
				map[string]interface{}{"kb_id": "kb-1"},
				map[string]interface{}{"available_int": 1})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("updateChunksByQuery error = %v, want an incomplete-update failure containing %q", err, tc.want)
			}
		})
	}
}

func TestOpenSearchGetFieldsFiltersAndUsesIDFallback(t *testing.T) {
	engine := &Engine{}
	chunks := []map[string]interface{}{
		{
			"_id":                 "fallback-chunk",
			"docnm_kwd":           []interface{}{"guide.md"},
			"content_with_weight": "Alpha beta body.",
			"available_int":       float64(1),
			"ignored":             "not requested",
		},
	}

	got := engine.GetFields(chunks, []string{"id", "docnm_kwd", "content_with_weight", "available_int"})
	fieldMap, ok := got["fallback-chunk"]
	if !ok {
		t.Fatalf("GetFields keys=%v, want fallback-chunk", got)
	}

	assertEqual(t, fieldMap["id"], "fallback-chunk")
	assertEqual(t, fieldMap["docnm_kwd"], "guide.md")
	assertEqual(t, fieldMap["content_with_weight"], "Alpha beta body.")
	assertEqual(t, fieldMap["available_int"], float64(1))

	if _, ok := fieldMap["ignored"]; ok {
		t.Fatalf("field filter leaked unrequested field: %#v", fieldMap)
	}
}

func TestOpenSearchGetFieldsEmptyAndSkippedIDs(t *testing.T) {
	engine := &Engine{}

	if got := engine.GetFields(nil, nil); got == nil || len(got) != 0 {
		t.Fatalf("GetFields(nil)=%#v, want empty non-nil map", got)
	}

	got := engine.GetFields([]map[string]interface{}{
		{"id": "chunk-1", "docnm_kwd": "doc.md"},
		{"id": "", "_id": "fallback-chunk", "docnm_kwd": "fallback.md"},
		{"docnm": "missing-id.md"},
	}, []string{"id", "docnm_kwd"})

	fieldMap, ok := got["chunk-1"]
	if !ok {
		t.Fatalf("GetFields keys=%v, want chunk-1", got)
	}
	assertEqual(t, fieldMap["id"], "chunk-1")
	assertEqual(t, fieldMap["docnm_kwd"], "doc.md")

	if _, ok := got["missing-id.md"]; ok {
		t.Fatalf("chunk without id should be skipped: %#v", got)
	}
	fallbackMap, ok := got["fallback-chunk"]
	if !ok {
		t.Fatalf("GetFields keys=%v, want fallback-chunk", got)
	}

	assertEqual(t, fallbackMap["id"], "fallback-chunk")
	assertEqual(t, fallbackMap["docnm_kwd"], "fallback.md")
}

func TestOpenSearchGetAggregationSplitsCountsAndSorts(t *testing.T) {
	engine := &Engine{}
	chunks := []map[string]interface{}{
		{"tag_kwd": "red###blue###"},
		{"tag_kwd": []interface{}{"blue", " green ", ""}},
		{"tag_kwd": "blue"},
		{"tag_kwd": ""},
		{},
	}

	got := engine.GetAggregation(chunks, "tag_kwd")
	assertEqual(t, aggregationCounts(t, got), map[string]int{"blue": 3, "red": 1, "green": 1})
	if len(got) == 0 || got[0]["key"] != "blue" || got[0]["count"] != 3 {
		t.Fatalf("first aggregation=%#v, want blue count 3", got)
	}
	if len(got) != 3 || got[1]["key"] != "green" || got[2]["key"] != "red" {
		t.Fatalf("tie ordering=%#v, want green before red", got)
	}

	docAgg := engine.GetAggregation([]map[string]interface{}{
		{"docnm_kwd": "guide.md, api.md"},
		{"docnm_kwd": "guide.md"},
	}, "docnm_kwd")
	assertEqual(t, aggregationCounts(t, docAgg), map[string]int{"guide.md": 2, "api.md": 1})

	if got := engine.GetAggregation(chunks, "missing_kwd"); got == nil || len(got) != 0 {
		t.Fatalf("missing aggregation=%#v, want empty non-nil slice", got)
	}
}

func TestOpenSearchGetChunkIDsPreservesOrderWithFallback(t *testing.T) {
	engine := &Engine{}
	chunks := []map[string]interface{}{
		{"id": "source-id", "_id": "hit-id"},
		{"_id": "fallback-id"},
		{"id": ""},
		{"id": 42},
		{"id": "last-id"},
	}

	got := engine.GetChunkIDs(chunks)
	assertEqual(t, got, []string{"source-id", "fallback-id", "last-id"})

	if got := engine.GetChunkIDs(nil); got == nil || len(got) != 0 {
		t.Fatalf("GetChunkIDs(nil)=%#v, want empty non-nil slice", got)
	}
}

func TestOpenSearchGetHighlightUsesRegex(t *testing.T) {
	engine := &Engine{}
	chunks := []map[string]interface{}{
		{
			"_id":                 "full-text",
			"content_with_weight": "Alpha beta.\nbetamax soup. BETA again!",
		},
		{"id": "no-match", "content_with_weight": "Keep the complete text."},
		{"id": "missing"},
	}

	got := engine.GetHighlight(chunks, []string{"beta"}, "content_with_weight")
	assertEqual(t, got, map[string]string{
		"full-text": "Alpha <em>beta</em>.\n<em>betamax</em> soup. <em>BETA</em> again!",
		"no-match":  "Keep the complete text.",
	})
}

func TestOpenSearchGetHighlightExpandsLatinStems(t *testing.T) {
	engine := &Engine{}
	chunks := []map[string]interface{}{
		{
			"_id":                 "latin",
			"content_with_weight": "Required coordinated isolation. Coordinación.",
		},
	}

	got := engine.GetHighlight(chunks, []string{"requir", "coordin", "isol"}, "content_with_weight")
	assertEqual(t, got, map[string]string{
		"latin": "<em>Required</em> <em>coordinated</em> <em>isolation</em>. <em>Coordinación</em>.",
	})
}

func TestOpenSearchGetHighlightPrefersLongKeywords(t *testing.T) {
	engine := &Engine{}

	gotExisting := engine.GetHighlight([]map[string]interface{}{
		{"id": "existing", "content_with_weight": "already <em>marked</em> text"},
	}, []string{"marked"}, "content_with_weight")
	assertEqual(t, gotExisting, map[string]string{"existing": "already <em><em>marked</em></em> text"})

	gotNonEnglish := engine.GetHighlight([]map[string]interface{}{
		{"id": "cn", "content_with_weight": "这是世界。你好世界"},
	}, []string{"世界"}, "content_with_weight")
	assertEqual(t, gotNonEnglish, map[string]string{
		"cn": "这是<em>世界</em>。你好<em>世界</em>",
	})

	gotOverlapping := engine.GetHighlight([]map[string]interface{}{
		{"id": "overlap", "content_with_weight": "世界和世"},
	}, []string{"世", "世界", "世界"}, "content_with_weight")
	assertEqual(t, gotOverlapping, map[string]string{
		"overlap": "<em>世界</em>和<em>世</em>",
	})

	if got := engine.GetHighlight([]map[string]interface{}{{"id": "x"}}, []string{"x"}, "content_with_weight"); got == nil || len(got) != 0 {
		t.Fatalf("missing field highlight=%#v, want empty non-nil map", got)
	}
	if got := engine.GetHighlight([]map[string]interface{}{{"id": "x", "content": "x"}}, nil, "content"); !reflect.DeepEqual(got, map[string]string{"x": "x"}) {
		t.Fatalf("empty keyword highlight=%#v, want unchanged text", got)
	}
}

func aggregationCounts(t *testing.T, aggregation []map[string]interface{}) map[string]int {
	t.Helper()

	counts := make(map[string]int, len(aggregation))
	for _, item := range aggregation {
		key, ok := item["key"].(string)
		if !ok {
			t.Fatalf("aggregation key type=%T in %#v", item["key"], item)
		}
		count, ok := item["count"].(int)
		if !ok {
			t.Fatalf("aggregation count type=%T in %#v", item["count"], item)
		}
		counts[key] = count
	}
	return counts
}

func assertEqual(t *testing.T, got, want interface{}) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}
}

// TestMapMemoryMessageToESDoc: logical message fields are mapped to the
// storage document at insert time — message_type/status collapse to
// their storage counterparts and content is tokenized before write,
// mirroring Python memory/utils/es_conn.py:map_message_to_es_fields.
func TestMapMemoryMessageToESDoc(t *testing.T) {
	doc := esoscommon.MapMemoryMessageToESDoc(map[string]interface{}{
		"id":           "mem-1_42",
		"doc_id":       "mem-1",
		"message_id":   int64(42),
		"message_type": "raw",
		"source_id":    0,
		"memory_id":    "mem-1",
		"agent_id":     "a1",
		"content":      "User Input: hello world\nAgent Response: hi there",
		"status":       true,
		"forget_at":    nil,
	})

	assertEqual(t, doc["message_type_kwd"], "raw")
	if _, ok := doc["message_type"]; ok {
		t.Fatalf("message_type must collapse into message_type_kwd, got %#v", doc)
	}
	assertEqual(t, doc["status_int"], 1)
	if _, ok := doc["status"]; ok {
		t.Fatalf("status must collapse into status_int, got %#v", doc)
	}

	raw := "User Input: hello world\nAgent Response: hi there"
	assertEqual(t, doc["content_ltks"], raw)
	tokenized, ok := doc["tokenized_content_ltks"].(string)
	if !ok || tokenized == "" {
		t.Fatalf("tokenized_content_ltks = %#v, want non-empty tokenized string", doc["tokenized_content_ltks"])
	}
	if _, ok := doc["content"]; ok {
		t.Fatalf("content must not be stored verbatim, got %#v", doc)
	}

	// Untouched fields pass through.
	assertEqual(t, doc["id"], "mem-1_42")
	assertEqual(t, doc["doc_id"], "mem-1")
	assertEqual(t, doc["message_id"], int64(42))
	assertEqual(t, doc["agent_id"], "a1")
	if v, ok := doc["forget_at"]; !ok || v != nil {
		t.Fatalf("forget_at = %#v, want explicit nil", v)
	}
}

// TestMapMemoryMessageESUpdateFieldsRefreshesTokens: writing content via
// the update path recomputes tokenized_content_ltks before write, same
// as the Python update path.
func TestMapMemoryMessageESUpdateFieldsRefreshesTokens(t *testing.T) {
	doc := esoscommon.MapMemoryMessageESUpdateFields(map[string]interface{}{
		"content": "fresh content",
		"status":  0,
	})

	assertEqual(t, doc["content_ltks"], "fresh content")
	tokenized, ok := doc["tokenized_content_ltks"].(string)
	if !ok || tokenized == "" {
		t.Fatalf("tokenized_content_ltks = %#v, want refreshed tokenized string", doc["tokenized_content_ltks"])
	}
	assertEqual(t, doc["status_int"], 0)
}

// A memory keyword search publishes "session_id_contains"; the filter must
// land on the mapped "session_id" keyword field with query metacharacters
// escaped, never on the unmapped "session_id_contains" key.
func TestOpenSearchSessionIDContainsFiltersOnSessionID(t *testing.T) {
	query := buildBoolQueryFromConditionRaw(map[string]interface{}{
		"session_id_contains": `ready*set?`,
	}, nil, false, true)
	if query == nil {
		t.Fatal("buildBoolQueryFromConditionRaw returned nil for session_id_contains")
	}
	raw, err := json.Marshal(query)
	if err != nil {
		t.Fatal(err)
	}
	assertEqual(t, string(raw), `{"bool":{"filter":[{"wildcard":{"session_id":"*ready\\*set\\?*"}}]}}`)

	query = buildBoolQueryFromConditionRaw(map[string]interface{}{
		"session_id": "sess-42",
	}, nil, false, true)
	if query == nil {
		t.Fatal("buildBoolQueryFromConditionRaw returned nil for session_id")
	}
	raw, err = json.Marshal(query)
	if err != nil {
		t.Fatal(err)
	}
	assertEqual(t, string(raw), `{"bool":{"filter":[{"wildcard":{"session_id":"*sess-42*"}}]}}`)

	// A non-string contains value has no wildcard form; it must be dropped
	// rather than turned into a term on the unmapped key.
	if query = buildBoolQueryFromConditionRaw(map[string]interface{}{
		"session_id_contains": 42,
	}, nil, false, true); query != nil {
		t.Fatalf("non-string session_id_contains produced %#v, want nil", query)
	}
}

// rank_features values arrive as nested objects; the projection must keep
// them parseable as the JSON string the reranker reads.
func TestOpenSearchGetFieldsMarshalsRankFeatures(t *testing.T) {
	engine := &Engine{}
	tags := map[string]interface{}{"ml": float64(3), "kb": float64(1)}
	got := engine.GetFields([]map[string]interface{}{
		{"id": "chunk-1", "tag_feas": tags},
	}, []string{"id", "tag_feas"})

	fieldMap, ok := got["chunk-1"]
	if !ok {
		t.Fatalf("GetFields keys=%v, want chunk-1", got)
	}
	raw, ok := fieldMap["tag_feas"].(string)
	if !ok {
		t.Fatalf("tag_feas = %#v (%T), want JSON string", fieldMap["tag_feas"], fieldMap["tag_feas"])
	}
	var parsed map[string]float64
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		t.Fatalf("tag_feas %q is not the JSON form the reranker parses: %v", raw, err)
	}
	assertEqual(t, parsed["ml"], float64(3))
	assertEqual(t, parsed["kb"], float64(1))
}

// TestMemoryIndexPushesNumericRangeCompanions pins the as-of / window pushdown
// on the memory index: the numeric companions must render as a range clause, and
// the absent-column arm must render as an existence check. A dropped map value
// would silently widen the query to every row of the memory.
func TestMemoryIndexPushesNumericRangeCompanions(t *testing.T) {
	query := buildBoolQueryFromConditionRaw(map[string]interface{}{
		"or": []interface{}{
			map[string]interface{}{"valid_at_flt": map[string]interface{}{"lte": float64(100), "gt": 0}},
			map[string]interface{}{"must_not": map[string]interface{}{"exists": "valid_at_flt"}},
		},
	}, nil, false, true)

	outer, _ := query["bool"].(map[string]interface{})["filter"].([]interface{})
	if len(outer) != 1 {
		t.Fatalf("filter clauses = %#v", query)
	}
	should, _ := outer[0].(map[string]interface{})["bool"].(map[string]interface{})["should"].([]interface{})
	if len(should) != 2 {
		t.Fatalf("or arms = %#v", outer[0])
	}
	rangeFilters, _ := should[0].(map[string]interface{})["bool"].(map[string]interface{})["filter"].([]interface{})
	if len(rangeFilters) != 1 {
		t.Fatalf("range arm = %#v", should[0])
	}
	bounds, ok := rangeFilters[0].(map[string]interface{})["range"].(map[string]interface{})["valid_at_flt"].(map[string]interface{})
	if !ok || bounds["lte"] != float64(100) || bounds["gt"] != float64(0) {
		t.Fatalf("range arm = %#v", should[0])
	}
	mustNot, ok := should[1].(map[string]interface{})["bool"].(map[string]interface{})["must_not"].([]interface{})
	if !ok || len(mustNot) != 1 {
		t.Fatalf("absent-column arm = %#v", should[1])
	}
	exists, _ := mustNot[0].(map[string]interface{})["exists"].(map[string]interface{})
	if exists["field"] != "valid_at_flt" {
		t.Fatalf("absent-column arm checks %#v", exists)
	}
}

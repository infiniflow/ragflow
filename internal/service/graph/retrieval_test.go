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

package graph

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"ragflow/internal/common"
	"ragflow/internal/engine"
	"ragflow/internal/engine/types"
	modelModule "ragflow/internal/entity/models"
)

type mockRetrievalEngine struct {
	engine.DocEngine
	results map[string]*types.SearchResult
}

func (m *mockRetrievalEngine) Search(ctx context.Context, req *types.SearchRequest) (*types.SearchResult, error) {
	// --- Contract validation (matches real ES/Infinity preconditions) ---
	if len(req.IndexNames) == 0 {
		return nil, fmt.Errorf("mock: IndexNames cannot be empty")
	}
	if len(req.KbIDs) == 0 {
		return nil, fmt.Errorf("mock: KbIDs cannot be empty")
	}
	// --- Original stubbing logic ---
	kgType, _ := req.Filter["knowledge_graph_kwd"].(string)
	key := kgType
	if ents, ok := req.Filter["entity_kwd"].([]interface{}); ok && len(ents) > 0 {
		key = kgType + ":" + ents[0].(string)
	}
	if r, ok := m.results[key]; ok {
		return r, nil
	}
	if r, ok := m.results[""]; ok {
		return r, nil
	}
	return &types.SearchResult{}, nil
}

// --- entityFromChunk ---

func TestEntityFromChunk_Basic(t *testing.T) {
	chunk := map[string]interface{}{
		"_score":              0.85,
		"rank_flt":            0.9,
		"content_with_weight": "Founder of SpaceX",
		"n_hop_with_weight":   `[{"path":["A","B"],"weights":[0.8]}]`,
	}
	e := entityFromChunk("Elon Musk", chunk)
	if e.Similarity != 0.85 {
		t.Errorf("expected Sim=0.85, got %f", e.Similarity)
	}
	if e.PageRank != 0.9 {
		t.Errorf("expected PageRank=0.9, got %f", e.PageRank)
	}
	if e.Description != "Founder of SpaceX" {
		t.Errorf("expected Description, got %q", e.Description)
	}
	if len(e.NhopEnts) != 1 || len(e.NhopEnts[0].Path) != 2 {
		t.Errorf("expected 1 NhopEnt with 2-path, got %+v", e.NhopEnts)
	}
}

func TestEntityFromChunk_ScoreFallback(t *testing.T) {
	chunk := map[string]interface{}{"score": 0.75}
	e := entityFromChunk("Test", chunk)
	if e.Similarity != 0.75 {
		t.Errorf("expected Sim=0.75 from score field, got %f", e.Similarity)
	}
}

func TestEntityFromChunk_MissingFields(t *testing.T) {
	chunk := map[string]interface{}{}
	e := entityFromChunk("Empty", chunk)
	if e.Similarity != 0 || e.PageRank != 0 || len(e.NhopEnts) != 0 {
		t.Errorf("expected zero defaults, got %+v", e)
	}
}

// --- relationFromChunk ---

func TestRelationFromChunk_Basic(t *testing.T) {
	chunk := map[string]interface{}{
		"from_entity_kwd":     "Elon Musk",
		"to_entity_kwd":       "SpaceX",
		"weight_int":          float64(5),
		"content_with_weight": "Founder",
	}
	rel := relationFromChunk(chunk)
	if rel.From != "Elon Musk" || rel.To != "SpaceX" {
		t.Errorf("expected Elon Musk→SpaceX, got %v", rel)
	}
	if rel.PageRank != 5 {
		t.Errorf("expected weight 5, got %f", rel.PageRank)
	}
}

func TestRelationFromChunk_MissingFrom(t *testing.T) {
	chunk := map[string]interface{}{"to_entity_kwd": "B"}
	edge := relationFromChunk(chunk)
	if edge.From != "" {
		t.Error("expected empty from")
	}
}

// --- searchTypeSamples ---

func TestSearchTypeSamples_Success(t *testing.T) {
	data, _ := json.Marshal(map[string][]string{"PERSON": {"Elon Musk"}})
	mock := &mockRetrievalEngine{
		results: map[string]*types.SearchResult{
			"ty2ents": {Chunks: []map[string]interface{}{
				{"content_with_weight": string(data)},
			}},
		},
	}
	result, err := searchTypeSamples(t.Context(), mock, []string{"ragflow_tenant1"}, []string{"kb1"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(result) != 1 || len(result["PERSON"]) != 1 || result["PERSON"][0] != "Elon Musk" {
		t.Errorf("expected PERSON→[Elon Musk], got %v", result)
	}
}

func TestSearchTypeSamples_Empty(t *testing.T) {
	mock := &mockRetrievalEngine{}
	result, err := searchTypeSamples(t.Context(), mock, []string{"ragflow_tenant1"}, []string{"kb1"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(result) != 0 {
		t.Errorf("expected empty, got %v", result)
	}
}

// --- Retrieval ---

func TestRetrieval_Basic(t *testing.T) {
	mock := &mockRetrievalEngine{
		results: map[string]*types.SearchResult{
			"entity": {Chunks: []map[string]interface{}{
				{"entity_kwd": "Elon Musk", "entity_type_kwd": "PERSON", "rank_flt": 0.9, "_score": 0.85},
			}},
			"relation": {Chunks: []map[string]interface{}{
				{"from_entity_kwd": "Elon Musk", "to_entity_kwd": "SpaceX", "weight_int": float64(5), "_score": 0.85},
			}},
			"community_report": {Chunks: []map[string]interface{}{
				{"docnm_kwd": "Community 1", "content_with_weight": "Report text", "weight_flt": 0.95},
			}},
			"ty2ents": {Chunks: []map[string]interface{}{
				{"content_with_weight": `{"PERSON":["Elon Musk"]}`},
			}},
		},
	}
	result, err := Retrieval(t.Context(), mock, nil, nil, []string{"kb1"}, []string{"tenant1"}, "Elon Musk")
	if err != nil {
		t.Fatalf("Retrieval failed: %v", err)
	}
	if result == nil {
		t.Fatal("expected non-nil result")
	}
	content, ok := result["content_with_weight"].(string)
	if !ok {
		t.Fatal("expected content_with_weight string")
	}
	if content == "" {
		t.Error("expected non-empty KG content")
	}
	if result["similarity"] != 1.0 {
		t.Errorf("expected similarity 1.0, got %v", result["similarity"])
	}
	if result["docnm_kwd"] != "Related content in Knowledge Graph" {
		t.Errorf("unexpected docnm_kwd: %v", result["docnm_kwd"])
	}
}

func TestRetrieval_NoEntities(t *testing.T) {
	mock := &mockRetrievalEngine{}
	result, err := Retrieval(t.Context(), mock, nil, nil, []string{"kb1"}, []string{"tenant1"}, "test")
	if err != nil {
		t.Fatalf("Retrieval failed: %v", err)
	}
	if result == nil {
		t.Fatal("expected non-nil result")
	}
	content, _ := result["content_with_weight"].(string)
	if content != "" {
		t.Errorf("expected empty when no entities found, got %q", content)
	}
}

func TestRetrieval_WithChatModel(t *testing.T) {
	mock := &mockRetrievalEngine{
		results: map[string]*types.SearchResult{
			"entity": {Chunks: []map[string]interface{}{
				{"entity_kwd": "Elon Musk", "entity_type_kwd": "PERSON", "rank_flt": 0.9, "_score": 0.85},
			}},
			"relation": {Chunks: []map[string]interface{}{
				{"from_entity_kwd": "Elon Musk", "to_entity_kwd": "SpaceX", "weight_int": float64(5), "_score": 0.85},
			}},
		},
	}
	// chatModel with nil ModelName so queryRewrite falls back to raw question,
	// but the ty2entsJSON construction path is still exercised.
	chatModel := &modelModule.ChatModel{ModelName: nil, APIConfig: nil}
	result, err := Retrieval(t.Context(), mock, chatModel, nil, []string{"kb1"}, []string{"tenant1"}, "Elon Musk")
	if err != nil {
		t.Fatalf("Retrieval failed: %v", err)
	}
	if result == nil {
		t.Fatal("expected non-nil result")
	}
	content, ok := result["content_with_weight"].(string)
	if !ok {
		t.Fatal("expected content_with_weight string")
	}
	if content == "" {
		t.Error("expected non-empty KG content")
	}
	// Verify "null" does not appear — the ty2entsJSON fix ensures "{}" not "null"
	if strings.Contains(content, "null") {
		t.Error("content should not contain 'null' from ty2entsJSON")
	}
}

// searchCaptureEngine is a minimal mock for testing search requests.
type searchCaptureEngine struct {
	engine.DocEngine
	searchFn func(ctx context.Context, req *types.SearchRequest) (*types.SearchResult, error)
}

func (e *searchCaptureEngine) Search(ctx context.Context, req *types.SearchRequest) (*types.SearchResult, error) {
	if len(req.IndexNames) == 0 {
		return nil, fmt.Errorf("mock: IndexNames cannot be empty")
	}
	if e.searchFn != nil {
		return e.searchFn(ctx, req)
	}
	return &types.SearchResult{}, nil
}

// --- queryRewrite ---

func TestQueryRewrite_Fallback(t *testing.T) {
	ctx := t.Context()
	typeKeywords, entities := queryRewrite(ctx, nil, "What is SpaceX?", "{}")
	if typeKeywords != nil {
		t.Errorf("expected nil typeKeywords when no LLM, got %v", typeKeywords)
	}
	if len(entities) != 1 || entities[0] != "What is SpaceX?" {
		t.Errorf("expected [What is SpaceX?], got %v", entities)
	}
}

func TestQueryRewrite_EmptyQuestion(t *testing.T) {
	ctx := t.Context()
	typeKeywords, entities := queryRewrite(ctx, nil, "", "")
	if typeKeywords != nil || entities != nil {
		t.Errorf("expected nil for empty question, got type=%v entities=%v", typeKeywords, entities)
	}
}

// spyEmbedDriver captures Embed input for testing — enables assertions on what text
// was embedded, not just that embedding succeeded.
type spyEmbedDriver struct {
	modelModule.ModelDriver
	calls         int
	capturedTexts []string
	vector        []float64
	err           error
}

func (s *spyEmbedDriver) Embed(ctx context.Context, _ *string, req modelModule.EmbedRequest, _ *modelModule.APIConfig, _ *modelModule.EmbeddingConfig, _ *common.ModelUsage) ([]modelModule.EmbeddingData, error) {
	s.calls++
	s.capturedTexts = req.Texts
	if s.err != nil {
		return nil, s.err
	}
	return []modelModule.EmbeddingData{{Embedding: s.vector}}, nil
}

// --- pure function: buildMatchDenseExpr ---

func TestBuildMatchDenseExpr_Basic(t *testing.T) {
	vector := []float64{0.1, 0.2, 0.3}
	expr := buildMatchDenseExpr(vector, 10, 0.2)
	if expr.VectorColumnName != "q_3_vec" {
		t.Errorf("expected q_3_vec, got %q", expr.VectorColumnName)
	}
	if len(expr.EmbeddingData) != 3 || expr.EmbeddingData[0] != 0.1 {
		t.Errorf("unexpected embedding data: %v", expr.EmbeddingData)
	}
	if expr.EmbeddingDataType != "float" {
		t.Errorf("expected float, got %q", expr.EmbeddingDataType)
	}
	if expr.DistanceType != "cosine" {
		t.Errorf("expected cosine, got %q", expr.DistanceType)
	}
	if expr.TopN != 10 {
		t.Errorf("expected TopN=10, got %d", expr.TopN)
	}
	sim, ok := expr.ExtraOptions["similarity"].(float64)
	if !ok || sim != 0.2 {
		t.Errorf("expected similarity=0.2, got %v", expr.ExtraOptions["similarity"])
	}
}

func TestBuildMatchDenseExpr_ZeroVector(t *testing.T) {
	expr := buildMatchDenseExpr(nil, 5, 0.0)
	if expr.VectorColumnName != "q_0_vec" {
		t.Errorf("expected q_0_vec for empty vector, got %q", expr.VectorColumnName)
	}
}

// --- pure function: buildFusionExpr ---

func TestBuildFusionExpr_DefaultWeights(t *testing.T) {
	expr := buildFusionExpr(0.5, 0.5, 20)
	if expr.Method != "weighted_sum" {
		t.Errorf("expected weighted_sum, got %q", expr.Method)
	}
	if expr.TopN != 20 {
		t.Errorf("expected TopN=20, got %d", expr.TopN)
	}
	weights, ok := expr.FusionParams["weights"].(string)
	if !ok || weights != "0.50,0.50" {
		t.Errorf("expected weights=0.50,0.50, got %v", expr.FusionParams["weights"])
	}
}

func TestBuildFusionExpr_AsymmetricWeights(t *testing.T) {
	expr := buildFusionExpr(0.3, 0.7, 10)
	weights := expr.FusionParams["weights"].(string)
	if weights != "0.30,0.70" {
		t.Errorf("expected 0.30,0.70, got %q", weights)
	}
}

func TestPipelineSearchExpressions(t *testing.T) {
	for _, tc := range []struct {
		name   string
		driver *spyEmbedDriver
	}{
		{"no embedding model", nil},
		{"embedding failed", &spyEmbedDriver{err: assertError("embed failed")}},
		{"empty embedding", &spyEmbedDriver{}},
		{"hybrid", &spyEmbedDriver{vector: []float64{0.1, 0.2, 0.3}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const query = "Elon Musk SpaceX"
			eng := &searchCaptureEngine{searchFn: func(_ context.Context, req *types.SearchRequest) (*types.SearchResult, error) {
				exprs := req.MatchExprs
				if len(exprs) == 0 {
					t.Errorf("missing match expressions for %v", req.Filter)
					return &types.SearchResult{}, nil
				}
				text, ok := exprs[0].(*types.MatchTextExpr)
				if !ok || text.MatchingText != query {
					t.Errorf("unexpected text query: %+v", exprs)
				}
				if tc.driver == nil || len(tc.driver.vector) == 0 {
					if len(exprs) != 1 {
						t.Errorf("expected text-only fallback, got %+v", exprs)
					}
				} else if len(exprs) != 3 {
					t.Errorf("expected hybrid search, got %+v", exprs)
				} else {
					dense, ok := exprs[1].(*types.MatchDenseExpr)
					if !ok || dense.VectorColumnName != "q_3_vec" || dense.TopN != 123 || dense.ExtraOptions["similarity"] != 0.25 {
						t.Errorf("unexpected dense query: %+v", exprs[1])
					}
					fusion, ok := exprs[2].(*types.FusionExpr)
					if !ok || fusion.Method != "weighted_sum" {
						t.Errorf("unexpected fusion: %+v", exprs[2])
					}
				}
				return &types.SearchResult{}, nil
			}}
			p := NewPipeline(eng, []string{"kb"}, []string{"tenant"}, query, WithDenseTopK(123), WithSimThreshold(0.25))
			if tc.driver != nil {
				p.SetEmbModel(modelModule.NewEmbeddingModel(tc.driver, strPtr("text-embedding"), &modelModule.APIConfig{}, 512))
			}
			if _, err := p.Retrieval(t.Context()); err != nil {
				t.Fatal(err)
			}
			if tc.driver != nil && (tc.driver.calls != 1 || !slices.Equal(tc.driver.capturedTexts, []string{query})) {
				t.Errorf("expected one embedding of %q, got %d calls for %v", query, tc.driver.calls, tc.driver.capturedTexts)
			}
		})
	}
}

// --- Python alignment defaults ---

func TestDefaultValuesMatchPython(t *testing.T) {
	if defaultSimThreshold != 0.3 {
		t.Errorf("expected 0.3 (Python ent_sim_threshold), got %f", defaultSimThreshold)
	}
	if defaultDenseTopK != 1024 {
		t.Errorf("expected 1024 (Python get_vector topk), got %d", defaultDenseTopK)
	}
}

// assertError is a simple error for testing fallback behaviour.
type assertError string

func (e assertError) Error() string { return string(e) }

// --- indexName ---

func TestIndexName_Normal(t *testing.T) {
	result := indexName("tenant1")
	if result != "ragflow_tenant1" {
		t.Errorf("expected ragflow_tenant1, got %q", result)
	}
}

func TestIndexName_Empty(t *testing.T) {
	result := indexName("")
	if result != "ragflow_" {
		t.Errorf("expected ragflow_, got %q", result)
	}
}

// --- searchCommunityContent ---

func TestSearchKGCommunityContent_EmptyEntities(t *testing.T) {
	mock := &mockRetrievalEngine{}
	result := searchCommunityContent(t.Context(), mock, []string{"ragflow_t1"}, []string{"kb1"}, nil, 1, intPtr(100))
	if result != "" {
		t.Errorf("expected empty, got %q", result)
	}
}

func TestSearchKGCommunityContent_WithContent(t *testing.T) {
	mock := &mockRetrievalEngine{
		results: map[string]*types.SearchResult{
			"community_report": {Chunks: []map[string]interface{}{
				{
					"docnm_kwd":           "Community Alpha",
					"content_with_weight": `{"report": "Report text", "evidences": "Evidence text"}`,
				},
			}},
		},
	}
	result := searchCommunityContent(t.Context(), mock, []string{"ragflow_t1"}, []string{"kb1"}, []ScoredEntity{{Entity: "E1"}}, 1, intPtr(500))
	if result == "" {
		t.Fatal("expected non-empty result")
	}
	if !strings.Contains(result, "Community Alpha") {
		t.Errorf("expected title 'Community Alpha', got %q", result)
	}
	if !strings.Contains(result, "Report text") {
		t.Errorf("expected report content, got %q", result)
	}
	if !strings.Contains(result, "Evidence text") {
		t.Errorf("expected evidence, got %q", result)
	}
	if !strings.Contains(result, "# 1.") {
		t.Errorf("expected numbered report (# 1.), got %q", result)
	}
}

func TestCommunityReportsUseOnlyNamesFromTheirDataset(t *testing.T) {
	eng := &searchCaptureEngine{searchFn: func(_ context.Context, req *types.SearchRequest) (*types.SearchResult, error) {
		names := req.Filter["entities_kwd"].([]any)
		if len(req.KbIDs) != 1 || len(names) != 1 || names[0] != map[string]string{"a": "Orion", "b": "Vega"}[req.KbIDs[0]] {
			t.Fatalf("unexpected report scope: %v, %v", req.KbIDs, names)
		}
		weight := map[string]float32{"a": 0.5, "b": 0.9}[req.KbIDs[0]]
		return &types.SearchResult{Chunks: []map[string]any{{"docnm_kwd": names[0], "weight_flt": weight}}}, nil
	}}
	entities := []ScoredEntity{{KBID: "a", Entity: "Orion"}, {KBID: "b", Entity: "Vega"}}
	got := searchCommunityContent(t.Context(), eng, []string{"ragflow_t"}, []string{"a", "b", "c"}, entities, 1, intPtr(500))
	if !strings.Contains(got, "Vega") || strings.Contains(got, "Orion") {
		t.Errorf("expected one highest-weight report, got %q", got)
	}
}

func TestSearchKGCommunityContent_NilMaxToken(t *testing.T) {
	mock := &mockRetrievalEngine{}
	result := searchCommunityContent(t.Context(), mock, []string{"ragflow_t1"}, []string{"kb1"}, []ScoredEntity{{Entity: "E1"}}, 1, nil)
	if result != "" {
		t.Errorf("expected empty when maxToken is nil, got %q", result)
	}
}

func TestSearchKGCommunityContent_ZeroMaxToken(t *testing.T) {
	mock := &mockRetrievalEngine{}
	result := searchCommunityContent(t.Context(), mock, []string{"ragflow_t1"}, []string{"kb1"}, []ScoredEntity{{Entity: "E1"}}, 1, intPtr(0))
	if result != "" {
		t.Errorf("expected empty when maxToken=0, got %q", result)
	}
}

// intPtr returns a pointer to n.
func intPtr(n int) *int { return &n }

// Compiled graph rows have name_kwd, but no rank_flt or weight_int.
func TestRetrievalCompiledGraph(t *testing.T) {
	eng := &searchCaptureEngine{searchFn: func(_ context.Context, req *types.SearchRequest) (*types.SearchResult, error) {
		switch req.Filter["knowledge_graph_kwd"] {
		case "entity":
			if len(req.MatchExprs) == 0 {
				t.Error("a query without type keywords should not boost every entity")
				return &types.SearchResult{}, nil
			}
			text, ok := req.MatchExprs[0].(*types.MatchTextExpr)
			if !ok || !slices.Contains(text.Fields, "name_kwd^10") || !slices.Contains(req.SelectFields, "name_kwd") {
				t.Errorf("compiled name must be searched and projected: %+v, %v", text, req.SelectFields)
			}
			return &types.SearchResult{Chunks: []map[string]any{
				{"name_kwd": "orion", "_score": 0.8, "content_with_weight": `{"name":"Orion","description":"A constellation"}`},
				{"name_kwd": "below", "_score": 0.1},
			}}, nil
		case "relation":
			return &types.SearchResult{Chunks: []map[string]any{
				{"from_entity_kwd": "Orion", "to_entity_kwd": "Rigel", "_score": 0.7, "content_with_weight": `{"description":"Contains Rigel"}`},
			}}, nil
		}
		return &types.SearchResult{}, nil
	}}
	got, err := NewPipeline(eng, []string{"kb"}, []string{"tenant"}, "orion").Retrieval(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	const want = `---- Entities ----
Entity,Score,Description
Orion,0.80,A constellation
---- Relations ----
From Entity,To Entity,Score,Description
Orion,Rigel,0.70,Contains Rigel
`
	if got["content_with_weight"] != want {
		t.Errorf("unexpected graph summary:\n%s\nwant:\n%s", got["content_with_weight"], want)
	}
}

func TestCompiledEntityTypeBoost(t *testing.T) {
	eng := &searchCaptureEngine{searchFn: func(_ context.Context, req *types.SearchRequest) (*types.SearchResult, error) {
		if !slices.Contains(req.SelectFields, "name_kwd") || !slices.Contains(req.SelectFields, "kb_id") || req.Filter["entity_type_kwd"] == nil {
			t.Errorf("expected a type-filtered name lookup, got %+v", req)
		}
		return &types.SearchResult{Chunks: []map[string]any{{"kb_id": []string{"a"}, "name_kwd": []string{"orion"}}}}, nil
	}}
	p := NewPipeline(eng, []string{"a", "b"}, []string{"tenant"}, "orion")
	matches := p.searchEntityTypes(t.Context(), []string{"constellation"})
	entities, relations := rankGraph([]KGEntity{
		{KBID: "a", Name: "Orion", Similarity: 0.5}, {KBID: "b", Name: "Orion", Similarity: 0.5},
	}, []KGRelation{
		{KBID: "a", From: "Orion", To: "Rigel", Sim: 0.4}, {KBID: "b", From: "Orion", To: "Rigel", Sim: 0.4},
	}, matches, 6, 6)
	if len(entities) != 2 || entities[0].KBID != "a" || entities[0].Score != 1 || entities[1].Score != 0.5 || len(relations) != 2 || relations[0].KBID != "a" || relations[0].Score != 0.8 || relations[1].Score != 0.4 {
		t.Errorf("boost should only apply to dataset a: entities=%+v relations=%+v", entities, relations)
	}
}

func TestRetrievalKeepsBestGraphHit(t *testing.T) {
	entities := []map[string]any{
		{"entity_kwd": "Orion", "_score": 0.95, "rank_flt": 1.0, "content_with_weight": "best entity"},
		{"name_kwd": "orion", "_score": 0.6, "content_with_weight": `{"name":"ORION","description":"case variant"}`},
		{"name_kwd": "orion", "_score": 0.45, "content_with_weight": `{"name":"Orion","description":"weak entity"}`},
		{"name_kwd": "orion", "_score": 0.95, "content_with_weight": ""},
	}
	relations := []map[string]any{
		{"from_entity_kwd": "orion", "to_entity_kwd": "RIGEL", "_score": 0.9, "content_with_weight": "weak edge"},
		{"from_entity_kwd": []string{"Orion"}, "to_entity_kwd": "Rigel", "_score": 0.6, "weight_int": 2, "content_with_weight": "best edge"},
		{"from_entity_kwd": "Orion", "to_entity_kwd": "Rigel", "_score": 1.2, "content_with_weight": "tied edge"},
	}
	eng := &searchCaptureEngine{searchFn: func(_ context.Context, req *types.SearchRequest) (*types.SearchResult, error) {
		switch req.Filter["knowledge_graph_kwd"] {
		case "entity":
			return &types.SearchResult{Chunks: entities}, nil
		case "relation":
			return &types.SearchResult{Chunks: relations}, nil
		}
		return &types.SearchResult{}, nil
	}}
	const want = `---- Entities ----
Entity,Score,Description
Orion,0.95,best entity
---- Relations ----
From Entity,To Entity,Score,Description
Orion,Rigel,1.20,best edge
`
	for range 2 {
		got, err := NewPipeline(eng, []string{"kb"}, []string{"tenant"}, "orion").Retrieval(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if got["content_with_weight"] != want {
			t.Errorf("duplicate graph hits: got\n%s\nwant\n%s", got["content_with_weight"], want)
		}
		slices.Reverse(entities)
		slices.Reverse(relations)
	}
}

func TestGraphRetrievalFiltersUnavailableRows(t *testing.T) {
	eng := &searchCaptureEngine{searchFn: func(_ context.Context, req *types.SearchRequest) (*types.SearchResult, error) {
		if req.Filter["available_int"] != 1 {
			t.Errorf("graph lookup did not exclude disabled rows: %v", req.Filter)
		}
		if req.Filter["knowledge_graph_kwd"] == "entity" {
			return &types.SearchResult{Chunks: []map[string]any{{"name_kwd": "orion", "_score": 0.8}}}, nil
		}
		return &types.SearchResult{}, nil
	}}
	p := NewPipeline(eng, []string{"kb"}, []string{"tenant"}, "orion")
	p.SetChatModel(&modelModule.ChatModel{})
	if _, err := p.Retrieval(t.Context()); err != nil {
		t.Fatal(err)
	}
	p.searchEntityTypes(t.Context(), []string{"constellation"})
}

func TestRetrievalScopesGraphToKnowledgeBase(t *testing.T) {
	eng := &searchCaptureEngine{searchFn: func(_ context.Context, req *types.SearchRequest) (*types.SearchResult, error) {
		if !slices.Contains(req.SelectFields, "kb_id") && req.Filter["knowledge_graph_kwd"] != "community_report" {
			t.Errorf("missing kb_id: %v", req.SelectFields)
		}
		switch req.Filter["knowledge_graph_kwd"] {
		case "entity":
			return &types.SearchResult{Chunks: []map[string]any{
				{"kb_id": []any{"a"}, "entity_kwd": "Apple", "_score": 0.8, "content_with_weight": "fruit", "n_hop_with_weight": `[{"path":["APPLE","store"],"weights":[1]}]`},
				{"kb_id": "b", "name_kwd": "apple", "_score": 0.8, "content_with_weight": `{"name":"Apple","description":"company"}`},
			}}, nil
		case "relation":
			return &types.SearchResult{Chunks: []map[string]any{
				{"kb_id": "a", "from_entity_kwd": "Apple", "to_entity_kwd": "Store", "_score": 0.5, "content_with_weight": "grocer"},
				{"kb_id": []string{"b"}, "from_entity_kwd": "Apple", "to_entity_kwd": "Store", "_score": 0.5, "content_with_weight": "retailer"},
			}}, nil
		}
		return &types.SearchResult{}, nil
	}}
	got, err := NewPipeline(eng, []string{"a", "b"}, []string{"tenant"}, "apple").Retrieval(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	const want = `---- Entities ----
Entity,Score,Description
Apple,0.80,fruit
Apple,0.80,company
---- Relations ----
From Entity,To Entity,Score,Description
Apple,Store,0.70,grocer
Apple,Store,0.50,retailer
`
	if got["content_with_weight"] != want {
		t.Errorf("unexpected cross-dataset graph:\n%s\nwant:\n%s", got["content_with_weight"], want)
	}
}

func TestRetrievalKeepsPathsFromDuplicateRows(t *testing.T) {
	rows := []map[string]any{
		{"entity_kwd": "Orion", "_score": 0.6, "n_hop_with_weight": `[{"path":["Orion","Rigel"],"weights":[1]}]`},
		{"entity_kwd": "Orion", "_score": 0.4, "n_hop_with_weight": `[{"path":["orion","RIGEL"],"weights":[2]},{"path":["Orion","Bellatrix"],"weights":[1]}]`},
		{"name_kwd": "orion", "_score": 0.9, "content_with_weight": `{"name":"Orion","description":"constellation"}`},
	}
	eng := &mockRetrievalEngine{results: map[string]*types.SearchResult{"entity": {Chunks: rows}}}
	for range 2 {
		got, err := NewPipeline(eng, []string{"kb"}, []string{"tenant"}, "orion").Retrieval(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		content := got["content_with_weight"].(string)
		for _, line := range []string{"Orion,0.90,constellation", "Orion,Rigel,0.60,", "Orion,Bellatrix,0.20,"} {
			if !strings.Contains(content, line) {
				t.Errorf("missing %q in summary:\n%s", line, content)
			}
		}
		slices.Reverse(rows)
	}
}

func TestCompiledEntitySpelling(t *testing.T) {
	if got := entityName(map[string]any{"name_kwd": "pump-001", "content_with_weight": `{"name":"-1","text":"  ","entity_name":"Pump-001"}`}); got != "Pump-001" {
		t.Errorf("empty aliases should be skipped, got %q", got)
	}
	for _, field := range []string{"name", "text", "term", "title", "entity", "entity_name", "id"} {
		raw := fmt.Sprintf(`{"%s":" Pump-001  A "}`, field)
		if name := entityName(map[string]any{"name_kwd": "pump-001 a", "content_with_weight": raw}); name != "Pump-001  A" {
			t.Errorf("%s: got %q", field, name)
		}
	}
	for _, raw := range []string{`{"name":"other","entity_name":"Pump-001"}`, `bad JSON`} {
		if name := entityName(map[string]any{"name_kwd": "pump-001", "content_with_weight": raw}); name != "pump-001" {
			t.Errorf("unrelated payload changed name: %q", name)
		}
	}
}

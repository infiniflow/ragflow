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

//go:build integration

package opensearch

import (
	"context"
	"os"
	"testing"

	"ragflow/internal/engine/tablequery"
	"ragflow/internal/engine/types"
	"ragflow/internal/server/config"
)

// Integration tests against a real OpenSearch cluster (the docker one on
// localhost:1201 by default). Run with:
//
//	OS_TEST=1 go test -tags integration ./internal/engine/opensearch/ -run TestOpenSearch -count=1 -v
//
// The cluster is only ever touched through the engine API; every test cleans
// up the indices it creates.

const (
	osTestIndex = "ragflow_os_it_chunk"
	osTestKBID  = "kb-os-it"
	osTestDim   = 768
)

func getOSTestConfig() config.OpenSearchConfig {
	hosts := os.Getenv("OS_HOST")
	if hosts == "" {
		hosts = os.Getenv("OS_HOSTS")
	}
	if hosts == "" {
		hosts = "http://localhost:1201"
	}
	username := os.Getenv("OS_USERNAME")
	if username == "" {
		username = "admin"
	}
	password := os.Getenv("OS_PASSWORD")
	if password == "" {
		password = "infini_rag_flow_OS_01"
	}
	return config.OpenSearchConfig{
		Hosts:    hosts,
		Username: username,
		Password: password,
	}
}

// requireOSTestCluster guards the OpenSearch integration suite. The cluster is
// not part of the CI dependency stack, so the suite is opt-in through OS_TEST,
// mirroring the env-var gating the other engine-specific suites use.
func requireOSTestCluster(t *testing.T) {
	t.Helper()
	if os.Getenv("OS_TEST") != "1" {
		t.Skip("set OS_TEST=1 (and optionally OS_HOST/OS_USERNAME/OS_PASSWORD) to run the OpenSearch integration tests")
	}
}

func osTestVector(base float64) []float64 {
	v := make([]float64, osTestDim)
	for i := range v {
		v[i] = base + float64(i%7)*0.01
	}
	return v
}

func osTestChunks() []map[string]interface{} {
	return []map[string]interface{}{
		{
			"id":                  "c1",
			"doc_id":              "d1",
			"kb_id":               osTestKBID,
			"available_int":       1,
			"content_with_weight": "hello world ragflow vector search test",
			"content_tks":         "hello world ragflow vector search test",
			"content_ltks":        "hello world ragflow vector search test",
			"title_tks":           "doc one",
			"title_ltks":          "doc one",
			"q_768_vec":           osTestVector(0.0),
		},
		{
			"id":                  "c2",
			"doc_id":              "d1",
			"kb_id":               osTestKBID,
			"available_int":       1,
			"content_with_weight": "another document about opensearch",
			"content_tks":         "another document about opensearch",
			"content_ltks":        "another document about opensearch",
			"title_tks":           "doc two",
			"title_ltks":          "doc two",
			"q_768_vec":           osTestVector(10.0),
		},
	}
}

func osTestSearchReq(exprs []interface{}) *types.SearchRequest {
	return &types.SearchRequest{
		IndexNames: []string{osTestIndex},
		KbIDs:      []string{osTestKBID},
		Limit:      10,
		MatchExprs: exprs,
	}
}

// TestOpenSearchChunkLifecycle exercises the chunk path end to end against a
// real cluster: index creation from os_mapping.json, bulk insert, text /
// vector / hybrid search, KNN second-pass scores, update, delete and drop.
func TestOpenSearchChunkLifecycle(t *testing.T) {
	requireOSTestCluster(t)
	eng, err := NewEngine(t.Context(), getOSTestConfig())
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}

	if err := eng.DropChunkStore(t.Context(), osTestIndex, osTestKBID); err != nil {
		t.Fatalf("DropChunkStore (cleanup): %v", err)
	}
	// t.Context() is cancelled by the time Cleanup runs; use a fresh context so
	// the teardown delete actually reaches the cluster.
	t.Cleanup(func() {
		_ = eng.DropChunkStore(context.Background(), osTestIndex, osTestKBID)
	})

	if err := eng.CreateChunkStore(t.Context(), osTestIndex, osTestKBID, osTestDim, "", "zh"); err != nil {
		t.Fatalf("CreateChunkStore: %v", err)
	}

	if _, err := eng.InsertChunks(t.Context(), osTestChunks(), osTestIndex, osTestKBID, "zh"); err != nil {
		t.Fatalf("InsertChunks: %v", err)
	}

	// Read back: the stored doc must keep the physical field names and the
	// datasetID-scoped kb_id.
	stored, err := eng.GetChunk(t.Context(), osTestIndex, "c1", []string{osTestKBID})
	if err != nil {
		t.Fatalf("GetChunk: %v", err)
	}
	sm, ok := stored.(map[string]interface{})
	if !ok {
		t.Fatalf("GetChunk returned %T, want map[string]interface{}", stored)
	}
	if v, ok := sm["content_ltks"].(string); !ok || v != "hello world ragflow vector search test" {
		t.Errorf("stored content_ltks = %#v", sm["content_ltks"])
	}
	if v, ok := sm["kb_id"].(string); !ok || v != osTestKBID {
		t.Errorf("stored kb_id = %#v, want %s", sm["kb_id"], osTestKBID)
	}

	// Pure text search
	textRes, err := eng.Search(t.Context(), osTestSearchReq([]interface{}{
		&types.MatchTextExpr{Fields: []string{"content_ltks"}, MatchingText: "hello world", TopN: 10},
	}))
	if err != nil {
		t.Fatalf("Search text: %v", err)
	}
	if len(textRes.Chunks) != 1 || textRes.Chunks[0]["id"] != "c1" {
		t.Fatalf("text search: got chunks %v; want 1 chunk c1", textRes.Chunks)
	}

	// Pure vector search: c1 (vector 0) must rank first for a query near it.
	vecRes, err := eng.Search(t.Context(), osTestSearchReq([]interface{}{
		&types.MatchDenseExpr{VectorColumnName: "q_768_vec", EmbeddingData: osTestVector(0.0), TopN: 10},
	}))
	if err != nil {
		t.Fatalf("Search vector: %v", err)
	}
	if len(vecRes.Chunks) != 2 || vecRes.Chunks[0]["id"] != "c1" {
		t.Fatalf("vector search: got chunks %v; want 2 chunks c1 first", vecRes.Chunks)
	}

	// Hybrid search (text + vector + weighted-sum fusion) through the
	// normalization search pipeline: first verify aligned legs preserve c1
	// across standard and edge weights, then use conflicting text (c1) vs
	// vector (c2) winners to prove weights actually flip top rank on cluster.
	for _, wExpr := range []string{"0.5,0.5", "0.001,1", "0.0,1.0"} {
		hybRes, err := eng.Search(t.Context(), osTestSearchReq([]interface{}{
			&types.MatchTextExpr{Fields: []string{"content_ltks"}, MatchingText: "hello world", TopN: 10},
			&types.MatchDenseExpr{VectorColumnName: "q_768_vec", EmbeddingData: osTestVector(0.0), TopN: 10},
			&types.FusionExpr{Method: "weighted_sum", FusionParams: map[string]interface{}{"weights": wExpr}},
		}))
		if err != nil {
			t.Fatalf("Search hybrid (weights=%q): %v", wExpr, err)
		}
		if len(hybRes.Chunks) != 2 || hybRes.Chunks[0]["id"] != "c1" {
			t.Fatalf("hybrid search (weights=%q): got chunks %v; want 2 chunks c1 first", wExpr, hybRes.Chunks)
		}
	}
	for _, tc := range []struct {
		weights string
		wantTop string
	}{
		{weights: "1.0,0.0", wantTop: "c1"},
		{weights: "0.001,1", wantTop: "c2"},
		{weights: "0.0,1.0", wantTop: "c2"},
	} {
		hybRes, err := eng.Search(t.Context(), osTestSearchReq([]interface{}{
			&types.MatchTextExpr{Fields: []string{"content_ltks"}, MatchingText: "hello world", TopN: 10},
			&types.MatchDenseExpr{VectorColumnName: "q_768_vec", EmbeddingData: osTestVector(10.0), TopN: 10},
			&types.FusionExpr{Method: "weighted_sum", FusionParams: map[string]interface{}{"weights": tc.weights}},
		}))
		if err != nil {
			t.Fatalf("Search hybrid conflicting legs (weights=%q): %v", tc.weights, err)
		}
		if len(hybRes.Chunks) != 2 || hybRes.Chunks[0]["id"] != tc.wantTop {
			t.Fatalf("hybrid search conflicting legs (weights=%q): got chunks %v; want 2 chunks %s first", tc.weights, hybRes.Chunks, tc.wantTop)
		}
	}

	// KNN second-pass scores: c1 is the nearest neighbour.
	knnRes, err := eng.KNNScores(t.Context(), []map[string]interface{}{
		{"_id": "c1", "_index": osTestIndex},
		{"_id": "c2", "_index": osTestIndex},
	}, osTestVector(0.0), 2)
	if err != nil {
		t.Fatalf("KNNScores: %v", err)
	}
	scores := eng.GetScores(knnRes)
	if s1, ok := scores["c1"]; !ok || s1 < scores["c2"] {
		t.Fatalf("KNNScores: c1 must outrank c2, got %v", scores)
	}

	// Update + read back
	if err := eng.UpdateChunks(t.Context(), map[string]interface{}{"id": "c1"}, map[string]interface{}{"title_tks": "updated title"}, osTestIndex, osTestKBID); err != nil {
		t.Fatalf("UpdateChunks: %v", err)
	}
	after, err := eng.GetChunk(t.Context(), osTestIndex, "c1", []string{osTestKBID})
	if err != nil {
		t.Fatalf("GetChunk after update: %v", err)
	}
	afterMap, ok := after.(map[string]interface{})
	if !ok {
		t.Fatalf("GetChunk after update returned %T, want map[string]interface{}", after)
	}
	if v, ok := afterMap["title_tks"].(string); !ok || v != "updated title" {
		t.Fatalf("updated title_tks = %#v", afterMap["title_tks"])
	}

	// Delete by kb_id
	deleted, err := eng.DeleteChunks(t.Context(), map[string]interface{}{"kb_id": osTestKBID}, osTestIndex, osTestKBID)
	if err != nil {
		t.Fatalf("DeleteChunks: %v", err)
	}
	if deleted != 2 {
		t.Fatalf("DeleteChunks deleted %d, want 2", deleted)
	}

	exists, err := eng.ChunkStoreExists(t.Context(), osTestIndex, osTestKBID)
	if err != nil {
		t.Fatalf("ChunkStoreExists: %v", err)
	}
	if !exists {
		t.Fatal("ChunkStoreExists = false after chunk deletion")
	}
}

// TestOpenSearchSQL runs a plain SELECT against the real cluster's SQL plugin.
func TestOpenSearchSQL(t *testing.T) {
	requireOSTestCluster(t)
	eng, err := NewEngine(t.Context(), getOSTestConfig())
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}

	if err := eng.CreateChunkStore(t.Context(), osTestIndex, osTestKBID, osTestDim, "", "zh"); err != nil {
		t.Fatalf("CreateChunkStore: %v", err)
	}
	t.Cleanup(func() {
		_ = eng.DropChunkStore(context.Background(), osTestIndex, osTestKBID)
	})

	const osSQLTestKBID = "11111111-1111-1111-1111-111111111111"
	chunks := osTestChunks()
	for _, c := range chunks {
		c["kb_id"] = osSQLTestKBID
	}
	if _, err := eng.InsertChunks(t.Context(), chunks, osTestIndex, osSQLTestKBID, "zh"); err != nil {
		t.Fatalf("InsertChunks: %v", err)
	}

	vq, err := tablequery.Validate(tablequery.Scope{
		TenantID:  "os_it",
		TableName: osTestIndex,
		KBIDs:     []string{osSQLTestKBID},
		Fields: tablequery.FieldsFromFieldMap(map[string]interface{}{
			"id":        "ID",
			"title_tks": "Title",
		}),
	}, tablequery.Query{
		Select: []string{"id", "title_tks"},
	}, false)
	if err != nil {
		t.Fatalf("tablequery.Validate: %v", err)
	}
	rows, err := eng.ExecuteTableQuery(t.Context(), vq)
	if err != nil {
		t.Fatalf("ExecuteTableQuery: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("ExecuteTableQuery returned %d rows, want 2", len(rows))
	}
}

func osBasisVector(x, y float64) []float64 {
	v := make([]float64, osTestDim)
	v[0] = x
	v[1] = y
	return v
}

// TestOpenSearchPureVectorSimilarityThreshold verifies end-to-end against a
// real OpenSearch cluster that pure-vector searches honour cosine similarity
// thresholds (translated to OpenSearch's cosinesimil score space (1+cos)/2).
func TestOpenSearchPureVectorSimilarityThreshold(t *testing.T) {
	requireOSTestCluster(t)
	eng, err := NewEngine(t.Context(), getOSTestConfig())
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}

	const idx = "ragflow_os_it_vec_threshold"
	if err := eng.DropChunkStore(t.Context(), idx, osTestKBID); err != nil {
		t.Fatalf("DropChunkStore (cleanup): %v", err)
	}
	t.Cleanup(func() {
		_ = eng.DropChunkStore(context.Background(), idx, osTestKBID)
	})

	if err := eng.CreateChunkStore(t.Context(), idx, osTestKBID, osTestDim, "", "en"); err != nil {
		t.Fatalf("CreateChunkStore: %v", err)
	}

	chunks := []map[string]interface{}{
		{
			"id":                  "same",
			"doc_id":              "d1",
			"kb_id":               osTestKBID,
			"available_int":       1,
			"content_with_weight": "exact match",
			"content_ltks":        "exact match",
			"q_768_vec":           osBasisVector(1.0, 0.0), // cos = 1.0 -> score = 1.0
		},
		{
			"id":                  "mid",
			"doc_id":              "d1",
			"kb_id":               osTestKBID,
			"available_int":       1,
			"content_with_weight": "moderate match",
			"content_ltks":        "moderate match",
			"q_768_vec":           osBasisVector(0.6, 0.8), // cos = 0.6 -> score = 0.8
		},
		{
			"id":                  "orth",
			"doc_id":              "d1",
			"kb_id":               osTestKBID,
			"available_int":       1,
			"content_with_weight": "orthogonal",
			"content_ltks":        "orthogonal",
			"q_768_vec":           osBasisVector(0.0, 1.0), // cos = 0.0 -> score = 0.5
		},
	}
	if _, err := eng.InsertChunks(t.Context(), chunks, idx, osTestKBID, "en"); err != nil {
		t.Fatalf("InsertChunks: %v", err)
	}

	queryVec := osBasisVector(1.0, 0.0)
	search := func(extra map[string]interface{}) *types.SearchResult {
		t.Helper()
		res, err := eng.Search(t.Context(), &types.SearchRequest{
			IndexNames: []string{idx},
			KbIDs:      []string{osTestKBID},
			Limit:      10,
			MatchExprs: []interface{}{&types.MatchDenseExpr{
				VectorColumnName: "q_768_vec",
				EmbeddingData:    queryVec,
				TopN:             10,
				ExtraOptions:     extra,
			}},
		})
		if err != nil {
			t.Fatalf("Search(%v): %v", extra, err)
		}
		return res
	}

	// Threshold 0.2 (cos >= 0.2): keeps same (1.0) and mid (0.6), drops orth (0.0).
	res := search(map[string]interface{}{"similarity": 0.2})
	if res.Total != 2 || len(res.Chunks) != 2 || res.Chunks[0]["id"] != "same" || res.Chunks[1]["id"] != "mid" {
		t.Fatalf("similarity=0.2: got total=%d chunks=%v; want [same, mid]", res.Total, res.Chunks)
	}

	// Threshold 0.8 (cos >= 0.8) via min_score key: keeps only same.
	res = search(map[string]interface{}{"min_score": 0.8})
	if res.Total != 1 || len(res.Chunks) != 1 || res.Chunks[0]["id"] != "same" {
		t.Fatalf("min_score=0.8: got total=%d chunks=%v; want [same]", res.Total, res.Chunks)
	}

	// Threshold > 1.0: filters out everything without raising an OpenSearch error.
	res = search(map[string]interface{}{"similarity": 1.1})
	if res.Total != 0 || len(res.Chunks) != 0 {
		t.Fatalf("similarity=1.1: got total=%d chunks=%v; want empty", res.Total, res.Chunks)
	}

	// Unset threshold: returns all 3 neighbours.
	res = search(nil)
	if res.Total != 3 || len(res.Chunks) != 3 {
		t.Fatalf("no threshold: got total=%d chunks=%v; want 3", res.Total, res.Chunks)
	}
}

// TestOpenSearchMemoryHybridSimilarityThreshold verifies end-to-end against a
// real OpenSearch cluster that memory hybrid searches enforce the vector
// similarity threshold on the kNN leg without breaking BM25 matches.
func TestOpenSearchMemoryHybridSimilarityThreshold(t *testing.T) {
	requireOSTestCluster(t)
	eng, err := NewEngine(t.Context(), getOSTestConfig())
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}

	const memIndex = "memory_os_it_threshold"
	const memID = "mem-os-it"
	if err := eng.DropChunkStore(t.Context(), memIndex, memID); err != nil {
		t.Fatalf("DropChunkStore (cleanup): %v", err)
	}
	t.Cleanup(func() {
		_ = eng.DropChunkStore(context.Background(), memIndex, memID)
	})

	if err := eng.CreateChunkStore(t.Context(), memIndex, memID, osTestDim, "", "en"); err != nil {
		t.Fatalf("CreateChunkStore: %v", err)
	}

	messages := []map[string]interface{}{
		{
			"id":           memID + "_1",
			"doc_id":       memID + "_1",
			"message_id":   int64(1),
			"memory_id":    memID,
			"message_type": "raw",
			"status":       1,
			"valid_at":     "2026-01-01 00:00:00",
			"content":      "alpha deployment note",
			"q_768_vec":    osBasisVector(1.0, 0.0), // cos = 1.0
		},
		{
			"id":           memID + "_2",
			"doc_id":       memID + "_2",
			"message_id":   int64(2),
			"memory_id":    memID,
			"message_type": "raw",
			"status":       1,
			"valid_at":     "2026-01-02 00:00:00",
			"content":      "unrelated lunch recipe",
			"q_768_vec":    osBasisVector(0.0, 1.0), // cos = 0.0
		},
		{
			"id":           memID + "_3",
			"doc_id":       memID + "_3",
			"message_id":   int64(3),
			"memory_id":    memID,
			"message_type": "raw",
			"status":       1,
			"valid_at":     "2026-01-03 00:00:00",
			"content":      "keywordonly specialterm",
			"q_768_vec":    osBasisVector(0.0, 1.0), // cos = 0.0, but matches text "specialterm"
		},
	}
	if _, err := eng.InsertChunks(t.Context(), messages, memIndex, memID, "en"); err != nil {
		t.Fatalf("InsertChunks: %v", err)
	}

	searchMem := func(query string, sim float64) *types.SearchResult {
		t.Helper()
		res, err := eng.Search(t.Context(), &types.SearchRequest{
			IndexNames: []string{memIndex},
			Limit:      10,
			Filter: map[string]interface{}{
				"memory_id": []string{memID},
				"status":    1,
				"must_not":  map[string]interface{}{"exists": "forget_at"},
			},
			OrderBy: (&types.OrderByExpr{}).Desc("valid_at"),
			MatchExprs: []interface{}{
				&types.MatchTextExpr{Fields: []string{"content"}, MatchingText: query, TopN: 100},
				&types.MatchDenseExpr{
					VectorColumnName: "q_768_vec",
					EmbeddingData:    osBasisVector(1.0, 0.0),
					TopN:             10,
					ExtraOptions:     map[string]interface{}{"similarity": sim},
				},
				&types.FusionExpr{Method: "weighted_sum", TopN: 10, FusionParams: map[string]interface{}{"weights": "0.7,0.3"}},
			},
		})
		if err != nil {
			t.Fatalf("Search memory(query=%q, sim=%v): %v", query, sim, err)
		}
		return res
	}

	// Query matches no text; threshold 0.5 keeps only message 1 (cos=1.0) and drops cos=0.0 messages.
	res := searchMem("nonexistentterm", 0.5)
	if len(res.Chunks) != 1 || res.Chunks[0]["id"] != memID+"_1" {
		t.Fatalf("memory hybrid(nonexistentterm, 0.5): got %v, want only %s_1", res.Chunks, memID)
	}

	// Query matches message 3 text; threshold 0.5 keeps both message 3 (text leg) and message 1 (vector leg),
	// while still excluding unrelated message 2.
	res = searchMem("specialterm", 0.5)
	if len(res.Chunks) != 2 {
		t.Fatalf("memory hybrid(specialterm, 0.5): got %d chunks %v, want 2 (id 1 and id 3)", len(res.Chunks), res.Chunks)
	}

	// Threshold 1.0 keeps identical vector (message 1) and excludes non-identical ones when text misses.
	res = searchMem("nonexistentterm", 1.0)
	if len(res.Chunks) != 1 || res.Chunks[0]["id"] != memID+"_1" {
		t.Fatalf("memory hybrid(nonexistentterm, 1.0): got %v, want only %s_1", res.Chunks, memID)
	}
}

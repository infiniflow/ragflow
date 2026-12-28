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
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/engine"
	"ragflow/internal/engine/types"
	"ragflow/internal/entity"
	modelModule "ragflow/internal/entity/models"
	"ragflow/internal/testutil"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func TestSplitRetrievalDocIDsPreservesDatasetProducts(t *testing.T) {
	datasetIDs := []string{"kb-1", "kb-2"}
	for _, tc := range []struct {
		name                string
		requestedIDs        []string
		wantDocumentIDs     []string
		wantProductIDs      []string
		wantNilDocuments    bool
		wantNonNilDocuments bool
	}{
		{
			name:             "empty selection includes products for all selected datasets",
			wantProductIDs:   []string{"kb-1", "kb-2"},
			wantNilDocuments: true,
		},
		{
			name:            "explicit document and product selection",
			requestedIDs:    []string{"doc-1", "kb-1", "doc-2", "kb-1"},
			wantDocumentIDs: []string{"doc-1", "doc-2"},
			wantProductIDs:  []string{"kb-1"},
		},
		{
			name:                "explicit product selection does not select every document",
			requestedIDs:        []string{"kb-1"},
			wantProductIDs:      []string{"kb-1"},
			wantNonNilDocuments: true,
		},
		{
			name:            "unknown IDs remain document candidates",
			requestedIDs:    []string{"unknown"},
			wantDocumentIDs: []string{"unknown"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			documentIDs, productIDs := SplitRetrievalDocIDs(datasetIDs, tc.requestedIDs)
			if !slices.Equal(documentIDs, tc.wantDocumentIDs) {
				t.Fatalf("document IDs = %v, want %v", documentIDs, tc.wantDocumentIDs)
			}
			if tc.wantNilDocuments && documentIDs != nil {
				t.Fatal("document IDs are non-nil, want nil for an unrestricted document selection")
			}
			if tc.wantNonNilDocuments && documentIDs == nil {
				t.Fatal("document IDs = nil, want an explicit empty selection")
			}
			if !slices.Equal(productIDs, tc.wantProductIDs) {
				t.Fatalf("dataset product IDs = %v, want %v", productIDs, tc.wantProductIDs)
			}
		})
	}
}

func TestRetrievalUsesRerankCandidatesCountAsCandidateSet(t *testing.T) {
	newRetrievalTestDB(t, "doc-1")
	for _, tc := range []struct {
		name         string
		page         int
		candidates   int
		wantChunkIDs []string
		wantTotal    int64
		pageSize     int
	}{
		{
			name:         "first page of 64 candidates",
			page:         1,
			pageSize:     10,
			candidates:   64,
			wantChunkIDs: chunkIDs(0, 10),
			wantTotal:    64,
		},
		{
			name:         "sixth page of 64 candidates",
			page:         6,
			pageSize:     10,
			candidates:   64,
			wantChunkIDs: chunkIDs(50, 60),
			wantTotal:    64,
		},
		{
			name:         "seventh page of 70 candidates",
			page:         7,
			pageSize:     10,
			candidates:   70,
			wantChunkIDs: chunkIDs(60, 70),
			wantTotal:    70,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			oldQueryBuilder := globalQueryBuilder
			globalQueryBuilder = NewQueryBuilder()
			defer func() { globalQueryBuilder = oldQueryBuilder }()

			rows := make([]map[string]interface{}, 75)
			for i := range rows {
				rows[i] = map[string]interface{}{
					"id":                  fmt.Sprintf("chunk-%02d", i),
					"doc_id":              "doc-1",
					"content_ltks":        "alpha",
					"content_with_weight": "alpha",
					"_score":              0.9,
				}
			}
			engine := &retrievalCountEngine{rows: rows}
			service := NewRetrievalService(engine, &dao.DocumentDAO{})
			top := 100
			threshold := 0.5
			vectorWeight := 1.0
			aggs := false
			rerankCandidatesCount := tc.candidates

			result, err := service.Retrieval(t.Context(), &RetrievalRequest{
				Question:               "alpha",
				TenantIDs:              []string{"tenant-1"},
				Page:                   tc.page,
				PageSize:               tc.pageSize,
				KNNTopK:                &top,
				SimilarityThreshold:    &threshold,
				VectorSimilarityWeight: &vectorWeight,
				Aggs:                   &aggs,
				Filter:                 map[string]interface{}{"must_not": map[string]interface{}{"exists": "compile_kwd"}},
				RerankCandidatesCount:  &rerankCandidatesCount,
			})
			if err != nil {
				t.Fatalf("Retrieval failed: %v", err)
			}
			var gotChunkIDs []string
			for _, chunk := range result.Chunks {
				id, ok := chunk["chunk_id"].(string)
				if !ok {
					t.Fatalf("chunk without chunk_id: %#v", chunk)
				}
				gotChunkIDs = append(gotChunkIDs, id)
			}
			if !slices.Equal(gotChunkIDs, tc.wantChunkIDs) {
				t.Fatalf("page chunk ids = %v, want %v", gotChunkIDs, tc.wantChunkIDs)
			}
			if result.Total != tc.wantTotal {
				t.Fatalf("total = %d, want %d", result.Total, tc.wantTotal)
			}
			if len(engine.searchLimits) != 1 || engine.searchLimits[0] != rerankCandidatesCount {
				t.Fatalf("search limits = %v, want [%d]", engine.searchLimits, rerankCandidatesCount)
			}
			for _, filters := range engine.searchFilters {
				mustNot, ok := filters["must_not"].(map[string]interface{})
				if !ok || mustNot["exists"] != "compile_kwd" {
					t.Fatalf("must_not filter = %#v", filters["must_not"])
				}
			}
			if engine.highlightCalls != 0 {
				t.Fatalf("GetHighlight calls = %d with highlighting disabled, want 0", engine.highlightCalls)
			}
		})
	}
}

// chunkIDs returns the sequential chunk identifiers prepared by the pagination
// tests for the half-open range [from, to).
func chunkIDs(from, to int) []string {
	ids := make([]string, 0, to-from)
	for i := from; i < to; i++ {
		ids = append(ids, fmt.Sprintf("chunk-%02d", i))
	}
	return ids
}

func TestRetrievalDebugThresholdAndPagination(t *testing.T) {
	newRetrievalTestDB(t, "doc-1")
	oldQueryBuilder := globalQueryBuilder
	globalQueryBuilder = NewQueryBuilder()
	defer func() { globalQueryBuilder = oldQueryBuilder }()

	eng := &retrievalCountEngine{rows: []map[string]interface{}{
		{"id": "deleted", "doc_id": "missing", "_score": 0.4},
		{"id": "low", "doc_id": "doc-1", "_score": 0.1},
		{"id": "boundary", "doc_id": "doc-1", "_score": 0.5},
		{"id": "high", "doc_id": "doc-1", "_score": 0.9},
		{"id": "near", "doc_id": "doc-1", "_score": 0.3},
	}}
	svc := NewRetrievalService(eng, &dao.DocumentDAO{})
	threshold, weight := 0.5, 1.0
	req := RetrievalRequest{
		Question: "alpha", TenantIDs: []string{"tenant-1"}, Page: 2, PageSize: 1,
		SimilarityThreshold: &threshold, VectorSimilarityWeight: &weight,
	}
	plain, err := svc.Retrieval(t.Context(), &req)
	if err != nil {
		t.Fatal(err)
	}
	req.Debug = true
	got, err := svc.Retrieval(t.Context(), &req)
	if err != nil {
		t.Fatal(err)
	}
	debug := got.Debug
	if debug == nil || debug.Funnel.Candidates != 4 || debug.Funnel.AfterThreshold != 2 || debug.Funnel.Returned != 1 ||
		debug.DroppedTotal != 2 || debug.SimilarityThreshold != threshold || debug.VectorSimilarityWeight != weight {
		t.Fatalf("unexpected diagnostics %+v", debug)
	}
	if len(debug.Dropped) != 2 || debug.Dropped[1].ChunkID != "low" || debug.Dropped[0] != (DroppedChunk{
		ChunkID: "near", Similarity: 0.3, TermSimilarity: 0, VectorSimilarity: 0.3, Reason: "below_similarity_threshold",
	}) {
		t.Fatalf("unexpected drops %+v", debug.Dropped)
	}
	got.Debug = nil
	if !reflect.DeepEqual(got, plain) || got.Total != 2 || len(got.Chunks) != 1 || got.Chunks[0]["chunk_id"] != "boundary" {
		t.Fatalf("retrieval changed with debug enabled: got %+v, original %+v", got, plain)
	}

	weight = 0
	termOnly, err := svc.Retrieval(t.Context(), &req)
	if err != nil {
		t.Fatal(err)
	}
	if d := termOnly.Debug; d.SimilarityThreshold != 0 || d.DroppedTotal != 0 || d.Funnel.AfterThreshold != 4 {
		t.Fatalf("term-only diagnostics %+v", d)
	}
}

type openGaussDebugEngine struct{ retrievalCountEngine }

func (*openGaussDebugEngine) GetType() string { return string(engine.EngineOpenGauss) }

func TestRetrievalDebugDatasetIdentity(t *testing.T) {
	newRetrievalTestDB(t, "doc-1", "doc-2")
	oldQueryBuilder := globalQueryBuilder
	globalQueryBuilder = NewQueryBuilder()
	defer func() { globalQueryBuilder = oldQueryBuilder }()

	eng := &openGaussDebugEngine{retrievalCountEngine{rows: []map[string]any{
		{"id": "same", "doc_id": "doc-1", "kb_id": "a", "content_ltks": "unrelated"},
		{"id": "same", "doc_id": "doc-2", "kb_id": "b", "content_ltks": "unrelated"},
	}}}
	got, err := NewRetrievalService(eng, &dao.DocumentDAO{}).Retrieval(t.Context(), &RetrievalRequest{
		Question: "alpha", TenantIDs: []string{"tenant-1"}, KbIDs: []string{"a", "b"}, Debug: true,
		SimilarityThreshold: new(0.9), VectorSimilarityWeight: new(1.0),
	})
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(got.Debug.Dropped)
	if err != nil {
		t.Fatal(err)
	}
	var dropped []map[string]any
	if err := json.Unmarshal(data, &dropped); err != nil {
		t.Fatal(err)
	}
	if len(dropped) != 2 || dropped[0]["chunk_id"] != "same" || dropped[1]["chunk_id"] != "same" ||
		dropped[0]["dataset_id"] != "a" || dropped[1]["dataset_id"] != "b" {
		t.Fatalf("ambiguous drops: %s", data)
	}
}

func TestRetrievalDebugAllDropped(t *testing.T) {
	newRetrievalTestDB(t, "doc-1")
	oldQueryBuilder := globalQueryBuilder
	globalQueryBuilder = NewQueryBuilder()
	defer func() { globalQueryBuilder = oldQueryBuilder }()

	eng := &retrievalCountEngine{}
	for i := range 25 {
		eng.rows = append(eng.rows, map[string]interface{}{
			"id": fmt.Sprintf("chunk-%d", i), "doc_id": "doc-1", "_score": float64(i) / 100,
		})
	}
	// An exact text match must not boost a rejected hit into the top 20.
	eng.rows[0]["content_with_weight"] = "alpha"
	threshold, weight := 0.5, 1.0
	svc := NewRetrievalService(eng, &dao.DocumentDAO{})
	req := RetrievalRequest{
		Question: "alpha", EvidenceQuery: "alpha", TenantIDs: []string{"tenant-1"},
		SimilarityThreshold: &threshold, VectorSimilarityWeight: &weight,
	}
	plain, err := svc.Retrieval(t.Context(), &req)
	if err != nil {
		t.Fatal(err)
	}
	req.Debug = true
	got, err := svc.Retrieval(t.Context(), &req)
	if err != nil {
		t.Fatal(err)
	}
	if len(plain.Chunks) != 0 || len(got.Chunks) != 0 || plain.Total != 0 || got.Total != 0 {
		t.Fatal("evidence ranking bypassed the raw threshold")
	}
	d := got.Debug
	if d == nil || d.Funnel.Candidates != 25 || d.Funnel.AfterThreshold != 0 || d.Funnel.Returned != 0 ||
		d.DroppedTotal != 25 || len(d.Dropped) != 20 || d.Dropped[0].ChunkID != "chunk-24" || d.Dropped[19].ChunkID != "chunk-5" {
		t.Fatalf("expected the top 20 of 25 drops, got %+v", d)
	}
}

func TestRetrievalDebugRerankScope(t *testing.T) {
	newRetrievalTestDB(t, "doc-1", "doc-2")
	oldQueryBuilder := globalQueryBuilder
	globalQueryBuilder = NewQueryBuilder()
	defer func() { globalQueryBuilder = oldQueryBuilder }()

	eng := &retrievalCountEngine{rows: []map[string]any{
		{"id": "low", "doc_id": "doc-1", "content_ltks": "alpha"},
		{"id": "high", "doc_id": "doc-2", "content_ltks": "beta"},
	}}
	driver := &scoringDriver{results: []modelModule.RerankResult{
		{Index: 0, RelevanceScore: 2},
		{Index: 1, RelevanceScore: 10},
	}}
	svc := NewRetrievalService(eng, &dao.DocumentDAO{})
	req := RetrievalRequest{
		Question: "alpha", TenantIDs: []string{"tenant-1"},
		SimilarityThreshold: new(0.5), VectorSimilarityWeight: new(1.0),
		RerankModel: modelModule.NewRerankModel(driver, nil, nil, 0),
	}
	plain, err := svc.Retrieval(t.Context(), &req)
	if err != nil {
		t.Fatal(err)
	}
	req.Debug = true
	req.DebugSourceDocIDs = map[string]bool{"doc-1": true, "doc-2": true}
	full, err := svc.Retrieval(t.Context(), &req)
	if err != nil {
		t.Fatal(err)
	}
	if full.Debug == nil || len(full.Debug.Dropped) != 1 || full.Debug.Dropped[0].ChunkID != "low" || full.Debug.Dropped[0].VectorSimilarity != 0 {
		t.Fatalf("expected the normalized low score in full-scope diagnostics, got %+v", full.Debug)
	}
	delete(req.DebugSourceDocIDs, "doc-2")
	mixed, err := svc.Retrieval(t.Context(), &req)
	if err != nil {
		t.Fatal(err)
	}
	if mixed.Debug != nil {
		t.Fatalf("unexpected diagnostics for a mixed-scope rerank batch: %+v", mixed.Debug)
	}
	if !reflect.DeepEqual(mixed, plain) || mixed.Total != 1 || len(mixed.Chunks) != 1 || mixed.Chunks[0]["chunk_id"] != "high" {
		t.Fatalf("diagnostic scope changed the result page: %+v", mixed)
	}
}

func TestRetrievalDebugReturnedUsesDocumentScope(t *testing.T) {
	req := &RetrievalRequest{DebugSourceDocIDs: map[string]bool{"selected": true}}
	chunks := []map[string]interface{}{
		{"doc_id": "selected", "kb_id": "kb"},
		{"doc_id": "other", "kb_id": "kb"},
		{"doc_id": "kb", "kb_id": "kb", "compile_kwd": "graph", "source_doc_ids": []string{"selected"}},
	}
	diagnostics := NewRetrievalDebug(0.5, 1)
	diagnostics.SetReturned(req, chunks)
	if diagnostics.Funnel.Returned != 2 {
		t.Fatalf("returned = %d; want 2", diagnostics.Funnel.Returned)
	}
	diagnostics.SetReturned(req, chunks[:1])
	if diagnostics.Funnel.Returned != 1 {
		t.Fatalf("returned = %d; want 1", diagnostics.Funnel.Returned)
	}
}

func TestRetrievalKeepsDebugForEmptyImageResults(t *testing.T) {
	newRetrievalTestDB(t, "doc-1")
	oldQueryBuilder := globalQueryBuilder
	globalQueryBuilder = NewQueryBuilder()
	defer func() { globalQueryBuilder = oldQueryBuilder }()

	eng := &retrievalCountEngine{rows: []map[string]interface{}{
		{"id": "orphan", "doc_id": "doc-1", "kb_id": "kb-1", "_score": 0.9,
			"extra": map[string]any{"source_image_id": "image-1"}},
	}}
	threshold, weight := 0.5, 1.0
	svc := NewRetrievalService(eng, &dao.DocumentDAO{})
	for _, debug := range []bool{false, true} {
		req := RetrievalRequest{
			Question: "alpha", TenantIDs: []string{"tenant-1"}, Debug: debug,
			SimilarityThreshold: &threshold, VectorSimilarityWeight: &weight,
		}
		got, err := svc.Retrieval(t.Context(), &req)
		if err != nil {
			t.Fatal(err)
		}
		if got.Total != 0 || len(got.Chunks) != 0 || len(got.DocAggs) != 0 {
			t.Fatal("expected empty retrieval")
		}
		if debug {
			if !reflect.DeepEqual(got.Debug, NewRetrievalDebug(threshold, weight)) {
				t.Fatalf("missing or nonempty diagnostics: %+v", got.Debug)
			}
		} else if got.Debug != nil {
			t.Fatal("diagnostics should remain opt-in")
		}
	}
}

func TestRetrievalRejectsPageBeyondCandidateWindow(t *testing.T) {
	oldQueryBuilder := globalQueryBuilder
	globalQueryBuilder = NewQueryBuilder()
	defer func() { globalQueryBuilder = oldQueryBuilder }()

	rows := make([]map[string]interface{}, 75)
	for i := range rows {
		rows[i] = map[string]interface{}{
			"id":                  fmt.Sprintf("chunk-%02d", i),
			"content_ltks":        "alpha",
			"content_with_weight": "alpha",
			"_score":              0.9,
		}
	}
	engine := &retrievalCountEngine{rows: rows}
	service := NewRetrievalService(engine, &dao.DocumentDAO{})
	top := 100
	threshold := 0.5
	vectorWeight := 1.0
	aggs := false
	rerankCandidatesCount := 64

	result, err := service.Retrieval(t.Context(), &RetrievalRequest{
		Question:               "alpha",
		TenantIDs:              []string{"tenant-1"},
		Page:                   8,
		PageSize:               10,
		KNNTopK:                &top,
		SimilarityThreshold:    &threshold,
		VectorSimilarityWeight: &vectorWeight,
		Aggs:                   &aggs,
		RerankCandidatesCount:  &rerankCandidatesCount,
	})
	if err == nil {
		t.Fatalf("Retrieval succeeded with page beyond the candidate window: %#v", result)
	}
	if result != nil {
		t.Fatalf("result = %#v, want nil on rejection", result)
	}
	if !strings.Contains(err.Error(), "rerank_candidates_count") || !strings.Contains(err.Error(), "page") {
		t.Fatalf("error = %q, want candidate-window rejection mentioning rerank_candidates_count and page", err)
	}
	if len(engine.searchLimits) != 0 {
		t.Fatalf("engine Search calls = %v, want none before candidate-window validation", engine.searchLimits)
	}
}

func TestRetrievalRejectsWindowsAboveTheCapBeforeSearch(t *testing.T) {
	oldQueryBuilder := globalQueryBuilder
	globalQueryBuilder = NewQueryBuilder()
	defer func() { globalQueryBuilder = oldQueryBuilder }()

	cases := []struct {
		name             string
		candidates       *int
		knnTopK          *int
		knnNumCandidates *int
		wantParam        string
		wantBound        int
	}{
		{
			name:       "rerank candidates above the cap",
			candidates: new(maxRerankCandidates + 1),
			wantParam:  "rerank_candidates_count",
			wantBound:  maxRerankCandidates,
		},
		{
			name:      "knn top k above the cap",
			knnTopK:   new(maxKNNTopK + 1),
			wantParam: "knn_top_k",
			wantBound: maxKNNTopK,
		},
		{
			name:             "knn num candidates above the cap",
			knnNumCandidates: new(maxKNNNumCandidates + 1),
			wantParam:        "knn_num_candidates",
			wantBound:        maxKNNNumCandidates,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			engine := &retrievalCountEngine{rows: []map[string]interface{}{
				{"id": "chunk-1", "content_ltks": "alpha", "content_with_weight": "alpha", "_score": 0.9},
			}}
			service := NewRetrievalService(engine, &dao.DocumentDAO{})
			top := 10
			if tc.knnTopK != nil {
				top = *tc.knnTopK
			}
			threshold := 0.0
			vectorWeight := 1.0
			aggs := false

			result, err := service.Retrieval(t.Context(), &RetrievalRequest{
				Question:               "alpha",
				TenantIDs:              []string{"tenant-1"},
				Page:                   1,
				PageSize:               1,
				RerankCandidatesCount:  tc.candidates,
				KNNTopK:                &top,
				KNNNumCandidates:       tc.knnNumCandidates,
				SimilarityThreshold:    &threshold,
				VectorSimilarityWeight: &vectorWeight,
				Aggs:                   &aggs,
			})
			if err == nil {
				t.Fatalf("Retrieval accepted an oversized window: %#v", result)
			}
			if result != nil {
				t.Fatalf("result = %#v, want nil on rejection", result)
			}
			if !strings.Contains(err.Error(), tc.wantParam) || !strings.Contains(err.Error(), fmt.Sprintf("%d", tc.wantBound)) {
				t.Fatalf("error = %q, want parameter %q capped at %d", err, tc.wantParam, tc.wantBound)
			}
			if len(engine.searchLimits) != 0 {
				t.Fatalf("engine Search calls = %v, want none before window validation", engine.searchLimits)
			}
		})
	}
}

func TestRetrievalAcceptsWindowsAtTheCap(t *testing.T) {
	oldQueryBuilder := globalQueryBuilder
	globalQueryBuilder = NewQueryBuilder()
	defer func() { globalQueryBuilder = oldQueryBuilder }()

	engine := &retrievalCountEngine{rows: []map[string]interface{}{
		{"id": "chunk-1", "content_ltks": "alpha", "content_with_weight": "alpha", "_score": 0.9},
	}}
	service := NewRetrievalService(engine, &dao.DocumentDAO{})
	candidates := maxRerankCandidates
	top := maxKNNTopK
	numCandidates := maxKNNNumCandidates
	threshold := 0.0
	vectorWeight := 1.0
	aggs := false

	result, err := service.Retrieval(t.Context(), &RetrievalRequest{
		Question:               "alpha",
		TenantIDs:              []string{"tenant-1"},
		Page:                   1,
		PageSize:               1,
		RerankCandidatesCount:  &candidates,
		KNNTopK:                &top,
		KNNNumCandidates:       &numCandidates,
		SimilarityThreshold:    &threshold,
		VectorSimilarityWeight: &vectorWeight,
		Aggs:                   &aggs,
	})
	if err != nil {
		t.Fatalf("Retrieval rejected windows at the cap: %v", err)
	}
	if result == nil {
		t.Fatal("result = nil, want a retrieval result")
	}
	if !slices.Equal(engine.searchLimits, []int{maxRerankCandidates}) {
		t.Fatalf("search limits = %v, want [%d]", engine.searchLimits, maxRerankCandidates)
	}
}

func TestRetrievalWindowCapPrecedesRerankPaginationGuard(t *testing.T) {
	service := NewRetrievalService(nil, &dao.DocumentDAO{})
	candidates := maxRerankCandidates + 1
	top := 10
	threshold := 0.0
	vectorWeight := 1.0

	_, err := service.Retrieval(t.Context(), &RetrievalRequest{
		Question:               "alpha",
		TenantIDs:              []string{"tenant-1"},
		Page:                   2,
		PageSize:               10,
		RerankCandidatesCount:  &candidates,
		RerankModel:            &modelModule.RerankModel{},
		KNNTopK:                &top,
		SimilarityThreshold:    &threshold,
		VectorSimilarityWeight: &vectorWeight,
	})
	if err == nil || !strings.Contains(err.Error(), "rerank_candidates_count") || !strings.Contains(err.Error(), "must not exceed") {
		t.Fatalf("error = %v, want the window cap to reject before the pagination guard", err)
	}
}

func TestRetrievalRejectsPaginationWithRerankModelBeforeSearch(t *testing.T) {
	oldQueryBuilder := globalQueryBuilder
	globalQueryBuilder = NewQueryBuilder()
	defer func() { globalQueryBuilder = oldQueryBuilder }()

	rows := make([]map[string]interface{}, 75)
	for i := range rows {
		rows[i] = map[string]interface{}{
			"id":                  fmt.Sprintf("chunk-%02d", i),
			"content_ltks":        "alpha",
			"content_with_weight": "alpha",
			"_score":              0.9,
		}
	}
	engine := &retrievalCountEngine{rows: rows}
	service := NewRetrievalService(engine, &dao.DocumentDAO{})
	top := 100
	threshold := 0.5
	vectorWeight := 1.0
	aggs := false
	rerankCandidatesCount := 64

	result, err := service.Retrieval(t.Context(), &RetrievalRequest{
		Question:               "alpha",
		TenantIDs:              []string{"tenant-1"},
		Page:                   2,
		PageSize:               10,
		KNNTopK:                &top,
		SimilarityThreshold:    &threshold,
		VectorSimilarityWeight: &vectorWeight,
		Aggs:                   &aggs,
		RerankCandidatesCount:  &rerankCandidatesCount,
		RerankModel:            &modelModule.RerankModel{},
	})
	if err == nil {
		t.Fatalf("Retrieval succeeded with pagination and a rerank model: %#v", result)
	}
	if result != nil {
		t.Fatalf("result = %#v, want nil on rejection", result)
	}
	if !strings.Contains(strings.ToLower(err.Error()), "pagination") || !strings.Contains(err.Error(), "rerank_mdl") {
		t.Fatalf("error = %q, want reranker pagination rejection mentioning pagination and rerank_mdl", err)
	}
	if len(engine.searchLimits) != 0 {
		t.Fatalf("engine Search calls = %v, want none before reranker pagination validation", engine.searchLimits)
	}
}

func TestRetrievalRejectsPaginationWithRerankModel(t *testing.T) {
	service := NewRetrievalService(nil, &dao.DocumentDAO{})
	top := 10
	threshold := 0.5
	vectorWeight := 0.3

	_, err := service.Retrieval(t.Context(), &RetrievalRequest{
		Question:               "alpha",
		TenantIDs:              []string{"tenant-1"},
		Page:                   2,
		PageSize:               10,
		RerankModel:            modelModule.NewRerankModel(&captureDriver{}, nil, nil, 0),
		KNNTopK:                &top,
		SimilarityThreshold:    &threshold,
		VectorSimilarityWeight: &vectorWeight,
	})
	if err == nil || !strings.Contains(err.Error(), "Pagination is not supported") {
		t.Fatalf("error = %v, want pagination rejection when a rerank model is set", err)
	}
}

func TestRetrievalRerankCandidatesGuardPrecedesPaginationGuard(t *testing.T) {
	service := NewRetrievalService(nil, &dao.DocumentDAO{})
	top := 10
	threshold := 0.5
	vectorWeight := 0.3

	_, err := service.Retrieval(t.Context(), &RetrievalRequest{
		Question:               "alpha",
		TenantIDs:              []string{"tenant-1"},
		Page:                   8,
		PageSize:               10,
		RerankModel:            modelModule.NewRerankModel(&captureDriver{}, nil, nil, 0),
		KNNTopK:                &top,
		SimilarityThreshold:    &threshold,
		VectorSimilarityWeight: &vectorWeight,
	})
	if err == nil || !strings.Contains(err.Error(), "rerank_candidates_count") {
		t.Fatalf("error = %v, want the candidates-window guard to reject before the pagination guard", err)
	}
}

func TestRetrievalFirstPageWithRerankModelCallsReranker(t *testing.T) {
	newRetrievalTestDB(t, "doc-1")
	oldQueryBuilder := globalQueryBuilder
	globalQueryBuilder = NewQueryBuilder()
	defer func() { globalQueryBuilder = oldQueryBuilder }()

	driver := &captureDriver{}
	docEngine := &retrievalCountEngine{rows: []map[string]interface{}{
		{"id": "chunk-1", "doc_id": "doc-1", "content_ltks": "alpha", "content_with_weight": "alpha", "_score": 0.9},
	}}
	service := NewRetrievalService(docEngine, &dao.DocumentDAO{})
	top := 10
	threshold := 0.0
	vectorWeight := 0.3
	aggs := false

	_, err := service.Retrieval(t.Context(), &RetrievalRequest{
		Question:               "alpha",
		TenantIDs:              []string{"tenant-1"},
		Page:                   1,
		PageSize:               1,
		RerankModel:            modelModule.NewRerankModel(driver, nil, nil, 0),
		KNNTopK:                &top,
		SimilarityThreshold:    &threshold,
		VectorSimilarityWeight: &vectorWeight,
		Aggs:                   &aggs,
	})
	if err != nil {
		t.Fatalf("Retrieval failed on page 1 with a rerank model: %v", err)
	}
	if len(driver.documents) != 1 {
		t.Fatalf("reranker received %d documents, want 1", len(driver.documents))
	}
}

// TestRetrievalPreservesCompilationKindWhenPresent verifies that compile_kwd and source_doc_ids are preserved in compiled chunks.
func TestRetrievalPreservesCompilationKindWhenPresent(t *testing.T) {
	newRetrievalTestDB(t, "doc-1")
	oldQueryBuilder := globalQueryBuilder
	globalQueryBuilder = NewQueryBuilder()
	defer func() { globalQueryBuilder = oldQueryBuilder }()

	docEngine := &retrievalCountEngine{rows: []map[string]interface{}{
		{"id": "compiled", "doc_id": "doc-1", "content_ltks": "alpha", "content_with_weight": "alpha", "compile_kwd": "page_index", "source_doc_ids": []string{"doc-1", "doc-2"}, "_score": 0.9},
		{"id": "ordinary", "doc_id": "doc-1", "content_ltks": "alpha", "content_with_weight": "alpha", "_score": 0.8},
	}}
	service := NewRetrievalService(docEngine, &dao.DocumentDAO{})
	threshold := 0.0
	vectorWeight := 1.0
	aggs := false
	result, err := service.Retrieval(t.Context(), &RetrievalRequest{
		Question:               "alpha",
		TenantIDs:              []string{"tenant-1"},
		Page:                   1,
		PageSize:               2,
		SimilarityThreshold:    &threshold,
		VectorSimilarityWeight: &vectorWeight,
		Aggs:                   &aggs,
	})
	if err != nil {
		t.Fatalf("Retrieval failed: %v", err)
	}
	for _, fields := range docEngine.selectedFields {
		if !slices.Contains(fields, "compile_kwd") {
			t.Fatalf("search fields = %v, want compile_kwd", fields)
		}
		if !slices.Contains(fields, "source_doc_ids") {
			t.Fatalf("search fields = %v, want source_doc_ids", fields)
		}
	}
	if len(result.Chunks) != 2 {
		t.Fatalf("chunks = %#v, want compiled and ordinary chunks", result.Chunks)
	}
	if got := result.Chunks[0]["compile_kwd"]; got != "page_index" {
		t.Fatalf("compiled chunk compile_kwd = %v, want page_index", got)
	}
	if got, ok := result.Chunks[0]["source_doc_ids"].([]string); !ok || !reflect.DeepEqual(got, []string{"doc-1", "doc-2"}) {
		t.Fatalf("compiled chunk source_doc_ids = %v, want [doc-1 doc-2]", result.Chunks[0]["source_doc_ids"])
	}
	if _, ok := result.Chunks[1]["compile_kwd"]; ok {
		t.Fatalf("ordinary chunk unexpectedly has compile_kwd: %#v", result.Chunks[1])
	}
	if _, ok := result.Chunks[1]["source_doc_ids"]; ok {
		t.Fatalf("ordinary chunk unexpectedly has source_doc_ids: %#v", result.Chunks[1])
	}
}

// TestRetrievalPreservesSourceDocIDsShapes tests that source_doc_ids is correctly normalized across different raw input shapes.
func TestRetrievalPreservesSourceDocIDsShapes(t *testing.T) {
	newRetrievalTestDB(t, "doc-1")
	oldQueryBuilder := globalQueryBuilder
	globalQueryBuilder = NewQueryBuilder()
	defer func() { globalQueryBuilder = oldQueryBuilder }()

	shapes := []struct {
		name string
		raw  interface{}
		want []string
	}{
		{name: "string slice", raw: []string{"doc-1", "doc-2"}, want: []string{"doc-1", "doc-2"}},
		{name: "any slice", raw: []interface{}{"doc-1", "doc-2"}, want: []string{"doc-1", "doc-2"}},
		{name: "csv string", raw: "doc-1, doc-2", want: []string{"doc-1", "doc-2"}},
		{name: "json array string", raw: `["doc-1", "doc-2"]`, want: []string{"doc-1", "doc-2"}},
		{name: "single string", raw: "doc-1", want: []string{"doc-1"}},
	}

	for _, tt := range shapes {
		t.Run(tt.name, func(t *testing.T) {
			docEngine := &retrievalCountEngine{rows: []map[string]interface{}{
				{"id": "compiled", "doc_id": "doc-1", "content_ltks": "alpha", "content_with_weight": "alpha", "compile_kwd": "page_index", "source_doc_ids": tt.raw, "_score": 0.9},
			}}
			service := NewRetrievalService(docEngine, &dao.DocumentDAO{})
			threshold := 0.0
			vectorWeight := 1.0
			aggs := false
			result, err := service.Retrieval(t.Context(), &RetrievalRequest{
				Question:               "alpha",
				TenantIDs:              []string{"tenant-1"},
				Page:                   1,
				PageSize:               1,
				SimilarityThreshold:    &threshold,
				VectorSimilarityWeight: &vectorWeight,
				Aggs:                   &aggs,
			})
			if err != nil {
				t.Fatalf("Retrieval failed: %v", err)
			}
			if len(result.Chunks) != 1 {
				t.Fatalf("chunks count = %d, want 1", len(result.Chunks))
			}
			got, ok := result.Chunks[0]["source_doc_ids"].([]string)
			if !ok {
				t.Fatalf("source_doc_ids type = %T, want []string", result.Chunks[0]["source_doc_ids"])
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("source_doc_ids = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestRetrievalReturnsProjectedAssertionColumns pins the pass-through the ABox
// digest depends on: the row view mirrors the Python response shape, so columns a
// caller explicitly projected have to survive it. The L1 retrieval projects
// type_kwd/name_kwd/prop_kwd/attr/source_chunk_ids and reads them back to build
// the digest; dropping them here emptied every assertion and every citation count.
func TestRetrievalReturnsProjectedAssertionColumns(t *testing.T) {
	newRetrievalTestDB(t, "doc-1")
	oldQueryBuilder := globalQueryBuilder
	globalQueryBuilder = NewQueryBuilder()
	defer func() { globalQueryBuilder = oldQueryBuilder }()

	docEngine := &retrievalCountEngine{rows: []map[string]interface{}{
		{
			"id": "assertion", "doc_id": "doc-1", "content_ltks": "alpha", "content_with_weight": "alpha", "_score": 0.9,
			"type_kwd": "entity", "name_kwd": "virginia woolf", "entity_type_kwd": "person",
			"attr":               map[string]interface{}{"occupation": "writer"},
			"source_chunk_ids":   []string{"chunk-1"},
			"unprojected_column": "not requested, so not returned",
		},
	}}
	service := NewRetrievalService(docEngine, &dao.DocumentDAO{})
	threshold := 0.0
	vectorWeight := 1.0
	aggs := false
	result, err := service.Retrieval(t.Context(), &RetrievalRequest{
		Question:               "alpha",
		TenantIDs:              []string{"tenant-1"},
		Page:                   1,
		PageSize:               1,
		SimilarityThreshold:    &threshold,
		VectorSimilarityWeight: &vectorWeight,
		Aggs:                   &aggs,
		SelectFields: []string{
			"content_ltks", "content_with_weight", "type_kwd", "name_kwd",
			"entity_type_kwd", "attr", "source_chunk_ids",
		},
	})
	if err != nil {
		t.Fatalf("Retrieval failed: %v", err)
	}
	if len(result.Chunks) != 1 {
		t.Fatalf("chunks = %#v, want the assertion row", result.Chunks)
	}
	chunk := result.Chunks[0]
	if got := chunk["type_kwd"]; got != "entity" {
		t.Fatalf("type_kwd = %#v, want entity", got)
	}
	if got := chunk["name_kwd"]; got != "virginia woolf" {
		t.Fatalf("name_kwd = %#v, want virginia woolf", got)
	}
	if got := chunk["entity_type_kwd"]; got != "person" {
		t.Fatalf("entity_type_kwd = %#v, want person", got)
	}
	if got, want := fmt.Sprintf("%v", chunk["attr"]), "map[occupation:writer]"; got != want {
		t.Fatalf("attr = %s, want %s", got, want)
	}
	if got, want := fmt.Sprintf("%v", chunk["source_chunk_ids"]), "[chunk-1]"; got != want {
		t.Fatalf("source_chunk_ids = %s, want %s", got, want)
	}
	if _, ok := chunk["unprojected_column"]; ok {
		t.Fatalf("column the caller did not project leaked into the result: %#v", chunk)
	}
}

// TestRetrievalProjectsRankFeatureFields pins the source projection. The
// reranker reads pagerank_fea and tag_feas off Field, and Field is the engine's
// projection of exactly SelectFields, so both must be requested.
func TestRetrievalProjectsRankFeatureFields(t *testing.T) {
	newRetrievalTestDB(t, "doc-1")
	oldQueryBuilder := globalQueryBuilder
	globalQueryBuilder = NewQueryBuilder()
	defer func() { globalQueryBuilder = oldQueryBuilder }()

	docEngine := &retrievalCountEngine{rows: []map[string]interface{}{
		{"id": "chunk-1", "doc_id": "doc-1", "content_ltks": "alpha", "content_with_weight": "alpha", "_score": 0.9},
	}}
	service := NewRetrievalService(docEngine, &dao.DocumentDAO{})
	threshold := 0.0
	vectorWeight := 1.0
	aggs := false
	if _, err := service.Retrieval(t.Context(), &RetrievalRequest{
		Question:               "alpha",
		TenantIDs:              []string{"tenant-1"},
		Page:                   1,
		PageSize:               1,
		SimilarityThreshold:    &threshold,
		VectorSimilarityWeight: &vectorWeight,
		Aggs:                   &aggs,
	}); err != nil {
		t.Fatalf("Retrieval failed: %v", err)
	}
	if len(docEngine.selectedFields) == 0 {
		t.Fatal("no search was issued")
	}
	for _, fields := range docEngine.selectedFields {
		if !slices.Contains(fields, common.PAGERANK_FLD) || !slices.Contains(fields, common.TAG_FLD) {
			t.Fatalf("search fields = %v, want %s and %s", fields, common.PAGERANK_FLD, common.TAG_FLD)
		}
	}
}

// TestRetrievalProjectsQuestionTokenFields pins the same projection contract for
// the generated-question fields. The reranker folds question_tks into its term
// input with a ×6 weight and the dataset search API reports question_kwd as
// "questions", but both are read off Field — the engine's projection of exactly
// SelectFields — so omitting them scores those tokens as absent.
func TestRetrievalProjectsQuestionTokenFields(t *testing.T) {
	newRetrievalTestDB(t, "doc-1")
	oldQueryBuilder := globalQueryBuilder
	globalQueryBuilder = NewQueryBuilder()
	defer func() { globalQueryBuilder = oldQueryBuilder }()

	docEngine := &retrievalCountEngine{rows: []map[string]interface{}{
		{"id": "chunk-1", "doc_id": "doc-1", "content_ltks": "alpha", "content_with_weight": "alpha", "question_tks": "beta", "_score": 0.9},
	}}
	service := NewRetrievalService(docEngine, &dao.DocumentDAO{})
	threshold := 0.0
	vectorWeight := 1.0
	aggs := false
	if _, err := service.Retrieval(t.Context(), &RetrievalRequest{
		Question:               "alpha",
		TenantIDs:              []string{"tenant-1"},
		Page:                   1,
		PageSize:               1,
		SimilarityThreshold:    &threshold,
		VectorSimilarityWeight: &vectorWeight,
		Aggs:                   &aggs,
	}); err != nil {
		t.Fatalf("Retrieval failed: %v", err)
	}
	if len(docEngine.selectedFields) == 0 {
		t.Fatal("no search was issued")
	}
	for _, fields := range docEngine.selectedFields {
		if !slices.Contains(fields, "question_tks") || !slices.Contains(fields, "question_kwd") {
			t.Fatalf("search fields = %v, want question_tks and question_kwd", fields)
		}
	}
}

// TestRetrievalPagerankBoostsRanking drives the whole path: identical chunks,
// only pagerank_fea differs, so the boosted chunk must win and its similarity
// must carry the pagerank on top of the hybrid score.
func TestRetrievalPagerankBoostsRanking(t *testing.T) {
	newRetrievalTestDB(t, "doc-1")
	oldQueryBuilder := globalQueryBuilder
	globalQueryBuilder = NewQueryBuilder()
	defer func() { globalQueryBuilder = oldQueryBuilder }()

	docEngine := &retrievalCountEngine{rows: []map[string]interface{}{
		{"id": "plain", "doc_id": "doc-1", "content_ltks": "alpha", "content_with_weight": "alpha", "_score": 0.5},
		{"id": "boosted", "doc_id": "doc-1", "content_ltks": "alpha", "content_with_weight": "alpha", "_score": 0.5, common.PAGERANK_FLD: float64(4)},
	}}
	service := NewRetrievalService(docEngine, &dao.DocumentDAO{})
	threshold := 0.0
	vectorWeight := 1.0
	aggs := false
	result, err := service.Retrieval(t.Context(), &RetrievalRequest{
		Question:               "alpha",
		TenantIDs:              []string{"tenant-1"},
		Page:                   1,
		PageSize:               2,
		SimilarityThreshold:    &threshold,
		VectorSimilarityWeight: &vectorWeight,
		Aggs:                   &aggs,
	})
	if err != nil {
		t.Fatalf("Retrieval failed: %v", err)
	}
	if len(result.Chunks) != 2 {
		t.Fatalf("chunks = %d, want 2", len(result.Chunks))
	}
	if got := result.Chunks[0]["chunk_id"]; got != "boosted" {
		t.Fatalf("first chunk = %v, want boosted (pagerank must outrank the tie)", got)
	}
	boosted, _ := result.Chunks[0]["similarity"].(float64)
	plain, _ := result.Chunks[1]["similarity"].(float64)
	if boosted-plain < 4-1e-9 {
		t.Fatalf("similarity delta = %v, want the 4-point pagerank boost", boosted-plain)
	}
}

// TestRetrievalVectorOnlyKeepsPagerank covers the dense-only path: the engine
// issues no scored bool query there, so the engine can never apply its
// rank_feature clause and the similarity must pick pagerank up locally.
// vector_similarity keeps the engine's raw kNN score (asserted below).
func TestRetrievalVectorOnlyKeepsPagerank(t *testing.T) {
	newRetrievalTestDB(t, "doc-1")
	oldQueryBuilder := globalQueryBuilder
	globalQueryBuilder = NewQueryBuilder()
	defer func() { globalQueryBuilder = oldQueryBuilder }()

	docEngine := &retrievalCountEngine{rows: []map[string]interface{}{
		{"id": "chunk-1", "doc_id": "doc-1", "content_ltks": "alpha", "content_with_weight": "alpha", "_score": 0.5, common.PAGERANK_FLD: float64(3)},
	}}
	service := NewRetrievalService(docEngine, &dao.DocumentDAO{})
	threshold := 0.0
	vectorWeight := 1.0
	aggs := false
	result, err := service.Retrieval(t.Context(), &RetrievalRequest{
		Question:               "alpha",
		TenantIDs:              []string{"tenant-1"},
		Page:                   1,
		PageSize:               1,
		SimilarityThreshold:    &threshold,
		VectorSimilarityWeight: &vectorWeight,
		Aggs:                   &aggs,
		VectorOnly:             true,
	})
	if err != nil {
		t.Fatalf("Retrieval failed: %v", err)
	}
	if len(result.Chunks) != 1 {
		t.Fatalf("chunks = %d, want 1", len(result.Chunks))
	}
	if got, _ := result.Chunks[0]["similarity"].(float64); got != 3.5 {
		t.Fatalf("similarity = %v, want engine score 0.5 + pagerank 3", got)
	}
	if got, _ := result.Chunks[0]["vector_similarity"].(float64); got != 0.5 {
		t.Fatalf("vector_similarity = %v, want the raw kNN score 0.5 (rank features belong to similarity only)", got)
	}
	if got, _ := result.Chunks[0]["term_similarity"].(float64); got != 0 {
		t.Fatalf("term_similarity = %v, want 0 for a dense-only request", got)
	}
}

func TestRetrievalReturnsRegexHighlightWithoutFallbackOrCleanup(t *testing.T) {
	newRetrievalTestDB(t, "doc-1")
	oldQueryBuilder := globalQueryBuilder
	globalQueryBuilder = NewQueryBuilder()
	defer func() { globalQueryBuilder = oldQueryBuilder }()

	rows := []map[string]interface{}{
		{"id": "highlighted", "doc_id": "doc-1", "content_ltks": "alpha", "content_with_weight": "alpha élève", "_score": 0.9},
		{"id": "unmatched", "doc_id": "doc-1", "content_ltks": "alpha", "content_with_weight": "plain content", "_score": 0.8},
	}
	docEngine := &retrievalCountEngine{
		rows:       rows,
		highlights: map[string]string{"highlighted": "<em>alpha</em> élève"},
	}
	service := NewRetrievalService(docEngine, &dao.DocumentDAO{})
	top := 10
	threshold := 0.5
	vectorWeight := 1.0
	highlight := true

	result, err := service.Retrieval(t.Context(), &RetrievalRequest{
		Question:               "alpha",
		TenantIDs:              []string{"tenant-1"},
		Page:                   1,
		PageSize:               2,
		KNNTopK:                &top,
		SimilarityThreshold:    &threshold,
		VectorSimilarityWeight: &vectorWeight,
		Highlight:              &highlight,
	})
	if err != nil {
		t.Fatalf("Retrieval failed: %v", err)
	}
	if docEngine.highlightCalls != 1 {
		t.Fatalf("GetHighlight calls = %d, want 1", docEngine.highlightCalls)
	}
	if got := result.Chunks[0]["highlight"]; got != "<em>alpha</em> élève" {
		t.Fatalf("highlight = %q, want spacing preserved", got)
	}
	if _, ok := result.Chunks[1]["highlight"]; ok {
		t.Fatalf("unmatched chunk received fallback highlight: %#v", result.Chunks[1])
	}
}

func TestRetrievalPreservesDatasetCompilationChunks(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: testutil.NewDBLogger()})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	if err := db.AutoMigrate(&entity.Document{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&entity.Document{ID: "doc-1", KbID: "kb-1", ParserConfig: entity.JSONMap{}}).Error; err != nil {
		t.Fatal(err)
	}
	oldDB, oldQueryBuilder := dao.DB, globalQueryBuilder
	dao.DB, globalQueryBuilder = db, NewQueryBuilder()
	defer func() { dao.DB, globalQueryBuilder = oldDB, oldQueryBuilder }()

	artifact := map[string]interface{}{"id": "artifact", "doc_id": "kb-1", "kb_id": "kb-1", "compile_kwd": "graph", "scope_kwd": "dataset", "available_int": 1, "content_ltks": "alpha", "content_with_weight": "alpha", "_score": 0.9}
	for _, tt := range []struct {
		name string
		rows []map[string]interface{}
		want []string
	}{
		{name: "dataset only", rows: []map[string]interface{}{artifact}, want: []string{"artifact"}},
		{name: "mixed with deleted documents", rows: []map[string]interface{}{
			artifact,
			{"id": "document", "doc_id": "doc-1", "kb_id": "kb-1", "compile_kwd": "graph", "scope_kwd": "doc", "content_ltks": "alpha", "_score": 0.8},
			{"id": "deleted", "doc_id": "deleted-doc", "kb_id": "kb-1", "compile_kwd": "graph", "scope_kwd": "doc", "content_ltks": "alpha", "_score": 0.7},
			{"id": "wrong identity", "doc_id": "deleted-doc", "kb_id": "kb-1", "compile_kwd": "graph", "scope_kwd": "dataset", "content_ltks": "alpha", "_score": 0.6},
		}, want: []string{"artifact", "document"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			eng := &projectedRetrievalEngine{retrievalCountEngine: retrievalCountEngine{rows: tt.rows}}
			result, err := NewRetrievalService(eng, &dao.DocumentDAO{}).Retrieval(t.Context(), &RetrievalRequest{
				Question: "alpha", TenantIDs: []string{"tenant-1"}, KbIDs: []string{"kb-1"}, Page: 1, PageSize: 10,
				VectorSimilarityWeight: new(1.0), SimilarityThreshold: new(0.0), Aggs: new(true),
			})
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, chunk := range result.Chunks {
				got = append(got, chunk["chunk_id"].(string))
				if _, ok := chunk["available_int"]; ok {
					t.Fatal("available_int should not be returned in retrieval results")
				}
			}
			if !slices.Equal(got, tt.want) || result.Total != int64(len(tt.want)) {
				t.Fatalf("chunks=%v total=%d want %v", got, result.Total, tt.want)
			}
			if len(result.DocAggs) != len(tt.want)-1 {
				t.Fatalf("doc_aggs=%v, want only source documents", result.DocAggs)
			}
			if len(result.DocAggs) > 0 && (result.DocAggs[0]["doc_id"] != "doc-1" || result.DocAggs[0]["count"] != 1) {
				t.Fatalf("doc_aggs=%v, want doc-1 with count 1", result.DocAggs)
			}
		})
	}
}

func TestRetrievalAggregatesDocumentsByID(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	if err := db.AutoMigrate(&entity.Document{}); err != nil {
		t.Fatal(err)
	}
	docs := []entity.Document{
		{ID: "doc-1", KbID: "kb-1", ParserConfig: entity.JSONMap{}},
		{ID: "doc-2", KbID: "kb-1", ParserConfig: entity.JSONMap{}},
		{ID: "doc-3", KbID: "kb-2", ParserConfig: entity.JSONMap{}},
	}
	if err := db.Create(&docs).Error; err != nil {
		t.Fatal(err)
	}
	oldDB, oldQueryBuilder := dao.DB, globalQueryBuilder
	dao.DB, globalQueryBuilder = db, NewQueryBuilder()
	defer func() { dao.DB, globalQueryBuilder = oldDB, oldQueryBuilder }()

	var rows []map[string]interface{}
	for i, docID := range []string{"doc-1", "doc-2", "doc-3", "doc-1", "doc-3", "doc-1"} {
		kbID := "kb-1"
		if docID == "doc-3" {
			kbID = "kb-2"
		}
		rows = append(rows, map[string]interface{}{
			"id": fmt.Sprintf("chunk-%d", i), "doc_id": docID, "kb_id": kbID,
			"docnm_kwd": "report.pdf", "content_ltks": "alpha", "_score": 0.9,
		})
	}
	// Display names may vary, but chunks still belong to the same document.
	rows[3]["docnm_kwd"] = "renamed.pdf"
	eng := &projectedRetrievalEngine{retrievalCountEngine: retrievalCountEngine{rows: rows}}
	result, err := NewRetrievalService(eng, &dao.DocumentDAO{}).Retrieval(t.Context(), &RetrievalRequest{
		Question: "alpha", TenantIDs: []string{"tenant-1"}, KbIDs: []string{"kb-1", "kb-2"}, Page: 1, PageSize: 1,
		VectorSimilarityWeight: new(1.0), SimilarityThreshold: new(0.0), Aggs: new(true),
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Chunks) != 1 || result.Total != int64(len(rows)) {
		t.Fatalf("chunks=%d total=%d, want one paginated chunk and total %d", len(result.Chunks), result.Total, len(rows))
	}
	want := []map[string]interface{}{
		{"doc_id": "doc-1", "doc_name": "report.pdf", "count": 3},
		{"doc_id": "doc-3", "doc_name": "report.pdf", "count": 2},
		{"doc_id": "doc-2", "doc_name": "report.pdf", "count": 1},
	}
	if !slices.EqualFunc(result.DocAggs, want, func(got, want map[string]interface{}) bool {
		return maps.Equal(got, want)
	}) {
		t.Fatalf("doc_aggs=%v, want separate documents ordered by chunk count: %v", result.DocAggs, want)
	}
}

func TestAggregateDocumentsWithoutIDsByName(t *testing.T) {
	result := &RetrievalSearchResult{
		IDs: []string{"chunk-1", "chunk-2", "chunk-3", "chunk-4"},
		Field: map[string]map[string]interface{}{
			"chunk-1": {"docnm_kwd": "first.pdf"},
			"chunk-2": {"docnm_kwd": "second.pdf"},
			"chunk-3": {"doc_id": "", "docnm_kwd": "first.pdf"},
			"chunk-4": {"doc_id": "doc-1", "docnm_kwd": "first.pdf"},
		},
	}
	// Retrieval prunes missing IDs upstream. Exercise the aggregation fallback directly.
	aggs := aggregateDocuments(result, []int{0, 1, 2, 3})
	if len(aggs) != 3 || !maps.Equal(aggs[0], map[string]interface{}{"doc_id": "", "doc_name": "first.pdf", "count": 2}) {
		t.Fatalf("doc_aggs=%v, want three distinct groups with first.pdf (no ID) first", aggs)
	}
	want := map[string]string{"doc-1": "first.pdf", "": "second.pdf"}
	for _, agg := range aggs[1:] {
		id, _ := agg["doc_id"].(string)
		name, ok := want[id]
		if !ok || agg["doc_name"] != name || agg["count"] != 1 {
			t.Fatalf("doc_aggs=%v, want separate one-chunk groups for second.pdf and doc-1", aggs)
		}
		delete(want, id)
	}
}

type projectedRetrievalEngine struct{ retrievalCountEngine }

func (e *projectedRetrievalEngine) GetFields(chunks []map[string]interface{}, fields []string) map[string]map[string]interface{} {
	result := make(map[string]map[string]interface{}, len(chunks))
	for _, chunk := range chunks {
		projected := make(map[string]interface{}, len(fields))
		for _, field := range fields {
			if value, ok := chunk[field]; ok {
				projected[field] = value
			}
		}
		result[chunk["id"].(string)] = projected
	}
	return result
}

type retrievalCountEngine struct {
	rows           []map[string]interface{}
	searchLimits   []int
	searchFilters  []map[string]interface{}
	selectedFields [][]string
	highlights     map[string]string
	highlightCalls int
}

func (e *retrievalCountEngine) Search(_ context.Context, req *types.SearchRequest) (*types.SearchResult, error) {
	e.searchLimits = append(e.searchLimits, req.Limit)
	e.searchFilters = append(e.searchFilters, req.Filter)
	e.selectedFields = append(e.selectedFields, slices.Clone(req.SelectFields))
	offset := req.Offset
	if offset > len(e.rows) {
		offset = len(e.rows)
	}
	end := offset + req.Limit
	if req.Limit <= 0 || end > len(e.rows) {
		end = len(e.rows)
	}
	chunks := make([]map[string]interface{}, 0, end-offset)
	for _, row := range e.rows[offset:end] {
		if len(req.SelectFields) == 0 {
			chunks = append(chunks, maps.Clone(row))
			continue
		}
		projected := map[string]interface{}{"id": row["id"]}
		for _, field := range req.SelectFields {
			if value, ok := row[field]; ok {
				projected[field] = value
			}
		}
		chunks = append(chunks, projected)
	}
	return &types.SearchResult{Chunks: chunks, Total: int64(len(e.rows))}, nil
}

func (e *retrievalCountEngine) GetChunkIDs(chunks []map[string]interface{}) []string {
	ids := make([]string, 0, len(chunks))
	for _, chunk := range chunks {
		if id, ok := chunk["id"].(string); ok {
			ids = append(ids, id)
		}
	}
	return ids
}

func (e *retrievalCountEngine) GetFields(chunks []map[string]interface{}, selected []string) map[string]map[string]interface{} {
	fields := make(map[string]map[string]interface{}, len(chunks))
	for _, chunk := range chunks {
		if id, ok := chunk["id"].(string); ok {
			projected := make(map[string]interface{}, len(selected))
			for _, field := range selected {
				if value, ok := chunk[field]; ok {
					projected[field] = value
				}
			}
			fields[id] = projected
		}
	}
	return fields
}

func (e *retrievalCountEngine) KNNScores(_ context.Context, chunks []map[string]interface{}, _ []float64, _ int) (map[string]interface{}, error) {
	scores := make(map[string]interface{}, len(chunks))
	for _, chunk := range chunks {
		id, _ := chunk["id"].(string)
		score, _ := chunk["_score"].(float64)
		scores[id] = score
	}
	return scores, nil
}

func (e *retrievalCountEngine) GetScores(result map[string]interface{}) map[string]float64 {
	scores := make(map[string]float64, len(result))
	for id, raw := range result {
		if score, ok := raw.(float64); ok {
			scores[id] = score
		}
	}
	return scores
}

func (e *retrievalCountEngine) DropChunkStore(context.Context, string, string) error { return nil }
func (e *retrievalCountEngine) ChunkStoreExists(context.Context, string, string) (bool, error) {
	return true, nil
}
func (e *retrievalCountEngine) Close() error               { return nil }
func (e *retrievalCountEngine) Ping(context.Context) error { return nil }
func (e *retrievalCountEngine) GetType() string            { return "elasticsearch" }
func (e *retrievalCountEngine) SupportsPageRank() bool     { return false }
func (e *retrievalCountEngine) CreateChunkStore(context.Context, string, string, int, string, string) error {
	return nil
}
func (e *retrievalCountEngine) InsertChunks(context.Context, []map[string]interface{}, string, string, string) ([]string, error) {
	return nil, nil
}
func (e *retrievalCountEngine) UpdateChunks(context.Context, map[string]interface{}, map[string]interface{}, string, string) error {
	return nil
}
func (e *retrievalCountEngine) DeleteChunks(context.Context, map[string]interface{}, string, string) (int64, error) {
	return 0, nil
}
func (e *retrievalCountEngine) GetChunk(context.Context, string, string, []string) (interface{}, error) {
	return nil, nil
}
func (e *retrievalCountEngine) CreateMetadataStore(context.Context, string) error { return nil }
func (e *retrievalCountEngine) InsertMetadata(context.Context, []map[string]interface{}, string) ([]string, error) {
	return nil, nil
}
func (e *retrievalCountEngine) UpdateMetadata(context.Context, string, string, map[string]interface{}, string) error {
	return nil
}
func (e *retrievalCountEngine) DeleteMetadata(context.Context, map[string]interface{}, string) (int64, error) {
	return 0, nil
}
func (e *retrievalCountEngine) DeleteMetadataKeys(context.Context, string, string, []string, string) error {
	return nil
}
func (e *retrievalCountEngine) DropMetadataStore(context.Context, string) error { return nil }
func (e *retrievalCountEngine) MetadataStoreExists(context.Context, string) (bool, error) {
	return true, nil
}
func (e *retrievalCountEngine) SearchMetadata(context.Context, *types.SearchMetadataRequest) (*types.SearchMetadataResult, error) {
	return nil, nil
}
func (e *retrievalCountEngine) IndexDocument(context.Context, string, string, interface{}) error {
	return nil
}
func (e *retrievalCountEngine) DeleteDocument(context.Context, string, string) error { return nil }
func (e *retrievalCountEngine) BulkIndex(context.Context, string, []interface{}) (interface{}, error) {
	return nil, nil
}
func (e *retrievalCountEngine) GetAggregation([]map[string]interface{}, string) []map[string]interface{} {
	return nil
}
func (e *retrievalCountEngine) GetHighlight([]map[string]interface{}, []string, string) map[string]string {
	e.highlightCalls++
	return e.highlights
}
func (e *retrievalCountEngine) RunSQL(context.Context, string, string) ([]map[string]interface{}, error) {
	return nil, nil
}
func (e *retrievalCountEngine) FilterDocIdsByMetaPushdown(context.Context, *gorm.DB, []string, []map[string]interface{}, string) []string {
	return nil
}

type parentChunkMissingEngine struct{ engine.DocEngine }

func (parentChunkMissingEngine) GetType() string { return string(engine.EngineElasticsearch) }

func (parentChunkMissingEngine) Search(context.Context, *types.SearchRequest) (*types.SearchResult, error) {
	return nil, errors.New("parent chunk missing")
}

type parentChunkScopeEngine struct {
	engine.DocEngine
	engineType   engine.EngineType
	parentSearch *types.SearchRequest
	parentChunk  map[string]interface{}
}

func (e *parentChunkScopeEngine) GetType() string { return string(e.engineType) }

func (e *parentChunkScopeEngine) Search(_ context.Context, req *types.SearchRequest) (*types.SearchResult, error) {
	e.parentSearch = req
	if e.parentChunk != nil {
		return &types.SearchResult{Chunks: []map[string]interface{}{e.parentChunk}}, nil
	}
	return &types.SearchResult{}, nil
}

func TestRetrievalByChildrenScopesParentLookupToChildDocument(t *testing.T) {
	docEngine := &parentChunkScopeEngine{engineType: engine.EngineElasticsearch}
	child := map[string]interface{}{
		"chunk_id":            "child-a",
		"mom_id":              "legacy-shared-parent-id",
		"doc_id":              "doc-a",
		"kb_id":               "kb-1",
		"content_with_weight": "matching child text",
		"similarity":          0.8,
		"term_similarity":     0.6,
		"vector_similarity":   0.9,
	}

	got := RetrievalByChildren([]map[string]interface{}{child}, []string{"tenant-1", "tenant-2"}, docEngine, t.Context())

	if len(got) != 1 || got[0]["chunk_id"] != "child-a" {
		t.Fatalf("retrieval result = %#v, want fallback child", got)
	}
	if docEngine.parentSearch == nil {
		t.Fatal("parent lookup did not use a document-scoped search")
	}
	if docEngine.parentSearch.Filter["doc_id"] != "doc-a" {
		t.Fatalf("parent lookup filter = %#v, want doc_id doc-a", docEngine.parentSearch.Filter)
	}
	if !slices.Equal(docEngine.parentSearch.IndexNames, buildIndexNames([]string{"tenant-1", "tenant-2"})) {
		t.Fatalf("parent lookup indices = %v, want both tenant indices", docEngine.parentSearch.IndexNames)
	}
	if !slices.Equal(docEngine.parentSearch.KbIDs, []string{"kb-1"}) {
		t.Fatalf("parent lookup KBs = %v, want the child's dataset", docEngine.parentSearch.KbIDs)
	}
	if !docEngine.parentSearch.IncludeUnavailable {
		t.Fatal("parent lookup must include hidden parent chunks")
	}
	docEngine.parentChunk = map[string]interface{}{
		"id": "legacy-shared-parent-id", "doc_id": "doc-a", "kb_id": "kb-1",
		"available_int": 0, "content_with_weight": "parent text",
	}
	sibling := map[string]interface{}{
		"chunk_id":          "child-b",
		"mom_id":            "legacy-shared-parent-id",
		"doc_id":            "doc-a",
		"kb_id":             "kb-1",
		"similarity":        0.6,
		"term_similarity":   0.2,
		"vector_similarity": 0.7,
	}
	for _, tc := range []struct {
		engineType engine.EngineType
		wantTerm   float64
		wantVector float64
	}{
		{engineType: engine.EngineElasticsearch, wantTerm: 0.4, wantVector: 0.8},
		{engineType: engine.EngineInfinity, wantTerm: 0.7, wantVector: 0.7},
		{engineType: engine.EngineOpenSearch, wantTerm: 0.7, wantVector: 0.7},
	} {
		docEngine.engineType = tc.engineType
		got = RetrievalByChildren([]map[string]interface{}{child, sibling}, []string{"tenant-1", "tenant-2"}, docEngine, t.Context())
		if tc.engineType == engine.EngineInfinity && !slices.Contains(docEngine.parentSearch.SelectFields, "extra") {
			t.Fatal("Infinity parent lookup must request stored image references")
		}
		if len(got) != 1 || got[0]["chunk_id"] != "legacy-shared-parent-id" || got[0]["content_with_weight"] != "parent text" {
			t.Fatalf("%s retrieval result = %#v, want aggregated parent", tc.engineType, got)
		}
		for field, want := range map[string]float64{"similarity": 0.7, "term_similarity": tc.wantTerm, "vector_similarity": tc.wantVector} {
			if score, ok := got[0][field].(float64); !ok || math.Abs(score-want) > 1e-9 {
				t.Errorf("%s parent %s = %v, want %v", tc.engineType, field, got[0][field], want)
			}
		}
		if _, ok := got[0]["available_int"]; ok {
			t.Fatalf("%s returned available_int in aggregated retrieval results", tc.engineType)
		}
	}
	if docEngine.parentChunk["available_int"] != 0 {
		t.Fatal("stored parent availability should remain unchanged")
	}
}

// TestRetrievalByChildrenKeepsChildWhenParentIsMissing verifies a partial
// parent-child write never turns a relevant child hit into an empty result.
// Removing the fallback is a retrieval data-loss bug.
func TestRetrievalByChildrenKeepsChildWhenParentIsMissing(t *testing.T) {
	child := map[string]interface{}{
		"chunk_id":            "child-1",
		"mom_id":              "parent-1",
		"doc_id":              "doc-1",
		"kb_id":               "kb-1",
		"content_with_weight": "matching child text",
		"similarity":          0.8,
	}

	got := RetrievalByChildren(
		[]map[string]interface{}{child},
		[]string{"tenant-1"},
		parentChunkMissingEngine{},
		t.Context(),
	)
	if len(got) != 1 {
		t.Fatalf("retrieval result count = %d, want fallback child", len(got))
	}
	if got[0]["chunk_id"] != "child-1" {
		t.Fatalf("fallback chunk_id = %#v, want child-1", got[0]["chunk_id"])
	}
}

func TestBuildInfinityFusionExprUsesVectorSimilarityWeight(t *testing.T) {
	tests := []struct {
		name                   string
		vectorSimilarityWeight *float64
		expectedWeights        string
	}{
		{name: "default", vectorSimilarityWeight: nil, expectedWeights: "0.7,0.3"},
		{name: "text only", vectorSimilarityWeight: float64Ptr(0), expectedWeights: "1,0"},
		{name: "balanced", vectorSimilarityWeight: float64Ptr(0.5), expectedWeights: "0.5,0.5"},
		{name: "vector only", vectorSimilarityWeight: float64Ptr(1), expectedWeights: "0,1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			expr := buildInfinityFusionExpr(10, tt.vectorSimilarityWeight)
			if expr.Method != "weighted_sum" {
				t.Fatalf("expected weighted_sum, got %q", expr.Method)
			}
			if expr.TopN != 10 {
				t.Fatalf("expected TopN=10, got %d", expr.TopN)
			}
			weights, ok := expr.FusionParams["weights"].(string)
			if !ok || weights != tt.expectedWeights {
				t.Fatalf("expected weights=%q, got %v", tt.expectedWeights, expr.FusionParams["weights"])
			}
		})
	}
}

func float64Ptr(value float64) *float64 { return &value }
func intPtr(value int) *int             { return &value }

type captureSearchDocEngine struct {
	engine.DocEngine
	engineType    string
	searchRequest *types.SearchRequest
	result        *types.SearchResult
}

func (e *captureSearchDocEngine) GetType() string {
	return e.engineType
}

func (e *captureSearchDocEngine) Search(_ context.Context, req *types.SearchRequest) (*types.SearchResult, error) {
	e.searchRequest = req
	if e.result != nil {
		return e.result, nil
	}
	return &types.SearchResult{Chunks: []map[string]interface{}{{"id": "chunk-1"}}, Total: 1}, nil
}
func (e *captureSearchDocEngine) GetChunkIDs(_ []map[string]interface{}) []string {
	return []string{"chunk-1"}
}
func (e *captureSearchDocEngine) GetFields(_ []map[string]interface{}, _ []string) map[string]map[string]interface{} {
	return map[string]map[string]interface{}{}
}
func (e *captureSearchDocEngine) GetAggregation(_ []map[string]interface{}, _ string) []map[string]interface{} {
	return []map[string]interface{}{}
}
func (e *captureSearchDocEngine) GetHighlight(_ []map[string]interface{}, _ []string, _ string) map[string]string {
	return nil
}
func (e *captureSearchDocEngine) KNNScores(context.Context, []map[string]interface{}, []float64, int) (map[string]interface{}, error) {
	return map[string]interface{}{}, nil
}
func (e *captureSearchDocEngine) GetScores(map[string]interface{}) map[string]float64 {
	return map[string]float64{}
}

type captureEmbeddingDriver struct{ modelModule.ModelDriver }

func (d *captureEmbeddingDriver) Embed(_ context.Context, _ *string, _ modelModule.EmbedRequest, _ *modelModule.APIConfig, _ *modelModule.EmbeddingConfig, _ *common.ModelUsage) ([]modelModule.EmbeddingData, error) {
	return []modelModule.EmbeddingData{{Embedding: []float64{0.1, 0.2}}}, nil
}

type retryCaptureEngine struct {
	engine.DocEngine
	engineType string
	totals     []int64
	requests   []*types.SearchRequest
	mutate     bool
}

func (e *retryCaptureEngine) GetType() string { return e.engineType }
func (e *retryCaptureEngine) Search(_ context.Context, req *types.SearchRequest) (*types.SearchResult, error) {
	requestCopy := *req
	requestCopy.Filter = maps.Clone(req.Filter)
	requestCopy.MatchExprs = slices.Clone(req.MatchExprs)
	for i, expression := range requestCopy.MatchExprs {
		if dense, ok := expression.(*types.MatchDenseExpr); ok {
			requestCopy.MatchExprs[i] = cloneDenseExpr(dense)
		}
	}
	e.requests = append(e.requests, &requestCopy)
	if e.mutate {
		for _, expression := range req.MatchExprs {
			if dense, ok := expression.(*types.MatchDenseExpr); ok {
				delete(dense.ExtraOptions, "num_candidates")
				dense.ExtraOptions["filter"] = "connector-added"
			}
		}
	}
	total := e.totals[0]
	e.totals = e.totals[1:]
	return &types.SearchResult{Total: total}, nil
}
func (e *retryCaptureEngine) GetChunkIDs([]map[string]interface{}) []string { return nil }
func (e *retryCaptureEngine) GetFields([]map[string]interface{}, []string) map[string]map[string]interface{} {
	return nil
}
func (e *retryCaptureEngine) GetAggregation([]map[string]interface{}, string) []map[string]interface{} {
	return nil
}
func (e *retryCaptureEngine) GetHighlight([]map[string]interface{}, []string, string) map[string]string {
	return nil
}

func TestSearchDenseFallbackContract(t *testing.T) {
	if GetQueryBuilder() == nil {
		globalQueryBuilder = NewQueryBuilder()
	}

	for _, engineType := range []string{string(engine.EngineElasticsearch), string(engine.EngineInfinity)} {
		for _, test := range []struct {
			name      string
			totals    []int64
			wantCalls int
			wantExprs int
		}{
			{name: "one weak lexical hit", totals: []int64{1}, wantCalls: 1, wantExprs: 3},
			{name: "relaxed hit", totals: []int64{0, 1}, wantCalls: 2, wantExprs: 3},
			{name: "dense recovery", totals: []int64{0, 0, 1}, wantCalls: 3, wantExprs: 1},
			{name: "dense recovery empty", totals: []int64{0, 0, 0}, wantCalls: 3, wantExprs: 1},
		} {
			t.Run(engineType+"/"+test.name, func(t *testing.T) {
				docEngine := &retryCaptureEngine{engineType: engineType, totals: slices.Clone(test.totals), mutate: true}
				service := NewRetrievalService(docEngine, nil)
				_, err := service.Search(t.Context(), &RetrievalSearchRequest{
					Question: "ปัญหาแจ้งระบบภาษี", TenantIDs: []string{"tenant-1"}, KbIDs: []string{"kb-1"}, Page: 1, PageSize: 10,
					KNNTopK: 7, KNNNumCandidates: 19, Filter: map[string]interface{}{"category_kwd": "allowed"},
					EmbeddingModel: &modelModule.EmbeddingModel{ModelDriver: &captureEmbeddingDriver{}},
				})
				if err != nil {
					t.Fatal(err)
				}
				if len(docEngine.requests) != test.wantCalls {
					t.Fatalf("search calls = %d, want %d", len(docEngine.requests), test.wantCalls)
				}
				last := docEngine.requests[len(docEngine.requests)-1]
				if len(last.MatchExprs) != test.wantExprs {
					t.Fatalf("final expressions = %d, want %d", len(last.MatchExprs), test.wantExprs)
				}
				if test.wantCalls == 3 {
					dense := last.MatchExprs[0].(*types.MatchDenseExpr)
					if dense.TopN != 7 || dense.ExtraOptions["num_candidates"] != 19 || dense.ExtraOptions["similarity"] != 0.17 {
						t.Fatalf("dense fallback changed options: %#v", dense)
					}
					if _, contaminated := dense.ExtraOptions["filter"]; contaminated {
						t.Fatalf("dense fallback inherited connector mutation: %#v", dense.ExtraOptions)
					}
					if fmt.Sprint(last.Filter["kb_id"]) != "[kb-1]" || last.Filter["available_int"] != 1 || last.Filter["category_kwd"] != "allowed" {
						t.Fatalf("dense fallback lost scope filters: %#v", last.Filter)
					}
				}
			})
		}
	}
}

func TestSearchWithoutLexicalExpressionRetries(t *testing.T) {
	if GetQueryBuilder() == nil {
		globalQueryBuilder = NewQueryBuilder()
	}

	docEngine := &retryCaptureEngine{engineType: string(engine.EngineElasticsearch), totals: []int64{0, 1}, mutate: true}
	service := NewRetrievalService(docEngine, nil)
	_, err := service.Search(t.Context(), &RetrievalSearchRequest{
		Question: "!!!", TenantIDs: []string{"tenant-1"}, KbIDs: []string{"kb-1"},
		EmbeddingModel: &modelModule.EmbeddingModel{ModelDriver: &captureEmbeddingDriver{}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(docEngine.requests) != 2 || len(docEngine.requests[1].MatchExprs) != 1 {
		t.Fatalf("dense-only request did not retry: %#v", docEngine.requests)
	}
	dense := docEngine.requests[1].MatchExprs[0].(*types.MatchDenseExpr)
	if dense.ExtraOptions["similarity"] != 0.17 || dense.ExtraOptions["num_candidates"] != 2048 || dense.ExtraOptions["filter"] != nil {
		t.Fatalf("fallback options = %#v", dense.ExtraOptions)
	}
}

func TestRetrievalDisablesDenseFallback(t *testing.T) {
	if GetQueryBuilder() == nil {
		globalQueryBuilder = NewQueryBuilder()
	}
	for _, query := range []string{"!!!", "weak lexical query"} {
		t.Run(query, func(t *testing.T) {
			wantCalls := 2
			if query == "!!!" {
				wantCalls = 1
			}
			docEngine := &retryCaptureEngine{engineType: string(engine.EngineElasticsearch), totals: []int64{0, 0, 0}}
			service := NewRetrievalService(docEngine, &dao.DocumentDAO{})
			_, err := service.Retrieval(t.Context(), &RetrievalRequest{
				Question: query, TenantIDs: []string{"tenant-1"}, KbIDs: []string{"kb-1"},
				EmbeddingModel: &modelModule.EmbeddingModel{ModelDriver: &captureEmbeddingDriver{}}, AllowDenseFallback: new(false),
			})
			if err != nil {
				t.Fatal(err)
			}
			if len(docEngine.requests) != wantCalls {
				t.Fatalf("calls = %d, want %d", len(docEngine.requests), wantCalls)
			}
		})
	}
}

func TestSearchPassesVectorSimilarityWeightToFusionExpr(t *testing.T) {
	if GetQueryBuilder() == nil {
		globalQueryBuilder = NewQueryBuilder()
	}
	vectorWeight := 0.8
	docEngine := &captureSearchDocEngine{engineType: string(engine.EngineInfinity)}
	service := NewRetrievalService(docEngine, nil)
	_, err := service.Search(t.Context(), &RetrievalSearchRequest{
		Question: "test question", TenantIDs: []string{"tenant-1"}, KbIDs: []string{"kb-1"}, Page: 1, PageSize: 10, KNNTopK: 10,
		RankFeature: map[string]float64{}, EmbeddingModel: &modelModule.EmbeddingModel{ModelDriver: &captureEmbeddingDriver{}}, VectorSimilarityWeight: &vectorWeight,
	})
	if err != nil {
		t.Fatalf("Search failed: %v", err)
	}
	assertFusionWeights(t, docEngine.searchRequest, "0.2,0.8")
}

func TestRetrievalPassesVectorSimilarityWeightToSearch(t *testing.T) {
	if GetQueryBuilder() == nil {
		globalQueryBuilder = NewQueryBuilder()
	}
	vectorWeight := 0.8
	top := 10
	docEngine := &captureSearchDocEngine{
		engineType: string(engine.EngineInfinity),
		result:     &types.SearchResult{Chunks: []map[string]interface{}{}, Total: 1},
	}
	service := NewRetrievalService(docEngine, &dao.DocumentDAO{})
	_, err := service.Retrieval(t.Context(), &RetrievalRequest{
		Question: "test question", TenantIDs: []string{"tenant-1"}, KbIDs: []string{"kb-1"}, Page: 1, PageSize: 10, KNNTopK: &top,
		RankFeature: &map[string]float64{}, EmbeddingModel: &modelModule.EmbeddingModel{ModelDriver: &captureEmbeddingDriver{}}, VectorSimilarityWeight: &vectorWeight,
	})
	if err != nil {
		t.Fatalf("Retrieval failed: %v", err)
	}
	assertFusionWeights(t, docEngine.searchRequest, "0.2,0.8")
}

func assertFusionWeights(t *testing.T, request *types.SearchRequest, want string) {
	t.Helper()
	if request == nil || len(request.MatchExprs) != 3 {
		t.Fatalf("expected three match expressions, got %#v", request)
	}
	fusionExpr, ok := request.MatchExprs[2].(*types.FusionExpr)
	if !ok {
		t.Fatalf("expected third match expression to be FusionExpr, got %T", request.MatchExprs[2])
	}
	if got := fusionExpr.FusionParams["weights"]; got != want {
		t.Fatalf("expected weights=%s, got %v", want, got)
	}
}

func TestBuildRetrievalFusionExprMatchesPythonEngineWeights(t *testing.T) {
	// Elasticsearch takes the reference's fixed pair regardless of the caller
	// weight: its first search is a vector recall pass, and the caller weight is
	// applied afterwards by RerankWithKNN.
	for _, callerWeight := range []*float64{float64Ptr(0.8), float64Ptr(0.3), nil} {
		expr := buildRetrievalFusionExpr(string(engine.EngineElasticsearch), 10, callerWeight)
		if got := expr.FusionParams["weights"]; got != esFusionWeights {
			t.Fatalf("expected Elasticsearch weights=%s, got %v", esFusionWeights, got)
		}
	}

	// Infinity fuses the two legs itself, so it keeps the caller weight.
	expr := buildRetrievalFusionExpr(string(engine.EngineInfinity), 10, float64Ptr(0.8))
	if got := expr.FusionParams["weights"]; got != "0.2,0.8" {
		t.Fatalf("expected Infinity weights=0.2,0.8, got %v", got)
	}
}

func TestSearchKeepsPythonFusionWeightForElasticsearch(t *testing.T) {
	if GetQueryBuilder() == nil {
		globalQueryBuilder = NewQueryBuilder()
	}

	vectorWeight := 0.8
	docEngine := &captureSearchDocEngine{engineType: string(engine.EngineElasticsearch)}
	service := NewRetrievalService(docEngine, nil)

	_, err := service.Search(t.Context(), &RetrievalSearchRequest{
		Question:               "test question",
		TenantIDs:              []string{"tenant-1"},
		KbIDs:                  []string{"kb-1"},
		Page:                   1,
		PageSize:               10,
		KNNTopK:                10,
		RankFeature:            map[string]float64{},
		EmbeddingModel:         &modelModule.EmbeddingModel{ModelDriver: &captureEmbeddingDriver{}},
		VectorSimilarityWeight: &vectorWeight,
	})
	if err != nil {
		t.Fatalf("Search failed: %v", err)
	}

	if docEngine.searchRequest == nil || len(docEngine.searchRequest.MatchExprs) != 3 {
		t.Fatalf("expected three match expressions, got %#v", docEngine.searchRequest)
	}
	fusionExpr, ok := docEngine.searchRequest.MatchExprs[2].(*types.FusionExpr)
	if !ok {
		t.Fatalf("expected third match expression to be FusionExpr, got %T", docEngine.searchRequest.MatchExprs[2])
	}
	if got := fusionExpr.FusionParams["weights"]; got != esFusionWeights {
		t.Fatalf("expected Elasticsearch weights=%s, got %v", esFusionWeights, got)
	}
}

// perIndexEngine searches each listed index separately, like Elasticsearch and Infinity.
type perIndexEngine struct {
	retrievalCountEngine
	indexNames []string
}

func (e *perIndexEngine) Search(ctx context.Context, req *types.SearchRequest) (*types.SearchResult, error) {
	e.indexNames = req.IndexNames
	merged := &types.SearchResult{}
	for range req.IndexNames {
		result, err := e.retrievalCountEngine.Search(ctx, req)
		if err != nil {
			return nil, err
		}
		merged.Chunks = append(merged.Chunks, result.Chunks...)
		merged.Total += result.Total
	}
	return merged, nil
}

func TestRetrievalSearchesEachTenantIndexOnce(t *testing.T) {
	newRetrievalTestDB(t, "doc-1")
	oldQueryBuilder := globalQueryBuilder
	globalQueryBuilder = NewQueryBuilder()
	defer func() { globalQueryBuilder = oldQueryBuilder }()

	docEngine := &perIndexEngine{retrievalCountEngine: retrievalCountEngine{rows: []map[string]interface{}{
		{"id": "chunk-a", "doc_id": "doc-1", "content_ltks": "alpha", "content_with_weight": "alpha", "_score": 0.9},
		{"id": "chunk-b", "doc_id": "doc-1", "content_ltks": "alpha", "content_with_weight": "alpha", "_score": 0.8},
	}}}
	service := NewRetrievalService(docEngine, &dao.DocumentDAO{})
	threshold := 0.0
	aggs := false

	// Two datasets owned by the same tenant.
	result, err := service.Retrieval(t.Context(), &RetrievalRequest{
		Question:            "alpha",
		TenantIDs:           []string{"tenant-1", "tenant-1"},
		KbIDs:               []string{"kb-1", "kb-2"},
		Page:                1,
		PageSize:            10,
		SimilarityThreshold: &threshold,
		Aggs:                &aggs,
	})
	if err != nil {
		t.Fatalf("Retrieval failed: %v", err)
	}
	var ids []string
	for _, chunk := range result.Chunks {
		ids = append(ids, chunk["chunk_id"].(string))
	}
	if !slices.Equal(ids, []string{"chunk-a", "chunk-b"}) || result.Total != 2 {
		t.Fatalf("chunks = %v (total %d), want [chunk-a chunk-b] (total 2)", ids, result.Total)
	}
	if !slices.Equal(docEngine.indexNames, []string{"ragflow_tenant-1"}) {
		t.Fatalf("index names = %v, want [ragflow_tenant-1]", docEngine.indexNames)
	}
}

// TestSearchDocumentScopeRetriesWithRelaxedHybrid pins the first leg of the
// fix for infiniflow/infinity#3523: a document-scoped query whose first hybrid
// pass comes back empty retries with relaxed conditions instead of dropping
// every MATCH expression. A query with none cannot carry a score on Infinity
// (3013), which is what collapsed every similarity to 0.0.
func TestSearchDocumentScopeRetriesWithRelaxedHybrid(t *testing.T) {
	oldQueryBuilder := globalQueryBuilder
	if GetQueryBuilder() == nil {
		globalQueryBuilder = NewQueryBuilder()
	}
	defer func() { globalQueryBuilder = oldQueryBuilder }()

	docEngine := &retryCaptureEngine{engineType: string(engine.EngineInfinity), totals: []int64{0, 3}}
	service := NewRetrievalService(docEngine, nil)
	result, err := service.Search(t.Context(), &RetrievalSearchRequest{
		Question: "alpha", TenantIDs: []string{"tenant-1"}, KbIDs: []string{"kb-1"}, Page: 1, PageSize: 10,
		KNNTopK: 7, KNNNumCandidates: 19, DocIDs: []string{"doc-1"},
		EmbeddingModel: &modelModule.EmbeddingModel{ModelDriver: &captureEmbeddingDriver{}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(docEngine.requests) != 2 {
		t.Fatalf("search calls = %d, want the empty hybrid pass plus one scored retry", len(docEngine.requests))
	}
	retry := docEngine.requests[1]
	if len(retry.MatchExprs) != 3 {
		t.Fatalf("retry expressions = %d, want the relaxed hybrid's 3", len(retry.MatchExprs))
	}
	if got := fmt.Sprint(retry.Filter["doc_id"]); got != "[doc-1]" {
		t.Fatalf("retry document scope = %s, want [doc-1]", got)
	}
	if result.Total != 3 {
		t.Fatalf("total = %d, want the relaxed retry's 3 rows", result.Total)
	}
}

// TestSearchDocumentScopeNeverResortsToFilterOnly pins the removal of the
// document-scope filter-only fallback: it returned the document's chunks with
// no score at all (infinity#3523), which carries no relevance and is
// indistinguishable from a real failure. Callers that want a document's chunks
// ask ChunkService.List.
func TestSearchDocumentScopeNeverResortsToFilterOnly(t *testing.T) {
	oldQueryBuilder := globalQueryBuilder
	if GetQueryBuilder() == nil {
		globalQueryBuilder = NewQueryBuilder()
	}
	defer func() { globalQueryBuilder = oldQueryBuilder }()

	// hybrid, relaxed hybrid, dense-only — and then nothing. The 4th total is
	// what a filter-only scan would have returned; it must stay unconsumed.
	docEngine := &retryCaptureEngine{engineType: string(engine.EngineInfinity), totals: []int64{0, 0, 0, 3}}
	service := NewRetrievalService(docEngine, nil)
	result, err := service.Search(t.Context(), &RetrievalSearchRequest{
		Question: "alpha", TenantIDs: []string{"tenant-1"}, KbIDs: []string{"kb-1"}, Page: 1, PageSize: 10,
		KNNTopK: 7, KNNNumCandidates: 19, DocIDs: []string{"doc-1"},
		RankFeature:    map[string]float64{"pagerank_fea": 10},
		EmbeddingModel: &modelModule.EmbeddingModel{ModelDriver: &captureEmbeddingDriver{}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(docEngine.requests) != 3 {
		t.Fatalf("search calls = %d, want 3: hybrid, relaxed hybrid and dense-only, with no filter-only scan after them", len(docEngine.requests))
	}
	for i, want := range []int{3, 3, 1} {
		if got := len(docEngine.requests[i].MatchExprs); got != want {
			t.Fatalf("call %d expressions = %d, want %d", i+1, got, want)
		}
	}
	// The invariant behind the removal: no leg may issue a query that cannot
	// carry a score, whatever else it tries.
	for i, request := range docEngine.requests {
		if len(request.MatchExprs) == 0 {
			t.Fatalf("call %d issued a query with no MATCH expression, which cannot carry a score", i+1)
		}
	}
	if result.Total != 0 {
		t.Fatalf("total = %d, want 0: nothing in the scope is relevant, so nothing comes back", result.Total)
	}
}

// TestSearchDefaultsDenseFallbackOn pins the human half of the agentic/human
// split: a caller that says nothing keeps the dense-only rescue, because only
// the agentic tools opt out. Flipping this default would silently change every
// human-facing retrieval path, so it needs its own guard rather than relying on
// the agentic tests staying green.
func TestSearchDefaultsDenseFallbackOn(t *testing.T) {
	oldQueryBuilder := globalQueryBuilder
	if GetQueryBuilder() == nil {
		globalQueryBuilder = NewQueryBuilder()
	}
	defer func() { globalQueryBuilder = oldQueryBuilder }()

	// hybrid empty, relaxed hybrid empty, dense-only rescues 3.
	docEngine := &retryCaptureEngine{engineType: string(engine.EngineInfinity), totals: []int64{0, 0, 3}}
	service := NewRetrievalService(docEngine, nil)
	// AllowDenseFallback left nil on purpose: the default is the contract.
	result, err := service.Search(t.Context(), &RetrievalSearchRequest{
		Question: "alpha", TenantIDs: []string{"tenant-1"}, KbIDs: []string{"kb-1"}, Page: 1, PageSize: 10,
		KNNTopK: 7, KNNNumCandidates: 19,
		EmbeddingModel: &modelModule.EmbeddingModel{ModelDriver: &captureEmbeddingDriver{}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(docEngine.requests) != 3 {
		t.Fatalf("search calls = %d, want 3: the dense-only rescue must run when the caller leaves the flag unset", len(docEngine.requests))
	}
	if got := len(docEngine.requests[2].MatchExprs); got != 1 {
		t.Fatalf("rescue expressions = %d, want the dense leg's 1", got)
	}
	if result.Total != 3 {
		t.Fatalf("total = %d, want the dense rescue's 3 rows", result.Total)
	}
}

// TestPruneDeletedChunksPreservesIndexNames guards the one rewrite path that
// rebuilds the result. PruneDeletedChunks returns the caller's struct untouched
// when there is nothing to prune, so only the rebuild branch can drop a field.
func TestPruneDeletedChunksPreservesIndexNames(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: testutil.NewDBLogger()})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	if err := db.AutoMigrate(&entity.Document{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&entity.Document{ID: "doc-1", KbID: "kb-1", ParserConfig: entity.JSONMap{}}).Error; err != nil {
		t.Fatal(err)
	}
	oldDB := dao.DB
	dao.DB = db
	defer func() { dao.DB = oldDB }()

	result := &RetrievalSearchResult{
		Field: map[string]map[string]interface{}{
			"kept": {"id": "kept", "doc_id": "doc-1"},
			"gone": {"id": "gone", "doc_id": "deleted-doc"},
		},
		IDs:        []string{"kept", "gone"},
		IndexNames: []string{"ragflow_tenant-1"},
	}
	pruned, err := NewRetrievalService(nil, &dao.DocumentDAO{}).PruneDeletedChunks(t.Context(), result)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(pruned.IDs, []string{"kept"}) {
		t.Fatalf("pruned IDs = %v, want [kept] (did the rebuild branch run?)", pruned.IDs)
	}
	if !slices.Equal(pruned.IndexNames, []string{"ragflow_tenant-1"}) {
		t.Fatalf("IndexNames = %v, want [ragflow_tenant-1]", pruned.IndexNames)
	}
}

// TestRetrievalReturnsNothingWhenDocumentScopeHasNoRelevantContent pins what
// replaces the filter-only fallback: chunks that exist but are not relevant
// yield nothing, rather than a whole document of 0.0 rows (infinity#3523).
func TestRetrievalReturnsNothingWhenDocumentScopeHasNoRelevantContent(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: testutil.NewDBLogger()})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	if err := db.AutoMigrate(&entity.Document{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&entity.Document{ID: "doc-1", KbID: "kb-1", ParserConfig: entity.JSONMap{}}).Error; err != nil {
		t.Fatal(err)
	}
	oldDB, oldQueryBuilder := dao.DB, globalQueryBuilder
	dao.DB, globalQueryBuilder = db, NewQueryBuilder()
	defer func() { dao.DB, globalQueryBuilder = oldDB, oldQueryBuilder }()

	// Chunks that are inside the scope but match "alpha" on neither leg.
	irrelevantRows := []map[string]interface{}{
		{"id": "chunk-1", "doc_id": "doc-1", "kb_id": "kb-1"},
		{"id": "chunk-2", "doc_id": "doc-1", "kb_id": "kb-1"},
	}
	// Every scored pass misses, so Retrieval would once have gone on to scan
	// the document without a match expression and hand these rows back.
	docEngine := &unscoredDocScopeEngine{unscoredRows: irrelevantRows}
	result, err := NewRetrievalService(docEngine, &dao.DocumentDAO{}).Retrieval(t.Context(), &RetrievalRequest{
		Question: "alpha", TenantIDs: []string{"tenant-1"}, KbIDs: []string{"kb-1"}, DocIDs: []string{"doc-1"},
		Page: 1, PageSize: 10, VectorSimilarityWeight: new(0.3),
		EmbeddingModel: &modelModule.EmbeddingModel{ModelDriver: &captureEmbeddingDriver{}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if docEngine.reachedFilterOnly != 0 {
		t.Fatalf("filter-only calls = %d, want 0 — no leg may issue a query without a MATCH expression", docEngine.reachedFilterOnly)
	}
	if len(result.Chunks) != 0 || result.Total != 0 {
		t.Fatalf("chunks = %d total = %d, want nothing: the rows are there, they are just not relevant", len(result.Chunks), result.Total)
	}
}

// unscoredDocScopeEngine answers every scored pass with nothing and a
// scoreless pass with unscored rows, so a test can tell "Retrieval declined to
// return them" apart from "the engine had nothing".
type unscoredDocScopeEngine struct {
	retrievalCountEngine
	unscoredRows      []map[string]interface{}
	scoredCalls       int
	reachedFilterOnly int
}

func (e *unscoredDocScopeEngine) Search(_ context.Context, req *types.SearchRequest) (*types.SearchResult, error) {
	// A scored pass: hybrid, relaxed hybrid or dense-only. Report nothing so
	// the ladder keeps descending.
	if len(req.MatchExprs) > 0 {
		e.scoredCalls++
		return &types.SearchResult{Total: 0}, nil
	}
	// No match expressions means the filter-only scan: the last resort, and
	// the only pass that has rows here.
	e.reachedFilterOnly++
	e.searchFilters = append(e.searchFilters, req.Filter)
	rows := make([]map[string]interface{}, 0, len(e.unscoredRows))
	for _, row := range e.unscoredRows {
		rows = append(rows, maps.Clone(row))
	}
	return &types.SearchResult{Chunks: rows, Total: int64(len(rows))}, nil
}

// TestRetrievalLastPartialPageNotRejected is the regression test for the
// floor-division off-by-one in the page validation. With rerankCandidatesCount
// not a multiple of pageSize, the last partial page must still return its
// remainder. The old `page > rerankCandidatesCount/pageSize` check floored
// 64/10 to 6 and rejected page 7, even though page 7 starts at offset 60 and
// holds 4 of the 64 candidates.
func TestRetrievalLastPartialPageNotRejected(t *testing.T) {
	newRetrievalTestDB(t, "doc-1")
	oldQueryBuilder := globalQueryBuilder
	globalQueryBuilder = NewQueryBuilder()
	defer func() { globalQueryBuilder = oldQueryBuilder }()

	// 70 rows so the engine can satisfy a candidate pool of 64.
	rows := make([]map[string]interface{}, 70)
	for i := range rows {
		rows[i] = map[string]interface{}{
			"id":                  fmt.Sprintf("chunk-%02d", i),
			"doc_id":              "doc-1",
			"content_ltks":        "alpha",
			"content_with_weight": "alpha",
			"_score":              0.9,
		}
	}
	engine := &retrievalCountEngine{rows: rows}
	service := NewRetrievalService(engine, &dao.DocumentDAO{})
	top := 100
	threshold := 0.5
	vectorWeight := 1.0
	aggs := false
	rerankCandidatesCount := 64

	result, err := service.Retrieval(t.Context(), &RetrievalRequest{
		Question:               "alpha",
		TenantIDs:              []string{"tenant-1"},
		Page:                   7, // last partial page: offset 60, 4 of 64
		PageSize:               10,
		KNNTopK:                &top,
		SimilarityThreshold:    &threshold,
		VectorSimilarityWeight: &vectorWeight,
		Aggs:                   &aggs,
		Filter:                 map[string]interface{}{"must_not": map[string]interface{}{"exists": "compile_kwd"}},
		RerankCandidatesCount:  &rerankCandidatesCount,
	})
	if err != nil {
		t.Fatalf("Retrieval page 7 failed (last partial page must not be rejected): %v", err)
	}
	if len(result.Chunks) != 4 {
		t.Fatalf("page 7 chunk count = %d, want 4 (64 candidates, offset 60): %v", len(result.Chunks), result.Chunks)
	}
	if result.Total != 64 {
		t.Fatalf("total = %d, want 64 (candidate pool size)", result.Total)
	}
}

// TestRetrievalPageBeyondCandidatePoolRejected confirms the validation still
// rejects a page whose start offset is at or beyond the candidate pool — the
// fix must not admit pages that contain no candidates.
func TestRetrievalPageBeyondCandidatePoolRejected(t *testing.T) {
	oldQueryBuilder := globalQueryBuilder
	globalQueryBuilder = NewQueryBuilder()
	defer func() { globalQueryBuilder = oldQueryBuilder }()

	rows := make([]map[string]interface{}, 70)
	for i := range rows {
		rows[i] = map[string]interface{}{
			"id":                  fmt.Sprintf("chunk-%02d", i),
			"content_ltks":        "alpha",
			"content_with_weight": "alpha",
			"_score":              0.9,
		}
	}
	engine := &retrievalCountEngine{rows: rows}
	service := NewRetrievalService(engine, &dao.DocumentDAO{})
	top := 100
	threshold := 0.5
	vectorWeight := 1.0
	aggs := false
	rerankCandidatesCount := 64

	// Page 8 starts at offset 70 >= 64: no candidates, must be rejected.
	_, err := service.Retrieval(t.Context(), &RetrievalRequest{
		Question:               "alpha",
		TenantIDs:              []string{"tenant-1"},
		Page:                   8,
		PageSize:               10,
		KNNTopK:                &top,
		SimilarityThreshold:    &threshold,
		VectorSimilarityWeight: &vectorWeight,
		Aggs:                   &aggs,
		Filter:                 map[string]interface{}{"must_not": map[string]interface{}{"exists": "compile_kwd"}},
		RerankCandidatesCount:  &rerankCandidatesCount,
	})
	if err == nil {
		t.Fatal("Retrieval page 8 (offset 70 >= 64 candidates) must be rejected, got nil error")
	}
}

// TestRetrievalHugePageRejectedNoPanic guards against the overflow path an
// earlier multiplication-based bounds check had: a page so large that
// (page-1)*pageSize overflows. The division-based check must reject it cleanly
// instead of letting a negative offset reach the validIdx slice (which would
// panic).
func TestRetrievalHugePageRejectedNoPanic(t *testing.T) {
	oldQueryBuilder := globalQueryBuilder
	globalQueryBuilder = NewQueryBuilder()
	defer func() { globalQueryBuilder = oldQueryBuilder }()

	rows := make([]map[string]interface{}, 70)
	for i := range rows {
		rows[i] = map[string]interface{}{
			"id":                  fmt.Sprintf("chunk-%02d", i),
			"content_ltks":        "alpha",
			"content_with_weight": "alpha",
			"_score":              0.9,
		}
	}
	engine := &retrievalCountEngine{rows: rows}
	service := NewRetrievalService(engine, &dao.DocumentDAO{})
	top := 100
	threshold := 0.5
	vectorWeight := 1.0
	aggs := false
	rerankCandidatesCount := 64

	// (1<<62 - 1) * 10 would overflow a 64-bit int; the division-based check
	// must reject this before any slicing happens.
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("Retrieval panicked on a huge page: %v", r)
		}
	}()
	_, err := service.Retrieval(t.Context(), &RetrievalRequest{
		Question:               "alpha",
		TenantIDs:              []string{"tenant-1"},
		Page:                   1<<62 + 1,
		PageSize:               10,
		KNNTopK:                &top,
		SimilarityThreshold:    &threshold,
		VectorSimilarityWeight: &vectorWeight,
		Aggs:                   &aggs,
		Filter:                 map[string]interface{}{"must_not": map[string]interface{}{"exists": "compile_kwd"}},
		RerankCandidatesCount:  &rerankCandidatesCount,
	})
	if err == nil {
		t.Fatal("Retrieval with a huge page must be rejected, got nil error")
	}
}

func TestDiversifyDatasets(t *testing.T) {
	ids := []string{"a", "b", "c", "d"}
	fields := map[string]map[string]any{"a": {"kb_id": "x"}, "b": {"kb_id": "x"}, "c": {"kb_id": "y"}, "d": {"kb_id": "y"}}
	got := diversifyDatasets([]int{1, 0, 3, 2}, ids, fields)
	if !reflect.DeepEqual(got, []int{1, 3, 0, 2}) {
		t.Fatal(got)
	}
}

func TestEvidenceWordBoundaries(t *testing.T) {
	for _, tc := range []struct {
		text, term string
		want       int
	}{
		{"1234567", "123456", -1}, {"invoice 123456", "123456", 8},
		{"scarcity", "car", -1}, {"cars", "car", -1}, {"scarcity: car", "car", 10},
		{"中文car说明", "car", 6}, {"差旅报销制度", "报销", 6},
	} {
		if got := evidenceIndex(tc.text, tc.term); got != tc.want {
			t.Errorf("%q in %q: got %d, want %d", tc.term, tc.text, got, tc.want)
		}
	}
}

func TestEvidenceRank(t *testing.T) {
	terms := []string{"travel", "expenses"}
	heading, ok := evidenceRank("仓库管理中的盘点", []string{"仓库管理"}, map[string]any{"content_with_weight": "# 仓库管理\n## 第二节 盘点\n操作步骤"}, 0.4)
	mention, _ := evidenceRank("仓库管理中的盘点", []string{"仓库管理"}, map[string]any{"content_with_weight": "# 仓库管理\n## 附录\n参见盘点"}, 0.5)
	if !ok || heading <= mention {
		t.Fatal("matching section must precede passing mention")
	}
	rank := func(body, title string, score float64) (float64, bool) {
		return evidenceRank("travel expenses", terms, map[string]any{"content_with_weight": body, "docnm_kwd": title}, score)
	}
	if _, ok := rank("history", "stock", 1); ok {
		t.Fatal("unrelated high-scoring row passed")
	}
	a, ok := rank("Travel expenses", "rules", 0.3)
	b, partial := rank("rates for expenses", "travel", 0.8)
	if !ok || !partial || a <= b {
		t.Fatal("exact phrase should precede partial body support")
	}
	// Query terms are analyzer tokens (stemmed). Matching them against the
	// analyzed passage fields keeps a term such as "compani" (company) from
	// discarding a passage whose raw text spells "Company".
	if _, ok := evidenceRank("company policy", []string{"compani"}, map[string]any{
		"content_with_weight": "The company handbook",
		"content_ltks":        "the compani handbook",
		"docnm_kwd":           "Rules",
		"title_tks":           "rule",
	}, 0.3); !ok {
		t.Fatal("stemmed term must match analyzed passage tokens")
	}
	if _, ok := evidenceRank("company policy", []string{"compani"}, map[string]any{
		"content_with_weight": "The company handbook",
		"docnm_kwd":           "Company Rules",
		"title_tks":           "compani rule",
	}, 0.3); !ok {
		t.Fatal("stemmed term must match analyzed title tokens")
	}
	// Infinity aliases content_ltks/title_tks to the raw strings, so raw text
	// matching (including CJK substrings) must keep working when the fields are
	// not tokenized.
	if _, ok := evidenceRank("差旅怎么报销", []string{"差旅"}, map[string]any{
		"content_with_weight": "差旅报销制度",
		"content_ltks":        "差旅报销制度",
		"docnm_kwd":           "制度",
		"title_tks":           "制度",
	}, 0.3); !ok {
		t.Fatal("raw analyzer fields must still match CJK substrings")
	}
}

func TestEvidenceRankEnglishStemmedRawText(t *testing.T) {
	// Infinity aliases content_ltks/title_tks to the raw columns. Stemmed
	// analyzer terms alone cannot match the raw passage; the unstemmed word
	// forms carried by the caller must keep this exact question eligible.
	chunk := map[string]any{
		"content_with_weight": "How do I update company policy?",
		"content_ltks":        "How do I update company policy?",
		"docnm_kwd":           "Company Rules",
		"title_tks":           "Company Rules",
	}
	rank, ok := evidenceRank("company policy", []string{"updat", "compani", "polici", "update", "company", "policy"}, chunk, 0.3)
	if !ok || rank <= 0.3+3 {
		t.Fatalf("exact English question must stay eligible, got %v %v", rank, ok)
	}
	unsupported, ok := evidenceRank("company policy", []string{"compani", "polici"}, map[string]any{
		"content_with_weight": "The company handbook",
		"content_ltks":        "The company handbook",
		"docnm_kwd":           "Rules",
		"title_tks":           "Rules",
	}, 0.9)
	if ok || unsupported != 0.9 {
		t.Fatalf("stemmed-only terms must not boost a raw passage: %v %v", unsupported, ok)
	}
}

type infinityEvidenceEngine struct{ retrievalCountEngine }

func (e *infinityEvidenceEngine) GetType() string { return string(engine.EngineInfinity) }

func TestRetrievalEvidenceRanking(t *testing.T) {
	newRetrievalTestDB(t, "doc-1")
	oldQueryBuilder := globalQueryBuilder
	globalQueryBuilder = NewQueryBuilder()
	defer func() { globalQueryBuilder = oldQueryBuilder }()

	for _, tc := range []struct{ question, expanded, body, tokens string }{
		{"company policy", "", "How do I update company policy?", "how do i updat compani polici"},
		{"123456", "", "invoice 123456", "invoice 123456"},
		{"123456", "123456,123456", "invoice 123456", "invoice 123456"},
		{"差旅报销", "", "公司差旅报销制度", "公司 差旅 报销 制度"},
	} {
		searchQuery := tc.question
		if tc.expanded != "" {
			searchQuery = tc.expanded
		}
		for _, backend := range []string{"elasticsearch", "infinity"} {
			t.Run(backend+"/"+searchQuery, func(t *testing.T) {
				rows := []map[string]any{
					{"id": "semantic", "doc_id": "doc-1", "content_with_weight": "Vector neighbour", "content_ltks": "vector neighbour", "_score": 0.9},
					{"id": "exact", "doc_id": "doc-1", "content_with_weight": tc.body, "content_ltks": tc.tokens, "_score": 0.4},
				}
				var de engine.DocEngine = &retrievalCountEngine{rows: rows}
				if backend == "infinity" {
					rows[1]["content_ltks"] = tc.body
					de = &infinityEvidenceEngine{retrievalCountEngine{rows: rows}}
				}
				svc := NewRetrievalService(de, &dao.DocumentDAO{})
				threshold, weight, aggs := 0.0, 0.9, false
				pageSize := 2
				run := func(boost bool) []map[string]any {
					t.Helper()
					req := &RetrievalRequest{
						Question: searchQuery, TenantIDs: []string{"tenant-1"}, Page: 1, PageSize: pageSize,
						SimilarityThreshold: &threshold, VectorSimilarityWeight: &weight, Aggs: &aggs,
					}
					if boost {
						req.EvidenceQuery = tc.question
					}
					result, err := svc.Retrieval(t.Context(), req)
					if err != nil {
						t.Fatal(err)
					}
					return result.Chunks
				}
				before, after := run(false), run(true)
				if len(before) != 2 || len(after) != 2 || before[0]["chunk_id"] != "semantic" || after[0]["chunk_id"] != "exact" || after[1]["chunk_id"] != "semantic" {
					t.Fatalf("expected only a change in order: before=%v after=%v", before, after)
				}
				if before[0]["similarity"] != after[1]["similarity"] || before[1]["similarity"] != after[0]["similarity"] {
					t.Fatal("ranking changed reported similarities")
				}
				pageSize = 1
				if got := run(true); len(got) != 1 || got[0]["chunk_id"] != "exact" {
					t.Fatalf("expected exact match on first page: %v", got)
				}
				threshold = (before[0]["similarity"].(float64) + before[1]["similarity"].(float64)) / 2
				if got := run(true); len(got) != 1 || got[0]["chunk_id"] != "semantic" {
					t.Fatalf("boost bypassed threshold: %v", got)
				}
			})
		}
	}
}

func TestRetrievalByChildrenKeepingOrderPreservesEvidenceOrder(t *testing.T) {
	docEngine := &parentChunkScopeEngine{
		engineType: engine.EngineElasticsearch,
		parentChunk: map[string]interface{}{
			"id": "parent", "doc_id": "doc-a", "kb_id": "kb-1", "content_with_weight": "parent text",
		},
	}
	chunks := []map[string]interface{}{
		{"chunk_id": "child", "mom_id": "parent", "doc_id": "doc-a", "kb_id": "kb-1", "similarity": 0.4, "term_similarity": 0.4, "vector_similarity": 0.4},
		{"chunk_id": "plain", "doc_id": "doc-b", "kb_id": "kb-1", "content_with_weight": "plain text", "similarity": 0.9},
	}
	got := RetrievalByChildrenKeepingOrder(chunks, []string{"tenant-1"}, docEngine, t.Context())
	if len(got) != 2 || got[0]["chunk_id"] != "parent" || got[1]["chunk_id"] != "plain" {
		t.Fatalf("ordered result = %#v, want parent then plain", got)
	}
	sorted := RetrievalByChildren(chunks, []string{"tenant-1"}, docEngine, t.Context())
	if len(sorted) != 2 || sorted[0]["chunk_id"] != "plain" || sorted[1]["chunk_id"] != "parent" {
		t.Fatalf("similarity-sorted result = %#v, want plain then parent", sorted)
	}
}

func TestImageDescriptionRetrieval(t *testing.T) {
	parent := map[string]any{"id": "p", "doc_id": "d", "kb_id": "kb", "content_with_weight": "Original text"}
	entity.SetChunkImageRefs(parent, []entity.ChunkImageRef{{ImageID: "kb-A"}, {ImageID: "kb-B"}})
	parent["chunk_order_int"] = common.ParentChunkOrderBase
	parent["available_int"] = 0
	eng := &parentChunkScopeEngine{engineType: engine.EngineInfinity, parentChunk: parent}
	hit := func(id, text string, score float64) map[string]any {
		return map[string]any{"mom_id": "p", "doc_id": "d", "kb_id": "kb", "source_image_id": id, "content_with_weight": text, "similarity": score}
	}
	got := RetrievalByChildren([]map[string]any{hit("kb-B", "ERR_10086", 0.95), hit("kb-B", "ERR_10086", 0.9), hit("kb-foreign", "unrelated", 0.96), hit("kb-A", "ERR_200", 0.8), hit("", "body", 0.6)}, []string{"tenant"}, eng, t.Context())
	if len(got) != 1 || got[0]["content_with_weight"] != "Original text" || !reflect.DeepEqual(got[0]["matched_image_descriptions"], []string{"ERR_10086", "ERR_200"}) {
		t.Fatalf("wrong evidence %v", got)
	}
	refs := entity.DecodeChunkImageRefs(got[0])
	if len(refs) != 2 || refs[0].MatchRank != 2 || refs[1].MatchRank != 1 {
		t.Fatalf("image order/rank: %v", refs)
	}
}

func TestImageDescriptionPagination(t *testing.T) {
	owner := map[string]any{"id": "p", "doc_id": "doc-1", "kb_id": "kb", "available_int": 0}
	entity.SetChunkImageRefs(owner, []entity.ChunkImageRef{{ImageID: "kb-A"}})
	result := &RetrievalSearchResult{
		IDs: []string{"child", "text"},
		Chunks: []map[string]interface{}{
			{"id": "child", "_id": "child", "_index": "ragflow_kb", "q_4_vec": []float64{0, 1, 0, 0}},
			{"id": "text", "_id": "text", "_index": "ragflow_kb", "q_4_vec": []float64{1, 0, 0, 0}},
		},
		Field: map[string]map[string]interface{}{
			"child": {"id": "child", "doc_id": "doc-1", "kb_id": "kb", "mom_id": "p", "extra": map[string]any{"source_image_id": "kb-A"}, "content_with_weight": "chart"},
			"text":  {"id": "text", "doc_id": "doc-1", "kb_id": "kb", "content_with_weight": "chart"},
		},
		IndexNames: []string{"idx"},
	}
	service := &RetrievalService{docEngine: &parentChunkScopeEngine{parentChunk: owner}}
	if err := service.filterImageDescriptionsBeforeScoring(t.Context(), result); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(result.IDs, []string{"text"}) {
		t.Fatalf("filtered ids = %v, want [text]", result.IDs)
	}
	if len(result.Chunks) != 1 || result.Chunks[0]["_id"] != "text" || result.Chunks[0]["_index"] != "ragflow_kb" || !reflect.DeepEqual(result.Chunks[0]["q_4_vec"], []float64{1, 0, 0, 0}) {
		t.Fatalf("raw chunk fields were lost: %#v", result.Chunks)
	}
}

func TestImageDescriptionVisibleOwner(t *testing.T) {
	parent := map[string]any{"id": "p", "doc_id": "d", "kb_id": "kb", "content_with_weight": "original", "available_int": 1, "doc_type_kwd": "table", "img_id": "kb-preview"}
	refs := []entity.ChunkImageRef{{ImageID: "kb-A"}}
	entity.SetChunkImageRefs(parent, refs)
	eng := &parentChunkScopeEngine{engineType: engine.EngineInfinity, parentChunk: parent}
	hit := map[string]any{"mom_id": "p", "doc_id": "d", "kb_id": "kb", "source_image_id": "kb-A", "content_with_weight": "ERR_10086", "similarity": 0.9, "vector": []float64{1, 0, 0, 0}}
	body := map[string]any{"chunk_id": "p", "doc_id": "d", "kb_id": "kb", "content_with_weight": "original", "image_id": "kb-preview", "doc_type_kwd": "table", "image_refs": refs, "similarity": 0.6}
	for _, rows := range [][]map[string]any{{hit}, {hit, body}, {body, hit}} {
		got := RetrievalByChildren(rows, []string{"tenant"}, eng, t.Context())
		if len(got) != 1 || got[0]["image_id"] != "kb-preview" || got[0]["doc_type_kwd"] != "table" || !reflect.DeepEqual(got[0]["matched_image_descriptions"], []string{"ERR_10086"}) {
			t.Errorf("missing or duplicate owner: %d", len(got))
			continue
		}
		if !reflect.DeepEqual(got[0]["vector"], hit["vector"]) || got[0]["similarity"] != 0.9 {
			t.Error("lost winning vector or score")
		}
	}
	qHit := maps.Clone(hit)
	delete(qHit, "vector")
	qHit["q_4_vec"] = []float64{1, 0, 0, 0}
	got := RetrievalByChildren([]map[string]any{qHit, body}, []string{"tenant"}, eng, t.Context())
	if len(got) != 1 || !reflect.DeepEqual(got[0]["vector"], qHit["q_4_vec"]) {
		t.Fatalf("lost vector column from image description: %v", got)
	}
	plain := map[string]any{"chunk_id": "plain", "similarity": 0.99}
	stale := maps.Clone(hit)
	stale["source_image_id"] = "kb-removed"
	for _, tc := range []struct {
		rows  []map[string]any
		first string
	}{
		{[]map[string]any{hit, plain, body}, "p"},
		{[]map[string]any{body, plain, hit}, "p"},
		{[]map[string]any{stale, plain, hit, body}, "plain"},
	} {
		got := RetrievalByChildrenKeepingOrder(tc.rows, []string{"tenant"}, eng, t.Context())
		if len(got) != 2 || got[0]["chunk_id"] != tc.first || got[0]["chunk_id"] == got[1]["chunk_id"] {
			t.Fatalf("wrong order: %v", got)
		}
	}
	if body["similarity"] != 0.6 || body["matched_image_descriptions"] != nil {
		t.Error("retrieval mutated original hit")
	}
	weak := maps.Clone(hit)
	weak["source_image_id"], weak["similarity"], weak["vector"] = "kb-B", 0.3, []float64{0, 1}
	body["image_refs"] = append(refs, entity.ChunkImageRef{ImageID: "kb-B"})
	got = RetrievalByChildrenKeepingOrder([]map[string]any{weak, plain, hit, body}, []string{"tenant"}, eng, t.Context())
	if len(got) != 2 || got[0]["chunk_id"] != "p" || got[0]["similarity"] != 0.9 || !reflect.DeepEqual(got[0]["vector"], hit["vector"]) {
		t.Fatalf("wrong winning evidence: %v", got)
	}
	orphan := maps.Clone(hit)
	delete(orphan, "mom_id")
	if len(RetrievalByChildren([]map[string]any{orphan}, []string{"tenant"}, eng, t.Context())) != 0 {
		t.Error("returned orphan description")
	}
	parent["available_int"] = 0
	if len(RetrievalByChildren([]map[string]any{hit}, []string{"tenant"}, eng, t.Context())) != 0 {
		t.Error("description exposed disabled passage")
	}
}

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

package component

import (
	"context"
	"math"
	"testing"

	"ragflow/internal/ingestion/component/schema"
)

func chunkWithPrecomputedVec(id, text, model, provText string, vec []float64) schema.ChunkDoc {
	m := map[string]any{
		"id":      id,
		"text":    text,
		"q_4_vec": vec,
	}
	if model != "" {
		m[schema.PrecomputedVectorModelKey] = model
	}
	if provText != "" {
		m[schema.PrecomputedVectorTextKey] = provText
	}
	doc, _ := schema.ChunkDocFromMap(m)
	return doc
}

func TestEmbedChunks_ReusesPrecomputedCompilerVectorAndPreservesTitleWeight(t *testing.T) {
	comp, stub := withStubEmbedder(t, 4)
	comp.param.Fields = []string{"text"}
	comp.param.FilenameEmbdWeight = 0.2

	store := newMemCacheStore()
	precomputed := []float64{10, 20, 30, 40}
	chunks := []schema.ChunkDoc{
		chunkWithPrecomputedVec("compiled-1", "compiled wiki section", "embd-test", "compiled wiki section", precomputed),
	}

	out, _, err := comp.embedChunks(context.Background(), "tenant", "kb", false, "guide.pdf", chunks, store)
	if err != nil {
		t.Fatalf("embedChunks: %v", err)
	}
	// Only the document title should be sent to Encode; the chunk body must be reused.
	if got := stub.calls.Load(); got != 1 {
		t.Fatalf("expected exactly 1 embedder call (title only), got %d", got)
	}
	if len(stub.callInputs) != 1 || len(stub.callInputs[0]) != 1 || stub.callInputs[0][0] != "guide.pdf" {
		t.Fatalf("unexpected embedder inputs: %#v", stub.callInputs)
	}
	// Verify filename weighting was still applied on top of the reused content vector.
	titleRes, err := stub.Encode(context.Background(), []string{"guide.pdf"})
	if err != nil {
		t.Fatalf("encode title reference: %v", err)
	}
	wantMerged, err := mergeEmbeddingVectors(titleRes[0].Vector, precomputed, 0.2)
	if err != nil {
		t.Fatalf("merge reference: %v", err)
	}
	gotVec := vecOf(t, out[0], "q_4_vec")
	for i := range wantMerged {
		if math.Abs(gotVec[i]-wantMerged[i]) > 1e-9 {
			t.Fatalf("vec[%d] = %v, want %v", i, gotVec[i], wantMerged[i])
		}
	}
	// Backfill must also store the content vector into chunkcache for future resumes.
	if store.countEmbKeys() != 1 {
		t.Fatalf("expected 1 backfilled cache entry, got %d", store.countEmbKeys())
	}

	// Exporting must strip transient provenance keys so they never reach storage engines.
	rows, err := exportAndClearTokenizerChunks(out, []string{"embedding"}, comp.param.Fields, "kb")
	if err != nil {
		t.Fatalf("exportAndClearTokenizerChunks: %v", err)
	}
	if _, exists := rows[0][schema.PrecomputedVectorModelKey]; exists {
		t.Fatalf("provenance key %s leaked into exported chunk", schema.PrecomputedVectorModelKey)
	}
	if _, exists := rows[0][schema.PrecomputedVectorTextKey]; exists {
		t.Fatalf("provenance key %s leaked into exported chunk", schema.PrecomputedVectorTextKey)
	}
}

func TestEmbedChunks_PrecomputedVectorProvenanceFailsClosed(t *testing.T) {
	tests := []struct {
		name   string
		fields []string
		chunk  func() schema.ChunkDoc
	}{
		{
			name:   "model mismatch",
			fields: []string{"text"},
			chunk: func() schema.ChunkDoc {
				return chunkWithPrecomputedVec("c1", "same text", "other-model", "same text", []float64{9, 9, 9, 9})
			},
		},
		{
			name:   "text mismatch",
			fields: []string{"text"},
			chunk: func() schema.ChunkDoc {
				return chunkWithPrecomputedVec("c2", "updated text", "embd-test", "original text", []float64{9, 9, 9, 9})
			},
		},
		{
			name:   "missing provenance",
			fields: []string{"text"},
			chunk: func() schema.ChunkDoc {
				return chunkWithPrecomputedVec("c3", "bare vector", "", "", []float64{9, 9, 9, 9})
			},
		},
		{
			name:   "additional configured fields change embedding text",
			fields: []string{"text", "keywords"},
			chunk: func() schema.ChunkDoc {
				doc := chunkWithPrecomputedVec("c4", "body text", "embd-test", "body text", []float64{9, 9, 9, 9})
				doc.Keywords = []string{"extra-kw"}
				return doc
			},
		},
		{
			name:   "dimension mismatch against title vector falls back to fresh encode",
			fields: []string{"text"},
			chunk: func() schema.ChunkDoc {
				m := map[string]any{
					"id":                             "c5",
					"text":                           "dim mismatch",
					"q_2_vec":                        []float64{9, 9},
					schema.PrecomputedVectorModelKey: "embd-test",
					schema.PrecomputedVectorTextKey:  "dim mismatch",
				}
				doc, _ := schema.ChunkDocFromMap(m)
				return doc
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			comp, stub := withStubEmbedder(t, 4)
			comp.param.Fields = tc.fields
			comp.param.FilenameEmbdWeight = 0.1

			out, _, err := comp.embedChunks(context.Background(), "tenant", "kb", false, "doc.pdf", []schema.ChunkDoc{tc.chunk()}, nil)
			if err != nil {
				t.Fatalf("embedChunks: %v", err)
			}
			// Expect both title encode and content encode.
			if got := stub.calls.Load(); got != 2 {
				t.Fatalf("expected 2 embedder calls (title + content fallback), got %d", got)
			}
			gotVec := vecOf(t, out[0], "q_4_vec")
			if len(gotVec) != 4 {
				t.Fatalf("expected 4-dim vector after fallback encode, got len=%d", len(gotVec))
			}
		})
	}
}

func TestExportAndClearTokenizerChunksStripsProvenanceWithoutEmbedding(t *testing.T) {
	doc := chunkWithPrecomputedVec("c6", "full text only", "embd-test", "full text only", []float64{1, 2, 3, 4})
	doc.ContentLtks = "full text only"
	doc.ContentSmLtks = "full text only"

	rows, err := exportAndClearTokenizerChunks([]schema.ChunkDoc{doc}, []string{"full_text"}, []string{"text"}, "kb")
	if err != nil {
		t.Fatalf("exportAndClearTokenizerChunks: %v", err)
	}
	if _, exists := rows[0][schema.PrecomputedVectorModelKey]; exists {
		t.Fatalf("provenance key %s leaked in full_text-only mode", schema.PrecomputedVectorModelKey)
	}
	if _, exists := rows[0][schema.PrecomputedVectorTextKey]; exists {
		t.Fatalf("provenance key %s leaked in full_text-only mode", schema.PrecomputedVectorTextKey)
	}
}

func TestEmbedChunks_RejectsPrecomputedVectorForModelGroupRef(t *testing.T) {
	groupRef := "gp-embed-group-1"
	comp, stub := withStubEmbedderEmbdID(t, 4, &groupRef)
	comp.param.Fields = []string{"text"}
	comp.param.FilenameEmbdWeight = 0.1

	doc := chunkWithPrecomputedVec("c-group", "same text", groupRef, "same text", []float64{9, 9, 9, 9})
	if _, _, err := comp.embedChunks(context.Background(), "tenant", "kb", false, "doc.pdf", []schema.ChunkDoc{doc}, nil); err != nil {
		t.Fatalf("embedChunks: %v", err)
	}
	// Group failover references do not pin a single embedding member, so
	// Tokenizer must still call Encode for both title and chunk content.
	if got := stub.calls.Load(); got != 2 {
		t.Fatalf("expected 2 embedder calls (title + content fallback) for gp- ref, got %d", got)
	}
}

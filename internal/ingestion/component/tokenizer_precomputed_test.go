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
	"slices"
	"strconv"
	"testing"

	"github.com/alicebob/miniredis/v2"

	"ragflow/internal/common"
	"ragflow/internal/engine/kvrocks"
	"ragflow/internal/ingestion/chunkcache"
	"ragflow/internal/ingestion/component/schema"
	"ragflow/internal/server/config"
)

func chunkWithPrecomputedVec(id, text, model, provText string, vec []float64) schema.ChunkDoc {
	m := map[string]any{
		"id":                              id,
		"text":                            text,
		common.VectorColumnName(len(vec)): vec,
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

func assertVectorClose(t *testing.T, got, want []float64, tol float64) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("vector len = %d, want %d (got=%v want=%v)", len(got), len(want), got, want)
	}
	for i := range want {
		if math.Abs(got[i]-want[i]) > tol {
			t.Fatalf("vec[%d] = %v, want %v", i, got[i], want[i])
		}
	}
}

func vectorColumnNames(row map[string]any) []string {
	var cols []string
	for k := range row {
		if common.IsVectorColumn(k) {
			cols = append(cols, k)
		}
	}
	slices.Sort(cols)
	return cols
}

func assertNoProvenanceKeys(t *testing.T, row map[string]any) {
	t.Helper()
	if _, exists := row[schema.PrecomputedVectorModelKey]; exists {
		t.Fatalf("provenance key %s leaked into exported chunk", schema.PrecomputedVectorModelKey)
	}
	if _, exists := row[schema.PrecomputedVectorTextKey]; exists {
		t.Fatalf("provenance key %s leaked into exported chunk", schema.PrecomputedVectorTextKey)
	}
}

func newTestIndexEmbeddings(t *testing.T) (context.Context, *IndexEmbeddings, *miniredis.Miniredis) {
	t.Helper()
	store := miniredis.RunT(t)
	port, err := strconv.Atoi(store.Port())
	if err != nil {
		t.Fatalf("parse miniredis port: %v", err)
	}
	client, err := kvrocks.Dial(t.Context(), config.KvrocksConfig{Host: store.Host(), Port: port})
	if err != nil {
		t.Fatalf("dial miniredis: %v", err)
	}
	t.Cleanup(func() { _ = client.GetClient().Close() })
	ctx, refs := WithIndexEmbeddings(t.Context(), client)
	return ctx, refs, store
}

func assertKVEmbeddingClose(t *testing.T, kv *miniredis.Miniredis, key string, want []float64) {
	t.Helper()
	raw, err := kv.Get(key)
	if err != nil {
		t.Fatalf("kv.Get(%s): %v", key, err)
	}
	cachedVec, err := decodeEmbedding(raw, len(want))
	if err != nil {
		t.Fatalf("decodeEmbedding: %v", err)
	}
	assertVectorClose(t, cachedVec, want, 1e-9)
}

func assertDeferredRowsClean(t *testing.T, rows []map[string]any) {
	t.Helper()
	for i, row := range rows {
		assertNoProvenanceKeys(t, row)
		if cols := vectorColumnNames(row); len(cols) != 0 {
			t.Fatalf("deferred row[%d] retained vector columns %v before LoadBatch", i, cols)
		}
	}
}

func weightedReferenceVector(t *testing.T, stub *stubEmbedder, title string, body []float64, weight float64) []float64 {
	t.Helper()
	titleRes, err := stub.Encode(t.Context(), []string{title})
	if err != nil {
		t.Fatalf("encode title reference: %v", err)
	}
	want, err := mergeEmbeddingVectors(titleRes[0].Vector, body, weight)
	if err != nil {
		t.Fatalf("merge reference: %v", err)
	}
	return want
}

func exportAndAssertSingleVectorColumn(t *testing.T, chunks []schema.ChunkDoc, fields []string, wantCol string) map[string]any {
	t.Helper()
	rows, err := exportAndClearTokenizerChunks(chunks, []string{"embedding"}, fields, "kb", nil)
	if err != nil {
		t.Fatalf("exportAndClearTokenizerChunks: %v", err)
	}
	assertNoProvenanceKeys(t, rows[0])
	if cols := vectorColumnNames(rows[0]); !slices.Equal(cols, []string{wantCol}) {
		t.Fatalf("exported vector columns = %v, want only [%s]", cols, wantCol)
	}
	return rows[0]
}

func TestEmbedChunks_ReusesPrecomputedCompilerVectorInline(t *testing.T) {
	comp, stub := withStubEmbedder(t, 4)
	comp.param.Fields = []string{"text"}
	comp.param.FilenameEmbdWeight = 0.2

	store := newMemCacheStore()
	precomputed := []float64{10, 20, 30, 40}
	chunks := []schema.ChunkDoc{
		chunkWithPrecomputedVec("compiled-1", "compiled wiki section", "embd-test", "compiled wiki section", precomputed),
	}

	out, _, err := comp.embedChunks(t.Context(), "tenant", "kb", false, "guide.pdf", chunks, store)
	if err != nil {
		t.Fatalf("embedChunks: %v", err)
	}
	if got := stub.calls.Load(); got != 1 {
		t.Fatalf("expected exactly 1 embedder call (title only), got %d", got)
	}
	if len(stub.callInputs) != 1 || !slices.Equal(stub.callInputs[0], []string{"guide.pdf"}) {
		t.Fatalf("unexpected embedder inputs: %#v", stub.callInputs)
	}

	titleRes, err := stub.Encode(t.Context(), []string{"guide.pdf"})
	if err != nil {
		t.Fatalf("encode title reference: %v", err)
	}
	wantMerged, err := mergeEmbeddingVectors(titleRes[0].Vector, precomputed, 0.2)
	if err != nil {
		t.Fatalf("merge reference: %v", err)
	}
	assertVectorClose(t, vecOf(t, out[0], "q_4_vec"), wantMerged, 1e-9)

	// chunkcache must store the unweighted body vector for future runs.
	cachedRaw, err := store.Get(t.Context(), chunkcache.Key("emb:v2", "embd-test", "compiled-1", "compiled wiki section"))
	if err != nil || cachedRaw == "" {
		t.Fatalf("expected backfilled emb:v2 cache value, got raw=%q err=%v", cachedRaw, err)
	}
	cachedVec, err := decodeEmbedding(cachedRaw, 4)
	if err != nil {
		t.Fatalf("decodeEmbedding: %v", err)
	}
	assertVectorClose(t, cachedVec, precomputed, 1e-9)
	exportAndAssertSingleVectorColumn(t, out, comp.param.Fields, "q_4_vec")
}

func TestEmbedChunks_ReusesPrecomputedCompilerVectorDeferred(t *testing.T) {
	comp, stub := withStubEmbedder(t, 4)
	comp.param.Fields = []string{"text"}
	comp.param.FilenameEmbdWeight = 0.25

	ctx, refs, kv := newTestIndexEmbeddings(t)
	precomputed := []float64{12, 24, 36, 48}
	chunks := []schema.ChunkDoc{
		chunkWithPrecomputedVec("compiled-def", "compiled wiki section", "embd-test", "compiled wiki section", precomputed),
		{ID: "fresh-def", Text: "fresh chunk body"},
	}

	out, _, err := comp.embedChunks(ctx, "tenant", "kb", false, "guide.pdf", chunks, nil)
	if err != nil {
		t.Fatalf("embedChunks: %v", err)
	}
	// Only the document title and the non-precomputed chunk should hit Encode.
	if len(stub.callInputs) != 2 ||
		!slices.Equal(stub.callInputs[0], []string{"guide.pdf"}) ||
		!slices.Equal(stub.callInputs[1], []string{"fresh chunk body"}) {
		t.Fatalf("unexpected embedder inputs: %#v", stub.callInputs)
	}

	// Verify chunkcache (kvrocks) stores the unweighted body vector.
	key := chunkcache.Key("emb:v2", "embd-test", "compiled-def", "compiled wiki section")
	assertKVEmbeddingClose(t, kv, key, precomputed)

	// Exported rows must not retain vector slices or provenance before LoadBatch.
	rows, err := exportAndClearTokenizerChunks(out, []string{"embedding"}, comp.param.Fields, "kb", refs)
	if err != nil {
		t.Fatalf("exportAndClearTokenizerChunks: %v", err)
	}
	assertDeferredRowsClean(t, rows)

	// LoadBatch must apply title weighting exactly once (even across retries).
	wantWeighted := weightedReferenceVector(t, stub, "guide.pdf", precomputed, 0.25)
	for attempt := 0; attempt < 2; attempt++ {
		batch, err := refs.LoadBatch(ctx, 0, rows)
		if err != nil {
			t.Fatalf("LoadBatch attempt %d: %v", attempt, err)
		}
		if cols := vectorColumnNames(batch[0]); !slices.Equal(cols, []string{"q_4_vec"}) {
			t.Fatalf("batch[0] vector columns = %v, want [q_4_vec]", cols)
		}
		gotVec, _ := batch[0]["q_4_vec"].([]float64)
		assertVectorClose(t, gotVec, wantWeighted, 1e-9)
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
				return chunkWithPrecomputedVec("c5", "dim mismatch", "embd-test", "dim mismatch", []float64{9, 9})
			},
		},
	}

	for _, tc := range tests {
		t.Run("inline/"+tc.name, func(t *testing.T) {
			comp, stub := withStubEmbedder(t, 4)
			comp.param.Fields = tc.fields
			comp.param.FilenameEmbdWeight = 0.1

			out, _, err := comp.embedChunks(t.Context(), "tenant", "kb", false, "doc.pdf", []schema.ChunkDoc{tc.chunk()}, nil)
			if err != nil {
				t.Fatalf("embedChunks: %v", err)
			}
			if got := stub.calls.Load(); got != 2 {
				t.Fatalf("expected 2 embedder calls (title + content fallback), got %d", got)
			}
			row := exportAndAssertSingleVectorColumn(t, out, comp.param.Fields, "q_4_vec")
			gotVec, ok := row["q_4_vec"].([]float64)
			if !ok {
				t.Fatalf("exported q_4_vec type = %T, want []float64", row["q_4_vec"])
			}
			assertVectorClose(t, gotVec, []float64{1, 0, 0, 0}, 1e-9)
		})
	}
}

func TestEmbedChunks_DimensionMismatchDeferredExportsSingleVectorColumn(t *testing.T) {
	comp, stub := withStubEmbedder(t, 4)
	comp.param.Fields = []string{"text"}
	comp.param.FilenameEmbdWeight = 0.2

	ctx, refs, kv := newTestIndexEmbeddings(t)
	chunks := []schema.ChunkDoc{
		chunkWithPrecomputedVec("c-dim-def", "dim mismatch deferred", "embd-test", "dim mismatch deferred", []float64{9, 9}),
	}

	out, _, err := comp.embedChunks(ctx, "tenant", "kb", false, "doc.pdf", chunks, nil)
	if err != nil {
		t.Fatalf("embedChunks: %v", err)
	}
	if len(stub.callInputs) != 2 ||
		!slices.Equal(stub.callInputs[0], []string{"doc.pdf"}) ||
		!slices.Equal(stub.callInputs[1], []string{"dim mismatch deferred"}) {
		t.Fatalf("unexpected embedder inputs: %#v", stub.callInputs)
	}

	// Verify kvrocks holds the freshly encoded unweighted 4-dim body vector.
	key := chunkcache.Key("emb:v2", "embd-test", "c-dim-def", "dim mismatch deferred")
	bodyRes, err := stub.Encode(t.Context(), []string{"dim mismatch deferred"})
	if err != nil {
		t.Fatalf("encode body reference: %v", err)
	}
	assertKVEmbeddingClose(t, kv, key, bodyRes[0].Vector)

	rows, err := exportAndClearTokenizerChunks(out, []string{"embedding"}, comp.param.Fields, "kb", refs)
	if err != nil {
		t.Fatalf("exportAndClearTokenizerChunks: %v", err)
	}
	assertDeferredRowsClean(t, rows)

	batch, err := refs.LoadBatch(ctx, 0, rows)
	if err != nil {
		t.Fatalf("LoadBatch: %v", err)
	}
	if cols := vectorColumnNames(batch[0]); !slices.Equal(cols, []string{"q_4_vec"}) {
		t.Fatalf("deferred LoadBatch vector columns = %v, want only [q_4_vec]", cols)
	}
	wantWeighted := weightedReferenceVector(t, stub, "doc.pdf", bodyRes[0].Vector, 0.2)
	gotVec, _ := batch[0]["q_4_vec"].([]float64)
	assertVectorClose(t, gotVec, wantWeighted, 1e-9)
}

func TestExportAndClearTokenizerChunksStripsProvenanceWithoutEmbedding(t *testing.T) {
	doc := chunkWithPrecomputedVec("c6", "full text only", "embd-test", "full text only", []float64{1, 2, 3, 4})
	doc.ContentLtks = "full text only"
	doc.ContentSmLtks = "full text only"

	rows, err := exportAndClearTokenizerChunks([]schema.ChunkDoc{doc}, []string{"full_text"}, []string{"text"}, "kb", nil)
	if err != nil {
		t.Fatalf("exportAndClearTokenizerChunks: %v", err)
	}
	assertNoProvenanceKeys(t, rows[0])
}

func TestEmbedChunks_ReusesInProcessFloat32FieldVector(t *testing.T) {
	comp, stub := withStubEmbedder(t, 4)
	comp.param.Fields = []string{"text"}
	comp.param.FilenameEmbdWeight = 0.0

	// KnowledgeCompiler attaches []float32 directly via ChunkDoc.SetField.
	doc := schema.ChunkDoc{ID: "compiled-f32", Text: "compiled wiki section"}
	doc.SetField("q_4_vec", []float32{1, 2, 3, 4})
	doc.SetField(schema.PrecomputedVectorModelKey, "embd-test")
	doc.SetField(schema.PrecomputedVectorTextKey, "compiled wiki section")

	out, _, err := comp.embedChunks(t.Context(), "tenant", "kb", false, "guide.pdf", []schema.ChunkDoc{doc}, nil)
	if err != nil {
		t.Fatalf("embedChunks: %v", err)
	}
	if got := stub.calls.Load(); got != 0 {
		t.Fatalf("expected 0 embedder calls when FilenameEmbdWeight is 0 and vector is reused, got %d", got)
	}
	assertVectorClose(t, vecOf(t, out[0], "q_4_vec"), []float64{1, 2, 3, 4}, 1e-6)
}

func TestEmbedChunks_RejectsPrecomputedVectorForModelGroupRef(t *testing.T) {
	groupRef := "gp-embed-group-1"
	comp, stub := withStubEmbedderEmbdID(t, 4, &groupRef)
	comp.param.Fields = []string{"text"}
	comp.param.FilenameEmbdWeight = 0.1

	doc := chunkWithPrecomputedVec("c-group", "same text", groupRef, "same text", []float64{9, 9, 9, 9})
	if _, _, err := comp.embedChunks(t.Context(), "tenant", "kb", false, "doc.pdf", []schema.ChunkDoc{doc}, nil); err != nil {
		t.Fatalf("embedChunks: %v", err)
	}
	if got := stub.calls.Load(); got != 2 {
		t.Fatalf("expected 2 embedder calls (title + content fallback) for gp- ref, got %d", got)
	}
}

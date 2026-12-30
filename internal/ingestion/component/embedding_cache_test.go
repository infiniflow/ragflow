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

	"ragflow/internal/ingestion/chunkcache"
	"ragflow/internal/ingestion/component/schema"
)

// The model's input limit can change after a batch reports its token usage.
type calibratedTrimmer struct{ *stubEmbedder }

func (e calibratedTrimmer) Trim(text string) (string, int) {
	if e.calls.Load() > 0 {
		return text[:1], 1
	}
	return text, len(text)
}

func TestEmbedChunksSkipsProgressWhenNoTextIsEligible(t *testing.T) {
	comp, model := withStubEmbedder(t, 2)
	var details []detailObservation
	var fractions []fractionObservation
	ctx := boundDetailContext(t, "Tokenizer", &fractions, &details)
	chunks := []schema.ChunkDoc{{Text: "<table></table>"}, {Text: " "}}
	if _, _, err := comp.embedChunks(ctx, "tenant", "kb", false, "doc.md", chunks, nil); err != nil {
		t.Fatal(err)
	}
	if len(details) != 0 || len(fractions) != 0 || len(model.callInputs) != 0 {
		t.Fatalf("unexpected embedding work: details=%v fractions=%v requests=%v", details, fractions, model.callInputs)
	}
}

func TestEmbedChunksUsesCurrentLimitForEachWindow(t *testing.T) {
	t.Setenv("TOKENIZER_EMBEDDING_BATCH_SIZE", "16")
	comp, model := withStubEmbedder(t, 2)
	comp.resolver = func(context.Context, string, string) (Embedder, string, error) {
		return calibratedTrimmer{model}, "model", nil
	}
	chunks := make([]schema.ChunkDoc, 33)
	for i := range chunks {
		chunks[i].Text = "body"
	}
	if _, _, err := comp.embedChunks(t.Context(), "tenant", "kb", false, "", chunks, nil); err != nil {
		t.Fatal(err)
	}
	if got := model.callInputs[len(model.callInputs)-1]; !slices.Equal(got, []string{"b"}) {
		t.Fatalf("last request used a stale model limit: %v", got)
	}
}

func TestEmbeddingCachePacksMissesAcrossProbeWindows(t *testing.T) {
	t.Setenv("TOKENIZER_EMBEDDING_BATCH_SIZE", "3")
	comp, model := withStubEmbedder(t, 2)
	cache := newMemCacheStore()
	cached := string(encodeEmbedding([]float64{1, 2}))
	chunks := make([]schema.ChunkDoc, 36)
	for i := range chunks {
		text := strconv.Itoa(i)
		chunks[i] = schema.ChunkDoc{ID: text, Text: text}
		if i != 0 && i != 31 && i != 32 && i != 35 {
			chunkcache.Set(t.Context(), cache, chunkcache.Key("emb:v2", "embd-test", text, text), cached)
		}
	}
	out, _, err := comp.embedChunks(t.Context(), "tenant", "kb", false, "", chunks, cache)
	if err != nil {
		t.Fatal(err)
	}
	if len(model.callInputs) != 2 || !slices.Equal(model.callInputs[0], []string{"0", "31", "32"}) || !slices.Equal(model.callInputs[1], []string{"35"}) {
		t.Fatalf("model batches %v", model.callInputs)
	}
	for i, ck := range out {
		if len(vecOf(t, ck, "q_2_vec")) != 2 {
			t.Fatalf("missing vector on chunk %d", i)
		}
	}
}

func TestEmbeddingCacheRepairsWrongDimensionInline(t *testing.T) {
	comp, model := withStubEmbedder(t, 2)
	cache := newMemCacheStore()
	key := chunkcache.Key("emb:v2", "embd-test", "a", "body")
	chunkcache.Set(t.Context(), cache, key, string(encodeEmbedding([]float64{1})))
	for range 2 {
		chunks := []schema.ChunkDoc{{ID: "a", Text: "body"}}
		out, _, err := comp.embedChunks(t.Context(), "tenant", "kb", false, "doc.md", chunks, cache)
		if err != nil {
			t.Fatal(err)
		}
		if len(vecOf(t, out[0], "q_2_vec")) != 2 {
			t.Fatal("missing repaired vector")
		}
	}
	if len(model.callInputs) != 3 || !slices.Equal(model.callInputs[1], []string{"body"}) {
		t.Fatalf("want two title calls and one body repair, got %v", model.callInputs)
	}
}

func TestEmbeddingCachePreservesFloat64(t *testing.T) {
	want := []float64{math.Pi, math.Copysign(0, -1), math.SmallestNonzeroFloat64, -0.005}
	data := encodeEmbedding(want)
	if len(data) != 8+8*len(want) {
		t.Fatalf("encoded length %d", len(data))
	}
	got, err := decodeEmbedding(string(data), len(want))
	if err != nil || len(got) != len(want) {
		t.Fatalf("decode %v: %v", got, err)
	}
	for i, v := range got {
		if math.Float64bits(v) != math.Float64bits(want[i]) {
			t.Fatalf("component %d lost precision", i)
		}
	}
}

func TestEmbeddingCacheRejectsInvalidVectors(t *testing.T) {
	data := encodeEmbedding([]float64{1, 2})
	for _, raw := range []string{"", "[1,-0.25]", "EMB2" + string(data[4:]), string(data[:16]), string(data[:23]), string(encodeEmbedding([]float64{math.Inf(1)}))} {
		if _, err := decodeEmbedding(raw, 0); err == nil {
			t.Errorf("accepted %q", raw)
		}
	}
	for _, v := range [][]float64{nil, {math.NaN()}, {math.Inf(-1)}} {
		if err := validateEmbedding(v); err == nil {
			t.Errorf("accepted provider result %v", v)
		}
	}
}

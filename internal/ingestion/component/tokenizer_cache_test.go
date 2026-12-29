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
	"ragflow/internal/agent/runtime"
	"sync"
	"testing"
	"time"

	enginetypes "ragflow/internal/engine/types"
	"ragflow/internal/ingestion/chunkcache"
	"ragflow/internal/ingestion/component/schema"
)

// vecOf reads a float64 vector stored by SetField back out of the chunk.
func vecOf(t *testing.T, doc schema.ChunkDoc, key string) []float64 {
	t.Helper()
	v, ok := doc.Fields[key].([]float64)
	if !ok {
		t.Fatalf("missing vector %s", key)
	}
	return v
}

// memCacheStore is an in-memory chunkcache.Store used to exercise the
// per-chunk embedding cache without Redis.
type memCacheStore struct {
	mu   sync.Mutex
	data map[string]string
	sets map[string]map[string]struct{}
}

func newMemCacheStore() *memCacheStore {
	return &memCacheStore{data: map[string]string{}, sets: map[string]map[string]struct{}{}}
}

func (m *memCacheStore) Get(_ context.Context, key string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.data[key], nil
}

func (m *memCacheStore) Set(_ context.Context, key, value string, _ time.Duration) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.data[key] = value
	return true
}

func (m *memCacheStore) SAdd(_ context.Context, key, member string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.sets[key] == nil {
		m.sets[key] = map[string]struct{}{}
	}
	m.sets[key][member] = struct{}{}
	return true
}

func (m *memCacheStore) SMembers(_ context.Context, key string) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]string, 0, len(m.sets[key]))
	for k := range m.sets[key] {
		out = append(out, k)
	}
	return out, nil
}

func (m *memCacheStore) Delete(_ context.Context, key string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.data, key)
	delete(m.sets, key)
	return true
}

func (m *memCacheStore) DeleteMany(_ context.Context, keys ...string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, k := range keys {
		delete(m.data, k)
		delete(m.sets, k)
	}
	return true
}

func (m *memCacheStore) Expire(_ context.Context, key string, _ time.Duration) bool {
	return true
}

func (m *memCacheStore) countEmbKeys() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for k := range m.data {
		if len(k) >= len("kc:emb:") && k[:len("kc:emb:")] == "kc:emb:" {
			n++
		}
	}
	return n
}

func chunkWithID(id, text string) schema.ChunkDoc { return schema.ChunkDoc{ID: id, Text: text} }

func TestEmbedChunks_PerChunkCacheMissThenHit(t *testing.T) {
	comp, stub := withStubEmbedder(t, 4)
	comp.param.Fields = []string{"text"}

	store := newMemCacheStore()
	chunks := []schema.ChunkDoc{chunkWithID("chunk-1", "hello world")}

	// First pass: cache miss -> embedder is called once.
	out1, _, err := comp.embedChunks(context.Background(), "tenant", "kb", false, "", chunks, store)
	if err != nil {
		t.Fatalf("embedChunks (miss): %v", err)
	}
	if got := stub.calls.Load(); got != 1 {
		t.Fatalf("expected 1 embedder call on miss, got %d", got)
	}
	vec1 := vecOf(t, out1[0], "q_4_vec")
	if store.countEmbKeys() != 1 {
		t.Fatalf("expected 1 emb cache key after miss, got %d", store.countEmbKeys())
	}

	// Second pass with the same chunk id: cache hit -> embedder NOT called again.
	out2, _, err := comp.embedChunks(context.Background(), "tenant", "kb", false, "", chunks, store)
	if err != nil {
		t.Fatalf("embedChunks (hit): %v", err)
	}
	if got := stub.calls.Load(); got != 1 {
		t.Fatalf("expected embedder to be skipped on cache hit, but calls=%d", got)
	}
	vec2 := vecOf(t, out2[0], "q_4_vec")
	if len(vec1) != len(vec2) {
		t.Fatalf("cached vector differs from embedded vector: %v vs %v", vec1, vec2)
	}
	for i := range vec1 {
		if vec1[i] != vec2[i] {
			t.Fatalf("cached vector differs from embedded vector: %v vs %v", vec1, vec2)
		}
	}
}

func TestEmbedChunks_ZeroTitleWeightSkipsTitleOnMissAndHit(t *testing.T) {
	comp, stub := withStubEmbedder(t, 2)
	comp.param.FilenameEmbdWeight = 0
	store := newMemCacheStore()

	// Use a fresh chunk each time so the second vector must come from the cache.
	for pass, wantTokens := range []int{len("alpha"), 0} {
		chunks := []schema.ChunkDoc{chunkWithID("c1", "alpha")}
		out, tokens, err := comp.embedChunks(t.Context(), "tenant", "kb", false, "doc.pdf", chunks, store)
		if err != nil {
			t.Fatalf("pass %d: embedChunks: %v", pass, err)
		}
		if tokens != wantTokens {
			t.Errorf("pass %d: tokens = %d, want %d", pass, tokens, wantTokens)
		}
		if v := vecOf(t, out[0], "q_2_vec"); len(v) != 2 || v[0] != 1 || v[1] != 0 {
			t.Errorf("pass %d: vector = %v, want [1 0]", pass, v)
		}
		input, err := enginetypes.ReadChunkEmbeddingInput(out[0].Extra)
		if err != nil || input == nil || input.Title != "doc.pdf" || input.TitleWeight != 0 {
			t.Errorf("pass %d: stored embedding input = %+v, err = %v; want doc.pdf with zero weight", pass, input, err)
		}
	}
	if got := stub.callInputs; len(got) != 1 || len(got[0]) != 1 || got[0][0] != "alpha" {
		t.Errorf("encode calls = %v, want only the uncached content [[alpha]]", got)
	}
}

func TestEmbedChunks_ZeroTitleWeightRejectsEmptyContentVector(t *testing.T) {
	comp, stub := withStubEmbedder(t, 2)
	comp.param.FilenameEmbdWeight = 0
	stub.resultsByCall = []embeddingCallResult{{vectors: [][]float64{nil}}}
	chunks := []schema.ChunkDoc{chunkWithID("c1", "alpha")}
	if _, _, err := comp.embedChunks(t.Context(), "tenant", "kb", false, "doc.pdf", chunks, nil); err == nil {
		t.Fatal("expected an error instead of writing q_0_vec")
	}
}

func TestEmbedChunks_RejectsEmptyEncodedTitle(t *testing.T) {
	comp, stub := withStubEmbedder(t, 2)
	comp.param.FilenameEmbdWeight = 0.1
	stub.resultsByCall = []embeddingCallResult{{vectors: [][]float64{nil}}}
	store := newMemCacheStore()
	chunks := []schema.ChunkDoc{chunkWithID("c1", "alpha")}
	if _, _, err := comp.embedChunks(t.Context(), "tenant", "kb", false, "doc.pdf", chunks, store); err == nil {
		t.Fatal("empty title vector must not be treated as a skipped title")
	}
	if len(chunks[0].Fields) != 0 || store.countEmbKeys() != 0 {
		t.Fatal("failed merge must not attach or cache a vector")
	}
}

func TestEmbedChunks_CacheKeyScopedByChunkAndEmbdID(t *testing.T) {
	embdID := "embd-a"
	comp, stub := withStubEmbedderEmbdID(t, 4, &embdID)
	comp.param.Fields = []string{"text"}

	store := newMemCacheStore()

	// Two distinct chunks -> two embedder calls, two cache keys.
	a := []schema.ChunkDoc{chunkWithID("chunk-a", "alpha"), chunkWithID("chunk-b", "beta")}
	if _, _, err := comp.embedChunks(context.Background(), "tenant", "kb", false, "", a, store); err != nil {
		t.Fatalf("embedChunks: %v", err)
	}
	if got := stub.calls.Load(); got != 1 {
		t.Fatalf("expected 1 batch call for 2 chunks, got %d", got)
	}
	if n := store.countEmbKeys(); n != 2 {
		t.Fatalf("expected 2 emb cache keys for 2 distinct chunks, got %d", n)
	}

	// Rebinding the dataset to a different embedding model must bypass the
	// cache: the key is derived from the dataset's embd_id, so the entry
	// written under embd-a is not reusable and a stale vector is never served.
	embdID = "embd-b"
	b := []schema.ChunkDoc{chunkWithID("chunk-a", "alpha")}
	if _, _, err := comp.embedChunks(context.Background(), "tenant", "kb", false, "", b, store); err != nil {
		t.Fatalf("embedChunks (rebound embd_id): %v", err)
	}
	if got := stub.calls.Load(); got != 2 {
		t.Fatalf("expected a new embedder call after the dataset's embd_id changed, got calls=%d", got)
	}
	if n := store.countEmbKeys(); n != 3 {
		t.Fatalf("expected 3 emb cache keys after embd_id change, got %d", n)
	}
}

// The embedding model comes from the dataset, never from the DSL: two components
// configured with different setups.embedding_model but the same dataset embd_id
// must resolve to the same cache entry. This locks in that the DSL cannot
// influence the cache key (and would fail if setups.embedding_model were read
// again), which is what previously let a re-bound dataset serve a stale vector.
func TestEmbedChunks_CacheIgnoresDSLEmbeddingModel(t *testing.T) {
	embdID := "embd-a"
	stub := newStubEmbedder(4)
	build := func(dslModel string) *TokenizerComponent {
		comp, err := NewTokenizerComponentWithResolver(
			map[string]any{"setups": map[string]any{"embedding_model": dslModel}},
			func(_ context.Context, _, _ string) (Embedder, string, error) { return stub, embdID, nil },
		)
		if err != nil {
			t.Fatalf("NewTokenizerComponentWithResolver: %v", err)
		}
		c := comp.(*TokenizerComponent)
		c.param.Fields = []string{"text"}
		return c
	}

	store := newMemCacheStore()
	chunks := []schema.ChunkDoc{chunkWithID("chunk-1", "hello world")}

	if _, _, err := build("dsl-model-a").embedChunks(context.Background(), "tenant", "kb", false, "", chunks, store); err != nil {
		t.Fatalf("embedChunks (dsl-model-a): %v", err)
	}
	if got := stub.calls.Load(); got != 1 {
		t.Fatalf("expected 1 embedder call on miss, got %d", got)
	}

	// Same dataset embd_id, different DSL model -> must hit the same entry.
	if _, _, err := build("dsl-model-b").embedChunks(context.Background(), "tenant", "kb", false, "", chunks, store); err != nil {
		t.Fatalf("embedChunks (dsl-model-b): %v", err)
	}
	if got := stub.calls.Load(); got != 1 {
		t.Fatalf("DSL embedding_model must not affect the cache key: expected a hit, got calls=%d", got)
	}
	if n := store.countEmbKeys(); n != 1 {
		t.Fatalf("expected 1 emb cache key across both DSL models, got %d", n)
	}
}

// TestEmbedChunks_CacheKeyScopedByFields proves the embedding cache key captures
// the text actually embedded — which depends on c.param.Fields — so changing the
// tokenizer field selection forces a fresh embed instead of serving a stale
// vector for up to the cache TTL. The chunk id is unchanged across the two runs,
// isolating the variable to the embedded text.
func TestEmbedChunks_CacheKeyScopedByFields(t *testing.T) {
	embdID := "embd-test"
	stub := newStubEmbedder(4)
	build := func(fields []string) *TokenizerComponent {
		comp, err := NewTokenizerComponentWithResolver(nil, func(_ context.Context, _, _ string) (Embedder, string, error) {
			return stub, embdID, nil
		})
		if err != nil {
			t.Fatalf("NewTokenizerComponentWithResolver: %v", err)
		}
		c := comp.(*TokenizerComponent)
		c.param.Fields = fields
		return c
	}

	store := newMemCacheStore()
	doc := schema.ChunkDoc{Text: "hello", Questions: []string{"q1", "q2"}}
	doc.ID = "chunk-1"
	chunks := []schema.ChunkDoc{doc}

	// Fields=["text"]: only the body is embedded -> cache miss, 1 call.
	if _, _, err := build([]string{"text"}).embedChunks(context.Background(), "tenant", "kb", false, "", chunks, store); err != nil {
		t.Fatalf("embedChunks (fields=text): %v", err)
	}
	if got := stub.calls.Load(); got != 1 {
		t.Fatalf("expected 1 embedder call with fields=text, got %d", got)
	}

	// Fields=["text","questions"]: the embedded text now includes the questions,
	// so the key must differ and the cache must be bypassed (another call).
	if _, _, err := build([]string{"text", "questions"}).embedChunks(context.Background(), "tenant", "kb", false, "", chunks, store); err != nil {
		t.Fatalf("embedChunks (fields=text,questions): %v", err)
	}
	if got := stub.calls.Load(); got != 2 {
		t.Fatalf("expected a fresh embed when Fields change the embedded text, got calls=%d (stale vector would otherwise be served)", got)
	}
	if n := store.countEmbKeys(); n != 2 {
		t.Fatalf("expected 2 emb cache keys (one per embedded-text variant), got %d", n)
	}
}

func TestEmbedChunks_MissingChunkIDSkipsCache(t *testing.T) {
	comp, stub := withStubEmbedder(t, 4)
	comp.param.Fields = []string{"text"}

	store := newMemCacheStore()
	// Chunk without an id: cannot be cached, always embedded.
	noID, _ := schema.ChunkDocFromMap(map[string]any{"text": "no id here"})

	first, _, err := comp.embedChunks(context.Background(), "tenant", "kb", false, "", []schema.ChunkDoc{noID}, store)
	if err != nil {
		t.Fatalf("embedChunks (no id): %v", err)
	}
	if stub.calls.Load() != 1 {
		t.Fatalf("expected embedder call for uncacheable chunk")
	}
	vecOf(t, first[0], "q_4_vec")
	if n := store.countEmbKeys(); n != 0 {
		t.Fatalf("expected no emb cache key for id-less chunk, got %d", n)
	}

	// Second pass: still no id -> still embedded (calls increment).
	comp.embedChunks(context.Background(), "tenant", "kb", false, "", []schema.ChunkDoc{noID}, store)
	if stub.calls.Load() != 2 {
		t.Fatalf("expected a second embedder call for id-less chunk (cache not used), got %d", stub.calls.Load())
	}
}

var _ chunkcache.Store = (*memCacheStore)(nil)

// TestEmbedChunks_AllCacheHitsReportsTerminalDetail is the adversarial fixture
// for review finding ④: when every chunk is served from cache (no embedder
// batch runs), a terminal detail event must still be emitted with
// current=total=embedTotal, so the progress log shows the finished position.
func TestEmbedChunks_AllCacheHitsReportsTerminalDetail(t *testing.T) {
	comp, _ := withStubEmbedder(t, 4)
	comp.param.Fields = []string{"text"}
	store := newMemCacheStore()
	chunks := []schema.ChunkDoc{
		chunkWithID("chunk-1", "hello world"),
		chunkWithID("chunk-2", "another passage"),
	}

	// Prime the cache with one pass (may report details; not what we assert).
	if _, _, err := comp.embedChunks(context.Background(), "tenant", "kb", false, "", chunks, store); err != nil {
		t.Fatalf("prime: %v", err)
	}

	var details []detailObservation
	ctx := runtime.WithProgressDetailCallback(context.Background(), func(c string, d runtime.ProgressDetail) {
		details = append(details, detailObservation{c, d.Unit, d.Current, d.Total})
	})
	ctx = runtime.BindComponentDetail(ctx, "Tokenizer:cache")

	// Second pass: all cache hits, the embedder batch loop is skipped.
	out, _, err := comp.embedChunks(ctx, "tenant", "kb", false, "", chunks, store)
	if err != nil {
		t.Fatalf("embedChunks (all hits): %v", err)
	}
	if len(out) != 2 {
		t.Fatalf("expected 2 chunks, got %d", len(out))
	}
	if len(details) == 0 {
		t.Fatal("expected a terminal detail event on all-cache-hit path, got none")
	}
	last := details[len(details)-1]
	if last.component != "Tokenizer:cache" || last.unit != "chunk:embed" || last.current != 2 || last.total != 2 {
		t.Errorf("terminal detail = %+v, want Tokenizer:cache/chunk/2/2", last)
	}
}

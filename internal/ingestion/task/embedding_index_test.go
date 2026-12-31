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

package task

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/alicebob/miniredis/v2/server"
	"gorm.io/gorm"

	"ragflow/internal/agent/runtime"
	"ragflow/internal/engine/kvrocks"
	"ragflow/internal/ingestion/chunkcache"
	"ragflow/internal/ingestion/component"
	"ragflow/internal/ingestion/task/indexdoc"
	"ragflow/internal/ingestion/testutil"
	"ragflow/internal/server/config"
)

type embeddingSource struct{}

func (embeddingSource) Invoke(context.Context, *gorm.DB, map[string]any) (map[string]any, error) {
	return map[string]any{"name": "doc.pdf", "chunks": []map[string]any{
		{"id": "a", "text": "alpha", "embedding_text": "abstract extra"},
		{"id": "skip", "text": "<table></table>"},
		{"id": "b", "text": "bravo"},
		{"id": "c", "text": "charlie", "compile_kwd": "wiki_page"},
	}}, nil
}

type indexTestEmbedder struct {
	inputs  []string
	batches [][]string
}

func (*indexTestEmbedder) MaxTokens() int { return 8192 }
func (*indexTestEmbedder) BatchSize() int { return 2 }
func (*indexTestEmbedder) Trim(text string) (string, int) {
	return strings.TrimSuffix(text, " extra"), 1
}
func (e *indexTestEmbedder) Encode(_ context.Context, texts []string) ([]component.EmbeddingResult, error) {
	e.inputs = append(e.inputs, texts...)
	e.batches = append(e.batches, slices.Clone(texts))
	out := make([]component.EmbeddingResult, len(texts))
	for i, text := range texts {
		vector := map[string][]float64{"doc.pdf": {4, 8}, "alpha": {0, 4}, "abstract": {4, 4}, "bravo": {8, 4}, "charlie": {4, 0}}[text]
		if vector == nil {
			return nil, fmt.Errorf("unexpected model input %q", text)
		}
		out[i] = component.EmbeddingResult{Vector: vector, TokenCount: 1}
	}
	return out, nil
}

const embeddingTestDSL = `{"dsl":{"components":{
"begin":{"obj":{"component_name":"Begin","params":{}},"downstream":["source"]},
"source":{"upstream":["begin"],"downstream":["Tokenizer:t"],"obj":{"component_name":"task.EmbeddingSource","params":{}}},
"Tokenizer:t":{"obj":{"component_name":"Tokenizer","params":{"search_method":["embedding"],"fields":"text","filename_embd_weight":0.25}},"upstream":["source"],"downstream":[]}
},"path":["begin","source","Tokenizer:t"],"graph":{"nodes":[]}}}`

func newEmbeddingPipeline(t *testing.T, bulkSize int) (*PipelineExecutor, *miniredis.Miniredis, *indexTestEmbedder) {
	t.Helper()
	ctx := t.Context()
	store := miniredis.RunT(t)
	port, err := strconv.Atoi(store.Port())
	if err != nil {
		t.Fatal(err)
	}
	client, err := kvrocks.Dial(ctx, config.KvrocksConfig{Host: store.Host(), Port: port})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.GetClient().Close() })

	model := &indexTestEmbedder{}
	previous := component.DefaultEmbedderResolver
	component.DefaultEmbedderResolver = func(context.Context, string, string) (component.Embedder, string, error) { return model, "model", nil }
	t.Cleanup(func() { component.DefaultEmbedderResolver = previous })
	if _, _, _, registered := runtime.DefaultRegistry.Lookup("task.EmbeddingSource"); !registered {
		runtime.MustRegister("task.EmbeddingSource", runtime.CategoryIngestion,
			func(string, map[string]any) (runtime.Component, error) { return embeddingSource{}, nil }, runtime.Metadata{Version: "1.0.0"})
	}
	svc := mustNewPipelineExecutor(t, makeTaskCtx(), "flow", bulkSize)
	svc.deps.KV = client
	return svc, store, model
}

func runEmbeddingPipeline(t *testing.T, svc *PipelineExecutor, model *indexTestEmbedder, wantInputs ...string) map[string]any {
	t.Helper()
	model.inputs, model.batches = nil, nil
	out, _, err := svc.runPipelineWithDSL(t.Context(), embeddingTestDSL)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(model.inputs, wantInputs) || indexdoc.GetEmbeddingTokenConsumption(out) != len(wantInputs) {
		t.Fatalf("model inputs %v, want %v, tokens %v", model.inputs, wantInputs, out["embedding_token_consumption"])
	}
	rows := testutil.NormalizeChunks(t, out)
	if len(rows) != 4 {
		t.Fatalf("got %d rows", len(rows))
	}
	for i, row := range rows {
		if _, ok := row["q_2_vec"]; ok {
			t.Fatalf("row %d retained vector before indexing", i)
		}
	}
	return out
}

func checkEmbeddingBatch(t *testing.T, rows []map[string]any, want ...[]float64) {
	t.Helper()
	if len(rows) != len(want) {
		t.Fatalf("batch size %d, want %d", len(rows), len(want))
	}
	for i, vector := range want {
		got, ok := rows[i]["q_2_vec"].([]float64)
		if vector == nil && rows[i]["q_2_vec"] == nil {
			continue
		}
		if !ok || !slices.Equal(got, vector) {
			t.Fatalf("row %d vector %v, want %v", i, rows[i]["q_2_vec"], vector)
		}
	}
}

func TestTerminalTokenizerIndexesCachedEmbeddingsByBatch(t *testing.T) {
	svc, store, model := newEmbeddingPipeline(t, 2)
	out := runEmbeddingPipeline(t, svc, model, "doc.pdf", "alpha", "bravo", "charlie")
	calls := 0
	svc.WithInsertFunc(func(_ context.Context, rows []map[string]any, _, _ string) ([]string, error) {
		calls++
		if calls <= 2 {
			checkEmbeddingBatch(t, rows, []float64{1, 5}, nil)
		} else {
			checkEmbeddingBatch(t, rows, []float64{7, 5}, []float64{4, 2})
		}
		if calls == 1 {
			store.Del(chunkcache.Key("emb:v2", "model", "a", "alpha"))
			return nil, errors.New("retry insert")
		}
		return nil, nil
	})
	if _, err := svc.processOutput(t.Context(), out, time.Now()); err != nil {
		t.Fatal(err)
	}
	if calls != 3 || len(model.inputs) != 4 {
		t.Fatalf("insert attempts %d, model inputs %v", calls, model.inputs)
	}
}

func TestTerminalTokenizerZeroTitleWeightReusesCachedContent(t *testing.T) {
	svc, _, model := newEmbeddingPipeline(t, 4)
	// Warm the cache with a weighted title, then reuse just the raw content.
	runEmbeddingPipeline(t, svc, model, "doc.pdf", "alpha", "bravo", "charlie")
	model.inputs, model.batches = nil, nil
	dsl := strings.Replace(embeddingTestDSL, `"filename_embd_weight":0.25`, `"filename_embd_weight":0`, 1)
	out, _, err := svc.runPipelineWithDSL(t.Context(), dsl)
	if err != nil {
		t.Fatal(err)
	}
	rows := testutil.NormalizeChunks(t, out)
	if len(rows) != 4 || rows[0]["q_2_vec"] != nil {
		t.Fatal("expected four rows with vectors deferred until indexing")
	}
	batch, err := svc.indexWriter.embeddings.LoadBatch(t.Context(), 0, rows)
	if err != nil {
		t.Fatal(err)
	}
	checkEmbeddingBatch(t, batch, []float64{0, 4}, nil, []float64{8, 4}, []float64{4, 0})
	if tokens := indexdoc.GetEmbeddingTokenConsumption(out); len(model.inputs) != 0 || tokens != 0 {
		t.Fatalf("expected no model calls on a warm cache, got inputs=%v tokens=%d", model.inputs, tokens)
	}
}

func TestTerminalTokenizerRenewsCachedVectors(t *testing.T) {
	svc, store, model := newEmbeddingPipeline(t, 2)
	oldKey := chunkcache.Key("emb", "model", "a", "alpha")
	keyA := chunkcache.Key("emb:v2", "model", "a", "alpha")
	keyB := chunkcache.Key("emb:v2", "model", "b", "bravo")
	if err := store.Set(oldKey, "[99,99]"); err != nil {
		t.Fatal(err)
	}
	store.SetTTL(oldKey, time.Minute)
	runEmbeddingPipeline(t, svc, model, "doc.pdf", "alpha", "bravo", "charlie")
	if old, err := store.Get(oldKey); err != nil || old != "[99,99]" || store.TTL(oldKey) != time.Minute {
		t.Fatalf("unexpected change to old cache: value=%q ttl=%v err=%v", old, store.TTL(oldKey), err)
	}
	raw, err := store.Get(keyB)
	if err != nil || len(raw) != 24 || store.TTL(keyB) != chunkcache.TTL {
		t.Fatalf("cached body size=%d ttl=%v err=%v", len(raw), store.TTL(keyB), err)
	}
	store.Del(keyA)
	store.SetTTL(keyB, time.Minute)
	runEmbeddingPipeline(t, svc, model, "doc.pdf", "alpha")
	if store.TTL(keyB) != chunkcache.TTL {
		t.Fatal("nearly expired vector was not renewed")
	}
	rows := testutil.NormalizeChunks(t, runEmbeddingPipeline(t, svc, model, "doc.pdf"))
	rows = append(rows, map[string]any{"id": "parent"})
	batch, err := svc.indexWriter.embeddings.LoadBatch(t.Context(), 2, rows[2:])
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(rows[3]["q_2_vec"].([]float64), []float64{4, 2}) {
		t.Fatal("wiki snapshot lost the vector")
	}
	if !slices.Equal(batch[0]["q_2_vec"].([]float64), []float64{7, 5}) || rows[2]["q_2_vec"] != nil || batch[2]["q_2_vec"] != nil {
		t.Fatalf("unexpected batch or retained vectors %v", rows)
	}
}

func runWithWarmEmbeddingCache(t *testing.T, svc *PipelineExecutor, model *indexTestEmbedder) map[string]any {
	t.Helper()
	runEmbeddingPipeline(t, svc, model, "doc.pdf", "alpha", "bravo", "charlie")
	return runEmbeddingPipeline(t, svc, model, "doc.pdf")
}

func TestTerminalTokenizerRepairsOnlyBadVectors(t *testing.T) {
	svc, store, model := newEmbeddingPipeline(t, 8)
	out := runWithWarmEmbeddingCache(t, svc, model)
	keyB := chunkcache.Key("emb:v2", "model", "b", "bravo")
	keyC := chunkcache.Key("emb:v2", "model", "c", "charlie")
	original, err := store.Get(keyB)
	if err != nil {
		t.Fatal(err)
	}
	oneDim := []byte(original[:16])
	binary.LittleEndian.PutUint32(oneDim[4:], 1)
	if err := store.Set(keyB, string(oneDim)); err != nil {
		t.Fatal(err)
	}
	store.Del(keyC)
	calls := 0
	svc.WithInsertFunc(func(_ context.Context, rows []map[string]any, _, _ string) ([]string, error) {
		calls++
		checkEmbeddingBatch(t, rows, []float64{1, 5}, nil, []float64{7, 5}, []float64{4, 2})
		if calls == 1 {
			return nil, errors.New("retry insert")
		}
		return nil, nil
	})
	result, err := svc.processOutput(t.Context(), out, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if calls != 2 || result.TokenConsumption != 3 || len(model.batches) != 2 || !slices.Equal(model.batches[1], []string{"bravo", "charlie"}) {
		t.Fatalf("calls=%d tokens=%d batches=%v", calls, result.TokenConsumption, model.batches)
	}
	if b, _ := store.Get(keyB); b != original || store.TTL(keyB) != chunkcache.TTL || store.TTL(keyC) != chunkcache.TTL {
		t.Fatal("repair must cache raw content with expiry")
	}
}

func TestTerminalTokenizerRepairsRespectModelBatchSize(t *testing.T) {
	svc, store, model := newEmbeddingPipeline(t, 8)
	out := runWithWarmEmbeddingCache(t, svc, model)
	keyA := chunkcache.Key("emb:v2", "model", "a", "alpha")
	keyB := chunkcache.Key("emb:v2", "model", "b", "bravo")
	keyC := chunkcache.Key("emb:v2", "model", "c", "charlie")
	store.Del(keyA)
	for _, key := range []string{keyB, keyC} {
		if err := store.Set(key, "broken"); err != nil {
			t.Fatal(err)
		}
	}
	svc.WithInsertFunc(func(_ context.Context, rows []map[string]any, _, _ string) ([]string, error) {
		checkEmbeddingBatch(t, rows, []float64{1, 5}, nil, []float64{7, 5}, []float64{4, 2})
		return nil, nil
	})
	result, err := svc.processOutput(t.Context(), out, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if result.TokenConsumption != 4 || len(model.batches) != 3 || !slices.Equal(model.batches[1], []string{"alpha", "bravo"}) || !slices.Equal(model.batches[2], []string{"charlie"}) {
		t.Fatalf("repair exceeded provider batch size or lost usage: %d %v", result.TokenConsumption, model.batches)
	}
}

func TestTerminalTokenizerRepairsWithOriginalTrimmedInput(t *testing.T) {
	ctx := t.Context()
	svc, store, model := newEmbeddingPipeline(t, 4)
	dsl := strings.Replace(embeddingTestDSL, `"fields":"text"`, `"fields":"embedding_text"`, 1)
	out, _, err := svc.runPipelineWithDSL(ctx, dsl)
	if err != nil {
		t.Fatal(err)
	}
	store.Del(chunkcache.Key("emb:v2", "model", "a", "abstract"))
	svc.WithInsertFunc(func(_ context.Context, rows []map[string]any, _, _ string) ([]string, error) {
		got, _ := rows[0]["q_2_vec"].([]float64)
		if rows[0]["embedding_text"] != nil || !slices.Equal(got, []float64{4, 5}) {
			t.Fatalf("unexpected row after repair: %v", rows[0])
		}
		return nil, nil
	})
	result, err := svc.processOutput(ctx, out, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if result.TokenConsumption != 3 || !slices.Equal(model.inputs, []string{"doc.pdf", "abstract", "abstract"}) {
		t.Fatalf("inputs=%v tokens=%d", model.inputs, result.TokenConsumption)
	}
}

func TestTerminalTokenizerRetriesCacheOperations(t *testing.T) {
	for _, command := range []string{"TTL", "EXPIRE", "SET", "MGET"} {
		t.Run(command, func(t *testing.T) {
			ctx := t.Context()
			svc, store, model := newEmbeddingPipeline(t, 4)
			if command == "EXPIRE" {
				if _, _, err := svc.runPipelineWithDSL(ctx, embeddingTestDSL); err != nil {
					t.Fatal(err)
				}
				store.SetTTL(chunkcache.Key("emb:v2", "model", "a", "alpha"), time.Minute)
				model.inputs = nil
			}
			var failed atomic.Bool
			store.Server().SetPreHook(func(p *server.Peer, cmd string, args ...string) bool {
				if strings.EqualFold(cmd, command) && failed.CompareAndSwap(false, true) {
					p.WriteError("LOADING Redis is loading the dataset in memory")
					return true
				}
				return false
			})
			out, _, err := svc.runPipelineWithDSL(ctx, embeddingTestDSL)
			if err != nil {
				t.Fatal(err)
			}
			svc.WithInsertFunc(func(context.Context, []map[string]any, string, string) ([]string, error) { return nil, nil })
			result, err := svc.processOutput(ctx, out, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			n := 4
			if command == "EXPIRE" {
				n = 1
			}
			if !failed.Load() || len(model.inputs) != n || result.TokenConsumption != n {
				t.Fatalf("fault=%v inputs=%v tokens=%d", failed.Load(), model.inputs, result.TokenConsumption)
			}
		})
	}
}

func TestTerminalTokenizerStopsOnFailedRepairWrite(t *testing.T) {
	ctx := t.Context()
	svc, store, model := newEmbeddingPipeline(t, 2)
	out, _, err := svc.runPipelineWithDSL(ctx, embeddingTestDSL)
	if err != nil {
		t.Fatal(err)
	}
	store.Del(chunkcache.Key("emb:v2", "model", "b", "bravo"))
	var writes atomic.Int32
	store.Server().SetPreHook(func(p *server.Peer, cmd string, args ...string) bool {
		if strings.EqualFold(cmd, "SET") {
			writes.Add(1)
			p.WriteError("ERR failed repair")
			return true
		}
		return false
	})
	var inserted, deleted []string
	svc.WithInsertFunc(func(_ context.Context, rows []map[string]any, _, _ string) ([]string, error) {
		inserted = append(inserted, writtenChunkIDs(rows)...)
		return nil, nil
	}).WithDeleteChunksFunc(func(_ context.Context, filter map[string]any, _, _ string) (int64, error) {
		deleted = append(deleted, filter["id"].([]string)...)
		return int64(len(deleted)), nil
	})
	_, err = svc.processOutput(ctx, out, time.Now())
	if err == nil || !strings.Contains(err.Error(), "failed repair") || writes.Load() != 1 || !slices.Equal(model.inputs, []string{"doc.pdf", "alpha", "bravo", "charlie", "bravo"}) {
		t.Fatalf("writes=%d inputs=%v error=%v", writes.Load(), model.inputs, err)
	}
	if !slices.Equal(inserted, []string{"a", "skip"}) || !slices.Equal(deleted, inserted) {
		t.Fatalf("inserted=%v deleted=%v", inserted, deleted)
	}
}

func TestTerminalTokenizerStopsOnPersistentCacheFailure(t *testing.T) {
	ctx := t.Context()
	svc, store, model := newEmbeddingPipeline(t, 4)
	out, _, err := svc.runPipelineWithDSL(ctx, embeddingTestDSL)
	if err != nil {
		t.Fatal(err)
	}
	var reads atomic.Int32
	store.Server().SetPreHook(func(p *server.Peer, cmd string, args ...string) bool {
		if strings.EqualFold(cmd, "MGET") {
			reads.Add(1)
			p.WriteError("ERR persistent error")
			return true
		}
		return false
	})
	svc.WithInsertFunc(func(context.Context, []map[string]any, string, string) ([]string, error) {
		t.Fatal("incomplete insert")
		return nil, nil
	})
	if _, err := svc.processOutput(ctx, out, time.Now()); err == nil || !strings.Contains(err.Error(), "persistent error") || reads.Load() != 1 || len(model.inputs) != 4 {
		t.Fatalf("reads=%d inputs=%v error=%v", reads.Load(), model.inputs, err)
	}
}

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
	"reflect"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"

	"ragflow/internal/common"
	enginetypes "ragflow/internal/engine/types"
	"ragflow/internal/ingestion/component/schema"
	"ragflow/internal/ingestion/vectorstage"
)

// Compare the whole hand-off rather than just checking that a key exists.
// Cache hits must not change batch boundaries or receive filename weight twice.
func TestTokenizerVectorStagingParity(t *testing.T) {
	t.Setenv("TOKENIZER_EMBEDDING_BATCH_SIZE", "2")
	kv := miniredis.RunT(t)
	client := vectorstage.NewClient(&redis.Options{Addr: kv.Addr()})
	defer client.Close()
	type result struct {
		calls  [][]string
		tokens int
		rows   []map[string]any
		cache  map[string]string
	}
	for _, mode := range []string{"cold", "mixed", "warm", "untitled"} {
		t.Run(mode, func(t *testing.T) {
			run := func(staged bool) result {
				comp, model := withStubEmbedder(t, 3)
				comp.param.SearchMethod = []string{"embedding"}
				comp.param.FilenameEmbdWeight = 0.25
				model.resultsByCall = []embeddingCallResult{{vectors: [][]float64{{8, 4, 3}}}}
				makeChunks := func() []schema.ChunkDoc {
					return []schema.ChunkDoc{
						chunkWithID("dup", "alpha"),
						chunkWithID("b", "bravo"),
						chunkWithID("skip", "<table></table>"),
						chunkWithID("dup", "charlie"),
						chunkWithID("d", "delta"),
					}
				}
				store := newMemCacheStore()
				ctx := t.Context()
				if mode == "mixed" || mode == "warm" {
					warm := makeChunks()
					if mode == "mixed" {
						warm = warm[1:2]
					}
					seed, _ := withStubEmbedder(t, 3)
					if _, _, err := seed.embedChunks(ctx, "tenant", "kb", "", warm, store); err != nil {
						t.Fatal(err)
					}
				}
				var stage *vectorstage.Run
				if staged {
					stage = vectorstage.New(client)
					comp.VectorSink = stage
					defer stage.Cleanup(ctx)
				}
				name := "title.pdf"
				if mode == "untitled" {
					name = ""
				}
				chunks, tokens, err := comp.embedChunks(ctx, "tenant", "kb", name, makeChunks(), store)
				if err != nil {
					t.Fatal(err)
				}
				rows, err := exportAndClearTokenizerChunks(chunks, comp.param.SearchMethod, comp.param.Fields, "kb", comp.VectorSink)
				if err != nil {
					t.Fatal(err)
				}
				for i, row := range rows {
					var want *enginetypes.ChunkEmbeddingInput
					if i != 2 { // The empty table has no embedding.
						want = &enginetypes.ChunkEmbeddingInput{Title: name, Fields: comp.param.Fields, TitleWeight: 0.25}
					}
					input, err := enginetypes.ReadChunkEmbeddingInput(row["extra"])
					if err != nil || !reflect.DeepEqual(input, want) {
						t.Fatalf("staged=%t row %d: embedding input=%+v, want %+v, err=%v", staged, i, input, want, err)
					}
				}
				if staged {
					if len(kv.Keys()) != 4 {
						t.Fatalf("expected 4 staged vectors, got %d", len(kv.Keys()))
					}
					for i, row := range rows {
						if hasEmbeddingVector(row) || stage.Has(i) != (i != 2) {
							t.Fatalf("row %d: %v", i, row)
						}
					}
					vectors, err := stage.Load(ctx, 0, len(rows))
					if err != nil {
						t.Fatal(err)
					}
					for i, vec := range vectors {
						if vec != nil {
							common.PutVectorColumn(rows[i], vec)
						}
					}
				} else if len(kv.Keys()) != 0 {
					t.Fatal("unexpected staging for inline mode")
				}
				return result{model.callInputs, tokens, rows, store.data}
			}
			want, got := run(false), run(true)
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("staged: %#v\ninline: %#v", got, want)
			}
			if mode == "warm" && len(got.calls) != 1 {
				t.Fatalf("all hits should only encode title: %v", got.calls)
			}
			if mode == "mixed" && !reflect.DeepEqual(got.calls, [][]string{{"title.pdf"}, {"alpha", "charlie"}, {"delta"}}) {
				t.Fatalf("calls: %v", got.calls)
			}
		})
	}
}

func TestTokenizerVectorStagingFlushesBeforeNextEncode(t *testing.T) {
	kv := miniredis.RunT(t)
	client := vectorstage.NewClient(&redis.Options{Addr: kv.Addr(), MaxRetries: -1})
	defer client.Close()
	ctx := t.Context()
	comp, model := withStubEmbedder(t, 3)
	comp.VectorSink = vectorstage.New(client)
	t.Setenv("TOKENIZER_EMBEDDING_BATCH_SIZE", "1")
	empty := []schema.ChunkDoc{{Text: "<table></table>"}}
	_, tokens, err := comp.embedChunks(ctx, "tenant", "kb", "title", empty, nil)
	if err != nil || tokens != 0 || len(model.callInputs) != 0 || len(kv.Keys()) != 0 {
		t.Fatalf("empty row: tokens=%d, calls=%v, err=%v", tokens, model.callInputs, err)
	}
	kv.SetError("ERR disk unavailable")
	_, _, err = comp.embedChunks(ctx, "tenant", "kb", "", []schema.ChunkDoc{{Text: "first"}, {Text: "second"}}, nil)
	if err == nil || len(model.callInputs) != 1 {
		t.Fatalf("first flush error=%v, model calls=%v", err, model.callInputs)
	}
}

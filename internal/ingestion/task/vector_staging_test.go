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
	"errors"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"

	"ragflow/internal/agent/runtime"
	"ragflow/internal/engine"
	"ragflow/internal/ingestion"
	"ragflow/internal/ingestion/component"
	"ragflow/internal/ingestion/pipeline"
	"ragflow/internal/ingestion/vectorstage"
)

type stagingInput struct{}

func (stagingInput) Inputs() map[string]string  { return nil }
func (stagingInput) Outputs() map[string]string { return nil }
func (stagingInput) Invoke(context.Context, *gorm.DB, map[string]any) (map[string]any, error) {
	return map[string]any{"chunks": []map[string]any{
		{"id": "a", "text": "a", "mom": "parent"},
		{"id": "b", "text": "<table></table>"},
		{"id": "c", "text": "ccc"},
		{"id": "d", "text": "dddd"},
	}}, nil
}

type stagingEncoder struct{}

func (stagingEncoder) BatchSize() int { return 2 }
func (stagingEncoder) MaxTokens() int { return 1024 }
func (stagingEncoder) Encode(_ context.Context, texts []string) ([]component.EmbeddingResult, error) {
	out := make([]component.EmbeddingResult, len(texts))
	for i, s := range texts {
		out[i] = component.EmbeddingResult{Vector: []float64{float64(len(s)), 0.125}, TokenCount: 1}
	}
	return out, nil
}

// Cancel after Kvrocks has returned a valid batch, before its first insert.
type cancelOnRead struct {
	cancel    context.CancelFunc
	remaining int
}

func (h *cancelOnRead) DialHook(next redis.DialHook) redis.DialHook { return next }
func (h *cancelOnRead) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return next
}
func (h *cancelOnRead) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		err := next(ctx, cmd)
		if err == nil && cmd.Name() == "mget" {
			h.remaining--
			if h.remaining == 0 {
				h.cancel()
			}
		}
		return err
	}
}

// Exercise the real Canvas, terminal Tokenizer, normalization, parent
// materialization and index writer together with an instance-local model.
func TestExecutorVectorStaging(t *testing.T) {
	const dsl = `{"components":{
		"begin":{"obj":{"component_name":"Begin"},"downstream":["tok"]},
		"tok":{"obj":{"component_name":"Tokenizer","params":{"search_method":["embedding"],"filename_embd_weight":0.5}},"upstream":["begin"],"downstream":[]}
	},"path":["begin","tok"],"graph":{"nodes":[]}}`
	for _, mode := range []string{"off", "on", "retry", "first-missing", "later-missing",
		"cancel", "cancel-first-read", "cancel-later-read", "cancel-after-insert",
		"missing-output", "pipeline-error", "insert-error"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			kv := miniredis.RunT(t)
			client := vectorstage.NewClient(&redis.Options{Addr: kv.Addr()})
			defer client.Close()
			if mode == "cancel-first-read" {
				client.AddHook(&cancelOnRead{cancel, 1})
			}
			if mode == "cancel-later-read" {
				client.AddHook(&cancelOnRead{cancel, 2})
			}
			deps := &ingestion.Deps{}
			if mode != "off" {
				deps.NewVectorStage = func() *vectorstage.Run { return vectorstage.New(client) }
			}
			exec, err := NewPipelineExecutor(makeTaskCtx(), "flow", 2, deps)
			if err != nil {
				t.Fatal(err)
			}
			exec.WithLoadDSLFunc(func(context.Context, string) (string, string, error) { return dsl, "", nil })
			exec.WithRunPipelineFunc(func(ctx context.Context, dsl string) (map[string]any, string, error) {
				if (exec.vectorStage != nil) != (mode != "off") {
					t.Fatal("unexpected staging mode")
				}
				pipe, err := exec.newPipeline(dsl)
				if err != nil {
					t.Fatal(err)
				}
				pipe.WithComponentFactory(func(name string, params map[string]any) (runtime.Component, error) {
					if name == "Begin" {
						return stagingInput{}, nil
					}
					return component.NewTokenizerComponentWithResolver(params, func(context.Context, string, string) (component.Embedder, string, error) {
						return stagingEncoder{}, "emb", nil
					})
				})
				out, err := pipe.Run(ctx, map[string]any{"name": "title", "kb_id": "kb-1"}, nil)
				if err != nil {
					t.Fatal(err)
				}
				payload, err := pipeline.ExtractPayload(dsl, out)
				if err != nil {
					t.Fatal(err)
				}
				rows := payload["chunks"].([]map[string]any)
				if len(rows) != 4 || (rows[0]["q_2_vec"] != nil) != (mode == "off") {
					t.Fatalf("unexpected tokenizer rows %v", rows)
				}
				if mode == "off" {
					if kv.CommandCount() != 0 {
						t.Fatal("disabled staging used Kvrocks")
					}
				} else if len(kv.Keys()) != 3 {
					t.Fatalf("expected three vectors before indexing: %v", kv.Keys())
				}
				switch mode {
				case "cancel":
					cancel()
				case "missing-output":
					return nil, dsl, nil
				case "pipeline-error":
					return nil, "", errors.New("after tokenization")
				case "first-missing", "later-missing":
					for _, key := range kv.Keys() {
						if mode == "first-missing" || strings.HasSuffix(key, ":3") {
							kv.Del(key)
						}
					}
				}
				return payload, dsl, nil
			})
			var writes, deleted []string
			attempts := 0
			exec.WithInsertFunc(func(ctx context.Context, batch []map[string]any, _, _ string) ([]string, error) {
				attempts++
				for _, row := range batch {
					text := row["content_with_weight"].(string)
					var want any
					if text != "parent" && text != "<table></table>" {
						want = []float64{(5 + float64(len(text))) / 2, 0.125}
					}
					if !reflect.DeepEqual(row["q_2_vec"], want) {
						t.Fatalf("text %s: got %v want %v", text, row["q_2_vec"], want)
					}
				}
				if mode == "retry" && attempts == 1 {
					// A retry must reuse this loaded batch, not read it again.
					for _, key := range kv.Keys() {
						if strings.HasSuffix(key, ":0") {
							kv.Del(key)
						}
					}
					return nil, errors.New("retry")
				}
				if mode == "cancel-after-insert" {
					cancel()
				}
				if mode == "insert-error" {
					return nil, errors.New("unavailable")
				}
				for _, row := range batch {
					writes = append(writes, row["content_with_weight"].(string))
				}
				return nil, nil
			})
			exec.WithDeleteChunksFunc(func(_ context.Context, where map[string]any, _, _ string) (int64, error) {
				deleted = where["id"].([]string)
				return int64(len(writes)), nil
			})
			result, err := exec.Execute(ctx)
			if exec.vectorStage != nil {
				t.Fatal("executor retained staging state after Execute")
			}
			if strings.HasPrefix(mode, "cancel") && !errors.Is(err, context.Canceled) {
				t.Fatalf("expected cancellation: %v", err)
			}
			if len(kv.Keys()) != 0 {
				t.Fatalf("leaked stage keys: %v", kv.Keys())
			}
			switch mode {
			case "on", "off", "retry":
				wantWrites := []string{"a", "<table></table>", "ccc", "dddd", "parent"}
				if err != nil || result.ChunkCount != 4 || result.TokenConsumption != 4 || !slices.Equal(writes, wantWrites) {
					t.Fatalf("result=%+v writes=%v err=%v", result, writes, err)
				}
			case "later-missing", "cancel-after-insert", "cancel-later-read":
				if err == nil || attempts != 1 || !slices.Equal(deleted, []string{"a", "b"}) {
					t.Fatalf("err=%v attempts=%d deleted=%v", err, attempts, deleted)
				}
			case "insert-error":
				if err == nil || !strings.Contains(err.Error(), "rollback page 1 unconfirmed") ||
					attempts != chunkInsertAttempts || !slices.Equal(deleted, []string{"a", "b"}) {
					t.Fatalf("err=%v attempts=%d deleted=%v", err, attempts, deleted)
				}
			default:
				if err == nil || attempts != 0 || len(deleted) != 0 {
					t.Fatalf("err=%v attempts=%d deleted=%v", err, attempts, deleted)
				}
			}
		})
	}
}

// A delete-by-query sees only published batches. Model that boundary here so
// missing the pre-delete refresh cannot pass just by checking the delete IDs.
type deferredIndex struct {
	engine.DocEngine
	refreshed  string
	refreshCtx context.Context
	err        error
	check      func([]string) ([]string, error)
}

func (e *deferredIndex) RefreshChunkIndex(ctx context.Context, index string) error {
	e.refreshCtx = ctx
	e.refreshed = index
	return e.err
}

func (e *deferredIndex) MissingChunkIDs(_ context.Context, _ string, ids []string) ([]string, error) {
	return e.check(ids)
}

func newTestVectorStage(t *testing.T, rows int) *vectorstage.Run {
	t.Helper()
	client := vectorstage.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
	t.Cleanup(func() { client.Close() })
	stage := vectorstage.New(client)
	if rows > 0 {
		if err := stage.Begin(rows); err != nil {
			t.Fatal(err)
		}
	}
	return stage
}

func TestStagedRollbackRefreshesBeforeDelete(t *testing.T) {
	for _, mode := range []string{"off", "inline", "first-read", "later-read", "refresh-error"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			eng := &deferredIndex{}
			if mode == "refresh-error" {
				eng.err = errors.New("no refresh")
			}
			exec, err := NewPipelineExecutor(makeTaskCtx(), "flow", 2, &ingestion.Deps{Engine: eng})
			if err != nil {
				t.Fatal(err)
			}
			if mode == "inline" {
				exec.vectorStage = newTestVectorStage(t, 0)
			} else if mode != "off" {
				exec.vectorStage = newTestVectorStage(t, 3)
			}
			wantRefresh := mode == "later-read" || mode == "refresh-error"
			called := false
			exec.WithDeleteChunksFunc(func(ctx context.Context, _ map[string]any, index, _ string) (int64, error) {
				called = true
				if wantRefresh && ctx == eng.refreshCtx {
					t.Fatal("refresh and delete share the same time budget")
				}
				if (eng.refreshed == index) != wantRefresh || ctx.Err() != nil {
					t.Fatalf("refresh before delete: %q, index: %q, ctx: %v", eng.refreshed, index, ctx.Err())
				}
				return 1, nil
			})
			rows := []map[string]any{{"id": "first"}}
			if mode == "first-read" {
				rows = nil
			}
			ctx, cancel := context.WithCancel(ctx)
			cancel()
			err = exec.compensateFailedIndexWrite(ctx, rows)
			if !errors.Is(err, eng.err) || called != (len(rows) > 0) || (eng.refreshed != "") != wantRefresh {
				t.Fatalf("err=%v delete=%t refresh=%q", err, called, eng.refreshed)
			}
		})
	}
}

func TestStagedRollbackLargeDocument(t *testing.T) {
	const n = 70001
	eng := &deferredIndex{}
	exec, err := NewPipelineExecutor(makeTaskCtx(), "flow", 32, &ingestion.Deps{Engine: eng})
	if err != nil {
		t.Fatal(err)
	}
	exec.vectorStage = newTestVectorStage(t, n)
	ctx := t.Context()
	rows := make([]map[string]any, n)
	for i := range rows {
		rows[i] = map[string]any{"id": strconv.Itoa(i)}
	}
	rows = append(rows, rows[0], nil)
	deleted := 0
	exec.WithDeleteChunksFunc(func(ctx context.Context, where map[string]any, index, kb string) (int64, error) {
		ids := where["id"].([]string)
		if len(ids) > 4096 || eng.refreshed != index || kb != exec.taskCtx.Doc.KbID || where["kb_id"] != kb || ctx.Err() != nil {
			t.Fatalf("unexpected delete size=%d index=%s kb=%s", len(ids), index, kb)
		}
		for _, id := range ids {
			if id != strconv.Itoa(deleted) {
				t.Fatalf("unexpected id %s at %d", id, deleted)
			}
			deleted++
		}
		return int64(len(ids)), nil
	})
	if err := exec.compensateFailedIndexWrite(ctx, rows); err != nil || deleted != n {
		t.Fatalf("deleted=%d err=%v", deleted, err)
	}
}

func TestStagedRollbackContinuesAfterPageErrors(t *testing.T) {
	refreshErr := errors.New("refresh failed")
	firstErr, secondErr := errors.New("first page failed"), errors.New("second page failed")
	checkErr := errors.New("verification failed")
	ids := make([]string, 2*chunkRollbackBatchSize+1)
	for i := range ids {
		ids[i] = strconv.Itoa(i)
	}
	var attempted []string
	w := &chunkIndexWriter{
		rollbackIndex: &deferredIndex{err: refreshErr, check: func(page []string) ([]string, error) {
			// Only one row on the second failed page is confirmed absent.
			if page[0] == ids[chunkRollbackBatchSize] {
				return page[:1], nil
			}
			return nil, checkErr
		}},
		deleteFunc: func(_ context.Context, where map[string]any, _, _ string) (int64, error) {
			page := where["id"].([]string)
			attempted = append(attempted, page...)
			switch len(attempted) {
			case chunkRollbackBatchSize:
				return 0, firstErr
			case 2 * chunkRollbackBatchSize:
				return 1, secondErr
			}
			return int64(len(page)), nil
		},
	}
	var removed []string
	err := w.rollback(t.Context(), ids, true, func(page []string) { removed = append(removed, page...) })
	if !slices.Equal(removed, []string{ids[chunkRollbackBatchSize], ids[len(ids)-1]}) {
		t.Fatalf("unexpected tombstone IDs: %v", removed)
	}
	if !slices.Equal(attempted, ids) {
		t.Fatalf("attempted %d of %d IDs or deleted out of order", len(attempted), len(ids))
	}
	for _, want := range []error{refreshErr, firstErr, secondErr, checkErr} {
		if !errors.Is(err, want) {
			t.Errorf("rollback error %v does not include %v", err, want)
		}
	}
}

func TestStagedRollbackShortDelete(t *testing.T) {
	refreshErr := errors.New("refresh failed")
	ids := []string{"first", "second"}
	for _, tc := range []struct {
		name       string
		refreshErr error
		missing    []string
		wantErr    bool
	}{
		{"unpublished", refreshErr, ids[1:], true},
		{"still present", nil, ids[1:], true},
		{"never inserted", nil, ids, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := &chunkIndexWriter{
				rollbackIndex: &deferredIndex{err: tc.refreshErr, check: func([]string) ([]string, error) {
					return tc.missing, nil
				}},
				deleteFunc: func(context.Context, map[string]any, string, string) (int64, error) {
					return 1, nil
				},
			}
			var removed []string
			err := w.rollback(t.Context(), ids, true, func(page []string) { removed = append(removed, page...) })
			if (err != nil) != tc.wantErr || (tc.refreshErr != nil && !errors.Is(err, tc.refreshErr)) {
				t.Fatalf("rollback error=%v, wantErr=%t", err, tc.wantErr)
			}
			if !slices.Equal(removed, tc.missing) {
				t.Fatalf("tombstone IDs=%v, want %v", removed, tc.missing)
			}
			// Without history, distinguish a survivor from a row never written, too.
			if err := w.rollback(t.Context(), ids, true, nil); (err != nil) != tc.wantErr {
				t.Fatalf("rollback without history: %v, wantErr=%t", err, tc.wantErr)
			}
		})
	}
}

func TestRollbackWithoutVerifier(t *testing.T) {
	ids := []string{"first", "second"}
	for _, tc := range []struct {
		name    string
		staged  bool
		deleted int64
		wantErr bool
		removed []string
	}{
		{"none", true, 0, true, nil},
		{"partial", true, 1, true, nil},
		{"complete", true, 2, false, ids},
		{"staging off", false, 1, false, ids},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := &chunkIndexWriter{deleteFunc: func(context.Context, map[string]any, string, string) (int64, error) {
				return tc.deleted, nil
			}}
			var removed []string
			err := w.rollback(t.Context(), ids, tc.staged, func(page []string) { removed = append(removed, page...) })
			if (err != nil) != tc.wantErr || !slices.Equal(removed, tc.removed) {
				t.Fatalf("rollback error=%v, tombstone IDs=%v, wantErr=%t, want IDs=%v", err, removed, tc.wantErr, tc.removed)
			}
			if err := w.rollback(t.Context(), ids, tc.staged, nil); (err != nil) != tc.wantErr {
				t.Fatalf("rollback without history: %v, wantErr=%t", err, tc.wantErr)
			}
		})
	}
}

func TestStagedWriteRejectsMisalignedRows(t *testing.T) {
	rows := []map[string]any{{"chunk_order_int": 0}, {"chunk_order_int": 1}, {"chunk_order_int": 2}}
	stage := newTestVectorStage(t, len(rows))
	// A bad position in a later batch must prevent even the first insert.
	w := newChunkIndexWriter(func(context.Context, []map[string]any, string, string) ([]string, error) {
		t.Error("misaligned rows reached the index")
		return nil, nil
	}, "index", "kb", 1)
	for name, chunks := range map[string][]map[string]any{
		"empty":      nil,
		"filtered":   rows[:2],
		"reordered":  {rows[0], rows[2], rows[1]},
		"missing":    {rows[0], rows[1], {}},
		"fractional": {rows[0], rows[1], {"chunk_order_int": 2.5}},
	} {
		if attempted, err := w.Write(t.Context(), chunks, stage); err == nil || attempted != 0 {
			t.Errorf("%s: attempted=%d err=%v", name, attempted, err)
		}
	}
}

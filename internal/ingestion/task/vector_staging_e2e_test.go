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

//go:build e2e

package task

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"ragflow/internal/common"
	"ragflow/internal/engine"
	"ragflow/internal/engine/elasticsearch"
	"ragflow/internal/ingestion"
	"ragflow/internal/ingestion/vectorstage"
)

// Losing the second batch skips the final, refreshing insert. ES must not
// expose the first batch later, after the failure has already been reported.
func TestVectorStagingRollbackE2E(t *testing.T) {
	addr := os.Getenv("RAGFLOW_TEST_KVROCKS_ADDR")
	if addr == "" || os.Getenv(common.EnvESHost) == "" {
		t.Skip("set RAGFLOW_TEST_KVROCKS_ADDR and ES_HOST for isolated test services")
	}
	client := vectorstage.NewClient(&redis.Options{Addr: addr, Password: os.Getenv("RAGFLOW_TEST_KVROCKS_PASSWORD")})
	defer client.Close()
	tc := makeTaskCtx()
	tc.Tenant.ID = common.GenerateUUID()
	tc.KB.TenantID = tc.Tenant.ID
	eng, cleanup := setupTestDocEngine(t, engine.EngineElasticsearch, tc.Tenant.ID, tc.Doc.KbID)
	defer cleanup()
	es := eng.(*elasticsearch.Engine)
	rows := []map[string]any{
		{"id": "a", "text": "first", "chunk_order_int": 0},
		{"id": "b", "text": "second", "chunk_order_int": 1},
		{"id": "c", "text": "third", "chunk_order_int": 2},
	}
	// A previous parse already wrote the last ID. Neither fault may touch it.
	index := "ragflow_" + tc.Tenant.ID
	old := map[string]any{"id": "c", "kb_id": tc.Doc.KbID, "doc_id": tc.Doc.ID, "content_with_weight": "old", "q_2_vec": []float64{1, 1}}
	if _, err := eng.InsertChunks(t.Context(), []map[string]any{old}, index, tc.Doc.KbID, ""); err != nil {
		t.Fatal(err)
	}
	// Only the production pre-delete refresh may publish the first batch.
	if err := es.SetRefreshInterval(t.Context(), index, "-1"); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"missing", "cancel", "retry"} {
		if mode == "retry" {
			// The successful final insert uses refresh=wait_for.
			if err := es.SetRefreshInterval(t.Context(), index, "1s"); err != nil {
				t.Fatal(err)
			}
		}
		exec, err := NewPipelineExecutor(tc, "flow", 2, &ingestion.Deps{Engine: eng})
		if err != nil {
			t.Fatal(err)
		}
		stage := vectorstage.New(client)
		exec.vectorStage = stage
		ctx := t.Context()
		defer stage.Cleanup(ctx)
		if err := stage.Begin(len(rows)); err != nil {
			t.Fatal(err)
		}
		for i := range rows {
			if err := stage.Put(ctx, i, []float64{float64(i), 1}); err != nil {
				t.Fatal(err)
			}
		}
		if err := stage.Flush(ctx); err != nil {
			t.Fatal(err)
		}
		runCtx, cancel := context.WithCancel(ctx)
		if mode == "cancel" {
			client.AddHook(&cancelOnRead{cancel, 2})
		}
		if mode == "missing" {
			// Remove only this run's keys immediately after the real no-refresh write.
			insert := exec.indexWriter.insertFunc
			exec.indexWriter.insertFunc = func(ctx context.Context, batch []map[string]any, index, dataset string) ([]string, error) {
				ids, err := insert(ctx, batch, index, dataset)
				if err != nil {
					t.Fatal(err)
				}
				// A failed refresh must not make unpublished rows look deleted.
				missing, err := exec.indexWriter.rollbackIndex.MissingChunkIDs(ctx, index, []string{"a", "b", "absent"})
				if err != nil || len(missing) != 1 || missing[0] != "absent" {
					t.Fatalf("before refresh: missing=%v err=%v", missing, err)
				}
				return ids, stage.Cleanup(ctx)
			}
		}
		_, err = exec.processOutput(runCtx, map[string]any{"chunks": rows}, time.Now())
		cancel()
		switch mode {
		case "missing":
			if err == nil || !strings.Contains(err.Error(), "missing or corrupt vector at row 2") {
				t.Fatalf("expected second batch read failure, got %v", err)
			}
		case "cancel":
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("expected cancellation, got %v", err)
			}
		case "retry":
			if err != nil {
				t.Fatalf("retry: %v", err)
			}
		}
		if err := exec.indexWriter.rollbackIndex.RefreshChunkIndex(ctx, index); err != nil {
			t.Fatal(err)
		}
		for _, row := range rows {
			id := row["id"].(string)
			chunk, err := eng.GetChunk(ctx, index, id, []string{tc.Doc.KbID})
			want := mode == "retry" || id == "c"
			if err != nil || (chunk != nil) != want {
				t.Fatalf("mode=%s id=%s found=%v err=%v", mode, id, chunk != nil, err)
			}
			if id == "c" && (chunk.(map[string]any)["content_with_weight"] == "old") != (mode != "retry") {
				t.Fatalf("%s: wrong version of the last row: %v", mode, chunk)
			}
		}
	}
}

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

package task

import (
	"context"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"ragflow/internal/common"
	"ragflow/internal/engine/infinity"
	"ragflow/internal/ingestion"
	"ragflow/internal/server/config"
)

func TestPipelineExecutorCompensatesAcrossInfinityPages(t *testing.T) {
	uri := os.Getenv("RAGFLOW_INFINITY_URI")
	if uri == "" {
		t.Skip("RAGFLOW_INFINITY_URI is not set")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	eng, err := infinity.NewEngine(ctx, config.InfinityConfig{URI: uri, DBName: "default_db"})
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()
	task := makeTaskCtx()
	task.Tenant.ID = common.GenerateUUID()
	task.KB.TenantID = task.Tenant.ID
	task.Doc.KbID, task.KB.ID = "snapshot", "snapshot"
	svc, err := NewPipelineExecutor(task, "flow", 2, &ingestion.Deps{Engine: eng})
	if err != nil {
		t.Fatal(err)
	}
	index := svc.indexWriter.baseName
	defer func() {
		if err := eng.DropChunkStore(context.WithoutCancel(ctx), index, task.Doc.KbID); err != nil {
			t.Error(err)
		}
	}()
	if initial, err := svc.loadDocumentIndexState(ctx); err != nil || len(initial.ids) != 0 {
		t.Fatalf("expected empty initial snapshot, got %d rows, err=%v", len(initial.ids), err)
	}

	// Include hidden rows and span multiple Infinity result pages.
	vec := []float64{1, 2, 3, 4}
	rows := make([]map[string]any, 10001)
	for i := range rows {
		rows[i] = map[string]any{"id": fmt.Sprintf("old-%d", i), "doc_id": task.Doc.ID, "available_int": i % 2, "q_4_vec": vec}
	}
	for batch := range slices.Chunk(rows, 500) {
		if _, err := eng.InsertChunks(ctx, batch, index, task.Doc.KbID, "English"); err != nil {
			t.Fatal(err)
		}
	}
	previous, err := svc.loadDocumentIndexState(ctx)
	if err != nil || len(previous.ids) != len(rows) {
		t.Fatalf("snapshot has %d rows, want %d, err=%v", len(previous.ids), len(rows), err)
	}
	// The first batch succeeds. The second tries to replace an existing
	// ID using an embedding column the table does not have.
	_, writeErr := svc.processOutput(ctx, map[string]any{"chunks": []map[string]any{
		{"id": "old-0", "text": "replacement", "q_4_vec": vec},
		{"id": "new", "text": "new", "q_4_vec": vec},
		{"id": "old-1", "text": "bad replacement", "q_5_vec": []float64{1, 2, 3, 4, 5}},
	}}, time.Now())
	if writeErr == nil || !strings.Contains(writeErr.Error(), "insert chunk batch 2-3 after 3 attempts") {
		t.Fatalf("expected the second batch to exhaust retries, got %v", writeErr)
	}
	after, err := svc.loadDocumentIndexState(ctx)
	if err != nil || !maps.Equal(after.ids, previous.ids) {
		_, existing := after.ids["old-1"]
		_, added := after.ids["new"]
		t.Fatalf("after compensation: count=%d old-1=%t new=%t write=%v read=%v", len(after.ids), existing, added, writeErr, err)
	}
}

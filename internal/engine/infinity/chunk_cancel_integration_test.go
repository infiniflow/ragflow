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

package infinity

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"ragflow/internal/server/config"

	sdk "github.com/infiniflow/infinity-go-sdk"
)

// cancelAfterFirstErrContext reports cancellation starting with its second Err
// call, after InsertChunks has passed the pre-delete cancellation check.
type cancelAfterFirstErrContext struct {
	context.Context
	calls atomic.Int32
}

func (c *cancelAfterFirstErrContext) Err() error {
	if c.calls.Add(1) == 1 {
		return nil
	}
	return context.Canceled
}

func memoryCancelTestRow(id string) map[string]any {
	return map[string]any{
		"id":           id,
		"memory_id":    "mem",
		"message_type": "raw",
		"content":      "entity " + id,
		"q_2_vec":      []float64{0.1, 0.2},
	}
}

// TestInsertMemoryChunksKeepsEveryBatchAfterCancellation pins the memory
// replacement boundary: a lost lease must not stop insert batches after the
// old rows were deleted, or historical entity rows cannot be recovered.
func TestInsertMemoryChunksKeepsEveryBatchAfterCancellation(t *testing.T) {
	uri := os.Getenv("RAGFLOW_INFINITY_URI")
	if uri == "" {
		t.Skip("RAGFLOW_INFINITY_URI is not set")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	eng, err := NewEngine(ctx, config.InfinityConfig{URI: uri, DBName: "ragflow_memory_cancel_test"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = eng.Close() })

	baseName := fmt.Sprintf("memory_cancel_%d", time.Now().UnixNano())
	const datasetID = "ds"
	if err := eng.CreateChunkStore(ctx, baseName, datasetID, 2, "", ""); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, stop := context.WithTimeout(context.Background(), 15*time.Second)
		defer stop()
		if err := eng.DropChunkStore(cleanup, baseName, datasetID); err != nil {
			t.Error(err)
		}
	})

	if _, err := eng.InsertChunks(ctx, []map[string]any{memoryCancelTestRow("existing")}, baseName, datasetID, ""); err != nil {
		t.Fatal(err)
	}
	canceledCtx, cancelReplacement := context.WithCancel(ctx)
	cancelReplacement()
	if _, err := eng.InsertChunks(canceledCtx, []map[string]any{memoryCancelTestRow("existing")}, baseName, datasetID, ""); !errors.Is(err, context.Canceled) {
		t.Fatalf("InsertChunks with canceled context = %v, want context.Canceled", err)
	}
	const lastID = "row-8192"
	rows := make([]map[string]any, 0, infinityMaxInsertRows+1)
	rows = append(rows, memoryCancelTestRow("existing"))
	for i := 1; i <= infinityMaxInsertRows; i++ {
		rows = append(rows, memoryCancelTestRow(fmt.Sprintf("row-%d", i)))
	}
	if _, err := eng.InsertChunks(&cancelAfterFirstErrContext{Context: context.Background()}, rows, baseName, datasetID, ""); err != nil {
		t.Fatalf("InsertChunks after cancellation: %v", err)
	}

	db, release, err := eng.client.checkoutDatabase(ctx, "TestInsertMemoryChunksKeepsEveryBatchAfterCancellation")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	table, err := db.GetTable(buildChunkTableName(baseName, datasetID))
	if err != nil {
		t.Fatal(err)
	}
	result, err := table.Output([]string{"id"}).Filter(fmt.Sprintf("id IN ('existing', '%s')", lastID)).ToResult()
	if err != nil {
		t.Fatal(err)
	}
	qr, ok := result.(*sdk.QueryResult)
	if !ok {
		t.Fatalf("unexpected result type %T", result)
	}
	if got := len(qr.Data["id"]); got != 2 {
		t.Fatalf("kept %d of 2 checked rows after canceled replacement: %v", got, qr.Data["id"])
	}
}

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

package document

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"testing"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	enginetypes "ragflow/internal/engine/types"
	"ragflow/internal/entity"

	"gorm.io/gorm"
)

type zeroCountAvailabilityEngine struct {
	sourceAvailabilityDocEngine
	exists    bool
	existsErr error
}

// A stateful index fixture keeps successful batches when a later operation
// fails; a later database failure cannot undo those external writes.
type availabilityRecoveryEngine struct {
	fakeChatDocEngine
	rows          map[string]int
	updates       int
	failLastBatch bool
	onUpdate      func()
}

func (e *availabilityRecoveryEngine) ChunkStoreExists(context.Context, string, string) (bool, error) {
	return true, nil
}

func (e *availabilityRecoveryEngine) Search(_ context.Context, req *enginetypes.SearchRequest) (*enginetypes.SearchResult, error) {
	ids := make([]string, 0, len(e.rows))
	for id := range e.rows {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	rows := make([]map[string]any, 0)
	for i := req.Offset; i < min(req.Offset+req.Limit, len(ids)); i++ {
		rows = append(rows, map[string]any{"id": ids[i], "available_int": e.rows[ids[i]]})
	}
	return &enginetypes.SearchResult{Chunks: rows, Total: int64(len(ids))}, nil
}

func (e *availabilityRecoveryEngine) UpdateChunks(_ context.Context, condition, values map[string]any, _, _ string) error {
	e.updates++
	if e.onUpdate != nil {
		fn := e.onUpdate
		e.onUpdate = nil
		fn()
	}
	ids := condition["id"].([]string)
	if e.failLastBatch && len(ids) == 1 && values["available_int"].(int) == 0 {
		return errors.New("injected index batch failure")
	}
	for _, id := range ids {
		e.rows[id] = values["available_int"].(int)
	}
	return nil
}

func setAvailabilityThroughEntry(ctx context.Context, svc *DocumentService, entry, status string) error {
	if entry == "batch" {
		_, _, err := svc.BatchUpdateDocumentStatus(ctx, "kb-1", status, []string{"doc-1"})
		return err
	}
	enabled, _ := strconv.Atoi(status)
	_, _, err := svc.UpdateDatasetDocument(ctx, "kb-1", "doc-1", &UpdateDatasetDocumentRequest{Enabled: &enabled}, map[string]bool{"enabled": true})
	return err
}

func TestDocumentAvailabilityKeepsManualChunkSwitches(t *testing.T) {
	for _, entry := range []string{"single", "batch"} {
		t.Run(entry, func(t *testing.T) {
			db := setupServiceTestDB(t)
			pushServiceDB(t, db)
			insertTestKB(t, "kb-1", "tenant-1", 1, 0, 2)
			insertTestDoc(t, "doc-1", "kb-1", 0, 2)
			eng := &availabilityRecoveryEngine{rows: map[string]int{"hidden": 0, "visible": 1}}
			svc := testDocumentService(t)
			svc.docEngine = eng
			if err := setAvailabilityThroughEntry(documentTestContext(t.Context()), svc, entry, "1"); err != nil {
				t.Fatal(err)
			}
			if eng.updates != 0 || eng.rows["hidden"] != 0 {
				t.Fatalf("repeat enable rewrote chunks: %v", eng.rows)
			}
		})
	}
}

func TestDocumentAvailabilityRepeatingDisableHidesStaleChunks(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 1, 0, 0)
	insertTestDoc(t, "doc-1", "kb-1", 0, 0)
	if err := db.Model(&entity.Document{}).Where("id = ?", "doc-1").Update("status", "0").Error; err != nil {
		t.Fatal(err)
	}
	eng := &availabilityRecoveryEngine{rows: map[string]int{"late": 1}}
	svc := testDocumentService(t)
	svc.docEngine = eng
	if err := setAvailabilityThroughEntry(documentTestContext(t.Context()), svc, "batch", "0"); err != nil {
		t.Fatal(err)
	}
	if eng.rows["late"] != 0 {
		t.Fatal("the disabled document still has a visible chunk")
	}
}

// A committed index write may precede the count update. A failed switch
// has to compensate those chunks too, including a partially applied prefix.
func TestDocumentAvailabilityRecoversAfterPartialFailure(t *testing.T) {
	for _, failure := range []string{"index_batch", "database_update", "new_task", "retried_task", "canceled"} {
		t.Run(failure, func(t *testing.T) {
			db := setupServiceTestDB(t)
			pushServiceDB(t, db)
			count := int64(sourceChunkAvailabilityBatchSize + 1)
			if failure == "database_update" {
				count = 0 // The counter update is still pending.
			}
			insertTestKB(t, "kb-1", "tenant-1", 1, 0, count)
			insertTestDoc(t, "doc-1", "kb-1", 0, count)
			eng := &availabilityRecoveryEngine{rows: make(map[string]int)}
			for i := range sourceChunkAvailabilityBatchSize + 1 {
				eng.rows[fmt.Sprintf("chunk-%04d", i)] = 1
			}
			svc := testDocumentService(t)
			svc.docEngine = eng
			ctx, cancel := context.WithCancel(documentTestContext(t.Context()))
			defer cancel()
			switch failure {
			case "canceled":
				eng.onUpdate = cancel
			case "index_batch":
				eng.failLastBatch = true
			case "database_update":
				if err := db.Callback().Update().Before("gorm:update").Register("test:failed_status_update", func(tx *gorm.DB) {
					tx.AddError(errors.New("injected database update failure"))
				}); err != nil {
					t.Fatal(err)
				}
			case "new_task":
				eng.onUpdate = func() {
					insertTestIngestionTaskWithStatus(t, "task-1", "user-1", "doc-1", "kb-1", common.CREATED)
				}
			case "retried_task":
				// A retry may already have returned to the same terminal status.
				insertTestIngestionTaskWithStatus(t, "task-1", "user-1", "doc-1", "kb-1", common.FAILED)
				eng.onUpdate = func() {
					if err := db.Model(&entity.IngestionTask{}).Where("id = ?", "task-1").Update("pipeline_log_id", "another-run").Error; err != nil {
						t.Fatal(err)
					}
				}
			}
			if err := setAvailabilityThroughEntry(ctx, svc, "batch", "0"); err == nil {
				t.Fatal("switch unexpectedly succeeded")
			}
			doc, err := dao.NewDocumentDAO().GetByID(t.Context(), db, "doc-1")
			if err != nil {
				t.Fatal(err)
			}
			if *doc.Status != "1" || eng.updates < 2 {
				t.Fatalf("status=%s updates=%d, want a compensated write", *doc.Status, eng.updates)
			}
			for id, available := range eng.rows {
				if available != 1 {
					t.Fatalf("%s was not restored", id)
				}
			}
		})
	}
}

func (e *zeroCountAvailabilityEngine) ChunkStoreExists(context.Context, string, string) (bool, error) {
	return e.exists, e.existsErr
}

// Index rows can be visible before the ingestor applies its source counters.
func TestBatchAvailabilityDoesNotTrustPendingChunkCounts(t *testing.T) {
	for _, mode := range []string{"indexed_before_counts", "empty_index", "index_check_failed"} {
		t.Run(mode, func(t *testing.T) {
			db := setupServiceTestDB(t)
			pushServiceDB(t, db)
			insertTestKB(t, "kb-1", "tenant-1", 1, 0, 0)
			insertTestDoc(t, "doc-1", "kb-1", 0, 0)
			if err := db.Model(&entity.Document{}).Where("id = ?", "doc-1").Update("status", "1").Error; err != nil {
				t.Fatal(err)
			}
			eng := &zeroCountAvailabilityEngine{exists: mode == "indexed_before_counts"}
			if mode == "index_check_failed" {
				eng.existsErr = errors.New("index unavailable")
			}
			svc := testDocumentService(t)
			svc.docEngine = eng
			_, code, err := svc.BatchUpdateDocumentStatus(documentTestContext(t.Context()), "kb-1", "0", []string{"doc-1"})
			doc, loadErr := dao.NewDocumentDAO().GetByID(t.Context(), db, "doc-1")
			if loadErr != nil {
				t.Fatal(loadErr)
			}
			if mode == "index_check_failed" {
				if err == nil || *doc.Status != "1" {
					t.Fatalf("failed storage check acknowledged or changed status: code=%d err=%v status=%v", code, err, *doc.Status)
				}
				return
			}
			if err != nil || code != common.CodeSuccess || *doc.Status != "0" {
				t.Fatalf("disable failed: code=%d err=%v status=%v", code, err, *doc.Status)
			}
			wantUpdates := 0
			if eng.exists {
				wantUpdates = 1
			}
			if len(eng.updateConditions) != wantUpdates {
				t.Fatalf("visibility updates=%d, want %d regardless of pending zero counters", len(eng.updateConditions), wantUpdates)
			}
		})
	}
}

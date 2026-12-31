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
	probes    int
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

func setAvailabilityThroughEntry(ctx context.Context, svc *DocumentService, entry, status string) (common.ErrorCode, error) {
	if entry == "batch" {
		_, code, err := svc.BatchUpdateDocumentStatus(ctx, "kb-1", status, []string{"doc-1"})
		return code, err
	}
	enabled, _ := strconv.Atoi(status)
	_, code, err := svc.UpdateDatasetDocument(ctx, "kb-1", "doc-1", &UpdateDatasetDocumentRequest{Enabled: &enabled}, map[string]bool{"enabled": true})
	return code, err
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
			if _, err := setAvailabilityThroughEntry(documentTestContext(t.Context()), svc, entry, "1"); err != nil {
				t.Fatal(err)
			}
			if eng.updates != 0 || eng.rows["hidden"] != 0 {
				t.Fatalf("repeat enable rewrote chunks: %v", eng.rows)
			}
		})
	}
}

func TestDocumentAvailabilityRepeatedDisableSkipsChunkWrites(t *testing.T) {
	for _, entry := range []string{"single", "batch"} {
		t.Run(entry, func(t *testing.T) {
			db := setupServiceTestDB(t)
			pushServiceDB(t, db)
			insertTestKB(t, "kb-1", "tenant-1", 1, 0, 0)
			insertTestDoc(t, "doc-1", "kb-1", 0, 0)
			if err := db.Model(&entity.Document{}).Where("id = ?", "doc-1").Update("status", "0").Error; err != nil {
				t.Fatal(err)
			}
			eng := &zeroCountAvailabilityEngine{exists: true}
			svc := testDocumentService(t)
			svc.docEngine = eng
			if _, err := setAvailabilityThroughEntry(documentTestContext(t.Context()), svc, entry, "0"); err != nil {
				t.Fatal(err)
			}
			if eng.probes != 0 || len(eng.updateConditions) != 0 {
				t.Fatalf("repeat disable probed %d times and wrote %d updates", eng.probes, len(eng.updateConditions))
			}
		})
	}
}

// A committed index write may precede the count update. A failed switch
// has to compensate those chunks too, including a partially applied prefix.
func TestDocumentAvailabilityRecoversAfterPartialFailure(t *testing.T) {
	for _, failure := range []string{"index_batch", "database_update", "canceled"} {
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
			}
			if _, err := setAvailabilityThroughEntry(ctx, svc, "batch", "0"); err == nil {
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

func (e *zeroCountAvailabilityEngine) ChunkStoreExists(_ context.Context, indexName, datasetID string) (bool, error) {
	e.probes++
	if indexName != "ragflow_tenant-1" || datasetID != "kb-1" {
		return false, fmt.Errorf("unexpected store %s/%s", indexName, datasetID)
	}
	return e.exists, e.existsErr
}

// Index rows can be visible before the ingestor applies its source counters.
func TestBatchAvailabilityDoesNotTrustPendingChunkCounts(t *testing.T) {
	for _, entry := range []string{"single", "batch"} {
		for _, mode := range []string{"indexed_before_counts", "empty_index", "index_check_failed"} {
			t.Run(entry+"/"+mode, func(t *testing.T) {
				db := setupServiceTestDB(t)
				pushServiceDB(t, db)
				insertTestKB(t, "kb-1", "tenant-1", 1, 0, 0)
				insertTestDoc(t, "doc-1", "kb-1", 0, 0)
				eng := &zeroCountAvailabilityEngine{exists: mode == "indexed_before_counts"}
				if mode == "index_check_failed" {
					eng.existsErr = errors.New("index unavailable")
				}
				svc := testDocumentService(t)
				svc.docEngine = eng
				code, err := setAvailabilityThroughEntry(documentTestContext(t.Context()), svc, entry, "0")
				if eng.probes != 1 {
					t.Fatalf("store probes=%d, want 1", eng.probes)
				}
				doc, loadErr := dao.NewDocumentDAO().GetByID(t.Context(), db, "doc-1")
				if loadErr != nil {
					t.Fatal(loadErr)
				}
				if mode == "index_check_failed" {
					if code != common.CodeServerError || !errors.Is(err, eng.existsErr) || *doc.Status != "1" || len(eng.updateConditions) != 0 {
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
					if len(eng.updateValues) != 1 || eng.updateValues[0]["available_int"] != 0 {
						t.Fatalf("expected a visibility write to 0, got %v", eng.updateValues)
					}
				}
				if len(eng.updateConditions) != wantUpdates {
					t.Fatalf("visibility updates=%d, want %d regardless of pending zero counters", len(eng.updateConditions), wantUpdates)
				}
			})
		}
	}
}

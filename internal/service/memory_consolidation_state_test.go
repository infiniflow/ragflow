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

package service

import (
	"testing"
	"time"

	"gorm.io/gorm"

	"ragflow/internal/dao"
	"ragflow/internal/entity"
)

// consolidationState loads the state row the reconciler and the extraction both
// write to.
func consolidationState(t *testing.T, db *gorm.DB, memoryID string) *entity.MemoryConsolidation {
	t.Helper()
	state, err := dao.NewMemoryConsolidationDAO().Get(t.Context(), db, memoryID)
	if err != nil {
		t.Fatalf("load consolidation state of %s: %v", memoryID, err)
	}
	return state
}

// backdateConsolidationState moves the row's write clock, which is what the
// reconciler ages it by.
func backdateConsolidationState(t *testing.T, db *gorm.DB, memoryID string, at time.Time) {
	t.Helper()
	if err := db.Model(&entity.MemoryConsolidation{}).Where("memory_id = ?", memoryID).
		Updates(map[string]interface{}{"update_time": at.UnixMilli(), "update_date": at}).Error; err != nil {
		t.Fatalf("backdate state %s: %v", memoryID, err)
	}
}

// seedExtractTask leaves a live extraction task on the memory, the shape a
// memory has while its windows are still being compiled.
func seedExtractTask(t *testing.T, db *gorm.DB, taskID, memoryID string, state entity.MemoryTaskState) {
	t.Helper()
	if err := db.Create(&entity.MemoryTask{
		TaskID: taskID, MemoryID: memoryID, Kind: entity.MemoryTaskKindExtract,
		State: state, Input: entity.JSONMap{"memory_id": memoryID},
	}).Error; err != nil {
		t.Fatalf("seed extract task %s: %v", taskID, err)
	}
}

// TestReconcileParksConsolidationWhileExtractionRuns pins the rule that caused
// the endless pass: a memory whose extraction is still queued must not get a
// consolidation task, because that pass would read a row set that is about to
// change and be owed another one for as long as the extraction lasts. The row
// is parked instead, and a later scan can recover it when extraction ends.
func TestReconcileParksConsolidationWhileExtractionRuns(t *testing.T) {
	now := time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)
	pinMemoryNow(t, now)
	db := setupConsolidationTestDB(t)
	stateDAO := dao.NewMemoryConsolidationDAO()

	if err := stateDAO.Request(t.Context(), db, "mem-1", now.Add(-time.Hour)); err != nil {
		t.Fatalf("Request: %v", err)
	}
	backdateConsolidationState(t, db, "mem-1", now.Add(-time.Hour))
	seedExtractTask(t, db, "extract-1", "mem-1", entity.MemoryTaskStatePending)

	svc := NewMemoryMessageService(NewMemoryService(db, &consolidationDocEngine{rows: consolidationTestRows(1)}))
	if err := svc.ReconcileMemoryConsolidations(t.Context(), 10); err != nil {
		t.Fatalf("ReconcileMemoryConsolidations: %v", err)
	}

	var tasks []entity.MemoryTask
	if err := db.Where("kind = ?", entity.MemoryTaskKindConsolidate).Find(&tasks).Error; err != nil {
		t.Fatalf("load consolidation tasks: %v", err)
	}
	if len(tasks) != 0 {
		t.Fatalf("queued %d consolidation task(s) while extraction was running, want 0", len(tasks))
	}
	if state := consolidationState(t, db, "mem-1"); state.Status != entity.MemoryConsolidationWaiting {
		t.Fatalf("state = %s, want %s", state.Status, entity.MemoryConsolidationWaiting)
	}

	// Once the extraction is gone the row is queueable again: the park is a
	// wait, not a verdict.
	if err := db.Model(&entity.MemoryTask{}).Where("task_id = ?", "extract-1").
		Update("state", entity.MemoryTaskStateCompleted).Error; err != nil {
		t.Fatalf("finish extract task: %v", err)
	}
	backdateConsolidationState(t, db, "mem-1", now.Add(-time.Hour))
	if err := svc.ReconcileMemoryConsolidations(t.Context(), 10); err != nil {
		t.Fatalf("ReconcileMemoryConsolidations after extraction: %v", err)
	}
	if err := db.Where("kind = ?", entity.MemoryTaskKindConsolidate).Find(&tasks).Error; err != nil {
		t.Fatalf("reload consolidation tasks: %v", err)
	}
	if len(tasks) != 1 {
		t.Fatalf("queued %d consolidation task(s) after extraction finished, want 1", len(tasks))
	}
}

// TestReconcileBacksOffAFailedPass pins the retry schedule: a failure waits
// 30s, then a minute, then two, and the timer is not allowed to retry a
// poisoned row every cycle.
func TestReconcileBacksOffAFailedPass(t *testing.T) {
	now := time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)
	pinMemoryNow(t, now)
	db := setupConsolidationTestDB(t)
	stateDAO := dao.NewMemoryConsolidationDAO()

	if err := stateDAO.Request(t.Context(), db, "mem-1", now.Add(-time.Hour)); err != nil {
		t.Fatalf("Request: %v", err)
	}
	if err := stateDAO.Save(t.Context(), db, &entity.MemoryConsolidation{MemoryID: "mem-1", Status: entity.MemoryConsolidationFailed, LastError: "upstream 429"}, now.Add(-10*time.Second)); err != nil {
		t.Fatalf("MarkFailed: %v", err)
	}
	// Five failures put the next attempt eight minutes out, which is the range
	// where the backoff actually governs: below the five-minute stale window the
	// reconciler would not have looked at the row at all.
	if err := db.Model(&entity.MemoryConsolidation{}).Where("memory_id = ?", "mem-1").
		Update("attempt_count", 5).Error; err != nil {
		t.Fatalf("set attempt count: %v", err)
	}
	backdateConsolidationState(t, db, "mem-1", now.Add(-6*time.Minute))

	svc := NewMemoryMessageService(NewMemoryService(db, &consolidationDocEngine{rows: consolidationTestRows(1)}))
	if err := svc.ReconcileMemoryConsolidations(t.Context(), 10); err != nil {
		t.Fatalf("ReconcileMemoryConsolidations: %v", err)
	}
	var tasks []entity.MemoryTask
	if err := db.Where("kind = ?", entity.MemoryTaskKindConsolidate).Find(&tasks).Error; err != nil {
		t.Fatalf("load tasks: %v", err)
	}
	if len(tasks) != 0 {
		t.Fatalf("queued %d task(s) inside the backoff window, want 0", len(tasks))
	}

	// Past the eight-minute backoff the attempt is due.
	backdateConsolidationState(t, db, "mem-1", now.Add(-9*time.Minute))
	if err := svc.ReconcileMemoryConsolidations(t.Context(), 10); err != nil {
		t.Fatalf("ReconcileMemoryConsolidations after backoff: %v", err)
	}
	if err := db.Where("kind = ?", entity.MemoryTaskKindConsolidate).Find(&tasks).Error; err != nil {
		t.Fatalf("reload tasks: %v", err)
	}
	if len(tasks) != 1 {
		t.Fatalf("queued %d task(s) once the backoff elapsed, want 1", len(tasks))
	}
}

// TestReconcileRetiresAnExhaustedPass pins the terminal state: a row that has
// failed the whole budget stops being scheduled, and its error stays visible.
func TestReconcileRetiresAnExhaustedPass(t *testing.T) {
	now := time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)
	pinMemoryNow(t, now)
	db := setupConsolidationTestDB(t)
	stateDAO := dao.NewMemoryConsolidationDAO()

	if err := stateDAO.Request(t.Context(), db, "mem-1", now.Add(-time.Hour)); err != nil {
		t.Fatalf("Request: %v", err)
	}
	if err := db.Model(&entity.MemoryConsolidation{}).Where("memory_id = ?", "mem-1").
		Updates(map[string]interface{}{
			"status":        entity.MemoryConsolidationFailed,
			"attempt_count": memoryTaskMaxAttempts,
			"last_error":    "merge prompt kept failing",
		}).Error; err != nil {
		t.Fatalf("seed exhausted row: %v", err)
	}
	backdateConsolidationState(t, db, "mem-1", now.Add(-24*time.Hour))

	svc := NewMemoryMessageService(NewMemoryService(db, &consolidationDocEngine{}))
	if err := svc.ReconcileMemoryConsolidations(t.Context(), 10); err != nil {
		t.Fatalf("ReconcileMemoryConsolidations: %v", err)
	}
	var tasks []entity.MemoryTask
	if err := db.Where("kind = ?", entity.MemoryTaskKindConsolidate).Find(&tasks).Error; err != nil {
		t.Fatalf("load tasks: %v", err)
	}
	if len(tasks) != 0 {
		t.Fatalf("queued %d task(s) for an exhausted row, want 0", len(tasks))
	}
	state := consolidationState(t, db, "mem-1")
	if state.Status != entity.MemoryConsolidationExhausted {
		t.Fatalf("state = %s, want %s", state.Status, entity.MemoryConsolidationExhausted)
	}
	if state.LastError == "" {
		t.Fatal("retiring the row dropped the reason")
	}

	// A row that is no longer listed cannot be re-queued by the next cycle.
	if err := svc.ReconcileMemoryConsolidations(t.Context(), 10); err != nil {
		t.Fatalf("second ReconcileMemoryConsolidations: %v", err)
	}
	if err := db.Where("kind = ?", entity.MemoryTaskKindConsolidate).Find(&tasks).Error; err != nil {
		t.Fatalf("reload tasks: %v", err)
	}
	if len(tasks) != 0 {
		t.Fatalf("an exhausted row was queued again (%d tasks)", len(tasks))
	}
}

// TestNewFactsResetTheRetryBudget pins the recovery path: new extraction is new
// input, so the row goes back to pending with a fresh budget instead of
// staying retired or inheriting the old attempt count.
func TestNewFactsResetTheRetryBudget(t *testing.T) {
	now := time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)
	pinMemoryNow(t, now)
	db := setupConsolidationTestDB(t)
	stateDAO := dao.NewMemoryConsolidationDAO()

	if err := stateDAO.Request(t.Context(), db, "mem-1", now); err != nil {
		t.Fatalf("Request: %v", err)
	}
	if err := db.Model(&entity.MemoryConsolidation{}).Where("memory_id = ?", "mem-1").
		Updates(map[string]interface{}{
			"status":        entity.MemoryConsolidationExhausted,
			"attempt_count": memoryTaskMaxAttempts,
			"last_error":    "gave up",
		}).Error; err != nil {
		t.Fatalf("seed exhausted row: %v", err)
	}

	svc := NewMemoryMessageService(NewMemoryService(db, &consolidationDocEngine{}))
	seedStoredRecovery(t, db, "new-facts", true)
	if _, err := svc.HandleSaveToMemoryTask(t.Context(), "new-facts", "w"); err != nil {
		t.Fatal(err)
	}
	state := consolidationState(t, db, "mem-1")
	if state.Status != entity.MemoryConsolidationPending {
		t.Fatalf("state = %s, want %s", state.Status, entity.MemoryConsolidationPending)
	}
	if state.AttemptCount != 0 {
		t.Fatalf("attempt_count = %d, want 0 after promotion", state.AttemptCount)
	}
	if state.LastError != "" {
		t.Fatalf("last_error = %q, want it cleared", state.LastError)
	}
}

// TestMarkConsolidatedClearsTheRetryBudget pins that the budget measures one
// failing streak. Without the reset a memory that failed a few times over its
// life would be retired while healthy.
func TestMarkConsolidatedClearsTheRetryBudget(t *testing.T) {
	now := time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)
	pinMemoryNow(t, now)
	db := setupConsolidationTestDB(t)
	stateDAO := dao.NewMemoryConsolidationDAO()

	if err := stateDAO.Request(t.Context(), db, "mem-1", now); err != nil {
		t.Fatalf("Request: %v", err)
	}
	if err := db.Model(&entity.MemoryConsolidation{}).Where("memory_id = ?", "mem-1").
		Update("attempt_count", 3).Error; err != nil {
		t.Fatalf("set attempt count: %v", err)
	}
	if err := stateDAO.Save(t.Context(), db, &entity.MemoryConsolidation{MemoryID: "mem-1", Status: entity.MemoryConsolidationIdle}, now); err != nil {
		t.Fatalf("MarkConsolidated: %v", err)
	}
	if state := consolidationState(t, db, "mem-1"); state.AttemptCount != 0 {
		t.Fatalf("attempt_count = %d after a successful pass, want 0", state.AttemptCount)
	}
}

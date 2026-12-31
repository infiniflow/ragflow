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

package dao

import (
	"testing"
	"time"

	"ragflow/internal/entity"
	"ragflow/internal/testutil"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

// setupMemoryTaskTestDB creates an isolated SQLite store for DAO tests.
func setupMemoryTaskTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: testutil.NewDBLogger()})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err = db.AutoMigrate(&entity.Task{}, &entity.MemoryTask{}); err != nil {
		t.Fatalf("auto-migrate memory tasks: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("get sql database: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	return db
}

// newMemoryTaskPair returns matching UI and execution records.
func newMemoryTaskPair(taskID string) (*entity.Task, *entity.MemoryTask) {
	progressMsg := ""
	task := &entity.Task{
		ID:          taskID,
		DocID:       "memory-1",
		TaskType:    "memory",
		ProgressMsg: &progressMsg,
	}
	memoryTask := &entity.MemoryTask{
		TaskID:   taskID,
		MemoryID: "memory-1",
		Kind:     entity.MemoryTaskKindExtract,
		SourceID: 42,
		Input: entity.JSONMap{
			"user_id":    "user-1",
			"user_input": "remember this",
		},
		State:     entity.MemoryTaskStatePending,
		LastError: "",
	}
	return task, memoryTask
}

// TestMemoryTaskDAOCreateWithTaskIsAtomic verifies a failed execution-record
// insert rolls back the generic task insert.
func TestMemoryTaskDAOCreateWithTaskIsAtomic(t *testing.T) {
	db := setupMemoryTaskTestDB(t)
	dao := NewMemoryTaskDAO()

	_, existing := newMemoryTaskPair("task-1")
	if err := db.Create(existing).Error; err != nil {
		t.Fatalf("seed memory task: %v", err)
	}
	task, memoryTask := newMemoryTaskPair("task-1")
	if err := dao.CreateWithTask(t.Context(), db, task, memoryTask); err == nil {
		t.Fatal("CreateWithTask error = nil, want duplicate-key error")
	}

	var taskCount int64
	if err := db.Model(&entity.Task{}).Where("id = ?", task.ID).Count(&taskCount).Error; err != nil {
		t.Fatalf("count generic tasks: %v", err)
	}
	if taskCount != 0 {
		t.Fatalf("generic task count = %d, want transaction rollback", taskCount)
	}
}

// TestMemoryTaskDAOClaimRenewAndRetry verifies lease exclusion, renewal, and
// retry-time admission.
func TestMemoryTaskDAOClaimRenewAndRetry(t *testing.T) {
	db := setupMemoryTaskTestDB(t)
	dao := NewMemoryTaskDAO()
	task, memoryTask := newMemoryTaskPair("task-1")
	if err := dao.CreateWithTask(t.Context(), db, task, memoryTask); err != nil {
		t.Fatalf("CreateWithTask: %v", err)
	}

	now := time.Date(2026, 9, 10, 12, 0, 0, 0, time.UTC)
	claimed, acquired, err := dao.Claim(t.Context(), db, task.ID, "worker-1", now, time.Minute, 10)
	if err != nil || !acquired {
		t.Fatalf("Claim acquired=%v err=%v, want acquired", acquired, err)
	}
	if claimed.AttemptCount != 1 || claimed.LeaseOwner != "worker-1" {
		t.Fatalf("claimed task = %+v, want attempt 1 owned by worker-1", claimed)
	}

	if _, acquired, err = dao.Claim(t.Context(), db, task.ID, "worker-2", now.Add(30*time.Second), time.Minute, 10); err != nil || acquired {
		t.Fatalf("duplicate Claim acquired=%v err=%v, want live lease rejection", acquired, err)
	}
	if renewed, renewErr := dao.RenewLease(t.Context(), db, task.ID, "worker-1", func() time.Time { return now.Add(30 * time.Second) }, time.Minute); renewErr != nil || renewed.IsZero() {
		t.Fatalf("RenewLease renewed=%v err=%v, want renewed", renewed, renewErr)
	}

	retryAt := now.Add(2 * time.Minute)
	if scheduled, scheduleErr := dao.ScheduleRetry(t.Context(), db, task.ID, "worker-1", now.Add(30*time.Second), retryAt, "temporary failure"); scheduleErr != nil || !scheduled {
		t.Fatalf("ScheduleRetry scheduled=%v err=%v, want scheduled", scheduled, scheduleErr)
	}
	if _, acquired, err = dao.Claim(t.Context(), db, task.ID, "worker-2", retryAt.Add(-time.Second), time.Minute, 10); err != nil || acquired {
		t.Fatalf("early retry Claim acquired=%v err=%v, want not due", acquired, err)
	}
	claimed, acquired, err = dao.Claim(t.Context(), db, task.ID, "worker-2", retryAt, time.Minute, 10)
	if err != nil || !acquired {
		t.Fatalf("due retry Claim acquired=%v err=%v, want acquired", acquired, err)
	}
	if claimed.AttemptCount != 2 || claimed.LeaseOwner != "worker-2" {
		t.Fatalf("retried task = %+v, want attempt 2 owned by worker-2", claimed)
	}
}

// TestMemoryTaskDAOClaimAfterLeaseExpiry verifies a crashed worker cannot
// strand a task after its durable lease expires.
func TestMemoryTaskDAOClaimAfterLeaseExpiry(t *testing.T) {
	db := setupMemoryTaskTestDB(t)
	dao := NewMemoryTaskDAO()
	task, memoryTask := newMemoryTaskPair("task-expired-lease")
	if err := dao.CreateWithTask(t.Context(), db, task, memoryTask); err != nil {
		t.Fatalf("CreateWithTask: %v", err)
	}

	now := time.Date(2026, 9, 10, 12, 0, 0, 0, time.UTC)
	leaseTTL := time.Minute
	if _, acquired, err := dao.Claim(t.Context(), db, task.ID, "worker-1", now, leaseTTL, 10); err != nil || !acquired {
		t.Fatalf("first Claim acquired=%v err=%v, want acquired", acquired, err)
	}
	if _, acquired, err := dao.Claim(t.Context(), db, task.ID, "worker-2", now.Add(leaseTTL-time.Second), leaseTTL, 10); err != nil || acquired {
		t.Fatalf("live-lease Claim acquired=%v err=%v, want rejected", acquired, err)
	}
	claimed, acquired, err := dao.Claim(t.Context(), db, task.ID, "worker-2", now.Add(leaseTTL), leaseTTL, 10)
	if err != nil || !acquired {
		t.Fatalf("expired-lease Claim acquired=%v err=%v, want acquired", acquired, err)
	}
	if claimed.LeaseOwner != "worker-2" || claimed.AttemptCount != 2 {
		t.Fatalf("reclaimed task owner/attempt = %q/%d, want worker-2/2", claimed.LeaseOwner, claimed.AttemptCount)
	}
}

// TestMemoryTaskDAOExpiredLeaseCannotRecordFailure verifies a stale worker
// cannot schedule a retry or mark a task failed after its lease expires.
func TestMemoryTaskDAOExpiredLeaseCannotRecordFailure(t *testing.T) {
	db := setupMemoryTaskTestDB(t)
	dao := NewMemoryTaskDAO()
	task, memoryTask := newMemoryTaskPair("task-expired-failure")
	if err := dao.CreateWithTask(t.Context(), db, task, memoryTask); err != nil {
		t.Fatalf("CreateWithTask: %v", err)
	}

	now := time.Date(2026, 9, 10, 12, 0, 0, 0, time.UTC)
	leaseTTL := time.Minute
	if _, acquired, err := dao.Claim(t.Context(), db, task.ID, "worker-1", now, leaseTTL, 10); err != nil || !acquired {
		t.Fatalf("Claim acquired=%v err=%v, want acquired", acquired, err)
	}
	expiredAt := now.Add(leaseTTL)
	if scheduled, err := dao.ScheduleRetry(t.Context(), db, task.ID, "worker-1", expiredAt, expiredAt.Add(time.Minute), "temporary failure"); err != nil || scheduled {
		t.Fatalf("ScheduleRetry scheduled=%v err=%v, want expired lease rejection", scheduled, err)
	}
	if failed, err := dao.MarkFailed(t.Context(), db, task.ID, "worker-1", "permanent failure", expiredAt); err != nil || failed {
		t.Fatalf("MarkFailed failed=%v err=%v, want expired lease rejection", failed, err)
	}

	stored, err := dao.GetByID(t.Context(), db, task.ID)
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	if stored.State != entity.MemoryTaskStatePending || stored.LeaseOwner != "worker-1" || stored.NextRetryAt != nil || stored.LastError != "" {
		t.Fatalf("memory task changed after expired-lease updates: %+v", stored)
	}
	var genericTask entity.Task
	if err = db.First(&genericTask, "id = ?", task.ID).Error; err != nil {
		t.Fatalf("load generic task: %v", err)
	}
	if genericTask.Progress != 0 {
		t.Fatalf("generic task progress = %v, want unchanged", genericTask.Progress)
	}
}

// TestMemoryTaskDAOCheckpointAndComplete verifies the complete durable state
// sequence and final UI progress projection.
func TestMemoryTaskDAOCheckpointAndComplete(t *testing.T) {
	db := setupMemoryTaskTestDB(t)
	dao := NewMemoryTaskDAO()
	task, memoryTask := newMemoryTaskPair("task-1")
	if err := dao.CreateWithTask(t.Context(), db, task, memoryTask); err != nil {
		t.Fatalf("CreateWithTask: %v", err)
	}

	now := time.Date(2026, 9, 10, 12, 0, 0, 0, time.UTC)
	if _, acquired, err := dao.Claim(t.Context(), db, task.ID, "worker-1", now, time.Minute, 10); err != nil || !acquired {
		t.Fatalf("Claim acquired=%v err=%v, want acquired", acquired, err)
	}
	extraction := entity.JSONSlice{
		map[string]interface{}{"message_id": float64(7), "content": "remembered"},
	}
	if updated, err := dao.PersistExtraction(t.Context(), db, task.ID, "worker-1", func() time.Time { return now }, extraction); err != nil || !updated {
		t.Fatalf("PersistExtraction updated=%v err=%v, want updated", updated, err)
	}
	if updated, err := dao.MarkStored(t.Context(), db, task.ID, "worker-1", func() time.Time { return now }); err != nil || !updated {
		t.Fatalf("MarkStored updated=%v err=%v, want updated", updated, err)
	}
	if completed, err := dao.Complete(t.Context(), db, memoryTask, "worker-1", "complete", now); err != nil || !completed {
		t.Fatalf("Complete completed=%v err=%v, want completed", completed, err)
	}

	stored, err := dao.GetByID(t.Context(), db, task.ID)
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	if stored.State != entity.MemoryTaskStateCompleted || stored.LeaseOwner != "" || stored.LeaseExpiresAt != nil {
		t.Fatalf("completed memory task = %+v", stored)
	}
	var genericTask entity.Task
	if err = db.First(&genericTask, "id = ?", task.ID).Error; err != nil {
		t.Fatalf("load generic task: %v", err)
	}
	if genericTask.Progress != 1 || genericTask.ProgressMsg == nil || *genericTask.ProgressMsg != "complete" {
		t.Fatalf("generic task progress = %v message=%v, want 1/complete", genericTask.Progress, genericTask.ProgressMsg)
	}
}

// TestMemoryTaskDAOCompleteRollsBackWhenProgressUpdateFails verifies the
// stored checkpoint remains retryable when the UI projection cannot be
// committed in the same transaction.
func TestMemoryTaskDAOCompleteRollsBackWhenProgressUpdateFails(t *testing.T) {
	db := setupMemoryTaskTestDB(t)
	dao := NewMemoryTaskDAO()
	task, memoryTask := newMemoryTaskPair("task-completion-failure")
	memoryTask.State = entity.MemoryTaskStateStored
	memoryTask.LeaseOwner = "worker-1"
	expiresAt := time.Date(2026, 9, 10, 12, 1, 0, 0, time.UTC)
	memoryTask.LeaseExpiresAt = &expiresAt
	if err := dao.CreateWithTask(t.Context(), db, task, memoryTask); err != nil {
		t.Fatalf("CreateWithTask: %v", err)
	}
	if err := db.Exec(`
		CREATE TRIGGER fail_memory_task_progress_update
		BEFORE UPDATE ON task
		BEGIN
			SELECT RAISE(FAIL, 'forced progress update failure');
		END
	`).Error; err != nil {
		t.Fatalf("create update trigger: %v", err)
	}

	completed, err := dao.Complete(t.Context(), db, memoryTask, "worker-1", "complete", expiresAt.Add(-time.Second))
	if err == nil || completed {
		t.Fatalf("Complete completed=%v err=%v, want transaction failure", completed, err)
	}
	stored, getErr := dao.GetByID(t.Context(), db, task.ID)
	if getErr != nil {
		t.Fatalf("GetByID: %v", getErr)
	}
	if stored.State != entity.MemoryTaskStateStored || stored.LeaseOwner != "worker-1" || stored.LeaseExpiresAt == nil {
		t.Fatalf("memory task after rollback = %+v, want stored checkpoint and original lease", stored)
	}
	var genericTask entity.Task
	if getErr = db.First(&genericTask, "id = ?", task.ID).Error; getErr != nil {
		t.Fatalf("load generic task: %v", getErr)
	}
	if genericTask.Progress != 0 {
		t.Fatalf("generic task progress = %v, want unchanged", genericTask.Progress)
	}
}

// TestMemoryTaskDAOCompleteWithoutGenericTask verifies a missing optional UI
// projection does not roll back the authoritative durable completion state.
func TestMemoryTaskDAOCompleteWithoutGenericTask(t *testing.T) {
	db := setupMemoryTaskTestDB(t)
	dao := NewMemoryTaskDAO()
	_, memoryTask := newMemoryTaskPair("task-1")
	memoryTask.State = entity.MemoryTaskStateStored
	memoryTask.LeaseOwner = "worker-1"
	expiresAt := time.Date(2026, 9, 10, 12, 1, 0, 0, time.UTC)
	memoryTask.LeaseExpiresAt = &expiresAt
	if err := db.Create(memoryTask).Error; err != nil {
		t.Fatalf("create memory task: %v", err)
	}

	completed, err := dao.Complete(t.Context(), db, memoryTask, "worker-1", "complete", expiresAt.Add(-time.Second))
	if err != nil || !completed {
		t.Fatalf("Complete completed=%v err=%v, want completed", completed, err)
	}
	stored, getErr := dao.GetByID(t.Context(), db, memoryTask.TaskID)
	if getErr != nil {
		t.Fatalf("GetByID: %v", getErr)
	}
	if stored.State != entity.MemoryTaskStateCompleted || stored.LeaseOwner != "" || stored.LeaseExpiresAt != nil {
		t.Fatalf("completed memory task = %+v", stored)
	}
}

// TestMemoryTaskDAOListDueExcludesFutureLeasedAndTerminalTasks verifies the
// reconciler query returns only executable rows.
func TestMemoryTaskDAOListDueExcludesFutureLeasedAndTerminalTasks(t *testing.T) {
	db := setupMemoryTaskTestDB(t)
	dao := NewMemoryTaskDAO()
	now := time.Date(2026, 9, 10, 12, 0, 0, 0, time.UTC)
	future := now.Add(time.Minute)

	for _, task := range []*entity.MemoryTask{
		{TaskID: "due", MemoryID: "memory-1", Kind: entity.MemoryTaskKindExtract, SourceID: 1, Input: entity.JSONMap{}, State: entity.MemoryTaskStatePending, LastError: ""},
		{TaskID: "future", MemoryID: "memory-1", Kind: entity.MemoryTaskKindExtract, SourceID: 2, Input: entity.JSONMap{}, State: entity.MemoryTaskStatePending, NextRetryAt: &future, LastError: ""},
		{TaskID: "leased", MemoryID: "memory-1", Kind: entity.MemoryTaskKindExtract, SourceID: 3, Input: entity.JSONMap{}, State: entity.MemoryTaskStateExtracted, LeaseOwner: "worker-1", LeaseExpiresAt: &future, LastError: ""},
		{TaskID: "completed", MemoryID: "memory-1", Kind: entity.MemoryTaskKindExtract, SourceID: 4, Input: entity.JSONMap{}, State: entity.MemoryTaskStateCompleted, LastError: ""},
		{TaskID: "empty-kind", MemoryID: "memory-1", Kind: entity.MemoryTaskKindExtract, SourceID: 5, Input: entity.JSONMap{}, State: entity.MemoryTaskStatePending, LastError: ""},
	} {
		if err := db.Create(task).Error; err != nil {
			t.Fatalf("create task %s: %v", task.TaskID, err)
		}
	}
	if err := db.Model(&entity.MemoryTask{}).Where("task_id = ?", "empty-kind").UpdateColumn("kind", "").Error; err != nil {
		t.Fatalf("clear empty-kind row kind: %v", err)
	}

	tasks, err := dao.ListDue(t.Context(), db, now, 10)
	if err != nil {
		t.Fatalf("ListDue: %v", err)
	}
	if len(tasks) != 1 || tasks[0].TaskID != "due" {
		t.Fatalf("ListDue = %+v, want only due task", tasks)
	}
	count, err := dao.CountOutstanding(t.Context(), db, "memory-1")
	if err != nil || count != 3 {
		t.Fatalf("CountOutstanding = %d, %v; want 3 runnable unfinished tasks (due, future, leased)", count, err)
	}
	if _, acquired, err := dao.Claim(t.Context(), db, "empty-kind", "worker-1", now, time.Minute, 10); err != nil || acquired {
		t.Fatalf("Claim empty kind acquired=%v err=%v, want rejected", acquired, err)
	}
}

// TestCountOutstandingTreatsEveryUnfinishedStateAsOutstanding pins the "is this
// memory compiled yet" signal: a queued task has produced no facts, and a stored
// one still awaits consolidation, so both must count as outstanding.
func TestCountOutstandingTreatsEveryUnfinishedStateAsOutstanding(t *testing.T) {
	db := setupMemoryTaskTestDB(t)
	dao := &MemoryTaskDAO{}
	now := time.Now()

	seed := func(id, kind string, state entity.MemoryTaskState) {
		row := &entity.MemoryTask{
			TaskID:   id,
			MemoryID: "mem-1",
			Kind:     kind,
			SourceID: 1,
			Input:    entity.JSONMap{},
			State:    state,
		}
		created := now.UnixMilli()
		row.CreateTime = &created
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("seed %s: %v", id, err)
		}
	}
	seed("t-preparing", entity.MemoryTaskKindRaw, entity.MemoryTaskStatePreparing)
	seed("invalid-extract", entity.MemoryTaskKindExtract, entity.MemoryTaskStatePreparing)
	seed("t-pending", entity.MemoryTaskKindExtract, entity.MemoryTaskStatePending)
	seed("t-extracted", entity.MemoryTaskKindExtract, entity.MemoryTaskStateExtracted)
	seed("t-stored", entity.MemoryTaskKindExtract, entity.MemoryTaskStateStored)
	seed("t-done", entity.MemoryTaskKindExtract, entity.MemoryTaskStateCompleted)
	seed("t-failed", entity.MemoryTaskKindExtract, entity.MemoryTaskStateFailed)
	// A pending consolidation pass is unfinished work too: it still rewrites
	// rows, and a watcher that ignored it settled while the merge was running.
	seed("t-consolidate", entity.MemoryTaskKindConsolidate, entity.MemoryTaskStatePending)

	count, err := dao.CountOutstanding(t.Context(), db, "mem-1")
	if err != nil {
		t.Fatalf("count outstanding: %v", err)
	}
	if count != 5 {
		t.Fatalf("outstanding = %d, want 5 (preparing, pending, extracted, stored, consolidate)", count)
	}

	if _, err := dao.CountOutstanding(t.Context(), db, ""); err == nil {
		t.Fatal("an empty memory id must be rejected")
	}
	if count, err := dao.CountOutstanding(t.Context(), db, "mem-2"); err != nil || count != 0 {
		t.Fatalf("another memory = %d, %v; want 0, nil", count, err)
	}
}

func TestMemoryTaskDAODeleteByMemoryID(t *testing.T) {
	db := setupMemoryTaskTestDB(t)
	d := NewMemoryTaskDAO()

	_, mem1Task := newMemoryTaskPair("task-mem-1")
	_, mem2Task := newMemoryTaskPair("task-mem-2")
	mem2Task.MemoryID = "memory-2"
	for _, row := range []*entity.MemoryTask{mem1Task, mem2Task} {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("seed %s: %v", row.TaskID, err)
		}
	}
	if err := d.DeleteByMemoryID(t.Context(), db, "   "); err != nil {
		t.Fatalf("blank memory id should be a no-op, got %v", err)
	}
	if err := d.DeleteByMemoryID(t.Context(), db, "memory-1"); err != nil {
		t.Fatalf("DeleteByMemoryID: %v", err)
	}
	var remaining []entity.MemoryTask
	if err := db.Find(&remaining).Error; err != nil {
		t.Fatal(err)
	}
	if len(remaining) != 1 || remaining[0].TaskID != "task-mem-2" {
		t.Fatalf("remaining memory tasks = %+v, want only task-mem-2", remaining)
	}
}

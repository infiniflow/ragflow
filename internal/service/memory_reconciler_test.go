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
	"context"
	"errors"
	"testing"
	"time"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/ingestion/testutil"
)

// TestReconcileMemoryTasksPublishesDueWakeups verifies the database is the
// source of recovery work and the broker message carries only durable identity.
func TestReconcileMemoryTasksPublishesDueWakeups(t *testing.T) {
	now := time.Date(2026, 9, 10, 12, 0, 0, 0, time.UTC)
	pinMemoryNow(t, now)
	db := testutil.SetupTestDB(t, &entity.MemoryTask{})
	future := now.Add(time.Minute)
	for _, task := range []*entity.MemoryTask{
		{TaskID: "due", MemoryID: "memory-1", Kind: entity.MemoryTaskKindExtract, SourceID: 1, Input: entity.JSONMap{}, State: entity.MemoryTaskStatePending},
		{TaskID: "future", MemoryID: "memory-1", Kind: entity.MemoryTaskKindExtract, SourceID: 2, Input: entity.JSONMap{}, State: entity.MemoryTaskStatePending, NextRetryAt: &future},
		{TaskID: "completed", MemoryID: "memory-1", Kind: entity.MemoryTaskKindExtract, SourceID: 3, Input: entity.JSONMap{}, State: entity.MemoryTaskStateCompleted},
	} {
		if err := db.Create(task).Error; err != nil {
			t.Fatalf("create memory task %s: %v", task.TaskID, err)
		}
	}

	publisher := &recordingTaskPublisher{}
	svc := NewMemoryMessageService(NewMemoryService(db, nil))
	svc.taskPublisher = publisher
	svc.tierResolver = (&fakeTierResolver{tier: common.TierDefault}).resolve
	if err := svc.ReconcileMemoryTasks(t.Context(), 100); err != nil {
		t.Fatalf("ReconcileMemoryTasks: %v", err)
	}
	if publisher.subject != common.TaskSubject || len(publisher.messages) != 1 {
		t.Fatalf("published subject/messages = %q/%d", publisher.subject, len(publisher.messages))
	}
	message := publisher.messages[0]
	if message.TaskID != "due" || message.TaskType != common.TaskTypeMemory {
		t.Fatalf("published wake-up = %+v", message)
	}
}

// TestReconcileMemoryConsolidationsRecoversAStuckRunningState pins the settle
// bug: a pass that claimed the state and then died leaves "running" behind, and
// the poller in front of the memory then never settles. The reconciler has to
// re-queue it once the owning task is gone — and leave it alone while the owner
// still holds a lease.
func TestReconcileMemoryConsolidationsRecoversAStuckRunningState(t *testing.T) {
	now := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	pinMemoryNow(t, now)
	db := setupConsolidationTestDB(t)
	stateDAO := dao.NewMemoryConsolidationDAO()
	staleAt := now.Add(-2 * memoryConsolidationStaleAfter)

	// mem-1: the owning task completed elsewhere, so nothing will ever write
	// idle back.
	if err := stateDAO.Request(t.Context(), db, "mem-1", staleAt); err != nil {
		t.Fatalf("Request: %v", err)
	}
	if acquired, err := stateDAO.MarkRunning(t.Context(), db, "mem-1", "task-dead", 1, staleAt); err != nil || !acquired {
		t.Fatalf("MarkRunning = %v, %v", acquired, err)
	}
	if err := db.Create(&entity.MemoryTask{
		TaskID: "task-dead", MemoryID: "mem-1", Kind: entity.MemoryTaskKindConsolidate,
		State: entity.MemoryTaskStateCompleted, Input: entity.JSONMap{"memory_id": "mem-1"},
	}).Error; err != nil {
		t.Fatalf("seed completed owner task: %v", err)
	}
	if err := db.Model(&entity.MemoryConsolidation{}).
		Where("memory_id = ?", "mem-1").
		Updates(map[string]interface{}{"update_time": staleAt.UnixMilli()}).Error; err != nil {
		t.Fatalf("backdate state: %v", err)
	}

	publisher := &recordingTaskPublisher{}
	svc := NewMemoryMessageService(NewMemoryService(db, &consolidationDocEngine{rows: consolidationTestRows(1)}))
	svc.taskPublisher = publisher
	svc.tierResolver = (&fakeTierResolver{tier: common.TierDefault}).resolve
	if err := svc.ReconcileMemoryConsolidations(t.Context(), 10); err != nil {
		t.Fatalf("ReconcileMemoryConsolidations: %v", err)
	}
	if len(publisher.messages) != 1 || publisher.messages[0].TaskType != common.TaskTypeMemory {
		t.Fatalf("published wake-ups = %+v, want one memory task", publisher.messages)
	}
	active, err := dao.NewMemoryTaskDAO().FindActiveByMemory(t.Context(), db, "mem-1", entity.MemoryTaskKindConsolidate)
	if err != nil || active == nil {
		t.Fatalf("active consolidation task after recovery = %+v, %v", active, err)
	}

	// A running state whose owner still holds a lease is in progress, not stuck.
	live := now.Add(time.Minute)
	if err := db.Create(&entity.MemoryTask{
		TaskID: "task-live", MemoryID: "mem-2", Kind: entity.MemoryTaskKindConsolidate,
		State: entity.MemoryTaskStatePending, LeaseOwner: "worker-1", LeaseExpiresAt: &live,
		Input: entity.JSONMap{"memory_id": "mem-2"},
	}).Error; err != nil {
		t.Fatalf("seed live owner task: %v", err)
	}
	if err := db.Create(&entity.Memory{
		ID: "mem-2", Name: "memory-2", UserID: "user-1", TenantID: "tenant-1",
		StorageType: "table", EmbdID: "embd", LLMID: "llm", Permissions: "me",
		ForgettingPolicy: "FIFO",
	}).Error; err != nil {
		t.Fatalf("seed second memory: %v", err)
	}
	if err := stateDAO.Request(t.Context(), db, "mem-2", staleAt); err != nil {
		t.Fatalf("Request mem-2: %v", err)
	}
	if acquired, err := stateDAO.MarkRunning(t.Context(), db, "mem-2", "task-live", 1, staleAt); err != nil || !acquired {
		t.Fatalf("MarkRunning mem-2 = %v, %v", acquired, err)
	}
	if err := db.Model(&entity.MemoryConsolidation{}).
		Where("memory_id = ?", "mem-2").
		Updates(map[string]interface{}{"update_time": staleAt.UnixMilli()}).Error; err != nil {
		t.Fatalf("backdate mem-2 state: %v", err)
	}
	publisher.messages = nil
	if err := svc.ReconcileMemoryConsolidations(t.Context(), 10); err != nil {
		t.Fatalf("ReconcileMemoryConsolidations (live owner): %v", err)
	}
	if len(publisher.messages) != 0 {
		t.Fatalf("published %d wake-ups for a live pass, want 0", len(publisher.messages))
	}
}

// TestReconcileMemoryTasksStopsPublishingWhenCanceled verifies shutdown stops
// the current recovery batch before another wake-up is published.
func TestReconcileMemoryTasksStopsPublishingWhenCanceled(t *testing.T) {
	now := time.Date(2026, 9, 10, 12, 0, 0, 0, time.UTC)
	pinMemoryNow(t, now)
	db := testutil.SetupTestDB(t, &entity.MemoryTask{})
	for _, taskID := range []string{"due-1", "due-2"} {
		if err := db.Create(&entity.MemoryTask{
			TaskID: taskID, MemoryID: "memory-1", Kind: entity.MemoryTaskKindExtract, SourceID: 1,
			Input: entity.JSONMap{}, State: entity.MemoryTaskStatePending,
		}).Error; err != nil {
			t.Fatalf("create memory task %s: %v", taskID, err)
		}
	}

	ctx, cancel := context.WithCancel(t.Context())
	publisher := &recordingTaskPublisher{beforeReturn: func(string) { cancel() }}
	svc := NewMemoryMessageService(NewMemoryService(db, nil))
	svc.taskPublisher = publisher
	err := svc.ReconcileMemoryTasks(ctx, 100)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ReconcileMemoryTasks error = %v, want context canceled", err)
	}
	if len(publisher.messages) != 1 {
		t.Fatalf("published messages = %d, want 1 before cancellation", len(publisher.messages))
	}
}

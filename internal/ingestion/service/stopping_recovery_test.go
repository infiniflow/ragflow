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
	"testing"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/ingestion/testutil"
)

// TestRecoverStoppingTasks_FinalizesOrphan covers the startup recovery path:
// a task left in STOPPING with document.progress=0 (no MQ redelivery) must be
// finalized to STOPPED with progress=-1.
func TestRecoverStoppingTasks_FinalizesOrphan(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()

	_, _, docID, taskID := testutil.SeedTestData(t, db,
		testutil.WithPipelineID("flow-1"), testutil.WithTenantID("tenant-1"),
	)
	db.Model(&entity.IngestionTask{}).Where("id = ?", taskID).Update("status", common.STOPPING)
	db.Model(&entity.Document{}).Where("id = ?", docID).Update("progress", 0)

	ingestor := newUnitIngestor("test", 1)
	if err := ingestor.recoverStoppingTasks(t.Context()); err != nil {
		t.Fatalf("recoverStoppingTasks: %v", err)
	}

	task, err := dao.NewIngestionTaskDAO().GetByID(t.Context(), db, taskID)
	if err != nil {
		t.Fatalf("load task: %v", err)
	}
	if task.Status != common.STOPPED {
		t.Fatalf("task status = %s, want STOPPED", task.Status)
	}
	var progress float64
	db.Model(&entity.Document{}).Where("id = ?", docID).Select("progress").Scan(&progress)
	if progress != -1 {
		t.Fatalf("document.progress = %v, want -1", progress)
	}
}

// TestRecoverStoppingTasks_SkipsNonStopping is adversarial: RUNNING and
// COMPLETED tasks must not be touched by STOPPING recovery. A wrong
// implementation that finalizes every task would fail here.
func TestRecoverStoppingTasks_SkipsNonStopping(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()

	_, _, docID, runningID := testutil.SeedTestData(t, db,
		testutil.WithPipelineID("flow-1"), testutil.WithTenantID("tenant-1"),
	)
	_, _, _, completedID := testutil.SeedTestData(t, db,
		testutil.WithTenantID("tenant-2"), testutil.WithKBID("kb-2"),
		testutil.WithDocID("doc-2"), testutil.WithTaskID("task-2"),
	)
	db.Model(&entity.IngestionTask{}).Where("id = ?", runningID).Update("status", common.RUNNING)
	db.Model(&entity.IngestionTask{}).Where("id = ?", completedID).Update("status", common.COMPLETED)

	ingestor := newUnitIngestor("test", 1)
	if err := ingestor.recoverStoppingTasks(t.Context()); err != nil {
		t.Fatalf("recoverStoppingTasks: %v", err)
	}

	for id, want := range map[string]string{runningID: common.RUNNING, completedID: common.COMPLETED} {
		task, err := dao.NewIngestionTaskDAO().GetByID(t.Context(), db, id)
		if err != nil {
			t.Fatalf("load task %s: %v", id, err)
		}
		if task.Status != want {
			t.Fatalf("task %s status = %s, want %s unchanged", id, task.Status, want)
		}
	}
	_ = docID
}

// TestRecoverStoppingTasks_NoStoppingTasksIsNoOp covers the empty-input edge:
// with no STOPPING task the recovery must be a harmless no-op.
func TestRecoverStoppingTasks_NoStoppingTasksIsNoOp(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()

	ingestor := newUnitIngestor("test", 1)
	if err := ingestor.recoverStoppingTasks(t.Context()); err != nil {
		t.Fatalf("recoverStoppingTasks with no STOPPING tasks: %v", err)
	}
}

// --- Scheme 2: explicit Nack when the lease has been abandoned at shutdown ---

// TestSettleMessage_LeaseAbandonedNacks covers the shutdown race: when the
// heartbeat lease is abandoned, settleMessage must still Nack the message so
// the broker redelivers promptly instead of idling until AckWait expires.
func TestSettleMessage_LeaseAbandonedNacks(t *testing.T) {
	ingestor := newUnitIngestor("test", 1)
	handle := &fakeTaskHandle{}
	taskCtx := newAckTaskCtx(t.Context(), "task-abandoned-1", "doc-1", handle)
	hb := NewHeartbeat(taskCtx.ID(), taskCtx.Handle, ingestor.heartbeatInterval).WithContext(taskCtx.Ctx)
	hb.Start()
	ingestor.registerLease(hb)
	ingestor.activeLeases[hb].abandoned.Store(true)

	ingestor.settleMessage(t.Context(), taskCtx, hb, func(context.Context) taskOutcome { return taskOutcome{terminal: true} })

	if handle.acks.Load() != 0 || handle.nacks.Load() != 1 {
		t.Fatalf("abandoned lease: expected 0 Ack / 1 Nack, got acks=%d nacks=%d", handle.acks.Load(), handle.nacks.Load())
	}
}

// TestAckHandle_LeaseAbandonedNacks covers the same invariant on the ack path.
func TestAckHandle_LeaseAbandonedNacks(t *testing.T) {
	ingestor := newUnitIngestor("test", 1)
	handle := &fakeTaskHandle{}
	hb := NewHeartbeat("task-abandoned-2", handle, ingestor.heartbeatInterval)
	hb.Start()
	ingestor.registerLease(hb)
	ingestor.activeLeases[hb].abandoned.Store(true)

	ingestor.ackHandle(hb, handle, "task-abandoned-2")

	if handle.acks.Load() != 0 || handle.nacks.Load() != 1 {
		t.Fatalf("abandoned lease ackHandle: expected 0 Ack / 1 Nack, got acks=%d nacks=%d", handle.acks.Load(), handle.nacks.Load())
	}
}

// TestNackHandle_LeaseAbandonedNacks covers the same invariant on the nack path.
func TestNackHandle_LeaseAbandonedNacks(t *testing.T) {
	ingestor := newUnitIngestor("test", 1)
	handle := &fakeTaskHandle{}
	hb := NewHeartbeat("task-abandoned-3", handle, ingestor.heartbeatInterval)
	hb.Start()
	ingestor.registerLease(hb)
	ingestor.activeLeases[hb].abandoned.Store(true)

	ingestor.nackHandle(hb, handle, "task-abandoned-3")

	if handle.nacks.Load() != 1 {
		t.Fatalf("abandoned lease nackHandle: expected 1 Nack, got nacks=%d", handle.nacks.Load())
	}
}

// TestRenewDuplicateHandle_LeaseAbandonedNacks covers the same invariant on the
// duplicate-delivery renewal path: when abandoned it must Nack, not InProgress.
func TestRenewDuplicateHandle_LeaseAbandonedNacks(t *testing.T) {
	ingestor := newUnitIngestor("test", 1)
	handle := &fakeTaskHandle{}
	hb := NewHeartbeat("task-abandoned-4", handle, ingestor.heartbeatInterval)
	hb.Start()
	ingestor.registerLease(hb)
	ingestor.activeLeases[hb].abandoned.Store(true)

	ingestor.renewDuplicateHandle(hb, handle, "task-abandoned-4")

	if handle.inProgress.Load() != 0 || handle.nacks.Load() != 1 {
		t.Fatalf("abandoned lease renewDuplicateHandle: expected 0 InProgress / 1 Nack, got inProgress=%d nacks=%d",
			handle.inProgress.Load(), handle.nacks.Load())
	}
}

// TestAckHandle_LeaseNotAbandonedStillAcks is adversarial: a non-abandoned
// lease must keep the original Ack behaviour (no extra Nack).
func TestAckHandle_LeaseNotAbandonedStillAcks(t *testing.T) {
	ingestor := newUnitIngestor("test", 1)
	handle := &fakeTaskHandle{}
	hb := NewHeartbeat("task-not-abandoned", handle, ingestor.heartbeatInterval)
	hb.Start()
	ingestor.registerLease(hb)

	ingestor.ackHandle(hb, handle, "task-not-abandoned")

	if handle.acks.Load() != 1 || handle.nacks.Load() != 0 {
		t.Fatalf("non-abandoned lease: expected 1 Ack / 0 Nack, got acks=%d nacks=%d", handle.acks.Load(), handle.nacks.Load())
	}
}

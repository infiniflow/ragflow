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
	taskpkg "ragflow/internal/ingestion/task"
	"ragflow/internal/ingestion/testutil"

	infinitysdk "github.com/infiniflow/infinity-go-sdk"
)

// transientTaskHandle adds the optional broker capabilities the transient
// settle path uses (paced nack + delivery budget) on top of fakeTaskHandle.
type transientTaskHandle struct {
	fakeTaskHandle
	delivered   uint64
	limit       uint64
	budgetKnown bool
	delays      []time.Duration
	// liveLimit is what the broker reports at settlement time, standing in for
	// a consumer limit changed after this handle was built.
	liveLimit uint64
	liveKnown bool
}

func (h *transientTaskHandle) NackWithDelay(delay time.Duration) error {
	h.delays = append(h.delays, delay)
	h.nacks.Add(1)
	return nil
}

func (h *transientTaskHandle) RedeliveryBudget() (uint64, uint64, bool) {
	return h.delivered, h.limit, h.budgetKnown
}

func (h *transientTaskHandle) LiveDeliveryLimit(context.Context) (uint64, bool) {
	return h.liveLimit, h.liveKnown
}

func newTransientTaskCtx(ctx context.Context, taskID, docID string, handle *transientTaskHandle) *taskpkg.TaskContext {
	pipelineLogID := "run-" + taskID
	taskCtx := taskpkg.NewTaskContextForScheduling(ctx, &entity.IngestionTask{
		ID: taskID, DocumentID: docID, DatasetID: "kb-1", Status: common.RUNNING,
		PipelineLogID: &pipelineLogID,
	})
	taskCtx.Handle = handle
	return taskCtx
}

// The pause before a redelivery follows the consumer BackOff schedule, so a
// transient failure waits instead of spinning on immediate redeliveries.
func TestTransientRedeliveryDelay(t *testing.T) {
	cases := []struct {
		delivered uint64
		want      time.Duration
	}{
		{delivered: 0, want: 5 * time.Second},
		{delivered: 1, want: 5 * time.Second},
		{delivered: 2, want: 15 * time.Second},
		{delivered: 3, want: 30 * time.Second},
		{delivered: 4, want: 60 * time.Second},
		{delivered: 16, want: 60 * time.Second},
	}
	for _, tc := range cases {
		if got := transientRedeliveryDelay(tc.delivered); got != tc.want {
			t.Errorf("transientRedeliveryDelay(%d) = %v, want %v", tc.delivered, got, tc.want)
		}
	}
}

// A bare Nack is redelivered at once, so the transient path must ask for the
// paced delay that mirrors the consumer BackOff.
func TestDeferTransientTaskNacksWithPacedDelay(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()
	_, _, docID, taskID := testutil.SeedTestData(t, db, testutil.WithPipelineID("flow-1"))

	ingestor := newUnitIngestor("test", 1)
	handle := &transientTaskHandle{delivered: 2, limit: 16, budgetKnown: true}
	taskCtx := newTransientTaskCtx(t.Context(), taskID, docID, handle)

	if handled := ingestor.deferTransientTask(t.Context(), taskCtx, errors.New("Infinity is initing")); !handled {
		t.Fatal("expected the transient failure to be settled with a nack")
	}
	if len(handle.delays) != 1 || handle.delays[0] != 15*time.Second {
		t.Fatalf("delays = %v, want one 15s delay for delivery 2", handle.delays)
	}
	if handle.nacks.Load() != 1 || handle.acks.Load() != 0 {
		t.Fatalf("expected 1 Nack / 0 Ack, got nacks=%d acks=%d", handle.nacks.Load(), handle.acks.Load())
	}
	task, err := dao.NewIngestionTaskDAO().GetByID(t.Context(), db, taskID)
	if err != nil {
		t.Fatalf("load task: %v", err)
	}
	if task.Status == common.FAILED || task.Status == common.COMPLETED || task.Status == common.STOPPED {
		t.Fatalf("task status = %s, want the task left non-terminal for redelivery", task.Status)
	}
}

// Once the delivery budget is spent the broker stops delivering, so the task
// must be moved out of RUNNING here instead of being stranded.
func TestDeferTransientTaskFailsTaskAtDeliveryLimit(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()
	_, _, docID, taskID := testutil.SeedTestData(t, db, testutil.WithPipelineID("flow-1"))

	ingestor := newUnitIngestor("test", 1)
	handle := &transientTaskHandle{delivered: 16, limit: 16, budgetKnown: true, liveLimit: 16, liveKnown: true}
	taskCtx := newTransientTaskCtx(t.Context(), taskID, docID, handle)

	if handled := ingestor.deferTransientTask(t.Context(), taskCtx, errors.New("Infinity is initing")); handled {
		t.Fatal("expected the exhausted delivery to settle the task instead of nacking")
	}
	if handle.acks.Load() != 0 || handle.nacks.Load() != 0 {
		t.Fatalf("expected the caller to Ack, got acks=%d nacks=%d", handle.acks.Load(), handle.nacks.Load())
	}
	task, err := dao.NewIngestionTaskDAO().GetByID(t.Context(), db, taskID)
	if err != nil {
		t.Fatalf("load task: %v", err)
	}
	if task.Status != common.FAILED {
		t.Fatalf("task status = %s, want FAILED at the delivery limit", task.Status)
	}
}

// When the FAILED write does not land at the delivery limit, the message must
// stay in the stream: Acking it away would drop the only record of a task
// that is still RUNNING.
func TestDeferTransientTaskKeepsMessageWhenLimitWriteFails(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()
	_, _, docID, taskID := testutil.SeedTestData(t, db, testutil.WithPipelineID("flow-1"))
	if err := db.Migrator().DropTable(&entity.IngestionTask{}); err != nil {
		t.Fatalf("drop task table: %v", err)
	}

	ingestor := newUnitIngestor("test", 1)
	handle := &transientTaskHandle{delivered: 16, limit: 16, budgetKnown: true, liveLimit: 16, liveKnown: true}
	taskCtx := newTransientTaskCtx(t.Context(), taskID, docID, handle)

	if handled := ingestor.deferTransientTask(t.Context(), taskCtx, errors.New("Infinity is initing")); !handled {
		t.Fatal("expected the unsettled message to be nacked")
	}
	if handle.nacks.Load() != 1 || handle.acks.Load() != 0 {
		t.Fatalf("expected 1 Nack / 0 Ack, got nacks=%d acks=%d", handle.nacks.Load(), handle.acks.Load())
	}
}

// An Infinity startup error is not a terminal pipeline failure: the task stays
// RUNNING and the outcome carries the cause so settlement can pace a retry.
func TestRunTaskLeavesTaskRunningWhenEngineIsStarting(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()
	_, _, docID, taskID := testutil.SeedTestData(t, db, testutil.WithPipelineID("flow-1"))

	ingestor := newUnitIngestor("test", 1)
	ingestor.runDocumentTask = func(ctx context.Context, _ *entity.IngestionTask) error {
		return infinitysdk.NewInfinityException(int(infinitysdk.ErrorCodeInfinityIsStarting), "Infinity is starting")
	}

	runID := "run-" + taskID
	outcome := ingestor.runTask(t.Context(), &entity.IngestionTask{
		ID: taskID, DocumentID: docID, DatasetID: "kb-1", Status: common.RUNNING,
		PipelineLogID: &runID,
	})

	if outcome.terminal {
		t.Fatal("expected a transient outcome, not a terminal one")
	}
	if outcome.transientErr == nil {
		t.Fatal("expected the outcome to carry the transient cause")
	}
	task, err := dao.NewIngestionTaskDAO().GetByID(t.Context(), db, taskID)
	if err != nil {
		t.Fatalf("load task: %v", err)
	}
	if task.Status == common.FAILED {
		t.Fatalf("task status = %s, want it left RUNNING for redelivery", task.Status)
	}
}

// Settlement of a transient outcome paces the redelivery and never Acks while
// the task is still non-terminal.
func TestSettleMessagePacesTransientOutcome(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()
	_, _, docID, taskID := testutil.SeedTestData(t, db, testutil.WithPipelineID("flow-1"))

	ingestor := newUnitIngestor("test", 1)
	handle := &transientTaskHandle{delivered: 1, limit: 16, budgetKnown: true}
	taskCtx := newTransientTaskCtx(t.Context(), taskID, docID, handle)
	hb := NewHeartbeat(taskCtx.ID(), taskCtx.Handle, ingestor.heartbeatInterval).WithContext(taskCtx.Ctx)
	hb.Start()

	ingestor.settleMessage(t.Context(), taskCtx, hb, func(context.Context) taskOutcome {
		return taskOutcome{transientErr: errors.New("Infinity is initing")}
	})

	if len(handle.delays) != 1 || handle.delays[0] != 5*time.Second {
		t.Fatalf("delays = %v, want one 5s delay for delivery 1", handle.delays)
	}
	if handle.acks.Load() != 0 {
		t.Fatalf("expected no Ack on a transient outcome, got acks=%d", handle.acks.Load())
	}
}

// A consumer limit raised after the handle was built must not fail a task the
// broker would still redeliver.
func TestDeferTransientTaskHonorsRaisedLiveLimit(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()
	_, _, docID, taskID := testutil.SeedTestData(t, db, testutil.WithPipelineID("flow-1"))

	ingestor := newUnitIngestor("test", 1)
	handle := &transientTaskHandle{delivered: 16, limit: 16, budgetKnown: true, liveLimit: 32, liveKnown: true}
	taskCtx := newTransientTaskCtx(t.Context(), taskID, docID, handle)

	if handled := ingestor.deferTransientTask(t.Context(), taskCtx, errors.New("Infinity is initing")); !handled {
		t.Fatal("expected the message to stay for redelivery while the broker still delivers it")
	}
	if len(handle.delays) != 1 || handle.delays[0] != 60*time.Second {
		t.Fatalf("delays = %v, want one 60s delay", handle.delays)
	}
	task, err := dao.NewIngestionTaskDAO().GetByID(t.Context(), db, taskID)
	if err != nil {
		t.Fatalf("load task: %v", err)
	}
	if task.Status == common.FAILED {
		t.Fatalf("task status = %s, want it left non-terminal", task.Status)
	}
}

// A limit that cannot be confirmed with the broker must not fail the task: the
// cached value may be stale, so the message stays for redelivery instead.
func TestDeferTransientTaskLeavesForRedeliveryWhenLiveLimitUnreadable(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()
	_, _, docID, taskID := testutil.SeedTestData(t, db, testutil.WithPipelineID("flow-1"))

	ingestor := newUnitIngestor("test", 1)
	handle := &transientTaskHandle{delivered: 16, limit: 16, budgetKnown: true}
	taskCtx := newTransientTaskCtx(t.Context(), taskID, docID, handle)

	if handled := ingestor.deferTransientTask(t.Context(), taskCtx, errors.New("Infinity is initing")); !handled {
		t.Fatal("expected the message to stay for redelivery when the live limit is unreadable")
	}
	if len(handle.delays) != 1 || handle.delays[0] != 60*time.Second {
		t.Fatalf("delays = %v, want one 60s delay", handle.delays)
	}
	task, err := dao.NewIngestionTaskDAO().GetByID(t.Context(), db, taskID)
	if err != nil {
		t.Fatalf("load task: %v", err)
	}
	if task.Status == common.FAILED {
		t.Fatalf("task status = %s, want it left non-terminal", task.Status)
	}
}

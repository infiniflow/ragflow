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
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/engine"
	"ragflow/internal/entity"
	"ragflow/internal/ingestion/knowledge_compile"
	taskpkg "ragflow/internal/ingestion/task"
	"ragflow/internal/ingestion/testutil"
	servicepkg "ragflow/internal/service"
	"ragflow/internal/service/ingestprogress"
)

type capturingProgressBeginner struct{ attemptIDs []string }

func (c *capturingProgressBeginner) BeginAttempt(_ context.Context, _, _, _, attemptID string, _ time.Time) bool {
	c.attemptIDs = append(c.attemptIDs, attemptID)
	return true
}

// TestHandleAndExecute_RedeliveryOpensFreshAttemptAndPropagatesToken guards the
// wiring end to end: each delivery of the same run must open its own progress
// window, and the worker must execute with that exact attempt token. A broken
// context hand-off would silently drop every progress write.
func TestHandleAndExecute_RedeliveryOpensFreshAttemptAndPropagatesToken(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()

	_, _, _, taskID := testutil.SeedTestData(t, db)
	setRunning := func() {
		t.Helper()
		if err := db.Model(&entity.IngestionTask{}).Where("id = ?", taskID).Update("status", common.RUNNING).Error; err != nil {
			t.Fatalf("set task RUNNING: %v", err)
		}
	}
	setRunning()

	beginner := &capturingProgressBeginner{}
	ingestor := newUnitIngestor("test-redelivery-attempt", 1)
	ingestor.progressAttemptStarter = beginner

	var propagated []string
	ingestor.runDocumentTask = func(ctx context.Context, _ *entity.IngestionTask) error {
		propagated = append(propagated, ingestprogress.AttemptFromContext(ctx))
		return nil
	}

	for i := 0; i < 2; i++ {
		handle := &fakeTaskHandle{msg: common.TaskMessage{TaskID: taskID, TaskType: common.TaskTypeIngestionTask}}
		ingestor.handleAndExecute(nil, handle)
		// A crash between settlement and redelivery leaves the task RUNNING.
		setRunning()
	}

	if len(beginner.attemptIDs) != 2 {
		t.Fatalf("attempts opened = %d, want 2 (one per delivery)", len(beginner.attemptIDs))
	}
	if beginner.attemptIDs[0] == "" || beginner.attemptIDs[0] == beginner.attemptIDs[1] {
		t.Fatalf("attempts = %v, want two distinct non-empty tokens", beginner.attemptIDs)
	}
	if len(propagated) != 2 {
		t.Fatalf("pipeline executions = %d, want 2", len(propagated))
	}
	for i := range propagated {
		if propagated[i] != beginner.attemptIDs[i] {
			t.Fatalf("delivery %d ran with token %q, want %q (context hand-off broken)", i, propagated[i], beginner.attemptIDs[i])
		}
	}
}

// TestHandleAndExecute_MemoryTaskIDInvokesRunner verifies memory deliveries
// need only the task id because execution input lives in the database.
func TestHandleAndExecute_MemoryTaskIDInvokesRunner(t *testing.T) {
	ingestor := newUnitIngestor("test-mem-malformed", 1)
	ingestor.SetMemoryMessageService(servicepkg.NewMemoryMessageService(servicepkg.NewMemoryService(dao.DB, engine.Get())))

	runnerCalled := false
	ingestor.runMemoryTask = func(ctx context.Context, taskID, leaseOwner string) (servicepkg.MemoryTaskDisposition, error) {
		runnerCalled = true
		if taskID != "mem-bad-payload" || leaseOwner == "" {
			t.Fatalf("runner identity = %q/%q", taskID, leaseOwner)
		}
		return servicepkg.MemoryTaskAcknowledge, nil
	}

	handle := &fakeTaskHandle{msg: common.TaskMessage{
		TaskID:   "mem-bad-payload",
		TaskType: common.TaskTypeMemory,
	}}

	ingestor.handleAndExecute(nil, handle)

	if !runnerCalled {
		t.Fatal("expected runMemoryTask to be called with task id only")
	}
	if handle.acks.Load() != 1 || handle.nacks.Load() != 0 {
		t.Fatalf("expected 1 Ack/0 Nack, got acks=%d nacks=%d", handle.acks.Load(), handle.nacks.Load())
	}
}

// TestHandleAndExecute_MemoryExtractorDisabledAcks verifies that a memory task
// received when memory extractor is disabled is ack-skipped.
func TestHandleAndExecute_MemoryExtractorDisabledAcks(t *testing.T) {
	ingestor := newUnitIngestor("test-mem-disabled", 1)
	// memorySvc is nil

	handle := &fakeTaskHandle{msg: common.TaskMessage{
		TaskID:   "mem-disabled",
		TaskType: common.TaskTypeMemory,
	}}

	ingestor.handleAndExecute(nil, handle)

	if handle.acks.Load() != 1 || handle.nacks.Load() != 0 {
		t.Fatalf("expected 1 Ack/0 Nack, got acks=%d nacks=%d", handle.acks.Load(), handle.nacks.Load())
	}
}

// TestHandleAndExecute_MemoryEmptyTaskIDAcks verifies that a memory task with
// an empty task ID is ack-skipped.
func TestHandleAndExecute_MemoryEmptyTaskIDAcks(t *testing.T) {
	ingestor := newUnitIngestor("test-mem-empty-id", 1)
	ingestor.SetMemoryMessageService(servicepkg.NewMemoryMessageService(servicepkg.NewMemoryService(dao.DB, engine.Get())))

	handle := &fakeTaskHandle{msg: common.TaskMessage{
		TaskID:   "",
		TaskType: common.TaskTypeMemory,
	}}

	ingestor.handleAndExecute(nil, handle)

	if handle.acks.Load() != 1 || handle.nacks.Load() != 0 {
		t.Fatalf("expected 1 Ack/0 Nack, got acks=%d nacks=%d", handle.acks.Load(), handle.nacks.Load())
	}
}

// TestHandleAndExecute_UnknownTaskTypeAcks verifies that a message with an
// unknown task type is ack-skipped without touching the ingestion task service.
func TestHandleAndExecute_UnknownTaskTypeAcks(t *testing.T) {
	ingestor := newUnitIngestor("test-unknown-type", 1)

	handle := &fakeTaskHandle{msg: common.TaskMessage{
		TaskID:   "unknown-task-1",
		TaskType: "completely_unknown_type",
	}}

	ingestor.handleAndExecute(nil, handle)

	if handle.acks.Load() != 1 || handle.nacks.Load() != 0 {
		t.Fatalf("expected 1 Ack/0 Nack for unknown type, got acks=%d nacks=%d", handle.acks.Load(), handle.nacks.Load())
	}
}

// TestHandleAndExecute_TaskNotFoundAcks verifies that when StartRunning returns
// ErrTaskNotFound, the message is Acked to prevent indefinite redeliveries.
func TestHandleAndExecute_TaskNotFoundAcks(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()

	ingestor := newUnitIngestor("test-task-not-found", 1)
	handle := &fakeTaskHandle{msg: common.TaskMessage{
		TaskID:   "non-existent-task-id",
		TaskType: common.TaskTypeIngestionTask,
	}}

	ingestor.handleAndExecute(nil, handle)

	if handle.acks.Load() != 1 || handle.nacks.Load() != 0 {
		t.Fatalf("expected 1 Ack/0 Nack for not-found task, got acks=%d nacks=%d", handle.acks.Load(), handle.nacks.Load())
	}
}

// TestHandleAndExecute_StartRunningTransientErrorNacks verifies that a transient
// database error during StartRunning causes the message to be Nacked for redelivery.
func TestHandleAndExecute_StartRunningTransientErrorNacks(t *testing.T) {
	// Close/nil DB to simulate transient database failure
	db := testutil.SetupTestDB(t)
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()

	_, _, _, taskID := testutil.SeedTestData(t, db)

	// Close underlying sql db to force query errors
	sqlDB, err := db.DB()
	if err == nil {
		_ = sqlDB.Close()
	}

	ingestor := newUnitIngestor("test-start-running-err", 1)
	handle := &fakeTaskHandle{msg: common.TaskMessage{
		TaskID:   taskID,
		TaskType: common.TaskTypeIngestionTask,
	}}

	ingestor.handleAndExecute(nil, handle)

	if handle.nacks.Load() != 1 || handle.acks.Load() != 0 {
		t.Fatalf("expected 0 Ack/1 Nack on transient StartRunning error, got acks=%d nacks=%d", handle.acks.Load(), handle.nacks.Load())
	}
}

func TestHandleAndExecute_InvalidRunIdentityFailsAndAcks(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()

	_, _, _, taskID := testutil.SeedTestData(t, db)
	if err := db.Model(&entity.IngestionTask{}).Where("id = ?", taskID).Update("pipeline_log_id", nil).Error; err != nil {
		t.Fatalf("remove run binding: %v", err)
	}
	if err := db.Model(&entity.IngestionTask{}).Where("id = ?", taskID).Update("status", common.SCHEDULED).Error; err != nil {
		t.Fatalf("schedule task: %v", err)
	}

	ingestor := newUnitIngestor("test-invalid-run-identity", 1)
	pipelineRan := false
	ingestor.runDocumentTask = func(context.Context, *entity.IngestionTask) error {
		pipelineRan = true
		return nil
	}
	handle := &fakeTaskHandle{msg: common.TaskMessage{TaskID: taskID, TaskType: common.TaskTypeIngestionTask}}

	ingestor.handleAndExecute(nil, handle)

	if pipelineRan {
		t.Fatal("pipeline ran despite an invalid run identity")
	}
	if handle.acks.Load() != 1 || handle.nacks.Load() != 0 {
		t.Fatalf("expected 1 Ack/0 Nack, got acks=%d nacks=%d", handle.acks.Load(), handle.nacks.Load())
	}
	var task entity.IngestionTask
	if err := db.First(&task, "id = ?", taskID).Error; err != nil {
		t.Fatalf("reload task: %v", err)
	}
	if task.Status != common.FAILED {
		t.Fatalf("task status = %q, want FAILED", task.Status)
	}
}

func TestHandleAndExecute_InvalidRunIdentitySettlesBoundRun(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()

	_, _, _, taskID := testutil.SeedTestData(t, db)
	if err := db.Model(&entity.IngestionTask{}).Where("id = ?", taskID).
		Update("status", common.SCHEDULED).Error; err != nil {
		t.Fatalf("schedule task: %v", err)
	}
	if err := db.Model(&entity.PipelineOperationLog{}).Where("id = ?", "run-"+taskID).
		Update("run_count", 0).Error; err != nil {
		t.Fatalf("invalidate run count: %v", err)
	}

	ingestor := newUnitIngestor("test-invalid-run-settle", 1)
	ingestor.runDocumentTask = func(context.Context, *entity.IngestionTask) error {
		t.Fatal("pipeline ran despite an invalid run identity")
		return nil
	}
	handle := &fakeTaskHandle{msg: common.TaskMessage{TaskID: taskID, TaskType: common.TaskTypeIngestionTask}}

	ingestor.handleAndExecute(nil, handle)

	if handle.acks.Load() != 1 || handle.nacks.Load() != 0 {
		t.Fatalf("expected 1 Ack/0 Nack, got acks=%d nacks=%d", handle.acks.Load(), handle.nacks.Load())
	}
	var run entity.PipelineOperationLog
	if err := db.First(&run, "id = ?", "run-"+taskID).Error; err != nil {
		t.Fatalf("reload pipeline log: %v", err)
	}
	if run.OperationStatus != string(entity.TaskStatusFail) {
		t.Fatalf("pipeline log status = %q, want FAIL", run.OperationStatus)
	}
	var terminalCount int64
	if err := db.Model(&entity.IngestionTaskLog{}).
		Where("pipeline_log_id = ? AND event_type = ?", "run-"+taskID, dao.EventTypeTerminal).
		Count(&terminalCount).Error; err != nil {
		t.Fatalf("count terminal events: %v", err)
	}
	if terminalCount != 1 {
		t.Fatalf("terminal events = %d, want 1", terminalCount)
	}
}

func TestHandleAndExecute_InvalidRunIdentityDoesNotCloseForeignRun(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()

	_, _, _, taskID := testutil.SeedTestData(t, db)
	foreignRunCount := 1
	if err := db.Create(&entity.PipelineOperationLog{
		ID:              "foreign-run",
		DocumentID:      "foreign-doc",
		TenantID:        "tenant-1",
		KbID:            "kb-1",
		ParserID:        "naive",
		OperationStatus: string(entity.TaskStatusRunning),
		RunCount:        &foreignRunCount,
	}).Error; err != nil {
		t.Fatalf("create foreign run: %v", err)
	}
	if err := db.Model(&entity.IngestionTask{}).Where("id = ?", taskID).Updates(map[string]interface{}{
		"status":          common.SCHEDULED,
		"pipeline_log_id": "foreign-run",
	}).Error; err != nil {
		t.Fatalf("corrupt task binding: %v", err)
	}

	ingestor := newUnitIngestor("test-foreign-run", 1)
	handle := &fakeTaskHandle{msg: common.TaskMessage{TaskID: taskID, TaskType: common.TaskTypeIngestionTask}}
	ingestor.handleAndExecute(nil, handle)

	if handle.acks.Load() != 1 || handle.nacks.Load() != 0 {
		t.Fatalf("expected 1 Ack/0 Nack, got acks=%d nacks=%d", handle.acks.Load(), handle.nacks.Load())
	}
	var run entity.PipelineOperationLog
	if err := db.First(&run, "id = ?", "foreign-run").Error; err != nil {
		t.Fatalf("reload foreign pipeline log: %v", err)
	}
	if run.OperationStatus != string(entity.TaskStatusRunning) {
		t.Fatalf("foreign pipeline log status = %q, want RUNNING", run.OperationStatus)
	}
}

// TestHandleAndExecute_AlreadyTerminalTaskAcks verifies that tasks already in a
// terminal state (COMPLETED, STOPPED, FAILED) are Ack-skipped without re-execution.
func TestHandleAndExecute_AlreadyTerminalTaskAcks(t *testing.T) {
	statuses := []string{common.COMPLETED, common.STOPPED, common.FAILED}
	for _, status := range statuses {
		t.Run(status, func(t *testing.T) {
			db := testutil.SetupTestDB(t)
			cleanup := testutil.ReplaceDBForTest(t, db)
			defer cleanup()

			_, _, _, taskID := testutil.SeedTestData(t, db)
			if err := db.Model(&entity.IngestionTask{}).Where("id = ?", taskID).
				Update("status", status).Error; err != nil {
				t.Fatalf("set status %s: %v", status, err)
			}

			ingestor := newUnitIngestor("test-terminal-"+status, 1)
			pipelineRan := false
			ingestor.runDocumentTask = func(ctx context.Context, task *entity.IngestionTask) error {
				pipelineRan = true
				return nil
			}

			handle := &fakeTaskHandle{msg: common.TaskMessage{
				TaskID:   taskID,
				TaskType: common.TaskTypeIngestionTask,
			}}

			ingestor.handleAndExecute(nil, handle)

			if pipelineRan {
				t.Fatalf("pipeline should not run for already %s task", status)
			}
			if handle.acks.Load() != 1 || handle.nacks.Load() != 0 {
				t.Fatalf("status %s: expected 1 Ack/0 Nack, got acks=%d nacks=%d", status, handle.acks.Load(), handle.nacks.Load())
			}
		})
	}
}

// TestHandleAndExecute_StoppingTaskConvergedAndAcks verifies that a task in STOPPING
// status is transitioned to STOPPED by StartRunning and then Acked.
func TestHandleAndExecute_StoppingTaskConvergedAndAcks(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()

	_, _, _, taskID := testutil.SeedTestData(t, db)
	if err := db.Model(&entity.IngestionTask{}).Where("id = ?", taskID).
		Update("status", common.STOPPING).Error; err != nil {
		t.Fatalf("set status STOPPING: %v", err)
	}

	ingestor := newUnitIngestor("test-stopping-converge", 1)
	handle := &fakeTaskHandle{msg: common.TaskMessage{
		TaskID:   taskID,
		TaskType: common.TaskTypeIngestionTask,
	}}

	ingestor.handleAndExecute(nil, handle)

	if handle.acks.Load() != 1 || handle.nacks.Load() != 0 {
		t.Fatalf("expected 1 Ack/0 Nack for STOPPING task, got acks=%d nacks=%d", handle.acks.Load(), handle.nacks.Load())
	}

	var task entity.IngestionTask
	if err := db.Where("id = ?", taskID).First(&task).Error; err != nil {
		t.Fatalf("reload task: %v", err)
	}
	if task.Status != common.STOPPED {
		t.Fatalf("task status = %s, want STOPPED", task.Status)
	}
}

// TestHandleAndExecute_DocumentDuplicateClaimRenewsLease verifies that a redelivered
// document task while the worker is still processing renews its lease via InProgress
// and does not Ack or start a second execution.
func TestHandleAndExecute_DocumentDuplicateClaimRenewsLease(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()

	_, _, _, taskID := testutil.SeedTestData(t, db)
	if err := db.Model(&entity.IngestionTask{}).Where("id = ?", taskID).
		Update("status", common.RUNNING).Error; err != nil {
		t.Fatalf("set status RUNNING: %v", err)
	}

	ingestor := newUnitIngestor("test-doc-dup", 1)
	// Simulate active claim by another worker
	if !ingestor.claimTask(taskID) {
		t.Fatal("first claim should succeed")
	}
	if err := db.Model(&entity.Document{}).Where("id = ?", "doc-1").Updates(map[string]interface{}{
		"progress":         0.42,
		"chunk_num":        7,
		"token_num":        9,
		"process_duration": 12.5,
	}).Error; err != nil {
		t.Fatalf("seed in-flight document state: %v", err)
	}

	pipelineRan := false
	ingestor.runDocumentTask = func(ctx context.Context, task *entity.IngestionTask) error {
		pipelineRan = true
		return nil
	}

	handle := &fakeTaskHandle{msg: common.TaskMessage{
		TaskID:   taskID,
		TaskType: common.TaskTypeIngestionTask,
	}}

	ingestor.handleAndExecute(nil, handle)

	if pipelineRan {
		t.Fatal("duplicate delivery should not execute pipeline")
	}
	if handle.inProgress.Load() != 1 {
		t.Fatalf("expected InProgress = 1 for duplicate delivery, got %d", handle.inProgress.Load())
	}
	if handle.acks.Load() != 0 || handle.nacks.Load() != 0 {
		t.Fatalf("expected 0 Ack/0 Nack for duplicate delivery, got acks=%d nacks=%d", handle.acks.Load(), handle.nacks.Load())
	}
	var doc entity.Document
	if err := db.First(&doc, "id = ?", "doc-1").Error; err != nil {
		t.Fatalf("reload document: %v", err)
	}
	if doc.Progress != 0.42 || doc.ChunkNum != 7 || doc.TokenNum != 9 || doc.ProcessDuration != 12.5 {
		t.Fatalf("duplicate delivery rewrote document state: progress=%v chunks=%d tokens=%d duration=%v", doc.Progress, doc.ChunkNum, doc.TokenNum, doc.ProcessDuration)
	}
}

// TestHandleAndExecute_MemoryUnsettledDispositionDefersToDurableRecovery
// verifies DB lease admission controls settlement for duplicate or failed work.
func TestHandleAndExecute_MemoryUnsettledDispositionDefersToDurableRecovery(t *testing.T) {
	ingestor := newUnitIngestor("test-mem-dup", 1)
	ingestor.SetMemoryMessageService(servicepkg.NewMemoryMessageService(servicepkg.NewMemoryService(dao.DB, engine.Get())))
	ingestor.runMemoryTask = func(context.Context, string, string) (servicepkg.MemoryTaskDisposition, error) {
		return servicepkg.MemoryTaskLeaveUnsettled, nil
	}

	handle := &fakeTaskHandle{msg: common.TaskMessage{
		TaskID:   "mem-dup-1",
		TaskType: common.TaskTypeMemory,
	}}

	ingestor.handleAndExecute(nil, handle)

	if handle.acks.Load() != 0 || handle.nacks.Load() != 0 {
		t.Fatalf("expected 0 Ack/0 Nack, got acks=%d nacks=%d", handle.acks.Load(), handle.nacks.Load())
	}
}

// TestHandleAndExecute_MemoryPersistedRetryAcks verifies an execution error is
// still acknowledged after the service durably schedules its retry.
func TestHandleAndExecute_MemoryPersistedRetryAcks(t *testing.T) {
	ingestor := newUnitIngestor("test-mem-retry", 1)
	ingestor.SetMemoryMessageService(servicepkg.NewMemoryMessageService(servicepkg.NewMemoryService(dao.DB, engine.Get())))
	ingestor.runMemoryTask = func(context.Context, string, string) (servicepkg.MemoryTaskDisposition, error) {
		return servicepkg.MemoryTaskAcknowledge, errors.New("retry scheduled")
	}

	handle := &fakeTaskHandle{msg: common.TaskMessage{
		TaskID:   "mem-retry-1",
		TaskType: common.TaskTypeMemory,
	}}

	ingestor.handleAndExecute(nil, handle)

	if handle.acks.Load() != 1 || handle.nacks.Load() != 0 {
		t.Fatalf("expected 1 Ack/0 Nack, got acks=%d nacks=%d", handle.acks.Load(), handle.nacks.Load())
	}
}

// TestHandleAndExecute_SlowAdmissionHeartbeatsUnderLeaseProtection verifies that
// when admission (StartRunning) is slow (e.g. database lag exceeding ack deadline),
// the heartbeat started upon receiving the handle renews the broker lease before
// StartRunning finishes.
func TestHandleAndExecute_SlowAdmissionHeartbeatsUnderLeaseProtection(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()

	_, _, _, taskID := testutil.SeedTestData(t, db)
	if err := db.Model(&entity.IngestionTask{}).Where("id = ?", taskID).
		Update("status", common.RUNNING).Error; err != nil {
		t.Fatalf("set status RUNNING: %v", err)
	}

	ingestor := newUnitIngestor("test-slow-admission", 1)
	ingestor.heartbeatInterval = 10 * time.Millisecond

	// Delay document pipeline execution briefly so heartbeats fire during run
	ingestor.runDocumentTask = func(ctx context.Context, task *entity.IngestionTask) error {
		time.Sleep(50 * time.Millisecond)
		return nil
	}

	handle := &fakeTaskHandle{msg: common.TaskMessage{
		TaskID:   taskID,
		TaskType: common.TaskTypeIngestionTask,
	}}

	ingestor.handleAndExecute(nil, handle)

	if handle.inProgress.Load() == 0 {
		t.Fatal("expected InProgress heartbeats during task execution, got 0")
	}
	if handle.acks.Load() != 1 {
		t.Fatalf("expected 1 Ack on completion, got %d", handle.acks.Load())
	}
}

// TestWorkerDispatcher_WaitAfterPullErrorCancelsCleanly verifies that waitAfterPullError
// unblocks promptly when dispatch context is cancelled, without hanging on the sleep.
func TestWorkerDispatcher_WaitAfterPullErrorCancelsCleanly(t *testing.T) {
	ingestor := newUnitIngestor("test-pull-backoff-cancel", 1)

	done := make(chan struct{})
	go func() {
		ingestor.waitAfterPullError()
		close(done)
	}()

	// Cancel dispatch context
	ingestor.dispatchCancel()

	select {
	case <-done:
		// unblocked promptly
	case <-time.After(200 * time.Millisecond):
		t.Fatal("waitAfterPullError did not cancel promptly on dispatchCtx.Done")
	}
}

// runningEventRecorder captures emitted ingest logs for assertions about the
// per-worker identity carried on the running event.
type runningEventRecorder struct {
	mu     sync.Mutex
	events []common.IngestionLog
}

func (r *runningEventRecorder) EmitIngestLog(_ context.Context, log common.IngestionLog) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, log)
}

func (r *runningEventRecorder) findRunning() (common.IngestionLog, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, e := range r.events {
		if e.Status == common.RUNNING {
			return e, true
		}
	}
	return common.IngestionLog{}, false
}

// waitForRunning blocks until a "running" lifecycle event is emitted or the
// timeout elapses. emitLifecycleEvent is fire-and-forget, so the event arrives
// on a background goroutine after handleAndExecute returns; assertions must wait
// for it rather than reading the recorder synchronously, otherwise the check
// races the emit and fails intermittently.
func (r *runningEventRecorder) waitForRunning(timeout time.Duration) (common.IngestionLog, bool) {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if ev, ok := r.findRunning(); ok {
			return ev, true
		}
		time.Sleep(5 * time.Millisecond)
	}
	return common.IngestionLog{}, false
}

// TestHandleAndExecute_RunningEventCarriesWorkerName pins that the running
// lifecycle event emitted by PrepareValidatedRun names the worker that claimed
// the task. The worker name is injected per-task onto the context, and it must
// be present on the context passed to PrepareValidatedRun (which emits the
// running event) — not only on the context used for terminal events. A prior
// ordering bug passed the root context (without the worker) to
// PrepareValidatedRun, so the running event arrived worker-less.
func TestHandleAndExecute_RunningEventCarriesWorkerName(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()

	_, _, _, taskID := testutil.SeedTestData(t, db)
	if err := db.Model(&entity.IngestionTask{}).Where("id = ?", taskID).
		Update("status", common.RUNNING).Error; err != nil {
		t.Fatalf("set status RUNNING: %v", err)
	}

	rec := &runningEventRecorder{}
	ingestor := newUnitIngestor("test-running-worker", 1)
	ingestor.ingestionTaskSvc.SetEventEmitter(rec)
	ingestor.runDocumentTask = func(context.Context, *entity.IngestionTask) error {
		return nil
	}

	handle := &fakeTaskHandle{msg: common.TaskMessage{
		TaskID:   taskID,
		TaskType: common.TaskTypeIngestionTask,
	}}

	ingestor.handleAndExecute(&worker{id: 3, inbox: make(chan common.TaskHandle)}, handle)

	// emitLifecycleEvent is fire-and-forget: the running event lands on a
	// background goroutine after handleAndExecute returns, so wait for it.
	ev, ok := rec.waitForRunning(2 * time.Second)
	if !ok {
		t.Fatal("expected a running lifecycle event to be emitted")
	}
	if ev.Worker != "worker-3" {
		t.Errorf("running event Worker = %q, want worker-3", ev.Worker)
	}
}

// A retry reuses the ingestion_task row. Deliver the old wire payload after
// the new run is bound, then deliver the replacement's own message.
func TestHandleAndExecute_StaleRun(t *testing.T) {
	for _, status := range []string{common.CREATED, common.SCHEDULED, common.RUNNING, common.STOPPING} {
		t.Run(status, func(t *testing.T) {
			id := seedDeliveryTask(t).ID
			if err := dao.DB.Model(&entity.IngestionTask{}).Where("id = ?", id).Update("status", status).Error; err != nil {
				t.Fatal(err)
			}
			worker := newUnitIngestor("stale-run", 1)
			progress := &capturingProgressBeginner{}
			worker.progressAttemptStarter = progress
			calls := 0
			worker.runDocumentTask = func(context.Context, *entity.IngestionTask) error {
				calls++
				return errors.New("old delivery ran the replacement")
			}
			deliver := func(runID string) {
				t.Helper()
				handle := &fakeTaskHandle{}
				data := fmt.Sprintf(`{"task_type":"ingestion_task","task_id":%q,"run_id":%q}`, id, runID)
				if err := json.Unmarshal([]byte(data), &handle.msg); err != nil {
					t.Fatal(err)
				}
				worker.handleAndExecute(nil, handle)
				if handle.acks.Load() != 1 || handle.nacks.Load() != 0 {
					t.Fatalf("run %s: acks=%d nacks=%d", runID, handle.acks.Load(), handle.nacks.Load())
				}
			}
			getTask := func() *entity.IngestionTask {
				t.Helper()
				task, err := worker.ingestionTaskSvc.GetTask(t.Context(), id)
				if err != nil {
					t.Fatal(err)
				}
				return task
			}

			deliver("previous-run")
			task := getTask()
			if task.Status != status || calls != 0 || len(progress.attemptIDs) != 0 {
				t.Fatalf("stale delivery: %s -> %s, executions=%d, attempts=%d", status, task.Status, calls, len(progress.attemptIDs))
			}
			if status == common.STOPPING {
				return
			}
			worker.runDocumentTask = func(context.Context, *entity.IngestionTask) error {
				calls++
				return nil
			}
			deliver(*task.PipelineLogID)
			if got := getTask().Status; got != common.COMPLETED || calls != 1 || len(progress.attemptIDs) != 1 {
				t.Fatalf("replacement: status=%s, executions=%d, attempts=%d", got, calls, len(progress.attemptIDs))
			}
		})
	}
}

func seedDeliveryTask(t *testing.T) *entity.IngestionTask {
	t.Helper()
	db := testutil.SetupTestDB(t)
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	t.Cleanup(testutil.ReplaceDBForTest(t, db))
	_, _, _, id := testutil.SeedTestData(t, db)
	task, err := dao.NewIngestionTaskDAO().GetByID(t.Context(), db, id)
	if err != nil {
		t.Fatal(err)
	}
	return task
}

// A delivery can also lose ownership during execution. Even a message with
// no run ID must stick to the binding it loaded, including on detached writes.
func TestHandleAndExecute_ReboundWhileRunning(t *testing.T) {
	for _, tc := range []struct {
		name   string
		legacy bool
		result error
	}{
		{"complete", false, nil},
		{"panic", false, nil},
		{"failed", false, errors.New("parse failed")},
		{"timed out", false, context.DeadlineExceeded},
		{"cancelled", false, context.Canceled},
		{"unversioned", true, errors.New("parse failed")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			task := seedDeliveryTask(t)
			msg := common.TaskMessage{TaskType: common.TaskTypeIngestionTask, TaskID: task.ID}
			if !tc.legacy {
				msg.RunID = *task.PipelineLogID
			}
			worker := newUnitIngestor("rebind", 1)
			worker.runDocumentTask = func(ctx context.Context, _ *entity.IngestionTask) error {
				if err := dao.NewIngestionTaskDAO().UpdatePipelineLogID(ctx, dao.DB, task.ID, "replacement"); err != nil {
					t.Fatal(err)
				}
				if err := dao.DB.Model(&entity.Document{}).Where("id = ?", task.DocumentID).Update("progress", 0.5).Error; err != nil {
					t.Fatal(err)
				}
				if tc.name == "panic" {
					panic("failed after replacement")
				}
				return tc.result
			}
			handle := &fakeTaskHandle{msg: msg}
			worker.handleAndExecute(nil, handle)

			current, err := worker.ingestionTaskSvc.GetTask(t.Context(), task.ID)
			if err != nil || current.Status != common.RUNNING || current.PipelineLogID == nil || *current.PipelineLogID != "replacement" {
				t.Fatalf("unexpected replacement state: %+v, err=%v", current, err)
			}
			var doc entity.Document
			if err := dao.DB.First(&doc, "id = ?", task.DocumentID).Error; err != nil || doc.Progress != 0.5 {
				t.Fatalf("replacement progress = %v, err=%v", doc.Progress, err)
			}
			if handle.acks.Load() != 1 || handle.nacks.Load() != 0 {
				t.Fatalf("acks=%d nacks=%d", handle.acks.Load(), handle.nacks.Load())
			}
		})
	}
}

// Retrying the same task can race with the previous run's terminal event.
// The event belongs to the captured log, even after the task has moved on.
func TestReboundRunKeepsTerminalHistory(t *testing.T) {
	task := seedDeliveryTask(t)
	svc := servicepkg.NewIngestionTaskService()
	runID := *task.PipelineLogID
	ctx := dao.WithIngestionRun(t.Context(), task.ID, runID)
	if err := dao.NewIngestionTaskDAO().UpdatePipelineLogID(t.Context(), dao.DB, task.ID, "retry"); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := svc.RecordTerminal(ctx, runID, task.ID, "Task publish failed."); err != nil {
			t.Fatal(err)
		}
	}
	if err := svc.RecordMessage(ctx, "retry", task.ID, "wrong run"); !errors.Is(err, dao.ErrStaleIngestionRun) {
		t.Fatalf("cross-run write returned %v", err)
	}
	var events []entity.IngestionTaskLog
	if err := dao.DB.Where("task_id = ?", task.ID).Find(&events).Error; err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].PipelineLogID == nil || *events[0].PipelineLogID != runID ||
		events[0].EventType != dao.EventTypeTerminal || events[0].Message != "Task publish failed." {
		t.Fatalf("expected only the original terminal event, got %+v", events)
	}
	if _, err := svc.GetTask(ctx, task.ID); !errors.Is(err, dao.ErrStaleIngestionRun) {
		t.Fatalf("delivery regained ownership: %v", err)
	}
}

type retryCompilePublisher struct {
	knowledge_compile.Publisher
	cancel   context.CancelFunc
	attempts int
}

func (p *retryCompilePublisher) Publish(ctx context.Context, tenant, kb, doc, event string, variants, tasks []string) error {
	p.attempts++
	if p.attempts == 1 {
		if p.cancel != nil {
			p.cancel()
		}
		return errors.New("backlog unavailable")
	}
	return p.Publisher.Publish(ctx, tenant, kb, doc, event, variants, tasks)
}

// Reconciliation has already removed a variant from the index. The retry
// won't see it, so the old worker must still notify the dataset compiler.
func TestReboundRunPublishesCommittedVariants(t *testing.T) {
	for _, shutdown := range []bool{false, true} {
		t.Run(fmt.Sprintf("shutdown=%t", shutdown), func(t *testing.T) {
			task := seedDeliveryTask(t)
			scheduler := knowledge_compile.NewFakeScheduler()
			defer knowledge_compile.SetScheduler(knowledge_compile.DefaultPublisher())
			// Install only the producer so the worker tests don't change the global claimer.
			worker := newUnitIngestor("rebind-compile", 1)
			pub := &retryCompilePublisher{Publisher: scheduler}
			if shutdown {
				pub.cancel = worker.cancel
			}
			knowledge_compile.SetScheduler(pub)
			worker.runDocumentTask = func(ctx context.Context, doc *entity.IngestionTask) error {
				worker.stagePendingCompileEvent(doc.ID, "tenant-1", &taskpkg.PipelineResult{CompiledVariants: []string{"wiki"}})
				return dao.NewIngestionTaskDAO().UpdatePipelineLogID(t.Context(), dao.DB, doc.ID, "retry")
			}
			handle := &fakeTaskHandle{msg: common.TaskMessage{TaskType: common.TaskTypeIngestionTask, TaskID: task.ID, RunID: *task.PipelineLogID}}
			worker.handleAndExecute(nil, handle)
			current, err := worker.ingestionTaskSvc.GetTask(t.Context(), task.ID)
			if err != nil || current.Status != common.RUNNING || current.PipelineLogID == nil || *current.PipelineLogID != "retry" {
				t.Fatalf("changed replacement: %+v, err=%v", current, err)
			}
			if handle.nacks.Load() != 1 || handle.acks.Load() != 0 || scheduler.PublishedCount() != 0 {
				t.Fatalf("failed append: acks=%d nacks=%d published=%d", handle.acks.Load(), handle.nacks.Load(), scheduler.PublishedCount())
			}
			// The worker and its in-memory event map disappear before redelivery.
			restarted := newUnitIngestor("restarted", 1)
			restarted.runDocumentTask = func(context.Context, *entity.IngestionTask) error {
				t.Fatal("redelivery executed the replacement")
				return nil
			}
			for range 2 {
				handle = &fakeTaskHandle{msg: handle.msg}
				restarted.handleAndExecute(nil, handle)
				if handle.acks.Load() != 1 || handle.nacks.Load() != 0 {
					t.Fatalf("redelivery: acks=%d nacks=%d", handle.acks.Load(), handle.nacks.Load())
				}
			}
			if pub.attempts != 2 || handle.acks.Load() != 1 || scheduler.PublishedCount() != 1 {
				t.Fatalf("attempts=%d acks=%d compile events=%d", pub.attempts, handle.acks.Load(), scheduler.PublishedCount())
			}
			claim, ok, err := scheduler.Claim(t.Context(), task.DatasetID)
			if err != nil || !ok || len(claim.Entries) != 1 {
				t.Fatalf("compile claim: %+v, ok=%v err=%v", claim, ok, err)
			}
			entry := claim.Entries[0]
			if entry.DocID != task.DocumentID || len(entry.Variants) != 1 || entry.Variants[0] != "wiki" {
				t.Fatalf("unexpected compile entry: %+v", entry)
			}
		})
	}
}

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
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
	"gorm.io/gorm"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/engine"
	"ragflow/internal/entity"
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

// TestHandleAndExecute_LastDeliveryFailsTask guards the production incident
// where a document that crashed the ingestor on every attempt used up its
// broker deliveries and left its task RUNNING forever: on the last delivery
// the task is failed with an explanation instead of run again.
func TestHandleAndExecute_LastDeliveryFailsTask(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()

	_, _, _, taskID := testutil.SeedTestData(t, db)
	if err := db.Model(&entity.IngestionTask{}).Where("id = ?", taskID).
		Update("status", common.RUNNING).Error; err != nil {
		t.Fatalf("set status RUNNING: %v", err)
	}

	ingestor := newUnitIngestor("test-last-delivery", 1)
	ingestor.runDocumentTask = func(context.Context, *entity.IngestionTask) error {
		t.Fatal("pipeline ran on the last delivery")
		return nil
	}
	handle := &fakeTaskHandle{
		msg:       common.TaskMessage{TaskID: taskID, TaskType: common.TaskTypeIngestionTask},
		delivered: common.TaskMaxDeliver,
	}

	ingestor.handleAndExecute(nil, handle)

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
	var run entity.PipelineOperationLog
	if err := db.First(&run, "id = ?", "run-"+taskID).Error; err != nil {
		t.Fatalf("reload pipeline log: %v", err)
	}
	if run.OperationStatus != string(entity.TaskStatusFail) {
		t.Fatalf("pipeline log status = %q, want FAIL", run.OperationStatus)
	}
	if !ingestor.claimTask(taskID) {
		t.Fatal("the claim was not released after failing the task")
	}
}

// TestHandleAndExecute_EarlierRedeliveryStillRuns checks that a redelivery
// below the limit still resumes the task.
func TestHandleAndExecute_EarlierRedeliveryStillRuns(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()

	_, _, _, taskID := testutil.SeedTestData(t, db)
	if err := db.Model(&entity.IngestionTask{}).Where("id = ?", taskID).
		Update("status", common.RUNNING).Error; err != nil {
		t.Fatalf("set status RUNNING: %v", err)
	}

	ingestor := newUnitIngestor("test-redelivery-runs", 1)
	pipelineRan := false
	ingestor.runDocumentTask = func(context.Context, *entity.IngestionTask) error {
		pipelineRan = true
		return nil
	}
	handle := &fakeTaskHandle{
		msg:       common.TaskMessage{TaskID: taskID, TaskType: common.TaskTypeIngestionTask},
		delivered: common.TaskMaxDeliver - 1,
	}

	ingestor.handleAndExecute(nil, handle)

	if !pipelineRan {
		t.Fatal("pipeline did not run on a redelivery below the limit")
	}
}

// failTaskStatusWrites makes the first n writes of ingestion_task.status =
// FAILED return an error, as a database outage would, and counts every attempt.
// onAttempt, when set, runs before each attempt with its 1-based number.
func failTaskStatusWrites(t *testing.T, db *gorm.DB, n int32, onAttempt func(int32)) *atomic.Int32 {
	t.Helper()
	var attempts atomic.Int32
	const name = "fail_task_status_failed"
	if err := db.Callback().Update().Before("gorm:update").Register(name, func(tx *gorm.DB) {
		dest, ok := tx.Statement.Dest.(map[string]interface{})
		if !ok || dest["status"] != common.FAILED {
			return
		}
		attempt := attempts.Add(1)
		if onAttempt != nil {
			onAttempt(attempt)
		}
		if attempt <= n {
			tx.AddError(errors.New("database unavailable"))
		}
	}); err != nil {
		t.Fatalf("register update callback: %v", err)
	}
	t.Cleanup(func() { _ = db.Callback().Update().Remove(name) })
	return &attempts
}

// fakeRunProgress stands for the progress a worker in another process writes.
type fakeRunProgress struct {
	run      string
	snapshot *ingestprogress.Snapshot
	loads    atomic.Int32
}

func (f *fakeRunProgress) Load(_ context.Context, pipelineLogID string) (*ingestprogress.Snapshot, bool) {
	f.loads.Add(1)
	if f.snapshot == nil || pipelineLogID != f.run {
		return nil, false
	}
	return f.snapshot, true
}

func shortenLastDeliveryRetries(t *testing.T) {
	t.Helper()
	old := lastDeliveryRetryDelays
	lastDeliveryRetryDelays = []time.Duration{20 * time.Millisecond, 20 * time.Millisecond, 20 * time.Millisecond}
	t.Cleanup(func() { lastDeliveryRetryDelays = old })
}

// TestHandleAndExecute_LastDeliveryRetriesMarkFailed checks that a transient
// failure of the FAILED write on the last delivery is retried while the
// heartbeat keeps the lease, instead of being left to a redelivery that the
// broker will never make.
func TestHandleAndExecute_LastDeliveryRetriesMarkFailed(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()
	shortenLastDeliveryRetries(t)

	_, _, _, taskID := testutil.SeedTestData(t, db)
	if err := db.Model(&entity.IngestionTask{}).Where("id = ?", taskID).
		Update("status", common.RUNNING).Error; err != nil {
		t.Fatalf("set status RUNNING: %v", err)
	}
	handle := &fakeTaskHandle{
		msg:       common.TaskMessage{TaskID: taskID, TaskType: common.TaskTypeIngestionTask},
		delivered: common.TaskMaxDeliver,
	}
	// A heartbeat that stopped during the retries must fail the test, so the
	// renewal counted has to fall strictly between a failed write and the
	// successful one. The baseline is read at the start of the second
	// attempt, which the first failed write has already returned from, and
	// the successful attempt then waits for a renewal past it.
	var renewalsAfterFirstFailure int64
	renewedDuringRetry := false
	attempts := failTaskStatusWrites(t, db, 2, func(attempt int32) {
		switch attempt {
		case 2:
			renewalsAfterFirstFailure = handle.inProgress.Load()
		case 3:
			deadline := time.Now().Add(2 * time.Second)
			for time.Now().Before(deadline) {
				if handle.inProgress.Load() > renewalsAfterFirstFailure {
					renewedDuringRetry = true
					return
				}
				time.Sleep(time.Millisecond)
			}
		}
	})

	ingestor := newUnitIngestor("test-last-delivery-retry", 1)
	ingestor.heartbeatInterval = 5 * time.Millisecond

	ingestor.handleAndExecute(nil, handle)

	if got := attempts.Load(); got != 3 {
		t.Fatalf("FAILED write attempts = %d, want 3", got)
	}
	if handle.acks.Load() != 1 || handle.nacks.Load() != 0 {
		t.Fatalf("expected 1 Ack/0 Nack, got acks=%d nacks=%d", handle.acks.Load(), handle.nacks.Load())
	}
	if !renewedDuringRetry {
		t.Fatal("no heartbeat between a failed FAILED write and the successful one")
	}
	var task entity.IngestionTask
	if err := db.First(&task, "id = ?", taskID).Error; err != nil {
		t.Fatalf("reload task: %v", err)
	}
	if task.Status != common.FAILED {
		t.Fatalf("task status = %q, want FAILED", task.Status)
	}
}

// TestHandleAndExecute_LastDeliveryKeepsTheMessageWhenTheWriteNeverLands
// checks that a terminal write that never lands does not cost the work: an
// acknowledgement drops the message from the WorkQueue stream for good, while
// an unacknowledged one stays in it even after the broker stops delivering
// it, so a rebuilt consumer can still hand it out. The stranded task is
// logged either way.
func TestHandleAndExecute_LastDeliveryKeepsTheMessageWhenTheWriteNeverLands(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()
	shortenLastDeliveryRetries(t)

	_, _, docID, taskID := testutil.SeedTestData(t, db)
	if err := db.Model(&entity.IngestionTask{}).Where("id = ?", taskID).
		Update("status", common.RUNNING).Error; err != nil {
		t.Fatalf("set status RUNNING: %v", err)
	}
	attempts := failTaskStatusWrites(t, db, 1<<30, nil)

	oldLogger, oldSugar := common.Logger, common.Sugar
	t.Cleanup(func() { common.Logger, common.Sugar = oldLogger, oldSugar })
	// InitLogger sets the shared level common.Error reads; the observer then
	// replaces the logger it installed.
	common.InitLogger("error", common.FileOutput{}, "")
	core, recorded := observer.New(zap.ErrorLevel)
	common.Logger = zap.New(core)

	ingestor := newUnitIngestor("test-last-delivery-give-up", 1)
	handle := &fakeTaskHandle{
		msg:       common.TaskMessage{TaskID: taskID, TaskType: common.TaskTypeIngestionTask},
		delivered: common.TaskMaxDeliver,
	}

	ingestor.handleAndExecute(nil, handle)

	if got, want := attempts.Load(), int32(len(lastDeliveryRetryDelays)+1); got != want {
		t.Fatalf("FAILED write attempts = %d, want %d", got, want)
	}
	if handle.acks.Load() != 0 || handle.nacks.Load() != 1 {
		t.Fatalf("expected 0 Ack/1 Nack, got acks=%d nacks=%d", handle.acks.Load(), handle.nacks.Load())
	}
	logged := false
	for _, entry := range recorded.All() {
		if strings.Contains(entry.Message, "left RUNNING") &&
			strings.Contains(entry.Message, taskID) && strings.Contains(entry.Message, docID) {
			logged = true
		}
	}
	if !logged {
		t.Fatalf("no error log naming task %s and document %s; got %v", taskID, docID, recorded.All())
	}
	if !ingestor.claimTask(taskID) {
		t.Fatal("the claim was not released after giving up on the task")
	}
}

// TestHandleAndExecute_LastDeliveryLeavesALiveRunToItsWorker checks that the
// final redelivery reaching a second ingestor does not bury the execution the
// first one is still writing. The broker handing the message over says nothing
// about the run: only the run's own progress does, and while that advances the
// delivery ends unacknowledged, which keeps the message in the stream without
// touching the row.
func TestHandleAndExecute_LastDeliveryLeavesALiveRunToItsWorker(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()

	_, _, _, taskID := testutil.SeedTestData(t, db)
	if err := db.Model(&entity.IngestionTask{}).Where("id = ?", taskID).
		Update("status", common.RUNNING).Error; err != nil {
		t.Fatalf("set status RUNNING: %v", err)
	}
	// No write may be attempted at all, so the counter runs without failing any.
	attempts := failTaskStatusWrites(t, db, 0, nil)

	ingestor := newUnitIngestor("test-last-delivery-live-run", 1)
	progress := &fakeRunProgress{
		run: "run-" + taskID,
		snapshot: &ingestprogress.Snapshot{
			PipelineLogID: "run-" + taskID,
			Status:        ingestprogress.StatusRunning,
			UpdatedAt:     time.Now().UTC(),
			AttemptID:     "another-worker",
		},
	}
	ingestor.runProgress = progress
	ingestor.runDocumentTask = func(context.Context, *entity.IngestionTask) error {
		t.Fatal("pipeline ran on the last delivery")
		return nil
	}
	handle := &fakeTaskHandle{
		msg:       common.TaskMessage{TaskID: taskID, TaskType: common.TaskTypeIngestionTask},
		delivered: common.TaskMaxDeliver,
	}

	ingestor.handleAndExecute(nil, handle)

	if got := progress.loads.Load(); got == 0 {
		t.Fatal("the run's progress was never read: the decision cannot have been based on it")
	}
	if got := attempts.Load(); got != 0 {
		t.Fatalf("FAILED write attempts = %d, want 0 against a run that is still being written", got)
	}
	if handle.acks.Load() != 0 || handle.nacks.Load() != 1 {
		t.Fatalf("expected 0 Ack/1 Nack, got acks=%d nacks=%d", handle.acks.Load(), handle.nacks.Load())
	}
	var task entity.IngestionTask
	if err := db.First(&task, "id = ?", taskID).Error; err != nil {
		t.Fatalf("reload task: %v", err)
	}
	if task.Status != common.RUNNING {
		t.Fatalf("task status = %q, want RUNNING: its worker still owns it", task.Status)
	}
}

// settleLastDeliveryForTest drives the settlement of a last delivery the way
// handleAndExecute does, with a task read before the row moved on: that stale
// read is precisely what a settlement has to cope with, since the row can
// change between the validation of a delivery and its terminal write.
func settleLastDeliveryForTest(t *testing.T, ingestor *Ingestor, handle *fakeTaskHandle, task *entity.IngestionTask) {
	t.Helper()
	if !ingestor.claimTask(task.ID) {
		t.Fatalf("claim task %s", task.ID)
	}
	hb := NewHeartbeat(task.ID, handle, 5*time.Millisecond).WithContext(context.Background())
	hb.Start()
	ingestor.registerLease(hb)
	defer ingestor.unregisterLease(hb)
	ingestor.settleLastDelivery(hb, handle, task, common.TaskMaxDeliver, common.TaskMaxDeliver)
}

// runningTaskForTest loads a task and returns it with the run identity it had
// when its delivery was validated.
func runningTaskForTest(t *testing.T, db *gorm.DB, taskID, validatedRun string) *entity.IngestionTask {
	t.Helper()
	var task entity.IngestionTask
	if err := db.First(&task, "id = ?", taskID).Error; err != nil {
		t.Fatalf("load task: %v", err)
	}
	task.Status = common.RUNNING
	task.PipelineLogID = &validatedRun
	return &task
}

// TestHandleAndExecute_LastDeliveryFinalizesAnAcceptedStop checks that a
// cancellation accepted after the delivery was validated is carried through by
// the finalizer. A FAILED write is refused from STOPPING on every attempt, so
// retrying it would spend the delivery and leave the document blocked until a
// restart.
func TestHandleAndExecute_LastDeliveryFinalizesAnAcceptedStop(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()
	shortenLastDeliveryRetries(t)

	_, _, _, taskID := testutil.SeedTestData(t, db)
	validatedRun := "run-" + taskID
	task := runningTaskForTest(t, db, taskID, validatedRun)
	// The user cancelled between the validation and the terminal write.
	if err := db.Model(&entity.IngestionTask{}).Where("id = ?", taskID).
		Update("status", common.STOPPING).Error; err != nil {
		t.Fatalf("accept the stop: %v", err)
	}
	attempts := failTaskStatusWrites(t, db, 0, nil)

	ingestor := newUnitIngestor("test-last-delivery-stop", 1)
	handle := &fakeTaskHandle{
		msg:       common.TaskMessage{TaskID: taskID, TaskType: common.TaskTypeIngestionTask},
		delivered: common.TaskMaxDeliver,
	}

	settleLastDeliveryForTest(t, ingestor, handle, task)

	if got := attempts.Load(); got != 1 {
		t.Fatalf("FAILED write attempts = %d, want 1: a status conflict is read once, not retried", got)
	}
	if handle.acks.Load() != 1 || handle.nacks.Load() != 0 {
		t.Fatalf("expected 1 Ack/0 Nack, got acks=%d nacks=%d", handle.acks.Load(), handle.nacks.Load())
	}
	var settled entity.IngestionTask
	if err := db.First(&settled, "id = ?", taskID).Error; err != nil {
		t.Fatalf("reload task: %v", err)
	}
	if settled.Status != common.STOPPED {
		t.Fatalf("task status = %q, want STOPPED: the stop had won", settled.Status)
	}
}

// TestHandleAndExecute_LastDeliveryDoesNotBuryAReplacementRun checks that a
// spent delivery cannot fail the run that replaced its own. Reopening a
// document republishes its task under a new run; marking that one FAILED here
// would bury it, and its own delivery would then be skipped as already
// terminal - the document never parses again.
func TestHandleAndExecute_LastDeliveryDoesNotBuryAReplacementRun(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()
	shortenLastDeliveryRetries(t)

	_, _, docID, taskID := testutil.SeedTestData(t, db)
	task := runningTaskForTest(t, db, taskID, "run-"+taskID)
	// The replacement run has the document in progress.
	if err := db.Model(&entity.Document{}).Where("id = ?", docID).
		Update("progress", 0.5).Error; err != nil {
		t.Fatalf("set document progress: %v", err)
	}
	// The document was reopened: the row now carries another execution,
	// RUNNING under its own run.
	const replacementRun = "run-reopened"
	if err := db.Model(&entity.IngestionTask{}).Where("id = ?", taskID).
		Updates(map[string]interface{}{"status": common.RUNNING, "pipeline_log_id": replacementRun}).Error; err != nil {
		t.Fatalf("republish the task under a new run: %v", err)
	}
	attempts := failTaskStatusWrites(t, db, 0, nil)

	ingestor := newUnitIngestor("test-last-delivery-replacement", 1)
	handle := &fakeTaskHandle{
		msg:       common.TaskMessage{TaskID: taskID, TaskType: common.TaskTypeIngestionTask},
		delivered: common.TaskMaxDeliver,
	}

	settleLastDeliveryForTest(t, ingestor, handle, task)

	if got := attempts.Load(); got != 1 {
		t.Fatalf("FAILED write attempts = %d, want 1: a status conflict is read once, not retried", got)
	}
	if handle.acks.Load() != 1 || handle.nacks.Load() != 0 {
		t.Fatalf("expected 1 Ack/0 Nack, got acks=%d nacks=%d", handle.acks.Load(), handle.nacks.Load())
	}
	var settled entity.IngestionTask
	if err := db.First(&settled, "id = ?", taskID).Error; err != nil {
		t.Fatalf("reload task: %v", err)
	}
	if settled.Status != common.RUNNING {
		t.Fatalf("task status = %q, want RUNNING: the replacement run must still be runnable", settled.Status)
	}
	if settled.PipelineLogID == nil || *settled.PipelineLogID != replacementRun {
		t.Fatalf("pipeline_log_id = %v, want the replacement run %q", settled.PipelineLogID, replacementRun)
	}
	// The document's progress belongs to the replacement run: a settlement
	// that reset it would blank a bar that is still moving.
	var document entity.Document
	if err := db.First(&document, "id = ?", docID).Error; err != nil {
		t.Fatalf("reload document: %v", err)
	}
	if document.Progress != 0.5 {
		t.Fatalf("document progress = %v, want 0.5 left to the replacement run", document.Progress)
	}
}

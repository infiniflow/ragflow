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
	"sync"
	"testing"
	"time"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/engine"
	"ragflow/internal/entity"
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
// status that no worker owns is finalized to STOPPED and then Acked.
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
	var doc entity.Document
	if err := db.First(&doc, "id = ?", "doc-1").Error; err != nil {
		t.Fatalf("reload document: %v", err)
	}
	if doc.Progress != -1 {
		t.Fatalf("document.progress = %v, want -1", doc.Progress)
	}
	if !ingestor.claimTask(taskID) {
		t.Fatal("claim must be released after finalizing")
	}
}

// TestHandleAndExecute_StoppingTaskWithLiveWorkerIsNotFinalized: a redelivery
// that arrives while the worker is still winding down must leave the task in
// STOPPING, or the user could re-parse next to the old worker.
func TestHandleAndExecute_StoppingTaskWithLiveWorkerIsNotFinalized(t *testing.T) {
	db := testutil.SetupTestDB(t)
	defer testutil.ReplaceDBForTest(t, db)()
	_, _, _, taskID := testutil.SeedTestData(t, db)

	ingestor := newUnitIngestor("test-stopping-owned", 1)
	message := common.TaskMessage{TaskID: taskID, TaskType: common.TaskTypeIngestionTask}
	owner := &fakeTaskHandle{msg: message}
	redelivery := &fakeTaskHandle{msg: message}
	ingestor.runDocumentTask = func(ctx context.Context, task *entity.IngestionTask) error {
		if _, err := ingestor.ingestionTaskSvc.RequestStop(ctx, task.ID); err != nil {
			t.Errorf("RequestStop: %v", err)
		}
		ingestor.handleAndExecute(nil, redelivery)
		current, err := ingestor.ingestionTaskSvc.GetTask(context.WithoutCancel(ctx), task.ID)
		if err != nil {
			t.Errorf("load task: %v", err)
		} else if current.Status != common.STOPPING {
			t.Errorf("status after redelivery = %s, want STOPPING", current.Status)
		}
		return context.Canceled
	}

	ingestor.handleAndExecute(nil, owner)

	if redelivery.inProgress.Load() != 1 || redelivery.acks.Load() != 0 || redelivery.nacks.Load() != 0 {
		t.Fatalf("redelivery: inProgress=%d acks=%d nacks=%d, want 1/0/0",
			redelivery.inProgress.Load(), redelivery.acks.Load(), redelivery.nacks.Load())
	}
	if owner.acks.Load() != 1 || owner.nacks.Load() != 0 {
		t.Fatalf("owner: acks=%d nacks=%d, want 1/0", owner.acks.Load(), owner.nacks.Load())
	}
	task, err := ingestor.ingestionTaskSvc.GetTask(t.Context(), taskID)
	if err != nil {
		t.Fatalf("load task: %v", err)
	}
	if task.Status != common.STOPPED {
		t.Fatalf("status = %s, want STOPPED settled by the owning worker", task.Status)
	}
}

// TestHandleAndExecute_LateWorkerLeavesReplacedRunAlone: another process can
// finalize the stop and let the user re-parse while this worker still runs. No
// outcome of the old run may reach the new one.
func TestHandleAndExecute_LateWorkerLeavesReplacedRunAlone(t *testing.T) {
	for name, outcome := range map[string]func() error{
		"success":  func() error { return nil },
		"canceled": func() error { return context.Canceled },
		"timeout":  func() error { return context.DeadlineExceeded },
		"failure":  func() error { return errors.New("boom") },
		"panic":    func() error { panic("boom") },
	} {
		t.Run(name, func(t *testing.T) {
			db := testutil.SetupTestDB(t)
			defer testutil.ReplaceDBForTest(t, db)()
			_, _, docID, taskID := testutil.SeedTestData(t, db)

			ingestor := newUnitIngestor("test-late-worker", 1)
			ingestor.runDocumentTask = func(context.Context, *entity.IngestionTask) error {
				if err := db.Model(&entity.IngestionTask{}).Where("id = ?", taskID).
					Updates(map[string]interface{}{"pipeline_log_id": "run-new", "status": common.RUNNING}).Error; err != nil {
					t.Errorf("start new run: %v", err)
				}
				if err := db.Model(&entity.Document{}).Where("id = ?", docID).Update("progress", 0.4).Error; err != nil {
					t.Errorf("set new run progress: %v", err)
				}
				return outcome()
			}
			handle := &fakeTaskHandle{msg: common.TaskMessage{TaskID: taskID, TaskType: common.TaskTypeIngestionTask}}

			ingestor.handleAndExecute(nil, handle)

			task, err := ingestor.ingestionTaskSvc.GetTask(t.Context(), taskID)
			if err != nil {
				t.Fatalf("load task: %v", err)
			}
			if task.Status != common.RUNNING {
				t.Fatalf("new run status = %s, want RUNNING", task.Status)
			}
			var doc entity.Document
			if err := db.First(&doc, "id = ?", docID).Error; err != nil {
				t.Fatalf("load document: %v", err)
			}
			if doc.Progress != 0.4 {
				t.Fatalf("document.progress = %v, want 0.4 from the new run", doc.Progress)
			}
			if handle.acks.Load() != 1 || handle.nacks.Load() != 0 {
				t.Fatalf("old delivery: acks=%d nacks=%d, want 1/0", handle.acks.Load(), handle.nacks.Load())
			}
		})
	}
}

// TestReplacedRunIsNotSettled covers a worker that finds its run replaced before
// the pipeline starts, and one that finds it replaced when the pipeline ends.
func TestReplacedRunIsNotSettled(t *testing.T) {
	db := testutil.SetupTestDB(t)
	defer testutil.ReplaceDBForTest(t, db)()
	_, _, docID, taskID := testutil.SeedTestData(t, db)
	ingestor := newUnitIngestor("test-replaced-run", 1)
	oldRun, err := ingestor.ingestionTaskSvc.GetTask(t.Context(), taskID)
	if err != nil {
		t.Fatalf("load task: %v", err)
	}
	if err := db.Model(&entity.IngestionTask{}).Where("id = ?", taskID).Update("pipeline_log_id", "run-new").Error; err != nil {
		t.Fatalf("start new run: %v", err)
	}

	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if !ingestor.runTask(canceled, oldRun) {
		t.Fatal("runTask = false, want the old delivery settled")
	}
	var doc entity.Document
	if err := db.First(&doc, "id = ?", docID).Error; err != nil {
		t.Fatalf("load document: %v", err)
	}
	if doc.Progress < 0 {
		t.Fatalf("document.progress = %v, want the new run's progress untouched", doc.Progress)
	}

	err = ingestor.settleDocumentResult(t.Context(), oldRun, &taskpkg.TaskContext{}, nil, 1)
	if !errors.Is(err, servicepkg.ErrTaskRunReplaced) {
		t.Fatalf("settleDocumentResult error = %v, want ErrTaskRunReplaced", err)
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

// TestHandleAndExecute_LastDeliveryFailsTask: a RUNNING task whose message will
// not be delivered again must be failed without running it, or another crash
// would leave it RUNNING for good.
func TestHandleAndExecute_LastDeliveryFailsTask(t *testing.T) {
	db := testutil.SetupTestDB(t)
	defer testutil.ReplaceDBForTest(t, db)()
	_, _, docID, taskID := testutil.SeedTestData(t, db)

	ingestor := newUnitIngestor("test-last-delivery", 1)
	ingestor.runDocumentTask = func(context.Context, *entity.IngestionTask) error {
		t.Error("the last delivery must not run the task")
		return nil
	}
	progress := &fakeProgressBeginner{}
	ingestor.progressAttemptStarter = progress
	handle := &fakeTaskHandle{last: true, msg: common.TaskMessage{TaskID: taskID, TaskType: common.TaskTypeIngestionTask}}

	ingestor.handleAndExecute(nil, handle)

	if len(progress.calls) != 1 {
		t.Fatalf("progress attempts opened = %d, want 1 to replace the interrupted one", len(progress.calls))
	}
	task, err := ingestor.ingestionTaskSvc.GetTask(t.Context(), taskID)
	if err != nil {
		t.Fatalf("load task: %v", err)
	}
	if task.Status != common.FAILED {
		t.Fatalf("task status = %s, want FAILED", task.Status)
	}
	var doc entity.Document
	if err := db.First(&doc, "id = ?", docID).Error; err != nil {
		t.Fatalf("load document: %v", err)
	}
	if doc.Progress != -1 {
		t.Fatalf("document.progress = %v, want -1", doc.Progress)
	}
	var run entity.PipelineOperationLog
	if err := db.First(&run, "id = ?", *task.PipelineLogID).Error; err != nil {
		t.Fatalf("load run: %v", err)
	}
	if run.OperationStatus != string(entity.TaskStatusFail) {
		t.Fatalf("run status = %q, want FAIL", run.OperationStatus)
	}
	if handle.acks.Load() != 1 || handle.nacks.Load() != 0 {
		t.Fatalf("acks=%d nacks=%d, want 1/0", handle.acks.Load(), handle.nacks.Load())
	}
	if !ingestor.claimTask(taskID) {
		t.Fatal("claim must be released after failing the task")
	}
}

// TestHandleAndExecute_LastDeliveryKeepsLiveTask: the last delivery can reach a
// task that a worker of this process still runs. That worker settles it.
func TestHandleAndExecute_LastDeliveryKeepsLiveTask(t *testing.T) {
	db := testutil.SetupTestDB(t)
	defer testutil.ReplaceDBForTest(t, db)()
	_, _, _, taskID := testutil.SeedTestData(t, db)

	ingestor := newUnitIngestor("test-last-delivery-live", 1)
	if !ingestor.claimTask(taskID) {
		t.Fatal("first claim should succeed")
	}
	handle := &fakeTaskHandle{last: true, msg: common.TaskMessage{TaskID: taskID, TaskType: common.TaskTypeIngestionTask}}

	ingestor.handleAndExecute(nil, handle)

	task, err := ingestor.ingestionTaskSvc.GetTask(t.Context(), taskID)
	if err != nil {
		t.Fatalf("load task: %v", err)
	}
	if task.Status != common.RUNNING {
		t.Fatalf("task status = %s, want RUNNING", task.Status)
	}
	if handle.inProgress.Load() != 1 || handle.acks.Load() != 0 || handle.nacks.Load() != 0 {
		t.Fatalf("inProgress=%d acks=%d nacks=%d, want 1/0/0", handle.inProgress.Load(), handle.acks.Load(), handle.nacks.Load())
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

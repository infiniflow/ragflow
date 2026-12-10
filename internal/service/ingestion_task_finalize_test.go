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
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
)

// TestFinalizeStoppingTask_TransitionsToStoppedAndResetsProgress covers the
// orphan STOPPING recovery: a STOPPING task must reach STOPPED and the
// document's in-progress numeric state must be reset to -1. The document starts
// at progress=0, which is exactly the state left behind when a cancelled
// worker dies before writing the terminal state.
func TestFinalizeStoppingTask_TransitionsToStoppedAndResetsProgress(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	ctx := t.Context()

	if err := db.Create(&entity.Document{ID: "doc-finalize-1", Progress: 0, ParserConfig: entity.JSONMap{}}).Error; err != nil {
		t.Fatalf("seed document: %v", err)
	}
	insertTestIngestionTaskWithStatus(t, "task-finalize-1", "user-1", "doc-finalize-1", "kb-1", common.STOPPING)

	svc := NewIngestionTaskService()
	if err := svc.FinalizeStoppingTask(ctx, "task-finalize-1"); err != nil {
		t.Fatalf("FinalizeStoppingTask: %v", err)
	}

	task, err := dao.NewIngestionTaskDAO().GetByID(ctx, db, "task-finalize-1")
	if err != nil {
		t.Fatalf("load task: %v", err)
	}
	if task.Status != common.STOPPED {
		t.Fatalf("task status = %s, want STOPPED", task.Status)
	}

	var progress float64
	if err := db.Model(&entity.Document{}).Where("id = ?", "doc-finalize-1").
		Select("progress").Scan(&progress).Error; err != nil {
		t.Fatalf("load document progress: %v", err)
	}
	if progress != -1 {
		t.Fatalf("document.progress = %v, want -1 (terminal reset)", progress)
	}
}

// TestFinalizeStoppingTask_DoesNotTouchRunningTask is adversarial: a RUNNING
// task is not a stop-finalization candidate and must remain RUNNING with its
// document progress untouched.
func TestFinalizeStoppingTask_DoesNotTouchRunningTask(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	ctx := t.Context()

	if err := db.Create(&entity.Document{ID: "doc-finalize-2", Progress: 0, ParserConfig: entity.JSONMap{}}).Error; err != nil {
		t.Fatalf("seed document: %v", err)
	}
	insertTestIngestionTaskWithStatus(t, "task-finalize-2", "user-1", "doc-finalize-2", "kb-1", common.RUNNING)

	svc := NewIngestionTaskService()
	if err := svc.FinalizeStoppingTask(ctx, "task-finalize-2"); err == nil {
		t.Fatal("FinalizeStoppingTask on RUNNING task should return an error, got nil")
	}

	task, err := dao.NewIngestionTaskDAO().GetByID(ctx, db, "task-finalize-2")
	if err != nil {
		t.Fatalf("load task: %v", err)
	}
	if task.Status != common.RUNNING {
		t.Fatalf("task status = %s, want RUNNING unchanged", task.Status)
	}
	var progress float64
	db.Model(&entity.Document{}).Where("id = ?", "doc-finalize-2").Select("progress").Scan(&progress)
	if progress != 0 {
		t.Fatalf("document.progress = %v, want 0 unchanged", progress)
	}
}

// TestFinalizeStoppingTask_TerminalIsIdempotent is adversarial: an already
// terminal task must be a no-op — no status regression and NO document
// progress rewrite (a COMPLETED task's progress must not become -1).
func TestFinalizeStoppingTask_TerminalIsIdempotent(t *testing.T) {
	for _, status := range []string{common.STOPPED, common.COMPLETED, common.FAILED} {
		t.Run(status, func(t *testing.T) {
			db := setupServiceTestDB(t)
			pushServiceDB(t, db)
			ctx := t.Context()
			id := "task-finalize-" + status
			docID := "doc-finalize-" + status

			if err := db.Create(&entity.Document{ID: docID, Progress: 0.5, ParserConfig: entity.JSONMap{}}).Error; err != nil {
				t.Fatalf("seed document: %v", err)
			}
			insertTestIngestionTaskWithStatus(t, id, "user-1", docID, "kb-1", status)

			svc := NewIngestionTaskService()
			if err := svc.FinalizeStoppingTask(ctx, id); err != nil {
				t.Fatalf("FinalizeStoppingTask on %s task should be idempotent, got: %v", status, err)
			}

			task, err := dao.NewIngestionTaskDAO().GetByID(ctx, db, id)
			if err != nil {
				t.Fatalf("load task: %v", err)
			}
			if task.Status != status {
				t.Fatalf("task status = %s, want %s unchanged", task.Status, status)
			}
			var progress float64
			db.Model(&entity.Document{}).Where("id = ?", docID).Select("progress").Scan(&progress)
			// A STOPPED task repairs a leftover in-progress progress; other
			// terminal statuses must keep their progress untouched.
			wantProgress := 0.5
			if status == common.STOPPED {
				wantProgress = -1
			}
			if progress != wantProgress {
				t.Fatalf("document.progress = %v, want %v", progress, wantProgress)
			}
		})
	}
}

// TestFinalizeStoppingTask_MissingTaskReturnsError covers the error path: a
// task id that does not exist must surface an error, not silently succeed.
func TestFinalizeStoppingTask_MissingTaskReturnsError(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)

	svc := NewIngestionTaskService()
	if err := svc.FinalizeStoppingTask(t.Context(), "task-finalize-missing"); err == nil {
		t.Fatal("FinalizeStoppingTask on missing task should return an error")
	}
}

// TestTransitionTaskToRunning_StoppingResetsDocumentProgress covers the MQ
// redelivery path: a redelivered STOPPING task must finalize through the same
// path as startup recovery, including document.progress=-1. Without the
// shared finalize, the task would reach STOPPED while the UI progress bar
// stayed stuck at 0.
func TestTransitionTaskToRunning_StoppingResetsDocumentProgress(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	ctx := t.Context()

	if err := db.Create(&entity.Document{ID: "doc-transition-1", Progress: 0, ParserConfig: entity.JSONMap{}}).Error; err != nil {
		t.Fatalf("seed document: %v", err)
	}
	insertTestIngestionTaskWithStatus(t, "task-transition-1", "user-1", "doc-transition-1", "kb-1", common.STOPPING)

	svc := NewIngestionTaskService()
	task, err := svc.TransitionTaskToRunning(ctx, "task-transition-1")
	if err != nil {
		t.Fatalf("TransitionTaskToRunning: %v", err)
	}
	if task.Status != common.STOPPED {
		t.Fatalf("task status = %s, want STOPPED", task.Status)
	}
	var progress float64
	db.Model(&entity.Document{}).Where("id = ?", "doc-transition-1").Select("progress").Scan(&progress)
	if progress != -1 {
		t.Fatalf("document.progress = %v, want -1 on redelivery finalization", progress)
	}
}

// TestFinalizeStoppingTask_StoppedWithStaleProgressIsRepaired covers a crash
// window: a prior finalize may have transitioned the task to STOPPED but died
// before resetting document.progress, leaving progress stuck at 0. Re-running
// finalize must repair that leftover state, while other terminal statuses
// stay untouched.
func TestFinalizeStoppingTask_StoppedWithStaleProgressIsRepaired(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	ctx := t.Context()

	if err := db.Create(&entity.Document{ID: "doc-finalize-stale", Progress: 0.5, ParserConfig: entity.JSONMap{}}).Error; err != nil {
		t.Fatalf("seed document: %v", err)
	}
	insertTestIngestionTaskWithStatus(t, "task-finalize-stale", "user-1", "doc-finalize-stale", "kb-1", common.STOPPED)

	svc := NewIngestionTaskService()
	if err := svc.FinalizeStoppingTask(ctx, "task-finalize-stale"); err != nil {
		t.Fatalf("FinalizeStoppingTask: %v", err)
	}
	var progress float64
	db.Model(&entity.Document{}).Where("id = ?", "doc-finalize-stale").Select("progress").Scan(&progress)
	if progress != -1 {
		t.Fatalf("document.progress = %v, want -1 (stale progress repair)", progress)
	}
}

func TestFinalizeStoppingTaskPreservesStoppedDuration(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	ctx := t.Context()
	const taskID, docID, duration = "task-stopped", "doc-stopped", 12.0
	startedAt := time.Now().Add(-time.Hour)
	if err := db.Create(&entity.Document{
		ID: docID, Progress: -1, ProcessBeginAt: &startedAt, ProcessDuration: duration,
		ParserConfig: entity.JSONMap{},
	}).Error; err != nil {
		t.Fatalf("seed completed stop: %v", err)
	}
	insertTestIngestionTaskWithStatus(t, taskID, "user-1", docID, "kb-1", common.STOPPED)

	svc := NewIngestionTaskService()
	if err := svc.FinalizeStoppingTask(ctx, taskID); err != nil {
		t.Fatalf("replay stop finalization: %v", err)
	}
	doc, err := dao.NewDocumentDAO().GetByID(ctx, db, docID)
	if err != nil {
		t.Fatalf("load stopped document: %v", err)
	}
	if doc.Progress != -1 || doc.ProcessDuration != duration {
		t.Fatalf("replayed stop left progress %v and duration %v, want -1 and %v", doc.Progress, doc.ProcessDuration, duration)
	}
}

func TestFinalizeStoppingTaskPreservesRetryProgress(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	ctx := t.Context()
	const taskID, docID, kbID, runID = "task-1", "doc-1", "kb-1", "run-1"
	insertTestKB(t, kbID, "tenant-1", 1, 0, 0)
	insertTestDoc(t, docID, kbID, 0, 0)
	insertTestIngestionTaskWithStatus(t, taskID, "user-1", docID, kbID, common.STOPPING)
	runCount := 1
	if err := db.Create(&entity.PipelineOperationLog{
		ID:              runID,
		DocumentID:      docID,
		KbID:            kbID,
		TenantID:        "tenant-1",
		TaskType:        string(entity.PipelineTaskTypeParse),
		OperationStatus: string(entity.TaskStatusRunning),
		RunCount:        &runCount,
	}).Error; err != nil {
		t.Fatalf("seed current run: %v", err)
	}
	if err := dao.NewIngestionTaskDAO().UpdatePipelineLogID(ctx, db, taskID, runID); err != nil {
		t.Fatalf("bind current run: %v", err)
	}

	svc := NewIngestionTaskService()
	svc.SetTaskPublisher(&recordingTaskPublisher{})
	const callback = "test:start_retry_during_stop_finalization"
	var retryRunID string
	// Start the next run as soon as the old run's ledger has closed. The
	// callback runs after the ledger update commits, so the retry can use
	// its normal database transactions on the same SQLite connection.
	if err := db.Callback().Update().After("gorm:commit_or_rollback_transaction").Register(callback, func(tx *gorm.DB) {
		if retryRunID != "" || tx.Error != nil || tx.Statement.Table != "pipeline_operation_log" {
			return
		}
		// Set the guard before invoking code that can also update the ledger.
		retryRunID = runID
		retried, err := svc.CreateAndEnqueue(ctx, &entity.IngestionTask{
			DocumentID: docID, DatasetID: kbID, UserID: "user-1",
		})
		if err != nil {
			t.Fatalf("retry stopped task: %v", err)
		}
		if retried.ID != taskID || retried.PipelineLogID == nil || *retried.PipelineLogID == runID {
			t.Fatalf("retry did not bind a new run to the original task: %+v", retried)
		}
		retryRunID = *retried.PipelineLogID
		running, err := svc.TransitionTaskToRunning(ctx, retried.ID)
		if err != nil {
			t.Fatalf("start retry: %v", err)
		}
		if running.Status != common.RUNNING {
			t.Fatalf("retry status = %q, want RUNNING", running.Status)
		}
		svc.PrepareValidatedRun(ctx, running)
		if err := dao.NewDocumentDAO().UpdateByID(ctx, db, docID, map[string]any{
			"progress": 0.5, "process_duration": 12.0,
		}); err != nil {
			t.Fatalf("report retry progress: %v", err)
		}
	}); err != nil {
		t.Fatalf("register retry callback: %v", err)
	}

	stopped, err := svc.TransitionTaskToRunning(ctx, taskID)
	if err != nil {
		t.Fatalf("finalize old run: %v", err)
	}
	if retryRunID == "" {
		t.Fatal("retry never started during stop finalization")
	}
	if stopped.Status != common.STOPPED || stopped.PipelineLogID == nil || *stopped.PipelineLogID != runID {
		t.Errorf("redelivery returned %+v, want the stopped original run", stopped)
	}
	replacement, err := svc.GetTask(ctx, taskID)
	if err != nil {
		t.Fatalf("load the replacement run: %v", err)
	}
	if replacement.Status != common.RUNNING || replacement.PipelineLogID == nil || *replacement.PipelineLogID != retryRunID {
		t.Errorf("replacement task = %+v, want RUNNING with binding %q", replacement, retryRunID)
	}
	doc, err := dao.NewDocumentDAO().GetByID(ctx, db, docID)
	if err != nil {
		t.Fatalf("load retried document: %v", err)
	}
	if doc.Progress != 0.5 || doc.ProcessDuration != 12 {
		t.Fatalf("retry progress = %v, duration = %v; want 0.5, 12", doc.Progress, doc.ProcessDuration)
	}
}

func TestFinalizeStoppingTaskRollsBackWhenWriteFails(t *testing.T) {
	for _, tc := range []struct {
		name       string
		trigger    string
		redelivery bool
	}{
		{
			name: "document progress",
			trigger: `CREATE TRIGGER reject_stop_write BEFORE UPDATE OF progress ON document
				WHEN NEW.progress = -1 BEGIN SELECT RAISE(ABORT, 'forced stop write failure'); END`,
		},
		{
			name:       "task status on redelivery",
			redelivery: true,
			trigger: `CREATE TRIGGER reject_stop_write BEFORE UPDATE OF status ON ingestion_task
				WHEN NEW.status = 'STOPPED' BEGIN SELECT RAISE(ABORT, 'forced stop write failure'); END`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := setupServiceTestDB(t)
			pushServiceDB(t, db)
			ctx := t.Context()
			const taskID, docID = "task-1", "doc-1"
			const unrelatedTaskID, unrelatedDocID = "task-unrelated", "doc-unrelated"
			const progress, duration = 0.5, 12.0
			startedAt := time.Now().Add(-time.Hour)
			if err := db.Create(&entity.Document{
				ID: docID, Progress: progress, ProcessBeginAt: &startedAt, ProcessDuration: duration,
				ParserConfig: entity.JSONMap{},
			}).Error; err != nil {
				t.Fatalf("seed document: %v", err)
			}
			insertTestIngestionTaskWithStatus(t, taskID, "user-1", docID, "kb-1", common.STOPPING)
			insertTestDoc(t, unrelatedDocID, "kb-1", 0, 0)
			insertTestIngestionTaskWithStatus(t, unrelatedTaskID, "user-1", unrelatedDocID, "kb-1", common.STOPPING)
			if err := db.Exec(tc.trigger).Error; err != nil {
				t.Fatalf("create trigger: %v", err)
			}

			svc := NewIngestionTaskService()
			var err error
			if tc.redelivery {
				_, err = svc.TransitionTaskToRunning(ctx, taskID)
			} else {
				err = svc.FinalizeStoppingTask(ctx, taskID)
			}
			if err == nil || !strings.Contains(err.Error(), "forced stop write failure") {
				t.Errorf("finalization error = %v, want forced stop write failure", err)
			}
			// A failed retry must leave the run eligible for another pass.
			svc.RetryStopFinalizations(ctx)
			task, err := svc.GetTask(ctx, taskID)
			if err != nil {
				t.Fatalf("load task after failed finalization: %v", err)
			}
			doc, err := dao.NewDocumentDAO().GetByID(ctx, db, docID)
			if err != nil {
				t.Fatalf("load document after failed finalization: %v", err)
			}
			if task.Status != common.STOPPING || doc.Progress != progress || doc.ProcessDuration != duration {
				t.Errorf("failed finalization left status %q, progress %v and duration %v, want STOPPING, %v and %v",
					task.Status, doc.Progress, doc.ProcessDuration, progress, duration)
			}

			if err := db.Exec("DROP TRIGGER reject_stop_write").Error; err != nil {
				t.Fatalf("remove trigger: %v", err)
			}
			svc.RetryStopFinalizations(ctx)
			task, err = svc.GetTask(ctx, taskID)
			if err != nil {
				t.Fatalf("load finalized task: %v", err)
			}
			doc, err = dao.NewDocumentDAO().GetByID(ctx, db, docID)
			if err != nil {
				t.Fatalf("load finalized document: %v", err)
			}
			if task.Status != common.STOPPED || doc.Progress != -1 {
				t.Fatalf("retried finalization left status %q and progress %v, want STOPPED and -1", task.Status, doc.Progress)
			}
			unrelatedTask, err := svc.GetTask(ctx, unrelatedTaskID)
			if err != nil {
				t.Fatalf("load unrelated task: %v", err)
			}
			unrelatedDoc, err := dao.NewDocumentDAO().GetByID(ctx, db, unrelatedDocID)
			if err != nil {
				t.Fatalf("load unrelated document: %v", err)
			}
			if unrelatedTask.Status != common.STOPPING || unrelatedDoc.Progress != 0 {
				t.Fatalf("unrelated task has status %q and progress %v, want STOPPING and 0", unrelatedTask.Status, unrelatedDoc.Progress)
			}
		})
	}
}

func TestRetryStopFinalizationsPreservesReplacementRun(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	ctx := t.Context()
	const taskID, docID = "task-1", "doc-1"
	const originalRunID, replacementRunID = "original-run", "replacement-run"
	taskDAO := dao.NewIngestionTaskDAO()
	documentDAO := dao.NewDocumentDAO()
	insertTestDoc(t, docID, "kb-1", 0, 0)
	insertTestIngestionTaskWithStatus(t, taskID, "user-1", docID, "kb-1", common.STOPPING)
	if err := taskDAO.UpdatePipelineLogID(ctx, db, taskID, originalRunID); err != nil {
		t.Fatalf("bind original run: %v", err)
	}
	if err := db.Exec(`CREATE TRIGGER reject_stop_write BEFORE UPDATE OF status ON ingestion_task
		WHEN NEW.status = 'STOPPED' BEGIN SELECT RAISE(ABORT, 'forced stop write failure'); END`).Error; err != nil {
		t.Fatalf("create trigger: %v", err)
	}
	svc := NewIngestionTaskService()
	if err := svc.FinalizeStoppingTask(ctx, taskID); err == nil || !strings.Contains(err.Error(), "forced stop write failure") {
		t.Fatalf("original finalization error = %v, want forced stop write failure", err)
	}
	if err := db.Exec("DROP TRIGGER reject_stop_write").Error; err != nil {
		t.Fatalf("remove trigger: %v", err)
	}

	// Model another ingestor settling the original run and the user stopping
	// a replacement before this service retries the original finalization.
	if err := taskDAO.UpdatePipelineLogID(ctx, db, taskID, replacementRunID); err != nil {
		t.Fatalf("bind replacement run: %v", err)
	}
	const progress, duration = 0.5, 12.0
	if err := documentDAO.UpdateByID(ctx, db, docID, map[string]any{"progress": progress, "process_duration": duration}); err != nil {
		t.Fatalf("seed replacement progress: %v", err)
	}
	svc.RetryStopFinalizations(ctx)
	task, err := svc.GetTask(ctx, taskID)
	if err != nil {
		t.Fatalf("load replacement task: %v", err)
	}
	if task.Status != common.STOPPING || task.PipelineLogID == nil || *task.PipelineLogID != replacementRunID {
		t.Fatalf("replacement task = %+v, want STOPPING with binding %q", task, replacementRunID)
	}
	doc, err := documentDAO.GetByID(ctx, db, docID)
	if err != nil {
		t.Fatalf("load replacement document: %v", err)
	}
	if doc.Progress != progress || doc.ProcessDuration != duration {
		t.Fatalf("replacement progress = %v and duration = %v, want %v and %v", doc.Progress, doc.ProcessDuration, progress, duration)
	}
}

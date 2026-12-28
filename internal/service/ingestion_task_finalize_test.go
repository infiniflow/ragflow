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

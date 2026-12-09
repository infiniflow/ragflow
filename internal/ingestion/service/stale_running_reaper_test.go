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
	"slices"
	"testing"
	"time"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/ingestion/testutil"
)

// TestReapStaleRunningTasks_ReapsCrashedTask covers the core reaper path: a
// RUNNING task whose update_time is older than the stale timeout must be
// transitioned to FAILED.
func TestReapStaleRunningTasks_ReapsCrashedTask(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()

	_, _, docID, taskID := testutil.SeedTestData(t, db,
		testutil.WithTenantID("tenant-1"),
	)
	if err := db.Model(&entity.Document{}).Where("id = ?", docID).
		Update("process_begin_at", time.Now().Add(-2*time.Hour)).Error; err != nil {
		t.Fatalf("set document start time: %v", err)
	}
	// Set the task to RUNNING with an update_time well beyond the stale timeout.
	db.Model(&entity.IngestionTask{}).Where("id = ?", taskID).
		Update("status", common.RUNNING)
	staleTime := time.Now().Add(-2 * time.Hour).UnixMilli()
	db.Model(&entity.IngestionTask{}).Where("id = ?", taskID).
		Update("update_time", staleTime)

	ingestor := newUnitIngestor("test", 1)
	// Use a short timeout so the test doesn't need to wait.
	ingestor.staleTaskTimeout = 1 * time.Minute
	if err := ingestor.reapStaleRunningTasks(t.Context()); err != nil {
		t.Fatalf("reapStaleRunningTasks: %v", err)
	}

	task, err := dao.NewIngestionTaskDAO().GetByID(t.Context(), db, taskID)
	if err != nil {
		t.Fatalf("load task: %v", err)
	}
	if task.Status != common.FAILED {
		t.Fatalf("task status = %s, want FAILED", task.Status)
	}
	doc, err := dao.NewDocumentDAO().GetByID(t.Context(), db, docID)
	if err != nil {
		t.Fatalf("load document: %v", err)
	}
	run, err := dao.NewPipelineOperationLogDAO().GetByID(t.Context(), db, *task.PipelineLogID)
	if err != nil {
		t.Fatalf("load run: %v", err)
	}
	if run.OperationStatus != string(entity.TaskStatusFail) || run.Progress != -1 || run.ProcessDuration <= 0 || run.ProcessDuration != doc.ProcessDuration {
		t.Fatalf("run status = %s, progress = %v, duration = %v; want failure, -1, and document duration %v", run.OperationStatus, run.Progress, run.ProcessDuration, doc.ProcessDuration)
	}
}

func TestReapStaleRunningTasksRollsBackWhenTerminalEventFails(t *testing.T) {
	db := testutil.SetupTestDB(t)
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	defer testutil.ReplaceDBForTest(t, db)()
	_, _, docID, taskID := testutil.SeedTestData(t, db, testutil.WithTenantID("tenant-1"))
	started := time.Now().Add(-2 * time.Hour)
	if err := db.Model(&entity.Document{}).Where("id = ?", docID).Update("process_begin_at", started).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&entity.IngestionTask{}).Where("id = ?", taskID).
		Updates(map[string]any{"status": common.RUNNING, "update_time": started.UnixMilli()}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`CREATE TRIGGER reject_terminal_event BEFORE INSERT ON ingestion_task_log
		BEGIN SELECT RAISE(ABORT, 'reject terminal event'); END`).Error; err != nil {
		t.Fatal(err)
	}

	ingestor := newUnitIngestor("test", 1)
	ingestor.staleTaskTimeout = time.Minute
	if err := ingestor.reapStaleRunningTasks(t.Context()); err == nil {
		t.Fatal("first sweep succeeded despite the terminal event insert failing")
	}
	taskDAO := dao.NewIngestionTaskDAO()
	running, err := taskDAO.GetByID(t.Context(), db, taskID)
	if err != nil {
		t.Fatal(err)
	}
	if running.Status != common.RUNNING || running.PipelineLogID == nil {
		t.Fatalf("task after failed settlement = %+v", running)
	}
	runDAO := dao.NewPipelineOperationLogDAO()
	run, err := runDAO.GetByID(t.Context(), db, *running.PipelineLogID)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(dao.OpenPipelineOperationStatuses(), run.OperationStatus) || run.ProcessDuration != 0 {
		t.Fatalf("run after failed settlement = %s, duration %v", run.OperationStatus, run.ProcessDuration)
	}
	doc, err := dao.NewDocumentDAO().GetByID(t.Context(), db, docID)
	if err != nil {
		t.Fatal(err)
	}
	if doc.Progress == -1 || doc.ProcessDuration != 0 {
		t.Fatalf("document after failed settlement: progress %v, duration %v", doc.Progress, doc.ProcessDuration)
	}
	if err := db.Exec("DROP TRIGGER reject_terminal_event").Error; err != nil {
		t.Fatal(err)
	}
	if err := ingestor.reapStaleRunningTasks(t.Context()); err != nil {
		t.Fatalf("retry settlement: %v", err)
	}
	settled, err := taskDAO.GetByID(t.Context(), db, taskID)
	if err != nil {
		t.Fatal(err)
	}
	if settled.Status != common.FAILED {
		t.Fatalf("task status after retry = %s, want FAILED", settled.Status)
	}
	doc, err = dao.NewDocumentDAO().GetByID(t.Context(), db, docID)
	if err != nil {
		t.Fatal(err)
	}
	run, err = runDAO.GetByID(t.Context(), db, *running.PipelineLogID)
	if err != nil {
		t.Fatal(err)
	}
	if run.OperationStatus != string(entity.TaskStatusFail) || doc.Progress != -1 || run.ProcessDuration <= 0 || doc.ProcessDuration != run.ProcessDuration {
		t.Fatalf("retry settlement: run %s, document progress %v, document duration %v, run duration %v", run.OperationStatus, doc.Progress, doc.ProcessDuration, run.ProcessDuration)
	}
}

// TestReapStaleRunningTasks_SkipsFreshTask ensures that a RUNNING task with a
// recent update_time is not reaped.
func TestReapStaleRunningTasks_SkipsFreshTask(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()

	_, _, _, taskID := testutil.SeedTestData(t, db,
		testutil.WithTenantID("tenant-1"),
	)
	db.Model(&entity.IngestionTask{}).Where("id = ?", taskID).
		Update("status", common.RUNNING)
	// Fresh update_time (just now).
	db.Model(&entity.IngestionTask{}).Where("id = ?", taskID).
		Update("update_time", time.Now().UnixMilli())

	ingestor := newUnitIngestor("test", 1)
	ingestor.staleTaskTimeout = 1 * time.Hour
	if err := ingestor.reapStaleRunningTasks(t.Context()); err != nil {
		t.Fatalf("reapStaleRunningTasks: %v", err)
	}

	task, err := dao.NewIngestionTaskDAO().GetByID(t.Context(), db, taskID)
	if err != nil {
		t.Fatalf("load task: %v", err)
	}
	if task.Status != common.RUNNING {
		t.Fatalf("task status = %s, want RUNNING (should not be reaped)", task.Status)
	}
}

// TestReapStaleRunningTasks_SkipsActiveTask ensures that a task currently
// claimed by this ingestor is not reaped even if its update_time is stale.
func TestReapStaleRunningTasks_SkipsActiveTask(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()

	_, _, _, taskID := testutil.SeedTestData(t, db,
		testutil.WithTenantID("tenant-1"),
	)
	db.Model(&entity.IngestionTask{}).Where("id = ?", taskID).
		Update("status", common.RUNNING)
	staleTime := time.Now().Add(-2 * time.Hour).UnixMilli()
	db.Model(&entity.IngestionTask{}).Where("id = ?", taskID).
		Update("update_time", staleTime)

	ingestor := newUnitIngestor("test", 1)
	ingestor.staleTaskTimeout = 1 * time.Minute
	// Claim the task so the reaper skips it.
	ingestor.claimTask(taskID)
	defer ingestor.releaseTask(taskID)

	if err := ingestor.reapStaleRunningTasks(t.Context()); err != nil {
		t.Fatalf("reapStaleRunningTasks: %v", err)
	}

	task, err := dao.NewIngestionTaskDAO().GetByID(t.Context(), db, taskID)
	if err != nil {
		t.Fatalf("load task: %v", err)
	}
	if task.Status != common.RUNNING {
		t.Fatalf("task status = %s, want RUNNING (active task should be skipped)", task.Status)
	}
}

// TestReapStaleRunningTasks_NoStaleTasksIsNoOp covers the empty-input edge.
func TestReapStaleRunningTasks_NoStaleTasksIsNoOp(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()

	ingestor := newUnitIngestor("test", 1)
	ingestor.staleTaskTimeout = 1 * time.Hour
	if err := ingestor.reapStaleRunningTasks(t.Context()); err != nil {
		t.Fatalf("reapStaleRunningTasks with no stale tasks: %v", err)
	}
}

// TestReapStaleRunningTasks_NilUpdateTreatedAsStale ensures that a RUNNING
// task with a nil update_time (e.g. crash before the first BeforeUpdate) is
// caught by the reaper.
func TestReapStaleRunningTasks_NilUpdateTreatedAsStale(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()

	_, _, _, taskID := testutil.SeedTestData(t, db,
		testutil.WithTenantID("tenant-1"),
	)
	db.Model(&entity.IngestionTask{}).Where("id = ?", taskID).
		Update("status", common.RUNNING)
	// Set update_time to NULL to simulate a crash before any update.
	db.Model(&entity.IngestionTask{}).Where("id = ?", taskID).
		Update("update_time", nil)

	ingestor := newUnitIngestor("test", 1)
	ingestor.staleTaskTimeout = 1 * time.Hour
	if err := ingestor.reapStaleRunningTasks(t.Context()); err != nil {
		t.Fatalf("reapStaleRunningTasks: %v", err)
	}

	task, err := dao.NewIngestionTaskDAO().GetByID(t.Context(), db, taskID)
	if err != nil {
		t.Fatalf("load task: %v", err)
	}
	if task.Status != common.FAILED {
		t.Fatalf("task status = %s, want FAILED (nil update_time should be treated as stale)", task.Status)
	}
}

// TestListStaleByStatus_Query verifies the DAO method returns only stale tasks.
func TestListStaleByStatus_Query(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()

	_, _, _, staleID := testutil.SeedTestData(t, db,
		testutil.WithTenantID("tenant-1"),
	)
	_, _, _, freshID := testutil.SeedTestData(t, db,
		testutil.WithTenantID("tenant-2"), testutil.WithKBID("kb-2"), testutil.WithDocID("doc-2"), testutil.WithTaskID("task-2"),
	)

	db.Model(&entity.IngestionTask{}).Where("id = ?", staleID).
		Update("status", common.RUNNING)
	db.Model(&entity.IngestionTask{}).Where("id = ?", staleID).
		Update("update_time", time.Now().Add(-2*time.Hour).UnixMilli())

	db.Model(&entity.IngestionTask{}).Where("id = ?", freshID).
		Update("status", common.RUNNING)
	db.Model(&entity.IngestionTask{}).Where("id = ?", freshID).
		Update("update_time", time.Now().UnixMilli())

	cutoff := time.Now().Add(-1 * time.Hour).UnixMilli()
	tasks, err := dao.NewIngestionTaskDAO().ListStaleByStatus(t.Context(), db, common.RUNNING, cutoff)
	if err != nil {
		t.Fatalf("ListStaleByStatus: %v", err)
	}
	if len(tasks) != 1 {
		t.Fatalf("expected 1 stale task, got %d", len(tasks))
	}
	if tasks[0].ID != staleID {
		t.Fatalf("expected stale task %s, got %s", staleID, tasks[0].ID)
	}
}

func TestReapStaleRunningTasksWithoutMatchingRun(t *testing.T) {
	t.Run("no binding", func(t *testing.T) { testReapStaleTaskWithoutMatchingRun(t, nil) })
	t.Run("missing run", func(t *testing.T) { testReapStaleTaskWithoutMatchingRun(t, "missing-run") })
}

func testReapStaleTaskWithoutMatchingRun(t *testing.T, runID any) {
	t.Helper()
	db := testutil.SetupTestDB(t)
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()

	_, _, _, taskID := testutil.SeedTestData(t, db,
		testutil.WithTenantID("tenant-1"),
	)
	if err := db.Model(&entity.IngestionTask{}).Where("id = ?", taskID).
		Updates(map[string]any{
			"pipeline_log_id": runID,
			"update_time":     time.Now().Add(-2 * time.Hour).UnixMilli(),
		}).Error; err != nil {
		t.Fatalf("set stale task binding: %v", err)
	}

	ingestor := newUnitIngestor("test", 1)
	ingestor.staleTaskTimeout = 1 * time.Minute
	if err := ingestor.reapStaleRunningTasks(t.Context()); err != nil {
		t.Fatalf("reapStaleRunningTasks: %v", err)
	}

	task, err := dao.NewIngestionTaskDAO().GetByID(t.Context(), db, taskID)
	if err != nil {
		t.Fatalf("load task: %v", err)
	}
	if task.Status != common.FAILED {
		t.Fatalf("task status = %s, want FAILED despite the missing run", task.Status)
	}
}

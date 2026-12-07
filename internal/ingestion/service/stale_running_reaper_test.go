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

	_, _, _, taskID := testutil.SeedTestData(t, db,
		testutil.WithTenantID("tenant-1"),
	)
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

// TestReapStaleRunningTasks_NilPipelineLogIDStillReaped ensures that a stale
// RUNNING task with a nil PipelineLogID (e.g. created before the column was
// added) is still transitioned to FAILED instead of being skipped indefinitely.
func TestReapStaleRunningTasks_NilPipelineLogIDStillReaped(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()

	_, _, _, taskID := testutil.SeedTestData(t, db,
		testutil.WithTenantID("tenant-1"),
	)
	db.Model(&entity.IngestionTask{}).Where("id = ?", taskID).
		Update("status", common.RUNNING)
	staleTime := time.Now().Add(-2 * time.Hour).UnixMilli()
	// Clear the pipeline_log_id and set the stale timestamp in one update.
	// Using a single Updates map avoids BaseModel.BeforeUpdate overwriting
	// update_time with the current time when pipeline_log_id is cleared.
	db.Model(&entity.IngestionTask{}).Where("id = ?", taskID).
		Updates(map[string]interface{}{
			"pipeline_log_id": nil,
			"update_time":     staleTime,
		})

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
		t.Fatalf("task status = %s, want FAILED (nil PipelineLogID should not block reaping)", task.Status)
	}
}


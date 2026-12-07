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

package dao

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"ragflow/internal/common"
	"ragflow/internal/entity"
)

// setupSyncTaskTestDB initializes an in-memory SQLite database for SyncTask DAO tests.
func setupSyncTaskTestDB(t *testing.T) *gorm.DB {
	t.Helper()

	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.NewReplacer("/", "_", " ", "_").Replace(t.Name()))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		TranslateError: true,
	})
	if err != nil {
		t.Fatalf("failed to open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("failed to get sql DB: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)

	if err := db.AutoMigrate(&entity.SyncLogs{}); err != nil {
		t.Fatalf("failed to migrate SyncLogs: %v", err)
	}
	return db
}

func TestListDatasetSyncTasksKeepsRunningAndLatestPerConnector(t *testing.T) {
	db := setupSyncTaskTestDB(t)
	if err := db.AutoMigrate(&entity.Connector2Kb{}); err != nil {
		t.Fatalf("migrate connector links: %v", err)
	}
	links := []entity.Connector2Kb{
		{ID: "link-a", ConnectorID: "connector-a", KbID: "dataset-1"},
		{ID: "link-a-duplicate", ConnectorID: "connector-a", KbID: "dataset-1"},
		{ID: "link-b", ConnectorID: "connector-b", KbID: "dataset-1"},
		{ID: "link-other", ConnectorID: "connector-unlinked", KbID: "dataset-2"},
	}
	if err := db.Create(&links).Error; err != nil {
		t.Fatalf("create connector links: %v", err)
	}
	task := func(id, connectorID, status string, updateTime int64) entity.SyncLogs {
		return entity.SyncLogs{
			ID: id, ConnectorID: connectorID, KbID: "dataset-1", TaskType: TaskTypeSync, Status: status,
			BaseModel: entity.BaseModel{UpdateTime: &updateTime},
		}
	}
	tasks := []entity.SyncLogs{
		task("a-done-old", "connector-a", SyncStatusDone, 100),
		task("a-running", "connector-a", SyncStatusRunning, 200),
		task("a-done-new", "connector-a", SyncStatusDone, 300),
		task("b-running", "connector-b", SyncStatusRunning, 250),
		task("unlinked", "connector-unlinked", SyncStatusRunning, 400),
	}
	if err := db.Create(&tasks).Error; err != nil {
		t.Fatalf("create sync tasks: %v", err)
	}

	got, err := NewSyncTaskDAO(db).ListDatasetSyncTasks(context.Background(), "dataset-1")
	if err != nil {
		t.Fatalf("list dataset sync tasks: %v", err)
	}
	wantIDs := []string{"a-done-new", "b-running", "a-running"}
	if len(got) != len(wantIDs) {
		t.Fatalf("task count = %d, want %d: %+v", len(got), len(wantIDs), got)
	}
	for i, wantID := range wantIDs {
		if got[i].ID != wantID {
			t.Fatalf("task %d = %q, want %q", i, got[i].ID, wantID)
		}
	}
}

func insertRunningSyncTask(t *testing.T, db *gorm.DB, taskID string, errorCount, retryCount int64, errorClass string) {
	t.Helper()
	if err := db.Create(&entity.SyncLogs{
		ID:          taskID,
		ConnectorID: "conn-1",
		KbID:        "kb-1",
		TaskType:    TaskTypeSync,
		Status:      SyncStatusRunning,
		ErrorCount:  errorCount,
		RetryCount:  retryCount,
		ErrorClass:  errorClass,
	}).Error; err != nil {
		t.Fatalf("insert task: %v", err)
	}
}

func TestFailTaskDoesNotRewriteSettledTask(t *testing.T) {
	tests := []struct {
		name   string
		status string
	}{
		{name: "done", status: SyncStatusDone},
		{name: "fail", status: SyncStatusFail},
		{name: "cancel", status: SyncStatusCancel},
		{name: "schedule", status: SyncStatusSchedule},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := setupSyncTaskTestDB(t)
			if err := db.AutoMigrate(&entity.Connector{}); err != nil {
				t.Fatalf("migrate connector: %v", err)
			}
			if err := db.Create(&entity.Connector{
				ID: "conn-1", TenantID: "tenant-1", Name: "conn-1", Source: "s3", InputType: "poll",
				Config: entity.ConnectorConfig{}, Status: SyncStatusRunning,
			}).Error; err != nil {
				t.Fatalf("insert connector: %v", err)
			}
			if err := db.Create(&entity.SyncLogs{
				ID: "task-1", ConnectorID: "conn-1", KbID: "kb-1", TaskType: TaskTypeSync,
				Status: tt.status, ErrorCount: 2, ErrorMsg: "original failure",
			}).Error; err != nil {
				t.Fatalf("insert task: %v", err)
			}

			if err := NewSyncTaskDAO(db).FailTask(t.Context(), "task-1", "", "late failure", 99); err != nil {
				t.Fatalf("FailTask: %v", err)
			}

			var task entity.SyncLogs
			if err := db.First(&task, "id = ?", "task-1").Error; err != nil {
				t.Fatalf("load task: %v", err)
			}
			if task.Status != tt.status {
				t.Fatalf("status = %s, want %s (settled tasks are absorbing)", task.Status, tt.status)
			}
			if task.ErrorCount != 2 || task.ErrorMsg != "original failure" {
				t.Fatalf("error fields = (%d, %q), want (2, %q)", task.ErrorCount, task.ErrorMsg, "original failure")
			}

			var connector entity.Connector
			if err := db.First(&connector, "id = ?", "conn-1").Error; err != nil {
				t.Fatalf("load connector: %v", err)
			}
			if connector.Status != SyncStatusRunning {
				t.Fatalf("connector status = %s, want %s", connector.Status, SyncStatusRunning)
			}
		})
	}
}

func TestFailTaskSettlesConnectorByPendingWork(t *testing.T) {
	tests := []struct {
		name            string
		siblingStatuses []string
		wantConnector   string
	}{
		{name: "no pending work", wantConnector: SyncStatusFail},
		{name: "scheduled sibling", siblingStatuses: []string{SyncStatusSchedule}, wantConnector: SyncStatusSchedule},
		{name: "running sibling", siblingStatuses: []string{SyncStatusRunning}, wantConnector: SyncStatusRunning},
		{name: "scheduled and running siblings", siblingStatuses: []string{SyncStatusSchedule, SyncStatusRunning}, wantConnector: SyncStatusRunning},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := setupSyncTaskTestDB(t)
			if err := db.AutoMigrate(&entity.Connector{}); err != nil {
				t.Fatalf("migrate connector: %v", err)
			}
			if err := db.Create(&entity.Connector{
				ID: "conn-1", TenantID: "tenant-1", Name: "conn-1", Source: "s3", InputType: "poll",
				Config: entity.ConnectorConfig{}, Status: SyncStatusRunning,
			}).Error; err != nil {
				t.Fatalf("insert connector: %v", err)
			}
			if err := db.Create(&entity.SyncLogs{
				ID: "task-1", ConnectorID: "conn-1", KbID: "kb-1", TaskType: TaskTypeSync, Status: SyncStatusRunning,
			}).Error; err != nil {
				t.Fatalf("insert task: %v", err)
			}
			for i, status := range tt.siblingStatuses {
				if err := db.Create(&entity.SyncLogs{
					ID: fmt.Sprintf("sibling-%d", i), ConnectorID: "conn-1", KbID: fmt.Sprintf("kb-%d", i+2),
					TaskType: TaskTypeSync, Status: status,
				}).Error; err != nil {
					t.Fatalf("insert sibling task: %v", err)
				}
			}

			if err := NewSyncTaskDAO(db).FailTask(t.Context(), "task-1", "", "boom", 1); err != nil {
				t.Fatalf("FailTask: %v", err)
			}

			var task entity.SyncLogs
			if err := db.First(&task, "id = ?", "task-1").Error; err != nil {
				t.Fatalf("load task: %v", err)
			}
			if task.Status != SyncStatusFail {
				t.Fatalf("status = %s, want %s", task.Status, SyncStatusFail)
			}
			var connector entity.Connector
			if err := db.First(&connector, "id = ?", "conn-1").Error; err != nil {
				t.Fatalf("load connector: %v", err)
			}
			if connector.Status != tt.wantConnector {
				t.Fatalf("connector status = %s, want %s", connector.Status, tt.wantConnector)
			}
		})
	}
}

func TestRescheduleClaimedPreservesNewerClaim(t *testing.T) {
	db := setupSyncTaskTestDB(t)
	if err := db.AutoMigrate(&entity.Connector{}); err != nil {
		t.Fatalf("migrate connector: %v", err)
	}
	dao := NewSyncTaskDAO(db)
	staleStartedAt := time.Now().Truncate(time.Millisecond)
	currentStartedAt := staleStartedAt.Add(time.Second)
	if err := db.Create(&entity.SyncLogs{
		ID:          "task-1",
		ConnectorID: "conn-1",
		KbID:        "kb-1",
		TaskType:    TaskTypeSync,
		Status:      SyncStatusRunning,
		TimeStarted: &currentStartedAt,
	}).Error; err != nil {
		t.Fatalf("insert task: %v", err)
	}

	restored, err := dao.RescheduleClaimed(t.Context(), "task-1", &staleStartedAt)
	if err != nil {
		t.Fatalf("reschedule stale claim: %v", err)
	}
	if restored {
		t.Fatal("stale claim restored a newer claim")
	}

	var task entity.SyncLogs
	if err = db.First(&task, "id = ?", "task-1").Error; err != nil {
		t.Fatalf("load task: %v", err)
	}
	if task.Status != SyncStatusRunning {
		t.Fatalf("status = %s, want running", task.Status)
	}

	restored, err = dao.RescheduleClaimed(t.Context(), "task-1", &currentStartedAt)
	if err != nil {
		t.Fatalf("reschedule current claim: %v", err)
	}
	if !restored {
		t.Fatal("current claim was not restored")
	}
}

// TestHandleTransientFailureUsesClassScopedRetryBudget verifies the retry
// comparison uses a counter scoped to the current error class: failures under
// one class must not consume another class's budget, and ErrorCount keeps the
// total failure count for diagnostics.
func TestHandleTransientFailureUsesClassScopedRetryBudget(t *testing.T) {
	db := setupSyncTaskTestDB(t)
	dao := NewSyncTaskDAO(db)
	ctx := context.Background()

	// The task already exhausted the non-transient budget (3 failures), then
	// hits a transient error whose budget (4) must start fresh.
	insertRunningSyncTask(t, db, "task-1", 3, 3, "non_transient")
	attempts, failed, err := dao.HandleTransientFailure(ctx, "task-1", "", "boom", "transient", 4)
	if err != nil {
		t.Fatalf("HandleTransientFailure: %v", err)
	}
	if failed {
		t.Fatalf("failed = true, want false (transient budget must reset)")
	}
	if attempts != 1 {
		t.Fatalf("attempts = %d, want 1", attempts)
	}
	var task entity.SyncLogs
	if err := db.First(&task, "id = ?", "task-1").Error; err != nil {
		t.Fatalf("load task: %v", err)
	}
	if task.Status != SyncStatusSchedule {
		t.Fatalf("status = %s, want schedule", task.Status)
	}
	if task.ErrorCount != 4 {
		t.Fatalf("error_count = %d, want 4 (diagnostics total)", task.ErrorCount)
	}
	if task.RetryCount != 1 {
		t.Fatalf("retry_count = %d, want 1", task.RetryCount)
	}
	if task.ErrorClass != "transient" {
		t.Fatalf("error_class = %q, want transient", task.ErrorClass)
	}

	// Same class keeps accumulating and fails once the class budget is spent.
	for i := 2; i <= 4; i++ {
		// The worker re-claims the scheduled task before the next attempt.
		if err := db.Model(&entity.SyncLogs{}).Where("id = ?", "task-1").Update("status", SyncStatusRunning).Error; err != nil {
			t.Fatalf("mark running: %v", err)
		}
		attempts, failed, err = dao.HandleTransientFailure(ctx, "task-1", "", "timeout", "transient", 4)
		if err != nil {
			t.Fatalf("HandleTransientFailure: %v", err)
		}
		if attempts != int64(i) {
			t.Fatalf("attempts = %d, want %d", attempts, i)
		}
		if i < 4 && failed {
			t.Fatalf("failed = true on attempt %d, want false", i)
		}
	}
	if !failed {
		t.Fatalf("failed = false, want true after 4 transient attempts")
	}
	if err := db.First(&task, "id = ?", "task-1").Error; err != nil {
		t.Fatalf("load task: %v", err)
	}
	if task.Status != SyncStatusFail {
		t.Fatalf("status = %s, want fail", task.Status)
	}
	if task.ErrorCount != 7 {
		t.Fatalf("error_count = %d, want 7 (total across classes)", task.ErrorCount)
	}
	if task.RetryCount != 4 {
		t.Fatalf("retry_count = %d, want 4", task.RetryCount)
	}
}

// TestGetTaskContextKeepsCredentialsEncrypted verifies that loading a task
// never needs the connector key, so claiming and failing a task still work
// after the key is lost.
func TestGetTaskContextKeepsCredentialsEncrypted(t *testing.T) {
	t.Setenv(common.EnvRAGFlowConnectorKey, "")
	db := setupConnectorCredentialsTestDB(t)
	if err := db.AutoMigrate(&entity.Connector2Kb{}, &entity.Knowledgebase{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	insertRawConnector(t, db, "conn-1", `{"credentials":"enc:v1:abc","sync_deleted_files":true}`)
	insertRunningSyncTask(t, db, "task-1", 0, 0, "")
	if err := db.Create(&entity.Connector2Kb{ID: "link-1", ConnectorID: "conn-1", KbID: "kb-1", AutoParse: "1"}).Error; err != nil {
		t.Fatalf("create link: %v", err)
	}
	if err := db.Create(&entity.Knowledgebase{ID: "kb-1", TenantID: "tenant-1", Name: "kb", EmbdID: "embd", Permission: "me", CreatedBy: "user-1", ParserID: "naive", ParserConfig: entity.JSONMap{}}).Error; err != nil {
		t.Fatalf("create knowledgebase: %v", err)
	}

	taskContext, err := NewSyncTaskDAO(db).GetTaskContext(context.Background(), "task-1")
	if err != nil {
		t.Fatalf("GetTaskContext: %v", err)
	}
	if taskContext.Connector.Config["credentials"] != "enc:v1:abc" || taskContext.Connector.Config["sync_deleted_files"] != true {
		t.Fatalf("connector config = %#v, want the stored value", taskContext.Connector.Config)
	}
}

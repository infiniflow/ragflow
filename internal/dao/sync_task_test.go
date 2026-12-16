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

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"ragflow/internal/common"
	"ragflow/internal/entity"
	"ragflow/internal/testutil"
)

// setupSyncTaskTestDB initializes an in-memory SQLite database for SyncTask DAO tests.
func setupSyncTaskTestDB(t *testing.T) *gorm.DB {
	t.Helper()

	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.NewReplacer("/", "_", " ", "_").Replace(t.Name()))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger:         testutil.NewDBLogger(),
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
	// The DSN is shared by name, so the pool must close before a repeated run
	// (-count=2) reopens it; otherwise the first run's schema and rows leak in.
	t.Cleanup(func() {
		if err := sqlDB.Close(); err != nil {
			t.Errorf("close sql DB: %v", err)
		}
	})

	if err := db.AutoMigrate(&entity.SyncLogs{}, &entity.Connector{}, &entity.User{}, &entity.Knowledgebase{}); err != nil {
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
		ClaimToken:  "claim-1",
	}).Error; err != nil {
		t.Fatalf("insert task: %v", err)
	}
}

func TestRescheduleClaimedPreservesNewerClaim(t *testing.T) {
	db := setupSyncTaskTestDB(t)
	if err := db.AutoMigrate(&entity.Connector{}); err != nil {
		t.Fatalf("migrate connector: %v", err)
	}
	dao := NewSyncTaskDAO(db)
	if err := db.Create(&entity.SyncLogs{
		ID:          "task-1",
		ConnectorID: "conn-1",
		KbID:        "kb-1",
		TaskType:    TaskTypeSync,
		Status:      SyncStatusRunning,
		ClaimToken:  "current-token",
	}).Error; err != nil {
		t.Fatalf("insert task: %v", err)
	}

	restored, err := dao.RescheduleClaimed(t.Context(), "task-1", "stale-token")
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

	restored, err = dao.RescheduleClaimed(t.Context(), "task-1", "current-token")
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
	attempts, failed, err := dao.HandleTransientFailure(ctx, "task-1", "", "claim-1", "boom", "transient", 4)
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
		if err := db.Model(&entity.SyncLogs{}).Where("id = ?", "task-1").Updates(map[string]any{
			"status":      SyncStatusRunning,
			"claim_token": "claim-1",
		}).Error; err != nil {
			t.Fatalf("mark running: %v", err)
		}
		attempts, failed, err = dao.HandleTransientFailure(ctx, "task-1", "", "claim-1", "timeout", "transient", 4)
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

// MarkConnectorRunning must not reopen the scheduler discovery gate on a
// connector the user disabled; disable latches CANCEL until an explicit enable.
func TestMarkConnectorRunningSkipsDisabledConnector(t *testing.T) {
	db := setupSyncTaskTestDB(t)
	if err := db.AutoMigrate(&entity.Connector{}, &entity.SyncLogs{}); err != nil {
		t.Fatalf("migrate connector: %v", err)
	}
	for _, tc := range []struct {
		name string
		from string
		want string
	}{
		{"disabled", SyncStatusCancel, SyncStatusCancel},
		{"enabled", SyncStatusSchedule, SyncStatusRunning},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id := "conn-" + tc.name
			taskID := "task-" + tc.name
			if err := db.Create(&entity.Connector{ID: id, TenantID: "tenant-1", Name: id, Source: "s3", Config: entity.ConnectorConfig{}, Status: tc.from}).Error; err != nil {
				t.Fatalf("seed connector: %v", err)
			}
			if err := db.Create(&entity.SyncLogs{ID: taskID, ConnectorID: id, KbID: "kb-1", TaskType: TaskTypeSync, Status: SyncStatusRunning, ClaimToken: "tok"}).Error; err != nil {
				t.Fatalf("seed task: %v", err)
			}
			if err := NewSyncTaskDAO(db).MarkConnectorRunning(context.Background(), id, taskID, "tok"); err != nil {
				t.Fatalf("MarkConnectorRunning: %v", err)
			}
			var connector entity.Connector
			if err := db.First(&connector, "id = ?", id).Error; err != nil {
				t.Fatalf("load connector: %v", err)
			}
			if connector.Status != tc.want {
				t.Fatalf("connector status = %s, want %s", connector.Status, tc.want)
			}
		})
	}
}

// A task restored to SCHEDULE is only discoverable when the connector is not
// left FAIL; the reschedule mirror must repair the connector instead of
// requiring it to still be RUNNING.
func TestRescheduleClaimedRepairsConnectorMirror(t *testing.T) {
	for _, tc := range []struct {
		name string
		from string
		want string
	}{
		{"failed connector", SyncStatusFail, SyncStatusSchedule},
		{"done connector", SyncStatusDone, SyncStatusSchedule},
		{"disabled connector", SyncStatusCancel, SyncStatusCancel},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := setupSyncTaskTestDB(t)
			if err := db.AutoMigrate(&entity.Connector{}); err != nil {
				t.Fatalf("migrate connector: %v", err)
			}
			if err := db.Create(&entity.Connector{ID: "conn-1", TenantID: "tenant-1", Name: "connector", Source: "s3", Config: entity.ConnectorConfig{}, Status: tc.from}).Error; err != nil {
				t.Fatalf("seed connector: %v", err)
			}
			if err := db.Create(&entity.SyncLogs{ID: "task-1", ConnectorID: "conn-1", KbID: "kb-1", TaskType: TaskTypeSync, Status: SyncStatusRunning, ClaimToken: "claim-1"}).Error; err != nil {
				t.Fatalf("seed task: %v", err)
			}
			restored, err := NewSyncTaskDAO(db).RescheduleClaimed(t.Context(), "task-1", "claim-1")
			if err != nil {
				t.Fatalf("RescheduleClaimed: %v", err)
			}
			if !restored {
				t.Fatal("running task was not restored")
			}
			var connector entity.Connector
			if err := db.First(&connector, "id = ?", "conn-1").Error; err != nil {
				t.Fatalf("load connector: %v", err)
			}
			if connector.Status != tc.want {
				t.Fatalf("connector status = %s, want %s", connector.Status, tc.want)
			}
		})
	}
}

// Startup recovery reschedules RUNNING rows; the connector mirror must follow
// unless the connector is disabled, so the restored rows are discoverable.
func TestRecoverRunningRollbackReturnsZero(t *testing.T) {
	db := setupSyncTaskTestDB(t)
	if err := db.AutoMigrate(&entity.Connector{}); err != nil {
		t.Fatalf("migrate connector: %v", err)
	}
	if err := db.Exec("CREATE TRIGGER fail_connector_update BEFORE UPDATE ON connector BEGIN SELECT RAISE(ABORT, 'connector update blocked'); END").Error; err != nil {
		t.Fatalf("create trigger: %v", err)
	}
	if err := db.Create(&entity.Connector{ID: "conn-1", TenantID: "tenant-1", Name: "conn-1", Source: "s3", Config: entity.ConnectorConfig{}, Status: SyncStatusRunning}).Error; err != nil {
		t.Fatalf("seed connector: %v", err)
	}
	if err := db.Create(&entity.SyncLogs{ID: "task-1", ConnectorID: "conn-1", KbID: "kb-1", TaskType: TaskTypeSync, Status: SyncStatusRunning}).Error; err != nil {
		t.Fatalf("seed task: %v", err)
	}

	recovered, err := NewSyncTaskDAO(db).RecoverRunning(t.Context())
	if err == nil {
		t.Fatal("RecoverRunning succeeded despite connector update trigger")
	}
	if recovered != 0 {
		t.Fatalf("recovered = %d, want 0 after rollback", recovered)
	}
	var task entity.SyncLogs
	if err := db.First(&task, "id = ?", "task-1").Error; err != nil {
		t.Fatalf("load task: %v", err)
	}
	if task.Status != SyncStatusRunning {
		t.Fatalf("task status = %s, want running after rollback", task.Status)
	}
}

func TestRecoverRunningRepairsConnectorMirror(t *testing.T) {
	db := setupSyncTaskTestDB(t)
	if err := db.AutoMigrate(&entity.Connector{}); err != nil {
		t.Fatalf("migrate connector: %v", err)
	}
	for _, c := range []struct{ id, status string }{
		{"conn-fail", SyncStatusFail},
		{"conn-cancel", SyncStatusCancel},
	} {
		if err := db.Create(&entity.Connector{ID: c.id, TenantID: "tenant-1", Name: c.id, Source: "s3", Config: entity.ConnectorConfig{}, Status: c.status}).Error; err != nil {
			t.Fatalf("seed connector %s: %v", c.id, err)
		}
		if err := db.Create(&entity.SyncLogs{ID: "task-" + c.id, ConnectorID: c.id, KbID: "kb-1", TaskType: TaskTypeSync, Status: SyncStatusRunning}).Error; err != nil {
			t.Fatalf("seed task %s: %v", c.id, err)
		}
	}
	if _, err := NewSyncTaskDAO(db).RecoverRunning(t.Context()); err != nil {
		t.Fatalf("RecoverRunning: %v", err)
	}
	for id, want := range map[string]string{"conn-fail": SyncStatusSchedule, "conn-cancel": SyncStatusCancel} {
		var connector entity.Connector
		if err := db.First(&connector, "id = ?", id).Error; err != nil {
			t.Fatalf("load connector %s: %v", id, err)
		}
		if connector.Status != want {
			t.Fatalf("connector %s status = %s, want %s", id, connector.Status, want)
		}
	}
}

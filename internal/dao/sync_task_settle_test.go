package dao

import (
	"context"
	"testing"
	"time"

	"ragflow/internal/entity"

	"gorm.io/gorm"
)

func setupSyncSettleTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db := setupSyncTaskTestDB(t)
	if err := db.AutoMigrate(&entity.Connector{}, &entity.Connector2Kb{}); err != nil {
		t.Fatalf("migrate connector tables: %v", err)
	}
	return db
}

// seedSyncSettleFixture creates one connector bound to kb-1 with a primary
// task in the given status. When withPending is set, a second SCHEDULE task
// on kb-2 of the same connector stands in for pending sibling work.
func seedSyncSettleFixture(t *testing.T, db *gorm.DB, taskID, taskType, taskStatus string, withPending bool) SyncTaskContext {
	t.Helper()
	connector := entity.Connector{
		ID:       "conn-1",
		TenantID: "tenant-1",
		Name:     "connector",
		Source:   "s3",
		Status:   SyncStatusRunning,
		Config:   entity.ConnectorConfig{},
	}
	if err := db.Create(&connector).Error; err != nil {
		t.Fatalf("seed connector: %v", err)
	}
	for _, kbID := range []string{"kb-1", "kb-2"} {
		if err := db.Create(&entity.Connector2Kb{ID: "link-" + kbID, ConnectorID: "conn-1", KbID: kbID}).Error; err != nil {
			t.Fatalf("seed connector link: %v", err)
		}
	}
	task := entity.SyncLogs{
		ID:          taskID,
		ConnectorID: "conn-1",
		KbID:        "kb-1",
		TaskType:    taskType,
		Status:      taskStatus,
	}
	if taskStatus == SyncStatusRunning {
		// A RUNNING row carries the claim it was started under; the lease
		// deadline is left NULL so recovery fixtures can model a legacy row.
		task.ClaimToken = "claim-1"
	}
	if err := db.Create(&task).Error; err != nil {
		t.Fatalf("seed task: %v", err)
	}
	if withPending {
		pending := entity.SyncLogs{
			ID:          "task-pending",
			ConnectorID: "conn-1",
			KbID:        "kb-2",
			TaskType:    TaskTypeSync,
			Status:      SyncStatusSchedule,
		}
		if err := db.Create(&pending).Error; err != nil {
			t.Fatalf("seed pending task: %v", err)
		}
	}
	return SyncTaskContext{
		Task:          task,
		Connector:     connector,
		Knowledgebase: entity.Knowledgebase{ID: "kb-1"},
	}
}

func syncSettleStatuses(t *testing.T, db *gorm.DB, taskID string) (string, string) {
	t.Helper()
	var task entity.SyncLogs
	if err := db.Where("id = ?", taskID).First(&task).Error; err != nil {
		t.Fatalf("load task: %v", err)
	}
	var connector entity.Connector
	if err := db.Where("id = ?", "conn-1").First(&connector).Error; err != nil {
		t.Fatalf("load connector: %v", err)
	}
	return task.Status, connector.Status
}

func TestFailTaskLeavesNonRunningTasksUntouched(t *testing.T) {
	for _, status := range []string{SyncStatusSchedule, SyncStatusDone, SyncStatusFail, SyncStatusCancel} {
		t.Run(status, func(t *testing.T) {
			db := setupSyncSettleTestDB(t)
			seedSyncSettleFixture(t, db, "task-1", TaskTypeSync, status, false)
			dao := NewSyncTaskDAO(db)
			if err := dao.FailTask(context.Background(), "task-1", "claim-1", "late failure", 1); err != nil {
				t.Fatalf("FailTask: %v", err)
			}
			taskStatus, _ := syncSettleStatuses(t, db, "task-1")
			if taskStatus != status {
				t.Fatalf("task status = %s, want %s (late failure must not rewrite a settled or rescheduled run)", taskStatus, status)
			}
		})
	}
}

func TestFailTaskSettlesConnectorFromTaskRow(t *testing.T) {
	db := setupSyncSettleTestDB(t)
	seedSyncSettleFixture(t, db, "task-1", TaskTypeSync, SyncStatusRunning, false)
	dao := NewSyncTaskDAO(db)
	if err := dao.FailTask(context.Background(), "task-1", "claim-1", "context load failed", 1); err != nil {
		t.Fatalf("FailTask: %v", err)
	}
	taskStatus, connectorStatus := syncSettleStatuses(t, db, "task-1")
	if taskStatus != SyncStatusFail {
		t.Fatalf("task status = %s, want fail", taskStatus)
	}
	if connectorStatus != SyncStatusFail {
		t.Fatalf("connector status = %s, want fail (resolved from the task row)", connectorStatus)
	}
}

func TestFailTaskKeepsConnectorDiscoverableWithPendingTask(t *testing.T) {
	db := setupSyncSettleTestDB(t)
	seedSyncSettleFixture(t, db, "task-1", TaskTypeSync, SyncStatusRunning, true)
	dao := NewSyncTaskDAO(db)
	if err := dao.FailTask(context.Background(), "task-1", "claim-1", "context load failed", 1); err != nil {
		t.Fatalf("FailTask: %v", err)
	}
	taskStatus, connectorStatus := syncSettleStatuses(t, db, "task-1")
	if taskStatus != SyncStatusFail {
		t.Fatalf("task status = %s, want fail", taskStatus)
	}
	if connectorStatus != SyncStatusSchedule {
		t.Fatalf("connector status = %s, want schedule while a sibling task is pending", connectorStatus)
	}
}

func TestCompleteSyncTaskReusedScheduleKeepsConnectorDiscoverable(t *testing.T) {
	db := setupSyncSettleTestDB(t)
	taskContext := seedSyncSettleFixture(t, db, "task-1", TaskTypeSync, SyncStatusRunning, false)
	reused := entity.SyncLogs{
		ID:          "task-reuse",
		ConnectorID: "conn-1",
		KbID:        "kb-1",
		TaskType:    TaskTypeSync,
		Status:      SyncStatusSchedule,
	}
	if err := db.Create(&reused).Error; err != nil {
		t.Fatalf("seed reused schedule task: %v", err)
	}
	dao := NewSyncTaskDAO(db)
	nextTaskID, err := dao.CompleteSyncTask(context.Background(), taskContext, time.Now(), 1, 1, 0, "")
	if err != nil {
		t.Fatalf("CompleteSyncTask: %v", err)
	}
	if nextTaskID != "task-reuse" {
		t.Fatalf("next task = %s, want the reused schedule task", nextTaskID)
	}
	_, connectorStatus := syncSettleStatuses(t, db, "task-1")
	if connectorStatus != SyncStatusSchedule {
		t.Fatalf("connector status = %s, want schedule so the reused task stays discoverable", connectorStatus)
	}
}

func TestCompleteSyncTaskKeepsConnectorDiscoverableWithPendingSibling(t *testing.T) {
	db := setupSyncSettleTestDB(t)
	taskContext := seedSyncSettleFixture(t, db, "task-1", TaskTypeSync, SyncStatusRunning, true)
	dao := NewSyncTaskDAO(db)
	if _, err := dao.CompleteSyncTask(context.Background(), taskContext, time.Now(), 1, 1, 0, ""); err != nil {
		t.Fatalf("CompleteSyncTask: %v", err)
	}
	_, connectorStatus := syncSettleStatuses(t, db, "task-1")
	if connectorStatus != SyncStatusSchedule {
		t.Fatalf("connector status = %s, want schedule while a sibling task is pending", connectorStatus)
	}
}

func TestHandleTransientFailureExhaustionKeepsPendingDiscoverable(t *testing.T) {
	db := setupSyncSettleTestDB(t)
	seedSyncSettleFixture(t, db, "task-1", TaskTypeSync, SyncStatusRunning, true)
	dao := NewSyncTaskDAO(db)
	_, failed, err := dao.HandleTransientFailure(context.Background(), "task-1", "conn-1", "claim-1", "boom", "transient", 1)
	if err != nil {
		t.Fatalf("HandleTransientFailure: %v", err)
	}
	if !failed {
		t.Fatal("failed = false, want true after the retry budget is exhausted")
	}
	taskStatus, connectorStatus := syncSettleStatuses(t, db, "task-1")
	if taskStatus != SyncStatusFail {
		t.Fatalf("task status = %s, want fail", taskStatus)
	}
	if connectorStatus != SyncStatusSchedule {
		t.Fatalf("connector status = %s, want schedule while a sibling task is pending", connectorStatus)
	}
}

func TestCompletePruneTaskWithoutChainingKeepsPendingDiscoverable(t *testing.T) {
	db := setupSyncSettleTestDB(t)
	taskContext := seedSyncSettleFixture(t, db, "task-1", TaskTypePrune, SyncStatusRunning, true)
	dao := NewSyncTaskDAO(db)
	nextTaskID, err := dao.CompletePruneTask(context.Background(), taskContext, 2)
	if err != nil {
		t.Fatalf("CompletePruneTask: %v", err)
	}
	if nextTaskID != "" {
		t.Fatalf("next task = %s, want none when sync_deleted_files is disabled", nextTaskID)
	}
	_, connectorStatus := syncSettleStatuses(t, db, "task-1")
	if connectorStatus != SyncStatusSchedule {
		t.Fatalf("connector status = %s, want schedule while a sibling task is pending", connectorStatus)
	}
}

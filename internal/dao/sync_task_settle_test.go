package dao

import (
	"context"
	"testing"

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
			if err := dao.FailTask(context.Background(), "task-1", "late failure", 1); err != nil {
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
	if err := dao.FailTask(context.Background(), "task-1", "context load failed", 1); err != nil {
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
	if err := dao.FailTask(context.Background(), "task-1", "context load failed", 1); err != nil {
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

// A running sibling may reschedule itself after the failing task settles. The
// connector must stay SCHEDULE, otherwise that rescheduled row is not
// discoverable and the sibling stalls until an unrelated status change.
func TestFailTaskKeepsConnectorDiscoverableWithRunningSibling(t *testing.T) {
	db := setupSyncSettleTestDB(t)
	seedSyncSettleFixture(t, db, "task-1", TaskTypeSync, SyncStatusRunning, false)
	sibling := entity.SyncLogs{
		ID:          "task-sibling",
		ConnectorID: "conn-1",
		KbID:        "kb-2",
		TaskType:    TaskTypeSync,
		Status:      SyncStatusRunning,
	}
	if err := db.Create(&sibling).Error; err != nil {
		t.Fatalf("seed running sibling: %v", err)
	}
	dao := NewSyncTaskDAO(db)
	if err := dao.FailTask(context.Background(), "task-1", "context load failed", 1); err != nil {
		t.Fatalf("FailTask: %v", err)
	}
	taskStatus, connectorStatus := syncSettleStatuses(t, db, "task-1")
	if taskStatus != SyncStatusFail {
		t.Fatalf("task status = %s, want fail", taskStatus)
	}
	if connectorStatus != SyncStatusSchedule {
		t.Fatalf("connector status = %s, want schedule while a sibling task is still running", connectorStatus)
	}
}

func TestHandleTransientFailureKeepsConnectorDiscoverableWithRunningSibling(t *testing.T) {
	db := setupSyncSettleTestDB(t)
	seedSyncSettleFixture(t, db, "task-1", TaskTypeSync, SyncStatusRunning, false)
	sibling := entity.SyncLogs{
		ID:          "task-sibling",
		ConnectorID: "conn-1",
		KbID:        "kb-2",
		TaskType:    TaskTypeSync,
		Status:      SyncStatusRunning,
	}
	if err := db.Create(&sibling).Error; err != nil {
		t.Fatalf("seed running sibling: %v", err)
	}
	dao := NewSyncTaskDAO(db)
	_, failed, err := dao.HandleTransientFailure(context.Background(), "task-1", "conn-1", "boom", "network", 1)
	if err != nil {
		t.Fatalf("HandleTransientFailure: %v", err)
	}
	if !failed {
		t.Fatal("HandleTransientFailure did not exhaust the retry budget")
	}
	taskStatus, connectorStatus := syncSettleStatuses(t, db, "task-1")
	if taskStatus != SyncStatusFail {
		t.Fatalf("task status = %s, want fail", taskStatus)
	}
	if connectorStatus != SyncStatusSchedule {
		t.Fatalf("connector status = %s, want schedule while a sibling task is still running", connectorStatus)
	}
}

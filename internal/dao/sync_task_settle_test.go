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
	"encoding/json"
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
	nextTaskID, err := dao.CompleteSyncTask(context.Background(), taskContext, time.Now(), "", nil, 1, 1, 0, "")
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
	if _, err := dao.CompleteSyncTask(context.Background(), taskContext, time.Now(), "", nil, 1, 1, 0, ""); err != nil {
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
	_, failed, err := dao.HandleTransientFailure(context.Background(), "task-1", "conn-1", "boom", "transient", 1)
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

func TestCompletePruneTaskClearsRetryErrorMessage(t *testing.T) {
	db := setupSyncSettleTestDB(t)
	taskContext := seedSyncSettleFixture(t, db, "task-prune", TaskTypePrune, SyncStatusRunning, false)
	if err := db.Model(&entity.SyncLogs{}).Where("id = ?", "task-prune").
		Updates(map[string]any{"error_msg": "previous attempt failed: task is RUNNING", "retry_count": 1, "error_count": 1}).Error; err != nil {
		t.Fatal(err)
	}
	dao := NewSyncTaskDAO(db)
	if _, err := dao.CompletePruneTask(context.Background(), taskContext, 2); err != nil {
		t.Fatalf("CompletePruneTask: %v", err)
	}
	var row entity.SyncLogs
	if err := db.Where("id = ?", "task-prune").First(&row).Error; err != nil {
		t.Fatal(err)
	}
	if row.Status != SyncStatusDone || row.ErrorMsg != "" {
		t.Fatalf("completed prune row status=%q error_msg=%q, want Done with empty error_msg", row.Status, row.ErrorMsg)
	}
}

// A reschedule cancels the pending task and rebuilds a replacement from the
// last completed row, so that row has to keep the retry set as well.
func TestCompleteSyncTaskKeepsRetrySetForRescheduledReplacement(t *testing.T) {
	db := setupSyncSettleTestDB(t)
	taskContext := seedSyncSettleFixture(t, db, "task-1", TaskTypeSync, SyncStatusRunning, false)
	dao := NewSyncTaskDAO(db)
	taskContext.Task.PollScope = "scope-a"
	windowEnd := time.Now().Truncate(time.Second)
	retrySet := `[{"source_id":"file-1","failures":1}]`
	nextTaskID, err := dao.CompleteSyncTask(context.Background(), taskContext, windowEnd, retrySet, nil, 0, 0, 0, "")
	if err != nil {
		t.Fatalf("CompleteSyncTask: %v", err)
	}

	var done entity.SyncLogs
	if err := db.Where("id = ?", "task-1").First(&done).Error; err != nil {
		t.Fatalf("load completed task: %v", err)
	}
	var next entity.SyncLogs
	if err := db.First(&next, "id = ?", nextTaskID).Error; err != nil {
		t.Fatal(err)
	}
	if scope, err := dao.LastPollScope(t.Context(), "conn-1", "kb-1"); err != nil || scope != "scope-a" {
		t.Fatalf("last successful scope = %q, err = %v", scope, err)
	}
	if done.PollScope != "scope-a" || next.PollScope != done.PollScope {
		t.Fatal("poll scope missing from completion or successor")
	}
	if done.FetchRetrySet != retrySet {
		t.Fatalf("completed row retry set = %q, want %q", done.FetchRetrySet, retrySet)
	}

	// The user reschedules: the pending row is cancelled and the scheduler
	// builds a replacement from the completed row.
	if err := db.Model(&entity.SyncLogs{}).Where("id = ?", nextTaskID).Update("status", SyncStatusCancel).Error; err != nil {
		t.Fatalf("cancel pending task: %v", err)
	}
	if _, err := NewConnectorDAO().ScheduleConnectorTasks(context.Background(), db, "conn-1"); err != nil {
		t.Fatalf("ScheduleConnectorTasks: %v", err)
	}

	var replacement entity.SyncLogs
	if err := db.Where("connector_id = ? AND kb_id = ? AND task_type = ? AND status = ?", "conn-1", "kb-1", TaskTypeSync, SyncStatusSchedule).
		Order("update_time DESC").First(&replacement).Error; err != nil {
		t.Fatalf("load replacement task: %v", err)
	}
	if replacement.PollScope != done.PollScope {
		t.Fatal("reschedule lost poll scope")
	}
	if replacement.FetchRetrySet != retrySet {
		t.Fatalf("replacement retry set = %q, want %q", replacement.FetchRetrySet, retrySet)
	}
	if replacement.PollRangeStart == nil || !replacement.PollRangeStart.Time().Equal(windowEnd) {
		t.Fatalf("replacement watermark = %v, want %v", replacement.PollRangeStart, windowEnd)
	}
}

// TestCompleteSyncTaskPreservesPendingRetriesItNeverProcessed covers a resumed
// older scan completing while another scan's next task is already scheduled:
// retries for sources the completing run never processed keep their entries
// and failure counts, while entries it did process are governed by its result.
func TestCompleteSyncTaskPreservesPendingRetriesItNeverProcessed(t *testing.T) {
	db := setupSyncSettleTestDB(t)
	taskContext := seedSyncSettleFixture(t, db, "task-1", TaskTypeSync, SyncStatusRunning, false)
	pending := entity.SyncLogs{
		ID:            "task-reuse",
		ConnectorID:   "conn-1",
		KbID:          "kb-1",
		TaskType:      TaskTypeSync,
		Status:        SyncStatusSchedule,
		FetchRetrySet: `[{"SourceID":"file-keep","Failures":2},{"SourceID":"file-done","Failures":1}]`,
	}
	if err := db.Create(&pending).Error; err != nil {
		t.Fatalf("seed scheduled task: %v", err)
	}
	dao := NewSyncTaskDAO(db)
	nextTaskID, err := dao.CompleteSyncTask(context.Background(), taskContext, time.Now(), `[{"SourceID":"file-new","Failures":1}]`, map[string]struct{}{"file-done": {}}, 0, 0, 0, "")
	if err != nil {
		t.Fatalf("CompleteSyncTask: %v", err)
	}
	if nextTaskID != "task-reuse" {
		t.Fatalf("next task = %s, want task-reuse", nextTaskID)
	}
	type retryEntry struct {
		SourceID string
		Failures int
	}
	assertRetries := func(label, raw string) {
		t.Helper()
		var entries []retryEntry
		if err := json.Unmarshal([]byte(raw), &entries); err != nil {
			t.Fatalf("%s: decode retry set %q: %v", label, raw, err)
		}
		got := make(map[string]int, len(entries))
		for _, entry := range entries {
			got[entry.SourceID] = entry.Failures
		}
		if len(got) != 2 || got["file-keep"] != 2 || got["file-new"] != 1 {
			t.Fatalf("%s: retry set = %v, want file-keep=2 and file-new=1 only", label, got)
		}
	}
	var scheduled, completed entity.SyncLogs
	if err := db.First(&scheduled, "id = ?", "task-reuse").Error; err != nil {
		t.Fatalf("load scheduled task: %v", err)
	}
	assertRetries("scheduled task", scheduled.FetchRetrySet)
	if err := db.First(&completed, "id = ?", "task-1").Error; err != nil {
		t.Fatalf("load completed task: %v", err)
	}
	assertRetries("completed task", completed.FetchRetrySet)
}

func TestSharePointReusedSuccessorScope(t *testing.T) {
	for _, tc := range []struct {
		name, scope string
		preserve    bool
	}{
		{"same selection", "selection-a", true},
		{"restored selection", "selection-b", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := setupSyncSettleTestDB(t)
			run := seedSyncSettleFixture(t, db, "current", TaskTypeSync, SyncStatusRunning, false)
			run.Task.PollScope = "selection-a"
			start := time.Now().Add(-time.Hour).Truncate(time.Second)
			pending := entity.SyncLogs{ID: "pending", ConnectorID: "conn-1", KbID: "kb-1", TaskType: TaskTypeSync, Status: SyncStatusSchedule, PollScope: tc.scope, PollRangeStart: entity.NewFlexibleTime(&start)}
			if err := db.Create(&pending).Error; err != nil {
				t.Fatal(err)
			}
			id, err := NewSyncTaskDAO(db).CompleteSyncTask(t.Context(), run, time.Now(), "", nil, 0, 0, 0, "")
			if err != nil || id != pending.ID {
				t.Fatalf("reused task = %q, err = %v", id, err)
			}
			var next entity.SyncLogs
			if err := db.First(&next, "id = ?", id).Error; err != nil {
				t.Fatal(err)
			}
			if tc.preserve {
				if next.PollScope != tc.scope || next.PollRangeStart == nil || !next.PollRangeStart.Time().Equal(start) {
					t.Fatal("matching polling boundary lost")
				}
			} else if next.PollScope != "" || next.PollRangeStart != nil {
				t.Fatal("stale polling boundary retained")
			}
		})
	}
}

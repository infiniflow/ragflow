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

package dao_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/testutil"
	"ragflow/internal/transaction"
)

func TestResumeFailedSyncTaskRefusesDisabledConnector(t *testing.T) {
	db := setupConnectorTestDB(t)
	if err := db.AutoMigrate(&entity.SyncLogs{}); err != nil {
		t.Fatalf("migrate sync logs: %v", err)
	}
	if err := db.Create(&entity.Connector{ID: "conn-1", TenantID: "tenant-1", Name: "connector", Source: "s3", Config: entity.ConnectorConfig{}, Status: string(entity.TaskStatusCancel)}).Error; err != nil {
		t.Fatalf("seed disabled connector: %v", err)
	}
	if err := db.Create(&entity.SyncLogs{ID: "task-1", ConnectorID: "conn-1", KbID: "kb-1", TaskType: "sync", Status: string(entity.TaskStatusFail), ErrorMsg: "boom", ErrorCount: 2}).Error; err != nil {
		t.Fatalf("seed failed task: %v", err)
	}

	err := transaction.ResumeFailedSyncTask(context.Background(), db, "conn-1", "kb-1", "task-1")
	if !errors.Is(err, dao.ErrConnectorDisabled) {
		t.Fatalf("resume on disabled connector = %v, want ErrConnectorDisabled", err)
	}
	var task entity.SyncLogs
	if err := db.First(&task, "id = ?", "task-1").Error; err != nil {
		t.Fatalf("load task: %v", err)
	}
	if task.Status != string(entity.TaskStatusFail) {
		t.Fatalf("task status = %s, want fail (resume refused)", task.Status)
	}
	var connector entity.Connector
	if err := db.First(&connector, "id = ?", "conn-1").Error; err != nil {
		t.Fatalf("load connector: %v", err)
	}
	if connector.Status != string(entity.TaskStatusCancel) {
		t.Fatalf("connector status = %s, want cancel (disable must not be undone)", connector.Status)
	}
}

func TestResumeFailedSyncTaskReschedulesEnabledConnector(t *testing.T) {
	db := setupConnectorTestDB(t)
	if err := db.AutoMigrate(&entity.SyncLogs{}); err != nil {
		t.Fatalf("migrate sync logs: %v", err)
	}
	if err := db.Create(&entity.Connector{ID: "conn-1", TenantID: "tenant-1", Name: "connector", Source: "s3", Config: entity.ConnectorConfig{}, Status: string(entity.TaskStatusDone)}).Error; err != nil {
		t.Fatalf("seed connector: %v", err)
	}
	if err := db.Create(&entity.SyncLogs{ID: "task-1", ConnectorID: "conn-1", KbID: "kb-1", TaskType: "sync", Status: string(entity.TaskStatusFail), ErrorMsg: "boom", ErrorCount: 2}).Error; err != nil {
		t.Fatalf("seed failed task: %v", err)
	}

	if err := transaction.ResumeFailedSyncTask(context.Background(), db, "conn-1", "kb-1", "task-1"); err != nil {
		t.Fatalf("resume on enabled connector: %v", err)
	}
	var task entity.SyncLogs
	if err := db.First(&task, "id = ?", "task-1").Error; err != nil {
		t.Fatalf("load task: %v", err)
	}
	if task.Status != string(entity.TaskStatusSchedule) || task.ErrorMsg != "" || task.ErrorCount != 0 {
		t.Fatalf("task not rescheduled cleanly: status=%s msg=%q count=%d", task.Status, task.ErrorMsg, task.ErrorCount)
	}
	var connector entity.Connector
	if err := db.First(&connector, "id = ?", "conn-1").Error; err != nil {
		t.Fatalf("load connector: %v", err)
	}
	if connector.Status != string(entity.TaskStatusSchedule) {
		t.Fatalf("connector status = %s, want schedule for discovery", connector.Status)
	}
}

// setupConnectorTestDB initializes an in-memory SQLite database for Connector DAO tests.
func setupConnectorTestDB(t *testing.T) *gorm.DB {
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

	if err := db.AutoMigrate(&entity.Connector{}, &entity.Connector2Kb{}); err != nil {
		t.Fatalf("failed to migrate connector tables: %v", err)
	}
	return db
}

// TestListByDatasetIDTxCollapsesDuplicateLinks covers duplicate connector2kb rows
// for the same (connector, dataset) pair, which the unique-index-free schema allows.
func TestListByDatasetIDTxCollapsesDuplicateLinks(t *testing.T) {
	db := setupConnectorTestDB(t)

	connectors := []entity.Connector{
		{ID: "connector-a", TenantID: "tenant-1", Name: "A", Source: "s3", Status: "schedule", Config: entity.ConnectorConfig{}},
		{ID: "connector-b", TenantID: "tenant-1", Name: "B", Source: "oss", Status: "schedule", Config: entity.ConnectorConfig{}},
	}
	if err := db.Create(&connectors).Error; err != nil {
		t.Fatalf("create connectors: %v", err)
	}
	links := []entity.Connector2Kb{
		{ID: "link-a", ConnectorID: "connector-a", KbID: "dataset-1", AutoParse: "1"},
		{ID: "link-a-duplicate", ConnectorID: "connector-a", KbID: "dataset-1", AutoParse: "1"},
		{ID: "link-b", ConnectorID: "connector-b", KbID: "dataset-1", AutoParse: "0"},
		{ID: "link-other", ConnectorID: "connector-a", KbID: "dataset-2", AutoParse: "1"},
	}
	if err := db.Create(&links).Error; err != nil {
		t.Fatalf("create connector links: %v", err)
	}

	got, err := dao.NewConnectorDAO().ListByDatasetIDTx(context.Background(), db, "dataset-1")
	if err != nil {
		t.Fatalf("ListByDatasetIDTx failed: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("expected 2 connectors for dataset-1, got %d: %#v", len(got), got)
	}

	seen := make(map[string]string, len(got))
	for _, item := range got {
		if _, ok := seen[item.ID]; ok {
			t.Fatalf("duplicate connector %q returned", item.ID)
		}
		seen[item.ID] = item.AutoParse
	}
	if seen["connector-a"] != "1" || seen["connector-b"] != "0" {
		t.Fatalf("unexpected auto_parse values: %#v", seen)
	}
}

func seedBindingDataset(t *testing.T, db *gorm.DB, kbID string) {
	t.Helper()
	if err := db.Create(&entity.Knowledgebase{
		ID:           kbID,
		TenantID:     "tenant-1",
		Name:         "dataset",
		EmbdID:       "embd",
		Permission:   "me",
		CreatedBy:    "user-1",
		ParserID:     "naive",
		ParserConfig: entity.JSONMap{},
	}).Error; err != nil {
		t.Fatalf("create knowledgebase: %v", err)
	}
}

func seedBindingConnector(t *testing.T, db *gorm.DB, id, source string, status string) {
	t.Helper()
	if err := db.Create(&entity.Connector{
		ID:        id,
		TenantID:  "tenant-1",
		UserID:    "user-1",
		Name:      id,
		Source:    source,
		InputType: "poll",
		Config:    entity.ConnectorConfig{"root": "/tmp/" + id},
		Status:    status,
	}).Error; err != nil {
		t.Fatalf("create connector %s: %v", id, err)
	}
}

func bindingIDs(t *testing.T, db *gorm.DB, kbID string) map[string]bool {
	t.Helper()
	var rows []entity.Connector2Kb
	if err := db.Where("kb_id = ?", kbID).Find(&rows).Error; err != nil {
		t.Fatal(err)
	}
	out := make(map[string]bool, len(rows))
	for _, row := range rows {
		out[row.ConnectorID] = true
	}
	return out
}

func setupBindingDataset(t *testing.T) *gorm.DB {
	t.Helper()
	db := dao.SetupSyncTaskTestDB(t)
	if err := db.AutoMigrate(&entity.Connector2Kb{}); err != nil {
		t.Fatal(err)
	}
	seedBindingDataset(t, db, "kb-1")
	return db
}

// Adding or removing the local folder source must not touch the dataset's
// other (remote) connector bindings.
func TestSingleConnectorBindingKeepsOtherSources(t *testing.T) {
	db := setupBindingDataset(t)
	seedBindingConnector(t, db, "conn-remote", "s3", "schedule")
	seedBindingConnector(t, db, "conn-local", "filesystem", "schedule")
	ctx := context.Background()

	if _, err := transaction.LinkDatasetConnectors(ctx, db, "kb-1", []dao.DatasetConnectorLink{{ID: "conn-remote", AutoParse: "1", ImportMode: "copy"}}); err != nil {
		t.Fatalf("link remote: %v", err)
	}
	if _, err := transaction.LinkDatasetConnector(ctx, db, "kb-1", dao.DatasetConnectorLink{ID: "conn-local", AutoParse: "1", ImportMode: "reference"}); err != nil {
		t.Fatalf("link local: %v", err)
	}
	bindings := bindingIDs(t, db, "kb-1")
	if !bindings["conn-remote"] || !bindings["conn-local"] || len(bindings) != 2 {
		t.Fatalf("bindings after adding local source = %v, want remote+local", bindings)
	}

	if err := transaction.UnlinkDatasetConnector(ctx, db, "kb-1", "conn-local"); err != nil {
		t.Fatalf("unlink local: %v", err)
	}
	bindings = bindingIDs(t, db, "kb-1")
	if !bindings["conn-remote"] || bindings["conn-local"] || len(bindings) != 1 {
		t.Fatalf("bindings after unlinking local source = %v, want remote only", bindings)
	}
	var canceledLocal int64
	if err := db.Model(&entity.SyncLogs{}).Where("connector_id = ? AND status = ?", "conn-local", string(entity.TaskStatusCancel)).Count(&canceledLocal).Error; err != nil {
		t.Fatal(err)
	}
	if canceledLocal == 0 {
		t.Fatal("local source tasks were not canceled when its binding was removed")
	}
	var canceledRemote int64
	if err := db.Model(&entity.SyncLogs{}).Where("connector_id = ? AND status = ?", "conn-remote", string(entity.TaskStatusCancel)).Count(&canceledRemote).Error; err != nil {
		t.Fatal(err)
	}
	if canceledRemote != 0 {
		t.Fatal("remote source tasks must stay untouched")
	}

	if _, err := transaction.LinkDatasetConnector(ctx, db, "kb-1", dao.DatasetConnectorLink{ID: "conn-local", AutoParse: "1", ImportMode: "reference"}); err != nil {
		t.Fatalf("relink local: %v", err)
	}
	if err := transaction.RemoveDatasetConnector(ctx, db, "kb-1", "conn-local"); err != nil {
		t.Fatalf("remove local connector: %v", err)
	}
	var count int64
	if err := db.Model(&entity.Connector{}).Where("id = ?", "conn-local").Count(&count).Error; err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatal("local connector row was not deleted")
	}
	bindings = bindingIDs(t, db, "kb-1")
	if !bindings["conn-remote"] || len(bindings) != 1 {
		t.Fatalf("bindings after removing local connector = %v, want remote only", bindings)
	}
}

// Background watcher work must not revive a disabled local source, while an
// explicit scheduling call (user-triggered enable/scan) still works.
func TestScheduleLocalSourceTasksRespectsEnabledState(t *testing.T) {
	db := setupBindingDataset(t)
	seedBindingConnector(t, db, "conn-local", "filesystem", "schedule")
	connectors := dao.NewConnectorDAO()
	ctx := context.Background()
	if _, err := transaction.LinkDatasetConnector(ctx, db, "kb-1", dao.DatasetConnectorLink{ID: "conn-local", AutoParse: "1", ImportMode: "reference"}); err != nil {
		t.Fatalf("link local: %v", err)
	}
	if err := connectors.CancelConnectorTasks(ctx, db, "conn-local", "kb-1"); err != nil {
		t.Fatal(err)
	}
	if err := connectors.UpdateByID(ctx, db, "conn-local", map[string]any{"status": string(entity.TaskStatusCancel)}); err != nil {
		t.Fatal(err)
	}

	taskIDs, err := transaction.ScheduleLocalSourceTasks(ctx, db, "conn-local")
	if err != nil {
		t.Fatalf("schedule disabled: %v", err)
	}
	if len(taskIDs) != 0 {
		t.Fatalf("disabled source scheduled %v, want none", taskIDs)
	}
	connector, err := connectors.GetByID(ctx, db, "conn-local")
	if err != nil {
		t.Fatal(err)
	}
	if connector.Status != string(entity.TaskStatusCancel) {
		t.Fatalf("disabled source status = %q, want cancel", connector.Status)
	}

	if err := connectors.UpdateByID(ctx, db, "conn-local", map[string]any{"status": string(entity.TaskStatusFail)}); err != nil {
		t.Fatal(err)
	}
	taskIDs, err = transaction.ScheduleLocalSourceTasks(ctx, db, "conn-local")
	if err != nil {
		t.Fatalf("schedule failed-but-active: %v", err)
	}
	if len(taskIDs) == 0 {
		t.Fatal("failed-but-active local source was not scheduled")
	}
	connector, err = connectors.GetByID(ctx, db, "conn-local")
	if err != nil {
		t.Fatal(err)
	}
	if connector.Status != string(entity.TaskStatusSchedule) {
		t.Fatalf("scheduled source status = %q, want schedule", connector.Status)
	}
	if ids, err := transaction.ScheduleLocalSourceTasks(ctx, db, "conn-missing"); err != nil || len(ids) != 0 {
		t.Fatalf("missing connector schedule = %v, %v; want empty nil", ids, err)
	}
}

// A reschedule cancels the pending task and rebuilds a replacement from the
// last completed row, so that row has to keep the retry set as well.
func TestCompleteSyncTaskKeepsRetrySetForRescheduledReplacement(t *testing.T) {
	db := dao.SetupSyncSettleTestDB(t)
	taskContext := dao.SeedSyncSettleFixture(t, db, "task-1", dao.TaskTypeSync, dao.SyncStatusRunning, false)
	tasks := dao.NewSyncTaskDAO(db)
	taskContext.Task.PollScope = "scope-a"
	windowEnd := time.Now().Truncate(time.Second)
	retrySet := `[{"source_id":"file-1","failures":1}]`
	nextTaskID, err := tasks.CompleteSyncTask(context.Background(), taskContext, windowEnd, retrySet, nil, 0, 0, 0, "")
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
	if scope, err := tasks.LastPollScope(t.Context(), "conn-1", "kb-1"); err != nil || scope != "scope-a" {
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
	if err := db.Model(&entity.SyncLogs{}).Where("id = ?", nextTaskID).Update("status", dao.SyncStatusCancel).Error; err != nil {
		t.Fatalf("cancel pending task: %v", err)
	}
	if _, err := transaction.ScheduleConnectorTasks(context.Background(), db, "conn-1"); err != nil {
		t.Fatalf("ScheduleConnectorTasks: %v", err)
	}

	assertRescheduledReplacement(t, db, done.PollScope, retrySet, windowEnd)
}

func assertRescheduledReplacement(t *testing.T, db *gorm.DB, pollScope, retrySet string, windowEnd time.Time) {
	t.Helper()
	var replacement entity.SyncLogs
	if err := db.Where("connector_id = ? AND kb_id = ? AND task_type = ? AND status = ?", "conn-1", "kb-1", dao.TaskTypeSync, dao.SyncStatusSchedule).
		Order("update_time DESC").First(&replacement).Error; err != nil {
		t.Fatalf("load replacement task: %v", err)
	}
	if replacement.PollScope != pollScope {
		t.Fatal("reschedule lost poll scope")
	}
	if replacement.FetchRetrySet != retrySet {
		t.Fatalf("replacement retry set = %q, want %q", replacement.FetchRetrySet, retrySet)
	}
	if replacement.PollRangeStart == nil || !replacement.PollRangeStart.Time().Equal(windowEnd) {
		t.Fatalf("replacement watermark = %v, want %v", replacement.PollRangeStart, windowEnd)
	}
}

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
	"testing"
	"time"

	"gorm.io/gorm"

	"ragflow/internal/entity"
)

var scopeChangeDB *gorm.DB

func setupScopeChangeDB(t *testing.T, source string) *entity.SyncLogs {
	t.Helper()
	db := ScopeConnectorForTest.SetupConnectorDatabase(t)
	scopeChangeDB = db
	if err := db.AutoMigrate(&entity.SyncLogs{}, &entity.Knowledgebase{}, &entity.User{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if err := db.Create(&entity.Connector{ID: "conn-1", TenantID: "t", Name: "c", Source: source, Config: entity.ConnectorConfig{"index_mode": "page", "page_id": "B"}, Status: string(entity.TaskStatusDone)}).Error; err != nil {
		t.Fatalf("seed connector: %v", err)
	}
	if err := db.Create(&entity.Connector2Kb{ID: "m1", ConnectorID: "conn-1", KbID: "kb-1"}).Error; err != nil {
		t.Fatalf("seed mapping: %v", err)
	}
	if err := db.Create(&entity.Knowledgebase{ID: "kb-1", TenantID: "t", Name: "kb"}).Error; err != nil {
		t.Fatalf("seed kb: %v", err)
	}
	end := time.Now().Add(-2 * time.Hour)
	done := &entity.SyncLogs{ID: "done-1", ConnectorID: "conn-1", KbID: "kb-1", TaskType: "sync", Status: string(entity.TaskStatusDone), PollRangeEnd: entity.NewFlexibleTime(&end)}
	if err := db.Create(done).Error; err != nil {
		t.Fatalf("seed done task: %v", err)
	}
	if err := db.First(done, "id = ?", "done-1").Error; err != nil {
		t.Fatalf("reload done task: %v", err)
	}
	return done
}

func scheduledSyncTasks(t *testing.T, ids []string) []entity.SyncLogs {
	t.Helper()
	var tasks []entity.SyncLogs
	if err := scopeChangeDB.Where("id IN ?", ids).Find(&tasks).Error; err != nil {
		t.Fatalf("load scheduled tasks: %v", err)
	}
	return tasks
}

func taskWindow(task entity.SyncLogs) (string, bool) {
	fb := ""
	if task.FromBeginning != nil {
		fb = *task.FromBeginning
	}
	return fb, task.PollRangeStart != nil && !task.PollRangeStart.Time().IsZero()
}

func TestScheduleConnectorTasksFromBeginningIgnoresPreviousWaterline(t *testing.T) {
	setupScopeChangeDB(t, "confluence")
	ids, err := ScopeConnectorForTest.ScheduleConnectorTasksFromBeginning(context.Background(), scopeChangeDB, "conn-1")
	if err != nil {
		t.Fatalf("schedule: %v", err)
	}
	tasks := scheduledSyncTasks(t, ids)
	if len(tasks) != 1 {
		t.Fatalf("scheduled %d tasks, want 1", len(tasks))
	}
	fb, hasStart := taskWindow(tasks[0])
	if fb != "1" || hasStart {
		t.Fatalf("from_beginning=%q poll_range_start set=%v, want a full scan (1, false)", fb, hasStart)
	}
}

func TestScheduleConnectorTasksKeepsWaterlineWithoutScopeChange(t *testing.T) {
	setupScopeChangeDB(t, "confluence")
	ids, err := ScopeConnectorForTest.ScheduleConnectorTasks(context.Background(), scopeChangeDB, "conn-1")
	if err != nil {
		t.Fatalf("schedule: %v", err)
	}
	tasks := scheduledSyncTasks(t, ids)
	if len(tasks) != 1 {
		t.Fatalf("scheduled %d tasks, want 1", len(tasks))
	}
	fb, hasStart := taskWindow(tasks[0])
	if fb != "0" || !hasStart {
		t.Fatalf("from_beginning=%q poll_range_start set=%v, want incremental (0, true)", fb, hasStart)
	}
}

func TestScheduleConnectorTasksRestartsUnfinishedFullSync(t *testing.T) {
	for _, status := range []entity.TaskStatus{entity.TaskStatusCancel, entity.TaskStatusFail} {
		t.Run(string(status), func(t *testing.T) {
			done := setupScopeChangeDB(t, "confluence")
			later := *done.CreateTime + 1000
			fb := "1"
			if err := scopeChangeDB.Create(&entity.SyncLogs{ID: "full-2", ConnectorID: "conn-1", KbID: "kb-1", TaskType: "sync", Status: string(status), FromBeginning: &fb}).Error; err != nil {
				t.Fatalf("seed full sync: %v", err)
			}
			if err := scopeChangeDB.Model(&entity.SyncLogs{}).Where("id = ?", "full-2").UpdateColumn("create_time", later).Error; err != nil {
				t.Fatalf("stamp full sync: %v", err)
			}
			ids, err := ScopeConnectorForTest.ScheduleConnectorTasks(context.Background(), scopeChangeDB, "conn-1")
			if err != nil {
				t.Fatalf("schedule: %v", err)
			}
			tasks := scheduledSyncTasks(t, ids)
			if len(tasks) != 1 {
				t.Fatalf("scheduled %d tasks, want 1", len(tasks))
			}
			got, hasStart := taskWindow(tasks[0])
			if got != "1" || hasStart {
				t.Fatalf("from_beginning=%q poll_range_start set=%v, want the unfinished full scan restarted (1, false)", got, hasStart)
			}
		})
	}
}

func TestScheduleConnectorTasksIgnoresFullSyncCompletedLater(t *testing.T) {
	done := setupScopeChangeDB(t, "confluence")
	// A canceled full scan older than the latest successful sync is history.
	earlier := *done.CreateTime - 1000
	fb := "1"
	if err := scopeChangeDB.Create(&entity.SyncLogs{ID: "full-0", ConnectorID: "conn-1", KbID: "kb-1", TaskType: "sync", Status: string(entity.TaskStatusCancel), FromBeginning: &fb}).Error; err != nil {
		t.Fatalf("seed full sync: %v", err)
	}
	if err := scopeChangeDB.Model(&entity.SyncLogs{}).Where("id = ?", "full-0").UpdateColumn("create_time", earlier).Error; err != nil {
		t.Fatalf("stamp full sync: %v", err)
	}
	ids, err := ScopeConnectorForTest.ScheduleConnectorTasks(context.Background(), scopeChangeDB, "conn-1")
	if err != nil {
		t.Fatalf("schedule: %v", err)
	}
	tasks := scheduledSyncTasks(t, ids)
	got, hasStart := taskWindow(tasks[0])
	if got != "0" || !hasStart {
		t.Fatalf("from_beginning=%q poll_range_start set=%v, want incremental (0, true)", got, hasStart)
	}
}

func TestUpdateByIDComparesScopeAgainstLockedRevision(t *testing.T) {
	setupScopeChangeDB(t, "confluence")
	ctx := context.Background()
	dao := NewConnectorDAO()

	// Seed rev 1 with page A, then simulate a concurrent update moving stored
	// config to rev 2 with page B and partial satisfaction.
	if err := scopeChangeDB.Model(&entity.Connector{}).Where("id = ?", "conn-1").Updates(map[string]any{
		"config_revision": 2,
		"config": entity.ConnectorConfig{
			"wiki_base":                      "https://wiki.example.com",
			"index_mode":                     "page",
			"page_id":                        "B",
			PendingConfluenceFullBackfillKey: true,
			PendingConfluenceFullBackfillSatisfiedKey: []string{"kb-1"},
		},
	}).Error; err != nil {
		t.Fatalf("seed rev 2: %v", err)
	}

	// A stale writer that originally saw page A now writes page A (with new
	// credentials). Under the revision lock it must compare against rev 2 (B),
	// detect the scope change back to A, mark pending backfill, and clear
	// previous per-dataset satisfaction.
	if err := ScopeConnectorForTest.UpdateByID(ctx, scopeChangeDB, "conn-1", map[string]any{
		"config": entity.ConnectorConfig{
			"wiki_base":  "https://wiki.example.com",
			"index_mode": "page",
			"page_id":    "A",
			"batch_size": 20,
			PendingConfluenceFullBackfillSatisfiedKey: []string{"kb-1"},
		},
	}); err != nil {
		t.Fatalf("UpdateByID: %v", err)
	}

	stored, err := dao.GetByID(ctx, scopeChangeDB, "conn-1")
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	if stored.ConfigRevision != 3 {
		t.Fatalf("config_revision = %d, want 3", stored.ConfigRevision)
	}
	if !ConnectorConfigFlag(stored.Config, PendingConfluenceFullBackfillKey) {
		t.Fatalf("config = %v, want pending full backfill set for B -> A change", stored.Config)
	}
	if satisfied := connectorConfigStringSlice(stored.Config, PendingConfluenceFullBackfillSatisfiedKey); len(satisfied) != 0 {
		t.Fatalf("satisfied kbs = %v, want cleared after new scope change", satisfied)
	}

	// A subsequent non-scope update (same page A) must preserve pending state
	// and per-dataset satisfaction while ignoring client-forged keys.
	if err := scopeChangeDB.Model(&entity.Connector{}).Where("id = ?", "conn-1").Update("config", entity.ConnectorConfig{
		"wiki_base":                      "https://wiki.example.com",
		"index_mode":                     "page",
		"page_id":                        "A",
		PendingConfluenceFullBackfillKey: true,
		PendingConfluenceFullBackfillSatisfiedKey: []string{"kb-1"},
	}).Error; err != nil {
		t.Fatalf("seed partial satisfaction: %v", err)
	}
	if err := ScopeConnectorForTest.UpdateByID(ctx, scopeChangeDB, "conn-1", map[string]any{
		"config": entity.ConnectorConfig{
			"wiki_base":  "https://wiki.example.com",
			"index_mode": "page",
			"page_id":    "A",
			"batch_size": 30,
			PendingConfluenceFullBackfillSatisfiedKey: []string{"kb-1", "kb-2"},
		},
	}); err != nil {
		t.Fatalf("non-scope UpdateByID: %v", err)
	}
	stored, err = dao.GetByID(ctx, scopeChangeDB, "conn-1")
	if err != nil {
		t.Fatalf("reload connector: %v", err)
	}
	if !ConnectorConfigFlag(stored.Config, PendingConfluenceFullBackfillKey) {
		t.Fatalf("config = %v, want pending marker preserved", stored.Config)
	}
	satisfied := connectorConfigStringSlice(stored.Config, PendingConfluenceFullBackfillSatisfiedKey)
	if len(satisfied) != 1 || satisfied[0] != "kb-1" {
		t.Fatalf("satisfied kbs = %v, want [kb-1] preserved (not client-forged)", satisfied)
	}
}

func TestScheduleConnectorTasksPreservesConcurrentConfigUpdate(t *testing.T) {
	setupScopeChangeDB(t, "confluence")
	ctx := context.Background()
	dao := NewConnectorDAO()

	if err := scopeChangeDB.Model(&entity.Connector{}).Where("id = ?", "conn-1").Updates(map[string]any{
		"config_revision": 2,
		"config": entity.ConnectorConfig{
			"wiki_base":                      "https://wiki.example.com",
			"index_mode":                     "page",
			"page_id":                        "B",
			"token":                          "old-token",
			PendingConfluenceFullBackfillKey: true,
		},
	}).Error; err != nil {
		t.Fatalf("seed connector: %v", err)
	}

	// Simulate a concurrent config update committing rev 3 after scheduling
	// loaded rev 2 and inserted sync_logs, before marker clearing runs.
	bumped := false
	const cbName = "test:concurrent_config_update_during_schedule"
	if err := scopeChangeDB.Callback().Create().After("gorm:create").Register(cbName, func(tx *gorm.DB) {
		if bumped || tx.Statement.Table != "sync_logs" {
			return
		}
		bumped = true
		if err := tx.Session(&gorm.Session{NewDB: true}).Model(&entity.Connector{}).Where("id = ?", "conn-1").Updates(map[string]any{
			"config_revision": 3,
			"config": entity.ConnectorConfig{
				"wiki_base":                      "https://wiki.example.com",
				"index_mode":                     "page",
				"page_id":                        "C",
				"token":                          "new-token",
				PendingConfluenceFullBackfillKey: true,
			},
		}).Error; err != nil {
			tx.AddError(err)
		}
	}); err != nil {
		t.Fatalf("register callback: %v", err)
	}
	t.Cleanup(func() { _ = scopeChangeDB.Callback().Create().Remove(cbName) })

	if _, err := ScopeConnectorForTest.ScheduleConnectorTasks(ctx, scopeChangeDB, "conn-1"); err != nil {
		t.Fatalf("ScheduleConnectorTasks: %v", err)
	}
	if !bumped {
		t.Fatal("callback did not fire")
	}

	stored, err := dao.GetByID(ctx, scopeChangeDB, "conn-1")
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	if stored.ConfigRevision != 3 {
		t.Fatalf("config_revision = %d, want 3", stored.ConfigRevision)
	}
	if stored.Config["page_id"] != "C" || stored.Config["token"] != "new-token" {
		t.Fatalf("config = %v, want newer rev 3 config preserved", stored.Config)
	}
	if !ConnectorConfigFlag(stored.Config, PendingConfluenceFullBackfillKey) {
		t.Fatalf("config = %v, want pending marker preserved for rev 3", stored.Config)
	}
}

func TestCompleteSyncTaskHonorsPendingConfluenceBackfill(t *testing.T) {
	setupScopeChangeDB(t, "confluence")
	ctx := context.Background()
	connDAO := NewConnectorDAO()
	syncDAO := NewSyncTaskDAO(scopeChangeDB)

	// Link a second dataset kb-2.
	if err := scopeChangeDB.Create(&entity.Knowledgebase{ID: "kb-2", TenantID: "t", Name: "kb-2"}).Error; err != nil {
		t.Fatalf("seed kb-2: %v", err)
	}
	if err := scopeChangeDB.Create(&entity.Connector2Kb{ID: "m2", ConnectorID: "conn-1", KbID: "kb-2"}).Error; err != nil {
		t.Fatalf("seed mapping kb-2: %v", err)
	}

	// Scope change saved with reschedule=false while both datasets are running
	// old-scope syncs.
	if err := scopeChangeDB.Model(&entity.Connector{}).Where("id = ?", "conn-1").Updates(map[string]any{
		"config_revision": 2,
		"status":          string(entity.TaskStatusRunning),
		"config": entity.ConnectorConfig{
			"wiki_base":                      "https://wiki.example.com",
			"index_mode":                     "page",
			"page_id":                        "B",
			PendingConfluenceFullBackfillKey: true,
		},
	}).Error; err != nil {
		t.Fatalf("update connector: %v", err)
	}
	fb0 := "0"
	if err := scopeChangeDB.Create(&entity.SyncLogs{ID: "run-kb1", ConnectorID: "conn-1", KbID: "kb-1", TaskType: "sync", Status: string(entity.TaskStatusRunning), FromBeginning: &fb0}).Error; err != nil {
		t.Fatalf("seed run-kb1: %v", err)
	}
	if err := scopeChangeDB.Create(&entity.SyncLogs{ID: "run-kb2", ConnectorID: "conn-1", KbID: "kb-2", TaskType: "sync", Status: string(entity.TaskStatusRunning), FromBeginning: &fb0}).Error; err != nil {
		t.Fatalf("seed run-kb2: %v", err)
	}

	// Complete kb-1's old-scope run: successor must be a full scan, and marker
	// must remain pending for kb-2 with kb-1 marked satisfied.
	end1 := time.Now().UTC().Add(-time.Minute)
	nextKB1, err := syncDAO.CompleteSyncTask(ctx, SyncTaskContext{
		Task:          entity.SyncLogs{ID: "run-kb1", ConnectorID: "conn-1", KbID: "kb-1"},
		Connector:     entity.Connector{ID: "conn-1", Source: "confluence"},
		Knowledgebase: entity.Knowledgebase{ID: "kb-1"},
	}, end1, "", nil, 1, 1, 0, "")
	if err != nil {
		t.Fatalf("CompleteSyncTask kb-1: %v", err)
	}
	var succ1 entity.SyncLogs
	if err := scopeChangeDB.First(&succ1, "id = ?", nextKB1).Error; err != nil {
		t.Fatalf("load kb-1 successor: %v", err)
	}
	if fb, hasStart := taskWindow(succ1); fb != "1" || hasStart {
		t.Fatalf("kb-1 successor: from_beginning=%q poll_range_start set=%v, want full scan (1, false)", fb, hasStart)
	}
	stored, err := connDAO.GetByID(ctx, scopeChangeDB, "conn-1")
	if err != nil {
		t.Fatalf("reload connector: %v", err)
	}
	if !ConnectorConfigFlag(stored.Config, PendingConfluenceFullBackfillKey) {
		t.Fatalf("config = %v, want pending marker kept while kb-2 is unsatisfied", stored.Config)
	}
	if sat := connectorConfigStringSlice(stored.Config, PendingConfluenceFullBackfillSatisfiedKey); len(sat) != 1 || sat[0] != "kb-1" {
		t.Fatalf("satisfied kbs = %v, want [kb-1]", sat)
	}

	// Run and complete kb-1's full scan while kb-2 is still running: kb-1's
	// next successor must now be incremental (not a second full scan).
	if err := scopeChangeDB.Model(&entity.SyncLogs{}).Where("id = ?", nextKB1).Update("status", string(entity.TaskStatusRunning)).Error; err != nil {
		t.Fatalf("mark succ1 running: %v", err)
	}
	end1Full := time.Now().UTC()
	nextKB1Inc, err := syncDAO.CompleteSyncTask(ctx, SyncTaskContext{
		Task:          entity.SyncLogs{ID: nextKB1, ConnectorID: "conn-1", KbID: "kb-1"},
		Connector:     entity.Connector{ID: "conn-1", Source: "confluence"},
		Knowledgebase: entity.Knowledgebase{ID: "kb-1"},
	}, end1Full, "", nil, 2, 2, 0, "")
	if err != nil {
		t.Fatalf("CompleteSyncTask kb-1 full: %v", err)
	}
	var succ1Inc entity.SyncLogs
	if err := scopeChangeDB.First(&succ1Inc, "id = ?", nextKB1Inc).Error; err != nil {
		t.Fatalf("load kb-1 incremental successor: %v", err)
	}
	if fb, hasStart := taskWindow(succ1Inc); fb != "0" || !hasStart {
		t.Fatalf("kb-1 second successor: from_beginning=%q poll_range_start set=%v, want incremental (0, true)", fb, hasStart)
	}

	// Complete kb-2's old-scope run: successor must be a full scan, and now all
	// linked datasets are satisfied so both marker keys are cleared.
	nextKB2, err := syncDAO.CompleteSyncTask(ctx, SyncTaskContext{
		Task:          entity.SyncLogs{ID: "run-kb2", ConnectorID: "conn-1", KbID: "kb-2"},
		Connector:     entity.Connector{ID: "conn-1", Source: "confluence"},
		Knowledgebase: entity.Knowledgebase{ID: "kb-2"},
	}, end1, "", nil, 1, 1, 0, "")
	if err != nil {
		t.Fatalf("CompleteSyncTask kb-2: %v", err)
	}
	var succ2 entity.SyncLogs
	if err := scopeChangeDB.First(&succ2, "id = ?", nextKB2).Error; err != nil {
		t.Fatalf("load kb-2 successor: %v", err)
	}
	if fb, hasStart := taskWindow(succ2); fb != "1" || hasStart {
		t.Fatalf("kb-2 successor: from_beginning=%q poll_range_start set=%v, want full scan (1, false)", fb, hasStart)
	}
	stored, err = connDAO.GetByID(ctx, scopeChangeDB, "conn-1")
	if err != nil {
		t.Fatalf("reload connector after kb-2: %v", err)
	}
	if _, ok := stored.Config[PendingConfluenceFullBackfillKey]; ok {
		t.Fatalf("config = %v, want pending marker cleared after all datasets scheduled", stored.Config)
	}
	if _, ok := stored.Config[PendingConfluenceFullBackfillSatisfiedKey]; ok {
		t.Fatalf("config = %v, want satisfied kbs key cleared", stored.Config)
	}
}

func TestScheduleConnectorTasksHandlesClaimedTaskDuringPromotion(t *testing.T) {
	setupScopeChangeDB(t, "confluence")
	ctx := context.Background()
	connDAO := NewConnectorDAO()

	if err := scopeChangeDB.Model(&entity.Connector{}).Where("id = ?", "conn-1").Update("config", entity.ConnectorConfig{
		"wiki_base":                      "https://wiki.example.com",
		"index_mode":                     "page",
		"page_id":                        "B",
		PendingConfluenceFullBackfillKey: true,
	}).Error; err != nil {
		t.Fatalf("seed connector: %v", err)
	}
	fb0 := "0"
	start := time.Now().Add(-time.Hour)
	if err := scopeChangeDB.Create(&entity.SyncLogs{
		ID:             "sched-1",
		ConnectorID:    "conn-1",
		KbID:           "kb-1",
		TaskType:       "sync",
		Status:         string(entity.TaskStatusSchedule),
		FromBeginning:  &fb0,
		PollRangeStart: entity.NewFlexibleTime(&start),
	}).Error; err != nil {
		t.Fatalf("seed scheduled task: %v", err)
	}

	// Simulate a worker claiming sched-1 (SCHEDULE -> RUNNING) right before
	// scheduleConnectorTask's conditional promotion UPDATE runs.
	claimed := false
	const cbName = "test:claim_before_promotion_update"
	if err := scopeChangeDB.Callback().Update().Before("gorm:update").Register(cbName, func(tx *gorm.DB) {
		if claimed || tx.Statement.Table != "sync_logs" {
			return
		}
		claimed = true
		if err := tx.Session(&gorm.Session{NewDB: true}).Model(&entity.SyncLogs{}).
			Where("id = ?", "sched-1").
			Update("status", string(entity.TaskStatusRunning)).Error; err != nil {
			tx.AddError(err)
		}
	}); err != nil {
		t.Fatalf("register callback: %v", err)
	}
	t.Cleanup(func() { _ = scopeChangeDB.Callback().Update().Remove(cbName) })

	taskIDs, promotedIDs, err := ScopeConnectorForTest.ScheduleConnectorTasksWithPromoted(ctx, scopeChangeDB, "conn-1")
	if err != nil {
		t.Fatalf("ScheduleConnectorTasksWithPromoted: %v", err)
	}
	if !claimed {
		t.Fatal("callback did not fire")
	}
	if len(taskIDs) != 0 || len(promotedIDs) != 0 {
		t.Fatalf("taskIDs=%v promotedIDs=%v, want empty when worker claimed row before promotion", taskIDs, promotedIDs)
	}
	var row entity.SyncLogs
	if err := scopeChangeDB.First(&row, "id = ?", "sched-1").Error; err != nil {
		t.Fatalf("reload sched-1: %v", err)
	}
	if row.Status != string(entity.TaskStatusRunning) {
		t.Fatalf("sched-1 status = %q, want RUNNING", row.Status)
	}
	if fb, _ := taskWindow(row); fb != "0" {
		t.Fatalf("sched-1 from_beginning = %q, want 0 (unmodified)", fb)
	}
	stored, err := connDAO.GetByID(ctx, scopeChangeDB, "conn-1")
	if err != nil {
		t.Fatalf("reload connector: %v", err)
	}
	if !ConnectorConfigFlag(stored.Config, PendingConfluenceFullBackfillKey) {
		t.Fatalf("config = %v, want pending marker preserved when promotion did not match", stored.Config)
	}
	if sat := connectorConfigStringSlice(stored.Config, PendingConfluenceFullBackfillSatisfiedKey); len(sat) != 0 {
		t.Fatalf("satisfied kbs = %v, want empty", sat)
	}
}

func TestScheduleConnectorTasksTracksBackfillPerDataset(t *testing.T) {
	setupScopeChangeDB(t, "confluence")
	ctx := context.Background()
	connDAO := NewConnectorDAO()

	if err := scopeChangeDB.Create(&entity.Knowledgebase{ID: "kb-2", TenantID: "t", Name: "kb-2"}).Error; err != nil {
		t.Fatalf("seed kb-2: %v", err)
	}
	if err := scopeChangeDB.Create(&entity.Connector2Kb{ID: "m2", ConnectorID: "conn-1", KbID: "kb-2"}).Error; err != nil {
		t.Fatalf("seed mapping kb-2: %v", err)
	}
	end := time.Now().Add(-2 * time.Hour)
	if err := scopeChangeDB.Create(&entity.SyncLogs{ID: "done-kb2", ConnectorID: "conn-1", KbID: "kb-2", TaskType: "sync", Status: string(entity.TaskStatusDone), PollRangeEnd: entity.NewFlexibleTime(&end)}).Error; err != nil {
		t.Fatalf("seed done-kb2: %v", err)
	}
	fb0 := "0"
	if err := scopeChangeDB.Create(&entity.SyncLogs{ID: "run-kb2", ConnectorID: "conn-1", KbID: "kb-2", TaskType: "sync", Status: string(entity.TaskStatusRunning), FromBeginning: &fb0}).Error; err != nil {
		t.Fatalf("seed run-kb2: %v", err)
	}
	if err := scopeChangeDB.Model(&entity.Connector{}).Where("id = ?", "conn-1").Update("config", entity.ConnectorConfig{
		"wiki_base":                      "https://wiki.example.com",
		"index_mode":                     "page",
		"page_id":                        "B",
		PendingConfluenceFullBackfillKey: true,
	}).Error; err != nil {
		t.Fatalf("seed connector: %v", err)
	}

	// First schedule: kb-1 gets a full scan; kb-2 is running so marker stays
	// with kb-1 recorded as satisfied.
	ids, err := ScopeConnectorForTest.ScheduleConnectorTasks(ctx, scopeChangeDB, "conn-1")
	if err != nil {
		t.Fatalf("first schedule: %v", err)
	}
	tasks := scheduledSyncTasks(t, ids)
	if len(tasks) != 1 || tasks[0].KbID != "kb-1" {
		t.Fatalf("first schedule tasks = %+v, want 1 task for kb-1", tasks)
	}
	if fb, hasStart := taskWindow(tasks[0]); fb != "1" || hasStart {
		t.Fatalf("kb-1 first schedule: from_beginning=%q poll_range_start set=%v, want full scan", fb, hasStart)
	}

	// Complete kb-1's full scan while kb-2 is still running.
	newEnd := time.Now().Add(-time.Minute)
	if err := scopeChangeDB.Model(&entity.SyncLogs{}).Where("id = ?", tasks[0].ID).Updates(map[string]any{
		"status":         string(entity.TaskStatusDone),
		"poll_range_end": entity.NewFlexibleTime(&newEnd),
	}).Error; err != nil {
		t.Fatalf("mark kb-1 full scan done: %v", err)
	}

	// Second schedule while kb-2 is still running: kb-1 must NOT be forced into
	// another full scan.
	ids, err = ScopeConnectorForTest.ScheduleConnectorTasks(ctx, scopeChangeDB, "conn-1")
	if err != nil {
		t.Fatalf("second schedule: %v", err)
	}
	tasks = scheduledSyncTasks(t, ids)
	if len(tasks) != 1 || tasks[0].KbID != "kb-1" {
		t.Fatalf("second schedule tasks = %+v, want 1 task for kb-1", tasks)
	}
	if fb, hasStart := taskWindow(tasks[0]); fb != "0" || !hasStart {
		t.Fatalf("kb-1 second schedule: from_beginning=%q poll_range_start set=%v, want incremental (0, true)", fb, hasStart)
	}

	// Once kb-2 stops running, scheduling gives kb-2 its full scan and clears
	// the marker.
	if err := scopeChangeDB.Model(&entity.SyncLogs{}).Where("id = ?", "run-kb2").Update("status", string(entity.TaskStatusCancel)).Error; err != nil {
		t.Fatalf("cancel run-kb2: %v", err)
	}
	ids, err = ScopeConnectorForTest.ScheduleConnectorTasks(ctx, scopeChangeDB, "conn-1")
	if err != nil {
		t.Fatalf("third schedule: %v", err)
	}
	var kb2Task entity.SyncLogs
	if err := scopeChangeDB.Where("id IN ? AND kb_id = ?", ids, "kb-2").First(&kb2Task).Error; err != nil {
		t.Fatalf("load kb-2 task: %v", err)
	}
	if fb, hasStart := taskWindow(kb2Task); fb != "1" || hasStart {
		t.Fatalf("kb-2 task: from_beginning=%q poll_range_start set=%v, want full scan (1, false)", fb, hasStart)
	}
	stored, err := connDAO.GetByID(ctx, scopeChangeDB, "conn-1")
	if err != nil {
		t.Fatalf("reload connector: %v", err)
	}
	if _, ok := stored.Config[PendingConfluenceFullBackfillKey]; ok {
		t.Fatalf("config = %v, want pending marker cleared", stored.Config)
	}
	if _, ok := stored.Config[PendingConfluenceFullBackfillSatisfiedKey]; ok {
		t.Fatalf("config = %v, want satisfied kbs cleared", stored.Config)
	}
}

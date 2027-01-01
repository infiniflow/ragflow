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
	"errors"
	"testing"
	"time"

	"ragflow/internal/dao"
	"ragflow/internal/entity"

	"gorm.io/gorm"
)

func TestConfluenceSyncScopeChanged(t *testing.T) {
	base := map[string]any{"wiki_base": "https://wiki.example.com", "index_mode": "page", "page_id": "A", "space": "OLD"}
	cases := []struct {
		name string
		next map[string]any
		want bool
	}{
		{"same scope, new batch size", map[string]any{"wiki_base": "https://wiki.example.com/", "index_mode": "page", "page_id": "A", "batch_size": 10}, false},
		{"same scope, new credentials", map[string]any{"wiki_base": "https://wiki.example.com", "index_mode": "PAGE", "page_id": "A", "credentials": map[string]any{"confluence_username": "u2"}}, false},
		{"unused space differs in page mode", map[string]any{"wiki_base": "https://wiki.example.com", "index_mode": "page", "page_id": "A", "space": "NEW"}, false},
		{"different page", map[string]any{"wiki_base": "https://wiki.example.com", "index_mode": "page", "page_id": "B"}, true},
		{"recursive toggle", map[string]any{"wiki_base": "https://wiki.example.com", "index_mode": "page", "page_id": "A", "index_recursively": true}, true},
		{"different index mode", map[string]any{"wiki_base": "https://wiki.example.com", "index_mode": "everything"}, true},
		{"different wiki", map[string]any{"wiki_base": "https://other.example.com", "index_mode": "page", "page_id": "A"}, true},
		{"custom cql", map[string]any{"wiki_base": "https://wiki.example.com", "index_mode": "page", "page_id": "A", "cql_query": "type=page and label=x"}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := dao.ConfluenceSyncScopeChanged(base, tc.next); got != tc.want {
				t.Fatalf("confluenceSyncScopeChanged = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestUpdateConnectorConfluenceScopeChangeStartsFullSync(t *testing.T) {
	for _, tc := range []struct {
		name     string
		pageID   string
		wantFull bool
	}{
		{"scope changed", "B", true},
		{"scope unchanged", "A", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := setupServiceTestDB(t)
			pushServiceDB(t, db)
			if err := db.AutoMigrate(&entity.Connector{}, &entity.Connector2Kb{}, &entity.Knowledgebase{}, &entity.SyncLogs{}); err != nil {
				t.Fatalf("migrate connector tables: %v", err)
			}
			if err := db.Create(&entity.Connector{
				ID: "conn-1", TenantID: "user-1", Name: "conn-1", Source: "confluence", InputType: "poll",
				Config: entity.ConnectorConfig{"wiki_base": "https://wiki.example.com", "index_mode": "page", "page_id": "A"},
				Status: string(entity.TaskStatusDone), TimeoutSecs: 60,
			}).Error; err != nil {
				t.Fatalf("insert connector: %v", err)
			}
			if err := db.Create(&entity.Knowledgebase{ID: "kb-1", TenantID: "user-1", Name: "kb-1", CreatedBy: "user-1", EmbdID: "embd"}).Error; err != nil {
				t.Fatalf("insert kb: %v", err)
			}
			if err := db.Create(&entity.Connector2Kb{ID: "conn-1-kb-1", ConnectorID: "conn-1", KbID: "kb-1", AutoParse: "1"}).Error; err != nil {
				t.Fatalf("insert connector2kb: %v", err)
			}
			end := time.Now().Add(-2 * time.Hour)
			fb := "1"
			if err := db.Create(&entity.SyncLogs{ID: "done-1", ConnectorID: "conn-1", KbID: "kb-1", TaskType: "sync", Status: string(entity.TaskStatusDone), FromBeginning: &fb, PollRangeEnd: entity.NewFlexibleTime(&end)}).Error; err != nil {
				t.Fatalf("insert done task: %v", err)
			}

			publisher := &fakeSyncerTaskPublisher{}
			previousPublisher := getSyncerTaskPublisher
			getSyncerTaskPublisher = func() (syncTaskPublisher, bool) { return publisher, true }
			t.Cleanup(func() { getSyncerTaskPublisher = previousPublisher })

			_, _, err := NewConnectorService().UpdateConnector(serviceTestContext(t, "user-1", "user-1"), "conn-1", &UpdateConnectorRequest{
				Config:     entity.JSONMap{"wiki_base": "https://wiki.example.com", "index_mode": "page", "page_id": tc.pageID},
				Reschedule: true,
			})
			if err != nil {
				t.Fatalf("UpdateConnector error: %v", err)
			}
			var tasks []entity.SyncLogs
			if err := db.Where("connector_id = ? AND status = ?", "conn-1", string(entity.TaskStatusSchedule)).Find(&tasks).Error; err != nil {
				t.Fatalf("load scheduled tasks: %v", err)
			}
			if len(tasks) != 1 {
				t.Fatalf("scheduled tasks = %d, want 1", len(tasks))
			}
			got := ""
			if tasks[0].FromBeginning != nil {
				got = *tasks[0].FromBeginning
			}
			hasStart := tasks[0].PollRangeStart != nil && !tasks[0].PollRangeStart.Time().IsZero()
			if tc.wantFull && (got != "1" || hasStart) {
				t.Fatalf("after scope change: from_beginning=%q poll_range_start set=%v, want full scan", got, hasStart)
			}
			if !tc.wantFull && (got != "0" || !hasStart) {
				t.Fatalf("without scope change: from_beginning=%q poll_range_start set=%v, want incremental", got, hasStart)
			}
		})
	}
}

func TestUpdateConnectorRetryAfterScopeChangeSchedulingFailureStartsFullSync(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	if err := db.AutoMigrate(&entity.Connector{}, &entity.Connector2Kb{}, &entity.Knowledgebase{}, &entity.SyncLogs{}); err != nil {
		t.Fatalf("migrate connector tables: %v", err)
	}
	if err := db.Create(&entity.Connector{
		ID: "conn-1", TenantID: "user-1", Name: "conn-1", Source: "confluence", InputType: "poll",
		Config: entity.ConnectorConfig{"wiki_base": "https://wiki.example.com", "index_mode": "page", "page_id": "A"},
		Status: string(entity.TaskStatusDone), TimeoutSecs: 60,
	}).Error; err != nil {
		t.Fatalf("insert connector: %v", err)
	}
	if err := db.Create(&entity.Knowledgebase{ID: "kb-1", TenantID: "user-1", Name: "kb-1", CreatedBy: "user-1", EmbdID: "embd"}).Error; err != nil {
		t.Fatalf("insert kb: %v", err)
	}
	if err := db.Create(&entity.Connector2Kb{ID: "conn-1-kb-1", ConnectorID: "conn-1", KbID: "kb-1", AutoParse: "1"}).Error; err != nil {
		t.Fatalf("insert connector2kb: %v", err)
	}
	end := time.Now().Add(-2 * time.Hour)
	fb := "1"
	if err := db.Create(&entity.SyncLogs{ID: "done-1", ConnectorID: "conn-1", KbID: "kb-1", TaskType: "sync", Status: string(entity.TaskStatusDone), FromBeginning: &fb, PollRangeEnd: entity.NewFlexibleTime(&end)}).Error; err != nil {
		t.Fatalf("insert done task: %v", err)
	}

	publisher := &fakeSyncerTaskPublisher{}
	previousPublisher := getSyncerTaskPublisher
	getSyncerTaskPublisher = func() (syncTaskPublisher, bool) { return publisher, true }
	t.Cleanup(func() { getSyncerTaskPublisher = previousPublisher })

	// Fail scheduling after the new scope has been saved.
	if err := db.Callback().Create().Before("gorm:create").Register("test:fail_sync_log_insert", func(tx *gorm.DB) {
		if tx.Statement.Table == "sync_logs" {
			tx.AddError(errors.New("injected scheduling failure"))
		}
	}); err != nil {
		t.Fatalf("register callback: %v", err)
	}

	ctx := serviceTestContext(t, "user-1", "user-1")
	newConfig := entity.JSONMap{"wiki_base": "https://wiki.example.com", "index_mode": "page", "page_id": "B"}
	if _, _, err := NewConnectorService().UpdateConnector(ctx, "conn-1", &UpdateConnectorRequest{Config: newConfig, Reschedule: true}); err == nil {
		t.Fatal("UpdateConnector error = nil, want the injected scheduling failure")
	}
	if err := db.Callback().Create().Remove("test:fail_sync_log_insert"); err != nil {
		t.Fatalf("remove callback: %v", err)
	}

	var stored entity.Connector
	if err := db.Where("id = ?", "conn-1").First(&stored).Error; err != nil {
		t.Fatalf("load connector: %v", err)
	}
	if stored.Config["page_id"] != "B" {
		t.Fatalf("stored page_id = %v, want the new scope B", stored.Config["page_id"])
	}
	if pending, _ := stored.Config[dao.PendingConfluenceFullBackfillKey].(bool); !pending {
		t.Fatalf("stored config = %v, want the pending full backfill marker saved with the new scope", stored.Config)
	}

	// Retrying the identical request no longer sees a scope change, but the
	// persisted marker must still force a full scan.
	if _, _, err := NewConnectorService().UpdateConnector(ctx, "conn-1", &UpdateConnectorRequest{
		Config:     entity.JSONMap{"wiki_base": "https://wiki.example.com", "index_mode": "page", "page_id": "B"},
		Reschedule: true,
	}); err != nil {
		t.Fatalf("retry UpdateConnector error: %v", err)
	}
	var tasks []entity.SyncLogs
	if err := db.Where("connector_id = ? AND status = ? AND task_type = ?", "conn-1", string(entity.TaskStatusSchedule), "sync").Find(&tasks).Error; err != nil {
		t.Fatalf("load scheduled tasks: %v", err)
	}
	if len(tasks) != 1 {
		t.Fatalf("scheduled tasks = %d, want 1", len(tasks))
	}
	got := ""
	if tasks[0].FromBeginning != nil {
		got = *tasks[0].FromBeginning
	}
	hasStart := tasks[0].PollRangeStart != nil && !tasks[0].PollRangeStart.Time().IsZero()
	if got != "1" || hasStart {
		t.Fatalf("retry after scheduling failure: from_beginning=%q poll_range_start set=%v, want full scan", got, hasStart)
	}

	if err := db.Where("id = ?", "conn-1").First(&stored).Error; err != nil {
		t.Fatalf("reload connector: %v", err)
	}
	if _, ok := stored.Config[dao.PendingConfluenceFullBackfillKey]; ok {
		t.Fatalf("stored config = %v, want the pending marker cleared after the full scan was scheduled", stored.Config)
	}
}

func TestCreateConnectorStripsServerOwnedBackfillKeys(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	if err := db.AutoMigrate(&entity.Connector{}); err != nil {
		t.Fatalf("migrate connector: %v", err)
	}

	created, err := NewConnectorService().CreateConnector(serviceTestContext(t, "user-1", "user-1"), &CreateConnectorRequest{
		Name:   "confluence-1",
		Source: "confluence",
		Config: entity.JSONMap{
			"wiki_base":                          "https://wiki.example.com",
			"index_mode":                         "page",
			"page_id":                            "A",
			dao.PendingConfluenceFullBackfillKey: true,
			dao.PendingConfluenceFullBackfillSatisfiedKey: []string{"kb-1"},
		},
	})
	if err != nil {
		t.Fatalf("CreateConnector error: %v", err)
	}
	if _, ok := created.Config[dao.PendingConfluenceFullBackfillKey]; ok {
		t.Fatalf("created config = %v, want server-owned pending key stripped", created.Config)
	}
	if _, ok := created.Config[dao.PendingConfluenceFullBackfillSatisfiedKey]; ok {
		t.Fatalf("created config = %v, want server-owned satisfied key stripped", created.Config)
	}

	var stored entity.Connector
	if err := db.First(&stored, "id = ?", created.ID).Error; err != nil {
		t.Fatalf("load stored connector: %v", err)
	}
	if _, ok := stored.Config[dao.PendingConfluenceFullBackfillKey]; ok {
		t.Fatalf("stored config = %v, want server-owned pending key stripped", stored.Config)
	}
	if _, ok := stored.Config[dao.PendingConfluenceFullBackfillSatisfiedKey]; ok {
		t.Fatalf("stored config = %v, want server-owned satisfied key stripped", stored.Config)
	}
}

func TestUpdateConnectorPromotedResumedTaskDeletesCheckpoint(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	if err := db.AutoMigrate(&entity.Connector{}, &entity.Connector2Kb{}, &entity.Knowledgebase{}, &entity.SyncLogs{}); err != nil {
		t.Fatalf("migrate connector tables: %v", err)
	}
	if err := db.Create(&entity.Connector{
		ID: "conn-1", TenantID: "user-1", Name: "conn-1", Source: "confluence", InputType: "poll",
		Config: entity.ConnectorConfig{"wiki_base": "https://wiki.example.com", "index_mode": "page", "page_id": "A"},
		Status: string(entity.TaskStatusSchedule), TimeoutSecs: 60,
	}).Error; err != nil {
		t.Fatalf("insert connector: %v", err)
	}
	if err := db.Create(&entity.Knowledgebase{ID: "kb-1", TenantID: "user-1", Name: "kb-1", CreatedBy: "user-1", EmbdID: "embd"}).Error; err != nil {
		t.Fatalf("insert kb: %v", err)
	}
	if err := db.Create(&entity.Connector2Kb{ID: "conn-1-kb-1", ConnectorID: "conn-1", KbID: "kb-1", AutoParse: "1"}).Error; err != nil {
		t.Fatalf("insert connector2kb: %v", err)
	}
	// Seed a resumed failed incremental task that is currently queued.
	fb0 := "0"
	start := time.Now().Add(-2 * time.Hour)
	if err := db.Create(&entity.SyncLogs{
		ID:             "resumed-inc-1",
		ConnectorID:    "conn-1",
		KbID:           "kb-1",
		TaskType:       "sync",
		Status:         string(entity.TaskStatusSchedule),
		FromBeginning:  &fb0,
		PollRangeStart: entity.NewFlexibleTime(&start),
	}).Error; err != nil {
		t.Fatalf("insert resumed task: %v", err)
	}

	publisher := &fakeSyncerTaskPublisher{}
	previousPublisher := getSyncerTaskPublisher
	getSyncerTaskPublisher = func() (syncTaskPublisher, bool) { return publisher, true }
	t.Cleanup(func() { getSyncerTaskPublisher = previousPublisher })

	deleter := &fakeSyncCheckpointLoader{}
	previousDeleter := getSyncCheckpointDeleter
	getSyncCheckpointDeleter = func() (syncCheckpointDeleter, bool) { return deleter, true }
	t.Cleanup(func() { getSyncCheckpointDeleter = previousDeleter })

	_, _, err := NewConnectorService().UpdateConnector(serviceTestContext(t, "user-1", "user-1"), "conn-1", &UpdateConnectorRequest{
		Config: entity.JSONMap{"wiki_base": "https://wiki.example.com", "index_mode": "page", "page_id": "B"},
		Status: string(entity.TaskStatusSchedule),
	})
	if err != nil {
		t.Fatalf("UpdateConnector error: %v", err)
	}

	var task entity.SyncLogs
	if err := db.First(&task, "id = ?", "resumed-inc-1").Error; err != nil {
		t.Fatalf("reload resumed task: %v", err)
	}
	if task.FromBeginning == nil || *task.FromBeginning != "1" {
		t.Fatalf("from_beginning = %v, want 1", task.FromBeginning)
	}
	if task.PollRangeStart != nil && !task.PollRangeStart.Time().IsZero() {
		t.Fatalf("poll_range_start = %v, want nil", task.PollRangeStart)
	}
	if len(deleter.deletedIDs) != 1 || deleter.deletedIDs[0] != "resumed-inc-1" {
		t.Fatalf("deleted checkpoint IDs = %v, want [resumed-inc-1]", deleter.deletedIDs)
	}
}

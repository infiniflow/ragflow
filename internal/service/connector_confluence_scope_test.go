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

	"ragflow/internal/entity"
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
			if got := confluenceSyncScopeChanged(base, tc.next); got != tc.want {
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

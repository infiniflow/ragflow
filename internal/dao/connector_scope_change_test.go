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
	db := setupConnectorTestDB(t)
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
	ids, err := NewConnectorDAO().ScheduleConnectorTasksFromBeginning(context.Background(), scopeChangeDB, "conn-1")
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
	ids, err := NewConnectorDAO().ScheduleConnectorTasks(context.Background(), scopeChangeDB, "conn-1")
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
			ids, err := NewConnectorDAO().ScheduleConnectorTasks(context.Background(), scopeChangeDB, "conn-1")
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
	ids, err := NewConnectorDAO().ScheduleConnectorTasks(context.Background(), scopeChangeDB, "conn-1")
	if err != nil {
		t.Fatalf("schedule: %v", err)
	}
	tasks := scheduledSyncTasks(t, ids)
	got, hasStart := taskWindow(tasks[0])
	if got != "0" || !hasStart {
		t.Fatalf("from_beginning=%q poll_range_start set=%v, want incremental (0, true)", got, hasStart)
	}
}

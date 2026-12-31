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

	"ragflow/internal/entity"
)

func TestScheduleRestartsCanceledPromotedTaskWithOlderCreateTime(t *testing.T) {
	done := setupScopeChangeDB(t, "confluence")
	doneAt := time.Now().Add(-time.Hour).UnixMilli()
	if err := scopeChangeDB.Model(done).UpdateColumn("create_time", doneAt).Error; err != nil {
		t.Fatalf("date done task: %v", err)
	}
	done.CreateTime = &doneAt
	earlier := *done.CreateTime - 1000
	fb := "0"
	if err := scopeChangeDB.Create(&entity.SyncLogs{ID: "old-fail", ConnectorID: "conn-1", KbID: "kb-1", TaskType: "sync", Status: string(entity.TaskStatusFail), FromBeginning: &fb}).Error; err != nil {
		t.Fatalf("seed failed task: %v", err)
	}
	if err := scopeChangeDB.Model(&entity.SyncLogs{}).Where("id = ?", "old-fail").UpdateColumn("create_time", earlier).Error; err != nil {
		t.Fatalf("stamp failed task: %v", err)
	}
	if err := ScopeConnectorForTest.ResumeFailedSyncTask(context.Background(), scopeChangeDB, "conn-1", "kb-1", "old-fail"); err != nil {
		t.Fatalf("resume: %v", err)
	}

	// A scope change leaves a pending backfill, and scheduling promotes the resumed incremental task.
	if err := scopeChangeDB.Model(&entity.Connector{}).Where("id = ?", "conn-1").Update("config", entity.ConnectorConfig{"index_mode": "page", "page_id": "B", "pending_full_backfill": true}).Error; err != nil {
		t.Fatalf("set marker: %v", err)
	}
	_, promoted, err := ScopeConnectorForTest.ScheduleConnectorTasksWithPromoted(context.Background(), scopeChangeDB, "conn-1")
	if err != nil {
		t.Fatalf("schedule promote: %v", err)
	}
	if len(promoted) != 1 || promoted[0] != "old-fail" {
		t.Fatalf("promoted=%v, want [old-fail]", promoted)
	}

	if err := scopeChangeDB.Model(&entity.SyncLogs{}).Where("id = ?", "old-fail").Update("status", string(entity.TaskStatusCancel)).Error; err != nil {
		t.Fatalf("cancel: %v", err)
	}
	ids, err := ScopeConnectorForTest.ScheduleConnectorTasks(context.Background(), scopeChangeDB, "conn-1")
	if err != nil {
		t.Fatalf("reschedule: %v", err)
	}
	tasks := scheduledSyncTasks(t, ids)
	if len(tasks) != 1 {
		t.Fatalf("scheduled %d tasks, want 1", len(tasks))
	}
	got, hasStart := taskWindow(tasks[0])
	if got != "1" || hasStart {
		t.Fatalf("replacement from_beginning=%q poll_range_start set=%v, want full scan", got, hasStart)
	}
}

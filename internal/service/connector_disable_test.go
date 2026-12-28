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

//go:build !desktop

package service

import (
	"context"
	"testing"

	"ragflow/internal/dao"
	"ragflow/internal/entity"
)

// Disable cancels the active logs and latches the connector CANCEL; a failed
// task keeps its FAIL row so the user can resume it later, and a settled task
// is left alone.
func TestCancelConnectorTasksCancelsActiveLogsOnly(t *testing.T) {
	testDB := setupServiceTestDB(t)
	if err := testDB.AutoMigrate(&entity.Connector{}, &entity.SyncLogs{}); err != nil {
		t.Fatalf("migrate connector tables: %v", err)
	}
	pushServiceDB(t, testDB)

	if err := testDB.Create(&entity.Connector{ID: "conn-1", TenantID: "tenant-1", Name: "connector", Source: "s3", Config: entity.ConnectorConfig{}, Status: dao.SyncStatusRunning}).Error; err != nil {
		t.Fatalf("seed connector: %v", err)
	}
	want := map[string]string{
		"task-schedule": dao.SyncStatusCancel,
		"task-running":  dao.SyncStatusCancel,
		"task-fail":     dao.SyncStatusFail,
		"task-done":     dao.SyncStatusDone,
	}
	for taskID, status := range map[string]string{
		"task-schedule": dao.SyncStatusSchedule,
		"task-running":  dao.SyncStatusRunning,
		"task-fail":     dao.SyncStatusFail,
		"task-done":     dao.SyncStatusDone,
	} {
		if err := testDB.Create(&entity.SyncLogs{ID: taskID, ConnectorID: "conn-1", KbID: "kb-1", TaskType: dao.TaskTypeSync, Status: status}).Error; err != nil {
			t.Fatalf("seed task %s: %v", taskID, err)
		}
	}

	if err := NewConnectorService().cancelConnectorTasks(context.Background(), "conn-1"); err != nil {
		t.Fatalf("cancelConnectorTasks: %v", err)
	}

	var connector entity.Connector
	if err := testDB.First(&connector, "id = ?", "conn-1").Error; err != nil {
		t.Fatalf("load connector: %v", err)
	}
	if connector.Status != dao.SyncStatusCancel {
		t.Fatalf("connector status = %s, want cancel", connector.Status)
	}
	for taskID, wantStatus := range want {
		var task entity.SyncLogs
		if err := testDB.First(&task, "id = ?", taskID).Error; err != nil {
			t.Fatalf("load task %s: %v", taskID, err)
		}
		if task.Status != wantStatus {
			t.Fatalf("task %s status = %s, want %s", taskID, task.Status, wantStatus)
		}
	}
}

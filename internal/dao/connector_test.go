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
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"ragflow/internal/entity"
)

// setupConnectorTestDB initializes an in-memory SQLite database for Connector DAO tests.
func setupConnectorTestDB(t *testing.T) *gorm.DB {
	t.Helper()

	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.NewReplacer("/", "_", " ", "_").Replace(t.Name()))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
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

	got, err := NewConnectorDAO().ListByDatasetIDTx(context.Background(), db, "dataset-1")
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

// TestResumeFailedSyncTaskRejectsDisabledConnector covers a disabled connector
// (status CANCEL) whose failed sync task is resumed: the resume must not
// reopen the scheduler gate by mirroring SCHEDULE onto the connector.
func TestResumeFailedSyncTaskRejectsDisabledConnector(t *testing.T) {
	for _, status := range []string{string(entity.TaskStatusCancel), "CANCEL", "cancel"} {
		t.Run(status, func(t *testing.T) {
			db := setupConnectorTestDB(t)
			if err := db.AutoMigrate(&entity.SyncLogs{}); err != nil {
				t.Fatalf("migrate sync logs: %v", err)
			}
			if err := db.Create(&entity.Connector{
				ID:       "connector-disabled",
				TenantID: "tenant-1",
				Name:     "disabled",
				Source:   "s3",
				Status:   status,
				Config:   entity.ConnectorConfig{},
			}).Error; err != nil {
				t.Fatalf("create connector: %v", err)
			}
			if err := db.Create(&entity.SyncLogs{
				ID:          "task-1",
				ConnectorID: "connector-disabled",
				KbID:        "kb-1",
				TaskType:    connectorTaskTypeSync,
				Status:      string(entity.TaskStatusFail),
				ErrorCount:  2,
			}).Error; err != nil {
				t.Fatalf("create sync task: %v", err)
			}

			err := NewConnectorDAO().ResumeFailedSyncTask(context.Background(), db, "connector-disabled", "kb-1", "task-1")
			if !errors.Is(err, ErrConnectorDisabled) {
				t.Fatalf("error = %v, want ErrConnectorDisabled", err)
			}

			var task entity.SyncLogs
			if err := db.First(&task, "id = ?", "task-1").Error; err != nil {
				t.Fatalf("load task: %v", err)
			}
			if task.Status != string(entity.TaskStatusFail) {
				t.Fatalf("task status = %q, want %q", task.Status, entity.TaskStatusFail)
			}
			var connector entity.Connector
			if err := db.First(&connector, "id = ?", "connector-disabled").Error; err != nil {
				t.Fatalf("load connector: %v", err)
			}
			if connector.Status != status {
				t.Fatalf("connector status = %q, want %q", connector.Status, status)
			}
		})
	}
}

// TestResumeFailedSyncTaskSchedulesEnabledConnector keeps the resume path
// working for an enabled connector.
func TestResumeFailedSyncTaskSchedulesEnabledConnector(t *testing.T) {
	db := setupConnectorTestDB(t)
	if err := db.AutoMigrate(&entity.SyncLogs{}); err != nil {
		t.Fatalf("migrate sync logs: %v", err)
	}
	if err := db.Create(&entity.Connector{
		ID:       "connector-enabled",
		TenantID: "tenant-1",
		Name:     "enabled",
		Source:   "s3",
		Status:   string(entity.TaskStatusFail),
		Config:   entity.ConnectorConfig{},
	}).Error; err != nil {
		t.Fatalf("create connector: %v", err)
	}
	if err := db.Create(&entity.SyncLogs{
		ID:          "task-1",
		ConnectorID: "connector-enabled",
		KbID:        "kb-1",
		TaskType:    connectorTaskTypeSync,
		Status:      string(entity.TaskStatusFail),
		ErrorCount:  2,
	}).Error; err != nil {
		t.Fatalf("create sync task: %v", err)
	}

	if err := NewConnectorDAO().ResumeFailedSyncTask(context.Background(), db, "connector-enabled", "kb-1", "task-1"); err != nil {
		t.Fatalf("ResumeFailedSyncTask error: %v", err)
	}

	var task entity.SyncLogs
	if err := db.First(&task, "id = ?", "task-1").Error; err != nil {
		t.Fatalf("load task: %v", err)
	}
	if task.Status != string(entity.TaskStatusSchedule) {
		t.Fatalf("task status = %q, want %q", task.Status, entity.TaskStatusSchedule)
	}
	var connector entity.Connector
	if err := db.First(&connector, "id = ?", "connector-enabled").Error; err != nil {
		t.Fatalf("load connector: %v", err)
	}
	if connector.Status != string(entity.TaskStatusSchedule) {
		t.Fatalf("connector status = %q, want %q", connector.Status, entity.TaskStatusSchedule)
	}
}

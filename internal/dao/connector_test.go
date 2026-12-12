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
	"ragflow/internal/testutil"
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

	err := NewConnectorDAO().ResumeFailedSyncTask(context.Background(), db, "conn-1", "kb-1", "task-1")
	if !errors.Is(err, ErrConnectorDisabled) {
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

	if err := NewConnectorDAO().ResumeFailedSyncTask(context.Background(), db, "conn-1", "kb-1", "task-1"); err != nil {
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

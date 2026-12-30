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
	"testing"

	"gorm.io/gorm"

	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/transaction"
)

func TestSyncDeletedFilesEnabled(t *testing.T) {
	if !dao.SyncDeletedFilesEnabled("filesystem", nil) {
		t.Fatal("filesystem sources must always remove vanished documents")
	}
	if dao.SyncDeletedFilesEnabled("s3", nil) {
		t.Fatal("other connectors must keep their explicit setting (default off)")
	}
	if !dao.SyncDeletedFilesEnabled("s3", map[string]interface{}{"sync_deleted_files": true}) {
		t.Fatal("explicit bool setting must enable pruning")
	}
	if !dao.SyncDeletedFilesEnabled("s3", map[string]interface{}{"sync_deleted_files": "true"}) {
		t.Fatal("string setting must enable pruning")
	}
}

// seedPruneSource inserts a connector bound to one dataset.
func seedPruneSource(t *testing.T, db *gorm.DB, connectorID, source string, config entity.ConnectorConfig) {
	t.Helper()
	if err := db.Create(&entity.Knowledgebase{
		ID:           "kb-" + connectorID,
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
	if err := db.Create(&entity.Connector{
		ID:        connectorID,
		TenantID:  "tenant-1",
		UserID:    "user-1",
		Name:      connectorID,
		Source:    source,
		InputType: "poll",
		Config:    config,
		Status:    "schedule",
	}).Error; err != nil {
		t.Fatalf("create connector: %v", err)
	}
	if err := db.Create(&entity.Connector2Kb{
		ID:          "link-" + connectorID,
		ConnectorID: connectorID,
		KbID:        "kb-" + connectorID,
		AutoParse:   "1",
		ImportMode:  "reference",
	}).Error; err != nil {
		t.Fatalf("create link: %v", err)
	}
}

// scheduledTaskTypes returns the task types a connector's scheduled rows carry.
func scheduledTaskTypes(t *testing.T, db *gorm.DB, connectorID string) map[string]bool {
	t.Helper()
	var rows []entity.SyncLogs
	if err := db.Where("connector_id = ?", connectorID).Find(&rows).Error; err != nil {
		t.Fatalf("list sync logs: %v", err)
	}
	types := make(map[string]bool, len(rows))
	for _, row := range rows {
		types[row.TaskType] = true
	}
	return types
}

// A filesystem source never writes sync_deleted_files into its config. It still
// needs the PRUNE task: documents are keyed by inode, so an editor's atomic
// save, a rename on Windows, or a remount produces a new document ID and the
// old row stays in the dataset until a prune removes it.
func TestScheduleConnectorTasksEnablesPruneForFilesystem(t *testing.T) {
	db := dao.SetupSyncTaskTestDB(t)
	if err := db.AutoMigrate(&entity.Connector{}, &entity.Connector2Kb{}, &entity.Knowledgebase{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	seedPruneSource(t, db, "conn-fs", "filesystem", entity.ConnectorConfig{"root": "/tmp/notes"})

	if _, err := transaction.ScheduleConnectorTasks(context.Background(), db, "conn-fs"); err != nil {
		t.Fatalf("schedule: %v", err)
	}
	types := scheduledTaskTypes(t, db, "conn-fs")
	if !types[dao.TaskTypeSync] || !types[dao.TaskTypePrune] {
		t.Fatalf("scheduled task types = %v, want sync and prune for a filesystem source", types)
	}
}

// Other connectors still need the explicit switch: an absent setting keeps them
// sync-only, and a set one adds the prune task.
func TestScheduleConnectorTasksKeepsPruneOptInForOtherSources(t *testing.T) {
	cases := []struct {
		name   string
		config entity.ConnectorConfig
		want   bool
	}{
		{"default off", entity.ConnectorConfig{}, false},
		{"explicit true", entity.ConnectorConfig{"sync_deleted_files": true}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			db := dao.SetupSyncTaskTestDB(t)
			if err := db.AutoMigrate(&entity.Connector{}, &entity.Connector2Kb{}, &entity.Knowledgebase{}); err != nil {
				t.Fatalf("migrate: %v", err)
			}
			seedPruneSource(t, db, "conn-s3", "s3", tc.config)
			if _, err := transaction.ScheduleConnectorTasks(context.Background(), db, "conn-s3"); err != nil {
				t.Fatalf("schedule: %v", err)
			}
			types := scheduledTaskTypes(t, db, "conn-s3")
			if !types[dao.TaskTypeSync] {
				t.Fatalf("sync task missing: %v", types)
			}
			if types[dao.TaskTypePrune] != tc.want {
				t.Fatalf("prune scheduled = %v, want %v (types=%v)", types[dao.TaskTypePrune], tc.want, types)
			}
		})
	}
}

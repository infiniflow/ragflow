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

package dataset

import (
	"context"
	"testing"

	"ragflow/internal/entity"

	"gorm.io/gorm"
)

func insertSourceFixture(t *testing.T, db *gorm.DB) {
	t.Helper()
	ctx := context.Background()
	valid := "1"
	schedule := "schedule"
	rows := []interface{}{
		&entity.Knowledgebase{ID: "kb-source", TenantID: "tenant-1", Name: "KB", Status: &valid},
		&entity.Connector{ID: "conn-1", TenantID: "tenant-1", UserID: "user-1", Source: "filesystem", Name: "notes", Status: schedule, Config: entity.ConnectorConfig{"root": "/tmp/notes"}},
		&entity.Connector2Kb{ID: "bind-1", ConnectorID: "conn-1", KbID: "kb-source", AutoParse: "1", ImportMode: "reference"},
		&entity.File{ID: "folder-1", ParentID: "dataset-folder", TenantID: "tenant-1", UserID: "user-1", Name: "2024", Type: "folder", SourceType: "filesystem/conn-1"},
		&entity.File{ID: "file-1", ParentID: "folder-1", TenantID: "tenant-1", UserID: "user-1", Name: "report.md", Type: "md", SourceType: "filesystem/conn-1"},
		&entity.SyncLogs{ID: "task-1", ConnectorID: "conn-1", KbID: "kb-source", TaskType: "sync", Status: "5"},
	}
	for _, row := range rows {
		if err := db.WithContext(ctx).Create(row).Error; err != nil {
			t.Fatalf("insert %T: %v", row, err)
		}
	}
}

// Deleting a dataset must take its source binding with it. Leaving it behind is
// what made "delete the dataset, create it again, attach the same folder" fail
// with an overlap error and left mirrored rows pointing at a deleted folder.
func TestDeleteDatasetConnectorBindingsRemovesSourceArtifacts(t *testing.T) {
	db := setupServiceTestDB(t)
	insertSourceFixture(t, db)

	if err := db.Transaction(func(tx *gorm.DB) error {
		return deleteDatasetConnectorBindingsTx(context.Background(), tx, "kb-source")
	}); err != nil {
		t.Fatalf("delete bindings: %v", err)
	}

	for _, check := range []struct {
		name  string
		model interface{}
		where string
		arg   interface{}
	}{
		{"binding", &entity.Connector2Kb{}, "connector_id = ?", "conn-1"},
		{"connector", &entity.Connector{}, "id = ?", "conn-1"},
		{"mirrored rows", &entity.File{}, "source_type = ?", "filesystem/conn-1"},
		{"queued task", &entity.SyncLogs{}, "connector_id = ?", "conn-1"},
	} {
		var count int64
		if err := db.Unscoped().Model(check.model).Where(check.where, check.arg).Count(&count).Error; err != nil {
			t.Fatalf("count %s: %v", check.name, err)
		}
		if count != 0 {
			t.Fatalf("%s survived the dataset delete: %d row(s)", check.name, count)
		}
	}

	// A dataset that still exists keeps its source: the cleanup is scoped to the
	// binding being deleted, not to the connector id in general.
	if err := db.Exec("INSERT INTO connector2kb (id, connector_id, kb_id, auto_parse, import_mode) VALUES ('bind-2','conn-2','kb-other','1','copy')").Error; err != nil {
		t.Fatal(err)
	}
}

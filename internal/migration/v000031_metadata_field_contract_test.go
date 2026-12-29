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

package migration

import (
	"testing"

	"ragflow/internal/entity"
)

func TestMetadataFieldContractMigration(t *testing.T) {
	db := openMigrationTestDB(t)
	if err := createDatasetMetadataFieldTable(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{
		"CREATE TABLE knowledgebase (id TEXT PRIMARY KEY)",
		"INSERT INTO knowledgebase (id) VALUES ('kb-1'), ('kb-2')",
		"INSERT INTO dataset_metadata_field (kb_id, metadata_key, tenant_id, type) VALUES ('kb-1', 'published', 'tenant-1', 'time')",
	} {
		if err := db.Exec(statement).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Migrator().CreateTable(&entity.DatabaseVersion{}); err != nil {
		t.Fatal(err)
	}
	if err := recordVersion(db, 30, "Previous metadata schema"); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(t.Context(), db); err != nil {
		t.Fatal(err)
	}

	var row entity.DatasetMetadataField
	if err := db.Take(&row, "kb_id = ? AND metadata_key = ?", "kb-1", "published").Error; err != nil {
		t.Fatal(err)
	}
	if row.Type != "time" || row.TimePrecision != "" || row.VerifiedContract != "" {
		t.Fatalf("existing row = %#v, want its type kept and nothing claimed about its values", row)
	}

	// A retry must keep a request that was renewed in between.
	if err := db.Exec("UPDATE dataset_metadata_check SET token = 'renewed' WHERE kb_id = 'kb-1'").Error; err != nil {
		t.Fatal(err)
	}
	if err := addMetadataFieldContract(t.Context(), db); err != nil {
		t.Fatalf("retry: %v", err)
	}
	var checks []entity.DatasetMetadataCheck
	if err := db.Order("kb_id").Find(&checks).Error; err != nil {
		t.Fatal(err)
	}
	if len(checks) != 2 || checks[0].Token != "renewed" || checks[1].KBID != "kb-2" {
		t.Fatalf("queued checks = %#v, want one per dataset", checks)
	}
}

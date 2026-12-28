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

func TestDatasetStorageProfileMigration(t *testing.T) {
	db := openMigrationTestDB(t)
	if err := db.Exec("CREATE TABLE knowledgebase (id TEXT PRIMARY KEY)").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("INSERT INTO knowledgebase (id) VALUES ('existing')").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Migrator().CreateTable(&entity.DatabaseVersion{}); err != nil {
		t.Fatal(err)
	}
	if err := recordVersion(db, 30, "Previous metadata schema"); err != nil {
		t.Fatal(err)
	}
	if needed, err := NeedsMigration(t.Context(), db, false); err != nil || !needed {
		t.Fatalf("upgrade needed = %v, err = %v", needed, err)
	}
	if err := Migrate(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	if !db.Migrator().HasColumn(&datasetStorageProfile{}, "StorageProfile") {
		t.Fatal("upgrade did not add knowledgebase.storage_profile")
	}
	if err := addDatasetStorageProfile(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	var count int64
	if err := db.Table("knowledgebase").Where("id = ? AND storage_profile = ?", "existing", "").Count(&count).Error; err != nil || count != 1 {
		t.Fatalf("existing datasets on the default profile: %d, %v", count, err)
	}
}

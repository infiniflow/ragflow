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

	"gorm.io/gorm"
)

func TestDatasetStorageProfileMigration(t *testing.T) {
	runColumnMigration(t, columnMigrationCase{
		createSQL:    "CREATE TABLE knowledgebase (id TEXT PRIMARY KEY)",
		insertSQL:    "INSERT INTO knowledgebase (id) VALUES ('existing')",
		previous:     30,
		previousNote: "Previous metadata schema",
		reapply: func(t *testing.T, db *gorm.DB) {
			t.Helper()
			if err := addDatasetStorageProfile(t.Context(), db); err != nil {
				t.Fatal(err)
			}
		},
		columnPresent: func(db *gorm.DB) bool {
			return db.Migrator().HasColumn(&datasetStorageProfile{}, "StorageProfile")
		},
		missingMessage: "upgrade did not add knowledgebase.storage_profile",
		assertExisting: func(t *testing.T, db *gorm.DB) {
			t.Helper()
			var count int64
			if err := db.Table("knowledgebase").Where("id = ? AND storage_profile = ?", "existing", "").Count(&count).Error; err != nil || count != 1 {
				t.Fatalf("existing datasets on the default profile: %d, %v", count, err)
			}
		},
	})
}

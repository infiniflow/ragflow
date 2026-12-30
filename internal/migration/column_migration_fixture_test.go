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

	"ragflow/internal/entity"
)

type columnMigrationCase struct {
	createSQL      string
	insertSQL      string
	previous       int
	previousNote   string
	reapply        func(*testing.T, *gorm.DB)
	columnPresent  func(*gorm.DB) bool
	missingMessage string
	assertExisting func(*testing.T, *gorm.DB)
}

func runColumnMigration(t *testing.T, tc columnMigrationCase) {
	t.Helper()
	db := openMigrationTestDB(t)
	if err := db.Exec(tc.createSQL).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(tc.insertSQL).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Migrator().CreateTable(&entity.DatabaseVersion{}); err != nil {
		t.Fatal(err)
	}
	if err := recordVersion(db, tc.previous, tc.previousNote); err != nil {
		t.Fatal(err)
	}
	if needed, err := NeedsMigration(t.Context(), db, false); err != nil || !needed {
		t.Fatalf("upgrade needed = %v, err = %v", needed, err)
	}
	if err := Migrate(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	if !tc.columnPresent(db) {
		t.Fatal(tc.missingMessage)
	}
	tc.reapply(t, db)
	tc.assertExisting(t, db)
}

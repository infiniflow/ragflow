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
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"ragflow/internal/testutil"
)

func TestMigrateConnectorConfigRevisionPreservesExistingRows(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: testutil.NewDBLogger()})
	if err != nil {
		t.Fatal(err)
	}
	if err := migrateConnectorConfigRevision(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	if db.Migrator().HasTable("connector") {
		t.Fatal("migration created an absent connector table")
	}
	if err := db.Exec(`CREATE TABLE connector (id varchar(32) PRIMARY KEY, config text NOT NULL)`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO connector (id, config) VALUES ('connector-1', '{"folder_token":"preserve-token"}')`).Error; err != nil {
		t.Fatal(err)
	}
	if !ConnectorIdentitySchemaNeedsMigration(t.Context(), db) {
		t.Fatal("missing revision was not detected")
	}
	if err := MigrateConnectorIdentitySchema(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	var config string
	var revision int64
	if err := db.Raw(`SELECT config, config_revision FROM connector WHERE id = 'connector-1'`).Row().Scan(&config, &revision); err != nil {
		t.Fatal(err)
	}
	if config != `{"folder_token":"preserve-token"}` || revision != 0 {
		t.Fatalf("config = %q, revision = %d", config, revision)
	}
	if err := db.Exec(`UPDATE connector SET config_revision = 7`).Error; err != nil {
		t.Fatal(err)
	}
	if err := MigrateConnectorIdentitySchema(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	if err := db.Raw(`SELECT config_revision FROM connector WHERE id = 'connector-1'`).Scan(&revision).Error; err != nil {
		t.Fatal(err)
	}
	if revision != 7 {
		t.Fatalf("retry reset revision to %d", revision)
	}
	if ConnectorIdentitySchemaNeedsMigration(t.Context(), db) {
		t.Fatal("completed schema still needs migration")
	}
}

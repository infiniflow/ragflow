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

//go:build integration

package dao

import (
	"os"
	"testing"

	"gorm.io/gorm"
	"ragflow/internal/testutil"
)

func TestConnectorIdentitySchemaCheckMySQL(t *testing.T) {
	dsn := os.Getenv("RAGFLOW_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("RAGFLOW_TEST_MYSQL_DSN must name a throwaway MySQL database")
	}
	db, err := gorm.Open(newMigrationAwareDialector(dsn), &gorm.Config{Logger: testutil.NewDBLogger()})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pool.Close() })
	for _, table := range []string{"connector", "connector_identity_binding"} {
		if db.Migrator().HasTable(table) {
			t.Fatalf("%s already exists; use a throwaway database", table)
		}
	}
	t.Cleanup(func() { db.Migrator().DropTable("connector_identity_binding", "connector") })
	if err := db.Exec(`CREATE TABLE connector (id varchar(32) PRIMARY KEY, config text NOT NULL)`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO connector (id, config) VALUES ('connector-1', '{}')`).Error; err != nil {
		t.Fatal(err)
	}
	if !ConnectorIdentitySchemaNeedsMigration(t.Context(), db) {
		t.Fatal("missing revision was not detected")
	}
	if changed, err := updateConnectorConfigIfUnchanged(t.Context(), db, "connector-1", "{}", `{"before":true}`); err != nil || !changed {
		t.Fatalf("before revision: changed=%v, err=%v", changed, err)
	}
	if err := MigrateConnectorIdentitySchema(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	if ConnectorIdentitySchemaNeedsMigration(t.Context(), db) {
		t.Fatal("completed schema still needs migration")
	}
	if changed, err := updateConnectorConfigIfUnchanged(t.Context(), db, "connector-1", `{"before":true}`, `{"after":true}`); err != nil || !changed {
		t.Fatalf("after revision: changed=%v, err=%v", changed, err)
	}
	var revision int64
	if err := db.Table("connector").Select("config_revision").Where("id = ?", "connector-1").Scan(&revision).Error; err != nil {
		t.Fatal(err)
	}
	if revision != 1 {
		t.Fatalf("revision=%d, want 1", revision)
	}
}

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
	"strings"
	"testing"

	"ragflow/internal/entity"
)

// TestMigrateAddsTheFetchRetrySetToAVersionedDatabase covers the upgrade path
// the baseline cannot reach: a database that already recorded a version skips
// the historical baseline, so only a numbered step can add the column. The
// table is seeded before the migration, which is the shape a SQLite database
// rejects when the new column is NOT NULL without a default.
func TestMigrateAddsTheFetchRetrySetToAVersionedDatabase(t *testing.T) {
	db := openMigrationTestDB(t)
	if err := db.AutoMigrate(&entity.DatabaseVersion{}); err != nil {
		t.Fatal(err)
	}
	// The pre-change sync_logs table, without fetch_retry_set.
	if err := db.Exec(`CREATE TABLE sync_logs (
		id varchar(32) PRIMARY KEY,
		connector_id varchar(32),
		kb_id varchar(32),
		status varchar(32)
	)`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO sync_logs (id, connector_id, kb_id, status) VALUES ('log-1', 'conn-1', 'kb-1', 'DONE')`).Error; err != nil {
		t.Fatal(err)
	}
	for id := 0; id <= 8; id++ {
		if err := recordVersion(db, id, "Prior database version"); err != nil {
			t.Fatal(err)
		}
	}

	if err := Migrate(t.Context(), db); err != nil {
		t.Fatalf("migrate a versioned database: %v", err)
	}

	var retrySet, status string
	if err := db.Raw(`SELECT fetch_retry_set, status FROM sync_logs WHERE id = 'log-1'`).Row().Scan(&retrySet, &status); err != nil {
		t.Fatalf("read the upgraded row: %v", err)
	}
	if retrySet != "" {
		t.Fatalf("existing row retry set = %q, want the empty set", retrySet)
	}
	if status != "DONE" {
		t.Fatalf("existing row status = %q, want DONE", status)
	}
	if latest, initialized, err := readVersion(t.Context(), db); latest != appDatabaseVersion || !initialized || err != nil {
		t.Fatalf("migration version = %d, initialized = %t, err = %v", latest, initialized, err)
	}
	// A committed schema change can precede the recorded version, so the step
	// must survive a rerun.
	if err := addSyncLogFetchRetrySet(t.Context(), db); err != nil {
		t.Fatalf("rerun the step: %v", err)
	}
}

// TestSyncLogFetchRetrySetAddColumnDDL covers the dialects that reject a NOT
// NULL column on a populated table unless it declares a default. PostgreSQL
// also covers Vastbase, which reports the postgres dialect and parses MySQL
// DDL in B mode; MySQL fills the column itself, so it keeps the stock migrator.
func TestSyncLogFetchRetrySetAddColumnDDL(t *testing.T) {
	for _, dialect := range []string{"sqlite", "postgres"} {
		stmt, ok := syncLogFetchRetrySetAddColumnSQL(dialect)
		if !ok {
			t.Fatalf("%s: no explicit DDL", dialect)
		}
		if !strings.Contains(stmt, "NOT NULL DEFAULT ''") {
			t.Fatalf("%s DDL = %q, want a NOT NULL column with an empty default", dialect, stmt)
		}
	}
	if stmt, ok := syncLogFetchRetrySetAddColumnSQL("mysql"); ok {
		t.Fatalf("mysql DDL = %q, want the stock migrator", stmt)
	}
}

// TestMigrateAddsTheFetchRetrySetAtVersionTen covers the populated upgrade
// from version 10, where only step 000011 runs before the version advances.
func TestMigrateAddsTheFetchRetrySetAtVersionTen(t *testing.T) {
	db := openMigrationTestDB(t)
	if err := db.AutoMigrate(&entity.DatabaseVersion{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`CREATE TABLE sync_logs (
		id varchar(32) PRIMARY KEY,
		connector_id varchar(32),
		kb_id varchar(32),
		status varchar(32)
	)`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO sync_logs (id, connector_id, kb_id, status) VALUES ('log-1', 'conn-1', 'kb-1', 'DONE')`).Error; err != nil {
		t.Fatal(err)
	}
	for id := 0; id <= 10; id++ {
		if err := recordVersion(db, id, "Prior database version"); err != nil {
			t.Fatal(err)
		}
	}

	if err := Migrate(t.Context(), db); err != nil {
		t.Fatalf("migrate a version 10 database: %v", err)
	}

	var retrySet, status string
	if err := db.Raw(`SELECT fetch_retry_set, status FROM sync_logs WHERE id = 'log-1'`).Row().Scan(&retrySet, &status); err != nil {
		t.Fatalf("read the upgraded row: %v", err)
	}
	if retrySet != "" {
		t.Fatalf("existing row retry set = %q, want the empty set", retrySet)
	}
	if status != "DONE" {
		t.Fatalf("existing row status = %q, want DONE", status)
	}
	if err := db.Exec(`INSERT INTO sync_logs (id, fetch_retry_set) VALUES ('log-2', NULL)`).Error; err == nil {
		t.Fatal("fetch_retry_set accepts NULL")
	}
	if latest, initialized, err := readVersion(t.Context(), db); latest != appDatabaseVersion || !initialized || err != nil {
		t.Fatalf("migration version = %d, initialized = %t, err = %v", latest, initialized, err)
	}
}

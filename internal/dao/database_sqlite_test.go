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
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"ragflow/internal/entity"
	"ragflow/internal/testutil"
)

func newSQLiteTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: testutil.NewDBLogger(), TranslateError: true})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	// :memory: is per connection; a single pooled connection keeps the schema
	// visible to every statement.
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("sql db: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	return db
}

// migrateSQLiteStore is what the desktop build runs instead of AutoMigrate: it
// has to work on both a fresh file and an existing one, because AutoMigrate's
// rebuild path fails on the latter.
func TestMigrateSQLiteStoreIsIdempotent(t *testing.T) {
	db := newSQLiteTestDB(t)
	ctx := context.Background()
	models := []interface{}{&entity.User{}, &entity.Tenant{}}

	for pass := 1; pass <= 2; pass++ {
		if err := migrateSQLiteStore(ctx, db, models); err != nil {
			t.Fatalf("pass %d: %v", pass, err)
		}
	}

	if !db.Migrator().HasTable(&entity.User{}) {
		t.Fatal("user table was not created")
	}
	if !db.Migrator().HasColumn(&entity.User{}, "last_login_tenant") {
		t.Fatal("user.last_login_tenant is missing")
	}
	// The index has to exist too, or the second pass would have failed on a
	// duplicate CREATE INDEX instead.
	if !db.Migrator().HasIndex(&entity.User{}, "idx_user_nickname") {
		t.Fatal("user nickname index is missing")
	}
}

// A column the model gained after the file was created is added; the rest of
// the table is left alone, which is all SQLite can do.
func TestMigrateSQLiteStoreAddsMissingColumns(t *testing.T) {
	db := newSQLiteTestDB(t)
	ctx := context.Background()

	if err := db.Exec(`CREATE TABLE user (id text primary key)`).Error; err != nil {
		t.Fatalf("seed table: %v", err)
	}
	if err := migrateSQLiteStore(ctx, db, []interface{}{&entity.User{}}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if !db.Migrator().HasColumn(&entity.User{}, "email") {
		t.Fatal("email column was not added")
	}
	if !db.Migrator().HasColumn(&entity.User{}, "create_date") {
		t.Fatal("create_date column was not added")
	}
}

// A populated desktop file has to accept the NOT NULL columns the model gained
// after it was created. SQLite refuses to add such a column unless the
// statement carries a default, so the added column takes its type's zero value
// instead of failing the whole upgrade.
func TestMigrateSQLiteStoreAddsNotNullColumnsToAPopulatedFile(t *testing.T) {
	db := newSQLiteTestDB(t)
	ctx := context.Background()

	if err := db.Exec(`CREATE TABLE user (id text primary key)`).Error; err != nil {
		t.Fatalf("seed table: %v", err)
	}
	if err := db.Exec(`INSERT INTO user (id) VALUES ('u1')`).Error; err != nil {
		t.Fatalf("seed row: %v", err)
	}
	if err := migrateSQLiteStore(ctx, db, []interface{}{&entity.User{}}); err != nil {
		t.Fatalf("migrate a populated file: %v", err)
	}

	var nickname, email string
	if err := db.Raw(`SELECT nickname, email FROM user WHERE id = 'u1'`).Row().Scan(&nickname, &email); err != nil {
		t.Fatalf("read the added columns: %v", err)
	}
	if nickname != "" || email != "" {
		t.Fatalf("added NOT NULL columns = (%q, %q), want the empty string", nickname, email)
	}
	// The column keeps the constraint the model declares; only the default was
	// added to make the ALTER legal on SQLite.
	if err := db.Exec(`INSERT INTO user (id, nickname) VALUES ('u2', NULL)`).Error; err == nil {
		t.Fatal("nickname still accepts NULL")
	}
}

// sync_logs gained fetch_retry_set after desktop files were already populated,
// and the column is NOT NULL with no DDL default (MySQL rejects one on LONGTEXT).
// The upgrade has to give existing rows the empty list the readers expect, so a
// retry set is never read out of a NULL column.
func TestMigrateSQLiteStoreAddsTheSyncLogRetrySet(t *testing.T) {
	db := newSQLiteTestDB(t)
	ctx := context.Background()

	if err := db.Exec(`CREATE TABLE sync_logs (id varchar(32) PRIMARY KEY)`).Error; err != nil {
		t.Fatalf("seed table: %v", err)
	}
	if err := db.Exec(`INSERT INTO sync_logs (id) VALUES ('log-1')`).Error; err != nil {
		t.Fatalf("seed row: %v", err)
	}
	if err := migrateSQLiteStore(ctx, db, []interface{}{&entity.SyncLogs{}}); err != nil {
		t.Fatalf("migrate a populated file: %v", err)
	}

	var retrySet string
	if err := db.Raw(`SELECT fetch_retry_set FROM sync_logs WHERE id = 'log-1'`).Row().Scan(&retrySet); err != nil {
		t.Fatalf("read the added column: %v", err)
	}
	if retrySet != "" {
		t.Fatalf("existing row retry set = %q, want the empty string", retrySet)
	}
}

// An added column must keep the type the dialect would have created: SQLite
// gives STRING NUMERIC affinity, so a nickname written as "00123" would come
// back as 123 once the upgrade had added it with GORM's abstract type name.
func TestMigrateSQLiteStoreKeepsAnAddedStringColumnText(t *testing.T) {
	db := newSQLiteTestDB(t)
	ctx := context.Background()

	if err := db.Exec(`CREATE TABLE user (id text primary key)`).Error; err != nil {
		t.Fatalf("seed table: %v", err)
	}
	if err := db.Exec(`INSERT INTO user (id) VALUES ('u1')`).Error; err != nil {
		t.Fatalf("seed row: %v", err)
	}
	if err := migrateSQLiteStore(ctx, db, []interface{}{&entity.User{}}); err != nil {
		t.Fatalf("migrate a populated file: %v", err)
	}

	if err := db.Exec(`UPDATE user SET nickname = '00123' WHERE id = 'u1'`).Error; err != nil {
		t.Fatalf("write the nickname: %v", err)
	}
	var nickname string
	if err := db.Raw(`SELECT nickname FROM user WHERE id = 'u1'`).Row().Scan(&nickname); err != nil {
		t.Fatalf("read the nickname: %v", err)
	}
	if nickname != "00123" {
		t.Fatalf("nickname = %q, want the leading zeros preserved", nickname)
	}
}

// namedTestDialector reports a chosen dialect name over the SQLite engine so
// tests can exercise dialect-gated migration helpers on real DDL.
type namedTestDialector struct {
	gorm.Dialector
	name string
}

func (d namedTestDialector) Name() string { return d.name }

// The historical baseline runs before versioned step 000011. On a populated
// Vastbase database (reported as the postgres dialect) AutoMigrate would add
// fetch_retry_set as NOT NULL without a default and fail, so the baseline
// prepares the column with its default first.
func TestEnsureSyncLogFetchRetrySetColumnOnPopulatedTable(t *testing.T) {
	db := newSQLiteTestDB(t)
	db.Dialector = namedTestDialector{Dialector: db.Dialector, name: "postgres"}
	ctx := context.Background()

	if err := db.Exec(`CREATE TABLE sync_logs (id varchar(32) PRIMARY KEY)`).Error; err != nil {
		t.Fatalf("seed table: %v", err)
	}
	if err := db.Exec(`INSERT INTO sync_logs (id) VALUES ('log-1')`).Error; err != nil {
		t.Fatalf("seed row: %v", err)
	}
	if err := ensureSyncLogFetchRetrySetColumn(ctx, db); err != nil {
		t.Fatalf("prepare fetch_retry_set: %v", err)
	}
	if err := ensureSyncLogFetchRetrySetColumn(ctx, db); err != nil {
		t.Fatalf("second prepare pass: %v", err)
	}
	var retrySet string
	if err := db.Raw(`SELECT fetch_retry_set FROM sync_logs WHERE id = 'log-1'`).Row().Scan(&retrySet); err != nil {
		t.Fatalf("read existing row: %v", err)
	}
	if retrySet != "" {
		t.Fatalf("existing row retry set = %q, want the empty string", retrySet)
	}
	if err := db.Exec(`INSERT INTO sync_logs (id, fetch_retry_set) VALUES ('log-2', NULL)`).Error; err == nil {
		t.Fatal("fetch_retry_set accepts NULL")
	}
}

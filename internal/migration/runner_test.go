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
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/testutil"
)

func openMigrationTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	// Disposable migration databases need foreign keys, but do not need durable disk writes.
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "metadata.db")+"?_pragma=foreign_keys(1)&_pragma=synchronous(OFF)"), &gorm.Config{Logger: testutil.NewDBLogger()})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pool.Close() })
	return db
}

func TestMigrateFreshSQLite(t *testing.T) {
	ctx := t.Context()
	db := openMigrationTestDB(t)
	if needed, err := NeedsMigration(ctx, db, false); err != nil || !needed {
		t.Fatalf("fresh database needs migration = %v, err = %v", needed, err)
	}
	if db.Migrator().HasTable(&entity.DatabaseVersion{}) {
		t.Fatal("startup check created the version table")
	}
	if err := Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	if needed, err := NeedsMigration(ctx, db, false); err != nil || needed {
		t.Fatalf("current database needs migration = %v, err = %v", needed, err)
	}
	for _, table := range []string{"user", "wiki_document_dirty", "knowledge_compile_docs_backlog"} {
		if !db.Migrator().HasTable(table) {
			t.Errorf("missing legacy table %s", table)
		}
	}
	if err := Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	if err := recordVersion(db, appDatabaseVersion+1, "Newer database"); err != nil {
		t.Fatal(err)
	}
	if needed, err := NeedsMigration(ctx, db, false); needed || err == nil || !strings.Contains(err.Error(), "--not-check-database") {
		t.Fatalf("newer database needs migration = %v, err = %v", needed, err)
	}
	if needed, err := NeedsMigration(ctx, db, true); err != nil || needed {
		t.Fatalf("newer database with override needs migration = %v, err = %v", needed, err)
	}
	if err := Migrate(ctx, db); err == nil || !strings.Contains(err.Error(), "is older than database version") {
		t.Fatalf("migration of newer database error = %v", err)
	}
	if latest, _, err := readVersion(ctx, db); err != nil || latest != appDatabaseVersion+1 {
		t.Fatalf("migration changed database version to %d, err=%v", latest, err)
	}
}

func TestMigrateRemovesLegacyDatabaseVersion(t *testing.T) {
	ctx := t.Context()
	db := openMigrationTestDB(t)
	if err := migrate(ctx, db, migrateLegacy, nil); err != nil {
		t.Fatalf("apply historical baseline: %v", err)
	}
	if version, err := dao.GetDatabaseMigrationVersion(ctx, db); err != nil || version == "" {
		t.Fatalf("expected a legacy version marker, got %q, err = %v", version, err)
	}
	setting := entity.SystemSettings{Name: "migration.test_setting", Source: "test", DataType: "string", Value: "keep"}
	if err := db.Create(&setting).Error; err != nil {
		t.Fatal(err)
	}
	if needed, err := NeedsMigration(ctx, db, false); err != nil || !needed {
		t.Fatalf("baseline database needs migration = %v, err = %v", needed, err)
	}
	if err := Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	var version entity.DatabaseVersion
	if err := db.Take(&version, 1).Error; err != nil {
		t.Fatalf("read completed migration 000001: %v", err)
	}
	var remaining []entity.SystemSettings
	if err := db.Where("name IN ?", []string{"mysql_migration.database.version", setting.Name}).Find(&remaining).Error; err != nil {
		t.Fatal(err)
	}
	if len(remaining) != 1 || remaining[0].Name != setting.Name || remaining[0].Value != setting.Value {
		t.Fatalf("expected only the unrelated setting to remain, got %+v", remaining)
	}
}

func TestMigrateResumesFromLastRecordedStep(t *testing.T) {
	ctx := t.Context()
	db := openMigrationTestDB(t)
	interrupted := errors.New("interrupted")
	baseline := func(context.Context, *gorm.DB) error { return interrupted }
	if err := migrate(ctx, db, baseline, nil); !errors.Is(err, interrupted) {
		t.Fatalf("expected interrupted baseline, got %v", err)
	}
	if _, initialized, err := readVersion(ctx, db); err != nil || initialized {
		t.Fatalf("interrupted baseline reports initialized=%v, err=%v", initialized, err)
	}
	if needed, err := NeedsMigration(ctx, db, false); err != nil || !needed {
		t.Fatalf("interrupted baseline needs migration = %v, err = %v", needed, err)
	}

	baselineRuns := 0
	baseline = func(context.Context, *gorm.DB) error {
		baselineRuns++
		return nil
	}
	firstRuns := 0
	ordered := []migrationStep{
		{id: 1, summary: "First step", apply: func(context.Context, *gorm.DB) error {
			firstRuns++
			return nil
		}},
		{id: 2, summary: "Second step", apply: func(context.Context, *gorm.DB) error {
			return interrupted
		}},
	}
	if err := migrate(ctx, db, baseline, ordered); !errors.Is(err, interrupted) {
		t.Fatalf("expected interrupted step, got %v", err)
	}
	if latest, initialized, err := readVersion(ctx, db); err != nil || !initialized || latest != 1 {
		t.Fatalf("interrupted step reports version=%d, initialized=%v, err=%v", latest, initialized, err)
	}
	ordered[1].apply = func(context.Context, *gorm.DB) error { return nil }
	if err := migrate(ctx, db, baseline, ordered); err != nil {
		t.Fatal(err)
	}
	if baselineRuns != 1 || firstRuns != 1 {
		t.Fatalf("replayed completed work: baseline=%d, step one=%d", baselineRuns, firstRuns)
	}
	var versions []entity.DatabaseVersion
	if err := db.Order("id").Find(&versions).Error; err != nil {
		t.Fatal(err)
	}
	if len(versions) != 3 || versions[2].Summary != "Second step" ||
		versions[2].CreateDate == nil || versions[2].CreateDate.IsZero() ||
		versions[2].CreateTime == nil || *versions[2].CreateTime == 0 {
		t.Fatalf("unexpected migration history: %+v", versions)
	}
}

func TestMigrateStopsAfterRequestedVersion(t *testing.T) {
	db := openMigrationTestDB(t)
	var ran []int
	ordered := []migrationStep{
		{id: 1, summary: "First", apply: func(context.Context, *gorm.DB) error { ran = append(ran, 1); return nil }},
		{id: 2, summary: "Second", apply: func(context.Context, *gorm.DB) error { ran = append(ran, 2); return nil }},
		{id: 3, summary: "Third", apply: func(context.Context, *gorm.DB) error { ran = append(ran, 3); return nil }},
	}
	if err := migrateWithOptions(t.Context(), db, func(context.Context, *gorm.DB) error { return nil }, ordered, Options{StopAfter: 2}); err != nil {
		t.Fatal(err)
	}
	if len(ran) != 2 || ran[0] != 1 || ran[1] != 2 {
		t.Fatalf("ran migration versions %v, want [1 2]", ran)
	}
	if latest, initialized, err := readVersion(t.Context(), db); err != nil || !initialized || latest != 2 {
		t.Fatalf("latest version = %d, initialized = %v, err = %v, want 2", latest, initialized, err)
	}
}

func TestMigrateCannotStopBeforeAppliedVersion(t *testing.T) {
	db := openMigrationTestDB(t)
	if err := db.Migrator().CreateTable(&entity.DatabaseVersion{}); err != nil {
		t.Fatal(err)
	}
	if err := recordVersion(db, 2, "already applied"); err != nil {
		t.Fatal(err)
	}
	ordered := []migrationStep{{id: 1, summary: "first"}, {id: 2, summary: "second"}}
	if err := migrateWithOptions(t.Context(), db, func(context.Context, *gorm.DB) error { return nil }, ordered, Options{StopAfter: 1}); err == nil {
		t.Fatal("expected an error when stopping before an already applied version")
	}
}

func TestMigrateRerunsAppliedVersionWithoutRecordingItAgain(t *testing.T) {
	db := openMigrationTestDB(t)
	if err := db.Migrator().CreateTable(&entity.DatabaseVersion{}); err != nil {
		t.Fatal(err)
	}
	if err := recordVersion(db, 15, "already applied"); err != nil {
		t.Fatal(err)
	}
	if err := MigrateWithOptions(t.Context(), db, Options{Rerun: 15}); err != nil {
		t.Fatal(err)
	}
	var count int64
	if err := db.Model(&entity.DatabaseVersion{}).Where("id = ?", 15).Count(&count).Error; err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("migration version 15 recorded %d times, want once", count)
	}
}

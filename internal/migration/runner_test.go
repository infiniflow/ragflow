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
)

func openMigrationTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "metadata.db")+"?_pragma=foreign_keys(1)"), &gorm.Config{})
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
	if err := db.Exec(`CREATE TABLE database_version (
		id INTEGER PRIMARY KEY,
		create_date DATETIME NOT NULL,
		create_time INTEGER NOT NULL,
		summary TEXT NOT NULL
	)`).Error; err != nil {
		t.Fatal(err)
	}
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
	var versions []entity.DatabaseVersion
	if err := db.Where("id <= ?", 2).Order("id").Find(&versions).Error; err != nil {
		t.Fatal(err)
	}
	if len(versions) != 3 || versions[0].ID != 0 || versions[1].ID != 1 || versions[2].ID != 2 {
		t.Fatalf("expected migration history through version 000002, got %+v", versions)
	}
	for _, version := range versions {
		if version.CreateTime == nil || version.CreateDate == nil || version.UpdateTime == nil || version.UpdateDate == nil {
			t.Fatalf("migration %06d is missing timestamps: %+v", version.ID, version)
		}
		if *version.UpdateTime != *version.CreateTime || !version.UpdateDate.Equal(*version.CreateDate) {
			t.Errorf("migration %06d update timestamps differ from creation timestamps", version.ID)
		}
	}
	for _, field := range []string{"CreateTime", "CreateDate", "UpdateTime", "UpdateDate"} {
		if !db.Migrator().HasIndex(&entity.DatabaseVersion{}, field) {
			t.Errorf("missing database version index for %s", field)
		}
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

package migration

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"time"

	"gorm.io/gorm"

	"ragflow/internal/common"
	"ragflow/internal/migration/legacy"
)

const baselineVersion = 0

// NewerDatabaseError reports a database version beyond the binary's migrations.
type NewerDatabaseError struct {
	databaseVersion    int
	applicationVersion int
}

func (e *NewerDatabaseError) Error() string {
	return fmt.Sprintf("application database version %06d is older than database version %06d", e.applicationVersion, e.databaseVersion)
}

// databaseVersion is an append-only record of a completed metadata migration.
type databaseVersion struct {
	ID         int       `gorm:"primaryKey;autoIncrement:false"`
	CreateDate time.Time `gorm:"not null"`
	CreateTime int64     `gorm:"not null;autoCreateTime:false"`
	Summary    string    `gorm:"size:255;not null"`
}

func (databaseVersion) TableName() string { return "database_version" }

type migrationStep struct {
	id      int
	summary string
	apply   func(context.Context, *gorm.DB) error
}

var (
	versionedFile      = regexp.MustCompile(`^v([0-9]{6})_.+\.go$`)
	steps              = make(map[int]migrationStep)
	appDatabaseVersion = baselineVersion
)

// register derives the ID from the compiled migration's source filename.
// Call it from init in each migration file.
func register(summary string, apply func(context.Context, *gorm.DB) error) {
	_, file, _, _ := runtime.Caller(1)
	match := versionedFile.FindStringSubmatch(filepath.Base(file))
	if match == nil {
		panic(fmt.Sprintf("invalid database migration filename %q", file))
	}
	id, err := strconv.Atoi(match[1])
	if err != nil || id <= baselineVersion || summary == "" || apply == nil {
		panic(fmt.Sprintf("invalid database migration in %q", file))
	}
	if _, exists := steps[id]; exists {
		panic(fmt.Sprintf("duplicate database migration version %06d", id))
	}
	steps[id] = migrationStep{id: id, summary: summary, apply: apply}
	appDatabaseVersion = max(appDatabaseVersion, id)
}

// Check verifies that the metadata schema matches the running application.
func Check(ctx context.Context, db *gorm.DB, allowNewerDatabase bool) error {
	latest, initialized, err := readVersion(ctx, db)
	if err != nil {
		return err
	}
	if !initialized {
		return fmt.Errorf("database migration baseline is missing. Run ragflow_server --migrate before starting")
	}
	if latest < appDatabaseVersion {
		return fmt.Errorf("database version %06d is older than application database version %06d. Run ragflow_server --migrate before starting", latest, appDatabaseVersion)
	}
	if latest > appDatabaseVersion {
		if allowNewerDatabase {
			common.Warn(fmt.Sprintf("Starting with database version %06d and application database version %06d. The application may not work correctly", latest, appDatabaseVersion))
		} else {
			err := &NewerDatabaseError{databaseVersion: latest, applicationVersion: appDatabaseVersion}
			return fmt.Errorf("%w. Upgrade the application before starting. Use --unsafe-start-without-check-database to override", err)
		}
	}
	return nil
}

// Migrate upgrades the metadata database for standalone startup or --migrate.
func Migrate(ctx context.Context, db *gorm.DB) error {
	ordered := make([]migrationStep, 0, len(steps))
	for _, step := range steps {
		ordered = append(ordered, step)
	}
	slices.SortFunc(ordered, func(a, b migrationStep) int { return a.id - b.id })
	return withMigrationLock(ctx, db, func(locked *gorm.DB) error {
		return migrate(ctx, locked, legacy.Run, ordered)
	})
}

func migrate(ctx context.Context, db *gorm.DB, baseline func(context.Context, *gorm.DB) error, ordered []migrationStep) error {
	latest, initialized, err := readVersion(ctx, db)
	if err != nil {
		return err
	}
	target := baselineVersion
	if len(ordered) > 0 {
		target = ordered[len(ordered)-1].id
	}
	if initialized && latest > target {
		return &NewerDatabaseError{databaseVersion: latest, applicationVersion: target}
	}
	if !initialized {
		if !db.Migrator().HasTable(&databaseVersion{}) {
			if err := db.Migrator().CreateTable(&databaseVersion{}); err != nil {
				return fmt.Errorf("create database version table: %w", err)
			}
		}
		if err := baseline(ctx, db); err != nil {
			return fmt.Errorf("apply historical database migrations: %w", err)
		}
		if err := recordVersion(db, baselineVersion, "Historical database baseline"); err != nil {
			return err
		}
	}
	for _, step := range ordered {
		if step.id <= latest {
			continue
		}
		if err := step.apply(ctx, db); err != nil {
			return fmt.Errorf("apply database migration %06d (%s): %w", step.id, step.summary, err)
		}
		if err := recordVersion(db, step.id, step.summary); err != nil {
			return err
		}
	}
	return nil
}

func readVersion(ctx context.Context, db *gorm.DB) (latest int, initialized bool, err error) {
	db = db.WithContext(ctx)
	if !db.Migrator().HasTable(&databaseVersion{}) {
		return 0, false, nil
	}
	var row databaseVersion
	err = db.Select("id").Order("id DESC").Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("read database version: %w", err)
	}
	return row.ID, true, nil
}

func recordVersion(db *gorm.DB, id int, summary string) error {
	now := time.Now().UTC()
	row := databaseVersion{ID: id, CreateDate: now, CreateTime: now.UnixMilli(), Summary: summary}
	if err := db.Create(&row).Error; err != nil {
		return fmt.Errorf("record database migration %06d: %w", id, err)
	}
	common.Info(fmt.Sprintf("Applied database version %06d (%s)", id, summary))
	return nil
}

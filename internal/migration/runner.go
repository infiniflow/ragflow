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
	"fmt"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"

	"gorm.io/gorm"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
)

const baselineVersion = 0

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

// NeedsMigration reports whether the metadata database needs an upgrade.
func NeedsMigration(ctx context.Context, db *gorm.DB, allowNewerDatabase bool) (bool, error) {
	latest, initialized, err := readVersion(ctx, db)
	if err != nil {
		return false, err
	}
	if !initialized || latest < appDatabaseVersion {
		return true, nil
	}
	if latest > appDatabaseVersion {
		if !allowNewerDatabase {
			return false, fmt.Errorf("application database version %06d is older than database version %06d. Upgrade the application before starting. Use --not-check-database to override", appDatabaseVersion, latest)
		}
		common.Warn(fmt.Sprintf("Starting with database version %06d and application database version %06d. The application may not work correctly", latest, appDatabaseVersion))
	}
	if latest == appDatabaseVersion {
		applied, err := readAppliedVersions(ctx, db)
		if err != nil {
			return false, err
		}
		for id := range steps {
			if !slices.Contains(applied, id) {
				return true, nil
			}
		}
		return dao.ConnectorIdentitySchemaNeedsMigration(ctx, db), nil
	}
	return false, nil
}

// Migrate upgrades the metadata database for standalone startup or --migrate.
func Migrate(ctx context.Context, db *gorm.DB) error {
	ordered := make([]migrationStep, 0, len(steps))
	for _, step := range steps {
		ordered = append(ordered, step)
	}
	slices.SortFunc(ordered, func(a, b migrationStep) int { return a.id - b.id })
	return withMigrationLock(ctx, db, func(locked *gorm.DB) error {
		return migrate(ctx, locked, migrateLegacy, ordered)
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
		return fmt.Errorf("application database version %06d is older than database version %06d", target, latest)
	}
	if initialized {
		if err := dao.MigrateConnectorIdentitySchema(ctx, db); err != nil {
			return fmt.Errorf("apply historical connector schema migrations: %w", err)
		}
	}
	if !initialized {
		if !db.Migrator().HasTable(&entity.DatabaseVersion{}) {
			if err := db.Migrator().CreateTable(&entity.DatabaseVersion{}); err != nil {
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
	applied, err := readAppliedVersions(ctx, db)
	if err != nil {
		return err
	}
	for _, step := range ordered {
		if slices.Contains(applied, step.id) {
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

func readAppliedVersions(ctx context.Context, db *gorm.DB) ([]int, error) {
	var ids []int
	if err := db.WithContext(ctx).Model(&entity.DatabaseVersion{}).Pluck("id", &ids).Error; err != nil {
		return nil, fmt.Errorf("read applied database migrations: %w", err)
	}
	return ids, nil
}

func readVersion(ctx context.Context, db *gorm.DB) (latest int, initialized bool, err error) {
	db = db.WithContext(ctx)
	if !db.Migrator().HasTable(&entity.DatabaseVersion{}) {
		return 0, false, nil
	}
	var row entity.DatabaseVersion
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
	row := entity.DatabaseVersion{ID: id, Summary: summary}
	if err := db.Create(&row).Error; err != nil {
		return fmt.Errorf("record database migration %06d: %w", id, err)
	}
	common.Info(fmt.Sprintf("Applied database version %06d (%s)", id, summary))
	return nil
}

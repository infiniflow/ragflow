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
	"ragflow/internal/migration/progress"
)

const baselineVersion = 0

type migrationStep struct {
	id         int
	summary    string
	parameters map[string]struct{}
	apply      func(context.Context, *gorm.DB) error
}

// Options controls a single migration run. Zero values preserve normal
// upgrade behavior. Parameters are scoped to the migration version that owns
// them.
type Options struct {
	StopAfter  int
	Rerun      int
	Parameters map[int]map[string]string
}

type parametersKey struct{}

var (
	versionedFile      = regexp.MustCompile(`^v([0-9]{6})_.+\.go$`)
	steps              = make(map[int]migrationStep)
	appDatabaseVersion = baselineVersion
)

// register derives the ID from the compiled migration's source filename.
// Call it from init in each migration file.
func register(summary string, apply func(context.Context, *gorm.DB) error, parameterNames ...string) {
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
	parameters := make(map[string]struct{}, len(parameterNames))
	for _, name := range parameterNames {
		if name == "" {
			panic(fmt.Sprintf("empty migration parameter name in %q", file))
		}
		if _, exists := parameters[name]; exists {
			panic(fmt.Sprintf("duplicate migration parameter %q in %q", name, file))
		}
		parameters[name] = struct{}{}
	}
	steps[id] = migrationStep{id: id, summary: summary, parameters: parameters, apply: apply}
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
		return dao.ConnectorIdentitySchemaNeedsMigration(ctx, db), nil
	}
	return false, nil
}

// Migrate upgrades the metadata database for standalone startup or --migrate.
func Migrate(ctx context.Context, db *gorm.DB) error {
	return MigrateWithOptions(ctx, db, Options{})
}

// MigrateWithOptions upgrades the metadata database with optional operator
// controls for a migration process.
func MigrateWithOptions(ctx context.Context, db *gorm.DB, options Options) error {
	ordered := make([]migrationStep, 0, len(steps))
	for _, step := range steps {
		ordered = append(ordered, step)
	}
	slices.SortFunc(ordered, func(a, b migrationStep) int { return a.id - b.id })
	if err := validateOptions(options); err != nil {
		return err
	}
	return withMigrationLock(ctx, db, func(ctx context.Context, locked *gorm.DB) error {
		return migrateWithOptions(ctx, locked, migrateLegacy, ordered, options)
	})
}

func migrate(ctx context.Context, db *gorm.DB, baseline func(context.Context, *gorm.DB) error, ordered []migrationStep) error {
	return migrateWithOptions(ctx, db, baseline, ordered, Options{})
}

func migrateWithOptions(ctx context.Context, db *gorm.DB, baseline func(context.Context, *gorm.DB) error, ordered []migrationStep, options Options) error {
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
	if initialized && options.StopAfter > 0 && latest > options.StopAfter {
		return fmt.Errorf("database migration version %06d is already applied; cannot stop after older version %06d", latest, options.StopAfter)
	}
	if options.Rerun > 0 {
		if !initialized || latest < options.Rerun {
			return fmt.Errorf("cannot rerun database migration %06d because the database is only at version %06d", options.Rerun, latest)
		}
	}
	if initialized {
		if err := progress.RunStage(ctx, "Historical connector schema migrations", func(ctx context.Context) error {
			return dao.MigrateConnectorIdentitySchema(ctx, db)
		}); err != nil {
			return fmt.Errorf("apply historical connector schema migrations: %w", err)
		}
	}
	if !initialized {
		const summary = "Historical database baseline"
		stage := fmt.Sprintf("%06d (%s)", baselineVersion, summary)
		if err := progress.RunStage(ctx, stage, func(ctx context.Context) error {
			db := db.WithContext(ctx)
			if !db.Migrator().HasTable(&entity.DatabaseVersion{}) {
				if err := db.Migrator().CreateTable(&entity.DatabaseVersion{}); err != nil {
					return fmt.Errorf("create database version table: %w", err)
				}
			}
			if err := baseline(ctx, db); err != nil {
				return fmt.Errorf("apply historical database migrations: %w", err)
			}
			return recordVersion(db, baselineVersion, summary)
		}); err != nil {
			return err
		}
	}
	if options.Rerun > 0 {
		step := steps[options.Rerun]
		stage := fmt.Sprintf("%06d (%s, rerun)", step.id, step.summary)
		return progress.RunStage(withParameters(ctx, options.Parameters[step.id]), stage, func(ctx context.Context) error {
			if err := step.apply(ctx, db.WithContext(ctx)); err != nil {
				return fmt.Errorf("rerun database migration %s: %w", stage, err)
			}
			return nil
		})
	}
	for _, step := range ordered {
		if step.id <= latest {
			continue
		}
		if options.StopAfter > 0 && step.id > options.StopAfter {
			break
		}
		stage := fmt.Sprintf("%06d (%s)", step.id, step.summary)
		if err := progress.RunStage(withParameters(ctx, options.Parameters[step.id]), stage, func(ctx context.Context) error {
			db := db.WithContext(ctx)
			if err := step.apply(ctx, db); err != nil {
				return fmt.Errorf("apply database migration %s: %w", stage, err)
			}
			return recordVersion(db, step.id, step.summary)
		}); err != nil {
			return err
		}
	}
	return nil
}

func validateOptions(options Options) error {
	if options.StopAfter > 0 && options.Rerun > 0 {
		return errors.New("--migrate-until and --migrate-rerun cannot be used together")
	}
	if options.StopAfter > 0 {
		if _, exists := steps[options.StopAfter]; !exists {
			return fmt.Errorf("unknown database migration version %06d", options.StopAfter)
		}
	}
	if options.Rerun > 0 {
		if _, exists := steps[options.Rerun]; !exists {
			return fmt.Errorf("unknown database migration version %06d", options.Rerun)
		}
	}
	for version, parameters := range options.Parameters {
		step, exists := steps[version]
		if !exists {
			return fmt.Errorf("unknown database migration version %06d in migration parameters", version)
		}
		for name, value := range parameters {
			if _, exists := step.parameters[name]; !exists {
				return fmt.Errorf("unknown parameter %q for database migration %06d", name, version)
			}
			if value == "" {
				return fmt.Errorf("empty value for parameter %q on database migration %06d", name, version)
			}
		}
	}
	return nil
}

func withParameters(ctx context.Context, parameters map[string]string) context.Context {
	if len(parameters) == 0 {
		return ctx
	}
	return context.WithValue(ctx, parametersKey{}, parameters)
}

// Parameter returns the value passed to the current migration for name.
func Parameter(ctx context.Context, name string) (string, bool) {
	parameters, _ := ctx.Value(parametersKey{}).(map[string]string)
	value, exists := parameters[name]
	return value, exists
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
	return nil
}

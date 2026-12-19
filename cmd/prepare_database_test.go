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

package main

import (
	"path/filepath"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"ragflow/internal/common"
	"ragflow/internal/entity"
	"ragflow/internal/testutil"
)

func openMetadataDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "metadata.db")), &gorm.Config{Logger: testutil.NewDBLogger()})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pool.Close() })
	return db
}

// Built-in templates and default settings change without a schema version, so a
// database that needs no migration must still receive the ones this build ships.
func TestPrepareDatabaseRefreshesBuiltinData(t *testing.T) {
	// The shipped files resolve from the repository root.
	t.Chdir("..")
	for _, serverType := range []common.ServerType{common.ServerTypeStandalone, common.ServerTypeMigrate} {
		t.Run(string(serverType), func(t *testing.T) {
			ctx := t.Context()
			db := openMetadataDB(t)
			if err := prepareDatabase(ctx, db, serverType, false); err != nil {
				t.Fatalf("first start: %v", err)
			}
			var shipped entity.CanvasTemplate
			if err := db.Where("id = ?", "1").Take(&shipped).Error; err != nil || len(shipped.DSL) == 0 {
				t.Fatalf("first start did not seed the Deep research template: %v", err)
			}
			var settings []entity.SystemSettings
			if err := db.Where("source = ?", "variable").Order("name").Find(&settings).Error; err != nil || len(settings) < 2 {
				t.Fatalf("first start seeded %d settings, err = %v", len(settings), err)
			}

			// Leave the rows as an older release and an operator would have.
			if err := db.Model(&entity.CanvasTemplate{}).Where("id = ?", shipped.ID).Update("dsl", entity.JSONMap{}).Error; err != nil {
				t.Fatal(err)
			}
			if err := db.Create(&entity.CanvasTemplate{ID: "retired"}).Error; err != nil {
				t.Fatal(err)
			}
			edited, missing := settings[0].Name, settings[1].Name
			if err := db.Model(&entity.SystemSettings{}).Where("name = ?", edited).Update("value", "operator value").Error; err != nil {
				t.Fatal(err)
			}
			if err := db.Where("name = ?", missing).Delete(&entity.SystemSettings{}).Error; err != nil {
				t.Fatal(err)
			}

			if err := prepareDatabase(ctx, db, serverType, false); err != nil {
				t.Fatalf("second start: %v", err)
			}
			var refreshed entity.CanvasTemplate
			if err := db.Where("id = ?", shipped.ID).Take(&refreshed).Error; err != nil {
				t.Fatal(err)
			}
			if len(refreshed.DSL) == 0 {
				t.Errorf("template %s kept its outdated DSL", shipped.ID)
			}
			var count int64
			if err := db.Model(&entity.CanvasTemplate{}).Where("id = ?", "retired").Count(&count).Error; err != nil || count != 0 {
				t.Errorf("retired template rows = %d, err = %v, want 0", count, err)
			}
			if err := db.Model(&entity.SystemSettings{}).Where("name = ?", missing).Count(&count).Error; err != nil || count != 1 {
				t.Errorf("new setting %s rows = %d, err = %v, want 1", missing, count, err)
			}
			var kept entity.SystemSettings
			if err := db.Where("name = ?", edited).Take(&kept).Error; err != nil || kept.Value != "operator value" {
				t.Errorf("operator setting %s = %q, err = %v, want it kept", edited, kept.Value, err)
			}
		})
	}
}

// Individual services share one database, so they only check it.
func TestPrepareDatabaseLeavesServicesReadOnly(t *testing.T) {
	t.Chdir("..")
	for _, serverType := range []common.ServerType{
		common.ServerTypeAPI, common.ServerTypeAdmin, common.ServerTypeIngestion, common.ServerTypeFileSyncer, common.ServerTypeChatter,
	} {
		t.Run(string(serverType), func(t *testing.T) {
			ctx := t.Context()
			db := openMetadataDB(t)
			if err := prepareDatabase(ctx, db, serverType, false); err == nil {
				t.Fatal("service started on an unmigrated database")
			}
			if err := prepareDatabase(ctx, db, common.ServerTypeMigrate, false); err != nil {
				t.Fatal(err)
			}
			for _, model := range []any{&entity.CanvasTemplate{}, &entity.SystemSettings{}} {
				if err := db.Where("1 = 1").Delete(model).Error; err != nil {
					t.Fatal(err)
				}
			}
			if err := prepareDatabase(ctx, db, serverType, false); err != nil {
				t.Fatal(err)
			}
			for _, model := range []any{&entity.CanvasTemplate{}, &entity.SystemSettings{}} {
				var count int64
				if err := db.Model(model).Count(&count).Error; err != nil || count != 0 {
					t.Errorf("service wrote %d %T rows, err = %v", count, model, err)
				}
			}
		})
	}
}

// A standalone server can run on the templates it already has, while --migrate
// must report that it did not update them.
func TestPrepareDatabaseTemplateFailure(t *testing.T) {
	t.Chdir("..")
	ctx := t.Context()
	db := openMetadataDB(t)
	if err := prepareDatabase(ctx, db, common.ServerTypeMigrate, false); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrator().DropTable(&entity.CanvasTemplate{}); err != nil {
		t.Fatal(err)
	}
	if err := prepareDatabase(ctx, db, common.ServerTypeStandalone, false); err != nil {
		t.Errorf("standalone start failed: %v", err)
	}
	if err := prepareDatabase(ctx, db, common.ServerTypeMigrate, false); err == nil {
		t.Error("--migrate hid the template failure")
	}
	if err := db.Migrator().DropTable(&entity.SystemSettings{}); err != nil {
		t.Fatal(err)
	}
	if err := prepareDatabase(ctx, db, common.ServerTypeStandalone, false); err == nil {
		t.Error("standalone start hid the settings failure")
	}
}

// An older build may only touch a newer database when the operator overrides the
// check, and --migrate never accepts the override.
func TestPrepareDatabaseNewerDatabase(t *testing.T) {
	t.Chdir("..")
	ctx := t.Context()
	db := openMetadataDB(t)
	if err := prepareDatabase(ctx, db, common.ServerTypeMigrate, false); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&entity.DatabaseVersion{ID: 999999}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&entity.CanvasTemplate{ID: "newer"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := prepareDatabase(ctx, db, common.ServerTypeMigrate, true); err == nil {
		t.Error("--migrate accepted a newer database")
	}
	if err := prepareDatabase(ctx, db, common.ServerTypeStandalone, false); err == nil {
		t.Error("standalone accepted a newer database without the override")
	}
	var count int64
	if err := db.Model(&entity.CanvasTemplate{}).Where("id = ?", "newer").Count(&count).Error; err != nil || count != 1 {
		t.Errorf("rejected start changed the newer templates: rows = %d, err = %v", count, err)
	}
	for _, serverType := range []common.ServerType{common.ServerTypeAPI, common.ServerTypeStandalone} {
		if err := prepareDatabase(ctx, db, serverType, true); err != nil {
			t.Errorf("%s rejected the override: %v", serverType, err)
		}
	}
}

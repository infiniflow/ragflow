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

//go:build !ee

package dao

import (
	"testing"

	"ragflow/internal/entity"
)

func TestMigrateLegacyLicenseKeepsIndeterminatePayloads(t *testing.T) {
	db := setupMigrationVersionTestDB(t, true)
	if err := db.AutoMigrate(&entity.License{}); err != nil {
		t.Fatalf("failed to migrate license: %v", err)
	}
	ctx := t.Context()
	payload := "opaque-payload"
	if err := db.Create(&entity.License{ID: "opaque", License: payload}).Error; err != nil {
		t.Fatalf("failed to seed license: %v", err)
	}

	// Without the license keys every payload classifies as unknown, so the
	// migration must neither delete rows nor record progress.
	for pass := range 2 {
		if err := migrateLegacyLicense(ctx, db); err != nil {
			t.Fatalf("migrateLegacyLicense() pass %d error = %v", pass, err)
		}
		var remaining entity.License
		if err := db.Where("id = ?", "opaque").Take(&remaining).Error; err != nil {
			t.Fatalf("pass %d removed the license row: %v", pass, err)
		}
		if remaining.License != payload {
			t.Fatalf("pass %d changed the license payload", pass)
		}
		version, err := GetDatabaseMigrationVersion(ctx, db)
		if err != nil {
			t.Fatalf("GetDatabaseMigrationVersion() error = %v", err)
		}
		if version != "" {
			t.Fatalf("pass %d recorded version %q, want no marker", pass, version)
		}
	}
}

func TestMigrateLegacyLicenseWithoutTable(t *testing.T) {
	db := setupMigrationVersionTestDB(t, true)
	ctx := t.Context()

	if err := migrateLegacyLicense(ctx, db); err != nil {
		t.Fatalf("migrateLegacyLicense() error = %v", err)
	}
	version, err := GetDatabaseMigrationVersion(ctx, db)
	if err != nil {
		t.Fatalf("GetDatabaseMigrationVersion() error = %v", err)
	}
	if version != licenseV2PreservedTargetVersion {
		t.Fatalf("version = %q, want %q", version, licenseV2PreservedTargetVersion)
	}
}

func TestMigrateLegacyLicenseSkipsNewerMarker(t *testing.T) {
	db := setupMigrationVersionTestDB(t, true)
	if err := db.AutoMigrate(&entity.License{}); err != nil {
		t.Fatalf("failed to migrate license: %v", err)
	}
	ctx := t.Context()
	if err := setDatabaseMigrationVersion(ctx, db, "v1.1.0-1-mt"); err != nil {
		t.Fatalf("setDatabaseMigrationVersion() error = %v", err)
	}
	if err := db.Create(&entity.License{ID: "current", License: "v2-format"}).Error; err != nil {
		t.Fatalf("failed to seed current license: %v", err)
	}

	if err := migrateLegacyLicense(ctx, db); err != nil {
		t.Fatalf("migrateLegacyLicense() error = %v", err)
	}
	var count int64
	if err := db.Model(&entity.License{}).Count(&count).Error; err != nil {
		t.Fatalf("count licenses: %v", err)
	}
	if count != 1 {
		t.Fatalf("license rows = %d, want 1", count)
	}
}

func TestLicenseCleanupTargetVersionRange(t *testing.T) {
	for _, target := range []string{licenseV1CleanupTargetVersion, licenseV2PreservedTargetVersion} {
		if shouldSkipMigration("v0.26.4-1-mt-59", target) {
			t.Fatalf("%s should run on the latest saas_v0.26.4-x tag", target)
		}
		if !shouldSkipMigration("v1.1.0-1-mt", target) {
			t.Fatalf("%s should be older than the 1.1.0-1-mt release tag", target)
		}
	}
}

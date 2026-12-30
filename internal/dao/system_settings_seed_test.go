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
	"testing"

	"ragflow/internal/entity"
	"ragflow/internal/testutil"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func TestInsertMissingSystemSettingsInsertsMissingAndKeepsExisting(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: testutil.NewDBLogger()})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err = db.AutoMigrate(&entity.SystemSettings{}); err != nil {
		t.Fatalf("migrate system settings: %v", err)
	}
	seeds := []entity.SystemSettings{
		{Name: "enable_whitelist", Source: "variable", DataType: "bool", Value: "true"},
		{Name: "mail.timeout", Source: "variable", DataType: "integer", Value: "10"},
		{Name: "sandbox.provider_type", Source: "variable", DataType: "string", Value: "self_managed"},
	}

	ctx := t.Context()
	rows, err := InsertMissingSystemSettings(ctx, db, seeds)
	if err != nil {
		t.Fatalf("insert system settings: %v", err)
	}
	if rows != 3 {
		t.Fatalf("inserted %d rows, want 3", rows)
	}
	// Idempotent: a second run must not duplicate rows.
	rows, err = InsertMissingSystemSettings(ctx, db, seeds)
	if err != nil {
		t.Fatalf("re-insert system settings: %v", err)
	}
	if rows != 0 {
		t.Fatalf("re-insert affected %d rows, want 0", rows)
	}

	var count int64
	if err = db.Model(&entity.SystemSettings{}).Count(&count).Error; err != nil {
		t.Fatalf("count system settings: %v", err)
	}
	if count != 3 {
		t.Fatalf("got %d rows, want 3", count)
	}

	// An operator-edited row keeps its value on reseed.
	if err = db.Model(&entity.SystemSettings{}).
		Where("name = ?", "enable_whitelist").
		Update("value", "false").Error; err != nil {
		t.Fatalf("edit seeded row: %v", err)
	}
	if _, err = InsertMissingSystemSettings(ctx, db, seeds); err != nil {
		t.Fatalf("re-insert after edit: %v", err)
	}
	var setting entity.SystemSettings
	if err = db.Where("name = ?", "enable_whitelist").Take(&setting).Error; err != nil {
		t.Fatalf("read seeded row: %v", err)
	}
	if setting.Value != "false" {
		t.Fatalf("existing row was overwritten: got value %q, want \"false\"", setting.Value)
	}
}

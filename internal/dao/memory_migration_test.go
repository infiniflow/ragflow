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
	"fmt"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"ragflow/internal/entity"
)

func setupMemoryMigrationTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.NewReplacer("/", "_", " ", "_").Replace(t.Name()))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{TranslateError: true, Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("failed to open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("failed to get sql DB: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	return db
}

// TestMemoryDecisionColumnsRenamedInPlace pins the rename: the operator's
// configuration follows the column to its new name instead of being stranded in
// the old one.
func TestMemoryDecisionColumnsRenamedInPlace(t *testing.T) {
	db := setupMemoryMigrationTestDB(t)
	// The table as an earlier build created it: the decision columns still named
	// after the chat model they never were.
	create := `CREATE TABLE memory (
		id char(32) PRIMARY KEY,
		name varchar(128) NOT NULL,
		decision_llm_id varchar(128),
		tenant_decision_llm_id char(35)
	)`
	if err := db.Exec(create).Error; err != nil {
		t.Fatalf("create legacy memory table: %v", err)
	}
	if err := db.Exec(`INSERT INTO memory (id, name, decision_llm_id, tenant_decision_llm_id) VALUES ('m1', 'test', 'sysone@x@decision', 'row-1')`).Error; err != nil {
		t.Fatalf("seed row: %v", err)
	}

	if err := migrateMemoryDecisionColumns(context.Background(), db); err != nil {
		t.Fatalf("migrateMemoryDecisionColumns() = %v", err)
	}

	migrator := db.Migrator()
	if migrator.HasColumn(&entity.Memory{}, "decision_llm_id") {
		t.Fatal("the old decision column survived the rename")
	}
	if !migrator.HasColumn(&entity.Memory{}, "decision_id") || !migrator.HasColumn(&entity.Memory{}, "tenant_decision_id") {
		t.Fatal("the renamed decision columns are missing")
	}
	var decision, tenantDecision string
	row := db.Raw(`SELECT decision_id, tenant_decision_id FROM memory WHERE id = 'm1'`).Row()
	if err := row.Scan(&decision, &tenantDecision); err != nil {
		t.Fatalf("read renamed row: %v", err)
	}
	if decision != "sysone@x@decision" || tenantDecision != "row-1" {
		t.Fatalf("configuration did not follow the rename: %q / %q", decision, tenantDecision)
	}

	// A second startup must be a no-op, not a second rename attempt.
	if err := migrateMemoryDecisionColumns(context.Background(), db); err != nil {
		t.Fatalf("second run = %v", err)
	}
}

// TestMemoryDecisionColumnsCopiesWhenBothExist covers the startup that created
// the new column before the rename ran: the configured value is still carried
// over, and the stale column is left alone rather than dropped.
func TestMemoryDecisionColumnsCopiesWhenBothExist(t *testing.T) {
	db := setupMemoryMigrationTestDB(t)
	create := `CREATE TABLE memory (
		id char(32) PRIMARY KEY,
		name varchar(128) NOT NULL,
		decision_llm_id varchar(128),
		tenant_decision_llm_id char(35),
		decision_id varchar(256),
		tenant_decision_id char(35)
	)`
	if err := db.Exec(create).Error; err != nil {
		t.Fatalf("create memory table: %v", err)
	}
	if err := db.Exec(`INSERT INTO memory (id, name, decision_llm_id, tenant_decision_llm_id) VALUES ('m1', 'test', 'sysone@x@decision', 'row-1')`).Error; err != nil {
		t.Fatalf("seed row: %v", err)
	}

	if err := migrateMemoryDecisionColumns(context.Background(), db); err != nil {
		t.Fatalf("migrateMemoryDecisionColumns() = %v", err)
	}

	var decision, tenantDecision string
	row := db.Raw(`SELECT decision_id, tenant_decision_id FROM memory WHERE id = 'm1'`).Row()
	if err := row.Scan(&decision, &tenantDecision); err != nil {
		t.Fatalf("read copied row: %v", err)
	}
	if decision != "sysone@x@decision" || tenantDecision != "row-1" {
		t.Fatalf("values were not copied: %q / %q", decision, tenantDecision)
	}
}

// TestMemoryDecisionColumnsSkipsMissingTable keeps a fresh database a no-op: the
// table is created by AutoMigrate, which runs after this step.
func TestMemoryDecisionColumnsSkipsMissingTable(t *testing.T) {
	db := setupMemoryMigrationTestDB(t)
	if err := migrateMemoryDecisionColumns(context.Background(), db); err != nil {
		t.Fatalf("migrateMemoryDecisionColumns() = %v, want a no-op", err)
	}
}

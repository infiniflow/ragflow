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
	"fmt"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"ragflow/internal/entity"
)

func setupMemoryPipelineMigrationDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := fmt.Sprintf("file:memory-pipeline-%s?mode=memory&cache=shared", t.Name())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("get sql db: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	return db
}

func TestAddMemoryPipelineSchemaUpgradesExistingStore(t *testing.T) {
	db := setupMemoryPipelineMigrationDB(t)
	for _, stmt := range []string{
		`CREATE TABLE memory (
			id char(32) PRIMARY KEY,
			name varchar(128) NOT NULL,
			decision_llm_id varchar(128),
			tenant_decision_llm_id char(35)
		)`,
		`INSERT INTO memory (id, name, decision_llm_id, tenant_decision_llm_id) VALUES ('m1', 'Mine', 'model-x', 'tenant-model-x')`,
		`CREATE TABLE memory_task (
			task_id char(32) PRIMARY KEY,
			memory_id char(32) NOT NULL,
			source_id integer NOT NULL,
			state varchar(16) NOT NULL
		)`,
		`INSERT INTO memory_task (task_id, memory_id, source_id, state) VALUES ('t1', 'm1', 42, 'pending')`,
		`CREATE TABLE knowledgebase (
			id char(32) PRIMARY KEY,
			name varchar(128) NOT NULL
		)`,
		`INSERT INTO knowledgebase (id, name) VALUES ('kb1', 'KB')`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("prepare legacy schema: %v", err)
		}
	}

	// Applying twice mirrors a retry after the schema change committed before
	// the migration version was recorded.
	for attempt := 1; attempt <= 2; attempt++ {
		if err := addMemoryPipelineSchema(context.Background(), db); err != nil {
			t.Fatalf("attempt %d: addMemoryPipelineSchema() = %v", attempt, err)
		}
	}

	migrator := db.Migrator()
	for _, column := range []string{"decision_id", "tenant_decision_id", "rerank_id", "tenant_rerank_id"} {
		if !migrator.HasColumn(&memoryPipelineColumns{}, column) {
			t.Fatalf("memory.%s was not added", column)
		}
	}
	for _, column := range []string{"memory_facts_task_id", "memory_facts_task_finish_at", "memory_notes_task_id", "memory_notes_task_finish_at"} {
		if !migrator.HasColumn(&knowledgebaseMemoryColumns{}, column) {
			t.Fatalf("knowledgebase.%s was not added", column)
		}
	}
	if !migrator.HasColumn(&memoryTaskKindColumn{}, "kind") {
		t.Fatal("memory_task.kind was not added")
	}
	if !migrator.HasTable(&memoryConsolidationTable{}) {
		t.Fatal("memory_consolidation table was not created")
	}
	for _, index := range []string{
		"idx_memory_tenant_decision_id", "idx_memory_tenant_rerank_id",
		"idx_memory_task_kind",
		"idx_knowledgebase_memory_facts_task_id", "idx_knowledgebase_memory_notes_task_id",
	} {
		var model any = &memoryPipelineColumns{}
		if index == "idx_memory_task_kind" {
			model = &memoryTaskKindColumn{}
		} else if index == "idx_knowledgebase_memory_facts_task_id" || index == "idx_knowledgebase_memory_notes_task_id" {
			model = &knowledgebaseMemoryColumns{}
		}
		if !migrator.HasIndex(model, index) {
			t.Fatalf("index %s was not created", index)
		}
	}

	var memory struct {
		DecisionID       *string `gorm:"column:decision_id"`
		TenantDecisionID *string `gorm:"column:tenant_decision_id"`
		RerankID         *string `gorm:"column:rerank_id"`
		TenantRerankID   *string `gorm:"column:tenant_rerank_id"`
	}
	if err := db.Raw(`SELECT decision_id, tenant_decision_id, rerank_id, tenant_rerank_id FROM memory WHERE id = 'm1'`).Scan(&memory).Error; err != nil {
		t.Fatalf("query upgraded memory row: %v", err)
	}
	if memory.DecisionID == nil || *memory.DecisionID != "model-x" {
		t.Fatalf("memory.decision_id = %v, want the renamed legacy value", memory.DecisionID)
	}
	if memory.TenantDecisionID == nil || *memory.TenantDecisionID != "tenant-model-x" {
		t.Fatalf("memory.tenant_decision_id = %v, want the renamed legacy value", memory.TenantDecisionID)
	}
	if memory.RerankID != nil || memory.TenantRerankID != nil {
		t.Fatalf("new nullable columns = %v/%v, want NULL on existing rows", memory.RerankID, memory.TenantRerankID)
	}

	var kind string
	if err := db.Raw(`SELECT kind FROM memory_task WHERE task_id = 't1'`).Scan(&kind).Error; err != nil {
		t.Fatalf("query upgraded memory_task row: %v", err)
	}
	if kind != "extract" {
		t.Fatalf("memory_task.kind = %q, want extract for existing rows", kind)
	}
}

// TestMemoryPipelineMigrationUpgradesAVersion19Store drives the startup path:
// an initialized database at the previous latest version must be detected as
// needing migration and receive the memory pipeline schema from step 000020.
func TestMemoryPipelineMigrationUpgradesAVersion19Store(t *testing.T) {
	ctx := t.Context()
	db := openMigrationTestDB(t)
	for _, stmt := range []string{
		`CREATE TABLE memory (id char(32) PRIMARY KEY, name varchar(128) NOT NULL)`,
		`INSERT INTO memory (id, name) VALUES ('m1', 'Mine')`,
		`CREATE TABLE memory_task (task_id char(32) PRIMARY KEY, memory_id char(32) NOT NULL, source_id integer NOT NULL, state varchar(16) NOT NULL)`,
		`CREATE TABLE knowledgebase (id char(32) PRIMARY KEY, name varchar(128) NOT NULL)`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("prepare version 19 schema: %v", err)
		}
	}
	if err := db.AutoMigrate(&entity.DatabaseVersion{}); err != nil {
		t.Fatalf("create database_version: %v", err)
	}
	if err := db.Create(&entity.DatabaseVersion{ID: 19, Summary: "Journal a fresh memory pipeline version"}).Error; err != nil {
		t.Fatalf("record version 19: %v", err)
	}

	needed, err := NeedsMigration(ctx, db, false)
	if err != nil || !needed {
		t.Fatalf("NeedsMigration(version 19) = %v, %v; want true, nil", needed, err)
	}
	if err := Migrate(ctx, db); err != nil {
		t.Fatalf("Migrate() = %v", err)
	}
	if !db.Migrator().HasColumn(&memoryPipelineColumns{}, "decision_id") {
		t.Fatal("migration did not add memory.decision_id")
	}
	if !db.Migrator().HasTable(&memoryConsolidationTable{}) {
		t.Fatal("migration did not create memory_consolidation")
	}
	latest, initialized, err := readVersion(ctx, db)
	if err != nil || !initialized || latest != appDatabaseVersion {
		t.Fatalf("version after migration = %d/%v, err = %v; want %d", latest, initialized, err, appDatabaseVersion)
	}
	needed, err = NeedsMigration(ctx, db, false)
	if err != nil || needed {
		t.Fatalf("NeedsMigration(after upgrade) = %v, %v; want false, nil", needed, err)
	}
}

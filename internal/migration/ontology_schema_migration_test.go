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
	"sort"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"ragflow/internal/entity"
)

func openSchemaMigrationDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := fmt.Sprintf("file:schema-migration-%s?mode=memory&cache=shared", t.Name())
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

func tableColumnNames(t *testing.T, db *gorm.DB, table string) []string {
	t.Helper()
	cols, err := db.Migrator().ColumnTypes(table)
	if err != nil {
		t.Fatalf("read columns of %s: %v", table, err)
	}
	names := make([]string, 0, len(cols))
	for _, col := range cols {
		names = append(names, col.Name())
	}
	sort.Strings(names)
	return names
}

func tableIndexNames(t *testing.T, db *gorm.DB, table string) []string {
	t.Helper()
	var names []string
	err := db.Raw(
		"SELECT name FROM sqlite_master WHERE type = 'index' AND tbl_name = ? AND name NOT LIKE 'sqlite_%' ORDER BY name",
		table,
	).Scan(&names).Error
	if err != nil {
		t.Fatalf("read indexes of %s: %v", table, err)
	}
	return names
}

func assertTableMatchesEntitySchema(t *testing.T, upgraded, fresh *gorm.DB, table string) {
	t.Helper()
	gotCols, wantCols := tableColumnNames(t, upgraded, table), tableColumnNames(t, fresh, table)
	if fmt.Sprint(gotCols) != fmt.Sprint(wantCols) {
		t.Errorf("%s columns = %v, want %v", table, gotCols, wantCols)
	}
	gotIdx, wantIdx := tableIndexNames(t, upgraded, table), tableIndexNames(t, fresh, table)
	if fmt.Sprint(gotIdx) != fmt.Sprint(wantIdx) {
		t.Errorf("%s indexes = %v, want %v", table, gotIdx, wantIdx)
	}
}

// legacyCompilationTemplate is the compilation_template shape before the
// lifecycle columns were added, used to build an existing deployment's table.
type legacyCompilationTemplate struct {
	ID          string  `gorm:"column:id;primaryKey;size:32"`
	UserID      string  `gorm:"column:user_id;size:32;not null;default:'';index"`
	TenantID    *string `gorm:"column:tenant_id;size:32;index"`
	GroupID     *string `gorm:"column:group_id;size:32;index"`
	Name        string  `gorm:"column:name;size:128;not null;index"`
	Description *string `gorm:"column:description;type:text"`
	Kind        string  `gorm:"column:kind;size:64;not null;index"`
	Config      string  `gorm:"column:config;type:text;not null"`
	IsBuiltin   bool    `gorm:"column:is_builtin;not null;default:false;index"`
	Status      *string `gorm:"column:status;size:1;default:1;index"`
	MigrationSchemaBaseModel
}

func (legacyCompilationTemplate) TableName() string { return "compilation_template" }

func TestAddCompilationTemplateLifecycleColumnsUpgradesExistingStore(t *testing.T) {
	db := openSchemaMigrationDB(t)
	ctx := context.Background()
	if err := db.AutoMigrate(&legacyCompilationTemplate{}); err != nil {
		t.Fatalf("create legacy compilation_template: %v", err)
	}
	if err := db.Exec(
		`INSERT INTO compilation_template (id, user_id, name, kind, config, is_builtin) VALUES ('tpl1', 'u1', 'Model', 'ontology', '{}', 0)`,
	).Error; err != nil {
		t.Fatalf("seed legacy compilation_template: %v", err)
	}

	for attempt := 1; attempt <= 2; attempt++ {
		if err := addCompilationTemplateLifecycleColumns(ctx, db); err != nil {
			t.Fatalf("attempt %d: addCompilationTemplateLifecycleColumns() = %v", attempt, err)
		}
	}

	migrator := db.Migrator()
	for _, column := range []string{
		"mcp_servers", "version", "publish_status", "published_at",
		"published_by", "review_note", "reviewed_by", "reviewed_at",
	} {
		if !migrator.HasColumn(&compilationTemplateLifecycleColumns{}, column) {
			t.Fatalf("compilation_template.%s was not added", column)
		}
	}
	for _, index := range []string{
		"idx_compilation_template_version",
		"idx_compilation_template_publish_status",
	} {
		if !migrator.HasIndex(&compilationTemplateLifecycleColumns{}, index) {
			t.Fatalf("compilation_template index %s was not created", index)
		}
	}
	var row struct {
		Version       int
		PublishStatus string
	}
	if err := db.Raw(`SELECT version, publish_status FROM compilation_template WHERE id = 'tpl1'`).Scan(&row).Error; err != nil {
		t.Fatalf("read upgraded row: %v", err)
	}
	if row.Version != 0 || row.PublishStatus != "draft" {
		t.Fatalf("existing row defaults = version %d / status %q, want 0 / draft", row.Version, row.PublishStatus)
	}

	fresh := openSchemaMigrationDB(t)
	if err := fresh.AutoMigrate(&entity.CompilationTemplate{}); err != nil {
		t.Fatalf("fresh AutoMigrate: %v", err)
	}
	assertTableMatchesEntitySchema(t, db, fresh, "compilation_template")
}

func TestAddOntologySchemaCreatesTablesAndBackfillsDatasetRefs(t *testing.T) {
	db := openSchemaMigrationDB(t)
	ctx := context.Background()
	for _, stmt := range []string{
		`CREATE TABLE knowledgebase (
			id char(32) PRIMARY KEY,
			tenant_id char(32) NOT NULL,
			parser_config text
		)`,
		`INSERT INTO knowledgebase (id, tenant_id, parser_config) VALUES
			('kb1', 'tenant1', '{"compilation_template_group_id":"group-1","compilation_template_ids":["tpl-1","tpl-2"]}')`,
		`INSERT INTO knowledgebase (id, tenant_id, parser_config) VALUES
			('kb2', 'tenant1', '{"llm_id":"chat@model"}')`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("prepare legacy knowledgebase: %v", err)
		}
	}

	for attempt := 1; attempt <= 2; attempt++ {
		if err := addOntologySchema(ctx, db); err != nil {
			t.Fatalf("attempt %d: addOntologySchema() = %v", attempt, err)
		}
	}

	migrator := db.Migrator()
	for _, table := range []string{
		"compilation_template_version",
		"dataset_model_ref",
		"ontology_action_binding",
		"ontology_action_execution",
		"ontology_action_contract_edit",
		"ontology_insight",
		"ontology_drift_dismissal",
	} {
		if !migrator.HasTable(table) {
			t.Fatalf("table %s was not created", table)
		}
	}

	var refs []struct {
		DatasetID string
		TenantID  string
		RefType   string
		ModelRef  string
	}
	if err := db.Raw(
		`SELECT dataset_id, tenant_id, ref_type, model_ref FROM dataset_model_ref ORDER BY ref_type, model_ref`,
	).Scan(&refs).Error; err != nil {
		t.Fatalf("read dataset_model_ref: %v", err)
	}
	want := []struct{ datasetID, tenantID, refType, modelRef string }{
		{"kb1", "tenant1", "group", "group-1"},
		{"kb1", "tenant1", "template", "tpl-1"},
		{"kb1", "tenant1", "template", "tpl-2"},
	}
	if len(refs) != len(want) {
		t.Fatalf("dataset_model_ref rows = %+v, want %+v", refs, want)
	}
	for i, row := range refs {
		if row.DatasetID != want[i].datasetID || row.TenantID != want[i].tenantID ||
			row.RefType != want[i].refType || row.ModelRef != want[i].modelRef {
			t.Fatalf("dataset_model_ref[%d] = %+v, want %+v", i, row, want[i])
		}
	}

	fresh := openSchemaMigrationDB(t)
	for _, model := range []any{
		&entity.CompilationTemplateVersion{},
		&entity.DatasetModelRef{},
		&entity.OntologyActionBinding{},
		&entity.OntologyActionExecution{},
		&entity.OntologyActionContractEdit{},
		&entity.OntologyInsight{},
		&entity.OntologyDriftDismissal{},
	} {
		if err := fresh.AutoMigrate(model); err != nil {
			t.Fatalf("fresh AutoMigrate(%T): %v", model, err)
		}
	}
	for _, table := range []string{
		"compilation_template_version",
		"dataset_model_ref",
		"ontology_action_binding",
		"ontology_action_execution",
		"ontology_action_contract_edit",
		"ontology_insight",
		"ontology_drift_dismissal",
	} {
		assertTableMatchesEntitySchema(t, db, fresh, table)
	}
}

// TestVersion19UpgradeRepairsAllRuntimeSchema drives the runner from a version
// 19 database shaped before this feature: the ontology tables are absent, the
// template lacks its lifecycle columns, and the memory pipeline schema is
// missing. Step 20 and the steps above it must bring all of it up to date, so
// an existing local deployment starts cleanly.
func TestVersion19UpgradeRepairsAllRuntimeSchema(t *testing.T) {
	db := openSchemaMigrationDB(t)
	ctx := context.Background()
	if err := db.AutoMigrate(&entity.DatabaseVersion{}, &legacyCompilationTemplate{}); err != nil {
		t.Fatalf("create legacy versioned schema: %v", err)
	}
	for _, stmt := range []string{
		`CREATE TABLE knowledgebase (id char(32) PRIMARY KEY, tenant_id char(32) NOT NULL, parser_config text)`,
		`INSERT INTO knowledgebase (id, tenant_id, parser_config) VALUES ('kb1', 'tenant1', '{"compilation_template_group_id":"group-1"}')`,
		`CREATE TABLE memory (id char(32) PRIMARY KEY, name varchar(128) NOT NULL)`,
		`INSERT INTO memory (id, name) VALUES ('m1', 'Mine')`,
		`CREATE TABLE memory_task (task_id char(32) PRIMARY KEY, memory_id char(32) NOT NULL, source_id integer NOT NULL, state varchar(16) NOT NULL)`,
		`INSERT INTO memory_task (task_id, memory_id, source_id, state) VALUES ('t1', 'm1', 42, 'pending')`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("prepare legacy schema: %v", err)
		}
	}
	for id := 0; id <= 19; id++ {
		if err := recordVersion(db, id, "Completed migration through version 19"); err != nil {
			t.Fatalf("record migration %d: %v", id, err)
		}
	}

	needed, err := NeedsMigration(ctx, db, false)
	if err != nil || !needed {
		t.Fatalf("NeedsMigration(version 19) = %v, %v; want true, nil", needed, err)
	}
	if err := Migrate(ctx, db); err != nil {
		t.Fatalf("Migrate() = %v", err)
	}

	migrator := db.Migrator()
	if !migrator.HasTable("ontology_insight") || !migrator.HasTable("dataset_model_ref") {
		t.Fatal("ontology tables were not created")
	}
	if !migrator.HasColumn(&compilationTemplateLifecycleColumns{}, "mcp_servers") {
		t.Fatal("compilation_template.mcp_servers was not added")
	}
	if !migrator.HasColumn(&memoryPipelineColumns{}, "decision_id") {
		t.Fatal("memory.decision_id was not repaired")
	}
	if !migrator.HasColumn(&memoryTaskKindColumn{}, "kind") {
		t.Fatal("memory_task.kind was not repaired")
	}
	if !migrator.HasTable(&memoryConsolidationTable{}) {
		t.Fatal("memory_consolidation was not repaired")
	}
	var refCount int64
	if err := db.Table("dataset_model_ref").Count(&refCount).Error; err != nil {
		t.Fatalf("count dataset_model_ref: %v", err)
	}
	if refCount != 1 {
		t.Fatalf("dataset_model_ref rows = %d, want 1", refCount)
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

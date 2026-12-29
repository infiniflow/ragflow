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
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/glebarez/sqlite"
	"github.com/lib/pq"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"

	"ragflow/internal/common"
	"ragflow/internal/entity"
	"ragflow/internal/testutil"
)

// tenantModelIDWidth is the width every tenant model-id column converges on.
// It is the same constant migrateColumnWidths widens to on purpose: a spec that
// declared a different width would narrow the column on every startup and let
// the widening migration restore it right after.
const tenantModelIDWidth = int(common.GroupModelRefWidth)

func TestKnowledgeCompileQueuesHaveNoPrimaryKey(t *testing.T) {
	for _, model := range []interface{}{&entity.KnowledgeCompileBacklog{}, &entity.KnowledgeCompileInflight{}} {
		parsed, err := schema.Parse(model, &sync.Map{}, schema.NamingStrategy{})
		if err != nil {
			t.Fatalf("parse %T schema: %v", model, err)
		}
		if len(parsed.PrimaryFields) != 0 || parsed.FieldsByName["ID"] != nil {
			t.Fatalf("%s must have no primary key or ID", parsed.Table)
		}
		indexes := parsed.ParseIndexes()
		if len(indexes) != 1 {
			t.Fatalf("%s indexes = %v, want one queue index", parsed.Table, indexes)
		}
		for _, index := range indexes {
			if index.Class == "UNIQUE" || len(index.Fields) != 2 ||
				index.Fields[0].DBName != "dataset_id" || index.Fields[1].DBName != "queue_position" {
				t.Fatalf("unexpected queue index: %+v", index)
			}
		}
	}
}

// setupOrphanColumnTestDB builds the narrow shape discardOrphanedColumnValues
// needs: a table holding values left over from an int column widened to hold
// hex model ids.
func setupOrphanColumnTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: testutil.NewDBLogger(), TranslateError: true})
	if err != nil {
		t.Fatalf("failed to open sqlite: %v", err)
	}
	if err = db.Exec("CREATE TABLE legacy_dialog (id TEXT PRIMARY KEY, tenant_llm_id TEXT)").Error; err != nil {
		t.Fatalf("failed to create legacy_dialog: %v", err)
	}
	return db
}

// TestApplyColumnSpecsBatchesNonAdjacentTableColumns pins the one-ALTER-per-table
// behavior when a table's specs are split apart in the input. modifyColumnTypes
// lists the knowledgebase datetime specs before appending tenantModelIDColumnSpecs,
// which is sorted by table and puts dialog's specs between them and
// knowledgebase.tenant_embd_id. All three knowledgebase columns must still share
// one ALTER instead of triggering two full-table copies.
func TestApplyColumnSpecsBatchesNonAdjacentTableColumns(t *testing.T) {
	db, mock := openMySQLSpecMock(t)
	specs := []columnSpec{
		{table: "knowledgebase", column: "raptor_task_finish_at", columnType: "datetime", definition: "datetime", nullable: true},
		{table: "knowledgebase", column: "mindmap_task_finish_at", columnType: "datetime", definition: "datetime", nullable: true},
		{table: "dialog", column: "tenant_llm_id", columnType: "varchar(35)", definition: "varchar(35)", nullable: true},
		{table: "knowledgebase", column: "tenant_embd_id", columnType: "varchar(35)", definition: "varchar(35)", nullable: true},
	}

	expectSchemaLookups(mock, "knowledgebase", "raptor_task_finish_at", "varchar(32)", "YES")
	mock.ExpectQuery(`SELECT COLUMN_TYPE AS column_type, IS_NULLABLE AS is_nullable`).
		WithArgs("knowledgebase", "mindmap_task_finish_at").
		WillReturnRows(sqlmock.NewRows([]string{"column_type", "is_nullable"}).AddRow("varchar(32)", "YES"))
	mock.ExpectQuery(`SELECT COLUMN_TYPE AS column_type, IS_NULLABLE AS is_nullable`).
		WithArgs("knowledgebase", "tenant_embd_id").
		WillReturnRows(sqlmock.NewRows([]string{"column_type", "is_nullable"}).AddRow("int", "NO"))
	mock.ExpectExec(`ALTER TABLE knowledgebase MODIFY COLUMN raptor_task_finish_at datetime, MODIFY COLUMN mindmap_task_finish_at datetime, MODIFY COLUMN tenant_embd_id varchar\(35\)`).
		WillReturnResult(sqlmock.NewResult(0, 0))
	expectSchemaLookups(mock, "dialog", "tenant_llm_id", "int", "NO")
	mock.ExpectExec(`ALTER TABLE dialog MODIFY COLUMN tenant_llm_id varchar\(35\)`).
		WillReturnResult(sqlmock.NewResult(0, 0))

	if err := applyColumnSpecs(context.Background(), db, specs); err != nil {
		t.Fatalf("applyColumnSpecs on non-adjacent columns: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet sqlmock expectations: %v", err)
	}
}

// TestTenantModelIDColumnSpecsMirrorsBackfillFields guards the shared inventory:
// the type repair and the backfill must cover exactly the same columns, and the
// order must be stable so consecutive startups log identically.
// TestApplyColumnSpecsBatchesAdjacentTableColumns pins the one-ALTER-per-table
// behavior. Each MODIFY on MySQL rebuilds the table, so two tenant columns that
// both need widening must share a single ALTER instead of triggering two table
// copies.
func TestApplyColumnSpecsBatchesAdjacentTableColumns(t *testing.T) {
	db, mock := openMySQLSpecMock(t)
	specs := []columnSpec{
		{table: "tenant", column: "tenant_llm_id", columnType: "varchar(35)", definition: "varchar(35)", nullable: true},
		{table: "tenant", column: "tenant_embd_id", columnType: "varchar(35)", definition: "varchar(35)", nullable: true},
	}

	expectSchemaLookups(mock, "tenant", "tenant_llm_id", "int", "NO")
	mock.ExpectQuery(`SELECT COLUMN_TYPE AS column_type, IS_NULLABLE AS is_nullable`).
		WithArgs("tenant", "tenant_embd_id").
		WillReturnRows(sqlmock.NewRows([]string{"column_type", "is_nullable"}).AddRow("int", "NO"))
	mock.ExpectExec(`ALTER TABLE tenant MODIFY COLUMN tenant_llm_id varchar\(35\), MODIFY COLUMN tenant_embd_id varchar\(35\)`).
		WillReturnResult(sqlmock.NewResult(0, 0))

	if err := applyColumnSpecs(context.Background(), db, specs); err != nil {
		t.Fatalf("applyColumnSpecs on narrow columns: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet sqlmock expectations: %v", err)
	}

	// Converged shape: no ALTER at all.
	expectSchemaLookups(mock, "tenant", "tenant_llm_id", "varchar(35)", "YES")
	mock.ExpectQuery(`SELECT COLUMN_TYPE AS column_type, IS_NULLABLE AS is_nullable`).
		WithArgs("tenant", "tenant_embd_id").
		WillReturnRows(sqlmock.NewRows([]string{"column_type", "is_nullable"}).AddRow("varchar(35)", "YES"))
	if err := applyColumnSpecs(context.Background(), db, specs); err != nil {
		t.Fatalf("applyColumnSpecs on converged columns: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("the converged columns must trigger no further DDL: %v", err)
	}
}

func TestTenantModelIDColumnSpecsMirrorsBackfillFields(t *testing.T) {
	want := 0
	for _, fields := range tenantModelIDFields {
		want += len(fields)
	}

	specs := tenantModelIDColumnSpecs()
	if len(specs) != want {
		t.Fatalf("spec count = %d, want %d", len(specs), want)
	}

	got := map[string]columnSpec{}
	for _, spec := range specs {
		got[spec.table+"."+spec.column] = spec
	}

	for table, fields := range tenantModelIDFields {
		for _, field := range fields {
			spec, ok := got[table+"."+field.tenantIDColumn]
			if !ok {
				t.Fatalf("missing spec for %s.%s", table, field.tenantIDColumn)
			}
			wantType := fmt.Sprintf("varchar(%d)", tenantModelIDWidth)
			if spec.columnType != wantType || spec.definition != wantType {
				t.Errorf("%s.%s types = %q/%q, want %q/%q",
					table, field.tenantIDColumn, spec.columnType, spec.definition, wantType, wantType)
			}
			if !spec.nullable {
				t.Errorf("%s.%s nullable = false, want true", table, field.tenantIDColumn)
			}
			if want := []int{tenantModelIDLength, tenantModelIDWidth}; !slices.Equal(spec.keepLengths, want) {
				t.Errorf("%s.%s keepLengths = %v, want %v", table, field.tenantIDColumn, spec.keepLengths, want)
			}
			if strings.Contains(spec.column, "`") {
				t.Errorf("%s.%s column carries a backtick: %q", table, field.tenantIDColumn, spec.column)
			}
		}
	}

	again := tenantModelIDColumnSpecs()
	for i := range specs {
		if !sameColumnSpec(specs[i], again[i]) {
			t.Fatalf("spec order is not deterministic at index %d: %v then %v", i, specs[i], again[i])
		}
	}
}

func TestPopulateTenantModelIDColumnBatchesUpdates(t *testing.T) {
	db := setupMigrationVersionTestDB(t, false)
	if err := db.Exec("CREATE TABLE dialog (id TEXT PRIMARY KEY, tenant_id TEXT, llm_id TEXT, tenant_llm_id TEXT)").Error; err != nil {
		t.Fatal(err)
	}
	const firstModelID = "11111111111111111111111111111111"
	const secondModelID = "22222222222222222222222222222222"
	const existingModelID = "33333333333333333333333333333333"
	if err := db.Exec(`
		WITH RECURSIVE ids(n) AS (SELECT 1 UNION ALL SELECT n + 1 FROM ids WHERE n < 257)
		INSERT INTO dialog
		SELECT 'dialog-' || n, 'tenant-a', 'first@default@provider', NULL FROM ids
		UNION ALL SELECT 'second', 'tenant-a', 'second@default@provider', 'old'
		UNION ALL SELECT 'unknown', 'tenant-a', 'unknown@default@provider', 'old'
		UNION ALL SELECT 'existing', 'tenant-a', 'first@default@provider', ?
		UNION ALL SELECT 'no-legacy-value', 'tenant-a', '', 'keep'
	`, existingModelID).Error; err != nil {
		t.Fatal(err)
	}
	updateStatements := 0
	if err := db.Callback().Update().After("gorm:update").Register("test:count_model_id_updates", func(*gorm.DB) {
		updateStatements++
	}); err != nil {
		t.Fatal(err)
	}
	lookup := map[tenantModelLookupKey]string{
		{"tenant-a", "first", "default", "provider", "chat"}:  firstModelID,
		{"tenant-a", "second", "default", "provider", "chat"}: secondModelID,
	}
	field := tenantModelIDField{"tenant_llm_id", "llm_id", "chat"}
	updated, err := populateTenantModelIDTable(db.WithContext(t.Context()), "dialog", []tenantModelIDField{field}, lookup)
	if err != nil {
		t.Fatal(err)
	}
	if updated != 259 || updateStatements != 2 {
		t.Fatalf("updated %d rows in %d statements, want 259 rows in 2 statements", updated, updateStatements)
	}

	var counts []struct {
		Value string
		Count int
	}
	if err := db.Table("dialog").Select("tenant_llm_id AS value, COUNT(*) AS count").Group("tenant_llm_id").Scan(&counts).Error; err != nil {
		t.Fatal(err)
	}
	want := map[string]int{firstModelID: 257, secondModelID: 1, existingModelID: 1, "": 1, "keep": 1}
	if len(counts) != len(want) {
		t.Fatalf("model ID counts = %v, want %v", counts, want)
	}
	for _, row := range counts {
		if row.Count != want[row.Value] {
			t.Errorf("model ID %q has %d rows, want %d", row.Value, row.Count, want[row.Value])
		}
	}
}

// sameColumnSpec compares two specs field by field. columnSpec carries a slice,
// so it is no longer comparable with ==.
func sameColumnSpec(a, b columnSpec) bool {
	return a.table == b.table &&
		a.column == b.column &&
		a.columnType == b.columnType &&
		a.nullable == b.nullable &&
		a.definition == b.definition &&
		slices.Equal(a.keepLengths, b.keepLengths)
}

// TestIsDuplicateColumnErrorClassification pins the convergence criteria for
// "the column is already there": MySQL's Error 1060 pairing on the MySQL wire
// and the typed duplicate-object SQLSTATEs on the Vastbase connection. A bare
// "already exists" text match is intentionally out — unrelated failures
// phrase themselves that way.
func TestIsDuplicateColumnErrorClassification(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"mysql duplicate column", errors.New("Error 1060: Duplicate column name 'pipeline_log_id'"), true},
		{"mysql other error", errors.New("Error 1054: Unknown column 'x' in 'where clause'"), false},
		{"pq duplicate column", &pq.Error{Code: "42701", Message: `column "x" of relation "t" already exists`}, true},
		{"pq duplicate relation", &pq.Error{Code: "42P07", Message: `relation "uk_tenant_llm" already exists`}, true},
		{"pq other sqlstate", &pq.Error{Code: "42602", Message: "invalid name syntax"}, false},
		{"wrapped pq duplicate", fmt.Errorf("alter table: %w", &pq.Error{Code: "42701", Message: `column "x" already exists`}), true},
		{"plain already-exists text is not convergence", errors.New("the snapshot already exists"), false},
	}
	for _, tc := range cases {
		if got := isDuplicateColumnError(tc.err); got != tc.want {
			t.Errorf("%s: isDuplicateColumnError = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// TestModifyColumnTypesSkipsVastbase pins the vastbase bail-out. The specs
// carry MySQL type names that the B-mode catalog never reports back after a
// MODIFY (int comes back as integer), so on the Vastbase connection the step
// would re-issue the ALTER on every startup while AutoMigrate flips the
// column back — the loop measured on a live instance. The step must return
// without touching the database at all. The dialector is the vastbase
// wrapper: the guard targets that type, so a plain postgres dialector stays
// on the aligning path.
func TestModifyColumnTypesSkipsVastbase(t *testing.T) {
	mockDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock: %v", err)
	}
	defer mockDB.Close()
	db, err := gorm.Open(vastbaseDialector{Dialector: &postgres.Dialector{Config: &postgres.Config{Conn: mockDB}}}, &gorm.Config{Logger: testutil.NewDBLogger()})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := modifyColumnTypes(context.Background(), db); err != nil {
		t.Fatalf("modifyColumnTypes on vastbase: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("modifyColumnTypes must not query the vastbase catalog: %v", err)
	}
}

// TestDiscardOrphanedColumnValuesResetsOnlyOrphans covers the values a widened
// int column carries into its new life as a hex-id column. "3" is what matters:
// it looks like a model id to every reader, so leaving it behind turns a visible
// migration failure into silent bad lookups. Both live reference shapes — the
// 32-character id and the 35-character gp- reference — have to survive, because
// the sweep also runs when a legacy varchar(32) column is widened.
func TestDiscardOrphanedColumnValuesResetsOnlyOrphans(t *testing.T) {
	db := setupOrphanColumnTestDB(t)
	ctx := context.Background()

	validID := strings.Repeat("a", tenantModelIDLength)
	groupRef := "gp-" + strings.Repeat("c", tenantModelIDWidth-3)
	if len(groupRef) != tenantModelIDWidth {
		t.Fatalf("group ref length = %d, want %d", len(groupRef), tenantModelIDWidth)
	}
	orphan := "3"
	blank := ""
	tooShort := strings.Repeat("b", tenantModelIDLength-1)
	rows := []struct {
		id  string
		val *string
	}{
		{"d1", &orphan},   // leftover int key
		{"d2", nil},       // already unset
		{"d3", &validID},  // real model id
		{"d4", &blank},    // empty string
		{"d5", &tooShort}, // too short
		{"d6", &groupRef}, // gp- group reference
	}
	for _, row := range rows {
		if err := db.Exec("INSERT INTO legacy_dialog (id, tenant_llm_id) VALUES (?, ?)", row.id, row.val).Error; err != nil {
			t.Fatalf("insert %s: %v", row.id, err)
		}
	}

	discardOrphanedColumnValues(ctx, db, columnSpec{
		table: "legacy_dialog", column: "tenant_llm_id",
		keepLengths: []int{tenantModelIDLength, tenantModelIDWidth},
	})

	var cleared int64
	if err := db.Raw("SELECT COUNT(1) FROM legacy_dialog WHERE tenant_llm_id IS NULL").Scan(&cleared).Error; err != nil {
		t.Fatalf("count cleared: %v", err)
	}
	if cleared != 4 {
		t.Errorf("cleared rows = %d, want 4", cleared)
	}

	for _, want := range []struct {
		id  string
		val string
	}{
		{"d3", validID},
		{"d6", groupRef},
	} {
		var survivor string
		if err := db.Raw("SELECT tenant_llm_id FROM legacy_dialog WHERE id = ?", want.id).Scan(&survivor).Error; err != nil {
			t.Fatalf("read %s: %v", want.id, err)
		}
		if survivor != want.val {
			t.Errorf("live reference %s was rewritten to %q", want.id, survivor)
		}
	}
}

// TestDiscardOrphanedColumnValuesIsNoopWithoutKeepLength pins the opt-in: a
// spec that declares no width is a plain type change and must not touch data.
func TestDiscardOrphanedColumnValuesIsNoopWithoutKeepLength(t *testing.T) {
	db := setupOrphanColumnTestDB(t)
	ctx := context.Background()

	if err := db.Exec("INSERT INTO legacy_dialog (id, tenant_llm_id) VALUES ('d1', '3')").Error; err != nil {
		t.Fatalf("insert: %v", err)
	}

	discardOrphanedColumnValues(ctx, db, columnSpec{table: "legacy_dialog", column: "tenant_llm_id"})

	var survivor string
	if err := db.Raw("SELECT tenant_llm_id FROM legacy_dialog WHERE id = 'd1'").Scan(&survivor).Error; err != nil {
		t.Fatalf("read d1: %v", err)
	}
	if survivor != "3" {
		t.Errorf("tenant_llm_id = %q, want untouched 3", survivor)
	}
}

func TestRenameLegacyProcessDurationPreservesValue(t *testing.T) {
	db := newSQLiteTestDB(t)
	if err := db.Exec("CREATE TABLE task (id TEXT PRIMARY KEY, process_duation REAL)").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("INSERT INTO task VALUES (?, ?)", "task-1", 1.5).Error; err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	for range 2 {
		if err := renameColumnIfExists(ctx, db, &entity.Task{}, "process_duation", "process_duration"); err != nil {
			t.Fatal(err)
		}
	}
	var duration float64
	if err := db.Raw("SELECT process_duration FROM task WHERE id = ?", "task-1").Row().Scan(&duration); err != nil {
		t.Fatal(err)
	}
	if duration != 1.5 {
		t.Fatalf("migrated duration = %v, want 1.5", duration)
	}
}

func TestRestoreLegacyUserRoleIDDefault(t *testing.T) {
	db, mock := openMySQLSpecMock(t)
	mock.ExpectQuery(`SELECT COLUMN_TYPE[\s\S]*FROM INFORMATION_SCHEMA.COLUMNS`).
		WithArgs("user", "role_id").
		WillReturnRows(sqlmock.NewRows([]string{"column_type", "column_default"}).AddRow("int", nil))
	mock.ExpectExec(`ALTER TABLE user ALTER COLUMN role_id SET DEFAULT 1`).
		WillReturnResult(sqlmock.NewResult(0, 0))
	if err := restoreLegacyUserRoleIDDefault(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestRestoreLegacyUserRoleIDDefaultSkipsConvergedAndFreshInstalls(t *testing.T) {
	cases := []struct {
		name string
		rows *sqlmock.Rows
	}{
		{
			name: "default already present",
			rows: sqlmock.NewRows([]string{"column_type", "column_default"}).AddRow("int", "1"),
		},
		{
			name: "column missing on fresh install",
			rows: sqlmock.NewRows([]string{"column_type", "column_default"}),
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			db, mock := openMySQLSpecMock(t)
			mock.ExpectQuery(`SELECT COLUMN_TYPE[\s\S]*FROM INFORMATION_SCHEMA.COLUMNS`).
				WithArgs("user", "role_id").WillReturnRows(tc.rows)
			if err := restoreLegacyUserRoleIDDefault(t.Context(), db); err != nil {
				t.Fatal(err)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestRestoreLegacyColumnDefaults(t *testing.T) {
	db, mock := openMySQLSpecMock(t)
	specs := []legacyColumnDefault{
		{"file", "source_type", "''"},
		{"user_canvas", "release", "0"},
	}
	mock.ExpectQuery(`SELECT COLUMN_TYPE[\s\S]*FROM INFORMATION_SCHEMA.COLUMNS`).
		WithArgs("file", "source_type").
		WillReturnRows(sqlmock.NewRows([]string{"column_type", "column_default"}).AddRow("varchar(128)", nil))
	mock.ExpectExec(`ALTER TABLE \x60file\x60 ALTER COLUMN \x60source_type\x60 SET DEFAULT ''`).
		WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectQuery(`SELECT COLUMN_TYPE[\s\S]*FROM INFORMATION_SCHEMA.COLUMNS`).
		WithArgs("user_canvas", "release").
		WillReturnRows(sqlmock.NewRows([]string{"column_type", "column_default"}).AddRow("tinyint(1)", nil))
	mock.ExpectExec(`ALTER TABLE \x60user_canvas\x60 ALTER COLUMN \x60release\x60 SET DEFAULT 0`).
		WillReturnResult(sqlmock.NewResult(0, 0))
	if err := restoreLegacyColumnDefaults(t.Context(), db, specs); err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestRestoreLegacyColumnDefaultsSkipsConvergedAndMissingColumns(t *testing.T) {
	db, mock := openMySQLSpecMock(t)
	specs := []legacyColumnDefault{
		{"tenant", "credit", "512"},
		{"billing_point_account", "held_points", "0"},
	}
	mock.ExpectQuery(`SELECT COLUMN_TYPE[\s\S]*FROM INFORMATION_SCHEMA.COLUMNS`).
		WithArgs("tenant", "credit").
		WillReturnRows(sqlmock.NewRows([]string{"column_type", "column_default"}).AddRow("bigint", "512"))
	mock.ExpectQuery(`SELECT COLUMN_TYPE[\s\S]*FROM INFORMATION_SCHEMA.COLUMNS`).
		WithArgs("billing_point_account", "held_points").
		WillReturnRows(sqlmock.NewRows([]string{"column_type", "column_default"}))
	if err := restoreLegacyColumnDefaults(t.Context(), db, specs); err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestLegacyColumnDefaultsMatchCompatibilityPolicies(t *testing.T) {
	for _, spec := range append(append([]legacyColumnDefault{}, legacyColumnDefaults...), legacyColumnDefaultsEE()...) {
		_, expected := mysqlColumnPolicy(spec.table, spec.column)
		restored := strings.Trim(spec.literal, "'")
		if restored != expected {
			t.Errorf("%s.%s restores DEFAULT %s but its policy expects %q",
				spec.table, spec.column, spec.literal, expected)
		}
	}
}

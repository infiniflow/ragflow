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
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"ragflow/internal/common"
	"ragflow/internal/testutil"
)

func setupTenantModelMergeDB(t *testing.T, modelTypeDefinition string) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: testutil.NewDBLogger(), TranslateError: true})
	if err != nil {
		t.Fatalf("failed to open sqlite: %v", err)
	}
	ddl := fmt.Sprintf(`CREATE TABLE tenant_model (
		id VARCHAR(32) NOT NULL PRIMARY KEY,
		model_name VARCHAR(128),
		provider_id VARCHAR(32) NOT NULL,
		instance_id VARCHAR(32) NOT NULL,
		model_type %s NOT NULL,
		status VARCHAR(32) DEFAULT 'active',
		extra VARCHAR(1024) DEFAULT '{}',
		create_time BIGINT,
		create_date DATETIME,
		update_time BIGINT,
		update_date DATETIME
	)`, modelTypeDefinition)
	if err = db.Exec(ddl).Error; err != nil {
		t.Fatalf("failed to create tenant_model: %v", err)
	}
	return db
}

func insertTenantModelMergeRow(t *testing.T, db *gorm.DB, id, model, provider, instance, modelType, status string) {
	t.Helper()
	if err := db.Exec(
		`INSERT INTO tenant_model (id, model_name, provider_id, instance_id, model_type, status, extra, create_time, create_date, update_time, update_date) VALUES (?, ?, ?, ?, ?, ?, '{}', 1000, NULL, 1000, NULL)`,
		id, model, provider, instance, modelType, status,
	).Error; err != nil {
		t.Fatalf("failed to seed tenant_model row: %v", err)
	}
}

func TestTenantModelLookupRequiresUniqueInstance(t *testing.T) {
	db := setupTenantModelMergeDB(t, "INTEGER")
	for _, statement := range []string{
		"CREATE TABLE tenant_model_provider (id TEXT, tenant_id TEXT, provider_name TEXT)",
		"CREATE TABLE tenant_model_instance (id TEXT, provider_id TEXT, instance_name TEXT, status TEXT)",
		"INSERT INTO tenant_model_provider VALUES ('p','tenant','Provider')",
		"INSERT INTO tenant_model_instance VALUES ('a','p','default','active'),('b','p','other','active'),('c','p','retired','inactive')",
		"INSERT INTO tenant_model (id,model_name,provider_id,instance_id,model_type) VALUES " +
			"('first','name','p','a',2),('second','name','p','b',2),('disabled','name','p','c',2)," +
			"('one','dup','p','a',2),('two','dup','p','a',2)",
	} {
		if err := db.Exec(statement).Error; err != nil {
			t.Fatal(err)
		}
	}
	lookup, err := buildTenantModelLookup(t.Context(), db)
	if err != nil {
		t.Fatal(err)
	}
	for ref, want := range map[string]string{
		"name@PROVIDER": "first", "name@other@Provider": "second",
		"name@retired@Provider": "", "name@missing@Provider": "", "name@Elsewhere": "", "dup@Provider": "",
	} {
		if got := resolveTenantModelID(lookup, "tenant", ref, "embedding"); got != want {
			t.Errorf("resolve %q = %q, want %q", ref, got, want)
		}
	}
}

func TestSeedAndMergeTenantModels(t *testing.T) {
	db := setupTenantModelMergeDB(t, "VARCHAR(32)")
	ctx := t.Context()

	insertTenantModelMergeRow(t, db, "1", "gpt-4o", "p1", "i1", "chat", "active")
	insertTenantModelMergeRow(t, db, "2", "gpt-4o", "p1", "i1", "vision", "active")
	insertTenantModelMergeRow(t, db, "3", "m1", "p2", "i2", "embedding", "unsupported")
	insertTenantModelMergeRow(t, db, "4", "m1", "p2", "i2", "chat", "active")
	insertTenantModelMergeRow(t, db, "5", "m2", "p3", "i3", "chat", "inactive")
	// An earlier merge already wrote an integer into the text column.
	insertTenantModelMergeRow(t, db, "6", "m3", "p4", "i4", "1", "active")

	if err := seedAndMergeTenantModels(ctx, db); err != nil {
		t.Fatalf("seedAndMergeTenantModels() error = %v", err)
	}

	type mergedRow struct {
		ModelName string `gorm:"column:model_name"`
		ModelType int    `gorm:"column:model_type"`
		Status    string `gorm:"column:status"`
	}
	var rows []mergedRow
	if err := db.Raw("SELECT model_name, model_type, status FROM tenant_model ORDER BY model_name").Scan(&rows).Error; err != nil {
		t.Fatalf("failed to read merged rows: %v", err)
	}

	want := []mergedRow{
		{ModelName: "gpt-4o", ModelType: 9, Status: "active"}, // chat | vision
		{ModelName: "m1", ModelType: 1, Status: "active"},     // chat, embedding dropped as unsupported
		{ModelName: "m3", ModelType: 1, Status: "active"},     // numeric text preserved
	}
	if len(rows) != len(want) {
		t.Fatalf("merged row count = %d, want %d (%+v)", len(rows), len(want), rows)
	}
	for i := range want {
		if rows[i] != want[i] {
			t.Fatalf("merged row %d = %+v, want %+v", i, rows[i], want[i])
		}
	}
}

// TestSeedAndMergeTenantModelsSeedsMissingModels pins the data-loss requirement:
// models declared by the factory that are absent from tenant_model are inserted
// in the same pass that folds the flat types, and their bits are the OR of every
// declaration that targets the same (provider, instance, model).
func TestSeedAndMergeTenantModelsSeedsMissingModels(t *testing.T) {
	confDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(confDir, "models"), 0o755); err != nil {
		t.Fatal(err)
	}
	factories := `{"factory_llm_infos":[{"name":"TestFactory","llm":[
		{"llm_name":"seeded","model_type":"chat"},
		{"llm_name":"seeded","model_type":"embedding"},
		{"llm_name":"hybrid","model_type":"chat"}
	]}]}`
	if err := os.WriteFile(filepath.Join(confDir, "llm_factories.json"), []byte(factories), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(common.EnvRAGFlowConfDir, confDir)

	db := setupTenantModelMergeDB(t, "VARCHAR(32)")
	for _, statement := range []string{
		"CREATE TABLE tenant_model_provider (id TEXT, tenant_id TEXT, provider_name TEXT)",
		"CREATE TABLE tenant_model_instance (id TEXT, provider_id TEXT, extra TEXT, status TEXT)",
		"INSERT INTO tenant_model_provider VALUES ('p','tenant','TestFactory')",
		"INSERT INTO tenant_model_instance VALUES ('i','p','{}','active')",
	} {
		if err := db.Exec(statement).Error; err != nil {
			t.Fatal(err)
		}
	}
	// One flat row exists for `hybrid`; the factory adds chat to it.
	insertTenantModelMergeRow(t, db, "1", "hybrid", "p", "i", "vision", "active")

	if err := seedAndMergeTenantModels(t.Context(), db); err != nil {
		t.Fatalf("seedAndMergeTenantModels() error = %v", err)
	}

	var rows []struct {
		ModelName string `gorm:"column:model_name"`
		ModelType int    `gorm:"column:model_type"`
	}
	if err := db.Raw("SELECT model_name, model_type FROM tenant_model ORDER BY model_name").Scan(&rows).Error; err != nil {
		t.Fatal(err)
	}
	want := map[string]int{"hybrid": 9, "seeded": 3} // vision|chat, chat|embedding
	if len(rows) != len(want) {
		t.Fatalf("row count = %d, want %d (%+v)", len(rows), len(want), rows)
	}
	for _, row := range rows {
		if got := want[row.ModelName]; got != row.ModelType {
			t.Fatalf("%s model_type = %d, want %d", row.ModelName, row.ModelType, got)
		}
	}
}

func TestSeedAndMergeTenantModelsPreservesTimestamps(t *testing.T) {
	db := setupTenantModelMergeDB(t, "VARCHAR(32)")
	ctx := t.Context()

	if err := db.Exec(
		`INSERT INTO tenant_model (id, model_name, provider_id, instance_id, model_type, status, extra, create_time, create_date, update_time, update_date) VALUES (?, ?, ?, ?, ?, ?, '{}', ?, ?, ?, ?)`,
		"1", "gpt-4o", "p1", "i1", "chat", "active", 1700000000000, "2023-11-14 22:13:20", 1700000000000, "2023-11-14 22:13:20",
	).Error; err != nil {
		t.Fatalf("failed to seed tenant_model row: %v", err)
	}

	if err := seedAndMergeTenantModels(ctx, db); err != nil {
		t.Fatalf("seedAndMergeTenantModels() error = %v", err)
	}

	var row struct {
		CreateTime int64 `gorm:"column:create_time"`
		UpdateTime int64 `gorm:"column:update_time"`
	}
	if err := db.Raw("SELECT create_time, update_time FROM tenant_model").Scan(&row).Error; err != nil {
		t.Fatalf("failed to read merged row: %v", err)
	}
	if row.CreateTime != 1700000000000 || row.UpdateTime != 1700000000000 {
		t.Fatalf("merged timestamps = (%d, %d), want (1700000000000, 1700000000000)", row.CreateTime, row.UpdateTime)
	}
}

func TestSeedAndMergeTenantModelsClearsDroppedRows(t *testing.T) {
	db := setupTenantModelMergeDB(t, "VARCHAR(32)")
	ctx := t.Context()

	insertTenantModelMergeRow(t, db, "1", "gpt-4o", "p1", "i1", "chat", "inactive")

	if err := seedAndMergeTenantModels(ctx, db); err != nil {
		t.Fatalf("seedAndMergeTenantModels() error = %v", err)
	}

	var count int64
	if err := db.Raw("SELECT COUNT(*) FROM tenant_model").Scan(&count).Error; err != nil {
		t.Fatalf("failed to count rows: %v", err)
	}
	if count != 0 {
		t.Fatalf("row count = %d, want 0 (dropped groups must not stay in their text shape)", count)
	}
}

func TestEnsureTenantModelTables(t *testing.T) {
	t.Run("creates the missing tables without touching a text tenant_model", func(t *testing.T) {
		db := setupTenantModelMergeDB(t, "VARCHAR(32)")
		if err := db.Exec("CREATE TABLE tenant_llm (id VARCHAR(32) NOT NULL PRIMARY KEY)").Error; err != nil {
			t.Fatalf("failed to create tenant_llm: %v", err)
		}
		insertTenantModelMergeRow(t, db, "1", "gpt-4o", "p1", "i1", "chat", "active")

		if err := ensureTenantModelTables(t.Context(), db); err != nil {
			t.Fatalf("ensureTenantModelTables() error = %v", err)
		}

		for _, table := range []string{"tenant_model_provider", "tenant_model_instance"} {
			if !db.Migrator().HasTable(table) {
				t.Fatalf("%s was not created", table)
			}
		}
		var modelType string
		if err := db.Raw("SELECT model_type FROM tenant_model").Scan(&modelType).Error; err != nil {
			t.Fatalf("failed to read model_type: %v", err)
		}
		if modelType != "chat" {
			t.Fatalf("model_type = %q, want the untouched text value \"chat\"", modelType)
		}
	})

	t.Run("leaves the database alone without tenant_llm", func(t *testing.T) {
		db := setupTenantModelMergeDB(t, "VARCHAR(32)")

		if err := ensureTenantModelTables(t.Context(), db); err != nil {
			t.Fatalf("ensureTenantModelTables() error = %v", err)
		}
		if db.Migrator().HasTable("tenant_model_provider") {
			t.Fatal("tenant_model_provider must not be created without tenant_llm")
		}
	})
}

func TestMergeTenantModelTypeBits(t *testing.T) {
	cases := []struct {
		raw  string
		want int
	}{
		{raw: "chat", want: 1},
		{raw: "Vision", want: 8},
		{raw: "speech2text", want: 4},
		{raw: " 7 ", want: 7},
		{raw: "unknown", want: 0},
		{raw: "", want: 0},
	}
	for _, tc := range cases {
		t.Run(tc.raw, func(t *testing.T) {
			if got := mergeTenantModelTypeBits(tc.raw); got != tc.want {
				t.Fatalf("mergeTenantModelTypeBits(%q) = %d, want %d", tc.raw, got, tc.want)
			}
		})
	}
}

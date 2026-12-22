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
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

const (
	modelConfigTenantID              = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	modelConfigModelID               = "11111111111111111111111111111111"
	modelConfigBackupID              = "22222222222222222222222222222222"
	modelConfigAdminID               = "cccccccccccccccccccccccccccccccc"
	modelConfigAdminModelID          = "dddddddddddddddddddddddddddddddd"
	modelConfigScopedAdminModelID    = "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"
	modelConfigDuplicateAdminModelID = "ffffffffffffffffffffffffffffffff"
)

func createModelConfigMigrationTables(t *testing.T, db *gorm.DB) {
	t.Helper()
	statements := []string{
		`CREATE TABLE user (id TEXT PRIMARY KEY, is_superuser BOOLEAN)`,
		`CREATE TABLE tenant_model_provider (id TEXT PRIMARY KEY, provider_name TEXT, tenant_id TEXT, user_id TEXT)`,
		`CREATE TABLE tenant_model_instance (id TEXT PRIMARY KEY, instance_name TEXT, provider_id TEXT)`,
		`CREATE TABLE tenant_model (id TEXT PRIMARY KEY, model_name TEXT, provider_id TEXT, instance_id TEXT)`,
		`CREATE TABLE user_tenant (id TEXT PRIMARY KEY, user_id TEXT, tenant_id TEXT, llm_id TEXT, tenant_llm_id TEXT)`,
		`CREATE TABLE knowledgebase (id TEXT PRIMARY KEY, embd_id TEXT, tenant_embd_id TEXT, parser_config TEXT)`,
		`CREATE TABLE document (id TEXT PRIMARY KEY, parser_config TEXT)`,
		`CREATE TABLE search (id TEXT PRIMARY KEY, search_config TEXT)`,
		`CREATE TABLE compilation_template (id TEXT PRIMARY KEY, config TEXT)`,
		`CREATE TABLE memory (id TEXT PRIMARY KEY, llm_id TEXT)`,
		`CREATE TABLE user_canvas (id TEXT PRIMARY KEY, dsl TEXT)`,
		`CREATE TABLE user_canvas_version (id TEXT PRIMARY KEY, dsl TEXT)`,
		`CREATE TABLE pipeline_operation_log (id TEXT PRIMARY KEY, dsl TEXT)`,
	}
	for _, statement := range statements {
		if err := db.Exec(statement).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Exec(`INSERT INTO user (id, is_superuser) VALUES (?, ?)`, modelConfigAdminID, true).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO tenant_model_provider (id, provider_name, tenant_id, user_id) VALUES ('p1', 'SILICONFLOW', ?, ?), ('p2', 'OTHER', ?, ?), ('p3', 'PRIVATE', ?, 'bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb'), ('p4', 'SILICONFLOW', '', ''), ('p5', 'SILICONFLOW', ?, ?), ('p6', 'LEGACY_ADMIN', ?, ?)`,
		modelConfigTenantID, modelConfigTenantID,
		modelConfigTenantID, modelConfigTenantID,
		modelConfigTenantID,
		modelConfigAdminID, modelConfigAdminID,
		modelConfigAdminID, modelConfigAdminID).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO tenant_model_instance (id, instance_name, provider_id) VALUES ('i1', 'default', 'p1'), ('i2', 'other', 'p1'), ('i3', 'default', 'p2'), ('i4', 'default', 'p3'), ('i5', 'default', 'p4'), ('i6', 'default', 'p5'), ('i7', 'default', 'p6')`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO tenant_model (id, model_name, provider_id, instance_id) VALUES (?, 'BAAI/bge-m3', 'p1', 'i1'), (?, 'backup-model', 'p2', 'i3'), ('33333333333333333333333333333333', 'BAAI/bge-m3', 'p3', 'i4'), ('55555555555555555555555555555555', 'ambiguous', 'p1', 'i1'), ('66666666666666666666666666666666', 'ambiguous', 'p1', 'i1'), (?, 'BAAI/bge-m3', 'p4', 'i5'), (?, 'BAAI/bge-m3', 'p5', 'i6'), (?, 'legacy-admin-model', 'p6', 'i7')`, modelConfigModelID, modelConfigBackupID, modelConfigAdminModelID, modelConfigDuplicateAdminModelID, modelConfigScopedAdminModelID).Error; err != nil {
		t.Fatal(err)
	}
}

func TestNormalizeLegacyModelConfigIDsUsesBackupAndStrictCompositeMatch(t *testing.T) {
	db := openMigrationTestDB(t)
	createModelConfigMigrationTables(t, db)
	legacy := "BAAI/bge-m3@default@SILICONFLOW#" + modelConfigTenantID
	wrongUser := "BAAI/bge-m3@default@PRIVATE#" + modelConfigTenantID
	wrongInstance := "BAAI/bge-m3@other@SILICONFLOW#" + modelConfigTenantID
	adminModel := "BAAI/bge-m3@default@SILICONFLOW#" + modelConfigAdminID
	scopedAdminModel := "legacy-admin-model@default@LEGACY_ADMIN#" + modelConfigAdminID
	if err := db.Exec(`INSERT INTO user_tenant (id, user_id, tenant_id, llm_id, tenant_llm_id) VALUES
		('fallback', ?, ?, ?, 'invalid'),
		('backup', ?, ?, ?, ?),
		('wrong-user', ?, ?, ?, 'invalid'),
		('wrong-instance', ?, ?, ?, 'invalid'),
		('admin-provider', ?, ?, ?, 'invalid'),
		('admin-provider-before-scope-cleanup', ?, ?, ?, 'invalid')`,
		modelConfigTenantID, modelConfigTenantID, legacy,
		modelConfigTenantID, modelConfigTenantID, legacy, modelConfigBackupID,
		modelConfigTenantID, modelConfigTenantID, wrongUser,
		modelConfigTenantID, modelConfigTenantID, wrongInstance,
		modelConfigAdminID, modelConfigAdminID, adminModel,
		modelConfigAdminID, modelConfigAdminID, scopedAdminModel).Error; err != nil {
		t.Fatal(err)
	}
	ambiguousRef := "ambiguous@default@SILICONFLOW#" + modelConfigTenantID
	if err := db.Exec(`INSERT INTO knowledgebase (id, embd_id, tenant_embd_id) VALUES ('ambiguous', ?, 'invalid')`, ambiguousRef).Error; err != nil {
		t.Fatal(err)
	}
	parserConfig, err := json.Marshal(map[string]any{"layout_recognize": legacy})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO knowledgebase (id, parser_config) VALUES ('kb-parser', ?)`, string(parserConfig)).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO document (id, parser_config) VALUES ('doc-parser', ?)`, string(parserConfig)).Error; err != nil {
		t.Fatal(err)
	}
	searchConfig, err := json.Marshal(map[string]any{"chat_id": legacy, "rerank_id": legacy})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO search (id, search_config) VALUES ('search', ?)`, string(searchConfig)).Error; err != nil {
		t.Fatal(err)
	}
	templateConfig, err := json.Marshal(map[string]any{"llm_id": legacy})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO compilation_template (id, config) VALUES ('template', ?)`, string(templateConfig)).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO memory (id, llm_id) VALUES ('without-backup-column', ?)`, legacy).Error; err != nil {
		t.Fatal(err)
	}
	config, err := json.Marshal(map[string]any{
		"components": map[string]any{
			"llm": map[string]any{"params": map[string]any{
				"llm_id": legacy, "tenant_llm_id": "", "large_number": json.Number("9007199254740993"),
			}},
			"embedding": map[string]any{"params": map[string]any{"embedding_model": legacy}},
		},
		"graph": map[string]any{
			"nodes": []any{
				map[string]any{
					"data": map[string]any{
						"form": map[string]any{
							"embed_id":         "BAAI/bge-m3@SILICONFLOW#" + modelConfigTenantID,
							"layout_recognize": legacy,
							"setups":           []any{map[string]any{"parse_method": legacy}},
						},
					},
				},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO user_canvas (id, dsl) VALUES ('canvas', ?)`, string(config)).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO user_canvas_version (id, dsl) VALUES ('canvas-version', ?)`, string(config)).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO pipeline_operation_log (id, dsl) VALUES ('log', ?)`, string(config)).Error; err != nil {
		t.Fatal(err)
	}

	if err := normalizeLegacyModelConfigIDs(t.Context(), db); err != nil {
		t.Fatal(err)
	}

	assertModelConfigValue(t, db, "fallback", "llm_id", modelConfigModelID)
	assertModelConfigValue(t, db, "fallback", "tenant_llm_id", modelConfigModelID)
	assertModelConfigValue(t, db, "backup", "llm_id", modelConfigBackupID)
	assertModelConfigValue(t, db, "backup", "tenant_llm_id", modelConfigBackupID)
	assertModelConfigValue(t, db, "wrong-user", "llm_id", wrongUser)
	assertModelConfigValue(t, db, "wrong-user", "tenant_llm_id", "invalid")
	assertModelConfigValue(t, db, "wrong-instance", "llm_id", wrongInstance)
	assertModelConfigValue(t, db, "wrong-instance", "tenant_llm_id", "invalid")
	assertModelConfigValue(t, db, "admin-provider", "llm_id", modelConfigAdminModelID)
	assertModelConfigValue(t, db, "admin-provider", "tenant_llm_id", modelConfigAdminModelID)
	assertModelConfigValue(t, db, "admin-provider-before-scope-cleanup", "llm_id", modelConfigScopedAdminModelID)
	assertModelConfigValue(t, db, "admin-provider-before-scope-cleanup", "tenant_llm_id", modelConfigScopedAdminModelID)
	assertModelConfigValue(t, db, "ambiguous", "embd_id", ambiguousRef)
	assertModelConfigValue(t, db, "ambiguous", "tenant_embd_id", "invalid")
	assertJSONModelReference(t, db, "knowledgebase", "parser_config", "kb-parser", "layout_recognize", modelConfigModelID)
	assertJSONModelReference(t, db, "document", "parser_config", "doc-parser", "layout_recognize", modelConfigModelID)
	assertJSONModelReference(t, db, "search", "search_config", "search", "chat_id", modelConfigModelID)
	assertJSONModelReference(t, db, "search", "search_config", "search", "rerank_id", modelConfigModelID)
	assertJSONModelReference(t, db, "compilation_template", "config", "template", "llm_id", modelConfigModelID)
	var memoryModelID string
	if err := db.Table("memory").Select("llm_id").Where("id = ?", "without-backup-column").Scan(&memoryModelID).Error; err != nil {
		t.Fatal(err)
	}
	if memoryModelID != modelConfigModelID {
		t.Fatalf("memory.llm_id = %q, want %q", memoryModelID, modelConfigModelID)
	}
	if db.Migrator().HasColumn("memory", "tenant_llm_id") {
		t.Fatal("migration added a missing database backup column")
	}

	var raw string
	if err := db.Table("user_canvas").Select("dsl").Where("id = ?", "canvas").Scan(&raw).Error; err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatal(err)
	}
	components := got["components"].(map[string]any)
	params := components["llm"].(map[string]any)["params"].(map[string]any)
	if params["llm_id"] != modelConfigModelID || params["tenant_llm_id"] != modelConfigModelID {
		t.Fatalf("JSON model reference and backup were not normalized: %#v", params)
	}
	embeddingParams := components["embedding"].(map[string]any)["params"].(map[string]any)
	if embeddingParams["embedding_model"] != modelConfigModelID {
		t.Fatalf("JSON model reference was not normalized: %#v", embeddingParams)
	}
	if _, exists := embeddingParams["tenant_embd_id"]; exists {
		t.Fatalf("migration added a missing JSON backup key: %#v", embeddingParams)
	}
	graph := got["graph"].(map[string]any)
	form := graph["nodes"].([]any)[0].(map[string]any)["data"].(map[string]any)["form"].(map[string]any)
	if form["embed_id"] != modelConfigModelID || form["layout_recognize"] != modelConfigModelID {
		t.Fatalf("Agent DSL model references were not normalized: %#v", form)
	}
	setup := form["setups"].([]any)[0].(map[string]any)
	if setup["parse_method"] != modelConfigModelID {
		t.Fatalf("Agent DSL parser model reference was not normalized: %#v", setup)
	}
	for _, backupKey := range []string{"tenant_embd_id", "tenant_ocr_id"} {
		if _, exists := form[backupKey]; exists {
			t.Fatalf("migration added missing Agent DSL backup key %q: %#v", backupKey, form)
		}
	}
	if !strings.Contains(raw, "9007199254740993") {
		t.Fatalf("JSON number precision was lost: %s", raw)
	}
	if err := db.Table("pipeline_operation_log").Select("dsl").Where("id = ?", "log").Scan(&raw).Error; err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(raw, legacy) {
		t.Fatalf("pipeline operation log should remain untouched: %s", raw)
	}
	if err := db.Table("user_canvas_version").Select("dsl").Where("id = ?", "canvas-version").Scan(&raw).Error; err != nil {
		t.Fatal(err)
	}
	if strings.Contains(raw, legacy) || !strings.Contains(raw, modelConfigModelID) {
		t.Fatalf("Agent version DSL was not normalized: %s", raw)
	}
}

func TestModelReferenceHasColumnUsesDynamicMySQLTable(t *testing.T) {
	sqlDB, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherEqual))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })

	db, err := gorm.Open(mysql.New(mysql.Config{
		Conn:                      sqlDB,
		SkipInitializeWithVersion: true,
	}), &gorm.Config{DisableAutomaticPing: true, Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}

	mock.ExpectQuery("SELECT DATABASE()").WillReturnRows(sqlmock.NewRows([]string{"DATABASE()"}).AddRow("rag_flow"))
	mock.ExpectQuery("SELECT SCHEMA_NAME from Information_schema.SCHEMATA where SCHEMA_NAME LIKE ? ORDER BY SCHEMA_NAME=? DESC,SCHEMA_NAME limit 1").
		WithArgs("rag_flow%", "rag_flow").
		WillReturnRows(sqlmock.NewRows([]string{"SCHEMA_NAME"}).AddRow("rag_flow"))
	mock.ExpectQuery("SELECT count(*) FROM INFORMATION_SCHEMA.columns WHERE table_schema = ? AND table_name = ? AND column_name = ?").
		WithArgs("rag_flow", "tenant_model", "id").
		WillReturnRows(sqlmock.NewRows([]string{"count(*)"}).AddRow(1))

	if !modelReferenceHasColumn(db, "tenant_model", "id") {
		t.Fatal("tenant_model.id was reported missing")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func assertModelConfigValue(t *testing.T, db *gorm.DB, id, column, want string) {
	t.Helper()
	var got string
	query := fmt.Sprintf("SELECT `%s` FROM user_tenant WHERE id = ?", column)
	if id == "ambiguous" {
		query = fmt.Sprintf("SELECT `%s` FROM knowledgebase WHERE id = ?", column)
	}
	if err := db.Raw(query, id).Scan(&got).Error; err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Errorf("%s.%s = %q, want %q", id, column, got, want)
	}
}

func assertJSONModelReference(t *testing.T, db *gorm.DB, table, column, id, key, want string) {
	t.Helper()
	var raw string
	if err := db.Table(table).Select(column).Where("id = ?", id).Scan(&raw).Error; err != nil {
		t.Fatal(err)
	}
	var value map[string]any
	if err := json.Unmarshal([]byte(raw), &value); err != nil {
		t.Fatal(err)
	}
	if value[key] != want {
		t.Fatalf("%s.%s[%q] = %v, want %q", table, column, key, value[key], want)
	}
	for backupKey := range value {
		if strings.HasPrefix(backupKey, "tenant_") {
			t.Fatalf("migration added JSON backup key %q to %s.%s: %#v", backupKey, table, column, value)
		}
	}
}

func TestParseLegacyModelReferenceSupportsDefaultInstance(t *testing.T) {
	valid := "model@instance@provider#" + modelConfigTenantID
	if _, ok := parseLegacyModelReference(valid); !ok {
		t.Fatal("expected exact composite reference to parse")
	}
	modelWithAt := "model@variant@instance@provider#" + modelConfigTenantID
	parsed, ok := parseLegacyModelReference(modelWithAt)
	if !ok || parsed.modelName != "model@variant" || parsed.instanceName != "instance" || parsed.providerName != "provider" {
		t.Fatalf("failed to preserve @ in model name: %#v, parsed=%v", parsed, ok)
	}
	parsed, ok = parseLegacyModelReference("model@provider#" + modelConfigTenantID)
	if !ok || parsed.modelName != "model" || parsed.instanceName != "default" || parsed.providerName != "provider" {
		t.Fatalf("failed to apply the default instance to a compact reference: %#v, parsed=%v", parsed, ok)
	}
	for _, invalid := range []string{
		"model@@provider#" + modelConfigTenantID,
		"model@instance@provider#tenant",
		"model@instance@provider#" + modelConfigTenantID + "#suffix",
	} {
		if _, ok := parseLegacyModelReference(invalid); ok {
			t.Errorf("accepted malformed composite reference %q", invalid)
		}
	}
}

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
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"ragflow/internal/entity"
)

const (
	embeddingID   = "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"
	chatID        = "33333333333333333333333333333333"
	extractorNode = "Extractor:AutoExtractDefault"
)

func modelRefDB(t *testing.T) *gorm.DB {
	t.Helper()
	db := openMigrationTestDB(t)
	createModelRefTables(t, db)
	if err := recordVersion(db, 14, steps[14].summary); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestRecentLoginFilterUsesResourceOwnerWhenAvailable(t *testing.T) {
	db := openMigrationTestDB(t)
	for _, statement := range []string{
		"CREATE TABLE user (id TEXT PRIMARY KEY, last_login_time DATETIME)",
		"CREATE TABLE user_tenant (id TEXT PRIMARY KEY, user_id TEXT, tenant_id TEXT, role TEXT)",
		"CREATE TABLE resource (id TEXT PRIMARY KEY, user_id TEXT, tenant_id TEXT)",
	} {
		if err := db.Exec(statement).Error; err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	cutoff := now.AddDate(0, 0, -7)
	if err := db.Exec("INSERT INTO user (id, last_login_time) VALUES (?, ?), (?, ?), (?, ?), (?, ?)",
		"recent", now, "stale", cutoff.Add(-time.Second), "tenant-owner", now, "stale-owner", cutoff.Add(-time.Second)).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("INSERT INTO user_tenant (id, user_id, tenant_id, role) VALUES (?, ?, ?, ?), (?, ?, ?, ?)",
		"owner-recent", "tenant-owner", "tenant-recent", "owner", "owner-stale", "stale-owner", "tenant-stale", "owner").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("INSERT INTO resource (id, user_id, tenant_id) VALUES (?, ?, ?), (?, ?, ?), (?, ?, ?)",
		"recent-resource", "recent", "tenant-stale",
		"stale-resource-in-recent-tenant", "stale", "tenant-recent",
		"stale-resource", "stale", "tenant-stale").Error; err != nil {
		t.Fatal(err)
	}
	scope := recentLoginScope{enabled: true, cutoff: cutoff}
	var resourceIDs []string
	query := applyRecentLoginFilter(db.Table("resource").Select("id"), scope, "resource.user_id", "resource.tenant_id").Order("id")
	if err := query.Pluck("id", &resourceIDs).Error; err != nil {
		t.Fatal(err)
	}
	if len(resourceIDs) != 1 || resourceIDs[0] != "recent-resource" {
		t.Fatalf("resource-owner filter returned %v, want [recent-resource]", resourceIDs)
	}
	var tenantIDs []string
	query = applyRecentLoginFilter(db.Table("resource").Select("id"), scope, "", "resource.tenant_id").Where("id = ?", "stale-resource-in-recent-tenant")
	if err := query.Pluck("id", &tenantIDs).Error; err != nil {
		t.Fatal(err)
	}
	if len(tenantIDs) != 1 {
		t.Fatalf("tenant-owner filter excluded a recently active tenant: %v", tenantIDs)
	}
}

func createModelRefTables(t *testing.T, db *gorm.DB) {
	t.Helper()
	if err := db.AutoMigrate(&entity.DatabaseVersion{}, &entity.UserTenant{}, &entity.TenantModelProvider{},
		&entity.TenantModelInstance{}, &entity.TenantModel{}, &entity.Knowledgebase{}, &entity.Document{}); err != nil {
		t.Fatal(err)
	}
}

func seedModelRefs(t *testing.T, db *gorm.DB, tenant, owner string) {
	t.Helper()
	for _, row := range []any{
		&entity.TenantModelProvider{ID: "p", ProviderName: "SILICONFLOW", TenantID: tenant, UserID: owner},
		&entity.TenantModelProvider{ID: "q", ProviderName: "ZHIPU-AI", TenantID: tenant, UserID: owner},
		&entity.TenantModelInstance{ID: "i", ProviderID: "p", InstanceName: "admin"},
		&entity.TenantModelInstance{ID: "j", ProviderID: "q", InstanceName: "admin"},
		&entity.TenantModelInstance{ID: "other", ProviderID: "p", InstanceName: "other"},
		&entity.TenantModel{ID: "11111111111111111111111111111111", ProviderID: "p", InstanceID: "other", ModelName: "BAAI/bge-m3", ModelType: 2},
		&entity.TenantModel{ID: embeddingID, ProviderID: "p", InstanceID: "i", ModelName: "BAAI/bge-m3", ModelType: 2},
		&entity.TenantModel{ID: chatID, ProviderID: "q", InstanceID: "j", ModelName: "glm-4-flash", ModelType: 9},
		&entity.UserTenant{ID: "member", UserID: "owner", TenantID: "tenant", Role: "owner"},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
}

func seedDatasetRefs(t *testing.T, db *gorm.DB, suffix string) {
	t.Helper()
	cfg := entity.JSONMap{"llm_id": "glm-4-flash@admin@ZHIPU-AI" + suffix, extractorNode: map[string]any{"keywords": map[string]any{"top_n": 3}}}
	kb := entity.Knowledgebase{
		ID: "kb", TenantID: "tenant", UserID: "owner", ParserID: "naive",
		EmbdID: "BAAI/bge-m3@admin@SILICONFLOW" + suffix, ParserConfig: cfg,
	}
	if err := db.Create(&kb).Error; err != nil {
		t.Fatal(err)
	}
	doc := entity.Document{ID: "doc", KbID: "kb", ParserID: "general", ParserConfig: entity.JSONMap{"llm_id": cfg["llm_id"]}}
	if err := db.Create(&doc).Error; err != nil {
		t.Fatal(err)
	}
}

func checkDatasetRefs(t *testing.T, db *gorm.DB, wantEmbedding, wantChat string) {
	t.Helper()
	var kb entity.Knowledgebase
	var doc entity.Document
	if err := db.Take(&kb, "id = ?", "kb").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Take(&doc, "id = ?", "doc").Error; err != nil {
		t.Fatal(err)
	}
	if kb.EmbdID != wantEmbedding || kb.TenantEmbdID == nil || *kb.TenantEmbdID != wantEmbedding {
		t.Errorf("embedding not resolved to admin instance: %s, %v", kb.EmbdID, kb.TenantEmbdID)
	}
	for name, cfg := range map[string]entity.JSONMap{"dataset": kb.ParserConfig, "document": doc.ParserConfig} {
		node, _ := cfg[extractorNode].(map[string]any)
		if _, flat := cfg["llm_id"]; flat || node["llm_id"] != wantChat {
			t.Errorf("%s extractor model not migrated: %v", name, cfg)
		}
		if name == "dataset" {
			keywords, _ := node["keywords"].(map[string]any)
			if keywords["top_n"] != float64(3) {
				t.Errorf("keywords changed: %v", node)
			}
		}
	}
}

func TestMigrateDatasetModelRefs(t *testing.T) {
	db := modelRefDB(t)
	seedModelRefs(t, db, "tenant", "owner")
	seedDatasetRefs(t, db, "")
	// A manual selection may coexist with the same model's flat reference.
	if err := db.Model(&entity.Document{}).Where("id = ?", "doc").Update("parser_config", entity.JSONMap{
		"llm_id": "glm-4-flash@admin@ZHIPU-AI", extractorNode: map[string]any{"llm_id": chatID},
	}).Error; err != nil {
		t.Fatal(err)
	}
	if err := Migrate(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	checkDatasetRefs(t, db, embeddingID, chatID)
}

func TestFlatExtractorSelectionMovesBeforeModelReferenceNormalization(t *testing.T) {
	db := modelRefDB(t)
	seedModelRefs(t, db, "tenant", "owner")
	const legacy = "glm-4-flash@admin@ZHIPU-AI"
	config := entity.JSONMap{
		"llm_id":      legacy,
		extractorNode: map[string]any{"keywords": map[string]any{"top_n": 3}},
	}
	migration := &datasetModelMigration{models: make(map[datasetModelRef]string)}
	changed, err := migration.normalizeExtractor(db, datasetModelRow{TenantID: "tenant", ParserID: "naive"}, config)
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Fatal("expected the flat LLM selection to move to the Extractor node")
	}
	node, ok := config[extractorNode].(map[string]any)
	if !ok || node["llm_id"] != legacy {
		t.Fatalf("Extractor selection = %#v, want the unchanged legacy reference %q", config[extractorNode], legacy)
	}
	if _, exists := config["llm_id"]; exists {
		t.Fatalf("flat LLM selection remains after moving it: %#v", config)
	}
}

func TestDatasetModelRefsPreserveSelections(t *testing.T) {
	db := modelRefDB(t)
	seedModelRefs(t, db, "tenant", "owner")
	const original = "BAAI/bge-m3@admin@SILICONFLOW"
	const llm = "glm-4-flash@admin@ZHIPU-AI"
	const group = "gp-11111111111111111111111111111111"
	other := "11111111111111111111111111111111"
	for _, model := range []entity.TenantModel{
		{ID: "inactive", ProviderID: "p", InstanceID: "i", ModelName: "disabled", ModelType: 2, Status: "inactive"},
		{ID: "first", ProviderID: "p", InstanceID: "i", ModelName: "duplicate", ModelType: 2},
		{ID: "second", ProviderID: "p", InstanceID: "i", ModelName: "duplicate", ModelType: 2},
		{ID: "active", ProviderID: "p", InstanceID: "i", ModelName: "ambiguous", ModelType: 2},
		{ID: "retired", ProviderID: "p", InstanceID: "i", ModelName: "ambiguous", ModelType: 2, Status: "inactive"},
	} {
		if err := db.Create(&model).Error; err != nil {
			t.Fatal(err)
		}
	}
	rows := []entity.Knowledgebase{
		{ID: "wrong-type", EmbdID: llm, ParserConfig: entity.JSONMap{"llm_id": original}},
		{ID: "disabled", EmbdID: "disabled@admin@SILICONFLOW"},
		{ID: "duplicate", EmbdID: "duplicate@admin@SILICONFLOW"},
		{ID: "ambiguous", EmbdID: "ambiguous@admin@SILICONFLOW"},
		{ID: "missing-instance", EmbdID: "BAAI/bge-m3@SILICONFLOW"},
		{ID: "wrong-tenant", EmbdID: original + "#11111111111111111111111111111111"},
		{ID: "dangling", ParserConfig: entity.JSONMap{"llm_id": "22222222222222222222222222222222"}},
		{ID: "group", ParserConfig: entity.JSONMap{"llm_id": group}},
		{ID: "conflict", EmbdID: original, TenantEmbdID: &other, ParserConfig: entity.JSONMap{extractorNode: map[string]any{"llm_id": group}}},
		{ID: "wrong-provider", EmbdID: "BAAI/bge-m3@admin@other", ParserConfig: entity.JSONMap{"llm_id": "unavailable@admin@ZHIPU-AI"}},
		{ID: "no-target", EmbdID: group, ParserID: "qa", ParserConfig: entity.JSONMap{"llm_id": llm}},
		{ID: "builtin", EmbdID: "BAAI/bge-m3@Builtin"},
		{ID: "selected", EmbdID: embeddingID, TenantEmbdID: &other},
	}
	for _, row := range rows {
		row.Name = row.ID
		row.TenantID = "tenant"
		if err := db.Create(&row).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := Migrate(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		var got entity.Knowledgebase
		if err := db.Take(&got, "id = ?", row.ID).Error; err != nil {
			t.Fatal(err)
		}
		wantParserConfig := row.ParserConfig
		if row.ID == "no-target" {
			wantParserConfig = entity.JSONMap{"llm_id": chatID}
		}
		if got.EmbdID != row.EmbdID || !reflect.DeepEqual(got.TenantEmbdID, row.TenantEmbdID) || !reflect.DeepEqual(got.ParserConfig, wantParserConfig) {
			t.Errorf("%s changed: %s %v %v", row.ID, got.EmbdID, got.TenantEmbdID, got.ParserConfig)
		}
	}
}

func TestDatasetModelRefsPartialUpgrade(t *testing.T) {
	db := modelRefDB(t)
	seedModelRefs(t, db, "tenant", "owner")
	seedDatasetRefs(t, db, "")
	const original = "BAAI/bge-m3@admin@SILICONFLOW"
	const deleted = "99999999999999999999999999999999"
	const selected = "dddddddddddddddddddddddddddddddd"
	if err := db.Create(&entity.TenantModel{ID: selected, ProviderID: "q", InstanceID: "j", ModelType: 1, ModelName: "manual"}).Error; err != nil {
		t.Fatal(err)
	}
	for i, stored := range []string{original, deleted} {
		kb := entity.Knowledgebase{
			ID: stored, Name: stored, TenantID: "tenant", EmbdID: original, TenantEmbdID: &stored,
			ParserConfig: entity.JSONMap{"llm_id": "glm-4-flash@admin@ZHIPU-AI", extractorNode: map[string]any{"llm_id": selected}},
		}
		if err := db.Create(&kb).Error; err != nil {
			t.Fatalf("case %d: %v", i, err)
		}
	}
	raw, err := json.Marshal(`{"llm_id":"glm-4-flash@admin@ZHIPU-AI","large":9007199254740993}`)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Table("document").Where("id = ?", "doc").Update("parser_config", string(raw)).Error; err != nil {
		t.Fatal(err)
	}
	if err := Migrate(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	for _, stored := range []string{original, deleted} {
		var kb entity.Knowledgebase
		if err := db.Take(&kb, "id = ?", stored).Error; err != nil {
			t.Fatal(err)
		}
		if kb.EmbdID != embeddingID || kb.TenantEmbdID == nil || *kb.TenantEmbdID != embeddingID {
			t.Errorf("embedding still stale for %s: %s", stored, kb.EmbdID)
		}
		if kb.ParserConfig["llm_id"] != nil || kb.ParserConfig[extractorNode].(map[string]any)["llm_id"] != selected {
			t.Errorf("manual selection shadowed: %v", kb.ParserConfig)
		}
	}
	checkDatasetRefs(t, db, embeddingID, chatID)
	var doc string
	if err := db.Table("document").Where("id = ?", "doc").Pluck("parser_config", &doc).Error; err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(doc, "9007199254740993") {
		t.Errorf("lost precision: %s", doc)
	}
}

func TestDatasetModelRefsBatchesAndRetry(t *testing.T) {
	db := modelRefDB(t)
	seedModelRefs(t, db, "tenant", "owner")
	seedDatasetRefs(t, db, "")
	const override = "dddddddddddddddddddddddddddddddd"
	if err := db.Create(&entity.TenantModel{
		ID: override, ProviderID: "q", InstanceID: "j", ModelName: "doc@version", ModelType: 1,
	}).Error; err != nil {
		t.Fatal(err)
	}
	var docs []entity.Document
	for i := range 201 {
		docs = append(docs, entity.Document{
			ID: fmt.Sprintf("file-%03d", i), KbID: "kb", ParserID: "general",
			ParserConfig: entity.JSONMap{
				extractorNode: map[string]any{"llm_id": "doc@version@admin@ZHIPU-AI"},
				"other":       9007199254740993,
			},
		})
	}
	if err := db.CreateInBatches(&docs, 50).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("CREATE TRIGGER fail_doc BEFORE UPDATE ON document " +
		"WHEN OLD.id = 'file-200' BEGIN SELECT RAISE(ABORT, 'write failed'); END").Error; err != nil {
		t.Fatal(err)
	}
	if err := Migrate(t.Context(), db); err == nil || !strings.Contains(err.Error(), "write failed") {
		t.Fatalf("expected second batch failure, got %v", err)
	}
	if version, _, err := readVersion(t.Context(), db); err != nil || version != 14 {
		t.Fatalf("failed migration recorded version %d, err = %v", version, err)
	}
	if err := db.Exec("DROP TRIGGER fail_doc").Error; err != nil {
		t.Fatal(err)
	}
	if err := Migrate(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	checkDatasetRefs(t, db, embeddingID, chatID)
	var rows []string
	if err := db.Model(&entity.Document{}).Where("id LIKE ?", "file-%").Pluck("parser_config", &rows).Error; err != nil {
		t.Fatal(err)
	}
	if len(rows) != len(docs) {
		t.Fatalf("got %d documents, want %d", len(rows), len(docs))
	}
	for _, raw := range rows {
		if !strings.Contains(raw, override) || !strings.Contains(raw, "9007199254740993") {
			t.Fatalf("document override or other field changed: %s", raw)
		}
	}
}

func TestDatasetModelRefsLocalDefaults(t *testing.T) {
	db := modelRefDB(t)
	seedModelRefs(t, db, "tenant", "owner")
	const chat = "glm-4-flash@admin@ZHIPU-AI"
	const embedding = "BAAI/bge-m3@admin@SILICONFLOW"
	if err := db.Table("user_tenant").Where("id = ?", "member").Updates(map[string]any{
		"llm_id": chat, "tenant_llm_id": "99999999999999999999999999999999",
		"embd_id": embedding, "tenant_embd_id": nil,
	}).Error; err != nil {
		t.Fatal(err)
	}
	if err := Migrate(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	var owner datasetModelRow
	if err := db.Table("user_tenant").Where("id = ?", "member").Take(&owner).Error; err != nil {
		t.Fatal(err)
	}
	if owner.LLMID != chat || owner.TenantLLMID != chatID || owner.EmbdID != embedding || owner.TenantEmbdID != embeddingID {
		t.Errorf("owner defaults = %+v", owner)
	}
}

func TestDatasetModelRefsMalformedConfigs(t *testing.T) {
	db := modelRefDB(t)
	seedModelRefs(t, db, "tenant", "owner")
	seedDatasetRefs(t, db, "")
	bad := []string{`{bad "llm_id"`, `"{\"llm_id\":\"broken`, `"{\"llm_id\":\"broken"`, `{"llm_id":"x"}{}`}
	for i, raw := range bad {
		if err := db.Table("document").Create(map[string]any{
			"id": fmt.Sprintf("bad%d", i), "kb_id": "kb", "parser_id": "general", "parser_config": raw,
			"type": "doc", "created_by": "owner", "suffix": "pdf",
		}).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := Migrate(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	checkDatasetRefs(t, db, embeddingID, chatID)
	var saved []string
	if err := db.Table("document").Where("id LIKE ?", "bad%").Order("id").Pluck("parser_config", &saved).Error; err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(saved, bad) {
		t.Errorf("malformed configs changed: %q", saved)
	}
}

func TestDatasetModelRefsConfiguredExtractor(t *testing.T) {
	db := modelRefDB(t)
	seedModelRefs(t, db, "tenant", "owner")
	if err := db.AutoMigrate(&entity.UserCanvasVersion{}); err != nil {
		t.Fatal(err)
	}
	canvas, version := "pipeline", "pin"
	obj := map[string]any{"component_name": "Extractor", "params": map[string]any{"llm_id": chatID}}
	dsl := entity.JSONMap{"components": map[string]any{"Extractor:Live": map[string]any{"obj": obj}}}
	if err := db.Create(&entity.UserCanvasVersion{ID: version, UserCanvasID: canvas, DSL: dsl}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&entity.Knowledgebase{
		ID: "kb", TenantID: "tenant", PipelineID: &canvas, PipelineVersionID: &version,
		ParserConfig: entity.JSONMap{"llm_id": "old", "Extractor:Live": map[string]any{"thinking": "disabled", "llm_id": ""}},
	}).Error; err != nil {
		t.Fatal(err)
	}
	if err := Migrate(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	var kb entity.Knowledgebase
	if err := db.Take(&kb, "id = ?", "kb").Error; err != nil {
		t.Fatal(err)
	}
	want := entity.JSONMap{"Extractor:Live": map[string]any{"thinking": "disabled"}}
	if !reflect.DeepEqual(kb.ParserConfig, want) {
		t.Errorf("published model shadowed: %v", kb.ParserConfig)
	}
}

func TestMigrateDatasetModelRefsPinnedExtractor(t *testing.T) {
	db := modelRefDB(t)
	seedModelRefs(t, db, "tenant", "owner")
	if err := db.AutoMigrate(&entity.UserCanvasVersion{}); err != nil {
		t.Fatal(err)
	}
	canvas, version := "pipeline", "pin"
	obj := map[string]any{"component_name": "Extractor", "params": map[string]any{}}
	dsl := entity.JSONMap{"components": map[string]any{"Extractor:Live": map[string]any{"obj": obj}}}
	if err := db.Create(&entity.UserCanvasVersion{ID: version, UserCanvasID: canvas, DSL: dsl}).Error; err != nil {
		t.Fatal(err)
	}
	cfg := entity.JSONMap{"llm_id": "glm-4-flash@admin@ZHIPU-AI", "Extractor:Stale": map[string]any{"llm_id": "leave-alone"}}
	if err := db.Create(&entity.Knowledgebase{
		ID: "kb", TenantID: "tenant", PipelineID: &canvas, PipelineVersionID: &version, ParserConfig: cfg,
	}).Error; err != nil {
		t.Fatal(err)
	}
	if err := Migrate(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	var kb entity.Knowledgebase
	if err := db.Take(&kb, "id = ?", "kb").Error; err != nil {
		t.Fatal(err)
	}
	live, _ := kb.ParserConfig["Extractor:Live"].(map[string]any)
	stale, _ := kb.ParserConfig["Extractor:Stale"].(map[string]any)
	if live["llm_id"] != chatID || stale["llm_id"] != "leave-alone" || kb.ParserConfig["llm_id"] != nil {
		t.Errorf("unexpected scoped config: %v", kb.ParserConfig)
	}
}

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

	lookup, ready, err := loadModelReferenceLookup(db)
	if err != nil {
		t.Fatal(err)
	}
	if !ready {
		t.Fatal("model reference lookup was not ready")
	}
	if err := normalizeLegacyModelConfigIDs(t.Context(), db, lookup, recentLoginScope{}, &modelReferenceMigrationStats{}); err != nil {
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

func TestFindDatasetModelUsesProviderFirstMySQLLookup(t *testing.T) {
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

	query := "SELECT m.id, m.status, i.status AS instance_status" +
		" FROM tenant_model_provider AS p" +
		" STRAIGHT_JOIN tenant_model_instance AS i ON i.provider_id = p.id AND i.instance_name = ?" +
		" STRAIGHT_JOIN tenant_model AS m ON m.instance_id = i.id AND m.provider_id = p.id AND m.model_name = ?" +
		" WHERE p.tenant_id = ? AND p.user_id = ? AND p.provider_name = ? AND (m.model_type & ?) <> 0" +
		" LIMIT ?"
	mock.ExpectQuery(query).
		WithArgs("admin", "BAAI/bge-m3", "tenant", "owner", "SILICONFLOW", entity.ModelTypeEmbedding, 2).
		WillReturnRows(sqlmock.NewRows([]string{"id", "status", "instance_status"}).AddRow(embeddingID, "active", "active"))

	got, err := findDatasetModel(db, datasetModelRef{
		tenant: "tenant",
		value:  "BAAI/bge-m3@admin@SILICONFLOW",
		kind:   entity.ModelTypeEmbedding,
	}, "owner")
	if err != nil {
		t.Fatal(err)
	}
	if got != embeddingID {
		t.Fatalf("model ID = %q, want %q", got, embeddingID)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestModelReferenceLookupUsesProviderFirstMySQLQuery(t *testing.T) {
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
	lookup := &modelReferenceLookup{
		db:                 db,
		hasModelTypeColumn: true,
		byKey:              make(map[modelReferenceKey][]modelReferenceCandidate),
		byTenantKey:        make(map[modelReferenceKey][]modelReferenceCandidate),
	}
	key := modelReferenceKey{
		modelName:    "BAAI/bge-m3",
		instanceName: "admin",
		providerName: "SILICONFLOW",
		tenantID:     "tenant",
		userID:       "owner",
	}

	userScopedQuery := "SELECT m.id AS id, m.model_type AS model_type" +
		" FROM tenant_model_provider AS p" +
		" STRAIGHT_JOIN tenant_model_instance AS i ON i.provider_id = p.id AND i.instance_name = ?" +
		" STRAIGHT_JOIN tenant_model AS m ON m.instance_id = i.id AND m.provider_id = p.id AND m.model_name = ?" +
		" WHERE p.provider_name = ? AND p.tenant_id = ? AND p.user_id = ? LIMIT 2"
	mock.ExpectQuery(userScopedQuery).
		WithArgs("admin", "BAAI/bge-m3", "SILICONFLOW", "tenant", "owner").
		WillReturnRows(sqlmock.NewRows([]string{"id", "model_type"}).AddRow(embeddingID, entity.ModelTypeEmbedding))

	if _, err := lookup.modelsForKey(key, false); err != nil {
		t.Fatal(err)
	}

	tenantScopedQuery := "SELECT m.id AS id, m.model_type AS model_type" +
		" FROM tenant_model_provider AS p" +
		" STRAIGHT_JOIN tenant_model_instance AS i ON i.provider_id = p.id AND i.instance_name = ?" +
		" STRAIGHT_JOIN tenant_model AS m ON m.instance_id = i.id AND m.provider_id = p.id AND m.model_name = ?" +
		" WHERE p.provider_name = ? AND p.tenant_id = ? LIMIT 2"
	tenantKey := key
	tenantKey.userID = ""
	mock.ExpectQuery(tenantScopedQuery).
		WithArgs("admin", "BAAI/bge-m3", "SILICONFLOW", "tenant").
		WillReturnRows(sqlmock.NewRows([]string{"id", "model_type"}).AddRow(embeddingID, entity.ModelTypeEmbedding))
	if _, err := lookup.modelsForKey(tenantKey, true); err != nil {
		t.Fatal(err)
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

func TestParseModelReferenceUsesResourceTenantForUnsuffixedReference(t *testing.T) {
	key, scoped, ok := parseModelReference("model@instance@provider", "resource-tenant")
	if !ok || !scoped || key.modelName != "model" || key.instanceName != "instance" ||
		key.providerName != "provider" || key.tenantID != "resource-tenant" {
		t.Fatalf("unexpected resource-scoped model reference: key=%#v scoped=%v ok=%v", key, scoped, ok)
	}

	key, scoped, ok = parseModelReference("model@instance@provider#"+modelConfigTenantID, "resource-tenant")
	if !ok || scoped || key.tenantID != modelConfigTenantID || key.userID != modelConfigTenantID {
		t.Fatalf("unexpected explicitly scoped model reference: key=%#v scoped=%v ok=%v", key, scoped, ok)
	}
}

func TestModelReferenceLookupResolvesUnsuffixedReferenceWithinResourceTenant(t *testing.T) {
	db := modelRefDB(t)
	seedModelRefs(t, db, "tenant", "owner")
	lookup, ready, err := loadModelReferenceLookup(db)
	if err != nil {
		t.Fatal(err)
	}
	if !ready {
		t.Fatal("model reference lookup was not ready")
	}
	got, ok, err := lookup.resolve("glm-4-flash@admin@ZHIPU-AI", "", "tenant", entity.ModelTypeChat, &modelReferenceMigrationStats{})
	if err != nil {
		t.Fatal(err)
	}
	if !ok || got != chatID {
		t.Fatalf("resolved model ID = %q, ok=%v, want %q", got, ok, chatID)
	}
}

func TestJSONModelReferenceNormalizationUsesResourceTenant(t *testing.T) {
	db := modelRefDB(t)
	seedModelRefs(t, db, "tenant", "owner")
	if err := db.Create(&entity.Knowledgebase{
		ID: "scoped-json", TenantID: "tenant", UserID: "owner", Name: "scoped-json",
		ParserConfig: entity.JSONMap{extractorNode: map[string]any{"llm_id": "glm-4-flash@admin@ZHIPU-AI"}},
	}).Error; err != nil {
		t.Fatal(err)
	}
	lookup, ready, err := loadModelReferenceLookup(db)
	if err != nil || !ready {
		t.Fatalf("load model lookup: ready=%v err=%v", ready, err)
	}
	if err := migrateModelReferenceJSONColumn(db, lookup, modelReferenceJSONColumn{table: "knowledgebase", column: "parser_config"}, recentLoginScope{}, &modelReferenceMigrationStats{}); err != nil {
		t.Fatal(err)
	}
	var kb entity.Knowledgebase
	if err := db.Take(&kb, "id = ?", "scoped-json").Error; err != nil {
		t.Fatal(err)
	}
	node, _ := kb.ParserConfig[extractorNode].(map[string]any)
	if node["llm_id"] != chatID {
		t.Fatalf("normalized extractor model = %#v, want %q", node["llm_id"], chatID)
	}
}

func TestRepairJSONModelBackupIDsUsesExactLegacyReference(t *testing.T) {
	db := openMigrationTestDB(t)
	createModelConfigMigrationTables(t, db)

	legacy := "BAAI/bge-m3@default@SILICONFLOW#" + modelConfigTenantID
	missing := "missing@default@SILICONFLOW#" + modelConfigTenantID
	config, err := json.Marshal(map[string]any{
		"graph": map[string]any{
			"nodes": []any{
				map[string]any{"data": map[string]any{"form": map[string]any{
					"llm_id": legacy, "tenant_llm_id": json.Number("598"),
				}}},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	unmatchedConfig, err := json.Marshal(map[string]any{"llm_id": missing, "tenant_llm_id": json.Number("598")})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("INSERT INTO user_canvas (id, dsl) VALUES (?, ?), (?, ?)", "matched", string(config), "unmatched", string(unmatchedConfig)).Error; err != nil {
		t.Fatal(err)
	}

	lookup, ready, err := loadModelReferenceLookup(db)
	if err != nil {
		t.Fatal(err)
	}
	if !ready {
		t.Fatal("model reference lookup was not ready")
	}
	if err := migrateModelReferenceJSONColumn(db, lookup, modelReferenceJSONColumn{table: "user_canvas", column: "dsl"}, recentLoginScope{}, &modelReferenceMigrationStats{}); err != nil {
		t.Fatal(err)
	}

	var raw string
	if err := db.Table("user_canvas").Select("dsl").Where("id = ?", "matched").Scan(&raw).Error; err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatal(err)
	}
	form := got["graph"].(map[string]any)["nodes"].([]any)[0].(map[string]any)["data"].(map[string]any)["form"].(map[string]any)
	if form["llm_id"] != modelConfigModelID || form["tenant_llm_id"] != modelConfigModelID {
		t.Fatalf("matched Agent DSL model reference and backup were not normalized: %#v", form)
	}

	if err := db.Table("user_canvas").Select("dsl").Where("id = ?", "unmatched").Scan(&raw).Error; err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatal(err)
	}
	if got["llm_id"] != missing || got["tenant_llm_id"] != float64(598) {
		t.Fatalf("unmatched legacy reference should remain unchanged: %#v", got)
	}
}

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

	"gorm.io/gorm"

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
	for id := 0; id <= 14; id++ {
		if err := recordVersion(db, id, "Prior database version"); err != nil {
			t.Fatal(err)
		}
	}
	return db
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
		if got.EmbdID != row.EmbdID || !reflect.DeepEqual(got.TenantEmbdID, row.TenantEmbdID) || !reflect.DeepEqual(got.ParserConfig, row.ParserConfig) {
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

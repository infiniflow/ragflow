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
	"encoding/json"
	"testing"

	"ragflow/internal/entity"

	"gorm.io/gorm"
)

func runNormalizeNaceAndGetPDF(t *testing.T, db *gorm.DB, parserConfig string) map[string]any {
	t.Helper()
	kb := entity.Knowledgebase{ID: "kb-nace", ParserConfig: entity.JSONMap{}}
	var raw map[string]any
	if err := json.Unmarshal([]byte(parserConfig), &raw); err != nil {
		t.Fatalf("unmarshal fixture: %v", err)
	}
	kb.ParserConfig = entity.JSONMap(raw)
	if err := db.Create(&kb).Error; err != nil {
		t.Fatalf("create knowledgebase: %v", err)
	}
	if err := normalizeNaceParserConfigs(context.Background(), db); err != nil {
		t.Fatalf("normalize: %v", err)
	}
	var got entity.Knowledgebase
	if err := db.First(&got, "id = ?", "kb-nace").Error; err != nil {
		t.Fatalf("read back: %v", err)
	}
	node, _ := got.ParserConfig["Parser:test"].(map[string]any)
	pdf, _ := node["pdf"].(map[string]any)
	return pdf
}

func seedNaceModel(t *testing.T, db *gorm.DB) {
	t.Helper()
	if err := db.AutoMigrate(&entity.Knowledgebase{}, &entity.TenantModelProvider{},
		&entity.TenantModelInstance{}, &entity.TenantModel{}); err != nil {
		t.Fatal(err)
	}
	for _, row := range []any{
		&entity.TenantModelProvider{ID: "nace-provider", ProviderName: "Nace", TenantID: "tenant-1", UserID: "user-1"},
		&entity.TenantModelProvider{ID: "other-provider", ProviderName: "OpenAI", TenantID: "tenant-1", UserID: "user-1"},
		&entity.TenantModelInstance{ID: "nace-instance", ProviderID: "nace-provider", InstanceName: "default", Status: "active"},
		&entity.TenantModelInstance{ID: "other-instance", ProviderID: "other-provider", InstanceName: "default", Status: "active"},
		&entity.TenantModel{ID: "nace-model", ModelName: "ndi-parse-low", ProviderID: "nace-provider",
			InstanceID: "nace-instance", ModelType: int(entity.ModelTypeOCR), Status: "active"},
		&entity.TenantModel{ID: "vlm-model", ModelName: "gpt-4o", ProviderID: "other-provider",
			InstanceID: "other-instance", ModelType: int(entity.ModelTypeImage2Text), Status: "active"},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
}

func TestNormalizeNaceParserConfig_CompositeInParseMethod(t *testing.T) {
	db := openMigrationTestDB(t)
	if err := db.AutoMigrate(&entity.Knowledgebase{}); err != nil {
		t.Fatal(err)
	}
	pdf := runNormalizeNaceAndGetPDF(t, db, `{"Parser:test":{"pdf":{"parse_method":"ndi-parse-low@prod@Nace"}}}`)
	if pdf["parse_method"] != "nace" {
		t.Errorf("parse_method = %v, want nace", pdf["parse_method"])
	}
	if pdf["layout_recognizer"] != "ndi-parse-low@prod@Nace" {
		t.Errorf("layout_recognizer = %v, want original selector", pdf["layout_recognizer"])
	}
}

func TestNormalizeNaceParserConfig_CompositeInLayout(t *testing.T) {
	db := openMigrationTestDB(t)
	if err := db.AutoMigrate(&entity.Knowledgebase{}); err != nil {
		t.Fatal(err)
	}
	pdf := runNormalizeNaceAndGetPDF(t, db, `{"Parser:test":{"pdf":{"parse_method":"plain_text","layout_recognizer":"ndi-parse-low@prod@Nace"}}}`)
	if pdf["parse_method"] != "nace" {
		t.Errorf("parse_method = %v, want nace", pdf["parse_method"])
	}
	if pdf["layout_recognizer"] != "ndi-parse-low@prod@Nace" {
		t.Errorf("layout_recognizer = %v, want the Nace selector preserved", pdf["layout_recognizer"])
	}
}

func TestNormalizeNaceParserConfig_ModelUUIDMovesToLayout(t *testing.T) {
	db := openMigrationTestDB(t)
	seedNaceModel(t, db)
	pdf := runNormalizeNaceAndGetPDF(t, db, `{"Parser:test":{"pdf":{"parse_method":"nace-model"}}}`)
	if pdf["parse_method"] != "nace" {
		t.Errorf("parse_method = %v, want nace", pdf["parse_method"])
	}
	if pdf["layout_recognizer"] != "nace-model" {
		t.Errorf("layout_recognizer = %v, want nace-model", pdf["layout_recognizer"])
	}
}

func TestNormalizeNaceParserConfig_LayoutModelUUIDUsesEngineToken(t *testing.T) {
	db := openMigrationTestDB(t)
	seedNaceModel(t, db)
	pdf := runNormalizeNaceAndGetPDF(t, db, `{"Parser:test":{"pdf":{"parse_method":"deepdoc","layout_recognizer":"nace-model"}}}`)
	if pdf["parse_method"] != "nace" {
		t.Errorf("parse_method = %v, want nace", pdf["parse_method"])
	}
	if pdf["layout_recognizer"] != "nace-model" {
		t.Errorf("layout_recognizer = %v, want nace-model", pdf["layout_recognizer"])
	}
}

func TestNormalizeNaceParserConfig_ForeignUUIDUntouched(t *testing.T) {
	db := openMigrationTestDB(t)
	seedNaceModel(t, db)
	pdf := runNormalizeNaceAndGetPDF(t, db, `{"Parser:test":{"pdf":{"parse_method":"vlm-model"}}}`)
	if pdf["parse_method"] != "vlm-model" {
		t.Errorf("parse_method = %v, want vlm-model untouched", pdf["parse_method"])
	}
	if got := pdf["layout_recognizer"]; got != nil && got != "" {
		t.Errorf("layout_recognizer = %v, want empty", got)
	}
}

func TestNormalizeNaceParserConfig_EngineTokenInLayout(t *testing.T) {
	db := openMigrationTestDB(t)
	if err := db.AutoMigrate(&entity.Knowledgebase{}); err != nil {
		t.Fatal(err)
	}
	pdf := runNormalizeNaceAndGetPDF(t, db, `{"Parser:test":{"pdf":{"parse_method":"","layout_recognizer":"nace"}}}`)
	if pdf["parse_method"] != "nace" {
		t.Errorf("parse_method = %v, want nace", pdf["parse_method"])
	}
	if got := pdf["layout_recognizer"]; got != nil && got != "" {
		t.Errorf("layout_recognizer = %v, want cleared", got)
	}
}

func TestNormalizeNaceParserConfig_Idempotent(t *testing.T) {
	db := openMigrationTestDB(t)
	if err := db.AutoMigrate(&entity.Knowledgebase{}); err != nil {
		t.Fatal(err)
	}
	_ = runNormalizeNaceAndGetPDF(t, db, `{"Parser:test":{"pdf":{"parse_method":"ndi-parse-low@prod@Nace"}}}`)
	if err := normalizeNaceParserConfigs(context.Background(), db); err != nil {
		t.Fatalf("second normalize: %v", err)
	}
	var got entity.Knowledgebase
	_ = db.First(&got, "id = ?", "kb-nace")
	node, _ := got.ParserConfig["Parser:test"].(map[string]any)
	pdf, _ := node["pdf"].(map[string]any)
	if pdf["parse_method"] != "nace" || pdf["layout_recognizer"] != "ndi-parse-low@prod@Nace" {
		t.Errorf("idempotency broken: %#v", pdf)
	}
}

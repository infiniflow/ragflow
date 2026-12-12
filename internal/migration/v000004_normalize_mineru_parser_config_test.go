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

// helper: run the normalizer on a raw parser_config and return the rewritten
// PDF setup of the given parser node.
func runNormalizeAndGetPDF(t *testing.T, db *gorm.DB, parserConfig string) map[string]any {
	t.Helper()
	kb := entity.Knowledgebase{ID: "kb-1", ParserConfig: entity.JSONMap{}}
	var raw map[string]any
	if err := json.Unmarshal([]byte(parserConfig), &raw); err != nil {
		t.Fatalf("unmarshal fixture: %v", err)
	}
	kb.ParserConfig = entity.JSONMap(raw)
	if err := db.Create(&kb).Error; err != nil {
		t.Fatalf("create knowledgebase: %v", err)
	}
	if err := normalizeMineruParserConfigs(context.Background(), db); err != nil {
		t.Fatalf("normalize: %v", err)
	}
	var got entity.Knowledgebase
	if err := db.First(&got, "id = ?", "kb-1").Error; err != nil {
		t.Fatalf("read back: %v", err)
	}
	node, _ := got.ParserConfig["Parser:test"].(map[string]any)
	pdf, _ := node["pdf"].(map[string]any)
	return pdf
}

func TestNormalizeMineruParserConfig_CompositeInParseMethod(t *testing.T) {
	db := openMigrationTestDB(t)
	if err := db.AutoMigrate(&entity.Knowledgebase{}); err != nil {
		t.Fatal(err)
	}
	pdf := runNormalizeAndGetPDF(t, db, `{"Parser:test":{"pdf":{"parse_method":"MinerU-HTML@default@MinerU"}}}`)
	if pdf["parse_method"] != "mineru" {
		t.Errorf("parse_method = %v, want mineru", pdf["parse_method"])
	}
	if pdf["layout_recognizer"] != "MinerU-HTML@default@MinerU" {
		t.Errorf("layout_recognizer = %v, want original selector", pdf["layout_recognizer"])
	}
}

func TestNormalizeMineruParserConfig_MineruEngineTokenInLayout(t *testing.T) {
	db := openMigrationTestDB(t)
	if err := db.AutoMigrate(&entity.Knowledgebase{}); err != nil {
		t.Fatal(err)
	}
	pdf := runNormalizeAndGetPDF(t, db, `{"Parser:test":{"pdf":{"parse_method":"","layout_recognizer":"mineru"}}}`)
	if pdf["parse_method"] != "mineru" {
		t.Errorf("parse_method = %v, want mineru", pdf["parse_method"])
	}
	if pdf["layout_recognizer"] != "" && pdf["layout_recognizer"] != nil {
		t.Errorf("layout_recognizer = %v, want cleared", pdf["layout_recognizer"])
	}
}

// Adversarial: the layout selector's provider segment, not a substring in the
// model/instance segment, decides the engine. An instance named "mineru-prod"
// on a Nace provider must not be mistaken for MinerU.
func TestNormalizeMineruParserConfig_ProviderSegmentDecides(t *testing.T) {
	db := openMigrationTestDB(t)
	if err := db.AutoMigrate(&entity.Knowledgebase{}); err != nil {
		t.Fatal(err)
	}
	pdf := runNormalizeAndGetPDF(t, db, `{"Parser:test":{"pdf":{"parse_method":"deepdoc","layout_recognizer":"ndi-parse-low@mineru-prod@Nace"}}}`)
	if got := pdf["parse_method"]; got != "ndi-parse-low@mineru-prod@Nace" {
		t.Errorf("parse_method = %v, want the selector moved out of layout", got)
	}
	if got := pdf["layout_recognizer"]; got != "" && got != nil {
		t.Errorf("layout_recognizer = %v, want cleared", got)
	}
}

// The newly added rule: a pseudo-deepdoc placeholder with a scope-external
// OCR provider selector must be cleared so the strict guard does not hijack it.
func TestNormalizeMineruParserConfig_ClearsPseudoDeepdoc(t *testing.T) {
	db := openMigrationTestDB(t)
	if err := db.AutoMigrate(&entity.Knowledgebase{}); err != nil {
		t.Fatal(err)
	}
	pdf := runNormalizeAndGetPDF(t, db, `{"Parser:test":{"pdf":{"parse_method":"deepdoc","layout_recognizer":"ndi-parse-low@default@Nace"}}}`)
	if got := pdf["parse_method"]; got != "ndi-parse-low@default@Nace" {
		t.Errorf("parse_method = %v, want the selector moved out of layout", got)
	}
	if got := pdf["layout_recognizer"]; got != "" && got != nil {
		t.Errorf("layout_recognizer = %v, want cleared", got)
	}
}

func TestNormalizeMineruParserConfig_BareUUIDUntouched(t *testing.T) {
	db := openMigrationTestDB(t)
	if err := db.AutoMigrate(&entity.Knowledgebase{}); err != nil {
		t.Fatal(err)
	}
	pdf := runNormalizeAndGetPDF(t, db, `{"Parser:test":{"pdf":{"parse_method":"","layout_recognizer":"0123456789abcdef0123456789abcdef"}}}`)
	if got := pdf["layout_recognizer"]; got != "0123456789abcdef0123456789abcdef" {
		t.Errorf("layout_recognizer = %v, want unchanged UUID", got)
	}
}

func TestNormalizeMineruParserConfig_DeepDocInstanceIDMerged(t *testing.T) {
	db := openMigrationTestDB(t)
	if err := db.AutoMigrate(&entity.Knowledgebase{}); err != nil {
		t.Fatal(err)
	}
	pdf := runNormalizeAndGetPDF(t, db, `{"Parser:test":{"pdf":{"parse_method":"deepdoc","deepdoc_instance_id":"inst-1"}}}`)
	if _, exists := pdf["deepdoc_instance_id"]; exists {
		t.Error("deepdoc_instance_id still present")
	}
	if got := pdf["layout_recognizer"]; got != "inst-1" {
		t.Errorf("layout_recognizer = %v, want inst-1", got)
	}
}

func TestNormalizeMineruParserConfig_Idempotent(t *testing.T) {
	db := openMigrationTestDB(t)
	if err := db.AutoMigrate(&entity.Knowledgebase{}); err != nil {
		t.Fatal(err)
	}
	_ = runNormalizeAndGetPDF(t, db, `{"Parser:test":{"pdf":{"parse_method":"MinerU-HTML@default@MinerU"}}}`)
	// second run on the same db must not panic or change anything
	if err := normalizeMineruParserConfigs(context.Background(), db); err != nil {
		t.Fatalf("second normalize: %v", err)
	}
	var got entity.Knowledgebase
	_ = db.First(&got, "id = ?", "kb-1")
	node, _ := got.ParserConfig["Parser:test"].(map[string]any)
	pdf, _ := node["pdf"].(map[string]any)
	if pdf["parse_method"] != "mineru" || pdf["layout_recognizer"] != "MinerU-HTML@default@MinerU" {
		t.Errorf("idempotency broken: %#v", pdf)
	}
}

// Review finding B2: a typical migrated config has parse_method left at the
// default "deepdoc" while a MinerU composite selector sits in
// layout_recognizer. The strict guard would otherwise hijack it. The
// selector must be moved out of layout into parse_method.
func TestNormalizeMineruParserConfig_MineruSelectorBehindDeepdoc(t *testing.T) {
	db := openMigrationTestDB(t)
	if err := db.AutoMigrate(&entity.Knowledgebase{}); err != nil {
		t.Fatal(err)
	}
	pdf := runNormalizeAndGetPDF(t, db, `{"Parser:test":{"pdf":{"parse_method":"deepdoc","layout_recognizer":"MinerU-model@default@MinerU"}}}`)
	if got := pdf["parse_method"]; got != "MinerU-model@default@MinerU" {
		t.Errorf("parse_method = %v, want the MinerU selector moved out of layout", got)
	}
	if got := pdf["layout_recognizer"]; got != "" && got != nil {
		t.Errorf("layout_recognizer = %v, want cleared", got)
	}
}

// Review finding B3: when Rule 3 relocates a scope-external selector and also
// clears layout, a retired deepdoc_instance_id must still be preserved (not
// dropped by a stale local layout variable).
func TestNormalizeMineruParserConfig_InstanceIDSurvivesSelectorRelocation(t *testing.T) {
	db := openMigrationTestDB(t)
	if err := db.AutoMigrate(&entity.Knowledgebase{}); err != nil {
		t.Fatal(err)
	}
	pdf := runNormalizeAndGetPDF(t, db, `{"Parser:test":{"pdf":{"parse_method":"deepdoc","layout_recognizer":"ndi-parse-low@default@Nace","deepdoc_instance_id":"inst-1"}}}`)
	if _, exists := pdf["deepdoc_instance_id"]; exists {
		t.Error("deepdoc_instance_id still present")
	}
	if got := pdf["layout_recognizer"]; got != "inst-1" {
		t.Errorf("layout_recognizer = %v, want inst-1 (instance ID must survive selector relocation)", got)
	}
}

// Review finding I2: one malformed parser_config row must not abort the whole
// migration; valid rows are still rewritten.
func TestNormalizeMineruParserConfig_MalformedRowDoesNotAbort(t *testing.T) {
	db := openMigrationTestDB(t)
	if err := db.AutoMigrate(&entity.Knowledgebase{}); err != nil {
		t.Fatal(err)
	}
	// Insert a valid row through GORM (satisfies all NOT NULL columns), then
	// overwrite parser_config with malformed text via raw SQL.
	bad := entity.Knowledgebase{ID: "kb-bad", ParserConfig: entity.JSONMap{}}
	if err := db.Create(&bad).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("UPDATE knowledgebase SET parser_config = ? WHERE id = ?", "{not-json", "kb-bad").Error; err != nil {
		t.Fatal(err)
	}
	pdf := runNormalizeAndGetPDF(t, db, `{"Parser:test":{"pdf":{"parse_method":"MinerU-HTML@default@MinerU"}}}`)
	if pdf["parse_method"] != "mineru" {
		t.Errorf("parse_method = %v, want mineru (valid row must migrate despite malformed row)", pdf["parse_method"])
	}
}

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

// runNormalizeSoMark reads one knowledgebase parser_config through the SoMark
// migration and returns the rewritten PDF setup of node "Parser:test".
func runNormalizeSoMark(t *testing.T, db *gorm.DB, parserConfig string) map[string]any {
	t.Helper()
	var raw map[string]any
	if err := json.Unmarshal([]byte(parserConfig), &raw); err != nil {
		t.Fatalf("unmarshal fixture: %v", err)
	}
	kb := entity.Knowledgebase{ID: "kb-1", ParserConfig: entity.JSONMap(raw)}
	if err := db.Create(&kb).Error; err != nil {
		t.Fatalf("create knowledgebase: %v", err)
	}
	if err := normalizeSoMarkParserConfigs(context.Background(), db); err != nil {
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

func TestNormalizeSoMarkParserConfig_CompositeInParseMethod(t *testing.T) {
	db := openMigrationTestDB(t)
	if err := db.AutoMigrate(&entity.Knowledgebase{}); err != nil {
		t.Fatal(err)
	}
	pdf := runNormalizeSoMark(t, db, `{"Parser:test":{"pdf":{"parse_method":"SoMark-model@default@SoMark"}}}`)
	if pdf["parse_method"] != "somark" {
		t.Errorf("parse_method = %v, want somark", pdf["parse_method"])
	}
	if pdf["layout_recognizer"] != "SoMark-model@default@SoMark" {
		t.Errorf("layout_recognizer = %v, want the original selector", pdf["layout_recognizer"])
	}
}

func TestNormalizeSoMarkParserConfig_SelectorBehindDeepdoc(t *testing.T) {
	db := openMigrationTestDB(t)
	if err := db.AutoMigrate(&entity.Knowledgebase{}); err != nil {
		t.Fatal(err)
	}
	pdf := runNormalizeSoMark(t, db, `{"Parser:test":{"pdf":{"parse_method":"deepdoc","layout_recognizer":"SoMark-model@default@SoMark"}}}`)
	if pdf["parse_method"] != "somark" {
		t.Errorf("parse_method = %v, want somark", pdf["parse_method"])
	}
	if pdf["layout_recognizer"] != "SoMark-model@default@SoMark" {
		t.Errorf("layout_recognizer = %v, want the instance selector preserved", pdf["layout_recognizer"])
	}
}

func TestNormalizeSoMarkParserConfig_EngineTokenInLayout(t *testing.T) {
	db := openMigrationTestDB(t)
	if err := db.AutoMigrate(&entity.Knowledgebase{}); err != nil {
		t.Fatal(err)
	}
	pdf := runNormalizeSoMark(t, db, `{"Parser:test":{"pdf":{"parse_method":"","layout_recognizer":"somark"}}}`)
	if pdf["parse_method"] != "somark" {
		t.Errorf("parse_method = %v, want somark", pdf["parse_method"])
	}
	if got := pdf["layout_recognizer"]; got != "" && got != nil {
		t.Errorf("layout_recognizer = %v, want cleared", got)
	}
}

// The provider segment, not a substring in the model/instance segment, decides
// the engine: an instance named "somark-prod" on another provider must not be
// rewritten.
func TestNormalizeSoMarkParserConfig_ProviderSegmentDecides(t *testing.T) {
	db := openMigrationTestDB(t)
	if err := db.AutoMigrate(&entity.Knowledgebase{}); err != nil {
		t.Fatal(err)
	}
	pdf := runNormalizeSoMark(t, db, `{"Parser:test":{"pdf":{"parse_method":"deepdoc","layout_recognizer":"ndi@somark-prod@Nace"}}}`)
	if pdf["parse_method"] != "deepdoc" {
		t.Errorf("parse_method = %v, want deepdoc untouched", pdf["parse_method"])
	}
	if pdf["layout_recognizer"] != "ndi@somark-prod@Nace" {
		t.Errorf("layout_recognizer = %v, want untouched", pdf["layout_recognizer"])
	}
}

func TestNormalizeSoMarkParserConfig_Idempotent(t *testing.T) {
	db := openMigrationTestDB(t)
	if err := db.AutoMigrate(&entity.Knowledgebase{}); err != nil {
		t.Fatal(err)
	}
	_ = runNormalizeSoMark(t, db, `{"Parser:test":{"pdf":{"parse_method":"SoMark-model@default@SoMark"}}}`)
	if err := normalizeSoMarkParserConfigs(context.Background(), db); err != nil {
		t.Fatalf("second normalize: %v", err)
	}
	var got entity.Knowledgebase
	_ = db.First(&got, "id = ?", "kb-1")
	node, _ := got.ParserConfig["Parser:test"].(map[string]any)
	pdf, _ := node["pdf"].(map[string]any)
	if pdf["parse_method"] != "somark" || pdf["layout_recognizer"] != "SoMark-model@default@SoMark" {
		t.Errorf("idempotency broken: %#v", pdf)
	}
}

func TestNormalizeSoMarkParserConfig_DocumentTable(t *testing.T) {
	db := openMigrationTestDB(t)
	if err := db.AutoMigrate(&entity.Document{}); err != nil {
		t.Fatal(err)
	}
	doc := entity.Document{ID: "doc-1", ParserConfig: entity.JSONMap{
		"Parser:test": map[string]any{
			"pdf": map[string]any{"parse_method": "SoMark-model@default@SoMark"},
		},
	}}
	if err := db.Create(&doc).Error; err != nil {
		t.Fatal(err)
	}
	if err := normalizeSoMarkParserConfigs(context.Background(), db); err != nil {
		t.Fatalf("normalize: %v", err)
	}
	var got entity.Document
	if err := db.First(&got, "id = ?", "doc-1").Error; err != nil {
		t.Fatal(err)
	}
	node, _ := got.ParserConfig["Parser:test"].(map[string]any)
	pdf, _ := node["pdf"].(map[string]any)
	if pdf["parse_method"] != "somark" || pdf["layout_recognizer"] != "SoMark-model@default@SoMark" {
		t.Fatalf("document pdf = %#v", pdf)
	}
}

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
	"fmt"
	"testing"

	"ragflow/internal/entity"

	"gorm.io/gorm"
)

func runNormalizeMistralAndGetPDF(t *testing.T, db *gorm.DB, parserConfig string) map[string]any {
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
	if err := normalizeMistralParserConfigs(context.Background(), db); err != nil {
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

func TestNormalizeMistralParserConfig_LayoutSelector(t *testing.T) {
	db := openMigrationTestDB(t)
	if err := db.AutoMigrate(&entity.Knowledgebase{}); err != nil {
		t.Fatal(err)
	}
	pdf := runNormalizeMistralAndGetPDF(t, db, `{"Parser:test":{"pdf":{"layout_recognizer":"mistral-ocr-latest@default@Mistral OCR"}}}`)
	if pdf["parse_method"] != "mistral" {
		t.Errorf("parse_method = %v, want mistral", pdf["parse_method"])
	}
	if pdf["layout_recognizer"] != "mistral-ocr-latest@default@Mistral OCR" {
		t.Errorf("layout_recognizer = %v, want the original selector", pdf["layout_recognizer"])
	}
}

func TestNormalizeMistralParserConfig_CompositeInParseMethod(t *testing.T) {
	db := openMigrationTestDB(t)
	if err := db.AutoMigrate(&entity.Knowledgebase{}); err != nil {
		t.Fatal(err)
	}
	pdf := runNormalizeMistralAndGetPDF(t, db, `{"Parser:test":{"pdf":{"parse_method":"mistral-ocr-2512@default@Mistral"}}}`)
	if pdf["parse_method"] != "mistral" {
		t.Errorf("parse_method = %v, want mistral", pdf["parse_method"])
	}
	if pdf["layout_recognizer"] != "mistral-ocr-2512@default@Mistral" {
		t.Errorf("layout_recognizer = %v, want the original selector", pdf["layout_recognizer"])
	}
}

func TestNormalizeMistralParserConfig_MethodSelectorWins(t *testing.T) {
	const selected = "mistral-ocr-latest@b@Mistral OCR"
	for _, layout := range []string{"mistral-ocr-latest@a@Mistral OCR", "ndi@default@Nace", "mistral"} {
		t.Run(layout, func(t *testing.T) {
			db := openMigrationTestDB(t)
			if err := db.AutoMigrate(&entity.Knowledgebase{}); err != nil {
				t.Fatal(err)
			}
			raw := fmt.Sprintf(`{"Parser:test":{"pdf":{"parse_method":%q,"layout_recognizer":%q}}}`, selected, layout)
			pdf := runNormalizeMistralAndGetPDF(t, db, raw)
			if pdf["parse_method"] != "mistral" || pdf["layout_recognizer"] != selected {
				t.Fatalf("migrated PDF setup = %#v, want engine and method selector %q", pdf, selected)
			}
		})
	}
}

func TestNormalizeMistralPDFSetup_LayoutDoesNotOverrideMethod(t *testing.T) {
	const layout = "mistral-ocr-latest@a@Mistral OCR"
	for _, method := range []string{"ndi@default@Nace", "tenant-model-id", "opendataloader", "plain_text"} {
		t.Run(method, func(t *testing.T) {
			setup := map[string]any{"parse_method": method, "layout_recognizer": layout}
			if normalizeMistralPDFSetup(setup) || setup["parse_method"] != method || setup["layout_recognizer"] != layout {
				t.Fatalf("changed a non-Mistral selection: %#v", setup)
			}
		})
	}
}

func TestNormalizeMistralParserConfig_BehindPseudoDeepdoc(t *testing.T) {
	db := openMigrationTestDB(t)
	if err := db.AutoMigrate(&entity.Knowledgebase{}); err != nil {
		t.Fatal(err)
	}
	pdf := runNormalizeMistralAndGetPDF(t, db, `{"Parser:test":{"pdf":{"parse_method":"deepdoc","layout_recognizer":"mistral-ocr-latest@default@Mistral OCR"}}}`)
	if pdf["parse_method"] != "mistral" {
		t.Errorf("parse_method = %v, want mistral", pdf["parse_method"])
	}
	if pdf["layout_recognizer"] != "mistral-ocr-latest@default@Mistral OCR" {
		t.Errorf("layout_recognizer = %v, want the original selector", pdf["layout_recognizer"])
	}
}

func TestNormalizeMistralParserConfig_EngineTokenAlias(t *testing.T) {
	db := openMigrationTestDB(t)
	if err := db.AutoMigrate(&entity.Knowledgebase{}); err != nil {
		t.Fatal(err)
	}
	pdf := runNormalizeMistralAndGetPDF(t, db, `{"Parser:test":{"pdf":{"parse_method":"Mistral OCR","layout_recognizer":"i-1"}}}`)
	if pdf["parse_method"] != "mistral" {
		t.Errorf("parse_method = %v, want mistral", pdf["parse_method"])
	}
	if pdf["layout_recognizer"] != "i-1" {
		t.Errorf("layout_recognizer = %v, want i-1", pdf["layout_recognizer"])
	}
}

func TestNormalizeMistralParserConfig_OtherProviderUntouched(t *testing.T) {
	db := openMigrationTestDB(t)
	if err := db.AutoMigrate(&entity.Knowledgebase{}); err != nil {
		t.Fatal(err)
	}
	pdf := runNormalizeMistralAndGetPDF(t, db, `{"Parser:test":{"pdf":{"parse_method":"plain_text","layout_recognizer":"ndi-parse-low@default@Nace"}}}`)
	if pdf["parse_method"] != "plain_text" {
		t.Errorf("parse_method = %v, want plain_text", pdf["parse_method"])
	}
	if pdf["layout_recognizer"] != "ndi-parse-low@default@Nace" {
		t.Errorf("layout_recognizer = %v, want the Nace selector", pdf["layout_recognizer"])
	}
}

func TestNormalizeMistralParserConfig_Idempotent(t *testing.T) {
	db := openMigrationTestDB(t)
	if err := db.AutoMigrate(&entity.Knowledgebase{}); err != nil {
		t.Fatal(err)
	}
	_ = runNormalizeMistralAndGetPDF(t, db, `{"Parser:test":{"pdf":{"parse_method":"mistral-ocr-latest@default@Mistral OCR"}}}`)
	if err := normalizeMistralParserConfigs(context.Background(), db); err != nil {
		t.Fatalf("second normalize: %v", err)
	}
	var got entity.Knowledgebase
	_ = db.First(&got, "id = ?", "kb-1")
	node, _ := got.ParserConfig["Parser:test"].(map[string]any)
	pdf, _ := node["pdf"].(map[string]any)
	if pdf["parse_method"] != "mistral" || pdf["layout_recognizer"] != "mistral-ocr-latest@default@Mistral OCR" {
		t.Errorf("idempotency broken: %#v", pdf)
	}
}

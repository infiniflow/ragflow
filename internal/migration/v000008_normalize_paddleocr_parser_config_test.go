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
)

// runNormalizePaddleAndGetPDF reads one knowledgebase parser_config through the
// PaddleOCR migration and returns the normalized PDF setup of node "Parser:test".
func runNormalizePaddleAndGetPDF(t *testing.T, parserConfig string) map[string]any {
	t.Helper()
	db := openMigrationTestDB(t)
	if err := db.AutoMigrate(&entity.Knowledgebase{}); err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := json.Unmarshal([]byte(parserConfig), &raw); err != nil {
		t.Fatalf("unmarshal fixture: %v", err)
	}
	kb := entity.Knowledgebase{ID: "kb-1", ParserConfig: entity.JSONMap(raw)}
	if err := db.Create(&kb).Error; err != nil {
		t.Fatalf("create knowledgebase: %v", err)
	}
	if err := normalizePaddleOCRParserConfigs(context.Background(), db); err != nil {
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

func TestNormalizePaddleOCRParserConfig_CompositeInParseMethod(t *testing.T) {
	pdf := runNormalizePaddleAndGetPDF(t, `{"Parser:test":{"pdf":{"parse_method":"PaddleOCR-VL-1.5@paddle1.5@PaddleOCR"}}}`)
	if got, want := pdf["parse_method"], "paddleocr"; got != want {
		t.Errorf("parse_method = %v, want %v", got, want)
	}
	if got, want := pdf["layout_recognizer"], "PaddleOCR-VL-1.5@paddle1.5@PaddleOCR"; got != want {
		t.Errorf("layout_recognizer = %v, want %v", got, want)
	}
}

// The 000004 migration relocates a pseudo-deepdoc placeholder selector from
// layout_recognizer into parse_method. This step must finish the split and
// keep the selector as the instance reference.
func TestNormalizePaddleOCRParserConfig_PseudoDeepdocSelector(t *testing.T) {
	pdf := runNormalizePaddleAndGetPDF(t, `{"Parser:test":{"pdf":{"parse_method":"PaddleOCR-VL-1.6@default@PaddleOCR.local"}}}`)
	if got, want := pdf["parse_method"], "paddleocr"; got != want {
		t.Errorf("parse_method = %v, want %v", got, want)
	}
	if got, want := pdf["layout_recognizer"], "PaddleOCR-VL-1.6@default@PaddleOCR.local"; got != want {
		t.Errorf("layout_recognizer = %v, want %v", got, want)
	}
}

func TestNormalizePaddleOCRParserConfig_SelectorInLayoutWithEmptyEngine(t *testing.T) {
	pdf := runNormalizePaddleAndGetPDF(t, `{"Parser:test":{"pdf":{"parse_method":"","layout_recognizer":"PaddleOCR-VL-1.5@paddle1.5@PaddleOCR"}}}`)
	if got, want := pdf["parse_method"], "paddleocr"; got != want {
		t.Errorf("parse_method = %v, want %v", got, want)
	}
	if got, want := pdf["layout_recognizer"], "PaddleOCR-VL-1.5@paddle1.5@PaddleOCR"; got != want {
		t.Errorf("layout_recognizer = %v, want %v", got, want)
	}
}

// An explicit non-deepdoc engine owns the choice; a stale layout selector must
// not silently rewrite it.
func TestNormalizePaddleOCRParserConfig_ExplicitEngineWins(t *testing.T) {
	pdf := runNormalizePaddleAndGetPDF(t, `{"Parser:test":{"pdf":{"parse_method":"plain_text","layout_recognizer":"PaddleOCR-VL-1.5@paddle1.5@PaddleOCR"}}}`)
	if got, want := pdf["parse_method"], "plain_text"; got != want {
		t.Errorf("parse_method = %v, want %v", got, want)
	}
	if got, want := pdf["layout_recognizer"], "PaddleOCR-VL-1.5@paddle1.5@PaddleOCR"; got != want {
		t.Errorf("layout_recognizer = %v, want %v", got, want)
	}
}

// A provider spelling in the model or instance segment must not be mistaken
// for the provider: only the last "@" segment decides.
func TestNormalizePaddleOCRParserConfig_ProviderSegmentDecides(t *testing.T) {
	pdf := runNormalizePaddleAndGetPDF(t, `{"Parser:test":{"pdf":{"parse_method":"paddleocr-model@PaddleOCR@Nace"}}}`)
	if got, want := pdf["parse_method"], "paddleocr-model@PaddleOCR@Nace"; got != want {
		t.Errorf("parse_method = %v, want %v (selector must stay unchanged)", got, want)
	}
	if got := pdf["layout_recognizer"]; got != "" && got != nil {
		t.Errorf("layout_recognizer = %v, want unchanged empty", got)
	}
}

func TestNormalizePaddleOCRParserConfig_BareUUIDUntouched(t *testing.T) {
	const modelID = "d13ffec6c1e34b1abc30e540b692d83d"
	pdf := runNormalizePaddleAndGetPDF(t, `{"Parser:test":{"pdf":{"parse_method":"`+modelID+`"}}}`)
	if got := pdf["parse_method"]; got != modelID {
		t.Errorf("parse_method = %v, want bare UUID %q left for tenant resolution", got, modelID)
	}
	if got := pdf["layout_recognizer"]; got != "" && got != nil {
		t.Errorf("layout_recognizer = %v, want unchanged empty", got)
	}
}

func TestNormalizePaddleOCRParserConfig_Idempotent(t *testing.T) {
	db := openMigrationTestDB(t)
	if err := db.AutoMigrate(&entity.Knowledgebase{}); err != nil {
		t.Fatal(err)
	}
	kb := entity.Knowledgebase{ID: "kb-1", ParserConfig: entity.JSONMap{}}
	var raw map[string]any
	if err := json.Unmarshal([]byte(`{"Parser:test":{"pdf":{"parse_method":"PaddleOCR-VL-1.5@paddle1.5@PaddleOCR"}}}`), &raw); err != nil {
		t.Fatal(err)
	}
	kb.ParserConfig = entity.JSONMap(raw)
	if err := db.Create(&kb).Error; err != nil {
		t.Fatal(err)
	}
	if err := normalizePaddleOCRParserConfigs(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	var first entity.Knowledgebase
	if err := db.First(&first, "id = ?", "kb-1").Error; err != nil {
		t.Fatal(err)
	}
	if err := normalizePaddleOCRParserConfigs(context.Background(), db); err != nil {
		t.Fatalf("second normalize: %v", err)
	}
	var second entity.Knowledgebase
	if err := db.First(&second, "id = ?", "kb-1").Error; err != nil {
		t.Fatal(err)
	}
	if string(mustJSON(t, first.ParserConfig)) != string(mustJSON(t, second.ParserConfig)) {
		t.Errorf("idempotency broken: first=%v second=%v", first.ParserConfig, second.ParserConfig)
	}
}

func mustJSON(t *testing.T, cfg entity.JSONMap) []byte {
	t.Helper()
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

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
	"testing"

	"ragflow/internal/entity"
)

// A legacy MonkeyOCR selector in parse_method must be split into the engine
// token and the instance selector, exactly like the MinerU selectors handled by
// the unified contract.
func TestNormalizeMonkeyOCRParserConfig_CompositeInParseMethod(t *testing.T) {
	db := openMigrationTestDB(t)
	if err := db.AutoMigrate(&entity.Knowledgebase{}); err != nil {
		t.Fatal(err)
	}
	pdf := runNormalizeAndGetPDF(t, db, `{"Parser:test":{"pdf":{"parse_method":"MonkeyOCR-pro@default@MonkeyOCR"}}}`)
	if got := pdf["parse_method"]; got != "monkeyocr" {
		t.Errorf("parse_method = %v, want monkeyocr", got)
	}
	if got := pdf["layout_recognizer"]; got != "MonkeyOCR-pro@default@MonkeyOCR" {
		t.Errorf("layout_recognizer = %v, want the original selector", got)
	}
}

func TestNormalizeMonkeyOCRParserConfig_MonkeyOCRv2CompositeInParseMethod(t *testing.T) {
	db := openMigrationTestDB(t)
	if err := db.AutoMigrate(&entity.Knowledgebase{}); err != nil {
		t.Fatal(err)
	}
	pdf := runNormalizeAndGetPDF(t, db, `{"Parser:test":{"pdf":{"parse_method":"MonkeyOCRv2-3B@default@MonkeyOCRv2"}}}`)
	if got := pdf["parse_method"]; got != "monkeyocrv2" {
		t.Errorf("parse_method = %v, want monkeyocrv2", got)
	}
	if got := pdf["layout_recognizer"]; got != "MonkeyOCRv2-3B@default@MonkeyOCRv2" {
		t.Errorf("layout_recognizer = %v, want the original selector", got)
	}
}

// A selector left in layout_recognizer behind the default deepdoc placeholder
// must promote the MonkeyOCR engine while keeping the selector as the instance.
func TestNormalizeMonkeyOCRParserConfig_SelectorBehindDeepdoc(t *testing.T) {
	db := openMigrationTestDB(t)
	if err := db.AutoMigrate(&entity.Knowledgebase{}); err != nil {
		t.Fatal(err)
	}
	pdf := runNormalizeAndGetPDF(t, db, `{"Parser:test":{"pdf":{"parse_method":"deepdoc","layout_recognizer":"MonkeyOCRv2-3B@default@MonkeyOCRv2"}}}`)
	if got := pdf["parse_method"]; got != "monkeyocrv2" {
		t.Errorf("parse_method = %v, want monkeyocrv2", got)
	}
	if got := pdf["layout_recognizer"]; got != "MonkeyOCRv2-3B@default@MonkeyOCRv2" {
		t.Errorf("layout_recognizer = %v, want the selector preserved as the instance", got)
	}
}

// The engine token itself is not an instance: a bare MonkeyOCR token in
// layout_recognizer moves to parse_method and layout is cleared.
func TestNormalizeMonkeyOCRParserConfig_EngineTokenInLayout(t *testing.T) {
	db := openMigrationTestDB(t)
	if err := db.AutoMigrate(&entity.Knowledgebase{}); err != nil {
		t.Fatal(err)
	}
	pdf := runNormalizeAndGetPDF(t, db, `{"Parser:test":{"pdf":{"parse_method":"","layout_recognizer":"MonkeyOCR"}}}`)
	if got := pdf["parse_method"]; got != "monkeyocr" {
		t.Errorf("parse_method = %v, want monkeyocr", got)
	}
	if got := pdf["layout_recognizer"]; got != "" && got != nil {
		t.Errorf("layout_recognizer = %v, want cleared", got)
	}
}

// A normalized MonkeyOCR setup must not change on a second run.
func TestNormalizeMonkeyOCRParserConfig_Idempotent(t *testing.T) {
	db := openMigrationTestDB(t)
	if err := db.AutoMigrate(&entity.Knowledgebase{}); err != nil {
		t.Fatal(err)
	}
	_ = runNormalizeAndGetPDF(t, db, `{"Parser:test":{"pdf":{"parse_method":"MonkeyOCR-pro@default@MonkeyOCR"}}}`)
	if err := normalizeMineruParserConfigs(context.Background(), db); err != nil {
		t.Fatalf("second normalize: %v", err)
	}
	var got entity.Knowledgebase
	_ = db.First(&got, "id = ?", "kb-1")
	node, _ := got.ParserConfig["Parser:test"].(map[string]any)
	pdf, _ := node["pdf"].(map[string]any)
	if pdf["parse_method"] != "monkeyocr" || pdf["layout_recognizer"] != "MonkeyOCR-pro@default@MonkeyOCR" {
		t.Errorf("idempotency broken: %#v", pdf)
	}
}

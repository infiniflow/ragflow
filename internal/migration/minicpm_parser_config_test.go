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

// A MiniCPM-OCR instance selected for PDF parsing follows the unified contract:
// parse_method names the engine and layout_recognizer keeps the instance.
func TestNormalizeMiniCPMParserConfig_CompositeInParseMethod(t *testing.T) {
	db := openMigrationTestDB(t)
	if err := db.AutoMigrate(&entity.Knowledgebase{}); err != nil {
		t.Fatal(err)
	}
	pdf := runNormalizeAndGetPDF(t, db, `{"Parser:test":{"pdf":{"parse_method":"MiniCPM-OCR-1.0@default@MiniCPM-OCR"}}}`)
	if got := pdf["parse_method"]; got != "minicpm-ocr" {
		t.Errorf("parse_method = %v, want minicpm-ocr", got)
	}
	if got := pdf["layout_recognizer"]; got != "MiniCPM-OCR-1.0@default@MiniCPM-OCR" {
		t.Errorf("layout_recognizer = %v, want the original instance selector", got)
	}
}

// A legacy pseudo-deepdoc placeholder in front of a MiniCPM-OCR selector is
// promoted to the MiniCPM-OCR engine while the selector stays the instance.
func TestNormalizeMiniCPMParserConfig_SelectorBehindPseudoDeepdoc(t *testing.T) {
	db := openMigrationTestDB(t)
	if err := db.AutoMigrate(&entity.Knowledgebase{}); err != nil {
		t.Fatal(err)
	}
	pdf := runNormalizeAndGetPDF(t, db, `{"Parser:test":{"pdf":{"parse_method":"deepdoc","layout_recognizer":"MiniCPM-OCR-1.0@default@MiniCPM-OCR"}}}`)
	if got := pdf["parse_method"]; got != "minicpm-ocr" {
		t.Errorf("parse_method = %v, want minicpm-ocr", got)
	}
	if got := pdf["layout_recognizer"]; got != "MiniCPM-OCR-1.0@default@MiniCPM-OCR" {
		t.Errorf("layout_recognizer = %v, want the original instance selector", got)
	}
}

func TestNormalizeMiniCPMParserConfig_Idempotent(t *testing.T) {
	db := openMigrationTestDB(t)
	if err := db.AutoMigrate(&entity.Knowledgebase{}); err != nil {
		t.Fatal(err)
	}
	_ = runNormalizeAndGetPDF(t, db, `{"Parser:test":{"pdf":{"parse_method":"deepdoc","layout_recognizer":"MiniCPM-OCR-1.0@default@MiniCPM-OCR"}}}`)
	if err := normalizeMineruParserConfigs(context.Background(), db); err != nil {
		t.Fatalf("second normalize: %v", err)
	}
	var got entity.Knowledgebase
	if err := db.First(&got, "id = ?", "kb-1").Error; err != nil {
		t.Fatal(err)
	}
	node, _ := got.ParserConfig["Parser:test"].(map[string]any)
	pdf, _ := node["pdf"].(map[string]any)
	if pdf["parse_method"] != "minicpm-ocr" {
		t.Errorf("parse_method = %v, want minicpm-ocr after a second run", pdf["parse_method"])
	}
	if pdf["layout_recognizer"] != "MiniCPM-OCR-1.0@default@MiniCPM-OCR" {
		t.Errorf("layout_recognizer = %v, want the instance selector after a second run", pdf["layout_recognizer"])
	}
}

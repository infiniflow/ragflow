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
	"reflect"
	"testing"

	"ragflow/internal/entity"

	"gorm.io/gorm"
)

// runNormalizeImage reads one knowledgebase parser_config through the image
// migration and returns the normalized image setup of node "Parser:test".
func runNormalizeImage(t *testing.T, db *gorm.DB, parserConfig string) map[string]any {
	t.Helper()
	var raw map[string]any
	if err := json.Unmarshal([]byte(parserConfig), &raw); err != nil {
		t.Fatalf("unmarshal fixture: %v", err)
	}
	kb := entity.Knowledgebase{ID: "kb-1", ParserConfig: entity.JSONMap(raw)}
	if err := db.Create(&kb).Error; err != nil {
		t.Fatalf("create knowledgebase: %v", err)
	}
	if err := normalizeImageParserConfigs(context.Background(), db); err != nil {
		t.Fatalf("normalize: %v", err)
	}
	var got entity.Knowledgebase
	if err := db.First(&got, "id = ?", "kb-1").Error; err != nil {
		t.Fatalf("read back: %v", err)
	}
	node, _ := got.ParserConfig["Parser:test"].(map[string]any)
	image, _ := node["image"].(map[string]any)
	return image
}

func TestNormalizeImageParserConfig_MappingTable(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want map[string]any
	}{
		{
			name: "deepdoc instance",
			in:   `{"Parser:test":{"image":{"ocr_model_id":"","deepdoc_instance_id":"inst-42"}}}`,
			want: map[string]any{
				"ocr_enabled": true, "parse_method": "deepdoc",
				"layout_recognizer": "inst-42", "image_vision_model_id": "",
			},
		},
		{
			name: "paddleocr model",
			in:   `{"Parser:test":{"image":{"ocr_model_id":"model-b"}}}`,
			want: map[string]any{
				"ocr_enabled": true, "parse_method": "paddleocr",
				"layout_recognizer": "model-b", "image_vision_model_id": "",
			},
		},
		{
			name: "legacy VLM ref",
			in:   `{"Parser:test":{"image":{"parse_method":"gpt-4o@OpenAI"}}}`,
			want: map[string]any{
				"ocr_enabled": false, "parse_method": "deepdoc",
				"layout_recognizer": "", "image_vision_model_id": "gpt-4o@OpenAI",
			},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			db := openMigrationTestDB(t)
			if err := db.AutoMigrate(&entity.Knowledgebase{}); err != nil {
				t.Fatal(err)
			}
			got := runNormalizeImage(t, db, c.in)
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("image = %#v, want %#v", got, c.want)
			}
		})
	}
}

// Adversarial: the migration must leave the PDF family byte-for-byte intact
// (compared as parsed maps) while normalizing image in the same node.
func TestNormalizeImageParserConfig_DoesNotTouchPDF(t *testing.T) {
	db := openMigrationTestDB(t)
	if err := db.AutoMigrate(&entity.Knowledgebase{}); err != nil {
		t.Fatal(err)
	}
	in := `{"Parser:test":{"pdf":{"parse_method":"mineru","layout_recognizer":"MinerU-HTML@default@MinerU"},"image":{"parse_method":"ocr"}}}`
	var raw map[string]any
	if err := json.Unmarshal([]byte(in), &raw); err != nil {
		t.Fatal(err)
	}
	testNode, _ := raw["Parser:test"].(map[string]any)
	wantPDF, _ := testNode["pdf"].(map[string]any)
	kb := entity.Knowledgebase{ID: "kb-1", ParserConfig: entity.JSONMap(raw)}
	if err := db.Create(&kb).Error; err != nil {
		t.Fatal(err)
	}
	if err := normalizeImageParserConfigs(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	var got entity.Knowledgebase
	if err := db.First(&got, "id = ?", "kb-1").Error; err != nil {
		t.Fatal(err)
	}
	node, _ := got.ParserConfig["Parser:test"].(map[string]any)
	gotPDF, _ := node["pdf"].(map[string]any)
	if !reflect.DeepEqual(gotPDF, wantPDF) {
		t.Errorf("pdf setup was rewritten: got %#v, want %#v", gotPDF, wantPDF)
	}
}

// Adversarial: a malformed row and a wrong-type row must be skipped without
// aborting the migration or corrupting other rows.
func TestNormalizeImageParserConfig_SkipsBadRows(t *testing.T) {
	db := openMigrationTestDB(t)
	if err := db.AutoMigrate(&entity.Knowledgebase{}); err != nil {
		t.Fatal(err)
	}
	good := `{"Parser:test":{"image":{"parse_method":"ocr"}}}`
	badType := `{"Parser:test":{"image":{"ocr_enabled":"true"}}}`
	rows := []entity.Knowledgebase{
		{ID: "kb-bad-json", ParserConfig: entity.JSONMap{}},
		{ID: "kb-good", ParserConfig: entity.JSONMap{}},
		{ID: "kb-bad-type", ParserConfig: entity.JSONMap{}},
	}
	for i := range rows {
		if err := db.Create(&rows[i]).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Table("knowledgebase").Where("id = ?", "kb-bad-json").Update("parser_config", "{not json").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Table("knowledgebase").Where("id = ?", "kb-good").Update("parser_config", good).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Table("knowledgebase").Where("id = ?", "kb-bad-type").Update("parser_config", badType).Error; err != nil {
		t.Fatal(err)
	}
	if err := normalizeImageParserConfigs(context.Background(), db); err != nil {
		t.Fatalf("migration must not abort on bad rows: %v", err)
	}
	var goodRow entity.Knowledgebase
	if err := db.First(&goodRow, "id = ?", "kb-good").Error; err != nil {
		t.Fatal(err)
	}
	node, _ := goodRow.ParserConfig["Parser:test"].(map[string]any)
	image, _ := node["image"].(map[string]any)
	if image["ocr_enabled"] != true || image["parse_method"] != "deepdoc" {
		t.Errorf("good row was not normalized: %#v", image)
	}
	var badRow entity.Knowledgebase
	if err := db.First(&badRow, "id = ?", "kb-bad-type").Error; err != nil {
		t.Fatal(err)
	}
	node, _ = badRow.ParserConfig["Parser:test"].(map[string]any)
	image, _ = node["image"].(map[string]any)
	if image["ocr_enabled"] != "true" {
		t.Errorf("bad-type row was rewritten: %#v", image)
	}
}

// Idempotency: running the migration twice must leave the config unchanged.
func TestNormalizeImageParserConfig_Idempotent(t *testing.T) {
	db := openMigrationTestDB(t)
	if err := db.AutoMigrate(&entity.Knowledgebase{}); err != nil {
		t.Fatal(err)
	}
	_ = runNormalizeImage(t, db, `{"Parser:test":{"image":{"parse_method":"gpt-4o@OpenAI"}}}`)
	var first entity.Knowledgebase
	if err := db.First(&first, "id = ?", "kb-1").Error; err != nil {
		t.Fatal(err)
	}
	if err := normalizeImageParserConfigs(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	var second entity.Knowledgebase
	if err := db.First(&second, "id = ?", "kb-1").Error; err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(first.ParserConfig, second.ParserConfig) {
		t.Errorf("migration is not idempotent: first=%#v second=%#v", first.ParserConfig, second.ParserConfig)
	}
}

func openParserConfigTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db := openMigrationTestDB(t)
	if err := db.AutoMigrate(&entity.Knowledgebase{}, &entity.Document{}); err != nil {
		t.Fatal(err)
	}
	return db
}

// TestNormalizeImageParserConfig_BothTables is adversarial: the migration must
// rewrite stored image setups in BOTH tables. A single-table implementation
// would pass the knowledgebase-only tests but leave document configs stale.
func TestNormalizeImageParserConfig_BothTables(t *testing.T) {
	db := openParserConfigTestDB(t)
	legacy := `{"Parser:test":{"image":{"parse_method":"gpt-4o@OpenAI"}}}`
	var raw map[string]any
	if err := json.Unmarshal([]byte(legacy), &raw); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&entity.Knowledgebase{ID: "kb-both", ParserConfig: entity.JSONMap(raw)}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&entity.Document{ID: "doc-both", ParserConfig: entity.JSONMap(raw)}).Error; err != nil {
		t.Fatal(err)
	}
	if err := normalizeImageParserConfigs(context.Background(), db); err != nil {
		t.Fatalf("normalize: %v", err)
	}

	var kb entity.Knowledgebase
	if err := db.First(&kb, "id = ?", "kb-both").Error; err != nil {
		t.Fatal(err)
	}
	kbNode, _ := kb.ParserConfig["Parser:test"].(map[string]any)
	kbImage, _ := kbNode["image"].(map[string]any)
	if kbImage["image_vision_model_id"] != "gpt-4o@OpenAI" {
		t.Errorf("knowledgebase image not normalized: %#v", kbImage)
	}

	var doc entity.Document
	if err := db.First(&doc, "id = ?", "doc-both").Error; err != nil {
		t.Fatal(err)
	}
	docNode, _ := doc.ParserConfig["Parser:test"].(map[string]any)
	docImage, _ := docNode["image"].(map[string]any)
	if docImage["image_vision_model_id"] != "gpt-4o@OpenAI" {
		t.Errorf("document image not normalized: %#v", docImage)
	}
	if _, exists := docImage["parse_method"]; !exists {
		t.Error("document image lost the contract fields")
	}
	if docImage["parse_method"] != "deepdoc" || docImage["ocr_enabled"] != false {
		t.Errorf("document image = %#v, want deepdoc/OCR-off", docImage)
	}
}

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
	"reflect"
	"testing"

	"ragflow/internal/entity"
)

func TestMigrateXiaomiOCRPDFConfigs(t *testing.T) {
	db := openMigrationTestDB(t)
	if err := db.AutoMigrate(&entity.DatabaseVersion{}, &entity.Knowledgebase{}, &entity.Document{}); err != nil {
		t.Fatal(err)
	}
	for id := 0; id <= 7; id++ {
		if err := recordVersion(db, id, "Prior database version"); err != nil {
			t.Fatal(err)
		}
	}

	const selector = "SeerRay-Lab/Xiaomi-OCR-0@default@XiaomiOCR"
	kbConfig := entity.JSONMap{
		"Parser:primary": map[string]any{"pdf": map[string]any{
			"parse_method": "deepdoc", "layout_recognizer": selector, "remove_toc": true,
		}},
		"Parser:other": map[string]any{"pdf": map[string]any{
			"parse_method": "deepdoc", "layout_recognizer": "deepdoc-instance",
		}},
	}
	docConfig := entity.JSONMap{
		"Parser:primary": map[string]any{"pdf": map[string]any{
			"parse_method": selector, "layout_recognizer": "old-layout",
		}},
		"Parser:other": map[string]any{"pdf": map[string]any{
			"parse_method": "plain_text", "layout_recognizer": selector,
		}},
	}
	if err := db.Create(&entity.Knowledgebase{ID: "kb-1", ParserConfig: kbConfig}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&entity.Document{ID: "doc-1", KbID: "kb-1", ParserConfig: docConfig}).Error; err != nil {
		t.Fatal(err)
	}
	if err := Migrate(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	// Migrate raises the marker to the newest step, and this branch ships steps
	// after 000008 (upstream's 000009/000010/000011 plus the zero-copy
	// 000012/000013), so pin the marker to the application's own version rather
	// than a literal.
	if latest, initialized, err := readVersion(t.Context(), db); latest != appDatabaseVersion || !initialized || err != nil {
		t.Fatalf("migration version = %d, initialized = %t, err = %v", latest, initialized, err)
	}

	kbConfig["Parser:primary"] = map[string]any{"pdf": map[string]any{
		"parse_method": "xiaomiocr", "layout_recognizer": selector, "remove_toc": true,
	}}
	docConfig["Parser:primary"] = map[string]any{"pdf": map[string]any{
		"parse_method": "xiaomiocr", "layout_recognizer": selector,
	}}
	for _, tc := range []struct {
		table, id string
		want      entity.JSONMap
	}{
		{"knowledgebase", "kb-1", kbConfig},
		{"document", "doc-1", docConfig},
	} {
		var row parserConfigRow
		if err := db.Table(tc.table).Where("id = ?", tc.id).Take(&row).Error; err != nil {
			t.Fatal(err)
		}
		cfg, ok := normalizeRawParserConfig(row.ParserConfig)
		if !ok || !reflect.DeepEqual(cfg, tc.want) {
			t.Errorf("%s parser_config = %#v, want %#v", tc.table, cfg, tc.want)
		}
		if normalizeXiaomiOCRInParserConfig(cfg) {
			t.Errorf("%s parser config changed on a second pass", tc.table)
		}
	}
}

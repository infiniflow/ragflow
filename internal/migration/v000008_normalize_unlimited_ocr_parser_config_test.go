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
	"testing"

	"ragflow/internal/entity"

	"gorm.io/gorm"
)

func seedUnlimitedOCRKnowledgebase(t *testing.T, db *gorm.DB, id, parserConfig string) {
	t.Helper()
	var raw map[string]any
	if err := json.Unmarshal([]byte(parserConfig), &raw); err != nil {
		t.Fatalf("unmarshal fixture: %v", err)
	}
	kb := entity.Knowledgebase{ID: id, ParserConfig: entity.JSONMap(raw)}
	if err := db.Create(&kb).Error; err != nil {
		t.Fatalf("create knowledgebase %s: %v", id, err)
	}
}

func TestMigrateNormalizesUnlimitedOCRUnifiedContract(t *testing.T) {
	db := openMigrationTestDB(t)
	if err := db.AutoMigrate(&entity.Knowledgebase{}, &entity.DatabaseVersion{}); err != nil {
		t.Fatal(err)
	}

	seedUnlimitedOCRKnowledgebase(t, db, "kb-parse", `{"Parser:test":{"pdf":{"parse_method":"Unlimited-OCR-2@default@Unlimited-OCR-2"}}}`)
	seedUnlimitedOCRKnowledgebase(t, db, "kb-layout", `{"Parser:test":{"pdf":{"parse_method":"","layout_recognizer":"Unlimited-OCR-2@default@Unlimited-OCR-2"}}}`)
	seedUnlimitedOCRKnowledgebase(t, db, "kb-deepdoc", `{"Parser:test":{"pdf":{"parse_method":"deepdoc","layout_recognizer":"Unlimited-OCR-2@default@Unlimited-OCR-2"}}}`)
	seedUnlimitedOCRKnowledgebase(t, db, "kb-engine-in-layout", `{"Parser:test":{"pdf":{"parse_method":"","layout_recognizer":"unlimited-ocr-2"}}}`)
	seedUnlimitedOCRKnowledgebase(t, db, "kb-unified", `{"Parser:test":{"pdf":{"parse_method":"unlimited-ocr-2","layout_recognizer":"instance-1"}}}`)

	// Record the base schema version so only migrations newer than 000007 run.
	if err := recordVersion(db, 7, "unlimited-ocr regression baseline"); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(t.Context(), db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	cases := []struct {
		id         string
		wantMethod string
		wantLayout string
	}{
		{"kb-parse", "unlimited-ocr-2", "Unlimited-OCR-2@default@Unlimited-OCR-2"},
		{"kb-layout", "unlimited-ocr-2", "Unlimited-OCR-2@default@Unlimited-OCR-2"},
		{"kb-deepdoc", "unlimited-ocr-2", "Unlimited-OCR-2@default@Unlimited-OCR-2"},
		{"kb-engine-in-layout", "unlimited-ocr-2", ""},
		{"kb-unified", "unlimited-ocr-2", "instance-1"},
	}
	for _, tc := range cases {
		var got entity.Knowledgebase
		if err := db.First(&got, "id = ?", tc.id).Error; err != nil {
			t.Fatalf("read %s: %v", tc.id, err)
		}
		node, _ := got.ParserConfig["Parser:test"].(map[string]any)
		pdf, _ := node["pdf"].(map[string]any)
		if pdf["parse_method"] != tc.wantMethod {
			t.Errorf("%s parse_method = %v, want %s", tc.id, pdf["parse_method"], tc.wantMethod)
		}
		if pdf["layout_recognizer"] != tc.wantLayout {
			t.Errorf("%s layout_recognizer = %v, want %q", tc.id, pdf["layout_recognizer"], tc.wantLayout)
		}
	}
}

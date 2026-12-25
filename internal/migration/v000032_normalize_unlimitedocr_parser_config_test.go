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

	"gorm.io/gorm"

	"ragflow/internal/entity"
)

func TestMigrateUnlimitedOCRPDFConfigs(t *testing.T) {
	db := openMigrationTestDB(t)
	if err := db.AutoMigrate(&entity.DatabaseVersion{}, &entity.Knowledgebase{}, &entity.Document{},
		&entity.TenantModelProvider{}, &entity.TenantModel{}); err != nil {
		t.Fatal(err)
	}
	if err := recordVersion(db, 30, "Prior database version"); err != nil {
		t.Fatal(err)
	}
	const modelID = "11111111111111111111111111111111"
	const chatID = "22222222222222222222222222222222"
	const otherID = "33333333333333333333333333333333"
	const composite = "Model@East@Unlimited-OCR-2"
	const short = "Model@Unlimited-OCR"
	if err := db.Create(&[]entity.TenantModelProvider{
		{ID: "local", TenantID: "tenant", ProviderName: "Unlimited-OCR-2"},
		{ID: "other", TenantID: "another", ProviderName: "Unlimited-OCR-2"},
	}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&[]entity.TenantModel{
		{ID: modelID, ProviderID: "local", ModelType: int(entity.ModelTypeOCR)},
		{ID: chatID, ProviderID: "local", ModelType: int(entity.ModelTypeChat)},
		{ID: otherID, ProviderID: "other", ModelType: int(entity.ModelTypeOCR)},
	}).Error; err != nil {
		t.Fatal(err)
	}

	pdf := func(method, layout any) map[string]any {
		return map[string]any{"pdf": map[string]any{
			"parse_method": method, "layout_recognizer": layout, "unlimited_ocr_page_guard": true,
		}}
	}
	cfg := entity.JSONMap{
		"Parser:method":      pdf(composite, ""),
		"Parser:layout":      pdf("", modelID),
		"Parser:short":       pdf("", short),
		"Parser:placeholder": pdf("DeepDoc", short),
		"Parser:namedAlias":  pdf("unlimited_ocr", composite),
		"Parser:deepdocID":   pdf("DeepDoc", modelID),
		"Parser:ambiguous":   pdf("MonkeyOCRv2-model@East@Unlimited-OCR-2", ""),
		"Parser:model":       pdf(modelID, ""),
		"Parser:both":        pdf(modelID, modelID),
		"Parser:alias":       pdf("unlimited_ocr", modelID),
		"Parser:explicit":    pdf("unlimited-ocr-2", modelID),
		"Parser:other":       pdf("plain_text", composite),
		"Parser:lookalike":   pdf("Model@Unlimited-OCR-2@Other", ""),
		"Parser:unknown":     pdf("66666666666666666666666666666666", ""),
		"Parser:chat":        pdf(chatID, ""),
		"Parser:tenant":      pdf(otherID, ""),
		"Parser:invalid":     pdf(false, composite),
		"Parser:empty":       pdf("Model@@Unlimited-OCR-2", ""),
		"Parser:conflict":    pdf(composite, modelID),
		"Parser:image":       map[string]any{"image": map[string]any{"parse_method": modelID}},
	}
	if err := db.Create(&entity.Knowledgebase{ID: "kb", TenantID: "tenant", ParserConfig: cfg}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&entity.Document{ID: "doc", KbID: "kb", ParserConfig: cfg}).Error; err != nil {
		t.Fatal(err)
	}
	if err := Migrate(t.Context(), db); err != nil {
		t.Fatal(err)
	}

	cfg["Parser:method"] = pdf("unlimited-ocr-2", composite)
	cfg["Parser:short"] = pdf("unlimited-ocr-2", short)
	cfg["Parser:namedAlias"] = pdf("unlimited-ocr-2", composite)
	for _, table := range []string{"knowledgebase", "document"} {
		var row parserConfigRow
		if err := db.Table(table).Take(&row).Error; err != nil {
			t.Fatal(err)
		}
		got, ok := normalizeRawParserConfig(row.ParserConfig)
		if !ok || len(got) != len(cfg) {
			t.Fatalf("%s parser config = %#v", table, got)
		}
		for node, want := range cfg {
			if !reflect.DeepEqual(got[node], want) {
				t.Errorf("%s %s = %#v, want %#v", table, node, got[node], want)
			}
		}
		// A retry after writing the batch but before recording its version
		// must leave normalized rows untouched.
		if err := db.Exec("CREATE TRIGGER reject_" + table + "_rewrite BEFORE UPDATE OF parser_config ON " + table +
			" BEGIN SELECT RAISE(ABORT, 'rewrote normalized config'); END").Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Where("id > ?", 30).Delete(&entity.DatabaseVersion{}).Error; err != nil {
		t.Fatal(err)
	}
	if err := Migrate(t.Context(), db); err != nil {
		t.Fatal(err)
	}
}

func TestUnlimitedOCRMigrationKeepsConcurrentSaves(t *testing.T) {
	db := openMigrationTestDB(t)
	if err := db.AutoMigrate(&entity.Knowledgebase{}, &entity.Document{}); err != nil {
		t.Fatal(err)
	}
	config := func(method, layout, language string) entity.JSONMap {
		return entity.JSONMap{"Parser": map[string]any{
			"pdf":      map[string]any{"parse_method": method, "layout_recognizer": layout},
			"language": language,
		}}
	}
	initial := config("Model@East@Unlimited-OCR-2", "", "en")
	if err := db.Create(&entity.Knowledgebase{ID: "kb", TenantID: "tenant", ParserConfig: initial}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&entity.Document{ID: "doc", KbID: "kb", ParserConfig: initial}).Error; err != nil {
		t.Fatal(err)
	}

	// Commit a save on a separate connection between batch discovery and normalization.
	const selected = "Model@West@Unlimited-OCR-2"
	ids := map[string]string{"knowledgebase": "kb", "document": "doc"}
	saved := map[string]bool{}
	if err := db.Callback().Query().After("gorm:query").Register("save_parser_config", func(tx *gorm.DB) {
		table := tx.Statement.Table
		if id, ok := ids[table]; ok && !saved[table] && tx.RowsAffected > 0 {
			saved[table] = true
			tx.AddError(db.Table(table).Where("id = ?", id).
				Update("parser_config", config(selected, "", "zh")).Error)
		}
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.Connection(func(reader *gorm.DB) error {
		return normalizeUnlimitedOCRParserConfigs(t.Context(), reader)
	}); err != nil {
		t.Fatal(err)
	}
	for table := range ids {
		if !saved[table] {
			t.Fatalf("missing concurrent save for %s", table)
		}
		var row parserConfigRow
		if err := db.Table(table).Take(&row).Error; err != nil {
			t.Fatal(err)
		}
		got, ok := normalizeRawParserConfig(row.ParserConfig)
		if !ok || !reflect.DeepEqual(got, config("unlimited-ocr-2", selected, "zh")) {
			t.Errorf("%s lost the saved parser config: %#v", table, got)
		}
	}
}

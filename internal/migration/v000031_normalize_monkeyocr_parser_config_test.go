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
	"fmt"
	"reflect"
	"testing"

	"ragflow/internal/entity"
)

func TestMonkeyOCREnginesByIDLimitsLookupToBatch(t *testing.T) {
	db := openMigrationTestDB(t)
	if err := db.AutoMigrate(&entity.TenantModelProvider{}, &entity.TenantModel{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&entity.TenantModelProvider{ID: "p", ProviderName: "MonkeyOCR"}).Error; err != nil {
		t.Fatal(err)
	}
	// One document can reference more models than the row batch size.
	cfg := entity.JSONMap{}
	want := map[string]string{}
	var models []entity.TenantModel
	for i := range monkeyOCRBatchSize + 2 {
		id := fmt.Sprintf("%032d", i)
		models = append(models, entity.TenantModel{ID: id, ProviderID: "p", ModelType: int(entity.ModelTypeOCR)})
		pdf := map[string]any{"layout_recognizer": id}
		if i == 0 {
			pdf["parse_method"] = "DeepDoc"
		} else {
			want[id] = "monkeyocr"
		}
		cfg["Parser:"+id] = map[string]any{"pdf": pdf}
	}
	if err := db.CreateInBatches(&models, 50).Error; err != nil {
		t.Fatal(err)
	}
	got, err := monkeyOCREnginesByID(db, []entity.JSONMap{cfg})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("expected only the %d selected models, got %d", len(want), len(got))
	}
}

func TestMigrateMonkeyOCRPDFConfigs(t *testing.T) {
	db := openMigrationTestDB(t)
	if err := db.AutoMigrate(&entity.DatabaseVersion{}, &entity.Knowledgebase{}, &entity.Document{},
		&entity.TenantModelProvider{}, &entity.TenantModel{}); err != nil {
		t.Fatal(err)
	}
	if err := recordVersion(db, 30, "Prior database version"); err != nil {
		t.Fatal(err)
	}
	const v1 = "Model@East@MonkeyOCR"
	const v2 = "Model@West@MonkeyOCRv2"
	const modelID = "11111111111111111111111111111111"
	const chatID = "22222222222222222222222222222222"
	if err := db.Create(&entity.TenantModelProvider{ID: "p", ProviderName: "MonkeyOCRv2"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&[]entity.TenantModel{
		{ID: modelID, ProviderID: "p", ModelType: int(entity.ModelTypeOCR)},
		{ID: chatID, ProviderID: "p", ModelType: int(entity.ModelTypeChat)},
	}).Error; err != nil {
		t.Fatal(err)
	}

	pdf := func(method any, layout string) map[string]any {
		return map[string]any{"pdf": map[string]any{"parse_method": method, "layout_recognizer": layout, "remove_toc": true}}
	}
	cfg := entity.JSONMap{
		"Parser:method":      pdf(v1, ""),
		"Parser:layout":      map[string]any{"pdf": map[string]any{"layout_recognizer": v2, "remove_toc": true}},
		"Parser:blank":       pdf("", "model@MonkeyOCR"),
		"Parser:deepdoc-v1":  pdf("deepdoc", "model@MonkeyOCR"),
		"Parser:deepdoc-v2":  pdf("DeepDoc", v2),
		"Parser:deepdoc-ref": pdf(" deepdoc ", modelID),
		"Parser:id":          pdf(modelID, ""),
		"Parser:other":       pdf("plain_text", v2),
		"Parser:lookalike":   pdf("model@MonkeyOCR@Other", ""),
		"Parser:unknown":     pdf("66666666666666666666666666666666", ""),
		"Parser:chat":        pdf(chatID, ""),
		"Parser:invalid":     pdf(false, v1),
		"Parser:empty":       pdf("model@@MonkeyOCR", ""),
		"Parser:explicit":    pdf("monkeyocrv2", modelID),
		"Parser:conflict":    pdf(v1, v2),
		"Parser:image":       map[string]any{"image": map[string]any{"parse_method": v1}},
	}
	if err := db.Create(&entity.Knowledgebase{ID: "kb", ParserConfig: cfg}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&entity.Document{ID: "doc", KbID: "kb", ParserConfig: cfg}).Error; err != nil {
		t.Fatal(err)
	}
	if err := Migrate(t.Context(), db); err != nil {
		t.Fatal(err)
	}

	cfg["Parser:method"] = pdf("monkeyocr", v1)
	cfg["Parser:layout"] = pdf("monkeyocrv2", v2)
	cfg["Parser:blank"] = pdf("monkeyocr", "model@MonkeyOCR")
	cfg["Parser:id"] = pdf("monkeyocrv2", modelID)
	for _, table := range []string{"knowledgebase", "document"} {
		var row parserConfigRow
		if err := db.Table(table).Take(&row).Error; err != nil {
			t.Fatal(err)
		}
		got, ok := normalizeRawParserConfig(row.ParserConfig)
		if !ok || len(got) != len(cfg) {
			t.Fatalf("%s parser config = %#v", table, got)
		}
		if normalizeMonkeyOCRInParserConfig(got, map[string]string{modelID: "monkeyocrv2"}) {
			t.Errorf("%s parser config changed on the second pass", table)
		}
		for node, want := range cfg {
			if !reflect.DeepEqual(got[node], want) {
				t.Errorf("%s %s = %#v, want %#v", table, node, got[node], want)
			}
		}
	}
}

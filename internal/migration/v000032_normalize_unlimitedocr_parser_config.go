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
	"slices"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/migration/progress"
)

func init() {
	register("Normalize UnlimitedOCR PDF parser configs", normalizeUnlimitedOCRParserConfigs)
}

const unlimitedOCREngine = "unlimited-ocr-2"

var unlimitedOCRNames = []string{unlimitedOCREngine, "unlimited-ocr", "unlimited_ocr"}

func normalizedUnlimitedOCRConfig(raw *string) (entity.JSONMap, bool) {
	cfg, ok := dao.DecodeMigrationParserConfig(raw)
	if !ok {
		return nil, false
	}
	changed := false
	for _, value := range cfg {
		node, _ := value.(map[string]any)
		pdf, _ := node["pdf"].(map[string]any)
		if normalizeUnlimitedOCRPDFSetup(pdf) {
			changed = true
		}
	}
	return cfg, changed
}

func normalizeUnlimitedOCRPDFSetup(pdf map[string]any) bool {
	method, methodOK := pdf["parse_method"].(string)
	layout, layoutOK := pdf["layout_recognizer"].(string)
	if (!methodOK && pdf["parse_method"] != nil) || (!layoutOK && pdf["layout_recognizer"] != nil) {
		return false
	}
	method, layout = strings.TrimSpace(method), strings.TrimSpace(layout)
	if method == unlimitedOCREngine {
		return false
	}
	ref := method
	if method == "" || slices.Contains(unlimitedOCRNames, strings.ToLower(method)) {
		ref = layout
	} else if layout != "" && layout != method {
		// Never choose between conflicting references.
		return false
	}
	if !isUnlimitedOCRComposite(ref) {
		return false
	}
	pdf["parse_method"], pdf["layout_recognizer"] = unlimitedOCREngine, ref
	return true
}

func isUnlimitedOCRComposite(ref string) bool {
	// An engine match skips the UUID probe on older workers. Only
	// composite references are forwarded unchanged by both readers.
	if !strings.Contains(ref, "@") {
		return false
	}
	model, instance, provider, err := common.ParseCompositeModelName(ref)
	if err != nil || strings.TrimSpace(model) == "" || strings.TrimSpace(instance) == "" ||
		!slices.Contains(unlimitedOCRNames, strings.ToLower(provider)) {
		return false
	}
	// A layout model with this prefix selects a different backend first.
	return !strings.HasPrefix(strings.ToLower(model), "monkeyocrv2")
}

func parserConfigQuery(db *gorm.DB, table string) *gorm.DB {
	return db.Table(table).Select("id", "parser_config")
}

func scanParserConfigBatches(db *gorm.DB, visit func(*gorm.DB, string, []parserConfigRow) error) error {
	for _, table := range []string{"knowledgebase", "document"} {
		if !db.Migrator().HasTable(table) || !modelReferenceHasColumn(db, table, "parser_config") {
			continue
		}
		var rows []parserConfigRow
		result := progress.FindInBatches(parserConfigQuery(db, table), table, &rows, 200, func(tx *gorm.DB, _ int) error {
			return visit(tx, table, rows)
		})
		if result.Error != nil {
			return result.Error
		}
	}
	return nil
}

func normalizeUnlimitedOCRParserConfigs(ctx context.Context, db *gorm.DB) error {
	return scanParserConfigBatches(db.WithContext(ctx), func(tx *gorm.DB, table string, rows []parserConfigRow) error {
		var ids []string
		for _, row := range rows {
			if _, changed := normalizedUnlimitedOCRConfig(row.ParserConfig); changed {
				ids = append(ids, row.ID)
			}
		}
		if len(ids) == 0 {
			return nil
		}
		// The migration lock does not exclude API writers. Re-read just the
		// candidates under row locks and normalize the latest saved values.
		return tx.Transaction(func(batch *gorm.DB) error {
			var current []parserConfigRow
			if err := parserConfigQuery(batch, table).
				Clauses(clause.Locking{Strength: "UPDATE"}).
				Where("id IN ?", ids).Order("id").Find(&current).Error; err != nil {
				return err
			}
			for _, row := range current {
				cfg, changed := normalizedUnlimitedOCRConfig(row.ParserConfig)
				if !changed {
					continue
				}
				if err := batch.Table(table).Where("id = ?", row.ID).Update("parser_config", cfg).Error; err != nil {
					return err
				}
			}
			return nil
		})
	})
}

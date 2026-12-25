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
	"strings"

	"gorm.io/gorm"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
)

func init() {
	register("Normalize MonkeyOCR and MonkeyOCRv2 PDF parser configs", normalizeMonkeyOCRParserConfigs)
}

// Look up engine names once. Keep each model reference intact so dispatch
// still resolves it with the caller's access checks.
func monkeyOCREnginesByID(db *gorm.DB) (map[string]string, error) {
	if !db.Migrator().HasTable("tenant_model") || !db.Migrator().HasTable("tenant_model_provider") ||
		!modelReferenceHasColumn(db, "tenant_model", "model_type") {
		return nil, nil
	}
	var rows []struct{ ID, Engine string }
	if err := db.Table("tenant_model AS m").
		Select("m.id, LOWER(p.provider_name) AS engine").
		Joins("JOIN tenant_model_provider AS p ON p.id = m.provider_id").
		Where("(m.model_type & ?) <> 0 AND LOWER(p.provider_name) IN ?", entity.ModelTypeOCR, []string{"monkeyocr", "monkeyocrv2"}).
		Find(&rows).Error; err != nil {
		return nil, err
	}
	engines := make(map[string]string, len(rows))
	for _, row := range rows {
		if common.IsUUID(row.ID) {
			engines[row.ID] = row.Engine
		}
	}
	return engines, nil
}

func normalizeMonkeyOCRInParserConfig(cfg entity.JSONMap, engines map[string]string) bool {
	changed := false
	for _, raw := range cfg {
		node, _ := raw.(map[string]any)
		pdf, _ := node["pdf"].(map[string]any)
		method, methodOK := pdf["parse_method"].(string)
		layout, layoutOK := pdf["layout_recognizer"].(string)
		if (!methodOK && pdf["parse_method"] != nil) || (!layoutOK && pdf["layout_recognizer"] != nil) {
			continue
		}
		method, layout = strings.TrimSpace(method), strings.TrimSpace(layout)
		ref := method
		if method == "" || strings.EqualFold(method, "deepdoc") {
			ref = layout
		} else if layout != "" && layout != method {
			// Do not choose between conflicting selections.
			continue
		}
		engine := engines[ref]
		if engine == "" && strings.Contains(ref, "@") {
			model, instance, provider, err := common.ParseCompositeModelName(ref)
			if err != nil || strings.TrimSpace(model) == "" || strings.TrimSpace(instance) == "" {
				continue
			}
			engine = strings.ToLower(provider)
		}
		if engine != "monkeyocr" && engine != "monkeyocrv2" {
			continue
		}
		pdf["parse_method"], pdf["layout_recognizer"] = engine, ref
		changed = true
	}
	return changed
}

func normalizeMonkeyOCRParserConfigs(ctx context.Context, db *gorm.DB) error {
	db = db.WithContext(ctx)
	engines, err := monkeyOCREnginesByID(db)
	if err != nil {
		return err
	}
	for _, table := range []string{"knowledgebase", "document"} {
		if !db.Migrator().HasTable(table) || !modelReferenceHasColumn(db, table, "parser_config") {
			continue
		}
		var rows []parserConfigRow
		err := db.Table(table).Select("id", "parser_config").FindInBatches(&rows, 200, func(tx *gorm.DB, _ int) error {
			return tx.Transaction(func(batch *gorm.DB) error {
				for _, row := range rows {
					cfg, ok := dao.DecodeMigrationParserConfig(row.ParserConfig)
					if !ok || !normalizeMonkeyOCRInParserConfig(cfg, engines) {
						continue
					}
					if err := batch.Table(table).Where("id = ?", row.ID).Update("parser_config", cfg).Error; err != nil {
						return err
					}
				}
				return nil
			})
		}).Error
		if err != nil {
			return err
		}
	}
	return nil
}

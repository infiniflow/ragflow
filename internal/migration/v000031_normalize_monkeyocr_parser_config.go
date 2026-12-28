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
	"maps"
	"slices"
	"strings"

	"gorm.io/gorm"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/migration/progress"
)

func init() {
	register("Normalize MonkeyOCR and MonkeyOCRv2 PDF parser configs", normalizeMonkeyOCRParserConfigs)
}

const monkeyOCRBatchSize = 200

// Only a single unambiguous selector can be migrated. In particular, a
// stale layout must not override an explicit engine such as DeepDoc.
func monkeyOCRPDFReference(raw any) (map[string]any, string) {
	node, _ := raw.(map[string]any)
	pdf, _ := node["pdf"].(map[string]any)
	method, methodOK := pdf["parse_method"].(string)
	layout, layoutOK := pdf["layout_recognizer"].(string)
	if (!methodOK && pdf["parse_method"] != nil) || (!layoutOK && pdf["layout_recognizer"] != nil) {
		return nil, ""
	}
	method, layout = strings.TrimSpace(method), strings.TrimSpace(layout)
	if method == "" {
		return pdf, layout
	}
	if layout != "" && layout != method {
		return nil, ""
	}
	return pdf, method
}

// Resolve only the IDs referenced in this batch. Preserve the original IDs
// so dispatch still enforces the caller's access checks.
func monkeyOCREnginesByID(db *gorm.DB, configs []entity.JSONMap) (map[string]string, error) {
	engines := make(map[string]string)
	for _, cfg := range configs {
		for _, raw := range cfg {
			if _, ref := monkeyOCRPDFReference(raw); common.IsUUID(ref) {
				engines[ref] = ""
			}
		}
	}
	// A single config can contain several parser nodes.
	for ids := range slices.Chunk(slices.Collect(maps.Keys(engines)), monkeyOCRBatchSize) {
		var rows []struct{ ID, Engine string }
		if err := db.Table("tenant_model AS m").
			Select("m.id, LOWER(p.provider_name) AS engine").
			Joins("JOIN tenant_model_provider AS p ON p.id = m.provider_id").
			Where("m.id IN ?", ids).
			Where("(m.model_type & ?) <> 0 AND LOWER(p.provider_name) IN ?", entity.ModelTypeOCR, []string{"monkeyocr", "monkeyocrv2"}).
			Find(&rows).Error; err != nil {
			return nil, err
		}
		for _, row := range rows {
			engines[row.ID] = row.Engine
		}
	}
	return engines, nil
}

func normalizeMonkeyOCRInParserConfig(cfg entity.JSONMap, engines map[string]string) bool {
	changed := false
	for _, raw := range cfg {
		pdf, ref := monkeyOCRPDFReference(raw)
		if ref == "" {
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
	hasModels := db.Migrator().HasTable("tenant_model") && db.Migrator().HasTable("tenant_model_provider") &&
		modelReferenceHasColumn(db, "tenant_model", "model_type")
	for _, table := range []string{"knowledgebase", "document"} {
		if !db.Migrator().HasTable(table) || !modelReferenceHasColumn(db, table, "parser_config") {
			continue
		}
		var rows []parserConfigRow
		query := db.Table(table).Select("id", "parser_config")
		err := progress.FindInBatches(query, table, &rows, monkeyOCRBatchSize, func(tx *gorm.DB, _ int) error {
			configs := make([]entity.JSONMap, len(rows))
			for i, row := range rows {
				configs[i], _ = dao.DecodeMigrationParserConfig(row.ParserConfig)
			}
			var engines map[string]string
			if hasModels {
				var err error
				engines, err = monkeyOCREnginesByID(tx, configs)
				if err != nil {
					return err
				}
			}
			return tx.Transaction(func(batch *gorm.DB) error {
				for i, cfg := range configs {
					if !normalizeMonkeyOCRInParserConfig(cfg, engines) {
						continue
					}
					if err := batch.Table(table).Where("id = ?", rows[i].ID).Update("parser_config", cfg).Error; err != nil {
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

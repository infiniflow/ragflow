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

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
)

func init() {
	register("Normalize UnlimitedOCR PDF parser configs", normalizeUnlimitedOCRParserConfigs)
}

const unlimitedOCREngine = "unlimited-ocr-2"

var unlimitedOCRNames = []string{unlimitedOCREngine, "unlimited-ocr", "unlimited_ocr"}

// Match only a model ID owned by the dataset tenant. Keep the reference
// unchanged so model access is still checked at dispatch.
func unlimitedOCRModelTenants(db *gorm.DB) (map[string]string, error) {
	if !db.Migrator().HasTable("tenant_model") || !db.Migrator().HasTable("tenant_model_provider") ||
		!modelReferenceHasColumn(db, "tenant_model", "model_type") {
		return nil, nil
	}
	var rows []struct{ ID, TenantID string }
	if err := db.Table("tenant_model AS m").Select("m.id, p.tenant_id").
		Joins("JOIN tenant_model_provider AS p ON p.id = m.provider_id").
		Where("(m.model_type & ?) <> 0 AND LOWER(p.provider_name) IN ?", entity.ModelTypeOCR, unlimitedOCRNames).
		Find(&rows).Error; err != nil {
		return nil, err
	}
	tenants := make(map[string]string, len(rows))
	for _, row := range rows {
		if common.IsUUID(row.ID) {
			tenants[row.ID] = row.TenantID
		}
	}
	return tenants, nil
}

func normalizeUnlimitedOCRInParserConfig(cfg entity.JSONMap, tenant string, tenants map[string]string) bool {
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
		if method == unlimitedOCREngine {
			continue
		}
		ref := method
		if method == "" || strings.EqualFold(method, "deepdoc") || slices.Contains(unlimitedOCRNames, strings.ToLower(method)) {
			ref = layout
		} else if layout != "" && layout != method {
			// Never choose between conflicting references.
			continue
		}
		if strings.Contains(ref, "@") {
			model, instance, provider, err := common.ParseCompositeModelName(ref)
			if err != nil || strings.TrimSpace(model) == "" || strings.TrimSpace(instance) == "" ||
				!slices.Contains(unlimitedOCRNames, strings.ToLower(provider)) {
				continue
			}
		} else if tenant == "" || tenants[ref] != tenant {
			continue
		}
		pdf["parse_method"], pdf["layout_recognizer"] = unlimitedOCREngine, ref
		changed = true
	}
	return changed
}

func normalizeUnlimitedOCRParserConfigs(ctx context.Context, db *gorm.DB) error {
	db = db.WithContext(ctx)
	if !db.Migrator().HasTable("knowledgebase") || !modelReferenceHasColumn(db, "knowledgebase", "tenant_id") {
		return nil
	}
	tenants, err := unlimitedOCRModelTenants(db)
	if err != nil {
		return err
	}
	for _, table := range []string{"knowledgebase", "document"} {
		if !db.Migrator().HasTable(table) || !modelReferenceHasColumn(db, table, "parser_config") {
			continue
		}
		query := db.Table(table).Select("id, tenant_id, parser_config")
		if table == "document" {
			query = query.Select("document.id, knowledgebase.tenant_id, document.parser_config").
				Joins("JOIN knowledgebase ON knowledgebase.id = document.kb_id")
		}
		var rows []struct {
			ID, TenantID string
			ParserConfig *string
		}
		err := query.FindInBatches(&rows, 200, func(tx *gorm.DB, _ int) error {
			return tx.Transaction(func(batch *gorm.DB) error {
				for _, row := range rows {
					cfg, ok := dao.DecodeMigrationParserConfig(row.ParserConfig)
					if !ok || !normalizeUnlimitedOCRInParserConfig(cfg, row.TenantID, tenants) {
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

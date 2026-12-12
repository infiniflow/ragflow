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

	"ragflow/internal/entity"

	"gorm.io/gorm"
)

func init() {
	register("Normalize Nace parser configs", normalizeNaceParserConfigs)
}

func isNaceProvider(provider string) bool {
	return strings.EqualFold(strings.TrimSpace(provider), "nace")
}

func isNaceComposite(value string) bool {
	provider := compositeProvider(value)
	return provider != "" && isNaceProvider(provider)
}

func isNaceModelID(modelID string, naceModelIDs map[string]struct{}) bool {
	modelID = strings.TrimSpace(modelID)
	if modelID == "" {
		return false
	}
	_, ok := naceModelIDs[modelID]
	return ok
}

func isNaceSelector(value string, naceModelIDs map[string]struct{}) bool {
	value = strings.TrimSpace(value)
	if value == "" {
		return false
	}
	if strings.Contains(value, "@") {
		return isNaceComposite(value)
	}
	return isNaceModelID(value, naceModelIDs)
}

func isPDFEnginePlaceholder(method string) bool {
	switch strings.ToLower(strings.TrimSpace(method)) {
	case "", "deepdoc", "plain_text", "plain text", "plaintext":
		return true
	}
	return false
}

// normalizeNacePDFSetup applies the unified contract to one PDF parser setup:
// parse_method names the Nace engine and layout_recognizer names the instance.
// It is idempotent because each rule writes a target state.
func normalizeNacePDFSetup(setup map[string]any, naceModelIDs map[string]struct{}) bool {
	method, _ := setup["parse_method"].(string)
	layout, _ := setup["layout_recognizer"].(string)
	method = strings.TrimSpace(method)
	layout = strings.TrimSpace(layout)
	changed := false

	// Rule 1: a composite Nace selector in parse_method becomes the engine
	// token plus an instance selector, preserving an existing layout value.
	if isNaceComposite(method) {
		setup["parse_method"] = "nace"
		if layout == "" {
			setup["layout_recognizer"] = method
		}
		changed = true
	}

	// Re-read after rule 1.
	method, _ = setup["parse_method"].(string)
	layout, _ = setup["layout_recognizer"].(string)
	method = strings.TrimSpace(method)
	layout = strings.TrimSpace(layout)

	// Rule 2: an already-normalized setup only needs a stray engine token in
	// layout_recognizer cleared.
	if strings.EqualFold(method, "nace") {
		if strings.EqualFold(layout, "nace") {
			setup["layout_recognizer"] = ""
			changed = true
		}
		return changed
	}

	// Rule 3: the Nace engine token itself was stored in layout_recognizer.
	if strings.EqualFold(layout, "nace") {
		setup["parse_method"] = "nace"
		setup["layout_recognizer"] = ""
		return true
	}

	// Rule 4: a Nace instance selector in layout_recognizer is authoritative
	// when parse_method still holds a placeholder or the legacy selector.
	if isNaceSelector(layout, naceModelIDs) {
		if isPDFEnginePlaceholder(method) || isNaceSelector(method, naceModelIDs) {
			setup["parse_method"] = "nace"
			changed = true
		}
		return changed
	}

	// Rule 5: a legacy Nace model reference in parse_method moves to the
	// instance field. Composite selectors were handled by rule 1.
	if isNaceModelID(method, naceModelIDs) {
		setup["parse_method"] = "nace"
		if layout == "" {
			setup["layout_recognizer"] = method
		}
		changed = true
	}
	return changed
}

func normalizeNaceInParserConfig(cfg entity.JSONMap, naceModelIDs map[string]struct{}) bool {
	changed := false
	for _, rawNode := range cfg {
		node, ok := rawNode.(map[string]any)
		if !ok {
			continue
		}
		rawPDF, ok := node["pdf"].(map[string]any)
		if !ok {
			continue
		}
		if normalizeNacePDFSetup(rawPDF, naceModelIDs) {
			changed = true
		}
	}
	return changed
}

func loadNaceOCRModelIDs(ctx context.Context, db *gorm.DB) (map[string]struct{}, error) {
	ids := make(map[string]struct{})
	if db == nil || !db.Migrator().HasTable("tenant_model") ||
		!db.Migrator().HasTable("tenant_model_provider") {
		return ids, nil
	}
	var modelIDs []string
	err := db.WithContext(ctx).Table("tenant_model AS m").
		Joins("JOIN tenant_model_provider AS p ON p.id = m.provider_id").
		Where("LOWER(TRIM(p.provider_name)) = ?", "nace").
		Where("(m.model_type & ?) <> 0", int(entity.ModelTypeOCR)).
		Pluck("m.id", &modelIDs).Error
	if err != nil {
		return nil, err
	}
	for _, id := range modelIDs {
		ids[id] = struct{}{}
	}
	return ids, nil
}

func normalizeNaceOneTable(ctx context.Context, db *gorm.DB, table string, naceModelIDs map[string]struct{}) error {
	if !db.Migrator().HasTable(table) {
		return nil
	}
	var rows []parserConfigRow
	return db.WithContext(ctx).Table(table).Select("id", "parser_config").
		FindInBatches(&rows, 200, func(tx *gorm.DB, _ int) error {
			for i := range rows {
				cfg, ok := normalizeRawParserConfig(rows[i].ParserConfig)
				if !ok {
					continue
				}
				if normalizeNaceInParserConfig(cfg, naceModelIDs) {
					if err := tx.Table(table).Where("id = ?", rows[i].ID).
						Update("parser_config", cfg).Error; err != nil {
						return err
					}
				}
			}
			return nil
		}).Error
}

// normalizeNaceParserConfigs rewrites stored PDF parser setups onto the
// unified parse_method/layout_recognizer contract for Nace.
func normalizeNaceParserConfigs(ctx context.Context, db *gorm.DB) error {
	naceModelIDs, err := loadNaceOCRModelIDs(ctx, db)
	if err != nil {
		return err
	}
	for _, table := range []string{"knowledgebase", "document"} {
		if err := normalizeNaceOneTable(ctx, db, table, naceModelIDs); err != nil {
			return err
		}
	}
	return nil
}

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
	register("Normalize Unlimited-OCR-2 parser configs", normalizeUnlimitedOCRParserConfigs)
}

// unlimitedOCREngineToken is the canonical parse_method token for the
// Unlimited-OCR-2 engine. A selector value names the concrete instance in
// layout_recognizer instead.
const unlimitedOCREngineToken = "unlimited-ocr-2"

// isUnlimitedOCRProvider reports whether a selector segment names the
// Unlimited-OCR-2 engine. Both provider spellings and the engine token itself
// are accepted because legacy configurations used one field for either role.
func isUnlimitedOCRProvider(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "unlimited-ocr-2", "unlimited-ocr", "unlimited_ocr":
		return true
	}
	return false
}

// normalizeUnlimitedOCRPDFSetup applies the unified contract to one PDF parser
// setup. It is idempotent: every rule writes an absolute target state, so a
// second run compares equal and issues no update.
func normalizeUnlimitedOCRPDFSetup(setup map[string]any) bool {
	method, _ := setup["parse_method"].(string)
	layout, _ := setup["layout_recognizer"].(string)
	method = strings.TrimSpace(method)
	layout = strings.TrimSpace(layout)
	changed := false

	// Rule 1: a legacy composite selector in parse_method is split into the
	// engine token plus the selector in layout_recognizer.
	if provider := compositeProvider(method); provider != "" && isUnlimitedOCRProvider(provider) {
		setup["parse_method"] = unlimitedOCREngineToken
		if layout == "" {
			setup["layout_recognizer"] = method
		}
		changed = true
	} else if isUnlimitedOCRProvider(method) && method != unlimitedOCREngineToken {
		// Canonicalize an alternate engine spelling without touching the
		// instance selector already stored in layout_recognizer.
		setup["parse_method"] = unlimitedOCREngineToken
		changed = true
	}

	// Re-read after rule 1.
	method, _ = setup["parse_method"].(string)
	layout, _ = setup["layout_recognizer"].(string)
	method = strings.TrimSpace(method)
	layout = strings.TrimSpace(layout)

	// Rule 2: a bare engine token left in layout_recognizer moves to
	// parse_method; it does not name an instance.
	if isUnlimitedOCRProvider(layout) {
		setup["parse_method"] = unlimitedOCREngineToken
		setup["layout_recognizer"] = ""
		changed = true
	} else if provider := compositeProvider(layout); provider != "" && isUnlimitedOCRProvider(provider) {
		// Rule 3: a composite selector in layout_recognizer already names the
		// instance; only the engine token needs to be made explicit.
		setup["parse_method"] = unlimitedOCREngineToken
		changed = true
	}
	return changed
}

// normalizeUnlimitedOCRInParserConfig walks every parser node's PDF setup in
// one parser_config value.
func normalizeUnlimitedOCRInParserConfig(cfg entity.JSONMap) bool {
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
		if normalizeUnlimitedOCRPDFSetup(rawPDF) {
			changed = true
		}
	}
	return changed
}

func normalizeUnlimitedOCROneTable(ctx context.Context, db *gorm.DB, table string) error {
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
				if normalizeUnlimitedOCRInParserConfig(cfg) {
					if err := tx.Table(table).Where("id = ?", rows[i].ID).
						Update("parser_config", cfg).Error; err != nil {
						return err
					}
				}
			}
			return nil
		}).Error
}

// normalizeUnlimitedOCRParserConfigs rewrites stored PDF parser setups selected
// through the legacy single Unlimited-OCR-2 selector onto parse_method (engine)
// plus layout_recognizer (instance).
func normalizeUnlimitedOCRParserConfigs(ctx context.Context, db *gorm.DB) error {
	for _, table := range []string{"knowledgebase", "document"} {
		if err := normalizeUnlimitedOCROneTable(ctx, db, table); err != nil {
			return err
		}
	}
	return nil
}

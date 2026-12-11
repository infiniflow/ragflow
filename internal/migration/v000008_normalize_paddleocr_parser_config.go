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

	"ragflow/internal/entity"
)

func init() {
	register("Normalize PaddleOCR parser configs", normalizePaddleOCRParserConfigs)
}

// isPaddleOCRProvider reports whether a composite selector's provider segment
// names a PaddleOCR engine. Only the last "@" segment decides, so an instance
// named "paddleocr-prod" on another provider is not mistaken for PaddleOCR.
func isPaddleOCRProvider(provider string) bool {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "paddleocr", "paddleocr.local":
		return true
	}
	return false
}

// normalizePaddleOCRPDFSetup applies the unified contract to one PDF parser
// setup: parse_method names the engine and layout_recognizer names the
// instance/model. It is idempotent because every rule writes a target state.
func normalizePaddleOCRPDFSetup(setup map[string]any) bool {
	method, _ := setup["parse_method"].(string)
	layout, _ := setup["layout_recognizer"].(string)
	method = strings.TrimSpace(method)
	layout = strings.TrimSpace(layout)
	changed := false

	// Rule 1: a legacy composite PaddleOCR selector in parse_method becomes
	// the paddleocr engine token plus the selector in layout_recognizer. The
	// 000004 migration moved a pseudo-deepdoc placeholder selector here; this
	// step finishes the split for PaddleOCR.
	if provider := compositeProvider(method); provider != "" && isPaddleOCRProvider(provider) {
		if layout == "" {
			setup["layout_recognizer"] = method
		}
		setup["parse_method"] = "paddleocr"
		changed = true
	}

	// Re-read after rule 1.
	method, _ = setup["parse_method"].(string)
	layout, _ = setup["layout_recognizer"].(string)
	method = strings.TrimSpace(method)
	layout = strings.TrimSpace(layout)

	// Rule 2: a composite PaddleOCR selector in layout_recognizer names both
	// the engine and its instance. Fill an unset engine or the old pseudo-
	// deepdoc placeholder without overriding an explicit different engine.
	if provider := compositeProvider(layout); provider != "" && isPaddleOCRProvider(provider) {
		if method == "" || strings.EqualFold(method, "deepdoc") {
			setup["parse_method"] = "paddleocr"
			changed = true
		}
	}
	return changed
}

// normalizePaddleOCRInParserConfig walks every parser node's PDF setup in one
// parser_config value.
func normalizePaddleOCRInParserConfig(cfg entity.JSONMap) bool {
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
		if normalizePaddleOCRPDFSetup(rawPDF) {
			changed = true
		}
	}
	return changed
}

func normalizePaddleOCROneTable(ctx context.Context, db *gorm.DB, table string) error {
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
				if normalizePaddleOCRInParserConfig(cfg) {
					if err := tx.Table(table).Where("id = ?", rows[i].ID).
						Update("parser_config", cfg).Error; err != nil {
						return err
					}
				}
			}
			return nil
		}).Error
}

// normalizePaddleOCRParserConfigs rewrites stored PDF parser setups that still
// select PaddleOCR through a single composite selector onto the unified
// parse_method/layout_recognizer contract.
func normalizePaddleOCRParserConfigs(ctx context.Context, db *gorm.DB) error {
	for _, table := range []string{"knowledgebase", "document"} {
		if err := normalizePaddleOCROneTable(ctx, db, table); err != nil {
			return err
		}
	}
	return nil
}

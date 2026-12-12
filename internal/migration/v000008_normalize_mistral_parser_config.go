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
	"ragflow/internal/entity/models"

	"gorm.io/gorm"
)

func init() {
	register("Normalize Mistral OCR parser configs", normalizeMistralParserConfigs)
}

// isMistralEngineToken reports whether value names the Mistral OCR engine
// rather than an instance selector.
func isMistralEngineToken(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "mistral", "mistral ocr", "mistral_ocr", "mistral-ocr":
		return true
	}
	return false
}

// isMistralOCRSelector reports whether value is a Mistral OCR model reference.
// Bare tenant model ids carry no provider spelling and are left untouched.
func isMistralOCRSelector(value string) bool {
	value = strings.TrimSpace(value)
	if !strings.Contains(value, "@") {
		return false
	}
	return models.IsMistralOCRModelReference(value)
}

// normalizeMistralPDFSetup moves a stored Mistral OCR selector onto the
// unified contract: parse_method names the engine and layout_recognizer keeps
// the instance. It is idempotent.
func normalizeMistralPDFSetup(setup map[string]any) bool {
	method, _ := setup["parse_method"].(string)
	layout, _ := setup["layout_recognizer"].(string)
	method = strings.TrimSpace(method)
	layout = strings.TrimSpace(layout)

	if isMistralEngineToken(method) {
		if method != "mistral" {
			setup["parse_method"] = "mistral"
			return true
		}
		return false
	}
	// A legacy model in parse_method takes priority over layout_recognizer.
	if isMistralOCRSelector(method) {
		setup["parse_method"] = "mistral"
		setup["layout_recognizer"] = method
		return true
	}
	if (method == "" || strings.EqualFold(method, "deepdoc")) && isMistralOCRSelector(layout) {
		setup["parse_method"] = "mistral"
		return true
	}
	return false
}

func normalizeMistralInParserConfig(cfg entity.JSONMap) bool {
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
		if normalizeMistralPDFSetup(rawPDF) {
			changed = true
		}
	}
	return changed
}

func normalizeMistralOneTable(ctx context.Context, db *gorm.DB, table string) error {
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
				if normalizeMistralInParserConfig(cfg) {
					if err := tx.Table(table).Where("id = ?", rows[i].ID).
						Update("parser_config", cfg).Error; err != nil {
						return err
					}
				}
			}
			return nil
		}).Error
}

// normalizeMistralParserConfigs rewrites stored PDF parser setups so Mistral
// OCR selectors use parse_method for the engine and layout_recognizer for the
// instance. Databases already past 000004 need this separate step because
// that migration did not promote Mistral selectors to an engine token.
func normalizeMistralParserConfigs(ctx context.Context, db *gorm.DB) error {
	for _, table := range []string{"knowledgebase", "document"} {
		if err := normalizeMistralOneTable(ctx, db, table); err != nil {
			return err
		}
	}
	return nil
}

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
	"ragflow/internal/migration/progress"

	"gorm.io/gorm"
)

func init() {
	register("Normalize XiaomiOCR PDF parser configs", normalizeXiaomiOCRParserConfigs)
}

func normalizeXiaomiOCRPDFSetup(setup map[string]any) bool {
	const engine = "xiaomiocr"
	rawMethod := setup["parse_method"]
	method, ok := rawMethod.(string)
	if rawMethod != nil && !ok {
		return false
	}
	layout, _ := setup["layout_recognizer"].(string)
	method = strings.TrimSpace(method)
	layout = strings.TrimSpace(layout)

	switch {
	case strings.EqualFold(compositeProvider(method), engine):
		setup["parse_method"] = engine
		setup["layout_recognizer"] = method
	case (method == "" || strings.EqualFold(method, "deepdoc")) &&
		strings.EqualFold(compositeProvider(layout), engine):
		setup["parse_method"] = engine
	default:
		return false
	}
	return true
}

func normalizeXiaomiOCRInParserConfig(cfg entity.JSONMap) bool {
	changed := false
	for _, rawNode := range cfg {
		node, _ := rawNode.(map[string]any)
		setup, _ := node["pdf"].(map[string]any)
		if normalizeXiaomiOCRPDFSetup(setup) {
			changed = true
		}
	}
	return changed
}

func normalizeXiaomiOCRParserConfigs(ctx context.Context, db *gorm.DB) error {
	db = db.WithContext(ctx)
	for _, table := range []string{"knowledgebase", "document"} {
		if !db.Migrator().HasTable(table) {
			continue
		}
		var rows []parserConfigRow
		query := db.Table(table).Select("id", "parser_config")
		err := progress.FindInBatches(query, table, &rows, 200, func(tx *gorm.DB, _ int) error {
			for _, row := range rows {
				cfg, ok := normalizeRawParserConfig(row.ParserConfig)
				if !ok || !normalizeXiaomiOCRInParserConfig(cfg) {
					continue
				}
				if err := tx.Table(table).Where("id = ?", row.ID).Update("parser_config", cfg).Error; err != nil {
					return err
				}
			}
			return nil
		}).Error
		if err != nil {
			return err
		}
	}
	return nil
}

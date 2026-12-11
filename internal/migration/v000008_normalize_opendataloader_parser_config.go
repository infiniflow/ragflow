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
	register("Normalize OpenDataLoader parser configs", normalizeOpenDataLoaderParserConfigs)
}

// isOpenDataLoaderProvider reports whether a composite selector's provider
// segment names OpenDataLoader. Only the last "@" segment decides, so an
// instance named "opendataloader-prod" on another provider is not mistaken for
// the engine.
func isOpenDataLoaderProvider(provider string) bool {
	return strings.EqualFold(strings.TrimSpace(provider), "opendataloader")
}

// normalizeOpenDataLoaderPDFSetup rewrites one PDF setup onto the unified
// parse_method/layout_recognizer contract: OpenDataLoader is the engine token
// and the selected model reference is the instance in layout_recognizer. It is
// idempotent and preserves an existing instance.
func normalizeOpenDataLoaderPDFSetup(setup map[string]any) bool {
	method, _ := setup["parse_method"].(string)
	layout, _ := setup["layout_recognizer"].(string)
	method = strings.TrimSpace(method)
	layout = strings.TrimSpace(layout)
	changed := false

	// A legacy composite selector in parse_method still names the engine
	// implicitly. Move the engine token in and keep the selector as the
	// instance reference.
	if isOpenDataLoaderProvider(compositeProvider(method)) {
		if layout == "" {
			layout = method
			setup["layout_recognizer"] = layout
		}
		method = "opendataloader"
		setup["parse_method"] = method
		changed = true
	}

	// A bare engine token left in layout_recognizer is not an instance.
	if strings.EqualFold(layout, "opendataloader") {
		setup["parse_method"] = "opendataloader"
		setup["layout_recognizer"] = ""
		return true
	}

	// A composite OpenDataLoader selector in layout_recognizer is the
	// instance. The engine must be explicit; the common legacy placeholder is
	// deepdoc.
	if isOpenDataLoaderProvider(compositeProvider(layout)) {
		if method == "" || strings.EqualFold(method, "deepdoc") {
			setup["parse_method"] = "opendataloader"
			changed = true
		}
	}
	return changed
}

// normalizeOpenDataLoaderInParserConfig walks every parser node's PDF setup in
// one parser_config value.
func normalizeOpenDataLoaderInParserConfig(cfg entity.JSONMap) bool {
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
		if normalizeOpenDataLoaderPDFSetup(rawPDF) {
			changed = true
		}
	}
	return changed
}

func normalizeOpenDataLoaderOneTable(ctx context.Context, db *gorm.DB, table string) error {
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
				if normalizeOpenDataLoaderInParserConfig(cfg) {
					if err := tx.Table(table).Where("id = ?", rows[i].ID).
						Update("parser_config", cfg).Error; err != nil {
						return err
					}
				}
			}
			return nil
		}).Error
}

// normalizeOpenDataLoaderParserConfigs rewrites stored OpenDataLoader PDF
// parser setups to the unified parse_method/layout_recognizer contract. A
// second run changes nothing.
func normalizeOpenDataLoaderParserConfigs(ctx context.Context, db *gorm.DB) error {
	for _, table := range []string{"knowledgebase", "document"} {
		if err := normalizeOpenDataLoaderOneTable(ctx, db, table); err != nil {
			return err
		}
	}
	return nil
}

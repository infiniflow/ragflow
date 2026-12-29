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
	"reflect"

	"gorm.io/gorm"

	"ragflow/internal/common"
	"ragflow/internal/entity"
	"ragflow/internal/migration/progress"
)

func init() {
	register("Normalize image parser configs", normalizeImageParserConfigs)
}

// normalizeImageInParserConfig walks every parser node's image setup in one
// parser_config value and normalizes it with the shared contract. A setup that
// fails normalization (a wrong-typed legacy field) is skipped: stored data is
// preserved and the parser boundary reports the error explicitly at run time.
func normalizeImageInParserConfig(cfg entity.JSONMap) bool {
	changed := false
	for _, rawNode := range cfg {
		node, ok := rawNode.(map[string]any)
		if !ok {
			continue
		}
		rawImage, ok := node["image"].(map[string]any)
		if !ok {
			continue
		}
		normalized, err := common.NormalizeImageSetup(rawImage)
		if err != nil {
			continue
		}
		if reflect.DeepEqual(rawImage, normalized) {
			continue
		}
		node["image"] = normalized
		changed = true
	}
	return changed
}

func normalizeImageOneTable(ctx context.Context, db *gorm.DB, table string) error {
	if !db.Migrator().HasTable(table) {
		return nil
	}
	var rows []parserConfigRow
	query := db.WithContext(ctx).Table(table).Select("id", "parser_config")
	return progress.FindInBatches(query, table, &rows, 200, func(tx *gorm.DB, _ int) error {
		for i := range rows {
			cfg, ok := normalizeRawParserConfig(rows[i].ParserConfig)
			if !ok {
				continue
			}
			if normalizeImageInParserConfig(cfg) {
				if err := tx.Table(table).Where("id = ?", rows[i].ID).Update("parser_config", cfg).Error; err != nil {
					return err
				}
			}
		}
		return nil
	}).Error
}

// normalizeImageParserConfigs rewrites stored image parser setups to the
// unified contract. It is idempotent: a normalized setup compares equal and
// produces no change, so a second run issues no updates.
func normalizeImageParserConfigs(ctx context.Context, db *gorm.DB) error {
	for _, table := range []string{"knowledgebase", "document"} {
		if err := normalizeImageOneTable(ctx, db, table); err != nil {
			return err
		}
	}
	return nil
}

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
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"gorm.io/gorm"

	"ragflow/internal/common"
)

func init() {
	register("Repair JSON model references with invalid backup IDs", repairJSONModelBackupIDs)
}

func repairJSONModelBackupIDs(ctx context.Context, db *gorm.DB) error {
	db = db.WithContext(ctx)
	lookup, ready, err := loadModelReferenceLookup(db)
	if err != nil {
		return fmt.Errorf("load tenant model references: %w", err)
	}
	if !ready {
		return nil
	}

	var stats modelReferenceMigrationStats
	for _, column := range modelReferenceJSONColumns {
		if !db.Migrator().HasTable(column.table) || !modelReferenceHasColumn(db, column.table, column.column) {
			continue
		}
		if err := migrateJSONModelBackupIDs(db, lookup, column, &stats); err != nil {
			return fmt.Errorf("migrate %s.%s: %w", column.table, column.column, err)
		}
	}
	common.Info(fmt.Sprintf(
		"Repaired JSON model references with invalid backups: references=%d exact_matches=%d updated=%d unresolved=%d ambiguous=%d invalid_format=%d invalid_json=%d",
		stats.References, stats.ResolvedByMatch, stats.Updated, stats.Unresolved, stats.Ambiguous, stats.InvalidFormat, stats.InvalidJSON,
	))
	return nil
}

func migrateJSONModelBackupIDs(db *gorm.DB, lookup *modelReferenceLookup, column modelReferenceJSONColumn, stats *modelReferenceMigrationStats) error {
	query := db.Table(column.table).
		Select(fmt.Sprintf("id, `%s` AS value", column.column)).
		Where(fmt.Sprintf("`%s` IS NOT NULL AND `%s` LIKE ?", column.column, column.column), "%#%").Order("id")
	var rows []modelReferenceRow
	return query.FindInBatches(&rows, 200, func(_ *gorm.DB, _ int) error {
		return db.Transaction(func(tx *gorm.DB) error {
			for _, row := range rows {
				if !row.Value.Valid || !strings.Contains(row.Value.String, "#") {
					continue
				}
				var decoded any
				decoder := json.NewDecoder(bytes.NewReader([]byte(row.Value.String)))
				decoder.UseNumber()
				if err := decoder.Decode(&decoded); err != nil {
					stats.InvalidJSON++
					continue
				}
				var trailing any
				if err := decoder.Decode(&trailing); err != io.EOF {
					stats.InvalidJSON++
					continue
				}
				if !repairInvalidJSONModelBackups(decoded, lookup, stats) {
					continue
				}
				encoded, err := json.Marshal(decoded)
				if err != nil {
					return fmt.Errorf("encode JSON: %w", err)
				}
				if err := tx.Table(column.table).Where("id = ?", row.ID).Update(column.column, string(encoded)).Error; err != nil {
					return err
				}
				stats.Updated++
			}
			return nil
		})
	}).Error
}

func repairInvalidJSONModelBackups(value any, lookup *modelReferenceLookup, stats *modelReferenceMigrationStats) bool {
	switch typed := value.(type) {
	case map[string]any:
		changed := false
		for key, raw := range typed {
			backupKey, isModelRef := modelReferenceBackupFields[key]
			if isModelRef {
				legacy, ok := raw.(string)
				if !ok || backupKey == "" || !strings.Contains(legacy, "#") {
					continue
				}
				backupValue, backupExists := typed[backupKey]
				if !backupExists || backupValue == nil {
					continue
				}
				if _, ok := backupValue.(string); ok {
					continue
				}
				id, resolved := lookup.resolve(legacy, "", stats)
				if resolved {
					typed[key] = id
					typed[backupKey] = id
					changed = true
				}
				continue
			}
			if repairInvalidJSONModelBackups(raw, lookup, stats) {
				changed = true
			}
		}
		return changed
	case []any:
		changed := false
		for i := range typed {
			if repairInvalidJSONModelBackups(typed[i], lookup, stats) {
				changed = true
			}
		}
		return changed
	default:
		return false
	}
}

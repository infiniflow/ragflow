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

	"ragflow/internal/migration/progress"
)

func init() {
	register("Normalize evaluation model references", normalizeEvaluationModelReferences)
}

var evaluationModelReferenceJSONColumns = []string{"config_snapshot", "execution_config"}

func normalizeEvaluationModelReferences(ctx context.Context, db *gorm.DB) error {
	db = db.WithContext(ctx)
	if !db.Migrator().HasTable("evaluation_runs") || !db.Migrator().HasTable("evaluation_collections") ||
		!modelReferenceHasColumn(db, "evaluation_runs", "collection_id") ||
		!modelReferenceHasColumn(db, "evaluation_collections", "tenant_id") {
		return nil
	}

	lookup, ready, err := loadModelReferenceLookup(db)
	if err != nil || !ready {
		return err
	}
	var stats modelReferenceMigrationStats
	for _, column := range evaluationModelReferenceJSONColumns {
		if !modelReferenceHasColumn(db, "evaluation_runs", column) {
			continue
		}
		if err := normalizeEvaluationModelReferenceColumn(db, lookup, column, &stats); err != nil {
			return fmt.Errorf("migrate evaluation_runs.%s: %w", column, err)
		}
	}
	return nil
}

func normalizeEvaluationModelReferenceColumn(db *gorm.DB, lookup *modelReferenceLookup, column string, stats *modelReferenceMigrationStats) error {
	jsonExpr := fmt.Sprintf("`evaluation_runs`.`%s`", column)
	if db.Dialector.Name() == "sqlite" {
		jsonExpr = "CAST(" + jsonExpr + " AS TEXT)"
	}
	query := db.Table("evaluation_runs").
		Select(fmt.Sprintf("evaluation_runs.id AS id, `evaluation_runs`.`%s` AS value, evaluation_collections.tenant_id AS tenant_id", column)).
		Joins("JOIN evaluation_collections ON evaluation_collections.id = evaluation_runs.collection_id").
		Where(jsonExpr+" IS NOT NULL AND ("+jsonExpr+" LIKE ? OR "+jsonExpr+" LIKE ?)", "%@%", "%#%").
		Order("evaluation_runs.id")
	var rows []modelReferenceRow
	return progress.FindInBatches(query, "evaluation_runs", &rows, modelReferenceBatchSize, func(_ *gorm.DB, _ int) error {
		changes := make([]modelReferenceChange, 0, len(rows))
		for _, row := range rows {
			if !row.Value.Valid || !strings.ContainsAny(row.Value.String, "@#") {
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
			changed, err := normalizeModelReferencesInJSON(db, "evaluation_runs", decoded, lookup, row.TenantID, stats)
			if err != nil {
				return fmt.Errorf("resolve model references: %w", err)
			}
			if !changed {
				continue
			}
			encoded, err := json.Marshal(decoded)
			if err != nil {
				return fmt.Errorf("encode JSON: %w", err)
			}
			changes = append(changes, modelReferenceChange{ID: row.ID, Values: map[string]any{column: string(encoded)}})
		}
		return stats.updateRows(db, "evaluation_runs", changes)
	}).Error
}

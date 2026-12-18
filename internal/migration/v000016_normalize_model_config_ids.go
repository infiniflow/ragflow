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
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"gorm.io/gorm"

	"ragflow/internal/common"
)

func init() {
	register("Normalize legacy model configuration IDs", normalizeLegacyModelConfigIDs)
}

type modelReferenceKey struct {
	modelName, instanceName, providerName string
	tenantID, userID                      string
}

type modelReferenceLookup struct {
	ids          map[string]struct{}
	byKey        map[modelReferenceKey][]string
	superuserIDs map[string]struct{}
}

type modelReferenceMigrationStats struct {
	References       int
	ResolvedByBackup int
	ResolvedByMatch  int
	Unresolved       int
	Ambiguous        int
	InvalidFormat    int
	InvalidJSON      int
	Updated          int
}

type modelReferenceColumn struct {
	table, valueColumn, backupColumn string
}

type modelReferenceJSONColumn struct {
	table, column string
}

type modelReferenceRow struct {
	ID     string         `gorm:"column:id;primaryKey"`
	Value  sql.NullString `gorm:"column:value"`
	Backup sql.NullString `gorm:"column:backup"`
}

var modelReferenceColumns = []modelReferenceColumn{
	{"tenant", "llm_id", "tenant_llm_id"},
	{"tenant", "embd_id", "tenant_embd_id"},
	{"tenant", "asr_id", "tenant_asr_id"},
	{"tenant", "img2txt_id", "tenant_img2txt_id"},
	{"tenant", "rerank_id", "tenant_rerank_id"},
	{"tenant", "tts_id", "tenant_tts_id"},
	{"tenant", "ocr_id", "tenant_ocr_id"},
	{"tenant", "decision_id", "tenant_decision_id"},
	{"tenant", "scoring_id", "tenant_scoring_id"},
	{"user_tenant", "llm_id", "tenant_llm_id"},
	{"user_tenant", "embd_id", "tenant_embd_id"},
	{"user_tenant", "asr_id", "tenant_asr_id"},
	{"user_tenant", "img2txt_id", "tenant_img2txt_id"},
	{"user_tenant", "rerank_id", "tenant_rerank_id"},
	{"user_tenant", "tts_id", "tenant_tts_id"},
	{"user_tenant", "ocr_id", "tenant_ocr_id"},
	{"user_tenant", "decision_id", "tenant_decision_id"},
	{"user_tenant", "scoring_id", "tenant_scoring_id"},
	{"knowledgebase", "embd_id", "tenant_embd_id"},
	{"dialog", "llm_id", "tenant_llm_id"},
	{"dialog", "rerank_id", "tenant_rerank_id"},
	{"dialog", "decision_id", "tenant_decision_id"},
	{"memory", "embd_id", "tenant_embd_id"},
	{"memory", "llm_id", "tenant_llm_id"},
	{"skill_search_configs", "rerank_id", "tenant_rerank_id"},
}

var modelReferenceJSONColumns = []modelReferenceJSONColumn{
	{"knowledgebase", "parser_config"},
	{"document", "parser_config"},
	{"search", "search_config"},
	{"compilation_template", "config"},
	{"user_canvas", "dsl"},
	{"canvas_template", "dsl"},
	{"user_canvas_version", "dsl"},
	{"api_4_conversation", "dsl"},
	{"connector", "config"},
}

var modelReferenceBackupFields = map[string]string{
	"llm_id":           "tenant_llm_id",
	"embd_id":          "tenant_embd_id",
	"embedding_model":  "tenant_embd_id",
	"embed_id":         "",
	"layout_recognize": "",
	"parse_method":     "",
	"chat_id":          "",
	"rerank_id":        "tenant_rerank_id",
	"asr_id":           "tenant_asr_id",
	"img2txt_id":       "tenant_img2txt_id",
	"tts_id":           "tenant_tts_id",
	"ocr_id":           "tenant_ocr_id",
	"decision_id":      "tenant_decision_id",
	"scoring_id":       "tenant_scoring_id",
}

func normalizeLegacyModelConfigIDs(ctx context.Context, db *gorm.DB) error {
	db = db.WithContext(ctx)
	lookup, ready, err := loadModelReferenceLookup(db)
	if err != nil {
		return fmt.Errorf("load tenant model references: %w", err)
	}
	if !ready {
		return nil
	}

	var stats modelReferenceMigrationStats
	for _, column := range modelReferenceColumns {
		if !db.Migrator().HasTable(column.table) ||
			!modelReferenceHasColumn(db, column.table, column.valueColumn) {
			continue
		}
		hasBackup := modelReferenceHasColumn(db, column.table, column.backupColumn)
		if err := migrateModelReferenceColumn(db, lookup, column, hasBackup, &stats); err != nil {
			return fmt.Errorf("migrate %s.%s: %w", column.table, column.valueColumn, err)
		}
	}
	for _, column := range modelReferenceJSONColumns {
		if !db.Migrator().HasTable(column.table) || !modelReferenceHasColumn(db, column.table, column.column) {
			continue
		}
		if err := migrateModelReferenceJSONColumn(db, lookup, column, &stats); err != nil {
			return fmt.Errorf("migrate %s.%s: %w", column.table, column.column, err)
		}
	}

	common.Info(fmt.Sprintf(
		"Normalized legacy model references: references=%d backup_matches=%d exact_matches=%d updated=%d unresolved=%d ambiguous=%d invalid_format=%d invalid_json=%d",
		stats.References, stats.ResolvedByBackup, stats.ResolvedByMatch, stats.Updated,
		stats.Unresolved, stats.Ambiguous, stats.InvalidFormat, stats.InvalidJSON,
	))
	return nil
}

func modelReferenceHasColumn(db *gorm.DB, table, column string) bool {
	return db.Table(table).Migrator().HasColumn(&struct{}{}, column)
}

func loadModelReferenceLookup(db *gorm.DB) (*modelReferenceLookup, bool, error) {
	for _, table := range []string{"tenant_model", "tenant_model_provider", "tenant_model_instance"} {
		if !db.Migrator().HasTable(table) {
			return nil, false, nil
		}
	}
	for _, column := range []struct{ table, name string }{
		{"tenant_model", "id"}, {"tenant_model", "model_name"}, {"tenant_model", "instance_id"}, {"tenant_model", "provider_id"},
		{"tenant_model_instance", "id"}, {"tenant_model_instance", "instance_name"}, {"tenant_model_instance", "provider_id"},
		{"tenant_model_provider", "id"}, {"tenant_model_provider", "provider_name"}, {"tenant_model_provider", "tenant_id"}, {"tenant_model_provider", "user_id"},
	} {
		if !modelReferenceHasColumn(db, column.table, column.name) {
			return nil, false, nil
		}
	}

	var modelIDs []struct {
		ID string `gorm:"column:id"`
	}
	if err := db.Table("tenant_model").Select("id").Find(&modelIDs).Error; err != nil {
		return nil, false, err
	}
	lookup := &modelReferenceLookup{
		ids:          make(map[string]struct{}, len(modelIDs)),
		byKey:        make(map[modelReferenceKey][]string),
		superuserIDs: make(map[string]struct{}),
	}
	for _, model := range modelIDs {
		if common.IsUUID(model.ID) {
			lookup.ids[model.ID] = struct{}{}
		}
	}
	if db.Migrator().HasTable("user") &&
		modelReferenceHasColumn(db, "user", "id") && modelReferenceHasColumn(db, "user", "is_superuser") {
		var superuserIDs []string
		if err := db.Table("user").Where("is_superuser = ?", true).Pluck("id", &superuserIDs).Error; err != nil {
			return nil, false, fmt.Errorf("load superuser IDs: %w", err)
		}
		for _, id := range superuserIDs {
			lookup.superuserIDs[id] = struct{}{}
		}
	}

	var rows []struct {
		ID           string `gorm:"column:id"`
		ModelName    string `gorm:"column:model_name"`
		InstanceName string `gorm:"column:instance_name"`
		ProviderName string `gorm:"column:provider_name"`
		TenantID     string `gorm:"column:tenant_id"`
		UserID       string `gorm:"column:user_id"`
	}
	err := db.Table("tenant_model AS m").
		Select("m.id AS id, m.model_name AS model_name, i.instance_name AS instance_name, p.provider_name AS provider_name, p.tenant_id AS tenant_id, p.user_id AS user_id").
		Joins("JOIN tenant_model_instance AS i ON i.id = m.instance_id AND i.provider_id = m.provider_id").
		Joins("JOIN tenant_model_provider AS p ON p.id = m.provider_id").
		Find(&rows).Error
	if err != nil {
		return nil, false, err
	}

	for _, row := range rows {
		if !common.IsUUID(row.ID) {
			continue
		}
		key := modelReferenceKey{row.ModelName, row.InstanceName, row.ProviderName, row.TenantID, row.UserID}
		lookup.byKey[key] = append(lookup.byKey[key], row.ID)
	}
	return lookup, true, nil
}

func (lookup *modelReferenceLookup) resolve(value, backup string, stats *modelReferenceMigrationStats) (string, bool) {
	if !strings.Contains(value, "#") {
		return "", false
	}
	stats.References++
	if _, exists := lookup.ids[backup]; exists && common.IsUUID(backup) {
		stats.ResolvedByBackup++
		return backup, true
	}
	key, ok := parseLegacyModelReference(value)
	if !ok {
		stats.InvalidFormat++
		return "", false
	}
	var matches []string
	if _, isSuperuser := lookup.superuserIDs[key.tenantID]; isSuperuser {
		// Superuser providers are system-scoped after their scope migration.
		// Prefer that scope, while allowing the original scope if this migration
		// runs before the provider cleanup in the same startup.
		scopedKey := key
		key.tenantID = ""
		key.userID = ""
		matches = lookup.byKey[key]
		if len(matches) == 0 {
			matches = lookup.byKey[scopedKey]
		}
	} else {
		matches = lookup.byKey[key]
	}
	switch len(matches) {
	case 0:
		stats.Unresolved++
		return "", false
	case 1:
		stats.ResolvedByMatch++
		return matches[0], true
	default:
		stats.Ambiguous++
		return "", false
	}
}

func parseLegacyModelReference(value string) (modelReferenceKey, bool) {
	if strings.Count(value, "#") != 1 {
		return modelReferenceKey{}, false
	}
	separator := strings.LastIndexByte(value, '#')
	modelRef, tenantID := value[:separator], value[separator+1:]
	if !common.IsUUID(tenantID) {
		return modelReferenceKey{}, false
	}
	parts := strings.Split(modelRef, "@")
	if len(parts) < 2 {
		return modelReferenceKey{}, false
	}
	modelName, instanceName, providerName, err := common.ParseCompositeModelName(modelRef)
	if err != nil || modelName == "" || instanceName == "" || providerName == "" {
		return modelReferenceKey{}, false
	}
	return modelReferenceKey{
		modelName: modelName, instanceName: instanceName, providerName: providerName,
		tenantID: tenantID, userID: tenantID,
	}, true
}

func migrateModelReferenceColumn(db *gorm.DB, lookup *modelReferenceLookup, column modelReferenceColumn, hasBackup bool, stats *modelReferenceMigrationStats) error {
	selectColumns := fmt.Sprintf("id, `%s` AS value", column.valueColumn)
	if hasBackup {
		selectColumns += fmt.Sprintf(", `%s` AS backup", column.backupColumn)
	}
	query := db.Table(column.table).
		Select(selectColumns).
		Where(fmt.Sprintf("`%s` LIKE ?", column.valueColumn), "%#%").Order("id")
	var rows []modelReferenceRow
	return query.FindInBatches(&rows, 200, func(_ *gorm.DB, _ int) error {
		return db.Transaction(func(tx *gorm.DB) error {
			for _, row := range rows {
				if !row.Value.Valid {
					continue
				}
				backup := ""
				if row.Backup.Valid {
					backup = row.Backup.String
				}
				id, resolved := lookup.resolve(row.Value.String, backup, stats)
				if !resolved {
					continue
				}
				updates := map[string]any{column.valueColumn: id}
				if hasBackup && backup != id {
					updates[column.backupColumn] = id
				}
				if err := tx.Table(column.table).Where("id = ?", row.ID).Updates(updates).Error; err != nil {
					return err
				}
				stats.Updated++
			}
			return nil
		})
	}).Error
}

func migrateModelReferenceJSONColumn(db *gorm.DB, lookup *modelReferenceLookup, column modelReferenceJSONColumn, stats *modelReferenceMigrationStats) error {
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
				if !normalizeModelReferencesInJSON(decoded, lookup, stats) {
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

func normalizeModelReferencesInJSON(value any, lookup *modelReferenceLookup, stats *modelReferenceMigrationStats) bool {
	switch typed := value.(type) {
	case map[string]any:
		changed := false
		for key, raw := range typed {
			backupKey, isModelRef := modelReferenceBackupFields[key]
			if isModelRef {
				legacy, ok := raw.(string)
				if !ok {
					continue
				}
				var backupValue any
				backupExists := false
				backup := ""
				if backupKey != "" {
					backupValue, backupExists = typed[backupKey]
					if backupExists {
						var ok bool
						backup, ok = backupValue.(string)
						if !ok && backupValue != nil {
							continue
						}
					}
				}
				id, resolved := lookup.resolve(legacy, backup, stats)
				if resolved {
					typed[key] = id
					if backupExists {
						typed[backupKey] = id
					}
					changed = true
				}
				continue
			}
			if normalizeModelReferencesInJSON(raw, lookup, stats) {
				changed = true
			}
		}
		return changed
	case []any:
		changed := false
		for i := range typed {
			if normalizeModelReferencesInJSON(typed[i], lookup, stats) {
				changed = true
			}
		}
		return changed
	default:
		return false
	}
}

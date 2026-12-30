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
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"go.uber.org/zap"
	"gorm.io/gorm"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/migration/progress"
)

func init() {
	register("Normalize model references", normalizeModelReferences, "login_days")
}

const modelReferenceBatchSize = 200

func normalizeModelReferences(ctx context.Context, db *gorm.DB) error {
	days := 0
	if value, ok := Parameter(ctx, "login_days"); ok {
		parsed, err := strconv.Atoi(value)
		if err != nil || parsed < 0 || parsed > 365000 {
			return fmt.Errorf("migration parameter login_days must be an integer from 0 to 365000, got %q", value)
		}
		days = parsed
	}
	db = db.WithContext(ctx)
	if days > 0 && (!db.Migrator().HasTable("user") || !modelReferenceHasColumn(db, "user", "last_login_time")) {
		return errors.New("migration parameter login_days requires user.last_login_time")
	}
	scope := recentLoginScopeForDays(days)
	if hasDatasetModelMigrationTables(db) {
		if err := progress.RunStep(ctx, "Prepare dataset model references", func() error {
			return prepareDatasetModels(db)
		}); err != nil {
			return fmt.Errorf("prepare dataset model references: %w", err)
		}
	}
	lookup, ready, err := loadModelReferenceLookup(db)
	if err != nil {
		return fmt.Errorf("load model reference lookup: %w", err)
	}
	if !ready {
		return nil
	}

	var stats modelReferenceMigrationStats
	if err := progress.RunStep(ctx, "Normalize dataset model references", func() error {
		return normalizeDatasetModelRefs(ctx, db, lookup, scope, &stats)
	}); err != nil {
		return err
	}
	if err := progress.RunStep(ctx, "Normalize model configuration references", func() error {
		return normalizeLegacyModelConfigIDs(ctx, db, lookup, scope, &stats)
	}); err != nil {
		return err
	}

	common.Info(fmt.Sprintf(
		"Normalized model references: references=%d backup_matches=%d exact_matches=%d updated=%d unresolved=%d ambiguous=%d invalid_format=%d invalid_json=%d",
		stats.References, stats.ResolvedByBackup, stats.ResolvedByMatch, stats.Updated,
		stats.Unresolved, stats.Ambiguous, stats.InvalidFormat, stats.InvalidJSON,
	))
	return nil
}

type modelReferenceKey struct {
	modelName, instanceName, providerName string
	tenantID, userID                      string
}

type modelReferenceLookup struct {
	db                 *gorm.DB
	hasModelTypeColumn bool
	hasSuperuserColumn bool
	byID               map[string]modelReferenceCandidate
	missingIDs         map[string]struct{}
	byKey              map[modelReferenceKey][]modelReferenceCandidate
	byTenantKey        map[modelReferenceKey][]modelReferenceCandidate
	superusers         map[string]bool
	checkedSuperusers  map[string]struct{}
	datasetIDs         map[datasetModelRef]string
}

type modelReferenceCandidate struct {
	ID        string           `gorm:"column:id"`
	ModelType entity.ModelType `gorm:"column:model_type"`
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

type modelReferenceChange struct {
	ID     string
	Values map[string]any
}

func updateModelReferenceRows(tx *gorm.DB, table string, changes []modelReferenceChange) (int, error) {
	updated := 0
	for _, change := range changes {
		result := tx.Table(table).Where("id = ?", change.ID).Updates(change.Values)
		if result.Error != nil {
			return 0, result.Error
		}
		updated += int(result.RowsAffected)
	}
	return updated, nil
}

func (stats *modelReferenceMigrationStats) updateRows(db *gorm.DB, table string, changes []modelReferenceChange) error {
	updated := 0
	if err := db.Transaction(func(tx *gorm.DB) error {
		var err error
		updated, err = updateModelReferenceRows(tx, table, changes)
		return err
	}); err != nil {
		return err
	}
	stats.Updated += updated
	return nil
}

type modelReferenceColumn struct {
	table, valueColumn, backupColumn string
}

type modelReferenceJSONColumn struct {
	table, column string
}

type modelReferenceRow struct {
	ID       string         `gorm:"column:id;primaryKey"`
	Value    sql.NullString `gorm:"column:value"`
	Backup   sql.NullString `gorm:"column:backup"`
	TenantID string         `gorm:"column:tenant_id"`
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
	// Evaluation snapshots keep both the configured target and metric judge IDs.
	{"evaluation_runs", "config_snapshot"},
	{"evaluation_runs", "execution_config"},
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

func normalizeLegacyModelConfigIDs(ctx context.Context, db *gorm.DB, lookup *modelReferenceLookup, scope recentLoginScope, stats *modelReferenceMigrationStats) error {
	db = db.WithContext(ctx)
	for _, column := range modelReferenceColumns {
		if integratedDatasetModelColumn(column) {
			continue
		}
		if !db.Migrator().HasTable(column.table) ||
			!modelReferenceHasColumn(db, column.table, column.valueColumn) {
			continue
		}
		hasBackup := modelReferenceHasColumn(db, column.table, column.backupColumn)
		if err := migrateModelReferenceColumn(db, lookup, column, hasBackup, scope, stats); err != nil {
			return fmt.Errorf("migrate %s.%s: %w", column.table, column.valueColumn, err)
		}
	}
	for _, column := range modelReferenceJSONColumns {
		if !db.Migrator().HasTable(column.table) || !modelReferenceHasColumn(db, column.table, column.column) {
			continue
		}
		if err := migrateModelReferenceJSONColumn(db, lookup, column, scope, stats); err != nil {
			return fmt.Errorf("migrate %s.%s: %w", column.table, column.column, err)
		}
	}
	return nil
}

func integratedDatasetModelColumn(column modelReferenceColumn) bool {
	return column.table == "knowledgebase" && column.valueColumn == "embd_id"
}

func modelReferenceHasColumn(db *gorm.DB, table, column string) bool {
	return db.Table(table).Migrator().HasColumn(&struct{}{}, column)
}

func modelReferenceExpressionExists(db *gorm.DB, expression string) bool {
	if expression == "" {
		return false
	}
	parts := strings.Split(expression, ".")
	if len(parts) != 2 {
		return true
	}
	return db.Migrator().HasTable(parts[0]) && modelReferenceHasColumn(db, parts[0], parts[1])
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

	lookup := &modelReferenceLookup{
		db:                 db,
		hasModelTypeColumn: modelReferenceHasColumn(db, "tenant_model", "model_type"),
		hasSuperuserColumn: db.Migrator().HasTable("user") &&
			modelReferenceHasColumn(db, "user", "id") && modelReferenceHasColumn(db, "user", "is_superuser"),
		byID:              make(map[string]modelReferenceCandidate),
		missingIDs:        make(map[string]struct{}),
		byKey:             make(map[modelReferenceKey][]modelReferenceCandidate),
		byTenantKey:       make(map[modelReferenceKey][]modelReferenceCandidate),
		superusers:        make(map[string]bool),
		checkedSuperusers: make(map[string]struct{}),
		datasetIDs:        make(map[datasetModelRef]string),
	}

	return lookup, true, nil
}

func (lookup *modelReferenceLookup) resolve(value, backup, resourceTenantID string, expectedType entity.ModelType, stats *modelReferenceMigrationStats) (string, bool, error) {
	if !strings.ContainsAny(value, "@#") {
		return "", false, nil
	}
	stats.References++
	key, scopedToResourceTenant, ok := parseModelReference(value, resourceTenantID)
	if !ok {
		stats.InvalidFormat++
		return "", false, nil
	}
	if common.IsUUID(backup) {
		model, exists, err := lookup.modelByID(backup)
		if err != nil {
			return "", false, err
		}
		if exists && (!scopedToResourceTenant || lookup.hasModelType(model.ModelType, expectedType)) {
			stats.ResolvedByBackup++
			return backup, true, nil
		}
	}
	if scopedToResourceTenant {
		key.userID = ""
		matches, err := lookup.modelsForKey(key, true)
		if err != nil {
			return "", false, err
		}
		return lookup.resolveMatches(matches, scopedToResourceTenant, expectedType, stats)
	} else if isSuperuser, err := lookup.isSuperuser(key.tenantID); err != nil {
		return "", false, err
	} else if isSuperuser {
		// Superuser providers are system-scoped after their scope migration.
		// Prefer that scope, while allowing the original scope if this migration
		// runs before the provider cleanup in the same startup.
		scopedKey := key
		key.tenantID = ""
		key.userID = ""
		matches, err := lookup.modelsForKey(key, false)
		if err != nil {
			return "", false, err
		}
		if len(matches) == 0 {
			matches, err = lookup.modelsForKey(scopedKey, false)
			if err != nil {
				return "", false, err
			}
		}
		return lookup.resolveMatches(matches, scopedToResourceTenant, expectedType, stats)
	}
	matches, err := lookup.modelsForKey(key, false)
	if err != nil {
		return "", false, err
	}
	return lookup.resolveMatches(matches, scopedToResourceTenant, expectedType, stats)
}

func (lookup *modelReferenceLookup) isSuperuser(userID string) (bool, error) {
	if _, checked := lookup.checkedSuperusers[userID]; checked {
		return lookup.superusers[userID], nil
	}
	lookup.checkedSuperusers[userID] = struct{}{}
	if !lookup.hasSuperuserColumn || userID == "" {
		return false, nil
	}
	var user struct{ ID string }
	err := lookup.db.Table("user").Select("id").Where("id = ? AND is_superuser = ?", userID, true).Take(&user).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		lookup.superusers[userID] = false
		return false, nil
	}
	if err != nil {
		delete(lookup.checkedSuperusers, userID)
		return false, err
	}
	lookup.superusers[userID] = true
	return true, nil
}

func (lookup *modelReferenceLookup) resolveMatches(matches []modelReferenceCandidate, scopedToResourceTenant bool, expectedType entity.ModelType, stats *modelReferenceMigrationStats) (string, bool, error) {
	switch len(matches) {
	case 0:
		stats.Unresolved++
		return "", false, nil
	case 1:
		if scopedToResourceTenant && !lookup.hasModelType(matches[0].ModelType, expectedType) {
			stats.Unresolved++
			return "", false, nil
		}
		stats.ResolvedByMatch++
		return matches[0].ID, true, nil
	default:
		stats.Ambiguous++
		return "", false, nil
	}
}

func (lookup *modelReferenceLookup) modelByID(id string) (modelReferenceCandidate, bool, error) {
	if model, ok := lookup.byID[id]; ok {
		return model, true, nil
	}
	if _, missing := lookup.missingIDs[id]; missing {
		return modelReferenceCandidate{}, false, nil
	}
	modelTypeExpr := "0 AS model_type"
	if lookup.hasModelTypeColumn {
		modelTypeExpr = "model_type"
	}
	var row struct {
		ID        string `gorm:"column:id"`
		ModelType int    `gorm:"column:model_type"`
	}
	err := lookup.db.Table("tenant_model").Select("id, "+modelTypeExpr).Where("id = ?", id).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		lookup.missingIDs[id] = struct{}{}
		return modelReferenceCandidate{}, false, nil
	}
	if err != nil {
		return modelReferenceCandidate{}, false, err
	}
	model := modelReferenceCandidate{ID: row.ID, ModelType: entity.ModelType(row.ModelType)}
	lookup.byID[id] = model
	return model, true, nil
}

func (lookup *modelReferenceLookup) modelsForKey(key modelReferenceKey, tenantScoped bool) ([]modelReferenceCandidate, error) {
	cache := lookup.byKey
	if tenantScoped {
		cache = lookup.byTenantKey
	}
	if models, ok := cache[key]; ok {
		return models, nil
	}
	modelTypeExpr := "0 AS model_type"
	if lookup.hasModelTypeColumn {
		modelTypeExpr = "m.model_type AS model_type"
	}
	var models []modelReferenceCandidate
	if lookup.db.Dialector.Name() == "mysql" {
		userFilter := ""
		if !tenantScoped {
			userFilter = " AND p.user_id = ?"
		}
		query := "SELECT m.id AS id, " + modelTypeExpr +
			" FROM tenant_model_provider AS p" +
			" STRAIGHT_JOIN tenant_model_instance AS i ON i.provider_id = p.id AND i.instance_name = ?" +
			" STRAIGHT_JOIN tenant_model AS m ON m.instance_id = i.id AND m.provider_id = p.id AND m.model_name = ?" +
			" WHERE p.provider_name = ? AND p.tenant_id = ?" + userFilter
		// Provider and tenant predicates constrain the first table before the
		// indexed instance and model lookups.
		orderedArgs := []any{key.instanceName, key.modelName, key.providerName, key.tenantID}
		if !tenantScoped {
			orderedArgs = append(orderedArgs, key.userID)
		}
		query += " LIMIT 2"
		if err := lookup.db.Raw(query, orderedArgs...).Scan(&models).Error; err != nil {
			return nil, err
		}
		models = validModelReferenceCandidates(models)
		cache[key] = models
		return models, nil
	}
	query := lookup.db.Table("tenant_model AS m").
		Select("m.id AS id, "+modelTypeExpr).
		Joins("JOIN tenant_model_instance AS i ON i.id = m.instance_id AND i.provider_id = m.provider_id").
		Joins("JOIN tenant_model_provider AS p ON p.id = m.provider_id").
		Where("m.model_name = ? AND i.instance_name = ? AND p.provider_name = ? AND p.tenant_id = ?",
			key.modelName, key.instanceName, key.providerName, key.tenantID)
	if !tenantScoped {
		query = query.Where("p.user_id = ?", key.userID)
	}
	err := query.Limit(2).Find(&models).Error
	if err != nil {
		return nil, err
	}
	models = validModelReferenceCandidates(models)
	cache[key] = models
	return models, nil
}

func validModelReferenceCandidates(models []modelReferenceCandidate) []modelReferenceCandidate {
	valid := models[:0]
	for _, model := range models {
		if common.IsUUID(model.ID) {
			valid = append(valid, model)
		}
	}
	return valid
}

func (lookup *modelReferenceLookup) hasModelType(modelType, expected entity.ModelType) bool {
	return expected == 0 || modelType.Has(expected)
}

func modelReferenceKind(field string) entity.ModelType {
	switch field {
	case "llm_id", "chat_id":
		return entity.ModelTypeChat
	case "embd_id", "embedding_model", "embed_id":
		return entity.ModelTypeEmbedding
	case "asr_id":
		return entity.ModelTypeSpeech2Text
	case "img2txt_id":
		return entity.ModelTypeImage2Text
	case "rerank_id":
		return entity.ModelTypeRerank
	case "tts_id":
		return entity.ModelTypeTTS
	case "ocr_id":
		return entity.ModelTypeOCR
	case "decision_id":
		return entity.ModelTypeDecision
	case "scoring_id":
		return entity.ModelTypeScoring
	default:
		return 0
	}
}

func parseModelReference(value, resourceTenantID string) (modelReferenceKey, bool, bool) {
	if strings.Contains(value, "#") {
		key, ok := parseLegacyModelReference(value)
		return key, false, ok
	}
	if !strings.Contains(value, "@") || resourceTenantID == "" {
		return modelReferenceKey{}, false, false
	}
	modelName, instanceName, providerName, err := common.ParseCompositeModelName(value)
	if err != nil || modelName == "" || instanceName == "" || providerName == "" {
		return modelReferenceKey{}, false, false
	}
	return modelReferenceKey{
		modelName: modelName, instanceName: instanceName, providerName: providerName,
		tenantID: resourceTenantID,
	}, true, true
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

func migrateModelReferenceColumn(db *gorm.DB, lookup *modelReferenceLookup, column modelReferenceColumn, hasBackup bool, scope recentLoginScope, stats *modelReferenceMigrationStats) error {
	_, tenantExpr := modelReferenceOwnerExpressions(column.table)
	if !modelReferenceExpressionExists(db, tenantExpr) {
		tenantExpr = "''"
	}
	selectColumns := fmt.Sprintf("id, `%s` AS value, %s AS tenant_id", column.valueColumn, tenantExpr)
	if hasBackup {
		selectColumns += fmt.Sprintf(", `%s` AS backup", column.backupColumn)
	}
	pattern := "%@%"
	if column.table == "user_tenant" {
		// Membership settings retain their display name and are normalized in
		// the dataset-specific migration together with their ID backup.
		pattern = "%#%"
	}
	query := db.Table(column.table).
		Select(selectColumns).
		Where(fmt.Sprintf("`%s` LIKE ?", column.valueColumn), pattern).Order("id")
	userExpr, tenantExpr := modelReferenceOwnerExpressions(column.table)
	query = applyRecentLoginFilter(query, scope, userExpr, tenantExpr)
	var rows []modelReferenceRow
	return progress.FindInBatches(query, column.table, &rows, modelReferenceBatchSize, func(_ *gorm.DB, _ int) error {
		changes := make([]modelReferenceChange, 0, len(rows))
		for _, row := range rows {
			if !row.Value.Valid {
				continue
			}
			backup := ""
			if row.Backup.Valid {
				backup = row.Backup.String
			}
			id, resolved, err := lookup.resolve(row.Value.String, backup, row.TenantID, modelReferenceKind(column.valueColumn), stats)
			if err != nil {
				return fmt.Errorf("resolve model reference for %s %s: %w", column.table, row.ID, err)
			}
			if !resolved {
				continue
			}
			updates := map[string]any{column.valueColumn: id}
			if hasBackup && backup != id {
				updates[column.backupColumn] = id
			}
			changes = append(changes, modelReferenceChange{ID: row.ID, Values: updates})
		}
		return stats.updateRows(db, column.table, changes)
	}).Error
}

func migrateModelReferenceJSONColumn(db *gorm.DB, lookup *modelReferenceLookup, column modelReferenceJSONColumn, scope recentLoginScope, stats *modelReferenceMigrationStats) error {
	ownerJoin := ""
	switch column.table {
	case "document":
		if db.Migrator().HasTable("knowledgebase") && modelReferenceHasColumn(db, "document", "kb_id") {
			ownerJoin = "JOIN knowledgebase ON knowledgebase.id = document.kb_id"
		}
	case "user_canvas_version":
		if db.Migrator().HasTable("user_canvas") && modelReferenceHasColumn(db, "user_canvas_version", "user_canvas_id") {
			ownerJoin = "JOIN user_canvas ON user_canvas.id = user_canvas_version.user_canvas_id"
		}
	case "api_4_conversation":
		if db.Migrator().HasTable("dialog") && modelReferenceHasColumn(db, "api_4_conversation", "dialog_id") {
			ownerJoin = "JOIN dialog ON dialog.id = api_4_conversation.dialog_id"
		}
	case "evaluation_runs":
		if db.Migrator().HasTable("evaluation_collections") &&
			modelReferenceHasColumn(db, "evaluation_runs", "collection_id") &&
			modelReferenceHasColumn(db, "evaluation_collections", "user_id") &&
			modelReferenceHasColumn(db, "evaluation_collections", "tenant_id") {
			ownerJoin = "JOIN evaluation_collections ON evaluation_collections.id = evaluation_runs.collection_id"
		}
	}
	userExpr, tenantExpr := modelReferenceJSONOwnerExpressions(column.table)
	requiresOwnerJoin := column.table == "document" || column.table == "user_canvas_version" ||
		column.table == "api_4_conversation" || column.table == "evaluation_runs"
	if requiresOwnerJoin && ownerJoin == "" {
		userExpr, tenantExpr = "", ""
	}
	if !modelReferenceExpressionExists(db, tenantExpr) {
		tenantExpr = "''"
	}
	query := db.Table(column.table).
		Select(fmt.Sprintf("%s.id AS id, `%s`.`%s` AS value, %s AS tenant_id", column.table, column.table, column.column, tenantExpr))
	jsonExpr := fmt.Sprintf("`%s`.`%s`", column.table, column.column)
	if db.Dialector.Name() == "sqlite" {
		jsonExpr = "CAST(" + jsonExpr + " AS TEXT)"
	}
	query = query.Where(jsonExpr+" IS NOT NULL AND "+jsonExpr+" LIKE ?", "%@%").Order(column.table + ".id")
	if ownerJoin != "" {
		query = query.Joins(ownerJoin)
	}
	query = applyRecentLoginFilter(query, scope, userExpr, tenantExpr)
	var rows []modelReferenceRow
	return progress.FindInBatches(query, column.table, &rows, modelReferenceBatchSize, func(_ *gorm.DB, _ int) error {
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
			changed, err := normalizeModelReferencesInJSON(db, column.table, decoded, lookup, row.TenantID, stats)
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
			changes = append(changes, modelReferenceChange{ID: row.ID, Values: map[string]any{column.column: string(encoded)}})
		}
		return stats.updateRows(db, column.table, changes)
	}).Error
}

func normalizeModelReferencesInJSON(db *gorm.DB, table string, value any, lookup *modelReferenceLookup, resourceTenantID string, stats *modelReferenceMigrationStats) (bool, error) {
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
							backup = ""
						}
					}
				}
				id, resolved, err := resolveModelReferenceForMigration(
					db, table, lookup, legacy, backup, resourceTenantID, modelReferenceKind(key), stats,
				)
				if err != nil {
					return false, err
				}
				if resolved {
					typed[key] = id
					if backupExists {
						typed[backupKey] = id
					}
					changed = true
				}
				continue
			}
			childChanged, err := normalizeModelReferencesInJSON(db, table, raw, lookup, resourceTenantID, stats)
			if err != nil {
				return false, err
			}
			if childChanged {
				changed = true
			}
		}
		return changed, nil
	case []any:
		changed := false
		for i := range typed {
			childChanged, err := normalizeModelReferencesInJSON(db, table, typed[i], lookup, resourceTenantID, stats)
			if err != nil {
				return false, err
			}
			if childChanged {
				changed = true
			}
		}
		return changed, nil
	default:
		return false, nil
	}
}

type datasetModelRow struct {
	ID, TenantID, EmbdID, TenantEmbdID      string
	LLMID, TenantLLMID                      string
	ParserID, PipelineID, PipelineVersionID string
	ParserConfig                            *string
	Config                                  entity.JSONMap `gorm:"-"`
}

type datasetModelRef struct {
	tenant, value string
	kind          entity.ModelType
}

type previousDatasetModel struct{ ID, ModelName, TenantID string }

type datasetModelMigration struct {
	models    map[datasetModelRef]string
	pipelines map[[2]string]map[string]bool
	previous  map[string]previousDatasetModel
	lookup    *modelReferenceLookup
	scope     recentLoginScope
	stats     *modelReferenceMigrationStats
}

func hasDatasetModelMigrationTables(db *gorm.DB) bool {
	for _, table := range []string{"knowledgebase", "tenant_model", "tenant_model_provider", "tenant_model_instance"} {
		if !db.Migrator().HasTable(table) {
			return false
		}
	}
	return true
}

func normalizeDatasetModelRefs(ctx context.Context, db *gorm.DB, lookup *modelReferenceLookup, scope recentLoginScope, stats *modelReferenceMigrationStats) error {
	db = db.WithContext(ctx)
	if !hasDatasetModelMigrationTables(db) {
		return nil
	}
	m := datasetModelMigration{
		models:    make(map[datasetModelRef]string),
		pipelines: make(map[[2]string]map[string]bool),
		lookup:    lookup,
		scope:     scope,
		stats:     stats,
	}
	// The baseline moved tenant-wide settings onto the owner's membership.
	// A stale name there takes precedence over a usable role default.
	if db.Migrator().HasTable("user_tenant") {
		owners := db.Table("user_tenant").Select("id, tenant_id, embd_id, tenant_embd_id, llm_id, tenant_llm_id").
			Where("(role = ? OR user_id = tenant_id) AND (embd_id LIKE ? OR llm_id LIKE ? OR tenant_embd_id LIKE ? OR tenant_llm_id LIKE ?)",
				"owner", "%@%", "%@%", "%@%", "%@%")
		owners = applyRecentLoginFilter(owners, m.scope, "user_tenant.user_id", "user_tenant.tenant_id")
		if err := m.migrateRows(db, owners, "user_tenant"); err != nil {
			return err
		}
	}
	kbs := db.Table("knowledgebase").Select("id, tenant_id, embd_id, tenant_embd_id, parser_id, pipeline_id, pipeline_version_id, parser_config")
	kbs = applyRecentLoginFilter(kbs, m.scope, "knowledgebase.user_id", "knowledgebase.tenant_id")
	if err := m.migrateRows(db, kbs, "knowledgebase"); err != nil {
		return err
	}
	if !db.Migrator().HasTable("document") {
		return nil
	}
	docs := db.Table("document").
		Select("document.id, knowledgebase.tenant_id, document.parser_id, document.pipeline_id, document.pipeline_version_id, document.parser_config").
		Joins("JOIN knowledgebase ON knowledgebase.id = document.kb_id")
	if db.Dialector.Name() == "sqlite" {
		docs = docs.Where("CAST(document.parser_config AS TEXT) LIKE ? OR CAST(document.parser_config AS TEXT) LIKE ?", "%llm_id%", "%#%")
	} else {
		docs = docs.Where("document.parser_config LIKE ? OR document.parser_config LIKE ?", "%llm_id%", "%#%")
	}
	docs = applyRecentLoginFilter(docs, m.scope, "COALESCE(NULLIF(document.user_id, ''), knowledgebase.user_id)", "knowledgebase.tenant_id")
	return m.migrateRows(db, docs, "document")
}

func (m *datasetModelMigration) migrateRows(db, query *gorm.DB, table string) error {
	var rows []datasetModelRow
	return progress.FindInBatches(query, table, &rows, modelReferenceBatchSize, func(*gorm.DB, int) error {
		updated := 0
		err := db.Transaction(func(tx *gorm.DB) error {
			for i := range rows {
				if raw := rows[i].ParserConfig; raw != nil && (strings.Contains(*raw, "llm_id") || strings.Contains(*raw, "#")) {
					rows[i].Config, _ = dao.DecodeMigrationParserConfig(raw)
				}
			}
			if err := m.loadPreviousModels(tx, rows); err != nil {
				return err
			}
			if err := m.loadExtractors(tx, rows); err != nil {
				return err
			}
			changes := make([]modelReferenceChange, 0, len(rows))
			for _, row := range rows {
				updates, err := m.buildRowUpdates(tx, table, row)
				if err != nil {
					return fmt.Errorf("normalize %s %s model references: %w", table, row.ID, err)
				}
				if len(updates) > 0 {
					changes = append(changes, modelReferenceChange{ID: row.ID, Values: updates})
				}
			}
			var err error
			updated, err = updateModelReferenceRows(tx, table, changes)
			return err
		})
		if err == nil {
			m.stats.Updated += updated
		}
		return err
	}).Error
}

func (m *datasetModelMigration) buildRowUpdates(db *gorm.DB, table string, row datasetModelRow) (map[string]any, error) {
	updates := make(map[string]any)
	if table == "knowledgebase" {
		id, err := m.resolvePair(db, datasetModelRef{row.TenantID, row.EmbdID, entity.ModelTypeEmbedding}, row.TenantEmbdID, row.ID)
		if err != nil {
			return nil, err
		}
		if id != "" {
			updates["embd_id"], updates["tenant_embd_id"] = id, id
		}
	}
	if table == "user_tenant" {
		// Memberships keep the display name and the ID in separate columns.
		for _, field := range []struct {
			column, value, stored string
			kind                  entity.ModelType
		}{
			{"llm_id", row.LLMID, row.TenantLLMID, entity.ModelTypeChat},
			{"embd_id", row.EmbdID, row.TenantEmbdID, entity.ModelTypeEmbedding},
		} {
			if !strings.Contains(field.value, "@") {
				continue
			}
			id, err := m.resolvePair(db, datasetModelRef{row.TenantID, field.value, field.kind}, field.stored, row.ID)
			if err != nil {
				return nil, err
			}
			if id != "" {
				name, _ := splitDatasetModelSource(field.value)
				if name != field.value {
					updates[field.column] = name
				}
				if id != field.stored {
					updates["tenant_"+field.column] = id
				}
			}
		}
	}
	if row.ParserConfig != nil && (strings.Contains(*row.ParserConfig, "llm_id") || strings.Contains(*row.ParserConfig, "#")) {
		if row.Config == nil {
			common.Debug("Skipping malformed parser_config", zap.String("table", table), zap.String("row_id", row.ID))
		} else {
			changed, err := m.normalizeExtractor(db, row, row.Config)
			if err != nil {
				return nil, err
			}
			if changed {
				updates["parser_config"] = row.Config
			}
		}
	}
	return updates, nil
}

func (m *datasetModelMigration) resolvePair(db *gorm.DB, ref datasetModelRef, stored, rowID string) (string, error) {
	if ref.value == stored && !strings.Contains(ref.value, "@") {
		return "", nil
	}
	if ref.value == "" {
		ref.value = stored
	}
	_, _, provider, _ := common.ParseCompositeModelName(ref.value)
	if !common.IsUUID(ref.value) && (provider == "" || strings.EqualFold(provider, "Builtin")) {
		return "", nil
	}
	id, err := m.modelID(db, ref)
	if err != nil {
		return "", err
	}
	if id == "" {
		common.Debug("Unresolved dataset model", zap.String("row_id", rowID), zap.String("type", ref.kind.String()))
		return "", nil
	}
	if stored != "" && stored != ref.value && stored != id {
		// The model type merge replaced the original IDs. Repair dangling
		// references, but keep live choices and group references.
		if !common.IsUUID(stored) || common.IsUUID(ref.value) {
			return "", nil
		}
		previous, found := m.previous[stored]
		// An older backfill guessed by name within the current tenant even
		// when the reference explicitly identified a different source.
		name, source := splitDatasetModelSource(ref.value)
		model, _, _, err := common.ParseCompositeModelName(name)
		if err != nil {
			return "", err
		}
		localFallback := source != "" && source != ref.tenant && previous.TenantID == ref.tenant && previous.ModelName == model
		if found && !localFallback {
			common.Debug("Conflicting dataset model", zap.String("row_id", rowID), zap.String("type", ref.kind.String()))
			return "", nil
		}
	}
	return id, nil
}

func (m *datasetModelMigration) modelID(db *gorm.DB, ref datasetModelRef) (string, error) {
	if id, ok := m.models[ref]; ok {
		return id, nil
	}
	id, err := resolveDatasetModel(db, ref)
	if err != nil {
		return "", err
	}
	m.models[ref] = id
	return id, nil
}

func resolveTenantDatasetModel(db *gorm.DB, ref datasetModelRef) (string, error) {
	if ref.tenant == "" {
		return "", nil
	}
	owner, err := dao.NewUserTenantDAO().GetOwnerByTenantID(db.Statement.Context, db, ref.tenant)
	if err != nil {
		return "", err
	}
	return findDatasetModel(db, ref, owner.UserID)
}

// A model name alone does not identify the embedding space or the credentials.
// Count inactive matches too, so a disabled model cannot silently redirect
// the dataset to a different instance with the same name.
func findDatasetModel(db *gorm.DB, ref datasetModelRef, userID string) (string, error) {
	if !common.IsUUID(ref.value) {
		model, instance, provider, err := common.ParseCompositeModelName(ref.value)
		if err != nil || model == "" || instance == "" || provider == "" || strings.EqualFold(provider, "Builtin") {
			return "", nil
		}
		if db.Dialector.Name() == "mysql" {
			modelTypeFilter := ""
			args := []any{instance, model, ref.tenant, userID, provider}
			if ref.kind != 0 {
				modelTypeFilter = " AND (m.model_type & ?) <> 0"
				args = append(args, ref.kind)
			}
			args = append(args, 2)
			query := "SELECT m.id, m.status, i.status AS instance_status" +
				" FROM tenant_model_provider AS p" +
				" STRAIGHT_JOIN tenant_model_instance AS i ON i.provider_id = p.id AND i.instance_name = ?" +
				" STRAIGHT_JOIN tenant_model AS m ON m.instance_id = i.id AND m.provider_id = p.id AND m.model_name = ?" +
				" WHERE p.tenant_id = ? AND p.user_id = ? AND p.provider_name = ?" + modelTypeFilter +
				" LIMIT ?"
			var matches []struct{ ID, Status, InstanceStatus string }
			if err := db.Raw(query, args...).Scan(&matches).Error; err != nil {
				return "", err
			}
			return activeDatasetModelID(matches)
		}
	}

	q := db.Table("tenant_model AS m").
		Joins("JOIN tenant_model_provider AS p ON p.id = m.provider_id").
		Joins("JOIN tenant_model_instance AS i ON i.id = m.instance_id AND i.provider_id = p.id").
		Where("p.tenant_id = ? AND p.user_id = ?", ref.tenant, userID)
	if ref.kind != 0 {
		q = q.Where("(m.model_type & ?) <> 0", ref.kind)
	}
	if common.IsUUID(ref.value) {
		q = q.Where("m.id = ?", ref.value)
	} else {
		model, instance, provider, err := common.ParseCompositeModelName(ref.value)
		if err != nil || model == "" || instance == "" || provider == "" || strings.EqualFold(provider, "Builtin") {
			return "", nil
		}
		q = q.Where("m.model_name = ? AND i.instance_name = ? AND LOWER(p.provider_name) = LOWER(?)", model, instance, provider)
	}
	var matches []struct{ ID, Status, InstanceStatus string }
	if err := q.Select("m.id, m.status, i.status AS instance_status").Limit(2).Find(&matches).Error; err != nil {
		return "", err
	}
	return activeDatasetModelID(matches)
}

func activeDatasetModelID(matches []struct{ ID, Status, InstanceStatus string }) (string, error) {
	if len(matches) != 1 || matches[0].Status != "active" || matches[0].InstanceStatus != "active" {
		return "", nil
	}
	return matches[0].ID, nil
}

// Move the flat selection only when there is one unambiguous target. Model
// references are normalized later with the common v16/v17 reference rules.
func (m *datasetModelMigration) normalizeExtractor(db *gorm.DB, row datasetModelRow, cfg entity.JSONMap) (bool, error) {
	flat, _ := cfg["llm_id"].(string)
	targets := m.extractors(row)
	if flat == "" || len(targets) != 1 {
		return false, nil
	}
	for key, configured := range targets {
		node, ok := cfg[key].(map[string]any)
		if !ok && cfg[key] != nil {
			return false, nil
		}
		value, ok := node["llm_id"].(string)
		if !ok && node["llm_id"] != nil {
			return false, nil
		}
		if value == "" && !configured {
			// Confirm that this value is an available chat model before moving
			// it. The v16/v17 normalizer later converts its legacy value to the
			// canonical model ID.
			id, err := m.modelID(db, datasetModelRef{row.TenantID, flat, entity.ModelTypeChat})
			if err != nil {
				return false, err
			} else if id == "" {
				return false, nil
			}
			if node == nil {
				node = make(map[string]any)
				cfg[key] = node
			}
			node["llm_id"] = flat
		} else if value == "" && configured {
			// The published pipeline already chooses a model. Remove the
			// inherited flat value so it cannot shadow that choice at runtime.
			delete(node, "llm_id")
		}
		delete(cfg, "llm_id")
		return true, nil
	}
	return false, nil
}

func (m *datasetModelMigration) loadPreviousModels(db *gorm.DB, rows []datasetModelRow) error {
	var ids []string
	for _, row := range rows {
		for _, pair := range [][2]string{{row.EmbdID, row.TenantEmbdID}, {row.LLMID, row.TenantLLMID}} {
			if pair[0] != pair[1] && !common.IsUUID(pair[0]) && common.IsUUID(pair[1]) {
				ids = append(ids, pair[1])
			}
		}
	}
	m.previous = make(map[string]previousDatasetModel)
	if len(ids) == 0 {
		return nil
	}
	var models []previousDatasetModel
	if err := db.Table("tenant_model AS m").Select("m.id, m.model_name, p.tenant_id").
		Joins("LEFT JOIN tenant_model_provider AS p ON p.id = m.provider_id").
		Where("m.id IN ?", ids).Find(&models).Error; err != nil {
		return err
	}
	for _, model := range models {
		m.previous[model.ID] = model
	}
	return nil
}

func (m *datasetModelMigration) loadExtractors(db *gorm.DB, rows []datasetModelRow) error {
	var versions, canvases []string
	var keys [][2]string
	for _, row := range rows {
		if row.PipelineID == "" || row.Config == nil {
			continue
		}
		key := [2]string{row.PipelineID, row.PipelineVersionID}
		if _, loaded := m.pipelines[key]; loaded {
			continue
		}
		m.pipelines[key] = nil
		keys = append(keys, key)
		if key[1] == "" {
			canvases = append(canvases, key[0])
		} else {
			versions = append(versions, key[1])
		}
	}
	if len(keys) == 0 {
		return nil
	}
	latest, err := dao.NewUserCanvasVersionDAO().LatestIDsByCanvasIDs(db.Statement.Context, db, canvases)
	if err != nil {
		return err
	}
	for _, id := range latest {
		versions = append(versions, id)
	}
	if len(versions) == 0 {
		return nil
	}
	var versionRows []entity.UserCanvasVersion
	query := db.Model(&entity.UserCanvasVersion{}).Select("id", "user_canvas_id", "dsl").Where("id IN ?", versions)
	if err := progress.FindInBatches(query, "user_canvas_version", &versionRows, modelReferenceBatchSize, func(*gorm.DB, int) error {
		for _, version := range versionRows {
			nodes := findExtractorNodes(version.DSL)
			m.pipelines[[2]string{version.UserCanvasID, version.ID}] = nodes
			if latest[version.UserCanvasID] == version.ID {
				m.pipelines[[2]string{version.UserCanvasID, ""}] = nodes
			}
		}
		return nil
	}).Error; err != nil {
		return err
	}
	return nil
}

// Each value records whether the canvas already supplies its own model.
func (m *datasetModelMigration) extractors(row datasetModelRow) map[string]bool {
	if row.PipelineID != "" {
		return m.pipelines[[2]string{row.PipelineID, row.PipelineVersionID}]
	}
	key := dao.BuiltinIngestionExtractorNode(row.ParserID)
	if key == "" {
		return nil
	}
	return map[string]bool{key: false}
}

func findExtractorNodes(dsl entity.JSONMap) map[string]bool {
	config := map[string]any(dsl)
	if inner, ok := config["dsl"].(map[string]any); ok {
		config = inner
	}
	nodes := make(map[string]bool)
	components, _ := config["components"].(map[string]any)
	for id, raw := range components {
		component, _ := raw.(map[string]any)
		obj, _ := component["obj"].(map[string]any)
		name, _ := obj["component_name"].(string)
		if common.IsExtractorComponent(id, name) {
			params, _ := obj["params"].(map[string]any)
			nodes[id] = params["llm_id"] != nil && params["llm_id"] != ""
		}
	}
	return nodes
}

type recentLoginScope struct {
	enabled bool
	cutoff  time.Time
}

func recentLoginScopeForDays(days int) recentLoginScope {
	if days <= 0 {
		return recentLoginScope{}
	}
	return recentLoginScope{enabled: true, cutoff: time.Now().AddDate(0, 0, -days)}
}

func applyRecentLoginFilter(query *gorm.DB, scope recentLoginScope, userExpr, tenantExpr string) *gorm.DB {
	if !scope.enabled {
		return query
	}
	if userExpr != "" {
		return query.Where(userExpr+" IN (SELECT recent_user.id FROM `user` AS recent_user WHERE recent_user.last_login_time >= ?)", scope.cutoff)
	}
	if tenantExpr != "" {
		return query.Where(tenantExpr+" IN (SELECT owner_membership.tenant_id FROM user_tenant AS owner_membership JOIN `user` AS tenant_owner ON tenant_owner.id = owner_membership.user_id WHERE (owner_membership.role = 'owner' OR owner_membership.user_id = owner_membership.tenant_id) AND tenant_owner.last_login_time >= ?)", scope.cutoff)
	}
	return query
}

func modelReferenceOwnerExpressions(table string) (userExpr, tenantExpr string) {
	switch table {
	case "tenant":
		return "", "tenant.id"
	case "user_tenant", "knowledgebase", "dialog", "memory":
		return table + ".user_id", table + ".tenant_id"
	case "skill_search_configs":
		return "", table + ".tenant_id"
	default:
		return "", ""
	}
}

func modelReferenceJSONOwnerExpressions(table string) (userExpr, tenantExpr string) {
	switch table {
	case "knowledgebase", "search", "compilation_template", "user_canvas", "connector":
		return table + ".user_id", table + ".tenant_id"
	case "document":
		return "COALESCE(NULLIF(document.user_id, ''), knowledgebase.user_id)", "knowledgebase.tenant_id"
	case "user_canvas_version":
		return "user_canvas.user_id", "user_canvas.tenant_id"
	case "api_4_conversation":
		// This user_id is supplied by the external chat caller, not user.id.
		return "dialog.user_id", "dialog.tenant_id"
	case "evaluation_runs":
		return "evaluation_collections.user_id", "evaluation_collections.tenant_id"
	case "canvas_template":
		// Built-in canvas templates are global rather than user-owned.
		return "", ""
	default:
		return "", ""
	}
}

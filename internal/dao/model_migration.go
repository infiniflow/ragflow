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

package dao

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"ragflow/internal/common"
	"ragflow/internal/entity"
	"ragflow/internal/utility"

	"go.uber.org/zap"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// This file backfills the tenant model tables (tenant_model_provider,
// tenant_model_instance, tenant_model) from the legacy tenant_llm table,
// rewrites stored model ids from "<model>@<provider>" to
// "<model>@default@<provider>", and populates the tenant_*_id columns. Every
// step is idempotent, so re-running a stage is safe, and the two steps are
// gated by the database version in system_settings, matching the two
// --database-version calls in tools/scripts/run_migrations.sh.

const modelMigrationInstanceName = "default"

// modelTypeStringToBit mirrors MODEL_TYPE_TO_INT in the Python migration and
// entity.ModelType's bit layout.
var modelTypeStringToBit = map[string]int{
	"chat":        1,
	"embedding":   2,
	"asr":         4,
	"speech2text": 4,
	"vision":      8,
	"image2text":  8,
	"rerank":      16,
	"tts":         32,
	"ocr":         64,
	"decision":    128,
	"scoring":     256,
}

// ensureTenantModelTables creates the tenant model tables the base step backfills
// when they do not exist yet and the legacy tenant_llm table does. It mirrors the
// CREATE TABLE IF NOT EXISTS that the Python stages run before inserting.
//
// Existing tables are never altered: tenant_model.model_type must keep the text
// shape the Python stage left behind so the seed/merge stage can still read the
// legacy model names instead of the integer AutoMigrate would converge it to.
func ensureTenantModelTables(ctx context.Context, db *gorm.DB) error {
	scoped := db.WithContext(ctx)
	if !scoped.Migrator().HasTable("tenant_llm") {
		return nil
	}
	for _, model := range []any{&entity.TenantModelProvider{}, &entity.TenantModelInstance{}, &entity.TenantModel{}} {
		if scoped.Migrator().HasTable(model) {
			continue
		}
		if err := scoped.Migrator().CreateTable(model); err != nil {
			return err
		}
	}
	return nil
}

// ensureMigrationVersionTable creates system_settings when it is missing. The
// model data migration records its progress there and runs before AutoMigrate
// (see InitDB), so on a database that predates the table the version marker could
// not be written. Every later startup would then replay the migration against
// tenant_model rows that already hold data.
func ensureMigrationVersionTable(ctx context.Context, db *gorm.DB) error {
	scoped := db.WithContext(ctx)
	if scoped.Migrator().HasTable("system_settings") {
		return nil
	}
	return scoped.Migrator().CreateTable(&entity.SystemSettings{})
}

// migrateModelData runs the model related data migrations in the two versioned
// steps used by tools/scripts/run_migrations.sh. Each step records its own
// version in migrationDBVersionMarker, so work already performed by the Python
// script, or by a previous Go run, is skipped.
//
//   - The base step (modelMigrationBaseVersion) rebuilds
//     tenant_model_provider/tenant_model_instance/tenant_model from tenant_llm
//     and normalizes the stored model ids. It is only needed on a database older
//     than v0.26.0.
//   - The follow-up step (modelMigrationTargetVersion) seeds the factory
//     declared models, merges the tenant_model rows into the integer model_type
//     representation and populates the tenant_*_id columns. It is needed on
//     every database older than v0.27.2, including one already at v0.26.0.
//
// The step runs before AutoMigrate (see InitDB), so it creates the tables it
// depends on itself: system_settings for the version marker, and, on a database
// older than v0.26.0, the tenant model tables it backfills from tenant_llm.
func migrateModelData(ctx context.Context, db *gorm.DB) error {
	if err := ensureMigrationVersionTable(ctx, db); err != nil {
		return fmt.Errorf("ensure migration version table: %w", err)
	}
	if err := ensureTenantModelTables(ctx, db); err != nil {
		return fmt.Errorf("ensure tenant model tables: %w", err)
	}

	currentVersion, err := GetDatabaseMigrationVersion(ctx, db)
	if err != nil {
		return fmt.Errorf("read database migration version: %w", err)
	}

	if shouldSkipMigration(currentVersion, modelMigrationBaseVersion) {
		common.Info("Tenant model tables already migrated, skipping base step",
			zap.String("current_version", currentVersion),
			zap.String("step_version", modelMigrationBaseVersion))
	} else {
		common.Info("Running base tenant model table migration",
			zap.String("current_version", currentVersion),
			zap.String("step_version", modelMigrationBaseVersion))

		if err := migrateTenantModelProviders(ctx, db); err != nil {
			return fmt.Errorf("migrate tenant_model_provider: %w", err)
		}
		if err := migrateTenantModelInstances(ctx, db); err != nil {
			return fmt.Errorf("migrate tenant_model_instance: %w", err)
		}
		if err := migrateTenantModels(ctx, db); err != nil {
			return fmt.Errorf("migrate tenant_model: %w", err)
		}
		if err := normalizeStoredModelIDs(ctx, db); err != nil {
			return fmt.Errorf("normalize model ids: %w", err)
		}
		if err := setDatabaseMigrationVersion(ctx, db, modelMigrationBaseVersion); err != nil {
			return fmt.Errorf("mark database migration version %s: %w", modelMigrationBaseVersion, err)
		}
		currentVersion = modelMigrationBaseVersion
	}

	if shouldSkipMigration(currentVersion, modelMigrationTargetVersion) {
		common.Info("Tenant model data already migrated, skipping",
			zap.String("current_version", currentVersion),
			zap.String("target_version", modelMigrationTargetVersion))
		return nil
	}
	common.Info("Running tenant model data migration",
		zap.String("current_version", currentVersion),
		zap.String("target_version", modelMigrationTargetVersion))

	if err := seedAndMergeTenantModels(ctx, db); err != nil {
		return fmt.Errorf("seed and merge tenant_model: %w", err)
	}
	if err := populateTenantModelIDColumns(ctx, db); err != nil {
		return fmt.Errorf("populate tenant model id columns: %w", err)
	}

	if err := setDatabaseMigrationVersion(ctx, db, modelMigrationTargetVersion); err != nil {
		return fmt.Errorf("mark database migration version: %w", err)
	}
	common.Info("Tenant model data migration completed", zap.String("version", modelMigrationTargetVersion))
	return nil
}

// modelMigrationNewID returns a 32 character hex id, matching uuid.uuid1().hex.
func modelMigrationNewID() string {
	buffer := make([]byte, 16)
	if _, err := rand.Read(buffer); err != nil {
		return fmt.Sprintf("%032x", time.Now().UnixNano())
	}
	return hex.EncodeToString(buffer)
}

// modelStatusIsActive mirrors the status mapping used by the Python stages:
// "active" if status in ("1", "active", "enable") else "inactive".
func modelStatusIsActive(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "1", "active", "enable":
		return true
	default:
		return false
	}
}

func modelStatusValue(status string) string {
	if modelStatusIsActive(status) {
		return "active"
	}
	return "inactive"
}

func isAPIKeyFieldSubset(parsed map[string]any) bool {
	for key := range parsed {
		if key != "api_key" && key != "is_tools" {
			return false
		}
	}
	return true
}

// stripIsToolsFromAPIKey mirrors MigrationStage._strip_is_tools_from_api_key.
// It is the canonical form used to match an api_key against stored instances.
func stripIsToolsFromAPIKey(apiKey string) string {
	if !strings.HasPrefix(apiKey, "{") {
		return apiKey
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(apiKey), &parsed); err != nil {
		return apiKey
	}
	if isAPIKeyFieldSubset(parsed) {
		if inner, ok := parsed["api_key"].(string); ok {
			return inner
		}
		return apiKey
	}
	if _, ok := parsed["is_tools"]; !ok {
		return apiKey
	}
	delete(parsed, "is_tools")
	encoded, err := json.Marshal(parsed)
	if err != nil {
		return apiKey
	}
	return string(encoded)
}

// extractExtraFromAPIKey mirrors TenantModelStage._extract_extra_from_api_key.
func extractExtraFromAPIKey(apiKey string) string {
	if !strings.HasPrefix(apiKey, "{") {
		return "{}"
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(apiKey), &parsed); err != nil {
		return "{}"
	}
	if isTools, ok := parsed["is_tools"].(bool); ok && isTools {
		return `{"is_tools":true}`
	}
	return "{}"
}

// tenantLLMSourceRecord is a projected row of the legacy tenant_llm table.
type tenantLLMSourceRecord struct {
	TenantID   string         `gorm:"column:tenant_id"`
	Factory    string         `gorm:"column:llm_factory"`
	ModelName  sql.NullString `gorm:"column:model_name"`
	ModelType  sql.NullString `gorm:"column:model_type"`
	APIKey     sql.NullString `gorm:"column:api_key"`
	Status     sql.NullString `gorm:"column:status"`
	ProviderID string         `gorm:"column:provider_id"`
}

// migrateTenantModelProviders ports TenantModelProviderStage: one provider row
// per distinct (tenant_id, llm_factory) found in tenant_llm.
func migrateTenantModelProviders(ctx context.Context, db *gorm.DB) error {
	scoped := db.WithContext(ctx)
	if !scoped.Migrator().HasTable("tenant_llm") || !scoped.Migrator().HasTable("tenant_model_provider") {
		return nil
	}

	var rows []struct {
		TenantID string `gorm:"column:tenant_id"`
		Factory  string `gorm:"column:llm_factory"`
	}
	if err := scoped.Raw(`
		SELECT DISTINCT t1.tenant_id AS tenant_id, t1.llm_factory AS llm_factory
		FROM tenant_llm t1
		WHERE NOT EXISTS (
			SELECT 1 FROM tenant_model_provider t2
			WHERE t2.tenant_id = t1.tenant_id AND t2.provider_name = t1.llm_factory
		)`).Scan(&rows).Error; err != nil {
		return err
	}
	if len(rows) == 0 {
		return nil
	}

	nowMs := time.Now().UnixMilli()
	now := time.Now()
	if err := scoped.Transaction(func(tx *gorm.DB) error {
		for _, row := range rows {
			id := modelMigrationNewID()
			if err := tx.Exec("INSERT INTO tenant_model_provider (id, provider_name, tenant_id, create_time, create_date, update_time, update_date) VALUES (?, ?, ?, ?, ?, ?, ?)",
				id, row.Factory, row.TenantID, nowMs, now, nowMs, now,
			).Error; err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return err
	}

	common.Info("Migrated tenant_model_provider records from tenant_llm", zap.Int("count", len(rows)))
	return nil
}

// migrateTenantModelInstances ports TenantModelInstanceStage: one instance row
// per (tenant_id, llm_factory) taking the first api_key value after dedup.
func migrateTenantModelInstances(ctx context.Context, db *gorm.DB) error {
	scoped := db.WithContext(ctx)
	for _, table := range []string{"tenant_llm", "tenant_model_provider", "tenant_model_instance"} {
		if !scoped.Migrator().HasTable(table) {
			return nil
		}
	}

	existing, err := buildTenantModelInstanceCanonicalSet(ctx, scoped)
	if err != nil {
		return err
	}

	var rows []tenantLLMSourceRecord
	if err := scoped.Raw(`
		SELECT tl.tenant_id AS tenant_id, tl.llm_factory AS llm_factory, tl.api_key AS api_key,
		       MAX(tl.status) AS status, tmp.id AS provider_id
		FROM tenant_llm tl
		INNER JOIN tenant_model_provider tmp
			ON tmp.tenant_id = tl.tenant_id AND tmp.provider_name = tl.llm_factory
		WHERE NOT EXISTS (
			SELECT 1 FROM tenant_model_instance tmi
			WHERE tmi.provider_id = tmp.id AND tmi.api_key = tl.api_key
		)
		GROUP BY tl.tenant_id, tl.llm_factory, tl.api_key, tmp.id`).Scan(&rows).Error; err != nil {
		return err
	}

	rows = filterExistingTenantModelInstances(rows, existing)
	// The over-length filter runs before the dedup. Dedup compares canonical
	// keys and a legacy {"api_key":K,"is_tools":true} wrapper canonicalizes to
	// K, so an over-length wrapper and the bounded plain key of the same
	// provider share one canonical key. The source query has no ORDER BY, so
	// dedup could keep the over-length wrapper and drop the plain key; the
	// filter would then drop the wrapper as well and the provider would end
	// up with no instance at all. Filtering first keeps the bounded plain key.
	rows, overlength := dropOverlengthTenantModelInstanceKeys(rows)
	rows = dedupTenantModelInstances(rows)
	for _, row := range overlength {
		common.Warn("Skipping tenant_llm api key migration: the key exceeds the tenant_model_instance.api_key bound",
			zap.String("tenant_id", row.TenantID),
			zap.String("provider_id", row.ProviderID),
			zap.Int("api_key_chars", utf8.RuneCountInString(row.APIKey.String)),
			zap.Int("bound", tenantModelInstanceAPIKeyMaxLen))
	}
	if len(rows) == 0 {
		return nil
	}

	nowMs := time.Now().UnixMilli()
	now := time.Now()
	if err := scoped.Transaction(func(tx *gorm.DB) error {
		for _, row := range rows {
			id := modelMigrationNewID()
			if err := tx.Exec("INSERT INTO tenant_model_instance (id, instance_name, provider_id, api_key, status, extra, create_time, create_date, update_time, update_date) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
				id, modelMigrationInstanceName, row.ProviderID, common.EncryptedString(row.APIKey.String),
				modelStatusValue(row.Status.String), "{}", nowMs, now, nowMs, now,
			).Error; err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return err
	}

	common.Info("Migrated tenant_model_instance records from tenant_llm", zap.Int("count", len(rows)))
	return nil
}

// decryptStoredAPIKey returns the plaintext form of a stored api_key.
// Values in the enc:v1: form must decrypt; a scan failure is returned so
// callers never index ciphertext as if it were the key.
func decryptStoredAPIKey(raw string) (string, error) {
	if !strings.HasPrefix(raw, "enc:v1:") {
		return raw, nil
	}
	var es common.EncryptedString
	if err := es.Scan(raw); err != nil {
		return "", err
	}
	return string(es), nil
}

// buildTenantModelInstanceCanonicalSet collects the canonical api_key already
// stored for each provider so repeated runs do not insert duplicate instances.
func buildTenantModelInstanceCanonicalSet(ctx context.Context, db *gorm.DB) (map[string]bool, error) {
	var rows []struct {
		ProviderID string         `gorm:"column:provider_id"`
		APIKey     sql.NullString `gorm:"column:api_key"`
	}
	if err := db.Raw("SELECT provider_id, api_key FROM tenant_model_instance").Scan(&rows).Error; err != nil {
		return nil, err
	}
	existing := make(map[string]bool, len(rows))
	for _, row := range rows {
		key, err := decryptStoredAPIKey(row.APIKey.String)
		if err != nil {
			return nil, err
		}
		existing[row.ProviderID+"\x00"+stripIsToolsFromAPIKey(key)] = true
	}
	return existing, nil
}

func filterExistingTenantModelInstances(rows []tenantLLMSourceRecord, existing map[string]bool) []tenantLLMSourceRecord {
	if len(existing) == 0 {
		return rows
	}
	filtered := make([]tenantLLMSourceRecord, 0, len(rows))
	for _, row := range rows {
		if existing[row.ProviderID+"\x00"+stripIsToolsFromAPIKey(row.APIKey.String)] {
			continue
		}
		filtered = append(filtered, row)
	}
	return filtered
}

// dedupTenantModelInstances keeps a single instance per provider, dropping rows
// whose canonical api_key repeats within the same (tenant, factory, provider).
func dedupTenantModelInstances(rows []tenantLLMSourceRecord) []tenantLLMSourceRecord {
	groups := make(map[string][]tenantLLMSourceRecord)
	order := make([]string, 0, len(rows))
	for _, row := range rows {
		key := row.TenantID + "\x00" + row.Factory + "\x00" + row.ProviderID
		if _, ok := groups[key]; !ok {
			order = append(order, key)
		}
		groups[key] = append(groups[key], row)
	}

	result := make([]tenantLLMSourceRecord, 0, len(rows))
	for _, key := range order {
		group := groups[key]
		seen := make(map[string]bool, len(group))
		for _, row := range group {
			canonical := stripIsToolsFromAPIKey(row.APIKey.String)
			if seen[canonical] {
				continue
			}
			seen[canonical] = true
			result = append(result, row)
		}
	}
	return result
}

// tenantModelInstanceAPIKeyMaxLen is the character bound the
// tenant_model_instance.api_key column declares (varchar(4096)). The
// pre-backfill widening spec gives upgrades the same bound, but this backfill
// copies whatever tenant_llm still holds — where api_key is TEXT and a legacy
// provider key can exceed the bound — so over-length rows are filtered before
// the INSERT: in strict mode one over-length key fails the whole backfill
// transaction and, with the source row kept, fails every later startup the
// same way, and a non-strict session would store the credential silently
// truncated. The source row stays in tenant_llm untouched either way.
const tenantModelInstanceAPIKeyMaxLen = 4096

// dropOverlengthTenantModelInstanceKeys splits the backfill rows into the ones
// that fit the tenant_model_instance.api_key bound and the ones that do not.
// The key is measured in characters, matching how MySQL counts a varchar
// length. Skipped rows are returned so the caller can log them: the credential
// is neither dropped from the database nor stored truncated here.
func dropOverlengthTenantModelInstanceKeys(rows []tenantLLMSourceRecord) (kept, overlength []tenantLLMSourceRecord) {
	for _, row := range rows {
		stored := row.APIKey.String
		if v, err := common.EncryptedString(row.APIKey.String).Value(); err == nil {
			if s, ok := v.(string); ok {
				stored = s
			}
		}
		if utf8.RuneCountInString(stored) > tenantModelInstanceAPIKeyMaxLen {
			overlength = append(overlength, row)
			continue
		}
		kept = append(kept, row)
	}
	return kept, overlength
}

// migrateTenantModels ports TenantModelStage combined with ModelTypeMergeStage.
// tenant_model.model_type is an integer column, so the merged representation is
// written directly: only groups whose merged status is "active" are kept and
// model_type is the OR of the contributing model bits.
func migrateTenantModels(ctx context.Context, db *gorm.DB) error {
	scoped := db.WithContext(ctx)
	for _, table := range []string{"tenant_llm", "tenant_model_provider", "tenant_model_instance", "tenant_model"} {
		if !scoped.Migrator().HasTable(table) {
			return nil
		}
	}

	instanceLookup, err := buildTenantModelInstanceLookup(ctx, scoped)
	if err != nil {
		return err
	}
	if len(instanceLookup) == 0 {
		return nil
	}

	query := fmt.Sprintf(`
		SELECT tl.llm_name AS model_name, tmp.id AS provider_id, tl.model_type AS model_type,
		       tl.status AS status, tl.api_key AS api_key
		FROM tenant_llm tl
		INNER JOIN tenant_model_provider tmp
			ON tmp.tenant_id = tl.tenant_id AND tmp.provider_name = tl.llm_factory
		WHERE %s
			AND NOT EXISTS (
				SELECT 1 FROM tenant_model tm
				WHERE tm.provider_id = tmp.id AND tm.model_name = tl.llm_name
			)`, buildTenantModelStatusCondition())

	var rows []tenantLLMSourceRecord
	if err := scoped.Raw(query).Scan(&rows).Error; err != nil {
		return err
	}
	if len(rows) == 0 {
		return nil
	}

	type modelGroup struct {
		providerID string
		instanceID string
		modelName  string
		modelType  int
		status     string
		extra      string
	}

	groups := make(map[string]*modelGroup)
	order := make([]string, 0, len(rows))
	for _, row := range rows {
		instanceID := instanceLookup[row.ProviderID+"\x00"+stripIsToolsFromAPIKey(row.APIKey.String)]
		if instanceID == "" {
			continue
		}
		key := row.ProviderID + "\x00" + instanceID + "\x00" + row.ModelName.String
		group, ok := groups[key]
		if !ok {
			group = &modelGroup{
				providerID: row.ProviderID,
				instanceID: instanceID,
				modelName:  row.ModelName.String,
				status:     modelStatusValue(row.Status.String),
				extra:      extractExtraFromAPIKey(row.APIKey.String),
			}
			groups[key] = group
			order = append(order, key)
		}
		group.modelType |= modelTypeStringToBit[strings.ToLower(strings.TrimSpace(row.ModelType.String))]
	}

	nowMs := time.Now().UnixMilli()
	now := time.Now()
	inserted := 0
	if err := scoped.Transaction(func(tx *gorm.DB) error {
		for _, key := range order {
			group := groups[key]
			if group.status != "active" {
				continue
			}
			id := modelMigrationNewID()
			if err := tx.Exec("INSERT INTO tenant_model (id, model_name, provider_id, instance_id, model_type, status, extra, create_time, create_date, update_time, update_date) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
				id, group.modelName, group.providerID, group.instanceID,
				group.modelType, "active", group.extra, nowMs, now, nowMs, now,
			).Error; err != nil {
				return err
			}
			inserted++
		}
		return nil
	}); err != nil {
		return err
	}

	if inserted > 0 {
		common.Info("Migrated tenant_model records from tenant_llm", zap.Int("count", inserted))
	}
	return nil
}

// buildTenantModelInstanceLookup maps provider_id + canonical api_key to the
// instance id, mirroring TenantModelStage._get_instance_lookup.
func buildTenantModelInstanceLookup(ctx context.Context, db *gorm.DB) (map[string]string, error) {
	var rows []struct {
		ID         string         `gorm:"column:id"`
		ProviderID string         `gorm:"column:provider_id"`
		APIKey     sql.NullString `gorm:"column:api_key"`
	}
	if err := db.Raw("SELECT id, provider_id, api_key FROM tenant_model_instance").Scan(&rows).Error; err != nil {
		return nil, err
	}
	lookup := make(map[string]string, len(rows))
	for _, row := range rows {
		key, err := decryptStoredAPIKey(row.APIKey.String)
		if err != nil {
			return nil, err
		}
		lookup[row.ProviderID+"\x00"+stripIsToolsFromAPIKey(key)] = row.ID
	}
	return lookup, nil
}

// buildTenantModelStatusCondition mirrors TenantModelStage._build_status_condition.
func buildTenantModelStatusCondition() string {
	emptyFactories := emptyLLMFactories()
	if len(emptyFactories) == 0 {
		return "tl.status = '0'"
	}
	sorted := append([]string(nil), emptyFactories...)
	sort.Strings(sorted)
	quoted := make([]string, 0, len(sorted))
	for _, name := range sorted {
		quoted = append(quoted, "'"+strings.ReplaceAll(name, "'", "''")+"'")
	}
	return fmt.Sprintf("(tl.status = '0' OR (tl.status = '1' AND tl.llm_factory IN (%s)))", strings.Join(quoted, ", "))
}

// emptyLLMFactories returns the factory names whose "llm" list is empty in
// conf/llm_factories.json, matching TenantModelStage._get_empty_llm_factories.
func emptyLLMFactories() []string {
	var empty []string
	for _, factory := range loadFactoryLLMInfos() {
		if len(factory.LLM) == 0 {
			empty = append(empty, factory.Name)
		}
	}
	return empty
}

// factoryLLMInfo is one entry of "factory_llm_infos" in conf/llm_factories.json.
type factoryLLMInfo struct {
	Name string       `json:"name"`
	LLM  []factoryLLM `json:"llm"`
}

// factoryLLM is one model declared by a factory. ModelType is either a string or
// an array of strings, so it is decoded lazily.
type factoryLLM struct {
	LLMName   string          `json:"llm_name"`
	ModelType json.RawMessage `json:"model_type"`
	IsTools   bool            `json:"is_tools"`
	MaxTokens json.RawMessage `json:"max_tokens"`
}

// loadFactoryLLMInfos reads and parses conf/llm_factories.json, returning nil when
// the file is missing or unreadable.
func loadFactoryLLMInfos() []factoryLLMInfo {
	path := locateLLMFactoriesFile()
	if path == "" {
		return nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		common.Warn("Failed to read llm_factories.json for model migration", zap.String("path", path), zap.Error(err))
		return nil
	}
	var payload struct {
		FactoryLLMInfos []factoryLLMInfo `json:"factory_llm_infos"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		common.Warn("Failed to parse llm_factories.json for model migration", zap.String("path", path), zap.Error(err))
		return nil
	}
	return payload.FactoryLLMInfos
}

// locateLLMFactoriesFile finds conf/llm_factories.json, in the same directory
// ConfDir resolves (the app bundle's copy, an install beside the binary, or the
// source tree).
func locateLLMFactoriesFile() string {
	path := filepath.Join(utility.ConfDir(), "llm_factories.json")
	if info, err := os.Stat(path); err == nil && !info.IsDir() {
		return path
	}
	return ""
}

// seedAndMergeTenantModels combines the former seed and merge stages into one
// pass. Providers, instances and tenant_model are read in bulk, every
// (provider_id, instance_id, model_name) group is folded into a single row whose
// model_type is the integer OR of its supported bits, and factory declarations
// are added to the same groups. Models absent from tenant_model are inserted
// already folded, so the flat-type to bit conversion can never leave one behind.
func seedAndMergeTenantModels(ctx context.Context, db *gorm.DB) error {
	scoped := db.WithContext(ctx)
	if !scoped.Migrator().HasTable("tenant_model") {
		return nil
	}

	common.Info("Seed/merge: loading tenant_model rows")
	var rows []tenantModelMergeSource
	if err := scoped.Raw(
		"SELECT id, model_name, provider_id, instance_id, model_type, status, extra, create_time, create_date, update_time, update_date FROM tenant_model ORDER BY id",
	).Scan(&rows).Error; err != nil {
		return err
	}
	common.Info("Seed/merge: loaded tenant_model rows", zap.Int("rows", len(rows)))

	extraByName, err := loadTenantModelExtraMap(scoped)
	if err != nil {
		return err
	}
	statusByName, err := loadTenantModelStatusMap(scoped)
	if err != nil {
		return err
	}
	common.Info("Seed/merge: loaded model lookup maps",
		zap.Int("extra", len(extraByName)),
		zap.Int("status", len(statusByName)))

	type tenantModelGroup struct {
		first       tenantModelMergeSource
		supported   int
		unsupported int
		status      string
	}
	groups := make(map[string]*tenantModelGroup, len(rows))
	order := make([]string, 0, len(rows))
	for _, row := range rows {
		key := row.ProviderID + "\x00" + row.InstanceID + "\x00" + row.ModelName.String
		group, ok := groups[key]
		if !ok {
			group = &tenantModelGroup{first: row}
			groups[key] = group
			order = append(order, key)
		}
		bits := mergeTenantModelTypeBits(row.ModelType.String)
		if row.Status.String == "unsupported" {
			group.unsupported |= bits
			continue
		}
		group.supported |= bits
		if group.status == "" {
			group.status = row.Status.String
		}
	}

	seeded := 0
	if scoped.Migrator().HasTable("tenant_model_provider") && scoped.Migrator().HasTable("tenant_model_instance") {
		common.Info("Seed/merge: loading providers and instances")
		providersByName, err := loadAllTenantModelProviders(scoped)
		if err != nil {
			return err
		}
		instancesByProvider, err := loadAllTenantModelInstances(scoped)
		if err != nil {
			return err
		}
		providerCount, instanceCount := 0, 0
		for _, ids := range providersByName {
			providerCount += len(ids)
		}
		for _, instances := range instancesByProvider {
			instanceCount += len(instances)
		}
		common.Info("Seed/merge: loaded providers and instances",
			zap.Int("providers", providerCount),
			zap.Int("instances", instanceCount))
		for _, factory := range loadFactoryLLMInfos() {
			if len(factory.LLM) == 0 {
				continue
			}
			providerName, extraInclude, extraExclude := factoryProviderFilter(factory.Name)
			for _, providerID := range providersByName[providerName] {
				for _, instance := range instancesByProvider[providerID] {
					if !tenantModelInstanceExtraMatches(instance.extra, extraInclude, extraExclude) {
						continue
					}
					for _, llm := range factory.LLM {
						if llm.LLMName == "" {
							continue
						}
						bits := factoryModelTypeBits(llm)
						if bits == 0 {
							continue
						}
						key := providerID + "\x00" + instance.id + "\x00" + llm.LLMName
						group, ok := groups[key]
						if !ok {
							extra := extraByName[llm.LLMName]
							if extra == "" {
								extra = buildFactoryModelExtra(llm)
							}
							status := statusByName[tenantModelStatusKey{providerID, llm.LLMName}]
							if status == "" {
								status = "active"
							}
							group = &tenantModelGroup{
								first: tenantModelMergeSource{
									ModelName:  sql.NullString{String: llm.LLMName, Valid: true},
									ProviderID: providerID,
									InstanceID: instance.id,
									Extra:      sql.NullString{String: extra, Valid: true},
									Status:     sql.NullString{String: status, Valid: true},
								},
								status: status,
							}
							groups[key] = group
							order = append(order, key)
							seeded++
						}
						group.supported |= bits
					}
				}
			}
		}
	}

	common.Info("Seed/merge: grouping finished",
		zap.Int("groups", len(order)),
		zap.Int("seeded_models", seeded))

	nowMs := time.Now().UnixMilli()
	now := time.Now()
	merged := make([]mergedTenantModelRecord, 0, len(order))
	for _, key := range order {
		group := groups[key]
		status := group.status
		if status == "" {
			status = "active"
		}
		if status != "active" {
			continue
		}
		record := mergedTenantModelRecord{
			id:         group.first.ID,
			modelName:  group.first.ModelName,
			providerID: group.first.ProviderID,
			instanceID: group.first.InstanceID,
			modelType:  group.supported &^ group.unsupported,
			status:     status,
			extra:      group.first.Extra,
			createTime: group.first.CreateTime,
			createDate: group.first.CreateDate,
			updateTime: group.first.UpdateTime,
			updateDate: group.first.UpdateDate,
		}
		if !record.createTime.Valid {
			record.createTime = sql.NullInt64{Int64: nowMs, Valid: true}
		}
		if !record.updateTime.Valid {
			record.updateTime = sql.NullInt64{Int64: nowMs, Valid: true}
		}
		if !record.createDate.Valid {
			record.createDate = sql.NullTime{Time: now, Valid: true}
		}
		if !record.updateDate.Valid {
			record.updateDate = sql.NullTime{Time: now, Valid: true}
		}
		merged = append(merged, record)
	}

	if err := scoped.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("DELETE FROM tenant_model").Error; err != nil {
			return err
		}
		return insertMergedTenantModelRows(tx, merged)
	}); err != nil {
		return err
	}

	common.Info("Seeded and merged tenant_model", zap.Int("seeded", seeded), zap.Int("rows", len(merged)))
	return nil
}

type tenantModelSeedInstance struct {
	id    string
	extra string
}

func loadAllTenantModelProviders(db *gorm.DB) (map[string][]string, error) {
	var providers []struct {
		ID           string `gorm:"column:id"`
		ProviderName string `gorm:"column:provider_name"`
	}
	if err := db.Raw("SELECT id, provider_name FROM tenant_model_provider").Scan(&providers).Error; err != nil {
		return nil, err
	}
	result := make(map[string][]string, len(providers))
	for _, provider := range providers {
		result[provider.ProviderName] = append(result[provider.ProviderName], provider.ID)
	}
	return result, nil
}

func loadAllTenantModelInstances(db *gorm.DB) (map[string][]tenantModelSeedInstance, error) {
	var instances []struct {
		ID         string `gorm:"column:id"`
		ProviderID string `gorm:"column:provider_id"`
		Extra      string `gorm:"column:extra"`
	}
	if err := db.Raw("SELECT id, provider_id, extra FROM tenant_model_instance").Scan(&instances).Error; err != nil {
		return nil, err
	}
	result := make(map[string][]tenantModelSeedInstance, len(instances))
	for _, instance := range instances {
		result[instance.ProviderID] = append(result[instance.ProviderID], tenantModelSeedInstance{id: instance.ID, extra: instance.Extra})
	}
	return result, nil
}

// tenantModelInstanceExtraMatches applies the LIKE include/exclude patterns used
// by the SiliconFlow factory split without issuing one query per provider.
func tenantModelInstanceExtraMatches(extra, include, exclude string) bool {
	if include != "" && !strings.Contains(strings.ToLower(extra), strings.ToLower(strings.Trim(include, "%"))) {
		return false
	}
	if exclude != "" && strings.Contains(strings.ToLower(extra), strings.ToLower(strings.Trim(exclude, "%"))) {
		return false
	}
	return true
}

func insertMergedTenantModelRows(tx *gorm.DB, rows []mergedTenantModelRecord) error {
	const batchSize = 200
	totalBatches := (len(rows) + batchSize - 1) / batchSize
	// Emit at most ~20 progress lines so a multi-million-row rewrite does not
	// flood the log, while still always reporting the final batch.
	logEvery := totalBatches / 20
	if logEvery < 1 {
		logEvery = 1
	}
	common.Info("Seed/merge: writing merged rows",
		zap.Int("rows", len(rows)),
		zap.Int("batches", totalBatches),
		zap.Int("batch_size", batchSize))
	for start := 0; start < len(rows); start += batchSize {
		end := start + batchSize
		if end > len(rows) {
			end = len(rows)
		}
		batch := rows[start:end]
		var statement strings.Builder
		statement.WriteString("INSERT INTO tenant_model (id, model_name, provider_id, instance_id, model_type, status, extra, create_time, create_date, update_time, update_date) VALUES ")
		args := make([]any, 0, len(batch)*11)
		for i, row := range batch {
			if i > 0 {
				statement.WriteString(",")
			}
			statement.WriteString("(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)")
			id := row.id
			if id == "" {
				id = modelMigrationNewID()
			}
			args = append(args, id, row.modelName, row.providerID, row.instanceID,
				row.modelType, row.status, row.extra, row.createTime, row.createDate, row.updateTime, row.updateDate)
		}
		if err := tx.Exec(statement.String(), args...).Error; err != nil {
			return err
		}
		batchNo := start/batchSize + 1
		if batchNo%logEvery == 0 || batchNo == totalBatches {
			common.Info("Seed/merge: batch written",
				zap.Int("batch", batchNo),
				zap.Int("batches", totalBatches),
				zap.Int("inserted", end-start),
				zap.Int("total", len(rows)))
		}
	}
	return nil
}

// factoryProviderFilter mirrors the siliconflow special case in
// TenantModelSeedingStage.execute: the intl factory targets SILICONFLOW instances
// whose extra contains "region": "intl", while the global factory excludes them.
func factoryProviderFilter(factoryName string) (providerName, extraInclude, extraExclude string) {
	switch factoryName {
	case "siliconflow_intl":
		return "SILICONFLOW", `%"region": "intl"%`, ""
	case "SILICONFLOW":
		return "SILICONFLOW", "", `%"region": "intl"%`
	default:
		return factoryName, "", ""
	}
}

// factoryModelTypeBits merges every model_type declared for a factory model.
func factoryModelTypeBits(llm factoryLLM) int {
	bits := 0
	for _, name := range factoryLLMModelTypes(llm.ModelType) {
		bits |= modelTypeStringToBit[strings.ToLower(strings.TrimSpace(name))]
	}
	return bits
}

// factoryLLMModelTypes decodes a model_type that is either a string or an array
// of strings, defaulting to "chat" like the Python stage.
func factoryLLMModelTypes(raw json.RawMessage) []string {
	var single string
	if err := json.Unmarshal(raw, &single); err == nil && single != "" {
		return []string{single}
	}
	var list []string
	if err := json.Unmarshal(raw, &list); err == nil && len(list) > 0 {
		return list
	}
	return []string{"chat"}
}

// buildFactoryModelExtra builds the extra JSON stored for a newly seeded model,
// mirroring TenantModelSeedingStage._build_extra.
func buildFactoryModelExtra(llm factoryLLM) string {
	extra := make(map[string]any)
	if llm.IsTools {
		extra["is_tools"] = true
	}
	if len(llm.MaxTokens) > 0 && string(llm.MaxTokens) != "null" {
		var tokens any
		if err := json.Unmarshal(llm.MaxTokens, &tokens); err == nil {
			extra["max_tokens"] = tokens
		}
	}
	if len(extra) == 0 {
		return "{}"
	}
	encoded, err := json.Marshal(extra)
	if err != nil {
		return "{}"
	}
	return string(encoded)
}

func loadTenantModelExtraMap(db *gorm.DB) (map[string]string, error) {
	var rows []struct {
		ModelName string `gorm:"column:model_name"`
		Extra     string `gorm:"column:extra"`
	}
	if err := db.Raw("SELECT model_name, extra FROM tenant_model WHERE extra IS NOT NULL AND extra != '{}'").Scan(&rows).Error; err != nil {
		return nil, err
	}
	result := make(map[string]string, len(rows))
	for _, row := range rows {
		if row.ModelName != "" && row.Extra != "" && row.Extra != "{}" {
			result[row.ModelName] = row.Extra
		}
	}
	return result, nil
}

type tenantModelStatusKey struct {
	providerID string
	modelName  string
}

func loadTenantModelStatusMap(db *gorm.DB) (map[tenantModelStatusKey]string, error) {
	var rows []struct {
		ProviderID string `gorm:"column:provider_id"`
		ModelName  string `gorm:"column:model_name"`
		Status     string `gorm:"column:status"`
	}
	if err := db.Raw("SELECT provider_id, model_name, status FROM tenant_model WHERE status IS NOT NULL AND status != 'unsupported'").Scan(&rows).Error; err != nil {
		return nil, err
	}
	result := make(map[tenantModelStatusKey]string, len(rows))
	for _, row := range rows {
		if row.ProviderID != "" && row.ModelName != "" && row.Status != "" {
			result[tenantModelStatusKey{row.ProviderID, row.ModelName}] = row.Status
		}
	}
	return result, nil
}

// tenantModelMergeSource is one tenant_model row read by the seed/merge stage.
// model_type is read as text because the stage only runs on tables that have not
// been converted to the integer representation yet.
type tenantModelMergeSource struct {
	ID         string         `gorm:"column:id"`
	ModelName  sql.NullString `gorm:"column:model_name"`
	ProviderID string         `gorm:"column:provider_id"`
	InstanceID string         `gorm:"column:instance_id"`
	ModelType  sql.NullString `gorm:"column:model_type"`
	Status     sql.NullString `gorm:"column:status"`
	Extra      sql.NullString `gorm:"column:extra"`
	CreateTime sql.NullInt64  `gorm:"column:create_time"`
	CreateDate sql.NullTime   `gorm:"column:create_date"`
	UpdateTime sql.NullInt64  `gorm:"column:update_time"`
	UpdateDate sql.NullTime   `gorm:"column:update_date"`
}

// mergedTenantModelRecord is one folded tenant_model row written back by the
// seed/merge stage.
type mergedTenantModelRecord struct {
	id         string
	modelName  sql.NullString
	providerID string
	instanceID string
	modelType  int
	status     string
	extra      sql.NullString
	createTime sql.NullInt64
	createDate sql.NullTime
	updateTime sql.NullInt64
	updateDate sql.NullTime
}

// mergeTenantModelTypeBits maps a stored model_type to its bit. Legacy rows hold
// a model type name, while rows written by an earlier pass already hold the
// merged integer, so numeric text is accepted as well.
func mergeTenantModelTypeBits(raw string) int {
	trimmed := strings.TrimSpace(raw)
	if bit, ok := modelTypeStringToBit[strings.ToLower(trimmed)]; ok {
		return bit
	}
	if value, err := strconv.Atoi(trimmed); err == nil {
		return value
	}
	return 0
}

// Model id normalization ports ModelIdConfigStage.

var modelIDStringColumns = map[string][]string{
	"tenant":        {"llm_id", "embd_id", "asr_id", "img2txt_id", "rerank_id", "tts_id", "ocr_id", "decision_id", "scoring_id"},
	"user_tenant":   {"scoring_id"},
	"knowledgebase": {"embd_id"},
	"dialog":        {"llm_id", "rerank_id", "decision_id"},
	"memory":        {"embd_id", "llm_id"},
}

var modelIDJSONColumns = map[string][]string{
	"knowledgebase":          {"parser_config"},
	"document":               {"parser_config"},
	"search":                 {"search_config"},
	"user_canvas":            {"dsl"},
	"canvas_template":        {"dsl"},
	"user_canvas_version":    {"dsl"},
	"api_4_conversation":     {"dsl"},
	"pipeline_operation_log": {"dsl"},
	"connector":              {"config"},
}

var modelIDFieldSet = map[string]bool{
	"llm_id":          true,
	"embd_id":         true,
	"embedding_model": true,
	"rerank_id":       true,
	"asr_id":          true,
	"img2txt_id":      true,
	"tts_id":          true,
	"ocr_id":          true,
	"decision_id":     true,
	"scoring_id":      true,
}

var searchConfigModelIDFieldSet = map[string]bool{"chat_id": true}

// normalizeModelID rewrites "<model>@<provider>" into "<model>@default@<provider>".
// Values that are not exactly two non-empty parts are returned unchanged.
func normalizeModelID(value string) (string, bool) {
	parts := strings.Split(value, "@")
	if len(parts) != 2 {
		return value, false
	}
	modelName, providerName := parts[0], parts[1]
	if modelName == "" || providerName == "" {
		return value, false
	}
	return modelName + "@default@" + providerName, true
}

// normalizeModelIDConfig recursively normalizes model id fields inside a decoded
// JSON document, mirroring ModelIdConfigStage.normalize_config.
func normalizeModelIDConfig(value any, path []string) (any, bool) {
	switch typed := value.(type) {
	case map[string]any:
		changed := false
		normalized := make(map[string]any, len(typed))
		for key, item := range typed {
			keyPath := append(append([]string{}, path...), key)
			shouldNormalize := modelIDFieldSet[key] || (searchConfigModelIDFieldSet[key] && slices.Contains(path, "search_config"))
			if shouldNormalize {
				if str, ok := item.(string); ok {
					normalizedValue, itemChanged := normalizeModelID(str)
					normalized[key] = normalizedValue
					changed = changed || itemChanged
					continue
				}
				normalized[key] = item
				continue
			}
			normalizedItem, itemChanged := normalizeModelIDConfig(item, keyPath)
			normalized[key] = normalizedItem
			changed = changed || itemChanged
		}
		return normalized, changed
	case []any:
		changed := false
		normalized := make([]any, len(typed))
		for index, item := range typed {
			indexPath := append(append([]string{}, path...), strconv.Itoa(index))
			normalizedItem, itemChanged := normalizeModelIDConfig(item, indexPath)
			normalized[index] = normalizedItem
			changed = changed || itemChanged
		}
		return normalized, changed
	default:
		return value, false
	}
}

// normalizeStoredModelIDs rewrites stored model ids across the tables listed by
// ModelIdConfigStage.
func normalizeStoredModelIDs(ctx context.Context, db *gorm.DB) error {
	scoped := db.WithContext(ctx)
	for _, table := range sortedTableNames(modelIDStringColumns) {
		if !scoped.Migrator().HasTable(table) {
			continue
		}
		for _, column := range modelIDStringColumns[table] {
			exists, err := columnExists(ctx, scoped, table, column)
			if err != nil {
				return err
			}
			if !exists {
				continue
			}
			if err := normalizeModelIDStringColumn(ctx, scoped, table, column); err != nil {
				return err
			}
		}
	}
	for _, table := range sortedTableNames(modelIDJSONColumns) {
		if !scoped.Migrator().HasTable(table) {
			continue
		}
		for _, column := range modelIDJSONColumns[table] {
			exists, err := columnExists(ctx, scoped, table, column)
			if err != nil {
				return err
			}
			if !exists {
				continue
			}
			if err := normalizeModelIDJSONColumn(ctx, scoped, table, column); err != nil {
				return err
			}
		}
	}
	return nil
}

// sortedTableNames returns a stable ordering so the migration is deterministic.
func sortedTableNames(columns map[string][]string) []string {
	return slices.Sorted(maps.Keys(columns))
}

func normalizeModelIDStringColumn(ctx context.Context, db *gorm.DB, table, column string) error {
	var rows []struct {
		ID    string         `gorm:"column:id"`
		Value sql.NullString `gorm:"column:value"`
	}
	query := fmt.Sprintf("SELECT id AS id, `%s` AS value FROM `%s` WHERE `%s` IS NOT NULL AND `%s` LIKE '%%@%%'", column, table, column, column)
	if err := db.Raw(query).Scan(&rows).Error; err != nil {
		return err
	}

	updates := make(map[string]string)
	for _, row := range rows {
		if !row.Value.Valid || row.Value.String == "" {
			continue
		}
		if normalized, changed := normalizeModelID(row.Value.String); changed {
			updates[row.ID] = normalized
		}
	}
	return applyModelIDUpdates(ctx, db, table, column, updates)
}

func normalizeModelIDJSONColumn(ctx context.Context, db *gorm.DB, table, column string) error {
	var rows []struct {
		ID    string         `gorm:"column:id"`
		Value sql.NullString `gorm:"column:value"`
	}
	query := fmt.Sprintf("SELECT id AS id, `%s` AS value FROM `%s` WHERE `%s` IS NOT NULL AND `%s` != ''", column, table, column, column)
	if err := db.Raw(query).Scan(&rows).Error; err != nil {
		return err
	}

	updates := make(map[string]string)
	for _, row := range rows {
		var decoded any
		if err := json.Unmarshal([]byte(row.Value.String), &decoded); err != nil {
			continue
		}
		normalized, changed := normalizeModelIDConfig(decoded, []string{column})
		if !changed {
			continue
		}
		encoded, err := json.Marshal(normalized)
		if err != nil {
			continue
		}
		updates[row.ID] = string(encoded)
	}
	return applyModelIDUpdates(ctx, db, table, column, updates)
}

func applyModelIDUpdates(ctx context.Context, db *gorm.DB, table, column string, updates map[string]string) error {
	if len(updates) == 0 {
		return nil
	}
	statement := fmt.Sprintf("UPDATE `%s` SET `%s` = ? WHERE id = ?", table, column)
	return db.Transaction(func(tx *gorm.DB) error {
		for id, value := range updates {
			if err := tx.Exec(statement, value, id).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

// Tenant model id population ports TenantModelIdMigrationStage.

type tenantModelIDField struct {
	tenantIDColumn string
	legacyColumn   string
	modelType      string
}

var tenantModelIDFields = map[string][]tenantModelIDField{
	"tenant": {
		{"tenant_llm_id", "llm_id", "chat"},
		{"tenant_embd_id", "embd_id", "embedding"},
		{"tenant_asr_id", "asr_id", "speech2text"},
		{"tenant_img2txt_id", "img2txt_id", "image2text"},
		{"tenant_rerank_id", "rerank_id", "rerank"},
		{"tenant_tts_id", "tts_id", "tts"},
		{"tenant_ocr_id", "ocr_id", "ocr"},
	},
	"knowledgebase": {
		{"tenant_embd_id", "embd_id", "embedding"},
	},
	"dialog": {
		{"tenant_llm_id", "llm_id", "chat"},
		{"tenant_rerank_id", "rerank_id", "rerank"},
	},
	"memory": {
		{"tenant_embd_id", "embd_id", "embedding"},
		{"tenant_llm_id", "llm_id", "chat"},
	},
}

type tenantModelLookupKey struct {
	tenantID  string
	modelName string
	instance  string
	provider  string
	modelType string
}

// populateTenantModelIDColumns ports TenantModelIdMigrationStage: it ensures the
// tenant_*_id columns exist and fills them from the legacy *_id columns by
// resolving the referenced tenant_model row.
func populateTenantModelIDColumns(ctx context.Context, db *gorm.DB) error {
	scoped := db.WithContext(ctx)
	for _, table := range []string{"tenant_model", "tenant_model_provider", "tenant_model_instance"} {
		if !scoped.Migrator().HasTable(table) {
			return nil
		}
	}

	for _, table := range sortedTenantModelIDTables() {
		if !scoped.Migrator().HasTable(table) {
			continue
		}
		for _, field := range tenantModelIDFields[table] {
			exists, err := columnExists(ctx, scoped, table, field.tenantIDColumn)
			if err != nil {
				return err
			}
			if !exists {
				if err := ensureTenantModelIDColumn(ctx, scoped, table, field.tenantIDColumn); err != nil {
					return err
				}
			}
		}
	}

	lookup, err := buildTenantModelLookup(ctx, scoped)
	if err != nil {
		return err
	}
	if len(lookup) == 0 {
		return nil
	}

	total := 0
	for _, table := range sortedTenantModelIDTables() {
		if !scoped.Migrator().HasTable(table) {
			continue
		}
		var fields []tenantModelIDField
		for _, field := range tenantModelIDFields[table] {
			tenantColumnExists, err := columnExists(ctx, scoped, table, field.tenantIDColumn)
			if err != nil {
				return err
			}
			legacyColumnExists, err := columnExists(ctx, scoped, table, field.legacyColumn)
			if err != nil {
				return err
			}
			if !tenantColumnExists || !legacyColumnExists {
				continue
			}
			fields = append(fields, field)
		}
		if len(fields) == 0 {
			continue
		}
		updated, err := populateTenantModelIDTable(scoped, table, fields, lookup)
		if err != nil {
			return err
		}
		total += updated
	}

	if total > 0 {
		common.Info("Populated tenant model id columns", zap.Int("rows", total))
	}
	return nil
}

func sortedTenantModelIDTables() []string {
	return slices.Sorted(maps.Keys(tenantModelIDFields))
}

func ensureTenantModelIDColumn(ctx context.Context, db *gorm.DB, table, column string) error {
	common.Info("Adding tenant model id column", zap.String("table", table), zap.String("column", column))
	statement := fmt.Sprintf("ALTER TABLE `%s` ADD COLUMN `%s` VARCHAR(%d) NULL", table, column, common.GroupModelRefWidth)
	return db.Exec(statement).Error
}

// A composite reference names a specific instance. A name-only match can
// select another provider's credentials before model permissions are migrated.
func buildTenantModelLookup(ctx context.Context, db *gorm.DB) (map[tenantModelLookupKey]string, error) {
	var rows []struct {
		ID           string `gorm:"column:id"`
		ModelName    string `gorm:"column:model_name"`
		ModelType    int    `gorm:"column:model_type"`
		TenantID     string `gorm:"column:tenant_id"`
		ProviderName string `gorm:"column:provider_name"`
		InstanceName string `gorm:"column:instance_name"`
		Active       bool   `gorm:"column:active"`
	}
	if err := db.WithContext(ctx).Raw(`
		SELECT tm.id AS id, tm.model_name AS model_name, tm.model_type AS model_type,
		       tmp.tenant_id AS tenant_id, tmp.provider_name AS provider_name, tmi.instance_name AS instance_name,
		       (tm.status = 'active' AND tmi.status = 'active') AS active
		FROM tenant_model tm
		INNER JOIN tenant_model_provider tmp ON tm.provider_id = tmp.id
		INNER JOIN tenant_model_instance tmi ON tm.instance_id = tmi.id AND tmi.provider_id = tmp.id`).Scan(&rows).Error; err != nil {
		return nil, err
	}

	lookup := make(map[tenantModelLookupKey]string)
	for _, row := range rows {
		for typeName, typeBit := range modelTypeStringToBit {
			if row.ModelType&typeBit != 0 {
				key := tenantModelLookupKey{row.TenantID, row.ModelName, row.InstanceName, strings.ToLower(row.ProviderName), typeName}
				if _, duplicate := lookup[key]; duplicate || !row.Active {
					lookup[key] = ""
				} else {
					lookup[key] = row.ID
				}
			}
		}
	}
	return lookup, nil
}

// Read and resolve all model columns for a row together, then write the row
// once. MySQL stages a bounded page on the same connection as the joined update.
func populateTenantModelIDTable(db *gorm.DB, table string, fields []tenantModelIDField, lookup map[tenantModelLookupKey]string) (int, error) {
	if db.Dialector.Name() != "mysql" {
		return populateTenantModelIDPages(db, table, fields, lookup, "", "")
	}

	// These resource tables also need their new owner column populated.
	// Folding that backfill into the model-ID write avoids logging the same
	// large resource row a second time.
	var ownerExpr string
	migrator := db.Migrator()
	for _, resource := range resourceUserIDColumns {
		if resource.table != table || !resource.hasSourceColumns(migrator) {
			continue
		}
		if err := resource.ensureUserIDColumn(migrator); err != nil {
			return 0, err
		}
		ownerExpr = resource.ownerExpression()
		break
	}

	const staging = "ragflow_model_id_migration"
	var updated int
	err := db.Connection(func(conn *gorm.DB) (err error) {
		if err = conn.Exec("DROP TEMPORARY TABLE IF EXISTS " + staging).Error; err != nil {
			return err
		}
		columns := []string{"id"}
		for _, field := range fields {
			columns = append(columns, field.tenantIDColumn)
		}
		if ownerExpr != "" {
			columns = append(columns, "user_id")
		}
		if err = conn.Exec("CREATE TEMPORARY TABLE " + staging + " (PRIMARY KEY (id)) AS SELECT " +
			strings.Join(columns, ", ") + " FROM " + table + " WHERE 1 = 0").Error; err != nil {
			return err
		}
		defer func() {
			dropErr := conn.Exec("DROP TEMPORARY TABLE " + staging).Error
			if err == nil {
				err = dropErr
			}
		}()
		updated, err = populateTenantModelIDPages(conn, table, fields, lookup, staging, ownerExpr)
		return err
	})
	return updated, err
}

func populateTenantModelIDPages(db *gorm.DB, table string, fields []tenantModelIDField, lookup map[tenantModelLookupKey]string, staging, ownerExpr string) (int, error) {
	tenantIDColumn := "tenant_id"
	if table == "tenant" {
		tenantIDColumn = "id"
	}
	columns := []string{"id", tenantIDColumn}
	conditions := make([]string, 0, len(fields))
	var assignments []string
	for _, field := range fields {
		condition := fmt.Sprintf("(%s IS NULL OR %s = '' OR LENGTH(%s) <> 32) AND %s IS NOT NULL AND %s <> ''",
			field.tenantIDColumn, field.tenantIDColumn, field.tenantIDColumn, field.legacyColumn, field.legacyColumn)
		conditions = append(conditions, "("+condition+")")
		columns = append(columns, field.tenantIDColumn, "CASE WHEN "+condition+" THEN "+field.legacyColumn+" ELSE NULL END")
		assignments = append(assignments, "target."+field.tenantIDColumn+" = staged."+field.tenantIDColumn)
	}

	if ownerExpr != "" {
		condition := missingResourceUserID(ownerExpr)
		conditions = append(conditions, "("+condition+")")
		columns = append(columns, "user_id", "CASE WHEN "+condition+" THEN "+ownerExpr+" ELSE NULL END")
		assignments = append(assignments, "target.user_id = staged.user_id")
	}

	const batchSize = 256
	limit := batchSize
	if staging != "" {
		limit = 2000
	}
	query := "SELECT " + strings.Join(columns, ", ") + " FROM " + table + " WHERE (" + strings.Join(conditions, " OR ") + ")"
	lastID := ""
	updated := 0
	for {
		pageQuery := query
		var args []any
		if lastID != "" {
			pageQuery += " AND id > ?"
			args = append(args, lastID)
		}
		pageQuery += " ORDER BY id LIMIT ?"
		args = append(args, limit)
		rows, err := db.Raw(pageQuery, args...).Rows()
		if err != nil {
			return updated, err
		}
		var changes []map[string]any
		read := 0
		for rows.Next() {
			var id string
			var tenantID sql.NullString
			current := make([]sql.NullString, len(fields))
			legacy := make([]sql.NullString, len(fields))
			dest := []any{&id, &tenantID}
			for i := range fields {
				dest = append(dest, &current[i], &legacy[i])
			}
			var owner, newOwner sql.NullString
			if ownerExpr != "" {
				dest = append(dest, &owner, &newOwner)
			}
			if err := rows.Scan(dest...); err != nil {
				rows.Close()
				return updated, err
			}
			read++
			lastID = id
			values := map[string]any{"id": id}
			changed := false
			for i, field := range fields {
				var value any
				if current[i].Valid {
					value = current[i].String
				}
				if legacy[i].Valid {
					resolved := resolveTenantModelID(lookup, tenantID.String, legacy[i].String, field.modelType)
					if !current[i].Valid || resolved != current[i].String {
						changed = true
						value = resolved
					}
				}
				values[field.tenantIDColumn] = value
			}
			if ownerExpr != "" {
				if owner.Valid {
					values["user_id"] = owner.String
				} else {
					values["user_id"] = nil
				}
				if newOwner.Valid {
					changed = true
					values["user_id"] = newOwner.String
				}
			}
			if changed {
				changes = append(changes, values)
			}
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return updated, err
		}
		if len(changes) > 0 {
			if err := db.Transaction(func(tx *gorm.DB) error {
				var result *gorm.DB
				if staging != "" {
					if err := tx.Exec("DELETE FROM " + staging).Error; err != nil {
						return err
					}
					if err := tx.Table(staging).Create(&changes).Error; err != nil {
						return err
					}
					result = tx.Exec("UPDATE " + table + " AS target JOIN " + staging +
						" AS staged ON target.id = staged.id SET " + strings.Join(assignments, ", "))
				} else {
					ids := make([]string, 0, len(changes))
					values := make(map[string]any, len(fields))
					for _, change := range changes {
						ids = append(ids, change["id"].(string))
					}
					for _, field := range fields {
						var expression strings.Builder
						expression.WriteString("CASE id")
						var params []any
						for _, change := range changes {
							expression.WriteString(" WHEN ? THEN ?")
							params = append(params, change["id"], change[field.tenantIDColumn])
						}
						expression.WriteString(" ELSE ? END")
						params = append(params, clause.Column{Name: field.tenantIDColumn})
						values[field.tenantIDColumn] = gorm.Expr(expression.String(), params...)
					}
					result = tx.Table(table).Where("id IN ?", ids).UpdateColumns(values)
				}
				if result.Error != nil {
					return fmt.Errorf("update %s model IDs: %w", table, result.Error)
				}
				updated += int(result.RowsAffected)
				return nil
			}); err != nil {
				return updated, err
			}
		}
		if read < limit {
			return updated, nil
		}
	}
}

func resolveTenantModelID(lookup map[tenantModelLookupKey]string, tenantID, modelName, modelType string) string {
	name, instance, provider, err := common.ParseCompositeModelName(modelName)
	if err != nil || name == "" || instance == "" || provider == "" {
		return ""
	}
	return lookup[tenantModelLookupKey{tenantID, name, instance, strings.ToLower(provider), modelType}]
}

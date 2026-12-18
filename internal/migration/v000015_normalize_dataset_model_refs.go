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
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"go.uber.org/zap"
	"gorm.io/gorm"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
)

func init() {
	register("Normalize dataset model references", normalizeDatasetModelRefs)
}

type datasetModelRow struct {
	ID, TenantID, EmbdID, TenantEmbdID      string
	LLMID, TenantLLMID                      string
	ParserID, PipelineID, PipelineVersionID string
	ParserConfig                            *string
}

type datasetModelRef struct {
	tenant, value string
	kind          entity.ModelType
}

type datasetModelMigration struct {
	models    map[datasetModelRef]string
	pipelines map[[2]string]map[string]bool
}

func normalizeDatasetModelRefs(ctx context.Context, db *gorm.DB) error {
	db = db.WithContext(ctx)
	for _, table := range []string{"knowledgebase", "tenant_model", "tenant_model_provider", "tenant_model_instance"} {
		if !db.Migrator().HasTable(table) {
			return nil
		}
	}
	if err := prepareDatasetModels(db); err != nil {
		return fmt.Errorf("prepare dataset models: %w", err)
	}
	m := datasetModelMigration{
		models:    make(map[datasetModelRef]string),
		pipelines: make(map[[2]string]map[string]bool),
	}
	// The baseline moved tenant-wide settings onto the owner's membership.
	// A stale name there takes precedence over a usable role default.
	if db.Migrator().HasTable("user_tenant") {
		owners := db.Table("user_tenant").Select("id, tenant_id, embd_id, tenant_embd_id, llm_id, tenant_llm_id").
			Where("(role = ? OR user_id = tenant_id) AND (embd_id LIKE ? OR llm_id LIKE ?)", "owner", "%@%", "%@%")
		if err := m.migrateRows(db, owners, "user_tenant"); err != nil {
			return err
		}
	}
	kbs := db.Table("knowledgebase").Select("id, tenant_id, embd_id, tenant_embd_id, parser_id, pipeline_id, pipeline_version_id, parser_config")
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
		docs = docs.Where("CAST(document.parser_config AS TEXT) LIKE ?", "%llm_id%")
	} else {
		docs = docs.Where("document.parser_config LIKE ?", "%llm_id%")
	}
	return m.migrateRows(db, docs, "document")
}

func (m *datasetModelMigration) migrateRows(db, query *gorm.DB, table string) error {
	var rows []datasetModelRow
	return query.FindInBatches(&rows, 200, func(*gorm.DB, int) error {
		return db.Transaction(func(tx *gorm.DB) error {
			for _, row := range rows {
				if err := m.migrateRow(tx, table, row); err != nil {
					return fmt.Errorf("normalize %s %s model references: %w", table, row.ID, err)
				}
			}
			return nil
		})
	}).Error
}

func (m *datasetModelMigration) migrateRow(db *gorm.DB, table string, row datasetModelRow) error {
	updates := make(map[string]any)
	if table == "knowledgebase" {
		id, err := m.resolvePair(db, datasetModelRef{row.TenantID, row.EmbdID, entity.ModelTypeEmbedding}, row.TenantEmbdID, row.ID)
		if err != nil {
			return err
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
				return err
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
	if row.ParserConfig != nil && strings.Contains(*row.ParserConfig, "llm_id") {
		cfg, ok := dao.DecodeMigrationParserConfig(row.ParserConfig)
		if !ok {
			common.Warn("Skipping malformed parser_config", zap.String("table", table), zap.String("row_id", row.ID))
		} else {
			changed, err := m.normalizeExtractor(db, row, cfg)
			if err != nil {
				return err
			}
			if changed {
				updates["parser_config"] = cfg
			}
		}
	}
	if len(updates) == 0 {
		return nil
	}
	return db.Table(table).Where("id = ?", row.ID).Updates(updates).Error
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
		common.Warn("Unresolved dataset model", zap.String("row_id", rowID), zap.String("type", ref.kind.String()))
		return "", nil
	}
	if stored != "" && stored != ref.value && stored != id {
		// The model type merge replaced the original IDs. Repair dangling
		// references, but keep live choices and group references.
		if !common.IsUUID(stored) || common.IsUUID(ref.value) {
			return "", nil
		}
		var previous struct{ ModelName, TenantID string }
		result := db.Table("tenant_model AS m").Select("m.model_name, p.tenant_id").
			Joins("LEFT JOIN tenant_model_provider AS p ON p.id=m.provider_id").
			Where("m.id = ?", stored).Limit(1).Find(&previous)
		if result.Error != nil {
			return "", result.Error
		}
		// An older backfill guessed by name within the current tenant even
		// when the reference explicitly identified a different source.
		name, source := splitDatasetModelSource(ref.value)
		model, _, _, err := common.ParseCompositeModelName(name)
		if err != nil {
			return "", err
		}
		localFallback := source != "" && source != ref.tenant && previous.TenantID == ref.tenant && previous.ModelName == model
		if result.RowsAffected != 0 && !localFallback {
			common.Warn("Conflicting dataset model", zap.String("row_id", rowID), zap.String("type", ref.kind.String()))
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
	q := db.Table("tenant_model AS m").
		Joins("JOIN tenant_model_provider AS p ON p.id = m.provider_id").
		Joins("JOIN tenant_model_instance AS i ON i.id = m.instance_id AND i.provider_id = p.id").
		Where("p.tenant_id = ? AND p.user_id = ?", ref.tenant, userID).
		Where("(m.model_type & ?) <> 0", ref.kind)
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
	if len(matches) != 1 || matches[0].Status != "active" || matches[0].InstanceStatus != "active" {
		return "", nil
	}
	return matches[0].ID, nil
}

// Only move the flat selection when there is one unambiguous target. Explicit
// node and published pipeline choices take precedence over inherited settings.
func (m *datasetModelMigration) normalizeExtractor(db *gorm.DB, row datasetModelRow, cfg entity.JSONMap) (bool, error) {
	flat, _ := cfg["llm_id"].(string)
	targets, err := m.extractors(db, row)
	if err != nil {
		return false, err
	}
	changed := false
	for key, configured := range targets {
		node, ok := cfg[key].(map[string]any)
		if !ok && cfg[key] != nil {
			continue
		}
		value, ok := node["llm_id"].(string)
		if !ok && node["llm_id"] != nil {
			continue
		}
		inherited := value == ""
		if inherited {
			if len(targets) != 1 || flat == "" {
				continue
			}
			if configured {
				// Keep the published choice on the canvas. ApplyKB reads the
				// flat value first and would copy it into empty document nodes.
				delete(cfg, "llm_id")
				delete(node, "llm_id")
				return true, nil
			}
			value = flat
		}
		id := value
		if _, group := common.ParseGroupModelRef(value); inherited || (!group && !common.IsUUID(value)) {
			id, err = m.modelID(db, datasetModelRef{row.TenantID, value, entity.ModelTypeChat})
			if err != nil {
				return false, err
			}
			if id == "" {
				common.Warn("Unresolved extractor model", zap.String("row_id", row.ID), zap.String("component", key))
				continue
			}
		}
		if node["llm_id"] != id {
			if node == nil {
				node = make(map[string]any)
				cfg[key] = node
			}
			node["llm_id"] = id
			changed = true
		}
		// ApplyKB reads the flat value first. A single explicit selection
		// must also win when the user picked a different model.
		if len(targets) == 1 && flat != "" {
			delete(cfg, "llm_id")
			changed = true
		}
	}
	return changed, nil
}

// Each value records whether the canvas already supplies its own model.
func (m *datasetModelMigration) extractors(db *gorm.DB, row datasetModelRow) (map[string]bool, error) {
	if row.PipelineID == "" {
		key := dao.BuiltinIngestionExtractorNode(row.ParserID)
		if key == "" {
			return nil, nil
		}
		return map[string]bool{key: false}, nil
	}
	key := [2]string{row.PipelineID, row.PipelineVersionID}
	if nodes, ok := m.pipelines[key]; ok {
		return nodes, nil
	}
	raw, _, err := dao.LoadCanvasVersionDSL(db.Statement.Context, db, row.PipelineID, row.PipelineVersionID)
	if errors.Is(err, dao.ErrPipelineVersionMissing) {
		m.pipelines[key] = nil
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var dsl map[string]any
	if err := json.Unmarshal(raw, &dsl); err != nil {
		return nil, err
	}
	if inner, ok := dsl["dsl"].(map[string]any); ok {
		dsl = inner
	}
	nodes := make(map[string]bool)
	components, _ := dsl["components"].(map[string]any)
	for id, raw := range components {
		component, _ := raw.(map[string]any)
		obj, _ := component["obj"].(map[string]any)
		name, _ := obj["component_name"].(string)
		if common.IsExtractorComponent(id, name) {
			params, _ := obj["params"].(map[string]any)
			nodes[id] = params["llm_id"] != nil && params["llm_id"] != ""
		}
	}
	m.pipelines[key] = nodes
	return nodes, nil
}

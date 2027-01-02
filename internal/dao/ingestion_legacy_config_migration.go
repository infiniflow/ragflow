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
	"encoding/json"
	"fmt"
	"strings"

	"go.uber.org/zap"
	"gorm.io/gorm"

	"ragflow/internal/common"
	"ragflow/internal/entity"
	"ragflow/internal/migration/progress"
)

// ingestionLegacyConfigMarker is the system_settings key that records this
// step's own progress. It is deliberately not the shared migration version:
// the steps that follow this one in the chain (agent session versions at
// v1.0.0.6, the license cleanup at v1.0.0.8) record their targets on every
// boot, so a shared marker cannot say "rows are still unconverted" without
// being overwritten in the same run.
const ingestionLegacyConfigMarker = "mysql_migration.ingestion_legacy_configs"

// ingestionLegacyConfigTargetVersion is the version this step records in its own
// marker once every knowledgebase and document row converted.
const ingestionLegacyConfigTargetVersion = "v1.0.0.2"

// ingestionConfigRowIDLogLimit bounds how many unconverted row IDs one warning
// line carries.
const ingestionConfigRowIDLogLimit = 20

// migrateIngestionLegacyConfigs normalizes ingestion component params that were
// stored by Python or by early Go builds. It covers both the top-level flat
// keys (including rows a previous cleanup-only marker skipped) and the legacy
// keys inside Extractor / TitleChunker / TokenChunker nodes. Custom canvas DSLs
// are normalized in user_canvas and user_canvas_version because those rows, not
// the parser_config snapshot, are the source of truth for custom pipelines.
// Parser config and canvas rows that cannot be parsed or normalized are logged
// and skipped. A knowledgebase or document row that stays unconverted keeps the
// Python shape the Go API cannot read, so the step does not record completion
// while any remain: the next start retries, which is idempotent for the rows
// that already converted. Canvas rows are user-authored and never hold the
// completion back. Completion is recorded in ingestionLegacyConfigMarker rather
// than the shared migration version, so the retry survives the later steps of
// the same chain advancing that shared version.
func migrateIngestionLegacyConfigs(ctx context.Context, db *gorm.DB) error {
	version, err := getDatabaseMigrationVersion(ctx, db, ingestionLegacyConfigMarker)
	if err != nil {
		return err
	}
	if shouldSkipMigration(version, ingestionLegacyConfigTargetVersion) {
		return nil
	}

	found := false
	var skipped []string
	for _, target := range []struct {
		table string
		model any
	}{
		{"knowledgebase", &entity.Knowledgebase{}},
		{"document", &entity.Document{}},
	} {
		if !db.WithContext(ctx).Migrator().HasTable(target.model) {
			continue
		}
		found = true
		count, skippedRows, err := migrateIngestionParserConfigRows(ctx, db, target.model, target.table, true)
		if err != nil {
			return fmt.Errorf("migrate %s legacy ingestion config: %w", target.table, err)
		}
		skipped = append(skipped, skippedRows...)
		common.Info("Normalized legacy ingestion parser configs",
			zap.String("table", target.table),
			zap.String("version", ingestionLegacyConfigTargetVersion),
			zap.Int("rows", count))
	}
	for _, target := range []struct {
		table string
		model any
	}{
		{"user_canvas", &entity.UserCanvas{}},
		{"user_canvas_version", &entity.UserCanvasVersion{}},
	} {
		if !db.WithContext(ctx).Migrator().HasTable(target.model) {
			continue
		}
		found = true
		count, err := migrateCanvasDSLRows(ctx, db, target.model, target.table)
		if err != nil {
			return fmt.Errorf("migrate %s legacy ingestion config: %w", target.table, err)
		}
		common.Info("Normalized legacy ingestion canvas DSLs",
			zap.String("table", target.table),
			zap.String("version", ingestionLegacyConfigTargetVersion),
			zap.Int("rows", count))
	}
	if !found {
		return nil
	}
	if len(skipped) > 0 {
		// These rows still carry the Python shape the Go API cannot read, so
		// completion must not be recorded: the next start retries the pass, which
		// is idempotent for the rows that already converted. Startup is not failed
		// over it, so a row that stays malformed is retried on every start. The
		// marker is this step's own, so the retry is not lost when a later step in
		// the same chain records its higher shared version.
		sample := skipped
		if len(sample) > ingestionConfigRowIDLogLimit {
			sample = sample[:ingestionConfigRowIDLogLimit]
		}
		common.Warn("Legacy ingestion config normalization left rows unconverted; version not recorded so the next start retries",
			zap.Int("rows", len(skipped)),
			zap.Int("row_ids_shown", len(sample)),
			zap.Strings("row_ids", sample))
		return nil
	}
	return setDatabaseMigrationVersionForMarker(ctx, db, ingestionLegacyConfigMarker, ingestionLegacyConfigTargetVersion)
}

type canvasDSLMigrationRow struct {
	ID  string  `gorm:"column:id"`
	DSL *string `gorm:"column:dsl"`
}

// migrateCanvasDSLRows normalizes one canvas table. A row whose DSL is not
// valid JSON or that the normalizer cannot convert is logged and skipped:
// canvas DSLs are user-authored and are not schema-validated on save, so one
// bad row must not block the upgrade for every tenant. The row keeps its
// legacy shape, which the frontend fallback still reads and re-saves in the
// modular format.
func migrateCanvasDSLRows(ctx context.Context, db *gorm.DB, model any, table string) (int, error) {
	count := 0
	var rows []canvasDSLMigrationRow
	query := db.WithContext(ctx).Model(model).Select("id", "dsl").Order("id")
	if db.Dialector.Name() == "mysql" {
		// Only the supported component kinds can change. Match their names
		// anywhere in the raw DSL to cover nested DSLs, IDs and graph labels.
		// Keep Unicode escapes and malformed/non-object JSON for the existing
		// Go decoder. Project NULL for other rows so paging and progress
		// still use the primary key without transferring large unrelated DSLs.
		query = query.Select(`id, CASE WHEN
			LOCATE(?, BINARY dsl) > 0 OR LOCATE(?, BINARY dsl) > 0
			OR LOCATE(?, BINARY dsl) > 0 OR LOCATE(?, BINARY dsl) > 0
			OR LOCATE(?, BINARY dsl) > 0 OR LEFT(LTRIM(dsl), 1) <> '{'
			OR JSON_VALID(dsl) = 0 THEN dsl END AS dsl`,
			common.ComponentNameExtractor, common.ComponentNameTitleChunker,
			common.ComponentNameManualChunker, common.ComponentNameTokenChunker, `\u`)
	}
	result := progress.FindInBatches(query, table, &rows, parserConfigMigrationBatchSize, func(batchDB *gorm.DB, _ int) error {
		var changedRows int64
		err := batchDB.Transaction(func(tx *gorm.DB) error {
			updates := make([]ingestionConfigUpdate, 0, len(rows))
			batchBytes := 0
			flush := func() error {
				updated, err := updateIngestionConfigs(tx, model, "dsl", updates)
				if err != nil {
					return err
				}
				changedRows += updated
				updates = updates[:0]
				batchBytes = 0
				return nil
			}
			for _, row := range rows {
				if row.DSL == nil || strings.TrimSpace(*row.DSL) == "" {
					continue
				}
				var dsl map[string]any
				if err := json.Unmarshal([]byte(*row.DSL), &dsl); err != nil {
					common.Warn("Skipping canvas DSL that is not valid JSON",
						zap.String("table", table),
						zap.String("row_id", row.ID),
						zap.Error(err))
					continue
				}
				if dsl == nil {
					continue
				}
				changed, err := normalizeCanvasDSL(dsl, ingestionConfigRow{table: table, rowID: row.ID})
				if err != nil {
					common.Warn("Skipping canvas DSL the migration cannot normalize",
						zap.String("table", table),
						zap.String("row_id", row.ID),
						zap.Error(err))
					continue
				}
				if !changed {
					continue
				}
				encoded, err := json.Marshal(dsl)
				if err != nil {
					return fmt.Errorf("row %s: encode dsl: %w", row.ID, err)
				}
				rowBytes := len(encoded) + 2*len(row.ID)
				if len(updates) > 0 && batchBytes+rowBytes > ingestionConfigUpdateBatchBytes {
					if err := flush(); err != nil {
						return err
					}
				}
				updates = append(updates, ingestionConfigUpdate{id: row.ID, config: string(encoded)})
				batchBytes += rowBytes
			}
			return flush()
		})
		if err == nil {
			count += int(changedRows)
		}
		return err
	})
	return count, result.Error
}

// normalizeLegacyIngestionNodes walks component-scoped parser_config keys and
// rewrites the component-specific legacy shapes. Unrelated nodes are untouched.
func normalizeLegacyIngestionNodes(config map[string]any, row ingestionConfigRow) (bool, error) {
	changed := false
	for id, raw := range config {
		params, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		nodeChanged, err := normalizeLegacyComponentParams(id, "", params, row)
		if err != nil {
			return false, fmt.Errorf("%s: %w", id, err)
		}
		changed = changed || nodeChanged
	}
	return changed, nil
}

func normalizeLegacyComponentParams(id, componentName string, params map[string]any, row ingestionConfigRow) (bool, error) {
	if params == nil {
		return false, nil
	}
	kind, _, hasKind := strings.Cut(id, ":")
	if !hasKind || !isLegacyComponentKind(kind) {
		kind = strings.TrimSpace(componentName)
	}
	switch kind {
	case common.ComponentNameExtractor:
		fieldName, _ := params["field_name"].(string)
		if fieldName != "" && extractorSysPromptGroup(fieldName) == "" {
			row.retire("field_name", fmt.Sprintf("component %s: field_name %q has no Go consumer", id, fieldName))
			if raw, exists := params["sys_prompt"]; exists && raw != nil {
				row.retire("sys_prompt", fmt.Sprintf("component %s: field_name %q has no prompt target", id, fieldName))
			}
		}
		return normalizeLegacyExtractorNode(params)
	case common.ComponentNameTitleChunker,
		common.ComponentNameGroupTitleChunker,
		common.ComponentNameHierarchyTitleChunker,
		common.ComponentNameManualChunker:
		return normalizeLegacyTitleChunkerNode(params)
	case common.ComponentNameTokenChunker:
		return normalizeLegacyTokenChunkerNode(params)
	default:
		return false, nil
	}
}

func isLegacyComponentKind(kind string) bool {
	switch kind {
	case common.ComponentNameExtractor,
		common.ComponentNameTitleChunker,
		common.ComponentNameGroupTitleChunker,
		common.ComponentNameHierarchyTitleChunker,
		common.ComponentNameManualChunker,
		common.ComponentNameTokenChunker:
		return true
	default:
		return false
	}
}

func normalizeLegacyExtractorNode(params map[string]any) (bool, error) {
	changed, err := normalizeExtractorGroupAliases(params)
	if err != nil {
		return false, err
	}
	if !hasLegacyExtractorNodeFlatKey(params) {
		return changed, nil
	}
	fieldName, _ := params["field_name"].(string)
	groups, _, err := convertPythonExtractorGroups(params, extractorSysPromptGroup(fieldName))
	if err != nil {
		return false, err
	}
	applied, err := applyExtractorGroups(params, groups, false)
	if err != nil {
		return false, err
	}
	return changed || applied, nil
}

// normalizeExtractorGroupAliases rewrites the pre-modular in-group key
// "sys_prompt" to the current "system_prompt" without touching current groups.
func normalizeExtractorGroupAliases(params map[string]any) (bool, error) {
	changed := false
	for _, name := range []string{"keywords", "questions", "summary"} {
		group, ok := params[name].(map[string]any)
		if !ok {
			continue
		}
		raw, exists := group["sys_prompt"]
		if !exists {
			continue
		}
		value, err := extractorString(name+".sys_prompt", raw)
		if err != nil {
			return false, err
		}
		if _, exists := group["system_prompt"]; !exists {
			group["system_prompt"] = value
		}
		delete(group, "sys_prompt")
		changed = true
	}
	return changed, nil
}

func normalizeLegacyTitleChunkerNode(params map[string]any) (bool, error) {
	raw, exists := params["rules"]
	if !exists {
		return false, nil
	}
	if raw == nil {
		delete(params, "rules")
		return true, nil
	}
	levels, err := titleRulesToLevels(raw)
	if err != nil {
		return false, fmt.Errorf("rules: %w", err)
	}
	if !validTitleLevels(params["levels"]) {
		params["levels"] = levels
	}
	delete(params, "rules")
	return true, nil
}

func validTitleLevels(raw any) bool {
	switch levels := raw.(type) {
	case [][]string:
		return len(levels) > 0
	case []any:
		if len(levels) == 0 {
			return false
		}
		for _, group := range levels {
			if _, ok := group.([]any); !ok {
				return false
			}
		}
		return true
	default:
		return false
	}
}

func titleRulesToLevels(raw any) ([]any, error) {
	rules, ok := anyObjectSlice(raw)
	if !ok {
		return nil, fmt.Errorf("must be an array of objects")
	}
	levels := make([]any, 0, len(rules))
	for index, rule := range rules {
		rawLevels, exists := rule["levels"]
		if !exists {
			return nil, fmt.Errorf("rule %d is missing levels", index)
		}
		levelItems, ok := anyObjectSlice(rawLevels)
		if !ok {
			return nil, fmt.Errorf("rule %d levels must be an array of objects", index)
		}
		level := make([]any, 0, len(levelItems))
		for levelIndex, item := range levelItems {
			rawExpression, exists := item["expression"]
			if !exists {
				continue
			}
			expression, ok := rawExpression.(string)
			if !ok {
				return nil, fmt.Errorf("rule %d level %d expression must be a string", index, levelIndex)
			}
			if strings.TrimSpace(expression) == "" {
				continue
			}
			level = append(level, expression)
		}
		if len(level) > 0 {
			levels = append(levels, level)
		}
	}
	return levels, nil
}

func anyObjectSlice(raw any) ([]map[string]any, bool) {
	switch list := raw.(type) {
	case []any:
		out := make([]map[string]any, 0, len(list))
		for _, item := range list {
			obj, ok := item.(map[string]any)
			if !ok {
				return nil, false
			}
			out = append(out, obj)
		}
		return out, true
	case []map[string]any:
		return list, true
	default:
		return nil, false
	}
}

func normalizeLegacyTokenChunkerNode(params map[string]any) (bool, error) {
	raw, exists := params["delimiter_mode"]
	if !exists || raw == nil {
		return false, nil
	}
	mode, ok := raw.(string)
	if !ok {
		return false, fmt.Errorf("delimiter_mode must be a string")
	}
	if mode != "token_size" {
		return false, nil
	}
	params["delimiter_mode"] = "delimiter"
	return true, nil
}

// normalizeCanvasDSL rewrites both copies of a canvas component's params:
// dsl.components[*].obj.params (what the runtime reads) and
// dsl.graph.nodes[*].data.form (what the operator form loads).
func normalizeCanvasDSL(dsl map[string]any, row ingestionConfigRow) (bool, error) {
	changed := false
	if inner, ok := dsl["dsl"].(map[string]any); ok {
		innerChanged, err := normalizeCanvasDSL(inner, row)
		if err != nil {
			return false, err
		}
		changed = changed || innerChanged
	}
	if components, ok := dsl["components"].(map[string]any); ok {
		for id, raw := range components {
			component, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			obj, ok := component["obj"].(map[string]any)
			if !ok {
				continue
			}
			componentName, _ := obj["component_name"].(string)
			params, ok := obj["params"].(map[string]any)
			if !ok {
				continue
			}
			nodeChanged, err := normalizeLegacyComponentParams(id, componentName, params, row)
			if err != nil {
				return false, fmt.Errorf("component %s: %w", id, err)
			}
			changed = changed || nodeChanged
		}
	}
	graph, _ := dsl["graph"].(map[string]any)
	nodes, _ := anyObjectSlice(graph["nodes"])
	for _, node := range nodes {
		id, _ := node["id"].(string)
		data, ok := node["data"].(map[string]any)
		if !ok {
			continue
		}
		form, ok := data["form"].(map[string]any)
		if !ok {
			continue
		}
		label, _ := data["label"].(string)
		nodeChanged, err := normalizeLegacyComponentParams(id, label, form, row)
		if err != nil {
			return false, fmt.Errorf("node %s: %w", id, err)
		}
		changed = changed || nodeChanged
	}
	return changed, nil
}

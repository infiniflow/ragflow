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
	"errors"
	"fmt"
	"maps"
	"math"
	"sort"
	"strconv"
	"strings"

	"go.uber.org/zap"
	"gorm.io/gorm"

	"ragflow/internal/common"
	"ragflow/internal/entity"
	"ragflow/internal/entity/models"
	"ragflow/internal/migration/progress"
	parserchunk "ragflow/internal/parser/chunk"
	parserpkg "ragflow/internal/parser/parser"
	"ragflow/internal/utility"
)

// ingestionParserConfigVersionMarker records this step on its own. The shared
// database version cannot gate it: later steps in the chain move that marker far
// past any version this step could claim (v1.0.0-rc3.dev6 today). A database
// that recorded v1.0.0-rc2.dev1 when this step only covered the dataset cleanup
// has been past that version ever since, so gating on the shared marker would
// skip the conversion forever.
const ingestionParserConfigVersionMarker = "mysql_migration.ingestion_parser_config.version"

// ingestionParserConfigTargetVersion records both the flat-key conversion and
// the dataset cleanup under ingestionParserConfigVersionMarker. Both passes are
// idempotent, so re-running the cleanup here is harmless.
const ingestionParserConfigTargetVersion = "v1.0.0-rc2.dev2"

// Python v0.27.2 stored component settings at the parser_config root. Convert
// them to Go's component-scoped shape before the API discards unscoped keys.
// Target IDs are literal because importing the pipeline registry into DAO would
// introduce a dependency cycle; runtime tests check them against the templates.
type builtinIngestionTarget struct {
	parserNode  string
	pdf         bool
	spreadsheet bool
	// Overrides replace an entire family; carry template PDF values that differ
	// from the Parser constructor's defaults.
	pdfDefaults   map[string]any
	chunker       string
	chunkerNode   string
	tokenizerNode string
	extractorNode string
}

// acceptsChunkParams reports whether the chunker accepts delimiter, overlap,
// context and parent/child parameters.
func (t builtinIngestionTarget) acceptsChunkParams() bool {
	return t.chunker == "GeneralChunker" || t.chunker == "TokenChunker"
}

// Only PDF and spreadsheet settings are migrated from the Parser's flat keys.
var ingestionTargets = func() map[string]builtinIngestionTarget {
	// "naive" is the historical name of the general pipeline: the embedded
	// general template declares parser_ids ["naive"] and the registry aliases
	// "general" onto it.
	general := builtinIngestionTarget{
		parserNode:    "Parser:HipSignsRhyme",
		pdf:           true,
		spreadsheet:   true,
		chunker:       "GeneralChunker",
		chunkerNode:   "GeneralChunker:SixApplesFall",
		tokenizerNode: "Tokenizer:LegalReadersDecide",
		extractorNode: "Extractor:AutoExtractDefault",
	}
	return map[string]builtinIngestionTarget{
		"general": general,
		"naive":   general,
		"qa": {
			parserNode:    "Parser:HipSignsRhyme",
			pdf:           true,
			spreadsheet:   true,
			chunker:       "QAChunker",
			chunkerNode:   "QAChunker:TidyCloudsThink",
			tokenizerNode: "Tokenizer:ColdCloudsDream",
		},
		"manual": {
			parserNode:    "Parser:HipSignsRhyme",
			pdf:           true,
			chunker:       "ManualChunker",
			chunkerNode:   "ManualChunker:NineInsectsFind",
			tokenizerNode: "Tokenizer:FunnyBalloonsGrin",
			extractorNode: "Extractor:AutoExtractDefault",
		},
		"table": {
			parserNode:    "Parser:HipSignsRhyme",
			spreadsheet:   true,
			chunker:       "TableChunker",
			chunkerNode:   "TableChunker:FastFoxesJump",
			tokenizerNode: "Tokenizer:DeepLakesShine",
		},
		"paper": {
			parserNode:    "Parser:HipSignsRhyme",
			pdf:           true,
			pdfDefaults:   map[string]any{"enable_multi_column": true},
			chunker:       "TitleChunker",
			chunkerNode:   "TitleChunker:SparklySchoolsTravel",
			tokenizerNode: "Tokenizer:GreatCarsWash",
			extractorNode: "Extractor:AutoExtractDefault",
		},
		"book": {
			parserNode:    "Parser:HipSignsRhyme",
			pdf:           true,
			pdfDefaults:   map[string]any{"remove_toc": true},
			chunker:       "TitleChunker",
			chunkerNode:   "TitleChunker:GrumpyGarlicsBake",
			tokenizerNode: "Tokenizer:HotDonutsRing",
			extractorNode: "Extractor:AutoExtractDefault",
		},
		"laws": {
			parserNode:    "Parser:HipSignsRhyme",
			pdf:           true,
			pdfDefaults:   map[string]any{"remove_toc": true},
			chunker:       "TitleChunker",
			chunkerNode:   "TitleChunker:SpicyKeysKick",
			tokenizerNode: "Tokenizer:PublicJobsTake",
			extractorNode: "Extractor:AutoExtractDefault",
		},
		"presentation": {
			parserNode:    "Parser:HipSignsRhyme",
			pdf:           true,
			chunker:       "PageChunker",
			chunkerNode:   "PageChunker:HappyHillsGlow",
			tokenizerNode: "Tokenizer:TallTreesDance",
			extractorNode: "Extractor:AutoExtractDefault",
		},
		"picture": {
			parserNode:    "Parser:ViewsCaptureLight",
			chunker:       "OneChunker",
			chunkerNode:   "OneChunker:BrightColorsGlow",
			tokenizerNode: "Tokenizer:SharpLensFocus",
			extractorNode: "Extractor:AutoExtractDefault",
		},
		"one": {
			parserNode:    "Parser:HipSignsRhyme",
			pdf:           true,
			spreadsheet:   true,
			chunker:       "OneChunker",
			chunkerNode:   "OneChunker:DryDrinksVisit",
			tokenizerNode: "Tokenizer:FrankWeeksListen",
			extractorNode: "Extractor:AutoExtractDefault",
		},
		"audio": {
			parserNode:    "Parser:SongsFillAir",
			chunker:       "OneChunker",
			chunkerNode:   "OneChunker:BlueSkiesLaugh",
			tokenizerNode: "Tokenizer:KindEyesWatch",
			extractorNode: "Extractor:AutoExtractDefault",
		},
		"email": {
			parserNode:    "Parser:BirdsFlutterHigh",
			chunker:       "TokenChunker",
			chunkerNode:   "TokenChunker:WarmBreadSmells",
			tokenizerNode: "Tokenizer:NiceWordsSpoken",
			extractorNode: "Extractor:AutoExtractDefault",
		},
	}
}()

// ingestionParserFlatKeys are the Python-era top level keys this step converts.
var (
	ingestionParserFlatKeys = []string{
		"layout_recognize",
		"mineru_parse_method",
		"mineru_lang",
		"mineru_formula_enable",
		"mineru_table_enable",
		"pages",
		"table_result_type",
		"markdown_image_response_type",
		"table_column_mode",
		"table_column_roles",
		"table_column_names",
	}
	ingestionChunkerFlatKeys = []string{
		"chunk_token_num",
		"delimiter",
		"overlapped_percent",
		"table_context_size",
		"image_context_size",
		"parent_child",
		"enable_children",
		"children_delimiter",
	}
	ingestionTokenizerFlatKeys = []string{"filename_embd_weight"}
)

// ingestionRetiredFlatKeys are Python settings that have no Go consumer at all.
// They are deleted so the stored config stops advertising behaviour the Go
// runtime does not implement; every drop is logged with table, row and field.
var ingestionRetiredFlatKeys = []string{
	"html4excel",
	// Splits one parse into several ingestion jobs; it is not a page range and
	// not a chunk size.
	"task_page_size",
	// Video parsing is rejected at dispatch
	// (internal/ingestion/component/media_dispatch.go:maybeDispatchVideo).
	"video_prompt",
}

// ingestionOwnedFlatKeys is every flat key this step consumes or retires. A row
// carrying none of them is left completely untouched, which is what makes a
// second run a no-op.
func ingestionOwnedFlatKeys() []string {
	owned := make([]string, 0, len(ingestionParserFlatKeys)+len(ingestionChunkerFlatKeys)+
		len(ingestionTokenizerFlatKeys)+len(ingestionRetiredFlatKeys))
	owned = append(owned, ingestionParserFlatKeys...)
	owned = append(owned, ingestionChunkerFlatKeys...)
	owned = append(owned, ingestionTokenizerFlatKeys...)
	owned = append(owned, ingestionRetiredFlatKeys...)
	return owned
}

// ingestionConfigMigrationRow is one dataset or document row.
type ingestionConfigMigrationRow struct {
	ID           string  `gorm:"column:id"`
	ParserID     string  `gorm:"column:parser_id"`
	PipelineID   *string `gorm:"column:pipeline_id"`
	ParserConfig *string `gorm:"column:parser_config"`
}

type ingestionConfigUpdate struct {
	id, config string
}

type ingestionConfigCacheKey struct {
	raw, parserID  string
	customPipeline bool
}

type ingestionConfigConversion struct {
	config  string
	changed bool
}

// Bound the combined parameter payload. Larger configs are sent individually.
const ingestionConfigUpdateBatchBytes = 512 * 1024
const ingestionConfigCacheBytes = 16 * 1024 * 1024

// ingestionConfigRowIDLogLimit bounds how many unconverted row IDs one warning
// line carries.
const ingestionConfigRowIDLogLimit = 20

func migrateIngestionParserConfigs(ctx context.Context, db *gorm.DB) error {
	version, err := getDatabaseMigrationVersion(ctx, db, ingestionParserConfigVersionMarker)
	if err != nil {
		return err
	}
	if shouldSkipMigration(version, ingestionParserConfigTargetVersion) {
		return nil
	}
	found := false
	var skipped []string
	for _, target := range []struct {
		table string
		model any
	}{
		{"knowledgebase", &entity.Knowledgebase{}}, {"document", &entity.Document{}},
	} {
		if !db.WithContext(ctx).Migrator().HasTable(target.model) {
			continue
		}
		found = true
		count, skippedRows, err := migrateIngestionParserConfigRows(ctx, db, target.model, target.table, false)
		if err != nil {
			return fmt.Errorf("migrate %s parser configs: %w", target.table, err)
		}
		skipped = append(skipped, skippedRows...)
		common.Info("Migrated Python parser configs", zap.String("table", target.table),
			zap.String("version", ingestionParserConfigTargetVersion), zap.Int("rows", count))
	}
	if !found {
		return nil
	}
	if len(skipped) > 0 {
		// A row this step could not convert stays as it is, so the version must
		// not be recorded: the next start retries the whole pass, which is
		// idempotent for the rows that already converted. Startup is not failed
		// over it, so a row that stays malformed is retried on every start.
		sample := skipped
		if len(sample) > ingestionConfigRowIDLogLimit {
			sample = sample[:ingestionConfigRowIDLogLimit]
		}
		common.Warn("Ingestion parser config conversion left rows unconverted; version not recorded so the next start retries",
			zap.Int("rows", len(skipped)),
			zap.Int("row_ids_shown", len(sample)),
			zap.Strings("row_ids", sample))
		return nil
	}
	return setDatabaseMigrationVersionForMarker(ctx, db, ingestionParserConfigVersionMarker, ingestionParserConfigTargetVersion)
}

// migrateIngestionParserConfigRows converts flat keys and removes retired
// dataset sections in the initial pass. The later pass also normalizes nodes.
func migrateIngestionParserConfigRows(ctx context.Context, db *gorm.DB, model any, table string, normalizeNodes bool) (int, []string, error) {
	cleanDatasetConfig := table == "knowledgebase" && !normalizeNodes
	count := 0
	var skipped []string
	// Most documents reuse a small set of configurations. Cache successful
	// conversions across pages, bounded by both input and output size.
	cache := make(map[ingestionConfigCacheKey]ingestionConfigConversion)
	cacheBytes := 0
	cacheEnabled := common.Logger == nil || !common.Logger.Core().Enabled(zap.DebugLevel)
	var rows []ingestionConfigMigrationRow
	query := db.WithContext(ctx).Model(model).Select("id", "parser_id", "pipeline_id", "parser_config").Order("id")
	result := progress.FindInBatches(query, table, &rows, parserConfigMigrationBatchSize, func(batchDB *gorm.DB, _ int) error {
		changedRows := 0
		err := batchDB.Transaction(func(tx *gorm.DB) error {
			updates := make([]ingestionConfigUpdate, 0, len(rows))
			batchBytes := 0
			for _, row := range rows {
				if row.ParserConfig == nil {
					continue
				}
				key := ingestionConfigCacheKey{
					raw:            *row.ParserConfig,
					parserID:       row.ParserID,
					customPipeline: row.PipelineID != nil && strings.TrimSpace(*row.PipelineID) != "",
				}
				conversion, cached := cache[key]
				if !cached {
					logRow := ingestionConfigRow{table: table, rowID: row.ID}
					config, ok := DecodeMigrationParserConfig(row.ParserConfig)
					if !ok {
						if strings.TrimSpace(*row.ParserConfig) != "" {
							logRow.logSkipped(errors.New("invalid parser_config JSON object"))
							skipped = append(skipped, row.ID)
						}
						continue
					}
					changed, err := row.convertParserConfig(config, logRow, normalizeNodes)
					if err != nil {
						logRow.logSkipped(err)
						skipped = append(skipped, row.ID)
						if !cleanDatasetConfig {
							continue
						}
						// Keep the original config when conversion fails, even if
						// the converter already edited its decoded map.
						config, _ = DecodeMigrationParserConfig(row.ParserConfig)
					}
					if cleanDatasetConfig && removeRetiredDatasetParserConfigSections(config) {
						changed = true
					}
					conversion.changed = changed
					if changed {
						encoded, encodeErr := json.Marshal(config)
						if encodeErr != nil {
							return fmt.Errorf("row %s: encode parser_config: %w", row.ID, encodeErr)
						}
						conversion.config = string(encoded)
					}
					entryBytes := len(key.raw) + len(key.parserID) + len(conversion.config)
					if cacheEnabled && err == nil && entryBytes <= ingestionConfigCacheBytes {
						if len(cache) >= 4096 || cacheBytes+entryBytes > ingestionConfigCacheBytes {
							clear(cache)
							cacheBytes = 0
						}
						cache[key] = conversion
						cacheBytes += entryBytes
					}
				}
				if !conversion.changed {
					continue
				}
				// The UPDATE uses each ID in both CASE and WHERE.
				rowBytes := len(conversion.config) + 2*len(row.ID)
				if len(updates) > 0 && batchBytes+rowBytes > ingestionConfigUpdateBatchBytes {
					if _, err := updateIngestionConfigs(tx, model, "parser_config", updates); err != nil {
						return err
					}
					updates = updates[:0]
					batchBytes = 0
				}
				updates = append(updates, ingestionConfigUpdate{id: row.ID, config: conversion.config})
				batchBytes += rowBytes
				changedRows++
			}
			_, err := updateIngestionConfigs(tx, model, "parser_config", updates)
			return err
		})
		if err == nil {
			count += changedRows
		}
		return err
	})
	return count, skipped, result.Error
}

func updateIngestionConfigs(tx *gorm.DB, model any, column string, updates []ingestionConfigUpdate) (int64, error) {
	switch len(updates) {
	case 0:
		return 0, nil
	case 1:
		row := updates[0]
		result := tx.Model(model).Where("id = ?", row.id).Update(column, row.config)
		if result.Error != nil {
			return 0, fmt.Errorf("row %s: update %s: %w", row.id, column, result.Error)
		}
		return result.RowsAffected, nil
	}

	var value strings.Builder
	value.WriteString("CASE id")
	args := make([]any, 0, 2*len(updates))
	ids := make([]string, 0, len(updates))
	for _, update := range updates {
		value.WriteString(" WHEN ? THEN ?")
		args = append(args, update.id, update.config)
		ids = append(ids, update.id)
	}
	value.WriteString(" ELSE " + column + " END")
	result := tx.Model(model).Where("id IN ?", ids).
		Update(column, gorm.Expr(value.String(), args...))
	if result.Error != nil {
		return 0, fmt.Errorf("rows %s through %s: update %s: %w", ids[0], ids[len(ids)-1], column, result.Error)
	}
	return result.RowsAffected, nil
}

func (row ingestionConfigMigrationRow) convertParserConfig(config entity.JSONMap, logRow ingestionConfigRow, normalizeNodes bool) (bool, error) {
	extractorChanged, err := migrateExtractorConfig(config, row.ParserID, row.PipelineID)
	if err != nil {
		return false, err
	}
	ingestionChanged, err := migrateParserChunkerTokenizerConfig(config, row.ParserID, row.PipelineID, logRow.table, row.ID)
	if err != nil {
		return false, err
	}
	if !normalizeNodes {
		return extractorChanged || ingestionChanged, nil
	}
	nodeChanged, err := normalizeLegacyIngestionNodes(config, logRow)
	if err != nil {
		return false, err
	}
	return extractorChanged || ingestionChanged || nodeChanged, nil
}

// removeRetiredDatasetParserConfigSections removes settings for RAPTOR and GraphRAG.
func removeRetiredDatasetParserConfigSections(config entity.JSONMap) bool {
	_, raptor := config["raptor"]
	_, graphrag := config["graphrag"]
	delete(config, "raptor")
	delete(config, "graphrag")
	return raptor || graphrag
}

// migrateParserChunkerTokenizerConfig rewrites one row's Python-era flat Parser / Chunker /
// Tokenizer settings into the components of the pipeline that row runs. Params
// the row already carries win; a setting with no Go consumer is deleted and
// logged.
func migrateParserChunkerTokenizerConfig(config map[string]any, parserID string, pipelineID *string, table, rowID string) (bool, error) {
	// A custom canvas reads component-scoped params on the Python side too, and
	// a canvas can hold several nodes of the same kind, so no ownership rule for
	// a flat setting is safe.
	if pipelineID != nil && strings.TrimSpace(*pipelineID) != "" {
		return false, nil
	}
	target, ok := ingestionTargets[strings.ToLower(strings.TrimSpace(parserID))]
	if !ok {
		// resume / tag / knowledge_graph and unknown parser ids have no Go
		// template, so their settings are preserved instead of being dropped.
		return false, nil
	}
	owned := false
	for _, key := range ingestionOwnedFlatKeys() {
		if _, ok := config[key]; ok {
			owned = true
			break
		}
	}
	if !owned {
		return false, nil
	}

	row := ingestionConfigRow{table: table, rowID: rowID}
	writes := nodeWrites{}
	if err := convertIngestionParser(config, target, writes, row); err != nil {
		return false, err
	}
	if err := convertIngestionChunker(config, target, writes, row); err != nil {
		return false, err
	}
	if err := convertIngestionTokenizer(config, target, writes, row); err != nil {
		return false, err
	}
	changed, err := applyNodeWrites(config, writes)
	if err != nil {
		return false, err
	}
	for _, key := range ingestionRetiredFlatKeys {
		if _, exists := config[key]; exists {
			row.retire(key, "this Python setting has no Go consumer")
		}
	}
	for _, key := range ingestionOwnedFlatKeys() {
		if _, exists := config[key]; exists {
			delete(config, key)
			changed = true
		}
	}
	return changed, nil
}

// ingestionConfigRow carries the log context of the row being converted.
type ingestionConfigRow struct {
	table string
	rowID string
}

func (r ingestionConfigRow) logSkipped(err error) {
	common.Debug("Skipping ingestion parser config the migration cannot convert",
		zap.String("table", r.table),
		zap.String("row_id", r.rowID),
		zap.Error(err))
}

// retire records that a Python setting with an actual value has no Go target.
func (r ingestionConfigRow) retire(field, reason string) {
	common.Debug("Ingestion parser config: dropping setting with no Go consumer",
		zap.String("table", r.table),
		zap.String("row_id", r.rowID),
		zap.String("field", field),
		zap.String("reason", reason))
}

// nodeWrites accumulates the component-scoped params the converters derive.
type nodeWrites map[string]map[string]any

func (w nodeWrites) params(node string) map[string]any {
	if w[node] == nil {
		w[node] = map[string]any{}
	}
	return w[node]
}

func (w nodeWrites) set(node, param string, value any) {
	w.params(node)[param] = value
}

// setSetup writes a param inside a Parser file-family setup, the shape the
// Parser component reads (schema.ParserSetup). An existing family map is merged
// into, never replaced.
func (w nodeWrites) setSetup(node, family, param string, value any) {
	params := w.params(node)
	setup, _ := params[family].(map[string]any)
	if setup == nil {
		setup = map[string]any{}
		params[family] = setup
	}
	setup[param] = value
}

// applyNodeWrites merges the derived params into the stored config. A param the
// row already carries always wins - including an explicit false/0/empty value -
// and a node or family is created only when it has something to receive.
func applyNodeWrites(config map[string]any, writes nodeWrites) (bool, error) {
	nodes := make([]string, 0, len(writes))
	for node := range writes {
		nodes = append(nodes, node)
	}
	sort.Strings(nodes)

	changed := false
	for _, node := range nodes {
		derived := writes[node]
		if len(derived) == 0 {
			continue
		}
		raw, exists := config[node]
		if !exists {
			params := make(map[string]any, len(derived))
			for key, value := range derived {
				params[key] = value
			}
			config[node] = params
			changed = true
			continue
		}
		params, ok := raw.(map[string]any)
		if !ok {
			return false, fmt.Errorf("%s is not an object", node)
		}
		for key, value := range derived {
			existing, present := params[key]
			if !present {
				params[key] = value
				changed = true
				continue
			}
			// Merge missing fields within Parser families and parent_child groups.
			derivedMap, derivedIsMap := value.(map[string]any)
			existingMap, existingIsMap := existing.(map[string]any)
			if !derivedIsMap || !existingIsMap {
				continue
			}
			for subKey, subValue := range derivedMap {
				if _, exists := existingMap[subKey]; exists {
					continue
				}
				existingMap[subKey] = subValue
				changed = true
			}
		}
	}
	return changed, nil
}

// convertIngestionParser moves the flat PDF-parser settings onto the row's
// Parser node. An unsupported engine stops migration before the source is lost.
func convertIngestionParser(config map[string]any, target builtinIngestionTarget, writes nodeWrites, row ingestionConfigRow) error {
	pdfMethod, err := convertIngestionLayoutRecognize(config, target, writes, row)
	if err != nil {
		return err
	}
	for _, key := range []string{"mineru_parse_method", "mineru_lang"} {
		if raw, exists := config[key]; exists && raw != nil {
			value, ok := raw.(string)
			if !ok {
				return fmt.Errorf("%s must be a string, got %T", key, raw)
			}
			if target.pdf {
				writes.setSetup(target.parserNode, "pdf", key, value)
			} else {
				row.retire(key, "the targeted pipeline has no PDF file family")
			}
		}
	}
	for _, key := range []string{"mineru_formula_enable", "mineru_table_enable"} {
		if raw, exists := config[key]; exists && raw != nil {
			if !target.pdf {
				row.retire(key, "the targeted pipeline has no PDF file family")
				continue
			}
			value, ok := raw.(bool)
			if !ok {
				return fmt.Errorf("%s must be a boolean, got %T", key, raw)
			}
			writes.setSetup(target.parserNode, "pdf", key, value)
		}
	}
	if err := convertIngestionParserPages(config, target, writes, row); err != nil {
		return err
	}
	if err := convertIngestionTCADPOptions(config, target, writes, row, pdfMethod); err != nil {
		return err
	}
	if err := convertIngestionTableColumns(config, target, writes, row); err != nil {
		return err
	}
	seedCarriedParserFamilyDefaults(target, writes)
	return nil
}

// Carry PDF template defaults whenever an override replaces that family.
func seedCarriedParserFamilyDefaults(target builtinIngestionTarget, writes nodeWrites) {
	pdf, ok := writes[target.parserNode]["pdf"].(map[string]any)
	if !ok {
		return
	}
	for key, value := range target.pdfDefaults {
		if _, exists := pdf[key]; !exists {
			pdf[key] = value
		}
	}
}

// Normalize Python engine spellings using the existing Go runtime vocabulary.
func ingestionPDFParseMethod(raw string) (string, bool) {
	method := strings.ToLower(strings.TrimSpace(raw))
	if method == "tcadp" {
		method = "tcadp parser"
	}
	if !parserpkg.IsPDFParseMethod(method) {
		return "", false
	}
	if method == "plaintext" || method == "plain text" {
		method = "plain_text"
	}
	return method, true
}

// convertIngestionLayoutRecognize returns the effective PDF method for engine-specific options.
func convertIngestionLayoutRecognize(config map[string]any, target builtinIngestionTarget, writes nodeWrites, row ingestionConfigRow) (string, error) {
	node, _ := config[target.parserNode].(map[string]any)
	pdf, _ := node["pdf"].(map[string]any)
	if raw, exists := pdf["parse_method"]; exists {
		value, _ := raw.(string)
		method, _ := ingestionPDFParseMethod(value)
		return method, nil
	}
	// An explicit model excludes the flat selector and is not a method name.
	if _, exists := pdf["layout_recognizer"]; exists {
		return "", nil
	}

	var method string
	switch value := config["layout_recognize"].(type) {
	case nil:
		return "", nil
	case bool:
		// The dataset UI stored the DeepDOC toggle as a boolean.
		method = "plain_text"
		if value {
			method = "deepdoc"
		}
	case string:
		trimmed := strings.TrimSpace(value)
		if trimmed == "" {
			return "", fmt.Errorf("layout_recognize must not be empty")
		}
		if ingestionLayoutModelReference(trimmed) {
			if !target.pdf {
				row.retire("layout_recognize", "the targeted pipeline has no PDF file family")
				return "", nil
			}
			switch ingestionModelReferenceEngine(trimmed) {
			case "paddleocr":
				// The runtime PaddleOCR branch matches the provider spelling and
				// resolves the tenant's PaddleOCR OCR model; the composite's model
				// and instance segments are not dispatch selectors there. Store the
				// engine name that branch reads instead of failing the migration.
				writes.setSetup(target.parserNode, "pdf", "parse_method", "paddleocr")
				return "paddleocr", nil
			case "mistral ocr":
				if !models.IsMistralOCRModelReference(trimmed) {
					return "", fmt.Errorf("layout_recognize %q is not a Mistral OCR model reference", trimmed)
				}
			case "somark", "opendataloader":
				// These OCR selectors cannot be resolved by the Go ingestion
				// dispatcher. Preserve them by stopping rather than sending them to
				// generic VLM chat.
				return "", fmt.Errorf("layout_recognize %q has no supported Go model-reference dispatch", trimmed)
			}
			// Keep supported OCR and VLM model references whole.
			writes.setSetup(target.parserNode, "pdf", "layout_recognizer", trimmed)
			return "", nil
		}
		var known bool
		method, known = ingestionPDFParseMethod(trimmed)
		if !known {
			return "", fmt.Errorf("layout_recognize %q is not a supported Go parse method", trimmed)
		}
	default:
		return "", fmt.Errorf("layout_recognize must be a string or a boolean, got %T", value)
	}
	if !target.pdf {
		row.retire("layout_recognize", "the targeted pipeline has no PDF file family")
		return "", nil
	}
	writes.setSetup(target.parserNode, "pdf", "parse_method", method)
	return method, nil
}

// convertIngestionParserPages moves the flat page range onto the PDF family.
func convertIngestionParserPages(config map[string]any, target builtinIngestionTarget, writes nodeWrites, row ingestionConfigRow) error {
	raw, ok := config["pages"]
	if !ok {
		return nil
	}
	if !target.pdf {
		row.retire("pages", "the targeted pipeline has no PDF file family")
		return nil
	}
	pages, err := utility.NormalizeLegacyPDFPages(raw)
	if err != nil {
		return fmt.Errorf("pages: %w", err)
	}
	if len(pages) == 0 {
		// "no value" and an empty range list both mean "parse every page",
		// which is what the template already does.
		return nil
	}
	out := make([]any, 0, len(pages))
	for _, span := range pages {
		out = append(out, []any{span[0], span[1]})
	}
	writes.setSetup(target.parserNode, "pdf", "pages", out)
	return nil
}

// convertIngestionTCADPOptions moves the TCADP response options onto the PDF
// family when its effective engine is TCADP. Spreadsheet parsing is local and
// does not consume these options.
func convertIngestionTCADPOptions(config map[string]any, target builtinIngestionTarget, writes nodeWrites, row ingestionConfigRow, pdfMethod string) error {
	for _, key := range []string{"table_result_type", "markdown_image_response_type"} {
		raw := config[key]
		if raw == nil {
			continue
		}
		text, ok := raw.(string)
		if !ok {
			return fmt.Errorf("%s must be a string, got %T", key, raw)
		}
		if text == "" {
			continue
		}
		if !target.pdf || pdfMethod != "tcadp parser" {
			row.retire(key, "the targeted pipeline does not parse PDF with TCADP")
			continue
		}
		writes.setSetup(target.parserNode, "pdf", key, text)
	}
	return nil
}

// convertIngestionTableColumns moves the table column role settings onto the
// spreadsheet family. The root-level keys must go: ingestion reads
// parser_config's root-level table_column_* first
// (internal/ingestion/task/indexdoc/process.go:resolveTableColumnConfig) and
// would otherwise shadow anything written to the node.
func convertIngestionTableColumns(config map[string]any, target builtinIngestionTarget, writes nodeWrites, row ingestionConfigRow) error {
	modeKey, rolesKey, namesKey := "table_column_mode", "table_column_roles", "table_column_names"
	_, hasMode := config[modeKey]
	_, hasRoles := config[rolesKey]
	_, hasNames := config[namesKey]
	if !hasMode && !hasRoles && !hasNames {
		return nil
	}
	if !target.spreadsheet {
		row.retire(modeKey, "the targeted pipeline has no spreadsheet file family")
		return nil
	}
	if raw, ok := config[modeKey]; ok && raw != nil {
		mode, ok := raw.(string)
		if !ok {
			return fmt.Errorf("%s must be a string, got %T", modeKey, raw)
		}
		if mode != "" {
			// Python types this as Literal["auto", "manual"] | None; anything
			// else was rejected by the API, so a stored other value is garbage.
			if mode != "auto" && mode != "manual" {
				row.retire(modeKey, fmt.Sprintf("%q is not a mode the table parser understands", mode))
			} else {
				writes.setSetup(target.parserNode, "spreadsheet", "column_mode", mode)
			}
		}
	}
	if raw, ok := config[rolesKey]; ok && raw != nil {
		roles, ok := raw.(map[string]any)
		if !ok {
			return fmt.Errorf("%s must be an object, got %T", rolesKey, raw)
		}
		normalized := make(map[string]any, len(roles))
		for column, role := range roles {
			text, _ := role.(string)
			switch text {
			case "vectorize":
				// Normalize the retired "vectorize" role name to "indexing".
				normalized[column] = "indexing"
			case "indexing", "metadata", "both":
				normalized[column] = text
			default:
				row.retire(rolesKey, fmt.Sprintf("column %q has unsupported role %q", column, text))
			}
		}
		if len(normalized) > 0 {
			writes.setSetup(target.parserNode, "spreadsheet", "column_roles", normalized)
		}
	}
	if raw, ok := config[namesKey]; ok && raw != nil {
		names, ok := raw.([]any)
		if !ok {
			return fmt.Errorf("%s must be a list, got %T", namesKey, raw)
		}
		out := make([]any, 0, len(names))
		for _, name := range names {
			text, ok := name.(string)
			if !ok || text == "" {
				row.retire(namesKey, fmt.Sprintf("dropping non-string column name %v", name))
				continue
			}
			out = append(out, text)
		}
		if len(out) > 0 {
			writes.setSetup(target.parserNode, "spreadsheet", "column_names", out)
		}
	}
	return nil
}

// ingestionLayoutModelReference reports whether a layout_recognize value names a
// VLM model rather than a parse engine: either a "<llm>@<instance>@<provider>"
// composite reference or a bare tenant model id.
func ingestionLayoutModelReference(raw string) bool {
	if strings.Contains(raw, "@") {
		return true
	}
	compact := strings.ReplaceAll(raw, "-", "")
	if len(compact) != 32 {
		return false
	}
	for _, r := range compact {
		if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F')) {
			return false
		}
	}
	return true
}

// ingestionModelReferenceEngine returns the engine segment of a composite model
// reference ("name@instance@provider" -> "provider"), or "" for a bare id.
func ingestionModelReferenceEngine(raw string) string {
	idx := strings.LastIndex(raw, "@")
	if idx < 0 {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(raw[idx+1:]))
}

// convertIngestionChunker moves the flat chunking settings onto the row's
// chunker node. Which settings have a home depends on the chunker: only
// GeneralChunker and TokenChunker read a token size, delimiter list, overlap and
// context sizes.
func convertIngestionChunker(config map[string]any, target builtinIngestionTarget, writes nodeWrites, row ingestionConfigRow) error {
	convertIngestionChunkTokenNum(config, target, writes, row)
	if err := convertIngestionDelimiter(config, target, writes, row); err != nil {
		return err
	}
	convertIngestionOverlappedPercent(config, target, writes, row)
	convertIngestionContextSizes(config, target, writes, row)
	return convertIngestionParentChild(config, target, writes, row)
}

func ingestionConfigInt(raw any) (int, bool) {
	if n, ok := raw.(json.Number); ok {
		f, err := n.Float64()
		return int(f), err == nil
	}
	return common.ToInt(raw)
}

// convertIngestionChunkTokenNum maps the flat token count onto the target
// chunker's own param name. The meaning is not uniform across chunkers, so each
// case states its own mapping or refuses.
func convertIngestionChunkTokenNum(config map[string]any, target builtinIngestionTarget, writes nodeWrites, row ingestionConfigRow) {
	raw, ok := config["chunk_token_num"]
	if !ok || raw == nil {
		// Absent or null means "the default", which the template already
		// supplies: nothing is lost by deleting the flat key.
		return
	}
	size, valid := ingestionConfigInt(raw)
	if !valid {
		row.retire("chunk_token_num", fmt.Sprintf("%v is not an integer", raw))
		return
	}
	switch target.chunker {
	case "GeneralChunker":
		// 0 is legal here and means "no split window".
		if size < 0 {
			row.retire("chunk_token_num", fmt.Sprintf("%d is negative", size))
			return
		}
		writes.set(target.chunkerNode, "chunk_token_size", size)
	case "TokenChunker":
		// schema/chunker.go rejects a non-positive chunk_token_size.
		if size <= 0 {
			row.retire("chunk_token_num", fmt.Sprintf("%d is not a positive chunk size", size))
			return
		}
		writes.set(target.chunkerNode, "chunk_token_size", size)
	case "TitleChunker":
		// Legacy chunk_token_num was a naive_merge target, whereas
		// chunk_token_cap is a hard ceiling. Values outside the accepted
		// 128..8000 range, including 0, are not valid caps, so drop the setting
		// and keep the template default (512).
		if size < 128 || size > 8000 {
			row.retire("chunk_token_num", fmt.Sprintf("%d is outside the title chunker's accepted 128..8000 range", size))
			return
		}
		writes.set(target.chunkerNode, "chunk_token_cap", size)
	default:
		row.retire("chunk_token_num", fmt.Sprintf("%s has no token size parameter", target.chunker))
	}
}

// convertIngestionDelimiter maps the flat delimiter string onto the canonical
// delimiter list, using the same parser the write path uses
// (pipeline.normalizeGeneralComponentParams), so a migrated row and an
// API-written row carry byte-identical lists.
func convertIngestionDelimiter(config map[string]any, target builtinIngestionTarget, writes nodeWrites, row ingestionConfigRow) error {
	raw, ok := config["delimiter"]
	if !ok || raw == nil {
		return nil
	}
	if !target.acceptsChunkParams() {
		row.retire("delimiter", fmt.Sprintf("%s splits on its own structure", target.chunker))
		return nil
	}
	text, ok := raw.(string)
	if !ok {
		return fmt.Errorf("delimiter must be a string, got %T", raw)
	}
	if text == "" {
		// Python declares min_length 1; an empty value has no split points.
		return nil
	}
	delimiters := parserchunk.ParseDelimiterField(text)
	if len(delimiters) == 0 {
		return nil
	}
	out := make([]any, 0, len(delimiters))
	for _, delimiter := range delimiters {
		out = append(out, delimiter)
	}
	writes.set(target.chunkerNode, "delimiters", out)
	return nil
}

// convertIngestionOverlappedPercent copies the overlap across unchanged. The
// runtime normalizes it (schema.NormalizeOverlappedPercent turns a 0..1 fraction
// into a whole percentage and clamps it), which is where the API leaves the value
// too, so the stored number stays the user's own.
func convertIngestionOverlappedPercent(config map[string]any, target builtinIngestionTarget, writes nodeWrites, row ingestionConfigRow) {
	raw, ok := config["overlapped_percent"]
	if !ok || raw == nil {
		return
	}
	if !target.acceptsChunkParams() {
		row.retire("overlapped_percent", fmt.Sprintf("%s has no overlap parameter", target.chunker))
		return
	}
	if _, ok := common.ToFloat(raw); !ok {
		row.retire("overlapped_percent", fmt.Sprintf("%v is not a number", raw))
		return
	}
	writes.set(target.chunkerNode, "overlapped_percent", raw)
}

// convertIngestionContextSizes moves the table and image context windows. Only
// the general and token chunkers grew them in Go; the title, manual and one
// chunkers Python used them with have no such parameter.
func convertIngestionContextSizes(config map[string]any, target builtinIngestionTarget, writes nodeWrites, row ingestionConfigRow) {
	for _, key := range []string{"table_context_size", "image_context_size"} {
		raw, ok := config[key]
		if !ok || raw == nil {
			continue
		}
		if !target.acceptsChunkParams() {
			row.retire(key, fmt.Sprintf("%s has no context size parameter", target.chunker))
			continue
		}
		size, valid := ingestionConfigInt(raw)
		if !valid || size < 0 {
			row.retire(key, fmt.Sprintf("%v is not a non-negative integer", raw))
			continue
		}
		writes.set(target.chunkerNode, key, size)
	}
}

// convertIngestionParentChild folds the three shapes the parent/child setting was
// stored in into the component-scoped group the chunker reads, and derives the
// children_delimiters array from it. Both halves are needed: the group is what
// the write path keeps, children_delimiters is what the chunker reads at run time
// (pipeline.ApplyParentChildChunkerConfig derives it while writing, which never
// runs for a row this migration rewrites).
func convertIngestionParentChild(config map[string]any, target builtinIngestionTarget, writes nodeWrites, row ingestionConfigRow) error {
	groupRaw, hasGroup := config["parent_child"]
	enabledRaw, hasEnabled := config["enable_children"]
	delimiterRaw, hasDelimiter := config["children_delimiter"]
	if !hasGroup && !hasEnabled && !hasDelimiter {
		return nil
	}
	if !target.acceptsChunkParams() {
		row.retire("parent_child", fmt.Sprintf("%s cannot split parent chunks into children", target.chunker))
		return nil
	}

	useParentChild := false
	useFromGroup := false
	childrenDelimiter := ""
	delimiterFromGroup := false
	if hasGroup && groupRaw != nil {
		group, ok := groupRaw.(map[string]any)
		if !ok {
			return fmt.Errorf("parent_child must be an object, got %T", groupRaw)
		}
		if raw, exists := group["use_parent_child"]; exists && raw != nil {
			enabled, ok := raw.(bool)
			if !ok {
				return fmt.Errorf("parent_child.use_parent_child must be a boolean, got %T", raw)
			}
			useParentChild, useFromGroup = enabled, true
		}
		if text, ok := group["children_delimiter"].(string); ok {
			childrenDelimiter, delimiterFromGroup = text, true
		}
	}
	// The flat keys are the Python-era shape and rank below the group: on a row
	// that carries both, the current shape would otherwise be overruled by a
	// stale sibling.
	if hasEnabled && enabledRaw != nil && !useFromGroup {
		enabled, ok := enabledRaw.(bool)
		if !ok {
			return fmt.Errorf("enable_children must be a boolean, got %T", enabledRaw)
		}
		useParentChild = enabled
	}
	if hasDelimiter && delimiterRaw != nil && !delimiterFromGroup {
		text, ok := delimiterRaw.(string)
		if !ok {
			return fmt.Errorf("children_delimiter must be a string, got %T", delimiterRaw)
		}
		childrenDelimiter = text
	}
	if !delimiterFromGroup && (!hasDelimiter || delimiterRaw == nil) {
		childrenDelimiter = "\n"
	}
	if !useFromGroup && (!hasEnabled || enabledRaw == nil) && hasDelimiter {
		useParentChild = childrenDelimiter != ""
	}
	childrenDelimiter = decodePythonChildDelimiter(childrenDelimiter)
	group := map[string]any{"use_parent_child": useParentChild, "children_delimiter": childrenDelimiter}
	if node, ok := config[target.chunkerNode].(map[string]any); ok {
		if raw, present := node["parent_child"]; present {
			existing, ok := raw.(map[string]any)
			if !ok {
				return fmt.Errorf("%s.parent_child is not an object", target.chunkerNode)
			}
			for key, value := range existing {
				group[key] = value
			}
		}
	}
	useParentChild, _ = group["use_parent_child"].(bool)
	childrenDelimiter, _ = group["children_delimiter"].(string)
	writes.set(target.chunkerNode, "parent_child", group)
	children := []any{}
	if useParentChild {
		for _, delimiter := range parserchunk.ParseDelimiterField(childrenDelimiter) {
			children = append(children, delimiter)
		}
	}
	writes.set(target.chunkerNode, "children_delimiters", children)
	return nil
}

// Python decodes escaped control characters before splitting child chunks.
// Unknown escapes retain their backslash, as unicode_escape does.
func decodePythonChildDelimiter(text string) string {
	var out strings.Builder
	for len(text) > 0 {
		if text[0] == '\\' {
			char, _, tail, err := strconv.UnquoteChar(text, '"')
			if err == nil {
				out.WriteRune(char)
				text = tail
				continue
			}
		}
		out.WriteByte(text[0])
		text = text[1:]
	}
	return out.String()
}

// convertIngestionTokenizer moves the filename weight onto the row's tokenizer.
// A null weight is left alone so the tokenizer default (0.1) applies, and
// the flat key is deleted either way.
func convertIngestionTokenizer(config map[string]any, target builtinIngestionTarget, writes nodeWrites, row ingestionConfigRow) error {
	raw, ok := config["filename_embd_weight"]
	if !ok {
		return nil
	}
	// search_method and fields belong to the flow Tokenizer component; the flat
	// config never carried them, so they are neither migrated nor deleted here
	// (the extractor migration leaves topn_tags/tag_kb_ids alone for the same
	// reason).
	if raw == nil {
		return nil
	}
	weight, ok := common.ToFloat(raw)
	if !ok {
		return fmt.Errorf("filename_embd_weight must be a number, got %T", raw)
	}
	if _, isText := raw.(string); isText {
		// A numeric string reached the field; store the number the runtime will
		// actually use rather than the string it happens to parse.
		writes.set(target.tokenizerNode, "filename_embd_weight", weight)
		return nil
	}
	writes.set(target.tokenizerNode, "filename_embd_weight", raw)
	return nil
}

// extractorLegacyNodeFlatKeys are the Extractor node keys rewritten into the
// modular groups. "metadata" is deliberately absent: on a node it is the target
// group, while at the parser_config root it is the flat transport key.
var extractorLegacyNodeFlatKeys = []string{
	"auto_keywords", "keywords_sys_prompt",
	"auto_questions", "questions_sys_prompt",
	"auto_tags", "tag_file_id",
	"enable_summary", "sys_prompt", "field_name",
	"enable_metadata", "metadata_config", "built_in_metadata", "fields",
}

var extractorFlatKeys = append(append([]string{}, extractorLegacyNodeFlatKeys...), "metadata")

func hasExtractorFlatKey(config map[string]any) bool {
	for _, key := range extractorFlatKeys {
		if _, ok := config[key]; ok {
			return true
		}
	}
	return false
}

// hasLegacyExtractorNodeFlatKey reports whether an Extractor node still carries
// a flat key or a pre-modular metadata value. A node's modular "metadata" group
// is the target shape and is not legacy.
func hasLegacyExtractorNodeFlatKey(params map[string]any) bool {
	for _, key := range extractorLegacyNodeFlatKeys {
		if _, ok := params[key]; ok {
			return true
		}
	}
	raw, ok := params["metadata"]
	return ok && !isExtractorMetadataGroupValue(raw)
}

// BuiltinIngestionExtractorNode returns the component that owns extraction
// settings for a built-in parser, or an empty string if it has no Extractor.
func BuiltinIngestionExtractorNode(parserID string) string {
	return ingestionTargets[strings.ToLower(strings.TrimSpace(parserID))].extractorNode
}

// migrateExtractorConfig rewrites legacy top-level extraction settings.
// Existing node fields win over flat top-level values. A modular metadata
// transport object replaces node metadata, matching
// ApplyComponentScopedParserConfig. Unsupported inputs return an error before
// the config is mutated.
func migrateExtractorConfig(config map[string]any, parserID string, pipelineID *string) (bool, error) {
	if !hasExtractorFlatKey(config) {
		return false, nil
	}
	fieldName, _ := config["field_name"].(string)
	var targets []map[string]any
	var newNode map[string]any
	var extractorNode string
	if pipelineID == nil || strings.TrimSpace(*pipelineID) == "" {
		extractorNode = BuiltinIngestionExtractorNode(parserID)
		if extractorNode == "" {
			return false, nil
		}
		if raw, exists := config[extractorNode]; exists {
			node, ok := raw.(map[string]any)
			if !ok {
				return false, fmt.Errorf("%s is not an object", extractorNode)
			}
			targets = append(targets, node)
		} else {
			newNode = map[string]any{}
			targets = append(targets, newNode)
		}
	} else {
		for _, id := range common.SortedExtractorKeys(config) {
			if node, ok := config[id].(map[string]any); ok {
				targets = append(targets, node)
			}
		}
		if len(targets) == 0 {
			return false, nil
		}
	}
	// Convert a target node's own pre-modular keys before applying the
	// top-level flat values, so the node's explicit values keep precedence.
	for _, node := range targets {
		if fieldName, _ := node["field_name"].(string); fieldName != "" && extractorSysPromptGroup(fieldName) == "" {
			common.Warn("Extractor field_name has no Go consumer; dropping",
				zap.String("component", extractorNode),
				zap.String("field_name", fieldName))
		}
		if _, err := normalizeLegacyExtractorNode(node); err != nil {
			return false, err
		}
	}
	groups, replaceMetadata, err := convertPythonExtractorGroups(config, extractorSysPromptGroup(fieldName))
	if err != nil {
		return false, err
	}
	for _, node := range targets {
		if _, err := applyExtractorGroups(node, groups, replaceMetadata); err != nil {
			return false, err
		}
	}
	if newNode != nil && len(groups) > 0 {
		config[extractorNode] = newNode
	}
	for _, key := range extractorFlatKeys {
		delete(config, key)
	}
	if fieldName != "" && fieldName != "summary" {
		common.Warn("Extractor field_name has no Go consumer; dropping",
			zap.String("field_name", fieldName),
			zap.String("parser_id", parserID))
	}
	return true, nil
}

// applyExtractorGroups merges the converted groups into one Extractor node.
// Existing node fields win per field; a dataset-level metadata transport object
// replaces the node's metadata group. Legacy flat keys are removed afterwards.
func applyExtractorGroups(params map[string]any, groups map[string]map[string]any, replaceMetadata bool) (bool, error) {
	changed := false
	for name := range groups {
		if name == "metadata" {
			if raw, exists := params[name]; exists && !replaceMetadata && isExtractorMetadataGroupValue(raw) {
				if _, ok := raw.(map[string]any); !ok {
					return false, fmt.Errorf("%s group is not an object", name)
				}
			}
			continue
		}
		if raw, exists := params[name]; exists {
			if _, ok := raw.(map[string]any); !ok {
				return false, fmt.Errorf("%s group is not an object", name)
			}
		}
	}
	for name, defaults := range groups {
		if name == "metadata" {
			existing, exists := params[name]
			if !exists || replaceMetadata || !isExtractorMetadataGroupValue(existing) {
				params[name] = maps.Clone(defaults)
				changed = true
				continue
			}
		}
		group, ok := params[name].(map[string]any)
		if !ok {
			params[name] = maps.Clone(defaults)
			changed = true
			continue
		}
		for key, value := range defaults {
			if _, exists := group[key]; !exists {
				group[key] = value
				changed = true
			}
		}
	}
	for _, key := range extractorLegacyNodeFlatKeys {
		if _, exists := params[key]; exists {
			delete(params, key)
			changed = true
		}
	}
	return changed, nil
}

// extractorSysPromptGroup returns the modular group a legacy sys_prompt belongs
// to. The pre-modular Extractor stored one field per node, so a node's
// sys_prompt is that field's prompt; an unknown field has no prompt target.
// An empty field_name is the transitional flat mirror of the summary prompt.
func extractorSysPromptGroup(fieldName string) string {
	switch fieldName {
	case "", "summary":
		return "summary"
	case "keywords", "questions":
		return fieldName
	default:
		return ""
	}
}

func convertPythonExtractorGroups(config map[string]any, sysPromptGroup string) (map[string]map[string]any, bool, error) {
	groups := map[string]map[string]any{}
	for _, field := range []struct{ key, group string }{
		{"auto_keywords", "keywords"},
		{"auto_questions", "questions"},
		{"auto_tags", "tags"},
	} {
		if raw, exists := config[field.key]; exists {
			value, err := extractorTopN(field.key, raw)
			if err != nil {
				return nil, false, err
			}
			groups[field.group] = map[string]any{"top_n": value}
		}
	}
	for _, field := range []struct{ key, group string }{
		{"keywords_sys_prompt", "keywords"},
		{"questions_sys_prompt", "questions"},
	} {
		if raw, exists := config[field.key]; exists {
			value, err := extractorString(field.key, raw)
			if err != nil {
				return nil, false, err
			}
			if groups[field.group] == nil {
				groups[field.group] = map[string]any{}
			}
			groups[field.group]["system_prompt"] = value
		}
	}
	if raw, exists := config["sys_prompt"]; exists && sysPromptGroup != "" {
		value, err := extractorString("sys_prompt", raw)
		if err != nil {
			return nil, false, err
		}
		if groups[sysPromptGroup] == nil {
			groups[sysPromptGroup] = map[string]any{}
		}
		groups[sysPromptGroup]["system_prompt"] = value
	}
	if raw, exists := config["tag_file_id"]; exists {
		value, err := extractorString("tag_file_id", raw)
		if err != nil {
			return nil, false, err
		}
		if groups["tags"] == nil {
			groups["tags"] = map[string]any{}
		}
		groups["tags"]["tag_file_id"] = value
	}
	if raw, exists := config["field_name"]; exists && raw != nil {
		if _, ok := raw.(string); !ok {
			return nil, false, fmt.Errorf("field_name must be a string")
		}
	}
	summary := groups["summary"]
	if raw, exists := config["enable_summary"]; exists {
		value, err := extractorBool("enable_summary", raw)
		if err != nil {
			return nil, false, err
		}
		if summary == nil {
			summary = map[string]any{}
			groups["summary"] = summary
		}
		summary["enabled"] = value
	} else if field, _ := config["field_name"].(string); field == "summary" {
		if summary == nil {
			summary = map[string]any{}
			groups["summary"] = summary
		}
		summary["enabled"] = true
	}
	metadata, replaceMetadata, err := convertExtractorMetadataGroups(config)
	if err != nil {
		return nil, false, err
	}
	if metadata != nil {
		groups["metadata"] = metadata
	}
	return groups, replaceMetadata, nil
}

func extractorTopN(field string, raw any) (int, error) {
	if raw == nil {
		return 0, nil
	}
	value, ok := common.ToFloat(raw)
	if _, text := raw.(string); text || !ok || math.IsNaN(value) || math.IsInf(value, 0) || value < 0 || math.Trunc(value) != value {
		return 0, fmt.Errorf("%s must be a non-negative integer", field)
	}
	return int(value), nil
}

func extractorString(field string, raw any) (string, error) {
	if raw == nil {
		return "", nil
	}
	value, ok := raw.(string)
	if !ok {
		return "", fmt.Errorf("%s must be a string", field)
	}
	return value, nil
}

func extractorBool(field string, raw any) (bool, error) {
	switch value := raw.(type) {
	case nil:
		return false, nil
	case bool:
		return value, nil
	case float64, float32, int, int32, int64, json.Number:
		if n, ok := common.ToFloat(value); ok && (n == 0 || n == 1) {
			return n == 1, nil
		}
	}
	return false, fmt.Errorf("%s must be bool or 0/1", field)
}

// isExtractorMetadataGroupValue distinguishes the modular metadata group from
// the legacy flat field list / JSON Schema that share the "metadata" key.
func isExtractorMetadataGroupValue(raw any) bool {
	obj, ok := raw.(map[string]any)
	if !ok {
		return false
	}
	if len(obj) == 0 {
		return true
	}
	for _, key := range []string{"enabled", "metadata", "built_in_metadata"} {
		if _, exists := obj[key]; exists {
			return true
		}
	}
	return false
}

func convertExtractorMetadataGroups(config map[string]any) (map[string]any, bool, error) {
	rawMetadata, hasMetadata := config["metadata"]
	group := map[string]any(nil)
	replaceMetadata := false
	if obj, ok := rawMetadata.(map[string]any); ok && isExtractorMetadataGroupValue(obj) {
		group = maps.Clone(obj)
		replaceMetadata = true
	}
	if group == nil {
		if raw, exists := config["metadata_config"]; exists && raw != nil {
			obj, ok := raw.(map[string]any)
			if !ok {
				return nil, false, fmt.Errorf("metadata_config must be an object")
			}
			group = maps.Clone(obj)
		}
	}
	_, hasToggle := config["enable_metadata"]
	_, hasBuiltIn := config["built_in_metadata"]
	_, hasFields := config["fields"]
	if group == nil && !hasMetadata && !hasToggle && !hasBuiltIn && !hasFields {
		return nil, false, nil
	}
	if group == nil {
		group = map[string]any{}
	}
	if raw, exists := group["enabled"]; exists {
		value, err := extractorBool("metadata.enabled", raw)
		if err != nil {
			return nil, false, err
		}
		group["enabled"] = value
	} else if raw, exists := config["enable_metadata"]; exists {
		value, err := extractorBool("enable_metadata", raw)
		if err != nil {
			return nil, false, err
		}
		group["enabled"] = value
	} else {
		group["enabled"] = false
	}

	var rawFields any
	if value, exists := group["metadata"]; exists {
		rawFields = value
	} else if hasMetadata && !isExtractorMetadataGroupValue(rawMetadata) {
		rawFields = rawMetadata
	} else if hasFields {
		rawFields = config["fields"]
	}
	fields, err := convertExtractorMetadataFields(rawFields)
	if err != nil {
		return nil, false, fmt.Errorf("metadata: %w", err)
	}
	group["metadata"] = fields

	var rawBuiltIn any
	if value, exists := group["built_in_metadata"]; exists {
		rawBuiltIn = value
	} else if hasBuiltIn {
		rawBuiltIn = config["built_in_metadata"]
	}
	builtIn, err := convertExtractorMetadataFields(rawBuiltIn)
	if err != nil {
		return nil, false, fmt.Errorf("built_in_metadata: %w", err)
	}
	group["built_in_metadata"] = builtIn
	return group, replaceMetadata, nil
}

// convertExtractorMetadataFields accepts field lists and flat JSON Schemas that
// fit MetadataFieldDef. Constraints the target cannot express are rejected.
func convertExtractorMetadataFields(raw any) ([]common.MetadataFieldDef, error) {
	if raw == nil {
		return []common.MetadataFieldDef{}, nil
	}
	if defs, ok := raw.([]common.MetadataFieldDef); ok {
		return defs, nil
	}
	if list, ok := raw.([]map[string]any); ok {
		items := make([]any, len(list))
		for index, item := range list {
			items[index] = item
		}
		raw = items
	}
	if schema, ok := raw.(map[string]any); ok {
		if len(schema) == 0 {
			return []common.MetadataFieldDef{}, nil
		}
		for key := range schema {
			if key != "type" && key != "properties" && key != "additionalProperties" {
				return nil, fmt.Errorf("unsupported JSON Schema keyword %s", key)
			}
		}
		properties, ok := schema["properties"].(map[string]any)
		if !ok || schema["type"] != "object" || schema["additionalProperties"] != false {
			return nil, fmt.Errorf("expected flat object schema with additionalProperties=false")
		}
		names := make([]string, 0, len(properties))
		for name := range properties {
			names = append(names, name)
		}
		sort.Strings(names)
		fields := make([]any, 0, len(names))
		for _, name := range names {
			prop, ok := properties[name].(map[string]any)
			if !ok {
				return nil, fmt.Errorf("property %s is not an object", name)
			}
			for key := range prop {
				if key != "type" && key != "description" && key != "enum" {
					return nil, fmt.Errorf("unsupported property constraint %s.%s", name, key)
				}
			}
			field := maps.Clone(prop)
			field["key"] = name
			fields = append(fields, field)
		}
		raw = fields
	}
	list, ok := raw.([]any)
	if !ok {
		return nil, fmt.Errorf("expected field list")
	}
	normalized := make([]any, 0, len(list))
	for _, rawField := range list {
		field, ok := rawField.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("field is not an object")
		}
		key, ok := field["key"].(string)
		if !ok || key == "" || strings.TrimSpace(key) != key {
			return nil, fmt.Errorf("field requires a non-empty key without surrounding whitespace")
		}
		for _, name := range []string{"type", "description", "descriptions"} {
			if value := field[name]; value != nil {
				if _, ok := value.(string); !ok {
					return nil, fmt.Errorf("%s.%s must be a string", key, name)
				}
			}
		}
		if value := field["enum"]; value != nil {
			values, ok := value.([]any)
			if !ok {
				return nil, fmt.Errorf("%s.enum must be a string list", key)
			}
			for _, value := range values {
				if _, ok := value.(string); !ok {
					return nil, fmt.Errorf("%s.enum must be a string list", key)
				}
			}
		}
		item := maps.Clone(field)
		if description, _ := item["description"].(string); description == "" {
			item["description"] = item["descriptions"]
		}
		normalized = append(normalized, item)
	}
	return common.MetadataFieldDefsFromRaw(normalized), nil
}

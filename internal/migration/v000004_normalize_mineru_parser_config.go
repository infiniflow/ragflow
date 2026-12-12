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
	"strings"

	"ragflow/internal/common"
	"ragflow/internal/entity"

	"gorm.io/gorm"
)

func init() {
	register("Normalize MinerU parser configs", normalizeMineruParserConfigs)
}

// isMinerUProvider reports whether a composite selector's provider segment
// names a MinerU engine. Only the last "@" segment decides: an instance named
// "mineru-prod" on another provider must not be mistaken for MinerU.
func isMinerUProvider(provider string) bool {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "mineru", "mineru.net":
		return true
	}
	return false
}

// isMiniCPMOCRProvider reports whether a selector segment names the
// MiniCPM-OCR engine or provider. MiniCPM-OCR is a first-class unified engine:
// parse_method carries the engine token and layout_recognizer keeps the
// instance selector.
func isMiniCPMOCRProvider(provider string) bool {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "minicpm-ocr", "minicpm_ocr", "minicpm ocr":
		return true
	}
	return false
}

// isScopeExternalOCRProvider reports whether a provider segment is an OCR
// engine other than deepdoc/mineru whose selector is routed by the legacy
// dispatch path (and must not be hijacked by the unified deepdoc guard).
func isScopeExternalOCRProvider(provider string) bool {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "nace", "paddleocr", "paddleocr.local",
		"somark", "opendataloader", "unlimited-ocr", "unlimited-ocr-2",
		"mistral ocr", "monkeyocr", "monkeyocrv2":
		return true
	}
	return false
}

// compositeProvider returns the provider segment of a composite selector, or
// the empty string when value is not a composite.
func compositeProvider(value string) string {
	if !strings.Contains(value, "@") {
		return ""
	}
	_, _, provider, err := common.ParseCompositeModelName(value)
	if err != nil {
		return ""
	}
	return provider
}

// normalizePDFSetup applies the unified contract to one PDF parser setup. It
// is idempotent: every rule writes a target state, not an incremental delta.
func normalizePDFSetup(setup map[string]any) bool {
	method, _ := setup["parse_method"].(string)
	layout, _ := setup["layout_recognizer"].(string)
	method = strings.TrimSpace(method)
	layout = strings.TrimSpace(layout)
	changed := false

	// Rule 1: a composite selector in parse_method is split into an engine
	// token plus an instance selector in layout_recognizer.
	if provider := compositeProvider(method); provider != "" {
		if isMinerUProvider(provider) {
			setup["parse_method"] = "mineru"
			if layout == "" {
				setup["layout_recognizer"] = method
			}
			changed = true
		} else if isMiniCPMOCRProvider(provider) {
			setup["parse_method"] = "minicpm-ocr"
			if layout == "" {
				setup["layout_recognizer"] = method
			}
			changed = true
		}
	}

	// Re-read after rule 1.
	method, _ = setup["parse_method"].(string)
	layout, _ = setup["layout_recognizer"].(string)
	method = strings.TrimSpace(method)
	layout = strings.TrimSpace(layout)

	// Canonicalize a bare MiniCPM-OCR engine token left in parse_method.
	if isMiniCPMOCRProvider(method) && method != "minicpm-ocr" {
		setup["parse_method"] = "minicpm-ocr"
		method = "minicpm-ocr"
		changed = true
	}

	// Rule 2: an engine token left in layout_recognizer moves to
	// parse_method, and layout is cleared.
	if isMinerUProvider(layout) {
		setup["parse_method"] = "mineru"
		setup["layout_recognizer"] = ""
		changed = true
	} else if isMiniCPMOCRProvider(layout) {
		setup["parse_method"] = "minicpm-ocr"
		setup["layout_recognizer"] = ""
		changed = true
	} else if provider := compositeProvider(layout); provider != "" {
		// Rule 3: a composite selector in layout_recognizer names an instance.
		// MinerU and MiniCPM-OCR selectors must make the engine explicit;
		// pseudo-deepdoc placeholders in front of scope-external OCR selectors
		// are cleared so the strict unified guard does not hijack them.
		if isMinerUProvider(provider) && method == "" {
			setup["parse_method"] = "mineru"
			changed = true
		} else if isMinerUProvider(provider) && strings.EqualFold(method, "deepdoc") {
			// A MinerU selector left behind a pseudo-deepdoc placeholder (the
			// typical Python migration product) must be relocated like the
			// scope-external engines, otherwise the strict guard hijacks it.
			setup["parse_method"] = layout
			setup["layout_recognizer"] = ""
			changed = true
		} else if isMiniCPMOCRProvider(provider) &&
			(method == "" || strings.EqualFold(method, "deepdoc")) {
			// Like MinerU but under the unified contract: the selector stays in
			// layout_recognizer as the instance, and parse_method names the
			// engine.
			setup["parse_method"] = "minicpm-ocr"
			changed = true
		} else if isScopeExternalOCRProvider(provider) && strings.EqualFold(method, "deepdoc") {
			// A pseudo-deepdoc placeholder in front of a scope-external OCR
			// selector: move the selector into parse_method (where the legacy
			// dispatch probes it) and clear layout. An empty parse_method is
			// rejected by ParserComponent.Check, so it is not an option.
			setup["parse_method"] = layout
			setup["layout_recognizer"] = ""
			changed = true
		}
	}

	// Rule 6: the retired deepdoc_instance_id field merges into layout.
	// Re-read layout because Rule 2/3 may have rewritten it; using a stale
	// value here would drop the instance ID when a selector was relocated.
	layout, _ = setup["layout_recognizer"].(string)
	layout = strings.TrimSpace(layout)
	if instanceID, ok := setup["deepdoc_instance_id"].(string); ok && strings.TrimSpace(instanceID) != "" {
		if strings.TrimSpace(layout) == "" {
			setup["layout_recognizer"] = strings.TrimSpace(instanceID)
		}
		delete(setup, "deepdoc_instance_id")
		changed = true
	} else if _, ok := setup["deepdoc_instance_id"]; ok {
		delete(setup, "deepdoc_instance_id")
		changed = true
	}
	return changed
}

// normalizeInParserConfig walks every parser node's PDF setup in one
// parser_config value.
func normalizeInParserConfig(cfg entity.JSONMap) bool {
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
		if normalizePDFSetup(rawPDF) {
			changed = true
		}
	}
	return changed
}

// parserConfigRow reads id and raw parser_config text. Keeping the payload as
// a string lets us skip malformed rows instead of aborting the whole migration
// on a JSONMap.Scan error (mirrors the legacy converter's parseParserConfig).
type parserConfigRow struct {
	ID           string  `gorm:"column:id"`
	ParserConfig *string `gorm:"column:parser_config"`
}

func normalizeRawParserConfig(raw *string) (entity.JSONMap, bool) {
	if raw == nil || strings.TrimSpace(*raw) == "" {
		return nil, false
	}
	cfg := make(map[string]any)
	if err := json.Unmarshal([]byte(*raw), &cfg); err != nil {
		return nil, false
	}
	return entity.JSONMap(cfg), true
}

func normalizeOneTable(ctx context.Context, db *gorm.DB, table string) error {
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
				if normalizeInParserConfig(cfg) {
					if err := tx.Table(table).Where("id = ?", rows[i].ID).
						Update("parser_config", cfg).Error; err != nil {
						return err
					}
				}
			}
			return nil
		}).Error
}

// normalizeMineruParserConfigs rewrites stored PDF parser setups to the unified
// parse_method/layout_recognizer contract.
func normalizeMineruParserConfigs(ctx context.Context, db *gorm.DB) error {
	for _, table := range []string{"knowledgebase", "document"} {
		if err := normalizeOneTable(ctx, db, table); err != nil {
			return err
		}
	}
	return nil
}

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

package pipeline

import (
	"reflect"
	"slices"
	"testing"

	"ragflow/internal/entity"
)

func parserFamilyKeys(t *testing.T, parserNode map[string]any) []string {
	t.Helper()
	nonFamilies := map[string]bool{
		"enable_vision_enhancement": true,
		"vlm":                       true,
		"outputs":                   true,
		"allowed_output_format":     true,
	}
	var keys []string
	for k, v := range parserNode {
		if nonFamilies[k] {
			continue
		}
		if _, ok := v.(map[string]any); ok {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)
	return keys
}

func TestNormalizeBuiltinParserConfig_GeneralSparsePDFBackfillsAllFamilies(t *testing.T) {
	stored := entity.JSONMap{
		"Parser:HipSignsRhyme": map[string]any{
			"pdf": map[string]any{"parse_method": "deepdoc"},
		},
		"GeneralChunker:SixApplesFall": map[string]any{
			"chunk_token_size": float64(256),
		},
		"raptor": map[string]any{"use_raptor": false},
	}

	for _, parserID := range []string{"general", "naive"} {
		t.Run(parserID, func(t *testing.T) {
			got := NormalizeBuiltinParserConfig(parserID, nil, stored)

			parserNode, ok := got["Parser:HipSignsRhyme"].(map[string]any)
			if !ok {
				t.Fatalf("missing Parser:HipSignsRhyme: %#v", got)
			}
			wantFamilies := []string{"doc", "docx", "email", "html", "image", "markdown", "pdf", "spreadsheet", "text&code"}
			if families := parserFamilyKeys(t, parserNode); !reflect.DeepEqual(families, wantFamilies) {
				t.Fatalf("families = %v, want %v", families, wantFamilies)
			}
			pdf, _ := parserNode["pdf"].(map[string]any)
			if pdf["parse_method"] != "deepdoc" {
				t.Fatalf("pdf.parse_method = %v, want deepdoc", pdf["parse_method"])
			}
			chunker, _ := got["GeneralChunker:SixApplesFall"].(map[string]any)
			if chunker["chunk_token_size"] != float64(256) {
				t.Fatalf("chunk_token_size = %v, want 256", chunker["chunk_token_size"])
			}
			if _, ok := got["raptor"]; ok {
				t.Fatalf("legacy flat key raptor survived: %#v", got)
			}
		})
	}
}

func TestNormalizeBuiltinParserConfig_SparsePDFSubkeysPreserveTemplateDefaults(t *testing.T) {
	stored := entity.JSONMap{
		"Parser:HipSignsRhyme": map[string]any{
			"pdf": map[string]any{"mineru_formula_enable": false},
		},
	}

	got := NormalizeBuiltinParserConfig("general", nil, stored)
	parserNode := got["Parser:HipSignsRhyme"].(map[string]any)
	pdf := parserNode["pdf"].(map[string]any)
	if pdf["parse_method"] != "DeepDOC" {
		t.Fatalf("pdf.parse_method = %v, want DeepDOC default preserved", pdf["parse_method"])
	}
	if pdf["mineru_formula_enable"] != false {
		t.Fatalf("pdf.mineru_formula_enable = %v, want false", pdf["mineru_formula_enable"])
	}
}

func assertBuiltinParserFamilies(t *testing.T, parserID, parserNodeID string, stored entity.JSONMap, wantFamilies []string) map[string]any {
	t.Helper()
	got := NormalizeBuiltinParserConfig(parserID, nil, stored)
	parserNode, ok := got[parserNodeID].(map[string]any)
	if !ok {
		t.Fatalf("missing %s in %#v", parserNodeID, got)
	}
	if families := parserFamilyKeys(t, parserNode); !reflect.DeepEqual(families, wantFamilies) {
		t.Fatalf("families = %v, want %v", families, wantFamilies)
	}
	return parserNode
}

func TestNormalizeBuiltinParserConfig_TableSparseAndMissingParser(t *testing.T) {
	wantTableFamilies := []string{"spreadsheet", "text&code"}

	t.Run("kb with spreadsheet only keeps column config and backfills text&code", func(t *testing.T) {
		stored := entity.JSONMap{
			"Parser:HipSignsRhyme": map[string]any{
				"spreadsheet": map[string]any{
					"column_mode":  "manual",
					"column_roles": map[string]any{"a": "indexing"},
				},
			},
		}
		parserNode := assertBuiltinParserFamilies(t, "table", "Parser:HipSignsRhyme", stored, wantTableFamilies)
		ss := parserNode["spreadsheet"].(map[string]any)
		if ss["column_mode"] != "manual" {
			t.Fatalf("spreadsheet.column_mode = %v, want manual", ss["column_mode"])
		}
		if roles, _ := ss["column_roles"].(map[string]any); roles["a"] != "indexing" {
			t.Fatalf("spreadsheet.column_roles = %#v, want a=indexing", ss["column_roles"])
		}
		if _, hasNames := ss["column_names"]; !hasNames {
			t.Fatalf("spreadsheet.column_names default not preserved: %#v", ss)
		}
	})

	t.Run("document with legacy keys and no Parser node gets exact table families", func(t *testing.T) {
		stored := entity.JSONMap{
			"raptor": map[string]any{"use_raptor": false},
		}
		assertBuiltinParserFamilies(t, "table", "Parser:HipSignsRhyme", stored, wantTableFamilies)
	})
}

func TestNormalizeBuiltinParserConfig_MissingParserNodeUsesExactTemplateFamilies(t *testing.T) {
	cases := []struct {
		parserID     string
		parserNodeID string
		wantFamilies []string
	}{
		{"qa", "Parser:HipSignsRhyme", []string{"docx", "markdown", "pdf", "spreadsheet", "text&code"}},
		{"manual", "Parser:HipSignsRhyme", []string{"doc", "docx", "pdf"}},
		{"paper", "Parser:HipSignsRhyme", []string{"pdf"}},
		{"book", "Parser:HipSignsRhyme", []string{"doc", "docx", "html", "pdf", "text&code"}},
		{"laws", "Parser:HipSignsRhyme", []string{"doc", "docx", "html", "markdown", "pdf", "text&code"}},
		{"one", "Parser:HipSignsRhyme", []string{"doc", "docx", "html", "markdown", "pdf", "spreadsheet", "text&code"}},
		{"audio", "Parser:SongsFillAir", []string{"audio"}},
		{"email", "Parser:BirdsFlutterHigh", []string{"email"}},
		{"presentation", "Parser:HipSignsRhyme", []string{"pdf", "slides"}},
		{"picture", "Parser:ViewsCaptureLight", []string{"image", "video"}},
	}

	for _, tc := range cases {
		t.Run(tc.parserID, func(t *testing.T) {
			stored := entity.JSONMap{
				"Extractor:AutoExtractDefault": map[string]any{
					"keywords": map[string]any{"top_n": float64(8)},
				},
				"topn_tags": float64(3),
			}
			got := NormalizeBuiltinParserConfig(tc.parserID, nil, stored)
			parserNode, ok := got[tc.parserNodeID].(map[string]any)
			if !ok {
				t.Fatalf("missing %s in %#v", tc.parserNodeID, got)
			}
			if families := parserFamilyKeys(t, parserNode); !reflect.DeepEqual(families, tc.wantFamilies) {
				t.Fatalf("families = %v, want %v", families, tc.wantFamilies)
			}
			if extractor, hasExtractor := got["Extractor:AutoExtractDefault"].(map[string]any); hasExtractor {
				kw, _ := extractor["keywords"].(map[string]any)
				if kw["top_n"] != float64(8) {
					t.Fatalf("extractor keywords.top_n = %v, want 8", kw["top_n"])
				}
				if _, injected := kw["enabled"]; injected {
					t.Fatalf("extractor keywords unexpectedly injected enabled: %#v", kw)
				}
			}
		})
	}
}

func TestNormalizeBuiltinParserConfig_SkipsCanvasAndUnknownAndPreservesMetadata(t *testing.T) {
	canvasID := "canvas-123"
	canvasConfig := entity.JSONMap{
		"Parser:Custom": map[string]any{"pdf": map[string]any{}},
	}
	if got := NormalizeBuiltinParserConfig("general", &canvasID, canvasConfig); !reflect.DeepEqual(got, canvasConfig) {
		t.Fatalf("canvas config mutated: got %#v, want %#v", got, canvasConfig)
	}

	unknownConfig := entity.JSONMap{"custom": "keep"}
	if got := NormalizeBuiltinParserConfig("unknown_parser", nil, unknownConfig); !reflect.DeepEqual(got, unknownConfig) {
		t.Fatalf("unknown parser config mutated: got %#v, want %#v", got, unknownConfig)
	}

	for _, builtIn := range []any{
		[]any{},
		[]map[string]any{{"key": "author", "type": "string"}},
	} {
		withMeta := entity.JSONMap{
			"metadata": map[string]any{
				"enabled":           true,
				"metadata":          []any{},
				"built_in_metadata": builtIn,
			},
		}
		got := NormalizeBuiltinParserConfig("general", nil, withMeta)
		meta, ok := got["metadata"].(map[string]any)
		if !ok || meta["enabled"] != true {
			t.Fatalf("modular metadata group lost for built_in_metadata=%T: %#v", builtIn, got)
		}
	}
}

func TestNormalizeBuiltinParserConfig_ImageSetupShapePreserved(t *testing.T) {
	t.Run("fresh ocr_enabled setup is not expanded with extra keys", func(t *testing.T) {
		stored := entity.JSONMap{
			"Parser:HipSignsRhyme": map[string]any{
				"image": map[string]any{"ocr_enabled": true},
			},
		}
		got := NormalizeBuiltinParserConfig("general", nil, stored)
		img := got["Parser:HipSignsRhyme"].(map[string]any)["image"].(map[string]any)
		if !reflect.DeepEqual(img, map[string]any{"ocr_enabled": true}) {
			t.Fatalf("image setup = %#v, want {\"ocr_enabled\": true}", img)
		}
	})

	t.Run("legacy VLM image setup without ocr_enabled does not inherit ocr_enabled=true", func(t *testing.T) {
		stored := entity.JSONMap{
			"Parser:HipSignsRhyme": map[string]any{
				"image": map[string]any{"parse_method": "qwen-vl@OpenAI"},
			},
		}
		got := NormalizeBuiltinParserConfig("general", nil, stored)
		img := got["Parser:HipSignsRhyme"].(map[string]any)["image"].(map[string]any)
		if _, hasSwitch := img["ocr_enabled"]; hasSwitch {
			t.Fatalf("legacy image setup unexpectedly gained ocr_enabled: %#v", img)
		}
		if img["parse_method"] != "qwen-vl@OpenAI" {
			t.Fatalf("legacy image parse_method = %v, want qwen-vl@OpenAI", img["parse_method"])
		}
	})
}

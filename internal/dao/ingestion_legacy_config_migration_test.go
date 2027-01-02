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
	"fmt"
	"reflect"
	"strings"
	"testing"

	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
	"gorm.io/gorm"

	"ragflow/internal/common"
)

func readLegacyParserConfig(t *testing.T, db *gorm.DB, table, id string) map[string]any {
	t.Helper()
	var row ingestionConfigMigrationRow
	if err := db.Table(table).Select("id", "parser_config").Where("id = ?", id).Take(&row).Error; err != nil {
		t.Fatal(err)
	}
	if row.ParserConfig == nil {
		return nil
	}
	return decodeIngestionConfig(t, *row.ParserConfig)
}

func readCanvasDSL(t *testing.T, db *gorm.DB, table, id string) map[string]any {
	t.Helper()
	var row canvasDSLMigrationRow
	if err := db.Table(table).Select("id", "dsl").Where("id = ?", id).Take(&row).Error; err != nil {
		t.Fatal(err)
	}
	if row.DSL == nil {
		return nil
	}
	return decodeIngestionConfig(t, *row.DSL)
}

func ingestionLegacyConfigMarkerVersion(t *testing.T, db *gorm.DB) string {
	t.Helper()
	version, err := getDatabaseMigrationVersion(t.Context(), db, ingestionLegacyConfigMarker)
	if err != nil {
		t.Fatalf("failed to read %s: %v", ingestionLegacyConfigMarker, err)
	}
	return version
}

func writeIngestionLegacyConfigMarker(t *testing.T, db *gorm.DB, version string) {
	t.Helper()
	if err := setDatabaseMigrationVersionForMarker(t.Context(), db, ingestionLegacyConfigMarker, version); err != nil {
		t.Fatalf("failed to write %s %s: %v", ingestionLegacyConfigMarker, version, err)
	}
}

func TestIngestionLegacyConfigTargetVersionOrder(t *testing.T) {
	current := parseMigrationVersion(ingestionLegacyConfigTargetVersion)
	previous := parseMigrationVersion(resourceUserIDMigrationTargetVersion)
	if current == "" || previous == "" {
		t.Fatalf("unparseable version: current=%q previous=%q", current, previous)
	}
	if compareMigrationVersion(current, previous) <= 0 {
		t.Fatalf("legacy ingestion target %s must sort after resource target %s",
			ingestionLegacyConfigTargetVersion, resourceUserIDMigrationTargetVersion)
	}
}

func TestMigrateIngestionLegacyConfigsNodeLevel(t *testing.T) {
	db := openIngestionMigrationDB(t)
	const raw = `{
		"Extractor:AutoExtractDefault": {
			"auto_keywords": 4,
			"keywords_sys_prompt": "kw prompt",
			"auto_questions": 2,
			"questions_sys_prompt": "q prompt",
			"auto_tags": 1,
			"tag_file_id": "tag-file",
			"enable_summary": 1,
			"sys_prompt": "summary prompt",
			"metadata_config": {
				"enabled": true,
				"metadata": [{"key": "author"}],
				"built_in_metadata": [{"key": "file_name"}]
			}
		},
		"Extractor:FieldsOnly": {
			"fields": [{"key": "node_field"}],
			"enable_metadata": true
		},
		"TitleChunker:GrumpyGarlicsBake": {
			"method": "group",
			"rules": [{"levels": [{"expression": "^#"}, {"expression": "^##"}]}]
		},
		"TitleChunker:NullLevels": {
			"method": "group",
			"levels": null,
			"rules": [{"levels": [{"expression": "^###"}]}]
		},
		"TitleChunker:BadLevels": {
			"method": "group",
			"levels": ["not-a-group"],
			"rules": [{"levels": [{"expression": "^####"}]}]
		},
		"TitleChunker:EmptyLevels": {
			"method": "group",
			"levels": [],
			"rules": [{"levels": [{"expression": "^#####"}]}]
		},
		"TokenChunker:WarmBreadSmells": {
			"delimiter_mode": "token_size",
			"chunk_token_size": 512
		},
		"TokenChunker:OneChunk": {
			"delimiter_mode": "one"
		},
		"TokenChunker:NullMode": {
			"delimiter_mode": null,
			"chunk_token_size": 128
		}
	}`
	for _, table := range []string{"knowledgebase", "document"} {
		insertIngestionConfig(t, db, table, "row", "general", raw)
	}

	if err := migrateIngestionLegacyConfigs(t.Context(), db); err != nil {
		t.Fatal(err)
	}

	want := decodeIngestionConfig(t, `{
		"Extractor:AutoExtractDefault": {
			"keywords": {"top_n": 4, "system_prompt": "kw prompt"},
			"questions": {"top_n": 2, "system_prompt": "q prompt"},
			"tags": {"top_n": 1, "tag_file_id": "tag-file"},
			"summary": {"enabled": true, "system_prompt": "summary prompt"},
			"metadata": {
				"enabled": true,
				"metadata": [{"key": "author"}],
				"built_in_metadata": [{"key": "file_name"}]
			}
		},
		"Extractor:FieldsOnly": {
			"metadata": {
				"enabled": true,
				"metadata": [{"key": "node_field"}],
				"built_in_metadata": []
			}
		},
		"TitleChunker:GrumpyGarlicsBake": {
			"method": "group",
			"levels": [["^#", "^##"]]
		},
		"TitleChunker:NullLevels": {
			"method": "group",
			"levels": [["^###"]]
		},
		"TitleChunker:BadLevels": {
			"method": "group",
			"levels": [["^####"]]
		},
		"TitleChunker:EmptyLevels": {
			"method": "group",
			"levels": [["^#####"]]
		},
		"TokenChunker:WarmBreadSmells": {
			"delimiter_mode": "delimiter",
			"chunk_token_size": 512
		},
		"TokenChunker:OneChunk": {
			"delimiter_mode": "one"
		},
		"TokenChunker:NullMode": {
			"delimiter_mode": null,
			"chunk_token_size": 128
		}
	}`)
	for _, table := range []string{"knowledgebase", "document"} {
		if got := readLegacyParserConfig(t, db, table, "row"); !reflect.DeepEqual(got, want) {
			t.Fatalf("%s config = %#v; want %#v", table, got, want)
		}
		before := encodeIngestionConfig(t, readLegacyParserConfig(t, db, table, "row"))
		if err := migrateIngestionLegacyConfigs(t.Context(), db); err != nil {
			t.Fatal(err)
		}
		after := encodeIngestionConfig(t, readLegacyParserConfig(t, db, table, "row"))
		if after != before {
			t.Fatalf("%s second run changed config:\nbefore %s\nafter  %s", table, before, after)
		}
	}
	if got := ingestionLegacyConfigMarkerVersion(t, db); got != ingestionLegacyConfigTargetVersion {
		t.Fatalf("%s = %q; want %q", ingestionLegacyConfigMarker, got, ingestionLegacyConfigTargetVersion)
	}
}

// TestMigrateIngestionLegacyConfigsFieldNameRouting keeps the prompt of a
// pre-modular one-field-per-node Extractor with the group that node extracted.
// The same node shape appears in parser_config snapshots and canvas DSLs.
func TestMigrateIngestionLegacyConfigsFieldNameRouting(t *testing.T) {
	db := openIngestionMigrationDB(t)
	const nodes = `{
		"Extractor:Summary": {"field_name": "summary", "sys_prompt": "summary prompt"},
		"Extractor:Keywords": {"field_name": "keywords", "sys_prompt": "keywords prompt"},
		"Extractor:Questions": {"field_name": "questions", "sys_prompt": "questions prompt"},
		"Extractor:Metadata": {
			"field_name": "metadata",
			"sys_prompt": "metadata prompt",
			"metadata_config": {"enabled": true, "metadata": [{"key": "author"}], "built_in_metadata": []}
		},
		"Extractor:Unnamed": {"sys_prompt": "plain prompt"}
	}`
	insertIngestionConfig(t, db, "document", "row", "naive", nodes)
	insertCanvasDSL(t, db, "user_canvas", "canvas", `{
		"components": {
			"Extractor:Summary": {"obj": {"component_name": "Extractor", "params": {"field_name": "summary", "sys_prompt": "summary prompt"}}},
			"Extractor:Keywords": {"obj": {"component_name": "Extractor", "params": {"field_name": "keywords", "sys_prompt": "keywords prompt"}}},
			"Extractor:Metadata": {"obj": {"component_name": "Extractor", "params": {"field_name": "metadata", "sys_prompt": "metadata prompt", "metadata_config": {"enabled": true, "metadata": [{"key": "author"}], "built_in_metadata": []}}}}
		},
		"graph": {"nodes": [
			{"id": "Extractor:Summary", "data": {"label": "Extractor", "form": {"field_name": "summary", "sys_prompt": "summary prompt"}}},
			{"id": "Extractor:Keywords", "data": {"label": "Extractor", "form": {"field_name": "keywords", "sys_prompt": "keywords prompt"}}},
			{"id": "Extractor:Metadata", "data": {"label": "Extractor", "form": {"field_name": "metadata", "sys_prompt": "metadata prompt", "metadata_config": {"enabled": true, "metadata": [{"key": "author"}], "built_in_metadata": []}}}}
		]}
	}`)

	if err := migrateIngestionLegacyConfigs(t.Context(), db); err != nil {
		t.Fatal(err)
	}

	want := decodeIngestionConfig(t, `{
		"Extractor:Summary": {"summary": {"enabled": true, "system_prompt": "summary prompt"}},
		"Extractor:Keywords": {"keywords": {"system_prompt": "keywords prompt"}},
		"Extractor:Questions": {"questions": {"system_prompt": "questions prompt"}},
		"Extractor:Metadata": {"metadata": {"enabled": true, "metadata": [{"key": "author"}], "built_in_metadata": []}},
		"Extractor:Unnamed": {"summary": {"system_prompt": "plain prompt"}}
	}`)
	if got := readLegacyParserConfig(t, db, "document", "row"); !reflect.DeepEqual(got, want) {
		t.Fatalf("document config = %#v; want %#v", got, want)
	}

	dsl := readCanvasDSL(t, db, "user_canvas", "canvas")
	wantCanvas := decodeIngestionConfig(t, `{
		"Extractor:Summary": {"summary": {"enabled": true, "system_prompt": "summary prompt"}},
		"Extractor:Keywords": {"keywords": {"system_prompt": "keywords prompt"}},
		"Extractor:Metadata": {"metadata": {"enabled": true, "metadata": [{"key": "author"}], "built_in_metadata": []}}
	}`)
	components := dsl["components"].(map[string]any)
	for id, wantParams := range wantCanvas {
		params := components[id].(map[string]any)["obj"].(map[string]any)["params"].(map[string]any)
		if !reflect.DeepEqual(params, wantParams) {
			t.Fatalf("%s params = %#v; want %#v", id, params, wantParams)
		}
	}
	for _, raw := range dsl["graph"].(map[string]any)["nodes"].([]any) {
		node := raw.(map[string]any)
		id := node["id"].(string)
		form := node["data"].(map[string]any)["form"].(map[string]any)
		if !reflect.DeepEqual(form, wantCanvas[id]) {
			t.Fatalf("%s form = %#v; want %#v", id, form, wantCanvas[id])
		}
	}
}

func TestMigrateIngestionLegacyConfigsPrecedence(t *testing.T) {
	db := openIngestionMigrationDB(t)
	insertIngestionConfig(t, db, "knowledgebase", "kb", "general", `{
		"Extractor:AutoExtractDefault": {
			"auto_keywords": 9,
			"keywords_sys_prompt": "flat kw",
			"keywords": {"top_n": 2, "system_prompt": "node kw"},
			"enable_summary": 0,
			"field_name": "summary",
			"sys_prompt": "flat summary",
			"summary": {"system_prompt": "node summary"},
			"auto_tags": 5,
			"tag_file_id": "flat-tag",
			"tags": {"top_n": 1, "tag_file_id": "node-tag"},
			"metadata": {"enabled": false, "metadata": [], "built_in_metadata": []},
			"metadata_config": {"enabled": true, "metadata": [{"key": "flat"}], "built_in_metadata": []}
		}
	}`)

	if err := migrateIngestionLegacyConfigs(t.Context(), db); err != nil {
		t.Fatal(err)
	}

	want := decodeIngestionConfig(t, `{
		"Extractor:AutoExtractDefault": {
			"keywords": {"top_n": 2, "system_prompt": "node kw"},
			"summary": {"enabled": false, "system_prompt": "node summary"},
			"tags": {"top_n": 1, "tag_file_id": "node-tag"},
			"metadata": {"enabled": false, "metadata": [], "built_in_metadata": []}
		}
	}`)
	if got := readLegacyParserConfig(t, db, "knowledgebase", "kb"); !reflect.DeepEqual(got, want) {
		t.Fatalf("config = %#v; want %#v", got, want)
	}
}

func TestMigrateIngestionLegacyConfigsMetadataPrecedence(t *testing.T) {
	db := openIngestionMigrationDB(t)
	insertIngestionConfig(t, db, "knowledgebase", "group", "general", `{
		"metadata": {"enabled": true, "metadata": [{"key": "top"}], "built_in_metadata": []},
		"Extractor:AutoExtractDefault": {
			"metadata_config": {"enabled": false, "metadata": [{"key": "node"}], "built_in_metadata": []}
		}
	}`)
	insertIngestionConfig(t, db, "knowledgebase", "flat-list", "general", `{
		"metadata": [{"key": "flat-list"}],
		"Extractor:AutoExtractDefault": {
			"metadata_config": {"enabled": true, "metadata": [{"key": "node"}], "built_in_metadata": []}
		}
	}`)

	if err := migrateIngestionLegacyConfigs(t.Context(), db); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		id   string
		want string
	}{
		{"group", `{"Extractor:AutoExtractDefault": {"metadata": {"enabled": true, "metadata": [{"key": "top"}], "built_in_metadata": []}}}`},
		{"flat-list", `{"Extractor:AutoExtractDefault": {"metadata": {"enabled": true, "metadata": [{"key": "node"}], "built_in_metadata": []}}}`},
	} {
		if got := readLegacyParserConfig(t, db, "knowledgebase", tc.id); !reflect.DeepEqual(got, decodeIngestionConfig(t, tc.want)) {
			t.Fatalf("%s config = %#v; want %s", tc.id, got, tc.want)
		}
	}
}

func TestMigrateIngestionLegacyConfigsNodeWinsOverTopLevel(t *testing.T) {
	db := openIngestionMigrationDB(t)
	insertIngestionConfig(t, db, "knowledgebase", "kb", "general", `{
		"auto_keywords": 99,
		"auto_tags": 99,
		"tag_file_id": "top-tag",
		"enable_summary": 1,
		"sys_prompt": "top summary",
		"metadata_config": {"enabled": true, "metadata": [{"key": "top"}], "built_in_metadata": []},
		"Extractor:AutoExtractDefault": {
			"auto_keywords": 3,
			"keywords_sys_prompt": "node kw",
			"auto_tags": 2,
			"tag_file_id": "node-tag",
			"enable_summary": 0,
			"sys_prompt": "node summary",
			"metadata_config": {"enabled": false, "metadata": [{"key": "node"}], "built_in_metadata": []}
		}
	}`)

	if err := migrateIngestionLegacyConfigs(t.Context(), db); err != nil {
		t.Fatal(err)
	}

	want := decodeIngestionConfig(t, `{
		"Extractor:AutoExtractDefault": {
			"keywords": {"top_n": 3, "system_prompt": "node kw"},
			"tags": {"top_n": 2, "tag_file_id": "node-tag"},
			"summary": {"enabled": false, "system_prompt": "node summary"},
			"metadata": {"enabled": false, "metadata": [{"key": "node"}], "built_in_metadata": []}
		}
	}`)
	if got := readLegacyParserConfig(t, db, "knowledgebase", "kb"); !reflect.DeepEqual(got, want) {
		t.Fatalf("config = %#v; want %#v", got, want)
	}
}

func TestMigrateIngestionLegacyConfigsMarkerGap(t *testing.T) {
	db := openIngestionMigrationDB(t)
	insertIngestionConfig(t, db, "knowledgebase", "flat", "general", `{
		"auto_keywords": 7,
		"keywords_sys_prompt": "flat kw",
		"enable_summary": 1,
		"sys_prompt": "flat summary",
		"auto_tags": 2,
		"tag_file_id": "flat-tag",
		"metadata_config": {"enabled": true, "metadata": [{"key": "cfg"}], "built_in_metadata": []}
	}`)
	insertIngestionConfig(t, db, "knowledgebase", "fields", "general", `{
		"enable_metadata": true,
		"fields": [{"key": "legacy"}]
	}`)

	if err := migrateIngestionLegacyConfigs(t.Context(), db); err != nil {
		t.Fatal(err)
	}

	wantFlat := decodeIngestionConfig(t, `{
		"Extractor:AutoExtractDefault": {
			"keywords": {"top_n": 7, "system_prompt": "flat kw"},
			"summary": {"enabled": true, "system_prompt": "flat summary"},
			"tags": {"top_n": 2, "tag_file_id": "flat-tag"},
			"metadata": {"enabled": true, "metadata": [{"key": "cfg"}], "built_in_metadata": []}
		}
	}`)
	if got := readLegacyParserConfig(t, db, "knowledgebase", "flat"); !reflect.DeepEqual(got, wantFlat) {
		t.Fatalf("flat config = %#v; want %#v", got, wantFlat)
	}
	wantFields := decodeIngestionConfig(t, `{
		"Extractor:AutoExtractDefault": {
			"metadata": {"enabled": true, "metadata": [{"key": "legacy"}], "built_in_metadata": []}
		}
	}`)
	if got := readLegacyParserConfig(t, db, "knowledgebase", "fields"); !reflect.DeepEqual(got, wantFields) {
		t.Fatalf("fields config = %#v; want %#v", got, wantFields)
	}
	if got := ingestionLegacyConfigMarkerVersion(t, db); got != ingestionLegacyConfigTargetVersion {
		t.Fatalf("%s = %q; want %q", ingestionLegacyConfigMarker, got, ingestionLegacyConfigTargetVersion)
	}
}

func TestMigrateIngestionLegacyConfigsCanvasDSL(t *testing.T) {
	db := openIngestionMigrationDB(t)
	const raw = `{
		"components": {
			"Extractor:AutoExtractDefault": {
				"obj": {
					"component_name": "Extractor",
					"params": {
						"auto_keywords": 3,
						"keywords_sys_prompt": "kw",
						"metadata_config": {"enabled": true, "metadata": [{"key": "author"}], "built_in_metadata": []}
					}
				}
			},
			"TitleChunker:GrumpyGarlicsBake": {
				"obj": {
					"component_name": "TitleChunker",
					"params": {"rules": [{"levels": [{"expression": "^#"}]}]}
				}
			},
			"TokenChunker:WarmBreadSmells": {
				"obj": {
					"component_name": "TokenChunker",
					"params": {"delimiter_mode": "token_size"}
				}
			},
			"Parser:HipSignsRhyme": {
				"obj": {
					"component_name": "Parser",
					"params": {"pdf": {"parse_method": "DeepDOC"}}
				}
			}
		},
		"graph": {
			"nodes": [
				{
					"id": "Extractor:AutoExtractDefault",
					"data": {
						"label": "My Extractor",
						"form": {
							"auto_keywords": 3,
							"keywords_sys_prompt": "kw",
							"metadata_config": {"enabled": true, "metadata": [{"key": "author"}], "built_in_metadata": []}
						}
					}
				},
				{
					"id": "TitleChunker:GrumpyGarlicsBake",
					"data": {
						"label": "TitleChunker",
						"form": {"rules": [{"levels": [{"expression": "^#"}]}]}
					}
				},
				{
					"id": "TokenChunker:WarmBreadSmells",
					"data": {
						"label": "TokenChunker",
						"form": {"delimiter_mode": "token_size"}
					}
				}
			]
		}
	}`
	insertCanvasDSL(t, db, "user_canvas", "canvas", raw)
	insertCanvasDSL(t, db, "user_canvas_version", "version", raw)

	if err := migrateIngestionLegacyConfigs(t.Context(), db); err != nil {
		t.Fatal(err)
	}

	for _, target := range []struct {
		table string
		id    string
	}{
		{"user_canvas", "canvas"},
		{"user_canvas_version", "version"},
	} {
		dsl := readCanvasDSL(t, db, target.table, target.id)
		components := dsl["components"].(map[string]any)
		extractor := components["Extractor:AutoExtractDefault"].(map[string]any)["obj"].(map[string]any)["params"].(map[string]any)
		if extractor["keywords"] == nil || extractor["keywords"].(map[string]any)["top_n"] != float64(3) {
			t.Fatalf("%s extractor params = %#v", target.table, extractor)
		}
		if _, remains := extractor["metadata_config"]; remains {
			t.Fatalf("%s metadata_config survived: %#v", target.table, extractor)
		}
		title := components["TitleChunker:GrumpyGarlicsBake"].(map[string]any)["obj"].(map[string]any)["params"].(map[string]any)
		if _, remains := title["rules"]; remains {
			t.Fatalf("%s title rules survived: %#v", target.table, title)
		}
		token := components["TokenChunker:WarmBreadSmells"].(map[string]any)["obj"].(map[string]any)["params"].(map[string]any)
		if token["delimiter_mode"] != "delimiter" {
			t.Fatalf("%s token delimiter_mode = %#v", target.table, token["delimiter_mode"])
		}
		parser := components["Parser:HipSignsRhyme"].(map[string]any)["obj"].(map[string]any)["params"].(map[string]any)
		if parser["pdf"].(map[string]any)["parse_method"] != "DeepDOC" {
			t.Fatalf("%s parser params changed: %#v", target.table, parser)
		}
		nodes := dsl["graph"].(map[string]any)["nodes"].([]any)
		for _, rawNode := range nodes {
			node := rawNode.(map[string]any)
			form := node["data"].(map[string]any)["form"].(map[string]any)
			if node["id"] == "Extractor:AutoExtractDefault" {
				if _, remains := form["auto_keywords"]; remains {
					t.Fatalf("%s extractor form still has auto_keywords: %#v", target.table, form)
				}
				if form["keywords"] == nil {
					t.Fatalf("%s extractor form missing keywords: %#v", target.table, form)
				}
			}
			if node["id"] == "TitleChunker:GrumpyGarlicsBake" {
				if _, remains := form["rules"]; remains {
					t.Fatalf("%s title form still has rules: %#v", target.table, form)
				}
				if form["levels"] == nil {
					t.Fatalf("%s title form missing levels: %#v", target.table, form)
				}
			}
			if node["id"] == "TokenChunker:WarmBreadSmells" && form["delimiter_mode"] != "delimiter" {
				t.Fatalf("%s token form delimiter_mode = %#v", target.table, form["delimiter_mode"])
			}
		}
		if changed, err := normalizeCanvasDSL(dsl, ingestionConfigRow{table: target.table, rowID: target.id}); err != nil || changed {
			t.Fatalf("%s second normalization changed=%v err=%v", target.table, changed, err)
		}
	}
	if got := ingestionLegacyConfigMarkerVersion(t, db); got != ingestionLegacyConfigTargetVersion {
		t.Fatalf("%s = %q; want %q", ingestionLegacyConfigMarker, got, ingestionLegacyConfigTargetVersion)
	}
}

func TestMigrateIngestionLegacyConfigsSkipsMalformedParserConfig(t *testing.T) {
	for _, tc := range []struct {
		name string
		raw  string
	}{
		{"page range", `{"pages":[[0,0]]}`},
		{"extractor top_n", `{"Extractor:AutoExtractDefault":{"auto_keywords":"many"}}`},
		{"extractor metadata_config", `{"Extractor:AutoExtractDefault":{"metadata_config":"bad"}}`},
		{"extractor fields", `{"Extractor:AutoExtractDefault":{"fields":"bad"}}`},
		{"extractor field_name", `{"Extractor:AutoExtractDefault":{"field_name":5}}`},
		{"extractor sys_prompt", `{"Extractor:AutoExtractDefault":{"sys_prompt":5}}`},
		{"title rules", `{"TitleChunker:X":{"rules":"bad"},"chunk_token_num":128}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			core, logs := observer.New(zap.DebugLevel)
			previous := common.Logger
			common.Logger = zap.New(core)
			t.Cleanup(func() { common.Logger = previous })
			db := openIngestionMigrationDB(t)
			insertIngestionConfig(t, db, "document", "bad", "general", tc.raw)
			insertIngestionConfig(t, db, "document", "good", "general", `{"Extractor:AutoExtractDefault":{"auto_keywords":3}}`)
			if err := migrateIngestionLegacyConfigs(t.Context(), db); err != nil {
				t.Fatal(err)
			}
			if got := readLegacyParserConfig(t, db, "document", "bad"); !reflect.DeepEqual(got, decodeIngestionConfig(t, tc.raw)) {
				t.Errorf("invalid parser config was modified: %v", got)
			}
			want := decodeIngestionConfig(t, `{"Extractor:AutoExtractDefault":{"keywords":{"top_n":3}}}`)
			if got := readLegacyParserConfig(t, db, "document", "good"); !reflect.DeepEqual(got, want) {
				t.Errorf("valid parser config = %v; want %v", got, want)
			}
			// "bad" keeps its Python shape, so the step must not claim completion.
			if got := ingestionLegacyConfigMarkerVersion(t, db); got != "" {
				t.Errorf("%s = %q; want no completion recorded while a row stays unconverted", ingestionLegacyConfigMarker, got)
			}
			warnings := logs.FilterLevelExact(zap.WarnLevel).All()
			if len(warnings) != 1 {
				t.Fatalf("warnings = %d; want one warning naming the unconverted row", len(warnings))
			}
			fields := warnings[0].ContextMap()
			if got, want := fields["rows"], int64(1); got != want {
				t.Errorf("rows = %v; want %v", got, want)
			}
			if got := fmt.Sprint(fields["row_ids"]); !strings.Contains(got, "bad") {
				t.Errorf("row_ids = %q; want it to name row bad", got)
			}
		})
	}
}

func TestMigrateIngestionLegacyConfigsSkipsMalformedCanvas(t *testing.T) {
	db := openIngestionMigrationDB(t)
	insertCanvasDSL(t, db, "user_canvas", "good", `{
		"components": {"Extractor:X": {"obj": {"component_name": "Extractor", "params": {"auto_keywords": 3}}}}
	}`)
	insertCanvasDSL(t, db, "user_canvas", "bad-json", "not-json")
	insertCanvasDSL(t, db, "user_canvas", "bad-param", `{
		"components": {"Extractor:X": {"obj": {"component_name": "Extractor", "params": {"auto_keywords": "many"}}}}
	}`)
	insertCanvasDSL(t, db, "user_canvas", "bad-form", `{
		"graph": {"nodes": [{"id": "TitleChunker:X", "data": {"label": "TitleChunker", "form": {"rules": "bad"}}}]}
	}`)

	if err := migrateIngestionLegacyConfigs(t.Context(), db); err != nil {
		t.Fatalf("migration must skip bad canvas rows, got %v", err)
	}
	if got := ingestionLegacyConfigMarkerVersion(t, db); got != ingestionLegacyConfigTargetVersion {
		t.Fatalf("%s = %q; want %q", ingestionLegacyConfigMarker, got, ingestionLegacyConfigTargetVersion)
	}

	good := readCanvasDSL(t, db, "user_canvas", "good")
	params := good["components"].(map[string]any)["Extractor:X"].(map[string]any)["obj"].(map[string]any)["params"].(map[string]any)
	if params["keywords"] == nil {
		t.Fatalf("good canvas was not migrated: %#v", params)
	}

	var rawDSL struct {
		DSL *string `gorm:"column:dsl"`
	}
	if err := db.Table("user_canvas").Select("dsl").Where("id = ?", "bad-json").Take(&rawDSL).Error; err != nil {
		t.Fatal(err)
	}
	if rawDSL.DSL == nil || *rawDSL.DSL != "not-json" {
		t.Fatalf("bad-json row = %v; want unchanged", rawDSL.DSL)
	}

	badParam := readCanvasDSL(t, db, "user_canvas", "bad-param")
	badParams := badParam["components"].(map[string]any)["Extractor:X"].(map[string]any)["obj"].(map[string]any)["params"].(map[string]any)
	if badParams["auto_keywords"] != "many" {
		t.Fatalf("bad-param row was modified: %#v", badParams)
	}

	badForm := readCanvasDSL(t, db, "user_canvas", "bad-form")
	form := badForm["graph"].(map[string]any)["nodes"].([]any)[0].(map[string]any)["data"].(map[string]any)["form"].(map[string]any)
	if form["rules"] != "bad" {
		t.Fatalf("bad-form row was modified: %#v", form)
	}
}

func TestMigrateIngestionLegacyConfigsVersionGateAndEmptyRows(t *testing.T) {
	for _, tc := range []struct {
		version string
		skip    bool
	}{
		{"v1.0.0.2", true},
		{"v1.0.0.1", false},
		{"v1.0.0-rc2.dev1", false},
	} {
		t.Run(tc.version, func(t *testing.T) {
			db := openIngestionMigrationDB(t)
			writeIngestionLegacyConfigMarker(t, db, tc.version)
			for index, raw := range []string{"", "null", "{}"} {
				insertIngestionConfig(t, db, "knowledgebase", fmt.Sprint(index), "general", raw)
			}
			insertIngestionConfig(t, db, "knowledgebase", "legacy", "general", `{"Extractor:AutoExtractDefault":{"auto_keywords":1}}`)
			if err := migrateIngestionLegacyConfigs(t.Context(), db); err != nil {
				t.Fatal(err)
			}
			config := readLegacyParserConfig(t, db, "knowledgebase", "legacy")
			_, migrated := config["Extractor:AutoExtractDefault"].(map[string]any)["keywords"]
			if migrated == tc.skip {
				t.Fatalf("migrated=%v; want %v", migrated, !tc.skip)
			}
			if tc.skip {
				if got := ingestionLegacyConfigMarkerVersion(t, db); got != tc.version {
					t.Fatalf("%s = %q; want %q", ingestionLegacyConfigMarker, got, tc.version)
				}
			} else if got := ingestionLegacyConfigMarkerVersion(t, db); got != ingestionLegacyConfigTargetVersion {
				t.Fatalf("%s = %q; want %q", ingestionLegacyConfigMarker, got, ingestionLegacyConfigTargetVersion)
			}
		})
	}
}

// TestMigrateIngestionLegacyConfigsRetriesAfterChainAdvancesVersion covers the
// case the single-boot retry test misses: the steps that follow this one in the
// migration chain record their own targets on the shared migration version, so
// a shared marker would make this step skip on the next boot while rows are
// still unconverted. Completion lives in this step's own marker, so the retry
// survives the chain moving the shared version past it.
func TestMigrateIngestionLegacyConfigsRetriesAfterChainAdvancesVersion(t *testing.T) {
	core, logs := observer.New(zap.DebugLevel)
	previous := common.Logger
	common.Logger = zap.New(core)
	t.Cleanup(func() { common.Logger = previous })

	db := openIngestionMigrationDB(t)
	insertIngestionConfig(t, db, "document", "bad", "general", `{"pages":[[0,0]]}`)

	if err := migrateIngestionLegacyConfigs(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	if got := len(logs.FilterLevelExact(zap.WarnLevel).All()); got != 1 {
		t.Fatalf("first pass warnings = %d; want one warning for the unconverted row", got)
	}
	if got := ingestionLegacyConfigMarkerVersion(t, db); got != "" {
		t.Fatalf("%s = %q; want no completion while a row stays unconverted", ingestionLegacyConfigMarker, got)
	}

	// The rest of the chain runs after this step on the same boot: the agent
	// session step records v1.0.0.6 and the license cleanup records v1.0.0.8.
	writeDatabaseVersion(t, db, agentSessionVersionTargetVersion)
	writeDatabaseVersion(t, db, licenseV2PreservedTargetVersion)

	logs.TakeAll()
	if err := migrateIngestionLegacyConfigs(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	if got := len(logs.FilterLevelExact(zap.WarnLevel).All()); got != 1 {
		t.Fatalf("second boot warnings = %d; want the step to run again while the row stays unconverted", got)
	}
	if got := ingestionLegacyConfigMarkerVersion(t, db); got != "" {
		t.Fatalf("%s = %q; want no completion while a row stays unconverted", ingestionLegacyConfigMarker, got)
	}

	// Once the row is fixable, the next boot converts it and records completion.
	if err := db.Exec(`UPDATE document SET parser_config = ? WHERE id = ?`,
		`{"Extractor:AutoExtractDefault":{"auto_keywords":3}}`, "bad").Error; err != nil {
		t.Fatal(err)
	}
	logs.TakeAll()
	if err := migrateIngestionLegacyConfigs(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	if got := len(logs.FilterLevelExact(zap.WarnLevel).All()); got != 0 {
		t.Fatalf("converting boot warnings = %d; want none", got)
	}
	if got := ingestionLegacyConfigMarkerVersion(t, db); got != ingestionLegacyConfigTargetVersion {
		t.Fatalf("%s = %q; want %q", ingestionLegacyConfigMarker, got, ingestionLegacyConfigTargetVersion)
	}

	// And a boot after that skips the pass entirely.
	logs.TakeAll()
	if err := migrateIngestionLegacyConfigs(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	if got := len(logs.All()); got != 0 {
		t.Fatalf("completed boot logged %d lines; want the pass skipped", got)
	}
}

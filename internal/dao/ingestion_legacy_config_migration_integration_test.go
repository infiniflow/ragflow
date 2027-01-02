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

//go:build integration
// +build integration

package dao

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"ragflow/internal/entity"
)

// TestMigrateIngestionLegacyConfigs_Integration runs the legacy ingestion
// migration against real MySQL. The SQLite unit tests cannot catch dialect
// differences in the JSON columns or the per-batch transactions. Two datasets
// with different settings exercise the multi-row write.
//
// Run with:
//
//	RAGFLOW_TEST_MYSQL_DSN='root:infini_rag_flow@tcp(127.0.0.1:3306)/ragflow_test?charset=utf8mb4&parseTime=True&loc=Local' \
//	  bash build.sh --test-integration ./internal/dao/...
func TestMigrateIngestionLegacyConfigs_Integration(t *testing.T) {
	db := openMigrationTestDB(t)
	ctx := context.Background()
	seedDSLVersionTables(t, db)

	if err := setDatabaseMigrationVersionForMarker(ctx, db, ingestionLegacyConfigMarker, "v1.0.0.1"); err != nil {
		t.Fatalf("seed version: %v", err)
	}

	parserConfig := func(fieldName string) entity.JSONMap {
		return entity.JSONMap{
			"Extractor:AutoExtractDefault": map[string]any{
				"field_name": fieldName,
				"sys_prompt": fieldName + " prompt",
				"auto_tags":  1,
			},
			"TitleChunker:GrumpyGarlicsBake": map[string]any{
				"method": "group",
				"rules":  []any{map[string]any{"levels": []any{map[string]any{"expression": "^#"}}}},
			},
			"TokenChunker:WarmBreadSmells": map[string]any{
				"delimiter_mode": "token_size",
			},
		}
	}
	if err := db.WithContext(ctx).Create([]entity.Knowledgebase{
		{ID: "kb-legacy", ParserID: "general", ParserConfig: parserConfig("summary")},
		{ID: "kb-legacy-2", ParserID: "general", ParserConfig: parserConfig("keywords")},
		{ID: "kb-rejected", ParserID: "general", ParserConfig: parserConfig("keywords")},
	}).Error; err != nil {
		t.Fatalf("seed knowledgebase: %v", err)
	}
	if err := db.WithContext(ctx).Create(&entity.Document{
		ID: "doc-legacy", KbID: "kb-legacy", ParserID: "general", ParserConfig: parserConfig("keywords"),
	}).Error; err != nil {
		t.Fatalf("seed document: %v", err)
	}
	if err := db.WithContext(ctx).Create(&entity.UserCanvas{
		ID: "canvas-legacy", CanvasCategory: "dataflow_canvas", Title: strPtr("legacy"),
		DSL: entity.JSONMap{
			"components": map[string]any{
				"Extractor:AutoExtractDefault": map[string]any{
					"obj": map[string]any{
						"component_name": "Extractor",
						"params":         map[string]any{"field_name": "questions", "sys_prompt": "questions prompt"},
					},
				},
				"TokenChunker:WarmBreadSmells": map[string]any{
					"obj": map[string]any{
						"component_name": "TokenChunker",
						"params":         map[string]any{"delimiter_mode": "token_size"},
					},
				},
			},
			"graph": map[string]any{
				"nodes": []any{
					map[string]any{
						"id": "Extractor:AutoExtractDefault",
						"data": map[string]any{
							"label": "Extractor",
							"form":  map[string]any{"field_name": "questions", "sys_prompt": "questions prompt"},
						},
					},
					map[string]any{
						"id": "TokenChunker:WarmBreadSmells",
						"data": map[string]any{
							"label": "TokenChunker",
							"form":  map[string]any{"delimiter_mode": "token_size"},
						},
					},
				},
			},
		},
	}).Error; err != nil {
		t.Fatalf("seed canvas: %v", err)
	}
	if err := db.WithContext(ctx).Create(&entity.UserCanvasVersion{
		ID: "version-legacy", UserCanvasID: "canvas-legacy",
		DSL: entity.JSONMap{
			"components": map[string]any{
				"Extractor:AutoExtractDefault": map[string]any{
					"obj": map[string]any{
						"component_name": "Extractor",
						"params":         map[string]any{"field_name": "metadata", "sys_prompt": "metadata prompt"},
					},
				},
			},
		},
	}).Error; err != nil {
		t.Fatalf("seed canvas version: %v", err)
	}
	// Escaped component names still need normalization even when the raw
	// payload contains no literal supported component name.
	insertCanvasDSL(t, db, "user_canvas", "canvas-escaped", `{"dsl":{"components":{"\u0045xtractor:X":{"obj":{"params":{"auto_keywords":2}}}}}}`)
	insertCanvasDSL(t, db, "user_canvas", "canvas-unrelated", `{"components":{"Answer:X":{"obj":{"params":{"content":"untouched"}}}}}`)
	insertCanvasDSL(t, db, "user_canvas", "canvas-invalid", "not-json")
	if err := db.WithContext(ctx).Create(&entity.UserCanvas{
		ID: "canvas-bad", CanvasCategory: "dataflow_canvas", Title: strPtr("bad"),
		DSL: entity.JSONMap{
			"components": map[string]any{
				"Extractor:Bad": map[string]any{
					"obj": map[string]any{
						"component_name": "Extractor",
						"params":         map[string]any{"auto_keywords": "many"},
					},
				},
			},
		},
	}).Error; err != nil {
		t.Fatalf("seed bad canvas: %v", err)
	}

	if err := db.Exec(`CREATE TRIGGER reject_parser_config_migration BEFORE UPDATE ON knowledgebase
		FOR EACH ROW BEGIN
			IF OLD.id = 'kb-rejected' THEN
				SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT = 'rejected parser config';
			END IF;
		END`).Error; err != nil {
		t.Fatal(err)
	}
	if err := migrateIngestionLegacyConfigs(ctx, db); err == nil || !strings.Contains(err.Error(), "rejected parser config") {
		t.Fatalf("expected rejected parser config error, got %v", err)
	}
	if got, err := getDatabaseMigrationVersion(ctx, db, ingestionLegacyConfigMarker); err != nil || got != "v1.0.0.1" {
		t.Fatalf("failed migration changed the completion marker to %q, err = %v", got, err)
	}
	rolledBack := readLegacyParserConfig(t, db, "knowledgebase", "kb-legacy")
	if rolledBack["Extractor:AutoExtractDefault"].(map[string]any)["field_name"] != "summary" {
		t.Fatalf("failed batch changed a dataset: %v", rolledBack)
	}
	if err := db.Exec("DROP TRIGGER reject_parser_config_migration").Error; err != nil {
		t.Fatal(err)
	}
	if err := migrateIngestionLegacyConfigs(ctx, db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if got, err := getDatabaseMigrationVersion(ctx, db, ingestionLegacyConfigMarker); err != nil || got != ingestionLegacyConfigTargetVersion {
		t.Fatalf("version = %q, err = %v; want %q", got, err, ingestionLegacyConfigTargetVersion)
	}

	for _, tc := range []struct {
		table string
		id    string
		want  string
	}{
		{
			table: "knowledgebase", id: "kb-legacy",
			want: `{
				"Extractor:AutoExtractDefault": {"summary": {"enabled": true, "system_prompt": "summary prompt"}, "tags": {"top_n": 1}},
				"TitleChunker:GrumpyGarlicsBake": {"method": "group", "levels": [["^#"]]},
				"TokenChunker:WarmBreadSmells": {"delimiter_mode": "delimiter"}
			}`,
		},
		{
			table: "knowledgebase", id: "kb-legacy-2",
			want: `{
				"Extractor:AutoExtractDefault": {"keywords": {"system_prompt": "keywords prompt"}, "tags": {"top_n": 1}},
				"TitleChunker:GrumpyGarlicsBake": {"method": "group", "levels": [["^#"]]},
				"TokenChunker:WarmBreadSmells": {"delimiter_mode": "delimiter"}
			}`,
		},
		{
			table: "document", id: "doc-legacy",
			want: `{
				"Extractor:AutoExtractDefault": {"keywords": {"system_prompt": "keywords prompt"}, "tags": {"top_n": 1}},
				"TitleChunker:GrumpyGarlicsBake": {"method": "group", "levels": [["^#"]]},
				"TokenChunker:WarmBreadSmells": {"delimiter_mode": "delimiter"}
			}`,
		},
	} {
		if got := readLegacyParserConfig(t, db, tc.table, tc.id); !reflect.DeepEqual(got, decodeIngestionConfig(t, tc.want)) {
			t.Fatalf("%s config = %#v; want %s", tc.table, got, tc.want)
		}
	}

	canvas := readCanvasDSL(t, db, "user_canvas", "canvas-legacy")
	params := canvas["components"].(map[string]any)["Extractor:AutoExtractDefault"].(map[string]any)["obj"].(map[string]any)["params"].(map[string]any)
	if !reflect.DeepEqual(params, decodeIngestionConfig(t, `{"questions": {"system_prompt": "questions prompt"}}`)) {
		t.Fatalf("canvas extractor params = %#v", params)
	}
	token := canvas["components"].(map[string]any)["TokenChunker:WarmBreadSmells"].(map[string]any)["obj"].(map[string]any)["params"].(map[string]any)
	if token["delimiter_mode"] != "delimiter" {
		t.Fatalf("canvas token params = %#v", token)
	}
	form := canvas["graph"].(map[string]any)["nodes"].([]any)[0].(map[string]any)["data"].(map[string]any)["form"].(map[string]any)
	if !reflect.DeepEqual(form, decodeIngestionConfig(t, `{"questions": {"system_prompt": "questions prompt"}}`)) {
		t.Fatalf("canvas graph form = %#v", form)
	}

	version := readCanvasDSL(t, db, "user_canvas_version", "version-legacy")
	metadata := version["components"].(map[string]any)["Extractor:AutoExtractDefault"].(map[string]any)["obj"].(map[string]any)["params"].(map[string]any)
	if _, remains := metadata["sys_prompt"]; remains {
		t.Fatalf("metadata node kept sys_prompt: %#v", metadata)
	}
	if _, remains := metadata["summary"]; remains {
		t.Fatalf("metadata node gained a summary group: %#v", metadata)
	}

	badCanvas := readCanvasDSL(t, db, "user_canvas", "canvas-bad")
	badParams := badCanvas["components"].(map[string]any)["Extractor:Bad"].(map[string]any)["obj"].(map[string]any)["params"].(map[string]any)
	if badParams["auto_keywords"] != "many" {
		t.Fatalf("bad canvas was modified: %#v", badParams)
	}
	escaped := readCanvasDSL(t, db, "user_canvas", "canvas-escaped")
	escapedParams := escaped["dsl"].(map[string]any)["components"].(map[string]any)["Extractor:X"].(map[string]any)["obj"].(map[string]any)["params"].(map[string]any)
	keywords, ok := escapedParams["keywords"].(map[string]any)
	if !ok || keywords["top_n"] != float64(2) {
		t.Fatalf("escaped component was not migrated: %#v", escapedParams)
	}
	for id, want := range map[string]string{
		"canvas-unrelated": `{"components":{"Answer:X":{"obj":{"params":{"content":"untouched"}}}}}`,
		"canvas-invalid":   "not-json",
	} {
		var raw string
		if err := db.Table("user_canvas").Select("dsl").Where("id = ?", id).Row().Scan(&raw); err != nil || raw != want {
			t.Fatalf("canvas %s changed: %q, error: %v", id, raw, err)
		}
	}

	// The marker makes the second run a no-op; clearing it proves the
	// converters themselves are idempotent on MySQL.
	before := encodeIngestionConfig(t, readLegacyParserConfig(t, db, "knowledgebase", "kb-legacy"))
	if err := setDatabaseMigrationVersionForMarker(ctx, db, ingestionLegacyConfigMarker, "v1.0.0.1"); err != nil {
		t.Fatalf("reset version: %v", err)
	}
	if err := migrateIngestionLegacyConfigs(ctx, db); err != nil {
		t.Fatalf("second migrate: %v", err)
	}
	after := encodeIngestionConfig(t, readLegacyParserConfig(t, db, "knowledgebase", "kb-legacy"))
	if after != before {
		t.Fatalf("second run changed config:\nbefore %s\nafter  %s", before, after)
	}
}

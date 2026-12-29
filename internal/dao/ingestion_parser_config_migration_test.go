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
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
	"gorm.io/gorm"

	"ragflow/internal/common"
	"ragflow/internal/entity"
	"ragflow/internal/testutil"
)

// Test bridges keep migration internals out of the production API.
var MigrateIngestionParserConfigsForTest = migrateIngestionParserConfigs
var MigrateParserChunkerTokenizerConfigForTest = migrateParserChunkerTokenizerConfig
var MigrateExtractorConfigForTest = migrateExtractorConfig

func IngestionMigrationParserIDsForTest() []string {
	return slices.Sorted(maps.Keys(ingestionTargets))
}

// TestMigrateParserChunkerTokenizerConfig pins component ownership, explicit
// values, existing scoped precedence and idempotence for each supported shape.
func TestMigrateParserChunkerTokenizerConfig(t *testing.T) {
	cases := []struct {
		name, parser, input, want string
		pipeline                  *string
	}{
		{
			name:  "engine and chunk settings",
			input: `{"layout_recognize":true,"chunk_token_num":128,"delimiter":"\n","overlapped_percent":0.29,"table_context_size":100,"image_context_size":50,"filename_embd_weight":0.3}`,
			want:  `{"Parser:HipSignsRhyme":{"pdf":{"parse_method":"deepdoc"}},"GeneralChunker:SixApplesFall":{"chunk_token_size":128,"delimiters":["\n"],"overlapped_percent":0.29,"table_context_size":100,"image_context_size":50},"Tokenizer:LegalReadersDecide":{"filename_embd_weight":0.3}}`,
		},
		{name: "engine off", input: `{"layout_recognize":false}`, want: `{"Parser:HipSignsRhyme":{"pdf":{"parse_method":"plain_text"}}}`},
		{name: "engine spellings", input: `{"layout_recognize":"plain text"}`, want: `{"Parser:HipSignsRhyme":{"pdf":{"parse_method":"plain_text"}}}`},
		{name: "tcadp reaches the PDF family", input: `{"layout_recognize":"TCADP Parser"}`, want: `{"Parser:HipSignsRhyme":{"pdf":{"parse_method":"tcadp parser"}}}`},
		{name: "tcadp alias carries PDF response options", input: `{"layout_recognize":"tcadp","table_result_type":"2","markdown_image_response_type":"1"}`, want: `{"Parser:HipSignsRhyme":{"pdf":{"parse_method":"tcadp parser","table_result_type":"2","markdown_image_response_type":"1"}}}`},
		{
			name:  "explicit PDF TCADP method keeps options without a flat selector",
			input: `{"Parser:HipSignsRhyme":{"pdf":{"parse_method":"TCADP Parser"}},"table_result_type":"2"}`,
			want:  `{"Parser:HipSignsRhyme":{"pdf":{"parse_method":"TCADP Parser","table_result_type":"2"}}}`,
		},
		{
			name:  "a layout recognizer named TCADP Parser does not select the engine",
			input: `{"Parser:HipSignsRhyme":{"pdf":{"layout_recognizer":"TCADP Parser"}},"layout_recognize":"tcadp","table_result_type":"2"}`,
			want:  `{"Parser:HipSignsRhyme":{"pdf":{"layout_recognizer":"TCADP Parser"}}}`,
		},
		{name: "tcadp is retired on a spreadsheet-only pipeline", parser: "table", input: `{"layout_recognize":"TCADP Parser"}`, want: `{}`},
		{name: "tcadp result options are retired without a PDF engine", parser: "table", input: `{"layout_recognize":"TCADP Parser","table_result_type":"2","markdown_image_response_type":"2"}`, want: `{}`},
		{name: "tcadp result options without the engine", parser: "table", input: `{"layout_recognize":"DeepDOC","table_result_type":"2"}`, want: `{}`},
		{name: "model reference stays a layout recognizer", input: `{"layout_recognize":"bge-m3@mineru"}`, want: `{"Parser:HipSignsRhyme":{"pdf":{"layout_recognizer":"bge-m3@mineru"}}}`},
		{name: "PaddleOCR model reference becomes the engine", input: `{"layout_recognize":"PaddleOCR-VL-1.5@paddle1.5@PaddleOCR"}`, want: `{"Parser:HipSignsRhyme":{"pdf":{"parse_method":"paddleocr"}}}`},
		{name: "existing engine wins over old model reference", input: `{"layout_recognize":"foo@MinerU","Parser:HipSignsRhyme":{"pdf":{"parse_method":"plain_text"}}}`, want: `{"Parser:HipSignsRhyme":{"pdf":{"parse_method":"plain_text"}}}`},
		{name: "existing model reference wins over old engine", input: `{"layout_recognize":"DeepDOC","Parser:HipSignsRhyme":{"pdf":{"layout_recognizer":"foo@MinerU"}}}`, want: `{"Parser:HipSignsRhyme":{"pdf":{"layout_recognizer":"foo@MinerU"}}}`},
		{name: "existing engine supersedes unsupported old engine", input: `{"layout_recognize":"MagicOCR","Parser:HipSignsRhyme":{"pdf":{"parse_method":"plain_text"}}}`, want: `{"Parser:HipSignsRhyme":{"pdf":{"parse_method":"plain_text"}}}`},
		{name: "explicit PDF method overrides flat TCADP settings", input: `{"layout_recognize":"TCADP Parser","markdown_image_response_type":"1","Parser:HipSignsRhyme":{"pdf":{"parse_method":"plain_text"}}}`, want: `{"Parser:HipSignsRhyme":{"pdf":{"parse_method":"plain_text"}}}`},
		{name: "MinerU options reach the PDF setup", input: `{"layout_recognize":"MinerU","mineru_parse_method":"ocr","mineru_lang":"English"}`, want: `{"Parser:HipSignsRhyme":{"pdf":{"parse_method":"mineru","mineru_parse_method":"ocr","mineru_lang":"English"}}}`},
		{name: "existing MinerU options win", input: `{"mineru_lang":"English","Parser:HipSignsRhyme":{"pdf":{"parse_method":"mineru","mineru_lang":"Chinese"}}}`, want: `{"Parser:HipSignsRhyme":{"pdf":{"parse_method":"mineru","mineru_lang":"Chinese"}}}`},
		{name: "disabled MinerU controls reach the PDF setup", input: `{"layout_recognize":"MinerU","mineru_formula_enable":false,"mineru_table_enable":false}`, want: `{"Parser:HipSignsRhyme":{"pdf":{"parse_method":"mineru","mineru_formula_enable":false,"mineru_table_enable":false}}}`},
		{name: "enabled MinerU controls reach the PDF setup", input: `{"mineru_formula_enable":true,"mineru_table_enable":true}`, want: `{"Parser:HipSignsRhyme":{"pdf":{"mineru_formula_enable":true,"mineru_table_enable":true}}}`},
		{name: "MinerU controls remain independent", input: `{"mineru_formula_enable":true,"mineru_table_enable":false}`, want: `{"Parser:HipSignsRhyme":{"pdf":{"mineru_formula_enable":true,"mineru_table_enable":false}}}`},
		{name: "only formula is disabled", input: `{"mineru_formula_enable":false}`, want: `{"Parser:HipSignsRhyme":{"pdf":{"mineru_formula_enable":false}}}`},
		{name: "only table is enabled", input: `{"mineru_table_enable":true}`, want: `{"Parser:HipSignsRhyme":{"pdf":{"mineru_table_enable":true}}}`},
		{name: "null MinerU controls stay omitted", input: `{"mineru_formula_enable":null,"mineru_table_enable":null}`, want: `{}`},
		{name: "an existing disabled formula wins", input: `{"mineru_formula_enable":true,"mineru_table_enable":false,"Parser:HipSignsRhyme":{"pdf":{"mineru_formula_enable":false}}}`, want: `{"Parser:HipSignsRhyme":{"pdf":{"mineru_formula_enable":false,"mineru_table_enable":false}}}`},
		{name: "an existing enabled table wins", input: `{"mineru_formula_enable":false,"mineru_table_enable":false,"Parser:HipSignsRhyme":{"pdf":{"mineru_table_enable":true}}}`, want: `{"Parser:HipSignsRhyme":{"pdf":{"mineru_formula_enable":false,"mineru_table_enable":true}}}`},
		{name: "MinerU controls retain book PDF defaults", parser: "book", input: `{"mineru_formula_enable":false}`, want: `{"Parser:HipSignsRhyme":{"pdf":{"mineru_formula_enable":false,"remove_toc":true}}}`},
		{name: "MinerU controls retain paper PDF defaults", parser: "paper", input: `{"mineru_table_enable":false}`, want: `{"Parser:HipSignsRhyme":{"pdf":{"mineru_table_enable":false,"enable_multi_column":true}}}`},
		{name: "MinerU controls need a PDF family", parser: "table", input: `{"mineru_formula_enable":false,"mineru_table_enable":true}`, want: `{}`},
		{name: "picture does not gain a PDF family", parser: "picture", input: `{"mineru_formula_enable":false,"mineru_table_enable":false}`, want: `{}`},
		{name: "table retires malformed formula control", parser: "table", input: `{"mineru_formula_enable":"false"}`, want: `{}`},
		{name: "picture retires malformed table control", parser: "picture", input: `{"mineru_table_enable":0}`, want: `{}`},
		{name: "audio retires structured controls", parser: "audio", input: `{"mineru_formula_enable":[],"mineru_table_enable":{}}`, want: `{}`},
		{name: "email retires malformed controls", parser: "email", input: `{"mineru_formula_enable":1,"mineru_table_enable":"true"}`, want: `{}`},
		{name: "custom canvas MinerU controls are untouched", pipeline: ptrString("canvas-1"), input: `{"mineru_formula_enable":false,"mineru_table_enable":true}`, want: `{"mineru_formula_enable":false,"mineru_table_enable":true}`},
		{name: "unknown parser MinerU controls are untouched", parser: "knowledge_graph", input: `{"mineru_formula_enable":false,"mineru_table_enable":true}`, want: `{"mineru_formula_enable":false,"mineru_table_enable":true}`},
		{name: "picture has no engine path", parser: "picture", input: `{"layout_recognize":"PaddleOCR"}`, want: `{}`},
		{name: "audio has no engine path", parser: "audio", input: `{"layout_recognize":true}`, want: `{}`},
		{name: "pages are normalized", input: `{"pages":[[3,5],[1,2],[6,7]]}`, want: `{"Parser:HipSignsRhyme":{"pdf":{"pages":[[1,7]]}}}`},
		{name: "pages on a pdf-less pipeline", parser: "table", input: `{"pages":[[1,5]]}`, want: `{}`},
		{
			name:   "table columns move to the spreadsheet family",
			parser: "table",
			input:  `{"table_column_mode":"manual","table_column_roles":{"a":"vectorize","b":"metadata","c":"nonsense"},"table_column_names":["a","b",7]}`,
			want:   `{"Parser:HipSignsRhyme":{"spreadsheet":{"column_mode":"manual","column_roles":{"a":"indexing","b":"metadata"},"column_names":["a","b"]}}}`,
		},
		{name: "table columns need a spreadsheet family", parser: "paper", input: `{"table_column_mode":"manual"}`, want: `{}`},
		{name: "zero chunk size on the general chunker", input: `{"chunk_token_num":0}`, want: `{"GeneralChunker:SixApplesFall":{"chunk_token_size":0}}`},
		{name: "zero chunk size on the token chunker", parser: "email", input: `{"chunk_token_num":0}`, want: `{}`},
		{name: "chunk size reached the email chunker", parser: "email", input: `{"chunk_token_num":256}`, want: `{"TokenChunker:WarmBreadSmells":{"chunk_token_size":256}}`},
		{name: "numeric string chunk size", input: `{"chunk_token_num":"256"}`, want: `{"GeneralChunker:SixApplesFall":{"chunk_token_size":256}}`},
		{name: "unusable chunk size is dropped", input: `{"chunk_token_num":"many"}`, want: `{}`},
		{name: "title chunker cap", parser: "book", input: `{"chunk_token_num":256}`, want: `{"TitleChunker:GrumpyGarlicsBake":{"chunk_token_cap":256}}`},
		{name: "title chunker zero cap is dropped", parser: "book", input: `{"chunk_token_num":0}`, want: `{}`},
		{name: "title chunker cap out of range", parser: "book", input: `{"chunk_token_num":64}`, want: `{}`},
		{name: "manual chunker has no cap", parser: "manual", input: `{"chunk_token_num":512}`, want: `{}`},
		{name: "delimiter with backticks and unicode", input: "{\"delimiter\":\"`--`。？\"}", want: `{"GeneralChunker:SixApplesFall":{"delimiters":["` + "`--`" + `","。","？"]}}`},
		{name: "delimiter on a title chunker", parser: "book", input: `{"delimiter":"\n"}`, want: `{}`},
		{name: "context sizes need the general or token chunker", parser: "book", input: `{"table_context_size":10,"image_context_size":20}`, want: `{}`},
		{name: "overlap on a title chunker", parser: "book", input: `{"overlapped_percent":0.29}`, want: `{}`},
		{name: "parent child group", input: `{"parent_child":{"use_parent_child":true,"children_delimiter":"。"}}`, want: `{"GeneralChunker:SixApplesFall":{"parent_child":{"use_parent_child":true,"children_delimiter":"。"},"children_delimiters":["。"]}}`},
		{name: "legacy parent child flags", input: `{"enable_children":true,"children_delimiter":"。；"}`, want: `{"GeneralChunker:SixApplesFall":{"parent_child":{"use_parent_child":true,"children_delimiter":"。；"},"children_delimiters":["。","；"]}}`},
		{name: "parent child switched off", input: `{"enable_children":false}`, want: `{"GeneralChunker:SixApplesFall":{"parent_child":{"use_parent_child":false,"children_delimiter":"\n"},"children_delimiters":[]}}`},
		{name: "group shape wins over the legacy flag", input: `{"parent_child":{"use_parent_child":false,"children_delimiter":"|"},"enable_children":true,"children_delimiter":"。"}`, want: `{"GeneralChunker:SixApplesFall":{"parent_child":{"use_parent_child":false,"children_delimiter":"|"},"children_delimiters":[]}}`},
		{name: "parent child delimiters default to a newline", input: `{"parent_child":{"use_parent_child":true}}`, want: `{"GeneralChunker:SixApplesFall":{"parent_child":{"use_parent_child":true,"children_delimiter":"\n"},"children_delimiters":["\n"]}}`},
		{name: "parent child on a QA chunker", parser: "qa", input: `{"enable_children":true}`, want: `{}`},
		{name: "effective Python child delimiter", input: `{"children_delimiter":"。"}`, want: `{"GeneralChunker:SixApplesFall":{"parent_child":{"use_parent_child":true,"children_delimiter":"。"},"children_delimiters":["。"]}}`},
		{name: "escaped Python child delimiter", input: `{"enable_children":true,"children_delimiter":"\\n"}`, want: `{"GeneralChunker:SixApplesFall":{"parent_child":{"use_parent_child":true,"children_delimiter":"\n"},"children_delimiters":["\n"]}}`},
		{name: "explicit empty child delimiter stays disabled", input: `{"parent_child":{"use_parent_child":true,"children_delimiter":""}}`, want: `{"GeneralChunker:SixApplesFall":{"parent_child":{"use_parent_child":true,"children_delimiter":""},"children_delimiters":[]}}`},
		{name: "existing disabled child group wins", input: `{"enable_children":true,"children_delimiter":"。","GeneralChunker:SixApplesFall":{"parent_child":{"use_parent_child":false,"children_delimiter":"|"}}}`, want: `{"GeneralChunker:SixApplesFall":{"parent_child":{"use_parent_child":false,"children_delimiter":"|"},"children_delimiters":[]}}`},
		{name: "existing enabled child group wins", input: `{"enable_children":false,"GeneralChunker:SixApplesFall":{"parent_child":{"use_parent_child":true,"children_delimiter":"|"}}}`, want: `{"GeneralChunker:SixApplesFall":{"parent_child":{"use_parent_child":true,"children_delimiter":"|"},"children_delimiters":["|"]}}`},
		{name: "explicit runtime child delimiters win", input: `{"enable_children":true,"children_delimiter":"。","GeneralChunker:SixApplesFall":{"children_delimiters":["|"]}}`, want: `{"GeneralChunker:SixApplesFall":{"parent_child":{"use_parent_child":true,"children_delimiter":"。"},"children_delimiters":["|"]}}`},
		{name: "filename weight", parser: "picture", input: `{"filename_embd_weight":0}`, want: `{"Tokenizer:SharpLensFocus":{"filename_embd_weight":0}}`},
		{name: "null filename weight", parser: "picture", input: `{"filename_embd_weight":null}`, want: `{}`},
		{name: "null engine", input: `{"layout_recognize":null}`, want: `{}`},
		{name: "naive alias", parser: "naive", input: `{"layout_recognize":true}`, want: `{"Parser:HipSignsRhyme":{"pdf":{"parse_method":"deepdoc"}}}`},
		{name: "presentation pdf family", parser: "presentation", input: `{"layout_recognize":true}`, want: `{"Parser:HipSignsRhyme":{"pdf":{"parse_method":"deepdoc"}}}`},
		{name: "book carries its remove_toc", parser: "book", input: `{"layout_recognize":true}`, want: `{"Parser:HipSignsRhyme":{"pdf":{"parse_method":"deepdoc","remove_toc":true}}}`},
		{name: "book carries remove_toc alongside pages", parser: "book", input: `{"pages":[[2,4]]}`, want: `{"Parser:HipSignsRhyme":{"pdf":{"pages":[[2,4]],"remove_toc":true}}}`},
		{name: "laws carries its remove_toc", parser: "laws", input: `{"layout_recognize":"plaintext"}`, want: `{"Parser:HipSignsRhyme":{"pdf":{"parse_method":"plain_text","remove_toc":true}}}`},
		{name: "paper carries multi column", parser: "paper", input: `{"layout_recognize":"plaintext"}`, want: `{"Parser:HipSignsRhyme":{"pdf":{"parse_method":"plain_text","enable_multi_column":true}}}`},
		{
			name:  "existing node params win",
			input: `{"layout_recognize":true,"chunk_token_num":4096,"filename_embd_weight":0.9,"Parser:HipSignsRhyme":{"pdf":{"parse_method":"somark"}},"GeneralChunker:SixApplesFall":{"chunk_token_size":512,"delimiters":["\n"]},"Tokenizer:LegalReadersDecide":{"filename_embd_weight":0.1}}`,
			want:  `{"Parser:HipSignsRhyme":{"pdf":{"parse_method":"somark"}},"GeneralChunker:SixApplesFall":{"chunk_token_size":512,"delimiters":["\n"]},"Tokenizer:LegalReadersDecide":{"filename_embd_weight":0.1}}`,
		},
		{
			name:   "an existing family map is merged, not replaced",
			parser: "book",
			input:  `{"layout_recognize":true,"Parser:HipSignsRhyme":{"pdf":{"remove_header_footer":true,"remove_toc":false}}}`,
			want:   `{"Parser:HipSignsRhyme":{"pdf":{"remove_header_footer":true,"remove_toc":false,"parse_method":"deepdoc"}}}`,
		},
		{name: "retired settings are deleted", input: `{"html4excel":true,"task_page_size":256,"video_prompt":"x"}`, want: `{}`},
		{name: "no owned keys", input: `{"chunk_method":"naive","topn_tags":5}`, want: `{"chunk_method":"naive","topn_tags":5}`},
		{name: "empty config", input: `{}`, want: `{}`},
		{name: "canvas rows are skipped", pipeline: ptrString("canvas-1"), input: `{"layout_recognize":true,"chunk_token_num":128}`, want: `{"layout_recognize":true,"chunk_token_num":128}`},
		{name: "unknown parser ids are preserved", parser: "knowledge_graph", input: `{"layout_recognize":true,"chunk_token_num":128}`, want: `{"layout_recognize":true,"chunk_token_num":128}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			config, want := decodeIngestionConfig(t, tc.input), decodeIngestionConfig(t, tc.want)
			parser := tc.parser
			if parser == "" {
				parser = "general"
			}
			if _, err := migrateParserChunkerTokenizerConfig(config, parser, tc.pipeline, "knowledgebase", "row-1"); err != nil {
				t.Fatal(err)
			}
			if got := decodeIngestionConfig(t, encodeIngestionConfig(t, config)); !reflect.DeepEqual(got, want) {
				t.Fatalf("got %s; want %s", encodeIngestionConfig(t, config), tc.want)
			}
			snapshot := encodeIngestionConfig(t, config)
			if changed, err := migrateParserChunkerTokenizerConfig(config, parser, tc.pipeline, "knowledgebase", "row-1"); err != nil || changed {
				t.Fatalf("second run changed=%v, err=%v", changed, err)
			}
			if encodeIngestionConfig(t, config) != snapshot {
				t.Fatal("second run changed config")
			}
		})
	}
}

// TestMigrateParserChunkerTokenizerConfigRejectsMalformedValues keeps invalid
// values for supported PDF settings from modifying the source configuration.
func TestMigrateParserChunkerTokenizerConfigRejectsMalformedValues(t *testing.T) {
	for _, raw := range []string{
		`{"layout_recognize":"MagicOCR"}`,
		`{"layout_recognize":"foo@mistral ocr"}`,
		`{"layout_recognize":"model@instance@somark"}`,
		`{"layout_recognize":"model@instance@opendataloader"}`,
		`{"pages":"1-5"}`,
		`{"pages":[[0,0]]}`,
		`{"pages":[[-0.5,5]]}`,
		`{"pages":[[5,1]]}`,
		`{"layout_recognize":5}`,
		`{"delimiter":5}`,
		`{"parent_child":"yes"}`,
		`{"parent_child":{"use_parent_child":"true"}}`,
		`{"enable_children":"true"}`,
		`{"mineru_formula_enable":"false"}`,
		`{"mineru_formula_enable":0}`,
		`{"mineru_formula_enable":1.5}`,
		`{"mineru_formula_enable":[]}`,
		`{"mineru_formula_enable":{}}`,
		`{"mineru_table_enable":"true"}`,
		`{"mineru_table_enable":1}`,
		`{"mineru_table_enable":0.5}`,
		`{"mineru_table_enable":[]}`,
		`{"mineru_table_enable":{}}`,
		`{"children_delimiter":5}`,
		`{"table_column_mode":5}`,
		`{"table_column_roles":"a"}`,
		`{"table_column_names":"a"}`,
		`{"filename_embd_weight":"heavy"}`,
		`{"table_result_type":2}`,
		`{"layout_recognize":""}`,
	} {
		t.Run(raw, func(t *testing.T) {
			config := decodeIngestionConfig(t, raw)
			before := encodeIngestionConfig(t, config)
			if _, err := migrateParserChunkerTokenizerConfig(config, "general", nil, "knowledgebase", "row-1"); err == nil {
				t.Fatalf("malformed value was accepted: %s", before)
			}
			if encodeIngestionConfig(t, config) != before {
				t.Fatal("a rejected row was modified")
			}
		})
	}
}

// TestMigrateParserChunkerTokenizerConfigLogsRetiredFields distinguishes actual
// retired settings from MinerU controls that a PDF setup can now consume.
func TestMigrateParserChunkerTokenizerConfigLogsRetiredFields(t *testing.T) {
	for _, parser := range []string{"general", "table"} {
		t.Run(parser, func(t *testing.T) {
			core, logs := observer.New(zap.DebugLevel)
			previous := common.Logger
			common.Logger = zap.New(core)
			t.Cleanup(func() { common.Logger = previous })
			config := decodeIngestionConfig(t, `{"html4excel":true,"task_page_size":12,"mineru_formula_enable":false,"mineru_table_enable":true}`)
			if _, err := migrateParserChunkerTokenizerConfig(config, parser, nil, "document", "doc-1"); err != nil {
				t.Fatal(err)
			}
			for _, field := range []string{"html4excel", "task_page_size", "mineru_formula_enable", "mineru_table_enable"} {
				entries := logs.FilterField(zap.String("field", field)).All()
				if parser == "general" && strings.HasPrefix(field, "mineru_") {
					if len(entries) != 0 {
						t.Errorf("migrated %s was reported as retired: %v", field, entries)
					}
				} else if len(entries) != 1 || entries[0].Level != zap.DebugLevel || entries[0].ContextMap()["table"] != "document" || entries[0].ContextMap()["row_id"] != "doc-1" {
					t.Errorf("missing row-specific debug log for %s: %v", field, entries)
				}
			}
		})
	}
}

func TestMigrateIngestionParserConfigsWrappedNumbers(t *testing.T) {
	db := openIngestionMigrationDB(t)
	writeDatabaseVersion(t, db, "v0.26.4")
	raw, err := json.Marshal(`{"auto_keywords":3,"enable_summary":1,"chunk_token_num":512,"custom":{"id":9007199254740993}}`)
	if err != nil {
		t.Fatal(err)
	}
	insertIngestionConfig(t, db, "document", "doc", "general", string(raw))
	if err := migrateIngestionParserConfigs(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	var saved string
	if err := db.Table("document").Select("parser_config").Where("id = ?", "doc").Row().Scan(&saved); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{`"id":9007199254740993`, `"top_n":3`, `"enabled":true`, `"chunk_token_size":512`} {
		if !strings.Contains(saved, field) {
			t.Errorf("missing %s in %s", field, saved)
		}
	}
}

// TestMigrateIngestionParserConfigsBatches checks persisted settings and SQL
// write counts across the 256-row boundary in both tables.
func TestMigrateIngestionParserConfigsBatches(t *testing.T) {
	db := openIngestionMigrationDB(t)
	statements := map[string]int{}
	if err := db.Callback().Update().After("gorm:update").Register("test:count_parser_config_updates", func(tx *gorm.DB) {
		statements[tx.Statement.Table]++
	}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 257; i++ {
		for _, table := range []string{"knowledgebase", "document"} {
			id := fmt.Sprintf("%032d", i)
			config := fmt.Sprintf(`{"custom":%q,%s`, id, python027IngestionConfig[1:])
			insertIngestionConfig(t, db, table, id, "general", config)
		}
	}
	if err := migrateIngestionParserConfigs(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"knowledgebase", "document"} {
		if got := statements[table]; got != 2 {
			t.Fatalf("%s update statements = %d, want 2", table, got)
		}
		var rows []ingestionConfigMigrationRow
		if err := db.Table(table).Find(&rows).Error; err != nil {
			t.Fatal(err)
		}
		if len(rows) != 257 {
			t.Fatalf("%s rows=%d", table, len(rows))
		}
		for _, row := range rows {
			config := decodeIngestionConfig(t, *row.ParserConfig)
			if config["custom"] != row.ID {
				t.Fatalf("%s.%s: got another row's config: %v", table, row.ID, config)
			}
			extractor, _ := config[ingestionTargets["general"].extractorNode].(map[string]any)
			keywords, _ := extractor["keywords"].(map[string]any)
			if keywords["top_n"] != float64(8) {
				t.Fatalf("%s.%s: extractor settings not migrated: %v", table, row.ID, config)
			}
			parserNode, ok := config["Parser:HipSignsRhyme"].(map[string]any)
			if !ok {
				t.Fatalf("%s.%s: parser node missing: %v", table, row.ID, config)
			}
			pdf, _ := parserNode["pdf"].(map[string]any)
			if pdf["parse_method"] != "plain_text" {
				t.Fatalf("%s.%s: pdf=%v", table, row.ID, pdf)
			}
			for _, key := range []string{"mineru_formula_enable", "mineru_table_enable"} {
				if value, exists := pdf[key]; !exists || value != false {
					t.Fatalf("%s.%s: migrated %s=%v, present=%v", table, row.ID, key, value, exists)
				}
				if _, remains := config[key]; remains {
					t.Fatalf("%s.%s: flat %s survived", table, row.ID, key)
				}
			}
			chunker, _ := config["GeneralChunker:SixApplesFall"].(map[string]any)
			if chunker["chunk_token_size"] != float64(256) {
				t.Fatalf("%s.%s: chunker=%v", table, row.ID, chunker)
			}
			if _, leftovers := config["chunk_token_num"]; leftovers {
				t.Fatalf("%s.%s: flat key survived: %v", table, row.ID, config)
			}
		}
	}
	if got := ingestionConfigVersion(t, db); got != ingestionParserConfigTargetVersion {
		t.Fatalf("version=%s", got)
	}
}

func TestMigrateIngestionParserConfigsCacheRespectsPipeline(t *testing.T) {
	db := openIngestionMigrationDB(t)
	previous := common.Logger
	common.Logger = zap.NewNop()
	t.Cleanup(func() { common.Logger = previous })
	const raw = `{"chunk_token_num":128}`
	for _, row := range []struct {
		id, parserID string
	}{
		{"a-general", "general"}, {"b-general", "general"},
		{"c-book", "book"}, {"d-custom", "general"},
	} {
		insertIngestionConfig(t, db, "document", row.id, row.parserID, raw)
	}
	if err := db.Table("document").Where("id = ?", "d-custom").Update("pipeline_id", "custom-pipeline").Error; err != nil {
		t.Fatal(err)
	}
	if err := migrateIngestionParserConfigs(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]string{
		"a-general": `{"GeneralChunker:SixApplesFall":{"chunk_token_size":128}}`,
		"b-general": `{"GeneralChunker:SixApplesFall":{"chunk_token_size":128}}`,
		"c-book":    `{"TitleChunker:GrumpyGarlicsBake":{"chunk_token_cap":128}}`,
		"d-custom":  raw,
	} {
		if got := readLegacyParserConfig(t, db, "document", id); !reflect.DeepEqual(got, decodeIngestionConfig(t, want)) {
			t.Fatalf("document %s: got %v, want %s", id, got, want)
		}
	}
}

func TestMigrateIngestionParserConfigsMistralOCR(t *testing.T) {
	db := openIngestionMigrationDB(t)
	selectors := map[string]string{
		"knowledgebase": "mistral-ocr-latest@default@Mistral OCR",
		"document":      "mistral-ocr-2512@Mistral OCR",
	}
	for table, selector := range selectors {
		insertIngestionConfig(t, db, table, "row-1", "general", fmt.Sprintf(`{"layout_recognize":%q}`, selector))
	}
	if err := migrateIngestionParserConfigs(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	for table, selector := range selectors {
		var row ingestionConfigMigrationRow
		if err := db.Table(table).Where("id = ?", "row-1").Take(&row).Error; err != nil {
			t.Fatal(err)
		}
		if row.ParserConfig == nil {
			t.Fatalf("%s: parser config is missing", table)
		}
		got := decodeIngestionConfig(t, *row.ParserConfig)
		want := decodeIngestionConfig(t, fmt.Sprintf(`{"Parser:HipSignsRhyme":{"pdf":{"layout_recognizer":%q}}}`, selector))
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: got %v, want %v", table, got, want)
		}
	}
	if got := ingestionConfigVersion(t, db); got != ingestionParserConfigTargetVersion {
		t.Fatalf("version=%s, want %s", got, ingestionParserConfigTargetVersion)
	}
}

func TestMigrateIngestionParserConfigsClampsPageRangeStarts(t *testing.T) {
	for _, migration := range []struct {
		name string
		run  func(context.Context, *gorm.DB) error
	}{
		{"flat keys", migrateIngestionParserConfigs},
		{"legacy normalization", migrateIngestionLegacyConfigs},
	} {
		t.Run(migration.name, func(t *testing.T) {
			db := openIngestionMigrationDB(t)
			insertIngestionConfig(t, db, "knowledgebase", "zero", "general", `{"pages":[[0,1000000]]}`)
			insertIngestionConfig(t, db, "document", "negative", "general", `{"pages":[[-2,3],[5,8]]}`)
			if err := migration.run(t.Context(), db); err != nil {
				t.Fatal(err)
			}
			for _, tc := range []struct {
				table string
				id    string
				pages string
			}{
				{"knowledgebase", "zero", `[[1,1000000]]`},
				{"document", "negative", `[[1,3],[5,8]]`},
			} {
				got := readLegacyParserConfig(t, db, tc.table, tc.id)
				want := decodeIngestionConfig(t, fmt.Sprintf(`{"Parser:HipSignsRhyme":{"pdf":{"pages":%s}}}`, tc.pages))
				if !reflect.DeepEqual(got, want) {
					t.Errorf("%s.%s config = %v; want %v", tc.table, tc.id, got, want)
				}
			}
		})
	}
}

func TestMigrateIngestionParserConfigsSkipsInvalidRows(t *testing.T) {
	for _, tc := range []struct {
		raw    string
		reason string
	}{
		{`{"pages":[[0,0]],"auto_keywords":8}`, "invalid page range [1,0]"},
		{`{"pages":[[9,2]]}`, "invalid page range [9,2]"},
		{`{"mineru_formula_enable":"false"}`, "mineru_formula_enable"},
		{`{"mineru_table_enable":0}`, "mineru_table_enable"},
		{`not-json`, "invalid parser_config JSON object"},
		{`{"auto_keywords":"8","auto_questions":2}`, "auto_keywords"},
		{`{"enable_metadata":true,"metadata":[{"name":"author"}]}`, "metadata"},
		{`{"enable_metadata":true,"metadata":{"type":"object","required":["author"],"properties":{"author":{"type":"object","properties":{"name":{"type":"string"}}}}}}`, "metadata"},
	} {
		t.Run(tc.raw, func(t *testing.T) {
			db := openIngestionMigrationDB(t)
			core, logs := observer.New(zap.DebugLevel)
			previous := common.Logger
			common.Logger = zap.New(core)
			t.Cleanup(func() { common.Logger = previous })

			const valid = `{"pages":[[2,3]]}`
			insertIngestionConfig(t, db, "knowledgebase", "a", "general", valid)
			insertIngestionConfig(t, db, "knowledgebase", "b", "general", tc.raw)
			insertIngestionConfig(t, db, "knowledgebase", "c", "general", valid)
			insertIngestionConfig(t, db, "document", "d", "general", valid)
			if err := migrateIngestionParserConfigs(t.Context(), db); err != nil {
				t.Fatal(err)
			}
			const migrated = `{"Parser:HipSignsRhyme":{"pdf":{"pages":[[2,3]]}}}`
			for _, want := range []struct {
				table string
				id    string
				raw   string
			}{
				{"knowledgebase", "a", migrated},
				{"knowledgebase", "b", tc.raw},
				{"knowledgebase", "c", migrated},
				{"document", "d", migrated},
			} {
				var row ingestionConfigMigrationRow
				if err := db.Table(want.table).Where("id = ?", want.id).Take(&row).Error; err != nil {
					t.Fatal(err)
				}
				if row.ParserConfig == nil || *row.ParserConfig != want.raw {
					t.Errorf("%s.%s: expected parser_config %s", want.table, want.id, want.raw)
				}
			}
			entries := logs.FilterField(zap.String("table", "knowledgebase")).FilterField(zap.String("row_id", "b")).All()
			if len(entries) != 1 || entries[0].Level != zap.DebugLevel || !strings.Contains(fmt.Sprint(entries[0].ContextMap()["error"]), tc.reason) {
				t.Errorf("expected a debug log for knowledgebase.b containing %q, got %v", tc.reason, entries)
			}
			// A row that could not be converted leaves this step's version unset so
			// the next start retries it; the step must not claim completion.
			if got := ingestionConfigVersion(t, db); got != "" {
				t.Errorf("version = %q; want it unset after a skipped row", got)
			}
			warnings := logs.FilterLevelExact(zap.WarnLevel).All()
			if len(warnings) != 1 {
				t.Fatalf("warnings = %d; want one warning naming the unconverted row", len(warnings))
			}
			fields := warnings[0].ContextMap()
			if got, want := fields["rows"], int64(1); got != want {
				t.Errorf("rows = %v; want %v", got, want)
			}
			if got := fmt.Sprint(fields["row_ids"]); !strings.Contains(got, "b") {
				t.Errorf("row_ids = %q; want it to name row b", got)
			}
		})
	}
}

// TestMigrateIngestionParserConfigsRetiresMalformedMinerUControlsWithoutPDF
// exercises real batch commit and row-specific retirement logs. Values that
// have no PDF consumer must not prevent an otherwise valid database upgrade.
func TestMigrateIngestionParserConfigsRetiresMalformedMinerUControlsWithoutPDF(t *testing.T) {
	core, logs := observer.New(zap.DebugLevel)
	previous := common.Logger
	common.Logger = zap.New(core)
	t.Cleanup(func() { common.Logger = previous })
	db := openIngestionMigrationDB(t)
	const raw = `{"mineru_formula_enable":"false","mineru_table_enable":{},"unowned_setting":"retained"}`
	var parsers []string
	for parser, target := range ingestionTargets {
		if target.pdf {
			continue
		}
		parsers = append(parsers, parser)
		for _, table := range []string{"knowledgebase", "document"} {
			insertIngestionConfig(t, db, table, parser, parser, raw)
		}
	}
	if len(parsers) == 0 {
		t.Fatal("fixture has no non-PDF parser targets")
	}
	if err := migrateIngestionParserConfigs(t.Context(), db); err != nil {
		t.Fatalf("unused malformed controls blocked migration: %v", err)
	}
	for _, table := range []string{"knowledgebase", "document"} {
		var rows []ingestionConfigMigrationRow
		if err := db.Table(table).Find(&rows).Error; err != nil {
			t.Fatal(err)
		}
		if len(rows) != len(parsers) {
			t.Fatalf("%s rows=%d; want %d", table, len(rows), len(parsers))
		}
		for _, row := range rows {
			config := decodeIngestionConfig(t, *row.ParserConfig)
			if !reflect.DeepEqual(config, map[string]any{"unowned_setting": "retained"}) {
				t.Errorf("%s.%s: unused controls or unwanted setup remain: %v", table, row.ID, config)
			}
			for _, field := range []string{"mineru_formula_enable", "mineru_table_enable"} {
				entries := logs.FilterField(zap.String("field", field)).
					FilterField(zap.String("table", table)).
					FilterField(zap.String("row_id", row.ID)).All()
				if len(entries) != 1 || entries[0].Level != zap.DebugLevel {
					t.Errorf("%s.%s: expected one retirement debug log for %s, got %v", table, row.ID, field, entries)
				}
			}
		}
	}
	if got := ingestionConfigVersion(t, db); got != ingestionParserConfigTargetVersion {
		t.Fatalf("migration version=%q; want %q", got, ingestionParserConfigTargetVersion)
	}
	if err := migrateIngestionParserConfigs(t.Context(), db); err != nil {
		t.Fatalf("second migration failed: %v", err)
	}
	if got, want := logs.FilterMessage("Ingestion parser config: dropping setting with no Go consumer").Len(), len(parsers)*2*2; got != want {
		t.Fatalf("retirement logs=%d; want %d without repeat logs", got, want)
	}
}

func TestMigrateIngestionParserConfigsVersionAndEmptyRows(t *testing.T) {
	for _, tc := range []struct {
		name    string
		version string
		shared  string
		skip    bool
	}{
		{"no marker", "", "", false},
		{"python 0.27.2", "v0.27.2", "", false},
		{"rc1", "v1.0.0-rc1", "", false},
		// dev1 covered the dataset cleanup only, so a database sitting on it still
		// needs the conversion; dev2 is the version that records both.
		{"rc2 dev1", "v1.0.0-rc2.dev1", "", false},
		{"rc2 dev2", "v1.0.0-rc2.dev2", "", true},
		{"target", ingestionParserConfigTargetVersion, "", true},
		{"release", "v1.0.0", "", true},
		// Later steps in the chain leave the shared marker at v1.0.0-rc3.dev6, so a
		// database that has started the API since they landed sits there with its
		// parser configs still unconverted. The gate reads this step's own marker,
		// so the conversion still runs on those databases.
		{"shared rc3 dev6, no own marker", "", "v1.0.0-rc3.dev6", false},
		{"shared rc3 dev6, own marker dev1", "v1.0.0-rc2.dev1", "v1.0.0-rc3.dev6", false},
		{"shared rc3 dev6, own marker at target", ingestionParserConfigTargetVersion, "v1.0.0-rc3.dev6", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := openIngestionMigrationDB(t)
			if tc.version != "" {
				writeIngestionConfigVersion(t, db, tc.version)
			}
			if tc.shared != "" {
				writeDatabaseVersion(t, db, tc.shared)
			}
			untouched := []string{``, `null`, `{}`, `{"Parser:HipSignsRhyme":{"pdf":{"parse_method":"somark"}}}`, `{"Extractor:AutoExtractDefault":{"metadata":{"enabled":false}}}`}
			for i, raw := range untouched {
				insertIngestionConfig(t, db, "knowledgebase", fmt.Sprint(i), "general", raw)
			}
			insertIngestionConfig(t, db, "knowledgebase", "old", "general", python027IngestionConfig)
			if err := migrateIngestionParserConfigs(t.Context(), db); err != nil {
				t.Fatal(err)
			}
			var rows []ingestionConfigMigrationRow
			if err := db.Table("knowledgebase").Order("id").Find(&rows).Error; err != nil {
				t.Fatal(err)
			}
			for i, raw := range untouched {
				if *rows[i].ParserConfig != raw {
					t.Fatalf("untouched row %d rewritten: %s", i, *rows[i].ParserConfig)
				}
			}
			unchanged := *rows[len(untouched)].ParserConfig == python027IngestionConfig
			if unchanged != tc.skip {
				t.Fatalf("version gate: skipped=%v; want %v", unchanged, tc.skip)
			}
			wantVersion := ingestionParserConfigTargetVersion
			if tc.skip {
				wantVersion = tc.version
			}
			if got := ingestionConfigVersion(t, db); got != wantVersion {
				t.Fatalf("ingestion config version=%q; want %q", got, wantVersion)
			}
			// The step must leave the shared database version alone. The tenant
			// max-tokens backfill runs next and is gated on the same v1.0.0-rc2.dev2,
			// so advancing the shared marker here would make it skip itself.
			if got := databaseVersion(t, db); got != tc.shared {
				t.Fatalf("shared database version=%q; want %q", got, tc.shared)
			}
		})
	}
}

func ingestionConfigVersion(t *testing.T, db *gorm.DB) string {
	t.Helper()
	version, err := getDatabaseMigrationVersion(t.Context(), db, ingestionParserConfigVersionMarker)
	if err != nil {
		t.Fatalf("failed to read ingestion config version: %v", err)
	}
	return version
}

func writeIngestionConfigVersion(t *testing.T, db *gorm.DB, version string) {
	t.Helper()
	if err := setDatabaseMigrationVersionForMarker(t.Context(), db, ingestionParserConfigVersionMarker, version); err != nil {
		t.Fatalf("failed to write ingestion config version %s: %v", version, err)
	}
}

// python027IngestionConfig is a dataset parser_config as Python v0.27.2 stored
// it: every value differs from the Go default so a lost field is visible.
const python027IngestionConfig = `{"auto_keywords":8,"layout_recognize":"plain text","chunk_token_num":256,"delimiter":"\n","overlapped_percent":0.29,"filename_embd_weight":0.2,"pages":[[1,3]],"table_context_size":10,"image_context_size":20,"html4excel":false,"mineru_formula_enable":false,"mineru_table_enable":false}`

func openIngestionMigrationDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: testutil.NewDBLogger()})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.AutoMigrate(
		&entity.Knowledgebase{},
		&entity.Document{},
		&entity.SystemSettings{},
		&entity.UserCanvas{},
		&entity.UserCanvasVersion{},
	); err != nil {
		t.Fatal(err)
	}
	return db
}

func insertCanvasDSL(t *testing.T, db *gorm.DB, table, id, raw string) {
	t.Helper()
	values := map[string]any{"id": id, "dsl": raw}
	if table == "user_canvas" {
		values["user_id"] = "user"
		values["tenant_id"] = "tenant"
		values["title"] = id
		values["canvas_category"] = "dataflow_canvas"
	} else {
		values["user_canvas_id"] = "canvas"
		values["title"] = id
	}
	if err := db.Table(table).Create(values).Error; err != nil {
		t.Fatal(err)
	}
}

func insertIngestionConfig(t *testing.T, db *gorm.DB, table, id, parserID, raw string) {
	t.Helper()
	values := map[string]any{"id": id, "parser_id": parserID, "parser_config": raw, "created_by": "user"}
	if table == "knowledgebase" {
		values["tenant_id"] = "tenant"
		values["name"] = "dataset"
		values["embd_id"] = "embedding"
	} else {
		values["kb_id"] = "dataset"
		values["source_type"] = "local"
		values["type"] = "doc"
		values["suffix"] = "pdf"
	}
	if err := db.Table(table).Create(values).Error; err != nil {
		t.Fatal(err)
	}
}

func decodeIngestionConfig(t *testing.T, raw string) map[string]any {
	t.Helper()
	var config map[string]any
	if err := json.Unmarshal([]byte(raw), &config); err != nil {
		t.Fatal(err)
	}
	return config
}

func encodeIngestionConfig(t *testing.T, config map[string]any) string {
	t.Helper()
	raw, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

const python027ParserConfig = `{"auto_keywords":8,"auto_questions":3,"enable_metadata":true,"metadata":[{"key":"author","description":"who wrote it"}],"built_in_metadata":[{"key":"update_time"}],"topn_tags":5,"tag_kb_ids":["tag-kb"]}`

func TestMigrateExtractorConfig(t *testing.T) {
	cases := []struct {
		name, parser, input, want string
		pipeline                  *string
	}{
		{name: "Python fields", parser: "naive", input: python027ParserConfig, want: `{"Extractor:AutoExtractDefault":{"keywords":{"top_n":8},"questions":{"top_n":3},"metadata":{"enabled":true,"metadata":[{"key":"author","description":"who wrote it"}],"built_in_metadata":[{"key":"update_time"}]}},"topn_tags":5,"tag_kb_ids":["tag-kb"]}`},
		{name: "missing metadata toggle stays disabled", input: `{"metadata":[{"key":"author"}]}`, want: `{"Extractor:AutoExtractDefault":{"metadata":{"enabled":false,"metadata":[{"key":"author"}],"built_in_metadata":[]}}}`},
		{name: "explicit zero and false", input: `{"auto_keywords":0,"enable_metadata":false,"metadata":[]}`, want: `{"Extractor:AutoExtractDefault":{"keywords":{"top_n":0},"metadata":{"enabled":false,"metadata":[],"built_in_metadata":[]}}}`},
		{name: "existing node values win over Python fields", input: `{"auto_keywords":8,"enable_metadata":true,"metadata":[{"key":"author"}],"Extractor:AutoExtractDefault":{"keywords":{"top_n":2,"enabled":false},"metadata":{"enabled":false,"metadata":[],"built_in_metadata":[]}}}`, want: `{"Extractor:AutoExtractDefault":{"keywords":{"top_n":2,"enabled":false},"metadata":{"enabled":false,"metadata":[],"built_in_metadata":[]}}}`},
		{name: "modular transport is authoritative", input: `{"metadata":{"enabled":true,"metadata":[{"key":"author"}],"built_in_metadata":[]},"Extractor:AutoExtractDefault":{"metadata":{"enabled":false}}}`, want: `{"Extractor:AutoExtractDefault":{"metadata":{"enabled":true,"metadata":[{"key":"author"}],"built_in_metadata":[]}}}`},
		{name: "empty modular transport disables metadata", input: `{"metadata":{},"Extractor:AutoExtractDefault":{"metadata":{"enabled":true}}}`, want: `{"Extractor:AutoExtractDefault":{"metadata":{"enabled":false,"metadata":[],"built_in_metadata":[]}}}`},
		{name: "flat schema", input: `{"enable_metadata":true,"metadata":{"type":"object","properties":{"author":{"type":"string","description":"who","enum":["A"]}},"additionalProperties":false}}`, want: `{"Extractor:AutoExtractDefault":{"metadata":{"enabled":true,"metadata":[{"key":"author","type":"string","description":"who","enum":["A"]}],"built_in_metadata":[]}}}`},
		{name: "description alias", input: `{"enable_metadata":true,"metadata":[{"key":"author","descriptions":"who"}]}`, want: `{"Extractor:AutoExtractDefault":{"metadata":{"enabled":true,"metadata":[{"key":"author","description":"who"}],"built_in_metadata":[]}}}`},
		{name: "tag settings untouched", input: `{"topn_tags":5,"tag_kb_ids":["tag-kb"],"tags":{"tag_file_id":"file"}}`, want: `{"topn_tags":5,"tag_kb_ids":["tag-kb"],"tags":{"tag_file_id":"file"}}`},
		{name: "early Go nodes untouched by the flat pass", input: `{"Extractor:AutoExtractDefault":{"auto_keywords":8,"keywords_sys_prompt":"saved","enable_summary":true,"sys_prompt":"saved summary","auto_tags":5,"tag_file_id":"file","metadata_config":{"enabled":true}}}`, want: `{"Extractor:AutoExtractDefault":{"auto_keywords":8,"keywords_sys_prompt":"saved","enable_summary":true,"sys_prompt":"saved summary","auto_tags":5,"tag_file_id":"file","metadata_config":{"enabled":true}}}`},
		{name: "custom node", pipeline: ptrString("canvas-1"), input: `{"auto_questions":2,"Extractor:Custom":{"summary":{"enabled":true}}}`, want: `{"Extractor:Custom":{"questions":{"top_n":2},"summary":{"enabled":true}}}`},
		{name: "QA has no target", parser: "qa", input: python027ParserConfig, want: python027ParserConfig},
		{name: "table has no target", parser: "table", input: python027ParserConfig, want: python027ParserConfig},
		{name: "QA ignores stale extractor", parser: "qa", input: `{"auto_keywords":8,"Extractor:Old":{}}`, want: `{"auto_keywords":8,"Extractor:Old":{}}`},
		{name: "table ignores stale extractor", parser: "table", input: `{"auto_keywords":8,"Extractor:Old":{}}`, want: `{"auto_keywords":8,"Extractor:Old":{}}`},
		{name: "canvas has no target", pipeline: ptrString("canvas-1"), input: python027ParserConfig, want: python027ParserConfig},
		{name: "empty row", input: `{}`, want: `{}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			config, want := decodeIngestionConfig(t, tc.input), decodeIngestionConfig(t, tc.want)
			parser := tc.parser
			if parser == "" {
				parser = "general"
			}
			if _, err := migrateExtractorConfig(config, parser, tc.pipeline); err != nil {
				t.Fatal(err)
			}
			if got := decodeIngestionConfig(t, encodeIngestionConfig(t, config)); !reflect.DeepEqual(got, want) {
				t.Fatalf("got %s; want %s", encodeIngestionConfig(t, config), tc.want)
			}
			snapshot := encodeIngestionConfig(t, config)
			if changed, err := migrateExtractorConfig(config, parser, tc.pipeline); err != nil || changed {
				t.Fatalf("second run changed=%v, err=%v", changed, err)
			}
			if encodeIngestionConfig(t, config) != snapshot {
				t.Fatal("second run changed config")
			}
		})
	}
}

func ptrString(value string) *string { return &value }

func TestMigrateIngestionParserConfigsCombinesDatasetCleanupAndConversion(t *testing.T) {
	db := openIngestionMigrationDB(t)
	insertIngestionConfig(t, db, "knowledgebase", "kb", "general", `{"raptor":{},"auto_keywords":8}`)
	reads, updates := 0, 0
	if err := db.Callback().Query().After("gorm:query").Register("test:count_dataset_reads", func(tx *gorm.DB) {
		if tx.Statement.Table == "knowledgebase" {
			reads += int(tx.RowsAffected)
		}
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.Callback().Update().After("gorm:update").Register("test:count_dataset_updates", func(tx *gorm.DB) {
		if tx.Statement.Table == "knowledgebase" {
			updates += int(tx.RowsAffected)
		}
	}); err != nil {
		t.Fatal(err)
	}
	if err := migrateIngestionParserConfigs(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	if reads != 1 || updates != 1 {
		t.Fatalf("knowledgebase migration read %d rows and updated %d rows, want one read and one update", reads, updates)
	}
	var row ingestionConfigMigrationRow
	if err := db.Table("knowledgebase").Where("id = ?", "kb").Take(&row).Error; err != nil {
		t.Fatal(err)
	}
	config := decodeIngestionConfig(t, *row.ParserConfig)
	if _, remains := config["raptor"]; remains {
		t.Fatal("dataset cleanup was skipped")
	}
	if _, migrated := config[ingestionTargets["general"].extractorNode]; !migrated {
		t.Fatal("component conversion was skipped")
	}
}

func TestMigrateIngestionParserConfigsCleansDatasetAfterConversionError(t *testing.T) {
	db := openIngestionMigrationDB(t)
	const raw = `{"raptor":{},"pages":[[9,2]],"auto_keywords":8}`
	insertIngestionConfig(t, db, "knowledgebase", "kb", "general", raw)
	insertIngestionConfig(t, db, "document", "doc", "general", raw)
	if err := migrateIngestionParserConfigs(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	dataset := readLegacyParserConfig(t, db, "knowledgebase", "kb")
	if want := decodeIngestionConfig(t, `{"pages":[[9,2]],"auto_keywords":8}`); !reflect.DeepEqual(dataset, want) {
		t.Fatalf("dataset config = %v, want %v", dataset, want)
	}
	document := readLegacyParserConfig(t, db, "document", "doc")
	if want := decodeIngestionConfig(t, raw); !reflect.DeepEqual(document, want) {
		t.Fatalf("document config = %v, want %v", document, want)
	}
	if got := ingestionConfigVersion(t, db); got != "" {
		t.Fatalf("version = %q; want it unset while rows remain unconverted", got)
	}
}

func TestMigrateIngestionParserConfigsUpdateError(t *testing.T) {
	for _, table := range []string{"knowledgebase", "document"} {
		t.Run(table, func(t *testing.T) {
			db := openIngestionMigrationDB(t)
			largeConfig := fmt.Sprintf(`{"custom":%q,%s`, strings.Repeat("x", ingestionConfigUpdateBatchBytes), python027IngestionConfig[1:])
			original := map[string]string{
				"row-a": largeConfig,
				"row-b": python027IngestionConfig,
				"row-c": python027IngestionConfig,
			}
			for id, config := range original {
				insertIngestionConfig(t, db, table, id, "general", config)
			}
			trigger := fmt.Sprintf(`CREATE TRIGGER reject_parser_config_update
				BEFORE UPDATE OF parser_config ON %s WHEN OLD.id = 'row-c'
				BEGIN SELECT RAISE(FAIL, 'forced parser config update failure'); END`, table)
			if err := db.Exec(trigger).Error; err != nil {
				t.Fatal(err)
			}
			err := migrateIngestionParserConfigs(t.Context(), db)
			if err == nil {
				t.Fatal("expected update failure")
			}
			for _, detail := range []string{table, "rows row-b through row-c", "forced parser config update failure"} {
				if !strings.Contains(err.Error(), detail) {
					t.Errorf("error %q does not identify %q", err, detail)
				}
			}
			var rows []ingestionConfigMigrationRow
			if err := db.Table(table).Find(&rows).Error; err != nil {
				t.Fatal(err)
			}
			for _, row := range rows {
				if *row.ParserConfig != original[row.ID] {
					t.Fatalf("failed batch changed row %s", row.ID)
				}
			}
			if got := databaseVersion(t, db); got != "" {
				t.Fatalf("failed migration advanced the shared version to %q", got)
			}
			if got := ingestionConfigVersion(t, db); got != "" {
				t.Fatalf("failed migration advanced the ingestion config version to %q", got)
			}
		})
	}
}

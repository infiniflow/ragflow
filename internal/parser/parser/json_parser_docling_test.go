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

package parser

import (
	"fmt"
	"reflect"
	"testing"

	"ragflow/internal/entity"
	"ragflow/internal/utility"
)

func TestJSONParser_ImportsDoclingReadingOrder(t *testing.T) {
	data := []byte(`{
		"schema_name": "DoclingDocument",
		"version": "1.5.0",
		"body": {"children": [{"$ref": "#/texts/2"}, {"$ref": "#/groups/0"}]},
		"furniture": {"children": [{"$ref": "#/texts/1"}]},
		"groups": [{"children": [
			{"$ref": "#/texts/0"}, {"$ref": "#/groups/0"},
			{"$ref": "#/texts/3"}, {"$ref": "#/texts/50"}
		]}],
		"texts": [
			{"text": "A repeated paragraph", "label": "text", "prov": [
				{"page_no": 1, "bbox": {"l": 10, "t": 50, "r": 60, "b": 40, "coord_origin": "BOTTOMLEFT"}}
			]},
			{"text": "Running footer", "label": "page_footer"},
			{"text": "Results", "label": "section_header", "level": 2, "prov": [
				{"page_no": 1, "bbox": {"l": 10, "t": 70, "r": 50, "b": 60, "coord_origin": "BOTTOMLEFT"}}
			]},
			{"text": "A repeated paragraph", "label": "text", "prov": [
				{"page_no": 2, "bbox": {"l": 10, "t": 20, "r": 60, "b": 30, "coord_origin": "TOPLEFT"}}
			]}
		],
		"pages": {"1": {"size": {"height": 100}}, "2": {"size": {"height": 100}}}
	}`)
	name := "report.json"
	p, format, err := GetParser(utility.GetFileType(name), data)
	if err != nil || format != utility.FileTypeJSON {
		t.Fatalf("selected parser format %v, error %v", format, err)
	}
	res := p.ParseWithResult(t.Context(), name, data)
	if res.Err != nil {
		t.Fatal(res.Err)
	}
	assertJSONTexts(t, res, "Results\n", "A repeated paragraph\n", "A repeated paragraph\n")
	if res.File["page_count"] != 2 || res.File["name"] != name || res.File["size"] != len(data) {
		t.Fatalf("unexpected file metadata: %#v", res.File)
	}

	items := ItemsToMaps(res.JSON)
	if items[0]["layout"] != "heading" || items[0]["heading_level"] != 2 {
		t.Errorf("expected a level-two heading, got %#v", items[0])
	}
	want := [][][]any{
		{{1, 10.0, 50.0, 30.0, 40.0}},
		{{1, 10.0, 60.0, 50.0, 60.0}},
		{{2, 10.0, 60.0, 20.0, 30.0}},
	}
	for i, item := range items {
		if item["page_number"] != want[i][0][0] ||
			!reflect.DeepEqual(item["positions"], want[i]) ||
			!reflect.DeepEqual(item["_pdf_positions"], want[i]) {
			t.Errorf("item %d has incorrect page positions: %#v", i, item)
		}
	}
}

func TestJSONParser_DoclingKeepsPageWhenGeometryIsInvalid(t *testing.T) {
	data := []byte(`{
		"schema_name": "DoclingDocument",
		"body": {"children": [{"$ref": "#/texts/0"}]},
		"texts": [{"text": "Text without a usable box", "prov": [
			{"page_no": 2, "bbox": {"l": "NaN", "t": 1, "r": 2, "b": 3}}
		]}]
	}`)
	res := NewJSONParser().ParseWithResult(t.Context(), "report.json", data)
	assertJSONTexts(t, res, "Text without a usable box\n")
	item := res.JSON[0].ToMap()
	if item["page_number"] != 2 || item["positions"] != nil || item["_pdf_positions"] != nil {
		t.Fatalf("unexpected page metadata: %#v", item)
	}
}

func TestJSONParser_DoclingDetectionKeepsOrdinaryRecords(t *testing.T) {
	p := NewJSONParser()
	ordinary := `{"body":{"children":[]},"schema_name":"OtherDocument","texts":[]}`
	docling := `{"body":{"children":[]},"schema_name":"DoclingDocument","texts":[]}`
	assertJSONTexts(t, p.ParseWithResult(t.Context(), "other.json", []byte(ordinary)), ordinary)
	assertJSONTexts(t, p.ParseWithResult(t.Context(), "records.jsonl", []byte(docling+"\n")), docling)
}

func TestJSONParser_DoclingPreservesTablesWithCaptionsAndProvenance(t *testing.T) {
	data := []byte(`{
		"schema_name": "DoclingDocument",
		"version": "1.5.0",
		"body": {"children": [
			{"$ref": "#/texts/0"},
			{"$ref": "#/tables/0"},
			{"$ref": "#/texts/1"},
			{"$ref": "#/texts/2"},
			{"$ref": "#/texts/3"}
		]},
		"texts": [
			{"text": "Financial Summary", "label": "section_header", "level": 1, "prov": [
				{"page_no": 1, "bbox": {"l": 10, "t": 90, "r": 80, "b": 80, "coord_origin": "BOTTOMLEFT"}}
			]},
			{"text": "Table 1: Quarterly revenue", "label": "caption"},
			{"text": "All figures in USD millions.", "label": "footnote"},
			{"text": "Margins expanded in Q2.", "label": "text", "prov": [
				{"page_no": 2, "bbox": {"l": 10, "t": 20, "r": 90, "b": 10, "coord_origin": "BOTTOMLEFT"}}
			]}
		],
		"tables": [
			{
				"label": "table",
				"children": [{"$ref": "#/texts/1"}],
				"captions": [{"$ref": "#/texts/1"}],
				"footnotes": [{"$ref": "#/texts/2"}],
				"prov": [
					{"page_no": 2, "bbox": {"l": 15, "t": 80, "r": 85, "b": 40, "coord_origin": "BOTTOMLEFT"}}
				],
				"data": {
					"grid": [
						[
							{"text": "Quarter", "column_header": true, "start_row_offset_idx": 0, "start_col_offset_idx": 0},
							{"text": "Revenue", "column_header": true, "start_row_offset_idx": 0, "start_col_offset_idx": 1}
						],
						[
							{"text": "Q1", "start_row_offset_idx": 1, "start_col_offset_idx": 0},
							{"text": "120", "start_row_offset_idx": 1, "start_col_offset_idx": 1}
						]
					]
				}
			}
		],
		"pages": {"1": {"size": {"height": 100}}, "2": {"size": {"height": 100}}}
	}`)

	res := NewJSONParser().ParseWithResult(t.Context(), "financials.json", data)
	if res.Err != nil {
		t.Fatal(res.Err)
	}
	items := ItemsToMaps(res.JSON)
	if len(items) != 4 {
		t.Fatalf("expected 4 items (heading, table, footnote, paragraph) without duplicate caption/footnote, got %d: %#v", len(items), items)
	}
	if items[0]["text"] != "Financial Summary\n" {
		t.Fatalf("item[0] = %#v, want heading", items[0])
	}
	tbl := items[1]
	if tbl[DocTypeKey] != DocTypeTable || tbl["layout"] != "table" {
		t.Fatalf("item[1] should be a table item, got %#v", tbl)
	}
	if tbl["text"] != nil {
		t.Fatalf("table item text should be empty so downstream chunkers render TableData, got %#v", tbl["text"])
	}
	td, ok := tbl["table"].(*entity.TableData)
	if !ok || td == nil {
		t.Fatalf("expected projected *entity.TableData, got %#v", tbl["table"])
	}
	if td.Caption != "Table 1: Quarterly revenue" {
		t.Fatalf("table caption = %q, want %q", td.Caption, "Table 1: Quarterly revenue")
	}
	if td.Page != 2 || tbl["page_number"] != 2 {
		t.Fatalf("table page = (%d, %v), want 2", td.Page, tbl["page_number"])
	}
	if td.HeaderRows != 1 || len(td.Grid) != 2 || len(td.Grid[0]) != 2 ||
		td.Grid[0][0].Text != "Quarter" || td.Grid[0][1].Text != "Revenue" ||
		td.Grid[1][0].Text != "Q1" || td.Grid[1][1].Text != "120" {
		t.Fatalf("unexpected table grid: headerRows=%d grid=%#v", td.HeaderRows, td.Grid)
	}
	wantPos := [][]any{{2, 15.0, 85.0, 20.0, 60.0}}
	gotPos, ok := ExtractPDFPositions(tbl)
	if !ok || !reflect.DeepEqual(gotPos, wantPos) || !reflect.DeepEqual(tbl["_pdf_positions"], wantPos) {
		t.Fatalf("table positions = (%#v, %#v), want %#v", gotPos, tbl["_pdf_positions"], wantPos)
	}
	note := items[2]
	if note[DocTypeKey] != DocTypeText || note["layout"] != "text" || note["text"] != "All figures in USD millions." || note["page_number"] != 2 {
		t.Fatalf("item[2] = %#v, want split table footnote on page 2", note)
	}
	if items[3]["text"] != "Margins expanded in Q2.\n" {
		t.Fatalf("item[3] = %#v, want trailing paragraph", items[3])
	}
}

func TestJSONParser_DoclingTableCellsAndPageCountWithoutPagesMap(t *testing.T) {
	data := []byte(`{
		"schema_name": "DoclingDocument",
		"body": {"children": [{"$ref": "#/tables/0"}]},
		"tables": [
			{
				"prov": [{"page_no": 3}],
				"data": {
					"table_cells": [
						{"text": "Metric", "column_header": true, "start_row_offset_idx": 0, "start_col_offset_idx": 0},
						{"text": "Value", "column_header": true, "start_row_offset_idx": 0, "start_col_offset_idx": 1},
						{"text": "Recall@5", "start_row_offset_idx": 1, "start_col_offset_idx": 0},
						{"text": "0.94", "start_row_offset_idx": 1, "start_col_offset_idx": 1}
					]
				}
			}
		]
	}`)

	res := NewJSONParser().ParseWithResult(t.Context(), "table_only.json", data)
	if res.Err != nil {
		t.Fatal(res.Err)
	}
	if res.File["page_count"] != 3 {
		t.Fatalf("page_count = %#v, want 3 from table provenance", res.File["page_count"])
	}
	items := ItemsToMaps(res.JSON)
	if len(items) != 1 || items[0][DocTypeKey] != DocTypeTable {
		t.Fatalf("expected 1 table item, got %#v", items)
	}
	td, ok := items[0]["table"].(*entity.TableData)
	if !ok || td == nil || len(td.Grid) != 2 || len(td.Grid[1]) != 2 || td.Grid[1][1].Text != "0.94" {
		t.Fatalf("unexpected table data: %#v", items[0]["table"])
	}
}

func TestJSONParser_DoclingEmptyTableFallsBackToCaption(t *testing.T) {
	data := []byte(`{
		"schema_name": "DoclingDocument",
		"body": {"children": [{"$ref": "#/tables/0"}]},
		"texts": [{"text": "Table 2: Empty placeholder", "label": "caption"}],
		"tables": [{"captions": [{"$ref": "#/texts/0"}], "data": {"grid": []}}]
	}`)

	res := NewJSONParser().ParseWithResult(t.Context(), "empty_table.json", data)
	if res.Err != nil {
		t.Fatal(res.Err)
	}
	assertJSONTexts(t, res, "Table 2: Empty placeholder")
}

func TestJSONParser_DoclingPreservesPictures(t *testing.T) {
	data := []byte(`{
		"schema_name": "DoclingDocument",
		"body": {"children": [
			{"$ref": "#/texts/0"}, {"$ref": "#/pictures/0"}, {"$ref": "#/pictures/1"},
			{"$ref": "#/pictures/2"}, {"$ref": "#/pictures/3"}, {"$ref": "#/pictures/4"},
			{"$ref": "#/pictures/5"}, {"$ref": "#/texts/3"}
		]},
		"texts": [
			{"text": "Figure 1: Pipeline", "label": "caption"},
			{"text": "Source: internal benchmark", "label": "footnote"},
			{"text": "600 sec", "label": "text"},
			{"text": "Done.", "label": "text"},
			{"text": "Figure 2: Inline SVG diagram", "label": "caption"}
		],
		"pictures": [
			{
				"label": "picture",
				"captions": [{"$ref": "#/texts/0"}],
				"footnotes": [{"$ref": "#/texts/1"}],
				"children": [{"$ref": "#/texts/0"}, {"$ref": "#/texts/2"}],
				"prov": [{"page_no": 1, "bbox": {"l": 10, "t": 90, "r": 60, "b": 40, "coord_origin": "BOTTOMLEFT"}}]
			},
			{"label": "picture", "image": {"uri": "DATA:IMAGE/PNG;BASE64,iVBORw0KGgo="}},
			{"label": "picture", "image": {"uri": "figures/fig3.png"}},
			{"label": "picture", "image": {"uri": "data:image/png"}},
			{
				"label": "picture",
				"captions": [{"$ref": "#/texts/4"}],
				"image": {"uri": "data:image/svg+xml,%3Csvg%3E%3C/svg%3E"}
			},
			{"label": "picture", "image": {"uri": "data:image/png;base64,not!valid!base64"}}
		],
		"pages": {"1": {"size": {"height": 100}}}
	}`)

	res := NewJSONParser().ParseWithResult(t.Context(), "figures.json", data)
	if res.Err != nil {
		t.Fatal(res.Err)
	}
	items := ItemsToMaps(res.JSON)
	if len(items) != 5 {
		t.Fatalf("expected figure, recognized text, embedded figure, caption-only SVG figure and paragraph, got %d: %#v", len(items), items)
	}
	figure := items[0]
	if figure[DocTypeKey] != DocTypeImage || figure["layout"] != "figure" ||
		figure["text"] != "Figure 1: Pipeline\nSource: internal benchmark" {
		t.Fatalf("item[0] = %#v, want the picture with its caption and footnote", figure)
	}
	wantPos := [][]any{{1, 10.0, 60.0, 10.0, 60.0}}
	if figure["page_number"] != 1 || !reflect.DeepEqual(figure["positions"], wantPos) ||
		!reflect.DeepEqual(figure["_pdf_positions"], wantPos) {
		t.Errorf("picture page positions = %#v", figure)
	}
	if items[1]["text"] != "600 sec\n" {
		t.Errorf("item[1] = %#v, want the text recognized inside the picture", items[1])
	}
	if items[2][DocTypeKey] != DocTypeImage || items[2]["image"] != "data:image/png;base64,iVBORw0KGgo=" {
		t.Errorf("item[2] = %#v, want the embedded image kept", items[2])
	}
	if items[3][DocTypeKey] != DocTypeImage || items[3]["text"] != "Figure 2: Inline SVG diagram" || items[3]["image"] != nil {
		t.Errorf("item[3] = %#v, want non-base64 SVG image dropped while keeping caption", items[3])
	}
	if items[4]["text"] != "Done.\n" {
		t.Errorf("item[4] = %#v, want the trailing paragraph", items[4])
	}
}

func TestJSONParser_DoclingInlineGroupsContentLayersAndOrig(t *testing.T) {
	prov := func(left int) string {
		return fmt.Sprintf(`"prov": [{"page_no": 1, "bbox": {"l": %d, "t": 100, "r": %d, "b": 115, "coord_origin": "TOPLEFT"}}]`, left, left+40)
	}
	data := []byte(`{
		"schema_name": "DoclingDocument",
		"body": {"children": [
			{"$ref": "#/texts/6"}, {"$ref": "#/groups/0"}, {"$ref": "#/texts/7"}, {"$ref": "#/texts/8"}
		]},
		"groups": [
			{"label": "inline", "children": [
				{"$ref": "#/texts/0"}, {"$ref": "#/groups/1"}, {"$ref": "#/pictures/0"},
				{"$ref": "#/texts/3"}, {"$ref": "#/texts/4"}, {"$ref": "#/texts/5"}
			]},
			{"label": "unspecified", "children": [{"$ref": "#/texts/1"}, {"$ref": "#/texts/2"}]}
		],
		"texts": [
			{"text": "Energy is", "label": "text", ` + prov(72) + `},
			{"text": "E = mc^2", "label": "formula", ` + prov(120) + `},
			{"text": "exactly", "label": "text", ` + prov(170) + `},
			{"text": "DRAFT", "label": "text", "content_layer": "furniture", ` + prov(220) + `},
			{"text": "7", "label": "page_footer", ` + prov(270) + `},
			{"text": "", "orig": "as shown.", "label": "text", ` + prov(320) + `},
			{"text": "Running header", "label": "page_header"},
			{"text": "Hidden note", "label": "text", "content_layer": "furniture"},
			{"text": "", "orig": "Recovered from orig", "label": "text"},
			{"text": "Figure 2: Inline diagram", "label": "caption"}
		],
		"pictures": [{"label": "picture", "captions": [{"$ref": "#/texts/9"}]}]
	}`)

	res := NewJSONParser().ParseWithResult(t.Context(), "inline.json", data)
	if res.Err != nil {
		t.Fatal(res.Err)
	}
	items := ItemsToMaps(res.JSON)
	if len(items) != 3 {
		t.Fatalf("expected paragraph, picture and recovered text, got %d: %#v", len(items), items)
	}
	if items[0]["text"] != "Energy is E = mc^2 exactly as shown.\n" {
		t.Fatalf("item[0] = %#v, want one paragraph without furniture or footer", items[0])
	}
	rows, _ := ExtractPDFPositions(items[0])
	if len(rows) != 4 {
		t.Errorf("paragraph positions = %v, want one row per body fragment", rows)
	}
	if items[1][DocTypeKey] != DocTypeImage || items[1]["text"] != "Figure 2: Inline diagram" {
		t.Errorf("item[1] = %#v, want the picture after the paragraph", items[1])
	}
	if items[2]["text"] != "Recovered from orig\n" {
		t.Errorf("item[2] = %#v, want text recovered from orig", items[2])
	}
}

func TestJSONParser_DoclingInlineGroupSkipsBlankFragmentProvenance(t *testing.T) {
	data := []byte(`{
		"schema_name": "DoclingDocument",
		"body": {"children": [{"$ref": "#/groups/0"}]},
		"groups": [
			{"label": "inline", "children": [{"$ref": "#/texts/0"}]}
		],
		"texts": [
			{
				"text": "   ",
				"label": "text",
				"children": [{"$ref": "#/texts/1"}],
				"prov": [{"page_no": 1, "bbox": {"l": 10, "t": 10, "r": 50, "b": 25, "coord_origin": "TOPLEFT"}}]
			},
			{
				"text": "Body",
				"label": "text",
				"prov": [{"page_no": 2, "bbox": {"l": 20, "t": 30, "r": 80, "b": 45, "coord_origin": "TOPLEFT"}}]
			}
		]
	}`)

	res := NewJSONParser().ParseWithResult(t.Context(), "blank_inline.json", data)
	if res.Err != nil {
		t.Fatal(res.Err)
	}
	assertJSONTexts(t, res, "Body\n")
	item := res.JSON[0].ToMap()
	wantPos := [][]any{{2, 20.0, 80.0, 30.0, 45.0}}
	if item["page_number"] != 2 || !reflect.DeepEqual(item["positions"], wantPos) ||
		!reflect.DeepEqual(item["_pdf_positions"], wantPos) {
		t.Fatalf("unexpected inline provenance: %#v", item)
	}
}

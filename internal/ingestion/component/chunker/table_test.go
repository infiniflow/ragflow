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

package chunker

import (
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"strings"
	"testing"

	"ragflow/internal/entity"
	"ragflow/internal/ingestion/component/schema"
	"ragflow/internal/parser/tableutil"
)

// tableChunksOf drives TableChunker.Invoke with default params and returns the emitted maps.
func tableChunksOf(t *testing.T, inputs map[string]any) []map[string]any {
	t.Helper()
	return tableChunksWithParams(t, nil, inputs)
}

// tableChunksWithParams drives TableChunker.Invoke with explicit params and returns the emitted maps.
func tableChunksWithParams(t *testing.T, params, inputs map[string]any) []map[string]any {
	t.Helper()
	comp, err := NewTableChunker(params)
	if err != nil {
		t.Fatalf("NewTableChunker(%v): %v", params, err)
	}
	out, err := comp.Invoke(t.Context(), nil, inputs)
	if err != nil {
		t.Fatalf("TableChunker.Invoke: %v", err)
	}
	chunks, ok := schema.ChunkCarrierToMaps(out["chunks"])
	if !ok {
		t.Fatalf("chunks not []map[string]any: %T", out["chunks"])
	}
	return chunks
}

// tableItem builds a chunker JSON input item carrying the structured TableData
// contract a post-migration producer emits (derived from markup), plus any
// extra fields (positions, sheet_index, ...). It deliberately does
// NOT set "text": the chunker derives a plain text body from TableData.
func tableItem(t *testing.T, html string, extra ...map[string]any) map[string]any {
	t.Helper()
	td, err := tableutil.ParseTableHTML(html)
	if err != nil {
		t.Fatalf("ParseTableHTML(%q): %v", html, err)
	}
	b, err := json.Marshal(td)
	if err != nil {
		t.Fatalf("marshal TableData: %v", err)
	}
	var tbl map[string]any
	if err := json.Unmarshal(b, &tbl); err != nil {
		t.Fatalf("unmarshal TableData: %v", err)
	}
	item := map[string]any{"table": tbl, "doc_type_kwd": "table"}
	if len(extra) > 0 {
		for k, v := range extra[0] {
			item[k] = v
		}
	}
	return item
}

// TestTableChunker_OneChunkPerRow ports the Python table chunker's contract:
// "Every row in table will be treated as a chunk." Two upstream rows must
// yield exactly two chunks, each preserving its own content + metadata.
func TestTableChunker_OneChunkPerRow(t *testing.T) {
	chunks := tableChunksOf(t, map[string]any{
		"name":          "sheet.csv",
		"output_format": "json",
		"json": []map[string]any{
			{
				"text":         "- name: Alice\n- age: 30",
				"doc_type_kwd": "table",
			},
			{
				"text":         "- name: Bob\n- age: 25",
				"doc_type_kwd": "table",
			},
		},
	})

	if len(chunks) != 2 {
		t.Fatalf("got %d chunks, want 2", len(chunks))
	}
	if chunks[0]["text"] != "- name: Alice\n- age: 30" {
		t.Errorf("chunk0 text = %v", chunks[0]["text"])
	}
	if chunks[1]["text"] != "- name: Bob\n- age: 25" {
		t.Errorf("chunk1 text = %v", chunks[1]["text"])
	}
}

// TestTableChunker_EmptyRows yields no chunks when there is no data.
func TestTableChunker_EmptyRows(t *testing.T) {
	chunks := tableChunksOf(t, map[string]any{
		"name":          "sheet.csv",
		"output_format": "json",
		"json":          []map[string]any{},
	})
	if len(chunks) != 0 {
		t.Errorf("got %d chunks, want 0", len(chunks))
	}
}

// TestTableChunkerPreservesHeaderOnlyTable: the header row only becomes a
// chunk itself when the segment has no data rows — then the whole table's
// plain-text rendering is the table's only searchable representation.
func TestTableChunkerPreservesHeaderOnlyTable(t *testing.T) {
	segment := spreadsheetSegmentItem("Sheet1", []string{"ID", "Name"}, nil, 1, 1)
	chunks := tableChunksOf(t, map[string]any{
		"name":          "empty.xlsx",
		"output_format": "json",
		"json":          []map[string]any{segment},
	})
	if len(chunks) != 1 {
		t.Fatalf("got %d chunks, want the header-only table preserved", len(chunks))
	}
	if chunks[0]["doc_type_kwd"] != "table" {
		t.Fatalf("chunk = %#v, want a table chunk", chunks[0])
	}
	if got, ok := chunks[0]["text"].(string); !ok || got == "" {
		t.Fatalf("header-only chunk must carry a plain-text body, got %#v", chunks[0]["text"])
	}
	if chunks[0]["table"] != nil {
		t.Fatalf("structured TableData must be cleared on the emitted chunk: %#v", chunks[0]["table"])
	}
}

func TestTableChunkerPreservesHeaderOnlySheetAlongsideDataSheet(t *testing.T) {
	dataSegment := spreadsheetSegmentItem("Sheet1", []string{"ID", "Name"}, [][]string{{"A-1", "paid"}}, 1, 2)
	headerSegment := spreadsheetSegmentItem("Sheet2", []string{"ID", "Status"}, nil, 2, 1)
	chunks := tableChunksOf(t, map[string]any{
		"name":          "mixed.xlsx",
		"output_format": "json",
		"json":          []map[string]any{dataSegment, headerSegment},
	})
	if len(chunks) != 2 {
		t.Fatalf("got %d chunks, want data row plus header-only segment", len(chunks))
	}
	// The header row of the data segment never becomes a chunk of its own;
	// its column names ride along as the HTML header of the row chunk.
	row0, _ := chunks[0]["text"].(string)
	if !strings.Contains(row0, "<table>") || !strings.Contains(row0, "<td>A-1</td>") ||
		!strings.Contains(row0, "<td>paid</td>") || !strings.Contains(row0, "<th>ID</th>") {
		t.Fatalf("chunk0 = %#v", chunks[0])
	}
	if chunks[1]["doc_type_kwd"] != "table" || chunks[1]["table"] != nil {
		t.Fatalf("chunk1 = %#v, want the header-only segment whole with TableData cleared", chunks[1])
	}
}

// TestTableChunker_ExpandsHTMLRowsWithAlignedPositions covers the P2
// expander: one table item with a row-aligned position matrix (one
// tuple per row, header included) becomes one chunk per data row, each
// carrying its own tuple and the Python "- field: value" line format.
func TestTableChunker_ExpandsHTMLRowsWithAlignedPositions(t *testing.T) {
	table := "<table><caption>orders</caption>\n" +
		"<tr><th>ID</th><th>Status</th></tr>\n" +
		"<tr><td>A-1</td><td>paid</td></tr>\n" +
		"<tr><td>A-2</td><td></td></tr>\n" +
		"</table>\n"
	chunks := tableChunksOf(t, map[string]any{
		"name":          "orders.xlsx",
		"output_format": "json",
		"json": []map[string]any{
			tableItem(t, table, map[string]any{
				"sheet_index": 1,
				"positions":   [][]float64{{1, 1, 1, 1, 2}, {1, 2, 2, 1, 2}, {1, 3, 3, 1, 2}},
			}),
		},
	})
	if len(chunks) != 2 {
		t.Fatalf("got %d chunks, want one per data row", len(chunks))
	}
	c0, _ := chunks[0]["text"].(string)
	if !strings.Contains(c0, "<td>A-1</td>") || !strings.Contains(c0, "<td>paid</td>") || !strings.Contains(c0, "<th>ID</th>") {
		t.Errorf("chunk0 text = %v", chunks[0]["text"])
	}
	// The empty cell is skipped in the row record; the HTML row keeps the row's
	// own id and renders the empty cell plainly.
	c1, _ := chunks[1]["text"].(string)
	if !strings.Contains(c1, "<td>A-2</td>") {
		t.Errorf("chunk1 text = %v", chunks[1]["text"])
	}
	if got := fmt.Sprintf("%v", chunks[0]["positions"]); !strings.Contains(got, "2") || strings.Contains(got, "3") {
		t.Errorf("chunk0 positions should hold only its own tuple, got %v", chunks[0]["positions"])
	}
	if got := fmt.Sprintf("%v", chunks[1]["positions"]); !strings.Contains(got, "3") {
		t.Errorf("chunk1 positions should hold its own tuple, got %v", chunks[1]["positions"])
	}
}

// TestTableChunker_WholeTableTupleNotCopiedToRows guards R1: when the
// position matrix is not row-aligned (a single whole-table tuple), row
// chunks must not inherit it — every row would otherwise locate to the same
// first coordinate. Row chunks get no positions instead.
func TestTableChunker_WholeTableTupleNotCopiedToRows(t *testing.T) {
	table := "<table><tr><th>ID</th></tr><tr><td>a</td></tr><tr><td>b</td></tr></table>"
	chunks := tableChunksOf(t, map[string]any{
		"name":          "sheet.csv",
		"output_format": "json",
		"json": []map[string]any{
			tableItem(t, table, map[string]any{
				"sheet_index": 1,
				"positions":   [][]float64{{1, 1, 2, 1, 1}},
			}),
		},
	})
	if len(chunks) != 2 {
		t.Fatalf("got %d chunks, want 2", len(chunks))
	}
	for i, c := range chunks {
		if p, ok := c["positions"]; ok && p != nil && fmt.Sprintf("%v", p) != "[]" && fmt.Sprintf("%v", p) != "<nil>" {
			t.Errorf("chunk %d leaked whole-table positions: %v", i, p)
		}
	}
}

// TestTableChunker_NonSpreadsheetPositionsNotAttached: a table item without
// spreadsheet identity must not have its positions read as per-row tuples —
// PDF items write layout boxes into the same field, so a five-field matrix
// that happens to align must still be ignored.
func TestTableChunker_NonSpreadsheetPositionsNotAttached(t *testing.T) {
	table := "<table><tr><th>ID</th></tr><tr><td>a</td></tr><tr><td>b</td></tr></table>"
	chunks := tableChunksOf(t, map[string]any{
		"name":          "document.docx",
		"output_format": "json",
		"json": []map[string]any{
			tableItem(t, table, map[string]any{
				"positions": [][]float64{{1, 1, 1, 1, 1}, {1, 2, 2, 1, 1}, {1, 3, 3, 1, 1}},
			}),
		},
	})
	if len(chunks) != 2 {
		t.Fatalf("got %d chunks, want one per data row", len(chunks))
	}
	for i, c := range chunks {
		if p, ok := c["positions"]; ok && p != nil && fmt.Sprintf("%v", p) != "[]" && fmt.Sprintf("%v", p) != "<nil>" {
			t.Errorf("chunk %d kept positions without spreadsheet identity: %v", i, p)
		}
	}
}

// TestTableChunker_HeaderOnlyHTMLTableKeepsWholePayload: a table whose only
// row is the header has nothing to expand; the whole table stays one chunk
// carrying its HTML rendering.
func TestTableChunker_HeaderOnlyHTMLTableKeepsWholePayload(t *testing.T) {
	table := "<table><caption>t</caption>\n<tr><th>A</th><th>B</th></tr>\n</table>\n"
	td, err := tableutil.ParseTableHTML(table)
	if err != nil {
		t.Fatalf("ParseTableHTML: %v", err)
	}
	want := tableutil.RenderTableHTML(td)
	chunks := tableChunksOf(t, map[string]any{
		"name":          "template.xlsx",
		"output_format": "json",
		"json": []map[string]any{
			tableItem(t, table, map[string]any{}),
		},
	})
	if len(chunks) != 1 {
		t.Fatalf("got %d chunks, want the single header-only chunk", len(chunks))
	}
	if chunks[0]["text"] != want {
		t.Fatalf("header-only chunk text = %q, want %q", chunks[0]["text"], want)
	}
}

// TestTableChunker_HeaderlessHTMLFirstRowIsHeader: with no <th> row the
// first row names the columns, matching splitLargeTable's convention.
func TestTableChunker_HeaderlessHTMLFirstRowIsHeader(t *testing.T) {
	table := "<table><tr><td>k</td><td>v</td></tr><tr><td>a</td><td>b</td></tr></table>"
	chunks := tableChunksOf(t, map[string]any{
		"name":          "kv.csv",
		"output_format": "json",
		"json": []map[string]any{
			tableItem(t, table),
		},
	})
	if len(chunks) != 1 {
		t.Fatalf("got %d chunks, want the single data row", len(chunks))
	}
	txt, _ := chunks[0]["text"].(string)
	if !strings.Contains(txt, "<th>k</th>") || !strings.Contains(txt, "<th>v</th>") ||
		!strings.Contains(txt, "<td>a</td>") || !strings.Contains(txt, "<td>b</td>") {
		t.Errorf("text = %v", chunks[0]["text"])
	}
}

// TestTableChunker_ScopedRowHeadersKeepColumnHeader pins the user-visible
// path for MDN-style tables: one column-header row plus four data rows whose
// first cell is a row-scoped <th> must yield four chunks, each repeating the
// column header and carrying its own row label.
func TestTableChunker_ScopedRowHeadersKeepColumnHeader(t *testing.T) {
	table := `<table>` +
		`<tr><th scope="col">Region</th><th scope="col">Orders</th></tr>` +
		`<tr><th scope="row">North</th><td>10</td></tr>` +
		`<tr><th scope="row">South</th><td>20</td></tr>` +
		`<tr><th scope="row">East</th><td>30</td></tr>` +
		`<tr><th scope="row">West</th><td>40</td></tr>` +
		`</table>`
	chunks := tableChunksOf(t, map[string]any{
		"name":          "regions.html",
		"output_format": "json",
		"json":          []map[string]any{tableItem(t, table)},
	})
	if len(chunks) != 4 {
		t.Fatalf("got %d chunks, want 4 (one per data row)", len(chunks))
	}
	labels := []string{"North", "South", "East", "West"}
	for i, label := range labels {
		txt, _ := chunks[i]["text"].(string)
		if !strings.Contains(txt, "<th>Region</th>") || !strings.Contains(txt, "<th>Orders</th>") {
			t.Errorf("chunk %d missing column header: %s", i, txt)
		}
		if !strings.Contains(txt, label) {
			t.Errorf("chunk %d missing row label %q: %s", i, label, txt)
		}
		for _, other := range labels {
			if other != label && strings.Contains(txt, other) {
				t.Errorf("chunk %d unexpectedly contains %q: %s", i, other, txt)
			}
		}
	}
}

// TestTableChunker_HeaderOriginRowspanDoesNotLeak: a vertical merge mastered
// on the header is a column label, not a value. The table view must leave the
// data slot empty instead of stamping the header text into the row chunk.
func TestTableChunker_HeaderOriginRowspanDoesNotLeak(t *testing.T) {
	table := `<table>` +
		`<tr><th rowspan="2">H</th><th>Name</th></tr>` +
		`<tr><td>Alice</td></tr>` +
		`</table>`
	chunks := tableChunksOf(t, map[string]any{
		"name":          "h.xlsx",
		"output_format": "json",
		"json": []map[string]any{
			tableItem(t, table),
		},
	})
	if len(chunks) != 1 {
		t.Fatalf("got %d chunks, want the single data row", len(chunks))
	}
	txt, _ := chunks[0]["text"].(string)
	if strings.Contains(txt, "<td>H</td>") {
		t.Fatalf("header label leaked into the data row: %v", txt)
	}
	if !strings.Contains(txt, "<td></td><td>Alice</td>") {
		t.Fatalf("data row lost its real value or column alignment: %v", txt)
	}
}

// TestTableChunker_PrefersChunksOverJSON pins the shared payload contract: when
// an upstream chunker's chunks and the parser's raw json are both present, the
// chunker-produced chunks win (the #16812 class of bug).
func TestTableChunker_PrefersChunksOverJSON(t *testing.T) {
	chunks := tableChunksOf(t, map[string]any{
		"name":   "doc.xlsx",
		"chunks": []map[string]any{{"text": "CURRENT", "doc_type_kwd": "text"}},
		"json":   []map[string]any{{"text": "STALE", "doc_type_kwd": "text"}},
	})
	if len(chunks) != 1 {
		t.Fatalf("chunks = %d, want 1", len(chunks))
	}
	if text, _ := chunks[0]["text"].(string); text != "CURRENT" {
		t.Fatalf("chunk text = %q, want CURRENT (chunks must win over json)", text)
	}
}

func TestNewTableChunker_RowsPerChunkValidation(t *testing.T) {
	validCases := []map[string]any{
		nil,
		{},
		{"rows_per_chunk": nil},
		{"rows_per_chunk": 1},
		{"rows_per_chunk": float64(5)},
		{"rows_per_chunk": int64(10)},
		{"rows_per_chunk": schema.MaxTableChunkerRowsPerChunk},
	}
	for _, params := range validCases {
		if _, err := NewTableChunker(params); err != nil {
			t.Errorf("NewTableChunker(%v) unexpected error: %v", params, err)
		}
	}

	invalidCases := []map[string]any{
		{"rows_per_chunk": 0},
		{"rows_per_chunk": -2},
		{"rows_per_chunk": schema.MaxTableChunkerRowsPerChunk + 1},
		{"rows_per_chunk": float64(0)},
		{"rows_per_chunk": 1.5},
		{"rows_per_chunk": math.NaN()},
		{"rows_per_chunk": math.Inf(1)},
		{"rows_per_chunk": "3"},
		{"rows_per_chunk": true},
	}
	for _, params := range invalidCases {
		if _, err := NewTableChunker(params); err == nil {
			t.Errorf("NewTableChunker(%v): expected error, got nil", params)
		}
	}
}

func TestTableChunker_RowsPerChunkBatchingAndHeaderReplication(t *testing.T) {
	table := "<table><caption>orders</caption>\n" +
		"<tr><th>ID</th><th>Status</th></tr>\n" +
		"<tr><td>A-1</td><td>paid</td></tr>\n" +
		"<tr><td>A-2</td><td>open</td></tr>\n" +
		"<tr><td>A-3</td><td>hold</td></tr>\n" +
		"<tr><td>A-4</td><td>done</td></tr>\n" +
		"<tr><td>A-5</td><td>void</td></tr>\n" +
		"</table>\n"

	positions := [][]float64{
		{1, 1, 1, 1, 2},
		{1, 2, 2, 1, 2},
		{1, 3, 3, 1, 2},
		{1, 4, 4, 1, 2},
		{1, 5, 5, 1, 2},
		{1, 6, 6, 1, 2},
	}

	chunks := tableChunksWithParams(t, map[string]any{"rows_per_chunk": 2}, map[string]any{
		"name":          "orders.xlsx",
		"output_format": "json",
		"json": []map[string]any{
			tableItem(t, table, map[string]any{
				"sheet_index": 1,
				"positions":   positions,
			}),
		},
	})

	if len(chunks) != 3 {
		t.Fatalf("got %d chunks, want 3 (2+2+1 rows)", len(chunks))
	}

	wantIDs := [][]string{
		{"A-1", "A-2"},
		{"A-3", "A-4"},
		{"A-5"},
	}
	wantPos := [][][]float64{
		{{1, 2, 2, 1, 2}, {1, 3, 3, 1, 2}},
		{{1, 4, 4, 1, 2}, {1, 5, 5, 1, 2}},
		{{1, 6, 6, 1, 2}},
	}

	for i, c := range chunks {
		txt, _ := c["text"].(string)
		if !strings.Contains(txt, "<caption>orders</caption>") ||
			!strings.Contains(txt, "<th>ID</th>") ||
			!strings.Contains(txt, "<th>Status</th>") {
			t.Errorf("chunk %d missing caption/header: %s", i, txt)
		}
		for _, id := range wantIDs[i] {
			if !strings.Contains(txt, "<td>"+id+"</td>") {
				t.Errorf("chunk %d missing expected row %q: %s", i, id, txt)
			}
		}
		if got := strings.Count(txt, "<tr>"); got != 1+len(wantIDs[i]) {
			t.Errorf("chunk %d <tr> count = %d, want %d: %s", i, got, 1+len(wantIDs[i]), txt)
		}
		if c["table"] != nil {
			t.Errorf("chunk %d must clear TableData, got %#v", i, c["table"])
		}
		rawPos, err := json.Marshal(c["positions"])
		if err != nil {
			t.Fatalf("chunk %d marshal positions: %v", i, err)
		}
		var gotPos [][]float64
		if err := json.Unmarshal(rawPos, &gotPos); err != nil {
			t.Fatalf("chunk %d unmarshal positions (%s): %v", i, string(rawPos), err)
		}
		if !reflect.DeepEqual(gotPos, wantPos[i]) {
			t.Errorf("chunk %d positions = %v, want %v", i, gotPos, wantPos[i])
		}
	}
}

func TestTableChunker_RowsPerChunkSkipsEmptyRowsBeforeBatching(t *testing.T) {
	table := "<table>\n" +
		"<tr><th>ID</th><th>Val</th></tr>\n" +
		"<tr><td>R1</td><td>v1</td></tr>\n" +
		"<tr><td>   </td><td></td></tr>\n" +
		"<tr><td>R2</td><td>v2</td></tr>\n" +
		"<tr><td></td><td></td></tr>\n" +
		"<tr><td>R3</td><td>v3</td></tr>\n" +
		"</table>\n"

	positions := [][]float64{
		{1, 1, 1, 1, 2},
		{1, 2, 2, 1, 2},
		{1, 3, 3, 1, 2},
		{1, 4, 4, 1, 2},
		{1, 5, 5, 1, 2},
		{1, 6, 6, 1, 2},
	}

	chunks := tableChunksWithParams(t, map[string]any{"rows_per_chunk": 2}, map[string]any{
		"name":          "sparse.xlsx",
		"output_format": "json",
		"json": []map[string]any{
			tableItem(t, table, map[string]any{
				"sheet_index": 1,
				"positions":   positions,
			}),
		},
	})

	if len(chunks) != 2 {
		t.Fatalf("got %d chunks, want 2 (R1+R2, then R3)", len(chunks))
	}
	c0, _ := chunks[0]["text"].(string)
	if !strings.Contains(c0, "<td>R1</td>") || !strings.Contains(c0, "<td>R2</td>") || strings.Contains(c0, "<td>R3</td>") {
		t.Errorf("chunk0 = %s", c0)
	}
	c1, _ := chunks[1]["text"].(string)
	if !strings.Contains(c1, "<td>R3</td>") || strings.Contains(c1, "<td>R1</td>") || strings.Contains(c1, "<td>R2</td>") {
		t.Errorf("chunk1 = %s", c1)
	}

	wantPos := [][][]float64{
		{{1, 2, 2, 1, 2}, {1, 4, 4, 1, 2}},
		{{1, 6, 6, 1, 2}},
	}
	for i, c := range chunks {
		rawPos, _ := json.Marshal(c["positions"])
		var gotPos [][]float64
		if err := json.Unmarshal(rawPos, &gotPos); err != nil {
			t.Fatalf("chunk %d unmarshal positions: %v", i, err)
		}
		if !reflect.DeepEqual(gotPos, wantPos[i]) {
			t.Errorf("chunk %d positions = %v, want %v", i, gotPos, wantPos[i])
		}
	}
}

func TestTableChunker_RowsPerChunkFlattensMergedCellsAcrossBatches(t *testing.T) {
	table := `<table>` +
		`<tr><th>Group</th><th>Item</th></tr>` +
		`<tr><td rowspan="3">G1</td><td>I1</td></tr>` +
		`<tr><td>I2</td></tr>` +
		`<tr><td>I3</td></tr>` +
		`</table>`

	chunks := tableChunksWithParams(t, map[string]any{"rows_per_chunk": 2}, map[string]any{
		"name":          "merged.xlsx",
		"output_format": "json",
		"json":          []map[string]any{tableItem(t, table)},
	})
	if len(chunks) != 2 {
		t.Fatalf("got %d chunks, want 2", len(chunks))
	}
	c0, _ := chunks[0]["text"].(string)
	if strings.Count(c0, "<td>G1</td>") != 2 || !strings.Contains(c0, "<td>I1</td>") || !strings.Contains(c0, "<td>I2</td>") {
		t.Errorf("chunk0 = %s", c0)
	}
	c1, _ := chunks[1]["text"].(string)
	if strings.Count(c1, "<td>G1</td>") != 1 || !strings.Contains(c1, "<td>I3</td>") || !strings.Contains(c1, "<th>Group</th>") {
		t.Errorf("chunk1 = %s", c1)
	}
}

func TestTableChunker_RowsPerChunkLargerThanTableEmitsSingleChunk(t *testing.T) {
	table := "<table><tr><th>A</th></tr><tr><td>1</td></tr><tr><td>2</td></tr></table>"
	chunks := tableChunksWithParams(t, map[string]any{"rows_per_chunk": 10}, map[string]any{
		"name":          "small.xlsx",
		"output_format": "json",
		"json":          []map[string]any{tableItem(t, table)},
	})
	if len(chunks) != 1 {
		t.Fatalf("got %d chunks, want 1", len(chunks))
	}
	txt, _ := chunks[0]["text"].(string)
	if !strings.Contains(txt, "<th>A</th>") || !strings.Contains(txt, "<td>1</td>") || !strings.Contains(txt, "<td>2</td>") {
		t.Errorf("chunk0 = %s", txt)
	}
}

func TestTableChunker_RowsPerChunkPreservesHeaderOnlyTable(t *testing.T) {
	table := "<table><tr><th>A</th><th>B</th></tr></table>"
	chunks := tableChunksWithParams(t, map[string]any{"rows_per_chunk": 5}, map[string]any{
		"name":          "header.xlsx",
		"output_format": "json",
		"json":          []map[string]any{tableItem(t, table)},
	})
	if len(chunks) != 1 {
		t.Fatalf("got %d chunks, want 1", len(chunks))
	}
	txt, _ := chunks[0]["text"].(string)
	if !strings.Contains(txt, "<th>A</th>") || !strings.Contains(txt, "<th>B</th>") {
		t.Errorf("chunk0 = %s", txt)
	}
}

func TestTableChunker_SkipsSpacerRowsInsideVerticalMerge(t *testing.T) {
	table := `<table>` +
		`<tr><th>Phase</th><th>Doc</th></tr>` +
		`<tr><td rowspan="3">Design</td><td>Spec</td></tr>` +
		`<tr><td></td></tr>` +
		`<tr><td>Report</td></tr>` +
		`</table>`
	positions := [][]float64{
		{1, 1, 1, 1, 2},
		{1, 2, 2, 1, 2},
		{1, 3, 3, 1, 1},
		{1, 4, 4, 1, 2},
	}

	single := tableChunksWithParams(t, map[string]any{"rows_per_chunk": 1}, map[string]any{
		"name":          "flow.xls",
		"output_format": "json",
		"json": []map[string]any{
			tableItem(t, table, map[string]any{
				"sheet_index": 1,
				"positions":   positions,
			}),
		},
	})
	if len(single) != 2 {
		t.Fatalf("rows_per_chunk=1 got %d chunks, want 2 (spacer row skipped)", len(single))
	}
	c0, _ := single[0]["text"].(string)
	c1, _ := single[1]["text"].(string)
	if !strings.Contains(c0, "<td>Design</td><td>Spec</td>") {
		t.Errorf("chunk0 = %s", c0)
	}
	if !strings.Contains(c1, "<td>Design</td><td>Report</td>") {
		t.Errorf("chunk1 = %s", c1)
	}
	rawPos1, _ := json.Marshal(single[1]["positions"])
	var gotPos1 [][]float64
	if err := json.Unmarshal(rawPos1, &gotPos1); err != nil {
		t.Fatalf("unmarshal chunk1 positions: %v", err)
	}
	if want := [][]float64{{1, 4, 4, 1, 2}}; !reflect.DeepEqual(gotPos1, want) {
		t.Errorf("chunk1 positions = %v, want %v", gotPos1, want)
	}

	batched := tableChunksWithParams(t, map[string]any{"rows_per_chunk": 2}, map[string]any{
		"name":          "flow.xls",
		"output_format": "json",
		"json": []map[string]any{
			tableItem(t, table, map[string]any{
				"sheet_index": 1,
				"positions":   positions,
			}),
		},
	})
	if len(batched) != 1 {
		t.Fatalf("rows_per_chunk=2 got %d chunks, want 1", len(batched))
	}
	b0, _ := batched[0]["text"].(string)
	if strings.Count(b0, "<tr>") != 3 || !strings.Contains(b0, "<td>Design</td><td>Spec</td>") || !strings.Contains(b0, "<td>Design</td><td>Report</td>") {
		t.Errorf("batched chunk0 = %s", b0)
	}
}

func TestTableChunker_PreservesMultiLevelHeaderSpansAndZeroHeaderRows(t *testing.T) {
	multiLevel := `<table><caption>Sales</caption>` +
		`<tr><th rowspan="2">Dept</th><th colspan="2">East</th></tr>` +
		`<tr><th>Q1</th><th>Q2</th></tr>` +
		`<tr><td rowspan="2">Eng</td><td>10</td><td>20</td></tr>` +
		`<tr><td>30</td><td>40</td></tr>` +
		`</table>`
	chunks := tableChunksOf(t, map[string]any{
		"name": "sales.xlsx",
		"json": []map[string]any{tableItem(t, multiLevel)},
	})
	if len(chunks) != 2 {
		t.Fatalf("got %d chunks, want 2", len(chunks))
	}
	for i, ck := range chunks {
		txt, _ := ck["text"].(string)
		if !strings.Contains(txt, "<caption>Sales</caption>") {
			t.Errorf("chunk %d missing caption: %s", i, txt)
		}
		if !strings.Contains(txt, `<tr><th rowspan="2">Dept</th><th colspan="2">East</th></tr>`) {
			t.Errorf("chunk %d flattened multi-level header row 0: %s", i, txt)
		}
		if !strings.Contains(txt, `<tr><th>Q1</th><th>Q2</th></tr>`) {
			t.Errorf("chunk %d lost multi-level header row 1: %s", i, txt)
		}
	}
	if txt, _ := chunks[1]["text"].(string); !strings.Contains(txt, `<tr><td>Eng</td><td>30</td><td>40</td></tr>`) {
		t.Errorf("chunk 1 lost projected data rowspan: %s", txt)
	}

	// HeaderRows == 0: emits no <th> rows while preserving caption and all rows as data.
	headerless := &entity.TableData{
		Caption:    "KV Form",
		HeaderRows: 0,
		Grid: [][]entity.TableCell{
			{{Text: "Project"}, {Text: "Alpha"}},
			{{Text: "Owner"}, {Text: "Alice"}},
		},
	}
	kvChunks := tableChunksOf(t, map[string]any{
		"name": "form.xlsx",
		"json": []map[string]any{{"doc_type_kwd": "table", "table": headerless}},
	})
	if len(kvChunks) != 2 {
		t.Fatalf("headerless got %d chunks, want 2", len(kvChunks))
	}
	for i, ck := range kvChunks {
		txt, _ := ck["text"].(string)
		if strings.Contains(txt, "<th") {
			t.Errorf("headerless chunk %d unexpectedly emitted <th>: %s", i, txt)
		}
		if !strings.Contains(txt, "<caption>KV Form</caption>") {
			t.Errorf("headerless chunk %d missing caption: %s", i, txt)
		}
	}
}

func TestTableChunker_IncludeHeaderOption(t *testing.T) {
	if _, err := NewTableChunker(map[string]any{"include_header": "false"}); err == nil {
		t.Fatal("expected error for non-boolean include_header")
	}

	td := &entity.TableData{
		Caption:    "Sales | Q1",
		HeaderRows: 2,
		Grid: [][]entity.TableCell{
			{{Text: "Dept", ColSpan: 1, RowSpan: 2}, {Text: "East", ColSpan: 2, RowSpan: 1}, {Covered: true, OriginRow: 0, OriginCol: 1}},
			{{Covered: true, OriginRow: 0, OriginCol: 0}, {Text: "Q1"}, {Text: "Q2"}},
			{{Text: "Eng", ColSpan: 1, RowSpan: 2}, {Text: "100"}, {Text: "120"}},
			{{Covered: true, OriginRow: 2, OriginCol: 0}, {Text: "80"}, {Text: "95"}},
		},
	}
	pos := [][]float64{
		{1, 1, 1, 1, 3},
		{1, 2, 2, 1, 3},
		{1, 3, 3, 1, 3},
		{1, 4, 4, 1, 3},
	}

	chunksOff := tableChunksWithParams(t, map[string]any{
		"rows_per_chunk": 1,
		"include_header": false,
	}, map[string]any{
		"name": "sales.xlsx",
		"json": []map[string]any{{
			"doc_type_kwd": "table",
			"table":        td,
			"sheet":        "Sales",
			"sheet_index":  1,
			"positions":    pos,
		}},
	})
	if len(chunksOff) != 2 {
		t.Fatalf("got %d chunks, want 2", len(chunksOff))
	}
	for i, ck := range chunksOff {
		txt, _ := ck["text"].(string)
		if strings.Contains(txt, "<th") || strings.Contains(txt, "<caption>") {
			t.Errorf("chunk %d must not include header or caption when include_header=false: %s", i, txt)
		}
	}
	if txt, _ := chunksOff[1]["text"].(string); !strings.Contains(txt, "<td>Eng</td><td>80</td><td>95</td>") {
		t.Errorf("chunk 1 lost projected data rowspan: %s", txt)
	}
	rawPos1, err := json.Marshal(chunksOff[1]["positions"])
	if err != nil || !strings.Contains(string(rawPos1), "[1,4,4,1,3]") {
		t.Errorf("chunk 1 positions = %s, want row 4 tuple", rawPos1)
	}

	// Header-only table with include_header=false emits no chunks.
	headerOnly := &entity.TableData{
		Caption:    "OnlyHeader",
		HeaderRows: 1,
		Grid:       [][]entity.TableCell{{{Text: "ColA"}, {Text: "ColB"}}},
	}
	emptyChunks := tableChunksWithParams(t, map[string]any{"include_header": false}, map[string]any{
		"name": "empty.xlsx",
		"json": []map[string]any{{"doc_type_kwd": "table", "table": headerOnly}},
	})
	if len(emptyChunks) != 0 {
		t.Fatalf("expected 0 chunks for header-only table when include_header=false, got %d", len(emptyChunks))
	}
}

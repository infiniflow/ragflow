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
	"context"
	"fmt"
	"strings"
	"testing"

	"ragflow/internal/entity"
	"ragflow/internal/parser/tableutil"
)

// TestGeneralChunkerKeepsLargeTablesWhole pins the atomic policy for PDF
// tables and unstructured (HTML-only, no TableData) table items: without
// structured TableData, chunk_token_size does not attempt to slice raw HTML.
func TestGeneralChunkerKeepsLargeTablesWhole(t *testing.T) {
	component, err := NewGeneralChunker(map[string]any{"chunk_token_size": 512})
	if err != nil {
		t.Fatal(err)
	}

	table := "<table><tr><th>header</th></tr>" +
		strings.Repeat("<tr><td>cell value</td></tr>", 400) +
		"</table>"
	if tokens := tokenizeStr(table); tokens <= 512 {
		t.Fatalf("test table has %d tokens, want more than the 512 budget", tokens)
	}

	for _, fileType := range []string{"docx", "pdf"} {
		t.Run(fileType, func(t *testing.T) {
			out, err := component.Invoke(context.Background(), nil, map[string]any{
				"name":          "large." + fileType,
				"file_type":     fileType,
				"output_format": "json",
				"json": []map[string]any{{
					"text":         table,
					"doc_type_kwd": "table",
				}},
			})
			if err != nil {
				t.Fatal(err)
			}
			chunks := outputChunks(t, out)
			if len(chunks) != 1 {
				t.Fatalf("chunks = %d, want 1: unstructured HTML table is not split", len(chunks))
			}
			if got := chunks[0]["doc_type_kwd"]; got != "table" {
				t.Fatalf("doc_type_kwd = %v, want table", got)
			}
			if got, _ := chunks[0]["text"].(string); got != table {
				t.Fatalf("table text changed: got %d bytes, want %d", len(got), len(table))
			}
		})
	}
}

func buildStructuredDocumentTable(dataRows int, cellBody func(row int) string) *entity.TableData {
	rows := make([][]tableutil.CellInput, 0, dataRows+1)
	headerFlags := make([]bool, 0, dataRows+1)
	rows = append(rows, []tableutil.CellInput{
		{Text: "Item"},
		{Text: "Details"},
	})
	headerFlags = append(headerFlags, true)
	for i := 0; i < dataRows; i++ {
		rows = append(rows, []tableutil.CellInput{
			{Text: fmt.Sprintf("ROW-%03d", i)},
			{Text: cellBody(i)},
		})
		headerFlags = append(headerFlags, false)
	}
	return tableutil.BuildTableData(rows, headerFlags, "")
}

// TestGeneralChunkerSplitsLargeStructuredDocumentTables verifies that oversized
// structured TableData units in both DOCX (chunkDOCX) and DOC (chunkGeneral)
// are split into row-granular, header-repeating sub-tables instead of a single
// mega-chunk.
func TestGeneralChunkerSplitsLargeStructuredDocumentTables(t *testing.T) {
	component, err := NewGeneralChunker(map[string]any{"chunk_token_size": 256})
	if err != nil {
		t.Fatal(err)
	}

	td := buildStructuredDocumentTable(60, func(row int) string {
		return fmt.Sprintf("payload for entry %03d with enough descriptive words to cross the token budget", row)
	})
	if tokens := tokenizeStr(tableutil.RenderTableHTML(td)); tokens <= 256 {
		t.Fatalf("test table has %d tokens, want > 256", tokens)
	}

	for _, fileType := range []string{"docx", "doc"} {
		t.Run(fileType, func(t *testing.T) {
			out, err := component.Invoke(context.Background(), nil, map[string]any{
				"name":          "large." + fileType,
				"file_type":     fileType,
				"output_format": "json",
				"json": []map[string]any{{
					"table":        td,
					"doc_type_kwd": "table",
				}},
			})
			if err != nil {
				t.Fatal(err)
			}
			chunks := outputChunks(t, out)
			if len(chunks) < 3 {
				t.Fatalf("chunks = %d, want >= 3 split sub-tables", len(chunks))
			}

			var combined strings.Builder
			for i, ck := range chunks {
				if got := ck["doc_type_kwd"]; got != "table" {
					t.Fatalf("chunk[%d] doc_type_kwd = %v, want table", i, got)
				}
				if _, leaked := ck["table"]; leaked {
					t.Fatalf("chunk[%d] leaked structured table field into output", i)
				}
				text, _ := ck["text"].(string)
				if !strings.Contains(text, "<th>Item</th>") || !strings.Contains(text, "<th>Details</th>") {
					t.Fatalf("chunk[%d] missing repeated header cells: %q", i, text)
				}
				combined.WriteString(text)
			}

			all := combined.String()
			for row := 0; row < 60; row++ {
				marker := fmt.Sprintf("ROW-%03d", row)
				if !strings.Contains(all, marker) {
					t.Fatalf("missing row marker %q across split chunks", marker)
				}
			}
		})
	}
}

// TestGeneralChunkerLargeDOCXTableWithMergedSpansAndContext verifies that
// merged rowspan groups stay intact across splits and that table_context_size
// attaches ContextAbove only to the first sub-table and ContextBelow only to
// the last sub-table.
func TestGeneralChunkerLargeDOCXTableWithMergedSpansAndContext(t *testing.T) {
	component, err := NewGeneralChunker(map[string]any{
		"chunk_token_size":   120,
		"table_context_size": 32,
	})
	if err != nil {
		t.Fatal(err)
	}

	rows := [][]tableutil.CellInput{
		{{Text: "Group"}, {Text: "Value"}},
	}
	headerFlags := []bool{true}
	// 12 groups of 2 rows joined by RowSpan=2 so a naive cut would split a group.
	for g := 0; g < 12; g++ {
		rows = append(rows,
			[]tableutil.CellInput{
				{Text: fmt.Sprintf("GRP-%02d", g), RowSpan: 2},
				{Text: fmt.Sprintf("GRP-%02d-A detailed description filling budget", g)},
			},
			[]tableutil.CellInput{
				{Text: fmt.Sprintf("GRP-%02d-B detailed description filling budget", g)},
			},
		)
		headerFlags = append(headerFlags, false, false)
	}
	td := tableutil.BuildTableData(rows, headerFlags, "")

	out, err := component.Invoke(context.Background(), nil, map[string]any{
		"name":          "spanned.docx",
		"file_type":     "docx",
		"output_format": "json",
		"json": []map[string]any{
			{"text": "ABOVE_SENTENCE_MARKER.", "doc_type_kwd": "text"},
			{"table": td, "doc_type_kwd": "table"},
			{"text": "BELOW_SENTENCE_MARKER.", "doc_type_kwd": "text"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	var tableChunks []string
	for _, ck := range outputChunks(t, out) {
		if ck["doc_type_kwd"] == "table" {
			text, _ := ck["text"].(string)
			tableChunks = append(tableChunks, text)
		}
	}
	if len(tableChunks) < 3 {
		t.Fatalf("tableChunks = %d, want >= 3", len(tableChunks))
	}

	// Verify ContextAbove / ContextBelow placement.
	if !strings.Contains(tableChunks[0], "ABOVE_SENTENCE_MARKER") {
		t.Fatalf("first table chunk missing ContextAbove: %q", tableChunks[0])
	}
	if strings.Contains(tableChunks[0], "BELOW_SENTENCE_MARKER") {
		t.Fatalf("first table chunk should not carry ContextBelow: %q", tableChunks[0])
	}
	last := len(tableChunks) - 1
	if !strings.Contains(tableChunks[last], "BELOW_SENTENCE_MARKER") {
		t.Fatalf("last table chunk missing ContextBelow: %q", tableChunks[last])
	}
	if strings.Contains(tableChunks[last], "ABOVE_SENTENCE_MARKER") {
		t.Fatalf("last table chunk should not carry ContextAbove: %q", tableChunks[last])
	}
	for i := 1; i < last; i++ {
		if strings.Contains(tableChunks[i], "ABOVE_SENTENCE_MARKER") || strings.Contains(tableChunks[i], "BELOW_SENTENCE_MARKER") {
			t.Fatalf("middle table chunk[%d] duplicated surrounding context: %q", i, tableChunks[i])
		}
	}

	// Verify no rowspan group was split across chunks.
	for g := 0; g < 12; g++ {
		a := fmt.Sprintf("GRP-%02d-A", g)
		b := fmt.Sprintf("GRP-%02d-B", g)
		foundTogether := false
		for _, tc := range tableChunks {
			hasA := strings.Contains(tc, a)
			hasB := strings.Contains(tc, b)
			if hasA != hasB {
				t.Fatalf("rowspan group %02d was split across chunks", g)
			}
			if hasA && hasB {
				foundTogether = true
			}
		}
		if !foundTogether {
			t.Fatalf("rowspan group %02d missing from output", g)
		}
	}
}

// TestGeneralChunkerStructuredTableEdgeCases covers small tables staying whole,
// chunk_token_size=0 disabling splitting, and single-row-over-budget tables
// emitting one complete row per chunk with repeated headers.
func TestGeneralChunkerStructuredTableEdgeCases(t *testing.T) {
	t.Run("small_table_stays_whole", func(t *testing.T) {
		component, err := NewGeneralChunker(map[string]any{"chunk_token_size": 512})
		if err != nil {
			t.Fatal(err)
		}
		td := buildStructuredDocumentTable(3, func(row int) string {
			return fmt.Sprintf("short-%d", row)
		})
		out, err := component.Invoke(context.Background(), nil, map[string]any{
			"name":          "small.docx",
			"file_type":     "docx",
			"output_format": "json",
			"json":          []map[string]any{{"table": td, "doc_type_kwd": "table"}},
		})
		if err != nil {
			t.Fatal(err)
		}
		if chunks := outputChunks(t, out); len(chunks) != 1 {
			t.Fatalf("chunks = %d, want 1 for small table", len(chunks))
		}
	})

	t.Run("zero_budget_disables_splitting", func(t *testing.T) {
		component, err := NewGeneralChunker(map[string]any{"chunk_token_size": 0})
		if err != nil {
			t.Fatal(err)
		}
		td := buildStructuredDocumentTable(20, func(row int) string {
			return fmt.Sprintf("row %d content", row)
		})
		out, err := component.Invoke(context.Background(), nil, map[string]any{
			"name":          "zero.docx",
			"file_type":     "docx",
			"output_format": "json",
			"json":          []map[string]any{{"table": td, "doc_type_kwd": "table"}},
		})
		if err != nil {
			t.Fatal(err)
		}
		if chunks := outputChunks(t, out); len(chunks) != 1 {
			t.Fatalf("chunks = %d, want 1 when chunk_token_size=0", len(chunks))
		}
	})

	t.Run("over_budget_single_rows_emit_one_row_per_chunk", func(t *testing.T) {
		component, err := NewGeneralChunker(map[string]any{"chunk_token_size": 128})
		if err != nil {
			t.Fatal(err)
		}
		longText := strings.Repeat("alpha beta gamma delta epsilon ", 30)
		td := buildStructuredDocumentTable(10, func(row int) string {
			return fmt.Sprintf("LONG-%02d %s", row, longText)
		})
		out, err := component.Invoke(context.Background(), nil, map[string]any{
			"name":          "longrows.docx",
			"file_type":     "docx",
			"output_format": "json",
			"json":          []map[string]any{{"table": td, "doc_type_kwd": "table"}},
		})
		if err != nil {
			t.Fatal(err)
		}
		chunks := outputChunks(t, out)
		if len(chunks) != 10 {
			t.Fatalf("chunks = %d, want 10 (one complete over-budget row per chunk)", len(chunks))
		}
		for i, ck := range chunks {
			text, _ := ck["text"].(string)
			if !strings.Contains(text, "<th>Item</th>") {
				t.Fatalf("chunk[%d] missing repeated header", i)
			}
			marker := fmt.Sprintf("LONG-%02d", i)
			if !strings.Contains(text, marker) {
				t.Fatalf("chunk[%d] missing expected row %q", i, marker)
			}
		}
	})

	t.Run("staggered_rowspan_groups_stay_together", func(t *testing.T) {
		component, err := NewGeneralChunker(map[string]any{"chunk_token_size": 40})
		if err != nil {
			t.Fatal(err)
		}
		// Data row 0 spans rows 0..1 in col 0, and data row 1 spans rows 1..2
		// in col 1 (staggered chain), followed by an independent data row 3.
		// Row 0 alone exceeds the 40-token budget so a cut is requested at 1;
		// safeCut must advance past both overlapping spans to cut at 3.
		pad := strings.Repeat("word ", 40)
		rows := [][]tableutil.CellInput{
			{{Text: "ColA"}, {Text: "ColB"}, {Text: "ColC"}},
			{{Text: "SPAN-A", RowSpan: 2}, {Text: "ROW-0-B"}, {Text: "ROW-0-C " + pad}},
			{{Text: "SPAN-B", RowSpan: 2}, {Text: "ROW-1-C"}},
			{{Text: "ROW-2-A"}, {Text: "ROW-2-C"}},
			{{Text: "ROW-3-A"}, {Text: "ROW-3-B"}, {Text: "ROW-3-C"}},
		}
		headerFlags := []bool{true, false, false, false, false}
		td := tableutil.BuildTableData(rows, headerFlags, "")

		out, err := component.Invoke(context.Background(), nil, map[string]any{
			"name":          "staggered.docx",
			"file_type":     "docx",
			"output_format": "json",
			"json":          []map[string]any{{"table": td, "doc_type_kwd": "table"}},
		})
		if err != nil {
			t.Fatal(err)
		}
		chunks := outputChunks(t, out)
		if len(chunks) != 2 {
			t.Fatalf("chunks = %d, want 2 (staggered rows 0..2 together, row 3 in second part)", len(chunks))
		}
		first, _ := chunks[0]["text"].(string)
		second, _ := chunks[1]["text"].(string)
		for _, want := range []string{"SPAN-A", "SPAN-B", "ROW-0-B", "ROW-1-C", "ROW-2-A", "ROW-2-C"} {
			if !strings.Contains(first, want) {
				t.Fatalf("first chunk missing staggered-group cell %q: %q", want, first)
			}
		}
		if strings.Contains(first, "ROW-3-A") {
			t.Fatalf("first chunk unexpectedly absorbed row 3: %q", first)
		}
		for _, want := range []string{"<th>ColA</th>", "ROW-3-A", "ROW-3-B", "ROW-3-C"} {
			if !strings.Contains(second, want) {
				t.Fatalf("second chunk missing %q: %q", want, second)
			}
		}
	})

	t.Run("split_parts_clear_upstream_id_while_whole_table_keeps_it", func(t *testing.T) {
		component, err := NewGeneralChunker(map[string]any{"chunk_token_size": 128})
		if err != nil {
			t.Fatal(err)
		}

		smallTD := buildStructuredDocumentTable(2, func(row int) string {
			return fmt.Sprintf("short-%d", row)
		})
		smallOut, err := component.Invoke(context.Background(), nil, map[string]any{
			"name":          "small-id.docx",
			"file_type":     "docx",
			"output_format": "json",
			"chunks": []map[string]any{{
				"id":           "table-origin",
				"table":        smallTD,
				"doc_type_kwd": "table",
			}},
		})
		if err != nil {
			t.Fatal(err)
		}
		smallChunks := outputChunks(t, smallOut)
		if len(smallChunks) != 1 || smallChunks[0]["id"] != "table-origin" {
			t.Fatalf("whole table should preserve upstream id, got %+v", smallChunks)
		}

		largeTD := buildStructuredDocumentTable(30, func(row int) string {
			return fmt.Sprintf("entry %02d with enough text to exceed the 128 token budget", row)
		})
		largeOut, err := component.Invoke(context.Background(), nil, map[string]any{
			"name":          "large-id.docx",
			"file_type":     "docx",
			"output_format": "json",
			"chunks": []map[string]any{{
				"id":           "table-origin",
				"table":        largeTD,
				"doc_type_kwd": "table",
			}},
		})
		if err != nil {
			t.Fatal(err)
		}
		largeChunks := outputChunks(t, largeOut)
		if len(largeChunks) < 2 {
			t.Fatalf("chunks = %d, want >= 2", len(largeChunks))
		}
		for i, ck := range largeChunks {
			if got, _ := ck["id"].(string); got != "" {
				t.Fatalf("split chunk[%d] retained stale upstream id %q", i, got)
			}
		}
	})
}

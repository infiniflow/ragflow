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
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"ragflow/internal/entity"
)

func TestPDFParser_ParseWithResult_OpenDataLoaderJSONIntegration(t *testing.T) {
	withSSRFBypass(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/file_parse" {
			http.NotFound(w, r)
			return
		}
		if got, want := r.Header.Get("Authorization"), "Bearer odl-secret"; got != want {
			t.Errorf("Authorization = %q, want %q", got, want)
			return
		}
		reader, err := r.MultipartReader()
		if err != nil {
			t.Errorf("MultipartReader: %v", err)
			return
		}
		seenHybrid := false
		seenSanitize := false
		for {
			part, err := reader.NextPart()
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Errorf("NextPart: %v", err)
				return
			}
			switch part.FormName() {
			case "file":
				body, _ := io.ReadAll(part)
				if !strings.HasPrefix(string(body), "%PDF") {
					t.Errorf("uploaded file = %q, want PDF bytes", string(body))
					return
				}
			case "hybrid":
				body, _ := io.ReadAll(part)
				seenHybrid = string(body) == "docling-fast"
			case "sanitize":
				body, _ := io.ReadAll(part)
				seenSanitize = string(body) == "true"
			}
		}
		if !seenHybrid || !seenSanitize {
			t.Errorf("multipart fields missing: hybrid=%v sanitize=%v", seenHybrid, seenSanitize)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"json_doc":{"type":"title","content":"ODL Title","children":[{"type":"paragraph","content":"ODL Body"},{"type":"table","html":"<table><tr><td>a</td></tr></table>"}]}}`))
	}))
	defer server.Close()

	sanitize := true
	pdf := NewPDFParser()
	pdf.ConfigureFromSetup(map[string]any{
		"parse_method":             "OpenDataLoader",
		"opendataloader_apiserver": server.URL,
		"opendataloader_api_key":   "odl-secret",
		"hybrid":                   "docling-fast",
		"sanitize":                 sanitize,
	})

	ctx := t.Context()
	res := pdf.ParseWithResult(ctx, "sample.pdf", []byte("%PDF-1.4\nmock"))
	if res.Err != nil {
		t.Fatalf("ParseWithResult: %v", res.Err)
	}
	if got, want := res.Produced(), true; got != want {
		t.Fatalf("produced = %t, want %t", got, want)
	}
	if len(res.JSON) < 2 {
		t.Fatalf("JSON len = %d, want >=2", len(res.JSON))
	}
}

// The /file_parse path must turn OpenDataLoader's nested table into a table
// chunk, not a pile of paragraph chunks. This drives the real adapter entry so
// the test covers response decoding as well as the table conversion.
func TestPDFParser_ParseWithResult_OpenDataLoaderNestedTable(t *testing.T) {
	withSSRFBypass(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/file_parse" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"json_doc":{"type":"document","number of pages":1,"kids":[
			{"type":"table","page number":1,"bounding box":[56,500,540,700],
			 "rows":[
			  {"type":"table row","row number":1,"cells":[
			    {"type":"table cell","row number":1,"column number":1,
			     "kids":[{"type":"paragraph","content":"Name"}]},
			    {"type":"table cell","row number":1,"column number":2,
			     "kids":[{"type":"paragraph","content":"Value"}]}]},
			  {"type":"table row","row number":2,"cells":[
			    {"type":"table cell","row number":2,"column number":1,
			     "kids":[{"type":"paragraph","content":"timeout"}]},
			    {"type":"table cell","row number":2,"column number":2,
			     "kids":[{"type":"paragraph","content":"30"}]}]}]}]}}`))
	}))
	defer server.Close()

	pdf := NewPDFParser()
	pdf.ConfigureFromSetup(map[string]any{
		"parse_method":             "OpenDataLoader",
		"opendataloader_apiserver": server.URL,
	})
	res := pdf.ParseWithResult(t.Context(), "sample.pdf", []byte("%PDF-1.4\nmock"))
	if res.Err != nil {
		t.Fatalf("ParseWithResult: %v", res.Err)
	}
	items := ItemsToMaps(res.JSON)
	if len(items) != 1 {
		t.Fatalf("JSON len = %d, want 1 table item (cell text leaked as loose paragraphs): %#v", len(items), items)
	}
	if items[0]["doc_type_kwd"] != "table" {
		t.Fatalf("doc_type_kwd = %v, want table", items[0]["doc_type_kwd"])
	}
	td, ok := items[0]["table"].(*entity.TableData)
	if !ok || td == nil {
		t.Fatalf("table field missing: %#v", items[0])
	}
	want := [][]string{{"Name", "Value"}, {"timeout", "30"}}
	if got := td.CellTexts(); !reflect.DeepEqual(got, want) {
		t.Fatalf("table rows = %#v, want %#v", got, want)
	}
}

func TestPDFParser_ParseWithResult_OpenDataLoaderMarkdownFallbackToJSON(t *testing.T) {
	withSSRFBypass(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/file_parse" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"json_doc":null,"md_text":"# ODL Title\n\nODL Body\n"}`))
	}))
	defer server.Close()

	pdf := NewPDFParser()
	pdf.ConfigureFromSetup(map[string]any{
		"parse_method":             "OpenDataLoader",
		"opendataloader_apiserver": server.URL,
	})
	ctx := t.Context()
	res := pdf.ParseWithResult(ctx, "sample.pdf", []byte("%PDF-1.4\nmock"))
	if res.Err != nil {
		t.Fatalf("ParseWithResult: %v", res.Err)
	}
	var text strings.Builder
	for _, item := range ItemsToMaps(res.JSON) {
		value, _ := item["text"].(string)
		text.WriteString(value)
		text.WriteString("\n")
	}
	if !strings.Contains(text.String(), "ODL Title") {
		t.Fatalf("JSON text = %q, want ODL Title", text.String())
	}
}

func TestPDFParser_ParseWithResult_OpenDataLoaderRequiresAPIServer(t *testing.T) {
	pdf := NewPDFParser()
	pdf.ConfigureFromSetup(map[string]any{"parse_method": "OpenDataLoader"})
	ctx := t.Context()
	res := pdf.ParseWithResult(ctx, "sample.pdf", []byte("%PDF-1.4\nmock"))
	if res.Err == nil || !strings.Contains(res.Err.Error(), "opendataloader_apiserver") {
		t.Fatalf("error = %v, want opendataloader_apiserver context", res.Err)
	}
}

// opendataloader_timeout is the only bound a synchronous OpenDataLoader parse
// gets, so a stalled server has to be cut off at the configured value instead
// of at the transport's 20-minute header timeout.
func TestPDFParser_ParseWithResult_OpenDataLoaderAppliesConfiguredTimeout(t *testing.T) {
	withSSRFBypass(t)
	server := openDataLoaderStallServer(t, 3*time.Second)
	defer server.Close()

	pdf := NewPDFParser()
	pdf.ConfigureFromSetup(map[string]any{
		"parse_method":             "OpenDataLoader",
		"opendataloader_apiserver": server.URL,
		"opendataloader_timeout":   1,
	})

	start := time.Now()
	res := pdf.ParseWithResult(t.Context(), "sample.pdf", []byte("%PDF-1.4\nmock"))
	elapsed := time.Since(start)
	if !errors.Is(res.Err, context.DeadlineExceeded) {
		t.Fatalf("error = %v, want context.DeadlineExceeded", res.Err)
	}
	// The configured value is in seconds: neither firing early (milliseconds)
	// nor never firing (the setting ignored) is a pass.
	if elapsed < 900*time.Millisecond || elapsed >= 2500*time.Millisecond {
		t.Fatalf("elapsed = %s, want the request cut off at the configured 1s", elapsed)
	}
}

// A pipeline cancellation must reach the in-flight request even when the
// parser carries no configured timeout.
func TestPDFParser_ParseWithResult_OpenDataLoaderAbortsOnCancelledContext(t *testing.T) {
	withSSRFBypass(t)
	server := openDataLoaderStallServer(t, 3*time.Second)
	defer server.Close()

	pdf := NewPDFParser()
	pdf.ConfigureFromSetup(map[string]any{
		"parse_method":             "OpenDataLoader",
		"opendataloader_apiserver": server.URL,
	})
	pdf.OpenDataLoaderTimeout = 0

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	res := pdf.ParseWithResult(ctx, "sample.pdf", []byte("%PDF-1.4\nmock"))
	if !errors.Is(res.Err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", res.Err)
	}
}

// openDataLoaderStallServer answers /file_parse only after stall has passed,
// which stands in for an OpenDataLoader server that is still parsing.
func openDataLoaderStallServer(t *testing.T, stall time.Duration) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/file_parse" {
			http.NotFound(w, r)
			return
		}
		select {
		case <-time.After(stall):
			_, _ = w.Write([]byte(`{"json_doc":null,"md_text":"late"}`))
		case <-r.Context().Done():
		}
	}))
}

func TestOpenDataLoaderItems_TableCellsFallback(t *testing.T) {
	root := map[string]any{
		"type": "table",
		"cells": []any{
			map[string]any{"row": 0, "content": "a"},
			map[string]any{"row": 0, "content": "b"},
		},
	}
	items, _ := openDataLoaderItemsWithGeometry(root, nil)
	if len(items) != 1 {
		t.Fatalf("items len = %d, want 1", len(items))
	}
	td, ok := items[0]["table"].(*entity.TableData)
	if !ok || td == nil {
		t.Fatalf("table field missing: %#v", items[0])
	}
	if items[0]["text"] != nil {
		t.Fatalf("table item must not carry legacy HTML text: %#v", items[0])
	}
	rows := td.CellTexts()
	if len(rows) != 1 || len(rows[0]) != 2 || rows[0][0] != "a" || rows[0][1] != "b" {
		t.Fatalf("table rows = %#v, want [[a b]]", rows)
	}
	if td.HeaderRows != 1 {
		t.Fatalf("HeaderRows = %d, want 1", td.HeaderRows)
	}
}

// OpenDataLoader emits tables as nested rows -> cells -> kids paragraphs, not
// as the flat cells list the adapter used to read. The table must stay one
// table item with its cell text, and the cell paragraphs must not leak into
// the document as loose text.
func TestOpenDataLoaderItems_NestedTableRows(t *testing.T) {
	root := map[string]any{
		"type":              "table",
		"page number":       1,
		"number of rows":    2,
		"number of columns": 2,
		"rows": []any{
			map[string]any{
				"type": "table row", "row number": 1,
				"cells": []any{
					map[string]any{
						"type": "table cell", "row number": 1, "column number": 1,
						"row span": 1, "column span": 1,
						"kids": []any{map[string]any{"type": "paragraph", "content": "Name"}},
					},
					map[string]any{
						"type": "table cell", "row number": 1, "column number": 2,
						"row span": 1, "column span": 1,
						"kids": []any{map[string]any{"type": "paragraph", "content": "Value"}},
					},
				},
			},
			map[string]any{
				"type": "table row", "row number": 2,
				"cells": []any{
					map[string]any{
						"type": "table cell", "row number": 2, "column number": 1,
						"kids": []any{map[string]any{"type": "paragraph", "content": "timeout"}},
					},
					map[string]any{
						"type": "table cell", "row number": 2, "column number": 2,
						"kids": []any{map[string]any{"type": "paragraph", "content": "30"}},
					},
				},
			},
		},
	}
	items, _ := openDataLoaderItemsWithGeometry(root, nil)
	if len(items) != 1 {
		t.Fatalf("items len = %d, want 1 (cell text leaked as loose paragraphs): %#v", len(items), items)
	}
	if items[0]["doc_type_kwd"] != "table" {
		t.Fatalf("doc_type_kwd = %v, want table", items[0]["doc_type_kwd"])
	}
	td, ok := items[0]["table"].(*entity.TableData)
	if !ok || td == nil {
		t.Fatalf("table field missing: %#v", items[0])
	}
	want := [][]string{{"Name", "Value"}, {"timeout", "30"}}
	if got := td.CellTexts(); !reflect.DeepEqual(got, want) {
		t.Fatalf("table rows = %#v, want %#v", got, want)
	}
}

// A nested table's row/column numbers and spans must survive the conversion.
func TestOpenDataLoaderItems_NestedTableSpans(t *testing.T) {
	root := map[string]any{
		"type": "table",
		"rows": []any{
			map[string]any{
				"type": "table row", "row number": 1,
				"cells": []any{
					map[string]any{
						"type": "table cell", "row number": 1, "column number": 1,
						"row span": 2, "column span": 1,
						"kids": []any{map[string]any{"type": "paragraph", "content": "Group"}},
					},
					map[string]any{
						"type": "table cell", "row number": 1, "column number": 2,
						"row span": 1, "column span": 2,
						"kids": []any{map[string]any{"type": "paragraph", "content": "Header"}},
					},
				},
			},
			map[string]any{
				"type": "table row", "row number": 2,
				"cells": []any{
					map[string]any{
						"type": "table cell", "row number": 2, "column number": 2,
						"kids": []any{map[string]any{"type": "paragraph", "content": "x"}},
					},
					map[string]any{
						"type": "table cell", "row number": 2, "column number": 3,
						"kids": []any{map[string]any{"type": "paragraph", "content": "y"}},
					},
				},
			},
		},
	}
	items, _ := openDataLoaderItemsWithGeometry(root, nil)
	if len(items) != 1 {
		t.Fatalf("items len = %d, want 1: %#v", len(items), items)
	}
	td, ok := items[0]["table"].(*entity.TableData)
	if !ok || td == nil {
		t.Fatalf("table field missing: %#v", items[0])
	}
	if len(td.Grid) != 2 || len(td.Grid[0]) != 3 {
		t.Fatalf("grid = %#v, want 2x3", td.Grid)
	}
	if td.Grid[0][0].RowSpan != 2 {
		t.Fatalf("Group RowSpan = %d, want 2", td.Grid[0][0].RowSpan)
	}
	if td.Grid[0][1].ColSpan != 2 {
		t.Fatalf("Header ColSpan = %d, want 2", td.Grid[0][1].ColSpan)
	}
	if !td.Grid[1][0].Covered {
		t.Fatalf("Group continuation = %#v, want Covered", td.Grid[1][0])
	}
	want := [][]string{{"Group", "Header"}, {"x", "y"}}
	if got := td.CellTexts(); !reflect.DeepEqual(got, want) {
		t.Fatalf("table rows = %#v, want %#v", got, want)
	}
}

// A table that already carries markup still owns its nested rows: descending
// into them would emit every cell a second time as loose text.
func TestOpenDataLoaderItems_NestedRowsNotWalkedWithHTML(t *testing.T) {
	root := map[string]any{
		"type": "table",
		"html": "<table><tr><td>markup</td></tr></table>",
		"rows": []any{
			map[string]any{
				"type": "table row", "row number": 1,
				"cells": []any{
					map[string]any{
						"type": "table cell", "row number": 1, "column number": 1,
						"kids": []any{map[string]any{"type": "paragraph", "content": "nested"}},
					},
				},
			},
		},
	}
	items, _ := openDataLoaderItemsWithGeometry(root, nil)
	if len(items) != 1 {
		t.Fatalf("items len = %d, want 1 (nested rows leaked): %#v", len(items), items)
	}
	td, ok := items[0]["table"].(*entity.TableData)
	if !ok || td == nil {
		t.Fatalf("table field missing: %#v", items[0])
	}
	want := [][]string{{"markup"}}
	if got := td.CellTexts(); !reflect.DeepEqual(got, want) {
		t.Fatalf("table rows = %#v, want %#v", got, want)
	}
}

func TestOpenDataLoaderItems_TableCellsFallbackSparseRows(t *testing.T) {
	root := map[string]any{
		"type": "table",
		"cells": []any{
			map[string]any{"row": 0, "content": "a"},
			map[string]any{"row": 5, "content": "z"},
		},
	}
	items, _ := openDataLoaderItemsWithGeometry(root, nil)
	if len(items) != 1 {
		t.Fatalf("items len = %d, want 1", len(items))
	}
	if got, _ := json.Marshal(items[0]); !strings.Contains(string(got), "z") {
		t.Fatalf("item = %s, want sparse row text", string(got))
	}
}

// A table that carries markup is built from it alone; its cells are not read.
// A cells-only table is read by the rows that exist, so one far-off row index
// does not become a scan of that length. Both cases would otherwise hold an
// ingestion worker for as long as the scan takes.
func TestOpenDataLoaderItems_FarOffCellRowIsNotScanned(t *testing.T) {
	farOff := []any{
		map[string]any{"row": 0.0, "content": "from cells"},
		map[string]any{"row": 1e12, "content": "far"},
	}
	done := make(chan []map[string]any, 2)
	go func() {
		items, _ := openDataLoaderItemsWithGeometry(map[string]any{"type": "table", "html": "<table><tr><td>from markup</td></tr></table>", "cells": farOff}, nil)
		done <- items
		items, _ = openDataLoaderItemsWithGeometry(map[string]any{"type": "table", "cells": farOff}, nil)
		done <- items
	}()
	for _, want := range [][][]string{{{"from markup"}}, {{"from cells"}, {"far"}}} {
		select {
		case items := <-done:
			td, _ := items[0]["table"].(*entity.TableData)
			if len(items) != 1 || td == nil || !reflect.DeepEqual(td.CellTexts(), want) {
				t.Fatalf("items = %v, want table rows %v", items, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("the table was not built within 5s: the row index is being scanned")
		}
	}
}

func TestOpenDataLoaderNestedTableSlotBudget(t *testing.T) {
	row := func(cells ...any) any {
		return map[string]any{"cells": cells}
	}
	cell := func(col, colSpan, rowSpan int) any {
		return map[string]any{
			"column number": col, "column span": colSpan,
			"row span": rowSpan, "content": "value",
		}
	}
	for _, tc := range []struct {
		name         string
		rows         []any
		budget       int
		wantRejected bool
	}{
		{"at grid budget", []any{row(cell(1, 1, 1), cell(2, 1, 1)), row(cell(1, 1, 1))}, 4, false},
		{"grid budget", []any{row(cell(1, 1, 1), cell(2, 1, 1)), row(cell(1, 1, 1))}, 3, true},
		{"explicit column budget", []any{row(cell(3, 1, 1)), row(cell(1, 1, 1))}, 4, true},
		{"row budget", []any{row(), row(), row()}, 2, true},
		{"placement budget", []any{row(cell(2, 1, 3), cell(3, 1, 3)), row(cell(1, 3, 2)), row()}, 9, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			html, rejected := openDataLoaderNestedTableHTML(map[string]any{"rows": tc.rows}, tc.budget)
			if rejected != tc.wantRejected || (html == "") != tc.wantRejected {
				t.Fatalf("rejected = %v, markup = %q; want rejection = %v", rejected, html, tc.wantRejected)
			}
		})
	}
}

func TestOpenDataLoaderItems_NestedTableBudgetKeepsText(t *testing.T) {
	const literal = "<table><tr><td>Example</td></tr></table>"
	for _, tc := range []struct {
		name    string
		summary string
		first   string
		want    string
	}{
		{"distinct summary", "Quarterly figures", "Revenue", "Quarterly figures\nRevenue\n30"},
		{"summary repeats one cell", "Revenue", "Revenue", "Revenue\n30"},
		{"summary repeats all cells", "Revenue\n30", "Revenue", "Revenue\n30"},
		{"no summary", "", "Revenue", "Revenue\n30"},
		{"literal table markup", "", literal, literal + "\n30"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cell := func(col int, text string) any {
				return map[string]any{
					"type": "table cell", "column number": col,
					"kids": []any{map[string]any{"type": "paragraph", "content": text}},
				}
			}
			table := map[string]any{
				"type": "table", "content": tc.summary,
				"rows": []any{map[string]any{"type": "table row", "cells": []any{cell(1, tc.first), cell(2, "30")}}},
			}
			items, warnings := openDataLoaderItemsWithTableBudget(table, nil, 1)
			if len(items) != 1 || items[0]["text"] != tc.want || items[0]["doc_type_kwd"] != "text" || items[0]["table"] != nil {
				t.Fatalf("items = %#v, want one plain-text item with %q", items, tc.want)
			}
			result := NewPDFParser().NormalizeResult(t.Context(), "sample.pdf", pdfItemsToResult("sample.pdf", items, 1))
			if len(result.JSON) != 1 {
				t.Fatalf("normalized items = %#v, want one text item", result.JSON)
			}
			item := result.JSON[0].ToMap()
			if item["text"] != tc.want || item["doc_type_kwd"] != "text" || item["table"] != nil {
				t.Fatalf("normalized item = %#v, want plain text %q", item, tc.want)
			}
			if len(warnings) != 1 || !strings.Contains(warnings[0], "rendering budget") {
				t.Fatalf("warnings = %v, want a budget warning", warnings)
			}
		})
	}
}

func TestOpenDataLoaderItems_NestedTableKeepsDistinctCaption(t *testing.T) {
	cell := func(column int, text string) any {
		return map[string]any{
			"type": "table cell", "column number": column,
			"kids": []any{map[string]any{"type": "paragraph", "content": text}},
		}
	}
	for _, tc := range []struct {
		summary, caption string
	}{
		{"Quarterly figures", "Quarterly figures"},
		{"Revenue", ""},
		{"Revenue\n30", ""},
	} {
		t.Run(tc.summary, func(t *testing.T) {
			root := map[string]any{
				"type": "table", "content": tc.summary,
				"rows": []any{map[string]any{"cells": []any{cell(1, "Revenue"), cell(2, "30")}}},
			}
			items, warnings := openDataLoaderItemsWithGeometry(root, nil)
			if len(items) != 1 || len(warnings) != 0 {
				t.Fatalf("got %d items and warnings %v, want one table without warnings", len(items), warnings)
			}
			td, ok := items[0]["table"].(*entity.TableData)
			if !ok || td.Caption != tc.caption {
				t.Fatalf("table = %#v, want caption %q", td, tc.caption)
			}
			if got := td.CellTexts(); !reflect.DeepEqual(got, [][]string{{"Revenue", "30"}}) {
				t.Fatalf("cell texts = %#v", got)
			}
		})
	}
}

func TestOpenDataLoaderItems_NestedTableKeepsFigureAndRegion(t *testing.T) {
	root := map[string]any{
		"type": "table",
		"rows": []any{map[string]any{"cells": []any{map[string]any{
			"type": "table cell", "kids": []any{
				map[string]any{"type": "paragraph", "content": "Cell text"},
				map[string]any{
					"type": "figure", "page number": 1,
					"bounding box": []any{10, 20, 30, 40},
				},
			},
		}}}},
	}
	for _, budget := range []int{openDataLoaderTableSlotBudget, 0} {
		items, _ := openDataLoaderItemsWithTableBudget(root, map[int][2]float64{0: {100, 100}}, budget)
		if len(items) != 2 || items[1]["doc_type_kwd"] != "image" {
			t.Fatalf("budget %d: items = %#v, want a table or text fallback followed by a figure", budget, items)
		}
		want := [][]any{{1, float64(10), float64(30), float64(60), float64(80)}}
		if got := items[1]["positions"]; !reflect.DeepEqual(got, want) {
			t.Fatalf("figure positions = %#v, want %#v", got, want)
		}
	}
}

func TestOpenDataLoaderItems_NestedTableUsesLogicalRows(t *testing.T) {
	root := map[string]any{
		"type": "table",
		"rows": []any{
			map[string]any{"row number": 1, "cells": []any{map[string]any{
				"column number": 1, "row span": 2, "content": "Merged",
			}}},
			map[string]any{"row_number": 3, "cells": []any{map[string]any{
				"column_number": 1, "content": "Third row",
			}}},
		},
	}
	items, warnings := openDataLoaderItemsWithTableBudget(root, nil, 3)
	if len(items) != 1 || len(warnings) != 0 {
		t.Fatalf("items = %#v, warnings = %v", items, warnings)
	}
	td, ok := items[0]["table"].(*entity.TableData)
	if !ok || len(td.Grid) != 3 || len(td.Grid[2]) != 1 || td.Grid[2][0].Text != "Third row" || !td.Grid[1][0].Covered {
		t.Fatalf("table = %#v, want the continued span at row 2 and the next cell in row 3, column 1", td)
	}
	if markup, over := openDataLoaderNestedTableHTML(root, 2); markup != "" || !over {
		t.Fatalf("short budget: markup = %q, over budget = %t", markup, over)
	}
}

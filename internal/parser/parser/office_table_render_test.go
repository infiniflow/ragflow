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
	"html"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"ragflow/internal/entity"
	"ragflow/internal/parser/tableutil"

	"github.com/xuri/excelize/v2"
)

func TestXLSXParserEmitsSegmentedHTMLTable(t *testing.T) {
	data := newTestXLSX(t, func(f *excelize.File) {
		mustSetCell(t, f, "Sheet1", "A1", "ID")
		mustSetCell(t, f, "Sheet1", "B1", "Status")
		mustSetCell(t, f, "Sheet1", "A2", "A-100")
		mustSetCell(t, f, "Sheet1", "B2", "paid")
		mustSetCell(t, f, "Sheet1", "A3", "A-101")
		mustSetCell(t, f, "Sheet1", "B3", "pending")
	})
	p, _ := NewXLSXParser("")
	res := p.ParseWithResult(t.Context(), "orders.xlsx", data)
	if res.Err != nil {
		t.Fatalf("ParseWithResult: %v", res.Err)
	}
	if len(res.JSON) != 1 {
		t.Fatalf("items = %d, want one segmented HTML table item", len(res.JSON))
	}
	item := res.JSON[0].ToMap()
	if item["doc_type_kwd"] != "table" {
		t.Fatalf("item doc_type_kwd = %v, want table", item["doc_type_kwd"])
	}
	wantText := "<table><caption>Sheet1</caption>\n" +
		"<tr><th>ID</th><th>Status</th></tr>\n" +
		"<tr><td>A-100</td><td>paid</td></tr>\n" +
		"<tr><td>A-101</td><td>pending</td></tr>\n" +
		"</table>\n"
	rendered := tableItemHTML(t, item)
	if rendered != wantText {
		t.Fatalf("table HTML = %q, want %q", rendered, wantText)
	}
	if item["sheet"] != "Sheet1" || item["sheet_index"] != 1 {
		t.Fatalf("sheet metadata = %#v", item)
	}
	positions := item["positions"].([][]float64)
	if len(positions) != 3 {
		t.Fatalf("len(positions) = %d, want one tuple per <tr>", len(positions))
	}
	if got := positions[1]; !reflect.DeepEqual(got, []float64{1, 2, 2, 1, 2}) {
		t.Fatalf("row 2 tuple = %v, want [1 2 2 1 2]", got)
	}
	if got := positions[2]; !reflect.DeepEqual(got, []float64{1, 3, 3, 1, 2}) {
		t.Fatalf("row 3 tuple = %v, want [1 3 3 1 2]", got)
	}
}

func TestXLSXParserDoesNotPrechunkRows(t *testing.T) {
	const dataRows = 257
	data := newTestXLSX(t, func(f *excelize.File) {
		mustSetCell(t, f, "Sheet1", "A1", "Value")
		for row := 2; row <= dataRows+1; row++ {
			mustSetCell(t, f, "Sheet1", cellAxis(row, 1), row)
		}
	})
	p, _ := NewXLSXParser("")
	res := p.ParseWithResult(t.Context(), "rows.xlsx", data)
	if res.Err != nil {
		t.Fatalf("ParseWithResult: %v", res.Err)
	}
	if len(res.JSON) != 1 {
		t.Fatalf("items = %d, want one HTML table item (parser must not pre-split rows)", len(res.JSON))
	}
	positions := res.JSON[0].ToMap()["positions"].([][]float64)
	if len(positions) != dataRows+1 {
		t.Fatalf("len(positions) = %d, want one tuple per <tr> (header plus %d rows)", len(positions), dataRows)
	}
	last := positions[len(positions)-1]
	if last[1] != float64(dataRows+1) || last[2] != float64(dataRows+1) {
		t.Fatalf("last tuple = %v, want source row %d", last, dataRows+1)
	}
	text := tableItemHTML(t, res.JSON[0].ToMap())
	if !strings.Contains(text, "<td>258</td>") {
		t.Fatalf("last data row missing from markup:\n%s", text)
	}
}

func TestXLSXParserPreservesSheetOrderAndIdentity(t *testing.T) {
	data := newTestXLSX(t, func(f *excelize.File) {
		mustSetCell(t, f, "Sheet1", "A1", "First")
		mustSetCell(t, f, "Sheet1", "A2", "one")
		_, err := f.NewSheet("Orders")
		if err != nil {
			t.Fatalf("new sheet: %v", err)
		}
		mustSetCell(t, f, "Orders", "A1", "Second")
		mustSetCell(t, f, "Orders", "A2", "two")
	})
	p, _ := NewXLSXParser("")
	res := p.ParseWithResult(t.Context(), "multi.xlsx", data)
	if res.Err != nil {
		t.Fatalf("ParseWithResult: %v", res.Err)
	}
	if len(res.JSON) != 2 {
		t.Fatalf("items = %d, want one HTML table per sheet", len(res.JSON))
	}
	first, second := res.JSON[0].ToMap(), res.JSON[1].ToMap()
	if first["sheet"] != "Sheet1" || first["sheet_index"] != 1 {
		t.Fatalf("first sheet identity = %#v", first)
	}
	if second["sheet"] != "Orders" || second["sheet_index"] != 2 {
		t.Fatalf("second sheet identity = %#v", second)
	}
	// Table grouping collapses into sheet_index; table_id no longer exists
	// on HTML table items (segmentation is done by the parser itself).
	if _, ok := first["table_id"]; ok {
		t.Errorf("table_id must not be emitted on segmented table items")
	}
}

// TestXLSXParserEmitsHeaderOnlySegment: a sheet with no data rows still
// emits its header as the only searchable representation of the column
// schema — one segment whose markup holds the single <tr> of <th> cells.
func TestXLSXParserEmitsHeaderOnlySegment(t *testing.T) {
	data := newTestXLSX(t, func(f *excelize.File) {
		mustSetCell(t, f, "Sheet1", "A1", "Name")
		mustSetCell(t, f, "Sheet1", "B1", "Amount")
	})
	p, _ := NewXLSXParser("")
	res := p.ParseWithResult(t.Context(), "headers.xlsx", data)
	if res.Err != nil {
		t.Fatalf("ParseWithResult: %v", res.Err)
	}
	if len(res.JSON) != 1 {
		t.Fatalf("items = %d, want one header-only segment", len(res.JSON))
	}
	item := res.JSON[0].ToMap()
	wantText := "<table><caption>Sheet1</caption>\n" +
		"<tr><th>Name</th><th>Amount</th></tr>\n" +
		"</table>\n"
	if rendered := tableItemHTML(t, item); rendered != wantText {
		t.Fatalf("table HTML = %q, want %q", rendered, wantText)
	}
	positions, _ := item["positions"].([][]float64)
	if len(positions) != 1 || !reflect.DeepEqual(positions[0], []float64{1, 1, 1, 1, 2}) {
		t.Fatalf("positions = %v, want the header tuple only", positions)
	}
}

// TestBuildSheetItemsEscapesCellText: cell text carrying markup characters is
// escaped in the wire and reads back byte-identical from the markup, so
// user content can never become markup.
func TestBuildSheetItemsEscapesCellText(t *testing.T) {
	const tricky = `<b>bold</b> & "quoted" > 1`
	items := buildSheetItems([][]string{{"Name"}, {tricky}}, "Sheet1", 1, 1, nil, nil, nil)
	if len(items) != 1 {
		t.Fatalf("items = %d, want one segment", len(items))
	}
	text := tableItemHTML(t, items[0])
	if strings.Contains(text, "<b>") || !strings.Contains(text, "&lt;b&gt;") {
		t.Fatalf("cell text was not escaped: %q", text)
	}
	rows := markupRows(t, text)
	if len(rows) != 2 || rows[1][0] != tricky {
		t.Fatalf("round trip = %#v, want %q back", rows, tricky)
	}
}

// TestXLSXParserImageAnchorsSplitSegments pins the segmentation semantics: an
// image anchored between rows ends the current segment at its anchor, every
// segment repeats the header row, and a data row sharing the anchor's row is
// ordered by column — cells at or left of the anchor column stay in front of
// the image, cells to its right follow it.
func TestXLSXParserImageAnchorsSplitSegments(t *testing.T) {
	const pngBase64 = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+M8AAAMBAQDJ/pLvAAAAAElFTkSuQmCC"

	build := func(t *testing.T, fillRow4 func(*excelize.File)) []map[string]any {
		t.Helper()
		data := newTestXLSX(t, func(f *excelize.File) {
			mustSetCell(t, f, "Sheet1", "A1", "Name")
			mustSetCell(t, f, "Sheet1", "B1", "Value")
			// Every non-anchor row carries two columns so the header
			// detector never sees row 4 as the only wide row.
			for row, value := range map[int]string{2: "row2", 3: "row3", 5: "row5", 6: "row6"} {
				mustSetCell(t, f, "Sheet1", cellAxis(row, 1), value)
				mustSetCell(t, f, "Sheet1", cellAxis(row, 2), "x")
			}
			fillRow4(f)
			if err := f.AddPictureFromBytes("Sheet1", "A4", &excelize.Picture{
				Extension: ".png",
				File:      mustDecodeBase64(t, pngBase64),
				Format:    &excelize.GraphicOptions{AltText: "fig"},
			}); err != nil {
				t.Fatalf("AddPictureFromBytes: %v", err)
			}
		})
		p, _ := NewXLSXParser("")
		ctx, _ := officeMediaTestContext()
		res := p.ParseWithResult(ctx, "anchors.xlsx", data)
		if res.Err != nil {
			t.Fatalf("ParseWithResult: %v", res.Err)
		}
		return ItemsToMaps(res.JSON)
	}

	assertSegments := func(t *testing.T, items []map[string]any, wantFirst, wantSecond []string) {
		t.Helper()
		if len(items) != 3 {
			t.Fatalf("items = %d, want table, image, table", len(items))
		}
		if items[1]["doc_type_kwd"] != "image" || items[1]["row_start"] != 4 {
			t.Fatalf("image item = %#v", items[1])
		}
		requireOfficeMediaRef(t, items[1])
		for segIdx, want := range [][]string{wantFirst, wantSecond} {
			item := items[segIdx*2]
			text := tableItemHTML(t, item)
			rows := markupRows(t, text)
			if len(rows) != len(want)+1 {
				t.Fatalf("segment %d rows = %d, want header plus %d", segIdx, len(rows), len(want))
			}
			if rows[0][0] != "Name" {
				t.Errorf("segment %d lost the replicated header: %#v", segIdx, rows[0])
			}
			for i, value := range want {
				found := false
				for _, cell := range rows[i+1] {
					if cell == value {
						found = true
					}
				}
				if !found {
					t.Errorf("segment %d row %d = %#v, want %q in it", segIdx, i, rows[i+1], value)
				}
			}
			positions, _ := item["positions"].([][]float64)
			if len(positions) != len(rows) {
				t.Errorf("segment %d positions = %d, want one tuple per <tr> (%d)", segIdx, len(positions), len(rows))
			}
		}
	}

	t.Run("row at the anchor cell stays in front", func(t *testing.T) {
		items := build(t, func(f *excelize.File) {
			mustSetCell(t, f, "Sheet1", "A4", "row4")
			mustSetCell(t, f, "Sheet1", "B4", "x")
		})
		assertSegments(t, items, []string{"row2", "row3", "row4"}, []string{"row5", "row6"})
	})

	t.Run("row right of the anchor cell follows the image", func(t *testing.T) {
		items := build(t, func(f *excelize.File) { mustSetCell(t, f, "Sheet1", "B4", "row4") })
		assertSegments(t, items, []string{"row2", "row3"}, []string{"row4", "row5", "row6"})
	})
}

// TestXLSXParserImageAnchorDoesNotSplitMergedGroup asserts segmentation keeps
// a merge group inside one segment. An image anchor inside B2:B3 must move
// after the group, otherwise row 3 would be a Covered slot whose origin lives
// in the previous segment.
func TestXLSXParserImageAnchorDoesNotSplitMergedGroup(t *testing.T) {
	const pngBase64 = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+M8AAAMBAQDJ/pLvAAAAAElFTkSuQmCC"
	data := newTestXLSX(t, func(f *excelize.File) {
		mustSetCell(t, f, "Sheet1", "A1", "Name")
		mustSetCell(t, f, "Sheet1", "B1", "Value")
		mustSetCell(t, f, "Sheet1", "A2", "q2")
		mustSetCell(t, f, "Sheet1", "B2", "a2")
		mustMergeCell(t, f, "Sheet1", "B2", "B3")
		mustSetCell(t, f, "Sheet1", "A3", "q3")
		mustSetCell(t, f, "Sheet1", "A4", "q4")
		mustSetCell(t, f, "Sheet1", "B4", "a4")
		if err := f.AddPictureFromBytes("Sheet1", "A2", &excelize.Picture{
			Extension: ".png",
			File:      mustDecodeBase64(t, pngBase64),
			Format:    &excelize.GraphicOptions{AltText: "fig"},
		}); err != nil {
			t.Fatalf("AddPictureFromBytes: %v", err)
		}
	})
	p, _ := NewXLSXParser("")
	ctx, _ := officeMediaTestContext()
	res := p.ParseWithResult(ctx, "merge-anchor.xlsx", data)
	if res.Err != nil {
		t.Fatalf("ParseWithResult: %v", res.Err)
	}
	items := ItemsToMaps(res.JSON)
	if len(items) != 3 {
		t.Fatalf("items = %d, want table, image, table", len(items))
	}
	if items[1]["doc_type_kwd"] != "image" {
		t.Fatalf("middle item = %#v, want image", items[1])
	}
	requireOfficeMediaRef(t, items[1])
	first := items[0]["table"].(*entity.TableData)
	if len(first.Grid) != 3 {
		t.Fatalf("first segment rows = %d, want header + two merged rows", len(first.Grid))
	}
	if first.Grid[1][1].Text != "a2" || first.Grid[1][1].RowSpan != 2 {
		t.Fatalf("merge origin = %+v, want a2 rowspan 2", first.Grid[1][1])
	}
	if !first.Grid[2][1].Covered {
		t.Fatalf("merge slave = %+v, want Covered", first.Grid[2][1])
	}
	second := items[2]["table"].(*entity.TableData)
	if len(second.Grid) != 2 {
		t.Fatalf("second segment rows = %d, want header + row4", len(second.Grid))
	}
}

// TestXLSXParserImageAnchorAtLastMergedRow covers the boundary where the merge
// group ends on the last retained data row. The image cut must advance to
// len(rows) and stop without indexing past the slice.
func TestXLSXParserImageAnchorAtLastMergedRow(t *testing.T) {
	const pngBase64 = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+M8AAAMBAQDJ/pLvAAAAAElFTkSuQmCC"
	data := newTestXLSX(t, func(f *excelize.File) {
		mustSetCell(t, f, "Sheet1", "A1", "Name")
		mustSetCell(t, f, "Sheet1", "B1", "Value")
		mustSetCell(t, f, "Sheet1", "A2", "q2")
		mustSetCell(t, f, "Sheet1", "B2", "a2")
		mustMergeCell(t, f, "Sheet1", "B2", "B3")
		mustSetCell(t, f, "Sheet1", "A3", "q3")
		if err := f.AddPictureFromBytes("Sheet1", "A2", &excelize.Picture{
			Extension: ".png",
			File:      mustDecodeBase64(t, pngBase64),
			Format:    &excelize.GraphicOptions{AltText: "fig"},
		}); err != nil {
			t.Fatalf("AddPictureFromBytes: %v", err)
		}
	})
	p, _ := NewXLSXParser("")
	ctx, _ := officeMediaTestContext()
	res := p.ParseWithResult(ctx, "merge-anchor-last.xlsx", data)
	if res.Err != nil {
		t.Fatalf("ParseWithResult: %v", res.Err)
	}
	items := ItemsToMaps(res.JSON)
	if len(items) != 2 {
		t.Fatalf("items = %d, want table then image", len(items))
	}
	first := items[0]["table"].(*entity.TableData)
	if len(first.Grid) != 3 {
		t.Fatalf("first segment rows = %d, want header + two merged rows", len(first.Grid))
	}
	if first.Grid[1][1].RowSpan != 2 || !first.Grid[2][1].Covered {
		t.Fatalf("last-row merge = %+v / %+v, want span ending on the last row", first.Grid[1][1], first.Grid[2][1])
	}
}

// markupRows extracts the cell texts of every <tr> in rendered spreadsheet
// markup, unescaped. It is a deliberately minimal test-local reader: these
// tests assert the parser's rendered output, so the markup itself is the
// contract under test.
func markupRows(t *testing.T, markup string) [][]string {
	t.Helper()
	rowRe := regexp.MustCompile(`(?s)<tr>(.*?)</tr>`)
	cellRe := regexp.MustCompile(`(?s)<t[hd]>(.*?)</t[hd]>`)
	var rows [][]string
	for _, row := range rowRe.FindAllStringSubmatch(markup, -1) {
		var cells []string
		for _, cell := range cellRe.FindAllStringSubmatch(row[1], -1) {
			cells = append(cells, html.UnescapeString(cell[1]))
		}
		rows = append(rows, cells)
	}
	return rows
}

// tableItemHTML renders a parser-produced structured table item back to the
// legacy spreadsheet HTML so the byte-level assertions in these tests keep
// pinning the same wire shape. The producer emits *entity.TableData now, and
// RenderTableHTML reproduces the legacy markup exactly.
func tableItemHTML(t *testing.T, item map[string]any) string {
	t.Helper()
	td, ok := item["table"].(*entity.TableData)
	if !ok {
		t.Fatalf("item missing *entity.TableData table field: %#v", item)
	}
	return tableutil.RenderTableHTML(td)
}

// renderedText returns the legacy HTML rendering of an item's structured table
// when present, otherwise its text field. It lets table-contract tests pin
// the byte-level wire shape whether the producer emitted TableData or plain
// text (e.g. non-table items).
func renderedText(item map[string]any) string {
	if td, ok := item["table"].(*entity.TableData); ok && td != nil {
		return tableutil.RenderTableHTML(td)
	}
	text, _ := item["text"].(string)
	return text
}

func spreadsheetText(res ParseResult) string {
	var out strings.Builder
	for _, item := range ItemsToMaps(res.JSON) {
		if td, ok := item["table"].(*entity.TableData); ok {
			out.WriteString(tableutil.RenderTableHTML(td))
		}
	}
	return out.String()
}

// spreadsheetHeaderText returns the leading <table> item's header labels
// joined by "; " from its last header row, or "" when no
// table item exists.
func spreadsheetHeaderText(res ParseResult) string {
	for _, item := range ItemsToMaps(res.JSON) {
		td, ok := item["table"].(*entity.TableData)
		if !ok {
			continue
		}
		text := tableutil.RenderTableHTML(&entity.TableData{Grid: td.Grid[td.HeaderRows-1 : td.HeaderRows], HeaderRows: 1})
		row := text
		if i := strings.Index(row, "<tr>"); i >= 0 {
			row = row[i+len("<tr>"):]
		}
		if i := strings.Index(row, "</tr>"); i >= 0 {
			row = row[:i]
		}
		var labels []string
		for _, cell := range strings.Split(row, "<th>")[1:] {
			if i := strings.Index(cell, "</th>"); i >= 0 {
				labels = append(labels, cell[:i])
			}
		}
		if len(labels) > 0 {
			return strings.Join(labels, "; ")
		}
	}
	return ""
}

func TestXLSXImageMIMEType(t *testing.T) {
	tests := []struct {
		extension string
		mime      string
		ok        bool
	}{
		{extension: ".png", mime: "image/png", ok: true},
		{extension: ".JPG", mime: "image/jpeg", ok: true},
		{extension: ".emf", mime: "image/x-emf", ok: true},
		{extension: ".emz", mime: "image/x-emz", ok: true},
		{extension: ".ico", mime: "image/x-icon", ok: true},
		{extension: ".wmf", mime: "image/x-wmf", ok: true},
		{extension: ".wmz", mime: "image/x-wmz", ok: true},
		{extension: ".unknown", ok: false},
	}
	for _, tc := range tests {
		mime, ok := xlsxImageMIMEType(tc.extension)
		if mime != tc.mime || ok != tc.ok {
			t.Errorf("xlsxImageMIMEType(%q) = (%q, %v), want (%q, %v)", tc.extension, mime, ok, tc.mime, tc.ok)
		}
	}
}

func TestExtractXLSXImagesWarningForInvalidSheet(t *testing.T) {
	f := excelize.NewFile()
	defer f.Close()
	sink, _ := officeMediaTestSink(t, officeMediaFormatXLSX)
	_, warnings := extractXLSXImages(f, "MissingSheet", sink)
	if len(warnings) != 1 || !strings.Contains(warnings[0], "image discovery failed") {
		t.Fatalf("warnings = %v, want image discovery warning", warnings)
	}
}

// newTestXLSX builds an in-memory .xlsx from a cell writer.
func newTestXLSX(t *testing.T, fill func(f *excelize.File)) []byte {
	t.Helper()
	f := excelize.NewFile()
	defer f.Close()
	fill(f)
	buf, err := f.WriteToBuffer()
	if err != nil {
		t.Fatalf("WriteToBuffer: %v", err)
	}
	return buf.Bytes()
}

// The following helpers fail the test immediately when an Excelize fixture
// operation errors, so incomplete workbook data is never handed to the parser.
func mustSetCell(t *testing.T, f *excelize.File, sheet, axis string, val any) {
	t.Helper()
	if err := f.SetCellValue(sheet, axis, val); err != nil {
		t.Fatalf("SetCellValue(%s!%s): %v", sheet, axis, err)
	}
}

func mustMergeCell(t *testing.T, f *excelize.File, sheet, topLeft, bottomRight string) {
	t.Helper()
	if err := f.MergeCell(sheet, topLeft, bottomRight); err != nil {
		t.Fatalf("MergeCell(%s:%s-%s): %v", sheet, topLeft, bottomRight, err)
	}
}

func mustNewStyle(t *testing.T, f *excelize.File, style *excelize.Style) int {
	t.Helper()
	idx, err := f.NewStyle(style)
	if err != nil {
		t.Fatalf("NewStyle: %v", err)
	}
	return idx
}

func mustSetCellStyle(t *testing.T, f *excelize.File, sheet, topLeft, bottomRight string, idx int) {
	t.Helper()
	if err := f.SetCellStyle(sheet, topLeft, bottomRight, idx); err != nil {
		t.Fatalf("SetCellStyle(%s:%s-%s): %v", sheet, topLeft, bottomRight, err)
	}
}

func mustAddTable(t *testing.T, f *excelize.File, sheet string, table *excelize.Table) {
	t.Helper()
	if err := f.AddTable(sheet, table); err != nil {
		t.Fatalf("AddTable(%s): %v", sheet, err)
	}
}

// TestXLSXParser_HeaderAndCaption asserts the XLSX parser renders the typed
// header row as <th> cells and data rows as <td> cells inside one captioned
// table, with header labels never duplicated as values.
func TestXLSXParser_HeaderAndCaption(t *testing.T) {
	data := newTestXLSX(t, func(f *excelize.File) {
		mustSetCell(t, f, "Sheet1", "A1", "Product")
		mustSetCell(t, f, "Sheet1", "B1", "Price")
		mustSetCell(t, f, "Sheet1", "A2", "Widget")
		mustSetCell(t, f, "Sheet1", "B2", "9.99")
		mustSetCell(t, f, "Sheet1", "A3", "Gadget")
		mustSetCell(t, f, "Sheet1", "B3", "19.99")
	})
	p, _ := NewXLSXParser("")
	res := p.ParseWithResult(t.Context(), "t.xlsx", data)
	if res.Err != nil {
		t.Fatalf("ParseWithResult: %v", res.Err)
	}
	text := spreadsheetText(res)
	if !strings.Contains(text, "<tr><th>Product</th><th>Price</th></tr>") {
		t.Fatalf("want header row, got:\n%s", text)
	}
	if !strings.Contains(text, "<tr><td>Widget</td><td>9.99</td></tr>") {
		t.Fatalf("want data row, got:\n%s", text)
	}
	// The header label must not be duplicated as a value in any row.
	if strings.Contains(text, "<td>Product</td>") {
		t.Fatalf("header value leaked into row text:\n%s", text)
	}
}

// TestXLSXParser_MergedHeaderKeepsColspan asserts a horizontally merged
// header keeps its merge geometry (one origin with colspan) instead of being
// pre-expanded into duplicate header cells. The table view still projects the
// label across every column.
func TestXLSXParser_MergedHeaderKeepsColspan(t *testing.T) {
	data := newTestXLSX(t, func(f *excelize.File) {
		// Row 1 is the header; A1:C1 merged into one wide label "Sales Report".
		mustSetCell(t, f, "Sheet1", "A1", "Sales Report")
		mustMergeCell(t, f, "Sheet1", "A1", "C1")
		// Make the header row bold so detection anchors row 1.
		idx := mustNewStyle(t, f, &excelize.Style{Font: &excelize.Font{Bold: true}})
		mustSetCellStyle(t, f, "Sheet1", "A1", "C1", idx)
		mustSetCell(t, f, "Sheet1", "A2", "North")
		mustSetCell(t, f, "Sheet1", "B2", "10")
		mustSetCell(t, f, "Sheet1", "C2", "20")
		mustSetCell(t, f, "Sheet1", "A3", "South")
		mustSetCell(t, f, "Sheet1", "B3", "30")
		mustSetCell(t, f, "Sheet1", "C3", "40")
	})
	p, _ := NewXLSXParser("")
	res := p.ParseWithResult(t.Context(), "t.xlsx", data)
	if res.Err != nil {
		t.Fatalf("ParseWithResult: %v", res.Err)
	}
	text := spreadsheetText(res)
	if !strings.Contains(text, `<th colspan="3">Sales Report</th>`) {
		t.Fatalf("merged header should keep colspan, got:\n%s", text)
	}
	td := res.JSON[0].ToMap()["table"].(*entity.TableData)
	rows := tableutil.ResolveRows(td, tableutil.RowsTable)
	if len(rows) == 0 || len(rows[0]) != 3 {
		t.Fatalf("table view header = %v, want three projected columns", rows)
	}
	for i, want := range []string{"Sales Report", "Sales Report", "Sales Report"} {
		if rows[0][i] != want {
			t.Fatalf("table view header[%d] = %q, want %q", i, rows[0][i], want)
		}
	}
}

// TestXLSXParser_MergedDataCellKeepsRowspan asserts a vertically merged data
// cell is stored as rowspan geometry, while the table view still resolves the
// group label into every projected data row.
func TestXLSXParser_MergedDataCellKeepsRowspan(t *testing.T) {
	data := newTestXLSX(t, func(f *excelize.File) {
		mustSetCell(t, f, "Sheet1", "A1", "Group")
		mustSetCell(t, f, "Sheet1", "B1", "Item")
		mustSetCell(t, f, "Sheet1", "A2", "G1")
		mustMergeCell(t, f, "Sheet1", "A2", "A3")
		mustSetCell(t, f, "Sheet1", "B2", "x")
		mustSetCell(t, f, "Sheet1", "B3", "y")
	})
	p, _ := NewXLSXParser("")
	res := p.ParseWithResult(t.Context(), "t.xlsx", data)
	if res.Err != nil {
		t.Fatalf("ParseWithResult: %v", res.Err)
	}
	td := res.JSON[0].ToMap()["table"].(*entity.TableData)
	if td.Grid[1][0].Text != "G1" || td.Grid[1][0].RowSpan != 2 {
		t.Fatalf("origin cell = %+v, want G1 rowspan 2", td.Grid[1][0])
	}
	if !td.Grid[2][0].Covered {
		t.Fatalf("slave cell = %+v, want Covered", td.Grid[2][0])
	}
	rows := tableutil.ResolveRows(td, tableutil.RowsTable)
	if len(rows) != 3 || !reflect.DeepEqual(rows[2], []string{"G1", "y"}) {
		t.Fatalf("table view row 3 = %v, want [G1 y]", rows)
	}
	positions := res.JSON[0].ToMap()["positions"].([][]float64)
	if len(positions) != 3 {
		t.Fatalf("len(positions) = %d, want one tuple per <tr>", len(positions))
	}
	if got := positions[2]; !reflect.DeepEqual(got, []float64{1, 3, 3, 1, 2}) {
		t.Fatalf("row 3 tuple = %v, want [1 3 3 1 2]", got)
	}
}

// TestXLSXParser_MergedDataCellHorizontalUntouched asserts a horizontally
// merged data cell is NOT duplicated: the slave column stays empty because
// the master column already shows the value.
func TestXLSXParser_MergedDataCellHorizontalUntouched(t *testing.T) {
	data := newTestXLSX(t, func(f *excelize.File) {
		mustSetCell(t, f, "Sheet1", "A1", "Group")
		mustSetCell(t, f, "Sheet1", "B1", "Item")
		mustSetCell(t, f, "Sheet1", "C1", "Note")
		mustSetCell(t, f, "Sheet1", "A2", "G1")
		mustSetCell(t, f, "Sheet1", "B2", "wide")
		mustMergeCell(t, f, "Sheet1", "B2", "C2")
	})
	p, _ := NewXLSXParser("")
	res := p.ParseWithResult(t.Context(), "t.xlsx", data)
	if res.Err != nil {
		t.Fatalf("ParseWithResult: %v", res.Err)
	}
	text := spreadsheetText(res)
	if strings.Contains(text, "<td>wide</td><td>wide</td>") {
		t.Fatalf("horizontal merge master duplicated into slave cell, got:\n%s", text)
	}
}

// TestXLSXParser_MergedDataCellBeyondTruncation asserts a merged slave cell
// past its row's truncation point (excelize drops trailing empties) is still
// represented by the origin's rowspan, and the table view resolves it into the
// truncated row.
func TestXLSXParser_MergedDataCellBeyondTruncation(t *testing.T) {
	data := newTestXLSX(t, func(f *excelize.File) {
		mustSetCell(t, f, "Sheet1", "A1", "name")
		mustSetCell(t, f, "Sheet1", "B1", "age")
		mustSetCell(t, f, "Sheet1", "C1", "department")
		mustSetCell(t, f, "Sheet1", "D1", "notes")
		mustSetCell(t, f, "Sheet1", "A2", "Mike")
		mustSetCell(t, f, "Sheet1", "B2", 28)
		mustSetCell(t, f, "Sheet1", "C2", "Sales")
		mustSetCell(t, f, "Sheet1", "D2", "Important customer")
		mustMergeCell(t, f, "Sheet1", "A2", "A3")
		mustMergeCell(t, f, "Sheet1", "B2", "B3")
		mustMergeCell(t, f, "Sheet1", "D2", "D3")
		// Row 3's own value sits before the merged columns, so GetRows
		// truncates the row short of the D3 slave.
		mustSetCell(t, f, "Sheet1", "C3", "IT")
	})
	p, _ := NewXLSXParser("")
	res := p.ParseWithResult(t.Context(), "t.xlsx", data)
	if res.Err != nil {
		t.Fatalf("ParseWithResult: %v", res.Err)
	}
	td := res.JSON[0].ToMap()["table"].(*entity.TableData)
	rows := tableutil.ResolveRows(td, tableutil.RowsTable)
	want := []string{"Mike", "28", "IT", "Important customer"}
	if len(rows) != 3 || !reflect.DeepEqual(rows[2], want) {
		t.Fatalf("table view row 3 = %v, want %v", rows, want)
	}
}

// TestXLSXParser_MergedHeaderDownIntoDataUntouched asserts a vertical merge
// mastered on the header row does not leak the header label into data rows.
func TestXLSXParser_MergedHeaderDownIntoDataUntouched(t *testing.T) {
	data := newTestXLSX(t, func(f *excelize.File) {
		mustSetCell(t, f, "Sheet1", "A1", "H")
		mustMergeCell(t, f, "Sheet1", "A1", "A2")
		mustSetCell(t, f, "Sheet1", "B1", "Name")
		mustSetCell(t, f, "Sheet1", "B2", "Alice")
	})
	p, _ := NewXLSXParser("")
	res := p.ParseWithResult(t.Context(), "t.xlsx", data)
	if res.Err != nil {
		t.Fatalf("ParseWithResult: %v", res.Err)
	}
	text := spreadsheetText(res)
	if !strings.Contains(text, `<th rowspan="2">H</th>`) {
		t.Fatalf("want header row to keep its rowspan, got:\n%s", text)
	}
	if strings.Contains(text, "<td>H</td>") {
		t.Fatalf("header merge master leaked into data row, got:\n%s", text)
	}
	td := res.JSON[0].ToMap()["table"].(*entity.TableData)
	rows := tableutil.ResolveRows(td, tableutil.RowsTable)
	if len(rows) != 2 || rows[1][0] != "" {
		t.Fatalf("table view data row must not inherit the header label: %v", rows)
	}
}

// TestXLSXParserHeaderBelowMergedTitle asserts a merged title that starts
// above the detected header retains its origin and span in worksheet order.
func TestXLSXParserHeaderBelowMergedTitle(t *testing.T) {
	data := newTestXLSX(t, func(f *excelize.File) {
		mustSetCell(t, f, "Sheet1", "A1", "Title")
		mustMergeCell(t, f, "Sheet1", "A1", "A3")
		mustSetCell(t, f, "Sheet1", "B3", "Name")
		mustSetCell(t, f, "Sheet1", "C3", "Value")
		idx := mustNewStyle(t, f, &excelize.Style{Font: &excelize.Font{Bold: true}})
		mustSetCellStyle(t, f, "Sheet1", "B3", "C3", idx)
		mustSetCell(t, f, "Sheet1", "B4", "Alice")
		mustSetCell(t, f, "Sheet1", "C4", "1")
	})
	p, _ := NewXLSXParser("")
	res := p.ParseWithResult(t.Context(), "t.xlsx", data)
	if res.Err != nil {
		t.Fatalf("ParseWithResult: %v", res.Err)
	}
	text := spreadsheetText(res)
	if !strings.Contains(text, `<th rowspan="3">Title</th>`) || !strings.Contains(text, "<th>Name</th><th>Value</th>") {
		t.Fatalf("merged title above the header was lost:\n%s", text)
	}
	td := res.JSON[0].ToMap()["table"].(*entity.TableData)
	if len(td.Grid[0]) != 3 || td.Grid[0][0].Text != "Title" {
		t.Fatalf("header grid = %+v, want Title in the first column", td.Grid[0])
	}
}

// TestXLSXParserFullyCoveredRowRetained asserts a row with no cells of its own
// is still kept when a non-blank merge master covers it. Dropping the row would
// let the origin's rowspan continue into the next retained row and misalign it.
func TestXLSXParserFullyCoveredRowRetained(t *testing.T) {
	data := newTestXLSX(t, func(f *excelize.File) {
		mustSetCell(t, f, "Sheet1", "A1", "Group")
		mustSetCell(t, f, "Sheet1", "B1", "Item")
		mustSetCell(t, f, "Sheet1", "A2", "G1")
		mustMergeCell(t, f, "Sheet1", "A2", "A3")
		mustSetCell(t, f, "Sheet1", "B2", "x")
		mustSetCell(t, f, "Sheet1", "A4", "G2")
		mustSetCell(t, f, "Sheet1", "B4", "y")
	})
	p, _ := NewXLSXParser("")
	res := p.ParseWithResult(t.Context(), "t.xlsx", data)
	if res.Err != nil {
		t.Fatalf("ParseWithResult: %v", res.Err)
	}
	td := res.JSON[0].ToMap()["table"].(*entity.TableData)
	if len(td.Grid) != 4 {
		t.Fatalf("grid rows = %d, want header + three data rows: %+v", len(td.Grid), td.Grid)
	}
	if !td.Grid[2][0].Covered {
		t.Fatalf("covered row lost its marker: %+v", td.Grid[2])
	}
	rows := tableutil.ResolveRows(td, tableutil.RowsTable)
	if len(rows) != 4 || rows[2][0] != "G1" || rows[3][0] != "G2" {
		t.Fatalf("table view rows = %v, want G1 on the covered row and G2 after it", rows)
	}
}

// TestXLSXParserHeaderSpanClampedPerSegment asserts a header-origin merge does
// not reserve its column in a later image segment whose body starts after the
// merge. Only the segment that actually carries the covered rows owns the span.
func TestXLSXParserHeaderSpanClampedPerSegment(t *testing.T) {
	const pngBase64 = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+M8AAAMBAQDJ/pLvAAAAAElFTkSuQmCC"
	data := newTestXLSX(t, func(f *excelize.File) {
		mustSetCell(t, f, "Sheet1", "A1", "Q")
		mustSetCell(t, f, "Sheet1", "B1", "shared")
		mustMergeCell(t, f, "Sheet1", "B1", "B2")
		mustSetCell(t, f, "Sheet1", "A2", "q2")
		mustSetCell(t, f, "Sheet1", "A3", "q3")
		mustSetCell(t, f, "Sheet1", "B3", "a3")
		if err := f.AddPictureFromBytes("Sheet1", "A2", &excelize.Picture{
			Extension: ".png",
			File:      mustDecodeBase64(t, pngBase64),
			Format:    &excelize.GraphicOptions{AltText: "fig"},
		}); err != nil {
			t.Fatalf("AddPictureFromBytes: %v", err)
		}
	})
	p, _ := NewXLSXParser("")
	ctx, _ := officeMediaTestContext()
	res := p.ParseWithResult(ctx, "header-span.xlsx", data)
	if res.Err != nil {
		t.Fatalf("ParseWithResult: %v", res.Err)
	}
	items := ItemsToMaps(res.JSON)
	if len(items) != 3 {
		t.Fatalf("items = %d, want table, image, table", len(items))
	}
	requireOfficeMediaRef(t, items[1])
	first := items[0]["table"].(*entity.TableData)
	if first.Grid[0][1].RowSpan != 2 || !first.Grid[1][1].Covered {
		t.Fatalf("first segment header span = %+v, want rowspan 2 with a covered row", first.Grid)
	}
	second := items[2]["table"].(*entity.TableData)
	if second.Grid[0][1].RowSpan > 1 {
		t.Fatalf("second segment header span = %d, want it clamped", second.Grid[0][1].RowSpan)
	}
	if second.Grid[1][1].Covered || second.Grid[1][1].Text != "a3" {
		t.Fatalf("second segment body = %+v, want a3 not covered", second.Grid[1])
	}
}

// TestXLSXParser_StripsInvisibleFormatChars asserts zero-width format
// characters around cell text are removed, so labels wrapped in U+200C match
// their clean form in search text.
func TestXLSXParser_StripsInvisibleFormatChars(t *testing.T) {
	data := newTestXLSX(t, func(f *excelize.File) {
		mustSetCell(t, f, "Sheet1", "A1", "Group")
		mustSetCell(t, f, "Sheet1", "B1", "Item")
		mustSetCell(t, f, "Sheet1", "A2", "\u200cG1\u200c")
		mustSetCell(t, f, "Sheet1", "B2", "x")
	})
	p, _ := NewXLSXParser("")
	res := p.ParseWithResult(t.Context(), "t.xlsx", data)
	if res.Err != nil {
		t.Fatalf("ParseWithResult: %v", res.Err)
	}
	text := spreadsheetText(res)
	if strings.Contains(text, "\u200c") {
		t.Fatalf("invisible format char survived cleaning, got:\n%q", text)
	}
	if !strings.Contains(text, "<tr><td>G1</td><td>x</td></tr>") {
		t.Fatalf("want cleaned cell text, got:\n%s", text)
	}
}

// Excel's built-in short date formats (numFmtId 14 and 22) follow the
// reader's locale, and excelize falls back to "mm-dd-yy". A date cell must
// reach the index with its four-digit year in an unambiguous order.
func TestXLSXParser_BuiltInShortDateUsesISOOrder(t *testing.T) {
	data := newTestXLSX(t, func(f *excelize.File) {
		mustSetCell(t, f, "Sheet1", "A1", "Invoice date")
		mustSetCell(t, f, "Sheet1", "B1", "Posted")
		mustSetCell(t, f, "Sheet1", "A2", time.Date(2024, 3, 5, 0, 0, 0, 0, time.UTC))
		mustSetCell(t, f, "Sheet1", "B2", time.Date(2024, 3, 5, 13, 45, 0, 0, time.UTC))
		mustSetCellStyle(t, f, "Sheet1", "A2", "A2", mustNewStyle(t, f, &excelize.Style{NumFmt: 14}))
		mustSetCellStyle(t, f, "Sheet1", "B2", "B2", mustNewStyle(t, f, &excelize.Style{NumFmt: 22}))
	})
	p, _ := NewXLSXParser("")
	res := p.ParseWithResult(t.Context(), "t.xlsx", data)
	if res.Err != nil {
		t.Fatalf("ParseWithResult: %v", res.Err)
	}
	text := spreadsheetText(res)
	if !strings.Contains(text, "<tr><td>2024-03-05</td><td>2024-03-05 13:45</td></tr>") {
		t.Fatalf("want ISO short dates, got:\n%s", text)
	}
}

// TestCleanIllegalControlChars_StripsInvisibleFormatChars pins the shared
// cleaner directly, covering the xls/csv paths that reuse it.
// TestCleanIllegalControlChars_PreservesInternalJoiners asserts format
// characters that are meaningful inside a word survive cleaning: U+200D in
// an emoji ZWJ sequence and U+200C as the Persian half-space.
func TestCleanIllegalControlChars_PreservesInternalJoiners(t *testing.T) {
	emoji := "\U0001F469\u200d\U0001F4BB" // woman technologist
	persian := "\u0645\u06cc\u200c\u0631\u0648\u0645"
	in := [][]string{{emoji, persian}}
	got := cleanIllegalControlChars(in)
	if !reflect.DeepEqual(got, in) {
		t.Fatalf("cleanIllegalControlChars = %q, want internal joiners kept %q", got, in)
	}
}

func TestCleanIllegalControlChars_StripsInvisibleFormatChars(t *testing.T) {
	in := [][]string{{"\u200cA\u200c", "B\u200bC D", "D\ufeff"}}
	want := [][]string{{"A", "B\u200bC D", "D"}}
	got := cleanIllegalControlChars(in)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("cleanIllegalControlChars = %q, want %q", got, want)
	}
}

// TestXLSXParser_KeepsTrailingDatalessColumn asserts a trailing column with
// a header label but no data in any row is kept as real schema: the header
// renders and its cells stay empty.
func TestXLSXParser_KeepsTrailingDatalessColumn(t *testing.T) {
	data := newTestXLSX(t, func(f *excelize.File) {
		mustSetCell(t, f, "Sheet1", "A1", "Group")
		mustSetCell(t, f, "Sheet1", "B1", "Score")
		mustSetCell(t, f, "Sheet1", "A2", "G1")
		mustSetCell(t, f, "Sheet1", "A3", "G2")
	})
	p, _ := NewXLSXParser("")
	res := p.ParseWithResult(t.Context(), "t.xlsx", data)
	if res.Err != nil {
		t.Fatalf("ParseWithResult: %v", res.Err)
	}
	text := spreadsheetText(res)
	if !strings.Contains(text, "<tr><th>Group</th><th>Score</th></tr>") {
		t.Fatalf("trailing labeled column was dropped, got:\n%s", text)
	}
	if !strings.Contains(text, "<tr><td>G1</td><td></td></tr>") {
		t.Fatalf("dataless cell must render empty, got:\n%s", text)
	}
}

// TestTrimTrailingEmptyColumns_DropsFullyBlankColumn pins the helper
// directly: a trailing column blank in every row, header included (e.g. a
// CSV with trailing commas), is truncated.
func TestTrimTrailingEmptyColumns_DropsFullyBlankColumn(t *testing.T) {
	in := [][]string{
		{"Group", "Score", ""},
		{"G1", "", ""},
		{"G2", "", ""},
	}
	got := trimTrailingEmptyColumns(in)
	want := [][]string{
		{"Group", "Score"},
		{"G1", ""},
		{"G2", ""},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("trimTrailingEmptyColumns = %q, want %q", got, want)
	}
}

// TestDetectHeaderRow_ListObject asserts a ListObject whose top row is > 1 is
// detected as the header row.
func TestDetectHeaderRow_ListObject(t *testing.T) {
	data := newTestXLSX(t, func(f *excelize.File) {
		mustSetCell(t, f, "Sheet1", "A1", "Title")
		mustSetCell(t, f, "Sheet1", "A2", "This is a banner")
		mustSetCell(t, f, "Sheet1", "A3", "Name")
		mustSetCell(t, f, "Sheet1", "B3", "Age")
		mustSetCell(t, f, "Sheet1", "A4", "Alice")
		mustSetCell(t, f, "Sheet1", "B4", "30")
		mustAddTable(t, f, "Sheet1", &excelize.Table{Range: "A3:B4", Name: "Table1"})
	})
	p, _ := NewXLSXParser("")
	res := p.ParseWithResult(t.Context(), "t.xlsx", data)
	if res.Err != nil {
		t.Fatalf("ParseWithResult: %v", res.Err)
	}
	if !strings.Contains(spreadsheetText(res), "<th>Name</th><th>Age</th>") {
		t.Fatalf("want ListObject header row detected, got:\n%s", spreadsheetText(res))
	}
	if got := spreadsheetHeaderText(res); got != "Name; Age" {
		t.Fatalf("header text = %v, want Name; Age", got)
	}
}

// TestDetectHeaderRow_Lightweight asserts that when row 1 is numeric data and
// row 2 is a styled text label row, the lightweight detector picks row 2.
func TestDetectHeaderRow_Lightweight(t *testing.T) {
	data := newTestXLSX(t, func(f *excelize.File) {
		mustSetCell(t, f, "Sheet1", "A1", "100")
		mustSetCell(t, f, "Sheet1", "B1", "200")
		mustSetCell(t, f, "Sheet1", "A2", "Item")
		mustSetCell(t, f, "Sheet1", "B2", "Count")
		// Make the header row bold so the styled signal fires.
		idx := mustNewStyle(t, f, &excelize.Style{Font: &excelize.Font{Bold: true}})
		mustSetCellStyle(t, f, "Sheet1", "A2", "B2", idx)
		mustSetCell(t, f, "Sheet1", "A3", "Apple")
		mustSetCell(t, f, "Sheet1", "B3", "5")
	})
	p, _ := NewXLSXParser("")
	res := p.ParseWithResult(t.Context(), "t.xlsx", data)
	if res.Err != nil {
		t.Fatalf("ParseWithResult: %v", res.Err)
	}
	if !strings.Contains(spreadsheetText(res), "<th>Item</th><th>Count</th>") {
		t.Fatalf("want row-2 header detected, got:\n%s", spreadsheetText(res))
	}
	if spreadsheetHeaderText(res) != "Item; Count" {
		t.Fatalf("numeric row 1 must not be the header:\n%s", spreadsheetText(res))
	}
}

// TestXLSXParser_CommonCaseNoRegression asserts the dominant case (header on
// row 1, no merges, no ListObject) keeps the header row unchanged.
func TestXLSXParser_CommonCaseNoRegression(t *testing.T) {
	data := newTestXLSX(t, func(f *excelize.File) {
		mustSetCell(t, f, "Sheet1", "A1", "col_a")
		mustSetCell(t, f, "Sheet1", "B1", "col_b")
		mustSetCell(t, f, "Sheet1", "A2", "1")
		mustSetCell(t, f, "Sheet1", "B2", "2")
	})
	p, _ := NewXLSXParser("")
	res := p.ParseWithResult(t.Context(), "t.xlsx", data)
	if res.Err != nil {
		t.Fatalf("ParseWithResult: %v", res.Err)
	}
	if !strings.Contains(spreadsheetText(res), "<th>col_a</th><th>col_b</th>") {
		t.Fatalf("common-case header must be preserved:\n%s", spreadsheetText(res))
	}
}

// TestDetectHeaderRow_BoldSubtotalNotHeader asserts that a bold "Total"-style
// subtotal row sitting directly under a numeric row 1 is NOT promoted to the
// header. The subtotal-label check blocks the override so the numeric row 1
// stays the header.
func TestDetectHeaderRow_BoldSubtotalNotHeader(t *testing.T) {
	data := newTestXLSX(t, func(f *excelize.File) {
		// Row 1: numeric year header (Python default header row).
		mustSetCell(t, f, "Sheet1", "A1", "2023")
		mustSetCell(t, f, "Sheet1", "B1", "2024")
		// Row 2: bold "Total/Summary" subtotal — must NOT become the header.
		idx := mustNewStyle(t, f, &excelize.Style{Font: &excelize.Font{Bold: true}})
		mustSetCell(t, f, "Sheet1", "A2", "Total")
		mustSetCell(t, f, "Sheet1", "B2", "Summary")
		mustSetCellStyle(t, f, "Sheet1", "A2", "B2", idx)
		// Row 3: purely numeric continuation under the subtotal.
		mustSetCell(t, f, "Sheet1", "A3", "100")
		mustSetCell(t, f, "Sheet1", "B3", "200")
	})
	p, _ := NewXLSXParser("")
	res := p.ParseWithResult(t.Context(), "t.xlsx", data)
	if res.Err != nil {
		t.Fatalf("ParseWithResult: %v", res.Err)
	}
	if !strings.Contains(spreadsheetText(res), "<th>2023</th><th>2024</th>") {
		t.Fatalf("numeric row 1 must remain the header:\n%s", spreadsheetText(res))
	}
	if strings.Contains(spreadsheetText(res), "<th>Total</th><th>Summary</th>") {
		t.Fatalf("bold subtotal row must not be promoted to header:\n%s", spreadsheetText(res))
	}
}

// TestDetectHeaderRow_StyledHeaderPastFarMerge asserts that a bold header on a
// narrow row (row 3) is still detected even when an earlier wide merge
// (A1:Z1 title) would otherwise pad every row to 26 columns. The padding step
// must run AFTER header detection so the styled-majority signal is not diluted.
func TestDetectHeaderRow_StyledHeaderPastFarMerge(t *testing.T) {
	data := newTestXLSX(t, func(f *excelize.File) {
		// Row 1: a wide merged title cell A1:Z1.
		mustSetCell(t, f, "Sheet1", "A1", "Sales Report")
		mustMergeCell(t, f, "Sheet1", "A1", "Z1")
		titleIdx := mustNewStyle(t, f, &excelize.Style{Font: &excelize.Font{Bold: true}})
		mustSetCellStyle(t, f, "Sheet1", "A1", "A1", titleIdx)
		// Row 3: the real, narrow, bold header.
		hdrIdx := mustNewStyle(t, f, &excelize.Style{Font: &excelize.Font{Bold: true}})
		mustSetCell(t, f, "Sheet1", "A3", "Name")
		mustSetCell(t, f, "Sheet1", "B3", "Desc")
		mustSetCellStyle(t, f, "Sheet1", "A3", "B3", hdrIdx)
		// Row 4: data (text in col A, so the body-brake passes for row 3).
		mustSetCell(t, f, "Sheet1", "A4", "Alice")
		mustSetCell(t, f, "Sheet1", "B4", "x")
	})
	p, _ := NewXLSXParser("")
	res := p.ParseWithResult(t.Context(), "t.xlsx", data)
	if res.Err != nil {
		t.Fatalf("ParseWithResult: %v", res.Err)
	}
	if !strings.Contains(spreadsheetText(res), "<th>Name</th><th>Desc</th>") {
		t.Fatalf("narrow bold header past far merge must be detected:\n%s", spreadsheetText(res))
	}
	if got := spreadsheetHeaderText(res); got != "Name; Desc" {
		t.Fatalf("header text = %v, want Name; Desc", got)
	}
}

// TestDetectHeaderRow_StyledTextHeaderOverNumeric asserts that a styled text
// header sitting directly above a purely-numeric data row is still detected as
// the header (not refused by the body-brake), while a bold "Total"/"Summary"
// subtotal over numeric data is not.
func TestDetectHeaderRow_StyledTextHeaderOverNumeric(t *testing.T) {
	data := newTestXLSX(t, func(f *excelize.File) {
		// Row 1: a single-cell title stub (fewer than 2 columns → skipped).
		mustSetCell(t, f, "Sheet1", "A1", "Report Title")
		// Row 2: the real, bold text header over numeric-only data below.
		idx := mustNewStyle(t, f, &excelize.Style{Font: &excelize.Font{Bold: true}})
		mustSetCell(t, f, "Sheet1", "A2", "Product")
		mustSetCell(t, f, "Sheet1", "B2", "Units")
		mustSetCellStyle(t, f, "Sheet1", "A2", "B2", idx)
		// Row 3: purely numeric continuation.
		mustSetCell(t, f, "Sheet1", "A3", "5")
		mustSetCell(t, f, "Sheet1", "B3", "10")
	})
	p, _ := NewXLSXParser("")
	res := p.ParseWithResult(t.Context(), "t.xlsx", data)
	if res.Err != nil {
		t.Fatalf("ParseWithResult: %v", res.Err)
	}
	if !strings.Contains(spreadsheetText(res), "<th>Product</th><th>Units</th>") {
		t.Fatalf("styled text header over numeric data must be detected:\n%s", spreadsheetText(res))
	}
	if got := spreadsheetHeaderText(res); got != "Product; Units" {
		t.Fatalf("header text = %v, want Product; Units", got)
	}
}

// TestDetectHeaderRow_NarrowMetadataSkipsToWideHeader reproduces a Kros-style
// budget spreadsheet where rows 1–5 are narrow metadata labels (e.g.
// "Stavba:", "DSP MILLHAUS") and row 6 is the real 7-column header. The
// width-validation heuristic must skip the narrow rows and pick row 6.
func TestDetectHeaderRow_NarrowMetadataSkipsToWideHeader(t *testing.T) {
	data := newTestXLSX(t, func(f *excelize.File) {
		bold := mustNewStyle(t, f, &excelize.Style{Font: &excelize.Font{Bold: true}})
		// Row 1: single-cell merged title.
		mustSetCell(t, f, "Sheet1", "A1", "Rekapitulácia objektov stavby")
		mustSetCellStyle(t, f, "Sheet1", "A1", "A1", bold)
		// Row 2: 2-cell metadata (both bold).
		mustSetCell(t, f, "Sheet1", "A2", "Stavba:")
		mustSetCell(t, f, "Sheet1", "C2", "DSP MILLHAUS")
		mustSetCellStyle(t, f, "Sheet1", "A2", "C2", bold)
		// Row 3: 1-cell metadata.
		mustSetCell(t, f, "Sheet1", "A3", "Objednávateľ:")
		// Row 4: 2-cell metadata.
		mustSetCell(t, f, "Sheet1", "A4", "Zhotoviteľ:")
		mustSetCell(t, f, "Sheet1", "G4", "Spracoval:")
		// Row 5: 2-cell metadata.
		mustSetCell(t, f, "Sheet1", "A5", "Miesto:")
		mustSetCell(t, f, "Sheet1", "G5", "Dátum:")
		// Row 6: the REAL header — 7 bold text columns.
		for i, hdr := range []string{"Kód", "", "Zákazka", "ZRN", "VRN", "Cena bez DPH", "DPH"} {
			cell := string(rune('A'+i)) + "6"
			mustSetCell(t, f, "Sheet1", cell, hdr)
		}
		mustSetCellStyle(t, f, "Sheet1", "A6", "G6", bold)
		// Rows 7–20: data rows with 5–7 filled cells each (some have numbers).
		for r := 7; r <= 20; r++ {
			mustSetCell(t, f, "Sheet1", cellRef('A', r), "SO01")
			mustSetCell(t, f, "Sheet1", cellRef('C', r), "BYTOVÝ OBJEKT")
			mustSetCell(t, f, "Sheet1", cellRef('D', r), "17234914")
			mustSetCell(t, f, "Sheet1", cellRef('E', r), "689480")
			mustSetCell(t, f, "Sheet1", cellRef('F', r), "17924395")
			mustSetCell(t, f, "Sheet1", cellRef('G', r), "3584879")
		}
	})
	p, _ := NewXLSXParser("")
	res := p.ParseWithResult(t.Context(), "budget.xlsx", data)
	if res.Err != nil {
		t.Fatalf("ParseWithResult: %v", res.Err)
	}
	markup := spreadsheetText(res)
	if !strings.Contains(markup, "<th>Cena bez DPH</th>") {
		t.Fatalf("expected real header (row 6) to be detected, got:\n%s", markup[:min(len(markup), 500)])
	}
	hdr := spreadsheetHeaderText(res)
	if !strings.Contains(hdr, "Cena bez DPH") {
		t.Fatalf("header text = %q, want it to contain 'Cena bez DPH'", hdr)
	}
}

// cellRef builds "A7", "C12" etc. for test fixtures.
func cellRef(col rune, row int) string {
	return string(col) + strconv.Itoa(row)
}

// TestDetectHeaderRow_PlainSheetKeepsRow1 asserts the regression surface the
// blocker called out: a plain spreadsheet with no bold/contrast header and data
// starting at row 1 (across more than 4 rows) must keep row 1 as the header.
// The width-based recovery must not activate when there is no styled metadata
// fallback candidate.
func TestDetectHeaderRow_PlainSheetKeepsRow1(t *testing.T) {
	data := newTestXLSX(t, func(f *excelize.File) {
		// Row 1: plain text header, no styling.
		mustSetCell(t, f, "Sheet1", "A1", "Name")
		mustSetCell(t, f, "Sheet1", "B1", "Amount")
		// Rows 2–10: data beginning immediately.
		for r := 2; r <= 10; r++ {
			mustSetCell(t, f, "Sheet1", cellRef('A', r), "x")
			mustSetCell(t, f, "Sheet1", cellRef('B', r), strconv.Itoa(r))
		}
	})
	p, _ := NewXLSXParser("")
	res := p.ParseWithResult(t.Context(), "plain.xlsx", data)
	if res.Err != nil {
		t.Fatalf("ParseWithResult: %v", res.Err)
	}
	if !strings.Contains(spreadsheetText(res), "<th>Name</th><th>Amount</th>") {
		t.Fatalf("plain sheet must keep row 1 header:\n%s", spreadsheetText(res))
	}
	if strings.Contains(spreadsheetText(res), "<th>x</th><th>2</th>") {
		t.Fatalf("data row must not be promoted to header:\n%s", spreadsheetText(res))
	}
}

// TestDetectHeaderRow_PlainSixColumnSheetKeepsRow1 exercises the fallback gate
// with a median width >= 4: a wide plain sheet still keeps row 1 because no
// styled metadata row triggers the width-based recovery.
func TestDetectHeaderRow_PlainSixColumnSheetKeepsRow1(t *testing.T) {
	data := newTestXLSX(t, func(f *excelize.File) {
		// Row 1: plain text header, no styling.
		mustSetCell(t, f, "Sheet1", "A1", "Name")
		mustSetCell(t, f, "Sheet1", "B1", "Unit")
		mustSetCell(t, f, "Sheet1", "C1", "Qty")
		mustSetCell(t, f, "Sheet1", "D1", "Cost")
		mustSetCell(t, f, "Sheet1", "E1", "Tax")
		mustSetCell(t, f, "Sheet1", "F1", "Total")
		// Rows 2–18: data beginning immediately so median width is 6.
		for r := 2; r <= 18; r++ {
			mustSetCell(t, f, "Sheet1", cellRef('A', r), "item")
			mustSetCell(t, f, "Sheet1", cellRef('B', r), "m")
			mustSetCell(t, f, "Sheet1", cellRef('C', r), 1)
			mustSetCell(t, f, "Sheet1", cellRef('D', r), 2)
			mustSetCell(t, f, "Sheet1", cellRef('E', r), 0.2)
			mustSetCell(t, f, "Sheet1", cellRef('F', r), 2.2)
		}
	})
	p, _ := NewXLSXParser("")
	res := p.ParseWithResult(t.Context(), "plain-wide.xlsx", data)
	if res.Err != nil {
		t.Fatalf("ParseWithResult: %v", res.Err)
	}
	text := spreadsheetText(res)
	if !strings.Contains(text, "<th>Name</th><th>Unit</th><th>Qty</th><th>Cost</th><th>Tax</th><th>Total</th>") {
		t.Fatalf("wide plain sheet must keep row 1 header:\n%s", text)
	}
	if strings.Contains(text, "<th>item</th>") {
		t.Fatalf("data row must not be promoted to header:\n%s", text)
	}
}

// TestDetectHeaderRow_FourColumnForm skips a narrow bold metadata row and
// finds the real column header below it (OP#1342 review boundary case).
func TestDetectHeaderRow_FourColumnForm(t *testing.T) {
	data := newTestXLSX(t, func(f *excelize.File) {
		// Row 1: one-cell title.
		mustSetCell(t, f, "Sheet1", "A1", "Project budget")
		// Rows 2–4: two-cell bold metadata labels.
		bold := mustNewStyle(t, f, &excelize.Style{
			Font: &excelize.Font{Bold: true},
		})
		for r := 2; r <= 4; r++ {
			mustSetCell(t, f, "Sheet1", cellRef('A', r), "Label")
			mustSetCell(t, f, "Sheet1", cellRef('B', r), "Value")
			mustSetCellStyle(t, f, "Sheet1", cellRef('A', r), cellRef('B', r), bold)
		}
		// Row 5: real column header.
		mustSetCell(t, f, "Sheet1", "A5", "Name")
		mustSetCell(t, f, "Sheet1", "B5", "Unit")
		mustSetCell(t, f, "Sheet1", "C5", "Qty")
		mustSetCell(t, f, "Sheet1", "D5", "Cost")
		// Rows 6–20: data.
		for r := 6; r <= 20; r++ {
			mustSetCell(t, f, "Sheet1", cellRef('A', r), "item")
			mustSetCell(t, f, "Sheet1", cellRef('B', r), "m")
			mustSetCell(t, f, "Sheet1", cellRef('C', r), 1)
			mustSetCell(t, f, "Sheet1", cellRef('D', r), 2)
		}
	})
	p, _ := NewXLSXParser("")
	res := p.ParseWithResult(t.Context(), "form-4col.xlsx", data)
	if res.Err != nil {
		t.Fatalf("ParseWithResult: %v", res.Err)
	}
	text := spreadsheetText(res)
	if !strings.Contains(text, "<th>Name</th><th>Unit</th><th>Qty</th><th>Cost</th>") {
		t.Fatalf("four-column form must select row 5 header:\n%s", text)
	}
	if strings.HasPrefix(spreadsheetHeaderText(res), "Label; Value") {
		t.Fatalf("narrow metadata row must not be promoted to header:\n%s", text)
	}
}

// TestDetectHeaderRow_ShortFormSheet covers a ~10-row form sheet: the metadata
// block reaches past the middle of the sheet, so only bottom-half sampling
// yields a usable body-width median. Rows 1–5 are narrow (styled) metadata,
// row 6 is the real 4-column header.
func TestDetectHeaderRow_ShortFormSheet(t *testing.T) {
	data := newTestXLSX(t, func(f *excelize.File) {
		bold := mustNewStyle(t, f, &excelize.Style{Font: &excelize.Font{Bold: true}})
		// Rows 1–5: two-cell bold metadata labels (row 1 included — the width
		// check must apply to row 1 too).
		for r := 1; r <= 5; r++ {
			mustSetCell(t, f, "Sheet1", cellRef('A', r), "Label")
			mustSetCell(t, f, "Sheet1", cellRef('B', r), "Value")
			mustSetCellStyle(t, f, "Sheet1", cellRef('A', r), cellRef('B', r), bold)
		}
		// Row 6: real 4-column header.
		for i, hdr := range []string{"Kód", "Popis", "Množstvo", "Cena"} {
			mustSetCell(t, f, "Sheet1", cellRef(rune('A'+i), 6), hdr)
		}
		mustSetCellStyle(t, f, "Sheet1", "A6", "D6", bold)
		// Rows 7–10: data.
		for r := 7; r <= 10; r++ {
			mustSetCell(t, f, "Sheet1", cellRef('A', r), "SO01")
			mustSetCell(t, f, "Sheet1", cellRef('B', r), "item")
			mustSetCell(t, f, "Sheet1", cellRef('C', r), 3)
			mustSetCell(t, f, "Sheet1", cellRef('D', r), 9)
		}
	})
	p, _ := NewXLSXParser("")
	res := p.ParseWithResult(t.Context(), "short-form.xlsx", data)
	if res.Err != nil {
		t.Fatalf("ParseWithResult: %v", res.Err)
	}
	text := spreadsheetText(res)
	if !strings.Contains(text, "<th>Kód</th><th>Popis</th><th>Množstvo</th><th>Cena</th>") {
		t.Fatalf("short form must select the row-6 header:\n%s", text)
	}
	if strings.HasPrefix(spreadsheetHeaderText(res), "Label; Value") {
		t.Fatalf("metadata row must not be promoted to header:\n%s", text)
	}
}

// TestDetectHeaderRow_RecoveryStartsAfterCandidate reproduces the ordering bug
// where the width-recovery scan restarted at the top of the sheet and matched
// a wide unstyled title row (row 1) instead of the real header below a
// deferred narrow candidate.
func TestDetectHeaderRow_RecoveryStartsAfterCandidate(t *testing.T) {
	data := newTestXLSX(t, func(f *excelize.File) {
		bold := mustNewStyle(t, f, &excelize.Style{Font: &excelize.Font{Bold: true}})
		// Row 1: four unstyled text cells — wide enough to pass the ±2 median
		// check if the recovery scan revisits it.
		for i, v := range []string{"Section", "A", "Summary", "Note"} {
			mustSetCell(t, f, "Sheet1", cellRef(rune('A'+i), 1), v)
		}
		// Rows 2–4: narrow bold metadata.
		for r := 2; r <= 4; r++ {
			mustSetCell(t, f, "Sheet1", cellRef('A', r), "Meta")
			mustSetCell(t, f, "Sheet1", cellRef('B', r), "x")
			mustSetCellStyle(t, f, "Sheet1", cellRef('A', r), cellRef('B', r), bold)
		}
		// Row 5: real unstyled 6-column header, outside the styled-scan window.
		for i, hdr := range []string{"Col1", "Col2", "Col3", "Col4", "Col5", "Col6"} {
			mustSetCell(t, f, "Sheet1", cellRef(rune('A'+i), 5), hdr)
		}
		// Rows 6–15: text-only data so the unstyled header gets no contrast
		// signal and must be found by the width-recovery scan.
		for r := 6; r <= 15; r++ {
			for c := 0; c < 6; c++ {
				mustSetCell(t, f, "Sheet1", cellRef(rune('A'+c), r), "value")
			}
		}
	})
	p, _ := NewXLSXParser("")
	res := p.ParseWithResult(t.Context(), "ordering.xlsx", data)
	if res.Err != nil {
		t.Fatalf("ParseWithResult: %v", res.Err)
	}
	text := spreadsheetText(res)
	if !strings.Contains(text, "<th>Col1</th>") {
		t.Fatalf("recovery must find the header below the deferred candidate:\n%s", text)
	}
	if strings.HasPrefix(spreadsheetHeaderText(res), "Section;") {
		t.Fatalf("title row above the deferred candidate must not be promoted:\n%s", text)
	}
}

// TestDetectHeaderRow_MultiBlockKeepsFirstHeader covers multi-block sheets:
// a narrow styled first header is deferred, but body-width data rows sit
// between it and a later repeated header, so the recovery scan must stop and
// keep the first styled header rather than demoting it to a data row.
func TestDetectHeaderRow_MultiBlockKeepsFirstHeader(t *testing.T) {
	data := newTestXLSX(t, func(f *excelize.File) {
		bold := mustNewStyle(t, f, &excelize.Style{Font: &excelize.Font{Bold: true}})
		// Row 1: real header, narrow (5 cells) relative to the 10-wide body.
		for i, hdr := range []string{"Code", "Item", "Unit", "Qty", "Price"} {
			mustSetCell(t, f, "Sheet1", cellRef(rune('A'+i), 1), hdr)
		}
		mustSetCellStyle(t, f, "Sheet1", "A1", "E1", bold)
		// Rows 2–4: 10-wide numeric-majority data block.
		for r := 2; r <= 4; r++ {
			for c := 0; c < 10; c++ {
				mustSetCell(t, f, "Sheet1", cellRef(rune('A'+c), r), r*c+1)
			}
		}
		// Row 5: repeated header of the second block (styled, body width).
		for c := 0; c < 10; c++ {
			mustSetCell(t, f, "Sheet1", cellRef(rune('A'+c), 5), "H")
		}
		mustSetCellStyle(t, f, "Sheet1", "A5", "J5", bold)
		// Rows 6–12: more numeric data.
		for r := 6; r <= 12; r++ {
			for c := 0; c < 10; c++ {
				mustSetCell(t, f, "Sheet1", cellRef(rune('A'+c), r), r+c)
			}
		}
	})
	p, _ := NewXLSXParser("")
	res := p.ParseWithResult(t.Context(), "multi-block.xlsx", data)
	if res.Err != nil {
		t.Fatalf("ParseWithResult: %v", res.Err)
	}
	text := spreadsheetText(res)
	if !strings.Contains(text, "<th>Code</th>") {
		t.Fatalf("first styled header must be kept, not demoted:\n%s", text)
	}
	if strings.Contains(text, "<th>H</th>") {
		t.Fatalf("repeated header of a later block must not be promoted:\n%s", text)
	}
}

// TestDetectHeaderRow_MergedHeaderOverWideBody covers a merged header whose
// merge masters make the row look narrow against a wider body: only three
// cells (A1:B1, C1:D1, E1:F1) sit over six text columns. The row must stay
// the header — a lone narrow row is a narrow header, not a metadata preamble,
// so the recovery scan must not promote the first data row.
func TestDetectHeaderRow_MergedHeaderOverWideBody(t *testing.T) {
	data := newTestXLSX(t, func(f *excelize.File) {
		bold := mustNewStyle(t, f, &excelize.Style{Font: &excelize.Font{Bold: true}})
		mustSetCell(t, f, "Sheet1", "A1", "Name")
		mustSetCell(t, f, "Sheet1", "C1", "Amount")
		mustSetCell(t, f, "Sheet1", "E1", "Date")
		mustMergeCell(t, f, "Sheet1", "A1", "B1")
		mustMergeCell(t, f, "Sheet1", "C1", "D1")
		mustMergeCell(t, f, "Sheet1", "E1", "F1")
		mustSetCellStyle(t, f, "Sheet1", "A1", "F1", bold)
		// Rows 2–10: six text columns of data.
		for r := 2; r <= 10; r++ {
			for c, v := range []string{"item", "cat", "bob", "x", "y", "z"} {
				mustSetCell(t, f, "Sheet1", cellRef(rune('A'+c), r), v)
			}
		}
	})
	p, _ := NewXLSXParser("")
	res := p.ParseWithResult(t.Context(), "merged-header.xlsx", data)
	if res.Err != nil {
		t.Fatalf("ParseWithResult: %v", res.Err)
	}
	text := spreadsheetText(res)
	if !strings.Contains(text, "<th") || !strings.Contains(text, "Name") {
		t.Fatalf("merged row-1 header must be kept:\n%s", text)
	}
	if strings.Contains(text, "<th>item</th>") {
		t.Fatalf("first data row must not be promoted to header:\n%s", text)
	}
}

// TestDetectHeaderRow_NarrowPlainHeaderOverWideBody covers a plain 3-column
// bold header over 6 columns of text data. Like the merged-header case the
// header row is narrower than the body, and the recovery scan must not
// promote the first data row.
func TestDetectHeaderRow_NarrowPlainHeaderOverWideBody(t *testing.T) {
	for _, merge := range [][2]string{{}, {"A2", "A3"}, {"B2", "C2"}} {
		t.Run(merge[0]+merge[1], func(t *testing.T) {
			data := newTestXLSX(t, func(f *excelize.File) {
				bold := mustNewStyle(t, f, &excelize.Style{Font: &excelize.Font{Bold: true}})
				for i, hdr := range []string{"Item", "Cat", "Bob"} {
					mustSetCell(t, f, "Sheet1", cellRef(rune('A'+i), 1), hdr)
				}
				mustSetCellStyle(t, f, "Sheet1", "A1", "C1", bold)
				for r := 2; r <= 10; r++ {
					for c, v := range []string{"item", "cat", "bob", "x", "y", "z"} {
						mustSetCell(t, f, "Sheet1", cellRef(rune('A'+c), r), v)
					}
				}
				if merge[0] != "" {
					if err := f.MergeCell("Sheet1", merge[0], merge[1]); err != nil {
						t.Fatal(err)
					}
				}
			})
			p, _ := NewXLSXParser("")
			res := p.ParseWithResult(t.Context(), "narrow-header.xlsx", data)
			if res.Err != nil {
				t.Fatalf("ParseWithResult: %v", res.Err)
			}
			text := spreadsheetText(res)
			if !strings.Contains(text, "<th>Item</th>") {
				t.Fatalf("narrow row-1 header must be kept:\n%s", text)
			}
			if strings.Contains(text, "<th>item</th>") {
				t.Fatalf("first data row must not be promoted to header:\n%s", text)
			}
		})
	}
}

// TestDetectHeaderRow_RecoveryRejectsHalfNumericRow aligns the recovery scan
// with the step-2 data-majority reject: a row whose non-empty cells are half
// numeric is data, not a header, and must not be promoted by the width scan.
func TestDetectHeaderRow_RecoveryRejectsHalfNumericRow(t *testing.T) {
	data := newTestXLSX(t, func(f *excelize.File) {
		bold := mustNewStyle(t, f, &excelize.Style{Font: &excelize.Font{Bold: true}})
		// Rows 1–3: narrow bold metadata block (defers row 1, needs ≥1 more
		// narrow row before recovery can fire).
		for r := 1; r <= 3; r++ {
			mustSetCell(t, f, "Sheet1", cellRef('A', r), "Meta")
			mustSetCell(t, f, "Sheet1", cellRef('B', r), "x")
			mustSetCellStyle(t, f, "Sheet1", cellRef('A', r), cellRef('B', r), bold)
		}
		// Row 4: body-width row, half text half numeric — data, not a header.
		for i, v := range []string{"a", "b", "c", "1", "2", "3"} {
			mustSetCell(t, f, "Sheet1", cellRef(rune('A'+i), 4), v)
		}
		// Rows 5–12: text data, body width.
		for r := 5; r <= 12; r++ {
			for c, v := range []string{"p", "q", "r", "s", "t", "u"} {
				mustSetCell(t, f, "Sheet1", cellRef(rune('A'+c), r), v)
			}
		}
	})
	p, _ := NewXLSXParser("")
	res := p.ParseWithResult(t.Context(), "half-numeric.xlsx", data)
	if res.Err != nil {
		t.Fatalf("ParseWithResult: %v", res.Err)
	}
	text := spreadsheetText(res)
	if strings.Contains(text, "<th>a</th>") {
		t.Fatalf("half-numeric row must not be promoted to header:\n%s", text)
	}
}

// TestDetectHeaderRow_TitlePlusInvisibleFillHeader pins the title-stub
// fallback: row 1 is a lone title cell and row 2 carries only excelize's
// default pattern fill (Fill.Type "pattern" with no pattern or color), which
// does not count as styled. The first text-majority row below the title is
// still the header — a lone title cell is never a column header.
func TestDetectHeaderRow_TitlePlusInvisibleFillHeader(t *testing.T) {
	data := newTestXLSX(t, func(f *excelize.File) {
		mustSetCell(t, f, "Sheet1", "A1", "Report Title")
		// Row 2: header text with only the default pattern fill — invisible.
		for i, hdr := range []string{"Name", "Category", "Owner"} {
			mustSetCell(t, f, "Sheet1", cellRef(rune('A'+i), 2), hdr)
		}
		fillOnly := mustNewStyle(t, f, &excelize.Style{
			Fill: excelize.Fill{Type: "pattern"},
		})
		mustSetCellStyle(t, f, "Sheet1", "A2", "C2", fillOnly)
		// Rows 3–8: unstyled data.
		for r := 3; r <= 8; r++ {
			for i, v := range []string{"alice", "eng", "bob"} {
				mustSetCell(t, f, "Sheet1", cellRef(rune('A'+i), r), v)
			}
		}
	})
	p, _ := NewXLSXParser("")
	res := p.ParseWithResult(t.Context(), "invisible-fill.xlsx", data)
	if res.Err != nil {
		t.Fatalf("ParseWithResult: %v", res.Err)
	}
	text := spreadsheetText(res)
	if !strings.Contains(text, "<th>Name</th><th>Category</th>") {
		t.Fatalf("title stub must yield to the first text-majority row:\n%s", text)
	}
	if strings.HasPrefix(spreadsheetHeaderText(res), "Report Title") {
		t.Fatalf("a lone title cell must not be treated as the header:\n%s", text)
	}
}

// TestPadRowToWidth asserts the single-row padder widens with empty strings,
// preserves existing cells, and never shrinks an already-wide row.
func TestPadRowToWidth(t *testing.T) {
	row := []string{"a", "b"}
	padRowToWidth(&row, 5)
	if len(row) != 5 {
		t.Fatalf("want len 5, got %d", len(row))
	}
	if row[0] != "a" || row[1] != "b" {
		t.Fatalf("original cells lost: %v", row)
	}
	for i := 2; i < 5; i++ {
		if row[i] != "" {
			t.Fatalf("pad cell %d want empty, got %q", i, row[i])
		}
	}
	// Never shrinks an already-wide row.
	padRowToWidth(&row, 2)
	if len(row) != 5 {
		t.Fatalf("must not shrink: want 5, got %d", len(row))
	}
}

// TestMedianRowWidth verifies the sampling helper.
func TestMedianRowWidth(t *testing.T) {
	// Kros-style: 5 narrow rows, then 14 wide rows.
	records := make([][]string, 20)
	records[0] = []string{"Title"}
	records[1] = []string{"Stavba:", "", "DSP MILLHAUS"}
	records[2] = []string{"Objednávateľ:"}
	records[3] = []string{"Zhotoviteľ:", "", "", "", "", "", "Spracoval:"}
	records[4] = []string{"Miesto:", "", "", "", "", "", "Dátum:"}
	for i := 5; i < 20; i++ {
		records[i] = []string{"SO01", "", "OBJEKT", "17234914", "689480", "17924395", "3584879"}
	}
	got := medianRowWidth(records)
	if got < 5 || got > 7 {
		t.Fatalf("medianRowWidth = %d, want 5..7 for Kros-style sheet", got)
	}

	// Narrow sheet: all 2-cell rows → median = 2.
	narrow := make([][]string, 10)
	for i := range narrow {
		narrow[i] = []string{"a", "b"}
	}
	if got := medianRowWidth(narrow); got != 2 {
		t.Fatalf("medianRowWidth(narrow) = %d, want 2", got)
	}

	// Too few rows → 0.
	if got := medianRowWidth([][]string{{"a"}, {"b"}}); got != 0 {
		t.Fatalf("medianRowWidth(tiny) = %d, want 0", got)
	}
}

// TestMergeExtentCol asserts the furthest merged column is reported as-is within
// the cap and clamped to maxMergeExtentCols beyond it (the memory guard).
func TestMergeExtentCol(t *testing.T) {
	if got := mergeExtentCol(nil); got != 0 {
		t.Fatalf("nil ranges: want 0, got %d", got)
	}
	if got := mergeExtentCol([]mergeRange{{1, 1, 3, 10}}); got != 10 {
		t.Fatalf("within cap: want 10, got %d", got)
	}
	if got := mergeExtentCol([]mergeRange{{1, 1, 1, 5000}}); got != maxMergeExtentCols {
		t.Fatalf("beyond cap: want %d, got %d", maxMergeExtentCols, got)
	}
}

func TestDetectHeaderRow_RecoveryCountsFilledCellsInMergedRows(t *testing.T) {
	f := excelize.NewFile()
	defer f.Close()
	bold, err := f.NewStyle(&excelize.Style{Font: &excelize.Font{Bold: true}})
	if err != nil {
		t.Fatal(err)
	}
	for r := 1; r <= 2; r++ {
		mustSetCell(t, f, "Sheet1", cellRef('A', r), "Project")
		mustSetCell(t, f, "Sheet1", cellRef('B', r), "Owner")
		if err := f.SetCellStyle("Sheet1", cellRef('A', r), cellRef('B', r), bold); err != nil {
			t.Fatal(err)
		}
	}
	for c, value := range []string{"item", "", "", "1", "2", "note"} {
		mustSetCell(t, f, "Sheet1", cellRef(rune('A'+c), 3), value)
	}
	if err := f.MergeCell("Sheet1", "A3", "C3"); err != nil {
		t.Fatal(err)
	}
	for r := 4; r <= 10; r++ {
		for c, value := range []string{"a", "b", "c", "d", "e", "f"} {
			mustSetCell(t, f, "Sheet1", cellRef(rune('A'+c), r), value)
		}
	}
	_, _, _, headerRow, _, _, _, err := readSpreadsheetRecords(f, "Sheet1")
	if err != nil {
		t.Fatal(err)
	}
	if headerRow != 1 {
		t.Fatalf("half-numeric merged data row was promoted to header %d, want fallback 1", headerRow)
	}
}

func TestDetectHeaderRow_MergedFirstRowNeedsHeaderEvidence(t *testing.T) {
	for _, tc := range []struct {
		name       string
		mergeEnd   string
		styled     bool
		numeric    bool
		wantHeader int
	}{
		{name: "merged header over text data", mergeEnd: "C1", wantHeader: 1},
		{name: "ambiguous merged title over text rows", mergeEnd: "F1", wantHeader: 1},
		{name: "merged title over styled header", mergeEnd: "F1", styled: true, wantHeader: 2},
		{name: "merged title over numeric contrast", mergeEnd: "F1", numeric: true, wantHeader: 2},
		{name: "unmerged title over text header", wantHeader: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := excelize.NewFile()
			defer f.Close()
			mustSetCell(t, f, "Sheet1", "A1", "Group")
			if tc.mergeEnd != "" {
				if err := f.MergeCell("Sheet1", "A1", tc.mergeEnd); err != nil {
					t.Fatal(err)
				}
			}
			for c, value := range []string{"Name", "Quantity", "Cost"} {
				mustSetCell(t, f, "Sheet1", cellRef(rune('A'+c), 2), value)
			}
			if tc.styled {
				style, err := f.NewStyle(&excelize.Style{Font: &excelize.Font{Bold: true}})
				if err != nil {
					t.Fatal(err)
				}
				if err := f.SetCellStyle("Sheet1", "A2", "C2", style); err != nil {
					t.Fatal(err)
				}
			}
			for r := 3; r <= 8; r++ {
				values := []string{"Widget", "Blue", "Small"}
				if tc.numeric {
					values = []string{"Widget", "2", "50"}
				}
				for c, value := range values {
					mustSetCell(t, f, "Sheet1", cellRef(rune('A'+c), r), value)
				}
			}
			_, _, _, headerRow, _, _, _, err := readSpreadsheetRecords(f, "Sheet1")
			if err != nil {
				t.Fatal(err)
			}
			if headerRow != tc.wantHeader {
				t.Fatalf("header row = %d, want %d", headerRow, tc.wantHeader)
			}
		})
	}
}

func TestXLSXParser_NarrowTablesDoNotEmitFormChunks(t *testing.T) {
	for _, header := range [][]string{{"Item", "Qty"}, {"Item", "Qty", "Cost"}} {
		t.Run(strconv.Itoa(len(header))+" columns", func(t *testing.T) {
			data := newTestXLSX(t, func(f *excelize.File) {
				for c, value := range header {
					mustSetCell(t, f, "Sheet1", cellRef(rune('A'+c), 1), value)
				}
				for r := 2; r <= 6; r++ {
					for c, value := range []string{"Widget", "2", "50"}[:len(header)] {
						mustSetCell(t, f, "Sheet1", cellRef(rune('A'+c), r), value)
					}
				}
			})
			p, _ := NewXLSXParser("")
			res := p.ParseWithResult(t.Context(), "table.xlsx", data)
			if res.Err != nil {
				t.Fatal(res.Err)
			}
			for _, item := range res.JSON {
				text, _ := item.ToMap()["text"].(string)
				if strings.HasPrefix(text, "Sheet:") {
					t.Fatalf("ordinary table emitted a form chunk: %s", text)
				}
			}
			if !strings.Contains(spreadsheetText(res), "<th>Item</th><th>Qty</th>") {
				t.Fatal("ordinary table lost its headers")
			}
		})
	}
}

// TestIsFormSheet verifies the form-sheet detection heuristic.
func TestIsFormSheet(t *testing.T) {
	// Kros cover sheet: 30 rows, most with 1-2 cells.
	form := make([][]string, 30)
	form[0] = []string{""}
	form[1] = []string{"", "", "", "KRYCÍ LIST ROZPOČTU"}
	form[2] = []string{"", "", "", "Stavba:"}
	form[3] = []string{"", "", "", "", "DSP Millhaus"}
	form[4] = []string{"", "", "", "Objekt:"}
	form[5] = []string{"", "", "", "", "SO01 - BYTOVÝ OBJEKT"}
	form[6] = []string{"", "", "", "Časť:"}
	form[7] = []string{"", "", "", "", "E1.2 - Statika"}
	for i := 8; i < 25; i++ {
		if i%3 == 0 {
			form[i] = []string{"", "", "", "Label:", "", "", "", "", "", "12345"}
		} else {
			form[i] = []string{"", "", "", "", "text value"}
		}
	}
	form[25] = []string{"", "", "", "Cena bez DPH", "", "", "", "", "", "5391273.95"}
	form[26] = []string{"", "", "", "Cena s DPH", "", "", "", "", "", "6469528.74"}
	for i := 27; i < 30; i++ {
		form[i] = []string{""}
	}
	if !isFormSheet(form, 1) {
		t.Fatal("Kros cover sheet should be detected as form")
	}

	// Regular table: 20 rows with 7 cells each.
	table := make([][]string, 20)
	table[0] = []string{"Kód", "", "Zákazka", "ZRN", "VRN", "Cena bez DPH", "DPH"}
	for i := 1; i < 20; i++ {
		table[i] = []string{"SO01", "", "OBJEKT", "17234914", "689480", "17924395", "3584879"}
	}
	if isFormSheet(table, 1) {
		t.Fatal("regular table should NOT be detected as form")
	}

	// Hybrid sheet: 30-row form prefix followed by 80 wide rows (like E1.2).
	hybrid := make([][]string, 110)
	for i := 0; i < 30; i++ {
		if i%4 == 0 {
			hybrid[i] = []string{"", "", "", "label", "", "", "", "", "", "12345"}
		} else {
			hybrid[i] = []string{"", "", "", "label", "", "", "", "", "", "value"}
		}
	}
	for i := 30; i < 110; i++ {
		hybrid[i] = make([]string, 29)
		for j := range hybrid[i] {
			hybrid[i][j] = "data"
		}
	}
	if !isFormSheet(hybrid, 1) {
		t.Fatal("hybrid sheet (form prefix + table body) should be detected as form")
	}

	// Too few rows.
	if isFormSheet([][]string{{"a"}, {"b"}}, 1) {
		t.Fatal("tiny sheet should not be form")
	}
}

// TestRenderFormSheetKV verifies KV extraction from a Kros cover sheet.
func TestRenderFormSheetKVPairsStayInCellOrder(t *testing.T) {
	for _, row := range [][]string{
		{"Cena", "100", "DPH", "20"},
		{"Cena", "100", "DPH"},
		{"Cena", "bez DPH", "100"},
	} {
		text := renderFormSheetKV("form", [][]string{row})
		if !strings.Contains(text, "Cena: 100") && !strings.Contains(text, "Cena bez DPH: 100") {
			t.Fatalf("missing ordered price pair for %v: %s", row, text)
		}
		if len(row) == 4 && !strings.Contains(text, "DPH: 20") {
			t.Fatalf("missing tax pair: %s", text)
		}
		if strings.Contains(text, "Cena DPH:") {
			t.Fatalf("labels from separate pairs combined: %s", text)
		}
	}
}

func TestRenderFormSheetKV(t *testing.T) {
	rows := [][]string{
		{""},
		{"", "", "", "KRYCÍ LIST ROZPOČTU"},
		{"", "", "", "Stavba:"},
		{"", "", "", "", "DSP Millhaus"},
		{"", "", "", "Časť:"},
		{"", "", "", "", "E1.2 - Statika"},
		{""},
		{"", "", "", "Náklady z rozpočtu", "", "", "", "", "", "5183917.256"},
		{"", "", "", "Cena bez DPH", "", "", "", "", "", "5391273.95"},
		{"", "", "", "Cena s DPH", "", "", "", "", "", "6469528.74"},
	}
	text := renderFormSheetKV("E1.2 - Statika", rows)
	if !strings.Contains(text, "Sheet: E1.2 - Statika") {
		t.Fatalf("missing sheet name in KV text:\n%s", text)
	}
	if !strings.Contains(text, "Cena bez DPH: 5391273.95") {
		t.Fatalf("missing KV pair in text:\n%s", text)
	}
	if !strings.Contains(text, "Cena s DPH: 6469528.74") {
		t.Fatalf("missing KV pair in text:\n%s", text)
	}
	if !strings.Contains(text, "Náklady z rozpočtu: 5183917.256") {
		t.Fatalf("missing KV pair in text:\n%s", text)
	}
	if !strings.Contains(text, "DSP Millhaus") {
		t.Fatalf("missing metadata in text:\n%s", text)
	}

	// Wide mixed-table rows inside the form prefix must be skipped, not break
	// extraction of the following narrow form rows.
	rowsWithWide := [][]string{
		{"label", "1"},
		{"a", "b", "c", "d", "e"},
		{"other label", "2"},
	}
	text2 := renderFormSheetKV("wide-mixed", rowsWithWide)
	if strings.Contains(text2, "a: b") {
		t.Fatalf("wide mixed-table row should be skipped:\n%s", text2)
	}
	if !strings.Contains(text2, "other label: 2") {
		t.Fatalf("narrow row after wide row should still be extracted:\n%s", text2)
	}
}

// TestXLSXParser_FormSheetEmitsKVChunk verifies that a form-style sheet
// emits an additional text KV chunk alongside the regular HTML table chunk.
func TestXLSXParser_FormSheetCleansCellsBeforeClassification(t *testing.T) {
	data := newTestXLSX(t, func(f *excelize.File) {
		for r := 1; r <= 6; r++ {
			for c, value := range []string{"\ufeffCena\u200b", "100", "\u200b", "\ufeff"} {
				mustSetCell(t, f, "Sheet1", cellRef(rune('A'+c), r), value)
			}
		}
	})
	p, _ := NewXLSXParser("")
	res := p.ParseWithResult(t.Context(), "form.xlsx", data)
	if res.Err != nil {
		t.Fatal(res.Err)
	}
	for _, item := range res.JSON {
		text, _ := item.ToMap()["text"].(string)
		if strings.HasPrefix(text, "Sheet: Sheet1\n") {
			if !strings.Contains(text, "Cena: 100") || strings.ContainsAny(text, "\u200b\ufeff") {
				t.Fatalf("unclean form chunk: %q", text)
			}
			return
		}
	}
	t.Fatal("cleaned form sheet did not emit a KV chunk")
}

func TestXLSXParser_FormSheetEmitsKVChunk(t *testing.T) {
	data := newTestXLSX(t, func(f *excelize.File) {
		sheet := "E1.2 - Statika"
		idx, err := f.NewSheet(sheet)
		if err != nil {
			t.Fatalf("NewSheet: %v", err)
		}
		f.SetActiveSheet(idx)
		// Fill a form-style sheet with sparse label-value pairs.
		mustSetCell(t, f, sheet, "D2", "KRYCÍ LIST ROZPOČTU")
		mustSetCell(t, f, sheet, "D4", "Stavba:")
		mustSetCell(t, f, sheet, "E5", "DSP Millhaus")
		mustSetCell(t, f, sheet, "D6", "Časť:")
		mustSetCell(t, f, sheet, "E7", "E1.2 - Statika")
		mustSetCell(t, f, sheet, "D8", "Objednávateľ:")
		mustSetCell(t, f, sheet, "D9", "Projektant:")
		mustSetCell(t, f, sheet, "D10", "Zhotoviteľ:")
		mustSetCell(t, f, sheet, "D11", "Spracovateľ:")
		mustSetCell(t, f, sheet, "D12", "Poznámka:")
		mustSetCell(t, f, sheet, "D14", "Náklady z rozpočtu")
		mustSetCell(t, f, sheet, "J14", 5183917.256)
		mustSetCell(t, f, sheet, "D15", "Ostatné náklady")
		mustSetCell(t, f, sheet, "J15", 207356.69)
		mustSetCell(t, f, sheet, "D16", "Cena bez DPH")
		mustSetCell(t, f, sheet, "J16", 5391273.95)
		mustSetCell(t, f, sheet, "D18", "Cena s DPH")
		mustSetCell(t, f, sheet, "J18", 6469528.74)
		// Pad to enough rows so isFormSheet triggers (>= 6 rows).
		for r := 19; r <= 30; r++ {
			mustSetCell(t, f, sheet, cellRef('D', r), "padding")
		}
	})
	p, _ := NewXLSXParser("")
	res := p.ParseWithResult(t.Context(), "budget.xlsx", data)
	if res.Err != nil {
		t.Fatalf("ParseWithResult: %v", res.Err)
	}
	// Should have at least 2 items for the form sheet: HTML table + KV text.
	// (Sheet1 is empty so yields nothing.)
	var htmlCount, kvCount int
	for _, docItem := range res.JSON {
		item := docItem.ToMap()
		text, _ := item["text"].(string)
		if strings.Contains(text, "<table>") {
			htmlCount++
		}
		if strings.Contains(text, "Sheet: E1.2 - Statika") && strings.Contains(text, "Cena bez DPH: 5391273.95") {
			kvCount++
			if item["sheet"] != "E1.2 - Statika" {
				t.Errorf("KV item sheet = %v, want E1.2 - Statika", item["sheet"])
			}
		}
	}
	if kvCount == 0 {
		var texts []string
		for _, docItem := range res.JSON {
			text, _ := docItem.ToMap()["text"].(string)
			texts = append(texts, text[:min(len(text), 200)])
		}
		t.Fatalf("no KV chunk found for form sheet, items:\n%v", texts)
	}
}

// TestXLSXParser_EmptySheet asserts an empty sheet yields no parser items.
func TestXLSXParser_EmptySheet(t *testing.T) {
	// excelize.NewFile yields a single empty "Sheet1".
	data := newTestXLSX(t, func(f *excelize.File) {})
	p, _ := NewXLSXParser("")
	res := p.ParseWithResult(t.Context(), "t.xlsx", data)
	if res.Err != nil {
		t.Fatalf("ParseWithResult: %v", res.Err)
	}
	if len(res.JSON) != 0 {
		t.Fatalf("empty sheet must yield empty JSON, got:\n%v", res.JSON)
	}
}

// TestDetectHeaderRow_BlankRowBreaksRecovery pins the recovery gate: a blank
// row inside a candidate metadata block ends the run, so a narrow styled row
// above a blank row is the header — the scan must not continue past it and
// promote the first body-width row.
func TestDetectHeaderRow_BlankRowBreaksRecovery(t *testing.T) {
	data := newTestXLSX(t, func(f *excelize.File) {
		bold := mustNewStyle(t, f, &excelize.Style{Font: &excelize.Font{Bold: true}})
		for i, hdr := range []string{"Item", "Cat", "Bob"} {
			mustSetCell(t, f, "Sheet1", cellRef(rune('A'+i), 1), hdr)
		}
		mustSetCellStyle(t, f, "Sheet1", "A1", "C1", bold)
		// Row 2 intentionally left blank.
		for r := 3; r <= 12; r++ {
			for c, v := range []string{"item", "cat", "bob", "x", "y", "z"} {
				mustSetCell(t, f, "Sheet1", cellRef(rune('A'+c), r), v)
			}
		}
	})
	p, _ := NewXLSXParser("")
	res := p.ParseWithResult(t.Context(), "blank-row.xlsx", data)
	if res.Err != nil {
		t.Fatalf("ParseWithResult: %v", res.Err)
	}
	text := spreadsheetText(res)
	if !strings.Contains(text, "<th>Item</th>") {
		t.Fatalf("narrow row-1 header before a blank row must be kept:\n%s", text)
	}
	if strings.Contains(text, "<th>item</th>") {
		t.Fatalf("first data row must not be promoted to header:\n%s", text)
	}
}

// TestDetectHeaderRow_MergedHeaderBelowMetadata pins merge-aware recovery:
// a single metadata row is ambiguous, while two narrow metadata rows allow
// recovery of a merged header — merge extents count toward the row width.
func TestDetectHeaderRow_MergedHeaderBelowMetadata(t *testing.T) {
	for _, metadataRows := range []int{1, 2} {
		t.Run([]string{"", "single", "block"}[metadataRows], func(t *testing.T) {
			data := newTestXLSX(t, func(f *excelize.File) {
				bold := mustNewStyle(t, f, &excelize.Style{Font: &excelize.Font{Bold: true}})
				for r := 1; r <= metadataRows; r++ {
					mustSetCell(t, f, "Sheet1", cellRef('A', r), "Stavba:")
					mustSetCell(t, f, "Sheet1", cellRef('B', r), "DSP MILLHAUS")
					mustSetCellStyle(t, f, "Sheet1", cellRef('A', r), cellRef('B', r), bold)
				}
				headerRow := metadataRows + 1
				for i, hdr := range []string{"Item", "Cat", "Bob", "x", "y", "z"} {
					mustSetCell(t, f, "Sheet1", cellRef(rune('A'+i), headerRow), hdr)
				}
				for _, pair := range [][2]rune{{'A', 'B'}, {'C', 'D'}, {'E', 'F'}} {
					if err := f.MergeCell("Sheet1", cellRef(pair[0], headerRow), cellRef(pair[1], headerRow)); err != nil {
						t.Fatalf("merge: %v", err)
					}
				}
				for r := headerRow + 1; r <= 12; r++ {
					for c, v := range []string{"item", "cat", "bob", "x", "y", "z"} {
						mustSetCell(t, f, "Sheet1", cellRef(rune('A'+c), r), v)
					}
				}
			})
			p, _ := NewXLSXParser("")
			res := p.ParseWithResult(t.Context(), "merged-below-metadata.xlsx", data)
			if res.Err != nil {
				t.Fatalf("ParseWithResult: %v", res.Err)
			}
			text := spreadsheetText(res)
			if metadataRows == 1 {
				if !strings.Contains(text, "<th>Stavba:</th>") || strings.Contains(text, "<th colspan=\"2\">Item</th>") {
					t.Fatalf("single metadata row must retain the conservative fallback:\n%s", text)
				}
			} else if !strings.Contains(text, "<th colspan=\"2\">Item</th>") {
				t.Fatalf("merged header below a metadata block must be recovered:\n%s", text)
			}
			if strings.Contains(text, "<th>item</th>") {
				t.Fatalf("first data row must not be promoted to header:\n%s", text)
			}
		})
	}
}

func TestAxisToRCAbsoluteReferences(t *testing.T) {
	cases := []struct {
		axis     string
		row, col int
	}{
		{"A1", 1, 1},
		{"$A$1", 1, 1},
		{"$B2", 2, 2},
		{"A$5", 5, 1},
		{"$AA$10", 10, 27},
		{"$XFD$1048576", 1_048_576, 16_384},
	}
	for _, tc := range cases {
		row, col := axisToRC(tc.axis)
		if row != tc.row || col != tc.col {
			t.Errorf("axisToRC(%q) = (%d, %d), want (%d, %d)", tc.axis, row, col, tc.row, tc.col)
		}
	}
	if got := rangeTopRow("$A$5:$D$20"); got != 5 {
		t.Errorf("rangeTopRow(%q) = %d, want 5", "$A$5:$D$20", got)
	}
	for _, axis := range []string{
		"A$$1",
		"$A$$1",
		"A$1$",
		"$A1$",
		"A $1",
		"A0",
		"$A$0",
		"XFE2",
		"A1048577",
		"ZZZZZZZZZZZZZZZZZZZZ1",
	} {
		if row, col := axisToRC(axis); row != 0 || col != 0 {
			t.Errorf("axisToRC(%q) = (%d, %d), want malformed", axis, row, col)
		}
	}
}

func TestXLSXParserPreservesTitleBeforeHeader(t *testing.T) {
	data := newTestXLSX(t, func(f *excelize.File) {
		mustSetCell(t, f, "Sheet1", "A1", "角色岗位对照表")
		mustMergeCell(t, f, "Sheet1", "A1", "C1")
		for i, value := range []string{"序号", "流程中角色", "对应岗位"} {
			mustSetCell(t, f, "Sheet1", cellAxis(2, i+1), value)
		}
		mustSetCell(t, f, "Sheet1", "A3", "1")
		mustSetCell(t, f, "Sheet1", "B3", "销售代表")
		mustSetCell(t, f, "Sheet1", "C3", "销售经理")
	})
	p, _ := NewXLSXParser("")
	res := p.ParseWithResult(t.Context(), "roles.xlsx", data)
	if res.Err != nil {
		t.Fatal(res.Err)
	}
	item := res.JSON[0].ToMap()
	td := item["table"].(*entity.TableData)
	if td.Grid[0][0].Text != "角色岗位对照表" || td.Grid[1][0].Text != "序号" || td.Grid[2][1].Text != "销售代表" {
		t.Fatalf("worksheet rows reordered: %+v", td.Grid)
	}
	if td.Grid[0][0].ColSpan != 3 {
		t.Fatalf("title lost merge: %+v", td.Grid[0])
	}
	for i, pos := range item["positions"].([][]float64) {
		if pos[1] != float64(i+1) {
			t.Fatalf("position %d = %v", i, pos)
		}
	}
}

func TestDetectHeaderRow_TableRangeMustFitRows(t *testing.T) {
	f := excelize.NewFile()
	defer f.Close()
	records := [][]string{{"Name", "Count"}, {"Alice", "1"}, {"Bob", "2"}}
	tables := []excelize.Table{{Range: "$A$2:$B$3"}}
	if got := detectHeaderRow(f, "Sheet1", records, tables, nil); got != 2 {
		t.Fatalf("valid table top row: got %d, want 2", got)
	}

	tables[0].Range = "$A$5:$B$8"
	if got := detectHeaderRow(f, "Sheet1", records, tables, nil); got != 1 {
		t.Fatalf("out-of-range table top row: got %d, want fallback 1", got)
	}
}

func TestCanonicalTableCapsMergedTitleWidth(t *testing.T) {
	td := buildCanonicalTable(3, []string{"", "Name"}, []spreadsheetSegmentRow{
		{rowNum: 1, cells: []string{"Title"}},
		{rowNum: 2},
	}, []mergeRange{{sr: 1, sc: 1, er: 3, ec: 16384}}, "Sheet1")
	if len(td.Grid[0]) > 1000 || td.Grid[0][0].Text != "Title" || td.Grid[0][0].RowSpan != 3 {
		t.Fatalf("merged title lost geometry or exceeded HTML span limit: %+v", td.Grid[0])
	}
}

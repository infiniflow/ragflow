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
	"fmt"
	"strings"
	"testing"

	"golang.org/x/text/encoding/simplifiedchinese"
)

func TestCSVParser_EmitsSpreadsheetRows(t *testing.T) {
	csvData := []byte("Name,Age,City\nAlice,30,New York\nBob,25,San Francisco\n")
	p := NewCSVParser()

	res := p.ParseWithResult(context.Background(), "test.csv", csvData)
	if res.Err != nil {
		t.Fatalf("ParseWithResult failed: %v", res.Err)
	}

	// Default output format is "json"
	if !res.Produced() {
		t.Fatalf("res.produced = %t, want true", res.Produced())
	}

	// One wire shape: the whole sheet is one segmented HTML table item.
	if len(res.JSON) != 1 {
		t.Fatalf("len(res.JSON) = %d, want one HTML table item", len(res.JSON))
	}
	item := res.JSON[0].ToMap()
	if item["doc_type_kwd"] != "table" {
		t.Fatalf("item doc_type_kwd = %v, want table", item["doc_type_kwd"])
	}
	wantText := "<table><caption>Data</caption>\n" +
		"<tr><th>Name</th><th>Age</th><th>City</th></tr>\n" +
		"<tr><td>Alice</td><td>30</td><td>New York</td></tr>\n" +
		"<tr><td>Bob</td><td>25</td><td>San Francisco</td></tr>\n" +
		"</table>\n"
	if rendered := tableItemHTML(t, item); rendered != wantText {
		t.Errorf("table HTML = %q, want %q", rendered, wantText)
	}
	if item["sheet"] != "Data" || item["sheet_index"] != 1 {
		t.Errorf("sheet metadata = %#v", item)
	}
	positions, ok := item["positions"].([][]float64)
	if !ok {
		t.Fatalf("item positions invalid: %T", item["positions"])
	}
	// Row-aligned matrix: one tuple per <tr> in markup order, header first.
	if len(positions) != 3 {
		t.Fatalf("len(positions) = %d, want 3 (one per <tr>)", len(positions))
	}
	for i, want := range [][]float64{{1, 1, 1, 1, 3}, {1, 2, 2, 1, 3}, {1, 3, 3, 1, 3}} {
		for j := range want {
			if positions[i][j] != want[j] {
				t.Errorf("positions[%d] = %v, want %v", i, positions[i], want)
				break
			}
		}
	}
}

// Excel's "CSV UTF-8" export starts with a BOM; it must not become part of
// the first column name.
func TestCSVParser_UTF8BOM(t *testing.T) {
	res := NewCSVParser().ParseWithResult(context.Background(), "bom.csv", []byte("\xef\xbb\xbfName,Age\nAlice,30\n"))
	if res.Err != nil {
		t.Fatalf("ParseWithResult failed: %v", res.Err)
	}
	if len(res.JSON) != 1 {
		t.Fatalf("items = %#v, want one table item", res.JSON)
	}
	text := tableItemHTML(t, res.JSON[0].ToMap())
	if !strings.Contains(text, "<tr><th>Name</th><th>Age</th></tr>") {
		t.Errorf("header row = %q", text)
	}
}

func TestCSVParser_ConfigureproducedJSON(t *testing.T) {
	csvData := []byte("col1,col2\nval1,val2\n")
	p := NewCSVParser()

	res := p.ParseWithResult(context.Background(), "test.csv", csvData)
	if res.Err != nil {
		t.Fatalf("ParseWithResult failed: %v", res.Err)
	}

	if !res.Produced() {
		t.Fatalf("res.produced = %t, want true", res.Produced())
	}
	if len(res.JSON) != 1 {
		t.Fatalf("len(res.JSON) = %d, want one HTML table item", len(res.JSON))
	}
	if res.JSON[0].ToMap()["doc_type_kwd"] != "table" {
		t.Fatalf("doc_type_kwd = %v, want table", res.JSON[0].ToMap()["doc_type_kwd"])
	}
	if positions := res.JSON[0].ToMap()["positions"].([][]float64); len(positions) != 2 {
		t.Fatalf("len(positions) = %d, want one tuple per <tr>", len(positions))
	}
}

func TestCSVParser_EmptyTSVKeepsItsFormat(t *testing.T) {
	res := NewCSVParser().ParseWithResult(t.Context(), "empty.TsV", []byte(" \t\r\n"))
	if res.Err != nil || len(res.JSON) != 0 || res.File["format"] != "tsv" {
		t.Fatalf("empty TSV: file=%v items=%d err=%v", res.File, len(res.JSON), res.Err)
	}
}

func TestCSVParser_TSVUsesTabsWhenRowsHaveDifferentWidths(t *testing.T) {
	data := "term,alias\toptional\tdefinition\r\n" +
		"RAG,search\t\t\"Paris, France\"\r\n" +
		"LLM,model\tshort\r\n"
	res := NewCSVParser().ParseWithResult(t.Context(), "glossary.TSV", []byte(data))
	if res.Err != nil || len(res.JSON) != 1 {
		t.Fatalf("got %d table items, err %v", len(res.JSON), res.Err)
	}
	table := tableItemHTML(t, res.JSON[0].ToMap())
	for _, row := range []string{
		"<th>term,alias</th><th>optional</th><th>definition</th>",
		"<td>RAG,search</td><td></td><td>Paris, France</td>",
		"<td>LLM,model</td><td>short</td>",
	} {
		if !strings.Contains(table, row) {
			t.Errorf("missing cells %q in %s", row, table)
		}
	}
}

func TestCSVParser_EmptyContent(t *testing.T) {
	p := NewCSVParser()

	res := p.ParseWithResult(context.Background(), "empty.csv", []byte("   \n\n  "))
	if res.Err != nil {
		t.Fatalf("ParseWithResult failed: %v", res.Err)
	}

	if !res.Produced() {
		t.Fatalf("res.produced = %t, want true", res.Produced())
	}
	if len(res.JSON) != 0 {
		t.Fatalf("len(res.JSON) = %d, want 0", len(res.JSON))
	}
}

func TestCSVParser_PreservesEveryDataRow(t *testing.T) {
	// Header + 4 data rows; GeneralChunker owns any later token merge.
	csvData := []byte("Header\nr1\nr2\nr3\nr4\n")
	p := NewCSVParser()
	res := p.ParseWithResult(context.Background(), "chunked.csv", csvData)
	if res.Err != nil {
		t.Fatalf("ParseWithResult failed: %v", res.Err)
	}

	if len(res.JSON) != 1 {
		t.Fatalf("len(res.JSON) = %d, want one HTML table item", len(res.JSON))
	}
	positions := res.JSON[0].ToMap()["positions"].([][]float64)
	if len(positions) != 5 {
		t.Fatalf("len(positions) = %d, want one tuple per <tr> (header plus four rows)", len(positions))
	}
	for i, pos := range positions[1:] {
		wantRow := float64(i + 2)
		if pos[1] != wantRow || pos[2] != wantRow {
			t.Errorf("row %d position = [%v, %v], want [%v, %v]", i, pos[1], pos[2], wantRow, wantRow)
		}
	}
}

func TestCSVParserKeepsVariableRowWidths(t *testing.T) {
	item, text := parseCSVTable(t, "mixed.csv", "Question,Answer\nQ1,A1\nQ2,A2,extra\n")
	if !strings.Contains(text, "<tr><td>Q1</td><td>A1</td></tr>") ||
		!strings.Contains(text, "<tr><td>Q2</td><td>A2</td><td>extra</td></tr>") {
		t.Fatalf("row widths not preserved in markup: %q", text)
	}
	positions := item.ToMap()["positions"].([][]float64)
	// Per-row column ranges: Q1 row spans cols 1-2, Q2 row spans 1-3.
	if len(positions) != 3 || positions[1][4] != 2 || positions[2][4] != 3 {
		t.Fatalf("position matrix lost per-row widths: %v", positions)
	}
}

func TestCSVParser_ReadsTheSeparatorTheFileWasWrittenWith(t *testing.T) {
	// A semicolon, tab or pipe separated .csv used to come out as one column
	// holding the whole line.
	for _, sep := range []string{",", ";", "\t", "|"} {
		data := []byte("Name" + sep + "Region" + sep + "Units\nWidget" + sep + "EU" + sep + "12\n")
		res := NewCSVParser().ParseWithResult(context.Background(), "export.csv", data)
		if res.Err != nil {
			t.Fatalf("separator %q: ParseWithResult failed: %v", sep, res.Err)
		}
		if len(res.JSON) != 1 {
			t.Fatalf("separator %q: items = %d, want one HTML table item", sep, len(res.JSON))
		}
		text := tableItemHTML(t, res.JSON[0].ToMap())
		if !strings.Contains(text, "<tr><th>Name</th><th>Region</th><th>Units</th></tr>") ||
			!strings.Contains(text, "<tr><td>Widget</td><td>EU</td><td>12</td></tr>") {
			t.Errorf("separator %q: row not split into three columns: %q", sep, text)
		}
	}
}

func TestCSVParser_DetectsRaggedDelimiter(t *testing.T) {
	item, text := parseCSVTable(t, "export.csv", "Name;Region;Units\nWidget;EU;12\nCable;US\n")
	if !strings.Contains(text, "<tr><td>Widget</td><td>EU</td><td>12</td></tr>") ||
		!strings.Contains(text, "<tr><td>Cable</td><td>US</td><td></td></tr>") {
		t.Fatalf("semicolon-separated cells not preserved in markup: %q", text)
	}
	if !item.Table.Grid[2][2].Padding {
		t.Fatal("missing third field was not marked as padding")
	}
}

func parseCSVTable(t *testing.T, filename, data string) (TableItem, string) {
	t.Helper()
	res := NewCSVParser().ParseWithResult(t.Context(), filename, []byte(data))
	if res.Err != nil {
		t.Fatal(res.Err)
	}
	if len(res.JSON) != 1 {
		t.Fatalf("items = %d, want one HTML table item", len(res.JSON))
	}
	item, ok := res.JSON[0].(TableItem)
	if !ok {
		t.Fatalf("item = %T, want TableItem", res.JSON[0])
	}
	return item, tableItemHTML(t, item.ToMap())
}

func TestDetectCSVDelimiter(t *testing.T) {
	raggedQuotedComma := "Name,\"Tags (a;b;c)\",Note\nWidget,\"red;blue;green;yellow\",new\nCable,\"red;blue;green\"\n"
	cases := []struct {
		name string
		text string
		want rune
	}{
		{"comma inside a sentence", "Name;Note\nWidget;Red, blue and green\nCable;Short\n", ';'},
		{"semicolon inside a quoted field", "Name,Note\nWidget,\"a;b\"\nCable,\"c;d;e\"\n", ','},
		{"single column", "Name\nWidget\nCable\n", ','},
		{"whitespace-only row", "Name;Region\n   \nWidget;EU\n", ';'},
		{"whitespace-only lines before the header", strings.Repeat("  \n", csvSampleRows) + "Name;Region\nWidget;EU\n", ';'},
		{"rows disagree under every separator", "Name,Note\nWidget\n", ','},
		{"ragged tab separated", "Name\tRegion\tUnits\nWidget\tEU\t12\nCable\tUS\n", '\t'},
		{"ragged pipe separated", "Name|Region|Units\nWidget|EU|12\nCable|US\n", '|'},
		{"ragged separators inside comma fields", "Name,Region;Units;Note\nWidget,EU;12;new;flag\nCable,US;7;old\n", ','},
		{"semicolons inside ragged quoted comma fields", raggedQuotedComma, ','},
		{"consistent false delimiter inside ragged quoted comma fields", "Name,\"Tags (a;b)\",Note\nWidget,\"red;blue\",\"new\"\nCable,\"green;yellow\"\n", ','},
		{"sample ends inside a quoted ragged comma field", raggedQuotedComma + "Extra,\"" + strings.Repeat("x", csvSampleBytes) + "\",tail\n", ','},
		{"commas inside ragged quoted semicolon fields", "Name;\"Tags (a,b,c)\";Note\nWidget;\"red,blue,green,yellow\";new\nCable;\"red,blue,green\"\n", ';'},
		{"ragged semicolon with a bare quote", "Name;Region;Units\nWidget;EU;12\"\nCable;US\n", ';'},
		{"occasional punctuation in single-column text", "Name\nWidget; blue and green\nCable; red; black\n", ','},
	}
	for _, tc := range cases {
		if got := detectCSVDelimiter(tc.text); got != tc.want {
			t.Errorf("%s: detectCSVDelimiter = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestDetectCSVDelimiter_LeavesOutTheRowTheSampleCutsShort(t *testing.T) {
	// The sample ends right after "Cable;E", so its last row has two fields
	// where the complete rows have three.
	header := "Name;Region;Units\n"
	filler := "Widget;EU;" + strings.Repeat("9", csvSampleBytes-len(header)-len("Widget;EU;\nCable;E")) + "\n"
	text := header + filler + "Cable;EU;12\n"
	if !strings.HasSuffix(text[:csvSampleBytes], "\nCable;E") {
		t.Fatalf("sample does not end inside the third row: %q", text[csvSampleBytes-12:csvSampleBytes])
	}
	if got := detectCSVDelimiter(text); got != ';' {
		t.Errorf("detectCSVDelimiter = %q, want ';'", got)
	}
}

func TestDetectCSVDelimiter_LeavesOutTheLastSampledRowWhenTheCutEndsIt(t *testing.T) {
	// csvSampleRows rows fit in the sample only because the last of them is
	// cut short: "18;xxx" has two fields where the others have three.
	cell := strings.Repeat("x", 3600)
	var b strings.Builder
	b.WriteString("a;b;c\n")
	for i := 0; i < 40; i++ {
		fmt.Fprintf(&b, "%d;%s;end\n", i, cell)
	}
	text := b.String()
	if n := strings.Count(text[:csvSampleBytes], "\n"); n != csvSampleRows-1 {
		t.Fatalf("sample holds %d complete rows, want %d", n, csvSampleRows-1)
	}
	if got := detectCSVDelimiter(text); got != ';' {
		t.Errorf("detectCSVDelimiter = %q, want ';'", got)
	}
}

func TestCSVParser_KeepsAnEmptyTabSeparatedField(t *testing.T) {
	// Trimming leading space would also trim the tab after "Widget", leaving
	// the row a field short of its header, and the tab would lose to the comma.
	data := []byte("Name\tRegion\tUnits\nWidget\t\t12\n")
	res := NewCSVParser().ParseWithResult(context.Background(), "export.csv", data)
	if res.Err != nil {
		t.Fatalf("ParseWithResult failed: %v", res.Err)
	}
	if len(res.JSON) != 1 {
		t.Fatalf("items = %d, want one HTML table item", len(res.JSON))
	}
	text := tableItemHTML(t, res.JSON[0].ToMap())
	if !strings.Contains(text, "<tr><td>Widget</td><td></td><td>12</td></tr>") {
		t.Errorf("empty tab-separated field not kept: %q", text)
	}
}

// TestCSVParser_PreservesInternalJoiners asserts format characters that are
// meaningful inside a word survive CSV parsing end to end: U+200D in an
// emoji ZWJ sequence and U+200C as the Persian half-space.
func TestCSVParser_PreservesInternalJoiners(t *testing.T) {
	emoji := "\U0001F469\u200d\U0001F4BB" // woman technologist
	persian := "\u0645\u06cc\u200c\u0631\u0648\u0645"
	data := []byte("Name,Note\nA," + emoji + "\nB," + persian + "\n")
	res := NewCSVParser().ParseWithResult(context.Background(), "t.csv", data)
	if res.Err != nil {
		t.Fatalf("ParseWithResult failed: %v", res.Err)
	}
	if len(res.JSON) != 1 {
		t.Fatalf("items = %d, want one HTML table item", len(res.JSON))
	}
	text := tableItemHTML(t, res.JSON[0].ToMap())
	if !strings.Contains(text, "<td>"+emoji+"</td>") {
		t.Errorf("emoji ZWJ sequence broken: %q", text)
	}
	if !strings.Contains(text, "<td>"+persian+"</td>") {
		t.Errorf("Persian half-space lost: %q", text)
	}
}

func TestCSVParser_GBK(t *testing.T) {
	csvText := "产品,分类,价格,备注\n笔记本电脑,电子,6999.00,\"特价销售，送鼠标\"\n无线耳机,配件,399.00,\"热销\"\n"
	gbkBytes, err := simplifiedchinese.GBK.NewEncoder().Bytes([]byte(csvText))
	if err != nil {
		t.Fatalf("GBK encode: %v", err)
	}

	p := NewCSVParser()
	res := p.ParseWithResult(context.Background(), "products.csv", gbkBytes)
	if res.Err != nil {
		t.Fatalf("CSVParser.ParseWithResult failed: %v", res.Err)
	}
	if len(res.JSON) == 0 {
		t.Fatalf("CSVParser returned no JSON items")
	}
	var rowText strings.Builder
	for _, item := range ItemsToMaps(res.JSON) {
		text := tableItemHTML(t, item)
		rowText.WriteString(text)
	}
	if strings.ContainsRune(rowText.String(), '\ufffd') {
		t.Errorf("CSV output contains replacement runes: %s", rowText.String())
	}
	for _, want := range []string{"笔记本电脑", "电子", "特价销售，送鼠标", "无线耳机"} {
		if !strings.Contains(rowText.String(), want) {
			t.Errorf("CSV output missing expected substring %q; got: %s", want, rowText.String())
		}
	}
	if enc, _ := res.File["encoding"].(string); enc != "gb18030" && enc != "gbk" && enc != "gb2312" {
		t.Errorf("CSV File.encoding = %q, want gbk/gb2312/gb18030", enc)
	}
}

// Excel for Mac's "CSV (Macintosh)" export ends rows with a bare CR, which
// encoding/csv does not treat as a record terminator.
func TestCSVParser_BareCarriageReturnRows(t *testing.T) {
	for name, data := range map[string]string{
		"comma":     "Name,Age\rAlice,30\rBob,25\r",
		"semicolon": "Name;Age\rAlice;30\rBob;25\r",
	} {
		t.Run(name, func(t *testing.T) {
			res := NewCSVParser().ParseWithResult(context.Background(), "mac.csv", []byte(data))
			if res.Err != nil {
				t.Fatalf("ParseWithResult failed: %v", res.Err)
			}
			if len(res.JSON) != 1 {
				t.Fatalf("items = %#v, want one table item", res.JSON)
			}
			want := "<table><caption>Data</caption>\n" +
				"<tr><th>Name</th><th>Age</th></tr>\n" +
				"<tr><td>Alice</td><td>30</td></tr>\n" +
				"<tr><td>Bob</td><td>25</td></tr>\n" +
				"</table>\n"
			if got := tableItemHTML(t, res.JSON[0].ToMap()); got != want {
				t.Errorf("table HTML = %q, want %q", got, want)
			}
		})
	}
}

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

package io

import (
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/xuri/excelize/v2"
)

// openXLSX exports content and opens the workbook, which is closed with the test.
func openXLSX(t *testing.T, content string) *excelize.File {
	t.Helper()
	payload, err := WriteXLSX(content, XLSXOptions{})
	if err != nil {
		t.Fatalf("WriteXLSX: %v", err)
	}
	f, err := excelize.OpenReader(strings.NewReader(string(payload)))
	if err != nil {
		t.Fatalf("open workbook: %v", err)
	}
	t.Cleanup(func() { f.Close() })
	return f
}

func TestWriteXLSX_ParsesTablesIntoSheets(t *testing.T) {
	content := "Intro line.\n\nTable 1: Sales\n\n| Name | Amount |\n|---|---|\n| Alice | 1,234 |\n| Bob | 00123 |\n\n## Report\n\n| Q | Revenue |\n|---|---|\n| Q1 | 42.5 |\n"
	f := openXLSX(t, content)

	sheets := f.GetSheetList()
	if len(sheets) != 2 {
		t.Fatalf("sheets = %v, want 2", sheets)
	}
	wantSheets := map[string]bool{"Table 1 Sales": false, "Report": false}
	for _, s := range sheets {
		if _, ok := wantSheets[s]; ok {
			wantSheets[s] = true
		}
	}
	for name, found := range wantSheets {
		if !found {
			t.Errorf("sheet %q missing, got %v", name, sheets)
		}
	}

	// Numeric coercion: "1,234" → 1234 (number), "00123" stays text.
	sales := sheets[0]
	if v, err := f.GetCellValue(sales, "B2"); err != nil || v != "1234" {
		t.Errorf("B2 = %q (%v), want 1234", v, err)
	}
	if v, err := f.GetCellValue(sales, "B3"); err != nil || v != "00123" {
		t.Errorf("B3 = %q (%v), want 00123 kept as text", v, err)
	}
	report := sheets[1]
	if v, err := f.GetCellValue(report, "B2"); err != nil || v != "42.5" {
		t.Errorf("report B2 = %q (%v), want 42.5", v, err)
	}
}

func TestWriteXLSX_NoTableFallsBackToDataSheet(t *testing.T) {
	payload, err := WriteXLSX("Just plain text\nwithout tables", XLSXOptions{})
	if err != nil {
		t.Fatalf("WriteXLSX: %v", err)
	}
	f, err := excelize.OpenReader(strings.NewReader(string(payload)))
	if err != nil {
		t.Fatalf("open workbook: %v", err)
	}
	defer f.Close()

	sheets := f.GetSheetList()
	if len(sheets) != 1 || sheets[0] != "Data" {
		t.Fatalf("sheets = %v, want [Data]", sheets)
	}
	v, err := f.GetCellValue("Data", "A1")
	if err != nil || !strings.Contains(v, "Just plain text") {
		t.Errorf("A1 = %q (%v), want the whole content", v, err)
	}
}

func TestWriteXLSX_SheetNameTruncatesByCharacters(t *testing.T) {
	// A CJK title (3 bytes per character) must be clamped to 31
	// characters, not 31 bytes: byte slicing would split a rune and
	// produce a garbled sheet name.
	title := "## " + strings.Repeat("销", 40)
	content := title + "\n\n| 列一 | 列二 |\n|---|---|\n| 值 | 1 |\n"

	payload, err := WriteXLSX(content, XLSXOptions{})
	if err != nil {
		t.Fatalf("WriteXLSX: %v", err)
	}
	f, err := excelize.OpenReader(strings.NewReader(string(payload)))
	if err != nil {
		t.Fatalf("open workbook: %v", err)
	}
	defer f.Close()

	sheets := f.GetSheetList()
	if len(sheets) != 1 {
		t.Fatalf("sheets = %v, want 1", sheets)
	}
	name := sheets[0]
	if !utf8.ValidString(name) {
		t.Errorf("sheet name %q is not valid UTF-8", name)
	}
	if got := utf8.RuneCountInString(name); got != 31 {
		t.Errorf("sheet name %q has %d characters, want 31", name, got)
	}
	if want := strings.Repeat("销", 31); !strings.HasPrefix(name, want) {
		t.Errorf("sheet name = %q, want the first 31 characters of the title (%q...)", name, want)
	}
	if v, err := f.GetCellValue(name, "A2"); err != nil || v != "值" {
		t.Errorf("A2 = %q (%v), want 值", v, err)
	}
}

func TestWriteXLSX_DuplicateSheetNamesGetUnderscoreSuffix(t *testing.T) {
	content := "## Report\n\n| A |\n|---|\n| 1 |\n\n## Report\n\n| B |\n|---|\n| 2 |\n"

	payload, err := WriteXLSX(content, XLSXOptions{})
	if err != nil {
		t.Fatalf("WriteXLSX: %v", err)
	}
	f, err := excelize.OpenReader(strings.NewReader(string(payload)))
	if err != nil {
		t.Fatalf("open workbook: %v", err)
	}
	defer f.Close()

	sheets := f.GetSheetList()
	if len(sheets) != 2 {
		t.Fatalf("sheets = %v, want 2", sheets)
	}
	want := map[string]bool{"Report": false, "Report_1": false}
	for _, s := range sheets {
		if _, ok := want[s]; ok {
			want[s] = true
		}
	}
	for name, found := range want {
		if !found {
			t.Errorf("sheet %q missing, got %v", name, sheets)
		}
	}
}

func TestWriteXLSX_EmptyTablesAreDropped(t *testing.T) {
	// A header-only table with no data rows produces no sheet.
	content := "## Empty\n\n| A | B |\n|---|---|\n\n## Full\n\n| C |\n|---|\n| 2 |\n"

	payload, err := WriteXLSX(content, XLSXOptions{})
	if err != nil {
		t.Fatalf("WriteXLSX: %v", err)
	}
	f, err := excelize.OpenReader(strings.NewReader(string(payload)))
	if err != nil {
		t.Fatalf("open workbook: %v", err)
	}
	defer f.Close()

	sheets := f.GetSheetList()
	if len(sheets) != 1 || sheets[0] != "Full" {
		t.Fatalf("sheets = %v, want [Full] (header-only table dropped)", sheets)
	}
}

func TestWriteXLSX_AllTablesEmptyFallsBackToDataSheet(t *testing.T) {
	content := "| A |\n|---|\n"

	payload, err := WriteXLSX(content, XLSXOptions{})
	if err != nil {
		t.Fatalf("WriteXLSX: %v", err)
	}
	f, err := excelize.OpenReader(strings.NewReader(string(payload)))
	if err != nil {
		t.Fatalf("open workbook: %v", err)
	}
	defer f.Close()

	sheets := f.GetSheetList()
	if len(sheets) != 1 || sheets[0] != "Data" {
		t.Fatalf("sheets = %v, want [Data]", sheets)
	}
	v, err := f.GetCellValue("Data", "A1")
	if err != nil || !strings.Contains(v, "| A |") {
		t.Errorf("A1 = %q (%v), want the whole content", v, err)
	}
}

func TestWriteXLSX_SheetNameCollisionCaseInsensitive(t *testing.T) {
	// Excelize resolves sheet names case-insensitively (EqualFold), so
	// "Report" and "report" must not land on the same sheet: the second
	// table would silently overwrite the first one's rows.
	content := "## Report\n\n| A | B |\n|---|---|\n| 1 | 2 |\n\n## report\n\n| C | D |\n|---|---|\n| 3 | 4 |\n"

	payload, err := WriteXLSX(content, XLSXOptions{})
	if err != nil {
		t.Fatalf("WriteXLSX: %v", err)
	}
	f, err := excelize.OpenReader(strings.NewReader(string(payload)))
	if err != nil {
		t.Fatalf("open workbook: %v", err)
	}
	defer f.Close()

	sheets := f.GetSheetList()
	if len(sheets) != 2 {
		t.Fatalf("sheets = %v, want 2 distinct sheets", sheets)
	}
	if sheets[0] != "Report" || sheets[1] != "report_1" {
		t.Errorf("sheets = %v, want [Report report_1] (case-insensitive collision suffixed)", sheets)
	}
	// Both tables' data must survive; before the fix the second table
	// overwrote the first sheet's rows.
	if v, err := f.GetCellValue("Report", "A2"); err != nil || v != "1" {
		t.Errorf("Report A2 = %q (%v), want 1", v, err)
	}
	if v, err := f.GetCellValue("Report", "B2"); err != nil || v != "2" {
		t.Errorf("Report B2 = %q (%v), want 2", v, err)
	}
	if v, err := f.GetCellValue("report_1", "A2"); err != nil || v != "3" {
		t.Errorf("report_1 A2 = %q (%v), want 3", v, err)
	}
	if v, err := f.GetCellValue("report_1", "B2"); err != nil || v != "4" {
		t.Errorf("report_1 B2 = %q (%v), want 4", v, err)
	}
}

func TestWriteXLSX_CellsStayInTheirColumn(t *testing.T) {
	tests := []struct {
		name    string
		content string
		want    [][]string
	}{
		{
			name:    "empty corner cell",
			content: "| | Q1 | Q2 |\n|---|---|---|\n| Sales | 10 | 20 |\n",
			want:    [][]string{{"", "Q1", "Q2"}, {"Sales", "10", "20"}},
		},
		{
			name:    "empty cells in rows",
			content: "| Name | Email | Phone |\n|---|---|---|\n| Ada | | 555 |\n|| bo@x.io ||\n| | | |\n| Cy | cy@x.io | 777 |\n",
			want:    [][]string{{"Name", "Email", "Phone"}, {"Ada", "", "555"}, {"", "bo@x.io"}, nil, {"Cy", "cy@x.io", "777"}},
		},
		{
			name:    "escaped pipe is part of the cell",
			content: "| Expression | Meaning |\n|---|---|\n| a \\| b | or |\n| c \\| | ends with a pipe |\n",
			want:    [][]string{{"Expression", "Meaning"}, {"a | b", "or"}, {"c |", "ends with a pipe"}},
		},
		{
			name:    "row without a closing pipe",
			content: "| A | B | C |\n|---|---|---|\n| 1 | | 3\n",
			want:    [][]string{{"A", "B", "C"}, {"1", "", "3"}},
		},
		{
			name:    "single column with trailing pipes",
			content: "SKU |\n--- |\nX |\nY |\n",
			want:    [][]string{{"SKU"}, {"X"}, {"Y"}},
		},
		{
			name:    "short row keeps subsequent rows in the same table",
			content: "SKU | Amount\n--- | ---\nA | 1\n | 125\nC | 3\nD | 4\n|| 125\n| path\\\n",
			want:    [][]string{{"SKU", "Amount"}, {"A", "1"}, {"125"}, {"C", "3"}, {"D", "4"}, {"", "125"}, {"path\\"}},
		},
		{
			name:    "inline code at the start of a row",
			content: "SKU | Amount\n--- | ---\nA | 8\n```B``` | 17\nC | 19\n",
			want:    [][]string{{"SKU", "Amount"}, {"A", "8"}, {"```B```", "17"}, {"C", "19"}},
		},
		{
			name:    "blockquote ends the table",
			content: "| SKU | Amount |\n| --- | --- |\n| A | 100 |\n> Note | not a record\n",
			want:    [][]string{{"SKU", "Amount"}, {"A", "100"}},
		},
		{
			name:    "list ends the table but negative numbers do not",
			content: "Delta | Price\n--- | ---\n-2 | 10\n- Note | not a record\n",
			want:    [][]string{{"Delta", "Price"}, {"-2", "10"}},
		},
		{
			name:    "short row without a pipe",
			content: "SKU | Amount\n--- | ---\nA | 1\nB\nC | 3\nD | 4\n",
			want:    [][]string{{"SKU", "Amount"}, {"A", "1"}, {"B"}, {"C", "3"}, {"D", "4"}},
		},
		{
			name:    "indented marker before a real table",
			content: "    ~~~\n\nSKU | Amount\n--- | ---\nQ | 73\n",
			want:    [][]string{{"SKU", "Amount"}, {"Q", "73"}},
		},
		{
			name:    "separator immediately after the table",
			content: "SKU | Amount\n--- | ---\nQ | 73\n---\n",
			want:    [][]string{{"SKU", "Amount"}, {"Q", "73"}},
		},
		{
			name:    "real table after a link definition with indented body",
			content: "[ref]: /url\nSKU | Amount\n--- | ---\n    X | 25\nY | 35\n",
			want:    [][]string{{"SKU", "Amount"}, {"X", "25"}, {"Y", "35"}},
		},
		{
			name:    "caption-like header before a row of placeholders",
			content: "Table Name: Metric | Amount\n--- | ---\n| - | - |\nA | 1",
			want:    [][]string{{"Table Name: Metric", "Amount"}, {"-", "-"}, {"A", "1"}},
		},
		{
			name:    "data label before a row of placeholders",
			content: "SKU | Amount\n--- | ---\nDept: Sales | 100\nA | 1\n| - | - |\nB | 2",
			want:    [][]string{{"SKU", "Amount"}, {"Dept: Sales", "100"}, {"A", "1"}, {"-", "-"}, {"B", "2"}},
		},
		{
			name:    "row of dashes is data",
			content: "| A | B |\n|-|:-:|\n| - | - |\n| 1 | 2 |\n",
			want:    [][]string{{"A", "B"}, {"-", "-"}, {"1", "2"}},
		},
		{
			name:    "separator with empty cells",
			content: "|| A | B |\n||---|---|\n|| 1 | 2 |\n|---|---||\n|| 3 | 4 |\n",
			want:    [][]string{{"", "A", "B"}, {"", "1", "2"}, {"", "3", "4"}},
		},
		{
			name:    "short separators around the header",
			content: "|--|--|\n| A | B |\n|--|--|\n| 1 | 2 |\n",
			want:    [][]string{{"A", "B"}, {"1", "2"}},
		},
		{
			name:    "separators around and between rows",
			content: "|---|---|\n| A | B |\n|:---|---:|\n| 1 | 2 |\n|---|---|\n| 3 | 4 |\n|---|---|\n",
			want:    [][]string{{"A", "B"}, {"1", "2"}, {"3", "4"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := openXLSX(t, tt.content)
			got, err := f.GetRows(f.GetSheetList()[0])
			if err != nil {
				t.Fatalf("read rows: %v", err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("rows = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestWriteXLSX_OptionalOuterPipes(t *testing.T) {
	content := `## Sales

| SKU | Amount |
| --- | ---: |
| A | 100 |

## Refunds

SKU | Amount
--- | ---:
B | 125

## Adjustments

| SKU | Amount |
:--- | ---:
C | 25`
	f := openXLSX(t, content)
	want := []string{"Sales", "Refunds", "Adjustments"}
	if got := f.GetSheetList(); !reflect.DeepEqual(got, want) {
		t.Fatalf("sheets = %v, want %v", got, want)
	}
	for i, amount := range []string{"100", "125", "25"} {
		if got, err := f.GetCellValue(want[i], "B2"); err != nil || got != amount {
			t.Errorf("%s!B2 = %q (%v), want %q", want[i], got, err, amount)
		}
	}
}

func TestWriteXLSX_TitleBetweenAdjacentTables(t *testing.T) {
	for _, suffix := range []string{"", " | USD"} {
		content := "Table 1: Sales\n| A | B |\n|---|---|\n| X | 1 |\nTable 2: Costs" + suffix + "\n| C | D |\n|---|---|\n| Y | 2 |"
		f := openXLSX(t, content)
		want := []string{"Table 1 Sales", "Table 2 Costs" + suffix}
		if got := f.GetSheetList(); !reflect.DeepEqual(got, want) {
			t.Fatalf("sheets = %v, want %v", got, want)
		}
	}
}

func TestWriteXLSX_HeadingWithPipeEndsTable(t *testing.T) {
	content := "## Sales\n| A | B |\n|---|---|\n| 1 | 2 |\n## East | West\nC | D\n--- | ---\n#123 | 10"
	f := openXLSX(t, content)
	if got, err := f.GetCellValue("East | West", "A2"); err != nil || got != "#123" {
		t.Errorf("second sheet A2 = %q (%v), want #123", got, err)
	}
}

func TestWriteXLSX_UnframedTextStaysInDataSheet(t *testing.T) {
	for _, content := range []string{
		"alpha | beta\ngamma | delta",
		"    SKU | Amount\n    --- | ---\n    B | 125",
		"Intro:\n    SKU | Amount\n    --- | ---\n    B | 125",
		"Intro:\nSKU | Amount\n\t--- | ---\nB | 125",
		"[ref]: /url \"description\nSKU | Amount\n--- | ---\nA | 125\n\"\n\nSee [ref].",
		"SKU | Amount\n--- | --- | ---\nB | 125",
		"SKU | Name | Amount\n--- |  | ---\nB | C | 125",
		"~~~use `text`\nSKU | Amount\n--- | ---\nB | 125\n~~~",
		"```\n    ```\nSKU | Amount\n--- | ---\nA | 999\n```",
		"```text\nSKU | Amount\n--- | ---\nB | 125\n```",
	} {
		f := openXLSX(t, content)
		if got, err := f.GetCellValue("Data", "A1"); err != nil || got != content {
			t.Errorf("Data!A1 = %q (%v), want %q", got, err, content)
		}
	}
}

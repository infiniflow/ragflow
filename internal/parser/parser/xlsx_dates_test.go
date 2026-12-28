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
	"archive/zip"
	"bytes"
	"encoding/xml"
	"fmt"
	"strings"
	"testing"

	"github.com/xuri/excelize/v2"
)

func TestXLSXParserLocalizedDateAndTime(t *testing.T) {
	for _, tc := range []struct {
		name, language string
		format         int
		serial         float64
		date1904       bool
		want           string
	}{
		{"date", "", 31, 45658, false, "2025-01-01"},
		{"date before midnight", "", 31, 45658.999999, false, "2025-01-01"},
		{"1904 date before midnight", "ko", 35, 44196.999999, true, "2025-01-01"},
		{"Heisei before midnight", "ja", 57, 43585.999999, false, "H31.4.30"},
		{"clock rounds to midnight", "zh-CN", 35, 45658.999999, false, "00:00:00"},
		{"time", "", 33, 0.5, false, "12:00:00"},
		{"last afternoon", "", 56, 2958465.5, false, "9999-12-31 12:00:00"},
		{"last second", "", 56, 2958465.99998843, false, "9999-12-31 23:59:59"},
		{"last second rounding", "", 56, 2958465.999999, false, "9999-12-31 23:59:59"},
		{"1904 last second rounding", "", 56, 2957003.999999, true, "9999-12-31 23:59:59"},
		{"past last day", "", 56, 2958466, false, "2958466"},
		{"1904 last afternoon", "", 56, 2957003.5, true, "9999-12-31 12:00:00"},
		{"1904 past last day", "", 56, 2957004, true, "2957004"},
		{"Japanese short era", "ja", 27, 45660, false, "R7.1.3"},
		{"Japanese long era", "ja-JP", 28, 45660, false, "令和7年1月3日"},
		{"last Heisei day", "ja", 57, 43585, false, "H31.4.30"},
		{"first Reiwa day", "ja", 58, 43586, false, "令和1年5月1日"},
		{"ROC short", "zh-TW", 36, 45660, false, "114/1/3"},
		{"ROC long", "zh-Hant-TW", 54, 45660, false, "114年1月3日"},
		{"Japanese minutes", "ja-JP", 32, 0.5001, false, "12:00"},
		{"Korean minutes", "ko", 32, 0.5001, false, "12:00"},
		{"Chinese minutes", "zh-CN", 32, 0.5001, false, "12:00"},
		{"Chinese seconds", "zh-CN", 33, 0.5001, false, "12:00:09"},
		{"Japanese year month", "ja-JP", 34, 45658, false, "2025年1月"},
		{"Japanese month day", "ja", 35, 45660, false, "1月3日"},
		{"Korean date", "ko-KR", 35, 44196, true, "2025-01-01"},
		{"Chinese clock", "zh-CN", 34, 45658.5, false, "12:00"},
		{"Taiwan clock", "zh-Hant-TW", 52, 45658.5, false, "12:00"},
		{"mainland date", "zh-Hans", 52, 45658.5, false, "2025年1月"},
		{"Korean full date", "KO_kr", 53, 45660, false, "2025-01-03"},
		{"Korean month day", "ko-KR", 54, 45660, false, "01-03"},
		{"unknown date", "", 34, 45658, false, "2025-01-01"},
		{"unknown clock", "", 55, 0.5, false, "12:00:00"},
		{"unknown date and time", "en-GB", 56, 45658.5, false, "2025-01-01 12:00:00"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := newTestXLSX(t, func(f *excelize.File) {
				if err := f.SetDocProps(&excelize.DocProperties{Language: tc.language}); err != nil {
					t.Fatal(err)
				}
				if err := f.SetWorkbookProps(&excelize.WorkbookPropsOptions{Date1904: &tc.date1904}); err != nil {
					t.Fatal(err)
				}
				if err := f.SetSheetRow("Sheet1", "A1", &[]string{"Value", "ID", "Text", "Custom"}); err != nil {
					t.Fatal(err)
				}
				if err := f.SetSheetRow("Sheet1", "A2", &[]any{tc.serial, 45658, "45658", 42}); err != nil {
					t.Fatal(err)
				}
				style := mustNewStyle(t, f, &excelize.Style{NumFmt: tc.format})
				mustSetCellStyle(t, f, "Sheet1", "A2", "A2", style)
				mustSetCellStyle(t, f, "Sheet1", "C2", "C2", style)
				custom := "0000"
				mustSetCellStyle(t, f, "Sheet1", "D2", "D2", mustNewStyle(t, f, &excelize.Style{CustomNumFmt: &custom}))
			})
			items, _, _, err := parseXLSXBytes(data, nil)
			if err != nil {
				t.Fatal(err)
			}
			if len(items) != 1 {
				t.Fatalf("got %d tables, want 1", len(items))
			}
			html := tableItemHTML(t, items[0])
			want := "<td>" + tc.want + "</td><td>45658</td><td>45658</td><td>0042</td>"
			if !strings.Contains(html, want) {
				t.Fatalf("want %s in %s", want, html)
			}
		})
	}
}

func TestXLSXRegionalDatesPreserveHeaderDetection(t *testing.T) {
	data := newTestXLSX(t, func(f *excelize.File) {
		for i, row := range [][]any{{"Report", "Daily"}, {"Date", "ID"}, {45658, 123}} {
			if err := f.SetSheetRow("Sheet1", cellAxis(i+1, 1), &row); err != nil {
				t.Fatal(err)
			}
		}
		mustSetCellStyle(t, f, "Sheet1", "A3", "A3", mustNewStyle(t, f, &excelize.Style{NumFmt: 31}))
	})
	items, _, _, err := parseXLSXBytes(data, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 {
		t.Fatalf("got %d tables, want 1", len(items))
	}
	html := tableItemHTML(t, items[0])
	if !strings.Contains(html, "<th>Date</th><th>ID</th>") || !strings.Contains(html, "<td>2025-01-01</td><td>123</td>") {
		t.Fatalf("expected the second row as header and a formatted date in row 3, got %s", html)
	}
}

func TestXLSXRegionalDatesStayWithTheirSheet(t *testing.T) {
	data := newTestXLSX(t, func(f *excelize.File) {
		if _, err := f.NewSheet("Sheet2"); err != nil {
			t.Fatal(err)
		}
		mustSetCell(t, f, "Sheet1", "A1", "ID")
		mustSetCell(t, f, "Sheet1", "A2", 45658)
		mustSetCell(t, f, "Sheet2", "A1", "Due date")
		mustSetCell(t, f, "Sheet2", "A2", 47114)
		mustSetCellStyle(t, f, "Sheet2", "A2", "A2", mustNewStyle(t, f, &excelize.Style{NumFmt: 31}))
	})
	for _, tc := range []struct{ first, second, wantSecond string }{
		{"Report", "Reports", "Reports"},
		{"Report", "report", "report_2"},
		{"Report", "Report", "Report_2"},
		{"Σ", "ς", "ς_2"},
	} {
		t.Run(tc.first+"_"+tc.second, func(t *testing.T) {
			// Excelize's writer prevents duplicate names. Keep the two sheet parts distinct.
			book := rewriteXLSXEntry(t, data, xlsxWorkbookXML, func(b []byte) []byte {
				names := strings.NewReplacer(`name="Sheet1"`, `name="`+tc.first+`"`, `name="Sheet2"`, `name="`+tc.second+`"`)
				return []byte(names.Replace(string(b)))
			})
			p, err := NewXLSXParser("")
			if err != nil {
				t.Fatal(err)
			}
			res := p.ParseWithResult(t.Context(), "dates.xlsx", book)
			if res.Err != nil {
				t.Fatal(res.Err)
			}
			items := ItemsToMaps(res.JSON)
			if len(items) != 2 {
				t.Fatalf("got %d tables, want 2", len(items))
			}
			if html := tableItemHTML(t, items[0]); !strings.Contains(html, "<caption>"+tc.first+"</caption>") || !strings.Contains(html, "<td>45658</td>") {
				t.Errorf("expected the original ID on %q, got %s", tc.first, html)
			}
			if html := tableItemHTML(t, items[1]); !strings.Contains(html, "<caption>"+tc.wantSecond+"</caption>") || !strings.Contains(html, "<td>2028-12-27</td>") {
				t.Errorf("expected the formatted date on %q, got %s", tc.wantSecond, html)
			}
			if tc.second == tc.wantSecond && len(res.Warnings) != 0 {
				t.Errorf("unexpected warnings for distinct sheets: %v", res.Warnings)
			}
			if tc.second != tc.wantSecond && !strings.Contains(strings.Join(res.Warnings, "\n"), tc.wantSecond) {
				t.Errorf("missing normalization warning for %q: %v", tc.wantSecond, res.Warnings)
			}
		})
	}
}

func TestXLSXRegionalDatesSpilledWorksheet(t *testing.T) {
	data := newTestXLSX(t, func(f *excelize.File) {
		mustSetCell(t, f, "Sheet1", "A1", "Date")
		mustSetCell(t, f, "Sheet1", "A2", 45658)
		mustSetCellStyle(t, f, "Sheet1", "A2", "A2", mustNewStyle(t, f, &excelize.Style{NumFmt: 31}))
	})
	// Force the same spill as a large worksheet without a multi-megabyte fixture.
	f, err := excelize.OpenReader(bytes.NewReader(data), excelize.Options{UnzipXMLSizeLimit: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	dates, _, err := prepareXLSXDates(f, data)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := f.GetRows("Sheet1")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := f.Pkg.Load("xl/worksheets/sheet1.xml"); ok {
		t.Fatal("worksheet should still be on disk before reading merge metadata")
	}
	if err := dates.apply(f, "Sheet1", rows); err != nil {
		t.Fatal(err)
	}
	if got := rows[1][0]; got != "2025-01-01" {
		t.Fatalf("got %q, want 2025-01-01", got)
	}
}

func TestXLSXSheetNamesOutsideDefaultWorkbookPart(t *testing.T) {
	for _, tc := range []struct {
		name, second string
		regional     bool
	}{
		{"general", "sheet1", false},
		{"case collision", "sheet1", true},
		{"exact duplicate", "Sheet1", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := newTestXLSX(t, func(f *excelize.File) {
				if _, err := f.NewSheet("Other"); err != nil {
					t.Fatal(err)
				}
				for _, sheet := range f.GetSheetList() {
					mustSetCell(t, f, sheet, "A1", "Value")
					mustSetCell(t, f, sheet, "A2", 45658)
				}
				if tc.regional {
					mustSetCellStyle(t, f, "Other", "A2", "A2", mustNewStyle(t, f, &excelize.Style{NumFmt: 31}))
				}
			})
			data = rewriteXLSXEntry(t, data, xlsxWorkbookXML, func(b []byte) []byte {
				return bytes.Replace(b, []byte(`name="Other"`), []byte(`name="`+tc.second+`"`), 1)
			})
			data = relocateXLSXWorkbook(t, data)
			p, err := NewXLSXParser("")
			if err != nil {
				t.Fatal(err)
			}
			res := p.ParseWithResult(t.Context(), "book.xlsx", data)
			if res.Err != nil {
				t.Fatal(res.Err)
			}
			items := ItemsToMaps(res.JSON)
			if len(items) != 2 {
				t.Fatalf("got %d tables, want 2", len(items))
			}
			want := "45658"
			if tc.regional {
				want = "2025-01-01"
			} else if len(res.Warnings) != 0 {
				t.Errorf("General workbook should bypass normalization: %v", res.Warnings)
			}
			if !strings.Contains(tableItemHTML(t, items[0]), "<td>45658</td>") || !strings.Contains(tableItemHTML(t, items[1]), "<td>"+want+"</td>") {
				t.Errorf("unexpected tables: %s", spreadsheetText(res))
			}
		})
	}
}

func relocateXLSXWorkbook(t *testing.T, data []byte) []byte {
	t.Helper()
	for _, part := range []string{"_rels/.rels", "[Content_Types].xml"} {
		data = rewriteXLSXEntry(t, data, part, func(b []byte) []byte {
			return bytes.ReplaceAll(b, []byte("xl/workbook.xml"), []byte("xl/book.xml"))
		})
	}
	src, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	zw := zip.NewWriter(&out)
	for _, file := range src.File {
		file.Name = strings.Replace(file.Name, "workbook.xml", "book.xml", 1)
		if err := zw.Copy(file); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestXLSXRegionalDatesStrictRelationship(t *testing.T) {
	data := newTestXLSX(t, func(f *excelize.File) {
		mustSetCell(t, f, "Sheet1", "A1", "Date")
		mustSetCell(t, f, "Sheet1", "A2", 45658)
		mustSetCellStyle(t, f, "Sheet1", "A2", "A2", mustNewStyle(t, f, &excelize.Style{NumFmt: 31}))
	})
	data = rewriteXLSXEntry(t, data, "_rels/.rels", func(b []byte) []byte {
		return []byte(strings.Replace(string(b), excelize.SourceRelationshipOfficeDocument, excelize.StrictSourceRelationshipOfficeDocument, 1))
	})
	items, warnings, _, err := parseXLSXBytes(data, nil)
	if err != nil || len(warnings) > 0 || len(items) != 1 {
		t.Fatalf("parse with Strict officeDocument relationship: err %v, warnings %v, tables %d", err, warnings, len(items))
	}
	if html := tableItemHTML(t, items[0]); !strings.Contains(html, "<td>2025-01-01</td>") {
		t.Fatalf("missing formatted date in %s", html)
	}
}

func TestXLSXColumnStyles(t *testing.T) {
	lastColumn := make([]int, excelize.MaxColumns)
	lastColumn[excelize.MaxColumns-1] = 1
	for _, tc := range []struct {
		name  string
		width int
		cols  string
		want  []int
	}{
		{"outside used columns", 2, `<col min="3" max="16384" style="1"/>`, nil},
		{"oversized row", excelize.MaxColumns + 1, `<col min="16384" max="16384" style="1"/>`, lastColumn},
		{"one column", 1, `<col min="1" max="16384" style="2"/>`, []int{2}},
		{"overlapping defaults", 7, `
			<col min="2" max="2" style="9"/>
			<col min="1" max="16384" style="1"/>
			<col min="2" max="5" style="2"/>
			<col min="4" max="16384" style="3"/>
			<col min="5" max="6" style="0"/>
			<col min="7" max="7" style="4"/>
			<col min="1" max="16385" style="5"/>`, []int{1, 2, 2, 3, 0, 0, 4}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rows := [][]string{{"Header"}, nil, make([]string, tc.width)}
			dec := xml.NewDecoder(strings.NewReader("<worksheet><cols>" + tc.cols + "</cols><sheetData/></worksheet>"))
			styles, err := xlsxColumnStyles(dec, rows)
			if err != nil {
				t.Fatal(err)
			}
			if len(styles) != len(tc.want) {
				t.Fatalf("got %d column defaults, want %d", len(styles), len(tc.want))
			}
			for i, want := range tc.want {
				if styles[i].style != want {
					t.Errorf("column %d: got style %d, want %d", i+1, styles[i].style, want)
				}
			}
		})
	}
}

func TestXLSXRegionalDatesCellTypes(t *testing.T) {
	var style int
	data := newTestXLSX(t, func(f *excelize.File) {
		style = mustNewStyle(t, f, &excelize.Style{NumFmt: 31})
	})
	// Sheet IDs can be sparse and need not match the worksheet part name.
	data = rewriteXLSXEntry(t, data, "xl/workbook.xml", func(b []byte) []byte {
		return []byte(strings.Replace(string(b), `sheetId="1"`, `sheetId="9"`, 1))
	})
	data = xlsxWithWorksheetXML(t, data, fmt.Sprintf(`<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">
		<cols><col min="6" max="8" style="%[1]d"/></cols>
		<sheetData>
			<row r="1"><c r="A1" t="inlineStr"><is><t>Values</t></is></c></row>
			<row r="3">
				<c r="B3" s="%[1]d" t="inlineStr"><is><t>45658</t></is></c>
				<c r="C3" s="%[1]d" t="str"><f>"45658"</f><v>45658</v></c>
				<c r="D3" s="%[1]d" t="n"><f>45657+1</f><v>45658</v></c>
				<c r="F3"><v>45659</v></c>
				<c r="G3" s="0"><v>45660</v></c>
				<c r="H3" t="inlineStr"><is><t>45661</t></is></c>
				<c r="I3"><v>45662</v></c>
			</row>
			<row r="4" s="%[1]d" customFormat="1"><c r="A4"><v>45660</v></c></row>
			<row r="5" s="%[1]d"><c r="A5"><v>45661</v></c></row>
			<row r="6" s="%[1]d" customFormat="false"><c r="A6"><v>45662</v></c></row>
			<row r="7" s="%[1]d" customFormat="true"><c r="A7"><v>45663</v></c><c r="B7" s="0"><v>45664</v></c></row>
			<row r="8" s="0" customFormat="1"><c r="F8"><v>45665</v></c></row>
		</sheetData>
	</worksheet>`, style))

	items, _, _, err := parseXLSXBytes(data, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 {
		t.Fatalf("got %d tables, want 1", len(items))
	}
	html := tableItemHTML(t, items[0])
	for _, want := range []string{
		"<td>45658</td><td>45658</td><td>2025-01-01</td>",
		"<td>2025-01-02</td><td>45660</td><td>45661</td><td>45662</td>",
		"<td>45665</td>",
		"<td>2025-01-03</td>",
		"<td>45661</td>",
		"<td>45662</td>",
		"<td>2025-01-06</td><td>45664</td>",
	} {
		if !strings.Contains(html, want) {
			t.Fatalf("want %s in %s", want, html)
		}
	}
}

func BenchmarkParseXLSXRegionalDates(b *testing.B) {
	for _, width := range []int{32, 512, 2048} {
		b.Run(fmt.Sprintf("%d_columns", width), func(b *testing.B) {
			f := excelize.NewFile()
			defer f.Close()
			row := make([]int, width)
			for i := range row {
				row[i] = 45658
			}
			for r := 1; r <= 16; r++ {
				if err := f.SetSheetRow("Sheet1", cellAxis(r, 1), &row); err != nil {
					b.Fatal(err)
				}
			}
			style, err := f.NewStyle(&excelize.Style{NumFmt: 31})
			if err != nil {
				b.Fatal(err)
			}
			if err := f.SetCellStyle("Sheet1", "A1", cellAxis(16, width), style); err != nil {
				b.Fatal(err)
			}
			buf, err := f.WriteToBuffer()
			if err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			for b.Loop() {
				if _, _, _, err := parseXLSXBytes(buf.Bytes(), nil); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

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
	"encoding/base64"
	"fmt"
	"strings"
	"testing"

	"github.com/xuri/excelize/v2"
)

// TestNormalizeXLSXParseMethod verifies the parse_method normalization
// shared by the XLSX/XLS/CSV parsers. "deepdoc" is the default
// spreadsheet parse_method (see schema.ParserParam.Defaults and the
// matching Python ParserParam), and the DSL templates ship "DeepDOC".
// Both must normalize to "" so the default Excelize/CSV path is taken,
// matching rag/flow/parser/parser.py:_spreadsheet which only special-cases
// "tcadp parser" and routes everything else to the default parser.
func TestNormalizeXLSXParseMethod(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"", ""},
		{"deepdoc", ""},
		{"DeepDOC", ""}, // canonical casing used by DSL templates
		{"DEEPDOC", ""},
		{"  deepdoc  ", ""},
		{"deepdoc parser", ""},
		{"DeepDOC Parser", ""},
		{"tcadp parser", "tcadp"},
		{"TCADP Parser", "tcadp"},
		{"tcadp", "tcadp"},
		{"TCADP", "tcadp"},
		{"  tcadp  ", "tcadp"},
		{"excelize", "excelize"},
		{"csv", "csv"},
		{"unknown", "unknown"}, // preserved so the switch rejects it
	}
	for _, c := range cases {
		if got := normalizeXLSXParseMethod(c.in); got != c.want {
			t.Errorf("normalizeXLSXParseMethod(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// TestXLSXParser_DeepDocParseMethod verifies that both the lowercase "deepdoc"
// and the uppercase "DeepDOC" produce structured spreadsheet output.
func TestXLSXParser_DeepDocParseMethod(t *testing.T) {
	cases := []struct {
		name      string
		method    string
		cellValue string
	}{
		{"Lowercase", "deepdoc", "hello"},
		{"Uppercase", "DeepDOC", "world"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := excelize.NewFile()
			defer f.Close()
			if err := f.SetCellValue("Sheet1", "A1", tc.cellValue); err != nil {
				t.Fatalf("SetCellValue: %v", err)
			}
			buf, err := f.WriteToBuffer()
			if err != nil {
				t.Fatalf("WriteToBuffer: %v", err)
			}

			p, err := NewXLSXParser("")
			if err != nil {
				t.Fatalf("NewXLSXParser: %v", err)
			}
			p.ConfigureFromSetup(map[string]any{"parse_method": tc.method})

			ctx := t.Context()
			res := p.ParseWithResult(ctx, "test.xlsx", buf.Bytes())
			if res.Err != nil {
				t.Fatalf("ParseWithResult(%s): %v", tc.method, res.Err)
			}
			if got, want := res.Produced(), true; got != want {
				t.Fatalf("produced = %t, want %t", got, want)
			}
			if len(res.JSON) != 1 {
				t.Fatalf("JSON item count = %d, want header-only result", len(res.JSON))
			}
			text := tableItemHTML(t, res.JSON[0].ToMap())
			if !strings.Contains(text, tc.cellValue) {
				t.Fatalf("JSON = %#v, want it to contain cell content %q", res.JSON, tc.cellValue)
			}
		})
	}
}

func TestXLSXParserLocalizedDateAndTime(t *testing.T) {
	for _, tc := range []struct {
		name, language string
		format         int
		serial         float64
		date1904       bool
		want           string
	}{
		{"date", "", 31, 45658, false, "2025-01-01"},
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
		<cols><col min="6" max="6" style="%[1]d"/></cols>
		<sheetData>
			<row r="1"><c r="A1" t="inlineStr"><is><t>Values</t></is></c></row>
			<row r="3">
				<c r="B3" s="%[1]d" t="inlineStr"><is><t>45658</t></is></c>
				<c r="C3" s="%[1]d" t="str"><f>"45658"</f><v>45658</v></c>
				<c r="D3" s="%[1]d" t="n"><f>45657+1</f><v>45658</v></c>
				<c r="F3"><v>45659</v></c>
			</row>
			<row r="4" s="%[1]d" customFormat="1"><c r="A4"><v>45660</v></c></row>
			<row r="5" s="%[1]d"><c r="A5"><v>45661</v></c></row>
			<row r="6" s="%[1]d" customFormat="false"><c r="A6"><v>45662</v></c></row>
			<row r="7" s="%[1]d" customFormat="true"><c r="A7"><v>45663</v></c><c r="B7" s="0"><v>45664</v></c></row>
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
		"<td>45659</td>",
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

func TestXLSXParser_ExtractsFloatingImages(t *testing.T) {
	const pngBase64 = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+M8AAAMBAQDJ/pLvAAAAAElFTkSuQmCC"

	data := newTestXLSX(t, func(f *excelize.File) {
		mustSetCell(t, f, "Sheet1", "A1", "table content")
		if err := f.AddPictureFromBytes("Sheet1", "C3", &excelize.Picture{
			Extension: ".png",
			File:      mustDecodeBase64(t, pngBase64),
			Format:    &excelize.GraphicOptions{AltText: "sheet image"},
		}); err != nil {
			t.Fatalf("AddPictureFromBytes: %v", err)
		}
	})

	p, err := NewXLSXParser("")
	if err != nil {
		t.Fatalf("NewXLSXParser: %v", err)
	}
	ctx, cache := officeMediaTestContext()
	res := p.ParseWithResult(ctx, "with-image.xlsx", data)
	if res.Err != nil {
		t.Fatalf("ParseWithResult: %v", res.Err)
	}
	if len(res.JSON) != 2 {
		t.Fatalf("JSON item count = %d, want table and image", len(res.JSON))
	}
	image := res.JSON[1].ToMap()
	if image["text"] != "sheet image" || image["doc_type_kwd"] != "image" {
		t.Fatalf("unexpected image item: %#v", image)
	}
	ref := requireOfficeMediaRef(t, image)
	if ref.Format != officeMediaFormatXLSX || ref.MIME != "image/png" {
		t.Fatalf("media_ref = %+v, want xlsx image/png", ref)
	}
	if len(cache.puts) != 1 || string(cache.puts[0].data) != string(mustDecodeBase64(t, pngBase64)) {
		t.Fatalf("cache writes = %+v, want the picture bytes", cache.puts)
	}
	if image["sheet_index"] != 1 || image["row_start"] != 3 || image["row_end"] != 3 || image["col_start"] != 3 || image["col_end"] != 3 {
		t.Fatalf("image coordinates = %#v, want Sheet1!C3", image)
	}
	if image["sheet"] != "Sheet1" || image["cell"] != "C3" {
		t.Fatalf("image identity = %#v, want Sheet1!C3", image)
	}
}

func TestXLSXParser_ImageWithoutAltTextUsesAnchorCell(t *testing.T) {
	const pngBase64 = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+M8AAAMBAQDJ/pLvAAAAAElFTkSuQmCC"

	data := newTestXLSX(t, func(f *excelize.File) {
		if err := f.AddPictureFromBytes("Sheet1", "C3", &excelize.Picture{
			Extension: ".png",
			File:      mustDecodeBase64(t, pngBase64),
		}); err != nil {
			t.Fatalf("AddPictureFromBytes: %v", err)
		}
	})

	p, err := NewXLSXParser("")
	if err != nil {
		t.Fatalf("NewXLSXParser: %v", err)
	}
	ctx, _ := officeMediaTestContext()
	res := p.ParseWithResult(ctx, "without-alt.xlsx", data)
	if res.Err != nil {
		t.Fatalf("ParseWithResult: %v", res.Err)
	}
	if len(res.JSON) != 1 || res.JSON[0].ToMap()["text"] != "C3" {
		t.Fatalf("image item = %#v, want anchor-cell text C3", res.JSON)
	}
	requireOfficeMediaRef(t, res.JSON[0].ToMap())
}

func mustDecodeBase64(t *testing.T, encoded string) []byte {
	t.Helper()
	data, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		t.Fatalf("DecodeString: %v", err)
	}
	return data
}

// TestCSVParser_DeepDocParseMethod asserts the CSV parser accepts the
// default "deepdoc" parse_method and emits the segmented HTML table wire
// shape.
func TestCSVParser_DeepDocParseMethod(t *testing.T) {
	p := NewCSVParser()
	p.ConfigureFromSetup(map[string]any{"parse_method": "deepdoc"})

	ctx := t.Context()
	res := p.ParseWithResult(ctx, "test.csv", []byte("a,b\n1,2"))
	if res.Err != nil {
		t.Fatalf("ParseWithResult(deepdoc): %v", res.Err)
	}
	if got, want := res.Produced(), true; got != want {
		t.Fatalf("produced = %t, want %t", got, want)
	}
	if len(res.JSON) != 1 {
		t.Fatalf("JSON items = %d, want one HTML table item", len(res.JSON))
	}
	if res.JSON[0].ToMap()["doc_type_kwd"] != "table" {
		t.Fatalf("JSON item = %#v, want a table item", res.JSON[0])
	}
}

// TestXLSParser_ParseMethod_FallsThroughToBIFF8 asserts that every
// non-TCADP parse_method continues with the local BIFF8 parser and
// produces spreadsheet output from a valid .xls workbook.
func TestXLSParser_ParseMethod_FallsThroughToBIFF8(t *testing.T) {
	data, err := base64.StdEncoding.DecodeString(genuineBIFF8FixtureBase64)
	if err != nil {
		t.Fatalf("decode BIFF8 fixture: %v", err)
	}
	for _, method := range []string{"", "deepdoc", "DeepDOC", "excelize", "biff", "biff8", "PaddleOCR", "MinerU", "General"} {
		t.Run(method, func(t *testing.T) {
			p, err := NewXLSParser("")
			if err != nil {
				t.Fatalf("NewXLSParser: %v", err)
			}
			p.ConfigureFromSetup(map[string]any{"parse_method": method})

			ctx := t.Context()
			res := p.ParseWithResult(ctx, "test.xls", data)
			if res.Err != nil {
				t.Fatalf("method %q: ParseWithResult: %v", method, res.Err)
			}
			if got := res.File["format"]; got != "xls" {
				t.Fatalf("method %q: format = %v, want xls", method, got)
			}
			if len(res.JSON) == 0 {
				t.Fatalf("method %q: JSON is empty, want BIFF8 sheet items", method)
			}
		})
	}
}

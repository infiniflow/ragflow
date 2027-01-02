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
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"image"
	"image/png"
	"io"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/xuri/excelize/v2"

	deepdocpdf "ragflow/internal/deepdoc/parser/pdf"
	deepdoctype "ragflow/internal/deepdoc/parser/type"
	"ragflow/internal/entity"
	"ragflow/internal/parser/tableutil"
	"ragflow/internal/utility"
)

func createTestExcelBytes(t *testing.T) []byte {
	t.Helper()
	f := excelize.NewFile()
	defer f.Close()

	sheet := "Sheet1"
	_ = f.SetCellValue(sheet, "A1", "Header1")
	_ = f.SetCellValue(sheet, "B1", "Header2")
	_ = f.SetCellValue(sheet, "A2", "Val1")
	_ = f.SetCellValue(sheet, "B2", "Val2")

	var buf bytes.Buffer
	if err := f.Write(&buf); err != nil {
		t.Fatalf("Write excel file failed: %v", err)
	}
	return buf.Bytes()
}

// genuineBIFF8FixtureBase64 was generated with xlwt 1.3.0. It contains two
// worksheets and is an OLE compound document with a BIFF8 Workbook stream,
// rather than OOXML bytes renamed with an .xls extension.
const genuineBIFF8FixtureBase64 = `
0M8R4KGxGuEAAAAAAAAAAAAAAAAAAAAAPgADAP7/CQAGAAAAAAAAAAAAAAABAAAACQAAAAAAAAAAEAAA/v///wAAAAD+////AAAAAAgAAAD/////////////
////////////////////////////////////////////////////////////////////////////////////////////////////////////////////////
////////////////////////////////////////////////////////////////////////////////////////////////////////////////////////
////////////////////////////////////////////////////////////////////////////////////////////////////////////////////////
////////////////////////////////////////////////////////////////////////////////////////////////////////////////////////
//////////////////////////////////////////////////////////////////////////////////8JCBAAAAYFALsNzAcAAAAABgAAAOEAAgCwBMEA
AgAAAOIAAABcAHAATm9uZSAgICAgICAgICAgICAgICAgICAgICAgICAgICAgICAgICAgICAgICAgICAgICAgICAgICAgICAgICAgICAgICAgICAgICAgICAg
ICAgICAgICAgICAgICAgICAgICAgICAgICAgICAgICAgIEIAAgCwBGEBAgAAAD0BBAABAAIAnAACAA4AGQACAAAAEgACAAAAYwACAAAAEwACAAAArwECAAAA
vAECAAAAQAACAAAAjQACAAAAPQASAOABWgDPP04qOAAAAAAAAQBYAiIAAgAAAA4AAgABALcBAgAAANoAAgAAADEAFQDIAAAA/3+QAQAAAAABAAUAQXJpYWwx
ABUAyAAAAP9/kAEAAAAAAQAFAEFyaWFsMQAVAMgAAAD/f5ABAAAAAAEABQBBcmlhbDEAFQDIAAAA/3+QAQAAAAABAAUAQXJpYWwxABUAyAAAAP9/kAEAAAAA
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
AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA
AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA
AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA
AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA
AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA
AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA
AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA
AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA
AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA
AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA
AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA
AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA
AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA
AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA
AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA
AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA
AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA
AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA
AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA
AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA
AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA
AAAAAAAAAAAAAAAAAAAAAAAAAQAAAAIAAAADAAAABAAAAAUAAAAGAAAABwAAAP7////9/////v//////////////////////////////////////////////
////////////////////////////////////////////////////////////////////////////////////////////////////////////////////////
////////////////////////////////////////////////////////////////////////////////////////////////////////////////////////
////////////////////////////////////////////////////////////////////////////////////////////////////////////////////////
////////////////////////////////////////////////////////////////////////////////////////////////////////////////////////
//////////////////////////////////////////////////////////////////////////////////////////////////////////9SAG8AbwB0ACAA
RQBuAHQAcgB5AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAFgAFAf//////////AQAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA
AAAAAAAAAAAAAAAAAAAAAP7///8AAAAAAAAAAFcAbwByAGsAYgBvAG8AawAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA
AAASAAIB////////////////AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAQAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA
AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAH///////////////8AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA
AAD+////AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAf//////////
/////wAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAP7///8AAAAAAAAAAA==
`

// formulaErrorBIFF8FixtureGzipBase64 was generated with xlwt 1.3.0 and
// patched to carry the cached BIFF8 error value for the formula 1/0. It is
// compressed to keep the mostly empty OLE container compact in source.
const formulaErrorBIFF8FixtureGzipBase64 = `
H4sIAAAAAAAC/+1YPWgUQRT+ZnP/JJe9eBES8TgCRhPTiI1NslGIqQzRRhFBL+YKSbiT1UYbo/FKQbBSbAJpbKIW/qGFdhZCRAtBEO60tBIULJLbvPl2Vy6JRQ40GJlvmTfv3ps3827mzZudfbuYqc497K5hDYbQgrqXRKxBpqQkwx82RO95mg3rhBTPYEshmZCFjEXxvO1NXK+hXu8aLDyIvBIKfJZyCucxVi4V85uIQ/ShoLQPg0IV7ookjS561UF6lnQb6X22fEE6TMkN0kFpW1UnseiM9R8IoviE1UNdGrrfJ7T5SMk+dOK1juIrN5XfNoqD7rnC9L+pyEVaMQ9Zt9FiqegWpqvIygLO44eXB76HO/Vl3sg3V64g8p+r5fHfyG9ZEWAG3hkGeEUC8lGLvwlHXLfsXliSLKuCxBuFL0zpJMxNa6/atG0M5lahk2gnn2FI25KWl+59e3dkYtw5TckME7Xf6y7tATxc1RZinKbG+qXvJ7+X9Bp73UG+mzQrXkndO94ZMIdn2eY6tb0yzn7ivbO7gd8jfOXr0ae5yhenT/iF0drl7MIHZw49crxMir1+ZjGgBtSd2xrPnLBWwdb/RNq1Lg0kLDvw3QvOrHYsI0U2Q6pbqDUtYthJmZ6xOA8xXxVHTiEn8ztkdeAxZ2W44TxMwcDAwMDAwMDAwGBrQQWv+/reEfGvGbxOxIPvOstS6uYzyX+LYyjLc1EupiMoSe3iUlPxsx1RFfalNmgTfi/UOC6ju5jCBP2Yajp+5TqoGv/Phg3tP7eFmh2/3oyff3n8FQEt9k4AFgAA
`

func TestXLSParser_PreservesFormulaErrors(t *testing.T) {
	compressed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(formulaErrorBIFF8FixtureGzipBase64))
	if err != nil {
		t.Fatalf("decode formula-error fixture: %v", err)
	}
	zr, err := gzip.NewReader(bytes.NewReader(compressed))
	if err != nil {
		t.Fatalf("open formula-error fixture: %v", err)
	}
	data, err := io.ReadAll(zr)
	if err != nil {
		t.Fatalf("decompress formula-error fixture: %v", err)
	}
	if err := zr.Close(); err != nil {
		t.Fatalf("close formula-error fixture: %v", err)
	}

	p, err := NewXLSParser("excelize")
	if err != nil {
		t.Fatalf("NewXLSParser failed: %v", err)
	}
	res := p.ParseWithResult(t.Context(), "formula-error.xls", data)
	if res.Err != nil {
		t.Fatalf("ParseWithResult failed: %v", res.Err)
	}
	if len(res.JSON) != 1 {
		t.Fatalf("res.JSON len = %d, want 1", len(res.JSON))
	}
	text := tableItemHTML(t, res.JSON[0].ToMap())
	if !strings.Contains(text, "<tr><td>#DIV/0!</td></tr>") {
		t.Fatalf("table markup = %q, want formula error row", text)
	}
}

func TestXLSParser_GenuineBIFF8SpreadsheetJSONOutput(t *testing.T) {
	data, err := base64.StdEncoding.DecodeString(genuineBIFF8FixtureBase64)
	if err != nil {
		t.Fatalf("decode BIFF8 fixture: %v", err)
	}
	p, err := NewXLSParser("excelize")
	if err != nil {
		t.Fatalf("NewXLSParser failed: %v", err)
	}

	res := p.ParseWithResult(t.Context(), "inventory.xls", data)
	if res.Err != nil {
		t.Fatalf("ParseWithResult failed: %v", res.Err)
	}
	if !res.Produced() {
		t.Fatalf("res.produced = %t, want true", res.Produced())
	}
	if got := res.File["format"]; got != "xls" {
		t.Fatalf("res.File[format] = %v, want xls", got)
	}
	if got := res.File["sheets"]; got != 2 {
		t.Fatalf("res.File[sheets] = %v, want 2", got)
	}
	if len(res.JSON) != 2 {
		t.Fatalf("res.JSON len = %d, want one table for each sheet", len(res.JSON))
	}

	first := res.JSON[0].ToMap()
	text := tableItemHTML(t, first)
	if !strings.Contains(text, "<caption>Inventory</caption>") ||
		!strings.Contains(text, "<tr><th>Name</th><th>Count</th></tr>") ||
		!strings.Contains(text, "<tr><td>Apples</td><td>3</td></tr>") {
		t.Fatalf("first table markup = %q, want BIFF8 sheet data", text)
	}
	if first["sheet_index"] != 1 {
		t.Fatalf("first sheet_index = %v, want 1", first["sheet_index"])
	}
	positions, ok := first["positions"].([][]float64)
	if !ok || len(positions) != 3 {
		t.Fatalf("first positions = %#v, want header plus two data rows", first["positions"])
	}
	if got, want := positions[1], []float64{1, 2, 2, 1, 2}; !slices.Equal(got, want) {
		t.Fatalf("first data row position = %v, want %v", got, want)
	}
	if got, want := positions[2], []float64{1, 3, 3, 1, 2}; !slices.Equal(got, want) {
		t.Fatalf("last row position = %v, want %v", got, want)
	}

	second := res.JSON[1].ToMap()
	secondText := tableItemHTML(t, second)
	if !strings.Contains(secondText, "<caption>Notes</caption>") ||
		!strings.Contains(secondText, "<tr><td>Legacy</td><td>BIFF8</td></tr>") {
		t.Fatalf("second table markup = %q, want second BIFF8 sheet data", secondText)
	}
	if second["sheet_index"] != 2 {
		t.Fatalf("second sheet_index = %v, want 2", second["sheet_index"])
	}
}

func biff8TestUTF16(text string) []byte {
	var b []byte
	for _, unit := range utf16.Encode([]rune(text)) {
		b = binary.LittleEndian.AppendUint16(b, unit)
	}
	return b
}

func TestXLSParser_WorkbookStreamNameIsCaseInsensitive(t *testing.T) {
	data, err := base64.StdEncoding.DecodeString(genuineBIFF8FixtureBase64)
	if err != nil {
		t.Fatalf("decode BIFF8 fixture: %v", err)
	}
	want := ItemsToMaps((&XLSParser{}).ParseWithResult(t.Context(), "inventory.xls", data).JSON)
	if len(want) != 2 {
		t.Fatalf("fixture items = %d, want 2", len(want))
	}
	if got := NormalizeXLSStreamNames(data); &got[0] != &data[0] {
		t.Error("a workbook with the usual stream name was copied")
	}
	if bytes.Count(data, biff8TestUTF16("Workbook")) != 1 {
		t.Fatal("fixture has no unique Workbook directory entry")
	}

	for _, name := range []string{"WORKBOOK", "workbook", "WorkBook"} {
		t.Run(name, func(t *testing.T) {
			renamed := bytes.Replace(data, biff8TestUTF16("Workbook"), biff8TestUTF16(name), 1)
			original := bytes.Clone(renamed)
			if got := tryParseOffice(renamed); got != utility.FileTypeXLS {
				t.Errorf("tryParseOffice = %q, want %q", got, utility.FileTypeXLS)
			}
			res := (&XLSParser{}).ParseWithResult(t.Context(), "inventory.xls", renamed)
			if res.Err != nil {
				t.Fatalf("ParseWithResult: %v", res.Err)
			}
			if got := ItemsToMaps(res.JSON); !reflect.DeepEqual(got, want) {
				t.Errorf("items = %v, want %v", got, want)
			}
			if !bytes.Equal(renamed, original) {
				t.Error("parsing modified the caller's bytes")
			}
		})
	}
}

// A cell can hold the same bytes as a directory entry for a "WORKBOOK" stream:
// the name, then 18 (the name length) at offset 64 and 2 (a stream) at 66.
func TestXLSParser_StreamNameNormalizationKeepsCellText(t *testing.T) {
	text := biff8TestUTF16("WORKBOOK" + strings.Repeat("x", 24) + "\u0012\u0102" + strings.Repeat("y", 30))
	label := append([]byte{0, 0, 0, 0, 0, 0, byte(len(text) / 2), 0, 1}, text...) // row, column, format, length, UTF-16
	build := func(padding int) []byte {
		records := append(biff8TestRecord(0x00ec, make([]byte, padding)), biff8TestRecord(0x0204, label)...)
		return buildTestBIFF8Workbook(t, []struct {
			name    string
			records []byte
		}{{name: "Data", records: records}})
	}
	padding := cfbDirEntrySize - bytes.Index(build(0), text)%cfbDirEntrySize
	canonical := build(padding)
	if off := bytes.Index(canonical, text); off%cfbDirEntrySize != 0 {
		t.Fatalf("cell text starts at %d, want a multiple of %d", off, cfbDirEntrySize)
	}
	cell := func(data []byte) string {
		res := (&XLSParser{}).ParseWithResult(t.Context(), "data.xls", data)
		if res.Err != nil || len(res.JSON) != 1 {
			t.Fatalf("ParseWithResult: %d items, error %v", len(res.JSON), res.Err)
		}
		return res.JSON[0].ToMap()["table"].(*entity.TableData).Grid[0][0].Text
	}
	want := cell(canonical)
	if !strings.HasPrefix(want, "WORKBOOKxxx") {
		t.Fatalf("cell = %q, want the text of the label", want)
	}

	entry := bytes.Index(canonical, biff8TestUTF16("Workbook"))
	renamed := bytes.Clone(canonical)
	copy(renamed[entry:], biff8TestUTF16("WORKBOOK"))
	if !bytes.Equal(NormalizeXLSStreamNames(renamed), canonical) {
		t.Error("normalization changed more than the name of the workbook stream")
	}
	if got := cell(renamed); got != want {
		t.Errorf("cell = %q, want %q", got, want)
	}
}

func TestNormalizeXLSStreamNames_LeavesNestedStoragesAlone(t *testing.T) {
	canonical, err := base64.StdEncoding.DecodeString(genuineBIFF8FixtureBase64)
	if err != nil {
		t.Fatalf("decode BIFF8 fixture: %v", err)
	}
	// The fixture's directory has a root, the workbook and two free entries.
	workbook := bytes.Index(canonical, biff8TestUTF16("Workbook"))
	storage := canonical[workbook+cfbDirEntrySize : workbook+2*cfbDirEntrySize]
	nested := canonical[workbook+2*cfbDirEntrySize : workbook+3*cfbDirEntrySize]
	copy(nested, canonical[workbook:])
	copy(nested, biff8TestUTF16("WORKBOOK"))
	copy(storage, biff8TestUTF16("MBD1\x00"))
	storage[cfbDirNameLength], storage[cfbDirObjectType] = 10, 1
	binary.LittleEndian.PutUint32(storage[cfbDirChild:], 3)
	binary.LittleEndian.PutUint32(canonical[workbook+cfbDirRightSibling:], 2)

	if got := NormalizeXLSStreamNames(canonical); &got[0] != &canonical[0] {
		t.Error("a file was copied because of a stream in a nested storage")
	}
	renamed := bytes.Clone(canonical)
	copy(renamed[workbook:], biff8TestUTF16("WORKBOOK"))
	if !bytes.Equal(NormalizeXLSStreamNames(renamed), canonical) {
		t.Error("normalization did not rename the root workbook stream only")
	}
}

func TestXLSXParser_JSONOutput(t *testing.T) {
	data := createTestExcelBytes(t)
	p, err := NewXLSXParser("excelize")
	if err != nil {
		t.Fatalf("NewXLSXParser failed: %v", err)
	}

	// Default output format is "json"
	res := p.ParseWithResult(context.Background(), "test.xlsx", data)
	if res.Err != nil {
		t.Fatalf("ParseWithResult failed: %v", res.Err)
	}
	if !res.Produced() {
		t.Errorf("res.produced = %t, want true", res.Produced())
	}
	if len(res.JSON) != 1 {
		t.Fatalf("res.JSON = %#v, want one segmented HTML table item", res.JSON)
	}
	if res.JSON[0].ToMap()["doc_type_kwd"] != "table" {
		t.Errorf("item doc_type_kwd = %v, want table", res.JSON[0].ToMap()["doc_type_kwd"])
	}
}

func TestXLSXParser_ImagesDoNotRunOCR(t *testing.T) {
	var imageData bytes.Buffer
	if err := png.Encode(&imageData, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatalf("encode fixture: %v", err)
	}
	imageBytes := imageData.Bytes()
	f := excelize.NewFile()
	defer f.Close()
	if err := f.AddPictureFromBytes("Sheet1", "C3", &excelize.Picture{
		Extension: ".png",
		File:      imageBytes,
		Format:    &excelize.GraphicOptions{AltText: "sheet image"},
	}); err != nil {
		t.Fatalf("AddPictureFromBytes: %v", err)
	}
	var workbook bytes.Buffer
	if err := f.Write(&workbook); err != nil {
		t.Fatalf("write workbook: %v", err)
	}

	previous := deepdoctype.NativeDocAnalyzerFactory
	t.Cleanup(func() { deepdoctype.NativeDocAnalyzerFactory = previous })
	deepdoctype.SetNativeDocAnalyzerFactory(func() (deepdoctype.DocAnalyzer, bool) {
		return &deepdocpdf.MockDocAnalyzer{Healthy: true, OCRDetectErr: errors.New("xls OCR sentinel")}, true
	})

	p, err := NewXLSXParser("excelize")
	if err != nil {
		t.Fatalf("NewXLSXParser: %v", err)
	}
	ctx, cache := officeMediaTestContext()
	result := p.ParseWithResult(ctx, "with-image.xlsx", workbook.Bytes())
	if result.Err != nil {
		t.Fatalf("ParseWithResult: %v", result.Err)
	}
	var imageItem map[string]any
	for _, item := range ItemsToMaps(result.JSON) {
		if item["doc_type_kwd"] == "image" {
			imageItem = item
			break
		}
	}
	if imageItem == nil {
		t.Fatalf("image item missing: %+v", ItemsToMaps(result.JSON))
	}
	ref := requireOfficeMediaRef(t, imageItem)
	if ref.Format != officeMediaFormatXLSX || ref.MIME != "image/png" {
		t.Fatalf("media_ref = %+v, want xlsx image/png", ref)
	}
	if len(cache.puts) != 1 || string(cache.puts[0].data) != string(imageBytes) {
		t.Fatalf("cache writes = %+v, want the picture bytes", cache.puts)
	}
	if len(result.Warnings) != 0 {
		t.Fatalf("warnings = %v, want none for an admitted image", result.Warnings)
	}
}

func TestXLSXParser_CapsEmbeddedImageCount(t *testing.T) {
	const limit = 256
	t.Setenv("RAGFLOW_MEDIA_MAX_IMAGES_PER_RUN", "256")
	f := excelize.NewFile()
	defer f.Close()
	for i := 0; i <= limit; i++ {
		cell, err := excelize.CoordinatesToCellName(3, i+1)
		if err != nil {
			t.Fatalf("cell %d: %v", i, err)
		}
		if err := f.AddPictureFromBytes("Sheet1", cell, &excelize.Picture{Extension: ".png", File: officeTestPNG(t, i)}); err != nil {
			t.Fatalf("AddPictureFromBytes(%s): %v", cell, err)
		}
	}
	var workbook bytes.Buffer
	if err := f.Write(&workbook); err != nil {
		t.Fatalf("write workbook: %v", err)
	}

	previous := deepdoctype.NativeDocAnalyzerFactory
	t.Cleanup(func() { deepdoctype.NativeDocAnalyzerFactory = previous })
	deepdoctype.SetNativeDocAnalyzerFactory(func() (deepdoctype.DocAnalyzer, bool) {
		return &deepdocpdf.MockDocAnalyzer{Healthy: true}, true
	})
	p, err := NewXLSXParser("excelize")
	if err != nil {
		t.Fatalf("NewXLSXParser: %v", err)
	}
	ctx, _ := officeMediaTestContext()
	result := p.ParseWithResult(ctx, "many-images.xlsx", workbook.Bytes())
	if result.Err != nil {
		t.Fatalf("ParseWithResult: %v", result.Err)
	}
	imageCount := 0
	for _, item := range ItemsToMaps(result.JSON) {
		if item["doc_type_kwd"] == "image" {
			imageCount++
			requireOfficeMediaRef(t, item)
		}
	}
	if imageCount != limit {
		t.Fatalf("image items = %d, want %d", imageCount, limit)
	}
	if warnings := strings.Join(result.Warnings, "\n"); !strings.Contains(warnings, "stopped extracting embedded images after the 256-item run limit") {
		t.Fatalf("warnings = %q, want image-count limit warning", warnings)
	}
}

func biff8TestRecord(typ uint16, payload []byte) []byte {
	return append(binary.LittleEndian.AppendUint16(binary.LittleEndian.AppendUint16(nil, typ), uint16(len(payload))), payload...)
}

func biff8TestLabel(row, col uint16, text string) []byte {
	payload := make([]byte, 0, 9+len(text))
	payload = binary.LittleEndian.AppendUint16(payload, row)
	payload = binary.LittleEndian.AppendUint16(payload, col)
	payload = binary.LittleEndian.AppendUint16(payload, 0) // xf
	payload = binary.LittleEndian.AppendUint16(payload, uint16(len(text)))
	payload = append(payload, 0) // compressed 8-bit string
	payload = append(payload, text...)
	return biff8TestRecord(0x0204, payload)
}

func biff8TestNumber(row, col uint16, value float64) []byte {
	payload := make([]byte, 0, 14)
	payload = binary.LittleEndian.AppendUint16(payload, row)
	payload = binary.LittleEndian.AppendUint16(payload, col)
	payload = binary.LittleEndian.AppendUint16(payload, 0) // xf
	payload = binary.LittleEndian.AppendUint64(payload, math.Float64bits(value))
	return biff8TestRecord(0x0203, payload)
}

func biff8TestMergedCells(merges ...biff8MergeRange) []byte {
	payload := make([]byte, 0, 2+len(merges)*8)
	payload = binary.LittleEndian.AppendUint16(payload, uint16(len(merges)))
	for _, m := range merges {
		payload = binary.LittleEndian.AppendUint16(payload, uint16(m.Row1))
		payload = binary.LittleEndian.AppendUint16(payload, uint16(m.Row2))
		payload = binary.LittleEndian.AppendUint16(payload, uint16(m.Col1))
		payload = binary.LittleEndian.AppendUint16(payload, uint16(m.Col2))
	}
	return biff8TestRecord(0x00e5, payload)
}

func buildTestBIFF8Workbook(t *testing.T, sheets []struct {
	name    string
	records []byte
}) []byte {
	t.Helper()
	data, err := base64.StdEncoding.DecodeString(genuineBIFF8FixtureBase64)
	if err != nil {
		t.Fatalf("decode BIFF8 container: %v", err)
	}
	workbook := data[512 : 512+4096]
	clear(workbook)

	globalBOF := biff8TestRecord(0x0809, []byte{0, 6, 5, 0})
	sheetBOF := biff8TestRecord(0x0809, []byte{0, 6, 0x10, 0})
	eof := biff8TestRecord(0x000a, nil)

	stream := append([]byte{}, globalBOF...)
	boundOffsets := make([]int, len(sheets))
	for i, sh := range sheets {
		boundOffsets[i] = len(stream) + 4
		entry := append([]byte{0, 0, 0, 0, 0, 0, byte(len(sh.name)), 0}, []byte(sh.name)...)
		stream = append(stream, biff8TestRecord(0x0085, entry)...)
	}
	stream = append(stream, eof...)

	for i, sh := range sheets {
		binary.LittleEndian.PutUint32(stream[boundOffsets[i]:], uint32(len(stream)))
		stream = append(stream, sheetBOF...)
		stream = append(stream, sh.records...)
		stream = append(stream, eof...)
	}
	if len(stream) > len(workbook) {
		t.Fatalf("BIFF8 test stream (%d bytes) exceeds container (%d bytes)", len(stream), len(workbook))
	}
	copy(workbook, stream)
	return data
}

func TestXLSParser_IgnoresEmbeddedChartCells(t *testing.T) {
	// A worksheet chart is a nested BOF...EOF substream whose cached series
	// values reuse the cell records, numbered from A1.
	chart := func(text string) []byte {
		return slices.Concat(
			biff8TestRecord(0x0809, []byte{0, 6, 0x20, 0}),
			biff8TestLabel(0, 0, text),
			biff8TestLabel(5, 3, text),
			biff8TestRecord(0x000a, nil),
		)
	}
	data := buildTestBIFF8Workbook(t, []struct {
		name    string
		records []byte
	}{
		{name: "Charts", records: slices.Concat(
			biff8TestLabel(0, 0, "Fruit"), biff8TestLabel(0, 1, "Count"),
			biff8TestLabel(1, 0, "Apple"), biff8TestLabel(1, 1, "20"),
			chart("first"), chart("second"),
		)},
		{name: "Plain", records: slices.Concat(
			biff8TestLabel(0, 0, "City"), biff8TestLabel(1, 0, "Pune"),
		)},
	})
	original := slices.Clone(data)

	p, err := NewXLSParser("")
	if err != nil {
		t.Fatalf("NewXLSParser: %v", err)
	}
	res := p.ParseWithResult(t.Context(), "charts.xls", data)
	if res.Err != nil {
		t.Fatalf("ParseWithResult: %v", res.Err)
	}
	want := [][][]string{{{"Fruit", "Count"}, {"Apple", "20"}}, {{"City"}, {"Pune"}}}
	if len(res.JSON) != len(want) {
		t.Fatalf("items = %d, want %d", len(res.JSON), len(want))
	}
	for i, item := range res.JSON {
		td, ok := item.ToMap()["table"].(*entity.TableData)
		if !ok {
			t.Fatalf("sheet %d has no table: %#v", i+1, item.ToMap())
		}
		if got := tableutil.ResolveRows(td, tableutil.RowsTable); !slices.EqualFunc(got, want[i], slices.Equal) {
			t.Errorf("sheet %d rows = %q, want %q", i+1, got, want[i])
		}
	}
	if !slices.Equal(data, original) {
		t.Error("parsing modified the caller's bytes")
	}
}

func TestXLSParser_WritesLargeDecimalsInFull(t *testing.T) {
	data := buildTestBIFF8Workbook(t, []struct {
		name    string
		records []byte
	}{{name: "Ledger", records: slices.Concat(
		biff8TestLabel(0, 0, "Account"), biff8TestLabel(0, 1, "Balance"),
		biff8TestLabel(1, 0, "Cash"), biff8TestNumber(1, 1, 8450.25),
		biff8TestLabel(2, 0, "Receivables"), biff8TestNumber(2, 1, 1234567.89),
		biff8TestLabel(3, 0, "Loans"), biff8TestNumber(3, 1, -20500000.5),
		biff8TestLabel(4, 0, "Shares"), biff8TestNumber(4, 1, 1<<53), // whole numbers from 2^53 up are read as float64
		biff8TestLabel(5, 0, "Daily rate"), biff8TestNumber(5, 1, 0.0000421),
		biff8TestLabel(6, 0, "Ratio"), biff8TestNumber(6, 1, math.NaN()),
	)}})
	res := (&XLSParser{}).ParseWithResult(t.Context(), "ledger.xls", data)
	if res.Err != nil || len(res.JSON) != 1 {
		t.Fatalf("ParseWithResult: %d items, error %v", len(res.JSON), res.Err)
	}
	want := [][]string{
		{"Account", "Balance"},
		{"Cash", "8450.25"},
		{"Receivables", "1234567.89"},
		{"Loans", "-20500000.5"},
		{"Shares", "9007199254740992"},
		{"Daily rate", "0.0000421"},
		{"Ratio", "NaN"},
	}
	td, _ := res.JSON[0].ToMap()["table"].(*entity.TableData)
	if got := tableutil.ResolveRows(td, tableutil.RowsTable); !slices.EqualFunc(got, want, slices.Equal) {
		t.Errorf("rows = %q, want %q", got, want)
	}
}

func TestXLSParser_PreservesBIFF8MergedCellsAcrossSpacerRows(t *testing.T) {
	sheet1 := append([]byte{}, biff8TestLabel(0, 0, "Phase")...)
	sheet1 = append(sheet1, biff8TestLabel(0, 1, "Task")...)
	sheet1 = append(sheet1, biff8TestLabel(0, 2, "Doc")...)
	sheet1 = append(sheet1, biff8TestLabel(1, 0, "Design")...)
	sheet1 = append(sheet1, biff8TestLabel(1, 1, "Review")...)
	sheet1 = append(sheet1, biff8TestLabel(1, 2, "Spec")...)
	// Row 2 (1-based row 3) is intentionally omitted (blank spacer row inside merges).
	sheet1 = append(sheet1, biff8TestLabel(3, 2, "Report")...)
	sheet1 = append(sheet1, biff8TestMergedCells(
		biff8MergeRange{Row1: 1, Row2: 3, Col1: 0, Col2: 0},
		biff8MergeRange{Row1: 1, Row2: 3, Col1: 1, Col2: 1},
	)...)

	sheet2 := append([]byte{}, biff8TestLabel(0, 0, "Banner")...)
	sheet2 = append(sheet2, biff8TestLabel(1, 0, "K")...)
	sheet2 = append(sheet2, biff8TestLabel(1, 1, "V")...)
	sheet2 = append(sheet2, biff8TestMergedCells(
		biff8MergeRange{Row1: 0, Row2: 0, Col1: 0, Col2: 1},
	)...)

	data := buildTestBIFF8Workbook(t, []struct {
		name    string
		records []byte
	}{
		{name: "Plan", records: sheet1},
		{name: "Summary", records: sheet2},
	})

	p, err := NewXLSParser("excelize")
	if err != nil {
		t.Fatalf("NewXLSParser: %v", err)
	}
	res := p.ParseWithResult(t.Context(), "merged.xls", data)
	if res.Err != nil {
		t.Fatalf("ParseWithResult: %v", res.Err)
	}
	if len(res.JSON) != 2 {
		t.Fatalf("res.JSON len = %d, want 2", len(res.JSON))
	}

	td1, ok := res.JSON[0].ToMap()["table"].(*entity.TableData)
	if !ok || td1 == nil {
		t.Fatalf("sheet 1 missing TableData: %#v", res.JSON[0].ToMap())
	}
	if len(td1.Grid) != 4 {
		t.Fatalf("sheet 1 grid rows = %d, want 4 (header + 3 rows across vertical merge)", len(td1.Grid))
	}
	if td1.Grid[1][0].RowSpan != 3 || td1.Grid[1][1].RowSpan != 3 {
		t.Fatalf("sheet 1 row 1 spans = (%d, %d), want (3, 3)", td1.Grid[1][0].RowSpan, td1.Grid[1][1].RowSpan)
	}
	if !td1.Grid[3][0].Covered || !td1.Grid[3][1].Covered {
		t.Fatalf("sheet 1 row 3 covered = (%v, %v), want (true, true)", td1.Grid[3][0].Covered, td1.Grid[3][1].Covered)
	}
	resolved := tableutil.ResolveRows(td1, tableutil.RowsTable)
	if want := []string{"Design", "Review", "Report"}; !slices.Equal(resolved[3], want) {
		t.Fatalf("resolved row 3 = %v, want %v", resolved[3], want)
	}

	td2, ok := res.JSON[1].ToMap()["table"].(*entity.TableData)
	if !ok || td2 == nil {
		t.Fatalf("sheet 2 missing TableData: %#v", res.JSON[1].ToMap())
	}
	if td2.Grid[0][0].ColSpan != 2 || !td2.Grid[0][1].Covered {
		t.Fatalf("sheet 2 header merge = %+v, want ColSpan=2 + Covered", td2.Grid[0])
	}
}

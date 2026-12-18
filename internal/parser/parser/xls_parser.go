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
	"context"
	"fmt"
	"strings"
	"time"

	excel "github.com/jloor/go-excel-reader"
)

// CompoundDocumentSignature is the OLE compound-document magic
// (D0 CF 11 E0 ...), the on-disk container for legacy BIFF .xls.
// Shared with the tag source reader (internal/ingestion/component/tag_source.go),
// which applies the same magic check to legacy .xls tag files.
var CompoundDocumentSignature = []byte{0xd0, 0xcf, 0x11, 0xe0, 0xa1, 0xb1, 0x1a, 0xe1}

type XLSParser struct {
	ParseMethod                    string
	TCADPAPIServer                 string
	TCADPAPIKey                    string
	TCADPTableResultType           string
	TCADPMarkdownImageResponseType string
}

func NewXLSParser(_ string) (*XLSParser, error) {
	return &XLSParser{
		TCADPTableResultType:           "1",
		TCADPMarkdownImageResponseType: "1",
	}, nil
}

func (p *XLSParser) String() string {
	return "XLSParser"
}

func (p *XLSParser) ConfigureFromSetup(setup map[string]any) {
	if p == nil || setup == nil {
		return
	}
	if v, ok := setup["parse_method"].(string); ok && v != "" {
		p.ParseMethod = v
	}
	deprecatedChunkRows(setup, p.String())
	if v, ok := setup["tcadp_apiserver"].(string); ok && v != "" {
		p.TCADPAPIServer = v
	}
	if v, ok := setup["tcadp_api_key"].(string); ok {
		p.TCADPAPIKey = v
	}
	if v, ok := setup["table_result_type"].(string); ok && v != "" {
		p.TCADPTableResultType = v
	}
	if v, ok := setup["markdown_image_response_type"].(string); ok && v != "" {
		p.TCADPMarkdownImageResponseType = v
	}
}

func (p *XLSParser) ParseWithResult(ctx context.Context, filename string, data []byte) ParseResult {
	if err := checkWPSLicense(ctx, filename); err != nil {
		return ParseResult{Err: err}
	}
	method := normalizeXLSXParseMethod(p.ParseMethod)
	switch method {
	case "tcadp":
		return parseWithTCADP(
			ctx, filename, data, "XLS",
			p.TCADPAPIServer, p.TCADPAPIKey,
			p.TCADPTableResultType, p.TCADPMarkdownImageResponseType,
		)
	case "", "excelize", "biff", "biff8":
		// Continue with the local BIFF8 parser.
	default:
		// PDF-specific methods like "DeepDOC" / "PaddleOCR" / "MinerU"
		// are meaningless for XLS; treat them as the default BIFF8 path,
		// matching Python's behaviour where parse_method is irrelevant
		// for spreadsheet processing.
	}

	items, sheetsCount, err := parseBIFF8Bytes(ctx, data)
	if err := ctx.Err(); err != nil {
		return ParseResult{Err: err}
	}
	if err != nil {
		return ParseResult{Err: fmt.Errorf("xls parse: %w", err)}
	}

	return ParseResult{
		File: map[string]any{"name": filename, "format": "xls", "sheets": sheetsCount},
		JSON: MapsToItems(items),
	}
}

func parseBIFF8Bytes(ctx context.Context, data []byte) ([]map[string]any, int, error) {
	reader, err := excel.OpenXLS(bytes.NewReader(data), excel.WithErrorValues(true))
	if err != nil {
		return nil, 0, fmt.Errorf("open BIFF workbook: %w", err)
	}
	defer reader.Close()

	mergesBySheet := biff8ReadWorksheetMerges(ctx, data)
	sheetCount := reader.SheetCount()
	items := make([]map[string]any, 0, sheetCount)
	for sheetIndex := 0; reader.NextSheet(); sheetIndex++ {
		if err := ctx.Err(); err != nil {
			return nil, sheetCount, err
		}
		var ranges []mergeRange
		if sheetIndex < len(mergesBySheet) {
			ranges = mergesBySheet[sheetIndex]
		}
		records, dataRows, headerRow := readBIFF8Records(ctx, reader, ranges)
		if err := ctx.Err(); err != nil {
			return nil, sheetCount, err
		}
		items = append(items, buildSheetItems(records, reader.SheetName(), sheetIndex+1, headerRow, dataRows, nil, ranges)...)
	}
	if err := reader.Err(); err != nil {
		return nil, sheetCount, fmt.Errorf("read BIFF workbook: %w", err)
	}
	return items, sheetCount, nil
}

func readBIFF8Records(ctx context.Context, reader excel.Reader, ranges []mergeRange) ([][]string, []int, int) {
	// Skip leading blank rows so the first non-empty row remains the header,
	// then retain subsequent empty rows so buildSheetItems / clampMergeRanges
	// can keep vertical merge geometry intact across spacer rows inside a merge.
	// Unmerged empty rows are dropped later by buildSheetItems.
	type numberedRow struct {
		number int
		cells  []string
	}

	rows := make([]numberedRow, 0)
	for reader.Read() {
		if ctx.Err() != nil {
			return nil, nil, 0
		}
		cells := make([]string, reader.FieldCount())
		for col := range cells {
			cells[col] = SpreadsheetCellString(reader.GetValue(col))
		}
		if len(rows) == 0 && rowIsEmpty(cells) {
			continue
		}
		rows = append(rows, numberedRow{number: reader.RowIndex() + 1, cells: cells})
	}
	if len(rows) == 0 {
		return nil, nil, 0
	}

	headerRow := rows[0].number
	if mergeTouchesRow(ranges, headerRow) {
		padRowToWidth(&rows[0].cells, mergeExtentCol(ranges))
	}

	records := make([][]string, 0, len(rows))
	dataRows := make([]int, 0, len(rows)-1)
	records = append(records, rows[0].cells)
	for _, row := range rows[1:] {
		records = append(records, row.cells)
		dataRows = append(dataRows, row.number)
	}
	records = trimTrailingEmptyColumns(cleanIllegalControlChars(records))
	return records, dataRows, headerRow
}

// SpreadsheetCellString renders one BIFF cell as text: times use RFC3339,
// nil is empty, everything else is Sprint'd and trimmed by the caller.
// Shared with the tag source reader (internal/ingestion/component/tag_source.go).
func SpreadsheetCellString(value any) string {
	switch value := value.(type) {
	case nil:
		return ""
	case time.Time:
		return value.Format(time.RFC3339)
	default:
		return fmt.Sprint(value)
	}
}

func rowIsEmpty(row []string) bool {
	for _, cell := range row {
		if strings.TrimSpace(cell) != "" {
			return false
		}
	}
	return true
}

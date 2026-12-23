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

	"github.com/xuri/excelize/v2"
)

type XLSXParser struct {
	textOnly                       bool
	ParseMethod                    string
	TCADPAPIServer                 string
	TCADPAPIKey                    string
	TCADPTableResultType           string
	TCADPMarkdownImageResponseType string
}

func NewXLSXParser(_ string) (*XLSXParser, error) {
	return &XLSXParser{
		TCADPTableResultType:           "1",
		TCADPMarkdownImageResponseType: "1",
	}, nil
}

func (p *XLSXParser) String() string {
	return "XLSXParser"
}

func (p *XLSXParser) ConfigureFromSetup(setup map[string]any) {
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

func normalizeXLSXParseMethod(raw string) string {
	method := strings.ToLower(strings.TrimSpace(raw))
	if method == "tcadp parser" || method == "tcadp" {
		return "tcadp"
	}
	// "deepdoc" / "deepdoc parser" is the default spreadsheet parse_method
	// (see schema.ParserParam.Defaults and the matching Python ParserParam),
	// and the DSL templates ship "DeepDOC". Normalize to "" so the default
	// Excelize/CSV path is taken by all three spreadsheet parsers, mirroring
	// rag/flow/parser/parser.py:_spreadsheet which only special-cases
	// "tcadp parser" and routes every other value to the default parser.
	if method == "deepdoc" || method == "deepdoc parser" {
		return ""
	}
	return method
}

func (p *XLSXParser) ParseWithResult(ctx context.Context, filename string, data []byte) ParseResult {
	if err := checkWPSLicense(ctx, filename); err != nil {
		return ParseResult{Err: err}
	}
	method := normalizeXLSXParseMethod(p.ParseMethod)
	switch method {
	case "tcadp":
		return parseWithTCADP(
			ctx, filename, data, "XLSX",
			p.TCADPAPIServer, p.TCADPAPIKey,
			p.TCADPTableResultType, p.TCADPMarkdownImageResponseType,
		)
	case "", "excelize":
		// Continue with the local Excelize parser.
	default:
		// PDF-specific methods like "DeepDOC" / "PaddleOCR" / "MinerU"
		// are meaningless for XLSX; treat them as the default excelize path,
		// matching Python's behaviour where parse_method is irrelevant
		// for spreadsheet processing.
	}

	var sink *officeMediaSink
	if !p.textOnly {
		sink = newOfficeMediaSink(ctx, officeMediaFormatXLSX)
	}
	items, warnings, sheets, err := parseXLSXBytes(data, sink)
	if err == nil {
		if sink != nil && sink.err != nil {
			return ParseResult{Err: sink.err}
		}
		if ctx.Err() != nil {
			return ParseResult{Err: ctx.Err()}
		}
		warnings = append(warnings, sink.warnings()...)
		return xlsxParseResult(filename, items, warnings, sheets)
	}
	if ctx.Err() != nil {
		return ParseResult{Err: ctx.Err()}
	}

	normalized, normalizeWarnings, changed, normalizeErr := normalizeXLSXForRead(data)
	if normalizeErr != nil {
		return ParseResult{Err: fmt.Errorf("xlsx parse: %w; normalize: %v", err, normalizeErr)}
	}
	if !changed {
		return ParseResult{Err: fmt.Errorf("xlsx parse: %w", err)}
	}
	// Normalization changes only workbook sheet names. Reuse source memo and
	// admissions: already cached image bytes are identical on the second pass.
	items, warnings, sheets, retryErr := parseXLSXBytes(normalized, sink)
	if retryErr != nil {
		return ParseResult{Err: fmt.Errorf("xlsx parse: %w; retry after normalization: %v", err, retryErr)}
	}
	if sink != nil && sink.err != nil {
		return ParseResult{Err: sink.err}
	}
	if ctx.Err() != nil {
		return ParseResult{Err: ctx.Err()}
	}
	warnings = append(normalizeWarnings, warnings...)
	warnings = append(warnings, sink.warnings()...)
	return xlsxParseResult(filename, items, warnings, sheets)
}

func parseXLSXBytes(data []byte, sink *officeMediaSink) ([]map[string]any, []string, int, error) {
	// Built-in short dates (numFmtId 14, 22) follow the reader's locale;
	// excelize otherwise prints "mm-dd-yy", a two-digit year in US order.
	f, err := excelize.OpenReader(bytes.NewReader(data), excelize.Options{ShortDatePattern: "yyyy-mm-dd"})
	if err != nil {
		return nil, nil, 0, fmt.Errorf("open XLSX: %w", err)
	}
	defer f.Close()

	sheets := f.GetSheetList()
	// Excelize matches sheet names with EqualFold, but date formats use exact
	// names. Trigger the sheet-name normalization retry before reading any rows
	// or images if those lookups could select different worksheets.
	for i, sheet := range sheets {
		if containsEqualFold(sheets[:i], sheet) {
			return nil, nil, len(sheets), fmt.Errorf("ambiguous XLSX sheet name %q", sheet)
		}
	}

	dates := readXLSXDateFormats(f)
	items := make([]map[string]any, 0)
	warnings := make([]string, 0)
	for sheetIdx, sheet := range sheets {
		records, dataRows, headerRow, ranges, sheetWarnings, err := readSpreadsheetRecords(f, sheet, dates)
		if err != nil {
			return nil, warnings, len(sheets), err
		}
		warnings = append(warnings, sheetWarnings...)
		images, imageWarnings := extractXLSXImages(f, sheet, sink)
		for _, image := range images {
			row, _ := numericItemInt(image["row_start"])
			col, _ := numericItemInt(image["col_start"])
			image["sheet_index"] = sheetIdx + 1
			image["positions"] = [][]float64{{float64(sheetIdx + 1), float64(row), float64(row), float64(col), float64(col)}}
		}
		// One wire shape for every spreadsheet sheet: segmented HTML tables
		// with row-aligned positions, images interleaved at their anchors.
		items = append(items, buildSheetItems(records, sheet, sheetIdx+1, headerRow, dataRows, images, ranges)...)
		warnings = append(warnings, imageWarnings...)
	}
	return items, warnings, len(sheets), nil
}

func xlsxParseResult(filename string, items []map[string]any, warnings []string, sheets int) ParseResult {
	return ParseResult{
		File:     map[string]any{"name": filename, "format": "xlsx", "sheets": sheets},
		JSON:     MapsToItems(items),
		Warnings: warnings,
	}
}

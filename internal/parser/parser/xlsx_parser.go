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
	"strconv"
	"strings"
	"time"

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

	dates := readXLSXDateFormats(f)
	sheets := f.GetSheetList()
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

type xlsxDateFormats struct {
	byStyle  map[int]string
	date1904 bool
}

// Keep the precision of regional year/month and month/day formats. The
// document language is optional, and independent of the server's locale.
// An empty layout means that the ID alone cannot distinguish date from time.
func xlsxDateLayout(id int, language string) string {
	if id == 32 || id == 33 {
		return time.TimeOnly
	}
	lang, tag, _ := strings.Cut(language, "-")
	region, _, _ := strings.Cut(tag, "-")
	switch lang {
	case "ja":
		switch id {
		case 34, 52, 55:
			return "2006年1月"
		case 35, 53, 56:
			return "1月2日"
		}
		return time.DateOnly
	case "ko":
		switch id {
		case 28, 29, 51, 53, 54, 58:
			return "01-02"
		}
		return time.DateOnly
	case "zh":
		switch id {
		case 34, 35, 55, 56:
			return time.TimeOnly
		}
		switch region {
		case "hant", "tw":
			if id == 52 || id == 53 {
				return time.TimeOnly
			}
		case "hans", "cn":
			switch id {
			case 27, 36, 50, 52, 57:
				return "2006年1月"
			case 28, 29, 51, 53, 54, 58:
				return "1月2日"
			}
		}
	}
	switch id {
	case 34, 35, 52, 53, 55, 56:
		return ""
	}
	return time.DateOnly
}

// Excelize leaves regional built-ins as serials when no locale is forced.
// Only handle those styles, leaving explicit format codes to Excelize.
func readXLSXDateFormats(f *excelize.File) xlsxDateFormats {
	var dates xlsxDateFormats
	if f.Styles == nil || f.Styles.CellXfs == nil {
		return dates
	}
	custom := make(map[int]bool)
	if f.Styles.NumFmts != nil {
		for _, format := range f.Styles.NumFmts.NumFmt {
			if format != nil {
				custom[format.NumFmtID] = true
			}
		}
	}
	var language string
	dates.byStyle = make(map[int]string)
	for i, style := range f.Styles.CellXfs.Xf {
		if style.NumFmtID == nil || custom[*style.NumFmtID] {
			continue
		}
		id := *style.NumFmtID
		if (27 <= id && id <= 36) || (50 <= id && id <= 58) {
			if len(dates.byStyle) == 0 {
				if props, err := f.GetDocProps(); err == nil {
					language = strings.ReplaceAll(strings.ToLower(strings.TrimSpace(props.Language)), "_", "-")
				}
			}
			dates.byStyle[i] = xlsxDateLayout(id, language)
		}
	}
	if len(dates.byStyle) == 0 {
		return dates
	}
	if props, err := f.GetWorkbookProps(); err == nil && props.Date1904 != nil {
		dates.date1904 = *props.Date1904
	}
	return dates
}

func (d xlsxDateFormats) apply(f *excelize.File, sheet string, rows [][]string) {
	if len(d.byStyle) == 0 {
		return
	}
	for r, row := range rows {
		for c, value := range row {
			if value == "" || (value[0] != '.' && (value[0] < '0' || value[0] > '9')) {
				continue
			}
			serial, err := strconv.ParseFloat(value, 64)
			if err != nil || serial < 0 || serial > 2958465 {
				continue
			}
			axis := cellAxis(r+1, c+1)
			style, err := f.GetCellStyle(sheet, axis)
			layout, ok := d.byStyle[style]
			if err != nil || !ok {
				continue
			}
			kind, err := f.GetCellType(sheet, axis)
			if err != nil || (kind != excelize.CellTypeNumber && kind != excelize.CellTypeUnset) {
				continue
			}
			if layout == "" {
				switch {
				case serial < 1:
					layout = time.TimeOnly
				case serial == float64(int(serial)):
					layout = time.DateOnly
				default:
					layout = time.DateTime
				}
			}
			if dt, err := excelize.ExcelDateToTime(serial, d.date1904); err == nil {
				row[c] = dt.Format(layout)
			}
		}
	}
}

func xlsxParseResult(filename string, items []map[string]any, warnings []string, sheets int) ParseResult {
	return ParseResult{
		File:     map[string]any{"name": filename, "format": "xlsx", "sheets": sheets},
		JSON:     MapsToItems(items),
		Warnings: warnings,
	}
}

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

// CSVParser emits ordered spreadsheet row items in structured JSON.
// Illegal control characters are replaced with spaces; final chunking is
// owned by GeneralChunker.
//
// It implements the ParseResultProducer contract so the dispatch seam in
// parser_dispatch.go routes .csv files through the structured path.

package parser

import (
	"context"
	"encoding/csv"
	"fmt"
	"strings"
	"unicode/utf8"

	"ragflow/internal/parser/charset"
)

const csvSheetName = "Data"

// CSVQAFieldCountsKey carries source record widths parallel to table positions
// so the QA chunker can distinguish short records from empty fields.
const CSVQAFieldCountsKey = "_csv_qa_field_counts"

// csvDelimiters are the separators a spreadsheet actually writes into a file
// named ".csv". Excel writes the list separator of the machine's locale, which
// is a semicolon across most of Europe, and a tab separated export is routinely
// saved as .csv. Mirrors CSV_DELIMITERS in deepdoc/parser/excel_parser.py.
var csvDelimiters = []rune{',', ';', '\t', '|'}

// How much of the file the separator detection looks at. A separator that
// holds for the first rows holds for the file.
const (
	csvSampleBytes = 64 * 1024
	csvSampleRows  = 20
)

// CSVParser reads RFC-4180 CSV data and emits structured table JSON items.
type CSVParser struct {
	// QAPairs enables CSV parsing for dedicated question-and-answer consumers.
	QAPairs                        bool
	ParseMethod                    string
	TCADPAPIServer                 string
	TCADPAPIKey                    string
	TCADPTableResultType           string
	TCADPMarkdownImageResponseType string
}

func NewCSVParser() *CSVParser {
	return &CSVParser{
		TCADPTableResultType:           "1",
		TCADPMarkdownImageResponseType: "1",
	}
}

func (p *CSVParser) String() string {
	return "CSVParser"
}

func (p *CSVParser) ConfigureFromSetup(setup map[string]any) {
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

// ParseWithResult implements ParseResultProducer. It reads CSV rows and emits
// a header item followed by ordered data-row items.
// When TCADP parse_method is configured, the file is dispatched to
// the Tencent Cloud Document Parsing API.
func (p *CSVParser) ParseWithResult(ctx context.Context, filename string, data []byte) ParseResult {
	method := normalizeXLSXParseMethod(p.ParseMethod)
	switch method {
	case "tcadp":
		return parseWithTCADP(
			ctx, filename, data, "CSV",
			p.TCADPAPIServer, p.TCADPAPIKey,
			p.TCADPTableResultType, p.TCADPMarkdownImageResponseType,
		)
	case "", "csv":
		// Continue with the local CSV parser.
	default:
		// PDF-specific methods like "DeepDOC" / "PaddleOCR" / "MinerU"
		// are meaningless for CSV; treat them as the default CSV path,
		// matching Python's behaviour where parse_method is irrelevant
		// for CSV processing.
	}

	decoded, encName := charset.DecodeToUTF8(data, "text/csv")
	text := string(decoded)
	if strings.TrimSpace(text) == "" {
		return ParseResult{
			File: map[string]any{
				"name":     filename,
				"size":     len(data),
				"encoding": encName,
				"format":   "csv",
				"sheets":   1,
			},
		}
	}

	records, err := newCSVReader(text, detectCSVDelimiter(text, p.QAPairs)).ReadAll()
	if err != nil {
		return ParseResult{Err: fmt.Errorf("csv parse: %w", err)}
	}

	// Normalize columns the spreadsheet reader drops before measuring
	// record widths. Keep real short records distinct from padded cells.
	records = trimTrailingEmptyColumns(cleanIllegalControlChars(records))
	widths := make([]int, len(records))
	for i, record := range records {
		widths[i] = len(record)
	}

	dataRows := make([]int, len(records)-1)
	for i := range dataRows {
		dataRows[i] = i + 2
	}
	// One wire shape for csv as for xlsx: a single segmented HTML table with
	// row-aligned positions (csv has no in-cell image anchors).
	items := buildSheetItems(records, csvSheetName, 1, 1, dataRows, nil, nil)
	for _, item := range items {
		positions, _ := item["positions"].([][]float64)
		counts := make([]int, 0, len(positions))
		for _, position := range positions {
			counts = append(counts, widths[int(position[1])-1])
		}
		item[CSVQAFieldCountsKey] = counts
	}
	return ParseResult{
		File: map[string]any{
			"name":     filename,
			"size":     len(data),
			"encoding": encName,
			"format":   "csv",
			"sheets":   1,
		},
		JSON: MapsToItems(items),
	}
}

// newCSVReader reads text with the given separator, leniently, the same way for
// the separator detection and for the rows themselves.
func newCSVReader(text string, comma rune) *csv.Reader {
	reader := csv.NewReader(strings.NewReader(text))
	reader.Comma = comma
	reader.LazyQuotes = true
	// TrimLeadingSpace also trims a tab when the tab is the separator, which
	// would swallow the empty field in "Widget\t\t12".
	reader.TrimLeadingSpace = comma != '\t'
	reader.FieldsPerRecord = -1 // Allow variable column counts, matching Python csv.reader behaviour.
	return reader
}

// detectCSVDelimiter returns the separator text was written with, defaulting
// to a comma. encoding/csv reads with a comma by default, and reading a
// semicolon separated export that way does not fail: every row becomes a
// single column holding the whole line, separators included.
func detectCSVDelimiter(text string, qaPairs bool) rune {
	sample, truncated := text, false
	if len(text) > csvSampleBytes {
		cut := csvSampleBytes
		for cut > 0 && !utf8.RuneStart(text[cut]) {
			cut--
		}
		sample, truncated = text[:cut], true
	}
	best, bestColumns := ',', 0
	for _, delimiter := range csvDelimiters {
		columns, _, _ := consistentColumnCount(sample, delimiter, truncated, false, qaPairs)
		if qaPairs && columns == 2 {
			return delimiter
		}
		if columns > bestColumns {
			best, bestColumns = delimiter, columns
		}
	}
	// Standalone CSV consumers have no pipeline hint. Keep a regular
	// delimiter match (and irregular comma tables); only recover from
	// the one-column comma fallback when exactly one alternate separator
	// explains at least two pairs and a short record after a pair.
	if !qaPairs && (bestColumns > 0 || hasCSVCommaFields(sample)) {
		return best
	}
	var alternate rune
	for _, delimiter := range csvDelimiters {
		columns, matched, continued := consistentColumnCount(sample, delimiter, truncated, true, true)
		if columns != 2 {
			continue
		}
		if qaPairs {
			return delimiter
		}
		if matched < 2 || !continued {
			continue
		}
		if alternate != 0 {
			return best
		}
		alternate = delimiter
	}
	if alternate != 0 {
		return alternate
	}
	return best
}

// hasCSVCommaFields protects irregular comma-separated tables from being
// reinterpreted as two-column exports.
func hasCSVCommaFields(sample string) bool {
	reader := newCSVReader(sample, ',')
	for i := 0; i < csvSampleRows; i++ {
		row, err := reader.Read()
		if err != nil {
			break
		}
		if len(row) > 1 && !isBlankCSVRow(row) {
			return true
		}
	}
	return false
}

// consistentColumnCount returns the columns per row under delimiter, or 0 when
// the rows disagree. A separator the file was not written with either does not
// occur at all (one column) or occurs by accident, and then the rows do not
// line up. Requiring the same count on every row is what keeps a comma inside a
// sentence, or a semicolon inside a quoted field, from being read as a
// separator.
//
// When truncated is set, the sample is a prefix of a longer file, so the row it
// ends in stops wherever the read did, between two fields or inside a quoted
// one. That row is left out rather than counted as having fewer columns, also
// when it is the last of the csvSampleRows rows sampled.
//
// When skipContinuationRows is set, a one-cell row that follows a multi-cell row
// is neutral: it neither establishes nor contradicts the record width. That is
// the shape of a Q&A continuation line, which must not hide the file's real
// separator. A one-cell row before the first multi-cell row still counts, so a
// genuinely single-column header is not silently reinterpreted.
func consistentColumnCount(sample string, delimiter rune, truncated, skipContinuationRows, qaPairs bool) (width, matched int, continued bool) {
	reader := newCSVReader(sample, delimiter)
	type sampledRow struct {
		width int
		kept  bool
	}
	var rows []sampledRow
	sawMultiCell := false
	for len(rows) < csvSampleRows {
		row, err := reader.Read()
		if err != nil {
			break
		}
		if isBlankCSVRow(row) {
			continue
		}
		width := len(row)
		// For Q&A, only columns beyond the pair can be empty padding.
		// Keep the second field even when the answer is explicitly empty.
		for qaPairs && width > 2 && strings.TrimSpace(row[width-1]) == "" {
			width--
		}
		kept := !(skipContinuationRows && width == 1 && sawMultiCell)
		rows = append(rows, sampledRow{width: width, kept: kept})
		if width > 1 {
			sawMultiCell = true
		}
	}
	if truncated && len(rows) > 1 && reader.InputOffset() == int64(len(sample)) {
		rows = rows[:len(rows)-1]
	}
	for _, row := range rows {
		if !row.kept {
			if matched > 0 {
				continued = true
			}
			continue
		}
		if width != 0 && row.width != width {
			return 0, 0, false
		}
		width = row.width
		matched++
	}
	if width > 1 {
		return width, matched, continued
	}
	return 0, 0, false
}

// isBlankCSVRow reports whether every cell of row is empty or whitespace; such
// a row says nothing about the separator.
func isBlankCSVRow(row []string) bool {
	for _, cell := range row {
		if strings.TrimSpace(cell) != "" {
			return false
		}
	}
	return true
}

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
	"ragflow/internal/parser/tableutil"
)

const csvSheetName = "Data"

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

	records, err := newCSVReader(text, detectCSVDelimiter(text)).ReadAll()
	if err != nil {
		return ParseResult{Err: fmt.Errorf("csv parse: %w", err)}
	}

	// Clean illegal control characters from all cells.
	records = trimTrailingEmptyColumns(cleanIllegalControlChars(records))

	return ParseResult{
		File: map[string]any{
			"name":     filename,
			"size":     len(data),
			"encoding": encName,
			"format":   "csv",
			"sheets":   1,
		},
		JSON: []DocItem{csvTableItem(records)},
	}
}

// CSV has no merged cells or image anchors. Build the same table and position
// matrix as a worksheet, without padding short records to the header width.
// QA needs to distinguish a continuation ("more") from an empty answer ("more,").
func csvTableItem(records [][]string) TableItem {
	rows := make([][]tableutil.CellInput, 0, len(records))
	matrix := make([][]float64, 0, len(records))
	for i, record := range records {
		start, end := 1, len(record)
		if i > 0 {
			start, end = nonEmptyColumnRange(record)
			if start == 0 {
				continue
			}
		}
		row := make([]tableutil.CellInput, len(record))
		for j, cell := range record {
			row[j].Text = strings.TrimSpace(cell)
		}
		rows = append(rows, row)
		n := float64(i + 1)
		matrix = append(matrix, []float64{1, n, n, float64(start), float64(end)})
	}
	return TableItem{
		Table:     tableutil.BuildTableData(rows, []bool{true}, csvSheetName),
		Sheet:     csvSheetName,
		Positions: SpreadsheetPositions(matrix),
		Extra:     map[string]any{"sheet_index": 1},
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
func detectCSVDelimiter(text string) rune {
	sample, truncated := text, false
	if len(text) > csvSampleBytes {
		cut := csvSampleBytes
		for cut > 0 && !utf8.RuneStart(text[cut]) {
			cut--
		}
		sample, truncated = text[:cut], true
	}
	best, bestColumns := ',', 0
	fallback, candidates := ',', 0
	for _, delimiter := range csvDelimiters {
		columns, matches, rows := csvSampleWidth(sample, delimiter, truncated)
		if columns < 2 {
			continue
		}
		candidates++
		if matches == rows && columns > bestColumns {
			best, bestColumns = delimiter, columns
		} else if matches*2 > rows {
			fallback = delimiter
		}
	}
	// A continuation in a Q&A export can break an otherwise stable table.
	// Only relax the consistency rule if a single separator splits the first
	// record and a strict majority of records agree with that width.
	if bestColumns == 0 && candidates == 1 && fallback != ',' {
		// Punctuation followed by a space throughout the sample is also
		// common in plain prose. Require at least one unpadded separator.
		sep := string(fallback)
		if strings.Count(sample, sep) > strings.Count(sample, sep+" ") {
			return fallback
		}
	}
	return best
}

// csvSampleWidth reports the first nonblank record's width, the number of
// records with that width and the total number of nonblank records sampled.
//
// When truncated is set, the sample is a prefix of a longer file, so the row it
// ends in stops wherever the read did, between two fields or inside a quoted
// one. That row is left out rather than counted as having fewer columns, also
// when it is the last of the csvSampleRows rows sampled.
func csvSampleWidth(sample string, delimiter rune, truncated bool) (columns, matches, rows int) {
	reader := newCSVReader(sample, delimiter)
	for rows < csvSampleRows {
		row, err := reader.Read()
		if err != nil {
			break
		}
		if truncated && rows > 0 && reader.InputOffset() == int64(len(sample)) {
			break
		}
		if isBlankCSVRow(row) {
			continue
		}
		if rows == 0 {
			columns = len(row)
		}
		if len(row) == columns {
			matches++
		}
		rows++
	}
	return columns, matches, rows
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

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
	"path/filepath"
	"strings"
	"unicode/utf8"

	"ragflow/internal/parser/charset"
)

const csvSheetName = "Data"

// csvDelimiters are the separators a spreadsheet actually writes into a file
// named ".csv". Excel writes the list separator of the machine's locale, which
// is a semicolon across most of Europe, and a tab-separated export is routinely
// saved as .csv.
var csvDelimiters = []rune{',', ';', '\t', '|'}

// How much of the file the separator detection looks at. A separator that
// holds for the first rows holds for the file.
const (
	csvSampleBytes = 64 * 1024
	csvSampleRows  = 20
)

// CSVParser reads RFC-4180 CSV data and emits structured table JSON items.
type CSVParser struct {
	charsetLanguage
}

func NewCSVParser() *CSVParser {
	return &CSVParser{}
}

func (p *CSVParser) String() string {
	return "CSVParser"
}

func (p *CSVParser) ConfigureFromSetup(setup map[string]any) {
	if p == nil || setup == nil {
		return
	}
	deprecatedChunkRows(setup, p.String())
}

// ParseWithResult implements ParseResultProducer. It reads CSV rows and emits
// a header item followed by ordered data-row items.
func (p *CSVParser) ParseWithResult(ctx context.Context, filename string, data []byte) ParseResult {

	decoded, encName := charset.DecodeToUTF8(data, "text/csv", p.language)
	// encoding/csv only ends a record at LF or CRLF; a bare CR (the CSV a Mac
	// writes) would join every row into one.
	text := normalizeTextNewlines(string(decoded))
	if strings.TrimSpace(text) == "" {
		return ParseResult{
			File: map[string]any{
				"name":     filename,
				"size":     len(data),
				"encoding": encName,
				"format":   delimitedFileFormat(filename),
				"sheets":   1,
			},
		}
	}

	format := delimitedFileFormat(filename)
	delimiter := '\t'
	if format == "csv" {
		delimiter = detectCSVDelimiter(text)
	}
	records, err := newCSVReader(text, delimiter).ReadAll()
	if err != nil {
		return ParseResult{Err: fmt.Errorf("%s parse: %w", format, err)}
	}

	// Clean illegal control characters from all cells.
	records = trimTrailingEmptyColumns(cleanIllegalControlChars(records))

	dataRows := make([]int, len(records)-1)
	for i := range dataRows {
		dataRows[i] = i + 2
	}
	// One wire shape for csv as for xlsx: a single segmented HTML table with
	// row-aligned positions (csv has no in-cell image anchors).
	items := MapsToItems(buildSheetItems(records, csvSheetName, 1, 1, dataRows, nil, nil))
	markDelimitedPadding(items, records)
	return ParseResult{
		File: map[string]any{
			"name":     filename,
			"size":     len(data),
			"encoding": encName,
			"format":   format,
			"sheets":   1,
		},
		JSON: items,
	}
}

func delimitedFileFormat(filename string) string {
	if strings.EqualFold(filepath.Ext(filename), ".tsv") {
		return "tsv"
	}
	return "csv"
}

// A missing field is different from an explicit trailing delimiter for QA.
// The renderer skips blank rows, so use source row numbers rather than grid indices.
func markDelimitedPadding(items []DocItem, records [][]string) {
	for _, item := range items {
		table, ok := item.(TableItem)
		if !ok || table.Table == nil {
			continue
		}
		for i, pos := range table.Positions {
			box, ok := pos.(RowColumnBox)
			if !ok || box.R0 < 1 || box.R0 > len(records) || i >= len(table.Table.Grid) {
				continue
			}
			row := table.Table.Grid[i]
			for col := len(records[box.R0-1]); col < len(row); col++ {
				row[col].Padding = true
			}
		}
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
	reader.FieldsPerRecord = -1 // Allow variable column counts per record.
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

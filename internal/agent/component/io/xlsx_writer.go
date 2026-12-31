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

// Package io — XLSX writer for the Message component's "Excel" export
// format.
//
// Every Markdown table found in the content becomes its own sheet (named
// after the closest preceding title line, sanitized to Excel's 31-char
// sheet-name rules), numeric-looking cells are coerced to native
// numbers, and content without any table falls back to a single
// "Data" sheet holding the whole text.

package io

import (
	"bytes"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/xuri/excelize/v2"
)

// XLSXOptions is the public contract for the XLSX writer, reserved for
// future header/footer support.
type XLSXOptions struct{}

var (
	thousandSepRe = regexp.MustCompile(`^[+-]?\d{1,3}(,\d{3})+(\.\d+)?$`)
	intRe         = regexp.MustCompile(`^[+-]?\d+$`)
	floatRe       = regexp.MustCompile(`^[+-]?(\d+\.\d+|\d+\.|\.\d+)([eE][+-]?\d+)?$`)
	floatExpRe    = regexp.MustCompile(`^[+-]?\d+[eE][+-]?\d+$`)
	leadingZeroRe = regexp.MustCompile(`^[+-]?0\d+$`)

	xlsxBoundaryRe  = regexp.MustCompile("^( {4}|\\t| {0,3}#{1,6}[ \\t])")
	xlsxFenceRe     = regexp.MustCompile("^(```+|~~~+)")
	separatorCellRe = regexp.MustCompile(`^:?(-+):?$`)
)

// xlsxCell converts cell text to a native numeric type when it is safe,
// so Excel stores real number cells instead of text. Values with leading
// zeros ("00123") stay text to avoid losing information, and thousand
// separators ("1,234.5") are stripped before numeric detection.
func xlsxCell(cell string) any {
	value := strings.TrimSpace(cell)
	if value == "" {
		return ""
	}
	if leadingZeroRe.MatchString(value) {
		return cell
	}
	candidate := value
	if thousandSepRe.MatchString(value) {
		candidate = strings.ReplaceAll(value, ",", "")
	}
	if intRe.MatchString(candidate) {
		if n, err := strconv.Atoi(candidate); err == nil {
			return n
		}
		return cell
	}
	if floatRe.MatchString(candidate) || floatExpRe.MatchString(candidate) {
		if f, err := strconv.ParseFloat(candidate, 64); err == nil {
			return f
		}
		return cell
	}
	return cell
}

// splitTableRow returns the trimmed cells of a Markdown table line. Empty cells
// are kept, so that every value stays in its column, and "\|" is a literal pipe
// inside a cell.
func splitTableRow(line string) []string {
	line = strings.TrimPrefix(strings.TrimSpace(line), "|")
	var cells []string
	var cell strings.Builder
	for i := 0; i < len(line); i++ {
		switch {
		case line[i] == '\\' && i+1 < len(line) && line[i+1] == '|':
			cell.WriteByte('|')
			i++
		case line[i] == '\\' && i+1 < len(line) && line[i+1] == '\\':
			cell.WriteString(`\\`)
			i++
		case line[i] == '|':
			cells = append(cells, strings.TrimSpace(cell.String()))
			cell.Reset()
		default:
			cell.WriteByte(line[i])
		}
	}
	// What follows the last pipe is a cell only when the line isn't closed.
	if rest := strings.TrimSpace(cell.String()); rest != "" {
		cells = append(cells, rest)
	}
	return cells
}

// isSeparatorRow reports whether cells draw a line instead of holding data: each
// is empty or a run of at least minDashes dashes, and one of them is a run.
func isSeparatorRow(cells []string, minDashes int) bool {
	found := false
	for _, c := range cells {
		if c == "" {
			continue
		}
		m := separatorCellRe.FindStringSubmatch(c)
		if m == nil || len(m[1]) < minDashes {
			return false
		}
		found = true
	}
	return found
}

type xlsxTable struct {
	sheetName string
	header    []string
	rows      [][]any
}

// A pipe in prose isn't enough to start a table. Without a leading pipe,
// require a header and a matching row of Markdown column delimiters.
func hasTableDelimiter(header, next string) bool {
	if !strings.Contains(next, "|") {
		return false
	}
	rules := splitTableRow(next)
	if len(rules) == 0 || len(splitTableRow(header)) != len(rules) {
		return false
	}
	for _, rule := range rules {
		if !separatorCellRe.MatchString(rule) {
			return false
		}
	}
	return true
}

func xlsxFenceMarker(line string) string {
	marker := xlsxFenceRe.FindString(line)
	// A backtick in the info string rules out a backtick fence, so a
	// cell starting with an inline code span can still be table data.
	if marker != "" && marker[0] == '`' && strings.Contains(line[len(marker):], "`") {
		return ""
	}
	return marker
}

// xlsxTableLines supplies missing outer pipes only inside confirmed
// tables. The existing row parser still handles escaping and empty cells.
func xlsxTableLines(content string) []string {
	lines := strings.Split(content, "\n")
	var fence string
	inTable := false
	for i, raw := range lines {
		line := strings.TrimSpace(raw)
		if fence != "" {
			if strings.HasPrefix(line, fence) && strings.Trim(line, fence[:1]) == "" {
				fence = ""
			}
			continue
		}
		if marker := xlsxFenceMarker(line); marker != "" {
			fence = marker
			inTable = false
			continue
		}
		// A heading can separate two tables without an intervening blank line.
		if !strings.Contains(line, "|") || xlsxBoundaryRe.MatchString(raw) {
			inTable = false
			continue
		}
		if !inTable && i+1 < len(lines) {
			inTable = hasTableDelimiter(line, lines[i+1])
		}
		if !inTable {
			continue
		}
		if !strings.HasPrefix(line, "|") {
			lines[i] = "|" + line
		} else if !strings.Contains(line[1:], "|") {
			// Frame a short row without escaping the new pipe after a trailing backslash.
			lines[i] = line + " |"
		}
	}
	return lines
}

// parseMarkdownTables splits content into markdown tables. Title
// candidates (lines starting with "table", markdown headings, or
// containing ':') directly preceding a table name its sheet.
func parseMarkdownTables(content string) []xlsxTable {
	type rawTable struct {
		title string
		rows  [][]string
	}
	var tables []rawTable
	var current [][]string
	var pendingTitle string
	inTable := false
	afterHeader := false

	appendTable := func() {
		if len(current) > 0 {
			tables = append(tables, rawTable{title: pendingTitle, rows: current})
		}
		current = nil
	}
	titleCandidate := func(stripped string) string {
		lower := strings.ToLower(stripped)
		if strings.HasPrefix(lower, "table") || strings.HasPrefix(stripped, "#") || strings.Contains(stripped, ":") {
			return strings.TrimSpace(strings.TrimLeft(stripped, "#"))
		}
		return ""
	}

	for _, line := range xlsxTableLines(content) {
		stripped := strings.TrimSpace(line)
		if !inTable && stripped != "" && !strings.HasPrefix(stripped, "|") {
			pendingTitle = titleCandidate(stripped)
		}
		if strings.HasPrefix(stripped, "|") && strings.Contains(stripped[1:], "|") {
			cells := splitTableRow(stripped)
			// Between data rows "| - | - |" is a row of "no value" marks.
			minDashes := 3
			if !inTable || afterHeader {
				minDashes = 1
			}
			afterHeader = false
			if isSeparatorRow(cells, minDashes) {
				continue
			}
			if !inTable {
				inTable = true
				current = nil
				afterHeader = true
			}
			current = append(current, cells)
			continue
		}
		if inTable {
			appendTable()
			inTable = false
			pendingTitle = ""
			if stripped != "" {
				pendingTitle = titleCandidate(stripped)
			}
		}
	}
	if inTable {
		appendTable()
	}

	out := make([]xlsxTable, 0, len(tables))
	kept := 0
	for _, t := range tables {
		var header []string
		var rows [][]any
		for i, cells := range t.rows {
			if i == 0 {
				header = cells
				continue
			}
			row := make([]any, len(cells))
			for j, c := range cells {
				row[j] = xlsxCell(c)
			}
			rows = append(rows, row)
		}
		// A header-only table with no data rows yields no sheet: the
		// parsed table is empty and is dropped, so the sheet-number
		// fallback below only counts tables that actually land in the
		// workbook.
		if len(rows) == 0 {
			continue
		}
		kept++
		out = append(out, xlsxTable{sheetName: sanitizeSheetName(t.title, kept-1), header: header, rows: rows})
	}
	return out
}

// sanitizeSheetName clamps a title to Excel's sheet-name rules
// (max 31 characters, no / \ * ? [ ] :) and falls back to "Table_N".
func sanitizeSheetName(title string, index int) string {
	name := title
	if name == "" {
		name = fmt.Sprintf("Table_%d", index+1)
	}
	if runes := []rune(name); len(runes) > 31 {
		name = string(runes[:31])
	}
	name = strings.NewReplacer("/", "_", "\\", "_", "*", "", "?", "", "[", "", "]", "", ":", "").Replace(name)
	if strings.TrimSpace(name) == "" {
		name = fmt.Sprintf("Table_%d", index+1)
	}
	return name
}

// WriteXLSX converts Markdown content into an Excel workbook: each
// Markdown table lands on its own sheet; when the content has no
// table at all, a single "Data" sheet holds the whole text.
func WriteXLSX(content string, _ XLSXOptions) ([]byte, error) {
	f := excelize.NewFile()
	defer f.Close()

	tables := parseMarkdownTables(content)
	if len(tables) == 0 {
		tables = []xlsxTable{{sheetName: "Data", rows: [][]any{{content}}}}
	}
	used := make(map[string]bool)
	for _, t := range tables {
		name := t.sheetName
		// Ensure unique sheet names: on collision append _1, _2, ...
		// to the original name, truncating it in characters so the
		// final name stays within the 31-character limit. Keys are
		// lowercased because Excel and Excelize resolve sheet names
		// case-insensitively: with a case-sensitive map, "Report"
		// followed by "report" would alias to the same sheet and the
		// second table would overwrite the first.
		key := strings.ToLower(name)
		original := []rune(name)
		for counter := 1; used[key]; counter++ {
			suffix := "_" + strconv.Itoa(counter)
			trim := 31 - len(suffix)
			if trim < 1 {
				trim = 1
			}
			base := original
			if len(base) > trim {
				base = base[:trim]
			}
			name = string(base) + suffix
			key = strings.ToLower(name)
		}
		used[key] = true
		if _, err := f.NewSheet(name); err != nil {
			return nil, fmt.Errorf("xlsx: new sheet %q: %w", name, err)
		}

		row := 1
		if len(t.header) > 0 {
			header := make([]any, len(t.header))
			for i, h := range t.header {
				header[i] = h
			}
			if err := writeXLSXRow(f, name, row, header); err != nil {
				return nil, err
			}
			row++
		}
		for _, r := range t.rows {
			if err := writeXLSXRow(f, name, row, r); err != nil {
				return nil, err
			}
			row++
		}
	}
	// Drop the default sheet; the workbook always has real sheets here.
	if err := f.DeleteSheet("Sheet1"); err != nil {
		return nil, fmt.Errorf("xlsx: delete default sheet: %w", err)
	}

	var buf bytes.Buffer
	if err := f.Write(&buf); err != nil {
		return nil, fmt.Errorf("xlsx: write workbook: %w", err)
	}
	return buf.Bytes(), nil
}

func writeXLSXRow(f *excelize.File, sheet string, row int, cells []any) error {
	for col, v := range cells {
		cell, err := excelize.CoordinatesToCellName(col+1, row)
		if err != nil {
			return fmt.Errorf("xlsx: cell name (%d,%d): %w", col+1, row, err)
		}
		if err := f.SetCellValue(sheet, cell, v); err != nil {
			return fmt.Errorf("xlsx: set %s!%s: %w", sheet, cell, err)
		}
	}
	return nil
}

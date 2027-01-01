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
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/xuri/excelize/v2"
	"go.uber.org/zap"

	"ragflow/internal/common"
	"ragflow/internal/entity"
	"ragflow/internal/parser/tableutil"
)

// tableIllegalCharsRe replaces illegal control characters (everything except
// TAB/LF/CR) with a single space. The pattern matches all C0 control chars
// except TAB (0x09), LF (0x0A) and CR (0x0D).
var tableIllegalCharsRe = regexp.MustCompile(`[\x00-\x08]|\x0B|\x0C|[\x0E-\x1F]`)

// invisibleFormatCutset lists invisible Unicode format characters stripped
// from the EDGES of cell text only (see cleanIllegalControlChars): ZERO
// WIDTH SPACE / NON-JOINER / JOINER, WORD JOINER and the BOM. The same code
// points are meaningful INSIDE a word — U+200D joins emoji ZWJ sequences
// (e.g. woman technologist), U+200C is the Persian half-space — so they must
// survive mid-cell and only accidental wrappers come off. The escapes below
// are Go string literals naming each code point explicitly.
const invisibleFormatCutset = "\u200b\u200c\u200d\u2060\ufeff"

// numericCellRe recognises number-like cell text (integers, decimals, comma
// thousands separators, optional leading sign/$ and trailing %). It is a
// deliberately loose heuristic used only for header-vs-data contrast, not for
// value parsing.
var numericCellRe = regexp.MustCompile(`^[\$\+\-]?[\d,]+(\.\d+)?%?$`)

// spreadsheetSegmentRow is one emitted data row: its cells for the markup
// and its row-aligned position tuple.
type spreadsheetSegmentRow struct {
	cells    []string
	tuple    []float64
	rowNum   int
	colStart int
}

// trimCells returns a copy of row with every cell TrimSpace'd. The legacy
// spreadsheet producer HTML-escaped each TrimSpace'd cell; the structured
// TableData contract stores the already-TrimSpace'd text, which the chunker
// re-escapes when it renders chunk text (see tableutil.RenderTableHTML), so
// the rendered text matches the legacy HTML byte for byte.
func trimCells(row []string) []string {
	out := make([]string, len(row))
	for i, c := range row {
		out[i] = strings.TrimSpace(c)
	}
	return out
}

// buildSheetItems renders one sheet into its wire items: the structured
// TableData contract (captioned table with a header row and data rows) split
// at image anchor boundaries, interleaved with the anchored image items in
// document order. Every segment repeats the header row (so segment 2+ never
// loses column names) and carries a row-aligned position matrix — one tuple
// per row in worksheet order, including title rows before the header — so consumers index
// positions by row number with no side channel. Each segment's TableData keeps
// the sheet's merge geometry: an origin cell carries ColSpan/RowSpan and the
// positions it engulfs are Covered markers. Consumers project those slots with
// tableutil.ResolveRows; the parser no longer pre-expands merges. The chunker
// reads the rows directly and renders each emitted chunk's Text as an HTML
// <table> (see tableutil.RenderTableHTML); no HTML markup is emitted here at
// the parser.
//
// An image lands after the last row whose (row, colStart) sorts at or before
// its anchor; rows before the header's anchor keep the header in front of
// the image (a header-only lead segment); fully empty rows are skipped from
// both rows and matrix. A segment cut never splits a merge group: an anchor
// inside a merged block moves after the block, so every segment owns the
// origins of its Covered slots.
//
// Segmentation follows sheet boundaries and image anchors; the chunker applies
// the configured size budget (see splitSpreadsheetTable).
//
// Every tuple is a spreadsheet position, [sheet, rowStart, rowEnd, colStart,
// colEnd]. The same `positions` field carries PDF layout boxes
// ([page, left, right, top, bottom]) on PDF items, so a consumer must key the
// vocabulary off sheet_index / doc_type_kwd and never reinterpret one as the other.
func buildSheetItems(records [][]string, sheet string, sheetIndex, headerRow int, dataRows []int, images []map[string]any, ranges []mergeRange) []map[string]any {
	sortImagesByAnchor(images)
	if len(records) == 0 {
		return images
	}
	if headerRow <= 0 {
		headerRow = 1
	}
	rowByNum, rowNums := sheetRowIndex(records, headerRow, dataRows)
	header := append([]string(nil), rowByNum[headerRow]...)
	headerColEnd := len(header)
	if headerColEnd == 0 {
		for _, row := range records {
			if len(row) > headerColEnd {
				headerColEnd = len(row)
			}
		}
	}
	if headerColEnd == 0 {
		headerColEnd = 1
	}
	headerTuple := []float64{float64(sheetIndex), float64(headerRow), float64(headerRow), 1, float64(headerColEnd)} // [sheet, rowStart, rowEnd, colStart, colEnd]

	rows := make([]spreadsheetSegmentRow, 0, len(records)-1)
	merges := newMergeRangeCursor(ranges)
	for i := range records[1:] {
		rowNum := rowNums[i]
		cells := append([]string(nil), rowByNum[rowNum]...)
		colStart, colEnd := nonEmptyColumnRange(cells)
		// A merge slave can be the row's only value in a column before the
		// surviving real cells. The position tuple still has to cover the
		// merged group's columns, exactly as the pre-geometry parser did when
		// it copied the master value into the slave cell. Do this before the
		// empty-row skip: a row with no cells of its own is still a real grid
		// row when a non-blank merge master covers it.
		for _, m := range merges.forRow(rowNum) {
			masterRow := rowByNum[m.sr]
			if m.sc < 1 || m.sc > len(masterRow) || strings.TrimSpace(masterRow[m.sc-1]) == "" {
				continue
			}
			if colStart == 0 || m.sc < colStart {
				colStart = m.sc
			}
			if m.ec > colEnd {
				colEnd = m.ec
			}
		}
		if colStart == 0 {
			continue
		}
		rows = append(rows, spreadsheetSegmentRow{
			cells:    cells,
			tuple:    []float64{float64(sheetIndex), float64(rowNum), float64(rowNum), float64(colStart), float64(colEnd)},
			rowNum:   rowNum,
			colStart: colStart,
		})
	}

	anchored := make([]struct {
		cut int
		img map[string]any
	}, 0, len(images))
	for _, img := range images {
		row, _ := numericItemInt(img["row_start"])
		col, _ := numericItemInt(img["col_start"])
		cut := 0
		for cut < len(rows) {
			r := rows[cut]
			if r.rowNum > row || (r.rowNum == row && r.colStart > col) {
				break
			}
			cut++
		}
		anchored = append(anchored, struct {
			cut int
			img map[string]any
		}{cut, img})
	}
	// A segment must not cut through a merge group: the segment's canonical
	// grid needs the group's origin to resolve its covered slots. Move an
	// image anchor forward to the first row after the group instead.
	for i := range anchored {
		if anchored[i].cut == 0 {
			continue
		}
		anchored[i].cut = cutAfterMergeGroup(anchored[i].cut, rows, ranges)
	}
	sort.SliceStable(anchored, func(i, j int) bool {
		if anchored[i].cut != anchored[j].cut {
			return anchored[i].cut < anchored[j].cut
		}
		ri, _ := numericItemInt(anchored[i].img["row_start"])
		rj, _ := numericItemInt(anchored[j].img["row_start"])
		if ri != rj {
			return ri < rj
		}
		ci, _ := numericItemInt(anchored[i].img["col_start"])
		cj, _ := numericItemInt(anchored[j].img["col_start"])
		return ci < cj
	})

	items := make([]map[string]any, 0, len(rows)+len(images))
	newSegment := func(body []spreadsheetSegmentRow) map[string]any {
		matrix := make([][]float64, 0, len(body)+1)
		matrix = append(matrix, headerTuple)
		for _, r := range body {
			matrix = append(matrix, r.tuple)
		}
		// Keep positions aligned with the canonical grid's worksheet order.
		slices.SortFunc(matrix, func(a, b []float64) int { return cmp.Compare(a[1], b[1]) })
		td := buildCanonicalTable(headerRow, header, body, ranges, sheet)
		ti := NewTableDataJSONItem(td, sheet, SpreadsheetPositions(matrix)).(TableItem)
		ti.Extra = map[string]any{"sheet_index": sheetIndex}
		return ti.ToMap()
	}

	prev := 0
	headerLeadUsed := false
	for i := 0; i < len(anchored); {
		origCut := anchored[i].cut
		cut := origCut
		if cut == 0 && !headerLeadUsed {
			// A header-origin vertical merge spanning into the data rows must
			// stay in the lead segment too; otherwise the next segment would
			// contain a covered slot whose origin is in the previous one.
			if end := headerMergeEnd(ranges, headerRow); end > headerRow {
				cut = cutAfterRow(rows, end)
			}
		}
		if cut == 0 && !headerLeadUsed {
			// A cut at 0 keeps the header in front of the image, matching the
			// old IR's always-first header record: emit a header-only lead
			// segment, the data rows follow in the next segment.
			items = append(items, newSegment(nil))
			headerLeadUsed = true
		} else if cut > prev {
			items = append(items, newSegment(rows[prev:cut]))
			prev = cut
		}
		for i < len(anchored) && anchored[i].cut == origCut {
			items = append(items, anchored[i].img)
			i++
		}
	}
	if prev < len(rows) || !headerLeadUsed && len(rows) == 0 && len(anchored) == 0 {
		// A header-only sheet (no data rows, no images) still emits its
		// header as the only searchable representation of the column schema.
		items = append(items, newSegment(rows[prev:]))
	}
	return items
}

func sortImagesByAnchor(images []map[string]any) {
	sort.SliceStable(images, func(i, j int) bool {
		ri, _ := numericItemInt(images[i]["row_start"])
		rj, _ := numericItemInt(images[j]["row_start"])
		if ri != rj {
			return ri < rj
		}
		ci, _ := numericItemInt(images[i]["col_start"])
		cj, _ := numericItemInt(images[j]["col_start"])
		return ci < cj
	})
}

func nonEmptyColumnRange(row []string) (int, int) {
	start, end := 0, 0
	for i, cell := range row {
		if strings.TrimSpace(cell) == "" {
			continue
		}
		col := i + 1
		if start == 0 {
			start = col
		}
		end = col
	}
	return start, end
}

// sheetRowIndex maps absolute sheet row numbers to the reordered records and
// returns the data rows' numbers in record order. The header row is records[0].
func sheetRowIndex(records [][]string, headerRow int, dataRows []int) (map[int][]string, []int) {
	byNum := make(map[int][]string, len(records))
	nums := make([]int, len(records)-1)
	byNum[headerRow] = records[0]
	for i, row := range records[1:] {
		rowNum := headerRow + i + 1
		if len(dataRows) == len(records)-1 {
			rowNum = dataRows[i]
		}
		nums[i] = rowNum
		byNum[rowNum] = row
	}
	return byNum, nums
}

// buildCanonicalTableData normalizes the sheet segment and keeps its cell text
// if the expanded grid or its header-width padding would exceed the tableutil
// memory budget.
func buildCanonicalTableData(rows [][]tableutil.CellInput, headerFlags []bool, sheet string, width int) *entity.TableData {
	td, err := tableutil.BuildTableData(rows, headerFlags, sheet)
	if err == nil && tableutil.PadTableDataWidth(td, width) {
		return td
	}
	return tableutil.BuildUnexpandedTableData(rows, headerFlags, sheet)
}

// buildCanonicalTable assembles one segment's TableData from the segment's
// source rows and the sheet's merge rectangles. The grid keeps merge geometry
// instead of pre-expanding it: an origin cell carries ColSpan/RowSpan and the
// positions it engulfs are Covered markers. Consumers choose how to project
// those covered slots (see tableutil.ResolveRows), so the parser no longer has
// to decide whether a merged value is a header label or a data value.
func buildCanonicalTable(headerRow int, header []string, body []spreadsheetSegmentRow, ranges []mergeRange, sheet string) *entity.TableData {
	type sourceRow struct {
		num   int
		cells []string
	}
	sources := make([]sourceRow, 0, len(body)+1)
	sources = append(sources, sourceRow{num: headerRow, cells: header})
	for _, r := range body {
		sources = append(sources, sourceRow{num: r.rowNum, cells: r.cells})
	}

	// Header detection must not move titles or metadata below the column labels.
	slices.SortFunc(sources, func(a, b sourceRow) int { return cmp.Compare(a.num, b.num) })
	var merges mergeRangeCursor
	if len(ranges) > 0 {
		present := make(map[int]bool, len(sources))
		for _, src := range sources {
			present[src.num] = true
		}
		merges = newMergeRangeCursor(clampMergeRanges(ranges, present))
	}

	logical := make([][]tableutil.CellInput, len(sources))
	headerFlags := make([]bool, len(sources))
	for i, src := range sources {
		headerFlags[i] = src.num <= headerRow
		logical[i] = buildCanonicalRow(trimCells(src.cells), src.num, merges.forRow(src.num))
	}

	return buildCanonicalTableData(logical, headerFlags, sheet, len(header))
}

// buildCanonicalRow emits cells and merge origins, skipping covered positions.
func buildCanonicalRow(cells []string, rowNum int, rowMerges []mergeRange) []tableutil.CellInput {
	if len(rowMerges) == 0 {
		row := make([]tableutil.CellInput, len(cells))
		for j, text := range cells {
			row[j].Text = text
		}
		return row
	}

	// A merge origin past the row's truncation point still has to be
	// emitted so the grid can place the span; GetRows truncates at the
	// last valued cell.
	width := len(cells)
	for _, m := range rowMerges {
		if m.sr == rowNum && m.sc > width {
			width = m.sc
		}
	}
	row := make([]tableutil.CellInput, 0, width)
	for c := 0; c < width; c++ {
		m, origin := mergeAt(rowMerges, rowNum, c+1)
		if m != nil && !origin {
			continue
		}
		text := ""
		if c < len(cells) {
			text = cells[c]
		}
		in := tableutil.CellInput{Text: text}
		if m != nil {
			in.ColSpan = m.ec - m.sc + 1
			in.RowSpan = m.er - m.sr + 1
		}
		row = append(row, in)
	}
	return row
}

// clampMergeRanges keeps only the consecutive rows of each merge that are
// present in this segment. A header is repeated in every segment, so a header-
// origin merge whose covered rows live in an earlier segment must not reserve
// a column in a later one; clamping its RowSpan to 1 (or its ColSpan-only form)
// prevents the later segment from marking an unrelated body row Covered.
func clampMergeRanges(ranges []mergeRange, present map[int]bool) []mergeRange {
	if len(ranges) == 0 {
		return nil
	}
	local := make([]mergeRange, 0, len(ranges))
	for _, m := range ranges {
		if !present[m.sr] {
			continue
		}
		end := m.sr
		for row := m.sr; row <= m.er; row++ {
			if !present[row] {
				break
			}
			end = row
		}
		if end == m.sr && m.sc == m.ec {
			continue // one-row vertical span is not a merge
		}
		local = append(local, mergeRange{sr: m.sr, sc: m.sc, er: end, ec: m.ec})
	}
	return local
}

// mergeTouchesRow reports whether any merge rectangle covers row.
func mergeTouchesRow(ranges []mergeRange, row int) bool {
	for _, m := range ranges {
		if row >= m.sr && row <= m.er {
			return true
		}
	}
	return false
}

// mergeRangeCursor tracks merges covering the current row without expanding
// tall merges into a per-row index. Its zero value represents no merges.
type mergeRangeCursor struct {
	pending []mergeRange
	active  []mergeRange
}

func newMergeRangeCursor(ranges []mergeRange) mergeRangeCursor {
	byStart := func(a, b mergeRange) int { return cmp.Compare(a.sr, b.sr) }
	if !slices.IsSortedFunc(ranges, byStart) {
		ranges = slices.Clone(ranges)
		slices.SortStableFunc(ranges, byStart)
	}
	return mergeRangeCursor{pending: ranges}
}

// forRow must be called in increasing row order. The next call reuses the returned slice.
func (c *mergeRangeCursor) forRow(row int) []mergeRange {
	if len(c.active) > 0 {
		c.active = slices.DeleteFunc(c.active, func(m mergeRange) bool { return m.er < row })
	}
	for len(c.pending) > 0 && c.pending[0].sr <= row {
		m := c.pending[0]
		c.pending = c.pending[1:]
		if m.er >= row {
			c.active = append(c.active, m)
		}
	}
	return c.active
}

// mergeAt searches the current row's ranges for the 1-based column and
// reports whether the cell is the rectangle's origin.
func mergeAt(ranges []mergeRange, row, col int) (*mergeRange, bool) {
	for i := range ranges {
		m := &ranges[i]
		if col >= m.sc && col <= m.ec {
			return m, row == m.sr && col == m.sc
		}
	}
	return nil, false
}

// cutAfterMergeGroup moves a segment cut at index cut to the first row after
// any merge group it would split. The returned cut is always >= cut.
func cutAfterMergeGroup(cut int, rows []spreadsheetSegmentRow, ranges []mergeRange) int {
	if cut <= 0 || cut >= len(rows) {
		return cut
	}
	for cut < len(rows) {
		moved := false
		for _, m := range ranges {
			if m.sr <= rows[cut-1].rowNum && m.er >= rows[cut].rowNum {
				for cut < len(rows) && rows[cut].rowNum <= m.er {
					cut++
				}
				moved = true
				break
			}
		}
		if !moved {
			return cut
		}
	}
	return cut
}

// cutAfterRow returns the first row index whose absolute sheet row is greater
// than rowNum.
func cutAfterRow(rows []spreadsheetSegmentRow, rowNum int) int {
	cut := 0
	for cut < len(rows) && rows[cut].rowNum <= rowNum {
		cut++
	}
	return cut
}

// headerMergeEnd returns the furthest row covered by a merge mastered on the
// header row, or headerRow when the header has no vertical merge.
func headerMergeEnd(ranges []mergeRange, headerRow int) int {
	end := headerRow
	for _, m := range ranges {
		if m.sr == headerRow && m.er > end {
			end = m.er
		}
	}
	return end
}

func numericItemInt(value any) (int, bool) {
	switch n := value.(type) {
	case int:
		return n, true
	case int64:
		return int(n), true
	case float64:
		return int(n), true
	case string:
		parsed, err := strconv.Atoi(strings.TrimSpace(n))
		return parsed, err == nil
	default:
		return 0, false
	}
}

// deprecatedChunkRows reports the removed parser-side chunking option. Row
// segmentation is now owned by the parser's semantic segments and the
// selected chunker owns token-budget splitting; silently accepting
// chunk_rows would make an existing configuration look effective when it is
// not.
func deprecatedChunkRows(setup map[string]any, parserName string) {
	raw, exists := setup["chunk_rows"]
	if !exists {
		return
	}
	rows, ok := numericItemInt(raw)
	if !ok {
		common.Warn("spreadsheet parser ignored invalid chunk_rows; configure row merging on the chunker",
			zap.String("parser", parserName), zap.Any("chunk_rows", raw))
		return
	}
	common.Warn("spreadsheet parser ignored deprecated chunk_rows; configure row merging on the chunker",
		zap.String("parser", parserName), zap.Int("chunk_rows", rows))
}

// extractXLSXImages returns the floating and in-cell images anchored to a
// worksheet as structured parser items. Excelize exposes both kinds through
// GetPictureCells/GetPictures; walking the reported anchor cells avoids
// scanning the worksheet's entire coordinate space.
//
// Image bytes are written to the run media cache and the item carries only a
// media_ref. A nil sink is the text-only path: images and their anchors are
// skipped. An unsupported extension or a payload rejected by the budget or the
// cache limit skips that image with a warning, leaving the surrounding sheet
// items intact.
func extractXLSXImages(f *excelize.File, sheet string, sink *officeMediaSink) ([]map[string]any, []string) {
	if sink == nil {
		return nil, nil
	}
	cells, err := f.GetPictureCells(sheet)
	if err != nil {
		return nil, []string{fmt.Sprintf("XLSX image discovery failed for sheet %q: %v", sheet, err)}
	}
	if len(cells) == 0 {
		return nil, nil
	}

	items := make([]map[string]any, 0, len(cells))
	warnings := make([]string, 0)
	for _, cell := range cells {
		if sink.err != nil {
			break
		}
		pictures, err := f.GetPictures(sheet, cell)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("XLSX image extraction failed for sheet %q cell %s: %v", sheet, cell, err))
			continue
		}
		for _, picture := range pictures {
			if len(picture.File) == 0 {
				continue
			}
			mimeType, ok := xlsxImageMIMEType(picture.Extension)
			if !ok {
				warnings = append(warnings, fmt.Sprintf("XLSX image skipped for sheet %q cell %s: unsupported extension %q", sheet, cell, picture.Extension))
				continue
			}
			ref, ok := sink.put(picture.File, mimeType)
			if !ok {
				continue
			}
			alt := cell
			if picture.Format != nil && picture.Format.AltText != "" {
				alt = picture.Format.AltText
			}
			row, col := axisToRC(cell)
			items = append(items, map[string]any{
				"text":         alt,
				"doc_type_kwd": "image",
				"media_ref":    ref,
				"sheet":        sheet,
				"cell":         cell,
				"row_start":    row,
				"row_end":      row,
				"col_start":    col,
				"col_end":      col,
			})
		}
	}
	return items, warnings
}

func xlsxImageMIMEType(extension string) (string, bool) {
	switch strings.TrimPrefix(strings.ToLower(extension), ".") {
	case "jpg", "jpeg":
		return "image/jpeg", true
	case "gif":
		return "image/gif", true
	case "bmp":
		return "image/bmp", true
	case "tif", "tiff":
		return "image/tiff", true
	case "svg":
		return "image/svg+xml", true
	case "png":
		return "image/png", true
	case "emf":
		return "image/x-emf", true
	case "emz":
		return "image/x-emz", true
	case "ico":
		return "image/x-icon", true
	case "wmf":
		return "image/x-wmf", true
	case "wmz":
		return "image/x-wmz", true
	default:
		return "", false
	}
}

// maxMergeExtentCols caps how far a merged range may widen the header row.
// excelize's GetRows truncates each row at its last valued cell, so a merged
// slave beyond that point is absent and cannot inherit its master's text; we
// pad the header row to the furthest merged column to recover it. A pathological
// far merge (e.g. A1:XFD1) must not be allowed to allocate one cell per column
// for every row, so the width is capped here.
const maxMergeExtentCols = 1024

// cleanIllegalControlChars replaces illegal control characters in all cells
// with a single space and trims invisible Unicode format characters from
// cell edges (see invisibleFormatCutset), which otherwise survive TrimSpace
// and pollute search text.
func cleanIllegalControlChars(records [][]string) [][]string {
	out := make([][]string, len(records))
	for i, row := range records {
		out[i] = make([]string, len(row))
		for j, cell := range row {
			cell = strings.Trim(cell, invisibleFormatCutset)
			out[i][j] = tableIllegalCharsRe.ReplaceAllString(cell, " ")
		}
	}
	return out
}

// trimTrailingEmptyColumns drops trailing columns that are blank in every
// row, header included. Only truncation happens here: remaining column
// indices are untouched, so row-aligned position tuples built downstream stay
// valid. A trailing column that carries a header label but no data (e.g. an
// unfilled score column) is intentionally kept — it is real schema, and its
// cells render empty. A header-only sheet is therefore left unchanged, and
// so is any sheet whose trailing columns all have labels.
func trimTrailingEmptyColumns(records [][]string) [][]string {
	if len(records) == 0 {
		return records
	}
	width := 0
	for _, row := range records {
		for c, cell := range row {
			if strings.TrimSpace(cell) != "" && c+1 > width {
				width = c + 1
			}
		}
	}
	if width == 0 {
		return records
	}
	for i, row := range records {
		if len(row) > width {
			records[i] = row[:width]
		}
	}
	return records
}

// ──────────────────────────────────────────────────────────── axis helpers

const (
	maxExcelRow    = 1_048_576
	maxExcelColumn = 16_384
)

// axisToRC parses an "A1"-style cell reference into 1-based (row, col).
// Excel marks an absolute row or column with "$", and a reference can carry
// either marker on its own ("$A1", "A$1") or both ("$A$1"). Each marker is only
// valid immediately before its column or row; a malformed reference yields (0, 0).
func axisToRC(axis string) (row, col int) {
	axis = strings.TrimSpace(axis)
	i := 0
	if i < len(axis) && axis[i] == '$' {
		i++
	}
	columnStart := i
	for i < len(axis) {
		ch := axis[i]
		if !((ch >= 'A' && ch <= 'Z') || (ch >= 'a' && ch <= 'z')) {
			break
		}
		i++
	}
	if i == columnStart {
		return 0, 0
	}
	columnEnd := i
	if i < len(axis) && axis[i] == '$' {
		i++
	}
	rowStart := i
	for i < len(axis) && axis[i] >= '0' && axis[i] <= '9' {
		i++
	}
	if i == rowStart || i != len(axis) {
		return 0, 0
	}
	r, err := strconv.Atoi(axis[rowStart:i])
	if err != nil {
		return 0, 0
	}
	c := 0
	for _, ch := range strings.ToUpper(axis[columnStart:columnEnd]) {
		digit := int(ch - 'A' + 1)
		if c > (maxExcelColumn-digit)/26 {
			return 0, 0
		}
		c = c*26 + digit
	}
	if r < 1 || r > maxExcelRow || c < 1 {
		return 0, 0
	}
	return r, c
}

// rangeTopRow returns the top (first) row of an A1:B10-style range reference.
func rangeTopRow(ref string) int {
	ref = strings.SplitN(ref, ":", 2)[0]
	r, _ := axisToRC(ref)
	return r
}

// cellAxis builds an "A1"-style reference for 1-based (row, col).
func cellAxis(row, col int) string {
	// Build the column letters least-significant digit first, then reverse.
	var digits []byte
	c := col
	for c > 0 {
		c-- // 1-based → 0-based for this digit
		digits = append(digits, byte('A'+c%26))
		c /= 26
	}
	for i, j := 0, len(digits)-1; i < j; i, j = i+1, j-1 {
		digits[i], digits[j] = digits[j], digits[i]
	}
	return string(digits) + strconv.Itoa(row)
}

// ──────────────────────────────────────────────────────────── merge inheritance

// mergeRange is an excelize merged-cell rectangle, 1-based inclusive.
type mergeRange struct {
	sr, sc, er, ec int
}

// mergeRanges returns the merged-cell rectangles of a sheet.
func mergeRanges(f *excelize.File, sheet string) ([]mergeRange, error) {
	var out []mergeRange
	cells, err := f.GetMergeCells(sheet, true)
	if err != nil {
		return nil, err
	}
	for _, mc := range cells {
		sr, sc := axisToRC(mc.GetStartAxis())
		er, ec := axisToRC(mc.GetEndAxis())
		if sr == 0 || sc == 0 || er == 0 || ec == 0 {
			continue
		}
		out = append(out, mergeRange{sr, sc, er, ec})
	}
	return out, nil
}

// mergeMaxCol returns the furthest merged column across all ranges, or 0 if
// there are none.
func mergeMaxCol(ranges []mergeRange) int {
	m := 0
	for _, r := range ranges {
		if r.ec > m {
			m = r.ec
		}
	}
	return m
}

// mergeExtentCol returns the furthest merged column across all ranges, capped
// at maxMergeExtentCols so a pathological far merge cannot exhaust parser
// memory when the header row is padded to inherit merged text.
func mergeExtentCol(ranges []mergeRange) int {
	m := mergeMaxCol(ranges)
	if m > maxMergeExtentCols {
		return maxMergeExtentCols
	}
	return m
}

// padRowToWidth grows a single row to at least maxCol, padding with empty
// strings. Only the header row is padded: merged-master
// text is inherited into the header alone, so data rows must not be widened —
// widening them would emit a sea of empty <td> cells for every far merge in the
// sheet and is the memory blow-up flagged in review.
func padRowToWidth(row *[]string, maxCol int) {
	if maxCol <= len(*row) {
		return
	}
	padded := make([]string, maxCol)
	copy(padded, *row)
	*row = padded
}

// ──────────────────────────────────────────────────────────── header detection

// isNumericCell reports whether a cell value reads as a number-like string.
func isNumericCell(s string) bool {
	s = strings.TrimSpace(s)
	return s != "" && numericCellRe.MatchString(s)
}

// cellIsStyled reports whether a cell is bold or carries a fill, using
// excelize's style lookup.
func cellIsStyled(f *excelize.File, sheet string, row, col int) bool {
	idx, err := f.GetCellStyle(sheet, cellAxis(row, col))
	if err != nil {
		return false
	}
	st, err := f.GetStyle(idx)
	if err != nil || st == nil {
		return false
	}
	if st.Font != nil && st.Font.Bold {
		return true
	}
	// excelize reports Fill.Type "pattern" even for the default no-fill style;
	// only a non-zero pattern or an explicit color marks a real fill.
	if st.Fill.Pattern > 0 || len(st.Fill.Color) > 0 {
		return true
	}
	return false
}

// detectHeaderRow returns the 1-based row that should be treated as the column
// header of a sheet, defaulting to 1. It only diverges from row 1 when there is
// high confidence that row 1 is not the header:
//
//  1. ListObject first: if the sheet defines Excel tables (ListObjects) whose
//     top row is > 1, that row is the header. This is the cheapest, most
//     accurate signal and never fires for the common case (table starts at row 1).
//  2. Lightweight detection (no ListObject override): scan the top few rows for
//     an anchor — a row whose cells are mostly bold/filled, or a row holding
//     text labels over numeric data columns below (contrast ≥ 2 columns). A
//     candidate that looks like a data row (majority numeric) is skipped. The
//     override only applies when the anchor is not already row 1, so the common
//     header-on-row-1 sheet is left unchanged.
//  3. Width-based recovery: when step 2 finds a styled/contrast row that is much
//     narrower than the typical data row (likely a metadata label in a form-
//     style sheet), remember it as a fallback and search a wider window for the
//     first text-majority row whose width matches the data body. Recovery only
//     fires when at least one more narrow row follows the deferred candidate —
//     a lone narrow row is a narrow header (merged header cells count only
//     their merge masters), not a metadata preamble. The scan never runs when
//     no fallback candidate exists, so plain sheets without any styled
//     metadata keep row 1 as the default.
func detectHeaderRow(f *excelize.File, sheet string, records [][]string, tables []excelize.Table, ranges []mergeRange) int {
	n := len(records)
	if n == 0 {
		return 1
	}

	// 1) ListObject first.
	if top := firstListObjectHeaderRow(tables, n); top > 0 {
		return top
	}

	// 2) Lightweight detection over the top window (bounded to 4 candidate rows,
	//    leaving at least one data row below the candidate).
	maxScan := min(4, n-1)
	if maxScan < 1 {
		return 1
	}

	// Pre-compute typical data-row width from sampled mid-sheet rows so narrow
	// title/metadata preambles are not mistaken for column headers.
	medWidth := medianRowWidth(records)
	if headerRow, narrowCandidate := scanStyledHeaderRow(f, sheet, records, ranges, maxScan, medWidth); headerRow > 0 {
		return headerRow
	} else if narrowCandidate == 0 {
		// 3) Title-stub fallback: row 1 is a lone title cell and no styled or
		// contrast anchor was found.
		if rowNonEmpty(records[0]) <= 1 {
			if row := scanTitleStubFallback(f, sheet, records, ranges, medWidth); row > 0 {
				return row
			}
		}
		return 1
	} else {
		// 4) Width-based recovery after a deferred narrow candidate.
		if medWidth >= 4 {
			if row := scanWideHeaderRecovery(records, ranges, narrowCandidate, medWidth); row > 0 {
				return row
			}
		}
		return narrowCandidate
	}
}

func firstListObjectHeaderRow(tables []excelize.Table, totalRows int) int {
	minTop := 0
	for _, t := range tables {
		tr := rangeTopRow(t.Range)
		if tr < 1 {
			continue
		}
		if minTop == 0 || tr < minTop {
			minTop = tr
		}
	}
	if minTop > 1 && minTop <= totalRows {
		return minTop
	}
	return 0
}

// rowMergedWidth counts distinct columns a row covers: filled cells plus
// columns spanned by merges starting on that row, so a multi-column merged
// header is not mistaken for a narrow metadata row.
func rowMergedWidth(row []string, rowIdx int, ranges []mergeRange) int {
	covered := make(map[int]struct{})
	for c, v := range row {
		if strings.TrimSpace(v) != "" {
			covered[c] = struct{}{}
		}
	}
	row1 := rowIdx + 1
	for _, m := range ranges {
		if m.sr == row1 {
			for c := m.sc; c <= m.ec; c++ {
				covered[c-1] = struct{}{}
			}
		}
	}
	return len(covered)
}

// rowEffectiveWidth keeps single-value banner/title rows (at most one
// non-empty cell) narrow regardless of merge span, while retaining merge-aware
// width for genuine multi-column headers.
func rowEffectiveWidth(row []string, rowIdx int, ranges []mergeRange) int {
	ne := rowNonEmpty(row)
	if ne <= 1 {
		return ne
	}
	return rowMergedWidth(row, rowIdx, ranges)
}

func rowCellCounts(row []string) (nonEmpty, numeric int) {
	for _, v := range row {
		if strings.TrimSpace(v) == "" {
			continue
		}
		nonEmpty++
		if isNumericCell(v) {
			numeric++
		}
	}
	return nonEmpty, numeric
}

// scoreHeaderRowSignals counts styled non-empty cells and text-over-numeric
// contrast columns in the first 64 columns of row k.
func scoreHeaderRowSignals(f *excelize.File, sheet string, records [][]string, k int) (styled, contrast int) {
	row := records[k]
	var below []string
	if k+1 < len(records) {
		below = records[k+1]
	}
	limit := min(len(row), 64)
	for c := 0; c < limit; c++ {
		v := strings.TrimSpace(row[c])
		if v == "" {
			continue
		}
		if cellIsStyled(f, sheet, k+1, c+1) {
			styled++
		}
		if !isNumericCell(v) && c < len(below) && isNumericCell(below[c]) {
			contrast++
		}
	}
	return styled, contrast
}

func rowIsHeaderCandidate(records [][]string, k int) (int, bool) {
	row := records[k]
	if len(row) < 2 {
		return 0, false
	}
	nonEmpty, numeric := rowCellCounts(row)
	if nonEmpty < 2 || numeric*2 >= nonEmpty {
		return 0, false
	}
	return nonEmpty, true
}

func belowSupportsHeader(row, below []string) bool {
	return rowHasTextCell(below) || (isPurelyNumeric(below) && !isSubtotalRow(row))
}

func scanStyledHeaderRow(f *excelize.File, sheet string, records [][]string, ranges []mergeRange, maxScan, medWidth int) (headerRow, narrowCandidate int) {
	for k := 0; k < maxScan; k++ {
		nonEmpty, ok := rowIsHeaderCandidate(records, k)
		if !ok {
			continue
		}
		styled, contrast := scoreHeaderRowSignals(f, sheet, records, k)
		if styled*2 < nonEmpty && contrast < 2 {
			continue
		}
		if k > 0 && !belowSupportsHeader(records[k], records[k+1]) {
			continue
		}
		if rowIsNarrow(rowEffectiveWidth(records[k], k, ranges), medWidth) {
			if narrowCandidate == 0 && (k == 0 || styled*2 > nonEmpty || contrast >= 2) {
				narrowCandidate = k + 1
			}
			continue
		}
		return k + 1, narrowCandidate
	}
	return 0, narrowCandidate
}

func scanTitleStubFallback(f *excelize.File, sheet string, records [][]string, ranges []mergeRange, medWidth int) int {
	stubScan := min(12, len(records)-1)
	stubFallback := 0
	narrowMetaRows := 0
	for k := 1; k < stubScan; k++ {
		nonEmpty, ok := rowIsHeaderCandidate(records, k)
		if !ok {
			continue
		}
		if rowIsNarrow(rowEffectiveWidth(records[k], k, ranges), medWidth) {
			if stubFallback == 0 {
				stubFallback = k + 1
			}
			narrowMetaRows++
			continue
		}
		if stubFallback > 0 && narrowMetaRows < 2 {
			styled, contrast := scoreHeaderRowSignals(f, sheet, records, k)
			if styled*2 < nonEmpty && contrast < 2 {
				return stubFallback
			}
		}
		return k + 1
	}
	return stubFallback
}

// hasNarrowMetadataBridge reports whether every row in [start, end) is narrow
// and at least one of them remains narrow even when counting merge coverage.
// A lone single-value full-width merged body note cannot by itself turn a
// narrow header into a metadata block.
func hasNarrowMetadataBridge(records [][]string, ranges []mergeRange, start, end, medWidth int) (contiguous, hasTrueNarrow bool) {
	for j := start; j < end; j++ {
		w := rowEffectiveWidth(records[j], j, ranges)
		if w == 0 || !rowIsNarrow(w, medWidth) {
			return false, false
		}
		if mw := rowMergedWidth(records[j], j, ranges); mw > 0 && rowIsNarrow(mw, medWidth) {
			hasTrueNarrow = true
		}
	}
	return true, hasTrueNarrow
}

func scanWideHeaderRecovery(records [][]string, ranges []mergeRange, bestCandidate, medWidth int) int {
	wideScan := min(12, len(records)-1)
	for k := bestCandidate + 1; k < wideScan; k++ {
		ne := rowEffectiveWidth(records[k], k, ranges)
		if ne < medWidth-2 || ne > medWidth+2 || rowIsNarrow(ne, medWidth) {
			continue
		}
		contiguous, hasTrueNarrow := hasNarrowMetadataBridge(records, ranges, bestCandidate, k, medWidth)
		if !contiguous {
			break
		}
		if !hasTrueNarrow {
			continue
		}
		if _, numeric := rowCellCounts(records[k]); ne > 0 && numeric*2 >= ne {
			continue
		}
		return k + 1
	}
	return 0
}

// rowIsNarrow reports whether a row with ne non-empty cells is much narrower
// than the typical data row (at most half the median width). Width checks only
// run when a usable median exists (medWidth >= 4); below that a "narrow" row
// cannot be told apart from a small header.
func rowIsNarrow(ne, medWidth int) bool {
	return medWidth >= 4 && ne*2 <= medWidth
}

// rowNonEmpty counts the non-empty cells in a row.
func rowNonEmpty(row []string) int {
	n := 0
	for _, v := range row {
		if strings.TrimSpace(v) != "" {
			n++
		}
	}
	return n
}

// medianRowWidth samples rows from the bottom half of the sheet and returns
// the median of their non-empty cell counts. Sampling the bottom half keeps
// top-of-sheet metadata/title blocks out of the estimate; a middle-half window
// can land entirely inside a long metadata block on short form sheets.
func medianRowWidth(records [][]string) int {
	n := len(records)
	if n < 4 {
		return 0
	}
	start := n / 2
	end := n
	span := end - start
	if span < 3 {
		return 0
	}
	step := span / 5
	if step < 1 {
		step = 1
	}
	var widths []int
	for i := start; i < end && len(widths) < 5; i += step {
		w := rowNonEmpty(records[i])
		if w > 0 {
			widths = append(widths, w)
		}
	}
	if len(widths) == 0 {
		return 0
	}
	sort.Ints(widths)
	return widths[len(widths)/2]
}

// rowHasTextCell reports whether a row contains at least one non-empty,
// non-numeric (i.e. text) cell. It is used as a body-signature brake for
// header detection.
func rowHasTextCell(row []string) bool {
	for _, v := range row {
		if v != "" && !isNumericCell(v) {
			return true
		}
	}
	return false
}

// isPurelyNumeric reports whether every non-empty cell of a row reads as a
// number-like string. It is used to recognise a numeric continuation row below
// a candidate header.
func isPurelyNumeric(row []string) bool {
	nonEmpty := 0
	for _, v := range row {
		if strings.TrimSpace(v) == "" {
			continue
		}
		nonEmpty++
		if !isNumericCell(v) {
			return false
		}
	}
	return nonEmpty > 0
}

// subtotalWordRe matches labels that mark a totals/subtotals row. A candidate
// header sitting above a purely-numeric row is refused when any of its cells
// matches, so bold "Total"/"Summary" subtotals are not promoted to the header.
var subtotalWordRe = regexp.MustCompile(`^(total|totals|sum|summary|subtotal|subtotals|grand total|合计|总计|小计|汇总|总额)$`)

// isSubtotalRow reports whether any non-empty cell of a row is a subtotal label
// (case-insensitive, tolerating a trailing colon).
func isSubtotalRow(row []string) bool {
	for _, v := range row {
		v = strings.ToLower(strings.TrimSpace(v))
		v = strings.TrimRight(v, ":：")
		if v != "" && subtotalWordRe.MatchString(v) {
			return true
		}
	}
	return false
}

func readSpreadsheetRecords(f *excelize.File, sheet string, dates xlsxDateFormats) ([][]string, []int, int, []mergeRange, []string, error) {
	rows, err := f.GetRows(sheet)
	if err != nil {
		return nil, nil, 0, nil, nil, fmt.Errorf("read XLSX sheet %q rows: %w", sheet, err)
	}
	if len(rows) == 0 {
		return nil, nil, 0, nil, nil, nil
	}
	rows = cleanIllegalControlChars(rows)

	var warnings []string
	ranges, err := mergeRanges(f, sheet)
	if err != nil {
		warnings = append(warnings, fmt.Sprintf("read XLSX sheet %q merged cells: %v", sheet, err))
	}
	tables, err := f.GetTables(sheet)
	if err != nil {
		warnings = append(warnings, fmt.Sprintf("read XLSX sheet %q table metadata: %v", sheet, err))
	}
	headerRow := detectHeaderRow(f, sheet, rows, tables, ranges)
	// Header detection relies on the numeric contrast between labels and serials.
	if err := dates.apply(f, sheet, rows); err != nil {
		warnings = append(warnings, fmt.Sprintf("read XLSX sheet %q date formats: %v", sheet, err))
	}

	// Pad the header row to the furthest merged column when a merge touches
	// the header. excelize's GetRows truncates each row at its last valued
	// cell, so a merged slave beyond that point is absent from the slice; the
	// canonical grid builder needs the header width to include the merge
	// extent. Padding runs after detection so a wide merge (e.g. A1:Z1 title)
	// does not dilute the styled-majority signal of a narrow header.
	if mergeTouchesRow(ranges, headerRow) {
		padRowToWidth(&rows[headerRow-1], mergeExtentCol(ranges))
	}

	// Reorder so the detected header row becomes records[0]; every other row is
	// data. For the common case (header on row 1) this is a no-op.
	records := make([][]string, 0, len(rows))
	records = append(records, rows[headerRow-1])
	absDataRows := make([]int, 0, len(rows)-1)
	for i, r := range rows {
		if i == headerRow-1 {
			continue
		}
		records = append(records, r)
		absDataRows = append(absDataRows, i+1)
	}
	records = trimTrailingEmptyColumns(records)

	return records, absDataRows, headerRow, ranges, warnings, nil
}

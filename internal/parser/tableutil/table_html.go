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

// Package tableutil converts between table markup and the structured
// entity.TableData contract. It intentionally mirrors the legacy chunker
// extraction in internal/ingestion/component/chunker/html_rows.go so that the
// cells it produces are byte-for-byte what consumers used to read out of the
// HTML <table> text.
package tableutil

import (
	"errors"
	"sort"
	"strconv"
	"strings"

	"golang.org/x/net/html"

	"ragflow/internal/entity"
)

// ParseTableHTML extracts a structured TableData from table markup. It mirrors
// the legacy chunker extraction: each <tr> becomes one row, each direct
// <td>/<th> one cell, <br> becomes a newline, inert elements
// (script/style/noscript/template) are skipped, and a nested table's text is
// folded into the enclosing cell (the nested <tr> does NOT become a row).
//
// A <th> without a row/rowgroup scope (or with scope="col") marks a column
// header row; <th scope="row"> and <th scope="rowgroup"> label data rows and
// do not. When no column header was found, the first row is used as the header
// unless that first row itself carries a row-scoped <th>; in that case
// TableData.RowScopedFirstRow is set so downstream table stitching cannot
// mistake the row for a repeated column header.
//
// Limitation: a rowgroup label is kept with its own data row, but is not
// propagated into later parts when a table is split across chunks. Detecting
// row-group boundaries in TableData and carrying the label forward requires
// splitter support and is tracked separately.
//
// Unlike the legacy extractor, ParseTableHTML now honours colspan/rowspan:
// a merged cell keeps its text on the origin slot (ColSpan/RowSpan > 1) and
// the engulfed positions become Covered markers. This recovers merge geometry
// that the legacy code discarded. For tables without merges the resulting grid
// is identical to the legacy Rows, so CellTexts (the consumer view) is
// unchanged.
func ParseTableHTML(s string) (*entity.TableData, error) {
	// Give bare rows a table context even if a cell contains a table.
	// The HTML parser closes this wrapper when it sees a top-level table.
	if strings.Contains(strings.ToLower(s), "<tr") {
		s = "<table>" + s + "</table>"
	}
	doc, err := html.Parse(strings.NewReader(s))
	if err != nil {
		return nil, err
	}
	var rows [][]CellInput
	var headerFlags []bool
	// rowScopedFlags[i] reports whether rows[i] contains a row/rowgroup-scoped
	// <th>. Only the first entry decides the first-row fallback; <tfoot> rows
	// keep their own scope flags and append after the body.
	var rowScopedFlags []bool
	var caption string
	// A <tfoot> shows below the body wherever the markup puts it, and HTML 4
	// required it before <tbody>, so its rows are collected apart and placed
	// last; read in source order, a "Total" row came before the data it sums.
	var footRows [][]CellInput
	var footFlags []bool
	var footRowScopedFlags []bool
	inFoot := false
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && isInertElement(n.Data) {
			return
		}
		if isHTMLElement(n, "caption") {
			caption = cellText(n)
			return
		}
		// A table's footer goes below that table's own body, not below every table
		// the fragment holds
		if isHTMLElement(n, "table") && !inFoot {
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				walk(c)
			}
			rows = append(rows, footRows...)
			headerFlags = append(headerFlags, footFlags...)
			rowScopedFlags = append(rowScopedFlags, footRowScopedFlags...)
			footRows, footFlags, footRowScopedFlags = nil, nil, nil
			return
		}
		if isHTMLElement(n, "tfoot") && !inFoot {
			inFoot = true
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				walk(c)
			}
			inFoot = false
			return
		}
		if isHTMLElement(n, "tr") {
			cells, hasColumnHeader, rowHasScopedHeader := scanTableRow(n)
			if inFoot {
				footRows = append(footRows, cells)
				footFlags = append(footFlags, hasColumnHeader)
				footRowScopedFlags = append(footRowScopedFlags, rowHasScopedHeader)
				return
			}
			rows = append(rows, cells)
			headerFlags = append(headerFlags, hasColumnHeader)
			rowScopedFlags = append(rowScopedFlags, rowHasScopedHeader)
			// Do not recurse into the row's cells: a nested <table> inside a
			// cell is folded into that cell's text by cellText, not parsed as
			// a separate row.
			return
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	rows = append(rows, footRows...)
	headerFlags = append(headerFlags, footFlags...)
	rowScopedFlags = append(rowScopedFlags, footRowScopedFlags...)
	return buildParsedTable(rows, headerFlags, rowScopedFlags, caption)
}

// buildParsedTable finalizes a parsed HTML table. The first-row fallback is
// suppressed only when the first row itself carries a row/rowgroup-scoped
// <th>; RowScopedFirstRow is set only when that scoped row lands outside the
// header block, so a mixed row/column scoped first row is still a column
// header that stitching may trim when it repeats.
func buildParsedTable(rows [][]CellInput, headerFlags, rowScopedFlags []bool, caption string) (*entity.TableData, error) {
	rowScopedFirstRow := len(rowScopedFlags) > 0 && rowScopedFlags[0]
	td, err := buildTableData(rows, headerFlags, caption, !rowScopedFirstRow)
	if err != nil {
		return nil, err
	}
	if rowScopedFirstRow && td.HeaderRows == 0 {
		td.RowScopedFirstRow = true
	}
	return td, nil
}

// scanTableRow extracts one <tr>'s direct cells and classifies the row: a
// non-row-scoped <th> marks a column header, while a row/rowgroup-scoped <th>
// labels the row's data.
func scanTableRow(n *html.Node) (cells []CellInput, hasColumnHeader, hasRowScopedHeader bool) {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if !isHTMLElement(c, "td") && !isHTMLElement(c, "th") {
			continue
		}
		if isHTMLElement(c, "th") {
			if isScopedRowHeader(c) {
				hasRowScopedHeader = true
			} else {
				hasColumnHeader = true
			}
		}
		cells = append(cells, CellInput{
			Text:    cellText(c),
			ColSpan: attrInt(c, "colspan", maxColSpan),
			RowSpan: attrInt(c, "rowspan", maxRowSpan),
		})
	}
	return cells, hasColumnHeader, hasRowScopedHeader
}

// ErrTableTooLarge is returned when the expanded grid would exceed the
// maxGridCells memory budget.
var ErrTableTooLarge = errors.New("table grid exceeds cell budget")

const maxGridCells = 1_000_000
const maxGridCoverageWrites = 4 * maxGridCells

// BuildTableData assembles the canonical TableData from collected cell rows,
// per-row header flags and a caption. It owns the header-row count (leading
// consecutive run, defaulting to 1 when the table has any rows) and the shared
// grid normalization (buildGrid). ParseTableHTML and the direct PDF/DOCX/Office
// converters route through it, so all produce identical grids by construction
// rather than by a runtime comparison. It returns ErrTableTooLarge when the
// expanded grid exceeds maxGridCells; callers can use BuildUnexpandedTableData
// to preserve the source cell text without materializing spans.
//
// ColSpan/RowSpan inputs are clamped to [1, max] to match ParseTableHTML's
// attribute parser and to keep a hostile or malformed span from driving a
// multi-gigabyte allocation inside buildGrid's width pre-pass.
func BuildTableData(rows [][]CellInput, headerFlags []bool, caption string) (*entity.TableData, error) {
	return buildTableData(rows, headerFlags, caption, true)
}

// BuildUnexpandedTableData returns a fallback TableData that keeps every
// source cell text in input order without materializing spans. It is bounded
// by the number of source cells already present and is used when
// BuildTableData refuses an over-budget grid.
func BuildUnexpandedTableData(rows [][]CellInput, headerFlags []bool, caption string) *entity.TableData {
	grid := make([][]entity.TableCell, len(rows))
	for r, row := range rows {
		cells := make([]entity.TableCell, 0, len(row))
		for _, c := range row {
			cells = append(cells, entity.TableCell{Text: c.Text})
		}
		grid[r] = cells
	}
	return &entity.TableData{
		Grid:       grid,
		HeaderRows: tableHeaderCount(len(rows), headerFlags, true),
		Caption:    caption,
	}
}

// PadTableDataWidth pads short rows to width only when the resulting total
// cell count stays within maxGridCells; otherwise the grid is left unchanged.
func PadTableDataWidth(td *entity.TableData, width int) bool {
	if td == nil {
		return true
	}
	total := 0
	for _, row := range td.Grid {
		n := len(row)
		if width > n {
			n = width
		}
		if n > maxGridCells-total {
			return false
		}
		total += n
	}
	for r := range td.Grid {
		for len(td.Grid[r]) < width {
			td.Grid[r] = append(td.Grid[r], entity.TableCell{})
		}
	}
	return true
}

// tableHeaderCount counts the leading consecutive column-header run. When no
// column header is found, fallbackToFirstRow promotes the first row unless the
// caller suppressed the fallback for a row-scoped first row.
func tableHeaderCount(rowCount int, headerFlags []bool, fallbackToFirstRow bool) int {
	headerCount := 0
	for headerCount < len(headerFlags) && headerFlags[headerCount] {
		headerCount++
	}
	if fallbackToFirstRow && rowCount > 0 && headerCount == 0 {
		headerCount = 1
	}
	return headerCount
}

// buildTableData assembles TableData; fallbackToFirstRow controls whether a
// table without a declared column header promotes its first row.
func buildTableData(rows [][]CellInput, headerFlags []bool, caption string, fallbackToFirstRow bool) (*entity.TableData, error) {
	for r := range rows {
		for i := range rows[r] {
			rows[r][i].ColSpan = clampSpan(rows[r][i].ColSpan, maxColSpan)
			rows[r][i].RowSpan = clampSpan(rows[r][i].RowSpan, maxRowSpan)
		}
	}
	grid, err := buildGrid(rows)
	if err != nil {
		return nil, err
	}
	return &entity.TableData{
		Grid:       grid,
		HeaderRows: tableHeaderCount(len(rows), headerFlags, fallbackToFirstRow),
		Caption:    caption,
	}, nil
}

// clampSpan bounds a span extent to [1, max].
func clampSpan(v, max int) int {
	if v < 1 {
		return 1
	}
	if v > max {
		return max
	}
	return v
}

// CellInput is one cell as collected from a <tr> before grid normalization.
type CellInput struct {
	Text    string
	ColSpan int
	RowSpan int
}

// origin names the slot whose span produced a Covered marker.
type origin struct {
	row, col int
}

// buildGrid normalizes ragged cell rows into a dense grid where every logical
// position appears exactly once. A merged cell (ColSpan/RowSpan > 1) occupies
// its origin slot and the engulfed positions become Covered markers pointing
// back at the origin; overlapping spans clamp rather than double-count. A row
// that is genuinely shorter than the widest row keeps its trailing gap ragged
// (not padded with empty cells), but interior gaps before an ancestor rowspan
// continuation are materialized as empty cells so the Covered marker lands at
// its logical column index. Trailing rows that carry no cell at all (neither a
// real cell nor a Covered marker) are trimmed. Spans are clamped to the
// surviving grid so a stored ColSpan/RowSpan never exceeds the positions it
// actually owns (mirrors AnyDoc's GridBuilder).
//
// The grid width is computed by a pre-pass that walks the same placement rules
// the main grid build uses, so it counts columns an ancestor rowspan still
// occupies in a later row. If the width only summed each row's own colspan
// (the legacy computation), an ancestor rowspan would push a later row's cells
// past the width and its trailing real cells would be silently dropped by the
// column guard — both losing data and regressing the legacy Rows text view.
func buildGrid(rows [][]CellInput) ([][]entity.TableCell, error) {
	covered, coveredKeys, width, err := gridCoveragePass(rows)
	if err != nil {
		return nil, err
	}
	if width == 0 {
		return nil, nil
	}
	grid := make([][]entity.TableCell, len(rows))
	remaining := maxGridCells
	for r, row := range rows {
		cells, used, ok := buildGridRow(r, row, covered[r], coveredKeys[r], width, remaining)
		if !ok {
			return nil, ErrTableTooLarge
		}
		grid[r] = cells
		remaining -= used
	}
	clampGridSpans(grid)
	return trimEmptyGridRows(grid), nil
}

// gridCoveragePass discovers the columns ancestor rowspans occupy in each
// later row and the true grid width. Placement mirrors buildGridRow exactly
// so the width matches what the main pass reaches. Retained coverage slots and
// total span-write work are bounded so a hostile rowspan cannot exhaust memory
// or CPU before the materialized-cell budget runs.
func gridCoveragePass(rows [][]CellInput) ([]map[int]origin, [][]int, int, error) {
	covered := make([]map[int]origin, len(rows))
	coveredKeys := make([][]int, len(rows))
	width := 0
	coverageBudget := maxGridCells
	writeBudget := maxGridCoverageWrites
	for r, row := range rows {
		keys := sortedCoveredColumns(covered[r])
		coveredKeys[r] = keys
		keyCursor := 0
		col := 0
		ci := 0
		for {
			if _, ok := covered[r][col]; ok {
				col++
			} else if ci < len(row) {
				c := row[ci]
				ci++
				cs := spanOf(c.ColSpan)
				rs := spanOf(c.RowSpan)
				originCol := col
				col += cs
				var ok bool
				coverageBudget, writeBudget, ok = registerGridRowSpans(covered, r, originCol, cs, rs, coverageBudget, writeBudget)
				if !ok {
					return nil, nil, 0, ErrTableTooLarge
				}
			} else {
				// No real cell at this column. An ancestor may still own
				// columns further right, so jump to the next covered column
				// instead of stopping; otherwise the row is exhausted.
				next := nextSortedCoveredColumn(keys, &keyCursor, col)
				if next < 0 {
					break
				}
				col = next
			}
			if col > width {
				width = col
			}
		}
	}
	return covered, coveredKeys, width, nil
}

func sortedCoveredColumns(m map[int]origin) []int {
	keys := make([]int, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Ints(keys)
	return keys
}

func nextSortedCoveredColumn(keys []int, cursor *int, col int) int {
	for *cursor < len(keys) && keys[*cursor] <= col {
		*cursor = *cursor + 1
	}
	if *cursor >= len(keys) {
		return -1
	}
	return keys[*cursor]
}

func registerGridRowSpans(covered []map[int]origin, r, originCol, cs, rs, coverageBudget, writeBudget int) (int, int, bool) {
	if rs <= 1 {
		return coverageBudget, writeBudget, true
	}
	for dr := 1; dr < rs; dr++ {
		rr := r + dr
		if rr >= len(covered) {
			return coverageBudget, writeBudget, true
		}
		for dc := 0; dc < cs; dc++ {
			if writeBudget == 0 {
				return 0, 0, false
			}
			writeBudget--
			key := originCol + cs - 1 - dc
			if _, exists := covered[rr][key]; exists {
				covered[rr][key] = origin{r, originCol}
				continue
			}
			if coverageBudget == 0 {
				return 0, 0, false
			}
			coverageBudget--
			if covered[rr] == nil {
				covered[rr] = map[int]origin{}
			}
			covered[rr][key] = origin{r, originCol}
		}
	}
	return coverageBudget, writeBudget, true
}

func buildGridRow(r int, row []CellInput, coveredRow map[int]origin, coveredKeys []int, width, budget int) ([]entity.TableCell, int, bool) {
	// Size this row to its OWN column count, not the whole-table width: a wide
	// row elsewhere must not make every short row allocate megabytes of unused
	// backing capacity. The real-colspan sum plus covered markers is a lower
	// bound once interior gaps before a rowspan continuation are padded; append
	// grows the slice if needed.
	realCols := 0
	for _, c := range row {
		realCols += spanOf(c.ColSpan)
	}
	capacity := realCols + len(coveredKeys)
	if budget < capacity {
		capacity = budget
	}
	cells := make([]entity.TableCell, 0, capacity)
	keyCursor := 0
	col := 0
	ci := 0
	for col < width {
		if o, ok := coveredRow[col]; ok {
			if len(cells) == budget {
				return nil, 0, false
			}
			cells = append(cells, entity.TableCell{
				Covered:   true,
				OriginRow: o.row,
				OriginCol: o.col,
			})
			col++
			continue
		}
		if ci >= len(row) {
			// No more real cells in this source row, but an ancestor's rowspan
			// may still own columns further right. Advance to the next covered
			// column, padding skipped gap columns with empty cells so the
			// Covered marker lands at its logical column index. Trailing gaps
			// with no later Covered marker stay ragged.
			next := nextSortedCoveredColumn(coveredKeys, &keyCursor, col)
			if next < 0 {
				break
			}
			if next-col > budget-len(cells) {
				return nil, 0, false
			}
			for ; col < next; col++ {
				cells = append(cells, entity.TableCell{})
			}
			continue
		}
		c := row[ci]
		ci++
		cs := spanOf(c.ColSpan)
		rs := spanOf(c.RowSpan)
		if cs > budget-len(cells) {
			return nil, 0, false
		}
		cells = append(cells, entity.TableCell{
			Text:    c.Text,
			ColSpan: cs,
			RowSpan: rs,
		})
		// Mark the same-row positions this origin engulfs as Covered markers
		// so the grid stays dense and exactly-once (mirrors AnyDoc's
		// GridBuilder, which fills every covered slot). The back-pointer names
		// the origin slot (col), not the engulfed position (col+dc). Ancestor
		// rowspan continuation markers were registered in the pre-pass.
		for dc := 1; dc < cs; dc++ {
			cells = append(cells, entity.TableCell{
				Covered:   true,
				OriginRow: r,
				OriginCol: col,
			})
		}
		col += cs
	}
	// Rows are NOT padded to a uniform width: trailing gaps stay ragged.
	return cells, len(cells), true
}

// clampGridSpans clamps stored spans to the grid so every claimed position is
// backed.
func clampGridSpans(grid [][]entity.TableCell) {
	for r := range grid {
		w := len(grid[r])
		for c := range grid[r] {
			cell := &grid[r][c]
			if cell.Covered {
				continue
			}
			if cell.RowSpan > len(grid)-r {
				cell.RowSpan = len(grid) - r
			}
			if cell.ColSpan > w-c {
				cell.ColSpan = w - c
			}
		}
	}
}

// trimEmptyGridRows drops trailing rows that carry no real cell and no Covered
// marker. Rows that only carry Covered markers are genuine rowspan
// continuations and must stay so origins remain backed by a real row.
func trimEmptyGridRows(grid [][]entity.TableCell) [][]entity.TableCell {
	for len(grid) > 0 && len(grid[len(grid)-1]) == 0 {
		grid = grid[:len(grid)-1]
	}
	return grid
}

// spanOf clamps a span extent to a minimum of 1.
func spanOf(v int) int {
	if v < 1 {
		return 1
	}
	return v
}

// maxColSpan and maxRowSpan are the HTML standard's own limits: browsers
// clamp a colspan above 1000 and a rowspan above 65534, so the grid must
// apply the same limits. Without an upper bound a malformed or hostile
// attribute (e.g. colspan="100000000") would reach buildGrid and drive a
// multi-gigabyte allocation (row capacity, covered-slot insertion) inside
// the ingestion worker.
const (
	maxColSpan = 1000
	maxRowSpan = 65534
)

// isScopedRowHeader reports whether a th labels a row or row group.
func isScopedRowHeader(n *html.Node) bool {
	for _, attr := range n.Attr {
		if attr.Key == "scope" {
			switch strings.ToLower(strings.TrimSpace(attr.Val)) {
			case "row", "rowgroup":
				return true
			}
		}
	}
	return false
}

// attrInt reads a non-negative integer HTML attribute, clamping 0, negative,
// non-numeric, and above-max values (to 1 and max respectively) so a
// malformed colspan/rowspan never produces a huge or negative grid.
func attrInt(n *html.Node, name string, max int) int {
	for _, a := range n.Attr {
		if strings.EqualFold(a.Key, name) {
			v, err := strconv.Atoi(strings.TrimSpace(a.Val))
			if err != nil || v < 1 {
				return 1
			}
			if v > max {
				return max
			}
			return v
		}
	}
	return 1
}

// RenderTableHTML emits a deterministic <table> markup for a TableData. It is
// the persisted display form of a table chunk: the chunker renders each table
// chunk's Text with it, and the chunk id is a hash of that rendered text. For
// merged tables it emits colspan/rowspan on the origin slot and skips Covered
// slots.
func RenderTableHTML(td *entity.TableData) string {
	if td == nil {
		return ""
	}
	var b strings.Builder
	b.WriteString("<table>")
	if td.Caption != "" {
		b.WriteString("<caption>")
		b.WriteString(html.EscapeString(td.Caption))
		b.WriteString("</caption>")
	}
	b.WriteString("\n")
	for i, row := range td.Grid {
		isHeader := i < td.HeaderRows
		b.WriteString("<tr>")
		for _, cell := range row {
			if cell.Covered {
				continue
			}
			tag := "td"
			if isHeader {
				tag = "th"
			}
			b.WriteString("<")
			b.WriteString(tag)
			if cell.ColSpan > 1 {
				b.WriteString(" colspan=\"")
				b.WriteString(strconv.Itoa(cell.ColSpan))
				b.WriteString("\"")
			}
			if cell.RowSpan > 1 {
				b.WriteString(" rowspan=\"")
				b.WriteString(strconv.Itoa(cell.RowSpan))
				b.WriteString("\"")
			}
			b.WriteString(">")
			b.WriteString(html.EscapeString(cell.Text))
			b.WriteString("</")
			b.WriteString(tag)
			b.WriteString(">")
		}
		b.WriteString("</tr>")
		b.WriteString("\n")
	}
	b.WriteString("</table>")
	b.WriteString("\n")
	return b.String()
}

// cellText returns the visible text of a table cell: text nodes contribute
// verbatim, <br> becomes a newline, inert elements are skipped, and other
// elements are descended. Block elements inside the cell (paragraphs, list
// items, divs, a nested table's rows and cells) each start a new line, so
// "<li>Red</li><li>Blue</li>" reads "Red\nBlue" instead of "RedBlue"; the
// lines of such a cell are then trimmed and blank ones dropped. A cell
// without block elements is only TrimSpace'd.
func cellText(cell *html.Node) string {
	var sb strings.Builder
	hasBlock := false
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		switch {
		case n.Type == html.TextNode:
			sb.WriteString(n.Data)
		case isHTMLElement(n, "br"):
			sb.WriteByte('\n')
		case n.Type == html.ElementNode && isInertElement(n.Data):
			return
		}
		block := n.Type == html.ElementNode && isBlockElement(n.Data)
		if block {
			hasBlock = true
			sb.WriteByte('\n')
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
		if block {
			sb.WriteByte('\n')
		}
	}
	for c := cell.FirstChild; c != nil; c = c.NextSibling {
		walk(c)
	}
	if !hasBlock {
		return strings.TrimSpace(sb.String())
	}
	var lines []string
	for _, line := range strings.Split(sb.String(), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n")
}

// isBlockElement reports whether tag starts a new line of text when it
// appears inside a table cell.
func isBlockElement(tag string) bool {
	switch tag {
	case "address", "article", "aside", "blockquote", "caption", "dd", "details",
		"div", "dl", "dt", "figcaption", "figure", "footer", "h1", "h2", "h3",
		"h4", "h5", "h6", "header", "hr", "li", "main", "nav", "ol", "p", "pre",
		"section", "summary", "table", "tbody", "td", "tfoot", "th", "thead",
		"tr", "ul":
		return true
	}
	return false
}

func isHTMLElement(n *html.Node, tag string) bool {
	return n.Type == html.ElementNode && n.Namespace == "" && n.Data == tag
}

func isInertElement(tag string) bool {
	switch tag {
	case "script", "style", "noscript", "template":
		return true
	}
	return false
}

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

package table

import (
	"maps"
	"math"
	"slices"
	"sort"
	"strings"

	pdf "ragflow/internal/deepdoc/parser/pdf/type"
)

// MergeTablesAcrossPages joins table regions that border the break between
// consecutive pages. A detected boundary or incompatible table structure
// keeps the regions separate. Matching detected headers are emitted once.
func MergeTablesAcrossPages(tables []pdf.TableItem, medianHeights, pageHeights map[int]float64, boxes []pdf.TextBox) []pdf.TableItem {
	if len(tables) <= 1 {
		return tables
	}
	type indexed struct {
		idx, page int
		region    pdf.Position
	}
	var items []indexed
	for i, table := range tables {
		regions := tableRegionPositions(table)
		if len(regions) > 0 && len(regions[0].PageNumbers) > 0 {
			items = append(items, indexed{i, regions[0].PageNumbers[0], regions[0]})
		}
	}
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].page != items[j].page {
			return items[i].page < items[j].page
		}
		return items[i].region.Top < items[j].region.Top
	})
	first, last := make(map[int]int), make(map[int]int)
	for i, item := range items {
		if _, ok := first[item.page]; !ok {
			first[item.page] = i
		}
		last[item.page] = i
	}
	// An inner detection can have a later top than the surrounding table.
	// Use the enclosing region as the page tail when they cover the same columns.
	for i, item := range items {
		tail := items[last[item.page]].region
		if item.region.Top <= tail.Top && item.region.Bottom > tail.Bottom &&
			hasTableWidthOverlap(item.region, tail) {
			last[item.page] = i
		}
	}
	boxesByPage := make(map[int][]pdf.TextBox)
	for _, box := range boxes {
		if box.HasPageNumber {
			boxesByPage[box.PageNumber] = append(boxesByPage[box.PageNumber], box)
		}
	}
	merged := make([]bool, len(tables))
	var result []pdf.TableItem

	for index, it := range items {
		if merged[it.idx] {
			continue
		}
		anchor := tables[it.idx]
		merged[it.idx] = true
		var contGrids [][][]pdf.TSRCell
		pages := []pdf.TableItem{anchor}
		anchor.RegionPositions = tableRegionPositions(anchor)
		// EE V/H per-page spans: record each page's slice of the flat Cells and
		// its crop transform so the EE V/H renderer can overlay each page's
		// boxes on only that page's cells. Harmless to OSS: no OSS TableItem
		// sets VHPageSpans/RenderVH, so this data is never read there.
		var vhSpans []pdf.VHPageSpan
		var hasContSpan bool
		if len(anchor.Cells) > 0 {
			vhSpans = append(vhSpans, pdf.VHPageSpan{
				Page: it.page, CellStart: 0, CellEnd: len(anchor.Cells),
				Scale: anchor.Scale, CropOffX: anchor.CropOffX, CropOffY: anchor.CropOffY,
			})
		}

		anchorHeader, anchorHeaderOK := tableHeaderOf(&anchor)
		for last[it.page] == index {
			next, ok := first[it.page+1]
			if !ok || merged[items[next].idx] {
				break
			}
			jt := items[next]
			right := &tables[jt.idx]
			if !pageEdgeTablesMatch(it.region, jt.region, pageHeights, medianHeights) ||
				anchor.RenderVH != right.RenderVH ||
				hasTableBoundary(boxesByPage[it.page], it.region, jt.region) ||
				hasTableBoundary(boxesByPage[jt.page], it.region, jt.region) {
				break
			}
			candidateHeader, candidateHeaderOK := tableHeaderOf(right)
			if !canMergeTableHeader(anchorHeader, anchorHeaderOK, candidateHeader, candidateHeaderOK) ||
				!pageColumnsMatch(tables[it.idx], *right, it.region, jt.region) {
				break
			}
			// Merge: combine cells and positions. A continuation page that
			// repeats the anchor's header must not contribute a second header
			// block to the merged grid.
			cells, grid := right.Cells, right.Grid
			page := *right
			if anchorHeaderOK && candidateHeaderOK && candidateHeader.hasText &&
				candidateHeader.text == anchorHeader.text {
				cells, grid = dropTableHeaderRows(*right, candidateHeader.rows)
				page.HeaderRows = 0
			}
			page.Grid = grid
			pages = append(pages, page)
			contStart := len(anchor.Cells)
			anchor.Cells = append(anchor.Cells, cells...)
			if len(cells) > 0 {
				vhSpans = append(vhSpans, pdf.VHPageSpan{
					Page: jt.page, CellStart: contStart, CellEnd: len(anchor.Cells),
					Scale: tables[jt.idx].Scale, CropOffX: tables[jt.idx].CropOffX, CropOffY: tables[jt.idx].CropOffY,
				})
				hasContSpan = true
			}
			anchor.Positions = append(anchor.Positions, tables[jt.idx].Positions...)
			anchor.RegionPositions = append(anchor.RegionPositions, tableRegionPositions(tables[jt.idx])...)
			if len(grid) > 0 {
				contGrids = append(contGrids, grid)
			}
			if tables[jt.idx].Caption != "" {
				if anchor.Caption != "" {
					anchor.Caption += " "
				}
				anchor.Caption += tables[jt.idx].Caption
			}
			merged[jt.idx] = true
			it, index = jt, next
		}
		// Rebuild the merged Grid from the per-page grids so ConstructTable
		// emits rows from every merged page, not just the stale anchor
		// (page-0) grid. Only when the anchor already had a Grid (the
		// production path); Grid-less tables fall back to the cells path
		// and must be left untouched to avoid regression.
		//
		// The anchor and continuation pages form ONE logical table, but TSR
		// can detect a slightly different number of columns per page (or even
		// per row within a page). A non-uniform grid must NOT cause the
		// continuation rows to be dropped — doing so silently deletes an
		// entire continuation page from the output.
		//
		// We stack the unpadded per-page grids first, so the zero-coordinate
		// padding cells never enter the Y-shift math in stackGrids /
		// gridYExtent, then align the rebuilt grid to a shared column model:
		// the maximum column count seen across all rows of all grids, padding
		// shorter rows by index. Column i of a continuation page maps to
		// column i of the anchor because they are the same logical column of
		// one cross-page table, so padding keeps the grid uniform
		// (CalSpans / CleanupOrphanColumns / ToTableData never see a jagged
		// grid) while preserving every row.
		if len(anchor.Grid) > 0 && len(contGrids) > 0 {
			allGrids := append([][][]pdf.TSRCell{anchor.Grid}, contGrids...)
			uniCols := 0
			for _, g := range allGrids {
				for _, row := range g {
					if len(row) > uniCols {
						uniCols = len(row)
					}
				}
			}
			keep := true
			for _, g := range allGrids {
				if len(g) == 0 {
					// Degenerate grid with no rows: degrade to anchor-only so
					// we don't build a malformed grid.
					keep = false
					break
				}
			}
			if keep {
				// Stack the unpadded grids first so the padded zero-coordinate
				// cells stay out of the Y-shift calculation, then align the
				// rebuilt grid to the shared column model.
				if rebuilt := stackGrids(allGrids...); len(rebuilt) > 0 {
					anchor.Grid = padGridCols(rebuilt, uniCols)
					if !anchor.RenderVH {
						if stitched := stitchPages(pages, anchor.Grid, uniCols); stitched != nil {
							anchor.Grid = stitched
						}
					}
				}
			}
			// Re-run the post-GroupCells cleanup that processOneTable would
			// otherwise have applied per-page: stackGrids rebuilds the grid
			// from raw (un-cleaned) per-page cells, so the empty / orphan
			// cleanup done inside ConstructTable never runs on the merged
			// grid. Without it, an extra "table row" detected next to a
			// "table projected row header" on a cross-page continuation
			// page leaks into the merged grid as a row of empty cells,
			// inflating item.Grid with a spurious empty row that R-based
			// grouping never produces. See table_construct.go DropAllEmptyRows
			// for the matching per-page fix.
			if len(anchor.Grid) > 0 && HasText(anchor.Grid) {
				anchor.Grid = DropAllEmptyRows(anchor.Grid)
				anchor.Grid = CleanupOrphanColumns(anchor.Grid)
				anchor.Grid = CleanupOrphanRows(anchor.Grid)
				anchor.Rows = RowsToStrings(anchor.Grid)
			}
		}
		if hasContSpan {
			anchor.VHPageSpans = vhSpans
		}
		result = append(result, anchor)
	}
	// Append unprocessed tables (those with empty Positions) so they
	// are not silently dropped from the output.
	for i := range tables {
		if !merged[i] {
			result = append(result, tables[i])
		}
	}
	return result
}

func tableRegionPositions(item pdf.TableItem) []pdf.Position {
	if len(item.RegionPositions) > 0 {
		return append([]pdf.Position(nil), item.RegionPositions...)
	}
	pages := mergedTablePages(&item)
	positions := make([]pdf.Position, 0, len(pages))
	for i, page := range pages {
		pos := pdf.Position{PageNumbers: []int{page}}
		found := false
		for _, p := range item.Positions {
			onPage := len(p.PageNumbers) == 0
			for _, pn := range p.PageNumbers {
				onPage = onPage || pn == page
			}
			if !onPage {
				continue
			}
			if !found {
				pos.Left, pos.Right, pos.Top, pos.Bottom = p.Left, p.Right, p.Top, p.Bottom
				found = true
			} else {
				pos.Left, pos.Right = math.Min(pos.Left, p.Left), math.Max(pos.Right, p.Right)
				pos.Top, pos.Bottom = math.Min(pos.Top, p.Top), math.Max(pos.Bottom, p.Bottom)
			}
		}
		if i == 0 && item.RegionRight > item.RegionLeft && item.RegionBottom > item.RegionTop {
			pos.Left, pos.Right, pos.Top, pos.Bottom = item.RegionLeft, item.RegionRight, item.RegionTop, item.RegionBottom
			found = true
		}
		if !found {
			// A page with no matching position must not reach the crop plan:
			// an empty rectangle renders as a 1x1 placeholder plus a stitch
			// gap, injecting a blank band into the preview.
			continue
		}
		positions = append(positions, pos)
	}
	return positions
}

// tableHeaderSignature is the normalized header block used by the cross-page
// merge guard. rows and columns preserve the block's shape; text includes empty
// cells and row boundaries so two headers with the same visible labels but
// different layouts are not treated as repeats.
type tableHeaderSignature struct {
	rows    int
	columns int
	text    string
	hasText bool
}

// tableHeaderOf derives a comparable header signature from a table's grid.
// It returns false when the table carries no header metadata (HeaderRows is
// zero), so callers can fall back to the legacy geometry-only behavior for
// headerless tables and fixtures that do not populate the field.
func tableHeaderOf(item *pdf.TableItem) (tableHeaderSignature, bool) {
	if item == nil || len(item.Grid) == 0 || item.HeaderRows <= 0 || item.HeaderRows > len(item.Grid) {
		return tableHeaderSignature{}, false
	}
	rows := item.HeaderRows
	columns := 0
	hasText := false
	headerRows := make([]string, 0, rows)
	for _, row := range item.Grid[:rows] {
		if len(row) > columns {
			columns = len(row)
		}
		cells := make([]string, len(row))
		for i, cell := range row {
			if strings.Contains(cell.Label, "covered") {
				continue
			}
			value := normalizeTableHeaderCell(cell.Text)
			if value != "" {
				hasText = true
			}
			cells[i] = value
		}
		headerRows = append(headerRows, strings.Join(cells, "\x1f"))
	}
	return tableHeaderSignature{
		rows:    rows,
		columns: columns,
		text:    strings.Join(headerRows, "\x1e"),
		hasText: hasText,
	}, true
}

// canMergeTableHeader rejects a geometry-only cross-page candidate when both
// tables expose a header and their shape or normalized content disagree. Empty
// cells and row boundaries are part of the signature, so a header with an
// inserted empty column is not accepted as a repeated header. When only one
// side has usable header text, matching shape is sufficient: the other page's
// header may simply have been missed by TSR.
func canMergeTableHeader(anchor tableHeaderSignature, anchorOK bool, candidate tableHeaderSignature, candidateOK bool) bool {
	if !anchorOK || !candidateOK {
		return true
	}
	if anchor.rows != candidate.rows || anchor.columns != candidate.columns {
		return false
	}
	if anchor.hasText && candidate.hasText {
		return anchor.text == candidate.text
	}
	return true
}

func normalizeTableHeaderCell(text string) string {
	return strings.Join(strings.Fields(strings.ToLower(text)), " ")
}

// dropTableHeaderRows removes the continuation table's repeated header rows
// from both the grid and the flat TSR cells before they are stacked onto the
// anchor. Cells are filtered by their Y band, matching the grid's crop-space
// coordinates.
func dropTableHeaderRows(item pdf.TableItem, rows int) ([]pdf.TSRCell, [][]pdf.TSRCell) {
	if rows <= 0 {
		return item.Cells, item.Grid
	}
	if rows >= len(item.Grid) {
		return nil, nil
	}
	top, bottom := gridYExtent(item.Grid[:rows])
	cells := make([]pdf.TSRCell, 0, len(item.Cells))
	for _, cell := range item.Cells {
		center := (cell.Y0 + cell.Y1) / 2
		if center >= top && center <= bottom {
			continue
		}
		cells = append(cells, cell)
	}
	return cells, item.Grid[rows:]
}

// stackGrids concatenates per-page grids (each already built correctly by
// processOneTable) into one grid for a cross-page-merged table. Continuation
// pages are shifted in Y so their rows sit strictly below the anchor rows,
// keeping Y-based downstream logic (span detection, ordering) monotonic.
func stackGrids(grids ...[][]pdf.TSRCell) [][]pdf.TSRCell {
	var out [][]pdf.TSRCell
	prevMaxY := 0.0
	for _, g := range grids {
		if len(g) == 0 {
			continue
		}
		minY, maxY := gridYExtent(g)
		if prevMaxY > 0 {
			// Place this page's rows below everything stacked so far, with a
			// gap of at least one row height to avoid false row grouping.
			shift := prevMaxY - minY + math.Max(maxY-minY, 1)
			g = shiftGridY(g, shift)
			maxY += shift
		}
		out = append(out, g...)
		prevMaxY = maxY
	}
	return out
}

// gridYExtent returns the min/max Y0/Y1 across all cells of a grid.
func gridYExtent(g [][]pdf.TSRCell) (minY, maxY float64) {
	first := true
	for _, row := range g {
		for _, c := range row {
			if first {
				minY, maxY = c.Y0, c.Y1
				first = false
				continue
			}
			if c.Y0 < minY {
				minY = c.Y0
			}
			if c.Y1 > maxY {
				maxY = c.Y1
			}
		}
	}
	return minY, maxY
}

// padGridCols returns a copy of grid with every row extended to width uniCols
// by appending zero-valued cells. Grids shorter than uniCols keep their
// existing cells at the same column indices; column i of a continuation page
// maps to column i of the anchor because they are the same logical column of
// one cross-page table. Rows are never added or removed, so no content is
// lost when per-page (or per-row) column counts differ.
func padGridCols(grid [][]pdf.TSRCell, uniCols int) [][]pdf.TSRCell {
	if uniCols <= 0 {
		return grid
	}
	out := make([][]pdf.TSRCell, len(grid))
	for i, row := range grid {
		if len(row) >= uniCols {
			out[i] = row
			continue
		}
		nr := make([]pdf.TSRCell, uniCols)
		copy(nr, row)
		out[i] = nr
	}
	return out
}

// shiftGridY returns a copy of g with every cell's Y0/Y1 shifted by dy.
func shiftGridY(g [][]pdf.TSRCell, dy float64) [][]pdf.TSRCell {
	out := make([][]pdf.TSRCell, len(g))
	for i, row := range g {
		nr := make([]pdf.TSRCell, len(row))
		for j, c := range row {
			nc := c
			// Positionless grid placeholders must stay out of span geometry.
			if c.X0 != 0 || c.X1 != 0 || c.Y0 != 0 || c.Y1 != 0 {
				nc.Y0 += dy
				nc.Y1 += dy
			}
			nr[j] = nc
		}
		out[i] = nr
	}
	return out
}

// Keep the physical page cursor independent of the row receiving the text.
func stitchPages(pages []pdf.TableItem, ordinary [][]pdf.TSRCell, cols int) [][]pdf.TSRCell {
	grids := make([][][]pdf.TSRCell, len(pages))
	for i, page := range pages {
		grids[i] = slices.Clone(page.Grid)
	}
	targetPage, targetRow := -1, -1
	var record [][]pdf.TSRCell
	for i := 1; i < len(pages); i++ {
		left, right := pages[i-1], pages[i]
		source := left.Grid
		if len(grids[i-1]) > 0 {
			targetPage, targetRow = i-1, lastDataRow(left, grids[i-1])
			if targetRow < left.HeaderRows || targetRow < 0 {
				continue
			}
			source = grids[i-1][targetRow : targetRow+1]
			record = source
		} else if len(left.Grid) == 0 || targetPage < 0 || targetRow < 0 {
			targetPage = -1
			continue
		}
		count := continuationCount(left, right, pages[0], source, record)
		item := pages[targetPage]
		target := slices.Clone(grids[targetPage][targetRow])
		if count == 0 || !appendFragments(item, target, right.Grid[:count]) {
			continue
		}
		grids[targetPage][targetRow] = target
		grids[i] = grids[i][count:]
		record = append(slices.Clone(record), right.Grid[:count]...)
	}
	if slices.EqualFunc(pages, grids, func(page pdf.TableItem, grid [][]pdf.TSRCell) bool { return len(page.Grid) == len(grid) }) {
		return nil
	}
	candidate := padGridCols(stackGrids(grids...), cols)
	if !safeStitchedGrid(pages, grids, ordinary, candidate) {
		return nil
	}
	return candidate
}
func lastDataRow(item pdf.TableItem, rows [][]pdf.TSRCell) int {
	last := len(rows) - 1
	if last >= item.HeaderRows && len(rows[last]) > 0 && parentRowNumber.MatchString(strings.TrimSpace(rows[last][0].Text)) && !HasAnyText(rows[last][1:]) {
		_, bottom := gridYExtent([][]pdf.TSRCell{GridRowBands(item.Cells)})
		if bottom > 0 && rows[last][0].Y0 > bottom {
			last--
		}
	}
	return last
}
func cleanSpanGrid(grid [][]pdf.TSRCell) [][]pdf.TSRCell {
	rows := DropAllEmptyRows(shiftGridY(grid, 0))
	if len(rows) == 0 {
		return nil
	}
	nCols := len(rows[0])
	clean := CleanupOrphanRows(CleanupOrphanColumns(rows))
	if len(clean) != len(rows) || len(clean[0]) != nCols {
		return nil
	}
	return clean
}
func safeStitchedGrid(pages []pdf.TableItem, grids [][][]pdf.TSRCell, ordinary, candidate [][]pdf.TSRCell) bool {
	before, after := cleanSpanGrid(ordinary), cleanSpanGrid(candidate)
	var mapping []int
	retained := 0
	for i, page := range pages {
		consume := len(page.Grid) - len(grids[i])
		for range DropAllEmptyRows(page.Grid[:consume]) {
			mapping = append(mapping, -1)
		}
		for range DropAllEmptyRows(grids[i]) {
			mapping = append(mapping, retained)
			retained++
		}
	}
	if before == nil || after == nil || len(before) != len(mapping) || len(after) != retained {
		return false
	}
	expected := make(map[[2]int][2]int)
	original, covered := calSpans(before, true)
	changed, afterCovered := calSpans(after, true)
	for pos := range covered {
		if r := mapping[pos[0]]; r >= 0 && (!afterCovered[[2]int{r, pos[1]}] || before[pos[0]][pos[1]].Text != after[r][pos[1]].Text) {
			return false
		}
	}
	for origin, span := range original {
		end := origin[0] + span[1] - 1
		first, last := mapping[origin[0]], mapping[end]
		if first == -1 && last == -1 && !slices.ContainsFunc(mapping[origin[0]:end+1], func(row int) bool { return row >= 0 }) {
			continue
		}
		if first < 0 || last-first != end-origin[0] || before[origin[0]][origin[1]].Text != after[first][origin[1]].Text {
			return false
		}
		expected[[2]int{mapping[origin[0]], origin[1]}] = span
	}
	return original != nil && changed != nil && maps.Equal(expected, changed)
}

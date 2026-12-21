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
	"sort"
	"strings"

	pdf "ragflow/internal/deepdoc/parser/pdf/type"
	"ragflow/internal/entity"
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
		// PR1 retains the original page grids after repeated-header removal.
		// The logical continuation draft is created only after an accepted
		// table link and plausible textual row evidence.
		joinedPages := []continuationPage{{index: it.idx, grid: anchor.Grid}}
		var grids [][][]pdf.TSRCell
		var gridPages []int
		var logical *entity.TableData
		var geometry ownerGeometry
		protectedRows := make(map[int]bool)
		var numbering map[int]numberPattern
		var headers []string
		var previousPageRows [][]pdf.TSRCell
		var previousPageData *entity.TableData
		rowCount := 0
		previousConsumed := false
		previousPrefix := 0
		destinationRow, destinationGrid, destinationLogicalRow := -1, -1, -1
		var record []entity.TableCell
		var recordParts [][]entity.TableCell
		var destinationIndependent bool
		anchor.RegionPositions = tableRegionPositions(anchor)
		// EE V/H per-page spans record each page's slice of the flat Cells and
		// its crop transform for the paged renderer.
		var vhSpans []pdf.VHPageSpan
		var hasContSpan bool
		if len(anchor.Cells) > 0 {
			vhSpans = append(vhSpans, pdf.VHPageSpan{
				Page: it.page, CellStart: 0, CellEnd: len(anchor.Cells),
				Scale: anchor.Scale, CropOffX: anchor.CropOffX, CropOffY: anchor.CropOffY,
			})
		}

		anchorHeader, anchorHeaderOK := tableHeaderOf(&tables[it.idx])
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
			// PR1 accepts the table link and removes any repeated header.
			cells, rawGrid := right.Cells, right.Grid
			if anchorHeaderOK && candidateHeaderOK && candidateHeader.hasText &&
				candidateHeader.text == anchorHeader.text {
				cells, rawGrid = dropTableHeaderRows(*right, candidateHeader.rows)
			}

			// A candidate can use the earlier pages' owners, but speculative
			// continuation state is retained only when a plan succeeds.
			consumed := 0
			page := continuationPage{index: jt.idx, grid: rawGrid}
			priorPage := &joinedPages[len(joinedPages)-1]
			possible := false
			if !anchor.RenderVH && len(anchor.Grid) > 0 {
				// Reuse the original single-page owner projection for evidence.
				// Only a possible seam requires an accumulated logical table.
				if priorPage.data == nil {
					priorPage.rows, priorPage.data, priorPage.geometry = prepareLogicalPage(tables[priorPage.index], priorPage.grid)
				}
				page.rows, page.data, page.geometry = prepareLogicalPage(*right, rawGrid)
				possible = priorPage.data != nil && page.data != nil &&
					hasPotentialRowContinuation(priorPage.data.Grid, priorPage.data.Grid, page.data.Grid)
			}
			if logical == nil && possible {
				grids, gridPages, logical, geometry, previousPageRows, previousPageData, headers = prepareContinuationHistory(tables, joinedPages)
				if logical != nil {
					rowCount = len(logical.Grid)
					numbering = make(map[int]numberPattern)
				}
			}
			if logical != nil {
				grid, rightData := page.rows, page.data
				sourceGrid := grid
				candidateHeaders := headers
				if len(candidateHeaders) == 0 && right.HeaderRows > 0 {
					_, headerData, _ := prepareLogicalPage(*right, right.Grid)
					candidateHeaders = recordColumnHeaders(headerData, right.HeaderRows)
				}
				if rightData != nil {
					history := continuationRecordHistory(tables, joinedPages, len(logicalPageColumnDividers(tables[it.idx], it.region))+1)
					independent := destinationIndependent
					if !previousConsumed && priorPage.data != nil && len(priorPage.rows) > 0 {
						last := lastDataRow(tables[priorPage.index], priorPage.rows)
						independent = last >= priorPage.excludedPrefix && independentRecordRows(tables[priorPage.index], priorPage.rows, priorPage.data.Grid)[last]
					}
					candidateNumbering := maps.Clone(numbering)
					tail, count, columns, candidate := pageRowContinuation(tables[it.idx], *right,
						previousPageRows, grid, previousPageData, rightData, it.region, jt.region,
						previousConsumed, independent, record, recordParts, history, candidateHeaders, candidateNumbering)
					page.excludedPrefix = candidate
					sourceTail := tail
					lastGrid := len(grids) - 1
					if destinationRow >= 0 {
						lastGrid = destinationGrid
						tail = destinationRow
					} else {
						tail -= previousPrefix
					}
					if count > 0 && tail >= 0 {
						target := rowCount - len(grids[lastGrid]) + tail
						if destinationRow >= 0 {
							target = destinationLogicalRow
						}
						if planned, plannedGeometry, ok := mergeLogicalTables(logical, rightData, geometry, page.geometry, target, count, columns, grids[lastGrid][tail]); ok {
							syncContinuationOwners(grids, gridPages, tables, logical, planned, target)
							logical = planned
							geometry = plannedGeometry
							numbering = candidateNumbering
							protectedRows[target] = true
							consumed = count
							page.excludedPrefix = count
							grid = grid[count:]
							if count > lastDataRow(*right, sourceGrid) {
								destinationRow, destinationGrid, destinationLogicalRow = tail, lastGrid, target
								destinationIndependent = independent
								record = logical.Grid[target][:len(columns.owner)]
								if len(recordParts) == 0 {
									recordParts = [][]entity.TableCell{previousPageData.Grid[sourceTail]}
								}
								recordParts = append(recordParts, rightData.Grid[:count]...)
							}
						}
					}
					if consumed == 0 {
						combined, combinedGeometry, ok := mergeLogicalTables(logical, rightData, geometry, page.geometry, 0, 0, continuationColumns{}, nil)
						if ok {
							logical = combined
							geometry = combinedGeometry
						} else {
							// No incomplete result may replace the original grid.
							logical = nil
							geometry = nil
							clear(protectedRows)
						}
					}
				} else {
					// An empty source contributes no logical rows.
					grid = nil
				}
				if logical != nil {
					headers = candidateHeaders
					rowCount += len(grid)
					if len(grid) > 0 {
						grids = append(grids, grid)
						gridPages = append(gridPages, jt.idx)
					}
					previousPageRows, previousPageData = sourceGrid, rightData
					previousConsumed = consumed > 0 && consumed > lastDataRow(*right, sourceGrid)
					previousPrefix = consumed
				}
			}
			joinedPages = append(joinedPages, page)
			if len(protectedRows) == 0 {
				// No accepted row continuation. Discard the speculative model;
				// PR1's original grids and existing cleanup remain authoritative.
				logical, grids, numbering, headers = nil, nil, nil, nil
				geometry = nil
				gridPages = nil
				previousPageRows, previousPageData = nil, nil
				previousConsumed, previousPrefix = false, 0
			}
			if !previousConsumed {
				destinationRow, destinationGrid, destinationLogicalRow = -1, -1, -1
				destinationIndependent = false
				record, recordParts = nil, nil
			}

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
			if tables[jt.idx].Caption != "" {
				if anchor.Caption != "" {
					anchor.Caption += " "
				}
				anchor.Caption += tables[jt.idx].Caption
			}
			merged[jt.idx] = true
			it, index = jt, next
		}
		preserve := len(protectedRows) > 0 && logical != nil
		if !preserve {
			grids = [][][]pdf.TSRCell{joinedPages[0].grid}
			for _, page := range joinedPages[1:] {
				if len(page.grid) > 0 {
					grids = append(grids, page.grid)
				}
			}
		}
		// Keep PR1's stacking and source crop coordinates for ordinary cleanup.
		// The successful continuation path additionally carries logical owners.
		if len(joinedPages) > 1 {
			anchor.Grid = grids[0]
		}
		if len(anchor.Grid) > 0 && len(grids) > 1 {
			uniCols := 0
			for _, g := range grids {
				for _, row := range g {
					uniCols = max(uniCols, len(row))
				}
			}
			keep := true
			for _, g := range grids {
				if len(g) == 0 {
					keep = false
					break
				}
			}
			if keep {
				// Stack unpadded grids before normalizing column counts.
				if rebuilt := stackGridsWithGeometry(geometry, grids...); len(rebuilt) > 0 {
					anchor.Grid = padGridCols(rebuilt, uniCols)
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
				if preserve {
					anchor.Grid, logical = dropEmptyLogicalRows(anchor.Grid, logical, protectedRows, geometry)
					anchor.Grid = cleanupUnownedOrphans(anchor.Grid, logical, protectedRows, geometry)
				} else {
					anchor.Grid = DropAllEmptyRows(anchor.Grid)
					anchor.Grid = CleanupOrphanColumns(anchor.Grid)
					anchor.Grid = CleanupOrphanRows(anchor.Grid)
				}
				anchor.Rows = RowsToStrings(anchor.Grid)
			}
		} else if preserve {
			anchor.Grid, logical = dropEmptyLogicalRows(anchor.Grid, logical, protectedRows, geometry)
			anchor.Grid = cleanupUnownedOrphans(anchor.Grid, logical, protectedRows, geometry)
			anchor.Rows = RowsToStrings(anchor.Grid)
		}
		if preserve {
			anchor.Grid = applyOwnerGeometry(anchor.Grid, geometry)
			logical.Caption = anchor.Caption
			anchor.LogicalTable = logical
			anchor.Rows = logical.CellTexts()
			anchor.GridColumnIndices = nil
		}
		if hasContSpan {
			anchor.VHPageSpans = vhSpans
		}
		result = append(result, anchor)
	}
	// Append unprocessed tables without page positions.
	for i := range tables {
		if !merged[i] {
			result = append(result, tables[i])
		}
	}
	return result
}

// continuationPage retains an original PR1 grid, enabling a later accepted
// continuation to recover ownership from earlier pages in the same table.
type continuationPage struct {
	index          int
	grid           [][]pdf.TSRCell
	rows           [][]pdf.TSRCell
	data           *entity.TableData
	geometry       ownerGeometry
	excludedPrefix int
}

// hasPotentialRowContinuation screens only for the existing textual evidence.
// Matching columns, numbering, row bands and ownership are checked on demand.
func hasPotentialRowContinuation(tail, prior, following [][]entity.TableCell) bool {
	outgoing, priorSubitem := false, false
	for _, row := range tail {
		for _, cell := range row {
			outgoing = outgoing || rowContinues.MatchString(strings.TrimSpace(cell.Text))
		}
	}
	for _, row := range prior {
		for _, cell := range row {
			priorSubitem = priorSubitem || len(subitemNumbers(cell.Text)) > 0
		}
	}
	if !outgoing && !priorSubitem {
		return false
	}
	followingSubitems := 0
	for _, row := range following {
		for _, cell := range row {
			if outgoing && rowContinued.MatchString(strings.TrimSpace(cell.Text)) {
				return true
			}
			if priorSubitem {
				followingSubitems += len(subitemNumbers(cell.Text))
				if followingSubitems >= 2 {
					return true
				}
			}
		}
	}
	return false
}

func prepareContinuationHistory(tables []pdf.TableItem, pages []continuationPage) (grids [][][]pdf.TSRCell, gridPages []int, logical *entity.TableData, geometry ownerGeometry, previousRows [][]pdf.TSRCell, previousData *entity.TableData, headers []string) {
	for i, page := range pages {
		item := tables[page.index]
		previousRows, previousData = page.rows, page.data
		if len(previousRows) > 0 && (previousData == nil || len(previousRows) != len(previousData.Grid)) {
			return nil, nil, nil, nil, nil, nil, nil
		}
		if i == 0 || len(previousRows) > 0 {
			grids = append(grids, previousRows)
			gridPages = append(gridPages, page.index)
		}
		var ok bool
		logical, geometry, ok = mergeLogicalTables(logical, previousData, geometry, page.geometry, 0, 0, continuationColumns{}, nil)
		if !ok {
			return nil, nil, nil, nil, nil, nil, nil
		}
		if len(headers) == 0 && item.HeaderRows > 0 {
			_, headerData, _ := prepareLogicalPage(item, item.Grid)
			headers = recordColumnHeaders(headerData, item.HeaderRows)
		}
	}
	return
}

// Read numbering from the independent source records of the same joined
// table. Rejected or consumed page-head groups cannot become training rows.
func continuationRecordHistory(tables []pdf.TableItem, pages []continuationPage, width int) [][]entity.TableCell {
	var history [][]entity.TableCell
	for _, page := range pages {
		if page.data == nil || len(page.rows) == 0 {
			continue
		}
		item := tables[page.index]
		region := tableRegionPositions(item)[0]
		dividers := logicalPageColumnDividers(item, region)
		if dividers == nil || len(dividers)+1 != width {
			continue
		}
		start := page.excludedPrefix
		if len(page.grid) == len(item.Grid) {
			start = max(start, item.HeaderRows)
		}
		independent := independentRecordRows(item, page.rows, page.data.Grid)
		for r := start; r <= lastDataRow(item, page.rows); r++ {
			if independent[r] && rowFitsColumns(item, page.rows[r], region, dividers) && len(page.data.Grid[r]) == width {
				history = append(history, page.data.Grid[r])
			}
		}
	}
	return history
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
	return stackGridsWithGeometry(nil, grids...)
}

func stackGridsWithGeometry(geometry ownerGeometry, grids ...[][]pdf.TSRCell) [][]pdf.TSRCell {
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
			// Use the same source-page transform as the physical Grid.
			for pos, cell := range geometry {
				if pos[0] >= len(out) && pos[0] < len(out)+len(g) {
					cell.Y0 += shift
					cell.Y1 += shift
					geometry[pos] = cell
				}
			}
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

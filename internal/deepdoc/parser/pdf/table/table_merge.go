package table

import (
	"math"
	"slices"
	"sort"
	"strings"

	pdf "ragflow/internal/deepdoc/parser/pdf/type"
)

// MergeTablesAcrossPages joins consecutive page-edge regions and removes a
// repeated header before stacking the grids. Heights are in PDF points.
func MergeTablesAcrossPages(tables []pdf.TableItem, medianHeights, pageHeights map[int]float64, boxes ...pdf.TextBox) []pdf.TableItem {
	if len(tables) <= 1 {
		return tables
	}
	// Sort by position for deterministic adjacency.
	type indexed struct {
		idx    int
		pg     int
		region pdf.Position
	}
	var items []indexed
	for i, tbl := range tables {
		if len(tbl.Positions) == 0 {
			continue
		}
		regions := tableRegionPositions(tbl)
		if len(regions) == 0 || len(regions[0].PageNumbers) == 0 {
			continue
		}
		items = append(items, indexed{i, regions[0].PageNumbers[0], regions[0]})
	}
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].pg != items[j].pg {
			return items[i].pg < items[j].pg
		}
		return items[i].region.Top < items[j].region.Top
	})
	first, last := make(map[int]int), make(map[int]int)
	for _, item := range items {
		if _, ok := first[item.pg]; !ok {
			first[item.pg] = item.idx
		}
		last[item.pg] = item.idx
	}
	boxesByPage := make(map[int][]pdf.TextBox)
	for _, box := range boxes {
		if box.HasPageNumber {
			boxesByPage[box.PageNumber] = append(boxesByPage[box.PageNumber], box)
		}
	}

	merged := make([]bool, len(tables))
	var result []pdf.TableItem

	for _, it := range items {
		if merged[it.idx] {
			continue
		}
		anchor := tables[it.idx]
		merged[it.idx] = true
		grids := [][][]pdf.TSRCell{anchor.Grid}
		anchor.RegionPositions = tableRegionPositions(anchor)
		// EE V/H per-page spans: record each page's slice of the flat Cells and
		// its crop transform so the EE V/H renderer can overlay each page's
		// boxes on only that page's cells. Harmless to OSS: no OSS TableItem
		// sets VHPageSpans/RenderVH, so this data is never read there.
		var vhSpans []pdf.VHPageSpan
		var hasContSpan bool
		if len(anchor.Cells) > 0 {
			vhSpans = append(vhSpans, pdf.VHPageSpan{
				Page: it.pg, CellStart: 0, CellEnd: len(anchor.Cells),
				Scale: anchor.Scale, CropOffX: anchor.CropOffX, CropOffY: anchor.CropOffY,
			})
		}

		// Python nomerge_lout_no: tables whose box is followed by a
		// caption/title/reference should not be merged cross-page.
		if anchor.NoMerge {
			result = append(result, anchor)
			continue
		}

		previous := it
		previousGridStart := 0
		for _, jt := range items {
			if jt.pg > previous.pg+1 {
				break
			}
			if merged[jt.idx] || jt.pg <= previous.pg {
				continue
			}
			left, right := tables[previous.idx], tables[jt.idx]
			if left.NoMerge || right.NoMerge {
				continue
			}
			var repeated, splitAt, splitRows int
			if hasTableRegion(left) && hasTableRegion(right) {
				// Only the regions bordering the page break may connect.
				boundary := "intervening table"
				switch {
				case last[previous.pg] != previous.idx || first[jt.pg] != jt.idx:
				case !tablesTouchPageBreak(previous.region, jt.region, pageHeights):
					boundary = "away from page break"
				default:
					boundary = interveningTableBoundary(boxesByPage[previous.pg], previous.region, jt.region)
					if boundary == "" {
						boundary = interveningTableBoundary(boxesByPage[jt.pg], previous.region, jt.region)
					}
				}
				if boundary == "" {
					repeated, splitAt, splitRows, boundary = tableContinuation(left, right, anchor,
						previous.region, jt.region, hasContinuationCaption(boxesByPage[jt.pg], jt.region))
				}
				if boundary != "" {
					logTableBoundary(previous.region, jt.region, boundary, 0)
					continue
				}
				logTableBoundary(previous.region, jt.region, "continued", splitRows)
			} else {
				if !legacyTableProximity(jt.region, previous.region, medianHeights, pageHeights) {
					continue
				}
				ah, aok := tableHeaderOf(&anchor)
				bh, bok := tableHeaderOf(&right)
				if !canMergeTableHeader(ah, aok, bh, bok) {
					continue
				}
				if aok && bok && bh.hasText && ah.text == bh.text {
					repeated = bh.rows
				}
			}
			cells, grid := dropTableHeaderRows(right, repeated)
			gridStart := repeated
			splitAt -= previousGridStart
			if len(anchor.Grid) > 0 && splitRows > 0 && splitRows < len(grid) && splitAt >= 0 &&
				splitAt < len(grids[len(grids)-1]) && len(grids[len(grids)-1][splitAt]) == len(grid[0]) {
				lastGrid := slices.Clone(grids[len(grids)-1])
				lastGrid[splitAt] = appendRowFragments(lastGrid[splitAt], grid[:splitRows])
				grids[len(grids)-1] = lastGrid
				grid = grid[splitRows:]
				gridStart += splitRows
			}
			if len(grid) > 0 {
				grids = append(grids, grid)
			}
			contStart := len(anchor.Cells)
			anchor.Cells = append(anchor.Cells, cells...)
			if len(cells) > 0 {
				vhSpans = append(vhSpans, pdf.VHPageSpan{
					Page: jt.pg, CellStart: contStart, CellEnd: len(anchor.Cells),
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
			previous = jt
			previousGridStart = gridStart
			if len(grid) == 0 {
				previousGridStart = len(right.Grid)
			}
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
		if len(anchor.Grid) > 0 && len(grids) > 1 {
			allGrids := grids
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
				}
			}
			// Re-run the post-GroupCells cleanup that processOneTable would
			// otherwise have applied per-page: stackGrids rebuilds the grid
			// from raw (un-cleaned) per-page cells, so the empty / orphan
			// cleanup done inside ConstructTable never runs on the merged
			// grid. Without it, an extra "table row" detected next to a
			// "table projected row header" on a cross-page continuation
			// page (e.g. 13_crosspage_table.pdf page 2 y0=885) leaks into
			// the merged grid as a row of empty cells, inflating
			// item.Grid and breaking gridSim against Python's box.R
			// grouping which never produces such a row. See
			// table_construct.go dropAllEmptyRows for the matching
			// per-page fix.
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
			nc.Y0 += dy
			nc.Y1 += dy
			nr[j] = nc
		}
		out[i] = nr
	}
	return out
}

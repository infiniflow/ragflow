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
	"strings"

	pdf "ragflow/internal/deepdoc/parser/pdf/type"
	"ragflow/internal/entity"
	"ragflow/internal/parser/tableutil"
)

// The planner indexes existing TableCells by owner. It is temporary; the
// resulting TableData is the only persistent representation of ownership.
type plannedCell struct {
	row, col  int
	cell      entity.TableCell
	fromRight bool
}

type logicalPlan struct {
	slots [][]*plannedCell
}

// ownerGeometry retains source rectangles at logical owner positions. The
// TableData remains authoritative for ownership and coverage.
type ownerGeometry map[[2]int]pdf.TSRCell

func hasOwnerBounds(cell pdf.TSRCell) bool {
	return cell.X1 > cell.X0 && cell.Y1 > cell.Y0
}

func copyOwnerBounds(dst *pdf.TSRCell, source pdf.TSRCell) {
	dst.X0, dst.X1 = source.X0, source.X1
	dst.Y0, dst.Y1 = source.Y0, source.Y1
	dst.Label, dst.Score = source.Label, source.Score
}

func (g ownerGeometry) remove(axis, index int) {
	if len(g) == 0 {
		return
	}
	rebased := make(ownerGeometry, len(g))
	for pos, cell := range g {
		if pos[axis] == index {
			continue
		}
		if pos[axis] > index {
			pos[axis]--
		}
		rebased[pos] = cell
	}
	clear(g)
	maps.Copy(g, rebased)
}

func (g ownerGeometry) rebaseRows(mapping []int) {
	if len(g) == 0 {
		return
	}
	rebased := make(ownerGeometry, len(g))
	for pos, cell := range g {
		if mapping[pos[0]] >= 0 {
			pos[0] = mapping[pos[0]]
			rebased[pos] = cell
		}
	}
	clear(g)
	maps.Copy(g, rebased)
}

// Apply source rectangles after the original physical Grid cleanup. Only
// positions with retained geometry need to change; text is still projected
// by ConstructTable from the authoritative TableData.
func applyOwnerGeometry(rows [][]pdf.TSRCell, geometry ownerGeometry) [][]pdf.TSRCell {
	if len(geometry) == 0 {
		return rows
	}
	out := append([][]pdf.TSRCell(nil), rows...)
	for pos, source := range geometry {
		r, c := pos[0], pos[1]
		row := make([]pdf.TSRCell, max(len(out[r]), c+1))
		copy(row, out[r])
		copyOwnerBounds(&row[c], source)
		out[r] = row
	}
	return out
}

func (p logicalPlan) put(owner *plannedCell) {
	for r := owner.row; r < owner.row+owner.cell.RowSpan; r++ {
		for c := owner.col; c < owner.col+owner.cell.ColSpan; c++ {
			p.slots[r][c] = owner
		}
	}
}

func (p logicalPlan) overlaps(owner *plannedCell) map[*plannedCell]bool {
	found := make(map[*plannedCell]bool)
	for r := owner.row; r < owner.row+owner.cell.RowSpan; r++ {
		for c := owner.col; c < owner.col+owner.cell.ColSpan; c++ {
			if existing := p.slots[r][c]; existing != nil {
				found[existing] = true
			}
		}
	}
	return found
}

// continuationColumns is a temporary correspondence of already confirmed
// horizontal owners. A single visible fragment may inherit a missing span
// from the other page; two distinct populated source columns cannot.
type continuationColumns struct {
	owner, width []int
}

func matchContinuationColumns(target []entity.TableCell, fragments [][]entity.TableCell) (continuationColumns, bool) {
	n := len(target)
	columns := continuationColumns{owner: make([]int, n), width: make([]int, n)}
	for c := range columns.owner {
		columns.owner[c], columns.width[c] = c, 1
	}
	for _, row := range append([][]entity.TableCell{target}, fragments...) {
		if len(row) != n {
			return columns, false
		}
		for c, cell := range row {
			if cell.Covered || cell.ColSpan <= 1 {
				continue
			}
			if c+cell.ColSpan > n || columns.owner[c] != c ||
				(columns.width[c] > 1 && columns.width[c] != cell.ColSpan) {
				return columns, false
			}
			for k := c; k < c+cell.ColSpan; k++ {
				if (columns.owner[k] != k && columns.owner[k] != c) || (k != c && columns.width[k] > 1) {
					return columns, false
				}
			}
			columns.width[c] = cell.ColSpan
			for k := c; k < c+cell.ColSpan; k++ {
				columns.owner[k] = c
			}
		}
	}
	compatible := func(rows [][]entity.TableCell) bool {
		source := make(map[int]int)
		for _, row := range rows {
			for c, cell := range row {
				if cell.Covered || (cell.Text == "" && cell.ColSpan <= 1 && cell.RowSpan <= 1) {
					continue
				}
				origin := columns.owner[c]
				if cell.RowSpan > 1 && (origin != c || columns.width[origin] != max(1, cell.ColSpan)) {
					return false
				}
				if existing, ok := source[origin]; ok && existing != c {
					return false
				}
				source[origin] = c
			}
		}
		return true
	}
	return columns, compatible([][]entity.TableCell{target}) && compatible(fragments)
}

// alignEvidence exposes the same owner columns to the semantic checks. The
// original page TableData stays intact until the whole merge plan succeeds.
func (columns continuationColumns) alignEvidence(rows [][]entity.TableCell) [][]entity.TableCell {
	out := make([][]entity.TableCell, len(rows))
	for r, row := range rows {
		out[r] = make([]entity.TableCell, len(columns.owner))
		for c, cell := range row {
			if c >= len(columns.owner) || cell.Covered || cell.Text == "" {
				continue
			}
			origin := columns.owner[c]
			if out[r][origin].Text != "" {
				return nil
			}
			out[r][origin] = cell
		}
	}
	return out
}

func (columns continuationColumns) alignHeaders(headers []string) []string {
	out := make([]string, len(columns.owner))
	for c, header := range headers {
		if c >= len(columns.owner) || header == "" {
			continue
		}
		origin := columns.owner[c]
		if out[origin] == "" || isRecordIDHeader(header) || (isAmountHeader(header) && !isRecordIDHeader(out[origin])) {
			out[origin] = header
		}
	}
	return out
}

// mergeLogicalTables plans all ownership changes before consuming rows.
// With count=0 it simply appends the already matched table's rows.
func mergeLogicalTables(left, right *entity.TableData, leftGeometry, rightGeometry ownerGeometry, target, count int, columns continuationColumns, targetPhysical []pdf.TSRCell) (*entity.TableData, ownerGeometry, bool) {
	if left == nil {
		return right, rightGeometry, count == 0
	}
	if right == nil {
		return left, leftGeometry, count == 0
	}
	if count < 0 || count > len(right.Grid) || (count > 0 && (target < 0 || target >= len(left.Grid))) {
		return nil, nil, false
	}
	// The candidate has already matched its source-page logical columns.
	// Accumulated padding is used only to store and render unrelated rows.
	width := 0
	for _, td := range []*entity.TableData{left, right} {
		for _, row := range td.Grid {
			width = max(width, len(row))
		}
	}
	plan := logicalPlan{slots: make([][]*plannedCell, len(left.Grid)+len(right.Grid)-count)}
	geometry := make(ownerGeometry, len(leftGeometry)+len(rightGeometry))
	for r := range plan.slots {
		plan.slots[r] = make([]*plannedCell, width)
	}
	// Empty non-spanning slots are placeholders; empty span origins still
	// own their structure and participate in collision checks.
	for r, row := range left.Grid {
		for c, cell := range row {
			source := [2]int{r, c}
			if cell.Covered {
				continue
			}
			cell.RowSpan, cell.ColSpan = max(1, cell.RowSpan), max(1, cell.ColSpan)
			if cell.Text == "" && cell.RowSpan == 1 && cell.ColSpan == 1 {
				continue
			}
			if count > 0 && r == target && c < len(columns.owner) {
				c = columns.owner[c]
				cell.ColSpan = columns.width[c]
			}
			owner := &plannedCell{row: r, col: c, cell: cell}
			if len(plan.overlaps(owner)) != 0 {
				return nil, nil, false
			}
			plan.put(owner)
			if bounds, ok := leftGeometry[source]; ok {
				geometry[[2]int{r, c}] = bounds
			} else if count > 0 && r == target && c != source[1] && source[1] < len(targetPhysical) && hasOwnerBounds(targetPhysical[source[1]]) {
				// The other page may supply a missing span. If its owner
				// moves an existing destination field, keep that field's
				// original rectangle in the same page coordinate space.
				geometry[[2]int{r, c}] = targetPhysical[source[1]]
			}
		}
	}
	mapRow := func(row int) int {
		if row < count {
			return target
		}
		return len(left.Grid) + row - count
	}
	for r, row := range right.Grid {
		for c, cell := range row {
			source := [2]int{r, c}
			if cell.Covered {
				continue
			}
			cell.RowSpan, cell.ColSpan = max(1, cell.RowSpan), max(1, cell.ColSpan)
			if cell.Text == "" && cell.RowSpan == 1 && cell.ColSpan == 1 {
				continue
			}
			last := r + cell.RowSpan - 1
			if r < count && last >= count && target != len(left.Grid)-1 {
				// A gap between mapped rows would cover unrelated records.
				return nil, nil, false
			}
			start, end := mapRow(r), mapRow(last)
			if r < count {
				c = columns.owner[c]
				cell.ColSpan = columns.width[c]
			}
			cell.RowSpan = end - start + 1
			incoming := &plannedCell{row: start, col: c, cell: cell, fromRight: true}
			overlaps := plan.overlaps(incoming)
			switch len(overlaps) {
			case 0:
				plan.put(incoming)
				// A retained source row stays in its original page. An
				// absorbed row uses the destination's page geometry.
				if r >= count {
					if bounds, ok := rightGeometry[source]; ok {
						geometry[[2]int{start, c}] = bounds
					}
				}
			case 1:
				for prior := range overlaps {
					if start != target || count == 0 || !mergeOwners(plan, prior, incoming, target) {
						return nil, nil, false
					}
				}
			default:
				// A span cannot swallow multiple independent owners.
				return nil, nil, false
			}
		}
	}
	inputs := make([][]tableutil.CellInput, len(plan.slots))
	flags := make([]bool, len(plan.slots))
	for r, row := range plan.slots {
		flags[r] = r < left.HeaderRows
		for c, owner := range row {
			if owner == nil {
				inputs[r] = append(inputs[r], tableutil.CellInput{})
			} else if owner.row == r && owner.col == c {
				inputs[r] = append(inputs[r], tableutil.CellInput{Text: owner.cell.Text, ColSpan: owner.cell.ColSpan, RowSpan: owner.cell.RowSpan})
			}
		}
	}
	caption := left.Caption
	if caption == "" {
		caption = right.Caption
	}
	return tableutil.BuildTableData(inputs, flags, caption), geometry, true
}

// Transformed owners overlap only at the continuation target. A one-column
// fragment can populate its matching span origin; independent covered columns
// remain protected. Shared values extending into other records must agree.
func mergeOwners(plan logicalPlan, prior, incoming *plannedCell, target int) bool {
	// Candidate-local horizontal fragments were aligned before planning.
	// An owner which extends to other records cannot widen its original
	// columns merely because the differing extra slot happens to be empty.
	if prior.col != incoming.col || prior.cell.ColSpan != incoming.cell.ColSpan {
		return false
	}
	priorShared := prior.row < target || prior.row+prior.cell.RowSpan-1 > target
	incomingShared := incoming.row+incoming.cell.RowSpan-1 > target
	if priorShared || incomingShared {
		// Two different owners from the source page may not be collapsed into a
		// value that would be inherited by a later independent record.
		if prior.fromRight || (prior.row < target && !incomingShared && incoming.cell.RowSpan == 1) ||
			(prior.cell.Text != "" && incoming.cell.Text != "" && prior.cell.Text != incoming.cell.Text) {
			return false
		}
		if prior.cell.Text == "" {
			prior.cell.Text = incoming.cell.Text
		}
	} else {
		prior.cell.Text = strings.TrimSpace(prior.cell.Text + " " + incoming.cell.Text)
	}
	prior.cell.RowSpan = max(prior.row+prior.cell.RowSpan, incoming.row+incoming.cell.RowSpan) - prior.row
	prior.fromRight = true
	for existing := range plan.overlaps(prior) {
		if existing != prior {
			return false
		}
	}
	plan.put(prior)
	return true
}

// dropEmptyLogicalRows removes only structurally empty rows, retaining every
// row owned by a span and every accepted continuation target. Covered
// pointers and protected targets follow the resulting row indices.
func dropEmptyLogicalRows(rows [][]pdf.TSRCell, td *entity.TableData, protectedRows map[int]bool, geometry ownerGeometry) ([][]pdf.TSRCell, *entity.TableData) {
	if len(rows) != len(td.Grid) {
		return rows, td
	}
	mapping := make([]int, len(td.Grid))
	rebased := make(map[int]bool, len(protectedRows))
	out := *td
	out.Grid = nil
	out.HeaderRows = 0
	physical := make([][]pdf.TSRCell, 0, len(rows))
	for r, row := range td.Grid {
		keep := protectedRows[r]
		for _, cell := range row {
			keep = keep || cell.Covered || cell.Text != "" || cell.ColSpan > 1 || cell.RowSpan > 1
		}
		mapping[r] = -1
		if keep {
			mapping[r] = len(out.Grid)
			out.Grid = append(out.Grid, append([]entity.TableCell(nil), row...))
			physical = append(physical, rows[r])
			if protectedRows[r] {
				rebased[mapping[r]] = true
			}
			if r < td.HeaderRows {
				out.HeaderRows++
			}
		}
	}
	geometry.rebaseRows(mapping)
	for _, row := range out.Grid {
		for c, cell := range row {
			if cell.Covered {
				row[c].OriginRow = mapping[cell.OriginRow]
			}
		}
	}
	clear(protectedRows)
	for r := range rebased {
		protectedRows[r] = true
	}
	if out.HeaderRows == 0 && len(out.Grid) > 0 {
		out.HeaderRows = 1
	}
	return physical, &out
}

// cleanupUnownedOrphans reuses the ordinary cleanup for every row and column
// that does not remove an accepted continuation target or alter a structured
// owner. Covered indices and the protected target rows follow each removal.
func cleanupUnownedOrphans(rows [][]pdf.TSRCell, td *entity.TableData, protectedRows map[int]bool, geometry ownerGeometry) [][]pdf.TSRCell {
	if len(rows) != len(td.Grid) || len(rows) == 0 {
		return rows
	}
	for r, row := range rows {
		if len(row) != len(td.Grid[r]) {
			return rows
		}
	}
	physical := make([][]pdf.TSRCell, len(rows))
	for r, row := range rows {
		physical[r] = append([]pdf.TSRCell(nil), row...)
	}
	rows = physical

	structural := func(c entity.TableCell) bool { return c.Covered || c.RowSpan > 1 || c.ColSpan > 1 }
	allowColumn := func(src, dst int) bool {
		for r, row := range td.Grid {
			if src >= len(row) || dst >= len(row) || structural(row[src]) {
				return false
			}
			if row[src].Text != "" && (protectedRows[r] || structural(row[dst])) {
				return false
			}
		}
		return true
	}
	mergeColumns := func(src, dst int) {
		for r, row := range td.Grid {
			if !structural(row[dst]) && row[src].Text != "" {
				row[dst].Text = strings.TrimSpace(rows[r][dst].Text)
			}
			row = append(row[:src], row[src+1:]...)
			for c, cell := range row {
				if cell.Covered && cell.OriginCol > src {
					row[c].OriginCol--
				}
			}
			td.Grid[r] = row
		}
		geometry.remove(1, src)
	}
	allowRow := func(src, dst, col int) bool {
		if protectedRows[src] || protectedRows[dst] {
			return false
		}
		for _, cell := range td.Grid[src] {
			if structural(cell) {
				return false
			}
		}
		return !structural(td.Grid[dst][col])
	}
	mergeRows := func(src, dst, col int) {
		td.Grid[dst][col].Text = strings.TrimSpace(rows[dst][col].Text)
		td.Grid = append(td.Grid[:src], td.Grid[src+1:]...)
		if src < td.HeaderRows {
			td.HeaderRows = max(1, td.HeaderRows-1)
		}
		for _, row := range td.Grid {
			for c, cell := range row {
				if cell.Covered && cell.OriginRow > src {
					row[c].OriginRow--
				}
			}
		}
		// The removed row was unprotected. Shift the later targets down
		// alongside the row indices in the physical and logical grids.
		for r := src; r < len(td.Grid); r++ {
			if protectedRows[r+1] {
				protectedRows[r] = true
			} else {
				delete(protectedRows, r)
			}
		}
		delete(protectedRows, len(td.Grid))
		geometry.remove(0, src)
	}

	// PR1 cleans once after joining pages and again at render time. The
	// canonical renderer already has the finalized structure, so apply both
	// ordinary cleanup passes here with the same local ownership guards.
	for range 2 {
		rows = cleanupOrphanColumns(rows, allowColumn, mergeColumns)
		rows = cleanupOrphanRows(rows, allowRow, mergeRows)
	}
	return rows
}

// syncContinuationRow projects the accepted logical owner content onto the
// old physical compatibility grid without using physical slots for semantics.
func syncContinuationRow(grid [][]pdf.TSRCell, tail int, row []entity.TableCell, item pdf.TableItem, region pdf.Position) [][]pdf.TSRCell {
	projected := make([]pdf.TSRCell, len(grid[tail]))
	for c, cell := range row {
		if c < len(projected) && !cell.Covered {
			projected[c].Text = cell.Text
		}
	}
	out := appendRowFragments(grid, tail, [][]pdf.TSRCell{projected}, item, region)
	for c := range out[tail] {
		if c < len(row) {
			out[tail][c].Text = row[c].Text
		}
	}
	return out
}

// A successful plan can update an owner above the target through its rowspan.
// Project the altered owners using their original page coordinates.
func syncContinuationOwners(grids [][][]pdf.TSRCell, gridPages []int, tables []pdf.TableItem, before, after *entity.TableData, target int) {
	r := 0
	for i, grid := range grids {
		item := tables[gridPages[i]]
		region := tableRegionPositions(item)[0]
		for local := range grid {
			if r == target {
				grids[i] = syncContinuationRow(grids[i], local, after.Grid[r], item, region)
			} else {
				var changes []int
				width := len(grid[local])
				for c, beforeCell := range before.Grid[r] {
					afterCell := after.Grid[r][c]
					if !beforeCell.Covered && beforeCell != afterCell {
						changes = append(changes, c)
						width = max(width, c+1)
					}
				}
				if len(changes) > 0 {
					// A short source row can still own a detected span in an
					// empty logical slot. Restore only the affected row's slots.
					if width > len(grids[i][local]) {
						grids[i] = append([][]pdf.TSRCell(nil), grids[i]...)
						grids[i][local] = padGridCols(grids[i][local:local+1], width)[0]
					}
					projected := make([]pdf.TSRCell, width)
					for _, c := range changes {
						projected[c].Text = after.Grid[r][c].Text
					}
					grids[i] = appendRowFragments(grids[i], local, [][]pdf.TSRCell{projected}, item, region)
					for _, c := range changes {
						grids[i][local][c].Text = after.Grid[r][c].Text
					}
				}
			}
			r++
		}
	}
}

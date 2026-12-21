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

package pdf

import (
	"cmp"
	"image"
	"maps"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	tbl "ragflow/internal/deepdoc/parser/pdf/table"
	pdf "ragflow/internal/deepdoc/parser/pdf/type"
	"ragflow/internal/deepdoc/parser/pdf/util"
)

type pageTableCrop struct {
	pdf.TableItem
	match           tbl.TableMatch
	byBox           map[int]cropCell
	spans           map[cropCell]image.Rectangle
	annotationCells []pdf.TSRCell
}

type cropCell struct{ row, col int }

// Resolve the grouping pass's cell pointers against the final grid. A
// builder that removed or replaced a populated cell cannot prove ownership.
func locateCropBoxes(grid [][]pdf.TSRCell, source []int, assigned []*pdf.TSRCell) map[int]cropCell {
	if len(source) == 0 || len(assigned) != len(source) {
		return nil
	}
	positions := make(map[*pdf.TSRCell]cropCell, len(source))
	for r, row := range grid {
		for c := range row {
			if strings.TrimSpace(row[c].Text) != "" {
				positions[&row[c]] = cropCell{r, c}
			}
		}
	}
	byBox := make(map[int]cropCell, len(source))
	for i, idx := range source {
		pos, ok := positions[assigned[i]]
		if _, duplicate := byBox[idx]; duplicate || !ok {
			return nil
		}
		byBox[idx] = pos
	}
	return byBox
}

// A crop whose first TSR line cuts off leading text is incomplete even
// when its remaining boxes were all assigned to cells.
func (crop pageTableCrop) usable(boxes []pdf.TextBox) bool {
	if len(crop.Grid) == 0 || len(crop.Cells) == 0 || len(crop.byBox) == 0 {
		return false
	}
	top := firstTableCellTop(crop.Cells)
	for _, idx := range crop.match.BoxIdx {
		box := boxes[idx]
		if box.Bottom*crop.Scale-crop.CropOffY < top && strings.TrimSpace(box.Text) != "" {
			return false
		}
	}
	return true
}

// Compare a candidate with the original both before and after rendering.
// A standalone lower table may extend beyond the original crop. Check its
// entire grid for usability and compare only the shared sources.
func (part pageTableCrop) preservesFields(parent pageTableCrop, boxes []pdf.TextBox) bool {
	if !part.usable(boxes) {
		return false
	}
	if len(parent.Grid) == 0 {
		return true
	}
	if !containsTableBoxIndices(parent.match.BoxIdx, part.match.BoxIdx) {
		part.match.BoxIdx = slices.DeleteFunc(slices.Clone(part.match.BoxIdx), func(idx int) bool {
			_, shared := slices.BinarySearch(parent.match.BoxIdx, idx)
			return !shared
		})
	}
	if !part.sameFields(parent, parent) {
		return false
	}
	before, after := parent.rendered(), part.rendered()
	return after.sameFields(before, before) && after.sameCoverage(before)
}

// Keep the original grid untouched for annotation and page merging.
func (crop pageTableCrop) rendered() pageTableCrop {
	positions := tbl.RenderedCellPositions(crop.Grid)
	byBox := make(map[int]cropCell, len(crop.byBox))
	for idx, pos := range crop.byBox {
		out, ok := positions[[2]int{pos.row, pos.col}]
		if !ok {
			crop.byBox = nil
			return crop
		}
		cell := cropCell{out.Min.Y, out.Min.X}
		byBox[idx] = cell
		if out.Dx() > 1 || out.Dy() > 1 {
			if crop.spans == nil {
				crop.spans = make(map[cropCell]image.Rectangle)
			}
			crop.spans[cell] = out
		}
	}
	crop.byBox = byBox
	return crop
}

// A span can lose its association with a field even when all occupied
// origins stay put. Compare coverage on retained axes, ignoring empty
// columns and rows removed by cleanup or by the split itself.
func (crop pageTableCrop) sameCoverage(parent pageTableCrop) bool {
	if len(crop.spans) == 0 && len(parent.spans) == 0 {
		return true
	}
	for idx, cell := range crop.byBox {
		old, shared := parent.byBox[idx]
		if !shared {
			continue
		}
		a, b := parent.spans[old], crop.spans[cell]
		if a.Empty() && b.Empty() {
			continue
		}
		for other, field := range crop.byBox {
			prev, ok := parent.byBox[other]
			if !ok {
				continue
			}
			if (a.Dx() > 1 || b.Dx() > 1) &&
				coveredBy(prev.col, old.col, a.Dx()) != coveredBy(field.col, cell.col, b.Dx()) {
				return false
			}
			if (a.Dy() > 1 || b.Dy() > 1) &&
				coveredBy(prev.row, old.row, a.Dy()) != coveredBy(field.row, cell.row, b.Dy()) {
				return false
			}
		}
	}
	return true
}

func coveredBy(index, start, span int) bool {
	return index >= start && index < start+max(1, span)
}

func (crop pageTableCrop) sameFields(rowSource, colSource pageTableCrop) bool {
	rows, cols := make(map[int]int), make(map[int]int)
	for _, idx := range crop.match.BoxIdx {
		oldRow, hadRow := rowSource.byBox[idx]
		oldCol, hadCol := colSource.byBox[idx]
		after, has := crop.byBox[idx]
		if hadRow != has {
			return false
		}
		if !has {
			if hadCol {
				return false
			}
			continue
		}
		if row, seen := rows[oldRow.row]; seen && row != after.row {
			return false
		}
		rows[oldRow.row] = after.row
		if !hadCol {
			if _, shared := slices.BinarySearch(colSource.match.BoxIdx, idx); shared {
				return false
			}
			continue
		}
		if col, seen := cols[oldCol.col]; seen && col != after.col {
			return false
		}
		cols[oldCol.col] = after.col
	}
	return len(cols) > 0 && keepsAxisOrder(rows) && keepsAxisOrder(cols)
}

func keepsAxisOrder(axis map[int]int) bool {
	last := -1
	for _, before := range slices.Sorted(maps.Keys(axis)) {
		if axis[before] <= last {
			return false
		}
		last = axis[before]
	}
	return true
}

// Resolve nested detections before annotation. Only a verified partition
// can replace a usable parent. Each source may appear in at most one crop.
func selectPageTableCrops(crops []pageTableCrop, boxes []pdf.TextBox, page image.Image, tb pdf.TableBuilder) []pageTableCrop {
	if len(crops) < 2 {
		return crops
	}
	order := make([]int, len(crops))
	for i := range order {
		order[i] = i
	}
	// Resolve inner covers first so an outer crop sees only surviving
	// descendants. Keep DLA order in the result.
	slices.SortStableFunc(order, func(i, j int) int {
		a, b := util.Area(&crops[i].match.Region), util.Area(&crops[j].match.Region)
		return cmp.Compare(a, b)
	})
	dropped := make([]bool, len(crops))
	deferred := make([]bool, len(crops))
	var partitions [][]int
	for _, i := range order {
		parent := crops[i]
		if dropped[i] || len(parent.match.BoxIdx) == 0 {
			continue
		}
		var children []int
		for _, j := range order {
			child := crops[j]
			if j == i || dropped[j] || len(child.match.BoxIdx) == 0 ||
				!isNestedPageTableCrop(parent.match.Region, child.match.Region) ||
				!tableBoxesOverlap(parent.match.BoxIdx, child.match.BoxIdx) {
				continue
			}
			children = append(children, j)
		}
		if len(children) == 0 {
			continue
		}
		// Redundant side detections are not proof of a split. Only
		// vertically separate children may replace the encompassing crop.
		if pageTableChildrenCover(parent, crops, children, boxes) &&
			verifyTableChildren(parent, crops, children, boxes, page, tb) {
			if len(children) > 1 {
				partitions = append(partitions, children)
			}
			dropped[i] = true
			continue
		}
		if !parent.usable(boxes) {
			continue
		}
		// The children all share sources with this parent. If splitting
		// failed, keep the parent once. Sources outside it stay on the page.
		for _, j := range children {
			dropped[j] = true
			deferred[j] = true
		}
	}
	return uniqueTableCrops(crops, boxes, order, dropped, deferred, partitions)
}

// Equal or crossing detections have no nesting order. A usable grid
// takes priority over a failed detection, then prefer more source boxes.
// Claim a crop as a whole so its grid and annotations stay consistent.
func uniqueTableCrops(crops []pageTableCrop, boxes []pdf.TextBox, order []int, dropped, deferred []bool, partitions [][]int) []pageTableCrop {
	coverage := make([]int, len(crops))
	for i, crop := range crops {
		if (!dropped[i] || deferred[i]) && crop.usable(boxes) {
			coverage[i] = len(crop.match.BoxIdx)
		}
	}
	slices.SortStableFunc(order, func(i, j int) int {
		if coverage[i] == 0 && coverage[j] == 0 {
			return cmp.Compare(min(1, len(crops[j].Cells)), min(1, len(crops[i].Cells)))
		}
		return cmp.Compare(coverage[j], coverage[i])
	})
	claimed := make([]bool, len(boxes))
	claim := func(indices []int) bool {
		if slices.ContainsFunc(indices, func(idx int) bool { return claimed[idx] }) {
			return false
		}
		for _, idx := range indices {
			claimed[idx] = true
		}
		return true
	}
	// Reserve all sources of a verified partition in one operation.
	// A larger crossing crop must not displace just one of its panels.
	reserved := make([]bool, len(crops))
	for _, group := range partitions {
		if slices.ContainsFunc(group, func(i int) bool { return dropped[i] }) {
			continue
		}
		var indices []int
		for _, i := range group {
			if !reserved[i] {
				indices = append(indices, crops[i].match.BoxIdx...)
			}
		}
		accepted := claim(indices)
		for _, i := range group {
			if !reserved[i] {
				reserved[i] = accepted
				dropped[i] = !accepted
			}
		}
	}
	pick := func(usable, restoring bool) {
		for _, i := range order {
			if !reserved[i] && (coverage[i] > 0) == usable && deferred[i] == restoring &&
				(restoring || !dropped[i]) {
				dropped[i] = !claim(crops[i].match.BoxIdx)
			}
		}
	}
	// First resolve recognized grids. A failed detection must not claim a
	// deferred child's sources before that usable child can be restored.
	pick(true, false)
	pick(true, true)
	pick(false, false)
	pick(false, true)
	out := make([]pageTableCrop, 0, len(crops))
	for i, crop := range crops {
		if !dropped[i] {
			out = append(out, crop)
		}
	}
	return out
}

func isNestedPageTableCrop(parent, child pdf.DLARegion) bool {
	parentArea, childArea := util.Area(&parent), util.Area(&child)
	parentWidth, childWidth := parent.X1-parent.X0, child.X1-child.X0
	return childArea > 0 && childArea < parentArea &&
		childWidth >= 0.55*parentWidth &&
		util.OverlapInter(&parent, &child) >= 0.85*childArea
}

// Box indices are kept in source order throughout matching and splitting.
func tableBoxesOverlap(a, b []int) bool {
	for len(a) > 0 && len(b) > 0 {
		switch {
		case a[0] < b[0]:
			a = a[1:]
		case a[0] > b[0]:
			b = b[1:]
		default:
			return true
		}
	}
	return false
}

// Box indices are kept in source order throughout matching and splitting.
func containsTableBoxIndices(parent, child []int) bool {
	i := 0
	for _, idx := range child {
		for i < len(parent) && parent[i] < idx {
			i++
		}
		if i == len(parent) || parent[i] != idx {
			return false
		}
		i++
	}
	return true
}

func pageTableChildrenCover(parent pageTableCrop, crops []pageTableCrop, children []int, boxes []pdf.TextBox) bool {
	slices.SortStableFunc(children, func(i, j int) int {
		a, b := crops[i].match.Region.Y0, crops[j].match.Region.Y0
		return cmp.Compare(a, b)
	})
	covered := make(map[int]bool, len(parent.match.BoxIdx))
	for k, idx := range children {
		child := crops[idx]
		if k > 0 && child.match.Region.Y0 < crops[children[k-1]].match.Region.Y1 {
			return false
		}
		if !child.usable(boxes) {
			return false
		}
		for _, box := range child.match.BoxIdx {
			if covered[box] {
				return false
			}
			covered[box] = true
		}
	}
	for _, idx := range parent.match.BoxIdx {
		if covered[idx] {
			continue
		}
		box := boxes[idx]
		if box.LayoutType != pdf.LayoutTypeTitle && box.LayoutType != pdf.DLALabelTableCaption {
			return false
		}
		// A heading between source tables belongs to the page, not either
		// crop. Do not drop any unassigned box inside a child region.
		if parent.Scale <= 0 {
			return false
		}
		inGap := false
		for k := 1; k < len(children); k++ {
			if box.Top*parent.Scale >= crops[children[k-1]].match.Region.Y1 &&
				box.Bottom*parent.Scale <= crops[children[k]].match.Region.Y0 {
				inGap = true
				break
			}
		}
		if !inGap {
			return false
		}
	}
	return true
}

func onlyLeadingExtras(parent, child pageTableCrop, boxes []pdf.TextBox) bool {
	for _, idx := range child.match.BoxIdx {
		if _, ok := slices.BinarySearch(parent.match.BoxIdx, idx); !ok && (boxes[idx].Top+boxes[idx].Bottom)/2 >= parent.RegionTop {
			return false
		}
	}
	return true
}

// A broad detection can start below the first panel's header. Neither
// keeping that detection alone nor keeping it alongside the first panel
// gives every box one owner. In this case use the disjoint panels' rows,
// and verify their shared fields against the broad detection's columns.
func verifyTableChildren(parent pageTableCrop, crops []pageTableCrop, children []int, boxes []pdf.TextBox, page image.Image, tb pdf.TableBuilder) bool {
	first := crops[children[0]]
	partial := len(children) > 1 && first.RegionTop < parent.RegionTop &&
		!containsTableBoxIndices(parent.match.BoxIdx, first.match.BoxIdx)
	if !partial {
		for _, idx := range children {
			child := crops[idx]
			if !containsTableBoxIndices(parent.match.BoxIdx, child.match.BoxIdx) || !child.preservesFields(parent, boxes) {
				return false
			}
		}
		return true
	}
	// Only reconcile a missing leading band. Extra text to the side or
	// inside the aggregate makes the alignment ambiguous.
	for _, idx := range children {
		if !onlyLeadingExtras(parent, crops[idx], boxes) {
			return false
		}
	}
	columns := tb.GroupCells(parent.Cells)
	if len(columns) == 0 || len(columns[0]) == 0 {
		return false
	}
	bands := columns[0]
	repaired := make([]pageTableCrop, 0, len(children))
	for _, idx := range children {
		child := crops[idx]
		if !child.matchesPanel(child, parent, bands, boxes) {
			aligned := alignTableColumns(parent, child, bands, boxes, page, tb)
			if !aligned.usable(boxes) || !aligned.matchesPanel(child, parent, bands, boxes) {
				return false
			}
			child = aligned
		}
		records := child.recordParent(parent, boxes, bands)
		if !child.preservesRecords(records, boxes) {
			return false
		}
		child = repairSplitRecord(records, child, bands, boxes, page, tb)
		if child.hasUnresolvedRecord(records, boxes) {
			return false
		}
		repaired = append(repaired, child)
	}
	for i, idx := range children {
		crops[idx] = repaired[i]
	}
	return true
}

// Use one record identity for a verified wrapped field throughout row
// validation and repair. Keep the detected grid and source ownership intact.
func (crop pageTableCrop) recordParent(parent pageTableCrop, boxes []pdf.TextBox, bands []pdf.TSRCell) pageTableCrop {
	lines := make(map[cropCell][]int)
	rows := make(map[int][]int)
	for idx, pos := range crop.byBox {
		if old, ok := parent.byBox[idx]; ok {
			lines[pos] = append(lines[pos], idx)
			rows[old.row] = append(rows[old.row], idx)
		}
	}
	var joined map[int]cropCell
	for pos, field := range lines {
		if len(field) < 2 {
			continue
		}
		slices.SortFunc(field, func(i, j int) int { return cmp.Compare(boxes[i].Top, boxes[j].Top) })
		first := field[0]
		origin := parent.byBox[first]
		last := parent.byBox[field[len(field)-1]]
		if origin.row >= last.row || !slices.ContainsFunc(rows[origin.row], func(idx int) bool {
			other := crop.byBox[idx]
			return other.row == pos.row && other.col != pos.col && parent.byBox[idx].col != origin.col &&
				boxes[idx].Top < boxes[first].Bottom && boxes[first].Top < boxes[idx].Bottom
		}) {
			continue
		}
		if !crop.wrappedField(parent, field, rows, boxes, bands) {
			continue
		}
		if joined == nil {
			joined = maps.Clone(parent.byBox)
		}
		for _, idx := range field[1:] {
			joined[idx] = origin
		}
	}
	if joined != nil {
		parent.byBox = joined
	}
	return parent
}

func (crop pageTableCrop) wrappedField(parent pageTableCrop, field []int, rows map[int][]int, boxes []pdf.TextBox, bands []pdf.TSRCell) bool {
	for i, idx := range field[1:] {
		prev := field[i]
		a, b := parent.byBox[prev], parent.byBox[idx]
		if a.col != b.col || b.row < a.row || b.row > a.row+1 {
			return false
		}
		if b.row != a.row {
			// Every line of a continuation row must belong to this field.
			for _, other := range rows[b.row] {
				if crop.byBox[other] != crop.byBox[idx] {
					return false
				}
			}
		}
		if !parent.continuesField(boxes[prev], boxes[idx], bands, i > 0, a.row == b.row) {
			return false
		}
	}
	// A sequence of evenly spaced records is not evidence of wrapping.
	last := field[len(field)-1]
	center := func(i int) float64 { return (boxes[i].Top + boxes[i].Bottom) / 2 }
	gap := center(last) - center(field[len(field)-2])
	for _, next := range rows[parent.byBox[last].row+1] {
		if center(next)-center(last) <= gap {
			return false
		}
	}
	return true
}

func (crop pageTableCrop) firstPanelRows(parent pageTableCrop) map[int]int {
	first := make(map[int]int)
	for idx, pos := range crop.byBox {
		if old, ok := parent.byBox[idx]; ok {
			if row, seen := first[old.row]; !seen || pos.row < row {
				first[old.row] = pos.row
			}
		}
	}
	return first
}

// After repair, a fragment separated from its parent row must not
// share a cell with a different record.
func (crop pageTableCrop) hasUnresolvedRecord(parent pageTableCrop, boxes []pdf.TextBox) bool {
	first := crop.firstPanelRows(parent)
	// A coarse parent can assign interleaved lines of the same panel
	// row to different rows. Only disjoint text bands establish a cut.
	type fragment struct{ panel, original int }
	type extent struct{ top, bottom float64 }
	bounds := make(map[fragment]extent)
	rows := make(map[cropCell][]int)
	for idx, pos := range crop.byBox {
		old, ok := parent.byBox[idx]
		if !ok {
			continue
		}
		key := fragment{pos.row, old.row}
		b := boxes[idx]
		if prev, seen := bounds[key]; seen {
			bounds[key] = extent{min(prev.top, b.Top), max(prev.bottom, b.Bottom)}
		} else {
			bounds[key] = extent{b.Top, b.Bottom}
		}
		if !slices.Contains(rows[pos], old.row) {
			rows[pos] = append(rows[pos], old.row)
		}
	}
	for pos, origins := range rows {
		for _, row := range origins {
			if first[row] == pos.row {
				continue
			}
			a := bounds[fragment{pos.row, row}]
			for _, other := range origins {
				b := bounds[fragment{pos.row, other}]
				if row != other && (a.bottom <= b.top || b.bottom <= a.top) {
					return true
				}
			}
		}
	}
	return false
}

// Each accepted cut adds exactly one occupied row and keeps the same source
// boxes. Recompute ownership after each rebuild because later row indices
// shift. A crop cannot gain more occupied rows than it has source boxes.
func repairSplitRecord(parent, child pageTableCrop, bands []pdf.TSRCell, boxes []pdf.TextBox, page image.Image, tb pdf.TableBuilder) pageTableCrop {
	for len(child.Grid) < len(child.byBox) {
		repaired := repairOneSplitRecord(parent, child, bands, boxes, page, tb)
		if len(repaired.Grid) != len(child.Grid)+1 {
			break
		}
		child = repaired
	}
	return child
}

// Refine a panel row only when it absorbs the split-off part of one
// parent row into the next parent row. The gap must fit inside one observed
// row band; do not infer missing rows from densely spaced text or spans.
func repairOneSplitRecord(parent, child pageTableCrop, bands []pdf.TSRCell, boxes []pdf.TextBox, page image.Image, tb pdf.TableBuilder) pageTableCrop {
	first := child.firstPanelRows(parent)
	cells := child.Cells
	if len(child.annotationCells) > 0 {
		cells = child.annotationCells
	}
	for _, idx := range child.match.BoxIdx {
		old, shared := parent.byBox[idx]
		pos, assigned := child.byBox[idx]
		if !shared || !assigned || first[old.row] == pos.row {
			continue
		}
		var upper, lower []int
		cutTop, cutBottom := boxes[idx].Bottom, boxes[idx].Bottom
		valid := true
		for _, other := range child.match.BoxIdx {
			at, ok := child.byBox[other]
			if !ok || at.row != pos.row {
				continue
			}
			prev, known := parent.byBox[other]
			switch {
			case known && prev.row == old.row:
				upper = append(upper, other)
				cutTop = max(cutTop, boxes[other].Bottom)
			case known && prev.row == old.row+1 && first[prev.row] == pos.row:
				if len(lower) == 0 {
					cutBottom = boxes[other].Top
				}
				lower = append(lower, other)
				cutBottom = min(cutBottom, boxes[other].Top)
			default:
				valid = false
			}
		}
		b := boxes[idx]
		if !valid || len(lower) == 0 || b.Bottom <= b.Top || cutBottom <= cutTop ||
			(cutBottom-cutTop < (b.Bottom-b.Top)/2 && !hasNumericRecordBoundary(parent, child, boxes, upper, lower, cutTop, cutBottom)) {
			continue
		}
		for _, a := range upper {
			for _, b := range lower {
				if child.byBox[a].col == child.byBox[b].col && parent.continuesField(boxes[a], boxes[b], bands, false, false) {
					valid = false
				}
			}
		}
		if !valid {
			continue
		}
		if repaired, ok := rebuildPanelWithRowCut(parent, child, bands, boxes, page, tb, cells, pos.row, (cutTop+cutBottom)/2, lower); ok {
			return repaired
		}
	}
	return child
}

// For tightly spaced values, a clean gap by itself cannot distinguish two
// records from line wrapping. Require complete numbers in the same column
// and a distinct boundary from the parent's observed row bands in that gap.
func hasNumericRecordBoundary(parent, child pageTableCrop, boxes []pdf.TextBox, upper, lower []int, top, bottom float64) bool {
	rows := tbl.GridRowBands(parent.Cells)
	top = top*parent.Scale - parent.CropOffY
	bottom = bottom*parent.Scale - parent.CropOffY
	observed := false
	for i := 1; i < len(rows); i++ {
		if top <= rows[i-1].Y1 && rows[i-1].Y1 <= rows[i].Y0 && rows[i].Y0 <= bottom {
			observed = true
			break
		}
	}
	if !observed {
		return false
	}
	for _, a := range upper {
		for _, b := range lower {
			if child.byBox[a].col == child.byBox[b].col && parent.byBox[a].col == parent.byBox[b].col &&
				util.OverlapX(boxes[a], boxes[b]) >= 0.5 &&
				sameNumericUnit(boxes[a].Text, boxes[b].Text) {
				return true
			}
		}
	}
	return false
}

func sameNumericUnit(a, b string) bool {
	a, b = strings.TrimSpace(a), strings.TrimSpace(b)
	unit, size := utf8.DecodeRuneInString(a)
	if unicode.Is(unicode.Sc, unit) {
		if !strings.HasPrefix(b, a[:size]) {
			return false
		}
		a, b = a[size:], b[size:]
	}
	return isStandaloneNumber(a) && isStandaloneNumber(b)
}

func isStandaloneNumber(text string) bool {
	text = strings.TrimSpace(text)
	if strings.HasPrefix(text, "+") || strings.HasPrefix(text, "-") {
		text = text[1:]
	}
	whole, fraction, decimal := strings.Cut(text, ".")
	digits := func(s string) bool {
		return len(s) > 0 && strings.IndexFunc(s, func(r rune) bool { return r < '0' || r > '9' }) == -1
	}
	return digits(whole) && (!decimal || digits(fraction))
}

func rebuildPanelWithRowCut(parent, child pageTableCrop, bands []pdf.TSRCell, boxes []pdf.TextBox, page image.Image, tb pdf.TableBuilder, cells []pdf.TSRCell, row int, y float64, lower []int) (pageTableCrop, bool) {
	cut := y*child.Scale - child.CropOffY
	band := -1
	for i, cell := range cells {
		if cell.Y0 >= cut || cell.Y1 <= cut {
			continue
		}
		switch {
		case strings.HasSuffix(cell.Label, "table row"):
			if band >= 0 {
				return child, false
			}
			band = i
		case strings.Contains(cell.Label, "spanning"), strings.HasSuffix(cell.Label, "header"):
			return child, false
		}
	}
	if band < 0 {
		return child, false
	}
	refined := slices.Clone(cells)
	below := refined[band]
	refined[band].Y1, below.Y0 = cut, cut
	refined = append(refined, below)
	cropped, err := util.CropImageRegion(page, child.match.Region)
	if err != nil {
		return child, false
	}
	repaired := assembleTableCrop(cropped, boxes, child.Page, tb, child.match, child.Scale, refined)
	if len(repaired.byBox) != len(child.byBox) || repaired.HeaderRows != child.HeaderRows {
		return child, false
	}
	for idx, old := range child.byBox {
		want := old
		if old.row > row || slices.Contains(lower, idx) {
			want.row++
		}
		if got, ok := repaired.byBox[idx]; !ok || got != want {
			return child, false
		}
	}
	if !repaired.usable(boxes) || !repaired.preservesRecords(parent, boxes) ||
		!repaired.matchesPanel(repaired, parent, bands, boxes) || !repaired.rendered().sameCoverage(child.rendered()) {
		return child, false
	}
	repaired.annotationCells = refined
	repaired.Cells = child.Cells
	return repaired, true
}

// A single field can be a wrapped label in a multi-column panel. Use
// independent records to check row order, including repeated values and
// single-column panels. Overlapping edges of adjacent OCR boxes are common.
func (crop pageTableCrop) preservesRecords(parent pageTableCrop, boxes []pdf.TextBox) bool {
	type record struct {
		col, row                int
		top, bottom, minY, maxY float64
		multiple, split         bool
	}
	rows := make(map[int]record)
	sources := make(map[cropCell]bool)
	for _, idx := range crop.match.BoxIdx {
		old, shared := parent.byBox[idx]
		if !shared {
			continue
		}
		cur, ok := crop.byBox[idx]
		if !ok {
			return false
		}
		box := boxes[idx]
		sources[old] = true
		y := (box.Top + box.Bottom) / 2
		r, seen := rows[old.row]
		if !seen {
			r = record{col: old.col, row: cur.row, top: box.Top, bottom: box.Bottom, minY: y, maxY: y}
		} else {
			r.multiple = r.multiple || r.col != old.col
			r.split = r.split || r.row != cur.row
			r.top, r.bottom = max(r.top, box.Top), min(r.bottom, box.Bottom)
			r.minY, r.maxY = min(r.minY, y), max(r.maxY, y)
		}
		rows[old.row] = r
	}
	anchors := make(map[int]int)
	for row, r := range rows {
		if r.multiple && !r.split {
			anchors[r.row] = row
		}
	}
	records := make(map[int]int)
	for row, r := range rows {
		if r.split {
			// A broad grid can group several physical lines together.
			// A panel may separate those, but must keep a single line intact.
			// On a common line each box contains all vertical centers.
			if r.top <= r.minY && r.maxY <= r.bottom {
				return false
			}
			continue
		}
		// A fragment in a different column can already be on the same
		// physical line. Require mutually overlapping line centers.
		if anchor, ok := anchors[r.row]; ok && !r.multiple {
			line := rows[anchor]
			occupied := sources[cropCell{anchor, r.col}]
			if !occupied && r.top <= line.minY && line.maxY <= r.bottom &&
				line.top <= r.minY && r.maxY <= line.bottom {
				continue
			}
		}
		records[row] = r.row
	}
	return keepsAxisOrder(records)
}

// A wider row band alone cannot distinguish a wrapped description from
// another value. Require adjacent, aligned lines and a textual continuation.
func (parent pageTableCrop) continuesField(prev, next pdf.TextBox, bands []pdf.TSRCell, continuing, sameRow bool) bool {
	height := min(prev.Bottom-prev.Top, next.Bottom-next.Top)
	if height <= 0 || next.Top <= prev.Top || next.Top-prev.Bottom > height ||
		util.OverlapX(prev, next) < 0.5 {
		return false
	}
	a, b := strings.TrimSpace(prev.Text), strings.TrimSpace(next.Text)
	last, _ := utf8.DecodeLastRuneInString(a)
	first, _ := utf8.DecodeRuneInString(b)
	if strings.EqualFold(a, b) || !unicode.IsLetter(last) || !unicode.IsLetter(first) ||
		strings.IndexFunc(a, unicode.IsDigit) >= 0 || strings.IndexFunc(b, unicode.IsDigit) >= 0 {
		return false
	}
	// Only the first line needs a sentence-style start. An uppercase
	// continuation needs both detections to agree it is in the same row.
	start, _ := utf8.DecodeRuneInString(a)
	sentence := (continuing || unicode.IsUpper(start)) && unicode.IsLower(last) &&
		(unicode.IsLower(first) || sameRow && unicode.IsUpper(first))
	if !sentence && !(pdf.IsCJK(first) && pdf.IsCJK(last)) {
		return false
	}
	// Word shape alone is not evidence of a wrap. Require the preceding
	// line to reach the edge of its observed column, regardless of script.
	left := prev.X0*parent.Scale - parent.CropOffX
	right := prev.X1*parent.Scale - parent.CropOffX
	for _, band := range bands {
		if band.X0 <= left && right <= band.X1 && band.X1-right < height*parent.Scale {
			return true
		}
	}
	return false
}

// Keep the panel's row assignments, including any leading header the
// parent missed. Check the shared columns and the final visible cells.
func (crop pageTableCrop) matchesPanel(original, parent pageTableCrop, bands []pdf.TSRCell, boxes []pdf.TextBox) bool {
	if !crop.sameFields(original, parent) &&
		!(crop.sameFields(original, crop) && crop.resolvesMixedCells(parent, bands, boxes)) {
		return false
	}
	visible := crop.rendered()
	return visible.sameFields(crop, crop) && visible.sameCoverage(parent.rendered())
}

// A parent can put several lines into one cell that the panel separates
// into different rows. Only that split makes an original column ambiguous.
// Test both possible band centers, and never let two different fields of
// an original row land in the same cell, even for a multi-column text box.
func (crop pageTableCrop) resolvesMixedCells(parent pageTableCrop, bands []pdf.TSRCell, boxes []pdf.TextBox) bool {
	// Compressed column numbers cannot be used as physical band indices.
	if len(parent.Grid) == 0 || len(parent.Grid[0]) != len(bands) || len(crop.Grid[0]) != len(bands) {
		return false
	}
	type target struct {
		parentRow int
		cell      cropCell
	}
	owners := make(map[target]int)
	rows := make(map[cropCell]int)
	var moved []int
	for _, idx := range crop.match.BoxIdx {
		old, shared := parent.byBox[idx]
		pos, assigned := crop.byBox[idx]
		if !shared || !assigned {
			_, inParent := slices.BinarySearch(parent.match.BoxIdx, idx)
			if shared || inParent && assigned {
				return false
			}
			continue
		}
		key := target{old.row, pos}
		if col, ok := owners[key]; ok && col != old.col {
			return false
		}
		owners[key] = old.col
		if row, ok := rows[old]; ok && row != pos.row {
			rows[old] = -1 // The original cell contributes to multiple rows.
		} else {
			rows[old] = pos.row
		}
		if pos.col != old.col {
			moved = append(moved, idx)
		}
	}
	for _, idx := range moved {
		old, pos := parent.byBox[idx], crop.byBox[idx]
		box := boxes[idx]
		left, right := box.X0*parent.Scale-parent.CropOffX, box.X1*parent.Scale-parent.CropOffX
		if rows[old] != -1 || !containsCenter(bands[old.col], left, right) || !containsCenter(bands[pos.col], left, right) {
			return false
		}
	}
	return len(moved) > 0
}

func containsCenter(band pdf.TSRCell, left, right float64) bool {
	center := (band.X0 + band.X1) / 2
	return left <= center && center < right
}

// Return the bands whose centers fall inside the horizontal interval.
func columnsInside(bands []pdf.TSRCell, left, right float64) []pdf.TSRCell {
	var inside []pdf.TSRCell
	for _, band := range bands {
		if containsCenter(band, left, right) {
			inside = append(inside, band)
		}
	}
	return inside
}

// Subdivide coarse bands first. If the bands are only displaced, use
// the reference dividers. The candidate must pass the same checks again.
func alignTableColumns(parent, child pageTableCrop, bands []pdf.TSRCell, boxes []pdf.TextBox, page image.Image, tb pdf.TableBuilder) pageTableCrop {
	cropped, err := util.CropImageRegion(page, child.match.Region)
	if err != nil {
		return pageTableCrop{}
	}
	dx := child.CropOffX - parent.CropOffX
	var cells []pdf.TSRCell
	refined := false
	for _, cell := range child.Cells {
		if strings.HasSuffix(cell.Label, "table column") {
			inside := columnsInside(bands, cell.X0+dx, cell.X1+dx)
			if len(inside) > 1 {
				refined = true
				for _, band := range inside {
					cell.X0, cell.X1 = band.X0-dx, band.X1-dx
					cells = append(cells, cell)
				}
				continue
			}
		}
		cells = append(cells, cell)
	}
	if !refined {
		// A shifted divider may merge fields even with the right column count.
		cells = slices.DeleteFunc(cells, func(cell pdf.TSRCell) bool { return strings.HasSuffix(cell.Label, "table column") })
		for _, band := range bands {
			cells = append(cells, pdf.TSRCell{X0: band.X0 - dx, X1: band.X1 - dx,
				Y0: child.match.Region.Y0 - child.CropOffY, Y1: child.match.Region.Y1 - child.CropOffY, Label: "table column"})
		}
	}
	aligned := assembleTableCrop(cropped, boxes, child.Page, tb, child.match, child.Scale, cells)
	// Inferred dividers refine the local grid and annotations only.
	// Cross-page matching needs the independent, observed TSR bands.
	aligned.annotationCells = cells
	aligned.Cells = child.Cells
	return aligned
}

package pdf

import (
	"cmp"
	"image"
	"maps"
	"slices"
	"strings"

	tbl "ragflow/internal/deepdoc/parser/pdf/table"
	pdf "ragflow/internal/deepdoc/parser/pdf/type"
	"ragflow/internal/deepdoc/parser/pdf/util"
)

type pageTableCrop struct {
	pdf.TableItem
	match           tbl.TableMatch
	byBox           map[int]cropCell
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

// Compare only the child's share of the parent. Each populated row and
// column must map consistently and in order, even across sparse rows.
// This preserves field/header relationships while allowing renumbering.
func (crop pageTableCrop) preservesFields(parent pageTableCrop, boxes []pdf.TextBox) bool {
	if !crop.usable(boxes) || !containsTableBoxIndices(parent.match.BoxIdx, crop.match.BoxIdx) {
		return false
	}
	if len(parent.Grid) == 0 {
		return true
	}
	if !crop.sameFields(parent, parent) {
		return false
	}
	rendered := parent.rendered()
	return crop.rendered().sameFields(rendered, rendered)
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
		byBox[idx] = cropCell{out[0], out[1]}
	}
	crop.byBox = byBox
	return crop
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
		}
	}
	return uniqueTableCrops(crops, boxes, order, dropped)
}

// Equal or crossing detections have no nesting order. A usable grid
// takes priority over a failed detection, then prefer more source boxes.
// Claim a crop as a whole so its grid and annotations stay consistent.
func uniqueTableCrops(crops []pageTableCrop, boxes []pdf.TextBox, order []int, dropped []bool) []pageTableCrop {
	coverage := make([]int, len(crops))
	for i, crop := range crops {
		if !dropped[i] && crop.usable(boxes) {
			coverage[i] = len(crop.match.BoxIdx)
		}
	}
	slices.SortStableFunc(order, func(i, j int) int {
		return cmp.Compare(coverage[j], coverage[i])
	})
	claimed := make([]bool, len(boxes))
	for _, i := range order {
		if dropped[i] {
			continue
		}
		indices := crops[i].match.BoxIdx
		if slices.ContainsFunc(indices, func(idx int) bool { return claimed[idx] }) {
			dropped[i] = true
			continue
		}
		for _, idx := range indices {
			claimed[idx] = true
		}
	}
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
			if !crops[idx].preservesFields(parent, boxes) {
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
		if !child.preservesRecords(parent, boxes) {
			return false
		}
		if !child.matchesPanel(child, parent, bands, boxes) {
			aligned := alignTableColumns(parent, child, bands, boxes, page, tb)
			if !aligned.usable(boxes) || !aligned.matchesPanel(child, parent, bands, boxes) {
				return false
			}
			child = aligned
		}
		repaired = append(repaired, child)
	}
	for i, idx := range children {
		crops[idx] = repaired[i]
	}
	return true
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
	multiField := make(map[int]bool)
	for _, r := range rows {
		if r.multiple && !r.split {
			multiField[r.row] = true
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
		// A wrapped fragment may rejoin a record, but two sparse
		// rows do not justify merging each other.
		if r.multiple || !multiField[r.row] {
			records[row] = r.row
		}
	}
	return keepsAxisOrder(records)
}

// Keep the panel's row assignments, including any leading header the
// parent missed. Check the shared columns and the final visible cells.
func (crop pageTableCrop) matchesPanel(original, parent pageTableCrop, bands []pdf.TSRCell, boxes []pdf.TextBox) bool {
	if !crop.sameFields(original, parent) &&
		!(crop.sameFields(original, crop) && crop.resolvesMixedCells(parent, bands, boxes)) {
		return false
	}
	return crop.rendered().sameFields(crop, crop)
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

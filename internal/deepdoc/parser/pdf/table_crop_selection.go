package pdf

import (
	"slices"

	tbl "ragflow/internal/deepdoc/parser/pdf/table"
	pdf "ragflow/internal/deepdoc/parser/pdf/type"
	"ragflow/internal/deepdoc/parser/pdf/util"
)

type pageTableCrop struct {
	match tbl.TableMatch
	item  pdf.TableItem
}

// selectPageTableCrops resolves redundant nested detections before
// annotation. Prefer separate, verified crops when they partition every
// source box of an encompassing crop. Otherwise keep the encompassing
// crop if it already owns all of a nested candidate's text.
func selectPageTableCrops(crops []pageTableCrop, boxes []pdf.TextBox) []pageTableCrop {
	if len(crops) < 2 {
		return crops
	}
	order := make([]int, len(crops))
	for i := range order {
		order[i] = i
	}
	// Resolve the largest parent first; the final output retains DLA order.
	slices.SortStableFunc(order, func(i, j int) int {
		a, b := util.Area(&crops[i].match.Region), util.Area(&crops[j].match.Region)
		switch {
		case a > b:
			return -1
		case a < b:
			return 1
		default:
			return 0
		}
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
		if pageTableChildrenCover(parent, crops, children, boxes) {
			dropped[i] = true
			continue
		}
		if !canUseTableCrop(parent.item, parent.match, boxes) {
			continue
		}
		for _, j := range children {
			if containsTableBoxIndices(parent.match.BoxIdx, crops[j].match.BoxIdx) {
				dropped[j] = true
			}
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
		switch {
		case a < b:
			return -1
		case a > b:
			return 1
		default:
			return 0
		}
	})
	covered := make(map[int]bool, len(parent.match.BoxIdx))
	for k, idx := range children {
		child := crops[idx]
		if k > 0 && child.match.Region.Y0 < crops[children[k-1]].match.Region.Y1 {
			return false
		}
		if !canUseTableCrop(child.item, child.match, boxes) {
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
		if parent.item.Scale <= 0 {
			return false
		}
		inGap := false
		for k := 1; k < len(children); k++ {
			if box.Top*parent.item.Scale >= crops[children[k-1]].match.Region.Y1 &&
				box.Bottom*parent.item.Scale <= crops[children[k]].match.Region.Y0 {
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

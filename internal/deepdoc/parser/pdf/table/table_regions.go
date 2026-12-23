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
	"math"

	pdf "ragflow/internal/deepdoc/parser/pdf/type"
	"ragflow/internal/deepdoc/parser/pdf/util"
)

// TailTrim describes a replacement for the upper match of an overlapping pair.
type TailTrim struct {
	UpperIndex, LowerIndex int
	TrimmedUpper           TableMatch
}

// FindTailTrims proposes cuts that give each affected text box one owner.
// Keep the original matches available until both crops have been recognized.
func FindTailTrims(matches []TableMatch, boxes []pdf.TextBox, scale float64) []TailTrim {
	if len(matches) < 2 || len(boxes) == 0 {
		return nil
	}
	owners := make([]int, len(boxes))
	for _, match := range matches {
		for _, idx := range match.BoxIdx {
			owners[idx]++
		}
	}

	var candidates []TailTrim
	participation := make([]int, len(matches))
	for i, upper := range matches {
		for j, lower := range matches {
			if !isOverlappingTableTail(upper.Region, lower.Region) {
				continue
			}
			trimmed, ok := trimTableTail(upper, lower, boxes, owners, scale)
			if !ok {
				continue
			}
			candidates = append(candidates, TailTrim{UpperIndex: i, LowerIndex: j, TrimmedUpper: trimmed})
			participation[i]++
			participation[j]++
		}
	}
	trims := candidates[:0]
	for _, candidate := range candidates {
		if participation[candidate.UpperIndex] == 1 && participation[candidate.LowerIndex] == 1 {
			trims = append(trims, candidate)
		}
	}
	return trims
}

// A geometric neighbour competes for a cut only if it owns the entire
// shared tail and the cut leaves every other box with exactly one owner.
func trimTableTail(upper, lower TableMatch, boxes []pdf.TextBox, owners []int, scale float64) (TableMatch, bool) {
	trimmed := TableMatch{Region: upper.Region}
	trimmed.Region.Y1 = lower.Region.Y0
	lowerBoxes := make(map[int]bool, len(lower.BoxIdx))
	for _, idx := range lower.BoxIdx {
		if crossesTableCut(boxes[idx], trimmed.Region.Y1, scale) {
			return TableMatch{}, false
		}
		lowerBoxes[idx] = true
	}
	shared := 0
	for _, idx := range upper.BoxIdx {
		box := boxes[idx]
		if crossesTableCut(box, trimmed.Region.Y1, scale) {
			return TableMatch{}, false
		}
		if lowerBoxes[idx] {
			if owners[idx] != 2 || regionOverlapsBox(trimmed.Region, box, scale) {
				return TableMatch{}, false
			}
			shared++
			delete(lowerBoxes, idx)
		} else {
			if owners[idx] != 1 || !regionOverlapsBox(trimmed.Region, box, scale) {
				return TableMatch{}, false
			}
			trimmed.BoxIdx = append(trimmed.BoxIdx, idx)
		}
	}
	if shared == 0 || len(trimmed.BoxIdx) == 0 {
		return TableMatch{}, false
	}
	for idx := range lowerBoxes {
		if owners[idx] != 1 {
			return TableMatch{}, false
		}
	}
	return trimmed, true
}

func isOverlappingTableTail(upper, lower pdf.DLARegion) bool {
	// Bottom edges can disagree by the padding used for a TSR crop. Requiring
	// most of both widths to overlap excludes neighboring columns and insets.
	const minWidthOverlap = 0.8
	width := max(upper.X1-upper.X0, lower.X1-lower.X0)
	return width > 0 && measureHorizontalOverlapWidth(upper, lower) >= minWidthOverlap*width &&
		lower.Y0 > upper.Y0+util.TSRRegionMarginPx && lower.Y0 < upper.Y1 &&
		math.Abs(lower.Y1-upper.Y1) <= util.TSRRegionMarginPx
}

// SplitTableMatch divides an encompassing DLA match along two separate TSR
// outlines. The gap must leave room for each crop's padding without crossing
// into the other outline. Table text must have one owner and both crops must
// have text. A heading or caption entirely between the outlines stays on the page.
func SplitTableMatch(match TableMatch, item pdf.TableItem, boxes []pdf.TextBox) []TableMatch {
	if len(item.Grid) == 0 || len(match.BoxIdx) < 2 || item.Scale <= 0 {
		return nil
	}
	var outlines []pdf.TSRCell
	for _, cell := range item.Cells {
		if cell.Label == "table" {
			outlines = append(outlines, cell)
		}
	}
	if len(outlines) != 2 {
		return nil
	}
	top, bottom := outlines[0], outlines[1]
	if top.Y0 > bottom.Y0 {
		top, bottom = bottom, top
	}
	if bottom.Y0-top.Y1 < util.TSRRegionMarginPx ||
		measureHorizontalOverlapWidth(top, bottom) <= 0.5*max(top.X1-top.X0, bottom.X1-bottom.X0) {
		return nil
	}
	first, second := match.Region, match.Region
	first.Y1 = top.Y1 + item.CropOffY
	second.Y0 = bottom.Y0 + item.CropOffY
	if first.Y1 <= first.Y0 || second.Y1 <= second.Y0 {
		return nil
	}
	parts := []TableMatch{{Region: first}, {Region: second}}
	for _, idx := range match.BoxIdx {
		box := boxes[idx]
		if box.Top*item.Scale >= first.Y1 && box.Bottom*item.Scale <= second.Y0 &&
			(box.LayoutType == pdf.LayoutTypeTitle || box.LayoutType == pdf.DLALabelTableCaption) {
			continue
		}
		inFirst := regionOverlapsBox(first, box, item.Scale)
		inSecond := regionOverlapsBox(second, box, item.Scale)
		if inFirst == inSecond || crossesTableCut(box, first.Y1, item.Scale) || crossesTableCut(box, second.Y0, item.Scale) {
			return nil
		}
		if inFirst {
			parts[0].BoxIdx = append(parts[0].BoxIdx, idx)
		} else {
			parts[1].BoxIdx = append(parts[1].BoxIdx, idx)
		}
	}
	if len(parts[0].BoxIdx) == 0 || len(parts[1].BoxIdx) == 0 {
		return nil
	}
	return parts
}

func measureHorizontalOverlapWidth(a, b pdf.Rectangular) float64 {
	ax0, _, ax1, _ := a.Bounds()
	bx0, _, bx1, _ := b.Bounds()
	return max(0, min(ax1, bx1)-max(ax0, bx0))
}

func crossesTableCut(box pdf.TextBox, cut, scale float64) bool {
	return box.Top*scale < cut && box.Bottom*scale > cut
}

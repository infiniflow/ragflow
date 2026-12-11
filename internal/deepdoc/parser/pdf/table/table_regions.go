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

	type pair struct{ upper, lower int }
	var candidates []pair
	participation := make([]int, len(matches))
	for i, upper := range matches {
		for j, lower := range matches {
			if !isOverlappingTableTail(upper.Region, lower.Region) {
				continue
			}
			candidates = append(candidates, pair{i, j})
			participation[i]++
			participation[j]++
		}
	}
	var trims []TailTrim
	for _, candidate := range candidates {
		if participation[candidate.upper] != 1 || participation[candidate.lower] != 1 {
			continue
		}
		upper, lower := matches[candidate.upper], matches[candidate.lower]
		trimmed := upper.Region
		trimmed.Y1 = lower.Region.Y0
		kept := make([]int, 0, len(upper.BoxIdx))
		shared := 0
		for _, idx := range upper.BoxIdx {
			box := boxes[idx]
			inUpper := regionOverlapsBox(trimmed, box, scale)
			inLower := regionOverlapsBox(lower.Region, box, scale)
			if inUpper == inLower || crossesTableCut(box, trimmed.Y1, scale) {
				break
			}
			if inUpper && owners[idx] == 1 {
				kept = append(kept, idx)
			} else if inLower && owners[idx] == 2 {
				shared++
			} else {
				break
			}
		}
		if len(kept) == 0 || shared == 0 || len(kept)+shared != len(upper.BoxIdx) {
			continue
		}
		// Lower-only boxes must also be exclusive to this pair.
		sharedLower := 0
		for _, idx := range lower.BoxIdx {
			if owners[idx] == 2 && regionOverlapsBox(upper.Region, boxes[idx], scale) {
				sharedLower++
			} else if owners[idx] != 1 || crossesTableCut(boxes[idx], trimmed.Y1, scale) {
				sharedLower = 0
				break
			}
		}
		if sharedLower == shared {
			trims = append(trims, TailTrim{
				UpperIndex: candidate.upper, LowerIndex: candidate.lower,
				TrimmedUpper: TableMatch{Region: trimmed, BoxIdx: kept},
			})
		}
	}
	return trims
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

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
	"sort"
	"strings"

	pdf "ragflow/internal/deepdoc/parser/pdf/type"
)

// continuationGapFactor is the multiple of the table's median text-line height
// above which a gap counts as a real row boundary. Tighter gaps are wrapped
// text continuing inside one cell.
const continuationGapFactor = 1.5

// MergeContinuationRowComponents merges phantom TSR "table row" components on
// cross-page table continuations.
//
// Where a column carries a long wrapped paragraph that continues onto the next
// page, the TSR model emits one "table row" component per wrapped text line
// instead of one per physical row (issue #18569). Geometry alone cannot tell
// those splits from real adjacent rows, because both abut or overlap
// vertically, so this pass reads the text lines inside the table and decides
// each boundary:
//
//   - a row component that covers no text merges into the next one (split-line
//     and padding artifacts);
//   - a boundary is kept when a new label-column text run starts below it: a
//     real row starts with a new label, while a wrapped label continues at the
//     regular line pitch;
//   - otherwise the boundary is kept when every content column with text below
//     it starts a fresh run there, and is merged when at least one content
//     column keeps flowing at the regular line pitch, or when only the label
//     column wraps.
//
// When in doubt the boundary is kept, so ordinary tables come back unchanged.
// Non-row components are returned untouched, and so is the whole cell list when
// the table has fewer than two row components, no column components, or fewer
// than three text boxes inside the table region.
//
// hasSeparator, when non-nil, reports a visible horizontal rule between two
// components; a rule always keeps the boundary. It matters for compact
// single-line tables, which are geometrically indistinguishable from a wrapped
// paragraph: without the rule their rows merge. Pass nil only when no rendered
// page image is available.
//
// This mirrors the Python assembler's merge (deepdoc/parser/pdf_parser.py).
func MergeContinuationRowComponents(cells []pdf.TSRCell, boxes []pdf.TextBox, hasSeparator func(prev, cur pdf.TSRCell) bool) []pdf.TSRCell {
	if len(cells) == 0 || len(boxes) == 0 {
		return cells
	}

	var rowComps, otherComps, cols []pdf.TSRCell
	for _, c := range cells {
		switch {
		case isRowBandLabel(c.Label):
			rowComps = append(rowComps, c)
		default:
			otherComps = append(otherComps, c)
			if strings.HasSuffix(strings.TrimSpace(c.Label), "table column") {
				cols = append(cols, c)
			}
		}
	}
	if len(rowComps) < 2 || len(cols) == 0 {
		return cells
	}

	SortYFirstly(rowComps, 10)
	SortXFirstly(cols, 10)

	x0 := rowComps[0].X0
	x1 := rowComps[0].X1
	y0 := rowComps[0].Y0
	y1 := rowComps[0].Y1
	for _, c := range rowComps[1:] {
		x0 = minFloat(x0, c.X0)
		x1 = maxFloat(x1, c.X1)
		y0 = minFloat(y0, c.Y0)
		y1 = maxFloat(y1, c.Y1)
	}
	x0 -= 5
	x1 += 5
	y0 -= 5
	y1 += 5

	// The callers hand this function the boxes of one table, so the table
	// scope is already applied; only empty text is skipped here. (The Python
	// pass filters the whole page by layout_type == "table" for the same
	// reason.)
	tblBoxes := make([]pdf.TextBox, 0, len(boxes))
	for _, b := range boxes {
		if strings.TrimSpace(b.Text) == "" {
			continue
		}
		if b.X1 > x0 && b.X0 < x1 && b.Bottom > y0 && b.Top < y1 {
			tblBoxes = append(tblBoxes, b)
		}
	}
	if len(tblBoxes) < 3 {
		return cells
	}

	heights := make([]float64, len(tblBoxes))
	for i, b := range tblBoxes {
		heights[i] = b.Bottom - b.Top
	}
	sort.Float64s(heights)
	medH := heights[len(heights)/2]
	gapLimit := continuationGapFactor * medH

	labelX1 := cols[0].X1
	colOf := func(b pdf.TextBox) (int, bool) {
		cx := (b.X0 + b.X1) / 2
		if cx < labelX1 {
			return 0, true
		}
		for ci, c := range cols[1:] {
			if c.X0-3 <= cx && cx <= c.X1+3 {
				return ci + 1, true
			}
		}
		return 0, false
	}

	var labelBoxes []pdf.TextBox
	columnBoxes := make(map[int][]pdf.TextBox)
	for _, b := range tblBoxes {
		ci, ok := colOf(b)
		if !ok {
			continue
		}
		if ci == 0 {
			labelBoxes = append(labelBoxes, b)
			continue
		}
		columnBoxes[ci] = append(columnBoxes[ci], b)
	}

	merged := make([]pdf.TSRCell, 0, len(rowComps))
	for _, comp := range rowComps {
		if len(merged) == 0 {
			merged = append(merged, comp)
			continue
		}
		acc := &merged[len(merged)-1]
		boundary := acc.Y1

		hasTextAbove := false
		for _, b := range tblBoxes {
			if b.Top < boundary && b.Bottom > acc.Y0 {
				hasTextAbove = true
				break
			}
		}
		if !hasTextAbove {
			// Component covering no text: split-line or padding strip. A
			// visible rule still marks a real boundary.
			if hasSeparator != nil && hasSeparator(*acc, comp) {
				merged = append(merged, comp)
				continue
			}
			acc.Y1 = maxFloat(acc.Y1, comp.Y1)
			acc.Score = maxFloat(acc.Score, comp.Score)
			continue
		}

		var bTexts []pdf.TextBox
		for _, b := range tblBoxes {
			if b.Top >= boundary-1 && b.Top < comp.Y1+1 {
				bTexts = append(bTexts, b)
			}
		}

		if hasSeparator != nil && hasSeparator(*acc, comp) {
			merged = append(merged, comp)
			continue
		}

		newLabel := false
		for _, tb := range bTexts {
			if ci, ok := colOf(tb); !ok || ci != 0 {
				continue
			}
			prev := false
			for _, ta := range labelBoxes {
				if tb.Top-gapLimit <= ta.Bottom && ta.Bottom <= tb.Top+1 {
					prev = true
					break
				}
			}
			if !prev {
				newLabel = true
				break
			}
		}
		if newLabel {
			merged = append(merged, comp)
			continue
		}

		freshStarts, tightContinuations := 0, 0
		for _, cbs := range columnBoxes {
			below := infFloat
			for _, b := range cbs {
				if b.Top >= boundary-1 && b.Top < comp.Y1+1 {
					below = minFloat(below, b.Top)
				}
			}
			if below == infFloat {
				continue
			}
			above := -infFloat
			for _, b := range cbs {
				// Text that starts above the boundary counts as preceding evidence
				// even when it runs past it; a box that starts below cannot.
				if b.Bottom > boundary-4*gapLimit && b.Top < boundary {
					above = maxFloat(above, b.Bottom)
				}
			}
			if above > -infFloat && below-above <= gapLimit {
				tightContinuations++
			} else {
				freshStarts++
			}
		}
		// A fresh text run in every content column means a real row line (new
		// cells). A wrapped paragraph keeps at least one column flowing at the
		// regular line pitch; when only the label column wraps (new label runs
		// were excluded above) the split is still phantom.
		continuation := tightContinuations > 0 || (freshStarts == 0 && len(bTexts) > 0)
		if continuation {
			acc.Y1 = maxFloat(acc.Y1, comp.Y1)
			acc.Score = maxFloat(acc.Score, comp.Score)
		} else {
			merged = append(merged, comp)
		}
	}

	out := make([]pdf.TSRCell, 0, len(otherComps)+len(merged))
	out = append(out, otherComps...)
	out = append(out, merged...)
	return out
}

// isRowBandLabel reports whether a TSR label names a table row band.
//
// The column-header and projected-row-header components are structural
// regions that the grid builder handles separately, so they are not row bands
// here: folding one into a data row would delete the header from the cell
// list.
func isRowBandLabel(label string) bool {
	l := strings.ToLower(strings.TrimSpace(label))
	if strings.HasSuffix(l, "column header") || strings.HasSuffix(l, "row header") {
		return false
	}
	return strings.HasSuffix(l, " row") || strings.HasSuffix(l, " header")
}

const infFloat = 1e18

func minFloat(a, b float64) float64 {
	if a < b {
		return a
	}
	return b
}

func maxFloat(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}

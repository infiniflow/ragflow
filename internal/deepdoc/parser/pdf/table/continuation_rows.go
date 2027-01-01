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

	rowComps, otherComps, cols := classifyTSRComponents(cells)
	if len(rowComps) < 2 || len(cols) == 0 {
		return cells
	}

	SortYFirstly(rowComps, 10)
	SortXFirstly(cols, 10)

	tblBoxes := tableBoxesWithin(boxes, rowBandBounds(rowComps))
	if len(tblBoxes) < 3 {
		return cells
	}

	gapLimit := continuationGapFactor * medianBoxHeight(tblBoxes)
	colOf := columnIndexer(cols)
	labelBoxes, columnBoxes := splitBoxesByColumn(tblBoxes, colOf)
	merged := mergePhantomRowBands(rowComps, tblBoxes, labelBoxes, columnBoxes, colOf, gapLimit, hasSeparator)

	out := make([]pdf.TSRCell, 0, len(otherComps)+len(merged))
	out = append(out, otherComps...)
	out = append(out, merged...)
	return out
}

// classifyTSRComponents splits the cells into row bands, the structural
// components the grid builder consumes separately, and the column components
// the merge uses to place text.
func classifyTSRComponents(cells []pdf.TSRCell) (rowComps, otherComps, cols []pdf.TSRCell) {
	for _, c := range cells {
		if isRowBandLabel(c.Label) {
			rowComps = append(rowComps, c)
			continue
		}
		otherComps = append(otherComps, c)
		if strings.HasSuffix(strings.TrimSpace(c.Label), "table column") {
			cols = append(cols, c)
		}
	}
	return rowComps, otherComps, cols
}

// rowBandBounds returns the row components' bounding box, widened by a small
// margin so text sitting on the edge still counts as inside the table.
func rowBandBounds(rowComps []pdf.TSRCell) pdf.TSRCell {
	b := rowComps[0]
	for _, c := range rowComps[1:] {
		b.X0 = minFloat(b.X0, c.X0)
		b.X1 = maxFloat(b.X1, c.X1)
		b.Y0 = minFloat(b.Y0, c.Y0)
		b.Y1 = maxFloat(b.Y1, c.Y1)
	}
	b.X0 -= 5
	b.X1 += 5
	b.Y0 -= 5
	b.Y1 += 5
	return b
}

// tableBoxesWithin keeps the text boxes that carry text and fall inside the
// table bounds.
func tableBoxesWithin(boxes []pdf.TextBox, bounds pdf.TSRCell) []pdf.TextBox {
	out := make([]pdf.TextBox, 0, len(boxes))
	for _, b := range boxes {
		if strings.TrimSpace(b.Text) == "" {
			continue
		}
		if b.X1 > bounds.X0 && b.X0 < bounds.X1 && b.Bottom > bounds.Y0 && b.Top < bounds.Y1 {
			out = append(out, b)
		}
	}
	return out
}

func medianBoxHeight(boxes []pdf.TextBox) float64 {
	heights := make([]float64, len(boxes))
	for i, b := range boxes {
		heights[i] = b.Bottom - b.Top
	}
	sort.Float64s(heights)
	return heights[len(heights)/2]
}

// columnIndexer places a box in its column: 0 is the label column, and a box
// outside every column is reported as unplaceable.
func columnIndexer(cols []pdf.TSRCell) func(pdf.TextBox) (int, bool) {
	labelX1 := cols[0].X1
	return func(b pdf.TextBox) (int, bool) {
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
}

func splitBoxesByColumn(boxes []pdf.TextBox, colOf func(pdf.TextBox) (int, bool)) (labelBoxes []pdf.TextBox, columnBoxes map[int][]pdf.TextBox) {
	columnBoxes = make(map[int][]pdf.TextBox)
	for _, b := range boxes {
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
	return labelBoxes, columnBoxes
}

// mergePhantomRowBands walks the row bands in reading order and folds each one
// into its predecessor when the text says it is a continuation.
func mergePhantomRowBands(rowComps []pdf.TSRCell, tblBoxes, labelBoxes []pdf.TextBox, columnBoxes map[int][]pdf.TextBox, colOf func(pdf.TextBox) (int, bool), gapLimit float64, hasSeparator func(prev, cur pdf.TSRCell) bool) []pdf.TSRCell {
	merged := make([]pdf.TSRCell, 0, len(rowComps))
	for _, comp := range rowComps {
		if len(merged) == 0 {
			merged = append(merged, comp)
			continue
		}
		acc := &merged[len(merged)-1]
		if rowBandContinues(acc, comp, tblBoxes, labelBoxes, columnBoxes, colOf, gapLimit, hasSeparator) {
			acc.Y1 = maxFloat(acc.Y1, comp.Y1)
			acc.Score = maxFloat(acc.Score, comp.Score)
			continue
		}
		merged = append(merged, comp)
	}
	return merged
}

// rowBandContinues reports whether comp continues the row band in acc rather
// than starting a new physical row. Every uncertain case keeps the boundary.
func rowBandContinues(acc *pdf.TSRCell, comp pdf.TSRCell, tblBoxes, labelBoxes []pdf.TextBox, columnBoxes map[int][]pdf.TextBox, colOf func(pdf.TextBox) (int, bool), gapLimit float64, hasSeparator func(prev, cur pdf.TSRCell) bool) bool {
	boundary := acc.Y1
	if !hasTextAbove(tblBoxes, *acc) {
		// Component covering no text: split-line or padding strip. A visible
		// rule still marks a real boundary.
		return hasSeparator == nil || !hasSeparator(*acc, comp)
	}
	if hasSeparator != nil && hasSeparator(*acc, comp) {
		return false
	}
	bTexts := boxesStartingIn(tblBoxes, boundary-1, comp.Y1+1)
	if startsNewLabelRun(bTexts, labelBoxes, colOf, gapLimit) {
		return false
	}
	freshStarts, tightContinuations := columnFlow(columnBoxes, boundary, comp.Y1, gapLimit)
	// A fresh text run in every content column means a real row line (new
	// cells). A wrapped paragraph keeps at least one column flowing at the
	// regular line pitch; when only the label column wraps (new label runs
	// were excluded above) the split is still phantom.
	return tightContinuations > 0 || (freshStarts == 0 && len(bTexts) > 0)
}

func hasTextAbove(boxes []pdf.TextBox, acc pdf.TSRCell) bool {
	for _, b := range boxes {
		if b.Top < acc.Y1 && b.Bottom > acc.Y0 {
			return true
		}
	}
	return false
}

// boxesStartingIn keeps the boxes whose top edge starts in [lo, hi).
func boxesStartingIn(boxes []pdf.TextBox, lo, hi float64) []pdf.TextBox {
	var out []pdf.TextBox
	for _, b := range boxes {
		if b.Top >= lo && b.Top < hi {
			out = append(out, b)
		}
	}
	return out
}

// startsNewLabelRun reports whether any label-column text below the boundary
// begins a run rather than continuing the one above it.
func startsNewLabelRun(bTexts, labelBoxes []pdf.TextBox, colOf func(pdf.TextBox) (int, bool), gapLimit float64) bool {
	for _, tb := range bTexts {
		if ci, ok := colOf(tb); !ok || ci != 0 {
			continue
		}
		if !labelContinues(tb, labelBoxes, gapLimit) {
			return true
		}
	}
	return false
}

func labelContinues(box pdf.TextBox, labelBoxes []pdf.TextBox, gapLimit float64) bool {
	for _, ta := range labelBoxes {
		if box.Top-gapLimit <= ta.Bottom && ta.Bottom <= box.Top+1 {
			return true
		}
	}
	return false
}

// columnFlow counts, per content column with text below the boundary, whether
// the text keeps flowing at the regular line pitch (tight) or starts fresh.
func columnFlow(columnBoxes map[int][]pdf.TextBox, boundary, compY1, gapLimit float64) (freshStarts, tightContinuations int) {
	for _, cbs := range columnBoxes {
		below := infFloat
		for _, b := range cbs {
			if b.Top >= boundary-1 && b.Top < compY1+1 {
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
	return freshStarts, tightContinuations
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

// ContinuesFromPreviousPage reports whether the table at region is the tail of
// a table that the previous page began. A page after the first whose topmost
// content is the table is that tail; a table with a heading, a paragraph or any
// other text above it starts on this page and is not one. A page whose only
// content is the table is treated as a fresh table, because nothing tells it
// apart from a table that simply fills the page.
//
// scale converts the box coordinates (PDF points) to the page pixels that the
// DLA region is expressed in.
func ContinuesFromPreviousPage(pageNum int, region pdf.DLARegion, boxes []pdf.TextBox, tableBoxes []int, scale float64) bool {
	if pageNum == 0 {
		return false
	}
	inTable := make(map[int]bool, len(tableBoxes))
	for _, idx := range tableBoxes {
		inTable[idx] = true
	}
	topmost := infFloat
	for i, b := range boxes {
		if inTable[i] || strings.TrimSpace(b.Text) == "" {
			continue
		}
		if top := b.Top * scale; top < topmost {
			topmost = top
		}
	}
	if topmost == infFloat {
		return false
	}
	return region.Y0 <= topmost
}

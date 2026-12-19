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
	"image"
	"math"
	"sort"
	"strings"

	pdf "ragflow/internal/deepdoc/parser/pdf/type"
)

// rb is a row-box entry that holds cell data during grid construction.
type rb struct {
	txt            string
	x0, y0, x1, y1 float64
	label          string
}

// GroupBoxesByRC groups text boxes into a cell grid by R/C annotations.
// Rows split on R changes; missing-R boxes keep their Y position and also
// split when Y advances, so a row missed by TSR is still assembled.
func GroupBoxesByRC(boxes []pdf.TextBox) [][]pdf.TSRCell {
	grid, _ := GroupCropBoxesByRC(boxes, nil)
	return grid
}

// GroupCropBoxesByRC also uses the original crop to verify two-line cells
// before preserving their incoming reading order. The second result links
// each input box (before sorting) to its assembled cell. Cell pointers
// survive removal of empty rows and are local to this crop.
func GroupCropBoxesByRC(boxes []pdf.TextBox, crop image.Image) ([][]pdf.TSRCell, []*pdf.TSRCell) {
	if len(boxes) == 0 {
		return nil, nil
	}
	// Distinguish an annotated table from raw boxes. R/C zero values are the
	// Go default, so R=0 alone is not evidence of annotation.
	hasAnnotations := false
	for _, b := range boxes {
		if b.HasTableAnnotations || b.R > 0 || b.C > 0 || b.H > 0 || b.SP > 0 {
			hasAnnotations = true
			break
		}
	}
	if !hasAnnotations {
		return GroupBoxesByYX(boxes), nil
	}

	orders := twoLineCellOrders(boxes, crop)
	order := sortRFirstly(boxes)

	rowOf := assignRows(boxes)
	compressed := rowOf[len(rowOf)-1]

	cmap := collectBoxesPerRow(boxes, rowOf, orders)
	cCompressed, maxCol := compressColIndices(boxes, rowOf, compressed)

	grid := buildGrid(cmap, cCompressed, maxCol, compressed)
	cells := make([]*pdf.TSRCell, len(boxes))
	for i, b := range boxes {
		row := rowOf[i]
		if col, ok := gridColumn(cCompressed[row], b.C, len(grid[row])); ok &&
			(strings.TrimSpace(b.Text) != "" || b.H > 0 || b.SP > 0) {
			cells[order[i]] = &grid[row][col]
		}
	}
	return grid, cells
}

// sortRFirstly mirrors Python's Recognizer.sort_R_firstly: sort by Y first
// (with a fuzzy row-height threshold), then bubble boxes that carry an R label
// into R order. Boxes without an R remain at their Y position and act as
// barriers, so a missing-R row stays between the rows that surround it.
func sortRFirstly(boxes []pdf.TextBox) []int {
	rowh := 0.0
	for _, b := range boxes {
		if b.R >= 0 && b.RBott > b.RTop {
			h := b.RBott - b.RTop
			if rowh == 0 || h < rowh {
				rowh = h
			}
		}
	}

	order := make([]int, len(boxes))
	for i := range order {
		order[i] = i
	}
	sorted := tableBoxOrder{boxes, order, rowh / 2}
	sort.Stable(sorted)

	for i := 0; i < len(boxes)-1; i++ {
		for j := i; j >= 0; j-- {
			a, b := boxes[j], boxes[j+1]
			if a.R < 0 || b.R < 0 {
				continue
			}
			if b.R < a.R || (b.R == a.R && b.X0 < a.X0) {
				sorted.Swap(j, j+1)
			}
		}
	}
	return order
}

// Keep the source permutation in lockstep with the two sorting passes.
type tableBoxOrder struct {
	boxes     []pdf.TextBox
	order     []int
	threshold float64
}

func (s tableBoxOrder) Len() int { return len(s.boxes) }

func (s tableBoxOrder) Swap(i, j int) {
	s.boxes[i], s.boxes[j] = s.boxes[j], s.boxes[i]
	s.order[i], s.order[j] = s.order[j], s.order[i]
}

func (s tableBoxOrder) Less(i, j int) bool {
	a, b := s.boxes[i], s.boxes[j]
	if a.PageNumber != b.PageNumber {
		return a.PageNumber < b.PageNumber
	}
	diff := a.Top - b.Top
	if math.Abs(diff) < s.threshold {
		return a.X0 < b.X0
	}
	return diff < 0
}

// assignRows mirrors Python's construct_table row loop: a new row starts when
// the R label changes. When R is missing, a box whose top has advanced past
// the current row's running bottom also starts a new row (Python's -1/-2
// sentinel comparison); same-R lines stay together so a multi-line cell is not
// split. The running bottom is averaged across the row's boxes, matching
// Python's `btm = (btm + b["bottom"]) / 2`.
func assignRows(boxes []pdf.TextBox) []int {
	rowOf := make([]int, len(boxes))
	if len(boxes) == 0 {
		return rowOf
	}
	btm := boxes[0].Bottom
	for i := 1; i < len(boxes); i++ {
		if boxes[i].PageNumber != boxes[i-1].PageNumber ||
			boxes[i-1].R != boxes[i].R ||
			(boxes[i].R < 0 && boxes[i].Top >= btm-3) {
			rowOf[i] = rowOf[i-1] + 1
			btm = boxes[i].Bottom
			continue
		}
		rowOf[i] = rowOf[i-1]
		btm = (btm + boxes[i].Bottom) / 2
	}
	return rowOf
}

// GroupBoxesByYX groups boxes into a cell grid by Y/X coordinates,
// matching Python's construct_table which uses sort_R_firstly and
// sort_C_firstly when R/C annotations are absent. Falls back from
// GroupBoxesByRC when boxes lack R/C annotations.
func GroupBoxesByYX(boxes []pdf.TextBox) [][]pdf.TSRCell {
	if len(boxes) == 0 {
		return nil
	}
	// Sort by (page, top, x0) — same as Python sort_R_firstly with R=-1.
	sort.Slice(boxes, func(i, j int) bool {
		if boxes[i].PageNumber != boxes[j].PageNumber {
			return boxes[i].PageNumber < boxes[j].PageNumber
		}
		if boxes[i].Top != boxes[j].Top {
			return boxes[i].Top < boxes[j].Top
		}
		return boxes[i].X0 < boxes[j].X0
	})

	// Group into rows by Y proximity (Python's row grouping).
	type rowGroup struct {
		boxes    []pdf.TextBox
		top, btm float64
	}
	var rowGroups []rowGroup
	rowGroups = append(rowGroups, rowGroup{
		boxes: []pdf.TextBox{boxes[0]},
		top:   boxes[0].Top,
		btm:   boxes[0].Bottom,
	})
	for i := 1; i < len(boxes); i++ {
		prev := &rowGroups[len(rowGroups)-1]
		// Python: same row if top < prev.btm (Y overlaps) and same page.
		if boxes[i].PageNumber == prev.boxes[0].PageNumber && boxes[i].Top < prev.btm {
			prev.boxes = append(prev.boxes, boxes[i])
			if boxes[i].Top < prev.top {
				prev.top = boxes[i].Top
			}
			if boxes[i].Bottom > prev.btm {
				prev.btm = boxes[i].Bottom
			}
		} else {
			rowGroups = append(rowGroups, rowGroup{
				boxes: []pdf.TextBox{boxes[i]},
				top:   boxes[i].Top,
				btm:   boxes[i].Bottom,
			})
		}
	}

	// Within each row, group into columns by X proximity.
	rows := make([][]pdf.TSRCell, len(rowGroups))
	for ri, rg := range rowGroups {
		// Sort by X0.
		sort.Slice(rg.boxes, func(i, j int) bool {
			return rg.boxes[i].X0 < rg.boxes[j].X0
		})
		// Group by X overlap.
		var cols []struct {
			boxes []pdf.TextBox
			x1    float64
		}
		cols = append(cols, struct {
			boxes []pdf.TextBox
			x1    float64
		}{
			boxes: []pdf.TextBox{rg.boxes[0]},
			x1:    rg.boxes[0].X1,
		})
		for i := 1; i < len(rg.boxes); i++ {
			prev := &cols[len(cols)-1]
			if rg.boxes[i].X0 < prev.x1 {
				prev.boxes = append(prev.boxes, rg.boxes[i])
				if rg.boxes[i].X1 > prev.x1 {
					prev.x1 = rg.boxes[i].X1
				}
			} else {
				cols = append(cols, struct {
					boxes []pdf.TextBox
					x1    float64
				}{
					boxes: []pdf.TextBox{rg.boxes[i]},
					x1:    rg.boxes[i].X1,
				})
			}
		}
		rows[ri] = make([]pdf.TSRCell, len(cols))
		for ci, col := range cols {
			var sb strings.Builder
			for _, b := range col.boxes {
				t := strings.TrimSpace(b.Text)
				if t == "" {
					continue
				}
				if sb.Len() > 0 {
					sb.WriteByte(' ')
				}
				sb.WriteString(t)
			}
			rows[ri][ci].Text = sb.String()
		}
	}
	return rows
}

// cellPosFromBox returns the position coordinates and label for a cell
// derived from a text box. Header and span cells use the H* bounds copied
// from the matched TSR cell; regular cells use the box's own bounds.
func cellPosFromBox(b pdf.TextBox) (x0, y0, x1, y1 float64, label string) {
	x0, y0, x1, y1 = b.X0, b.Top, b.X1, b.Bottom
	// SP wins over H: CalSpans only spans cells labelled "table spanning
	// cell", so a header cell that is also a span origin must keep that label.
	if b.SP > 0 || b.H > 0 {
		if b.SP > 0 {
			label = "table spanning cell"
		} else {
			label = "table header"
		}
		// Either edge being set means the axis carries the TSR extent; a
		// real edge may be exactly 0.
		if b.HLeft != 0 || b.HRight != 0 {
			x0, x1 = b.HLeft, b.HRight
		}
		if b.HTop != 0 || b.HBott != 0 {
			y0, y1 = b.HTop, b.HBott
		}
	}
	return
}

// collectBoxesPerRow collects boxes into row groups, merging boxes in the same cell.
// rowOf holds the row index assigned to each box by assignRows.
// Returns cmap (row → col → entry).
func collectBoxesPerRow(boxes []pdf.TextBox, rowOf []int, orders map[[2]int]string) map[int]map[int]*rb {
	cmap := make(map[int]map[int]*rb) // row → col → entry
	for i, b := range boxes {
		t := strings.TrimSpace(b.Text)
		// Keep boxes with SP/H annotations even if text is empty —
		// their coordinates are needed for colspan/rowspan calculation.
		if t == "" && b.H <= 0 && b.SP <= 0 {
			continue
		}
		r := rowOf[i]
		c := b.C
		if cmap[r] == nil {
			cmap[r] = make(map[int]*rb)
		}
		x0, y0, x1, y1, label := cellPosFromBox(b)
		if v, ok := cmap[r][c]; ok {
			if t != "" {
				if orderedText, ok := orders[[2]int{b.R, b.C}]; ok {
					v.txt = orderedText
				} else {
					v.txt += " " + t
				}
			}
			// Keep the spanning label if any box in this cell is a span;
			// CalSpans only spans cells labelled "table spanning cell".
			if b.SP > 0 {
				v.label = "table spanning cell"
			} else if b.H > 0 && v.label != "table spanning cell" {
				v.label = "table header"
			}
			if b.H > 0 || b.SP > 0 {
				if v.x0 > x0 {
					v.x0 = x0
				}
				if v.y0 > y0 {
					v.y0 = y0
				}
				if v.x1 < x1 {
					v.x1 = x1
				}
				if v.y1 < y1 {
					v.y1 = y1
				}
			}
		} else {
			cmap[r][c] = &rb{txt: t, x0: x0, y0: y0, x1: x1, y1: y1, label: label}
		}
	}
	return cmap
}

// compressColIndices maps the table's distinct C labels to contiguous column
// indices. The mapping is table-wide so the same C always lands in the same
// column across rows; rows without a C render as empty cells.
func compressColIndices(boxes []pdf.TextBox, rowOf []int, compressed int) (map[int]map[int]int, int) {
	distinctC := make(map[int]bool)
	for _, b := range boxes {
		if b.C >= 0 {
			distinctC[b.C] = true
		}
	}
	cs := make([]int, 0, len(distinctC))
	for c := range distinctC {
		cs = append(cs, c)
	}
	sort.Ints(cs)
	rank := make(map[int]int, len(cs))
	for i, c := range cs {
		rank[c] = i
	}
	maxCol := len(cs) - 1

	cCompressed := make(map[int]map[int]int) // row → (original C → compressed col)
	for ri := 0; ri <= compressed; ri++ {
		cCompressed[ri] = make(map[int]int) // pre-create so empty rows read identically
	}
	// Collect in a single pass over boxes instead of rescanning every row.
	// rowOf[i] > compressed boxes are intentionally skipped (matching the
	// original bounded row loop).
	for i, b := range boxes {
		ri := rowOf[i]
		if ri > compressed {
			continue
		}
		if strings.TrimSpace(b.Text) == "" && b.H <= 0 && b.SP <= 0 {
			continue
		}
		if cr, ok := rank[b.C]; ok {
			cCompressed[ri][b.C] = cr
		}
	}
	return cCompressed, maxCol
}

// A missing C follows the grid's existing first-column fallback.
func gridColumn(ranks map[int]int, c, width int) (int, bool) {
	col := ranks[c]
	return col, col >= 0 && col < width
}

// buildGrid builds the final cell grid from the collected and compressed data.
func buildGrid(cmap map[int]map[int]*rb, cCompressed map[int]map[int]int, maxCol, compressed int) [][]pdf.TSRCell {
	rows := make([][]pdf.TSRCell, compressed+1)
	for ri := 0; ri <= compressed; ri++ {
		rows[ri] = make([]pdf.TSRCell, maxCol+1)
		for ci, v := range cmap[ri] {
			if cci, ok := gridColumn(cCompressed[ri], ci, len(rows[ri])); ok {
				if rows[ri][cci].Text == "" {
					rows[ri][cci].Text = v.txt
					rows[ri][cci].X0 = v.x0
					rows[ri][cci].Y0 = v.y0
					rows[ri][cci].X1 = v.x1
					rows[ri][cci].Y1 = v.y1
					rows[ri][cci].Label = v.label
				} else {
					// Multiple originals map to same compressed cell — merge deterministically.
					if v.txt != "" {
						rows[ri][cci].Text += " " + v.txt
					}
					if v.x0 < rows[ri][cci].X0 {
						rows[ri][cci].X0 = v.x0
					}
					if v.y0 < rows[ri][cci].Y0 {
						rows[ri][cci].Y0 = v.y0
					}
					if v.x1 > rows[ri][cci].X1 {
						rows[ri][cci].X1 = v.x1
					}
					if v.y1 > rows[ri][cci].Y1 {
						rows[ri][cci].Y1 = v.y1
					}
					if rows[ri][cci].Label == "" && v.label != "" {
						rows[ri][cci].Label = v.label
					}
				}
			}
		}
	}
	return rows
}

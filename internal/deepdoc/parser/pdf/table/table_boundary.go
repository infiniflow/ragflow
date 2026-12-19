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
	"cmp"
	"math"
	"regexp"
	"slices"
	"strings"

	pdf "ragflow/internal/deepdoc/parser/pdf/type"
)

func pageEdgeTablesMatch(a, b pdf.Position, pageHeights, medianHeights map[int]float64) bool {
	if !hasTableWidthOverlap(a, b) {
		return false
	}

	page := a.PageNumbers[0]
	lineHeight := medianHeights[page]
	if lineHeight <= 0 {
		lineHeight = 10
	}
	gap := max(0, b.Top)
	if height := pageHeights[page]; height > 0 {
		gap += max(0, height-a.Bottom)
	}
	return gap <= 23*lineHeight
}

func hasTableWidthOverlap(a, b pdf.Position) bool {
	width := max(a.Right-a.Left, b.Right-b.Left)
	overlap := min(a.Right, b.Right) - max(a.Left, b.Left)
	return width > 0 && overlap >= .75*width
}

// A heading only blocks a link when it lies between the two table regions.
func hasTableBoundary(boxes []pdf.TextBox, a, b pdf.Position) bool {
	for _, box := range boxes {
		if box.LayoutType == pdf.LayoutTypeHeader || box.LayoutType == pdf.LayoutTypeFooter {
			continue
		}
		y := (box.Top + box.Bottom) / 2
		between := (box.PageNumber == a.PageNumbers[0] && y > a.Bottom &&
			box.X1 > a.Left && box.X0 < a.Right) ||
			(box.PageNumber == b.PageNumbers[0] && y < b.Top &&
				box.X1 > b.Left && box.X0 < b.Right)
		if !between || isContinuationCaption(box.Text) {
			continue
		}
		if box.LayoutType == pdf.LayoutTypeTitle || box.LayoutType == pdf.LayoutTypeReference ||
			CaptionKind(pdf.Section{Text: box.Text, LayoutType: box.LayoutType}) != "" {
			return true
		}
	}
	return false
}

// A standalone marker or a delimited suffix can describe a continuation.
var continuationMarker = regexp.MustCompile(`(?i)(?:^` + continuationPhrase +
	`|` + parenthesizedContinuation + `|\p{Pd}\s*` + continuationPhrase + `)$`)

func isContinuationCaption(text string) bool {
	return continuationMarker.MatchString(strings.TrimSpace(text))
}

func pageColumnsMatch(a, b pdf.TableItem, ar, br pdf.Position) bool {
	if a.RenderVH || len(a.Grid) == 0 || len(b.Grid) == 0 ||
		a.RegionRight <= a.RegionLeft || b.RegionRight <= b.RegionLeft {
		return true
	}
	left, right := pageColumnDividers(a, ar), pageColumnDividers(b, br)
	if left == nil || right == nil {
		return true
	}
	if len(left) != len(right) {
		return false
	}
	for i := range left {
		if math.Abs(left[i]-right[i]) > .065 {
			return false
		}
	}
	// Local alignment can move a field across an observed divider even
	// when the grid still has the original number of columns.
	return gridFitsDividers(a, ar, left) && gridFitsDividers(b, br, right)
}

func gridFitsDividers(item pdf.TableItem, region pdf.Position, dividers []float64) bool {
	var colLeft, colRight []float64
	for _, row := range item.Grid {
		for col, cell := range row {
			if cell.Text == "" {
				continue
			}
			if col > len(dividers) || cell.X1 <= cell.X0 || region.Right <= region.Left {
				return false
			}
			center := (cell.X0 + cell.X1) / 2
			if strings.Contains(cell.Label, "spanning") {
				// The center of a span can lie on a divider. Use the same
				// non-spanning column bounds as CalSpans when available.
				if colLeft == nil {
					colLeft, colRight, _, _ = gridBounds(item.Grid)
				}
				if col < len(colLeft) && colLeft[col] < colRight[col] {
					center = (colLeft[col] + colRight[col]) / 2
					if center < cell.X0 || center > cell.X1 {
						return false
					}
				}
			}
			x := ((center+item.CropOffX)/item.Scale - region.Left) / (region.Right - region.Left)
			if col > 0 && x <= dividers[col-1] {
				return false
			}
			if col < len(dividers) && x >= dividers[col] {
				// OCR can join two neighbouring fields in one wide box.
				// Require an empty neighbour and coverage of this column's
				// center. A shifted value entirely in the next column fails.
				left := 0.0
				if col > 0 {
					left = dividers[col-1]
				}
				start := ((cell.X0+item.CropOffX)/item.Scale - region.Left) / (region.Right - region.Left)
				if len(row) != len(dividers)+1 || row[col+1].Text != "" || start > (left+dividers[col])/2 {
					return false
				}
			}
		}
	}
	return true
}

func pageColumnDividers(table pdf.TableItem, region pdf.Position) []float64 {
	if table.Scale <= 0 {
		return nil
	}
	var columns []pdf.TSRCell
	for _, cell := range table.Cells {
		if cell.Label == "table column" && cell.X1 > cell.X0 {
			columns = append(columns, cell)
		}
	}
	if len(columns) == 0 {
		return nil
	}
	slices.SortFunc(columns, func(a, b pdf.TSRCell) int {
		return cmp.Compare(a.X0, b.X0)
	})
	dividers := make([]float64, 0, max(0, len(columns)-1))
	for i := 1; i < len(columns); i++ {
		x := ((columns[i-1].X1+columns[i].X0)/2 + table.CropOffX) / table.Scale
		dividers = append(dividers, (x-region.Left)/(region.Right-region.Left))
	}
	return dividers
}

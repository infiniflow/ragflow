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
	"strings"

	pdf "ragflow/internal/deepdoc/parser/pdf/type"
	"ragflow/internal/entity"
)

// prepareLogicalPage uses the same deduplicated columns as the structural
// recognizer. The physical grid remains available for page/row band evidence;
// TableData owns the logical cell text and coverage independently of OCR slots.
func prepareLogicalPage(item pdf.TableItem, input [][]pdf.TSRCell) ([][]pdf.TSRCell, *entity.TableData, ownerGeometry) {
	if item.RenderVH || len(input) == 0 {
		return input, nil, nil
	}
	columns := tableColumnCells(item.Cells)
	width := 0
	for _, row := range input {
		width = max(width, len(row))
	}
	physical := input
	indices := item.GridColumnIndices
	if len(columns) > width && len(indices) == width {
		valid := true
		for _, c := range indices {
			if c < 0 || c >= len(columns) {
				valid = false
			}
		}
		if valid {
			physical = make([][]pdf.TSRCell, len(input))
			for r, row := range input {
				physical[r] = make([]pdf.TSRCell, len(columns))
				for c, cell := range row {
					physical[r][indices[c]] = cell
				}
			}
			width = len(columns)
		}
	}
	if width == 0 {
		return physical, nil, nil
	}
	projected := padGridCols(physical, width)
	for r := range projected {
		projected[r] = append([]pdf.TSRCell(nil), projected[r]...)
	}
	headers := HeaderSetWithBlockType(physical, nil)
	if len(input) == len(item.Grid) {
		for r := 0; r < min(item.HeaderRows, len(input)); r++ {
			headers[r] = true
		}
	}

	if len(columns) != width {
		spans, covered := CalSpans(projected)
		data := ToTableData(projected, item.Caption, headers, spans, covered)
		return physical, data, logicalOwnerGeometry(physical, projected, data, spans, covered, nil, nil)
	}

	// The existing span injection/coverage routine is applied to a temporary
	// grid using consistent logical column and per-fragment row centers.
	// Use raw TSR spans as well as annotations, including spans with no text.
	colCenters := make([]float64, width)
	for c, column := range columns {
		colCenters[c] = (column.X0 + column.X1) / 2
	}
	rowCenters := make([]float64, len(physical))
	bands := GridRowBands(item.Cells)
	var spans, sourceSpans []pdf.TSRCell
	for _, cell := range item.Cells {
		if strings.Contains(cell.Label, "spanning") {
			spans = append(spans, cell)
			sourceSpans = append(sourceSpans, cell)
		}
	}
	rawSpanCount := len(spans)
	for r, row := range physical {
		top, bottom := math.Inf(1), math.Inf(-1)
		spanTop := math.Inf(1)
		for c, cell := range row {
			if strings.Contains(cell.Label, "spanning") {
				sourceSpans = append(sourceSpans, cell)
				// The annotated slot already establishes its column; a narrow
				// OCR extent on a rowspan need not contain the column center.
				cell.X0 = min(cell.X0, colCenters[c])
				cell.X1 = max(cell.X1, colCenters[c])
				spans = append(spans, cell)
				spanTop = min(spanTop, cell.Y0)
				continue
			}
			if cell.Y1 > cell.Y0 {
				top, bottom = min(top, cell.Y0), max(bottom, cell.Y1)
			}
		}
		switch {
		case top <= bottom:
			rowCenters[r] = (top + bottom) / 2
		case len(bands) == len(physical):
			rowCenters[r] = (bands[r].Y0 + bands[r].Y1) / 2
		case !math.IsInf(spanTop, 1):
			rowCenters[r] = spanTop
		default:
			rowCenters[r] = math.NaN()
		}
		for c := range projected[r] {
			cell := &projected[r][c]
			cell.X0, cell.X1 = columns[c].X0, columns[c].X1
			cell.Y0, cell.Y1 = rowCenters[r], rowCenters[r]
			// Re-inject all spans at their single recognized top-left owner.
			if strings.Contains(cell.Label, "spanning") {
				cell.Label = ""
			}
		}
	}
	// A raw span can appear once in Cells and again on its text annotation.
	// Injection of identical extents is idempotent.
	sources := make(map[[2]int]int)
	injectSpanningCells(projected, rowCenters, colCenters, spans, func(pos [2]int, index int) {
		// The original TSR detection is the geometry source. An OCR
		// annotation is only needed when this owner lacks such a rectangle.
		// The injector still uses its existing order to detect coverage.
		if !hasOwnerBounds(sourceSpans[index]) {
			return
		}
		if prior, ok := sources[pos]; !ok || index < rawSpanCount || prior >= rawSpanCount {
			sources[pos] = index
		}
	})
	spanInfo, covered := calSpans(projected, colCenters, rowCenters)
	data := ToTableData(projected, item.Caption, headers, spanInfo, covered)
	return physical, data, logicalOwnerGeometry(physical, projected, data, spanInfo, covered, sources, sourceSpans)
}

// ToTableData passes the uncovered source cells to the existing TableData
// builder in row order. Keep the original rectangle at the resulting owner
// position, including a span whose OCR text was in a covered column. Neither
// the projected row centers nor the extended annotation bounds are geometry.
func logicalOwnerGeometry(physical, projected [][]pdf.TSRCell, data *entity.TableData, spans map[[2]int][2]int, covered map[[2]int]bool, sources map[[2]int]int, sourceSpans []pdf.TSRCell) ownerGeometry {
	if len(spans) == 0 {
		return nil
	}
	var geometry ownerGeometry
	for r, row := range projected {
		if r >= len(data.Grid) {
			break
		}
		owner := 0
		for c, cell := range row {
			pos := [2]int{r, c}
			if covered[pos] {
				continue
			}
			for owner < len(data.Grid[r]) && data.Grid[r][owner].Covered {
				owner++
			}
			if owner >= len(data.Grid[r]) {
				break
			}
			if _, span := spans[pos]; span {
				// In the structural path the injector identifies the raw
				// span source. The CalSpans fallback already uses raw cells.
				if sources != nil {
					index, ok := sources[pos]
					if !ok {
						owner++
						continue
					}
					cell = sourceSpans[index]
				}
			} else if owner != c && c < len(physical[r]) {
				cell = physical[r][c]
			} else {
				owner++
				continue
			}
			if hasOwnerBounds(cell) {
				if geometry == nil {
					geometry = make(ownerGeometry)
				}
				geometry[[2]int{r, owner}] = cell
			}
			owner++
		}
	}
	return geometry
}

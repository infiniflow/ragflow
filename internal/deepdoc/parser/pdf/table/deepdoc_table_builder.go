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
	"context"
	"image"
	"math"
	"strings"

	pdf "ragflow/internal/deepdoc/parser/pdf/type"
)

// DeepDocTableBuilder implements pdf.TableBuilder for the DeepDoc
// table structure recognition service. Label injection is handled by the
// NewTableBuilderFor factory.
type DeepDocTableBuilder struct {
	doc pdf.DocAnalyzer
}

// NewDeepDocTableBuilder creates a TableBuilder. Labels must be set on the
// underlying client by the caller (see deepdoc.go NewTableBuilderFor).
func NewDeepDocTableBuilder(doc pdf.DocAnalyzer) *DeepDocTableBuilder {
	return &DeepDocTableBuilder{doc: doc}
}
func (b *DeepDocTableBuilder) Name() string { return "deepdoc" }
func (b *DeepDocTableBuilder) DetectCells(ctx context.Context, cropped image.Image) ([]pdf.TSRCell, error) {
	return b.doc.TSR(ctx, cropped)
}

// GroupCells builds a row×column grid from structural cells.
//
// Input: structural cells with labels "table row", "table column",
// "table column header", "table spanning cell".
//
// Algorithm:
//  1. Extract row boundaries from "table row" cells, sort by Y.
//  2. Extract column boundaries from "table column" cells, sort by X.
//  3. Cross-product: grid[r][c].X0/Y0/X1/Y1 = col[c] × row[r].
//  4. Header propagation: rows substantially covered by the header cell get
//     Label = "table column header".
//  5. Span injection: for each "table spanning cell", find the first grid cell
//     whose center falls inside the span bbox. That cell gets the span label
//     and the span's full bbox; the covered cells keep their own geometry.
func (b *DeepDocTableBuilder) GroupCells(cells []pdf.TSRCell) [][]pdf.TSRCell {
	if len(cells) == 0 {
		return nil
	}

	// 1. Collect and sort structural elements.
	cols := tableColumnCells(cells)
	var spans []pdf.TSRCell
	var header *pdf.TSRCell

	for _, c := range cells {
		switch {
		case strings.Contains(strings.ToLower(c.Label), "spanning"):
			spans = append(spans, c)
		case strings.HasSuffix(c.Label, "table column header"):
			h := c
			header = &h
		}
	}

	rows := GridRowBands(cells)
	if len(rows) == 0 {
		return nil
	}

	// 2. If no column cells, synthesize one wide column from row extents.
	if len(cols) == 0 {
		x0 := rows[0].X0
		x1 := rows[0].X1
		cols = []pdf.TSRCell{{X0: x0, Y0: rows[0].Y0, X1: x1, Y1: rows[len(rows)-1].Y1, Label: "table column"}}
	}

	// 3. Cross-product to build grid.
	grid := make([][]pdf.TSRCell, len(rows))
	for r := range rows {
		grid[r] = make([]pdf.TSRCell, len(cols))
		for c := range cols {
			grid[r][c] = pdf.TSRCell{
				X0: cols[c].X0,
				Y0: rows[r].Y0,
				X1: cols[c].X1,
				Y1: rows[r].Y1,
			}
		}
	}

	// 4. Header propagation.
	if header != nil {
		for ri := range rows {
			// Require substantial coverage: a header component that merely
			// touches the next row must not mark it as a header.
			if rowOverlapRatio(rows[ri], *header) >= 0.5 {
				for cj := range grid[ri] {
					grid[ri][cj].Label = "table column header"
				}
			}
		}
	}

	// 5. Span injection on the same deduplicated structural slots used
	// for text annotations and page-local logical table construction.
	rowCenters := make([]float64, len(rows))
	for i, row := range rows {
		rowCenters[i] = (row.Y0 + row.Y1) / 2
	}
	colCenters := make([]float64, len(cols))
	for i, col := range cols {
		colCenters[i] = (col.X0 + col.X1) / 2
	}
	injectSpanningCells(grid, rowCenters, colCenters, spans, nil)
	return grid
}

// injectSpanningCells preserves the original TSR ownership rule: the top-left
// occupied structural slot is the span origin. Its full rectangle is then
// consumed by CalSpans. Row centers may represent OCR fragments within a
// structural row when those fragments must remain individually addressable.
func injectSpanningCells(grid [][]pdf.TSRCell, rowCenters, colCenters []float64, spans []pdf.TSRCell, reportSource func([2]int, int)) {
	for index, sp := range spans {
		firstR, firstC := -1, -1
		for ri, cy := range rowCenters {
			if !spanCoversCenter(sp.Y0, sp.Y1, cy, cy) {
				continue
			}
			for cj, cx := range colCenters {
				if spanCoversCenter(sp.X0, sp.X1, cx, cx) {
					firstR, firstC = ri, cj
					break
				}
			}
			if firstR >= 0 {
				break
			}
		}
		if firstR < 0 {
			continue
		}
		origin := &grid[firstR][firstC]
		origin.X0, origin.X1 = sp.X0, sp.X1
		origin.Y0, origin.Y1 = sp.Y0, sp.Y1
		origin.Label = sp.Label
		if reportSource != nil {
			reportSource([2]int{firstR, firstC}, index)
		}
	}
}

// GridRowBands returns the TSR "table row" lines used to build the grid.
// The header component is handled separately by GroupCells.
func GridRowBands(cells []pdf.TSRCell) []pdf.TSRCell {
	return rowBands(cells, func(label string) bool {
		return strings.HasSuffix(strings.TrimSpace(strings.ToLower(label)), "table row")
	})
}

// AnnotationRowBands returns the TSR row and header lines used for R
// annotation (labels ending in " row" or " header").
func AnnotationRowBands(cells []pdf.TSRCell) []pdf.TSRCell {
	return rowBands(cells, func(label string) bool {
		label = strings.TrimSpace(strings.ToLower(label))
		return strings.HasSuffix(label, " row") || strings.HasSuffix(label, " header")
	})
}

func rowBands(cells []pdf.TSRCell, match func(string) bool) []pdf.TSRCell {
	var rows []pdf.TSRCell
	for _, c := range cells {
		if match(c.Label) {
			rows = append(rows, c)
		}
	}
	SortYFirstly(rows, 10)
	return layoutCleanup(rows, nil, 5, 0.6)
}

// rowOverlapRatio reports the fraction of row's height covered by header.
func rowOverlapRatio(row, header pdf.TSRCell) float64 {
	h := row.Y1 - row.Y0
	if h <= 0 {
		return 0
	}
	top := math.Max(row.Y0, header.Y0)
	btm := math.Min(row.Y1, header.Y1)
	if btm <= top {
		return 0
	}
	return (btm - top) / h
}

// FinalizeGrid returns annotGrid unchanged. The DeepDoc builder folds OCR
// text into the grid inline during processOneTable's box-RC grouping, so
// there is no deferred work to perform here. An EE V/H builder that defers
// the OCR overlay overrides this with the real overlay.
func (b *DeepDocTableBuilder) FinalizeGrid(annotGrid [][]pdf.TSRCell, boxes []pdf.TextBox) [][]pdf.TSRCell {
	return annotGrid
}

// AttachSpanInfo is a no-op for the DeepDoc builder: its TableItem carries
// no builder-specific span geometry. An EE V/H builder overrides this to
// attach V/H span info.
func (b *DeepDocTableBuilder) AttachSpanInfo(item *pdf.TableItem) {}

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

// tsrClient is the narrow table-structure-recognition surface a table builder
// needs. Both the in-process analyzer and the HTTP inference client satisfy
// it; it deliberately excludes DLA/OCR so the builder stays OCR-free.
type tsrClient interface {
	TSR(ctx context.Context, img image.Image) ([]pdf.TSRCell, error)
}

// DeepDocTableBuilder implements the DeepDoc table structure recognition
// service. TSR inference and the whole per-table assembly are private behind
// the single BuildTable entry point.
type DeepDocTableBuilder struct {
	client tsrClient
}

// NewDeepDocTableBuilder creates a TableBuilder. The caller supplies the TSR
// capability by passing the analyzer/client (which retains its TSR method).
func NewDeepDocTableBuilder(client tsrClient) *DeepDocTableBuilder {
	return &DeepDocTableBuilder{client: client}
}

// BuildTable assembles one detected table, folding TSR inference and all
// grouping/grid/annotation steps into a single call.
func (b *DeepDocTableBuilder) BuildTable(ctx context.Context, scale float64, croppedImg image.Image, match pdf.TableMatch, boxes []pdf.TextBox) pdf.TableItem {
	return assembleTable(ctx, scale, croppedImg, match, boxes, b)
}

func (b *DeepDocTableBuilder) detectCells(ctx context.Context, cropped image.Image) ([]pdf.TSRCell, error) {
	if b.client == nil {
		return nil, nil
	}
	return b.client.TSR(ctx, cropped)
}

func (b *DeepDocTableBuilder) rendersOwnHTML() bool { return false }
func (b *DeepDocTableBuilder) finalizeGrid(annotGrid [][]pdf.TSRCell, boxes []pdf.TextBox) [][]pdf.TSRCell {
	return annotGrid
}
func (b *DeepDocTableBuilder) attachSpanInfo(item *pdf.TableItem) {}

// groupCells builds a row×column grid from structural cells.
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
func (b *DeepDocTableBuilder) groupCells(cells []pdf.TSRCell) [][]pdf.TSRCell {
	if len(cells) == 0 {
		return nil
	}

	var cols, spans []pdf.TSRCell
	var header *pdf.TSRCell

	for _, c := range cells {
		switch {
		case strings.HasSuffix(c.Label, "table column"):
			cols = append(cols, c)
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

	SortXFirstly(cols, 10)

	// De-duplicate overlapping column lines.
	cols = layoutCleanup(cols, nil, 5, 0.5)

	if len(cols) == 0 {
		x0 := rows[0].X0
		x1 := rows[0].X1
		cols = []pdf.TSRCell{{X0: x0, Y0: rows[0].Y0, X1: x1, Y1: rows[len(rows)-1].Y1, Label: "table column"}}
	}

	grid := newGridFromBands(rows, cols)

	if header != nil {
		for ri := range rows {
			if rowOverlapRatio(rows[ri], *header) >= 0.5 {
				for cj := range grid[ri] {
					grid[ri][cj].Label = "table column header"
				}
			}
		}
	}

	for _, sp := range spans {
		firstR, firstC := -1, -1
		for ri := range grid {
			cy := (rows[ri].Y0 + rows[ri].Y1) / 2
			if cy < sp.Y0 || cy > sp.Y1 {
				continue
			}
			for cj := range grid[ri] {
				cx := (cols[cj].X0 + cols[cj].X1) / 2
				if cx >= sp.X0 && cx <= sp.X1 {
					if firstR == -1 || ri < firstR || (ri == firstR && cj < firstC) {
						firstR, firstC = ri, cj
					}
				}
			}
		}
		if firstR == -1 {
			continue
		}
		grid[firstR][firstC].X0 = sp.X0
		grid[firstR][firstC].Y0 = sp.Y0
		grid[firstR][firstC].X1 = sp.X1
		grid[firstR][firstC].Y1 = sp.Y1
		grid[firstR][firstC].Label = sp.Label
	}

	return grid
}

// newGridFromBands gives one empty cell for each crossing of a row and a column.
func newGridFromBands(rows, cols []pdf.TSRCell) [][]pdf.TSRCell {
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
	return grid
}

// GridRowBands returns the TSR "table row" lines used to build the grid.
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

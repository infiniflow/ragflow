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
	pdf "ragflow/internal/deepdoc/parser/pdf/type"
	"strings"
	"testing"
)

func TestDeepDocTableBuildService_GroupCells_Basic4x5(t *testing.T) {
	b := &DeepDocTableBuilder{}

	cells := buildOSSCells(4, 5, 0, 0, 500, 200)
	grid := b.groupCells(cells)

	if len(grid) != 4 {
		t.Fatalf("expected 4 rows, got %d", len(grid))
	}
	for i, row := range grid {
		if len(row) != 5 {
			t.Fatalf("row %d: expected 5 cols, got %d", i, len(row))
		}
	}
}

func TestDeepDocTableBuildService_GroupCells_Coords(t *testing.T) {
	b := &DeepDocTableBuilder{}

	cells := buildOSSCells(2, 2, 0, 0, 200, 100)
	grid := b.groupCells(cells)

	// grid[0][0] = row[0] × col[0]
	if grid[0][0].X0 != 0 || grid[0][0].Y0 != 0 {
		t.Errorf("grid[0][0] pos: got (%.0f,%.0f), want (0,0)", grid[0][0].X0, grid[0][0].Y0)
	}
	if grid[0][0].X1 != 100 || grid[0][0].Y1 != 50 {
		t.Errorf("grid[0][0] size: got (%.0f,%.0f), want (100,50)", grid[0][0].X1, grid[0][0].Y1)
	}

	// grid[1][1] = row[1] × col[1]
	if grid[1][1].X0 != 100 || grid[1][1].Y0 != 50 {
		t.Errorf("grid[1][1] pos: got (%.0f,%.0f), want (100,50)", grid[1][1].X0, grid[1][1].Y0)
	}
	if grid[1][1].X1 != 200 || grid[1][1].Y1 != 100 {
		t.Errorf("grid[1][1] size: got (%.0f,%.0f), want (200,100)", grid[1][1].X1, grid[1][1].Y1)
	}
}

func TestDeepDocTableBuildService_GroupCells_HeaderPropagation(t *testing.T) {
	b := &DeepDocTableBuilder{}

	// 3 rows: header(Y=0-50) should map to row 0
	cells := []pdf.TSRCell{
		{X0: 0, Y0: 0, X1: 200, Y1: 150, Label: "table"},
		{X0: 0, Y0: 0, X1: 200, Y1: 50, Label: "table row"},
		{X0: 0, Y0: 50, X1: 200, Y1: 100, Label: "table row"},
		{X0: 0, Y0: 100, X1: 200, Y1: 150, Label: "table row"},
		{X0: 0, Y0: 0, X1: 100, Y1: 150, Label: "table column"},
		{X0: 100, Y0: 0, X1: 200, Y1: 150, Label: "table column"},
		{X0: 0, Y0: 0, X1: 200, Y1: 50, Label: "table column header"},
	}

	grid := b.groupCells(cells)
	if len(grid) != 3 {
		t.Fatalf("expected 3 rows, got %d", len(grid))
	}

	// Row 0 should have header labels.
	for c := range grid[0] {
		if grid[0][c].Label != "table column header" {
			t.Errorf("grid[0][%d].Label = %q, want 'table column header'", c, grid[0][c].Label)
		}
	}

	// Row 1 should have empty labels (data rows).
	for c := range grid[1] {
		if grid[1][c].Label != "" {
			t.Errorf("grid[1][%d].Label = %q, want empty", c, grid[1][c].Label)
		}
	}
}

func TestDeepDocTableBuildService_HeaderPropagationIgnoresTouchingDataRow(t *testing.T) {
	b := &DeepDocTableBuilder{}

	// The header box ends at 50.2 while the first data row starts at 50.0.
	// The old any-overlap check marked that data row as a header too.
	cells := []pdf.TSRCell{
		{X0: 0, Y0: 0, X1: 200, Y1: 150, Label: "table"},
		{X0: 0, Y0: 0, X1: 200, Y1: 50, Label: "table row"},
		{X0: 0, Y0: 50, X1: 200, Y1: 100, Label: "table row"},
		{X0: 0, Y0: 100, X1: 200, Y1: 150, Label: "table row"},
		{X0: 0, Y0: 0, X1: 100, Y1: 150, Label: "table column"},
		{X0: 100, Y0: 0, X1: 200, Y1: 150, Label: "table column"},
		{X0: 0, Y0: 0, X1: 200, Y1: 50.2, Label: "table column header"},
	}

	grid := b.groupCells(cells)

	if len(grid) != 3 {
		t.Fatalf("expected 3 rows, got %d", len(grid))
	}
	if grid[0][0].Label != "table column header" {
		t.Errorf("row 0 label = %q, want table column header", grid[0][0].Label)
	}
	if grid[1][0].Label != "" {
		t.Errorf("row 1 (data, only touching the header by 0.2px) label = %q, want empty", grid[1][0].Label)
	}
}

func TestDeepDocTableBuildService_SpanInjectionUsesRawRowCenters(t *testing.T) {
	b := &DeepDocTableBuilder{}

	// Row 0 carries a column-spanning header and a 3-row vertical span in
	// column 0. Extending grid[0][0] to y=0..150 first makes its centre
	// (75) fall outside the 0..50 column span; the old code derived the row
	// centre from grid[ri][0] and silently dropped the colspan.
	cells := []pdf.TSRCell{
		{X0: 0, Y0: 0, X1: 300, Y1: 150, Label: "table"},
		{X0: 0, Y0: 0, X1: 300, Y1: 50, Label: "table row"},
		{X0: 0, Y0: 50, X1: 300, Y1: 100, Label: "table row"},
		{X0: 0, Y0: 100, X1: 300, Y1: 150, Label: "table row"},
		{X0: 0, Y0: 0, X1: 100, Y1: 150, Label: "table column"},
		{X0: 100, Y0: 0, X1: 200, Y1: 150, Label: "table column"},
		{X0: 200, Y0: 0, X1: 300, Y1: 150, Label: "table column"},
		// rowspan in column 0, listed before the colspan on purpose
		{X0: 0, Y0: 0, X1: 100, Y1: 150, Label: "table spanning cell"},
		// colspan across columns 1-2 in row 0
		{X0: 100, Y0: 0, X1: 300, Y1: 50, Label: "table spanning cell"},
	}

	grid := b.groupCells(cells)

	if len(grid) != 3 || len(grid[0]) != 3 {
		t.Fatalf("expected 3×3 grid, got %d×%d", len(grid), len(grid[0]))
	}
	if !strings.Contains(grid[0][1].Label, "spanning") {
		t.Errorf("colspan at [0,1] was dropped: label = %q (grid row0 labels: %q/%q/%q)",
			grid[0][1].Label, grid[0][0].Label, grid[0][1].Label, grid[0][2].Label)
	}
	if grid[0][1].X0 != 100 || grid[0][1].X1 != 300 {
		t.Errorf("colspan bbox = (%.0f,%.0f), want (100,300)", grid[0][1].X0, grid[0][1].X1)
	}
}

func TestDeepDocTableBuildService_GroupCells_SpanInjection(t *testing.T) {
	b := &DeepDocTableBuilder{}

	// 2×3 table, spanning cell covers cols 0-1 in row 0
	cells := []pdf.TSRCell{
		{X0: 0, Y0: 0, X1: 300, Y1: 100, Label: "table"},
		{X0: 0, Y0: 0, X1: 300, Y1: 50, Label: "table row"},
		{X0: 0, Y0: 50, X1: 300, Y1: 100, Label: "table row"},
		{X0: 0, Y0: 0, X1: 100, Y1: 100, Label: "table column"},
		{X0: 100, Y0: 0, X1: 200, Y1: 100, Label: "table column"},
		{X0: 200, Y0: 0, X1: 300, Y1: 100, Label: "table column"},
		{X0: 0, Y0: 0, X1: 200, Y1: 50, Label: "table spanning cell"},
	}

	grid := b.groupCells(cells)
	if len(grid) != 2 || len(grid[0]) != 3 {
		t.Fatalf("expected 2×3 grid, got %d×%d", len(grid), len(grid[0]))
	}

	// The spanning cell at [0,0] should have Label "table spanning cell"
	// and its bbox should cover the full span (X=0-200).
	spanCell := grid[0][0]
	if !strings.Contains(strings.ToLower(spanCell.Label), "spanning") {
		t.Errorf("grid[0][0].Label = %q, want label containing 'spanning'", spanCell.Label)
	}
	if spanCell.X0 != 0 || spanCell.X1 != 200 {
		t.Errorf("grid[0][0] X range = (%.0f,%.0f), want (0,200)", spanCell.X0, spanCell.X1)
	}

	// grid[0][1] is covered by the span but keeps its own row×col bbox.
	// Python keeps every covered cell's geometry — construct_table folds
	// covered text into the span cell only at render time (__cal_spans), so
	// zeroing the bbox here would starve the covered cell of box text and
	// make downstream orphan-row/column cleanup drop the row/column
	// (dell/prodeploy real-PDF parity gap).
	if isZeroCell(grid[0][1]) {
		t.Errorf("grid[0][1] must keep its row×col bbox (covered by span), got zero bbox")
	}
	if grid[0][1].X0 != 100 || grid[0][1].Y0 != 0 || grid[0][1].X1 != 200 || grid[0][1].Y1 != 50 {
		t.Errorf("grid[0][1] bbox = (%.0f,%.0f,%.0f,%.0f), want (100,0,200,50)",
			grid[0][1].X0, grid[0][1].Y0, grid[0][1].X1, grid[0][1].Y1)
	}

	// grid[0][2] should be normal (not covered by span).
	if isZeroCell(grid[0][2]) {
		t.Error("grid[0][2] should NOT be covered")
	}
}

func TestDeepDocTableBuildService_GroupCells_IrregularSize(t *testing.T) {
	b := &DeepDocTableBuilder{}
	cells := buildOSSCells(3, 2, 0, 0, 200, 120)
	grid := b.groupCells(cells)

	if len(grid) != 3 {
		t.Fatalf("expected 3 rows, got %d", len(grid))
	}
	if len(grid[0]) != 2 {
		t.Fatalf("expected 2 cols, got %d", len(grid[0]))
	}
}

func TestDeepDocTableBuildService_GroupCells_EmptyInput(t *testing.T) {
	b := &DeepDocTableBuilder{}
	grid := b.groupCells(nil)
	if len(grid) != 0 {
		t.Errorf("expected empty grid, got %d rows", len(grid))
	}
}

func TestDeepDocTableBuildService_GroupCells_NoRows(t *testing.T) {
	b := &DeepDocTableBuilder{}
	// Only a "table" cell, no row cells.
	cells := []pdf.TSRCell{
		{X0: 0, Y0: 0, X1: 500, Y1: 200, Label: "table"},
	}
	grid := b.groupCells(cells)
	if len(grid) != 0 {
		t.Errorf("expected empty grid without row cells, got %d rows", len(grid))
	}
}

func TestDeepDocTableBuildService_GroupCells_SpanOriginIsTopLeft(t *testing.T) {
	b := &DeepDocTableBuilder{}

	// 3×3 table. Span bbox covers columns {1,2} and rows {1,2} but does
	// NOT touch column 0 or row 0, so the span origin must be the
	// top-left of the *covered* rectangle, i.e. grid[1][1] — never an
	// arbitrary covered cell and never the grid's own corner (0,0).
	//
	// This guards the invariant CalSpans relies on: the labelled origin
	// equals the covered rectangle's top-left, otherwise colspan/rowspan
	// and the `covered` (hidden) map diverge and the rendered HTML breaks.
	cells := []pdf.TSRCell{
		{X0: 0, Y0: 0, X1: 300, Y1: 150, Label: "table"},
		// rows: 0-50, 50-100, 100-150  (centers 25, 75, 125)
		{X0: 0, Y0: 0, X1: 300, Y1: 50, Label: "table row"},
		{X0: 0, Y0: 50, X1: 300, Y1: 100, Label: "table row"},
		{X0: 0, Y0: 100, X1: 300, Y1: 150, Label: "table row"},
		// cols: 0-100, 100-200, 200-300  (centers 50, 150, 250)
		{X0: 0, Y0: 0, X1: 100, Y1: 150, Label: "table column"},
		{X0: 100, Y0: 0, X1: 200, Y1: 150, Label: "table column"},
		{X0: 200, Y0: 0, X1: 300, Y1: 150, Label: "table column"},
		// span bbox X∈[120,280] Y∈[60,140] → covers cols {1,2}, rows {1,2}
		{X0: 120, Y0: 60, X1: 280, Y1: 140, Label: "table spanning cell"},
	}

	grid := b.groupCells(cells)
	if len(grid) != 3 || len(grid[0]) != 3 {
		t.Fatalf("expected 3×3 grid, got %d×%d", len(grid), len(grid[0]))
	}

	// Exactly one spanning-labelled cell, and it must be [1][1].
	spanCount := 0
	for r := range grid {
		for c := range grid[r] {
			if strings.Contains(strings.ToLower(grid[r][c].Label), "spanning") {
				spanCount++
				if r != 1 || c != 1 {
					t.Errorf("span origin at [%d][%d], want [1][1] (top-left of covered)", r, c)
				}
			}
		}
	}
	if spanCount != 1 {
		t.Fatalf("expected exactly 1 spanning-labelled cell, got %d", spanCount)
	}

	// The origin keeps the span's full bbox.
	o := grid[1][1]
	if o.X0 != 120 || o.X1 != 280 || o.Y0 != 60 || o.Y1 != 140 {
		t.Errorf("origin bbox = (%.0f,%.0f,%.0f,%.0f), want (120,60,280,140)",
			o.X0, o.Y0, o.X1, o.Y1)
	}

	// grid[0][0] is outside the span → must NOT be labelled spanning.
	if strings.Contains(strings.ToLower(grid[0][0].Label), "spanning") {
		t.Error("grid[0][0] is outside the span but got 'spanning' label")
	}

	// Covered cells ([1][2],[2][1],[2][2]) keep their own row×col bbox.
	for _, pos := range [][2]int{{1, 2}, {2, 1}, {2, 2}} {
		if isZeroCell(grid[pos[0]][pos[1]]) {
			t.Errorf("grid[%d][%d] must keep its own bbox (covered, not zeroed)", pos[0], pos[1])
		}
	}
}

func TestDeepDocTableBuildService_GroupCells_NoColumns(t *testing.T) {
	b := &DeepDocTableBuilder{}
	// Table + rows but no column cells → each row gets 1 wide column.
	cells := []pdf.TSRCell{
		{X0: 0, Y0: 0, X1: 500, Y1: 100, Label: "table"},
		{X0: 0, Y0: 0, X1: 500, Y1: 50, Label: "table row"},
		{X0: 0, Y0: 50, X1: 500, Y1: 100, Label: "table row"},
	}
	grid := b.groupCells(cells)
	if len(grid) != 2 {
		t.Fatalf("expected 2 rows, got %d", len(grid))
	}
	if len(grid[0]) != 1 {
		t.Errorf("expected 1 col (default wide column), got %d", len(grid[0]))
	}
}

// ── helpers ──────────────────────────────────────────────────────────

// buildOSSCells constructs a set of OSS-style structural cells for
// an R×C table with the given overall bounding box.
func buildOSSCells(rows, cols int, x0, y0, x1, y1 float64) []pdf.TSRCell {
	rowH := (y1 - y0) / float64(rows)
	colW := (x1 - x0) / float64(cols)

	cells := []pdf.TSRCell{
		{X0: x0, Y0: y0, X1: x1, Y1: y1, Label: "table"},
	}

	for r := 0; r < rows; r++ {
		cells = append(cells, pdf.TSRCell{
			X0: x0, Y0: y0 + float64(r)*rowH,
			X1: x1, Y1: y0 + float64(r+1)*rowH,
			Label: "table row",
		})
	}
	for c := 0; c < cols; c++ {
		cells = append(cells, pdf.TSRCell{
			X0: x0 + float64(c)*colW, Y0: y0,
			X1: x0 + float64(c+1)*colW, Y1: y1,
			Label: "table column",
		})
	}

	return cells
}

// isZeroCell reports whether a cell has its bbox zeroed (covered by a span).
func isZeroCell(c pdf.TSRCell) bool {
	return c.X0 == 0 && c.Y0 == 0 && c.X1 == 0 && c.Y1 == 0
}

// hasLabel reports whether any cell in a row has a label containing substr.
func hasLabel(row []pdf.TSRCell, substr string) bool {
	for _, c := range row {
		if strings.Contains(strings.ToLower(c.Label), strings.ToLower(substr)) {
			return true
		}
	}
	return false
}

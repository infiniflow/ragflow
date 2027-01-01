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
	"image/color"
	"testing"

	pdf "ragflow/internal/deepdoc/parser/pdf/type"
	doctype "ragflow/internal/deepdoc/parser/type"
)

// continuationAssembler returns a fixed TSR result and reuses the OSS builder
// for grouping, so the assembled item reflects the real grid path.
type continuationAssembler struct {
	cells   []pdf.TSRCell
	builder *DeepDocTableBuilder
}

func (a *continuationAssembler) detectCells(context.Context, image.Image) ([]pdf.TSRCell, error) {
	return a.cells, nil
}

func (a *continuationAssembler) groupCells(cells []pdf.TSRCell) [][]pdf.TSRCell {
	return a.builder.groupCells(cells)
}

func (a *continuationAssembler) finalizeGrid(grid [][]pdf.TSRCell, _ []pdf.TextBox) [][]pdf.TSRCell {
	return grid
}

func (a *continuationAssembler) attachSpanInfo(*pdf.TableItem) {}
func (a *continuationAssembler) rendersOwnHTML() bool          { return false }

// TestAssembleTableMergesContinuationRows guards the wiring: the phantom-row
// merge has to run inside assembleTable, before the grid and the item's cells
// are built, or a cross-page continuation keeps one grid row per wrapped text
// line (issue #18569). The page image here is blank, so no horizontal rule is
// found and the pass decides on cell geometry and text alone. The continuation
// flag is what the page orchestrator stamps for a table at the top of a page
// after the first.
func TestAssembleTableMergesContinuationRows(t *testing.T) {
	cells, boxes := realAssetPage13()
	if got := len(GridRowBands(cells)); got != 15 {
		t.Fatalf("precondition: expected 15 TSR row bands, got %d", got)
	}

	a := &continuationAssembler{cells: cells, builder: &DeepDocTableBuilder{}}
	match := pdf.TableMatch{Region: pdf.DLARegion{X0: 0, Y0: 0, X1: 600, Y1: 3000}}
	for i := range boxes {
		match.BoxIdx = append(match.BoxIdx, i)
	}
	page := image.NewRGBA(image.Rect(0, 0, 600, 3000))
	for i := range page.Pix {
		page.Pix[i] = 0xff
	}

	item := assembleTable(doctype.WithTableContinuation(context.Background(), true), 1, page, match, boxes, a)

	if got := len(GridRowBands(item.Cells)); got != 5 {
		t.Fatalf("assembled table kept phantom rows: got %d row bands, want 5", got)
	}
	// The merge has to land before the grid is built and before the boxes are
	// annotated, not only on the item's cell list.
	if got := len(item.Grid); got != 5 {
		t.Fatalf("grid was built from unmerged cells: got %d rows, want 5", got)
	}
	maxR := -1
	for _, b := range boxes {
		if b.R > maxR {
			maxR = b.R
		}
	}
	if maxR != 4 {
		t.Fatalf("box annotations kept phantom rows: highest R is %d, want 4", maxR)
	}

	// Control: without the continuation flag the same table is assembled
	// exactly as it is on main, one grid row per TSR component.
	ordinary := assembleTable(context.Background(), 1, page, match, boxes, a)
	if got := len(GridRowBands(ordinary.Cells)); got != 15 {
		t.Fatalf("ordinary table changed: got %d row bands, want the 15 TSR components untouched", got)
	}
}

// TestMergeContinuationRowsSkipsRotatedCrops pins the rotation guard. The
// cells are rotated back into the page frame before the merge, so a corrected
// crop carries no upright row bands: a quarter turn runs them as vertical
// strips, and a half turn leaves the rendered rules and the text mirrored,
// which the separator scan cannot read. The compact three-row fixture is the
// case that would collapse without the guard, because its rows are only kept
// apart by a rendered rule.
func TestMergeContinuationRowsSkipsRotatedCrops(t *testing.T) {
	a := &continuationAssembler{builder: &DeepDocTableBuilder{}}
	compact := contCells()
	compactBoxes := contBoxes()
	// Blank paper: no rule to read, which is what a rotated crop leaves the
	// separator scan with. Without the guard these compact rows collapse.
	blank := image.NewRGBA(image.Rect(0, 0, 600, 3000))
	for i := range blank.Pix {
		blank.Pix[i] = 0xff
	}

	for _, angle := range []int{90, 180, 270} {
		rot := doctype.TableRotation{Angle: angle, OrigW: 600, OrigH: 3000}
		got := mergeContinuationRows(compact, compactBoxes, blank, rot, true, a)
		if bands := len(GridRowBands(got)); bands != 3 {
			t.Fatalf("angle %d: row bands changed to %d, want the 3 TSR bands untouched", angle, bands)
		}
	}

	// Control one: the same compact fixture upright keeps its three rows when
	// the rendered rule is there, because a rule always keeps the boundary.
	ruled := ruledPage(600, 3000, []int{20, 40, 60, 80})
	if bands := len(GridRowBands(mergeContinuationRows(compact, compactBoxes, ruled, doctype.TableRotation{}, true, a))); bands != 3 {
		t.Fatalf("upright ruled crop: row bands %d, want 3", bands)
	}

	// Control two: the upright real page still merges its phantom rows.
	cells, boxes := realAssetPage13()
	if bands := len(GridRowBands(mergeContinuationRows(cells, boxes, blank, doctype.TableRotation{}, true, a))); bands != 5 {
		t.Fatalf("upright real page: row bands %d, want 5", bands)
	}
}

// ruledPage is a white page with a dark horizontal rule at each y in rules.
func ruledPage(w, h int, rules []int) *image.RGBA {
	page := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := range page.Pix {
		page.Pix[i] = 0xff
	}
	for _, y := range rules {
		for dy := -2; dy <= 2; dy++ {
			for x := 0; x < 300; x++ {
				page.Set(x, y+dy, color.RGBA{A: 0xff})
			}
		}
	}
	return page
}

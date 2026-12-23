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
	"testing"

	pdf "ragflow/internal/deepdoc/parser/pdf/type"
)

func contCells() []pdf.TSRCell {
	return []pdf.TSRCell{
		{X0: 0, Y0: 0, X1: 100, Y1: 20, Label: "table column"},
		{X0: 100, Y0: 0, X1: 200, Y1: 20, Label: "table column"},
		{X0: 200, Y0: 0, X1: 300, Y1: 20, Label: "table column"},

		{X0: 0, Y0: 20, X1: 300, Y1: 40, Label: "table row"},
		{X0: 0, Y0: 40, X1: 300, Y1: 60, Label: "table row"},
		{X0: 0, Y0: 60, X1: 300, Y1: 80, Label: "table row"},
	}
}

// TestMergeContinuationRowComponents_OrdinaryTableUnchanged is the negative
// control: a table whose rows each start a new label and new cells keeps every
// boundary, so the pass returns the same number of row components.
func TestMergeContinuationRowComponents_OrdinaryTableUnchanged(t *testing.T) {
	cells := contCells()
	boxes := []pdf.TextBox{
		{X0: 2, X1: 98, Top: 22, Bottom: 38, Text: "United States"},
		{X0: 102, X1: 198, Top: 22, Bottom: 38, Text: "1200.00"},
		{X0: 202, X1: 298, Top: 22, Bottom: 38, Text: "Standard terms apply."},

		{X0: 2, X1: 98, Top: 42, Bottom: 58, Text: "Canada"},
		{X0: 102, X1: 198, Top: 42, Bottom: 58, Text: "1237.00"},
		{X0: 202, X1: 298, Top: 42, Bottom: 58, Text: "No material change."},

		{X0: 2, X1: 98, Top: 62, Bottom: 78, Text: "Mexico"},
		{X0: 102, X1: 198, Top: 62, Bottom: 78, Text: "1274.00"},
		{X0: 202, X1: 298, Top: 62, Bottom: 78, Text: "Rates unchanged."},
	}

	// Compact one-line rows are geometrically indistinguishable from a wrapped
	// paragraph, so the rendered rule is what keeps them apart.
	separator := func(prev, cur pdf.TSRCell) bool { return true }
	out := MergeContinuationRowComponents(cells, boxes, separator)
	if got, want := len(rowComponents(out)), len(rowComponents(cells)); got != want {
		t.Fatalf("ordinary table rows changed: got %d, want %d", got, want)
	}
}

// TestMergeContinuationRowComponents_TooFewBoxesUnchanged pins the guard: a
// table region with fewer than three text boxes is returned untouched.
func TestMergeContinuationRowComponents_TooFewBoxesUnchanged(t *testing.T) {
	cells := contCells()
	boxes := []pdf.TextBox{
		{X0: 2, X1: 98, Top: 22, Bottom: 38, Text: "United States"},
		{X0: 102, X1: 198, Top: 22, Bottom: 38, Text: "1200.00"},
	}

	out := MergeContinuationRowComponents(cells, boxes, nil)
	if got, want := len(rowComponents(out)), len(rowComponents(cells)); got != want {
		t.Fatalf("rows changed with too few boxes: got %d, want %d", got, want)
	}
}

// TestMergeContinuationRowComponents_NoColumnsUnchanged pins the second guard:
// without TSR column components there is no way to tell a wrapped cell from a
// new row, so the cells come back untouched.
func TestMergeContinuationRowComponents_NoColumnsUnchanged(t *testing.T) {
	cells := []pdf.TSRCell{
		{X0: 0, Y0: 20, X1: 300, Y1: 40, Label: "table row"},
		{X0: 0, Y0: 40, X1: 300, Y1: 60, Label: "table row"},
		{X0: 0, Y0: 60, X1: 300, Y1: 80, Label: "table row"},
	}
	boxes := []pdf.TextBox{
		{X0: 2, X1: 98, Top: 22, Bottom: 38, Text: "a"},
		{X0: 102, X1: 198, Top: 42, Bottom: 58, Text: "b"},
		{X0: 202, X1: 298, Top: 62, Bottom: 78, Text: "c"},
	}

	out := MergeContinuationRowComponents(cells, boxes, nil)
	if got, want := len(rowComponents(out)), len(rowComponents(cells)); got != want {
		t.Fatalf("rows changed without columns: got %d, want %d", got, want)
	}
}

func rowComponents(cells []pdf.TSRCell) []pdf.TSRCell {
	var rows []pdf.TSRCell
	for _, c := range cells {
		if isRowBandLabel(c.Label) {
			rows = append(rows, c)
		}
	}
	return rows
}

// TestMergeContinuationRowComponents_KeepsHeaderComponents pins that the
// column-header and projected-row-header regions are not treated as row bands:
// the grid builder consumes them separately, so folding one into a data row
// would drop the header from the cell list.
func TestMergeContinuationRowComponents_KeepsHeaderComponents(t *testing.T) {
	header := pdf.TSRCell{X0: 0, Y0: 0, X1: 300, Y1: 20, Label: "table column header"}
	projected := pdf.TSRCell{X0: 0, Y0: 20, X1: 60, Y1: 40, Label: "table projected row header"}
	cells := append([]pdf.TSRCell{header, projected}, contCells()...)
	boxes := []pdf.TextBox{
		{X0: 2, X1: 98, Top: 22, Bottom: 38, Text: "United States"},
		{X0: 102, X1: 198, Top: 22, Bottom: 38, Text: "1200.00"},
		{X0: 202, X1: 298, Top: 22, Bottom: 38, Text: "Standard terms apply."},
		{X0: 2, X1: 98, Top: 42, Bottom: 58, Text: "Canada"},
		{X0: 102, X1: 198, Top: 42, Bottom: 58, Text: "1237.00"},
		{X0: 202, X1: 298, Top: 42, Bottom: 58, Text: "No material change."},
	}

	out := MergeContinuationRowComponents(cells, boxes, nil)
	var gotHeader, gotProjected *pdf.TSRCell
	for i := range out {
		switch out[i].Label {
		case "table column header":
			gotHeader = &out[i]
		case "table projected row header":
			gotProjected = &out[i]
		}
	}
	if gotHeader == nil {
		t.Fatal("column header component lost")
	}
	if gotProjected == nil {
		t.Fatal("projected row header component lost")
	}
	// The components must come back unchanged, not merely present: a merge
	// that absorbed a header into a data row would leave its label behind but
	// stretch its box.
	if *gotHeader != header {
		t.Fatalf("column header changed: got %+v, want %+v", *gotHeader, header)
	}
	if *gotProjected != projected {
		t.Fatalf("projected row header changed: got %+v, want %+v", *gotProjected, projected)
	}
}

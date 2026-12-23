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
	"testing"

	pdf "ragflow/internal/deepdoc/parser/pdf/type"
)

// hookAssembler injects observable side effects through the private hooks:
// finalizeGrid returns a sentinel grid, attachSpanInfo stamps Caption.
type hookAssembler struct {
	sentinel [][]pdf.TSRCell
}

func (a *hookAssembler) detectCells(context.Context, image.Image) ([]pdf.TSRCell, error) {
	return []pdf.TSRCell{{X0: 0, Y0: 0, X1: 10, Y1: 10, Label: "table row"}}, nil
}
func (a *hookAssembler) groupCells([]pdf.TSRCell) [][]pdf.TSRCell { return a.sentinel }
func (a *hookAssembler) finalizeGrid([][]pdf.TSRCell, []pdf.TextBox) [][]pdf.TSRCell {
	return a.sentinel
}
func (a *hookAssembler) attachSpanInfo(item *pdf.TableItem) { item.Caption = "ATTACHED" }
func (a *hookAssembler) rendersOwnHTML() bool               { return false }

// TestAssembleTableAppliesHooks guards the OSS builder hook chain end-to-end:
// the grid returned by finalizeGrid and the mutation made by attachSpanInfo
// must both land on the assembled item. This replaces the deleted structural
// test with behaviour assertions (observable item state, not call counts).
func TestAssembleTableAppliesHooks(t *testing.T) {
	sentinel := [][]pdf.TSRCell{{{Text: "FINALIZED"}}}
	a := &hookAssembler{sentinel: sentinel}
	match := pdf.TableMatch{Region: pdf.DLARegion{X0: 0, Y0: 0, X1: 100, Y1: 100}, BoxIdx: nil}

	item := assembleTable(context.Background(), 1, image.NewRGBA(image.Rect(0, 0, 100, 100)), match, nil, a)

	if len(item.Grid) != 1 || len(item.Grid[0]) != 1 || item.Grid[0][0].Text != "FINALIZED" {
		t.Errorf("item.Grid = %v, want the finalizeGrid sentinel", item.Grid)
	}
	if item.Caption != "ATTACHED" {
		t.Errorf("item.Caption = %q, want ATTACHED (attachSpanInfo side effect)", item.Caption)
	}
}

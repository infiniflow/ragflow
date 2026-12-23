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
	"time"

	pdf "ragflow/internal/deepdoc/parser/pdf/type"
	doctype "ragflow/internal/deepdoc/parser/type"
)

type panicTableAssembler struct{}

func (*panicTableAssembler) detectCells(context.Context, image.Image) ([]pdf.TSRCell, error) {
	panic("detectCells panicked")
}
func (*panicTableAssembler) groupCells([]pdf.TSRCell) [][]pdf.TSRCell { return nil }
func (*panicTableAssembler) finalizeGrid(g [][]pdf.TSRCell, _ []pdf.TextBox) [][]pdf.TSRCell {
	return g
}
func (*panicTableAssembler) attachSpanInfo(*pdf.TableItem) {}
func (*panicTableAssembler) rendersOwnHTML() bool          { return false }

// T4: a panic inside detectCells (recovered by the worker pool) must still
// return the process-wide inference permit.
func TestAssembleTableReleasesInferenceOnPanic(t *testing.T) {
	setupTableGate(t)
	var recovered any
	func() {
		defer func() { recovered = recover() }()
		match := pdf.TableMatch{Region: pdf.DLARegion{X0: 0, Y0: 0, X1: 10, Y1: 10}}
		assembleTable(context.Background(), 1, image.NewRGBA(image.Rect(0, 0, 10, 10)), match, nil, &panicTableAssembler{})
	}()
	if recovered == nil {
		t.Fatal("expected detectCells panic to propagate out of assembleTable")
	}
	probeCtx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if err := doctype.AcquireInference(probeCtx); err != nil {
		t.Fatalf("inference permit leaked after panic: %v", err)
	}
	doctype.ReleaseInference()
}

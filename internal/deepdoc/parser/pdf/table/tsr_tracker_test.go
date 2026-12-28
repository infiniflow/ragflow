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
	doctype "ragflow/internal/deepdoc/parser/type"
)

// trackerAssembler records whether the TSR span was active while detectCells
// ran, by observing the tracker's finish callback from inside detectCells.
type trackerAssembler struct {
	finishPtr *bool
	spanOps   []string
}

func (a *trackerAssembler) detectCells(context.Context, image.Image) ([]pdf.TSRCell, error) {
	// If the span is open, finish has not been called yet.
	if a.finishPtr != nil && !*a.finishPtr {
		a.spanOps = append(a.spanOps, "detect-active")
	} else {
		a.spanOps = append(a.spanOps, "detect-inactive")
	}
	return nil, nil
}
func (a *trackerAssembler) groupCells([]pdf.TSRCell) [][]pdf.TSRCell { return nil }
func (a *trackerAssembler) finalizeGrid(g [][]pdf.TSRCell, _ []pdf.TextBox) [][]pdf.TSRCell {
	if a.finishPtr != nil && *a.finishPtr {
		a.spanOps = append(a.spanOps, "post-processing")
	} else {
		a.spanOps = append(a.spanOps, "post-processing-span-open")
	}
	return g
}
func (a *trackerAssembler) attachSpanInfo(*pdf.TableItem) {}
func (a *trackerAssembler) rendersOwnHTML() bool          { return false }

// TestAssembleTableTSRSpanTiming is the RED test for R2': the TSR model-call
// span must be opened before detectCells and closed before table post-processing
// begins (within the inference permit). A naive implementation that never calls
// the tracker, or that closes it only when assembleTable returns, fails here.
func TestAssembleTableTSRSpanTiming(t *testing.T) {
	finishCalled := false
	a := &trackerAssembler{finishPtr: &finishCalled}
	tracker := func(op string) func() {
		if op != "TSR" {
			t.Errorf("tracker op = %q, want TSR", op)
		}
		a.spanOps = append(a.spanOps, "start")
		return func() {
			finishCalled = true
			a.spanOps = append(a.spanOps, "finish")
		}
	}
	ctx := doctype.WithModelCallTracker(context.Background(), tracker)
	match := pdf.TableMatch{Region: pdf.DLARegion{X0: 0, Y0: 0, X1: 10, Y1: 10}}

	assembleTable(ctx, 1, image.NewRGBA(image.Rect(0, 0, 10, 10)), match, nil, a)

	if !finishCalled {
		t.Fatal("TSR span finish was never called")
	}
	if len(a.spanOps) != 4 || a.spanOps[0] != "start" || a.spanOps[1] != "detect-active" ||
		a.spanOps[2] != "finish" || a.spanOps[3] != "post-processing" {
		t.Errorf("span event order = %v, want [start detect-active finish post-processing]", a.spanOps)
	}
}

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

type probePostProcessAssembler struct {
	t         *testing.T
	finishPtr *bool
	detectErr error
	probed    bool
}

func (a *probePostProcessAssembler) detectCells(context.Context, image.Image) ([]pdf.TSRCell, error) {
	return nil, a.detectErr
}
func (a *probePostProcessAssembler) groupCells([]pdf.TSRCell) [][]pdf.TSRCell { return nil }
func (a *probePostProcessAssembler) finalizeGrid(g [][]pdf.TSRCell, _ []pdf.TextBox) [][]pdf.TSRCell {
	a.probed = true
	probeCtx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if err := doctype.AcquireInference(probeCtx); err != nil {
		a.t.Errorf("inference permit still held during table post-processing: %v", err)
	} else {
		doctype.ReleaseInference()
	}
	if a.finishPtr != nil && !*a.finishPtr {
		a.t.Error("TSR span still open during table post-processing")
	}
	return g
}
func (a *probePostProcessAssembler) attachSpanInfo(*pdf.TableItem) {}
func (a *probePostProcessAssembler) rendersOwnHTML() bool          { return false }

// The inference permit and the "TSR" span must end when detectCells returns,
// before rotate-back, dedup, grid construction, header derivation and
// annotation write-back begin.
func TestAssembleTableReleasesInferenceAndSpanBeforePostProcessing(t *testing.T) {
	for _, tc := range []struct {
		name      string
		detectErr error
	}{
		{name: "success"},
		{name: "detectCells error", detectErr: context.DeadlineExceeded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setupTableGate(t)
			finishCalled := false
			tracker := func(op string) func() {
				if op != "TSR" {
					t.Errorf("tracker op = %q, want TSR", op)
				}
				return func() { finishCalled = true }
			}
			ctx := doctype.WithModelCallTracker(context.Background(), tracker)
			a := &probePostProcessAssembler{t: t, finishPtr: &finishCalled, detectErr: tc.detectErr}
			match := pdf.TableMatch{Region: pdf.DLARegion{X0: 0, Y0: 0, X1: 10, Y1: 10}}
			assembleTable(ctx, 1, image.NewRGBA(image.Rect(0, 0, 10, 10)), match, nil, a)
			if !a.probed {
				t.Fatal("finalizeGrid was not reached")
			}
			if !finishCalled {
				t.Fatal("TSR span finish was not called")
			}
		})
	}
}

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

//go:build cgo

package infnative

import (
	"testing"

	"ragflow/internal/deepdoc/native"
)

// TestTSRCellsClampsCoordinates guards the contract that tsrCells clamps each
// coordinate independently into the source image bounds [0, W] x [0, H] —
// parity-critical behaviour that must hold without loading a model.
func TestTSRCellsClampsCoordinates(t *testing.T) {
	W, H := 100, 200
	res := native.TSRResult{
		W: W, H: H,
		Boxes: []native.TSRBox{{
			Label:  "table",
			Score:  0.9,
			X0:     -5,
			X1:     float32(W) + 10,
			Top:    -3,
			Bottom: float32(H) + 7,
		}},
	}
	cells := tsrCells(res)
	if len(cells) != 1 {
		t.Fatalf("expected 1 cell from tsrCells, got %d", len(cells))
	}
	c := cells[0]
	if c.X0 != 0 || c.Y0 != 0 {
		t.Errorf("low coordinates must clamp to 0, got X0=%v Y0=%v", c.X0, c.Y0)
	}
	if c.X1 != float64(W) || c.Y1 != float64(H) {
		t.Errorf("high coordinates must clamp to bounds, got X1=%v Y1=%v", c.X1, c.Y1)
	}
	if c.Label != "table" {
		t.Errorf("unexpected label %q", c.Label)
	}
}

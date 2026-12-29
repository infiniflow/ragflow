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

//go:build !ee

package infnative

import (
	"ragflow/internal/deepdoc/native"
	deepdoctype "ragflow/internal/deepdoc/parser/type"
)

// tsrCells maps a native TSR result to the DeepDoc TSR cells.
func tsrCells(res native.TSRResult) []deepdoctype.TSRCell {
	out := make([]deepdoctype.TSRCell, 0, len(res.Boxes))
	// Clamp coordinates into the source image bounds [0, W] x [0, H] so
	// downstream consumers never see out-of-bounds postprocess values.
	for _, b := range res.ClampBoxes() {
		out = append(out, deepdoctype.TSRCell{
			X0: float64(b.X0), Y0: float64(b.Top),
			X1: float64(b.X1), Y1: float64(b.Bottom),
			Label: b.Label,
		})
	}
	return out
}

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
	"image"
	"image/color"
	"testing"

	pdf "ragflow/internal/deepdoc/parser/pdf/type"
)

func stripImage(withRule bool) image.Image {
	img := image.NewGray(image.Rect(0, 0, 200, 100))
	for y := 0; y < 100; y++ {
		for x := 0; x < 200; x++ {
			img.SetGray(x, y, color.Gray{Y: 255})
		}
	}
	if withRule {
		for x := 10; x < 190; x++ {
			img.SetGray(x, 50, color.Gray{Y: 40})
		}
	}
	return img
}

func TestImageGridlineSeparator(t *testing.T) {
	prev := pdf.TSRCell{X0: 10, Y0: 20, X1: 190, Y1: 50, Label: "table row"}
	cur := pdf.TSRCell{X0: 10, Y0: 50, X1: 190, Y1: 80, Label: "table row"}

	ruled := ImageGridlineSeparator(stripImage(true), []pdf.TSRCell{prev, cur})
	if ruled == nil {
		t.Fatal("expected a separator predicate")
	}
	if !ruled(prev, cur) {
		t.Fatal("expected a visible rule at the shared edge")
	}

	unruled := ImageGridlineSeparator(stripImage(false), []pdf.TSRCell{prev, cur})
	if unruled == nil {
		t.Fatal("expected a separator predicate")
	}
	if unruled(prev, cur) {
		t.Fatal("expected no rule at the shared edge")
	}

	if ImageGridlineSeparator(nil, nil) != nil {
		t.Fatal("expected a nil predicate for a nil image")
	}
}

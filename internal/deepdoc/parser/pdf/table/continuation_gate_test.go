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

// TestContinuesFromPreviousPage pins the gate that keeps the phantom-row merge
// off ordinary tables. Only a table that sits at the top of a page after the
// first, with no other text above it, is the tail of a table the previous page
// began.
func TestContinuesFromPreviousPage(t *testing.T) {
	region := pdf.DLARegion{X0: 0, Y0: 30, X1: 300, Y1: 500}

	for _, tc := range []struct {
		name     string
		pageNum  int
		boxes    []pdf.TextBox
		tableIdx []int
		scale    float64
		want     bool
	}{
		{
			name:     "first page is never a continuation",
			pageNum:  0,
			boxes:    []pdf.TextBox{{Top: 10, Bottom: 20, Text: "cell"}, {Top: 100, Bottom: 110, Text: "body"}},
			tableIdx: []int{0},
			scale:    1,
			want:     false,
		},
		{
			name:     "table at the top of a later page with text below it",
			pageNum:  1,
			boxes:    []pdf.TextBox{{Top: 10, Bottom: 20, Text: "cell"}, {Top: 100, Bottom: 110, Text: "body"}},
			tableIdx: []int{0},
			scale:    1,
			want:     true,
		},
		{
			name:     "heading above the table means it starts here",
			pageNum:  1,
			boxes:    []pdf.TextBox{{Top: 10, Bottom: 20, Text: "heading"}, {Top: 30, Bottom: 40, Text: "cell"}, {Top: 200, Bottom: 210, Text: "body"}},
			tableIdx: []int{1},
			scale:    1,
			want:     false,
		},
		{
			name:     "no text outside the table leaves it a fresh table",
			pageNum:  1,
			boxes:    []pdf.TextBox{{Top: 10, Bottom: 20, Text: "cell"}, {Top: 60, Bottom: 70, Text: "cell"}},
			tableIdx: []int{0, 1},
			scale:    1,
			want:     false,
		},
		{
			name:     "whitespace-only boxes do not count as text above",
			pageNum:  1,
			boxes:    []pdf.TextBox{{Top: 5, Bottom: 15, Text: "   "}, {Top: 30, Bottom: 40, Text: "cell"}, {Top: 100, Bottom: 110, Text: "body"}},
			tableIdx: []int{1},
			scale:    1,
			want:     true,
		},
		{
			name:     "box coordinates scale to page pixels",
			pageNum:  1,
			boxes:    []pdf.TextBox{{Top: 10, Bottom: 20, Text: "cell"}, {Top: 40, Bottom: 50, Text: "body"}},
			tableIdx: []int{0},
			scale:    3,
			want:     true,
		},
		{
			name:     "a body box rendered above the table region blocks the merge",
			pageNum:  1,
			boxes:    []pdf.TextBox{{Top: 10, Bottom: 20, Text: "cell"}, {Top: 5, Bottom: 8, Text: "body"}},
			tableIdx: []int{0},
			scale:    3,
			want:     false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := ContinuesFromPreviousPage(tc.pageNum, region, tc.boxes, tc.tableIdx, tc.scale); got != tc.want {
				t.Fatalf("ContinuesFromPreviousPage = %v, want %v", got, tc.want)
			}
		})
	}
}

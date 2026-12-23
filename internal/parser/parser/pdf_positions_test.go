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

package parser

import (
	"encoding/json"
	"reflect"
	"testing"
)

// TestPDFPositionRowsFromJSONShapes pins the wire shapes the chunker ordering
// and crop-region checks rely on: scalar and list page cells, a single flat
// 5-tuple, and a flat sequence of multiple 5-tuples grouped by five.
// Malformed input reports no rows instead of misaligned keys.
func TestPDFPositionRowsFromJSONShapes(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want [][]float64
	}{
		{"scalar matrix", `[[1,10,100,20,80],[2,30,120,40,90]]`, [][]float64{{1, 10, 100, 20, 80}, {2, 30, 120, 40, 90}}},
		{"list page cell", `[[[1],10,100,10,100]]`, [][]float64{{1, 10, 100, 10, 100}}},
		{"flat single tuple", `[2,5,50,5,50]`, [][]float64{{2, 5, 50, 5, 50}}},
		{"flat multi tuple", `[1,10,100,20,80,2,30,120,40,90]`, [][]float64{{1, 10, 100, 20, 80}, {2, 30, 120, 40, 90}}},
		{"malformed flat", `[1,10,100,20,80,2,30]`, nil},
		{"non numeric row skipped", `[[1,"bad",100,10,100],[2,5,50,5,50]]`, [][]float64{{2, 5, 50, 5, 50}}},
		{"empty", ``, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := PDFPositionRowsFromJSON(json.RawMessage(tc.raw))
			if len(got) == 0 && len(tc.want) == 0 {
				return
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("PDFPositionRowsFromJSON(%s) = %v, want %v", tc.raw, got, tc.want)
			}
		})
	}
}

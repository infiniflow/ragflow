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

package datasetartifact

import (
	"math"
	"testing"
)

func TestContractEditWindowDerivesTheOffsetFromTheEffectiveLimit(t *testing.T) {
	cases := []struct {
		name             string
		page, pageSize   int
		wantOff, wantLim int
	}{
		{"first page", 1, 20, 0, 20},
		{"second page", 2, 20, 20, 20},
		{"largest allowed size", 3, 50, 100, 50},
		{"oversize falls back to the default, so page 2 starts at row 20", 2, 60, 20, 20},
		{"zero size (also what a non-numeric size parses to)", 3, 0, 40, 20},
		{"negative size", 2, -5, 20, 20},
		{"page below one", 0, 20, 0, 20},
		{"negative page", -3, 20, 0, 20},
		{"huge page stays non-negative", math.MaxInt, 50, (maxContractEditPage - 1) * 50, 50},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			off, lim := ContractEditWindow(tc.page, tc.pageSize)
			if off != tc.wantOff || lim != tc.wantLim {
				t.Fatalf("ContractEditWindow(%d, %d) = (%d, %d), want (%d, %d)", tc.page, tc.pageSize, off, lim, tc.wantOff, tc.wantLim)
			}
		})
	}
}

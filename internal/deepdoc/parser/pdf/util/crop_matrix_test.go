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

package util

import (
	"testing"
)

// TestPositionsFromMatrix_ConvertsToZeroBased verifies the JSON matrix
// (1-based page numbers, per normalizePDFPageNumber) is decoded to the
// engine's 0-based page indices. This matches Python's crop(), which
// indexes page_images[page_number-1].
func TestPositionsFromMatrix_ConvertsToZeroBased(t *testing.T) {
	m := [][]any{
		{1.0, 10.0, 100.0, 10.0, 100.0},
		{2.0, 0.0, 50.0, 0.0, 50.0},
	}
	got := PositionsFromMatrix(m)
	if len(got) != 2 {
		t.Fatalf("len = %d, want 2", len(got))
	}
	if got[0].PageNumbers[0] != 0 {
		t.Errorf("got[0].PageNumbers[0] = %d, want 0 (1-based -> 0-based)", got[0].PageNumbers[0])
	}
	if got[1].PageNumbers[0] != 1 {
		t.Errorf("got[1].PageNumbers[0] = %d, want 1", got[1].PageNumbers[0])
	}
}

// TestPositionsFromMatrix_ListPageNumbers exercises the multi-page list
// form (cross-page sections), confirming each entry is shifted -1.
func TestPositionsFromMatrix_ListPageNumbers(t *testing.T) {
	m := [][]any{
		{[]any{1.0, 2.0}, 10.0, 100.0, 10.0, 100.0},
	}
	got := PositionsFromMatrix(m)
	if len(got) != 1 {
		t.Fatalf("len = %d, want 1", len(got))
	}
	if len(got[0].PageNumbers) != 2 || got[0].PageNumbers[0] != 0 || got[0].PageNumbers[1] != 1 {
		t.Errorf("PageNumbers = %v, want [0 1]", got[0].PageNumbers)
	}
}

// TestPositionsFromMatrix_SkipsMalformedRows confirms rows shorter than 5
// fields and non-numeric pages are dropped rather than producing garbage.
func TestPositionsFromMatrix_SkipsMalformedRows(t *testing.T) {
	m := [][]any{
		{1.0, 10.0, 100.0, 10.0},        // too short
		{"x", 10.0, 100.0, 10.0, 100.0}, // non-numeric page
		{3.0, 10.0, 100.0, 10.0, 100.0}, // valid -> 0-based 2
	}
	got := PositionsFromMatrix(m)
	if len(got) != 1 {
		t.Fatalf("len = %d, want 1 (malformed rows skipped)", len(got))
	}
	if got[0].PageNumbers[0] != 2 {
		t.Errorf("got[0].PageNumbers[0] = %d, want 2", got[0].PageNumbers[0])
	}
}

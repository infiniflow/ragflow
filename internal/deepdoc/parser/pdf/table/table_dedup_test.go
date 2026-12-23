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
	"strings"
	"testing"

	pdf "ragflow/internal/deepdoc/parser/pdf/type"
)

// These tests migrated from the pdf package alongside R3, where the canonical
// helpers moved into the table package (table_assemble.go). They exercise the
// owning implementation directly.

func TestDedupTableBoxes_IdenticalBBoxKeepsContent(t *testing.T) {
	boxes := []pdf.TextBox{
		{X0: 100, X1: 300, Top: 100, Bottom: 120, Text: "Revenue", IsOCR: true},
		{X0: 100, X1: 300, Top: 100, Bottom: 120, Text: "Revenue", IsOCR: true},
	}
	got := dedupTableBoxes(boxes)
	if len(got) == 0 {
		t.Fatal("identical bbox+text boxes were BOTH dropped — content loss")
	}
	for _, b := range got {
		if strings.TrimSpace(b.Text) != "Revenue" {
			t.Errorf("surviving box text = %q, want %q", b.Text, "Revenue")
		}
	}
}

func TestDedupTableBoxes_TableFragments(t *testing.T) {
	for _, tc := range []struct {
		name  string
		boxes []pdf.TextBox
		want  string
	}{
		{"overlapping fragment", []pdf.TextBox{
			{X0: 0, X1: 50, Top: 5, Bottom: 25, Text: "Alpha Beta", IsOCR: true},
			{X0: 20, X1: 50, Top: 18.33, Bottom: 28.33, Text: "Beta", IsOCR: true},
		}, "Alpha Beta|Beta"},
		{"adjacent identical rows", []pdf.TextBox{
			{X0: 0, X1: 50, Top: 5, Bottom: 15, Text: "R/W", IsOCR: true},
			{X0: 0, X1: 50, Top: 14, Bottom: 24, Text: "R/W", IsOCR: true},
		}, "R/W|R/W"},
		{"adjacent columns", []pdf.TextBox{
			{X0: 0, X1: 20, Top: 5, Bottom: 15, Text: "R/W", IsOCR: true},
			{X0: 21, X1: 41, Top: 5, Bottom: 15, Text: "R/W", IsOCR: true},
		}, "R/W|R/W"},
		{"taller fragment", []pdf.TextBox{
			{X0: 0, X1: 50, Top: 5, Bottom: 15, Text: "Alpha Beta", IsOCR: true},
			{X0: 20, X1: 50, Top: 5, Bottom: 25, Text: "Beta", IsOCR: true},
		}, "Alpha Beta|Beta"},
		{"overlap with distinct text", []pdf.TextBox{
			{X0: 0, X1: 50, Top: 5, Bottom: 25, Text: "Alpha", IsOCR: true},
			{X0: 20, X1: 50, Top: 18.33, Bottom: 28.33, Text: "Beta", IsOCR: true},
		}, "Alpha|Beta"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var texts []string
			for _, b := range dedupTableBoxes(tc.boxes) {
				texts = append(texts, b.Text)
			}
			if got := strings.Join(texts, "|"); got != tc.want {
				t.Fatalf("text = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestHeaderRowsSkipEmptyLeadingGridRow(t *testing.T) {
	grid := [][]pdf.TSRCell{
		{},
		{{Text: "Header", Label: "table column header"}},
		{{Text: "data"}},
	}
	grid = DropAllEmptyRows(grid)
	if got, want := leadingHeaderRows(HeaderSetWithBlockType(grid, nil)), 1; got != want {
		t.Fatalf("header rows = %d, want %d", got, want)
	}
}

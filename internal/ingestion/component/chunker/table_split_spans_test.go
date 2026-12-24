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

package chunker

import (
	"fmt"
	"math/rand"
	"testing"
	"unicode/utf8"

	"ragflow/internal/entity"
)

// checkSplitPartGrid asserts the grid contract a split part must satisfy: every
// origin's spans stay inside the part, and every Covered slot names an origin
// that is itself a real origin inside the part and whose span covers the slot.
// A Covered slot with an origin outside the part means the split cut a rowspan
// group: the rendered row then silently loses the cells its span owns.
func checkSplitPartGrid(t *testing.T, part entity.TableData, partIdx int) {
	t.Helper()
	for r := range part.Grid {
		for c := range part.Grid[r] {
			cell := part.Grid[r][c]
			if !cell.Covered {
				if cell.RowSpan > 1 && r+cell.RowSpan > len(part.Grid) {
					t.Fatalf("part %d: origin (%d,%d) rowspan %d overflows %d rows", partIdx, r, c, cell.RowSpan, len(part.Grid))
				}
				if cell.ColSpan > 1 && c+cell.ColSpan > len(part.Grid[r]) {
					t.Fatalf("part %d: origin (%d,%d) colspan %d overflows %d columns", partIdx, r, c, cell.ColSpan, len(part.Grid[r]))
				}
				continue
			}
			or, oc := cell.OriginRow, cell.OriginCol
			if or < 0 || or >= len(part.Grid) || oc < 0 || oc >= len(part.Grid[or]) {
				t.Fatalf("part %d: covered (%d,%d) origin (%d,%d) outside the part's grid", partIdx, r, c, or, oc)
			}
			origin := part.Grid[or][oc]
			if origin.Covered {
				t.Fatalf("part %d: covered (%d,%d) origin (%d,%d) is itself covered", partIdx, r, c, or, oc)
			}
			rowSpan, colSpan := origin.RowSpan, origin.ColSpan
			if rowSpan < 1 {
				rowSpan = 1
			}
			if colSpan < 1 {
				colSpan = 1
			}
			if r < or || c < oc || r >= or+rowSpan || c >= oc+colSpan {
				t.Fatalf("part %d: covered (%d,%d) outside origin (%d,%d) span %dx%d", partIdx, r, c, or, oc, rowSpan, colSpan)
			}
		}
	}
}

// buildSplitTableGrid builds a valid table with non-overlapping rowspans /
// colspans and the matching Covered slots.
func buildSplitTableGrid(rng *rand.Rand, rows, cols int) [][]entity.TableCell {
	grid := make([][]entity.TableCell, rows)
	for r := range grid {
		grid[r] = make([]entity.TableCell, cols)
		for c := range grid[r] {
			grid[r][c] = entity.TableCell{Text: fmt.Sprintf("r%d c%d", r, c)}
		}
	}
	occupied := make([][]bool, rows)
	for r := range occupied {
		occupied[r] = make([]bool, cols)
	}
	for r := 0; r < rows; r++ {
		for c := 0; c < cols; c++ {
			if occupied[r][c] || rng.Intn(6) != 0 {
				continue
			}
			rowSpan := rng.Intn(3) + 1
			colSpan := rng.Intn(2) + 1
			if r+rowSpan > rows {
				rowSpan = rows - r
			}
			if c+colSpan > cols {
				colSpan = cols - c
			}
			conflict := false
			for rr := r; rr < r+rowSpan && !conflict; rr++ {
				for cc := c; cc < c+colSpan; cc++ {
					if occupied[rr][cc] {
						conflict = true
						break
					}
				}
			}
			if conflict {
				continue
			}
			grid[r][c].RowSpan = rowSpan
			grid[r][c].ColSpan = colSpan
			for rr := r; rr < r+rowSpan; rr++ {
				for cc := c; cc < c+colSpan; cc++ {
					occupied[rr][cc] = true
					if rr == r && cc == c {
						continue
					}
					grid[rr][cc] = entity.TableCell{Covered: true, OriginRow: r, OriginCol: c}
				}
			}
		}
	}
	return grid
}

// TestSplitLargeTableKeepsChainedRowspansTogether pins the adjacent-span case:
// row 1 covers rows 1-2 and row 2 covers rows 2-3. Extending a budget cut from
// 2 to 3 lands inside the second span, and the one-pass safeCut used to stop
// there — the next part then held a Covered slot whose origin was in the
// previous part. The whole group must travel together (or keep the table
// unsplit), for every budget small enough to force a cut.
func TestSplitLargeTableKeepsChainedRowspansTogether(t *testing.T) {
	grid := [][]entity.TableCell{
		{{Text: "r0 c0"}, {Text: "r0 c1"}},
		{{Text: "r1 c0", RowSpan: 2}, {Text: "r1 c1"}},
		{{Covered: true, OriginRow: 1, OriginCol: 0}, {Text: "r2 c1", RowSpan: 2}},
		{{Text: "r3 c0"}, {Covered: true, OriginRow: 2, OriginCol: 1}},
	}
	td := &entity.TableData{Grid: grid, Caption: "cap"}
	for maxTokens := 5; maxTokens <= 120; maxTokens++ {
		parts, _, _ := splitLargeTable(td, maxTokens, utf8.RuneCountInString, "doc")
		if parts == nil {
			continue // fits (or the group cannot be separated): whole table
		}
		for i, part := range parts {
			if len(part.Grid) == 0 {
				t.Fatalf("budget %d: empty part %d", maxTokens, i)
			}
			checkSplitPartGrid(t, part, i)
		}
	}
}

// TestSplitLargeTableRandomGridsKeepGridContract checks the split contract on
// random tables with merged cells: the returned ranges cover every data row
// exactly once, each part carries the header block plus its own rows unchanged,
// and every part is a valid grid on its own.
func TestSplitLargeTableRandomGridsKeepGridContract(t *testing.T) {
	rng := rand.New(rand.NewSource(20261209))
	for trial := 0; trial < 300; trial++ {
		headerRows := rng.Intn(3)
		dataRows := rng.Intn(12) + 1
		cols := rng.Intn(4) + 1
		grid := buildSplitTableGrid(rng, headerRows+dataRows, cols)
		td := &entity.TableData{Grid: grid, HeaderRows: headerRows, Caption: "cap"}
		maxTokens := rng.Intn(40) + 5

		parts, ranges, hr := splitLargeTable(td, maxTokens, utf8.RuneCountInString, "doc")
		if parts == nil {
			continue
		}
		if hr != headerRows {
			t.Fatalf("trial %d: headerRows %d, want %d", trial, hr, headerRows)
		}
		next := 0
		for i, rg := range ranges {
			if rg[0] != next || rg[1] <= rg[0] {
				t.Fatalf("trial %d: range %d = %v, want start %d", trial, i, rg, next)
			}
			next = rg[1]
		}
		if next != dataRows {
			t.Fatalf("trial %d: ranges cover %d data rows, want %d", trial, next, dataRows)
		}
		for i, part := range parts {
			rg := ranges[i]
			if len(part.Grid) != headerRows+(rg[1]-rg[0]) {
				t.Fatalf("trial %d part %d: %d rows, want %d", trial, i, len(part.Grid), headerRows+(rg[1]-rg[0]))
			}
			for r := 0; r < headerRows; r++ {
				if len(part.Grid[r]) != len(grid[r]) {
					t.Fatalf("trial %d part %d: header row %d width %d, want %d", trial, i, r, len(part.Grid[r]), len(grid[r]))
				}
			}
			for k := 0; k < rg[1]-rg[0]; k++ {
				got, want := part.Grid[headerRows+k], grid[headerRows+rg[0]+k]
				if len(got) != len(want) {
					t.Fatalf("trial %d part %d: data row %d width %d, want %d", trial, i, k, len(got), len(want))
				}
				for c := range want {
					if got[c].Text != want[c].Text || got[c].Covered != want[c].Covered ||
						got[c].RowSpan != want[c].RowSpan || got[c].ColSpan != want[c].ColSpan {
						t.Fatalf("trial %d part %d: cell (%d,%d) = %+v, want %+v", trial, i, k, c, got[c], want[c])
					}
				}
			}
			checkSplitPartGrid(t, part, i)
		}
	}
}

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
	"maps"
	"math/rand"
	"testing"

	pdf "ragflow/internal/deepdoc/parser/pdf/type"
)

// repKey identifies a replacement by (tableIdx, boxIdx) for set comparison,
// since the per-page index may emit the same pairs in a different order than
// the brute-force reference.
type repKey struct{ ti, bi int }

func repSet(reps []replacement) map[repKey]bool {
	m := make(map[repKey]bool, len(reps))
	for _, r := range reps {
		m[repKey{r.tableIdx, r.boxIdx}] = true
	}
	return m
}

// referenceBuildReplacementsAfterMerge is the unoptimized O(tables*boxes*positions)
// implementation, used as an oracle to prove the per-page index is equivalent.
func referenceBuildReplacementsAfterMerge(boxes []pdf.TextBox, tables []pdf.TableItem, removeSet map[int]bool) []replacement {
	var reps []replacement
	for ti := range tables {
		for i := range boxes {
			if boxes[i].LayoutType != pdf.LayoutTypeTable || removeSet[i] {
				continue
			}
			for _, tp := range tables[ti].Positions {
				if boxOverlapsPositionPage(boxes[i], tp) {
					reps = append(reps, replacement{tableIdx: ti, boxIdx: i})
					break
				}
			}
		}
	}
	return reps
}

// TestBuildReplacementsAfterMergeCrossPageEquivalence checks the per-page index
// against a brute-force oracle over randomly generated multi-page documents,
// including tables that span several pages. This is the guard that the
// optimization does not drop valid (cross-page) matches and does not invent
// invalid ones.
func TestBuildReplacementsAfterMergeCrossPageEquivalence(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	const (
		pages      = 12
		nBoxes     = 300
		nTables    = 80
		posPerTab  = 3
		coordRange = 1000.0
	)
	boxes := make([]pdf.TextBox, nBoxes)
	for i := 0; i < nBoxes; i++ {
		p := rng.Intn(pages) + 1
		x0 := rng.Float64() * coordRange
		y0 := rng.Float64() * coordRange
		boxes[i] = pdf.TextBox{
			PageNumber:    p,
			HasPageNumber: true,
			X0:            x0,
			X1:            x0 + rng.Float64()*50,
			Top:           y0,
			Bottom:        y0 + rng.Float64()*50,
			LayoutType:    pdf.LayoutTypeTable,
		}
	}
	tables := make([]pdf.TableItem, nTables)
	for ti := 0; ti < nTables; ti++ {
		// A table spans 1..posPerTab consecutive pages (a real cross-page table).
		start := rng.Intn(pages) + 1
		poss := make([]pdf.Position, 0, posPerTab)
		for k := 0; k < posPerTab; k++ {
			p := ((start + k - 1) % pages) + 1
			x0 := rng.Float64() * coordRange
			y0 := rng.Float64() * coordRange
			poss = append(poss, pdf.Position{
				PageNumbers: []int{p},
				Left:        x0,
				Right:       x0 + rng.Float64()*50,
				Top:         y0,
				Bottom:      y0 + rng.Float64()*50,
			})
		}
		tables[ti] = pdf.TableItem{Positions: poss}
	}
	// Add a table whose positions carry NO page metadata: it is page-agnostic
	// and must still match any box via the X/Y fallback (the noPage bucket).
	noPageTable := pdf.TableItem{Positions: []pdf.Position{
		{Left: 0, Right: coordRange, Top: 0, Bottom: coordRange},
	}}
	tables = append(tables, noPageTable)

	got := buildReplacementsAfterMerge(boxes, tables, nil)
	want := referenceBuildReplacementsAfterMerge(boxes, tables, nil)
	gotSet, wantSet := repSet(got), repSet(want)
	if !maps.Equal(gotSet, wantSet) {
		var onlyGot, onlyWant []repKey
		for k := range gotSet {
			if !wantSet[k] {
				onlyGot = append(onlyGot, k)
			}
		}
		for k := range wantSet {
			if !gotSet[k] {
				onlyWant = append(onlyWant, k)
			}
		}
		t.Errorf("indexed buildReplacementsAfterMerge diverges from brute-force reference:\n only-in-indexed=%v\n only-in-reference=%v", onlyGot, onlyWant)
	}
}

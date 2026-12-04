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

package service

import (
	"testing"
)

func guardRow(messageType, content string) map[string]interface{} {
	return map[string]interface{}{
		"id":           "row-" + content,
		"message_id":   content,
		"message_type": messageType,
		"content":      content,
		"valid_at":     "2024-04-01 00:00:00",
	}
}

func guardScores(contents ...string) []*memoryFusionScore {
	scores := make([]*memoryFusionScore, 0, len(contents))
	for index, content := range contents {
		scores = append(scores, &memoryFusionScore{
			Row:   guardRow("memory_facts", content),
			Score: 1 / float64(index+1),
		})
	}
	return scores
}

// TestFuseMemoryArmsKeepsPerArmScores pins that the fused score does not throw
// away the arms' own relevance: the rank sum is what orders the list, the per-arm
// score is what can say whether any arm actually matched.
func TestFuseMemoryArmsKeepsPerArmScores(t *testing.T) {
	semantic := []map[string]interface{}{
		{"id": "a", "_score": 0.82, "content": "a"},
		{"id": "b", "_score": 0.41, "content": "b"},
	}
	bm25 := []map[string]interface{}{
		{"id": "b", "_score": 12.5, "content": "b"},
		{"id": "c", "_score": 3.0, "content": "c"},
	}
	fused := fuseMemoryArms([]memoryArmResult{
		{Name: memoryArmSemantic.String(), Weight: 1, Rows: semantic},
		{Name: memoryArmBm25.String(), Weight: 1, Rows: bm25},
	}, memoryRRFDefaultK, 10)

	byID := make(map[string]*memoryFusionScore, len(fused))
	for _, entry := range fused {
		byID[memoryStringParam(entry.Row["id"])] = entry
	}
	if got := byID["a"].ArmScores[memoryArmSemantic.String()]; got != 0.82 {
		t.Fatalf("row a semantic score = %v, want 0.82", got)
	}
	// The row found by both arms keeps both scales apart: a cosine and a BM25
	// score are never summed.
	if got := byID["b"].ArmScores[memoryArmSemantic.String()]; got != 0.41 {
		t.Fatalf("row b semantic score = %v, want 0.41", got)
	}
	if got := byID["b"].ArmScores[memoryArmBm25.String()]; got != 12.5 {
		t.Fatalf("row b bm25 score = %v, want 12.5", got)
	}
	if _, ok := byID["c"].ArmScores[memoryArmSemantic.String()]; ok {
		t.Fatal("row c was not returned by the semantic arm and must not carry its score")
	}

	projected := projectMemoryRow(byID["b"], false)
	armScores, ok := projected["arm_scores"].(map[string]interface{})
	if !ok {
		t.Fatalf("arm_scores missing from the projected row: %v", projected)
	}
	if armScores[memoryArmBm25.String()] != 12.5 {
		t.Fatalf("projected arm_scores = %v", armScores)
	}
}

// TestEvidenceFloorEmptiesTheContext pins the abstention path: when the dense
// arm never reaches the floor the memory holds nothing about the question, and
// returning no rows is what lets the caller answer "not recorded" instead of
// handing the model forty weak matches to invent from.
func TestEvidenceFloorEmptiesTheContext(t *testing.T) {
	rows := guardScores("a", "b", "c")
	rows[0].ArmScores = map[string]float64{memoryArmSemantic.String(): 0.21}
	rows[1].ArmScores = map[string]float64{memoryArmSemantic.String(): 0.18}

	if got := applyMemoryContextGuards(rows, map[string]interface{}{"evidence_floor": 0.5}, len(rows)); len(got) != 0 {
		t.Fatalf("rows = %d, want none below the floor", len(got))
	}
	if got := applyMemoryContextGuards(rows, map[string]interface{}{"evidence_floor": 0.2}, len(rows)); len(got) != 3 {
		t.Fatalf("rows = %d, want all three above the floor", len(got))
	}

	// An ablation without the dense arm has no score to judge, so the floor must
	// not fire: doing so would empty every context.
	withoutDense := guardScores("a", "b")
	if got := applyMemoryContextGuards(withoutDense, map[string]interface{}{"evidence_floor": 0.9}, len(withoutDense)); len(got) != 2 {
		t.Fatalf("rows = %d, want the list untouched when no dense score exists", len(got))
	}
}

// TestScoreRatioCutsTheTail pins the relative cut and its floor: a long tail of
// barely-scored rows is dropped, but the minimum always survives so a single
// strong hit keeps its supporting rows.
func TestScoreRatioCutsTheTail(t *testing.T) {
	rows := make([]*memoryFusionScore, 0, 10)
	for index := 0; index < 10; index++ {
		rows = append(rows, &memoryFusionScore{
			Row:   guardRow("memory_facts", memoryStringParam(int64(index))),
			Score: 1 / float64(index+1),
		})
	}
	kept := applyMemoryContextGuards(rows, map[string]interface{}{"score_ratio": 0.5}, len(rows))
	if len(kept) != memoryGuardMinRows {
		t.Fatalf("rows = %d, want the minimum of %d", len(kept), memoryGuardMinRows)
	}
	// The cut starts biting past the minimum: the first row it would have kept
	// is already below ratio x best, which is what stops the tail.
	if rows[memoryGuardMinRows].Score >= rows[0].Score*0.5 {
		t.Fatal("the fixture does not exercise the cut")
	}
	if kept[memoryGuardMinRows-1].Score != rows[memoryGuardMinRows-1].Score {
		t.Fatal("the minimum rows must be kept in order")
	}
	if got := applyMemoryContextGuards(rows, map[string]interface{}{"score_ratio": 1.5}, len(rows)); len(got) != 10 {
		t.Fatalf("rows = %d, an out-of-range ratio must not fire", len(got))
	}
}

// TestObservationQuotaKeepsSourceFacts pins the row-type cap: a consolidation
// pass can otherwise fill a fixed window with observations and push out the
// facts the question needs.
func TestObservationQuotaKeepsSourceFacts(t *testing.T) {
	rows := []*memoryFusionScore{
		{Row: guardRow(memoryObservationType, "o1"), Score: 1.0},
		{Row: guardRow("memory_facts", "f1"), Score: 0.9},
		{Row: guardRow(memoryObservationType, "o2"), Score: 0.8},
		{Row: guardRow("memory_facts", "f2"), Score: 0.7},
	}
	kept := applyMemoryContextGuards(rows, map[string]interface{}{"observation_quota": 0.25}, len(rows))
	observations := 0
	for _, entry := range kept {
		if memoryStringParam(entry.Row["message_type"]) == memoryObservationType {
			observations++
		}
	}
	if observations != 1 {
		t.Fatalf("observations kept = %d, want 1 (25%% of 4)", observations)
	}
	if len(kept) != 3 {
		t.Fatalf("rows kept = %d, want 3", len(kept))
	}
}

// TestObservationQuotaDefaultsToFortyPercent pins the built-in default: the
// consolidation pass can fill a window with observations, so the cap applies
// without being asked for. Explicit 1 disables it.
func TestObservationQuotaDefaultsToFortyPercent(t *testing.T) {
	rows := make([]*memoryFusionScore, 0, 10)
	for index := 0; index < 10; index++ {
		kind := memoryObservationType
		if index%2 == 0 {
			kind = "memory_facts"
		}
		rows = append(rows, &memoryFusionScore{
			Row:   guardRow(kind, memoryStringParam(int64(index))),
			Score: 1 / float64(index+1),
		})
	}
	kept := applyMemoryContextGuards(rows, map[string]interface{}{"fact_pool_tokens": 0}, len(rows))
	observations := 0
	for _, entry := range kept {
		if memoryStringParam(entry.Row["message_type"]) == memoryObservationType {
			observations++
		}
	}
	if want := int(float64(len(rows)) * memoryGuardDefaultObservationQuota); observations != want {
		t.Fatalf("observations kept = %d, want %d (the default %v quota)", observations, want, memoryGuardDefaultObservationQuota)
	}
	off := applyMemoryContextGuards(rows, map[string]interface{}{"observation_quota": 1}, len(rows))
	if len(off) != len(rows) {
		t.Fatalf("rows = %d, want %d: quota 1 must disable the cap", len(off), len(rows))
	}
}

// TestFactPoolBudgetReadsStatementsFirst pins the pool split: a summary that
// outranks the statement it was built from must not take the page slot the
// statement needed, and the statements are read under a character budget with a
// floor so a tight budget still returns the strongest hits.
func TestFactPoolBudgetReadsStatementsFirst(t *testing.T) {
	rows := []*memoryFusionScore{
		{Row: guardRow(memoryObservationType, "the user shipped six features"), Score: 1.0},
		{Row: guardRow("memory_facts", "the user shipped the billing export"), Score: 0.9},
		{Row: guardRow("memory_facts", "the user shipped the search rewrite"), Score: 0.8},
	}
	kept := applyMemoryContextGuards(rows, map[string]interface{}{"observation_quota": 1}, len(rows))
	if len(kept) != 3 {
		t.Fatalf("rows = %d, want 3", len(kept))
	}
	if memoryStringParam(kept[0].Row["message_type"]) == memoryObservationType {
		t.Fatal("an observation outranked the statements on the page")
	}
	if memoryStringParam(kept[2].Row["message_type"]) != memoryObservationType {
		t.Fatal("the observation must still ride along after the statements")
	}

	// A budget too small for even one row keeps the floor, so a question still
	// sees the strongest statements instead of an empty context.
	tight := applyMemoryContextGuards(rows, map[string]interface{}{"observation_quota": 1, "fact_pool_tokens": 1}, len(rows))
	facts := 0
	for _, entry := range tight {
		if memoryStringParam(entry.Row["message_type"]) == "memory_facts" {
			facts++
		}
	}
	if want := min(memoryGuardFactPoolFloor, 2); facts != want {
		t.Fatalf("facts kept under a 1-token budget = %d, want the floor of %d", facts, want)
	}
}

// TestContextGuardsAreOffByDefault pins the compatibility rule for the guards
// that have no default: evidence_floor and score_ratio do nothing unless asked
// for, so an unmodified caller keeps the list fusion and the reranker produced.
func TestContextGuardsAreOffByDefault(t *testing.T) {
	rows := guardScores("a", "b", "c")
	if got := applyMemoryContextGuards(rows, nil, len(rows)); len(got) != 3 {
		t.Fatalf("rows = %d, want 3", len(got))
	}
	empty := map[string]interface{}{}
	if got := applyMemoryContextGuards(rows, empty, len(rows)); len(got) != 3 {
		t.Fatalf("rows = %d, want 3 with an empty param map", len(got))
	}
}

// TestObservationQuotaIsScopedToThePage pins the guard's scope: the share is a
// property of the page the caller returns, not of the fused pool behind it. Read
// over the pool, a 300-row pool allowed 120 observation rows on a 40-row page,
// which is no cap at all — the guard silently disappeared as recall got deeper.
func TestObservationQuotaIsScopedToThePage(t *testing.T) {
	rows := make([]*memoryFusionScore, 0, 12)
	for index := 0; index < 4; index++ {
		rows = append(rows, &memoryFusionScore{
			Row:   guardRow(memoryObservationType, "observation"),
			Score: 1 / float64(index+1),
		})
	}
	for index := 0; index < 8; index++ {
		rows = append(rows, &memoryFusionScore{
			Row:   guardRow("memory_facts", "statement"),
			Score: 1 / float64(index+5),
		})
	}

	// A 4-row page at a 0.25 quota keeps one observation; the rows past the page
	// are returned untouched so the caller's own cut still sees them.
	kept := applyMemoryContextGuards(rows, map[string]interface{}{"observation_quota": 0.25}, 4)
	if len(kept) != 9 {
		t.Fatalf("rows = %d, want 9 (1 observation + 8 statements)", len(kept))
	}
	observations := 0
	for _, entry := range kept {
		if memoryStringParam(entry.Row["message_type"]) == memoryObservationType {
			observations++
		}
	}
	if observations != 1 {
		t.Fatalf("observations kept = %d, want 1 for a 4-row page at 0.25", observations)
	}

	// The same guard read over the whole list allows three of the four: that is
	// the behaviour that made the pool-depth experiment unreadable, since the
	// allowance grew with the pool instead of with the page.
	whole := applyMemoryContextGuards(rows, map[string]interface{}{"observation_quota": 0.25}, len(rows))
	wholeObservations := 0
	for _, entry := range whole {
		if memoryStringParam(entry.Row["message_type"]) == memoryObservationType {
			wholeObservations++
		}
	}
	if wholeObservations != 3 {
		t.Fatalf("observations = %d over the whole list, want 3 (int(12 x 0.25))", wholeObservations)
	}
	if wholeObservations <= observations {
		t.Fatal("the pool-scoped read must be looser than the page-scoped one; the fixture no longer separates them")
	}
}

// TestFusionRankNamesThePoolPosition pins the diagnostic field a pool-depth
// ablation reads: the row's position in the fused list before the page cut, so
// "the balance pulled this row out of the pool" is distinguishable from "the
// arms already ranked it on the page". It is debug-only; the default response
// shape does not change.
func TestFusionRankNamesThePoolPosition(t *testing.T) {
	fused := fuseMemoryArms([]memoryArmResult{
		{Name: memoryArmSemantic.String(), Weight: 1, Rows: []map[string]interface{}{
			{"id": "a", "_score": 0.9, "content": "a"},
			{"id": "b", "_score": 0.5, "content": "b"},
		}},
		{Name: memoryArmBm25.String(), Weight: 1, Rows: []map[string]interface{}{
			{"id": "c", "_score": 4, "content": "c"},
		}},
	}, memoryRRFDefaultK, 10)
	if len(fused) != 3 {
		t.Fatalf("fused rows = %d, want 3", len(fused))
	}
	for index, entry := range fused {
		if entry.FusionRank != index+1 {
			t.Fatalf("row %d fusion rank = %d, want %d", index, entry.FusionRank, index+1)
		}
		projected := projectMemoryRow(entry, true)
		if got := projected["fusion_rank"]; got != index+1 {
			t.Fatalf("projected fusion_rank = %v, want %d", got, index+1)
		}
		if plain := projectMemoryRow(entry, false); plain["fusion_rank"] != nil {
			t.Fatalf("fusion_rank must stay out of the default response: %v", plain["fusion_rank"])
		}
	}
}

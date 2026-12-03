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

	projected := projectMemoryRow(byID["b"])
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

	if got := applyMemoryContextGuards(rows, map[string]interface{}{"evidence_floor": 0.5}); len(got) != 0 {
		t.Fatalf("rows = %d, want none below the floor", len(got))
	}
	if got := applyMemoryContextGuards(rows, map[string]interface{}{"evidence_floor": 0.2}); len(got) != 3 {
		t.Fatalf("rows = %d, want all three above the floor", len(got))
	}

	// An ablation without the dense arm has no score to judge, so the floor must
	// not fire: doing so would empty every context.
	withoutDense := guardScores("a", "b")
	if got := applyMemoryContextGuards(withoutDense, map[string]interface{}{"evidence_floor": 0.9}); len(got) != 2 {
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
	kept := applyMemoryContextGuards(rows, map[string]interface{}{"score_ratio": 0.5})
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
	if got := applyMemoryContextGuards(rows, map[string]interface{}{"score_ratio": 1.5}); len(got) != 10 {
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
	kept := applyMemoryContextGuards(rows, map[string]interface{}{"observation_quota": 0.25})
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

// TestContextGuardsAreOffByDefault pins the compatibility rule: no params means
// the list fusion and the reranker produced, untouched.
func TestContextGuardsAreOffByDefault(t *testing.T) {
	rows := guardScores("a", "b", "c")
	if got := applyMemoryContextGuards(rows, nil); len(got) != 3 {
		t.Fatalf("rows = %d, want 3", len(got))
	}
	empty := map[string]interface{}{}
	if got := applyMemoryContextGuards(rows, empty); len(got) != 3 {
		t.Fatalf("rows = %d, want 3 with an empty param map", len(got))
	}
}

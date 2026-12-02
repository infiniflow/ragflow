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
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	enginetypes "ragflow/internal/engine/types"
	"ragflow/internal/entity"
)

func memoryTestRow(id, content, validAt string, entities []string, extra map[string]interface{}) map[string]interface{} {
	meta := memoryRowMeta{EntityKeys: entities}
	row := map[string]interface{}{
		"id":           id,
		"message_id":   id,
		"message_type": "memory_facts",
		"content":      content,
		"valid_at":     validAt,
		"meta":         encodeMemoryRowMeta(meta),
	}
	for key, value := range extra {
		row[key] = value
	}
	return row
}

// TestFusePrefersRowsFoundByMoreArms pins RRF's core property: two arms putting a
// row near the top beats one arm putting another row first.
func TestFusePrefersRowsFoundByMoreArms(t *testing.T) {
	shared := memoryTestRow("1", "shared", "2026-03-01 00:00:00", nil, nil)
	solo := memoryTestRow("2", "solo", "2026-03-01 00:00:00", nil, nil)
	arms := []memoryArmResult{
		{Name: "semantic", Weight: 1, Rows: []map[string]interface{}{solo, shared}},
		{Name: "lexical", Weight: 1, Rows: []map[string]interface{}{shared}},
	}
	fused := fuseMemoryArms(arms, memoryRRFDefaultK, memoryBoostSet{}, 0)
	if len(fused) != 2 {
		t.Fatalf("fused %d rows, want 2", len(fused))
	}
	if fused[0].Row["id"] != "1" {
		t.Fatalf("top row = %v, want the row both arms found", fused[0].Row["id"])
	}
	if len(fused[0].Arms) != 2 {
		t.Fatalf("arms = %v, want both", fused[0].Arms)
	}
}

// TestFuseDropsSourceRowsAlreadyFoldedIntoAnObservation pins the folding rule: a
// page that shows the observation does not repeat the rows it was built from.
func TestFuseDropsSourceRowsAlreadyFoldedIntoAnObservation(t *testing.T) {
	observationMeta := memoryRowMeta{ObservationKey: "alice-employer", MergeGroup: "world:statement"}
	observation := map[string]interface{}{
		"id":           "obs-1",
		"message_id":   "obs-1",
		"message_type": memoryObservationType,
		"content":      "Alice works at Acme",
		"meta":         encodeMemoryRowMeta(observationMeta),
	}
	source := memoryTestRow("3", "Alice works at Acme", "", nil, map[string]interface{}{
		"meta": encodeMemoryRowMeta(memoryRowMeta{ObservationID: "obs-1"}),
	})
	unrelated := memoryTestRow("4", "Bob works at Globex", "", nil, nil)
	arms := []memoryArmResult{
		{Name: "semantic", Weight: 1, Rows: []map[string]interface{}{observation, source, unrelated}},
	}
	fused := fuseMemoryArms(arms, memoryRRFDefaultK, memoryBoostSet{}, 0)
	ids := make([]string, 0, len(fused))
	for _, entry := range fused {
		ids = append(ids, memoryStringParam(entry.Row["id"]))
	}
	joined := strings.Join(ids, ",")
	if strings.Contains(joined, "3") {
		t.Fatalf("a folded source row was returned: %s", joined)
	}
	if !strings.Contains(joined, "obs-1") || !strings.Contains(joined, "4") {
		t.Fatalf("unexpected page: %s", joined)
	}
}

// TestFuseQuotaSpreadsAcrossSubjects pins the breadth quota: one subject cannot
// fill the page when the question names a period.
func TestFuseQuotaSpreadsAcrossSubjects(t *testing.T) {
	rows := make([]map[string]interface{}, 0, 9)
	for index := 0; index < 6; index++ {
		rows = append(rows, memoryTestRow("a"+string(rune('0'+index)), "alice row", "2026-03-01 00:00:00", []string{"alice"}, nil))
	}
	for index := 0; index < 3; index++ {
		rows = append(rows, memoryTestRow("b"+string(rune('0'+index)), "bob row", "2026-03-02 00:00:00", []string{"bob"}, nil))
	}
	window := memoryTimeWindow{From: time.Date(2026, 3, 1, 0, 0, 0, 0, time.Local), To: time.Date(2026, 3, 31, 0, 0, 0, 0, time.Local), HasFrom: true, HasTo: true}
	arms := []memoryArmResult{{Name: "semantic", Weight: 1, Rows: rows}}
	// Five slots, two subjects, nine candidates: the cap (5/3 = 2) must leave room
	// for the other subject instead of filling all five with alice.
	fused := fuseMemoryArms(arms, memoryRRFDefaultK, memoryBoostSet{Window: window, hasWindow: true}, 5)
	alice, bob := 0, 0
	for _, entry := range fused {
		switch memoryRowSubject(entry.Row) {
		case "alice":
			alice++
		case "bob":
			bob++
		}
	}
	// Without the quota the page is alice-only (her rows come first); with it both
	// subjects are represented even though the page has to be full.
	if bob < 2 {
		t.Fatalf("quota returned only one subject: alice=%d bob=%d", alice, bob)
	}
	if alice > 3 || len(fused) != 5 {
		t.Fatalf("quota page = alice %d / bob %d / %d rows", alice, bob, len(fused))
	}
}

// TestQuestionWindowReadsExplicitDates pins the window extraction, including the
// forms it must refuse.
func TestQuestionWindowReadsExplicitDates(t *testing.T) {
	reference := time.Date(2026, 5, 1, 12, 0, 0, 0, time.Local)
	tests := []struct {
		question string
		wantFrom string
		wantTo   string
		want     bool
	}{
		{"What did I ship in March 2026?", "2026-03-01", "2026-03-31", true},
		{"What happened between 2019 and 2021?", "2019-01-01", "2021-12-31", true},
		{"Where did we go on 2026-03-14?", "2026-03-14", "2026-03-14", true},
		{"What did I do in 2020?", "2020-01-01", "2020-12-31", true},
		// A title, not a period: no preposition, so no window.
		{"Summarise the 2019 report.", "", "", false},
		{"What is my favourite colour?", "", "", false},
	}
	for _, test := range tests {
		window, ok := memoryQuestionWindow(test.question, memoryValidityFilter{})
		if ok != test.want {
			t.Fatalf("%q: window=%v, want %v", test.question, ok, test.want)
		}
		if !ok {
			continue
		}
		if got := window.From.Format("2006-01-02"); got != test.wantFrom {
			t.Fatalf("%q: from = %s, want %s", test.question, got, test.wantFrom)
		}
		if got := window.To.Format("2006-01-02"); got != test.wantTo {
			t.Fatalf("%q: to = %s, want %s", test.question, got, test.wantTo)
		}
	}
	_ = reference
}

// TestWindowTightnessFavoursRowsInsideThePeriod pins the temporal boost: a row
// inside the asked period outranks an identical row outside it, but the outside
// row is penalised rather than removed.
func TestWindowTightnessFavoursRowsInsideThePeriod(t *testing.T) {
	window := memoryTimeWindow{
		From:    time.Date(2026, 3, 1, 0, 0, 0, 0, time.Local),
		To:      time.Date(2026, 3, 31, 23, 59, 59, 0, time.Local),
		HasFrom: true,
		HasTo:   true,
	}
	inside := memoryTestRow("1", "inside", "2026-03-14 10:00:00", nil, nil)
	outside := memoryTestRow("2", "outside", "2026-06-14 10:00:00", nil, nil)
	if got := window.tightness(inside); got <= window.tightness(outside) {
		t.Fatalf("inside=%v outside=%v", got, window.tightness(outside))
	}
	if got := window.tightness(outside); got <= 0 {
		t.Fatalf("an outside row must still be scoreable, got %v", got)
	}
}

// TestRecencyBoostNeverDropsARow pins the floor: a much better match from an old
// period must still be able to win.
func TestRecencyBoostNeverDropsARow(t *testing.T) {
	old := memoryTestRow("1", "old", "2019-01-01 00:00:00", nil, nil)
	reference := time.Date(2026, 5, 1, 0, 0, 0, 0, time.Local)
	if got := memoryRecencyBoost(old, reference); got < 0.5 {
		t.Fatalf("recency boost = %v, want at least 0.5", got)
	}
}

// TestArmSelectionSupportsAblation pins the `arms` knob: no value runs every arm,
// a subset runs exactly that subset, and a typo is rejected at the API boundary
// instead of silently dropping an arm.
func TestArmSelectionSupportsAblation(t *testing.T) {
	all := memoryArmSelection(nil)
	for _, arm := range []memoryRetrievalArm{memoryArmSemantic, memoryArmLexical, memoryArmGraph, memoryArmTemporal} {
		if !all[arm] {
			t.Fatalf("arm %s must be enabled by default", arm)
		}
	}

	subset := memoryArmSelection(map[string]interface{}{"arms": "Lexical, graph"})
	if !subset[memoryArmLexical] || !subset[memoryArmGraph] {
		t.Fatalf("named arms missing: %+v", subset)
	}
	if subset[memoryArmSemantic] || subset[memoryArmTemporal] {
		t.Fatalf("unnamed arms must not run: %+v", subset)
	}

	if err := ValidateMemoryArms("semantic,lexical"); err != nil {
		t.Fatalf("a known arm list was rejected: %v", err)
	}
	if err := ValidateMemoryArms(nil); err != nil {
		t.Fatalf("an omitted arm list was rejected: %v", err)
	}
	err := ValidateMemoryArms("semantic,graphy")
	if err == nil || !strings.Contains(err.Error(), "graphy") {
		t.Fatalf("unknown arm error = %v, want it to name the typo", err)
	}
}

// TestMessageIDScopeStaysNumeric pins the graph arm's filter type. The id list
// must reach the engine as numbers: Infinity renders []interface{} of int64 as a
// bare IN, while a []string would compare an integer column against text.
func TestMessageIDScopeStaysNumeric(t *testing.T) {
	scope := memoryScopeWithMessageIDs(map[string]interface{}{"memory_id": []string{"mem-1"}}, []int64{7, 9})
	values, ok := scope["message_id"].([]interface{})
	if !ok {
		t.Fatalf("message_id scope = %T, want []interface{}", scope["message_id"])
	}
	if len(values) != 2 {
		t.Fatalf("message_id scope = %v", values)
	}
	for index, want := range []int64{7, 9} {
		if got, ok := values[index].(int64); !ok || got != want {
			t.Fatalf("message_id[%d] = %#v, want int64 %d", index, values[index], want)
		}
	}
	if _, carried := scope["memory_id"]; !carried {
		t.Fatal("narrowing the scope dropped the memory id")
	}
}

// TestBoostSelectionSupportsAblation pins the `boosts` knob used to isolate one
// correction, including "none" switching every factor off.
func TestBoostSelectionSupportsAblation(t *testing.T) {
	reference := time.Date(2026, 5, 1, 0, 0, 0, 0, time.Local)
	row := memoryTestRow("1", "Alice leads infrastructure", "2026-04-30 00:00:00", nil, map[string]interface{}{
		"meta": encodeMemoryRowMeta(memoryRowMeta{FactType: "world", SourceMessageIDs: []int64{1, 2}}),
	})
	window := memoryTimeWindow{
		From:    time.Date(2026, 4, 1, 0, 0, 0, 0, time.Local),
		To:      time.Date(2026, 4, 30, 23, 59, 59, 0, time.Local),
		HasFrom: true,
		HasTo:   true,
	}
	full := memoryBoostSet{Reference: reference, hasReference: true, Window: window, hasWindow: true}
	if got := full.factor(row); got <= 1.05 {
		t.Fatalf("every boost together = %v, want a positive correction", got)
	}
	none := full
	none.applyBoostSelection(map[string]interface{}{"boosts": "none"})
	if got := none.factor(row); got != 1 {
		t.Fatalf("boosts=none = %v, want 1", got)
	}
	onlyPenalty := full
	onlyPenalty.applyBoostSelection(map[string]interface{}{"boosts": "penalty"})
	assistant := memoryTestRow("2", "experience", "2026-04-30 00:00:00", nil, map[string]interface{}{
		"fact_type": memoryFactTypeAssistant,
	})
	if got := onlyPenalty.factor(assistant); got != memoryAssistantPenalty {
		t.Fatalf("boosts=penalty on an assistant row = %v, want %v", got, memoryAssistantPenalty)
	}
	if err := ValidateMemoryBoosts("recency,temporal"); err != nil {
		t.Fatalf("a known boost list was rejected: %v", err)
	}
	if err := ValidateMemoryBoosts("none"); err != nil {
		t.Fatalf("boosts=none was rejected: %v", err)
	}
	if err := ValidateMemoryBoosts("recency,novelty"); err == nil || !strings.Contains(err.Error(), "novelty") {
		t.Fatalf("unknown boost error = %v, want it to name the typo", err)
	}
}

// TestEntitySeedScopeLiftsOnlyTheScaffoldingExclusion pins the graph arm's
// scope: it must reach entity rows, which the ordinary recall scope hides, while
// still hiding forgotten rows.
func TestEntitySeedScopeLiftsOnlyTheScaffoldingExclusion(t *testing.T) {
	scope := map[string]interface{}{
		"memory_id":    []string{"mem-1"},
		"message_type": []string{"memory_facts"},
		"must_not": []interface{}{
			map[string]interface{}{"exists": "forget_at"},
			map[string]interface{}{"message_type": []string{"entity", "link"}},
		},
	}
	seed := memoryEntitySeedScope(scope)
	if types, _ := seed["message_type"].([]string); len(types) != 1 || types[0] != memoryEntityMessageType {
		t.Fatalf("seed message_type = %v", seed["message_type"])
	}
	exclusions, ok := seed["must_not"].([]interface{})
	if !ok || len(exclusions) != 1 {
		t.Fatalf("seed must_not = %#v, want only the forgotten-row exclusion", seed["must_not"])
	}
	first, _ := exclusions[0].(map[string]interface{})
	if first["exists"] != "forget_at" {
		t.Fatalf("seed kept the wrong exclusion: %#v", exclusions[0])
	}
	if len(scope["must_not"].([]interface{})) != 2 {
		t.Fatal("the caller's scope must not be mutated")
	}
}

// TestQuestionEntityKeysAnchorTheGraphArm pins the entity anchor: a capitalised
// or quoted name in the question yields the extractor's key, and an entity row
// matches on its name or an alias.
func TestQuestionEntityKeysAnchorTheGraphArm(t *testing.T) {
	keys := memoryQuestionEntityKeys(`Where did "Acme Corp" move its Berlin office?`)
	joined := strings.Join(keys, ",")
	for _, want := range []string{"acme corp", "berlin"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("keys = %v, want %q", keys, want)
		}
	}

	row := map[string]interface{}{
		"content": "Acme Corporation",
		"meta":    encodeMemoryRowMeta(memoryRowMeta{Aliases: []string{"Acme Corp"}}),
	}
	if !memoryQuestionNamesEntity(row, keys) {
		t.Fatal("an alias of the named entity must count as named")
	}
	if memoryQuestionNamesEntity(map[string]interface{}{"content": "Globex"}, keys) {
		t.Fatal("an unrelated entity must not count as named")
	}
	if keys := memoryQuestionEntityKeys("where did it happen?"); len(keys) != 0 {
		t.Fatalf("a question naming nothing produced keys: %v", keys)
	}
}

// armsRecordingEngine answers each recall arm with canned rows and records the
// requests, so a test can assert the arm wiring without a real engine.
type armsRecordingEngine struct {
	fakeChatDocEngine
	requests []*enginetypes.SearchRequest
	answer   func(*enginetypes.SearchRequest) ([]map[string]interface{}, error)
}

func (e *armsRecordingEngine) Search(_ context.Context, req *enginetypes.SearchRequest) (*enginetypes.SearchResult, error) {
	e.requests = append(e.requests, req)
	rows, err := e.answer(req)
	if err != nil {
		return nil, err
	}
	return &enginetypes.SearchResult{Chunks: rows, Total: int64(len(rows))}, nil
}

func memoryFactsTestService(docEngine *armsRecordingEngine) *MemoryService {
	return &MemoryService{docEngine: docEngine}
}

func memoryFactsTestMemories() []*entity.Memory {
	return []*entity.Memory{{ID: "mem-1", TenantID: "tenant-1", EmbdID: "emb-1"}}
}

// TestSearchFactsWithArmsBuildsTheGraphHop pins the graph arm's two queries: the
// entity seed read is scoped to entity rows, and the fact read is narrowed by a
// numeric message_id list. A failure of either must not take the page down.
func TestSearchFactsWithArmsBuildsTheGraphHop(t *testing.T) {
	entityRow := map[string]interface{}{
		"id":           "mem-1_101",
		"message_id":   int64(101),
		"message_type": memoryEntityMessageType,
		"content":      "Alice Zhang",
		"meta":         encodeMemoryRowMeta(memoryRowMeta{SourceMessageIDs: []int64{11, 12}}),
	}
	fact := func(id int64) map[string]interface{} {
		return map[string]interface{}{
			"id":           "mem-1_" + memoryStringParam(id),
			"message_id":   id,
			"message_type": "memory_facts",
			"content":      "Alice leads infrastructure",
			"valid_at":     "2026-03-14 09:30:00",
		}
	}
	service := memoryFactsTestService(&armsRecordingEngine{
		answer: func(req *enginetypes.SearchRequest) ([]map[string]interface{}, error) {
			if types, _ := req.Filter["message_type"].([]string); len(types) == 1 && types[0] == memoryEntityMessageType {
				return []map[string]interface{}{entityRow}, nil
			}
			if ids, ok := req.Filter["message_id"].([]interface{}); ok {
				if len(ids) != 2 {
					t.Fatalf("graph fact read scope = %v", req.Filter["message_id"])
				}
				for _, id := range ids {
					if _, numeric := id.(int64); !numeric {
						t.Fatalf("graph fact read used a non-numeric id: %#v", id)
					}
				}
				return []map[string]interface{}{fact(11), fact(12)}, nil
			}
			return []map[string]interface{}{fact(12)}, nil
		},
	})

	rows, code, err := service.searchFactsWithArms(
		t.Context(),
		memoryFactsTestMemories(),
		map[string]interface{}{"memory_id": []string{"mem-1"}, "message_type": []string{"memory_facts"}},
		memoryValidityFilter{},
		"Where does Alice work?",
		10,
		0,
		map[string]interface{}{"arms": "lexical,graph"},
	)
	if err != nil || code != 0 {
		t.Fatalf("searchFactsWithArms() = %v, code %v", err, code)
	}
	if len(rows) != 2 {
		t.Fatalf("returned %d rows, want the two graph facts", len(rows))
	}
	if rows[0]["message_id"] != int64(12) {
		t.Fatalf("top row = %v, want the row both lexical and graph found", rows[0]["message_id"])
	}
	if arms, _ := rows[0]["retrieval"].(string); !strings.Contains(arms, "graph") {
		t.Fatalf("row explanation = %v", rows[0]["retrieval"])
	}
}

// TestSearchFactsWithArmsIsFailOpen pins the reliability rule: one arm erroring
// leaves the page to the others, while every enabled arm erroring is a server
// error rather than an empty answer.
func TestSearchFactsWithArmsIsFailOpen(t *testing.T) {
	failing := errors.New("engine unavailable")
	service := memoryFactsTestService(&armsRecordingEngine{
		answer: func(req *enginetypes.SearchRequest) ([]map[string]interface{}, error) {
			// The temporal arm carries no match expression.
			if len(req.MatchExprs) == 0 {
				return nil, failing
			}
			return []map[string]interface{}{memoryTestRow("7", "Alice leads infrastructure", "2026-03-14 09:30:00", nil, nil)}, nil
		},
	})

	rows, _, err := service.searchFactsWithArms(
		t.Context(),
		memoryFactsTestMemories(),
		map[string]interface{}{"memory_id": []string{"mem-1"}},
		memoryValidityFilter{},
		"Who leads infrastructure?",
		10,
		0,
		map[string]interface{}{"arms": "lexical,temporal"},
	)
	if err != nil {
		t.Fatalf("a single failing arm must not fail the query: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("rows = %v, want the lexical hit", rows)
	}

	_, code, err := service.searchFactsWithArms(
		t.Context(),
		memoryFactsTestMemories(),
		map[string]interface{}{"memory_id": []string{"mem-1"}},
		memoryValidityFilter{},
		"Who leads infrastructure?",
		10,
		0,
		map[string]interface{}{"arms": "temporal"},
	)
	if err == nil || code == 0 {
		t.Fatalf("every arm failing must surface an error, got code %v err %v", code, err)
	}
}

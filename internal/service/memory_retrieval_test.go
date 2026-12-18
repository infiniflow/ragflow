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
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ragflow/internal/dao"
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
		{Name: "bm25", Weight: 1, Rows: []map[string]interface{}{shared}},
	}
	fused := fuseMemoryArms(arms, memoryRRFDefaultK, 0, nil)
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

// Source facts stay in the fusion pool even when their observation is recalled.
func TestFuseRetainsSourceFacts(t *testing.T) {
	obs := map[string]interface{}{"id": "obs", "message_id": "obs", "message_type": memoryObservationType, "content": "A"}
	fact := memoryTestRow("fact", "A", "", nil, map[string]interface{}{"meta": encodeMemoryRowMeta(memoryRowMeta{ObservationID: "obs"})})
	got := fuseMemoryArms([]memoryArmResult{{Name: "semantic", Weight: 1, Rows: []map[string]interface{}{fact, obs}}}, memoryRRFDefaultK, 1, nil)
	if len(got) != 1 || memoryRowKey(got[0].Row) != "fact" {
		t.Fatalf("fact hidden by observation: %+v", got)
	}
}

// TestFuseKeepsPureReciprocalRankOrder pins what fusion no longer does: the page
// is the arms' order, scored and merged, with no recency, proof-count, window or
// speaker multiplier on top. Relevance is the reranker's decision, not a factor
// hidden in fusion.
func TestFuseKeepsPureReciprocalRankOrder(t *testing.T) {
	first := memoryTestRow("1", "alice row", "2020-01-01 00:00:00", []string{"alice"}, nil)
	second := memoryTestRow("2", "bob row", "2026-03-02 00:00:00", []string{"bob"}, nil)
	third := memoryTestRow("3", "carol row", "2026-03-02 00:00:00", nil, map[string]interface{}{"fact_type": memoryFactTypeAssistant})
	arms := []memoryArmResult{
		{Name: "semantic", Weight: 1, Rows: []map[string]interface{}{first, second}},
		{Name: "bm25", Weight: 1, Rows: []map[string]interface{}{second, third}},
	}
	fused := fuseMemoryArms(arms, memoryRRFDefaultK, 0, nil)
	if len(fused) != 3 {
		t.Fatalf("fused %d rows, want 3", len(fused))
	}
	// second is in both arms at index 1 and 0, so it leads; first and third tie on
	// one contribution each and keep the deterministic newest-first tiebreak.
	if fused[0].Row["id"] != "2" {
		t.Fatalf("top row = %v, want the row both arms found", fused[0].Row["id"])
	}
	wantScores := map[string]float64{
		"2": 1/float64(memoryRRFDefaultK+2) + 1/float64(memoryRRFDefaultK+1),
		"1": 1 / float64(memoryRRFDefaultK+1),
		"3": 1 / float64(memoryRRFDefaultK+2),
	}
	for _, entry := range fused {
		id := memoryStringParam(entry.Row["id"])
		if diff := entry.Score - wantScores[id]; diff > 1e-12 || diff < -1e-12 {
			t.Fatalf("row %s score = %v, want %v", id, entry.Score, wantScores[id])
		}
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

// TestArmSelectionSupportsAblation pins the `arms` knob: no value runs every arm,
// a subset runs exactly that subset, and a typo is rejected at the API boundary
// instead of silently dropping an arm.
func TestArmSelectionSupportsAblation(t *testing.T) {
	all := memoryArmSelection(nil)
	for _, arm := range []memoryRetrievalArm{memoryArmSemantic, memoryArmBm25, memoryArmGraph, memoryArmTemporal} {
		if !all[arm] {
			t.Fatalf("arm %s must be enabled by default", arm)
		}
	}

	subset := memoryArmSelection(map[string]interface{}{"arms": "Bm25, graph"})
	if !subset[memoryArmBm25] || !subset[memoryArmGraph] {
		t.Fatalf("named arms missing: %+v", subset)
	}
	if subset[memoryArmSemantic] || subset[memoryArmTemporal] {
		t.Fatalf("unnamed arms must not run: %+v", subset)
	}

	if err := ValidateMemoryArms("semantic,bm25"); err != nil {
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

// TestTemporalArmOnlyRunsOnAWindow pins the gate added around the temporal arm.
//
// The arm answers "the newest rows", which on a timeless question is a vote for
// whichever session happened last rather than a match. It therefore runs only
// when the question names a period, or when the caller named the arm itself —
// the second half is what keeps `arms=temporal` ablations and the integration
// tests working.
func TestTemporalArmOnlyRunsOnAWindow(t *testing.T) {
	defaults := map[string]interface{}{}
	if !memoryArmSelection(defaults)[memoryArmTemporal] {
		t.Fatal("the temporal arm must still be selected by default before gating")
	}
	if memoryArmExplicitlyRequested(defaults, memoryArmTemporal) {
		t.Fatal("an empty arms list must not count as an explicit request")
	}

	explicit := map[string]interface{}{"arms": "bm25, temporal"}
	if !memoryArmExplicitlyRequested(explicit, memoryArmTemporal) {
		t.Fatal("a named temporal arm must count as an explicit request")
	}
	if memoryArmExplicitlyRequested(explicit, memoryArmSemantic) {
		t.Fatal("an unnamed arm must not count as an explicit request")
	}

	// A question with a year opens a window; a timeless one does not.
	if _, ok := memoryQuestionWindow("what did I do in 2024", memoryValidityFilter{}); !ok {
		t.Fatal("a year in the question must open a window")
	}
	if _, ok := memoryQuestionWindow("what is my favourite database", memoryValidityFilter{}); ok {
		t.Fatal("a timeless question must not open a window")
	}
}

// TestFusionDepthStaysDeeperThanThePage pins the pool depth for both reranker
// states. It has to exceed the page or the date balance has nothing to cut from.
func TestFusionDepthStaysDeeperThanThePage(t *testing.T) {
	const topN = 60
	if got := memoryFusionDepth(0, topN, false); got <= topN {
		t.Fatalf("depth without a reranker = %d, want more than the page %d", got, topN)
	}
	if got := memoryFusionDepth(0, topN, false); got != topN*memoryNoRerankDepthFactor {
		t.Fatalf("depth without a reranker = %d, want %d", got, topN*memoryNoRerankDepthFactor)
	}
	if got := memoryFusionDepth(0, topN, true); got <= memoryFusionDepth(0, topN, false) {
		t.Fatalf("a reranker must deepen the pool, got %d", got)
	}
	if got := memoryFusionDepth(0, 10000, true); got != memoryRerankPoolCap {
		t.Fatalf("depth = %d, want the %d cap", got, memoryRerankPoolCap)
	}
	if got := memoryFusionDepth(60, 60, false); got <= 60+60 {
		t.Fatalf("an offset page must still fetch past itself, got %d", got)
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

func TestSearchFactsWithArmsTracesReturnedPage(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("RAGFLOW_MEMORY_TRACE_DIR", dir)
	coveredFact := memoryTestRow("11", "Caching reduced dashboard latency to 250 milliseconds.", "2026-03-14 09:30:00", nil, nil)
	otherFact := memoryTestRow("12", "The main branch reached 165 merged commits.", "2026-03-14 09:30:00", nil, nil)
	raw := memoryTestRow("10", "Caching reduced dashboard latency to 250 milliseconds.", "2026-03-14 09:30:00", nil,
		map[string]interface{}{"message_type": "raw"})
	service := memoryFactsTestService(&armsRecordingEngine{
		answer: func(req *enginetypes.SearchRequest) ([]map[string]interface{}, error) {
			if types, _ := req.Filter["message_type"].([]string); len(types) == 1 {
				switch types[0] {
				case "raw":
					return []map[string]interface{}{raw}, nil
				case memoryTopicsMessageType:
					return nil, nil
				}
			}
			return []map[string]interface{}{coveredFact, otherFact}, nil
		},
	})
	rows, code, err := service.searchFactsWithArms(t.Context(), memoryFactsTestMemories(),
		map[string]interface{}{"message_type": []string{"memory_facts"}}, memoryValidityFilter{},
		"Summarize the project", 3, 0,
		map[string]interface{}{"arms": "bm25", "fact_trace_id": "test-trace"})
	if err != nil || code != 0 || len(rows) != 3 || rows[0]["message_type"] != "raw" ||
		rows[1]["message_id"] != "11" || rows[2]["message_id"] != "12" {
		t.Fatalf("recall returned rows %v, code %v, error %v", rows, code, err)
	}
	files, err := filepath.Glob(filepath.Join(dir, "test-trace-*.json"))
	if err != nil || len(files) != 1 {
		t.Fatalf("trace files = %v, error %v", files, err)
	}
	data, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	var trace memoryFactTrace
	if err := json.Unmarshal(data, &trace); err != nil {
		t.Fatal(err)
	}
	decisions := make(map[string]memoryFactFusionDecision, len(trace.FusionDecisions))
	for _, decision := range trace.FusionDecisions {
		decisions[decision.MessageID] = decision
	}
	if len(decisions) != 2 || decisions["11"].RRFOriginalRank != 1 || !decisions["11"].FactReturned ||
		decisions["12"].RRFOriginalRank != 2 || !decisions["12"].FactReturned {
		t.Fatalf("persisted fusion decisions = %+v", decisions)
	}
	stages := make(map[string]memoryFactTraceStage, len(trace.Stages))
	for _, stage := range trace.Stages {
		stages[stage.Name] = stage
	}
	for _, name := range []string{"bm25", "rrf", "chronology"} {
		if stage := stages[name]; stage.Candidates != 2 || len(stage.Facts) != 2 {
			t.Fatalf("stage %s = %+v, want both Facts before raw passages", name, stage)
		}
	}
	for _, name := range []string{"after_raw_passages", "before_page", "returned"} {
		stage := stages[name]
		if stage.Candidates != 3 || len(stage.Facts) != 2 ||
			stage.Facts[0].MessageID != "11" || stage.Facts[0].Rank != 2 ||
			stage.Facts[1].MessageID != "12" || stage.Facts[1].Rank != 3 {
			t.Fatalf("stage %s = %+v, want raw passage ahead of both retained Facts", name, stage)
		}
	}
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
		// raw_quota 0 turns the transcript channel off, so this test keeps
		// measuring the graph hop alone.
		map[string]interface{}{"arms": "bm25,graph", "raw_quota": 0},
	)
	if err != nil || code != 0 {
		t.Fatalf("searchFactsWithArms() = %v, code %v", err, code)
	}
	if len(rows) != 2 {
		t.Fatalf("returned %d rows, want the two graph facts", len(rows))
	}
	// The page is selected by relevance but presented chronologically inside a
	// session (groupMemoryPageByChronology): these two rows share a session and a
	// day, so they come out in message order even though 12 fused higher. What
	// the assertion has to pin is that 12 is still on the page and still carries
	// the graph arm; the head position belongs to the chronology, not the score.
	var shared map[string]interface{}
	for _, row := range rows {
		if row["message_id"] == int64(12) {
			shared = row
		}
	}
	if shared == nil {
		t.Fatalf("the row both bm25 and graph found is off the page: %v", rows)
	}
	if arms, _ := shared["retrieval"].(string); !strings.Contains(arms, "graph") {
		t.Fatalf("row explanation = %v", shared["retrieval"])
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
		map[string]interface{}{"arms": "bm25,temporal"},
	)
	if err != nil {
		t.Fatalf("a single failing arm must not fail the query: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("rows = %v, want the bm25 hit", rows)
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

// TestMemoryTopicPageSpreadsAcrossSessions pins the distribution of the
// ordered-aspect page. The sequence is the answer to an ordering question, so
// every session it covers has to appear — spending the whole quota on the
// earliest session is the same failure as a relevance page — while the order
// inside one session survives.
func TestMemoryTopicPageSpreadsAcrossSessions(t *testing.T) {
	rows := []map[string]interface{}{
		{"id": "t1", "session_id": "s1", "content": "authentication"},
		{"id": "t2", "session_id": "s1", "content": "expense tracking"},
		{"id": "t3", "session_id": "s1", "content": "charts"},
		{"id": "t4", "session_id": "s2", "content": "transaction errors"},
		{"id": "t5", "session_id": "s3", "content": "security before deploy"},
	}
	page := memoryTopicPage(rows, 4)
	got := make([]string, 0, len(page))
	for _, entry := range page {
		got = append(got, memoryStringParam(entry.Row["id"]))
	}
	// Round-robin: one line per session first, then the next round.
	want := []string{"t1", "t4", "t5", "t2"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("topic page = %v, want %v", got, want)
	}

	if page := memoryTopicPage(rows, 0); page != nil {
		t.Fatalf("quota 0 must leave the page untouched, got %d rows", len(page))
	}
	// A quota past the sequence returns what exists instead of padding.
	if page := memoryTopicPage(rows, 20); len(page) != len(rows) {
		t.Fatalf("quota past the sequence produced %d rows, want %d", len(page), len(rows))
	}
	if page := memoryTopicPage(nil, 4); page != nil {
		t.Fatalf("no rows must produce no page, got %d rows", len(page))
	}
}

// TestMemoryTopicQuotaParam pins the knob: absent or non-positive means the page
// stays relevance-only, which is the behaviour every existing caller relies on.
func TestMemoryTopicQuotaParam(t *testing.T) {
	cases := []struct {
		name   string
		params map[string]interface{}
		want   int
	}{
		{name: "absent", params: map[string]interface{}{}, want: 0},
		{name: "int", params: map[string]interface{}{"topic_quota": 6}, want: 6},
		{name: "float", params: map[string]interface{}{"topic_quota": 8.0}, want: 8},
		{name: "string", params: map[string]interface{}{"topic_quota": "12"}, want: 12},
		{name: "zero", params: map[string]interface{}{"topic_quota": 0}, want: 0},
		{name: "negative", params: map[string]interface{}{"topic_quota": -3}, want: 0},
		{name: "garbage", params: map[string]interface{}{"topic_quota": "many"}, want: 0},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if got := memoryTopicQuotaParam(testCase.params); got != testCase.want {
				t.Fatalf("topic_quota = %d, want %d", got, testCase.want)
			}
		})
	}
}

// TestMemoryRawQuotaParam pins the transcript quota: absent or non-positive keeps
// the page facts-only, which every existing caller relies on.
func TestMemoryRawQuotaParam(t *testing.T) {
	cases := []struct {
		name   string
		params map[string]interface{}
		want   int
	}{
		{name: "absent", params: map[string]interface{}{}, want: 0},
		{name: "int", params: map[string]interface{}{"raw_quota": 12}, want: 12},
		{name: "string", params: map[string]interface{}{"raw_quota": "8"}, want: 8},
		{name: "zero", params: map[string]interface{}{"raw_quota": 0}, want: 0},
		{name: "negative", params: map[string]interface{}{"raw_quota": -2}, want: 0},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if got := memoryRawQuotaParam(testCase.params); got != testCase.want {
				t.Fatalf("raw_quota = %d, want %d", got, testCase.want)
			}
		})
	}
}

// TestInterleaveRowsBySession pins the transcript distribution: the quota is a
// page budget, so it must cover the sessions the read saw before repeating one.
func TestInterleaveRowsBySession(t *testing.T) {
	rows := []map[string]interface{}{
		{"id": "a1", "session_id": "s1"},
		{"id": "a2", "session_id": "s1"},
		{"id": "a3", "session_id": "s1"},
		{"id": "b1", "session_id": "s2"},
	}
	got := interleaveRowsBySession(rows, 3)
	ids := make([]string, 0, len(got))
	for _, row := range got {
		ids = append(ids, memoryStringParam(row["id"]))
	}
	if strings.Join(ids, ",") != "a1,b1,a2" {
		t.Fatalf("interleaved ids = %v, want a1,b1,a2", ids)
	}
	if got := interleaveRowsBySession(rows, 10); len(got) != len(rows) {
		t.Fatalf("limit past the read returned %d rows, want all %d", len(got), len(rows))
	}
}

func TestMemorySummaryIntent(t *testing.T) {
	for _, question := range []string{
		"Can you provide a comprehensive summary of how my budget tracker project has progressed across our conversations?",
		"Give me an overview of everything we discussed.",
		"Recap the work I did on the budget tracker.",
	} {
		if !memorySummaryIntent(question) {
			t.Fatalf("%q must be a summary question", question)
		}
	}
	for _, question := range []string{
		"",
		"Can you list the order in which I brought up different aspects across our conversations?",
		"What is the average response time of the dashboard API?",
	} {
		if memorySummaryIntent(question) {
			t.Fatalf("%q must not be a summary question", question)
		}
	}
}

func TestMemoryOrderingIntentAndRawQuota(t *testing.T) {
	for _, question := range []string{
		"Can you walk me through the order in which I introduced these ideas?",
		"List the order in which we discussed these issues.",
		"Put my decisions in chronological order.",
		"Arrange the milestones chronologically.",
		"In what order did I raise these concerns?",
		"What was the order of events?",
		"Describe the sequence of actions.",
		"Show me the timeline.",
	} {
		if !memoryOrderingIntent(question) || memoryYesNoIntent(question) || memoryRawQuotaFor(question, nil, 0) != memorySummaryRawQuota {
			t.Errorf("%q should read whole sessions", question)
		}
	}
	for _, tc := range []struct {
		question string
		yesNo    bool
		quota    int
	}{
		{"How many cupcakes did I order for the event?", false, memoryPassageRawQuota},
		{"Have I ever placed an online order for sneakers before?", true, 0},
		{"What did I buy across our conversations?", false, memoryPassageRawQuota},
		{"How many days passed between my order and delivery?", false, memoryPassageRawQuota},
	} {
		if memoryOrderingIntent(tc.question) || memoryYesNoIntent(tc.question) != tc.yesNo || memoryRawQuotaFor(tc.question, nil, 0) != tc.quota {
			t.Errorf("%q should have yes/no=%v and quota=%d", tc.question, tc.yesNo, tc.quota)
		}
	}
}

func TestSearchFactsRawAgentCharsOnlyChangesReturnedRaw(t *testing.T) {
	setupMemoryMessageTestDB(t)
	seedMemoryMessages(t)
	const raw = "User Input: test\nAgent Response: "
	content := raw + strings.Repeat("好", 600)
	source := map[string]interface{}{"message_id": "42", "message_type": "raw", "content": content}
	docEngine := &memoryMessageDocEngine{searchResp: &enginetypes.SearchResult{
		Total: 2, Chunks: []map[string]interface{}{
			source,
			{"message_id": "43", "message_type": memoryTranscriptMessageType, "content": content},
		},
	}}
	svc := &MemoryService{memoryDAO: dao.NewMemoryDAO(), db: dao.DB, docEngine: docEngine}
	filter := map[string]interface{}{"message_type": []string{"raw", memoryTranscriptMessageType}}
	for _, tc := range []struct {
		params map[string]interface{}
		want   string
	}{
		{nil, content},
		{map[string]interface{}{"raw_agent_chars": 0}, content},
		{map[string]interface{}{"raw_agent_chars": 300}, raw + strings.Repeat("好", 300) + "... [omitted 300 chars]"},
		{map[string]interface{}{"raw_agent_chars": 1000}, content},
	} {
		rows, code, err := svc.SearchFacts(serviceTestContext(t, "user-1", "user-1"), "mem-owned", filter, tc.params)
		if err != nil || code != 0 || len(rows) != 2 || rows[0]["message_id"] != "42" || rows[0]["content"] != tc.want ||
			rows[1]["content"] != content || source["content"] != content {
			t.Fatalf("params=%v rows=%v code=%v err=%v", tc.params, rows, code, err)
		}
	}
}

func TestMemoryPrefixTranscriptChannel(t *testing.T) {
	const ordering = "Walk me through the order in which we discussed the changes."
	for _, tc := range []struct {
		question string
		params   map[string]interface{}
		offset   int
		kind     string
		quota    int
	}{
		{ordering, nil, 0, "raw", memorySummaryRawQuota},
		{"List the changes in chronological order.", nil, 0, "raw", memorySummaryRawQuota},
		{ordering, map[string]interface{}{"raw_quota": 0}, 0, "", 0},
		{ordering, map[string]interface{}{"raw_quota": 8}, 0, memoryTranscriptMessageType, 8},
		{ordering, nil, 40, "", 0},
		{"What changed across our conversations?", nil, 0, memoryTranscriptMessageType, memoryPassageRawQuota},
		{"Have I ever placed an online order for sneakers before?", nil, 0, "", 0},
	} {
		var kind string
		engine := &armsRecordingEngine{answer: func(req *enginetypes.SearchRequest) ([]map[string]interface{}, error) {
			types := req.Filter["message_type"].([]string)
			if types[0] == memoryTopicsMessageType {
				return []map[string]interface{}{{"session_id": "s1"}}, nil
			}
			kind = types[0]
			if kind == "raw" && (req.OrderBy == nil || len(req.OrderBy.Fields) != 1 || req.OrderBy.Fields[0].Field != "valid_at" || req.OrderBy.Fields[0].Type != enginetypes.SortAsc) {
				t.Errorf("%q: unexpected raw ordering %v", tc.question, req.OrderBy)
			}
			if req.Limit != tc.quota {
				t.Errorf("%q: requested %d rows, want %d", tc.question, req.Limit, tc.quota)
			}
			return nil, nil
		}}
		memoryFactsTestService(engine).fetchMemoryPrefixChannels(t.Context(), memoryFactsTestMemories(), nil, memoryValidityFilter{}, tc.question, nil, 0.2, tc.offset, tc.params)
		if kind != tc.kind || memoryRawQuotaFor(tc.question, tc.params, tc.offset) != tc.quota {
			t.Errorf("%q params=%v offset=%d: got channel %q, want %q with quota %d", tc.question, tc.params, tc.offset, kind, tc.kind, tc.quota)
		}
	}
}

// TestMemoryRawQuotaForResolvesTheDefault pins the precedence: an explicit quota
// wins — including an explicit zero — and the summary default only applies to the
// first page of a summary question.
func TestMemoryRawQuotaForResolvesTheDefault(t *testing.T) {
	summary := "Can you provide a comprehensive summary of the project?"
	fact := "What is the average response time of the dashboard API?"

	if got := memoryRawQuotaFor(summary, map[string]interface{}{}, 0); got != memorySummaryRawQuota {
		t.Fatalf("summary page quota = %d, want the default %d", got, memorySummaryRawQuota)
	}
	// A summary that opens with an auxiliary verb is still a summary: the
	// summary branch is resolved before the yes/no shape.
	if got := memoryRawQuotaFor("Can you summarizing my work?", map[string]interface{}{}, 0); got != memorySummaryRawQuota {
		t.Fatalf("summary-shaped quota = %d, want %d", got, memorySummaryRawQuota)
	}
	if got := memoryRawQuotaFor(fact, map[string]interface{}{}, 0); got != memoryPassageRawQuota {
		t.Fatalf("fact page quota = %d, want the passage default %d", got, memoryPassageRawQuota)
	}
	if got := memoryRawQuotaFor(summary, map[string]interface{}{}, 40); got != 0 {
		t.Fatalf("second page quota = %d, want none (the transcript is page one only)", got)
	}
	if got := memoryRawQuotaFor(summary, map[string]interface{}{"raw_quota": 8}, 0); got != 8 {
		t.Fatalf("explicit quota = %d, want 8", got)
	}
	if got := memoryRawQuotaFor(summary, map[string]interface{}{"raw_quota": 0}, 0); got != 0 {
		t.Fatalf("explicit zero = %d, want 0 (the caller must be able to turn it off)", got)
	}
}

// TestMemoryRawQuotaForKeepsYesNoQuestionsFactsOnly pins the one shape that lost
// from passages: a yes/no question needs the two disagreeing statements, and
// surrounding turns cost it more than they add (contradiction 0.713 -> 0.625).
func TestMemoryRawQuotaForKeepsYesNoQuestionsFactsOnly(t *testing.T) {
	for _, question := range []string{
		"Have I integrated Flask-Login for session management in my project?",
		"Did I ever work with Kubernetes?",
		"Was the deployment moved to a new host?",
	} {
		if got := memoryRawQuotaFor(question, map[string]interface{}{}, 0); got != 0 {
			t.Fatalf("%q got %d passage rows, want facts only", question, got)
		}
	}
	if got := memoryRawQuotaFor("How many commits were merged into main?", map[string]interface{}{}, 0); got != memoryPassageRawQuota {
		t.Fatalf("a counting question got %d passage rows, want %d", got, memoryPassageRawQuota)
	}
}

// TestSearchMemoryRawSkipsLegacyMemoriesWithoutChunks pins the guard that keeps a
// pre-chunk memory from paging whole sessions: six of those rows would be a
// million characters, which is the entire context for one question.
func TestSearchMemoryRawSkipsLegacyMemoriesWithoutChunks(t *testing.T) {
	service := memoryFactsTestService(&armsRecordingEngine{
		answer: func(*enginetypes.SearchRequest) ([]map[string]interface{}, error) { return nil, nil },
	})
	rows, err := service.searchMemoryRaw(t.Context(), memoryFactsTestMemories(),
		map[string]interface{}{"memory_id": []string{"mem-1"}, "message_type": []string{"memory_facts"}},
		"summarize the project", 0.2, 6, true)
	if err != nil {
		t.Fatalf("searchMemoryRaw() error = %v", err)
	}
	if len(rows) != 0 {
		t.Fatalf("legacy memory returned %d transcript rows, want none", len(rows))
	}
}

// TestMemoryTopicQuotaForGivesOrderingQuestionsTheSequence pins the default an
// ordering question gets: explicit quota first, then one line per session, and
// nothing for anything else.
func TestMemoryTopicQuotaForGivesOrderingQuestionsTheSequence(t *testing.T) {
	ordering := "Can you list the order in which I brought up different aspects of the work?"
	summary := "Can you summarize how our project evolved over time?"
	fact := "What is the average response time of the dashboard API?"

	if got := memoryTopicQuotaFor(ordering, map[string]interface{}{}, 0); got != memoryOrderingTopicQuota {
		t.Fatalf("ordering quota = %d, want %d", got, memoryOrderingTopicQuota)
	}
	if got := memoryTopicQuotaFor(summary, map[string]interface{}{}, 0); got != memoryOrderingTopicQuota {
		t.Fatalf("summary quota = %d, want %d", got, memoryOrderingTopicQuota)
	}
	if got := memoryTopicQuotaFor(fact, map[string]interface{}{}, 0); got != 0 {
		t.Fatalf("fact question quota = %d, want none", got)
	}
	if got := memoryTopicQuotaFor(ordering, map[string]interface{}{"topic_quota": 7}, 0); got != 7 {
		t.Fatalf("explicit quota = %d, want 7", got)
	}
	if got := memoryTopicQuotaFor(ordering, map[string]interface{}{"topic_quota": 0}, 0); got != 0 {
		t.Fatalf("explicit zero = %d, want 0", got)
	}
	if got := memoryTopicQuotaFor(ordering, map[string]interface{}{}, 40); got != 0 {
		t.Fatalf("second page quota = %d, want none", got)
	}
}

// TestMemoryYesNoIntentExcludesEnumerations pins the shape boundary: "Can you
// list the order ..." opens like a yes/no question and is not one.
func TestMemoryYesNoIntentExcludesEnumerations(t *testing.T) {
	for _, question := range []string{
		"Have I integrated Flask-Login for session management?",
		"Did I ever work with Kubernetes?",
	} {
		if !memoryYesNoIntent(question) {
			t.Fatalf("%q must be a yes/no question", question)
		}
	}
	for _, question := range []string{
		"Can you list the order in which I brought up different aspects?",
		"Can you walk me through the order in which I brought up different aspects?",
		"How many commits were merged into main?",
		"What is the average response time?",
	} {
		if memoryYesNoIntent(question) {
			t.Fatalf("%q must not be a yes/no question", question)
		}
	}
}

// TestMemoryEntityQuotaParam pins the knob: absent or non-positive keeps the page
// exactly as it was, which is what every existing caller relies on.
func TestMemoryEntityQuotaParam(t *testing.T) {
	cases := []struct {
		name   string
		params map[string]interface{}
		want   int
	}{
		{name: "absent", params: map[string]interface{}{}, want: 0},
		{name: "int", params: map[string]interface{}{"entity_quota": 6}, want: 6},
		{name: "string", params: map[string]interface{}{"entity_quota": "4"}, want: 4},
		{name: "zero", params: map[string]interface{}{"entity_quota": 0}, want: 0},
		{name: "negative", params: map[string]interface{}{"entity_quota": -1}, want: 0},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if got := memoryEntityQuotaParam(testCase.params); got != testCase.want {
				t.Fatalf("entity_quota = %d, want %d", got, testCase.want)
			}
		})
	}
}

// TestMemoryYesNoIntentKeepsOpenEndedQuestionsOut pins the abstention shape: a
// question about something the memory may not hold opens like a yes/no question
// and must keep the facts-only page (a page of entity names reads as evidence).
func TestMemoryYesNoIntentKeepsOpenEndedQuestionsOut(t *testing.T) {
	for _, question := range []string{
		"Can you tell me about my background and previous development experience?",
		"Can you tell me about any experience I have with Kubernetes?",
		"Could you describe my deployment setup?",
	} {
		if memoryYesNoIntent(question) {
			t.Fatalf("%q must not be treated as a yes/no question", question)
		}
	}
}

// TestMemoryRawQuotaForHonoursAnExplicitQuotaOnASummary pins the channel choice:
// a summary reads whole sessions by default, and the caller's explicit row count
// switches it to the retrieval-sized chunks (a session row is 160k characters).
func TestMemoryRawQuotaForHonoursAnExplicitQuotaOnASummary(t *testing.T) {
	summary := "Can you provide a comprehensive summary of how my project progressed?"
	if got := memoryRawQuotaFor(summary, map[string]interface{}{}, 0); got != memorySummaryRawQuota {
		t.Fatalf("default summary quota = %d, want %d", got, memorySummaryRawQuota)
	}
	if got := memoryRawQuotaFor(summary, map[string]interface{}{"raw_quota": 20}, 0); got != 20 {
		t.Fatalf("explicit summary quota = %d, want 20", got)
	}
}

// TestSearchFactsWithArmsPreDeductsPrefixChannelsBeforePageShaping pins two
// failure modes caused when prefix channels were prepended after page shaping:
//  1. A transcript prefix must not slice off a trailing date bucket after
//     date balance and chronology grouping ran for the unadjusted topN.
//  2. A transcript prefix must not slice off consolidated observations placed at
//     the tail of the fact page by memoryGuardFactPoolBudget.
func TestSearchFactsWithArmsPreDeductsPrefixChannelsBeforePageShaping(t *testing.T) {
	t.Run("preserves_date_balance_across_sessions", func(t *testing.T) {
		dates := []string{"2024-03-01 00:00:00", "2024-04-01 00:00:00", "2024-05-01 00:00:00"}
		facts := make([]map[string]interface{}, 0, 36)
		topics := make([]map[string]interface{}, 0, 3)
		for sessionIdx, validAt := range dates {
			sessionID := fmt.Sprintf("s%d", sessionIdx+1)
			topics = append(topics, map[string]interface{}{
				"id":           fmt.Sprintf("topic-%d", sessionIdx+1),
				"message_id":   int64(900 + sessionIdx),
				"message_type": memoryTopicsMessageType,
				"session_id":   sessionID,
				"valid_at":     validAt,
				"content":      "topic " + sessionID,
			})
			for i := 0; i < 12; i++ {
				id := sessionIdx*12 + i + 1
				facts = append(facts, memoryTestRow(
					fmt.Sprintf("%d", id),
					fmt.Sprintf("fact %s-%d", sessionID, i+1),
					validAt,
					nil,
					map[string]interface{}{"session_id": sessionID},
				))
			}
		}

		service := memoryFactsTestService(&armsRecordingEngine{
			answer: func(req *enginetypes.SearchRequest) ([]map[string]interface{}, error) {
				types, _ := req.Filter["message_type"].([]string)
				switch {
				case len(types) == 1 && types[0] == memoryTopicsMessageType:
					return topics, nil
				case len(types) == 1 && types[0] == memoryTranscriptMessageType:
					sid, _ := req.Filter["session_id"].(string)
					return []map[string]interface{}{
						memoryTestRow("tx-"+sid+"-1", "transcript 1 "+sid, dates[0], nil, map[string]interface{}{"message_type": memoryTranscriptMessageType, "session_id": sid}),
						memoryTestRow("tx-"+sid+"-2", "transcript 2 "+sid, dates[0], nil, map[string]interface{}{"message_type": memoryTranscriptMessageType, "session_id": sid}),
					}, nil
				default:
					return facts, nil
				}
			},
		})

		rows, code, err := service.searchFactsWithArms(
			t.Context(),
			memoryFactsTestMemories(),
			map[string]interface{}{"message_type": []string{"memory_facts"}},
			memoryValidityFilter{},
			"What targets did I set?",
			30,
			0,
			map[string]interface{}{"arms": "bm25"},
		)
		if err != nil || code != 0 || len(rows) != 30 {
			t.Fatalf("searchFactsWithArms() len=%d code=%v err=%v", len(rows), code, err)
		}
		perDate := map[string]int{}
		transcripts := 0
		for _, row := range rows {
			if row["message_type"] == memoryTranscriptMessageType {
				transcripts++
				continue
			}
			perDate[memoryStringParam(row["valid_at"])]++
		}
		if transcripts != 6 {
			t.Fatalf("transcript rows = %d, want 6", transcripts)
		}
		// With factLimit = 30 - 6 = 24, balanceMemoryPageByDate caps each of the
		// 3 dates at 8 rows (8+8+8) instead of 10+10+10 followed by chopping 6
		// rows out of the last date bucket.
		for _, validAt := range dates {
			if perDate[validAt] != 8 {
				t.Fatalf("date %s rows = %d, want 8 balanced rows (got=%v)", validAt, perDate[validAt], perDate)
			}
		}
	})

	t.Run("preserves_tail_observations_under_fact_pool_budget", func(t *testing.T) {
		factsAndObs := make([]map[string]interface{}, 0, 10)
		// Consolidated observations often rank ahead of individual facts; under the
		// old un-deducted pageLen=10, memoryGuardFactPoolBudget pushed all 3
		// observations to [7..9], where prepending 4 transcript rows wiped them
		// completely out of the returned 10-row page.
		for i := 1; i <= 3; i++ {
			factsAndObs = append(factsAndObs, memoryTestRow(
				fmt.Sprintf("o%d", i),
				fmt.Sprintf("consolidated observation %d", i),
				"2024-05-01 00:00:00",
				nil,
				map[string]interface{}{"message_type": memoryObservationType, "session_id": "s1"},
			))
		}
		for i := 1; i <= 7; i++ {
			factsAndObs = append(factsAndObs, memoryTestRow(
				fmt.Sprintf("f%d", i),
				fmt.Sprintf("detail fact %d", i),
				"2024-05-01 00:00:00",
				nil,
				map[string]interface{}{"session_id": "s1"},
			))
		}

		service := memoryFactsTestService(&armsRecordingEngine{
			answer: func(req *enginetypes.SearchRequest) ([]map[string]interface{}, error) {
				types, _ := req.Filter["message_type"].([]string)
				switch {
				case len(types) == 1 && types[0] == memoryTopicsMessageType:
					return []map[string]interface{}{
						{"id": "topic-1", "message_id": int64(901), "message_type": memoryTopicsMessageType, "session_id": "s1", "valid_at": "2024-05-01 00:00:00", "content": "topic s1"},
					}, nil
				case len(types) == 1 && types[0] == memoryTranscriptMessageType:
					return []map[string]interface{}{
						memoryTestRow("tx1", "session transcript 1", "2024-05-01 00:00:00", nil, map[string]interface{}{"message_type": memoryTranscriptMessageType, "session_id": "s1"}),
						memoryTestRow("tx2", "session transcript 2", "2024-05-01 00:00:00", nil, map[string]interface{}{"message_type": memoryTranscriptMessageType, "session_id": "s1"}),
						memoryTestRow("tx3", "session transcript 3", "2024-05-01 00:00:00", nil, map[string]interface{}{"message_type": memoryTranscriptMessageType, "session_id": "s1"}),
						memoryTestRow("tx4", "session transcript 4", "2024-05-01 00:00:00", nil, map[string]interface{}{"message_type": memoryTranscriptMessageType, "session_id": "s1"}),
					}, nil
				default:
					return factsAndObs, nil
				}
			},
		})

		rows, code, err := service.searchFactsWithArms(
			t.Context(),
			memoryFactsTestMemories(),
			map[string]interface{}{"message_type": []string{"memory_facts", memoryObservationType}},
			memoryValidityFilter{},
			"Give me a project update",
			10,
			0,
			map[string]interface{}{"arms": "bm25", "raw_quota": 4, "observation_quota": 0.4},
		)
		if err != nil || code != 0 || len(rows) != 10 {
			t.Fatalf("searchFactsWithArms() len=%d code=%v err=%v", len(rows), code, err)
		}
		observations := 0
		factsCount := 0
		transcriptCount := 0
		for _, row := range rows {
			switch row["message_type"] {
			case memoryObservationType:
				observations++
			case "memory_facts":
				factsCount++
			case memoryTranscriptMessageType:
				transcriptCount++
			}
		}
		if transcriptCount != 4 || observations != 2 || factsCount != 4 {
			t.Fatalf("returned transcript=%d facts=%d observations=%d, want 4/4/2", transcriptCount, factsCount, observations)
		}
	})
}

// TestSearchFactsWithArmsCapsAutoPrefixChannelsOnSmallTopN pins that automatic
// prefix channels cannot squeeze out the fact page when topN is small (such as
// AnswerMemory's default top_n=8), while explicit caller quotas remain honored.
func TestSearchFactsWithArmsCapsAutoPrefixChannelsOnSmallTopN(t *testing.T) {
	topics := []map[string]interface{}{
		{"id": "t1", "message_id": int64(101), "message_type": memoryTopicsMessageType, "session_id": "s1", "valid_at": "2024-01-01 00:00:00", "content": "topic 1"},
		{"id": "t2", "message_id": int64(102), "message_type": memoryTopicsMessageType, "session_id": "s2", "valid_at": "2024-02-01 00:00:00", "content": "topic 2"},
		{"id": "t3", "message_id": int64(103), "message_type": memoryTopicsMessageType, "session_id": "s3", "valid_at": "2024-03-01 00:00:00", "content": "topic 3"},
	}
	facts := make([]map[string]interface{}, 0, 8)
	for i := 1; i <= 8; i++ {
		facts = append(facts, memoryTestRow(fmt.Sprintf("f%d", i), fmt.Sprintf("fact %d", i), "2024-03-01 00:00:00", nil, nil))
	}

	service := memoryFactsTestService(&armsRecordingEngine{
		answer: func(req *enginetypes.SearchRequest) ([]map[string]interface{}, error) {
			types, _ := req.Filter["message_type"].([]string)
			switch {
			case len(types) == 1 && types[0] == memoryTopicsMessageType:
				return topics, nil
			case len(types) == 1 && types[0] == "raw":
				var rows []map[string]interface{}
				for _, topic := range topics {
					sid := memoryStringParam(topic["session_id"])
					rows = append(rows, memoryTestRow("raw-"+sid, "full session "+sid, memoryStringParam(topic["valid_at"]), nil,
						map[string]interface{}{"message_type": "raw", "session_id": sid}))
				}
				return rows, nil
			case len(types) == 1 && types[0] == memoryTranscriptMessageType:
				sid, _ := req.Filter["session_id"].(string)
				return []map[string]interface{}{
					memoryTestRow("tx-"+sid+"-1", "tx 1", "2024-03-01 00:00:00", nil, map[string]interface{}{"message_type": memoryTranscriptMessageType, "session_id": sid}),
					memoryTestRow("tx-"+sid+"-2", "tx 2", "2024-03-01 00:00:00", nil, map[string]interface{}{"message_type": memoryTranscriptMessageType, "session_id": sid}),
				}, nil
			default:
				return facts, nil
			}
		},
	})

	// The auto cap leaves room for three topics, one whole session and four facts.
	rows, code, err := service.searchFactsWithArms(
		t.Context(),
		memoryFactsTestMemories(),
		map[string]interface{}{"message_type": []string{"memory_facts"}},
		memoryValidityFilter{},
		"In which order did I discuss these topics?",
		8,
		0,
		map[string]interface{}{"arms": "bm25"},
	)
	if err != nil || code != 0 || len(rows) != 8 {
		t.Fatalf("searchFactsWithArms() len=%d code=%v err=%v", len(rows), code, err)
	}
	factsKept := 0
	topicsKept := 0
	transcriptsKept := 0
	for _, row := range rows {
		switch row["message_type"] {
		case "memory_facts":
			factsKept++
		case memoryTopicsMessageType:
			topicsKept++
		case "raw":
			transcriptsKept++
		}
	}
	if factsKept != 4 || topicsKept != 3 || transcriptsKept != 1 {
		t.Fatalf("got facts=%d topics=%d transcripts=%d, want 4/3/1", factsKept, topicsKept, transcriptsKept)
	}

	// Explicit caller raw_quota=6 on topN=8 stays honored (6 transcript + 2 facts).
	explicitRows, code, err := service.searchFactsWithArms(
		t.Context(),
		memoryFactsTestMemories(),
		map[string]interface{}{"message_type": []string{"memory_facts"}},
		memoryValidityFilter{},
		"What targets did I set?",
		8,
		0,
		map[string]interface{}{"arms": "bm25", "raw_quota": 6},
	)
	if err != nil || code != 0 || len(explicitRows) != 8 {
		t.Fatalf("explicit raw_quota searchFactsWithArms() len=%d code=%v err=%v", len(explicitRows), code, err)
	}
	explicitTx := 0
	for _, row := range explicitRows {
		if row["message_type"] == memoryTranscriptMessageType {
			explicitTx++
		}
	}
	if explicitTx != 6 {
		t.Fatalf("explicit raw_quota=6 kept %d transcript rows, want 6", explicitTx)
	}
}

func TestSearchFactsWithArmsSummaryAndOrderingCoverUpToEightSessions(t *testing.T) {
	buildTopicsAndRaw := func(sessionCount int) ([]map[string]interface{}, []map[string]interface{}, []map[string]interface{}) {
		topics := make([]map[string]interface{}, 0, sessionCount*2)
		rawRows := make([]map[string]interface{}, 0, sessionCount)
		facts := make([]map[string]interface{}, 0, sessionCount)
		for i := 1; i <= sessionCount; i++ {
			sid := fmt.Sprintf("s%d", i)
			validAt := fmt.Sprintf("2024-%02d-01 00:00:00", i)
			topics = append(topics,
				map[string]interface{}{
					"id":           fmt.Sprintf("topic-%d-0", i),
					"message_id":   int64(i*10 + 1),
					"message_type": memoryTopicsMessageType,
					"session_id":   sid,
					"valid_at":     validAt,
					"content":      "headline " + sid,
				},
				map[string]interface{}{
					"id":           fmt.Sprintf("topic-%d-1", i),
					"message_id":   int64(i*10 + 2),
					"message_type": memoryTopicsMessageType,
					"session_id":   sid,
					"valid_at":     validAt,
					"content":      "detail " + sid,
				},
			)
			rawRows = append(rawRows, memoryTestRow("raw-"+sid, "full session "+sid, validAt, nil, map[string]interface{}{
				"message_type": "raw",
				"session_id":   sid,
			}))
			facts = append(facts, memoryTestRow("fact-"+sid, "fact "+sid, validAt, nil, map[string]interface{}{
				"session_id": sid,
			}))
		}
		return topics, rawRows, facts
	}

	newService := func(topics, rawRows, facts []map[string]interface{}) *MemoryService {
		return memoryFactsTestService(&armsRecordingEngine{
			answer: func(req *enginetypes.SearchRequest) ([]map[string]interface{}, error) {
				types, _ := req.Filter["message_type"].([]string)
				switch {
				case len(types) == 1 && types[0] == memoryTopicsMessageType:
					return topics, nil
				case len(types) == 1 && types[0] == "raw":
					if sid, ok := req.Filter["session_id"].(string); ok && sid != "" {
						for _, row := range rawRows {
							if row["session_id"] == sid {
								return []map[string]interface{}{row}, nil
							}
						}
						return nil, nil
					}
					if req.Limit > 0 && req.Limit < len(rawRows) {
						return rawRows[:req.Limit], nil
					}
					return rawRows, nil
				case len(types) == 1 && types[0] == memoryTranscriptMessageType:
					return nil, nil
				default:
					return facts, nil
				}
			},
		})
	}

	t.Run("ordering_3_sessions_keeps_3_headlines_only", func(t *testing.T) {
		topics, rawRows, facts := buildTopicsAndRaw(3)
		rows, code, err := newService(topics, rawRows, facts).searchFactsWithArms(
			t.Context(), memoryFactsTestMemories(), map[string]interface{}{"message_type": []string{"memory_facts"}},
			memoryValidityFilter{}, "Can you list the order in which I raised each topic?", 60, 0, map[string]interface{}{"arms": "bm25"},
		)
		if err != nil || code != 0 {
			t.Fatalf("searchFactsWithArms() code=%v err=%v", code, err)
		}
		var got []string
		for _, row := range rows {
			if row["message_type"] == memoryTopicsMessageType {
				got = append(got, memoryStringParam(row["content"]))
			}
		}
		if strings.Join(got, ",") != "headline s1,headline s2,headline s3" {
			t.Fatalf("3-session ordering topics = %v, want 1 headline per session", got)
		}
	})

	t.Run("ordering_5_sessions_covers_all_5_sessions", func(t *testing.T) {
		topics, rawRows, facts := buildTopicsAndRaw(5)
		rows, code, err := newService(topics, rawRows, facts).searchFactsWithArms(
			t.Context(), memoryFactsTestMemories(), map[string]interface{}{"message_type": []string{"memory_facts"}},
			memoryValidityFilter{}, "Can you list the order in which I raised each topic?", 60, 0, map[string]interface{}{"arms": "bm25"},
		)
		if err != nil || code != 0 {
			t.Fatalf("searchFactsWithArms() code=%v err=%v", code, err)
		}
		var got []string
		for _, row := range rows {
			if row["message_type"] == memoryTopicsMessageType {
				got = append(got, memoryStringParam(row["content"]))
			}
		}
		if strings.Join(got, ",") != "headline s1,headline s2,headline s3,headline s4,headline s5" {
			t.Fatalf("5-session ordering topics = %v, want all 5 headlines", got)
		}
	})

	t.Run("ordering_10_sessions_strides_to_8_headlines_and_sessions", func(t *testing.T) {
		topics, rawRows, facts := buildTopicsAndRaw(10)
		rows, code, err := newService(topics, rawRows, facts).searchFactsWithArms(
			t.Context(), memoryFactsTestMemories(), map[string]interface{}{"message_type": []string{"memory_facts"}},
			memoryValidityFilter{}, "Can you list the order in which I raised each topic?", 60, 0, map[string]interface{}{"arms": "bm25"},
		)
		if err != nil || code != 0 {
			t.Fatalf("searchFactsWithArms() code=%v err=%v", code, err)
		}
		var got, sessions []string
		for _, row := range rows {
			switch row["message_type"] {
			case memoryTopicsMessageType:
				got = append(got, memoryStringParam(row["session_id"]))
			case "raw":
				sessions = append(sessions, memoryStringParam(row["session_id"]))
			}
		}
		if strings.Join(sessions, ",") != "s1,s2,s3,s4,s6,s7,s8,s10" {
			t.Fatalf("strided ordering sessions = %v", sessions)
		}
		if len(got) != memoryOrderingTopicQuota || got[0] != "s1" || got[len(got)-1] != "s10" {
			t.Fatalf("10-session strided ordering topics = %v, want len=%d spanning s1..s10", got, memoryOrderingTopicQuota)
		}
	})

	t.Run("explicit_topic_quota_still_round_robins", func(t *testing.T) {
		topics, rawRows, facts := buildTopicsAndRaw(3)
		rows, code, err := newService(topics, rawRows, facts).searchFactsWithArms(
			t.Context(), memoryFactsTestMemories(), map[string]interface{}{"message_type": []string{"memory_facts"}},
			memoryValidityFilter{}, "Can you list the order in which I raised each topic?", 60, 0, map[string]interface{}{"arms": "bm25", "topic_quota": 4},
		)
		if err != nil || code != 0 {
			t.Fatalf("searchFactsWithArms() code=%v err=%v", code, err)
		}
		var got []string
		for _, row := range rows {
			if row["message_type"] == memoryTopicsMessageType {
				got = append(got, memoryStringParam(row["content"]))
			}
		}
		if strings.Join(got, ",") != "headline s1,headline s2,headline s3,detail s1" {
			t.Fatalf("explicit topic_quota=4 = %v, want round-robin 4 rows", got)
		}
	})

	t.Run("summary_5_and_10_sessions_cover_full_timeline", func(t *testing.T) {
		topics5, raw5, facts5 := buildTopicsAndRaw(5)
		rows5, code, err := newService(topics5, raw5, facts5).searchFactsWithArms(
			t.Context(), memoryFactsTestMemories(), map[string]interface{}{"message_type": []string{"memory_facts"}},
			memoryValidityFilter{}, "Can you summarize our project?", 60, 0, map[string]interface{}{"arms": "bm25"},
		)
		if err != nil || code != 0 {
			t.Fatalf("5-session summary code=%v err=%v", code, err)
		}
		var got5, topicsGot5 []string
		for _, row := range rows5 {
			switch row["message_type"] {
			case "raw":
				got5 = append(got5, memoryStringParam(row["session_id"]))
			case memoryTopicsMessageType:
				topicsGot5 = append(topicsGot5, memoryStringParam(row["content"]))
			}
		}
		if strings.Join(got5, ",") != "s1,s2,s3,s4,s5" {
			t.Fatalf("5-session summary raw = %v, want s1..s5", got5)
		}
		if len(topicsGot5) != 5 || topicsGot5[0] != "headline s1\n1. detail s1" || topicsGot5[4] != "headline s5\n1. detail s5" {
			t.Fatalf("5-session summary topics = %v, want aggregated outlines for s1..s5", topicsGot5)
		}

		topics10, raw10, facts10 := buildTopicsAndRaw(10)
		rows10, code, err := newService(topics10, raw10, facts10).searchFactsWithArms(
			t.Context(), memoryFactsTestMemories(), map[string]interface{}{"message_type": []string{"memory_facts"}},
			memoryValidityFilter{}, "Can you summarize our project?", 60, 0, map[string]interface{}{"arms": "bm25"},
		)
		if err != nil || code != 0 {
			t.Fatalf("10-session summary code=%v err=%v", code, err)
		}
		var got10 []string
		for _, row := range rows10 {
			if row["message_type"] == "raw" {
				got10 = append(got10, memoryStringParam(row["session_id"]))
			}
		}
		if len(got10) != memorySummaryRawQuota || got10[0] != "s1" || got10[len(got10)-1] != "s10" {
			t.Fatalf("10-session summary raw = %v, want len=%d spanning s1..s10", got10, memorySummaryRawQuota)
		}
	})
}

func TestMemoryRetrievalPagesRetainDeferredObservations(t *testing.T) {
	var input []map[string]interface{}
	for i, kind := range []string{memoryObservationType, memoryObservationType, "memory_facts", memoryObservationType, memoryObservationType, "memory_facts", memoryObservationType, "memory_facts", memoryObservationType} {
		id := fmt.Sprintf("pagination-%d", i)
		input = append(input, memoryTestRow(id, id, "2024-05-01 00:00:00", nil, map[string]interface{}{"message_type": kind, "session_id": "s1"}))
	}
	svc := memoryFactsTestService(&armsRecordingEngine{answer: func(req *enginetypes.SearchRequest) ([]map[string]interface{}, error) {
		return input, nil
	}})
	params := map[string]interface{}{"arms": "bm25", "raw_quota": 0, "entity_quota": 0, "topic_quota": 0, "observation_quota": 0.25, "fact_pool_tokens": 0}
	seen := make(map[string]bool)
	for offset := 0; offset < len(input); offset += 4 {
		rows, code, err := svc.searchFactsWithArms(t.Context(), memoryFactsTestMemories(), map[string]interface{}{"message_type": []string{"memory_facts", memoryObservationType}}, memoryValidityFilter{}, "project update", 4, offset, params)
		if err != nil || code != 0 {
			t.Fatalf("offset %d: code=%v err=%v", offset, code, err)
		}
		if len(rows) == 0 {
			t.Fatalf("offset %d unexpectedly empty", offset)
		}
		for _, row := range rows {
			id := memoryStringParam(row["message_id"])
			if seen[id] {
				t.Fatalf("offset %d repeated %q", offset, id)
			}
			seen[id] = true
		}
	}
	if len(seen) != len(input) {
		t.Fatalf("got %d distinct rows, want %d", len(seen), len(input))
	}
}

func TestMemoryRetrievalPaginationIncludesPrefixOnlyOnce(t *testing.T) {
	var facts []map[string]interface{}
	for i := 0; i < 6; i++ {
		id := fmt.Sprintf("prefix-fact-%d", i)
		facts = append(facts, memoryTestRow(id, id, "2024-05-01 00:00:00", nil, nil))
	}
	topic := memoryTestRow("topic", "project topic", "2024-05-01 00:00:00", nil, map[string]interface{}{"message_type": memoryTopicsMessageType, "session_id": "s1"})
	svc := memoryFactsTestService(&armsRecordingEngine{answer: func(req *enginetypes.SearchRequest) ([]map[string]interface{}, error) {
		types, _ := req.Filter["message_type"].([]string)
		if len(types) == 1 && types[0] == memoryTopicsMessageType {
			return []map[string]interface{}{topic}, nil
		}
		return facts, nil
	}})
	params := map[string]interface{}{"arms": "bm25", "raw_quota": 0, "entity_quota": 0, "topic_quota": 1, "fact_pool_tokens": 0}
	seen := make(map[string]bool)
	for offset := 0; offset < 7; offset += 3 {
		rows, code, err := svc.searchFactsWithArms(t.Context(), memoryFactsTestMemories(), map[string]interface{}{"message_type": []string{"memory_facts", memoryObservationType}}, memoryValidityFilter{}, "project update", 3, offset, params)
		if err != nil || code != 0 {
			t.Fatalf("offset %d: code=%v err=%v", offset, code, err)
		}
		for _, row := range rows {
			id := memoryStringParam(row["message_id"])
			if seen[id] {
				t.Fatalf("offset %d repeated %q", offset, id)
			}
			seen[id] = true
		}
	}
	if len(seen) != 7 {
		t.Fatalf("got %d distinct rows, want topic and all 6 facts", len(seen))
	}
}

// TestMemoryValidityPushdownOnlyOnDocumentStores pins the capability gate: only
// engines whose memory schema declares the numeric companions may receive the
// as-of / window filter. A column-backed table without the column turns the
// unknown key into "matches no row" (1=0), so pushing it down returned empty
// pages on openGauss (and Infinity's older tables lack the companions too).
func TestMemoryValidityPushdownOnlyOnDocumentStores(t *testing.T) {
	// The helper inspects engine.Type, so a fake engine of each type is enough.
	for name, want := range map[string]bool{
		"elasticsearch": true,
		"opensearch":    true,
		"opengauss":     false,
		"vastbase":      false,
		"infinity":      false,
	} {
		docEngine := &memoryMessageDocEngine{engineType: name}
		if got := memoryValidityPushdownSupported(docEngine); got != want {
			t.Fatalf("%s: pushdown supported = %v, want %v", name, got, want)
		}
	}
}

// TestMemoryFetchLimitForValidityReachesPastTheOldCap pins the deep-page fix:
// the pre-filter over-fetch used to be capped at maxMessageLimit (100), so a
// page whose offset was already past 100 could never be filled.
func TestMemoryFetchLimitForValidityReachesPastTheOldCap(t *testing.T) {
	if got := memoryFetchLimitForValidity(0, 20); got < maxMessageLimit {
		t.Fatalf("first page fetch = %d, want at least %d", got, maxMessageLimit)
	}
	if got := memoryFetchLimitForValidity(120, 20); got <= maxMessageLimit {
		t.Fatalf("deep page fetch = %d, want more than the old cap %d", got, maxMessageLimit)
	}
}

func TestMemoryRuleIntentAndQuota(t *testing.T) {
	cases := []struct {
		question string
		want     bool
	}{
		{"How should I organize my resume bullet points?", true},
		{"Can you suggest a budget-friendly deployment workflow?", true},
		{"What do you recommend for our family movie night?", true},
		{"When is my next meeting with Alex?", true},
		{"我应该怎么规划下周的部署流程？", true},
		{"Summarize the project", false},
		{"In which order did I discuss these topics?", false},
		{"Give me a project update", false},
		{"Did I ever mention a red bicycle?", false},
		{"Where does Alice work?", false},
	}
	for _, tc := range cases {
		if got := memoryRuleIntent(tc.question); got != tc.want {
			t.Fatalf("memoryRuleIntent(%q) = %v, want %v", tc.question, got, tc.want)
		}
	}

	if quota, explicit := memoryRuleQuotaFor("How should I format dates?", nil, 0); quota != memoryRuleDefaultQuota || explicit {
		t.Fatalf("auto quota = (%d, %v), want (%d, false)", quota, explicit, memoryRuleDefaultQuota)
	}
	if quota, explicit := memoryRuleQuotaFor("How should I format dates?", nil, 10); quota != 0 || explicit {
		t.Fatalf("offset>0 quota = (%d, %v), want (0, false)", quota, explicit)
	}
	if quota, explicit := memoryRuleQuotaFor("How should I format dates?", map[string]interface{}{"rule_quota": 0}, 0); quota != 0 || !explicit {
		t.Fatalf("explicit 0 quota = (%d, %v), want (0, true)", quota, explicit)
	}
	if quota, explicit := memoryRuleQuotaFor("Where does Alice work?", map[string]interface{}{"rule_quota": 3}, 0); quota != 3 || !explicit {
		t.Fatalf("explicit 3 quota = (%d, %v), want (3, true)", quota, explicit)
	}
}

func TestIsStandingUserRule(t *testing.T) {
	cases := []struct {
		name string
		row  map[string]interface{}
		want bool
	}{
		{
			name: "active preference fact",
			row:  map[string]interface{}{"message_type": "memory_facts", "content": "The user prefers automated deployments over manual ones. | Involving: deployments"},
			want: true,
		},
		{
			name: "active conditional request observation",
			row:  map[string]interface{}{"message_type": memoryObservationType, "content": "Crystal Wilson requested that dates be formatted as MM/DD/YYYY when she asks about scheduling details."},
			want: true,
		},
		{
			name: "closed superseded rule",
			row:  map[string]interface{}{"message_type": "memory_facts", "content": "The user prefers manual deployments.", "invalid_at": "2026-01-01 00:00:00"},
			want: false,
		},
		{
			name: "assistant subject row",
			row:  map[string]interface{}{"message_type": "memory_facts", "content": "The assistant always replies with bullet points."},
			want: false,
		},
		{
			name: "plain event without rule cue",
			row:  map[string]interface{}{"message_type": "memory_facts", "content": "The user attended a conference in Austin."},
			want: false,
		},
		{
			name: "domain noun rule or passive requirement is not a standing user rule",
			row:  map[string]interface{}{"message_type": "memory_facts", "content": "The user wants to understand the complement rule in probability."},
			want: false,
		},
		{
			name: "passive system requirement is not a standing user rule",
			row:  map[string]interface{}{"message_type": "memory_facts", "content": "Two-factor authentication is required for accessing the platform."},
			want: false,
		},
	}
	for _, tc := range cases {
		if got := isStandingUserRule(tc.row); got != tc.want {
			t.Fatalf("%s: isStandingUserRule = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestSearchFactsWithArmsRuleChannelRecallsAndDedups(t *testing.T) {
	ruleFact := memoryTestRow("901", "The user requires dates to be formatted as MM/DD/YYYY when they ask about scheduling details. | Involving: scheduling", "2024-01-01 00:00:00", nil, map[string]interface{}{
		"message_type": "memory_facts",
		"session_id":   "s1",
	})
	ruleObsDup := memoryTestRow("902", "The user requires dates to be formatted as MM/DD/YYYY when they ask about scheduling details.", "2024-01-01 00:00:00", nil, map[string]interface{}{
		"message_type": memoryObservationType,
		"session_id":   "s1",
	})
	ruleClosed := memoryTestRow("903", "The user prefers DD/MM/YYYY dates.", "2024-01-01 00:00:00", nil, map[string]interface{}{
		"message_type": "memory_facts",
		"invalid_at":   "2024-02-01 00:00:00",
		"session_id":   "s1",
	})
	ruleAlsoInBm25 := memoryTestRow("904", "The user prefers morning meetings before 11am.", "2024-01-02 00:00:00", nil, map[string]interface{}{
		"message_type": "memory_facts",
		"session_id":   "s1",
	})
	meetingFact := memoryTestRow("101", "Next meeting with Alex is on March 5, 2024.", "2024-03-01 00:00:00", nil, map[string]interface{}{
		"message_type": "memory_facts",
		"session_id":   "s2",
	})

	svc := memoryFactsTestService(&armsRecordingEngine{
		answer: func(req *enginetypes.SearchRequest) ([]map[string]interface{}, error) {
			if _, hasIDs := req.Filter["message_id"]; hasIDs {
				// Step 2 ranking puts observation dup before fact so dedup upgrades to fact.
				return []map[string]interface{}{ruleObsDup, ruleFact, ruleAlsoInBm25}, nil
			}
			if len(req.MatchExprs) == 1 {
				if textExpr, ok := req.MatchExprs[0].(*enginetypes.MatchTextExpr); ok {
					if orig, _ := textExpr.ExtraOptions["original_query"].(string); orig == memoryRuleCueQuery {
						return []map[string]interface{}{ruleObsDup, ruleFact, ruleClosed, ruleAlsoInBm25, meetingFact}, nil
					}
				}
			}
			return []map[string]interface{}{meetingFact, ruleAlsoInBm25}, nil
		},
	})

	rows, code, err := svc.searchFactsWithArms(
		t.Context(),
		memoryFactsTestMemories(),
		map[string]interface{}{"message_type": []string{"memory_facts", memoryObservationType}},
		memoryValidityFilter{},
		"When is my next meeting with Alex?",
		10,
		0,
		map[string]interface{}{"arms": "bm25", "raw_quota": 0},
	)
	if err != nil || code != 0 {
		t.Fatalf("searchFactsWithArms() code=%v err=%v", code, err)
	}
	var ids []string
	for _, row := range rows {
		ids = append(ids, memoryStringParam(row["message_id"]))
	}
	if len(ids) != 3 {
		t.Fatalf("got rows %v, want 3 deduplicated rows (901, 904, 101)", ids)
	}
	if ids[0] != "901" || ids[1] != "904" || ids[2] != "101" {
		t.Fatalf("got row order %v, want [901 904 101]", ids)
	}
	if got := memoryStringParam(rows[0]["retrieval"]); got != "rule" {
		t.Fatalf("rule row retrieval = %q, want \"rule\"", got)
	}

	nearDup := dedupMemoryRuleRows([]map[string]interface{}{
		memoryTestRow("1", "The user prefers editing in short bursts of 30 minutes rather than marathon sessions.", "2024-01-01 00:00:00", nil, map[string]interface{}{"message_type": memoryObservationType}),
		memoryTestRow("2", "Crystal prefers editing in short bursts of 30 minutes rather than marathon sessions.", "2024-01-01 00:00:00", nil, map[string]interface{}{"message_type": "memory_facts"}),
		memoryTestRow("3", "The user prefers using AI-assisted editing tools for tone calibration.", "2024-01-02 00:00:00", nil, map[string]interface{}{"message_type": "memory_facts"}),
	}, 2)
	if len(nearDup) != 2 || memoryStringParam(nearDup[0]["message_id"]) != "1" || memoryStringParam(nearDup[1]["message_id"]) != "3" {
		t.Fatalf("dedupMemoryRuleRows near-dup = %v, want [1 3]", nearDup)
	}
}

func TestMemoryTopicOutlinesOrdersByTopicSeqWithoutMutatingSource(t *testing.T) {
	head := memoryTestRow("10", "Session 1 overview", "2024-03-01 00:00:00", nil, map[string]interface{}{
		"message_type": memoryTopicsMessageType, "session_id": "s1", "meta": `{"fact_type":"world"}`,
	})
	sub2 := memoryTestRow("12", "Second aspect", "2024-03-01 00:00:00", nil, map[string]interface{}{
		"message_type": memoryTopicsMessageType, "session_id": "s1", "meta": `{"fact_type":"world","topic_seq":2}`,
	})
	sub1 := memoryTestRow("11", "First aspect", "2024-03-01 00:00:00", nil, map[string]interface{}{
		"message_type": memoryTopicsMessageType, "session_id": "s1", "meta": `{"fact_type":"world","topic_seq":1}`,
	})
	// Deliberately feed sub2 before head and sub1 to verify TopicSeq sort.
	out := memoryTopicOutlines([]map[string]interface{}{sub2, head, sub1}, 8)
	if len(out) != 1 {
		t.Fatalf("got %d outline rows, want 1", len(out))
	}
	want := "Session 1 overview\n1. First aspect\n2. Second aspect"
	if got := memoryStringParam(out[0].Row["content"]); got != want {
		t.Fatalf("outline content = %q, want %q", got, want)
	}
	if got := memoryStringParam(head["content"]); got != "Session 1 overview" {
		t.Fatalf("source row mutated: %q", got)
	}
}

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
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	enginetypes "ragflow/internal/engine/types"
	"ragflow/internal/entity"
	"ragflow/internal/server/config"
)

func retrieveMemorySearch(svc *MemoryService, ctx context.Context, memoryID string, req MemorySearchRequest) ([]map[string]interface{}, common.ErrorCode, error) {
	req.MemoryIDs = []string{memoryID}
	return svc.SearchMessages(ctx, req)
}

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

func TestMemoryFusionAndChronologyOrderMessageIDs(t *testing.T) {
	const stamp = "2026-03-01 00:00:00"
	for _, pair := range []struct{ older, newer any }{
		{int64(9), "10"},
		{int64(9999999999999999), json.Number("10000000000000000")},
		{"item-a", "item-b"},
	} {
		older := memoryTestRow("a", "first", stamp, nil, map[string]any{"message_id": pair.older})
		newer := memoryTestRow("b", "second", stamp, nil, map[string]any{"message_id": pair.newer})
		fused := fuseMemoryArms([]memoryArmResult{
			{Name: "semantic", Rows: []map[string]any{older}},
			{Name: "bm25", Rows: []map[string]any{newer}},
		}, memoryRRFDefaultK, 0, nil)
		if len(fused) != 2 {
			t.Fatalf("fused %d rows, want 2", len(fused))
		}
		if got := fused[0].Row["message_id"]; got != pair.newer {
			t.Errorf("fusion broke the tie with %v, want %v", got, pair.newer)
		}
		page := groupMemoryPageByChronology(fused, len(fused))
		if got := page[0].Row["message_id"]; got != pair.older {
			t.Errorf("chronology starts with %v, want %v", got, pair.older)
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
		{"2026年3月14日发生了什么", "2026-03-14", "2026-03-14", true},
		{"2026年3月14号发生了什么", "2026-03-14", "2026-03-14", true},
		{"2026年3月发生了什么", "2026-03-01", "2026-03-31", true},
		{"在2026年发生了什么", "2026-01-01", "2026-12-31", true},
		{"自2026年", "2026-01-01", "2026-12-31", true},
		{"截至2026年", "2026-01-01", "2026-12-31", true},
		{"2026年以来有哪些变化", "2026-01-01", "2026-12-31", true},
		{"２０２６年３月１４日发生了什么？", "2026-03-14", "2026-03-14", true},
		{"２０２６－０３－１４", "2026-03-14", "2026-03-14", true},
		{"总结2026年报告", "", "", false},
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

func TestQuestionRelativeWindow(t *testing.T) {
	for _, tc := range []struct {
		question, date, start, end string
	}{
		{"上个月修了什么？", "2026-03-15", "2026-02-01", "2026-03-01"},
		{"What happened LAST month?", "2024-03-01 12:00:00", "2024-02-01", "2024-03-01"},
		{"本月修了什么？", "2026-12-30", "2026-12-01", "2027-01-01"},
		{"What happened yesterday?", "2026-03-01", "2026-02-28", "2026-03-01"},
		{"今天修了什么？", "2026-03-01", "2026-03-01", "2026-03-02"},
		{"昨天和客户谈了什么？", "2026-03-15", "2026-03-14", "2026-03-15"},
		{"What happened last month and why?", "2026-03-15", "2026-02-01", "2026-03-01"},
		{"Who did we speak to yesterday?", "2026-03-15", "2026-03-14", "2026-03-15"},
		{"What did we move from staging to production yesterday?", "2026-03-15", "2026-03-14", "2026-03-15"},
		{"Which messages from yesterday did we forward to Alice?", "2026-03-15", "2026-03-14", "2026-03-15"},
		{"What happened from yesterday to noon?", "2026-03-15", "", ""},
		{"昨天从公司到家路上遇到了谁？", "2026-03-15", "2026-03-14", "2026-03-15"},
		{"Compare the two designs we discussed yesterday", "2026-03-15", "2026-03-14", "2026-03-15"},
		{"今天修了什么？", "", "", ""},
		{"今天修了什么？", "invalid", "", ""},
		{"Compare yesterday with today", "2026-03-01", "", ""},
		{"What happened the day before yesterday?", "2026-03-01", "", ""},
		{"What changed from yesterday to now?", "2026-03-01", "", ""},
		{"What happened from March 1 to today?", "2026-03-15", "", ""},
		{"What happened from Mar. 1 to today?", "2026-03-15", "", ""},
		{"What happened from Mar.1 to today?", "2026-03-15", "", ""},
		{"What happened yesterday and Feb. 2?", "2026-03-15", "", ""},
		{"What happened between Jan. and today?", "2026-03-15", "", ""},
		{"What happened between March 1 and today?", "2026-03-15", "", ""},
		{"What did we fix on March 1 and today?", "2026-03-15", "", ""},
		{"从三月一日到今天发生了什么？", "2026-03-15", "", ""},
		{"截至今天，发布后发生了什么？", "2026-03-15", "", ""},
		{"今天与三月一日修了什么？", "2026-03-15", "", ""},
		{"What was scheduled yesterday through next Tuesday?", "2026-03-01", "", ""},
		{"Compare today with two days ago", "2026-03-01", "", ""},
		{"What happened on Monday versus today?", "2026-03-01", "", ""},
		{"What happened on Monday and today?", "2026-03-01", "", ""},
		{"Compare what we fixed today with what we fixed on 1 February", "2026-03-01", "", ""},
		{"今天和周一分别修了什么？", "2026-03-01", "", ""},
		{"昨天和星期三修了什么？", "2026-03-01", "", ""},
		{"前天和今天分别修了什么？", "2026-03-01", "", ""},
		{"上个月和 1 月相比有什么变化？", "2026-03-01", "", ""},
		{"昨天之前修了什么？", "2026-03-01", "", ""},
		{"Today or in March 2025?", "2026-03-01", "", ""},
		{"2026年3月和今天有什么区别", "2026-03-15", "", ""},
		{"２０２６年３月和今天有什么区别", "2026-03-15", "", ""},
		{"在2026年和今天有什么区别", "2026-03-15", "", ""},
		{"从今天开始。别的，到中午", "2026-03-15", "2026-03-15", "2026-03-16"},
		{"从今天开始！别的，到中午", "2026-03-15", "2026-03-15", "2026-03-16"},
		{"What happened?", "2026-03-01", "", ""},
	} {
		window := memoryQuestionRelativeWindow(tc.question, tc.date, memoryValidityFilter{})
		if tc.start == "" {
			if window.active() {
				t.Errorf("%q (%s): unexpected window %+v", tc.question, tc.date, window)
			}
			continue
		}
		if !window.active() || window.Start.Format("2006-01-02") != tc.start || window.End.Format("2006-01-02") != tc.end {
			t.Errorf("%q (%s): got %+v, want [%s,%s)", tc.question, tc.date, window, tc.start, tc.end)
		}
	}
	window := memoryQuestionRelativeWindow("last month", "2026-04-01T00:15:00-04:00", memoryValidityFilter{})
	if window.Start.UTC().Format(time.RFC3339) != "2026-03-01T04:00:00Z" ||
		window.End.UTC().Format(time.RFC3339) != "2026-04-01T04:00:00Z" {
		t.Fatalf("RFC3339 offset did not define the calendar: %+v", window)
	}
	for _, validity := range []memoryValidityFilter{{hasFrom: true}, {hasTo: true}} {
		if window := memoryQuestionRelativeWindow("last month", "2026-03-15", validity); window.active() {
			t.Fatalf("explicit filter %+v did not take precedence: %+v", validity, window)
		}
	}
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

// TestHeadDepthAndArmLimitPinBudgetBounds verifies fixed page-one head depths
// (independent of offset) and dynamic per-arm scaling bounded by deployment caps.
func TestHeadDepthAndArmLimitPinBudgetBounds(t *testing.T) {
	cfg := config.DefaultMemoryConfig().Retrieval
	const topN = 60
	if got := memoryHeadDepth(topN, false, cfg); got != topN*memoryNoRerankDepthFactor {
		t.Fatalf("head depth without reranker = %d, want %d", got, topN*memoryNoRerankDepthFactor)
	}
	if got := memoryHeadDepth(topN, true, cfg); got != topN*memoryRerankDepthFactor {
		t.Fatalf("head depth with reranker = %d, want %d", got, topN*memoryRerankDepthFactor)
	}
	custom := config.MemoryRetrievalConfig{ArmCandidateCap: 25, FusionPoolCap: 80, RerankPoolCap: 40}
	if got := memoryHeadDepth(100, true, custom); got != 40 {
		t.Fatalf("capped rerank head depth = %d, want 40", got)
	}
	if got := memoryHeadDepth(100, false, custom); got != 80 {
		t.Fatalf("capped no-rerank head depth = %d, want 80", got)
	}

	svc := NewMemoryService(nil, nil)
	for _, tc := range []struct {
		topN int
		want int
	}{
		{1, 30}, {10, 30}, {20, 60}, {40, 120}, {100, 120},
	} {
		if got := svc.memoryArmLimit(tc.topN); got != tc.want {
			t.Fatalf("memoryArmLimit(%d) = %d, want %d", tc.topN, got, tc.want)
		}
	}
	cappedSvc := NewMemoryService(nil, nil, WithMemoryConfig(config.MemoryConfig{Retrieval: custom}))
	if got := cappedSvc.memoryArmLimit(10); got != 25 {
		t.Fatalf("capped memoryArmLimit(10) = %d, want 25", got)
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

	zhQuoted := memoryQuestionEntityKeys("你看过《三体》和「流浪地球」还有『基地』及《不配对」吗？")
	for _, want := range []string{"三体", "流浪地球", "基地"} {
		found := false
		for _, key := range zhQuoted {
			if key == want {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("chinese quoted keys = %v, want %q", zhQuoted, want)
		}
	}
	for _, key := range zhQuoted {
		if strings.Contains(key, "不配对") {
			t.Fatalf("unpaired bracket leaked into keys: %v", zhQuoted)
		}
	}

	fullWidthKeys := memoryQuestionEntityKeys("Ａｃｍｅ 搬到哪里了？")
	if len(fullWidthKeys) != 1 || fullWidthKeys[0] != "acme" {
		t.Fatalf("full-width keys = %v, want [acme]", fullWidthKeys)
	}
}

func TestMemoryGraphArmChineseAndWidthSeeds(t *testing.T) {
	run := func(question string, seeds []map[string]interface{}) []int64 {
		t.Helper()
		var gotIDs []int64
		engine := &armsRecordingEngine{
			answer: func(req *enginetypes.SearchRequest) ([]map[string]interface{}, error) {
				if types, _ := req.Filter["message_type"].([]string); len(types) == 1 && types[0] == memoryEntityMessageType {
					return seeds, nil
				}
				for _, raw := range req.Filter["message_id"].([]interface{}) {
					gotIDs = append(gotIDs, raw.(int64))
				}
				return nil, nil
			},
		}
		svc := memoryFactsTestService(engine)
		if _, err := svc.memoryGraphArm(t.Context(), memoryFactsTestMemories(), map[string]interface{}{"message_type": []string{"memory_facts"}}, question, 10); err != nil {
			t.Fatalf("memoryGraphArm(%q): %v", question, err)
		}
		return gotIDs
	}

	seed := func(name string, aliases []string, ids ...int64) map[string]interface{} {
		return map[string]interface{}{
			"content": name,
			"meta":    encodeMemoryRowMeta(memoryRowMeta{Aliases: aliases, SourceMessageIDs: ids}),
		}
	}

	if got := run("我在北京市第一医院看了什么科？", []map[string]interface{}{
		seed("北京市第一医院", nil, 101),
		seed("协和医院", nil, 202),
	}); len(got) != 1 || got[0] != 101 {
		t.Fatalf("chinese seed match = %v, want [101]", got)
	}

	if got := run("我之前用过 ＡＩ 吗？", []map[string]interface{}{
		seed("ai", nil, 11),
		seed("数据库", nil, 22),
	}); len(got) != 1 || got[0] != 11 {
		t.Fatalf("full-width query vs half-width seed = %v, want [11]", got)
	}

	if got := run("我去了北京，第一医院看病", []map[string]interface{}{
		seed("第一医院", []string{"北京・第一医院"}, 33),
		seed("上海医院", nil, 44),
	}); len(got) != 1 || got[0] != 33 {
		t.Fatalf("full-width punctuation alias match = %v, want [33]", got)
	}

	// Short Latin entity "AI" must not substring-match "email".
	if got := run("What is my email Setup?", []map[string]interface{}{
		seed("AI", nil, 55),
		seed("Setup", nil, 66),
	}); len(got) != 1 || got[0] != 66 {
		t.Fatalf("short latin false positive check = %v, want [66]", got)
	}
	if got := run("What is my email?", []map[string]interface{}{
		seed("AI", nil, 55),
		seed("Other", nil, 66),
	}); len(got) != 2 || got[0] != 55 || got[1] != 66 {
		t.Fatalf("short latin zero-hit fallback = %v, want [55 66]", got)
	}

	// Zero matches fall back to every seed, and a 1-rune CJK entity does not substring-match.
	if got := run("我很紧张", []map[string]interface{}{
		seed("张", nil, 77),
		seed("李", nil, 88),
	}); len(got) != 2 || got[0] != 77 || got[1] != 88 {
		t.Fatalf("1-rune CJK / zero-hit fallback = %v, want [77 88]", got)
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

	coveredFact := memoryTestRow("11", "Caching reduced dashboard latency to 250 milliseconds.", "2026-03-14 09:30:00", nil, nil)
	otherFact := memoryTestRow("12", "The main branch reached 165 merged commits.", "2026-03-14 09:30:00", nil, nil)
	raw := memoryTestRow("10", "Caching reduced dashboard latency to 250 milliseconds.", "2026-03-14 09:30:00", nil,
		map[string]interface{}{"message_type": "raw"})
	service := NewMemoryService(nil, &armsRecordingEngine{
		answer: func(req *enginetypes.SearchRequest) ([]map[string]interface{}, error) {
			if types, _ := req.Filter["message_type"].([]string); len(types) == 1 {
				switch types[0] {
				case memoryTopicsMessageType:
					return []map[string]interface{}{{"session_id": "s1"}}, nil
				case memoryTranscriptMessageType:
					return []map[string]interface{}{raw}, nil
				}
			}
			return []map[string]interface{}{coveredFact, otherFact}, nil
		},
	}, WithMemoryConfig(config.MemoryConfig{TraceDir: dir}))
	rows, code, err := service.searchFactsWithArms(t.Context(), memoryFactsTestMemories(),
		map[string]interface{}{"message_type": []string{"memory_facts"}}, nil, memoryValidityFilter{},
		"Summarize the project", 3, 0,
		map[string]interface{}{"arms": "bm25", "transcript_quota": 1, "fact_trace_id": "test-trace"})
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

func TestMemoryTemporalRelativeWindowChangesOnlyTemporalCandidates(t *testing.T) {
	setupMemoryMessageTestDB(t)
	row := func(id, stamp, until string) map[string]interface{} {
		return memoryTestRow(id, "evidence "+id, stamp, nil, map[string]interface{}{"invalid_at": until})
	}
	newer := row("newer", "2026-03-01 00:00:00", "")
	end := row("end", "2026-02-28 23:59:59", "")
	start := row("start", "2026-02-01 00:00:00", "")
	before := row("before", "2026-01-31 23:59:59", "")
	closed := row("closed", "2026-02-01 00:00:00", "2026-02-15 00:00:00")
	timeless := row("timeless", "", "")

	for _, tc := range []struct {
		name, question, date, arms, asOf, from string
		wantTemporal, wantBM25                 []string
	}{
		{name: "relative boundaries", question: "上个月修了什么？", date: "2026-03-15", arms: "bm25,temporal", wantTemporal: []string{"end", "start", "closed"}, wantBM25: []string{"newer"}},
		{name: "relative and explicit as-of", question: "What did we fix last month?", date: "2026-03-15", arms: "bm25,temporal", asOf: "2026-02-15 00:00:00", wantTemporal: []string{"start"}},
		{name: "as-of leaves Temporal empty", question: "What did we fix last month?", date: "2026-03-15", arms: "bm25,temporal", asOf: "2026-01-31 23:59:59", wantBM25: []string{"before"}},
		{name: "explicit from wins", question: "What did we fix last month?", date: "2026-03-15", arms: "temporal", from: "2026-03-01 00:00:00", wantTemporal: []string{"newer", "timeless"}},
		{name: "invalid date keeps explicit arm", question: "What did we fix last month?", date: "invalid", arms: "temporal", wantTemporal: []string{"newer", "end", "start", "before", "closed", "timeless"}},
		{name: "unspecified arm is gated by meaningful periods only", question: "What did we fix?", date: "2026-03-15", wantBM25: []string{"newer", "before"}},
		{name: "relative period enables Temporal by default", question: "上个月修了什么？", date: "2026-03-15", wantTemporal: []string{"end", "start", "closed"}, wantBM25: []string{"newer", "before"}},
		{name: "ordinary conjunction preserves Temporal", question: "What happened last month and why?", date: "2026-03-15", wantTemporal: []string{"end", "start", "closed"}, wantBM25: []string{"newer", "before"}},
		{name: "conjoined dates retain original recall", question: "What happened last month and on March 1?", date: "2026-03-15", wantBM25: []string{"newer", "before"}},
		{name: "Chinese ordinary conjunction preserves Temporal", question: "昨天和客户谈了什么？", date: "2026-03-02", wantTemporal: []string{"newer"}, wantBM25: []string{"newer", "before"}},
		{name: "Chinese conjoined dates retain original recall", question: "今天和周一分别修了什么？", date: "2026-03-01", wantBM25: []string{"newer", "before"}},
		{name: "English range with an abbreviated month retains original recall", question: "What happened from Feb. 1 to today?", date: "2026-03-01", wantBM25: []string{"newer", "before"}},
		{name: "Chinese range retains original recall", question: "从二月一日到今天发生了什么？", date: "2026-03-01", wantBM25: []string{"newer", "before"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			validity, err := parseMemoryValidityFilter(map[string]interface{}{"as_of": tc.asOf, "valid_at_from": tc.from})
			if err != nil {
				t.Fatal(err)
			}
			backend := &armsRecordingEngine{answer: func(req *enginetypes.SearchRequest) ([]map[string]interface{}, error) {
				if types, _ := req.Filter["message_type"].([]string); slices.Contains(types, memoryEntityMessageType) {
					return nil, nil
				}
				if req.OrderBy != nil {
					return []map[string]interface{}{newer, end, start, before, closed, timeless}, nil
				}
				if tc.asOf == "2026-01-31 23:59:59" || tc.arms == "" {
					return []map[string]interface{}{newer, before}, nil
				}
				return []map[string]interface{}{newer}, nil
			}}
			svc := memoryFactsTestService(backend)
			params := map[string]interface{}{"query_date": tc.date, "arms": tc.arms, "transcript_quota": 0, "topic_quota": 0}
			rows, code, err := svc.searchFactsWithArms(t.Context(), memoryFactsTestMemories(),
				map[string]interface{}{"message_type": []string{"memory_facts"}}, nil, validity, tc.question, 10, 0, params)
			if err != nil || code != 0 {
				t.Fatalf("recall returned code %v, error %v", code, err)
			}
			var temporal, bm25 []string
			for _, row := range rows {
				arms := strings.Split(memoryStringParam(row["retrieval"]), ",")
				id := memoryStringParam(row["message_id"])
				if slices.Contains(arms, "temporal") {
					temporal = append(temporal, id)
				}
				if slices.Contains(arms, "bm25") {
					bm25 = append(bm25, id)
				}
			}
			slices.Sort(temporal)
			slices.Sort(bm25)
			slices.Sort(tc.wantTemporal)
			slices.Sort(tc.wantBM25)
			if !slices.Equal(temporal, tc.wantTemporal) || !slices.Equal(bm25, tc.wantBM25) {
				t.Fatalf("Temporal IDs %v, BM25 IDs %v, want %v and %v", temporal, bm25, tc.wantTemporal, tc.wantBM25)
			}
		})
	}
}

func TestMemoryExplicitValidityFiltersSupplementalEvidence(t *testing.T) {
	const old, eligible, newDate = "2026-01-01 00:00:00", "2026-02-01 00:00:00", "2026-03-01 00:00:00"
	row := func(id, date, kind, session string) map[string]interface{} {
		return memoryTestRow(id, id+" body", date, nil, map[string]interface{}{"message_type": kind, "session_id": session})
	}
	topics := []map[string]interface{}{
		row("topic-outside", old, memoryTopicsMessageType, "old"),
		row("mixed-outline-outside", old, memoryTopicsMessageType, "mixed"),
		row("mixed-outline-inside", eligible, memoryTopicsMessageType, "mixed"),
		row("outline-inside", eligible, memoryTopicsMessageType, "valid"),
	}
	service := memoryFactsTestService(&armsRecordingEngine{
		answer: func(req *enginetypes.SearchRequest) ([]map[string]interface{}, error) {
			types, _ := req.Filter["message_type"].([]string)
			switch types[0] {
			case memoryTopicsMessageType:
				return topics, nil
			case memoryTranscriptMessageType:
				session := req.Filter["session_id"].(string)
				return []map[string]interface{}{
					row("transcript-outside-"+session, old, memoryTranscriptMessageType, session),
					row("transcript-inside-"+session, eligible, memoryTranscriptMessageType, session),
				}, nil
			case memoryEntityMessageType:
				return []map[string]interface{}{
					row("entity-outside", newDate, memoryEntityMessageType, "valid"),
					row("entity-inside", eligible, memoryEntityMessageType, "valid"),
				}, nil
			case "raw":
				session := req.Filter["session_id"].(string)
				if session == "mixed" {
					return []map[string]interface{}{row("lead-outside", old, "raw", session)}, nil
				}
				return []map[string]interface{}{row("lead-inside", eligible, "raw", session)}, nil
			default:
				return []map[string]interface{}{row("fact-inside", eligible, "memory_facts", "valid"),
					row("fact-outside", newDate, "memory_facts", "valid")}, nil
			}
		},
	})
	validity, err := parseMemoryValidityFilter(map[string]interface{}{"valid_at_from": eligible, "valid_at_to": eligible})
	if err != nil {
		t.Fatal(err)
	}
	for _, explicitTopicQuota := range []bool{false, true} {
		params := map[string]interface{}{"arms": "bm25", "transcript_quota": 6, "entity_quota": 2}
		if explicitTopicQuota {
			params["topic_quota"] = 2
		} else {
			params["overview_quota"] = 2
		}
		rows, code, err := service.searchFactsWithArms(t.Context(), memoryFactsTestMemories(),
			map[string]interface{}{"message_type": []string{"memory_facts"}}, nil, validity, "Tell me what happened", 12, 0, params)
		if err != nil || code != 0 {
			t.Fatalf("recall returned code %v, error %v", code, err)
		}
		var contents strings.Builder
		for _, row := range rows {
			contents.WriteString(memoryStringParam(row["content"]))
			contents.WriteByte('\n')
		}
		body := contents.String()
		if strings.Contains(body, "outside") {
			t.Fatalf("ineligible evidence leaked onto the page: %s", body)
		}
		for _, want := range []string{"fact-inside", "transcript-inside", "entity-inside", "mixed-outline-inside", "outline-inside"} {
			if !strings.Contains(body, want) {
				t.Errorf("eligible %s missing (explicit topic quota %v): %s", want, explicitTopicQuota, body)
			}
		}
		if got := strings.Contains(body, "lead-inside"); got == explicitTopicQuota {
			t.Errorf("raw lead attached = %v with explicit topic quota %v: %s", got, explicitTopicQuota, body)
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
		nil,
		memoryValidityFilter{},
		"Where does Alice work?",
		10,
		0,
		map[string]interface{}{"arms": "bm25,graph"},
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
		nil,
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
		nil,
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

// TestMemoryTranscriptQuotaParam pins the transcript quota: absent or non-positive keeps
// the page facts-only, which every existing caller relies on.
func TestMemoryTranscriptQuotaParam(t *testing.T) {
	cases := []struct {
		name   string
		params map[string]interface{}
		want   int
	}{
		{name: "absent", params: map[string]interface{}{}, want: 0},
		{name: "int", params: map[string]interface{}{"transcript_quota": 12}, want: 12},
		{name: "string", params: map[string]interface{}{"transcript_quota": "8"}, want: 8},
		{name: "zero", params: map[string]interface{}{"transcript_quota": 0}, want: 0},
		{name: "negative", params: map[string]interface{}{"transcript_quota": -2}, want: 0},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if got := memoryTranscriptQuotaParam(testCase.params); got != testCase.want {
				t.Fatalf("transcript_quota = %d, want %d", got, testCase.want)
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

func TestSearchFactsRawAgentCharsOnlyChangesReturnedRaw(t *testing.T) {
	setupMemoryMessageTestDB(t)
	seedMemoryMessages(t)
	const raw = "User Input: test\nAgent Response: "
	content := raw + strings.Repeat("好", 2500)
	source := map[string]interface{}{"message_id": "42", "message_type": "raw", "content": content}
	docEngine := &memoryMessageDocEngine{searchResp: &enginetypes.SearchResult{
		Total: 2, Chunks: []map[string]interface{}{
			source,
			{"message_id": "43", "message_type": memoryTranscriptMessageType, "content": content},
		},
	}}
	svc := &MemoryService{memoryDAO: dao.NewMemoryDAO(), db: dao.DB, docEngine: docEngine}
	t.Run("empty query never trims raw", func(t *testing.T) {
		types := []string{"raw", memoryTranscriptMessageType}
		for _, limit := range []*int{nil, new(0), new(300)} {
			rows, code, err := retrieveMemorySearch(svc, serviceTestContext(t, "user-1", "user-1"), "mem-owned", MemorySearchRequest{Types: types, RawAgentChars: limit})
			if err != nil || code != 0 || len(rows) != 2 || rows[0]["content"] != content || rows[1]["content"] != content {
				t.Fatalf("raw_agent_chars=%v rows=%v code=%v err=%v", limit, rows, code, err)
			}
		}
	})
	t.Run("non-empty query caps raw content only", func(t *testing.T) {
		for _, tc := range []struct {
			params *int
			want   string
		}{
			{nil, raw + strings.Repeat("好", 1200) + "... [omitted 1300 chars]"},
			{new(0), content},
			{new(300), raw + strings.Repeat("好", 300) + "... [omitted 2200 chars]"},
			{new(5000), content},
		} {
			rows, code, err := retrieveMemorySearch(svc, serviceTestContext(t, "user-1", "user-1"), "mem-owned", MemorySearchRequest{Query: "find", Types: []string{"raw"}, RawAgentChars: tc.params})
			if err != nil || code != 0 || len(rows) != 1 || rows[0]["message_id"] != "42" || rows[0]["content"] != tc.want || source["content"] != content {
				t.Fatalf("params=%v rows=%v code=%v err=%v", tc.params, rows, code, err)
			}
		}
		rows := []map[string]interface{}{
			{"message_id": "42", "message_type": "raw", "content": content},
			{"message_id": "43", "message_type": memoryTranscriptMessageType, "content": content},
		}
		originalRaw := rows[0]
		got := applyMemorySearchRawAgentChars(rows, new(300))
		if got[0]["content"] != raw+strings.Repeat("好", 300)+"... [omitted 2200 chars]" || got[1]["content"] != content || originalRaw["content"] != content {
			t.Fatalf("applyMemorySearchRawAgentChars changed non-raw or source content: %v", got)
		}
	})
}

func TestSearchMemoryRawSkipsLegacyMemoriesWithoutChunks(t *testing.T) {
	service := memoryFactsTestService(&armsRecordingEngine{
		answer: func(*enginetypes.SearchRequest) ([]map[string]interface{}, error) { return nil, nil },
	})
	rows, err := service.searchMemoryRaw(t.Context(), memoryFactsTestMemories(),
		map[string]interface{}{"memory_id": []string{"mem-1"}, "message_type": []string{"memory_facts"}},
		nil,
		"summarize the project", 0.2, 6)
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
			nil,
			memoryValidityFilter{},
			"What targets did I set?",
			30,
			0,
			map[string]interface{}{"arms": "bm25", "transcript_quota": 6},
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

	t.Run("reserves_space_for_observations_after_transcript_quota", func(t *testing.T) {
		factsAndObs := make([]map[string]interface{}, 0, 10)
		// Four transcript rows leave six slots subject to the observation quota.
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
			nil,
			memoryValidityFilter{},
			"Give me a project update",
			10,
			0,
			map[string]interface{}{"arms": "bm25", "transcript_quota": 4, "overview_quota": 1, "observation_quota": 0.4},
		)
		if err != nil || code != 0 || len(rows) != 10 {
			t.Fatalf("searchFactsWithArms() len=%d code=%v err=%v", len(rows), code, err)
		}
		observations := 0
		factsCount := 0
		transcriptCount := 0
		topicCount := 0
		for _, row := range rows {
			switch row["message_type"] {
			case memoryObservationType:
				observations++
			case "memory_facts":
				factsCount++
			case memoryTranscriptMessageType:
				transcriptCount++
			case memoryTopicsMessageType:
				topicCount++
			}
		}
		if transcriptCount != 4 || observations != 2 || factsCount != 3 || topicCount != 1 {
			t.Fatalf("returned transcript=%d facts=%d observations=%d topics=%d, want 4/3/2/1", transcriptCount, factsCount, observations, topicCount)
		}
	})
}

// TestSearchFactsDefaultDisablesAutoSupplementsAndHonorsExplicitQuotas pins
// that omitted supplemental quotas issue zero topic/transcript/raw/entity reads
// while explicit quotas remain honored on demand.
func TestSearchFactsDefaultDisablesAutoSupplementsAndHonorsExplicitQuotas(t *testing.T) {
	topics := []map[string]interface{}{
		{"id": "t1", "message_id": int64(101), "message_type": memoryTopicsMessageType, "session_id": "s1", "valid_at": "2024-01-01 00:00:00", "content": "topic 1"},
		{"id": "t2", "message_id": int64(102), "message_type": memoryTopicsMessageType, "session_id": "s2", "valid_at": "2024-02-01 00:00:00", "content": "topic 2"},
		{"id": "t3", "message_id": int64(103), "message_type": memoryTopicsMessageType, "session_id": "s3", "valid_at": "2024-03-01 00:00:00", "content": "topic 3"},
	}
	facts := make([]map[string]interface{}, 0, 8)
	for i := 1; i <= 8; i++ {
		facts = append(facts, memoryTestRow(fmt.Sprintf("f%d", i), fmt.Sprintf("fact %d", i), "2024-03-01 00:00:00", nil, nil))
	}

	backend := &armsRecordingEngine{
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
	}
	service := memoryFactsTestService(backend)

	// Default recall (limit=10) queries only main arms with scaled arm_limit=30 and MatchTextExpr.TopN=30.
	rows, code, err := service.searchFactsWithArms(
		t.Context(),
		memoryFactsTestMemories(),
		map[string]interface{}{"message_type": []string{"memory_facts"}},
		nil,
		memoryValidityFilter{},
		"In which order did I discuss these topics?",
		10,
		0,
		map[string]interface{}{"arms": "bm25"},
	)
	if err != nil || code != 0 || len(rows) != 8 {
		t.Fatalf("default searchFactsWithArms() len=%d code=%v err=%v", len(rows), code, err)
	}
	if len(backend.requests) != 1 {
		t.Fatalf("default limit=10 issued %d searches, want 1 (no supplemental reads)", len(backend.requests))
	}
	if backend.requests[0].Limit != 30 {
		t.Fatalf("default limit=10 arm Limit=%d, want 30", backend.requests[0].Limit)
	}
	if expr, ok := backend.requests[0].MatchExprs[0].(*enginetypes.MatchTextExpr); !ok || expr.TopN != 30 {
		t.Fatalf("default limit=10 MatchTextExpr.TopN=%#v, want 30", backend.requests[0].MatchExprs[0])
	}
	for _, row := range rows {
		if row["message_type"] != "memory_facts" {
			t.Fatalf("unexpected row type %q in default recall", row["message_type"])
		}
	}

	// Explicit caller transcript_quota=6 on topN=8 stays honored (6 transcript + 2 facts).
	explicitRows, code, err := service.searchFactsWithArms(
		t.Context(),
		memoryFactsTestMemories(),
		map[string]interface{}{"message_type": []string{"memory_facts"}},
		nil,
		memoryValidityFilter{},
		"What targets did I set?",
		8,
		0,
		map[string]interface{}{"arms": "bm25", "transcript_quota": 6},
	)
	if err != nil || code != 0 || len(explicitRows) != 8 {
		t.Fatalf("explicit transcript_quota searchFactsWithArms() len=%d code=%v err=%v", len(explicitRows), code, err)
	}
	explicitTx := 0
	for _, row := range explicitRows {
		if row["message_type"] == memoryTranscriptMessageType {
			explicitTx++
		}
	}
	if explicitTx != 6 {
		t.Fatalf("explicit transcript_quota=6 kept %d transcript rows, want 6", explicitTx)
	}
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
	params := map[string]interface{}{"arms": "bm25", "transcript_quota": 0, "entity_quota": 0, "topic_quota": 0, "observation_quota": 0.25}
	seen := make(map[string]bool)
	for offset := 0; offset < len(input); offset += 4 {
		rows, code, err := svc.searchFactsWithArms(t.Context(), memoryFactsTestMemories(), map[string]interface{}{"message_type": []string{"memory_facts", memoryObservationType}}, nil, memoryValidityFilter{}, "project update", 4, offset, params)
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
	params := map[string]interface{}{"arms": "bm25", "transcript_quota": 0, "entity_quota": 0, "topic_quota": 1}
	seen := make(map[string]bool)
	for offset := 0; offset < 7; offset += 3 {
		rows, code, err := svc.searchFactsWithArms(t.Context(), memoryFactsTestMemories(), map[string]interface{}{"message_type": []string{"memory_facts", memoryObservationType}}, nil, memoryValidityFilter{}, "project update", 3, offset, params)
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

func TestMemoryLeadExcerptSamplesTimelineWithinLimit(t *testing.T) {
	var b strings.Builder
	b.WriteString("START")
	for i := 0; i < 8000; i++ {
		b.WriteByte(byte('a' + i%26))
	}
	b.WriteString("END")
	out := memoryLeadExcerpt(b.String(), 1200)
	if !strings.HasPrefix(out, "START") || !strings.HasSuffix(out, "END") {
		t.Fatalf("excerpt must keep the opening and latest state: %q", out)
	}
	if len([]rune(out)) > 1200+100 {
		t.Fatalf("excerpt length = %d, want near 1200", len([]rune(out)))
	}
	if strings.Count(out, " ... ") < 2 {
		t.Fatalf("excerpt should sample across the timeline: %q", out)
	}
}

func TestAttachSessionLeadExcerptsMatchesBySession(t *testing.T) {
	outlines := []*memoryFusionScore{
		{Row: map[string]interface{}{"session_id": "s1", "content": "outline-1"}},
		{Row: map[string]interface{}{"session_id": "s2", "content": "outline-2"}},
	}
	leads := []map[string]interface{}{
		{"session_id": "s1", "content": strings.Repeat("x", 100) + "lead-1"},
	}
	attachSessionLeadExcerpts(outlines, leads, 300)
	if got := memoryStringParam(outlines[0].Row["content"]); !strings.Contains(got, "outline-1") || !strings.Contains(got, "lead-1") {
		t.Fatalf("s1 content = %q, want outline and lead", got)
	}
	if got := memoryStringParam(outlines[1].Row["content"]); got != "outline-2" {
		t.Fatalf("s2 content = %q, want outline unchanged", got)
	}
}

func TestSearchFactsRRFAGCrossDatePagination(t *testing.T) {
	rows := []map[string]interface{}{
		memoryTestRow("A", "row A", "2026-03-01 00:00:00", nil, map[string]interface{}{"session_id": "s1"}),
		memoryTestRow("B", "row B", "2026-03-01 00:00:00", nil, map[string]interface{}{"session_id": "s1"}),
		memoryTestRow("C", "row C", "2026-03-01 00:00:00", nil, map[string]interface{}{"session_id": "s1"}),
		memoryTestRow("D", "row D", "2026-03-01 00:00:00", nil, map[string]interface{}{"session_id": "s1"}),
		memoryTestRow("E", "row E", "2026-03-01 00:00:00", nil, map[string]interface{}{"session_id": "s1"}),
		memoryTestRow("F", "row F", "2026-03-01 00:00:00", nil, map[string]interface{}{"session_id": "s1"}),
		memoryTestRow("G", "row G", "2026-02-01 00:00:00", nil, map[string]interface{}{"session_id": "s2"}),
	}
	svc := memoryFactsTestService(&armsRecordingEngine{
		answer: func(req *enginetypes.SearchRequest) ([]map[string]interface{}, error) {
			return rows, nil
		},
	})
	wantPages := map[int][]string{
		0: {"A", "B"},
		2: {"C", "D"},
		4: {"E", "F"},
		6: {"G"},
		8: {},
	}
	var merged []string
	// Interleaved offset order ensures pagination never depends on call history.
	for _, offset := range []int{0, 6, 2, 8, 4} {
		page, code, err := svc.searchFactsWithArms(
			t.Context(), memoryFactsTestMemories(),
			map[string]interface{}{"message_type": []string{"memory_facts"}},
			map[string]struct{}{"memory_facts": {}},
			memoryValidityFilter{}, "q", 2, offset,
			map[string]interface{}{"arms": "bm25"},
		)
		if err != nil || code != 0 {
			t.Fatalf("offset=%d code=%v err=%v", offset, code, err)
		}
		var ids []string
		for _, row := range page {
			ids = append(ids, memoryStringParam(row["message_id"]))
		}
		if len(ids) == 0 && len(wantPages[offset]) == 0 {
			continue
		}
		if !slices.Equal(ids, wantPages[offset]) {
			t.Fatalf("offset=%d got %v, want %v", offset, ids, wantPages[offset])
		}
	}
	for _, offset := range []int{0, 2, 4, 6} {
		merged = append(merged, wantPages[offset]...)
	}
	if !slices.Equal(merged, []string{"A", "B", "C", "D", "E", "F", "G"}) {
		t.Fatalf("merged=%v", merged)
	}
}

func TestSearchFactsRerankHeadConstantAcrossOffsetsAndTailReachable(t *testing.T) {
	setupMemoryMessageTestDB(t)
	seedMemoryMessages(t)
	t.Setenv("ALLOW_ANY_HOST", "1")

	var seenDocs [][]string
	failRerank := false
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		body, _ := io.ReadAll(req.Body)
		if failRerank {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = io.WriteString(w, "boom")
			return
		}
		var parsed struct {
			Documents []string `json:"documents"`
		}
		_ = json.Unmarshal(body, &parsed)
		seenDocs = append(seenDocs, parsed.Documents)
		results := make([]map[string]interface{}, len(parsed.Documents))
		for i := range parsed.Documents {
			// Reverse the head order so reranked positions clearly differ from RRF order.
			results[i] = map[string]interface{}{
				"index":           i,
				"relevance_score": float64(i+1) / float64(len(parsed.Documents)),
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"results": results})
	}))
	t.Cleanup(provider.Close)

	extra, err := json.Marshal(map[string]string{"base_url": provider.URL})
	if err != nil {
		t.Fatal(err)
	}
	for _, record := range []interface{}{
		&entity.TenantModelProvider{ID: "rr-provider", UserID: "user-1", TenantID: "user-1", ProviderName: "Jina"},
		&entity.TenantModelInstance{ID: "rr-instance", ProviderID: "rr-provider", InstanceName: "rr-fixture", APIKey: "fixture-key", Status: "active", Extra: string(extra)},
		&entity.TenantModel{ID: "rr-model", ModelName: "rr-model", ProviderID: "rr-provider", InstanceID: "rr-instance", ModelType: int(entity.ModelTypeRerank), Status: "active", Extra: "{}"},
	} {
		if err := dao.DB.Create(record).Error; err != nil {
			t.Fatal(err)
		}
	}

	// 14 facts on one day so date balance does not reshuffle; limit=2 gives rerank head=10 and tail=4.
	rows := make([]map[string]interface{}, 0, 14)
	for i := 1; i <= 14; i++ {
		rows = append(rows, memoryTestRow(fmt.Sprintf("%d", i), fmt.Sprintf("fact %02d", i), "2026-03-01 00:00:00", nil, map[string]interface{}{"session_id": "s1"}))
	}
	rerankID := "rr-model"
	mem := &entity.Memory{ID: "mem-owned", TenantID: "user-1", EmbdID: "emb-1", RerankID: &rerankID}
	svc := &MemoryService{
		memoryDAO: dao.NewMemoryDAO(),
		db:        dao.DB,
		docEngine: &armsRecordingEngine{answer: func(req *enginetypes.SearchRequest) ([]map[string]interface{}, error) { return rows, nil }},
	}

	seen := make(map[string]bool)
	var collected []string
	for _, offset := range []int{0, 2, 4, 6, 8, 10, 12, 14} {
		page, code, err := svc.searchFactsWithArms(
			t.Context(), []*entity.Memory{mem},
			map[string]interface{}{"message_type": []string{"memory_facts"}},
			map[string]struct{}{"memory_facts": {}},
			memoryValidityFilter{}, "q", 2, offset,
			map[string]interface{}{"arms": "bm25"},
		)
		if err != nil || code != 0 {
			t.Fatalf("offset=%d code=%v err=%v", offset, code, err)
		}
		if offset == 14 && len(page) != 0 {
			t.Fatalf("offset=14 got %d rows, want 0", len(page))
		}
		for _, row := range page {
			id := memoryStringParam(row["message_id"])
			if seen[id] {
				t.Fatalf("offset=%d duplicated id %s", offset, id)
			}
			seen[id] = true
			collected = append(collected, id)
		}
	}
	if len(collected) != 14 {
		t.Fatalf("collected %d rows, want all 14 (head+tail): %v", len(collected), collected)
	}
	// Every offset call must hand the exact same 10-row head to the reranker.
	if len(seenDocs) != 8 {
		t.Fatalf("rerank calls=%d, want 8", len(seenDocs))
	}
	for i, docs := range seenDocs {
		if len(docs) != 10 {
			t.Fatalf("call %d reranked %d docs, want 10", i, len(docs))
		}
		if !slices.Equal(docs, seenDocs[0]) {
			t.Fatalf("call %d rerank docs %v != call 0 docs %v", i, docs, seenDocs[0])
		}
	}

	// Rerank outage falls back gracefully to the fused order without dropping rows.
	failRerank = true
	fallback, code, err := svc.searchFactsWithArms(
		t.Context(), []*entity.Memory{mem},
		map[string]interface{}{"message_type": []string{"memory_facts"}},
		map[string]struct{}{"memory_facts": {}},
		memoryValidityFilter{}, "q", 2, 0,
		map[string]interface{}{"arms": "bm25"},
	)
	if err != nil || code != 0 || len(fallback) != 2 {
		t.Fatalf("fallback failed: len=%d code=%v err=%v", len(fallback), code, err)
	}
}

func TestSearchFactsOnDemandOverviewSharesTopicsAndLazyLoadsRawLeads(t *testing.T) {
	topics := []map[string]interface{}{
		{"id": "t1", "message_id": int64(101), "message_type": memoryTopicsMessageType, "session_id": "s1", "valid_at": "2024-01-01 00:00:00", "content": "topic 1"},
		{"id": "t2", "message_id": int64(102), "message_type": memoryTopicsMessageType, "session_id": "s2", "valid_at": "2024-02-01 00:00:00", "content": "topic 2"},
		{"id": "t3", "message_id": int64(103), "message_type": memoryTopicsMessageType, "session_id": "s3", "valid_at": "2024-03-01 00:00:00", "content": "topic 3"},
	}
	facts := []map[string]interface{}{
		memoryTestRow("f1", "The user deployed bootstrap routes in production.", "2024-03-01 00:00:00", nil, map[string]interface{}{"session_id": "s1"}),
		memoryTestRow("f2", "The user never deployed bootstrap routes in production.", "2024-03-01 00:00:00", nil, map[string]interface{}{"session_id": "s1"}),
	}
	runCase := func(t *testing.T, factRows []map[string]interface{}, topN, offset int, params map[string]interface{}) ([]map[string]interface{}, int, int, int) {
		t.Helper()
		topicCalls, rawLeadCalls, maxTopicLimit := 0, 0, 0
		backend := &armsRecordingEngine{
			answer: func(req *enginetypes.SearchRequest) ([]map[string]interface{}, error) {
				types, _ := req.Filter["message_type"].([]string)
				switch {
				case len(types) == 1 && types[0] == memoryTopicsMessageType:
					topicCalls++
					if req.Limit > maxTopicLimit {
						maxTopicLimit = req.Limit
					}
					return topics, nil
				case len(types) == 1 && types[0] == "raw":
					rawLeadCalls++
					sid := memoryStringParam(req.Filter["session_id"])
					return []map[string]interface{}{
						memoryTestRow("raw-"+sid, "opening of "+sid, "2024-01-01 00:00:00", nil, map[string]interface{}{"message_type": "raw", "session_id": sid}),
					}, nil
				case len(types) == 1 && types[0] == memoryTranscriptMessageType:
					sid := memoryStringParam(req.Filter["session_id"])
					return []map[string]interface{}{
						memoryTestRow("tx-"+sid, "transcript "+sid, "2024-01-01 00:00:00", nil, map[string]interface{}{"message_type": memoryTranscriptMessageType, "session_id": sid}),
					}, nil
				default:
					return factRows, nil
				}
			},
		}
		rows, code, err := memoryFactsTestService(backend).searchFactsWithArms(
			t.Context(), memoryFactsTestMemories(),
			map[string]interface{}{"message_type": []string{"memory_facts"}},
			nil, memoryValidityFilter{}, "status", topN, offset, params,
		)
		if err != nil || code != 0 {
			t.Fatalf("code=%v err=%v", code, err)
		}
		return rows, topicCalls, rawLeadCalls, maxTopicLimit
	}

	// overview_quota + transcript_quota share ONE topics read and fetch raw leads ONLY for the 2 visible overview rows.
	nonConflictFacts := []map[string]interface{}{facts[0]}
	rows, topicCalls, rawLeadCalls, maxTopicLimit := runCase(t, nonConflictFacts, 2, 0, map[string]interface{}{
		"arms": "bm25", "overview_quota": 3, "transcript_quota": 2,
	})
	if topicCalls != 1 {
		t.Fatalf("topicCalls=%d, want 1 shared read", topicCalls)
	}
	if maxTopicLimit != (memorySessionTopicMaxRows+1)*memoryTopicScanSessions {
		t.Fatalf("maxTopicLimit=%d, want %d", maxTopicLimit, (memorySessionTopicMaxRows+1)*memoryTopicScanSessions)
	}
	if rawLeadCalls != 2 || len(rows) != 2 {
		t.Fatalf("rawLeadCalls=%d len=%d, want 2 visible leads", rawLeadCalls, len(rows))
	}

	// Offset skipping past overview rows issues ZERO raw lead reads.
	_, topicCalls, rawLeadCalls, _ = runCase(t, nonConflictFacts, 2, 3, map[string]interface{}{
		"arms": "bm25", "overview_quota": 3,
	})
	if topicCalls != 1 || rawLeadCalls != 0 {
		t.Fatalf("skipped overview issued topicCalls=%d rawLeadCalls=%d, want 1/0", topicCalls, rawLeadCalls)
	}

	// Conflict pairing clears overview rows and issues ZERO raw lead reads.
	_, topicCalls, rawLeadCalls, _ = runCase(t, facts, 5, 0, map[string]interface{}{
		"arms": "bm25", "overview_quota": 2,
	})
	if topicCalls != 1 || rawLeadCalls != 0 {
		t.Fatalf("conflict-cleared overview issued topicCalls=%d rawLeadCalls=%d, want 1/0", topicCalls, rawLeadCalls)
	}

	// topic_quota > memoryTopicScanSessions keeps scan limit bounded.
	_, _, _, maxTopicLimit = runCase(t, nonConflictFacts, 2, 0, map[string]interface{}{
		"arms": "bm25", "topic_quota": 100,
	})
	if maxTopicLimit != memorySessionTopicMaxRows*memoryTopicScanSessions {
		t.Fatalf("topic_quota=100 expanded scan limit to %d, want %d", maxTopicLimit, memorySessionTopicMaxRows*memoryTopicScanSessions)
	}
}

func TestSearchFactsExplicitTypesAndQuotaConflictsAndTopN(t *testing.T) {
	setupMemoryMessageTestDB(t)
	seedMemoryMessages(t)
	t.Setenv("ALLOW_ANY_HOST", "1")
	embServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		_, _ = io.Copy(io.Discard, req.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"object":"list","data":[{"object":"embedding","index":0,"embedding":[0.1,0.2,0.3,0.4]}],"model":"embd-1","usage":{"prompt_tokens":1,"total_tokens":1}}`)
	}))
	t.Cleanup(embServer.Close)
	embExtra, err := json.Marshal(map[string]string{"base_url": embServer.URL})
	if err != nil {
		t.Fatal(err)
	}
	for _, record := range []interface{}{
		&entity.TenantModelProvider{ID: "emb-provider", UserID: "user-1", TenantID: "user-1", ProviderName: "OpenAI-API-Compatible"},
		&entity.TenantModelInstance{ID: "emb-instance", ProviderID: "emb-provider", InstanceName: "emb-fixture", APIKey: "fixture-key", Status: "active", Extra: string(embExtra)},
		&entity.TenantModel{ID: "embd-1", ModelName: "embd-1", ProviderID: "emb-provider", InstanceID: "emb-instance", ModelType: int(entity.ModelTypeEmbedding), Status: "active", Extra: "{}"},
	} {
		if err := dao.DB.Create(record).Error; err != nil {
			t.Fatal(err)
		}
	}
	backend := &armsRecordingEngine{
		answer: func(req *enginetypes.SearchRequest) ([]map[string]interface{}, error) {
			types, _ := req.Filter["message_type"].([]string)
			switch {
			case len(types) == 1 && types[0] == memoryEntityMessageType:
				return []map[string]interface{}{
					memoryTestRow("90", "Alice", "2026-03-01 00:00:00", nil, map[string]interface{}{
						"message_type": memoryEntityMessageType,
						"meta":         encodeMemoryRowMeta(memoryRowMeta{SourceMessageIDs: []int64{1}}),
					}),
				}, nil
			case len(types) == 1 && types[0] == "memory_facts":
				return []map[string]interface{}{
					memoryTestRow("1", "Alice fact", "2026-03-01 00:00:00", nil, nil),
				}, nil
			default:
				return []map[string]interface{}{
					memoryTestRow("1", "Alice fact", "2026-03-01 00:00:00", nil, nil),
					memoryTestRow("2", "Alice raw", "2026-03-01 00:00:00", nil, map[string]interface{}{"message_type": "raw"}),
				}, nil
			}
		},
	}
	svc := &MemoryService{memoryDAO: dao.NewMemoryDAO(), db: dao.DB, docEngine: backend}
	ctx := serviceTestContext(t, "user-1", "user-1")

	// Quota conflicts rejected directly at service layer.
	for _, tc := range []struct {
		types  []string
		o      MemorySearchOverrides
		reject bool
	}{
		{[]string{"memory_facts"}, MemorySearchOverrides{TopicQuota: new(1)}, true},
		{[]string{"memory_facts"}, MemorySearchOverrides{OverviewQuota: new(1)}, true},
		{[]string{"memory_facts"}, MemorySearchOverrides{EntityQuota: new(1)}, true},
		{[]string{"memory_facts"}, MemorySearchOverrides{TranscriptQuota: new(1)}, true},
		{[]string{"raw"}, MemorySearchOverrides{TranscriptQuota: new(2)}, true},
		{nil, MemorySearchOverrides{TopicQuota: new(1), OverviewQuota: new(1)}, true},
		{[]string{"memory_facts"}, MemorySearchOverrides{TopicQuota: new(0), OverviewQuota: new(0), EntityQuota: new(0), TranscriptQuota: new(0)}, false},
		{[]string{"memory_transcript"}, MemorySearchOverrides{TranscriptQuota: new(2)}, false},
	} {
		_, code, err := retrieveMemorySearch(svc, ctx, "mem-owned", MemorySearchRequest{Query: "q", Types: tc.types, Overrides: tc.o})
		if (err != nil) != tc.reject || (code == 101) != tc.reject {
			t.Fatalf("%+v code=%v err=%v", tc, code, err)
		}
	}

	// Graph entity seed runs internally while returned rows stay strictly memory_facts.
	backend.requests = nil
	rows, code, err := retrieveMemorySearch(svc, ctx, "mem-owned", MemorySearchRequest{Types: []string{"memory_facts"}, Query: "Where is Alice?", Overrides: MemorySearchOverrides{Arms: new("bm25,graph")}, Limit: 10})
	if err != nil || code != 0 || len(rows) != 1 || rows[0]["message_type"] != "memory_facts" {
		t.Fatalf("graph with explicit facts whitelist: rows=%v code=%v err=%v", rows, code, err)
	}
	sawEntitySeed := false
	for _, req := range backend.requests {
		if types, _ := req.Filter["message_type"].([]string); slices.Equal(types, []string{memoryEntityMessageType}) {
			sawEntitySeed = true
		}
	}
	if !sawEntitySeed {
		t.Fatal("expected internal graph entity seed lookup")
	}

	// Fact + raw stays on RRF; Fact + memory_topics uses engine path (weighted_sum).
	backend.requests = nil
	rrfRows, code, err := retrieveMemorySearch(svc, ctx, "mem-owned", MemorySearchRequest{Types: []string{"memory_facts", "raw"}, Query: "Alice", Overrides: MemorySearchOverrides{Arms: new("bm25")}, Limit: 10})
	if err != nil || code != 0 || len(rrfRows) == 0 || rrfRows[0]["retrieval"] == nil {
		t.Fatalf("facts+raw should use RRF: rows=%v code=%v err=%v", rrfRows, code, err)
	}
	backend.requests = nil
	engineRows, code, err := retrieveMemorySearch(svc, ctx, "mem-owned", MemorySearchRequest{Types: []string{"memory_facts", memoryTopicsMessageType}, Query: "Alice", Limit: 10})
	if err != nil || code != 0 || len(engineRows) == 0 || engineRows[0]["retrieval"] != nil {
		t.Fatalf("facts+topics should use engine path: rows=%v code=%v err=%v", engineRows, code, err)
	}

	// memoryMessageTextExpr honors arbitrary TopN instead of hardcoded 100.
	if got := memoryMessageTextExpr("q", 0.2, 120).TopN; got != 120 {
		t.Fatalf("memoryMessageTextExpr TopN=%d, want 120", got)
	}
	if got := memoryMessageTextExpr("q", 0.2, 30).TopN; got != 30 {
		t.Fatalf("memoryMessageTextExpr TopN=%d, want 30", got)
	}
	// weighted_sum with active validity passes fetchLimit (> 100) into MatchTextExpr.TopN.
	backend.requests = nil
	_, code, err = retrieveMemorySearch(svc, ctx, "mem-owned", MemorySearchRequest{Types: []string{memoryTopicsMessageType}, Query: "Alice", Limit: 20, Offset: 60, ValidAtFrom: "2026-01-01 00:00:00"})
	if err != nil || code != 0 || len(backend.requests) != 1 {
		t.Fatalf("weighted_sum validity request failed: reqs=%d code=%v err=%v", len(backend.requests), code, err)
	}
	if expr, ok := backend.requests[0].MatchExprs[0].(*enginetypes.MatchTextExpr); !ok || expr.TopN != 160 {
		t.Fatalf("weighted_sum MatchTextExpr.TopN=%#v, want 160", backend.requests[0].MatchExprs[0])
	}
}

func TestSearchMemoryTopicsOrdersFullWidthMessageIDs(t *testing.T) {
	const lower int64 = 9007199254740995
	const upper int64 = 9007199254740996
	const validAt = "2026-12-22 00:00:00"
	backend := &armsRecordingEngine{
		answer: func(*enginetypes.SearchRequest) ([]map[string]interface{}, error) {
			return []map[string]interface{}{
				{"message_id": upper, "valid_at": validAt},
				{"message_id": json.Number("9007199254740995"), "valid_at": validAt},
			}, nil
		},
	}
	svc := NewMemoryService(nil, backend)
	rows, err := svc.searchMemoryTopics(t.Context(), []*entity.Memory{{ID: "mem-1", TenantID: "tenant-1"}}, nil, 2)
	if err != nil || len(rows) != 2 || memoryInt64Param(rows[0]["message_id"]) != lower || memoryInt64Param(rows[1]["message_id"]) != upper {
		t.Fatalf("topics = %v, %v, want ascending message IDs", rows, err)
	}
}

// Pin the effective input to searchMessage for plain, tuned and Answer
// retrieval. Empty time/trace strings, false snippets and zero offset are
// the engine defaults. Missing weights and quotas must stay absent.
func TestMemoryRetrieveSearchParams(t *testing.T) {
	plain := MemorySearchRequest{Limit: 20, SimilarityThreshold: new(0.2), KeywordsSimilarityWeight: new(0.7)}
	tuned := MemorySearchRequest{
		Query: "q", Limit: 60, Offset: 5, RawAgentChars: new(0), QueryDate: "2026-02-01", FactTraceID: "trace",
		SimilarityThreshold: new(0.0), KeywordsSimilarityWeight: new(1.0),
		Overrides: MemorySearchOverrides{
			Arms: new("bm25,graph"), Boosts: new("proof"), Fusion: new("rrf"), TranscriptQuota: new(6),
			TopicQuota: new(0), OverviewQuota: new(8), EntityQuota: new(0), ObservationQuota: new(0.1),
			EvidenceFloor: new(0.0), SupersededLast: new("on"),
		},
	}
	answer := AnswerMemoryRequest{AgentID: " a ", SessionID: "s", UserID: "u", Types: []string{"raw"},
		Arms: "temporal", IncludeSourceSnippets: true, RawAgentChars: new(500), AsOf: "2026-02-01 00:00:00",
		QueryDate: "2026-02-02", FactTraceID: "answer"}
	req := answer.retrievalRequest("mem-1", "when", 8)
	if !reflect.DeepEqual(req.scope(), map[string]any{"agent_id": "a", "session_id": "s", "user_id": "u", "message_type": []string{"raw"}}) {
		t.Fatal(req.scope())
	}
	for _, tc := range []struct {
		name    string
		request MemorySearchRequest
		want    map[string]any
	}{
		{"plain", plain, map[string]any{
			"query": "", "top_n": 20, "offset": 0, "fusion": "rrf", "similarity_threshold": 0.2, "keywords_similarity_weight": 0.7,
			"as_of": "", "valid_at_from": "", "valid_at_to": "", "query_date": "", "fact_trace_id": "", "include_source_snippets": false,
		}},
		{"tuned", tuned, map[string]any{
			"query": "q", "top_n": 60, "offset": 5, "raw_agent_chars": 0, "query_date": "2026-02-01", "fact_trace_id": "trace",
			"similarity_threshold": 0.0, "keywords_similarity_weight": 1.0, "arms": "bm25,graph", "boosts": "proof", "fusion": "rrf",
			"transcript_quota": 6, "topic_quota": 0, "overview_quota": 8, "entity_quota": 0, "observation_quota": 0.1, "evidence_floor": 0.0,
			"superseded_last": "on", "as_of": "", "valid_at_from": "", "valid_at_to": "", "include_source_snippets": false,
		}},
		{"answer", req, map[string]any{
			"query": "when", "top_n": 8, "offset": 0, "raw_agent_chars": 0, "query_date": "2026-02-02", "fact_trace_id": "answer",
			"arms": "temporal", "fusion": "rrf", "as_of": "2026-02-01 00:00:00", "valid_at_from": "", "valid_at_to": "", "include_source_snippets": true,
		}},
	} {
		if got := tc.request.searchParams(); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: got %#v want %#v", tc.name, got, tc.want)
		}
	}
}

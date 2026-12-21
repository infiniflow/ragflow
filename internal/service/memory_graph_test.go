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
	"reflect"
	"strings"
	"testing"
	"time"

	enginetypes "ragflow/internal/engine/types"
	"ragflow/internal/entity"
)

func TestMemoryEpochSecondsResolvesStoredAndOpenEnd(t *testing.T) {
	seconds, ok := memoryEpochSeconds("2026-11-30 10:00:00")
	if !ok {
		t.Fatal("stored timestamp did not resolve")
	}
	stamp, err := time.ParseInLocation(memoryTimeLayout, "2026-11-30 10:00:00", time.Local)
	if err != nil {
		t.Fatalf("parse fixture: %v", err)
	}
	if seconds != float64(stamp.Unix()) {
		t.Fatalf("seconds = %v, want %v", seconds, float64(stamp.Unix()))
	}
	if open, ok := memoryEpochSeconds(memoryOpenEndText); !ok || open != memoryOpenEndEpochSeconds {
		t.Fatalf("open end = %v/%t, want sentinel", open, ok)
	}
	if _, ok := memoryEpochSeconds(""); ok {
		t.Fatal("empty timestamp resolved")
	}
	if _, ok := memoryEpochSeconds("0000-07-16 00:00:00"); ok {
		t.Fatal("year-zero timestamp resolved")
	}
	// A date-only end bound covers the whole named day, or "before 2026-11-30"
	// would silently exclude everything that happened that day.
	dayEnd, ok := memoryRangeSeconds("2026-11-30", true)
	if !ok {
		t.Fatal("date-only bound did not resolve")
	}
	dayStart, _ := memoryRangeSeconds("2026-11-30", false)
	if dayEnd-dayStart != 86399 {
		t.Fatalf("day span = %v, want 86399", dayEnd-dayStart)
	}
}

func TestEntityKeysFoldCaseAndSpacing(t *testing.T) {
	keys := entityKeysOf([]string{"  Alice ", "alice", "Kubernetes", ""})
	if len(keys) != 2 || keys[0] != "alice" || keys[1] != "kubernetes" {
		t.Fatalf("keys = %v", keys)
	}
	if entityKey("Emily  (user's roommate)") != entityKey("emily (user's roommate)") {
		t.Fatal("entity key is case sensitive")
	}
}

func TestMemoryEntitiesFromItemsAggregatesMentions(t *testing.T) {
	items := []extractedMemory{
		{MessageID: 2, ValidAt: "2026-11-29 09:00:00", Meta: memoryRowMeta{Entities: []string{"Alice"}}},
		{MessageID: 5, ValidAt: "2026-11-30 09:00:00", Meta: memoryRowMeta{Entities: []string{"alice", "Kubernetes"}}},
	}
	aggregates := memoryEntitiesFromItems(items, nil)
	if len(aggregates) != 2 {
		t.Fatalf("aggregates = %+v", aggregates)
	}
	alice := aggregates[0]
	if alice.Key != "alice" || alice.Name != "Alice" {
		t.Fatalf("alice = %+v", alice)
	}
	if len(alice.MessageIDs) != 2 || alice.MessageIDs[0] != 2 || alice.MessageIDs[1] != 5 {
		t.Fatalf("alice mentions = %v", alice.MessageIDs)
	}
	if alice.FirstSeen != "2026-11-29 09:00:00" || alice.LastSeen != "2026-11-30 09:00:00" {
		t.Fatalf("alice window = %s..%s", alice.FirstSeen, alice.LastSeen)
	}
}

func TestSplitMemoryWindowsCutsAtTurnAndSentenceBoundaries(t *testing.T) {
	short := "User Input: hi\nAgent Response: hello"
	if windows := splitMemoryWindows(short, memoryWindowCharBudget); len(windows) != 1 {
		t.Fatalf("short windows = %v", windows)
	}

	turn := "User Input: " + strings.Repeat("a", 40) + "\nAgent Response: " + strings.Repeat("b", 40)
	long := strings.Join([]string{turn, turn, turn, turn}, "\n\n")
	windows := splitMemoryWindows(long, 100)
	if len(windows) < 2 {
		t.Fatalf("long windows = %d, want more than one", len(windows))
	}
	for i, window := range windows {
		if window == "" {
			t.Fatalf("window %d is empty", i)
		}
		if i < len(windows)-1 && len(window) > 100 {
			t.Fatalf("window %d is %d bytes, over budget", i, len(window))
		}
	}
	// The cut must not split a turn: every window after the first starts on a
	// turn marker when the input is conversation-shaped.
	if !strings.HasPrefix(windows[1], "User Input:") && !strings.HasPrefix(windows[1], "Agent Response:") {
		t.Fatalf("second window starts mid-turn: %q", firstRunes(windows[1], 24))
	}
}

func firstRunes(text string, n int) string {
	if len(text) <= n {
		return text
	}
	return text[:n]
}

func TestMemoryValidityFilterRendersNumericRanges(t *testing.T) {
	asOf, err := time.ParseInLocation(memoryTimeLayout, "2026-11-30 00:00:00", time.Local)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}

	filter := memoryValidityFilter{asOf: asOf, hasAsOf: true}
	conditions := filter.numericConditions(true)
	clauses, _ := conditions["and"].([]interface{})
	if len(clauses) != 2 {
		t.Fatalf("as_of clauses = %#v", conditions)
	}
	// Both bounds keep rows without a companion: they predate the column and the
	// Go post-filter is what decides them. One arm is the value test, one covers
	// a column-backed default (0) and one covers a document engine, where an
	// absent field cannot match a range at all.
	for _, clause := range clauses {
		or, _ := clause.(map[string]interface{})["or"].([]interface{})
		if len(or) != 3 {
			t.Fatalf("as_of clause is not a three-arm or: %#v", clause)
		}
		absent, _ := or[2].(map[string]interface{})["must_not"].(map[string]interface{})
		if absent["exists"] == nil {
			t.Fatalf("as_of clause has no absent-column arm: %#v", clause)
		}
	}

	upper := memoryValidityFilter{to: asOf, hasTo: true}.numericConditions(true)
	upperClauses, _ := upper["and"].([]interface{})
	if len(upperClauses) != 1 {
		t.Fatalf("valid_at_to clauses = %#v", upper)
	}
	upperArms, _ := upperClauses[0].(map[string]interface{})["or"].([]interface{})
	if len(upperArms) != 3 {
		t.Fatalf("upper-bound arms = %#v", upperArms)
	}
	wantUpper := map[string]interface{}{"valid_at_flt": map[string]interface{}{"lte": float64(asOf.Unix()), "gt": 0}}
	if !reflect.DeepEqual(upperArms[0], wantUpper) {
		t.Fatalf("upper bound = %#v, want %#v", upperArms[0], wantUpper)
	}
	for _, arm := range upperArms[1:] {
		guards := enginetypes.FilterClauses(arm.(map[string]interface{})["and"])
		if len(guards) != 2 || guards[0]["exists"] != "valid_at" {
			t.Fatalf("fallback must require a text timestamp: %#v", arm)
		}
	}

	late := time.Date(2101, 1, 1, 0, 0, 0, 0, time.UTC)
	openConditions := memoryValidityFilter{asOf: late, hasAsOf: true}.numericConditions(true)
	openClauses := enginetypes.FilterClauses(openConditions["and"])
	endArms := enginetypes.FilterClauses(openClauses[1]["or"])
	wantSentinel := map[string]interface{}{"invalid_at_flt": map[string]interface{}{
		"gte": float64(memoryOpenEndEpochSeconds), "lte": float64(memoryOpenEndEpochSeconds),
	}}
	if len(endArms) != 4 || !reflect.DeepEqual(endArms[3], wantSentinel) {
		t.Fatalf("open end must pass the prefilter beyond the sentinel: %#v", endArms)
	}

	// A column-backed engine stores the declared default in an unwritten column,
	// so the "<= 0" arm already keeps the row and the existence arm must not be
	// spelled: those engines render it as a comparison against an empty string,
	// which a numeric column rejects.
	column := memoryValidityFilter{asOf: asOf, hasAsOf: true}.numericConditions(false)
	columnClauses, _ := column["and"].([]interface{})
	if len(columnClauses) != 2 {
		t.Fatalf("column-engine as_of clauses = %#v", column)
	}
	for _, clause := range columnClauses {
		or, _ := clause.(map[string]interface{})["or"].([]interface{})
		if len(or) != 2 {
			t.Fatalf("column-engine clause is not a two-arm or: %#v", clause)
		}
		for _, arm := range or {
			if _, ok := arm.(map[string]interface{})["must_not"]; ok {
				t.Fatalf("column-engine clause carries an existence arm: %#v", clause)
			}
		}
	}
}

func TestMemoryRowsKeepEvidenceEntitiesAndCausality(t *testing.T) {
	payload := map[string]any{
		"name":         "Alice moved to Shanghai",
		"description":  "user said she moved last week",
		"fact_type":    "world",
		"fact_kind":    "event",
		"occurred_end": "2026-11-29",
		"entities":     []any{"Alice", "Shanghai"},
		"caused_by":    []any{"Alice got a new job"},
	}
	item, ok := memoryFactRow(payload, time.Time{}, "")
	if !ok {
		t.Fatal("fact row rejected")
	}
	if item.Meta.Evidence != "user said she moved last week" {
		t.Fatalf("evidence = %q", item.Meta.Evidence)
	}
	if len(item.Meta.EntityKeys) != 2 || item.Meta.EntityKeys[0] != "alice" {
		t.Fatalf("entity keys = %v", item.Meta.EntityKeys)
	}
	if len(item.Meta.CausedBy) != 1 {
		t.Fatalf("caused_by = %v", item.Meta.CausedBy)
	}
}

func TestBuildExtractedMessageStampsNumericValidity(t *testing.T) {
	msg := MemoryMessage{UserID: "u", AgentID: "a", SessionID: "s"}
	item := extractedMemory{
		MessageID:   7,
		MessageType: "memory_facts",
		Content:     "statement",
		ValidAt:     "2026-11-30 10:00:00",
	}
	row := buildExtractedMessage(1, "mem-1", msg, item)
	start, _ := memoryEpochSeconds("2026-11-30 10:00:00")
	if row["valid_at_flt"] != start {
		t.Fatalf("valid_at_flt = %v, want %v", row["valid_at_flt"], start)
	}
	if row["invalid_at_flt"] != float64(memoryOpenEndEpochSeconds) {
		t.Fatalf("open row invalid_at_flt = %v", row["invalid_at_flt"])
	}

	item.InvalidAt = "2026-12-01 00:00:00"
	row = buildExtractedMessage(1, "mem-1", msg, item)
	end, _ := memoryEpochSeconds("2026-12-01 00:00:00")
	if row["invalid_at_flt"] != end {
		t.Fatalf("closed row invalid_at_flt = %v, want %v", row["invalid_at_flt"], end)
	}
}

// memoryGraphDocEngine records what the graph passes write and answers the two
// reads they make: the recent-row window and the entity row lookup.
type memoryGraphDocEngine struct {
	fakeChatDocEngine
	rows     []map[string]interface{}
	inserted []map[string]interface{}
	updates  []consolidationUpdate
}

func (e *memoryGraphDocEngine) CreateChunkStore(context.Context, string, string, int, string, string) error {
	return nil
}

func (e *memoryGraphDocEngine) InsertChunks(_ context.Context, chunks []map[string]interface{}, _ string, _ string, _ string) ([]string, error) {
	e.inserted = append(e.inserted, chunks...)
	return nil, nil
}

func (e *memoryGraphDocEngine) UpdateChunks(_ context.Context, condition map[string]interface{}, newValue map[string]interface{}, _ string, _ string) error {
	e.updates = append(e.updates, consolidationUpdate{condition: condition, value: newValue})
	return nil
}

func (e *memoryGraphDocEngine) Search(_ context.Context, req *enginetypes.SearchRequest) (*enginetypes.SearchResult, error) {
	if _, entityLookup := req.Filter["id"]; entityLookup {
		return &enginetypes.SearchResult{}, nil
	}
	return &enginetypes.SearchResult{Chunks: e.rows, Total: int64(len(e.rows))}, nil
}

func TestMemoryGraphWritesEntitiesLinksAndExpiry(t *testing.T) {
	engine := &memoryGraphDocEngine{rows: []map[string]interface{}{
		{
			"id":           "mem-1_1",
			"message_id":   float64(1),
			"message_type": "memory_facts",
			"content":      "Alice lived in Chengdu",
			"valid_at":     "2026-11-01 00:00:00",
			"invalid_at":   nil,
		},
	}}
	service := &MemoryMessageService{memories: &MemoryService{docEngine: engine}}
	mem := &CreateMemoryResponse{Memory: entity.Memory{ID: "mem-1", TenantID: "tenant-1"}}
	msg := MemoryMessage{UserID: "u", AgentID: "a", SessionID: "s"}

	items := []extractedMemory{
		{
			MessageID:   2,
			MessageType: "memory_facts",
			Content:     "Alice got a new job",
			ValidAt:     "2026-11-29 09:00:00",
			Meta: memoryRowMeta{
				Entities: []string{"Alice"},
				Evidence: "she starts on Monday",
			},
		},
		{
			MessageID:   3,
			MessageType: "memory_facts",
			Content:     "Alice moved to Shanghai",
			ValidAt:     "2026-11-30 09:00:00",
			Meta: memoryRowMeta{
				Entities: []string{"Alice", "Shanghai"},
				CausedBy: []string{"Alice got a new job"},
			},
		},
	}

	recent := service.loadRecentMemoryRows(context.Background(), mem, []string{"memory_facts"}, 10)
	if len(recent) != 1 {
		t.Fatalf("recent rows = %d", len(recent))
	}

	now := "2026-11-30 10:00:00"
	service.upsertMemoryEntities(context.Background(), mem, msg, memoryEntitiesFromItems(items, nil), now)
	service.writeMemoryLinks(context.Background(), mem, msg, items, nil, recent, now)

	entityNames := make(map[string]struct{}, 2)
	var entityRows, linkRows int
	for _, row := range engine.inserted {
		switch row["message_type"] {
		case memoryEntityMessageType:
			entityRows++
			entityNames[memoryStringParam(row["content"])] = struct{}{}
			meta := decodeMemoryRowMeta(row["meta"])
			want := 2 // Alice is mentioned by both rows, Shanghai by the second only.
			if memoryStringParam(row["content"]) == "Shanghai" {
				want = 1
			}
			if len(meta.SourceMessageIDs) != want {
				t.Fatalf("%v mentions = %v, want %d", row["content"], meta.SourceMessageIDs, want)
			}
			if row["invalid_at_flt"] != float64(memoryOpenEndEpochSeconds) {
				t.Fatalf("entity row end = %v", row["invalid_at_flt"])
			}
		case memoryLinkMessageType:
			linkRows++
			linkType := decodeMemoryRowMeta(row["meta"]).LinkType
			if linkType != memoryLinkCausal && linkType != memoryLinkTemporal {
				t.Fatalf("link type = %q", linkType)
			}
		}
	}
	if entityRows != 2 {
		t.Fatalf("entity rows = %d, want 2 (alice, shanghai)", entityRows)
	}
	for _, name := range []string{"Alice", "Shanghai"} {
		if _, ok := entityNames[name]; !ok {
			t.Fatalf("entity rows = %v, missing %s", entityNames, name)
		}
	}
	if linkRows == 0 {
		t.Fatal("no link rows written")
	}
}

func TestMemoryRelatedMessageIDsReadsTheEntityReverseIndex(t *testing.T) {
	engine := &memoryGraphDocEngine{}
	service := &MemoryMessageService{memories: &MemoryService{docEngine: engine}}
	mem := &CreateMemoryResponse{Memory: entity.Memory{ID: "mem-1", TenantID: "tenant-1"}}
	if got := service.memoryRelatedMessageIDs(context.Background(), mem, []string{"alice"}, 5); len(got) != 0 {
		t.Fatalf("related ids = %v, want none for a missing entity row", got)
	}
}

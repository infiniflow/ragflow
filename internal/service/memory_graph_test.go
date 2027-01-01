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
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	enginetypes "ragflow/internal/engine/types"
	"ragflow/internal/entity"
	"ragflow/internal/ingestion/component"
	"ragflow/internal/server/config"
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
	if windows := splitMemoryWindowsForTest(short, config.DefaultMemoryIngestConfig().TranscriptWindowChars); len(windows) != 1 {
		t.Fatalf("short windows = %v", windows)
	}

	turn := "User Input: " + strings.Repeat("a", 40) + "\nAgent Response: " + strings.Repeat("b", 40)
	long := strings.Join([]string{turn, turn, turn, turn}, "\n\n")
	windows := splitMemoryWindowsForTest(long, 100)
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

func TestSplitMemoryWindowsKeepsUTF8(t *testing.T) {
	for _, stop := range []string{"。", "！", "？"} {
		text := "甲乙" + stop + "丙丁戊己"
		want := []string{"甲乙" + stop, "丙丁戊己"}
		if got := splitMemoryWindowsForTest(text, 4); !reflect.DeepEqual(got, want) {
			t.Errorf("split %q = %v, want %v", text, got, want)
		}
	}
	if got := splitMemoryWindowsForTest("甲🙂乙丙", 2); !reflect.DeepEqual(got, []string{"甲🙂", "乙丙"}) {
		t.Fatalf("hard cut split UTF-8 or exceeded the rune cap: %v", got)
	}
}

func TestMemoryWindowSourcesUseStoredRawByteOffsets(t *testing.T) {
	msg := MemoryMessage{Turns: []MemoryTurn{
		{UserInput: "甲乙。丙丁🙂", AgentResponse: "一二三", CreatedAt: "2026-03-01 09:55:00"},
		{UserInput: "戊己！庚辛", AgentResponse: "四五六", CreatedAt: "2026-03-01 10:00:00"},
	}}
	stored := buildRawMessage(42, "mem", msg)["content"].(string)
	turnModels := toComponentTranscriptTurns(msg.turns())
	units := component.BuildMemoryTranscriptUnits(stored, turnModels)
	windows := component.SplitConversationWindows(stored, units, component.MemoryWindowOptions{WindowChars: 40})
	sources := component.BuildMemoryWindowSources("task-1", stored, units, windows)
	if len(sources) != len(windows) || len(sources) < 2 {
		t.Fatalf("sources = %v, want one per window", sources)
	}
	for _, source := range sources {
		if got := stored[source.StartByte:source.EndByte]; got != source.WindowText || !utf8.ValidString(got) {
			t.Fatalf("byte range %d:%d reads %q, want %q", source.StartByte, source.EndByte, got, source.WindowText)
		}
	}
}

func splitMemoryWindowsForTest(conversation string, budget int) []string {
	windows := component.SplitConversationWindows(conversation, nil, component.MemoryWindowOptions{WindowChars: budget})
	out := make([]string, 0, len(windows))
	for _, window := range windows {
		out = append(out, window.Text)
	}
	return out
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
	rows       []map[string]interface{}
	lookupRows []map[string]interface{}
	lookupErr  error
	inserted   []map[string]interface{}
	updates    []consolidationUpdate
	searches   []*enginetypes.SearchRequest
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
	e.searches = append(e.searches, req)
	if _, entityLookup := req.Filter["id"]; entityLookup {
		if e.lookupErr != nil {
			return nil, e.lookupErr
		}
		return &enginetypes.SearchResult{Chunks: e.lookupRows}, nil
	}
	start := min(req.Offset, len(e.rows))
	end := len(e.rows)
	if req.Limit > 0 {
		end = min(start+req.Limit, end)
	}
	return &enginetypes.SearchResult{Chunks: e.rows[start:end], Total: int64(len(e.rows))}, nil
}

func TestMemorySessionContextExcludesCurrentAndForgottenRows(t *testing.T) {
	current := MemoryMessage{
		SessionID: "session-1", CreatedAt: "2026-03-01 10:00:00",
		Turns: []MemoryTurn{{UserInput: "same input", AgentResponse: "same reply", CreatedAt: "2026-03-01 10:00:00"}},
	}
	const sourceID int64 = 9007199254740993
	// The engine receives both exclusions, so its result can include a
	// different row whose content happens to match the current submission.
	sameContent := renderTranscript(current.turns())
	engine := &memoryGraphDocEngine{rows: []map[string]any{
		{"content": "imported future turn", "valid_at": "2026-03-02 10:00:00"},
		{"content": "outside the session gap", "valid_at": "2026-03-01 08:00:00"},
		{"content": sameContent, "valid_at": "2026-03-01 09:59:00"},
		{"content": "earlier work", "valid_at": "2026-03-01 09:58:00"},
	}}
	mem := &CreateMemoryResponse{Memory: entity.Memory{ID: "mem-1", TenantID: "tenant-1"}}
	cfg := config.DefaultMemoryIngestConfig()
	cfg.EarlierContextChars = 0
	svc := NewMemoryMessageService(NewMemoryService(nil, engine, WithMemoryConfig(config.MemoryConfig{Ingest: cfg})))
	if got := svc.memorySessionContext(t.Context(), mem, current, sourceID); got != "" || len(engine.searches) != 0 {
		t.Fatalf("disabled context = %q, searches = %d", got, len(engine.searches))
	}
	cfg.EarlierContextChars = 1000
	svc = NewMemoryMessageService(NewMemoryService(nil, engine, WithMemoryConfig(config.MemoryConfig{Ingest: cfg})))
	want := "[2026-03-01 09:58:00] earlier work\n\n[2026-03-01 09:59:00] " + sameContent
	if got := svc.memorySessionContext(t.Context(), mem, current, sourceID); got != want {
		t.Fatalf("earlier context = %q, want %q", got, want)
	}
	wantExclusions := []any{
		map[string]any{"exists": "forget_at"},
		map[string]any{"message_id": []any{sourceID}},
	}
	if len(engine.searches) != 1 || !reflect.DeepEqual(engine.searches[0].Filter["must_not"], wantExclusions) {
		t.Fatalf("query failed to exclude the current and forgotten rows: %v", engine.searches)
	}
	wantOrder := (&enginetypes.OrderByExpr{}).Desc("valid_at").Desc("message_id")
	if got := engine.searches[0].OrderBy; !reflect.DeepEqual(got, wantOrder) {
		t.Fatalf("order = %v, want newest conversation time first, %v", got, wantOrder)
	}
}

func TestMemorySessionContextUsesNewestSuffixWithinRuneBudget(t *testing.T) {
	engine := &memoryGraphDocEngine{rows: []map[string]any{
		{"content": "近🙂", "valid_at": "2026-03-01 09:59:00"},
		{"content": strings.Repeat("旧", 50) + "\nUser Input: 中\nAgent Response: 答", "valid_at": "2026-03-01 09:58:00"},
		{"content": "should not be included after the truncated row", "valid_at": "2026-03-01 09:55:00"},
	}}
	cfg := config.DefaultMemoryIngestConfig()
	newest := "[2026-03-01 09:59:00] 近🙂"
	suffix := "User Input: 中\nAgent Response: 答"
	cfg.EarlierContextChars = utf8.RuneCountInString(newest+"\n\n"+suffix) + 4
	svc := NewMemoryMessageService(NewMemoryService(nil, engine, WithMemoryConfig(config.MemoryConfig{Ingest: cfg})))
	mem := &CreateMemoryResponse{Memory: entity.Memory{ID: "mem-1", TenantID: "tenant-1"}}
	msg := MemoryMessage{SessionID: "session-1", CreatedAt: "2026-03-01 10:00:00"}
	want := suffix + "\n\n" + newest
	if got := svc.memorySessionContext(t.Context(), mem, msg, 42); got != want || !utf8.ValidString(got) || utf8.RuneCountInString(got) > cfg.EarlierContextChars {
		t.Fatalf("earlier context = %q, want %q within %d runes", got, want, cfg.EarlierContextChars)
	}

	engine.rows = []map[string]any{
		{"content": "甲乙🙂丙", "valid_at": "2026-03-01 09:59:00"},
		{"content": "older", "valid_at": "2026-03-01 09:55:00"},
	}
	cfg.EarlierContextChars = 2
	svc = NewMemoryMessageService(NewMemoryService(nil, engine, WithMemoryConfig(config.MemoryConfig{Ingest: cfg})))
	if got := svc.memorySessionContext(t.Context(), mem, msg, 42); got != "🙂丙" {
		t.Fatalf("unbroken UTF-8 suffix = %q, want %q", got, "🙂丙")
	}
}

func TestMemorySessionContextPagesPastFutureRows(t *testing.T) {
	engine := &memoryGraphDocEngine{}
	for range memoryWindowSessionTurn + 1 {
		engine.rows = append(engine.rows, map[string]any{
			"content": "future import", "valid_at": "2026-03-02 10:00:00",
		})
	}
	engine.rows = append(engine.rows, map[string]any{
		"content": "retained legacy history", "valid_at": "2026-03-01 09:55:00",
	})
	msg := MemoryMessage{SessionID: "session-1", CreatedAt: "2026-03-01 10:00:00"}
	mem := &CreateMemoryResponse{Memory: entity.Memory{ID: "mem-1", TenantID: "tenant-1"}}
	svc := NewMemoryMessageService(NewMemoryService(nil, engine))
	if got := svc.memorySessionContext(t.Context(), mem, msg, 42); got != "[2026-03-01 09:55:00] retained legacy history" {
		t.Fatalf("history on the next page = %q", got)
	}
	if len(engine.searches) != 2 || engine.searches[1].Offset != memoryWindowSessionTurn {
		t.Fatalf("expected a second page after %d matches, requests = %v", memoryWindowSessionTurn, engine.searches)
	}
}

func TestMemorySessionContextUsesActualInstantsDuringClockRollback(t *testing.T) {
	location, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	oldLocal := time.Local
	time.Local = location
	t.Cleanup(func() { time.Local = oldLocal })

	stored := func(input, content string) map[string]any {
		t.Helper()
		stamp, err := time.Parse(time.RFC3339, input)
		if err != nil {
			t.Fatal(err)
		}
		return map[string]any{
			"content": content, "valid_at": stamp.In(location).Format(memoryTimeLayout),
			"valid_at_flt": float64(stamp.Unix()),
		}
	}
	current := func(input string) MemoryMessage {
		t.Helper()
		local, original, err := NormalizeConversationAt(input)
		if err != nil {
			t.Fatal(err)
		}
		return MemoryMessage{SessionID: "session-1", CreatedAt: local, OriginalConversationAt: original}
	}
	mem := &CreateMemoryResponse{Memory: entity.Memory{ID: "mem-1", TenantID: "tenant-1"}}
	engine := &memoryGraphDocEngine{rows: []map[string]any{
		stored("2026-11-01T01:25:00-04:00", "70 minutes earlier"),
		stored("2026-11-01T01:25:00-05:00", "10 minutes earlier"),
	}}
	svc := NewMemoryMessageService(NewMemoryService(nil, engine))
	msg := current("2026-11-01T01:35:00-05:00")
	want := "[2026-11-01 01:25:00] 10 minutes earlier"
	if got := svc.memorySessionContext(t.Context(), mem, msg, 42); got != want {
		t.Fatalf("context after the rollback = %q, want %q", got, want)
	}

	engine.rows = nil
	engine.searches = nil
	for range memoryWindowSessionTurn + 1 {
		engine.rows = append(engine.rows, stored("2026-11-01T01:57:00-04:00", "older"))
	}
	engine.rows = append(engine.rows, stored("2026-11-01T01:10:00-05:00", "newest"))
	cfg := config.DefaultMemoryIngestConfig()
	want = "[2026-11-01 01:10:00] newest"
	cfg.EarlierContextChars = utf8.RuneCountInString(want)
	svc = NewMemoryMessageService(NewMemoryService(nil, engine, WithMemoryConfig(config.MemoryConfig{Ingest: cfg})))
	if got := svc.memorySessionContext(t.Context(), mem, current("2026-11-01T01:15:00-05:00"), 42); got != want {
		t.Fatalf("newest context across the rollback = %q, want %q", got, want)
	}
	if len(engine.searches) != 2 {
		t.Fatalf("searched %d pages across the repeated hour, want 2", len(engine.searches))
	}
}

func TestMemorySessionRowTimeRecoversRoundedEpoch(t *testing.T) {
	location, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	oldLocal := time.Local
	time.Local = location
	t.Cleanup(func() { time.Local = oldLocal })

	// Both sides of the transition round to the same float32 epoch. The
	// stored wall time recovers the exact instant in each case.
	for _, input := range []string{"2026-11-01T01:59:59-04:00", "2026-11-01T01:00:01-05:00", "2026-11-01T01:25:00-05:00"} {
		want, err := time.Parse(time.RFC3339, input)
		if err != nil {
			t.Fatal(err)
		}
		epoch := float32(want.Unix())
		if int64(epoch) == want.Unix() {
			t.Fatalf("fixture %q did not exercise epoch rounding", input)
		}
		row := map[string]any{
			"valid_at": want.In(location).Format(memoryTimeLayout), "valid_at_flt": epoch,
		}
		if got, ok := memorySessionRowTime(row); !ok || !got.Equal(want) {
			t.Fatalf("stored time for %s, with rounded epoch %g, gave %s, want %s", input, epoch, got, want)
		}
	}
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
	service.upsertMemoryEntities(context.Background(), mem, msg, memoryEntitiesFromItems(items, nil), memoryGraphTestTime(t, now))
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

func TestMemoryEntityResolutionKeepsCJKNamesDistinct(t *testing.T) {
	resolver := &memoryEntityResolver{candidates: []memoryEntityCandidate{
		{Key: "北京市第一医院", Name: "北京市第一医院", normalized: []string{"北京市第一医院", "beijing hospital"}},
		{Key: "kubernetes", Name: "Kubernetes", normalized: []string{"kubernetes"}},
	}}
	for _, tc := range []struct{ name, want string }{
		{"北京市第一医院", "北京市第一医院"},
		{"北京市第二医院", "北京市第二医院"},
		{"beijing hospital", "北京市第一医院"},
		{"beijing hospita", "beijing hospita"},
		{"kubernete", "kubernetes"},
	} {
		if got, _ := resolver.resolve(tc.name); got != tc.want {
			t.Errorf("resolve(%q) = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestUpsertMemoryEntitiesPreservesBoundedUniqueMentions(t *testing.T) {
	mem := &CreateMemoryResponse{Memory: entity.Memory{ID: "mem-1", TenantID: "tenant-1"}}
	const earlier = "2020-01-01 00:00:00"
	const legacy = "2025-01-01 00:00:00"
	const recent = "2026-12-22 12:00:00"
	for _, tc := range []struct {
		name                                string
		old                                 []map[string]interface{}
		queryErr                            error
		now, validAt, mentionedAt, lastSeen string
		sourceIDs                           []int64
	}{
		{name: "first write", now: recent, validAt: earlier, mentionedAt: recent, lastSeen: earlier, sourceIDs: []int64{2, 3}},
		{
			name: "legacy row with newer validity",
			old: []map[string]interface{}{{
				"id": memoryEntityDocID(mem.ID, "alpha"), "content": "Alpha", "valid_at": legacy,
				"meta": encodeMemoryRowMeta(memoryRowMeta{SourceMessageIDs: []int64{1, 1, 2}}),
			}},
			now: earlier, validAt: earlier, mentionedAt: legacy, lastSeen: legacy, sourceIDs: []int64{2, 3},
		},
		{
			name: "new conversation rementions an old fact",
			old: []map[string]interface{}{{
				"id": memoryEntityDocID(mem.ID, "alpha"), "valid_at": legacy, "mentioned_at": legacy,
				"meta": encodeMemoryRowMeta(memoryRowMeta{FirstSeen: legacy, LastSeen: legacy}),
			}},
			now: recent, validAt: earlier, mentionedAt: recent, lastSeen: legacy, sourceIDs: []int64{2, 3},
		},
		{name: "failed read", now: recent, queryErr: errors.New("read unavailable")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			backend := &memoryGraphDocEngine{lookupRows: tc.old, lookupErr: tc.queryErr}
			svc := NewMemoryMessageService(NewMemoryService(nil, backend,
				WithMemoryConfig(config.MemoryConfig{Graph: config.MemoryGraphConfig{EntityMentionLimit: 2}})))
			svc.upsertMemoryEntities(t.Context(), mem, MemoryMessage{}, []memoryEntityAggregate{{
				Key: "alpha", Name: "Alpha", FirstSeen: earlier, LastSeen: earlier,
				MessageIDs: []int64{1, 2, 1, 3, 3},
			}}, memoryGraphTestTime(t, tc.now))
			if tc.queryErr != nil {
				if len(backend.inserted) != 0 {
					t.Fatalf("entity was overwritten after read error: %v", backend.inserted)
				}
				return
			}
			if len(backend.inserted) != 1 {
				t.Fatalf("inserted rows = %v", backend.inserted)
			}
			row := backend.inserted[0]
			meta := decodeMemoryRowMeta(row["meta"])
			validEpoch, _ := memoryEpochSeconds(tc.validAt)
			if row["valid_at"] != tc.validAt || row["valid_at_flt"] != validEpoch || row["mentioned_at"] != memoryGraphTestTime(t, tc.mentionedAt).UTC().Format(time.RFC3339) ||
				meta.FirstSeen != tc.validAt || meta.LastSeen != tc.lastSeen || !reflect.DeepEqual(meta.SourceMessageIDs, tc.sourceIDs) {
				t.Fatalf("entity row = %+v, meta = %+v", row, meta)
			}
		})
	}
}

func memoryGraphTestTime(t *testing.T, value string) time.Time {
	t.Helper()
	at, err := parseMemoryTimeValue(value)
	if err != nil {
		t.Fatal(err)
	}
	return at
}

func TestUpsertMemoryEntitiesKeepsLatestInstantDuringClockRollback(t *testing.T) {
	location, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	originalLocal := time.Local
	time.Local = location
	t.Cleanup(func() { time.Local = originalLocal })

	backend := &memoryGraphDocEngine{}
	mem := &CreateMemoryResponse{Memory: entity.Memory{ID: "mem-1", TenantID: "tenant-1"}}
	svc := NewMemoryMessageService(NewMemoryService(nil, backend))
	for _, input := range []string{"2026-11-01T01:50:00-04:00", "2026-11-01T01:05:00-05:00"} {
		message := MemoryMessage{OriginalConversationAt: input}
		svc.upsertMemoryEntities(t.Context(), mem, message, []memoryEntityAggregate{{
			Key: "alpha", Name: "Alpha", FirstSeen: "2020-01-01 00:00:00", LastSeen: "2020-01-01 00:00:00",
		}}, memoryReferenceTime(message))
		backend.lookupRows = backend.inserted[len(backend.inserted)-1:]
	}
	if got := backend.lookupRows[0]["mentioned_at"]; got != "2026-11-01T06:05:00Z" {
		t.Fatalf("latest mention = %v, want the instant after the clock rollback", got)
	}
}

func TestMemoryGraphWindowQueriesExcludeForgottenRows(t *testing.T) {
	var recentQueries, entityQueries int
	backend := &armsRecordingEngine{
		answer: func(req *enginetypes.SearchRequest) ([]map[string]interface{}, error) {
			forgottenExcluded := false
			for _, clause := range enginetypes.FilterExclusions(req.Filter["must_not"]) {
				if clause["exists"] == "forget_at" {
					forgottenExcluded = true
				}
			}
			if !forgottenExcluded {
				t.Fatalf("graph query must exclude forgotten rows: %+v", req.Filter)
			}
			if req.Limit != 1 {
				t.Fatalf("graph query limit = %d, want 1", req.Limit)
			}
			switch types := req.Filter["message_type"].([]string); types[0] {
			case "memory_facts":
				recentQueries++
				return []map[string]interface{}{{"id": "visible-fact", "message_id": int64(71)}}, nil
			case memoryEntityMessageType:
				entityQueries++
				if req.Filter["exists"] == "mentioned_at" {
					return []map[string]interface{}{{
						"id": "visible-entity", "message_id": int64(72), "content": "Visible",
						"mentioned_at": "2026-12-01T00:00:00Z",
					}}, nil
				}
			default:
				t.Fatalf("unexpected graph query type %s", types[0])
			}
			return nil, nil
		},
	}
	mem := &CreateMemoryResponse{Memory: entity.Memory{ID: "mem-1", TenantID: "tenant-1"}}
	svc := NewMemoryMessageService(NewMemoryService(nil, backend,
		WithMemoryConfig(config.MemoryConfig{Graph: config.MemoryGraphConfig{EntityCandidateScan: 1}})))
	if rows := svc.loadRecentMemoryRows(t.Context(), mem, []string{"memory_facts"}, 1); len(rows) != 1 || rows[0].ID != "visible-fact" {
		t.Fatalf("recent rows = %+v", rows)
	}
	if candidates := svc.loadMemoryEntityCandidates(t.Context(), mem); len(candidates) != 1 || candidates[0].Name != "Visible" {
		t.Fatalf("entity candidates = %+v", candidates)
	}
	if recentQueries != 1 || entityQueries != 2 {
		t.Fatalf("queries = %d recent, %d entity", recentQueries, entityQueries)
	}
}

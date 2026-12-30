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

// memory_consolidation_test.go — the observation induction layer: the three
// prompt contracts, the action set they produce, the per-memory state row, and
// one full worker pass over a fake message store.
package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"ragflow/internal/dao"
	enginetypes "ragflow/internal/engine/types"
	"ragflow/internal/entity"
	modelModule "ragflow/internal/entity/models"
	"ragflow/internal/ingestion/testutil"
	"ragflow/internal/server/config"

	"gorm.io/gorm"
)

func TestNormalizeObservationKeyIsStable(t *testing.T) {
	tests := []struct{ in, want string }{
		{"Alice Employer", "alice-employer"},
		{"  alice_employer  ", "alice-employer"},
		{"alice/employer", "alice-employer"},
		{"alice-employer!", "alice-employer"},
		{"项目/期限", ""},
	}
	for _, test := range tests {
		if got := normalizeObservationKey(test.in); got != test.want {
			t.Fatalf("normalizeObservationKey(%q) = %q, want %q", test.in, got, test.want)
		}
	}
	first := observationKeyFromText("Alice works at Acme.")
	second := observationKeyFromText("alice works at  acme.")
	if first != second {
		t.Fatalf("key from equivalent text = %q vs %q", first, second)
	}
	if !strings.HasPrefix(first, "obs-") || len(first) != len("obs-")+8 {
		t.Fatalf("fallback key = %q, want obs-<8 hex>", first)
	}
}

func TestMessageIDFromDocID(t *testing.T) {
	tests := map[string]int64{
		"mem-1_42":  42,
		"mem-1_":    0,
		"mem-1":     0,
		"mem-1_abc": 0,
	}
	for docID, want := range tests {
		if got := messageIDFromDocID(docID); got != want {
			t.Fatalf("messageIDFromDocID(%q) = %d, want %d", docID, got, want)
		}
	}
}

func TestMergeMessageIDsKeepsFirstSeenOrder(t *testing.T) {
	got := mergeMessageIDs([]int64{9, 10}, []int64{10, 11, 9, 12})
	want := []int64{9, 10, 11, 12}
	if len(got) != len(want) {
		t.Fatalf("merged = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("merged = %v, want %v", got, want)
		}
	}
}

// TestBuildConsolidationPromptCarriesRowsAndObservations pins the merge contract:
// the reply is an action set, the observations are addressable, and the prompt
// states which partition this pass merges.
func TestBuildConsolidationPromptCarriesRowsAndObservations(t *testing.T) {
	custom := "Track only work decisions."
	mem := &CreateMemoryResponse{Memory: entity.Memory{ID: "mem-1", Description: &custom}}
	rows := []consolidationSourceRow{
		{MessageID: 11, MessageType: "memory_facts", MergeGroup: "world:statement",
			Content: "Alice  works\nat Acme", ValidAt: "2026-01-01 00:00:00"},
	}
	observations := []consolidationObservation{
		{ID: "mem-1_90", Key: "alice-employer", Text: "Alice works at Initech.", ValidAt: "2025-11-01 00:00:00", ProofCount: 2},
	}
	system, user := buildConsolidationPrompt(mem, rows, observations)
	for _, want := range []string{"Return JSON only", `"create"`, `"update"`, `"merge"`, `"delete"`, `"skip"`,
		"later valid_at, or higher id",
		"These rows and observations are world facts"} {
		if !strings.Contains(system, want) {
			t.Fatalf("system prompt missing %q:\n%s", want, system)
		}
	}
	for _, want := range []string{
		"Track only work decisions.",
		"id: mem-1_90 | valid_at: 2025-11-01 00:00:00 | key: alice-employer | proof_count: 2",
		"id: 11 | valid_at: 2026-01-01 00:00:00",
		"Alice works at Acme",
	} {
		if !strings.Contains(user, want) {
			t.Fatalf("user prompt missing %q:\n%s", want, user)
		}
	}
	if strings.Contains(user, "Alice  works\nat Acme") {
		t.Fatal("row text must be collapsed to one line")
	}
	if strings.Contains(system, `"scopes"`) || strings.Contains(user, "scopes") {
		t.Fatal("the merge contract must not ask for the retired scopes field")
	}
}

func TestConsolidationMergeInstructionNamesThePartition(t *testing.T) {
	tests := map[string]string{
		"world:statement":      "world facts",
		"experience:statement": "experiences",
		"world:procedure":      "procedures",
		"experience:procedure": "procedures the agent itself follows",
		"":                     "world facts",
	}
	for group, want := range tests {
		if got := consolidationMergeInstruction(group); !strings.Contains(got, want) {
			t.Fatalf("instruction for %q = %q, want it to mention %q", group, got, want)
		}
	}
}

func TestParseConsolidationResponseResolvesActions(t *testing.T) {
	rows := []consolidationSourceRow{
		{ID: "mem-1_11", MessageID: 11},
		{ID: "mem-1_12", MessageID: 12},
		{ID: "mem-1_13", MessageID: 13},
	}
	observations := []consolidationObservation{
		{ID: "mem-1_90", Key: "alice-employer", Text: "Alice works at Initech.", ProofCount: 2},
	}
	reply := "```json\n" + `{"actions":[
		{"action":"create","key":"Alice Employer","text":"Alice works at Acme.","source_message_ids":[11,999]},
		{"action":"merge","target_observation_id":"mem-1_90","source_message_ids":["12"]},
		{"action":"skip","source_message_ids":[13],"reason":"greeting"},
		{"action":"create","text":"dropped: no evidence","source_message_ids":[999]},
		{"action":"update","target_observation_id":"mem-1_does_not_exist","text":"x","source_message_ids":[13]},
		{"action":"invented","source_message_ids":[13]}
	]}` + "\n```"
	actions, err := parseConsolidationResponse(reply, rows, observations)
	if err != nil {
		t.Fatalf("parseConsolidationResponse: %v", err)
	}
	if len(actions) != 3 {
		t.Fatalf("actions = %d, want 3: %+v", len(actions), actions)
	}
	if first := actions[0]; first.Action != consolidationActionCreate ||
		first.Key != "alice-employer" || len(first.SourceMessageIDs) != 1 || first.SourceMessageIDs[0] != 11 {
		t.Fatalf("first action = %+v", first)
	}
	if second := actions[1]; second.Action != consolidationActionMerge ||
		second.TargetObservationID != "mem-1_90" || second.Text != "" {
		t.Fatalf("second action = %+v", second)
	}
	if third := actions[2]; third.Action != consolidationActionSkip || third.Reason != "greeting" {
		t.Fatalf("third action = %+v", third)
	}
}

func TestParseConsolidationResponseFoldsRepeatedTargets(t *testing.T) {
	rows := []consolidationSourceRow{{ID: "mem-1_11", MessageID: 11}, {ID: "mem-1_12", MessageID: 12}}
	observations := []consolidationObservation{{ID: "mem-1_90", Key: "alice-employer"}}
	reply := `{"actions":[
		{"action":"merge","target_observation_id":"alice-employer","source_message_ids":[11]},
		{"action":"merge","target_observation_id":"alice-employer","source_message_ids":[12]}
	]}`
	actions, err := parseConsolidationResponse(reply, rows, observations)
	if err != nil {
		t.Fatalf("parseConsolidationResponse: %v", err)
	}
	if len(actions) != 1 || len(actions[0].SourceMessageIDs) != 2 {
		t.Fatalf("repeated target must fold into one action: %+v", actions)
	}
}

func TestParseConsolidationResponseRejectsNoise(t *testing.T) {
	rows := []consolidationSourceRow{{ID: "mem-1_11", MessageID: 11}}
	if _, err := parseConsolidationResponse("no json here", rows, nil); err == nil {
		t.Fatal("expected an error for a reply without JSON")
	}
	// Every action was invalid, so the batch is unmergeable and the caller splits
	// or marks it instead of silently stamping the rows.
	if _, err := parseConsolidationResponse(`{"actions":[{"action":"create","key":"x","text":"t","source_message_ids":[42]}]}`, rows, nil); err == nil {
		t.Fatal("a hallucinated row id must not produce an action")
	}
}

func TestTriageReadsAnswersByLabel(t *testing.T) {
	label := "restates"
	answer := modelModule.DecisionAnswer{
		Type:          "choice",
		Choice:        &label,
		Probabilities: map[string]float64{"restates": 0.6, "new": 0.4},
	}
	if got := triageAnswerLabel(answer); got != triageRelationRestates {
		t.Fatalf("triageAnswerLabel = %q, want restates", got)
	}
	// A reply that carries only a distribution falls back to its argmax, which is
	// what the endpoint would have picked anyway.
	answer = modelModule.DecisionAnswer{Type: "choice", Probabilities: map[string]float64{"new": 0.2, "chatter": 0.8}}
	if got := triageAnswerLabel(answer); got != triageRelationChatter {
		t.Fatalf("triageAnswerLabel = %q, want chatter", got)
	}
	if got := triageAnswerLabel(modelModule.DecisionAnswer{Type: "choice"}); got != "" {
		t.Fatalf("triageAnswerLabel on an empty answer = %q, want empty", got)
	}
}

func TestTriageQuestionSetFitsTheQuestionCap(t *testing.T) {
	row := consolidationSourceRow{Content: "The user moved to Berlin."}
	candidates := []consolidationObservation{
		{Text: "The user lives in Berlin."},
		{Text: "The user works remotely."},
		{Text: "The user has a dog."},
	}
	questions := triageQuestionSet(row, candidates)
	// relation + match + 2 per candidate; the endpoint rejects a batch above
	// MaxDecisionQuestions outright, so this has to hold before any call is made.
	if len(questions) != 2+2*len(candidates) {
		t.Fatalf("len(questions) = %d, want %d", len(questions), 2+2*len(candidates))
	}
	if len(questions) > modelModule.MaxDecisionQuestions {
		t.Fatalf("len(questions) = %d exceeds the cap %d", len(questions), modelModule.MaxDecisionQuestions)
	}
	if _, ok := questions[triageRelationQuestion]; !ok {
		t.Fatal("the relation question is what routes the row and must be present")
	}
	if _, ok := questions[triageMatchQuestion]; !ok {
		t.Fatal("several candidates need a match question")
	}
	// A single candidate needs no match question: there is nothing to choose.
	if got := triageQuestionSet(row, candidates[:1]); len(got) != 3 {
		t.Fatalf("single-candidate questions = %d, want 3", len(got))
	}
}

func TestTriageTouchesVetoesRelation(t *testing.T) {
	yes, no := "yes", "no"
	restates := "restates"
	candidates := []consolidationObservation{{ID: "obs-1"}, {ID: "obs-2"}}

	// A "touches" yes on the second candidate forces the row to the merge model
	// even though the relation says restates.
	answers := map[string]modelModule.DecisionAnswer{
		triageRelationQuestion: {Type: "choice", Choice: &restates},
		"covers_c0":            {Type: "choice", Choice: &yes},
		"touches_c0":           {Type: "choice", Choice: &no},
		"touches_c1":           {Type: "choice", Choice: &yes},
	}
	decision := triageDecisionFromAnswers(answers, candidates)
	if decision.Relation != triageRelationChanges || decision.Match == nil || decision.Match.ID != "obs-2" {
		t.Fatalf("decision = %+v, want changes on obs-2", decision)
	}

	// Without a veto the restatement attaches to the matched observation, but
	// only because that observation also reports covers=yes.
	match := "c0"
	answers = map[string]modelModule.DecisionAnswer{
		triageRelationQuestion: {Type: "choice", Choice: &restates},
		triageMatchQuestion:    {Type: "choice", Choice: &match},
		"covers_c0":            {Type: "choice", Choice: &yes},
		"touches_c0":           {Type: "choice", Choice: &no},
		"touches_c1":           {Type: "choice", Choice: &no},
	}
	decision = triageDecisionFromAnswers(answers, candidates)
	if decision.Relation != triageRelationRestates || decision.Match == nil || decision.Match.ID != "obs-1" {
		t.Fatalf("decision = %+v, want restates on obs-1", decision)
	}

	// A restatement with no usable target degrades to new: attaching it somewhere
	// arbitrary would fold a fact into the wrong observation.
	answers = map[string]modelModule.DecisionAnswer{triageRelationQuestion: {Type: "choice", Choice: &restates}}
	if decision = triageDecisionFromAnswers(answers, candidates); decision.Relation != triageRelationNew {
		t.Fatalf("decision = %+v, want new when no candidate matched", decision)
	}

	// The named target must also report covers=yes. "restates" is measured to
	// over-fire once the candidates are in the state, so the per-candidate answer
	// is what makes attaching safe.
	answers = map[string]modelModule.DecisionAnswer{
		triageRelationQuestion: {Type: "choice", Choice: &restates},
		triageMatchQuestion:    {Type: "choice", Choice: &match},
		"covers_c0":            {Type: "choice", Choice: &no},
		"touches_c0":           {Type: "choice", Choice: &no},
	}
	if decision = triageDecisionFromAnswers(answers, candidates); decision.Relation != triageRelationNew {
		t.Fatalf("decision = %+v, want new when the target does not cover the row", decision)
	}
}

func TestTriageStateCarriesTheCandidates(t *testing.T) {
	row := consolidationSourceRow{Content: "The user moved to Lisbon."}
	candidates := []consolidationObservation{{ID: "obs-1", Text: "The user lives in Lisbon."}}

	state := triageState(row, candidates)
	if state["fact"] == "" {
		t.Fatal("state must carry the row")
	}
	// Without the candidates the judge answers "new" for a row that is a
	// near-duplicate of a stored observation: the question has to see them.
	if state["observations"] != "c0: The user lives in Lisbon." {
		t.Fatalf("state observations = %q", state["observations"])
	}

	if empty := triageState(row, nil); len(empty) != 1 {
		t.Fatalf("state without candidates = %v, want only the fact", empty)
	}
}

func TestParseMergeDecisionDefaultsToKeep(t *testing.T) {
	for reply, want := range map[string]bool{
		`{"decision":"merge"}`: true,
		`{"decision":"MERGE"}`: true,
		`{"decision":"keep"}`:  false,
		`not json at all`:      false,
		`{"decision":""}`:      false,
		`{"decision":"maybe"}`: false,
	} {
		if got := parseMergeDecision(reply); got != want {
			t.Fatalf("parseMergeDecision(%q) = %v, want %v", reply, got, want)
		}
	}
}

// TestMemoryRowMetaRoundTrips pins the generic row state: an observation's key,
// partition and evidence survive the JSON round trip, and anything unusable reads
// as "no state" instead of failing the row.
func TestMemoryRowMetaRoundTrips(t *testing.T) {
	meta := observationMeta("alice-employer", "world:statement", []int64{9, 10}, []string{"Alice works at Initech."})
	decoded := decodeMemoryRowMeta(encodeMemoryRowMeta(meta))
	if decoded.ObservationKey != meta.ObservationKey || decoded.MergeGroup != "world:statement" ||
		len(decoded.SourceMessageIDs) != 2 || decoded.SourceMessageIDs[1] != 10 ||
		strings.Join(decoded.History, ",") != "Alice works at Initech." {
		t.Fatalf("meta round trip = %+v, want %+v", decoded, meta)
	}
	for _, raw := range []any{nil, "", "   ", "not json", float64(42), []byte("")} {
		if got := decodeMemoryRowMeta(raw); got.ObservationKey != "" || got.SourceMessageIDs != nil {
			t.Fatalf("decodeMemoryRowMeta(%#v) = %+v, want no state", raw, got)
		}
	}
	if !(memoryRowMeta{}).empty() {
		t.Fatal("an empty meta must report itself empty")
	}
}

// TestExtractionRowUsesTheGenericColumns pins the storage contract: a memory row
// carries its fact type as a column and keeps the per-feature detail out.
func TestExtractionRowUsesTheGenericColumns(t *testing.T) {
	row := buildExtractedMessage(7, "mem-1",
		MemoryMessage{UserID: "user-1", AgentID: "agent-1", SessionID: "session-1"},
		extractedMemory{MessageID: 11, MessageType: "memory_facts", Content: "Ran it",
			Meta: memoryRowMeta{FactType: memoryFactTypeAssistant}})
	// The template's "assistant" is stored as "experience".
	if row["fact_type"] != memoryFactTypeExperience {
		t.Fatalf("row fact_type = %v, want %q", row["fact_type"], memoryFactTypeExperience)
	}
	for _, retired := range []string{
		"pathway", "bucket", "observation_id", "observation_key", "proof_count", "source_ids",
	} {
		if _, ok := row[retired]; ok {
			t.Fatalf("extraction row must not carry the per-feature column %q: %+v", retired, row)
		}
	}
}

// TestExtractionRowCarriesTheOccurrenceWindow pins the three time facts on the
// stored row: valid_at anchors the as-of read, occurred_start/occurred_end answer
// "when did it happen", and invalid_at stays open because only a superseding
// statement closes a row — an ended event is still true about the past.
func TestExtractionRowCarriesTheOccurrenceWindow(t *testing.T) {
	row := buildExtractedMessage(7, "mem-1",
		MemoryMessage{UserID: "user-1", CreatedAt: "2026-02-10 10:00:00"},
		extractedMemory{
			MessageID: 11, MessageType: "memory_facts", Content: "Alice visited Paris",
			OccurredStart: "2026-02-01 00:00:00", OccurredEnd: "2026-02-28 23:59:59",
		})
	if row["valid_at"] != "2026-02-01 00:00:00" {
		t.Fatalf("valid_at = %v, want the occurrence start", row["valid_at"])
	}
	if row["occurred_start"] != "2026-02-01 00:00:00" || row["occurred_end"] != "2026-02-28 23:59:59" {
		t.Fatalf("occurred window = %v..%v", row["occurred_start"], row["occurred_end"])
	}
	if _, ok := row["occurred_start_flt"]; !ok {
		t.Fatalf("occurred_start has no numeric companion: %+v", row)
	}
	if _, ok := row["occurred_end_flt"]; !ok {
		t.Fatalf("occurred_end has no numeric companion: %+v", row)
	}
	if row["invalid_at"] != nil {
		t.Fatalf("invalid_at = %v, want nil: extraction must not close a row", row["invalid_at"])
	}
	if row["invalid_at_flt"] == nil {
		t.Fatalf("an open row must carry the far-future sentinel: %+v", row)
	}

	// A conversation fact states no occurrence window: valid_at falls back to
	// when it was said, and no occurrence column is written.
	conversation := buildExtractedMessage(7, "mem-1",
		MemoryMessage{UserID: "user-1", CreatedAt: "2026-02-10 10:00:00"},
		extractedMemory{MessageID: 12, MessageType: "memory_facts", Content: "Alice prefers tea"})
	if conversation["valid_at"] != "2026-02-10 10:00:00" {
		t.Fatalf("valid_at = %v, want the mentioned_at fallback", conversation["valid_at"])
	}
	for _, key := range []string{"occurred_start", "occurred_end", "occurred_start_flt", "occurred_end_flt"} {
		if _, ok := conversation[key]; ok {
			t.Fatalf("a fact with no event time wrote %q: %+v", key, conversation)
		}
	}
}

func TestMemoryConsolidationStateTransitions(t *testing.T) {
	now := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	pinMemoryNow(t, now)
	db := testutil.SetupTestDB(t, &entity.MemoryConsolidation{}, &entity.MemoryTask{})
	stateDAO := dao.NewMemoryConsolidationDAO()

	if state, err := stateDAO.Get(t.Context(), db, "mem-1"); err != nil || state != nil {
		t.Fatalf("Get before any pass = %+v, %v", state, err)
	}
	if err := stateDAO.Request(t.Context(), db, "mem-1", now); err != nil {
		t.Fatalf("Request: %v", err)
	}
	state, err := stateDAO.Get(t.Context(), db, "mem-1")
	if err != nil || state == nil || state.Status != entity.MemoryConsolidationPending {
		t.Fatalf("state after Request = %+v, %v", state, err)
	}
	leaseUntil := now.Add(time.Minute)
	if err := db.Create(&entity.MemoryTask{
		TaskID: "task-a", MemoryID: "mem-1", Kind: entity.MemoryTaskKindConsolidate,
		State: entity.MemoryTaskStatePending, LeaseOwner: "worker-a", LeaseExpiresAt: &leaseUntil,
		Input: entity.JSONMap{"memory_id": "mem-1"},
	}).Error; err != nil {
		t.Fatalf("seed owner task: %v", err)
	}
	acquired, err := stateDAO.MarkRunning(t.Context(), db, "mem-1", "task-a", 1, now)
	if err != nil || !acquired {
		t.Fatalf("MarkRunning = %v, %v", acquired, err)
	}
	if acquired, err = stateDAO.MarkRunning(t.Context(), db, "mem-1", "task-b", 1, now); err != nil || acquired {
		t.Fatalf("second MarkRunning = %v, %v (must be exclusive)", acquired, err)
	}
	if err := stateDAO.Save(t.Context(), db, &entity.MemoryConsolidation{MemoryID: "mem-1", Status: entity.MemoryConsolidationIdle, ConsolidatedAt: &now}, now); err != nil {
		t.Fatalf("MarkConsolidated: %v", err)
	}
	state, err = stateDAO.Get(t.Context(), db, "mem-1")
	if err != nil || state == nil || state.Status != entity.MemoryConsolidationIdle {
		t.Fatalf("state after consolidation = %+v, %v", state, err)
	}
	if state.ConsolidatedAt == nil || !state.ConsolidatedAt.Equal(now) {
		t.Fatalf("consolidated_at = %v, want %v", state.ConsolidatedAt, now)
	}
	if err := stateDAO.Save(t.Context(), db, &entity.MemoryConsolidation{MemoryID: "mem-1", Status: entity.MemoryConsolidationFailed, LastError: "boom"}, now); err != nil {
		t.Fatalf("MarkFailed: %v", err)
	}
	state, err = stateDAO.Get(t.Context(), db, "mem-1")
	if err != nil || state.Status != entity.MemoryConsolidationFailed || state.LastError != "boom" {
		t.Fatalf("state after failure = %+v, %v", state, err)
	}
}

// TestListStaleFindsRecoverableStates pins the recovery query: a pending state
// that has not moved for the cutoff is what the reconciler re-queues, while a
// fresh one is left alone. A running state past the cutoff is listed too: the
// caller decides whether its owner is still alive, because a running row with no
// task behind it is a crash footprint nobody else clears.
func TestListStaleFindsRecoverableStates(t *testing.T) {
	now := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	pinMemoryNow(t, now)
	db := testutil.SetupTestDB(t, &entity.MemoryConsolidation{}, &entity.MemoryTask{})
	stateDAO := dao.NewMemoryConsolidationDAO()

	old := now.Add(-time.Hour)
	if err := stateDAO.Request(t.Context(), db, "mem-old", old); err != nil {
		t.Fatalf("Request: %v", err)
	}
	if err := db.Model(&entity.MemoryConsolidation{}).
		Where("memory_id = ?", "mem-old").
		Updates(map[string]interface{}{"update_time": old.UnixMilli()}).Error; err != nil {
		t.Fatalf("backdate state: %v", err)
	}
	if err := stateDAO.Request(t.Context(), db, "mem-fresh", now); err != nil {
		t.Fatalf("Request fresh: %v", err)
	}
	if acquired, err := stateDAO.MarkRunning(t.Context(), db, "mem-fresh", "task-running", 1, now); err != nil || !acquired {
		t.Fatalf("MarkRunning fresh = %v, %v", acquired, err)
	}
	if err := stateDAO.Request(t.Context(), db, "mem-stuck", old); err != nil {
		t.Fatalf("Request stuck: %v", err)
	}
	want, err := stateDAO.MarkRunning(t.Context(), db, "mem-stuck", "task-stuck", 1, old)
	if err != nil || !want {
		t.Fatalf("MarkRunning stuck = %v, %v", want, err)
	}
	if err := db.Model(&entity.MemoryConsolidation{}).
		Where("memory_id = ?", "mem-stuck").
		Updates(map[string]interface{}{"update_time": old.UnixMilli()}).Error; err != nil {
		t.Fatalf("backdate stuck state: %v", err)
	}

	stale, err := stateDAO.ListStale(t.Context(), db, now.Add(-time.Minute), 10)
	if err != nil {
		t.Fatalf("ListStale: %v", err)
	}
	got := make([]string, 0, len(stale))
	for _, state := range stale {
		got = append(got, state.MemoryID)
	}
	if len(got) != 2 || got[0] != "mem-old" || got[1] != "mem-stuck" {
		t.Fatalf("stale = %v, want [mem-old mem-stuck]", got)
	}
}

// The same durable task keeps ownership while its worker lease is expired.
func TestMarkRunningTakesOverStalePass(t *testing.T) {
	now := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	pinMemoryNow(t, now)
	db := testutil.SetupTestDB(t, &entity.MemoryConsolidation{}, &entity.MemoryTask{})
	stateDAO := dao.NewMemoryConsolidationDAO()
	if err := stateDAO.Request(t.Context(), db, "mem-1", now); err != nil {
		t.Fatalf("Request: %v", err)
	}
	for _, tc := range []struct {
		owner  string
		status entity.MemoryTaskState
		live   bool
		want   bool
	}{
		{"live", entity.MemoryTaskStatePending, true, false},
		{"expired", entity.MemoryTaskStatePending, false, false},
		{"done", entity.MemoryTaskStateCompleted, true, true},
		{"missing", "", false, true},
	} {
		t.Run(tc.owner, func(t *testing.T) {
			if tc.status != "" {
				until := now.Add(-time.Minute)
				if tc.live {
					until = now.Add(time.Minute)
				}
				if err := db.Create(&entity.MemoryTask{TaskID: tc.owner, MemoryID: "mem-1", Kind: entity.MemoryTaskKindConsolidate,
					State: tc.status, LeaseOwner: "owner", LeaseExpiresAt: &until, Input: entity.JSONMap{}}).Error; err != nil {
					t.Fatal(err)
				}
			}
			if err := stateDAO.Save(t.Context(), db, &entity.MemoryConsolidation{MemoryID: "mem-1", Status: entity.MemoryConsolidationRunning, OwnerTaskID: tc.owner, AttemptCount: 1}, now); err != nil {
				t.Fatal(err)
			}
			acquired, err := stateDAO.MarkRunning(t.Context(), db, "mem-1", "task-new", 2, now)
			if err != nil || acquired != tc.want {
				t.Fatalf("takeover %v err %v", acquired, err)
			}
			state := consolidationState(t, db, "mem-1")
			if acquired && (state.OwnerTaskID != "task-new" || state.AttemptCount != 2) {
				t.Fatalf("takeover %+v", state)
			}
		})
	}
}

// consolidationDocEngine records the consolidation writes and serves staged
// search results for the two reads a pass makes: the unconsolidated rows and the
// observation context.
type consolidationDocEngine struct {
	fakeChatDocEngine
	engineType   string
	rows         []map[string]interface{}
	observations []map[string]interface{}
	inserted     []map[string]interface{}
	updates      []consolidationUpdate
	afterUpdate  func()
	// indexNames records the index every read and write addressed, so the
	// per-memory Infinity table cannot silently regress to the shared name.
	indexNames []string
	// keepRowsAfterStamp models rows that arrive while the pass is running, so
	// the follow-up batch path can be exercised.
	keepRowsAfterStamp bool
}

type consolidationUpdate struct {
	condition map[string]interface{}
	value     map[string]interface{}
}

func (e *consolidationDocEngine) GetType() string {
	if e.engineType != "" {
		return e.engineType
	}
	return "fake"
}

func (e *consolidationDocEngine) CreateChunkStore(context.Context, string, string, int, string, string) error {
	return nil
}

func (e *consolidationDocEngine) InsertChunks(_ context.Context, chunks []map[string]interface{}, indexName string, _ string, _ string) ([]string, error) {
	e.indexNames = append(e.indexNames, indexName)
	for _, chunk := range chunks {
		e.inserted = append(e.inserted, chunk)
	}
	return nil, nil
}

func (e *consolidationDocEngine) UpdateChunks(_ context.Context, condition map[string]interface{}, newValue map[string]interface{}, indexName string, _ string) error {
	e.indexNames = append(e.indexNames, indexName)
	e.updates = append(e.updates, consolidationUpdate{condition: condition, value: newValue})
	if e.afterUpdate != nil {
		e.afterUpdate()
	}
	if _, stamped := newValue["consolidated_at"]; stamped && !e.keepRowsAfterStamp {
		ids, _ := condition["id"].([]string)
		removed := make(map[string]struct{}, len(ids))
		for _, id := range ids {
			removed[id] = struct{}{}
		}
		rows := e.rows[:0]
		for _, row := range e.rows {
			if id, _ := row["id"].(string); id != "" {
				if _, gone := removed[id]; gone {
					continue
				}
			}
			rows = append(rows, row)
		}
		e.rows = rows
	}
	return nil
}

func (e *consolidationDocEngine) Search(_ context.Context, req *enginetypes.SearchRequest) (*enginetypes.SearchResult, error) {
	e.indexNames = append(e.indexNames, req.IndexNames...)
	types, _ := req.Filter["message_type"].([]string)
	for _, name := range types {
		if name == memoryObservationType {
			return &enginetypes.SearchResult{Chunks: e.observations, Total: int64(len(e.observations))}, nil
		}
	}
	return &enginetypes.SearchResult{Chunks: e.rows, Total: int64(len(e.rows))}, nil
}

func setupConsolidationTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db := testutil.SetupTestDB(t,
		&entity.Memory{}, &entity.User{}, &entity.TenantModel{}, &entity.TenantModelProvider{}, &entity.TenantModelInstance{}, &entity.MemoryTask{},
		&entity.MemoryConsolidation{}, &entity.Task{},
	)
	if err := db.Create(&entity.Memory{
		ID: "mem-1", Name: "memory", UserID: "user-1", TenantID: "tenant-1",
		StorageType: "table", EmbdID: "embd", LLMID: "llm", Permissions: "me",
		ForgettingPolicy: "FIFO",
	}).Error; err != nil {
		t.Fatalf("seed memory: %v", err)
	}
	return db
}

// runConsolidationPass seeds a durable task and runs one worker pass over it.
func runConsolidationPass(t *testing.T, svc *MemoryMessageService, db *gorm.DB, taskID string) {
	t.Helper()
	if err := db.Create(&entity.Task{ID: taskID, DocID: "mem-1", TaskType: "memory"}).Error; err != nil {
		t.Fatalf("seed task: %v", err)
	}
	if err := db.Create(&entity.MemoryTask{
		TaskID: taskID, MemoryID: "mem-1", Kind: entity.MemoryTaskKindConsolidate,
		State: entity.MemoryTaskStatePending, Input: entity.JSONMap{"memory_id": "mem-1"},
	}).Error; err != nil {
		t.Fatalf("seed memory task: %v", err)
	}
	if _, err := svc.HandleSaveToMemoryTask(t.Context(), taskID, "worker-1"); err != nil {
		t.Fatalf("HandleSaveToMemoryTask: %v", err)
	}
}

// batchConsolidationDocEngine applies the message-id filter a real store would
// use when reading superseded rows, so a batch test can inspect which rows were
// closed without changing the older unfiltered fake.
type batchConsolidationDocEngine struct {
	consolidationDocEngine
}

func (e *batchConsolidationDocEngine) Search(ctx context.Context, req *enginetypes.SearchRequest) (*enginetypes.SearchResult, error) {
	if rawIDs, ok := req.Filter["message_id"].([]interface{}); ok {
		wanted := make(map[int64]struct{}, len(rawIDs))
		for _, raw := range rawIDs {
			wanted[memoryInt64Param(raw)] = struct{}{}
		}
		chunks := make([]map[string]interface{}, 0)
		for _, row := range e.rows {
			if _, ok := wanted[memoryInt64Param(row["message_id"])]; ok {
				chunks = append(chunks, row)
			}
		}
		return &enginetypes.SearchResult{Chunks: chunks, Total: int64(len(chunks))}, nil
	}
	return e.consolidationDocEngine.Search(ctx, req)
}

func TestConsolidationExcludesInvalidObservations(t *testing.T) {
	var searched *enginetypes.SearchRequest
	engine := &armsRecordingEngine{
		answer: func(req *enginetypes.SearchRequest) ([]map[string]interface{}, error) {
			searched = req
			validMeta := encodeMemoryRowMeta(observationMeta("alice-employer", "world:statement", []int64{1}, nil))
			invalidMeta := encodeMemoryRowMeta(observationMeta("old-employer", "world:statement", []int64{2}, nil))
			return []map[string]interface{}{
				{"id": "obs-valid", "content": "Alice works at Acme.", "valid_at": "2026-11-01 00:00:00", "meta": validMeta},
				{"id": "obs-invalid", "content": "Alice works at Initech.", "valid_at": "2026-10-01 00:00:00", "invalid_at": "2026-11-01 00:00:00", "meta": invalidMeta},
			}, nil
		},
	}
	svc := NewMemoryService(nil, engine)
	mem := &CreateMemoryResponse{Memory: entity.Memory{ID: "mem-invalid", TenantID: "tenant-1"}}
	got, err := svc.loadObservations(t.Context(), mem, "world:statement")
	if err != nil {
		t.Fatalf("loadObservations: %v", err)
	}
	if len(got) != 1 || got[0].ID != "obs-valid" {
		t.Fatalf("loadObservations = %+v, want only the valid observation", got)
	}
	if searched == nil {
		t.Fatal("loadObservations did not query the store")
	}
	exclusions := enginetypes.FilterExclusions(searched.Filter["must_not"])
	hasForget, hasInvalid := false, false
	for _, exclusion := range exclusions {
		switch exclusion["exists"] {
		case "forget_at":
			hasForget = true
		case "invalid_at":
			hasInvalid = true
		}
	}
	if !hasForget || !hasInvalid {
		t.Fatalf("observation query must exclude forget_at and invalid_at, got %#v", searched.Filter["must_not"])
	}
}

func TestRefineConsolidationCandidatesUsesBatchState(t *testing.T) {
	latest := consolidationObservation{
		ID: "obs-1", Key: "alice-employer", Text: "Alice works at Acme.", SourceMessageIDs: []int64{1, 2},
	}
	states := map[string]consolidationObservation{"obs-1": latest}
	deleted := map[string]struct{}{"obs-deleted": {}}
	recalled := []consolidationObservation{
		{ID: "obs-1", Key: "alice-employer", Text: "Alice works at Initech.", SourceMessageIDs: []int64{1}},
		{ID: "obs-deleted", Key: "old-office", Text: "Office in Chengdu."},
		{ID: "obs-other", Key: "other", Text: "Other statement."},
	}
	refined := refineConsolidationCandidates(recalled, states, deleted)
	if len(refined) != 2 {
		t.Fatalf("refineConsolidationCandidates returned %+v, want updated and other candidates", refined)
	}
	if refined[0].Text != latest.Text || len(refined[0].SourceMessageIDs) != 2 {
		t.Fatalf("stale candidate was not replaced by batch state: %+v", refined[0])
	}
	if refined[1].ID != "obs-other" {
		t.Fatalf("unrelated candidate changed or deleted candidate leaked: %+v", refined)
	}
}

// TestConsolidationPassWritesObservationAndStampsRows is one full worker pass: a
// create action writes the observation, the skip action stamps its row, every
// source row is accounted for, and both the state row and the task complete.
func TestConsolidationPassWritesObservationAndStampsRows(t *testing.T) {
	now := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	pinMemoryNow(t, now)
	db := setupConsolidationTestDB(t)

	docEngine := &consolidationDocEngine{
		rows: []map[string]interface{}{
			{
				"id": "mem-1_11", "message_id": int64(11), "message_type": "memory_facts",
				"fact_type": "world", "content": "Alice works at Acme.", "valid_at": "2026-11-01 00:00:00",
				"meta": encodeMemoryRowMeta(memoryRowMeta{
					FactType: "world", Evidence: "I joined Acme last week.",
					Entities: []string{"Alice", "Acme"},
				}),
			},
			{"id": "mem-1_12", "message_id": int64(12), "message_type": "memory_facts",
				"content": "Thanks!", "valid_at": "2026-11-02 00:00:00"},
		},
	}
	svc := NewMemoryMessageService(NewMemoryService(db, docEngine))
	svc.saveMessages = func(_ context.Context, _ *CreateMemoryResponse, messages []map[string]any) error {
		docEngine.inserted = append(docEngine.inserted, messages...)
		return nil
	}
	svc.consolidationChat = func(context.Context, *CreateMemoryResponse, string, string) (string, error) {
		return `{"actions":[
			{"action":"create","key":"alice-employer","text":"Alice works at Acme.","source_message_ids":[11]},
			{"action":"skip","source_message_ids":[12],"reason":"thanks"}
		]}`, nil
	}

	if err := dao.NewMemoryConsolidationDAO().Request(t.Context(), db, "mem-1", now); err != nil {
		t.Fatalf("seed consolidation state: %v", err)
	}
	runConsolidationPass(t, svc, db, "consolidation-task")

	if len(docEngine.inserted) != 1 {
		t.Fatalf("inserted %d observations, want 1: %+v", len(docEngine.inserted), docEngine.inserted)
	}
	observation := docEngine.inserted[0]
	if observation["message_type"] != memoryObservationType || observation["fact_type"] != memoryFactTypeObservation {
		t.Fatalf("inserted observation = %+v", observation)
	}
	meta := decodeMemoryRowMeta(observation["meta"])
	if meta.ObservationKey != "alice-employer" || meta.MergeGroup != "world:statement" {
		t.Fatalf("observation meta = %+v", meta)
	}
	if len(meta.SourceMessageIDs) != 1 || meta.SourceMessageIDs[0] != 11 {
		t.Fatalf("observation evidence = %v, want [11]", meta.SourceMessageIDs)
	}
	if observation["consolidated_at"] != now.Format(memoryTimeLayout) {
		t.Fatalf("observation consolidated_at = %v", observation["consolidated_at"])
	}
	// The numeric companions are what the as-of / window pushdown filters on, so
	// an observation without them is invisible to every time-scoped recall.
	wantValid, ok := memoryEpochSeconds(memoryStringParam(observation["valid_at"]))
	if !ok {
		t.Fatalf("observation valid_at = %v", observation["valid_at"])
	}
	if observation["valid_at_flt"] != wantValid {
		t.Fatalf("observation valid_at_flt = %v, want %v", observation["valid_at_flt"], wantValid)
	}
	if observation["invalid_at_flt"] != float64(memoryOpenEndEpochSeconds) {
		t.Fatalf("observation invalid_at_flt = %v, want the open-end sentinel", observation["invalid_at_flt"])
	}
	observationID, _ := observation["id"].(string)

	var assigned, skipped bool
	for _, update := range docEngine.updates {
		ids, _ := update.condition["id"].([]string)
		if len(ids) != 1 {
			continue
		}
		switch ids[0] {
		case "mem-1_11":
			assigned = true
			stamped := decodeMemoryRowMeta(update.value["meta"])
			if stamped.ObservationID != observationID {
				t.Fatalf("source row stamped with %q, want %q", stamped.ObservationID, observationID)
			}
			// The stamp adds the observation id; the row's own detail must
			// survive, because no other column carries it.
			if stamped.FactType != "world" || stamped.Evidence != "I joined Acme last week." ||
				strings.Join(stamped.Entities, ",") != "Alice,Acme" {
				t.Fatalf("source row lost its detail: %+v", stamped)
			}
			if update.value["consolidated_at"] != now.Format(memoryTimeLayout) {
				t.Fatalf("source consolidated_at = %v", update.value["consolidated_at"])
			}
		case "mem-1_12":
			skipped = true
			if _, ok := update.value["meta"]; ok {
				t.Fatalf("a skipped row must not be linked to an observation: %+v", update.value)
			}
		}
	}
	if !assigned || !skipped {
		t.Fatalf("row stamps missing (assigned=%v skipped=%v): %+v", assigned, skipped, docEngine.updates)
	}

	state, err := dao.NewMemoryConsolidationDAO().Get(t.Context(), db, "mem-1")
	if err != nil || state == nil || state.Status != entity.MemoryConsolidationIdle {
		t.Fatalf("state after pass = %+v, %v", state, err)
	}
	var claimed entity.MemoryTask
	if err := db.Where("task_id = ?", "consolidation-task").Take(&claimed).Error; err != nil {
		t.Fatalf("load memory task: %v", err)
	}
	if claimed.State != entity.MemoryTaskStateCompleted {
		t.Fatalf("task state = %q, want completed", claimed.State)
	}
}

// TestConsolidationMergeActionAccumulatesProof pins the restatement path: a merge
// action keeps the sentence and grows the evidence, so a repeated statement
// becomes proof instead of a second observation.
func TestConsolidationMergeActionAccumulatesProof(t *testing.T) {
	now := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	pinMemoryNow(t, now)
	db := setupConsolidationTestDB(t)

	docEngine := &consolidationDocEngine{
		rows: []map[string]interface{}{
			{"id": "mem-1_11", "message_id": int64(11), "message_type": "memory_facts",
				"content": "Alice works at Acme.", "valid_at": "2026-11-01 00:00:00"},
		},
		observations: []map[string]interface{}{
			{
				"id": "mem-1_90", "content": "Alice works at Acme.",
				"meta": encodeMemoryRowMeta(observationMeta("alice-employer", "world:statement", []int64{9, 10}, nil)),
			},
		},
	}
	svc := NewMemoryMessageService(NewMemoryService(db, docEngine))
	svc.saveMessages = func(_ context.Context, _ *CreateMemoryResponse, messages []map[string]any) error {
		docEngine.inserted = append(docEngine.inserted, messages...)
		return nil
	}
	svc.consolidationChat = func(context.Context, *CreateMemoryResponse, string, string) (string, error) {
		return `{"actions":[{"action":"merge","target_observation_id":"mem-1_90","source_message_ids":[11]}]}`, nil
	}
	if err := dao.NewMemoryConsolidationDAO().Request(t.Context(), db, "mem-1", now); err != nil {
		t.Fatalf("seed consolidation state: %v", err)
	}
	runConsolidationPass(t, svc, db, "task-merge")

	if len(docEngine.inserted) != 0 {
		t.Fatalf("merge must not insert a new observation: %+v", docEngine.inserted)
	}
	var merged bool
	for _, update := range docEngine.updates {
		if update.condition["id"] != "mem-1_90" {
			continue
		}
		merged = true
		if update.value["content"] != "Alice works at Acme." {
			t.Fatalf("merge must keep the sentence: %v", update.value["content"])
		}
		meta := decodeMemoryRowMeta(update.value["meta"])
		if len(meta.SourceMessageIDs) != 3 {
			t.Fatalf("merged evidence = %v, want [9 10 11]", meta.SourceMessageIDs)
		}
	}
	if !merged {
		t.Fatalf("existing observation was not updated: %+v", docEngine.updates)
	}
}

// TestConsolidationUpdateKeepsHistory pins the rewrite path: a changed value
// replaces the sentence and keeps the previous wording as history.
func TestConsolidationUpdateKeepsHistory(t *testing.T) {
	now := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	pinMemoryNow(t, now)
	db := setupConsolidationTestDB(t)

	docEngine := &consolidationDocEngine{
		rows: []map[string]interface{}{
			{"id": "mem-1_11", "message_id": int64(11), "message_type": "memory_facts",
				"content": "Alice works at Acme.", "valid_at": "2026-11-01 00:00:00"},
		},
		observations: []map[string]interface{}{
			{
				"id": "mem-1_90", "content": "Alice works at Initech.",
				"meta": encodeMemoryRowMeta(observationMeta("alice-employer", "world:statement", []int64{9}, nil)),
			},
		},
	}
	svc := NewMemoryMessageService(NewMemoryService(db, docEngine))
	svc.saveMessages = func(_ context.Context, _ *CreateMemoryResponse, messages []map[string]any) error {
		docEngine.inserted = append(docEngine.inserted, messages...)
		return nil
	}
	svc.consolidationChat = func(context.Context, *CreateMemoryResponse, string, string) (string, error) {
		return `{"actions":[{"action":"update","target_observation_id":"alice-employer",
			"text":"Alice works at Acme; previously at Initech.","source_message_ids":[11]}]}`, nil
	}
	if err := dao.NewMemoryConsolidationDAO().Request(t.Context(), db, "mem-1", now); err != nil {
		t.Fatalf("seed consolidation state: %v", err)
	}
	runConsolidationPass(t, svc, db, "task-update")

	var rewritten bool
	for _, update := range docEngine.updates {
		if update.condition["id"] != "mem-1_90" {
			continue
		}
		rewritten = true
		if update.value["content"] != "Alice works at Acme; previously at Initech." {
			t.Fatalf("rewritten content = %v", update.value["content"])
		}
		meta := decodeMemoryRowMeta(update.value["meta"])
		if len(meta.History) != 1 || meta.History[0] != "Alice works at Initech." {
			t.Fatalf("history = %v, want the previous wording", meta.History)
		}
		if len(meta.SourceMessageIDs) != 2 {
			t.Fatalf("evidence = %v, want [9 11]", meta.SourceMessageIDs)
		}
	}
	if !rewritten {
		t.Fatalf("observation was not rewritten: %+v", docEngine.updates)
	}
}

// TestConsolidationDeleteInvalidatesObservation pins the delete path: the
// observation stops being current and its source rows are still stamped.
func TestConsolidationDeleteInvalidatesObservation(t *testing.T) {
	now := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	pinMemoryNow(t, now)
	db := setupConsolidationTestDB(t)

	docEngine := &consolidationDocEngine{
		rows: []map[string]interface{}{
			{"id": "mem-1_11", "message_id": int64(11), "message_type": "memory_facts",
				"content": "The office is in Chengdu.", "valid_at": "2026-11-01 00:00:00"},
		},
		observations: []map[string]interface{}{
			{
				"id": "mem-1_90", "content": "The office is in Chengdu.",
				"meta": encodeMemoryRowMeta(observationMeta("office-city", "world:statement", []int64{9}, nil)),
			},
		},
	}
	svc := NewMemoryMessageService(NewMemoryService(db, docEngine))
	svc.saveMessages = func(_ context.Context, _ *CreateMemoryResponse, messages []map[string]any) error {
		docEngine.inserted = append(docEngine.inserted, messages...)
		return nil
	}
	svc.consolidationChat = func(context.Context, *CreateMemoryResponse, string, string) (string, error) {
		return `{"actions":[{"action":"delete","target_observation_id":"mem-1_90","source_message_ids":[11]}]}`, nil
	}
	if err := dao.NewMemoryConsolidationDAO().Request(t.Context(), db, "mem-1", now); err != nil {
		t.Fatalf("seed consolidation state: %v", err)
	}
	runConsolidationPass(t, svc, db, "task-delete")

	var invalidated, stampedSource bool
	for _, update := range docEngine.updates {
		if update.condition["id"] == "mem-1_90" {
			invalidated = true
			if update.value["invalid_at"] != now.Format(memoryTimeLayout) {
				t.Fatalf("invalid_at = %v, want the pass stamp", update.value["invalid_at"])
			}
		}
		if ids, ok := update.condition["id"].([]string); ok && len(ids) == 1 && ids[0] == "mem-1_11" {
			if update.value["consolidated_at"] == now.Format(memoryTimeLayout) {
				stampedSource = true
			}
		}
	}
	if !invalidated {
		t.Fatalf("observation was not invalidated: %+v", docEngine.updates)
	}
	if !stampedSource {
		t.Fatalf("delete source row was not stamped consolidated: %+v", docEngine.updates)
	}
}

func TestConsolidationBatchUpdateThenMergeByKeyUsesLatestState(t *testing.T) {
	now := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	pinMemoryNow(t, now)
	db := setupConsolidationTestDB(t)

	docEngine := &batchConsolidationDocEngine{consolidationDocEngine: consolidationDocEngine{
		rows: []map[string]interface{}{
			{"id": "mem-1_11", "message_id": int64(11), "message_type": "memory_facts",
				"content": "Alice works at Acme.", "valid_at": "2026-11-01 00:00:00",
				"meta": encodeMemoryRowMeta(memoryRowMeta{Context: "scope-1"})},
			{"id": "mem-1_12", "message_id": int64(12), "message_type": "memory_facts",
				"content": "Alice works at Acme.", "valid_at": "2026-11-02 00:00:00",
				"meta": encodeMemoryRowMeta(memoryRowMeta{Context: "scope-1"})},
		},
		observations: []map[string]interface{}{
			{
				"id": "mem-1_90", "content": "Alice works at Initech.",
				"meta": encodeMemoryRowMeta(observationMeta("alice-employer", "world:statement", []int64{9}, nil)),
			},
		},
	}}
	svc := NewMemoryMessageService(NewMemoryService(db, docEngine))
	svc.saveMessages = func(_ context.Context, _ *CreateMemoryResponse, messages []map[string]any) error {
		docEngine.inserted = append(docEngine.inserted, messages...)
		return nil
	}
	svc.consolidationChat = func(context.Context, *CreateMemoryResponse, string, string) (string, error) {
		return `{"actions":[
			{"action":"update","target_observation_id":"mem-1_90","text":"Alice works at Acme.","source_message_ids":[11]},
			{"action":"merge","target_observation_id":"alice-employer","source_message_ids":[12]}
		]}`, nil
	}
	if err := dao.NewMemoryConsolidationDAO().Request(t.Context(), db, "mem-1", now); err != nil {
		t.Fatalf("seed consolidation state: %v", err)
	}
	runConsolidationPass(t, svc, db, "task-batch-merge")

	var observationUpdates []consolidationUpdate
	for _, update := range docEngine.updates {
		if update.condition["id"] == "mem-1_90" {
			observationUpdates = append(observationUpdates, update)
		}
	}
	if len(observationUpdates) != 2 {
		t.Fatalf("observation updates = %d, want update and merge writes", len(observationUpdates))
	}
	last := observationUpdates[len(observationUpdates)-1]
	if last.value["content"] != "Alice works at Acme." {
		t.Fatalf("merge by key used a stale text: %v", last.value["content"])
	}
	meta := decodeMemoryRowMeta(last.value["meta"])
	if len(meta.SourceMessageIDs) != 3 || meta.SourceMessageIDs[0] != 9 || meta.SourceMessageIDs[1] != 11 || meta.SourceMessageIDs[2] != 12 {
		t.Fatalf("merged sources = %v, want [9 11 12]", meta.SourceMessageIDs)
	}
	if len(meta.History) != 1 || meta.History[0] != "Alice works at Initech." {
		t.Fatalf("history = %v, want [Alice works at Initech.]", meta.History)
	}
	if meta.Context != "scope-1" {
		t.Fatalf("context = %q, want scope-1", meta.Context)
	}
	stamped := make(map[string]bool)
	for _, update := range docEngine.updates {
		ids, _ := update.condition["id"].([]string)
		for _, id := range ids {
			if update.value["consolidated_at"] == now.Format(memoryTimeLayout) {
				stamped[id] = true
			}
		}
	}
	if !stamped["mem-1_11"] || !stamped["mem-1_12"] {
		t.Fatalf("batch rows stamped = %v, want both source rows", stamped)
	}
}

func TestConsolidationBatchPreservesSupersededMetadataOnStamp(t *testing.T) {
	now := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	pinMemoryNow(t, now)
	db := setupConsolidationTestDB(t)

	docEngine := &batchConsolidationDocEngine{consolidationDocEngine: consolidationDocEngine{
		rows: []map[string]interface{}{
			{"id": "mem-1_11", "message_id": int64(11), "message_type": "memory_facts",
				"content": "Alice works at Acme.", "valid_at": "2026-11-01 00:00:00"},
			{"id": "mem-1_12", "message_id": int64(12), "message_type": "memory_facts",
				"content": "Alice works at Globex.", "valid_at": "2026-11-02 00:00:00"},
		},
		observations: []map[string]interface{}{
			{
				"id": "mem-1_90", "content": "Alice works at Initech.",
				"meta": encodeMemoryRowMeta(observationMeta("alice-employer", "world:statement", []int64{9}, nil)),
			},
		},
	}}
	svc := NewMemoryMessageService(NewMemoryService(db, docEngine))
	svc.saveMessages = func(_ context.Context, _ *CreateMemoryResponse, messages []map[string]any) error {
		docEngine.inserted = append(docEngine.inserted, messages...)
		return nil
	}
	svc.consolidationChat = func(context.Context, *CreateMemoryResponse, string, string) (string, error) {
		return `{"actions":[
			{"action":"update","target_observation_id":"mem-1_90","text":"Alice works at Acme.","source_message_ids":[11]},
			{"action":"update","target_observation_id":"alice-employer","text":"Alice works at Globex.","source_message_ids":[12]}
		]}`, nil
	}
	if err := dao.NewMemoryConsolidationDAO().Request(t.Context(), db, "mem-1", now); err != nil {
		t.Fatalf("seed consolidation state: %v", err)
	}
	runConsolidationPass(t, svc, db, "task-batch-supersede")

	var closed, stampedRow bool
	for _, update := range docEngine.updates {
		if update.condition["id"] == "mem-1_11" {
			if update.value["invalid_at"] == now.Format(memoryTimeLayout) {
				closed = true
				meta := decodeMemoryRowMeta(update.value["meta"])
				if meta.SupersededBy != "12" {
					t.Fatalf("superseded meta = %+v, want SupersededBy 12", meta)
				}
			}
		}
		if ids, ok := update.condition["id"].([]string); ok && len(ids) == 1 && ids[0] == "mem-1_11" &&
			update.value["consolidated_at"] == now.Format(memoryTimeLayout) {
			stampedRow = true
			meta := decodeMemoryRowMeta(update.value["meta"])
			if meta.SupersededBy != "12" || meta.ObservationID != "mem-1_90" {
				t.Fatalf("batch stamp lost metadata: %+v", meta)
			}
		}
		if update.condition["id"] == "mem-1_90" {
			meta := decodeMemoryRowMeta(update.value["meta"])
			if update.value["content"] == "Alice works at Globex." {
				if len(meta.History) != 2 || meta.History[0] != "Alice works at Initech." || meta.History[1] != "Alice works at Acme." {
					t.Fatalf("history = %v, want both rewrites", meta.History)
				}
				if len(meta.SourceMessageIDs) != 3 {
					t.Fatalf("sources = %v, want [9 11 12]", meta.SourceMessageIDs)
				}
			}
		}
	}
	if !closed || !stampedRow {
		t.Fatalf("superseded row metadata checks failed (closed=%v stamped=%v): %+v", closed, stampedRow, docEngine.updates)
	}
}

func TestConsolidationBatchDeleteSkipsLaterActionsOnTarget(t *testing.T) {
	now := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	pinMemoryNow(t, now)
	db := setupConsolidationTestDB(t)

	docEngine := &batchConsolidationDocEngine{consolidationDocEngine: consolidationDocEngine{
		rows: []map[string]interface{}{
			{"id": "mem-1_11", "message_id": int64(11), "message_type": "memory_facts",
				"content": "The office is in Chengdu.", "valid_at": "2026-11-01 00:00:00"},
			{"id": "mem-1_12", "message_id": int64(12), "message_type": "memory_facts",
				"content": "The office is in Beijing.", "valid_at": "2026-11-02 00:00:00"},
		},
		observations: []map[string]interface{}{
			{
				"id": "mem-1_90", "content": "The office is in Chengdu.",
				"meta": encodeMemoryRowMeta(observationMeta("office-city", "world:statement", []int64{9}, nil)),
			},
		},
	}}
	svc := NewMemoryMessageService(NewMemoryService(db, docEngine))
	svc.saveMessages = func(_ context.Context, _ *CreateMemoryResponse, messages []map[string]any) error {
		docEngine.inserted = append(docEngine.inserted, messages...)
		return nil
	}
	svc.consolidationChat = func(context.Context, *CreateMemoryResponse, string, string) (string, error) {
		return `{"actions":[
			{"action":"delete","target_observation_id":"mem-1_90","source_message_ids":[11]},
			{"action":"update","target_observation_id":"mem-1_90","text":"The office is in Beijing.","source_message_ids":[12]}
		]}`, nil
	}
	if err := dao.NewMemoryConsolidationDAO().Request(t.Context(), db, "mem-1", now); err != nil {
		t.Fatalf("seed consolidation state: %v", err)
	}
	runConsolidationPass(t, svc, db, "task-delete-skip")

	var invalidated, deleteStamped bool
	for _, update := range docEngine.updates {
		if update.condition["id"] == "mem-1_90" {
			if update.value["invalid_at"] == now.Format(memoryTimeLayout) {
				invalidated = true
			}
			if update.value["content"] == "The office is in Beijing." {
				t.Fatalf("update after delete was applied: %+v", update)
			}
		}
		if ids, ok := update.condition["id"].([]string); ok {
			for _, id := range ids {
				if id == "mem-1_11" && update.value["consolidated_at"] == now.Format(memoryTimeLayout) {
					deleteStamped = true
				}
				if id == "mem-1_12" && update.value["consolidated_at"] == now.Format(memoryTimeLayout) {
					t.Fatalf("skipped update row was stamped consolidated: %+v", update)
				}
			}
		}
	}
	if !invalidated || !deleteStamped {
		t.Fatalf("delete outcome missing (invalidated=%v stamped=%v): %+v", invalidated, deleteStamped, docEngine.updates)
	}
}

// TestConsolidationFailureMarksSingleRow pins the terminal failure: a row a
// single-row retry still cannot merge is marked, so it neither fails the task nor
// returns in the next batch.
func TestConsolidationFailureMarksSingleRow(t *testing.T) {
	now := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	pinMemoryNow(t, now)
	db := setupConsolidationTestDB(t)

	docEngine := &consolidationDocEngine{
		rows: []map[string]interface{}{
			{"id": "mem-1_11", "message_id": int64(11), "message_type": "memory_facts",
				"content": "Alice works at Acme.", "valid_at": "2026-11-01 00:00:00"},
		},
	}
	svc := NewMemoryMessageService(NewMemoryService(db, docEngine))
	svc.saveMessages = func(context.Context, *CreateMemoryResponse, []map[string]any) error { return nil }
	svc.consolidationChat = func(context.Context, *CreateMemoryResponse, string, string) (string, error) {
		return "not JSON", nil
	}
	if err := dao.NewMemoryConsolidationDAO().Request(t.Context(), db, "mem-1", now); err != nil {
		t.Fatalf("seed consolidation state: %v", err)
	}
	runConsolidationPass(t, svc, db, "task-fail")

	var marked bool
	for _, update := range docEngine.updates {
		stamp, ok := update.value["consolidation_failed_at"]
		if !ok {
			continue
		}
		marked = true
		if stamp != now.Format(memoryConsolidationFailedAtLayout) {
			t.Fatalf("failed_at = %v, want the pass stamp", stamp)
		}
		// The mark is one column. meta is not a second copy, so a row only has to
		// be cleared in one place to become mergeable again.
		if _, duplicated := update.value["meta"]; duplicated {
			t.Fatal("the failure mark must not be duplicated in meta")
		}
		if _, ok := update.value["consolidated_at"]; ok {
			t.Fatal("a failed row must not also be stamped consolidated")
		}
	}
	if !marked {
		t.Fatalf("the row was not marked: %+v", docEngine.updates)
	}
	var claimed entity.MemoryTask
	if err := db.Where("task_id = ?", "task-fail").Take(&claimed).Error; err != nil {
		t.Fatalf("load memory task: %v", err)
	}
	if claimed.State != entity.MemoryTaskStateCompleted {
		t.Fatalf("task state = %q, want completed (a failed row must not fail the pass)", claimed.State)
	}
}

// TestConsolidationTriageDropsChatter pins the optional first exchange: rows the
// decision model calls chatter are stamped without ever reaching the merge model.
func TestConsolidationTriageDropsChatter(t *testing.T) {
	now := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	pinMemoryNow(t, now)
	db := setupConsolidationTestDB(t)

	docEngine := &consolidationDocEngine{
		rows: []map[string]interface{}{
			{"id": "mem-1_11", "message_id": int64(11), "message_type": "memory_facts",
				"content": "Thanks a lot!", "valid_at": "2026-11-01 00:00:00"},
		},
	}
	svc := NewMemoryMessageService(NewMemoryService(db, docEngine))
	svc.saveMessages = func(context.Context, *CreateMemoryResponse, []map[string]any) error { return nil }
	svc.triageTarget = func(context.Context, *CreateMemoryResponse) (*modelTarget, error) {
		return &modelTarget{ModelName: "decision-model-preview"}, nil
	}
	svc.triageJudge = func(_ context.Context, _ *modelTarget, row consolidationSourceRow, _ []consolidationObservation) (*triageDecision, error) {
		if row.MessageID != 11 {
			t.Fatalf("triage asked about row %d, want 11", row.MessageID)
		}
		return &triageDecision{Relation: triageRelationChatter}, nil
	}
	svc.consolidationChat = func(context.Context, *CreateMemoryResponse, string, string) (string, error) {
		t.Fatal("a chattered row must not reach the merge model")
		return "", nil
	}
	if err := dao.NewMemoryConsolidationDAO().Request(t.Context(), db, "mem-1", now); err != nil {
		t.Fatalf("seed consolidation state: %v", err)
	}
	runConsolidationPass(t, svc, db, "task-screen")

	var stamped bool
	for _, update := range docEngine.updates {
		ids, _ := update.condition["id"].([]string)
		if len(ids) == 1 && ids[0] == "mem-1_11" && update.value["consolidated_at"] != nil {
			stamped = true
		}
	}
	if !stamped {
		t.Fatalf("the chattered row was not stamped: %+v", docEngine.updates)
	}
}

// TestConsolidationTriageFailsOpen pins the rule that triage may only make a pass
// cheaper: a judge that errors leaves every row to the merge model.
func TestConsolidationTriageFailsOpen(t *testing.T) {
	now := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	pinMemoryNow(t, now)
	db := setupConsolidationTestDB(t)

	docEngine := &consolidationDocEngine{
		rows: []map[string]interface{}{
			{"id": "mem-1_11", "message_id": int64(11), "message_type": "memory_facts",
				"content": "The user lives in Berlin.", "valid_at": "2026-11-01 00:00:00"},
		},
	}
	svc := NewMemoryMessageService(NewMemoryService(db, docEngine))
	svc.saveMessages = func(context.Context, *CreateMemoryResponse, []map[string]any) error { return nil }
	svc.triageTarget = func(context.Context, *CreateMemoryResponse) (*modelTarget, error) {
		return &modelTarget{ModelName: "decision-model-preview"}, nil
	}
	svc.triageJudge = func(context.Context, *modelTarget, consolidationSourceRow, []consolidationObservation) (*triageDecision, error) {
		return nil, errors.New("decision endpoint is down")
	}
	merged := false
	svc.consolidationChat = func(context.Context, *CreateMemoryResponse, string, string) (string, error) {
		merged = true
		return `{"actions":[{"action":"create","key":"home","text":"The user lives in Berlin.","source_message_ids":[11]}]}`, nil
	}
	if err := dao.NewMemoryConsolidationDAO().Request(t.Context(), db, "mem-1", now); err != nil {
		t.Fatalf("seed consolidation state: %v", err)
	}
	runConsolidationPass(t, svc, db, "task-failopen")

	if !merged {
		t.Fatal("a row the judge could not classify must still reach the merge model")
	}
}

// TestVerifyMergePrefersTheFirstAcceptedCandidate pins the pair verification: the
// first accepted candidate wins, and a temporary failure stops the pass.
func TestVerifyMergePrefersTheFirstAcceptedCandidate(t *testing.T) {
	svc := &MemoryMessageService{}
	svc.mergeChat = func(context.Context, *CreateMemoryResponse, string, string) (string, error) {
		return `{"decision":"merge"}`, nil
	}
	candidates := []consolidationObservation{
		{ID: "mem-1_90", Key: "alice-employer"},
		{ID: "mem-1_91", Key: "alice-employer-old"},
	}
	chosen, err := svc.verifyMerge(t.Context(), &CreateMemoryResponse{}, "Alice works at Acme.", candidates)
	if err != nil || chosen == nil || chosen.ID != "mem-1_90" {
		t.Fatalf("chosen = %+v, want the first candidate", chosen)
	}

	svc.mergeChat = func(context.Context, *CreateMemoryResponse, string, string) (string, error) {
		return "", context.DeadlineExceeded
	}
	if chosen, err := svc.verifyMerge(t.Context(), &CreateMemoryResponse{}, "text", candidates); chosen != nil || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("verification returned %+v, %v", chosen, err)
	}
}

// TestConsolidationUsesThePerMemoryIndex pins the index resolution: an Infinity
// memory keeps its rows in its own table, so reading through the shared name
// returned nothing and every read-side pass silently did no work.
func TestConsolidationUsesThePerMemoryIndex(t *testing.T) {
	now := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	pinMemoryNow(t, now)
	db := setupConsolidationTestDB(t)

	docEngine := &consolidationDocEngine{engineType: "infinity"}
	svc := NewMemoryMessageService(NewMemoryService(db, docEngine))
	mem := formatRetDataFromMemory(&entity.Memory{ID: "mem-1", TenantID: "tenant-1"})
	if _, err := svc.memories.loadUnconsolidatedRows(t.Context(), mem); err != nil {
		t.Fatalf("loadUnconsolidatedRows: %v", err)
	}
	if _, err := svc.memories.loadObservations(t.Context(), mem, "world:statement"); err != nil {
		t.Fatalf("loadObservations: %v", err)
	}
	want := MemoryIndexName("tenant-1") + "_mem-1"
	if len(docEngine.indexNames) == 0 {
		t.Fatal("no index was addressed")
	}
	for _, name := range docEngine.indexNames {
		if name != want {
			t.Fatalf("addressed index %q, want %q", name, want)
		}
	}
}

// TestConsolidationConcurrentPassExitsWithoutWork pins the exclusivity: a second
// durable task for a memory another worker is running completes as a no-op.
func TestConsolidationConcurrentPassExitsWithoutWork(t *testing.T) {
	now := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	pinMemoryNow(t, now)
	db := setupConsolidationTestDB(t)

	docEngine := &consolidationDocEngine{
		rows: []map[string]interface{}{
			{"id": "mem-1_11", "message_id": int64(11), "message_type": "memory_facts", "content": "Alice works at Acme."},
		},
	}
	svc := NewMemoryMessageService(NewMemoryService(db, docEngine))
	svc.saveMessages = func(_ context.Context, _ *CreateMemoryResponse, messages []map[string]any) error {
		docEngine.inserted = append(docEngine.inserted, messages...)
		return nil
	}
	svc.consolidationChat = func(context.Context, *CreateMemoryResponse, string, string) (string, error) {
		t.Fatal("a second pass must not call the model")
		return "", nil
	}
	if err := dao.NewMemoryConsolidationDAO().Request(t.Context(), db, "mem-1", now); err != nil {
		t.Fatalf("seed consolidation state: %v", err)
	}
	leaseUntil := now.Add(time.Minute)
	if err := db.Create(&entity.MemoryTask{
		TaskID: "task-owner", MemoryID: "mem-1", Kind: entity.MemoryTaskKindConsolidate,
		State: entity.MemoryTaskStatePending, LeaseOwner: "worker-owner", LeaseExpiresAt: &leaseUntil,
		Input: entity.JSONMap{"memory_id": "mem-1"},
	}).Error; err != nil {
		t.Fatalf("seed owner task: %v", err)
	}
	if acquired, err := dao.NewMemoryConsolidationDAO().MarkRunning(t.Context(), db, "mem-1", "task-owner", 1, now); err != nil || !acquired {
		t.Fatalf("pre-acquire state = %v, %v", acquired, err)
	}
	runConsolidationPass(t, svc, db, "task-second")
	if len(docEngine.inserted) != 0 || len(docEngine.updates) != 0 {
		t.Fatalf("concurrent pass wrote data: %+v %+v", docEngine.inserted, docEngine.updates)
	}
}

// TestConsolidationPassQueuesNextBatchWhenRowsRemain pins the incremental path: a
// batch that leaves unconsolidated rows keeps the memory pending and queues the
// next pass instead of reporting it idle.
func TestConsolidationPassQueuesNextBatchWhenRowsRemain(t *testing.T) {
	now := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	pinMemoryNow(t, now)
	db := setupConsolidationTestDB(t)

	docEngine := &consolidationDocEngine{
		rows: []map[string]interface{}{
			{"id": "mem-1_11", "message_id": int64(11), "message_type": "memory_facts", "content": "Alice works at Acme."},
		},
		keepRowsAfterStamp: true,
	}
	svc := NewMemoryMessageService(NewMemoryService(db, docEngine))
	svc.saveMessages = func(_ context.Context, _ *CreateMemoryResponse, messages []map[string]any) error {
		docEngine.inserted = append(docEngine.inserted, messages...)
		return nil
	}
	svc.consolidationChat = func(context.Context, *CreateMemoryResponse, string, string) (string, error) {
		return `{"actions":[{"action":"create","key":"alice-employer","text":"Alice works at Acme.","source_message_ids":[11]}]}`, nil
	}
	if err := dao.NewMemoryConsolidationDAO().Request(t.Context(), db, "mem-1", now); err != nil {
		t.Fatalf("seed consolidation state: %v", err)
	}
	runConsolidationPass(t, svc, db, "task-batch")

	state, err := dao.NewMemoryConsolidationDAO().Get(t.Context(), db, "mem-1")
	if err != nil || state == nil || state.Status != entity.MemoryConsolidationPending {
		t.Fatalf("state after batch = %+v, %v", state, err)
	}
	var followUps []entity.MemoryTask
	if err := db.Where("memory_id = ? AND kind = ? AND state = ?", "mem-1",
		entity.MemoryTaskKindConsolidate, entity.MemoryTaskStatePending).Find(&followUps).Error; err != nil {
		t.Fatalf("load follow-up tasks: %v", err)
	}
	if len(followUps) != 1 {
		t.Fatalf("queued %d follow-up tasks, want 1", len(followUps))
	}
}

// consolidationPromptRowIDs reads the row ids a merge prompt actually carried,
// so a test can assert the batch size the model saw rather than the size the
// pass loaded.
func consolidationPromptRowIDs(userPrompt string) []int64 {
	var ids []int64
	inRows := false
	for _, line := range strings.Split(userPrompt, "\n") {
		switch {
		case strings.HasPrefix(line, "## New rows"):
			inRows = true
			continue
		case strings.HasPrefix(line, "## "):
			inRows = false
		}
		if !inRows || !strings.HasPrefix(line, "- id: ") {
			continue
		}
		var id int64
		if _, err := fmt.Sscanf(strings.TrimPrefix(line, "- id: "), "%d", &id); err == nil && id > 0 {
			ids = append(ids, id)
		}
	}
	return ids
}

// consolidationTestRows builds n unconsolidated world-fact rows, one statement
// each, as a stored engine result would carry them.
func consolidationTestRows(n int) []map[string]interface{} {
	rows := make([]map[string]interface{}, 0, n)
	for i := 1; i <= n; i++ {
		rows = append(rows, map[string]interface{}{
			"id":           fmt.Sprintf("mem-1_%d", i),
			"message_id":   int64(i),
			"message_type": "memory_facts",
			"fact_type":    "world",
			"content":      fmt.Sprintf("Row %d states a durable fact.", i),
			"valid_at":     "2026-11-01 00:00:00",
		})
	}
	return rows
}

// TestConsolidationMergeCallsCarryBoundedBatches pins the call shape: the pass
// still loads its 200-row window, but the model sees a bounded batch per call,
// and every loaded row is still shown exactly once across the calls.
func TestConsolidationMergeCallsCarryBoundedBatches(t *testing.T) {
	now := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	pinMemoryNow(t, now)
	mergeSize := config.DefaultMemoryConsolidationConfig().MergeBatchSize
	db := setupConsolidationTestDB(t)

	const rowCount = 30
	docEngine := &consolidationDocEngine{rows: consolidationTestRows(rowCount)}
	svc := NewMemoryMessageService(NewMemoryService(db, docEngine))
	svc.saveMessages = func(_ context.Context, _ *CreateMemoryResponse, messages []map[string]any) error {
		docEngine.inserted = append(docEngine.inserted, messages...)
		return nil
	}
	var batches [][]int64
	svc.consolidationChat = func(_ context.Context, _ *CreateMemoryResponse, _, userPrompt string) (string, error) {
		ids := consolidationPromptRowIDs(userPrompt)
		batches = append(batches, ids)
		actions := make([]string, 0, len(ids))
		for _, id := range ids {
			actions = append(actions, fmt.Sprintf(
				`{"action":"create","key":"row-%d","text":"row %d","source_message_ids":[%d]}`, id, id, id))
		}
		return `{"actions":[` + strings.Join(actions, ",") + `]}`, nil
	}
	if err := dao.NewMemoryConsolidationDAO().Request(t.Context(), db, "mem-1", now); err != nil {
		t.Fatalf("seed consolidation state: %v", err)
	}
	runConsolidationPass(t, svc, db, "task-bounded")

	if len(batches) == 0 {
		t.Fatal("the merge model was never called")
	}
	shown := make(map[int64]int, rowCount)
	for index, ids := range batches {
		if len(ids) > mergeSize {
			t.Fatalf("batch %d carried %d rows, want at most %d", index, len(ids), mergeSize)
		}
		for _, id := range ids {
			shown[id]++
		}
	}
	for id := int64(1); id <= rowCount; id++ {
		if shown[id] != 1 {
			t.Fatalf("row %d was shown %d time(s) across the merge calls, want exactly once", id, shown[id])
		}
	}
	if wantCalls := (rowCount + mergeSize - 1) / mergeSize; len(batches) != wantCalls {
		t.Fatalf("merge calls = %d, want %d bounded batches", len(batches), wantCalls)
	}
}

func TestConsolidationMergeCallsRespectConfiguredBatchSize(t *testing.T) {
	now := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	pinMemoryNow(t, now)
	db := setupConsolidationTestDB(t)

	const rowCount = 30
	docEngine := &consolidationDocEngine{rows: consolidationTestRows(rowCount)}
	svc := NewMemoryMessageService(NewMemoryService(db, docEngine, WithMemoryConfig(config.MemoryConfig{Consolidation: config.MemoryConsolidationConfig{MergeBatchSize: 20}})))
	svc.saveMessages = func(_ context.Context, _ *CreateMemoryResponse, messages []map[string]any) error {
		docEngine.inserted = append(docEngine.inserted, messages...)
		return nil
	}
	var sizes []int
	svc.consolidationChat = func(_ context.Context, _ *CreateMemoryResponse, _, userPrompt string) (string, error) {
		ids := consolidationPromptRowIDs(userPrompt)
		sizes = append(sizes, len(ids))
		actions := make([]string, 0, len(ids))
		for _, id := range ids {
			actions = append(actions, fmt.Sprintf(
				`{"action":"create","key":"row-%d","text":"row %d","source_message_ids":[%d]}`, id, id, id))
		}
		return `{"actions":[` + strings.Join(actions, ",") + `]}`, nil
	}
	if err := dao.NewMemoryConsolidationDAO().Request(t.Context(), db, "mem-1", now); err != nil {
		t.Fatalf("seed consolidation state: %v", err)
	}
	runConsolidationPass(t, svc, db, "task-configured-batch")

	if len(sizes) != 2 || sizes[0] != 20 || sizes[1] != 10 {
		t.Fatalf("batch sizes = %v, want [20 10]", sizes)
	}
}

// TestConsolidationRetriesASplitBatch pins the downgrade: a reply the model
// cannot produce for the whole batch is retried in halves, so a malformed
// answer costs extra calls instead of costing facts.
func TestConsolidationRetriesASplitBatch(t *testing.T) {
	now := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	pinMemoryNow(t, now)
	db := setupConsolidationTestDB(t)

	const rowCount = 6
	docEngine := &consolidationDocEngine{rows: consolidationTestRows(rowCount)}
	svc := NewMemoryMessageService(NewMemoryService(db, docEngine))
	svc.saveMessages = func(_ context.Context, _ *CreateMemoryResponse, messages []map[string]any) error {
		docEngine.inserted = append(docEngine.inserted, messages...)
		return nil
	}
	var sizes []int
	svc.consolidationChat = func(_ context.Context, _ *CreateMemoryResponse, _, userPrompt string) (string, error) {
		ids := consolidationPromptRowIDs(userPrompt)
		sizes = append(sizes, len(ids))
		if len(ids) > 1 {
			return "not json", nil
		}
		if len(ids) == 0 {
			return "not json", nil
		}
		return fmt.Sprintf(`{"actions":[{"action":"create","key":"row-%d","text":"row %d","source_message_ids":[%d]}]}`,
			ids[0], ids[0], ids[0]), nil
	}
	if err := dao.NewMemoryConsolidationDAO().Request(t.Context(), db, "mem-1", now); err != nil {
		t.Fatalf("seed consolidation state: %v", err)
	}
	runConsolidationPass(t, svc, db, "task-retry")

	if len(sizes) == 0 || sizes[0] != rowCount {
		t.Fatalf("first call carried %v rows, want the whole batch of %d", sizes, rowCount)
	}
	for _, size := range sizes[1:] {
		if size >= rowCount {
			t.Fatalf("the retry never split the batch: call sizes = %v", sizes)
		}
	}
	for _, update := range docEngine.updates {
		if _, failed := update.value["consolidation_failed_at"]; failed {
			t.Fatalf("a row was marked failed although the halves could merge: %+v", update)
		}
	}
	stamped := make(map[string]struct{}, rowCount)
	for _, update := range docEngine.updates {
		ids, _ := update.condition["id"].([]string)
		if _, ok := update.value["consolidated_at"]; !ok {
			continue
		}
		for _, id := range ids {
			stamped[id] = struct{}{}
		}
	}
	for id := 1; id <= rowCount; id++ {
		if _, ok := stamped[fmt.Sprintf("mem-1_%d", id)]; !ok {
			t.Fatalf("row mem-1_%d was not stamped; stamped = %v", id, stamped)
		}
	}
}

// TestConsolidationObservationInheritsTheScopeContext pins the write half of the
// observation scope: an observation built from scoped rows carries the scope, so
// its "the app" stays readable when it is recalled on its own.
func TestConsolidationObservationInheritsTheScopeContext(t *testing.T) {
	now := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	pinMemoryNow(t, now)
	db := setupConsolidationTestDB(t)

	docEngine := &consolidationDocEngine{
		rows: []map[string]interface{}{
			{
				"id": "mem-1_11", "message_id": int64(11), "message_type": "memory_facts",
				"fact_type": "world", "content": "The app ships on Fridays.",
				"valid_at": "2026-11-01 00:00:00",
				"meta": encodeMemoryRowMeta(memoryRowMeta{
					FactType: "world", Context: "Alice's budget tracker",
				}),
			},
		},
	}
	svc := NewMemoryMessageService(NewMemoryService(db, docEngine))
	svc.saveMessages = func(_ context.Context, _ *CreateMemoryResponse, messages []map[string]any) error {
		docEngine.inserted = append(docEngine.inserted, messages...)
		return nil
	}
	svc.consolidationChat = func(context.Context, *CreateMemoryResponse, string, string) (string, error) {
		return `{"actions":[{"action":"create","key":"app-release-day","text":"The app ships on Fridays.","source_message_ids":[11]}]}`, nil
	}
	if err := dao.NewMemoryConsolidationDAO().Request(t.Context(), db, "mem-1", now); err != nil {
		t.Fatalf("seed consolidation state: %v", err)
	}
	runConsolidationPass(t, svc, db, "task-scope-create")

	if len(docEngine.inserted) != 1 {
		t.Fatalf("wrote %d observation(s), want 1", len(docEngine.inserted))
	}
	meta := decodeMemoryRowMeta(docEngine.inserted[0]["meta"])
	if meta.Context != "Alice's budget tracker" {
		t.Fatalf("observation context = %q, want the batch's scope", meta.Context)
	}
}

// TestConsolidationMergeKeepsTheObservationScope pins the rewrite half: a merge
// re-encodes the observation's whole meta row, so the scope stored with it has
// to survive the write instead of being dropped on every restatement.
func TestConsolidationMergeKeepsTheObservationScope(t *testing.T) {
	now := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	pinMemoryNow(t, now)
	db := setupConsolidationTestDB(t)

	targetMeta := observationMeta("app-release-day", "world:statement", []int64{9}, nil)
	targetMeta.Context = "Alice's budget tracker"
	docEngine := &consolidationDocEngine{
		rows: []map[string]interface{}{
			{
				"id": "mem-1_11", "message_id": int64(11), "message_type": "memory_facts",
				"fact_type": "world", "content": "The app ships on Fridays.",
				"valid_at": "2026-11-02 00:00:00",
			},
		},
		observations: []map[string]interface{}{
			{
				"id": "mem-1_90", "message_id": int64(90), "message_type": memoryObservationType,
				"content": "The app ships on Fridays.", "valid_at": "2026-11-01 00:00:00",
				"meta": encodeMemoryRowMeta(targetMeta),
			},
		},
	}
	svc := NewMemoryMessageService(NewMemoryService(db, docEngine))
	svc.saveMessages = func(context.Context, *CreateMemoryResponse, []map[string]any) error { return nil }
	svc.consolidationChat = func(context.Context, *CreateMemoryResponse, string, string) (string, error) {
		return `{"actions":[{"action":"merge","target_observation_id":"mem-1_90","source_message_ids":[11]}]}`, nil
	}
	if err := dao.NewMemoryConsolidationDAO().Request(t.Context(), db, "mem-1", now); err != nil {
		t.Fatalf("seed consolidation state: %v", err)
	}
	runConsolidationPass(t, svc, db, "task-scope-merge")

	var rewritten bool
	for _, update := range docEngine.updates {
		if update.condition["id"] != "mem-1_90" {
			continue
		}
		rewritten = true
		meta := decodeMemoryRowMeta(update.value["meta"])
		if meta.Context != "Alice's budget tracker" {
			t.Fatalf("rewritten observation context = %q, want the stored scope", meta.Context)
		}
	}
	if !rewritten {
		t.Fatalf("the observation was not rewritten: %+v", docEngine.updates)
	}
}

// TestRequestConsolidationQueuesOneTask pins the debounce: the first request
// queues a task, the second sees it and queues nothing.
func TestRequestConsolidationQueuesOneTask(t *testing.T) {
	now := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	pinMemoryNow(t, now)
	db := setupConsolidationTestDB(t)

	svc := NewMemoryMessageService(NewMemoryService(db, &consolidationDocEngine{}))
	mem := formatRetDataFromMemory(&entity.Memory{ID: "mem-1", TenantID: "tenant-1"})
	svc.requestMemoryConsolidation(t.Context(), mem)
	svc.requestMemoryConsolidation(t.Context(), mem)

	var tasks []entity.MemoryTask
	if err := db.Where("memory_id = ? AND kind = ?", "mem-1", entity.MemoryTaskKindConsolidate).Find(&tasks).Error; err != nil {
		t.Fatalf("load memory tasks: %v", err)
	}
	if len(tasks) != 1 {
		t.Fatalf("queued %d consolidation tasks, want 1", len(tasks))
	}
	state, err := dao.NewMemoryConsolidationDAO().Get(t.Context(), db, "mem-1")
	if err != nil || state == nil || state.Status != entity.MemoryConsolidationPending {
		t.Fatalf("state after request = %+v, %v", state, err)
	}
}

// TestReconcileMemoryConsolidationsQueuesStaleState pins the recovery loop: a
// state that has been pending with no active task gets one, and a state that
// already has an active task is left alone.
func TestReconcileMemoryConsolidationsQueuesStaleState(t *testing.T) {
	now := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	pinMemoryNow(t, now)
	db := setupConsolidationTestDB(t)
	if err := db.Create(&entity.Memory{
		ID: "mem-2", Name: "memory-2", UserID: "user-1", TenantID: "tenant-1",
		StorageType: "table", EmbdID: "embd", LLMID: "llm", Permissions: "me",
		ForgettingPolicy: "FIFO",
	}).Error; err != nil {
		t.Fatalf("seed second memory: %v", err)
	}
	stateDAO := dao.NewMemoryConsolidationDAO()
	old := now.Add(-time.Hour)
	for _, memoryID := range []string{"mem-1", "mem-2"} {
		if err := stateDAO.Request(t.Context(), db, memoryID, old); err != nil {
			t.Fatalf("seed state %s: %v", memoryID, err)
		}
		if err := db.Model(&entity.MemoryConsolidation{}).Where("memory_id = ?", memoryID).
			Updates(map[string]interface{}{"update_time": old.UnixMilli()}).Error; err != nil {
			t.Fatalf("backdate state %s: %v", memoryID, err)
		}
	}
	// mem-2 already has an active task, so it must not get a second one.
	if err := db.Create(&entity.MemoryTask{
		TaskID: "task-active", MemoryID: "mem-2", Kind: entity.MemoryTaskKindConsolidate,
		State: entity.MemoryTaskStatePending, Input: entity.JSONMap{"memory_id": "mem-2"},
	}).Error; err != nil {
		t.Fatalf("seed active task: %v", err)
	}

	svc := NewMemoryMessageService(NewMemoryService(db, &consolidationDocEngine{rows: consolidationTestRows(1)}))
	if err := svc.ReconcileMemoryConsolidations(t.Context(), 10); err != nil {
		t.Fatalf("ReconcileMemoryConsolidations: %v", err)
	}
	var tasks []entity.MemoryTask
	if err := db.Where("kind = ?", entity.MemoryTaskKindConsolidate).Find(&tasks).Error; err != nil {
		t.Fatalf("load tasks: %v", err)
	}
	queued := map[string]int{}
	for _, task := range tasks {
		queued[task.MemoryID]++
	}
	if queued["mem-1"] != 1 {
		t.Fatalf("mem-1 queued %d tasks, want 1", queued["mem-1"])
	}
	if queued["mem-2"] != 1 {
		t.Fatalf("mem-2 has %d tasks, want the one it already had", queued["mem-2"])
	}
}

// ---- entity resolution -----------------------------------------------------

func TestEntityKeyNormalizedStripsSeparatorPunctuation(t *testing.T) {
	tests := map[string]string{
		"Acme, Inc.":  "acme inc",
		"ACME Inc":    "acme inc",
		"O'Reilly":    "oreilly",
		"  DeepMind ": "deepmind",
		"ＡＩ":          "ai",
		"Ａｃｍｅ，Ｉｎｃ．":   "acme inc",
		"北京　第一医院":     "北京 第一医院",
		"Ｏ＇Ｒｅｉｌｌｙ":    "oreilly",
		"":            "",
	}
	for in, want := range tests {
		if got := entityKeyNormalized(in); got != want {
			t.Fatalf("entityKeyNormalized(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestJaroWinklerSeparatesSpellingsFromDifferentNames(t *testing.T) {
	same := jaroWinkler(entityKeyNormalized("Acme Inc"), entityKeyNormalized("ACME, Inc."))
	if same != 1 {
		t.Fatalf("the same name scored %.2f, want 1", same)
	}
	near := jaroWinkler(entityKeyNormalized("acme inc"), entityKeyNormalized("acme incorporated"))
	other := jaroWinkler(entityKeyNormalized("acme"), entityKeyNormalized("globex"))
	if near <= other {
		t.Fatalf("near spelling scored %.2f, unrelated %.2f", near, other)
	}
	if other >= memoryEntityAutoMergeScore {
		t.Fatalf("unrelated names must not clear the merge threshold: %.2f", other)
	}
}

func TestMemoryEntityResolverMatchesExistingSpellings(t *testing.T) {
	resolver := &memoryEntityResolver{
		resolved: map[string]string{},
		aliases:  map[string][]string{},
		candidates: []memoryEntityCandidate{
			{Key: entityKey("Acme Inc."), Name: "Acme Inc.", normalized: []string{"acme inc"}},
			{Key: entityKey("Globex"), Name: "Globex", normalized: []string{"globex"}},
		},
	}
	same, _ := resolver.resolve(entityKey("ACME, Inc"))
	if same != entityKey("Acme Inc.") {
		t.Fatalf("resolve(ACME, Inc) = %q, want the existing Acme row", same)
	}
	unrelated, _ := resolver.resolve(entityKey("Initech"))
	if unrelated != entityKey("Initech") {
		t.Fatalf("resolve(Initech) = %q, want its own key", unrelated)
	}
}

// TestMemoryEntitiesFromItemsGroupsByResolvedKey pins the fold: two spellings that
// resolve to one entity become one row with one alias set.
func TestMemoryEntitiesFromItemsGroupsByResolvedKey(t *testing.T) {
	resolver := &memoryEntityResolver{
		resolved:   map[string]string{},
		aliases:    map[string][]string{},
		candidates: []memoryEntityCandidate{{Key: entityKey("Acme Inc."), normalized: []string{"acme inc"}}},
	}
	items := []extractedMemory{
		{MessageID: 11, ValidAt: "2026-11-01 00:00:00", Meta: memoryRowMeta{Entities: []string{"Acme Inc."}}},
		{MessageID: 12, ValidAt: "2026-11-02 00:00:00", Meta: memoryRowMeta{Entities: []string{"ACME, Inc"}}},
	}
	for _, item := range items {
		for _, name := range item.Meta.Entities {
			key := resolver.key(name)
			resolver.resolved[entityKey(name)] = key
			if key != entityKey(name) {
				resolver.aliases[key] = appendUnique(resolver.aliases[key], name)
			}
		}
	}
	aggregates := memoryEntitiesFromItems(items, resolver)
	if len(aggregates) != 1 {
		t.Fatalf("aggregates = %+v, want one row", aggregates)
	}
	if len(aggregates[0].MessageIDs) != 2 {
		t.Fatalf("mentions = %v, want both rows", aggregates[0].MessageIDs)
	}
	if len(aggregates[0].Aliases) != 1 || aggregates[0].Aliases[0] != "ACME, Inc" {
		t.Fatalf("aliases = %v, want the differing spelling", aggregates[0].Aliases)
	}
}

// TestMemoryRowFailedReadsOnlyTheColumn pins the single source of the failure
// mark. The pass writes one column, so a row is skipped only when that column
// says so; a legacy meta copy no longer counts and cannot resurrect a cleared row.
func TestMemoryRowFailedReadsOnlyTheColumn(t *testing.T) {
	cases := []struct {
		name  string
		chunk map[string]interface{}
		want  bool
	}{
		{name: "column stamp", chunk: map[string]interface{}{"consolidation_failed_at": "2026-11-28 10:00:00"}, want: true},
		{name: "column empty", chunk: map[string]interface{}{"consolidation_failed_at": ""}, want: false},
		{name: "column null", chunk: map[string]interface{}{"consolidation_failed_at": nil}, want: false},
		{name: "column missing", chunk: map[string]interface{}{}, want: false},
		{
			name:  "legacy meta only",
			chunk: map[string]interface{}{"meta": `{"consolidation_failed_at":"2026-11-28 10:00:00"}`},
			want:  false,
		},
	}
	for _, tc := range cases {
		if got := memoryRowFailed(tc.chunk); got != tc.want {
			t.Fatalf("%s: memoryRowFailed = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// TestExtractJSONObjectIgnoresReasoning pins the parser against thinking models:
// the reasoning block can contain braces, so the payload has to be located after
// the block is removed. An unterminated block yields no payload at all rather
// than a spliced prefix.
func TestExtractJSONObjectIgnoresReasoning(t *testing.T) {
	// The tags are assembled from parts so the test source stays readable without
	// embedding a literal block.
	open := "<" + "think>"
	closeTag := "<" + "/" + "think>"
	cases := []struct {
		name  string
		reply string
		want  string
	}{
		{
			name:  "reasoning with braces",
			reply: open + "thinking about {\"actions\": []} first" + closeTag + `{"actions": [{"action": "skip"}]}`,
			want:  `{"actions": [{"action": "skip"}]}`,
		},
		{
			name:  "no reasoning",
			reply: `{"actions": [{"action": "skip"}]}`,
			want:  `{"actions": [{"action": "skip"}]}`,
		},
		{
			name:  "unterminated reasoning",
			reply: open + `thinking about {"actions":`,
			want:  "",
		},
		{
			name:  "two blocks",
			reply: open + "a {" + closeTag + `{"actions": []}` + open + "b {" + closeTag,
			want:  `{"actions": []}`,
		},
	}
	for _, tc := range cases {
		if got := extractJSONObject(tc.reply); got != tc.want {
			t.Fatalf("%s: extractJSONObject = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestEffectiveMemoryConsolidationAndGraphConfig(t *testing.T) {
	svc := NewMemoryService(nil, nil,
		WithMemoryConfig(config.MemoryConfig{
			Consolidation: config.MemoryConsolidationConfig{BatchSize: 5, ObservationScan: 8},
			Graph:         config.MemoryGraphConfig{WriteLinks: true, EntityMentionLimit: 4},
		}),
	)
	if got, want := svc.effectiveConsolidationConfig(), (config.MemoryConsolidationConfig{
		BatchSize: 5, MergeBatchSize: 5, ObservationScan: 8, ObservationLimit: 8,
	}); got != want {
		t.Fatalf("effective consolidation = %+v, want %+v", got, want)
	}
	if got, want := svc.effectiveGraphConfig(), (config.MemoryGraphConfig{
		WriteLinks: true, EntityCandidateScan: 200, EntityMentionLimit: 4,
	}); got != want {
		t.Fatalf("effective graph = %+v, want %+v", got, want)
	}
}

func TestConsolidationReadsRespectConfiguredLimits(t *testing.T) {
	mem := &CreateMemoryResponse{Memory: entity.Memory{ID: "mem-1", TenantID: "tenant-1"}}
	var batchQueries, observationQueries int
	var backend = &armsRecordingEngine{
		answer: func(req *enginetypes.SearchRequest) ([]map[string]interface{}, error) {
			if types, _ := req.Filter["message_type"].([]string); len(types) == 1 && types[0] == memoryObservationType {
				observationQueries++
				if req.Limit != 5 {
					t.Fatalf("observation scan = %d, want 5", req.Limit)
				}
				meta := encodeMemoryRowMeta(memoryRowMeta{MergeGroup: "world"})
				return []map[string]interface{}{
					{"id": "a", "content": "one", "meta": meta},
					{"id": "b", "content": "two", "meta": meta},
				}, nil
			}
			batchQueries++
			if req.Limit != 7 {
				t.Fatalf("source limit = %d, want 7", req.Limit)
			}
			return consolidationTestRows(1), nil
		},
	}
	cfg := config.MemoryConsolidationConfig{BatchSize: 7, MergeBatchSize: 2, ObservationScan: 5, ObservationLimit: 1}
	svc := NewMemoryService(nil, backend, WithMemoryConfig(config.MemoryConfig{Consolidation: cfg}))
	if rows, err := svc.loadUnconsolidatedRows(t.Context(), mem); err != nil || len(rows) != 1 {
		t.Fatalf("unconsolidated rows = %v, %v", rows, err)
	}
	if more, err := svc.hasUnconsolidatedRows(t.Context(), mem); err != nil || !more {
		t.Fatalf("has unconsolidated rows = %v, %v", more, err)
	}
	if rows, err := svc.loadObservations(t.Context(), mem, "world"); err != nil || len(rows) != 1 {
		t.Fatalf("observations = %v, %v, want one", rows, err)
	}
	if batchQueries != 2 || observationQueries != 1 {
		t.Fatalf("query counts = %d source, %d observation", batchQueries, observationQueries)
	}
}

func TestMemoryInt64ParamPreservesStoredIDs(t *testing.T) {
	const id int64 = 9007199254740995
	for _, input := range []any{id, json.Number("9007199254740995"), " 9007199254740995 "} {
		if got := memoryInt64Param(input); got != id {
			t.Errorf("message ID from %T(%v) = %d, want %d", input, input, got, id)
		}
	}
	for _, input := range []any{"not an id", "9223372036854775808", json.Number("9223372036854775808")} {
		if got := memoryInt64Param(input); got != 0 {
			t.Errorf("invalid message ID from %T(%v) = %d, want zero", input, input, got)
		}
	}
}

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

// memory_consolidation_test.go — the observation induction layer: prompt and
// reply parsing, the per-memory state row, and one full worker pass over a fake
// message store.

package service

import (
	"context"
	"strings"
	"testing"
	"time"

	"ragflow/internal/dao"
	enginetypes "ragflow/internal/engine/types"
	"ragflow/internal/entity"
	"ragflow/internal/ingestion/testutil"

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

func TestBuildConsolidationPromptCarriesRowsAndObservations(t *testing.T) {
	custom := "Track only work decisions."
	mem := &CreateMemoryResponse{Memory: entity.Memory{ID: "mem-1", Description: &custom}}
	rows := []consolidationSourceRow{
		{MessageID: 11, MessageType: "memory_facts", Pathway: memoryPathwayFact, Content: "Alice  works\nat Acme", ValidAt: "2026-01-01 00:00:00"},
	}
	observations := []consolidationObservation{
		{Key: "alice-employer", Text: "Alice works at Initech.", ProofCount: 2},
	}
	system, user := buildConsolidationPrompt(mem, rows, observations)
	if !strings.Contains(system, "Return JSON only") {
		t.Fatalf("system prompt lost the JSON contract:\n%s", system)
	}
	for _, want := range []string{
		"Track only work decisions.",
		"key: alice-employer | proof_count: 2",
		"id: 11 | type: fact",
		"Alice works at Acme",
	} {
		if !strings.Contains(user, want) {
			t.Fatalf("user prompt missing %q:\n%s", want, user)
		}
	}
	if strings.Contains(user, "Alice  works\nat Acme") {
		t.Fatal("row text must be collapsed to one line")
	}
}

func TestParseConsolidationResponseResolvesAgainstShownInput(t *testing.T) {
	rows := []consolidationSourceRow{
		{ID: "mem-1_11", MessageID: 11},
		{ID: "mem-1_12", MessageID: 12},
	}
	observations := []consolidationObservation{
		{ID: "mem-1_90", Key: "alice-employer", Text: "Alice works at Initech.", ProofCount: 2},
	}
	reply := "```json\n" + `{"observations":[
		{"key":"Alice Employer","text":"Alice works at Acme.","scopes":["career"],"source_ids":[11,999]},
		{"key":"team-size","text":"The team has five members.","source_ids":["12"]},
		{"key":"empty","text":"   ","source_ids":[12]}
	],"dropped":[]}` + "\n```"
	plans, err := parseConsolidationResponse(reply, rows, observations)
	if err != nil {
		t.Fatalf("parseConsolidationResponse: %v", err)
	}
	if len(plans) != 2 {
		t.Fatalf("plans = %d, want 2", len(plans))
	}
	first := plans[0]
	if first.Key != "alice-employer" || len(first.SourceMessageIDs) != 1 || first.SourceMessageIDs[0] != 11 {
		t.Fatalf("first plan = %+v", first)
	}
	if first.Existing == nil || first.Existing.ID != "mem-1_90" {
		t.Fatalf("first plan did not resolve the existing observation: %+v", first.Existing)
	}
	if second := plans[1]; second.Existing != nil || second.SourceMessageIDs[0] != 12 {
		t.Fatalf("second plan = %+v", second)
	}
}

func TestParseConsolidationResponseRejectsNoise(t *testing.T) {
	rows := []consolidationSourceRow{{ID: "mem-1_11", MessageID: 11}}
	if _, err := parseConsolidationResponse("no json here", rows, nil); err == nil {
		t.Fatal("expected an error for a reply without JSON")
	}
	plans, err := parseConsolidationResponse(`{"observations":[{"key":"x","text":"t","source_ids":[42]}]}`, rows, nil)
	if err != nil {
		t.Fatalf("parseConsolidationResponse: %v", err)
	}
	if len(plans) != 0 {
		t.Fatalf("a hallucinated row id must not produce a plan: %+v", plans)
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
	acquired, err := stateDAO.MarkRunning(t.Context(), db, "mem-1", "task-a", now)
	if err != nil || !acquired {
		t.Fatalf("MarkRunning = %v, %v", acquired, err)
	}
	if acquired, err = stateDAO.MarkRunning(t.Context(), db, "mem-1", "task-b", now); err != nil || acquired {
		t.Fatalf("second MarkRunning = %v, %v (must be exclusive)", acquired, err)
	}
	if err := stateDAO.MarkConsolidated(t.Context(), db, "mem-1", now); err != nil {
		t.Fatalf("MarkConsolidated: %v", err)
	}
	state, err = stateDAO.Get(t.Context(), db, "mem-1")
	if err != nil || state == nil || state.Status != entity.MemoryConsolidationIdle {
		t.Fatalf("state after consolidation = %+v, %v", state, err)
	}
	if state.ConsolidatedAt == nil || !state.ConsolidatedAt.Equal(now) {
		t.Fatalf("consolidated_at = %v, want %v", state.ConsolidatedAt, now)
	}
	if err := stateDAO.MarkFailed(t.Context(), db, "mem-1", "boom", now); err != nil {
		t.Fatalf("MarkFailed: %v", err)
	}
	state, err = stateDAO.Get(t.Context(), db, "mem-1")
	if err != nil || state.Status != entity.MemoryConsolidationFailed || state.LastError != "boom" {
		t.Fatalf("state after failure = %+v, %v", state, err)
	}
}

// TestMarkRunningTakesOverStalePass pins crash recovery: a running state whose
// owning task lost its lease is taken over instead of blocking forever.
func TestMarkRunningTakesOverStalePass(t *testing.T) {
	now := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	pinMemoryNow(t, now)
	db := testutil.SetupTestDB(t, &entity.MemoryConsolidation{}, &entity.MemoryTask{})
	stateDAO := dao.NewMemoryConsolidationDAO()
	if err := stateDAO.Request(t.Context(), db, "mem-1", now); err != nil {
		t.Fatalf("Request: %v", err)
	}
	expired := now.Add(-time.Minute)
	if err := db.Create(&entity.MemoryTask{
		TaskID: "task-dead", MemoryID: "mem-1", Kind: entity.MemoryTaskKindConsolidate,
		State: entity.MemoryTaskStatePending, LeaseOwner: "dead-worker", LeaseExpiresAt: &expired,
		Input: entity.JSONMap{"memory_id": "mem-1"},
	}).Error; err != nil {
		t.Fatalf("seed dead task: %v", err)
	}
	if acquired, err := stateDAO.MarkRunning(t.Context(), db, "mem-1", "task-dead", now); err != nil || !acquired {
		t.Fatalf("first MarkRunning = %v, %v", acquired, err)
	}
	if acquired, err := stateDAO.MarkRunning(t.Context(), db, "mem-1", "task-new", now); err != nil || !acquired {
		t.Fatalf("takeover MarkRunning = %v, %v", acquired, err)
	}
	state, err := stateDAO.Get(t.Context(), db, "mem-1")
	if err != nil || state == nil {
		t.Fatalf("state = %+v, %v", state, err)
	}
	if state.OwnerTaskID != "task-new" || state.AttemptCount != 2 {
		t.Fatalf("state after takeover = %+v", state)
	}
}

// consolidationDocEngine records the consolidation writes and serves staged
// search results for the two reads a pass makes. The observation read honours
// the bucket filter, so a pass only ever sees observations of its own bucket.
type consolidationDocEngine struct {
	fakeChatDocEngine
	rows         []map[string]interface{}
	observations []map[string]interface{}
	inserted     []map[string]interface{}
	updates      []consolidationUpdate
	// observationBuckets records the bucket filter every observation read asked
	// for.
	observationBuckets []string
	// keepRowsAfterStamp models rows that arrive while the pass is running, so
	// the follow-up batch path can be exercised.
	keepRowsAfterStamp bool
}

type consolidationUpdate struct {
	condition map[string]interface{}
	value     map[string]interface{}
}

func (e *consolidationDocEngine) CreateChunkStore(context.Context, string, string, int, string, string) error {
	return nil
}

func (e *consolidationDocEngine) InsertChunks(_ context.Context, chunks []map[string]interface{}, _ string, _ string, _ string) ([]string, error) {
	for _, chunk := range chunks {
		e.inserted = append(e.inserted, chunk)
	}
	return nil, nil
}

func (e *consolidationDocEngine) UpdateChunks(_ context.Context, condition map[string]interface{}, newValue map[string]interface{}, _ string, _ string) error {
	e.updates = append(e.updates, consolidationUpdate{condition: condition, value: newValue})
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
	types, _ := req.Filter["message_type"].([]string)
	for _, name := range types {
		if name == memoryObservationType {
			buckets, _ := req.Filter["bucket"].([]string)
			e.observationBuckets = append(e.observationBuckets, buckets...)
			matched := make([]map[string]interface{}, 0, len(e.observations))
			for _, observation := range e.observations {
				bucket, _ := observation["bucket"].(string)
				for _, want := range buckets {
					if bucket == want {
						matched = append(matched, observation)
						break
					}
				}
			}
			return &enginetypes.SearchResult{Chunks: matched, Total: int64(len(matched))}, nil
		}
	}
	return &enginetypes.SearchResult{Chunks: e.rows, Total: int64(len(e.rows))}, nil
}

func setupConsolidationTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db := testutil.SetupTestDB(t,
		&entity.Memory{}, &entity.User{}, &entity.MemoryTask{},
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

// TestMemoryRowMetaRoundTrips pins the generic row state: an observation's key,
// scopes and evidence survive the JSON round trip, and anything unusable reads as
// "no state" instead of failing the row.
func TestMemoryRowMetaRoundTrips(t *testing.T) {
	meta := newObservationMeta("alice-employer", []string{"career", "hr"}, []int64{9, 10})
	decoded := decodeMemoryRowMeta(encodeMemoryRowMeta(meta))
	if decoded.ObservationKey != meta.ObservationKey ||
		strings.Join(decoded.ObservationScopes, ",") != "career,hr" ||
		len(decoded.SourceMessageIDs) != 2 || decoded.SourceMessageIDs[1] != 10 {
		t.Fatalf("meta round trip = %+v, want %+v", decoded, meta)
	}
	for _, raw := range []any{nil, "", "   ", "not json", float64(42), []byte("")} {
		if got := decodeMemoryRowMeta(raw); got.ObservationKey != "" || got.SourceMessageIDs != nil {
			t.Fatalf("decodeMemoryRowMeta(%#v) = %+v, want no state", raw, got)
		}
	}
}

// TestExtractionRowUsesTheGenericColumns pins the storage contract: a memory row
// carries the scheme-neutral bucket column, so no memory pipeline — current or
// future — needs a column of its own.
func TestExtractionRowUsesTheGenericColumns(t *testing.T) {
	row := buildExtractedMessage(7, "mem-1", MemoryMessage{UserID: "user-1", AgentID: "agent-1", SessionID: "session-1"},
		extractedMemory{MessageID: 11, MessageType: "memory_facts", Pathway: memoryPathwayExperience, Content: "Ran it"})
	if row["bucket"] != memoryPathwayExperience {
		t.Fatalf("row bucket = %v, want %q", row["bucket"], memoryPathwayExperience)
	}
	for _, retired := range []string{
		"pathway", "observation_id", "observation_key", "observation_scopes", "proof_count", "source_ids",
	} {
		if _, ok := row[retired]; ok {
			t.Fatalf("extraction row must not carry the per-feature column %q: %+v", retired, row)
		}
	}
}

// TestConsolidationPassWritesObservationsAndStampsRows is one full worker pass:
// claim the durable task, merge two rows into one observation, drop the other as
// chatter, stamp every source row, and complete both the state row and the task.
func TestConsolidationPassWritesObservationsAndStampsRows(t *testing.T) {
	now := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	pinMemoryNow(t, now)
	db := setupConsolidationTestDB(t)

	docEngine := &consolidationDocEngine{
		rows: []map[string]interface{}{
			{
				"id": "mem-1_11", "message_id": int64(11), "message_type": "memory_facts",
				"content": "Alice works at Acme.", "valid_at": "2026-11-01 00:00:00",
				"meta": encodeMemoryRowMeta(memoryRowMeta{
					FactType: "world", FactKind: "event", OccurredEnd: "2026-11-01",
					Entities: []string{"Alice", "Acme"},
				}),
			},
			{"id": "mem-1_12", "message_id": int64(12), "message_type": "memory_notes", "content": "Thanks!", "valid_at": "2026-11-02 00:00:00"},
		},
	}
	svc := NewMemoryMessageService(NewMemoryService(db, docEngine))
	svc.saveMessages = func(_ context.Context, _ *CreateMemoryResponse, messages []map[string]any) error {
		docEngine.inserted = append(docEngine.inserted, messages...)
		return nil
	}
	svc.consolidationChat = func(context.Context, *CreateMemoryResponse, string, string) (string, error) {
		return `{"observations":[{"key":"alice-employer","text":"Alice works at Acme.","scopes":["career"],"source_ids":[11]}],"dropped":[12]}`, nil
	}

	if err := dao.NewMemoryConsolidationDAO().Request(t.Context(), db, "mem-1", now); err != nil {
		t.Fatalf("seed consolidation state: %v", err)
	}
	taskID := "consolidation-task"
	if err := db.Create(&entity.Task{ID: taskID, DocID: "mem-1", TaskType: "memory"}).Error; err != nil {
		t.Fatalf("seed task: %v", err)
	}
	if err := db.Create(&entity.MemoryTask{
		TaskID: taskID, MemoryID: "mem-1", Kind: entity.MemoryTaskKindConsolidate,
		State: entity.MemoryTaskStatePending, Input: entity.JSONMap{"memory_id": "mem-1"},
	}).Error; err != nil {
		t.Fatalf("seed memory task: %v", err)
	}

	disposition, err := svc.HandleSaveToMemoryTask(t.Context(), taskID, "worker-1")
	if err != nil {
		t.Fatalf("HandleSaveToMemoryTask: %v", err)
	}
	if disposition != MemoryTaskAcknowledge {
		t.Fatalf("disposition = %v, want acknowledge", disposition)
	}

	if len(docEngine.inserted) != 1 {
		t.Fatalf("inserted %d observations, want 1: %+v", len(docEngine.inserted), docEngine.inserted)
	}
	observation := docEngine.inserted[0]
	if observation["message_type"] != memoryObservationType {
		t.Fatalf("inserted observation = %+v", observation)
	}
	if observation["bucket"] != memoryPathwayFact {
		t.Fatalf("inserted observation bucket = %v, want %q", observation["bucket"], memoryPathwayFact)
	}
	if len(docEngine.observationBuckets) != 1 || docEngine.observationBuckets[0] != memoryPathwayFact {
		t.Fatalf("observation read asked for buckets %v, want [%s]",
			docEngine.observationBuckets, memoryPathwayFact)
	}
	meta := decodeMemoryRowMeta(observation["meta"])
	if meta.ObservationKey != "alice-employer" || strings.Join(meta.ObservationScopes, ",") != "career" {
		t.Fatalf("observation meta = %+v", meta)
	}
	if len(meta.SourceMessageIDs) != 1 || meta.SourceMessageIDs[0] != 11 {
		t.Fatalf("observation evidence = %v, want [11]", meta.SourceMessageIDs)
	}
	if observation["consolidated_at"] != now.Format(memoryTimeLayout) {
		t.Fatalf("observation consolidated_at = %v", observation["consolidated_at"])
	}
	observationID, _ := observation["id"].(string)

	var assigned, dropped bool
	for _, update := range docEngine.updates {
		ids, _ := update.condition["id"].([]string)
		if len(ids) == 1 && ids[0] == "mem-1_11" {
			assigned = true
			stamped := decodeMemoryRowMeta(update.value["meta"])
			if got := stamped.ObservationID; got != observationID {
				t.Fatalf("source row stamped with %q, want %q", got, observationID)
			}
			// The stamp adds the observation id; the fact's own detail must
			// survive, because no other column carries it.
			if stamped.FactType != "world" || stamped.FactKind != "event" ||
				stamped.OccurredEnd != "2026-11-01" ||
				strings.Join(stamped.Entities, ",") != "Alice,Acme" {
				t.Fatalf("source row lost its fact detail: %+v", stamped)
			}
			if update.value["consolidated_at"] != now.Format(memoryTimeLayout) {
				t.Fatalf("source consolidated_at = %v", update.value["consolidated_at"])
			}
		}
		if len(ids) == 1 && ids[0] == "mem-1_12" {
			dropped = true
			if _, ok := update.value["meta"]; ok {
				t.Fatalf("dropped row must not be linked to an observation: %+v", update.value)
			}
		}
	}
	if !assigned || !dropped {
		t.Fatalf("row stamps missing (assigned=%v dropped=%v): %+v", assigned, dropped, docEngine.updates)
	}

	state, err := dao.NewMemoryConsolidationDAO().Get(t.Context(), db, "mem-1")
	if err != nil || state == nil || state.Status != entity.MemoryConsolidationIdle {
		t.Fatalf("state after pass = %+v, %v", state, err)
	}
	if state.ConsolidatedAt == nil || !state.ConsolidatedAt.Equal(now) {
		t.Fatalf("consolidated_at = %v, want %v", state.ConsolidatedAt, now)
	}
	var claimed entity.MemoryTask
	if err := db.Where("task_id = ?", taskID).Take(&claimed).Error; err != nil {
		t.Fatalf("load memory task: %v", err)
	}
	if claimed.State != entity.MemoryTaskStateCompleted {
		t.Fatalf("task state = %q, want completed", claimed.State)
	}
}

// TestConsolidationPassMergesIntoExistingObservation pins the update path: a
// returned key that matches a stored observation rewrites that row and grows its
// proof count instead of inserting a duplicate.
func TestConsolidationPassMergesIntoExistingObservation(t *testing.T) {
	now := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	pinMemoryNow(t, now)
	db := setupConsolidationTestDB(t)

	docEngine := &consolidationDocEngine{
		rows: []map[string]interface{}{
			{"id": "mem-1_11", "message_id": int64(11), "message_type": "memory_facts", "content": "Alice works at Acme.", "valid_at": "2026-11-01 00:00:00"},
		},
		observations: []map[string]interface{}{
			{
				"id": "mem-1_90", "bucket": memoryPathwayFact, "content": "Alice works at Initech.",
				"meta": encodeMemoryRowMeta(newObservationMeta("alice-employer", []string{"career"}, []int64{9, 10})),
			},
		},
	}
	svc := NewMemoryMessageService(NewMemoryService(db, docEngine))
	svc.saveMessages = func(_ context.Context, _ *CreateMemoryResponse, messages []map[string]any) error {
		docEngine.inserted = append(docEngine.inserted, messages...)
		return nil
	}
	svc.consolidationChat = func(context.Context, *CreateMemoryResponse, string, string) (string, error) {
		return `{"observations":[{"key":"alice-employer","text":"Alice works at Acme; previously at Initech.","source_ids":[11]}]}`, nil
	}
	if err := dao.NewMemoryConsolidationDAO().Request(t.Context(), db, "mem-1", now); err != nil {
		t.Fatalf("seed consolidation state: %v", err)
	}
	if err := db.Create(&entity.Task{ID: "task-merge", DocID: "mem-1", TaskType: "memory"}).Error; err != nil {
		t.Fatalf("seed task: %v", err)
	}
	if err := db.Create(&entity.MemoryTask{
		TaskID: "task-merge", MemoryID: "mem-1", Kind: entity.MemoryTaskKindConsolidate,
		State: entity.MemoryTaskStatePending, Input: entity.JSONMap{"memory_id": "mem-1"},
	}).Error; err != nil {
		t.Fatalf("seed memory task: %v", err)
	}

	if _, err := svc.HandleSaveToMemoryTask(t.Context(), "task-merge", "worker-1"); err != nil {
		t.Fatalf("HandleSaveToMemoryTask: %v", err)
	}
	if len(docEngine.inserted) != 0 {
		t.Fatalf("merge must not insert a new observation: %+v", docEngine.inserted)
	}
	var merged bool
	for _, update := range docEngine.updates {
		if update.condition["id"] != "mem-1_90" {
			continue
		}
		merged = true
		if update.value["content"] != "Alice works at Acme; previously at Initech." {
			t.Fatalf("merged content = %v", update.value["content"])
		}
		meta := decodeMemoryRowMeta(update.value["meta"])
		if len(meta.SourceMessageIDs) != 3 {
			t.Fatalf("merged evidence = %v, want [9 10 11]", meta.SourceMessageIDs)
		}
		if strings.Join(meta.ObservationScopes, ",") != "career" {
			t.Fatalf("merged scopes = %v, want the existing scopes to survive", meta.ObservationScopes)
		}
	}
	if !merged {
		t.Fatalf("existing observation was not updated: %+v", docEngine.updates)
	}
}

// TestConsolidationPassMergesOnePathwayOnly pins the split: a batch of
// experiences is shown only the experience observations, so an experience can
// never be merged into a world-fact observation that happens to share its key.
func TestConsolidationPassMergesOnePathwayOnly(t *testing.T) {
	now := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	pinMemoryNow(t, now)
	db := setupConsolidationTestDB(t)

	docEngine := &consolidationDocEngine{
		rows: []map[string]interface{}{
			{
				"id": "mem-1_21", "message_id": int64(21), "message_type": "memory_facts",
				"bucket": memoryPathwayExperience, "content": "Ran the migration; outcome: succeeded",
				"valid_at": "2026-11-03 00:00:00",
			},
		},
		observations: []map[string]interface{}{
			{
				"id": "mem-1_90", "bucket": memoryPathwayFact, "content": "The database runs schema v2.",
				"meta": encodeMemoryRowMeta(newObservationMeta("database-schema", nil, []int64{7, 8, 9})),
			},
			{
				"id": "mem-1_91", "bucket": memoryPathwayExperience, "content": "Ran the migration.",
				"meta": encodeMemoryRowMeta(newObservationMeta("database-schema", nil, []int64{5})),
			},
		},
	}
	svc := NewMemoryMessageService(NewMemoryService(db, docEngine))
	svc.saveMessages = func(_ context.Context, _ *CreateMemoryResponse, messages []map[string]any) error {
		docEngine.inserted = append(docEngine.inserted, messages...)
		return nil
	}
	svc.consolidationChat = func(context.Context, *CreateMemoryResponse, string, string) (string, error) {
		return `{"observations":[{"key":"database-schema","text":"Ran the migration; outcome: succeeded.","source_ids":[21]}]}`, nil
	}
	if err := dao.NewMemoryConsolidationDAO().Request(t.Context(), db, "mem-1", now); err != nil {
		t.Fatalf("seed consolidation state: %v", err)
	}
	if err := db.Create(&entity.Task{ID: "task-pathway", DocID: "mem-1", TaskType: "memory"}).Error; err != nil {
		t.Fatalf("seed task: %v", err)
	}
	if err := db.Create(&entity.MemoryTask{
		TaskID: "task-pathway", MemoryID: "mem-1", Kind: entity.MemoryTaskKindConsolidate,
		State: entity.MemoryTaskStatePending, Input: entity.JSONMap{"memory_id": "mem-1"},
	}).Error; err != nil {
		t.Fatalf("seed memory task: %v", err)
	}

	if _, err := svc.HandleSaveToMemoryTask(t.Context(), "task-pathway", "worker-1"); err != nil {
		t.Fatalf("HandleSaveToMemoryTask: %v", err)
	}
	if len(docEngine.inserted) != 0 {
		t.Fatalf("the experience must merge into the existing observation: %+v", docEngine.inserted)
	}
	if len(docEngine.observationBuckets) != 1 || docEngine.observationBuckets[0] != memoryPathwayExperience {
		t.Fatalf("observation read asked for buckets %v, want [%s]",
			docEngine.observationBuckets, memoryPathwayExperience)
	}
	var merged bool
	for _, update := range docEngine.updates {
		if update.condition["id"] == "mem-1_90" {
			t.Fatalf("the world-fact observation was rewritten: %+v", update)
		}
		if update.condition["id"] != "mem-1_91" {
			continue
		}
		merged = true
		if update.value["bucket"] != memoryPathwayExperience {
			t.Fatalf("merged bucket = %v", update.value["bucket"])
		}
		if got := decodeMemoryRowMeta(update.value["meta"]).SourceMessageIDs; len(got) != 2 {
			t.Fatalf("merged evidence = %v, want [5 21]", got)
		}
	}
	if !merged {
		t.Fatalf("the experience observation was not updated: %+v", docEngine.updates)
	}
}

// TestConsolidationPassQueuesNextBatchWhenRowsRemain pins the incremental
// path: a batch that leaves unconsolidated rows keeps the memory pending and
// queues the next pass instead of reporting it idle.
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
		return `{"observations":[{"key":"alice-employer","text":"Alice works at Acme.","source_ids":[11]}]}`, nil
	}
	if err := dao.NewMemoryConsolidationDAO().Request(t.Context(), db, "mem-1", now); err != nil {
		t.Fatalf("seed consolidation state: %v", err)
	}
	if err := db.Create(&entity.Task{ID: "task-batch", DocID: "mem-1", TaskType: "memory"}).Error; err != nil {
		t.Fatalf("seed task: %v", err)
	}
	if err := db.Create(&entity.MemoryTask{
		TaskID: "task-batch", MemoryID: "mem-1", Kind: entity.MemoryTaskKindConsolidate,
		State: entity.MemoryTaskStatePending, Input: entity.JSONMap{"memory_id": "mem-1"},
	}).Error; err != nil {
		t.Fatalf("seed memory task: %v", err)
	}

	if _, err := svc.HandleSaveToMemoryTask(t.Context(), "task-batch", "worker-1"); err != nil {
		t.Fatalf("HandleSaveToMemoryTask: %v", err)
	}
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
	if acquired, err := dao.NewMemoryConsolidationDAO().MarkRunning(t.Context(), db, "mem-1", "task-owner", now); err != nil || !acquired {
		t.Fatalf("pre-acquire state = %v, %v", acquired, err)
	}
	if err := db.Create(&entity.Task{ID: "task-second", DocID: "mem-1", TaskType: "memory"}).Error; err != nil {
		t.Fatalf("seed task: %v", err)
	}
	if err := db.Create(&entity.MemoryTask{
		TaskID: "task-second", MemoryID: "mem-1", Kind: entity.MemoryTaskKindConsolidate,
		State: entity.MemoryTaskStatePending, Input: entity.JSONMap{"memory_id": "mem-1"},
	}).Error; err != nil {
		t.Fatalf("seed memory task: %v", err)
	}

	if _, err := svc.HandleSaveToMemoryTask(t.Context(), "task-second", "worker-2"); err != nil {
		t.Fatalf("HandleSaveToMemoryTask: %v", err)
	}
	if len(docEngine.inserted) != 0 || len(docEngine.updates) != 0 {
		t.Fatalf("concurrent pass wrote data: %+v %+v", docEngine.inserted, docEngine.updates)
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

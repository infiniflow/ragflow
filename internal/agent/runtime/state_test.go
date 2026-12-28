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

package runtime

import (
	"encoding/json"
	"strconv"
	"testing"

	"ragflow/internal/entity"
)

// TestCanvasState_MarshalUnmarshalJSON pins the JSON wire shape
// introduced by the MarshalJSON hook (unblocking the eino
// interrupt path's "failed to marshal state: unknown type:
// runtime.CanvasState" error). Every field on CanvasState must
// round-trip without losing the map values, the CancelFlag bool,
// and the RunID / SessionID strings.
func TestCanvasState_MarshalUnmarshalJSON(t *testing.T) {
	t.Parallel()
	src := NewCanvasState("run-1", "session-1")
	src.Sys["query"] = "hello"
	src.Env["counter"] = 0.0
	src.CancelFlag.Store(true)
	src.Outputs["message_0"] = map[string]any{"content": "hi world"}
	src.Path = []string{"begin_0", "message_0"}

	raw, err := json.Marshal(src)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}

	var dst CanvasState
	if err := json.Unmarshal(raw, &dst); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}

	if got, _ := dst.Sys["query"].(string); got != "hello" {
		t.Errorf("Sys[query] = %q, want %q", got, "hello")
	}
	if !dst.CancelFlag.Load() {
		t.Error("CancelFlag not preserved")
	}
	if got, _ := dst.Outputs["message_0"]["content"].(string); got != "hi world" {
		t.Errorf("Outputs[message_0][content] = %q, want %q", got, "hi world")
	}
	if dst.RunID != "run-1" {
		t.Errorf("RunID = %q, want %q", dst.RunID, "run-1")
	}
	if dst.SessionID != "session-1" {
		t.Errorf("SessionID = %q, want %q", dst.SessionID, "session-1")
	}
	if len(dst.Path) != 2 || dst.Path[0] != "begin_0" || dst.Path[1] != "message_0" {
		t.Errorf("Path = %v, want [begin_0 message_0]", dst.Path)
	}
}

func TestCanvasState_RestoreKeepsExactLargeIntegerToolIDs(t *testing.T) {
	t.Parallel()

	// The Querit tool returns JSON numbers, including IDs larger than int64.
	// After an interrupt, downstream nodes must see the same numeric IDs.
	const largeID = json.Number("11099848653006015581")
	const negativeID = json.Number("-9007199254740993")
	src := NewCanvasState("run-1", "session-1")
	src.SetVar("search_0", "result", map[string]any{
		"records": []any{map[string]any{"id": largeID}, map[string]any{"id": negativeID}},
		"count":   2,
		"score":   0.25,
	})
	wire, err := json.Marshal(src)
	if err != nil {
		t.Fatal(err)
	}
	var dst CanvasState
	if err := json.Unmarshal(wire, &dst); err != nil {
		t.Fatal(err)
	}
	result, err := dst.GetVar("search_0@result")
	if err != nil {
		t.Fatal(err)
	}
	got := result.(map[string]any)
	records := got["records"].([]any)
	for i, want := range []json.Number{largeID, negativeID} {
		if id := records[i].(map[string]any)["id"]; id != want {
			t.Errorf("record %d ID = %v (%T), want %s (json.Number)", i, id, id, want)
		}
	}
	if got["count"] != float64(2) || got["score"] != float64(0.25) {
		t.Errorf("ordinary restored numbers changed type or value: count=%v (%T), score=%v (%T)",
			got["count"], got["count"], got["score"], got["score"])
	}
}

func TestCanvasState_RestoreNumberTypesAtSafeIntegerBoundary(t *testing.T) {
	t.Parallel()

	var state CanvasState
	// Raw JSON also covers old checkpoint payloads and both typed slice fields.
	const wire = `{"history":[{"values":[9007199254740991,-9007199254740991,9007199254740992,-9007199254740992]}],"memory":[{"values":[1.25,1e3]}]}`
	if err := json.Unmarshal([]byte(wire), &state); err != nil {
		t.Fatal(err)
	}
	checks := []struct {
		got  []any
		want []any
	}{
		{state.History[0]["values"].([]any), []any{float64(9007199254740991), float64(-9007199254740991), json.Number("9007199254740992"), json.Number("-9007199254740992")}},
		{state.Memory[0]["values"].([]any), []any{float64(1.25), float64(1000)}},
	}
	for _, check := range checks {
		for i, want := range check.want {
			if got := check.got[i]; got != want {
				t.Errorf("value %d = %v (%T), want %v (%T)", i, got, got, want, want)
			}
		}
	}
}

func TestCanvasState_RestoreRejectsInvalidPayloadWithoutChangingState(t *testing.T) {
	t.Parallel()

	// 1e400 is a syntactically valid JSON number whose magnitude exceeds
	// float64's range: since the out-of-range fix it is PRESERVED (as a
	// json.Number), not rejected — so the invalid-payload case here is the
	// trailing-data one, which a decoder refuses outright.
	for _, wire := range []string{`{"run_id":"new"} {}`} {
		state := NewCanvasState("old", "session")
		state.SetEnv("kept", "value")
		if err := state.UnmarshalJSON([]byte(wire)); err == nil {
			t.Fatalf("UnmarshalJSON accepted %s", wire)
		}
		if state.RunID != "old" || state.Env["kept"] != "value" {
			t.Fatalf("invalid checkpoint changed state: run=%q, env=%#v", state.RunID, state.Env)
		}
	}
	// The out-of-range exponent must not corrupt the restore either: it stays
	// a json.Number and the rest of the payload still lands.
	state := NewCanvasState("old", "session")
	if err := state.UnmarshalJSON([]byte(`{"run_id":"new","env":{"overflow":1e400}}`)); err != nil {
		t.Fatalf("UnmarshalJSON rejected an out-of-range exponent: %v", err)
	}
	if state.RunID != "new" {
		t.Fatalf("exponent restore = run=%q, env=%#v", state.RunID, state.Env)
	}
	if overflow, ok := state.Env["overflow"].(json.Number); !ok || overflow.String() != "1e400" {
		t.Fatalf("overflow = %#v (%T), want the preserved json.Number", state.Env["overflow"], state.Env["overflow"])
	}
}

func TestCanvasState_UnmarshalInitializesMutableState(t *testing.T) {
	t.Parallel()

	var state CanvasState
	if err := json.Unmarshal([]byte(`{"outputs":null,"sys":null,"env":null,"retrieval":null,"globals":null}`), &state); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}

	state.SetVar("message_0", "content", "hello")
	state.RecordOutput("message_0", "result", map[string]any{"ok": true})
	state.SetGlobal("flag", true)

	if got := state.Outputs["message_0"]["content"]; got != "hello" {
		t.Fatalf("SetVar after restore = %#v, want hello", got)
	}
	if got := state.Outputs["message_0"]["result"]; got == nil {
		t.Fatal("RecordOutput after restore did not persist")
	}
	if got, ok := state.GetGlobal("flag"); !ok || got != true {
		t.Fatalf("SetGlobal after restore = %#v, %v; want true, true", got, ok)
	}
}

func TestCanvasStateRestoreReplacesNamespaces(t *testing.T) {
	for _, raw := range []string{`{}`, `{"outputs":null,"sys":null,"env":null,"retrieval":null,"globals":null}`} {
		t.Run(raw, func(t *testing.T) {
			state := NewCanvasState("old-run", "old-session")
			state.SetVar("old", "value", true)
			state.Sys["old"] = true
			state.Env["old"] = true
			state.Retrieval["old"] = true
			state.SetGlobal("old", true)
			state.CancelFlag.Store(true)
			if err := json.Unmarshal([]byte(raw), state); err != nil {
				t.Fatal(err)
			}
			if state.Outputs == nil || len(state.Outputs) != 0 {
				t.Fatalf("outputs = %#v, want empty writable map", state.Outputs)
			}
			for name, namespace := range map[string]map[string]any{
				"sys": state.Sys, "env": state.Env, "retrieval": state.Retrieval, "globals": state.Globals,
			} {
				if namespace == nil || len(namespace) != 0 {
					t.Fatalf("%s = %#v, want empty writable map", name, namespace)
				}
			}
			if state.CancelFlag.Load() || state.RunID != "" || state.SessionID != "" {
				t.Fatal("restore retained prior cancellation or identity")
			}
		})
	}
}

func TestCanvasStateMergeAndReplaceNamespaces(t *testing.T) {
	state := NewCanvasState("run", "session")
	state.MergeNamespaces(
		map[string]any{"query": "hello"},
		map[string]any{"region": "test"},
		map[string]any{"item": 1},
	)
	state.MergeNamespaces(map[string]any{"user_id": "user", "query": "updated"}, nil, nil)

	sys, env, globals := state.SnapshotNamespaces()
	if sys["query"] != "updated" || sys["user_id"] != "user" || env["region"] != "test" || globals["item"] != 1 {
		t.Fatalf("merged namespaces = %#v, %#v, %#v", sys, env, globals)
	}

	replacement := map[string]any{"query": "replacement"}
	state.ReplaceNamespaces(replacement, nil, nil)
	replacement["query"] = "mutated"

	sys, env, globals = state.SnapshotNamespaces()
	if sys["query"] != "replacement" || len(sys) != 1 {
		t.Fatalf("replaced sys = %#v", sys)
	}
	if env == nil || globals == nil || len(env) != 0 || len(globals) != 0 {
		t.Fatalf("replaced empty namespaces = %#v, %#v", env, globals)
	}
}

func TestCanvasStateWritesNullOutputBuckets(t *testing.T) {
	for _, method := range []string{"SetVar", "RecordOutput"} {
		t.Run(method, func(t *testing.T) {
			var state CanvasState
			if err := json.Unmarshal([]byte(`{"outputs":{"node":null}}`), &state); err != nil {
				t.Fatal(err)
			}
			if method == "SetVar" {
				state.SetVar("node", "value", "result")
			} else {
				state.RecordOutput("node", "value", "result")
			}
			if got, _ := state.GetVar("node@value"); got != "result" {
				t.Fatalf("value = %#v, want result", got)
			}
		})
	}
}

func TestCanvasStateNestedWritePreservesSourceAndSnapshot(t *testing.T) {
	t.Parallel()
	s := NewCanvasState("run", "session")
	s.SetVar("Source", "order", map[string]any{
		"id":       "A1",
		"shipping": map[string]any{"city": "Paris", "zip": "75001"},
	})
	order, err := s.GetVar("Source@order")
	if err != nil {
		t.Fatal(err)
	}
	s.SetVar("Draft", "order", order)
	before := s.Snapshot()

	s.SetVar("Draft", "order.shipping.city", "Lyon")

	for ref, want := range map[string]string{
		"Source@order.shipping.city": "Paris",
		"Draft@order.shipping.city":  "Lyon",
		"Draft@order.shipping.zip":   "75001",
		"Draft@order.id":             "A1",
	} {
		if got, err := s.GetVar(ref); err != nil || got != want {
			t.Errorf("GetVar(%q) = %v, %v, want %q", ref, got, err, want)
		}
	}
	if got := ValueAtPath(before["Draft"], "order.shipping.city"); got != "Paris" {
		t.Errorf("previous draft city = %v, want Paris", got)
	}
}

func TestCanvasStateCheckpointPreservesCurrentUserMarker(t *testing.T) {
	t.Parallel()
	src := NewCanvasState("run-checkpoint", "task-checkpoint")
	src.AppendHistory("user", "previous question")
	src.AppendHistory("assistant", "previous answer")
	src.AppendCurrentUser("current question")

	raw, err := json.Marshal(src)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	var dst CanvasState
	if err := json.Unmarshal(raw, &dst); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}

	prior := dst.SnapshotPriorHistory()
	if len(prior) != 2 {
		t.Fatalf("prior history length after restore = %d, want 2", len(prior))
	}
	if got := prior[1]["content"]; got != "previous answer" {
		t.Fatalf("prior assistant content after restore = %v, want previous answer", got)
	}
}

// TestCanvasState_MarshalJSON_DoesNotLeakMutex pins the wire-shape
// invariant: the unexported `mu sync.RWMutex` field must not appear
// in the JSON output. If a future maintainer adds a `json:"mu"` tag
// or refactors the struct so the lock ends up serialised, this test
// catches the regression — serialised mutex state is a
// deterministic-breakage risk for any consumer that caches the
// payload and unmarshals it later.
func TestCanvasState_MarshalJSON_DoesNotLeakMutex(t *testing.T) {
	t.Parallel()
	s := NewCanvasState("r", "t")
	raw, err := json.Marshal(s)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	if got := string(raw); contains(got, `"mu"`) || contains(got, `"Mu"`) {
		t.Errorf("serialised state leaks the unexported mutex field: %s", got)
	}
}

func TestCanvasStateConversationHistory(t *testing.T) {
	t.Parallel()
	state := NewCanvasState("run-history", "task-history")
	state.AppendHistory("user", "previous question")
	state.AppendHistory("assistant", map[string]any{"content": "previous answer"})
	state.AppendCurrentUser("current question")
	state.AppendSysHistory("user: previous question")
	state.AppendSysHistory("assistant: {'content': 'previous answer'}")
	state.AppendSysHistory("user: current question")

	prior := state.SnapshotPriorHistory()
	if len(prior) != 2 {
		t.Fatalf("prior history length = %d, want 2", len(prior))
	}
	if got := prior[1]["content"]; got != "previous answer" {
		t.Fatalf("prior assistant content = %v, want previous answer", got)
	}
	if got := state.SnapshotSysHistory(); len(got) != 3 || got[2] != "user: current question" {
		t.Fatalf("sys.history = %#v", got)
	}
}

func TestCanvasStatePriorHistoryPreservesPersistedUser(t *testing.T) {
	t.Parallel()
	state := NewCanvasState("run-history", "task-history")
	state.AppendHistory("user", "persisted unanswered question")

	prior := state.SnapshotPriorHistory()
	if len(prior) != 1 || prior[0]["content"] != "persisted unanswered question" {
		t.Fatalf("prior history = %#v, want persisted user turn", prior)
	}

	state.AppendCurrentUser("current question")
	prior = state.SnapshotPriorHistory()
	if len(prior) != 1 || prior[0]["content"] != "persisted unanswered question" {
		t.Fatalf("prior history = %#v, want only current user excluded", prior)
	}
}

func TestCanvasStateIncrementConversationTurns(t *testing.T) {
	t.Parallel()
	state := NewCanvasState("run-turns", "task-turns")

	state.IncrementConversationTurns()
	if got := state.Sys["conversation_turns"]; got != 1 {
		t.Fatalf("conversation_turns = %#v, want 1", got)
	}
	state.IncrementConversationTurns()
	if got := state.Sys["conversation_turns"]; got != 2 {
		t.Fatalf("conversation_turns = %#v, want 2", got)
	}

	state.Sys["conversation_turns"] = float64(4)
	state.IncrementConversationTurns()
	if got := state.Sys["conversation_turns"]; got != float64(5) {
		t.Fatalf("JSON conversation_turns = %#v, want float64(5)", got)
	}
}

func TestCanvasStateHistorySnapshotsDeepCopyPayload(t *testing.T) {
	t.Parallel()
	payload := map[string]any{
		"content":  "answer",
		"nil":      nil,
		"nil_map":  map[string]any(nil),
		"nil_list": []any(nil),
		"metadata": map[string]any{
			"tags": []any{"one", map[string]any{"name": "nested"}},
		},
	}
	state := NewCanvasState("run-copy", "task-copy")
	state.AppendHistory("assistant", payload)

	snapshot := state.SnapshotHistory()
	snapshotPayload := snapshot[0]["payload"].(map[string]any)
	metadata := snapshotPayload["metadata"].(map[string]any)
	tags := metadata["tags"].([]any)
	metadata["new"] = true
	tags[0] = "changed"
	tags[1].(map[string]any)["name"] = "changed"

	unchanged := state.SnapshotHistory()[0]["payload"].(map[string]any)
	unchangedMetadata := unchanged["metadata"].(map[string]any)
	unchangedTags := unchangedMetadata["tags"].([]any)
	if unchanged["nil"] != nil || unchanged["nil_map"].(map[string]any) != nil || unchanged["nil_list"].([]any) != nil {
		t.Fatalf("nil values were not preserved: %#v", unchanged)
	}
	if _, exists := unchangedMetadata["new"]; exists || unchangedTags[0] != "one" || unchangedTags[1].(map[string]any)["name"] != "nested" {
		t.Fatalf("snapshot mutation leaked into state: %#v", unchanged)
	}

	payload["metadata"].(map[string]any)["source"] = "caller mutation"
	unchanged = state.SnapshotHistory()[0]["payload"].(map[string]any)
	if _, exists := unchanged["metadata"].(map[string]any)["source"]; exists {
		t.Fatalf("caller mutation leaked into state: %#v", unchanged)
	}
}

func TestCanvasStateMemoryIsSeparateFromHistory(t *testing.T) {
	t.Parallel()
	state := NewCanvasState("run-memory", "task-memory")
	state.AppendMemory("question", "answer", "used search")

	if len(state.SnapshotHistory()) != 0 {
		t.Fatalf("memory polluted history: %#v", state.SnapshotHistory())
	}
	memory := state.SnapshotMemory()
	if len(memory) != 1 || memory[0]["summary"] != "used search" {
		t.Fatalf("memory = %#v", memory)
	}
}

func TestCanvasState_EnsureSysDate(t *testing.T) {
	t.Parallel()

	state := NewCanvasState("r", "t")
	if got, _ := state.Sys["date"].(string); got == "" {
		t.Fatal("NewCanvasState did not initialize sys.date")
	}

	state.Sys["date"] = ""
	state.EnsureSysDate()
	if got, _ := state.Sys["date"].(string); got == "" {
		t.Fatal("EnsureSysDate left blank sys.date unchanged")
	}

	state.Sys["date"] = "custom-date"
	state.EnsureSysDate()
	if got := state.Sys["date"]; got != "custom-date" {
		t.Fatalf("EnsureSysDate overwrote non-empty sys.date: %v", got)
	}
}

func TestCanvasState_SeedIdentity(t *testing.T) {
	t.Parallel()

	state := NewCanvasState("r", "t")
	state.SeedIdentity("user-1", "tenant-1")
	if got := state.Sys["user_id"]; got != "user-1" {
		t.Fatalf("sys.user_id = %v, want user-1", got)
	}
	if got := state.Sys["tenant_id"]; got != "tenant-1" {
		t.Fatalf("sys.tenant_id = %v, want tenant-1", got)
	}

	// Empty values must not materialize empty-string keys.
	state = NewCanvasState("r", "t")
	state.SeedIdentity("", "")
	if _, ok := state.Sys["user_id"]; ok {
		t.Fatal("empty user_id should not be written")
	}
	if _, ok := state.Sys["tenant_id"]; ok {
		t.Fatal("empty tenant_id should not be written")
	}

	// A second call overwrites the previously seeded identity.
	state.SeedIdentity("user-2", "tenant-2")
	if got := state.Sys["user_id"]; got != "user-2" {
		t.Fatalf("sys.user_id = %v, want user-2", got)
	}
	if got := state.Sys["tenant_id"]; got != "tenant-2" {
		t.Fatalf("sys.tenant_id = %v, want tenant-2", got)
	}
}

func TestCanvasState_SetRetrievalReferencesMergesCalls(t *testing.T) {
	t.Parallel()

	state := NewCanvasState("run-1", "task-1")
	state.SetRetrievalReferences(
		[]map[string]any{{"id": "chunk-1"}},
		[]map[string]any{{"doc_name": "doc-1", "count": 1}},
	)
	state.SetRetrievalReferences(
		[]map[string]any{
			{"id": "chunk-1", "content": "duplicate"},
			{"id": "chunk-2"},
			{"content": "chunk without an ID"},
		},
		[]map[string]any{
			{"doc_name": "doc-1", "count": 99},
			{"doc_name": "doc-2", "count": 2},
			{"doc_name": "", "count": 3},
		},
	)

	chunks := state.GetRetrievalChunks()
	if len(chunks) != 3 {
		t.Fatalf("chunks length = %d, want 3", len(chunks))
	}
	if chunks[0]["id"] != "chunk-1" || chunks[1]["id"] != "chunk-2" {
		t.Errorf("chunk IDs = [%v %v], want [chunk-1 chunk-2]", chunks[0]["id"], chunks[1]["id"])
	}
	if chunks[2]["content"] != "chunk without an ID" {
		t.Errorf("chunk without ID was not retained: %#v", chunks[2])
	}

	docAggs := state.GetRetrievalDocAggs()
	if len(docAggs) != 2 {
		t.Fatalf("doc_aggs length = %d, want 2", len(docAggs))
	}
	firstDoc := docAggs["doc-1"]
	if firstDoc["count"] != 1 {
		t.Errorf("doc_aggs[doc-1].count = %v, want first value 1", firstDoc["count"])
	}
	if _, ok := docAggs["doc-2"]; !ok {
		t.Error("doc_aggs missing doc-2 from the second call")
	}
	if _, ok := docAggs[""]; ok {
		t.Error("doc_aggs retained an empty document name")
	}
}

func TestCanvasState_SetRetrievalReferencesMergesImageRanks(t *testing.T) {
	state := NewCanvasState("run-1", "task-1")
	state.SetRetrievalReferences([]map[string]any{{
		"id": "chunk-1", "image_refs": []map[string]any{{"image_id": "image-a", "match_rank": 2}},
	}}, nil)
	chunks := state.GetRetrievalChunks()
	reference := state.GetRetrievalReference()
	state.SetRetrievalReferences([]map[string]any{{
		"id": "chunk-1", "image_refs": []map[string]any{{"image_id": "image-b", "match_rank": 1}, {"image_id": "image-a", "match_rank": 1}},
	}}, nil)
	refs := entity.DecodeChunkImageRefs(state.GetRetrievalChunks()[0])
	if len(refs) != 2 || refs[0].MatchRank != 1 || refs[1].ImageID != "image-b" {
		t.Fatalf("merged image refs = %#v", refs)
	}
	for name, chunk := range map[string]map[string]any{
		"chunks":    chunks[0],
		"reference": reference["chunks"].([]any)[0].(map[string]any),
	} {
		original := entity.DecodeChunkImageRefs(chunk)
		if len(original) != 1 || original[0].ImageID != "image-a" || original[0].MatchRank != 2 {
			t.Errorf("%s snapshot changed after merge: %#v", name, original)
		}
	}
}

// TestCanvasState_SetRetrievalReferencesKeepsSameTitleDifferentIDs covers two
// search hits that share a title but point at different URLs. Keying doc_aggs
// by document name would drop the second source; the chunk and its doc_agg must
// both survive so the citation card can resolve the document.
func TestCanvasState_SetRetrievalReferencesKeepsSameTitleDifferentIDs(t *testing.T) {
	t.Parallel()

	state := NewCanvasState("run-1", "task-1")
	state.SetRetrievalReferences(
		[]map[string]any{{"id": "chunk-1", "document_id": "doc-1"}},
		[]map[string]any{{"doc_name": "Same Title", "doc_id": "doc-1", "url": "https://a.example", "count": 1}},
	)
	state.SetRetrievalReferences(
		[]map[string]any{{"id": "chunk-2", "document_id": "doc-2"}},
		[]map[string]any{{"doc_name": "Same Title", "doc_id": "doc-2", "url": "https://b.example", "count": 1}},
	)
	// A repeated id keeps the first aggregate, preserving the previous
	// first-writer-wins behavior.
	state.SetRetrievalReferences(nil, []map[string]any{
		{"doc_name": "Same Title", "doc_id": "doc-1", "url": "https://duplicate.example", "count": 9},
	})

	docAggs := state.GetRetrievalDocAggs()
	if len(docAggs) != 2 {
		t.Fatalf("doc_aggs length = %d, want 2", len(docAggs))
	}
	if got := docAggs["doc-1"]["url"]; got != "https://a.example" {
		t.Errorf("doc-1 url = %v, want the first aggregate", got)
	}
	if got := docAggs["doc-2"]["url"]; got != "https://b.example" {
		t.Errorf("doc-2 url = %v, want the second aggregate", got)
	}

	reference := state.GetRetrievalReference()
	list, _ := reference["doc_aggs"].([]any)
	if len(list) != 2 {
		t.Fatalf("reference doc_aggs length = %d, want 2", len(list))
	}
	// Same document name sorts by document id, so doc-1 precedes doc-2.
	for i, want := range []string{"doc-1", "doc-2"} {
		agg, _ := list[i].(map[string]any)
		if got := agg["doc_id"]; got != want {
			t.Errorf("doc_aggs[%d].doc_id = %v, want %s", i, got, want)
		}
	}
}

// TestCanvasState_SetRetrievalReferencesDedupesLegacyCheckpointKeys covers a
// checkpoint restored from the previous storage scheme, where doc_aggs were
// keyed by document name. Merging by the aggregate's fields must not append a
// second copy of the same document.
func TestCanvasState_SetRetrievalReferencesDedupesLegacyCheckpointKeys(t *testing.T) {
	t.Parallel()

	state := NewCanvasState("run-1", "task-1")
	state.Retrieval["doc_aggs"] = map[string]any{
		"Same Title": map[string]any{
			"doc_name": "Same Title",
			"doc_id":   "doc-1",
			"url":      "https://a.example",
		},
	}
	state.SetRetrievalReferences(nil, []map[string]any{
		{"doc_name": "Same Title", "doc_id": "doc-1", "url": "https://duplicate.example"},
	})

	reference := state.GetRetrievalReference()
	list, _ := reference["doc_aggs"].([]any)
	if len(list) != 1 {
		t.Fatalf("reference doc_aggs length = %d, want 1 after legacy merge", len(list))
	}
}

func TestCanvasState_GetRetrievalReferenceReturnsFrontendPayload(t *testing.T) {
	t.Parallel()

	state := NewCanvasState("run-1", "task-1")
	state.SetRetrievalReferences(
		[]map[string]any{{"id": "chunk-1", "document_name": "Doc 1"}},
		[]map[string]any{{"doc_name": "Doc 1", "doc_id": "doc-1", "count": 1}},
	)

	reference := state.GetRetrievalReference()
	chunks, _ := reference["chunks"].([]any)
	if len(chunks) != 1 {
		t.Fatalf("chunks length = %d, want 1", len(chunks))
	}
	docAggs, _ := reference["doc_aggs"].([]any)
	if len(docAggs) != 1 {
		t.Fatalf("doc_aggs length = %d, want 1", len(docAggs))
	}
	if reference["total"] != 1 {
		t.Fatalf("total = %v, want 1", reference["total"])
	}
}

func contains(s, substr string) bool {
	for i := 0; i+len(substr) <= len(s); i++ {
		if s[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}

// Repeated retrieval can return the same chunks in a different order on the
// next query. Keep fixture creation outside the timed region: the operation
// being measured is merging one result page into an existing reference list.
func BenchmarkCanvasStateMergeRepeatedReferences(b *testing.B) {
	for _, size := range []int{16, 64, 128} {
		b.Run(strconv.Itoa(size), func(b *testing.B) {
			initial := make([]map[string]any, size)
			next := make([]map[string]any, size)
			for i := range initial {
				id := "chunk-" + strconv.Itoa(i)
				initial[i] = map[string]any{"id": id, "content": "original passage"}
				next[size-1-i] = map[string]any{"id": id, "content": "same passage"}
			}
			state := NewCanvasState("run", "session")
			state.SetRetrievalReferences(initial, nil)
			b.ReportAllocs()
			for b.Loop() {
				state.SetRetrievalReferences(next, nil)
			}
		})
	}
}

func TestRepeatedRetrievalPreservesSnapshotTargets(t *testing.T) {
	state := NewCanvasState("run", "session")
	// A restored snapshot can carry multiple rows for an ID alongside the
	// distinct excerpts that AgenticSearch has already published for it.
	if err := json.Unmarshal([]byte(`{"retrieval":{
		"chunks": [{"id":"same","content":"first"},{"id":"other"},{"id":"same","content":"last"}],
		"agentic_search_excerpts": {"same":["last"]}
	}}`), state); err != nil {
		t.Fatal(err)
	}
	before := state.GetRetrievalReference()
	state.SetAgenticSearchReferences([]map[string]any{
		{"id": "same", "chunk_id": "same", "image_refs": []map[string]any{{"image_id": "figure", "match_rank": 1}}},
		{"id": "new", "chunk_id": "new", "content": "new"},
	}, nil, map[string][]string{"same": {"next excerpt"}, "new": {"new"}})
	chunks := state.GetRetrievalChunks()
	if len(chunks) != 4 {
		t.Fatalf("got %d chunks, want 4", len(chunks))
	}
	for i, want := range []string{"same", "other", "same", "new"} {
		if chunks[i]["id"] != want {
			t.Fatalf("chunk %d: got id %v, want %s", i, chunks[i]["id"], want)
		}
	}
	if chunks[0]["content"] != "first" || chunks[2]["content"] != "last\nnext excerpt" {
		t.Fatalf("unexpected excerpt targets: first=%v last=%v", chunks[0]["content"], chunks[2]["content"])
	}
	if refs := entity.DecodeChunkImageRefs(chunks[0]); len(refs) != 1 || refs[0].ImageID != "figure" {
		t.Fatalf("first match missing image: %#v", refs)
	}
	if refs := entity.DecodeChunkImageRefs(chunks[2]); len(refs) != 0 {
		t.Fatalf("later duplicate gained images: %#v", refs)
	}
	original := before["chunks"].([]any)
	if len(entity.DecodeChunkImageRefs(original[0].(map[string]any))) != 0 || original[2].(map[string]any)["content"] != "last" {
		t.Fatalf("previous snapshot changed: %#v", original)
	}
}

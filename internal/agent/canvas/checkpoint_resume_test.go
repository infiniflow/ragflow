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

package canvas

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	_ "ragflow/internal/agent/component"
	"ragflow/internal/agent/runtime"

	"github.com/cloudwego/eino/compose"
	"gorm.io/gorm"
)

type checkpointSearch struct{ calls atomic.Int32 }

func (s *checkpointSearch) Search(_ context.Context, _ *gorm.DB, req runtime.RetrievalRequest) ([]runtime.RetrievalChunk, error) {
	s.calls.Add(1)
	return []runtime.RetrievalChunk{{
		ID: "chunk-" + req.Query, Content: "evidence-" + req.Query,
		DocumentID: "doc-" + req.Query, DocumentName: req.Query,
	}}, nil
}

func retrievalResumeCanvas() *Canvas {
	retrieval := func(query string) CanvasComponentObj {
		return CanvasComponentObj{ComponentName: "Retrieval", Params: map[string]any{
			"retrieval_from": "dataset", "kb_ids": []any{"kb"}, "query": query,
		}}
	}
	input := CanvasComponentObj{ComponentName: "UserFillUp", Params: map[string]any{
		"inputs": map[string]any{"value": map[string]any{"type": "line"}},
	}}
	return &Canvas{Components: map[string]CanvasComponent{
		"first":   {Obj: retrieval("rail"), Downstream: []string{"ask"}},
		"ask":     {Obj: input, Upstream: []string{"first"}, Downstream: []string{"second"}},
		"second":  {Obj: retrieval("air"), Upstream: []string{"ask"}, Downstream: []string{"confirm"}},
		"confirm": {Obj: input, Upstream: []string{"second"}, Downstream: []string{"use"}},
		"use": {Obj: CanvasComponentObj{ComponentName: "StringTransform", Params: map[string]any{
			"method": "merge", "script": "{{first@formalized_content}}:{{confirm@value}}", "delimiters": []any{"|"},
		}}, Upstream: []string{"confirm"}},
	}}
}

func assertRetrievalSources(t *testing.T, state *CanvasState, step int, queries []string) {
	t.Helper()
	chunks, docs := state.GetRetrievalChunks(), state.GetRetrievalDocAggs()
	if len(chunks) != len(queries) || len(docs) != len(queries) {
		t.Errorf("step %d: want %d chunks and documents, got %v", step, len(queries), state.GetRetrievalReference())
		return
	}
	for i, query := range queries {
		if chunks[i]["id"] != "chunk-"+query || chunks[i]["content"] != "evidence-"+query || docs["doc-"+query]["doc_name"] != query {
			t.Errorf("step %d: missing source for %s: %v", step, query, state.GetRetrievalReference())
		}
	}
}

func TestResumePreservesRetrievalReferences(t *testing.T) {
	previous := runtime.GetRetrievalService()
	search := &checkpointSearch{}
	runtime.SetRetrievalService(search)
	t.Cleanup(func() { runtime.SetRetrievalService(previous) })

	c := retrievalResumeCanvas()
	store, _ := newTestStore(t, time.Minute)
	var interruptID string
	for step, want := range [][]string{{"rail"}, {"rail", "air"}, {"rail", "air"}} {
		state := NewCanvasState("run", "session")
		ctx := WithState(t.Context(), state)
		if step > 0 {
			ctx = compose.ResumeWithData(ctx, interruptID, "answer")
		}
		compiled, err := Compile(ctx, c, WithCheckPointStore(store))
		if err != nil {
			t.Fatal(err)
		}
		_, err = compiled.Workflow.Invoke(ctx, map[string]any{}, compose.WithCheckPointID("run"))
		if step < 2 {
			interruptID = FirstInterruptID(ExtractInterruptContexts(err))
			if !IsInterruptError(err) || interruptID == "" {
				t.Fatalf("step %d: expected input interrupt, got %v", step, err)
			}
		} else {
			if err != nil {
				t.Fatal(err)
			}
			result, _ := state.GetVar("use@result")
			text, _ := result.(string)
			if !strings.Contains(text, "evidence-rail") || !strings.HasSuffix(text, ":answer") {
				t.Fatalf("unexpected resumed result: %v", result)
			}
		}
		if calls := search.calls.Load(); int(calls) != len(want) {
			t.Fatalf("step %d: got %d searches, want %d", step, calls, len(want))
		}
		assertRetrievalSources(t, state, step, want)
	}
}

func TestRetrievalCheckpointIsolatesConcurrentNodeUpdates(t *testing.T) {
	request := NewCanvasState("run", "session")
	checkpoint := NewCanvasState("run", "session")
	ctx := WithState(t.Context(), request)
	add := func(state *CanvasState, text string) {
		state.SetAgenticSearchReferences(
			[]map[string]any{{"id": "hit", "chunk_id": "hit", "content": text}},
			[]map[string]any{{"doc_name": text}},
			map[string][]string{"hit": {text}},
		)
	}
	add(request, "first")
	if _, err := statePost(ctx, map[string]any{"__cpn_id__": "search"}, checkpoint); err != nil {
		t.Fatal(err)
	}
	// A sibling starts after a tool publishes more evidence but before its post-handler runs.
	add(request, "second")
	if _, err := statePre(ctx, nil, checkpoint); err != nil {
		t.Fatal(err)
	}
	if chunks := request.GetRetrievalChunks(); len(chunks) != 1 || chunks[0]["content"] != "first\nsecond" {
		t.Fatalf("lost live update: %v", chunks)
	}
	if chunks := checkpoint.GetRetrievalChunks(); len(chunks) != 1 || chunks[0]["content"] != "first" || len(checkpoint.GetRetrievalDocAggs()) != 1 {
		t.Fatalf("live update leaked into checkpoint: %v", checkpoint.GetRetrievalReference())
	}
	// The checkpoint must still accept the excerpt published only in the request.
	add(checkpoint, "second")
	if chunks := checkpoint.GetRetrievalChunks(); len(chunks) != 1 || chunks[0]["content"] != "first\nsecond" {
		t.Fatalf("unexpected checkpoint excerpts: %v", chunks)
	}
}

func TestLoopResumePreservesLargeVariable(t *testing.T) {
	const searchID = "11099848653006015581"
	for _, tc := range []struct {
		name, variable, operator, mode string
		value                          any
	}{
		{"scalar", "saved", ">", "constant", float64(0)},
		{"adjacent IDs", "saved", "≠", "variable", "loop@next"},
		{"list equality", "ids", "is", "constant", []any{float64(9007199254740992)}},
		{"list contains", "ids", "contains", "constant", float64(9007199254740992)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := &Canvas{
				Components: map[string]CanvasComponent{
					"loop": {Obj: CanvasComponentObj{ComponentName: "Loop", Params: map[string]any{
						"maximum_loop_count":         3,
						"loop_termination_condition": []any{map[string]any{"variable": tc.variable, "operator": tc.operator, "value": tc.value, "input_mode": tc.mode}},
						"loop_variables": []any{
							map[string]any{"variable": "saved", "input_mode": "variable", "value": "search_0@id", "type": "number"},
							map[string]any{"variable": "next", "input_mode": "variable", "value": "search_0@next", "type": "number"},
							map[string]any{"variable": "ids", "input_mode": "variable", "value": "search_0@ids", "type": "array"},
						},
					}}},
					"input": {Obj: CanvasComponentObj{ComponentName: "UserFillUp", Params: map[string]any{
						"inputs": map[string]any{"value": map[string]any{"type": "line"}},
					}}, Upstream: []string{"loop"}, Downstream: []string{"consumer"}},
					"consumer": {Obj: CanvasComponentObj{ComponentName: "StringTransform", Params: map[string]any{
						"method": "merge", "script": "{{loop@saved}}:{{input@value}}", "delimiters": []any{"|"},
					}}, Upstream: []string{"input"}},
				},
				NodeParents: map[string]string{"input": "loop", "consumer": "loop"},
			}
			store, _ := newTestStore(t, time.Minute)
			compiled, err := Compile(t.Context(), c, WithCheckPointStore(store))
			if err != nil {
				t.Fatal(err)
			}
			newContext := func() context.Context { return WithState(t.Context(), NewCanvasState("run-loop", "session-loop")) }
			ctx := newContext()
			state, _ := GetStateFromContext(ctx)
			state.SetVar("search_0", "id", json.Number(searchID))
			state.SetVar("search_0", "next", json.Number("11099848653006015582"))
			state.SetVar("search_0", "ids", []any{json.Number("9007199254740992")})
			const checkpoint = "loop-large-id"
			_, err = compiled.Workflow.Invoke(ctx, map[string]any{}, compose.WithCheckPointID(checkpoint))
			if !IsInterruptError(err) {
				t.Fatalf("first run: want interrupt, got %v", err)
			}
			interruptID := FirstInterruptID(ExtractInterruptContexts(err))
			if interruptID == "" {
				t.Fatal("missing interrupt ID")
			}
			resumed := compose.ResumeWithData(newContext(), interruptID, "answer")
			out, err := compiled.Workflow.Invoke(resumed, map[string]any{}, compose.WithCheckPointID(checkpoint))
			if IsInterruptError(err) {
				t.Fatal("loop requested another user input after the stop condition was met")
			}
			if err != nil {
				t.Fatal(err)
			}
			// The consumer reads the loop snapshot after restore, not just the outer canvas state.
			body, _ := out["loop"].(map[string]any)
			if body["result"] != searchID+":answer" {
				t.Fatalf("loop result = %#v, want %s:answer", out, searchID)
			}
		})
	}
}

func newMergeTransform(script string) CanvasComponentObj {
	return CanvasComponentObj{ComponentName: "StringTransform", Params: map[string]any{
		"method": "merge", "script": script, "delimiters": []any{"|"},
	}}
}

func newProducerResumeCanvas(parentID string, parent, producer CanvasComponentObj, script string) *Canvas {
	return &Canvas{
		Components: map[string]CanvasComponent{
			parentID:   {Obj: parent},
			"producer": {Obj: producer, Upstream: []string{parentID}, Downstream: []string{"input"}},
			"input": {Obj: CanvasComponentObj{ComponentName: "UserFillUp", Params: map[string]any{
				"inputs": map[string]any{"value": map[string]any{"type": "line"}},
			}}, Upstream: []string{"producer"}, Downstream: []string{"consumer"}},
			"consumer": {Obj: newMergeTransform(script), Upstream: []string{"input"}},
		},
		NodeParents: map[string]string{"producer": parentID, "input": parentID, "consumer": parentID},
	}
}

func TestLoopResumePreservesBodyOutputs(t *testing.T) {
	loop := CanvasComponentObj{ComponentName: "Loop", Params: map[string]any{
		"maximum_loop_count": 1,
		"loop_variables": []any{
			map[string]any{"variable": "saved", "input_mode": "constant", "value": "kept", "type": "string"},
		},
	}}
	c := newProducerResumeCanvas("loop", loop, newMergeTransform("evidence"), "{{producer@result}}:{{input@value}}")
	store, _ := newTestStore(t, time.Minute)
	events := make(chan RunEvent, 32)
	newContext := func() context.Context {
		state := NewCanvasState("run", "session")
		return WithRunMeta(WithState(t.Context(), state), &RunMeta{Events: events})
	}
	invoke := func(ctx context.Context) (map[string]any, error) {
		compiled, err := Compile(ctx, c, WithCheckPointStore(store))
		if err != nil {
			t.Fatal(err)
		}
		return compiled.Workflow.Invoke(ctx, map[string]any{}, compose.WithCheckPointID("run"))
	}
	ctx := newContext()
	_, err := invoke(ctx)
	id := FirstInterruptID(ExtractInterruptContexts(err))
	if !IsInterruptError(err) || id == "" {
		t.Fatalf("want UserFillUp interrupt, got %v", err)
	}
	initial, _ := GetStateFromContext(ctx)
	if got, _ := initial.GetVar("producer@result"); got != "evidence" {
		t.Fatalf("before pause: producer result = %v", got)
	}

	resumed := compose.ResumeWithData(newContext(), id, "answer")
	out, err := invoke(resumed)
	if err != nil {
		t.Fatal(err)
	}
	started, _ := collectLifecycleEvents(t, events)
	if started["producer"] != 1 {
		t.Errorf("producer invoked %d times, want once", started["producer"])
	}
	state, _ := GetStateFromContext(resumed)
	if got, _ := state.GetVar("loop@saved"); got != "kept" {
		t.Errorf("loop variable = %v, want kept", got)
	}
	body, _ := out["loop"].(map[string]any)
	if body["result"] != "evidence:answer" {
		t.Errorf("loop result = %v, want evidence:answer", body["result"])
	}
}

func TestLoopCheckpointScopesMemberOutputs(t *testing.T) {
	const id = json.Number("11099848653006015581")
	saved := NewCanvasState("run", "session")
	saved.SetVar("producer", "hit.id", id)
	stream := &runtime.DeferredStream{Open: func(context.Context, runtime.AgentDeltaSink) (map[string]any, error) {
		t.Fatal("checkpoint opened a deferred stream")
		return nil, nil
	}}
	saved.SetVar("producer", "content", stream)
	saved.SetVar("other", "result", make(chan int))
	data, err := snapshotLoopOutputs(WithState(t.Context(), saved), "loop", map[string]bool{"producer": true})
	if err != nil {
		t.Fatal(err)
	}

	restored := NewCanvasState("run", "session")
	ctx := WithState(t.Context(), restored)
	if err := restoreLoopOutputs(ctx, "loop", map[string]bool{"producer": true}, data); err != nil {
		t.Fatal(err)
	}
	if got, _ := restored.GetVar("producer@hit.id"); got != id {
		t.Errorf("restored hit ID = %v, want %s", got, id)
	}
	if got, _ := restored.GetVar("producer@content"); got != nil {
		t.Errorf("restored a deferred stream as %v", got)
	}
	if got, _ := saved.GetVar("producer@content"); got != stream {
		t.Error("snapshot changed the live stream")
	}

	restored.SetVar("producer", "hit.id", "current")
	if err := restoreLoopOutputs(ctx, "loop", nil, data); err != nil {
		t.Fatal(err)
	}
	if got, _ := restored.GetVar("producer@hit.id"); got != "current" {
		t.Errorf("overwrote output outside the loop: %v", got)
	}
}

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
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	_ "ragflow/internal/agent/component"
	"ragflow/internal/agent/runtime"

	"github.com/cloudwego/eino/compose"
	"gorm.io/gorm"
)

type parallelSearch struct{}

func (parallelSearch) Search(_ context.Context, _ *gorm.DB, req runtime.RetrievalRequest) ([]runtime.RetrievalChunk, error) {
	if req.Query == "empty" {
		return nil, nil
	}
	if req.Query == "fail" {
		return nil, errors.New("search failed")
	}
	hit := runtime.RetrievalChunk{
		ID: req.Query, Content: "evidence-" + req.Query, DocumentID: "doc-" + req.Query,
		DocumentName: req.Query, URL: "https://example.org/" + req.Query,
	}
	if req.Query == "private" {
		// An earlier, unexported search can have a different excerpt for the same ID.
		hit.ID = "rail"
	}
	if req.Query == "invalid" {
		hit.Score = math.NaN()
	}
	return []runtime.RetrievalChunk{hit}, nil
}

func parallelRetrievalCanvas(t *testing.T, field string) *Canvas {
	t.Helper()
	prev := runtime.GetRetrievalService()
	runtime.SetRetrievalService(parallelSearch{})
	t.Cleanup(func() { runtime.SetRetrievalService(prev) })

	search := func(query string) CanvasComponentObj {
		return CanvasComponentObj{ComponentName: "Retrieval", Params: map[string]any{
			"retrieval_from": "dataset", "kb_ids": []any{"kb-1"}, "query": query,
		}}
	}
	return &Canvas{
		Components: map[string]CanvasComponent{
			"parallel": {Obj: CanvasComponentObj{ComponentName: "Parallel", Params: map[string]any{
				"items_ref": "sys.items", "max_concurrency": 2,
				"outputs": map[string]any{"notes": map[string]any{"ref": "search@" + field}},
			}}},
			"other":  {Obj: search("private"), Upstream: []string{"parallel"}, Downstream: []string{"search"}},
			"search": {Obj: search("{{item}}"), Upstream: []string{"other"}},
		},
		NodeParents: map[string]string{"other": "parallel", "search": "parallel"},
	}
}

func TestParallelRetrievalReferences(t *testing.T) {
	for _, field := range []string{"formalized_content", "json", "chunks"} {
		t.Run(field, func(t *testing.T) {
			c := parallelRetrievalCanvas(t, field)
			if field == "json" {
				search := c.Components["search"]
				search.Obj.ComponentName = "retrieval"
				c.Components["search"] = search
			}
			compiled, err := Compile(t.Context(), c)
			if err != nil {
				t.Fatal(err)
			}
			state := NewCanvasState("run", "session")
			state.SetRetrievalReferences([]map[string]any{{"id": "prior", "chunk_id": "prior"}}, nil)
			state.Sys["items"] = []any{"rail", "empty", "bus", "rail"}
			out, err := compiled.Workflow.Invoke(withState(t.Context(), state), map[string]any{})
			if err != nil {
				t.Fatal(err)
			}
			parallel := out["parallel"].(map[string]any)
			notes := parallel["notes"].([]any)
			if len(notes) != 4 || (field == "formalized_content" && !strings.Contains(notes[2].(string), "evidence-bus")) {
				t.Fatalf("notes = %#v", notes)
			}
			if _, ok := state.Snapshot()["search"]; ok {
				t.Fatal("child outputs escaped the item")
			}
			for _, item := range parallel["_result"].([]map[string]any) {
				for key := range item {
					switch key {
					case "item", "index", "other", "search":
					default:
						t.Fatalf("unexpected _result field %q", key)
					}
				}
			}
			chunks := state.GetRetrievalChunks()
			if len(chunks) != 3 || chunks[0]["chunk_id"] != "prior" || chunks[1]["content"] != "evidence-rail" || chunks[2]["chunk_id"] != "bus" {
				t.Fatalf("want prior, rail, bus in order, got %v", chunks)
			}
			docs := state.GetRetrievalDocAggs()
			if len(docs) != 2 || docs["doc-rail"]["url"] != "https://example.org/rail" || docs["doc-bus"]["doc_name"] != "bus" {
				t.Fatalf("unexpected sources: %v", docs)
			}
		})
	}
}

func TestParallelRetrievalReassignedOutput(t *testing.T) {
	for _, tc := range []struct {
		name, field, operator, alsoExport string
	}{
		{"cleared text", "formalized_content", "clear", ""},
		{"replaced text", "formalized_content", "set", ""},
		{"cleared json", "json", "clear", ""},
		{"replaced chunks", "chunks", "overwrite", ""},
		{"intact second export", "formalized_content", "clear", "json"},
		{"intact alias", "json", "clear", "chunks"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := parallelRetrievalCanvas(t, tc.field)
			if tc.alsoExport != "" {
				outputs := c.Components["parallel"].Obj.Params["outputs"].(map[string]any)
				outputs["hits"] = map[string]any{"ref": "search@" + tc.alsoExport}
			}
			search := c.Components["search"]
			search.Downstream = []string{"assign"}
			c.Components["search"] = search
			c.Components["assign"] = CanvasComponent{Obj: CanvasComponentObj{ComponentName: "VariableAssigner", Params: map[string]any{
				"variables": []any{map[string]any{"variable": "search@" + tc.field, "operator": tc.operator, "parameter": "other@" + tc.field}},
			}}, Upstream: []string{"search"}}
			c.NodeParents["assign"] = "parallel"
			compiled, err := Compile(t.Context(), c)
			if err != nil {
				t.Fatal(err)
			}
			state := NewCanvasState("run", "session")
			state.Sys["items"] = []any{"rail"}
			out, err := compiled.Workflow.Invoke(withState(t.Context(), state), map[string]any{})
			if err != nil {
				t.Fatal(err)
			}
			batch := out["parallel"].(map[string]any)
			value := batch["notes"].([]any)[0]
			switch tc.field {
			case "formalized_content":
				if (tc.operator == "clear" && value != "") || (tc.operator == "set" && !strings.Contains(value.(string), "evidence-private")) {
					t.Fatalf("unexpected text after assignment: %v", value)
				}
			case "json":
				if len(value.([]any)) != 0 {
					t.Fatalf("expected cleared array, got %v", value)
				}
			case "chunks":
				if runtime.ValueAtPath(value, "0.content") != "evidence-private" {
					t.Fatalf("expected replacement chunks, got %v", value)
				}
			}
			if tc.alsoExport == "" {
				if ref := state.GetRetrievalReference(); ref != nil {
					t.Fatalf("changed export %v still published sources: %v", value, ref)
				}
				return
			}
			chunks := state.GetRetrievalChunks()
			if runtime.ValueAtPath(batch["hits"], "0.0.content") != "evidence-rail" || len(chunks) != 1 || chunks[0]["content"] != "evidence-rail" {
				t.Fatalf("lost intact export: %v, %v", batch["hits"], chunks)
			}
		})
	}
}

func TestParallelRetrievalPartialOutput(t *testing.T) {
	compiled, err := Compile(t.Context(), parallelRetrievalCanvas(t, "json.0.content"))
	if err != nil {
		t.Fatal(err)
	}
	state := NewCanvasState("run", "session")
	state.Sys["items"] = []any{"bus"}
	out, err := compiled.Workflow.Invoke(withState(t.Context(), state), map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	notes := out["parallel"].(map[string]any)["notes"].([]any)
	if len(notes) != 1 || notes[0] != "evidence-bus" || state.GetRetrievalReference() != nil {
		t.Fatalf("unexpected projection or sources: %v, %v", notes, state.GetRetrievalReference())
	}
}

func TestParallelRetrievalHandledError(t *testing.T) {
	c := parallelRetrievalCanvas(t, "formalized_content")
	params := c.Components["search"].Obj.Params
	params["exception_method"] = "comment"
	params["exception_default_value"] = "fallback"
	compiled, err := Compile(t.Context(), c)
	if err != nil {
		t.Fatal(err)
	}
	state := NewCanvasState("run", "session")
	state.Sys["items"] = []any{"bus", "invalid"}
	out, err := compiled.Workflow.Invoke(withState(t.Context(), state), map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	notes := out["parallel"].(map[string]any)["notes"].([]any)
	chunks := state.GetRetrievalChunks()
	if len(notes) != 2 || notes[1] != nil || len(chunks) != 1 || chunks[0]["chunk_id"] != "bus" {
		t.Fatalf("want only the successful source, got %v, %v", notes, chunks)
	}
}

func TestParallelRetrievalResume(t *testing.T) {
	c := parallelRetrievalCanvas(t, "formalized_content")
	search := c.Components["search"]
	search.Downstream = []string{"input"}
	c.Components["search"] = search
	c.Components["input"] = CanvasComponent{Obj: CanvasComponentObj{ComponentName: "UserFillUp", Params: map[string]any{
		"inputs": map[string]any{"value": map[string]any{"type": "line"}},
	}}, Upstream: []string{"search"}}
	c.NodeParents["input"] = "parallel"
	store, _ := newTestStore(t, time.Minute)
	compiled, err := Compile(t.Context(), c, WithCheckPointStore(store))
	if err != nil {
		t.Fatal(err)
	}
	events := make(chan RunEvent, 128)
	var interruptID string
	for attempt := 0; attempt <= 2; attempt++ {
		state := NewCanvasState("run", "session")
		state.Sys["items"] = []any{"rail", "bus"}
		ctx := WithRunMeta(withState(t.Context(), state), &RunMeta{Events: events})
		if attempt > 0 {
			ctx = compose.ResumeWithData(ctx, interruptID, "answer")
		}
		_, err = compiled.Workflow.Invoke(ctx, map[string]any{}, compose.WithCheckPointID("parallel-search"))
		if attempt < 2 {
			if !IsInterruptError(err) || state.GetRetrievalReference() != nil {
				t.Fatalf("attempt %d: expected interrupt without references, got %v, %v", attempt, err, state.GetRetrievalReference())
			}
			interruptID = FirstInterruptID(ExtractInterruptContexts(err))
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		started, _ := collectLifecycleEvents(t, events)
		if started["search"] != 2 {
			t.Fatalf("search ran %d times, want once per item", started["search"])
		}
		chunks := state.GetRetrievalChunks()
		if len(chunks) != 2 || chunks[0]["chunk_id"] != "rail" || chunks[1]["chunk_id"] != "bus" {
			t.Fatalf("want rail, bus after resume, got %v", chunks)
		}
	}
}

func TestParallelRetrievalFailure(t *testing.T) {
	compiled, err := Compile(t.Context(), parallelRetrievalCanvas(t, "formalized_content"))
	if err != nil {
		t.Fatal(err)
	}
	state := NewCanvasState("run", "session")
	state.Sys["items"] = []any{"rail", "fail"}
	_, err = compiled.Workflow.Invoke(withState(t.Context(), state), map[string]any{})
	if err == nil || !strings.Contains(err.Error(), "search failed") || state.GetRetrievalReference() != nil {
		t.Fatalf("expected failed batch without references, got %v, %v", err, state.GetRetrievalReference())
	}
}

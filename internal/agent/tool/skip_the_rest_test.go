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

package tool

import (
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	einotool "github.com/cloudwego/eino/components/tool"
)

const skipTheRestTestFound = `{"says":"Of 20 booking tools here 2 fit 6 people.","answer":"Take Square: it is free for 6 people.",
	"asked":{"kind":"booking-appointments"},
	"first":[
		{"tool":"square","name":"Square","page":"https://skiptherest.com/tools/square?people=6","is":"Booking tool for a whole team.",
		 "surely_fits":true,"checks":"12 passed","checks_failed":["Money back","Poll for a date"],
		 "costs":{"says":"free","plan":"Free","how":"Free.","seen_at":[{"page":"https://square.example/pricing","seen":"2026-12-24","words":"$0"}]}},
		{"tool":"super","name":"Super","page":"https://skiptherest.com/tools/super?people=6","surely_fits":false,
		 "over_the_first":"This price includes group bookings.","costs":{"says":"$9 a month","plan":"Paid"}}],
	"others_that_fit":[{"name":"Tidy"},{"name":"Cal"}]}`

const skipTheRestTestCost = `{"tool":"planner","name":"Planner","page":"https://skiptherest.com/tools/planner?people=5","for":"5 people",
	"costs":{"says":"$60 a month","plan":"Standard","how":"5 people at $12 a month.",
	 "seen_at":[{"page":"https://planner.example/pricing","seen":"2026-12-27"}]},
	"with_more_or_less":[{"for":"1 person","costs":"free"},{"for":"20 people","costs":"$240 a month"}]}`

func TestSkipTheRest_Requests(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, args, body, wantPath string
		defaults                   skipTheRestDefaults
		wantQuery                  map[string]string
	}{
		{"find is the default", `{"query":" a booking tool, under $50 a month ","people":6}`, skipTheRestTestFound, "/api/find",
			skipTheRestDefaults{}, map[string]string{"words": "a booking tool, under $50 a month", "people": "6"}},
		{"cost names one tool", `{"query":"Planner & Co","operation":"Cost","people":"5"}`, skipTheRestTestCost, "/api/cost",
			skipTheRestDefaults{}, map[string]string{"tool": "Planner & Co", "people": "5"}},
		{"compare passes the names on", `{"query":"A, B","operation":"compare"}`, `{"for":"","tools":[{"name":"A"},{"name":"B"}]}`, "/api/compare",
			skipTheRestDefaults{}, map[string]string{"tools": "A, B"}},
		{"the node's settings fill in", `{"query":"Planner","people":""}`, skipTheRestTestCost, "/api/cost",
			skipTheRestDefaults{Operation: "cost", People: 12}, map[string]string{"tool": "Planner", "people": "12"}},
		{"find takes a kind", `{"query":"for work","kind":" small-crm "}`, skipTheRestTestFound, "/api/find",
			skipTheRestDefaults{}, map[string]string{"words": "for work", "kind": "small-crm"}},
		{"an unusable team size counts as unknown", `{"query":"crm","people":-3}`, skipTheRestTestFound, "/api/find",
			skipTheRestDefaults{}, map[string]string{"words": "crm"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			helper, req, _ := mockSearchServer(t, http.StatusOK, tc.body)
			envelope := invokeEnvelopeTool(t, newSkipTheRestTool(helper, tc.defaults), tc.args)
			if msg, failed := envelope["_ERROR"]; failed {
				t.Fatalf("_ERROR = %v", msg)
			}
			if req.Method != http.MethodGet || req.URL.Path != tc.wantPath {
				t.Errorf("request = %s %s, want GET %s", req.Method, req.URL.Path, tc.wantPath)
			}
			got := map[string]string{}
			for key := range req.URL.Query() {
				got[key] = req.URL.Query().Get(key)
			}
			if !reflect.DeepEqual(got, tc.wantQuery) {
				t.Errorf("query = %v, want %v", got, tc.wantQuery)
			}
			if auth := req.Header.Get("Authorization"); auth != "" {
				t.Errorf("Authorization = %q, the API takes no key", auth)
			}
		})
	}
}

func TestSkipTheRest_FindEnvelope(t *testing.T) {
	t.Parallel()
	helper, _, _ := mockSearchServer(t, http.StatusOK, skipTheRestTestFound)
	envelope := invokeEnvelopeTool(t, newSkipTheRestTool(helper, skipTheRestDefaults{}), `{"query":"booking","people":6}`)

	if want := "Of 20 booking tools here 2 fit 6 people. Take Square: it is free for 6 people."; envelope["says"] != want {
		t.Errorf("says = %v, want %q", envelope["says"], want)
	}
	if want := []any{"Tidy", "Cal"}; !reflect.DeepEqual(envelope["also_fit"], want) {
		t.Errorf("also_fit = %v, want %v", envelope["also_fit"], want)
	}
	tools, _ := envelope["tools"].([]any)
	if len(tools) != 2 {
		t.Fatalf("tools = %#v, want 2", envelope["tools"])
	}
	first, _ := tools[0].(map[string]any)
	if first["name"] != "Square" || first["costs"] == nil {
		t.Errorf("tool 0 = %#v", first)
	}
	if _, kept := first["checks"]; kept {
		t.Error("the count of checks must not reach the model; only what a buyer compares does")
	}
}

func TestSkipTheRest_AnAnswerInWordsAloneIsNoError(t *testing.T) {
	t.Parallel()
	helper, _, _ := mockSearchServer(t, http.StatusOK, `{"says":"We only look things up."}`)
	tool := newSkipTheRestTool(helper, skipTheRestDefaults{})
	envelope := invokeEnvelopeTool(t, tool, `{"query":"make coffee"}`)

	outputs := tool.BuildComponentOutputs(envelope)
	if outputs["formalized_content"] != "We only look things up." {
		t.Errorf("formalized_content = %q", outputs["formalized_content"])
	}
	if found, _ := outputs["json"].([]any); len(found) != 0 {
		t.Errorf("json = %#v, want no tools", outputs["json"])
	}
}

func TestSkipTheRest_KindsToChooseFromAreKept(t *testing.T) {
	t.Parallel()
	helper, _, _ := mockSearchServer(t, http.StatusOK, `{"says":"Ask again with a kind.","kinds":[
		{"kind":"small-crm","name":"CRM for small teams","is":"Keep every customer in one place.","tools":20},
		{"kind":"help-desk"},{"name":"no value to ask with"}]}`)
	tool := newSkipTheRestTool(helper, skipTheRestDefaults{})
	envelope := invokeEnvelopeTool(t, tool, `{"query":"something for work"}`)

	want := []any{
		map[string]any{"kind": "small-crm", "name": "CRM for small teams"},
		map[string]any{"kind": "help-desk", "name": ""},
	}
	if !reflect.DeepEqual(envelope["kinds"], want) {
		t.Errorf("kinds = %#v, want %#v", envelope["kinds"], want)
	}
	content := tool.BuildComponentOutputs(envelope)["formalized_content"]
	if wantText := "Ask again with a kind.\nKinds: small-crm (CRM for small teams); help-desk"; content != wantText {
		t.Errorf("formalized_content = %q, want %q", content, wantText)
	}
}

func TestSkipTheRest_ErrorsReachTheModel(t *testing.T) {
	t.Parallel()
	runEnvelopeErrorCases(t, func(helper *HTTPHelper) einotool.InvokableTool {
		return newSkipTheRestTool(helper, skipTheRestDefaults{})
	}, []envelopeErrorCase{
		{"no query", `{"people":5}`, `{}`, "query is required", http.StatusOK, 0},
		{"unknown operation", `{"query":"x","operation":"buy"}`, `{}`, `operation "buy" is not supported`, http.StatusOK, 0},
		{"bad arguments", `{"query":`, `{}`, "parse arguments", http.StatusOK, 0},
		{"unknown tool", `{"query":"nope","operation":"cost"}`, `{"error":"We don't have nope."}`,
			"upstream returned 404: We don't have nope.", http.StatusNotFound, 1},
		{"rate limited", `{"query":"crm"}`, `not json`, "upstream returned 429", http.StatusTooManyRequests, 1},
		{"no JSON", `{"query":"crm"}`, `<html>`, "decode response", http.StatusOK, 1},
		{"another shape", `{"query":"crm"}`, `{"results":[]}`, "holds no tools", http.StatusOK, 1},
		{"an empty cost", `{"query":"Planner","operation":"cost"}`, `{}`, "holds no tools", http.StatusOK, 1},
		{"a null cost", `{"query":"Planner","operation":"cost"}`, `null`, "holds no tools", http.StatusOK, 1},
	})
}

func TestSkipTheRest_References(t *testing.T) {
	t.Parallel()
	helper, _, _ := mockSearchServer(t, http.StatusOK, skipTheRestTestFound)
	tool := newSkipTheRestTool(helper, skipTheRestDefaults{})
	envelope := invokeEnvelopeTool(t, tool, `{"query":"booking"}`)

	chunks, docAggs := tool.BuildReferences(t.Context(), envelope)
	if len(chunks) != 2 || docAggs[0]["doc_name"] != "Square" || chunks[0]["url"] != "https://skiptherest.com/tools/square?people=6" {
		t.Fatalf("chunks = %#v, docs = %#v", chunks, docAggs)
	}
	assertReferenceContains(t, chunks[0], "Price: free", "Lacks: Money back; Poll for a date",
		"Price seen at: https://square.example/pricing (seen 2026-12-24)")
	assertReferenceContains(t, chunks[1], "Fits: not certain")
	if second, _ := chunks[1]["content"].(string); strings.Contains(second, "Price seen at") {
		t.Errorf("chunk 1 names a source it doesn't have:\n%s", second)
	}

	rendered, _ := tool.BuildComponentOutputs(envelope)["formalized_content"].(string)
	if !strings.Contains(rendered, "Take Square: it is free for 6 people.\n") || !strings.Contains(rendered, "├── Title: Super\n") {
		t.Errorf("formalized_content lacks the answer or a reference:\n%s", rendered)
	}
}

func TestSkipTheRest_CostReference(t *testing.T) {
	t.Parallel()
	helper, _, _ := mockSearchServer(t, http.StatusOK, skipTheRestTestCost)
	tool := newSkipTheRestTool(helper, skipTheRestDefaults{Operation: "cost"})
	chunks, _ := tool.BuildReferences(t.Context(), invokeEnvelopeTool(t, tool, `{"query":"Planner","people":5}`))
	if len(chunks) != 1 {
		t.Fatalf("got %d chunks, want 1", len(chunks))
	}
	assertReferenceContains(t, chunks[0], "Price for: 5 people", "Price: $60 a month", "Plan: Standard",
		"Other team sizes: 1 person: free; 20 people: $240 a month")
}

func TestSkipTheRest_ComparedToolsKeepTheTeamSize(t *testing.T) {
	t.Parallel()
	helper, _, _ := mockSearchServer(t, http.StatusOK, `{"for":"6 people","tools":[{"name":"A"},{"name":"B","for":"2 people"}]}`)
	tool := newSkipTheRestTool(helper, skipTheRestDefaults{Operation: "compare"})
	chunks, _ := tool.BuildReferences(t.Context(), invokeEnvelopeTool(t, tool, `{"query":"A, B"}`))
	if len(chunks) != 2 {
		t.Fatalf("got %d chunks, want 2", len(chunks))
	}
	assertReferenceContains(t, chunks[0], "Price for: 6 people")
	assertReferenceContains(t, chunks[1], "Price for: 2 people")
}

func TestSkipTheRest_BuildByName(t *testing.T) {
	t.Parallel()
	built, err := BuildByName("SkipTheRest", map[string]any{"operation": "compare", "people": float64(5), "query": "{sys.query}"})
	if err != nil {
		t.Fatalf("BuildByName: %v", err)
	}
	if got := built.(*SkipTheRestTool).defaults; got != (skipTheRestDefaults{Operation: "compare", People: 5}) {
		t.Errorf("defaults = %+v", got)
	}
	assertBuildByNameRejects(t, "skip_the_rest", []map[string]any{
		{"operation": "buy"}, {"operation": 1}, {"people": float64(-1)}, {"people": 2.5},
	})
}

func TestSkipTheRest_Info(t *testing.T) {
	t.Parallel()
	info, err := NewSkipTheRestTool().Info(t.Context())
	if err != nil {
		t.Fatalf("Info: %v", err)
	}
	props := assertSearchToolSchema(t, info, skipTheRestToolName, []string{"kind", "operation", "people", "query"}, []string{"query"})
	if props["people"].Type != "integer" {
		t.Errorf("people type = %q, want integer", props["people"].Type)
	}
	if got := props["operation"].Enum; !slices.Equal(got, skipTheRestOperations) {
		t.Errorf("operation enum = %v, want %v (tag order must match skipTheRestOperations)", got, skipTheRestOperations)
	}
}

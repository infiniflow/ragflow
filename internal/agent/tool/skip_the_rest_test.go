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
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
)

// skipTheRestTestServer records the last request and answers with the given
// status and body.
func skipTheRestTestServer(t *testing.T, status int, respBody string) (*HTTPHelper, *http.Request, *atomic.Int32) {
	t.Helper()
	var gotReq http.Request
	calls := &atomic.Int32{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		gotReq = *r.Clone(r.Context())
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(respBody))
	}))
	t.Cleanup(srv.Close)
	helper := NewHTTPHelper().WithClient(&http.Client{Transport: rewriteHostTransport(srv.URL)})
	return helper, &gotReq, calls
}

func runSkipTheRest(t *testing.T, tool *SkipTheRestTool, args string) map[string]any {
	t.Helper()
	out, err := tool.InvokableRun(t.Context(), args)
	if err != nil {
		t.Fatalf("Go error %v: recoverable errors must go back to the model", err)
	}
	var envelope map[string]any
	if err := json.Unmarshal([]byte(out), &envelope); err != nil {
		t.Fatalf("decode envelope %q: %v", out, err)
	}
	return envelope
}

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
			helper, req, _ := skipTheRestTestServer(t, http.StatusOK, tc.body)
			envelope := runSkipTheRest(t, newSkipTheRestTool(helper, tc.defaults), tc.args)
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
	helper, _, _ := skipTheRestTestServer(t, http.StatusOK, skipTheRestTestFound)
	envelope := runSkipTheRest(t, newSkipTheRestTool(helper, skipTheRestDefaults{}), `{"query":"booking","people":6}`)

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
	helper, _, _ := skipTheRestTestServer(t, http.StatusOK, `{"says":"We only look things up."}`)
	tool := newSkipTheRestTool(helper, skipTheRestDefaults{})
	envelope := runSkipTheRest(t, tool, `{"query":"make coffee"}`)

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
	helper, _, _ := skipTheRestTestServer(t, http.StatusOK, `{"says":"Ask again with a kind.","kinds":[
		{"kind":"small-crm","name":"CRM for small teams","is":"Keep every customer in one place.","tools":20},
		{"kind":"help-desk"},{"name":"no value to ask with"}]}`)
	tool := newSkipTheRestTool(helper, skipTheRestDefaults{})
	envelope := runSkipTheRest(t, tool, `{"query":"something for work"}`)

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
	cases := []struct {
		name, args, body, wantErr string
		status                    int
		wantCalls                 int32
	}{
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
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			helper, _, calls := skipTheRestTestServer(t, tc.status, tc.body)
			envelope := runSkipTheRest(t, newSkipTheRestTool(helper, skipTheRestDefaults{}), tc.args)
			if got, _ := envelope["_ERROR"].(string); !strings.Contains(got, tc.wantErr) {
				t.Errorf("_ERROR = %q, want it to contain %q", got, tc.wantErr)
			}
			if got := calls.Load(); got != tc.wantCalls {
				t.Errorf("upstream calls = %d, want %d", got, tc.wantCalls)
			}
		})
	}
}

func TestSkipTheRest_ReferencesAndOutputs(t *testing.T) {
	t.Parallel()
	helper, _, _ := skipTheRestTestServer(t, http.StatusOK, skipTheRestTestFound)
	tool := newSkipTheRestTool(helper, skipTheRestDefaults{})
	envelope := runSkipTheRest(t, tool, `{"query":"booking"}`)

	chunks, docAggs := tool.BuildReferences(t.Context(), envelope)
	if len(chunks) != 2 || len(docAggs) != 2 {
		t.Fatalf("got %d chunks / %d docs, want 2 / 2", len(chunks), len(docAggs))
	}
	if chunks[0]["url"] != "https://skiptherest.com/tools/square?people=6" || docAggs[0]["doc_name"] != "Square" {
		t.Errorf("chunk 0 = %#v / %#v", chunks[0], docAggs[0])
	}
	first, _ := chunks[0]["content"].(string)
	for _, want := range []string{
		"Price: free",
		"Price seen at: https://square.example/pricing (seen 2026-12-24)",
		"Lacks: Money back; Poll for a date",
	} {
		if !strings.Contains(first, want) {
			t.Errorf("chunk 0 content missing %q:\n%s", want, first)
		}
	}
	second, _ := chunks[1]["content"].(string)
	if !strings.Contains(second, "Fits: not certain") || strings.Contains(second, "Price seen at") {
		t.Errorf("chunk 1 content = %q, want a doubt and no source", second)
	}

	rendered, _ := tool.BuildComponentOutputs(envelope)["formalized_content"].(string)
	for _, want := range []string{
		"Take Square: it is free for 6 people.",
		"├── Title: Super",
		"├── URL: https://skiptherest.com/tools/square?people=6",
	} {
		if !strings.Contains(rendered, want) {
			t.Errorf("formalized_content missing %q:\n%s", want, rendered)
		}
	}
}

func TestSkipTheRest_CostReference(t *testing.T) {
	t.Parallel()
	helper, _, _ := skipTheRestTestServer(t, http.StatusOK, skipTheRestTestCost)
	tool := newSkipTheRestTool(helper, skipTheRestDefaults{Operation: "cost"})
	chunks, _ := tool.BuildReferences(t.Context(), runSkipTheRest(t, tool, `{"query":"Planner","people":5}`))
	if len(chunks) != 1 {
		t.Fatalf("got %d chunks, want 1", len(chunks))
	}
	content, _ := chunks[0]["content"].(string)
	for _, want := range []string{
		"Price for: 5 people",
		"Price: $60 a month",
		"Plan: Standard",
		"Other team sizes: 1 person: free; 20 people: $240 a month",
	} {
		if !strings.Contains(content, want) {
			t.Errorf("content missing %q:\n%s", want, content)
		}
	}
}

func TestSkipTheRest_BuildByName(t *testing.T) {
	t.Parallel()
	built, err := BuildByName("SkipTheRest", map[string]any{
		"operation": "compare", "people": float64(5), "query": "{sys.query}", "outputs": map[string]any{},
	})
	if err != nil {
		t.Fatalf("BuildByName: %v", err)
	}
	tool, ok := built.(*SkipTheRestTool)
	if !ok {
		t.Fatalf("built %T, want *SkipTheRestTool", built)
	}
	if tool.defaults != (skipTheRestDefaults{Operation: "compare", People: 5}) {
		t.Errorf("defaults = %+v", tool.defaults)
	}
	for name, params := range map[string]map[string]any{
		"unknown operation":    {"operation": "buy"},
		"operation not string": {"operation": 1},
		"negative people":      {"people": float64(-1)},
		"fractional people":    {"people": 2.5},
	} {
		if _, err := BuildByName("skip_the_rest", params); err == nil {
			t.Errorf("%s: expected a config error", name)
		}
	}
}

func TestSkipTheRest_Info(t *testing.T) {
	t.Parallel()
	info, err := NewSkipTheRestTool().Info(t.Context())
	if err != nil {
		t.Fatalf("Info: %v", err)
	}
	if info.Name != skipTheRestToolName || info.Desc != skipTheRestToolDescription {
		t.Errorf("Info = %q, %q", info.Name, info.Desc)
	}
	params, err := info.ParamsOneOf.ToJSONSchema()
	if err != nil {
		t.Fatalf("Info schema: %v", err)
	}
	encoded, err := json.Marshal(params)
	if err != nil {
		t.Fatalf("marshal Info schema: %v", err)
	}
	var decoded struct {
		Properties map[string]struct {
			Type string   `json:"type"`
			Enum []string `json:"enum"`
		} `json:"properties"`
		Required []string `json:"required"`
	}
	if err = json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatalf("decode Info schema: %v", err)
	}
	if len(decoded.Properties) != 4 || decoded.Properties["query"].Type != "string" || decoded.Properties["people"].Type != "integer" {
		t.Errorf("properties = %+v", decoded.Properties)
	}
	if want := []string{"query"}; !reflect.DeepEqual(decoded.Required, want) {
		t.Errorf("required = %v, want %v", decoded.Required, want)
	}
	if got := decoded.Properties["operation"].Enum; !reflect.DeepEqual(got, skipTheRestOperations) {
		t.Errorf("operation enum = %v, want %v (tag order must match skipTheRestOperations)", got, skipTheRestOperations)
	}
}

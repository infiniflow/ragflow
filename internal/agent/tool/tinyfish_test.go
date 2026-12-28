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
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"ragflow/internal/agent/runtime"
)

// tinyFishSearchTestServer records the last request and answers with the
// given status and body.
func tinyFishSearchTestServer(t *testing.T, status int, respBody string) (*HTTPHelper, *http.Request, *atomic.Int32) {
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

func decodeTinyFishSearchEnvelope(t *testing.T, out string) tinyFishSearchEnvelope {
	t.Helper()
	var env tinyFishSearchEnvelope
	if err := json.Unmarshal([]byte(out), &env); err != nil {
		t.Fatalf("decode envelope %q: %v", out, err)
	}
	return env
}

func TestTinyFishSearch_Info(t *testing.T) {
	t.Parallel()
	info, err := NewTinyFishSearchTool().Info(t.Context())
	if err != nil {
		t.Fatalf("Info: %v", err)
	}
	if info.Name != "tinyfish_search" {
		t.Errorf("Name = %q, want tinyfish_search", info.Name)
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
	// The API key is node configuration and must never reach the model.
	if got := slices.Sorted(maps.Keys(decoded.Properties)); !slices.Equal(got, []string{"domain_type", "max_results", "query"}) {
		t.Errorf("properties = %v", got)
	}
	if !slices.Equal(decoded.Required, []string{"query"}) {
		t.Errorf("required = %v, want [query]", decoded.Required)
	}
	if got := decoded.Properties["max_results"].Type; got != "integer" {
		t.Errorf("max_results type = %q, want integer", got)
	}
	if got := decoded.Properties["domain_type"].Enum; !slices.Equal(got, tinyFishSearchDomainTypeValues) {
		t.Errorf("domain_type enum = %v, want %v", got, tinyFishSearchDomainTypeValues)
	}
}

func TestTinyFishSearch_BuildRequest(t *testing.T) {
	t.Parallel()
	helper, req, _ := tinyFishSearchTestServer(t, http.StatusOK, `{"results":[]}`)
	tool := newTinyFishSearchTool(helper, " tf-test ", tinyFishSearchDefaults{DomainType: "web", Location: "DE", Language: "de", TopN: 5})

	out, err := tool.InvokableRun(t.Context(), `{"query":" ragflow go ","domain_type":"News"}`)
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	if env := decodeTinyFishSearchEnvelope(t, out); env.Error != "" {
		t.Fatalf("unexpected _ERROR %q", env.Error)
	}
	if req.Method != http.MethodGet || (req.URL.Path != "" && req.URL.Path != "/") {
		t.Errorf("request = %s %s, want GET /", req.Method, req.URL.Path)
	}
	if got := req.Header.Get("X-API-Key"); got != "tf-test" {
		t.Errorf("X-API-Key = %q, want trimmed key", got)
	}
	if got := req.Header.Get("X-TF-Client-Name"); got != "ragflow" {
		t.Errorf("X-TF-Client-Name = %q, want ragflow", got)
	}
	if strings.Contains(req.URL.RawQuery, "tf-test") {
		t.Errorf("query string %q carries the API key", req.URL.RawQuery)
	}
	params := req.URL.Query()
	want := map[string]string{
		"query":       "ragflow go",
		"domain_type": "news",
		"location":    "DE",
		"language":    "de",
	}
	for key, value := range want {
		if got := params.Get(key); got != value {
			t.Errorf("%s = %q, want %q", key, got, value)
		}
	}
	for _, key := range []string{"page", "max_results"} {
		if _, ok := params[key]; ok {
			t.Errorf("%s sent: %q", key, params.Get(key))
		}
	}
}

func TestTinyFishSearch_DefaultsOmitOptionalParams(t *testing.T) {
	t.Parallel()
	helper, req, _ := tinyFishSearchTestServer(t, http.StatusOK, `{"results":[]}`)
	tool := newTinyFishSearchTool(helper, "key", tinyFishSearchDefaults{})

	if _, err := tool.InvokableRun(t.Context(), `{"query":"q"}`); err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	params := req.URL.Query()
	for _, key := range []string{"domain_type", "location", "language"} {
		if _, ok := params[key]; ok {
			t.Errorf("%s sent for the default: %q", key, params.Get(key))
		}
	}
}

func TestTinyFishSearch_MaxResultsArg(t *testing.T) {
	t.Parallel()
	cases := []struct {
		value any
		want  int
	}{
		{nil, 7},          // not given: node Top N
		{"", 7},           // blank: node Top N
		{"lots", 7},       // unparseable: node Top N
		{float64(3), 3},   // model's value wins
		{"4", 4},          // numeric string
		{float64(0), 1},   // clamped low
		{float64(99), 10}, // clamped to the max
	}
	for _, tc := range cases {
		if got := tinyFishSearchMaxResultsArg(tc.value, 7); got != tc.want {
			t.Errorf("tinyFishSearchMaxResultsArg(%v, 7) = %d, want %d", tc.value, got, tc.want)
		}
	}
}

func TestTinyFishSearch_TrimsResultsToMaxResults(t *testing.T) {
	t.Parallel()
	results := make([]map[string]any, 0, 10)
	for i := 0; i < 10; i++ {
		results = append(results, map[string]any{
			"position":  i + 1,
			"site_name": "example.com",
			"title":     fmt.Sprintf("r%d", i),
			"url":       fmt.Sprintf("https://example.com/%d", i),
			"snippet":   "s",
			"date":      "2026-11-18",
		})
	}
	payload, err := json.Marshal(map[string]any{"query": "q", "results": results, "total_results": 10, "page": 0})
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	helper, _, _ := tinyFishSearchTestServer(t, http.StatusOK, string(payload))
	tool := newTinyFishSearchTool(helper, "key", tinyFishSearchDefaults{TopN: 5})

	out, err := tool.InvokableRun(t.Context(), `{"query":"q","max_results":3}`)
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	env := decodeTinyFishSearchEnvelope(t, out)
	if len(env.Results) != 3 {
		t.Fatalf("results = %d, want 3", len(env.Results))
	}
	if env.Results[0]["url"] != "https://example.com/0" || env.Results[0]["date"] != "2026-11-18" {
		t.Errorf("results[0] = %#v, want the upstream fields kept", env.Results[0])
	}

	out, err = tool.InvokableRun(t.Context(), `{"query":"q"}`)
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	if env := decodeTinyFishSearchEnvelope(t, out); len(env.Results) != 5 {
		t.Fatalf("results = %d, want the node Top N of 5", len(env.Results))
	}
}

func TestTinyFishSearch_EmptyQuerySkipsRequest(t *testing.T) {
	t.Parallel()
	helper, _, calls := tinyFishSearchTestServer(t, http.StatusOK, `{"results":[{"title":"x"}]}`)
	tool := newTinyFishSearchTool(helper, "key", tinyFishSearchDefaults{})

	out, err := tool.InvokableRun(t.Context(), `{"query":"   "}`)
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	env := decodeTinyFishSearchEnvelope(t, out)
	if env.Error != "" || len(env.Results) != 0 {
		t.Fatalf("envelope = %#v, want empty results", env)
	}
	if calls.Load() != 0 {
		t.Errorf("upstream calls = %d, want 0", calls.Load())
	}
}

func TestTinyFishSearch_InvalidArgsSkipRequest(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		apiKey string
		args   string
		want   string
	}{
		"missing key":         {apiKey: "  ", args: `{"query":"q"}`, want: "tinyfish: api_key is required"},
		"unknown domain type": {apiKey: "key", args: `{"query":"q","domain_type":"images"}`, want: "tinyfish: domain_type must be one of"},
		"query too long":      {apiKey: "key", args: `{"query":"` + strings.Repeat("é", 2001) + `"}`, want: "tinyfish: query must be at most 2000 characters"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			helper, _, calls := tinyFishSearchTestServer(t, http.StatusOK, `{"results":[]}`)
			tool := newTinyFishSearchTool(helper, tc.apiKey, tinyFishSearchDefaults{})

			out, err := tool.InvokableRun(t.Context(), tc.args)
			if err != nil {
				t.Fatalf("InvokableRun: %v", err)
			}
			if env := decodeTinyFishSearchEnvelope(t, out); !strings.HasPrefix(env.Error, tc.want) {
				t.Fatalf("_ERROR = %q, want prefix %q", env.Error, tc.want)
			}
			if calls.Load() != 0 {
				t.Errorf("upstream calls = %d, want 0", calls.Load())
			}
		})
	}
}

func TestTinyFishSearch_UpstreamErrorBecomesEnvelope(t *testing.T) {
	t.Parallel()
	cases := []struct {
		status int
		want   string
	}{
		{http.StatusUnauthorized, "tinyfish: authentication failed (401); update the node's api_key"},
		{http.StatusPaymentRequired, "tinyfish: upstream returned 402 (INSUFFICIENT_CREDITS); check the TinyFish account"},
		{http.StatusTooManyRequests, "tinyfish: upstream returned 429 (RATE_LIMIT_EXCEEDED); retry later"},
		{http.StatusBadRequest, "tinyfish: request rejected (400); check the query and the node's location and language"},
	}
	for _, tc := range cases {
		t.Run(http.StatusText(tc.status), func(t *testing.T) {
			t.Parallel()
			helper, _, _ := tinyFishSearchTestServer(t, tc.status, `{"error":"upstream-body-marker"}`)
			tool := newTinyFishSearchTool(helper, "key", tinyFishSearchDefaults{})

			out, err := tool.InvokableRun(t.Context(), `{"query":"q"}`)
			if err != nil {
				t.Fatalf("InvokableRun: %v", err)
			}
			env := decodeTinyFishSearchEnvelope(t, out)
			if env.Error != tc.want {
				t.Fatalf("_ERROR = %q, want %q", env.Error, tc.want)
			}
			if strings.Contains(out, "upstream-body-marker") {
				t.Fatalf("output %q echoes the upstream body", out)
			}
		})
	}
}

func TestTinyFishSearch_ComponentOutputsAndReferences(t *testing.T) {
	t.Parallel()
	tool := NewTinyFishSearchTool()
	envelope := map[string]any{
		"results": []any{
			map[string]any{"title": "RAGFlow", "url": "https://ragflow.io", "snippet": "RAG  engine\n"},
			map[string]any{"title": "Blank", "url": "https://example.com/blank", "snippet": "   "},
		},
	}

	outputs := tool.BuildComponentOutputs(envelope)
	if _, ok := outputs["json"]; !ok {
		t.Fatalf("outputs missing json: %#v", outputs)
	}
	formalized, _ := outputs["formalized_content"].(string)
	if !strings.Contains(formalized, "https://ragflow.io") || !strings.Contains(formalized, "RAG engine") {
		t.Fatalf("formalized_content = %q, want the usable hit", formalized)
	}

	chunks, docAggs := tool.BuildReferences(t.Context(), envelope)
	if len(chunks) != 1 || len(docAggs) != 1 {
		t.Fatalf("references = %d chunks / %d docAggs, want 1/1 (blank snippet dropped)", len(chunks), len(docAggs))
	}
	if chunks[0]["url"] != "https://ragflow.io" || chunks[0]["document_name"] != "RAGFlow" {
		t.Errorf("chunk = %#v", chunks[0])
	}
	form := tool.ComponentSpec().InputForm
	if _, ok := form["query"]; !ok {
		t.Errorf("InputForm missing query: %#v", form)
	}
}

// A 5xx is retried by HTTPHelper (GET is idempotent); the final failure still
// comes back as an _ERROR envelope, never a Go error, and carries no key.
func TestTinyFishSearch_ServerErrorRetriedThenEnvelope(t *testing.T) {
	t.Parallel()
	helper, _, calls := tinyFishSearchTestServer(t, http.StatusServiceUnavailable, `{"error":"busy"}`)
	tool := newTinyFishSearchTool(helper, "secret-key", tinyFishSearchDefaults{})

	out, err := tool.InvokableRun(t.Context(), `{"query":"q"}`)
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	env := decodeTinyFishSearchEnvelope(t, out)
	if !strings.HasPrefix(env.Error, "tinyfish: ") || !strings.Contains(env.Error, "503") {
		t.Fatalf("_ERROR = %q, want a tinyfish 503 message", env.Error)
	}
	if strings.Contains(out, "secret-key") {
		t.Fatalf("output %q carries the API key", out)
	}
	if got := calls.Load(); got != 3 {
		t.Errorf("upstream calls = %d, want 3 (HTTPHelper default attempts)", got)
	}
}

func TestTinyFishSearch_NonJSONBodyBecomesEnvelope(t *testing.T) {
	t.Parallel()
	helper, _, _ := tinyFishSearchTestServer(t, http.StatusOK, `<html>gateway</html>`)
	tool := newTinyFishSearchTool(helper, "key", tinyFishSearchDefaults{})

	out, err := tool.InvokableRun(t.Context(), `{"query":"q"}`)
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	if env := decodeTinyFishSearchEnvelope(t, out); !strings.HasPrefix(env.Error, "tinyfish: decode response") {
		t.Fatalf("_ERROR = %q, want a decode error", env.Error)
	}
}

func TestTinyFishSearch_ResolveComponentInputs(t *testing.T) {
	t.Parallel()
	state := runtime.NewCanvasState("run-tinyfish", "task-tinyfish")
	state.SetSys("query", "user question")
	state.SetVar("begin", "terms", "selected terms")

	cases := []struct {
		name, ref, want string
	}{
		{"system variable", "sys.query", "user question"},
		{"component output", "begin@terms", "selected terms"},
		{"braced template", "{begin@terms} news", "selected terms news"},
		{"unset variable", "begin@missing", ""},
		{"literal text", "release notes", "release notes"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tool := newTinyFishSearchTool(nil, "key", tinyFishSearchDefaults{Query: tc.ref})
			// An upstream output named like the selection must not shadow it.
			inputs := map[string]any{"query": "incoming", "other": "kept", tc.ref: "upstream output"}
			got, err := tool.ResolveComponentInputs(runtime.WithState(t.Context(), state), inputs)
			if err != nil {
				t.Fatalf("ResolveComponentInputs: %v", err)
			}
			if got["query"] != tc.want || got["other"] != "kept" {
				t.Fatalf("inputs = %#v, want query %q and other kept", got, tc.want)
			}
			if inputs["query"] != "incoming" {
				t.Fatalf("caller inputs were mutated: %#v", inputs)
			}
		})
	}
}

// Single-component debug submits the selected variable under its own name.
func TestTinyFishSearch_ResolveComponentInputsUsesDebugInput(t *testing.T) {
	t.Parallel()
	ctx := runtime.WithComponentDebug(runtime.WithState(t.Context(), runtime.NewCanvasState("debug", "debug-task")))
	selected := newTinyFishSearchTool(nil, "key", tinyFishSearchDefaults{Query: "env.topic"})
	if got, _ := selected.ResolveComponentInputs(ctx, map[string]any{"env.topic": "typed in debug"}); got["query"] != "typed in debug" {
		t.Fatalf("selected variable: inputs = %#v, want the debug value", got)
	}
	literal := newTinyFishSearchTool(nil, "key", tinyFishSearchDefaults{Query: "release notes"})
	if got, _ := literal.ResolveComponentInputs(ctx, map[string]any{"query": "typed in debug"}); got["query"] != "typed in debug" {
		t.Fatalf("literal Query: inputs = %#v, want the debug value", got)
	}
	for ref, want := range map[string]string{"": "query", "sys.query": "sys.query", "begin@terms": "begin@terms", "release notes": "query"} {
		form := newTinyFishSearchTool(nil, "key", tinyFishSearchDefaults{Query: ref}).ComponentSpec().InputForm
		if _, ok := form[want]; !ok {
			t.Errorf("Query %q: InputForm = %#v, want key %q", ref, form, want)
		}
	}
}

func TestTinyFishSearch_ResolveComponentInputsKeepsInputsWithoutSelection(t *testing.T) {
	t.Parallel()
	inputs := map[string]any{"query": "incoming"}
	unset := newTinyFishSearchTool(nil, "key", tinyFishSearchDefaults{})
	if got, _ := unset.ResolveComponentInputs(runtime.WithState(t.Context(), runtime.NewCanvasState("r", "t")), inputs); got["query"] != "incoming" {
		t.Fatalf("no selection: inputs = %#v", got)
	}
	selected := newTinyFishSearchTool(nil, "key", tinyFishSearchDefaults{Query: "sys.query"})
	if got, _ := selected.ResolveComponentInputs(t.Context(), inputs); got["query"] != "incoming" {
		t.Fatalf("no canvas state: inputs = %#v", got)
	}
}

// An Agent tool call goes straight to InvokableRun, so the model's query wins
// over the node's saved selection.
func TestTinyFishSearch_AgentCallKeepsModelQuery(t *testing.T) {
	t.Parallel()
	helper, req, _ := tinyFishSearchTestServer(t, http.StatusOK, `{"results":[]}`)
	built, err := BuildByName("tinyfish", map[string]any{"api_key": "key", "query": "begin@terms"})
	if err != nil {
		t.Fatalf("BuildByName: %v", err)
	}
	tool := built.(*TinyFishSearchTool)
	tool.helper = helper
	state := runtime.NewCanvasState("run-tinyfish", "task-tinyfish")
	state.SetVar("begin", "terms", "selected terms")
	if _, err := tool.InvokableRun(runtime.WithState(t.Context(), state), `{"query":"model query"}`); err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	if got := req.URL.Query().Get("query"); got != "model query" {
		t.Fatalf("searched %q, want the model query", got)
	}
}

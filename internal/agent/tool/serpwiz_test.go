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

func serpWizTestServer(t *testing.T, status int, respBody string) (*HTTPHelper, *http.Request, *atomic.Int32) {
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

func decodeSerpWizEnvelope(t *testing.T, out string) serpWizEnvelope {
	t.Helper()
	var env serpWizEnvelope
	if err := json.Unmarshal([]byte(out), &env); err != nil {
		t.Fatalf("decode envelope %q: %v", out, err)
	}
	return env
}

func TestSerpWiz_Info(t *testing.T) {
	t.Parallel()
	info, err := NewSerpWizTool().Info(t.Context())
	if err != nil {
		t.Fatalf("Info: %v", err)
	}
	if info.Name != "serpwiz_search" {
		t.Errorf("Name = %q, want serpwiz_search", info.Name)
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
	// The API key, country, and language are node settings and must never reach the model.
	if got := slices.Sorted(maps.Keys(decoded.Properties)); !slices.Equal(got, []string{"max_results", "page", "query", "time_period"}) {
		t.Errorf("properties = %v", got)
	}
	if !slices.Equal(decoded.Required, []string{"query"}) {
		t.Errorf("required = %v, want [query]", decoded.Required)
	}
	if got := decoded.Properties["max_results"].Type; got != "integer" {
		t.Errorf("max_results type = %q, want integer", got)
	}
	if got := decoded.Properties["page"].Type; got != "integer" {
		t.Errorf("page type = %q, want integer", got)
	}
	if got := decoded.Properties["time_period"].Enum; !slices.Equal(got, serpWizTimePeriodValues) {
		t.Errorf("time_period enum = %v, want %v", got, serpWizTimePeriodValues)
	}
}

func TestSerpWiz_BuildRequest(t *testing.T) {
	t.Parallel()
	helper, req, _ := serpWizTestServer(t, http.StatusOK, `{"results":[]}`)
	tool := newSerpWizTool(helper, " sw_live_test ", serpWizDefaults{TimePeriod: "last_year", Country: "de", Language: "de", TopN: 5})

	out, err := tool.InvokableRun(t.Context(), `{"query":" ragflow go ","time_period":"last_month","page":2}`)
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	if env := decodeSerpWizEnvelope(t, out); env.Error != "" {
		t.Fatalf("unexpected _ERROR %q", env.Error)
	}
	if req.Method != http.MethodGet || req.URL.Path != "/v1/google/search" {
		t.Errorf("request = %s %s, want GET /v1/google/search", req.Method, req.URL.Path)
	}
	if got := req.Header.Get("X-API-Key"); got != "sw_live_test" {
		t.Errorf("X-API-Key = %q, want trimmed key", got)
	}
	if strings.Contains(req.URL.RawQuery, "sw_live_test") {
		t.Errorf("query string %q carries the API key", req.URL.RawQuery)
	}
	params := req.URL.Query()
	want := map[string]string{
		"q":    "ragflow go",
		"gl":   "de",
		"hl":   "de",
		"tbs":  "qdr:m",
		"page": "2",
	}
	for key, value := range want {
		if got := params.Get(key); got != value {
			t.Errorf("%s = %q, want %q", key, got, value)
		}
	}
}

func TestSerpWiz_DefaultsOmitOptionalParams(t *testing.T) {
	t.Parallel()
	helper, req, _ := serpWizTestServer(t, http.StatusOK, `{"results":[]}`)
	tool := newSerpWizTool(helper, "key", serpWizDefaults{})

	if _, err := tool.InvokableRun(t.Context(), `{"query":"q"}`); err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	params := req.URL.Query()
	for _, key := range []string{"gl", "hl", "tbs", "page"} {
		if _, ok := params[key]; ok {
			t.Errorf("%s sent for the default: %q", key, params.Get(key))
		}
	}
}

func TestSerpWiz_ClampedIntArg(t *testing.T) {
	t.Parallel()
	cases := []struct {
		value any
		want  int
	}{
		{nil, 7},
		{"", 7},
		{"lots", 7},
		{float64(3), 3},
		{"4", 4},
		{float64(0), 1},
		{float64(99), 10},
	}
	for _, tc := range cases {
		if got := serpWizClampedIntArg(tc.value, 7, 1, serpWizMaxResults); got != tc.want {
			t.Errorf("serpWizClampedIntArg(%v, 7, 1, 10) = %d, want %d", tc.value, got, tc.want)
		}
	}
}

func TestSerpWiz_TrimsResultsToMaxResults(t *testing.T) {
	t.Parallel()
	results := make([]map[string]any, 0, 10)
	for i := 0; i < 10; i++ {
		results = append(results, map[string]any{
			"position":    i + 1,
			"title":       fmt.Sprintf("r%d", i),
			"url":         fmt.Sprintf("https://example.com/%d", i),
			"description": "d",
			"date":        "Dec 1, 2026",
		})
	}
	payload, err := json.Marshal(map[string]any{"results": results})
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	helper, _, _ := serpWizTestServer(t, http.StatusOK, string(payload))
	tool := newSerpWizTool(helper, "key", serpWizDefaults{TopN: 5})

	out, err := tool.InvokableRun(t.Context(), `{"query":"q","max_results":3}`)
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	env := decodeSerpWizEnvelope(t, out)
	if len(env.Results) != 3 {
		t.Fatalf("results = %d, want 3", len(env.Results))
	}
	if env.Results[0]["url"] != "https://example.com/0" || env.Results[0]["date"] != "Dec 1, 2026" {
		t.Errorf("results[0] = %#v, want upstream fields kept", env.Results[0])
	}
}

func TestSerpWiz_EmptyQuerySkipsRequest(t *testing.T) {
	t.Parallel()
	helper, _, calls := serpWizTestServer(t, http.StatusOK, `{"results":[{"title":"x"}]}`)
	tool := newSerpWizTool(helper, "key", serpWizDefaults{})

	out, err := tool.InvokableRun(t.Context(), `{"query":"   "}`)
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	env := decodeSerpWizEnvelope(t, out)
	if env.Error != "" || len(env.Results) != 0 {
		t.Fatalf("envelope = %#v, want empty results", env)
	}
	if calls.Load() != 0 {
		t.Errorf("upstream calls = %d, want 0", calls.Load())
	}
}

func TestSerpWiz_InvalidArgsSkipRequest(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		apiKey string
		args   string
		want   string
	}{
		"missing key":         {apiKey: "  ", args: `{"query":"q"}`, want: "serpwiz: api_key is required"},
		"unknown time period": {apiKey: "key", args: `{"query":"q","time_period":"last_decade"}`, want: "serpwiz: time_period must be one of"},
		"query too long":      {apiKey: "key", args: fmt.Sprintf(`{"query":"%s"}`, strings.Repeat("a", serpWizMaxQueryRunes+1)), want: "serpwiz: query must be at most"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			helper, _, calls := serpWizTestServer(t, http.StatusOK, `{"results":[]}`)
			tool := newSerpWizTool(helper, tc.apiKey, serpWizDefaults{})

			out, err := tool.InvokableRun(t.Context(), tc.args)
			if err != nil {
				t.Fatalf("InvokableRun: %v", err)
			}
			if env := decodeSerpWizEnvelope(t, out); !strings.HasPrefix(env.Error, tc.want) {
				t.Fatalf("_ERROR = %q, want prefix %q", env.Error, tc.want)
			}
			if calls.Load() != 0 {
				t.Errorf("upstream calls = %d, want 0", calls.Load())
			}
		})
	}
}

func TestSerpWiz_UpstreamErrorBecomesEnvelope(t *testing.T) {
	t.Parallel()
	cases := []struct {
		status int
		want   string
	}{
		{http.StatusBadRequest, "serpwiz: request rejected (400); check the query and parameters"},
		{http.StatusUnauthorized, "serpwiz: authentication failed (401); update the node's api_key"},
		{http.StatusPaymentRequired, "serpwiz: out of credits (402); top up or upgrade your SerpWiz account"},
		{http.StatusForbidden, "serpwiz: access denied (403); verify your SerpWiz account status"},
		{http.StatusTooManyRequests, "serpwiz: rate limited (429); retry later"},
		{http.StatusNotFound, "serpwiz: request failed (HTTP 404); retry later"},
		{http.StatusBadGateway, "serpwiz: search request failed; verify network access, then retry"},
	}
	for _, tc := range cases {
		t.Run(http.StatusText(tc.status), func(t *testing.T) {
			t.Parallel()
			helper, _, _ := serpWizTestServer(t, tc.status, `{"error":{"message":"upstream-body-marker"}}`)
			tool := newSerpWizTool(helper, "key", serpWizDefaults{})

			out, err := tool.InvokableRun(t.Context(), `{"query":"q"}`)
			if err != nil {
				t.Fatalf("InvokableRun: %v", err)
			}
			env := decodeSerpWizEnvelope(t, out)
			if env.Error != tc.want {
				t.Fatalf("_ERROR = %q, want %q", env.Error, tc.want)
			}
			if strings.Contains(out, "upstream-body-marker") {
				t.Fatalf("output %q echoes the upstream body", out)
			}
		})
	}
}

func TestSerpWiz_DoesNotFollowRedirects(t *testing.T) {
	t.Parallel()
	targetCalls := &atomic.Int32{}
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targetCalls.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()

	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusFound)
	}))
	defer redirector.Close()

	helper := newSerpWizHTTPHelper()
	helper.client.Transport = rewriteHostTransport(redirector.URL)
	tool := newSerpWizTool(helper, "secret-key", serpWizDefaults{})

	out, err := tool.InvokableRun(t.Context(), `{"query":"ragflow"}`)
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	if env := decodeSerpWizEnvelope(t, out); !strings.Contains(env.Error, "HTTP 302") {
		t.Fatalf("_ERROR = %q, want HTTP 302", env.Error)
	}
	if targetCalls.Load() != 0 {
		t.Fatalf("redirect target received %d calls, want 0", targetCalls.Load())
	}
}

func TestSerpWiz_ResolveComponentInputs(t *testing.T) {
	t.Parallel()
	state := runtime.NewCanvasState("run-serpwiz", "task-serpwiz")
	state.SetSys("query", "ragflow serpwiz")
	ctx := runtime.WithState(t.Context(), state)

	tool := newSerpWizTool(nil, "key", serpWizDefaults{Query: "sys.query"})
	resolved, err := tool.ResolveComponentInputs(ctx, map[string]any{"query": "upstream"})
	if err != nil {
		t.Fatalf("ResolveComponentInputs: %v", err)
	}
	if resolved["query"] != "ragflow serpwiz" {
		t.Fatalf("resolved query = %#v, want ragflow serpwiz", resolved["query"])
	}
	form := tool.ComponentSpec().InputForm
	if _, ok := form["sys.query"]; !ok {
		t.Fatalf("InputForm missing sys.query key: %#v", form)
	}
}

func TestSerpWiz_ComponentOutputsAndReferences(t *testing.T) {
	t.Parallel()
	tool := NewSerpWizTool()
	envelope := map[string]any{
		"results": []any{
			map[string]any{"title": "RAGFlow", "url": "https://ragflow.io", "description": "RAG  engine\n"},
			map[string]any{"title": "Blank", "url": "https://example.com/blank", "description": "   "},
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
		t.Fatalf("references = %d chunks / %d docAggs, want 1/1 (blank description dropped)", len(chunks), len(docAggs))
	}
	if chunks[0]["url"] != "https://ragflow.io" || chunks[0]["document_name"] != "RAGFlow" {
		t.Errorf("chunk = %#v", chunks[0])
	}
	form := tool.ComponentSpec().InputForm
	if _, ok := form["query"]; !ok {
		t.Errorf("InputForm missing query: %#v", form)
	}
}

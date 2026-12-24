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
)

// searchAPITestServer records the last request and answers with the given
// status and body.
func searchAPITestServer(t *testing.T, status int, respBody string) (*HTTPHelper, *http.Request, *atomic.Int32) {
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

func decodeSearchAPIEnvelope(t *testing.T, out string) searchAPIEnvelope {
	t.Helper()
	var env searchAPIEnvelope
	if err := json.Unmarshal([]byte(out), &env); err != nil {
		t.Fatalf("decode envelope %q: %v", out, err)
	}
	return env
}

func TestSearchAPI_Info(t *testing.T) {
	t.Parallel()
	info, err := NewSearchAPITool().Info(t.Context())
	if err != nil {
		t.Fatalf("Info: %v", err)
	}
	if info.Name != "searchapi_search" {
		t.Errorf("Name = %q, want searchapi_search", info.Name)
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
	if got := slices.Sorted(maps.Keys(decoded.Properties)); !slices.Equal(got, []string{"max_results", "query", "time_period"}) {
		t.Errorf("properties = %v", got)
	}
	if !slices.Equal(decoded.Required, []string{"query"}) {
		t.Errorf("required = %v, want [query]", decoded.Required)
	}
	if got := decoded.Properties["max_results"].Type; got != "integer" {
		t.Errorf("max_results type = %q, want integer", got)
	}
	if got := decoded.Properties["time_period"].Enum; !slices.Equal(got, searchAPITimePeriodValues) {
		t.Errorf("time_period enum = %v, want %v", got, searchAPITimePeriodValues)
	}
}

func TestSearchAPI_BuildRequest(t *testing.T) {
	t.Parallel()
	helper, req, _ := searchAPITestServer(t, http.StatusOK, `{"organic_results":[]}`)
	tool := newSearchAPITool(helper, " sk-test ", searchAPIDefaults{TimePeriod: "last_year", Country: "de", Language: "de", TopN: 5})

	out, err := tool.InvokableRun(t.Context(), `{"query":" ragflow go ","time_period":"last_month"}`)
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	if env := decodeSearchAPIEnvelope(t, out); env.Error != "" {
		t.Fatalf("unexpected _ERROR %q", env.Error)
	}
	if req.Method != http.MethodGet || req.URL.Path != "/api/v1/search" {
		t.Errorf("request = %s %s, want GET /api/v1/search", req.Method, req.URL.Path)
	}
	if got := req.Header.Get("Authorization"); got != "Bearer sk-test" {
		t.Errorf("Authorization = %q, want trimmed bearer key", got)
	}
	if strings.Contains(req.URL.RawQuery, "sk-test") {
		t.Errorf("query string %q carries the API key", req.URL.RawQuery)
	}
	params := req.URL.Query()
	want := map[string]string{
		"engine":      "google",
		"q":           "ragflow go",
		"gl":          "de",
		"hl":          "de",
		"time_period": "last_month",
	}
	for key, value := range want {
		if got := params.Get(key); got != value {
			t.Errorf("%s = %q, want %q", key, got, value)
		}
	}
	if _, ok := params["num"]; ok {
		t.Errorf("num sent: %q", params.Get("num"))
	}
}

func TestSearchAPI_DefaultsOmitOptionalParams(t *testing.T) {
	t.Parallel()
	helper, req, _ := searchAPITestServer(t, http.StatusOK, `{"organic_results":[]}`)
	tool := newSearchAPITool(helper, "key", searchAPIDefaults{})

	if _, err := tool.InvokableRun(t.Context(), `{"query":"q"}`); err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	params := req.URL.Query()
	for _, key := range []string{"gl", "hl", "time_period"} {
		if _, ok := params[key]; ok {
			t.Errorf("%s sent for the default: %q", key, params.Get(key))
		}
	}
}

func TestSearchAPI_MaxResultsArg(t *testing.T) {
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
		if got := searchAPIMaxResultsArg(tc.value, 7); got != tc.want {
			t.Errorf("searchAPIMaxResultsArg(%v, 7) = %d, want %d", tc.value, got, tc.want)
		}
	}
}

func TestSearchAPI_TrimsResultsToMaxResults(t *testing.T) {
	t.Parallel()
	organic := make([]map[string]any, 0, 10)
	for i := 0; i < 10; i++ {
		organic = append(organic, map[string]any{
			"position": i + 1,
			"title":    fmt.Sprintf("r%d", i),
			"link":     fmt.Sprintf("https://example.com/%d", i),
			"snippet":  "s",
			"date":     "Nov 18, 2026",
		})
	}
	payload, err := json.Marshal(map[string]any{"organic_results": organic})
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	helper, _, _ := searchAPITestServer(t, http.StatusOK, string(payload))
	tool := newSearchAPITool(helper, "key", searchAPIDefaults{TopN: 5})

	out, err := tool.InvokableRun(t.Context(), `{"query":"q","max_results":3}`)
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	env := decodeSearchAPIEnvelope(t, out)
	if len(env.Results) != 3 {
		t.Fatalf("results = %d, want 3", len(env.Results))
	}
	if env.Results[0]["link"] != "https://example.com/0" || env.Results[0]["date"] != "Nov 18, 2026" {
		t.Errorf("results[0] = %#v, want the upstream fields kept", env.Results[0])
	}
}

func TestSearchAPI_EmptyQuerySkipsRequest(t *testing.T) {
	t.Parallel()
	helper, _, calls := searchAPITestServer(t, http.StatusOK, `{"organic_results":[{"title":"x"}]}`)
	tool := newSearchAPITool(helper, "key", searchAPIDefaults{})

	out, err := tool.InvokableRun(t.Context(), `{"query":"   "}`)
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	env := decodeSearchAPIEnvelope(t, out)
	if env.Error != "" || len(env.Results) != 0 {
		t.Fatalf("envelope = %#v, want empty results", env)
	}
	if calls.Load() != 0 {
		t.Errorf("upstream calls = %d, want 0", calls.Load())
	}
}

func TestSearchAPI_InvalidArgsSkipRequest(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		apiKey string
		args   string
		want   string
	}{
		"missing key":         {apiKey: "  ", args: `{"query":"q"}`, want: "searchapi: api_key is required"},
		"unknown time period": {apiKey: "key", args: `{"query":"q","time_period":"last_decade"}`, want: "searchapi: time_period must be one of"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			helper, _, calls := searchAPITestServer(t, http.StatusOK, `{"organic_results":[]}`)
			tool := newSearchAPITool(helper, tc.apiKey, searchAPIDefaults{})

			out, err := tool.InvokableRun(t.Context(), tc.args)
			if err != nil {
				t.Fatalf("InvokableRun: %v", err)
			}
			if env := decodeSearchAPIEnvelope(t, out); !strings.HasPrefix(env.Error, tc.want) {
				t.Fatalf("_ERROR = %q, want prefix %q", env.Error, tc.want)
			}
			if calls.Load() != 0 {
				t.Errorf("upstream calls = %d, want 0", calls.Load())
			}
		})
	}
}

func TestSearchAPI_UpstreamErrorBecomesEnvelope(t *testing.T) {
	t.Parallel()
	cases := []struct {
		status int
		want   string
	}{
		{http.StatusUnauthorized, "searchapi: authentication failed (401); update the node's api_key"},
		{http.StatusTooManyRequests, "searchapi: upstream returned 429 (rate limited or out of credits, retry later)"},
		{http.StatusBadRequest, "searchapi: upstream returned 400"},
	}
	for _, tc := range cases {
		t.Run(http.StatusText(tc.status), func(t *testing.T) {
			t.Parallel()
			helper, _, _ := searchAPITestServer(t, tc.status, `{"error":"upstream-body-marker"}`)
			tool := newSearchAPITool(helper, "key", searchAPIDefaults{})

			out, err := tool.InvokableRun(t.Context(), `{"query":"q"}`)
			if err != nil {
				t.Fatalf("InvokableRun: %v", err)
			}
			env := decodeSearchAPIEnvelope(t, out)
			if env.Error != tc.want {
				t.Fatalf("_ERROR = %q, want %q", env.Error, tc.want)
			}
			if strings.Contains(out, "upstream-body-marker") {
				t.Fatalf("output %q echoes the upstream body", out)
			}
		})
	}
}

func TestSearchAPI_ComponentOutputsAndReferences(t *testing.T) {
	t.Parallel()
	tool := NewSearchAPITool()
	envelope := map[string]any{
		"results": []any{
			map[string]any{"title": "RAGFlow", "link": "https://ragflow.io", "snippet": "RAG  engine\n"},
			map[string]any{"title": "Blank", "link": "https://example.com/blank", "snippet": "   "},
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

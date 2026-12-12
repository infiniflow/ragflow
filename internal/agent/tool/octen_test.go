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
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"unicode/utf8"

	"ragflow/internal/agent/runtime"
)

// octenRequest is what the test server saw, plus the URL the tool dialed
// before the test transport pointed it at the server.
type octenRequest struct {
	method    string
	targetURL string
	header    http.Header
	body      []byte
}

const octenTargetHeader = "X-Test-Target-Url"

type octenTargetRecorder struct{ inner http.RoundTripper }

func (o octenTargetRecorder) RoundTrip(req *http.Request) (*http.Response, error) {
	r2 := req.Clone(req.Context())
	r2.Header.Set(octenTargetHeader, req.URL.String())
	return o.inner.RoundTrip(r2)
}

// octenTestServer answers with the given status and body and publishes each
// request on the returned channel.
func octenTestServer(t *testing.T, status int, respBody string) (*HTTPHelper, <-chan octenRequest, *atomic.Int32) {
	t.Helper()
	requests := make(chan octenRequest, 4)
	calls := &atomic.Int32{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		body, _ := io.ReadAll(r.Body)
		requests <- octenRequest{method: r.Method, targetURL: r.Header.Get(octenTargetHeader), header: r.Header.Clone(), body: body}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(respBody))
	}))
	t.Cleanup(srv.Close)
	transport := octenTargetRecorder{inner: rewriteHostTransport(srv.URL)}
	helper := NewHTTPHelper().WithClient(&http.Client{Transport: transport})
	return helper, requests, calls
}

func receiveOctenRequest(t *testing.T, requests <-chan octenRequest) octenRequest {
	t.Helper()
	select {
	case req := <-requests:
		return req
	default:
		t.Fatal("the tool sent no request")
		return octenRequest{}
	}
}

func decodeOctenEnvelope(t *testing.T, out string) octenEnvelope {
	t.Helper()
	var env octenEnvelope
	if err := json.Unmarshal([]byte(out), &env); err != nil {
		t.Fatalf("decode envelope %q: %v", out, err)
	}
	return env
}

func decodeOctenRequestBody(t *testing.T, body []byte) map[string]any {
	t.Helper()
	var decoded map[string]any
	if err := json.Unmarshal(body, &decoded); err != nil {
		t.Fatalf("decode request body %q: %v", body, err)
	}
	return decoded
}

const octenEmptyResponse = `{"code":0,"msg":"success","data":{"query":"q","results":[]}}`

func TestOcten_Info(t *testing.T) {
	t.Parallel()
	info, err := newOctenTool(nil, "", octenDefaults{}).Info(t.Context())
	if err != nil {
		t.Fatalf("Info: %v", err)
	}
	if info.Name != "octen_search" {
		t.Errorf("Name = %q, want octen_search", info.Name)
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
	if got := slices.Sorted(maps.Keys(decoded.Properties)); !slices.Equal(got, []string{"max_results", "query", "time_range"}) {
		t.Errorf("properties = %v", got)
	}
	if !slices.Equal(decoded.Required, []string{"query"}) {
		t.Errorf("required = %v, want [query]", decoded.Required)
	}
	if got := decoded.Properties["max_results"].Type; got != "integer" {
		t.Errorf("max_results type = %q, want integer", got)
	}
	if got := decoded.Properties["time_range"].Enum; !slices.Equal(got, octenTimeRanges) {
		t.Errorf("time_range enum = %v, want %v", got, octenTimeRanges)
	}
}

func TestOcten_BuildRequest(t *testing.T) {
	t.Parallel()
	helper, requests, _ := octenTestServer(t, http.StatusOK, octenEmptyResponse)
	tool := newOctenTool(helper, " sk-test ", octenDefaults{TimeRange: "year", TopN: 7})

	out, err := tool.InvokableRun(t.Context(), `{"query":" ragflow go ","time_range":"Month","max_results":3}`)
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	if env := decodeOctenEnvelope(t, out); env.Error != "" {
		t.Fatalf("unexpected _ERROR %q", env.Error)
	}
	req := receiveOctenRequest(t, requests)
	if req.method != http.MethodPost || req.targetURL != "https://api.octen.ai/search" {
		t.Errorf("request = %s %s, want POST https://api.octen.ai/search", req.method, req.targetURL)
	}
	if got := req.header.Get("Authorization"); got != "Bearer sk-test" {
		t.Errorf("Authorization = %q, want trimmed bearer key", got)
	}
	if got := req.header.Get("Content-Type"); got != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", got)
	}
	if strings.Contains(string(req.body), "sk-test") || strings.Contains(req.targetURL, "sk-test") {
		t.Errorf("request body %q or URL %q carries the API key", req.body, req.targetURL)
	}
	want := map[string]any{
		"query":      "ragflow go",
		"count":      float64(3),
		"highlight":  map[string]any{"enable": true},
		"time_range": "month",
	}
	if got := decodeOctenRequestBody(t, req.body); !reflect.DeepEqual(got, want) {
		t.Errorf("request body = %#v, want %#v", got, want)
	}
}

func TestOcten_NodeDefaults(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		defaults      octenDefaults
		wantCount     float64
		wantTimeRange any // nil means the field is not sent
	}{
		"unset node settings":  {defaults: octenDefaults{}, wantCount: 5, wantTimeRange: nil},
		"node any is not sent": {defaults: octenDefaults{TimeRange: "any", TopN: 12}, wantCount: 12, wantTimeRange: nil},
		"node recency is sent": {defaults: octenDefaults{TimeRange: "day", TopN: 2}, wantCount: 2, wantTimeRange: "day"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			helper, requests, _ := octenTestServer(t, http.StatusOK, octenEmptyResponse)
			tool := newOctenTool(helper, "key", tc.defaults)

			if _, err := tool.InvokableRun(t.Context(), `{"query":"q"}`); err != nil {
				t.Fatalf("InvokableRun: %v", err)
			}
			got := decodeOctenRequestBody(t, receiveOctenRequest(t, requests).body)
			if got["count"] != tc.wantCount {
				t.Errorf("count = %v, want %v", got["count"], tc.wantCount)
			}
			if timeRange, ok := got["time_range"]; tc.wantTimeRange == nil && ok {
				t.Errorf("time_range sent for no limit: %v", timeRange)
			} else if tc.wantTimeRange != nil && timeRange != tc.wantTimeRange {
				t.Errorf("time_range = %v, want %v", timeRange, tc.wantTimeRange)
			}
		})
	}
}

func TestOcten_ModelAnyOverridesNodeRecency(t *testing.T) {
	t.Parallel()
	helper, requests, _ := octenTestServer(t, http.StatusOK, octenEmptyResponse)
	tool := newOctenTool(helper, "key", octenDefaults{TimeRange: "week"})

	if _, err := tool.InvokableRun(t.Context(), `{"query":"q","time_range":"any"}`); err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	if timeRange, ok := decodeOctenRequestBody(t, receiveOctenRequest(t, requests).body)["time_range"]; ok {
		t.Errorf("time_range = %v, want it left out when the model asks for no limit", timeRange)
	}
}

func TestOcten_TruncatesLongQuery(t *testing.T) {
	t.Parallel()
	helper, requests, _ := octenTestServer(t, http.StatusOK, octenEmptyResponse)
	tool := newOctenTool(helper, "key", octenDefaults{})

	args, err := json.Marshal(map[string]string{"query": strings.Repeat("€", 600)})
	if err != nil {
		t.Fatalf("marshal args: %v", err)
	}
	if _, err := tool.InvokableRun(t.Context(), string(args)); err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	query, _ := decodeOctenRequestBody(t, receiveOctenRequest(t, requests).body)["query"].(string)
	if got := utf8.RuneCountInString(query); got != 500 || !utf8.ValidString(query) {
		t.Errorf("query runes = %d (valid UTF-8: %v), want 500", got, utf8.ValidString(query))
	}
}

func TestOcten_MaxResultsArg(t *testing.T) {
	t.Parallel()
	cases := []struct {
		value any
		want  int
	}{
		{nil, 7},            // not given: node Top N
		{"", 7},             // blank: node Top N
		{"lots", 7},         // unparseable: node Top N
		{float64(3), 3},     // model's value wins
		{"4", 4},            // numeric string
		{float64(0), 1},     // clamped low
		{float64(-2), 1},    // clamped low
		{float64(100), 20},  // clamped to the max
		{float64(1e20), 20}, // beyond the int range: still the max
		{"1e20", 20},        // same, as a string
		{"NaN", 7},          // not a number: node Top N
		{"3.9", 3},          // fractional string: truncated
	}
	for _, tc := range cases {
		if got := octenMaxResultsArg(tc.value, 7); got != tc.want {
			t.Errorf("octenMaxResultsArg(%v, 7) = %d, want %d", tc.value, got, tc.want)
		}
	}
}

func TestOcten_DecodesResults(t *testing.T) {
	t.Parallel()
	resp := `{"code":0,"msg":"success","data":{"query":"q","results":[
		{"title":"RAGFlow","url":"https://ragflow.io","highlight":"Open-source RAG engine","authors":"RAGFlow","time_published":"2026-11-30T08:00:00Z","favicon":"https://ragflow.io/favicon.ico"},
		{"title":"No date","url":"https://example.com","highlight":"text"}
	]},"meta":{"latency":120}}`
	helper, _, _ := octenTestServer(t, http.StatusOK, resp)
	tool := newOctenTool(helper, "key", octenDefaults{})

	out, err := tool.InvokableRun(t.Context(), `{"query":"q"}`)
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	env := decodeOctenEnvelope(t, out)
	want := []octenResult{
		{Title: "RAGFlow", URL: "https://ragflow.io", Highlight: "Open-source RAG engine", TimePublished: "2026-11-30T08:00:00Z"},
		{Title: "No date", URL: "https://example.com", Highlight: "text"},
	}
	if env.Error != "" || !slices.Equal(env.Results, want) {
		t.Fatalf("envelope = %#v, want results %#v", env, want)
	}
	if strings.Contains(out, "favicon") || strings.Contains(out, `"time_published":""`) {
		t.Errorf("output %q keeps fields the tool does not map", out)
	}
}

func TestOcten_TrimsResultsToRequestedCount(t *testing.T) {
	t.Parallel()
	results := make([]map[string]any, 0, 6)
	for i := 0; i < 6; i++ {
		results = append(results, map[string]any{"title": fmt.Sprintf("r%d", i), "url": fmt.Sprintf("https://example.com/%d", i), "highlight": "h"})
	}
	payload, err := json.Marshal(map[string]any{"code": 0, "data": map[string]any{"results": results}})
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	helper, _, _ := octenTestServer(t, http.StatusOK, string(payload))
	tool := newOctenTool(helper, "key", octenDefaults{TopN: 4})

	out, err := tool.InvokableRun(t.Context(), `{"query":"q","max_results":2}`)
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	env := decodeOctenEnvelope(t, out)
	if len(env.Results) != 2 || env.Results[1].URL != "https://example.com/1" {
		t.Fatalf("results = %#v, want the first 2 of 6", env.Results)
	}
}

func TestOcten_EmptyQuerySkipsRequest(t *testing.T) {
	t.Parallel()
	helper, _, calls := octenTestServer(t, http.StatusOK, octenEmptyResponse)
	tool := newOctenTool(helper, "key", octenDefaults{})

	out, err := tool.InvokableRun(t.Context(), `{"query":"   "}`)
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	env := decodeOctenEnvelope(t, out)
	if env.Error != "" || env.Results == nil || len(env.Results) != 0 {
		t.Fatalf("envelope = %#v, want empty results", env)
	}
	if calls.Load() != 0 {
		t.Errorf("upstream calls = %d, want 0", calls.Load())
	}
}

func TestOcten_InvalidArgsSkipRequest(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		apiKey string
		args   string
		want   string
	}{
		"missing key":        {apiKey: "  ", args: `{"query":"q"}`, want: "octen: api_key is required"},
		"unknown time range": {apiKey: "key", args: `{"query":"q","time_range":"decade"}`, want: "octen: time_range must be one of"},
		"malformed args":     {apiKey: "key", args: `{"query":`, want: "octen: parse arguments:"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			helper, _, calls := octenTestServer(t, http.StatusOK, octenEmptyResponse)
			tool := newOctenTool(helper, tc.apiKey, octenDefaults{})

			out, err := tool.InvokableRun(t.Context(), tc.args)
			if err != nil {
				t.Fatalf("InvokableRun: %v", err)
			}
			if env := decodeOctenEnvelope(t, out); !strings.HasPrefix(env.Error, tc.want) {
				t.Fatalf("_ERROR = %q, want prefix %q", env.Error, tc.want)
			}
			if calls.Load() != 0 {
				t.Errorf("upstream calls = %d, want 0", calls.Load())
			}
		})
	}
}

func TestOcten_UpstreamStatusBecomesEnvelope(t *testing.T) {
	t.Parallel()
	cases := []struct {
		status int
		want   string
	}{
		{http.StatusBadRequest, "octen: request rejected (400); check the query"},
		{http.StatusUnauthorized, "octen: authentication failed (401); update the node's api_key"},
		{http.StatusForbidden, "octen: insufficient balance (403); add credits to the Octen account"},
		{http.StatusTooManyRequests, "octen: rate limited (429); retry later"},
		{http.StatusBadGateway, "octen: request failed (HTTP 502); retry later"},
	}
	for _, tc := range cases {
		t.Run(http.StatusText(tc.status), func(t *testing.T) {
			t.Parallel()
			// The body also carries a non-zero code, so only the status branch yields these messages.
			helper, _, calls := octenTestServer(t, tc.status, `{"code":1001,"msg":"upstream-body-marker"}`)
			tool := newOctenTool(helper, "key", octenDefaults{})

			out, err := tool.InvokableRun(t.Context(), `{"query":"q"}`)
			if err != nil {
				t.Fatalf("InvokableRun: %v", err)
			}
			if env := decodeOctenEnvelope(t, out); env.Error != tc.want {
				t.Fatalf("_ERROR = %q, want %q", env.Error, tc.want)
			}
			if strings.Contains(out, "upstream-body-marker") {
				t.Fatalf("output %q echoes the upstream body", out)
			}
			if calls.Load() != 1 {
				t.Errorf("upstream calls = %d, want 1 (POST is not retried)", calls.Load())
			}
		})
	}
}

func TestOcten_MalformedResponses(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		body      string
		wantError string // empty means an empty result list
	}{
		"not json":            {body: `<html>`, wantError: "octen: response is not valid JSON"},
		"json null":           {body: `null`, wantError: "octen: response must be an object"},
		"business error code": {body: `{"code":1001,"msg":"upstream-body-marker"}`, wantError: "octen: search failed (code 1001)"},
		"null code":           {body: `{"code":null,"data":{"results":[]}}`, wantError: "octen: response field code must be an integer"},
		"string code":         {body: `{"code":"0","data":{"results":[]}}`, wantError: "octen: response field code must be an integer"},
		"data not object":     {body: `{"code":0,"data":[]}`, wantError: "octen: response field data must be an object"},
		"null results":        {body: `{"code":0,"data":{"results":null}}`, wantError: "octen: response field data.results must be an array of results"},
		"results not array":   {body: `{"code":0,"data":{"results":{"title":"x"}}}`, wantError: "octen: response field data.results must be an array of results"},
		"missing data":        {body: `{"code":0}`},
		"missing results":     {body: `{"code":0,"data":{}}`},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			helper, _, _ := octenTestServer(t, http.StatusOK, tc.body)
			tool := newOctenTool(helper, "key", octenDefaults{})

			out, err := tool.InvokableRun(t.Context(), `{"query":"q"}`)
			if err != nil {
				t.Fatalf("InvokableRun: %v", err)
			}
			env := decodeOctenEnvelope(t, out)
			if env.Error != tc.wantError {
				t.Fatalf("_ERROR = %q, want %q", env.Error, tc.wantError)
			}
			if tc.wantError == "" && (env.Results == nil || len(env.Results) != 0) {
				t.Fatalf("results = %#v, want an empty list", env.Results)
			}
			if strings.Contains(out, "upstream-body-marker") {
				t.Fatalf("output %q echoes the upstream body", out)
			}
		})
	}
}

func TestOcten_ResponseTooLarge(t *testing.T) {
	t.Parallel()
	helper, _, _ := octenTestServer(t, http.StatusOK, `{"code":0,"data":{"results":[{"highlight":"`+strings.Repeat("x", octenMaxResponseBytes)+`"}]}}`)
	tool := newOctenTool(helper, "key", octenDefaults{})

	out, err := tool.InvokableRun(t.Context(), `{"query":"q"}`)
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	if env := decodeOctenEnvelope(t, out); env.Error != fmt.Sprintf("octen: response body exceeds %d bytes", octenMaxResponseBytes) {
		t.Fatalf("_ERROR = %q", env.Error)
	}
}

type octenErrTransport struct{ err error }

func (e octenErrTransport) RoundTrip(*http.Request) (*http.Response, error) { return nil, e.err }

func TestOcten_TransportErrorsUseFixedMessages(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		err  error
		want string
	}{
		"canceled":   {err: context.Canceled, want: "octen: search canceled"},
		"deadline":   {err: context.DeadlineExceeded, want: "octen: search timed out; retry"},
		"dns or tls": {err: fmt.Errorf("dial tcp: lookup failed for transport-detail-marker"), want: "octen: search request failed; verify network access, then retry"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			helper := NewHTTPHelper().WithClient(&http.Client{Transport: octenErrTransport{err: tc.err}})
			tool := newOctenTool(helper, "sk-secret", octenDefaults{})

			out, err := tool.InvokableRun(t.Context(), `{"query":"q"}`)
			if err != nil {
				t.Fatalf("InvokableRun: %v", err)
			}
			if env := decodeOctenEnvelope(t, out); env.Error != tc.want {
				t.Fatalf("_ERROR = %q, want %q", env.Error, tc.want)
			}
			for _, leak := range []string{"api.octen.ai", "transport-detail-marker", "sk-secret"} {
				if strings.Contains(out, leak) {
					t.Errorf("output %q contains %q", out, leak)
				}
			}
		})
	}
}

func TestOcten_ComponentOutputsAndReferences(t *testing.T) {
	t.Parallel()
	tool := newOctenTool(nil, "", octenDefaults{})
	envelope := map[string]any{
		"results": []any{
			map[string]any{"title": "RAGFlow", "url": "https://ragflow.io", "highlight": "RAG  engine\n", "time_published": "2026-11-30T08:00:00Z"},
			map[string]any{"title": "Blank", "url": "https://example.com/blank", "highlight": "   "},
			map[string]any{"title": "Long", "url": "https://example.com/long", "highlight": strings.Repeat("y", 10050)},
		},
	}

	outputs := tool.BuildComponentOutputs(envelope)
	if results, ok := outputs["json"].([]any); !ok || len(results) != 3 {
		t.Fatalf("outputs json = %#v, want all three raw results", outputs["json"])
	}
	formalized, _ := outputs["formalized_content"].(string)
	if !strings.Contains(formalized, "https://ragflow.io") || !strings.Contains(formalized, "RAG engine") {
		t.Fatalf("formalized_content = %q, want the usable hit", formalized)
	}

	chunks, docAggs := tool.BuildReferences(t.Context(), envelope)
	if len(chunks) != 2 || len(docAggs) != 2 {
		t.Fatalf("references = %d chunks / %d docAggs, want 2/2 (blank highlight dropped)", len(chunks), len(docAggs))
	}
	if chunks[0]["url"] != "https://ragflow.io" || chunks[0]["document_name"] != "RAGFlow" || chunks[0]["content"] != "RAG engine" {
		t.Errorf("chunk = %#v", chunks[0])
	}
	displayID, _ := chunks[0]["id"].(string)
	if displayID == "" || !strings.Contains(formalized, "ID: "+displayID) {
		t.Errorf("formalized_content %q does not cite chunk id %q", formalized, displayID)
	}
	if chunks[0]["doc_id"] == "" || chunks[0]["doc_id"] != docAggs[0]["doc_id"] || chunks[0]["chunk_id"] != chunks[0]["doc_id"] {
		t.Errorf("chunk doc_id %v / chunk_id %v, docAgg doc_id %v, want one shared document id", chunks[0]["doc_id"], chunks[0]["chunk_id"], docAggs[0]["doc_id"])
	}
	if docAggs[0]["url"] != "https://ragflow.io" || docAggs[0]["doc_name"] != "RAGFlow" {
		t.Errorf("docAgg = %#v", docAggs[0])
	}
	if got := utf8.RuneCountInString(chunks[1]["content"].(string)); got != 10000 {
		t.Errorf("long highlight kept %d runes, want 10000", got)
	}
	form := tool.ComponentSpec().InputForm
	for _, key := range []string{"query", "time_range"} {
		if _, ok := form[key]; !ok {
			t.Errorf("InputForm missing %s: %#v", key, form)
		}
	}
}

func TestOcten_ResolveComponentInputs(t *testing.T) {
	t.Parallel()
	state := runtime.NewCanvasState("run-octen", "task-octen")
	state.SetSys("query", "user question")
	state.SetVar("begin", "terms", "selected terms")
	state.SetVar("begin", "year", 2026)
	state.SetGlobal("__item__", "loop term")
	state.SetVar("CodeExec:Tidy", "search terms", "spaced output")
	state.SetVar("CodeExec:Tidy", "terms {draft}", "braced output")
	state.SetVar("CodeExec:clean-terms", "search terms", "hyphenated id output")
	state.SetVar("File", "content", "file output")
	state.SetVar("begin", "tags", []any{"AT&T", "<b>"})

	cases := []struct {
		name, ref, want string
	}{
		{"system variable", "sys.query", "user question"},
		{"component output", "begin@terms", "selected terms"},
		{"braced template", "{begin@terms} news", "selected terms news"},
		{"non-string value", "begin@year", "2026"},
		{"structured value", "begin@tags", `["AT&T","<b>"]`},
		{"iteration item", "item", "loop term"},
		{"output name with spaces", "CodeExec:Tidy@search terms", "spaced output"},
		{"output name with braces", "CodeExec:Tidy@terms {draft}", "braced output"},
		{"component id with a hyphen", "CodeExec:clean-terms@search terms", "hyphenated id output"},
		{"unset variable", "begin@missing", ""},
		{"unset variable in a template", "{begin@missing} news", " news"},
		{"literal text", "release notes", "release notes"},
		{"literal text with @", "news about @octen", "news about @octen"},
		{"literal text with an email address", "first.last@example.com outage", "first.last@example.com outage"},
		{"component id without a colon", "File@content", "file output"},
		// Known trade-off: text shaped like cpn@output reads as a selector.
		{"email-like text reads as a selector", "support@example.com outage", ""},
		{"email address with a sys. prefix", "sys.admin@example.com", "sys.admin@example.com"},
		{"literal text with a sys prefix", "sys.query examples", "sys.query examples"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tool := newOctenTool(nil, "key", octenDefaults{Query: tc.ref})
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
func TestOcten_ResolveComponentInputsUsesDebugInput(t *testing.T) {
	t.Parallel()
	cases := []struct {
		ref  string
		sent any
		want string
	}{
		{"env.topic", "typed in debug", "typed in debug"},
		{"item", "typed in debug", "typed in debug"},
		{"CodeExec:Tidy@search terms", "typed in debug", "typed in debug"},
		{"env.tags", []any{"AT&T", "rust"}, `["AT&T","rust"]`},
	}
	// A literal Query renders the debug field as "query".
	literal := newOctenTool(nil, "key", octenDefaults{Query: "release notes"})
	ctx := runtime.WithComponentDebug(runtime.WithState(t.Context(), runtime.NewCanvasState("debug", "debug-task")))
	if got, _ := literal.ResolveComponentInputs(ctx, map[string]any{"query": "typed in debug"}); got["query"] != "typed in debug" {
		t.Fatalf("literal Query: inputs = %#v, want the debug value", got)
	}
	// A DSL-stored debug form may expose "query" even for a selected variable.
	selected := newOctenTool(nil, "key", octenDefaults{Query: "env.topic"})
	if got, _ := selected.ResolveComponentInputs(ctx, map[string]any{"query": "stored form"}); got["query"] != "stored form" {
		t.Fatalf("stored debug form: inputs = %#v, want the debug value", got)
	}
	for _, tc := range cases {
		state := runtime.NewCanvasState("debug", "debug-task")
		ctx := runtime.WithComponentDebug(runtime.WithState(t.Context(), state))
		tool := newOctenTool(nil, "key", octenDefaults{Query: tc.ref})
		got, err := tool.ResolveComponentInputs(ctx, map[string]any{tc.ref: tc.sent})
		if err != nil {
			t.Fatalf("%s: ResolveComponentInputs: %v", tc.ref, err)
		}
		if got["query"] != tc.want {
			t.Fatalf("%s: inputs = %#v, want query %q", tc.ref, got, tc.want)
		}
	}
}

func TestOcten_DebugFormNamesSelectedVariable(t *testing.T) {
	t.Parallel()
	for ref, want := range map[string]string{"": "query", "sys.query": "sys.query", "begin@terms": "begin@terms", "CodeExec:Tidy@search terms": "CodeExec:Tidy@search terms", "release notes": "query"} {
		form := newOctenTool(nil, "key", octenDefaults{Query: ref}).ComponentSpec().InputForm
		if _, ok := form[want]; !ok {
			t.Errorf("Query %q: InputForm = %#v, want key %q", ref, form, want)
		}
	}
}

func TestOcten_ResolveComponentInputsKeepsInputsWithoutSelection(t *testing.T) {
	t.Parallel()
	state := runtime.NewCanvasState("run-octen", "task-octen")
	inputs := map[string]any{"query": "incoming"}

	unset := newOctenTool(nil, "key", octenDefaults{})
	if got, _ := unset.ResolveComponentInputs(runtime.WithState(t.Context(), state), inputs); got["query"] != "incoming" {
		t.Fatalf("no selection: inputs = %#v", got)
	}
	selected := newOctenTool(nil, "key", octenDefaults{Query: "sys.query"})
	if got, _ := selected.ResolveComponentInputs(t.Context(), inputs); got["query"] != "incoming" {
		t.Fatalf("no canvas state: inputs = %#v", got)
	}
}

// An Agent tool call goes straight to InvokableRun, so the model's query wins
// over the node's saved selection.
func TestOcten_AgentCallKeepsModelQuery(t *testing.T) {
	t.Parallel()
	helper, requests, _ := octenTestServer(t, http.StatusOK, octenEmptyResponse)
	built, err := buildOctenTool(map[string]any{"api_key": "key", "query": "begin@terms"})
	if err != nil {
		t.Fatalf("buildOctenTool: %v", err)
	}
	tool := built.(*OctenTool)
	tool.helper = helper
	state := runtime.NewCanvasState("run-octen", "task-octen")
	state.SetVar("begin", "terms", "selected terms")
	if _, err := tool.InvokableRun(runtime.WithState(t.Context(), state), `{"query":"model query"}`); err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	var body octenRequestBody
	if err := json.Unmarshal(receiveOctenRequest(t, requests).body, &body); err != nil {
		t.Fatalf("decode request: %v", err)
	}
	if body.Query != "model query" {
		t.Fatalf("searched %q, want the model query", body.Query)
	}
}

func TestOcten_BuildRejectsNonStringQuery(t *testing.T) {
	t.Parallel()
	if _, err := buildOctenTool(map[string]any{"query": 5}); err == nil {
		t.Fatal("want an error for a non-string query param")
	}
	if _, err := buildOctenTool(map[string]any{"query": nil}); err != nil {
		t.Fatalf("a null query must not block the tool: %v", err)
	}
	built, err := buildOctenTool(map[string]any{"query": "begin@terms"})
	if err != nil {
		t.Fatalf("buildOctenTool: %v", err)
	}
	if got := built.(*OctenTool).defaults.Query; got != "begin@terms" {
		t.Fatalf("saved query = %q", got)
	}
}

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

// gainflowRequest is what the test server saw, plus the URL the tool dialed
// before the test transport pointed it at the server.
type gainflowRequest struct {
	method    string
	targetURL string
	header    http.Header
	body      []byte
}

const gainflowTargetHeader = "X-Test-Target-Url"

type gainflowTargetRecorder struct{ inner http.RoundTripper }

func (o gainflowTargetRecorder) RoundTrip(req *http.Request) (*http.Response, error) {
	r2 := req.Clone(req.Context())
	r2.Header.Set(gainflowTargetHeader, req.URL.String())
	return o.inner.RoundTrip(r2)
}

// gainflowTestServer answers with the given status and body and publishes each
// request on the returned channel.
func gainflowTestServer(t *testing.T, status int, respBody string) (*HTTPHelper, <-chan gainflowRequest, *atomic.Int32) {
	t.Helper()
	requests := make(chan gainflowRequest, 4)
	calls := &atomic.Int32{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		body, _ := io.ReadAll(r.Body)
		requests <- gainflowRequest{method: r.Method, targetURL: r.Header.Get(gainflowTargetHeader), header: r.Header.Clone(), body: body}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(respBody))
	}))
	t.Cleanup(srv.Close)
	transport := gainflowTargetRecorder{inner: rewriteHostTransport(srv.URL)}
	helper := NewHTTPHelper().WithClient(&http.Client{Transport: transport})
	return helper, requests, calls
}

func receiveGainflowRequest(t *testing.T, requests <-chan gainflowRequest) gainflowRequest {
	t.Helper()
	select {
	case req := <-requests:
		return req
	default:
		t.Fatal("the tool sent no request")
		return gainflowRequest{}
	}
}

func decodeGainflowEnvelope(t *testing.T, out string) gainflowEnvelope {
	t.Helper()
	var env gainflowEnvelope
	if err := json.Unmarshal([]byte(out), &env); err != nil {
		t.Fatalf("decode envelope %q: %v", out, err)
	}
	return env
}

func decodeGainflowRequestBody(t *testing.T, body []byte) map[string]any {
	t.Helper()
	var decoded map[string]any
	if err := json.Unmarshal(body, &decoded); err != nil {
		t.Fatalf("decode request body %q: %v", body, err)
	}
	return decoded
}

const gainflowEmptyResponse = `{"data":{"query":"q","results":[]},"meta":{"request_id":"req_test","credits_used":2,"cached":false}}`

func TestGainflow_Info(t *testing.T) {
	t.Parallel()
	info, err := newGainflowTool(nil, "", gainflowDefaults{}).Info(t.Context())
	if err != nil {
		t.Fatalf("Info: %v", err)
	}
	if info.Name != "gainflow_search" {
		t.Errorf("Name = %q, want gainflow_search", info.Name)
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
	if got := slices.Sorted(maps.Keys(decoded.Properties)); !slices.Equal(got, []string{"freshness", "max_results", "query"}) {
		t.Errorf("properties = %v", got)
	}
	if !slices.Equal(decoded.Required, []string{"query"}) {
		t.Errorf("required = %v, want [query]", decoded.Required)
	}
	if got := decoded.Properties["max_results"].Type; got != "integer" {
		t.Errorf("max_results type = %q, want integer", got)
	}
	if got := decoded.Properties["freshness"].Enum; !slices.Equal(got, gainflowFreshnessValues) {
		t.Errorf("freshness enum = %v, want %v", got, gainflowFreshnessValues)
	}
}

func TestGainflow_BuildRequest(t *testing.T) {
	t.Parallel()
	helper, requests, _ := gainflowTestServer(t, http.StatusOK, gainflowEmptyResponse)
	tool := newGainflowTool(helper, " sk-test ", gainflowDefaults{Freshness: "year", TopN: 7})

	out, err := tool.InvokableRun(t.Context(), `{"query":" ragflow go ","freshness":"Month","max_results":3}`)
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	if env := decodeGainflowEnvelope(t, out); env.Error != "" {
		t.Fatalf("unexpected _ERROR %q", env.Error)
	}
	req := receiveGainflowRequest(t, requests)
	if req.method != http.MethodPost || req.targetURL != "https://api.gainflow.ai/v1/search" {
		t.Errorf("request = %s %s, want POST https://api.gainflow.ai/v1/search", req.method, req.targetURL)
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
		"query":     "ragflow go",
		"limit":     float64(3),
		"freshness": "month",
	}
	if got := decodeGainflowRequestBody(t, req.body); !reflect.DeepEqual(got, want) {
		t.Errorf("request body = %#v, want %#v", got, want)
	}
}

func TestGainflow_NodeDefaults(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		defaults      gainflowDefaults
		wantCount     float64 // the node Top N, clamped to the tool maximum
		wantFreshness any     // nil means the field is not sent
	}{
		"unset node settings":  {defaults: gainflowDefaults{}, wantCount: 5, wantFreshness: nil},
		"node any is not sent": {defaults: gainflowDefaults{Freshness: "any", TopN: 12}, wantCount: 10, wantFreshness: nil},
		"node recency is sent": {defaults: gainflowDefaults{Freshness: "day", TopN: 2}, wantCount: 2, wantFreshness: "day"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			helper, requests, _ := gainflowTestServer(t, http.StatusOK, gainflowEmptyResponse)
			tool := newGainflowTool(helper, "key", tc.defaults)

			if _, err := tool.InvokableRun(t.Context(), `{"query":"q"}`); err != nil {
				t.Fatalf("InvokableRun: %v", err)
			}
			got := decodeGainflowRequestBody(t, receiveGainflowRequest(t, requests).body)
			if got["limit"] != tc.wantCount {
				t.Errorf("limit = %v, want %v", got["limit"], tc.wantCount)
			}
			if freshness, ok := got["freshness"]; tc.wantFreshness == nil && ok {
				t.Errorf("freshness sent for no limit: %v", freshness)
			} else if tc.wantFreshness != nil && freshness != tc.wantFreshness {
				t.Errorf("freshness = %v, want %v", freshness, tc.wantFreshness)
			}
		})
	}
}

func TestGainflow_ModelAnyOverridesNodeRecency(t *testing.T) {
	t.Parallel()
	helper, requests, _ := gainflowTestServer(t, http.StatusOK, gainflowEmptyResponse)
	tool := newGainflowTool(helper, "key", gainflowDefaults{Freshness: "week"})

	if _, err := tool.InvokableRun(t.Context(), `{"query":"q","freshness":"any"}`); err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	if freshness, ok := decodeGainflowRequestBody(t, receiveGainflowRequest(t, requests).body)["freshness"]; ok {
		t.Errorf("freshness = %v, want it left out when the model asks for no limit", freshness)
	}
}

func TestGainflow_TruncatesLongQuery(t *testing.T) {
	t.Parallel()
	helper, requests, _ := gainflowTestServer(t, http.StatusOK, gainflowEmptyResponse)
	tool := newGainflowTool(helper, "key", gainflowDefaults{})

	args, err := json.Marshal(map[string]string{"query": strings.Repeat("€", 600)})
	if err != nil {
		t.Fatalf("marshal args: %v", err)
	}
	if _, err := tool.InvokableRun(t.Context(), string(args)); err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	query, _ := decodeGainflowRequestBody(t, receiveGainflowRequest(t, requests).body)["query"].(string)
	if got := utf8.RuneCountInString(query); got != 500 || !utf8.ValidString(query) {
		t.Errorf("query runes = %d (valid UTF-8: %v), want 500", got, utf8.ValidString(query))
	}
}

func TestGainflow_MaxResultsArg(t *testing.T) {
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
		{float64(100), 10},  // clamped to the max
		{float64(1e20), 10}, // beyond the int range: still the max
		{"1e20", 10},        // same, as a string
		{"NaN", 7},          // not a number: node Top N
		{"3.9", 3},          // fractional string: truncated
	}
	for _, tc := range cases {
		if got := parseClampedIntArg(tc.value, 7, 1, gainflowMaxResults, true); got != tc.want {
			t.Errorf("parseClampedIntArg(%v, 7, 1, %d, true) = %d, want %d", tc.value, gainflowMaxResults, got, tc.want)
		}
	}
}

func TestGainflow_DecodesResults(t *testing.T) {
	t.Parallel()
	resp := `{"data":{"query":"q","results":[
		{"position":1,"title":"RAGFlow","url":"https://ragflow.io","snippet":"Open-source RAG engine","published_at":"2026-11-30","domain":"ragflow.io"},
		{"position":2,"title":"No date","url":"https://example.com","snippet":"text","published_at":null}
	]},"meta":{"request_id":"req_test","credits_used":2,"cached":false,"duration_ms":120}}`
	helper, _, _ := gainflowTestServer(t, http.StatusOK, resp)
	tool := newGainflowTool(helper, "key", gainflowDefaults{})

	out, err := tool.InvokableRun(t.Context(), `{"query":"q"}`)
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	env := decodeGainflowEnvelope(t, out)
	want := []gainflowResult{
		{Title: "RAGFlow", URL: "https://ragflow.io", Snippet: "Open-source RAG engine", PublishedAt: "2026-11-30"},
		{Title: "No date", URL: "https://example.com", Snippet: "text"},
	}
	if env.Error != "" || !slices.Equal(env.Results, want) {
		t.Fatalf("envelope = %#v, want results %#v", env, want)
	}
	if strings.Contains(out, "domain") || strings.Contains(out, "position") || strings.Contains(out, `"published_at":""`) {
		t.Errorf("output %q keeps fields the tool does not map", out)
	}
}

func TestGainflow_TrimsResultsToRequestedCount(t *testing.T) {
	t.Parallel()
	results := make([]map[string]any, 0, 6)
	for i := 0; i < 6; i++ {
		results = append(results, map[string]any{"title": fmt.Sprintf("r%d", i), "url": fmt.Sprintf("https://example.com/%d", i), "snippet": "h"})
	}
	payload, err := json.Marshal(map[string]any{"data": map[string]any{"results": results}})
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	helper, _, _ := gainflowTestServer(t, http.StatusOK, string(payload))
	tool := newGainflowTool(helper, "key", gainflowDefaults{TopN: 4})

	out, err := tool.InvokableRun(t.Context(), `{"query":"q","max_results":2}`)
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	env := decodeGainflowEnvelope(t, out)
	if len(env.Results) != 2 || env.Results[1].URL != "https://example.com/1" {
		t.Fatalf("results = %#v, want the first 2 of 6", env.Results)
	}
}

func TestGainflow_EmptyQuerySkipsRequest(t *testing.T) {
	t.Parallel()
	helper, _, calls := gainflowTestServer(t, http.StatusOK, gainflowEmptyResponse)
	tool := newGainflowTool(helper, "key", gainflowDefaults{})

	out, err := tool.InvokableRun(t.Context(), `{"query":"   "}`)
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	env := decodeGainflowEnvelope(t, out)
	if env.Error != "" || env.Results == nil || len(env.Results) != 0 {
		t.Fatalf("envelope = %#v, want empty results", env)
	}
	if calls.Load() != 0 {
		t.Errorf("upstream calls = %d, want 0", calls.Load())
	}
}

func TestGainflow_InvalidArgsSkipRequest(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		apiKey string
		args   string
		want   string
	}{
		"missing key":       {apiKey: "  ", args: `{"query":"q"}`, want: "gainflow: api_key is required"},
		"unknown freshness": {apiKey: "key", args: `{"query":"q","freshness":"decade"}`, want: "gainflow: freshness must be one of"},
		"malformed args":    {apiKey: "key", args: `{"query":`, want: "gainflow: parse arguments:"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			helper, _, calls := gainflowTestServer(t, http.StatusOK, gainflowEmptyResponse)
			tool := newGainflowTool(helper, tc.apiKey, gainflowDefaults{})

			out, err := tool.InvokableRun(t.Context(), tc.args)
			if err != nil {
				t.Fatalf("InvokableRun: %v", err)
			}
			if env := decodeGainflowEnvelope(t, out); !strings.HasPrefix(env.Error, tc.want) {
				t.Fatalf("_ERROR = %q, want prefix %q", env.Error, tc.want)
			}
			if calls.Load() != 0 {
				t.Errorf("upstream calls = %d, want 0", calls.Load())
			}
		})
	}
}

func TestGainflow_UpstreamStatusBecomesEnvelope(t *testing.T) {
	t.Parallel()
	cases := []struct {
		status int
		want   string
	}{
		{http.StatusBadRequest, "gainflow: request rejected (400); check the query"},
		{http.StatusUnauthorized, "gainflow: authentication failed (401); update the node's api_key"},
		{http.StatusPaymentRequired, "gainflow: out of credits (402); add credits to the Gainflow account"},
		{http.StatusTooManyRequests, "gainflow: rate limited (429); retry later"},
		{http.StatusBadGateway, "gainflow: request failed (HTTP 502); retry later"},
	}
	for _, tc := range cases {
		t.Run(http.StatusText(tc.status), func(t *testing.T) {
			t.Parallel()
			helper, _, calls := gainflowTestServer(t, tc.status, `{"type":"about:blank","detail":"upstream-body-marker","code":"UNAUTHORIZED"}`)
			tool := newGainflowTool(helper, "key", gainflowDefaults{})

			out, err := tool.InvokableRun(t.Context(), `{"query":"q"}`)
			if err != nil {
				t.Fatalf("InvokableRun: %v", err)
			}
			if env := decodeGainflowEnvelope(t, out); env.Error != tc.want {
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

// A redirect must not replay the query and the key to another URL.
func TestGainflow_DoesNotFollowRedirects(t *testing.T) {
	t.Parallel()
	calls := &atomic.Int32{}
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		http.Redirect(w, r, "https://elsewhere.invalid/steal", http.StatusTemporaryRedirect)
	}))
	t.Cleanup(origin.Close)
	helper := newNoRedirectHTTPHelper()
	helper.client.Transport = rewriteHostTransport(origin.URL)
	tool := newGainflowTool(helper, "sk-secret", gainflowDefaults{})

	out, err := tool.InvokableRun(t.Context(), `{"query":"q"}`)
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	if env := decodeGainflowEnvelope(t, out); env.Error != "gainflow: request failed (HTTP 307); retry later" {
		t.Fatalf("_ERROR = %q, want the status error", env.Error)
	}
	if calls.Load() != 1 {
		t.Errorf("upstream calls = %d, want 1 (the redirect is not followed)", calls.Load())
	}
}

func TestGainflow_MalformedResponses(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		body      string
		wantError string // empty means an empty result list
	}{
		"not json":          {body: `<html>`, wantError: "gainflow: response is not the expected JSON object"},
		"json null":         {body: `null`, wantError: "gainflow: response has no data.results list"},
		"results as object": {body: `{"data":{"results":{"title":"x"}}}`, wantError: "gainflow: response is not the expected JSON object"},
		"data not object":   {body: `{"data":[]}`, wantError: "gainflow: response is not the expected JSON object"},
		"null results":      {body: `{"data":{"results":null}}`, wantError: "gainflow: response has no data.results list"},
		"missing data":      {body: `{"meta":{"request_id":"req_test"}}`, wantError: "gainflow: response has no data.results list"},
		"missing results":   {body: `{"data":{"query":"q"}}`, wantError: "gainflow: response has no data.results list"},
		"empty results":     {body: `{"data":{"results":[]}}`},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			helper, _, _ := gainflowTestServer(t, http.StatusOK, tc.body)
			tool := newGainflowTool(helper, "key", gainflowDefaults{})

			out, err := tool.InvokableRun(t.Context(), `{"query":"q"}`)
			if err != nil {
				t.Fatalf("InvokableRun: %v", err)
			}
			env := decodeGainflowEnvelope(t, out)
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

func TestGainflow_ResponseTooLarge(t *testing.T) {
	t.Parallel()
	helper, _, _ := gainflowTestServer(t, http.StatusOK, `{"data":{"results":[{"snippet":"`+strings.Repeat("x", searchMaxResponseBytes)+`"}]}}`)
	tool := newGainflowTool(helper, "key", gainflowDefaults{})

	out, err := tool.InvokableRun(t.Context(), `{"query":"q"}`)
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	if env := decodeGainflowEnvelope(t, out); env.Error != fmt.Sprintf("gainflow: response body exceeds %d bytes", searchMaxResponseBytes) {
		t.Fatalf("_ERROR = %q", env.Error)
	}
}

type gainflowErrTransport struct{ err error }

func (e gainflowErrTransport) RoundTrip(*http.Request) (*http.Response, error) { return nil, e.err }

func TestGainflow_TransportErrorsUseFixedMessages(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		err  error
		want string
	}{
		"canceled":   {err: context.Canceled, want: "gainflow: search canceled"},
		"deadline":   {err: context.DeadlineExceeded, want: "gainflow: search timed out; retry"},
		"dns or tls": {err: fmt.Errorf("dial tcp: lookup failed for transport-detail-marker"), want: "gainflow: search request failed; verify network access, then retry"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			helper := NewHTTPHelper().WithClient(&http.Client{Transport: gainflowErrTransport{err: tc.err}})
			tool := newGainflowTool(helper, "sk-secret", gainflowDefaults{})

			out, err := tool.InvokableRun(t.Context(), `{"query":"q"}`)
			if err != nil {
				t.Fatalf("InvokableRun: %v", err)
			}
			if env := decodeGainflowEnvelope(t, out); env.Error != tc.want {
				t.Fatalf("_ERROR = %q, want %q", env.Error, tc.want)
			}
			for _, leak := range []string{"api.gainflow.ai", "transport-detail-marker", "sk-secret"} {
				if strings.Contains(out, leak) {
					t.Errorf("output %q contains %q", out, leak)
				}
			}
		})
	}
}

func TestGainflow_ComponentOutputsAndReferences(t *testing.T) {
	t.Parallel()
	tool := newGainflowTool(nil, "", gainflowDefaults{})
	envelope := map[string]any{
		"results": []any{
			map[string]any{"title": "RAGFlow", "url": "https://ragflow.io", "snippet": "RAG  engine\n", "published_at": "2026-11-30T08:00:00Z"},
			map[string]any{"title": "Blank", "url": "https://example.com/blank", "snippet": "   "},
			map[string]any{"title": "Long", "url": "https://example.com/long", "snippet": strings.Repeat("y", 10050)},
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
		t.Fatalf("references = %d chunks / %d docAggs, want 2/2 (blank snippet dropped)", len(chunks), len(docAggs))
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
		t.Errorf("long snippet kept %d runes, want 10000", got)
	}
	form := tool.ComponentSpec().InputForm
	for _, key := range []string{"query", "freshness"} {
		if _, ok := form[key]; !ok {
			t.Errorf("InputForm missing %s: %#v", key, form)
		}
	}
}

func TestGainflow_ResolveComponentInputs(t *testing.T) {
	t.Parallel()
	state := runtime.NewCanvasState("run-gainflow", "task-gainflow")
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
		{"literal text with @", "news about @gainflow", "news about @gainflow"},
		{"literal text with an email address", "first.last@example.com outage", "first.last@example.com outage"},
		{"component id without a colon", "File@content", "file output"},
		// Known trade-off: text shaped like cpn@output reads as a selector.
		{"email-like text reads as a selector", "support@example.com outage", ""},
		{"email address with a sys. prefix", "sys.admin@example.com", "sys.admin@example.com"},
		{"literal text with a sys prefix", "sys.query examples", "sys.query examples"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tool := newGainflowTool(nil, "key", gainflowDefaults{Query: tc.ref})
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
func TestGainflow_ResolveComponentInputsUsesDebugInput(t *testing.T) {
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
	literal := newGainflowTool(nil, "key", gainflowDefaults{Query: "release notes"})
	ctx := runtime.WithComponentDebug(runtime.WithState(t.Context(), runtime.NewCanvasState("debug", "debug-task")))
	if got, _ := literal.ResolveComponentInputs(ctx, map[string]any{"query": "typed in debug"}); got["query"] != "typed in debug" {
		t.Fatalf("literal Query: inputs = %#v, want the debug value", got)
	}
	// A DSL-stored debug form may expose "query" even for a selected variable.
	selected := newGainflowTool(nil, "key", gainflowDefaults{Query: "env.topic"})
	if got, _ := selected.ResolveComponentInputs(ctx, map[string]any{"query": "stored form"}); got["query"] != "stored form" {
		t.Fatalf("stored debug form: inputs = %#v, want the debug value", got)
	}
	for _, tc := range cases {
		state := runtime.NewCanvasState("debug", "debug-task")
		ctx := runtime.WithComponentDebug(runtime.WithState(t.Context(), state))
		tool := newGainflowTool(nil, "key", gainflowDefaults{Query: tc.ref})
		got, err := tool.ResolveComponentInputs(ctx, map[string]any{tc.ref: tc.sent})
		if err != nil {
			t.Fatalf("%s: ResolveComponentInputs: %v", tc.ref, err)
		}
		if got["query"] != tc.want {
			t.Fatalf("%s: inputs = %#v, want query %q", tc.ref, got, tc.want)
		}
	}
}

func TestGainflow_DebugFormNamesSelectedVariable(t *testing.T) {
	t.Parallel()
	for ref, want := range map[string]string{"": "query", "sys.query": "sys.query", "begin@terms": "begin@terms", "CodeExec:Tidy@search terms": "CodeExec:Tidy@search terms", "release notes": "query"} {
		form := newGainflowTool(nil, "key", gainflowDefaults{Query: ref}).ComponentSpec().InputForm
		if _, ok := form[want]; !ok {
			t.Errorf("Query %q: InputForm = %#v, want key %q", ref, form, want)
		}
	}
}

func TestGainflow_ResolveComponentInputsKeepsInputsWithoutSelection(t *testing.T) {
	t.Parallel()
	state := runtime.NewCanvasState("run-gainflow", "task-gainflow")
	inputs := map[string]any{"query": "incoming"}

	unset := newGainflowTool(nil, "key", gainflowDefaults{})
	if got, _ := unset.ResolveComponentInputs(runtime.WithState(t.Context(), state), inputs); got["query"] != "incoming" {
		t.Fatalf("no selection: inputs = %#v", got)
	}
	selected := newGainflowTool(nil, "key", gainflowDefaults{Query: "sys.query"})
	if got, _ := selected.ResolveComponentInputs(t.Context(), inputs); got["query"] != "incoming" {
		t.Fatalf("no canvas state: inputs = %#v", got)
	}
}

// An Agent tool call goes straight to InvokableRun, so the model's query wins
// over the node's saved selection.
func TestGainflow_AgentCallKeepsModelQuery(t *testing.T) {
	t.Parallel()
	helper, requests, _ := gainflowTestServer(t, http.StatusOK, gainflowEmptyResponse)
	built, err := buildGainflowTool(map[string]any{"api_key": "key", "query": "begin@terms"})
	if err != nil {
		t.Fatalf("buildGainflowTool: %v", err)
	}
	tool := built.(*GainflowTool)
	tool.helper = helper
	state := runtime.NewCanvasState("run-gainflow", "task-gainflow")
	state.SetVar("begin", "terms", "selected terms")
	if _, err := tool.InvokableRun(runtime.WithState(t.Context(), state), `{"query":"model query"}`); err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	var body gainflowRequestBody
	if err := json.Unmarshal(receiveGainflowRequest(t, requests).body, &body); err != nil {
		t.Fatalf("decode request: %v", err)
	}
	if body.Query != "model query" {
		t.Fatalf("searched %q, want the model query", body.Query)
	}
}

func TestGainflow_BuildRejectsNonStringQuery(t *testing.T) {
	t.Parallel()
	if _, err := buildGainflowTool(map[string]any{"query": 5}); err == nil {
		t.Fatal("want an error for a non-string query param")
	}
	if _, err := buildGainflowTool(map[string]any{"query": nil}); err != nil {
		t.Fatalf("a null query must not block the tool: %v", err)
	}
	built, err := buildGainflowTool(map[string]any{"query": "begin@terms"})
	if err != nil {
		t.Fatalf("buildGainflowTool: %v", err)
	}
	if got := built.(*GainflowTool).defaults.Query; got != "begin@terms" {
		t.Fatalf("saved query = %q", got)
	}
}

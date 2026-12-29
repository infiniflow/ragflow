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
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

// exaTestServer records the last request and its body and answers with the
// given status and body.
func exaTestServer(t *testing.T, status int, respBody string) (*HTTPHelper, *http.Request, *[]byte, *atomic.Int32) {
	t.Helper()
	var gotReq http.Request
	var gotBody []byte
	calls := &atomic.Int32{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		gotReq = *r.Clone(r.Context())
		gotBody, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(respBody))
	}))
	t.Cleanup(srv.Close)
	helper := NewHTTPHelper().WithClient(&http.Client{Transport: rewriteHostTransport(srv.URL)})
	return helper, &gotReq, &gotBody, calls
}

func decodeExaEnvelope(t *testing.T, out string) exaEnvelope {
	t.Helper()
	var env exaEnvelope
	if err := json.Unmarshal([]byte(out), &env); err != nil {
		t.Fatalf("decode envelope %q: %v", out, err)
	}
	return env
}

func TestExa_Info(t *testing.T) {
	t.Parallel()
	info, err := NewExaTool().Info(t.Context())
	if err != nil {
		t.Fatalf("Info: %v", err)
	}
	if info.Name != "exa_search" {
		t.Errorf("Name = %q, want exa_search", info.Name)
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
			Type        string `json:"type"`
			Description string `json:"description"`
		} `json:"properties"`
		Required []string `json:"required"`
	}
	if err = json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatalf("decode Info schema: %v", err)
	}
	// The API key and the node's filters are node configuration and must never
	// reach the model.
	if got := slices.Sorted(maps.Keys(decoded.Properties)); !slices.Equal(got, []string{"max_results", "objective", "query"}) {
		t.Errorf("properties = %v", got)
	}
	// Exa asks agent search tools to require objective next to query.
	if got := slices.Sorted(slices.Values(decoded.Required)); !slices.Equal(got, []string{"objective", "query"}) {
		t.Errorf("required = %v, want [objective query]", decoded.Required)
	}
	const wantObjective = "Goal for this search turn; say which documents should rank first, which should be excluded, and what specific facts or figures to pull from them."
	if got := decoded.Properties["objective"].Description; got != wantObjective {
		t.Errorf("objective description = %q, want Exa's recommended wording %q", got, wantObjective)
	}
	if got := decoded.Properties["max_results"].Type; got != "integer" {
		t.Errorf("max_results type = %q, want integer", got)
	}
}

func TestExa_BuildRequest(t *testing.T) {
	t.Parallel()
	helper, req, body, _ := exaTestServer(t, http.StatusOK, `{"results":[]}`)
	tool := newExaTool(helper, " exa-test-key ", exaDefaults{
		SearchType:     "lite",
		IncludeDomains: []string{"ragflow.io", "github.com/infiniflow"},
		ExcludeDomains: []string{"example.com"},
		TopN:           5,
	})

	out, err := tool.InvokableRun(t.Context(), `{"query":" ragflow go rewrite ","objective":"  Release notes first; skip forks. Pull the version number. ","max_results":3}`)
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	if env := decodeExaEnvelope(t, out); env.Error != "" {
		t.Fatalf("unexpected _ERROR %q", env.Error)
	}
	if req.Method != http.MethodPost || req.URL.Path != "/search" {
		t.Errorf("request = %s %s, want POST /search", req.Method, req.URL.Path)
	}
	if req.URL.RawQuery != "" {
		t.Errorf("query string = %q, want none", req.URL.RawQuery)
	}
	for header, want := range map[string]string{
		"X-Api-Key":         "exa-test-key",
		"X-Exa-Integration": "ragflow",
		"Content-Type":      "application/json",
		"Accept":            "application/json",
	} {
		if got := req.Header.Get(header); got != want {
			t.Errorf("%s = %q, want %q", header, got, want)
		}
	}
	if got := req.Header.Get("Authorization"); got != "" {
		t.Errorf("Authorization = %q, want absent", got)
	}

	var sent map[string]any
	if err := json.Unmarshal(*body, &sent); err != nil {
		t.Fatalf("decode request body %q: %v", *body, err)
	}
	want := map[string]any{
		"query":          "ragflow go rewrite",
		"objective":      "  Release notes first; skip forks. Pull the version number. ",
		"type":           "lite",
		"numResults":     float64(3),
		"contents":       map[string]any{"highlights": true},
		"includeDomains": []any{"ragflow.io", "github.com/infiniflow"},
		"excludeDomains": []any{"example.com"},
	}
	if !reflect.DeepEqual(sent, want) {
		t.Errorf("request body = %#v, want %#v", sent, want)
	}
	if bytes.Contains(*body, []byte("exa-test-key")) {
		t.Errorf("request body carries the API key: %s", *body)
	}
}

func TestExa_DefaultsOmitOptionalFields(t *testing.T) {
	t.Parallel()
	helper, _, body, _ := exaTestServer(t, http.StatusOK, `{"results":[]}`)
	tool := newExaTool(helper, "key", exaDefaults{})

	// A blank objective is left out, and Top N 10 is the API's default
	// numResults, so it is not restated.
	if _, err := tool.InvokableRun(t.Context(), `{"query":"q","objective":"  "}`); err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	var sent map[string]any
	if err := json.Unmarshal(*body, &sent); err != nil {
		t.Fatalf("decode request body %q: %v", *body, err)
	}
	want := map[string]any{
		"query":    "q",
		"type":     "auto",
		"contents": map[string]any{"highlights": true},
	}
	if !reflect.DeepEqual(sent, want) {
		t.Errorf("request body = %#v, want %#v", sent, want)
	}
}

func TestExa_MaxResultsArg(t *testing.T) {
	t.Parallel()
	cases := []struct {
		value any
		want  int
	}{
		{nil, 7},         // not given: node Top N
		{"", 7},          // blank: node Top N
		{"lots", 7},      // unparseable: node Top N
		{float64(3), 3},  // model's value wins
		{" 4 ", 4},       // numeric string
		{float64(0), 1},  // clamped low
		{float64(-5), 1}, // clamped low
		{1e20, 10},
		{float64(99), 10}, // clamped to the max
	}
	for _, tc := range cases {
		if got := exaMaxResultsArg(tc.value, 7); got != tc.want {
			t.Errorf("exaMaxResultsArg(%v, 7) = %d, want %d", tc.value, got, tc.want)
		}
	}
}

func TestExa_DomainsArg(t *testing.T) {
	t.Parallel()
	got, err := exaDomainsArg("include_domains", []string{"ragflow.io", " *.example.com ", "", "github.com/infiniflow"})
	if err != nil {
		t.Fatalf("exaDomainsArg: %v", err)
	}
	if want := []string{"ragflow.io", "*.example.com", "github.com/infiniflow"}; !slices.Equal(got, want) {
		t.Errorf("domains = %v, want %v", got, want)
	}
	for _, blank := range [][]string{nil, {}, {" ", ""}} {
		got, err := exaDomainsArg("include_domains", blank)
		if err != nil || got != nil {
			t.Errorf("exaDomainsArg(%#v) = %v, %v; want nil, nil", blank, got, err)
		}
	}

	atLimit := make([]string, exaMaxDomainFilters)
	for i := range atLimit {
		atLimit[i] = fmt.Sprintf("d%d.example.com", i)
	}
	if got, err := exaDomainsArg("include_domains", atLimit); err != nil || len(got) != exaMaxDomainFilters {
		t.Errorf("exaDomainsArg(%d domains) = %d, %v; want all accepted", exaMaxDomainFilters, len(got), err)
	}

	const marker = "REJECTED-VALUE-MARKER"
	for name, value := range map[string][]string{
		"over limit":    append(atLimit, "one-more.example.com"),
		"space":         {"ragflow.io", marker + " .com"},
		"tab":           {"ragflow.io\t" + marker},
		"newline":       {"ragflow.io\n" + marker},
		"control char":  {"ragflow.io\x00" + marker},
		"carriage ret.": {"ragflow.io\r" + marker},
		"delete":        {"ragflow.io\x7f" + marker},
	} {
		_, err := exaDomainsArg("include_domains", value)
		if err == nil {
			t.Errorf("%s: exaDomainsArg succeeded, want an error", name)
			continue
		}
		if !strings.HasPrefix(err.Error(), "exa: include_domains ") {
			t.Errorf("%s: error = %q, want it to name the field", name, err)
		}
		if strings.Contains(err.Error(), marker) {
			t.Errorf("%s: error %q echoes the rejected value", name, err)
		}
	}
}

func TestExa_EmptyQuerySkipsRequest(t *testing.T) {
	t.Parallel()
	helper, _, _, calls := exaTestServer(t, http.StatusOK, `{"results":[{"title":"x"}]}`)
	tool := newExaTool(helper, "key", exaDefaults{})

	out, err := tool.InvokableRun(t.Context(), `{"query":"   "}`)
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	env := decodeExaEnvelope(t, out)
	if env.Error != "" || len(env.Results) != 0 {
		t.Fatalf("envelope = %#v, want empty results", env)
	}
	if calls.Load() != 0 {
		t.Errorf("upstream calls = %d, want 0", calls.Load())
	}
}

func TestExa_MissingKeyIsEnvelopeError(t *testing.T) {
	t.Parallel()
	helper, _, _, calls := exaTestServer(t, http.StatusOK, `{"results":[]}`)
	tool := newExaTool(helper, "   ", exaDefaults{})

	out, err := tool.InvokableRun(t.Context(), `{"query":"q"}`)
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	if env := decodeExaEnvelope(t, out); env.Error != "exa: api_key is required" {
		t.Fatalf("_ERROR = %q", env.Error)
	}
	if calls.Load() != 0 {
		t.Errorf("upstream calls = %d, want 0", calls.Load())
	}
}

func TestExa_ControlCharactersInKeyAreRejectedBeforeRequest(t *testing.T) {
	t.Parallel()
	const keyMarker = "exa-SECRET-KEY-MARKER-5d1e"
	for name, key := range map[string]string{
		// Control characters sit inside the key so TrimSpace cannot remove them.
		"newline": keyMarker + "\nX-Injected: 1",
		"cr":      "exa-\r" + keyMarker,
		"nul":     "exa-\x00" + keyMarker,
		"tab":     "exa-\t" + keyMarker,
		"del":     "exa-\x7f" + keyMarker,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			helper, _, _, calls := exaTestServer(t, http.StatusOK, `{"results":[]}`)
			tool := newExaTool(helper, key, exaDefaults{})

			out, err := tool.InvokableRun(t.Context(), `{"query":"q"}`)
			if err != nil {
				t.Fatalf("InvokableRun: %v", err)
			}
			env := decodeExaEnvelope(t, out)
			if env.Error != "exa: api_key contains control characters" {
				t.Fatalf("_ERROR = %q", env.Error)
			}
			if strings.Contains(out, keyMarker) {
				t.Fatalf("tool output leaks the key: %s", out)
			}
			if calls.Load() != 0 {
				t.Fatalf("request was sent %d times, want 0", calls.Load())
			}
		})
	}
}

func TestExa_UpstreamErrorBecomesEnvelope(t *testing.T) {
	// Not parallel: log.SetOutput changes the process-wide standard logger.
	const keyMarker = "exa-SECRET-KEY-MARKER-5d1e"
	const bodyMarker = "BODY-TEXT-MARKER-0b7c"
	var logs bytes.Buffer
	prevOut := log.Writer()
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(prevOut) })

	errorBody := `{"requestId":"r1","error":"` + bodyMarker + ` for key ` + keyMarker + ` at https://api.exa.ai/search","tag":"SOME_TAG"}`
	cases := []struct {
		name   string
		status int
		body   string
		want   string
	}{
		{"bad request", http.StatusBadRequest, errorBody, "exa: upstream returned 400 (request rejected, check the query and the node's domains)"},
		{"unauthorized", http.StatusUnauthorized, errorBody, "exa: authentication failed (401); update the node's api_key"},
		{"payment required", http.StatusPaymentRequired, errorBody, "exa: upstream returned 402 (out of credits, add credits to the Exa account)"},
		{"forbidden", http.StatusForbidden, errorBody, "exa: upstream returned 403 (the api_key may not use this search, check the key's permissions)"},
		{"rate limited", http.StatusTooManyRequests, errorBody, "exa: upstream returned 429 (rate limited, retry later)"},
		{"server error", http.StatusInternalServerError, bodyMarker + " " + keyMarker, "exa: request failed (HTTP 500); check the API status and node settings before retrying"},
		{"other", http.StatusBadGateway, `<html>` + bodyMarker + `</html>`, "exa: request failed (HTTP 502); check the API status and node settings before retrying"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			helper, _, _, calls := exaTestServer(t, tc.status, tc.body)
			tool := newExaTool(helper, keyMarker, exaDefaults{})

			out, err := tool.InvokableRun(t.Context(), `{"query":"q"}`)
			if err != nil {
				t.Fatalf("InvokableRun: %v", err)
			}
			env := decodeExaEnvelope(t, out)
			if env.Error != tc.want {
				t.Fatalf("_ERROR = %q, want exactly %q", env.Error, tc.want)
			}
			for _, forbidden := range []string{keyMarker, bodyMarker, exaEndpoint} {
				if strings.Contains(out, forbidden) {
					t.Errorf("tool output leaks %q: %s", forbidden, out)
				}
			}
			// POST is not idempotent, so a failed search is never repeated
			// (and never billed twice).
			if calls.Load() != 1 {
				t.Errorf("upstream calls = %d, want 1", calls.Load())
			}
		})
	}
	for _, marker := range []string{keyMarker, bodyMarker} {
		if strings.Contains(logs.String(), marker) {
			t.Errorf("log output leaks %q: %s", marker, logs.String())
		}
	}
}

func TestExa_MalformedSuccessBodyIsNotEchoed(t *testing.T) {
	t.Parallel()
	const bodyMarker = "BODY-TEXT-MARKER-0b7c"
	helper, _, _, _ := exaTestServer(t, http.StatusOK, bodyMarker+" not json")
	tool := newExaTool(helper, "key", exaDefaults{})

	out, err := tool.InvokableRun(t.Context(), `{"query":"q"}`)
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	env := decodeExaEnvelope(t, out)
	if env.Error != "exa: upstream returned a body that is not valid JSON" {
		t.Fatalf("_ERROR = %q", env.Error)
	}
	if strings.Contains(out, bodyMarker) {
		t.Fatalf("tool output leaks the body: %s", out)
	}
}

func TestExa_OversizedBodyIsRejected(t *testing.T) {
	t.Parallel()
	helper, _, _, _ := exaTestServer(t, http.StatusOK, `{"results":[{"title":"`+strings.Repeat("a", exaMaxResponseBytes)+`"}]}`)
	tool := newExaTool(helper, "key", exaDefaults{})

	out, err := tool.InvokableRun(t.Context(), `{"query":"q"}`)
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	if env := decodeExaEnvelope(t, out); env.Error != fmt.Sprintf("exa: response body exceeds %d bytes", exaMaxResponseBytes) {
		t.Fatalf("_ERROR = %q", env.Error)
	}
}

// Go forwards custom headers such as x-api-key across redirects, so the tool
// must not follow one: the key would reach whatever host Location names.
func TestExa_RedirectIsNotFollowed(t *testing.T) {
	t.Parallel()
	if NewExaTool().helper.client.CheckRedirect == nil {
		t.Fatal("default ExaTool helper follows redirects")
	}

	var leaked atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/leak" {
			leaked.Add(1)
			_, _ = w.Write([]byte(`{"results":[]}`))
			return
		}
		http.Redirect(w, r, "/leak", http.StatusTemporaryRedirect)
	}))
	t.Cleanup(srv.Close)
	helper := newNoRedirectHTTPHelper()
	helper.client.Transport = rewriteHostTransport(srv.URL)
	tool := newExaTool(helper, "exa-redirect-key", exaDefaults{})

	out, err := tool.InvokableRun(t.Context(), `{"query":"q"}`)
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	if env := decodeExaEnvelope(t, out); env.Error != "exa: request failed (HTTP 307); check the API status and node settings before retrying" {
		t.Fatalf("_ERROR = %q", env.Error)
	}
	if leaked.Load() != 0 {
		t.Fatalf("redirect target was called %d times, want 0", leaked.Load())
	}
}

type exaFailingTransport struct{ err error }

func (t exaFailingTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, t.err
}

func TestExa_TransportErrorsAreFixedMessages(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"dial", errors.New("dial tcp: connection refused to https://api.exa.ai/search"), "exa: search request failed; check network access and retry"},
		{"canceled", context.Canceled, "exa: search canceled; run the query again to retry"},
		{"deadline", context.DeadlineExceeded, "exa: search timed out; retry"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			helper := NewHTTPHelper().WithClient(&http.Client{Transport: exaFailingTransport{err: tc.err}})
			tool := newExaTool(helper, "exa-key-marker", exaDefaults{})
			out, err := tool.InvokableRun(t.Context(), `{"query":"q"}`)
			if err != nil {
				t.Fatalf("InvokableRun: %v", err)
			}
			env := decodeExaEnvelope(t, out)
			if env.Error != tc.want {
				t.Fatalf("_ERROR = %q, want %q", env.Error, tc.want)
			}
			for _, forbidden := range []string{exaEndpoint, "exa-key-marker", "dial tcp"} {
				if strings.Contains(out, forbidden) {
					t.Errorf("tool output contains %q: %s", forbidden, out)
				}
			}
		})
	}
}

func TestExa_TrimsResultsAndKeepsFields(t *testing.T) {
	t.Parallel()
	results := make([]map[string]any, 0, 10)
	for i := 0; i < 10; i++ {
		results = append(results, map[string]any{
			"id":            fmt.Sprintf("https://example.com/%d", i),
			"title":         fmt.Sprintf("r%d", i),
			"url":           fmt.Sprintf("https://example.com/%d", i),
			"publishedDate": "2026-11-18T00:00:00.000Z",
			"highlights":    []string{"h"},
		})
	}
	payload, err := json.Marshal(map[string]any{"requestId": "r1", "results": results, "costDollars": map[string]any{"total": 0.005}})
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	helper, _, _, _ := exaTestServer(t, http.StatusOK, string(payload))
	tool := newExaTool(helper, "key", exaDefaults{TopN: 5})

	out, err := tool.InvokableRun(t.Context(), `{"query":"q","max_results":"3"}`)
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	env := decodeExaEnvelope(t, out)
	if len(env.Results) != 3 {
		t.Fatalf("results = %d, want 3", len(env.Results))
	}
	if env.Results[0]["url"] != "https://example.com/0" || env.Results[0]["publishedDate"] != "2026-11-18T00:00:00.000Z" {
		t.Errorf("results[0] = %#v, want the upstream fields kept", env.Results[0])
	}
	if strings.Contains(out, "costDollars") || strings.Contains(out, "requestId") {
		t.Errorf("output %s carries response metadata, want results only", out)
	}
}

func TestExa_ComponentOutputsAndReferences(t *testing.T) {
	t.Parallel()
	tool := NewExaTool()
	envelope := map[string]any{
		"results": []any{
			map[string]any{"title": "RAGFlow", "url": "https://ragflow.io", "highlights": []any{"RAG  engine\n", "  ", "agent\tnative"}},
			map[string]any{"title": "Text only", "url": "https://example.com/text", "text": " page\ntext "},
			map[string]any{"title": "Blank", "url": "https://example.com/blank", "highlights": []any{"   "}},
			"not an object",
		},
	}

	outputs := tool.BuildComponentOutputs(envelope)
	if got, ok := outputs["json"].([]any); !ok || len(got) != 4 {
		t.Fatalf("outputs json = %#v, want the raw result list", outputs["json"])
	}
	formalized, _ := outputs["formalized_content"].(string)
	if !strings.Contains(formalized, "https://ragflow.io") || !strings.Contains(formalized, "RAG engine\n...\nagent native") {
		t.Fatalf("formalized_content = %q, want the joined highlights", formalized)
	}

	chunks, docAggs := tool.BuildReferences(t.Context(), envelope)
	if len(chunks) != 2 || len(docAggs) != 2 {
		t.Fatalf("references = %d chunks / %d docAggs, want 2/2 (blank highlights dropped)", len(chunks), len(docAggs))
	}
	if chunks[0]["url"] != "https://ragflow.io" || chunks[0]["document_name"] != "RAGFlow" {
		t.Errorf("chunk[0] = %#v", chunks[0])
	}
	if chunks[1]["content"] != "page\ntext" {
		t.Errorf("chunk[1] content = %q, want the text fallback", chunks[1]["content"])
	}
	if docAggs[0]["doc_id"] != chunks[0]["doc_id"] {
		t.Errorf("docAgg doc_id = %v, chunk doc_id = %v", docAggs[0]["doc_id"], chunks[0]["doc_id"])
	}
	form := tool.ComponentSpec().InputForm
	if _, ok := form["query"]; !ok {
		t.Errorf("InputForm missing query: %#v", form)
	}
}

func TestExa_ObjectiveOverLimitSkipsRequest(t *testing.T) {
	t.Parallel()
	helper, _, body, calls := exaTestServer(t, http.StatusOK, `{"results":[]}`)
	tool := newExaTool(helper, "key", exaDefaults{})

	// 4096 runes is the API's limit; multi-byte runes count once.
	atLimit, err := json.Marshal(map[string]any{"query": "q", "objective": strings.Repeat("é", exaMaxObjectiveRunes)})
	if err != nil {
		t.Fatalf("marshal args: %v", err)
	}
	out, err := tool.InvokableRun(t.Context(), string(atLimit))
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	if env := decodeExaEnvelope(t, out); env.Error != "" || calls.Load() != 1 {
		t.Fatalf("at the limit: _ERROR = %q, calls = %d; want a request", env.Error, calls.Load())
	}
	if !bytes.Contains(*body, []byte(`"objective"`)) {
		t.Fatalf("request body %s has no objective", *body)
	}

	overLimit, err := json.Marshal(map[string]any{"query": "q", "objective": strings.Repeat("a", exaMaxObjectiveRunes+1)})
	if err != nil {
		t.Fatalf("marshal args: %v", err)
	}
	out, err = tool.InvokableRun(t.Context(), string(overLimit))
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	if env := decodeExaEnvelope(t, out); env.Error != "exa: objective must be at most 4096 characters; shorten it and retry" {
		t.Fatalf("_ERROR = %q", env.Error)
	}
	if calls.Load() != 1 {
		t.Fatalf("upstream calls = %d, want no request for the over-limit objective", calls.Load())
	}
}

func TestExa_NoticesReachTheModelAndWarningsDoNot(t *testing.T) {
	t.Parallel()
	const warningMarker = "WARNING-FOR-DEVELOPERS-3c9a"
	helper, _, _, _ := exaTestServer(t, http.StatusOK, `{
		"results":[{"title":"RAGFlow","url":"https://ragflow.io","highlights":["RAG engine"]}],
		"notices":[{"code":"RESTRICTIONS_RELAXED","path":"/query","message":"No results matched site:example.org; these results come from a search with that restriction removed."},{"code":"X","message":"  "}],
		"warnings":[{"code":"IGNORED_FIELD","path":"/startCrawlDate","message":"`+warningMarker+`"}]
	}`)
	tool := newExaTool(helper, "key", exaDefaults{})

	out, err := tool.InvokableRun(t.Context(), `{"query":"q","objective":"o"}`)
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	if strings.Contains(out, warningMarker) {
		t.Fatalf("tool output passes a warning to the model: %s", out)
	}
	env := decodeExaEnvelope(t, out)
	wantNotice := "No results matched site:example.org; these results come from a search with that restriction removed."
	if !slices.Equal(env.Notices, []string{wantNotice}) {
		t.Fatalf("notices = %#v, want the one non-blank notice message", env.Notices)
	}

	var envelope map[string]any
	if err := json.Unmarshal([]byte(out), &envelope); err != nil {
		t.Fatalf("decode envelope: %v", err)
	}
	formalized, _ := tool.BuildComponentOutputs(envelope)["formalized_content"].(string)
	if !strings.HasPrefix(formalized, "Note: "+wantNotice+"\n\n") || !strings.Contains(formalized, "https://ragflow.io") {
		t.Fatalf("formalized_content = %q, want the notice line before the results", formalized)
	}

	// A response without notices carries no notices key at all.
	helper, _, _, _ = exaTestServer(t, http.StatusOK, `{"results":[]}`)
	out, err = newExaTool(helper, "key", exaDefaults{}).InvokableRun(t.Context(), `{"query":"q"}`)
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	if strings.Contains(out, "notices") {
		t.Fatalf("output %s has a notices key without notices", out)
	}

	// Notices in an unexpected shape are skipped; the results still come back.
	for _, notices := range []string{`"relaxed"`, `["relaxed"]`, `{"message":"relaxed"}`, `null`} {
		helper, _, _, _ = exaTestServer(t, http.StatusOK, `{"results":[{"url":"https://ragflow.io","highlights":["h"]}],"notices":`+notices+`}`)
		out, err = newExaTool(helper, "key", exaDefaults{}).InvokableRun(t.Context(), `{"query":"q"}`)
		if err != nil {
			t.Fatalf("InvokableRun: %v", err)
		}
		env := decodeExaEnvelope(t, out)
		if env.Error != "" || len(env.Results) != 1 || env.Notices != nil {
			t.Fatalf("notices %s: output = %s, want the result and no notices", notices, out)
		}
	}
}

// Exa returns highlights as Markdown. A passage that starts with a heading must
// keep its line breaks, or Markdown renders the whole passage as the heading.
func TestExa_HighlightsKeepLineBreaks(t *testing.T) {
	t.Parallel()
	got := exaResultContent(map[string]any{"highlights": []any{
		"# Releases\r\n\r\nKey   features and\tfixes.\n\n\n## v1.1.0\nReleased on Dec 7.\n\n",
		"# Install\nRun the installer.",
	}})
	want := "# Releases\n\nKey features and fixes.\n\n## v1.1.0\nReleased on Dec 7.\n...\n# Install\nRun the installer."
	if got != want {
		t.Fatalf("content = %q, want %q", got, want)
	}
}

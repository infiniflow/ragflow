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
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"ragflow/internal/agent/runtime"
)

func TestAutomatio_InfoSchema(t *testing.T) {
	t.Parallel()
	info, err := NewAutomatioTool().Info(t.Context())
	if err != nil {
		t.Fatalf("Info: %v", err)
	}
	props := assertSearchToolSchema(t, info, "automatio_search", []string{"max_results", "query"}, []string{"query"})
	if props["max_results"].Type != "integer" {
		t.Errorf("max_results type = %q", props["max_results"].Type)
	}
}

func TestAutomatio_Request(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		defaults automatioDefaults
		wantBody string
	}{
		{"locale", automatioDefaults{Country: "de", Language: "de"}, `{"query":"ragflow","country":"de","language":"de"}`},
		{"no locale", automatioDefaults{}, `{"query":"ragflow"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var method, path, auth, body string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				raw, _ := io.ReadAll(r.Body)
				method, path, auth, body = r.Method, r.URL.Path, r.Header.Get("Authorization"), string(raw)
				_, _ = w.Write([]byte(`{"success":true,"data":{"results":[]}}`))
			}))
			defer srv.Close()
			helper := NewHTTPHelper().WithClient(&http.Client{Transport: rewriteHostTransport(srv.URL)})

			raw, err := newAutomatioTool(helper, " test-key ", tc.defaults).InvokableRun(t.Context(), `{"query":" ragflow "}`)
			if err != nil {
				t.Fatalf("InvokableRun: %v", err)
			}
			if env := decodeSearchJSONEnvelope(t, raw); env.Error != "" {
				t.Fatalf("unexpected error: %q", env.Error)
			}
			if method != http.MethodPost || path != "/api/v1/tools/web_search" || auth != "Bearer test-key" || body != tc.wantBody {
				t.Fatalf("got %s %s auth=%q body=%s", method, path, auth, body)
			}
		})
	}
}

func TestAutomatio_ResultsAreTrimmed(t *testing.T) {
	t.Parallel()
	items := []map[string]any{{"title": "no address", "url": ""}}
	for i := range 10 {
		items = append(items, map[string]any{
			"title":       fmt.Sprintf("item-%d", i),
			"url":         fmt.Sprintf("https://result.example/%d", i),
			"description": "summary",
			"content":     "",
		})
	}
	items[1]["date"] = "Dec 1, 2026"
	payload, _ := json.Marshal(map[string]any{"success": true, "data": map[string]any{"results": items}})
	helper, _, _ := mockSearchServer(t, http.StatusOK, string(payload))

	raw, err := newAutomatioTool(helper, "k", automatioDefaults{TopN: 5}).InvokableRun(t.Context(), `{"query":"q","max_results":3}`)
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	env := decodeSearchJSONEnvelope(t, raw)
	if len(env.Results) != 3 || env.Results[0]["url"] != "https://result.example/0" || env.Results[0]["date"] != "Dec 1, 2026" {
		t.Fatalf("results = %#v", env.Results)
	}
	if _, present := env.Results[0]["content"]; present {
		t.Errorf("empty content field was kept: %#v", env.Results[0])
	}
}

func TestAutomatio_GuardrailsSkipUpstream(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, apiKey, args, wantErr string
	}{
		{"blank query", "key", `{"query":"   "}`, ""},
		{"missing key", "  ", `{"query":"q"}`, "automatio: api_key is required"},
		{"bad arguments", "key", `{`, "automatio: parse arguments"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			helper, _, hits := mockSearchServer(t, http.StatusOK, `{}`)
			raw, err := newAutomatioTool(helper, tc.apiKey, automatioDefaults{}).InvokableRun(t.Context(), tc.args)
			if err != nil {
				t.Fatalf("InvokableRun: %v", err)
			}
			env := decodeSearchJSONEnvelope(t, raw)
			if !strings.HasPrefix(env.Error, tc.wantErr) || (tc.wantErr == "" && env.Error != "") || len(env.Results) != 0 {
				t.Fatalf("envelope = %#v, want error prefix %q", env, tc.wantErr)
			}
			if hits.Load() != 0 {
				t.Errorf("upstream hits = %d, want 0", hits.Load())
			}
		})
	}
}

func TestAutomatio_FailedResponses(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		code int
		want string
	}{
		{"400", http.StatusBadRequest, "automatio: request rejected (400); check the query, country and language"},
		{"401", http.StatusUnauthorized, "automatio: authentication failed (401); update the node's api_key"},
		{"402", http.StatusPaymentRequired, "automatio: out of credits (402); add credits or raise the key's spending limit at automatio.ai"},
		{"403", http.StatusForbidden, "automatio: access denied (403); allow data tools for this API key"},
		{"429", http.StatusTooManyRequests, "automatio: rate limited (429); retry later"},
		{"404", http.StatusNotFound, "automatio: request failed (HTTP 404); retry later"},
		{"unsuccessful 200", http.StatusOK, "automatio: the search did not succeed; retry later"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			helper, _, hits := mockSearchServer(t, tc.code, `{"success":false,"error":"upstream-secret-marker"}`)
			raw, err := newAutomatioTool(helper, "key", automatioDefaults{}).InvokableRun(t.Context(), `{"query":"q"}`)
			if err != nil {
				t.Fatalf("InvokableRun: %v", err)
			}
			if env := decodeSearchJSONEnvelope(t, raw); env.Error != tc.want {
				t.Fatalf("error = %q, want %q", env.Error, tc.want)
			}
			// A search is billed, so it is sent once.
			if hits.Load() != 1 {
				t.Errorf("upstream hits = %d, want 1", hits.Load())
			}
		})
	}
}

func TestAutomatio_DoesNotFollowRedirects(t *testing.T) {
	t.Parallel()
	var targetHits atomic.Int32
	dst := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { targetHits.Add(1) }))
	defer dst.Close()
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, dst.URL, http.StatusTemporaryRedirect)
	}))
	defer src.Close()

	automatioTool := newAutomatioTool(nil, "secret-key", automatioDefaults{})
	automatioTool.helper.client.Transport = rewriteHostTransport(src.URL)
	raw, err := automatioTool.InvokableRun(t.Context(), `{"query":"q"}`)
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	if env := decodeSearchJSONEnvelope(t, raw); !strings.Contains(env.Error, "HTTP 307") || targetHits.Load() != 0 {
		t.Fatalf("redirect error=%q targetHits=%d", env.Error, targetHits.Load())
	}
}

func TestAutomatio_CanvasResolutionAndOutputs(t *testing.T) {
	t.Parallel()
	state := runtime.NewCanvasState("run-automatio", "task-automatio")
	state.SetSys("query", "ragflow automatio")
	ctx := runtime.WithState(t.Context(), state)

	bound := newAutomatioTool(nil, "key", automatioDefaults{Query: "sys.query"})
	resolved, err := bound.ResolveComponentInputs(ctx, map[string]any{"query": "upstream"})
	if err != nil || resolved["query"] != "ragflow automatio" {
		t.Fatalf("ResolveComponentInputs = %#v, err=%v", resolved, err)
	}

	plain := NewAutomatioTool()
	spec := plain.ComponentSpec()
	if _, ok := spec.InputForm["query"]; !ok || len(spec.InputForm) != 1 || len(spec.Inputs) != 1 {
		t.Errorf("spec should ask for the query alone: %#v", spec)
	}
	env := map[string]any{"results": []any{
		map[string]any{"title": "RAGFlow", "url": "https://ragflow.io", "description": "RAG  engine\n"},
	}}
	formalized, _ := plain.BuildComponentOutputs(env)["formalized_content"].(string)
	if !strings.Contains(formalized, "https://ragflow.io") || !strings.Contains(formalized, "RAG engine") {
		t.Fatalf("formalized_content = %q", formalized)
	}
	chunks, docAggs := plain.BuildReferences(t.Context(), env)
	if len(chunks) != 1 || len(docAggs) != 1 || chunks[0]["url"] != "https://ragflow.io" {
		t.Fatalf("references: chunks=%#v docAggs=%#v", chunks, docAggs)
	}
}

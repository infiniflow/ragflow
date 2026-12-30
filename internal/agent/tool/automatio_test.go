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
	"testing"

	einotool "github.com/cloudwego/eino/components/tool"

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

			if env, _ := invokeSearchTool(t, newAutomatioTool(helper, " test-key ", tc.defaults), `{"query":" ragflow "}`); env.Error != "" {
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

	env, _ := invokeSearchTool(t, newAutomatioTool(helper, "k", automatioDefaults{TopN: 5}), `{"query":"q","max_results":3}`)
	assertTrimmedSearchResults(t, env, 3, "https://result.example/0", "Dec 1, 2026")
	if _, present := env.Results[0]["content"]; present {
		t.Errorf("empty content field was kept: %#v", env.Results[0])
	}
}

func TestAutomatio_GuardrailsSkipUpstream(t *testing.T) {
	t.Parallel()
	runSearchGuardrailCases(t, []searchGuardrailCase{
		{"blank query", "key", `{"query":"   "}`, ""},
		{"missing key", "  ", `{"query":"q"}`, "automatio: api_key is required"},
		{"bad arguments", "key", `{`, "automatio: parse arguments"},
	}, func(helper *HTTPHelper, apiKey string) einotool.InvokableTool {
		return newAutomatioTool(helper, apiKey, automatioDefaults{})
	})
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
			assertSearchToolError(t, newAutomatioTool(helper, "key", automatioDefaults{}), tc.want)
			// A search is billed, so it is sent once.
			if hits.Load() != 1 {
				t.Errorf("upstream hits = %d, want 1", hits.Load())
			}
		})
	}
}

func TestAutomatio_DoesNotFollowRedirects(t *testing.T) {
	t.Parallel()
	transport, targetHits := mockRedirectServer(t, http.StatusTemporaryRedirect)
	automatioTool := newAutomatioTool(nil, "secret-key", automatioDefaults{})
	automatioTool.helper.client.Transport = transport
	assertSearchToolError(t, automatioTool, "automatio: request failed (HTTP 307); retry later")
	if targetHits.Load() != 0 {
		t.Errorf("redirect target hits = %d, want 0", targetHits.Load())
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

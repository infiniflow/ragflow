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
	"net/http"
	"slices"
	"strings"
	"testing"

	einotool "github.com/cloudwego/eino/components/tool"

	"ragflow/internal/agent/runtime"
)

func TestSerpWiz_InfoSchema(t *testing.T) {
	t.Parallel()
	info, err := NewSerpWizTool().Info(t.Context())
	if err != nil {
		t.Fatalf("Info: %v", err)
	}
	props := assertSearchToolSchema(t, info, "serpwiz_search", []string{"max_results", "page", "query", "time_period"}, []string{"query"})
	if props["max_results"].Type != "integer" || props["page"].Type != "integer" {
		t.Errorf("integer arg types = max_results:%q page:%q", props["max_results"].Type, props["page"].Type)
	}
	if !slices.Equal(props["time_period"].Enum, googleSearchTimePeriodValues) {
		t.Errorf("time_period enum = %v, want %v", props["time_period"].Enum, googleSearchTimePeriodValues)
	}
}

func TestSerpWiz_RequestQueryAndHeaders(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		defaults serpWizDefaults
		args     string
		want     map[string]string
		absent   []string
	}{
		{
			name:     "explicit filters and pagination",
			defaults: serpWizDefaults{TimePeriod: "last_year", Country: "de", Language: "de", TopN: 5},
			args:     `{"query":" ragflow go ","time_period":"last_month","page":2}`,
			want:     map[string]string{"q": "ragflow go", "gl": "de", "hl": "de", "tbs": "qdr:m", "page": "2"},
		},
		{
			name:   "defaults omit optional params",
			args:   `{"query":"q"}`,
			want:   map[string]string{"q": "q"},
			absent: []string{"gl", "hl", "tbs", "page"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			helper, req, _ := mockSearchServer(t, http.StatusOK, `{"results":[]}`)
			st := newSerpWizTool(helper, " sw_live_test ", tc.defaults)

			raw, err := st.InvokableRun(t.Context(), tc.args)
			if err != nil {
				t.Fatalf("InvokableRun: %v", err)
			}
			if env := decodeSearchJSONEnvelope(t, raw); env.Error != "" {
				t.Fatalf("unexpected error: %q", env.Error)
			}
			if req.Method != http.MethodGet || req.URL.Path != "/v1/google/search" {
				t.Fatalf("got %s %s, want GET /v1/google/search", req.Method, req.URL.Path)
			}
			if req.Header.Get("X-API-Key") != "sw_live_test" || strings.Contains(req.URL.RawQuery, "sw_live_test") {
				t.Fatalf("key header=%q rawQuery=%q", req.Header.Get("X-API-Key"), req.URL.RawQuery)
			}
			q := req.URL.Query()
			for k, wantVal := range tc.want {
				if got := q.Get(k); got != wantVal {
					t.Errorf("query[%s] = %q, want %q", k, got, wantVal)
				}
			}
			for _, k := range tc.absent {
				if _, present := q[k]; present {
					t.Errorf("unexpected query param %s=%q", k, q.Get(k))
				}
			}
		})
	}
}

func TestSerpWiz_ClampedIntParsingAndResultTrimming(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		in   any
		want int
	}{
		{nil, 7}, {"", 7}, {"nan", 7}, {"3.9", 7}, {float64(3), 3}, {"4", 4}, {float64(0), 1}, {float64(99), 10},
	} {
		if got := parseClampedIntArg(tc.in, 7, 1, serpWizMaxResults, false); got != tc.want {
			t.Errorf("parseClampedIntArg(%v) = %d, want %d", tc.in, got, tc.want)
		}
	}

	items := make([]map[string]any, 10)
	for i := range items {
		items[i] = map[string]any{
			"position":    i + 1,
			"title":       fmt.Sprintf("item-%d", i),
			"url":         fmt.Sprintf("https://serpwiz.example/%d", i),
			"description": "summary",
			"date":        "Dec 1, 2026",
		}
	}
	payload, _ := json.Marshal(map[string]any{"results": items})
	helper, _, _ := mockSearchServer(t, http.StatusOK, string(payload))
	env, _ := invokeSearchTool(t, newSerpWizTool(helper, "k", serpWizDefaults{TopN: 5}), `{"query":"q","max_results":3}`)
	assertTrimmedSearchResults(t, env, 3, "https://serpwiz.example/0", "Dec 1, 2026")
}

func TestSerpWiz_GuardrailsSkipUpstream(t *testing.T) {
	t.Parallel()
	runSearchGuardrailCases(t, []searchGuardrailCase{
		{"blank query", "key", `{"query":"   "}`, ""},
		{"missing key", "  ", `{"query":"q"}`, "serpwiz: api_key is required"},
		{"bad time_period", "key", `{"query":"q","time_period":"last_decade"}`, "serpwiz: time_period must be one of"},
		{"overlong query", "key", fmt.Sprintf(`{"query":"%s"}`, strings.Repeat("a", serpWizMaxQueryRunes+1)), "serpwiz: query must be at most"},
	}, func(helper *HTTPHelper, apiKey string) einotool.InvokableTool {
		return newSerpWizTool(helper, apiKey, serpWizDefaults{})
	})
}

func TestSerpWiz_StatusAndRedirectHandling(t *testing.T) {
	t.Parallel()
	statusCases := []struct {
		code int
		want string
	}{
		{http.StatusBadRequest, "serpwiz: request rejected (400); check the query and parameters"},
		{http.StatusUnauthorized, "serpwiz: authentication failed (401); update the node's api_key"},
		{http.StatusPaymentRequired, "serpwiz: out of credits (402); top up or upgrade your SerpWiz account"},
		{http.StatusForbidden, "serpwiz: access denied (403); verify your SerpWiz account status"},
		{http.StatusTooManyRequests, "serpwiz: rate limited (429); retry later"},
		{http.StatusNotFound, "serpwiz: request failed (HTTP 404); retry later"},
		{http.StatusBadGateway, "serpwiz: search request failed; verify network access, then retry"},
	}
	for _, tc := range statusCases {
		t.Run(http.StatusText(tc.code), func(t *testing.T) {
			t.Parallel()
			helper, _, _ := mockSearchServer(t, tc.code, `{"error":{"message":"upstream-secret-marker"}}`)
			raw := assertSearchToolError(t, newSerpWizTool(helper, "key", serpWizDefaults{}), tc.want)
			if strings.Contains(raw, "upstream-secret-marker") {
				t.Fatalf("response leaked upstream body: %q", raw)
			}
		})
	}

	t.Run("no redirect", func(t *testing.T) {
		t.Parallel()
		transport, targetHits := mockRedirectServer(t, http.StatusFound)
		helper := newNoRedirectHTTPHelper()
		helper.client.Transport = transport
		if env, _ := invokeSearchTool(t, newSerpWizTool(helper, "secret-key", serpWizDefaults{}), `{"query":"ragflow"}`); !strings.Contains(env.Error, "HTTP 302") || targetHits.Load() != 0 {
			t.Fatalf("redirect error=%q targetHits=%d", env.Error, targetHits.Load())
		}
	})
}

func TestSerpWiz_CanvasResolutionAndOutputs(t *testing.T) {
	t.Parallel()
	state := runtime.NewCanvasState("run-serpwiz", "task-serpwiz")
	state.SetSys("query", "ragflow serpwiz")
	ctx := runtime.WithState(t.Context(), state)

	bound := newSerpWizTool(nil, "key", serpWizDefaults{Query: "sys.query"})
	resolved, err := bound.ResolveComponentInputs(ctx, map[string]any{"query": "upstream"})
	if err != nil || resolved["query"] != "ragflow serpwiz" {
		t.Fatalf("ResolveComponentInputs = %#v, err=%v", resolved, err)
	}
	if _, ok := bound.ComponentSpec().InputForm["sys.query"]; !ok {
		t.Fatalf("InputForm missing sys.query: %#v", bound.ComponentSpec().InputForm)
	}

	plain := NewSerpWizTool()
	env := map[string]any{
		"results": []any{
			map[string]any{"title": "RAGFlow", "url": "https://ragflow.io", "description": "RAG  engine\n"},
			map[string]any{"title": "Empty", "url": "https://example.com/empty", "description": "   "},
		},
	}
	outputs := plain.BuildComponentOutputs(env)
	formalized, _ := outputs["formalized_content"].(string)
	if _, hasJSON := outputs["json"]; !hasJSON || !strings.Contains(formalized, "https://ragflow.io") || !strings.Contains(formalized, "RAG engine") {
		t.Fatalf("unexpected outputs: %#v", outputs)
	}
	chunks, docAggs := plain.BuildReferences(t.Context(), env)
	if len(chunks) != 1 || len(docAggs) != 1 || chunks[0]["url"] != "https://ragflow.io" || chunks[0]["document_name"] != "RAGFlow" {
		t.Fatalf("unexpected references: chunks=%#v docAggs=%#v", chunks, docAggs)
	}
	if _, ok := plain.ComponentSpec().InputForm["query"]; !ok {
		t.Errorf("default InputForm missing query: %#v", plain.ComponentSpec().InputForm)
	}
}

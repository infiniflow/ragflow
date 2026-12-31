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
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	einotool "github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
)

type decodedToolSchemaProp struct {
	Type string   `json:"type"`
	Enum []string `json:"enum"`
}

func mockSearchServer(t *testing.T, status int, body string) (*HTTPHelper, *http.Request, *atomic.Int32) {
	t.Helper()
	var captured http.Request
	hits := &atomic.Int32{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		captured = *r.Clone(r.Context())
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return NewHTTPHelper().WithClient(&http.Client{Transport: rewriteHostTransport(srv.URL)}), &captured, hits
}

// mockRedirectServer answers every request with a redirect to a second server.
// It returns the transport to the first one and the request count of the second.
func mockRedirectServer(t *testing.T, status int) (http.RoundTripper, *atomic.Int32) {
	t.Helper()
	targetHits := &atomic.Int32{}
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { targetHits.Add(1) }))
	t.Cleanup(target.Close)
	source := httptest.NewServer(http.RedirectHandler(target.URL, status))
	t.Cleanup(source.Close)
	return rewriteHostTransport(source.URL), targetHits
}

func decodeSearchJSONEnvelope(t *testing.T, raw string) searchJSONEnvelope {
	t.Helper()
	var env searchJSONEnvelope
	if err := json.Unmarshal([]byte(raw), &env); err != nil {
		t.Fatalf("unmarshal search envelope %q: %v", raw, err)
	}
	return env
}

// invokeSearchTool runs a search tool and returns its decoded and raw envelope.
func invokeSearchTool(t *testing.T, searchTool einotool.InvokableTool, args string) (searchJSONEnvelope, string) {
	t.Helper()
	raw, err := searchTool.InvokableRun(t.Context(), args)
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	return decodeSearchJSONEnvelope(t, raw), raw
}

// invokeEnvelopeTool runs a tool whose envelope has keys of its own and decodes
// it. A Go error fails the test: recoverable errors must go back to the model.
func invokeEnvelopeTool(t *testing.T, tool einotool.InvokableTool, args string) map[string]any {
	t.Helper()
	raw, err := tool.InvokableRun(t.Context(), args)
	if err != nil {
		t.Fatalf("Go error %v: recoverable errors must go back to the model", err)
	}
	var envelope map[string]any
	if err := json.Unmarshal([]byte(raw), &envelope); err != nil {
		t.Fatalf("decode envelope %q: %v", raw, err)
	}
	return envelope
}

// envelopeErrorCase is a call whose failure must reach the model as _ERROR.
type envelopeErrorCase struct {
	name, args, body, wantErr string
	status                    int
	wantCalls                 int32
}

func runEnvelopeErrorCases(t *testing.T, newTool func(helper *HTTPHelper) einotool.InvokableTool, cases []envelopeErrorCase) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			helper, _, calls := mockSearchServer(t, tc.status, tc.body)
			envelope := invokeEnvelopeTool(t, newTool(helper), tc.args)
			if got, _ := envelope["_ERROR"].(string); !strings.Contains(got, tc.wantErr) {
				t.Errorf("_ERROR = %q, want it to contain %q", got, tc.wantErr)
			}
			if got := calls.Load(); got != tc.wantCalls {
				t.Errorf("upstream calls = %d, want %d", got, tc.wantCalls)
			}
		})
	}
}

// assertReferenceContains checks the text a reference hands to the prompt.
func assertReferenceContains(t *testing.T, chunk map[string]any, wants ...string) {
	t.Helper()
	content, _ := chunk["content"].(string)
	for _, want := range wants {
		if !strings.Contains(content, want) {
			t.Errorf("content missing %q:\n%s", want, content)
		}
	}
}

// assertSearchToolError runs a query and checks the error text of the envelope.
func assertSearchToolError(t *testing.T, searchTool einotool.InvokableTool, want string) string {
	t.Helper()
	env, raw := invokeSearchTool(t, searchTool, `{"query":"q"}`)
	if env.Error != want {
		t.Fatalf("error = %q, want %q", env.Error, want)
	}
	return raw
}

func assertTrimmedSearchResults(t *testing.T, env searchJSONEnvelope, wantLen int, wantURL, wantDate string) {
	t.Helper()
	if len(env.Results) != wantLen || env.Results[0]["url"] != wantURL || env.Results[0]["date"] != wantDate {
		t.Fatalf("trimmed results = %#v", env.Results)
	}
}

// searchGuardrailCase is an invocation that must end before any request. An
// empty wantErr expects an empty result without an error.
type searchGuardrailCase struct {
	name, apiKey, args, wantErr string
}

// runSearchGuardrailCases runs the blank-query and missing-key cases every
// keyed search tool shares, then the provider's own cases.
func runSearchGuardrailCases(t *testing.T, provider string, newTool func(helper *HTTPHelper, apiKey string) einotool.InvokableTool, own ...searchGuardrailCase) {
	t.Helper()
	shared := []searchGuardrailCase{
		{"blank query", "key", `{"query":"   "}`, ""},
		{"missing key", "  ", `{"query":"q"}`, provider + ": api_key is required"},
	}
	for _, tc := range append(shared, own...) {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			helper, _, hits := mockSearchServer(t, http.StatusOK, `{"results":[{"title":"x"}]}`)
			env, _ := invokeSearchTool(t, newTool(helper, tc.apiKey), tc.args)
			if !strings.HasPrefix(env.Error, tc.wantErr) || (tc.wantErr == "" && env.Error != "") || len(env.Results) != 0 {
				t.Fatalf("envelope = %#v, want error prefix %q", env, tc.wantErr)
			}
			if hits.Load() != 0 {
				t.Errorf("upstream hits = %d, want 0", hits.Load())
			}
		})
	}
}

func marshalToolSchemaJSON(t *testing.T, info *schema.ToolInfo) []byte {
	t.Helper()
	jsonSchema, err := info.ParamsOneOf.ToJSONSchema()
	if err != nil {
		t.Fatalf("ToJSONSchema: %v", err)
	}
	raw, err := json.Marshal(jsonSchema)
	if err != nil {
		t.Fatalf("marshal schema: %v", err)
	}
	return raw
}

func assertSearchToolSchema(t *testing.T, info *schema.ToolInfo, wantName string, wantProps, wantRequired []string) map[string]decodedToolSchemaProp {
	t.Helper()
	if info.Name != wantName {
		t.Errorf("Name = %q, want %q", info.Name, wantName)
	}
	raw := marshalToolSchemaJSON(t, info)
	var parsed struct {
		Properties map[string]decodedToolSchemaProp `json:"properties"`
		Required   []string                         `json:"required"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatalf("unmarshal schema: %v", err)
	}
	if got := slices.Sorted(maps.Keys(parsed.Properties)); !slices.Equal(got, wantProps) {
		t.Errorf("schema properties = %v, want %v", got, wantProps)
	}
	if !slices.Equal(parsed.Required, wantRequired) {
		t.Errorf("schema required = %v, want %v", parsed.Required, wantRequired)
	}
	return parsed.Properties
}

func assertBuildByNameRejects(t *testing.T, toolName string, invalidCases []map[string]any) {
	t.Helper()
	for _, bad := range invalidCases {
		if _, err := BuildByName(toolName, bad); err == nil {
			t.Errorf("BuildByName(%q, %v) succeeded, want error", toolName, bad)
		}
	}
}

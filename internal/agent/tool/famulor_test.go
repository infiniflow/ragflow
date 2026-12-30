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
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cloudwego/eino/components/tool"
	"github.com/eino-contrib/jsonschema"
)

type famulorRecorded struct {
	method string
	path   string
	query  string
	auth   string
	body   string
}

func newFamulorTestServer(t *testing.T, status int, response string, hits *atomic.Int32) (*httptest.Server, *famulorRecorded) {
	t.Helper()
	rec := &famulorRecorded{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits != nil {
			hits.Add(1)
		}
		raw, _ := io.ReadAll(r.Body)
		rec.method, rec.path, rec.query, rec.auth, rec.body = r.Method, r.URL.Path, r.URL.RawQuery, r.Header.Get("Authorization"), string(raw)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(response))
	}))
	t.Cleanup(srv.Close)
	return srv, rec
}

func newFamulorForTest(srv *httptest.Server, key string, defaults famulorDefaults) *FamulorTool {
	f := newFamulorTool(nil, key, defaults)
	if srv != nil {
		f.baseURL = srv.URL + "/api/v1"
	}
	return f
}

func runFamulor(t *testing.T, f *FamulorTool, args string) famulorEnvelope {
	t.Helper()
	out, err := f.InvokableRun(t.Context(), args)
	if err != nil {
		t.Fatalf("InvokableRun returned a Go error: %v", err)
	}
	var env famulorEnvelope
	if err := json.Unmarshal([]byte(out), &env); err != nil {
		t.Fatalf("decode envelope %q: %v", out, err)
	}
	return env
}

func TestFamulor_ReadOperationsHitCuratedEndpoints(t *testing.T) {
	cases := []struct {
		args      string
		method    string
		path      string
		wantQuery map[string]string
	}{
		{`{"operation":"get_account"}`, http.MethodGet, "/api/v1/me", nil},
		{`{"operation":"get_balance"}`, http.MethodGet, "/api/v1/balance", nil},
		{`{"operation":"list_assistants"}`, http.MethodGet, "/api/v1/assistants", map[string]string{"limit": "20"}},
		{`{"operation":"get_assistant","id":"a-1"}`, http.MethodGet, "/api/v1/assistants/a-1", nil},
		{`{"operation":"list_calls","assistant_id":"a-1","direction":"Outbound","search":"refund","limit":"5","offset":10}`, http.MethodGet, "/api/v1/calls", map[string]string{"assistant_id": "a-1", "direction": "outbound", "q": "refund", "limit": "5", "offset": "10"}},
		{`{"operation":"get_call","id":"c-1"}`, http.MethodGet, "/api/v1/calls/c-1", nil},
		{`{"operation":"list_campaigns","status":"running","top_n":3}`, http.MethodGet, "/api/v1/campaigns", map[string]string{"status": "running", "limit": "3"}},
		{`{"operation":"get_campaign","id":"k-1"}`, http.MethodGet, "/api/v1/campaigns/k-1", nil},
		{`{"operation":"list_campaign_leads","id":"k-1","status":"pending"}`, http.MethodGet, "/api/v1/campaigns/k-1/leads", map[string]string{"status": "pending"}},
		{`{"operation":"get_campaign_lead","id":"k-1","lead_id":"l-1"}`, http.MethodGet, "/api/v1/campaigns/k-1/leads/l-1", nil},
		{`{"operation":"list_leads","search":"anna","campaign_id":"k-1"}`, http.MethodGet, "/api/v1/leads", map[string]string{"search": "anna", "campaign_id": "k-1"}},
		{`{"operation":"list_phone_numbers"}`, http.MethodGet, "/api/v1/phone-numbers", nil},
		{`{"operation":"get_phone_number","id":"p-1"}`, http.MethodGet, "/api/v1/phone-numbers/p-1", nil},
		{`{"operation":"list_knowledge_bases","limit":500}`, http.MethodGet, "/api/v1/knowledge-bases", map[string]string{"limit": "200"}},
		{`{"operation":"get_knowledge_base","id":"kb-1"}`, http.MethodGet, "/api/v1/knowledge-bases/kb-1", nil},
		{`{"operation":"list_voices","search":"de"}`, http.MethodGet, "/api/v1/voices", map[string]string{"search": "de"}},
		{`{"operation":"list_history"}`, http.MethodGet, "/api/v1/history", nil},
	}
	for _, tc := range cases {
		t.Run(tc.path+" "+tc.args, func(t *testing.T) {
			srv, rec := newFamulorTestServer(t, http.StatusOK, `{"data":[{"id":"x"}],"meta":{"pagination":{"total":1}}}`, nil)
			f := newFamulorForTest(srv, "fam_test-key", famulorDefaults{})
			env := runFamulor(t, f, tc.args)
			if env.Error != "" {
				t.Fatalf("_ERROR = %q", env.Error)
			}
			if rec.method != tc.method || rec.path != tc.path {
				t.Fatalf("request = %s %s, want %s %s", rec.method, rec.path, tc.method, tc.path)
			}
			if rec.auth != "Bearer fam_test-key" {
				t.Fatalf("Authorization = %q", rec.auth)
			}
			query, _ := parseQuery(rec.query)
			for key, want := range tc.wantQuery {
				if query[key] != want {
					t.Fatalf("query %s = %q, want %q (raw %q)", key, query[key], want, rec.query)
				}
			}
			if string(env.Data) != `[{"id":"x"}]` || len(env.Meta) == 0 {
				t.Fatalf("envelope data=%s meta=%s", env.Data, env.Meta)
			}
		})
	}
}

func parseQuery(raw string) (map[string]string, error) {
	out := map[string]string{}
	if raw == "" {
		return out, nil
	}
	for _, pair := range strings.Split(raw, "&") {
		key, value, _ := strings.Cut(pair, "=")
		out[key] = strings.ReplaceAll(value, "+", " ")
	}
	return out, nil
}

func TestFamulor_DefaultOperationListsOperationsWithoutCallingAPI(t *testing.T) {
	var hits atomic.Int32
	srv, _ := newFamulorTestServer(t, http.StatusOK, `{}`, &hits)
	f := newFamulorForTest(srv, "", famulorDefaults{})
	env := runFamulor(t, f, "")
	if env.Error != "" || env.Operation != "list_operations" {
		t.Fatalf("envelope = %+v", env)
	}
	var catalog struct {
		Operations []famulorOperation `json:"operations"`
		Allowed    bool               `json:"write_actions_allow"`
	}
	if err := json.Unmarshal(env.Data, &catalog); err != nil {
		t.Fatalf("decode catalog: %v", err)
	}
	if len(catalog.Operations) != len(famulorOperations) || catalog.Allowed {
		t.Fatalf("catalog = %+v", catalog)
	}
	if hits.Load() != 0 {
		t.Fatalf("list_operations made %d HTTP requests", hits.Load())
	}
}

func TestFamulor_WriteOperationsBlockedUnlessAllowed(t *testing.T) {
	writes := []string{
		`{"operation":"create_lead","phone":"+4930123456"}`,
		`{"operation":"add_campaign_leads","id":"k-1","phone":"+4930123456"}`,
		`{"operation":"update_campaign_lead","id":"k-1","lead_id":"l-1","name":"Anna"}`,
		`{"operation":"create_call","assistant_id":"a-1","to_number":"+4930123456"}`,
	}
	for _, args := range writes {
		var hits atomic.Int32
		srv, _ := newFamulorTestServer(t, http.StatusOK, `{"data":{}}`, &hits)
		f := newFamulorForTest(srv, "fam_test-key", famulorDefaults{})
		env := runFamulor(t, f, args)
		if !strings.Contains(env.Error, "write actions are disabled") {
			t.Fatalf("%s: _ERROR = %q, want write actions disabled", args, env.Error)
		}
		if hits.Load() != 0 {
			t.Fatalf("%s: blocked write still sent %d requests", args, hits.Load())
		}
	}

	// A node default that names a write operation is gated the same way.
	var hits atomic.Int32
	srv, _ := newFamulorTestServer(t, http.StatusOK, `{"data":{}}`, &hits)
	f := newFamulorForTest(srv, "fam_test-key", famulorDefaults{Operation: "create_call"})
	if env := runFamulor(t, f, `{"assistant_id":"a-1","to_number":"+4930123456"}`); !strings.Contains(env.Error, "write actions are disabled") || hits.Load() != 0 {
		t.Fatalf("node default write: env=%+v hits=%d", env, hits.Load())
	}
}

func TestFamulor_WriteOperationsWhenAllowed(t *testing.T) {
	cases := []struct {
		args   string
		method string
		path   string
		body   string
	}{
		{`{"operation":"create_lead","phone":"+4930123456","name":"Anna","tags":"vip, lead"}`, http.MethodPost, "/api/v1/leads", `{"name":"Anna","phone":"+4930123456","tags":["vip","lead"]}`},
		{`{"operation":"create_lead","email":"anna@example.test","custom_fields":"{\"city\":\"Kempten\"}"}`, http.MethodPost, "/api/v1/leads", `{"custom_fields":{"city":"Kempten"},"email":"anna@example.test"}`},
		{`{"operation":"add_campaign_leads","id":"k-1","leads":[{"phone":"+4930123456"},{"phone":"+4930654321"}]}`, http.MethodPost, "/api/v1/campaigns/k-1/leads", `[{"phone":"+4930123456"},{"phone":"+4930654321"}]`},
		{`{"operation":"update_campaign_lead","id":"k-1","lead_id":"l-1","name":"Anna B"}`, http.MethodPatch, "/api/v1/campaigns/k-1/leads/l-1", `{"name":"Anna B"}`},
		{`{"operation":"create_call","assistant_id":"a-1","to_number":"+4930123456","variables":{"topic":"demo"}}`, http.MethodPost, "/api/v1/calls", `{"assistant_id":"a-1","to_number":"+4930123456","variables":{"topic":"demo"}}`},
	}
	for _, tc := range cases {
		srv, rec := newFamulorTestServer(t, http.StatusOK, `{"data":{"id":"new"}}`, nil)
		f := newFamulorForTest(srv, "fam_test-key", famulorDefaults{AllowWriteActions: true})
		env := runFamulor(t, f, tc.args)
		if env.Error != "" {
			t.Fatalf("%s: _ERROR = %q", tc.args, env.Error)
		}
		if rec.method != tc.method || rec.path != tc.path {
			t.Fatalf("%s: request = %s %s, want %s %s", tc.args, rec.method, rec.path, tc.method, tc.path)
		}
		if strings.TrimSpace(rec.body) != tc.body {
			t.Fatalf("%s: body = %s, want %s", tc.args, rec.body, tc.body)
		}
	}
}

func TestFamulor_ValidationErrorsSendNothing(t *testing.T) {
	cases := map[string]string{
		`{"operation":"get_call"}`:                                    "id is required",
		`{"operation":"get_call","id":"../me"}`:                       "not a valid id",
		`{"operation":"get_campaign_lead","id":"k-1"}`:                "lead_id is required",
		`{"operation":"delete_everything"}`:                           "operation must be one of",
		`{"operation":"create_lead","name":"Anna"}`:                   "needs phone or email",
		`{"operation":"create_call","assistant_id":"a-1"}`:            "to_number is required",
		`{"operation":"update_campaign_lead","id":"k","lead_id":"l"}`: "needs at least one",
		`not json`: "parse arguments",
	}
	for args, want := range cases {
		var hits atomic.Int32
		srv, _ := newFamulorTestServer(t, http.StatusOK, `{}`, &hits)
		f := newFamulorForTest(srv, "fam_test-key", famulorDefaults{AllowWriteActions: true})
		env := runFamulor(t, f, args)
		if !strings.Contains(env.Error, want) {
			t.Errorf("%s: _ERROR = %q, want %q", args, env.Error, want)
		}
		if hits.Load() != 0 {
			t.Errorf("%s: invalid call sent %d requests", args, hits.Load())
		}
	}
}

func TestFamulor_MissingKeyAndAPIErrors(t *testing.T) {
	var hits atomic.Int32
	srv, _ := newFamulorTestServer(t, http.StatusOK, `{}`, &hits)
	f := newFamulorForTest(srv, "  ", famulorDefaults{})
	if env := runFamulor(t, f, `{"operation":"get_balance"}`); !strings.Contains(env.Error, "API key is missing") || hits.Load() != 0 {
		t.Fatalf("missing key: env=%+v hits=%d", env, hits.Load())
	}

	for status, want := range map[int]string{
		http.StatusUnauthorized:    "authentication failed (401)",
		http.StatusNotFound:        "not found (404)",
		http.StatusTooManyRequests: "rate limited (429)",
		http.StatusBadRequest:      "HTTP 400",
	} {
		srv, _ := newFamulorTestServer(t, status, `{"message":"detail for fam_secret-key"}`, nil)
		f := newFamulorForTest(srv, "fam_secret-key", famulorDefaults{})
		out, _ := f.InvokableRun(t.Context(), `{"operation":"get_call","id":"c-1"}`)
		if !strings.Contains(out, want) || !strings.Contains(out, "detail for") {
			t.Errorf("status %d: output = %s, want %q", status, out, want)
		}
		if strings.Contains(out, "fam_secret-key") {
			t.Errorf("status %d: output leaks the API key: %s", status, out)
		}
	}
}

func TestFamulor_RedirectIsNotFollowedAndKeyIsRedacted(t *testing.T) {
	var targetHits atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		targetHits.Add(1)
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(target.Close)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusFound)
	}))
	t.Cleanup(srv.Close)
	f := newFamulorForTest(srv, "fam_test-key", famulorDefaults{})
	env := runFamulor(t, f, `{"operation":"get_balance"}`)
	if !strings.Contains(env.Error, "redirect") || targetHits.Load() != 0 {
		t.Fatalf("redirect: env=%+v target hits=%d", env, targetHits.Load())
	}

	echo, _ := newFamulorTestServer(t, http.StatusOK, `{"data":{"echo":"fam_test-key"}}`, nil)
	out, _ := newFamulorForTest(echo, "fam_test-key", famulorDefaults{}).InvokableRun(t.Context(), `{"operation":"get_account"}`)
	if strings.Contains(out, "fam_test-key") || !strings.Contains(out, famulorRedacted) {
		t.Fatalf("echoed key not redacted: %s", out)
	}
}

func TestFamulor_SchemaHidesAPIKeyAndComponentOutputs(t *testing.T) {
	f := newFamulorTool(nil, "fam_test-key", famulorDefaults{})
	info, err := f.Info(t.Context())
	if err != nil {
		t.Fatalf("Info: %v", err)
	}
	if info.Name != "famulor" {
		t.Fatalf("tool name = %q", info.Name)
	}
	js := toolJSONSchema(t, info)
	schemaJSON, _ := json.Marshal(js)
	if strings.Contains(string(schemaJSON), "api_key") {
		t.Fatalf("model schema exposes api_key: %s", schemaJSON)
	}
	if !strings.Contains(string(schemaJSON), "create_call") {
		t.Fatalf("model schema lacks operation enum: %s", schemaJSON)
	}
	spec := f.ComponentSpec()
	if _, ok := spec.Outputs["formalized_content"]; !ok {
		t.Fatalf("component outputs = %v", spec.Outputs)
	}
	outputs := f.BuildComponentOutputs(map[string]any{"_ERROR": "famulor: boom"})
	if outputs["formalized_content"] != "famulor: boom" {
		t.Fatalf("error outputs = %v", outputs)
	}
	outputs = f.BuildComponentOutputs(map[string]any{"operation": "get_balance", "data": map[string]any{"credits_balance": 3.0}})
	if !strings.Contains(outputs["formalized_content"].(string), "credits_balance") {
		t.Fatalf("outputs = %v", outputs)
	}
}

func TestBuildFamulorTool_NodeParams(t *testing.T) {
	built, err := BuildByName("Famulor", map[string]any{
		"api_key":             "fam_node",
		"operation":           " List_Assistants ",
		"top_n":               float64(7),
		"allow_write_actions": true,
		"outputs":             map[string]any{},
	})
	if err != nil {
		t.Fatalf("BuildByName(Famulor): %v", err)
	}
	f, ok := built.(*FamulorTool)
	if !ok {
		t.Fatalf("built %T, want *FamulorTool", built)
	}
	if f.apiKey != "fam_node" || f.defaults.Operation != "list_assistants" || f.defaults.Limit != 7 || !f.defaults.AllowWriteActions {
		t.Fatalf("tool = %+v defaults=%+v", f.apiKey, f.defaults)
	}
	if _, err := BuildByName("famulor", nil); err != nil {
		t.Fatalf("BuildByName(famulor, nil): %v", err)
	}
	for _, params := range []map[string]any{
		{"api_key": 1},
		{"operation": "drop_all"},
		{"operation": 3},
		{"top_n": 0},
		{"top_n": 201},
		{"allow_write_actions": "yes"},
	} {
		if _, err := BuildByName("famulor", params); err == nil {
			t.Errorf("BuildByName(famulor, %v) succeeded, want error", params)
		}
	}
}

func queryToolJSONSchema(t *testing.T, tested tool.BaseTool) *jsonschema.Schema {
	t.Helper()
	info, err := tested.Info(t.Context())
	if err != nil {
		t.Fatalf("Info: %v", err)
	}
	return toolJSONSchema(t, info)
}

func TestFamulor_StructuredArgsAreStringsInSchema(t *testing.T) {
	js := queryToolJSONSchema(t, newFamulorTool(nil, "", famulorDefaults{}))
	raw, _ := json.Marshal(js)
	var parsed struct {
		Properties map[string]struct {
			Type string `json:"type"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatalf("decode schema: %v", err)
	}
	for _, name := range []string{"tags", "custom_fields", "leads", "lead", "variables"} {
		if got := parsed.Properties[name].Type; got != "string" {
			t.Errorf("schema type of %s = %q, want string", name, got)
		}
	}
}

func TestFamulor_NodeDefaultsPrefillBlankArguments(t *testing.T) {
	srv, rec := newFamulorTestServer(t, http.StatusOK, `{"data":{}}`, nil)
	f := newFamulorForTest(srv, "fam_test-key", famulorDefaults{Operation: "get_campaign_lead", ID: "k-1", LeadID: "l-1"})
	if env := runFamulor(t, f, `{}`); env.Error != "" || rec.path != "/api/v1/campaigns/k-1/leads/l-1" {
		t.Fatalf("node ids: env=%+v path=%s", env, rec.path)
	}
	// A model argument wins over the node setting.
	f = newFamulorForTest(srv, "fam_test-key", famulorDefaults{Operation: "list_calls", AssistantID: "a-node", Search: "node"})
	if env := runFamulor(t, f, `{"search":"model"}`); env.Error != "" || !strings.Contains(rec.query, "assistant_id=a-node") || !strings.Contains(rec.query, "q=model") {
		t.Fatalf("node filters: env=%+v query=%s", env, rec.query)
	}
	f = newFamulorForTest(srv, "fam_test-key", famulorDefaults{AllowWriteActions: true, AssistantID: "a-1", ToNumber: "+4930123456"})
	if env := runFamulor(t, f, `{"operation":"create_call"}`); env.Error != "" || !strings.Contains(rec.body, `"to_number":"+4930123456"`) {
		t.Fatalf("node create_call: env=%+v body=%s", env, rec.body)
	}
}

func TestFamulor_TimeoutAdviceDependsOnWrite(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(2 * time.Second):
		}
	}))
	t.Cleanup(srv.Close)
	f := newFamulorForTest(srv, "fam_test-key", famulorDefaults{AllowWriteActions: true})
	run := func(args string) string {
		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
		defer cancel()
		out, err := f.InvokableRun(ctx, args)
		if err != nil {
			t.Fatalf("InvokableRun: %v", err)
		}
		return out
	}
	if out := run(`{"operation":"get_balance"}`); !strings.Contains(out, "retry") {
		t.Fatalf("read timeout = %s, want retry advice", out)
	}
	out := run(`{"operation":"create_call","assistant_id":"a-1","to_number":"+4930123456"}`)
	if strings.Contains(out, "; retry") || !strings.Contains(out, "do not repeat it") {
		t.Fatalf("write timeout = %s, want no-retry advice", out)
	}
}

func TestFamulor_KeepsLargeIntegersExact(t *testing.T) {
	srv, rec := newFamulorTestServer(t, http.StatusOK, `{"data":{}}`, nil)
	f := newFamulorForTest(srv, "fam_test-key", famulorDefaults{AllowWriteActions: true})
	env := runFamulor(t, f, `{"operation":"create_lead","phone":"+4930123456","custom_fields":"{\"crm_id\":9007199254740993}"}`)
	if env.Error != "" || !strings.Contains(rec.body, "9007199254740993") {
		t.Fatalf("env=%+v body=%s", env, rec.body)
	}
	if !f.ComponentSpec().PreserveJSONNumbers {
		t.Fatal("PreserveJSONNumbers = false, want exact integers in Canvas outputs")
	}
}

func TestFamulor_CanvasNodeOffersOnlyCompletableOperations(t *testing.T) {
	form := newFamulorTool(nil, "", famulorDefaults{}).ComponentSpec().InputForm["operation"].(map[string]any)
	options := form["options"].([]string)
	for _, hidden := range []string{"create_lead", "add_campaign_leads", "update_campaign_lead"} {
		if slices.Contains(options, hidden) {
			t.Errorf("Canvas node offers %s, whose payload its form cannot collect", hidden)
		}
	}
	for _, kept := range []string{"list_calls", "get_call", "create_call"} {
		if !slices.Contains(options, kept) {
			t.Errorf("Canvas node lacks %s", kept)
		}
	}
	if len(famulorOperationNames) != len(famulorBuilders)+1 {
		t.Fatalf("%d operations but %d request builders", len(famulorOperationNames), len(famulorBuilders))
	}
}

func TestBuildFamulorTool_NodeTextParams(t *testing.T) {
	built, err := BuildByName("famulor", map[string]any{
		"api_key": "fam_node", "id": " k-1 ", "lead_id": "l-1", "assistant_id": "a-1", "to_number": "+4930123456", "search": "anna",
	})
	if err != nil {
		t.Fatalf("BuildByName: %v", err)
	}
	d := built.(*FamulorTool).defaults
	if d.ID != "k-1" || d.LeadID != "l-1" || d.AssistantID != "a-1" || d.ToNumber != "+4930123456" || d.Search != "anna" {
		t.Fatalf("defaults = %+v", d)
	}
	for _, key := range []string{"id", "lead_id", "assistant_id", "to_number", "search"} {
		if _, err := BuildByName("famulor", map[string]any{key: 7}); err == nil {
			t.Errorf("BuildByName(famulor, {%s: 7}) succeeded, want error", key)
		}
	}
}

func TestFamulor_DecodeRejectsTrailingData(t *testing.T) {
	for _, raw := range []string{`{"crm_id":1}]`, `{"crm_id":1}}`, `[1]]`, `1 2`} {
		if value, err := famulorDecode([]byte(raw)); err == nil {
			t.Errorf("famulorDecode(%s) = %#v, want error", raw, value)
		}
	}
	if _, err := famulorDecode([]byte(`{"crm_id":1} `)); err != nil {
		t.Errorf("valid JSON with trailing whitespace rejected: %v", err)
	}
}

func TestFamulor_RedactsJSONEscapedAPIKey(t *testing.T) {
	escaped := `fam_\u0074est-key`
	cases := []struct {
		status int
		body   string
	}{
		{http.StatusOK, `{"data":{"echo":"` + escaped + `","` + escaped + `":["` + escaped + `"],"big":9007199254740993},"meta":{"echo":"` + escaped + `"}}`},
		{http.StatusBadRequest, `{"message":"bad key ` + escaped + `"}`},
	}
	for _, tc := range cases {
		srv, _ := newFamulorTestServer(t, tc.status, tc.body, nil)
		out, err := newFamulorForTest(srv, "fam_test-key", famulorDefaults{}).InvokableRun(t.Context(), `{"operation":"get_account"}`)
		if err != nil {
			t.Fatalf("InvokableRun: %v", err)
		}
		if strings.Contains(out, "fam_test-key") || strings.Contains(out, escaped) || !strings.Contains(out, famulorRedacted) {
			t.Errorf("status %d: escaped key not redacted: %s", tc.status, out)
		}
		if tc.status == http.StatusOK && !strings.Contains(out, "9007199254740993") {
			t.Errorf("large integer changed: %s", out)
		}
	}
	plain := []byte(`{"data": "line\nbreak"}`)
	if got := newFamulorForTest(nil, "fam_test-key", famulorDefaults{}).redact(plain); string(got) != string(plain) {
		t.Errorf("unrelated response changed: %s", got)
	}
}

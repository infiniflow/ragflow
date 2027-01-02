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
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"ragflow/internal/agent/runtime"
)

func contextDevFixture(t *testing.T, handler http.HandlerFunc) (*contextDevExtractTool, *atomic.Int32) {
	t.Helper()
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		handler(w, r)
	}))
	t.Cleanup(server.Close)
	base, err := BuildByName("ContextDevExtract", map[string]any{"api_key": "  fixture-key ", "url": "{sys.query}"})
	if err != nil {
		t.Fatal(err)
	}
	extract := base.(*contextDevExtractTool)
	extract.client.Transport = rewriteHostTransport(server.URL)
	return extract, &calls
}

func TestContextDevExtract(t *testing.T) {
	const page = "https://example.org/article"
	extract, calls := contextDevFixture(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.RequestURI() != "/v1/web/scrape" || r.Header.Get("Authorization") != "Bearer fixture-key" || r.Header.Get("Content-Type") != "application/json" {
			t.Error("unexpected request method, URL, or headers")
		}
		var payload map[string]any
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Error(err)
		}
		if anySearchJSON(payload) != `{"formats":{"markdown":true},"sharedParams":{"mainContentOnly":true},"timeoutOpts":{"milliseconds":60000},"url":"https://example.org/article"}` {
			t.Error("expected a single Markdown request for the resolved node URL")
		}
		io.WriteString(w, `{"url":"https://example.org/final","metadata":{"title":"Field guide"},"markdown":{"requested":true,"success":true,"data":"# 雨\n\nRain"},"request_id":"3f1c2a6e-8b62-43c7-b007-0f47b8cd013c"}`)
	})
	info, err := extract.Info(t.Context())
	if err != nil || info.Name != "contextdev_extract" {
		t.Fatalf("unexpected tool definition: %v", err)
	}
	params, err := info.ParamsOneOf.ToJSONSchema()
	if err != nil || params.Properties.Len() != 1 || len(params.Required) != 1 || params.Required[0] != "url" || calls.Load() != 0 {
		t.Fatal("discovery must expose only the URL and make no request")
	}
	state := runtime.NewCanvasState("run", "task")
	state.SetSys("query", page)
	ctx := runtime.WithState(t.Context(), state)
	args, err := extract.ResolveComponentInputs(ctx, map[string]any{"url": "https://example.org/upstream"})
	if err != nil || args["url"] != page {
		t.Fatalf("node URL was not resolved: %v", err)
	}
	out, err := extract.InvokableRun(ctx, anySearchJSON(args))
	if err != nil || calls.Load() != 1 {
		t.Fatalf("expected one request: %v", err)
	}
	var result webExtractEnvelope
	if err := json.Unmarshal([]byte(out), &result); err != nil || result.Error != "" || result.URL != "https://example.org/final" ||
		result.Title != "Field guide" || result.Content != "# 雨\n\nRain" || result.ContentChars != 9 || result.Truncated || result.RequestID == "" {
		t.Fatalf("bad page: %s", out)
	}
	var envelope map[string]any
	if err := json.Unmarshal([]byte(out), &envelope); err != nil {
		t.Fatal(err)
	}
	chunks, docs := extract.BuildReferences(ctx, envelope)
	if len(chunks) != 1 || len(docs) != 1 || chunks[0]["content"] != result.Content || docs[0]["url"] != result.URL {
		t.Fatal("expected a citation that preserves the source and Markdown")
	}
	outputs := extract.BuildComponentOutputs(envelope)
	if !strings.Contains(outputs["formalized_content"].(string), result.Content) || outputs["json"].(map[string]any)["url"] != result.URL {
		t.Fatal("missing canvas outputs")
	}
	t.Logf("one POST, %s: %q, %d characters, %d citation", result.URL, result.Content, result.ContentChars, len(chunks))
}

func TestContextDevExtractRejectsLocalInputs(t *testing.T) {
	extract, calls := contextDevFixture(t, func(http.ResponseWriter, *http.Request) { t.Error("unexpected request") })
	for _, input := range []string{`{}`, `{"url":"http://localhost/"}`, `{"url":"https://user:pass@example.org/"}`, `{"url":"https://example.org/{sys.query}"}`, `{"url":"https://example.org/fixture-key"}`} {
		out, err := extract.InvokableRun(t.Context(), input)
		if err != nil || !strings.Contains(out, "_ERROR") || strings.Contains(out, "fixture-key") {
			t.Errorf("expected safe local error: %v %s", err, out)
		}
	}
	extract.apiKey = ""
	out, err := extract.InvokableRun(t.Context(), `{"url":"https://example.org", "api_key":"model-supplied"}`)
	if err != nil || !strings.Contains(out, "api_key is required") || calls.Load() != 0 {
		t.Fatal("the model cannot supply credentials")
	}
}

func TestContextDevExtractFailure(t *testing.T) {
	for _, tc := range []struct {
		status int
		body   string
	}{
		{307, "fixture-key"}, {401, "fixture-key"}, {429, "fixture-key"}, {503, "fixture-key"},
		{200, "bad JSON"}, {200, `{"url":"https://example.org","markdown":{"success":false,"message":"fixture-key"}}`},
		{200, `{"url":"https://example.org","markdown":{"success":true,"data":"fixture-key"}}`},
		{200, `{"url":"https://example.org","markdown":{"success":true,"data":"fixture\\-key"}}`},
		{200, `{"url":"https://example.org","metadata":{"title":"fixture-key"},"markdown":{"success":true,"data":"article"}}`},
		{200, `{"url":"https://example.org","markdown":{"success":true,"data":"article"}}` + strings.Repeat(" ", searchMaxResponseBytes)},
		{200, `{"url":"http://127.0.0.1/","markdown":{"success":true,"data":"private"}}`},
	} {
		t.Run(fmt.Sprint(tc.status), func(t *testing.T) {
			extract, calls := contextDevFixture(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Location", "/redirect")
				w.WriteHeader(tc.status)
				io.WriteString(w, tc.body)
			})
			out, err := extract.InvokableRun(t.Context(), `{"url":"https://example.org"}`)
			if err != nil || !strings.Contains(out, "_ERROR") || strings.Contains(out, "fixture-key") || calls.Load() != 1 {
				t.Fatalf("unsafe response or repeated request: %s, %v", out, err)
			}
		})
	}
}

func TestContextDevExtractCancelled(t *testing.T) {
	extract, _ := contextDevFixture(t, func(http.ResponseWriter, *http.Request) { t.Error("unexpected request") })
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	out, err := extract.InvokableRun(ctx, `{"url":"https://example.org"}`)
	if err != nil || !strings.Contains(out, "_ERROR") || strings.Contains(out, "fixture-key") {
		t.Fatalf("expected a safe cancellation: %s %v", out, err)
	}
}

func TestContextDevExtractLimits(t *testing.T) {
	extract, _ := contextDevFixture(t, func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, `{"url":"https://example.org","metadata":{"title":"%s"},"markdown":{"success":true,"data":"%s"},"request_id":"invalid"}`,
			strings.Repeat("雨", 501), strings.Repeat("雨", 50001))
	})
	out, err := extract.InvokableRun(t.Context(), `{"url":"https://example.org"}`)
	var result webExtractEnvelope
	if err != nil || json.Unmarshal([]byte(out), &result) != nil || !result.Truncated || result.RequestID != "" ||
		result.ContentChars != 50000 || result.Content != strings.Repeat("雨", 50000) || result.Title != strings.Repeat("雨", 500) {
		t.Fatal("expected bounded Unicode content and no invalid request ID")
	}
}

func TestContextDevExtractSettings(t *testing.T) {
	for _, params := range []map[string]any{{"url": 42}, {"api_key": true}, {"api_key": "fixture-key\ninvalid"}} {
		if _, err := BuildByName("ContextDevExtract", params); err == nil || strings.Contains(err.Error(), "fixture-key") {
			t.Fatal("bad settings should be rejected without echoing the key")
		}
	}
}

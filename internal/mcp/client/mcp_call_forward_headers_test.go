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

package mcpclient

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"ragflow/internal/mcp/forwardheaders"
)

// TestCallToolForwardsContextHeaders checks that headers carried on the context
// reach the MCP server on tools/call, and that an explicitly configured header
// keeps priority over a forwarded one.
func TestCallToolForwardsContextHeaders(t *testing.T) {
	defer allowLoopbackForTests(t)()

	const (
		requestIDHeader = "X-Request-Id"
		configuredName  = "X-Configured"
	)
	var (
		gotRequestID  string
		gotConfigured string
	)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		body, _ := io.ReadAll(r.Body)
		var req jsonRPCRequest
		_ = json.Unmarshal(body, &req)
		w.Header().Set("Content-Type", "application/json")
		switch req.Method {
		case "initialize":
			w.Header().Set(sessionHeader, "forward-session")
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":0,"result":{"protocolVersion":"2025-03-26"}}`))
		case "tools/call":
			gotRequestID = r.Header.Get(requestIDHeader)
			gotConfigured = r.Header.Get(configuredName)
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":2,"result":{"content":[{"type":"text","text":"ok"}]}}`))
		default:
			w.WriteHeader(http.StatusAccepted)
		}
	}))
	defer srv.Close()

	ctx := forwardheaders.With(t.Context(), map[string]string{
		requestIDHeader: "req-42",
		configuredName:  "from-request",
	})
	res, err := CallTool(ctx, CallOptions{
		URL:        srv.URL,
		ToolName:   "echo",
		Arguments:  json.RawMessage(`{"msg":"hi"}`),
		Headers:    map[string]string{configuredName: "from-config"},
		HTTPClient: srv.Client(),
		Timeout:    2 * time.Second,
	})
	if err != nil {
		t.Fatalf("CallTool: %v", err)
	}
	if res.Text != "ok" {
		t.Errorf("Text=%q, want ok", res.Text)
	}
	if gotRequestID != "req-42" {
		t.Errorf("%s=%q, want the forwarded value", requestIDHeader, gotRequestID)
	}
	if gotConfigured != "from-config" {
		t.Errorf("%s=%q, want the configured value to win", configuredName, gotConfigured)
	}
}

// TestCallToolRefusesForwardedHeadersOverCleartextHTTP pins the transport
// guard: a forwarded header makes the request header-bearing, and header-bearing
// requests to http:// endpoints are refused. Without this the feature would leak
// request context over plain HTTP.
func TestCallToolRefusesForwardedHeadersOverCleartextHTTP(t *testing.T) {
	defer allowLoopbackForTests(t)()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected %s request: the call must fail before it is sent", r.Method)
	}))
	defer srv.Close()

	ctx := forwardheaders.With(t.Context(), map[string]string{"X-Request-Id": "req-42"})
	_, err := CallTool(ctx, CallOptions{
		URL:        srv.URL,
		ToolName:   "echo",
		Arguments:  json.RawMessage(`{"msg":"hi"}`),
		HTTPClient: srv.Client(),
		Timeout:    2 * time.Second,
	})
	if err == nil || !strings.Contains(err.Error(), "cleartext http") {
		t.Fatalf("CallTool error=%v, want the cleartext http refusal", err)
	}
}

// TestCallToolWithoutForwardedHeadersKeepsConfiguredHeaders guards the default
// path: with nothing on the context the outbound headers are unchanged.
func TestCallToolWithoutForwardedHeadersKeepsConfiguredHeaders(t *testing.T) {
	defer allowLoopbackForTests(t)()

	var gotHeader string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		body, _ := io.ReadAll(r.Body)
		var req jsonRPCRequest
		_ = json.Unmarshal(body, &req)
		w.Header().Set("Content-Type", "application/json")
		switch req.Method {
		case "initialize":
			w.Header().Set(sessionHeader, "plain-session")
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":0,"result":{"protocolVersion":"2025-03-26"}}`))
		case "tools/call":
			gotHeader = r.Header.Get("X-Token")
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":2,"result":{"content":[{"type":"text","text":"ok"}]}}`))
		default:
			w.WriteHeader(http.StatusAccepted)
		}
	}))
	defer srv.Close()

	_, err := CallTool(t.Context(), CallOptions{
		URL:        srv.URL,
		ToolName:   "echo",
		Arguments:  json.RawMessage(`{"msg":"hi"}`),
		Headers:    map[string]string{"X-Token": "configured"},
		HTTPClient: srv.Client(),
		Timeout:    2 * time.Second,
	})
	if err != nil {
		t.Fatalf("CallTool: %v", err)
	}
	if gotHeader != "configured" {
		t.Errorf("X-Token=%q, want the configured value", gotHeader)
	}
}

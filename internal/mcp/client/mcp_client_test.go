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
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"ragflow/internal/common"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// allowLoopbackForTests overrides the SSRF guard's resolver so 127.0.0.1
// targets used by httptest are accepted by AssertURLSafe.
func allowLoopbackForTests(t *testing.T) func() {
	t.Helper()
	orig := common.LookupHost
	common.LookupHost = func(host string) ([]string, error) {
		// Return a public IPv4 so the guard sees the host as global; the
		// httptest server is on loopback, but we connect via raw URL.
		return []string{"8.8.8.8"}, nil
	}
	return func() { common.LookupHost = orig }
}

func TestFetchToolsDoesNotFollowRedirectToUnvalidatedHost(t *testing.T) {
	var targetRequests atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targetRequests.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()

	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusFound)
	}))
	defer source.Close()

	const hostname = "public.example"
	original := common.AssertURLSafe
	common.AssertURLSafe = func(string) (string, string, error) {
		return hostname, "127.0.0.1", nil
	}
	defer func() { common.AssertURLSafe = original }()

	_, err := FetchTools(t.Context(), FetchOptions{
		URL:        "http://" + hostname + ":" + strings.TrimPrefix(source.URL, "http://127.0.0.1:"),
		ServerType: TransportStreamableHTTP,
		Timeout:    time.Second,
	})
	if err == nil {
		t.Fatal("FetchTools unexpectedly followed redirect")
	}
	if got := targetRequests.Load(); got != 0 {
		t.Fatalf("unvalidated target received %d requests, want 0", got)
	}
}

func TestStreamableSessionCleanupBudget(t *testing.T) {
	for _, tc := range []struct {
		name    string
		timeout time.Duration
		want    time.Duration
	}{
		{name: "shorter operation timeout", timeout: 100 * time.Millisecond, want: 100 * time.Millisecond},
		{name: "cleanup timeout cap", timeout: 30 * time.Second, want: 5 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := streamableSessionCleanupBudget(tc.timeout); got != tc.want {
				t.Errorf("streamableSessionCleanupBudget(%s)=%s, want %s", tc.timeout, got, tc.want)
			}
		})
	}
}

func TestFetchToolsStreamableHTTPJSON(t *testing.T) {
	defer allowLoopbackForTests(t)()

	var initCount, listCount, notifyCount, deleteCount int32
	var mu sync.Mutex
	var requestOrder []string
	recordRequest := func(method string) {
		mu.Lock()
		defer mu.Unlock()
		requestOrder = append(requestOrder, method)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer fetch-token" {
			t.Errorf("Authorization=%q, want rendered header", got)
		}
		if got := r.Header.Get("X-Template"); got != "cost $5" {
			t.Errorf("X-Template=%q, want safe-substituted header", got)
		}
		if r.Method == http.MethodDelete {
			atomic.AddInt32(&deleteCount, 1)
			recordRequest(http.MethodDelete)
			if got := r.Header.Get(sessionHeader); got != "test-session" {
				t.Errorf("DELETE session header=%q, want test-session", got)
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.Method != http.MethodPost {
			t.Errorf("request method=%s, want POST or DELETE", r.Method)
			http.Error(w, "unexpected method", http.StatusMethodNotAllowed)
			return
		}
		body, _ := io.ReadAll(r.Body)
		var req map[string]interface{}
		if err := json.Unmarshal(body, &req); err != nil {
			// testing.T's Fatal* must run on the test goroutine; surface the
			// failure via Errorf and bail the handler out instead.
			t.Errorf("invalid request body: %v", err)
			http.Error(w, "bad body", http.StatusBadRequest)
			return
		}
		method, _ := req["method"].(string)
		recordRequest(method)
		if method != "initialize" {
			if got := r.Header.Get(sessionHeader); got != "test-session" {
				t.Errorf("%s session header=%q, want test-session", method, got)
			}
		}
		switch method {
		case "initialize":
			atomic.AddInt32(&initCount, 1)
			w.Header().Set(sessionHeader, "test-session")
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%v,"result":{"capabilities":{}}}`, req["id"])
		case "notifications/initialized":
			atomic.AddInt32(&notifyCount, 1)
			w.WriteHeader(http.StatusAccepted)
		case "tools/list":
			page := atomic.AddInt32(&listCount, 1)
			if got := r.Header.Get(sessionHeader); got != "test-session" {
				t.Errorf("expected session header to be propagated, got %q", got)
			}
			w.Header().Set("Content-Type", "application/json")
			if page == 1 {
				fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%v,"result":{"tools":[{"name":"search","description":"Find docs","inputSchema":{"type":"object"}}],"nextCursor":"opaque+/="}}`, req["id"])
			} else {
				params, _ := req["params"].(map[string]any)
				if params["cursor"] != "opaque+/=" || req["id"] != float64(2) {
					t.Errorf("unexpected next page: %v", req)
				}
				fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%v,"result":{"tools":[{"name":"fetch"}]}}`, req["id"])
			}
		default:
			http.Error(w, "unexpected method", http.StatusBadRequest)
		}
	}))
	defer srv.Close()

	tools, err := FetchTools(t.Context(), FetchOptions{
		URL:        srv.URL,
		ServerType: TransportStreamableHTTP,
		Headers: map[string]string{
			"${header_name}": "Bearer $token",
			"X-Template":     "cost $$5",
			sessionHeader:    "stale-session",
		},
		Variables: map[string]string{
			"header_name": "Authorization",
			"token":       "fetch-token",
		},
		HTTPClient: srv.Client(),
		Timeout:    2 * time.Second,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := len(tools); got != 2 {
		t.Fatalf("expected 2 tools, got %d", got)
	}
	if tools[0].Name != "search" || tools[0].Description != "Find docs" {
		t.Errorf("tool 0 = %+v", tools[0])
	}
	if tools[1].Name != "fetch" {
		t.Errorf("tool 1 = %+v", tools[1])
	}
	if atomic.LoadInt32(&initCount) != 1 || atomic.LoadInt32(&notifyCount) != 1 || atomic.LoadInt32(&listCount) != 2 || atomic.LoadInt32(&deleteCount) != 1 {
		t.Errorf("expected 1 init / 1 notify / 2 list / 1 delete, got %d/%d/%d/%d", initCount, notifyCount, listCount, deleteCount)
	}
	mu.Lock()
	gotOrder := strings.Join(requestOrder, ",")
	mu.Unlock()
	if want := "initialize,notifications/initialized,tools/list,tools/list,DELETE"; gotOrder != want {
		t.Errorf("request order=%q, want %q", gotOrder, want)
	}
}

func TestFetchToolsStreamableHTTPErrorResponse(t *testing.T) {
	defer allowLoopbackForTests(t)()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req map[string]interface{}
		_ = json.Unmarshal(body, &req)
		if req["method"] == "initialize" {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%v,"error":{"code":-32600,"message":"bad init"}}`, req["id"])
			return
		}
		w.WriteHeader(http.StatusAccepted)
	}))
	defer srv.Close()

	_, err := FetchTools(t.Context(), FetchOptions{
		URL:        srv.URL,
		ServerType: TransportStreamableHTTP,
		HTTPClient: srv.Client(),
		Timeout:    2 * time.Second,
	})
	if err == nil || !strings.Contains(err.Error(), "bad init") {
		t.Fatalf("expected MCP error to surface, got %v", err)
	}
}

func TestFetchToolsSSE(t *testing.T) {
	defer allowLoopbackForTests(t)()

	type ssePush struct {
		event string
		data  string
	}
	pushes := make(chan ssePush, 4)

	mux := http.NewServeMux()
	mux.HandleFunc("/sse", func(w http.ResponseWriter, r *http.Request) {
		flusher, ok := w.(http.Flusher)
		if !ok {
			t.Errorf("response writer is not a flusher")
			http.Error(w, "no flusher", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		fmt.Fprintf(w, "event: endpoint\ndata: /messages\n\n")
		flusher.Flush()
		ctx := r.Context()
		for {
			select {
			case p := <-pushes:
				if p.event != "" {
					fmt.Fprintf(w, "event: %s\n", p.event)
				}
				fmt.Fprintf(w, "data: %s\n\n", p.data)
				flusher.Flush()
			case <-ctx.Done():
				return
			}
		}
	})
	mux.HandleFunc("/messages", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req map[string]interface{}
		if err := json.Unmarshal(body, &req); err != nil {
			t.Errorf("invalid request body: %v", err)
			http.Error(w, "bad body", http.StatusBadRequest)
			return
		}
		switch req["method"] {
		case "initialize":
			pushes <- ssePush{event: "message", data: fmt.Sprintf(`{"jsonrpc":"2.0","id":%v,"result":{"capabilities":{}}}`, req["id"])}
		case "notifications/initialized":
		case "tools/list":
			params, _ := req["params"].(map[string]any)
			if params["cursor"] == "next" {
				if req["id"] != float64(2) {
					t.Errorf("unexpected second request ID: %v", req["id"])
				}
				pushes <- ssePush{event: "message", data: fmt.Sprintf(`{"jsonrpc":"2.0","id":%v,"result":{"tools":[{"name":"ragflow_retrieval","inputSchema":{"type":"object"}}]}}`, req["id"])}
			} else {
				pushes <- ssePush{event: "message", data: fmt.Sprintf(`{"jsonrpc":"2.0","id":%v,"result":{"tools":[{"name":"alpha"}],"nextCursor":"next"}}`, req["id"])}
			}
		}
		w.WriteHeader(http.StatusAccepted)
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	tools, err := FetchTools(t.Context(), FetchOptions{
		URL:        srv.URL + "/sse",
		ServerType: TransportSSE,
		HTTPClient: srv.Client(),
		Timeout:    3 * time.Second,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(tools) != 2 || tools[0].Name != "alpha" || tools[1].Name != "ragflow_retrieval" {
		t.Fatalf("expected [alpha, ragflow_retrieval], got %+v", tools)
	}
}

func TestFetchToolsUnsupportedType(t *testing.T) {
	defer allowLoopbackForTests(t)()
	_, err := FetchTools(t.Context(), FetchOptions{
		URL:        "https://example.com",
		ServerType: "stdio",
		Timeout:    time.Second,
	})
	if err == nil || !strings.Contains(err.Error(), "unsupported MCP server type") {
		t.Fatalf("expected unsupported-type error, got %v", err)
	}
}

func TestFetchToolsEmptyURL(t *testing.T) {
	_, err := FetchTools(t.Context(), FetchOptions{URL: "", ServerType: TransportSSE})
	if err == nil || !strings.Contains(err.Error(), "invalid url") {
		t.Fatalf("expected Invalid url error, got %v", err)
	}
}

func TestSubstituteTemplate(t *testing.T) {
	vars := map[string]string{"token": "abc123", "name": "search", "nested": "${name}"}
	for _, tc := range []struct {
		name string
		in   string
		want string
	}{
		{name: "braced", in: "Bearer ${token}", want: "Bearer abc123"},
		{name: "unbraced", in: "X-$name", want: "X-search"},
		{name: "escaped dollar", in: "cost $$5", want: "cost $5"},
		{name: "unknown", in: "Bearer ${missing}", want: "Bearer ${missing}"},
		{name: "multiple", in: "${name}-${token}", want: "search-abc123"},
		{name: "non recursive", in: "$nested", want: "${name}"},
		{name: "malformed braced", in: "${name", want: "${name"},
		{name: "invalid identifier", in: "${1name}", want: "${1name}"},
		{name: "literal dollar", in: "no-var$", want: "no-var$"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := substituteTemplate(tc.in, vars); got != tc.want {
				t.Errorf("substituteTemplate(%q)=%q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestNormalizeID(t *testing.T) {
	if got := normalizeID(json.Number("1")); got != "1" {
		t.Errorf("got %q", got)
	}
	if got := normalizeID(1); got != "1" {
		t.Errorf("got %q", got)
	}
	if got := normalizeID("abc"); got != "abc" {
		t.Errorf("got %q", got)
	}
	if got := normalizeID(nil); got != "" {
		t.Errorf("got %q", got)
	}
}

func TestFetchToolsRepeatedCursor(t *testing.T) {
	defer allowLoopbackForTests(t)()
	var pages atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req jsonRPCRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch req.Method {
		case "initialize":
			fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%v,"result":{}}`, req.ID)
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
		case "tools/list":
			if pages.Add(1) > 2 {
				http.Error(w, "cursor loop", 400)
				return
			}
			fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%v,"result":{"tools":[{"name":"partial"}],"nextCursor":"same"}}`, req.ID)
		}
	}))
	defer srv.Close()
	tools, err := FetchTools(t.Context(), FetchOptions{URL: srv.URL, ServerType: TransportStreamableHTTP, HTTPClient: srv.Client()})
	if err == nil || !strings.Contains(err.Error(), "cursor") || len(tools) != 0 || pages.Load() != 2 {
		t.Fatalf("pages=%d tools=%v err=%v", pages.Load(), tools, err)
	}
}

func TestListToolsRejectsOversizedCatalog(t *testing.T) {
	tools, err := listTools(func(req jsonRPCRequest) (*jsonRPCResponse, error) {
		if req.ID == 1 {
			return &jsonRPCResponse{Result: json.RawMessage(`{"tools":[{"name":"first"}],"nextCursor":"next"}`)}, nil
		}
		result := []byte(`{"tools":[]}`)
		result = append(result, strings.Repeat(" ", maxResponseBytes-len(result))...)
		return &jsonRPCResponse{Result: result}, nil
	})
	if err == nil || !strings.Contains(err.Error(), "8 MiB") || len(tools) != 0 {
		t.Fatalf("returned partial catalog: %v, %v", tools, err)
	}
}

// TestReadJSONRPCFromSSERejectsOversizedEvent: the streamable-HTTP JSON path
// stops at maxResponseBytes, and an inline SSE stream must too, otherwise one
// endless data: line is buffered whole until the request times out.
func TestReadJSONRPCFromSSERejectsOversizedEvent(t *testing.T) {
	huge := `data: {"jsonrpc":"2.0","id":1,"result":{"x":"` + strings.Repeat("a", maxResponseBytes+1) + `"}}` + "\n\n"
	if _, err := readJSONRPCFromSSE(strings.NewReader(huge), 1); err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("oversized SSE event: err = %v, want a size error", err)
	}

	small := `data: {"jsonrpc":"2.0","id":1,"result":{"ok":true}}` + "\n\n"
	if res, err := readJSONRPCFromSSE(strings.NewReader(small), 1); err != nil || res == nil {
		t.Fatalf("small SSE event: res = %v, err = %v", res, err)
	}

	// Keep-alive comments are separate blocks and must not use up the next
	// event's budget, even when together they pass the limit.
	keepAlive := strings.Repeat(": "+strings.Repeat("k", 64<<10)+"\n\n", 160)
	if res, err := readJSONRPCFromSSE(strings.NewReader(keepAlive+small), 1); err != nil || res == nil {
		t.Fatalf("event after %d bytes of keep-alive comments: res = %v, err = %v", len(keepAlive), res, err)
	}
}

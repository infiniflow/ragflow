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

package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"ragflow/internal/permission"
)

type headerTransport struct {
	base http.RoundTripper
	key  string
}

func (t headerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+t.key)
	return t.base.RoundTrip(r)
}
func clientSession(t *testing.T, url, transport, key string) *sdk.ClientSession {
	t.Helper()
	client := sdk.NewClient(&sdk.Implementation{Name: "parity-test", Version: "1"}, nil)
	hc := &http.Client{Transport: headerTransport{http.DefaultTransport, key}}
	var tr sdk.Transport
	if transport == "sse" {
		tr = &sdk.SSEClientTransport{Endpoint: url + "/sse", HTTPClient: hc}
	} else {
		tr = &sdk.StreamableClientTransport{Endpoint: url + "/mcp", HTTPClient: hc}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	t.Cleanup(cancel)
	ss, err := client.Connect(ctx, tr, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ss.Close() })
	return ss
}
func TestSDKTransportsAndTools(t *testing.T) {
	for _, mode := range []string{"json", "stream", "sse"} {
		t.Run(mode, func(t *testing.T) {
			var retrieval RetrievalRequest
			var directoryCalls atomic.Int32
			factory := func() Connector {
				return NewServiceConnector(
					func(ctx context.Context, page, size int) ([]map[string]any, int64, error) {
						directoryCalls.Add(1)
						user := permission.UserIDFromContext(ctx)
						if user == "empty" {
							return nil, 0, nil
						}
						return []map[string]any{{"id": user, "name": "Dataset", "description": nil}}, 1, nil
					}, func(context.Context, int, int, string, bool) ([]map[string]any, int64, error) {
						directoryCalls.Add(1)
						return nil, 0, nil
					},
					func(ctx context.Context, req RetrievalRequest) (*RetrievalOutput, error) {
						retrieval = req
						return &RetrievalOutput{Chunks: []map[string]any{}, QueryInfo: map[string]any{"question": req.Question}, Pagination: map[string]any{}}, nil
					})
			}
			h := NewHandler(func(_ context.Context, key string) (string, error) {
				if key == "" || key == "invalid" {
					return "", fmt.Errorf("denied")
				}
				return key, nil
			}, factory, Options{true, true, mode == "json"})
			hs := httptest.NewServer(h)
			defer hs.Close()
			defer h.Close()
			ss := clientSession(t, hs.URL, mode, "alice")
			tools, err := ss.ListTools(t.Context(), nil)
			if err != nil || len(tools.Tools) != 3 {
				t.Fatalf("tools=%v err=%v", tools, err)
			}
			if tools.CacheScope != "private" {
				t.Fatalf("cacheScope=%q", tools.CacheScope)
			}
			var expected []*sdk.Tool
			if err := json.Unmarshal(toolsJSON, &expected); err != nil {
				t.Fatal(err)
			}
			if directoryCalls.Load() != 0 {
				t.Fatal("tool discovery read user directories")
			}
			byName := map[string]*sdk.Tool{}
			for _, def := range expected {
				byName[def.Name] = def
			}
			for _, tool := range tools.Tools {
				def := byName[tool.Name]
				if def == nil || def.Description != tool.Description {
					t.Fatalf("unexpected tool: %+v", tool)
				}
				got, _ := json.Marshal(tool.InputSchema)
				want, _ := json.Marshal(def.InputSchema)
				if string(got) != string(want) {
					t.Fatalf("schema mismatch: %s vs %s", got, want)
				}
				if tool.OutputSchema != nil {
					t.Fatalf("text tool %s advertises structured output", tool.Name)
				}
				if tool.Name == "ragflow_retrieval" {
					var schema struct {
						Properties map[string]json.RawMessage `json:"properties"`
					}
					if err := json.Unmarshal(got, &schema); err != nil {
						t.Fatal(err)
					}
					if _, ok := schema.Properties["force_refresh"]; ok {
						t.Fatal("retrieval advertises force_refresh")
					}
				}
			}
			result, err := ss.CallTool(t.Context(), &sdk.CallToolParams{Name: "ragflow_retrieval", Arguments: map[string]any{"question": "hello", "dataset_ids": []string{"ds-1"}}})
			if err != nil || result.IsError {
				t.Fatalf("retrieval: %v %v", result, err)
			}
			assertSingleJSON := func(result *sdk.CallToolResult, key string) {
				t.Helper()
				if len(result.Content) != 1 || result.StructuredContent != nil {
					t.Fatalf("expected one text result: %+v", result)
				}
				var decoded map[string]any
				if err := json.Unmarshal([]byte(result.Content[0].(*sdk.TextContent).Text), &decoded); err != nil || decoded[key] == nil {
					t.Fatalf("missing %s: %+v %v", key, result, err)
				}
			}
			assertSingleJSON(result, "chunks")
			if !retrieval.Compact || !retrieval.SharedSource || retrieval.MaxChars != 1600 || retrieval.Page != 1 || retrieval.PageSize != 10 || retrieval.TopK != 1024 || retrieval.SimilarityThreshold != .2 || retrieval.VectorSimilarityWeight != .3 {
				t.Fatalf("defaults: %+v", retrieval)
			}
			for _, name := range []string{"ragflow_list_datasets", "ragflow_list_chats"} {
				result, err := ss.CallTool(t.Context(), &sdk.CallToolParams{Name: name})
				if err != nil || result.IsError {
					t.Fatalf("%s: %v %v", name, result, err)
				}
				if name == "ragflow_list_chats" {
					b, _ := json.Marshal(result)
					if !strings.Contains(string(b), `"text":""`) {
						t.Fatalf("empty text missing: %s", b)
					}
				}
			}
			invalid := []map[string]any{
				{}, {"question": 3, "search_all": true}, {"question": " ", "search_all": true},
				{"question": "x"}, {"question": "x", "search_all": false},
				{"question": "x", "dataset_ids": []string{"a"}, "search_all": true},
			}
			for _, fields := range []map[string]any{
				{"dataset_ids": nil}, {"dataset_ids": []string{}}, {"dataset_ids": []string{" "}}, {"dataset_ids": []any{3}},
				{"max_chars": 0}, {"max_chars": 511}, {"max_chars": 100001}, {"compact": "true"},
				{"page": 0}, {"page": 1.5}, {"page_size": 101}, {"top_k": 1025}, {"keyword": "true"},
				{"similarity_threshold": -1}, {"force_refresh": true}, {"force_refresh": false},
			} {
				fields["question"] = "x"
				if _, ok := fields["dataset_ids"]; !ok {
					fields["dataset_ids"] = []string{"ds-1"}
				}
				invalid = append(invalid, fields)
			}
			for _, args := range invalid {
				result, err := ss.CallTool(t.Context(), &sdk.CallToolParams{Name: "ragflow_retrieval", Arguments: args})
				if err != nil || !result.IsError {
					t.Fatalf("invalid input accepted: %v result=%v err=%v", args, result, err)
				}
			}
			if retrieval.Question != "hello" {
				t.Fatalf("invalid input reached retrieval: %+v", retrieval)
			}
			result, err = ss.CallTool(t.Context(), &sdk.CallToolParams{Name: "ragflow_retrieval", Arguments: map[string]any{"question": "all", "search_all": true, "compact": false}})
			if err != nil || result.IsError || !retrieval.SearchAll || retrieval.Compact || retrieval.MaxChars != 0 {
				t.Fatalf("explicit all with full output: %+v %v %v", retrieval, result, err)
			}
			empty := clientSession(t, hs.URL, mode, "empty")
			result, err = empty.CallTool(t.Context(), &sdk.CallToolParams{Name: "ragflow_list_datasets"})
			if err != nil || result.IsError || result.Content[0].(*sdk.TextContent).Text != "" {
				t.Fatalf("empty: %v %v", result, err)
			}
		})
	}
}
func TestCredential(t *testing.T) {
	for _, header := range []string{"Authorization", "api_key", "X-API-Key", "Api-Key"} {
		h := http.Header{}
		value := " secret "
		if header == "Authorization" {
			value = " bEaReR secret "
		}
		h.Set(header, value)
		if got := Credential(h); got != "secret" {
			t.Fatalf("%s=%q", header, got)
		}
	}
	if Credential(http.Header{"Authorization": []string{"Basic secret"}}) != "" {
		t.Fatal("accepted Basic")
	}
}
func TestConnectorPaginationAndNulls(t *testing.T) {
	var pages, sizes []int
	c := NewServiceConnector(func(_ context.Context, page, size int) ([]map[string]any, int64, error) {
		pages = append(pages, page)
		sizes = append(sizes, size)
		return []map[string]any{{"id": fmt.Sprint(page)}}, 2, nil
	}, nil, nil)
	text, err := c.ListDatasets(t.Context(), 1, 10)
	if err != nil || !reflect.DeepEqual(pages, []int{1}) || !strings.Contains(text, `"description":null`) {
		t.Fatalf("pages=%v text=%s err=%v", pages, text, err)
	}
	_, err = c.ListDatasets(t.Context(), 3, 1000)
	if err != nil || sizes[len(sizes)-1] != 100 {
		t.Fatalf("cap: %v %v", sizes, err)
	}
}

func TestConcurrentTenantsAndSSEOwnership(t *testing.T) {
	h := NewHandler(func(_ context.Context, key string) (string, error) {
		if key != "alice" && key != "bob" {
			return "", fmt.Errorf("denied")
		}
		return key, nil
	}, func() Connector {
		return NewServiceConnector(func(ctx context.Context, _, _ int) ([]map[string]any, int64, error) {
			user := permission.UserIDFromContext(ctx)
			return []map[string]any{{"id": user}}, 1, nil
		}, func(context.Context, int, int, string, bool) ([]map[string]any, int64, error) {
			return nil, 0, nil
		}, nil)
	}, Options{true, true, true})
	hs := httptest.NewServer(h)
	defer hs.Close()
	defer h.Close()
	for _, transport := range []string{"sse", "json"} {
		a := clientSession(t, hs.URL, transport, "alice")
		b := clientSession(t, hs.URL, transport, "bob")
		errs := make(chan error, 2)
		for i, ss := range []*sdk.ClientSession{a, b} {
			go func() {
				expected := []string{"alice", "bob"}[i]
				for range 5 {
					res, err := ss.CallTool(t.Context(), &sdk.CallToolParams{Name: "ragflow_list_datasets"})
					if err != nil {
						errs <- err
						return
					}
					if res.IsError || !strings.Contains(res.Content[0].(*sdk.TextContent).Text, expected) {
						errs <- fmt.Errorf("identity leak: %v", res)
						return
					}
				}
				errs <- nil
			}()
		}
		for range 2 {
			if err := <-errs; err != nil {
				t.Fatal(err)
			}
		}
		a.Close()
		b.Close()
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", hs.URL+"/sse", nil)
	req.Header.Set("X-API-Key", "alice")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	reader := bufio.NewReader(resp.Body)
	var endpoint string
	for endpoint == "" {
		line, err := reader.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasPrefix(line, "data: ") {
			endpoint = strings.TrimSpace(strings.TrimPrefix(line, "data: "))
		}
	}
	for _, key := range []string{"bob", "invalid", "alice"} {
		request, _ := http.NewRequestWithContext(t.Context(), "POST", hs.URL+endpoint, strings.NewReader(`{"jsonrpc":"2.0","method":"notifications/initialized"}`))
		request.Header.Set("Authorization", "Bearer "+key)
		request.Header.Set("Content-Type", "application/json")
		r, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		want := map[string]int{"bob": 404, "invalid": 401, "alice": 202}[key]
		if r.StatusCode != want {
			t.Fatalf("%s got %d want %d", key, r.StatusCode, want)
		}
	}
	h.Close()
	done := make(chan error, 1)
	go func() { _, err := io.Copy(io.Discard, reader); done <- err }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("shutdown did not close SSE")
	}
}

func TestProtocolErrorsAndCancellation(t *testing.T) {
	started := make(chan context.Context, 1)
	h := NewHandler(func(_ context.Context, key string) (string, error) { return key, nil }, func() Connector {
		return NewServiceConnector(func(context.Context, int, int) ([]map[string]any, int64, error) {
			return nil, 0, nil
		}, func(context.Context, int, int, string, bool) ([]map[string]any, int64, error) {
			return nil, 0, nil
		}, func(ctx context.Context, _ RetrievalRequest) (*RetrievalOutput, error) {
			started <- ctx
			<-ctx.Done()
			return nil, ctx.Err()
		})
	}, Options{true, true, true})
	hs := httptest.NewServer(h)
	defer hs.Close()
	defer h.Close()
	for _, tc := range []struct {
		method, path, body, accept, content string
		status                              int
	}{
		{"GET", "/mcp", "", "application/json", "application/json", 405},
		{"DELETE", "/mcp", "", "application/json", "application/json", 405},
		{"POST", "/mcp", `{"jsonrpc":"2.0","method":"notifications/initialized"}`, "application/json, text/event-stream", "application/json", 202},
		{"POST", "/mcp", `{`, "application/json, text/event-stream", "application/json", 400},
		{"POST", "/mcp", `{}`, "application/json, text/event-stream", "text/plain", 415},
	} {
		req, _ := http.NewRequest(tc.method, hs.URL+tc.path, strings.NewReader(tc.body))
		req.Header.Set("Authorization", "Bearer alice")
		req.Header.Set("Accept", tc.accept)
		req.Header.Set("Content-Type", tc.content)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if res.StatusCode != tc.status {
			t.Fatalf("%s %s: %d %s", tc.method, tc.path, res.StatusCode, body)
		}
	}
	ss := clientSession(t, hs.URL, "json", "alice")
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		ss.CallTool(ctx, &sdk.CallToolParams{Name: "ragflow_retrieval", Arguments: map[string]any{"question": "x", "dataset_ids": []string{"ds-1"}}})
	}()
	var callctx context.Context
	select {
	case callctx = <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("call did not start")
	}
	if deadline, ok := callctx.Deadline(); !ok || time.Until(deadline) > 60*time.Second {
		t.Fatal("missing tool deadline")
	}
	cancel()
	select {
	case <-callctx.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("cancellation did not reach service")
	}
	<-done
}

func TestTransportsRejectLoopbackDNSRebinding(t *testing.T) {
	for _, path := range []string{"/sse", "/messages/", "/mcp"} {
		for _, tc := range []struct {
			local, host string
			blocked     bool
		}{
			{"127.0.0.1", "attacker.example", true}, {"::1", "localhost.attacker.example", true},
			{"127.0.0.1", "localhost:9382", false}, {"::1", "[::1]:9382", false},
			{"127.0.0.1", "127.0.0.2:9382", false}, {"192.0.2.1", "mcp.example", false},
		} {
			t.Run(path+tc.local+tc.host, func(t *testing.T) {
				called := false
				h := NewHandler(func(context.Context, string) (string, error) { called = true; return "", fmt.Errorf("no credentials") }, nil, Options{true, true, true})
				defer h.Close()
				r := httptest.NewRequest(http.MethodGet, "http://"+tc.host+path, nil)
				r.Header.Set("Origin", "http://"+tc.host)
				r = r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, &net.TCPAddr{IP: net.ParseIP(tc.local), Port: 9382}))
				w := httptest.NewRecorder()
				h.ServeHTTP(w, r)
				want := http.StatusUnauthorized
				if tc.blocked {
					want = http.StatusForbidden
				}
				if w.Code != want || called == tc.blocked {
					t.Fatalf("status=%d authorization called=%v; want status=%d", w.Code, called, want)
				}
			})
		}
	}
}

func TestRetrievalMetadataConditionSchema(t *testing.T) {
	var got RetrievalRequest
	var calls atomic.Int32
	factory := func() Connector {
		return NewServiceConnector(nil, nil, func(_ context.Context, req RetrievalRequest) (*RetrievalOutput, error) {
			calls.Add(1)
			got = req
			return &RetrievalOutput{Chunks: []map[string]any{}, QueryInfo: map[string]any{}, Pagination: map[string]any{}}, nil
		})
	}
	h := NewHandler(func(_ context.Context, key string) (string, error) { return key, nil }, factory, Options{true, true, true})
	hs := httptest.NewServer(h)
	defer hs.Close()
	defer h.Close()

	ss := clientSession(t, hs.URL, "json", "alice")

	// Valid payload: explicit logic, multi-type values, and valueless empty operator.
	validArgs := map[string]any{
		"question":    "travel limits",
		"dataset_ids": []string{"ds-1"},
		"metadata_condition": map[string]any{
			"logic": "or",
			"conditions": []map[string]any{
				{"name": "department", "comparison_operator": "=", "value": "finance"},
				{"name": "year", "comparison_operator": ">=", "value": 2025},
				{"name": "tags", "comparison_operator": "in", "value": []any{"policy", "travel"}},
				{"name": "archived", "comparison_operator": "empty"},
			},
		},
	}
	result, err := ss.CallTool(t.Context(), &sdk.CallToolParams{Name: "ragflow_retrieval", Arguments: validArgs})
	if err != nil || result.IsError {
		t.Fatalf("valid metadata_condition rejected: result=%+v err=%v", result, err)
	}
	if calls.Load() != 1 || got.MetadataCondition == nil {
		t.Fatalf("expected connector call with MetadataCondition, calls=%d req=%+v", calls.Load(), got)
	}
	if got.MetadataCondition.Logic != "or" || len(got.MetadataCondition.Conditions) != 4 {
		t.Fatalf("unexpected decoded metadata_condition: %+v", got.MetadataCondition)
	}
	if got.MetadataCondition.Conditions[0].Name != "department" || got.MetadataCondition.Conditions[0].ComparisonOperator != "=" || got.MetadataCondition.Conditions[0].Value != "finance" {
		t.Fatalf("unexpected condition[0]: %+v", got.MetadataCondition.Conditions[0])
	}
	if got.MetadataCondition.Conditions[1].Value != float64(2025) {
		t.Fatalf("unexpected numeric value: %#v", got.MetadataCondition.Conditions[1].Value)
	}
	if !reflect.DeepEqual(got.MetadataCondition.Conditions[2].Value, []any{"policy", "travel"}) {
		t.Fatalf("unexpected array value: %#v", got.MetadataCondition.Conditions[2].Value)
	}
	if got.MetadataCondition.Conditions[3].Value != nil {
		t.Fatalf("expected nil value for empty operator, got %#v", got.MetadataCondition.Conditions[3].Value)
	}

	// Default logic when omitted.
	result, err = ss.CallTool(t.Context(), &sdk.CallToolParams{
		Name: "ragflow_retrieval",
		Arguments: map[string]any{
			"question":    "travel limits",
			"dataset_ids": []string{"ds-1"},
			"metadata_condition": map[string]any{
				"conditions": []map[string]any{
					{"name": "author", "comparison_operator": "contains", "value": "alice"},
				},
			},
		},
	})
	if err != nil || result.IsError || got.MetadataCondition == nil || got.MetadataCondition.Logic != "and" {
		t.Fatalf("default logic check failed: req=%+v result=%+v err=%v", got.MetadataCondition, result, err)
	}

	beforeInvalid := calls.Load()
	invalidPayloads := []map[string]any{
		{},
		{"conditions": []any{}},
		{"logic": "xor", "conditions": []map[string]any{{"name": "a", "comparison_operator": "=", "value": "1"}}},
		{"extra": true, "conditions": []map[string]any{{"name": "a", "comparison_operator": "=", "value": "1"}}},
		{"conditions": []map[string]any{{"comparison_operator": "=", "value": "1"}}},
		{"conditions": []map[string]any{{"name": " ", "comparison_operator": "=", "value": "1"}}},
		{"conditions": []map[string]any{{"name": "a", "comparison_operator": "regex", "value": ".*"}}},
		{"conditions": []map[string]any{{"name": "a", "comparison_operator": "=", "value": map[string]any{"nested": 1}}}},
		{"conditions": []map[string]any{{"name": "a", "comparison_operator": "=", "value": "1", "unknown": true}}},
	}
	for _, mc := range invalidPayloads {
		result, err := ss.CallTool(t.Context(), &sdk.CallToolParams{
			Name: "ragflow_retrieval",
			Arguments: map[string]any{
				"question":           "x",
				"dataset_ids":        []string{"ds-1"},
				"metadata_condition": mc,
			},
		})
		if err != nil || !result.IsError {
			t.Fatalf("invalid metadata_condition accepted: %#v result=%+v err=%v", mc, result, err)
		}
	}
	if calls.Load() != beforeInvalid {
		t.Fatalf("invalid metadata_condition reached connector: calls=%d want=%d", calls.Load(), beforeInvalid)
	}
}

func BenchmarkMCPLoopbackRequest(b *testing.B) {
	h := NewHandler(func(context.Context, string) (string, error) { return "user", nil }, nil, Options{true, true, true})
	defer h.Close()
	r := httptest.NewRequest(http.MethodGet, "http://localhost/unknown", nil)
	r = r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 9382}))
	b.ReportAllocs()
	for b.Loop() {
		h.ServeHTTP(httptest.NewRecorder(), r)
	}
}

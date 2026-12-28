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
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	memorypkg "ragflow/internal/memory"
)

type fakeMemoryConnector struct {
	mu      sync.Mutex
	target  string
	queries []string
	gotReq  *memorypkg.SearchRequest
}

func (f *fakeMemoryConnector) SearchMemoryRecords(_ context.Context, memoryID string, req *memorypkg.SearchRequest) (*memorypkg.SearchResponse, *memorypkg.Error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.target = memoryID
	f.queries = append(f.queries, req.Query)
	copied := *req
	f.gotReq = &copied
	return &memorypkg.SearchResponse{Results: []memorypkg.SearchItem{{
		ID: "7", Type: memorypkg.RecordTypeRaw, Origin: memorypkg.OriginHook,
		Content: "hello world", ValidAt: "2026-12-24 10:00:00",
	}}}, nil
}

func (f *fakeMemoryConnector) GetMemoryRecord(_ context.Context, memoryID, id string) (*memorypkg.Record, *memorypkg.Error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.target = memoryID
	return &memorypkg.Record{ID: id, Type: memorypkg.RecordTypeRaw, Content: "complete body", ValidAt: "2026-12-24 10:00:00"}, nil
}

func TestMemoryMCPGroupExposesThreeFixedScopeTools(t *testing.T) {
	connector := &fakeMemoryConnector{}
	h := NewMemoryHandler(func(_ context.Context, key string) (string, error) {
		if key != "alice" {
			return "", fmt.Errorf("denied")
		}
		return key, nil
	}, connector, "mem-1", Options{StreamableHTTP: true, JSONResponse: true})
	ts := httptest.NewServer(h)
	defer ts.Close()
	defer h.Close()
	session := clientSession(t, ts.URL, "stream", "alice")

	res, err := session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Tools) != 3 {
		t.Fatalf("tools = %d, want 3", len(res.Tools))
	}
	names := map[string]map[string]json.RawMessage{}
	for _, tool := range res.Tools {
		if !memorypkg.IsDesktopMemoryTool(tool.Name) {
			t.Fatalf("unexpected tool %q", tool.Name)
		}
		raw, _ := json.Marshal(tool.InputSchema)
		var schema struct {
			Properties map[string]json.RawMessage `json:"properties"`
			Required   []string                   `json:"required"`
		}
		_ = json.Unmarshal(raw, &schema)
		for _, forbidden := range []string{"memory_id", "server_url", "scope", "fact_options"} {
			if _, has := schema.Properties[forbidden]; has {
				t.Fatalf("tool %s exposes %s argument", tool.Name, forbidden)
			}
		}
		for _, allowed := range []string{"query", "limit", "preview_chars", "host", "agent_id", "session_id", "user_id"} {
			if tool.Name == "memory_read_record" {
				if _, has := schema.Properties[allowed]; has {
					t.Fatalf("read_record exposes search argument %s", allowed)
				}
			} else if _, has := schema.Properties[allowed]; !has {
				t.Fatalf("search tool %s missing %s", tool.Name, allowed)
			}
		}
		names[tool.Name] = schema.Properties
	}
	for _, old := range []string{"memory_search", "memory_get", "memory_add"} {
		if _, has := names[old]; has {
			t.Fatalf("old/writer tool exposed: %s", old)
		}
	}

	call := func(name string, args map[string]any) (string, bool) {
		t.Helper()
		result, err := session.CallTool(t.Context(), &sdk.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatalf("CallTool %s: %v", name, err)
		}
		text := ""
		for _, content := range result.Content {
			if tc, ok := content.(*sdk.TextContent); ok {
				text += tc.Text
			}
		}
		encoded, _ := json.Marshal(result)
		return string(encoded) + text, result.IsError
	}
	out, isErr := call("memory_search_facts", map[string]any{"query": "hello", "limit": 3, "host": "codex"})
	if isErr || !strings.Contains(out, "hello world") {
		t.Fatalf("memory_search_facts = %s err=%t", out, isErr)
	}
	connector.mu.Lock()
	if connector.target != "mem-1" || connector.gotReq == nil || len(connector.gotReq.Types) != 2 ||
		connector.gotReq.Types[0] != memorypkg.MessageTypeFacts || connector.gotReq.Types[1] != memorypkg.MessageTypeObservation ||
		connector.gotReq.Limit != 3 || connector.gotReq.Host != "codex" {
		t.Fatalf("facts connector request = %+v target=%q", connector.gotReq, connector.target)
	}
	connector.mu.Unlock()
	out, isErr = call("memory_search_messages", map[string]any{"query": "hello", "preview_chars": 12})
	if isErr || !strings.Contains(out, "hello world") {
		t.Fatalf("memory_search_messages = %s err=%t", out, isErr)
	}
	connector.mu.Lock()
	if connector.gotReq == nil || len(connector.gotReq.Types) != 1 || connector.gotReq.Types[0] != memorypkg.MessageTypeRaw || connector.gotReq.PreviewChars != 12 {
		t.Fatalf("messages connector request = %+v", connector.gotReq)
	}
	connector.mu.Unlock()
	out, isErr = call("memory_search_messages", map[string]any{"query": "hello", "scope": "facts"})
	if !isErr || !strings.Contains(out, "unknown field: scope") {
		t.Fatalf("scope override accepted: %s err=%t", out, isErr)
	}
	out, isErr = call("memory_search_facts", map[string]any{"query": "hello", "memory_id": "other"})
	if !isErr || !strings.Contains(out, "unknown field: memory_id") {
		t.Fatalf("memory_id argument accepted: %s err=%t", out, isErr)
	}
	out, isErr = call("memory_read_record", map[string]any{"id": "7"})
	if isErr || !strings.Contains(out, "complete body") {
		t.Fatalf("memory_read_record = %s err=%t", out, isErr)
	}
	out, isErr = call("memory_read_record", map[string]any{"id": "7", "extra": "x"})
	if !isErr || !strings.Contains(out, "unknown field: extra") {
		t.Fatalf("extra read arg accepted: %s err=%t", out, isErr)
	}
	_, err = session.CallTool(t.Context(), &sdk.CallToolParams{Name: "memory_search", Arguments: map[string]any{"query": "x"}})
	if err == nil || !strings.Contains(err.Error(), "unknown tool") {
		t.Fatalf("old memory_search tool accepted: %v", err)
	}
}

func TestMemoryMCPRequiresTargetBindingAndHonoursEnabledTools(t *testing.T) {
	connector := &fakeMemoryConnector{}
	h := NewMemoryHandler(func(_ context.Context, key string) (string, error) { return key, nil }, connector, "", Options{StreamableHTTP: true, JSONResponse: true})
	ts := httptest.NewServer(h)
	defer ts.Close()
	defer h.Close()
	session := clientSession(t, ts.URL, "stream", "alice")
	result, err := session.CallTool(t.Context(), &sdk.CallToolParams{Name: "memory_search_facts", Arguments: map[string]any{"query": "x"}})
	if err != nil {
		t.Fatal(err)
	}
	if !result.IsError {
		t.Fatalf("missing target did not fail closed: %+v", result)
	}
	encoded, _ := json.Marshal(result)
	if !strings.Contains(string(encoded), memorypkg.ErrScopeUnavailable) {
		t.Fatalf("missing target error = %s", encoded)
	}

	enabled := map[string]bool{"memory_search_messages": true}
	h2 := NewMemoryHandlerWithTools(func(_ context.Context, key string) (string, error) { return key, nil }, connector, "mem-1", Options{StreamableHTTP: true, JSONResponse: true}, enabled)
	ts2 := httptest.NewServer(h2)
	defer ts2.Close()
	defer h2.Close()
	session2 := clientSession(t, ts2.URL, "stream", "alice")
	tools, err := session2.ListTools(t.Context(), nil)
	if err != nil || len(tools.Tools) != 1 || tools.Tools[0].Name != "memory_search_messages" {
		t.Fatalf("enabled tools = %+v err=%v", tools, err)
	}
	disabled, err := session2.CallTool(t.Context(), &sdk.CallToolParams{Name: "memory_read_record", Arguments: map[string]any{"id": "7"}})
	if err == nil && !disabled.IsError {
		t.Fatalf("disabled tool call unexpectedly succeeded: %+v", disabled)
	}
}

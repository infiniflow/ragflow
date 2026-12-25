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

package desktopmemory

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"ragflow/internal/memoryagent"
)

type recordingConnector struct {
	mu       sync.Mutex
	targets  []string
	searches []memoryagent.SearchRequest
}

func (c *recordingConnector) SearchAgentMemory(_ context.Context, memoryID string, req *memoryagent.SearchRequest) (*memoryagent.SearchResponse, *memoryagent.Error) {
	c.mu.Lock()
	c.targets = append(c.targets, memoryID)
	c.searches = append(c.searches, *req)
	c.mu.Unlock()
	return &memoryagent.SearchResponse{Results: []memoryagent.SearchItem{{
		ID: memoryID + "-1", Type: memoryagent.RecordTypeRaw, Origin: memoryagent.OriginHook,
		Content: "record from " + memoryID, ValidAt: "2026-12-25 09:00:00",
	}}}, nil
}

func (c *recordingConnector) GetAgentMemoryMessage(_ context.Context, memoryID, id string) (*memoryagent.Record, *memoryagent.Error) {
	c.mu.Lock()
	c.targets = append(c.targets, memoryID)
	c.mu.Unlock()
	return &memoryagent.Record{ID: id, Type: memoryagent.RecordTypeRaw, Content: "record from " + memoryID, ValidAt: "2026-12-25 09:00:00"}, nil
}

func (c *recordingConnector) lastTarget() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.targets) == 0 {
		return ""
	}
	return c.targets[len(c.targets)-1]
}

type localTest struct {
	t       *testing.T
	cfgPath string
	conn    *recordingConnector
	manager *Manager
	server  *httptest.Server
	client  *http.Client
}

func newLocalTest(t *testing.T) *localTest {
	t.Helper()
	lt := &localTest{t: t, cfgPath: t.TempDir() + "/config.json", conn: &recordingConnector{}}
	lt.writeConfig("mem-A", memoryagent.ModeReadCapture)
	lt.manager = NewManager(lt.conn, func() string { return lt.cfgPath }, func(context.Context) (string, string, error) { return "owner-1", "tenant-1", nil })
	lt.server = httptest.NewServer(lt.manager)
	lt.manager.SetListenerAddr(lt.server.Listener.Addr().String())
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	lt.client = &http.Client{Transport: transport}
	t.Cleanup(lt.server.Close)
	return lt
}

func (lt *localTest) writeConfig(memoryID, mode string) {
	lt.t.Helper()
	cfg := memoryagent.DefaultFileConfig()
	cfg.Hosts["codex"] = memoryagent.HostTarget{MemoryID: memoryID, Mode: mode}
	cfg.Hosts["dsh"] = memoryagent.HostTarget{MemoryID: "mem-D", Mode: memoryagent.ModeReadOnly}
	if err := memoryagent.SaveFileConfig(lt.cfgPath, &cfg); err != nil {
		lt.t.Fatal(err)
	}
}

func (lt *localTest) post(token, body string, extras ...map[string]string) (*http.Response, string) {
	lt.t.Helper()
	req, err := http.NewRequest(http.MethodPost, lt.server.URL+"/mcp/memory", strings.NewReader(body))
	if err != nil {
		lt.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for _, extra := range extras {
		for k, v := range extra {
			req.Header.Set(k, v)
		}
	}
	resp, err := lt.client.Do(req)
	if err != nil {
		lt.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp, string(raw)
}

func TestLocalMemoryMCPBindingLifecycleReadOnlyDisabledAndUnbound(t *testing.T) {
	lt := newLocalTest(t)
	created, err := lt.manager.CreateSession("codex", "host-session", "", 0)
	if err != nil || created.Endpoint != lt.manager.Endpoint() {
		t.Fatalf("create session = %+v err=%v endpoint=%s", created, err, lt.manager.Endpoint())
	}
	if resp, _ := lt.post("", `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("missing session token status = %d", resp.StatusCode)
	}
	if resp, _ := lt.post("wrong", `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("wrong session token status = %d", resp.StatusCode)
	}
	// Unbound valid session: init/notify/list work; call fails SCOPE_UNAVAILABLE.
	if resp, body := lt.post(created.Token, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`); resp.StatusCode != 200 || !strings.Contains(body, `"protocolVersion"`) {
		t.Fatalf("initialize = %d %s", resp.StatusCode, body)
	}
	if resp, body := lt.post(created.Token, `{"jsonrpc":"2.0","method":"notifications/initialized"}`); resp.StatusCode != http.StatusAccepted || body != "" {
		t.Fatalf("notification = %d %q", resp.StatusCode, body)
	}
	if resp, body := lt.post(created.Token, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`); resp.StatusCode != 200 || !strings.Contains(body, "memory_search_facts") || !strings.Contains(body, "memory_search_messages") || !strings.Contains(body, "memory_read_record") || strings.Contains(body, `"memory_search"`) {
		t.Fatalf("tools/list = %d %s", resp.StatusCode, body)
	}
	if resp, body := lt.post(created.Token, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"memory_search_messages","arguments":{"scope":"raw"}}}`); resp.StatusCode != 200 || !strings.Contains(body, "SCOPE_UNAVAILABLE") {
		t.Fatalf("unbound call = %d %s", resp.StatusCode, body)
	}
	if resp, body := lt.post(created.Token, `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"memory_search_messages","arguments":{}}}`); resp.StatusCode != 200 || !strings.Contains(body, "SCOPE_UNAVAILABLE") || !strings.Contains(body, `"isError":true`) {
		t.Fatalf("unbound valid call = %d %s", resp.StatusCode, body)
	}
	if lt.conn.lastTarget() != "" {
		t.Fatalf("unbound call reached connector target %q", lt.conn.lastTarget())
	}
	// Round 1 binds mem-A; client headers/args cannot change target.
	if round, err := lt.manager.StartRound(created.ID, "r1"); err != nil || round.MemoryID != "mem-A" {
		t.Fatalf("round1 = %+v err=%v", round, err)
	}
	if resp, body := lt.post(created.Token, `{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"memory_search_messages","arguments":{"query":"hi","limit":2}}}`,
		map[string]string{"X-RAGFlow-Memory": "mem-evil", "X-RAGFlow-Host": "dsh"}); resp.StatusCode != 200 || !strings.Contains(body, "record from mem-A") {
		t.Fatalf("round1 call = %d %s", resp.StatusCode, body)
	}
	if got := lt.conn.lastTarget(); got != "mem-A" {
		t.Fatalf("round1 target = %q", got)
	}
	// Switch config while round 1 is active: round 1 keeps mem-A, next round gets mem-B.
	lt.writeConfig("mem-B", "read_only")
	if resp, body := lt.post(created.Token, `{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"memory_read_record","arguments":{"id":"7"}}}`); resp.StatusCode != 200 || !strings.Contains(body, "record from mem-A") {
		t.Fatalf("frozen round after switch = %d %s", resp.StatusCode, body)
	}
	if _, err := lt.manager.StartRound(created.ID, "r2"); err == nil || err.Code != "ROUND_ACTIVE" {
		t.Fatalf("second active round err = %+v", err)
	}
	if _, err := lt.manager.EndRound(created.ID, "r1"); err != nil {
		t.Fatal(err)
	}
	if round, err := lt.manager.StartRound(created.ID, "r2"); err != nil || round.MemoryID != "mem-B" || round.Mode != memoryagent.ModeReadOnly {
		t.Fatalf("round2 = %+v err=%v", round, err)
	}
	if resp, body := lt.post(created.Token, `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"memory_search_facts","arguments":{"query":"q"}}}`); resp.StatusCode != 200 || !strings.Contains(body, "record from mem-B") {
		t.Fatalf("round2 call = %d %s", resp.StatusCode, body)
	}
	// Disabled blocks immediately, including tools/list.
	lt.writeConfig("mem-B", "disabled")
	if resp, _ := lt.post(created.Token, `{"jsonrpc":"2.0","id":8,"method":"tools/list"}`); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("disabled status = %d", resp.StatusCode)
	}
	if _, err := lt.manager.StartRound(created.ID, "r3"); err == nil || err.Code != "SCOPE_UNAVAILABLE" {
		t.Fatalf("disabled round err = %+v", err)
	}
	lt.writeConfig("mem-B", "read_only")
	if resp, _ := lt.post(created.Token, `{"jsonrpc":"2.0","id":9,"method":"tools/list"}`); resp.StatusCode != 200 {
		t.Fatalf("restored list status = %d", resp.StatusCode)
	}
	if err := lt.manager.DeleteSession(created.ID); err != nil {
		t.Fatal(err)
	}
	if resp, _ := lt.post(created.Token, `{"jsonrpc":"2.0","id":10,"method":"tools/list"}`); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("revoked session status = %d", resp.StatusCode)
	}
}

func TestLocalMemoryMCPConcurrentSessionsAndEnabledTools(t *testing.T) {
	lt := newLocalTest(t)
	codex, _ := lt.manager.CreateSession("codex", "same-session", "", 0)
	dsh, _ := lt.manager.CreateSession("dsh", "same-session", "", 0)
	if _, err := lt.manager.StartRound(codex.ID, "r1"); err != nil {
		t.Fatal(err)
	}
	if _, err := lt.manager.StartRound(dsh.ID, "r1"); err != nil {
		t.Fatal(err)
	}
	// Configure two libraries: codex keeps mem-A frozen, dsh uses mem-D.
	cfg := memoryagent.DefaultFileConfig()
	cfg.Hosts["codex"] = memoryagent.HostTarget{MemoryID: "mem-NEW", Mode: memoryagent.ModeReadOnly}
	cfg.Hosts["dsh"] = memoryagent.HostTarget{MemoryID: "mem-D", Mode: memoryagent.ModeReadOnly}
	if err := memoryagent.SaveFileConfig(lt.cfgPath, &cfg); err != nil {
		t.Fatal(err)
	}
	lt.conn.mu.Lock()
	lt.conn.targets = nil
	lt.conn.mu.Unlock()
	var wg sync.WaitGroup
	errs := make(chan string, 60)
	for i := 0; i < 30; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			resp, body := lt.post(codex.Token, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"memory_search_messages","arguments":{}}}`)
			if resp.StatusCode != 200 || !strings.Contains(body, "record from mem-A") {
				errs <- "codex: " + body
			}
		}()
		go func() {
			defer wg.Done()
			resp, body := lt.post(dsh.Token, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"memory_read_record","arguments":{"id":"1"}}}`)
			if resp.StatusCode != 200 || !strings.Contains(body, "record from mem-D") {
				errs <- "dsh: " + body
			}
		}()
	}
	wg.Wait()
	close(errs)
	for msg := range errs {
		t.Fatal(msg)
	}
	// Explicit enabled tools subset filters tools/list and disables calls.
	falseVal := []string{"memory_search_messages"}
	cfg.MCPEnabledTools = &falseVal
	if err := memoryagent.SaveFileConfig(lt.cfgPath, &cfg); err != nil {
		t.Fatal(err)
	}
	if resp, body := lt.post(codex.Token, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`); resp.StatusCode != 200 || !strings.Contains(body, "memory_search_messages") || strings.Contains(body, "memory_search_facts") {
		t.Fatalf("filtered tools/list = %d %s", resp.StatusCode, body)
	}
	if resp, body := lt.post(codex.Token, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"memory_search_facts","arguments":{}}}`); resp.StatusCode != 200 || !strings.Contains(body, "unknown tool") {
		t.Fatalf("disabled tool call = %d %s", resp.StatusCode, body)
	}
	// Empty enabled list disables all tools; config still validates.
	empty := []string{}
	cfg.MCPEnabledTools = &empty
	if err := memoryagent.SaveFileConfig(lt.cfgPath, &cfg); err != nil {
		t.Fatal(err)
	}
	if resp, body := lt.post(codex.Token, `{"jsonrpc":"2.0","id":4,"method":"tools/list"}`); resp.StatusCode != 200 || !strings.Contains(body, `"tools":[]`) {
		t.Fatalf("empty tools/list = %d %s", resp.StatusCode, body)
	}
}

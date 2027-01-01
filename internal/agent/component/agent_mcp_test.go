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

package component

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"ragflow/internal/agent/runtime"
	"ragflow/internal/common"
	"ragflow/internal/entity"
	"ragflow/internal/entity/models"
	"ragflow/internal/mcp"
	mcpclient "ragflow/internal/mcp/client"
	"ragflow/internal/permission"
	"ragflow/internal/permission/testsupport"
	"ragflow/internal/utility"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"gorm.io/gorm"

	einotool "github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/compose"
	"github.com/cloudwego/eino/flow/agent/react"
	"github.com/cloudwego/eino/schema"
)

func TestAgentMCPRequiresRuntimeServer(t *testing.T) {
	p := mergeAgentParam(AgentParam{}, map[string]any{"mcp": []any{map[string]any{"mcp_id": "missing", "tools": map[string]any{"route": map[string]any{"name": "route"}}}}})
	if _, err := buildAgentTools(t.Context(), p); err == nil {
		t.Fatal("configured MCP tools silently discarded")
	}
}

func TestAgentMCPModelDispatch(t *testing.T) {
	// Keep this test non-parallel: it swaps the global MCP network hooks.
	db := setupComponentTestDB(t)
	if err := db.AutoMigrate(&entity.MCPServer{}); err != nil {
		t.Fatal(err)
	}
	pushComponentDB(t, db)
	lookup := common.LookupHost
	common.LookupHost = func(string) ([]string, error) { return []string{"8.8.8.8"}, nil }
	t.Cleanup(func() { common.LookupHost = lookup })
	// The model endpoint below is a loopback test server and the SSRF dial hook
	// refuses non-public addresses unless the deployment opts in. Opt in here so
	// this test exercises MCP dispatch rather than the address guard.
	t.Setenv(common.EnvAllowAnyHost, "1")
	var dispatched atomic.Bool
	const authToken = "ragflow-secret"
	// TLS server: CallTool refuses to send credential headers over http.
	mcp := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.RawQuery != "" {
			t.Error("MCP authentication unexpectedly appeared in the URL")
		}
		if got := r.Header.Get("Authorization"); got != "Bearer "+authToken {
			t.Errorf("Authorization = %q, want MCP bearer token", got)
		}
		if r.Method == "DELETE" {
			w.WriteHeader(204)
			return
		}
		var req struct {
			ID     int    `json:"id"`
			Method string `json:"method"`
			Params struct {
				Name      string            `json:"name"`
				Arguments map[string]string `json:"arguments"`
			} `json:"params"`
		}
		json.NewDecoder(r.Body).Decode(&req)
		w.Header().Set("Content-Type", "application/json")
		switch req.Method {
		case "initialize":
			fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%d,"result":{"protocolVersion":"2025-03-26","capabilities":{}}}`, req.ID)
		case "notifications/initialized":
			w.WriteHeader(202)
		case "tools/call":
			dispatched.Store(true)
			if req.Params.Name != "route.plan" || req.Params.Arguments["origin"] != "大连路站" {
				t.Errorf("unexpected dispatch: %+v", req)
			}
			fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%d,"result":{"content":[{"type":"text","text":"metro route"}]}}`, req.ID)
		}
	}))
	defer mcp.Close()
	pinned := utility.PinnedHTTPClient
	utility.PinnedHTTPClient = func(string, string, time.Duration) *http.Client { return mcp.Client() }
	t.Cleanup(func() { utility.PinnedHTTPClient = pinned })
	if err := db.Create(&entity.MCPServer{ID: "mcp", TenantID: "tenant", Name: "route server", URL: mcp.URL, ServerType: mcpclient.TransportStreamableHTTP, Headers: entity.JSONMap{"Authorization": "Bearer ${authorization_token}"}, Variables: entity.JSONMap{"authorization_token": authToken}}).Error; err != nil {
		t.Fatal(err)
	}
	addAgentMCPPermissionFixtures(t, db)
	state := runtime.NewCanvasState("run", "task")
	state.Sys["tenant_id"] = "tenant"
	state.Sys["user_id"] = "tenant"
	state.Sys["canvas_id"] = "canvas"
	ctx := permission.WithIdentity(withStateForTest(t.Context(), state), "tenant", "tenant")
	p := mergeAgentParam(AgentParam{}, map[string]any{"mcp": []any{map[string]any{"mcp_id": "mcp", "tools": map[string]any{"route.plan": map[string]any{"name": "route.plan", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"origin": map[string]any{"type": "string"}}, "required": []string{"origin"}}}}}}})
	tools, err := buildAgentTools(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	var requests atomic.Int32
	llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		if strings.Contains(string(body), authToken) || strings.Contains(string(body), mcp.URL) {
			t.Error("MCP connection credentials leaked into the model request")
		}
		var req struct {
			Tools []struct {
				Function struct {
					Name       string         `json:"name"`
					Parameters map[string]any `json:"parameters"`
				} `json:"function"`
			} `json:"tools"`
			ToolChoice string           `json:"tool_choice"`
			Messages   []models.Message `json:"messages"`
		}
		json.Unmarshal(body, &req)
		if len(req.Tools) != 1 || req.Tools[0].Function.Name != "route_plan_0" || req.ToolChoice != "auto" {
			t.Errorf("tools missing from model request: %+v", req)
		}
		if len(req.Tools) == 1 {
			properties, _ := req.Tools[0].Function.Parameters["properties"].(map[string]any)
			if _, ok := properties["origin"]; !ok {
				t.Error("MCP argument schema missing from model request")
			}
		}
		if requests.Add(1) == 1 {
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"choices":[{"index":0,"finish_reason":"tool_calls","message":{"role":"assistant","tool_calls":[{"id":"call1","type":"function","function":{"name":"route_plan_0","arguments":"{\"origin\":\"大连路站\"}"}}]}}]}`)
		} else {
			raw, _ := json.Marshal(req.Messages)
			if !strings.Contains(string(raw), "metro route") {
				t.Error("MCP result missing from follow-up model request")
			}
			w.Header().Set("Content-Type", "text/event-stream")
			io.WriteString(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"metro answer\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
		}
	}))
	defer llm.Close()
	driver := models.NewOpenAIModel(map[string]string{"default": llm.URL}, models.URLSuffix{Chat: "chat/completions"})
	modelName, key := "test", "test"
	chat := models.NewEinoChatModel(models.NewChatModel(driver, &modelName, &models.APIConfig{ApiKey: &key}), nil)
	a, err := react.NewAgent(ctx, &react.AgentConfig{ToolCallingModel: chat, ToolsConfig: compose.ToolsNodeConfig{Tools: tools}, StreamToolCallChecker: scanAllStreamForToolCall, MaxStep: 3})
	if err != nil {
		t.Fatal(err)
	}
	stream, err := a.Stream(ctx, []*schema.Message{schema.UserMessage("how to go from 大连路站 to 水清三村公寓 by metro")})
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	var content string
	for {
		msg, err := stream.Recv()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		content += msg.Content
	}
	if !dispatched.Load() || content != "metro answer" {
		t.Fatalf("dispatch=%v content=%q", dispatched.Load(), content)
	}
	state.Sys["user_id"] = "outsider"
	state.Sys["tenant_id"] = "other-tenant"
	ctx = permission.WithIdentity(withStateForTest(t.Context(), state), "outsider", "other-tenant")
	if _, err := buildAgentTools(ctx, p); err == nil {
		t.Fatal("MCP dependency access without canvas permission was allowed")
	}
}

func TestAgentMCPToolNamesDoNotCollide(t *testing.T) {
	db := setupComponentTestDB(t)
	if err := db.AutoMigrate(&entity.MCPServer{}); err != nil {
		t.Fatal(err)
	}
	pushComponentDB(t, db)
	for _, id := range []string{"first", "second"} {
		if err := db.Create(&entity.MCPServer{ID: id, TenantID: "tenant", Name: id, URL: "https://example.com/mcp", ServerType: mcpclient.TransportStreamableHTTP}).Error; err != nil {
			t.Fatal(err)
		}
	}
	addAgentMCPPermissionFixtures(t, db)
	state := runtime.NewCanvasState("run", "task")
	state.Sys["tenant_id"] = "tenant"
	state.Sys["user_id"] = "tenant"
	state.Sys["canvas_id"] = "canvas"
	ctx := permission.WithIdentity(withStateForTest(t.Context(), state), "tenant", "tenant")
	prefix := strings.Repeat("z", 62)
	p := AgentParam{Tools: nil, MCP: []any{
		map[string]any{"mcp_id": "first", "tools": map[string]mcpclient.Tool{
			"search":    {Name: "web_search"},
			"search-by": {},
			"search.by": {},
			"search_by": {},
		}},
		map[string]any{"mcp_id": "second", "tools": map[string]mcpclient.Tool{
			"2D_Map-":                        {},
			"search":                         {Name: "web_search"},
			"search.by":                      {},
			"search_by":                      {},
			prefix:                           {},
			prefix + "a":                     {},
			prefix + strings.Repeat("b", 66): {},
		}},
	}}
	tools, err := buildAgentTools(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"search_0", "search-by_1", "search_by_2", "search_by_3",
		"2D_Map-_4", "search_5", "search_by_6", "search_by_7",
		prefix + "_8", prefix + "_9", strings.Repeat("z", 61) + "_10",
	}
	if len(tools) != len(want) {
		t.Fatalf("got %d tools, want %d", len(tools), len(want))
	}
	for i, tool := range tools {
		info, err := tool.Info(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if info.Name != want[i] {
			t.Errorf("tool %d name = %q, want %q", i, info.Name, want[i])
		}
	}
}

func addAgentMCPPermissionFixtures(t *testing.T, db *gorm.DB) {
	t.Helper()
	active := string(entity.StatusValid)
	if err := db.Create(&entity.UserTenant{
		ID: "mcp-owner-membership", UserID: "tenant", TenantID: "tenant",
		Role: "owner", InvitedBy: "tenant", Status: &active,
	}).Error; err != nil {
		t.Fatalf("create MCP owner membership: %v", err)
	}
	if err := db.Create(&entity.UserCanvas{
		ID: "canvas", UserID: "tenant", Permission: string(entity.TenantPermissionMe),
	}).Error; err != nil {
		t.Fatalf("create canvas permission fixture: %v", err)
	}
	if err := testsupport.PrepareEnterprisePermissionFixture(db, "tenant", "tenant"); err != nil {
		t.Fatalf("prepare permission fixture: %v", err)
	}
}

// Exercise the persisted selection independently of the schema embedded in the
// server. Keep the old optional scope in the fixture even when the live schema changes.
func TestAgentMCPSavedRetrieval(t *testing.T) {
	for _, transport := range []string{mcpclient.TransportStreamableHTTP, mcpclient.TransportSSE} {
		t.Run(transport, func(t *testing.T) { checkSavedRetrieval(t, transport) })
	}
}

func checkSavedRetrieval(t *testing.T, transport string) {
	db := setupComponentTestDB(t)
	if err := db.AutoMigrate(&entity.MCPServer{}); err != nil {
		t.Fatal(err)
	}
	pushComponentDB(t, db)
	addAgentMCPPermissionFixtures(t, db)
	lookup, pinned := common.LookupHost, utility.PinnedHTTPClient
	t.Cleanup(func() { common.LookupHost, utility.PinnedHTTPClient = lookup, pinned })
	common.LookupHost = func(string) ([]string, error) { return []string{"8.8.8.8"}, nil }
	// The saved-retrieval path reaches a loopback test server, and the SSRF dial
	// hook refuses non-public addresses unless the deployment opts in. Opt in
	// here so this test exercises retrieval rather than the address guard.
	t.Setenv(common.EnvAllowAnyHost, "1")

	calls := make(chan mcp.RetrievalRequest, 3)
	var deny atomic.Bool
	var requests atomic.Int32
	handler := mcp.NewHandler(func(_ context.Context, key string) (string, error) {
		requests.Add(1)
		if deny.Load() || key != "local-test" {
			return "", fmt.Errorf("denied")
		}
		return "tenant", nil
	}, func() mcp.Connector {
		return mcp.NewServiceConnector(mcp.ServiceCallbacks{
			Retrieval: func(_ context.Context, req mcp.RetrievalRequest) (*mcp.RetrievalOutput, error) {
				calls <- req
				return &mcp.RetrievalOutput{Chunks: []map[string]any{}}, nil
			},
		})
	}, mcp.Options{StreamableHTTP: true, JSONResponse: true, SSE: true})
	defer handler.Close()
	srv := httptest.NewTLSServer(handler)
	defer srv.Close()
	utility.PinnedHTTPClient = func(string, string, time.Duration) *http.Client { return srv.Client() }
	path := "/mcp"
	if transport == mcpclient.TransportSSE {
		path = "/sse"
	}
	server := &entity.MCPServer{ID: "mcp", TenantID: "tenant", Name: "retrieval", URL: srv.URL + path, ServerType: transport,
		Headers: entity.JSONMap{"Authorization": "Bearer ${token}"}, Variables: entity.JSONMap{"token": "local-test"}}
	if err := db.Create(server).Error; err != nil {
		t.Fatal(err)
	}

	state := runtime.NewCanvasState("run", "task")
	state.Sys["tenant_id"] = "tenant"
	state.Sys["user_id"] = "tenant"
	state.Sys["canvas_id"] = "canvas"
	ctx := permission.WithIdentity(withStateForTest(t.Context(), state), "tenant", "tenant")
	saved := json.RawMessage(`[{"mcp_id":"mcp","tools":{"ragflow_retrieval":{
		"name":"ragflow_retrieval","description":"Omit dataset_ids to search all datasets.",
		"inputSchema":{"type":"object","required":["question"],"additionalProperties":false,
		"properties":{"question":{"type":"string"},"dataset_ids":{"type":"array","items":{"type":"string"}}}}
	}}}]`)
	p := AgentParam{MCP: saved}
	tools, err := buildAgentTools(ctx, p)
	if err != nil || len(tools) != 1 {
		t.Fatalf("saved selection: %d tools, %v", len(tools), err)
	}
	info, err := tools[0].Info(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if info.Name != "ragflow_retrieval_0" || !strings.Contains(info.Desc, "search_all") || !strings.Contains(info.Desc, "pagination.truncated") || !strings.Contains(info.Desc, "compact=false") || !strings.Contains(info.Desc, "source") {
		t.Errorf("stale or incomplete model instructions: %s %s", info.Name, info.Desc)
	}
	if info.ParamsOneOf == nil {
		t.Fatal("missing retrieval schema")
	}
	js, err := info.ParamsOneOf.ToJSONSchema()
	if err != nil {
		t.Fatal(err)
	}
	if js.Properties == nil {
		t.Fatal("missing retrieval parameters")
	}
	checkRetrievalModelRequest(t, info)
	for _, key := range []string{"search_all", "dataset_ids", "compact", "shared_source", "max_chars"} {
		if _, ok := js.Properties.Get(key); !ok {
			t.Errorf("model missing %s", key)
		}
	}

	call := tools[0].(einotool.InvokableTool)
	if _, err := call.InvokableRun(ctx, `{"question":"q"}`); err == nil || !strings.Contains(err.Error(), "isError") || len(calls) != 0 {
		t.Fatalf("scope silently widened: %v", err)
	}
	if _, err := call.InvokableRun(ctx, `{"question":"q","dataset_ids":["ds"]}`); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 1 {
		t.Fatal("expected one scoped call")
	}
	if req := <-calls; req.SearchAll || len(req.DatasetIDs) != 1 || req.DatasetIDs[0] != "ds" || !req.Compact || !req.SharedSource || req.MaxChars != 1600 {
		t.Fatalf("scoped defaults: %+v", req)
	}
	if _, err := call.InvokableRun(ctx, `{"question":"q","search_all":true,"compact":false}`); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 1 {
		t.Fatal("expected one explicit all-dataset call")
	}
	if req := <-calls; !req.SearchAll || req.Compact || req.MaxChars != 0 {
		t.Fatalf("full output: %+v", req)
	}

	deny.Store(true)
	if _, err := buildAgentTools(ctx, p); err == nil || !strings.Contains(err.Error(), "refresh ragflow_retrieval") {
		t.Errorf("expected discovery failure, got %v", err)
	}
	before := requests.Load()
	state.Sys["user_id"] = "outsider"
	if _, err := buildAgentTools(ctx, p); err == nil || requests.Load() != before {
		t.Error("unauthorized canvas reached discovery")
	}
}

// Exercise the final provider payload independently of the MCP server schema.
func checkRetrievalModelRequest(t *testing.T, info *schema.ToolInfo) {
	t.Helper()
	var received atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Tools []struct {
				Function struct {
					Name       string
					Parameters map[string]any
				}
			}
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || len(req.Tools) != 1 {
			t.Errorf("invalid model request: %v", err)
			http.Error(w, "bad request", 400)
			return
		}
		fn := req.Tools[0].Function
		if fn.Name != info.Name || fn.Parameters["type"] != "object" {
			t.Errorf("unexpected function: %+v", fn)
		}
		for _, key := range []string{"oneOf", "anyOf", "allOf"} {
			if _, ok := fn.Parameters[key]; ok {
				t.Errorf("provider received unsupported root %s", key)
			}
		}
		props, _ := fn.Parameters["properties"].(map[string]any)
		if props["dataset_ids"] == nil || props["search_all"] == nil || props["compact"] == nil {
			t.Errorf("missing retrieval parameters: %v", props)
		}
		received.Store(true)
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":"ok"}}]}`)
	}))
	defer srv.Close()
	driver := models.NewOpenAIModel(map[string]string{"default": srv.URL}, models.URLSuffix{Chat: "chat/completions"})
	name, key := "test", "local-only"
	chat := models.NewEinoChatModel(models.NewChatModel(driver, &name, &models.APIConfig{ApiKey: &key}), nil)
	bound, err := chat.WithTools([]*schema.ToolInfo{info})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := bound.Generate(t.Context(), []*schema.Message{schema.UserMessage("q")}); err != nil || !received.Load() {
		t.Fatalf("model request: %v", err)
	}
}

func TestAgentMCPRetrievalDiscovery(t *testing.T) {
	// A configured header must not leave the process over plain HTTP.
	_, err := fetchRetrievalTool(t.Context(), mcpclient.FetchOptions{URL: "http://127.0.0.1/mcp", Headers: map[string]string{"Authorization": "Bearer local-test"}})
	if err == nil || !strings.Contains(err.Error(), "cleartext") {
		t.Fatalf("unexpected header protection: %v", err)
	}

	lookup := common.LookupHost
	t.Cleanup(func() { common.LookupHost = lookup })
	common.LookupHost = func(string) ([]string, error) { return []string{"8.8.8.8"}, nil }
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Method string
			ID     int
			Params struct{ Cursor string }
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch req.Method {
		case "initialize":
			fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%d,"result":{}}`, req.ID)
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
		case "tools/list":
			switch {
			case r.URL.Path == "/paged" && req.Params.Cursor == "":
				fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%d,"result":{"tools":[],"nextCursor":"2"}}`, req.ID)
			case req.Params.Cursor == "2":
				fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%d,"result":{"tools":[{"name":"ragflow_retrieval","inputSchema":{"type":"object"}}]}}`, req.ID)
			default:
				fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%d,"result":{"tools":[{"name":"unselected","inputSchema":{"type":"object"}}]}}`, req.ID)
			}
		default:
			t.Errorf("unexpected method: %s", req.Method)
		}
	}))
	defer srv.Close()
	_, err = fetchRetrievalTool(t.Context(), mcpclient.FetchOptions{URL: srv.URL, HTTPClient: srv.Client()})
	if err == nil || !strings.Contains(err.Error(), "tools/list did not return") {
		t.Fatalf("missing tool: %v", err)
	}
	got, err := fetchRetrievalTool(t.Context(), mcpclient.FetchOptions{URL: srv.URL + "/paged", HTTPClient: srv.Client()})
	if err != nil || got.Name != "ragflow_retrieval" {
		t.Fatalf("second page: %v, %v", got, err)
	}
}

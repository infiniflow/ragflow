//go:build !desktop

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

package handler

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"gorm.io/gorm"

	"ragflow/internal/agent/canvas"
	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/entity/models"
	"ragflow/internal/permission/testsupport"
	"ragflow/internal/service"
	"ragflow/internal/tokenizer"
)

const structuredAnswer = `{"tag":"<think>"}`
const deferredLiteral = "<think>literal</think>:"

func seedDeferredModelCanvas(t *testing.T, db *gorm.DB, endpoint, group, node, structured string, shared bool) int {
	t.Helper()
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { sqlDB.Close() })
	if err := db.AutoMigrate(&entity.Tenant{}, &entity.APIToken{}, &entity.TenantModelProvider{}, &entity.TenantModelInstance{}, &entity.TenantModel{}); err != nil {
		t.Fatal(err)
	}
	downstream := []string{"m1"}
	if shared {
		downstream = append(downstream, "m2")
	}
	prompt, model := "user_prompt", "test-model"
	if node == "Generate" {
		prompt, model = "prompt", "test-model@OpenAI-API-Compatible"
	}
	params := map[string]any{
		"llm_id": model, "driver": "OpenAI-API-Compatible", "api_key": "test", "base_url": endpoint + "/v1", prompt: "hi", "cite": false, "max_retries": 0,
	}
	switch structured {
	case "empty_schema":
		params["output_structure"] = map[string]any{}
	case "json_output":
		params["json_output"] = true
	case "output_structure":
		params["output_structure"] = map[string]any{"tag": "string"}
	case "outputs":
		params["outputs"] = map[string]any{"structured": map[string]any{"tag": "string"}}
	}
	components := map[string]any{
		"begin": map[string]any{"obj": map[string]any{"component_name": "Begin", "params": map[string]any{}}, "downstream": []string{"model"}},
		"model": map[string]any{"obj": map[string]any{"component_name": node, "params": params}, "upstream": []string{"begin"}, "downstream": downstream},
	}

	template := deferredLiteral + "{model@content}/{model@content}"
	path := []string{"begin", "model"}
	dsl := entity.JSONMap{"components": components}
	items := 1
	if group != "" {
		template = "{model@content}"
		path = []string{"begin", "group", "model"}
		components["begin"].(map[string]any)["downstream"] = []string{"group"}
		components["model"].(map[string]any)["upstream"] = []string{"group"}
		groupParams := map[string]any{"maximum_loop_count": 1}
		if group == "Parallel" {
			groupParams = map[string]any{"items_ref": "sys.items", "max_concurrency": 2}
			dsl["globals"] = map[string]any{"sys.items": []any{"one", "two"}}
			items = 2
		}
		components["group"] = map[string]any{"obj": map[string]any{"component_name": group, "params": groupParams}, "upstream": []string{"begin"}, "downstream": []string{"model"}}
	}
	dsl["path"] = append(path, downstream...)
	for _, id := range downstream {
		components[id] = map[string]any{"obj": map[string]any{"component_name": "Message", "params": map[string]any{"text": template}}, "upstream": []string{"model"}}
	}
	if field, ok := strings.CutPrefix(structured, "runtime_"); ok {
		field = strings.TrimSuffix(field, "_fenced")
		var value any = true
		switch field {
		case "output_structure":
			value = map[string]any{"tag": "string"}
		case "outputs":
			value = map[string]any{"structured": map[string]any{"tag": "string"}}
		case "plain":
			field = "json_output"
			params[field] = true
			value = false
		}
		dsl["globals"] = map[string]any{"begin@" + field: value}
		components["begin"].(map[string]any)["obj"].(map[string]any)["params"] = map[string]any{
			"inputs": map[string]any{field: map[string]any{"type": "text"}},
		}
	}
	for _, row := range []any{
		&entity.User{ID: "user-1", Nickname: "owner", Email: "owner@example.com"},
		&entity.Tenant{ID: "user-1", Name: sptr("tenant")},
		&entity.UserTenant{ID: "link", UserID: "user-1", TenantID: "user-1", Role: "owner", Status: sptr("1")},
		&entity.TenantModelProvider{ID: "provider", UserID: "user-1", ProviderName: "OpenAI-API-Compatible", TenantID: "user-1"},
		&entity.TenantModelInstance{ID: "instance", InstanceName: "local", ProviderID: "provider", APIKey: "test", Extra: fmt.Sprintf(`{"base_url":"%s/v1"}`, endpoint)},
		&entity.TenantModel{ID: "test-model", ModelName: "test-model", ProviderID: "provider", InstanceID: "instance", ModelType: int(entity.ModelTypeChat), Status: "active", Extra: "{}"},
		&entity.UserCanvas{ID: "agent", UserID: "user-1", TenantID: sptr("user-1"), Title: sptr("test"), Permission: "me", CanvasType: sptr("agent"), CanvasCategory: "agent_canvas", DSL: dsl},
		&entity.UserCanvasVersion{ID: "v1", UserCanvasID: "agent", Title: sptr("v1"), DSL: dsl},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("seed %T: %v", row, err)
		}
	}
	// Prepare permissions after seeding so the fixture reuses the tenant and owner.
	if err := testsupport.PrepareEnterprisePermissionFixture(db, "user-1", "user-1"); err != nil {
		t.Fatalf("prepare agent permission fixture: %v", err)
	}

	return items * len(downstream)
}

func TestAgentOpenAIMessageReasoning(t *testing.T) {
	t.Setenv(common.EnvAllowAnyHost, "true")
	if err := models.InitProviderManager("../../conf/models"); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		group      string
		node       string
		shared     bool
		structured string
	}{
		{"", "Agent", false, ""}, {"", "LLM", false, ""}, {"", "Generate", false, ""},
		{"", "Agent", true, ""}, {"", "LLM", true, ""}, {"", "Generate", true, ""},
		{"", "LLM", false, "json_output"}, {"", "Generate", false, "json_output"},
		{"", "LLM", false, "output_structure"}, {"", "Agent", false, "output_structure"},
		{"", "Agent", true, "outputs"},
		{"", "LLM", false, "runtime_json_output"}, {"", "LLM", false, "runtime_output_structure"},
		{"", "Generate", false, "runtime_json_output"}, {"", "Generate", false, "runtime_output_structure"},
		{"", "Agent", false, "runtime_output_structure"}, {"", "Agent", false, "runtime_outputs"},
		{"", "Agent", true, "runtime_output_structure"}, {"", "Agent", true, "runtime_outputs"},
		{"", "LLM", false, "runtime_json_output_fenced"}, {"", "Generate", false, "runtime_json_output_fenced"},
		{"", "LLM", false, "runtime_plain"}, {"", "Generate", false, "runtime_plain"},
		{"", "LLM", true, "empty_schema"}, {"", "LLM", false, "empty_schema"},
		{"Loop", "LLM", false, ""}, {"Loop", "Agent", false, ""}, {"Loop", "Generate", true, ""},
		{"Parallel", "LLM", false, ""}, {"Parallel", "Agent", false, ""}, {"Parallel", "Generate", true, ""},
		{"Loop", "Agent", false, "output_structure"}, {"Parallel", "LLM", false, "json_output"},
	} {
		for _, stream := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/shared=%t/structured=%s/stream=%t", tc.group+tc.node, tc.shared, tc.structured, stream), func(t *testing.T) {
				answer := "42"
				if tc.structured != "" && tc.structured != "runtime_plain" {
					answer = structuredAnswer
				}
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					var req struct {
						Stream bool `json:"stream"`
					}
					if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
						t.Error(err)
						return
					}
					if req.Stream != (tc.node == "Agent" || (!tc.shared && (tc.structured == "" || tc.structured == "empty_schema"))) {
						t.Errorf("unexpected model stream=%t", req.Stream)
					}
					if !req.Stream {
						body := answer
						if strings.HasSuffix(tc.structured, "_fenced") {
							body = "```json\n" + answer + "\n```"
						}
						if tc.structured == "runtime_plain" {
							body = answer + "<think>draft"
						}
						w.Header().Set("Content-Type", "application/json")
						fmt.Fprintf(w, `{"choices":[{"index":0,"message":{"role":"assistant","reasoning_content":"plan","content":%q},"finish_reason":"stop"}]}`, body)
						return
					}
					w.Header().Set("Content-Type", "text/event-stream")
					parts := []string{"<thi", "nk>plan</thi", "nk>42"}
					if tc.structured != "" {
						fmt.Fprint(w, `data: {"choices":[{"index":0,"delta":{"reasoning_content":"plan"}}]}`+"\n\n")
						parts = []string{answer}
					}
					for _, part := range parts {
						fmt.Fprintf(w, `data: {"choices":[{"index":0,"delta":{"content":%q}}]}`+"\n\n", part)
					}
					fmt.Fprint(w, "data: [DONE]\n\n")
				}))
				defer server.Close()
				db := setupHandlerAgentsTestDB(t)
				n := seedDeferredModelCanvas(t, db, server.URL, tc.group, tc.node, tc.structured, tc.shared)
				originalDB := dao.DB
				dao.DB = db
				t.Cleanup(func() { dao.DB = originalDB })
				body := fmt.Sprintf(`{"agent_id":"agent","openai-compatible":true,"stream":%t,"messages":[{"role":"user","content":"hi"}]}`, stream)
				c, w := setupGinContextWithUser(http.MethodPost, "/api/v1/agents/chat/completions", body)
				h := &AgentHandler{chatRunner: service.NewAgentService()}
				h.AgentChatCompletions(c)
				wantAnswer := answer
				if strings.HasSuffix(tc.structured, "_fenced") {
					// The LLM cleaner removes fences and preserves the surrounding newlines.
					wantAnswer = "\n" + answer + "\n"
				}
				reasoning := "plan"
				if tc.structured == "runtime_plain" {
					reasoning += "draft"
				}
				if tc.group == "" {
					wantAnswer = deferredLiteral + wantAnswer + "/" + wantAnswer
					reasoning += reasoning
				}
				checkAgentCompletion(t, w, stream, strings.Repeat(wantAnswer, n), strings.Repeat(reasoning, n), false)
			})
		}
	}
}

func TestAgentOpenAIReasoningEvents(t *testing.T) {
	for _, events := range [][]canvas.RunEvent{
		{
			{Type: "message", Data: `{"start_to_think":true}`},
			{Type: "message", Data: `{"content":"d"}`},
			{Type: "message", Data: `{"content":"raft"}`},
			{Type: "message", Data: `{"end_to_think":true}`},
			{Type: "message", Data: `{"content":"42"}`},
		},
		{
			{Type: "message", Data: `{"thinking":"d"}`},
			{Type: "message", Data: `{"content":"42"}`}, // A parallel sibling answers between reasoning deltas.
			{Type: "message", Data: `{"thinking":"raft"}`},
		},
	} {
		events = append(events, canvas.RunEvent{Type: "message_end", Data: `{"reference":{"chunks":[]}}`})
		for _, stream := range []bool{false, true} {
			c, w := setupGinContextWithUser("POST", "/api/v1/agents/chat/completions", fmt.Sprintf(`{"agent_id":"agent","openai-compatible":true,"stream":%t,"messages":[{"role":"user","content":"hi"}]}`, stream))
			h := &AgentHandler{chatRunner: &stubChatRunner{events: events}}
			h.AgentChatCompletions(c)
			checkAgentCompletion(t, w, stream, "42", "draft", true)
		}
	}
}

func checkAgentCompletion(t *testing.T, w *httptest.ResponseRecorder, stream bool, wantContent, wantReasoning string, wantReference bool) {
	t.Helper()
	var content, reasoning string
	var final map[string]any
	var reference any
	if stream {
		chunks, done := decodeOpenAICompatStream(t, w.Body.String())
		if !done || len(chunks) == 0 {
			t.Fatal(w.Body.String())
		}
		for _, chunk := range chunks {
			delta := chunk["choices"].([]any)[0].(map[string]any)["delta"].(map[string]any)
			if s, ok := delta["reasoning_content"].(string); ok {
				if delta["content"] != nil {
					t.Errorf("expected null content: %v", delta)
				}
				reasoning += s
			}
			if s, ok := delta["content"].(string); ok {
				content += s
			}
			if delta["reference"] != nil {
				reference = delta["reference"]
			}
		}
		final = chunks[len(chunks)-1]
	} else {
		if err := json.Unmarshal(w.Body.Bytes(), &final); err != nil || final["choices"] == nil {
			t.Fatal(w.Body.String())
		}
		msg := final["choices"].([]any)[0].(map[string]any)["message"].(map[string]any)
		content, _ = msg["content"].(string)
		reasoning, _ = msg["reasoning_content"].(string)
		reference = msg["reference"]
	}
	if content != wantContent || reasoning != wantReasoning {
		t.Errorf("stream=%t content=%q reasoning=%q, want %q and %q", stream, content, reasoning, wantContent, wantReasoning)
	}
	if (wantReference && reference == nil) || final["choices"].([]any)[0].(map[string]any)["finish_reason"] != "stop" {
		t.Fatal(w.Body.String())
	}
	usage := final["usage"].(map[string]any)
	tokens := tokenizer.NumTokensFromString(wantReasoning)
	if int(usage["completion_tokens_details"].(map[string]any)["reasoning_tokens"].(float64)) != tokens || int(usage["completion_tokens"].(float64)) != tokens+tokenizer.NumTokensFromString(wantContent) {
		t.Errorf("usage=%v", usage)
	}
}

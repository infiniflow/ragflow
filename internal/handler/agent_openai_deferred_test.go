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
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"gorm.io/gorm"

	"ragflow/internal/common"
	"ragflow/internal/entity"
	"ragflow/internal/entity/models"
	"ragflow/internal/service"
)

const deferredLiteral = "<think>literal</think>:"

func seedDeferredModelCanvas(t *testing.T, db *gorm.DB, endpoint, node string, shared, fail, chained bool) int {
	t.Helper()
	if err := db.AutoMigrate(&entity.Tenant{}, &entity.APIToken{}, &entity.TenantModelProvider{}, &entity.TenantModelInstance{}, &entity.TenantModel{}); err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { sqlDB.Close() })
	downstream := []string{"m1"}
	if shared {
		downstream = append(downstream, "m2")
	}
	prompt, model := "user_prompt", "test-model"
	if node == "Generate" {
		prompt, model = "prompt", "test-model@OpenAI-API-Compatible"
	}
	components := map[string]any{
		"begin": map[string]any{"obj": map[string]any{"component_name": "Begin", "params": map[string]any{}}, "downstream": []string{"model"}},
		"model": map[string]any{"obj": map[string]any{"component_name": node, "params": map[string]any{
			"llm_id": model, "driver": "OpenAI-API-Compatible", "api_key": "test", "base_url": endpoint + "/v1", prompt: "hi", "cite": false, "max_retries": 0,
		}}, "upstream": []string{"begin"}, "downstream": downstream},
	}

	template := deferredLiteral + "{model@content}/{model@content}"
	if fail {
		template = "{model@content}"
	}
	for _, id := range downstream {
		components[id] = map[string]any{"obj": map[string]any{"component_name": "Message", "params": map[string]any{"text": template}}, "upstream": []string{"model"}}
	}
	path := append([]string{"begin", "model"}, downstream...)
	if chained {
		components["m1"].(map[string]any)["downstream"] = []string{"next"}
		components["next"] = map[string]any{"obj": map[string]any{"component_name": "Message", "params": map[string]any{"text": "again:{m1@content}"}}, "upstream": []string{"m1"}}
		path = append(path, "next")
	}
	dsl := entity.JSONMap{"components": components, "path": path}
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
			t.Fatal(err)
		}
	}

	return len(downstream)
}

func TestOpenAICompatDeferredModel(t *testing.T) {
	t.Setenv(common.EnvAllowAnyHost, "true")
	if err := models.InitProviderManager("../../conf/models"); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		node                  string
		shared, fail, chained bool
	}{
		{node: "Agent"},
		{node: "Agent", shared: true},
		{node: "LLM"},
		{node: "LLM", shared: true},
		{node: "Generate"},
		{node: "Generate", shared: true},
		{node: "Agent", fail: true},
		{node: "LLM", chained: true},
		{node: "LLM", shared: true, chained: true},
	} {
		for _, stream := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/shared=%t/failure=%t/chained=%t/stream=%t", tc.node, tc.shared, tc.fail, tc.chained, stream), func(t *testing.T) {
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					var req struct {
						Stream bool `json:"stream"`
					}
					if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
						t.Error(err)
						return
					}
					if tc.node == "Generate" && req.Stream == tc.shared {
						t.Errorf("Generate stream=%t, want %t", req.Stream, !tc.shared)
					}
					// A multi-consumer LLM runs eagerly. The provider parser extracts the first block.
					if !req.Stream {
						w.Header().Set("Content-Type", "application/json")
						fmt.Fprint(w, `{"choices":[{"index":0,"message":{"role":"assistant","content":"<think>provider</think><think>plan</think>42"},"finish_reason":"stop"}]}`)
						return
					}
					w.Header().Set("Content-Type", "text/event-stream")
					if tc.fail {
						fmt.Fprint(w, `data: {"choices":[{"index":0,"delta":{"reasoning_content":"plan"}}]}`+"\n\n")
						w.(http.Flusher).Flush()
						fmt.Fprint(w, `data: {"error":{"message":"synthetic interruption"}}`+"\n\n")
						return
					}
					for _, part := range []string{"<thi", "nk>plan</thi", "nk>42"} {
						fmt.Fprintf(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":%q}}]}\n\n", part)
					}
					fmt.Fprint(w, "data: {\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
				}))
				defer server.Close()
				ctx, w, db := setupGinContextWithUserAndDB(t, "POST", "/api/v1/agents/chat/completions")
				n := seedDeferredModelCanvas(t, db, server.URL, tc.node, tc.shared, tc.fail, tc.chained)
				ctx.Request.Body = io.NopCloser(strings.NewReader(fmt.Sprintf(`{"agent_id":"agent","openai-compatible":true,"stream":%t,"messages":[{"role":"user","content":"hi"}]}`, stream)))
				ctx.Request.Header.Set("Content-Type", "application/json")
				h := &AgentHandler{chatRunner: service.NewAgentService()}
				h.AgentChatCompletions(ctx)
				body := w.Body.String()
				if tc.fail {
					if strings.Contains(body, "synthetic interruption") || !strings.Contains(body, "Agent model call failed.") || strings.Contains(body, `"finish_reason":"stop"`) || strings.Contains(body, "[DONE]") {
						t.Fatalf("expected terminal failure: %s", body)
					}
					if stream {
						chunks, _ := decodeOpenAICompatStream(t, body)
						last := chunks[len(chunks)-1]["choices"].([]any)[0].(map[string]any)
						delta := last["delta"].(map[string]any)
						if last["finish_reason"] != "error" || delta["error"] == nil || delta["content"] != nil || !strings.Contains(body, `"reasoning_content":"plan"`) {
							t.Fatal(body)
						}
					} else if w.Code != 500 || strings.Contains(body, "plan") {
						t.Fatal(body)
					}
					return
				}
				var content, reasoning string
				if stream {
					chunks, done := decodeOpenAICompatStream(t, body)
					if !done {
						t.Fatal(body)
					}
					for _, ch := range chunks {
						delta := ch["choices"].([]any)[0].(map[string]any)["delta"].(map[string]any)
						if s, ok := delta["content"].(string); ok {
							content += s
						}
						if s, ok := delta["reasoning_content"].(string); ok {
							reasoning += s
						}
					}
				} else {
					var resp openAICompatCompletion
					if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil || len(resp.Choices) != 1 {
						t.Fatal(body)
					}
					content, reasoning = resp.Choices[0].Message.Content, resp.Choices[0].Message.ReasoningContent
				}
				wantReasoning := strings.Repeat("planplan", n)
				if tc.chained {
					// A parallel sibling can finish either side of the chained Message.
					content = strings.Replace(content, "again:"+deferredLiteral+"42/42", "", 1)
					wantReasoning += "planplan"
				}
				if content != strings.Repeat(deferredLiteral+"42/42", n) || reasoning != wantReasoning {
					t.Errorf("content=%q reasoning=%q", content, reasoning)
				}
			})
		}
	}
}

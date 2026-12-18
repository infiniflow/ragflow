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

package service

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"ragflow/internal/agent/canvas"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	models "ragflow/internal/entity/models"
)

// thinkingStubModel serves an OpenAI-compatible chat endpoint. The reply and
// its reasoning are chosen by marker words in the request, so each Agent node
// of a canvas gets a distinguishable answer and reasoning.
type thinkingStubModel struct {
	url string
}

func newThinkingStubModel(t *testing.T) *thinkingStubModel {
	t.Helper()
	reply := func(body string) (string, string) {
		switch {
		case strings.Contains(body, "REWRITE"):
			return `{"rewrite":"intermediate"}`, "THINK-A-rewrite"
		case strings.Contains(body, "BRANCH"):
			return "BRANCH ANSWER", "THINK-C-branch"
		case strings.Contains(body, "SILENT"):
			return "FINAL ANSWER", ""
		default:
			return "FINAL ANSWER", "THINK-B-final"
		}
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var req map[string]any
		_ = json.Unmarshal(raw, &req)
		content, reasoning := reply(string(raw))
		if stream, _ := req["stream"].(bool); stream {
			w.Header().Set("Content-Type", "text/event-stream")
			chunk := func(delta map[string]any, finish any) {
				b, _ := json.Marshal(map[string]any{"id": "x", "object": "chat.completion.chunk", "model": "m", "choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": finish}}})
				fmt.Fprintf(w, "data: %s\n\n", b)
			}
			if reasoning != "" {
				chunk(map[string]any{"role": "assistant", "reasoning_content": reasoning}, nil)
			}
			chunk(map[string]any{"content": content}, nil)
			chunk(map[string]any{}, "stop")
			fmt.Fprint(w, "data: [DONE]\n\n")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		msg := map[string]any{"role": "assistant", "content": content}
		if reasoning != "" {
			msg["reasoning_content"] = reasoning
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"id": "x", "object": "chat.completion", "model": "m", "choices": []any{map[string]any{"index": 0, "message": msg, "finish_reason": "stop"}}, "usage": map[string]int{"prompt_tokens": 1, "completion_tokens": 1, "total_tokens": 2}})
	}))
	t.Cleanup(srv.Close)
	return &thinkingStubModel{url: srv.URL + "/v1"}
}

func setupThinkingAttributionDB(t *testing.T) {
	t.Helper()
	t.Setenv("ALLOW_ANY_HOST", "1")
	if err := models.InitProviderManager(filepath.Join("..", "..", "conf", "models")); err != nil {
		t.Fatal(err)
	}
	testDB := setupServiceTestDB(t)
	if err := testDB.AutoMigrate(&entity.UserCanvas{}, &entity.UserCanvasVersion{}, &entity.APIToken{}, &entity.API4Conversation{}, &entity.TenantModelProvider{}, &entity.TenantModelInstance{}, &entity.TenantModel{}); err != nil {
		t.Fatal(err)
	}
	pushServiceDB(t, testDB)
	dao.DB.Create(&entity.TenantModelProvider{ID: "prov-attr", UserID: "user-1", ProviderName: "OpenAI-API-Compatible", TenantID: "tenant-1"})
	dao.DB.Create(&entity.TenantModelInstance{ID: "inst-attr", InstanceName: "stub", ProviderID: "prov-attr", APIKey: "k", Extra: "{}"})
	dao.DB.Create(&entity.TenantModel{ID: "stub-chat", ModelName: "stub-chat", ProviderID: "prov-attr", InstanceID: "inst-attr", ModelType: int(entity.ModelTypeChat), Status: "active", Extra: "{}"})
}

func (m *thinkingStubModel) agentNode(prompt string, up, down []any) map[string]any {
	return map[string]any{
		"obj": map[string]any{"component_name": "Agent", "params": map[string]any{
			"llm_id": "stub-chat", "driver": "OpenAI", "api_key": "k", "base_url": m.url,
			"prompts": []any{map[string]any{"content": prompt, "role": "user"}},
		}},
		"upstream": up, "downstream": down,
	}
}

func messageNode(template string, up []any, down []any) map[string]any {
	n := map[string]any{
		"obj":      map[string]any{"component_name": "Message", "params": map[string]any{"content": []any{template}}},
		"upstream": up,
	}
	if len(down) > 0 {
		n["downstream"] = down
	}
	return n
}

// storedAssistantContents returns the assistant messages saved in a session.
func storedAssistantContents(t *testing.T, sessionID, canvasID string) []string {
	t.Helper()
	row, err := dao.NewAPI4ConversationDAO().GetBySessionID(t.Context(), dao.DB, sessionID, canvasID)
	if err != nil {
		t.Fatalf("load session %s: %v", sessionID, err)
	}
	var stored []map[string]any
	_ = json.Unmarshal(row.Message, &stored)
	var out []string
	for _, m := range stored {
		if m["role"] == "assistant" {
			s, _ := m["content"].(string)
			out = append(out, s)
		}
	}
	return out
}

func runThinkingCanvas(t *testing.T, svc *AgentService, canvasID, sessionID, input string) {
	t.Helper()
	events, err := svc.RunAgent(WithAgentSessionID(serviceTestContext(t, "user-1", "tenant-1"), sessionID), canvasID, sessionID, "", input, nil)
	if err != nil {
		t.Fatalf("RunAgent: %v", err)
	}
	_, _, errs, _, _ := drainAgentEvents(t, events)
	if len(errs) > 0 {
		t.Fatalf("RunAgent error events: %+v", errs)
	}
}

func newThinkingSession(t *testing.T, canvasID, sessionID string) {
	t.Helper()
	if err := dao.NewAPI4ConversationDAO().Create(t.Context(), dao.DB, &entity.API4Conversation{ID: sessionID, DialogID: canvasID, UserID: "user-1", Message: json.RawMessage(`[]`)}); err != nil {
		t.Fatal(err)
	}
}

// TestRunAgent_SavedThinkingBelongsToFinalAnswer is the regression test for
// #20614 (remaining "thinking" half): Begin -> Agent A (query rewrite) ->
// Agent B (answer) -> Message. The saved assistant message must carry Agent
// B's reasoning, never Agent A's, on every run.
func TestRunAgent_SavedThinkingBelongsToFinalAnswer(t *testing.T) {
	setupThinkingAttributionDB(t)
	stub := newThinkingStubModel(t)
	dsl := map[string]any{
		"components": map[string]any{
			"begin_0":   map[string]any{"obj": map[string]any{"component_name": "Begin", "params": map[string]any{}}, "downstream": []any{"Agent:a"}},
			"Agent:a":   stub.agentNode("REWRITE {sys.query}", []any{"begin_0"}, []any{"Agent:b"}),
			"Agent:b":   stub.agentNode("ANSWER {Agent:a@content}", []any{"Agent:a"}, []any{"Message:m"}),
			"Message:m": messageNode("{Agent:b@content}", []any{"Agent:b"}, nil),
		},
		"path": []any{"begin_0", "Agent:a", "Agent:b", "Message:m"},
	}
	makeCanvasWithDSL(t, "canvas-attr-chain", "user-1", "tenant-1", "v-attr-chain", dsl)
	svc := NewAgentService()
	const runs = 30
	for i := 0; i < runs; i++ {
		sid := fmt.Sprintf("session-attr-chain-%d", i)
		newThinkingSession(t, "canvas-attr-chain", sid)
		runThinkingCanvas(t, svc, "canvas-attr-chain", sid, "hello")
		got := storedAssistantContents(t, sid, "canvas-attr-chain")
		if len(got) != 1 || got[0] != "<think>THINK-B-final</think>FINAL ANSWER" {
			t.Fatalf("run %d: stored assistant = %q, want Agent B's reasoning with the final answer", i, got)
		}
	}
}

// TestRunAgent_SavedThinkingIgnoresUnrenderedBranch covers a Message fed by
// two Agent branches that renders only one of them: reasoning from the branch
// whose content is not rendered must not be saved.
func TestRunAgent_SavedThinkingIgnoresUnrenderedBranch(t *testing.T) {
	setupThinkingAttributionDB(t)
	stub := newThinkingStubModel(t)
	dsl := map[string]any{
		"components": map[string]any{
			"begin_0":   map[string]any{"obj": map[string]any{"component_name": "Begin", "params": map[string]any{}}, "downstream": []any{"Agent:a", "Agent:c"}},
			"Agent:a":   stub.agentNode("ANSWER {sys.query}", []any{"begin_0"}, []any{"Message:m"}),
			"Agent:c":   stub.agentNode("BRANCH {sys.query}", []any{"begin_0"}, []any{"Message:m"}),
			"Message:m": messageNode("{Agent:b@content}", []any{"Agent:a", "Agent:c"}, nil),
		},
		"path": []any{"begin_0", "Agent:a", "Message:m"},
	}
	// The rendered reference names Agent:a.
	dsl["components"].(map[string]any)["Message:m"] = messageNode("{Agent:a@content}", []any{"Agent:a", "Agent:c"}, nil)
	makeCanvasWithDSL(t, "canvas-attr-branch", "user-1", "tenant-1", "v-attr-branch", dsl)
	svc := NewAgentService()
	for i := 0; i < 20; i++ {
		sid := fmt.Sprintf("session-attr-branch-%d", i)
		newThinkingSession(t, "canvas-attr-branch", sid)
		runThinkingCanvas(t, svc, "canvas-attr-branch", sid, "hello")
		got := storedAssistantContents(t, sid, "canvas-attr-branch")
		if len(got) != 1 || got[0] != "<think>THINK-B-final</think>FINAL ANSWER" {
			t.Fatalf("run %d: stored assistant = %q, want only the rendered Agent's reasoning", i, got)
		}
	}
}

// TestRunAgent_SavedThinkingKeepsEmptyFinalReasoning checks that a final Agent
// without reasoning does not inherit an earlier Agent's reasoning.
func TestRunAgent_SavedThinkingKeepsEmptyFinalReasoning(t *testing.T) {
	setupThinkingAttributionDB(t)
	stub := newThinkingStubModel(t)
	dsl := map[string]any{
		"components": map[string]any{
			"begin_0":   map[string]any{"obj": map[string]any{"component_name": "Begin", "params": map[string]any{}}, "downstream": []any{"Agent:a"}},
			"Agent:a":   stub.agentNode("REWRITE {sys.query}", []any{"begin_0"}, []any{"Agent:b"}),
			"Agent:b":   stub.agentNode("SILENT {Agent:a@content}", []any{"Agent:a"}, []any{"Message:m"}),
			"Message:m": messageNode("{Agent:b@content}", []any{"Agent:b"}, nil),
		},
		"path": []any{"begin_0", "Agent:a", "Agent:b", "Message:m"},
	}
	makeCanvasWithDSL(t, "canvas-attr-empty", "user-1", "tenant-1", "v-attr-empty", dsl)
	svc := NewAgentService()
	for i := 0; i < 20; i++ {
		sid := fmt.Sprintf("session-attr-empty-%d", i)
		newThinkingSession(t, "canvas-attr-empty", sid)
		runThinkingCanvas(t, svc, "canvas-attr-empty", sid, "hello")
		got := storedAssistantContents(t, sid, "canvas-attr-empty")
		if len(got) != 1 || got[0] != "FINAL ANSWER" {
			t.Fatalf("run %d: stored assistant = %q, want the final answer without Agent A's reasoning", i, got)
		}
	}
}

// TestRunAgent_SavedThinkingSurvivesResume covers Begin -> Agent B ->
// UserFillUp -> Message: Agent B runs before the interruption, and its
// reasoning must still be saved with the answer after the resume.
func TestRunAgent_SavedThinkingSurvivesResume(t *testing.T) {
	setupThinkingAttributionDB(t)
	stub := newThinkingStubModel(t)
	dsl := map[string]any{
		"components": map[string]any{
			"begin_0":        map[string]any{"obj": map[string]any{"component_name": "Begin", "params": map[string]any{}}, "downstream": []any{"Agent:b"}},
			"Agent:b":        stub.agentNode("ANSWER {sys.query}", []any{"begin_0"}, []any{"user_fill_up_0"}),
			"user_fill_up_0": map[string]any{"obj": map[string]any{"component_name": "UserFillUp", "params": map[string]any{"enable_tips": true}}, "upstream": []any{"Agent:b"}, "downstream": []any{"Message:m"}},
			"Message:m":      messageNode("{Agent:b@content}", []any{"user_fill_up_0"}, nil),
		},
		"path": []any{"begin_0", "Agent:b", "user_fill_up_0", "Message:m"},
	}
	makeCanvasWithDSL(t, "canvas-attr-resume", "user-1", "tenant-1", "v-attr-resume", dsl)
	newThinkingSession(t, "canvas-attr-resume", "session-attr-resume")

	tracker, mr := newRunTrackerForTest(t, 30*24*time.Hour)
	cpClient := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = cpClient.Close() })
	svc := NewAgentServiceWithOptions(canvas.NewKvrocksCheckPointStoreWithClient(cpClient, 30*24*time.Hour), nil, tracker)

	events1, err := svc.RunAgent(serviceTestContext(t, "user-1", "tenant-1"), "canvas-attr-resume", "session-attr-resume", "", "hello", nil)
	if err != nil {
		t.Fatalf("run 1: %v", err)
	}
	_, waiting, errs, _, _ := drainAgentEvents(t, events1)
	if len(errs) > 0 || len(waiting) != 1 {
		t.Fatalf("run 1: waiting=%d errs=%+v, want one waiting_for_user", len(waiting), errs)
	}
	events2, err := svc.RunAgent(serviceTestContext(t, "user-1", "tenant-1"), "canvas-attr-resume", "session-attr-resume", "", "continue", nil)
	if err != nil {
		t.Fatalf("run 2: %v", err)
	}
	_, waiting2, errs2, _, _ := drainAgentEvents(t, events2)
	if len(errs2) > 0 || len(waiting2) > 0 {
		t.Fatalf("run 2: waiting=%d errs=%+v, want completion", len(waiting2), errs2)
	}
	got := storedAssistantContents(t, "session-attr-resume", "canvas-attr-resume")
	found := false
	for _, s := range got {
		if s == "<think>THINK-B-final</think>FINAL ANSWER" {
			found = true
		}
	}
	if !found {
		t.Fatalf("stored assistant messages after resume = %q, want Agent B's reasoning with the final answer", got)
	}
}

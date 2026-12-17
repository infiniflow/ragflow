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

package canvas

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"ragflow/internal/agent/runtime"
	"ragflow/internal/common"
	"ragflow/internal/entity/models"
)

// TestCanvasNestedAgentToolPreservesParentMessageStream drives Begin -> Agent
// -> Message where the parent Agent calls a child Agent as a tool. The child's
// answer is a tool result and must not replace the parent's visible Message
// stream.
func TestCanvasNestedAgentToolPreservesParentMessageStream(t *testing.T) {
	t.Setenv(common.EnvAllowAnyHost, "true")
	if err := models.InitProviderManager("../../../conf/models"); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var parentMessages [][]struct {
		Role    string `json:"role"`
		Content string `json:"content"`
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Model    string `json:"model"`
			Stream   bool   `json:"stream"`
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if len(req.Messages) > 0 && strings.Contains(req.Messages[0].Content, "memory summarizer") {
			fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"summary"},"finish_reason":"stop"}]}`)
			return
		}
		if req.Model == "parent" {
			mu.Lock()
			parentMessages = append(parentMessages, req.Messages)
			mu.Unlock()
		}
		if req.Model == "parent" && !req.Stream {
			fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","tool_calls":[{"id":"call1","type":"function","function":{"name":"child","arguments":"{\"user_prompt\":\"verify\"}"}}]},"finish_reason":"tool_calls"}]}`)
			return
		}
		answer := "FINAL"
		if req.Model == "child" {
			answer = "CHILD_ONLY"
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":%q},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n", answer)
	}))
	defer server.Close()

	params := func(name string) map[string]any {
		return map[string]any{
			"model_id": name, "driver": "OpenAI-API-Compatible",
			"api_key": "synthetic", "base_url": server.URL, "user_prompt": "task",
			"max_rounds": 2, "max_retries": 0, "cite": true,
		}
	}
	parent := params("parent")
	parent["tools"] = []any{map[string]any{
		"component_name": "Agent",
		"function_name":  "child",
		"params":         params("child"),
	}}
	c := &Canvas{Components: map[string]CanvasComponent{
		"begin_0": {Obj: CanvasComponentObj{ComponentName: "Begin", Params: map[string]any{}}, Downstream: []string{"agent_0"}},
		"agent_0": {Obj: CanvasComponentObj{ComponentName: "Agent", Params: parent}, Upstream: []string{"begin_0"}, Downstream: []string{"m1"}},
		"m1": {
			Obj:        CanvasComponentObj{ComponentName: "Message", Params: map[string]any{"text": "{agent_0@content}"}},
			Upstream:   []string{"agent_0"},
			Downstream: []string{},
		},
	}, Path: []string{"begin_0", "agent_0", "m1"}}
	cc, err := Compile(t.Context(), c)
	if err != nil {
		t.Fatal(err)
	}

	state := NewCanvasState("run", "task")
	ctx := runtime.WithDeferredNodeRegistry(withState(t.Context(), state))
	ctx = runtime.WithAgentMessageEmitter(ctx, func(string, string) {})
	var eventsMu sync.Mutex
	var visible []string
	ctx = runtime.WithCanvasMessageEventEmitter(ctx, func(content string, _ runtime.CanvasMessageKind) {
		if content == "" {
			return
		}
		eventsMu.Lock()
		visible = append(visible, content)
		eventsMu.Unlock()
	})
	if _, err := cc.Workflow.Invoke(ctx, map[string]any{"query": "go"}); err != nil {
		t.Fatal(err)
	}

	agentContent, _ := state.GetVar("agent_0@content")
	messageContent, _ := state.GetVar("m1@content")
	if agentContent != "FINAL" || messageContent != "FINAL" {
		t.Fatalf("completed content agent_0=%v m1=%v, want FINAL/FINAL", agentContent, messageContent)
	}

	eventsMu.Lock()
	gotEvents := append([]string(nil), visible...)
	eventsMu.Unlock()
	if len(gotEvents) != 1 || gotEvents[0] != "FINAL" {
		t.Fatalf("visible Message events = %q, want [\"FINAL\"]", gotEvents)
	}

	mu.Lock()
	defer mu.Unlock()
	childResultSeen := false
	for _, msgs := range parentMessages {
		for _, msg := range msgs {
			if msg.Role == "tool" && strings.Contains(msg.Content, "CHILD_ONLY") {
				childResultSeen = true
			}
		}
	}
	if !childResultSeen {
		t.Fatalf("parent never received child tool result CHILD_ONLY; requests=%v", parentMessages)
	}
}

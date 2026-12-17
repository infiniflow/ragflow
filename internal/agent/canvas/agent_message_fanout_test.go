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
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"sync/atomic"
	"testing"

	"ragflow/internal/agent/component"
	"ragflow/internal/agent/runtime"
	"ragflow/internal/common"
	"ragflow/internal/entity/models"
)

func TestParallelMessagesShareAgentResult(t *testing.T) {
	t.Setenv(common.EnvAllowAnyHost, "true")
	if err := models.InitProviderManager("../../../conf/models"); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		if _, err := fmt.Fprintf(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"reasoning_content\":\"plan\",\"content\":\"answer%d\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n", n); err != nil {
			t.Errorf("write model stream: %v", err)
		}
	}))
	defer server.Close()

	for _, tc := range []struct {
		name, second, want string
	}{
		{"two answers", "B[{agent_0@content}]", "B[answer1]"},
		{"different fields", "B[{agent_0@thinking}]", "B[plan]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls.Store(0)
			params := map[string]any{
				"model_id": "test", "driver": "OpenAI-API-Compatible", "api_key": "synthetic",
				"base_url": server.URL, "user_prompt": "task", "cite": false, "max_retries": 0,
			}
			message := func(text string) CanvasComponent {
				return CanvasComponent{Obj: CanvasComponentObj{ComponentName: "Message", Params: map[string]any{"text": text}}, Upstream: []string{"agent_0"}}
			}
			c := &Canvas{Components: map[string]CanvasComponent{
				"begin":   {Obj: CanvasComponentObj{ComponentName: "Begin"}, Downstream: []string{"agent_0"}},
				"agent_0": {Obj: CanvasComponentObj{ComponentName: "Agent", Params: params}, Upstream: []string{"begin"}, Downstream: []string{"m1", "m2"}},
				"m1":      message("A[{agent_0@content}]"),
				"m2":      message(tc.second),
			}, Path: []string{"begin", "agent_0", "m1", "m2"}}
			cc, err := Compile(t.Context(), c)
			if err != nil {
				t.Fatal(err)
			}

			var mu sync.Mutex
			var events []string
			record := func(text string) {
				mu.Lock()
				defer mu.Unlock()
				events = append(events, text)
			}
			state := NewCanvasState("run", "task")
			ctx := runtime.WithDeferredNodeRegistry(withState(t.Context(), state))
			ctx = runtime.WithAgentMessageEmitter(ctx, func(text, _ string) { record(text) })
			ctx = runtime.WithCanvasMessageEmitter(ctx, record)
			ctx = runtime.WithCanvasMessageEventEmitter(ctx, func(text string, _ runtime.CanvasMessageKind) { record(text) })
			if _, err := cc.Workflow.Invoke(ctx, map[string]any{"query": "go"}); err != nil {
				t.Fatal(err)
			}
			if n := calls.Load(); n != 1 {
				t.Errorf("model calls = %d, want 1", n)
			}
			for id, want := range map[string]string{"m1": "A[answer1]", "m2": tc.want} {
				if got, _ := state.GetVar(id + "@content"); got != want {
					t.Errorf("%s content = %v, want %q", id, got, want)
				}
			}
			slices.Sort(events)
			if !slices.Equal(events, []string{"A[answer1]", tc.want}) {
				t.Errorf("visible messages = %q, want both complete templates", events)
			}
		})
	}
}

func TestDeferredAgentSharesFailureOnlyWithinInvocation(t *testing.T) {
	t.Setenv(common.EnvAllowAnyHost, "true")
	if err := models.InitProviderManager("../../../conf/models"); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		http.Error(w, "model rejected request", http.StatusBadRequest)
	}))
	defer server.Close()
	agent := component.NewAgentComponent(component.AgentParam{
		ModelID: "test", Driver: "OpenAI-API-Compatible", APIKey: "synthetic",
		BaseURL: server.URL, UserPrompt: "task", MaxRetries: 0,
	})
	ctx := runtime.WithComponentExecutionOptions(t.Context(), runtime.ComponentExecutionOptions{
		DeferAgentToMessage: true,
	})
	for run := int32(1); run <= 2; run++ {
		out, err := agent.Invoke(ctx, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		stream, ok := out["content"].(*runtime.DeferredStream)
		if !ok {
			t.Fatalf("expected deferred content, got %T", out["content"])
		}
		for range 2 {
			if _, err := stream.Open(t.Context(), func(string, string) {}); err == nil {
				t.Fatal("expected the model error for each reader")
			}
		}
		if n := calls.Load(); n != run {
			t.Fatalf("after run %d: got %d requests, want one per run", run, n)
		}
	}
}

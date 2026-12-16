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
	"sync/atomic"
	"testing"
	"time"

	"ragflow/internal/agent/runtime"
	"ragflow/internal/common"
	"ragflow/internal/entity/models"
)

func TestCanvasAgentFanoutRunsOnce(t *testing.T) {
	t.Setenv(common.EnvAllowAnyHost, "true")
	if err := models.InitProviderManager("../../../conf/models"); err != nil {
		t.Fatalf("InitProviderManager: %v", err)
	}

	for _, tc := range []struct {
		name string
		ids  []string
	}{
		{name: "single message", ids: []string{"m1"}},
		{name: "parallel messages", ids: []string{"m1", "m2"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				answer := fmt.Sprintf("ANSWER_%d", calls.Add(1))
				time.Sleep(150 * time.Millisecond)
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprintf(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":%q},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n", answer)
			}))
			t.Cleanup(server.Close)

			p := map[string]any{
				"model_id": "parent", "driver": "OpenAI-API-Compatible",
				"api_key": "synthetic", "base_url": server.URL, "user_prompt": "task",
				"max_rounds": 2, "max_retries": 0, "cite": false,
			}
			c := &Canvas{
				Components: map[string]CanvasComponent{
					"begin_0": {Obj: CanvasComponentObj{ComponentName: "Begin", Params: map[string]any{}}, Downstream: []string{"agent_0"}},
					"agent_0": {Obj: CanvasComponentObj{ComponentName: "Agent", Params: p}, Upstream: []string{"begin_0"}, Downstream: tc.ids},
				},
				Path: append([]string{"begin_0", "agent_0"}, tc.ids...),
			}
			for _, id := range tc.ids {
				c.Components[id] = CanvasComponent{
					Obj:      CanvasComponentObj{ComponentName: "Message", Params: map[string]any{"text": "{agent_0@content}"}},
					Upstream: []string{"agent_0"},
				}
			}

			cc, err := Compile(t.Context(), c)
			if err != nil {
				t.Fatalf("Compile: %v", err)
			}
			state := NewCanvasState("run", "task")
			ctx := runtime.WithDeferredNodeRegistry(withState(t.Context(), state))
			if _, err := cc.Workflow.Invoke(ctx, map[string]any{"query": "go"}); err != nil {
				t.Fatalf("Workflow.Invoke: %v", err)
			}

			if got := calls.Load(); got != 1 {
				t.Fatalf("model requests = %d, want 1", got)
			}
			for _, id := range tc.ids {
				got, _ := state.GetVar(id + "@content")
				if want := "ANSWER_1"; got != want {
					t.Errorf("%s@content = %v, want %q", id, got, want)
				}
			}
		})
	}
}

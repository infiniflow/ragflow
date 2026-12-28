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

package core

import (
	"context"
	"testing"

	"ragflow/internal/harness/core/schema"
)

func TestReActAgentCompletesOnLastIteration(t *testing.T) {
	tests := []struct {
		name           string
		maxIterations  int
		callsTool      bool
		returnDirectly bool
		wantOutput     string
	}{
		{
			name:          "final answer on first iteration",
			maxIterations: 1,
			wantOutput:    "Final answer",
		},
		{
			name:          "final answer after tool call",
			maxIterations: 2,
			callsTool:     true,
			wantOutput:    "Final answer",
		},
		{
			name:           "return directly on last iteration",
			maxIterations:  1,
			callsTool:      true,
			returnDirectly: true,
			wantOutput:     "mock result for search",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			model := &forcedToolModel{
				toolCalls: []schema.ToolCall{{ID: "call-1", Function: schema.ToolCallFunction{Name: "search", Arguments: "{}"}}},
				finalResp: "Final answer",
				firstCall: tt.callsTool,
			}
			tool := &mockTool{name: "search", desc: "Search tool"}
			afterAgentCalls := 0
			middleware := &testMiddleware{
				afterAgent: func(ctx context.Context, _ *ReActAgentState) (context.Context, error) {
					afterAgentCalls++
					return ctx, nil
				},
			}
			agent := NewReActAgent(&ReActConfig[*schema.Message]{
				Model:          model,
				Tools:          []Tool{tool},
				MaxIterations:  tt.maxIterations,
				ReturnDirectly: map[string]bool{"search": tt.returnDirectly},
				OutputKey:      "answer",
				Middlewares:    []TypedReActMiddleware[*schema.Message]{middleware},
			})
			input := &AgentInput{Messages: []Message{schema.UserMessage("Search")}}
			ctx, _ := initRunCtx(t.Context(), "react", input)
			events := drainAgentEvents(t, agent.Run(ctx, input))
			for _, event := range events {
				if event.Err != nil {
					t.Errorf("successful completion emitted an error: %v", event.Err)
				}
			}
			if got := getSession(ctx).Values["answer"]; got != tt.wantOutput {
				t.Errorf("saved output = %v, want %q", got, tt.wantOutput)
			}
			if afterAgentCalls != 1 {
				t.Errorf("AfterAgent calls = %d, want 1", afterAgentCalls)
			}
		})
	}
}

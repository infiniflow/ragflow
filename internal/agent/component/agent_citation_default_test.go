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
	"testing"

	"github.com/cloudwego/eino/schema"

	"ragflow/internal/agent/canvas"
	"ragflow/internal/agent/runtime"
)

func TestAgentFactoryDefaultsCitationEnabled(t *testing.T) {
	c, err := New("Agent", map[string]any{"model_id": "stub"})
	if err != nil {
		t.Fatalf("New(Agent): %v", err)
	}
	if !c.(*AgentComponent).param.Cite {
		t.Error("factory default Cite=false; want true so workflows that omit cite still return source references")
	}

	disabled, err := New("Agent", map[string]any{"model_id": "stub", "cite": false})
	if err != nil {
		t.Fatalf("New(Agent cite=false): %v", err)
	}
	if disabled.(*AgentComponent).param.Cite {
		t.Error("Cite=true after explicit cite=false; want false")
	}
}

func TestAgentFactoryDefaultsCitationGrounding(t *testing.T) {
	inv := &groundingTestInvoker{responses: []string{"answer [ID:c1]"}}
	SetDefaultChatInvoker(inv)
	t.Cleanup(func() { SetDefaultChatInvoker(nil) })

	withAgentRunner(t, func(_ context.Context, _ AgentParam) (*schema.Message, error) {
		return &schema.Message{Role: schema.Assistant, Content: "answer"}, nil
	})

	state := canvas.NewCanvasState("agent-cite-default", "session")
	state.SetRetrievalReferences(
		[]map[string]any{{"id": "c1", "content": "source content"}},
		[]map[string]any{{"doc_id": "d1", "doc_name": "source.pdf", "count": 1}},
	)
	ctx := runtime.WithState(t.Context(), state)
	agent, err := New("Agent", map[string]any{"model_id": "stub"})
	if err != nil {
		t.Fatalf("New(Agent): %v", err)
	}
	out, err := agent.Invoke(ctx, nil, map[string]any{"user_prompt": "question"})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if got := out["content"]; got != "answer [ID:c1]" {
		t.Fatalf("content = %v, want grounded answer with citation", got)
	}
	if got := out["grounding_status"]; got != "applied" {
		t.Fatalf("grounding_status = %v, want applied for Agent DSL without explicit cite", got)
	}
}

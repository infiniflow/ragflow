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

//go:build !ee

package service

import (
	"context"
	"errors"
	"testing"

	"ragflow/internal/agent/canvas"
	"ragflow/internal/entity"
)

func TestCompletionLogHooksAreNoops(t *testing.T) {
	chatResults := make(chan AsyncChatResult)
	if got := logChatCompletion(t.Context(), &entity.Chat{}, nil, true, chatResults); got != chatResults {
		t.Fatal("community chat logging changed the result channel")
	}
	agentResults := make(chan canvas.RunEvent)
	if got := logAgentCompletion(t.Context(), "agent", "session", "private message", agentResults); got != agentResults {
		t.Fatal("community agent logging changed the result channel")
	}
}

func TestOutputFilterHooksAreNoops(t *testing.T) {
	ctx := t.Context()
	if got, err := prepareAgentOutput(ctx); got != ctx || err != nil {
		t.Fatalf("prepareAgentOutput changed the context: %v", err)
	}
	chatResults := make(chan AsyncChatResult)
	if got := (&ChatPipelineService{}).filterChatOutput(ctx, &entity.Chat{}, true, chatResults); got != chatResults {
		t.Fatal("community output filtering changed the chat channel")
	}
	askResults := make(chan AskDelta)
	if got := filterAskOutput(ctx, askResults); got != askResults {
		t.Fatal("community output filtering changed the search channel")
	}
	reference := map[string]any{"content": "secret"}
	answer, thinking, refs := filterAgentOutput(ctx, "secret", "secret", reference)
	if answer != "secret" || thinking != "secret" || refs["content"] != "secret" {
		t.Fatal("community output filtering changed the agent reply")
	}
	_, _, refs = filterAgentOutput(ctx, "", "", nil)
	if refs != nil {
		t.Fatal("community output filtering changed a nil reference")
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if got, err := prepareAgentOutput(canceled); got != canceled || !errors.Is(err, context.Canceled) {
		t.Fatalf("prepareAgentOutput lost cancellation: %v", err)
	}
}

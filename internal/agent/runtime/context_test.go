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

package runtime

import (
	"context"
	"testing"
	"time"
)

func TestParallelMessageScope(t *testing.T) {
	ctx := WithMessageContentSplitter(t.Context(), func(structured bool) MessageContentSplitter {
		return func(content, reasoning string, final bool) string {
			if structured {
				return "structured"
			}
			return "plain"
		}
	})
	SetMessageOutputMode(ctx, "outer@content", true)
	first, second := WithParallelMessageScope(ctx), WithParallelMessageScope(ctx)
	SetMessageOutputMode(first, "model@content", true)
	SetMessageOutputMode(second, "model@content", false)
	for _, tc := range []struct {
		ctx       context.Context
		ref, want string
	}{
		{first, "model@content", "structured"},
		{second, "model@content", "plain"},
		{second, "outer@content", "structured"},
	} {
		split := MessageSplitterFromContext(tc.ctx)(tc.ref)
		if split == nil || split("", "", true) != tc.want {
			t.Errorf("%s: want %s mode", tc.ref, tc.want)
		}
	}
	if MessageSplitterFromContext(ctx)("model@content") != nil {
		t.Error("item mode leaked into parent")
	}
}

func TestAgentMessageCallbacksRunOutsideStateLocks(t *testing.T) {
	assertCompletes := func(name string, fn func()) {
		t.Helper()
		done := make(chan struct{})
		go func() {
			fn()
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Fatalf("%s callback re-entered a locked state", name)
		}
	}

	var agentCtx context.Context
	agentCtx = WithAgentMessageEmitter(t.Context(), func(string, string) {
		_ = AgentMessageEventsEmitted(agentCtx)
	})
	assertCompletes("Agent emitter", func() { EmitAgentMessage(agentCtx, "token", "") })

	var sinkCtx context.Context
	sinkCtx = WithAgentDeltaSink(t.Context(), func(string, string) {
		_ = AgentMessageEventsEmitted(sinkCtx)
	})
	assertCompletes("deferred sink", func() { EmitAgentMessage(sinkCtx, "token", "") })

	var canvasCtx context.Context
	canvasCtx = WithAgentMessageEmitter(t.Context(), func(string, string) {})
	canvasCtx = WithCanvasMessageEmitter(canvasCtx, func(string) {
		_ = AgentMessageEventsEmitted(canvasCtx)
	})
	assertCompletes("Canvas emitter", func() { EmitCanvasMessage(canvasCtx, "message") })

	var lifecycleCtx context.Context
	lifecycleCtx = WithAgentMessageEmitterControl(
		t.Context(),
		func(string, string) {},
		func() bool {
			_ = AgentMessageEventsEmitted(lifecycleCtx)
			return false
		},
		func() { _ = AgentMessageEventsEmitted(lifecycleCtx) },
	)
	assertCompletes("finalize", func() { FinalizeAgentMessage(lifecycleCtx) })
	assertCompletes("reset", func() { ResetAgentMessageEmission(lifecycleCtx) })
}

func TestGetStateFromContextReturnsCanvasState(t *testing.T) {
	state := NewCanvasState("run", "session")
	ctx := WithState(t.Context(), state)

	got, err := GetStateFromContext(ctx)
	if err != nil {
		t.Fatalf("GetStateFromContext: %v", err)
	}
	if got != state {
		t.Fatalf("GetStateFromContext returned %p, want %p", got, state)
	}

	if _, err := GetStateFromContext(t.Context()); err == nil {
		t.Fatal("GetStateFromContext without state returned nil error")
	}
}

func TestAgentMessageRunStateSurvivesInvocationReset(t *testing.T) {
	ctx := WithAgentMessageEmitter(t.Context(), func(string, string) {})
	EmitAgentMessage(ctx, "first", "")
	ResetAgentMessageEmission(ctx)

	if AgentMessageEventsEmitted(ctx) {
		t.Fatal("invocation emitted state survived reset")
	}
	if !AgentMessageEventsEmittedRun(ctx) {
		t.Fatal("run emitted state was cleared by invocation reset")
	}

	suppressedCtx := WithComponentExecutionOptions(ctx, ComponentExecutionOptions{SuppressAgentMessageEvents: true})
	EmitAgentMessage(suppressedCtx, "hidden", "")
	ResetAgentMessageEmission(ctx)
	if !AgentMessageEventsSuppressedRun(ctx) {
		t.Fatal("run suppressed state was cleared by invocation reset")
	}
}

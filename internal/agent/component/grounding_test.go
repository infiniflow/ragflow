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

// Citation-grounding tests. The Agent's post-stream grounding
// call reads chunks from state.Retrieval and makes a second LLM
// call to insert [ID:N] tags. The tests inject canned agentRunner
// + ChatInvoker to verify the call shape and the resulting
// outputs["content"] / outputs["grounding_status"].

package component

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/cloudwego/eino/schema"
	"gorm.io/gorm"

	"ragflow/internal/agent/canvas"
	"ragflow/internal/agent/runtime"
)

// groundingTestInvoker records the chat request and returns a
// canned response. The LLM call shape (system + user messages)
// is the only thing the grounding path cares about, so we record
// the request verbatim and return a fixed string.
type groundingTestInvoker struct {
	mu        sync.Mutex
	lastReq   ChatInvokeRequest
	responses []string
	calls     int
}

type groundingStreamingInvoker struct {
	groundingTestInvoker
	streamCalls int
}

func (g *groundingStreamingInvoker) Stream(ctx context.Context, db *gorm.DB, req ChatInvokeRequest, onDelta func(string, bool) error) (*ChatInvokeResponse, error) {
	g.streamCalls++
	resp, err := g.Invoke(ctx, db, req)
	if err != nil {
		return nil, err
	}
	mid := len(resp.Content) / 2
	for _, delta := range []string{resp.Content[:mid], resp.Content[mid:]} {
		if err := onDelta(delta, false); err != nil {
			return nil, err
		}
	}
	return resp, nil
}

func (g *groundingTestInvoker) Invoke(_ context.Context, _ *gorm.DB, req ChatInvokeRequest) (*ChatInvokeResponse, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.lastReq = req
	g.calls++
	if len(g.responses) == 0 {
		return &ChatInvokeResponse{Content: "grounded"}, nil
	}
	idx := g.calls - 1
	if idx >= len(g.responses) {
		idx = len(g.responses) - 1
	}
	return &ChatInvokeResponse{Content: g.responses[idx]}, nil
}

// groundingHarness installs a streaming invoker returning responses and a
// first-pass agentRunner returning firstPass for the duration of t.
func groundingHarness(t *testing.T, responses []string, firstPass string) *groundingStreamingInvoker {
	t.Helper()
	inv := &groundingStreamingInvoker{groundingTestInvoker: groundingTestInvoker{responses: responses}}
	prev := getDefaultChatInvoker()
	SetDefaultChatInvoker(inv)
	t.Cleanup(func() { SetDefaultChatInvoker(prev) })
	withAgentRunner(t, func(_ context.Context, _ AgentParam) (*schema.Message, error) {
		return &schema.Message{Role: schema.Assistant, Content: firstPass}, nil
	})
	return inv
}

// structuredIDOutputs returns the structured-output schema shared by the
// grounding structured-output tests.
func structuredIDOutputs() map[string]any {
	return map[string]any{
		"structured": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"id": map[string]any{"type": "integer"},
			},
			"required": []any{"id"},
		},
	}
}

// TestGrounding_Applied: Cite=true + state has chunks → second
// LLM call is made and the grounded content replaces the original.
func TestGrounding_Applied(t *testing.T) {
	inv := groundingHarness(t, []string{"grounded answer [ID:0]"}, "original answer")

	state := canvas.NewCanvasState("r1", "t1")
	state.SetRetrievalChunks([]map[string]any{
		{"id": "0", "content": "the source content"},
	})
	ctx := runtime.WithState(t.Context(), state)
	var streamed string
	var deltas int
	ctx = runtime.WithAgentMessageEmitter(ctx, func(content, _ string) {
		streamed += content
		deltas++
	})

	c := NewAgentComponent(AgentParam{ModelID: "stub", Cite: true})
	out, err := c.Invoke(ctx, nil, map[string]any{"user_prompt": "q"})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if got, want := out["content"], "grounded answer [ID:0]"; got != want {
		t.Errorf("content=%v, want %v", got, want)
	}
	if got := out["grounding_status"]; got != "applied" {
		t.Errorf("grounding_status=%v, want 'applied'", got)
	}
	if inv.calls != 1 {
		t.Errorf("expected 1 chat call, got %d", inv.calls)
	}
	if inv.streamCalls != 1 || deltas != 2 || streamed != "grounded answer [ID:0]" {
		t.Errorf("stream calls=%d, deltas=%d, streamed=%q, want 1 / 2 / grounded answer [ID:0]", inv.streamCalls, deltas, streamed)
	}
	// System message should contain the citation prompt + sources block.
	if got := inv.lastReq.Messages[0].Role; got != schema.System {
		t.Errorf("first message role=%v, want System", got)
	}
	if !contains(inv.lastReq.Messages[0].Content, "ID: 0") {
		t.Errorf("system prompt missing source block: %q", inv.lastReq.Messages[0].Content)
	}
}

// TestGrounding_OriginalInstructions: the Agent's resolved system prompt,
// including template values and the structured JSON rule, reaches the
// grounding request in <original_instructions>.
func TestGrounding_OriginalInstructions(t *testing.T) {
	const chineseAnswer = "智能手机市场在第三季度增长了 7.8%。"
	tests := []struct {
		name         string
		systemPrompt string
		firstPass    string
		grounded     string
		outputs      map[string]any
		wantInSystem []string
	}{
		{
			name:         "resolved prompt keeps language",
			systemPrompt: "Keep the user's language and markdown. {{sys.locale}}",
			firstPass:    chineseAnswer,
			grounded:     chineseAnswer + " [ID:0]",
			wantInSystem: []string{
				"<original_instructions>",
				"Keep the user's language and markdown. 简洁清晰",
			},
		},
		{
			name:         "structured output rule",
			systemPrompt: "Keep the user's language. {{sys.locale}}",
			firstPass:    "```json\n{\"id\":1}\n```",
			grounded:     `{"id":1}`,
			outputs:      structuredIDOutputs(),
			wantInSystem: []string{
				"<original_instructions>",
				"Keep the user's language. 简洁清晰",
				"Return your final answer as a single valid JSON object containing these keys: id",
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			inv := groundingHarness(t, []string{tc.grounded}, tc.firstPass)

			state := canvas.NewCanvasState("r1", "t1")
			state.Sys["locale"] = "简洁清晰"
			state.SetRetrievalChunks([]map[string]any{
				{"id": "0", "content": "English source: smartphone shipments grew 7.8% in Q3 2024."},
			})
			ctx := runtime.WithState(t.Context(), state)
			ctx = runtime.WithAgentMessageEmitter(ctx, func(string, string) {})

			params := AgentParam{ModelID: "stub", Cite: true, SystemPrompt: tc.systemPrompt}
			if tc.outputs != nil {
				params = agentParamFromMap(map[string]any{
					"model_id":      "stub",
					"cite":          true,
					"system_prompt": tc.systemPrompt,
					"outputs":       tc.outputs,
				})
			}
			out, err := NewAgentComponent(params).Invoke(ctx, nil, map[string]any{"user_prompt": "q"})
			if err != nil {
				t.Fatalf("Invoke: %v", err)
			}
			if got := out["grounding_status"]; got != "applied" {
				t.Errorf("grounding_status=%v, want 'applied'", got)
			}
			if inv.calls != 1 {
				t.Fatalf("grounding calls=%d, want 1", inv.calls)
			}
			if len(inv.lastReq.Messages) != 2 {
				t.Fatalf("grounding messages=%d, want 2", len(inv.lastReq.Messages))
			}
			sysMsg := inv.lastReq.Messages[0].Content
			for _, want := range tc.wantInSystem {
				if !strings.Contains(sysMsg, want) {
					t.Errorf("grounding system prompt missing %q: %q", want, sysMsg)
				}
			}
			if strings.Contains(sysMsg, "{{sys.locale}}") {
				t.Errorf("grounding system prompt kept unresolved reference: %q", sysMsg)
			}
			if got := inv.lastReq.Messages[1].Content; got != tc.firstPass {
				t.Errorf("grounding user message=%q, want first-pass answer %q", got, tc.firstPass)
			}
		})
	}
}

func TestGrounding_StructuredEmitsCleanedContentOnce(t *testing.T) {
	groundingHarness(t, []string{"```json\n{\"id\":1}\n```"}, "```json\n{\"id\":1}\n```")

	state := canvas.NewCanvasState("r1", "t1")
	state.SetRetrievalChunks([]map[string]any{
		{"id": "0", "content": "the source content"},
	})
	ctx := runtime.WithState(t.Context(), state)
	var streamed string
	var deltas int
	ctx = runtime.WithAgentMessageEmitter(ctx, func(content, _ string) {
		streamed += content
		deltas++
	})

	c := NewAgentComponent(agentParamFromMap(map[string]any{
		"model_id": "stub",
		"cite":     true,
		"outputs":  structuredIDOutputs(),
	}))
	out, err := c.Invoke(ctx, nil, map[string]any{"user_prompt": "q"})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if _, ok := out["structured"].(map[string]any); !ok {
		t.Fatalf("structured=%T (%v)", out["structured"], out["structured"])
	}
	if deltas != 1 {
		t.Fatalf("deltas=%d, want 1 (grounding must not emit before the cleaned answer)", deltas)
	}
	if streamed != out["content"] {
		t.Fatalf("streamed=%q, content=%q", streamed, out["content"])
	}
	if strings.Contains(streamed, "```") {
		t.Fatalf("streamed fenced JSON %q", streamed)
	}
}

// TestGrounding_NoChunks: Cite=true but state has no chunks → no
// grounding call, status reflects "no_chunks".
func TestGrounding_NoChunks(t *testing.T) {
	inv := &groundingTestInvoker{}
	prev := getDefaultChatInvoker()
	SetDefaultChatInvoker(inv)
	defer SetDefaultChatInvoker(prev)

	withAgentRunner(t, func(_ context.Context, _ AgentParam) (*schema.Message, error) {
		return &schema.Message{Role: schema.Assistant, Content: "answer"}, nil
	})

	state := canvas.NewCanvasState("r1", "t1")
	// No SetRetrievalChunks — state has no chunks recorded.
	ctx := runtime.WithState(t.Context(), state)

	c := NewAgentComponent(AgentParam{ModelID: "stub", Cite: true})
	out, err := c.Invoke(ctx, nil, map[string]any{"user_prompt": "q"})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if got, want := out["content"], "answer"; got != want {
		t.Errorf("content=%v, want %v (no grounding should be applied)", got, want)
	}
	if got := out["grounding_status"]; got != "no_chunks" {
		t.Errorf("grounding_status=%v, want 'no_chunks'", got)
	}
	if inv.calls != 0 {
		t.Errorf("expected 0 chat calls, got %d", inv.calls)
	}
}

// TestGrounding_CiteFalse: Cite=false → no grounding call, no
// grounding_status key.
func TestGrounding_CiteFalse(t *testing.T) {
	inv := &groundingTestInvoker{}
	prev := getDefaultChatInvoker()
	SetDefaultChatInvoker(inv)
	defer SetDefaultChatInvoker(prev)

	withAgentRunner(t, func(_ context.Context, _ AgentParam) (*schema.Message, error) {
		return &schema.Message{Role: schema.Assistant, Content: "answer"}, nil
	})

	c := NewAgentComponent(AgentParam{ModelID: "stub", Cite: false})
	out, err := c.Invoke(t.Context(), nil, map[string]any{"user_prompt": "q"})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if _, ok := out["grounding_status"]; ok {
		t.Errorf("grounding_status should be absent when Cite=false, got %v", out["grounding_status"])
	}
	if inv.calls != 0 {
		t.Errorf("expected 0 chat calls, got %d", inv.calls)
	}
}

// TestGrounding_LLMError: grounding LLM call fails → original
// content is preserved, status reflects the error.
func TestGrounding_LLMError(t *testing.T) {
	errInv := &errInvoker{err: errors.New("llm down")}
	prev := getDefaultChatInvoker()
	SetDefaultChatInvoker(errInv)
	defer SetDefaultChatInvoker(prev)

	withAgentRunner(t, func(_ context.Context, _ AgentParam) (*schema.Message, error) {
		return &schema.Message{Role: schema.Assistant, Content: "original"}, nil
	})

	state := canvas.NewCanvasState("r1", "t1")
	state.SetRetrievalChunks([]map[string]any{{"id": "0", "content": "x"}})
	ctx := runtime.WithState(t.Context(), state)

	c := NewAgentComponent(AgentParam{ModelID: "stub", Cite: true})
	out, err := c.Invoke(ctx, nil, map[string]any{"user_prompt": "q"})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if got, want := out["content"], "original"; got != want {
		t.Errorf("content=%v, want %v (original preserved on grounding failure)", got, want)
	}
	got, _ := out["grounding_status"].(string)
	if got == "" || got[:6] != "error:" {
		t.Errorf("grounding_status=%q, want 'error: ...'", got)
	}
}

type groundingWithSibling struct {
	*mockStreamingInvoker
	sibling context.Context
}

func (g *groundingWithSibling) Stream(ctx context.Context, db *gorm.DB, req ChatInvokeRequest, onDelta func(string, bool) error) (*ChatInvokeResponse, error) {
	resp, err := g.mockStreamingInvoker.Stream(ctx, db, req, onDelta)
	// Order the sibling's output after the grounding delta but before the
	// Agent handles the interruption, without relying on scheduler timing.
	var wg sync.WaitGroup
	wg.Go(func() { runtime.EmitCanvasMessageEvent(g.sibling, "sibling", false, false) })
	wg.Wait()
	return resp, err
}

func TestDeferredGroundingInterruptedAfterDelta(t *testing.T) {
	withAgentRunner(t, func(context.Context, AgentParam) (*schema.Message, error) {
		return &schema.Message{Role: schema.Assistant, Content: "original"}, nil
	})
	for _, tc := range []struct {
		name    string
		shared  bool
		sibling bool
	}{
		{name: "shared", shared: true},
		{name: "shared with concurrent sibling", shared: true, sibling: true},
		{name: "incremental"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prev := getDefaultChatInvoker()
			defer SetDefaultChatInvoker(prev)
			inv := &mockStreamingInvoker{deltas: []string{"partial"}, postErr: errors.New("grounding interrupted")}
			state := canvas.NewCanvasState("run", "task")
			state.SetRetrievalChunks([]map[string]any{{"id": "0", "content": "source"}})
			ctx := runtime.WithState(t.Context(), state)
			var events []string
			record := func(text string) { events = append(events, text) }
			ctx = runtime.WithAgentMessageEmitter(ctx, func(text, _ string) { record(text) })
			ctx = runtime.WithCanvasMessageEmitter(ctx, record)
			ctx = runtime.WithCanvasMessageEventEmitter(ctx, func(text string, _, _ bool) { record(text) })
			if tc.sibling {
				SetDefaultChatInvoker(&groundingWithSibling{mockStreamingInvoker: inv, sibling: ctx})
			} else {
				SetDefaultChatInvoker(inv)
			}
			agent := NewAgentComponent(AgentParam{ModelID: "stub", Cite: true, UserPrompt: "q"})
			out, err := agent.Invoke(runtime.WithComponentExecutionOptions(ctx, runtime.ComponentExecutionOptions{
				DeferAgentToMessage: true, ShareAgentResult: tc.shared,
			}), nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			state.SetVar("agent_0", "content", out["content"])
			message, err := NewMessageComponent(nil)
			if err != nil {
				t.Fatal(err)
			}
			out, err = message.Invoke(ctx, nil, map[string]any{"text": "{agent_0@content}"})
			if inv.calls != 1 {
				t.Fatalf("grounding calls = %d, want 1", inv.calls)
			}
			if !tc.shared {
				if err == nil || !strings.Contains(err.Error(), inv.postErr.Error()) {
					t.Fatalf("expected grounding error after visible output, got %v", err)
				}
				if len(events) != 1 || events[0] != "partial" {
					t.Fatalf("visible events = %q, want only the partial answer", events)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if tc.sibling {
				if len(events) == 0 || events[0] != "sibling" {
					t.Fatalf("missing sibling output, got %q", events)
				}
				events = events[1:]
			}
			if out["content"] != "original" || len(events) != 1 || events[0] != "original" {
				t.Fatalf("content = %v, events = %q, want only the original answer", out["content"], events)
			}
			if status, _ := state.GetVar("agent_0@grounding_status"); status != "error: grounding interrupted" {
				t.Fatalf("grounding_status = %v, want recorded interruption", status)
			}
		})
	}
}

// TestGrounding_EmptyContent: grounding LLM returns empty
// content → original is preserved.
func TestGrounding_EmptyContent(t *testing.T) {
	inv := &groundingTestInvoker{responses: []string{""}}
	prev := getDefaultChatInvoker()
	SetDefaultChatInvoker(inv)
	defer SetDefaultChatInvoker(prev)

	withAgentRunner(t, func(_ context.Context, _ AgentParam) (*schema.Message, error) {
		return &schema.Message{Role: schema.Assistant, Content: "original"}, nil
	})

	state := canvas.NewCanvasState("r1", "t1")
	state.SetRetrievalChunks([]map[string]any{{"id": "0", "content": "x"}})
	ctx := runtime.WithState(t.Context(), state)

	c := NewAgentComponent(AgentParam{ModelID: "stub", Cite: true})
	out, err := c.Invoke(ctx, nil, map[string]any{"user_prompt": "q"})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if got, want := out["content"], "original"; got != want {
		t.Errorf("content=%v, want %v (empty grounding should preserve original)", got, want)
	}
}

// TestCitationGroundingHasSubstantiveText: marker-only strings are rejected;
// real answer text (with or without markers) is accepted.
func TestCitationGroundingHasSubstantiveText(t *testing.T) {
	cases := []struct {
		in   string
		want bool
	}{
		{"", false},
		{"   ", false},
		{"[ID:0]", false},
		{"[ID:0] [ID:1]", false},
		{"[ID: 0]\n[ID:1]", false},
		{"[ID:simple-0]", false},
		{"[ID:ck-1]", false},
		{"[ID:simple-0] [ID:ck-1]", false},
		{"[ID: simple-0]", false},
		{"[2026]", true},
		{"  [2026]  ", true},
		{"The reimbursement request requires manager approval.", true},
		{"The reimbursement request requires manager approval. [ID:0]", true},
		{"The reimbursement request requires manager approval. [ID:simple-0]", true},
		{"[ID:oops more [link] end", true},
		{"答案[ID:0]", true},
		{"答案[ID:ck-1]", true},
	}
	for _, tc := range cases {
		if got := citationGroundingHasSubstantiveText(tc.in); got != tc.want {
			t.Errorf("citationGroundingHasSubstantiveText(%q)=%v, want %v", tc.in, got, tc.want)
		}
	}
}

// TestGrounding_MarkerOnlyFallsBack: non-streaming grounding that returns
// only [ID:…] markers must keep the first-pass answer (#20613).
func TestGrounding_MarkerOnlyFallsBack(t *testing.T) {
	inv := &groundingTestInvoker{responses: []string{"[ID:0] [ID:1]"}}
	prev := getDefaultChatInvoker()
	SetDefaultChatInvoker(inv)
	defer SetDefaultChatInvoker(prev)

	withAgentRunner(t, func(_ context.Context, _ AgentParam) (*schema.Message, error) {
		return &schema.Message{Role: schema.Assistant, Content: "The reimbursement request requires manager approval."}, nil
	})

	state := canvas.NewCanvasState("r1", "t1")
	state.SetRetrievalChunks([]map[string]any{{"id": "0", "content": "policy text"}})
	ctx := runtime.WithState(t.Context(), state)

	c := NewAgentComponent(AgentParam{ModelID: "stub", Cite: true})
	out, err := c.Invoke(ctx, nil, map[string]any{"user_prompt": "q"})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	want := "The reimbursement request requires manager approval."
	if got, _ := out["content"].(string); got != want {
		t.Errorf("content=%q, want %q (marker-only grounding must not replace original)", got, want)
	}
	if got := out["grounding_status"]; got == "applied" {
		t.Errorf("grounding_status=%v, want not applied for marker-only response", got)
	}
	if inv.calls != 1 {
		t.Errorf("expected 1 grounding call, got %d", inv.calls)
	}
}

// TestGrounding_MarkerOnlyStreamErrors: once marker-only deltas have been
// streamed, grounding must surface an error rather than silently accepting
// the markers or re-emitting the original answer afterward (#20613).
func TestGrounding_MarkerOnlyStreamErrors(t *testing.T) {
	inv := &groundingStreamingInvoker{groundingTestInvoker: groundingTestInvoker{responses: []string{"[ID:0] [ID:1]"}}}
	prev := getDefaultChatInvoker()
	SetDefaultChatInvoker(inv)
	defer SetDefaultChatInvoker(prev)

	withAgentRunner(t, func(_ context.Context, _ AgentParam) (*schema.Message, error) {
		return &schema.Message{Role: schema.Assistant, Content: "The reimbursement request requires manager approval."}, nil
	})

	state := canvas.NewCanvasState("r1", "t1")
	state.SetRetrievalChunks([]map[string]any{{"id": "0", "content": "policy text"}})
	ctx := runtime.WithState(t.Context(), state)
	var streamed string
	ctx = runtime.WithAgentMessageEmitter(ctx, func(content, _ string) {
		streamed += content
	})

	c := NewAgentComponent(AgentParam{ModelID: "stub", Cite: true})
	_, err := c.Invoke(ctx, nil, map[string]any{"user_prompt": "q"})
	if err == nil {
		t.Fatal("Invoke: want error after marker-only grounding stream, got nil")
	}
	if !strings.Contains(err.Error(), "markers without answer text") {
		t.Errorf("error=%v, want markers-without-answer-text", err)
	}
	if streamed == "" {
		t.Error("expected marker deltas to have been emitted before the error")
	}
	if inv.streamCalls != 1 {
		t.Errorf("expected 1 stream call, got %d", inv.streamCalls)
	}
}

// TestGrounding_NonNumericMarkerOnlyFallsBack: retrieval chunk IDs may be
// non-numeric (e.g. simple-0). Marker-only grounding with those IDs must still
// keep the first-pass answer (#20685 review).
func TestGrounding_NonNumericMarkerOnlyFallsBack(t *testing.T) {
	inv := &groundingTestInvoker{responses: []string{"[ID:simple-0]"}}
	prev := getDefaultChatInvoker()
	SetDefaultChatInvoker(inv)
	defer SetDefaultChatInvoker(prev)

	withAgentRunner(t, func(_ context.Context, _ AgentParam) (*schema.Message, error) {
		return &schema.Message{Role: schema.Assistant, Content: "The reimbursement request requires manager approval."}, nil
	})

	state := canvas.NewCanvasState("r1", "t1")
	state.SetRetrievalChunks([]map[string]any{{"id": "simple-0", "content": "policy text"}})
	ctx := runtime.WithState(t.Context(), state)

	c := NewAgentComponent(AgentParam{ModelID: "stub", Cite: true})
	out, err := c.Invoke(ctx, nil, map[string]any{"user_prompt": "q"})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	want := "The reimbursement request requires manager approval."
	if got, _ := out["content"].(string); got != want {
		t.Errorf("content=%q, want %q (non-numeric marker-only grounding must not replace original)", got, want)
	}
	if got := out["grounding_status"]; got == "applied" {
		t.Errorf("grounding_status=%v, want not applied for marker-only response", got)
	}
	if inv.calls != 1 {
		t.Errorf("expected 1 grounding call, got %d", inv.calls)
	}
}

// TestGrounding_NonNumericMarkerOnlyStreamErrors: streamed marker-only
// responses with non-numeric IDs must error the same way as numeric ones.
func TestGrounding_NonNumericMarkerOnlyStreamErrors(t *testing.T) {
	inv := &groundingStreamingInvoker{groundingTestInvoker: groundingTestInvoker{responses: []string{"[ID:simple-0] [ID:ck-1]"}}}
	prev := getDefaultChatInvoker()
	SetDefaultChatInvoker(inv)
	defer SetDefaultChatInvoker(prev)

	withAgentRunner(t, func(_ context.Context, _ AgentParam) (*schema.Message, error) {
		return &schema.Message{Role: schema.Assistant, Content: "The reimbursement request requires manager approval."}, nil
	})

	state := canvas.NewCanvasState("r1", "t1")
	state.SetRetrievalChunks([]map[string]any{
		{"id": "simple-0", "content": "policy text"},
		{"id": "ck-1", "content": "more policy"},
	})
	ctx := runtime.WithState(t.Context(), state)
	var streamed string
	ctx = runtime.WithAgentMessageEmitter(ctx, func(content, _ string) {
		streamed += content
	})

	c := NewAgentComponent(AgentParam{ModelID: "stub", Cite: true})
	_, err := c.Invoke(ctx, nil, map[string]any{"user_prompt": "q"})
	if err == nil {
		t.Fatal("Invoke: want error after non-numeric marker-only grounding stream, got nil")
	}
	if !strings.Contains(err.Error(), "markers without answer text") {
		t.Errorf("error=%v, want markers-without-answer-text", err)
	}
	if streamed == "" {
		t.Error("expected marker deltas to have been emitted before the error")
	}
	if inv.streamCalls != 1 {
		t.Errorf("expected 1 stream call, got %d", inv.streamCalls)
	}
}

// TestGrounding_MarkersWithTextStillApplied: a grounded answer that keeps
// substantive text plus markers is still accepted.
func TestGrounding_MarkersWithTextStillApplied(t *testing.T) {
	inv := &groundingTestInvoker{responses: []string{"The reimbursement request requires manager approval. [ID:0]"}}
	prev := getDefaultChatInvoker()
	SetDefaultChatInvoker(inv)
	defer SetDefaultChatInvoker(prev)

	withAgentRunner(t, func(_ context.Context, _ AgentParam) (*schema.Message, error) {
		return &schema.Message{Role: schema.Assistant, Content: "The reimbursement request requires manager approval."}, nil
	})

	state := canvas.NewCanvasState("r1", "t1")
	state.SetRetrievalChunks([]map[string]any{{"id": "0", "content": "policy text"}})
	ctx := runtime.WithState(t.Context(), state)

	c := NewAgentComponent(AgentParam{ModelID: "stub", Cite: true})
	out, err := c.Invoke(ctx, nil, map[string]any{"user_prompt": "q"})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	want := "The reimbursement request requires manager approval. [ID:0]"
	if got, _ := out["content"].(string); got != want {
		t.Errorf("content=%q, want %q", got, want)
	}
	if got := out["grounding_status"]; got != "applied" {
		t.Errorf("grounding_status=%v, want applied", got)
	}
}

type errInvoker struct {
	err error
}

func (e *errInvoker) Invoke(_ context.Context, _ *gorm.DB, _ ChatInvokeRequest) (*ChatInvokeResponse, error) {
	return nil, e.err
}

// contains is a tiny strings.Contains alias kept local to avoid an
// extra import in this single-use case.
func contains(haystack, needle string) bool {
	if needle == "" {
		return true
	}
	for i := 0; i+len(needle) <= len(haystack); i++ {
		if haystack[i:i+len(needle)] == needle {
			return true
		}
	}
	return false
}

// TestGrounding_OverflowSkips: a grounding request that cannot fit the
// model's context budget is skipped without calling the model or changing the
// first-pass answer.
func TestGrounding_OverflowSkips(t *testing.T) {
	inv := groundingHarness(t, []string{"grounded answer [ID:0]"}, "original answer")

	state := canvas.NewCanvasState("r1", "t1")
	state.SetRetrievalChunks([]map[string]any{
		{"id": "0", "content": "the source content"},
	})
	ctx := runtime.WithState(t.Context(), state)
	ctx = runtime.WithAgentMessageEmitter(ctx, func(string, string) {})

	params := AgentParam{ModelID: "stub", Cite: true, SystemPrompt: strings.Repeat("instruction ", 20000)}
	out, err := NewAgentComponent(params).Invoke(ctx, nil, map[string]any{"user_prompt": "q"})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if got, want := out["content"], "original answer"; got != want {
		t.Errorf("content=%v, want %v", got, want)
	}
	if inv.calls != 0 {
		t.Errorf("grounding calls = %d, want 0", inv.calls)
	}
	if got := out["grounding_status"]; got == "applied" {
		t.Errorf("grounding_status=%v, want not applied", got)
	}
}

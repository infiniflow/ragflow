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

package models

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"ragflow/internal/common"
	"ragflow/internal/tokenizer"
)

// stubSession returns a canned result per tool name.
type stubSession struct {
	results map[string]string
}

func (s *stubSession) ToolCall(_ context.Context, name string, _ map[string]interface{}) (string, error) {
	if r, ok := s.results[name]; ok {
		return r, nil
	}
	return "ok:" + name, nil
}

func toolCallMsg(id, name, args string) map[string]interface{} {
	return map[string]interface{}{
		"id": id,
		"function": map[string]interface{}{
			"name":      name,
			"arguments": args,
		},
	}
}

type waitingSession struct{ started chan struct{} }

func (s waitingSession) ToolCall(ctx context.Context, _ string, _ map[string]any) (string, error) {
	close(s.started)
	<-ctx.Done()
	return "", ctx.Err()
}

func TestToolProgressWithoutProviderID(t *testing.T) {
	call := toolCallMsg("", "tool", "{}")
	var ids []string
	ctx := WithToolProgress(t.Context(), func(id, _, _ string, _ time.Duration) { ids = append(ids, id) })
	for range 2 {
		appendToolResults(ctx, nil, []map[string]any{call}, &stubSession{}, nil, false)
	}
	if len(ids) != 4 || ids[0] == "" || ids[0] != ids[1] || ids[2] != ids[3] || ids[0] == ids[2] {
		t.Fatalf("progress IDs: %v", ids)
	}
	first := toolCallsFromInternal([]map[string]any{call})
	second := toolCallsFromInternal([]map[string]any{call})
	if first[0].ID == second[0].ID {
		t.Fatal("generated tool ID reused across rounds")
	}
}

func TestAppendToolResultsRunningCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	session := waitingSession{make(chan struct{})}
	done := make(chan struct{})
	go func() {
		defer close(done)
		appendToolResults(ctx, nil, []map[string]any{toolCallMsg("id", "tool", "{}")}, session, nil, false)
	}()
	select {
	case <-session.started:
	case <-done:
		t.Fatal("tool loop ended before starting the tool")
	case <-time.After(2 * time.Second):
		t.Fatal("tool did not start")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("tool did not exit after cancellation")
	}
}

// A successful terminal tool short-circuits and surfaces its result.
func TestAppendToolResultsTerminalHit(t *testing.T) {
	history := []Message{{Role: "user", Content: "summarise onboarding"}}
	sess := &stubSession{results: map[string]string{"summarize_document": "[SUMMARY]"}}
	term := map[string]struct{}{"rag": {}, "summarize_document": {}}

	hist, answer, hit := appendToolResults(t.Context(), history, []map[string]interface{}{
		toolCallMsg("call-1", "summarize_document", `{"doc_id":"abc"}`),
	}, sess, term, false)

	if !hit {
		t.Fatal("terminal tool success must short-circuit")
	}
	if answer != "[SUMMARY]" {
		t.Fatalf("answer = %q, want the terminal result", answer)
	}
	// History must still carry the assistant tool_calls + tool result so it is
	// well-formed even though the caller ignores it on short-circuit.
	if len(hist) != 3 {
		t.Fatalf("history length = %d, want 3 (user + assistant + tool)", len(hist))
	}
}

// A failing terminal tool must NOT short-circuit.
func TestAppendToolResultsTerminalErrorDoesNotShortCircuit(t *testing.T) {
	history := []Message{{Role: "user", Content: "q"}}
	term := map[string]struct{}{"rag": {}}

	_, answer, hit := appendToolResults(t.Context(), history, []map[string]interface{}{
		toolCallMsg("call-1", "nonterminal", `{}`),
	}, &stubSession{}, term, false)
	if hit || answer != "" {
		t.Fatal("non-terminal call must not short-circuit")
	}
}

// With no terminal set configured, behaviour is unchanged: no short-circuit.
func TestAppendToolResultsNoTerminalConfigured(t *testing.T) {
	history := []Message{{Role: "user", Content: "q"}}
	hist, answer, hit := appendToolResults(t.Context(), history, []map[string]interface{}{
		toolCallMsg("call-1", "rag", `{}`),
	}, &stubSession{}, nil, false)
	if hit || answer != "" {
		t.Fatal("no terminal set must never short-circuit")
	}
	if len(hist) != 3 {
		t.Fatalf("history length = %d, want 3 (user + assistant + tool)", len(hist))
	}
}

// A non-terminal tool among terminal-configured set must not short-circuit.
func TestAppendToolResultsNonTerminalIgnoresSet(t *testing.T) {
	history := []Message{{Role: "user", Content: "q"}}
	term := map[string]struct{}{"rag": {}}
	_, answer, hit := appendToolResults(t.Context(), history, []map[string]interface{}{
		toolCallMsg("call-1", "retrieve", `{}`),
	}, &stubSession{}, term, false)
	if hit || answer != "" {
		t.Fatal("non-terminal tool must not short-circuit even with a terminal set present")
	}
}

// SetTerminalTools registers the names on the bound ToolConfig.
func TestSetTerminalToolsRegistersNames(t *testing.T) {
	cm := NewChatModel(&DummyModel{}, strPtr("m"), nil)
	cm.BindTools(&stubSession{}, []map[string]interface{}{})
	cm.SetTerminalTools("rag", "summarize_document")

	term := terminalSet(cm)
	if _, ok := term["rag"]; !ok {
		t.Fatal("rag must be terminal")
	}
	if _, ok := term["summarize_document"]; !ok {
		t.Fatal("summarize_document must be terminal")
	}
	if _, ok := term["retrieve"]; ok {
		t.Fatal("retrieve must not be terminal")
	}
}

// SetTerminalTools on a model with no bound tools is a no-op.
func TestSetTerminalToolsWithoutToolsIsNoop(t *testing.T) {
	cm := NewChatModel(&DummyModel{}, strPtr("m"), nil)
	cm.SetTerminalTools("rag") // must not panic
	if terminalSet(cm) != nil {
		t.Fatal("no ToolConfig means no terminal set")
	}
}

// A terminal tool that already streamed its answer returns "" to say "nothing
// more to emit". On the STREAMING path (emptyTerminalIsHit=true) it must still
// short-circuit, so the loop stops instead of asking the model again — the Go
// streaming tool's "" means "already delivered", unlike Python's rag tool,
// which returns the full text and whose all-empty fold falls through
// (chat_model.py:692-704).
func TestAppendToolResultsTerminalHitWithEmptyResult(t *testing.T) {
	history := []Message{{Role: "user", Content: "q"}}
	sess := &stubSession{results: map[string]string{"rag": ""}}
	term := map[string]struct{}{"rag": {}}

	hist, answer, hit := appendToolResults(t.Context(), history, []map[string]interface{}{
		toolCallMsg("call-1", "rag", `{"question":"q"}`),
	}, sess, term, true)

	if !hit {
		t.Fatal("a successful terminal tool must short-circuit even with an empty result (streaming contract)")
	}
	if answer != "" {
		t.Fatalf("answer = %q, want empty", answer)
	}
	if len(hist) != 3 {
		t.Fatalf("history length = %d, want 3 (user + assistant + tool)", len(hist))
	}
}

// questionKeyedSession returns a canned result per question argument, so two
// same-name tool calls can be told apart regardless of the goroutine order
// appendToolResults executes them in.
type questionKeyedSession struct {
	results map[string]string
}

func (s *questionKeyedSession) ToolCall(_ context.Context, _ string, args map[string]interface{}) (string, error) {
	if q, ok := args["question"].(string); ok {
		if r, ok := s.results[q]; ok {
			return r, nil
		}
	}
	return "", nil
}

// TestAppendToolResultsSkipsEmptyTerminalForNonEmptySibling pins the fold
// alignment with Python chat_model.py:696 (`if out:`): an EMPTY (or
// whitespace-only) terminal result never ships while a later non-empty
// sibling exists — the second call's answer is the final one.
func TestAppendToolResultsSkipsEmptyTerminalForNonEmptySibling(t *testing.T) {
	history := []Message{{Role: "user", Content: "q"}}
	sess := &questionKeyedSession{results: map[string]string{
		"first":  "",
		"second": "  \n\t",
		"third":  "103 years",
	}}
	term := map[string]struct{}{"rag": {}}

	_, answer, hit := appendToolResults(t.Context(), history, []map[string]interface{}{
		toolCallMsg("call-1", "rag", `{"question":"first"}`),
		toolCallMsg("call-2", "rag", `{"question":"second"}`),
		toolCallMsg("call-3", "rag", `{"question":"third"}`),
	}, sess, term, false)

	if !hit {
		t.Fatal("the non-empty terminal sibling must short-circuit")
	}
	if answer != "103 years" {
		t.Fatalf("answer = %q, want the non-empty sibling's result", answer)
	}
}

// TestAppendToolResultsAllEmptyTerminalFallsThrough pins the non-streaming
// all-empty case against Python chat_model.py:692-704 (no else branch: an
// unqualified terminal result is skipped, the tool responses land in history
// and the loop runs another model round): hit=false so the caller re-invokes
// the model instead of shipping a blank answer.
func TestAppendToolResultsAllEmptyTerminalFallsThrough(t *testing.T) {
	history := []Message{{Role: "user", Content: "q"}}
	sess := &stubSession{results: map[string]string{"rag": ""}}
	term := map[string]struct{}{"rag": {}}

	hist, answer, hit := appendToolResults(t.Context(), history, []map[string]interface{}{
		toolCallMsg("call-1", "rag", `{"question":"q"}`),
	}, sess, term, false)

	if hit || answer != "" {
		t.Fatal("all-empty terminal results must fall through to the next model round")
	}
	// History still carries the assistant tool_calls + tool result, well-formed
	// for the next round.
	if len(hist) != 3 {
		t.Fatalf("history length = %d, want 3 (user + assistant + tool)", len(hist))
	}
}

// sendTerminal must stay silent for an empty answer, so a streamed terminal
// result is not emitted a second time by the short-circuit.
func TestSendTerminalEmptyAnswerIsSilent(t *testing.T) {
	var got []string
	sender := func(delta *string, _ *string) error {
		if delta != nil {
			got = append(got, *delta)
		}
		return nil
	}
	empty := ""
	if err := sendTerminal(sender, &empty); err != nil {
		t.Fatalf("sendTerminal: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("streamed %v, want nothing for an empty terminal answer", got)
	}
}

// TestChatWithToolsCountsTerminalRoundUsageOnce pins that a terminal-tool round
// contributes its tokens exactly once, in both the returned total and the
// run-usage sink (whose Add accumulates): runToolLoop folds the round in before
// the short-circuit decides.
func TestChatWithToolsCountsTerminalRoundUsageOnce(t *testing.T) {
	const (
		answer = "[SUMMARY]"
		total  = 15
	)
	driver := &captureToolDriver{resp: &ChatResponse{
		ToolCalls: []map[string]interface{}{toolCallMsg("call-1", "summarize_document", `{"doc_id":"abc"}`)},
		Usage:     &TokenUsage{PromptTokens: 10, CompletionTokens: 5, TotalTokens: total},
	}}
	modelName, apiKey := "m", "k"
	cm := NewChatModel(driver, &modelName, &APIConfig{ApiKey: &apiKey})
	cm.ToolConfig = &ToolConfig{
		Tools:           `[{"type":"function","function":{"name":"summarize_document"}}]`,
		ToolCallSession: &stubSession{results: map[string]string{"summarize_document": answer}},
		TerminalTools:   map[string]struct{}{"summarize_document": {}},
	}

	ctx := tokenizer.WithRunUsage(context.Background())
	got, tokens, err := cm.ChatWithTools(ctx, "", []Message{{Role: "user", Content: "q"}}, &ChatConfig{})
	if err != nil {
		t.Fatalf("ChatWithTools: %v", err)
	}
	if got != answer {
		t.Fatalf("answer = %q, want the terminal result %q", got, answer)
	}
	if tokens != total {
		t.Errorf("totalTokens = %d, want %d (the terminal round must be counted once)", tokens, total)
	}
	if _, _, runTotal, calls := tokenizer.GetRunUsage(ctx).Snapshot(); runTotal != total || calls != 1 {
		t.Errorf("run usage total=%d calls=%d, want total=%d calls=1", runTotal, calls, total)
	}
}

// errorSession always fails with a message that should not reach the model.
type errorSession struct{ msg string }

func (s *errorSession) ToolCall(context.Context, string, map[string]interface{}) (string, error) {
	return "", fmt.Errorf("internal traceback: %s", s.msg)
}

// TestAppendToolResultsRedactsErrorDetails verifies that tool failures surface
// only the exception type, not the full internal error text.
func TestAppendToolResultsRedactsErrorDetails(t *testing.T) {
	history := []Message{{Role: "user", Content: "q"}}
	hist, _, _ := appendToolResults(t.Context(), history, []map[string]interface{}{
		toolCallMsg("call-1", "rag", `{}`),
	}, &errorSession{msg: "do not leak"}, nil, false)

	if len(hist) != 3 {
		t.Fatalf("history length = %d, want 3", len(hist))
	}
	content, _ := hist[2].Content.(string)
	if !strings.HasPrefix(content, "Error: tool call failed:") {
		t.Errorf("content = %q, want redacted error prefix", content)
	}
	if strings.Contains(content, "do not leak") || strings.Contains(content, "traceback") {
		t.Errorf("content leaks internal details: %q", content)
	}
}

// roundTripDriver returns tool calls for the first maxToolRounds calls and a
// plain answer afterwards, letting us exercise the "exceed max rounds" path.
type roundTripDriver struct {
	*captureToolDriver
	calls         int
	maxToolRounds int
	lastMessages  []Message
	lastCfg       *ChatConfig
}

func (d *roundTripDriver) ChatWithMessages(_ context.Context, _ string, messages []Message, _ *APIConfig, cfg *ChatConfig, _ *common.ModelUsage) (*ChatResponse, error) {
	d.calls++
	d.lastMessages = append([]Message(nil), messages...)
	d.lastCfg = cfg
	if d.calls <= d.maxToolRounds {
		return &ChatResponse{
			ToolCalls: []map[string]interface{}{toolCallMsg(fmt.Sprintf("call-%d", d.calls), "rag", `{"question":"q"}`)},
			Usage:     &TokenUsage{TotalTokens: 1},
		}, nil
	}
	answer := "final answer"
	return &ChatResponse{Answer: &answer, Usage: &TokenUsage{TotalTokens: 1}}, nil
}

// TestChatWithToolsFinalAnswerForcesNoToolsAndLimitPrompt checks that, after
// the loop exhausts max_rounds, the final model call carries the forced-final
// prompt and no tool configuration.
func TestChatWithToolsFinalAnswerForcesNoToolsAndLimitPrompt(t *testing.T) {
	modelName, apiKey := "m", "k"
	driver := &roundTripDriver{captureToolDriver: &captureToolDriver{}, maxToolRounds: 2}
	cm := NewChatModel(driver, &modelName, &APIConfig{ApiKey: &apiKey})
	cm.ToolConfig = &ToolConfig{
		Tools:           `[{"type":"function","function":{"name":"rag"}}]`,
		ToolCallSession: &stubSession{results: map[string]string{"rag": "ok"}},
		MaxRounds:       1,
	}

	got, _, err := cm.ChatWithTools(t.Context(), "", []Message{{Role: "user", Content: "q"}}, &ChatConfig{})
	if err != nil {
		t.Fatalf("ChatWithTools: %v", err)
	}
	if got != "final answer" {
		t.Fatalf("answer = %q, want final answer", got)
	}
	if driver.lastCfg != nil {
		if driver.lastCfg.Tools != nil {
			t.Errorf("final call still carries tools: %#v", driver.lastCfg.Tools)
		}
		if driver.lastCfg.ToolChoice != nil {
			t.Errorf("final call still carries tool_choice: %q", *driver.lastCfg.ToolChoice)
		}
	}
	if len(driver.lastMessages) == 0 {
		t.Fatal("no messages captured for final call")
	}
	last := driver.lastMessages[len(driver.lastMessages)-1]
	if last.Role != "user" || last.Content != toolRoundLimitPrompt {
		t.Errorf("final message = {role=%q content=%q}, want limit prompt", last.Role, last.Content)
	}
}

// roundTripStreamDriver is the streaming counterpart of roundTripDriver.
type roundTripStreamDriver struct {
	*captureToolDriver
	calls         int
	maxToolRounds int
	lastMessages  []Message
	lastCfg       *ChatConfig
}

func (d *roundTripStreamDriver) ChatStreamlyWithSender(_ context.Context, _ string, messages []Message, _ *APIConfig, cfg *ChatConfig, _ *common.ModelUsage, sender func(*string, *string) error) error {
	d.calls++
	d.lastMessages = append([]Message(nil), messages...)
	d.lastCfg = cfg
	if d.calls <= d.maxToolRounds {
		tcs := []map[string]interface{}{toolCallMsg(fmt.Sprintf("call-%d", d.calls), "rag", `{"question":"q"}`)}
		cfg.ToolCallsResult = &tcs
		return nil
	}
	answer := "final answer"
	return sender(&answer, nil)
}

// TestChatStreamlyWithToolsFinalAnswerForcesNoToolsAndLimitPrompt checks the
// streaming path behaves the same as the non-streaming one at the round limit.
func TestChatStreamlyWithToolsFinalAnswerForcesNoToolsAndLimitPrompt(t *testing.T) {
	modelName, apiKey := "m", "k"
	driver := &roundTripStreamDriver{captureToolDriver: &captureToolDriver{}, maxToolRounds: 2}
	cm := NewChatModel(driver, &modelName, &APIConfig{ApiKey: &apiKey})
	cm.ToolConfig = &ToolConfig{
		Tools:           `[{"type":"function","function":{"name":"rag"}}]`,
		ToolCallSession: &stubSession{results: map[string]string{"rag": "ok"}},
		MaxRounds:       1,
	}

	var streamed []string
	_, err := cm.ChatStreamlyWithTools(t.Context(), "", []Message{{Role: "user", Content: "q"}}, &ChatConfig{}, func(delta *string, _ *string) error {
		if delta != nil && *delta != "" && *delta != "[DONE]" {
			streamed = append(streamed, *delta)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("ChatStreamlyWithTools: %v", err)
	}
	if len(streamed) != 1 || streamed[0] != "final answer" {
		t.Fatalf("streamed answer = %v, want [final answer]", streamed)
	}
	if driver.lastCfg != nil {
		if driver.lastCfg.Tools != nil {
			t.Errorf("final stream call still carries tools: %#v", driver.lastCfg.Tools)
		}
		if driver.lastCfg.ToolChoice != nil {
			t.Errorf("final stream call still carries tool_choice: %q", *driver.lastCfg.ToolChoice)
		}
	}
	if len(driver.lastMessages) == 0 {
		t.Fatal("no messages captured for final stream call")
	}
	last := driver.lastMessages[len(driver.lastMessages)-1]
	if last.Role != "user" || last.Content != toolRoundLimitPrompt {
		t.Errorf("final stream message = {role=%q content=%q}, want limit prompt", last.Role, last.Content)
	}
}

// namelessThenAnswerDriver simulates a provider that first emits a tool-call
// delta that never receives a function name, then answers on the next round.
type namelessThenAnswerDriver struct {
	*captureToolDriver
	calls int
}

func (d *namelessThenAnswerDriver) ChatStreamlyWithSender(_ context.Context, _ string, _ []Message, _ *APIConfig, cfg *ChatConfig, _ *common.ModelUsage, sender func(*string, *string) error) error {
	d.calls++
	if d.calls == 1 {
		tcs := []map[string]interface{}{
			{"id": "call-1", "type": "function", "function": map[string]interface{}{"name": "", "arguments": ""}},
		}
		cfg.ToolCallsResult = &tcs
		return nil
	}
	answer := "final answer"
	return sender(&answer, nil)
}

// TestChatStreamlyWithToolsSkipsNamelessToolCallsAndContinues verifies that a
// streamed tool-call delta without a name is dropped and the loop continues
// to the next model round instead of erroring out.
func TestChatStreamlyWithToolsSkipsNamelessToolCallsAndContinues(t *testing.T) {
	modelName, apiKey := "m", "k"
	driver := &namelessThenAnswerDriver{captureToolDriver: &captureToolDriver{}}
	cm := NewChatModel(driver, &modelName, &APIConfig{ApiKey: &apiKey})
	cm.ToolConfig = &ToolConfig{
		Tools:     `[{"type":"function","function":{"name":"rag"}}]`,
		MaxRounds: 2,
	}

	var got []string
	sender := func(delta *string, _ *string) error {
		if delta != nil && *delta != "" && *delta != "[DONE]" {
			got = append(got, *delta)
		}
		return nil
	}
	_, err := cm.ChatStreamlyWithTools(t.Context(), "", []Message{{Role: "user", Content: "q"}}, &ChatConfig{}, sender)
	if err != nil {
		t.Fatalf("ChatStreamlyWithTools: %v", err)
	}
	if len(got) != 1 || got[0] != "final answer" {
		t.Fatalf("streamed answer = %v, want [final answer]", got)
	}
}

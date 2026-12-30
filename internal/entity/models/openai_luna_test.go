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
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/cloudwego/eino/schema"
)

type lunaSession struct{ calls atomic.Int32 }

func (s *lunaSession) ToolCall(_ context.Context, name string, args map[string]any) (string, error) {
	s.calls.Add(1)
	if name != "lookup" || args["q"] != "abc" {
		return "", fmt.Errorf("unexpected call %s %v", name, args)
	}
	return "result42", nil
}

func TestLunaToolLoop(t *testing.T) {
	withSSRFBypass(t)
	for _, stream := range []bool{false, true} {
		for _, limit := range []int{1, 2} {
			t.Run(fmt.Sprintf("stream=%t/limit=%d", stream, limit), func(t *testing.T) {
				// The loop counts from zero through MaxRounds, inclusive.
				wantCalls := int32(1)
				if limit == 1 {
					wantCalls = 2
				}
				var requests atomic.Int32
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					n := requests.Add(1)
					var b map[string]any
					if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
						t.Error(err)
						return
					}
					if r.URL.Path != "/v1/chat/completions" || b["model"] != "gpt-6-luna" || b["stream"] != stream {
						t.Error("unexpected endpoint or model")
					}
					if b["tools"] != nil && b["reasoning_effort"] != "none" {
						http.Error(w, "Function tools with reasoning_effort are not supported for gpt-6-luna in /v1/chat/completions. To use function tools, use /v1/responses or set reasoning_effort to 'none'.", 400)
						return
					}
					if b["reasoning_effort"] != "none" || b["max_completion_tokens"] != float64(120) || b["max_tokens"] != nil || (b["tools"] != nil) != (n <= 2) {
						t.Errorf("round %d: %v", n, b)
					}
					msg := `{"role":"assistant","content":"done"}`
					finish := "stop"
					if n == 1 {
						msg = `{"role":"assistant","tool_calls":[{"index":0,"id":"id1","type":"function","function":{"name":"lookup","arguments":"{\"q\":\"abc\"}"}}]}`
						finish = "tool_calls"
					} else {
						raw, _ := json.Marshal(b["messages"])
						for _, part := range []string{`"tool_calls"`, `"id":"id1"`, `"role":"tool"`, `"tool_call_id":"id1"`, "result42"} {
							if !strings.Contains(string(raw), part) {
								t.Errorf("missing %s in %s", part, raw)
							}
						}
					}
					if n == 2 && limit == 1 {
						msg = `{"role":"assistant","tool_calls":[{"index":0,"id":"id2","type":"function","function":{"name":"lookup","arguments":"{\"q\":\"abc\"}"}}]}`
						finish = "tool_calls"
					}
					if n == 3 {
						raw, _ := json.Marshal(b["messages"])
						if b["tool_choice"] != nil || !strings.Contains(string(raw), `"tool_call_id":"id2"`) || !strings.Contains(string(raw), toolRoundLimitPrompt) {
							t.Errorf("invalid summary: %s", raw)
						}
					}
					if stream {
						w.Header().Set("Content-Type", "text/event-stream")
						if n == 1 {
							fmt.Fprint(w, `data: {"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"id1","type":"function","function":{"name":"lookup","arguments":"{"}}]}}]}

`)
							msg = `{"tool_calls":[{"index":0,"function":{"arguments":"\"q\":\"abc\"}"}}]}`
						}
						fmt.Fprintf(w, "data: {\"choices\":[{\"index\":0,\"delta\":%s,\"finish_reason\":%q}]}\n\ndata: {\"choices\":[],\"usage\":{\"prompt_tokens\":3,\"completion_tokens\":2,\"total_tokens\":5}}\n\ndata: [DONE]\n\n", msg, finish)
					} else {
						w.Header().Set("Content-Type", "application/json")
						fmt.Fprintf(w, `{"choices":[{"index":0,"message":%s,"finish_reason":%q}],"usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5}}`, msg, finish)
					}
				}))
				defer srv.Close()
				cm := NewChatModel(newOpenAIForTest(srv.URL+"/v1"), new("gpt-6-luna"), &APIConfig{ApiKey: new("test")})
				session := &lunaSession{}
				cm.ToolConfig = &ToolConfig{Tools: `[{"type":"function","function":{"name":"lookup"}}]`, ToolCallSession: session, MaxRounds: limit}
				run := func(cfg *ChatConfig) (string, int, error) {
					h := []Message{{Role: "user", Content: "question"}}
					if !stream {
						return cm.ChatWithTools(t.Context(), "", h, cfg)
					}
					var answer string
					tokens, err := cm.ChatStreamlyWithTools(t.Context(), "", h, cfg, func(s, _ *string) error {
						if s != nil && *s != "[DONE]" {
							answer += *s
						}
						return nil
					})
					return answer, tokens, err
				}
				for _, cfg := range []*ChatConfig{{}, {Thinking: new(true)}, {Thinking: new(false), Effort: new("high")}, {Thinking: new(true), Effort: new("none")}, {Effort: new("unknown")}} {
					_, _, err := run(cfg)
					if err == nil || !IsRequestRejected(err) || !strings.Contains(err.Error(), "Disabled") || requests.Load() != 0 || session.calls.Load() != 0 {
						t.Fatalf("expected local rejection: %v, requests=%d", err, requests.Load())
					}
				}
				answer, tokens, err := run(&ChatConfig{Thinking: new(false), MaxTokens: new(120)})
				if err != nil || answer != "done" || tokens != 5*int(wantCalls+1) || requests.Load() != wantCalls+1 || session.calls.Load() != wantCalls {
					t.Fatalf("answer=%q tokens=%d requests=%d calls=%d err=%v", answer, tokens, requests.Load(), session.calls.Load(), err)
				}
			})
		}
	}
}

func TestLunaToolScope(t *testing.T) {
	tools := []map[string]any{{"type": "function", "function": map[string]any{"name": "lookup"}}}
	for _, cfg := range []*ChatConfig{{Effort: new("none")}, {RequireThinkingOff: true}, {Thinking: new(false), ToolChoice: new("none")}} {
		cfg.Tools = tools
		body := buildRequestBody(cfg, "gpt-6-luna", nil, false)
		if err := applyLunaToolReasoning(body, cfg); err != nil || body["reasoning_effort"] != "none" || body["max_completion_tokens"] != nil {
			t.Errorf("explicit off: %v %v", body, err)
		}
	}
	for _, empty := range []any{nil, []any{}, []map[string]any(nil), []any{map[string]any{"type": "custom"}}} {
		cfg := &ChatConfig{Tools: empty, Thinking: new(true), ToolChoice: new("none")}
		body := buildRequestBody(cfg, "gpt-6-luna", []Message{{Role: "tool", Content: "previous"}}, false)
		if err := applyLunaToolReasoning(body, cfg); err != nil || body["reasoning_effort"] != nil {
			t.Errorf("no functions: %v %v", body, err)
		}
	}
	cfg := &ChatConfig{Tools: tools, Thinking: new(false), Effort: new("high")}
	err := applyLunaToolReasoning(buildRequestBody(cfg, "gpt-6-luna", nil, false), cfg)
	if err == nil || !strings.Contains(err.Error(), "conflicting") || flipWorthyFailure(fmt.Errorf("wrapped: %w", err)) {
		t.Fatalf("unexpected member failure classification: %v", err)
	}
}

func TestLunaDriverIsolation(t *testing.T) {
	withSSRFBypass(t)
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		var b map[string]any
		if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
			t.Error(err)
			return
		}
		if b["max_tokens"] != float64(128) || b["max_completion_tokens"] != nil || b["reasoning_effort"] != nil || b["tools"] == nil {
			t.Errorf("unexpected body %v", b)
		}
		path := "/v1/chat/completions"
		if b["model"] == "claude" {
			path = "/v1/messages"
		}
		if r.URL.Path != path {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		http.Error(w, "unavailable", 503)
	}))
	defer srv.Close()
	urls := map[string]string{"default": srv.URL + "/v1"}
	suffix := URLSuffix{Chat: "chat/completions"}
	for _, tc := range []struct {
		name   string
		driver ModelDriver
	}{
		{"gpt-4o", NewOpenAIModel(urls, suffix)},
		{"gpt-6-luna-preview", NewOpenAIModel(urls, suffix)},
		{"gpt-6-luna", NewOpenAIAPICompatibleModel(urls, suffix)},
		{"deepseek-chat", NewDeepSeekModel(urls, suffix)},
		{"qwen-flash", NewAliyunModel(urls, suffix)},
		{"claude", NewAnthropicModel(urls, URLSuffix{Chat: "messages"})},
	} {
		before := requests.Load()
		cfg := &ChatConfig{Thinking: new(false), MaxTokens: new(128), Tools: []map[string]any{{"type": "function", "function": map[string]any{"name": "lookup"}}}}
		_, err := tc.driver.ChatWithMessages(t.Context(), tc.name, []Message{{Role: "user", Content: "hi"}}, &APIConfig{ApiKey: new("test")}, cfg, nil)
		if err == nil || !strings.Contains(err.Error(), "503") || requests.Load() == before {
			t.Errorf("%s: expected HTTP error, got %v", tc.name, err)
		}
	}
}

func TestLunaRejectionStopsFailover(t *testing.T) {
	withSSRFBypass(t)
	var calls, flips atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		http.Error(w, "unexpected fallback", 400)
	}))
	defer srv.Close()
	driver := newOpenAIForTest(srv.URL)
	api := &APIConfig{ApiKey: new("test")}
	primary := NewChatModel(driver, new("gpt-6-luna"), api)
	primary.ModelID = "primary"
	backup := NewChatModel(driver, new("gpt-4o"), api)
	cfg := &ChatConfig{Thinking: new(true), Tools: []map[string]any{{"type": "function", "function": map[string]any{"name": "lookup"}}}}
	chain, err := NewFailoverEinoChatModelWithFlip([]*ChatModel{primary, backup}, nil, cfg, func(context.Context, string, error) { flips.Add(1) })
	if err != nil {
		t.Fatal(err)
	}
	messages := []*schema.Message{schema.UserMessage("hi")}
	_, err = chain.Generate(t.Context(), messages)
	if !errors.Is(err, ErrLunaToolReasoning) {
		t.Fatalf("Generate: %v", err)
	}
	stream, err := chain.Stream(t.Context(), messages)
	if err == nil {
		defer stream.Close()
		_, err = stream.Recv()
	}
	if !errors.Is(err, ErrLunaToolReasoning) || calls.Load() != 0 || flips.Load() != 0 {
		t.Fatalf("Stream: %v, calls=%d flips=%d", err, calls.Load(), flips.Load())
	}
}

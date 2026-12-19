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
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
)

func TestXunFeiCheckConnectionRequiresAPIKey(t *testing.T) {
	driver := NewXunFeiModel(map[string]string{"default": "http://unused"}, URLSuffix{}).
		NewInstance(map[string]string{"default": "http://unused"})
	err := driver.CheckConnection(t.Context(), &APIConfig{})
	if err == nil || !strings.Contains(err.Error(), "api key is required") {
		t.Errorf("CheckConnection with empty key = %v, want 'api key is required'", err)
	}
}

func strPtr(s string) *string { return &s }

func TestXunFeiUnsupportedMethodsReturnNoSuchMethod(t *testing.T) {
	withSSRFBypass(t)
	ctx := t.Context()
	driver := NewXunFeiModel(map[string]string{"default": "http://unused"}, URLSuffix{}).
		NewInstance(map[string]string{"default": "http://unused"})
	modelName := "spark"
	text := "hello"

	checks := []struct {
		name string
		call func() error
	}{
		{"Embed", func() error {
			_, err := driver.Embed(ctx, &modelName, EmbedRequest{Texts: []string{text}}, &APIConfig{}, nil, nil)
			return err
		}},
		{"Rerank", func() error {
			_, err := driver.Rerank(ctx, &modelName, RerankRequest{Query: text, Documents: []string{text}}, &APIConfig{}, nil, nil)
			return err
		}},
		{"TranscribeAudio", func() error {
			_, err := driver.TranscribeAudio(ctx, &modelName, &text, &APIConfig{}, nil, nil)
			return err
		}},
		{"TranscribeAudioWithSender", func() error {
			return driver.TranscribeAudioWithSender(ctx, &modelName, &text, &APIConfig{}, nil, nil, nil)
		}},
		{"AudioSpeech", func() error {
			_, err := driver.AudioSpeech(ctx, &modelName, &text, &APIConfig{}, nil, nil)
			return err
		}},
		{"AudioSpeechWithSender", func() error {
			return driver.AudioSpeechWithSender(ctx, &modelName, &text, &APIConfig{}, nil, nil, nil)
		}},
		{"OCRFile", func() error {
			_, err := driver.OCRFile(ctx, &modelName, nil, &text, &APIConfig{}, nil, nil)
			return err
		}},
		{"ParseFile", func() error {
			_, err := driver.ParseFile(ctx, &modelName, nil, &text, &APIConfig{}, nil, nil)
			return err
		}},
		{"Balance", func() error {
			_, err := driver.Balance(ctx, &APIConfig{})
			return err
		}},
		{"ListTasks", func() error {
			_, err := driver.ListTasks(ctx, &APIConfig{})
			return err
		}},
		{"ShowTask", func() error {
			_, err := driver.ShowTask(ctx, "task-id", &APIConfig{})
			return err
		}},
	}

	for _, check := range checks {
		t.Run(check.name, func(t *testing.T) {
			requireNoSuchMethod(t, check.name, check.call())
		})
	}
}

func newXunFeiForTest(baseURL string) *XunFeiModel {
	return NewXunFeiModel(
		map[string]string{"default": baseURL},
		URLSuffix{Chat: "v1/chat/completions", Models: "v1/models"},
	)
}

func TestXunFeiStreamHappyPath(t *testing.T) {
	withSSRFBypass(t)
	ctx := t.Context()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer sk-plain" {
			t.Errorf("Authorization=%q, want Bearer sk-plain", got)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, strings.Join([]string{
			`data: {"choices":[{"delta":{"reasoning_content":"step "}}]}`,
			`data: {"choices":[{"delta":{"content":"Hello"}}]}`,
			`data: {"choices":[{"delta":{"content":" world"},"finish_reason":"stop"}]}`,
			// XunFei carries usage in the final chunk without requiring
			// stream_options.include_usage.
			`data: {"choices":[],"usage":{"prompt_tokens":3,"completion_tokens":5,"total_tokens":8}}`,
			`data: [DONE]`,
			``,
		}, "\n"))
	}))
	defer srv.Close()

	apiKey := "sk-plain"
	var content, reasoning []string
	config := &ChatConfig{}
	err := newXunFeiForTest(srv.URL).ChatStreamlyWithSender(
		ctx,
		"Spark-Lite",
		[]Message{{Role: "user", Content: "hi"}},
		&APIConfig{ApiKey: &apiKey},
		config,
		nil,
		func(answer, reason *string) error {
			if answer != nil {
				content = append(content, *answer)
			}
			if reason != nil {
				reasoning = append(reasoning, *reason)
			}
			return nil
		},
	)
	if err != nil {
		t.Fatalf("ChatStreamlyWithSender: %v", err)
	}
	if strings.Join(reasoning, "") != "step " {
		t.Errorf("reasoning=%q", strings.Join(reasoning, ""))
	}
	if got := strings.Join(content, ""); got != "Hello world[DONE]" {
		t.Errorf("content=%q, want Hello world[DONE]", got)
	}
	if config.UsageResult == nil || config.UsageResult.TotalTokens != 8 {
		t.Errorf("UsageResult=%#v, want total tokens 8", config.UsageResult)
	}
}

func TestXunFeiX26Catalog(t *testing.T) {
	provider, err := decodeProviderConfig(readProviderConfig(t, "xunfei.json"))
	if err != nil {
		t.Fatal(err)
	}
	driver, err := NewModelFactory().CreateModelDriver(provider.Name, provider.URL, provider.URLSuffix)
	if err != nil {
		t.Fatal(err)
	}
	xunfei, ok := driver.(*XunFeiModel)
	if !ok {
		t.Fatalf("catalog resolves to %T, want XunFeiModel", driver)
	}
	endpoint, err := xunfei.baseModel.EndpointURL(&APIConfig{}, provider.URLSuffix.Chat)
	if err != nil || endpoint != "https://maas-api.cn-huabei-1.xf-yun.com/v2/chat/completions" {
		t.Fatalf("endpoint=%q, err=%v", endpoint, err)
	}
	for _, name := range []string{"spark-x2.6", "spark-x2.6-4b", "spark-x2.5-1.7b"} {
		t.Run(name, func(t *testing.T) {
			var found *Model
			for _, model := range provider.Models {
				if model.Name == name {
					if found != nil {
						t.Fatalf("duplicate model %s", name)
					}
					found = model
				}
			}
			if found == nil {
				t.Fatalf("missing model %s", name)
			}
			contextLength, maxOutput := 1024000, 262144
			if name == "spark-x2.5-1.7b" {
				contextLength, maxOutput = 128000, 8192
			}
			if found.ContextLength == nil || *found.ContextLength != contextLength || found.MaxOutput == nil || *found.MaxOutput != maxOutput {
				t.Fatalf("unexpected model limits: %+v", found)
			}
			if !reflect.DeepEqual(found.ModelTypes, []string{"chat"}) || found.Tools == nil || !found.Tools.Support || found.Thinking == nil || !found.Thinking.DefaultValue || !found.Thinking.ClearThinking {
				t.Fatalf("unexpected capabilities: %+v", found)
			}
		})
	}
}

func TestXunFeiChatRequests(t *testing.T) {
	withSSRFBypass(t)
	arguments := `{"text":"中文 \"引号\"\\路径\n下一行"}`
	tools := []map[string]any{{"type": "function", "function": map[string]any{
		"name": "echo", "parameters": map[string]any{"type": "object", "additionalProperties": true},
	}}}
	toolCalls := []map[string]any{{"id": "call_1", "type": "function", "function": map[string]any{"name": "echo", "arguments": arguments}}}
	messages := []Message{
		{Role: "user", Content: "  中文 \"引号\"\\路径\n下一行  "},
		{Role: "assistant", Content: nil, ToolCalls: toolCalls},
		{Role: "tool", ToolCallID: "call_1", Content: "结果\n  保留空白  "},
	}
	for _, model := range []string{"spark-x2.6", "spark-x2.6-4b", "spark-x2.5-1.7b", "custom-spark-model"} {
		for _, stream := range []bool{false, true} {
			for _, tc := range []struct {
				name      string
				max       *int
				thinking  *bool
				nilConfig bool
			}{
				{name: "nil-config", nilConfig: true},
				{name: "unset-limit-and-thinking"},
				{name: "minimum-enabled", max: new(1), thinking: new(true)},
				{name: "below-limit-disabled", max: new(262143), thinking: new(false)},
				{name: "full-output-limit", max: new(262144)},
			} {
				t.Run(fmt.Sprintf("%s/stream=%t/%s", model, stream, tc.name), func(t *testing.T) {
					var cfg *ChatConfig
					if !tc.nilConfig {
						cfg = &ChatConfig{MaxTokens: tc.max, Thinking: tc.thinking, Temperature: new(0.2), TopP: new(0.4), Tools: tools, ToolChoiceValue: map[string]any{"type": "function", "function": map[string]any{"name": "echo"}}}
					}
					var requests atomic.Int32
					srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						requests.Add(1)
						if r.Method != http.MethodPost || r.URL.Path != "/v2/chat/completions" || r.Header.Get("Authorization") != "Bearer test-key" {
							t.Error("incorrect method, endpoint or test credential")
						}
						var got map[string]any
						if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
							t.Error(err)
							http.Error(w, "invalid request", http.StatusBadRequest)
							return
						}
						want := map[string]any{"model": model, "messages": messages, "stream": stream}
						if cfg != nil {
							want["tools"], want["tool_choice"] = tools, cfg.ToolChoiceValue
							limitKey := "max_completion_tokens"
							if model != "spark-x2.6" && model != "spark-x2.6-4b" {
								want["temperature"], want["top_p"] = 0.2, 0.4
								limitKey = "max_tokens"
							}
							if tc.max != nil {
								want[limitKey] = *tc.max
							}
							if tc.thinking != nil {
								value := "disabled"
								if *tc.thinking {
									value = "enabled"
								}
								want["thinking"] = map[string]any{"type": value}
							}
						}
						wantJSON, _ := json.Marshal(want)
						var normalizedWant map[string]any
						if err := json.Unmarshal(wantJSON, &normalizedWant); err != nil {
							t.Error(err)
						}
						if !reflect.DeepEqual(got, normalizedWant) {
							t.Errorf("request=%v, want %s", got, wantJSON)
						}
						if stream {
							w.Header().Set("Content-Type", "text/event-stream")
							for i, fragment := range []string{arguments[:1], arguments[1:]} {
								call := map[string]any{"index": 0, "function": map[string]any{"arguments": fragment}}
								delta := map[string]any{"tool_calls": []any{call}}
								if i == 0 {
									call["id"], call["type"] = "call_1", "function"
									call["function"].(map[string]any)["name"] = "echo"
									delta["content"], delta["reasoning_content"] = "答案", "思考"
								}
								frame, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"delta": delta}}})
								_, _ = fmt.Fprintf(w, "data: %s\n\n", frame)
							}
							_, _ = io.WriteString(w, "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":3,\"completion_tokens\":5,\"total_tokens\":8}}\n\ndata: [DONE]\n\n")
						} else {
							_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": "答案", "reasoning_content": "思考", "tool_calls": toolCalls}}}, "usage": map[string]any{"prompt_tokens": 3, "completion_tokens": 5, "total_tokens": 8}})
						}
					}))
					defer srv.Close()
					driver := NewXunFeiModel(map[string]string{"default": "https://unused.invalid"}, URLSuffix{Chat: "v2/chat/completions"})
					api := &APIConfig{ApiKey: new("test-key"), BaseURL: &srv.URL}
					if stream {
						var answer, reasoning string
						err := driver.ChatStreamlyWithSender(t.Context(), model, messages, api, cfg, nil, func(a, r *string) error {
							if a != nil {
								answer += *a
							}
							if r != nil {
								reasoning += *r
							}
							return nil
						})
						if err != nil || answer != "答案[DONE]" || reasoning != "思考" {
							t.Fatalf("answer=%q reasoning=%q err=%v", answer, reasoning, err)
						}
						if cfg != nil {
							if cfg.ToolCallsResult == nil || len(*cfg.ToolCallsResult) != 1 {
								t.Fatalf("missing streamed tool call: %+v", cfg.ToolCallsResult)
							}
							call := (*cfg.ToolCallsResult)[0]
							if call["id"] != "call_1" || !reflect.DeepEqual(call["function"], toolCalls[0]["function"]) {
								t.Errorf("tool arguments were not reconstructed: %+v", call)
							}
						}
					} else {
						response, err := driver.ChatWithMessages(t.Context(), model, messages, api, cfg, nil)
						if err != nil {
							t.Fatal(err)
						}
						if response.Answer == nil || *response.Answer != "答案" || response.ReasonContent == nil || *response.ReasonContent != "思考" || !reflect.DeepEqual(response.ToolCalls, toolCalls) || response.Usage == nil || response.Usage.TotalTokens != 8 {
							t.Fatalf("unexpected response: %+v", response)
						}
					}
					if requests.Load() != 1 {
						t.Errorf("requests=%d, want 1", requests.Load())
					}
					if cfg != nil && (*cfg.Temperature != 0.2 || *cfg.TopP != 0.4 || cfg.MaxTokens != tc.max || cfg.Thinking != tc.thinking || cfg.UsageResult == nil || cfg.UsageResult.TotalTokens != 8) {
						t.Errorf("input settings changed or usage lost: %+v", cfg)
					}
				})
			}
		}
	}
}

func TestXunFeiX26Errors(t *testing.T) {
	withSSRFBypass(t)
	for _, tc := range []struct {
		name   string
		stream bool
		status int
		body   string
		want   string
	}{
		{"unauthorized", false, 401, `{"error":{"message":"invalid key"}}`, "401"},
		{"rate-limit", true, 429, `{"error":{"message":"rate limit"}}`, "429"},
		{"server-error", true, 500, `{"error":{"message":"unavailable"}}`, "500"},
		{"invalid-json", false, 200, `{"choices":`, "failed to parse response"},
		{"upstream-error", false, 200, `{"error":{"message":"blocked"}}`, "upstream error"},
		{"stream-error", true, 200, "data: {\"error\":{\"message\":\"blocked\"}}\n\n", "upstream stream error"},
		{"missing-terminal", true, 200, "data: {\"choices\":[{\"delta\":{\"content\":\"partial\"}}]}\n\n", "stream ended before"},
		{"broken-frame", true, 200, "data: {\"choices\":\n\n", "failed to scan response"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer srv.Close()
			driver := NewXunFeiModel(map[string]string{"default": srv.URL}, URLSuffix{Chat: "v2/chat/completions"})
			api := &APIConfig{ApiKey: new("test-key")}
			messages := []Message{{Role: "user", Content: "hi"}}
			var err error
			if tc.stream {
				err = driver.ChatStreamlyWithSender(t.Context(), "spark-x2.6-4b", messages, api, &ChatConfig{}, nil, func(answer, _ *string) error {
					if answer != nil && *answer == "[DONE]" {
						t.Error("failed stream emitted success marker")
					}
					return nil
				})
			} else {
				_, err = driver.ChatWithMessages(t.Context(), "spark-x2.6", messages, api, &ChatConfig{}, nil)
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err=%v, want %q", err, tc.want)
			}
		})
	}
}

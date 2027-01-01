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
	"ragflow/internal/common"
	"strings"
	"testing"
	"time"
)

func newAnthropicServer(t *testing.T, expectedPath string, handler func(t *testing.T, body map[string]interface{}, w http.ResponseWriter)) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != expectedPath {
			t.Errorf("expected path=%s, got %s", expectedPath, r.URL.Path)
			return
		}
		if got := r.Header.Get("x-api-key"); got != "test-key" {
			t.Errorf("expected x-api-key=test-key, got %q", got)
			return
		}
		if got := r.Header.Get("anthropic-version"); got != anthropicVersion {
			t.Errorf("expected anthropic-version=%s, got %q", anthropicVersion, got)
			return
		}
		if got := r.Header.Get("Content-Type"); !strings.HasPrefix(got, "application/json") {
			t.Errorf("expected Content-Type to start with application/json, got %q", got)
			return
		}
		if r.Method == http.MethodPost {
			raw, err := io.ReadAll(r.Body)
			if err != nil {
				t.Errorf("read body: %v", err)
				return
			}
			var body map[string]interface{}
			if err := json.Unmarshal(raw, &body); err != nil {
				t.Errorf("unmarshal: %v\nraw=%s", err, string(raw))
				return
			}
			handler(t, body, w)
			return
		}
		handler(t, nil, w)
	}))
}

func newAnthropicForTest(baseURL string) *AnthropicModel {
	return NewAnthropicModel(
		map[string]string{"default": baseURL},
		URLSuffix{Chat: "v1/messages", Models: "v1/models"},
	)
}

func TestAnthropicName(t *testing.T) {
	if got := newAnthropicForTest("http://unused").Name(); got != "anthropic" {
		t.Errorf("Name()=%q, want anthropic", got)
	}
}

func TestAnthropicToolOptionalFields(t *testing.T) {
	for _, tc := range []struct {
		name     string
		function map[string]any
		want     string
		wantErr  bool
	}{
		{"omitted parameters and description", map[string]any{"name": "clock"}, `{"input_schema":{"properties":{},"type":"object"},"name":"clock"}`, false},
		{"string description", map[string]any{"name": "clock", "parameters": map[string]any{"type": "object"}, "description": "Read clock"}, `{"description":"Read clock","input_schema":{"type":"object"},"name":"clock"}`, false},
		{"non-string description", map[string]any{"name": "clock", "parameters": map[string]any{"type": "object"}, "description": 42}, `{"input_schema":{"type":"object"},"name":"clock"}`, false},
		{"null description", map[string]any{"name": "clock", "parameters": map[string]any{"type": "object"}, "description": nil}, `{"input_schema":{"type":"object"},"name":"clock"}`, false},
		{"null parameters", map[string]any{"name": "clock", "parameters": nil}, "", true},
		{"typed nil map parameters", map[string]any{"name": "clock", "parameters": (map[string]any)(nil)}, "", true},
		{"non-object parameters", map[string]any{"name": "clock", "parameters": "invalid"}, "", true},
		{"struct parameters", map[string]any{"name": "clock", "parameters": struct {
			Type string `json:"type"`
		}{Type: "object"}}, `{"input_schema":{"type":"object"},"name":"clock"}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := make(map[string]any)
			err := applyAnthropicChatConfig(body, "claude-sonnet-4-5-20250929", &ChatConfig{Tools: []any{map[string]any{"type": "function", "function": tc.function}}}, 0)
			if tc.wantErr {
				if err == nil {
					t.Fatal("expected invalid parameters to be rejected")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			tools, ok := body["tools"].([]map[string]any)
			if !ok || len(tools) != 1 {
				t.Fatalf("tools = %#v, want one tool", body["tools"])
			}
			got, err := json.Marshal(tools[0])
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != tc.want {
				t.Errorf("tool = %s, want %s", got, tc.want)
			}
		})
	}
}

func TestAnthropicChatHappyPath(t *testing.T) {
	withSSRFBypass(t)
	withAnthropicCatalog(t)
	srv := newAnthropicServer(t, "/v1/messages", func(t *testing.T, body map[string]interface{}, w http.ResponseWriter) {
		if body["model"] != "claude-sonnet-4-5-20250929" {
			t.Errorf("model=%v", body["model"])
		}
		if body["max_tokens"] != float64(anthropicNonStreamingMaxTokens) {
			t.Errorf("max_tokens=%v want %d", body["max_tokens"], anthropicNonStreamingMaxTokens)
		}
		msgs, ok := body["messages"].([]interface{})
		if !ok || len(msgs) != 1 {
			t.Errorf("messages=%v, want one message", body["messages"])
			return
		}
		msg, ok := msgs[0].(map[string]interface{})
		if !ok || msg["role"] != "user" || msg["content"] != "ping" {
			t.Errorf("message=%v, want user ping", msgs[0])
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"content": []map[string]interface{}{
				{"type": "thinking", "thinking": "reasoning"},
				{"type": "text", "text": "pong"},
			},
		})
	})
	defer srv.Close()
	ctx := t.Context()

	apiKey := "test-key"
	resp, err := newAnthropicForTest(srv.URL).ChatWithMessages(
		ctx,
		"claude-sonnet-4-5-20250929",
		[]Message{{Role: "user", Content: "ping"}},
		&APIConfig{ApiKey: &apiKey},
		&ChatConfig{},
		&common.ModelUsage{},
	)
	if err != nil {
		t.Fatalf("ChatWithMessages: %v", err)
	}
	if resp.Answer == nil || *resp.Answer != "pong" {
		t.Errorf("answer=%v, want pong", resp.Answer)
	}
	if resp.ReasonContent == nil || *resp.ReasonContent != "reasoning" {
		t.Errorf("reason=%v, want reasoning", resp.ReasonContent)
	}
}

func TestAnthropicChatPromptCacheUsage(t *testing.T) {
	withSSRFBypass(t)
	srv := newAnthropicServer(t, "/v1/messages", func(t *testing.T, body map[string]interface{}, w http.ResponseWriter) {
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"id":   "msg_cache_test",
			"type": "message",
			"content": []map[string]interface{}{
				{"type": "text", "text": "cached response"},
			},
			"usage": map[string]interface{}{
				"input_tokens":                200,
				"cache_creation_input_tokens": 50,
				"cache_read_input_tokens":     4800,
				"output_tokens":               150,
			},
		})
	})
	defer srv.Close()
	ctx := t.Context()

	apiKey := "test-key"
	modelUsage := &common.ModelUsage{}
	resp, err := newAnthropicForTest(srv.URL).ChatWithMessages(
		ctx,
		"claude-sonnet-4-5-20250929",
		[]Message{{Role: "user", Content: "ping"}},
		&APIConfig{ApiKey: &apiKey},
		&ChatConfig{},
		modelUsage,
	)
	if err != nil {
		t.Fatalf("ChatWithMessages: %v", err)
	}
	if resp.Usage == nil {
		t.Fatal("expected non-nil resp.Usage")
	}
	// Anthropic prompt tokens must sum input_tokens, cache_creation_input_tokens, and cache_read_input_tokens.
	// 200 + 50 + 4800 = 5050
	if resp.Usage.PromptTokens != 5050 {
		t.Errorf("resp.Usage.PromptTokens=%d, want 5050", resp.Usage.PromptTokens)
	}
	if resp.Usage.CompletionTokens != 150 {
		t.Errorf("resp.Usage.CompletionTokens=%d, want 150", resp.Usage.CompletionTokens)
	}
	if resp.Usage.TotalTokens != 5200 {
		t.Errorf("resp.Usage.TotalTokens=%d, want 5200", resp.Usage.TotalTokens)
	}
	if modelUsage.InputTokens != 5050 {
		t.Errorf("modelUsage.InputTokens=%d, want 5050", modelUsage.InputTokens)
	}
	if modelUsage.OutputTokens != 150 {
		t.Errorf("modelUsage.OutputTokens=%d, want 150", modelUsage.OutputTokens)
	}
	if modelUsage.TotalTokens != 5200 {
		t.Errorf("modelUsage.TotalTokens=%d, want 5200", modelUsage.TotalTokens)
	}
}

func TestAnthropicChatInvalidContentPreservesUsage(t *testing.T) {
	withSSRFBypass(t)
	srv := newAnthropicServer(t, "/v1/messages", func(t *testing.T, body map[string]interface{}, w http.ResponseWriter) {
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"id":      "msg_invalid_content",
			"type":    "message",
			"content": []map[string]interface{}{},
			"usage": map[string]interface{}{
				"input_tokens":                120,
				"cache_creation_input_tokens": 10,
				"cache_read_input_tokens":     30,
				"output_tokens":               40,
			},
		})
	})
	defer srv.Close()
	ctx := t.Context()

	apiKey := "test-key"
	modelUsage := &common.ModelUsage{}
	resp, err := newAnthropicForTest(srv.URL).ChatWithMessages(
		ctx,
		"claude-sonnet-4-5-20250929",
		[]Message{{Role: "user", Content: "ping"}},
		&APIConfig{ApiKey: &apiKey},
		&ChatConfig{},
		modelUsage,
	)
	if err == nil {
		t.Fatal("expected error due to empty content")
	}
	if resp != nil {
		t.Fatalf("expected nil resp, got %+v", resp)
	}
	// Usage must still be recorded: 120 + 10 + 30 = 160
	if modelUsage.InputTokens != 160 {
		t.Errorf("modelUsage.InputTokens=%d, want 160", modelUsage.InputTokens)
	}
	if modelUsage.OutputTokens != 40 {
		t.Errorf("modelUsage.OutputTokens=%d, want 40", modelUsage.OutputTokens)
	}
	if modelUsage.TotalTokens != 200 {
		t.Errorf("modelUsage.TotalTokens=%d, want 200", modelUsage.TotalTokens)
	}
	if modelUsage.RequestID != "msg_invalid_content" {
		t.Errorf("modelUsage.RequestID=%q, want msg_invalid_content", modelUsage.RequestID)
	}
	if modelUsage.ErrorMessage == "" {
		t.Errorf("expected ErrorMessage to be populated for invalid content response")
	}
}

func TestAnthropicChatInvalidToolUsePreservesUsage(t *testing.T) {
	withSSRFBypass(t)
	srv := newAnthropicServer(t, "/v1/messages", func(t *testing.T, body map[string]interface{}, w http.ResponseWriter) {
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"id":   "msg_invalid_tool",
			"type": "message",
			"content": []map[string]interface{}{
				{"type": "tool_use", "id": "t1"}, // missing name and input
			},
			"usage": map[string]interface{}{
				"input_tokens":  80,
				"output_tokens": 20,
			},
		})
	})
	defer srv.Close()
	ctx := t.Context()

	apiKey := "test-key"
	modelUsage := &common.ModelUsage{}
	resp, err := newAnthropicForTest(srv.URL).ChatWithMessages(
		ctx,
		"claude-sonnet-4-5-20250929",
		[]Message{{Role: "user", Content: "ping"}},
		&APIConfig{ApiKey: &apiKey},
		&ChatConfig{},
		modelUsage,
	)
	if err == nil {
		t.Fatal("expected error due to invalid tool use")
	}
	if resp != nil {
		t.Fatalf("expected nil resp, got %+v", resp)
	}
	if modelUsage.InputTokens != 80 || modelUsage.OutputTokens != 20 || modelUsage.TotalTokens != 100 {
		t.Errorf("modelUsage tokens mismatch: %+v", modelUsage)
	}
	if modelUsage.ErrorMessage == "" {
		t.Errorf("expected ErrorMessage to be populated for invalid tool use response")
	}
}

func TestAnthropicChatMalformedToolUseInputPreservesUsage(t *testing.T) {
	withSSRFBypass(t)
	rawBody := []byte(`{
		"id": "msg_malformed_tool_input",
		"type": "message",
		"content": [
			{"type": "tool_use", "id": "t1", "name": "lookup", "input": "bad"}
		],
		"usage": {
			"input_tokens": 100,
			"cache_creation_input_tokens": 25,
			"cache_read_input_tokens": 375,
			"output_tokens": 30
		}
	}`)

	parts, err := parseAnthropicChatResponse(rawBody, nil)
	if err == nil {
		t.Fatal("expected parseAnthropicChatResponse error for malformed tool_use.input")
	}
	if parts.RequestID != "msg_malformed_tool_input" {
		t.Errorf("parts.RequestID=%q, want msg_malformed_tool_input", parts.RequestID)
	}
	if parts.Usage == nil {
		t.Fatal("expected non-nil parts.Usage")
	}
	if parts.Usage.PromptTokens != 500 || parts.Usage.CompletionTokens != 30 || parts.Usage.TotalTokens != 530 {
		t.Errorf("parts.Usage=%+v, want PromptTokens=500 CompletionTokens=30 TotalTokens=530", parts.Usage)
	}

	srv := newAnthropicServer(t, "/v1/messages", func(t *testing.T, body map[string]interface{}, w http.ResponseWriter) {
		_, _ = w.Write(rawBody)
	})
	defer srv.Close()
	ctx := t.Context()

	apiKey := "test-key"
	modelUsage := &common.ModelUsage{}
	resp, err := newAnthropicForTest(srv.URL).ChatWithMessages(
		ctx,
		"claude-sonnet-4-5-20250929",
		[]Message{{Role: "user", Content: "ping"}},
		&APIConfig{ApiKey: &apiKey},
		&ChatConfig{},
		modelUsage,
	)
	if err == nil {
		t.Fatal("expected error due to malformed tool_use input")
	}
	if resp != nil {
		t.Fatalf("expected nil resp, got %+v", resp)
	}
	// 100 + 25 + 375 = 500 prompt tokens, 30 completion tokens, 530 total
	if modelUsage.InputTokens != 500 || modelUsage.OutputTokens != 30 || modelUsage.TotalTokens != 530 {
		t.Errorf("modelUsage tokens mismatch: %+v", modelUsage)
	}
	if modelUsage.RequestID != "msg_malformed_tool_input" {
		t.Errorf("modelUsage.RequestID=%q, want msg_malformed_tool_input", modelUsage.RequestID)
	}
	if modelUsage.ErrorMessage == "" {
		t.Errorf("expected ErrorMessage to be populated for malformed tool_use input response")
	}
}

func TestAnthropicChatMapsSystemConfigAndImages(t *testing.T) {
	withSSRFBypass(t)
	srv := newAnthropicServer(t, "/v1/messages", func(t *testing.T, body map[string]interface{}, w http.ResponseWriter) {
		if body["system"] != "be concise" {
			t.Errorf("system=%v, want be concise", body["system"])
		}
		if body["max_tokens"] != float64(64) {
			t.Errorf("max_tokens=%v want 64", body["max_tokens"])
		}
		if body["temperature"] != 0.25 {
			t.Errorf("temperature=%v want 0.25", body["temperature"])
		}
		if body["top_p"] != 0.8 {
			t.Errorf("top_p=%v want 0.8", body["top_p"])
		}
		stop, ok := body["stop_sequences"].([]interface{})
		if !ok || len(stop) != 1 || stop[0] != "END" {
			t.Errorf("stop_sequences=%v want [END]", body["stop_sequences"])
		}
		msgs, ok := body["messages"].([]interface{})
		if !ok || len(msgs) == 0 {
			t.Errorf("messages=%v, want non-empty array", body["messages"])
			return
		}
		first, ok := msgs[0].(map[string]interface{})
		if !ok {
			t.Errorf("first message=%v, want object", msgs[0])
			return
		}
		content, ok := first["content"].([]interface{})
		if !ok || len(content) < 2 {
			t.Errorf("content=%v, want at least 2 blocks", first["content"])
			return
		}
		image, ok := content[1].(map[string]interface{})
		if !ok {
			t.Errorf("image block=%v, want object", content[1])
			return
		}
		source, ok := image["source"].(map[string]interface{})
		if !ok {
			t.Errorf("image source=%v, want object", image["source"])
			return
		}
		if image["type"] != "image" || source["type"] != "url" || source["url"] != "https://example.com/cat.png" {
			t.Errorf("image block=%v", image)
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"content": []map[string]interface{}{{"type": "text", "text": "ok"}},
		})
	})
	defer srv.Close()
	ctx := t.Context()

	apiKey := "test-key"
	maxTokens := 64
	temperature := 0.25
	topP := 0.8
	stop := []string{"END"}
	_, err := newAnthropicForTest(srv.URL).ChatWithMessages(
		ctx,
		"claude-sonnet-4-20250514", // Claude 4.0 still accepts temperature and top_p together.
		[]Message{
			{Role: "system", Content: "be concise"},
			{Role: "user", Content: []interface{}{
				map[string]interface{}{"type": "text", "text": "what is this?"},
				map[string]interface{}{"type": "image_url", "image_url": map[string]interface{}{"url": "https://example.com/cat.png"}},
			}},
		},
		&APIConfig{ApiKey: &apiKey},
		&ChatConfig{MaxTokens: &maxTokens, Temperature: &temperature, TopP: &topP, Stop: &stop},
		&common.ModelUsage{},
	)
	if err != nil {
		t.Fatalf("ChatWithMessages: %v", err)
	}
}

func TestAnthropicChatMapsDataImageURL(t *testing.T) {
	withSSRFBypass(t)
	srv := newAnthropicServer(t, "/v1/messages", func(t *testing.T, body map[string]interface{}, w http.ResponseWriter) {
		msgs, ok := body["messages"].([]interface{})
		if !ok || len(msgs) == 0 {
			t.Errorf("messages=%v, want non-empty array", body["messages"])
			return
		}
		first, ok := msgs[0].(map[string]interface{})
		if !ok {
			t.Errorf("first message=%v, want object", msgs[0])
			return
		}
		content, ok := first["content"].([]interface{})
		if !ok || len(content) == 0 {
			t.Errorf("content=%v, want non-empty array", first["content"])
			return
		}
		image, ok := content[0].(map[string]interface{})
		if !ok {
			t.Errorf("image block=%v, want object", content[0])
			return
		}
		source, ok := image["source"].(map[string]interface{})
		if !ok {
			t.Errorf("source=%v, want object", image["source"])
			return
		}
		if source["type"] != "base64" || source["media_type"] != "image/png" || source["data"] != "aGVsbG8=" {
			t.Errorf("source=%v", source)
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"content": []map[string]interface{}{{"type": "text", "text": "ok"}},
		})
	})
	defer srv.Close()
	ctx := t.Context()

	apiKey := "test-key"
	_, err := newAnthropicForTest(srv.URL).ChatWithMessages(
		ctx,
		"claude-sonnet-4-5-20250929",
		[]Message{{Role: "user", Content: []interface{}{
			map[string]interface{}{"type": "image_url", "image_url": map[string]interface{}{"url": "data:image/png;base64,aGVsbG8="}},
		}}},
		&APIConfig{ApiKey: &apiKey},
		&ChatConfig{},
		&common.ModelUsage{},
	)
	if err != nil {
		t.Fatalf("ChatWithMessages: %v", err)
	}
}

func TestAnthropicChatValidationErrors(t *testing.T) {
	withSSRFBypass(t)
	ctx := t.Context()
	m := newAnthropicForTest("http://unused")
	apiKey := "test-key"
	if _, err := m.ChatWithMessages(ctx, "claude", []Message{{Role: "user", Content: "x"}}, nil, nil, nil); err == nil || !strings.Contains(err.Error(), "api key is required") {
		t.Errorf("nil api config: got %v", err)
	}
	if _, err := m.ChatWithMessages(ctx, "claude", nil, &APIConfig{ApiKey: &apiKey}, nil, nil); err == nil || !strings.Contains(err.Error(), "messages is empty") {
		t.Errorf("empty messages: got %v", err)
	}
	if _, err := m.ChatWithMessages(ctx, "claude", []Message{{Role: "developer", Content: "x"}}, &APIConfig{ApiKey: &apiKey}, nil, nil); err == nil || !strings.Contains(err.Error(), "unsupported message role") {
		t.Errorf("bad role: got %v", err)
	}
	if _, err := m.ChatWithMessages(ctx, "claude", []Message{{Role: "user", Content: []interface{}{map[string]interface{}{"type": "video_url"}}}}, &APIConfig{ApiKey: &apiKey}, nil, nil); err == nil || !strings.Contains(err.Error(), "unsupported content block type") {
		t.Errorf("bad block: got %v", err)
	}
	if _, err := m.ChatWithMessages(ctx, "claude", []Message{{Role: "user", Content: []interface{}{map[string]interface{}{"type": "text", "text": 42}}}}, &APIConfig{ApiKey: &apiKey}, nil, nil); err == nil || !strings.Contains(err.Error(), "invalid text field") {
		t.Errorf("bad text block: got %v", err)
	}
	if _, err := m.ChatWithMessages(ctx, "claude", []Message{{Role: "user", Content: []interface{}{map[string]interface{}{"type": "image"}}}}, &APIConfig{ApiKey: &apiKey}, nil, nil); err == nil || !strings.Contains(err.Error(), "image block missing source") {
		t.Errorf("bad image block: got %v", err)
	}
}

func TestAnthropicChatRejectsHTTPError(t *testing.T) {
	withSSRFBypass(t)
	ctx := t.Context()
	srv := newAnthropicServer(t, "/v1/messages", func(t *testing.T, _ map[string]interface{}, w http.ResponseWriter) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"message":"bad key"}}`))
	})
	defer srv.Close()

	apiKey := "test-key"
	_, err := newAnthropicForTest(srv.URL).ChatWithMessages(ctx, "claude", []Message{{Role: "user", Content: "x"}}, &APIConfig{ApiKey: &apiKey}, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "401") || !strings.Contains(err.Error(), "bad key") {
		t.Errorf("expected provider error, got %v", err)
	}
}

func TestAnthropicChatRejectsMalformedResponse(t *testing.T) {
	withSSRFBypass(t)
	ctx := t.Context()
	srv := newAnthropicServer(t, "/v1/messages", func(t *testing.T, _ map[string]interface{}, w http.ResponseWriter) {
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"content": []map[string]interface{}{{"type": "tool_use"}}})
	})
	defer srv.Close()

	apiKey := "test-key"
	_, err := newAnthropicForTest(srv.URL).ChatWithMessages(ctx, "claude", []Message{{Role: "user", Content: "x"}}, &APIConfig{ApiKey: &apiKey}, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "invalid tool_use") {
		t.Errorf("expected invalid tool_use error, got %v", err)
	}
}

func TestAnthropicChatStreamlyWithSenderHappyPath(t *testing.T) {
	withSSRFBypass(t)
	srv := newAnthropicServer(t, "/v1/messages", func(t *testing.T, body map[string]interface{}, w http.ResponseWriter) {
		if body["stream"] != true {
			t.Errorf("stream=%v, want true", body["stream"])
		}
		w.Header().Set("Content-Type", "text/event-stream")
		events := []string{
			`{"type":"message_start","message":{"id":"msg_1","usage":{"input_tokens":5,"output_tokens":0}}}`,
			`{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"pondering"}}`,
			`{"type":"content_block_stop","index":0}`,
			`{"type":"content_block_start","index":1,"content_block":{"type":"text","text":""}}`,
			`{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"pong"}}`,
			`{"type":"content_block_stop","index":1}`,
			`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":2}}`,
			`{"type":"message_stop"}`,
		}
		for _, event := range events {
			_, _ = w.Write([]byte("data: " + event + "\n\n"))
		}
	})
	defer srv.Close()
	ctx := t.Context()

	apiKey := "test-key"
	var answer, reasoning strings.Builder
	sawDone := false
	modelUsage := &common.ModelUsage{}
	err := newAnthropicForTest(srv.URL).ChatStreamlyWithSender(
		ctx,
		"claude-sonnet-4-5-20250929",
		[]Message{{Role: "user", Content: "ping"}},
		&APIConfig{ApiKey: &apiKey},
		&ChatConfig{},
		modelUsage,
		func(text, reason *string) error {
			if text != nil {
				if *text == "[DONE]" {
					sawDone = true
				} else {
					answer.WriteString(*text)
				}
			}
			if reason != nil {
				reasoning.WriteString(*reason)
			}
			return nil
		},
	)
	if err != nil {
		t.Fatalf("ChatStreamlyWithSender: %v", err)
	}
	if answer.String() != "pong" {
		t.Errorf("answer=%q, want pong", answer.String())
	}
	if reasoning.String() != "pondering" {
		t.Errorf("reasoning=%q, want pondering", reasoning.String())
	}
	if !sawDone {
		t.Error("expected terminal [DONE] sender call")
	}
	if modelUsage.InputTokens != 5 {
		t.Errorf("InputTokens=%d, want 5", modelUsage.InputTokens)
	}
	if modelUsage.OutputTokens != 2 {
		t.Errorf("OutputTokens=%d, want 2", modelUsage.OutputTokens)
	}
	if modelUsage.TotalTokens != 7 {
		t.Errorf("TotalTokens=%d, want 7", modelUsage.TotalTokens)
	}
}

func TestAnthropicChatStreamlyWithSenderPromptCacheUsage(t *testing.T) {
	withSSRFBypass(t)
	srv := newAnthropicServer(t, "/v1/messages", func(t *testing.T, body map[string]interface{}, w http.ResponseWriter) {
		if body["stream"] != true {
			t.Errorf("stream=%v, want true", body["stream"])
		}
		w.Header().Set("Content-Type", "text/event-stream")
		events := []string{
			`{"type":"message_start","message":{"id":"msg_1","usage":{"input_tokens":200,"cache_creation_input_tokens":50,"cache_read_input_tokens":4800,"output_tokens":0}}}`,
			`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"cached stream pong"}}`,
			`{"type":"content_block_stop","index":0}`,
			`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":150}}`,
			`{"type":"message_stop"}`,
		}
		for _, event := range events {
			_, _ = w.Write([]byte("data: " + event + "\n\n"))
		}
	})
	defer srv.Close()
	ctx := t.Context()

	apiKey := "test-key"
	var answer strings.Builder
	sawDone := false
	modelUsage := &common.ModelUsage{}
	chatConfig := &ChatConfig{}
	err := newAnthropicForTest(srv.URL).ChatStreamlyWithSender(
		ctx,
		"claude-sonnet-4-5-20250929",
		[]Message{{Role: "user", Content: "ping"}},
		&APIConfig{ApiKey: &apiKey},
		chatConfig,
		modelUsage,
		func(text, reason *string) error {
			if text != nil {
				if *text == "[DONE]" {
					sawDone = true
				} else {
					answer.WriteString(*text)
				}
			}
			return nil
		},
	)
	if err != nil {
		t.Fatalf("ChatStreamlyWithSender: %v", err)
	}
	if answer.String() != "cached stream pong" {
		t.Errorf("answer=%q, want 'cached stream pong'", answer.String())
	}
	if !sawDone {
		t.Error("expected terminal [DONE] sender call")
	}
	// Anthropic prompt tokens must sum input_tokens, cache_creation_input_tokens, and cache_read_input_tokens.
	// 200 + 50 + 4800 = 5050
	if modelUsage.InputTokens != 5050 {
		t.Errorf("InputTokens=%d, want 5050", modelUsage.InputTokens)
	}
	if modelUsage.OutputTokens != 150 {
		t.Errorf("OutputTokens=%d, want 150", modelUsage.OutputTokens)
	}
	if modelUsage.TotalTokens != 5200 {
		t.Errorf("TotalTokens=%d, want 5200", modelUsage.TotalTokens)
	}
	if chatConfig.UsageResult == nil {
		t.Fatal("expected non-nil chatConfig.UsageResult")
	}
	if chatConfig.UsageResult.PromptTokens != 5050 {
		t.Errorf("chatConfig.UsageResult.PromptTokens=%d, want 5050", chatConfig.UsageResult.PromptTokens)
	}
	if chatConfig.UsageResult.CompletionTokens != 150 {
		t.Errorf("chatConfig.UsageResult.CompletionTokens=%d, want 150", chatConfig.UsageResult.CompletionTokens)
	}
	if chatConfig.UsageResult.TotalTokens != 5200 {
		t.Errorf("chatConfig.UsageResult.TotalTokens=%d, want 5200", chatConfig.UsageResult.TotalTokens)
	}
}

func TestAnthropicChatStreamlyWithSenderCumulativeUsageUpdate(t *testing.T) {
	withSSRFBypass(t)
	srv := newAnthropicServer(t, "/v1/messages", func(t *testing.T, _ map[string]interface{}, w http.ResponseWriter) {
		w.Header().Set("Content-Type", "text/event-stream")
		events := []string{
			`{"type":"message_start","message":{"id":"msg_stream_cumul","type":"message","role":"assistant","content":[],"model":"claude","usage":{"input_tokens":100,"cache_creation_input_tokens":10,"cache_read_input_tokens":20,"output_tokens":1}}}`,
			`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"hello "}}`,
			// message_delta updates output_tokens and updates input_tokens to 110 (latest cumulative, not additive)
			`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":45,"input_tokens":110}}`,
			`{"type":"content_block_stop","index":0}`,
			`{"type":"message_stop"}`,
		}
		for _, e := range events {
			_, _ = io.WriteString(w, "data: "+e+"\n\n")
		}
	})
	defer srv.Close()
	ctx := t.Context()

	apiKey := "test-key"
	modelUsage := &common.ModelUsage{}
	chatConfig := &ChatConfig{}
	err := newAnthropicForTest(srv.URL).ChatStreamlyWithSender(
		ctx,
		"claude-sonnet-4-5-20250929",
		[]Message{{Role: "user", Content: "ping"}},
		&APIConfig{ApiKey: &apiKey},
		chatConfig,
		modelUsage,
		func(text, reason *string) error {
			return nil
		},
	)
	if err != nil {
		t.Fatalf("ChatStreamlyWithSender: %v", err)
	}
	// Input should be latest cumulative: 110 + 10 + 20 = 140
	if modelUsage.InputTokens != 140 {
		t.Errorf("InputTokens=%d, want 140", modelUsage.InputTokens)
	}
	if modelUsage.OutputTokens != 45 {
		t.Errorf("OutputTokens=%d, want 45", modelUsage.OutputTokens)
	}
	if modelUsage.TotalTokens != 185 {
		t.Errorf("TotalTokens=%d, want 185", modelUsage.TotalTokens)
	}
	if modelUsage.RequestID != "msg_stream_cumul" {
		t.Errorf("RequestID=%q, want msg_stream_cumul", modelUsage.RequestID)
	}
}

func TestAnthropicChatStreamlyWithSenderPreservesUsageOnError(t *testing.T) {
	withSSRFBypass(t)
	srv := newAnthropicServer(t, "/v1/messages", func(t *testing.T, _ map[string]interface{}, w http.ResponseWriter) {
		w.Header().Set("Content-Type", "text/event-stream")
		events := []string{
			`{"type":"message_start","message":{"id":"msg_stream_err","type":"message","role":"assistant","content":[],"model":"claude","usage":{"input_tokens":250,"cache_creation_input_tokens":50,"cache_read_input_tokens":0,"output_tokens":1}}}`,
			`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"hello chunk"}}`,
		}
		for _, e := range events {
			_, _ = io.WriteString(w, "data: "+e+"\n\n")
		}
	})
	defer srv.Close()
	ctx := t.Context()

	apiKey := "test-key"
	modelUsage := &common.ModelUsage{}
	chatConfig := &ChatConfig{}
	senderErr := fmt.Errorf("client network disconnected")
	err := newAnthropicForTest(srv.URL).ChatStreamlyWithSender(
		ctx,
		"claude-sonnet-4-5-20250929",
		[]Message{{Role: "user", Content: "ping"}},
		&APIConfig{ApiKey: &apiKey},
		chatConfig,
		modelUsage,
		func(text, reason *string) error {
			if text != nil && *text == "hello chunk" {
				return senderErr
			}
			return nil
		},
	)
	if err == nil {
		t.Fatal("expected sender error to be returned")
	}
	// Known input usage (250 + 50 = 300) must still be preserved
	if modelUsage.InputTokens != 300 {
		t.Errorf("InputTokens=%d, want 300", modelUsage.InputTokens)
	}
	if modelUsage.TotalTokens < 300 {
		t.Errorf("TotalTokens=%d, want >= 300", modelUsage.TotalTokens)
	}
	if chatConfig.UsageResult == nil || chatConfig.UsageResult.PromptTokens != 300 {
		t.Errorf("chatConfig.UsageResult=%+v, want PromptTokens=300", chatConfig.UsageResult)
	}
	if modelUsage.ErrorMessage == "" {
		t.Errorf("expected ErrorMessage to be populated for failed stream")
	}
}

func TestAnthropicChatStreamlyWithSenderInterruptedStreamPreservesUsage(t *testing.T) {
	withSSRFBypass(t)
	srv := newAnthropicServer(t, "/v1/messages", func(t *testing.T, _ map[string]interface{}, w http.ResponseWriter) {
		w.Header().Set("Content-Type", "text/event-stream")
		// Send message_start then immediately close stream without message_stop
		_, _ = io.WriteString(w, "data: "+`{"type":"message_start","message":{"id":"msg_stream_interrupted","type":"message","role":"assistant","content":[],"model":"claude","usage":{"input_tokens":180,"cache_creation_input_tokens":0,"cache_read_input_tokens":0,"output_tokens":0}}}`+"\n\n")
	})
	defer srv.Close()
	ctx := t.Context()

	apiKey := "test-key"
	modelUsage := &common.ModelUsage{}
	chatConfig := &ChatConfig{}
	err := newAnthropicForTest(srv.URL).ChatStreamlyWithSender(
		ctx,
		"claude-sonnet-4-5-20250929",
		[]Message{{Role: "user", Content: "ping"}},
		&APIConfig{ApiKey: &apiKey},
		chatConfig,
		modelUsage,
		func(text, reason *string) error {
			return nil
		},
	)
	if err == nil {
		t.Fatal("expected error due to incomplete stream")
	}
	if modelUsage.InputTokens != 180 {
		t.Errorf("InputTokens=%d, want 180", modelUsage.InputTokens)
	}
	if modelUsage.TotalTokens != 180 {
		t.Errorf("TotalTokens=%d, want 180", modelUsage.TotalTokens)
	}
	if modelUsage.ErrorMessage != "anthropic: stream ended before message_stop" {
		t.Errorf("modelUsage.ErrorMessage=%q, want 'anthropic: stream ended before message_stop'", modelUsage.ErrorMessage)
	}
}

func TestAnthropicStreamToolCalls(t *testing.T) {
	withSSRFBypass(t)
	for _, tc := range []struct {
		name   string
		events []string
		want   []map[string]interface{}
	}{
		{
			name: "fragmented arguments and multiple tools",
			events: []string{
				`{"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"call_1","name":"weather","input":{}}}`,
				`{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{\"city\":\"San "}}`,
				`{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"Francisco\",\"days\":2}"}}`,
				`{"type":"content_block_stop","index":1}`,
				`{"type":"content_block_start","index":2,"content_block":{"type":"tool_use","id":"call_2","name":"clock","input":{}}}`,
				`{"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"{\"zone\":\"UTC\"}"}}`,
				`{"type":"content_block_stop","index":2}`,
			},
			want: []map[string]interface{}{
				{"id": "call_1", "type": "function", "function": map[string]interface{}{"name": "weather", "arguments": `{"city":"San Francisco","days":2}`}},
				{"id": "call_2", "type": "function", "function": map[string]interface{}{"name": "clock", "arguments": `{"zone":"UTC"}`}},
			},
		},
		{
			name: "empty arguments",
			events: []string{
				`{"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"call_1","name":"clock","input":{}}}`,
				`{"type":"content_block_stop","index":1}`,
			},
			want: []map[string]interface{}{
				{"id": "call_1", "type": "function", "function": map[string]interface{}{"name": "clock", "arguments": `{}`}},
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := newAnthropicServer(t, "/v1/messages", func(t *testing.T, _ map[string]interface{}, w http.ResponseWriter) {
				w.Header().Set("Content-Type", "text/event-stream")
				for _, event := range append(tc.events, `{"type":"message_delta","delta":{"stop_reason":"tool_use"}}`, `{"type":"message_stop"}`) {
					_, _ = io.WriteString(w, "data: "+event+"\n\n")
				}
			})
			defer srv.Close()
			apiKey := "test-key"
			config := &ChatConfig{}
			sawDone := false
			err := newAnthropicForTest(srv.URL).ChatStreamlyWithSender(t.Context(), "claude", []Message{{Role: "user", Content: "use tools"}}, &APIConfig{ApiKey: &apiKey}, config, nil, func(text, _ *string) error {
				if text != nil && *text == "[DONE]" {
					sawDone = true
					if config.ToolCallsResult == nil {
						t.Error("tool calls missing when stream completes")
					}
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			if !sawDone || config.ToolCallsResult == nil {
				t.Fatal("stream did not complete with tool calls")
			}
			got, _ := json.Marshal(*config.ToolCallsResult)
			want, _ := json.Marshal(tc.want)
			if string(got) != string(want) {
				t.Errorf("tool calls = %s, want %s", got, want)
			}
		})
	}
}

func TestAnthropicStreamRejectsInvalidToolInput(t *testing.T) {
	withSSRFBypass(t)
	for _, tc := range []struct {
		name    string
		partial string
		stop    bool
	}{
		{"malformed JSON", `{`, true},
		{"non-object JSON", `[]`, true},
		{"null JSON", `null`, true},
		{"unfinished tool block", `{}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := newAnthropicServer(t, "/v1/messages", func(t *testing.T, _ map[string]interface{}, w http.ResponseWriter) {
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, "data: "+`{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"call_1","name":"weather","input":{}}}`+"\n\n")
				fragment, _ := json.Marshal(map[string]interface{}{"type": "content_block_delta", "index": 0, "delta": map[string]interface{}{"type": "input_json_delta", "partial_json": tc.partial}})
				_, _ = io.WriteString(w, "data: "+string(fragment)+"\n\n")
				if tc.stop {
					_, _ = io.WriteString(w, "data: "+`{"type":"content_block_stop","index":0}`+"\n\n")
				}
				_, _ = io.WriteString(w, "data: "+`{"type":"message_stop"}`+"\n\n")
			})
			defer srv.Close()
			apiKey := "test-key"
			config := &ChatConfig{}
			sawDone := false
			err := newAnthropicForTest(srv.URL).ChatStreamlyWithSender(t.Context(), "claude", []Message{{Role: "user", Content: "use tools"}}, &APIConfig{ApiKey: &apiKey}, config, nil, func(text, _ *string) error {
				sawDone = text != nil && *text == "[DONE]"
				return nil
			})
			if err == nil || sawDone || config.ToolCallsResult != nil {
				t.Fatalf("invalid tool input: err=%v, done=%v, calls=%v", err, sawDone, config.ToolCallsResult)
			}
		})
	}
}

func TestAnthropicChatStreamlyWithSenderRejectsHTTPError(t *testing.T) {
	withSSRFBypass(t)
	srv := newAnthropicServer(t, "/v1/messages", func(t *testing.T, _ map[string]interface{}, w http.ResponseWriter) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"message":"bad key"}}`))
	})
	defer srv.Close()
	ctx := t.Context()

	apiKey := "test-key"
	err := newAnthropicForTest(srv.URL).ChatStreamlyWithSender(
		ctx,
		"claude",
		[]Message{{Role: "user", Content: "x"}},
		&APIConfig{ApiKey: &apiKey},
		nil,
		nil,
		func(*string, *string) error { return nil },
	)
	if err == nil || !strings.Contains(err.Error(), "401") || !strings.Contains(err.Error(), "bad key") {
		t.Errorf("expected provider error, got %v", err)
	}
}

func TestAnthropicChatStreamlyWithSenderRejectsStreamError(t *testing.T) {
	withSSRFBypass(t)
	srv := newAnthropicServer(t, "/v1/messages", func(t *testing.T, _ map[string]interface{}, w http.ResponseWriter) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(`data: {"type":"error","error":{"message":"overloaded"}}` + "\n\n"))
	})
	defer srv.Close()
	ctx := t.Context()

	apiKey := "test-key"
	err := newAnthropicForTest(srv.URL).ChatStreamlyWithSender(
		ctx,
		"claude",
		[]Message{{Role: "user", Content: "x"}},
		&APIConfig{ApiKey: &apiKey},
		nil,
		nil,
		func(*string, *string) error { return nil },
	)
	if err == nil || !strings.Contains(err.Error(), "overloaded") {
		t.Errorf("expected stream error, got %v", err)
	}
}

func TestAnthropicListModelsAndCheckConnection(t *testing.T) {
	withSSRFBypass(t)
	ctx := t.Context()
	var calls int
	srv := newAnthropicServer(t, "/v1/models", func(t *testing.T, _ map[string]interface{}, w http.ResponseWriter) {
		calls++
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"data": []map[string]interface{}{
				{"id": "claude-sonnet-4-5-20250929"},
				{"id": "claude-haiku-4-5-20251001"},
			},
		})
	})
	defer srv.Close()

	apiKey := "test-key"
	m := newAnthropicForTest(srv.URL)
	models, err := m.ListModels(ctx, &APIConfig{ApiKey: &apiKey})
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if joinModelNames(models, ",") != "claude-sonnet-4-5-20250929,claude-haiku-4-5-20251001" {
		t.Errorf("models=%v", models)
	}
	if err = m.CheckConnection(ctx, &APIConfig{ApiKey: &apiKey}); err != nil {
		t.Errorf("CheckConnection: %v", err)
	}
	if calls != 2 {
		t.Errorf("calls=%d, want 2", calls)
	}
}

func TestAnthropicListModelsFollowsPagination(t *testing.T) {
	withSSRFBypass(t)
	ctx := t.Context()
	var afterIDs []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			t.Errorf("unexpected path %s", r.URL.Path)
			return
		}
		if got := r.URL.Query().Get("limit"); got != "1000" {
			t.Errorf("expected limit=1000, got %q", got)
		}
		afterID := r.URL.Query().Get("after_id")
		afterIDs = append(afterIDs, afterID)
		switch afterID {
		case "":
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"data":     []map[string]interface{}{{"id": "claude-a"}, {"id": "claude-b"}},
				"has_more": true,
				"last_id":  "claude-b",
			})
		case "claude-b":
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"data":     []map[string]interface{}{{"id": "claude-c"}},
				"has_more": false,
				"last_id":  "claude-c",
			})
		default:
			t.Errorf("unexpected after_id %q", afterID)
		}
	}))
	defer srv.Close()

	apiKey := "test-key"
	models, err := newAnthropicForTest(srv.URL).ListModels(ctx, &APIConfig{ApiKey: &apiKey})
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if got := joinModelNames(models, ","); got != "claude-a,claude-b,claude-c" {
		t.Errorf("models=%s", got)
	}
	if strings.Join(afterIDs, "|") != "|claude-b" {
		t.Errorf("after_id sequence=%v", afterIDs)
	}
}

func TestAnthropicListModelsStopsOnEndlessCursors(t *testing.T) {
	withSSRFBypass(t)
	ctx := t.Context()
	requests := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"data":     []map[string]interface{}{{"id": fmt.Sprintf("claude-%d", requests)}},
			"has_more": true,
			"last_id":  fmt.Sprintf("claude-%d", requests),
		})
	}))
	defer srv.Close()

	apiKey := "test-key"
	if _, err := newAnthropicForTest(srv.URL).ListModels(ctx, &APIConfig{ApiKey: &apiKey}); err == nil {
		t.Fatal("expected an error when pagination never ends")
	}
	if requests != anthropicModelsMaxPages {
		t.Errorf("requests=%d, want %d", requests, anthropicModelsMaxPages)
	}
}

func TestAnthropicListModelsRejectsProviderError(t *testing.T) {
	withSSRFBypass(t)
	ctx := t.Context()
	srv := newAnthropicServer(t, "/v1/models", func(t *testing.T, _ map[string]interface{}, w http.ResponseWriter) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":"forbidden"}`))
	})
	defer srv.Close()

	apiKey := "test-key"
	_, err := newAnthropicForTest(srv.URL).ListModels(ctx, &APIConfig{ApiKey: &apiKey})
	if err == nil || !strings.Contains(err.Error(), "403") {
		t.Errorf("expected 403 error, got %v", err)
	}
}

func TestAnthropicFactoryRegistration(t *testing.T) {
	driver, err := NewModelFactory().CreateModelDriver("Anthropic", map[string]string{"default": "http://unused"}, URLSuffix{})
	if err != nil {
		t.Fatalf("CreateModelDriver: %v", err)
	}
	if _, ok := driver.(*AnthropicModel); !ok {
		t.Fatalf("driver type=%T, want *AnthropicModel", driver)
	}
}

func withAnthropicCatalog(t *testing.T) {
	t.Helper()
	orig := GetProviderManager()
	dir, restore := setupProviderTestDir(t, "anthropic.json")
	t.Cleanup(func() {
		restore()
		setProviderManager(orig)
	})
	if err := InitProviderManager(dir); err != nil {
		t.Fatalf("InitProviderManager: %v", err)
	}
}

func TestAnthropicChatDefaultsMaxTokensFromCatalogAndPreservesThinkingDefault(t *testing.T) {
	withSSRFBypass(t)
	withAnthropicCatalog(t)

	explicit := 4096
	thinkingOff := false
	for _, tc := range []struct {
		name       string
		model      string
		config     *ChatConfig
		wantTokens float64
		wantThink  string
	}{
		{
			name:       "haiku 5.5 unset max_tokens uses catalog budget and preserves thinking default",
			model:      "claude-haiku-5-5",
			config:     &ChatConfig{},
			wantTokens: 21333,
		},
		{
			name:       "explicit max_tokens overrides catalog budget and preserves thinking default",
			model:      "claude-haiku-5-5",
			config:     &ChatConfig{MaxTokens: &explicit},
			wantTokens: 4096,
		},
		{
			name:       "unknown model keeps fallback max_tokens",
			model:      "custom-model-unknown",
			config:     &ChatConfig{},
			wantTokens: 1024,
		},
		{
			name:       "legacy model omits thinking when explicitly disabled",
			model:      "claude-3-5-haiku-20241022",
			config:     &ChatConfig{Thinking: &thinkingOff, RequireThinkingOff: true},
			wantTokens: 8192,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := newAnthropicServer(t, "/v1/messages", func(t *testing.T, body map[string]interface{}, w http.ResponseWriter) {
				if body["max_tokens"] != tc.wantTokens {
					t.Errorf("max_tokens=%v, want %v", body["max_tokens"], tc.wantTokens)
				}
				thinking, present := body["thinking"]
				if tc.wantThink == "" {
					if present {
						t.Errorf("thinking=%v, want omitted", thinking)
					}
				} else {
					m, ok := thinking.(map[string]interface{})
					if !ok || m["type"] != tc.wantThink {
						t.Errorf("thinking=%v, want type %s", thinking, tc.wantThink)
					}
				}
				_ = json.NewEncoder(w).Encode(map[string]interface{}{
					"content": []map[string]interface{}{{"type": "text", "text": "compiled"}},
				})
			})
			defer srv.Close()

			apiKey := "test-key"
			resp, err := newAnthropicForTest(srv.URL).ChatWithMessages(
				t.Context(), tc.model, []Message{{Role: "user", Content: "ping"}},
				&APIConfig{ApiKey: &apiKey}, tc.config, &common.ModelUsage{},
			)
			if err != nil {
				t.Fatalf("ChatWithMessages: %v", err)
			}
			if resp.Answer == nil || *resp.Answer != "compiled" {
				t.Fatalf("answer=%v, want compiled", resp.Answer)
			}
		})
	}
}

func TestAnthropicStreamDefaultsMaxTokensFromCatalogAndDisablesThinking(t *testing.T) {
	withSSRFBypass(t)
	withAnthropicCatalog(t)

	thinkingOff := false
	srv := newAnthropicServer(t, "/v1/messages", func(t *testing.T, body map[string]interface{}, w http.ResponseWriter) {
		if body["max_tokens"] != float64(128000) {
			t.Errorf("max_tokens=%v, want 128000", body["max_tokens"])
		}
		thinking, ok := body["thinking"].(map[string]interface{})
		if !ok || thinking["type"] != "disabled" {
			t.Errorf("thinking=%v, want disabled", body["thinking"])
		}
		w.Header().Set("Content-Type", "text/event-stream")
		flusher := w.(http.Flusher)
		for _, event := range []string{
			`{"type":"message_start","message":{"usage":{"input_tokens":5}}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"pong"}}`,
			`{"type":"message_stop"}`,
		} {
			fmt.Fprintf(w, "data: %s\n\n", event)
			flusher.Flush()
		}
	})
	defer srv.Close()

	apiKey := "test-key"
	var answer strings.Builder
	err := newAnthropicForTest(srv.URL).ChatStreamlyWithSender(
		t.Context(), "claude-haiku-5-5", []Message{{Role: "user", Content: "ping"}},
		&APIConfig{ApiKey: &apiKey}, &ChatConfig{Thinking: &thinkingOff, RequireThinkingOff: true}, nil,
		func(text, _ *string) error {
			if text != nil && *text != "[DONE]" {
				answer.WriteString(*text)
			}
			return nil
		},
	)
	if err != nil {
		t.Fatalf("ChatStreamlyWithSender: %v", err)
	}
	if answer.String() != "pong" {
		t.Fatalf("streamed answer=%q, want pong", answer.String())
	}
}

func TestAnthropicChatModelThinkingConfig(t *testing.T) {
	withSSRFBypass(t)
	withAnthropicCatalog(t)

	thinkingOff := false
	for _, tc := range []struct {
		name       string
		model      string
		requireOff bool
		wantThink  string
	}{
		{"unset thinking preserves server default", "claude-sonnet-4-5-20250929", false, ""},
		{"explicit off disables sonnet thinking", "claude-sonnet-4-5-20250929", true, "disabled"},
		{"explicit off disables haiku 5.5 thinking", "claude-haiku-5-5", true, "disabled"},
		{"explicit off omits opus 5.5 thinking", "claude-opus-5-5", true, ""},
		{"explicit off omits sonnet 5.5 thinking", "claude-sonnet-5-5", true, ""},
		{"explicit off omits fable 5 thinking", "claude-fable-5", true, ""},
		{"explicit off omits mythos thinking", "claude-mythos-5", true, ""},
		{"explicit off omits legacy claude 3.5 thinking", "claude-3-5-sonnet-20241022", true, ""},
	} {
		for _, streaming := range []bool{false, true} {
			path := "non-streaming"
			if streaming {
				path = "streaming"
			}
			t.Run(tc.name+"/"+path, func(t *testing.T) {
				srv := newAnthropicServer(t, "/v1/messages", func(t *testing.T, body map[string]interface{}, w http.ResponseWriter) {
					thinking, present := body["thinking"]
					if tc.wantThink == "" {
						if present {
							t.Errorf("thinking=%v, want omitted", thinking)
						}
					} else {
						m, ok := thinking.(map[string]interface{})
						if !ok || m["type"] != tc.wantThink {
							t.Errorf("thinking=%v, want type %s", thinking, tc.wantThink)
						}
					}
					if streaming {
						w.Header().Set("Content-Type", "text/event-stream")
						flusher := w.(http.Flusher)
						for _, event := range []string{
							`{"type":"message_start","message":{"usage":{"input_tokens":5}}}`,
							`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"pong"}}`,
							`{"type":"message_stop"}`,
						} {
							fmt.Fprintf(w, "data: %s\n\n", event)
							flusher.Flush()
						}
						return
					}
					_ = json.NewEncoder(w).Encode(map[string]interface{}{
						"content": []map[string]interface{}{{"type": "text", "text": "compiled"}},
					})
				})
				defer srv.Close()

				apiKey := "test-key"
				modelName := tc.model
				config := &ChatConfig{RequireThinkingOff: tc.requireOff}
				if tc.requireOff {
					config.Thinking = &thinkingOff
				}
				model := NewChatModel(newAnthropicForTest(srv.URL), &modelName, &APIConfig{ApiKey: &apiKey})
				if streaming {
					var answer strings.Builder
					err := model.ChatStreamlyWithSender(
						t.Context(), []Message{{Role: "user", Content: "ping"}}, config, nil,
						func(text, _ *string) error {
							if text != nil && *text != "[DONE]" {
								answer.WriteString(*text)
							}
							return nil
						},
					)
					if err != nil {
						t.Fatalf("ChatStreamlyWithSender: %v", err)
					}
					if answer.String() != "pong" {
						t.Fatalf("streamed answer=%q, want pong", answer.String())
					}
					return
				}
				resp, err := model.ChatWithMessages(
					t.Context(), []Message{{Role: "user", Content: "ping"}}, config, nil,
				)
				if err != nil {
					t.Fatalf("ChatWithMessages: %v", err)
				}
				if resp.Answer == nil || *resp.Answer != "compiled" {
					t.Fatalf("answer=%v, want compiled", resp.Answer)
				}
			})
		}
	}
}

func TestAnthropicMaxTokensGuardsCatalogBudget(t *testing.T) {
	withAnthropicCatalog(t)
	thinkingOn := true
	thinkingOff := false
	explicitLarge := 96000
	explicitSmall := 4096
	for _, tc := range []struct {
		name      string
		model     string
		config    *ChatConfig
		derived   int
		want      int
		wantThink bool
	}{
		{"stream uses full catalog max_output", "claude-haiku-5-5", nil, 0, 128000, false},
		{"non-stream caps derived catalog budget", "claude-haiku-5-5", &ChatConfig{}, anthropicNonStreamingMaxTokens, anthropicNonStreamingMaxTokens, false},
		{"caller max_tokens above derived cap kept", "claude-haiku-5-5", &ChatConfig{MaxTokens: &explicitLarge}, anthropicNonStreamingMaxTokens, explicitLarge, false},
		{"undated sonnet streaming budget", "claude-sonnet-4-5", nil, 0, 64000, false},
		{"undated sonnet non-stream budget", "claude-sonnet-4-5", &ChatConfig{}, anthropicNonStreamingMaxTokens, 21333, false},
		{"undated sonnet explicit budget", "claude-sonnet-4-5", &ChatConfig{MaxTokens: &explicitSmall}, 0, explicitSmall, false},
		{"dated sonnet budget", "claude-sonnet-4-5-20250929", nil, 0, 64000, false},
		{"dated haiku budget", "claude-haiku-4-5-20251001", nil, 0, 64000, false},
		{"alias uses canonical Anthropic provider budget", "claude-haiku-4-5", nil, 0, 64000, false},
		{"non-stream caps alias canonical budget", "claude-haiku-4-5", &ChatConfig{}, anthropicNonStreamingMaxTokens, anthropicNonStreamingMaxTokens, false},
		{"explicit max_tokens wins for alias", "claude-haiku-4-5", &ChatConfig{MaxTokens: &explicitSmall}, anthropicNonStreamingMaxTokens, explicitSmall, false},
		{"all_models alias max_output equal to context ignored", "claude-fable-latest", nil, 0, anthropicDefaultMaxTokens, false},
		{"thinking enabled stays server default", "claude-haiku-5-5", &ChatConfig{Thinking: &thinkingOn}, anthropicNonStreamingMaxTokens, anthropicNonStreamingMaxTokens, false},
		{"PreferThinkingOff disables thinking", "claude-haiku-5-5", &ChatConfig{PreferThinkingOff: true}, anthropicNonStreamingMaxTokens, anthropicNonStreamingMaxTokens, true},
		{"fable ignores PreferThinkingOff", "claude-fable-5", &ChatConfig{PreferThinkingOff: true}, anthropicNonStreamingMaxTokens, anthropicNonStreamingMaxTokens, false},
		{"RequireThinkingOff disables thinking", "claude-haiku-5-5", &ChatConfig{RequireThinkingOff: true}, anthropicNonStreamingMaxTokens, anthropicNonStreamingMaxTokens, true},
		{"unset thinking preserves server default", "claude-3-7-sonnet-20250219", &ChatConfig{Thinking: &thinkingOff}, anthropicNonStreamingMaxTokens, anthropicNonStreamingMaxTokens, false},
		{"claude 3.7 supports explicit thinking off", "claude-3-7-sonnet-20250219", &ChatConfig{Thinking: &thinkingOff, RequireThinkingOff: true}, anthropicNonStreamingMaxTokens, anthropicNonStreamingMaxTokens, true},
		{"haiku 5.5 supports explicit thinking off", "claude-haiku-5-5", &ChatConfig{RequireThinkingOff: true}, anthropicNonStreamingMaxTokens, anthropicNonStreamingMaxTokens, true},
		{"opus 5.5 rejects disabled thinking", "claude-opus-5-5", &ChatConfig{RequireThinkingOff: true}, anthropicNonStreamingMaxTokens, anthropicNonStreamingMaxTokens, false},
		{"sonnet 5.6 rejects disabled thinking", "claude-sonnet-5-6", &ChatConfig{RequireThinkingOff: true}, anthropicNonStreamingMaxTokens, anthropicDefaultMaxTokens, false},
		{"fable 5 rejects disabled thinking", "claude-fable-5", &ChatConfig{RequireThinkingOff: true}, anthropicNonStreamingMaxTokens, anthropicNonStreamingMaxTokens, false},
		{"mythos 5 rejects disabled thinking", "claude-mythos-5", &ChatConfig{RequireThinkingOff: true}, anthropicNonStreamingMaxTokens, anthropicDefaultMaxTokens, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := anthropicMaxTokens(tc.model, tc.config, tc.derived); got != tc.want {
				t.Errorf("anthropicMaxTokens(%q) = %d, want %d", tc.model, got, tc.want)
			}
			body := map[string]any{}
			if err := applyAnthropicChatConfig(body, tc.model, tc.config, tc.derived); err != nil {
				t.Fatalf("applyAnthropicChatConfig: %v", err)
			}
			if body["max_tokens"] != tc.want {
				t.Errorf("request max_tokens=%v, want %d", body["max_tokens"], tc.want)
			}
			_, present := body["thinking"]
			if present != tc.wantThink {
				t.Errorf("thinking present=%v, want %v (body=%v)", present, tc.wantThink, body["thinking"])
			}
		})
	}
}

func TestAnthropicDatedAliasBoundaries(t *testing.T) {
	withAnthropicCatalog(t)
	provider := GetProviderManager().FindProvider("Anthropic")
	sonnet := GetProviderManager().FindModel(provider, "claude-sonnet-4-20250514")
	if sonnet == nil || sonnet.MaxOutput == nil || *sonnet.MaxOutput != 64000 {
		t.Fatal("unexpected claude-sonnet-4 catalog budget")
	}
	budget := 16384
	sonnet.MaxOutput = &budget
	if got := anthropicMaxTokens("claude-sonnet-4", nil, 0); got != budget {
		t.Errorf("sonnet 4 budget = %d, want %d", got, budget)
	}
}

func TestAnthropicDatedAliasSelectsLatest(t *testing.T) {
	withAnthropicCatalog(t)
	provider := GetProviderManager().FindProvider("Anthropic")
	older, latest, collision := 4000, 8000, 16000
	provider.Models = append(provider.Models,
		&Model{Name: "claude-example-20250101", MaxOutput: &older},
		&Model{Name: "CLAUDE-EXAMPLE-20260101", MaxOutput: &latest},
		&Model{Name: "claude-example-5-20270101", MaxOutput: &collision},
		&Model{Name: "claude-example-2027010x", MaxOutput: &collision},
	)
	if got := anthropicMaxTokens("claude-example", nil, 0); got != latest {
		t.Errorf("latest dated budget = %d, want %d", got, latest)
	}
}

func TestAnthropicStreamTimeoutFollowsBudget(t *testing.T) {
	for _, tc := range []struct {
		maxTokens int
		want      time.Duration
	}{
		{1024, streamCallTimeout},
		{64000, 30 * time.Minute},
		{128000, time.Hour},
		{10_000_000, time.Duration(10_000_000) * 28_125_000},
	} {
		if got := anthropicStreamTimeout(tc.maxTokens); got != tc.want {
			t.Errorf("anthropicStreamTimeout(%d) = %v, want %v", tc.maxTokens, got, tc.want)
		}
	}
}

func TestAnthropicUnsupportedMethods(t *testing.T) {
	withSSRFBypass(t)
	ctx := t.Context()
	m := newAnthropicForTest("http://unused")
	apiKey := "test-key"
	modelName := "claude"
	if _, err := m.Embed(ctx, &modelName, EmbedRequest{Texts: []string{"x"}}, &APIConfig{ApiKey: &apiKey}, nil, nil); err == nil || !strings.Contains(err.Error(), "no such method") {
		t.Errorf("Embed: got %v", err)
	}
	if _, err := m.Rerank(ctx, &modelName, RerankRequest{Query: "q", Documents: []string{"d"}}, &APIConfig{ApiKey: &apiKey}, nil, nil); err == nil || !strings.Contains(err.Error(), "no such method") {
		t.Errorf("Rerank: got %v", err)
	}
	if _, err := m.Balance(ctx, &APIConfig{ApiKey: &apiKey}); err == nil || !strings.Contains(err.Error(), "no such method") {
		t.Errorf("Balance: got %v", err)
	}
	if _, err := m.TranscribeAudio(ctx, &modelName, &modelName, &APIConfig{ApiKey: &apiKey}, nil, nil); err == nil || !strings.Contains(err.Error(), "no such method") {
		t.Errorf("TranscribeAudio: got %v", err)
	}
	if err := m.TranscribeAudioWithSender(ctx, &modelName, &modelName, &APIConfig{ApiKey: &apiKey}, nil, nil, nil); err == nil || !strings.Contains(err.Error(), "no such method") {
		t.Errorf("TranscribeAudioWithSender: got %v", err)
	}
	if _, err := m.AudioSpeech(ctx, &modelName, &modelName, &APIConfig{ApiKey: &apiKey}, nil, nil); err == nil || !strings.Contains(err.Error(), "no such method") {
		t.Errorf("AudioSpeech: got %v", err)
	}
	if err := m.AudioSpeechWithSender(ctx, &modelName, &modelName, &APIConfig{ApiKey: &apiKey}, nil, nil, nil); err == nil || !strings.Contains(err.Error(), "no such method") {
		t.Errorf("AudioSpeechWithSender: got %v", err)
	}
	if _, err := m.OCRFile(ctx, &modelName, nil, &modelName, &APIConfig{ApiKey: &apiKey}, nil, nil); err == nil || !strings.Contains(err.Error(), "no such method") {
		t.Errorf("OCRFile: got %v", err)
	}
	if _, err := m.ParseFile(ctx, &modelName, nil, &modelName, &APIConfig{ApiKey: &apiKey}, nil, nil); err == nil || !strings.Contains(err.Error(), "no such method") {
		t.Errorf("ParseFile: got %v", err)
	}
	if _, err := m.ListTasks(ctx, &APIConfig{ApiKey: &apiKey}); err == nil || !strings.Contains(err.Error(), "no such method") {
		t.Errorf("ListTasks: got %v", err)
	}
	if _, err := m.ShowTask(ctx, "task-id", &APIConfig{ApiKey: &apiKey}); err == nil || !strings.Contains(err.Error(), "no such method") {
		t.Errorf("ShowTask: got %v", err)
	}
}

// Large integers (>2^53) sent by the model in tool input must survive the
// decode → re-marshal round trips in both directions; a plain json.Unmarshal
// widens every number to float64 and silently corrupts the value.
const largeIntegerLiteral = "1234567890123456789"

func TestAnthropicChatToolInputPreservesLargeIntegers(t *testing.T) {
	withSSRFBypass(t)
	srv := newAnthropicServer(t, "/v1/messages", func(t *testing.T, _ map[string]interface{}, w http.ResponseWriter) {
		// The response body carries the literal; the handler's own map decode
		// must not influence the assertion, which reads only the marshaled
		// arguments string produced by the adapter.
		_, _ = w.Write([]byte(`{"content":[{"type":"tool_use","id":"call_1","name":"lookup","input":{"record_id":` + largeIntegerLiteral + `}}],"usage":{"input_tokens":1,"output_tokens":1}}`))
	})
	defer srv.Close()
	apiKey := "test-key"
	resp, err := newAnthropicForTest(srv.URL).ChatWithMessages(
		t.Context(),
		"claude-sonnet-4-5-20250929",
		[]Message{{Role: "user", Content: "lookup the record"}},
		&APIConfig{ApiKey: &apiKey},
		&ChatConfig{},
		&common.ModelUsage{},
	)
	if err != nil {
		t.Fatalf("ChatWithMessages: %v", err)
	}
	if len(resp.ToolCalls) != 1 {
		t.Fatalf("tool calls=%v, want one", resp.ToolCalls)
	}
	fn, _ := resp.ToolCalls[0]["function"].(map[string]interface{})
	args, _ := fn["arguments"].(string)
	if !strings.Contains(args, largeIntegerLiteral) {
		t.Errorf("arguments=%s, want literal %s preserved", args, largeIntegerLiteral)
	}
}

func TestAnthropicStreamToolInputPreservesLargeIntegers(t *testing.T) {
	withSSRFBypass(t)
	secondPartial := `{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"` + largeIntegerLiteral + `}"}}`
	events := []string{
		`{"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"call_1","name":"lookup","input":{}}}`,
		`{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{\"record_id\":"}}`,
		secondPartial,
		`{"type":"content_block_stop","index":1}`,
		`{"type":"message_delta","delta":{"stop_reason":"tool_use"}}`,
		`{"type":"message_stop"}`,
	}
	srv := newAnthropicServer(t, "/v1/messages", func(t *testing.T, _ map[string]interface{}, w http.ResponseWriter) {
		w.Header().Set("Content-Type", "text/event-stream")
		for _, event := range events {
			_, _ = io.WriteString(w, "data: "+event+"\n\n")
		}
	})
	defer srv.Close()
	apiKey := "test-key"
	config := &ChatConfig{}
	err := newAnthropicForTest(srv.URL).ChatStreamlyWithSender(t.Context(), "claude", []Message{{Role: "user", Content: "lookup"}}, &APIConfig{ApiKey: &apiKey}, config, nil, func(text, _ *string) error {
		return nil
	})
	if err != nil {
		t.Fatalf("ChatStreamlyWithSender: %v", err)
	}
	if config.ToolCallsResult == nil || len(*config.ToolCallsResult) != 1 {
		t.Fatalf("tool calls=%v, want one", config.ToolCallsResult)
	}
	fn, _ := (*config.ToolCallsResult)[0]["function"].(map[string]interface{})
	args, _ := fn["arguments"].(string)
	if !strings.Contains(args, largeIntegerLiteral) {
		t.Errorf("arguments=%s, want literal %s preserved", args, largeIntegerLiteral)
	}
}

func TestAnthropicRequestPreservesLargeIntegerToolArgs(t *testing.T) {
	withSSRFBypass(t)
	// The handler runs on its own goroutine; the channel read below is what
	// establishes the happens-before edge the race detector requires.
	bodyCh := make(chan []byte, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read body: %v", err)
		}
		bodyCh <- raw
		_, _ = w.Write([]byte(`{"content":[{"type":"text","text":"ok"}],"usage":{"input_tokens":1,"output_tokens":1}}`))
	}))
	defer srv.Close()
	apiKey := "test-key"
	_, err := newAnthropicForTest(srv.URL).ChatWithMessages(
		t.Context(),
		"claude-sonnet-4-5-20250929",
		[]Message{{Role: "assistant", ToolCalls: []map[string]interface{}{
			{"id": "call_1", "type": "function", "function": map[string]interface{}{"name": "lookup", "arguments": `{"record_id":` + largeIntegerLiteral + `}`}},
		}}},
		&APIConfig{ApiKey: &apiKey},
		&ChatConfig{},
		&common.ModelUsage{},
	)
	if err != nil {
		t.Fatalf("ChatWithMessages: %v", err)
	}
	rawBody := <-bodyCh
	if !strings.Contains(string(rawBody), largeIntegerLiteral) {
		t.Errorf("request body=%s, want literal %s preserved", rawBody, largeIntegerLiteral)
	}
}

func TestDecodeToolInputRejectsTrailingData(t *testing.T) {
	var input map[string]any
	err := decodeToolInput(`{"amount":1}{"amount":100}`, &input)
	if err == nil {
		t.Fatalf("decodeToolInput(%q) accepted trailing JSON value, input=%v", `{"amount":1}{"amount":100}`, input)
	}
	if err := decodeToolInput(`{"amount":1} garbage`, &input); err == nil {
		t.Fatalf("decodeToolInput accepted trailing garbage")
	}
	if err := decodeToolInput(`{"amount":1}`, &input); err != nil {
		t.Fatalf("decodeToolInput rejected clean input: %v", err)
	}
}

func TestAnthropicChatRejectsTrailingDataAfterResponse(t *testing.T) {
	withSSRFBypass(t)
	// A complete trailing JSON value walks the err==nil branch of the second
	// decode and must still be rejected; malformed trailing bytes fail inside
	// the decode itself, so both shapes below assert rejection only.
	srv := newAnthropicServer(t, "/v1/messages", func(t *testing.T, _ map[string]interface{}, w http.ResponseWriter) {
		_, _ = w.Write([]byte(`{"content":[{"type":"text","text":"ok"}],"usage":{"input_tokens":1,"output_tokens":1}} {"dup":true}`))
	})
	defer srv.Close()
	apiKey := "test-key"
	_, err := newAnthropicForTest(srv.URL).ChatWithMessages(
		t.Context(),
		"claude-sonnet-4-5-20250929",
		[]Message{{Role: "user", Content: "hi"}},
		&APIConfig{ApiKey: &apiKey},
		&ChatConfig{},
		&common.ModelUsage{},
	)
	if err == nil || !strings.Contains(err.Error(), "trailing data") {
		t.Fatalf("ChatWithMessages error=%v, want trailing-data rejection", err)
	}
	srv2 := newAnthropicServer(t, "/v1/messages", func(t *testing.T, _ map[string]interface{}, w http.ResponseWriter) {
		_, _ = w.Write([]byte(`{"content":[{"type":"text","text":"ok"}],"usage":{"input_tokens":1,"output_tokens":1}} trailing-garbage`))
	})
	defer srv2.Close()
	if _, err := newAnthropicForTest(srv2.URL).ChatWithMessages(
		t.Context(),
		"claude-sonnet-4-5-20250929",
		[]Message{{Role: "user", Content: "hi"}},
		&APIConfig{ApiKey: &apiKey},
		&ChatConfig{},
		&common.ModelUsage{},
	); err == nil {
		t.Fatalf("ChatWithMessages accepted malformed trailing bytes")
	}
}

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
	"io"
	"net/http"
	"net/http/httptest"
	"ragflow/internal/common"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

func newOllamaForListModelsTest(baseURL string) *OllamaModel {
	return NewOllamaModel(map[string]string{"default": baseURL}, URLSuffix{Models: "api/tags"})
}

func newOllamaForChatTest(baseURL string) *OllamaModel {
	return NewOllamaModel(map[string]string{"default": baseURL}, URLSuffix{Chat: "api/chat", AsyncChat: "api/chat"})
}

func newOllamaForDecisionTest(baseURL string) *OllamaModel {
	return NewOllamaModel(map[string]string{"default": baseURL}, URLSuffix{})
}

func ollamaMultimodalTestMessages() []Message {
	return []Message{{Role: "user", Content: []interface{}{
		map[string]interface{}{"type": "text", "text": "describe"},
		map[string]interface{}{"type": "image_url", "image_url": map[string]interface{}{"url": "data:image/png;base64,aGVsbG8="}},
		map[string]interface{}{"type": "text", "text": "carefully"},
		map[string]interface{}{"type": "image_url", "image_url": map[string]interface{}{"url": "cmF3LWltYWdl"}},
		map[string]interface{}{"type": "image_url", "image_url": map[string]interface{}{"url": "https://example.com/cat.png"}},
	}}}
}

func assertOllamaMultimodalRequest(t *testing.T, body map[string]interface{}, stream bool) {
	t.Helper()
	if body["stream"] != stream {
		t.Errorf("stream=%v, want %v", body["stream"], stream)
	}
	messages, ok := body["messages"].([]interface{})
	if !ok || len(messages) != 1 {
		t.Errorf("messages=%v, want one message", body["messages"])
		return
	}
	message, ok := messages[0].(map[string]interface{})
	if !ok {
		t.Errorf("message=%v, want object", messages[0])
		return
	}
	if message["content"] != "describe\ncarefully" {
		t.Errorf("content=%v, want joined text parts", message["content"])
	}
	images, ok := message["images"].([]interface{})
	if !ok {
		t.Errorf("images=%v, want array", message["images"])
		return
	}
	want := []string{"aGVsbG8=", "cmF3LWltYWdl", "https://example.com/cat.png"}
	if len(images) != len(want) {
		t.Errorf("images=%v, want %v", images, want)
		return
	}
	for i, expected := range want {
		if images[i] != expected {
			t.Errorf("images[%d]=%v, want %q", i, images[i], expected)
		}
	}
}

func TestOllamaChatMapsMultimodalImages(t *testing.T) {
	withSSRFBypass(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]interface{}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode request: %v", err)
			http.Error(w, "invalid request", http.StatusBadRequest)
			return
		}
		assertOllamaMultimodalRequest(t, body, false)
		_, _ = io.WriteString(w, `{"message":{"content":"ok","thinking":""}}`)
	}))
	defer srv.Close()

	response, err := newOllamaForChatTest(srv.URL).ChatWithMessages(
		t.Context(),
		"llava",
		ollamaMultimodalTestMessages(),
		&APIConfig{},
		&ChatConfig{},
		&common.ModelUsage{},
	)
	if err != nil {
		t.Fatalf("ChatWithMessages: %v", err)
	}
	if response.Answer == nil || *response.Answer != "ok" {
		t.Fatalf("answer=%v, want ok", response.Answer)
	}
}

func TestOllamaStreamingChatMapsMultimodalImages(t *testing.T) {
	withSSRFBypass(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]interface{}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode request: %v", err)
			http.Error(w, "invalid request", http.StatusBadRequest)
			return
		}
		assertOllamaMultimodalRequest(t, body, true)
		_, _ = io.WriteString(w, "{\"message\":{\"content\":\"ok\"},\"done\":false}\n{\"done\":true}\n")
	}))
	defer srv.Close()

	err := newOllamaForChatTest(srv.URL).ChatStreamlyWithSender(
		t.Context(),
		"llava",
		ollamaMultimodalTestMessages(),
		&APIConfig{},
		&ChatConfig{},
		&common.ModelUsage{},
		func(*string, *string) error { return nil },
	)
	if err != nil {
		t.Fatalf("ChatStreamlyWithSender: %v", err)
	}
}

func TestOllamaChatSendsToolCallArgumentsAsObject(t *testing.T) {
	withSSRFBypass(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]interface{}
		decoder := json.NewDecoder(r.Body)
		decoder.UseNumber()
		if err := decoder.Decode(&body); err != nil {
			t.Errorf("decode request: %v", err)
			http.Error(w, "invalid request", http.StatusBadRequest)
			return
		}
		assertOllamaToolCallArgumentsAreObjects(t, body)
		_, _ = io.WriteString(w, `{"message":{"content":"ok","thinking":""}}`)
	}))
	defer srv.Close()

	response, err := newOllamaForChatTest(srv.URL).ChatWithMessages(
		t.Context(),
		"llama3",
		ollamaToolCallTestMessages(),
		&APIConfig{},
		&ChatConfig{},
		&common.ModelUsage{},
	)
	if err != nil {
		t.Fatalf("ChatWithMessages: %v", err)
	}
	if response.Answer == nil || *response.Answer != "ok" {
		t.Fatalf("answer=%v, want ok", response.Answer)
	}
}

func TestOllamaStreamingChatSendsToolCallArgumentsAsObject(t *testing.T) {
	withSSRFBypass(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]interface{}
		decoder := json.NewDecoder(r.Body)
		decoder.UseNumber()
		if err := decoder.Decode(&body); err != nil {
			t.Errorf("decode request: %v", err)
			http.Error(w, "invalid request", http.StatusBadRequest)
			return
		}
		assertOllamaToolCallArgumentsAreObjects(t, body)
		_, _ = io.WriteString(w, "{\"message\":{\"content\":\"ok\"},\"done\":false}\n{\"done\":true}\n")
	}))
	defer srv.Close()

	err := newOllamaForChatTest(srv.URL).ChatStreamlyWithSender(
		t.Context(),
		"llama3",
		ollamaToolCallTestMessages(),
		&APIConfig{},
		&ChatConfig{},
		&common.ModelUsage{},
		func(*string, *string) error { return nil },
	)
	if err != nil {
		t.Fatalf("ChatStreamlyWithSender: %v", err)
	}
}

// ollamaToolCallTestMessages builds a multi-turn history whose assistant
// message carries tool_calls with OpenAI-style string arguments, the shape
// appendToolResults leaves in history for the next request.
func ollamaToolCallTestMessages() []Message {
	return []Message{
		{Role: "user", Content: "What is the weather in Paris?"},
		{
			Role:    "assistant",
			Content: nil,
			ToolCalls: []map[string]any{
				{
					"id":   "call_123",
					"type": "function",
					"function": map[string]any{
						"name":      "get_weather",
						"arguments": `{"location":"Paris","id":9007199254740993}`,
					},
				},
			},
		},
		{Role: "tool", Content: "Sunny, 18C", ToolCallID: "call_123"},
		{Role: "user", Content: "Thanks"},
	}
}

// assertOllamaToolCallArgumentsAreObjects verifies that every assistant
// tool_call in the request payload carries function.arguments as a JSON
// object (Ollama format), not a JSON string (OpenAI format).
func assertOllamaToolCallArgumentsAreObjects(t *testing.T, body map[string]interface{}) {
	t.Helper()
	messages, ok := body["messages"].([]interface{})
	if !ok {
		t.Errorf("messages=%v, want array", body["messages"])
		return
	}
	var found bool
	for _, m := range messages {
		msg, ok := m.(map[string]interface{})
		if !ok || msg["role"] != "assistant" {
			continue
		}
		calls, ok := msg["tool_calls"].([]interface{})
		if !ok || len(calls) == 0 {
			continue
		}
		found = true
		for _, c := range calls {
			call, ok := c.(map[string]interface{})
			if !ok {
				t.Errorf("tool_call=%v, want object", c)
				return
			}
			fn, ok := call["function"].(map[string]interface{})
			if !ok {
				t.Errorf("function=%v, want object", call["function"])
				return
			}
			args, ok := fn["arguments"].(map[string]interface{})
			if !ok {
				t.Errorf("arguments=%v (%T), want JSON object", fn["arguments"], fn["arguments"])
				return
			}
			if args["location"] != "Paris" {
				t.Errorf("arguments[location]=%v, want Paris", args["location"])
			}
			if args["id"] != json.Number("9007199254740993") {
				t.Errorf("arguments[id]=%v, want 9007199254740993", args["id"])
			}
		}
	}
	if !found {
		t.Error("no assistant message with tool_calls in request payload")
	}
}

// TestOllamaBuildMessagesDoesNotMutateToolCallArguments asserts that
// buildOllamaMessages leaves the caller's messages slice untouched: the
// assistant tool_calls arguments must still be a JSON string (the form
// appendToolResults and OpenAI-compatible providers expect on the wire) after
// the Ollama request path has converted its own copy to objects. This is the
// load-bearing part of the implementation, so it is covered as a property
// test rather than only in prose.
func TestOllamaBuildMessagesDoesNotMutateToolCallArguments(t *testing.T) {
	withSSRFBypass(t)
	messages := ollamaToolCallTestMessages()
	original := messages[1].ToolCalls[0]["function"].(map[string]any)["arguments"].(string)

	_ = buildOllamaMessages(messages)

	got, ok := messages[1].ToolCalls[0]["function"].(map[string]any)["arguments"].(string)
	if !ok {
		t.Fatalf("input arguments type=%T, want string (must not be mutated)",
			messages[1].ToolCalls[0]["function"].(map[string]any)["arguments"])
	}
	if got != original {
		t.Fatalf("input arguments=%q, want %q (must not be mutated)", got, original)
	}
}

// TestOllamaNormalizesMalformedToolCallArguments verifies that empty,
// whitespace-only, and unparseable string arguments are normalised to an empty
// JSON object rather than left as strings. Ollama rejects the whole /api/chat
// request when arguments is not an object, so leaving these as strings would
// reproduce the 400 the request-path conversion was meant to close.
func TestOllamaNormalizesMalformedToolCallArguments(t *testing.T) {
	withSSRFBypass(t)
	messages := []Message{
		{Role: "user", Content: "run the tools"},
		{
			Role:    "assistant",
			Content: nil,
			ToolCalls: []map[string]any{
				{"id": "call_empty", "type": "function", "function": map[string]any{"name": "a", "arguments": ""}},
				{"id": "call_ws", "type": "function", "function": map[string]any{"name": "b", "arguments": "   "}},
				{"id": "call_bad", "type": "function", "function": map[string]any{"name": "c", "arguments": "{not json"}},
				{"id": "call_arr", "type": "function", "function": map[string]any{"name": "d", "arguments": "[1,2]"}},
				{"id": "call_scalar", "type": "function", "function": map[string]any{"name": "e", "arguments": "123"}},
				{"id": "call_null", "type": "function", "function": map[string]any{"name": "g", "arguments": "null"}},
				{"id": "call_trailing", "type": "function", "function": map[string]any{"name": "h", "arguments": "{} {}"}},
				{"id": "call_obj", "type": "function", "function": map[string]any{"name": "f", "arguments": `{"x":1}`}},
			},
		},
	}

	apiMessages := buildOllamaMessages(messages)
	assistant := apiMessages[1]
	calls, ok := assistant["tool_calls"].([]map[string]any)
	if !ok {
		t.Fatalf("tool_calls=%T, want []map[string]any", assistant["tool_calls"])
	}
	want := map[string]any{}
	for i, call := range calls {
		fn, ok := call["function"].(map[string]any)
		if !ok {
			t.Fatalf("call[%d].function=%T, want map", i, call["function"])
		}
		args, ok := fn["arguments"].(map[string]any)
		if !ok {
			t.Errorf("call[%d] arguments=%v (%T), want JSON object", i, fn["arguments"], fn["arguments"])
			continue
		}
		if call["id"] == "call_obj" {
			if args["x"] != json.Number("1") {
				t.Errorf("call[%d] arguments=%v, want {\"x\":1}", i, args)
			}
			continue
		}
		if !reflect.DeepEqual(args, want) {
			t.Errorf("call[%d] (id=%v) arguments=%v, want empty object {}", i, call["id"], args)
		}
	}
}

func TestOllamaThinkingPayloadTriState(t *testing.T) {
	withSSRFBypass(t)
	for _, tc := range []struct {
		name string
		cfg  *ChatConfig
		want any
	}{
		{name: "nil omitted"},
		{name: "false", cfg: &ChatConfig{Thinking: boolPointer(false)}, want: false},
		{name: "true", cfg: &ChatConfig{Thinking: boolPointer(true)}, want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var body map[string]interface{}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Errorf("decode request: %v", err)
				}
				_, _ = io.WriteString(w, `{"message":{"content":"ok","thinking":""}}`)
			}))
			defer srv.Close()

			if _, err := newOllamaForChatTest(srv.URL).ChatWithMessages(t.Context(), "llava", []Message{{Role: "user", Content: "hello"}}, &APIConfig{}, tc.cfg, nil); err != nil {
				t.Fatalf("ChatWithMessages: %v", err)
			}
			got, exists := body["think"]
			if tc.want == nil {
				if exists {
					t.Fatalf("think=%v, want omitted", got)
				}
				return
			}
			if !exists || got != tc.want {
				t.Fatalf("think=%v, want %v", got, tc.want)
			}
			if options, exists := body["options"]; exists {
				if optionsMap, ok := options.(map[string]interface{}); ok {
					if _, nested := optionsMap["think"]; nested {
						t.Fatal("think must not be nested in options")
					}
				}
			}
		})
	}
}

func TestOllamaThinkingOverridesEffortOnlyForGPTOSS(t *testing.T) {
	withSSRFBypass(t)
	for _, tc := range []struct {
		name, model string
		want        any
	}{
		{name: "gpt-oss uses effort", model: "gpt-oss:20b", want: "high"},
		{name: "other model keeps thinking", model: "llava", want: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var body map[string]interface{}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Errorf("decode request: %v", err)
				}
				_, _ = io.WriteString(w, `{"message":{"content":"ok","thinking":""}}`)
			}))
			defer srv.Close()
			thinking := false
			effort := "high"
			if _, err := newOllamaForChatTest(srv.URL).ChatWithMessages(t.Context(), tc.model, []Message{{Role: "user", Content: "hello"}}, &APIConfig{}, &ChatConfig{Thinking: &thinking, Effort: &effort}, nil); err != nil {
				t.Fatalf("ChatWithMessages: %v", err)
			}
			if got := body["think"]; got != tc.want {
				t.Fatalf("think=%v, want %v", got, tc.want)
			}
		})
	}
}

func TestOllamaListModels(t *testing.T) {
	withSSRFBypass(t)
	ctx := t.Context()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("method=%s, want GET", r.Method)
		}
		if r.URL.Path != "/api/tags" {
			t.Errorf("path=%s, want /api/tags", r.URL.Path)
		}
		// Ollama's /api/tags response shape (name + model fields).
		_, _ = io.WriteString(w, `{"models":[{"name":"llama3:latest","model":"llama3:latest"},{"name":"qwen3:8b","model":"qwen3:8b"}]}`)
	}))
	defer srv.Close()

	models, err := newOllamaForListModelsTest(srv.URL).ListModels(ctx, &APIConfig{})
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if len(models) != 2 {
		t.Fatalf("len(models)=%d, want 2", len(models))
	}
	if models[0].Name != "llama3:latest" || models[1].Name != "qwen3:8b" {
		t.Fatalf("names=%v, want [llama3:latest qwen3:8b]", []string{models[0].Name, models[1].Name})
	}
}

func TestOllamaDiscoveryProtectsAPIKey(t *testing.T) {
	const key = "test-key"
	for _, tc := range []struct {
		name, endpoint, redirect, apiKey, wantError string
		wantCalls                                   int
	}{
		{"remote HTTP", "http://models.example", "", key, "HTTPS", 0},
		{"HTTPS", "https://models.example", "", key, "", 1},
		{"downgrade", "https://models.example", "http://models.example/api/tags", key, "refusing redirect", 1},
		{"uppercase localhost", "http://LOCALHOST:11434", "", key, "HTTPS", 0},
		{"mixed case localhost", "http://LocalHost", "", key, "HTTPS", 0},
		{"case change redirect", "http://localhost:11434", "http://LOCALHOST:11434/next", key, "HTTPS", 1},
		{"port change", "http://localhost", "http://localhost:81/next", key, "refusing redirect", 1},
		{"localhost redirect", "http://localhost", "/next", key, "", 2},
		{"IPv4 loopback", "http://127.0.0.2", "", key, "", 1},
		{"IPv6 loopback", "http://[::1]", "", key, "", 1},
		{"HTTPS case change", "https://localhost", "https://LocalHost/next", key, "", 2},
		{"anonymous HTTP", "http://LOCALHOST", "/next", "  ", "", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			driver := newOllamaForListModelsTest(tc.endpoint)
			calls := 0
			client := &http.Client{Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
				calls++
				if !strings.HasPrefix(tc.endpoint, req.URL.Scheme+"://") {
					t.Errorf("unexpected discovery scheme %q", req.URL.Scheme)
				}
				var wantAuth []string
				if tc.apiKey == key {
					wantAuth = []string{"Bearer test-key"}
				}
				if got := req.Header.Values("Authorization"); !reflect.DeepEqual(got, wantAuth) {
					t.Errorf("Authorization=%q, want %q", got, wantAuth)
				}
				if tc.redirect != "" && calls == 1 {
					return &http.Response{StatusCode: http.StatusFound, Header: http.Header{"Location": {tc.redirect}}, Body: http.NoBody}, nil
				}
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"models":[{"name":"llama3"}]}`))}, nil
			})}
			driver.baseModel.httpClient = client
			err := driver.CheckConnection(t.Context(), &APIConfig{ApiKey: &tc.apiKey})
			if driver.baseModel.httpClient != client || client.CheckRedirect != nil {
				t.Error("discovery changed the shared client")
			}
			if calls != tc.wantCalls || (tc.wantError == "" && err != nil) || (tc.wantError != "" && (err == nil || !strings.Contains(err.Error(), tc.wantError))) {
				t.Fatalf("calls=%d, err=%v; want %d calls and error substring %q", calls, err, tc.wantCalls, tc.wantError)
			}
		})
	}
}

func TestOllamaDiscoveryAuthorization(t *testing.T) {
	withSSRFBypass(t)
	for _, tc := range []struct {
		name            string
		apiKey          string
		checkConnection bool
		wantAuth        []string
	}{
		{"ListModels with key", "test-key", false, []string{"Bearer test-key"}},
		{"ListModels with whitespace key", "   ", false, nil},
		{"CheckConnection with key", "test-key", true, []string{"Bearer test-key"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			var requests [][]string
			mux := http.NewServeMux()
			mux.HandleFunc("GET /api/tags", func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				requests = append(requests, r.Header.Values("Authorization"))
				mu.Unlock()
				_, _ = io.WriteString(w, `{"models":[{"name":"llama3:latest"}]}`)
			})
			srv := httptest.NewServer(mux)
			defer srv.Close()

			driver := newOllamaForListModelsTest(srv.URL)
			config := &APIConfig{ApiKey: &tc.apiKey}
			if tc.checkConnection {
				if err := driver.CheckConnection(t.Context(), config); err != nil {
					t.Fatalf("CheckConnection: %v", err)
				}
			} else {
				models, err := driver.ListModels(t.Context(), config)
				if err != nil {
					t.Fatalf("ListModels: %v", err)
				}
				if len(models) != 1 || models[0].Name != "llama3:latest" {
					t.Fatalf("models=%v, want only llama3:latest", models)
				}
			}

			mu.Lock()
			defer mu.Unlock()
			if len(requests) != 1 {
				t.Fatalf("got %d requests to /api/tags, want 1", len(requests))
			}
			if got := requests[0]; !reflect.DeepEqual(got, tc.wantAuth) {
				t.Errorf("Authorization=%q, want %q", got, tc.wantAuth)
			}
		})
	}
}

func TestOllamaListModelsFallsBackToModelField(t *testing.T) {
	withSSRFBypass(t)
	ctx := t.Context()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Some entries may carry only the "model" field; it should be used as the name.
		_, _ = io.WriteString(w, `{"models":[{"model":"phi3:mini"},{"name":""},{"name":"  "}]}`)
	}))
	defer srv.Close()

	models, err := newOllamaForListModelsTest(srv.URL).ListModels(ctx, &APIConfig{})
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if len(models) != 1 {
		t.Fatalf("len(models)=%d, want 1 (blank names skipped)", len(models))
	}
	if models[0].Name != "phi3:mini" {
		t.Fatalf("Name=%q, want phi3:mini", models[0].Name)
	}
}

func TestOllamaListModelsRejectsHTTPError(t *testing.T) {
	withSSRFBypass(t)
	ctx := t.Context()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, `boom`)
	}))
	defer srv.Close()

	if _, err := newOllamaForListModelsTest(srv.URL).ListModels(ctx, &APIConfig{}); err == nil {
		t.Fatal("ListModels: expected error for HTTP 500, got nil")
	}
}

func TestOllamaListModelsRequiresBaseURL(t *testing.T) {
	withSSRFBypass(t)
	ctx := t.Context()
	m := NewOllamaModel(map[string]string{}, URLSuffix{Models: "api/tags"})
	if _, err := m.ListModels(ctx, &APIConfig{}); err == nil {
		t.Fatal("ListModels: expected error for missing base URL, got nil")
	}
}

func TestOllamaDecide(t *testing.T) {
	withSSRFBypass(t)
	for _, tc := range []struct {
		name       string
		pathSuffix string
		apiKey     string
	}{
		{"bare base URL without key", "", ""},
		{"v1 base URL with key", "/v1", "ollama-secret"},
		{"full systemone path", "/v1/systemone", ""},
		{"trailing slash path", "/v1/systemone/", "key-123"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/v1/systemone" {
					t.Errorf("path=%s, want /v1/systemone", r.URL.Path)
				}
				if tc.apiKey != "" {
					if auth := r.Header.Get("Authorization"); auth != "Bearer "+tc.apiKey {
						t.Errorf("Authorization=%q, want %q", auth, "Bearer "+tc.apiKey)
					}
				} else {
					if auth := r.Header.Get("Authorization"); auth != "" {
						t.Errorf("Authorization=%q, want empty for local Ollama without key", auth)
					}
				}

				var req map[string]any
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					t.Fatalf("failed to decode request: %v", err)
				}
				if req["model"] != "nimble" {
					t.Errorf("model=%v, want nimble", req["model"])
				}
				if req["state"] != "User requesting refund" {
					t.Errorf("state=%v, want User requesting refund", req["state"])
				}
				questions, ok := req["questions"].(map[string]any)
				if !ok || len(questions) != 1 {
					t.Fatalf("questions=%v, want 1 question", req["questions"])
				}
				q, ok := questions["is_refund"].(map[string]any)
				if !ok || q["type"] != "noul" || q["instructions"] != "Is a refund requested?" {
					t.Errorf("question is_refund=%v, want noul type with instructions", q)
				}

				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{
					"model": "nimble",
					"answers": {
						"is_refund": {"type": "noul", "noul": 0.98}
					},
					"usage": {
						"input_tokens": 42,
						"output_tokens": 1
					}
				}`)
			}))
			defer srv.Close()

			modelName := "nimble"
			var apiCfg APIConfig
			if tc.apiKey != "" {
				apiCfg.ApiKey = &tc.apiKey
			}
			var usage common.ModelUsage
			resp, err := newOllamaForDecisionTest(srv.URL+tc.pathSuffix).Decide(
				t.Context(),
				&modelName,
				&DecideRequest{
					State: "User requesting refund",
					Questions: map[string]Question{
						"is_refund": Noul{Instructions: "Is a refund requested?"},
					},
				},
				&apiCfg,
				&usage,
			)
			if err != nil {
				t.Fatalf("Decide: %v", err)
			}
			if resp == nil || len(resp.Answers) != 1 {
				t.Fatalf("unexpected response: %+v", resp)
			}
			ans, ok := resp.Answers["is_refund"]
			if !ok || ans.Type != "noul" || ans.Noul == nil || *ans.Noul != 0.98 {
				t.Fatalf("ans=%+v, want noul=0.98", ans)
			}
			if resp.Usage.InputTokens != 42 || resp.Usage.OutputTokens != 1 {
				t.Errorf("usage=%+v, want 42 input, 1 output", resp.Usage)
			}
		})
	}
}

func TestOllamaDecideChoiceAndScore(t *testing.T) {
	withSSRFBypass(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/systemone" {
			t.Errorf("path=%s, want /v1/systemone", r.URL.Path)
		}

		var req struct {
			Model     string         `json:"model"`
			State     map[string]any `json:"state"`
			Questions map[string]any `json:"questions"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if req.Model != "nimble" {
			t.Errorf("model=%v, want nimble", req.Model)
		}

		qMap := req.Questions
		labelQ, _ := qMap["label"].(map[string]any)
		if labelQ["type"] != "choice" {
			t.Errorf("label.type=%v, want choice", labelQ["type"])
		}
		urgencyQ, _ := qMap["urgency"].(map[string]any)
		if urgencyQ["type"] != "score" {
			t.Errorf("urgency.type=%v, want score", urgencyQ["type"])
		}

		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{
			"model": "nimble",
			"answers": {
				"label": {
					"type": "choice",
					"choice": "billing",
					"probabilities": {"billing": 0.92, "tech": 0.08},
					"confidence": 0.85
				},
				"urgency": {
					"type": "score",
					"score": 1.4,
					"legend": {"0": "Routine", "1": "Soon", "2": "Immediate"},
					"probabilities": {"0": 0.1, "1": 0.4, "2": 0.5},
					"confidence": 0.75
				}
			},
			"usage": {"input_tokens": 80, "output_tokens": 2}
		}`)
	}))
	defer srv.Close()

	modelName := "nimble"
	resp, err := newOllamaForDecisionTest(srv.URL).Decide(
		t.Context(),
		&modelName,
		&DecideRequest{
			State: map[string]any{"ticket": "Payment charged twice"},
			Questions: map[string]Question{
				"label": Choice{
					Instructions: "Which department?",
					Criteria:     map[string]string{"billing": "Billing", "tech": "Tech support"},
				},
				"urgency": Score{
					Instructions: "How urgent?",
					Criteria:     []string{"Routine", "Soon", "Immediate"},
				},
			},
		},
		&APIConfig{},
		nil,
	)
	if err != nil {
		t.Fatalf("Decide choice and score: %v", err)
	}

	labelAns := resp.Answers["label"]
	if labelAns.Type != "choice" {
		t.Errorf("label answer=%+v, want type=choice", labelAns)
	}

	urgencyAns := resp.Answers["urgency"]
	if urgencyAns.Type != "score" {
		t.Errorf("urgency answer=%+v, want type=score", urgencyAns)
	}
}

func TestOllamaDecideImages(t *testing.T) {
	withSSRFBypass(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Model     string         `json:"model"`
			State     string         `json:"state"`
			Images    []string       `json:"images"`
			Questions map[string]any `json:"questions"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if req.Model != "clef" {
			t.Errorf("model=%v, want clef", req.Model)
		}
		if len(req.Images) != 1 || req.Images[0] != "base64-image-data" {
			t.Errorf("images=%v, want [base64-image-data]", req.Images)
		}

		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{
			"model": "clef",
			"answers": {
				"is_receipt": {"type": "noul", "noul": 0.99}
			},
			"usage": {"input_tokens": 150, "output_tokens": 1}
		}`)
	}))
	defer srv.Close()

	modelName := "clef"
	resp, err := newOllamaForDecisionTest(srv.URL).Decide(
		t.Context(),
		&modelName,
		&DecideRequest{
			State: map[string]any{
				"state":  "A photo of a document",
				"images": []string{"base64-image-data"},
			},
			Questions: map[string]Question{
				"is_receipt": Noul{Instructions: "Is this a receipt?"},
			},
		},
		&APIConfig{},
		nil,
	)
	if err != nil {
		t.Fatalf("Decide images: %v", err)
	}
	if resp.Answers["is_receipt"].Noul == nil || *resp.Answers["is_receipt"].Noul != 0.99 {
		t.Errorf("is_receipt ans=%+v", resp.Answers["is_receipt"])
	}
}

func TestOllamaDecideValidation(t *testing.T) {
	withSSRFBypass(t)
	model := newOllamaForDecisionTest("http://unused")
	name := "nimble"

	// Missing model name
	if _, err := model.Decide(t.Context(), nil, &DecideRequest{
		Questions: map[string]Question{"q": Noul{Instructions: "test"}},
	}, &APIConfig{}, nil); err == nil {
		t.Error("expected error for nil model name")
	}
	emptyName := "  "
	if _, err := model.Decide(t.Context(), &emptyName, &DecideRequest{
		Questions: map[string]Question{"q": Noul{Instructions: "test"}},
	}, &APIConfig{}, nil); err == nil {
		t.Error("expected error for whitespace model name")
	}

	// Nil request
	if _, err := model.Decide(t.Context(), &name, nil, &APIConfig{}, nil); err == nil {
		t.Error("expected error for nil request")
	}

	// 0 questions
	if _, err := model.Decide(t.Context(), &name, &DecideRequest{
		Questions: map[string]Question{},
	}, &APIConfig{}, nil); err == nil {
		t.Error("expected error for empty questions")
	}

	// Exceeding 64 questions
	manyQuestions := make(map[string]Question, 65)
	for i := 0; i < 65; i++ {
		manyQuestions[fmt.Sprintf("q_%d", i)] = Noul{Instructions: "test"}
	}
	if _, err := model.Decide(t.Context(), &name, &DecideRequest{
		Questions: manyQuestions,
	}, &APIConfig{}, nil); err == nil {
		t.Error("expected error for >64 questions")
	}

	// Empty question ID
	if _, err := model.Decide(t.Context(), &name, &DecideRequest{
		Questions: map[string]Question{" ": Noul{Instructions: "test"}},
	}, &APIConfig{}, nil); err == nil {
		t.Error("expected error for blank question ID")
	}

	// Nil question
	if _, err := model.Decide(t.Context(), &name, &DecideRequest{
		Questions: map[string]Question{"q": nil},
	}, &APIConfig{}, nil); err == nil {
		t.Error("expected error for nil question")
	}

	// Missing base URL
	mNoURL := NewOllamaModel(map[string]string{}, URLSuffix{})
	if _, err := mNoURL.Decide(t.Context(), &name, &DecideRequest{
		Questions: map[string]Question{"q": Noul{Instructions: "test"}},
	}, &APIConfig{}, nil); err == nil {
		t.Error("expected error for missing base URL")
	}
}

func TestOllamaDecideRejectsHTTPError(t *testing.T) {
	withSSRFBypass(t)
	for _, status := range []int{http.StatusBadRequest, http.StatusUnauthorized, http.StatusNotFound, http.StatusInternalServerError} {
		t.Run(fmt.Sprintf("status_%d", status), func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(status)
				_, _ = io.WriteString(w, `{"error":"failed"}`)
			}))
			defer srv.Close()

			name := "nimble"
			_, err := newOllamaForDecisionTest(srv.URL).Decide(t.Context(), &name, &DecideRequest{
				Questions: map[string]Question{"q": Noul{Instructions: "test"}},
			}, &APIConfig{}, nil)
			if err == nil {
				t.Fatalf("expected error for status %d, got nil", status)
			}
		})
	}
}

func TestOllamaDecideUpstreamError(t *testing.T) {
	withSSRFBypass(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"error": "model 'nonexistent' not found"}`)
	}))
	defer srv.Close()

	name := "nonexistent"
	_, err := newOllamaForDecisionTest(srv.URL).Decide(t.Context(), &name, &DecideRequest{
		Questions: map[string]Question{"q": Noul{Instructions: "test"}},
	}, &APIConfig{}, nil)
	if err == nil {
		t.Fatal("expected error for upstream error payload, got nil")
	}
	if !strings.Contains(err.Error(), "nonexistent") {
		t.Fatalf("error=%v, want nonexistent mentioned", err)
	}
}

func TestOllamaDecideInvalidProbability(t *testing.T) {
	withSSRFBypass(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"model":"nimble","answers":{"q":{"type":"noul","noul":1.5}}}`)
	}))
	defer srv.Close()

	name := "nimble"
	_, err := newOllamaForDecisionTest(srv.URL).Decide(t.Context(), &name, &DecideRequest{
		Questions: map[string]Question{"q": Noul{Instructions: "test"}},
	}, &APIConfig{}, nil)
	if err == nil {
		t.Fatal("expected error for noul probability > 1, got nil")
	}
}

func TestOllamaDecideEmptyAnswers(t *testing.T) {
	withSSRFBypass(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"model":"nimble","answers":{}}`)
	}))
	defer srv.Close()

	name := "nimble"
	_, err := newOllamaForDecisionTest(srv.URL).Decide(t.Context(), &name, &DecideRequest{
		Questions: map[string]Question{"q": Noul{Instructions: "test"}},
	}, &APIConfig{}, nil)
	if err == nil {
		t.Fatal("expected error for empty answers map, got nil")
	}
}

func TestOllamaDecideDeadline(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	defer srv.Close()

	name := "nimble"
	ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()

	_, err := newOllamaForDecisionTest(srv.URL).Decide(ctx, &name, &DecideRequest{
		Questions: map[string]Question{"q": Noul{Instructions: "test"}},
	}, &APIConfig{}, nil)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Decide = %v; want deadline exceeded", err)
	}
}

func TestOllamaChatPreservesToolCalls(t *testing.T) {
	withSSRFBypass(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"model":"qwen3.5:9b","message":{"content":"","thinking":"reasoning","tool_calls":[{"function":{"name":"query_summary","arguments":{"monthFrom":"1","monthTo":"10"}}}]},"done":true}`)
	}))
	defer srv.Close()

	response, err := newOllamaForChatTest(srv.URL).ChatWithMessages(
		t.Context(),
		"qwen3.5:9b",
		[]Message{{Role: "user", Content: "test"}},
		&APIConfig{},
		&ChatConfig{},
		&common.ModelUsage{},
	)
	if err != nil {
		t.Fatalf("ChatWithMessages: %v", err)
	}
	if len(response.ToolCalls) != 1 {
		t.Fatalf("len(ToolCalls)=%d, want 1", len(response.ToolCalls))
	}
	fn, ok := response.ToolCalls[0]["function"].(map[string]interface{})
	if !ok {
		t.Fatalf("function=%v, want map", response.ToolCalls[0]["function"])
	}
	if fn["name"] != "query_summary" {
		t.Errorf("name=%v, want query_summary", fn["name"])
	}
	args, _ := fn["arguments"].(string)
	var parsed map[string]interface{}
	if err := json.Unmarshal([]byte(args), &parsed); err != nil {
		t.Fatalf("arguments=%q is not valid JSON: %v", args, err)
	}
	if parsed["monthFrom"] != "1" || parsed["monthTo"] != "10" {
		t.Errorf("arguments=%v, want {monthFrom:1, monthTo:10}", parsed)
	}
}

func TestOllamaChatToolCallsWithoutContentOrThinking(t *testing.T) {
	withSSRFBypass(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"model":"qwen3.5:9b","message":{"content":"","thinking":"","tool_calls":[{"function":{"name":"query_summary","arguments":{"monthFrom":"1","monthTo":"10"}}}]},"done":true}`)
	}))
	defer srv.Close()

	response, err := newOllamaForChatTest(srv.URL).ChatWithMessages(
		t.Context(),
		"qwen3.5:9b",
		[]Message{{Role: "user", Content: "test"}},
		&APIConfig{},
		&ChatConfig{},
		&common.ModelUsage{},
	)
	if err != nil {
		t.Fatalf("ChatWithMessages: expected success with tool_calls only, got: %v", err)
	}
	if len(response.ToolCalls) != 1 {
		t.Fatalf("len(ToolCalls)=%d, want 1", len(response.ToolCalls))
	}
}

// TestOllamaStreamingResponsePreservesToolCalls verifies the streaming handler
// accumulates tool_calls across stream events and writes them to
// chatConfig.ToolCallsResult after done, so the streaming agent loop
// (chat_tools.go) sees the calls instead of failing with "round N: no content
// and no tool_calls". Counterpart to TestOllamaChatPreservesToolCalls for the
// non-streaming path. Calls handleOllamaStreamingResponse directly so the
// assertion does not depend on tool dispatch in the integration loop.
func TestOllamaStreamingResponsePreservesToolCalls(t *testing.T) {
	withSSRFBypass(t)
	body := strings.NewReader(`{"message":{"content":"","thinking":"","tool_calls":[{"function":{"name":"query_summary","arguments":{"monthFrom":"1","monthTo":"10"}}}]},"done":true}` + "\n")
	chatCfg := &ChatConfig{}

	err := handleOllamaStreamingResponse(body, &common.ModelUsage{}, chatCfg, func(*string, *string) error { return nil })
	if err != nil {
		t.Fatalf("handleOllamaStreamingResponse: %v", err)
	}
	if chatCfg.ToolCallsResult == nil {
		t.Fatal("ToolCallsResult=nil, want non-nil (streaming path dropped tool calls)")
	}
	calls := *chatCfg.ToolCallsResult
	if len(calls) != 1 {
		t.Fatalf("len(ToolCallsResult)=%d, want 1", len(calls))
	}
	fn, ok := calls[0]["function"].(map[string]interface{})
	if !ok {
		t.Fatalf("function=%v, want map", calls[0]["function"])
	}
	if fn["name"] != "query_summary" {
		t.Errorf("name=%v, want query_summary", fn["name"])
	}
	args, _ := fn["arguments"].(string)
	var parsed map[string]interface{}
	if err := json.Unmarshal([]byte(args), &parsed); err != nil {
		t.Fatalf("arguments=%q is not valid JSON: %v", args, err)
	}
	if parsed["monthFrom"] != "1" || parsed["monthTo"] != "10" {
		t.Errorf("arguments=%v, want {monthFrom:1, monthTo:10}", parsed)
	}
}

// TestOllamaToolCallsMissingArgumentsDefaultsToEmptyObject covers the case
// where a tool call's function map has no arguments field. Previously
// json.Marshal(nil) produced the string "null", which the tool then received
// as nil args; the conversion now defaults to "{}" so the tool gets an empty
// object, matching how the request direction handles empty arguments (#22061).
func TestOllamaToolCallsMissingArgumentsDefaultsToEmptyObject(t *testing.T) {
	withSSRFBypass(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"message":{"content":"","thinking":"","tool_calls":[{"function":{"name":"no_args"}}]},"done":true}`)
	}))
	defer srv.Close()

	response, err := newOllamaForChatTest(srv.URL).ChatWithMessages(
		t.Context(),
		"qwen3.5:9b",
		[]Message{{Role: "user", Content: "test"}},
		&APIConfig{},
		&ChatConfig{},
		&common.ModelUsage{},
	)
	if err != nil {
		t.Fatalf("ChatWithMessages: %v", err)
	}
	if len(response.ToolCalls) != 1 {
		t.Fatalf("len(ToolCalls)=%d, want 1", len(response.ToolCalls))
	}
	fn, ok := response.ToolCalls[0]["function"].(map[string]interface{})
	if !ok {
		t.Fatalf("function=%v, want map", response.ToolCalls[0]["function"])
	}
	args, _ := fn["arguments"].(string)
	if args != "{}" {
		t.Errorf("arguments=%q, want {} (missing arguments should default to empty object, not null)", args)
	}
}

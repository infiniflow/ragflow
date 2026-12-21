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
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func newGroqServer(t *testing.T, handler func(t *testing.T, r *http.Request, body map[string]interface{}, w http.ResponseWriter)) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer test-key" {
			t.Errorf("expected Authorization=Bearer test-key, got %q", got)
			return
		}
		var body map[string]interface{}
		if r.Method == http.MethodPost {
			if got := r.Header.Get("Content-Type"); !strings.HasPrefix(got, "application/json") {
				t.Errorf("expected Content-Type to start with application/json, got %q", got)
				return
			}
			raw, err := io.ReadAll(r.Body)
			if err != nil {
				t.Errorf("read body: %v", err)
				return
			}
			if err := json.Unmarshal(raw, &body); err != nil {
				t.Errorf("unmarshal: %v\nraw=%s", err, string(raw))
				return
			}
		}
		handler(t, r, body, w)
	}))
}

func newGroqForTest(baseURL string) *GroqModel {
	return NewGroqModel(
		map[string]string{"default": baseURL},
		URLSuffix{Chat: "chat/completions", Models: "models"},
	)
}

// groqChatPayload returns a minimal valid Groq chat completion response.
// Tests override the fields they care about.
func groqChatPayload(content, reasoning string, usage *groqUsage) map[string]any {
	p := map[string]any{
		"id":      "chatcmpl-test",
		"object":  "chat.completion",
		"created": 1730241104,
		"model":   "llama-3.3-70b-versatile",
		"choices": []map[string]any{{
			"index": 0,
			"message": map[string]any{
				"role":              "assistant",
				"content":           content,
				"reasoning_content": reasoning,
			},
			"finish_reason": "stop",
		}},
	}
	if usage != nil {
		p["usage"] = map[string]any{
			"prompt_tokens":     usage.promptTokens,
			"completion_tokens": usage.completionTokens,
			"total_tokens":      usage.totalTokens,
		}
	}
	return p
}

type groqUsage struct {
	promptTokens     int
	completionTokens int
	totalTokens      int
}

func TestGroqName(t *testing.T) {
	if got := newGroqForTest("http://unused").Name(); got != "groq" {
		t.Errorf("Name()=%q", got)
	}
}

func TestGroqFactory(t *testing.T) {
	driver, err := NewModelFactory().CreateModelDriver("Groq", map[string]string{"default": "http://unused"}, URLSuffix{})
	if err != nil {
		t.Fatalf("CreateModelDriver: %v", err)
	}
	if _, ok := driver.(*GroqModel); !ok {
		t.Fatalf("driver type=%T, want *GroqModel", driver)
	}
}

type groqStubRoundTripper struct{}

func (groqStubRoundTripper) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, http.ErrUseLastResponse
}

func TestNewGroqModelHandlesCustomDefaultTransport(t *testing.T) {
	originalTransport := http.DefaultTransport
	http.DefaultTransport = groqStubRoundTripper{}
	t.Cleanup(func() {
		http.DefaultTransport = originalTransport
	})

	model := NewGroqModel(map[string]string{"default": "http://unused"}, URLSuffix{})
	if model == nil || model.baseModel.httpClient == nil || model.baseModel.httpClient.Transport == nil {
		t.Fatalf("NewGroqModel returned incomplete model: %#v", model)
	}
}

func TestGroqChatHappyPath(t *testing.T) {
	withSSRFBypass(t)
	srv := newGroqServer(t, func(t *testing.T, r *http.Request, body map[string]interface{}, w http.ResponseWriter) {
		if r.Method != http.MethodPost {
			t.Errorf("method=%s", r.Method)
		}
		if r.URL.Path != "/chat/completions" {
			t.Errorf("path=%s", r.URL.Path)
		}
		if body["model"] != "llama-3.3-70b-versatile" {
			t.Errorf("model=%v", body["model"])
		}
		if body["stream"] != false {
			t.Errorf("stream=%v want false", body["stream"])
		}
		if body["temperature"] != 0.3 {
			t.Errorf("temperature=%v", body["temperature"])
		}
		if body["top_p"] != 0.9 {
			t.Errorf("top_p=%v", body["top_p"])
		}
		stop, ok := body["stop"].([]interface{})
		if !ok || len(stop) != 1 || stop[0] != "END" {
			t.Errorf("stop=%v", body["stop"])
		}
		if _, ok := body["reasoning_effort"]; ok {
			t.Errorf("reasoning_effort should not be sent: %v", body["reasoning_effort"])
		}
		_ = json.NewEncoder(w).Encode(groqChatPayload("pong", "thinking", &groqUsage{
			promptTokens: 18, completionTokens: 556, totalTokens: 574,
		}))
	})
	defer srv.Close()

	apiKey := "test-key"
	maxTokens := 32
	temperature := 0.3
	topP := 0.9
	stop := []string{"END"}
	effort := "high"
	ctx := t.Context()
	resp, err := newGroqForTest(srv.URL).ChatWithMessages(
		ctx,
		"llama-3.3-70b-versatile",
		[]Message{{Role: "user", Content: "ping"}},
		&APIConfig{ApiKey: &apiKey},
		&ChatConfig{MaxTokens: &maxTokens, Temperature: &temperature, TopP: &topP, Stop: &stop, Effort: &effort},
		nil,
	)
	if err != nil {
		t.Fatalf("ChatWithMessages: %v", err)
	}
	if resp.Answer == nil || *resp.Answer != "pong" {
		t.Fatalf("Answer=%v, want pong", resp.Answer)
	}
	if resp.ReasonContent == nil || *resp.ReasonContent != "thinking" {
		t.Fatalf("ReasonContent=%v, want thinking", resp.ReasonContent)
	}
	if resp.Usage == nil {
		t.Fatalf("Usage=nil, want populated")
	}
	if resp.Usage.PromptTokens != 18 || resp.Usage.CompletionTokens != 556 || resp.Usage.TotalTokens != 574 {
		t.Fatalf("Usage=%#v, want prompt=18 completion=556 total=574", resp.Usage)
	}
}

func TestGroqChatRequiresModelName(t *testing.T) {
	withSSRFBypass(t)
	ctx := t.Context()
	apiKey := "test-key"
	_, err := newGroqForTest("http://unused").ChatWithMessages(ctx, "", []Message{{Role: "user", Content: "x"}}, &APIConfig{ApiKey: &apiKey}, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "model name is required") {
		t.Errorf("expected model-name error, got %v", err)
	}
}

func TestGroqChatRequiresMessages(t *testing.T) {
	withSSRFBypass(t)
	ctx := t.Context()
	apiKey := "test-key"
	_, err := newGroqForTest("http://unused").ChatWithMessages(ctx, "llama-3.3-70b-versatile", nil, &APIConfig{ApiKey: &apiKey}, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "messages is empty") {
		t.Errorf("expected messages-empty error, got %v", err)
	}
}

func TestGroqChatRejectsHTTPError(t *testing.T) {
	withSSRFBypass(t)
	srv := newGroqServer(t, func(t *testing.T, r *http.Request, body map[string]interface{}, w http.ResponseWriter) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"message":"unauthorized"}}`))
	})
	defer srv.Close()

	apiKey := "test-key"
	ctx := t.Context()
	_, err := newGroqForTest(srv.URL).ChatWithMessages(
		ctx,
		"llama-3.3-70b-versatile",
		[]Message{{Role: "user", Content: "x"}},
		&APIConfig{ApiKey: &apiKey},
		nil,
		nil,
	)
	if err == nil || !strings.Contains(err.Error(), "401") {
		t.Errorf("expected 401 propagated, got %v", err)
	}
}

func TestGroqStreamHappyPath(t *testing.T) {
	withSSRFBypass(t)
	srv := newGroqServer(t, func(t *testing.T, r *http.Request, body map[string]interface{}, w http.ResponseWriter) {
		if r.URL.Path != "/chat/completions" {
			t.Errorf("path=%s", r.URL.Path)
		}
		if body["stream"] != true {
			t.Errorf("stream=%v want true", body["stream"])
		}
		if got := r.Header.Get("Accept"); got != "text/event-stream" {
			t.Errorf("Accept=%q", got)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w,
			`data: {"choices":[{"delta":{"reasoning_content":"think ","reasoning":"fallback "}}]}`+"\n"+
				`data: {"choices":[{"delta":{"content":"Hello"}}]}`+"\n"+
				`data: {"choices":[{"delta":{"content":" world"},"finish_reason":"stop"}]}`+"\n",
		)
	})
	defer srv.Close()

	apiKey := "test-key"
	var content []string
	var reasoning []string
	var sawDone bool
	ctx := t.Context()
	err := newGroqForTest(srv.URL).ChatStreamlyWithSender(
		ctx,
		"llama-3.3-70b-versatile",
		[]Message{{Role: "user", Content: "hi"}},
		&APIConfig{ApiKey: &apiKey},
		nil, nil,
		func(c *string, r *string) error {
			if c != nil {
				if *c == "[DONE]" {
					sawDone = true
					return nil
				}
				content = append(content, *c)
			}
			if r != nil {
				reasoning = append(reasoning, *r)
			}
			return nil
		},
	)
	if err != nil {
		t.Fatalf("ChatStreamlyWithSender: %v", err)
	}
	if strings.Join(content, "") != "Hello world" {
		t.Errorf("content=%q", strings.Join(content, ""))
	}
	if strings.Join(reasoning, "") != "think " {
		t.Errorf("reasoning=%q", strings.Join(reasoning, ""))
	}
	if !sawDone {
		t.Error("expected [DONE] sentinel")
	}
}

func TestGroqStreamRejectsExplicitFalse(t *testing.T) {
	withSSRFBypass(t)
	apiKey := "test-key"
	stream := false
	ctx := t.Context()
	err := newGroqForTest("http://unused").ChatStreamlyWithSender(
		ctx,
		"llama-3.3-70b-versatile",
		[]Message{{Role: "user", Content: "x"}},
		&APIConfig{ApiKey: &apiKey},
		&ChatConfig{Stream: &stream},
		nil,
		func(*string, *string) error { return nil },
	)
	if err == nil || !strings.Contains(err.Error(), "stream must be true") {
		t.Errorf("expected stream-true guard, got %v", err)
	}
}

func TestGroqStreamRequiresSender(t *testing.T) {
	withSSRFBypass(t)
	apiKey := "test-key"
	ctx := t.Context()
	err := newGroqForTest("http://unused").ChatStreamlyWithSender(
		ctx,
		"llama-3.3-70b-versatile",
		[]Message{{Role: "user", Content: "x"}},
		&APIConfig{ApiKey: &apiKey},
		nil,
		nil,
		nil,
	)
	if err == nil || !strings.Contains(err.Error(), "sender is required") {
		t.Errorf("expected sender-required error, got %v", err)
	}
}

func TestGroqStreamRejectsUnterminatedStream(t *testing.T) {
	withSSRFBypass(t)
	srv := newGroqServer(t, func(t *testing.T, r *http.Request, body map[string]interface{}, w http.ResponseWriter) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, `data: {"choices":[{"delta":{"content":"partial"}}]}`+"\n")
	})
	defer srv.Close()

	apiKey := "test-key"
	ctx := t.Context()
	err := newGroqForTest(srv.URL).ChatStreamlyWithSender(
		ctx,
		"llama-3.3-70b-versatile",
		[]Message{{Role: "user", Content: "hi"}},
		&APIConfig{ApiKey: &apiKey},
		nil,
		nil,
		func(*string, *string) error { return nil },
	)
	if err == nil || !strings.Contains(err.Error(), "stream ended before") {
		t.Errorf("expected unterminated-stream error, got %v", err)
	}
}

func TestGroqListModelsAndCheckConnection(t *testing.T) {
	withSSRFBypass(t)
	ctx := t.Context()
	srv := newGroqServer(t, func(t *testing.T, r *http.Request, body map[string]interface{}, w http.ResponseWriter) {
		if r.Method != http.MethodGet {
			t.Errorf("method=%s", r.Method)
		}
		if r.URL.Path != "/models" {
			t.Errorf("path=%s", r.URL.Path)
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"data": []map[string]interface{}{
				{"id": "llama-3.3-70b-versatile"},
				{"id": "openai/gpt-oss-120b"},
			},
		})
	})
	defer srv.Close()

	apiKey := "test-key"
	model := newGroqForTest(srv.URL)
	models, err := model.ListModels(ctx, &APIConfig{ApiKey: &apiKey})
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if joinModelNames(models, ",") != "llama-3.3-70b-versatile,openai/gpt-oss-120b" {
		t.Errorf("models=%v", models)
	}
	if err := model.CheckConnection(ctx, &APIConfig{ApiKey: &apiKey}); err != nil {
		t.Fatalf("CheckConnection: %v", err)
	}
}

func TestGroqBaseURLTrimsTrailingSlash(t *testing.T) {
	withSSRFBypass(t)
	ctx := t.Context()
	srv := newGroqServer(t, func(t *testing.T, r *http.Request, body map[string]interface{}, w http.ResponseWriter) {
		if r.URL.Path != "/chat/completions" {
			t.Errorf("path=%s", r.URL.Path)
		}
		_ = json.NewEncoder(w).Encode(groqChatPayload("ok", "", nil))
	})
	defer srv.Close()

	apiKey := "test-key"
	resp, err := newGroqForTest(srv.URL+"/").ChatWithMessages(
		ctx,
		"llama-3.3-70b-versatile",
		[]Message{{Role: "user", Content: "x"}},
		&APIConfig{ApiKey: &apiKey},
		nil,
		nil,
	)
	if err != nil {
		t.Fatalf("ChatWithMessages: %v", err)
	}
	if resp.Usage != nil {
		t.Fatalf("Usage=%#v, want nil for usage-less response", resp.Usage)
	}
}

func TestGroqUsesEmptyRegionCustomBaseURL(t *testing.T) {
	withSSRFBypass(t)
	ctx := t.Context()
	srv := newGroqServer(t, func(t *testing.T, r *http.Request, body map[string]interface{}, w http.ResponseWriter) {
		if r.URL.Path != "/chat/completions" {
			t.Errorf("path=%s", r.URL.Path)
		}
		_ = json.NewEncoder(w).Encode(groqChatPayload("ok", "", nil))
	})
	defer srv.Close()

	apiKey := "test-key"
	region := ""
	model := NewGroqModel(
		map[string]string{"": srv.URL},
		URLSuffix{Chat: "chat/completions", Models: "models"},
	)
	resp, err := model.ChatWithMessages(
		ctx,
		"llama-3.3-70b-versatile",
		[]Message{{Role: "user", Content: "x"}},
		&APIConfig{ApiKey: &apiKey, Region: &region},
		nil,
		nil,
	)
	if err != nil {
		t.Fatalf("ChatWithMessages: %v", err)
	}
	if resp.Usage != nil {
		t.Fatalf("Usage=%#v, want nil for usage-less response", resp.Usage)
	}
}

func TestGroqUnsupportedMethods(t *testing.T) {
	withSSRFBypass(t)
	ctx := t.Context()
	m := newGroqForTest("http://unused")
	if _, err := m.Embed(ctx, nil, EmbedRequest{}, nil, nil, nil); err == nil || !strings.Contains(err.Error(), "no such method") {
		t.Errorf("Embed error=%v", err)
	}
	if _, err := m.Rerank(ctx, nil, RerankRequest{}, nil, nil, nil); err == nil || !strings.Contains(err.Error(), "no such method") {
		t.Errorf("Rerank error=%v", err)
	}
	if _, err := m.Balance(ctx, nil); err == nil || !strings.Contains(err.Error(), "no such method") {
		t.Errorf("Balance error=%v", err)
	}
	if _, err := m.ParseFile(ctx, nil, nil, nil, nil, nil, nil); err == nil || !strings.Contains(err.Error(), "no such method") {
		t.Errorf("ParseFile error=%v", err)
	}
	if _, err := m.ListTasks(ctx, nil); err == nil || !strings.Contains(err.Error(), "no such method") {
		t.Errorf("ListTasks error=%v", err)
	}
}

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
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newVolcEngineServer(t *testing.T, handler func(t *testing.T, r *http.Request, w http.ResponseWriter)) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handler(t, r, w)
	}))
}

func newVolcEngineForTest(baseURL string) *VolcEngine {
	return NewVolcEngine(
		map[string]string{"default": baseURL},
		URLSuffix{
			Chat:      "chat/completions",
			Files:     "files",
			Embedding: "embeddings/multimodal",
			Models:    "/models",
		},
	)
}

func TestVolcEngineConfigDeclaresModelsSuffix(t *testing.T) {
	var provider struct {
		URLSuffix URLSuffix `json:"url_suffix"`
	}

	for _, candidate := range []string{
		filepath.Join("..", "..", "..", "conf", "models", "volcengine.json"),
		filepath.Join("conf", "models", "volcengine.json"),
	} {
		data, err := os.ReadFile(candidate)
		if err != nil {
			continue
		}
		if err := json.Unmarshal(data, &provider); err != nil {
			t.Fatalf("unmarshal %s: %v", candidate, err)
		}
		if provider.URLSuffix.Models != "models" {
			t.Fatalf("models suffix=%q, want models", provider.URLSuffix.Models)
		}
		return
	}

	t.Fatal("could not locate conf/models/volcengine.json")
}

func TestVolcEngineListModelsHappyPath(t *testing.T) {
	withSSRFBypass(t)
	ctx := t.Context()
	srv := newVolcEngineServer(t, func(t *testing.T, r *http.Request, w http.ResponseWriter) {
		if r.Method != http.MethodGet {
			t.Errorf("method=%s", r.Method)
		}
		if r.URL.Path != "/models" {
			t.Errorf("path=%s", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer test-key" {
			t.Errorf("Authorization=%q", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"object": "list",
			"data": [
				{"id": "doubao-seed-2-0-pro-260215", "owned_by": "volcengine"},
				{"id": "doubao-embedding-vision-251215"}
			]
		}`))
	})
	defer srv.Close()

	apiKey := "test-key"
	models, err := newVolcEngineForTest(srv.URL).ListModels(ctx, &APIConfig{ApiKey: &apiKey})
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if joinModelNames(models, ",") != "doubao-seed-2-0-pro-260215,doubao-embedding-vision-251215" {
		t.Errorf("models=%v", models)
	}
}

func TestVolcEngineListModelsRejectsProviderError(t *testing.T) {
	withSSRFBypass(t)
	ctx := t.Context()
	srv := newVolcEngineServer(t, func(t *testing.T, r *http.Request, w http.ResponseWriter) {
		http.Error(w, "bad key", http.StatusUnauthorized)
	})
	defer srv.Close()

	apiKey := "test-key"
	_, err := newVolcEngineForTest(srv.URL).ListModels(ctx, &APIConfig{ApiKey: &apiKey})
	if err == nil || !strings.Contains(err.Error(), "401 Unauthorized") || !strings.Contains(err.Error(), "bad key") {
		t.Fatalf("expected provider error with status and body, got %v", err)
	}
}

func TestVolcEngineListModelsRequiresModelsSuffix(t *testing.T) {
	withSSRFBypass(t)
	ctx := t.Context()
	apiKey := "test-key"
	model := NewVolcEngine(map[string]string{"default": "http://unused"}, URLSuffix{})

	_, err := model.ListModels(ctx, &APIConfig{ApiKey: &apiKey})
	if err == nil || !strings.Contains(err.Error(), "models URL suffix is not configured") {
		t.Fatalf("expected missing models suffix error, got %v", err)
	}
}

func TestVolcengineThinkingMapping(t *testing.T) {
	for _, tc := range []struct {
		effort              string
		wantType            string
		wantReasoningEffort string
	}{
		{"none", "disabled", ""},
		{"minimal", "disabled", ""},
		{"low", "enabled", "low"},
		{"medium", "enabled", "medium"},
		{"auto", "auto", ""},
		{"default", "enabled", "medium"},
		{"high", "enabled", "high"},
		{"xhigh", "enabled", "xhigh"},
		{"max", "enabled", "max"},
		{"custom-effort", "enabled", "custom-effort"},
	} {
		gotType, gotEffort := volcengineThinking(tc.effort)
		if gotType != tc.wantType || gotEffort != tc.wantReasoningEffort {
			t.Errorf("volcengineThinking(%q)=(%q,%q), want (%q,%q)", tc.effort, gotType, gotEffort, tc.wantType, tc.wantReasoningEffort)
		}
	}
}

// TestVolcEngineChatAutoThinkingOmitsReasoningEffort verifies the "auto"
// effort maps onto Ark's thinking.type "auto" (model decides per
// request) and omits reasoning_effort, which Ark only accepts when the
// type is "enabled" (volcengine.com/docs/82379/1298454).
func TestVolcEngineChatAutoThinkingOmitsReasoningEffort(t *testing.T) {
	withSSRFBypass(t)
	ctx := t.Context()
	srv := newVolcEngineServer(t, func(t *testing.T, r *http.Request, w http.ResponseWriter) {
		var body map[string]interface{}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		thinking, ok := body["thinking"].(map[string]interface{})
		if !ok || thinking["type"] != "auto" {
			t.Errorf("thinking=%#v, want {type: auto}", body["thinking"])
		}
		if _, present := body["reasoning_effort"]; present {
			t.Errorf("reasoning_effort=%v, want omitted with thinking.type auto", body["reasoning_effort"])
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}]}`)
	})
	defer srv.Close()

	apiKey := "test-key"
	thinking := true
	effort := "auto"
	config := &ChatConfig{Thinking: &thinking, Effort: &effort}
	driver := newVolcEngineForTest(srv.URL)
	if _, err := driver.ChatWithMessages(
		ctx,
		"doubao-seed-1-6-250615",
		[]Message{{Role: "user", Content: "hello"}},
		&APIConfig{ApiKey: &apiKey},
		config,
		nil,
	); err != nil {
		t.Fatalf("ChatWithMessages: %v", err)
	}
}

// TestVolcEngineChatMaxEffortOnBothPaths verifies the non-streaming path
// handles the "max" effort like the streaming path instead of falling
// into the arbitrary-effort passthrough.
func TestVolcEngineChatMaxEffortOnBothPaths(t *testing.T) {
	withSSRFBypass(t)
	ctx := t.Context()
	srv := newVolcEngineServer(t, func(t *testing.T, r *http.Request, w http.ResponseWriter) {
		var body map[string]interface{}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		thinking, ok := body["thinking"].(map[string]interface{})
		if !ok || thinking["type"] != "enabled" {
			t.Errorf("thinking=%#v, want {type: enabled}", body["thinking"])
		}
		if body["reasoning_effort"] != "max" {
			t.Errorf("reasoning_effort=%v, want max", body["reasoning_effort"])
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}]}`)
	})
	defer srv.Close()

	apiKey := "test-key"
	thinking := true
	effort := "max"
	config := &ChatConfig{Thinking: &thinking, Effort: &effort}
	driver := newVolcEngineForTest(srv.URL)
	if _, err := driver.ChatWithMessages(
		ctx,
		"doubao-seed-2-0-pro-260215",
		[]Message{{Role: "user", Content: "hello"}},
		&APIConfig{ApiKey: &apiKey},
		config,
		nil,
	); err != nil {
		t.Fatalf("ChatWithMessages: %v", err)
	}
}

func TestVolcEngineChatStreamSupportsMaxEffortAndUsage(t *testing.T) {
	withSSRFBypass(t)
	ctx := t.Context()
	srv := newVolcEngineServer(t, func(t *testing.T, r *http.Request, w http.ResponseWriter) {
		// The streaming endpoint must honor URLSuffix.Chat, not a hardcoded
		// "chat/completions" path.
		if r.URL.Path != "/v1/chat/completions" {
			t.Errorf("path=%s, want /v1/chat/completions", r.URL.Path)
		}
		var body map[string]interface{}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		if body["reasoning_effort"] != "max" {
			t.Errorf("reasoning_effort=%v, want max", body["reasoning_effort"])
		}
		streamOptions, ok := body["stream_options"].(map[string]interface{})
		if !ok || streamOptions["include_usage"] != true {
			t.Errorf("stream_options=%#v, want include_usage=true", body["stream_options"])
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"answer\"},\"finish_reason\":\"stop\"}]}\n\n")
		_, _ = io.WriteString(w, "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":3,\"completion_tokens\":5,\"total_tokens\":8}}\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	})
	defer srv.Close()

	apiKey := "test-key"
	thinking := true
	effort := "max"
	config := &ChatConfig{Thinking: &thinking, Effort: &effort}
	driver := NewVolcEngine(
		map[string]string{"default": srv.URL},
		URLSuffix{Chat: "v1/chat/completions", Models: "models"},
	)
	if err := driver.ChatStreamlyWithSender(
		ctx,
		"doubao-seed-2-0-pro-260215",
		[]Message{{Role: "user", Content: "hello"}},
		&APIConfig{ApiKey: &apiKey},
		config,
		nil,
		func(*string, *string) error { return nil },
	); err != nil {
		t.Fatalf("ChatStreamlyWithSender: %v", err)
	}
	if config.UsageResult == nil || config.UsageResult.TotalTokens != 8 {
		t.Fatalf("UsageResult=%#v, want total tokens 8", config.UsageResult)
	}
}

func TestVolcEngineChatStreamRejectsTruncatedResponse(t *testing.T) {
	withSSRFBypass(t)
	ctx := t.Context()
	srv := newVolcEngineServer(t, func(t *testing.T, _ *http.Request, w http.ResponseWriter) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"partial\"}}]}\n\n")
	})
	defer srv.Close()

	apiKey := "test-key"
	err := newVolcEngineForTest(srv.URL).ChatStreamlyWithSender(
		ctx,
		"doubao-seed-2-0-pro-260215",
		[]Message{{Role: "user", Content: "hello"}},
		&APIConfig{ApiKey: &apiKey},
		&ChatConfig{},
		nil,
		func(*string, *string) error { return nil },
	)
	if err == nil || !strings.Contains(err.Error(), "stream ended before [DONE] or finish_reason") {
		t.Fatalf("error=%v, want truncated stream error", err)
	}
}

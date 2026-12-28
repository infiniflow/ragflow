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
	"slices"
	"strings"
	"testing"

	"ragflow/internal/common"
)

// newFlatkeyForTest creates a FlatkeyModel bound to a test server.
func newFlatkeyForTest(baseURL string) *FlatkeyModel {
	return NewFlatkeyModel(
		map[string]string{"default": baseURL},
		URLSuffix{Chat: "chat/completions", Models: "models", Decision: "systemone"},
	)
}

// checkFlatkeyHeaders tests that a request carries the API key and names
// RAGFlow as the calling program.
func checkFlatkeyHeaders(t *testing.T, r *http.Request) {
	t.Helper()
	if got := r.Header.Get("Authorization"); got != "Bearer sk-gw-test" {
		t.Errorf("Authorization=%q", got)
	}
	if got := r.Header.Get("User-Agent"); got != "RAGFlow" {
		t.Errorf("User-Agent=%q", got)
	}
}

// flatkeyRequestJSON builds a request body and decodes it again, so that the
// tests see what goes over the wire.
func flatkeyRequestJSON(t *testing.T, config *ChatConfig, modelName string, messages []Message, stream bool) map[string]any {
	t.Helper()
	raw, err := json.Marshal(buildFlatkeyRequestBody(config, modelName, messages, stream))
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatalf("unmarshal request: %v", err)
	}
	return body
}

// TestFlatkeyFactory tests creating the driver from the factory.
func TestFlatkeyFactory(t *testing.T) {
	driver, err := NewModelFactory().CreateModelDriver("Flatkey", map[string]string{"default": "http://unused"}, URLSuffix{})
	if err != nil {
		t.Fatalf("CreateModelDriver: %v", err)
	}
	if _, ok := driver.(*FlatkeyModel); !ok {
		t.Fatalf("driver type=%T, want *FlatkeyModel", driver)
	}
	if got := driver.Name(); got != "flatkey" {
		t.Errorf("Name()=%q", got)
	}
	if _, ok := driver.NewInstance(map[string]string{"default": "http://other"}).(*FlatkeyModel); !ok {
		t.Fatal("NewInstance did not return *FlatkeyModel")
	}
}

// The shipped config must resolve to the Flatkey driver. Every catalogued
// chat model has both limits set and supports tools. Jev is the one decision
// model and does not chat.
func TestFlatkeyProviderConfig(t *testing.T) {
	saved := GetProviderManager()
	defer setProviderManager(saved)
	dir, restore := setupProviderTestDir(t, "flatkey.json")
	defer restore()
	if err := InitProviderManager(dir); err != nil {
		t.Fatalf("InitProviderManager: %v", err)
	}

	provider := GetProviderManager().FindProvider("Flatkey")
	if provider == nil {
		t.Fatal("Flatkey provider not found")
	}
	if _, ok := provider.ModelDriver.(*FlatkeyModel); !ok {
		t.Fatalf("ModelDriver=%T, want *models.FlatkeyModel", provider.ModelDriver)
	}
	if got := provider.URL["default"]; got != "https://router.flatkey.ai/v1" {
		t.Errorf("default URL=%q", got)
	}
	if provider.URLSuffix.Chat != "chat/completions" || provider.URLSuffix.Models != "models" || provider.URLSuffix.Decision != "systemone" {
		t.Errorf("URLSuffix=%+v", provider.URLSuffix)
	}
	if len(provider.Models) == 0 {
		t.Fatal("Flatkey catalog is empty")
	}

	decisionModels := 0
	for _, model := range provider.Models {
		if slices.Contains(model.ModelTypes, modelTypeDecision) {
			decisionModels++
			if model.Name != "typesafe/jev-1.13" || slices.Contains(model.ModelTypes, modelTypeChat) {
				t.Errorf("%s types=%v", model.Name, model.ModelTypes)
			}
			continue
		}
		if !slices.Contains(model.ModelTypes, modelTypeChat) {
			t.Errorf("%s types=%v, want chat", model.Name, model.ModelTypes)
		}
		if model.Tools == nil || !model.Tools.Support {
			t.Errorf("%s does not support tools", model.Name)
		}
		if model.ContextLength == nil || model.MaxOutput == nil {
			t.Errorf("%s is missing context_length or max_output", model.Name)
			continue
		}
		if *model.MaxOutput > *model.ContextLength {
			t.Errorf("%s max_output %d exceeds context_length %d", model.Name, *model.MaxOutput, *model.ContextLength)
		}
	}
	if decisionModels != 1 {
		t.Errorf("decision models=%d, want 1", decisionModels)
	}
}

// TestFlatkeyChat tests that a chat call is authenticated, that the model id
// reaches the API unchanged and that answer, reasoning and usage are read.
func TestFlatkeyChat(t *testing.T) {
	withSSRFBypass(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/chat/completions" {
			t.Errorf("%s %s", r.Method, r.URL.Path)
		}
		checkFlatkeyHeaders(t, r)
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode request: %v", err)
		}
		if body["model"] != "MiniMax-M4" || body["stream"] != false {
			t.Errorf("model=%v stream=%v", body["model"], body["stream"])
		}
		_, _ = io.WriteString(w, `{"id":"chat-flatkey","choices":[{"message":{"role":"assistant","content":"pong","reasoning_content":"They said ping."},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":5,"total_tokens":8}}`)
	}))
	defer srv.Close()

	usage := &common.ModelUsage{}
	resp, err := newFlatkeyForTest(srv.URL+"/v1").ChatWithMessages(
		t.Context(),
		"MiniMax-M4",
		[]Message{{Role: "user", Content: "ping"}},
		&APIConfig{ApiKey: &testAPIKey},
		nil,
		usage,
	)
	if err != nil {
		t.Fatalf("ChatWithMessages: %v", err)
	}
	if resp.Answer == nil || *resp.Answer != "pong" {
		t.Errorf("Answer=%v", resp.Answer)
	}
	if resp.ReasonContent == nil || *resp.ReasonContent != "They said ping." {
		t.Errorf("ReasonContent=%v", resp.ReasonContent)
	}
	assertModelUsage(t, usage, 3, 5, 8)
}

// TestFlatkeyStream tests that a streamed call asks for usage, that
// reasoning, content and usage are read from the stream, and that the sender
// gets the end marker once.
func TestFlatkeyStream(t *testing.T) {
	withSSRFBypass(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		checkFlatkeyHeaders(t, r)
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode request: %v", err)
		}
		options, _ := body["stream_options"].(map[string]any)
		if body["stream"] != true || options["include_usage"] != true {
			t.Errorf("stream=%v stream_options=%v", body["stream"], body["stream_options"])
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, `data: {"choices":[{"index":0,"delta":{"reasoning_content":"17*3=51"},"finish_reason":null}],"usage":null}`+"\n\n")
		_, _ = io.WriteString(w, `data: {"choices":[{"index":0,"delta":{"content":"51"},"finish_reason":null}],"usage":null}`+"\n\n")
		_, _ = io.WriteString(w, `data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":null}`+"\n\n")
		_, _ = io.WriteString(w, `data: {"choices":[],"usage":{"prompt_tokens":3,"completion_tokens":5,"total_tokens":8}}`+"\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	var content, reasoning strings.Builder
	endMarkers := 0
	config := &ChatConfig{}
	err := newFlatkeyForTest(srv.URL).ChatStreamlyWithSender(
		t.Context(),
		"deepseek-v4-1-flash-1214",
		[]Message{{Role: "user", Content: "17*3?"}},
		&APIConfig{ApiKey: &testAPIKey},
		config,
		nil,
		func(answer *string, thought *string) error {
			if answer != nil && *answer == "[DONE]" {
				endMarkers++
			} else if answer != nil {
				content.WriteString(*answer)
			}
			if thought != nil {
				reasoning.WriteString(*thought)
			}
			return nil
		},
	)
	if err != nil {
		t.Fatalf("ChatStreamlyWithSender: %v", err)
	}
	if content.String() != "51" || reasoning.String() != "17*3=51" {
		t.Errorf("content=%q reasoning=%q", content.String(), reasoning.String())
	}
	if endMarkers != 1 {
		t.Errorf("[DONE] reached the sender %d times, want 1", endMarkers)
	}
	if config.UsageResult == nil || config.UsageResult.PromptTokens != 3 || config.UsageResult.CompletionTokens != 5 || config.UsageResult.TotalTokens != 8 {
		t.Errorf("UsageResult=%+v", config.UsageResult)
	}
}

// Each model gets its thinking switch and effort in the field it accepts. A
// model without a known switch gets no such field, and no model gets the
// vLLM chat template payload.
func TestFlatkeyRequestReasoning(t *testing.T) {
	on, off := true, false
	text := func(s string) *string { return &s }
	cases := []struct {
		name     string
		model    string
		config   *ChatConfig
		thinking string // thinking.type, empty when the field must be absent
		effort   any    // reasoning_effort, nil when the field must be absent
	}{
		{"DeepSeek off", "deepseek-v4-1-flash-1214", &ChatConfig{Thinking: &off}, "disabled", nil},
		{"DeepSeek off wins over effort", "deepseek-v4-pro", &ChatConfig{Thinking: &off, Effort: text("high")}, "disabled", nil},
		{"DeepSeek effort none", "deepseek-v4-flash", &ChatConfig{Effort: text("none")}, "disabled", nil},
		{"DeepSeek on", "deepseek-v4-1-flash", &ChatConfig{Thinking: &on}, "", nil},
		{"DeepSeek on with effort", "deepseek-v4-pro", &ChatConfig{Thinking: &on, Effort: text("max")}, "", "max"},
		{"Kimi K3 off", "kimi-k3", &ChatConfig{Thinking: &off}, "", "none"},
		{"Kimi K3 medium", "kimi-k3", &ChatConfig{Thinking: &on, Effort: text("medium")}, "", "high"},
		{"GLM 5.4 off", "glm-5.4", &ChatConfig{Thinking: &off}, "", "low"},
		{"GLM 5.4 max", "GLM-5.4", &ChatConfig{Thinking: &on, Effort: text(" Max ")}, "", "max"},
		{"MiniMax M4 off", "MiniMax-M4", &ChatConfig{Thinking: &off}, "", "low"},
		{"MiniMax M4 max", "MiniMax-M4", &ChatConfig{Thinking: &on, Effort: text("max")}, "", "high"},
		{"Gemini 4 off", "gemini-4-hydrogen", &ChatConfig{Thinking: &off}, "", "low"},
		{"Gemini 4 default effort", "gemini-4-hydrogen", &ChatConfig{Thinking: &on, Effort: text("default")}, "", nil},
		{"Kimi K3.1 Pro has no known switch", "kimi-k3.1-pro", &ChatConfig{Thinking: &off}, "", nil},
		{"Qwen has no known switch", "qwen4-max", &ChatConfig{Thinking: &off, Effort: text("low")}, "", nil},
		{"unknown model", "some-new-model", &ChatConfig{Thinking: &off}, "", nil},
		{"no config", "deepseek-v4-1-flash-1214", nil, "", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, stream := range []bool{false, true} {
				body := flatkeyRequestJSON(t, tc.config, tc.model, []Message{{Role: "user", Content: "ping"}}, stream)
				if body["model"] != tc.model {
					t.Errorf("model=%v, want %s", body["model"], tc.model)
				}
				thinking, _ := body["thinking"].(map[string]any)
				if _, sent := body["thinking"]; sent != (tc.thinking != "") || (sent && thinking["type"] != tc.thinking) {
					t.Errorf("thinking=%v, want type %q", body["thinking"], tc.thinking)
				}
				if body["reasoning_effort"] != tc.effort {
					t.Errorf("reasoning_effort=%v, want %v", body["reasoning_effort"], tc.effort)
				}
				if _, sent := body["chat_template_kwargs"]; sent {
					t.Errorf("chat_template_kwargs=%v, want none", body["chat_template_kwargs"])
				}
			}
		})
	}
}

// do_sample and an empty stop list are not sent. The other settings are.
func TestFlatkeyRequestSettings(t *testing.T) {
	doSample, temperature, maxTokens := true, 0.2, 512
	messages := []Message{{Role: "user", Content: "ping"}}

	body := flatkeyRequestJSON(t, &ChatConfig{DoSample: &doSample, Temperature: &temperature, MaxTokens: &maxTokens, Stop: &[]string{}}, "glm-5.3", messages, false)
	for _, field := range []string{"do_sample", "stop", "stream_options"} {
		if value, sent := body[field]; sent {
			t.Errorf("%s=%v, want none", field, value)
		}
	}
	if body["temperature"] != 0.2 || body["max_tokens"] != float64(512) {
		t.Errorf("temperature=%v max_tokens=%v", body["temperature"], body["max_tokens"])
	}

	body = flatkeyRequestJSON(t, &ChatConfig{Stop: &[]string{"END"}}, "glm-5.3", messages, false)
	if stop, _ := body["stop"].([]any); len(stop) != 1 || stop[0] != "END" {
		t.Errorf("stop=%v, want [END]", body["stop"])
	}
}

// The reasoning of an earlier assistant turn goes back with that turn, and
// only with that turn.
func TestFlatkeyRequestReplaysReasoning(t *testing.T) {
	body := flatkeyRequestJSON(t, nil, "deepseek-v4-1-flash-1214", []Message{
		{Role: "user", Content: "What is the weather in Lisbon?"},
		{Role: "assistant", Content: "", ReasoningContent: "I need the weather tool.", ToolCalls: []map[string]any{{"id": "call_1", "type": "function"}}},
		{Role: "tool", Content: "18 degrees", ToolCallID: "call_1"},
		{Role: "assistant", Content: "It is 18 degrees."},
	}, false)

	messages, _ := body["messages"].([]any)
	if len(messages) != 4 {
		t.Fatalf("messages=%v", body["messages"])
	}
	for i, message := range messages {
		got, sent := message.(map[string]any)["reasoning_content"]
		if i == 1 && got != "I need the weather tool." {
			t.Errorf("message %d reasoning_content=%v", i, got)
		}
		if i != 1 && sent {
			t.Errorf("message %d reasoning_content=%v, want none", i, got)
		}
	}
}

// DeepSeek V4 and Kimi K3 want the reasoning of earlier assistant turns back
// once tools are in use. Where it is missing, as after a round of the tool
// loop, they answer without thinking. Other requests keep their settings.
func TestFlatkeyRequestMissingReasoning(t *testing.T) {
	on, high := true, "high"
	tools := []map[string]any{{"type": "function", "function": map[string]any{"name": "weather"}}}
	question := Message{Role: "user", Content: "What is the weather in Lisbon?"}
	result := Message{Role: "tool", Content: "18 degrees", ToolCallID: "call_1"}
	toolCall := func(reasoning string) Message {
		return Message{Role: "assistant", ReasoningContent: reasoning, ToolCalls: []map[string]any{{"id": "call_1", "type": "function"}}}
	}
	cases := []struct {
		name     string
		model    string
		config   *ChatConfig
		messages []Message
		thinking string // thinking.type, empty when the field must be absent
		effort   any    // reasoning_effort, nil when the field must be absent
	}{
		{"DeepSeek after a tool round", "deepseek-v4-1-flash-1214", &ChatConfig{Thinking: &on, Effort: &high, Tools: tools}, []Message{question, toolCall(""), result}, "disabled", nil},
		{"DeepSeek with the reasoning", "deepseek-v4-1-flash-1214", &ChatConfig{Thinking: &on, Effort: &high, Tools: tools}, []Message{question, toolCall("I need the weather tool."), result}, "", "high"},
		{"DeepSeek final round without tools", "deepseek-v4-pro", &ChatConfig{}, []Message{question, toolCall(""), result, question}, "disabled", nil},
		{"DeepSeek without a config", "deepseek-v4-flash", nil, []Message{question, toolCall(""), result}, "disabled", nil},
		{"DeepSeek offers tools after a plain answer", "deepseek-v4-1-flash", &ChatConfig{Tools: tools}, []Message{question, {Role: "assistant", Content: "18 degrees."}, question}, "disabled", nil},
		{"DeepSeek offers tools on the first turn", "deepseek-v4-1-flash", &ChatConfig{Tools: tools}, []Message{question}, "", nil},
		{"DeepSeek chat without tools", "deepseek-v4-1-flash", &ChatConfig{Effort: &high}, []Message{question, {Role: "assistant", Content: "18 degrees."}, question}, "", "high"},
		{"Kimi K3 after a tool round", "kimi-k3", &ChatConfig{Thinking: &on, Effort: &high, Tools: tools}, []Message{question, toolCall(""), result}, "", "none"},
		{"GLM 5.4 after a tool round", "glm-5.4", &ChatConfig{Thinking: &on, Effort: &high, Tools: tools}, []Message{question, toolCall(""), result}, "", "high"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, stream := range []bool{false, true} {
				body := flatkeyRequestJSON(t, tc.config, tc.model, tc.messages, stream)
				thinking, _ := body["thinking"].(map[string]any)
				if _, sent := body["thinking"]; sent != (tc.thinking != "") || (sent && thinking["type"] != tc.thinking) {
					t.Errorf("thinking=%v, want type %q", body["thinking"], tc.thinking)
				}
				if body["reasoning_effort"] != tc.effort {
					t.Errorf("reasoning_effort=%v, want %v", body["reasoning_effort"], tc.effort)
				}
			}
		})
	}
}

// The list keeps text models only. Catalogued models take their types and
// output limit from the catalogue, other models get name-inferred types, and
// a Jev model outside the catalogue is still a decision model.
func TestFlatkeyListModels(t *testing.T) {
	withSSRFBypass(t)
	saved := GetProviderManager()
	defer setProviderManager(saved)
	dir, restore := setupProviderTestDir(t, "flatkey.json")
	defer restore()
	if err := InitProviderManager(dir); err != nil {
		t.Fatalf("InitProviderManager: %v", err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/models" {
			t.Errorf("%s %s", r.Method, r.URL.Path)
		}
		checkFlatkeyHeaders(t, r)
		_, _ = io.WriteString(w, `{"object":"list","data":[
			{"id":"glm-5.4","object":"model","type":"text","context_length":1000000},
			{"id":"deepseek-v4-pro","object":"model","type":"text"},
			{"id":"typesafe/jev-1.13","object":"model","type":"text"},
			{"id":"typesafe/jev-9","object":"model","type":"text"},
			{"id":"some-new-model","object":"model","type":"text","context_length":200000},
			{"id":"untyped-model","object":"model"},
			{"id":"seedream-5-0","object":"model","type":"image"},
			{"id":"seedance-2.0","object":"model","type":"video"},
			{"id":"some-voice","object":"model","type":"audio"},
			{"id":"  ","object":"model","type":"text"}
		]}`)
	}))
	defer srv.Close()

	model := newFlatkeyForTest(srv.URL)
	list, err := model.ListModels(t.Context(), &APIConfig{ApiKey: &testAPIKey})
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}

	want := []struct {
		name          string
		types         []string
		inferred      bool
		contextLength int
		maxOutput     int
	}{
		{"glm-5.4", []string{modelTypeChat, modelTypeVision}, false, 1000000, 128000},
		{"deepseek-v4-pro", []string{modelTypeChat}, false, 1048576, 393216},
		{"typesafe/jev-1.13", []string{modelTypeDecision}, false, 64000, 0},
		{"typesafe/jev-9", []string{modelTypeDecision}, true, 0, 0},
		{"some-new-model", []string{modelTypeChat}, true, 200000, 0},
		{"untyped-model", []string{modelTypeChat}, true, 0, 0},
	}
	if len(list) != len(want) {
		t.Fatalf("models=%s, want %d models", joinModelNames(list, ","), len(want))
	}
	valueOrZero := func(p *int) int {
		if p == nil {
			return 0
		}
		return *p
	}
	for i, w := range want {
		got := list[i]
		if got.Name != w.name || !slices.Equal(got.ModelTypes, w.types) || got.ModelTypesInferred != w.inferred {
			t.Errorf("model %d: name=%s types=%v inferred=%v, want %+v", i, got.Name, got.ModelTypes, got.ModelTypesInferred, w)
		}
		if valueOrZero(got.ContextLength) != w.contextLength || valueOrZero(got.MaxOutput) != w.maxOutput {
			t.Errorf("%s: context_length=%d max_output=%d, want %d and %d", got.Name, valueOrZero(got.ContextLength), valueOrZero(got.MaxOutput), w.contextLength, w.maxOutput)
		}
	}

	if err := model.CheckConnection(t.Context(), &APIConfig{ApiKey: &testAPIKey}); err != nil {
		t.Fatalf("CheckConnection: %v", err)
	}
}

// A refused key and an answer without a model list are errors, for the list
// and for the connection check.
func TestFlatkeyListModelsFailures(t *testing.T) {
	withSSRFBypass(t)
	cases := []struct {
		name   string
		status int
		body   string
	}{
		{"refused key", http.StatusUnauthorized, `{"error":{"message":"Invalid token","type":"authentication_error"}}`},
		{"no list", http.StatusOK, `{"success":true}`},
		{"no JSON", http.StatusOK, `<html></html>`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer srv.Close()

			model := newFlatkeyForTest(srv.URL)
			if list, err := model.ListModels(t.Context(), &APIConfig{ApiKey: &testAPIKey}); err == nil {
				t.Errorf("ListModels=%v, want an error", list)
			}
			if err := model.CheckConnection(t.Context(), &APIConfig{ApiKey: &testAPIKey}); err == nil {
				t.Error("CheckConnection accepted the answer")
			}
		})
	}
}

// Every call needs the API key. A missing or blank key fails before a request
// is sent.
func TestFlatkeyRequiresAPIKey(t *testing.T) {
	withSSRFBypass(t)
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		t.Errorf("request sent without an API key: %s %s", r.Method, r.URL.Path)
	}))
	defer srv.Close()

	blank, decisionModel := "  ", "typesafe/jev-1.13"
	model := newFlatkeyForTest(srv.URL)
	messages := []Message{{Role: "user", Content: "ping"}}
	question := &DecideRequest{State: "ping", Questions: map[string]Question{"greeting": Noul{Instructions: "Is this a greeting?"}}}
	for name, apiConfig := range map[string]*APIConfig{"nil config": nil, "nil key": {}, "blank key": {ApiKey: &blank}} {
		t.Run(name, func(t *testing.T) {
			_, chatErr := model.ChatWithMessages(t.Context(), "glm-5.4", messages, apiConfig, nil, nil)
			streamErr := model.ChatStreamlyWithSender(t.Context(), "glm-5.4", messages, apiConfig, nil, nil, func(*string, *string) error { return nil })
			_, listErr := model.ListModels(t.Context(), apiConfig)
			_, decideErr := model.Decide(t.Context(), &decisionModel, question, apiConfig, nil)
			for call, err := range map[string]error{
				"ChatWithMessages":       chatErr,
				"ChatStreamlyWithSender": streamErr,
				"ListModels":             listErr,
				"CheckConnection":        model.CheckConnection(t.Context(), apiConfig),
				"Decide":                 decideErr,
			} {
				if err == nil || !strings.Contains(err.Error(), "api key is required") {
					t.Errorf("%s: err=%v, want api key is required", call, err)
				}
			}
		})
	}
}

// TestFlatkeyDecide tests that questions go to the System One endpoint and
// that all three kinds of answers are read.
func TestFlatkeyDecide(t *testing.T) {
	withSSRFBypass(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/systemone" {
			t.Errorf("%s %s", r.Method, r.URL.Path)
		}
		checkFlatkeyHeaders(t, r)
		var request struct {
			Model     string                    `json:"model"`
			State     map[string]string         `json:"state"`
			Questions map[string]map[string]any `json:"questions"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Errorf("decode request: %v", err)
		}
		if request.Model != "typesafe/jev-1.13" || request.State["ticket"] != "I was charged twice." || len(request.Questions) != 3 {
			t.Errorf("request=%+v", request)
		}
		for id, kind := range map[string]string{"wants_call": "noul", "topic": "choice", "urgency": "score"} {
			if request.Questions[id]["type"] != kind {
				t.Errorf("%s type=%v, want %s", id, request.Questions[id]["type"], kind)
			}
		}
		_, _ = io.WriteString(w, `{"model":"typesafe/jev-1.13","answers":{
			"wants_call":{"type":"noul","noul":0.02},
			"topic":{"type":"choice","choice":"billing","confidence":0.94,"probabilities":{"billing":0.97,"technical":0.03}},
			"urgency":{"type":"score","score":1.4,"confidence":0.8,"legend":{"0":"Any time","1":"This week","2":"Today"},"probabilities":{"0":0.1,"1":0.4,"2":0.5}}
		},"usage":{"input_tokens":210,"output_tokens":24}}`)
	}))
	defer srv.Close()

	usage := &common.ModelUsage{}
	name := "typesafe/jev-1.13"
	result, err := newFlatkeyForTest(srv.URL+"/v1").Decide(t.Context(), &name, &DecideRequest{
		State: map[string]string{"ticket": "I was charged twice."},
		Questions: map[string]Question{
			"wants_call": Noul{Instructions: "Does the customer ask for a phone call?"},
			"topic":      Choice{Instructions: "What is the ticket about?", Criteria: map[string]string{"billing": "Charges and refunds", "technical": "Something does not work"}},
			"urgency":    Score{Instructions: "How soon does the customer need an answer?", Criteria: []string{"Any time", "This week", "Today"}},
		},
	}, &APIConfig{ApiKey: &testAPIKey}, usage)
	if err != nil {
		t.Fatalf("Decide: %v", err)
	}
	if got := result.Answers["wants_call"]; got.Noul == nil || *got.Noul != 0.02 {
		t.Errorf("wants_call=%+v", got)
	}
	if label, ok := result.Answers["topic"].ChosenLabel(); !ok || label != "billing" {
		t.Errorf("topic=%+v", result.Answers["topic"])
	}
	if got := result.Answers["urgency"]; got.Score == nil || *got.Score != 1.4 {
		t.Errorf("urgency=%+v", got)
	}
	if usage.InputTokens != 210 || usage.OutputTokens != 24 {
		t.Errorf("usage=(%d,%d), want (210,24)", usage.InputTokens, usage.OutputTokens)
	}
}

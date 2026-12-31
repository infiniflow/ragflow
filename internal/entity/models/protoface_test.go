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
	"net/http"
	"slices"
	"testing"

	"ragflow/internal/common"
)

const protofaceTestModel = "deepseek/deepseek-v4.1-flash-1214"

func TestProtofaceReasoningEffort(t *testing.T) {
	on, off, medium, empty, defaultEffort := true, false, "medium", "", "default"
	for _, tc := range []struct {
		name   string
		config *ChatConfig
		effort string
	}{
		{name: "provider default"},
		{name: "CLI default effort", config: &ChatConfig{Thinking: &on, Effort: &defaultEffort}},
		{name: "explicit off with default effort", config: &ChatConfig{RequireThinkingOff: true, Effort: &defaultEffort}, effort: "none"},
		{name: "default off without effort", config: &ChatConfig{Thinking: &off}, effort: "none"},
		{name: "saved effort without thinking preference", config: &ChatConfig{Thinking: &off, Effort: &medium}, effort: medium},
		{name: "effort without thinking value", config: &ChatConfig{Effort: &medium}, effort: medium},
		{name: "explicit off with effort", config: &ChatConfig{Thinking: &off, RequireThinkingOff: true, Effort: &medium}, effort: "none"},
		{name: "explicit off without effort", config: &ChatConfig{RequireThinkingOff: true}, effort: "none"},
		{name: "thinking enabled with effort", config: &ChatConfig{Thinking: &on, Effort: &medium}, effort: medium},
		{name: "default off with empty effort", config: &ChatConfig{Thinking: &off, Effort: &empty}, effort: "none"},
		{name: "thinking enabled with empty effort", config: &ChatConfig{Thinking: &on, Effort: &empty}},
		{name: "no preference with empty effort", config: &ChatConfig{Effort: &empty}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, stream := range []bool{false, true} {
				body := buildProtofaceRequestBody(tc.config, protofaceTestModel, []Message{{Role: "user", Content: "hello"}}, stream)
				if got, exists := body["reasoning_effort"]; exists != (tc.effort != "") || exists && got != tc.effort {
					t.Errorf("stream=%t reasoning_effort=%v, want %q", stream, got, tc.effort)
				}
				if _, exists := body["thinking"]; exists {
					t.Error("Chat Completions request must use reasoning_effort")
				}
			}
		})
	}
}

func newProtofaceForTest(baseURL string) *ProtofaceModel {
	return NewProtofaceModel(
		map[string]string{"default": baseURL},
		URLSuffix{Chat: "chat/completions", Models: "models"},
	)
}

func TestProtofaceProviderRegistration(t *testing.T) {
	dir, restore := setupProviderTestDir(t, "protoface.json")
	defer restore()
	if err := InitProviderManager(dir); err != nil {
		t.Fatalf("InitProviderManager: %v", err)
	}
	provider := GetProviderManager().FindProvider("Protoface")
	if provider == nil {
		t.Fatal("Protoface provider not found")
	}
	driver, ok := provider.ModelDriver.(*ProtofaceModel)
	if !ok || driver.Name() != "protoface" {
		t.Fatalf("ModelDriver=%T, want ProtofaceModel", provider.ModelDriver)
	}
	if _, ok := driver.NewInstance(map[string]string{"default": "https://example.com/v1"}).(*ProtofaceModel); !ok {
		t.Fatal("NewInstance did not return ProtofaceModel")
	}
	for name, vision := range map[string]bool{
		protofaceTestModel:         true,
		"moonshotai/kimi-k3.1-pro": true,
		"z-ai/glm-5.3":             false,
		"z-ai/glm-5.3-flash":       true,
	} {
		model, err := GetProviderManager().GetModelByName("Protoface", name)
		if err != nil {
			t.Fatalf("GetModelByName %s: %v", name, err)
		}
		if !model.ModelTypeMap["chat"] || model.ModelTypeMap["vlm"] != vision {
			t.Errorf("%s model types=%v, want chat with vision=%v", name, model.ModelTypes, vision)
		}
		if model.Tools == nil || !model.Tools.Support {
			t.Errorf("%s missing tool support", name)
		}
	}
}

func protofaceChatFixture(t *testing.T) *ProtofaceModel {
	t.Helper()
	server := newModelAPIFixture(t, modelAPIFixture{
		method: http.MethodPost, path: "/v1/chat/completions",
		respond: func(w http.ResponseWriter, body map[string]any) {
			if body["model"] != protofaceTestModel || body["reasoning_effort"] != "none" {
				t.Errorf("chat request=%v", body)
			}
			stream, _ := body["stream"].(bool)
			if stream {
				options, _ := body["stream_options"].(map[string]any)
				if options["include_usage"] != true {
					t.Error("stream_options.include_usage must be true")
				}
			}
			writeModelChatFixture(t, w, stream)
		},
	})
	return newProtofaceForTest(server.URL + "/v1")
}

func TestProtofaceChatSendsModelAndAPIKey(t *testing.T) {
	usage := &common.ModelUsage{}
	response, err := protofaceChatFixture(t).ChatWithMessages(
		t.Context(), protofaceTestModel, []Message{{Role: "user", Content: "ping"}},
		&APIConfig{ApiKey: &testAPIKey}, &ChatConfig{Thinking: new(false)}, usage,
	)
	assertModelChatAnswer(t, response, err, usage)
	if *response.Answer != "pong" {
		t.Errorf("Answer=%q, want pong", *response.Answer)
	}
	assertModelUsage(t, usage, 3, 5, 8)
}

func TestProtofaceStreamSendsModelAndAPIKey(t *testing.T) {
	usage, stream := &common.ModelUsage{}, &modelChatStream{}
	err := protofaceChatFixture(t).ChatStreamlyWithSender(
		t.Context(), protofaceTestModel, []Message{{Role: "user", Content: "ping"}},
		&APIConfig{ApiKey: &testAPIKey}, &ChatConfig{Thinking: new(false)}, usage, stream.receive,
	)
	assertModelChatStream(t, stream, err, usage)
	if answer := stream.answer.String(); answer != "pong" {
		t.Errorf("Answer=%q, want pong", answer)
	}
	if !slices.Equal([]int{usage.InputTokens, usage.OutputTokens, usage.TotalTokens}, []int{3, 5, 8}) {
		t.Errorf("stream usage=%+v", usage)
	}
}

func TestProtofaceListModelsAndCheckConnection(t *testing.T) {
	server := newModelAPIFixture(t, modelAPIFixture{
		method: http.MethodGet, path: "/v1/models",
		respond: func(w http.ResponseWriter, _ map[string]any) {
			writeModelJSON(t, w, map[string]any{"data": []map[string]string{{"id": protofaceTestModel}}})
		},
	})
	model := newProtofaceForTest(server.URL + "/v1")
	list, err := model.ListModels(t.Context(), &APIConfig{ApiKey: &testAPIKey})
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if names := joinModelNames(list, ","); names != protofaceTestModel {
		t.Errorf("models=%s", names)
	}
	if err := model.CheckConnection(t.Context(), &APIConfig{ApiKey: &testAPIKey}); err != nil {
		t.Fatalf("CheckConnection: %v", err)
	}
}

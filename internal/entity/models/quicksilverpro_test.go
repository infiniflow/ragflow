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
	"reflect"
	"testing"
)

var quickSilverProSpec = compatibleProviderSpec{
	name:       "quicksilver pro",
	configFile: "quicksilverpro.json",
	chatModel:  "glm-5.4",
	construct: func(baseURL map[string]string, urlSuffix URLSuffix) ModelDriver {
		return NewQuickSilverProModel(baseURL, urlSuffix)
	},
	modelList: `{"data":[{"id":"kimi-k3","context_length":1048576},{"id":"gemini-nano-banana-3"}]}`,
	wantModels: []ListModelResponse{
		{Name: "kimi-k3", ModelTypes: []string{modelTypeChat}, ModelTypesInferred: true, ContextLength: ptr(1048576)},
	},
}

func TestQuickSilverProProvider(t *testing.T) {
	testCompatibleProvider(t, quickSilverProSpec)
}

// Image, audio and decision models are left out. Models of the bundled
// catalog take their types and output limit from there.
func TestQuickSilverProListModels(t *testing.T) {
	saved := GetProviderManager()
	t.Cleanup(func() { setProviderManager(saved) })
	dir, restore := setupProviderTestDir(t, quickSilverProSpec.configFile)
	t.Cleanup(restore)
	if err := InitProviderManager(dir); err != nil {
		t.Fatal(err)
	}

	spec := quickSilverProSpec
	spec.modelList = `{"data":[
		{"id":"qwen4-max","context_length":1000000},
		{"id":"kimi-k3","context_length":1048576},
		{"id":"trio-spark-v1.3","context_length":1024},
		{"id":"jev-1.13","context_length":32000},
		{"id":"gemini-nano-banana-3"},
		{"id":"qwen3-tts","supported_apis":["audio.speech"]},
		{"id":" ","context_length":1048576}]}`
	listed, err := newCompatibleGateway(t, spec).driver.ListModels(t.Context(), &APIConfig{ApiKey: &testAPIKey})
	if err != nil {
		t.Fatal(err)
	}
	assertListedModels(t, listed, []ListModelResponse{
		{Name: "qwen4-max", ModelTypes: []string{modelTypeChat, modelTypeVision}, ContextLength: ptr(1000000), MaxOutput: ptr(131072)},
		{Name: "kimi-k3", ModelTypes: []string{modelTypeChat}, ModelTypesInferred: true, ContextLength: ptr(1048576)},
	})
}

// The fields QuickSilver Pro refuses stay out of the request, the others are
// sent unchanged, and every model gets the thinking switch in one field.
func TestQuickSilverProChatPayload(t *testing.T) {
	thinking := func(state string) map[string]any { return map[string]any{"type": state} }
	cases := []struct {
		name, model string
		cfg         *ChatConfig
		want        map[string]any // besides model, messages, stream and stream_options
	}{
		{"no config", "glm-5.4", nil, map[string]any{}},
		{"Qwen without config", "qwen3.8-max", nil, map[string]any{}},
		{"Qwen thinking off", "qwen3.8-max", &ChatConfig{Thinking: ptr(false)}, map[string]any{"thinking": thinking("disabled")}},
		{"Qwen thinking on", "qwen3.8-max", &ChatConfig{Thinking: ptr(true)}, map[string]any{"thinking": thinking("enabled")}},
		{"refused fields", "glm-5.4", &ChatConfig{DoSample: ptr(true), RepetitionPenalty: ptr(1.1), Stop: &[]string{}}, map[string]any{}},
		{"kept fields", "glm-5.4", &ChatConfig{Temperature: ptr(0.5), MaxTokens: ptr(64), Stop: &[]string{"END"}, Thinking: ptr(true)},
			map[string]any{"temperature": 0.5, "max_tokens": 64.0, "stop": []any{"END"}, "thinking": thinking("enabled")}},
	}
	for _, tc := range cases {
		for name, stream := range map[string]bool{" chat": false, " stream": true} {
			t.Run(tc.name+name, func(t *testing.T) {
				body := newCompatibleGateway(t, quickSilverProSpec).sentChatBody(t, tc.model, tc.cfg, stream)
				if body["model"] != tc.model || body["stream"] != stream {
					t.Errorf("model=%v stream=%v", body["model"], body["stream"])
				}
				for _, field := range []string{"model", "messages", "stream", "stream_options"} {
					delete(body, field)
				}
				if !reflect.DeepEqual(body, tc.want) {
					t.Errorf("sent %v, want %v", body, tc.want)
				}
			})
		}
	}
}

func TestQuickSilverProRequiresAPIKey(t *testing.T) {
	if err := quickSilverProSpec.driver("http://unused").CheckConnection(t.Context(), &APIConfig{}); err == nil {
		t.Error("CheckConnection accepted an empty API key")
	}
}

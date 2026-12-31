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
	"net/http"
	"net/http/httptest"
	"ragflow/internal/common"
	"reflect"
	"testing"
)

var lebrelSpec = compatibleProviderSpec{
	name:       "Lebrel",
	driverName: "lebrel",
	configFile: "lebrel.json",
	chatModel:  "lebrel/deepseek-v4.1-flash-uncensored",
	construct: func(baseURL map[string]string, urlSuffix URLSuffix) ModelDriver {
		return NewLebrelModel(baseURL, urlSuffix)
	},
}

func TestLebrelProvider(t *testing.T) {
	testCompatibleProvider(t, lebrelSpec)
}

// The model list answers any key, so CheckConnection must make a chat call.
func TestLebrelCheckConnectionUsesAChatCall(t *testing.T) {
	withSSRFBypass(t)
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/chat/completions" {
			t.Errorf("%s %s", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer sk-gw-test" {
			t.Errorf("Authorization=%q", got)
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode request: %v", err)
		}
		if body["model"] != lebrelCheckModel || body["max_tokens"] != float64(lebrelCheckMaxTokens) {
			t.Errorf("model=%v max_tokens=%v", body["model"], body["max_tokens"])
		}
		w.WriteHeader(status)
		if status != http.StatusOK {
			_, _ = w.Write([]byte(`{"error":{"code":"invalid_api_key","message":"invalid API key"}}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": "pong"}}},
			"usage":   map[string]any{"prompt_tokens": 3, "completion_tokens": 1, "total_tokens": 4},
		})
	}))
	defer srv.Close()

	model := lebrelSpec.driver(srv.URL)
	if err := model.CheckConnection(t.Context(), &APIConfig{ApiKey: &testAPIKey}); err != nil {
		t.Fatalf("CheckConnection with a valid key: %v", err)
	}
	status = http.StatusUnauthorized
	if err := model.CheckConnection(t.Context(), &APIConfig{ApiKey: &testAPIKey}); err == nil {
		t.Fatal("CheckConnection accepted a key the API refused")
	}
}

// Each model family gets its own thinking switch and one of the three effort
// levels, and none of the shared vLLM fields.
func TestLebrelReasoningPerModelFamily(t *testing.T) {
	const edition, glm = "lebrel/deepseek-v4.1-flash-uncensored", "z-ai/glm-5.4"
	config := func(thinking bool, effort string) *ChatConfig {
		cfg := &ChatConfig{Thinking: &thinking}
		if effort != "" {
			cfg.Effort = &effort
		}
		return cfg
	}
	high := "high"
	enabled, disabled := map[string]any{"type": "enabled"}, map[string]any{"type": "disabled"}
	cases := []struct {
		name  string
		model string
		cfg   *ChatConfig
		want  map[string]any // every reasoning field of the request
	}{
		{"edition off", edition, config(false, ""), map[string]any{"thinking": false}},
		{"edition on", edition, config(true, ""), map[string]any{"thinking": true}},
		{"edition effort", edition, config(true, "max"), map[string]any{"thinking": true, "reasoning_effort": "max"}},
		{"off wins over a stored effort", edition, config(false, "high"), map[string]any{"thinking": false}},
		{"qwen off", "qwen/qwen3.8-flash", config(false, ""), map[string]any{"enable_thinking": false}},
		{"qwen effort", "qwen/qwen3.8-max", config(true, "low"), map[string]any{"enable_thinking": true, "reasoning_effort": "low"}},
		{"deepseek off", "deepseek/deepseek-v4.1-flash", config(false, ""), map[string]any{"thinking": disabled}},
		{"kimi effort", "moonshotai/kimi-k3", config(true, "medium"), map[string]any{"thinking": enabled, "reasoning_effort": "high"}},
		{"glm off", "z-ai/glm-5.3-flash", config(false, ""), map[string]any{"reasoning_effort": "low"}},
		{"glm off wins over a stored effort", glm, config(false, "high"), map[string]any{"reasoning_effort": "low"}},
		{"glm on", glm, config(true, ""), map[string]any{}},
		{"glm minimal", glm, config(true, "minimal"), map[string]any{"reasoning_effort": "low"}},
		{"glm medium", glm, config(true, " Medium "), map[string]any{"reasoning_effort": "high"}},
		{"glm xhigh", glm, config(true, "xhigh"), map[string]any{"reasoning_effort": "max"}},
		{"unknown effort", glm, config(true, "turbo"), map[string]any{}},
		{"effort without a switch", glm, &ChatConfig{Effort: &high}, map[string]any{"reasoning_effort": "high"}},
		{"unknown family", "other/model", config(true, "high"), map[string]any{}},
		{"no preference", "qwen/qwen4-max", nil, map[string]any{}},
	}
	for _, tc := range cases {
		for _, stream := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s stream=%t", tc.name, stream), func(t *testing.T) {
				body := newCompatibleGateway(t, lebrelSpec).sentChatBody(t, tc.model, tc.cfg, stream)
				got := map[string]any{}
				for _, field := range []string{"thinking", "enable_thinking", "chat_template_kwargs", "reasoning_effort", "do_sample"} {
					if value, sent := body[field]; sent {
						got[field] = value
					}
				}
				if !reflect.DeepEqual(got, tc.want) {
					t.Errorf("sent %v, want %v", got, tc.want)
				}
			})
		}
	}
}

// The driver is for a public cloud endpoint: a base URL on a loopback or
// private address is refused unless the deployment allows any host.
func TestLebrelRefusesPrivateHosts(t *testing.T) {
	// Closed here, so the test holds where the environment allows any host.
	t.Setenv(common.EnvAllowAnyHost, "")
	called := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": "OK"}}},
		})
	}))
	defer srv.Close()

	_, err := lebrelSpec.driver(srv.URL).ChatWithMessages(t.Context(), "qwen/qwen3.8-flash",
		[]Message{{Role: "user", Content: "ping"}}, &APIConfig{ApiKey: &testAPIKey}, nil, &common.ModelUsage{})
	if err == nil || called {
		t.Fatalf("a loopback base URL was reached: err=%v called=%v", err, called)
	}
}

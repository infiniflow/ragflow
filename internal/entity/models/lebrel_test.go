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
	"testing"
)

func newLebrelForTest(baseURL string) *LebrelModel {
	return NewLebrelModel(
		map[string]string{"default": baseURL},
		URLSuffix{Chat: "chat/completions", Models: "models"},
	)
}

func TestLebrelName(t *testing.T) {
	if got := newLebrelForTest("http://unused").Name(); got != "lebrel" {
		t.Errorf("Name()=%q", got)
	}
}

func TestLebrelFactory(t *testing.T) {
	driver, err := NewModelFactory().CreateModelDriver("lebrel", map[string]string{"default": "http://unused"}, URLSuffix{})
	if err != nil {
		t.Fatalf("CreateModelDriver: %v", err)
	}
	if _, ok := driver.(*LebrelModel); !ok {
		t.Fatalf("driver type=%T, want *LebrelModel", driver)
	}
	if _, ok := driver.NewInstance(map[string]string{"default": "http://other"}).(*LebrelModel); !ok {
		t.Fatal("NewInstance did not return *LebrelModel")
	}
}

func TestLebrelProviderConfig(t *testing.T) {
	dir, restore := setupProviderTestDir(t, "lebrel.json")
	defer restore()

	if err := InitProviderManager(dir); err != nil {
		t.Fatalf("InitProviderManager: %v", err)
	}

	provider := GetProviderManager().FindProvider("Lebrel")
	if provider == nil {
		t.Fatal("Lebrel provider not found")
	}
	if _, ok := provider.ModelDriver.(*LebrelModel); !ok {
		t.Fatalf("ModelDriver=%T, want *models.LebrelModel", provider.ModelDriver)
	}
}

func TestLebrelChatSendsAPIKey(t *testing.T) {
	withSSRFBypass(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" {
			t.Errorf("path=%s", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer sk-gw-test" {
			t.Errorf("Authorization=%q", got)
		}
		var body struct {
			Model string `json:"model"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode request: %v", err)
		}
		if body.Model != "lebrel/deepseek-v4.1-flash-uncensored" {
			t.Errorf("model=%q", body.Model)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":      "chat-lebrel",
			"choices": []map[string]any{{"message": map[string]any{"content": "pong"}}},
			"usage":   map[string]any{"prompt_tokens": 3, "completion_tokens": 5, "total_tokens": 8},
		})
	}))
	defer srv.Close()

	usage := &common.ModelUsage{}
	resp, err := newLebrelForTest(srv.URL).ChatWithMessages(
		t.Context(),
		"lebrel/deepseek-v4.1-flash-uncensored",
		[]Message{{Role: "user", Content: "ping"}},
		&APIConfig{ApiKey: &testAPIKey},
		nil,
		usage,
	)
	if err != nil {
		t.Fatalf("ChatWithMessages: %v", err)
	}
	if *resp.Answer != "pong" {
		t.Errorf("Answer=%q", *resp.Answer)
	}
	assertModelUsage(t, usage, 3, 5, 8)
}

func TestLebrelListModels(t *testing.T) {
	withSSRFBypass(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/models" {
			t.Errorf("%s %s", r.Method, r.URL.Path)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{
				{"id": "lebrel/deepseek-v4.1-flash-uncensored"},
				{"id": "z-ai/glm-5.4"},
			},
		})
	}))
	defer srv.Close()

	list, err := newLebrelForTest(srv.URL).ListModels(t.Context(), &APIConfig{ApiKey: &testAPIKey})
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if joinModelNames(list, ",") != "lebrel/deepseek-v4.1-flash-uncensored,z-ai/glm-5.4" {
		t.Errorf("models=%v", list)
	}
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

	model := newLebrelForTest(srv.URL)
	if err := model.CheckConnection(t.Context(), &APIConfig{ApiKey: &testAPIKey}); err != nil {
		t.Fatalf("CheckConnection with a valid key: %v", err)
	}
	status = http.StatusUnauthorized
	if err := model.CheckConnection(t.Context(), &APIConfig{ApiKey: &testAPIKey}); err == nil {
		t.Fatal("CheckConnection accepted a key the API refused")
	}
}

func TestLebrelReasoningSwitchPerModelFamily(t *testing.T) {
	off, on, high, maxEffort := false, true, "high", "max"
	cases := []struct {
		name   string
		model  string
		config *ChatConfig
		want   map[string]any
		absent []string
	}{
		{"edition off", "lebrel/deepseek-v4.1-flash-uncensored", &ChatConfig{Thinking: &off}, map[string]any{"thinking": false}, []string{"chat_template_kwargs", "enable_thinking", "reasoning_effort"}},
		{"edition on", "lebrel/deepseek-v4.1-flash-uncensored", &ChatConfig{Thinking: &on}, map[string]any{"thinking": true}, nil},
		{"qwen off", "qwen/qwen3.8-flash", &ChatConfig{Thinking: &off}, map[string]any{"enable_thinking": false}, []string{"chat_template_kwargs", "thinking"}},
		{"qwen on", "qwen/qwen3.8-max", &ChatConfig{Thinking: &on}, map[string]any{"enable_thinking": true}, []string{"chat_template_kwargs", "thinking"}},
		{"glm off", "z-ai/glm-5.3-flash", &ChatConfig{Thinking: &off}, map[string]any{"reasoning_effort": "low"}, []string{"thinking", "enable_thinking"}},
		{"glm effort", "z-ai/glm-5.4", &ChatConfig{Thinking: &on, Effort: &high}, map[string]any{"reasoning_effort": "high"}, []string{"thinking"}},
		{"glm off wins over a stored effort", "z-ai/glm-5.4", &ChatConfig{Thinking: &off, Effort: &high}, map[string]any{"reasoning_effort": "low"}, []string{"thinking"}},
		{"glm max", "z-ai/glm-5.4", &ChatConfig{Thinking: &on, Effort: &maxEffort}, map[string]any{"reasoning_effort": "max"}, []string{"thinking"}},
		{"glm effort without a switch", "z-ai/glm-5.4", &ChatConfig{Effort: &high}, map[string]any{"reasoning_effort": "high"}, []string{"thinking"}},
		{"glm on", "z-ai/glm-5.4", &ChatConfig{Thinking: &on}, nil, []string{"thinking", "reasoning_effort"}},
		{"deepseek off", "deepseek/deepseek-v4.1-flash", &ChatConfig{Thinking: &off}, map[string]any{"thinking": map[string]any{"type": "disabled"}}, nil},
		{"kimi on", "moonshotai/kimi-k3", &ChatConfig{Thinking: &on}, map[string]any{"thinking": map[string]any{"type": "enabled"}}, nil},
		{"no preference", "qwen/qwen4-max", nil, nil, []string{"thinking", "enable_thinking", "chat_template_kwargs", "reasoning_effort"}},
	}
	for _, tc := range cases {
		for _, stream := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s stream=%v", tc.name, stream), func(t *testing.T) {
				withSSRFBypass(t)
				var body map[string]any
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
						t.Errorf("decode request: %v", err)
					}
					if stream {
						w.Header().Set("Content-Type", "text/event-stream")
						_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"OK\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"))
						return
					}
					_ = json.NewEncoder(w).Encode(map[string]any{
						"choices": []map[string]any{{"message": map[string]any{"content": "OK"}}},
					})
				}))
				defer srv.Close()

				model := newLebrelForTest(srv.URL)
				msgs := []Message{{Role: "user", Content: "ping"}}
				api := &APIConfig{ApiKey: &testAPIKey}
				var err error
				if stream {
					cfg := tc.config
					if cfg == nil {
						cfg = &ChatConfig{}
					}
					copyCfg := *cfg
					err = model.ChatStreamlyWithSender(t.Context(), tc.model, msgs, api, &copyCfg, &common.ModelUsage{}, func(*string, *string) error { return nil })
				} else {
					_, err = model.ChatWithMessages(t.Context(), tc.model, msgs, api, tc.config, &common.ModelUsage{})
				}
				if err != nil {
					t.Fatalf("chat: %v", err)
				}
				for k, v := range tc.want {
					if fmt.Sprint(body[k]) != fmt.Sprint(v) {
						t.Errorf("%s=%v, want %v", k, body[k], v)
					}
				}
				for _, k := range tc.absent {
					if _, ok := body[k]; ok {
						t.Errorf("%s sent: %v", k, body[k])
					}
				}
				if _, ok := body["do_sample"]; ok {
					t.Error("do_sample sent")
				}
				if _, ok := body["stream_options"]; ok != stream {
					t.Errorf("stream_options present=%v, stream=%v", ok, stream)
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

	_, err := newLebrelForTest(srv.URL).ChatWithMessages(t.Context(), "qwen/qwen3.8-flash",
		[]Message{{Role: "user", Content: "ping"}}, &APIConfig{ApiKey: &testAPIKey}, nil, &common.ModelUsage{})
	if err == nil || called {
		t.Fatalf("a loopback base URL was reached: err=%v called=%v", err, called)
	}
}

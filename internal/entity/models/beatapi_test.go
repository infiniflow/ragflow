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
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"ragflow/internal/common"
)

func newBeatAPIForTest(baseURL string) *BeatAPIModel {
	return NewBeatAPIModel(
		map[string]string{"default": baseURL},
		URLSuffix{Chat: "chat/completions", Models: "models"},
	)
}

func TestBeatAPIName(t *testing.T) {
	if got := newBeatAPIForTest("http://unused").Name(); got != "beatapi" {
		t.Errorf("Name()=%q, want beatapi", got)
	}
}

func TestBeatAPIFactory(t *testing.T) {
	driver, err := NewModelFactory().CreateModelDriver("beatapi", map[string]string{"default": "http://unused"}, URLSuffix{})
	if err != nil {
		t.Fatalf("CreateModelDriver: %v", err)
	}
	if _, ok := driver.(*BeatAPIModel); !ok {
		t.Fatalf("driver type=%T, want *BeatAPIModel", driver)
	}
	if _, ok := driver.NewInstance(map[string]string{"default": "http://other"}).(*BeatAPIModel); !ok {
		t.Fatal("NewInstance did not return *BeatAPIModel")
	}
}

func TestBeatAPIRejectsNonPublicEndpoints(t *testing.T) {
	t.Setenv(common.EnvAllowAnyHost, "")
	driver := newBeatAPIForTest("https://direct.beatapi.io/v1")
	if driver.baseModel.httpClient != common.GetSSRFHTTPClient() {
		t.Fatal("BeatAPI must use the cloud provider HTTP client")
	}
	for _, host := range []string{"127.0.0.1", "10.0.0.1", "::1"} {
		t.Run(host, func(t *testing.T) {
			instance := driver.NewInstance(map[string]string{"default": "http://" + net.JoinHostPort(host, "8080")})
			_, err := instance.ListModels(t.Context(), &APIConfig{ApiKey: &testAPIKey})
			var blocked *common.NonPublicAddressError
			if !errors.As(err, &blocked) || blocked.Address != host {
				t.Fatalf("ListModels error = %v, want non-public address rejection for %s", err, host)
			}
		})
	}
}

func TestBeatAPIProviderConfig(t *testing.T) {
	dir, restore := setupProviderTestDir(t, "beatapi.json")
	defer restore()

	if err := InitProviderManager(dir); err != nil {
		t.Fatalf("InitProviderManager: %v", err)
	}

	pm := GetProviderManager()
	provider := pm.FindProvider("BeatAPI")
	if provider == nil {
		t.Fatal("BeatAPI provider not found")
	}
	if _, ok := provider.ModelDriver.(*BeatAPIModel); !ok {
		t.Fatalf("ModelDriver=%T, want *models.BeatAPIModel", provider.ModelDriver)
	}
	if len(provider.Models) != 16 {
		t.Fatalf("len(provider.Models)=%d, want 16", len(provider.Models))
	}

	// Verify bundled catalog preserves tools.support, context_length, max_output,
	// and vision/chat declarations across models.
	seen := make(map[string]bool, len(provider.Models))
	for _, m := range provider.Models {
		seen[m.Name] = true
		if m.ContextLength == nil || *m.ContextLength <= 0 {
			t.Errorf("%s missing positive ContextLength", m.Name)
		}
		if m.MaxOutput == nil || *m.MaxOutput <= 0 {
			t.Errorf("%s missing positive MaxOutput", m.Name)
		}
		if m.Tools == nil || !m.Tools.Support {
			t.Errorf("%s expected tools.support=true, got %+v", m.Name, m.Tools)
		}
	}
	for _, required := range []string{"claude-opus-5-6", "claude-sonnet-5-6"} {
		if !seen[required] {
			t.Errorf("bundled catalog missing %s", required)
		}
	}

	catalogList, err := pm.ListModels("BeatAPI")
	if err != nil {
		t.Fatalf("ProviderManager.ListModels: %v", err)
	}
	if len(catalogList) != 16 {
		t.Fatalf("len(catalogList)=%d, want 16", len(catalogList))
	}
	for _, entry := range catalogList {
		if entry["tools"] != "supported" {
			t.Errorf("catalog entry %v missing tools=supported", entry["name"])
		}
	}
}

func TestBeatAPIChatSendsAPIKey(t *testing.T) {
	withSSRFBypass(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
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
		if body.Model != "deepseek-v4.1-flash" {
			t.Errorf("model=%q", body.Model)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":      "chat-beatapi",
			"choices": []map[string]any{{"message": map[string]any{"content": "pong"}}},
			"usage":   map[string]any{"prompt_tokens": 3, "completion_tokens": 5, "total_tokens": 8},
		})
	}))
	defer srv.Close()

	usage := &common.ModelUsage{}
	resp, err := newBeatAPIForTest(srv.URL+"/v1").ChatWithMessages(
		t.Context(),
		"deepseek-v4.1-flash",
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

func TestBeatAPIClaudeUsesMessages(t *testing.T) {
	withSSRFBypass(t)
	srv := newAnthropicServer(t, "/v1/messages", func(t *testing.T, body map[string]interface{}, w http.ResponseWriter) {
		if body["model"] != "claude-sonnet-5-5" {
			t.Errorf("model=%v", body["model"])
		}
		if body["stream"] == true {
			w.Header().Set("Content-Type", "text/event-stream")
			for _, event := range []string{
				`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"pong"}}`,
				`{"type":"message_stop"}`,
			} {
				_, _ = w.Write([]byte("data: " + event + "\n\n"))
			}
			return
		}
		_, _ = w.Write([]byte(`{"type":"message","content":[{"type":"text","text":"pong"}],"stop_reason":"end_turn"}`))
	})
	defer srv.Close()
	driver := newBeatAPIForTest("https://unused.invalid/v1").NewInstance(map[string]string{"default": srv.URL + "/v1"})
	key := "test-key"
	api := &APIConfig{ApiKey: &key}
	messages := []Message{{Role: "user", Content: "ping"}}
	resp, err := driver.ChatWithMessages(t.Context(), "claude-sonnet-5-5", messages, api, nil, &common.ModelUsage{})
	if err != nil || resp == nil || resp.Answer == nil || *resp.Answer != "pong" {
		t.Fatalf("Claude response=%v, err=%v", resp, err)
	}
	var answer string
	err = driver.ChatStreamlyWithSender(t.Context(), "claude-sonnet-5-5", messages, api, nil, &common.ModelUsage{}, func(text, _ *string) error {
		if text != nil && *text != "[DONE]" {
			answer += *text
		}
		return nil
	})
	if err != nil || answer != "pong" {
		t.Fatalf("Claude stream=%q, err=%v", answer, err)
	}
}

func TestBeatAPIListModelsAndCheckConnection(t *testing.T) {
	withSSRFBypass(t)
	dir, restore := setupProviderTestDir(t, "beatapi.json")
	defer restore()
	if err := InitProviderManager(dir); err != nil {
		t.Fatalf("InitProviderManager: %v", err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/models" {
			t.Errorf("%s %s", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer sk-gw-test" {
			t.Errorf("Authorization=%q", got)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{
				{"id": "claude-sonnet-5-5"},
				{"id": "deepseek-v4.1-flash"},
				{"id": "deepseek-v4-pro-0813"},
				{"id": "glm-5.4"},
				{"id": "kimi-k3.1-pro"},
				{"id": "beatapi-unknown-chat"},
				{"id": "gemini-3.8-flash-tts"},
			},
		})
	}))
	defer srv.Close()

	model := newBeatAPIForTest(srv.URL)
	list, err := model.ListModels(t.Context(), &APIConfig{ApiKey: &testAPIKey})
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if joinModelNames(list, ",") != "claude-sonnet-5-5,deepseek-v4.1-flash,deepseek-v4-pro-0813,glm-5.4,kimi-k3.1-pro,beatapi-unknown-chat" {
		t.Errorf("models=%v", list)
	}

	// Verify bundled catalog metadata (context_length, max_output, vision/chat)
	// is preserved when the upstream /models payload returns only model IDs.
	wantMeta := []struct {
		name      string
		ctxLen    int
		maxOutput int
		types     []string
		inferred  bool
	}{
		{"claude-sonnet-5-5", 1000000, 128000, []string{modelTypeChat, modelTypeVision}, false},
		{"deepseek-v4.1-flash", 1000000, 384000, []string{modelTypeChat, modelTypeVision}, false},
		{"deepseek-v4-pro-0813", 1000000, 128000, []string{modelTypeChat}, false},
		{"glm-5.4", 1000000, 128000, []string{modelTypeChat}, false},
		{"kimi-k3.1-pro", 1048576, 1048576, []string{modelTypeChat, modelTypeVision}, false},
		{"beatapi-unknown-chat", 0, 0, []string{modelTypeChat}, true},
	}
	for i, want := range wantMeta {
		got := list[i]
		if want.ctxLen > 0 {
			if got.ContextLength == nil || *got.ContextLength != want.ctxLen {
				t.Errorf("%s ContextLength=%v, want %d", want.name, got.ContextLength, want.ctxLen)
			}
		} else if got.ContextLength != nil {
			t.Errorf("%s ContextLength=%v, want nil", want.name, *got.ContextLength)
		}
		if want.maxOutput > 0 {
			if got.MaxOutput == nil || *got.MaxOutput != want.maxOutput {
				t.Errorf("%s MaxOutput=%v, want %d", want.name, got.MaxOutput, want.maxOutput)
			}
		} else if got.MaxOutput != nil {
			t.Errorf("%s MaxOutput=%v, want nil", want.name, *got.MaxOutput)
		}
		if got.ModelTypesInferred != want.inferred {
			t.Errorf("%s ModelTypesInferred=%v, want %v", want.name, got.ModelTypesInferred, want.inferred)
		}
		if !slices.Equal(got.ModelTypes, want.types) {
			t.Errorf("%s ModelTypes=%v, want %v", want.name, got.ModelTypes, want.types)
		}
	}

	if err := model.CheckConnection(t.Context(), &APIConfig{ApiKey: &testAPIKey}); err != nil {
		t.Fatalf("CheckConnection: %v", err)
	}
}

func TestBeatAPIListModelsReadsLiveMetadata(t *testing.T) {
	withSSRFBypass(t)
	dir, restore := setupProviderTestDir(t, "beatapi.json")
	defer restore()
	if err := InitProviderManager(dir); err != nil {
		t.Fatalf("InitProviderManager: %v", err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"object": "list",
			"data": []map[string]any{
				{
					"id":                "gpt-6.3-astra",
					"context_length":    1050000,
					"max_output_tokens": 128000,
					"supports_vision":   true,
					"input_modalities":  []string{"text", "image"},
					"output_modalities": []string{"text"},
				},
				{
					"id":                "qwen4-max",
					"context_length":    1000000,
					"max_output_tokens": 262144,
					"modalities": map[string]any{
						"input":  []string{"text", "image", "pdf"},
						"output": []string{"text"},
					},
				},
				{
					"id":             "future-vision-model",
					"context_window": 262144,
					"max_tokens":     65536,
					"capabilities":   []string{"Reasoning", "Tools", "Vision"},
				},
				{
					"id":             "future-zh-tool-model",
					"context_window": 1000000,
					"max_tokens":     128000,
					"capabilities":   []string{"推理", "工具"},
				},
				{
					"id":                "deepseek-v4-pro-0813",
					"context_length":    1000000,
					"max_output_tokens": 128000,
					"supports_vision":   false,
					"supports_tools":    false,
					"input_modalities":  []string{"text"},
					"output_modalities": []string{"text"},
				},
				{
					"id":                "muse-video-2",
					"output_modalities": []string{"video"},
				},
			},
		})
	}))
	defer srv.Close()

	list, err := newBeatAPIForTest(srv.URL).ListModels(t.Context(), &APIConfig{ApiKey: &testAPIKey})
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}

	wantMeta := []struct {
		name             string
		ctxLen           int
		maxOutput        int
		types            []string
		features         []string
		featuresDeclared bool
	}{
		{"gpt-6.3-astra", 1050000, 128000, []string{modelTypeChat, modelTypeVision}, nil, false},
		{"qwen4-max", 1000000, 262144, []string{modelTypeChat, modelTypeVision}, nil, false},
		{"future-vision-model", 262144, 65536, []string{modelTypeChat, modelTypeVision}, []string{FeatureTools}, true},
		{"future-zh-tool-model", 1000000, 128000, []string{modelTypeChat}, []string{FeatureTools}, true},
		{"deepseek-v4-pro-0813", 1000000, 128000, []string{modelTypeChat}, nil, true},
	}
	if len(list) != len(wantMeta) {
		t.Fatalf("len(list)=%d, want %d (%v)", len(list), len(wantMeta), list)
	}
	for i, want := range wantMeta {
		got := list[i]
		if got.Name != want.name {
			t.Errorf("[%d] Name=%q, want %q", i, got.Name, want.name)
		}
		if got.ContextLength == nil || *got.ContextLength != want.ctxLen {
			t.Errorf("%s ContextLength=%v, want %d", want.name, got.ContextLength, want.ctxLen)
		}
		if got.MaxOutput == nil || *got.MaxOutput != want.maxOutput {
			t.Errorf("%s MaxOutput=%v, want %d", want.name, got.MaxOutput, want.maxOutput)
		}
		if got.ModelTypesInferred {
			t.Errorf("%s ModelTypesInferred=true, want false", want.name)
		}
		if !slices.Equal(got.ModelTypes, want.types) {
			t.Errorf("%s ModelTypes=%v, want %v", want.name, got.ModelTypes, want.types)
		}
		if !slices.Equal(got.Features, want.features) {
			t.Errorf("%s Features=%v, want %v", want.name, got.Features, want.features)
		}
		if got.FeaturesDeclared != want.featuresDeclared {
			t.Errorf("%s FeaturesDeclared=%v, want %v", want.name, got.FeaturesDeclared, want.featuresDeclared)
		}
	}
}

func TestBeatAPIListModelsRefreshesOnAPIKeyChange(t *testing.T) {
	withSSRFBypass(t)
	dir, restore := setupProviderTestDir(t, "beatapi.json")
	defer restore()
	if err := InitProviderManager(dir); err != nil {
		t.Fatalf("InitProviderManager: %v", err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Header.Get("Authorization") {
		case "Bearer key-tier-a":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []map[string]any{{"id": "deepseek-v4.1-flash"}},
			})
		case "Bearer key-tier-b":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []map[string]any{
					{"id": "claude-opus-5-5"},
					{"id": "gpt-6.3-astra"},
				},
			})
		default:
			http.Error(w, "unauthorized", http.StatusUnauthorized)
		}
	}))
	defer srv.Close()

	model := newBeatAPIForTest(srv.URL)
	keyA := "key-tier-a"
	listA, err := model.ListModels(t.Context(), &APIConfig{ApiKey: &keyA})
	if err != nil {
		t.Fatalf("ListModels(keyA): %v", err)
	}
	if joinModelNames(listA, ",") != "deepseek-v4.1-flash" {
		t.Fatalf("keyA models=%v", listA)
	}

	keyB := "key-tier-b"
	listB, err := model.ListModels(t.Context(), &APIConfig{ApiKey: &keyB})
	if err != nil {
		t.Fatalf("ListModels(keyB): %v", err)
	}
	if joinModelNames(listB, ",") != "claude-opus-5-5,gpt-6.3-astra" {
		t.Fatalf("keyB models=%v", listB)
	}
	if !slices.Equal(listB[0].ModelTypes, []string{modelTypeChat, modelTypeVision}) {
		t.Errorf("claude-opus-5-5 ModelTypes=%v, want [chat vision]", listB[0].ModelTypes)
	}
}

func TestBeatAPIListModelsRequiresAPIKeyAndRejectsErrors(t *testing.T) {
	withSSRFBypass(t)

	if _, err := newBeatAPIForTest("http://unused").ListModels(t.Context(), &APIConfig{}); err == nil {
		t.Fatal("expected error when API key is missing")
	}

	errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	}))
	defer errSrv.Close()
	if err := newBeatAPIForTest(errSrv.URL).CheckConnection(t.Context(), &APIConfig{ApiKey: &testAPIKey}); err == nil {
		t.Fatal("expected error for HTTP 401 response")
	}

	badSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"object":"list"}`))
	}))
	defer badSrv.Close()
	if _, err := newBeatAPIForTest(badSrv.URL).ListModels(t.Context(), &APIConfig{ApiKey: &testAPIKey}); err == nil {
		t.Fatal("expected error for missing data array")
	}
}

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
	"net/http"
	"net/http/httptest"
	"ragflow/internal/common"
	"slices"
	"testing"
)

func newAinestraForTest(baseURL string) *AinestraModel {
	return NewAinestraModel(
		map[string]string{"default": baseURL},
		URLSuffix{Chat: "chat/completions", Models: "models"},
	)
}

func TestAinestraName(t *testing.T) {
	if got := newAinestraForTest("http://unused").Name(); got != "ainestra" {
		t.Errorf("Name()=%q, want %q", got, "ainestra")
	}
}

func TestAinestraFactory(t *testing.T) {
	for _, key := range []string{"Ainestra Cloud", "ainestra"} {
		driver, err := NewModelFactory().CreateModelDriver(key, map[string]string{"default": "http://unused"}, URLSuffix{})
		if err != nil {
			t.Fatalf("CreateModelDriver(%q): %v", key, err)
		}
		if _, ok := driver.(*AinestraModel); !ok {
			t.Fatalf("CreateModelDriver(%q) driver type=%T, want *AinestraModel", key, driver)
		}
		if _, ok := driver.NewInstance(map[string]string{"default": "http://other"}).(*AinestraModel); !ok {
			t.Fatalf("CreateModelDriver(%q) NewInstance did not return *AinestraModel", key)
		}
	}
}

func TestAinestraProviderConfig(t *testing.T) {
	saved := GetProviderManager()
	defer setProviderManager(saved)
	dir, restore := setupProviderTestDir(t, "ainestra.json")
	defer restore()

	if err := InitProviderManager(dir); err != nil {
		t.Fatalf("InitProviderManager: %v", err)
	}

	provider := GetProviderManager().FindProvider("Ainestra Cloud")
	if provider == nil {
		t.Fatal("Ainestra Cloud provider not found")
	}
	if _, ok := provider.ModelDriver.(*AinestraModel); !ok {
		t.Fatalf("ModelDriver=%T, want *models.AinestraModel", provider.ModelDriver)
	}
	routePrefixed := GetProviderManager().FindModel(provider, "chatgpt-pro/gpt-6.2-sol")
	if routePrefixed == nil || routePrefixed.Name != "gpt-6.2-sol" {
		t.Fatalf("FindModel(route-prefixed)=%v, want gpt-6.2-sol", routePrefixed)
	}
	if routePrefixed.Tools == nil || !routePrefixed.Tools.Support {
		t.Fatalf("FindModel(route-prefixed) Tools=%+v, want support=true", routePrefixed.Tools)
	}
}

func TestAinestraChatSendsAPIKey(t *testing.T) {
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
		if body.Model != "claude-max/claude-opus-5-6" {
			t.Errorf("model=%q", body.Model)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":      "chat-ainestra",
			"choices": []map[string]any{{"message": map[string]any{"content": "pong"}}},
			"usage":   map[string]any{"prompt_tokens": 4, "completion_tokens": 6, "total_tokens": 10},
		})
	}))
	defer srv.Close()

	usage := &common.ModelUsage{}
	resp, err := newAinestraForTest(srv.URL).ChatWithMessages(
		t.Context(),
		"claude-max/claude-opus-5-6",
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
	assertModelUsage(t, usage, 4, 6, 10)
}

func TestAinestraListModelsAndCheckConnection(t *testing.T) {
	withSSRFBypass(t)
	saved := GetProviderManager()
	defer setProviderManager(saved)
	dir, restore := setupProviderTestDir(t, "ainestra.json")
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
				{"id": "claude-opus-5-6"},
				{"id": "claude-opus-5-6"},
				{"id": "chatgpt-pro/gpt-6.2-sol"},
				{"id": "deepseek-v4-pro"},
				{"id": "audio/custom-chat-model"},
				{"id": "text-embedding-3-large"},
				{"id": "bge-reranker-v2-m3"},
				{"id": "whisper-1"},
				{"id": "tts-1"},
			},
		})
	}))
	defer srv.Close()

	model := newAinestraForTest(srv.URL)
	list, err := model.ListModels(t.Context(), &APIConfig{ApiKey: &testAPIKey})
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if joinModelNames(list, ",") != "claude-opus-5-6,chatgpt-pro/gpt-6.2-sol,deepseek-v4-pro,audio/custom-chat-model" {
		t.Fatalf("models=%v", list)
	}

	// Verify catalog metadata (including route-prefixed multi-group model IDs)
	// is preserved when the upstream listing only returns model IDs, route
	// slugs are stripped before capability inference, and inferred non-chat
	// models (embedding, rerank, ASR, TTS) are excluded.
	wantMeta := []struct {
		name      string
		ctxLen    int
		maxOutput int
		types     []string
		features  []string
		inferred  bool
	}{
		{"claude-opus-5-6", 1000000, 128000, []string{modelTypeChat, modelTypeVision}, []string{FeatureTools}, false},
		{"chatgpt-pro/gpt-6.2-sol", 1050000, 128000, []string{modelTypeChat, modelTypeVision}, []string{FeatureTools}, false},
		{"deepseek-v4-pro", 1048576, 393216, []string{modelTypeChat}, []string{FeatureTools}, false},
		{"audio/custom-chat-model", 0, 0, []string{modelTypeChat}, nil, true},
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
		if !slices.Equal(got.Features, want.features) {
			t.Errorf("%s Features=%v, want %v", want.name, got.Features, want.features)
		}
	}

	if err := model.CheckConnection(t.Context(), &APIConfig{ApiKey: &testAPIKey}); err != nil {
		t.Fatalf("CheckConnection: %v", err)
	}
}

func TestAinestraListModelsReadsLiveMetadataAndFiltersNonChat(t *testing.T) {
	withSSRFBypass(t)
	saved := GetProviderManager()
	defer setProviderManager(saved)
	dir, restore := setupProviderTestDir(t, "ainestra.json")
	defer restore()
	if err := InitProviderManager(dir); err != nil {
		t.Fatalf("InitProviderManager: %v", err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"object": "list",
			"data": []map[string]any{
				{
					"id":                "gemini/gemini-4-carbon",
					"support_apis":      []string{"/v1/chat/completions", "/v1beta/models"},
					"context_length":    1048576,
					"max_output_tokens": 65536,
					"supports_vision":   true,
					"supports_tools":    true,
					"input_modalities":  []string{"text", "image"},
					"output_modalities": []string{"text"},
				},
				{
					"id":             "kimi-k3",
					"context_window": 1000000,
					"max_tokens":     131072,
					"supports_tools": false,
					"architecture": map[string]any{
						"input_modalities":  []string{"text", "image"},
						"output_modalities": []string{"text"},
					},
				},
				{
					"id":           "video/seedance-2.0-mini-720p",
					"type":         "video_generation",
					"support_apis": []string{"/v1/videos"},
				},
				{
					"id":                "image/gpt-image-2.6-sunburst",
					"output_modalities": []string{"image"},
				},
				{
					"id":           "music/suno-v6",
					"type":         "music",
					"support_apis": []string{"/v1/music/generations"},
				},
				{
					"id":           "3d/tripo-h-v3.1-text-to-3d",
					"task":         "3d_generation",
					"support_apis": []string{"/v1/3d/generations"},
				},
				{
					"id":   "text-embedding-3-large",
					"type": "embedding",
				},
			},
		})
	}))
	defer srv.Close()

	list, err := newAinestraForTest(srv.URL).ListModels(t.Context(), &APIConfig{ApiKey: &testAPIKey})
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}

	wantMeta := []struct {
		name           string
		ctxLen         int
		maxOutput      int
		types          []string
		features       []string
		explicitNoTool bool
	}{
		{"gemini/gemini-4-carbon", 1048576, 65536, []string{modelTypeChat, modelTypeVision}, []string{FeatureTools}, false},
		{"kimi-k3", 1000000, 131072, []string{modelTypeChat, modelTypeVision}, []string{}, true},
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
		if want.explicitNoTool {
			if got.Features == nil || len(got.Features) != 0 {
				t.Errorf("%s Features=%#v, want non-nil empty slice", want.name, got.Features)
			}
		} else if !slices.Equal(got.Features, want.features) {
			t.Errorf("%s Features=%v, want %v", want.name, got.Features, want.features)
		}
	}
}

func TestAinestraBlocksLoopbackWithoutSSRFOptIn(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("unexpected loopback request reached server")
		_, _ = w.Write([]byte(`{"data":[]}`))
	}))
	defer srv.Close()

	base := newAinestraForTest(srv.URL)
	if _, err := base.ListModels(t.Context(), &APIConfig{ApiKey: &testAPIKey}); err == nil {
		t.Fatal("expected SSRF error for loopback URL on initial AinestraModel")
	}

	derived := base.NewInstance(map[string]string{"default": srv.URL})
	if _, err := derived.(*AinestraModel).ListModels(t.Context(), &APIConfig{ApiKey: &testAPIKey}); err == nil {
		t.Fatal("expected SSRF error for loopback URL on NewInstance AinestraModel")
	}
}

func TestAinestraListModelsRejectsMalformedOrErrorResponse(t *testing.T) {
	withSSRFBypass(t)

	errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	}))
	defer errSrv.Close()
	if err := newAinestraForTest(errSrv.URL).CheckConnection(t.Context(), &APIConfig{ApiKey: &testAPIKey}); err == nil {
		t.Fatal("expected error for HTTP 401 response")
	}

	badSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"object":"list"}`))
	}))
	defer badSrv.Close()
	if _, err := newAinestraForTest(badSrv.URL).ListModels(t.Context(), &APIConfig{ApiKey: &testAPIKey}); err == nil {
		t.Fatal("expected error for missing data array")
	}
}

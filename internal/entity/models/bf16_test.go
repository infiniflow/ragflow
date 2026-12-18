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

func newBF16ForTest(baseURL string) *BF16Model {
	return NewBF16Model(
		map[string]string{"default": baseURL},
		URLSuffix{Chat: "chat/completions", Models: "models"},
	)
}

func TestBF16Name(t *testing.T) {
	if got := newBF16ForTest("http://unused").Name(); got != "bf16" {
		t.Errorf("Name()=%q", got)
	}
}

func TestBF16Factory(t *testing.T) {
	driver, err := NewModelFactory().CreateModelDriver("bf16", map[string]string{"default": "http://unused"}, URLSuffix{})
	if err != nil {
		t.Fatalf("CreateModelDriver: %v", err)
	}
	if _, ok := driver.(*BF16Model); !ok {
		t.Fatalf("driver type=%T, want *BF16Model", driver)
	}
	if _, ok := driver.NewInstance(map[string]string{"default": "http://other"}).(*BF16Model); !ok {
		t.Fatal("NewInstance did not return *BF16Model")
	}
}

func TestBF16ProviderConfig(t *testing.T) {
	dir, restore := setupProviderTestDir(t, "bf16.json")
	defer restore()

	if err := InitProviderManager(dir); err != nil {
		t.Fatalf("InitProviderManager: %v", err)
	}

	provider := GetProviderManager().FindProvider("BF16")
	if provider == nil {
		t.Fatal("BF16 provider not found")
	}
	if _, ok := provider.ModelDriver.(*BF16Model); !ok {
		t.Fatalf("ModelDriver=%T, want *models.BF16Model", provider.ModelDriver)
	}
}

func TestBF16ChatSendsAPIKey(t *testing.T) {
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
		if body.Model != "deepseek/deepseek-v4.1-flash-uncensored" {
			t.Errorf("model=%q", body.Model)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":      "chat-bf16",
			"choices": []map[string]any{{"message": map[string]any{"content": "pong"}}},
			"usage":   map[string]any{"prompt_tokens": 3, "completion_tokens": 5, "total_tokens": 8},
		})
	}))
	defer srv.Close()

	usage := &common.ModelUsage{}
	resp, err := newBF16ForTest(srv.URL).ChatWithMessages(
		t.Context(),
		"deepseek/deepseek-v4.1-flash-uncensored",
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

func TestBF16ListModelsAndCheckConnection(t *testing.T) {
	withSSRFBypass(t)
	dir, restore := setupProviderTestDir(t, "bf16.json")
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
				{"id": "deepseek/deepseek-v4.1-flash-uncensored"},
				{"id": "qwen/qwen4-35b-a3b-uncensored"},
				{"id": "zai-org/glm-5.3-uncensored"},
				{"id": "bf16/unknown-chat-model"},
			},
		})
	}))
	defer srv.Close()

	model := newBF16ForTest(srv.URL)
	list, err := model.ListModels(t.Context(), &APIConfig{ApiKey: &testAPIKey})
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if joinModelNames(list, ",") != "deepseek/deepseek-v4.1-flash-uncensored,qwen/qwen4-35b-a3b-uncensored,zai-org/glm-5.3-uncensored,bf16/unknown-chat-model" {
		t.Errorf("models=%v", list)
	}

	// Verify catalog metadata (context_length, max_output, vision) is preserved
	// when the upstream listing only returns model IDs.
	wantMeta := []struct {
		name      string
		ctxLen    int
		maxOutput int
		types     []string
		inferred  bool
	}{
		{"deepseek/deepseek-v4.1-flash-uncensored", 1048576, 131072, []string{modelTypeChat, modelTypeVision}, false},
		{"qwen/qwen4-35b-a3b-uncensored", 1048576, 131072, []string{modelTypeChat, modelTypeVision}, false},
		{"zai-org/glm-5.3-uncensored", 1048576, 131072, []string{modelTypeChat}, false},
		{"bf16/unknown-chat-model", 0, 0, []string{modelTypeChat}, true},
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

func TestBF16ListModelsReadsLiveMetadata(t *testing.T) {
	withSSRFBypass(t)
	dir, restore := setupProviderTestDir(t, "bf16.json")
	defer restore()
	if err := InitProviderManager(dir); err != nil {
		t.Fatalf("InitProviderManager: %v", err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"object": "list",
			"data": []map[string]any{
				{
					"id":                "bf16/auto",
					"context_length":    1048576,
					"max_output_tokens": 131072,
					"supports_vision":   true,
					"input_modalities":  []string{"text", "image"},
					"output_modalities": []string{"text"},
				},
				{
					"id":                "bf16/deepseek-v4.1-flash-1017-exl3-2.5bpw",
					"context_length":    1048576,
					"max_output_tokens": 65536,
					"architecture": map[string]any{
						"input_modalities":  []string{"text", "image"},
						"output_modalities": []string{"text"},
					},
				},
				{
					"id":             "bf16/future-vision-model",
					"context_window": 262144,
					"max_tokens":     32768,
					"bf16": map[string]any{
						"supports_vision": true,
					},
				},
				{
					"id":                "zai-org/glm-5.3-uncensored",
					"context_length":    1048576,
					"max_output_tokens": 131072,
					"supports_vision":   false,
					"input_modalities":  []string{"text"},
					"output_modalities": []string{"text"},
				},
				{
					"id":                "bf16/image-gen-only",
					"output_modalities": []string{"image"},
				},
			},
		})
	}))
	defer srv.Close()

	list, err := newBF16ForTest(srv.URL).ListModels(t.Context(), &APIConfig{ApiKey: &testAPIKey})
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}

	wantMeta := []struct {
		name      string
		ctxLen    int
		maxOutput int
		types     []string
	}{
		{"bf16/auto", 1048576, 131072, []string{modelTypeChat, modelTypeVision}},
		{"bf16/deepseek-v4.1-flash-1017-exl3-2.5bpw", 1048576, 65536, []string{modelTypeChat, modelTypeVision}},
		{"bf16/future-vision-model", 262144, 32768, []string{modelTypeChat, modelTypeVision}},
		{"zai-org/glm-5.3-uncensored", 1048576, 131072, []string{modelTypeChat}},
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
	}
}

func TestBF16ListModelsRejectsMalformedOrErrorResponse(t *testing.T) {
	withSSRFBypass(t)

	errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	}))
	defer errSrv.Close()
	if err := newBF16ForTest(errSrv.URL).CheckConnection(t.Context(), &APIConfig{ApiKey: &testAPIKey}); err == nil {
		t.Fatal("expected error for HTTP 401 response")
	}

	badSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"object":"list"}`))
	}))
	defer badSrv.Close()
	if _, err := newBF16ForTest(badSrv.URL).ListModels(t.Context(), &APIConfig{ApiKey: &testAPIKey}); err == nil {
		t.Fatal("expected error for missing data array")
	}
}

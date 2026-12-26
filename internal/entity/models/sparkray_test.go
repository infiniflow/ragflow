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

func newSparkRayForTest(baseURL string) *SparkRayModel {
	return NewSparkRayModel(
		map[string]string{"default": baseURL},
		URLSuffix{Chat: "chat/completions", Models: "models", Embedding: "embeddings"},
	)
}

func TestSparkRayName(t *testing.T) {
	if got := newSparkRayForTest("http://unused").Name(); got != "sparkray" {
		t.Errorf("Name()=%q", got)
	}
}

func TestSparkRayFactory(t *testing.T) {
	driver, err := NewModelFactory().CreateModelDriver("sparkray", map[string]string{"default": "http://unused"}, URLSuffix{})
	if err != nil {
		t.Fatalf("CreateModelDriver: %v", err)
	}
	if _, ok := driver.(*SparkRayModel); !ok {
		t.Fatalf("driver type=%T, want *SparkRayModel", driver)
	}
	if _, ok := driver.NewInstance(map[string]string{"default": "http://other"}).(*SparkRayModel); !ok {
		t.Fatal("NewInstance did not return *SparkRayModel")
	}
}

func TestSparkRayProviderConfig(t *testing.T) {
	dir, restore := setupProviderTestDir(t, "sparkray.json")
	defer restore()

	if err := InitProviderManager(dir); err != nil {
		t.Fatalf("InitProviderManager: %v", err)
	}

	pm := GetProviderManager()
	provider := pm.FindProvider("SparkRay")
	if provider == nil {
		t.Fatal("SparkRay provider not found")
	}
	if _, ok := provider.ModelDriver.(*SparkRayModel); !ok {
		t.Fatalf("ModelDriver=%T, want *models.SparkRayModel", provider.ModelDriver)
	}
	if provider.URL["default"] != "https://api.sparkray.ai/v1" {
		t.Errorf("default URL=%q", provider.URL["default"])
	}
	if provider.URLSuffix.Chat != "chat/completions" || provider.URLSuffix.Models != "models" || provider.URLSuffix.Embedding != "embeddings" {
		t.Errorf("url_suffix=%+v", provider.URLSuffix)
	}
	if len(provider.Models) != 22 {
		t.Fatalf("SparkRay model count=%d, want 22", len(provider.Models))
	}
	for _, model := range provider.Models {
		if model.ContextLength == nil || *model.ContextLength <= 0 {
			t.Errorf("%s missing context_length", model.Name)
		}
		if model.ModelTypeMap[modelTypeChat] {
			if model.MaxOutput == nil || *model.MaxOutput <= 0 {
				t.Errorf("%s missing max_output", model.Name)
			} else if model.ContextLength != nil && *model.MaxOutput > *model.ContextLength {
				t.Errorf("%s max_output %d exceeds context_length %d", model.Name, *model.MaxOutput, *model.ContextLength)
			}
		}
		if model.ModelTypeMap[modelTypeEmbedding] {
			if model.MaxDimension == nil || *model.MaxDimension <= 0 {
				t.Errorf("%s missing max_dimension", model.Name)
			}
		}
	}
}

func TestSparkRayRequiresAPIKey(t *testing.T) {
	empty := ""
	if err := newSparkRayForTest("http://unused").CheckConnection(t.Context(), &APIConfig{ApiKey: &empty}); err == nil {
		t.Fatal("expected error when API key is empty")
	}
}

func TestSparkRayChatSendsAPIKey(t *testing.T) {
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
		if body.Model != "deepseek/v4.1-flash/chat" {
			t.Errorf("model=%q", body.Model)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":      "chat-sparkray",
			"choices": []map[string]any{{"message": map[string]any{"content": "pong"}}},
			"usage":   map[string]any{"prompt_tokens": 3, "completion_tokens": 5, "total_tokens": 8},
		})
	}))
	defer srv.Close()

	usage := &common.ModelUsage{}
	resp, err := newSparkRayForTest(srv.URL).ChatWithMessages(
		t.Context(),
		"deepseek/v4.1-flash/chat",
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

func TestSparkRayEmbedUsesEmbeddingsEndpoint(t *testing.T) {
	withSSRFBypass(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/embeddings" {
			t.Errorf("path=%s, want /embeddings", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer sk-gw-test" {
			t.Errorf("Authorization=%q", got)
		}
		var body struct {
			Model string   `json:"model"`
			Input []string `json:"input"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode request: %v", err)
		}
		if body.Model != "openai/text-embedding-3-small/embedding" {
			t.Errorf("model=%q", body.Model)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": "emb-sparkray",
			"data": []map[string]any{
				{"index": 0, "embedding": []float64{0.1, 0.2}},
				{"index": 1, "embedding": []float64{0.3, 0.4}},
			},
			"usage": map[string]any{"prompt_tokens": 4, "total_tokens": 4},
		})
	}))
	defer srv.Close()

	usage := &common.ModelUsage{}
	name := "openai/text-embedding-3-small/embedding"
	got, err := newSparkRayForTest(srv.URL).Embed(
		t.Context(),
		&name,
		EmbedRequest{Texts: []string{"a", "b"}},
		&APIConfig{ApiKey: &testAPIKey},
		&EmbeddingConfig{},
		usage,
	)
	if err != nil {
		t.Fatalf("Embed: %v", err)
	}
	if len(got) != 2 {
		t.Errorf("embeddings=%v, want 2", got)
	}
	assertModelUsage(t, usage, 4, 0, 4)
}

func TestSparkRayListModelsAndCheckConnection(t *testing.T) {
	withSSRFBypass(t)
	dir, restore := setupProviderTestDir(t, "sparkray.json")
	defer restore()
	if err := InitProviderManager(dir); err != nil {
		t.Fatalf("InitProviderManager: %v", err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/models" {
			t.Errorf("%s %s", r.Method, r.URL.Path)
		}
		if r.ContentLength > 0 {
			t.Errorf("GET /models sent non-empty body (%d bytes)", r.ContentLength)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer sk-gw-test" {
			t.Errorf("Authorization=%q", got)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{
				{"id": "anthropic/claude-opus-5.6/chat"},
				{"id": "deepseek/v4-pro/chat"},
				{"id": "openai/text-embedding-3-large/embedding"},
				{"id": "vendor/future-model/chat"},
				{"id": "vendor/future-embed/embedding"},
				{"id": "openai/gpt-image-1/image"},
				{"id": "bytedance/seedance/video"},
			},
		})
	}))
	defer srv.Close()

	model := newSparkRayForTest(srv.URL)
	list, err := model.ListModels(t.Context(), &APIConfig{ApiKey: &testAPIKey})
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if joinModelNames(list, ",") != "anthropic/claude-opus-5.6/chat,deepseek/v4-pro/chat,openai/text-embedding-3-large/embedding,vendor/future-model/chat,vendor/future-embed/embedding" {
		t.Errorf("models=%v", list)
	}

	wantMeta := []struct {
		name      string
		ctxLen    int
		maxOutput int
		maxDim    int
		types     []string
		inferred  bool
	}{
		{"anthropic/claude-opus-5.6/chat", 1000000, 128000, 0, []string{modelTypeChat, modelTypeVision}, false},
		{"deepseek/v4-pro/chat", 1048576, 384000, 0, []string{modelTypeChat}, false},
		{"openai/text-embedding-3-large/embedding", 8192, 0, 3072, []string{modelTypeEmbedding}, false},
		{"vendor/future-model/chat", 0, 0, 0, []string{modelTypeChat}, true},
		{"vendor/future-embed/embedding", 0, 0, 0, []string{modelTypeEmbedding}, false},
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
		if want.maxDim > 0 {
			if got.MaxDimension == nil || *got.MaxDimension != want.maxDim {
				t.Errorf("%s MaxDimension=%v, want %d", want.name, got.MaxDimension, want.maxDim)
			}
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

func TestSparkRayListModelsReadsLiveMetadata(t *testing.T) {
	withSSRFBypass(t)
	dir, restore := setupProviderTestDir(t, "sparkray.json")
	defer restore()
	if err := InitProviderManager(dir); err != nil {
		t.Fatalf("InitProviderManager: %v", err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"object": "list",
			"data": []map[string]any{
				{
					"id":                "vendor/new-vision/chat",
					"context_length":    500000,
					"max_output_tokens": 65536,
					"supports_vision":   true,
					"input_modalities":  []string{"text", "image"},
					"output_modalities": []string{"text"},
				},
				{
					"id":             "vendor/new-arch-vision/chat",
					"context_window": 262144,
					"max_tokens":     32768,
					"architecture": map[string]any{
						"input_modalities":  []string{"text", "image"},
						"output_modalities": []string{"text"},
					},
				},
				{
					"id":                "vendor/image-gen-only",
					"output_modalities": []string{"image"},
				},
			},
		})
	}))
	defer srv.Close()

	list, err := newSparkRayForTest(srv.URL).ListModels(t.Context(), &APIConfig{ApiKey: &testAPIKey})
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	wantMeta := []struct {
		name      string
		ctxLen    int
		maxOutput int
		types     []string
	}{
		{"vendor/new-vision/chat", 500000, 65536, []string{modelTypeChat, modelTypeVision}},
		{"vendor/new-arch-vision/chat", 262144, 32768, []string{modelTypeChat, modelTypeVision}},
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

func TestSparkRayListModelsRejectsMalformedOrErrorResponse(t *testing.T) {
	withSSRFBypass(t)

	errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	}))
	defer errSrv.Close()
	if err := newSparkRayForTest(errSrv.URL).CheckConnection(t.Context(), &APIConfig{ApiKey: &testAPIKey}); err == nil {
		t.Fatal("expected error for HTTP 401 response")
	}

	badSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"object":"list"}`))
	}))
	defer badSrv.Close()
	if _, err := newSparkRayForTest(badSrv.URL).ListModels(t.Context(), &APIConfig{ApiKey: &testAPIKey}); err == nil {
		t.Fatal("expected error for missing data array")
	}
}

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
	"strings"
	"sync/atomic"
	"testing"
)

func newGMICloudForTest(baseURL string) *GMICloudModel {
	return NewGMICloudModel(
		map[string]string{"default": baseURL},
		URLSuffix{Chat: "chat/completions", Models: "models"},
	)
}

func TestGMICloudName(t *testing.T) {
	if got := newGMICloudForTest("http://unused").Name(); got != "gmicloud" {
		t.Errorf("Name()=%q", got)
	}
}

func TestGMICloudFactory(t *testing.T) {
	driver, err := NewModelFactory().CreateModelDriver("GMI Cloud", map[string]string{"default": "http://unused"}, URLSuffix{})
	if err != nil {
		t.Fatalf("CreateModelDriver: %v", err)
	}
	if _, ok := driver.(*GMICloudModel); !ok {
		t.Fatalf("driver type=%T, want *GMICloudModel", driver)
	}
	if _, ok := driver.NewInstance(map[string]string{"default": "http://other"}).(*GMICloudModel); !ok {
		t.Fatal("NewInstance did not return *GMICloudModel")
	}
}

func TestGMICloudProviderConfig(t *testing.T) {
	dir, restore := setupProviderTestDir(t, "gmicloud.json")
	defer restore()

	if err := InitProviderManager(dir); err != nil {
		t.Fatalf("InitProviderManager: %v", err)
	}

	provider := GetProviderManager().FindProvider("GMI Cloud")
	if provider == nil {
		t.Fatal("GMI Cloud provider not found")
	}
	if _, ok := provider.ModelDriver.(*GMICloudModel); !ok {
		t.Fatalf("ModelDriver=%T, want *models.GMICloudModel", provider.ModelDriver)
	}
	if got := provider.URL["default"]; got != "https://api.gmi-serving.com/v1" {
		t.Errorf("default URL=%q", got)
	}
	if provider.URLSuffix.Chat != "chat/completions" || provider.URLSuffix.Models != "models" {
		t.Errorf("URLSuffix=%+v", provider.URLSuffix)
	}

	types := map[string][]string{
		"deepseek-ai/DeepSeek-V4-Pro":   {"chat"},
		"deepseek-ai/DeepSeek-V4-Flash": {"chat"},
		"Qwen/Qwen3.8-Flash":            {"chat", "vlm"},
		"moonshotai/kimi-k3":            {"chat", "vlm"},
		"zai-org/GLM-5.2-FP8":           {"chat"},
		"MiniMaxAI/MiniMax-M3":          {"chat", "vlm"},
	}
	if len(provider.Models) != len(types) {
		t.Errorf("got %d models, want %d", len(provider.Models), len(types))
	}
	for _, model := range provider.Models {
		want, ok := types[model.Name]
		if !ok {
			t.Errorf("unexpected model %q", model.Name)
			continue
		}
		if !slices.Equal(model.ModelTypes, want) {
			t.Errorf("%s: model_types=%v, want %v", model.Name, model.ModelTypes, want)
		}
		if model.Tools == nil || !model.Tools.Support {
			t.Errorf("%s: tools=%+v, want support", model.Name, model.Tools)
		}
		if model.ContextLength == nil || model.MaxOutput == nil {
			t.Errorf("%s is missing context_length or max_output", model.Name)
			continue
		}
		if *model.MaxOutput > *model.ContextLength {
			t.Errorf("%s max_output %d exceeds context_length %d", model.Name, *model.MaxOutput, *model.ContextLength)
		}
	}
}

func TestGMICloudChatSendsAPIKey(t *testing.T) {
	withSSRFBypass(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/chat/completions" {
			t.Errorf("%s %s", r.Method, r.URL.Path)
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
		if body.Model != "deepseek-ai/DeepSeek-V4-Flash" {
			t.Errorf("model=%q", body.Model)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":      "chatcmpl-gmi",
			"choices": []map[string]any{{"message": map[string]any{"content": "pong"}}},
			"usage":   map[string]any{"prompt_tokens": 3, "completion_tokens": 5, "total_tokens": 8},
		})
	}))
	defer srv.Close()

	usage := &common.ModelUsage{}
	resp, err := newGMICloudForTest(srv.URL).ChatWithMessages(
		t.Context(),
		"deepseek-ai/DeepSeek-V4-Flash",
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

func TestGMICloudListModelsAndCheckConnection(t *testing.T) {
	withSSRFBypass(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/models" {
			t.Errorf("%s %s", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer sk-gw-test" {
			t.Errorf("Authorization=%q", got)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"object": "list",
			"data": []map[string]any{
				{"id": "deepseek-ai/DeepSeek-V4-Flash", "object": "model", "owned_by": "public"},
				{"id": "zai-org/GLM-5.2-FP8", "object": "model", "owned_by": "public"},
			},
		})
	}))
	defer srv.Close()

	model := newGMICloudForTest(srv.URL)
	list, err := model.ListModels(t.Context(), &APIConfig{ApiKey: &testAPIKey})
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if got := joinModelNames(list, ","); got != "deepseek-ai/DeepSeek-V4-Flash,zai-org/GLM-5.2-FP8" {
		t.Errorf("models=%s", got)
	}
	if err := model.CheckConnection(t.Context(), &APIConfig{ApiKey: &testAPIKey}); err != nil {
		t.Fatalf("CheckConnection: %v", err)
	}
}

func TestGMICloudRejectsPrivateBaseURL(t *testing.T) {
	t.Setenv(common.EnvAllowAnyHost, "")
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"object":"list","data":[{"id":"deepseek-ai/DeepSeek-V3.2","object":"model"}]}`))
	}))
	defer srv.Close()

	model := newGMICloudForTest("https://api.gmi-serving.com/v1").NewInstance(map[string]string{"default": srv.URL})
	_, err := model.ListModels(t.Context(), &APIConfig{ApiKey: &testAPIKey})
	if err == nil || !strings.Contains(err.Error(), "non-public address") {
		t.Fatalf("expected a loopback base_url to be rejected, got %v", err)
	}
	if n := hits.Load(); n != 0 {
		t.Fatalf("loopback server received %d requests without %s", n, common.EnvAllowAnyHost)
	}
}

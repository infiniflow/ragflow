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
	"io"
	"net/http"
	"net/http/httptest"
	"ragflow/internal/common"
	"strings"
	"testing"
)

var xinduTestAPIKey = "sk-xindu-test"

func newXinduForTest(baseURL string) *XinduModel {
	return NewXinduModel(
		map[string]string{"default": baseURL},
		URLSuffix{Chat: "chat/completions", Models: "models"},
	)
}

func TestXinduFactory(t *testing.T) {
	driver, err := NewModelFactory().CreateModelDriver("xindu", map[string]string{"default": "http://unused"}, URLSuffix{})
	if err != nil {
		t.Fatalf("CreateModelDriver: %v", err)
	}
	if driver.Name() != "xindu" {
		t.Fatalf("Name()=%q", driver.Name())
	}
	if _, ok := driver.(*XinduModel); !ok {
		t.Fatalf("driver type=%T, want *XinduModel", driver)
	}
	if _, ok := driver.NewInstance(map[string]string{"default": "http://other"}).(*XinduModel); !ok {
		t.Fatal("NewInstance did not return *XinduModel")
	}
}

func TestXinduProviderConfig(t *testing.T) {
	dir, restore := setupProviderTestDir(t, "xindu.json")
	defer restore()

	if err := InitProviderManager(dir); err != nil {
		t.Fatalf("InitProviderManager: %v", err)
	}
	provider := GetProviderManager().FindProvider("Xindu")
	if provider == nil {
		t.Fatal("Xindu provider not found")
	}
	if _, ok := provider.ModelDriver.(*XinduModel); !ok {
		t.Fatalf("ModelDriver=%T, want *XinduModel", provider.ModelDriver)
	}
	if got := provider.URL["default"]; got != "https://xindu.xyz/v1" {
		t.Errorf("default URL=%q", got)
	}
	if provider.URLSuffix.Chat != "chat/completions" || provider.URLSuffix.Models != "models" {
		t.Errorf("URLSuffix=%+v", provider.URLSuffix)
	}
	if len(provider.Models) != 0 {
		t.Errorf("models=%v, want dynamic discovery", provider.Models)
	}
}

func TestXinduChatSendsTenantAPIKeyAndToleratesBenignErrorField(t *testing.T) {
	withSSRFBypass(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" {
			t.Errorf("path=%s", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer sk-xindu-test" {
			t.Errorf("Authorization=%q", got)
		}
		var body struct {
			Model string `json:"model"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode request: %v", err)
		}
		if body.Model != "deepseek-v3.2" {
			t.Errorf("model=%q", body.Model)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":      "chat-xindu",
			"error":   false,
			"choices": []map[string]any{{"message": map[string]any{"content": "pong"}}},
			"usage":   map[string]any{"prompt_tokens": 4, "completion_tokens": 6, "total_tokens": 10},
		})
	}))
	defer srv.Close()

	usage := &common.ModelUsage{}
	resp, err := newXinduForTest(srv.URL).ChatWithMessages(
		t.Context(),
		"deepseek-v3.2",
		[]Message{{Role: "user", Content: "ping"}},
		&APIConfig{ApiKey: &xinduTestAPIKey},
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

func TestXinduListModelsSendsEmptyGetBodyAndFiltersCatalog(t *testing.T) {
	withSSRFBypass(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/models" {
			t.Errorf("%s %s", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer sk-xindu-test" {
			t.Errorf("Authorization=%q", got)
		}
		reqBytes, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read GET body: %v", err)
		}
		if len(reqBytes) != 0 {
			t.Errorf("GET /models sent unexpected body %q; WAFs reject non-empty GET bodies", string(reqBytes))
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{
				{
					"id":                       "deepseek-v3.2",
					"context_length":           131072,
					"max_output_tokens":        16384,
					"supported_endpoint_types": []string{"openai"},
				},
				{
					"id":                       "qwen-vl-max",
					"context_window":           65536,
					"max_completion_tokens":    8192,
					"supported_endpoint_types": []string{"openai", "image-generation"},
				},
				{
					"id":                       "custom-video-gen",
					"supported_endpoint_types": []string{"openai-video"},
				},
				{"id": "mock-test"},
				{"id": "gpt-image-1"},
				{"id": "sora-2"},
				{"id": "text-embedding-3-large"},
			},
		})
	}))
	defer srv.Close()

	driver := newXinduForTest(srv.URL)
	list, err := driver.ListModels(t.Context(), &APIConfig{ApiKey: &xinduTestAPIKey})
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if got := joinModelNames(list, ","); got != "deepseek-v3.2,qwen-vl-max" {
		t.Fatalf("models=%q, want deepseek-v3.2,qwen-vl-max", got)
	}
	if list[0].ContextLength == nil || *list[0].ContextLength != 131072 {
		t.Errorf("deepseek-v3.2 ContextLength=%v, want 131072", list[0].ContextLength)
	}
	if list[0].MaxOutput == nil || *list[0].MaxOutput != 16384 {
		t.Errorf("deepseek-v3.2 MaxOutput=%v, want 16384", list[0].MaxOutput)
	}
	if list[1].MaxOutput == nil || *list[1].MaxOutput != 8192 {
		t.Errorf("qwen-vl-max MaxOutput=%v, want 8192", list[1].MaxOutput)
	}

	if err := driver.CheckConnection(t.Context(), &APIConfig{ApiKey: &xinduTestAPIKey}); err != nil {
		t.Fatalf("CheckConnection: %v", err)
	}
}

func TestXinduListModelsReturnsStructuredAPIStatusError(t *testing.T) {
	withSSRFBypass(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"message":"invalid api key"}}`))
	}))
	defer srv.Close()

	_, err := newXinduForTest(srv.URL).ListModels(t.Context(), &APIConfig{ApiKey: &xinduTestAPIKey})
	if err == nil {
		t.Fatal("expected HTTP 401 error")
	}
	var statusErr *APIStatusError
	if !errors.As(err, &statusErr) || statusErr.Status != http.StatusUnauthorized {
		t.Fatalf("expected *APIStatusError with 401, got %T (%v)", err, err)
	}
	if strings.Contains(err.Error(), "invalid api key") {
		t.Errorf("error %q must hide upstream target response body", err.Error())
	}
}

func TestXinduRequiresAPIKeyAndBlocksPrivateHostsByDefault(t *testing.T) {
	driver := newXinduForTest("http://127.0.0.1:18080")
	if _, err := driver.ListModels(t.Context(), &APIConfig{}); err == nil || !strings.Contains(err.Error(), "api key is required") {
		t.Fatalf("expected api key required error, got %v", err)
	}

	t.Setenv(common.EnvAllowAnyHost, "false")
	if _, err := driver.ListModels(t.Context(), &APIConfig{ApiKey: &xinduTestAPIKey}); err == nil {
		t.Fatal("expected SSRF check to reject loopback base_url when EnvAllowAnyHost is false")
	}
}

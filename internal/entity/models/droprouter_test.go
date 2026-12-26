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
	"testing"
)

func newDropRouterForTest(baseURL string) *DropRouterModel {
	return NewDropRouterModel(
		map[string]string{"default": baseURL},
		URLSuffix{Chat: "chat/completions", Models: "models"},
	)
}

func TestDropRouterName(t *testing.T) {
	if got := newDropRouterForTest("http://unused").Name(); got != "droprouter" {
		t.Errorf("Name()=%q", got)
	}
}

func TestDropRouterFactory(t *testing.T) {
	driver, err := NewModelFactory().CreateModelDriver("droprouter", map[string]string{"default": "http://unused"}, URLSuffix{})
	if err != nil {
		t.Fatalf("CreateModelDriver: %v", err)
	}
	if _, ok := driver.(*DropRouterModel); !ok {
		t.Fatalf("driver type=%T, want *DropRouterModel", driver)
	}
	if _, ok := driver.NewInstance(map[string]string{"default": "http://other"}).(*DropRouterModel); !ok {
		t.Fatal("NewInstance did not return *DropRouterModel")
	}
}

func TestDropRouterProviderConfig(t *testing.T) {
	dir, restore := setupProviderTestDir(t, "droprouter.json")
	defer restore()

	if err := InitProviderManager(dir); err != nil {
		t.Fatalf("InitProviderManager: %v", err)
	}

	provider := GetProviderManager().FindProvider("DropRouter")
	if provider == nil {
		t.Fatal("DropRouter provider not found")
	}
	if _, ok := provider.ModelDriver.(*DropRouterModel); !ok {
		t.Fatalf("ModelDriver=%T, want *models.DropRouterModel", provider.ModelDriver)
	}
}

func TestDropRouterChatSendsAPIKey(t *testing.T) {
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
		if body.Model != "glm-5.4" {
			t.Errorf("model=%q", body.Model)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":      "chat-droprouter",
			"choices": []map[string]any{{"message": map[string]any{"content": "pong"}}},
			"usage":   map[string]any{"prompt_tokens": 3, "completion_tokens": 5, "total_tokens": 8},
		})
	}))
	defer srv.Close()

	usage := &common.ModelUsage{}
	resp, err := newDropRouterForTest(srv.URL).ChatWithMessages(
		t.Context(),
		"glm-5.4",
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

func TestDropRouterListModelsKeepsChatModels(t *testing.T) {
	withSSRFBypass(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/models" {
			t.Errorf("%s %s", r.Method, r.URL.Path)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{
				{"id": "glm-5.4", "type": "chat", "context_length": 128000, "capabilities": map[string]any{"max_output_tokens": 64000}},
				{"id": "an-image-model", "type": "image"},
				{"id": "a-video-model", "type": "video"},
				{"id": "an-embedding-model"},
				{"id": "deepseek-v4.1-flash", "type": "chat"},
			},
		})
	}))
	defer srv.Close()

	list, err := newDropRouterForTest(srv.URL).ListModels(t.Context(), &APIConfig{ApiKey: &testAPIKey})
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if got := joinModelNames(list, ","); got != "glm-5.4,deepseek-v4.1-flash" {
		t.Errorf("models=%s", got)
	}
	if first := list[0]; first.ContextLength == nil || *first.ContextLength != 128000 || first.MaxOutput == nil || *first.MaxOutput != 64000 {
		t.Errorf("limits=%v %v", first.ContextLength, first.MaxOutput)
	}
}

func TestDropRouterRefusesPrivateHosts(t *testing.T) {
	t.Setenv(common.EnvAllowAnyHost, "")
	called := false
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true }))
	defer srv.Close()

	if _, err := newDropRouterForTest(srv.URL).ListModels(t.Context(), &APIConfig{ApiKey: &testAPIKey}); err == nil || called {
		t.Fatalf("private host was reached: called=%v err=%v", called, err)
	}
}

func TestDropRouterCheckConnectionRejectsWrongKey(t *testing.T) {
	withSSRFBypass(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/key/status" {
			t.Errorf("%s %s", r.Method, r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer sk-gw-test" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	model := newDropRouterForTest(srv.URL)
	if err := model.CheckConnection(t.Context(), &APIConfig{ApiKey: &testAPIKey}); err != nil {
		t.Fatalf("CheckConnection: %v", err)
	}
	wrong := "wrong"
	if err := model.CheckConnection(t.Context(), &APIConfig{ApiKey: &wrong}); err == nil {
		t.Fatal("CheckConnection accepted a wrong key")
	}
}

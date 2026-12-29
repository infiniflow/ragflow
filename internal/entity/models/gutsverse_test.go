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

func newGutsVerseForTest(baseURL string) *GutsVerseModel {
	return NewGutsVerseModel(
		map[string]string{"default": baseURL},
		URLSuffix{Chat: "chat/completions", Models: "models"},
	)
}

func TestGutsVerseFactory(t *testing.T) {
	driver, err := NewModelFactory().CreateModelDriver("Guts Verse", map[string]string{"default": "http://unused"}, URLSuffix{})
	if err != nil {
		t.Fatalf("CreateModelDriver: %v", err)
	}
	if _, ok := driver.(*GutsVerseModel); !ok {
		t.Fatalf("driver type=%T, want *GutsVerseModel", driver)
	}
	if got := driver.Name(); got != "guts verse" {
		t.Errorf("Name()=%q", got)
	}
	if _, ok := driver.NewInstance(map[string]string{"default": "http://other"}).(*GutsVerseModel); !ok {
		t.Fatal("NewInstance did not return *GutsVerseModel")
	}
}

// The provider name in the shipped config has to match the factory case;
// otherwise it silently falls through to DummyModel.
func TestGutsVerseProviderConfig(t *testing.T) {
	dir, restore := setupProviderTestDir(t, "gutsverse.json")
	defer restore()

	if err := InitProviderManager(dir); err != nil {
		t.Fatalf("InitProviderManager: %v", err)
	}

	provider := GetProviderManager().FindProvider("Guts Verse")
	if provider == nil {
		t.Fatal("Guts Verse provider not found")
	}
	if _, ok := provider.ModelDriver.(*GutsVerseModel); !ok {
		t.Fatalf("ModelDriver=%T, want *GutsVerseModel", provider.ModelDriver)
	}
}

func TestGutsVerseChatSendsAPIKey(t *testing.T) {
	withSSRFBypass(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" {
			t.Errorf("path=%s", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer "+testAPIKey {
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
			"id":      "chat-gutsverse",
			"choices": []map[string]any{{"message": map[string]any{"content": "pong"}}},
			"usage":   map[string]any{"prompt_tokens": 3, "completion_tokens": 5, "total_tokens": 8},
		})
	}))
	defer srv.Close()

	usage := &common.ModelUsage{}
	resp, err := newGutsVerseForTest(srv.URL).ChatWithMessages(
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

// The response entries below are trimmed copies of the public model list.
func TestGutsVerseListModelsReadsDeclaredCapabilities(t *testing.T) {
	withSSRFBypass(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/models" {
			t.Errorf("%s %s", r.Method, r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"object":"list","data":[
			{"id":"deepseek-v4.1-flash","status":"ok","context_length":1000000,
			 "architecture":{"input_modalities":["text","image","file"],"output_modalities":["text"]},
			 "top_provider":{"max_completion_tokens":384000},"supported_parameters":["max_tokens","tools"]},
			{"id":"glm-5.4","context_length":1000000,
			 "architecture":{"input_modalities":["text"],"output_modalities":["text"]},
			 "top_provider":{"max_completion_tokens":131072},"supported_parameters":["max_tokens"]},
			{"id":"gpt-image-2.6",
			 "architecture":{"input_modalities":["text","image"],"output_modalities":["image"]}},
			{"id":"inactive-model","status":"offline",
			 "architecture":{"input_modalities":["text"],"output_modalities":["text"]}}
		]}`))
	}))
	defer srv.Close()

	list, err := newGutsVerseForTest(srv.URL).ListModels(t.Context(), &APIConfig{ApiKey: &testAPIKey})
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if got := joinModelNames(list, ","); got != "deepseek-v4.1-flash,glm-5.4" {
		t.Fatalf("models=%s", got)
	}
	flash, glm := list[0], list[1]
	if !slices.Equal(flash.ModelTypes, []string{modelTypeChat, modelTypeVision}) || !slices.Equal(glm.ModelTypes, []string{modelTypeChat}) {
		t.Errorf("types=%v %v", flash.ModelTypes, glm.ModelTypes)
	}
	if !slices.Contains(flash.Features, FeatureTools) || len(glm.Features) != 0 {
		t.Errorf("features=%v %v", flash.Features, glm.Features)
	}
	if flash.ContextLength == nil || *flash.ContextLength != 1000000 || flash.MaxOutput == nil || *flash.MaxOutput != 384000 {
		t.Errorf("limits=%v %v", flash.ContextLength, flash.MaxOutput)
	}
}

func TestGutsVerseCheckConnectionRejectsWrongKey(t *testing.T) {
	withSSRFBypass(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/key" {
			t.Errorf("%s %s", r.Method, r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer "+testAPIKey {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	model := newGutsVerseForTest(srv.URL)
	if err := model.CheckConnection(t.Context(), &APIConfig{ApiKey: &testAPIKey}); err != nil {
		t.Fatalf("CheckConnection: %v", err)
	}
	for _, key := range []string{"wrong", ""} {
		if err := model.CheckConnection(t.Context(), &APIConfig{ApiKey: &key}); err == nil {
			t.Errorf("CheckConnection accepted key %q", key)
		}
	}
}

func TestGutsVerseRefusesPrivateHosts(t *testing.T) {
	t.Setenv(common.EnvAllowAnyHost, "")
	called := false
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true }))
	defer srv.Close()

	if _, err := newGutsVerseForTest(srv.URL).ListModels(t.Context(), &APIConfig{ApiKey: &testAPIKey}); err == nil || called {
		t.Fatalf("private host was reached: called=%v err=%v", called, err)
	}
}

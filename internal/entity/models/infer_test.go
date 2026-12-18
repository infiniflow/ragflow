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

func newInferForTest(baseURL string) *InferModel {
	return NewInferModel(
		map[string]string{"default": baseURL},
		URLSuffix{Chat: "chat/completions", Models: "models"},
	)
}

func TestInferName(t *testing.T) {
	if got := newInferForTest("http://unused").Name(); got != "infer" {
		t.Errorf("Name()=%q", got)
	}
}

func TestInferFactory(t *testing.T) {
	driver, err := NewModelFactory().CreateModelDriver("infer", map[string]string{"default": "http://unused"}, URLSuffix{})
	if err != nil {
		t.Fatalf("CreateModelDriver: %v", err)
	}
	if _, ok := driver.(*InferModel); !ok {
		t.Fatalf("driver type=%T, want *InferModel", driver)
	}
	if _, ok := driver.NewInstance(map[string]string{"default": "http://other"}).(*InferModel); !ok {
		t.Fatal("NewInstance did not return *InferModel")
	}
}

func TestInferProviderConfig(t *testing.T) {
	dir, restore := setupProviderTestDir(t, "infer.json")
	defer restore()

	if err := InitProviderManager(dir); err != nil {
		t.Fatalf("InitProviderManager: %v", err)
	}

	provider := GetProviderManager().FindProvider("Infer")
	if provider == nil {
		t.Fatal("Infer provider not found")
	}
	if _, ok := provider.ModelDriver.(*InferModel); !ok {
		t.Fatalf("ModelDriver=%T, want *models.InferModel", provider.ModelDriver)
	}
}

func TestInferChatSendsAPIKey(t *testing.T) {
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
		if body.Model != "infer/claude-sonnet-5-5:low-cost" {
			t.Errorf("model=%q", body.Model)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":      "chat-infer",
			"choices": []map[string]any{{"message": map[string]any{"content": "pong"}}},
			"usage":   map[string]any{"prompt_tokens": 3, "completion_tokens": 5, "total_tokens": 8},
		})
	}))
	defer srv.Close()

	usage := &common.ModelUsage{}
	resp, err := newInferForTest(srv.URL).ChatWithMessages(
		t.Context(),
		"infer/claude-sonnet-5-5:low-cost",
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

func TestInferListModelsAndCheckConnection(t *testing.T) {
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
				{"id": "infer/claude-sonnet-5-5:low-cost", "object": "model", "relay": map[string]any{"tier": "low-cost", "generation": nil}},
				{"id": "infer/kling-3.0:stable", "object": "model", "relay": map[string]any{"tier": "stable", "generation": map[string]any{"unit": "generated_second"}}},
				{"id": "infer/gpt-6.2-sol:low-cost", "object": "model", "relay": map[string]any{"tier": "low-cost"}},
			},
		})
	}))
	defer srv.Close()

	model := newInferForTest(srv.URL)
	list, err := model.ListModels(t.Context(), &APIConfig{ApiKey: &testAPIKey})
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if joinModelNames(list, ",") != "infer/claude-sonnet-5-5:low-cost,infer/gpt-6.2-sol:low-cost" {
		t.Errorf("models=%v", list)
	}
	for _, item := range list {
		if len(item.ModelTypes) != 1 || item.ModelTypes[0] != "chat" {
			t.Errorf("%s model types=%v, want [chat]", item.Name, item.ModelTypes)
		}
	}
	if err := model.CheckConnection(t.Context(), &APIConfig{ApiKey: &testAPIKey}); err != nil {
		t.Fatalf("CheckConnection: %v", err)
	}
}

func TestInferRequiresAPIKey(t *testing.T) {
	empty := ""
	if _, err := newInferForTest("http://unused").ListModels(t.Context(), &APIConfig{ApiKey: &empty}); err == nil {
		t.Fatal("ListModels with an empty API key: want an error")
	}
}

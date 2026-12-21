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

func newUncensoredLabsForTest(baseURL string) *UncensoredLabsModel {
	return NewUncensoredLabsModel(
		map[string]string{"default": baseURL},
		URLSuffix{Chat: "chat/completions", Models: "models"},
	)
}

func TestUncensoredLabsName(t *testing.T) {
	if got := newUncensoredLabsForTest("http://unused").Name(); got != "uncensoredlabs" {
		t.Errorf("Name()=%q", got)
	}
}

func TestUncensoredLabsFactory(t *testing.T) {
	driver, err := NewModelFactory().CreateModelDriver("uncensoredlabs", map[string]string{"default": "http://unused"}, URLSuffix{})
	if err != nil {
		t.Fatalf("CreateModelDriver: %v", err)
	}
	if _, ok := driver.(*UncensoredLabsModel); !ok {
		t.Fatalf("driver type=%T, want *UncensoredLabsModel", driver)
	}
	if _, ok := driver.NewInstance(map[string]string{"default": "http://other"}).(*UncensoredLabsModel); !ok {
		t.Fatal("NewInstance did not return *UncensoredLabsModel")
	}
}

func TestUncensoredLabsProviderConfig(t *testing.T) {
	dir, restore := setupProviderTestDir(t, "uncensoredlabs.json")
	defer restore()

	if err := InitProviderManager(dir); err != nil {
		t.Fatalf("InitProviderManager: %v", err)
	}

	provider := GetProviderManager().FindProvider("UncensoredLabs")
	if provider == nil {
		t.Fatal("UncensoredLabs provider not found")
	}
	if _, ok := provider.ModelDriver.(*UncensoredLabsModel); !ok {
		t.Fatalf("ModelDriver=%T, want *models.UncensoredLabsModel", provider.ModelDriver)
	}
}

func TestUncensoredLabsChatSendsAPIKey(t *testing.T) {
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
		if body.Model != "deepseek-v4.1-flash-fast" {
			t.Errorf("model=%q", body.Model)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":      "chat-uncensoredlabs",
			"choices": []map[string]any{{"message": map[string]any{"content": "pong"}}},
			"usage":   map[string]any{"prompt_tokens": 3, "completion_tokens": 5, "total_tokens": 8},
		})
	}))
	defer srv.Close()

	usage := &common.ModelUsage{}
	resp, err := newUncensoredLabsForTest(srv.URL).ChatWithMessages(
		t.Context(),
		"deepseek-v4.1-flash-fast",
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

func TestUncensoredLabsListModelsAndCheckConnection(t *testing.T) {
	withSSRFBypass(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/models" {
			t.Errorf("%s %s", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer sk-gw-test" {
			t.Errorf("Authorization=%q", got)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{
				{"id": "deepseek-v4.1-flash-fast"},
				{"id": "deepseek-v4.1-flash-1017-abliterated"},
			},
		})
	}))
	defer srv.Close()

	model := newUncensoredLabsForTest(srv.URL)
	list, err := model.ListModels(t.Context(), &APIConfig{ApiKey: &testAPIKey})
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if joinModelNames(list, ",") != "deepseek-v4.1-flash-fast,deepseek-v4.1-flash-1017-abliterated" {
		t.Errorf("models=%v", list)
	}
	if err := model.CheckConnection(t.Context(), &APIConfig{ApiKey: &testAPIKey}); err != nil {
		t.Fatalf("CheckConnection: %v", err)
	}
}

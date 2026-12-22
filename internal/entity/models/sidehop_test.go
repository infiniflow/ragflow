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
	"strings"
	"testing"
)

// newSidehopForTest creates a SidehopModel instance for testing.
func newSidehopForTest(baseURL string) *SidehopModel {
	return NewSidehopModel(
		map[string]string{"default": baseURL},
		URLSuffix{Chat: "chat/completions", Models: "models"},
	)
}

// TestSidehopName tests the driver name.
func TestSidehopName(t *testing.T) {
	if got := newSidehopForTest("http://unused").Name(); got != "sidehop" {
		t.Errorf("Name()=%q", got)
	}
}

// TestSidehopFactory tests creating the driver from factory.
func TestSidehopFactory(t *testing.T) {
	driver, err := NewModelFactory().CreateModelDriver("sidehop", map[string]string{"default": "http://unused"}, URLSuffix{})
	if err != nil {
		t.Fatalf("CreateModelDriver: %v", err)
	}
	if _, ok := driver.(*SidehopModel); !ok {
		t.Fatalf("driver type=%T, want *SidehopModel", driver)
	}
	if _, ok := driver.NewInstance(map[string]string{"default": "http://other"}).(*SidehopModel); !ok {
		t.Fatal("NewInstance did not return *SidehopModel")
	}
}

// The shipped config must resolve to the Sidehop driver. CreateModelDriver
// dispatches on strings.ToLower(name), so the "Sidehop" provider name has
// to match the "sidehop" case; anything else silently falls through to
// DummyModel.
func TestSidehopProviderConfig(t *testing.T) {
	dir, restore := setupProviderTestDir(t, "sidehop.json")
	defer restore()

	if err := InitProviderManager(dir); err != nil {
		t.Fatalf("InitProviderManager: %v", err)
	}

	provider := GetProviderManager().FindProvider("Sidehop")
	if provider == nil {
		t.Fatal("Sidehop provider not found")
	}
	if _, ok := provider.ModelDriver.(*SidehopModel); !ok {
		t.Fatalf("ModelDriver=%T, want *models.SidehopModel", provider.ModelDriver)
	}
}

// TestSidehopChatSendsAPIKey tests chat completion authentication and that
// the model id reaches the API unchanged.
func TestSidehopChatSendsAPIKey(t *testing.T) {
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
		if body.Model != "glm-5.3" {
			t.Errorf("model=%q", body.Model)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":      "chat-sidehop",
			"choices": []map[string]any{{"message": map[string]any{"content": "pong"}}},
			"usage":   map[string]any{"prompt_tokens": 3, "completion_tokens": 5, "total_tokens": 8},
		})
	}))
	defer srv.Close()

	usage := &common.ModelUsage{}
	resp, err := newSidehopForTest(srv.URL).ChatWithMessages(
		t.Context(),
		"glm-5.3",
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

// TestSidehopListModelsAndCheckConnection tests model listing and connectivity check.
func TestSidehopListModelsAndCheckConnection(t *testing.T) {
	withSSRFBypass(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/models" {
			t.Errorf("%s %s", r.Method, r.URL.Path)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{
				{"id": "glm-5.3"},
				{"id": "gpt-oss-20b"},
			},
		})
	}))
	defer srv.Close()

	model := newSidehopForTest(srv.URL)
	list, err := model.ListModels(t.Context(), &APIConfig{ApiKey: &testAPIKey})
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if joinModelNames(list, ",") != "glm-5.3,gpt-oss-20b" {
		t.Errorf("models=%v", list)
	}
	if err := model.CheckConnection(t.Context(), &APIConfig{ApiKey: &testAPIKey}); err != nil {
		t.Fatalf("CheckConnection: %v", err)
	}
}

// TestSidehopRejectsBlankAPIKey tests that the driver requires an API key.
func TestSidehopRejectsBlankAPIKey(t *testing.T) {
	model := newSidehopForTest("http://127.0.0.1:1")
	blank := "  "
	for name, apiConfig := range map[string]*APIConfig{"nil": nil, "blank": {ApiKey: &blank}} {
		t.Run(name, func(t *testing.T) {
			_, listErr := model.ListModels(t.Context(), apiConfig)
			checkErr := model.CheckConnection(t.Context(), apiConfig)
			for call, err := range map[string]error{"ListModels": listErr, "CheckConnection": checkErr} {
				if err == nil || !strings.Contains(err.Error(), "api key is required") {
					t.Errorf("%s: err=%v, want api key is required", call, err)
				}
			}
		})
	}
}

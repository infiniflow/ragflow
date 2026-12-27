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

func newVoightForTest(baseURL string) *VoightModel {
	return NewVoightModel(
		map[string]string{"default": baseURL},
		URLSuffix{Chat: "chat/completions", Models: "models"},
	)
}

func TestVoightName(t *testing.T) {
	if got := newVoightForTest("http://unused").Name(); got != "voight" {
		t.Errorf("Name()=%q", got)
	}
}

func TestVoightFactory(t *testing.T) {
	driver, err := NewModelFactory().CreateModelDriver("voight", map[string]string{"default": "http://unused"}, URLSuffix{})
	if err != nil {
		t.Fatalf("CreateModelDriver: %v", err)
	}
	if _, ok := driver.(*VoightModel); !ok {
		t.Fatalf("driver type=%T, want *VoightModel", driver)
	}
	if _, ok := driver.NewInstance(map[string]string{"default": "http://other"}).(*VoightModel); !ok {
		t.Fatal("NewInstance did not return *VoightModel")
	}
}

func TestVoightProviderConfig(t *testing.T) {
	dir, restore := setupProviderTestDir(t, "voight.json")
	defer restore()

	if err := InitProviderManager(dir); err != nil {
		t.Fatalf("InitProviderManager: %v", err)
	}

	provider := GetProviderManager().FindProvider("Voight")
	if provider == nil {
		t.Fatal("Voight provider not found")
	}
	if _, ok := provider.ModelDriver.(*VoightModel); !ok {
		t.Fatalf("ModelDriver=%T, want *models.VoightModel", provider.ModelDriver)
	}
}

func TestVoightChatSendsAPIKey(t *testing.T) {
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
		if body.Model != "z-ai/glm-5.3-flash" {
			t.Errorf("model=%q", body.Model)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":      "chat-voight",
			"choices": []map[string]any{{"message": map[string]any{"content": "pong"}}},
			"usage":   map[string]any{"prompt_tokens": 3, "completion_tokens": 5, "total_tokens": 8},
		})
	}))
	defer srv.Close()

	usage := &common.ModelUsage{}
	resp, err := newVoightForTest(srv.URL).ChatWithMessages(
		t.Context(),
		"z-ai/glm-5.3-flash",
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

func TestVoightListModelsAndCheckConnection(t *testing.T) {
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
				{"id": "qwen/qwen4-35b-a3b"},
				{"id": "z-ai/glm-5.3-flash"},
			},
		})
	}))
	defer srv.Close()

	model := newVoightForTest(srv.URL)
	list, err := model.ListModels(t.Context(), &APIConfig{ApiKey: &testAPIKey})
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if joinModelNames(list, ",") != "qwen/qwen4-35b-a3b,z-ai/glm-5.3-flash" {
		t.Errorf("models=%v", list)
	}
	if err := model.CheckConnection(t.Context(), &APIConfig{ApiKey: &testAPIKey}); err != nil {
		t.Fatalf("CheckConnection: %v", err)
	}
}

func TestVoightRejectsPrivateHosts(t *testing.T) {
	t.Setenv(common.EnvAllowAnyHost, "false")
	requests := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests++
		_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{}})
	}))
	defer srv.Close()

	private := map[string]string{"default": srv.URL}
	drivers := map[string]ModelDriver{
		"default":     newVoightForTest(srv.URL),
		"replacement": newVoightForTest("https://gateway.voight.xyz/v1").NewInstance(private),
	}
	for name, driver := range drivers {
		t.Run(name, func(t *testing.T) {
			if _, err := driver.ListModels(t.Context(), &APIConfig{ApiKey: &testAPIKey}); err == nil {
				t.Error("ListModels accepted a loopback base URL")
			}
			_, err := driver.ChatWithMessages(t.Context(), "z-ai/glm-5.3-flash", []Message{{Role: "user", Content: "ping"}}, &APIConfig{ApiKey: &testAPIKey}, nil, &common.ModelUsage{})
			if err == nil {
				t.Error("ChatWithMessages accepted a loopback base URL")
			}
		})
	}
	if requests != 0 {
		t.Errorf("requests=%d, want 0", requests)
	}
}

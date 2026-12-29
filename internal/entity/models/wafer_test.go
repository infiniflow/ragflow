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

func newWaferForTest(baseURL string) *WaferModel {
	return NewWaferModel(
		map[string]string{"default": baseURL},
		URLSuffix{Chat: "chat/completions", Models: "models"},
	)
}

func TestWaferName(t *testing.T) {
	if got := newWaferForTest("http://unused").Name(); got != "wafer" {
		t.Errorf("Name()=%q", got)
	}
}

func TestWaferFactory(t *testing.T) {
	driver, err := NewModelFactory().CreateModelDriver("wafer", map[string]string{"default": "http://unused"}, URLSuffix{})
	if err != nil {
		t.Fatalf("CreateModelDriver: %v", err)
	}
	if _, ok := driver.(*WaferModel); !ok {
		t.Fatalf("driver type=%T, want *WaferModel", driver)
	}
	if _, ok := driver.NewInstance(map[string]string{"default": "http://other"}).(*WaferModel); !ok {
		t.Fatal("NewInstance did not return *WaferModel")
	}
}

func TestWaferProviderConfig(t *testing.T) {
	dir, restore := setupProviderTestDir(t, "wafer.json")
	defer restore()

	if err := InitProviderManager(dir); err != nil {
		t.Fatalf("InitProviderManager: %v", err)
	}

	provider := GetProviderManager().FindProvider("Wafer")
	if provider == nil {
		t.Fatal("Wafer provider not found")
	}
	if _, ok := provider.ModelDriver.(*WaferModel); !ok {
		t.Fatalf("ModelDriver=%T, want *models.WaferModel", provider.ModelDriver)
	}
}

func TestWaferChatSendsAPIKey(t *testing.T) {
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
		if body.Model != "GLM-5.3" {
			t.Errorf("model=%q", body.Model)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":      "chat-wafer",
			"choices": []map[string]any{{"message": map[string]any{"content": "pong"}}},
			"usage":   map[string]any{"prompt_tokens": 3, "completion_tokens": 5, "total_tokens": 8},
		})
	}))
	defer srv.Close()

	usage := &common.ModelUsage{}
	resp, err := newWaferForTest(srv.URL).ChatWithMessages(
		t.Context(),
		"GLM-5.3",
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

func TestWaferListModelsAndCheckConnection(t *testing.T) {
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
				{"id": "GLM-5.3"},
				{"id": "Kimi-K3.1-Pro"},
			},
		})
	}))
	defer srv.Close()

	model := newWaferForTest(srv.URL)
	list, err := model.ListModels(t.Context(), &APIConfig{ApiKey: &testAPIKey})
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if joinModelNames(list, ",") != "GLM-5.3,Kimi-K3.1-Pro" {
		t.Errorf("models=%v", list)
	}
	if err := model.CheckConnection(t.Context(), &APIConfig{ApiKey: &testAPIKey}); err != nil {
		t.Fatalf("CheckConnection: %v", err)
	}
}

func TestWaferListModelsReadsEachModelsLimits(t *testing.T) {
	withSSRFBypass(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{
				{"id": "GLM-5.3-Flash", "wafer": map[string]any{"context_length": 1048576, "max_output_tokens": 196608}},
				{"id": "DeepSeek-V4-Pro", "wafer": map[string]any{"context_length": 1048576, "max_output_tokens": nil}},
				{"id": "No-Card"},
			},
		})
	}))
	defer srv.Close()

	list, err := newWaferForTest(srv.URL).ListModels(t.Context(), &APIConfig{ApiKey: &testAPIKey})
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if joinModelNames(list, ",") != "GLM-5.3-Flash,DeepSeek-V4-Pro,No-Card" {
		t.Fatalf("models=%v", list)
	}
	limit := func(v *int) int {
		if v == nil {
			return 0
		}
		return *v
	}
	want := [][2]int{{1048576, 196608}, {1048576, 0}, {0, 0}}
	for i, model := range list {
		if got := [2]int{limit(model.ContextLength), limit(model.MaxOutput)}; got != want[i] {
			t.Errorf("%s limits=%v, want %v", model.Name, got, want[i])
		}
		if !model.ModelTypesInferred {
			t.Errorf("%s: types must stay marked as inferred, so the bundled catalog's types apply", model.Name)
		}
	}
}

// A live entry that omits a limit keeps the one the bundled catalog sets, so a
// refreshed listing never drops a limit the catalog knows. A limit the API
// reports still wins, including one that differs from the catalog's, and an id
// outside the catalog stays without one.
func TestWaferListModelsFallsBackToTheCatalogLimits(t *testing.T) {
	withSSRFBypass(t)
	dir, restore := setupProviderTestDir(t, "wafer.json")
	defer restore()
	if err := InitProviderManager(dir); err != nil {
		t.Fatalf("InitProviderManager: %v", err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{
				{"id": "GLM-5.3-Flash"},
				{"id": "Qwen3.8-27B", "wafer": map[string]any{"context_length": 131072}},
				{"id": "DeepSeek-V4-Pro", "wafer": map[string]any{"context_length": 1048576, "max_output_tokens": nil}},
				{"id": "Kimi-K3", "wafer": map[string]any{"context_length": 262144, "max_output_tokens": 8192}},
				{"id": "No-Card"},
			},
		})
	}))
	defer srv.Close()

	list, err := newWaferForTest(srv.URL).ListModels(t.Context(), &APIConfig{ApiKey: &testAPIKey})
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if joinModelNames(list, ",") != "GLM-5.3-Flash,Qwen3.8-27B,DeepSeek-V4-Pro,Kimi-K3,No-Card" {
		t.Fatalf("models=%v", list)
	}
	limit := func(v *int) int {
		if v == nil {
			return 0
		}
		return *v
	}
	want := [][2]int{{1048576, 196608}, {131072, 120000}, {1048576, 0}, {262144, 8192}, {0, 0}}
	for i, model := range list {
		if got := [2]int{limit(model.ContextLength), limit(model.MaxOutput)}; got != want[i] {
			t.Errorf("%s limits=%v, want %v", model.Name, got, want[i])
		}
	}
}

// A 200 response with no model list is not a working endpoint: the listing
// fails the way the shared OpenAI-compatible driver fails it, and so does the
// connection check. An empty list is a valid answer.
func TestWaferListModelsRejectsAResponseWithoutAList(t *testing.T) {
	withSSRFBypass(t)
	for _, body := range []string{`{}`, `null`, `{"data":null}`} {
		model := newWaferForTest(newStaticBodyServer(t, body).URL)
		if _, err := model.ListModels(t.Context(), &APIConfig{ApiKey: &testAPIKey}); err == nil || !strings.Contains(err.Error(), "invalid models list format") {
			t.Errorf("ListModels on %s: err=%v, want an invalid models list format error", body, err)
		}
		if err := model.CheckConnection(t.Context(), &APIConfig{ApiKey: &testAPIKey}); err == nil {
			t.Errorf("CheckConnection on %s accepted a response with no model list", body)
		}
	}

	list, err := newWaferForTest(newStaticBodyServer(t, `{"data":[]}`).URL).ListModels(t.Context(), &APIConfig{ApiKey: &testAPIKey})
	if err != nil || len(list) != 0 {
		t.Errorf("ListModels on an empty list: models=%v err=%v, want no models and no error", list, err)
	}
}

func TestWaferRefusesAPrivateBaseURL(t *testing.T) {
	t.Setenv(common.EnvAllowAnyHost, "")
	reached := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached = true
		_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{{"id": "GLM-5.3"}}})
	}))
	defer srv.Close()

	model := newWaferForTest(srv.URL)
	if _, err := model.ListModels(t.Context(), &APIConfig{ApiKey: &testAPIKey}); err == nil || !strings.Contains(err.Error(), "non-public address") {
		t.Errorf("ListModels on a loopback base URL: err=%v, want a non-public address refusal", err)
	}
	_, err := model.ChatWithMessages(t.Context(), "GLM-5.3", []Message{{Role: "user", Content: "ping"}}, &APIConfig{ApiKey: &testAPIKey}, nil, &common.ModelUsage{})
	if err == nil || !strings.Contains(err.Error(), "non-public address") {
		t.Errorf("ChatWithMessages on a loopback base URL: err=%v, want a non-public address refusal", err)
	}
	if reached {
		t.Error("the loopback server was reached")
	}
}

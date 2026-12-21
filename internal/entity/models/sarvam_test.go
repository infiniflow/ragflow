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
	"os"
	"path/filepath"
	"ragflow/internal/common"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func newSarvamForTest(baseURL string) *SarvamModel {
	return NewSarvamModel(
		map[string]string{"default": baseURL},
		URLSuffix{Chat: "chat/completions", Models: "models"},
	)
}

func TestSarvamName(t *testing.T) {
	if got := newSarvamForTest("http://unused").Name(); got != "sarvam" {
		t.Errorf("Name()=%q", got)
	}
}

func TestSarvamFactory(t *testing.T) {
	driver, err := NewModelFactory().CreateModelDriver("sarvam", map[string]string{"default": "http://unused"}, URLSuffix{})
	if err != nil {
		t.Fatalf("CreateModelDriver: %v", err)
	}
	if _, ok := driver.(*SarvamModel); !ok {
		t.Fatalf("driver type=%T, want *SarvamModel", driver)
	}
	if _, ok := driver.NewInstance(map[string]string{"default": "http://other"}).(*SarvamModel); !ok {
		t.Fatal("NewInstance did not return *SarvamModel")
	}
}

func TestSarvamProviderConfig(t *testing.T) {
	dir, restore := setupProviderTestDir(t, "sarvam.json")
	defer restore()

	if err := InitProviderManager(dir); err != nil {
		t.Fatalf("InitProviderManager: %v", err)
	}

	provider := GetProviderManager().FindProvider("Sarvam")
	if provider == nil {
		t.Fatal("Sarvam provider not found")
	}
	if _, ok := provider.ModelDriver.(*SarvamModel); !ok {
		t.Fatalf("ModelDriver=%T, want *models.SarvamModel", provider.ModelDriver)
	}
}

func TestSarvamCatalogOnlyServerlessModels(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "conf", "models", "sarvam.json"))
	if err != nil {
		t.Fatalf("read sarvam.json: %v", err)
	}

	var conf struct {
		Models []struct {
			Name string `json:"name"`
		} `json:"models"`
	}
	if err := json.Unmarshal(raw, &conf); err != nil {
		t.Fatalf("unmarshal sarvam.json: %v", err)
	}

	got := make([]string, len(conf.Models))
	for i, model := range conf.Models {
		got[i] = model.Name
	}
	want := []string{
		"sarvam-105b",
		"sarvam-105b-conversations",
		"glm5.3",
		"glm5.3-flash",
		"gemma4",
		"deepseekv4.1-flash-1017",
		"deepseekv4.1-flash-1017-interactive",
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("models=%v, want the seven serverless models %v", got, want)
	}
}

func TestSarvamV2Endpoint(t *testing.T) {
	model := newSarvamForTest("https://api.sarvam.ai/v2")

	url, err := model.baseModel.EndpointURL(&APIConfig{ApiKey: &testAPIKey}, "chat/completions")
	if err != nil {
		t.Fatalf("EndpointURL: %v", err)
	}
	if url != "https://api.sarvam.ai/v2/chat/completions" {
		t.Errorf("url=%q", url)
	}
}

func TestSarvamChatSendsAPIKey(t *testing.T) {
	withSSRFBypass(t)
	var userAgent string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		userAgent = r.Header.Get("User-Agent")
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
		if body.Model != "sarvam-105b" {
			t.Errorf("model=%q", body.Model)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":      "chat-sarvam",
			"choices": []map[string]any{{"message": map[string]any{"content": "pong"}}},
			"usage":   map[string]any{"prompt_tokens": 3, "completion_tokens": 5, "total_tokens": 8},
		})
	}))
	defer srv.Close()

	usage := &common.ModelUsage{}
	resp, err := newSarvamForTest(srv.URL).ChatWithMessages(
		t.Context(),
		"sarvam-105b",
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
	if !strings.HasPrefix(userAgent, "ragflow/") || !strings.Contains(userAgent, " Go/") {
		t.Errorf("User-Agent=%q, want ragflow/<version> Go/<go-version>", userAgent)
	}
}

func TestSarvamUserAgentFormat(t *testing.T) {
	req, err := http.NewRequest(http.MethodPost, "https://api.sarvam.ai/v2/chat/completions", nil)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}

	applySarvamUserAgent(req)

	want := "ragflow/" + common.GetRAGFlowVersion() + " Go/" + strings.TrimPrefix(runtime.Version(), "go")
	if got := req.Header.Get("User-Agent"); got != want {
		t.Errorf("User-Agent=%q, want %q", got, want)
	}
}

func TestSarvamUserAgentPreservesCallerValue(t *testing.T) {
	req, err := http.NewRequest(http.MethodPost, "https://api.sarvam.ai/v2/chat/completions", nil)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	req.Header.Set("User-Agent", "caller-app/1.0")

	applySarvamUserAgent(req)

	if got := req.Header.Get("User-Agent"); got != "caller-app/1.0" {
		t.Errorf("User-Agent=%q, want the caller value preserved", got)
	}
}

func TestSarvamUserAgentPreservesExplicitlyEmptyValue(t *testing.T) {
	req, err := http.NewRequest(http.MethodPost, "https://api.sarvam.ai/v2/chat/completions", nil)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	req.Header.Set("User-Agent", "")

	applySarvamUserAgent(req)

	if got, ok := req.Header["User-Agent"]; !ok || len(got) != 1 || got[0] != "" {
		t.Errorf("User-Agent=%q (present=%v), want the explicitly empty value preserved", got, ok)
	}
}

func TestSarvamUserAgentNilHeader(t *testing.T) {
	req := &http.Request{Method: http.MethodPost}

	applySarvamUserAgent(req)

	if got := req.Header.Get("User-Agent"); !strings.HasPrefix(got, "ragflow/") {
		t.Errorf("User-Agent=%q, want ragflow/<version> Go/<go-version>", got)
	}
}

func TestSarvamListModelsAndCheckConnection(t *testing.T) {
	withSSRFBypass(t)
	var userAgent string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		userAgent = r.Header.Get("User-Agent")
		if r.Method != http.MethodGet || r.URL.Path != "/models" {
			t.Errorf("%s %s", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer sk-gw-test" {
			t.Errorf("Authorization=%q", got)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{
				{"id": "sarvam-105b", "type": "chat", "supports_image_input": false, "context_length": 128000},
				{"id": "glm5.3-flash", "type": "chat", "supports_image_input": true},
				{"id": "kimi-k3.1-pro", "type": "chat", "supports_image_input": true},
				{"id": "sarvam-prism", "type": "decision"},
				{"id": "embeddinggemma-2", "type": "embedding"},
				{"id": "glm5.3"},
				{"id": "clef"}, // no declared type, inferred as decision: dropped
			},
		})
	}))
	defer srv.Close()

	model := newSarvamForTest(srv.URL)
	list, err := model.ListModels(t.Context(), &APIConfig{ApiKey: &testAPIKey})
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	// Decision and embedding models, declared or inferred, are dropped: this
	// driver serves chat only.
	if joinModelNames(list, ",") != "sarvam-105b,glm5.3-flash,kimi-k3.1-pro,glm5.3" {
		t.Errorf("models=%v", list)
	}
	want := map[string]struct {
		types    string
		inferred bool
	}{
		"sarvam-105b":   {"chat", false},
		"glm5.3-flash":  {"chat,vlm", false},
		"kimi-k3.1-pro": {"chat,vlm", false},
		"glm5.3":        {"chat", true}, // no declared type: inferred from the name
	}
	for _, m := range list {
		w := want[m.Name]
		if got := strings.Join(m.ModelTypes, ","); got != w.types || m.ModelTypesInferred != w.inferred {
			t.Errorf("%s: types=%s inferred=%v, want %s inferred=%v", m.Name, got, m.ModelTypesInferred, w.types, w.inferred)
		}
	}
	if list[0].ContextLength == nil || *list[0].ContextLength != 128000 {
		t.Errorf("sarvam-105b context_length=%v", list[0].ContextLength)
	}
	if err := model.CheckConnection(t.Context(), &APIConfig{ApiKey: &testAPIKey}); err != nil {
		t.Fatalf("CheckConnection: %v", err)
	}
	if !strings.HasPrefix(userAgent, "ragflow/") || !strings.Contains(userAgent, " Go/") {
		t.Errorf("User-Agent=%q, want ragflow/<version> Go/<go-version>", userAgent)
	}
}

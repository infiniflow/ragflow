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
	"net/http"
	"net/http/httptest"
	"testing"

	"ragflow/internal/common"
)

var saettaAISpec = compatibleProviderSpec{
	name: "saetta ai", configFile: "saettaai.json", chatModel: "saetta-ai",
	construct: registerDriver(NewSaettaAIModel),
}

func TestSaettaAIProvider(t *testing.T) {
	testCompatibleProvider(t, saettaAISpec)
}

// The live list gives the name only. The limits and the image input have to
// come from the bundled catalog, or the model would be added without images.
func TestSaettaAIListsCatalogDetails(t *testing.T) {
	dir, restore := setupProviderTestDir(t, saettaAISpec.configFile)
	t.Cleanup(restore)
	if err := InitProviderManager(dir); err != nil {
		t.Fatal(err)
	}
	spec := saettaAISpec
	spec.modelList = `{"object":"list","data":[{"id":"saetta-ai","object":"model","created":1798329600,"owned_by":"saetta"}]}`
	listed, err := newCompatibleGateway(t, spec).driver.ListModels(t.Context(), &APIConfig{ApiKey: &testAPIKey})
	if err != nil {
		t.Fatal(err)
	}
	assertListedModels(t, listed, []ListModelResponse{{
		Name: "saetta-ai", ContextLength: ptr(220000), MaxOutput: ptr(32768),
		ModelTypes: []string{modelTypeChat, modelTypeVision},
	}})
}

func TestSaettaAIEffort(t *testing.T) {
	gateway := newCompatibleGateway(t, saettaAISpec)
	for _, tc := range []struct {
		name     string
		cfg      *ChatConfig
		effort   any
		thinking any
	}{
		{name: "no settings"},
		{name: "effort", cfg: &ChatConfig{Effort: ptr(" High ")}, effort: "high"},
		{name: "thinking and effort", cfg: &ChatConfig{Thinking: ptr(true), Effort: ptr("max")}, effort: "max", thinking: "enabled"},
		{name: "thinking off wins", cfg: &ChatConfig{Thinking: ptr(false), Effort: ptr("max")}, thinking: "disabled"},
		{name: "unknown effort", cfg: &ChatConfig{Effort: ptr("extreme")}},
	} {
		for _, stream := range []bool{false, true} {
			body := gateway.sentChatBody(t, saettaAISpec.chatModel, tc.cfg, stream)
			if body["reasoning_effort"] != tc.effort {
				t.Errorf("%s (stream=%t): reasoning_effort=%v, want %v", tc.name, stream, body["reasoning_effort"], tc.effort)
			}
			var thinking any
			if field, ok := body["thinking"].(map[string]any); ok {
				thinking = field["type"]
			}
			if thinking != tc.thinking {
				t.Errorf("%s (stream=%t): thinking=%v, want %v", tc.name, stream, thinking, tc.thinking)
			}
		}
	}
}

func TestSaettaAICheckConnectionRejectsWrongKey(t *testing.T) {
	withSSRFBypass(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/models" {
			t.Errorf("%s %s", r.Method, r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer "+testAPIKey {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"data":[{"id":"saetta-ai"}]}`))
	}))
	defer srv.Close()

	model := saettaAISpec.driver(srv.URL)
	if err := model.CheckConnection(t.Context(), &APIConfig{ApiKey: &testAPIKey}); err != nil {
		t.Fatalf("CheckConnection: %v", err)
	}
	for _, key := range []string{"wrong", ""} {
		if err := model.CheckConnection(t.Context(), &APIConfig{ApiKey: &key}); err == nil {
			t.Errorf("CheckConnection accepted key %q", key)
		}
	}
}

func TestSaettaAIRefusesPrivateHosts(t *testing.T) {
	t.Setenv(common.EnvAllowAnyHost, "")
	called := false
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true }))
	defer srv.Close()

	if _, err := saettaAISpec.driver(srv.URL).ListModels(t.Context(), &APIConfig{ApiKey: &testAPIKey}); err == nil || called {
		t.Fatalf("private host was reached: called=%v err=%v", called, err)
	}
}

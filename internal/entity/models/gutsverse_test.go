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

var gutsVerseSpec = compatibleProviderSpec{
	name: "guts verse", configFile: "gutsverse.json", chatModel: "deepseek-v4.1-flash",
	construct: registerDriver(NewGutsVerseModel),
	// Trimmed copies of entries in the public model list. The image model and
	// the offline model are left out of the listing.
	modelList: `{"object":"list","data":[
		{"id":"deepseek-v4.1-flash","status":"ok","context_length":1000000,
		 "architecture":{"input_modalities":["text","image","file"],"output_modalities":["text"]},
		 "top_provider":{"max_completion_tokens":384000},"supported_parameters":["max_tokens","tools"]},
		{"id":"text-only","context_length":200000,
		 "architecture":{"input_modalities":["text"],"output_modalities":["text"]},
		 "top_provider":{"max_completion_tokens":8192},"supported_parameters":["max_tokens"]},
		{"id":"gpt-image-2.6",
		 "architecture":{"input_modalities":["text","image"],"output_modalities":["image"]}},
		{"id":"inactive-model","status":"offline",
		 "architecture":{"input_modalities":["text"],"output_modalities":["text"]}}
	]}`,
	wantModels: []ListModelResponse{
		{
			Name: "deepseek-v4.1-flash", ContextLength: ptr(1000000), MaxOutput: ptr(384000),
			ModelTypes: []string{modelTypeChat, modelTypeVision}, Features: []string{FeatureTools}, FeaturesDeclared: true,
		},
		{
			Name: "text-only", ContextLength: ptr(200000), MaxOutput: ptr(8192),
			ModelTypes: []string{modelTypeChat}, FeaturesDeclared: true,
		},
	},
}

func TestGutsVerseProvider(t *testing.T) {
	testCompatibleProvider(t, gutsVerseSpec)
}

// Limits that the live list omits or sets to zero come from the bundled catalog.
func TestGutsVerseKeepsCatalogLimits(t *testing.T) {
	dir, restore := setupProviderTestDir(t, gutsVerseSpec.configFile)
	t.Cleanup(restore)
	if err := InitProviderManager(dir); err != nil {
		t.Fatal(err)
	}
	spec := gutsVerseSpec
	spec.modelList = `{"data":[{"id":"glm-5.4"},{"id":"glm-5.4","context_length":0,"top_provider":{"max_completion_tokens":0}}]}`
	listed, err := newCompatibleGateway(t, spec).driver.ListModels(t.Context(), &APIConfig{ApiKey: &testAPIKey})
	if err != nil {
		t.Fatal(err)
	}
	want := ListModelResponse{Name: "glm-5.4", ContextLength: ptr(1000000), MaxOutput: ptr(131072), ModelTypes: []string{modelTypeChat}}
	assertListedModels(t, listed, []ListModelResponse{want, want})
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

	model := gutsVerseSpec.driver(srv.URL)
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

	if _, err := gutsVerseSpec.driver(srv.URL).ListModels(t.Context(), &APIConfig{ApiKey: &testAPIKey}); err == nil || called {
		t.Fatalf("private host was reached: called=%v err=%v", called, err)
	}
}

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

var oaklmSpec = compatibleProviderSpec{
	name: "oaklm", configFile: "oaklm.json", chatModel: "deepseek-v4.1-flash-1214",
	construct: registerDriver(NewOaklmModel),
	// Trimmed copies of entries in the live model list, and one model that the
	// bundled catalog does not know.
	modelList: `{"object":"list","data":[
		{"id":"deepseek-v4.1-flash-1214","context_length":1000000,"max_output_tokens":16384,
		 "architecture":{"input_modalities":["text","image"],"output_modalities":["text"]},
		 "supported_parameters":["max_tokens","tools","tool_choice"]},
		{"id":"glm-5.3","context_length":1000000,"max_output_tokens":8192,
		 "architecture":{"input_modalities":["text"],"output_modalities":["text"]},
		 "supported_parameters":["max_tokens","tools","tool_choice"]},
		{"id":"new-model","context_length":200000,"max_output_tokens":4096,
		 "architecture":{"input_modalities":["text"],"output_modalities":["text"]},
		 "supported_parameters":["max_tokens"]}
	]}`,
	wantModels: []ListModelResponse{
		{
			Name: "deepseek-v4.1-flash-1214", ContextLength: ptr(1000000), MaxOutput: ptr(16384),
			ModelTypes: []string{modelTypeChat, modelTypeVision}, Features: []string{FeatureTools}, FeaturesDeclared: true,
		},
		{
			Name: "glm-5.3", ContextLength: ptr(1000000), MaxOutput: ptr(8192),
			ModelTypes: []string{modelTypeChat}, Features: []string{FeatureTools}, FeaturesDeclared: true,
		},
		{
			Name: "new-model", ContextLength: ptr(200000), MaxOutput: ptr(4096),
			ModelTypes: []string{modelTypeChat}, FeaturesDeclared: true,
		},
	},
}

func TestOaklmProvider(t *testing.T) {
	testCompatibleProvider(t, oaklmSpec)
}

func TestOaklmCheckConnectionRejectsWrongKey(t *testing.T) {
	withSSRFBypass(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/models" {
			t.Errorf("%s %s", r.Method, r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer "+testAPIKey {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(oaklmSpec.modelList))
	}))
	defer srv.Close()

	model := oaklmSpec.driver(srv.URL)
	if err := model.CheckConnection(t.Context(), &APIConfig{ApiKey: &testAPIKey}); err != nil {
		t.Fatalf("CheckConnection: %v", err)
	}
	for _, key := range []string{"wrong", ""} {
		if err := model.CheckConnection(t.Context(), &APIConfig{ApiKey: &key}); err == nil {
			t.Errorf("CheckConnection accepted key %q", key)
		}
	}
}

func TestOaklmRefusesPrivateHosts(t *testing.T) {
	t.Setenv(common.EnvAllowAnyHost, "")
	called := false
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true }))
	defer srv.Close()

	if _, err := oaklmSpec.driver(srv.URL).ListModels(t.Context(), &APIConfig{ApiKey: &testAPIKey}); err == nil || called {
		t.Fatalf("private host was reached: called=%v err=%v", called, err)
	}
}

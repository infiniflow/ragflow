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
	"ragflow/internal/common"
	"slices"
	"testing"
)

var ainestraSpec = compatibleProviderSpec{
	name:        "ainestra",
	catalogName: ainestraProviderName,
	configFile:  "ainestra.json",
	chatModel:   "claude-max/claude-opus-5-6",
	construct: func(baseURL map[string]string, urlSuffix URLSuffix) ModelDriver {
		return NewAinestraModel(baseURL, urlSuffix)
	},
}

type expectedAinestraModel struct {
	name           string
	ctxLen         int
	maxOutput      int
	types          []string
	features       []string
	inferred       bool
	explicitNoTool bool
}

func setupAinestraCatalog(t *testing.T) {
	t.Helper()
	saved := GetProviderManager()
	t.Cleanup(func() { setProviderManager(saved) })
	dir, restore := setupProviderTestDir(t, "ainestra.json")
	t.Cleanup(restore)
	if err := InitProviderManager(dir); err != nil {
		t.Fatalf("InitProviderManager: %v", err)
	}
}

func assertIntPtr(t *testing.T, label string, got *int, want int) {
	t.Helper()
	if want == 0 {
		if got != nil {
			t.Errorf("%s=%d, want nil", label, *got)
		}
		return
	}
	if got == nil || *got != want {
		t.Errorf("%s=%v, want %d", label, got, want)
	}
}

func assertListedModelFeatures(t *testing.T, got ListModelResponse, want expectedAinestraModel) {
	t.Helper()
	if want.explicitNoTool {
		if !got.FeaturesDeclared || got.Features == nil || len(got.Features) != 0 {
			t.Errorf("%s Features=%#v FeaturesDeclared=%v, want non-nil empty slice with FeaturesDeclared=true", want.name, got.Features, got.FeaturesDeclared)
		}
		return
	}
	if !slices.Equal(got.Features, want.features) {
		t.Errorf("%s Features=%v, want %v", want.name, got.Features, want.features)
	}
}

func assertAinestraModels(t *testing.T, got []ListModelResponse, want []expectedAinestraModel) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("len(list)=%d, want %d (%v)", len(got), len(want), got)
	}
	for i, exp := range want {
		cur := got[i]
		if cur.Name != exp.name {
			t.Errorf("[%d] Name=%q, want %q", i, cur.Name, exp.name)
		}
		assertIntPtr(t, exp.name+" ContextLength", cur.ContextLength, exp.ctxLen)
		assertIntPtr(t, exp.name+" MaxOutput", cur.MaxOutput, exp.maxOutput)
		if cur.ModelTypesInferred != exp.inferred {
			t.Errorf("%s ModelTypesInferred=%v, want %v", exp.name, cur.ModelTypesInferred, exp.inferred)
		}
		if !slices.Equal(cur.ModelTypes, exp.types) {
			t.Errorf("%s ModelTypes=%v, want %v", exp.name, cur.ModelTypes, exp.types)
		}
		assertListedModelFeatures(t, cur, exp)
	}
}

func TestAinestraProvider(t *testing.T) {
	testCompatibleProvider(t, ainestraSpec)
}

func TestAinestraFactoryDisplayNameAlias(t *testing.T) {
	driver, err := NewModelFactory().CreateModelDriver(ainestraProviderName, map[string]string{}, URLSuffix{})
	if err != nil {
		t.Fatalf("CreateModelDriver(%q): %v", ainestraProviderName, err)
	}
	if _, ok := driver.(*AinestraModel); !ok {
		t.Fatalf("driver=%T, want *AinestraModel", driver)
	}
}

func assertAinestraListing(t *testing.T, payload string, want []expectedAinestraModel) {
	t.Helper()
	withSSRFBypass(t)
	setupAinestraCatalog(t)
	srv := newStaticBodyServer(t, payload)
	list, err := ainestraSpec.driver(srv.URL).ListModels(t.Context(), &APIConfig{ApiKey: &testAPIKey})
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	assertAinestraModels(t, list, want)
}

func TestAinestraListModelsCatalogFallbackAndDedupe(t *testing.T) {
	assertAinestraListing(t, `{"data":[
		{"id":"claude-opus-5-6"},
		{"id":"claude-opus-5-6"},
		{"id":"chatgpt-pro/gpt-6.2-sol"},
		{"id":"deepseek-v4-pro"},
		{"id":"audio/custom-chat-model"},
		{"id":"text-embedding-3-large"},
		{"id":"bge-reranker-v2-m3"},
		{"id":"whisper-1"},
		{"id":"tts-1"}
	]}`, []expectedAinestraModel{
		{name: "claude-opus-5-6", ctxLen: 1000000, maxOutput: 128000, types: []string{modelTypeChat, modelTypeVision}, features: []string{FeatureTools}},
		{name: "chatgpt-pro/gpt-6.2-sol", ctxLen: 1050000, maxOutput: 128000, types: []string{modelTypeChat, modelTypeVision}, features: []string{FeatureTools}},
		{name: "deepseek-v4-pro", ctxLen: 1048576, maxOutput: 393216, types: []string{modelTypeChat}, features: []string{FeatureTools}},
		{name: "audio/custom-chat-model", types: []string{modelTypeChat}, inferred: true},
	})
}

func TestAinestraListModelsLiveMetadataAndNonChatFiltering(t *testing.T) {
	assertAinestraListing(t, `{"object":"list","data":[
		{"id":"gemini/gemini-4-carbon","support_apis":["/v1/chat/completions","/v1beta/models"],"context_length":1048576,"max_output_tokens":65536,"supports_vision":true,"supports_tools":true,"input_modalities":["text","image"],"output_modalities":["text"]},
		{"id":"kimi-k3","context_window":1000000,"max_tokens":131072,"supports_tools":false,"architecture":{"input_modalities":["text","image"],"output_modalities":["text"]}},
		{"id":"custom-audio-chat","support_apis":["/v1/chat/completions"]},
		{"id":"dup-media-then-chat","type":"image"},
		{"id":"dup-media-then-chat","support_apis":["/v1/chat/completions"]},
		{"id":"video/seedance-2.0-mini-720p","type":"video_generation","support_apis":["/v1/videos"]},
		{"id":"image/gpt-image-2.6-sunburst","output_modalities":["image"]},
		{"id":"music/suno-v6","type":"music","support_apis":["/v1/music/generations"]},
		{"id":"3d/tripo-h-v3.1-text-to-3d","task":"3d_generation","support_apis":["/v1/3d/generations"]},
		{"id":"text-embedding-3-large","input_modalities":["text"]},
		{"id":"whisper-1","supports_vision":false}
	]}`, []expectedAinestraModel{
		{name: "gemini/gemini-4-carbon", ctxLen: 1048576, maxOutput: 65536, types: []string{modelTypeChat, modelTypeVision}, features: []string{FeatureTools}},
		{name: "kimi-k3", ctxLen: 1000000, maxOutput: 131072, types: []string{modelTypeChat, modelTypeVision}, explicitNoTool: true},
		{name: "custom-audio-chat", types: []string{modelTypeChat}},
		{name: "dup-media-then-chat", types: []string{modelTypeChat}},
	})
}

func TestAinestraBlocksLoopbackWithoutSSRFOptIn(t *testing.T) {
	t.Setenv(common.EnvAllowAnyHost, "")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("unexpected loopback request reached server")
		_, _ = w.Write([]byte(`{"data":[]}`))
	}))
	t.Cleanup(srv.Close)

	base := ainestraSpec.driver(srv.URL)
	if _, err := base.ListModels(t.Context(), &APIConfig{ApiKey: &testAPIKey}); err == nil {
		t.Fatal("expected SSRF error for loopback URL on initial AinestraModel")
	}
	if _, err := base.NewInstance(map[string]string{"default": srv.URL}).ListModels(t.Context(), &APIConfig{ApiKey: &testAPIKey}); err == nil {
		t.Fatal("expected SSRF error for loopback URL on NewInstance AinestraModel")
	}
}

func TestAinestraListModelsRejectsMalformedOrErrorResponse(t *testing.T) {
	withSSRFBypass(t)
	errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	}))
	t.Cleanup(errSrv.Close)
	if err := ainestraSpec.driver(errSrv.URL).CheckConnection(t.Context(), &APIConfig{ApiKey: &testAPIKey}); err == nil {
		t.Fatal("expected error for HTTP 401 response")
	}

	badSrv := newStaticBodyServer(t, `{"object":"list"}`)
	if _, err := ainestraSpec.driver(badSrv.URL).ListModels(t.Context(), &APIConfig{ApiKey: &testAPIKey}); err == nil {
		t.Fatal("expected error for missing data array")
	}

	malformedSrv := newStaticBodyServer(t, `{"data":[{"id":"custom-chat","context_length":"bad"}]}`)
	if _, err := ainestraSpec.driver(malformedSrv.URL).ListModels(t.Context(), &APIConfig{ApiKey: &testAPIKey}); err == nil {
		t.Fatal("expected parse error for malformed record field")
	}
}

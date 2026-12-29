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
	"slices"
	"strings"
	"testing"

	"ragflow/internal/common"
)

func newWaferForTest(baseURL string) *WaferModel {
	return NewWaferModel(
		map[string]string{"default": baseURL},
		URLSuffix{Chat: "chat/completions", Models: "models"},
	)
}

// listWaferModels lists the models a Wafer driver reads from a server that
// answers GET /models with entries.
func listWaferModels(t *testing.T, entries ...map[string]any) []ListModelResponse {
	t.Helper()
	withSSRFBypass(t)
	server, _ := newRecordingJSONServer(t, modelListPayload(entries...))
	list, err := newWaferForTest(server.URL).ListModels(t.Context(), &APIConfig{ApiKey: &testAPIKey})
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	return list
}

// waferChat sends one user message to GLM-5.3 through a Wafer driver bound to
// baseURL.
func waferChat(t *testing.T, baseURL string, usage *common.ModelUsage) (*ChatResponse, error) {
	t.Helper()
	return newWaferForTest(baseURL).ChatWithMessages(t.Context(), "GLM-5.3", []Message{{Role: "user", Content: "ping"}}, &APIConfig{ApiKey: &testAPIKey}, nil, usage)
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
	initProviderCatalog(t, "wafer.json")

	provider := GetProviderManager().FindProvider(waferProviderName)
	if provider == nil {
		t.Fatal("Wafer provider not found")
	}
	if _, ok := provider.ModelDriver.(*WaferModel); !ok {
		t.Fatalf("ModelDriver=%T, want *models.WaferModel", provider.ModelDriver)
	}
}

func TestWaferChatSendsAPIKey(t *testing.T) {
	withSSRFBypass(t)
	server, recorder := newRecordingJSONServer(t, chatCompletionPayload("pong", 3, 5))

	usage := &common.ModelUsage{}
	resp, err := waferChat(t, server.URL, usage)
	if err != nil || resp.Answer == nil {
		t.Fatalf("ChatWithMessages: resp=%+v err=%v", resp, err)
	}
	if *resp.Answer != "pong" {
		t.Errorf("Answer=%q", *resp.Answer)
	}
	assertModelUsage(t, usage, 3, 5, 8)

	requests := recorder.Requests()
	if len(requests) != 1 {
		t.Fatalf("requests=%d, want 1", len(requests))
	}
	sent := requests[0]
	if sent.Path != "/chat/completions" {
		t.Errorf("path=%s", sent.Path)
	}
	if got := sent.Header.Get("Authorization"); got != "Bearer "+testAPIKey {
		t.Errorf("Authorization=%q", got)
	}
	if sent.Body["model"] != "GLM-5.3" {
		t.Errorf("model=%v", sent.Body["model"])
	}
}

func TestWaferListModelsAndCheckConnection(t *testing.T) {
	withSSRFBypass(t)
	server, recorder := newRecordingJSONServer(t, modelListPayload(
		map[string]any{"id": "GLM-5.3"},
		map[string]any{"id": "Kimi-K3.1-Pro"},
	))

	model, apiConfig := newWaferForTest(server.URL), &APIConfig{ApiKey: &testAPIKey}
	list, err := model.ListModels(t.Context(), apiConfig)
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if got := joinModelNames(list, ","); got != "GLM-5.3,Kimi-K3.1-Pro" {
		t.Errorf("models=%s", got)
	}
	if err := model.CheckConnection(t.Context(), apiConfig); err != nil {
		t.Fatalf("CheckConnection: %v", err)
	}

	requests := recorder.Requests()
	if len(requests) != 2 {
		t.Fatalf("requests=%d, want one for the listing and one for the connection check", len(requests))
	}
	for _, sent := range requests {
		if sent.Method != "GET" || sent.Path != "/models" || sent.Header.Get("Authorization") != "Bearer "+testAPIKey {
			t.Errorf("request %s %s Authorization=%q", sent.Method, sent.Path, sent.Header.Get("Authorization"))
		}
	}
}

func TestWaferListModelsReadsEachModelsLimits(t *testing.T) {
	list := listWaferModels(t,
		map[string]any{"id": "GLM-5.3-Flash", "wafer": map[string]any{"context_length": 1048576, "max_output_tokens": 196608}},
		map[string]any{"id": "DeepSeek-V4-Pro", "wafer": map[string]any{"context_length": 1048576, "max_output_tokens": nil}},
		map[string]any{"id": "No-Card"},
	)

	want := []listedModel{{"GLM-5.3-Flash", 1048576, 196608}, {"DeepSeek-V4-Pro", 1048576, 0}, {"No-Card", 0, 0}}
	if got := listedModels(list); !slices.Equal(got, want) {
		t.Errorf("models=%v, want %v", got, want)
	}
	for _, model := range list {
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
	initProviderCatalog(t, "wafer.json")

	list := listWaferModels(t,
		map[string]any{"id": "GLM-5.3-Flash"},
		map[string]any{"id": "Qwen3.8-27B", "wafer": map[string]any{"context_length": 131072}},
		map[string]any{"id": "DeepSeek-V4-Pro", "wafer": map[string]any{"context_length": 1048576, "max_output_tokens": nil}},
		map[string]any{"id": "Kimi-K3", "wafer": map[string]any{"context_length": 262144, "max_output_tokens": 8192}},
		map[string]any{"id": "No-Card"},
	)

	want := []listedModel{{"GLM-5.3-Flash", 1048576, 196608}, {"Qwen3.8-27B", 131072, 120000}, {"DeepSeek-V4-Pro", 1048576, 0}, {"Kimi-K3", 262144, 8192}, {"No-Card", 0, 0}}
	if got := listedModels(list); !slices.Equal(got, want) {
		t.Errorf("models=%v, want %v", got, want)
	}
}

// A 200 response with no model list is not a working endpoint: the listing
// fails the way the shared OpenAI-compatible driver fails it, and so does the
// connection check. An empty list is a valid answer.
func TestWaferListModelsRejectsAResponseWithoutAList(t *testing.T) {
	withSSRFBypass(t)
	apiConfig := &APIConfig{ApiKey: &testAPIKey}
	for _, body := range []string{`{}`, `null`, `{"data":null}`} {
		model := newWaferForTest(newStaticBodyServer(t, body).URL)
		if _, err := model.ListModels(t.Context(), apiConfig); err == nil || !strings.Contains(err.Error(), "invalid models list format") {
			t.Errorf("ListModels on %s: err=%v, want an invalid models list format error", body, err)
		}
		if err := model.CheckConnection(t.Context(), apiConfig); err == nil {
			t.Errorf("CheckConnection on %s accepted a response with no model list", body)
		}
	}

	if list := listWaferModels(t); len(list) != 0 {
		t.Errorf("ListModels on an empty list: models=%v, want none", list)
	}
}

// Wafer's GET /models answers without a key, so the driver requires one: the
// listing and the connection check fail before any request is sent.
func TestWaferRequiresAnAPIKey(t *testing.T) {
	withSSRFBypass(t)
	server, recorder := newRecordingJSONServer(t, modelListPayload(map[string]any{"id": "GLM-5.3"}))

	blank := " "
	model := newWaferForTest(server.URL)
	for _, apiConfig := range []*APIConfig{nil, {}, {ApiKey: &blank}} {
		if _, err := model.ListModels(t.Context(), apiConfig); err == nil || !strings.Contains(err.Error(), "api key is required") {
			t.Errorf("ListModels with %+v: err=%v, want an api key is required error", apiConfig, err)
		}
		if err := model.CheckConnection(t.Context(), apiConfig); err == nil {
			t.Errorf("CheckConnection with %+v passed without a key", apiConfig)
		}
	}
	if sent := recorder.Requests(); len(sent) != 0 {
		t.Errorf("%d request(s) were sent without a key", len(sent))
	}
}

func TestWaferRefusesAPrivateBaseURL(t *testing.T) {
	t.Setenv(common.EnvAllowAnyHost, "")
	server, recorder := newRecordingJSONServer(t, modelListPayload(map[string]any{"id": "GLM-5.3"}))

	if _, err := newWaferForTest(server.URL).ListModels(t.Context(), &APIConfig{ApiKey: &testAPIKey}); err == nil || !strings.Contains(err.Error(), "non-public address") {
		t.Errorf("ListModels on a loopback base URL: err=%v, want a non-public address refusal", err)
	}
	if _, err := waferChat(t, server.URL, &common.ModelUsage{}); err == nil || !strings.Contains(err.Error(), "non-public address") {
		t.Errorf("ChatWithMessages on a loopback base URL: err=%v, want a non-public address refusal", err)
	}
	if sent := recorder.Requests(); len(sent) != 0 {
		t.Errorf("the loopback server was reached %d time(s)", len(sent))
	}
}

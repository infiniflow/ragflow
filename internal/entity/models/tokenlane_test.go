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
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

func loadTokenlaneProvider(t *testing.T) *Provider {
	t.Helper()
	previous := GetProviderManager()
	t.Cleanup(func() { setProviderManager(previous) })
	dir, restore := setupProviderTestDir(t, "tokenlane.json")
	defer restore()
	if err := InitProviderManager(dir); err != nil {
		t.Fatal(err)
	}
	provider := GetProviderManager().FindProvider("Tokenlane")
	if provider == nil || provider.URL["default"] != "https://api.tokenlane.de/v1" {
		t.Fatal("missing Tokenlane provider or incorrect default URL")
	}
	return provider
}

func tokenlaneDriver(t *testing.T, handler http.HandlerFunc) ModelDriver {
	t.Helper()
	withSSRFBypass(t)
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return loadTokenlaneProvider(t).ModelDriver.NewInstance(map[string]string{"default": srv.URL + "/v1"})
}

// The sidebar filters providers before a user has supplied credentials.
func TestTokenlaneProviderFilters(t *testing.T) {
	loadTokenlaneProvider(t)
	providers, err := GetProviderManager().ListProviders()
	if err != nil {
		t.Fatal(err)
	}
	types := providers[0]["model_types"].([]string)
	slices.Sort(types)
	if !slices.Equal(types, []string{"chat", "decision", "embedding", "rerank", "vlm"}) {
		t.Errorf("unexpected provider filters: %v", types)
	}
}

func TestTokenlaneDiscovery(t *testing.T) {
	driver := tokenlaneDriver(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/v1/models" || r.URL.Query().Get("output_modalities") != "all" {
			t.Errorf("unexpected catalog request: %s %s", r.Method, r.URL)
		}
		if r.Header.Get("Authorization") != "" {
			t.Error("public catalog received a key")
		}
		_, _ = io.WriteString(w, `{"data":[
			{"id":"a/chat","architecture":{"input_modalities":["text","image"],"output_modalities":["text"]},"context_length":4096,"guaranteed_context_length":2048,"top_provider":{"max_completion_tokens":512}},
			{"id":"b/vectors","architecture":{"output_modalities":["embeddings"]},"context_length":8192},
			{"id":"c/search","architecture":{"output_modalities":["rerank"]}},
			{"id":"d/judge","architecture":{"output_modalities":["decisions"]}},
			{"id":"e/image","architecture":{"output_modalities":["image","text"]}},
			{"id":"f/other"},{"id":" ","architecture":{"output_modalities":["text"]}}
		]}`)
	})
	got, err := driver.ListModels(t.Context(), &APIConfig{ApiKey: &testAPIKey})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][]string{
		"a/chat":    {"chat", "vlm"},
		"b/vectors": {"embedding"},
		"c/search":  {"rerank"},
		"d/judge":   {"decision"},
	}
	if len(got) != len(want) {
		t.Fatalf("listed %d models, want %d", len(got), len(want))
	}
	for _, model := range got {
		expected, found := want[model.Name]
		if !found || model.ModelTypesInferred || !slices.Equal(model.ModelTypes, expected) {
			t.Errorf("wrong capabilities for %q: %v", model.Name, model.ModelTypes)
		}
		switch model.Name {
		case "a/chat":
			if model.ContextLength == nil || *model.ContextLength != 2048 || model.MaxOutput == nil || *model.MaxOutput != 512 {
				t.Error("expected the guaranteed context and the provider output limit")
			}
		case "b/vectors":
			if model.ContextLength == nil || *model.ContextLength != 8192 {
				t.Error("missing fallback context length")
			}
		}
		delete(want, model.Name)
	}
}

func TestTokenlaneConnection(t *testing.T) {
	driver := tokenlaneDriver(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "" {
			t.Error("empty key should fail before sending a request")
		}
		if r.Method != "GET" || r.URL.Path != "/v1/key" {
			t.Errorf("unexpected key check: %s %s", r.Method, r.URL)
		}
		switch r.Header.Get("Authorization") {
		case "Bearer valid":
			_, _ = io.WriteString(w, `{"data":{"is_management_key":false}}`)
		case "Bearer management":
			_, _ = io.WriteString(w, `{"data":{"is_management_key":true}}`)
		case "Bearer malformed":
			_, _ = io.WriteString(w, `{}`)
		default:
			w.WriteHeader(http.StatusUnauthorized)
		}
	})
	if err := driver.CheckConnection(t.Context(), &APIConfig{ApiKey: new("valid")}); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"", "invalid", "management", "malformed"} {
		if err := driver.CheckConnection(t.Context(), &APIConfig{ApiKey: &key}); err == nil {
			t.Error("connection check accepted missing or invalid credentials")
		}
	}
}

func TestTokenlaneDecision(t *testing.T) {
	driver := tokenlaneDriver(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/v1/systemone" || r.Header.Get("Authorization") != "Bearer "+testAPIKey {
			t.Errorf("expected authenticated System One request, got %s %s", r.Method, r.URL)
		}
		var payload struct {
			Model string
			State map[string]string
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil || payload.Model != "tokenlane/decisions" || payload.State["status"] != "late" {
			t.Error("missing decision model or state")
		}
		_, _ = io.WriteString(w, `{"answers":{"late":{"type":"noul","noul":0.9}}}`)
	})
	req := &DecideRequest{
		State:     map[string]string{"status": "late"},
		Questions: map[string]Question{"late": Noul{Instructions: "Is the delivery late?"}},
	}
	resp, err := driver.Decide(t.Context(), new("tokenlane/decisions"), req, &APIConfig{ApiKey: &testAPIKey}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if answer := resp.Answers["late"].Noul; answer == nil || *answer != 0.9 {
		t.Error("missing decision probability")
	}
}

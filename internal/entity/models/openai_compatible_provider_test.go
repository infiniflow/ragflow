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
	"reflect"
	"testing"

	"ragflow/internal/common"
)

// compatibleProviderSpec describes a provider that wraps
// OpenAIAPICompatibleModel, for the checks every such provider shares.
type compatibleProviderSpec struct {
	name        string // driver name, and the factory key unless catalogName is set
	catalogName string // provider name in the catalog, when it differs from name
	configFile  string // bundled catalog under conf/models
	chatModel   string
	construct   func(baseURL map[string]string, urlSuffix URLSuffix) ModelDriver
}

func (s compatibleProviderSpec) providerName() string {
	if s.catalogName != "" {
		return s.catalogName
	}
	return s.name
}

func (s compatibleProviderSpec) driver(baseURL string) ModelDriver {
	return s.construct(map[string]string{"default": baseURL}, URLSuffix{Chat: "chat/completions", Models: "models"})
}

// compatibleGateway is a fake OpenAI-compatible endpoint that keeps the last
// chat payload it received.
type compatibleGateway struct {
	*httptest.Server
	chatBody map[string]any
}

const (
	compatibleChatAnswer = `{"id":"chat-1","choices":[{"message":{"content":"pong"}}],"usage":{"prompt_tokens":3,"completion_tokens":5,"total_tokens":8}}`
	compatibleChatStream = "data: {\"id\":\"chat-1\",\"choices\":[{\"delta\":{\"content\":\"pong\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"
	compatibleModelList  = `{"data":[{"id":"claude-haiku-5-5"},{"id":"gpt-5.5"}]}`
)

func newCompatibleGateway(t *testing.T) *compatibleGateway {
	t.Helper()
	withSSRFBypass(t)
	gateway := &compatibleGateway{}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /models", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, compatibleModelList)
	})
	mux.HandleFunc("POST /chat/completions", func(w http.ResponseWriter, r *http.Request) {
		gateway.chatBody = nil
		if err := json.NewDecoder(r.Body).Decode(&gateway.chatBody); err != nil {
			t.Errorf("decode chat payload: %v", err)
		}
		answer := compatibleChatAnswer
		if gateway.chatBody["stream"] == true {
			w.Header().Set("Content-Type", "text/event-stream")
			answer = compatibleChatStream
		}
		_, _ = io.WriteString(w, answer)
	})
	gateway.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got, want := r.Header.Get("Authorization"), "Bearer "+testAPIKey; got != want {
			t.Errorf("%s: Authorization=%q, want %q", r.URL.Path, got, want)
		}
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(gateway.Close)
	return gateway
}

// sentChatBody makes one chat call and returns the payload the gateway received.
func (g *compatibleGateway) sentChatBody(t *testing.T, driver ModelDriver, modelName string, cfg *ChatConfig, stream bool) map[string]any {
	t.Helper()
	apiConfig, prompt := &APIConfig{ApiKey: &testAPIKey}, []Message{{Role: "user", Content: "ping"}}
	var err error
	if stream {
		discard := func(*string, *string) error { return nil }
		err = driver.ChatStreamlyWithSender(t.Context(), modelName, prompt, apiConfig, cfg, nil, discard)
	} else {
		_, err = driver.ChatWithMessages(t.Context(), modelName, prompt, apiConfig, cfg, nil)
	}
	if err != nil {
		t.Fatalf("chat with %s (stream=%t): %v", modelName, stream, err)
	}
	return g.chatBody
}

// testCompatibleProvider runs the checks shared by all OpenAI-compatible
// providers: identity, factory and catalog wiring, chat, and model listing.
func testCompatibleProvider(t *testing.T, spec compatibleProviderSpec) {
	want := reflect.TypeOf(spec.driver("http://unused"))
	sameType := func(t *testing.T, source string, driver ModelDriver) {
		t.Helper()
		if got := reflect.TypeOf(driver); got != want {
			t.Errorf("%s returned %v, want %v", source, got, want)
		}
	}

	t.Run("wiring", func(t *testing.T) {
		created, err := NewModelFactory().CreateModelDriver(spec.providerName(), map[string]string{}, URLSuffix{})
		if err != nil {
			t.Fatal(err)
		}
		sameType(t, "factory", created)
		sameType(t, "NewInstance", created.NewInstance(map[string]string{}))
		if created.Name() != spec.name {
			t.Errorf("Name()=%q, want %q", created.Name(), spec.name)
		}
	})

	t.Run("catalog", func(t *testing.T) {
		dir, restore := setupProviderTestDir(t, spec.configFile)
		t.Cleanup(restore)
		if err := InitProviderManager(dir); err != nil {
			t.Fatal(err)
		}
		if provider := GetProviderManager().FindProvider(spec.providerName()); provider == nil {
			t.Errorf("%s is not in the catalog", spec.providerName())
		} else {
			sameType(t, "catalog", provider.ModelDriver)
		}
	})

	t.Run("chat", func(t *testing.T) {
		usage := &common.ModelUsage{}
		resp, err := spec.driver(newCompatibleGateway(t).URL).ChatWithMessages(t.Context(), spec.chatModel,
			[]Message{{Role: "user", Content: "ping"}}, &APIConfig{ApiKey: &testAPIKey}, nil, usage)
		if err != nil || resp.Answer == nil || *resp.Answer != "pong" {
			t.Fatalf("resp=%+v err=%v", resp, err)
		}
		assertModelUsage(t, usage, 3, 5, 8)
	})

	t.Run("models", func(t *testing.T) {
		driver, apiConfig := spec.driver(newCompatibleGateway(t).URL), &APIConfig{ApiKey: &testAPIKey}
		listed, err := driver.ListModels(t.Context(), apiConfig)
		if got := joinModelNames(listed, ","); err != nil || got != "claude-haiku-5-5,gpt-5.5" {
			t.Errorf("models=%q err=%v", got, err)
		}
		if err := driver.CheckConnection(t.Context(), apiConfig); err != nil {
			t.Errorf("CheckConnection: %v", err)
		}
	})
}

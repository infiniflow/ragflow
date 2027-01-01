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
	"cmp"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"ragflow/internal/common"
)

// compatibleProviderSpec describes a provider that wraps
// OpenAIAPICompatibleModel, for the checks every such provider shares.
type compatibleProviderSpec struct {
	name        string // provider name, also the factory key
	driverName  string // what Name() returns, when it is not name
	catalogName string // catalog provider name when it differs from name
	configFile  string // bundled catalog under conf/models
	chatModel   string
	construct   func(baseURL map[string]string, urlSuffix URLSuffix) ModelDriver

	headers    map[string]string   // sent on every request besides the API key
	modelList  string              // answer to GET /models, when the provider has its own format
	wantModels []ListModelResponse // what the driver lists for modelList
}

func (s compatibleProviderSpec) driver(baseURL string) ModelDriver {
	return s.construct(map[string]string{"default": baseURL}, URLSuffix{Chat: "chat/completions", Models: "models"})
}

// compatibleGateway is a fake OpenAI-compatible endpoint that keeps the last
// chat payload it received.
type compatibleGateway struct {
	*httptest.Server
	driver   ModelDriver // the provider's driver, bound to this gateway
	chatBody map[string]any
}

const (
	compatibleChatAnswer = `{"id":"chat-1","choices":[{"message":{"content":"pong"}}],"usage":{"prompt_tokens":3,"completion_tokens":5,"total_tokens":8}}`
	compatibleChatStream = `data: {"id":"chat-1","choices":[{"delta":{"content":"po"}}]}

data: {"id":"chat-1","choices":[{"delta":{"content":"ng"},"finish_reason":"stop"}]}

data: {"id":"chat-1","choices":[],"usage":{"prompt_tokens":3,"completion_tokens":5,"total_tokens":8}}

data: [DONE]

`
	compatibleModelList = `{"data":[{"id":"claude-haiku-5-5"},{"id":"gpt-5.5"}]}`
)

func newCompatibleGateway(t *testing.T, spec compatibleProviderSpec) *compatibleGateway {
	t.Helper()
	withSSRFBypass(t)
	gateway := &compatibleGateway{}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /models", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, cmp.Or(spec.modelList, compatibleModelList))
	})
	// Read by providers whose model list is public, to check the API key.
	mux.HandleFunc("GET /key", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{}`)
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
		assertProviderRequest(t, r, spec.headers)
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(gateway.Close)
	gateway.driver = spec.driver(gateway.URL)
	return gateway
}

// chat makes one chat call and returns the answer and the token usage. Without
// messages it sends a single user message.
func (g *compatibleGateway) chat(t *testing.T, modelName string, cfg *ChatConfig, stream bool, messages ...Message) (string, *common.ModelUsage) {
	t.Helper()
	if len(messages) == 0 {
		messages = []Message{{Role: "user", Content: "ping"}}
	}
	apiConfig, usage := &APIConfig{ApiKey: &testAPIKey}, &common.ModelUsage{}
	var answer strings.Builder
	collect := func(content, _ *string) error {
		if content != nil {
			answer.WriteString(*content)
		}
		return nil
	}
	var err error
	if stream {
		err = g.driver.ChatStreamlyWithSender(t.Context(), modelName, messages, apiConfig, cfg, usage, collect)
	} else {
		var resp *ChatResponse
		if resp, err = g.driver.ChatWithMessages(t.Context(), modelName, messages, apiConfig, cfg, usage); err == nil {
			err = collect(resp.Answer, nil)
		}
	}
	if err != nil {
		t.Fatalf("chat with %s (stream=%t): %v", modelName, stream, err)
	}
	return strings.TrimSuffix(answer.String(), "[DONE]"), usage
}

// sentChatBody makes one chat call and returns the payload the gateway received.
func (g *compatibleGateway) sentChatBody(t *testing.T, modelName string, cfg *ChatConfig, stream bool, messages ...Message) map[string]any {
	t.Helper()
	g.chat(t, modelName, cfg, stream, messages...)
	return g.chatBody
}

// testCompatibleChat makes one chat call and checks the answer, the model it was
// sent to and the usage. The shared stream reader records no request ID.
func testCompatibleChat(t *testing.T, spec compatibleProviderSpec, stream bool) {
	gateway := newCompatibleGateway(t, spec)
	answer, usage := gateway.chat(t, spec.chatModel, nil, stream)
	if answer != "pong" || gateway.chatBody["model"] != spec.chatModel {
		t.Errorf("%v answered %q", gateway.chatBody["model"], answer)
	}
	want := common.ModelUsage{Type: "chat", InputTokens: 3, OutputTokens: 5, TotalTokens: 8}
	if !stream {
		want.RequestID = "chat-1"
	}
	if *usage != want {
		t.Errorf("usage=%+v, want %+v", *usage, want)
	}
}

// testCompatibleProvider runs the checks shared by all OpenAI-compatible
// providers: identity, factory and catalog wiring, chat, streaming, and model
// listing.
func testCompatibleProvider(t *testing.T, spec compatibleProviderSpec) {
	want := reflect.TypeOf(spec.driver("http://unused"))
	sameType := func(t *testing.T, source string, driver ModelDriver) {
		t.Helper()
		if got := reflect.TypeOf(driver); got != want {
			t.Errorf("%s returned %v, want %v", source, got, want)
		}
	}

	t.Run("wiring", func(t *testing.T) {
		created, err := NewModelFactory().CreateModelDriver(spec.name, map[string]string{}, URLSuffix{})
		if err != nil {
			t.Fatal(err)
		}
		sameType(t, "factory", created)
		sameType(t, "NewInstance", created.NewInstance(map[string]string{}))
		if name := cmp.Or(spec.driverName, spec.name); created.Name() != name {
			t.Errorf("Name()=%q, want %q", created.Name(), name)
		}
	})

	t.Run("catalog", func(t *testing.T) {
		saved := GetProviderManager()
		t.Cleanup(func() { setProviderManager(saved) })
		dir, restore := setupProviderTestDir(t, spec.configFile)
		t.Cleanup(restore)
		if err := InitProviderManager(dir); err != nil {
			t.Fatal(err)
		}
		lookup := spec.catalogName
		if lookup == "" {
			lookup = spec.name
		}
		if provider := GetProviderManager().FindProvider(lookup); provider == nil {
			t.Errorf("%s is not in the catalog", lookup)
		} else {
			sameType(t, "catalog", provider.ModelDriver)
		}
	})

	for name, stream := range map[string]bool{"chat": false, "stream": true} {
		t.Run(name, func(t *testing.T) { testCompatibleChat(t, spec, stream) })
	}

	t.Run("models", func(t *testing.T) {
		driver, apiConfig := newCompatibleGateway(t, spec).driver, &APIConfig{ApiKey: &testAPIKey}
		listed, err := driver.ListModels(t.Context(), apiConfig)
		if err != nil {
			t.Fatal(err)
		}
		if spec.modelList != "" {
			assertListedModels(t, listed, spec.wantModels)
		} else if got := joinModelNames(listed, ","); got != "claude-haiku-5-5,gpt-5.5" {
			t.Errorf("models=%q", got)
		}
		if err := driver.CheckConnection(t.Context(), apiConfig); err != nil {
			t.Errorf("CheckConnection: %v", err)
		}
	})
}

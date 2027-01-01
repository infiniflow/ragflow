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
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"ragflow/internal/common"
)

type modelAPIFixture struct {
	method, path string
	respond      func(http.ResponseWriter, map[string]any)
}

func newModelAPIFixture(t *testing.T, fixture modelAPIFixture) *httptest.Server {
	t.Helper()
	withSSRFBypass(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != fixture.method || r.URL.Path != fixture.path {
			t.Errorf("request=%s %s, want %s %s", r.Method, r.URL.Path, fixture.method, fixture.path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer "+testAPIKey {
			t.Errorf("Authorization=%q", got)
		}
		var body map[string]any
		if fixture.method == http.MethodPost {
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode request: %v", err)
			}
		}
		fixture.respond(w, body)
	}))
	t.Cleanup(server.Close)
	return server
}

func writeModelJSON(t *testing.T, w http.ResponseWriter, body any) {
	t.Helper()
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(body); err != nil {
		t.Errorf("encode response: %v", err)
	}
}

func writeModelChatFixture(t *testing.T, w http.ResponseWriter, stream bool) {
	t.Helper()
	if stream {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"id\":\"chat-fixture\",\"choices\":[{\"delta\":{\"content\":\"pong\"}}]}\n\n")
		fmt.Fprint(w, "data: {\"id\":\"chat-fixture\",\"choices\":[],\"usage\":{\"prompt_tokens\":3,\"completion_tokens\":5,\"total_tokens\":8}}\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
		return
	}
	writeModelJSON(t, w, map[string]any{
		"id":      "chat-fixture",
		"choices": []map[string]any{{"message": map[string]any{"content": "pong"}}},
		"usage":   map[string]int{"prompt_tokens": 3, "completion_tokens": 5, "total_tokens": 8},
	})
}

type modelChatStream struct {
	answer strings.Builder
	done   bool
}

func (s *modelChatStream) receive(content, _ *string) error {
	if content == nil {
		return nil
	}
	if *content == "[DONE]" {
		s.done = true
	} else {
		s.answer.WriteString(*content)
	}
	return nil
}

func assertModelChatAnswer(t *testing.T, response *ChatResponse, err error, usage *common.ModelUsage) {
	t.Helper()
	if err != nil {
		t.Fatalf("ChatWithMessages: %v", err)
	}
	if response.Answer == nil || strings.TrimSpace(*response.Answer) == "" || usage.TotalTokens <= 0 {
		t.Fatal("non-streaming response is missing content or token usage")
	}
}

func assertModelChatStream(t *testing.T, stream *modelChatStream, err error, usage *common.ModelUsage) {
	t.Helper()
	if err != nil {
		t.Fatalf("ChatStreamlyWithSender: %v", err)
	}
	if strings.TrimSpace(stream.answer.String()) == "" || !stream.done || usage.TotalTokens <= 0 {
		t.Fatal("streaming response is missing content, completion or token usage")
	}
}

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
	"strings"
	"testing"
)

func googleStreamServer(t *testing.T, chunks []string, body *[]byte) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*body, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		for _, c := range chunks {
			_, _ = w.Write([]byte("data: " + c + "\n\n"))
		}
	}))
}

// googleJSONServer answers every request with the given JSON body.
func googleJSONServer(t *testing.T, body string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// googleChatOnce sends one ChatWithMessages request for modelName to a server
// that returns body, and fails the test on error.
func googleChatOnce(t *testing.T, modelName, body string, thinking bool) *ChatResponse {
	t.Helper()
	srv := googleJSONServer(t, body)
	model := NewGoogleModel(map[string]string{"default": srv.URL}, URLSuffix{})
	apiKey := "test-api-key"
	messages := []Message{{Role: "user", Content: "hi"}}
	chatConfig := &ChatConfig{Thinking: &thinking}
	resp, err := model.ChatWithMessages(t.Context(), modelName, messages, &APIConfig{ApiKey: &apiKey}, chatConfig, nil)
	if err != nil {
		t.Fatalf("%s: ChatWithMessages: %v", modelName, err)
	}
	return resp
}

// streamGoogle streams chunks through ChatStreamlyWithSender and returns the
// answer, the reasoning and the request body the server received.
func streamGoogle(t *testing.T, thinking bool, chunks ...string) (answer, reasoning string, body []byte) {
	t.Helper()
	srv := googleStreamServer(t, chunks, &body)
	defer srv.Close()
	answer, reasoning = collectGoogleStream(t, srv.URL, thinking)
	return answer, reasoning, body
}

func collectGoogleStream(t *testing.T, srvURL string, thinking bool) (answer, reasoning string) {
	t.Helper()
	model := NewGoogleModel(map[string]string{"default": srvURL}, URLSuffix{})
	apiKey := "test-api-key"
	var a, r strings.Builder
	err := model.ChatStreamlyWithSender(t.Context(), "gemini-2.5-flash", []Message{{Role: "user", Content: "hi"}},
		&APIConfig{ApiKey: &apiKey}, &ChatConfig{Thinking: &thinking}, nil,
		func(ans, reason *string) error {
			if ans != nil {
				a.WriteString(*ans)
			}
			if reason != nil {
				r.WriteString(*reason)
			}
			return nil
		})
	if err != nil {
		t.Fatalf("ChatStreamlyWithSender: %v", err)
	}
	return a.String(), r.String()
}

// With thinking on, only parts flagged thought:true are reasoning. Answer
// parts must reach the answer stream once and never the reasoning stream.
func TestGoogleModelChatStreamlyThinkingDoesNotEchoAnswerAsReasoning(t *testing.T) {
	withSSRFBypass(t)

	answer, reasoning, _ := streamGoogle(t, true,
		`{"candidates":[{"content":{"role":"model","parts":[{"text":"Paris is "}]}}]}`,
		`{"candidates":[{"content":{"role":"model","parts":[{"text":"the capital."}]}}]}`,
	)
	if answer != "Paris is the capital." {
		t.Errorf("answer = %q", answer)
	}
	if reasoning != "" {
		t.Errorf("reasoning = %q, want empty: the answer text was echoed as reasoning", reasoning)
	}
}

func TestGoogleModelChatStreamlyThinkingSplitsThoughtParts(t *testing.T) {
	withSSRFBypass(t)

	answer, reasoning, body := streamGoogle(t, true,
		`{"candidates":[{"content":{"role":"model","parts":[{"text":"The user asks for a capital.","thought":true}]}}]}`,
		`{"candidates":[{"content":{"role":"model","parts":[{"text":"Paris."}]}}]}`,
	)
	if answer != "Paris." {
		t.Errorf("answer = %q, want %q", answer, "Paris.")
	}
	if reasoning != "The user asks for a capital." {
		t.Errorf("reasoning = %q, want the thought part only", reasoning)
	}

	// Gemini returns thought parts only when the request asks for them.
	var req struct {
		GenerationConfig struct {
			ThinkingConfig *struct {
				IncludeThoughts bool `json:"includeThoughts"`
			} `json:"thinkingConfig"`
		} `json:"generationConfig"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		t.Fatalf("decode request %s: %v", body, err)
	}
	if req.GenerationConfig.ThinkingConfig == nil || !req.GenerationConfig.ThinkingConfig.IncludeThoughts {
		t.Errorf("request does not ask for thoughts: %s", body)
	}
}

func TestGoogleModelChatStreamlyNoThinkingLeavesThinkingConfigUnset(t *testing.T) {
	withSSRFBypass(t)

	answer, reasoning, body := streamGoogle(t, false, `{"candidates":[{"content":{"role":"model","parts":[{"text":"Paris."}]}}]}`)
	if answer != "Paris." || reasoning != "" {
		t.Errorf("answer = %q reasoning = %q", answer, reasoning)
	}
	if strings.Contains(string(body), "thinkingConfig") {
		t.Errorf("thinkingConfig sent with thinking off: %s", body)
	}
}

func TestGoogleGenerateContentConfigThinkingOnlyForThinkingModels(t *testing.T) {
	thinking := true
	for model, want := range map[string]bool{
		"gemini-2.5-flash":                    true,
		"models/gemini-2.5-pro":               true,
		"google/gemini-3.5-flash":             true,
		"gemini-2.0-flash-thinking-exp-01-21": true,
		"gemini-2.0-flash":                    false,
		"models/gemini-2.0-flash-lite":        false,
		"gemini-1.5-pro":                      false,
		"gemma-3-27b-it":                      false,
		"gemini-2.5-flash-image":              false,
		"gemini-2.5-flash-image-preview":      false,
		"gemini-3.1-flash-image":              true,
	} {
		cfg, err := googleGenerateContentConfig(model, &ChatConfig{Thinking: &thinking}, nil)
		if err != nil {
			t.Fatalf("%s: googleGenerateContentConfig error = %v", model, err)
		}
		got := cfg != nil && cfg.ThinkingConfig != nil
		if got != want {
			t.Errorf("%s: thinkingConfig set = %v, want %v", model, got, want)
		}
	}
}

func TestGoogleModelChatThinkingReturnsThoughtParts(t *testing.T) {
	withSSRFBypass(t)

	resp := googleChatOnce(t, "gemini-2.5-flash",
		`{"candidates":[{"content":{"role":"model","parts":[{"text":"The user asks for a capital.","thought":true},{"text":"Paris."}]}}]}`, true)
	if resp.Answer == nil || *resp.Answer != "Paris." {
		t.Errorf("answer = %v, want %q", resp.Answer, "Paris.")
	}
	if resp.ReasonContent == nil || *resp.ReasonContent != "The user asks for a capital." {
		t.Errorf("reason content = %v, want the thought part only", resp.ReasonContent)
	}
}

func TestGoogleModelThinkingOffDropsThoughtParts(t *testing.T) {
	withSSRFBypass(t)
	const body = `{"candidates":[{"content":{"role":"model","parts":[{"text":"Planning the image.","thought":true},{"text":"Paris."}]}}]}`

	resp := googleChatOnce(t, "gemini-2.5-flash-image", body, false)
	if resp.Answer == nil || *resp.Answer != "Paris." {
		t.Errorf("answer = %v, want %q", resp.Answer, "Paris.")
	}
	if resp.ReasonContent != nil {
		t.Errorf("reason content = %q, want nil with thinking off", *resp.ReasonContent)
	}

	answer, reasoning, _ := streamGoogle(t, false, body)
	if answer != "Paris." || reasoning != "" {
		t.Errorf("stream answer = %q reasoning = %q, want %q and no reasoning", answer, reasoning, "Paris.")
	}
}

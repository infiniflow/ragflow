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
	"ragflow/internal/common"
	"slices"
	"strings"
	"testing"
)

func newRadeonCloudForTest(baseURL string) *RadeonCloudModel {
	return NewRadeonCloudModel(
		map[string]string{"default": baseURL},
		URLSuffix{Chat: "chat/completions", Models: "models"},
	)
}

// assertRadeonCloudHeaders checks the key and the attribution header that
// every request to Radeon Cloud must carry.
func assertRadeonCloudHeaders(t *testing.T, r *http.Request) {
	t.Helper()
	if got := r.Header.Get("Authorization"); got != "Bearer sk-gw-test" {
		t.Errorf("Authorization=%q", got)
	}
	if got := r.Header.Get("X-Source"); got != "ragflow" {
		t.Errorf("X-Source=%q, want ragflow", got)
	}
}

func TestRadeonCloudChatSendsAPIKeyAndSource(t *testing.T) {
	withSSRFBypass(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" {
			t.Errorf("path=%s", r.URL.Path)
		}
		assertRadeonCloudHeaders(t, r)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":      "chat-radeon-cloud",
			"choices": []map[string]any{{"message": map[string]any{"content": "pong"}}},
			"usage":   map[string]any{"prompt_tokens": 3, "completion_tokens": 5, "total_tokens": 8},
		})
	}))
	defer srv.Close()

	usage := &common.ModelUsage{}
	resp, err := newRadeonCloudForTest(srv.URL).ChatWithMessages(
		t.Context(),
		"DeepSeek-V4-Flash",
		[]Message{{Role: "user", Content: "ping"}},
		&APIConfig{ApiKey: &testAPIKey},
		nil,
		usage,
	)
	if err != nil {
		t.Fatalf("ChatWithMessages: %v", err)
	}
	if *resp.Answer != "pong" {
		t.Errorf("Answer=%q", *resp.Answer)
	}
	assertModelUsage(t, usage, 3, 5, 8)
}

func TestRadeonCloudStreamSendsSource(t *testing.T) {
	withSSRFBypass(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" {
			t.Errorf("path=%s", r.URL.Path)
		}
		assertRadeonCloudHeaders(t, r)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, strings.Join([]string{
			`data: {"choices":[{"delta":{"content":"po"}}]}`,
			`data: {"choices":[{"delta":{"content":"ng"}}]}`,
			`data: [DONE]`,
			``,
		}, "\n"))
	}))
	defer srv.Close()

	var content strings.Builder
	err := newRadeonCloudForTest(srv.URL).ChatStreamlyWithSender(
		t.Context(),
		"DeepSeek-V4-Flash",
		[]Message{{Role: "user", Content: "ping"}},
		&APIConfig{ApiKey: &testAPIKey},
		nil,
		&common.ModelUsage{},
		func(answer, _ *string) error {
			if answer != nil {
				content.WriteString(*answer)
			}
			return nil
		},
	)
	if err != nil {
		t.Fatalf("ChatStreamlyWithSender: %v", err)
	}
	if got := strings.TrimSuffix(content.String(), "[DONE]"); got != "pong" {
		t.Errorf("content=%q, want pong", got)
	}
}

// The names below give no hint of what the models do: Qwen4-35B-A3B takes
// images, and d3 and Clef are decision services. Only the modalities in the
// response tell them apart.
func TestRadeonCloudListModelsUsesReportedModalities(t *testing.T) {
	withSSRFBypass(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/models" {
			t.Errorf("%s %s", r.Method, r.URL.Path)
		}
		assertRadeonCloudHeaders(t, r)
		entry := func(id string, contextLength int, input, output []string) map[string]any {
			return map[string]any{
				"id":             id,
				"context_length": contextLength,
				"architecture":   map[string]any{"input_modalities": input, "output_modalities": output},
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{
				entry("Clef", 0, []string{"text", "image"}, []string{"decision"}),
				entry("d3", 0, []string{"text", "image"}, []string{"decision"}),
				entry("DeepSeek-V4-Flash", 1048576, []string{"text"}, []string{"text"}),
				entry("Qwen4-35B-A3B", 1048576, []string{"text", "image"}, []string{"text"}),
			},
		})
	}))
	defer srv.Close()

	model := newRadeonCloudForTest(srv.URL)
	list, err := model.ListModels(t.Context(), &APIConfig{ApiKey: &testAPIKey})
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if joinModelNames(list, ",") != "DeepSeek-V4-Flash,Qwen4-35B-A3B" {
		t.Fatalf("models=%v", list)
	}
	if !slices.Equal(list[0].ModelTypes, []string{modelTypeChat}) {
		t.Errorf("DeepSeek-V4-Flash types=%v, want [chat]", list[0].ModelTypes)
	}
	if !slices.Equal(list[1].ModelTypes, []string{modelTypeChat, modelTypeVision}) {
		t.Errorf("Qwen4-35B-A3B types=%v, want [chat vlm]", list[1].ModelTypes)
	}
	if list[1].ContextLength == nil || *list[1].ContextLength != 1048576 {
		t.Errorf("Qwen4-35B-A3B context_length=%v, want 1048576", list[1].ContextLength)
	}
	if err := model.CheckConnection(t.Context(), &APIConfig{ApiKey: &testAPIKey}); err != nil {
		t.Fatalf("CheckConnection: %v", err)
	}
}

func TestRadeonCloudListModelsRequiresAPIKey(t *testing.T) {
	if _, err := newRadeonCloudForTest("http://unused").ListModels(t.Context(), &APIConfig{}); err == nil {
		t.Fatal("ListModels without an API key succeeded")
	}
}

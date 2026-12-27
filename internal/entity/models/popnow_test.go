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
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestPopNowModelDriverAndFactory(t *testing.T) {
	f := NewModelFactory()
	drv, err := f.CreateModelDriver("popnow", map[string]string{"default": "https://api.popnow.ai/v1"}, URLSuffix{Chat: "chat/completions", Models: "models"})
	if err != nil {
		t.Fatalf("CreateModelDriver returned error: %v", err)
	}
	if drv.Name() != "popnow" {
		t.Fatalf("expected driver name popnow, got %q", drv.Name())
	}
}

func TestPopNowListModelsAndFiltering(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/v1/models" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.Header.Get("Authorization") != "Bearer sk-popnow-test" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"data": [
				{"id": "anthropic/claude-sonnet-5.5/chat", "context_length": 1000000, "max_output_tokens": 128000, "input_modalities": ["text", "image/png"]},
				{"id": "deepseek/v4.1-flash/chat", "context_length": 1048576, "max_output_tokens": 131072, "input_modalities": ["text"]},
				{"id": "alibaba/wan-3.0/image-to-video"},
				{"id": "openai/gpt-image-2/text-to-image"},
				{"id": "openai/tts-1/text-to-speech"}
			]
		}`))
	}))
	defer srv.Close()

	drv := NewPopNowModel(map[string]string{"default": srv.URL + "/v1"}, URLSuffix{Chat: "chat/completions", Models: "models"})

	// Empty API key should fail
	emptyKey := ""
	if _, err := drv.ListModels(context.Background(), &APIConfig{ApiKey: &emptyKey}); err == nil {
		t.Fatal("expected error for empty API key")
	}

	testKey := "sk-popnow-test"
	cfg := &APIConfig{ApiKey: &testKey}
	if err := drv.CheckConnection(context.Background(), cfg); err != nil {
		t.Fatalf("CheckConnection failed: %v", err)
	}

	got, err := drv.ListModels(context.Background(), cfg)
	if err != nil {
		t.Fatalf("ListModels failed: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("expected 2 chat models after filtering media endpoints, got %d: %+v", len(got), got)
	}
	if got[0].Name != "anthropic/claude-sonnet-5.5/chat" || len(got[0].ModelTypes) != 2 {
		t.Fatalf("unexpected first model: %+v", got[0])
	}
	if got[1].Name != "deepseek/v4.1-flash/chat" || len(got[1].ModelTypes) != 1 {
		t.Fatalf("unexpected second model: %+v", got[1])
	}
}

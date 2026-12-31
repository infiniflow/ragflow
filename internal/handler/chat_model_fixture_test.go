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

//go:build !desktop

package handler

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"

	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/entity/models"
	"ragflow/internal/tokenizer"
)

func setupModelChatCompletionAPI(t *testing.T) *gin.Engine {
	t.Helper()
	t.Setenv("ALLOW_ANY_HOST", "true")
	engine, _ := setupChannelCompletionAPI(t)
	if err := tokenizer.InitCL100KEncoder(); err != nil {
		t.Fatal(err)
	}
	if err := models.InitProviderManager(filepath.Join("..", "..", "conf", "models")); err != nil {
		t.Fatal(err)
	}
	return engine
}

type chatModelRequestFixture struct {
	mu       sync.Mutex
	requests []map[string]any
}

func newChatModelRequestFixture(t *testing.T) (*chatModelRequestFixture, string) {
	t.Helper()
	fixture := &chatModelRequestFixture{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode provider request: %v", err)
		}
		fixture.mu.Lock()
		fixture.requests = append(fixture.requests, body)
		fixture.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"id":"thinking-test","base_resp":{"status_code":0},"choices":[{"message":{"content":"pong"}}],"usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5}}`)
	}))
	t.Cleanup(server.Close)
	return fixture, server.URL + "/v1"
}

func (f *chatModelRequestFixture) takeRequests() []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	requests := f.requests
	f.requests = nil
	return requests
}

func createChatFixtureRows(t *testing.T, rows ...any) {
	t.Helper()
	for _, row := range rows {
		if err := dao.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
}

func seedChatModelProvider(t *testing.T, provider, baseURL string) {
	t.Helper()
	extra := modelFixtureExtra(t, baseURL)
	createChatFixtureRows(t,
		&entity.TenantModelProvider{ID: provider + "-provider", UserID: "user-1", TenantID: "user-1", ProviderName: provider},
		&entity.TenantModelInstance{ID: provider + "-instance", ProviderID: provider + "-provider", InstanceName: "default", APIKey: "fixture-key", Status: "active", Extra: extra},
	)
}

func seedChatModelDialog(t *testing.T, id, provider, model string) {
	t.Helper()
	createChatFixtureRows(t,
		&entity.TenantModel{ID: id + "-model", ProviderID: provider + "-provider", InstanceID: provider + "-instance", ModelName: model, ModelType: int(entity.ModelTypeChat), Status: "active"},
		&entity.Chat{ID: id + "-chat", UserID: "user-1", TenantID: "user-1", Name: new("Thinking test"), Status: new("1"), LLMID: id + "-model", LLMSetting: entity.JSONMap{"effort": "medium"}, PromptConfig: entity.JSONMap{}, KBIDs: entity.JSONSlice{}},
	)
}

func modelFixtureExtra(t *testing.T, baseURL string) string {
	t.Helper()
	extra, err := json.Marshal(map[string]string{"base_url": baseURL})
	if err != nil {
		t.Fatal(err)
	}
	return string(extra)
}

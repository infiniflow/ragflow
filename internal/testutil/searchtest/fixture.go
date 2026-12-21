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

// Package searchtest exercises search translation with SQLite and local model endpoints.
package searchtest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
	"gorm.io/gorm"

	"ragflow/internal/common"
	"ragflow/internal/entity"
)

const Query = "query-private"
const translation = "What is\r\nRAG?\n===\nWas ist\nRAG?"
const translated = "What is RAG?\nWas ist RAG?"

type Fixture struct {
	db      *gorm.DB
	mu      sync.Mutex
	calls   []string
	prompts []string
	inputs  []string
}

// New uses an existing dataset and membership fixture. Each tenant has its own
// endpoint so a call to the wrong tenant is observable even for identical models.
func New(t *testing.T, db *gorm.DB, datasetTenant, appUser string) *Fixture {
	t.Helper()
	f := &Fixture{db: db}
	if err := db.AutoMigrate(&entity.Search{}, &entity.TenantModelProvider{}, &entity.TenantModelInstance{}, &entity.TenantModel{}); err != nil {
		t.Fatal(err)
	}
	status := string(entity.StatusValid)
	create := func(row any) {
		t.Helper()
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	create(&entity.Search{ID: "app", TenantID: "team", UserID: appUser, CreatedBy: appUser, Status: &status, SearchConfig: entity.JSONMap{}})
	for _, tenant := range slices.Compact([]string{"team", datasetTenant, "other"}) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { f.respond(t, tenant, w, r) }))
		t.Cleanup(srv.Close)
		create(&entity.TenantModelProvider{ID: tenant, UserID: tenant, TenantID: tenant, ProviderName: "OpenAI-API-Compatible"})
		create(&entity.TenantModelInstance{ID: tenant, ProviderID: tenant, InstanceName: "local", APIKey: "test", Status: "active", Extra: fmt.Sprintf(`{"base_url":%q}`, srv.URL)})
		models := []string{tenant + "-default"}
		if tenant == "team" {
			models = append(models, "translator", "second", "disabled", "http-error", "body-error", "keyword")
		}
		if tenant == datasetTenant {
			models = append(models, "embed")
		}
		for _, id := range models {
			model := &entity.TenantModel{ID: id, ProviderID: tenant, InstanceID: tenant, ModelName: id, ModelType: int(entity.ModelTypeChat), Status: "active", Extra: "{}"}
			if id == "disabled" {
				model.Status = "inactive"
			}
			if id == "embed" {
				model.ModelType = int(entity.ModelTypeEmbedding)
			}
			create(model)
		}
		if err := db.Model(&entity.UserTenant{}).Where("tenant_id = ?", tenant).Update("llm_id", tenant+"-default").Error; err != nil {
			t.Fatal(err)
		}
	}
	return f
}

func (f *Fixture) Save(t *testing.T, model, languages any) {
	t.Helper()
	cfg := entity.JSONMap{"chat_id": model, "cross_languages": languages}
	if err := f.db.Model(&entity.Search{}).Where("id = ?", "app").Update("search_config", cfg).Error; err != nil {
		t.Fatal(err)
	}
}

func (f *Fixture) respond(t *testing.T, tenant string, w http.ResponseWriter, r *http.Request) {
	var req struct {
		Model    string
		Messages []struct{ Content string }
		Input    []string
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		t.Error(err)
		w.WriteHeader(400)
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	if len(req.Input) > 0 {
		f.inputs = append(f.inputs, req.Input...)
		fmt.Fprint(w, `{"data":[{"embedding":[1.0,0.0],"index":0}]}`)
		return
	}
	if len(req.Messages) != 2 {
		t.Errorf("unexpected model request: %+v", req)
		w.WriteHeader(400)
		return
	}
	f.calls = append(f.calls, tenant+"/"+req.Model)
	f.prompts = append(f.prompts, strings.ReplaceAll(req.Messages[1].Content, "\r\n", "\n"))
	switch req.Model {
	case "http-error", "body-error":
		if req.Model == "http-error" {
			w.WriteHeader(http.StatusBadRequest)
		}
		fmt.Fprint(w, `{"error":{"message":"error-private query-private"}}`)
	case "keyword":
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"keyword-private"}}]}`)
	default:
		fmt.Fprintf(w, `{"choices":[{"message":{"role":"assistant","content":%q}}]}`, translation)
	}
}

// Check consumes all calls, including unexpected attempts at a fallback model.
func (f *Fixture) Check(t *testing.T, languages, input string, calls ...string) {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if !slices.Equal(f.calls, calls) {
		t.Errorf("model calls %v, want %v", f.calls, calls)
	}
	if len(calls) > 0 && languages != "" && (len(f.prompts) == 0 || !strings.Contains(f.prompts[0], Query+"\n===\n"+languages+"\n")) {
		t.Errorf("prompts %q, want %s", f.prompts, languages)
	}
	if input != "" && !slices.Equal(f.inputs, []string{input}) {
		t.Errorf("embedding input %q, want %q", f.inputs, input)
	}
	f.calls, f.prompts, f.inputs = nil, nil, nil
}

// Privacy runs the same log and embedding assertions through both retrieval services.
func (f *Fixture) Privacy(t *testing.T, operation string, run func(keyword bool) error) {
	t.Helper()
	for _, tc := range []struct {
		name, model, keyword, input string
		calls                       []string
	}{
		{"success", "translator", "", translated, []string{"team/translator"}},
		{"disabled", "", "", Query, nil},
		{"missing", "missing", "", Query, nil},
		{"http error", "http-error", "", Query, []string{"team/http-error"}},
		{"body error", "body-error", "", Query, []string{"team/body-error"}},
		{"keyword", "translator", "keyword", translated + ",keyword-private", []string{"team/translator", "team/keyword"}},
		{"keyword error", "", "http-error", Query, []string{"team/http-error"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var languages []string
			if tc.model != "" {
				languages = []string{"German"}
			}
			f.Save(t, tc.model, languages)
			if tc.keyword != "" {
				if err := f.db.Model(&entity.UserTenant{}).Where("tenant_id = ?", "team").Update("llm_id", tc.keyword).Error; err != nil {
					t.Fatal(err)
				}
			}
			core, logs := observer.New(zap.DebugLevel)
			logger, sugar := common.Logger, common.Sugar
			common.Logger = zap.New(core)
			common.Sugar = common.Logger.Sugar()
			t.Cleanup(func() { common.Logger, common.Sugar = logger, sugar })
			if err := run(tc.keyword != ""); err != nil {
				t.Fatal(err)
			}
			f.Check(t, strings.Join(languages, ", "), tc.input, tc.calls...)
			for _, entry := range logs.All() {
				text := fmt.Sprint(entry.Message, entry.ContextMap())
				for _, marker := range []string{Query, "What is", "Was ist", "keyword-private", "error-private", "filter-private"} {
					if strings.Contains(text, marker) {
						t.Errorf("log leaked %q: %s", marker, text)
					}
				}
			}
			if logs.FilterMessage(operation+" started").Len() != 1 || logs.FilterMessage(operation+" completed").FilterFieldKey("chunkCount").Len() != 1 {
				t.Error("missing retrieval lifecycle logs")
			}
			if tc.keyword == "http-error" && logs.FilterMessage("Failed to extract keywords from question").Len() != 1 {
				t.Error("missing keyword failure log")
			}
		})
	}
}

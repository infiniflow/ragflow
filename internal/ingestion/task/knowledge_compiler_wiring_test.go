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

package task

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"ragflow/internal/agent/runtime"
	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/engine"
	"ragflow/internal/engine/types"
	"ragflow/internal/entity"
	"ragflow/internal/entity/models"
	kc "ragflow/internal/ingestion/component/knowledge_compiler/common"
	"ragflow/internal/testutil"
	"ragflow/internal/tokenizer"
)

// TestKnowledgeCompilerRegisteredByWiring locks the composition-root contract:
// the task package imports the knowledge_compiler root package (via blank
// import in knowledge_compiler_wiring.go) so its init() registers the
// knowledge-compilation component under the unified name "Compiler" in the
// production runtime registry. Without this blank import the component is never
// registered and an ingestor consuming a canvas with a Compiler node fails with
// "unknown component".
func TestKnowledgeCompilerRegisteredByWiring(t *testing.T) {
	factory, category, _, ok := runtime.DefaultRegistry.Lookup("Compiler")
	if !ok {
		t.Fatal("knowledge-compiler component \"Compiler\" is not registered; the task package blank-import must be present for its init() to run")
	}
	if category != runtime.CategoryIngestion {
		t.Fatalf("component \"Compiler\" category = %q, want %q", category, runtime.CategoryIngestion)
	}
	if factory == nil {
		t.Fatal("component \"Compiler\" registered with a nil factory")
	}
}

type wikiPageStoreEngine struct {
	engine.DocEngine
	row       map[string]interface{}
	searchReq *types.SearchRequest
	getCalls  int
}

func (e *wikiPageStoreEngine) Search(_ context.Context, req *types.SearchRequest) (*types.SearchResult, error) {
	e.searchReq = req
	row := make(map[string]interface{})
	for _, field := range req.SelectFields {
		if value, ok := e.row[field]; ok {
			row[field] = value
		}
	}
	return &types.SearchResult{Chunks: []map[string]interface{}{row}}, nil
}

func (e *wikiPageStoreEngine) GetChunk(_ context.Context, _, _ string, _ []string) (interface{}, error) {
	e.getCalls++
	return nil, nil
}

func TestWikiPageStoreReturnsMetadataWithoutFetchingBody(t *testing.T) {
	paths := []struct {
		name      string
		available int
		read      func(context.Context, *kcWikiPageStore) ([]kc.WikiPageCandidate, error)
	}{
		{name: "similar", available: 1, read: func(ctx context.Context, store *kcWikiPageStore) ([]kc.WikiPageCandidate, error) {
			return store.FindSimilarPages(ctx, "t1", "kb1", []float32{1, 2}, 3)
		}},
		{name: "slug", available: 1, read: func(ctx context.Context, store *kcWikiPageStore) ([]kc.WikiPageCandidate, error) {
			page, err := store.GetPageBySlug(ctx, "t1", "kb1", "entity/alpha")
			if page == nil {
				return nil, err
			}
			return []kc.WikiPageCandidate{*page}, err
		}},
		{name: "source chunks", available: 0, read: func(ctx context.Context, store *kcWikiPageStore) ([]kc.WikiPageCandidate, error) {
			return store.FindPagesBySourceChunks(ctx, "t1", "kb1", []string{"source1"}, 3)
		}},
	}
	row := map[string]interface{}{
		"id": "page1", "slug_kwd": "entity/alpha", "title_kwd": "Alpha",
		"page_type_kwd": "entity", "summary_with_weight": "Alpha summary",
		"content_with_weight": "stale body must not be fetched", "compile_kwd": "wiki_page",
	}
	for _, path := range paths {
		t.Run(path.name, func(t *testing.T) {
			eng := &wikiPageStoreEngine{row: row}
			pages, err := path.read(t.Context(), &kcWikiPageStore{docEngine: eng})
			if err != nil {
				t.Fatalf("read error = %v", err)
			}
			if eng.getCalls != 0 {
				t.Fatalf("GetChunk calls = %d, want 0", eng.getCalls)
			}
			if len(pages) != 1 || pages[0].Slug != "entity/alpha" || pages[0].Summary != "Alpha summary" {
				t.Fatalf("pages = %+v, want metadata-only candidate", pages)
			}
			if got := eng.searchReq.Filter["available_int"]; got != path.available {
				t.Fatalf("available_int filter = %v, want %d", got, path.available)
			}
			for _, field := range eng.searchReq.SelectFields {
				if field == "content_with_weight" {
					t.Fatal("page body should not be selected during reconciliation")
				}
			}
		})
	}
}

// TestDatasetEmbeddingIDBindsTheDatasetModel verifies that the compile task
// binds the authoritative embd_id column directly; the legacy tenant_embd_id
// column is no longer consulted.
func TestDatasetEmbeddingIDBindsTheDatasetModel(t *testing.T) {
	tenantModel := "tenant-model-1"

	tests := []struct {
		name string
		kb   *entity.Knowledgebase
		want string
	}{
		{name: "nil knowledgebase", kb: nil, want: ""},
		{name: "dataset model", kb: &entity.Knowledgebase{EmbdID: "bge-large"}, want: "bge-large"},
		{
			name: "tenant column is ignored",
			kb:   &entity.Knowledgebase{EmbdID: "bge-large", TenantEmbdID: &tenantModel},
			want: "bge-large",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := datasetEmbeddingID(tc.kb); got != tc.want {
				t.Fatalf("datasetEmbeddingID() = %q, want %q", got, tc.want)
			}
		})
	}
}

// GenJSON sets ChatRequest.JSONMode on every knowledge-compiler call; the
// production invoker used to drop it, so the provider never received
// response_format and replied with prose (#22402). chatConfigForRequest is the
// single place that maps the request onto the provider config.
func TestChatConfigForRequestCarriesJSONMode(t *testing.T) {
	cfg := chatConfigForRequest(kc.ChatRequest{JSONMode: true})
	if cfg == nil || cfg.JSONMode == nil || !*cfg.JSONMode {
		t.Fatalf("config = %+v, want JSONMode enabled so response_format is requested", cfg)
	}

	if cfg.RequireThinkingOff || cfg.PreferThinkingOff {
		t.Fatalf("unexpected thinking-off flags: %+v", cfg)
	}

	if cfg := chatConfigForRequest(kc.ChatRequest{}); cfg != nil {
		t.Fatalf("config = %+v, want nil so the driver defaults apply", cfg)
	}
}

// TestKnowledgeCompilerProductionDepsWiresTokenizer guards the production Deps
// wiring: PackBatches sizes extraction batches by Deps.Tokenizer, and a nil
// Tokenizer falls back to bytes/4. CJK text is 3 UTF-8 bytes per character but
// counts well over one cl100k token per character, so bytes/4 undercounts it
// and overflows the half-context batch budget. Resolve through the real
// production resolver and assert the injected Tokenizer returns cl100k counts.
func TestKnowledgeCompilerProductionDepsWiresTokenizer(t *testing.T) {
	if err := tokenizer.InitCL100KEncoder(); err != nil {
		t.Fatal(err)
	}
	db := testutil.OpenTestSQLite(t)

	prevDB, prevDeps := dao.DB, kcWiringDeps
	dao.DB = db
	InitKnowledgeCompilerDeps(db, nil)
	t.Cleanup(func() {
		dao.DB = prevDB
		kcWiringDeps = prevDeps
	})

	// A non-empty llmID skips the default-model lookup. The model metadata
	// lookup fails against the empty in-memory DB, which the resolver tolerates
	// by keeping the default context length, so resolution still succeeds.
	deps, err := newKnowledgeCompilerDepsResolver()(t.Context(), "tenant", "model-ref", "embedding-ref")
	if err != nil {
		t.Fatalf("resolve production deps: %v", err)
	}
	if deps.Tokenizer == nil {
		t.Fatal("production Deps.Tokenizer is nil; PackBatches would fall back to bytes/4")
	}
	text := strings.Repeat("知识图谱抽取预算", 64)
	fallback := (len(text) + 3) / 4
	if got := deps.Tokenizer.NumTokens(text); got <= fallback {
		t.Fatalf("Deps.Tokenizer.NumTokens(%d bytes of CJK) = %d, want above the bytes/4 fallback %d", len(text), got, fallback)
	}
}

func TestChatConfigForRequestThinking(t *testing.T) {
	off := false
	on := true
	for _, tc := range []struct {
		name       string
		request    kc.ChatRequest
		wantNil    bool
		wantOffReq bool
		wantPrefer bool
		wantThink  *bool
	}{
		{name: "disable thinking", request: kc.ChatRequest{DisableThinking: true}, wantPrefer: true, wantThink: &off},
		{name: "explicit thinking off", request: kc.ChatRequest{Thinking: &off}, wantOffReq: true, wantThink: &off},
		{name: "explicit thinking on", request: kc.ChatRequest{Thinking: &on}, wantThink: &on},
		{name: "explicit on overrides compiler default", request: kc.ChatRequest{Thinking: &on, DisableThinking: true}, wantThink: &on},
		{name: "plain default", request: kc.ChatRequest{}, wantNil: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := chatConfigForRequest(tc.request)
			if tc.wantNil {
				if cfg != nil {
					t.Fatalf("config = %+v, want nil", cfg)
				}
				return
			}
			if cfg == nil {
				t.Fatal("config is nil")
			}
			if cfg.RequireThinkingOff != tc.wantOffReq {
				t.Errorf("RequireThinkingOff = %v, want %v", cfg.RequireThinkingOff, tc.wantOffReq)
			}
			if cfg.PreferThinkingOff != tc.wantPrefer {
				t.Errorf("PreferThinkingOff = %v, want %v", cfg.PreferThinkingOff, tc.wantPrefer)
			}
			if cfg.Thinking == nil || *cfg.Thinking != *tc.wantThink {
				t.Errorf("Thinking = %v, want %v", cfg.Thinking, *tc.wantThink)
			}
		})
	}
}

func TestChatConfigForRequestAnthropicThinkingPayload(t *testing.T) {
	t.Setenv(common.EnvAllowAnyHost, "true")

	for _, tc := range []struct {
		name        string
		request     kc.ChatRequest
		wantDisable bool
	}{
		{name: "compiler disables thinking", request: kc.ChatRequest{DisableThinking: true}, wantDisable: true},
		{name: "default chat preserves server default", request: kc.ChatRequest{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Errorf("decode request: %v", err)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				thinking, present := body["thinking"]
				if !tc.wantDisable {
					if present {
						t.Errorf("thinking = %v, want omitted", thinking)
					}
				} else {
					thinkingMap, ok := thinking.(map[string]any)
					if !ok || thinkingMap["type"] != "disabled" {
						t.Errorf("thinking = %v, want disabled", thinking)
					}
				}
				_ = json.NewEncoder(w).Encode(map[string]any{
					"content": []map[string]any{{"type": "text", "text": "compiled"}},
				})
			}))
			defer srv.Close()

			modelName := "claude-sonnet-4-5-20250929"
			apiKey := "test-key"
			driver := models.NewAnthropicModel(map[string]string{"default": srv.URL}, models.URLSuffix{Chat: "v1/messages"})
			model := models.NewChatModel(driver, &modelName, &models.APIConfig{ApiKey: &apiKey})
			if _, err := model.ChatWithMessages(t.Context(), []models.Message{{Role: "user", Content: "ping"}}, chatConfigForRequest(tc.request), nil); err != nil {
				t.Fatalf("ChatWithMessages: %v", err)
			}
		})
	}
}

func TestChatConfigForRequestMinimaxAdaptiveThinking(t *testing.T) {
	t.Setenv(common.EnvAllowAnyHost, "true")
	for _, modelName := range []string{"MiniMax-M4", "MiniMax-M3.1-Flash"} {
		t.Run(modelName, func(t *testing.T) {
			called := false
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				called = true
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Errorf("decode request: %v", err)
					return
				}
				thinking, ok := body["thinking"].(map[string]any)
				if !ok || thinking["type"] != "adaptive" {
					t.Errorf("thinking = %v, want adaptive", body["thinking"])
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"choices": []map[string]any{{"message": map[string]any{"role": "assistant", "content": "compiled"}}}})
			}))
			defer srv.Close()
			apiKey := "test-key"
			driver := models.NewMinimaxModel(map[string]string{"default": srv.URL}, models.URLSuffix{Chat: "v1/text/chatcompletion_v2"})
			_, err := driver.ChatWithMessages(t.Context(), modelName, []models.Message{{Role: "user", Content: "ping"}}, &models.APIConfig{ApiKey: &apiKey}, chatConfigForRequest(kc.ChatRequest{DisableThinking: true}), nil)
			if err != nil {
				t.Fatalf("ChatWithMessages: %v", err)
			}
			if !called {
				t.Error("provider received no request")
			}
		})
	}
}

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
	"errors"
	"testing"

	"gorm.io/gorm"

	"ragflow/internal/agent/runtime"
	"ragflow/internal/engine"
	"ragflow/internal/engine/types"
	"ragflow/internal/entity"
	kc "ragflow/internal/ingestion/component/knowledge_compiler/common"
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

// TestDatasetEmbeddingIDBindsTheDatasetModel mirrors Python's compile-task
// binding: the tenant-level model wins over the dataset's own, a blank tenant id
// falls back to the dataset model, and an empty id defers to the tenant default.
func TestDatasetEmbeddingIDBindsTheDatasetModel(t *testing.T) {
	tenantModel := "tenant-model-1"
	blank := "  "

	tests := []struct {
		name string
		kb   *entity.Knowledgebase
		want string
	}{
		{name: "nil knowledgebase", kb: nil, want: ""},
		{name: "dataset model", kb: &entity.Knowledgebase{EmbdID: "bge-large"}, want: "bge-large"},
		{
			name: "tenant model wins",
			kb:   &entity.Knowledgebase{EmbdID: "bge-large", TenantEmbdID: &tenantModel},
			want: "tenant-model-1",
		},
		{
			name: "blank tenant model falls back",
			kb:   &entity.Knowledgebase{EmbdID: "bge-large", TenantEmbdID: &blank},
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

	if cfg := chatConfigForRequest(kc.ChatRequest{}); cfg != nil {
		t.Fatalf("config = %+v, want nil so the driver defaults apply", cfg)
	}
}

func TestRecordDatasetArtifactRemovalsReportsLookupFailure(t *testing.T) {
	dirtyWikiReconcileSetup(t)
	err := recordDatasetArtifactRemovals(t.Context(), "missing", 9, []string{"gone"})
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("want missing dataset error, got %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := recordDatasetArtifactRemovals(ctx, "dataset", 9, []string{"gone"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("want canceled lookup error, got %v", err)
	}
}

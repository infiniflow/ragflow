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

package dataset

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/engine/types"
	"ragflow/internal/entity"
	"ragflow/internal/permission"
	"ragflow/internal/service"
	"ragflow/internal/service/nlp"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

func TestSearchDatasetsResolvesSavedRerankerInSearchTenant(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	if err := db.AutoMigrate(&entity.Search{}); err != nil {
		t.Fatal(err)
	}
	insertCreateDatasetTenant(t, "team")
	insertCreateDatasetTenant(t, "member")
	ensureDatasetTestMembership(t, "member", "team", "normal")
	ensureDatasetTestMembership(t, "other-member", "team", "normal")

	valid := string(entity.StatusValid)
	app := &entity.Search{ID: "app", TenantID: "team", CreatedBy: "member", Status: &valid,
		SearchConfig: entity.JSONMap{"rerank_id": "team-model"}}
	for _, row := range []any{
		&entity.Knowledgebase{ID: "kb", TenantID: "team", CreatedBy: "team", Permission: "team", Status: &valid},
		app,
		&entity.TenantModelProvider{ID: "team-provider", UserID: "team", TenantID: "team", ProviderName: "Xinference"},
		&entity.TenantModelInstance{ID: "team-instance", ProviderID: "team-provider", InstanceName: "local", Status: "active", Extra: "{}"},
		&entity.TenantModel{ID: "team-model", ProviderID: "team-provider", InstanceID: "team-instance", ModelName: "test-reranker", ModelType: int(entity.ModelTypeRerank), Status: "active"},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("seed %T: %v", row, err)
		}
	}
	grantDatasetTestResource(t, "team", "kb", "kb", "other-member", "read")

	svc := &DatasetService{kbDAO: dao.NewKnowledgebaseDAO(), searchService: service.NewSearchService()}
	// Reranking rejects page 2 after resolving the model and before querying the index.
	req := &service.SearchDatasetsRequest{
		Question: "example", DatasetIDs: []string{"kb"}, SearchID: &app.ID, Page: iptr(2),
	}
	otherCtx := withDatasetTestContext(t.Context(), "other-member", "team")
	if _, err := svc.SearchDatasets(otherCtx, req); !errors.Is(err, permission.ErrPermissionDenied) {
		t.Errorf("search without app access returned %v, want permission denied", err)
	}

	ctx := withDatasetTestContext(t.Context(), "member", "member")
	_, err := svc.SearchDatasets(ctx, req)
	if common.GetRAGFlowType() == common.EnterpriseEdition {
		if !errors.Is(err, permission.ErrResourceNotFound) {
			t.Errorf("search with a dataset outside the active tenant returned %v, want resource not found", err)
		}
		return
	}
	if err == nil || !strings.Contains(err.Error(), "Pagination is not supported when rerank_mdl is specified") {
		t.Errorf("search with saved team model returned %v, want rerank pagination error", err)
	}

	if err := db.Model(app).Update("search_config", entity.JSONMap{}).Error; err != nil {
		t.Fatal(err)
	}
	req.RerankID = sptr("team-model")
	if _, err := svc.SearchDatasets(ctx, req); err == nil || !strings.Contains(err.Error(), "can use only its owner's model configuration") {
		t.Errorf("search with request-supplied team model returned %v, want active tenant ownership error", err)
	}
}

func TestSearchDatasetRequestToSearchDatasetsRequest(t *testing.T) {
	page := 2
	pageSize := 15
	knnTopK := 128
	knnNumCandidates := 256
	keyword := true
	similarityThreshold := 0.42
	vectorSimilarityWeight := 0.8
	searchID := "search-1"
	rerankID := "rerank-1"
	includeKnowledgeCompilation := false
	req := &service.SearchDatasetRequest{
		Question:               "hello world",
		Page:                   &page,
		PageSize:               &pageSize,
		DocumentIDs:            []string{"doc-1", "doc-2"},
		KNNTopK:                &knnTopK,
		KNNNumCandidates:       &knnNumCandidates,
		CrossLanguages:         []string{"en", "zh"},
		SearchID:               &searchID,
		MetadataCondition:      map[string]interface{}{"logic": "and"},
		RerankID:               &rerankID,
		Keyword:                &keyword,
		SimilarityThreshold:    &similarityThreshold,
		VectorSimilarityWeight: &vectorSimilarityWeight,
		IncludeCompiledChunks:  &includeKnowledgeCompilation,

		KnowledgeCompilationScope: "all",
	}

	converted := req.ToSearchDatasetsRequest("dataset-1")
	if len(converted.DatasetIDs) != 1 || converted.DatasetIDs[0] != "dataset-1" {
		t.Fatalf("dataset_ids=%v want [dataset-1]", converted.DatasetIDs)
	}
	if converted.Question != req.Question || converted.Page != req.Page || converted.PageSize != req.PageSize {
		t.Fatalf("converted request did not preserve pagination/question fields: %#v", converted)
	}
	if len(converted.DocumentIDs) != 2 || converted.DocumentIDs[0] != "doc-1" || converted.DocumentIDs[1] != "doc-2" {
		t.Fatalf("document_ids=%v want [doc-1 doc-2]", converted.DocumentIDs)
	}
	if converted.KNNTopK != req.KNNTopK || converted.KNNNumCandidates != req.KNNNumCandidates || converted.SearchID != req.SearchID {
		t.Fatalf("converted request did not preserve optional fields: %#v", converted)
	}
	if converted.MetadataCondition["logic"] != "and" || converted.RerankID != req.RerankID || converted.Keyword != req.Keyword {
		t.Fatalf("converted request did not preserve search config fields: %#v", converted)
	}
	if converted.SimilarityThreshold != req.SimilarityThreshold || converted.VectorSimilarityWeight != req.VectorSimilarityWeight {
		t.Fatalf("converted request did not preserve thresholds: %#v", converted)
	}
	if converted.IncludeCompiledChunks != req.IncludeCompiledChunks {
		t.Fatalf("converted request did not preserve include_knowledge_compilation: %#v", converted)
	}
	if converted.KnowledgeCompilationScope != req.KnowledgeCompilationScope {
		t.Fatalf("knowledge_compilation_scope=%v want %v", converted.KnowledgeCompilationScope, req.KnowledgeCompilationScope)
	}
}

func TestKnowledgeCompilationFilter(t *testing.T) {
	rows := []map[string]interface{}{
		{"id": "source-1", "doc_id": "doc-1"},
		{"id": "source-2", "doc_id": "doc-2"},
		{"id": "document-1", "compile_kwd": "graph", "scope_kwd": "doc", "doc_id": "doc-1"},
		{"id": "document-2", "compile_kwd": "graph", "scope_kwd": "doc", "doc_id": "doc-2"},
		{"id": "dataset-1", "compile_kwd": "graph", "scope_kwd": "dataset", "doc_id": "kb-1", "source_doc_ids": []string{"doc-1", "doc-2"}},
		{"id": "dataset-2", "compile_kwd": "graph", "scope_kwd": "dataset", "doc_id": "kb-1", "source_doc_ids": []string{"doc-2"}},
		{"id": "unscoped", "compile_kwd": "graph", "doc_id": "doc-2"},
	}
	for _, tt := range []struct {
		name         string
		include      *bool
		scope        string
		docIDs, want []string
	}{
		{name: "omitted", want: []string{"source-1", "source-2", "dataset-1", "dataset-2"}},
		{name: "omitted with compilation enabled", include: new(true), want: []string{"source-1", "source-2", "dataset-1", "dataset-2"}},
		{name: "omitted with compilation disabled", include: new(false), want: []string{"source-1", "source-2"}},
		{name: "omitted with selected document", docIDs: []string{"doc-1"}, want: []string{"source-1", "dataset-1", "dataset-2"}},
		{name: "dataset", include: new(true), scope: "dataset", want: []string{"source-1", "source-2", "dataset-1", "dataset-2"}},
		{name: "document", include: new(true), scope: "document", want: []string{"source-1", "source-2", "document-1", "document-2"}},
		{name: "all", include: new(true), scope: "all", want: []string{"source-1", "source-2", "document-1", "document-2", "dataset-1", "dataset-2", "unscoped"}},
		{name: "default include", scope: "document", want: []string{"source-1", "source-2", "document-1", "document-2"}},
		{name: "disabled overrides scope", include: new(false), scope: "all", want: []string{"source-1", "source-2"}},
		{name: "all with selected document", scope: "all", docIDs: []string{"doc-1"}, want: []string{"source-1", "document-1", "dataset-1", "dataset-2"}},
		{name: "dataset with selected document", scope: "dataset", docIDs: []string{"doc-1"}, want: []string{"source-1", "dataset-1", "dataset-2"}},
		{name: "document with selected document", scope: "document", docIDs: []string{"doc-1"}, want: []string{"source-1", "document-1"}},
		{name: "all with unscoped compilation", scope: "all", docIDs: []string{"doc-2"}, want: []string{"source-2", "document-2", "dataset-1", "dataset-2", "unscoped"}},
		{name: "dataset with unrelated document", scope: "dataset", docIDs: []string{"doc-3"}, want: []string{"dataset-1", "dataset-2"}},
		{name: "document with unrelated document", scope: "document", docIDs: []string{"doc-3"}},
		{name: "all with unrelated document", scope: "all", docIDs: []string{"doc-3"}, want: []string{"dataset-1", "dataset-2"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			req := nlp.RetrievalSearchRequest{DocIDs: tt.docIDs, Filter: knowledgeCompilationFilter(tt.include, tt.scope)}
			if len(tt.docIDs) > 0 && (tt.include == nil || *tt.include) && tt.scope != "document" {
				req.DocIDs = append(slices.Clone(tt.docIDs), "kb-1")
			}
			filter := req.GetFilters()
			var got []string
			for _, row := range rows {
				if matchesKnowledgeCompilationFilter(filter, row) {
					got = append(got, row["id"].(string))
				}
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("matched chunks=%v want %v", got, tt.want)
			}
		})
	}
}

func matchesKnowledgeCompilationFilter(filter, row map[string]interface{}) bool {
	for field, value := range filter {
		switch field {
		case "or":
			matched := false
			for _, branch := range types.FilterClauses(value) {
				matched = matched || matchesKnowledgeCompilationFilter(branch, row)
			}
			if !matched {
				return false
			}
		case "must_not":
			if matchesKnowledgeCompilationFilter(value.(map[string]interface{}), row) {
				return false
			}
		case "exists":
			if row[value.(string)] == nil {
				return false
			}
		default:
			if values, ok := value.([]string); ok {
				matched := false
				for _, expected := range values {
					if actual, ok := row[field].([]string); ok {
						for _, item := range actual {
							matched = matched || item == expected
						}
					} else {
						matched = matched || row[field] == expected
					}
				}
				if !matched {
					return false
				}
			} else if row[field] != value {
				return false
			}
		}
	}
	return true
}

// TestFormatDatasetSearchChunksCompilationVisibility verifies visibility of compilation metadata including source_doc_ids.
func TestFormatDatasetSearchChunksCompilationVisibility(t *testing.T) {
	enabled, disabled := true, false
	for _, tt := range []struct {
		name    string
		include *bool
		present bool
	}{
		{name: "disabled", include: &disabled},
		{name: "enabled", include: &enabled, present: true},
		{name: "unspecified", present: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			chunks := []map[string]interface{}{
				{"chunk_id": "compiled-1", "content_with_weight": "compiled content", "compile_kwd": "page_index", "source_doc_ids": []string{"doc-1"}, "vector": []float64{1}},
				{"chunk_id": "ordinary-1", "content_with_weight": "ordinary content"},
			}
			formatDatasetSearchChunks(chunks, tt.include)
			if len(chunks) != 2 || chunks[0]["id"] != "compiled-1" || chunks[0]["content"] != "compiled content" {
				t.Fatalf("API fields changed: %#v", chunks)
			}
			kind, present := chunks[0]["compile_kwd"]
			if present != tt.present || (present && kind != "page_index") {
				t.Fatalf("compile_kwd = %v, present = %v; want present = %v", kind, present, tt.present)
			}
			sourceDocs, hasSourceDocs := chunks[0]["source_doc_ids"]
			if hasSourceDocs != tt.present {
				t.Fatalf("source_doc_ids present = %v, want present = %v", hasSourceDocs, tt.present)
			}
			if tt.present && !reflect.DeepEqual(sourceDocs, []string{"doc-1"}) {
				t.Fatalf("source_doc_ids = %v, want [doc-1]", sourceDocs)
			}
			if _, present := chunks[1]["compile_kwd"]; present {
				t.Fatalf("ordinary chunk has compilation marker: %#v", chunks[1])
			}
			if _, present := chunks[1]["source_doc_ids"]; present {
				t.Fatalf("ordinary chunk has source_doc_ids: %#v", chunks[1])
			}
			if _, present := chunks[0]["vector"]; present {
				t.Fatalf("API chunk still has vector: %#v", chunks[0])
			}
		})
	}
}

func TestDisabledCompilationStillPromotesOrdinaryParent(t *testing.T) {
	disabled := false
	eng := &compilationSearchEngine{rows: []map[string]interface{}{
		{"id": "compiled", "compile_kwd": "page_index", "available_int": 1},
		{"id": "child-1", "mom_id": "parent-1", "doc_id": "doc-1", "kb_id": "kb-1", "available_int": 1},
		{"id": "parent-1", "doc_id": "doc-1", "kb_id": "kb-1", "content_with_weight": "parent content", "available_int": 0},
	}}
	filter := knowledgeCompilationFilter(&disabled, "all")
	filter["available_int"] = 1
	hits, err := eng.Search(t.Context(), &types.SearchRequest{Filter: filter})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits.Chunks) != 1 || hits.Chunks[0]["id"] != "child-1" {
		t.Fatalf("initial hits = %#v, want only the ordinary child", hits.Chunks)
	}
	hits.Chunks[0]["chunk_id"] = hits.Chunks[0]["id"]
	chunks := nlp.RetrievalByChildren(hits.Chunks, []string{"tenant-1"}, eng, t.Context())
	formatDatasetSearchChunks(chunks, &disabled)
	if len(chunks) != 1 || chunks[0]["id"] != "parent-1" || chunks[0]["content"] != "parent content" {
		t.Fatalf("parent promotion changed: %#v", chunks)
	}
	if _, present := chunks[0]["compile_kwd"]; present {
		t.Fatalf("disabled response has compilation marker: %#v", chunks[0])
	}
}

type compilationSearchEngine struct {
	fakeChatDocEngine
	rows []map[string]interface{}
}

func (e *compilationSearchEngine) Search(_ context.Context, req *types.SearchRequest) (*types.SearchResult, error) {
	var chunks []map[string]interface{}
	for _, row := range e.rows {
		if !matchesKnowledgeCompilationFilter(req.Filter, row) {
			continue
		}
		chunk := make(map[string]interface{}, len(row))
		for field, value := range row {
			if len(req.SelectFields) == 0 || field == "id" || slices.Contains(req.SelectFields, field) {
				chunk[field] = value
			}
		}
		chunks = append(chunks, chunk)
	}
	return &types.SearchResult{Chunks: chunks, Total: int64(len(chunks))}, nil
}

type datasetEmptySearchEngine struct {
	fakeChatDocEngine
}

func (datasetEmptySearchEngine) Search(context.Context, *types.SearchRequest) (*types.SearchResult, error) {
	return &types.SearchResult{Chunks: []map[string]interface{}{}, Total: 0}, nil
}

func TestSearchDatasetsLogPrivacy(t *testing.T) {
	if err := nlp.InitQueryBuilder(""); err != nil {
		t.Fatal(err)
	}
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	if err := db.AutoMigrate(&entity.Search{}, &entity.TenantModelProvider{}, &entity.TenantModelInstance{}, &entity.TenantModel{}); err != nil {
		t.Fatal(err)
	}
	insertCreateDatasetTenant(t, "team")

	const (
		queryMarker      = "DS_QUERY_SECRET_MARKER_1A2B"
		translatedMarker = "DS_TRANSLATED_SECRET_MARKER_3C4D"
		keywordMarker    = "DS_KEYWORD_SECRET_MARKER_5E6F"
		errorEchoMarker  = "DS_ERROR_ECHO_SECRET_MARKER_7G8H"
	)

	newServer := func(body string, status int) *httptest.Server {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if status != http.StatusOK {
				w.WriteHeader(status)
			}
			fmt.Fprint(w, body)
		}))
		t.Cleanup(srv.Close)
		return srv
	}
	embdInputs := make(chan string, 8)
	embdSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Input []string `json:"input"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if len(req.Input) > 0 {
			embdInputs <- req.Input[0]
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"data":[{"embedding":[1.0,0.0],"index":0}]}`)
	}))
	t.Cleanup(embdSrv.Close)

	transOK := newServer(fmt.Sprintf(`{"choices":[{"message":{"role":"assistant","content":"%s"}}]}`, translatedMarker), http.StatusOK)
	transErr := newServer(fmt.Sprintf(`{"error":{"message":"echo %s %s"}}`, errorEchoMarker, queryMarker), http.StatusInternalServerError)
	kwOK := newServer(fmt.Sprintf(`{"choices":[{"message":{"role":"assistant","content":"%s"}}]}`, keywordMarker), http.StatusOK)

	valid := string(entity.StatusValid)
	docName := "doc.txt"
	app := &entity.Search{ID: "ds-app", TenantID: "team", UserID: "team", CreatedBy: "team", Status: &valid,
		SearchConfig: entity.JSONMap{"chat_id": "ds-ok", "cross_languages": []any{"English"}}}
	for _, row := range []any{
		&entity.Knowledgebase{ID: "kb", TenantID: "team", UserID: "team", CreatedBy: "team", EmbdID: "ds-embd", Permission: "team", Status: &valid},
		&entity.Document{ID: "doc", KbID: "kb", CreatedBy: "team", Name: &docName, ParserConfig: entity.JSONMap{}, Status: &valid},
		app,
		&entity.TenantModelProvider{ID: "ds-prov", UserID: "team", TenantID: "team", ProviderName: "OpenAI-API-Compatible"},
		&entity.TenantModelInstance{ID: "inst-ok", ProviderID: "ds-prov", InstanceName: "ok", APIKey: "test", Status: "active", Extra: fmt.Sprintf(`{"base_url":%q}`, transOK.URL)},
		&entity.TenantModelInstance{ID: "inst-err", ProviderID: "ds-prov", InstanceName: "err", APIKey: "test", Status: "active", Extra: fmt.Sprintf(`{"base_url":%q}`, transErr.URL)},
		&entity.TenantModelInstance{ID: "inst-kw", ProviderID: "ds-prov", InstanceName: "kw", APIKey: "test", Status: "active", Extra: fmt.Sprintf(`{"base_url":%q}`, kwOK.URL)},
		&entity.TenantModelInstance{ID: "inst-embd", ProviderID: "ds-prov", InstanceName: "embd", APIKey: "test", Status: "active", Extra: fmt.Sprintf(`{"base_url":%q}`, embdSrv.URL)},
		&entity.TenantModel{ID: "ds-ok", ProviderID: "ds-prov", InstanceID: "inst-ok", ModelName: "ok", ModelType: int(entity.ModelTypeChat), Status: "active", Extra: "{}"},
		&entity.TenantModel{ID: "ds-err", ProviderID: "ds-prov", InstanceID: "inst-err", ModelName: "err", ModelType: int(entity.ModelTypeChat), Status: "active", Extra: "{}"},
		&entity.TenantModel{ID: "ds-kw", ProviderID: "ds-prov", InstanceID: "inst-kw", ModelName: "kw", ModelType: int(entity.ModelTypeChat), Status: "active", Extra: "{}"},
		&entity.TenantModel{ID: "ds-embd", ProviderID: "ds-prov", InstanceID: "inst-embd", ModelName: "embd", ModelType: int(entity.ModelTypeEmbedding), Status: "active", Extra: "{}"},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Model(&entity.UserTenant{}).Where("user_id = ? AND tenant_id = ?", "team", "team").Update("llm_id", "ds-kw").Error; err != nil {
		t.Fatal(err)
	}

	svc := &DatasetService{
		kbDAO:         dao.NewKnowledgebaseDAO(),
		documentDAO:   dao.NewDocumentDAO(),
		searchService: service.NewSearchService(),
		docEngine:     datasetEmptySearchEngine{},
	}
	ctx := withDatasetTestContext(t.Context(), "team", "team")
	kwOn := true

	for _, tc := range []struct {
		name      string
		chatID    string
		languages any
		keyword   *bool
		wantInput string
	}{
		{"translation success", "ds-ok", []any{"English"}, nil, translatedMarker},
		{"translation disabled", "ds-ok", []any{}, nil, queryMarker},
		{"translation error echo", "ds-err", []any{"English"}, nil, queryMarker},
		{"keyword extraction", "ds-ok", []any{"English"}, &kwOn, translatedMarker + "," + keywordMarker},
		{"missing model", "missing-model", []any{"English"}, nil, queryMarker},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := db.Model(&entity.Search{}).Where("id = ?", app.ID).
				Update("search_config", entity.JSONMap{"chat_id": tc.chatID, "cross_languages": tc.languages}).Error; err != nil {
				t.Fatal(err)
			}
			core, logs := observer.New(zapcore.DebugLevel)
			origLogger, origSugar := common.Logger, common.Sugar
			logger := zap.New(core)
			common.Logger, common.Sugar = logger, logger.Sugar()
			t.Cleanup(func() {
				common.Logger, common.Sugar = origLogger, origSugar
			})

			resp, err := svc.SearchDatasets(ctx, &service.SearchDatasetsRequest{
				Question:   queryMarker,
				DatasetIDs: []string{"kb"},
				SearchID:   &app.ID,
				Keyword:    tc.keyword,
			})
			if err != nil {
				t.Fatalf("SearchDatasets failed: %v", err)
			}
			if resp == nil {
				t.Fatal("expected non-nil response")
			}
			select {
			case got := <-embdInputs:
				if got != tc.wantInput {
					t.Errorf("embedding input = %q, want %q", got, tc.wantInput)
				}
			default:
				t.Fatal("expected an embedding request")
			}
			markers := []string{queryMarker, translatedMarker, keywordMarker, errorEchoMarker}
			var sawStarted, sawCompleted, sawChunkCount bool
			for _, entry := range logs.All() {
				if entry.Message == "SearchDatasets started" {
					sawStarted = true
				}
				if entry.Message == "SearchDatasets completed" {
					sawCompleted = true
					for _, f := range entry.Context {
						if f.Key == "chunkCount" {
							sawChunkCount = true
						}
					}
				}
				for _, m := range markers {
					if strings.Contains(entry.Message, m) {
						t.Errorf("log message %q leaked marker %q", entry.Message, m)
					}
					for _, f := range entry.Context {
						var v string
						switch f.Type {
						case zapcore.StringType:
							v = f.String
						case zapcore.ErrorType:
							if e, ok := f.Interface.(error); ok && e != nil {
								v = e.Error()
							}
						default:
							v = fmt.Sprintf("%v", f.Interface)
						}
						if strings.Contains(v, m) {
							t.Errorf("log %q field %q=%q leaked marker %q", entry.Message, f.Key, v, m)
						}
					}
				}
			}
			if !sawStarted || !sawCompleted || !sawChunkCount {
				t.Errorf("missing expected lifecycle logs: started=%v completed=%v chunkCount=%v", sawStarted, sawCompleted, sawChunkCount)
			}
		})
	}
}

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
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/engine/infinity"
	"ragflow/internal/engine/types"
	"ragflow/internal/entity"
	"ragflow/internal/permission"
	"ragflow/internal/service"
	"ragflow/internal/service/nlp"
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
	includeMetadata := true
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
		IncludeMetadata:        &includeMetadata,
		MetadataFields:         []string{"author"},
		ReferenceMetadata:      &service.ReferenceMetadata{Fields: []string{"year"}},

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
	if converted.IncludeMetadata != req.IncludeMetadata || !reflect.DeepEqual(converted.MetadataFields, req.MetadataFields) || converted.ReferenceMetadata != req.ReferenceMetadata {
		t.Fatalf("converted request did not preserve the document metadata selection: %#v", converted)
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

func TestSearchDatasetsRequestDocumentMetadataSelection(t *testing.T) {
	tests := []struct {
		name        string
		body        string
		wantInclude bool
		wantFields  []string
	}{
		{name: "off by default", body: `{}`},
		{name: "fields without include stay off", body: `{"metadata_fields":["author"],"reference_metadata":{"fields":["year"]}}`, wantFields: []string{"author"}},
		{name: "include_metadata", body: `{"include_metadata":true}`, wantInclude: true},
		{name: "metadata_fields filter", body: `{"include_metadata":true,"metadata_fields":["author"]}`, wantInclude: true, wantFields: []string{"author"}},
		{name: "nested reference_metadata", body: `{"reference_metadata":{"include":true,"fields":["year"]}}`, wantInclude: true, wantFields: []string{"year"}},
		{name: "top-level keys override nested", body: `{"include_metadata":false,"metadata_fields":["author"],"reference_metadata":{"include":true,"fields":["year"]}}`, wantFields: []string{"author"}},
		{name: "empty field list selects every field", body: `{"include_metadata":true,"metadata_fields":[]}`, wantInclude: true},
		{name: "empty nested field list selects every field", body: `{"reference_metadata":{"include":true,"fields":[]}}`, wantInclude: true},
		{name: "search_id alone stays off", body: `{"search_id":"app"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var req service.SearchDatasetsRequest
			if err := json.Unmarshal([]byte(tt.body), &req); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			include, fields := req.DocumentMetadataSelection()
			if include != tt.wantInclude {
				t.Fatalf("include = %v, want %v", include, tt.wantInclude)
			}
			if !reflect.DeepEqual(fields, tt.wantFields) {
				t.Fatalf("fields = %#v, want %#v", fields, tt.wantFields)
			}
		})
	}
}

// TestSearchDatasetsSearchIDCannotAttachDocumentMetadata pins that a saved
// search app cannot turn the selection on. The Search page sends its search_id
// with no metadata options and has neither a setting to switch document
// metadata off nor code to show it, so a saved reference_metadata.include left
// over from a removed setting must not reach ordinary page responses.
func TestSearchDatasetsSearchIDCannotAttachDocumentMetadata(t *testing.T) {
	savedConfig := map[string]interface{}{
		"reference_metadata": map[string]interface{}{"include": true, "fields": []interface{}{"year"}},
		"top_k":              float64(1024),
	}
	var req service.SearchDatasetsRequest
	if err := json.Unmarshal([]byte(`{"search_id":"app","question":"q","dataset_ids":["kb"]}`), &req); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if include, fields := req.DocumentMetadataSelection(); include || fields != nil {
		t.Fatalf("include = %v, fields = %#v, want off and nil for a request carrying only search_id", include, fields)
	}
	// The saved config is the one SearchDatasets loads for such a request; no
	// signature it can be handed to exists, and reading it back would restore
	// the removed behaviour.
	if include, _ := common.ResolveReferenceMetadata(nil, savedConfig); !include {
		t.Fatal("fixture must carry a saved flag that would have switched the selection on")
	}
}

type enrichCall struct {
	tenantID string
	chunkIDs []string
	fields   []string
}

type fakeDocMetadataEnricher struct {
	calls []enrichCall
}

func (f *fakeDocMetadataEnricher) EnrichChunksWithDocMetadata(_ context.Context, chunks []map[string]interface{}, tenantID string, fields []string) {
	call := enrichCall{tenantID: tenantID, fields: fields}
	for _, chunk := range chunks {
		call.chunkIDs = append(call.chunkIDs, chunk["chunk_id"].(string))
	}
	f.calls = append(f.calls, call)
}

func TestAttachDocumentMetadataGroupsChunksByTenant(t *testing.T) {
	kbs := []*entity.Knowledgebase{
		{ID: "kb-a", TenantID: "tenant-1"},
		{ID: "kb-b", TenantID: "tenant-2"},
		{ID: "kb-c", TenantID: "tenant-1"},
	}
	chunks := []map[string]interface{}{
		{"chunk_id": "c1", "doc_id": "d1", "kb_id": "kb-a"},
		{"chunk_id": "c2", "doc_id": "d2", "kb_id": "kb-b"},
		{"chunk_id": "c3", "doc_id": "d3", "kb_id": "kb-c"},
		{"chunk_id": "c4", "doc_id": "d4", "kb_id": "kb-unknown"},
	}
	enricher := &fakeDocMetadataEnricher{}
	attachDocumentMetadata(context.Background(), enricher, chunks, kbs, []string{"author"})

	sort.Slice(enricher.calls, func(i, j int) bool { return enricher.calls[i].tenantID < enricher.calls[j].tenantID })
	want := []enrichCall{
		{tenantID: "tenant-1", chunkIDs: []string{"c1", "c3"}, fields: []string{"author"}},
		{tenantID: "tenant-2", chunkIDs: []string{"c2"}, fields: []string{"author"}},
	}
	if !reflect.DeepEqual(enricher.calls, want) {
		t.Fatalf("calls = %#v, want %#v", enricher.calls, want)
	}
}

// docMetadataEngine serves fixed document metadata records.
type docMetadataEngine struct {
	fakeChatDocEngine
	records []map[string]interface{}
}

func (e docMetadataEngine) SearchMetadata(context.Context, *types.SearchMetadataRequest) (*types.SearchMetadataResult, error) {
	return &types.SearchMetadataResult{MetadataRecords: e.records}, nil
}

func TestAttachDocumentMetadataFieldSelection(t *testing.T) {
	eng := docMetadataEngine{records: []map[string]interface{}{
		{"id": "doc-1", "kb_id": "kb-1", "meta_fields": map[string]interface{}{"author": "Jane Doe", "year": float64(2024)}},
	}}
	kbs := []*entity.Knowledgebase{{ID: "kb-1", TenantID: "tenant-1"}}
	tests := []struct {
		name   string
		body   string
		want   map[string]interface{}
		wantOK bool
	}{
		{name: "fields omitted attaches every field", body: `{"include_metadata":true}`, want: map[string]interface{}{"author": "Jane Doe", "year": float64(2024)}, wantOK: true},
		{name: "empty field list attaches every field", body: `{"include_metadata":true,"metadata_fields":[]}`, want: map[string]interface{}{"author": "Jane Doe", "year": float64(2024)}, wantOK: true},
		{name: "field list restricts the keys", body: `{"reference_metadata":{"include":true,"fields":["year"]}}`, want: map[string]interface{}{"year": float64(2024)}, wantOK: true},
		{name: "no requested field present attaches nothing", body: `{"include_metadata":true,"metadata_fields":["department"]}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var req service.SearchDatasetsRequest
			if err := json.Unmarshal([]byte(tt.body), &req); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			include, fields := req.DocumentMetadataSelection()
			if !include {
				t.Fatal("expected document metadata to be requested")
			}
			chunks := []map[string]interface{}{
				{"chunk_id": "chunk-1", "doc_id": "doc-1", "kb_id": "kb-1"},
				{"chunk_id": "chunk-2", "doc_id": "doc-2", "kb_id": "kb-1"},
			}
			attachDocumentMetadata(context.Background(), service.NewMetadataServiceForTest(nil, eng), chunks, kbs, fields)

			got, ok := chunks[0]["document_metadata"]
			if ok != tt.wantOK {
				t.Fatalf("document_metadata present = %v, want %v (%#v)", ok, tt.wantOK, got)
			}
			if tt.wantOK && !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("document_metadata = %#v, want %#v", got, tt.want)
			}
			if _, ok := chunks[1]["document_metadata"]; ok {
				t.Fatalf("a chunk whose document has no metadata must not get document_metadata, got %#v", chunks[1]["document_metadata"])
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
		if len(req.KbIDs) > 0 && !slices.Contains(req.KbIDs, common.FirstEngineString(row["kb_id"])) {
			continue
		}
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
	total := len(chunks)
	if req.Limit > 0 && total > req.Limit {
		chunks = chunks[:req.Limit]
	}
	return &types.SearchResult{Chunks: chunks, Total: int64(total)}, nil
}

type pageSearchEngine struct {
	infinity.Engine
	data                  compilationSearchEngine
	searches, parentReads int
	parentLimit           int
	failDataset           string
	failBatch             bool
	failRead              int
	parentErr             error
	candidateErr          error
	beforeWalk            func(*types.SearchRequest) error
}

func (e *pageSearchEngine) Walk(ctx context.Context, req *types.SearchRequest, visit func([]map[string]any) error) error {
	if e.beforeWalk != nil {
		if err := e.beforeWalk(req); err != nil {
			return err
		}
	}
	result, err := e.data.Search(ctx, req)
	if err != nil {
		return err
	}
	return visit(result.Chunks)
}

func (e *pageSearchEngine) Search(ctx context.Context, req *types.SearchRequest) (*types.SearchResult, error) {
	if req.IncludeUnavailable {
		e.parentReads++
		e.parentLimit = req.Limit
		if e.failDataset != "" && slices.Contains(req.KbIDs, e.failDataset) {
			if len(req.KbIDs) == 1 {
				return nil, e.parentErr
			}
			// Infinity suppresses one table's error when another returns hits.
			partial := *req
			partial.KbIDs = slices.DeleteFunc(slices.Clone(req.KbIDs), func(id string) bool { return id == e.failDataset })
			return e.data.Search(ctx, &partial)
		}
		if (e.failBatch && req.Limit > 1) || e.parentReads == e.failRead {
			return nil, e.parentErr
		}
	} else {
		e.searches++
		if e.candidateErr != nil {
			if req.RejectPartialResults {
				return nil, e.candidateErr
			}
			// A permissive search can return hits from just the healthy table.
			partial := *req
			partial.Limit = 1
			return e.data.Search(ctx, &partial)
		}
	}
	return e.data.Search(ctx, req)
}

func TestSearchDatasetsPaginatesPromotedParents(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	if err := nlp.InitQueryBuilder(""); err != nil {
		t.Fatal(err)
	}
	const owner = "user-1"
	insertCreateDatasetTenant(t, owner)
	ensureDatasetTestMembership(t, owner, owner, "owner")
	ctx := withDatasetTestContext(t.Context(), owner, owner)
	if err := db.Create(&entity.Knowledgebase{ID: "kb", TenantID: owner, CreatedBy: owner, UserID: owner, Permission: "me", Status: sptr(string(entity.StatusValid))}).Error; err != nil {
		t.Fatal(err)
	}
	grantDatasetTestResource(t, owner, "kb", "kb", owner, "owner")
	insertMessageDocument(t, "kb", "doc")
	e := &pageSearchEngine{}
	svc := &DatasetService{kbDAO: dao.NewKnowledgebaseDAO(), documentDAO: dao.NewDocumentDAO(), docEngine: e}
	hit := func(id, parent string, score float64) map[string]any {
		return map[string]any{"id": id, "mom_id": parent, "doc_id": "doc", "kb_id": "kb", "docnm_kwd": "source", "available_int": 1, "_score": score, "content_with_weight": "alpha"}
	}
	parent := func(id string) map[string]any {
		return map[string]any{"id": id, "doc_id": "doc", "kb_id": "kb", "docnm_kwd": "source", "available_int": 0, "content_with_weight": "parent " + id}
	}
	p, q := parent("p"), parent("q")
	entity.SetChunkImageRefs(p, []entity.ChunkImageRef{{ImageID: "kb-parent-image", TextOffset: 2}})
	a, b, c := hit("a", "p", 0.95), hit("b", "p", 0.85), hit("c", "q", 0.70)
	flat := hit("flat", "", 0.92)
	live := parent("p")
	live["available_int"], live["_score"] = 1, 0.80
	entity.SetChunkImageRefs(live, entity.StoredChunkImageRefs(p))
	wrong := parent("p")
	wrong["kb_id"] = "other"
	for _, tc := range []struct {
		name    string
		rows    []map[string]any
		want    []string
		parents int
	}{
		{"siblings", []map[string]any{a, b, c, p, q}, []string{"p@0.90", "q@0.70"}, 2},
		{"direct parent and children", []map[string]any{a, b, live, c, q}, []string{"p@0.90", "q@0.70"}, 2},
		{"direct parent alone", []map[string]any{live, c, q}, []string{"p@0.80", "q@0.70"}, 1},
		{"direct parent before child", []map[string]any{live, c, hit("child", "p", 0.6), q}, []string{"q@0.70", "p@0.60"}, 2},
		{"duplicate child", []map[string]any{a, a, hit("plain", "", 0.91), b, c, p, q}, []string{"plain@0.91", "p@0.90", "q@0.70"}, 2},
		{"different scores for one child", []map[string]any{a, b, hit("a", "p", 0.55), p}, []string{"p@0.90"}, 1},
		{"rerank after averaging", []map[string]any{a, flat, b, c, hit("low", "p", 0.1), p, q}, []string{"flat@0.92", "p@0.90", "q@0.70"}, 2},
		{"missing", []map[string]any{a, b, c, q}, []string{"a@0.95", "b@0.85", "q@0.70"}, 2},
		{"out of scope", []map[string]any{a, b, c, wrong, q}, []string{"a@0.95", "b@0.85", "q@0.70"}, 2},
		{"plain", []map[string]any{flat, hit("other", "", 0.8)}, []string{"flat@0.92", "other@0.80"}, 0},
		{"equal averages", []map[string]any{hit("a", "p", 1), hit("c", "q", 0.75), hit("b", "p", 0.5), q, p}, []string{"p@0.75", "q@0.75"}, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e.data.rows = tc.rows
			check := func(page, size int, want []string) {
				t.Helper()
				e.searches, e.parentReads, e.parentLimit = 0, 0, 0
				r, err := svc.SearchDatasets(ctx, &service.SearchDatasetsRequest{Question: "alpha", DatasetIDs: []string{"kb"}, Page: &page, PageSize: &size, SimilarityThreshold: new(0.5)})
				if err != nil {
					t.Fatal(err)
				}
				var got []string
				for _, ck := range r.Chunks {
					got = append(got, fmt.Sprintf("%s@%.2f", ck["id"], ck["similarity"]))
					if ck["id"] == "p" {
						refs := entity.DecodeChunkImageRefs(ck)
						if len(refs) != 1 || refs[0].ImageID != "kb-parent-image" || refs[0].TextOffset != 2 {
							t.Fatalf("promoted parent lost its stored image references: %v", refs)
						}
					}
				}
				if !slices.Equal(got, want) || r.Total != int64(len(tc.want)) || len(r.DocAggs) != 1 || r.DocAggs[0]["count"] != len(tc.want) {
					t.Errorf("page=%d size=%d got %v total=%d doc_aggs=%v, want %v total=%d", page, size, got, r.Total, r.DocAggs, want, len(tc.want))
				}
				if e.searches != 1 || e.parentReads > 1 || e.parentLimit != tc.parents {
					t.Errorf("searches=%d parent reads=%d parent limit=%d, want 1 search and at most one read for %d parents", e.searches, e.parentReads, e.parentLimit, tc.parents)
				}
			}
			check(1, 5, tc.want)
			for i := range tc.want {
				check(i+1, 1, tc.want[i:i+1])
			}
			check(len(tc.want)+1, 1, nil)
		})
	}

	t.Run("image evidence ranks with its owner before pagination", func(t *testing.T) {
		description := func(score float64) map[string]any {
			row := hit("image", "p", score)
			row["extra"] = map[string]any{"source_image_id": "kb-parent-image"}
			row["content_with_weight"] = "chart"
			return row
		}
		hidden := parent("p")
		hidden["chunk_order_int"] = common.ParentChunkOrderBase
		entity.SetChunkImageRefs(hidden, entity.StoredChunkImageRefs(p))
		for _, lookup := range []struct{ name, filter string }{{"owner", "id"}, {"enabled child", "mom_id"}} {
			t.Run(lookup.name+" lookup failure", func(t *testing.T) {
				e.data.rows = []map[string]any{hidden, description(0.95), flat}
				failure := errors.New("private index error")
				defer func() { e.beforeWalk = nil }()
				for _, strict := range []bool{true, false} {
					failed := false
					e.beforeWalk = func(req *types.SearchRequest) error {
						if req.RejectPartialResults != strict {
							t.Errorf("promote=%v, filter=%v, RejectPartialResults=%v", strict, req.Filter, req.RejectPartialResults)
						}
						if req.Filter[lookup.filter] != nil {
							failed = true
							return failure
						}
						return nil
					}
					if strict {
						r, err := svc.SearchDatasets(ctx, &service.SearchDatasetsRequest{Question: "alpha", DatasetIDs: []string{"kb"}})
						if r != nil || !errors.Is(err, failure) || !strings.Contains(err.Error(), "restart the search from page one") || strings.Contains(err.Error(), failure.Error()) {
							t.Errorf("partial page or unmasked error: response=%+v err=%v", r, err)
						}
					} else {
						r, err := nlp.NewRetrievalService(e, svc.documentDAO).Retrieval(ctx, &nlp.RetrievalRequest{
							Question: "alpha", TenantIDs: []string{owner}, KbIDs: []string{"kb"}, Page: 1, PageSize: 2,
						})
						if err != nil || len(r.Chunks) != 1 || r.Chunks[0]["chunk_id"] != "flat" {
							t.Errorf("ordinary search should keep only the text hit: response=%+v err=%v", r, err)
						}
					}
					if !failed {
						t.Errorf("promote=%v: lookup was not exercised", strict)
					}
				}
			})
		}
		t.Run("confirmed ineligible descriptions leave text results intact", func(t *testing.T) {
			for _, rows := range [][]map[string]any{{description(0.95)}, {description(0.95), p}, {description(0.95), hidden}} {
				e.data.rows = append(rows, flat)
				r, err := svc.SearchDatasets(ctx, &service.SearchDatasetsRequest{Question: "alpha", DatasetIDs: []string{"kb"}})
				if err != nil || r.Total != 1 || len(r.Chunks) != 1 || r.Chunks[0]["id"] != "flat" {
					t.Fatalf("rows=%v: response=%+v err=%v", rows, r, err)
				}
			}
		})
		t.Run("edited owner between search and parent read", func(t *testing.T) {
			e.data.rows = []map[string]any{live, description(0.95)}
			edited := hit("p", "", 0.80)
			edited["content_with_weight"] = "new introduction\nparent p"
			entity.SetChunkImageRefs(edited, []entity.ChunkImageRef{{ImageID: "kb-parent-image", TextOffset: 19}})
			e.beforeWalk = func(*types.SearchRequest) error {
				e.data.rows = []map[string]any{edited, description(0.95)}
				return nil
			}
			defer func() { e.beforeWalk = nil }()
			req := &service.SearchDatasetsRequest{Question: "alpha", DatasetIDs: []string{"kb"}}
			r, err := svc.SearchDatasets(ctx, req)
			if r != nil || err == nil || !strings.Contains(err.Error(), "restart the search from page one") {
				t.Errorf("expected restart instead of mixed image offsets: response=%+v err=%v", r, err)
			}
			r, err = svc.SearchDatasets(ctx, req)
			if err != nil || r.Total != 1 || len(r.Chunks) != 1 || r.Chunks[0]["content"] != "new introduction\nparent p" {
				t.Fatalf("fresh search: response=%+v err=%v", r, err)
			}
			refs := entity.DecodeChunkImageRefs(r.Chunks[0])
			if len(refs) != 1 || refs[0].TextOffset != 19 || refs[0].MatchRank != 1 {
				t.Fatalf("fresh image evidence: %v", refs)
			}
		})
		for _, tc := range []struct {
			rows []map[string]any
			want string
		}{
			{[]map[string]any{live, description(0.60)}, "p@0.80"},
			{[]map[string]any{description(0.95), live}, "p@0.95"},
			{[]map[string]any{hidden, description(0.60), hit("text", "p", 0.90)}, "p@0.75"},
		} {
			e.data.rows = append(tc.rows, hit("plain", "", 0.72))
			for i, want := range []string{tc.want, "plain@0.72"} {
				r, err := svc.SearchDatasets(ctx, &service.SearchDatasetsRequest{
					Question: "alpha", DatasetIDs: []string{"kb"}, Page: new(i + 1), PageSize: new(1),
				})
				if err != nil {
					t.Fatal(err)
				}
				if r.Total != 2 || len(r.Chunks) != 1 || len(r.DocAggs) != 1 || r.DocAggs[0]["count"] != 2 {
					t.Fatalf("page %d: unexpected image grouping: %+v", i+1, r)
				}
				chunk := r.Chunks[0]
				if got := fmt.Sprintf("%s@%.2f", chunk["id"], chunk["similarity"]); got != want {
					t.Fatalf("page %d: got %s, want %s", i+1, got, want)
				}
				if i == 0 {
					refs := entity.DecodeChunkImageRefs(chunk)
					if len(refs) != 1 || refs[0].MatchRank != 1 || !reflect.DeepEqual(chunk["matched_image_descriptions"], []string{"chart"}) {
						t.Fatalf("missing image evidence: %v", chunk)
					}
				}
			}
		}
	})

	t.Run("partial candidate search cannot create a parent page", func(t *testing.T) {
		e.data.rows = []map[string]any{a, b, c, p, q}
		e.searches, e.parentReads = 0, 0
		e.candidateErr = errors.New("candidate table query failed")
		defer func() { e.candidateErr = nil }()
		r, err := svc.SearchDatasets(ctx, &service.SearchDatasetsRequest{
			Question: "alpha", DatasetIDs: []string{"kb"}, PageSize: new(2),
		})
		if r != nil || !errors.Is(err, e.candidateErr) || strings.Contains(err.Error(), e.candidateErr.Error()) || e.searches != 1 || e.parentReads != 0 {
			t.Fatalf("response=%v err=%v searches=%d parent reads=%d; want failed candidate search before any parent read",
				r, err, e.searches, e.parentReads)
		}
	})

	t.Run("batch failure recovers each family", func(t *testing.T) {
		e.data.rows = []map[string]any{a, b, c, p, q}
		e.parentReads, e.failBatch, e.parentErr = 0, true, errors.New("batch failed")
		defer func() { e.failBatch = false }()
		r, err := svc.SearchDatasets(ctx, &service.SearchDatasetsRequest{
			Question: "alpha", DatasetIDs: []string{"kb"}, PageSize: new(2),
		})
		if err != nil {
			t.Fatal(err)
		}
		if e.parentReads != 3 || r.Total != 2 || len(r.Chunks) != 2 || r.Chunks[0]["id"] != "p" || r.Chunks[1]["id"] != "q" {
			t.Fatalf("reads=%d total=%d chunks=%v, want one batch and two single reads returning p and q", e.parentReads, r.Total, r.Chunks)
		}
	})

	t.Run("batch recovery stops on failure", func(t *testing.T) {
		e.data.rows = []map[string]any{a, b, c, p, q}
		for _, tc := range []struct {
			err   error
			reads int
		}{
			{context.Canceled, 1},
			{fmt.Errorf("backend checkout expired: %w", context.DeadlineExceeded), 1},
			{errors.New("engine unavailable"), 2},
		} {
			e.parentReads, e.failBatch, e.failRead, e.parentErr = 0, true, 2, tc.err
			r, err := svc.SearchDatasets(ctx, &service.SearchDatasetsRequest{Question: "alpha", DatasetIDs: []string{"kb"}})
			e.failBatch, e.failRead = false, 0
			if r != nil || !errors.Is(err, tc.err) || e.parentReads != tc.reads {
				t.Fatalf("response=%v err=%v reads=%d, want %v after %d reads", r, err, e.parentReads, tc.err, tc.reads)
			}
		}
	})

	t.Run("failed parent read cannot shift page two", func(t *testing.T) {
		e.data.rows = []map[string]any{a, b, hit("later", "", 0.7), p}
		req := service.SearchDatasetsRequest{Question: "alpha", DatasetIDs: []string{"kb"}, PageSize: new(1)}
		first, err := svc.SearchDatasets(ctx, &req)
		if err != nil || first.Total != 2 || len(first.Chunks) != 1 || first.Chunks[0]["id"] != "p" {
			t.Fatalf("first page=%v err=%v", first, err)
		}
		req.Page = new(2)
		e.parentReads, e.failRead, e.parentErr = 0, 1, errors.New("parent storage detail")
		defer func() { e.failRead = 0 }()
		r, err := svc.SearchDatasets(ctx, &req)
		if r != nil || !errors.Is(err, e.parentErr) || !strings.Contains(err.Error(), "restart") || e.parentReads != 1 {
			t.Fatalf("failed page=%v err=%v reads=%d", r, err, e.parentReads)
		}
		if strings.Contains(err.Error(), e.parentErr.Error()) {
			t.Fatal("parent storage details included in the client message")
		}
		r, err = svc.SearchDatasets(ctx, &req)
		if err != nil || r.Total != 2 || len(r.Chunks) != 1 || r.Chunks[0]["id"] != "later" {
			t.Fatalf("recovered page=%v err=%v", r, err)
		}
	})

	t.Run("duplicate recovery propagates failure", func(t *testing.T) {
		e.data.rows = []map[string]any{a, b, c, p, p, q}
		e.parentReads, e.failRead, e.parentErr = 0, 2, errors.New("displaced parent read failed")
		defer func() { e.failRead = 0 }()
		r, err := svc.SearchDatasets(ctx, &service.SearchDatasetsRequest{Question: "alpha", DatasetIDs: []string{"kb"}})
		if r != nil || !errors.Is(err, e.parentErr) || e.parentReads != 2 {
			t.Fatalf("partial result=%v err=%v reads=%d", r, err, e.parentReads)
		}
	})

	t.Run("evidence order survives parent averaging", func(t *testing.T) {
		plain := hit("semantic", "", 0.95)
		plain["content_with_weight"] = "unrelated"
		e.data.rows = []map[string]any{plain, hit("exact", "p", 0.7), hit("sibling", "p", 0.5), p}
		for i, want := range []string{"p@0.60", "semantic@0.95"} {
			r, err := svc.SearchDatasets(ctx, &service.SearchDatasetsRequest{
				Question: "alpha", DatasetIDs: []string{"kb"}, BoostEvidence: true,
				Page: new(i + 1), PageSize: new(1),
			})
			if err != nil {
				t.Fatal(err)
			}
			if r.Total != 2 || len(r.Chunks) != 1 || fmt.Sprintf("%s@%.2f", r.Chunks[0]["id"], r.Chunks[0]["similarity"]) != want {
				t.Fatalf("page %d: got %v total=%d, want %s and total=2", i+1, r.Chunks, r.Total, want)
			}
		}
	})

	t.Run("Infinity parent reads across datasets", func(t *testing.T) {
		if err := db.Create(&entity.Knowledgebase{ID: "kb2", TenantID: owner, CreatedBy: owner, UserID: owner, Permission: "me", Status: sptr(string(entity.StatusValid))}).Error; err != nil {
			t.Fatal(err)
		}
		grantDatasetTestResource(t, owner, "kb", "kb2", owner, "owner")
		insertMessageDocument(t, "kb2", "doc2")
		inSecondDataset := func(row map[string]any) map[string]any {
			row["kb_id"], row["doc_id"] = "kb2", "doc2"
			return row
		}
		// The unrelated p in kb2 sorts ahead of q and fits both flat ID lists.
		e.data.rows = []map[string]any{a, b, inSecondDataset(hit("x", "q", 0.8)), inSecondDataset(hit("y", "q", 0.6)),
			p, inSecondDataset(parent("p")), inSecondDataset(parent("q"))}
		req := service.SearchDatasetsRequest{Question: "alpha", DatasetIDs: []string{"kb", "kb2"}, Page: new(2), PageSize: new(1)}
		e.failDataset, e.parentErr = "kb2", errors.New("second table failed")
		r, err := svc.SearchDatasets(ctx, &req)
		e.failDataset = ""
		if r != nil || !errors.Is(err, e.parentErr) || !strings.Contains(err.Error(), "restart") {
			t.Fatalf("partial page=%v err=%v, want the table error and a restart", r, err)
		}

		e.parentReads = 0
		r, err = svc.SearchDatasets(ctx, &req)
		if err != nil {
			t.Fatal(err)
		}
		if len(r.Chunks) != 1 || r.Chunks[0]["id"] != "q" || r.Chunks[0]["dataset_id"] != "kb2" || r.Total != 2 || len(r.DocAggs) != 2 || r.DocAggs[0]["count"] != 1 || r.DocAggs[1]["count"] != 1 {
			t.Fatalf("page 2=%v total=%d doc_aggs=%v, want q and one match per document", r.Chunks, r.Total, r.DocAggs)
		}
		if e.parentReads != 2 || e.parentLimit != 1 {
			t.Fatalf("parent reads=%d limit=%d, want one read per dataset limited to one", e.parentReads, e.parentLimit)
		}

		e.data.rows = append(e.data.rows, flat)
		r, err = svc.SearchDatasets(ctx, &service.SearchDatasetsRequest{
			Question: "alpha", DatasetIDs: []string{"kb", "kb2"}, DiversifyDatasets: true, PageSize: new(2),
		})
		if err != nil {
			t.Fatal(err)
		}
		if r.Total != 3 || len(r.Chunks) != 2 || r.Chunks[0]["id"] != "p" || r.Chunks[1]["id"] != "q" {
			t.Fatalf("diversified page=%v total=%d, want p and q before flat", r.Chunks, r.Total)
		}
		t.Run("direct parent keeps the first dataset position", func(t *testing.T) {
			e.data.rows = []map[string]any{live, inSecondDataset(hit("x", "q", 0.75)), hit("child", "p", 0.6), inSecondDataset(parent("q"))}
			r, err := svc.SearchDatasets(ctx, &service.SearchDatasetsRequest{Question: "alpha", DatasetIDs: req.DatasetIDs, DiversifyDatasets: true})
			if err != nil {
				t.Fatal(err)
			}
			if r.Total != 2 || len(r.Chunks) != 2 || r.Chunks[0]["id"] != "p" || r.Chunks[1]["id"] != "q" || fmt.Sprint(r.Chunks[0]["similarity"]) != "0.6" {
				t.Fatalf("expected p@0.60 before q, got %+v", r)
			}
		})
		t.Run("same child ID in separate tables", func(t *testing.T) {
			e.data.rows = []map[string]any{a, a, b, inSecondDataset(hit("a", "q", 0.80)), p, inSecondDataset(parent("q"))}
			r, err := svc.SearchDatasets(ctx, &service.SearchDatasetsRequest{Question: "alpha", DatasetIDs: req.DatasetIDs})
			if err != nil {
				t.Fatal(err)
			}
			if r.Total != 2 || len(r.DocAggs) != 2 || len(r.Chunks) != 2 || r.Chunks[0]["id"] != "p" || r.Chunks[1]["id"] != "q" ||
				fmt.Sprintf("%.2f %.2f", r.Chunks[0]["similarity"], r.Chunks[1]["similarity"]) != "0.90 0.80" {
				t.Fatalf("expected p@0.90 and q@0.80, got %+v", r)
			}
			// With no stored parents, citations must still expose the original IDs.
			e.data.rows = []map[string]any{a, inSecondDataset(hit("a", "q", 0.80))}
			r, err = svc.SearchDatasets(ctx, &service.SearchDatasetsRequest{Question: "alpha", DatasetIDs: req.DatasetIDs})
			if err != nil {
				t.Fatal(err)
			}
			if r.Total != 2 || len(r.Chunks) != 2 || r.Chunks[0]["id"] != "a" || r.Chunks[1]["id"] != "a" ||
				r.Chunks[0]["dataset_id"] != "kb" || r.Chunks[1]["dataset_id"] != "kb2" {
				t.Fatalf("expected a in both datasets, got %+v", r)
			}
		})
	})

	t.Run("duplicate rows cannot hide another parent", func(t *testing.T) {
		e.data.rows = []map[string]any{a, b, c, hit("d", "q", 0.6), p, p, q}
		e.parentReads = 0
		r, err := svc.SearchDatasets(ctx, &service.SearchDatasetsRequest{Question: "alpha", DatasetIDs: []string{"kb"}, Page: new(2), PageSize: new(1)})
		if err != nil {
			t.Fatal(err)
		}
		if r.Total != 2 || len(r.Chunks) != 1 || r.Chunks[0]["id"] != "q" || len(r.DocAggs) != 1 || r.DocAggs[0]["count"] != 2 {
			t.Fatalf("page 2=%v total=%d doc_aggs=%v, want q and two matches", r.Chunks, r.Total, r.DocAggs)
		}
		if e.parentReads != 2 || e.parentLimit != 1 {
			t.Fatalf("reads=%d last limit=%d, want one extra read for q", e.parentReads, e.parentLimit)
		}
	})

	t.Run("bounded parent batches", func(t *testing.T) {
		e.data.rows = nil
		e.parentReads = 0
		for i := range 129 {
			id := fmt.Sprintf("p%d", i)
			e.data.rows = append(e.data.rows, hit("child-"+id, id, 0.8), parent(id))
		}
		r, err := svc.SearchDatasets(ctx, &service.SearchDatasetsRequest{Question: "alpha", DatasetIDs: []string{"kb"}, Page: new(129), PageSize: new(1), RerankCandidatesCount: new(129)})
		if err != nil {
			t.Fatal(err)
		}
		if r.Total != 129 || len(r.Chunks) != 1 || r.Chunks[0]["id"] != "p128" || e.parentReads != 2 || e.parentLimit != 1 {
			t.Fatalf("last page=%v total=%d reads=%d last limit=%d, want p128 after batches of 128 and 1", r.Chunks, r.Total, e.parentReads, e.parentLimit)
		}
	})
}

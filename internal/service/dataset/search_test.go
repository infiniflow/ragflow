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

func TestSearchDatasetsDebugEmptyScope(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	ctx := withDatasetTestContext(t.Context(), "owner", "owner")
	ids := seedSearchBatchKBs(t, db, "owner", 1)
	svc := NewDatasetService()
	search := func(extra string) string {
		t.Helper()
		req := service.SearchDatasetsRequest{DatasetIDs: ids}
		if err := json.Unmarshal([]byte(`{"question":"hello","include_knowledge_compilation":false`+extra+`}`), &req); err != nil {
			t.Fatal(err)
		}
		resp, err := svc.SearchDatasets(ctx, &req)
		if err != nil {
			t.Fatal(err)
		}
		data, err := json.Marshal(resp)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	plain := search("")
	if plain != `{"chunks":[],"doc_aggs":[],"labels":{},"total":0}` || search(`,"debug":false`) != plain {
		t.Fatalf("unexpected default response %s", plain)
	}
	debug := search(`,"debug":true`)
	if !strings.Contains(debug, `"debug":{"funnel":{"candidates":0,"after_threshold":0,"returned":0},"similarity_threshold":0.2,"vector_similarity_weight":0.3,"dropped_total":0,"dropped":[]}`) {
		t.Fatalf("missing empty retrieval diagnostics in %s", debug)
	}
}

func TestSearchDatasetsDebugAfterParentPromotion(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	if err := nlp.InitQueryBuilder(""); err != nil {
		t.Fatal(err)
	}
	ctx := withDatasetTestContext(t.Context(), "user-1", "user-1")
	ensureDatasetTestMembership(t, "user-1", "user-1", "owner")
	kb := &entity.Knowledgebase{ID: "kb", TenantID: "user-1", CreatedBy: "user-1", Permission: "me", Status: sptr(string(entity.StatusValid))}
	if err := db.Create(kb).Error; err != nil {
		t.Fatal(err)
	}
	insertMessageDocument(t, kb.ID, "doc")
	svc := NewDatasetService()
	svc.docEngine = &compilationSearchEngine{rows: []map[string]interface{}{
		{"id": "child-1", "doc_id": "doc", "kb_id": "kb", "mom_id": "parent", "available_int": 1, "_score": 0.9},
		{"id": "child-2", "doc_id": "doc", "kb_id": "kb", "mom_id": "parent", "available_int": 1, "_score": 0.7},
		{"id": "weak", "doc_id": "doc", "kb_id": "kb", "available_int": 1, "_score": 0.1},
		{"id": "parent", "doc_id": "doc", "kb_id": "kb", "available_int": 0, "content_with_weight": "parent text"},
	}}
	req := service.SearchDatasetsRequest{Question: "hello", DatasetIDs: []string{kb.ID}}
	plain, err := svc.SearchDatasets(ctx, &req)
	if err != nil {
		t.Fatal(err)
	}
	req.Debug = true
	got, err := svc.SearchDatasets(ctx, &req)
	if err != nil {
		t.Fatal(err)
	}
	d := got.Debug
	if len(got.Chunks) != 1 || got.Chunks[0]["id"] != "parent" || got.Total != plain.Total ||
		d == nil || d.Funnel.Candidates != 3 || d.Funnel.AfterThreshold != 2 || d.Funnel.Returned != 1 ||
		len(d.Dropped) != 1 || d.Dropped[0].ChunkID != "weak" {
		t.Fatalf("chunks=%v total=%d debug=%+v", got.Chunks, got.Total, d)
	}
}

func TestSearchDatasetsDebugCompilationScope(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	if err := nlp.InitQueryBuilder(""); err != nil {
		t.Fatal(err)
	}
	ctx := withDatasetTestContext(t.Context(), "user-1", "user-1")
	ensureDatasetTestMembership(t, "user-1", "user-1", "owner")
	kb := &entity.Knowledgebase{ID: "kb", TenantID: "user-1", CreatedBy: "user-1", Permission: "me", Status: sptr(string(entity.StatusValid))}
	if err := db.Create(kb).Error; err != nil {
		t.Fatal(err)
	}
	insertMessageDocument(t, kb.ID, "selected")
	insertMessageDocument(t, kb.ID, "other")
	artifact := func(id string, score float64, sources ...string) map[string]any {
		return map[string]any{
			"id": id, "doc_id": kb.ID, "kb_id": kb.ID, "available_int": 1,
			"compile_kwd": "graph", "scope_kwd": "dataset", "source_doc_ids": sources, "_score": score,
		}
	}
	svc := NewDatasetService()
	svc.docEngine = &compilationSearchEngine{rows: []map[string]any{
		artifact("pass", 0.9, "selected"), artifact("other-pass", 0.8, "other"),
		artifact("other-drop", 0.19, "other"), artifact("no-source", 0.15),
		artifact("drop", 0.1, "other", "selected"),
	}}
	for _, tc := range []struct {
		name                         string
		docs, otherOwner             []string
		candidates, passing, dropped int
	}{
		{"unfiltered", nil, nil, 4, 2, 2},
		{"selected", []string{"selected"}, nil, 2, 1, 1},
		{"empty selection", []string{"missing"}, nil, 0, 0, 0},
		{"metadata miss", nil, nil, 0, 0, 0},
		{"partial readable scope", nil, []string{"other"}, 2, 1, 1},
		{"no readable sources", nil, []string{"selected", "other"}, 0, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if len(tc.otherOwner) > 0 {
				setOwner := func(owner string) {
					t.Helper()
					if err := db.Model(&entity.Document{}).Where("id IN ?", tc.otherOwner).Update("user_id", owner).Error; err != nil {
						t.Fatal(err)
					}
				}
				setOwner("user-2")
				t.Cleanup(func() { setOwner("") })
			}
			req := service.SearchDatasetsRequest{Question: "alpha", DatasetIDs: []string{kb.ID}, DocumentIDs: tc.docs}
			if tc.name == "metadata miss" {
				req.MetadataCondition = map[string]any{"conditions": []any{
					map[string]any{"name": "author", "comparison_operator": "=", "value": "absent"},
				}}
			}
			plain, err := svc.SearchDatasets(ctx, &req)
			if err != nil {
				t.Fatal(err)
			}
			req.Debug = true
			got, err := svc.SearchDatasets(ctx, &req)
			if err != nil {
				t.Fatal(err)
			}
			d := got.Debug
			got.Debug = nil
			if !reflect.DeepEqual(got, plain) {
				t.Fatalf("diagnostics changed results: got %+v, want %+v", got, plain)
			}
			if d == nil || d.Funnel.Candidates != tc.candidates || d.Funnel.AfterThreshold != tc.passing ||
				d.Funnel.Returned != tc.passing || d.DroppedTotal != tc.dropped || len(d.Dropped) != tc.dropped ||
				(tc.dropped == 1 && d.Dropped[0].ChunkID != "drop") {
				t.Fatalf("unexpected scoped diagnostics: %+v", d)
			}
		})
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
	infinity.Engine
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

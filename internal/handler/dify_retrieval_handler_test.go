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

package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/engine"
	"ragflow/internal/engine/types"
	"ragflow/internal/entity"
	modelModule "ragflow/internal/entity/models"
	"ragflow/internal/permission"
	"ragflow/internal/permission/testsupport"
	"ragflow/internal/service"
	"ragflow/internal/service/nlp"
	"ragflow/internal/testutil"

	"github.com/gin-gonic/gin"
)

// --- Mock implementations ---

type mockKBService struct {
	KBServiceIface
	getKnowledgebaseByIDFn func(ctx context.Context, kbID string) (*entity.Knowledgebase, error)
	checkAccessFn          func(ctx context.Context, datasetID string, operation permission.Operation) error
}

func (m *mockKBService) GetKnowledgebaseByID(ctx context.Context, kbID string) (*entity.Knowledgebase, error) {
	if m.getKnowledgebaseByIDFn != nil {
		return m.getKnowledgebaseByIDFn(ctx, kbID)
	}
	return &entity.Knowledgebase{
		ID: kbID, TenantID: "tenant1", EmbdID: "text-embedding",
	}, nil
}

func (m *mockKBService) CheckResource(ctx context.Context, resource permission.ResourceRef, operation permission.Operation) error {
	if m.checkAccessFn != nil {
		return m.checkAccessFn(ctx, resource.ID, operation)
	}
	return nil
}

type mockModelFactory struct{}

func (mockModelFactory) NewEmbeddingModel(context.Context, string) (*modelModule.EmbeddingModel, error) {
	name := "test-model"
	return modelModule.NewEmbeddingModel(&modelModule.DummyModel{}, &name, &modelModule.APIConfig{}, 0), nil
}

type mockMetadataService struct {
	MetadataServiceIface
	getFlattedMetaFn    func(ctx context.Context, kbIDs []string) (common.MetaData, error)
	searchMetadataByKBs func(ctx context.Context, kbIDs []string, size int) (*service.SearchMetadataResponse, error)
	labelQuestionFn     func(ctx context.Context, question string, kbs []*entity.Knowledgebase) map[string]float64
}

func (m *mockMetadataService) GetFlattedMetaByKBs(ctx context.Context, kbIDs []string) (common.MetaData, error) {
	if m.getFlattedMetaFn != nil {
		return m.getFlattedMetaFn(ctx, kbIDs)
	}
	return common.MetaData{}, nil
}

func (m *mockMetadataService) SearchMetadataByKBs(ctx context.Context, kbIDs []string, size int) (*service.SearchMetadataResponse, error) {
	if m.searchMetadataByKBs != nil {
		return m.searchMetadataByKBs(ctx, kbIDs, size)
	}
	return &service.SearchMetadataResponse{
		MetadataRecords: []map[string]interface{}{
			{"id": "doc1", "meta_fields": map[string]interface{}{"author": "Zhang San"}},
		},
	}, nil
}

func (m *mockMetadataService) LabelQuestion(ctx context.Context, question string, kbs []*entity.Knowledgebase) map[string]float64 {
	if m.labelQuestionFn != nil {
		return m.labelQuestionFn(ctx, question, kbs)
	}
	return nil
}

type mockRetrievalService struct {
	RetrievalServiceIface
	retrievalFn func(ctx context.Context, req *nlp.RetrievalRequest) (*nlp.RetrievalResult, error)
}

func (m *mockRetrievalService) Retrieval(ctx context.Context, req *nlp.RetrievalRequest) (*nlp.RetrievalResult, error) {
	if m.retrievalFn != nil {
		return m.retrievalFn(ctx, req)
	}
	return &nlp.RetrievalResult{
		Chunks: []map[string]interface{}{
			{"doc_id": "doc1", "docnm_kwd": "Test Doc", "content_with_weight": "test content", "similarity": 0.85},
		},
	}, nil
}

type mockDocDAO struct {
	DocumentDAOIface
	getByIDsFn func(ctx context.Context, db *gorm.DB, ids []string) ([]*entity.Document, error)
}

func (m *mockDocDAO) GetByIDs(ctx context.Context, db *gorm.DB, ids []string) ([]*entity.Document, error) {
	if m.getByIDsFn != nil {
		return m.getByIDsFn(ctx, db, ids)
	}
	return []*entity.Document{
		{ID: "doc1", Name: strPtr("Test Doc")},
	}, nil
}

// mockDocEngine stubs the DocEngine interface (embed = panic on unimplemented).
type mockDocEngine struct {
	engine.DocEngine
}

func (m *mockDocEngine) Close() error                   { return nil }
func (m *mockDocEngine) Ping(ctx context.Context) error { return nil }
func (m *mockDocEngine) GetType() string                { return "mock" }
func (m *mockDocEngine) Search(ctx context.Context, req *types.SearchRequest) (*types.SearchResult, error) {
	return &types.SearchResult{}, nil
}
func (m *mockDocEngine) GetChunk(ctx context.Context, _, _ string, _ []string) (interface{}, error) {
	return map[string]interface{}{}, nil
}

// --- Helper ---

func setupDifyTest(t *testing.T, userID string) (*DifyRetrievalHandler, *gin.Engine) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+url.QueryEscape(t.Name())+"?mode=memory&cache=shared"), &gorm.Config{Logger: testutil.NewDBLogger()})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("get Dify test database connection: %v", err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.AutoMigrate(&entity.Knowledgebase{}, &entity.Document{}, &entity.UserTenant{}); err != nil {
		t.Fatalf("migrate Dify test tables: %v", err)
	}
	previousDB := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = previousDB })

	status := string(entity.StatusValid)
	kb := entity.Knowledgebase{
		ID: "kb1", UserID: userID, TenantID: "tenant1", Name: "test", CreatedBy: userID,
		Permission: string(entity.TenantPermissionMe), Status: &status,
	}
	if err := db.Create(&kb).Error; err != nil {
		t.Fatalf("create Dify test dataset: %v", err)
	}
	if err := db.Create(&entity.UserTenant{
		ID: "tenant1-" + userID, UserID: userID, TenantID: "tenant1",
		Role: string(permission.RoleOwner), Status: &status,
	}).Error; err != nil {
		t.Fatalf("create Dify test membership: %v", err)
	}
	if err := testsupport.PrepareEnterprisePermissionFixture(db, "tenant1", userID); err != nil {
		t.Fatalf("prepare Dify permission fixture: %v", err)
	}

	kbSvc := &mockKBService{}
	h := &DifyRetrievalHandler{
		kbSvc:             kbSvc,
		permissionChecker: kbSvc,
		modelFactory:      mockModelFactory{},
		metadataSvc:       &mockMetadataService{},
		retrievalSvc:      &mockRetrievalService{},
		docDAO:            &mockDocDAO{},
		docEngine:         &mockDocEngine{},
	}

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("user", &entity.User{ID: userID})
		c.Request = c.Request.WithContext(permission.WithIdentity(c.Request.Context(), userID, "tenant1"))
	})
	r.POST("/api/v1/dify/retrieval", h.Retrieval)
	r.GET("/api/v1/dify/retrieval", h.Retrieval)
	r.GET("/api/v1/dify/retrieval/health", h.HealthCheck)
	return h, r
}

func setupDifyTestNoAuth() (*DifyRetrievalHandler, *gin.Engine) {
	h := &DifyRetrievalHandler{
		kbSvc:        &mockKBService{},
		modelFactory: mockModelFactory{},
		metadataSvc:  &mockMetadataService{},
		retrievalSvc: &mockRetrievalService{},
		docDAO:       &mockDocDAO{},
		docEngine:    &mockDocEngine{},
	}
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.POST("/api/v1/dify/retrieval", h.Retrieval)
	return h, r
}

// --- Tests ---

func TestDifyRetrieval_HealthCheck(t *testing.T) {
	_, r := setupDifyTest(t, "user1")
	w := httptest.NewRecorder()
	req, _ := http.NewRequest("GET", "/api/v1/dify/retrieval/health", nil)
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Errorf("expected 200, got %d", w.Code)
	}
	var resp map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp["code"] != float64(common.CodeSuccess) {
		t.Fatalf("expected success, got %v", resp)
	}
	if data, exists := resp["data"]; exists {
		t.Fatalf("data must be omitted, got %v", data)
	}
}

func TestDifyRetrieval_Basic(t *testing.T) {
	_, r := setupDifyTest(t, "user1")
	body := `{"knowledge_id": "kb1", "query": "test question"}`
	w := httptest.NewRecorder()
	req, _ := http.NewRequest("POST", "/api/v1/dify/retrieval", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Errorf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var resp map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	records, ok := resp["records"].([]interface{})
	if !ok || len(records) == 0 {
		t.Errorf("expected non-empty records, got %v", resp["records"])
	}
}

func TestDifyRetrieval_IncludesCustomDocumentMetadata(t *testing.T) {
	h, r := setupDifyTest(t, "user1")
	h.metadataSvc = &mockMetadataService{
		searchMetadataByKBs: func(ctx context.Context, kbIDs []string, size int) (*service.SearchMetadataResponse, error) {
			return &service.SearchMetadataResponse{
				MetadataRecords: []map[string]interface{}{
					{"id": "doc1", "meta_fields": map[string]interface{}{"author": "Zhang San"}},
				},
			}, nil
		},
	}
	body := `{"knowledge_id": "kb1", "query": "test question"}`
	w := httptest.NewRecorder()
	req, _ := http.NewRequest("POST", "/api/v1/dify/retrieval", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	meta := firstRecordMetadata(t, w.Body.Bytes())

	if got := meta["author"]; got != "Zhang San" {
		t.Errorf("custom metadata field author = %v, want %q", got, "Zhang San")
	}
	if got := meta["doc_id"]; got != "doc1" {
		t.Errorf("doc_id = %v, want %q", got, "doc1")
	}
	if got := meta["document_id"]; got != "doc1" {
		t.Errorf("document_id = %v, want %q", got, "doc1")
	}
}

// A custom metadata key named doc_id or document_id must not replace the
// identifiers the handler sets.
func TestDifyRetrieval_DocumentIDsOverrideCustomMetadata(t *testing.T) {
	h, r := setupDifyTest(t, "user1")
	h.metadataSvc = &mockMetadataService{
		searchMetadataByKBs: func(ctx context.Context, kbIDs []string, size int) (*service.SearchMetadataResponse, error) {
			return &service.SearchMetadataResponse{
				MetadataRecords: []map[string]interface{}{
					{"id": "doc1", "meta_fields": map[string]interface{}{
						"doc_id":      "spoofed",
						"document_id": "spoofed",
					}},
				},
			}, nil
		},
	}
	body := `{"knowledge_id": "kb1", "query": "test question"}`
	w := httptest.NewRecorder()
	req, _ := http.NewRequest("POST", "/api/v1/dify/retrieval", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	meta := firstRecordMetadata(t, w.Body.Bytes())

	if got := meta["doc_id"]; got != "doc1" {
		t.Errorf("doc_id = %v, want %q", got, "doc1")
	}
	if got := meta["document_id"]; got != "doc1" {
		t.Errorf("document_id = %v, want %q", got, "doc1")
	}
}

func firstRecordMetadata(t *testing.T, body []byte) map[string]interface{} {
	t.Helper()
	var resp struct {
		Records []struct {
			Metadata map[string]interface{} `json:"metadata"`
		} `json:"records"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.Records) == 0 {
		t.Fatalf("expected at least one record, got %s", body)
	}
	return resp.Records[0].Metadata
}

func TestDifyRetrieval_GET(t *testing.T) {
	_, r := setupDifyTest(t, "user1")
	w := httptest.NewRecorder()
	req, _ := http.NewRequest("GET", "/api/v1/dify/retrieval?knowledge_id=kb1&query=test", nil)
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Errorf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
}

func TestDifyRetrieval_MissingArgs(t *testing.T) {
	_, r := setupDifyTest(t, "user1")
	tests := []struct {
		name string
		body string
	}{
		{"no knowledge_id", `{"query": "test"}`},
		{"no query", `{"knowledge_id": "kb1"}`},
		{"empty body", `{}`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			req, _ := http.NewRequest("POST", "/api/v1/dify/retrieval", strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			r.ServeHTTP(w, req)
			if w.Code != http.StatusBadRequest {
				t.Errorf("expected 400, got %d", w.Code)
			}
		})
	}
}

func TestDifyRetrieval_KBNotFound(t *testing.T) {
	h, r := setupDifyTest(t, "user1")
	h.kbSvc = &mockKBService{
		getKnowledgebaseByIDFn: func(ctx context.Context, kbID string) (*entity.Knowledgebase, error) {
			return nil, gorm.ErrRecordNotFound
		},
	}
	w := httptest.NewRecorder()
	body := `{"knowledge_id": "nonexistent", "query": "test"}`
	req, _ := http.NewRequest("POST", "/api/v1/dify/retrieval", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Errorf("expected 404, got %d", w.Code)
	}
}

func TestDifyRetrieval_NoAuth(t *testing.T) {
	_, r := setupDifyTestNoAuth()
	w := httptest.NewRecorder()
	body := `{"knowledge_id": "kb1", "query": "test"}`
	req, _ := http.NewRequest("POST", "/api/v1/dify/retrieval", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Errorf("expected 401, got %d", w.Code)
	}
}

func TestDifyRetrieval_Unauthorized(t *testing.T) {
	h, r := setupDifyTest(t, "user1")
	kbSvc := &mockKBService{
		checkAccessFn: func(ctx context.Context, datasetID string, operation permission.Operation) error {
			if operation != permission.OperationUse {
				t.Errorf("dataset operation = %q, want %q", operation, permission.OperationUse)
			}
			return permission.ErrPermissionDenied
		},
	}
	h.kbSvc = kbSvc
	h.permissionChecker = kbSvc
	w := httptest.NewRecorder()
	body := `{"knowledge_id": "kb1", "query": "test"}`
	req, _ := http.NewRequest("POST", "/api/v1/dify/retrieval", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Errorf("expected 403, got %d", w.Code)
	}
}

func TestDifyRetrieval_WithMetadataFilter(t *testing.T) {
	h, r := setupDifyTest(t, "user1")
	h.metadataSvc = &mockMetadataService{
		getFlattedMetaFn: func(ctx context.Context, kbIDs []string) (common.MetaData, error) {
			return common.MetaData{}, nil
		},
	}
	body := `{"knowledge_id":"kb1","query":"test","metadata_condition":{"conditions":[{"name":"author","comparison_operator":"eq","value":"Zhang San"}],"logic":"and"}}`
	w := httptest.NewRecorder()
	req, _ := http.NewRequest("POST", "/api/v1/dify/retrieval", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Errorf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
}

func TestDifyRetrieval_EmptyMetadataConditionDoesNotUseSentinel(t *testing.T) {
	h, r := setupDifyTest(t, "user1")
	status := string(entity.StatusValid)
	documentName := "test.txt"
	if err := dao.DB.Create(&entity.Document{
		ID: "doc1", KbID: "kb1", UserID: "user1", ParserID: string(entity.ParserTypeNaive),
		ParserConfig: entity.JSONMap{}, CreatedBy: "user1", Name: &documentName, Suffix: "txt", Status: &status,
	}).Error; err != nil {
		t.Fatalf("create readable test document: %v", err)
	}
	var docIDs []string
	h.retrievalSvc = &mockRetrievalService{
		retrievalFn: func(ctx context.Context, req *nlp.RetrievalRequest) (*nlp.RetrievalResult, error) {
			docIDs = append([]string(nil), req.DocIDs...)
			return &nlp.RetrievalResult{
				Chunks: []map[string]interface{}{
					{"doc_id": "doc1", "docnm_kwd": "Test Doc", "content_with_weight": "test content", "similarity": 0.85},
				},
			}, nil
		},
	}
	body := `{"knowledge_id":"kb1","query":"test","metadata_condition":{"logic":"and","conditions":[]}}`
	w := httptest.NewRecorder()
	req, _ := http.NewRequest("POST", "/api/v1/dify/retrieval", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if len(docIDs) != 1 || docIDs[0] != "doc1" {
		t.Fatalf("DocIDs = %v, want the readable document and no sentinel", docIDs)
	}
}

func TestDifyRetrieval_UnmatchedMetadataConditionUsesSentinel(t *testing.T) {
	h, r := setupDifyTest(t, "user1")
	var docIDs []string
	h.retrievalSvc = &mockRetrievalService{
		retrievalFn: func(ctx context.Context, req *nlp.RetrievalRequest) (*nlp.RetrievalResult, error) {
			docIDs = append([]string(nil), req.DocIDs...)
			return &nlp.RetrievalResult{Chunks: []map[string]interface{}{}}, nil
		},
	}
	h.metadataSvc = &mockMetadataService{
		getFlattedMetaFn: func(ctx context.Context, kbIDs []string) (common.MetaData, error) {
			return common.MetaData{}, nil
		},
	}
	body := `{"knowledge_id":"kb1","query":"test","metadata_condition":{"conditions":[{"name":"author","comparison_operator":"is","value":"nobody"}],"logic":"and"}}`
	w := httptest.NewRecorder()
	req, _ := http.NewRequest("POST", "/api/v1/dify/retrieval", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if len(docIDs) != 1 || docIDs[0] != service.NoMatchDocIDSentinel {
		t.Fatalf("DocIDs = %v, want no-match sentinel", docIDs)
	}
}

// TestDifyRetrieval_MetadataReadFailureIsNotFailOpen pins the failure mode:
// when the caller supplied conditions and the metadata store cannot be read,
// the request must fail rather than search unfiltered — an unfiltered answer
// can return the documents those conditions excluded.
func TestDifyRetrieval_MetadataReadFailureIsNotFailOpen(t *testing.T) {
	h, r := setupDifyTest(t, "user1")
	h.metadataSvc = &mockMetadataService{
		getFlattedMetaFn: func(context.Context, []string) (common.MetaData, error) {
			return nil, errors.New("metadata index down")
		},
	}
	body := `{"knowledge_id":"kb1","query":"test","metadata_condition":{"conditions":[{"name":"author","comparison_operator":"eq","value":"Zhang San"}],"logic":"and"}}`
	w := httptest.NewRecorder()
	req, _ := http.NewRequest("POST", "/api/v1/dify/retrieval", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code == http.StatusOK {
		t.Fatalf("expected a failure, got 200: %s", w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "failed to load document metadata") {
		t.Fatalf("body = %s, want the metadata read failure", w.Body.String())
	}
}

func TestDifyRetrieval_InvalidJSON(t *testing.T) {
	_, r := setupDifyTest(t, "user1")
	w := httptest.NewRecorder()
	req, _ := http.NewRequest("POST", "/api/v1/dify/retrieval", strings.NewReader("{invalid json"))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Errorf("expected 400, got %d", w.Code)
	}
}

func TestDifyRetrievalIgnoresRetiredSettings(t *testing.T) {
	h, r := setupDifyTest(t, "user1")
	createDifyTestDocument(t, "doc1")
	h.metadataSvc = &mockMetadataService{
		labelQuestionFn: func(ctx context.Context, question string, kbs []*entity.Knowledgebase) map[string]float64 {
			return map[string]float64{"tag_1": 0.8}
		},
	}
	var baseline string
	for _, body := range []string{
		`{"knowledge_id":"kb1","query":"test"}`,
		`{"knowledge_id":"kb1","query":"test","use_kg":true,"toc_enhance":true}`,
	} {
		w := httptest.NewRecorder()
		req, _ := http.NewRequest("POST", "/api/v1/dify/retrieval", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
		}
		if baseline == "" {
			baseline = w.Body.String()
		} else if w.Body.String() != baseline {
			t.Fatalf("retrieval response changed with retired settings: %s", w.Body.String())
		}
	}
}

func strPtr(s string) *string { return &s }

func TestDifyRetrieval_KBDBError(t *testing.T) {
	h, r := setupDifyTest(t, "user1")
	h.kbSvc = &mockKBService{
		getKnowledgebaseByIDFn: func(ctx context.Context, kbID string) (*entity.Knowledgebase, error) {
			return nil, errors.New("connection refused")
		},
	}
	w := httptest.NewRecorder()
	body := `{"knowledge_id": "kb1", "query": "test"}`
	req, _ := http.NewRequest("POST", "/api/v1/dify/retrieval", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusInternalServerError {
		t.Errorf("expected 500 for DB error, got %d", w.Code)
	}
}

func TestDifyRetrieval_DocLoadError(t *testing.T) {
	h, r := setupDifyTest(t, "user1")
	h.docDAO = &mockDocDAO{
		getByIDsFn: func(ctx context.Context, db *gorm.DB, ids []string) ([]*entity.Document, error) {
			return nil, errors.New("db unavailable")
		},
	}
	w := httptest.NewRecorder()
	body := `{"knowledge_id": "kb1", "query": "test"}`
	req, _ := http.NewRequest("POST", "/api/v1/dify/retrieval", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusInternalServerError {
		t.Errorf("expected 500 for doc load error, got %d", w.Code)
	}
}

func TestDifyRetrieval_RetrievalNotFound(t *testing.T) {
	h, r := setupDifyTest(t, "user1")
	h.retrievalSvc = &mockRetrievalService{
		retrievalFn: func(ctx context.Context, req *nlp.RetrievalRequest) (*nlp.RetrievalResult, error) {
			return nil, errors.New("no chunk found: not_found")
		},
	}
	w := httptest.NewRecorder()
	body := `{"knowledge_id": "kb1", "query": "test"}`
	req, _ := http.NewRequest("POST", "/api/v1/dify/retrieval", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Errorf("expected 404 for not_found, got %d", w.Code)
	}
}

func TestDifyRetrieval_DatasetDefaultsAndOverrides(t *testing.T) {
	const endpoint = "/api/v1/dify/retrieval"
	const query = endpoint + "?knowledge_id=kb1&query=test"
	serialized := query + "&RetrievalSetting=" + url.QueryEscape(`{"score_threshold":0.2,"vector_similarity_weight":0.4}`)
	invalidWeight := query + "&RetrievalSetting=" + url.QueryEscape(`{"top_k":5,"vector_similarity_weight":2}`)
	for _, tc := range []struct {
		name, method, url, body   string
		wantThreshold, wantWeight float64
	}{
		{"POST defaults", "POST", endpoint, `{"knowledge_id":"kb1","query":"test"}`, 0.42, 0.75},
		{"GET defaults", "GET", query, "", 0.42, 0.75},
		{"GET serialized only", "GET", serialized, "", 0.2, 0.4},
		{"GET empty overrides", "GET", serialized + "&score_threshold=&vector_similarity_weight=", "", 0.2, 0.4},
		{"GET valid flat weight replaces invalid serialized weight", "GET", invalidWeight + "&vector_similarity_weight=0.6", "", 0.42, 0.6},
		{"GET flat threshold wins", "GET", serialized + "&score_threshold=0", "", 0, 0.4},
		{"GET flat weight wins", "GET", serialized + "&vector_similarity_weight=0.6", "", 0.2, 0.6},
		{"POST zero threshold", "POST", endpoint, `{"knowledge_id":"kb1","query":"test","retrieval_setting":{"score_threshold":0}}`, 0, 0.75},
		{"GET zero weight", "GET", query + "&vector_similarity_weight=0", "", 0.42, 0},
		{"GET empty weight", "GET", query + "&vector_similarity_weight=&score_threshold=0", "", 0, 0.75},
		{"GET empty threshold", "GET", query + "&score_threshold=&vector_similarity_weight=0", "", 0.42, 0},
		{"POST both", "POST", endpoint, `{"knowledge_id":"kb1","query":"test","retrieval_setting":{"score_threshold":0.1,"vector_similarity_weight":1}}`, 0.1, 1},
		{"GET both", "GET", query + "&score_threshold=0&vector_similarity_weight=0.25", "", 0, 0.25},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, r := setupDifyTest(t, "user1")
			h.kbSvc = &mockKBService{
				getKnowledgebaseByIDFn: func(_ context.Context, id string) (*entity.Knowledgebase, error) {
					return &entity.Knowledgebase{
						ID: id, TenantID: "tenant1", EmbdID: "text-embedding",
						SimilarityThreshold: 0.42, VectorSimilarityWeight: 0.75,
					}, nil
				},
			}
			captured := captureRetrievalRequest(h)
			w := httptest.NewRecorder()
			req := httptest.NewRequest(tc.method, tc.url, strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			r.ServeHTTP(w, req)
			got := *captured
			if w.Code != http.StatusOK || got == nil {
				t.Fatalf("expected retrieval, got %d: %s", w.Code, w.Body.String())
			}
			if got.SimilarityThreshold == nil || got.VectorSimilarityWeight == nil {
				t.Fatal("expected both retrieval settings to be passed to the service")
			}
			if actual := *got.SimilarityThreshold; actual != tc.wantThreshold {
				t.Errorf("similarity threshold = %v, want %v", actual, tc.wantThreshold)
			}
			if actual := *got.VectorSimilarityWeight; actual != tc.wantWeight {
				t.Errorf("vector similarity weight = %v, want %v", actual, tc.wantWeight)
			}
		})
	}
}

func TestDifyRetrieval_InvalidVectorWeight(t *testing.T) {
	for _, tc := range []struct{ method, url, body string }{
		{"GET", "/api/v1/dify/retrieval?knowledge_id=kb1&query=test&vector_similarity_weight=NaN", ""},
		{"GET", "/api/v1/dify/retrieval?knowledge_id=kb1&query=test&vector_similarity_weight=-0.1", ""},
		{"GET", "/api/v1/dify/retrieval?knowledge_id=kb1&query=test&RetrievalSetting=%7B%7D&vector_similarity_weight=2", ""},
		{"POST", "/api/v1/dify/retrieval", `{"knowledge_id":"kb1","query":"test","retrieval_setting":{"vector_similarity_weight":1.1}}`},
	} {
		t.Run(tc.method, func(t *testing.T) {
			h, r := setupDifyTest(t, "user1")
			got := captureRetrievalRequest(h)
			w := httptest.NewRecorder()
			req := httptest.NewRequest(tc.method, tc.url, strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			r.ServeHTTP(w, req)
			if w.Code != http.StatusBadRequest || *got != nil {
				t.Errorf("%s %s: expected 400 before retrieval, got %d: %s", tc.method, tc.url, w.Code, w.Body.String())
			}
		})
	}
}

func TestDifyRetrieval_InvalidDatasetWeight(t *testing.T) {
	h, r := setupDifyTest(t, "user1")
	h.kbSvc = &mockKBService{
		getKnowledgebaseByIDFn: func(_ context.Context, id string) (*entity.Knowledgebase, error) {
			return &entity.Knowledgebase{ID: id, TenantID: "tenant1", EmbdID: "text-embedding", VectorSimilarityWeight: 1.1}, nil
		},
	}
	got := captureRetrievalRequest(h)
	const query = "/api/v1/dify/retrieval?knowledge_id=kb1&query=test"
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("GET", query, nil))
	if w.Code != http.StatusBadRequest || *got != nil {
		t.Fatalf("expected 400 before retrieval, got %d: %s", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("GET", query+"&vector_similarity_weight=0.6", nil))
	req := *got
	if w.Code != http.StatusOK || req == nil || req.VectorSimilarityWeight == nil || *req.VectorSimilarityWeight != 0.6 {
		t.Fatalf("expected a valid override to replace the stored weight, got %d: %s", w.Code, w.Body.String())
	}
}

func TestDifyRetrieval_RerankWindowCoversTopK(t *testing.T) {
	cases := []struct {
		name, method, url, body  string
		wantPageSize, wantWindow int
	}{
		{"default top_k", "POST", "/api/v1/dify/retrieval", `{"knowledge_id": "kb1", "query": "test"}`, 1024, 1024},
		{"top_k above 64", "POST", "/api/v1/dify/retrieval", `{"knowledge_id": "kb1", "query": "test", "retrieval_setting": {"top_k": 100}}`, 100, 100},
		{"GET top_k", "GET", "/api/v1/dify/retrieval?knowledge_id=kb1&query=test&top_k=200", "", 200, 200},
		{"GET flat top_k wins", "GET", "/api/v1/dify/retrieval?knowledge_id=kb1&query=test&top_k=5&RetrievalSetting=" + url.QueryEscape(`{"top_k":0}`), "", 5, 64},
		{"GET empty top_k preserves serialized limit", "GET", "/api/v1/dify/retrieval?knowledge_id=kb1&query=test&top_k=&RetrievalSetting=" + url.QueryEscape(`{"top_k":5}`), "", 5, 64},
		{"top_k below 64 keeps the default window", "POST", "/api/v1/dify/retrieval", `{"knowledge_id": "kb1", "query": "test", "retrieval_setting": {"top_k": 10}}`, 10, 64},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h, r := setupDifyTest(t, "user1")
			var got *nlp.RetrievalRequest
			h.retrievalSvc = &mockRetrievalService{
				retrievalFn: func(ctx context.Context, req *nlp.RetrievalRequest) (*nlp.RetrievalResult, error) {
					got = req
					return &nlp.RetrievalResult{}, nil
				},
			}
			w := httptest.NewRecorder()
			req, _ := http.NewRequest(tc.method, tc.url, strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			r.ServeHTTP(w, req)
			if w.Code != http.StatusOK {
				t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
			}
			if got.PageSize != tc.wantPageSize {
				t.Errorf("PageSize = %d, want %d", got.PageSize, tc.wantPageSize)
			}
			if got.RerankCandidatesCount == nil {
				t.Fatal("RerankCandidatesCount is nil")
			}
			if *got.RerankCandidatesCount != tc.wantWindow {
				t.Errorf("RerankCandidatesCount = %d, want %d", *got.RerankCandidatesCount, tc.wantWindow)
			}
		})
	}
}

func TestDifyRetrieval_InvalidFlatTopK(t *testing.T) {
	h, r := setupDifyTest(t, "user1")
	for _, limit := range []string{"", "0", "-1", "1025"} {
		got := captureRetrievalRequest(h)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/dify/retrieval?knowledge_id=kb1&query=test&top_k="+limit, nil))
		if w.Code != http.StatusBadRequest || *got != nil {
			t.Errorf("top_k=%q: expected 400 before retrieval, got %d", limit, w.Code)
		}
	}
}

func TestDifyRetrieval_TopKOutOfRange(t *testing.T) {
	for _, topK := range []string{"0", "-1", "1025"} {
		t.Run(topK, func(t *testing.T) {
			h, r := setupDifyTest(t, "user1")
			h.retrievalSvc = &mockRetrievalService{
				retrievalFn: func(ctx context.Context, req *nlp.RetrievalRequest) (*nlp.RetrievalResult, error) {
					t.Fatal("retrieval must not run for an out-of-range top_k")
					return nil, nil
				},
			}
			w := httptest.NewRecorder()
			body := `{"knowledge_id": "kb1", "query": "test", "retrieval_setting": {"top_k": ` + topK + `}}`
			req, _ := http.NewRequest("POST", "/api/v1/dify/retrieval", strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			r.ServeHTTP(w, req)
			if w.Code != http.StatusBadRequest {
				t.Errorf("expected 400, got %d: %s", w.Code, w.Body.String())
			}
		})
	}
}

// captureRetrievalRequest installs a retrieval service that records the request
// it was handed, so a test can assert on the nlp-layer parameters.
func captureRetrievalRequest(h *DifyRetrievalHandler) **nlp.RetrievalRequest {
	captured := new(*nlp.RetrievalRequest)
	h.retrievalSvc = &mockRetrievalService{
		retrievalFn: func(ctx context.Context, req *nlp.RetrievalRequest) (*nlp.RetrievalResult, error) {
			*captured = req
			return &nlp.RetrievalResult{
				Chunks: []map[string]interface{}{
					{"doc_id": "doc1", "docnm_kwd": "Test Doc", "content_with_weight": "test content", "similarity": 0.85},
				},
			}, nil
		},
	}
	return captured
}

// LabelQuestion returning nil (no tag source on the dataset) must still reach the
// retrieval layer as a non-nil pointer to an empty map; a nil pointer makes the
// nlp layer substitute its {pagerank_fea: 10} default.
func TestDifyRetrieval_NoTagSourceSendsEmptyRankFeature(t *testing.T) {
	h, r := setupDifyTest(t, "user1")
	h.metadataSvc = &mockMetadataService{
		labelQuestionFn: func(ctx context.Context, question string, kbs []*entity.Knowledgebase) map[string]float64 {
			return nil
		},
	}
	captured := captureRetrievalRequest(h)

	body := `{"knowledge_id": "kb1", "query": "test question"}`
	w := httptest.NewRecorder()
	req, _ := http.NewRequest("POST", "/api/v1/dify/retrieval", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if *captured == nil {
		t.Fatal("retrieval service was not called")
	}
	if (*captured).RankFeature == nil {
		t.Fatal("RankFeature = nil, want a pointer to an empty map; nil lets the nlp layer substitute the pagerank_fea default")
	}
	if got := len(*(*captured).RankFeature); got != 0 {
		t.Fatalf("RankFeature has %d entries (%v), want empty", got, *(*captured).RankFeature)
	}
}

func TestDifyRetrieval_TagSourceForwardsRankFeatures(t *testing.T) {
	h, r := setupDifyTest(t, "user1")
	h.metadataSvc = &mockMetadataService{
		labelQuestionFn: func(ctx context.Context, question string, kbs []*entity.Knowledgebase) map[string]float64 {
			return map[string]float64{"tag_1": 0.8}
		},
	}
	captured := captureRetrievalRequest(h)

	body := `{"knowledge_id": "kb1", "query": "test question"}`
	w := httptest.NewRecorder()
	req, _ := http.NewRequest("POST", "/api/v1/dify/retrieval", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if *captured == nil || (*captured).RankFeature == nil {
		t.Fatal("RankFeature was not forwarded to the retrieval layer")
	}
	if got := (*(*captured).RankFeature)["tag_1"]; got != 0.8 {
		t.Fatalf("RankFeature[tag_1] = %v, want 0.8", got)
	}
}

// mockMetadataUniverseService implements the handler's optional
// metadataDocUniverseProvider so a test can observe whether the document
// universe (documents without a metadata row) was requested.
type mockMetadataUniverseService struct {
	mockMetadataService
	metas           common.MetaData
	universe        []string
	needDocUniverse *bool
	universeCalls   int
}

func (m *mockMetadataUniverseService) GetFlattedMetaForFilter(_ context.Context, _ []string, needDocUniverse bool) (common.MetaData, []string, error) {
	m.universeCalls++
	if m.needDocUniverse != nil {
		*m.needDocUniverse = needDocUniverse
	}
	return m.metas, m.universe, nil
}

func createDifyTestDocument(t *testing.T, docID string) {
	t.Helper()
	status := string(entity.StatusValid)
	name := docID + ".txt"
	if err := dao.DB.Create(&entity.Document{
		ID: docID, KbID: "kb1", UserID: "user1", ParserID: string(entity.ParserTypeNaive),
		ParserConfig: entity.JSONMap{}, CreatedBy: "user1", Name: &name, Suffix: "txt", Status: &status,
	}).Error; err != nil {
		t.Fatalf("create test document %s: %v", docID, err)
	}
}

func captureDifyRetrievalDocIDs(h *DifyRetrievalHandler) *[]string {
	var docIDs []string
	h.retrievalSvc = &mockRetrievalService{
		retrievalFn: func(_ context.Context, req *nlp.RetrievalRequest) (*nlp.RetrievalResult, error) {
			docIDs = append([]string(nil), req.DocIDs...)
			return &nlp.RetrievalResult{Chunks: []map[string]interface{}{}}, nil
		},
	}
	return &docIDs
}

// `empty` is evaluated against the document universe, which includes documents
// that have no metadata row: the handler must ask for it, and the row-less
// document must reach the retrieval request.
func TestDifyRetrieval_EmptyConditionReadsDocumentUniverse(t *testing.T) {
	h, r := setupDifyTest(t, "user1")
	createDifyTestDocument(t, "doc1")
	createDifyTestDocument(t, "doc2")
	var needDocUniverse bool
	h.metadataSvc = &mockMetadataUniverseService{
		metas:           common.MetaData{"author": {"Alice": {"doc1"}}},
		universe:        []string{"doc1", "doc2"},
		needDocUniverse: &needDocUniverse,
	}
	docIDs := captureDifyRetrievalDocIDs(h)
	body := `{"knowledge_id":"kb1","query":"test","metadata_condition":{"logic":"and","conditions":[{"name":"author","comparison_operator":"empty"}]}}`
	w := httptest.NewRecorder()
	req, _ := http.NewRequest("POST", "/api/v1/dify/retrieval", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if !needDocUniverse {
		t.Fatal("empty condition must request the document universe")
	}
	if len(*docIDs) != 1 || (*docIDs)[0] != "doc2" {
		t.Fatalf("DocIDs = %v, want [doc2] (the document without a metadata row)", *docIDs)
	}
}

// A membership condition is answered from the metadata buckets alone, so the
// handler must skip the document-universe read.
func TestDifyRetrieval_MembershipConditionSkipsDocumentUniverse(t *testing.T) {
	h, r := setupDifyTest(t, "user1")
	createDifyTestDocument(t, "doc1")
	var needDocUniverse bool
	h.metadataSvc = &mockMetadataUniverseService{
		metas:           common.MetaData{"author": {"Alice": {"doc1"}}},
		universe:        []string{"doc1"},
		needDocUniverse: &needDocUniverse,
	}
	docIDs := captureDifyRetrievalDocIDs(h)
	body := `{"knowledge_id":"kb1","query":"test","metadata_condition":{"logic":"and","conditions":[{"name":"author","comparison_operator":"is","value":"Alice"}]}}`
	w := httptest.NewRecorder()
	req, _ := http.NewRequest("POST", "/api/v1/dify/retrieval", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if needDocUniverse {
		t.Fatal("membership condition must not request the document universe")
	}
	if len(*docIDs) != 1 || (*docIDs)[0] != "doc1" {
		t.Fatalf("DocIDs = %v, want [doc1]", *docIDs)
	}
}

// Conditions are normalized before the metadata store is read: an invalid
// condition is a 400 and must not charge a metadata read.
func TestDifyRetrieval_InvalidMetadataConditionIsBadRequestWithoutMetadataRead(t *testing.T) {
	h, r := setupDifyTest(t, "user1")
	if err := dao.DB.AutoMigrate(&entity.DatasetMetadataField{}); err != nil {
		t.Fatalf("migrate metadata field table: %v", err)
	}
	mock := &mockMetadataUniverseService{}
	h.metadataSvc = mock
	// "start with" without a value is rejected by NormalizeMetaConditions.
	body := `{"knowledge_id":"kb1","query":"test","metadata_condition":{"logic":"and","conditions":[{"name":"author","comparison_operator":"start with"}]}}`
	w := httptest.NewRecorder()
	req, _ := http.NewRequest("POST", "/api/v1/dify/retrieval", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "invalid metadata_condition") {
		t.Fatalf("body = %s, want the invalid condition error", w.Body.String())
	}
	if mock.universeCalls != 0 {
		t.Fatalf("metadata was read %d times for an invalid condition, want 0", mock.universeCalls)
	}
}

func TestDifyRetrievalImageDescription(t *testing.T) {
	h, r := setupDifyTest(t, "user1")
	h.retrievalSvc = &mockRetrievalService{retrievalFn: func(context.Context, *nlp.RetrievalRequest) (*nlp.RetrievalResult, error) {
		return &nlp.RetrievalResult{Chunks: []map[string]any{{"doc_id": "doc1", "content_with_weight": "original", "matched_image_descriptions": []string{"ERR_10086"}}}}, nil
	}}
	w := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/api/v1/dify/retrieval", strings.NewReader("{\"knowledge_id\":\"kb1\",\"query\":\"diagnostic\"}"))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "ERR_10086") {
		t.Fatalf("missing image evidence: %s", w.Body.String())
	}
}

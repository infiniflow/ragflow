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
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"ragflow/internal/common"
	"ragflow/internal/entity"
	"ragflow/internal/permission"
	"ragflow/internal/service"
)

type fakeSearchDatasetService struct {
	datasetID string
	userID    string
	req       *service.SearchDatasetRequest
	resp      *service.SearchDatasetsResponse
	err       error
}

func (f *fakeSearchDatasetService) SearchDataset(ctx context.Context, datasetID string, req *service.SearchDatasetRequest) (*service.SearchDatasetsResponse, error) {
	f.datasetID = datasetID
	f.userID = permission.UserIDFromContext(ctx)
	f.req = req
	return f.resp, f.err
}

type fakeSearchDatasetsService struct {
	userID string
	req    *service.SearchDatasetsRequest
	resp   *service.SearchDatasetsResponse
	err    error
}

func (f *fakeSearchDatasetsService) SearchDatasets(ctx context.Context, req *service.SearchDatasetsRequest) (*service.SearchDatasetsResponse, error) {
	f.userID = permission.UserIDFromContext(ctx)
	f.req = req
	return f.resp, f.err
}

func TestDatasetsHandlerSearchDataset(t *testing.T) {
	gin.SetMode(gin.TestMode)
	fake := &fakeSearchDatasetService{resp: &service.SearchDatasetsResponse{
		Chunks: []map[string]interface{}{{"content": "chunk text", "content_ltks": "chunk text tokens", "content_sm_ltks": "fine tokens"}},
		Total:  1,
	}}
	h := &DatasetsHandler{searchDatasetService: fake}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/datasets/ds-1/search", strings.NewReader(`{"question":"hello","document_ids":["doc-1"],"page_size":9,"metadata_condition":{"logic":"and","conditions":[{"name":"author","comparison_operator":"=","value":"Luo"}]},"knn_top_k":7,"knn_num_candidates":14,"keywords_similarity_weight":0.7}`))
	req.Header.Set("Content-Type", "application/json")
	req = req.WithContext(permission.WithIdentity(req.Context(), "user-1", ""))
	c, _ := gin.CreateTestContext(rec)
	c.Request = req
	c.Set("user", &entity.User{ID: "user-1"})
	c.Params = gin.Params{{Key: "dataset_id", Value: "ds-1"}}

	h.SearchDataset(c)

	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if fake.datasetID != "ds-1" || fake.userID != "user-1" {
		t.Fatalf("call args = (%q,%q), want (ds-1,user-1)", fake.datasetID, fake.userID)
	}
	if fake.req == nil || fake.req.Question != "hello" || len(fake.req.DocumentIDs) != 1 || fake.req.DocumentIDs[0] != "doc-1" {
		t.Fatalf("request = %#v", fake.req)
	}
	if fake.req.PageSize == nil || *fake.req.PageSize != 9 || fake.req.MetadataCondition["logic"] != "and" {
		t.Fatalf("public request fields = %#v", fake.req)
	}
	if fake.req.KNNTopK == nil || *fake.req.KNNTopK != 7 || fake.req.KNNNumCandidates == nil || *fake.req.KNNNumCandidates != 14 {
		t.Fatalf("KNN parameters = (%v, %v), want (7, 14)", fake.req.KNNTopK, fake.req.KNNNumCandidates)
	}
	if fake.req.VectorSimilarityWeight == nil || math.Abs(*fake.req.VectorSimilarityWeight-0.3) > 1e-9 {
		t.Fatalf("vector_similarity_weight = %v, want 0.3", fake.req.VectorSimilarityWeight)
	}
	if len(fake.req.ToSearchDatasetsRequest("ds-1").DatasetIDs) != 1 {
		t.Fatal("request conversion failed")
	}

	var body map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal response: %v body=%s", err, rec.Body.String())
	}
	if body["code"] != float64(common.CodeSuccess) {
		t.Fatalf("code=%v want=%d", body["code"], common.CodeSuccess)
	}
	data, _ := body["data"].(map[string]interface{})
	if !reflect.DeepEqual(data["chunks"], []interface{}{map[string]interface{}{"content": "chunk text"}}) {
		t.Fatalf("unexpected response chunks: %v", data["chunks"])
	}
}

func TestDatasetsHandlerSearchDatasetBindsDocumentMetadataSelection(t *testing.T) {
	gin.SetMode(gin.TestMode)
	fake := &fakeSearchDatasetService{resp: &service.SearchDatasetsResponse{}}
	h := &DatasetsHandler{searchDatasetService: fake}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/datasets/ds-1/search", strings.NewReader(`{"question":"hello","reference_metadata":{"include":true,"fields":["year"]}}`))
	req.Header.Set("Content-Type", "application/json")
	c, _ := gin.CreateTestContext(rec)
	c.Request = req
	c.Set("user", &entity.User{ID: "user-1"})
	c.Params = gin.Params{{Key: "dataset_id", Value: "ds-1"}}

	h.SearchDataset(c)

	if fake.req == nil {
		t.Fatalf("service not called, body=%s", rec.Body.String())
	}
	include, fields := fake.req.ToSearchDatasetsRequest("ds-1").DocumentMetadataSelection()
	if !include || len(fields) != 1 || fields[0] != "year" {
		t.Fatalf("document metadata selection = %v %v", include, fields)
	}
}

func TestDatasetsHandlerSearchDatasetValidatesQuestion(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := &DatasetsHandler{}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/datasets/ds-1/search", strings.NewReader(`{"question":"   "}`))
	req.Header.Set("Content-Type", "application/json")
	c, _ := gin.CreateTestContext(rec)
	c.Request = req
	c.Set("user", &entity.User{ID: "user-1"})
	c.Params = gin.Params{{Key: "dataset_id", Value: "ds-1"}}

	h.SearchDataset(c)

	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	body := decodeSearchResponse(t, rec)
	if body["code"] != float64(common.CodeArgumentError) {
		t.Fatalf("code=%v want=%d body=%s", body["code"], common.CodeArgumentError, rec.Body.String())
	}
}

func TestDatasetsHandlerSearchDatasetPropagatesServiceError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	fake := &fakeSearchDatasetService{err: errors.New("boom")}
	h := &DatasetsHandler{searchDatasetService: fake}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/datasets/ds-1/search", strings.NewReader(`{"question":"hello"}`))
	req.Header.Set("Content-Type", "application/json")
	c, _ := gin.CreateTestContext(rec)
	c.Request = req
	c.Set("user", &entity.User{ID: "user-1"})
	c.Params = gin.Params{{Key: "dataset_id", Value: "ds-1"}}

	h.SearchDataset(c)

	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	body := decodeSearchResponse(t, rec)
	if body["code"] != float64(common.CodeDataError) || body["message"] != "boom" {
		t.Fatalf("response=%v want code=%d message=boom", body, common.CodeDataError)
	}
}

func TestDatasetsHandlerSearchDatasetParseErrorUsesArgumentEnvelope(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := &DatasetsHandler{}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/datasets/ds-1/search", strings.NewReader(`{"question"`))
	req.Header.Set("Content-Type", "application/json")
	c, _ := gin.CreateTestContext(rec)
	c.Request = req
	c.Set("user", &entity.User{ID: "user-1"})
	c.Params = gin.Params{{Key: "dataset_id", Value: "ds-1"}}

	h.SearchDataset(c)

	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	body := decodeSearchResponse(t, rec)
	if body["code"] != float64(common.CodeArgumentError) {
		t.Fatalf("code=%v want=%d body=%s", body["code"], common.CodeArgumentError, rec.Body.String())
	}
}

func TestDatasetsHandlerSearchDatasetsSuccess(t *testing.T) {
	gin.SetMode(gin.TestMode)
	fake := &fakeSearchDatasetsService{resp: &service.SearchDatasetsResponse{
		Chunks: []map[string]interface{}{{"content": "chunk text", "content_ltks": "chunk text tokens", "content_sm_ltks": "fine tokens"}},
		Total:  2,
	}}
	h := &DatasetsHandler{searchDatasetsService: fake}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/datasets/search", strings.NewReader(`{"question":"  hello  ","dataset_ids":["ds-1"],"document_ids":["doc-1"],"page_size":9,"metadata_condition":{"logic":"and","conditions":[]},"top_k":7,"include_knowledge_compilation":false}`))
	req.Header.Set("Content-Type", "application/json")
	req = req.WithContext(permission.WithIdentity(req.Context(), "user-1", ""))
	c, _ := gin.CreateTestContext(rec)
	c.Request = req
	c.Set("user", &entity.User{ID: "user-1"})

	h.SearchDatasets(c)

	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if fake.userID != "user-1" || fake.req == nil || fake.req.Question != "hello" || len(fake.req.DatasetIDs) != 1 || fake.req.DatasetIDs[0] != "ds-1" {
		t.Fatalf("call args userID=%q req=%#v", fake.userID, fake.req)
	}
	if fake.req.IncludeCompiledChunks == nil || *fake.req.IncludeCompiledChunks {
		t.Fatalf("include_knowledge_compilation=%v want false", fake.req.IncludeCompiledChunks)
	}
	if fake.req.TopK == nil || *fake.req.TopK != 7 {
		t.Fatalf("legacy top_k alias=%v want 7", fake.req.TopK)
	}
	if fake.req.PageSize == nil || *fake.req.PageSize != 9 || len(fake.req.DocumentIDs) != 1 || fake.req.MetadataCondition["logic"] != "and" {
		t.Fatalf("public request fields = %#v", fake.req)
	}
	body := decodeSearchResponse(t, rec)
	if body["code"] != float64(common.CodeSuccess) {
		t.Fatalf("code=%v want=%d body=%s", body["code"], common.CodeSuccess, rec.Body.String())
	}
	data, _ := body["data"].(map[string]interface{})
	if !reflect.DeepEqual(data["chunks"], []interface{}{map[string]interface{}{"content": "chunk text"}}) {
		t.Fatalf("unexpected response chunks: %v", data["chunks"])
	}
}

func TestDatasetsHandlerSearchDatasetsBindsDocumentMetadataSelection(t *testing.T) {
	gin.SetMode(gin.TestMode)
	fake := &fakeSearchDatasetsService{resp: &service.SearchDatasetsResponse{}}
	h := &DatasetsHandler{searchDatasetsService: fake}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/retrieval", strings.NewReader(`{"question":"hello","dataset_ids":["ds-1"],"include_metadata":true,"metadata_fields":["author"],"reference_metadata":{"include":false,"fields":["year"]}}`))
	req.Header.Set("Content-Type", "application/json")
	c, _ := gin.CreateTestContext(rec)
	c.Request = req
	c.Set("user", &entity.User{ID: "user-1"})

	h.SearchDatasets(c)

	if fake.req == nil {
		t.Fatalf("service not called, body=%s", rec.Body.String())
	}
	include, fields := fake.req.DocumentMetadataSelection()
	if !include || len(fields) != 1 || fields[0] != "author" {
		t.Fatalf("document metadata selection = %v %v", include, fields)
	}
}

func TestDatasetsHandlerSearchDatasetsIgnoresUnknownFields(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, extra := range []string{``, `,"force_refresh":true`, `,"force_refresh":false`, `,"force_refresh":"unused"`, `,"unknown":"unused"`} {
		t.Run(extra, func(t *testing.T) {
			fake := &fakeSearchDatasetsService{resp: &service.SearchDatasetsResponse{Total: 2}}
			h := &DatasetsHandler{searchDatasetsService: fake}
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/api/v1/retrieval", strings.NewReader(`{"question":"hello","dataset_ids":["ds-1"]`+extra+`}`))
			req.Header.Set("Content-Type", "application/json")
			c, _ := gin.CreateTestContext(rec)
			c.Request = req
			c.Set("user", &entity.User{ID: "user-1"})

			h.SearchDatasets(c)

			body := decodeSearchResponse(t, rec)
			if rec.Code != http.StatusOK || body["code"] != float64(common.CodeSuccess) {
				t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
			}
			if fake.req == nil || fake.req.Question != "hello" || len(fake.req.DatasetIDs) != 1 || fake.req.DatasetIDs[0] != "ds-1" {
				t.Fatalf("request = %#v", fake.req)
			}
		})
	}
}

func TestSavedSearchDatasetScope(t *testing.T) {
	for _, path := range []string{"/api/v1/retrieval", "/api/v1/datasets/search"} {
		for _, tc := range []struct {
			body       string
			serviceErr error
			code       common.ErrorCode
			message    string
		}{
			{`{"question":"hello","search_id":"app"}`, nil, common.CodeSuccess, ""},
			{`{"question":"hello","search_id":"app"}`, common.NewCodedError(common.CodeArgumentError, "dataset_ids is required"), common.CodeArgumentError, "dataset_ids is required"},
			{`{"question":"hello","search_id":" "}`, nil, common.CodeArgumentError, "dataset_ids is required"},
			{`{"question":"hello"}`, nil, common.CodeArgumentError, "dataset_ids is required"},
			{`{"question":"hello","dataset_ids":[]}`, nil, common.CodeArgumentError, "dataset_ids array cannot be empty"},
			{`{"question":"hello","search_id":"app","dataset_ids":[]}`, nil, common.CodeArgumentError, "dataset_ids array cannot be empty"},
		} {
			fake := &fakeSearchDatasetsService{resp: &service.SearchDatasetsResponse{}, err: tc.serviceErr}
			h := &DatasetsHandler{searchDatasetsService: fake}
			engine := gin.New()
			engine.POST(path, func(c *gin.Context) {
				c.Set("user", &entity.User{ID: "user-1"})
				h.SearchDatasets(c)
			})
			rec := httptest.NewRecorder()
			engine.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, path, strings.NewReader(tc.body)))
			body := decodeSearchResponse(t, rec)
			if rec.Code != http.StatusOK || body["code"] != float64(tc.code) || (tc.message != "" && body["message"] != tc.message) {
				t.Fatalf("%s %s: got %s", path, tc.body, rec.Body.String())
			}
			if tc.code == common.CodeSuccess || tc.serviceErr != nil {
				if fake.req == nil || fake.req.SearchID == nil || *fake.req.SearchID != "app" || fake.req.DatasetIDs != nil {
					t.Fatalf("saved search request = %#v", fake.req)
				}
			} else if fake.req != nil {
				t.Fatalf("invalid request reached service: %s", tc.body)
			}
		}
	}
}

func TestDatasetsHandlerSearchDatasetsValidationErrorsUseArgumentEnvelope(t *testing.T) {
	tests := []struct {
		name string
		body string
	}{
		{name: "parse error", body: `{"question"`},
		{name: "missing question", body: `{"dataset_ids":["ds-1"]}`},
		{name: "blank question", body: `{"question":"   ","dataset_ids":["ds-1"]}`},
		{name: "missing dataset ids", body: `{"question":"hello"}`},
		{name: "empty dataset ids", body: `{"question":"hello","dataset_ids":[]}`},
		{name: "invalid top k", body: `{"question":"hello","dataset_ids":["ds-1"],"top_k":0}`},
		{name: "legacy top k too large", body: `{"question":"hello","dataset_ids":["ds-1"],"top_k":2049}`},
		{name: "knn top k too large", body: `{"question":"hello","dataset_ids":["ds-1"],"knn_top_k":2049}`},
		{name: "invalid knn candidates", body: `{"question":"hello","dataset_ids":["ds-1"],"knn_num_candidates":0}`},
		{name: "knn candidates below default top k", body: `{"question":"hello","dataset_ids":["ds-1"],"knn_num_candidates":10}`},
		{name: "knn candidates below top k", body: `{"question":"hello","dataset_ids":["ds-1"],"knn_top_k":8,"knn_num_candidates":7}`},
		{name: "invalid threshold", body: `{"question":"hello","dataset_ids":["ds-1"],"similarity_threshold":1.1}`},
		{name: "invalid compilation scope", body: `{"question":"hello","dataset_ids":["ds-1"],"knowledge_compilation_scope":"doc"}`},
		{name: "compilation scope is an array", body: `{"question":"hello","dataset_ids":["ds-1"],"knowledge_compilation_scope":["dataset"]}`},
		{name: "compilation scope is non-string", body: `{"question":"hello","dataset_ids":["ds-1"],"knowledge_compilation_scope":1}`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gin.SetMode(gin.TestMode)
			h := &DatasetsHandler{}

			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/api/v1/datasets/search", strings.NewReader(tt.body))
			req.Header.Set("Content-Type", "application/json")
			c, _ := gin.CreateTestContext(rec)
			c.Request = req
			c.Set("user", &entity.User{ID: "user-1"})

			h.SearchDatasets(c)

			if rec.Code != http.StatusOK {
				t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
			}
			body := decodeSearchResponse(t, rec)
			if body["code"] != float64(common.CodeArgumentError) {
				t.Fatalf("code=%v want=%d body=%s", body["code"], common.CodeArgumentError, rec.Body.String())
			}
		})
	}
}

func TestValidateSearchParamsKNNBounds(t *testing.T) {
	knnTopK := 2048
	if err := validateSearchParams(nil, nil, nil, &knnTopK, nil, nil, nil, nil); err != nil {
		t.Fatalf("knn_top_k=2048 with default knn_num_candidates should be valid: %v", err)
	}

	legacyTopK := 2049
	err := validateSearchParams(nil, nil, nil, nil, &legacyTopK, nil, nil, nil)
	if err == nil || err.Error() != "top_k (alias for knn_top_k) must be between 1 and 2048" {
		t.Fatalf("legacy top_k error = %v", err)
	}
}

func TestDatasetsHandlerKnowledgeCompilationScope(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, single := range []bool{false, true} {
		for _, tt := range []struct {
			scope   string
			invalid bool
		}{
			{scope: `"dataset"`},
			{scope: `"document"`},
			{scope: `"all"`},
			{scope: `""`},
			{scope: `null`},
			{scope: ""},
			{scope: `"invalid"`, invalid: true},
			{scope: `["dataset"]`, invalid: true},
			{scope: `[]`, invalid: true},
			{scope: `1`, invalid: true},
			{scope: `{}`, invalid: true},
		} {
			t.Run(fmt.Sprintf("single=%v/scope=%s", single, tt.scope), func(t *testing.T) {
				fakeSingle := &fakeSearchDatasetService{resp: &service.SearchDatasetsResponse{}}
				fakeMulti := &fakeSearchDatasetsService{resp: &service.SearchDatasetsResponse{}}
				h := &DatasetsHandler{searchDatasetService: fakeSingle, searchDatasetsService: fakeMulti}
				rec := httptest.NewRecorder()
				body := `{"question":"hello","dataset_ids":["ds-1"],"include_knowledge_compilation":true`
				if tt.scope != "" {
					body += `,"knowledge_compilation_scope":` + tt.scope
				}
				body += `}`
				req := httptest.NewRequest(http.MethodPost, "/api/v1/datasets/search", strings.NewReader(body))
				req.Header.Set("Content-Type", "application/json")
				c, _ := gin.CreateTestContext(rec)
				c.Request = req
				c.Set("user", &entity.User{ID: "user-1"})
				if single {
					c.Params = gin.Params{{Key: "dataset_id", Value: "ds-1"}}
					h.SearchDataset(c)
				} else {
					h.SearchDatasets(c)
				}
				response := decodeSearchResponse(t, rec)
				if tt.invalid {
					if response["code"] != float64(common.CodeArgumentError) || fakeSingle.req != nil || fakeMulti.req != nil {
						t.Fatalf("invalid scope reached service or returned wrong response: %v", response)
					}
					return
				}
				if response["code"] != float64(common.CodeSuccess) {
					t.Fatalf("response=%v", response)
				}
				got := fakeMulti.req
				if single {
					got = fakeSingle.req.ToSearchDatasetsRequest("ds-1")
				}
				var want string
				if tt.scope != "" {
					if err := json.Unmarshal([]byte(tt.scope), &want); err != nil {
						t.Fatal(err)
					}
				}
				if got == nil || got.KnowledgeCompilationScope != want || got.IncludeCompiledChunks == nil || !*got.IncludeCompiledChunks {
					t.Fatalf("request=%#v want scope=%q and compilation enabled", got, want)
				}
			})
		}
	}
}

func TestDatasetsHandlerSearchDatasetsPropagatesServiceError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	fake := &fakeSearchDatasetsService{err: errors.New("boom")}
	h := &DatasetsHandler{searchDatasetsService: fake}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/datasets/search", strings.NewReader(`{"question":"hello","dataset_ids":["ds-1"]}`))
	req.Header.Set("Content-Type", "application/json")
	c, _ := gin.CreateTestContext(rec)
	c.Request = req
	c.Set("user", &entity.User{ID: "user-1"})

	h.SearchDatasets(c)

	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	body := decodeSearchResponse(t, rec)
	if body["code"] != float64(common.CodeDataError) || body["message"] != "boom" {
		t.Fatalf("response=%v want code=%d message=boom", body, common.CodeDataError)
	}
}

func TestDatasetsHandlerSearchDatasetsNormalizesPermissionError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	fake := &fakeSearchDatasetsService{err: permission.ErrPermissionDenied}
	h := &DatasetsHandler{searchDatasetsService: fake}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/datasets/search", strings.NewReader(`{"question":"hello","dataset_ids":["ds-1"]}`))
	req.Header.Set("Content-Type", "application/json")
	c, _ := gin.CreateTestContext(rec)
	c.Request = req
	c.Set("user", &entity.User{ID: "user-1"})

	h.SearchDatasets(c)

	body := decodeSearchResponse(t, rec)
	if body["code"] != float64(common.CodeForbidden) || body["message"] != "Permission denied" {
		t.Fatalf("response=%v want forbidden permission error", body)
	}
}

func decodeSearchResponse(t *testing.T, rec *httptest.ResponseRecorder) map[string]interface{} {
	t.Helper()
	if !json.Valid(rec.Body.Bytes()) {
		t.Fatalf("response is not valid json: %s", rec.Body.String())
	}
	var body map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal response: %v body=%s", err, rec.Body.String())
	}
	return body
}

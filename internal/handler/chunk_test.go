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
	"reflect"
	"strings"
	"testing"

	"ragflow/internal/common"
	"ragflow/internal/license"
	"ragflow/internal/permission"
	"ragflow/internal/service"

	"github.com/gin-gonic/gin"
)

// mockChunkSvc implements chunkSvcIface for testing ChunkHandler.
// Only the methods actually called by the test are set; others panic.
type mockChunkSvc struct {
	getFn            func(ctx context.Context, req *service.GetChunkRequest) (*service.GetChunkResponse, error)
	addChunkFn       func(ctx context.Context, req *service.AddChunkRequest) (*service.AddChunkResponse, error)
	listFn           func(ctx context.Context, req *service.ListChunksRequest) (*service.ListChunksResponse, error)
	switchChunksFn   func(ctx context.Context, datasetID, documentID string, availableInt int, chunkIDs []string) error
	updateChunkFn    func(ctx context.Context, req *service.UpdateChunkRequest) error
	precheckAddFn    func(ctx context.Context, req *service.AddChunkRequest) error
	precheckUpdateFn func(ctx context.Context, req *service.UpdateChunkRequest) error
	stopParsingFn    func(ctx context.Context, datasetID string, req service.StopParsingRequest) (*service.StopParsingResponse, common.ErrorCode, error)
	removeChunksFn   func(context.Context, *service.RemoveChunksRequest) (int64, error)
	parseFn          func(context.Context, string, *service.ParseFileRequest) (map[string]interface{}, common.ErrorCode, error)
}

type codedTestError struct {
	code common.ErrorCode
	msg  string
}

func (e codedTestError) Error() string {
	return e.msg
}

func (e codedTestError) Code() common.ErrorCode {
	return e.code
}

func (m *mockChunkSvc) Get(ctx context.Context, req *service.GetChunkRequest) (*service.GetChunkResponse, error) {
	if m.getFn != nil {
		return m.getFn(ctx, req)
	}
	panic("not implemented")
}
func (m *mockChunkSvc) List(ctx context.Context, req *service.ListChunksRequest) (*service.ListChunksResponse, error) {
	if m.listFn != nil {
		return m.listFn(ctx, req)
	}
	panic("not implemented")
}
func (m *mockChunkSvc) SwitchChunks(ctx context.Context, datasetID, documentID string, availableInt int, chunkIDs []string) error {
	if m.switchChunksFn != nil {
		return m.switchChunksFn(ctx, datasetID, documentID, availableInt, chunkIDs)
	}
	panic("not implemented")
}
func (m *mockChunkSvc) UpdateChunk(ctx context.Context, req *service.UpdateChunkRequest) error {
	if m.updateChunkFn != nil {
		return m.updateChunkFn(ctx, req)
	}
	panic("not implemented")
}
func (m *mockChunkSvc) RemoveChunks(ctx context.Context, req *service.RemoveChunksRequest) (int64, error) {
	if m.removeChunksFn != nil {
		return m.removeChunksFn(ctx, req)
	}
	panic("not implemented")
}
func (m *mockChunkSvc) PrecheckAddChunk(ctx context.Context, req *service.AddChunkRequest) error {
	if m.precheckAddFn != nil {
		return m.precheckAddFn(ctx, req)
	}
	return nil
}
func (m *mockChunkSvc) PrecheckUpdateChunk(ctx context.Context, req *service.UpdateChunkRequest) error {
	if m.precheckUpdateFn != nil {
		return m.precheckUpdateFn(ctx, req)
	}
	return nil
}

func TestChunkRemoveUsesRouteIDs(t *testing.T) {
	for _, tc := range []struct {
		name  string
		err   error
		code  int
		count int64
	}{
		{name: "success", code: 0, count: 1},
		{name: "nothing deleted", code: 0, count: 0},
		{name: "mismatched dataset", err: permission.ErrResourceNotFound, code: 404},
	} {
		t.Run(tc.name, func(t *testing.T) {
			called := false
			mock := &mockChunkSvc{removeChunksFn: func(ctx context.Context, req *service.RemoveChunksRequest) (int64, error) {
				called = true
				if req.DatasetID != "kb-1" || req.DocID != "doc-1" || permission.UserIDFromContext(ctx) != "user-1" {
					t.Fatalf("unexpected delete target: %#v, user %q", req, permission.UserIDFromContext(ctx))
				}
				if !reflect.DeepEqual(req.ChunkIDs, []string{"chunk-1"}) {
					t.Fatalf("unexpected chunk IDs: %v", req.ChunkIDs)
				}
				return tc.count, tc.err
			}}
			r, h := setupChunkHandlerWithUser("user-1", mock)
			r.DELETE("/api/v1/datasets/:dataset_id/documents/:document_id/chunks", h.RemoveChunks)
			request := httptest.NewRequest(http.MethodDelete, "/api/v1/datasets/kb-1/documents/doc-1/chunks",
				strings.NewReader(`{"dataset_id":"body-kb","doc_id":"body-doc","chunk_ids":["chunk-1"]}`))
			request.Header.Set("Content-Type", "application/json")
			response := httptest.NewRecorder()
			r.ServeHTTP(response, request)
			if !called {
				t.Fatal("delete service was not called")
			}
			var payload map[string]interface{}
			if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
				t.Fatal(err)
			}
			if response.Code != http.StatusOK || payload["code"] != float64(tc.code) {
				t.Fatalf("unexpected response: HTTP %d, %s", response.Code, response.Body.String())
			}
			if tc.err != nil && (payload["message"] != "Resource not found" || payload["data"] != nil) {
				t.Fatalf("unexpected resource error: %s", response.Body.String())
			}
			if tc.err == nil {
				data, ok := payload["data"].(map[string]interface{})
				if !ok || data["deleted_count"] != float64(tc.count) {
					t.Fatalf("unexpected deletion count: %s", response.Body.String())
				}
			}
		})
	}
}
func (m *mockChunkSvc) StopParsing(ctx context.Context, datasetID string, req service.StopParsingRequest) (*service.StopParsingResponse, common.ErrorCode, error) {
	if m.stopParsingFn != nil {
		return m.stopParsingFn(ctx, datasetID, req)
	}
	panic("not implemented")
}
func (m *mockChunkSvc) Parse(ctx context.Context, datasetID string, req *service.ParseFileRequest) (map[string]interface{}, common.ErrorCode, error) {
	if m.parseFn != nil {
		return m.parseFn(ctx, datasetID, req)
	}
	panic("not implemented")
}

func TestChunkHandlerParseFeatureDenied(t *testing.T) {
	mock := &mockChunkSvc{parseFn: func(_ context.Context, datasetID string, req *service.ParseFileRequest) (map[string]interface{}, common.ErrorCode, error) {
		if datasetID != "kb-1" || !reflect.DeepEqual(req.DocumentIDs, []string{"doc-1", "doc-2"}) {
			t.Fatalf("unexpected parse request: %s, %#v", datasetID, req)
		}
		return nil, common.CodeForbidden, license.ErrFeatureDisabled
	}}
	r, h := setupChunkHandlerWithUser("user-1", mock)
	r.POST("/api/v1/datasets/:dataset_id/chunks", h.Parse)
	request := httptest.NewRequest(http.MethodPost, "/api/v1/datasets/kb-1/chunks",
		strings.NewReader(`{"document_ids":["doc-1","doc-2"]}`))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	r.ServeHTTP(response, request)
	var payload map[string]interface{}
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if response.Code != http.StatusForbidden || payload["code"] != float64(common.CodeForbidden) ||
		payload["message"] != license.ErrFeatureDisabled.Error() || payload["data"] != nil {
		t.Fatalf("unexpected forbidden response: HTTP %d, %s", response.Code, response.Body.String())
	}
}
func (m *mockChunkSvc) AddChunk(ctx context.Context, req *service.AddChunkRequest) (*service.AddChunkResponse, error) {
	if m.addChunkFn != nil {
		return m.addChunkFn(ctx, req)
	}
	return &service.AddChunkResponse{Chunk: map[string]interface{}{"id": "chunk-1"}}, nil
}

func setupChunkStopParsingTest(userID string) (*gin.Engine, *mockChunkSvc) {
	mock := &mockChunkSvc{}
	h := &ChunkHandler{chunkService: mock, dispatchAsync: inlineChunkDispatch}
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Request = c.Request.WithContext(permission.WithIdentity(c.Request.Context(), userID, ""))
	})
	r.DELETE("/api/v1/datasets/:dataset_id/chunks", h.StopParsing)
	return r, mock
}

// inlineChunkDispatch is a test-only dispatcher: it runs the work on the
// calling goroutine so tests can assert service effects synchronously.
func inlineChunkDispatch(ctx context.Context, work func(context.Context)) { work(ctx) }

func setupChunkHandlerWithUser(userID string, mock *mockChunkSvc) (*gin.Engine, *ChunkHandler) {
	h := &ChunkHandler{chunkService: mock, dispatchAsync: inlineChunkDispatch}
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Request = c.Request.WithContext(permission.WithIdentity(c.Request.Context(), userID, ""))
	})
	return r, h
}

func TestChunkHandlerListChunksMapsPathAndQuery(t *testing.T) {
	setupDocumentPermissionDB(t, true)
	mock := &mockChunkSvc{}
	r, h := setupChunkHandlerWithUser("user-1", mock)
	r.GET("/api/v1/datasets/:dataset_id/documents/:document_id/chunks", h.ListChunks)

	mock.listFn = func(ctx context.Context, req *service.ListChunksRequest) (*service.ListChunksResponse, error) {
		if permission.UserIDFromContext(ctx) != "user-1" {
			t.Fatalf("context userID = %q, want user-1", permission.UserIDFromContext(ctx))
		}
		if req.DatasetID != "kb-owner" || req.DocID != "doc-1" {
			t.Fatalf("req ids = %q/%q, want kb-owner/doc-1", req.DatasetID, req.DocID)
		}
		if req.Page == nil || *req.Page != 2 {
			t.Fatalf("page = %v, want 2", req.Page)
		}
		if req.Size == nil || *req.Size != 5 {
			t.Fatalf("size = %v, want 5", req.Size)
		}
		if req.Keywords != "AI" {
			t.Fatalf("keywords = %q, want AI", req.Keywords)
		}
		if !reflect.DeepEqual(req.ChunkIDs, []string{"chunk-1", "chunk-2", "chunk-3"}) {
			t.Fatalf("chunk_ids = %#v, want %#v", req.ChunkIDs, []string{"chunk-1", "chunk-2", "chunk-3"})
		}
		// Passed through as typed; the service lowercases it.
		if req.ChunkIDPrefix != "ABCD" {
			t.Fatalf("chunk_id_prefix = %q, want ABCD", req.ChunkIDPrefix)
		}
		if req.AvailableInt == nil || *req.AvailableInt != 1 {
			t.Fatalf("available_int = %v, want 1", req.AvailableInt)
		}
		return &service.ListChunksResponse{
			Total: 1,
			Chunks: []map[string]interface{}{
				{"id": "chunk-1"},
			},
			Doc: map[string]interface{}{"id": "doc-1"},
		}, nil
	}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/datasets/kb-owner/documents/doc-1/chunks?page=2&page_size=5&keywords=AI&available=true&chunk_ids=chunk-1&chunk_ids=chunk-2%2Cchunk-3&chunk_ids=chunk-1&chunk_id_prefix=ABCD", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
	var body map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("invalid JSON response: %v", err)
	}
	if body["message"] != "success" {
		t.Fatalf("message = %v, want success", body["message"])
	}
}

// An unusable prefix is forwarded as one string: a second value is not a
// parameter error, it simply matches nothing.
func TestChunkHandlerListChunksForwardsUnusableChunkIDPrefix(t *testing.T) {
	tooLong := "0123456789abcdef0"
	cases := []struct{ name, query, want string }{
		{"not an id", "chunk_id_prefix=not-an-id", "not-an-id"},
		{"over-long", "chunk_id_prefix=" + tooLong, tooLong},
		{"repeated parameter", "chunk_id_prefix=6877&chunk_id_prefix=abcd", "6877,abcd"},
		{"comma separated", "chunk_id_prefix=6877,abcd", "6877,abcd"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mock := &mockChunkSvc{}
			r, h := setupChunkHandlerWithUser("user-1", mock)
			r.GET("/api/v1/datasets/:dataset_id/documents/:document_id/chunks", h.ListChunks)

			var forwarded string
			mock.listFn = func(ctx context.Context, req *service.ListChunksRequest) (*service.ListChunksResponse, error) {
				forwarded = req.ChunkIDPrefix
				return &service.ListChunksResponse{Chunks: []map[string]interface{}{}}, nil
			}

			req := httptest.NewRequest(http.MethodGet, "/api/v1/datasets/kb-1/documents/doc-1/chunks?"+tc.query, nil)
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)

			if w.Code != http.StatusOK {
				t.Fatalf("status = %d, body = %s, want 200", w.Code, w.Body.String())
			}
			if forwarded != tc.want {
				t.Fatalf("chunk_id_prefix = %q, want %q", forwarded, tc.want)
			}
		})
	}
}

// An empty value is no filter rather than an error: the box may send one before
// anything usable is typed.
func TestChunkHandlerListChunksIgnoresEmptyChunkIDPrefix(t *testing.T) {
	mock := &mockChunkSvc{}
	r, h := setupChunkHandlerWithUser("user-1", mock)
	r.GET("/api/v1/datasets/:dataset_id/documents/:document_id/chunks", h.ListChunks)

	called := false
	mock.listFn = func(ctx context.Context, req *service.ListChunksRequest) (*service.ListChunksResponse, error) {
		called = true
		if req.ChunkIDPrefix != "" {
			t.Fatalf("chunk_id_prefix = %q, want empty", req.ChunkIDPrefix)
		}
		return &service.ListChunksResponse{Chunks: []map[string]interface{}{}}, nil
	}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/datasets/kb-1/documents/doc-1/chunks?chunk_id_prefix=", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s, want 200", w.Code, w.Body.String())
	}
	if !called {
		t.Fatal("an empty prefix must still list the chunks")
	}
}

func TestChunkHandlerListChunksMapsAvailableFalse(t *testing.T) {
	mock := &mockChunkSvc{}
	r, h := setupChunkHandlerWithUser("user-1", mock)
	r.GET("/api/v1/datasets/:dataset_id/documents/:document_id/chunks", h.ListChunks)

	mock.listFn = func(ctx context.Context, req *service.ListChunksRequest) (*service.ListChunksResponse, error) {
		if permission.UserIDFromContext(ctx) != "user-1" {
			t.Fatalf("context userID = %q, want user-1", permission.UserIDFromContext(ctx))
		}
		if req.AvailableInt == nil || *req.AvailableInt != 0 {
			t.Fatalf("available_int = %v, want 0", req.AvailableInt)
		}
		return &service.ListChunksResponse{
			Total:  0,
			Chunks: []map[string]interface{}{},
			Doc:    map[string]interface{}{"id": "doc-1"},
		}, nil
	}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/datasets/kb-1/documents/doc-1/chunks?available=false", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
}

func TestChunkHandlerSwitchChunksCallsService(t *testing.T) {
	mock := &mockChunkSvc{}
	r, h := setupChunkHandlerWithUser("user-1", mock)
	r.PATCH("/api/v1/datasets/:dataset_id/documents/:document_id/chunks", h.SwitchChunks)

	mock.switchChunksFn = func(ctx context.Context, datasetID, documentID string, availableInt int, chunkIDs []string) error {
		if permission.UserIDFromContext(ctx) != "user-1" || datasetID != "kb-1" || documentID != "doc-1" {
			t.Fatalf("identity and ids = %q/%q/%q, want user-1/kb-1/doc-1", permission.UserIDFromContext(ctx), datasetID, documentID)
		}
		if availableInt != 0 {
			t.Fatalf("availableInt = %d, want 0", availableInt)
		}
		if !reflect.DeepEqual(chunkIDs, []string{"chunk-1", "chunk-2"}) {
			t.Fatalf("chunkIDs = %#v", chunkIDs)
		}
		return nil
	}

	body := `{"chunk_ids":["chunk-1","chunk-2"],"available":false}`
	req := httptest.NewRequest(http.MethodPatch, "/api/v1/datasets/kb-1/documents/doc-1/chunks", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
	var res map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		t.Fatalf("invalid JSON response: %v", err)
	}
	if res["code"] != float64(common.CodeSuccess) {
		t.Fatalf("expected success, got %v", res)
	}
	if data, exists := res["data"]; exists {
		t.Fatalf("data must be omitted, got %v", data)
	}
}

func TestChunkHandlerSwitchChunksRejectsMissingChunkIDs(t *testing.T) {
	mock := &mockChunkSvc{}
	r, h := setupChunkHandlerWithUser("user-1", mock)
	r.PATCH("/api/v1/datasets/:dataset_id/documents/:document_id/chunks", h.SwitchChunks)

	req := httptest.NewRequest(http.MethodPatch, "/api/v1/datasets/kb-1/documents/doc-1/chunks", strings.NewReader(`{"available":true}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
}

func TestChunkHandlerUpdateChunkUsesPathIDs(t *testing.T) {
	mock := &mockChunkSvc{}
	r, h := setupChunkHandlerWithUser("user-1", mock)
	r.PATCH("/api/v1/datasets/:dataset_id/documents/:document_id/chunks/:chunk_id", h.UpdateChunk)

	mock.updateChunkFn = func(ctx context.Context, req *service.UpdateChunkRequest) error {
		if permission.UserIDFromContext(ctx) != "user-1" {
			t.Fatalf("context userID = %q, want user-1", permission.UserIDFromContext(ctx))
		}
		if req.DatasetID != "kb-1" || req.DocumentID != "doc-1" || req.ChunkID != "chunk-1" {
			t.Fatalf("ids = %q/%q/%q, want kb-1/doc-1/chunk-1", req.DatasetID, req.DocumentID, req.ChunkID)
		}
		if req.Content == nil || *req.Content != "updated" {
			t.Fatalf("content = %v, want updated", req.Content)
		}
		return nil
	}

	req := httptest.NewRequest(http.MethodPatch, "/api/v1/datasets/kb-1/documents/doc-1/chunks/chunk-1", strings.NewReader(`{"content":"updated"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
}

func TestChunkHandlerUpdateChunkServiceErrorStillReturnsProcessing(t *testing.T) {
	mock := &mockChunkSvc{}
	r, h := setupChunkHandlerWithUser("user-1", mock)
	r.PATCH("/api/v1/datasets/:dataset_id/documents/:document_id/chunks/:chunk_id", h.UpdateChunk)

	called := false
	mock.updateChunkFn = func(ctx context.Context, req *service.UpdateChunkRequest) error {
		called = true
		return codedTestError{code: common.CodeArgumentError, msg: "`tag_feas` values must be finite numbers greater than 0"}
	}

	req := httptest.NewRequest(http.MethodPatch, "/api/v1/datasets/kb-1/documents/doc-1/chunks/chunk-1", strings.NewReader(`{"tag_feas":{"tag":0}}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	// Service errors are logged in the background and no longer propagated to
	// the caller; the request is acknowledged as "processing".
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
	if !called {
		t.Fatal("service was not dispatched")
	}
	var resp map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if msg, _ := resp["message"].(string); msg != "Processing, please check the chunk content later" {
		t.Fatalf("message = %q, want neutral processing message", msg)
	}
}

func TestChunkHandlerUpdateChunkForwardsImageFields(t *testing.T) {
	mock := &mockChunkSvc{}
	r, h := setupChunkHandlerWithUser("user-1", mock)
	r.PATCH("/api/v1/datasets/:dataset_id/documents/:document_id/chunks/:chunk_id", h.UpdateChunk)

	mock.updateChunkFn = func(ctx context.Context, req *service.UpdateChunkRequest) error {
		if req.ImageBase64 == nil || *req.ImageBase64 != "aGVsbG8=" {
			t.Fatalf("image_base64 = %v, want aGVsbG8=", req.ImageBase64)
		}
		if req.ImageUpdateMode == nil || *req.ImageUpdateMode != "replace" {
			t.Fatalf("image_update_mode = %v, want replace", req.ImageUpdateMode)
		}
		return nil
	}

	req := httptest.NewRequest(http.MethodPatch, "/api/v1/datasets/kb-1/documents/doc-1/chunks/chunk-1",
		strings.NewReader(`{"content":"updated","image_base64":"aGVsbG8=","image_update_mode":"replace"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
}

func TestChunkHandlerUpdateChunkRejectsNonStringImageFields(t *testing.T) {
	cases := []struct {
		name string
		body string
		want string
	}{
		{"image_base64 as number", `{"image_base64":123}`, "`image_base64` must be a non-empty string"},
		{"image_base64 as null", `{"image_base64":null}`, "`image_base64` must be a non-empty string"},
		{"image_update_mode as number", `{"image_update_mode":5}`, "`image_update_mode` must be a string"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mock := &mockChunkSvc{}
			r, h := setupChunkHandlerWithUser("user-1", mock)
			r.PATCH("/api/v1/datasets/:dataset_id/documents/:document_id/chunks/:chunk_id", h.UpdateChunk)

			mock.updateChunkFn = func(context.Context, *service.UpdateChunkRequest) error {
				t.Fatal("service must not be called for a malformed image field")
				return nil
			}

			req := httptest.NewRequest(http.MethodPatch, "/api/v1/datasets/kb-1/documents/doc-1/chunks/chunk-1", strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)

			if w.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
			}
			var resp map[string]interface{}
			if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
				t.Fatalf("decode response: %v", err)
			}
			message, _ := resp["message"].(string)
			if message != tc.want {
				t.Fatalf("message = %q, want %q", message, tc.want)
			}
			// Python answers the image paths with DATA_ERROR (102).
			if resp["code"] != float64(common.CodeDataError) {
				t.Fatalf("code = %v, want %d", resp["code"], common.CodeDataError)
			}
		})
	}
}

func TestChunkHandlerUpdateChunkForwardsTagKwd(t *testing.T) {
	tests := []struct {
		name string
		body string
		want []string
	}{
		{"tags", `{"tag_kwd":["alpha","beta"]}`, []string{"alpha", "beta"}},
		{"empty list clears tags", `{"tag_kwd":[]}`, []string{}},
		{"absent", `{"content":"updated"}`, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			mock := &mockChunkSvc{}
			r, h := setupChunkHandlerWithUser("user-1", mock)
			r.PATCH("/api/v1/datasets/:dataset_id/documents/:document_id/chunks/:chunk_id", h.UpdateChunk)

			called := false
			mock.updateChunkFn = func(ctx context.Context, req *service.UpdateChunkRequest) error {
				called = true
				if !reflect.DeepEqual(req.TagKwd, tc.want) {
					t.Fatalf("tag_kwd = %#v, want %#v", req.TagKwd, tc.want)
				}
				return nil
			}

			req := httptest.NewRequest(http.MethodPatch, "/api/v1/datasets/kb-1/documents/doc-1/chunks/chunk-1", strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)

			if w.Code != http.StatusOK {
				t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
			}
			if !called {
				t.Fatal("service was not called")
			}
		})
	}
}

func TestChunkHandlerUpdateChunkRejectsInvalidTagKwd(t *testing.T) {
	cases := []struct {
		name string
		body string
		want string
	}{
		{"string", `{"tag_kwd":"alpha"}`, "`tag_kwd` is required to be a list"},
		{"object", `{"tag_kwd":{}}`, "`tag_kwd` is required to be a list"},
		{"non-string item", `{"tag_kwd":["alpha",1]}`, "`tag_kwd` must be a list of strings"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mock := &mockChunkSvc{}
			r, h := setupChunkHandlerWithUser("user-1", mock)
			r.PATCH("/api/v1/datasets/:dataset_id/documents/:document_id/chunks/:chunk_id", h.UpdateChunk)

			mock.updateChunkFn = func(context.Context, *service.UpdateChunkRequest) error {
				t.Fatal("service must not be called for a malformed tag_kwd")
				return nil
			}

			req := httptest.NewRequest(http.MethodPatch, "/api/v1/datasets/kb-1/documents/doc-1/chunks/chunk-1", strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)

			if w.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
			}
			var resp map[string]interface{}
			if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
				t.Fatalf("decode response: %v", err)
			}
			if resp["message"] != tc.want {
				t.Fatalf("message = %v, want %q", resp["message"], tc.want)
			}
			if resp["code"] != float64(common.CodeDataError) {
				t.Fatalf("code = %v, want %d", resp["code"], common.CodeDataError)
			}
		})
	}
}

func TestChunkHandlerUpdateChunkStillRejectsUnknownFields(t *testing.T) {
	mock := &mockChunkSvc{}
	r, h := setupChunkHandlerWithUser("user-1", mock)
	r.PATCH("/api/v1/datasets/:dataset_id/documents/:document_id/chunks/:chunk_id", h.UpdateChunk)

	mock.updateChunkFn = func(context.Context, *service.UpdateChunkRequest) error {
		t.Fatal("service must not be called for an unsupported field")
		return nil
	}

	req := httptest.NewRequest(http.MethodPatch, "/api/v1/datasets/kb-1/documents/doc-1/chunks/chunk-1", strings.NewReader(`{"doc_type_kwd":"image"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
	var resp map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	message, _ := resp["message"].(string)
	for _, field := range []string{"image_base64", "image_update_mode", "tag_kwd"} {
		if !strings.Contains(message, field) {
			t.Fatalf("message = %q, want it to list %s as updatable", message, field)
		}
	}
}

func TestChunkStopParsing_Success(t *testing.T) {
	r, mock := setupChunkStopParsingTest("user1")
	mock.stopParsingFn = func(ctx context.Context, datasetID string, req service.StopParsingRequest) (*service.StopParsingResponse, common.ErrorCode, error) {
		if permission.UserIDFromContext(ctx) != "user1" {
			t.Fatalf("expected user1, got %q", permission.UserIDFromContext(ctx))
		}
		if datasetID != "kb1" {
			t.Fatalf("expected kb1, got %q", datasetID)
		}
		if len(req.DocumentIDs) != 2 || req.DocumentIDs[0] != "doc1" || req.DocumentIDs[1] != "doc2" {
			t.Fatalf("unexpected document IDs: %#v", req.DocumentIDs)
		}
		return nil, common.CodeSuccess, nil
	}

	w := httptest.NewRecorder()
	req, _ := http.NewRequest("DELETE", "/api/v1/datasets/kb1/chunks", strings.NewReader(`{"document_ids":["doc1","doc2"]}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var resp map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp["code"] != float64(common.CodeSuccess) {
		t.Fatalf("expected code 0, got %v: %s", resp["code"], w.Body.String())
	}
	if resp["message"] != "success" {
		t.Fatalf("expected success message, got %v", resp["message"])
	}
}

func TestChunkStopParsingRouteRequiresDocumentIDs(t *testing.T) {
	r, mock := setupChunkStopParsingTest("user1")
	mock.stopParsingFn = func(ctx context.Context, datasetID string, req service.StopParsingRequest) (*service.StopParsingResponse, common.ErrorCode, error) {
		t.Fatal("service should not be called when document_ids is missing")
		return nil, common.CodeSuccess, nil
	}

	w := httptest.NewRecorder()
	req, _ := http.NewRequest("DELETE", "/api/v1/datasets/kb1/chunks", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var resp map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp["code"] != float64(common.CodeDataError) {
		t.Fatalf("expected data error, got %v: %s", resp["code"], w.Body.String())
	}
	if resp["message"] != "`document_ids` is required" {
		t.Fatalf("unexpected message: %v", resp["message"])
	}
}

func TestChunkStopParsing_InvalidStateOmitsData(t *testing.T) {
	r, mock := setupChunkStopParsingTest("user1")
	mock.stopParsingFn = func(ctx context.Context, datasetID string, req service.StopParsingRequest) (*service.StopParsingResponse, common.ErrorCode, error) {
		return &service.StopParsingResponse{
			Data: map[string]interface{}{"error_code": "DOC_STOP_PARSING_INVALID_STATE"},
		}, common.CodeDataError, errors.New("can't stop parsing document that has not started or already completed")
	}

	w := httptest.NewRecorder()
	req, _ := http.NewRequest("DELETE", "/api/v1/datasets/kb1/chunks", strings.NewReader(`{"document_ids":["doc1"]}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var resp map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp["code"] != float64(common.CodeDataError) {
		t.Fatalf("expected data error, got %v: %s", resp["code"], w.Body.String())
	}
	if _, ok := resp["data"]; ok {
		t.Fatalf("error response must omit data: %v", resp)
	}
	if resp["message"] != "can't stop parsing document that has not started or already completed" {
		t.Fatalf("unexpected message: %v", resp["message"])
	}
}

type addChunkTestError struct {
	code common.ErrorCode
	msg  string
}

func (e addChunkTestError) Error() string          { return e.msg }
func (e addChunkTestError) Code() common.ErrorCode { return e.code }

func TestChunkHandlerAddChunkSuccess(t *testing.T) {
	mock := &mockChunkSvc{
		addChunkFn: func(ctx context.Context, req *service.AddChunkRequest) (*service.AddChunkResponse, error) {
			if permission.UserIDFromContext(ctx) != "user1" {
				t.Fatalf("context userID = %q, want user1", permission.UserIDFromContext(ctx))
			}
			if req.DatasetID != "kb1" || req.DocumentID != "doc1" || req.Content != "chunk body" {
				t.Fatalf("unexpected request: %#v", req)
			}
			return &service.AddChunkResponse{Chunk: map[string]interface{}{"id": "chunk-1", "content": req.Content}}, nil
		},
	}

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Request = c.Request.WithContext(permission.WithIdentity(c.Request.Context(), "user1", ""))
	})
	h := &ChunkHandler{chunkService: mock, dispatchAsync: inlineChunkDispatch}
	r.POST("/api/v1/datasets/:dataset_id/documents/:document_id/chunks", h.AddChunk)

	w := httptest.NewRecorder()
	req, _ := http.NewRequest("POST", "/api/v1/datasets/kb1/documents/doc1/chunks", strings.NewReader(`{"content":"chunk body"}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var resp map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp["code"] != float64(common.CodeSuccess) {
		t.Fatalf("expected success code, got %v", resp["code"])
	}
	data, _ := resp["data"].(map[string]any)
	chunk, _ := data["chunk"].(map[string]any)
	for _, field := range []string{"important_keywords", "tag_kwd", "questions"} {
		if !reflect.DeepEqual(chunk[field], []any{}) {
			t.Errorf("expected data.chunk.%s to be an empty array, got %s", field, w.Body.String())
		}
	}
}

func TestChunkHandlerAddChunkPathIDsOverrideBody(t *testing.T) {
	mock := &mockChunkSvc{
		addChunkFn: func(ctx context.Context, req *service.AddChunkRequest) (*service.AddChunkResponse, error) {
			if req.DatasetID != "kb1" || req.DocumentID != "doc1" {
				t.Fatalf("path IDs were not preserved: %#v", req)
			}
			if req.Content != "chunk body" {
				t.Fatalf("unexpected content: %#v", req)
			}
			return &service.AddChunkResponse{Chunk: map[string]interface{}{"id": "chunk-1"}}, nil
		},
	}

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Request = c.Request.WithContext(permission.WithIdentity(c.Request.Context(), "user1", ""))
	})
	h := &ChunkHandler{chunkService: mock, dispatchAsync: inlineChunkDispatch}
	r.POST("/api/v1/datasets/:dataset_id/documents/:document_id/chunks", h.AddChunk)

	w := httptest.NewRecorder()
	req, _ := http.NewRequest("POST", "/api/v1/datasets/kb1/documents/doc1/chunks", strings.NewReader(`{"dataset_id":"evil-kb","document_id":"evil-doc","content":"chunk body"}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
}

func TestChunkHandlerAddChunkCodedErrorStillReturnsProcessing(t *testing.T) {
	called := false
	mock := &mockChunkSvc{
		addChunkFn: func(ctx context.Context, req *service.AddChunkRequest) (*service.AddChunkResponse, error) {
			called = true
			return nil, addChunkTestError{code: common.CodeDataError, msg: "`content` is required"}
		},
	}

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Request = c.Request.WithContext(permission.WithIdentity(c.Request.Context(), "user1", ""))
	})
	h := &ChunkHandler{chunkService: mock, dispatchAsync: inlineChunkDispatch}
	r.POST("/api/v1/datasets/:dataset_id/documents/:document_id/chunks", h.AddChunk)

	w := httptest.NewRecorder()
	req, _ := http.NewRequest("POST", "/api/v1/datasets/kb1/documents/doc1/chunks", strings.NewReader(`{"content":" "}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if !called {
		t.Fatal("service was not dispatched")
	}
	var resp map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if msg, _ := resp["message"].(string); msg != "Processing, please check the chunk content later" {
		t.Fatalf("message = %q, want neutral processing message", msg)
	}
}

func TestChunkHandlerAddChunkValidatesListFields(t *testing.T) {
	tests := []struct {
		name    string
		body    string
		wantMsg string
	}{
		{
			name:    "important keywords type",
			body:    `{"content":"chunk body","important_keywords":{}}`,
			wantMsg: "`important_keywords` is required to be a list",
		},
		{
			name:    "tag_kwd null",
			body:    `{"content":"chunk body","tag_kwd":null}`,
			wantMsg: "`tag_kwd` is required to be a list",
		},
		{
			name:    "tag_kwd type",
			body:    `{"content":"chunk body","tag_kwd":{}}`,
			wantMsg: "`tag_kwd` is required to be a list",
		},
		{
			name:    "tag_kwd element type",
			body:    `{"content":"chunk body","tag_kwd":["ok",42]}`,
			wantMsg: "`tag_kwd` must be a list of strings",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mock := &mockChunkSvc{
				addChunkFn: func(ctx context.Context, req *service.AddChunkRequest) (*service.AddChunkResponse, error) {
					t.Fatal("service should not be called for invalid request")
					return nil, nil
				},
			}
			gin.SetMode(gin.TestMode)
			r := gin.New()
			r.Use(func(c *gin.Context) {
				c.Request = c.Request.WithContext(permission.WithIdentity(c.Request.Context(), "user1", ""))
			})
			h := &ChunkHandler{chunkService: mock, dispatchAsync: inlineChunkDispatch}
			r.POST("/api/v1/datasets/:dataset_id/documents/:document_id/chunks", h.AddChunk)

			w := httptest.NewRecorder()
			req, _ := http.NewRequest("POST", "/api/v1/datasets/kb1/documents/doc1/chunks", strings.NewReader(tt.body))
			req.Header.Set("Content-Type", "application/json")
			r.ServeHTTP(w, req)

			var resp map[string]interface{}
			if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
				t.Fatal(err)
			}
			if resp["message"] != tt.wantMsg {
				t.Fatalf("message = %v, want %q", resp["message"], tt.wantMsg)
			}
		})
	}
}

// TestChunkHandlerAddChunkForwardsTagKwd pins the Go/Python parity contract
// that callers can attach a tag list at write time and the field survives on
// the service-side AddChunkRequest. Issue #20138 documented that the Go path
// was silently dropping the field while the Python chunk API accepted it.
func TestChunkHandlerAddChunkForwardsTagKwd(t *testing.T) {
	cases := []struct {
		name    string
		body    string
		wantTag []string
		wantNil bool
	}{
		{
			name:    "tag_kwd omitted",
			body:    `{"content":"chunk body"}`,
			wantNil: true,
		},
		{
			name:    "tag_kwd explicit empty list",
			body:    `{"content":"chunk body","tag_kwd":[]}`,
			wantTag: []string{},
		},
		{
			name:    "tag_kwd with values",
			body:    `{"content":"chunk body","tag_kwd":["alpha","beta"]}`,
			wantTag: []string{"alpha", "beta"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var got *service.AddChunkRequest
			mock := &mockChunkSvc{
				addChunkFn: func(ctx context.Context, req *service.AddChunkRequest) (*service.AddChunkResponse, error) {
					got = req
					return &service.AddChunkResponse{Chunk: map[string]interface{}{"id": "chunk-1"}}, nil
				},
			}
			gin.SetMode(gin.TestMode)
			r := gin.New()
			r.Use(func(c *gin.Context) {
				c.Request = c.Request.WithContext(permission.WithIdentity(c.Request.Context(), "user1", ""))
			})
			h := &ChunkHandler{chunkService: mock, dispatchAsync: inlineChunkDispatch}
			r.POST("/api/v1/datasets/:dataset_id/documents/:document_id/chunks", h.AddChunk)

			w := httptest.NewRecorder()
			req, _ := http.NewRequest("POST", "/api/v1/datasets/kb1/documents/doc1/chunks", strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			r.ServeHTTP(w, req)

			if w.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200; body = %s", w.Code, w.Body.String())
			}
			if got == nil {
				t.Fatal("service was not called")
			}
			if tc.wantNil {
				if got.TagKwd != nil {
					t.Fatalf("TagKwd = %v, want nil", got.TagKwd)
				}
				return
			}
			if !reflect.DeepEqual(got.TagKwd, tc.wantTag) {
				t.Fatalf("TagKwd = %v, want %v", got.TagKwd, tc.wantTag)
			}
		})
	}
}

func TestChunkHandlerAddChunkServerErrorStillReturnsProcessing(t *testing.T) {
	called := false
	mock := &mockChunkSvc{
		addChunkFn: func(ctx context.Context, req *service.AddChunkRequest) (*service.AddChunkResponse, error) {
			called = true
			return nil, addChunkTestError{code: common.CodeServerError, msg: "encode chunk embedding: connection refused"}
		},
	}

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Request = c.Request.WithContext(permission.WithIdentity(c.Request.Context(), "user1", ""))
	})
	h := &ChunkHandler{chunkService: mock, dispatchAsync: inlineChunkDispatch}
	r.POST("/api/v1/datasets/:dataset_id/documents/:document_id/chunks", h.AddChunk)

	w := httptest.NewRecorder()
	req, _ := http.NewRequest("POST", "/api/v1/datasets/kb1/documents/doc1/chunks", strings.NewReader(`{"content":"chunk body"}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)

	if !called {
		t.Fatal("service was not dispatched")
	}
	var resp map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if msg, _ := resp["message"].(string); msg != "Processing, please check the chunk content later" {
		t.Fatalf("message = %v, want neutral processing message", msg)
	}
}

func TestChunkHandlerUpdateChunkForwardsExpectedVersion(t *testing.T) {
	mock := &mockChunkSvc{}
	r, h := setupChunkHandlerWithUser("user-1", mock)
	r.PATCH("/api/v1/datasets/:dataset_id/documents/:document_id/chunks/:chunk_id", h.UpdateChunk)

	mock.updateChunkFn = func(ctx context.Context, req *service.UpdateChunkRequest) error {
		if req.ExpectedVersion == nil || *req.ExpectedVersion != 2 {
			t.Fatalf("expected_version = %v, want 2", req.ExpectedVersion)
		}
		return nil
	}

	req := httptest.NewRequest(http.MethodPatch, "/api/v1/datasets/kb-1/documents/doc-1/chunks/chunk-1", strings.NewReader(`{"content":"updated","expected_version":2}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
}

func TestChunkHandlerUpdateChunkRejectsMalformedExpectedVersion(t *testing.T) {
	mock := &mockChunkSvc{}
	r, h := setupChunkHandlerWithUser("user-1", mock)
	r.PATCH("/api/v1/datasets/:dataset_id/documents/:document_id/chunks/:chunk_id", h.UpdateChunk)

	mock.updateChunkFn = func(ctx context.Context, req *service.UpdateChunkRequest) error {
		t.Fatal("service must not be called for a malformed lock token")
		return nil
	}

	for _, body := range []string{`{"expected_version":"2"}`, `{"expected_version":-1}`, `{"expected_version":1.5}`} {
		req := httptest.NewRequest(http.MethodPatch, "/api/v1/datasets/kb-1/documents/doc-1/chunks/chunk-1", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("%s: status = %d, want 400 (%s)", body, w.Code, w.Body.String())
		}
	}
}

func TestChunkHandlerUpdateChunkConflictStillReturnsProcessing(t *testing.T) {
	mock := &mockChunkSvc{}
	r, h := setupChunkHandlerWithUser("user-1", mock)
	r.PATCH("/api/v1/datasets/:dataset_id/documents/:document_id/chunks/:chunk_id", h.UpdateChunk)

	called := false
	mock.updateChunkFn = func(ctx context.Context, req *service.UpdateChunkRequest) error {
		called = true
		return codedTestError{code: common.CodeConflict, msg: "Chunk was edited by someone else; reload the chunk and retry"}
	}

	req := httptest.NewRequest(http.MethodPatch, "/api/v1/datasets/kb-1/documents/doc-1/chunks/chunk-1", strings.NewReader(`{"content":"updated","expected_version":1}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	// A version conflict is detected in the background service call; the HTTP
	// response is already acknowledged as "processing".
	if !called {
		t.Fatal("service was not dispatched")
	}
	var resp map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if msg, _ := resp["message"].(string); msg != "Processing, please check the chunk content later" {
		t.Fatalf("message = %q, want neutral processing message", msg)
	}
}

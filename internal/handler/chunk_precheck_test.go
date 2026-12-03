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
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"ragflow/internal/common"
	"ragflow/internal/permission"
	"ragflow/internal/service"

	"github.com/gin-gonic/gin"
)

// TestAddChunkSyncValidationFailure verifies that a precheck failure is
// returned synchronously with its coded error, and NO background work is
// dispatched. This pins the E2E contract (blank content -> code 102, invalid
// dataset -> 404) that async dispatch otherwise breaks.
func TestAddChunkSyncValidationFailure(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		name     string
		code     common.ErrorCode
		message  string
		wantHTTP int
	}{
		{name: "blank content", code: common.CodeDataError, message: "`content` is required"},
		{name: "missing dataset", code: common.CodeNotFound, message: "Resource not found"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dispatched := false
			mock := &mockChunkSvc{
				precheckAddFn: func(context.Context, *service.AddChunkRequest) error {
					return codedTestError{code: tc.code, msg: tc.message}
				},
				addChunkFn: func(context.Context, *service.AddChunkRequest) (*service.AddChunkResponse, error) {
					t.Fatal("AddChunk must not run when precheck fails")
					return nil, nil
				},
			}
			h := &ChunkHandler{
				chunkService: mock,
				dispatchAsync: func(_ context.Context, work func(context.Context)) {
					dispatched = true
					work(context.Background())
				},
			}
			r := gin.New()
			r.Use(func(c *gin.Context) {
				c.Request = c.Request.WithContext(permission.WithIdentity(c.Request.Context(), "user1", ""))
			})
			r.POST("/datasets/:dataset_id/documents/:document_id/chunks", h.AddChunk)
			w := httptest.NewRecorder()
			r.ServeHTTP(w, httptest.NewRequest(http.MethodPost,
				"/datasets/kb1/documents/doc1/chunks", strings.NewReader(`{"content":""}`)))

			if dispatched {
				t.Fatal("background work dispatched despite precheck failure")
			}
			var resp map[string]interface{}
			if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
				t.Fatal(err)
			}
			if got := resp["code"]; got != float64(tc.code) {
				t.Fatalf("code = %v, want %d; body: %s", got, tc.code, w.Body.String())
			}
			if msg, _ := resp["message"].(string); !strings.Contains(msg, tc.message) {
				t.Fatalf("message = %q, want contains %q", msg, tc.message)
			}
		})
	}
}

// TestUpdateChunkSyncValidationFailure mirrors the above for PATCH.
func TestUpdateChunkSyncValidationFailure(t *testing.T) {
	gin.SetMode(gin.TestMode)
	dispatched := false
	mock := &mockChunkSvc{
		precheckUpdateFn: func(context.Context, *service.UpdateChunkRequest) error {
			return codedTestError{code: common.CodeDataError, msg: "`content` is required"}
		},
		updateChunkFn: func(context.Context, *service.UpdateChunkRequest) error {
			t.Fatal("UpdateChunk must not run when precheck fails")
			return nil
		},
	}
	h := &ChunkHandler{
		chunkService: mock,
		dispatchAsync: func(_ context.Context, work func(context.Context)) {
			dispatched = true
			work(context.Background())
		},
	}
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Request = c.Request.WithContext(permission.WithIdentity(c.Request.Context(), "user1", ""))
	})
	r.PATCH("/datasets/:dataset_id/documents/:document_id/chunks/:chunk_id", h.UpdateChunk)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPatch,
		"/datasets/kb1/documents/doc1/chunks/c1", strings.NewReader(`{"content":""}`)))

	if dispatched {
		t.Fatal("background work dispatched despite precheck failure")
	}
	var resp map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if got := resp["code"]; got != float64(common.CodeDataError) {
		t.Fatalf("code = %v, want %d; body: %s", got, common.CodeDataError, w.Body.String())
	}
}

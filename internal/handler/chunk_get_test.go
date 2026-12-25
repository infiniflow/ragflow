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
	"testing"

	"ragflow/internal/common"
	"ragflow/internal/service"
)

// TestChunkHandlerGetMapsCodedNotFound pins the handler contract: a chunk that
// is not visible to the route carries application code 404, not 500. The old
// blanket HTTP 500 made a normal "not visible yet" look like a server fault to
// both the UI and API clients.
//
// Adversarial companion (TestChunkHandlerGetKeepsUncodedErrorAsServerError)
// below verifies an uncoded error is NOT accidentally reclassified — the fix
// must only narrow the coded not-found case, not downgrade real failures.
func TestChunkHandlerGetMapsCodedNotFound(t *testing.T) {
	mock := &mockChunkSvc{
		getFn: func(context.Context, *service.GetChunkRequest) (*service.GetChunkResponse, error) {
			return nil, codedTestError{code: common.CodeNotFound, msg: "chunk not found"}
		},
	}
	r, h := setupChunkHandlerWithUser("user-1", mock)
	r.GET("/api/v1/datasets/:dataset_id/documents/:document_id/chunks/:chunk_id", h.Get)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/datasets/kb-1/documents/doc-1/chunks/chunk-1", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	var body struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    any    `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode body %q: %v", w.Body.String(), err)
	}
	if body.Code != int(common.CodeNotFound) {
		t.Fatalf("code = %d, want %d; body = %s", body.Code, common.CodeNotFound, w.Body.String())
	}
	if body.Message != "chunk not found" {
		t.Fatalf("message = %q, want %q", body.Message, "chunk not found")
	}
	if body.Data != nil {
		t.Fatalf("data = %v, want nil for a missing chunk", body.Data)
	}
	// Must not masquerade as an internal server error any more.
	if w.Code == http.StatusInternalServerError {
		t.Fatalf("status = 500, want a non-500 status for a coded not-found")
	}
}

// TestChunkHandlerGetKeepsUncodedErrorAsServerError is the adversarial
// counterpart: a genuine uncoded failure (e.g. engine unavailable) must still
// map to server error. A fix that swallows all Get errors into 404 would hide
// real outages and is rejected here.
func TestChunkHandlerGetKeepsUncodedErrorAsServerError(t *testing.T) {
	mock := &mockChunkSvc{
		getFn: func(context.Context, *service.GetChunkRequest) (*service.GetChunkResponse, error) {
			return nil, errors.New("engine unavailable")
		},
	}
	r, h := setupChunkHandlerWithUser("user-1", mock)
	r.GET("/api/v1/datasets/:dataset_id/documents/:document_id/chunks/:chunk_id", h.Get)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/datasets/kb-1/documents/doc-1/chunks/chunk-1", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500 for an uncoded error; body = %s", w.Code, w.Body.String())
	}
	var body struct {
		Code int `json:"code"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode body %q: %v", w.Body.String(), err)
	}
	if body.Code != 500 {
		t.Fatalf("code = %d, want 500; body = %s", body.Code, w.Body.String())
	}
}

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
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"ragflow/internal/common"
	memorypkg "ragflow/internal/memory"
	"ragflow/internal/service"
)

func newMemoryHTTPTestRouter() *gin.Engine {
	gin.SetMode(gin.TestMode)
	h := NewMemoryHandler(service.NewMemoryService(nil, nil))
	router := gin.New()
	router.POST("/api/v1/memories/:memory_id/retrieve", h.RetrieveMemoryFacts)
	router.POST("/api/v1/memories/:memory_id/raw", h.CaptureMemory)
	router.GET("/api/v1/messages/:memory_message/content", h.GetMessageContent)
	return router
}

func decodeAgentEnvelope(t *testing.T, body []byte) (common.ErrorCode, map[string]any) {
	t.Helper()
	var env struct {
		Code    common.ErrorCode `json:"code"`
		Message string           `json:"message"`
		Data    map[string]any   `json:"data"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		t.Fatalf("decode envelope %q: %v", body, err)
	}
	return env.Code, env.Data
}

func TestMemoryRetrieveIgnoresViewQueryAndUsesOriginalError(t *testing.T) {
	router := newMemoryHTTPTestRouter()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/memories/mem-1/retrieve?view=agent", strings.NewReader(`{`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	code, data := decodeAgentEnvelope(t, w.Body.Bytes())
	if code != common.CodeArgumentError {
		t.Fatalf("code = %v; body=%s", code, w.Body.String())
	}
	if _, hasError := data["error"]; hasError {
		t.Fatalf("retrieve returned structured agent error instead of original response: %s", w.Body.String())
	}
}

func TestMemoryCaptureStrictAndSizeLimit(t *testing.T) {
	router := newMemoryHTTPTestRouter()
	// Free-form agent writes and unknown fields are rejected by decode.
	req := httptest.NewRequest(http.MethodPost, "/api/v1/memories/mem-1/raw", strings.NewReader(`{"origin":"agent","content":"free form"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	code, _ := decodeAgentEnvelope(t, w.Body.Bytes())
	if code != common.CodeArgumentError || !strings.Contains(w.Body.String(), "origin") {
		t.Fatalf("agent content write response = %d %s", code, w.Body.String())
	}
	// Payloads above 1 MiB are rejected before parsing or persistence.
	big := bytes.Repeat([]byte("a"), memorypkg.MaxCaptureRequest+10)
	req = httptest.NewRequest(http.MethodPost, "/api/v1/memories/mem-1/raw", bytes.NewReader(big))
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	code, data := decodeAgentEnvelope(t, w.Body.Bytes())
	errObj, _ := data["error"].(map[string]any)
	if code != common.CodeBadRequest || errObj["code"] != memorypkg.ErrPayloadTooLarge {
		t.Fatalf("oversized capture response = %d %s", code, w.Body.String())
	}
}

func TestMessageContentIgnoresViewQueryAndUsesOriginalPathValidation(t *testing.T) {
	router := newMemoryHTTPTestRouter()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/messages/malformed/content?view=agent", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	code, data := decodeAgentEnvelope(t, w.Body.Bytes())
	if code != common.CodeArgumentError {
		t.Fatalf("malformed path response = %d %s", code, w.Body.String())
	}
	if _, hasError := data["error"]; hasError {
		t.Fatalf("content returned structured agent error instead of original response: %s", w.Body.String())
	}
}

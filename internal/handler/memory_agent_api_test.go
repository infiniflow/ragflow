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
	"ragflow/internal/memoryagent"
	"ragflow/internal/service"
)

func newAgentMemoryHTTPTestRouter() *gin.Engine {
	gin.SetMode(gin.TestMode)
	h := NewMemoryHandler(service.NewMemoryService(nil, nil))
	router := gin.New()
	router.POST("/api/v1/memories/:memory_id/retrieve", h.RetrieveMemoryFacts)
	router.POST("/api/v1/memories/:memory_id/raw", h.CaptureAgentMemory)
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

func TestAgentMemoryRetrieveViewValidation(t *testing.T) {
	router := newAgentMemoryHTTPTestRouter()
	// view=agent uses the existing retrieve route and the strict agent body.
	for _, tc := range []struct {
		name string
		url  string
		body string
		code common.ErrorCode
	}{
		{"invalid view", "/api/v1/memories/mem-1/retrieve?view=other", `{}`, common.CodeArgumentError},
		{"invalid body", "/api/v1/memories/mem-1/retrieve?view=agent", `{"unknown":1}`, common.CodeArgumentError},
		{"trailing json", "/api/v1/memories/mem-1/retrieve?view=agent", `{} extra`, common.CodeArgumentError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, tc.url, strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)
			code, data := decodeAgentEnvelope(t, w.Body.Bytes())
			if code != tc.code {
				t.Fatalf("code = %v, want %v; body=%s", code, tc.code, w.Body.String())
			}
			errObj, _ := data["error"].(map[string]any)
			if errObj == nil || errObj["code"] == "" {
				t.Fatalf("missing structured error: %s", w.Body.String())
			}
		})
	}
}

func TestAgentMemoryCaptureStrictAndSizeLimit(t *testing.T) {
	router := newAgentMemoryHTTPTestRouter()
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
	big := bytes.Repeat([]byte("a"), memoryagent.MaxCaptureRequest+10)
	req = httptest.NewRequest(http.MethodPost, "/api/v1/memories/mem-1/raw", bytes.NewReader(big))
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	code, data := decodeAgentEnvelope(t, w.Body.Bytes())
	errObj, _ := data["error"].(map[string]any)
	if code != common.CodeBadRequest || errObj["code"] != memoryagent.ErrPayloadTooLarge {
		t.Fatalf("oversized capture response = %d %s", code, w.Body.String())
	}
}

func TestAgentMessageContentViewValidation(t *testing.T) {
	router := newAgentMemoryHTTPTestRouter()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/messages/mem-1:7/content?view=other", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	code, data := decodeAgentEnvelope(t, w.Body.Bytes())
	errObj, _ := data["error"].(map[string]any)
	if code != common.CodeArgumentError || errObj == nil {
		t.Fatalf("bad view response = %d %s", code, w.Body.String())
	}
	req = httptest.NewRequest(http.MethodGet, "/api/v1/messages/malformed/content?view=agent", nil)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	code, data = decodeAgentEnvelope(t, w.Body.Bytes())
	errObj, _ = data["error"].(map[string]any)
	if code != common.CodeNotFound || errObj == nil {
		t.Fatalf("malformed path response = %d %s", code, w.Body.String())
	}
}

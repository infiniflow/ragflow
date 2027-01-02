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

	"ragflow/internal/contextapi"
	"ragflow/internal/permission"
)

func newContextTestEngine(t *testing.T) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	h := NewContextHandler(contextapi.NewRuntime())
	engine := gin.New()
	engine.Use(func(c *gin.Context) {
		if c.GetHeader("X-Test-User") != "" {
			c.Request = c.Request.WithContext(permission.WithIdentity(c.Request.Context(), c.GetHeader("X-Test-User"), "tenant-1"))
		}
		c.Next()
	})
	v1 := engine.Group("/api/v1")
	v1.GET("/context/capabilities", h.Capabilities)
	for _, op := range h.Operations() {
		path := strings.TrimPrefix(op.Path, "/api/v1")
		v1.Handle(op.Method, path, h.Invoke(op))
	}
	return engine
}

func performContextRequest(t *testing.T, engine *gin.Engine, method, path, user, body string) (int, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	if user != "" {
		req.Header.Set("X-Test-User", user)
	}
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, req)
	var payload map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode response %q: %v", rec.Body.String(), err)
	}
	return rec.Code, payload
}

func TestContextCapabilitiesListsOperations(t *testing.T) {
	engine := newContextTestEngine(t)
	status, payload := performContextRequest(t, engine, http.MethodGet, "/api/v1/context/capabilities", "user-1", "")
	if status != http.StatusOK || payload["code"].(float64) != 0 {
		t.Fatalf("capabilities status=%d payload=%v", status, payload)
	}
	data, ok := payload["data"].([]any)
	if !ok || len(data) != 13 {
		t.Fatalf("capabilities data = %v, want 13 operations", payload["data"])
	}
}

func TestContextRouteRequiresAuthentication(t *testing.T) {
	engine := newContextTestEngine(t)
	status, payload := performContextRequest(t, engine, http.MethodPost, "/api/v1/context/knowledge/search", "", `{}`)
	if status != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401 (%v)", status, payload)
	}
}

func TestContextRouteRejectsMissingScopeBeforeInvoke(t *testing.T) {
	engine := newContextTestEngine(t)
	status, payload := performContextRequest(t, engine, http.MethodPost, "/api/v1/context/knowledge/search", "user-1", `{}`)
	if status != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 (%v)", status, payload)
	}
	if message, _ := payload["message"].(string); !strings.Contains(message, "dataset_ids") {
		t.Fatalf("message = %q, want missing dataset_ids", message)
	}
}

func TestContextRouteMergesPathParameter(t *testing.T) {
	engine := newContextTestEngine(t)
	status, payload := performContextRequest(t, engine, http.MethodPost, "/api/v1/context/knowledge/actions/approve/contract", "user-1", `{}`)
	if status != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 (%v)", status, payload)
	}
	// The action path parameter satisfied the action check, so the missing
	// scope field is what failed.
	if message, _ := payload["message"].(string); !strings.Contains(message, "model_id") {
		t.Fatalf("message = %q, want missing model_id", message)
	}
}

func TestContextRouteRejectsNonObjectBody(t *testing.T) {
	engine := newContextTestEngine(t)
	status, payload := performContextRequest(t, engine, http.MethodPost, "/api/v1/context/knowledge/search", "user-1", `[1,2]`)
	if status != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 (%v)", status, payload)
	}
}

func TestContextRouteRejectsNullBody(t *testing.T) {
	engine := newContextTestEngine(t)
	for _, path := range []string{
		"/api/v1/context/knowledge/search",
		"/api/v1/context/knowledge/actions/approve/contract",
	} {
		t.Run(path, func(t *testing.T) {
			status, payload := performContextRequest(t, engine, http.MethodPost, path, "user-1", `null`)
			if status != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400 (%v)", status, payload)
			}
			if message, _ := payload["message"].(string); !strings.Contains(message, "JSON object") {
				t.Fatalf("message = %q, want JSON object error", message)
			}
		})
	}
}

func TestContextRouteEmptyBodyMergesPathParameter(t *testing.T) {
	engine := newContextTestEngine(t)
	status, payload := performContextRequest(t, engine, http.MethodPost, "/api/v1/context/knowledge/actions/approve/contract", "user-1", "")
	if status != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 (%v)", status, payload)
	}
	if message, _ := payload["message"].(string); !strings.Contains(message, "model_id") {
		t.Fatalf("message = %q, want missing model_id", message)
	}
}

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

package router

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"ragflow/internal/common"
	"ragflow/internal/handler"
	"ragflow/internal/openapi"
)

func TestRegisterTypedRoute_PathPrecedenceAndQueryValidation(t *testing.T) {
	gin.SetMode(gin.TestMode)

	type req struct {
		ID    string `uri:"id" binding:"required" json:"id"`
		Limit uint8  `query:"limit"`
		Name  string `json:"name"`
	}
	type resp struct {
		ID    string `json:"id"`
		Limit uint8  `json:"limit"`
		Name  string `json:"name"`
	}

	r := &Router{}
	engine := gin.New()
	v1 := engine.Group("/api/v1")
	RegisterTypedRoute(r, v1, http.MethodPost, "/items/:id", TypedRouteConfig[req, resp]{
		Summary: "Create Item",
		Tags:    []string{"items"},
		Auth:    openapi.AuthBearer,
	}, func(c *gin.Context, in *req) (resp, error) {
		return resp{ID: in.ID, Limit: in.Limit, Name: in.Name}, nil
	})

	t.Run("path param overrides JSON body tampering", func(t *testing.T) {
		body := `{"id":"tampered-id","name":"ok"}`
		w := httptest.NewRecorder()
		httpReq := httptest.NewRequest(http.MethodPost, "/api/v1/items/real-id?limit=10", strings.NewReader(body))
		httpReq.Header.Set("Content-Type", "application/json")
		engine.ServeHTTP(w, httpReq)

		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200; body=%s", w.Code, w.Body.String())
		}
		var env struct {
			Code int  `json:"code"`
			Data resp `json:"data"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
			t.Fatal(err)
		}
		if env.Data.ID != "real-id" {
			t.Errorf("ID = %q, want real-id (path param must win over JSON body)", env.Data.ID)
		}
		if env.Data.Limit != 10 || env.Data.Name != "ok" {
			t.Errorf("unexpected data: %+v", env.Data)
		}
	})

	t.Run("uint8 query overflow returns 400", func(t *testing.T) {
		w := httptest.NewRecorder()
		httpReq := httptest.NewRequest(http.MethodPost, "/api/v1/items/real-id?limit=300", strings.NewReader(`{}`))
		httpReq.Header.Set("Content-Type", "application/json")
		engine.ServeHTTP(w, httpReq)

		if w.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400; body=%s", w.Code, w.Body.String())
		}
	})
}

func TestRegisterTypedRoute_MultipartPreCheckAndLimit(t *testing.T) {
	gin.SetMode(gin.TestMode)

	type uploadReq struct {
		CanvasID string                  `uri:"canvas_id" binding:"required"`
		Files    []*multipart.FileHeader `form:"file"`
	}

	preCheckCalled := false
	handlerCalled := false
	denyPreCheck := false

	r := &Router{}
	engine := gin.New()
	RegisterTypedRoute(r, engine.Group("/api/v1"), http.MethodPost, "/upload/:canvas_id", TypedRouteConfig[uploadReq, map[string]int]{
		MaxBodyBytes: 256,
		PreCheck: func(c *gin.Context, req *uploadReq) error {
			preCheckCalled = true
			if denyPreCheck {
				return common.NewCodedError(common.CodeOperatingError, "denied before parse")
			}
			return nil
		},
	}, func(c *gin.Context, req *uploadReq) (map[string]int, error) {
		handlerCalled = true
		return map[string]int{"count": len(req.Files)}, nil
	})

	t.Run("PreCheck rejects before multipart parsing", func(t *testing.T) {
		preCheckCalled, handlerCalled, denyPreCheck = false, false, true
		w := httptest.NewRecorder()
		httpReq := httptest.NewRequest(http.MethodPost, "/api/v1/upload/c1", strings.NewReader("not-even-multipart"))
		engine.ServeHTTP(w, httpReq)

		if !preCheckCalled || handlerCalled {
			t.Fatalf("preCheckCalled=%v handlerCalled=%v, want true/false", preCheckCalled, handlerCalled)
		}
		if !strings.Contains(w.Body.String(), "denied before parse") {
			t.Fatalf("unexpected body: %s", w.Body.String())
		}
	})

	t.Run("MaxBodyBytes rejects oversized multipart upload", func(t *testing.T) {
		preCheckCalled, handlerCalled, denyPreCheck = false, false, false
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		fw, _ := mw.CreateFormFile("file", "big.txt")
		_, _ = fw.Write(bytes.Repeat([]byte("a"), 512))
		_ = mw.Close()

		w := httptest.NewRecorder()
		httpReq := httptest.NewRequest(http.MethodPost, "/api/v1/upload/c1", &buf)
		httpReq.Header.Set("Content-Type", mw.FormDataContentType())
		engine.ServeHTTP(w, httpReq)

		if w.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("status = %d, want 413; body=%s", w.Code, w.Body.String())
		}
		if handlerCalled {
			t.Fatal("handler must not be called when body exceeds MaxBodyBytes")
		}
	})
}

func TestRouterSetup_ServesOpenAPIForMigratedRoutes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	r := &Router{authHandler: handler.NewAuthHandler()}
	r.Setup(engine)

	w := httptest.NewRecorder()
	engine.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/openapi.json", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("/openapi.json status = %d, want 200", w.Code)
	}

	var doc openapi.Document
	if err := json.Unmarshal(w.Body.Bytes(), &doc); err != nil {
		t.Fatalf("decode /openapi.json: %v", err)
	}
	if doc.OpenAPI != "3.0.3" {
		t.Fatalf("openapi version = %q, want 3.0.3", doc.OpenAPI)
	}
	if doc.Paths["/api/v1/documents/{id}"] == nil || doc.Paths["/api/v1/documents/{id}"].Get == nil {
		t.Fatalf("expected GET /api/v1/documents/{id} in /openapi.json")
	}
	if doc.Paths["/api/v1/agents/{canvas_id}/upload"] == nil || doc.Paths["/api/v1/agents/{canvas_id}/upload"].Post == nil {
		t.Fatalf("expected POST /api/v1/agents/{canvas_id}/upload in /openapi.json")
	}

	wDocs := httptest.NewRecorder()
	engine.ServeHTTP(wDocs, httptest.NewRequest(http.MethodGet, "/docs", nil))
	if wDocs.Code != http.StatusOK || !strings.Contains(wDocs.Body.String(), "SwaggerUIBundle") {
		t.Fatalf("/docs status = %d, unexpected body", wDocs.Code)
	}
}

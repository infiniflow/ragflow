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

package openapi

import (
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func TestConvertGinPath(t *testing.T) {
	tests := []struct {
		in   string
		want string
	}{
		{"/api/v1/documents/:id", "/api/v1/documents/{id}"},
		{"/api/v1/agents/:canvas_id/upload", "/api/v1/agents/{canvas_id}/upload"},
		{"/files/*filepath", "/files/{filepath}"},
		{"/health", "/health"},
	}
	for _, tt := range tests {
		if got := ConvertGinPath(tt.in); got != tt.want {
			t.Errorf("ConvertGinPath(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestSchemaForTypesAndCycles(t *testing.T) {
	type recursiveNode struct {
		ID        string         `json:"id" binding:"required"`
		Count     uint8          `json:"count"`
		CreatedAt time.Time      `json:"created_at"`
		Next      *recursiveNode `json:"next,omitempty"`
		Hidden    string         `json:"-"`
	}

	s := SchemaFor(reflect.TypeOf(recursiveNode{}))
	if s.Type != "object" {
		t.Fatalf("type = %q, want object", s.Type)
	}
	if _, ok := s.Properties["Hidden"]; ok {
		t.Fatalf("json:\"-\" field should be excluded from schema")
	}
	if s.Properties["created_at"].Format != "date-time" {
		t.Errorf("created_at format = %q, want date-time", s.Properties["created_at"].Format)
	}
	if s.Properties["count"].Maximum == nil || *s.Properties["count"].Maximum != 255 {
		t.Errorf("uint8 maximum = %v, want 255", s.Properties["count"].Maximum)
	}
	if len(s.Required) != 1 || s.Required[0] != "id" {
		t.Errorf("required = %v, want [id]", s.Required)
	}
	if s.Properties["next"] == nil || s.Properties["next"].Type != "object" {
		t.Errorf("recursive field should terminate cleanly as object, got %+v", s.Properties["next"])
	}
}

func TestExtractRequestSpecMultipartAndParams(t *testing.T) {
	type uploadReq struct {
		CanvasID string                  `uri:"canvas_id" binding:"required" openapi:"description=Agent canvas ID"`
		URL      string                  `query:"url" openapi:"description=Optional remote URL"`
		Files    []*multipart.FileHeader `form:"file" openapi:"description=Files to upload"`
	}

	spec := ExtractRequestSpec(reflect.TypeOf(uploadReq{}))
	if !spec.IsMultipart {
		t.Fatalf("expected IsMultipart=true")
	}
	if len(spec.Parameters) != 2 {
		t.Fatalf("len(Parameters) = %d, want 2", len(spec.Parameters))
	}
	if spec.Parameters[0].In != "path" || spec.Parameters[0].Name != "canvas_id" || !spec.Parameters[0].Required {
		t.Errorf("unexpected path param: %+v", spec.Parameters[0])
	}
	if spec.Parameters[1].In != "query" || spec.Parameters[1].Name != "url" || spec.Parameters[1].Required {
		t.Errorf("unexpected query param: %+v", spec.Parameters[1])
	}
	mt := spec.RequestBody.Content["multipart/form-data"]
	if mt == nil || mt.Schema.Properties["file"] == nil || mt.Schema.Properties["file"].Type != "array" {
		t.Fatalf("unexpected multipart schema: %+v", mt)
	}
	if mt.Schema.Properties["file"].Items.Format != "binary" {
		t.Errorf("file items format = %q, want binary", mt.Schema.Properties["file"].Items.Format)
	}
}

func TestRegistryMountServesSpecAndDocs(t *testing.T) {
	gin.SetMode(gin.TestMode)
	reg := NewRegistry("RAGFlow API", "1.0.0")
	reg.RegisterOperation(http.MethodGet, "/api/v1/documents/:id", &Operation{
		Summary: "Get Document",
		Tags:    []string{"documents"},
		Responses: map[string]*Response{
			"200": {Description: "Success"},
		},
	})

	engine := gin.New()
	reg.Mount(engine)

	// /openapi.json
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/openapi.json", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("/openapi.json status = %d, want 200", w.Code)
	}
	var doc Document
	if err := json.Unmarshal(w.Body.Bytes(), &doc); err != nil {
		t.Fatalf("invalid OpenAPI JSON: %v", err)
	}
	if doc.OpenAPI != "3.0.3" {
		t.Errorf("openapi = %q, want 3.0.3", doc.OpenAPI)
	}
	if doc.Paths["/api/v1/documents/{id}"] == nil || doc.Paths["/api/v1/documents/{id}"].Get == nil {
		t.Fatalf("missing registered GET /api/v1/documents/{id} operation")
	}

	// /docs
	wDocs := httptest.NewRecorder()
	engine.ServeHTTP(wDocs, httptest.NewRequest(http.MethodGet, "/docs", nil))
	if wDocs.Code != http.StatusOK {
		t.Fatalf("/docs status = %d, want 200", wDocs.Code)
	}
	if !strings.Contains(wDocs.Body.String(), "/openapi.json") {
		t.Errorf("/docs HTML does not reference /openapi.json")
	}
}

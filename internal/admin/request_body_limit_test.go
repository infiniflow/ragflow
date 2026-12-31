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

package admin

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"ragflow/internal/common"

	"github.com/gin-gonic/gin"
)

func serveAdminJSON(handler http.Handler, method, path, body string, chunked bool) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if chunked {
		req.ContentLength = -1
		req.TransferEncoding = []string{"chunked"}
	}
	resp := httptest.NewRecorder()
	handler.ServeHTTP(resp, req)
	return resp
}

func TestAdminJSONHandlersRejectChunkedOverflow(t *testing.T) {
	gin.SetMode(gin.TestMode)
	t.Setenv("MAX_JSON_CONTENT_LENGTH", "64")
	h := &Handler{service: &Service{}}
	body := `{"username":"a@example.com","password":"` + strings.Repeat("p", 128) + `"}`

	for _, tc := range []struct {
		name   string
		invoke gin.HandlerFunc
	}{
		{"CreateUser", h.CreateUser},
		{"SetVariable", h.SetVariable},
		{"UpdateUserActivateStatus", h.UpdateUserActivateStatus},
		{"SetSandboxConfig", h.SetSandboxConfig},
		{"TestSandboxConnection", h.TestSandboxConnection},
	} {
		t.Run(tc.name, func(t *testing.T) {
			engine := gin.New()
			engine.Use(common.RequestBodyLimitMiddleware(nil))
			engine.POST("/test/:user_id", tc.invoke)
			resp := serveAdminJSON(engine, http.MethodPost, "/test/user-1", body, true)
			if resp.Code != http.StatusRequestEntityTooLarge {
				t.Fatalf("chunked overflow status = %d, want 413; body = %s", resp.Code, resp.Body.String())
			}
		})
	}
}

func TestSandboxRequestValidation(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := &Handler{service: &Service{}}
	engine := gin.New()
	engine.Use(common.RequestBodyLimitMiddleware(nil))
	engine.POST("/sandbox/config", h.SetSandboxConfig)
	engine.POST("/sandbox/test", h.TestSandboxConnection)

	for _, tc := range []struct {
		path   string
		body   string
		prefix string
	}{
		{
			path:   "/sandbox/config",
			body:   `{"provider_type":"test","set_active":"yes"}`,
			prefix: "Invalid JSON request: provider_type must be a nonempty string, config an object, and set_active a boolean:",
		},
		{
			path:   "/sandbox/test",
			body:   `{"config":{}}`,
			prefix: "Invalid JSON request: provider_type must be a nonempty string and config an object:",
		},
	} {
		t.Run(tc.path, func(t *testing.T) {
			resp := serveAdminJSON(engine, http.MethodPost, tc.path, tc.body, false)
			var result ErrorResponse
			if err := json.Unmarshal(resp.Body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
			if resp.Code != http.StatusBadRequest || result.Code != int(common.CodeBadRequest) || !strings.HasPrefix(result.Message, tc.prefix) {
				t.Fatalf("unexpected validation response: HTTP %d, %s", resp.Code, resp.Body.String())
			}
		})
	}
}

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
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"ragflow/internal/mcp/forwardheaders"
)

// TestForwardHeadersMiddlewareCopiesAllowlistedHeaders checks that only the
// configured names are copied onto the request context and that credential
// headers stay behind.
func TestForwardHeadersMiddlewareCopiesAllowlistedHeaders(t *testing.T) {
	gin.SetMode(gin.TestMode)

	var forwarded map[string]string
	engine := gin.New()
	engine.Use(forwardHeadersMiddleware([]string{"X-Request-Id", "Authorization"}))
	engine.GET("/probe", func(c *gin.Context) {
		forwarded = forwardheaders.From(c.Request.Context())
		c.Status(http.StatusOK)
	})

	request := httptest.NewRequest(http.MethodGet, "/probe", nil)
	request.Header.Set("X-Request-Id", "req-42")
	request.Header.Set("Authorization", "Bearer caller-token")
	request.Header.Set("X-Not-Allowlisted", "dropped")
	engine.ServeHTTP(httptest.NewRecorder(), request)

	if len(forwarded) != 1 {
		t.Fatalf("forwarded=%v, want only X-Request-Id", forwarded)
	}
	if forwarded["X-Request-Id"] != "req-42" {
		t.Fatalf("forwarded=%v, want the inbound value", forwarded)
	}
	if _, ok := forwarded["Authorization"]; ok {
		t.Fatal("Authorization must not be forwarded")
	}
}

// TestForwardHeadersMiddlewareDisabled checks the default deployment: with no
// configured names the middleware stores nothing.
func TestForwardHeadersMiddlewareDisabled(t *testing.T) {
	gin.SetMode(gin.TestMode)

	stored := false
	engine := gin.New()
	engine.Use(forwardHeadersMiddleware(nil))
	engine.GET("/probe", func(c *gin.Context) {
		stored = forwardheaders.From(c.Request.Context()) != nil
		c.Status(http.StatusOK)
	})

	request := httptest.NewRequest(http.MethodGet, "/probe", nil)
	request.Header.Set("X-Request-Id", "req-42")
	engine.ServeHTTP(httptest.NewRecorder(), request)

	if stored {
		t.Fatal("no header must be stored when MCP_FORWARD_HEADERS is unset")
	}
}

// TestForwardHeadersMiddlewareSkipsWebhookIngress checks that neither webhook
// route can influence the run's MCP traffic with a header. Production
// authenticates a trigger capability and the test route drives the same handler,
// so both take their inputs from the payload.
func TestForwardHeadersMiddlewareSkipsWebhookIngress(t *testing.T) {
	gin.SetMode(gin.TestMode)

	var forwarded map[string]string
	reached := 0
	record := func(c *gin.Context) {
		reached++
		forwarded = forwardheaders.From(c.Request.Context())
		c.Status(http.StatusOK)
	}
	engine := gin.New()
	engine.Use(forwardHeadersMiddleware([]string{"X-Request-Id"}))
	engine.POST("/api/v1/agents/:canvas_id/webhook", record)
	engine.POST("/api/v1/agents/:canvas_id/webhook/test", record)
	engine.POST("/api/v1/agents/:canvas_id/run", record)

	for _, route := range []string{"/api/v1/agents/a1/webhook", "/api/v1/agents/a1/webhook/test"} {
		reached, forwarded = 0, nil
		request := httptest.NewRequest(http.MethodPost, route, nil)
		request.Header.Set("X-Request-Id", "req-42")
		recorder := httptest.NewRecorder()
		engine.ServeHTTP(recorder, request)
		if reached != 1 || recorder.Code != http.StatusOK {
			t.Fatalf("%s reached=%d status=%d, want the handler to run once with 200", route, reached, recorder.Code)
		}
		if forwarded != nil {
			t.Fatalf("%s stored forwarded=%v, want nothing", route, forwarded)
		}
	}

	reached, forwarded = 0, nil
	request := httptest.NewRequest(http.MethodPost, "/api/v1/agents/a1/run", nil)
	request.Header.Set("X-Request-Id", "req-42")
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, request)
	if reached != 1 || recorder.Code != http.StatusOK {
		t.Fatalf("run reached=%d status=%d, want the handler to run once with 200", reached, recorder.Code)
	}
	if forwarded["X-Request-Id"] != "req-42" {
		t.Fatalf("run stored forwarded=%v, want the inbound value", forwarded)
	}
}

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

//go:build !desktop

package router

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"ragflow/internal/common"
	"ragflow/internal/handler"
	"ragflow/internal/server"
	"ragflow/internal/service"
)

func TestMain(m *testing.M) {
	server.InitLocalVariables()
	server.SetServerName("test")
	os.Exit(m.Run())
}

func TestRecentAppsRouteRequiresAuth(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	(&Router{authHandler: handler.NewAuthHandler()}).Setup(engine)

	resp := httptest.NewRecorder()
	engine.ServeHTTP(resp, httptest.NewRequest(http.MethodGet, "/api/v1/recent-apps", nil))
	if resp.Code != http.StatusUnauthorized {
		t.Fatalf("status=%d body=%s, want 401", resp.Code, resp.Body.String())
	}
}

func TestChatTurnRoutesRequireAuthentication(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	(&Router{authHandler: handler.NewAuthHandler()}).Setup(engine)
	const base = "/api/v1/chats/chat/sessions/session/turns"
	for _, request := range []struct{ method, path string }{
		{http.MethodGet, base + "?client_message_id=message"},
		{http.MethodGet, base + "/turn"},
		{http.MethodGet, base + "/turn/view"},
		{http.MethodPost, base + "/turn/interrupt"},
		{http.MethodPost, base + "/turn/prediction"},
	} {
		response := httptest.NewRecorder()
		engine.ServeHTTP(response, httptest.NewRequest(request.method, request.path, nil))
		if response.Code != http.StatusUnauthorized {
			t.Errorf("%s %s: got %d, want 401", request.method, request.path, response.Code)
		}
	}
}

func TestRouterSetupRemovesActionRoutes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	originalLogger := common.Logger
	common.Logger = zap.NewNop()
	t.Cleanup(func() { common.Logger = originalLogger })

	engine := gin.New()
	r := &Router{authHandler: handler.NewAuthHandler()}
	r.Setup(engine)

	tests := []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/v1/tenant/list"},
		{http.MethodPost, "/api/v1/document/list"},
		{http.MethodPost, "/api/v1/document/metadata/summary"},
		{http.MethodPost, "/api/v1/document/delete_meta"},
		{http.MethodPost, "/api/v1/document/set_meta"},
		{http.MethodPost, "/api/v1/chunk/list"},
		{http.MethodPost, "/api/v1/chunk/update"},
	}
	for _, tt := range tests {
		t.Run(tt.method+" "+tt.path, func(t *testing.T) {
			resp := httptest.NewRecorder()
			engine.ServeHTTP(resp, httptest.NewRequest(tt.method, tt.path, nil))
			if resp.Code != http.StatusNotFound {
				t.Fatalf("status=%d body=%s; want 404", resp.Code, resp.Body.String())
			}
		})
	}
}

func TestSystemVariableRoutesAreNotRegisteredOnAPI(t *testing.T) {
	gin.SetMode(gin.TestMode)
	originalLogger := common.Logger
	common.Logger = zap.NewNop()
	t.Cleanup(func() { common.Logger = originalLogger })

	engine := gin.New()
	r := &Router{authHandler: handler.NewAuthHandler()}
	r.Setup(engine)

	for _, tt := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/v1/system/variables"},
		{http.MethodPut, "/api/v1/system/variables"},
		{http.MethodGet, "/api/v1/system/variables/register_enabled"},
	} {
		resp := httptest.NewRecorder()
		req := httptest.NewRequest(tt.method, tt.path, nil)
		engine.ServeHTTP(resp, req)

		if resp.Code != http.StatusNotFound {
			t.Errorf("%s %s status=%d body=%s; want system variable route to be unavailable on the API service", tt.method, tt.path, resp.Code, resp.Body.String())
		}
	}
}

func TestConnectorRoutesDoNotConflictWithOAuthCallbacks(t *testing.T) {
	gin.SetMode(gin.TestMode)

	engine := gin.New()
	engine.GET("/api/v1/connectors/gmail/oauth/web/callback", func(c *gin.Context) {
		c.String(http.StatusOK, "gmail")
	})
	engine.GET("/api/v1/connectors/google-drive/oauth/web/callback", func(c *gin.Context) {
		c.String(http.StatusOK, "google-drive")
	})
	engine.GET("/api/v1/connectors/box/oauth/web/callback", func(c *gin.Context) {
		c.String(http.StatusOK, "box")
	})

	connectors := engine.Group("/api/v1/connectors")
	connectors.GET("/:connector_id", func(c *gin.Context) {
		c.String(http.StatusOK, c.Param("connector_id"))
	})
	connectors.GET("/:connector_id/logs", func(c *gin.Context) {
		c.String(http.StatusOK, c.Param("connector_id"))
	})

	tests := []struct {
		name string
		path string
		want string
	}{
		{
			name: "gmail callback",
			path: "/api/v1/connectors/gmail/oauth/web/callback",
			want: "gmail",
		},
		{
			name: "google drive callback",
			path: "/api/v1/connectors/google-drive/oauth/web/callback",
			want: "google-drive",
		},
		{
			name: "box callback",
			path: "/api/v1/connectors/box/oauth/web/callback",
			want: "box",
		},
		{
			name: "connector detail",
			path: "/api/v1/connectors/connector-1",
			want: "connector-1",
		},
		{
			name: "connector logs",
			path: "/api/v1/connectors/connector-1/logs",
			want: "connector-1",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, tt.path, nil)
			engine.ServeHTTP(resp, req)

			if resp.Code != http.StatusOK {
				t.Fatalf("status=%d body=%s", resp.Code, resp.Body.String())
			}
			if resp.Body.String() != tt.want {
				t.Fatalf("body=%q want=%q", resp.Body.String(), tt.want)
			}
		})
	}
}

func TestRouterSetupRegistersUpdateDatasetRoute(t *testing.T) {
	gin.SetMode(gin.TestMode)

	engine := gin.New()
	r := &Router{
		authHandler:     handler.NewAuthHandler(),
		datasetsHandler: handler.NewDatasetsHandler(nil, nil),
	}
	r.Setup(engine)

	resp := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/api/v1/datasets/dataset-1", nil)
	engine.ServeHTTP(resp, req)

	if resp.Code == http.StatusNotFound {
		t.Fatalf("PUT /api/v1/datasets/:dataset_id returned 404; UpdateDataset route is not registered")
	}
	if resp.Code != http.StatusUnauthorized {
		t.Fatalf("status=%d body=%s; want auth middleware to handle registered UpdateDataset route", resp.Code, resp.Body.String())
	}
}

func TestRouterSetupRegistersApplyDatasetParserConfigRoute(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	r := &Router{
		authHandler:     handler.NewAuthHandler(),
		datasetsHandler: handler.NewDatasetsHandler(nil, nil),
	}
	r.Setup(engine)
	resp := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/datasets/dataset-1/documents/apply-parser-config", nil)
	engine.ServeHTTP(resp, req)
	if resp.Code != http.StatusUnauthorized {
		t.Fatalf("status=%d body=%s; want auth middleware to handle the registered route", resp.Code, resp.Body.String())
	}
}

func TestRouterSetupRegistersDiscoverModelsRoute(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	r := &Router{
		authHandler:     handler.NewAuthHandler(),
		providerHandler: handler.NewProviderHandler(nil, nil, nil),
	}
	r.Setup(engine)
	resp := httptest.NewRecorder()
	engine.ServeHTTP(resp, httptest.NewRequest(http.MethodPost, "/api/v1/providers/OpenAI/models", nil))
	if resp.Code != http.StatusUnauthorized {
		t.Fatalf("status=%d body=%s; want auth middleware to handle the registered route", resp.Code, resp.Body.String())
	}
}

func TestRouterSetupRegistersSearchbotMindMapRoute(t *testing.T) {
	gin.SetMode(gin.TestMode)

	engine := gin.New()
	r := &Router{
		authHandler:      handler.NewAuthHandler(),
		searchBotHandler: handler.NewSearchBotHandler(nil, nil, nil, nil),
	}
	r.Setup(engine)

	resp := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/searchbots/mindmap", nil)
	engine.ServeHTTP(resp, req)

	if resp.Code == http.StatusNotFound {
		t.Fatalf("POST /api/v1/searchbots/mindmap returned 404; MindMap route is not registered")
	}
	var body struct {
		Code common.ErrorCode `json:"code"`
	}
	if err := json.Unmarshal(resp.Body.Bytes(), &body); err != nil {
		t.Fatalf("failed to decode response body: %v", err)
	}
	if body.Code != common.CodeDataError {
		t.Fatalf("status=%d body=%s; want beta auth middleware to handle registered MindMap route", resp.Code, resp.Body.String())
	}
}

func TestRouterSetupRegistersChatbotInfoOnce(t *testing.T) {
	gin.SetMode(gin.TestMode)

	engine := gin.New()
	r := &Router{
		authHandler: handler.NewAuthHandler(),
		botHandler:  handler.NewBotHandler(nil),
	}
	r.Setup(engine)

	resp := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/chatbots/dialog-1/info", nil)
	engine.ServeHTTP(resp, req)

	if resp.Code == http.StatusNotFound {
		t.Fatalf("GET /api/v1/chatbots/:dialog_id/info returned 404; ChatbotInfo route is not registered")
	}
	var body struct {
		Code common.ErrorCode `json:"code"`
	}
	if err := json.Unmarshal(resp.Body.Bytes(), &body); err != nil {
		t.Fatalf("failed to decode response body: %v", err)
	}
	if body.Code != common.CodeDataError {
		t.Fatalf("status=%d body=%s; want beta auth middleware to handle registered ChatbotInfo route", resp.Code, resp.Body.String())
	}
}

func TestRouterSetupRegistersChatMindMapRoute(t *testing.T) {
	gin.SetMode(gin.TestMode)

	engine := gin.New()
	r := &Router{
		authHandler: handler.NewAuthHandler(),
		chatHandler: handler.NewChatHandler(
			service.NewChatService(),
			service.NewUserService(),
		),
	}
	r.Setup(engine)

	resp := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/chat/mindmap", nil)
	engine.ServeHTTP(resp, req)

	if resp.Code == http.StatusNotFound {
		t.Fatalf("POST /api/v1/chat/mindmap returned 404; Chat MindMap route is not registered")
	}
	var body struct {
		Code common.ErrorCode `json:"code"`
	}
	if err := json.Unmarshal(resp.Body.Bytes(), &body); err != nil {
		t.Fatalf("failed to decode response body: %v", err)
	}
	if body.Code != common.CodeUnauthorized {
		t.Fatalf("status=%d body=%s; want auth middleware to handle registered Chat MindMap route", resp.Code, resp.Body.String())
	}
}

// TestRouterSetupPipelinesRoutesRequireAuth asserts that the pipeline
// catalog endpoints are mounted behind the strict AuthMiddleware (the
// authorized group), not the public apiNoAuth group. Built-in templates
// are static data, but gating the /pipelines namespace behind auth keeps
// it ready for per-tenant user pipelines (dataflow canvases) that will
// later need ownership checks. An unauthenticated request must be
// rejected with 401; if the route is moved back to apiNoAuth it would
// return 200 and this test fails.
func TestRouterSetupPipelinesRoutesRequireAuth(t *testing.T) {
	gin.SetMode(gin.TestMode)
	originalLogger := common.Logger
	common.Logger = zap.NewNop()
	t.Cleanup(func() { common.Logger = originalLogger })

	engine := gin.New()
	r := &Router{
		authHandler:     handler.NewAuthHandler(),
		pipelineHandler: handler.NewPipelineHandler(),
	}
	r.Setup(engine)

	paths := []string{
		"/api/v1/pipelines?type=builtin",
		"/api/v1/pipelines/general",
	}
	for _, path := range paths {
		t.Run(path, func(t *testing.T) {
			resp := httptest.NewRecorder()
			engine.ServeHTTP(resp, httptest.NewRequest(http.MethodGet, path, nil))
			if resp.Code != http.StatusUnauthorized {
				t.Fatalf("GET %s: status=%d body=%s; want 401 (route must be behind auth middleware)", path, resp.Code, resp.Body.String())
			}
		})
	}
}

func TestRouterSetupRegistersMCPRouteWithStrictAuth(t *testing.T) {
	gin.SetMode(gin.TestMode)

	engine := gin.New()
	r := &Router{
		authHandler: handler.NewAuthHandler(),
	}
	r.Setup(engine)

	// MCP tools act with the caller's full identity, so the route must sit
	// behind AuthMiddleware. Behind BetaAuthMiddleware the beta token embedded
	// in share links would be accepted and answer HTTP 200 with code 102 here.
	resp := httptest.NewRecorder()
	engine.ServeHTTP(resp, httptest.NewRequest(http.MethodPost, "/api/v1/mcp", strings.NewReader(`{}`)))
	if resp.Code != http.StatusUnauthorized {
		t.Fatalf("POST /api/v1/mcp: status=%d body=%s; want 401 from the strict auth middleware", resp.Code, resp.Body.String())
	}
}

func TestRouterSetupRegistersDocumentImageRoutesWithBetaAuth(t *testing.T) {
	gin.SetMode(gin.TestMode)

	engine := gin.New()
	r := &Router{
		authHandler: handler.NewAuthHandler(),
	}
	r.Setup(engine)

	// These routes must sit behind BetaAuthMiddleware so the beta token a
	// shared chat carries (?auth=...) can fetch the images its answer cites,
	// matching Python's login_required(auth_types=[AUTH_JWT, AUTH_API,
	// AUTH_BETA]). Behind the strict AuthMiddleware they answer HTTP 401 for
	// beta tokens and shared chats render broken images.
	paths := []string{
		"/api/v1/documents/doc-1/thumbnail",
		"/api/v1/documents/doc-1/images/kb-1-img-1",
		"/api/v1/documents/images/kb-1-img-1",
	}
	for _, path := range paths {
		t.Run(path, func(t *testing.T) {
			resp := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, path, nil)
			engine.ServeHTTP(resp, req)

			if resp.Code == http.StatusNotFound {
				t.Fatalf("GET %s returned 404; route is not registered", path)
			}
			if resp.Code == http.StatusUnauthorized {
				t.Fatalf("GET %s returned 401; route is behind the strict auth middleware instead of the beta one", path)
			}
			var body struct {
				Code common.ErrorCode `json:"code"`
			}
			if err := json.Unmarshal(resp.Body.Bytes(), &body); err != nil {
				t.Fatalf("failed to decode response body: %v", err)
			}
			if body.Code != common.CodeDataError {
				t.Fatalf("status=%d body=%s; want beta auth middleware to handle registered route", resp.Code, resp.Body.String())
			}
		})
	}
}

func TestMemoryRetrieveRouteRemoved(t *testing.T) {
	originalLogger := common.Logger
	common.Logger = zap.NewNop()
	t.Cleanup(func() { common.Logger = originalLogger })
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	(&Router{authHandler: handler.NewAuthHandler()}).Setup(engine)
	for _, tc := range []struct {
		method, path string
		status       int
	}{
		{http.MethodPost, "/api/v1/memories/m/retrieve", http.StatusNotFound},
		{http.MethodGet, "/api/v1/memories/m/facts", http.StatusNotFound},
		{http.MethodPost, "/api/v1/internal/memories/m/retrieve", http.StatusNotFound},
	} {
		w := httptest.NewRecorder()
		engine.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, nil))
		if w.Code != tc.status {
			t.Errorf("%s %s: got %d want %d", tc.method, tc.path, w.Code, tc.status)
		}
	}
}

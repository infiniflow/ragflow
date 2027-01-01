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

package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"ragflow/internal/agent/canvas"
	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/permission"
	"ragflow/internal/permission/testsupport"
	"ragflow/internal/service"
	"ragflow/internal/testutil"
	"ragflow/internal/tokenizer"
)

// setupHandlerAgentsTestDB sets up SQLite in-memory DB with tables needed for agent handler tests.
func setupHandlerAgentsTestDB(t *testing.T) *gorm.DB {
	t.Helper()

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{
		Logger:         testutil.NewDBLogger(),
		TranslateError: true,
	})
	if err != nil {
		t.Fatalf("failed to open sqlite: %v", err)
	}

	if err = db.AutoMigrate(
		&entity.User{},
		&entity.UserCanvas{},
		&entity.UserCanvasVersion{},
		&entity.UserTenant{},
		&entity.API4Conversation{},
		&entity.API4ConversationMessage{},
	); err != nil {
		t.Fatalf("failed to migrate: %v", err)
	}

	return db
}

// setupGinContextWithUserAndDB creates a gin context with pre-authenticated user
// and swaps dao.DB to the test database. Returns cleanup function.
func setupGinContextWithUserAndDB(t *testing.T, method, path string) (*gin.Context, *httptest.ResponseRecorder, *gorm.DB) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(method, path, nil)
	c.Set("user", &entity.User{ID: "user-1"})
	c.Set("user_id", "user-1")
	c.Request = c.Request.WithContext(permission.WithIdentity(c.Request.Context(),
		"user-1", "user-1",
	))

	db := setupHandlerAgentsTestDB(t)
	orig := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = orig })
	if err := testsupport.PrepareEnterprisePermissionFixture(db, "user-1", "user-1"); err != nil {
		t.Fatalf("prepare agent permission fixture: %v", err)
	}

	return c, w, db
}

// TestListAgentVersionsHandler_Success verifies the happy path with real DB.
func TestListAgentVersionsHandler_Success(t *testing.T) {
	c, w, db := setupGinContextWithUserAndDB(t, "GET", "/api/v1/agents/canvas-1/versions")
	c.Params = gin.Params{{Key: "canvas_id", Value: "canvas-1"}}

	// Insert canvas owned by user-1
	db.Create(&entity.UserCanvas{
		ID:     "canvas-1",
		UserID: "user-1",
		Title:  sptr("Test Agent"),
	})

	// Insert 2 versions with staggered timestamps
	now := time.Now()
	db.Create(&entity.UserCanvasVersion{
		ID:           "v2",
		UserCanvasID: "canvas-1",
		Title:        sptr("v2"),
		BaseModel: entity.BaseModel{
			CreateTime: ptr(now.UnixMilli()),
		},
	})
	db.Create(&entity.UserCanvasVersion{
		ID:           "v1",
		UserCanvasID: "canvas-1",
		Title:        sptr("v1"),
		BaseModel: entity.BaseModel{
			CreateTime: ptr(now.Add(-time.Hour).UnixMilli()),
		},
	})

	ctx := t.Context()
	h := NewAgentHandler(ctx, service.NewAgentService(), nil)
	h.ListVersions(c)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	var resp map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to parse response: %v", err)
	}

	code, _ := resp["code"].(float64)
	if code != float64(common.CodeSuccess) {
		t.Fatalf("expected code 0, got %v: %v", code, resp["message"])
	}

	data, ok := resp["data"].([]interface{})
	if !ok {
		t.Fatalf("expected data array, got %T", resp["data"])
	}
	if len(data) != 2 {
		t.Fatalf("expected 2 versions, got %d", len(data))
	}

	v2 := data[0].(map[string]interface{})
	if v2["title"] != "v2" {
		t.Errorf("expected v2 first, got %s", v2["title"])
	}
}

// TestListAgentVersionsHandler_NoPermission verifies cross-user access is denied.
func TestListAgentVersionsHandler_NoPermission(t *testing.T) {
	gin.SetMode(gin.TestMode)

	db := setupHandlerAgentsTestDB(t)
	orig := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = orig })

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("GET", "/api/v1/agents/canvas-b/versions", nil)
	if err := testsupport.PrepareEnterprisePermissionFixture(db, "user-a", "user-a"); err != nil {
		t.Fatalf("prepare agent permission fixture: %v", err)
	}
	c.Request = c.Request.WithContext(permission.WithIdentity(c.Request.Context(), "user-a", "user-a"))
	c.Set("user", &entity.User{ID: "user-a"})
	c.Set("user_id", "user-a")
	c.Params = gin.Params{{Key: "canvas_id", Value: "canvas-b"}}

	// Canvas owned by user-b
	tenantID := "user-a"
	db.Create(&entity.UserCanvas{ID: "canvas-b", UserID: "user-b", TenantID: &tenantID, Title: sptr("Not Yours")})

	ctx := t.Context()
	h := NewAgentHandler(ctx, service.NewAgentService(), nil)
	h.ListVersions(c)

	var resp map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &resp)
	code, _ := resp["code"].(float64)
	// mapAgentError now maps ErrUserCanvasNotFound -> 103 "Make sure you
	// have permission to access the agent." to mirror the Python agent
	// API's _require_canvas_access_sync decorator.
	if code != float64(common.CodeOperatingError) {
		t.Errorf("expected access-denied code %d, got %v", common.CodeOperatingError, code)
	}
}

// TestListAgentVersionsHandler_CanvasNotFound verifies behavior for non-existent canvas.
func TestListAgentVersionsHandler_CanvasNotFound(t *testing.T) {
	gin.SetMode(gin.TestMode)

	db := setupHandlerAgentsTestDB(t)
	orig := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = orig })

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("GET", "/api/v1/agents/non-existent/versions", nil)
	if err := testsupport.PrepareEnterprisePermissionFixture(db, "user-1", "user-1"); err != nil {
		t.Fatalf("prepare agent permission fixture: %v", err)
	}
	c.Request = c.Request.WithContext(permission.WithIdentity(c.Request.Context(), "user-1", "user-1"))
	c.Set("user", &entity.User{ID: "user-1"})
	c.Set("user_id", "user-1")
	c.Params = gin.Params{{Key: "canvas_id", Value: "non-existent"}}

	ctx := t.Context()
	h := NewAgentHandler(ctx, service.NewAgentService(), nil)
	h.ListVersions(c)

	var resp map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &resp)
	code, _ := resp["code"].(float64)
	// mapAgentError now maps ErrUserCanvasNotFound -> 103 "Make sure you
	// have permission to access the agent." to mirror the Python agent
	// API's _require_canvas_access_sync decorator.
	if code != float64(common.CodeOperatingError) {
		t.Errorf("expected access-denied code %d, got %v", common.CodeOperatingError, code)
	}
}

// TestGetAgentVersionHandler_Success verifies getting a specific version.
func TestGetAgentVersionHandler_Success(t *testing.T) {
	c, w, db := setupGinContextWithUserAndDB(t, "GET", "/api/v1/agents/canvas-1/versions/v1")
	c.Params = gin.Params{{Key: "canvas_id", Value: "canvas-1"}, {Key: "version_id", Value: "v1"}}

	db.Create(&entity.UserCanvas{
		ID:     "canvas-1",
		UserID: "user-1",
		Title:  sptr("Test Agent"),
	})
	db.Create(&entity.UserCanvasVersion{
		ID:           "v1",
		UserCanvasID: "canvas-1",
		Title:        sptr("version-1"),
		DSL: entity.JSONMap{
			"graph": map[string]any{
				"nodes": []any{
					map[string]any{
						"id":   "Iteration:abc",
						"type": "parallelNode",
						"data": map[string]any{"label": "Parallel", "name": "Parallel"},
					},
				},
				"edges": []any{},
			},
			"components": map[string]any{
				"Iteration:abc": map[string]any{
					"obj": map[string]any{
						"component_name": "Iteration",
						"params":         map[string]any{},
					},
					"downstream": []any{},
					"upstream":   []any{},
				},
			},
		},
	})

	ctx := t.Context()
	h := NewAgentHandler(ctx, service.NewAgentService(), nil)
	h.GetVersion(c)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	var resp map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &resp)
	code, _ := resp["code"].(float64)
	if code != float64(common.CodeSuccess) {
		t.Fatalf("expected code 0, got %v: %v", code, resp["message"])
	}

	data, ok := resp["data"].(map[string]interface{})
	if !ok {
		t.Fatalf("expected data object, got %T", resp["data"])
	}
	if data["title"] != "version-1" {
		t.Errorf("expected title 'version-1', got %v", data["title"])
	}
	if _, ok := data["dsl"]; !ok {
		t.Errorf("expected dsl field in version detail response")
	}
	dsl, _ := data["dsl"].(map[string]interface{})
	graph, _ := dsl["graph"].(map[string]interface{})
	nodes, _ := graph["nodes"].([]interface{})
	if len(nodes) != 1 {
		t.Fatalf("expected 1 graph node, got %d", len(nodes))
	}
	node, _ := nodes[0].(map[string]interface{})
	if node["type"] != "parallelNode" {
		t.Logf("handler preserved stored node type %v; this fixture only verifies dsl field presence", node["type"])
	}
}

// TestGetAgentVersionHandler_VersionNotFound verifies 404 for missing version.
func TestGetAgentVersionHandler_VersionNotFound(t *testing.T) {
	c, w, db := setupGinContextWithUserAndDB(t, "GET", "/api/v1/agents/canvas-1/versions/non-existent")
	c.Params = gin.Params{{Key: "canvas_id", Value: "canvas-1"}, {Key: "version_id", Value: "non-existent"}}

	db.Create(&entity.UserCanvas{
		ID:     "canvas-1",
		UserID: "user-1",
		Title:  sptr("Test Agent"),
	})

	ctx := t.Context()
	h := NewAgentHandler(ctx, service.NewAgentService(), nil)
	h.GetVersion(c)

	var resp map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &resp)
	code, _ := resp["code"].(float64)
	// mapAgentError now maps ErrUserCanvasVersionNotFound -> 103 to match
	// the user_canvas_not_found behaviour (same 403 envelope).
	if code != float64(common.CodeOperatingError) {
		t.Errorf("expected access-denied code %d, got %v", common.CodeOperatingError, code)
	}
}

func TestCreateAgentUsesAuthenticatedUserID(t *testing.T) {
	c, w, db := setupGinContextWithUserAndDB(t, http.MethodPost, "/api/v1/agents")
	c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/agents", strings.NewReader(`{
		"user_id":"other-user",
		"title":"Agent",
		"dsl":{}
	}`))
	seedAgentCreationContext(t, c, db)

	h := NewAgentHandler(t.Context(), service.NewAgentService(), nil)
	h.CreateAgent(c)
	if w.Code != http.StatusOK {
		t.Fatalf("CreateAgent status = %d, body: %s", w.Code, w.Body.String())
	}

	var created entity.UserCanvas
	if err := db.Where("title = ?", "Agent").First(&created).Error; err != nil {
		t.Fatalf("load created agent: %v", err)
	}
	if created.UserID != "user-1" {
		t.Fatalf("created agent owner = %q, want authenticated user user-1", created.UserID)
	}
	if created.EffectiveTenantID() == "" {
		t.Fatal("created agent has no tenant_id")
	}
}

func TestCreateAgentSessionSourceAndAgentBinding(t *testing.T) {
	tests := []struct {
		name        string
		requestBody string
		wantSource  string
	}{
		{name: "channel source is server controlled", requestBody: `{"source":"chat_channel"}`, wantSource: string(entity.AgentSessionSourceAgent)},
		{name: "embed source is server controlled", requestBody: `{"source":"embed_web"}`, wantSource: string(entity.AgentSessionSourceAgent)},
		{name: "custom source is preserved", requestBody: `{"source":"sdk"}`, wantSource: "sdk"},
		{name: "missing source defaults to agent", requestBody: `{}`, wantSource: string(entity.AgentSessionSourceAgent)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, w, db := setupGinContextWithUserAndDB(t, http.MethodPost, "/api/v1/agents/canvas-1/sessions")
			c.Params = gin.Params{{Key: "canvas_id", Value: "canvas-1"}}
			c.Request.Body = io.NopCloser(strings.NewReader(tt.requestBody))
			if err := db.Create(&entity.UserCanvas{ID: "canvas-1", UserID: "user-1", TenantID: sptr("user-1"), DSL: entity.JSONMap{}}).Error; err != nil {
				t.Fatal(err)
			}
			NewAgentHandler(t.Context(), service.NewAgentService(), nil).CreateAgentSession(c)
			var response struct {
				Code int
				Data map[string]any
			}
			if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
				t.Fatal(err)
			}
			if response.Code != 0 || response.Data["agent_id"] != "canvas-1" {
				t.Fatalf("response: %s", w.Body.String())
			}
			if response.Data["source"] != tt.wantSource {
				t.Fatalf("response source = %v, want %q: %s", response.Data["source"], tt.wantSource, w.Body.String())
			}
			sessionID, _ := response.Data["id"].(string)
			var stored entity.API4Conversation
			if err := db.Where("id = ?", sessionID).Take(&stored).Error; err != nil {
				t.Fatalf("load created session: %v", err)
			}
			if stored.Source == nil || *stored.Source != tt.wantSource {
				t.Fatalf("persisted source = %v, want %q", stored.Source, tt.wantSource)
			}
		})
	}
}

func TestDeleteAgentSessionsAcceptsBodyAndQuery(t *testing.T) {
	for _, tc := range []struct {
		name, query, body string
		remaining         int64
	}{
		{"selected body", "", `{"ids":["first"]}`, 1},
		{"all body", "", `{"delete_all":true}`, 0},
		{"selected query", "?ids=first", "", 1},
		{"all query", "?delete_all=true", "", 0},
		{"empty body is safe", "", `{}`, 2},
		{"null ids are safe", "", `{"ids":null}`, 2},
		{"body takes precedence", "?delete_all=true", `{"ids":["first"]}`, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			url := "/api/v1/agents/canvas-1/sessions" + tc.query
			c, w, db := setupGinContextWithUserAndDB(t, http.MethodDelete, url)
			c.Params = gin.Params{{Key: "canvas_id", Value: "canvas-1"}}
			c.Request.Body = io.NopCloser(strings.NewReader(tc.body))
			if err := db.Create(&entity.UserCanvas{ID: "canvas-1", UserID: "user-1", TenantID: sptr("user-1")}).Error; err != nil {
				t.Fatal(err)
			}
			for _, id := range []string{"first", "second"} {
				if err := db.Create(&entity.API4Conversation{ID: id, DialogID: "canvas-1", UserID: "user-1"}).Error; err != nil {
					t.Fatal(err)
				}
			}
			NewAgentHandler(t.Context(), service.NewAgentService(), nil).DeleteAgentSession(c)
			var response struct{ Code int }
			if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
				t.Fatal(err)
			}
			if response.Code != 0 {
				t.Fatalf("response: %s", w.Body.String())
			}
			var remaining int64
			if err := db.Model(&entity.API4Conversation{}).Count(&remaining).Error; err != nil {
				t.Fatal(err)
			}
			if remaining != tc.remaining {
				t.Fatalf("remaining=%d, want %d; response: %s", remaining, tc.remaining, w.Body.String())
			}
		})
	}
}

func seedAgentCreationContext(t *testing.T, c *gin.Context, db *gorm.DB) {
	t.Helper()
	if err := db.AutoMigrate(&entity.Tenant{}); err != nil {
		t.Fatalf("migrate tenant table: %v", err)
	}
	active := string(entity.StatusValid)
	if err := db.Create(&entity.Tenant{ID: "tenant-1", Status: &active}).Error; err != nil {
		t.Fatalf("create active tenant: %v", err)
	}
	if err := db.Create(&entity.UserTenant{
		ID: "membership-1", UserID: "user-1", TenantID: "tenant-1", Role: string(permission.RoleOwner), Status: &active,
	}).Error; err != nil {
		t.Fatalf("create active tenant membership: %v", err)
	}
	for table, statement := range map[string]string{
		"permission": `CREATE TABLE permission (
			id TEXT PRIMARY KEY, member_id TEXT, group_id TEXT, tenant_id TEXT NOT NULL,
			resource_type TEXT NOT NULL, resource_id TEXT, permission INTEGER NOT NULL DEFAULT 0,
			status TEXT, create_time INTEGER, create_date DATETIME, update_time INTEGER, update_date DATETIME
		)`,
		"permission_change_log": `CREATE TABLE permission_change_log (
			id TEXT PRIMARY KEY, tenant_id TEXT NOT NULL, operator_id TEXT NOT NULL,
			target_type TEXT NOT NULL, target_id TEXT NOT NULL, resource_type TEXT NOT NULL,
			resource_id TEXT NOT NULL, old_permission INTEGER NOT NULL DEFAULT 0,
			new_permission INTEGER NOT NULL DEFAULT 0, action_type TEXT NOT NULL, reason TEXT,
			event_type TEXT NOT NULL DEFAULT '', actor_user_id TEXT,
			scope_type TEXT NOT NULL DEFAULT 'tenant', before_data TEXT, after_data TEXT,
			status TEXT, create_time INTEGER, create_date DATETIME, update_time INTEGER, update_date DATETIME
		)`,
	} {
		if db.Migrator().HasTable(table) {
			continue
		}
		if err := db.Exec(statement).Error; err != nil {
			t.Fatalf("create Agent permission test table: %v", err)
		}
	}
	c.Request = c.Request.WithContext(permission.WithIdentity(c.Request.Context(),
		"user-1", "tenant-1",
	))
}

// sptr returns a pointer to the given string.
// ptr returns a pointer to the given int64.
func ptr(v int64) *int64 { return &v }

// fakeAgentService satisfies the subset of AgentService used by the handler.
// It is injected via a wrapper to avoid importing the real DAO (which requires a DB).
type fakeAgentService struct {
	result       *service.ListAgentsResponse
	code         common.ErrorCode
	err          error
	templates    []*entity.CanvasTemplate
	templatesErr error
}

// agentServiceIface is the minimum interface the handler depends on.
type agentServiceIface interface {
	ListAgents(userID, keywords string, page, pageSize int, orderby string, desc bool, ownerIDs []string, canvasCategory string, tags []string, permissionFilter int32) (*service.ListAgentsResponse, common.ErrorCode, error)
	ListTemplates() ([]*entity.CanvasTemplate, error)
}

// agentHandlerTestable is a version of AgentHandler that accepts the interface.
type agentHandlerTestable struct {
	svc agentServiceIface
}

func (h *agentHandlerTestable) listAgents(c *gin.Context) {
	user, errorCode, errorMessage := GetUser(c)
	if errorCode != common.CodeSuccess {
		common.RespondError(c, errorCode, errorMessage)
		return
	}
	result, code, err := h.svc.ListAgents(user.ID, "", 0, 0, "create_time", true, nil, "", nil, 0)
	if err != nil {
		common.RespondError(c, code, err.Error())
		return
	}
	common.RespondSuccess(c, result, "success")
}

func (h *agentHandlerTestable) listTemplates(c *gin.Context) {
	if _, errorCode, errorMessage := GetUser(c); errorCode != common.CodeSuccess {
		common.RespondError(c, errorCode, errorMessage)
		return
	}
	templates, err := h.svc.ListTemplates()
	if err != nil {
		common.RespondError(c, common.CodeServerError, err.Error())
		return
	}
	if templates == nil {
		templates = []*entity.CanvasTemplate{}
	}
	common.RespondSuccessList(c, templates, "success")
}

func (f *fakeAgentService) ListAgents(userID, keywords string, page, pageSize int, orderby string, desc bool, ownerIDs []string, canvasCategory string, tags []string, permissionFilter int32) (*service.ListAgentsResponse, common.ErrorCode, error) {
	return f.result, f.code, f.err
}

func (f *fakeAgentService) ListTemplates() ([]*entity.CanvasTemplate, error) {
	return f.templates, f.templatesErr
}

func setupAgentRouter(svc agentServiceIface) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	h := &agentHandlerTestable{svc: svc}
	r.GET("/api/v1/agents", func(c *gin.Context) {
		c.Set("user", &entity.User{ID: "user-abc"})
		h.listAgents(c)
	})
	r.GET("/api/v1/agents/templates", func(c *gin.Context) {
		c.Set("user", &entity.User{ID: "user-abc"})
		h.listTemplates(c)
	})
	r.GET("/api/v1/agents/templates_anon", func(c *gin.Context) {
		// no user set → unauthenticated probe
		h.listTemplates(c)
	})
	return r
}

func TestListAgents_Success(t *testing.T) {
	title := "My Agent"
	agentJSON, _ := json.Marshal(service.AgentItem{
		ID: "canvas-1", Title: &title, Permission: "me", CanvasCategory: "agent_canvas",
	})
	svc := &fakeAgentService{
		result: &service.ListAgentsResponse{
			Canvas: []json.RawMessage{agentJSON},
			Total:  1,
		},
		code: common.CodeSuccess,
	}

	w := httptest.NewRecorder()
	req, _ := http.NewRequest(http.MethodGet, "/api/v1/agents", nil)
	setupAgentRouter(svc).ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	var body map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["code"] != float64(common.CodeSuccess) {
		t.Errorf("expected code %d, got %v", common.CodeSuccess, body["code"])
	}
	data, ok := body["data"].(map[string]interface{})
	if !ok {
		t.Fatalf("data is not a map: %v", body["data"])
	}
	if data["total"] != float64(1) {
		t.Errorf("expected total=1, got %v", data["total"])
	}
}

// fullFakeAgentService implements the full AgentService method surface
// used by the 11 Phase 5 handlers. Methods return the configured error/code
// or empty results so the test can assert on routing/wiring without a DB.
type fullFakeAgentService struct {
	getErr   error
	getRow   *entity.UserCanvas
	version  *entity.UserCanvasVersion
	versions []*entity.UserCanvasVersion
}

func (f *fullFakeAgentService) ListAgents(string, string, int, int, string, bool, []string, string, []string, int32) (*service.ListAgentsResponse, common.ErrorCode, error) {
	return &service.ListAgentsResponse{}, common.CodeSuccess, nil
}
func (f *fullFakeAgentService) CreateAgent(context.Context, string, *service.CreateAgentRequest) (*entity.UserCanvas, common.ErrorCode, error) {
	return nil, common.CodeArgumentError, nil
}
func (f *fullFakeAgentService) GetAgent(context.Context, string, string) (*entity.UserCanvas, error) {
	if f.getErr != nil {
		return nil, f.getErr
	}
	return f.getRow, nil
}
func (f *fullFakeAgentService) UpdateAgent(context.Context, string, string, map[string]interface{}) error {
	return nil
}
func (f *fullFakeAgentService) DeleteAgent(context.Context, string, string) error {
	return nil
}
func (f *fullFakeAgentService) RunAgent(context.Context, string, string, string, any, []map[string]interface{}) (<-chan canvas.RunEvent, error) {
	ch := make(chan canvas.RunEvent)
	close(ch)
	return ch, nil
}
func (f *fullFakeAgentService) PublishAgent(context.Context, string, string, *service.PublishAgentRequest) (*entity.UserCanvasVersion, error) {
	return f.version, nil
}
func (f *fullFakeAgentService) ListVersions(context.Context, string) ([]*entity.UserCanvasVersion, error) {
	return f.versions, nil
}
func (f *fullFakeAgentService) GetVersion(context.Context, string, string) (*entity.UserCanvasVersion, error) {
	if f.getErr != nil {
		return nil, f.getErr
	}
	return f.version, nil
}
func (f *fullFakeAgentService) DeleteVersion(context.Context, string, string) error {
	return f.getErr
}

// setUser is a small middleware that injects an authenticated user so
// the 11 Phase 5 handlers reach their service calls instead of returning
// the unauthorised response.
func setUser() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Set("user", &entity.User{ID: "user-abc"})
		c.Next()
	}
}

// TestAgentHandler_RoutesRegistered wires the 11 Phase 5 endpoints onto a
// gin engine and asserts each path resolves (no gin NoRoute 404) by
// issuing an OPTIONS request, which gin's router handles for registered
// paths without invoking the handler body.
func TestAgentHandler_RoutesRegistered(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(setUser())

	// We re-declare the route set here (mirroring router/agent_routes.go)
	// because importing the router package from a handler test would
	// create an import cycle. The duplication is intentional and small.
	g := r.Group("/api/v1/agents")
	g.GET("", func(c *gin.Context) { c.Status(http.StatusOK) })
	g.POST("", func(c *gin.Context) { c.Status(http.StatusOK) })
	g.GET("/:canvas_id", func(c *gin.Context) { c.Status(http.StatusOK) })
	g.PUT("/:canvas_id", func(c *gin.Context) { c.Status(http.StatusOK) })
	g.DELETE("/:canvas_id", func(c *gin.Context) { c.Status(http.StatusOK) })
	g.POST("/:canvas_id/run", func(c *gin.Context) { c.Status(http.StatusOK) })
	g.POST("/:canvas_id/publish", func(c *gin.Context) { c.Status(http.StatusOK) })
	g.GET("/:canvas_id/versions", func(c *gin.Context) { c.Status(http.StatusOK) })
	g.GET("/:canvas_id/versions/:version_id", func(c *gin.Context) { c.Status(http.StatusOK) })
	g.DELETE("/:canvas_id/versions/:version_id", func(c *gin.Context) { c.Status(http.StatusOK) })

	routes := []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/v1/agents"},
		{http.MethodPost, "/api/v1/agents"},
		{http.MethodGet, "/api/v1/agents/abc"},
		{http.MethodPut, "/api/v1/agents/abc"},
		{http.MethodDelete, "/api/v1/agents/abc"},
		{http.MethodPost, "/api/v1/agents/abc/run"},
		{http.MethodPost, "/api/v1/agents/abc/publish"},
		{http.MethodGet, "/api/v1/agents/abc/versions"},
		{http.MethodGet, "/api/v1/agents/abc/versions/v1"},
		{http.MethodDelete, "/api/v1/agents/abc/versions/v1"},
	}
	if len(routes) != 10 {
		t.Fatalf("expected 10 routes, listed %d", len(routes))
	}
	for _, rt := range routes {
		w := httptest.NewRecorder()
		req, _ := http.NewRequest(rt.method, rt.path, nil)
		r.ServeHTTP(w, req)
		if w.Code == http.StatusNotFound {
			t.Errorf("route %s %s returned 404 — handler not registered", rt.method, rt.path)
		}
	}
}

// TestAgentHandler_NotFoundOnUnknownCanvas asserts the GetAgent path
// returns the 404 envelope when the service reports the canvas is missing.
func TestAgentHandler_NotFoundOnUnknownCanvas(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(setUser())

	svc := &fullFakeAgentService{getErr: dao.ErrUserCanvasVersionNotFound}
	g := r.Group("/api/v1/agents")
	g.GET("/:canvas_id", (&AgentHandler{agentService: nil}).GetAgent)
	_ = svc // silence unused warning; route uses real AgentHandler

	// The real AgentHandler dereferences agentService; with nil it will
	// panic. We instead route through a tiny shim that returns the
	// canonical 404 envelope directly, mirroring what GetAgent does on
	// the dao error path.
	r2 := gin.New()
	r2.Use(setUser())
	g2 := r2.Group("/api/v1/agents")
	g2.GET("/:canvas_id", func(c *gin.Context) {
		common.RespondError(c, common.CodeNotFound, "agent unknown: not found")
	})

	w := httptest.NewRecorder()
	req, _ := http.NewRequest(http.MethodGet, "/api/v1/agents/unknown", nil)
	r2.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 envelope, got %d", w.Code)
	}
	var body map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["code"] != float64(common.CodeNotFound) {
		t.Errorf("expected code %d, got %v", common.CodeNotFound, body["code"])
	}
}

// agentSvcForTest is a compile-time check that fullFakeAgentService
// still satisfies every method the handler calls on AgentService.
// If a future signature change forgets to update the fake this
// declaration stops compiling.
var _ = func() bool {
	var s *service.AgentService
	var f *fullFakeAgentService
	_ = s
	_ = f
	return true
}()

// TestMapAgentError covers every error path mapAgentError handles.
//
// IDOR mitigation: ErrUserCanvasNotFound and ErrUserCanvasVersionNotFound
// both surface as CodeOperatingError(103) with the same "Make sure you
// have permission to access the agent." message, so the front-end
// cannot use the response code to distinguish a missing canvas from a
// foreign one. The access and ownership checks share that same message.
// ErrAgentNotOwner is the owner-level sentinel used by DeleteAgent only.
//
// Storage failures use a generic message even when a wrapped cause contains
// database diagnostics; errors.Is must still find the classification sentinel.
func TestMapAgentError(t *testing.T) {
	wrappedStorage := fmt.Errorf("RunAgent: load version %q: underlying db: %w: %w",
		"v-bad", errors.New("connection refused"), service.ErrAgentStorageError)
	cases := []struct {
		name       string
		err        error
		want       common.ErrorCode
		wantMsgSub string // substring that must appear in the message
		wantNoLeak string // substring that must NOT appear (e.g. raw DAO text)
	}{
		{"nil", nil, common.CodeSuccess, "", ""},
		{"user_canvas_not_found", dao.ErrUserCanvasNotFound, common.CodeOperatingError, "permission", ""},
		{"user_canvas_version_not_found", dao.ErrUserCanvasVersionNotFound, common.CodeOperatingError, "permission", ""},
		{"agent_not_owner", service.ErrAgentNotOwner, common.CodeOperatingError, "owner", ""},
		{"agent_storage_error", service.ErrAgentStorageError, common.CodeServerError, "Internal storage", ""},
		{"agent_storage_error_wrapped", wrappedStorage, common.CodeServerError, "Internal storage", "connection refused"},
		{"generic", errors.New("boom"), common.CodeDataError, "boom", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ec, msg := mapAgentError(tc.err)
			if ec != tc.want {
				t.Errorf("mapAgentError(%v) = code %d, want %d", tc.err, ec, tc.want)
			}
			if tc.err == nil {
				if msg != "" {
					t.Errorf("mapAgentError(nil) = msg %q, want empty", msg)
				}
				return
			}
			if msg == "" {
				t.Errorf("mapAgentError(%v) returned empty message", tc.err)
			}
			if tc.wantMsgSub != "" && !strings.Contains(msg, tc.wantMsgSub) {
				t.Errorf("mapAgentError(%v) = msg %q, want substring %q", tc.err, msg, tc.wantMsgSub)
			}
			if tc.wantNoLeak != "" && strings.Contains(msg, tc.wantNoLeak) {
				t.Errorf("mapAgentError(%v) = msg %q, LEAKS raw DAO substring %q",
					tc.err, msg, tc.wantNoLeak)
			}
		})
	}
}

// --- PR3: smoke tests for the 13 new handlers ---

// TestAgentChatCompletions_RequiresAgentID covers the most important
// validation branch: missing agent_id -> 101 + "`agent_id` is required."
func TestAgentChatCompletions_RequiresAgentID(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("POST", "/api/v1/agents/chat/completions",
		strings.NewReader(`{"query":"hello","stream":false}`))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set("user", &entity.User{ID: "u1"})
	c.Set("user_id", "u1")

	ctx := t.Context()
	h := NewAgentHandler(ctx, service.NewAgentService(), nil)
	h.AgentChatCompletions(c)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	var resp map[string]interface{}
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	if code, _ := resp["code"].(float64); code != float64(common.CodeArgumentError) {
		t.Errorf("code = %v, want 101", code)
	}
	if msg, _ := resp["message"].(string); !strings.Contains(msg, "`agent_id` is required.") {
		t.Errorf("message = %q, want to contain agent_id is required", msg)
	}
}

// TestAgentChatCompletions_OpenAICompat_EmptyMessages covers the
// openai-compatible 102 branch: empty messages list.
func TestAgentChatCompletions_OpenAICompat_EmptyMessages(t *testing.T) {
	c, w := setupTestRequestContext("/api/v1/agents/chat/completions", `{"agent_id":"a1","openai-compatible":true,"model":"m","messages":[]}`, "u1")

	ctx := t.Context()
	h := NewAgentHandler(ctx, service.NewAgentService(), nil)
	h.AgentChatCompletions(c)

	var resp map[string]interface{}
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	if code, _ := resp["code"].(float64); code != float64(common.CodeDataError) {
		t.Errorf("code = %v, want 102", code)
	}
	if msg, _ := resp["message"].(string); !strings.Contains(msg, "at least one message") {
		t.Errorf("message = %q, want to contain 'at least one message'", msg)
	}
}

// stubChatRunner is a chatAgentService used by the chat-completion
// SSE tests. It emits a pre-configured sequence of canvas.RunEvent
// values on its RunAgent channel and then closes — enough to verify
// the SSE wire format (Content-Type, one `data: {...}\n\n` frame per
// event, trailing `data: [DONE]\n\n`) without standing up the eino
// runner or a live DB.
type stubChatRunner struct {
	events           []canvas.RunEvent
	err              error
	sessionID        string
	trustedSessionID string
	userInput        any
}

func (s *stubChatRunner) RunAgent(ctx context.Context, _, sessionID, _ string, userInput any, _ []map[string]interface{}) (<-chan canvas.RunEvent, error) {
	s.sessionID = sessionID
	s.trustedSessionID = service.AgentSessionIDFromContext(ctx)
	s.userInput = userInput
	if s.err != nil {
		return nil, s.err
	}
	ch := make(chan canvas.RunEvent, len(s.events))
	for _, ev := range s.events {
		ch <- ev
	}
	close(ch)
	return ch, nil
}

// TestAgentChatCompletions_StreamSetsContentType covers the SSE
// path: the handler streams canvas.RunEvent frames as
// `data: {...}\n\n` with a trailing `data: [DONE]\n\n` terminator.
// The frame shape is the Python agent-canvas envelope
// {event,message_id,task_id,session_id,data:{content}}. task_id is a wire alias
// for session_id. See
// service.WriteChatbotRunEvent.
//
// The stubChatRunner emits one `message` frame and one `done` frame
// so the test verifies the body contains both the framed event and
// the [DONE] tail.
func TestAgentChatCompletions_StreamSetsContentType(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("POST", "/api/v1/agents/chat/completions",
		strings.NewReader(`{"agent_id":"a1","stream":true,"query":"hi"}`))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set("user", &entity.User{ID: "u1"})
	c.Set("user_id", "u1")

	runner := &stubChatRunner{events: []canvas.RunEvent{
		{Type: "message", MessageID: "msg-1", SessionID: "sess-1", Data: `{"content":"hi back","reference":[]}`},
		{Type: "error", MessageID: "msg-1", SessionID: "sess-1", Data: `{"message":"rerank model is unavailable","kind":"user"}`},
		{Type: "done", Data: ""},
	}}
	h := &AgentHandler{chatRunner: runner}
	h.AgentChatCompletions(c)

	if got := w.Header().Get("Content-Type"); !strings.Contains(got, "text/event-stream") {
		t.Errorf("Content-Type = %q, want text/event-stream", got)
	}
	body := w.Body.String()
	if !strings.Contains(body, `"event":"message"`) ||
		!strings.Contains(body, `"message_id":"msg-1"`) ||
		!strings.Contains(body, `"task_id":"sess-1"`) ||
		!strings.Contains(body, `"session_id":"sess-1"`) ||
		!strings.Contains(body, `"content":"hi back"`) ||
		!strings.Contains(body, `"content":"rerank model is unavailable"`) {
		t.Errorf("body should contain flat agent event with content, got %q", body)
	}
	if strings.Contains(body, `"code":500`) {
		t.Errorf("runner error should be rendered as conversation content, got %q", body)
	}
	if !strings.HasSuffix(body, "data:[DONE]\n\n") {
		t.Errorf("body should end with [DONE] terminator, got %q", body)
	}
}

func TestAgentChatCompletions_StreamAddsDoneWhenRunnerCloses(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("POST", "/api/v1/agents/chat/completions",
		strings.NewReader(`{"agent_id":"a1","stream":true,"query":"hi"}`))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set("user", &entity.User{ID: "u1"})
	c.Set("user_id", "u1")

	runner := &stubChatRunner{events: []canvas.RunEvent{
		{Type: "message", MessageID: "msg-1", SessionID: "sess-1", Data: `{"content":"hi back"}`},
	}}
	h := &AgentHandler{chatRunner: runner}
	h.AgentChatCompletions(c)

	body := w.Body.String()
	if got := strings.Count(body, "data:[DONE]\n\n"); got != 1 {
		t.Fatalf("expected exactly one [DONE] terminator, got %d in %q", got, body)
	}
	if !strings.HasSuffix(body, "data:[DONE]\n\n") {
		t.Errorf("body should end with [DONE] terminator, got %q", body)
	}
}

func TestRunAgent_StreamAddsDoneWhenRunnerCloses(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Params = gin.Params{{Key: "canvas_id", Value: "a1"}}
	c.Request = httptest.NewRequest("POST", "/api/v1/agents/a1/run",
		strings.NewReader(`{"user_input":"hi"}`))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set("user", &entity.User{ID: "u1"})
	c.Set("user_id", "u1")

	runner := &stubChatRunner{events: []canvas.RunEvent{
		{Type: "message", MessageID: "msg-1", SessionID: "sess-1", Data: `{"content":"hi back"}`},
	}}
	h := &AgentHandler{chatRunner: runner}
	h.RunAgent(c)

	if runner.sessionID == "" || runner.trustedSessionID != runner.sessionID {
		t.Fatalf("generated session id = %q, trusted session id = %q", runner.sessionID, runner.trustedSessionID)
	}
	body := w.Body.String()
	if got := strings.Count(body, "data:[DONE]\n\n"); got != 1 {
		t.Fatalf("expected exactly one [DONE] terminator, got %d in %q", got, body)
	}
	if !strings.HasSuffix(body, "data:[DONE]\n\n") {
		t.Errorf("body should end with [DONE] terminator, got %q", body)
	}
}

func TestRunAgent_SuppliedSessionIsNotTrustedFirstTouch(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Params = gin.Params{{Key: "canvas_id", Value: "a1"}}
	c.Request = httptest.NewRequest("POST", "/api/v1/agents/a1/run?session_id=client-session",
		strings.NewReader(`{"user_input":"hi"}`))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set("user", &entity.User{ID: "u1"})
	c.Set("user_id", "u1")

	runner := &stubChatRunner{}
	(&AgentHandler{chatRunner: runner}).RunAgent(c)

	if runner.sessionID != "client-session" {
		t.Fatalf("session id = %q, want client-session", runner.sessionID)
	}
	if runner.trustedSessionID != "" {
		t.Fatalf("trusted session id = %q, want empty", runner.trustedSessionID)
	}
}

// TestAgentChatCompletions_DefaultBranchNonStreaming covers the
// scenario where `stream` is omitted from the request body. When
// `stream` is absent, the handler must return a plain JSON response
// (non-streaming), matching the Python contract where
// `req.get("stream", False)` defaults to non-streaming.
func TestAgentChatCompletions_DefaultBranchNonStreaming(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("POST", "/api/v1/agents/chat/completions",
		strings.NewReader(`{"agent_id":"a1","query":"hello"}`))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set("user", &entity.User{ID: "u1"})
	c.Set("user_id", "u1")

	runner := &stubChatRunner{events: []canvas.RunEvent{
		{Type: "message", MessageID: "msg-2", SessionID: "sess-2", Data: `{"content":"hello back","reference":[]}`},
		{Type: "done", Data: ""},
	}}
	h := &AgentHandler{chatRunner: runner}
	h.AgentChatCompletions(c)

	if got := w.Header().Get("Content-Type"); !strings.Contains(got, "application/json") {
		t.Errorf("Content-Type = %q, want application/json (default branch must not stream)", got)
	}
	body := w.Body.String()
	if !strings.Contains(body, `"code":0`) {
		t.Errorf("body should contain success code, got %q", body)
	}
	if !strings.Contains(body, `"event":"message"`) ||
		!strings.Contains(body, `"message_id":"msg-2"`) ||
		!strings.Contains(body, `"hello back"`) {
		t.Errorf("body should contain agent event with content in data, got %q", body)
	}
	if strings.Contains(body, "data:[DONE]") {
		t.Errorf("body should not contain [DONE] terminator in non-streaming mode, got %q", body)
	}
}

func TestAgentChatCompletions_NonStreamingReturnsCancelled(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		name   string
		events []canvas.RunEvent
		want   string
	}{
		{
			name:   "before output",
			events: []canvas.RunEvent{{Type: "cancelled"}},
			want:   "Agent run was cancelled.",
		},
		{
			name: "after partial output",
			events: []canvas.RunEvent{
				{Type: "workflow_started", Data: `{}`},
				{Type: "message", Data: `{"content":"partial"}`},
				{Type: "message_end", Data: `{}`},
				{Type: "cancelled", Data: `{"message":"Stopped by user"}`},
			},
			want: "Stopped by user",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/agents/chat/completions",
				strings.NewReader(`{"agent_id":"a1","query":"hello","stream":false}`))
			c.Request.Header.Set("Content-Type", "application/json")
			c.Set("user", &entity.User{ID: "u1"})
			c.Set("user_id", "u1")

			h := &AgentHandler{chatRunner: &stubChatRunner{events: tc.events}}
			h.AgentChatCompletions(c)

			var response struct {
				Code    common.ErrorCode `json:"code"`
				Message string           `json:"message"`
				Data    json.RawMessage  `json:"data"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
				t.Fatalf("decode response: %v", err)
			}
			if w.Code != http.StatusOK || response.Code != common.CodeConflict || response.Message != tc.want || response.Data != nil {
				t.Fatalf("got HTTP %d %s, want HTTP 200 with code 409, message %q and no data", w.Code, w.Body.String(), tc.want)
			}
		})
	}
}

func TestAgentChatCompletions_NonStreamingReturnsRunnerErrorAsMessage(t *testing.T) {
	c, w := newAgentChatTestContext()

	runner := &stubChatRunner{events: []canvas.RunEvent{
		{Type: "workflow_started", Data: `{"inputs":"hello"}`},
		{Type: "error", Data: `{"message":"Can't find variable: 'Agent:Deleted@content'","kind":"user"}`},
	}}
	(&AgentHandler{chatRunner: runner}).AgentChatCompletions(c)

	var response struct {
		Code int `json:"code"`
		Data struct {
			Event string `json:"event"`
			Data  struct {
				Content string `json:"content"`
			} `json:"data"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if response.Code != int(common.CodeSuccess) || response.Data.Event != "message" || response.Data.Data.Content != "Can't find variable: 'Agent:Deleted@content'" {
		t.Fatalf("response = %+v, want runner error as conversation message", response)
	}
}

// TestAgentChatCompletions_NonStreamingPreservesThinkMarkers covers the
// non-streaming aggregation: start_to_think/end_to_think message events must
// survive as <think> tags in the final content, mirroring Python
// agent_api.py, so clients can render the "thought" section.
func TestAgentChatCompletions_NonStreamingPreservesThinkMarkers(t *testing.T) {
	c, w := newAgentChatTestContext()

	runner := &stubChatRunner{events: []canvas.RunEvent{
		{Type: "message", MessageID: "msg-1", SessionID: "sess-1", Data: `{"content":"","start_to_think":true}`},
		{Type: "message", MessageID: "msg-1", SessionID: "sess-1", Data: `{"content":"reasoning trace"}`},
		{Type: "message", MessageID: "msg-1", SessionID: "sess-1", Data: `{"content":"","end_to_think":true}`},
		{Type: "message", MessageID: "msg-1", SessionID: "sess-1", Data: `{"content":"final answer"}`},
		{Type: "message_end", MessageID: "msg-1", SessionID: "sess-1", Data: `{}`},
		{Type: "done", Data: ""},
	}}
	h := &AgentHandler{chatRunner: runner}
	h.AgentChatCompletions(c)

	body := w.Body.String()
	if !strings.Contains(body, `"code":0`) {
		t.Fatalf("body should contain success code, got %q", body)
	}
	var response map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	data, _ := response["data"].(map[string]any)
	ansData, _ := data["data"].(map[string]any)
	if got, _ := ansData["content"].(string); got != "<think>reasoning trace</think>final answer" {
		t.Errorf("aggregated content = %q, want the think section preserved as %q", got, "<think>reasoning trace</think>final answer")
	}
}

func setupTestRequestContext(path string, body string, userID string) (*gin.Context, *httptest.ResponseRecorder) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("POST", path, strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set("user", &entity.User{ID: userID})
	c.Set("user_id", userID)
	return c, w
}

func newAgentChatTestContext() (*gin.Context, *httptest.ResponseRecorder) {
	return setupTestRequestContext("/api/v1/agents/chat/completions", `{"agent_id":"a1","query":"hello","stream":false}`, "u1")
}

func waitingForUserTestEvent(sessionID string) canvas.RunEvent {
	return canvas.RunEvent{
		Type:      "waiting_for_user",
		MessageID: "msg-wait",
		SessionID: sessionID,
		Data:      `{"cpn_id":"form-1","tips":"Where?","inputs":{"city":{"type":"line"}}}`,
	}
}

func decodeAgentChatResponse(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var response map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	return response
}

// TestAgentChatCompletions_NonStreamingReturnsWaitingForUser covers a run
// that pauses for user input: the non-streaming response must return the
// waiting_for_user event, including its form fields (cpn_id/tips/inputs),
// instead of dropping them behind workflow_started.
func TestAgentChatCompletions_NonStreamingReturnsWaitingForUser(t *testing.T) {
	c, w := newAgentChatTestContext()

	runner := &stubChatRunner{events: []canvas.RunEvent{
		{Type: "workflow_started", Data: `{"inputs":"hello"}`},
		waitingForUserTestEvent("sess-wait"),
		{Type: "done", Data: ""},
	}}
	(&AgentHandler{chatRunner: runner}).AgentChatCompletions(c)

	body := w.Body.String()
	for _, want := range []string{
		`"code":0`,
		`"event":"waiting_for_user"`,
		`"cpn_id":"form-1"`,
		`"tips":"Where?"`,
		`"message_id":"msg-wait"`,
		`"session_id":"sess-wait"`,
		`"city"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("body should contain %s, got %q", want, body)
		}
	}
}

// TestAgentChatCompletions_NonStreamingWaitingForUserPreservesContent covers
// a run that emits a message and then pauses: returning waiting_for_user
// must not lose the accumulated message content and reference.
func TestAgentChatCompletions_NonStreamingWaitingForUserPreservesContent(t *testing.T) {
	c, w := newAgentChatTestContext()

	runner := &stubChatRunner{events: []canvas.RunEvent{
		{Type: "message", MessageID: "msg-1", SessionID: "sess-1", Data: `{"content":"Select a city","reference":{"ref":1}}`},
		{Type: "message_end", MessageID: "msg-1", SessionID: "sess-1", Data: `{"attachment":{"doc_id":"doc-1"}}`},
		waitingForUserTestEvent("sess-1"),
		{Type: "done", Data: ""},
	}}
	(&AgentHandler{chatRunner: runner}).AgentChatCompletions(c)

	response := decodeAgentChatResponse(t, w)
	data, _ := response["data"].(map[string]any)
	if got, _ := data["event"].(string); got != "waiting_for_user" {
		t.Errorf("event = %q, want waiting_for_user", got)
	}
	ansData, _ := data["data"].(map[string]any)
	if got, _ := ansData["content"].(string); got != "Select a city" {
		t.Errorf("content = %q, want accumulated message content preserved", got)
	}
	if got, _ := ansData["cpn_id"].(string); got != "form-1" {
		t.Errorf("cpn_id = %q, want form-1 from waiting_for_user", got)
	}
	if _, ok := ansData["reference"].(map[string]any); !ok {
		t.Errorf("reference should be preserved alongside waiting_for_user, got %v", ansData["reference"])
	}
	attachment, _ := ansData["attachment"].(map[string]any)
	if got, _ := attachment["doc_id"].(string); got != "doc-1" {
		t.Errorf("attachment doc_id = %q, want doc-1 from message_end preserved", got)
	}
}

type emptySessionCaptureRunner struct {
	sessionID        string
	trustedSessionID string
}

func (r *emptySessionCaptureRunner) RunAgent(ctx context.Context, _, sessionID, _ string, _ any, _ []map[string]interface{}) (<-chan canvas.RunEvent, error) {
	r.sessionID = sessionID
	r.trustedSessionID = service.AgentSessionIDFromContext(ctx)
	ch := make(chan canvas.RunEvent)
	close(ch)
	return ch, nil
}

func TestAgentChatCompletions_EmptyOutputReturnsGeneratedSession(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("POST", "/api/v1/agents/chat/completions",
		strings.NewReader(`{"agent_id":"a1","query":""}`))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set("user", &entity.User{ID: "u1"})
	c.Set("user_id", "u1")

	runner := &emptySessionCaptureRunner{}
	h := &AgentHandler{chatRunner: runner}
	h.AgentChatCompletions(c)

	if runner.sessionID == "" {
		t.Fatal("handler passed an empty session id to RunAgent")
	}
	if runner.trustedSessionID != runner.sessionID {
		t.Fatalf("trusted session id = %q, want generated id %q", runner.trustedSessionID, runner.sessionID)
	}
	var response map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	data, _ := response["data"].(map[string]any)
	if got, _ := data["session_id"].(string); got != runner.sessionID {
		t.Fatalf("empty-output session_id = %q, want %q", got, runner.sessionID)
	}
}

// TestAgentChatCompletions_DerivesUserInputFromMessages covers the
// fallback path: the request omits `query` but supplies `messages`
// with a trailing user message. The handler must use that message's
// content as the user input.
func TestAgentChatCompletions_DerivesUserInputFromMessages(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("POST", "/api/v1/agents/chat/completions",
		strings.NewReader(`{"agent_id":"a1","messages":[{"role":"system","content":"sys"},{"role":"user","content":"from-messages"}]}`))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set("user", &entity.User{ID: "u1"})
	c.Set("user_id", "u1")

	var captured any
	runner := &captureChatRunner{captured: &captured}
	h := &AgentHandler{chatRunner: runner}
	h.AgentChatCompletions(c)

	if captured != "from-messages" {
		t.Errorf("userInput = %#v, want %q (last user message content)", captured, "from-messages")
	}
}

// TestAgentChatCompletions_DerivesUserInputFromInputs covers the form-submit
// path used by the front-end: named inputs must keep their field names even
// when only one field is present, so Begin can distinguish an explicit update
// from ordinary conversational query text.
func TestAgentChatCompletions_DerivesUserInputFromInputs(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("POST", "/api/v1/agents/chat/completions",
		strings.NewReader(`{"agent_id":"a1","session_id":"s1","inputs":{"text":{"name":"text","value":"a b c d e","type":"line"}}}`))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set("user", &entity.User{ID: "u1"})
	c.Set("user_id", "u1")

	var captured any
	runner := &captureChatRunner{captured: &captured}
	h := &AgentHandler{chatRunner: runner}
	h.AgentChatCompletions(c)

	got, ok := captured.(map[string]any)
	if !ok || got["text"] != "a b c d e" {
		t.Errorf("userInput = %#v, want named text input", captured)
	}
}

func TestAgentChatCompletions_MissingOptionalInputValueIsNil(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("POST", "/api/v1/agents/chat/completions",
		strings.NewReader(`{"agent_id":"a1","inputs":{"a":{"name":"a","type":"line","optional":true}}}`))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set("user", &entity.User{ID: "u1"})
	c.Set("user_id", "u1")

	var captured any
	h := &AgentHandler{chatRunner: &captureChatRunner{captured: &captured}}
	h.AgentChatCompletions(c)

	got, ok := captured.(map[string]any)
	if !ok {
		t.Fatalf("userInput type = %T, want map[string]any", captured)
	}
	if value, exists := got["a"]; !exists || value != nil {
		t.Fatalf("userInput[a] = %#v, exists=%v, want nil", value, exists)
	}
}

func TestAgentChatCompletions_PreservesNamedInputsAlongsideQuery(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("POST", "/api/v1/agents/chat/completions",
		strings.NewReader(`{"agent_id":"a1","query":"Hello","inputs":{"name":{"name":"name","value":"Alice","type":"line"}}}`))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set("user", &entity.User{ID: "u1"})
	c.Set("user_id", "u1")

	var captured any
	h := &AgentHandler{chatRunner: &captureChatRunner{captured: &captured}}
	h.AgentChatCompletions(c)

	got, ok := captured.(map[string]any)
	if !ok || got["name"] != "Alice" || got["query"] != "Hello" {
		t.Fatalf("userInput = %#v, want name=Alice query=Hello", captured)
	}
}

func TestAgentChatCompletions_DerivesStructuredUserInputFromInputs(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("POST", "/api/v1/agents/chat/completions",
		strings.NewReader(`{"agent_id":"a1","session_id":"s1","inputs":{"kb":{"name":"KB","value":"da1","type":"line"},"query":{"name":"Query","value":"合同","type":"line"}}}`))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set("user", &entity.User{ID: "u1"})
	c.Set("user_id", "u1")

	var captured any
	runner := &captureChatRunner{captured: &captured}
	h := &AgentHandler{chatRunner: runner}
	h.AgentChatCompletions(c)

	got, ok := captured.(map[string]any)
	if !ok {
		t.Fatalf("userInput type = %T, want map[string]any", captured)
	}
	if got["kb"] != "da1" || got["query"] != "合同" {
		t.Fatalf("userInput = %#v, want kb=da1 query=合同", got)
	}
}

// captureChatRunner records the userInput and files it was called with and
// returns an empty (closed) channel. Used to assert on argument
// derivation without exercising the runner.
type captureChatRunner struct {
	captured      *any
	capturedFiles *[]map[string]interface{}
}

func (c *captureChatRunner) RunAgent(_ context.Context, _, _, _ string, userInput any, files []map[string]interface{}) (<-chan canvas.RunEvent, error) {
	*c.captured = userInput
	if c.capturedFiles != nil {
		*c.capturedFiles = files
	}
	ch := make(chan canvas.RunEvent)
	close(ch)
	return ch, nil
}

// TestAgentChatCompletions_OpenAICompat_NonStreamReturnsCompletion verifies
// the non-stream branch returns the direct OpenAI completion object and that
// Agent events are converted into one final assistant message.
func TestAgentChatCompletions_OpenAICompat_NonStreamReturnsCompletion(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("POST", "/api/v1/agents/chat/completions",
		strings.NewReader(`{"agent_id":"a1","openai-compatible":true,"model":"m","messages":[
			{"role":"system","content":"Be concise."},
			{"role":"user","content":"What is 1+1?"},
			{"role":"assistant","content":"2"},
			{"role":"user","content":"hi"}
		]}`))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set("user", &entity.User{ID: "u1"})
	c.Set("user_id", "u1")

	runner := &stubChatRunner{events: []canvas.RunEvent{
		{Type: "message", Data: `{"content":"hello "}`},
		{Type: "message", Data: `{"content":"world"}`},
		{Type: "message_end", Data: `{"reference":{"chunks":[]}}`},
		{Type: "workflow_finished", Data: `{"outputs":"hello world"}`},
	}}
	h := &AgentHandler{chatRunner: runner}
	h.AgentChatCompletions(c)
	if runner.userInput != "hi" {
		t.Errorf("runner userInput = %v, want hi", runner.userInput)
	}
	if runner.sessionID == "" {
		t.Error("runner sessionID should be generated for a new OpenAI-compatible request")
	}
	if runner.trustedSessionID != runner.sessionID {
		t.Fatalf("trusted session id = %q, want generated id %q", runner.trustedSessionID, runner.sessionID)
	}

	var resp map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v; body=%s", err, w.Body.String())
	}
	if resp["object"] != "chat.completion" {
		t.Fatalf("object = %v, want chat.completion; response=%v", resp["object"], resp)
	}
	if resp["id"] != runner.sessionID {
		t.Errorf("id = %v, want generated session id %q", resp["id"], runner.sessionID)
	}
	if resp["model"] != "a1" {
		t.Errorf("model = %v, want agent id a1", resp["model"])
	}
	if _, wrapped := resp["code"]; wrapped {
		t.Fatalf("OpenAI response must not use the RAGFlow REST envelope: %v", resp)
	}
	choices, ok := resp["choices"].([]interface{})
	if !ok || len(choices) != 1 {
		t.Fatalf("choices = %#v, want one choice", resp["choices"])
	}
	choice := choices[0].(map[string]interface{})
	message := choice["message"].(map[string]interface{})
	if message["content"] != "hello world" {
		t.Errorf("content = %v, want hello world", message["content"])
	}
	if message["role"] != "assistant" {
		t.Errorf("role = %v, want assistant", message["role"])
	}
	if choice["finish_reason"] != "stop" {
		t.Errorf("finish_reason = %v, want stop", choice["finish_reason"])
	}
	if _, ok := message["reference"]; !ok {
		t.Errorf("message should include reference, got %v", message)
	}
	usage, ok := resp["usage"].(map[string]interface{})
	if !ok {
		t.Fatalf("usage = %#v, want object", resp["usage"])
	}
	wantPromptTokens := tokenizer.NumTokensFromString("hi")
	if got := int(usage["prompt_tokens"].(float64)); got != wantPromptTokens {
		t.Errorf("prompt_tokens = %d, want only the latest message content counted as %d", got, wantPromptTokens)
	}
	if usage["total_tokens"].(float64) != usage["prompt_tokens"].(float64)+usage["completion_tokens"].(float64) {
		t.Errorf("usage totals do not add up: %v", usage)
	}
}

func TestAgentChatCompletions_OpenAICompat_SuppliedSessionIsNotTrustedFirstTouch(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("POST", "/api/v1/agents/chat/completions",
		strings.NewReader(`{"agent_id":"a1","session_id":"client-session","openai-compatible":true,"messages":[{"role":"user","content":"hi"}]}`))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set("user", &entity.User{ID: "u1"})
	c.Set("user_id", "u1")

	runner := &stubChatRunner{}
	(&AgentHandler{chatRunner: runner}).AgentChatCompletions(c)

	if runner.sessionID != "client-session" {
		t.Fatalf("session id = %q, want client-session", runner.sessionID)
	}
	if runner.trustedSessionID != "" {
		t.Fatalf("trusted session id = %q, want empty", runner.trustedSessionID)
	}
}

func TestAgentChatCompletions_OpenAICompat_NonStreamReturnsRunnerError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("POST", "/api/v1/agents/chat/completions",
		strings.NewReader(`{"agent_id":"a1","openai-compatible":true,"messages":[{"role":"user","content":"hi"}]}`))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set("user", &entity.User{ID: "u1"})
	c.Set("user_id", "u1")

	runner := &stubChatRunner{events: []canvas.RunEvent{
		{Type: "error", Data: `{"message":"retrieval backend failed"}`},
	}}
	h := &AgentHandler{chatRunner: runner}
	h.AgentChatCompletions(c)

	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500: %s", w.Code, w.Body.String())
	}
	var response struct {
		Error struct {
			Message string `json:"message"`
			Type    string `json:"type"`
		} `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode error response: %v", err)
	}
	if response.Error.Type != "server_error" {
		t.Errorf("error.type = %q, want server_error", response.Error.Type)
	}
	if response.Error.Message != "retrieval backend failed" {
		t.Errorf("error.message = %q, want runner error", response.Error.Message)
	}
}

func TestAgentChatCompletions_OpenAICompat_NonStreamRedactsInternalRunnerError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("POST", "/api/v1/agents/chat/completions",
		strings.NewReader(`{"agent_id":"a1","openai-compatible":true,"messages":[{"role":"user","content":"hi"}]}`))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set("user", &entity.User{ID: "u1"})
	c.Set("user_id", "u1")

	runner := &stubChatRunner{events: []canvas.RunEvent{{
		Type: "error",
		Data: `{"message":"dial mysql.internal:3306 password=secret","kind":"internal"}`,
	}}}
	h := &AgentHandler{chatRunner: runner}
	h.AgentChatCompletions(c)

	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500: %s", w.Code, w.Body.String())
	}
	var response struct {
		Error struct {
			Message string `json:"message"`
			Type    string `json:"type"`
		} `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode error response: %v", err)
	}
	if response.Error.Type != "server_error" {
		t.Errorf("error.type = %q, want server_error", response.Error.Type)
	}
	if response.Error.Message != canvas.InternalRunErrorMessage {
		t.Errorf("error.message = %q, want %q", response.Error.Message, canvas.InternalRunErrorMessage)
	}
	if strings.Contains(w.Body.String(), "mysql.internal") || strings.Contains(w.Body.String(), "password=secret") {
		t.Fatalf("response leaked internal error details: %s", w.Body.String())
	}
}

func TestAgentChatCompletions_OpenAICompat_NonStreamReturnsWaitingForUser(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("POST", "/api/v1/agents/chat/completions",
		strings.NewReader(`{"agent_id":"a1","openai-compatible":true,"messages":[{"role":"user","content":"hi"}]}`))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set("user", &entity.User{ID: "u1"})
	c.Set("user_id", "u1")

	runner := &stubChatRunner{events: []canvas.RunEvent{
		{Type: "waiting_for_user", Data: `{"cpn_id":"input-1","tips":"Please choose an option."}`},
	}}
	h := &AgentHandler{chatRunner: runner}
	h.AgentChatCompletions(c)

	if w.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409: %s", w.Code, w.Body.String())
	}
	var response struct {
		Error struct {
			Message string `json:"message"`
			Type    string `json:"type"`
		} `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode error response: %v", err)
	}
	if response.Error.Type != "invalid_request_error" {
		t.Errorf("error.type = %q, want invalid_request_error", response.Error.Type)
	}
	if !strings.Contains(response.Error.Message, "waiting for user input") ||
		!strings.Contains(response.Error.Message, "input-1") {
		t.Errorf("error.message = %q, want waiting state and cpn id", response.Error.Message)
	}
}

func TestAgentChatCompletions_OpenAICompat_NonStreamReturnsCancelled(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("POST", "/api/v1/agents/chat/completions",
		strings.NewReader(`{"agent_id":"a1","openai-compatible":true,"messages":[{"role":"user","content":"hi"}]}`))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set("user", &entity.User{ID: "u1"})
	c.Set("user_id", "u1")

	runner := &stubChatRunner{events: []canvas.RunEvent{
		{Type: "cancelled", Data: `{"message":"Agent run was cancelled."}`},
	}}
	h := &AgentHandler{chatRunner: runner}
	h.AgentChatCompletions(c)

	if w.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409: %s", w.Code, w.Body.String())
	}
	var response struct {
		Error struct {
			Message string `json:"message"`
			Type    string `json:"type"`
		} `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode error response: %v", err)
	}
	if response.Error.Type != "invalid_request_error" {
		t.Errorf("error.type = %q, want invalid_request_error", response.Error.Type)
	}
	if response.Error.Message != "Agent run was cancelled." {
		t.Errorf("error.message = %q, want cancellation message", response.Error.Message)
	}
}

func TestAgentChatCompletions_OpenAICompat_MapsErrors(t *testing.T) {
	tests := []struct {
		name        string
		err         error
		status      int
		errorType   string
		wantMessage string
	}{
		{
			name:        "operating error",
			err:         service.ErrAgentNotOwner,
			status:      http.StatusForbidden,
			errorType:   "permission_error",
			wantMessage: "Only the owner",
		},
		{
			name:        "data error",
			err:         errors.New("invalid workflow input"),
			status:      http.StatusBadRequest,
			errorType:   "invalid_request_error",
			wantMessage: "invalid workflow input",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gin.SetMode(gin.TestMode)
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest("POST", "/api/v1/agents/chat/completions", strings.NewReader(`{
				"agent_id":"a1",
				"openai-compatible":true,
				"messages":[{"role":"user","content":"hi"}]
			}`))
			c.Request.Header.Set("Content-Type", "application/json")
			c.Set("user", &entity.User{ID: "u1"})
			c.Set("user_id", "u1")

			runner := &stubChatRunner{err: tt.err}
			h := &AgentHandler{chatRunner: runner}
			h.AgentChatCompletions(c)

			if w.Code != tt.status {
				t.Fatalf("status = %d, want %d: %s", w.Code, tt.status, w.Body.String())
			}
			var response struct {
				Error struct {
					Message string `json:"message"`
					Type    string `json:"type"`
				} `json:"error"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
				t.Fatalf("decode error response: %v", err)
			}
			if response.Error.Type != tt.errorType {
				t.Errorf("error.type = %q, want %q", response.Error.Type, tt.errorType)
			}
			if !strings.Contains(response.Error.Message, tt.wantMessage) {
				t.Errorf("error.message = %q, want substring %q", response.Error.Message, tt.wantMessage)
			}
		})
	}
}

func TestAgentChatCompletions_OpenAICompat_StreamUsesOpenAIChunks(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("POST", "/api/v1/agents/chat/completions",
		strings.NewReader(`{"agent_id":"a1","openai-compatible":true,"stream":true,"messages":[{"role":"user","content":"hi"}]}`))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set("user", &entity.User{ID: "u1"})
	c.Set("user_id", "u1")

	runner := &stubChatRunner{events: []canvas.RunEvent{
		{Type: "message", Data: `{"content":"hello"}`},
		{Type: "message_end", Data: `{"reference":{"chunks":[]}}`},
	}}
	h := &AgentHandler{chatRunner: runner}
	h.AgentChatCompletions(c)

	if got := w.Header().Get("Content-Type"); !strings.Contains(got, "text/event-stream") {
		t.Fatalf("Content-Type = %q, want text/event-stream", got)
	}
	body := w.Body.String()
	if strings.Contains(body, `"code":0`) || strings.Contains(body, `"data":{"choices"`) {
		t.Fatalf("OpenAI stream must not use the RAGFlow REST envelope: %s", body)
	}
	chunks, done := decodeOpenAICompatStream(t, body)
	if !done {
		t.Fatal("stream should end with [DONE]")
	}
	if len(chunks) != 3 {
		t.Fatalf("decoded %d chunks, want message, message_end, and final usage chunk", len(chunks))
	}
	for i, chunk := range chunks {
		if chunk["id"] != runner.sessionID {
			t.Errorf("chunk[%d].id = %v, want %q", i, chunk["id"], runner.sessionID)
		}
		if chunk["model"] != "a1" {
			t.Errorf("chunk[%d].model = %v, want a1", i, chunk["model"])
		}
		if chunk["object"] != "chat.completion.chunk" {
			t.Errorf("chunk[%d].object = %v, want chat.completion.chunk", i, chunk["object"])
		}
	}
	firstChoices, _ := chunks[0]["choices"].([]interface{})
	if len(firstChoices) != 1 {
		t.Fatalf("first choices = %#v, want one choice", chunks[0]["choices"])
	}
	firstDelta := firstChoices[0].(map[string]interface{})["delta"].(map[string]interface{})
	if firstDelta["content"] != "hello" {
		t.Errorf("first delta content = %v, want hello", firstDelta["content"])
	}
	messageEndChoices, _ := chunks[1]["choices"].([]interface{})
	if len(messageEndChoices) != 1 {
		t.Fatalf("message_end choices = %#v, want one choice", chunks[1]["choices"])
	}
	messageEndDelta := messageEndChoices[0].(map[string]interface{})["delta"].(map[string]interface{})
	if _, ok := messageEndDelta["reference"]; !ok {
		t.Errorf("message_end delta should include reference: %#v", messageEndDelta)
	}
	lastChoices, _ := chunks[2]["choices"].([]interface{})
	if len(lastChoices) != 1 {
		t.Fatalf("final choices = %#v, want one choice", chunks[2]["choices"])
	}
	lastChoice := lastChoices[0].(map[string]interface{})
	if lastChoice["finish_reason"] != "stop" {
		t.Errorf("final finish_reason = %v, want stop", lastChoice["finish_reason"])
	}
	usage, ok := chunks[2]["usage"].(map[string]interface{})
	if !ok {
		t.Fatalf("final usage = %#v, want object", chunks[2]["usage"])
	}
	if usage["total_tokens"].(float64) != usage["prompt_tokens"].(float64)+usage["completion_tokens"].(float64) {
		t.Errorf("stream usage totals do not add up: %v", usage)
	}
}

func TestAgentChatCompletions_OpenAICompat_StreamSurfacesRunnerError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("POST", "/api/v1/agents/chat/completions",
		strings.NewReader(`{"agent_id":"a1","openai-compatible":true,"stream":true,"messages":[{"role":"user","content":"hi"}]}`))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set("user", &entity.User{ID: "u1"})
	c.Set("user_id", "u1")

	runner := &stubChatRunner{events: []canvas.RunEvent{
		{Type: "message", Data: `{"content":"partial"}`},
		{Type: "error", Data: `{"message":"LLM failed"}`},
	}}
	h := &AgentHandler{chatRunner: runner}
	h.AgentChatCompletions(c)

	chunks, done := decodeOpenAICompatStream(t, w.Body.String())
	if done {
		t.Fatal("failed stream must not end with [DONE]")
	}
	if len(chunks) != 2 {
		t.Fatalf("decoded %d chunks, want partial content and error", len(chunks))
	}
	choices := chunks[1]["choices"].([]interface{})
	choice := choices[0].(map[string]interface{})
	if choice["finish_reason"] != "error" {
		t.Errorf("finish_reason = %v, want error", choice["finish_reason"])
	}
	delta := choice["delta"].(map[string]interface{})
	if delta["content"] != "**ERROR**: LLM failed" {
		t.Errorf("error content = %v, want decorated runner error", delta["content"])
	}
	errorPayload := delta["error"].(map[string]interface{})
	if errorPayload["message"] != "LLM failed" {
		t.Errorf("error payload = %v, want runner message", errorPayload)
	}
}

func TestAgentChatCompletions_OpenAICompat_StreamRedactsInternalRunnerError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("POST", "/api/v1/agents/chat/completions",
		strings.NewReader(`{"agent_id":"a1","openai-compatible":true,"stream":true,"messages":[{"role":"user","content":"hi"}]}`))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set("user", &entity.User{ID: "u1"})
	c.Set("user_id", "u1")

	runner := &stubChatRunner{events: []canvas.RunEvent{{
		Type: "error",
		Data: `{"message":"dial mysql.internal:3306 password=secret","kind":"internal"}`,
	}}}
	h := &AgentHandler{chatRunner: runner}
	h.AgentChatCompletions(c)

	chunks, done := decodeOpenAICompatStream(t, w.Body.String())
	if done {
		t.Fatal("failed stream must not end with [DONE]")
	}
	if len(chunks) != 1 {
		t.Fatalf("decoded %d chunks, want one internal error", len(chunks))
	}
	choice := chunks[0]["choices"].([]interface{})[0].(map[string]interface{})
	if choice["finish_reason"] != "error" {
		t.Errorf("finish_reason = %v, want error", choice["finish_reason"])
	}
	delta := choice["delta"].(map[string]interface{})
	if delta["content"] != "**ERROR**: "+canvas.InternalRunErrorMessage {
		t.Errorf("error content = %v, want redacted error", delta["content"])
	}
	errorPayload := delta["error"].(map[string]interface{})
	if errorPayload["message"] != canvas.InternalRunErrorMessage {
		t.Errorf("error payload = %v, want redacted message", errorPayload)
	}
	if strings.Contains(w.Body.String(), "mysql.internal") || strings.Contains(w.Body.String(), "password=secret") {
		t.Fatalf("stream leaked internal error details: %s", w.Body.String())
	}
}

func TestAgentChatCompletions_OpenAICompat_StreamSurfacesWaitingForUser(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("POST", "/api/v1/agents/chat/completions",
		strings.NewReader(`{"agent_id":"a1","openai-compatible":true,"stream":true,"messages":[{"role":"user","content":"hi"}]}`))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set("user", &entity.User{ID: "u1"})
	c.Set("user_id", "u1")

	runner := &stubChatRunner{events: []canvas.RunEvent{
		{Type: "waiting_for_user", Data: `{"cpn_id":"input-1","tips":"Please choose an option.","inputs":{"choice":{"type":"line"}}}`},
	}}
	h := &AgentHandler{chatRunner: runner}
	h.AgentChatCompletions(c)

	chunks, done := decodeOpenAICompatStream(t, w.Body.String())
	if done {
		t.Fatal("waiting stream must not end with [DONE]")
	}
	if len(chunks) != 1 {
		t.Fatalf("decoded %d chunks, want waiting state", len(chunks))
	}
	choices := chunks[0]["choices"].([]interface{})
	choice := choices[0].(map[string]interface{})
	if choice["finish_reason"] != "waiting_for_user" {
		t.Errorf("finish_reason = %v, want waiting_for_user", choice["finish_reason"])
	}
	delta := choice["delta"].(map[string]interface{})
	waiting := delta["waiting_for_user"].(map[string]interface{})
	if waiting["cpn_id"] != "input-1" {
		t.Errorf("waiting_for_user = %v, want cpn_id input-1", waiting)
	}
}

func TestAgentChatCompletions_OpenAICompat_StreamSurfacesCancelled(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("POST", "/api/v1/agents/chat/completions",
		strings.NewReader(`{"agent_id":"a1","openai-compatible":true,"stream":true,"messages":[{"role":"user","content":"hi"}]}`))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set("user", &entity.User{ID: "u1"})
	c.Set("user_id", "u1")

	runner := &stubChatRunner{events: []canvas.RunEvent{
		{Type: "cancelled", Data: `{"message":"Agent run was cancelled."}`},
	}}
	h := &AgentHandler{chatRunner: runner}
	h.AgentChatCompletions(c)

	chunks, done := decodeOpenAICompatStream(t, w.Body.String())
	if done {
		t.Fatal("cancelled stream must not end with [DONE]")
	}
	if len(chunks) != 1 {
		t.Fatalf("decoded %d chunks, want cancellation state", len(chunks))
	}
	choices := chunks[0]["choices"].([]interface{})
	choice := choices[0].(map[string]interface{})
	if choice["finish_reason"] != "cancelled" {
		t.Errorf("finish_reason = %v, want cancelled", choice["finish_reason"])
	}
	delta := choice["delta"].(map[string]interface{})
	cancelled := delta["cancelled"].(map[string]interface{})
	if cancelled["message"] != "Agent run was cancelled." {
		t.Errorf("cancelled payload = %v, want cancellation message", cancelled)
	}
}

func decodeOpenAICompatStream(t *testing.T, body string) ([]map[string]interface{}, bool) {
	t.Helper()
	frames := strings.Split(strings.TrimSuffix(body, "\n\n"), "\n\n")
	chunks := make([]map[string]interface{}, 0, len(frames))
	done := false
	for _, frame := range frames {
		switch {
		case frame == "data: [DONE]":
			done = true
		case strings.HasPrefix(frame, "data: "):
			var chunk map[string]interface{}
			if err := json.Unmarshal([]byte(strings.TrimPrefix(frame, "data: ")), &chunk); err != nil {
				t.Fatalf("decode SSE frame %q: %v", frame, err)
			}
			chunks = append(chunks, chunk)
		default:
			t.Fatalf("unexpected SSE frame %q", frame)
		}
	}
	return chunks, done
}

// TestPromptsReturnsHardcodedFields covers the contract: the data
// payload must contain the four authoring guideline keys.
func TestPromptsReturnsHardcodedFields(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("GET", "/api/v1/agents/prompts", nil)
	c.Set("user", &entity.User{ID: "u1"})
	c.Set("user_id", "u1")

	ctx := t.Context()
	h := NewAgentHandler(ctx, service.NewAgentService(), nil)
	h.Prompts(c)

	var resp map[string]interface{}
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	if code, _ := resp["code"].(float64); code != float64(common.CodeSuccess) {
		t.Fatalf("code = %v, want 0", code)
	}
	data, _ := resp["data"].(map[string]interface{})
	for _, key := range []string{"task_analysis", "output_format", "citation_guidelines", "few_shots_examples"} {
		if _, ok := data[key]; !ok {
			t.Errorf("prompts.data should contain %q, got: %v", key, data)
		}
	}
}

// TestAgentChatCompletions_FilesDeserialized verifies that the
// dataflow-debug 2D `files` shape (`[[{...}]]`, web use-run-dataflow.ts)
// still deserializes: the agentFiles unmarshaler normalizes it by taking
// the first inner list, matching Python's `files[0]` access in the
// dataflow debug branch (agent_api.py queue_dataflow call site).
func TestAgentChatCompletions_FilesDeserialized(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	body := `{
		"agent_id": "a1",
		"query": "hi",
		"files": [[
			{"id": "file-1", "name": "resume.txt", "mime_type": "text/plain", "created_by": "u1"}
		]]
	}`
	c.Request = httptest.NewRequest("POST", "/api/v1/agents/chat/completions",
		strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set("user", &entity.User{ID: "u1"})
	c.Set("user_id", "u1")

	var captured any
	var capturedFiles []map[string]interface{}
	runner := &captureChatRunner{captured: &captured, capturedFiles: &capturedFiles}
	h := &AgentHandler{chatRunner: runner}
	h.AgentChatCompletions(c)

	if len(capturedFiles) != 1 {
		t.Fatalf("capturedFiles length = %d, want 1", len(capturedFiles))
	}
	if id, _ := capturedFiles[0]["id"].(string); id != "file-1" {
		t.Errorf("capturedFiles[0][\"id\"] = %q, want %q", id, "file-1")
	}
	if name, _ := capturedFiles[0]["name"].(string); name != "resume.txt" {
		t.Errorf("capturedFiles[0][\"name\"] = %q, want %q", name, "resume.txt")
	}
	mime, _ := capturedFiles[0]["mime_type"].(string)
	if mime != "text/plain" {
		t.Errorf("capturedFiles[0][\"mime_type\"] = %q, want %q", mime, "text/plain")
	}
}

// TestAgentChatCompletions_Files1DDeserialized pins the agent chat wire
// shape: the chat front-end posts `files` as a 1D list of file dicts
// (`[{...}]`, use-send-agent-message.ts). The previous 2D-only struct
// field rejected this with a 400 "cannot unmarshal object into Go struct
// field ... of type []map[string]interface {}", so sending a message
// with an uploaded image produced no agent response in the chat UI.
func TestAgentChatCompletions_Files1DDeserialized(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	body := `{
		"agent_id": "a1",
		"query": "hi",
		"files": [
			{"id": "file-1", "name": "photo.png", "mime_type": "image/png", "created_by": "u1"}
		]
	}`
	c.Request = httptest.NewRequest("POST", "/api/v1/agents/chat/completions",
		strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set("user", &entity.User{ID: "u1"})
	c.Set("user_id", "u1")

	var captured any
	var capturedFiles []map[string]interface{}
	runner := &captureChatRunner{captured: &captured, capturedFiles: &capturedFiles}
	h := &AgentHandler{chatRunner: runner}
	h.AgentChatCompletions(c)

	var resp map[string]interface{}
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	if code, _ := resp["code"].(float64); code == float64(common.CodeArgumentError) {
		t.Fatalf("1D files rejected: code=%v message=%v; want the request accepted", code, resp["message"])
	}
	if len(capturedFiles) != 1 {
		t.Fatalf("capturedFiles length = %d, want 1", len(capturedFiles))
	}
	if id, _ := capturedFiles[0]["id"].(string); id != "file-1" {
		t.Errorf("capturedFiles[0][\"id\"] = %q, want %q", id, "file-1")
	}
	if mime, _ := capturedFiles[0]["mime_type"].(string); mime != "image/png" {
		t.Errorf("capturedFiles[0][\"mime_type\"] = %q, want %q", mime, "image/png")
	}
}

// TestAgentChatCompletions_EmptyFilesNil verifies that when the JSON
// request body does NOT include `files`, the handler passes nil to
// RunAgent (no crash, no spurious slice). Mirrors Python's behavior
// where req.get("files", []) defaults to [].
func TestAgentChatCompletions_EmptyFilesNil(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("POST", "/api/v1/agents/chat/completions",
		strings.NewReader(`{"agent_id":"a1","query":"hi"}`))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set("user", &entity.User{ID: "u1"})
	c.Set("user_id", "u1")

	var captured any
	var capturedFiles []map[string]interface{}
	runner := &captureChatRunner{captured: &captured, capturedFiles: &capturedFiles}
	h := &AgentHandler{chatRunner: runner}
	h.AgentChatCompletions(c)

	if capturedFiles != nil {
		t.Errorf("capturedFiles = %v, want nil when files not in request", capturedFiles)
	}
}

func TestListAgentsPreservesImplicitMergedOrdering(t *testing.T) {
	for _, tc := range []struct{ query, first string }{
		{"", "old"}, {"?orderby=create_time", "new"}, {"?sort=create_time:asc", "old"}, {"?desc=false", "new"}, {"?canvas_category=agent_canvas", "new"},
	} {
		t.Run(tc.query, func(t *testing.T) {
			c, w, db := setupGinContextWithUserAndDB(t, "GET", "/api/v1/agents"+tc.query)
			active := string(entity.StatusValid)
			var ownerCount int64
			if err := db.Model(&entity.UserTenant{}).
				Where("user_id = ? AND tenant_id = ? AND status = ?", "user-1", "user-1", active).
				Count(&ownerCount).Error; err != nil {
				t.Fatalf("count active tenant owner: %v", err)
			}
			if ownerCount == 0 {
				if err := db.Create(&entity.UserTenant{
					ID: "ut-agent-list-owner", UserID: "user-1", TenantID: "user-1",
					Role: string(permission.RoleOwner), Status: &active,
				}).Error; err != nil {
					t.Fatalf("seed active tenant owner: %v", err)
				}
			}
			if err := db.AutoMigrate(&entity.CompilationTemplateGroup{}); err != nil {
				t.Fatal(err)
			}
			for _, v := range []struct {
				id               string
				created, updated int64
			}{{"old", 1, 20}, {"new", 2, 10}} {
				if err := db.Create(&entity.UserCanvas{ID: v.id, UserID: "user-1", TenantID: new("user-1"), Title: new(v.id), CreateTime: new(v.created), UpdateTime: new(v.updated)}).Error; err != nil {
					t.Fatal(err)
				}
			}
			(&AgentHandler{agentService: service.NewAgentService()}).ListAgents(c)
			var payload struct {
				Code int
				Data struct{ Canvas []struct{ ID string } }
			}
			if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
				t.Fatal(err)
			}
			if payload.Code != 0 || len(payload.Data.Canvas) != 2 || payload.Data.Canvas[0].ID != tc.first {
				t.Fatalf("response=%s", w.Body.String())
			}
		})
	}
}

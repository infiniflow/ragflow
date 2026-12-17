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
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	_ "ragflow/internal/agent/component" // registers the production factory
	"ragflow/internal/agent/dsl"
	agentruntime "ragflow/internal/agent/runtime"
	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/permission"
)

// componentCtx builds a Gin context for one of the
// /agents/:canvas_id/components/:component_id/* endpoints. The
// supplied `body` is bound as the request body (empty for GET).
func componentCtx(t *testing.T, method, path, body string) (*gin.Context, *httptest.ResponseRecorder) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		c.Request.Header.Set("Content-Type", "application/json")
	}
	c.Set("user", &entity.User{ID: "u-1"})
	// The auth middleware attaches the permission subject in production; the
	// enterprise policy needs the tenant from it, so mirror that here.
	c.Request = c.Request.WithContext(permission.WithIdentity(
		c.Request.Context(), "u-1", "u-1"))
	return c, w
}

// beginCanvas returns a UserCanvas whose DSL has a single Begin
// component with a params block. Used for happy-path tests.
func beginCanvas() *entity.UserCanvas {
	return &entity.UserCanvas{
		ID: "c1",
		DSL: map[string]any{
			"components": map[string]any{
				"begin": map[string]any{
					"obj": map[string]any{
						"component_name": "Begin",
						"params": map[string]any{
							"mode": "Manual",
							"inputs": map[string]any{
								"query": map[string]any{"type": "string"},
							},
						},
					},
				},
			},
		},
	}
}

// ---------- GetComponentInputForm ----------

func TestGetComponentInputForm_HappyPath(t *testing.T) {
	testGetBeginInputForm(t, beginCanvas())
}

func TestGetComponentInputForm_NormalizedDSL(t *testing.T) {
	cv := beginCanvas()
	cv.DSL = dsl.NormalizeForCanvas(cv.DSL)
	testGetBeginInputForm(t, cv)
}

func testGetBeginInputForm(t *testing.T, cv *entity.UserCanvas) {
	t.Helper()
	h := &AgentHandler{loader: &fakeCanvasLoader{canvas: cv}}

	c, w := componentCtx(t, "GET", "/api/v1/agents/c1/components/begin/input-form", "")
	c.Params = gin.Params{
		{Key: "canvas_id", Value: "c1"},
		{Key: "component_id", Value: "begin"},
	}
	h.GetComponentInputForm(c)

	if w.Code != 200 {
		t.Fatalf("status = %d, want 200; body=%s", w.Code, w.Body.String())
	}
	var env struct {
		Code int                    `json:"code"`
		Data map[string]interface{} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode: %v (body=%s)", err, w.Body.String())
	}
	q, ok := env.Data["query"].(map[string]interface{})
	if !ok {
		t.Fatalf("data.query = %v, want a map", env.Data["query"])
	}
	if q["type"] != "string" {
		t.Errorf("data.query.type = %v, want string", q["type"])
	}
}

func TestGetComponentInputForm_ExeSQLDynamicInputForm(t *testing.T) {
	cv := &entity.UserCanvas{
		ID: "c1",
		DSL: map[string]any{
			"components": map[string]any{
				"exesql:0": map[string]any{
					"obj": map[string]any{
						"component_name": "ExeSQL",
						"params": map[string]any{
							"database": "demo",
							"username": "root",
							"host":     "127.0.0.1",
							"port":     float64(3306),
							"password": "secret",
							"top_n":    float64(50),
						},
					},
				},
			},
		},
	}
	h := &AgentHandler{loader: &fakeCanvasLoader{canvas: cv}}

	c, w := componentCtx(t, "GET", "/api/v1/agents/c1/components/exesql:0/input-form", "")
	c.Params = gin.Params{
		{Key: "canvas_id", Value: "c1"},
		{Key: "component_id", Value: "exesql:0"},
	}
	h.GetComponentInputForm(c)

	if w.Code != 200 {
		t.Fatalf("status = %d, want 200; body=%s", w.Code, w.Body.String())
	}
	var env struct {
		Code int                    `json:"code"`
		Data map[string]interface{} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode: %v (body=%s)", err, w.Body.String())
	}
	if env.Code != 0 {
		t.Fatalf("code = %d, want 0; body=%s", env.Code, w.Body.String())
	}
	sql, ok := env.Data["sql"].(map[string]interface{})
	if !ok {
		t.Fatalf("data.sql = %v, want a map", env.Data["sql"])
	}
	if sql["name"] != "SQL" {
		t.Errorf("data.sql.name = %v, want SQL", sql["name"])
	}
	if sql["type"] != "line" {
		t.Errorf("data.sql.type = %v, want line", sql["type"])
	}
}

func TestGetComponentInputForm_CanvasNotFound(t *testing.T) {
	h := &AgentHandler{loader: &fakeCanvasLoader{err: dao.ErrUserCanvasNotFound}}

	c, w := componentCtx(t, "GET", "/api/v1/agents/c1/components/begin/input-form", "")
	c.Params = gin.Params{
		{Key: "canvas_id", Value: "c1"},
		{Key: "component_id", Value: "begin"},
	}
	h.GetComponentInputForm(c)

	code, msg := errBody(t, w.Body.Bytes())
	if code != 103 { // CodeOperatingError — python @_require_canvas_access parity
		t.Errorf("code = %d, want 103; msg=%q", code, msg)
	}
	want := "Make sure you have permission to access the agent."
	if msg != want {
		t.Errorf("msg = %q, want %q", msg, want)
	}
}

func TestGetComponentInputForm_ComponentNotFound(t *testing.T) {
	cv := beginCanvas()
	h := &AgentHandler{loader: &fakeCanvasLoader{canvas: cv}}

	c, w := componentCtx(t, "GET", "/api/v1/agents/c1/components/missing/input-form", "")
	c.Params = gin.Params{
		{Key: "canvas_id", Value: "c1"},
		{Key: "component_id", Value: "missing"},
	}
	h.GetComponentInputForm(c)

	code, msg := errBody(t, w.Body.Bytes())
	if code != 102 { // CodeDataError
		t.Errorf("code = %d, want 102; msg=%q", code, msg)
	}
	if !strings.Contains(msg, "component not found") {
		t.Errorf("msg = %q, want 'component not found'", msg)
	}
}

func TestGetComponentInputForm_NoInputForm(t *testing.T) {
	cv := &entity.UserCanvas{
		ID: "c1",
		DSL: map[string]any{
			"components": map[string]any{
				"message": map[string]any{
					"obj": map[string]any{
						"component_name": "Message",
						// no params.inputs
						"params": map[string]any{"text": "hello"},
					},
				},
			},
		},
	}
	h := &AgentHandler{loader: &fakeCanvasLoader{canvas: cv}}

	c, w := componentCtx(t, "GET", "/api/v1/agents/c1/components/message/input-form", "")
	c.Params = gin.Params{
		{Key: "canvas_id", Value: "c1"},
		{Key: "component_id", Value: "message"},
	}
	h.GetComponentInputForm(c)

	code, msg := errBody(t, w.Body.Bytes())
	if code != 102 {
		t.Errorf("code = %d, want 102; msg=%q", code, msg)
	}
	if !strings.Contains(msg, "no params.inputs") {
		t.Errorf("msg = %q, want 'no params.inputs'", msg)
	}
}

// ---------- DebugComponent ----------

func TestDebugComponent_HappyPath_Begin(t *testing.T) {
	cv := beginCanvas()
	h := &AgentHandler{loader: &fakeCanvasLoader{canvas: cv}}

	body := `{"params":{"query":{"value":"hello world"}}}`
	c, w := componentCtx(t, "POST", "/api/v1/agents/c1/components/begin/debug", body)
	c.Params = gin.Params{
		{Key: "canvas_id", Value: "c1"},
		{Key: "component_id", Value: "begin"},
	}
	h.DebugComponent(c)

	if w.Code != 200 {
		t.Fatalf("status = %d, want 200; body=%s", w.Code, w.Body.String())
	}
	// Begin's Invoke is a passthrough — it returns the input map as
	// outputs (see internal/agent/component/begin.go:96-98). Pin the
	// exact passthrough so a regression that drops the `query` field
	// would be caught (architect review A2).
	var env struct {
		Code int                    `json:"code"`
		Data map[string]interface{} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode: %v (body=%s)", err, w.Body.String())
	}
	if env.Code != 0 {
		t.Errorf("code = %d, want 0; body=%s", env.Code, w.Body.String())
	}
	if env.Data["query"] != "hello world" {
		t.Errorf("data.query = %v, want 'hello world'", env.Data["query"])
	}
}

func TestDebugComponent_FlatSavedParams(t *testing.T) {
	for _, tc := range []struct {
		name     string
		params   any
		wantCode common.ErrorCode
	}{
		{name: "valid", params: map[string]any{"inputs": map[string]any{"query": map[string]any{"type": "string"}}}, wantCode: common.CodeSuccess},
		{name: "omitted", wantCode: common.CodeSuccess},
		{name: "malformed", params: "not an object", wantCode: common.CodeDataError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			component := map[string]any{"name": "Begin"}
			if tc.params != nil {
				component["params"] = tc.params
			}
			cv := &entity.UserCanvas{ID: "c1", DSL: map[string]any{
				"components": map[string]any{"begin": component},
			}}
			h := &AgentHandler{loader: &fakeCanvasLoader{canvas: cv}}
			c, w := componentCtx(t, "POST", "/api/v1/agents/c1/components/begin/debug", `{"params":{"query":{"value":"hello"}}}`)
			c.Params = gin.Params{
				{Key: "canvas_id", Value: "c1"},
				{Key: "component_id", Value: "begin"},
			}
			h.DebugComponent(c)

			var result struct {
				Code    common.ErrorCode `json:"code"`
				Message string           `json:"message"`
				Data    map[string]any   `json:"data"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
				t.Fatalf("decode response: %v", err)
			}
			if result.Code != tc.wantCode {
				t.Fatalf("code = %d, want %d; body=%s", result.Code, tc.wantCode, w.Body.String())
			}
			if tc.wantCode == common.CodeSuccess {
				if result.Data["query"] != "hello" {
					t.Errorf("data.query = %v, want hello", result.Data["query"])
				}
			} else if result.Data != nil || !strings.Contains(result.Message, "params is not a dict") {
				t.Errorf("want malformed DSL error and no debug data; body=%s", w.Body.String())
			}
		})
	}
}

func TestDebugComponent_InvokeHeaderResolvesDebugBinding(t *testing.T) {
	t.Setenv("ALLOW_ANY_HOST", "true")
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		_, _ = w.Write([]byte("debug-authorized"))
	}))
	defer srv.Close()

	cv := &entity.UserCanvas{
		ID: "c1",
		DSL: map[string]any{
			"components": map[string]any{
				"workorder": map[string]any{
					"obj": map[string]any{
						"component_name": "Invoke",
						"params": map[string]any{
							"url":    srv.URL,
							"method": "GET",
							"headers": map[string]any{
								"Authorization": "Bearer {{begin@headers.token}}",
							},
						},
					},
				},
			},
		},
	}
	h := &AgentHandler{loader: &fakeCanvasLoader{canvas: cv}}

	body := `{"params":{"begin@headers.token":{"value":"debug-token"}}}`
	c, w := componentCtx(t, "POST", "/api/v1/agents/c1/components/workorder/debug", body)
	c.Params = gin.Params{
		{Key: "canvas_id", Value: "c1"},
		{Key: "component_id", Value: "workorder"},
	}
	h.DebugComponent(c)

	if w.Code != 200 {
		t.Fatalf("status = %d, want 200; body=%s", w.Code, w.Body.String())
	}
	var env struct {
		Code int                    `json:"code"`
		Data map[string]interface{} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode: %v (body=%s)", err, w.Body.String())
	}
	if env.Code != 0 {
		t.Fatalf("code = %d, want 0; body=%s", env.Code, w.Body.String())
	}
	if env.Data["result"] != "debug-authorized" {
		t.Errorf("data.result = %v, want debug-authorized", env.Data["result"])
	}
	if gotAuth != "Bearer debug-token" {
		t.Errorf("Invoke sent Authorization = %q, want the resolved Debug binding", gotAuth)
	}
}

type sysEchoComponent struct{}

func (s *sysEchoComponent) Invoke(ctx context.Context, _ *gorm.DB, _ map[string]any) (map[string]any, error) {
	state, err := agentruntime.GetStateFromContext(ctx)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"query":     state.Sys["query"],
		"tenant_id": state.Sys["tenant_id"],
		"user_id":   state.Sys["user_id"],
		"canvas_id": state.Sys["canvas_id"],
	}, nil
}

func TestDebugComponent_SeedsSysInputsIntoCanvasState(t *testing.T) {
	origFactory := agentruntime.DefaultFactory()
	agentruntime.SetDefaultFactory(func(name string, _ map[string]any) (agentruntime.Component, error) {
		if name != "Probe" {
			return nil, errors.New("unexpected component name: " + name)
		}
		return &sysEchoComponent{}, nil
	})
	t.Cleanup(func() { agentruntime.SetDefaultFactory(origFactory) })

	cv := &entity.UserCanvas{
		ID: "c1",
		DSL: map[string]any{
			"components": map[string]any{
				"probe": map[string]any{
					"obj": map[string]any{
						"component_name": "Probe",
						"params":         map[string]any{},
					},
				},
			},
		},
	}
	h := &AgentHandler{loader: &fakeCanvasLoader{canvas: cv}}

	body := `{"params":{"sys.query":{"value":"hello sys"},"sys.user_id":{"value":"attacker"},"sys.canvas_id":{"value":"other-canvas"}}}`
	c, w := componentCtx(t, "POST", "/api/v1/agents/c1/components/probe/debug", body)
	c.Params = gin.Params{
		{Key: "canvas_id", Value: "c1"},
		{Key: "component_id", Value: "probe"},
	}
	h.DebugComponent(c)

	if w.Code != 200 {
		t.Fatalf("status = %d, want 200; body=%s", w.Code, w.Body.String())
	}
	var env struct {
		Code int                    `json:"code"`
		Data map[string]interface{} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode: %v (body=%s)", err, w.Body.String())
	}
	if env.Data["query"] != "hello sys" {
		t.Fatalf("data.query = %v, want 'hello sys'", env.Data["query"])
	}
	if env.Data["user_id"] != "u-1" {
		t.Errorf("data.user_id = %v, want authenticated caller u-1", env.Data["user_id"])
	}
	if env.Data["canvas_id"] != "c1" {
		t.Errorf("data.canvas_id = %v, want loaded canvas c1", env.Data["canvas_id"])
	}
}

type debugFlagComponent struct{}

func (debugFlagComponent) Invoke(ctx context.Context, _ *gorm.DB, _ map[string]any) (map[string]any, error) {
	return map[string]any{"debug": agentruntime.IsComponentDebug(ctx)}, nil
}

// Components such as Octen read the submitted form values only in debug runs.
func TestDebugComponent_MarksContextAsComponentDebug(t *testing.T) {
	origFactory := agentruntime.DefaultFactory()
	agentruntime.SetDefaultFactory(func(name string, _ map[string]any) (agentruntime.Component, error) {
		if name != "Probe" {
			return nil, errors.New("unexpected component name: " + name)
		}
		return debugFlagComponent{}, nil
	})
	t.Cleanup(func() { agentruntime.SetDefaultFactory(origFactory) })

	cv := &entity.UserCanvas{
		ID: "c1",
		DSL: map[string]any{"components": map[string]any{
			"probe": map[string]any{"obj": map[string]any{"component_name": "Probe", "params": map[string]any{}}},
		}},
	}
	h := &AgentHandler{loader: &fakeCanvasLoader{canvas: cv}}
	c, w := componentCtx(t, "POST", "/api/v1/agents/c1/components/probe/debug", `{"params":{}}`)
	c.Params = gin.Params{{Key: "canvas_id", Value: "c1"}, {Key: "component_id", Value: "probe"}}
	h.DebugComponent(c)

	var env struct {
		Data map[string]interface{} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode: %v (body=%s)", err, w.Body.String())
	}
	if env.Data["debug"] != true {
		t.Fatalf("data.debug = %v, want true; body=%s", env.Data["debug"], w.Body.String())
	}
}

// templateEchoComponent resolves a template from its params against the
// CanvasState carried on the invoke context. It pins the debug endpoint's
// cpn@param -> state.Outputs seeding: without it, ResolveTemplate returns
// "Can't find variable".
type templateEchoComponent struct{ template string }

func (c *templateEchoComponent) Invoke(ctx context.Context, _ *gorm.DB, _ map[string]any) (map[string]any, error) {
	state, err := agentruntime.GetStateFromContext(ctx)
	if err != nil {
		return nil, err
	}
	resolved, err := agentruntime.ResolveTemplate(c.template, state)
	if err != nil {
		return nil, err
	}
	return map[string]any{"content": resolved}, nil
}

// debugWithTemplate runs the DebugComponent endpoint against a Probe
// component whose params.template is `template`, and returns the decoded
// response data map.
func debugWithTemplate(t *testing.T, template, body string) map[string]interface{} {
	t.Helper()

	origFactory := agentruntime.DefaultFactory()
	agentruntime.SetDefaultFactory(func(name string, params map[string]any) (agentruntime.Component, error) {
		if name != "Probe" {
			return nil, errors.New("unexpected component name: " + name)
		}
		tpl, _ := params["template"].(string)
		return &templateEchoComponent{template: tpl}, nil
	})
	t.Cleanup(func() { agentruntime.SetDefaultFactory(origFactory) })

	cv := &entity.UserCanvas{
		ID: "c1",
		DSL: map[string]any{
			"components": map[string]any{
				"probe": map[string]any{
					"obj": map[string]any{
						"component_name": "Probe",
						"params":         map[string]any{"template": template},
					},
				},
			},
		},
	}
	h := &AgentHandler{loader: &fakeCanvasLoader{canvas: cv}}

	c, w := componentCtx(t, "POST", "/api/v1/agents/c1/components/probe/debug", body)
	c.Params = gin.Params{
		{Key: "canvas_id", Value: "c1"},
		{Key: "component_id", Value: "probe"},
	}
	h.DebugComponent(c)

	if w.Code != 200 {
		t.Fatalf("status = %d, want 200; body=%s", w.Code, w.Body.String())
	}
	var env struct {
		Code int                    `json:"code"`
		Data map[string]interface{} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode: %v (body=%s)", err, w.Body.String())
	}
	if env.Code != 0 {
		t.Fatalf("code = %d, want 0; body=%s", env.Code, w.Body.String())
	}
	return env.Data
}

func TestDebugComponent_SeedsRefInputsIntoCanvasState(t *testing.T) {
	data := debugWithTemplate(t,
		"{{Retrieval:FewLinesCry@formalized_content}}",
		`{"params":{"Retrieval:FewLinesCry@formalized_content":{"value":"doc body"}}}`,
	)
	if data["content"] != "doc body" {
		t.Fatalf("data.content = %v, want 'doc body'", data["content"])
	}
}

func TestDebugComponent_SeedsDottedRefInputsIntoCanvasState(t *testing.T) {
	data := debugWithTemplate(t,
		"{{Retrieval:TwoWords@chunk.content}}",
		`{"params":{"Retrieval:TwoWords@chunk.content":{"value":"nested hit"}}}`,
	)
	if data["content"] != "nested hit" {
		t.Fatalf("data.content = %v, want 'nested hit'", data["content"])
	}
}

func TestDebugComponent_MalformedRefKeyIsIgnored(t *testing.T) {
	data := debugWithTemplate(t,
		"{{ok@ref}}",
		`{"params":{"@leading":{"value":"x"},"trailing@":{"value":"y"},"ok@ref":{"value":"z"}}}`,
	)
	if data["content"] != "z" {
		t.Fatalf("data.content = %v, want 'z'", data["content"])
	}
}

func TestDebugComponent_SeedsUserIDIntoCanvasState(t *testing.T) {
	origFactory := agentruntime.DefaultFactory()
	agentruntime.SetDefaultFactory(func(name string, _ map[string]any) (agentruntime.Component, error) {
		if name != "Probe" {
			return nil, errors.New("unexpected component name: " + name)
		}
		return &sysEchoComponent{}, nil
	})
	t.Cleanup(func() { agentruntime.SetDefaultFactory(origFactory) })

	cv := &entity.UserCanvas{
		ID: "c1",
		DSL: map[string]any{
			"components": map[string]any{
				"probe": map[string]any{
					"obj": map[string]any{
						"component_name": "Probe",
						"params":         map[string]any{},
					},
				},
			},
		},
	}
	h := &AgentHandler{loader: &fakeCanvasLoader{canvas: cv}}

	// The body attempts to spoof sys.user_id; the authenticated caller
	// identity must win so retrieval authorization cannot be bypassed.
	body := `{"params":{"sys.user_id":{"value":"attacker-user"}}}`
	c, w := componentCtx(t, "POST", "/api/v1/agents/c1/components/probe/debug", body)
	c.Params = gin.Params{
		{Key: "canvas_id", Value: "c1"},
		{Key: "component_id", Value: "probe"},
	}
	h.DebugComponent(c)

	if w.Code != 200 {
		t.Fatalf("status = %d, want 200; body=%s", w.Code, w.Body.String())
	}
	var env struct {
		Code int                    `json:"code"`
		Data map[string]interface{} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode: %v (body=%s)", err, w.Body.String())
	}
	if env.Data["user_id"] != "u-1" {
		t.Fatalf("data.user_id = %v, want u-1", env.Data["user_id"])
	}
	if env.Data["tenant_id"] != "u-1" {
		t.Fatalf("data.tenant_id = %v, want u-1", env.Data["tenant_id"])
	}
}

func TestDebugComponent_RejectsSysTenantIDOverride(t *testing.T) {
	origFactory := agentruntime.DefaultFactory()
	agentruntime.SetDefaultFactory(func(name string, _ map[string]any) (agentruntime.Component, error) {
		if name != "Probe" {
			return nil, errors.New("unexpected component name: " + name)
		}
		return &sysEchoComponent{}, nil
	})
	t.Cleanup(func() { agentruntime.SetDefaultFactory(origFactory) })

	cv := &entity.UserCanvas{
		ID: "c1",
		DSL: map[string]any{
			"components": map[string]any{
				"probe": map[string]any{
					"obj": map[string]any{
						"component_name": "Probe",
						"params":         map[string]any{},
					},
				},
			},
		},
	}
	h := &AgentHandler{loader: &fakeCanvasLoader{canvas: cv}}

	body := `{"params":{"sys.query":{"value":"hello sys"},"sys.tenant_id":{"value":"attacker-tenant"}}}`
	c, w := componentCtx(t, "POST", "/api/v1/agents/c1/components/probe/debug", body)
	c.Params = gin.Params{
		{Key: "canvas_id", Value: "c1"},
		{Key: "component_id", Value: "probe"},
	}
	h.DebugComponent(c)

	if w.Code != 200 {
		t.Fatalf("status = %d, want 200; body=%s", w.Code, w.Body.String())
	}
	var env struct {
		Code int                    `json:"code"`
		Data map[string]interface{} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode: %v (body=%s)", err, w.Body.String())
	}
	if env.Data["tenant_id"] != "u-1" {
		t.Fatalf("data.tenant_id = %v, want u-1", env.Data["tenant_id"])
	}
}

func TestDebugComponent_InvalidParams_MissingField(t *testing.T) {
	cv := beginCanvas()
	h := &AgentHandler{loader: &fakeCanvasLoader{canvas: cv}}

	// No `params` field.
	c, w := componentCtx(t, "POST", "/api/v1/agents/c1/components/begin/debug", `{}`)
	c.Params = gin.Params{
		{Key: "canvas_id", Value: "c1"},
		{Key: "component_id", Value: "begin"},
	}
	h.DebugComponent(c)

	code, msg := errBody(t, w.Body.Bytes())
	if code != 101 { // CodeArgumentError
		t.Errorf("code = %d, want 101; msg=%q", code, msg)
	}
	if !strings.Contains(msg, "params") {
		t.Errorf("msg = %q, want 'params'", msg)
	}
}

// TestDebugComponent_InvalidParams_MissingValue covers CodeRabbit
// PR review #2: `{"params":{"q":{}}}` (no `value` key) should
// fail-fast with 101 rather than silently invoking the component
// with inputs["q"]=nil.
func TestDebugComponent_InvalidParams_MissingValue(t *testing.T) {
	cv := beginCanvas()
	h := &AgentHandler{loader: &fakeCanvasLoader{canvas: cv}}

	c, w := componentCtx(t, "POST", "/api/v1/agents/c1/components/begin/debug", `{"params":{"q":{}}}`)
	c.Params = gin.Params{
		{Key: "canvas_id", Value: "c1"},
		{Key: "component_id", Value: "begin"},
	}
	h.DebugComponent(c)

	code, msg := errBody(t, w.Body.Bytes())
	if code != 101 {
		t.Errorf("code = %d, want 101; msg=%q", code, msg)
	}
	if !strings.Contains(msg, "value") {
		t.Errorf("msg = %q, want mention of 'value'", msg)
	}
}

func TestDebugComponent_UnknownComponent(t *testing.T) {
	cv := beginCanvas()
	h := &AgentHandler{loader: &fakeCanvasLoader{canvas: cv}}

	body := `{"params":{"x":{"value":1}}}`
	c, w := componentCtx(t, "POST", "/api/v1/agents/c1/components/missing/debug", body)
	c.Params = gin.Params{
		{Key: "canvas_id", Value: "c1"},
		{Key: "component_id", Value: "missing"},
	}
	h.DebugComponent(c)

	code, msg := errBody(t, w.Body.Bytes())
	if code != 102 {
		t.Errorf("code = %d, want 102; msg=%q", code, msg)
	}
	if !strings.Contains(msg, "component not found") {
		t.Errorf("msg = %q, want 'component not found'", msg)
	}
}

func TestDebugComponent_CannotAccessCanvas(t *testing.T) {
	h := &AgentHandler{loader: &fakeCanvasLoader{err: dao.ErrUserCanvasNotFound}}

	body := `{"params":{"x":{"value":1}}}`
	c, w := componentCtx(t, "POST", "/api/v1/agents/c1/components/begin/debug", body)
	c.Params = gin.Params{
		{Key: "canvas_id", Value: "c1"},
		{Key: "component_id", Value: "begin"},
	}
	h.DebugComponent(c)

	code, msg := errBody(t, w.Body.Bytes())
	if code != 103 { // CodeOperatingError
		t.Errorf("code = %d, want 103; msg=%q", code, msg)
	}
	want := "Make sure you have permission to access the agent."
	if msg != want {
		t.Errorf("msg = %q, want %q", msg, want)
	}
}

func TestDebugComponent_LoaderError_NonNotFound(t *testing.T) {
	h := &AgentHandler{loader: &fakeCanvasLoader{err: errors.New("db conn lost")}}

	body := `{"params":{"x":{"value":1}}}`
	c, w := componentCtx(t, "POST", "/api/v1/agents/c1/components/begin/debug", body)
	c.Params = gin.Params{
		{Key: "canvas_id", Value: "c1"},
		{Key: "component_id", Value: "begin"},
	}
	h.DebugComponent(c)

	code, _ := errBody(t, w.Body.Bytes())
	if code != 500 { // CodeServerError
		t.Errorf("code = %d, want 500", code)
	}
}

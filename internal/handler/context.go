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
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"ragflow/internal/common"
	"ragflow/internal/contextapi"
)

// ContextHandler serves the read-only Context API: the REST routes under
// /api/v1/context, their capability catalog, and the same operations projected
// as MCP tools.
type ContextHandler struct {
	runtime *contextapi.Runtime
}

// NewContextHandler builds the handler around a context runtime.
func NewContextHandler(rt *contextapi.Runtime) *ContextHandler {
	return &ContextHandler{runtime: rt}
}

// Operations lists the runtime's registered operations for route registration.
func (h *ContextHandler) Operations() []contextapi.Operation {
	if h == nil || h.runtime == nil {
		return nil
	}
	return h.runtime.Operations()
}

type contextResult struct {
	ContentType string `json:"content_type"`
	Content     string `json:"content"`
}

// Capabilities lists every context operation with its REST route and MCP name.
//
// @Summary Context API capabilities
// @Tags context
// @Produce json
// @Success 200 {object} map[string]interface{}
// @Router /api/v1/context/capabilities [get]
func (h *ContextHandler) Capabilities(c *gin.Context) {
	if h == nil || h.runtime == nil {
		common.RespondError(c, common.CodeServerError, "context runtime is not initialized")
		return
	}
	common.RespondSuccessList(c, h.runtime.Catalog(), "success")
}

// Invoke returns the gin handler for one operation. The request body is the
// JSON arguments object; path parameters declared in the route are merged in
// and take precedence over a body field of the same name.
func (h *ContextHandler) Invoke(op contextapi.Operation) gin.HandlerFunc {
	pathParams := pathParamNames(op.Path)
	return func(c *gin.Context) {
		args, err := decodeContextArguments(c, pathParams)
		if err != nil {
			writeContextError(c, err)
			return
		}
		result, err := h.runtime.Invoke(c.Request.Context(), op.ID, args)
		if err != nil {
			writeContextError(c, err)
			return
		}
		common.RespondSuccess(c, contextResult{ContentType: result.ContentType, Content: result.Content}, "success")
	}
}

func pathParamNames(path string) []string {
	var names []string
	for _, segment := range strings.Split(path, "/") {
		if strings.HasPrefix(segment, ":") && len(segment) > 1 {
			names = append(names, segment[1:])
		}
	}
	return names
}

func decodeContextArguments(c *gin.Context, pathParams []string) (map[string]any, error) {
	args := map[string]any{}
	if c.Request.Body != nil {
		body, err := io.ReadAll(c.Request.Body)
		if err != nil {
			return nil, &contextapi.Error{Status: http.StatusBadRequest, Code: common.CodeArgumentError, Message: "read request body: " + err.Error()}
		}
		if len(strings.TrimSpace(string(body))) > 0 {
			if err := json.Unmarshal(body, &args); err != nil || args == nil {
				return nil, &contextapi.Error{Status: http.StatusBadRequest, Code: common.CodeArgumentError, Message: "request body must be a JSON object"}
			}
		}
	}
	for _, name := range pathParams {
		if value := strings.TrimSpace(c.Param(name)); value != "" {
			args[name] = value
		}
	}
	return args, nil
}

func writeContextError(c *gin.Context, err error) {
	var ctxErr *contextapi.Error
	if errors.As(err, &ctxErr) {
		common.Respond(c, ctxErr.Status, ctxErr.Code, nil, ctxErr.Message)
		return
	}
	common.Respond(c, http.StatusInternalServerError, common.CodeServerError, nil, err.Error())
}

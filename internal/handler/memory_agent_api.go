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
	"io"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"ragflow/internal/common"
	"ragflow/internal/memoryagent"
	"ragflow/internal/permission"
)

type memoryAgentHTTPEnvelope struct {
	Code    common.ErrorCode `json:"code"`
	Message string           `json:"message"`
	Data    interface{}      `json:"data"`
}

// retrieveAgentMemory handles POST /api/v1/memories/:memory_id/retrieve?view=agent.
// It reuses the existing retrieve route instead of adding a separate search path.
func (h *MemoryHandler) retrieveAgentMemory(c *gin.Context) {
	memoryID := strings.TrimSpace(c.Param("memory_id"))
	body, err := io.ReadAll(io.LimitReader(c.Request.Body, memoryagent.MaxCaptureRequest+1))
	if err != nil || len(body) > memoryagent.MaxCaptureRequest {
		respondMemoryAgentError(c, memoryagent.PayloadTooLarge())
		return
	}
	req, agentErr := memoryagent.DecodeSearchRequest(body, true)
	if agentErr != nil {
		respondMemoryAgentError(c, agentErr)
		return
	}
	if h == nil || h.memoryService == nil {
		respondMemoryAgentError(c, memoryagent.NewError(memoryagent.ErrUnavailable, "memory service is not initialized", true))
		return
	}
	resp, agentErr := h.memoryService.SearchAgentMemory(c.Request.Context(), memoryID, req)
	if agentErr != nil {
		respondMemoryAgentError(c, agentErr)
		return
	}
	h.respondMemoryAgentSuccess(c, resp)
}

// CaptureAgentMemory handles POST /api/v1/memories/:memory_id/raw. It accepts
// only sanitized hook capture turns, never arbitrary free-form agent writes.
func (h *MemoryHandler) CaptureAgentMemory(c *gin.Context) {
	memoryID := strings.TrimSpace(c.Param("memory_id"))
	if memoryID == "" {
		respondMemoryAgentError(c, memoryagent.NotFound())
		return
	}
	body, err := io.ReadAll(io.LimitReader(c.Request.Body, memoryagent.MaxCaptureRequest+1))
	if err != nil || len(body) > memoryagent.MaxCaptureRequest {
		respondMemoryAgentError(c, memoryagent.PayloadTooLarge())
		return
	}
	req, agentErr := memoryagent.DecodeCaptureRequest(body)
	if agentErr != nil {
		respondMemoryAgentError(c, agentErr)
		return
	}
	principal := strings.TrimSpace(permission.UserIDFromContext(c.Request.Context()))
	if strings.TrimSpace(req.UserID) == "" {
		req.UserID = principal
	}
	if h == nil || h.memoryService == nil {
		respondMemoryAgentError(c, memoryagent.NewError(memoryagent.ErrUnavailable, "memory service is not initialized", true))
		return
	}
	receipt, agentErr := h.memoryService.SaveAgentCapture(c.Request.Context(), memoryID, req)
	if agentErr != nil {
		respondMemoryAgentError(c, agentErr)
		return
	}
	h.respondMemoryAgentSuccess(c, receipt)
}

// getAgentMessageContent serves GET /api/v1/messages/:memory:message/content?view=agent.
func (h *MemoryHandler) getAgentMessageContent(c *gin.Context, view string) {
	if view != "agent" {
		respondMemoryAgentError(c, memoryagent.InvalidArgument("unsupported view parameter"))
		return
	}
	if h == nil || h.memoryService == nil {
		respondMemoryAgentError(c, memoryagent.NewError(memoryagent.ErrUnavailable, "memory service is not initialized", true))
		return
	}
	memoryID, rawMessageID, ok := splitMemoryAgentMessagePath(c.Param("memory_message"))
	if !ok {
		respondMemoryAgentError(c, memoryagent.NotFound())
		return
	}
	record, agentErr := h.memoryService.GetAgentMemoryMessage(c.Request.Context(), memoryID, rawMessageID)
	if agentErr != nil {
		respondMemoryAgentError(c, agentErr)
		return
	}
	h.respondMemoryAgentSuccess(c, record)
}

func splitMemoryAgentMessagePath(memoryMessage string) (string, string, bool) {
	parts := strings.Split(memoryMessage, ":")
	if len(parts) != 2 {
		return "", "", false
	}
	memoryID := strings.TrimSpace(parts[0])
	if memoryID == "" {
		return "", "", false
	}
	return memoryID, strings.TrimSpace(parts[1]), true
}

func (h *MemoryHandler) respondMemoryAgentSuccess(c *gin.Context, data interface{}) {
	encoded, err := json.Marshal(memoryAgentHTTPEnvelope{Code: common.CodeSuccess, Message: "success", Data: data})
	if err != nil {
		respondMemoryAgentError(c, memoryagent.NewError(memoryagent.ErrUnavailable, "failed to encode response", true))
		return
	}
	if sizeErr := memoryagent.CheckResponseSize(encoded, 0); sizeErr != nil {
		respondMemoryAgentError(c, sizeErr)
		return
	}
	c.Data(http.StatusOK, "application/json; charset=utf-8", encoded)
}

func respondMemoryAgentError(c *gin.Context, agentErr *memoryagent.Error) {
	if agentErr == nil {
		agentErr = memoryagent.NewError(memoryagent.ErrUnavailable, "internal server error", true)
	}
	code := common.CodeServerError
	switch agentErr.Code {
	case memoryagent.ErrInvalidArgument:
		code = common.CodeArgumentError
	case memoryagent.ErrNotFound:
		code = common.CodeNotFound
	case memoryagent.ErrAccessDenied:
		code = common.CodeForbidden
	case memoryagent.ErrPipelineDisabled, memoryagent.ErrScopeUnavailable, memoryagent.ErrIdempotency:
		code = common.CodeConflict
	case memoryagent.ErrPayloadTooLarge:
		code = common.CodeBadRequest
	}
	encoded, err := json.Marshal(memoryAgentHTTPEnvelope{
		Code:    code,
		Message: agentErr.Message,
		Data:    memoryagent.Envelope{Error: *agentErr},
	})
	if err != nil {
		common.RespondError(c, common.CodeServerError, agentErr.Message)
		return
	}
	c.Data(http.StatusOK, "application/json; charset=utf-8", encoded)
}

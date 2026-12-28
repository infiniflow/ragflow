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
	memorypkg "ragflow/internal/memory"
	"ragflow/internal/permission"
)

type memoryHTTPEnvelope struct {
	Code    common.ErrorCode `json:"code"`
	Message string           `json:"message"`
	Data    interface{}      `json:"data"`
}

// CaptureMemory handles POST /api/v1/memories/:memory_id/raw. It accepts
// only sanitized hook capture turns, never arbitrary free-form agent writes.
func (h *MemoryHandler) CaptureMemory(c *gin.Context) {
	memoryID := strings.TrimSpace(c.Param("memory_id"))
	if memoryID == "" {
		respondMemoryCaptureError(c, memorypkg.NotFound())
		return
	}
	body, err := io.ReadAll(io.LimitReader(c.Request.Body, memorypkg.MaxCaptureRequest+1))
	if err != nil || len(body) > memorypkg.MaxCaptureRequest {
		respondMemoryCaptureError(c, memorypkg.PayloadTooLarge())
		return
	}
	req, agentErr := memorypkg.DecodeCaptureRequest(body)
	if agentErr != nil {
		respondMemoryCaptureError(c, agentErr)
		return
	}
	principal := strings.TrimSpace(permission.UserIDFromContext(c.Request.Context()))
	if strings.TrimSpace(req.UserID) == "" {
		req.UserID = principal
	}
	if h == nil || h.memoryService == nil {
		respondMemoryCaptureError(c, memorypkg.NewError(memorypkg.ErrUnavailable, "memory service is not initialized", true))
		return
	}
	receipt, agentErr := h.memoryService.SaveMemoryCapture(c.Request.Context(), memoryID, req)
	if agentErr != nil {
		respondMemoryCaptureError(c, agentErr)
		return
	}
	h.respondMemoryCaptureSuccess(c, receipt)
}

func (h *MemoryHandler) respondMemoryCaptureSuccess(c *gin.Context, data interface{}) {
	encoded, err := json.Marshal(memoryHTTPEnvelope{Code: common.CodeSuccess, Message: "success", Data: data})
	if err != nil {
		respondMemoryCaptureError(c, memorypkg.NewError(memorypkg.ErrUnavailable, "failed to encode response", true))
		return
	}
	if sizeErr := memorypkg.CheckResponseSize(encoded, 0); sizeErr != nil {
		respondMemoryCaptureError(c, sizeErr)
		return
	}
	c.Data(http.StatusOK, "application/json; charset=utf-8", encoded)
}

func respondMemoryCaptureError(c *gin.Context, agentErr *memorypkg.Error) {
	if agentErr == nil {
		agentErr = memorypkg.NewError(memorypkg.ErrUnavailable, "internal server error", true)
	}
	code := common.CodeServerError
	switch agentErr.Code {
	case memorypkg.ErrInvalidArgument:
		code = common.CodeArgumentError
	case memorypkg.ErrNotFound:
		code = common.CodeNotFound
	case memorypkg.ErrAccessDenied:
		code = common.CodeForbidden
	case memorypkg.ErrPipelineDisabled, memorypkg.ErrScopeUnavailable, memorypkg.ErrIdempotency:
		code = common.CodeConflict
	case memorypkg.ErrPayloadTooLarge:
		code = common.CodeBadRequest
	}
	encoded, err := json.Marshal(memoryHTTPEnvelope{
		Code:    code,
		Message: agentErr.Message,
		Data:    memorypkg.Envelope{Error: *agentErr},
	})
	if err != nil {
		common.RespondError(c, common.CodeServerError, agentErr.Message)
		return
	}
	c.Data(http.StatusOK, "application/json; charset=utf-8", encoded)
}

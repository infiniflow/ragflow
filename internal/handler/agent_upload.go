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

// Gap B — `POST /api/v1/agents/<agent_id>/upload`.
//
// The handler follows this flow:
//   - @_require_canvas_access_async  → loader.LoadCanvasByID (returns
//     ErrUserCanvasNotFound for both missing and forbidden; we map that
//     to CodeOperatingError (103) with the permission message
//     instead of the chat-path 103 "canvas not found.")
//   - single file  + ?url=  → FileService.upload_info(tenant, file, url)
//     via UploadFromURL (URL-import mode)
//   - single file  + no url  → FileService.upload_info(tenant, file)
//     via UploadInfos with a one-element slice
//   - multi file  + any url  → FileService.upload_info * N
//     via UploadInfos (the url query is ignored on the multi-file path)
//
// 64 MB upload cap (D3 default).

package handler

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/permission"
)

// uploadMaxBytes caps the multipart form body at 64 MB. Set it explicitly
// so the cap is auditable and stable across test environments.
const uploadMaxBytes int64 = 64 << 20 // 64 MiB

// canvasNoAccessMessage is the permission error returned when the caller
// cannot access the agent. Keep it stable so clients can pattern-match the
// message text.
const canvasNoAccessMessage = "Make sure you have permission to access the agent."

// UploadAgentFile POST /api/v1/agents/:canvas_id/upload
func (h *AgentHandler) UploadAgentFile(c *gin.Context) {
	common.StartOperationLog(c, "upload_agent_files")
	defer common.FinishOperationLog(c)

	canvasID := c.Param("canvas_id")
	if canvasID == "" {
		common.RespondError(c, common.CodeArgumentError, "`canvas_id` is required.")
		return
	}
	if !boundTokenAllowsResource(c, permission.ResourceKindCanvas, canvasID) {
		common.RespondError(c, common.CodeUnauthorized, "API token is not authorized for this agent.")
		return
	}
	if !requireRoleAction(c, "agent", permission.ActionRead) {
		return
	}

	// Canvas access check: the canvas must be visible to the caller.
	// We deliberately do NOT differentiate "missing" from "forbidden"
	// (LoadCanvasByID collapses both into ErrUserCanvasNotFound) for
	// IDOR mitigation; the user-visible envelope uses OPERATING_ERROR
	// (103) with the permission message so existing clients can
	// still pattern-match the text.
	if _, err := h.loader.LoadCanvasByID(c.Request.Context(), canvasID); err != nil {
		if errors.Is(err, dao.ErrUserCanvasNotFound) {
			common.RespondError(c, common.CodeOperatingError, canvasNoAccessMessage)
			return
		}
		common.RespondError(c, common.CodeServerError, err.Error())
		return
	}

	// Hard cap the body before any parsing. Without MaxBytesReader, a
	// 1 GB request body is fully drained into memory by
	// ParseMultipartForm before any size check fires.
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, uploadMaxBytes)
	if cl := c.Request.ContentLength; cl > uploadMaxBytes {
		common.RespondError(c, common.CodeArgumentError, "request body too large.")
		return
	}
	if err := c.Request.ParseMultipartForm(uploadMaxBytes); err != nil {
		common.RespondError(c, common.CodeArgumentError, "invalid multipart form: "+err.Error())
		return
	}
	defer cleanupMultipartForm(c)
	form := c.Request.MultipartForm
	if form == nil {
		common.RespondError(c, common.CodeArgumentError, "missing multipart form.")
		return
	}
	files := form.File["file"]

	// URL-import mode: the url query
	// param is consulted ONLY on the single-file branch; for 0 or
	// >1 files, the url is silently ignored and the request flows
	// into the normal UploadInfos path. We replicate that with a
	// guard that dispatches to UploadFromURL only when both
	// conditions are met.
	ctx := c.Request.Context()
	if url := c.Query("url"); url != "" && len(files) == 1 {
		uploaded, err := h.fileService.UploadFromURL(ctx, url)
		if err != nil {
			common.RespondError(c, common.CodeServerError, err.Error())
			return
		}
		if id, ok := uploaded["id"].(string); ok {
			common.SetOperationResource(c, "result_ids", []string{id})
		}
		common.RespondSuccess(c, uploaded, "success")
		return
	}

	if len(files) == 0 {
		common.RespondError(c, common.CodeArgumentError, "`file` field is required.")
		return
	}

	results, err := h.fileService.UploadInfos(ctx, files)
	if err != nil {
		common.RespondError(c, common.CodeServerError, err.Error())
		return
	}

	var resultIDs []string
	for _, file := range results {
		if id, ok := file["id"].(string); ok {
			resultIDs = append(resultIDs, id)
		}
	}
	common.SetOperationResource(c, "result_ids", resultIDs)
	// Python parity: 1 file → single dict; >1 → list.
	var payload any
	if len(results) == 1 {
		payload = results[0]
	} else {
		payload = results
	}
	common.RespondSuccess(c, payload, "success")
}

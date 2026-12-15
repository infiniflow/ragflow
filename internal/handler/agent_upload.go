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
	"mime/multipart"

	"github.com/gin-gonic/gin"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/permission"
)

// AgentUploadMaxBytes caps the multipart form body at 64 MiB. Set it explicitly
// so the cap is auditable and stable across test environments.
const AgentUploadMaxBytes int64 = 64 << 20 // 64 MiB

// canvasNoAccessMessage is the permission error returned when the caller
// cannot access the agent. Keep it stable so clients can pattern-match the
// message text.
const canvasNoAccessMessage = "Make sure you have permission to access the agent."

// UploadAgentFileRequest defines the typed request contract for POST /api/v1/agents/:canvas_id/upload.
type UploadAgentFileRequest struct {
	CanvasID string                  `uri:"canvas_id" binding:"required" openapi:"description=Agent canvas ID"`
	URL      string                  `query:"url" openapi:"description=Optional remote URL for single-file URL import"`
	Files    []*multipart.FileHeader `form:"file" openapi:"description=One or more files to upload"`
}

// PreCheckUploadAgentFile validates role and canvas access before parsing the multipart upload body.
func (h *AgentHandler) PreCheckUploadAgentFile(c *gin.Context, req *UploadAgentFileRequest) error {
	if req == nil || req.CanvasID == "" {
		return common.NewCodedError(common.CodeArgumentError, "`canvas_id` is required.")
	}
	if !requireRoleAction(c, "agent", permission.ActionRead) {
		return nil
	}

	// Canvas access check: the canvas must be visible to the caller.
	// We deliberately do NOT differentiate "missing" from "forbidden"
	// (LoadCanvasByID collapses both into ErrUserCanvasNotFound) for
	// IDOR mitigation; the user-visible envelope uses OPERATING_ERROR
	// (103) with the permission message so existing clients can
	// still pattern-match the text.
	if _, err := h.loader.LoadCanvasByID(c.Request.Context(), req.CanvasID); err != nil {
		if errors.Is(err, dao.ErrUserCanvasNotFound) {
			return common.NewCodedError(common.CodeOperatingError, canvasNoAccessMessage)
		}
		return common.NewCodedError(common.CodeServerError, err.Error())
	}
	return nil
}

// UploadAgentFile handles POST /api/v1/agents/:canvas_id/upload.
func (h *AgentHandler) UploadAgentFile(c *gin.Context, req *UploadAgentFileRequest) (any, error) {
	common.StartOperationLog(c, "upload_agent_files")
	defer common.FinishOperationLog(c)

	files := req.Files

	// URL-import mode: the url query param is consulted ONLY on the single-file branch;
	// for 0 or >1 files, the url is silently ignored and the request flows into UploadInfos.
	ctx := c.Request.Context()
	if req.URL != "" && len(files) == 1 {
		uploaded, err := h.fileService.UploadFromURL(ctx, req.URL)
		if err != nil {
			return nil, common.NewCodedError(common.CodeServerError, err.Error())
		}
		if id, ok := uploaded["id"].(string); ok {
			common.SetOperationResource(c, "result_ids", []string{id})
		}
		return uploaded, nil
	}

	if len(files) == 0 {
		return nil, common.NewCodedError(common.CodeArgumentError, "`file` field is required.")
	}

	results, err := h.fileService.UploadInfos(ctx, files)
	if err != nil {
		return nil, common.NewCodedError(common.CodeServerError, err.Error())
	}

	var resultIDs []string
	for _, file := range results {
		if id, ok := file["id"].(string); ok {
			resultIDs = append(resultIDs, id)
		}
	}
	common.SetOperationResource(c, "result_ids", resultIDs)
	// Python parity: 1 file -> single dict; >1 -> list.
	if len(results) == 1 {
		return results[0], nil
	}
	return results, nil
}

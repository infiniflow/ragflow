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
	"context"
	"net/http"

	"ragflow/internal/common"
	"ragflow/internal/service"

	"github.com/gin-gonic/gin"
)

// soMarkCallbackPage is where SoMark's approval page sends the browser back.
// The settings page learns the outcome by polling, so this page only closes
// itself. It echoes nothing from the request.
const soMarkCallbackPage = `<!DOCTYPE html>
<html>
<head><meta charset="utf-8"><title>SoMark</title></head>
<body>
<p>You can close this window and return to RAGFlow. / 可以关闭本窗口，返回 RAGFlow。</p>
<script>window.close();</script>
</body>
</html>`

// SoMarkSignInCallback serves the page the SoMark approval page returns to.
func (h *ProviderHandler) SoMarkSignInCallback(c *gin.Context) {
	c.Data(http.StatusOK, "text/html; charset=utf-8", []byte(soMarkCallbackPage))
}

// serveSoMark answers a JSON request with what serve returns for its body.
func serveSoMark[Request, Response any](c *gin.Context, serve func(context.Context, *Request) (Response, common.ErrorCode, error)) {
	var req Request
	if err := c.ShouldBindJSON(&req); err != nil {
		common.RespondError(c, common.CodeBadRequest, err.Error())
		return
	}
	resp, code, err := serve(c.Request.Context(), &req)
	if err != nil {
		common.RespondError(c, code, err.Error())
		return
	}
	common.RespondSuccess(c, resp, "success")
}

// StartSoMarkSignIn returns the SoMark approval page to open.
func (h *ProviderHandler) StartSoMarkSignIn(c *gin.Context) {
	common.StartOperationLog(c, "start_somark_sign_in")
	defer common.FinishOperationLog(c)
	serveSoMark(c, h.modelProviderService.StartSoMarkSignIn)
}

type pollSoMarkSignInRequest struct {
	FlowID string `json:"flow_id" binding:"required"`
}

// PollSoMarkSignIn reports whether the user has approved.
func (h *ProviderHandler) PollSoMarkSignIn(c *gin.Context) {
	serveSoMark(c, func(ctx context.Context, req *pollSoMarkSignInRequest) (*service.SoMarkSignInResult, common.ErrorCode, error) {
		return h.modelProviderService.PollSoMarkSignIn(ctx, req.FlowID)
	})
}

type soMarkAuthStatusRequest struct {
	ProviderName string `json:"provider_name" binding:"required"`
	InstanceName string `json:"instance_name" binding:"required"`
}

// SoMarkAuthStatus reports how a saved instance is authenticated.
func (h *ProviderHandler) SoMarkAuthStatus(c *gin.Context) {
	serveSoMark(c, func(ctx context.Context, req *soMarkAuthStatusRequest) (*service.SoMarkAuthStatus, common.ErrorCode, error) {
		return h.modelProviderService.SoMarkInstanceAuthStatus(ctx, req.ProviderName, req.InstanceName)
	})
}

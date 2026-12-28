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
	"net/http"

	"github.com/gin-gonic/gin"
	"ragflow/internal/common"
	"ragflow/internal/service"
)

func (h *ChatSessionHandler) ChatPrediction(c *gin.Context) {
	text, err := h.chatSessionService.ChatPrediction(c.Request.Context(), c.Param("chat_id"), c.Param("session_id"), c.Param("turn_id"))
	respondChatPrediction(c, text, err)
}

func respondChatPrediction(c *gin.Context, text string, err error) {
	if err != nil {
		common.RespondError(c, common.CodeDataError, "Turn unavailable")
		return
	}
	common.RespondSuccess(c, gin.H{"turn_id": c.Param("turn_id"), "text": text}, "")
}

func (h *ChatSessionHandler) GetChatTurnView(c *gin.Context) {
	options, err := sessionHistoryQuery(c)
	if err != nil {
		common.RespondError(c, common.CodeArgumentError, err.Error())
		return
	}
	view, err := h.chatSessionService.TurnView(c.Request.Context(), c.Param("chat_id"), c.Param("session_id"), c.Param("turn_id"), options.IncludeReference)
	if err != nil {
		common.RespondError(c, common.CodeDataError, "Turn not found")
		return
	}
	common.RespondSuccess(c, view, "")
}

func (h *ChatSessionHandler) GetChatTurn(c *gin.Context) {
	h.chatTurn(c, service.TurnAction{ClientMessageID: c.Query("client_message_id")})
}

func (h *ChatSessionHandler) TurnAction(kind string) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 64<<10)
		var action service.TurnAction
		if err := c.ShouldBindJSON(&action); err != nil || !service.ValidTurnID(action.OperationID) || !service.ValidTurnID(action.AttemptID) {
			common.RespondError(c, common.CodeArgumentError, "Invalid turn operation")
			return
		}
		action.Kind, action.RequestID, action.ClientMessageID = kind, c.Param("request_id"), ""
		h.chatTurn(c, action)
	}
}

func (h *ChatSessionHandler) chatTurn(c *gin.Context, action service.TurnAction) {
	data, err := h.chatSessionService.ChatTurn(c.Request.Context(), c.Param("chat_id"), c.Param("session_id"), c.Param("turn_id"), action)
	if err != nil {
		if data == nil && action.Kind != "" {
			data = gin.H{"status": "rejected"}
		}
		common.Respond(c, http.StatusOK, common.CodeDataError, data, "Chat turn unavailable")
		return
	}
	common.RespondSuccess(c, data, "")
}

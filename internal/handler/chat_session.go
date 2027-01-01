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
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"ragflow/internal/common"
	"ragflow/internal/permission"
	"ragflow/internal/service"
	"ragflow/internal/service/historycodec"
)

// ChatSessionHandler chat session (conversation) handler
type ChatSessionHandler struct {
	chatSessionService *service.ChatSessionService
	userService        *service.UserService
}

// NewChatSessionHandler create chat session handler
func NewChatSessionHandler(chatSessionService *service.ChatSessionService, userService *service.UserService) *ChatSessionHandler {
	return &ChatSessionHandler{
		chatSessionService: chatSessionService,
		userService:        userService,
	}
}

func sessionHistoryQuery(c *gin.Context) (historycodec.ConversationHistoryOptions, error) {
	var options historycodec.ConversationHistoryOptions
	for name, target := range map[string]*bool{
		"include_reference": &options.IncludeReference,
		"include_prompt":    &options.IncludePrompt,
	} {
		value, err := strconv.ParseBool(c.DefaultQuery(name, "false"))
		if err != nil {
			return options, fmt.Errorf("%s must be a boolean", name)
		}
		*target = value
	}
	return options, nil
}

// ListChatSessions list chat sessions for a dialog
// @Summary List Chat Sessions
// @Description Get list of chat sessions for a specific dialog
// @Tags chat_session
// @Accept json
// @Produce json
// @Param chat_id path string true "chat ID"
// @Success 200 {object} service.ListChatSessionsResponse
// @Router /api/v1/chats/<chat_id>/sessions [get]
func (h *ChatSessionHandler) ListChatSessions(c *gin.Context) {
	// Get chat_id from path parameter
	chatID := c.Param("chat_id")
	if chatID == "" {
		common.Respond(c, http.StatusBadRequest, 400, nil, "chat_id is required")
		return
	}

	page, pageSize, err := common.ParsePagination(c.Request.URL.Query())
	if err != nil {
		common.RespondError(c, common.CodeArgumentError, err.Error())
		return
	}

	// `sort` supersedes the older pair, so a request it can order is not rejected
	// for the spelling of an `orderby` that will not be read.
	sortTerms := sortTermsFromQuery(c)
	orderby := "create_time"
	if queryOrderby := c.Query("orderby"); queryOrderby != "" {
		switch queryOrderby {
		case "create_time", "update_time", "name":
			orderby = queryOrderby
		default:
			if len(sortTerms) == 0 {
				common.RespondError(c, common.CodeArgumentError, fmt.Sprintf("invalid orderby field: %s", queryOrderby))
				return
			}
		}
	}

	desc := true
	if descStr := c.Query("desc"); descStr != "" {
		desc = !strings.EqualFold(descStr, "false")
	}
	terms := orderTerms(sortTerms, orderby, desc)

	// Call service to list chat sessions
	ctx := c.Request.Context()
	includeHistory := c.DefaultQuery("include_history", "true")
	options, err := sessionHistoryQuery(c)
	if err != nil {
		common.RespondError(c, common.CodeArgumentError, err.Error())
		return
	}
	options.NoHistory = includeHistory == "false" || includeHistory == "False"
	result, err := h.chatSessionService.ListChatSessions(ctx, chatID, c.Query("id"), c.Query("name"), c.Query("user_id"), terms, page, pageSize, options)
	if err != nil {
		if respondPermissionErrorIf(c, err, true) {
			return
		}
		common.Respond(c, http.StatusInternalServerError, 500, nil, err.Error())
		return
	}

	common.RespondSuccessList(c, result.Sessions, "success", result.Total)
}

type ChatCompletionsRequest struct {
	service.TurnOptions
	ChannelContext    *service.ChatChannelExecutionContext `json:"channel_context,omitempty"`
	ChatID            string                               `json:"chat_id,omitempty"`
	SessionID         string                               `json:"session_id,omitempty"`
	ConversationID    string                               `json:"conversation_id,omitempty"`
	Messages          []map[string]interface{}             `json:"messages,omitempty"`
	Question          string                               `json:"question,omitempty"`
	Query             string                               `json:"query,omitempty"`
	Files             []interface{}                        `json:"files,omitempty"`
	LLMID             string                               `json:"llm_id,omitempty"`
	Legacy            bool                                 `json:"legacy,omitempty"`
	Stream            *bool                                `json:"stream"`
	Thinking          string                               `json:"thinking"`
	Temperature       *float64                             `json:"temperature,omitempty"`
	TopP              *float64                             `json:"top_p,omitempty"`
	FrequencyPenalty  *float64                             `json:"frequency_penalty,omitempty"`
	RepetitionPenalty *float64                             `json:"repetition_penalty,omitempty"`
	PresencePenalty   *float64                             `json:"presence_penalty,omitempty"`
	MaxTokens         *int                                 `json:"max_tokens,omitempty"`

	StoreHistoryMessages *bool `json:"store_history_messages,omitempty"`
}

// bind returns the caller-supplied template arguments alongside the typed request.
func (req *ChatCompletionsRequest) bind(c *gin.Context) (map[string]any, error) {
	var rawBody map[string]any
	if err := c.ShouldBindJSON(&rawBody); err != nil {
		return nil, err
	}
	if _, err := service.ResolveStoreHistoryMessages(rawBody); err != nil {
		return nil, err
	}
	b, err := json.Marshal(rawBody)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, req); err != nil {
		return nil, err
	}
	// The body can contain a template variable with the same name.
	if value, ok := c.GetQuery("include_prompt"); ok {
		includePrompt, err := strconv.ParseBool(value)
		if err != nil {
			return nil, errors.New("include_prompt must be a boolean")
		}
		req.IncludePrompt = &includePrompt
	}

	// Remove known keys from rawBody; what remains is passthrough kwargs
	knownKeys := []string{
		"turn_view_version", "client_message_id", "config_version",
		"chat_id", "session_id", "conversation_id", "channel_context",
		"messages", "question", "query", "files",
		"llm_id",
		"legacy", "stream", "thinking",
		"temperature", "top_p", "frequency_penalty", "repetition_penalty", "presence_penalty", "max_tokens",
	}
	for _, key := range knownKeys {
		delete(rawBody, key)
	}
	return rawBody, nil
}

// addPenalties copies the penalties the caller sent into genConfig.
func addPenalties(genConfig map[string]interface{}, frequency, presence, repetition *float64) error {
	if err := service.ValidateRepetitionPenalty(repetition); err != nil {
		return err
	}
	for key, value := range map[string]*float64{
		"frequency_penalty":  frequency,
		"presence_penalty":   presence,
		"repetition_penalty": repetition,
	} {
		if value != nil {
			genConfig[key] = *value
		}
	}
	return nil
}

// ChatCompletions chat completion
// @Summary Chat Completion
// @Description Send messages to the chat model and get a response.
// @Description Default is streaming (text/event-stream); set stream:false for JSON.
// @Description Set store_history_messages:false to use the full messages payload without storing history. No other explicit value is supported.
// @Tags chat_session
// @Accept json
// @Produce json, text/event-stream
// @Param include_prompt query bool false "Include the prompt in JSON and SSE responses" default(true)
// @Param request body ChatCompletionsRequest true "chat completion request"
// @Success 200 {object} map[string]interface{} "Non-streaming JSON response"
// @Success 200 {string} text/event-stream "Streaming SSE response"
// @Router /api/v1/chat/completions [post]
func (h *ChatSessionHandler) ChatCompletions(c *gin.Context) {
	c.Request = c.Request.WithContext(permission.NewBotExecutionContext(c.Request.Context()))
	common.StartOperationLog(c, "request_chat_completion")
	defer common.FinishOperationLog(c)

	var req ChatCompletionsRequest
	kwargs, err := req.bind(c)
	if err != nil {
		common.RespondError(c, common.CodeBadRequest, err.Error())
		return
	}

	if req.Question == "" {
		req.Question = req.Query
	}
	if req.Version != 0 || req.ClientMessageID != "" || req.ConfigVersion != "" {
		if req.Version != 1 || req.Legacy || req.ChannelContext != nil || req.SessionID == "" || req.ChatID == "" || (req.StoreHistoryMessages != nil && !*req.StoreHistoryMessages) || !service.ValidTurnID(req.ClientMessageID) {
			common.Respond(c, http.StatusBadRequest, common.CodeBadRequest, gin.H{"creation": "rejected", "error_code": "invalid_turn"}, "Invalid chat turn request")
			return
		}
	}
	if req.Version == 1 || req.IncludePrompt != nil {
		c.Request = c.Request.WithContext(service.WithTurnOptions(c.Request.Context(), req.TurnOptions))
	}

	// Normalize session_id / conversation_id
	sessionID := req.SessionID
	if sessionID == "" {
		sessionID = req.ConversationID
	}
	common.SetOperationResource(c, "chat_id", req.ChatID)
	common.SetOperationResource(c, "session_id", sessionID)

	// Build generation config
	genConfig := make(map[string]interface{})
	if req.Thinking != "" {
		switch req.Thinking {
		case "enabled":
			genConfig["thinking"] = true
		case "disabled", "default":
			genConfig["thinking"] = false
		}
	}
	if req.Temperature != nil {
		genConfig["temperature"] = *req.Temperature
	}
	if req.TopP != nil {
		genConfig["top_p"] = *req.TopP
	}
	if err := addPenalties(genConfig, req.FrequencyPenalty, req.PresencePenalty, req.RepetitionPenalty); err != nil {
		common.RespondError(c, common.CodeBadRequest, err.Error())
		return
	}
	if req.MaxTokens != nil {
		if *req.MaxTokens <= 0 {
			common.RespondError(c, common.CodeBadRequest, "`max_tokens` must be greater than 0.")
			return
		}
		genConfig["max_tokens"] = *req.MaxTokens
	}

	if req.ChannelContext != nil {
		question, err := service.ResolveCompletionQuestion(req.Question, req.Query, req.Messages)
		if err != nil {
			common.RespondError(c, common.CodeArgumentError, err.Error())
			return
		}
		ctx, channelSessionID, err := service.PrepareChatChannelCompletion(c.Request.Context(), *req.ChannelContext, req.ChatID, question, false)
		if err != nil {
			if !respondPermissionErrorIf(c, err, true) {
				common.RespondError(c, common.CodeArgumentError, err.Error())
			}
			return
		}
		if (req.SessionID != "" && req.SessionID != channelSessionID) ||
			(req.ConversationID != "" && req.ConversationID != channelSessionID) {
			common.RespondError(c, common.CodeArgumentError, "session_id does not match the chat channel conversation")
			return
		}
		c.Request = c.Request.WithContext(ctx)
		sessionID = channelSessionID
		common.SetOperationResource(c, "session_id", sessionID)
	}

	// Determine stream mode
	streamMode := true
	if req.Stream != nil {
		streamMode = *req.Stream
	}

	if streamMode {
		common.FinishOperationLog(c)
		clearResponseWriteDeadline(c)
		c.Header("Content-Type", "text/event-stream")
		c.Header("Cache-Control", "no-cache")
		c.Header("Connection", "keep-alive")
		c.Header("X-Accel-Buffering", "no")

		ctx, cancel := context.WithCancel(c.Request.Context())
		defer cancel()

		streamChan := make(chan string, 32)
		go func() {
			defer close(streamChan)
			_, _ = h.chatSessionService.ChatCompletions(
				ctx,
				req.ChatID, sessionID,
				req.Messages, req.Question, req.Files,
				req.LLMID, genConfig, kwargs,
				req.Legacy,
				true, streamChan,
			)
		}()

		c.Stream(func(w io.Writer) bool {
			select {
			case <-ctx.Done():
				return false
			case data, ok := <-streamChan:
				if !ok {
					return false
				}
				_, err := c.Writer.Write([]byte(data))
				return err == nil
			}
		})
	} else {
		// The non-stream path computes the whole answer before its first
		// (and only) write. Agentic runs can take minutes — well past the
		// server's http.Server.WriteTimeout, which starts when the request
		// headers are read and is not reset by later writes. Clear the write
		// deadline so the final JSON write is not aborted with
		// "write tcp ... i/o timeout" after a long agent run.
		clearResponseWriteDeadline(c)
		var result map[string]interface{}
		result, err = h.chatSessionService.ChatCompletions(
			c.Request.Context(),
			req.ChatID, sessionID,
			req.Messages, req.Question, req.Files,
			req.LLMID, genConfig, kwargs,
			req.Legacy,
			false, nil,
		)
		if err != nil {
			if req.Version == 1 && result != nil {
				common.Respond(c, http.StatusOK, common.CodeDataError, result, err.Error())
				return
			}
			var codedErr *common.CodedError
			if errors.As(err, &codedErr) {
				common.RespondError(c, codedErr.Code, codedErr.Message)
				return
			}
			common.Respond(c, http.StatusInternalServerError, 500, nil, err.Error())
			return
		}
		common.RespondSuccess(c, result, "")
	}
}

func (h *ChatSessionHandler) GetSession(c *gin.Context) {
	chatID, sessionID := c.Param("chat_id"), c.Param("session_id")

	ctx := c.Request.Context()
	options, err := sessionHistoryQuery(c)
	if err != nil {
		common.RespondError(c, common.CodeArgumentError, err.Error())
		return
	}
	result, code, err := h.chatSessionService.GetSession(ctx, chatID, sessionID, options)
	if err != nil {
		if respondPermissionErrorIf(c, err, true) {
			return
		}
		common.RespondError(c, code, err.Error())
		return
	}
	common.RespondSuccess(c, result, "success")
}

// CreateSession create a session in a dialog
func (h *ChatSessionHandler) CreateSession(c *gin.Context) {
	common.StartOperationLog(c, "create_chat_session")
	defer common.FinishOperationLog(c)
	common.SetOperationResource(c, "chat_id", c.Param("chat_id"))

	chatID := strings.TrimSpace(c.Param("chat_id"))
	if chatID == "" {
		common.RespondError(c, common.CodeBadRequest, "chat_id is required")
		return
	}

	req := map[string]interface{}{}
	if err := json.NewDecoder(c.Request.Body).Decode(&req); err != nil {
		if errors.Is(err, io.EOF) {
			req = map[string]interface{}{}
		} else {
			// Return the expected malformed-JSON argument error message.
			common.RespondError(c, common.CodeArgumentError, "Malformed JSON syntax: Missing commas/brackets or invalid encoding")
			return
		}
	}
	if req == nil {
		req = map[string]interface{}{}
	}

	ctx := c.Request.Context()
	result, code, err := h.chatSessionService.CreateSession(ctx, chatID, req)
	if err != nil {
		if respondPermissionErrorIf(c, err, true) {
			return
		}
		common.RespondError(c, code, err.Error())
		return
	}

	common.SetOperationResource(c, "session_id", result.ID)
	common.RespondSuccess(c, result, "success")
}

// DeleteSessions delete a session in a dialog
func (h *ChatSessionHandler) DeleteSessions(c *gin.Context) {
	common.StartOperationLog(c, "delete_chat_sessions")
	defer common.FinishOperationLog(c)
	common.SetOperationResource(c, "chat_id", c.Param("chat_id"))

	chatID := strings.TrimSpace(c.Param("chat_id"))
	if chatID == "" {
		common.RespondError(c, common.CodeBadRequest, "chat_id is required")
		return
	}

	req := map[string]interface{}{}
	if err := json.NewDecoder(c.Request.Body).Decode(&req); err != nil {
		if errors.Is(err, io.EOF) {
			req = map[string]interface{}{}
		} else {
			// Return the expected malformed-JSON argument error message.
			common.RespondError(c, common.CodeArgumentError, "Malformed JSON syntax: Missing commas/brackets or invalid encoding")
			return
		}
	}
	if req == nil {
		req = map[string]interface{}{}
	}

	ctx := c.Request.Context()
	var sessionIDs []string
	if ids, ok := req["ids"].([]any); ok {
		for _, value := range ids {
			if id, ok := value.(string); ok && strings.TrimSpace(id) != "" {
				sessionIDs = append(sessionIDs, id)
			}
		}
	}
	deleteAll, _ := req["delete_all"].(bool)
	common.SetOperationResource(c, "session_ids", sessionIDs)
	common.SetOperationResource(c, "delete_all", deleteAll)
	result, message, code, err := h.chatSessionService.DeleteSessions(ctx, chatID, req)
	if err != nil {
		if respondPermissionErrorIf(c, err, true) {
			return
		}
		common.RespondError(c, code, err.Error())
		return
	}

	common.RespondSuccess(c, result, message)
}

func (h *ChatSessionHandler) UpdateSession(c *gin.Context) {
	common.StartOperationLog(c, "update_chat_session")
	defer common.FinishOperationLog(c)
	common.SetOperationResource(c, "chat_id", c.Param("chat_id"))

	chatID, sessionID := c.Param("chat_id"), c.Param("session_id")

	// An empty payload is a valid no-op.
	req := map[string]any{}
	if err := c.ShouldBindJSON(&req); err != nil && !errors.Is(err, io.EOF) {
		common.RespondError(c, common.CodeArgumentError, "Invalid request: "+err.Error())
		return
	}

	ctx := c.Request.Context()
	result, code, err := h.chatSessionService.UpdateSession(ctx, chatID, sessionID, req)
	if err != nil {
		if respondPermissionErrorIf(c, err, true) {
			return
		}
		common.RespondError(c, code, err.Error())
		return
	}
	common.RespondSuccess(c, result, "success")
}

func (h *ChatSessionHandler) DeleteSessionMessage(c *gin.Context) {
	common.StartOperationLog(c, "delete_chat_message")
	defer common.FinishOperationLog(c)
	common.SetOperationResource(c, "chat_id", c.Param("chat_id"))
	common.SetOperationResource(c, "message_id", c.Param("msg_id"))

	chatID, sessionID, msgID := c.Param("chat_id"), c.Param("session_id"), c.Param("msg_id")

	ctx := c.Request.Context()
	result, code, err := h.chatSessionService.DeleteSessionMessage(ctx, chatID, sessionID, msgID)
	if err != nil {
		if respondPermissionErrorIf(c, err, true) {
			return
		}
		common.RespondError(c, code, err.Error())
		return
	}
	common.RespondSuccess(c, result, "success")
}

func (h *ChatSessionHandler) UpdateMessageFeedback(c *gin.Context) {
	common.StartOperationLog(c, "update_chat_message_feedback")
	defer common.FinishOperationLog(c)
	common.SetOperationResource(c, "chat_id", c.Param("chat_id"))
	common.SetOperationResource(c, "message_id", c.Param("msg_id"))

	chatID, sessionID, msgID := c.Param("chat_id"), c.Param("session_id"), c.Param("msg_id")

	req := map[string]interface{}{}
	if err := c.ShouldBindJSON(&req); err != nil {
		if errors.Is(err, io.EOF) {
			common.RespondError(c, common.CodeArgumentError, "Request body cannot be empty")
			return
		}
		common.RespondError(c, common.CodeArgumentError, "Invalid request: "+err.Error())
		return
	}
	if len(req) == 0 {
		common.RespondError(c, common.CodeArgumentError, "Request body cannot be empty")
		return
	}

	result, code, err := h.chatSessionService.UpdateMessageFeedback(c.Request.Context(), chatID, sessionID, msgID, req)
	if err != nil {
		if respondPermissionErrorIf(c, err, true) {
			return
		}
		common.RespondError(c, code, err.Error())
		return
	}
	common.RespondSuccess(c, result, "success")
}

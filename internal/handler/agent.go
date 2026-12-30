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
	"mime/multipart"
	"ragflow/internal/engine/kvrocks"
	"ragflow/internal/license"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"ragflow/internal/agent/canvas"
	"ragflow/internal/agent/runlog"
	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	pipelinepkg "ragflow/internal/ingestion/pipeline"
	"ragflow/internal/permission"
	"ragflow/internal/service"
	"ragflow/internal/service/file"

	dslpkg "ragflow/internal/agent/dsl"
)

// AgentHandler agent handler
// fileUploader is the subset of FileService used by agent handlers.
//
// The full FileService also has UploadFile, but it is consumed by
// the FileHandler (handler/file.go), not by any agent handler, so
// the interface deliberately does NOT list it.
type agentFileService interface {
	DownloadAgentFile(ctx context.Context, location string) ([]byte, error)
	// UploadInfos stores raw bytes in the per-user downloads bucket and
	// returns lightweight descriptors.
	UploadInfos(ctx context.Context, files []*multipart.FileHeader) ([]map[string]interface{}, error)
	// UploadFromURL downloads a remote file (with SSRF protection) and
	// stores it as an info blob.
	UploadFromURL(ctx context.Context, rawURL string) (map[string]interface{}, error)
}

// chatAgentService is the subset of AgentService used by the chat-completion
// endpoints (AgentChatCompletions, RunAgent). Kept as a separate interface so
// handler tests can inject a fake RunAgent without standing up the full
// AgentService (DB DAOs, eino runner, etc.). The production wiring in
// NewAgentHandler assigns the concrete *service.AgentService — which
// satisfies this interface because its RunAgent signature matches.
type chatAgentService interface {
	RunAgent(ctx context.Context, canvasID, sessionID, version string, userInput any, files []map[string]interface{}) (<-chan canvas.RunEvent, error)
}

type agentLogStore interface {
	Set(ctx context.Context, key, value string, ttl time.Duration) bool
}

// AgentHandler agent handler
type AgentHandler struct {
	pipelinePreviewHandler
	agentService       *service.AgentService
	chatRunner         chatAgentService
	fileService        agentFileService
	loader             canvasLoader
	webhookCredentials agentWebhookCredentialManager
	// redisGet fetches a raw string from Redis. Defaults to the global
	// client (kvrocks.Get) so production behaviour is unchanged; tests inject
	// a miniredis-backed getter to exercise Agent log endpoints without a
	// live Redis (mirrors the newExecutor injection pattern).
	redisGet func(ctx context.Context, key string) (string, error)
	// redisStore writes ordinary agent tool traces and EE preview logs.
	redisStore agentLogStore
	// webhookTraceAppender records webhook test-run events. Production uses
	// appendWebhookTrace; tests inject a recorder without mutating global Redis.
	webhookTraceAppender func(context.Context, string, time.Time, canvas.RunEvent)
}

// NewAgentHandler create agent handler

func NewAgentHandler(ctx context.Context, agentService *service.AgentService, fileService *file.FileService) *AgentHandler {
	h := &AgentHandler{
		agentService: agentService,
		chatRunner:   agentService,
		fileService:  fileService,
		loader:       agentService,
		redisGet:     func(ctx context.Context, key string) (string, error) { return kvrocks.Get().Get(ctx, key) },
		redisStore:   kvrocks.Get(),
	}
	h.initPipelinePreview()
	return h
}

// WithRedisGetter overrides the Redis string getter used by Agent log endpoints.
// Tests pass a miniredis-backed getter so polling can be exercised end-to-end
// without a live Redis.
func (h *AgentHandler) WithRedisGetter(f func(ctx context.Context, key string) (string, error)) *AgentHandler {
	h.redisGet = f
	return h
}

// WithRedisStore overrides the execution log writer.
func (h *AgentHandler) WithRedisStore(s agentLogStore) *AgentHandler {
	h.redisStore = s
	return h
}

// ListAgents lists agent canvases for the current user.
// @Summary List Agents
// @Description List agent canvases accessible to the current user (Home dashboard tile)
// @Tags agents
// @Produce json
// @Param keywords query string false "Filter by title keyword"
// @Param page query int false "Page number (default: 1, min: 1)"
// @Param page_size query int false "Items per page (default: 30, min: 1, max: 100)"
// @Param orderby query string false "Order-by field (default: create_time)"
// @Param sort query string false "Ordered terms, column:direction separated by commas, such as name:asc,create_time:desc. Takes precedence over orderby and desc"
// @Param desc query bool false "Descending order (default: true)"
// @Param owner_ids query string false "Comma-separated resource owner user IDs"
// @Param canvas_category query string false "Canvas category (default: agent_canvas)"
// @Success 200 {object} service.ListAgentsResponse
// @Router /api/v1/agents [get]
func (h *AgentHandler) ListAgents(c *gin.Context) {

	// Filter-aggregation mode: the agents page filter bar fetches
	// GET /api/v1/agents?type=filter and expects
	// {filter: {owner, canvas_category}, total} instead of a canvas list.
	page, pageSize, err := common.ParsePagination(c.Request.URL.Query())
	if err != nil {
		common.RespondError(c, common.CodeArgumentError, err.Error())
		return
	}

	if c.Query("type") == "filter" {
		filters, code, err := h.agentService.ListAgentFilters(c.Request.Context(), strings.TrimSpace(c.Query("canvas_category")))
		if err != nil {
			common.RespondError(c, code, err.Error())
			return
		}
		common.RespondSuccess(c, filters, "success")
		return
	}

	keywords := c.Query("keywords")
	canvasCategory := c.Query("canvas_category")
	canvasType := c.Query("canvas_type")

	orderby := c.Query("orderby")

	desc := true
	if v := c.Query("desc"); v != "" {
		desc = strings.ToLower(v) != "false"
	}
	terms := orderTermsFromQuery(c, orderby, desc)

	var ownerIDs []string
	if raw := c.Query("owner_ids"); raw != "" {
		for _, id := range strings.Split(raw, ",") {
			id = strings.TrimSpace(id)
			if id != "" {
				ownerIDs = append(ownerIDs, id)
			}
		}
	}
	var tags []string
	if raw := c.Query("tags"); raw != "" {
		for _, tag := range strings.Split(raw, ",") {
			tag = strings.TrimSpace(tag)
			if tag != "" {
				tags = append(tags, tag)
			}
		}
	}
	permissionFilter, err := parsePermissionFilter(c)
	if err != nil {
		common.RespondError(c, common.CodeArgumentError, err.Error())
		return
	}
	ctx := c.Request.Context()

	result, code, err := h.agentService.ListAgents(
		ctx,
		keywords,
		page,
		pageSize,
		terms,
		ownerIDs,
		canvasCategory,
		canvasType,
		tags,
		permissionFilter,
	)
	if err != nil {
		common.RespondError(c, code, err.Error())
		return
	}

	common.RespondSuccess(c, result, "success")
}

// mapAgentError normalises service-layer errors onto the existing
// {code, data, message} response envelope used by every other handler.
//
// Three classes:
//   - service.ErrAgentNotOwner  -> "Only the owner..."        (DELETE only, 103)
//   - dao.ErrUserCanvasNotFound -> "Make sure you have permission..."  (103)
//   - service.ErrAgentStorageError -> "Internal storage error" (500)
//
// The first two surface as OPERATING_ERROR(103) so the front-end
// cannot use the response code to enumerate other users' canvases
// (IDOR mitigation). ErrAgentStorageError maps to SERVER_ERROR(500)
// with a safe message. Everything else becomes CodeDataError so the
// front-end can surface the message verbatim.
func mapAgentError(err error) (common.ErrorCode, string) {
	var coded *common.CodedError
	if errors.As(err, &coded) {
		return coded.Code, coded.Message
	}
	if err == nil {
		return common.CodeSuccess, ""
	}
	if errors.Is(err, license.ErrFeatureDisabled) {
		return common.CodeForbidden, err.Error()
	}
	if errors.Is(err, service.ErrAgentNotOwner) {
		return common.CodeOperatingError, "Only the owner of the agent is authorized for this operation."
	}
	if errors.Is(err, dao.ErrUserCanvasNotFound) ||
		errors.Is(err, dao.ErrUserCanvasVersionNotFound) {
		return common.CodeOperatingError, "Make sure you have permission to access the agent."
	}
	if errors.Is(err, service.ErrAgentStorageError) {
		common.Error("Failed to access agent storage", err)
		return common.CodeServerError, canvas.InternalRunErrorMessage
	}
	return common.CodeDataError, err.Error()
}

// CreateAgent creates a new agent canvas.
// @Summary Create Agent
// @Tags agents
// @Accept json
// @Produce json
// @Param request body service.CreateAgentRequest true "agent create request"
// @Success 200 {object} entity.UserCanvas
// @Router /api/v1/agents [post]
func (h *AgentHandler) CreateAgent(c *gin.Context) {
	common.StartOperationLog(c, "create_agent")
	defer common.FinishOperationLog(c)

	user, errorCode, err := billingQuotaUser(c)
	if err != nil {
		common.RespondError(c, errorCode, err.Error())
		return
	}
	if !billingEnforceApps(c, activeRequestTenantID(c, user.ID)) {
		return
	}

	var req service.CreateAgentRequest
	if err = decodeJSONWithNumber(c.Request.Body, &req); err != nil && !errors.Is(err, io.EOF) {
		common.RespondError(c, common.CodeArgumentError, "Invalid request: "+err.Error())
		return
	}
	row, code, err := h.agentService.CreateAgent(c.Request.Context(), &req)
	if err != nil {
		common.RespondError(c, code, err.Error())
		return
	}
	if row != nil {
		common.SetOperationResource(c, "agent_id", row.ID)
	}
	common.RespondSuccess(c, row, "success")
}

// GetAgent returns one canvas by ID.
// @Summary Get Agent
// @Tags agents
// @Produce json
// @Param canvas_id path string true "canvas id"
// @Success 200 {object} agentDetailResponse
// @Router /api/v1/agents/{canvas_id} [get]
func (h *AgentHandler) GetAgent(c *gin.Context) {
	canvasID := c.Param("canvas_id")
	row, err := h.agentService.GetAgent(c.Request.Context(), canvasID)
	if err != nil {
		ec, em := mapAgentError(err)
		common.RespondError(c, ec, em)
		return
	}
	// Defensive: any historical v1 / Go-v2-only row in user_canvas.dsl
	// is rendered as a missing graph by the front-end. Normalize in
	// place (NormalizeForCanvas is a no-op when graph.nodes is set) so
	// the response is always renderable without a migration.
	if row != nil {
		row.DSL = dslpkg.NormalizeForCanvas(row.DSL)
	}
	// Attach last_publish_time so the front-end can render when the agent
	// was last published.
	lastPublishTime, err := h.agentService.GetLastPublishTime(c.Request.Context(), canvasID)
	if err != nil {
		ec, em := mapAgentError(err)
		common.RespondError(c, ec, em)
		return
	}
	tenantID := ""
	if row != nil {
		tenantID = row.EffectiveTenantID()
	}
	common.RespondSuccess(c, &agentDetailResponse{
		UserCanvas:      row,
		TenantID:        tenantID,
		LastPublishTime: lastPublishTime,
	}, "success")
}

// agentDetailResponse adds the canvas tenant scope and publish time.
type agentDetailResponse struct {
	*entity.UserCanvas
	TenantID        string `json:"tenant_id"`
	LastPublishTime *int64 `json:"last_publish_time,omitempty"`
}

func decodeJSONWithNumber(body io.Reader, target any) error {
	decoder := json.NewDecoder(body)
	decoder.UseNumber()
	return decoder.Decode(target)
}

// UpdateAgent applies a partial update to the canvas draft.
// @Summary Update Agent
// @Tags agents
// @Accept json
// @Produce json
// @Param canvas_id path string true "canvas id"
// @Param request body updateAgentRequest true "agent update payload"
// @Success 200 {object} map[string]interface{}
// @Router /api/v1/agents/{canvas_id} [put]
func (h *AgentHandler) UpdateAgent(c *gin.Context) {
	common.StartOperationLog(c, "update_agent")
	defer common.FinishOperationLog(c)

	canvasID := c.Param("canvas_id")
	var req map[string]interface{}
	if err := decodeJSONWithNumber(c.Request.Body, &req); err != nil && !errors.Is(err, io.EOF) {
		common.RespondError(c, common.CodeArgumentError, "Invalid request: "+err.Error())
		return
	}
	if req == nil {
		req = map[string]interface{}{}
	}
	release, _ := req["release"].(bool)
	if value, ok := req["release"].(string); ok {
		release = value != ""
	}
	common.SetOperationResource(c, "release_requested", release)
	autosave, _ := req["autosave"].(bool)
	if value, ok := req["autosave"].(string); ok {
		autosave = value != "" && value != "false"
	}
	common.SetOperationResource(c, "autosave", autosave)
	if err := h.agentService.UpdateAgent(c.Request.Context(), canvasID, req); err != nil {
		ec, em := mapAgentError(err)
		common.RespondError(c, ec, em)
		return
	}
	canvasInstance, err := h.agentService.GetAgent(c.Request.Context(), canvasID)
	if err != nil || canvasInstance == nil {
		common.RespondSuccess(c, map[string]interface{}{}, "success")
		return
	}
	common.RespondSuccess(c, map[string]interface{}{
		"update_time": canvasInstance.UpdateTime,
	}, "success")
}

// DeleteAgent removes the canvas and cascades to its versions.
// @Summary Delete Agent
// @Tags agents
// @Produce json
// @Param canvas_id path string true "canvas id"
// @Success 200 {object} map[string]interface{}
// @Router /api/v1/agents/{canvas_id} [delete]
func (h *AgentHandler) DeleteAgent(c *gin.Context) {
	common.StartOperationLog(c, "delete_agent")
	defer common.FinishOperationLog(c)

	canvasID := c.Param("canvas_id")
	if err := h.agentService.DeleteAgent(c.Request.Context(), canvasID); err != nil {
		ec, em := mapAgentError(err)
		common.RespondError(c, ec, em)
		return
	}
	common.RespondSuccess(c, nil, "success")
}

// ListTemplates lists every canvas template available to authenticated users.
// @Summary List Agent Templates
// @Description List the catalogue of canvas templates that authenticated users can clone.
// @Tags agents
// @Produce json
// @Security ApiKeyAuth
// @Success 200 {object} map[string]interface{}
// @Router /api/v1/agents/templates [get]
func (h *AgentHandler) ListTemplates(c *gin.Context) {
	ctx := c.Request.Context()
	templates, err := h.agentService.ListTemplates(ctx)
	if err != nil {
		jsonInternalError(c, err)
		return
	}
	if templates == nil {
		// Ensure the JSON payload is always a list, never null.
		templates = []*entity.CanvasTemplate{}
	}

	common.RespondSuccessList(c, templates, "success")
}

// RunAgent returns an SSE stream of execution events. The Phase 5 stub emits
// a single "Phase 5 wiring pending" event and closes; the real eino run
// loop will replace the channel source in service.AgentService.RunAgent.
// @Summary Run Agent (SSE)
// @Tags agents
// @Produce text/event-stream
// @Param canvas_id path string true "canvas id"
// @Param version query string false "version id (default: latest)"
// @Success 200 {string} string "SSE: data: {...}\\n\\n"
// @Router /api/v1/agents/{canvas_id}/run [post]
func (h *AgentHandler) RunAgent(c *gin.Context) {
	c.Request = c.Request.WithContext(permission.NewBotExecutionContext(c.Request.Context()))
	common.StartOperationLog(c, "request_agent_run")
	defer common.FinishOperationLog(c)

	canvasID := c.Param("canvas_id")
	version := c.Query("version")
	sessionID := c.Query("session_id")
	if sessionID == "" {
		// Allocate the ordinary-Agent session identity at the HTTP boundary.
		// Persistence of the session record remains owned by AgentService.RunAgent.
		sessionID = common.GenerateToken()
		c.Request = c.Request.WithContext(service.WithAgentSessionID(c.Request.Context(), sessionID))
	}
	common.SetOperationResource(c, "session_id", sessionID)
	common.SetOperationResource(c, "version_id", version)
	userInput, err := readUserInput(c)
	if err != nil {
		common.RespondError(c, common.CodeArgumentError, err.Error())
		return
	}

	ctx, cancel := context.WithCancel(c.Request.Context())
	defer cancel()
	events, err := h.chatRunner.RunAgent(ctx, canvasID, sessionID, version, userInput, nil)
	if err != nil {
		if respondFeatureDisabled(c, err) {
			return
		}
		ec, em := mapAgentError(err)
		common.RespondError(c, ec, em)
		return
	}
	clearResponseWriteDeadline(c)
	c.Writer.Header().Set("Content-Type", "text/event-stream")
	c.Writer.Header().Set("Cache-Control", "no-cache")
	c.Writer.Header().Set("Connection", "keep-alive")
	common.FinishOperationLog(c)
	doneSent := false
	for ev := range events {
		if ev.Type == "done" {
			doneSent = true
		}
		if err := service.WriteChatbotRunEvent(c.Writer, ev); err != nil {
			common.Debug("agent run: client disconnected",
				zap.String("canvas_id", canvasID),
				zap.String("session_id", sessionID),
				zap.Error(err),
			)
			return
		}
	}
	if !doneSent {
		if err := service.WriteChatbotRunEvent(c.Writer, canvas.RunEvent{Type: "done"}); err != nil {
			common.Debug("agent run: failed to write [DONE]",
				zap.String("canvas_id", canvasID),
				zap.String("session_id", sessionID),
				zap.Error(err),
			)
		}
	}
}

// readUserInput extracts the user_input field from the JSON body if
// present, otherwise from the ?user_input= query string. An empty body
// (no body sent) is treated as "" so the resume cycle still works
// when the client only passes ?session_id=...&user_input=... on the URL.
func readUserInput(c *gin.Context) (string, error) {
	if c.Request.ContentLength != 0 {
		var body struct {
			UserInput string                   `json:"user_input"`
			Question  string                   `json:"question"`
			Messages  []map[string]interface{} `json:"messages"`
			Query     string                   `json:"query"`
			Message   string                   `json:"message"`
		}
		if err := c.ShouldBindJSON(&body); err == nil {
			question, err := service.ResolveCompletionQuestion(body.Question, body.Query, body.Messages)
			if err != nil || question != "" {
				return question, err
			}
			if body.UserInput != "" {
				return body.UserInput, nil
			}
			if body.Message != "" {
				return body.Message, nil
			}
		}
	}
	return c.Query("user_input"), nil
}

// CancelSessionRun cancels one ordinary Agent run by session id.
// @Summary Cancel Agent Session Run
// @Tags agents
// @Produce json
// @Param session_id path string true "session id"
// @Success 200 {object} map[string]interface{}
// @Router /api/v1/tasks/{session_id}/cancel [post]
func (h *AgentHandler) CancelSessionRun(c *gin.Context) {
	common.StartOperationLog(c, "request_agent_run_cancel")
	defer common.FinishOperationLog(c)
	if !requireRoleAction(c, "agent", permission.ActionRead) {
		return
	}

	if h.agentService == nil {
		common.RespondError(c, common.CodeServerError, "agent service unavailable")
		return
	}
	if err := h.agentService.CancelSessionRun(c.Request.Context(), c.Param("session_id")); err != nil {
		ec, em := mapAgentError(err)
		common.RespondError(c, ec, em)
		return
	}
	common.RespondSuccess(c, nil, "success")
}

// publishAgentRequest is the wire shape for POST /api/v1/agents/:canvas_id/publish.
type publishAgentRequest struct {
	Title       *string        `json:"title,omitempty"`
	Description *string        `json:"description,omitempty"`
	Alias       *string        `json:"alias,omitempty"`
	DSL         entity.JSONMap `json:"dsl,omitempty"`
}

// PublishAgent creates a new immutable version row and marks the parent canvas as released.
// @Summary Publish Agent Version
// @Tags agents
// @Accept json
// @Produce json
// @Param canvas_id path string true "canvas id"
// @Param request body publishAgentRequest true "publish payload"
// @Success 200 {object} entity.UserCanvasVersion
// @Router /api/v1/agents/{canvas_id}/publish [post]
func (h *AgentHandler) PublishAgent(c *gin.Context) {
	common.StartOperationLog(c, "publish_agent")
	defer common.FinishOperationLog(c)

	canvasID := c.Param("canvas_id")
	var req publishAgentRequest
	if err := decodeJSONWithNumber(c.Request.Body, &req); err != nil && !errors.Is(err, io.EOF) {
		common.RespondError(c, common.CodeArgumentError, "Invalid request: "+err.Error())
		return
	}
	row, err := h.agentService.PublishAgent(c.Request.Context(), canvasID, &service.PublishAgentRequest{
		Title:       req.Title,
		Description: req.Description,
		Alias:       req.Alias,
		DSL:         req.DSL,
	})
	if err != nil {
		ec, em := mapAgentError(err)
		common.RespondError(c, ec, em)
		return
	}
	if row != nil {
		common.SetOperationResource(c, "version_id", row.ID)
		row.DSL = dslpkg.NormalizeForCanvas(row.DSL)
	}
	common.RespondSuccess(c, row, "success")
}

// ListVersions returns every version of a canvas, newest first.
// @Summary List Agent Versions
// @Tags agents
// @Produce json
// @Param canvas_id path string true "canvas id"
// @Success 200 {array} entity.UserCanvasVersion
// @Router /api/v1/agents/{canvas_id}/versions [get]
func (h *AgentHandler) ListVersions(c *gin.Context) {
	if _, code, msg := GetUser(c); code != common.CodeSuccess {
		common.RespondError(c, code, msg)
		return
	}
	canvasID := c.Param("canvas_id")
	rows, err := h.agentService.ListVersions(c.Request.Context(), canvasID)
	if err != nil {
		ec, em := mapAgentError(err)
		common.RespondError(c, ec, em)
		return
	}
	if rows == nil {
		rows = []*entity.UserCanvasVersion{}
	}
	for _, row := range rows {
		if row == nil {
			continue
		}
		row.DSL = dslpkg.NormalizeForCanvas(row.DSL)
	}
	common.RespondSuccessList(c, rows, "success")
}

// GetVersion returns a single version.
// @Summary Get Agent Version
// @Tags agents
// @Produce json
// @Param canvas_id path string true "canvas id"
// @Param version_id path string true "version id"
// @Success 200 {object} entity.UserCanvasVersion
// @Router /api/v1/agents/{canvas_id}/versions/{version_id} [get]
func (h *AgentHandler) GetVersion(c *gin.Context) {
	if _, code, msg := GetUser(c); code != common.CodeSuccess {
		common.RespondError(c, code, msg)
		return
	}
	canvasID := c.Param("canvas_id")
	versionID := c.Param("version_id")
	row, err := h.agentService.GetVersion(c.Request.Context(), canvasID, versionID)
	if err != nil {
		ec, em := mapAgentError(err)
		common.RespondError(c, ec, em)
		return
	}
	if row != nil {
		row.DSL = dslpkg.NormalizeForCanvas(row.DSL)
	}
	common.RespondSuccess(c, row, "success")
}

// DeleteVersion removes a single version by id.
// @Summary Delete Agent Version
// @Tags agents
// @Produce json
// @Param canvas_id path string true "canvas id"
// @Param version_id path string true "version id"
// @Success 200 {object} map[string]interface{}
// @Router /api/v1/agents/{canvas_id}/versions/{version_id} [delete]
func (h *AgentHandler) DeleteVersion(c *gin.Context) {
	common.StartOperationLog(c, "delete_agent_version")
	defer common.FinishOperationLog(c)

	if _, code, msg := GetUser(c); code != common.CodeSuccess {
		common.RespondError(c, code, msg)
		return
	}
	canvasID := c.Param("canvas_id")
	versionID := c.Param("version_id")
	if err := h.agentService.DeleteVersion(c.Request.Context(), canvasID, versionID); err != nil {
		ec, em := mapAgentError(err)
		common.RespondError(c, ec, em)
		return
	}
	common.RespondSuccess(c, nil, "success")
}

// PatchVersion patches mutable metadata (alias/title/description) of a single
// version. It does not change the DSL and does not create a new version.
// @Summary Patch Agent Version
// @Tags agents
// @Accept json
// @Produce json
// @Param canvas_id path string true "canvas id"
// @Param version_id path string true "version id"
// @Param body body object false "patch fields: alias/title/description"
// @Success 200 {object} map[string]interface{}
// @Router /api/v1/agents/{canvas_id}/versions/{version_id} [patch]
func (h *AgentHandler) PatchVersion(c *gin.Context) {
	common.StartOperationLog(c, "update_agent_version")
	defer common.FinishOperationLog(c)

	if _, code, msg := GetUser(c); code != common.CodeSuccess {
		common.RespondError(c, code, msg)
		return
	}
	canvasID := c.Param("canvas_id")
	versionID := c.Param("version_id")
	var req struct {
		Alias       *string `json:"alias"`
		Title       *string `json:"title"`
		Description *string `json:"description"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		common.RespondError(c, common.CodeArgumentError, err.Error())
		return
	}
	patch := dao.UserCanvasVersionPatch{Alias: req.Alias, Title: req.Title, Description: req.Description}
	if err := h.agentService.UpdateVersion(c.Request.Context(), canvasID, versionID, patch); err != nil {
		ec, em := mapAgentError(err)
		common.RespondError(c, ec, em)
		return
	}
	common.RespondSuccess(c, nil, "success")
}

// ApplyVersion restores a saved workflow as the current agent draft.
// @Summary Apply Agent Version
// @Tags agents
// @Produce json
// @Param canvas_id path string true "canvas id"
// @Param version_id path string true "version id"
// @Success 200 {object} map[string]interface{}
// @Router /api/v1/agents/{canvas_id}/versions/{version_id}/apply [post]
func (h *AgentHandler) ApplyVersion(c *gin.Context) {
	common.StartOperationLog(c, "apply_agent_version")
	defer common.FinishOperationLog(c)

	if _, code, msg := GetUser(c); code != common.CodeSuccess {
		common.RespondError(c, code, msg)
		return
	}
	canvasID := c.Param("canvas_id")
	versionID := c.Param("version_id")
	if err := h.agentService.ApplyVersion(c.Request.Context(), canvasID, versionID); err != nil {
		ec, em := mapAgentError(err)
		common.RespondError(c, ec, em)
		return
	}
	common.RespondSuccess(c, nil, "success")
}

// --- PR2: missing routes wired up to the existing service layer ---

// ListAgentTemplates GET /api/v1/agents/templates
func (h *AgentHandler) ListAgentTemplates(c *gin.Context) {
	ctx := c.Request.Context()
	rows, err := h.agentService.ListTemplates(ctx)
	if err != nil {
		common.RespondError(c, common.CodeServerError, err.Error())
		return
	}
	common.RespondSuccessList(c, rows, "success")
}

// Prompts GET /api/v1/agents/prompts — returns the four hardcoded
// authoring guidelines surfaced by the agent UI.
func (h *AgentHandler) Prompts(c *gin.Context) {
	common.RespondSuccess(c, gin.H{
		"task_analysis":       "As an AI agent designer, your role is to engage users by understanding their objectives and creating effective agent designs. Begin by analyzing the user's request to determine the appropriate actions.",
		"output_format":       "For each agent you create, detail its components and explain how they collaborate to achieve the user's goal.",
		"citation_guidelines": "If the agent uses external sources, cite them in the final output. Use the format: [index] document_id, which corresponds to the document identifier in the database.",
		"few_shots_examples":  "<example/>",
	}, "success")
}

// ListAgentTags list agent tags.
func (h *AgentHandler) ListAgentTags(c *gin.Context) {
	ctx := c.Request.Context()
	rows, errCode, err := h.agentService.ListAgentTags(ctx, strings.TrimSpace(c.Query("canvas_category")))
	if err != nil {
		common.RespondError(c, errCode, err.Error())
		return
	}

	common.RespondSuccessList(c, rows, "success")
}

// UpdateAgentTags PUT /api/v1/agents/:canvas_id/tags
func (h *AgentHandler) UpdateAgentTags(c *gin.Context) {
	common.StartOperationLog(c, "update_agent_tags")
	defer common.FinishOperationLog(c)

	canvasID := c.Param("canvas_id")
	var body struct {
		Tags interface{} `json:"tags"`
	}
	if err := c.ShouldBindJSON(&body); err != nil && !errors.Is(err, io.EOF) {
		common.RespondError(c, common.CodeArgumentError, "Invalid request: "+err.Error())
		return
	}
	ctx := c.Request.Context()
	ok, errCode, errMsg := h.agentService.UpdateAgentTags(ctx, canvasID, body.Tags)
	if !ok {
		common.RespondError(c, errCode, errMsg.Error())
		return
	}
	common.RespondSuccess(c, nil, "success")
}

// ListAgentSessions GET /api/v1/agents/:canvas_id/sessions
func (h *AgentHandler) ListAgentSessions(c *gin.Context) {
	canvasID := c.Param("canvas_id")
	page, pageSize, err := common.ParsePagination(c.Request.URL.Query())
	if err != nil {
		common.RespondError(c, common.CodeArgumentError, err.Error())
		return
	}

	keywords := c.Query("keywords")
	fromDate := c.Query("from_date")
	toDate := c.Query("to_date")
	orderby := c.DefaultQuery("orderby", "update_time")
	descParam := c.Query("desc")
	desc := !strings.EqualFold(descParam, "false")
	sessionID := c.Query("id")
	queryUserID := c.Query("user_id")
	dslParam := c.Query("dsl")
	includeDSL := dslParam != "false" && dslParam != "False"
	ctx := c.Request.Context()
	options, err := sessionHistoryQuery(c)
	if err != nil {
		common.RespondError(c, common.CodeArgumentError, err.Error())
		return
	}
	resp, code, err := h.agentService.ListAgentSessions(ctx, canvasID, service.ListAgentSessionsRequest{
		Page:             page,
		PageSize:         pageSize,
		Keywords:         keywords,
		FromDate:         fromDate,
		ToDate:           toDate,
		OrderBy:          orderby,
		Desc:             desc,
		SessionID:        sessionID,
		UserID:           queryUserID,
		IncludeDSL:       includeDSL,
		IncludeReference: options.IncludeReference,
		IncludePrompt:    options.IncludePrompt,
		NoHistory:        c.Query("include_history") == "false" || c.Query("include_history") == "False",
	})
	if err != nil {
		common.RespondError(c, code, err.Error())
		return
	}
	common.RespondSuccessList(c, resp.Data, "success", resp.Total)
}

// CreateAgentSession POST /api/v1/agents/:canvas_id/sessions
func (h *AgentHandler) CreateAgentSession(c *gin.Context) {
	common.StartOperationLog(c, "create_agent_session")
	defer common.FinishOperationLog(c)

	canvasID := c.Param("canvas_id")
	var body struct {
		Name           string          `json:"name"`
		Source         string          `json:"source"`
		DSL            json.RawMessage `json:"dsl"`
		AgentVersionID *string         `json:"agent_version_id"`
	}
	if err := c.ShouldBindJSON(&body); err != nil && !errors.Is(err, io.EOF) {
		common.RespondError(c, common.CodeArgumentError, "Invalid request: "+err.Error())
		return
	}
	ctx := c.Request.Context()
	row, code, err := h.agentService.CreateAgentSession(ctx, &service.CreateAgentSessionRequest{
		AgentID:        canvasID,
		Name:           body.Name,
		Source:         body.Source,
		DSL:            body.DSL,
		AgentVersionID: body.AgentVersionID,
	})
	if err != nil {
		common.RespondError(c, code, err.Error())
		return
	}
	common.SetOperationResource(c, "session_id", row.ID)
	common.RespondSuccess(c, struct {
		*entity.API4Conversation
		AgentID string `json:"agent_id"`
	}{row, row.DialogID}, "success")
}

// GetAgentSession GET /api/v1/agents/:canvas_id/sessions/:session_id
func (h *AgentHandler) GetAgentSession(c *gin.Context) {
	canvasID := c.Param("canvas_id")
	sessionID := c.Param("session_id")
	includeDSL, err := strconv.ParseBool(c.DefaultQuery("include_dsl", "false"))
	if err != nil {
		common.RespondError(c, common.CodeArgumentError, "include_dsl must be a boolean")
		return
	}
	ctx := c.Request.Context()
	options, err := sessionHistoryQuery(c)
	if err != nil {
		common.RespondError(c, common.CodeArgumentError, err.Error())
		return
	}
	row, code, err := h.agentService.GetAgentSession(ctx, canvasID, sessionID, includeDSL, options)
	if err != nil {
		common.RespondError(c, code, err.Error())
		return
	}
	common.RespondSuccess(c, row, "success")
}

// DeleteAgentSession DELETE /api/v1/agents/:canvas_id/sessions[/:session_id]
//
// Path parameter disambiguation:
//   - /sessions/:session_id   -> single item delete
//   - /sessions              -> JSON ids/delete_all, or query parameters without a body
func (h *AgentHandler) DeleteAgentSession(c *gin.Context) {
	operation := "delete_agent_sessions"
	if c.Param("session_id") != "" {
		operation = "delete_agent_session"
	}
	common.StartOperationLog(c, operation)
	defer common.FinishOperationLog(c)
	ctx := c.Request.Context()
	canvasID := c.Param("canvas_id")
	sessionID := c.Param("session_id")
	if sessionID != "" {
		_, code, err := h.agentService.DeleteAgentSessionItem(ctx, canvasID, sessionID)
		if err != nil {
			common.RespondError(c, code, err.Error())
			return
		}
		common.RespondSuccess(c, nil, "success")
		return
	}
	idsParam := c.Query("ids")
	deleteAll := c.Query("delete_all") == "true"
	var ids []string
	if idsParam != "" {
		for _, id := range strings.Split(idsParam, ",") {
			if id = strings.TrimSpace(id); id != "" {
				ids = append(ids, id)
			}
		}
	}
	var body struct {
		IDs       []string `json:"ids"`
		DeleteAll bool     `json:"delete_all"`
	}
	if err := c.ShouldBindJSON(&body); err == nil {
		ids, deleteAll = body.IDs, body.DeleteAll
	} else if !errors.Is(err, io.EOF) {
		common.RespondError(c, common.CodeArgumentError, "Invalid request: "+err.Error())
		return
	}
	common.SetOperationResource(c, "session_ids", ids)
	common.SetOperationResource(c, "delete_all", deleteAll)
	result, code, err := h.agentService.DeleteAgentSessions(ctx, canvasID, ids, deleteAll)
	if err != nil {
		common.RespondError(c, code, err.Error())
		return
	}
	common.RespondSuccess(c, result, "success")
}

// AgentChatCompletions POST /api/v1/agents/chat/completions
//
// Runs the canvas against `agent_id`.
//
//   - When `stream` is true: streams SSE — one `data: {...}\n\n` frame per
//     canvas RunEvent, terminated by `data:[DONE]\n\n`.
//   - When `stream` is omitted or false (default): collects all canvas
//     events and returns a plain JSON response with `data.content` set to the
//     concatenated message content.
//   - OpenAI-compatible path: requires `messages` and returns the direct
//     OpenAI chat-completion wire format, including streaming deltas,
//     references, token usage, and the `[DONE]` terminator. The protocol
//     adapter lives in agent_openai.go so the regular Agent event contract
//     remains unchanged.
type agentChatCompletionsRequest struct {
	ChannelContext *service.ChatChannelExecutionContext `json:"channel_context,omitempty"`
	Question       string                               `json:"question,omitempty"`
	AgentID        string                               `json:"agent_id"`
	Query          string                               `json:"query"`
	Inputs         map[string]interface{}               `json:"inputs"`
	SessionID      string                               `json:"session_id"`
	Stream         bool                                 `json:"stream"`
	OpenAICompat   bool                                 `json:"openai-compatible"`
	Model          string                               `json:"model"`
	Messages       []map[string]interface{}             `json:"messages"`
	ReturnTrace    bool                                 `json:"return_trace"`
	// Files carries the uploaded file references for a run, normalized to
	// the 1D file-dict list. See agentFiles for the two accepted wire
	// shapes.
	Files agentFiles `json:"files"`
}

// agentFiles carries the uploaded file references for a canvas run. The
// wire shape differs by caller: the agent chat front-end posts a 1D list
// of file dicts (`files: [{id, ...}]`, web use-send-agent-message.ts),
// while the dataflow debug front-end wraps it one extra level
// (`files: [[{id, ...}]]`, web use-run-dataflow.ts). Both shapes are
// normalized to a 1D list here; for the 2D shape the first inner list wins.
type agentFiles []map[string]interface{}

// UnmarshalJSON accepts both the 1D (`[{...}]`) and 2D (`[[{...}]]`)
// wire shapes described on agentFiles and normalizes to the 1D list.
func (f *agentFiles) UnmarshalJSON(data []byte) error {
	if string(data) == "null" {
		*f = nil
		return nil
	}
	var oneD []map[string]interface{}
	if err := json.Unmarshal(data, &oneD); err == nil {
		*f = oneD
		return nil
	}
	var twoD [][]map[string]interface{}
	if err := json.Unmarshal(data, &twoD); err != nil {
		return err
	}
	if len(twoD) > 0 {
		*f = twoD[0]
	}
	return nil
}

// extractLastUserContent returns the latest message's content only if it is from a user.
func extractLastUserContent(messages []map[string]interface{}) string {
	if len(messages) == 0 {
		return ""
	}
	message := messages[len(messages)-1]
	if message["role"] != "user" {
		return ""
	}
	content, err := service.NormalizeOpenAIMessageContent(message["content"])
	if err != nil {
		return ""
	}
	return content
}

func countInputValues(inputs map[string]interface{}) int {
	count := 0
	for _, raw := range inputs {
		if field, ok := raw.(map[string]interface{}); ok {
			if _, exists := field["value"]; exists {
				count++
			}
			continue
		}
		if raw != nil {
			count++
		}
	}
	return count
}

func userInputMeta(userInput any) []zap.Field {
	fields := []zap.Field{zap.String("user_input_type", fmt.Sprintf("%T", userInput))}
	switch v := userInput.(type) {
	case nil:
		fields = append(fields, zap.Bool("user_input_present", false))
	case string:
		fields = append(fields,
			zap.Bool("user_input_present", true),
			zap.Int("user_input_length", len(v)),
			zap.Bool("user_input_blank", v == ""),
		)
	case map[string]interface{}:
		fields = append(fields,
			zap.Bool("user_input_present", true),
			zap.Int("user_input_keys", len(v)),
		)
	default:
		fields = append(fields, zap.Bool("user_input_present", true))
	}
	return fields
}

// trackWaitingForUserEvent records the latest waiting_for_user event,
// copying it so later loop iterations cannot mutate the stored event.
func trackWaitingForUserEvent(ev canvas.RunEvent, current *canvas.RunEvent) *canvas.RunEvent {
	if ev.Type == "waiting_for_user" {
		copy := ev
		return &copy
	}
	return current
}

// resolvePausedFinalAnswer selects the final non-streaming event.
//
// Message exports emit their file attachment descriptor on the
// message_end event, while the waiting_for_user payload has no
// attachment field. Preserve it so a paused run does not lose
// the exported file link when we return the waiting event below.
//
// A paused run outranks message_end: return the waiting_for_user
// event so its form fields reach the client. Accumulated content,
// reference, usage and structured output are injected by the caller as usual.
func resolvePausedFinalAnswer(waitingForUser, finalAns *canvas.RunEvent) (*canvas.RunEvent, any) {
	var pausedAttachment any
	if waitingForUser != nil && finalAns != nil && finalAns.Type == "message_end" {
		var endData map[string]any
		if json.Unmarshal([]byte(finalAns.Data), &endData) == nil {
			pausedAttachment = endData["attachment"]
		}
	}
	if waitingForUser != nil {
		if waitingForUser.MessageID == "" && finalAns != nil {
			waitingForUser.MessageID = finalAns.MessageID
		}
		if waitingForUser.SessionID == "" && finalAns != nil {
			waitingForUser.SessionID = finalAns.SessionID
		}
		return waitingForUser, pausedAttachment
	}
	return finalAns, pausedAttachment
}

// applyPausedAttachment merges the paused run attachment into the response payload.
func applyPausedAttachment(ansData map[string]any, pausedAttachment any) {
	if pausedAttachment != nil {
		ansData["attachment"] = pausedAttachment
	}
}

// agentTraceItem is one entry of the execution trace returned by
// POST /api/v1/agents/chat/completions when the request sets return_trace:
// {component_id, trace: [<node_finished data>]}. The node payload is kept as
// raw JSON so numbers inside it (for example 64-bit ids) are echoed verbatim.
type agentTraceItem struct {
	ComponentID json.RawMessage   `json:"component_id"`
	Trace       []json.RawMessage `json:"trace"`
}

// appendAgentTraceItem records one node_finished payload in the execution
// trace. A payload that is not a JSON object is skipped, matching the other
// node_finished handling in this handler.
func appendAgentTraceItem(items []agentTraceItem, data string) []agentTraceItem {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(data), &fields); err != nil || fields == nil {
		return items
	}
	item := agentTraceItem{
		ComponentID: json.RawMessage("null"),
		Trace:       []json.RawMessage{json.RawMessage(data)},
	}
	if id, ok := fields["component_id"]; ok {
		item.ComponentID = id
	}
	return append(items, item)
}

// withAgentTrace returns ev with the trace accumulated so far attached as
// data.trace. Only node_finished events carry the trace; other events, and a
// node_finished payload that is not a JSON object, are returned unchanged.
func withAgentTrace(ev canvas.RunEvent, items []agentTraceItem) canvas.RunEvent {
	if ev.Type != "node_finished" {
		return ev
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(ev.Data), &fields); err != nil || fields == nil {
		return ev
	}
	if items == nil {
		items = []agentTraceItem{}
	}
	encoded, err := json.Marshal(items)
	if err != nil {
		return ev
	}
	fields["trace"] = encoded
	data, err := json.Marshal(fields)
	if err != nil {
		return ev
	}
	ev.Data = string(data)
	return ev
}

// AgentChatCompletions POST /api/v1/agents/chat/completions
//
// Runs one agent turn and answers either with JSON (`stream: false`) or with an
// SSE stream of `data: {...}` frames terminated by `data:[DONE]`. The streaming
// branch clears the server write deadline first: http.Server.WriteTimeout bounds
// the whole response rather than idle time, so a long agent run would otherwise
// be cut off mid-stream.
func (h *AgentHandler) AgentChatCompletions(c *gin.Context) {
	c.Request = c.Request.WithContext(permission.NewBotExecutionContext(c.Request.Context()))
	common.StartOperationLog(c, "request_agent_chat_completion")
	defer common.FinishOperationLog(c)

	user, code, msg := GetUser(c)
	if code != common.CodeSuccess {
		common.RespondError(c, code, msg)
		return
	}
	var req agentChatCompletionsRequest
	if err := c.ShouldBindJSON(&req); err != nil && !errors.Is(err, io.EOF) {
		common.RespondError(c, common.CodeArgumentError, "Invalid request: "+err.Error())
		return
	}
	common.SetOperationResource(c, "agent_id", req.AgentID)
	common.SetOperationResource(c, "session_id", req.SessionID)
	question, err := service.ResolveCompletionQuestion(req.Question, req.Query, req.Messages)
	if err != nil {
		common.RespondError(c, common.CodeArgumentError, err.Error())
		return
	}
	req.Query = question
	if req.Question != "" || req.Query != "" {
		req.Messages = []map[string]interface{}{{"role": "user", "content": question}}
	}
	if len(req.Messages) > 0 {
		req.Messages = req.Messages[len(req.Messages)-1:]
	}
	if req.AgentID == "" {
		common.RespondError(c, common.CodeArgumentError, "`agent_id` is required.")
		return
	}
	if req.OpenAICompat && len(req.Messages) == 0 {
		common.RespondError(c, common.CodeDataError, "at least one message is required in openai-compatible mode.")
		return
	}
	if req.ChannelContext != nil {
		if req.OpenAICompat {
			common.RespondError(c, common.CodeArgumentError, "channel_context requires the regular completion format")
			return
		}
		ctx, sessionID, err := service.PrepareChatChannelCompletion(c.Request.Context(), *req.ChannelContext, req.AgentID, question, true)
		if err != nil {
			if !respondPermissionErrorIf(c, err, true) {
				common.RespondError(c, common.CodeArgumentError, err.Error())
			}
			return
		}
		if req.SessionID != "" && req.SessionID != sessionID {
			common.RespondError(c, common.CodeArgumentError, "session_id does not match the chat channel conversation")
			return
		}
		req.SessionID = sessionID
		c.Request = c.Request.WithContext(ctx)
	}
	common.Debug("agent chat completions: request received",
		zap.String("user_id", user.ID),
		zap.String("agent_id", req.AgentID),
		zap.String("session_id", req.SessionID),
		zap.Bool("stream", req.Stream),
		zap.Bool("openai_compatible", req.OpenAICompat),
		zap.Bool("query_present", req.Query != ""),
		zap.Int("query_length", len(req.Query)),
		zap.Int("inputs_count", len(req.Inputs)),
		zap.Int("inputs_with_values_count", countInputValues(req.Inputs)),
		zap.Int("messages_count", len(req.Messages)),
	)

	if req.OpenAICompat {
		h.handleOpenAICompat(c, &req)
		return
	}

	if req.ChannelContext == nil {
		if isBuiltinPipelineCanvas(req.AgentID) {
			h.runPipelinePreview(c, user, &req)
			return
		}
		if h.loader != nil {
			if cv, err := h.loader.LoadCanvasByID(c.Request.Context(), req.AgentID); err == nil && cv != nil && service.IsIngestionCanvas(cv) {
				h.runPipelinePreview(c, user, &req)
				return
			}
		}
	}

	// Real canvas run. The editor sends the conversational query alongside
	// named Begin inputs; preserve both so a custom Starter field cannot be
	// replaced by sys.query before it reaches the runtime.
	userInput := service.NormalizeAgentInput(req.Query, req.Inputs)
	if userInput == nil {
		if extracted := extractLastUserContent(req.Messages); extracted != "" {
			userInput = extracted
		}
	}
	common.Debug("agent chat completions: derived user input",
		append([]zap.Field{
			zap.String("agent_id", req.AgentID),
			zap.String("session_id", req.SessionID),
		}, userInputMeta(userInput)...)...,
	)
	if req.SessionID == "" {
		// Keep the effective session available to the non-stream response and
		// to the task_id=session_id wire alias even when the canvas emits no
		// events (for example an empty query).
		req.SessionID = common.GenerateToken()
		c.Request = c.Request.WithContext(service.WithAgentSessionID(c.Request.Context(), req.SessionID))
	}

	common.SetOperationResource(c, "session_id", req.SessionID)

	// req.Files is already normalized to the 1D file list by the
	// agentFiles unmarshaler. A nil/empty list reaches RunAgent as-is so
	// its `len(files) > 0` guard sees a file-less run.
	ctx, cancel := context.WithCancel(c.Request.Context())
	defer cancel()
	events, err := h.chatRunner.RunAgent(ctx, req.AgentID, req.SessionID, "", userInput, req.Files)
	if err != nil {
		if respondFeatureDisabled(c, err) {
			return
		}
		common.Warn("agent chat completions: RunAgent failed",
			append([]zap.Field{
				zap.String("user_id", user.ID),
				zap.String("agent_id", req.AgentID),
				zap.String("session_id", req.SessionID),
				zap.Error(err),
			}, userInputMeta(userInput)...)...,
		)
		ec, em := mapAgentError(err)
		common.RespondError(c, ec, em)
		return
	}

	if req.Stream {
		common.FinishOperationLog(c)
		// SSE streaming: one `data: {...}\n\n` frame per canvas RunEvent,
		// terminated by `data:[DONE]\n\n`. We do NOT emit an SSE `event:`
		// line — the front-end's use-send-message.ts parser feeds each
		// `data:` line directly into JSON.parse and expects the event type
		// in the JSON object's top-level `event` field.
		clearResponseWriteDeadline(c)
		c.Writer.Header().Set("Content-Type", "text/event-stream")
		c.Writer.Header().Set("Cache-Control", "no-cache")
		c.Writer.Header().Set("Connection", "keep-alive")
		emitted := false
		doneSent := false
		var traceItems []agentTraceItem
		for ev := range events {
			h.persistAgentToolInvocations(c.Request.Context(), req.AgentID, ev)
			if ev.Type == "error" && req.ChannelContext == nil {
				ev = convertAgentRunErrorToMessage(ev)
			}
			// With return_trace, each node_finished event carries the trace
			// of every node finished so far in data.trace.
			if req.ReturnTrace && ev.Type == "node_finished" {
				traceItems = appendAgentTraceItem(traceItems, ev.Data)
				ev = withAgentTrace(ev, traceItems)
			}
			emitted = true
			if ev.Type == "done" {
				doneSent = true
			}
			common.Debug("agent chat completions: streaming event",
				zap.String("agent_id", req.AgentID),
				zap.String("session_id", req.SessionID),
				zap.String("event_type", ev.Type),
				zap.String("message_id", ev.MessageID),
			)
			if err := service.WriteChatbotRunEvent(c.Writer, ev); err != nil {
				common.Debug("agent chat completions: client disconnected",
					zap.String("agent_id", req.AgentID),
					zap.Error(err),
				)
				return
			}
		}
		if !emitted {
			// Canvas produced no events (e.g. empty query). Echo the
			// session_id so the client can resume the conversation.
			// The [DONE] terminator must be emitted after this branch
			// because the canvas never sends a "done" event on this path.
			common.Info("empty agent output - returning session_id",
				zap.String("agent_id", req.AgentID),
				zap.String("session_id", req.SessionID),
			)
			event := canvas.RunEvent{
				Type:      "",
				Data:      "{}",
				CreatedAt: time.Now().Unix(),
				SessionID: req.SessionID,
			}
			_ = service.WriteChatbotRunEvent(c.Writer, event)
		}
		if !doneSent {
			if err := service.WriteChatbotRunEvent(c.Writer, canvas.RunEvent{Type: "done"}); err != nil {
				common.Debug("agent chat completions: failed to write [DONE]",
					zap.Error(err),
				)
			}
		}
		common.Debug("agent chat completions: stream closed",
			zap.String("agent_id", req.AgentID),
			zap.String("session_id", req.SessionID),
		)
		return
	}

	// Non-streaming: collect all canvas events, accumulate message
	// content and reference, then return a plain JSON response with the
	// aggregated final answer.
	//
	// This path computes the whole answer before its first — and only — write,
	// so it is bounded by http.Server.WriteTimeout just like the stream branch.
	// Clear the deadline here too, otherwise a long agent run loses its JSON
	// response with "write tcp ... i/o timeout". Same reasoning
	// as the non-stream branch of chat_session.go.
	clearResponseWriteDeadline(c)
	var fullContent string
	reference := map[string]any{}
	structuredOutput := map[string]any{}
	var runUsage any
	var traceItems []agentTraceItem
	var finalAns *canvas.RunEvent
	var waitingForUser *canvas.RunEvent
	hasEvents := false
	for ev := range events {
		h.persistAgentToolInvocations(c.Request.Context(), req.AgentID, ev)
		hasEvents = true
		if ev.Type == "error" {
			if req.ChannelContext != nil {
				common.RespondError(c, common.CodeServerError, canvas.InternalRunErrorMessage)
				return
			}
			ev = convertAgentRunErrorToMessage(ev)
			copy := ev
			finalAns = &copy
		}
		var evData map[string]any
		if err := json.Unmarshal([]byte(ev.Data), &evData); err == nil {
			if ev.Type == "message" {
				if c, ok := evData["content"].(string); ok {
					fullContent += c
				}
				// Keep the reasoning segment wrapped in <think> tags in the
				// aggregated answer so the chat UI can render the "thought" section.
				if st, _ := evData["start_to_think"].(bool); st {
					fullContent += "<think>"
				} else if et, _ := evData["end_to_think"].(bool); et {
					fullContent += "</think>"
				}
			}
			if ref, _ := evData["reference"].(map[string]any); ref != nil {
				for k, v := range ref {
					reference[k] = v
				}
			}
			// Collect structured_output from node_finished events.
			if ev.Type == "node_finished" {
				if req.ReturnTrace {
					traceItems = appendAgentTraceItem(traceItems, ev.Data)
				}
				if outputs, ok := evData["outputs"].(map[string]any); ok {
					if structured, ok := outputs["structured"]; ok {
						if componentID, ok := evData["component_id"].(string); ok {
							structuredOutput[componentID] = structured
						}
					}
				}
			}
			// Capture run_usage from workflow_finished events.
			if ev.Type == "workflow_finished" {
				if u := evData["usage"]; u != nil {
					runUsage = u
				}
			}
		}

		// Track "waiting_for_user": when a run pauses for user input, the
		// response must surface that event (cpn_id/tips/inputs) instead of
		// an earlier message_end or workflow_started event.
		waitingForUser = trackWaitingForUserEvent(ev, waitingForUser)

		// Select finalAns: prefer "message_end" event, skip
		// "workflow_finished" (emitted last by the canvas but not the
		// final answer), and fall back to the first non-terminal event.
		if ev.Type == "message_end" {
			copy := ev
			finalAns = &copy
		}
		if ev.Type == "workflow_finished" {
			continue
		}
		if finalAns == nil {
			copy := ev
			finalAns = &copy
		}
	}

	finalAns, pausedAttachment := resolvePausedFinalAnswer(waitingForUser, finalAns)

	if !hasEvents || finalAns == nil {
		// Canvas produced no events (e.g. empty query). Echo the
		// session_id so the client can resume the conversation.
		common.Info("empty agent output - returning session_id",
			zap.String("agent_id", req.AgentID),
			zap.String("session_id", req.SessionID),
		)
		common.RespondSuccess(c, gin.H{"session_id": req.SessionID}, "success")
		return
	}

	// Build the final answer payload:
	//   final_ans["data"]["content"] = full_content
	//   final_ans["data"]["reference"] = reference
	//   final_ans["data"]["usage"] = run_usage (if present)
	//   final_ans["data"]["structured"] = structured_output (if present)
	//   final_ans["data"]["trace"] = trace_items (when return_trace is set)
	var ansData map[string]any
	if err := json.Unmarshal([]byte(finalAns.Data), &ansData); err != nil || ansData == nil {
		ansData = map[string]any{}
	}
	ansData["content"] = fullContent
	if len(reference) > 0 {
		ansData["reference"] = reference
	}
	if runUsage != nil {
		ansData["usage"] = runUsage
	}
	if len(structuredOutput) > 0 {
		ansData["structured"] = structuredOutput
	}
	applyPausedAttachment(ansData, pausedAttachment)
	if req.ReturnTrace {
		if traceItems == nil {
			traceItems = []agentTraceItem{}
		}
		ansData["trace"] = traceItems
	}

	result := gin.H{
		"event":      finalAns.Type,
		"data":       ansData,
		"message_id": finalAns.MessageID,
		"created_at": finalAns.CreatedAt,
		"task_id":    finalAns.SessionID,
		"session_id": finalAns.SessionID,
	}
	common.RespondSuccess(c, result, "success")
}

// TestDBConnection POST /api/v1/agents/test-db-connection
func (h *AgentHandler) TestDBConnection(c *gin.Context) {
	common.StartOperationLog(c, "test_agent_db_connection")
	defer common.FinishOperationLog(c)

	var req service.TestDBConnectionRequest
	if err := c.ShouldBindJSON(&req); err != nil && !errors.Is(err, io.EOF) {
		common.RespondError(c, common.CodeArgumentError, "Invalid request: "+err.Error())
		return
	}
	ctx := c.Request.Context()
	if strings.TrimSpace(req.CanvasID) == "" {
		common.RespondError(c, common.CodeArgumentError, "`canvas_id` is required.")
		return
	}
	if _, err := h.loader.LoadCanvasByID(ctx, req.CanvasID); err != nil {
		if errors.Is(err, dao.ErrUserCanvasNotFound) {
			common.RespondError(c, common.CodeOperatingError, canvasNoAccessMessage)
			return
		}
		common.RespondError(c, common.CodeServerError, err.Error())
		return
	}
	code, err := h.agentService.TestDBConnection(ctx, &req)
	if err != nil {
		common.RespondError(c, code, err.Error())
		return
	}
	common.RespondSuccess(c, nil, "success")
}

// parseAgentLogs decodes the debug-log payload stored in Redis by the pipeline
// run. The pipeline writes a JSON *array* ([{component_id, trace:[...]}]) that
// the front-end's useFetchMessageTrace (web/src/hooks/use-agent-request.ts)
// requires as response.data. A missing, empty, or corrupt payload collapses to
// an empty object so the get_agent_logs contract — `code == 0` and `data` is a
// (possibly empty) dict/array — stays satisfied instead of 500ing on bad bytes.
func parseAgentLogs(payload string) interface{} {
	if strings.TrimSpace(payload) == "" {
		return map[string]interface{}{}
	}
	var data interface{}
	if err := json.Unmarshal([]byte(payload), &data); err != nil {
		return map[string]interface{}{}
	}
	return data
}

func (h *AgentHandler) persistAgentToolInvocations(ctx context.Context, canvasID string, ev canvas.RunEvent) {
	if h.redisStore == nil || ev.Type != "node_finished" || ev.MessageID == "" {
		return
	}
	var event struct {
		ComponentID   string `json:"component_id"`
		ComponentName string `json:"component_name"`
		Outputs       struct {
			Invocations []map[string]any `json:"tool_invocations"`
		} `json:"outputs"`
	}
	if json.Unmarshal([]byte(ev.Data), &event) != nil || len(event.Outputs.Invocations) == 0 {
		return
	}
	key := runlog.Key(canvasID, ev.MessageID)
	var entries []map[string]any
	if h.redisGet != nil {
		if payload, err := h.redisGet(ctx, key); err == nil {
			_ = json.Unmarshal([]byte(payload), &entries)
		}
	}
	if entries == nil {
		entries = make([]map[string]any, 0, 1)
	}
	var traces []any
	for _, invocation := range event.Outputs.Invocations {
		trace := map[string]any{
			"path":         event.ComponentName,
			"tool_name":    invocation["tool_name"],
			"arguments":    invocation["arguments"],
			"result":       invocation["result"],
			"elapsed_time": invocation["elapsed_time"],
			"timestamp":    invocation["started_at"],
			"status":       invocation["status"],
		}
		if invocation["error"] != nil {
			trace["error"] = invocation["error"]
		}
		traces = append(traces, trace)
	}
	for _, entry := range entries {
		if entry["component_id"] == event.ComponentID {
			if old, ok := entry["trace"].([]any); ok {
				entry["trace"] = append(old, traces...)
			} else {
				entry["trace"] = traces
			}
			payload, err := json.Marshal(entries)
			if err == nil {
				h.redisStore.Set(ctx, key, string(payload), runlog.TTL)
			}
			return
		}
	}
	entries = append(entries, map[string]any{"component_id": event.ComponentID, "trace": traces})
	if payload, err := json.Marshal(entries); err == nil {
		h.redisStore.Set(ctx, key, string(payload), runlog.TTL)
	}
}

// GetAgentLogs returns the execution timeline for an accessible canvas.
func isBuiltinPipelineCanvas(canvasID string) bool {
	registry, err := pipelinepkg.DefaultRegistry()
	if err != nil {
		return false
	}
	_, ok := registry.Get(canvasID)
	return ok
}

func (h *AgentHandler) GetAgentLogs(c *gin.Context) {
	canvasID, messageID := c.Param("canvas_id"), c.Param("message_id")
	isPipeline := isBuiltinPipelineCanvas(canvasID)
	if !isPipeline {
		ok, errCode, errMsg := h.checkCanvasAccessForHandler(c, canvasID)
		if !ok {
			common.RespondError(c, errCode, errMsg)
			return
		}
		if h.loader == nil {
			common.RespondError(c, common.CodeServerError, "canvas loader unavailable")
			return
		}
		cv, err := h.loader.LoadCanvasByID(c.Request.Context(), canvasID)
		if err != nil || cv == nil {
			common.RespondError(c, common.CodeOperatingError, canvasNoAccessMessage)
			return
		}
		isPipeline = service.IsIngestionCanvas(cv)
	}
	if isPipeline && !service.IngestionPipelinePreviewEnabled() {
		respondFeatureDisabled(c, license.ErrFeatureDisabled)
		return
	}
	logCanvasID := canvasID
	if isBuiltinPipelineCanvas(canvasID) {
		user, code, msg := GetUser(c)
		if code != common.CodeSuccess {
			common.RespondError(c, code, msg)
			return
		}
		logCanvasID = user.ID + "-" + canvasID
	}
	payload, rerr := h.redisGet(c.Request.Context(), runlog.Key(logCanvasID, messageID))
	var data any = map[string]any{}
	if rerr == nil {
		data = parseAgentLogs(payload)
		if isPipeline {
			h.mergePipelinePreviewResult(c.Request.Context(), logCanvasID, messageID, data)
		}
	}
	common.RespondSuccess(c, data, "success")
}

// GetAgentWebhookLogs GET /api/v1/agents/:canvas_id/webhook/logs
//
// The handler returns 102 "Canvas not found." when the agent id does not
// resolve to a canvas owned by the caller, so the front-end poll does not
// surface a 500 for unknown / foreign canvas ids. Polling follows the same
// cursor protocol: establish since_ts, discover a run, then fetch events by
// webhook_id until a finished event arrives.
func (h *AgentHandler) GetAgentWebhookLogs(c *gin.Context) {
	canvasID := c.Param("canvas_id")
	ctx := c.Request.Context()
	ok, err := h.agentService.CheckCanvasAccess(ctx, canvasID)
	if err != nil || !ok {
		// CheckCanvasAccess surfaces ErrUserCanvasNotFound when the canvas
		// row is missing; collapse missing vs foreign into a single 102
		// "Canvas not found." envelope so callers cannot probe canvas IDs.
		if err != nil && !errors.Is(err, dao.ErrUserCanvasNotFound) {
			jsonInternalError(c, err)
			return
		}
		common.RespondError(c, common.CodeDataError, "Canvas not found.")
		return
	}

	sinceTS, hasSinceTS := parseWebhookSinceTS(c.Query("since_ts"))
	if !hasSinceTS {
		common.RespondSuccess(c, newWebhookTracePoll(nil, float64(time.Now().UnixNano())/1e9, false), "success")
		return
	}
	if h.redisGet == nil {
		jsonInternalError(c, errors.New("agent webhook trace: redis getter not configured"))
		return
	}
	payload, err := h.redisGet(ctx, fmt.Sprintf("webhook-trace-%s-logs", canvasID))
	if err != nil {
		jsonInternalError(c, fmt.Errorf("read agent webhook trace: %w", err))
		return
	}
	result, err := pollWebhookTrace(payload, sinceTS, c.Query("webhook_id"))
	if err != nil {
		jsonInternalError(c, err)
		return
	}
	common.RespondSuccess(c, result, "success")
}

// checkCanvasAccessForHandler is the shared 103 envelope helper for
// PR2 routes that need to call service.CheckCanvasAccess and surface
// the access-denied envelope with the same shape the existing
// loadCanvasForUser-based handlers use.
func (h *AgentHandler) checkCanvasAccessForHandler(c *gin.Context, canvasID string) (bool, common.ErrorCode, string) {
	ctx := c.Request.Context()
	ok, err := h.agentService.CheckCanvasAccess(ctx, canvasID)
	if err != nil {
		// Fold "canvas does not exist" into the same 103 access envelope as
		// a permission mismatch so callers probing unknown IDs cannot
		// distinguish missing canvases from unauthorized ones or trigger 500s.
		if errors.Is(err, dao.ErrUserCanvasNotFound) {
			return false, common.CodeOperatingError, "Make sure you have permission to access the agent."
		}
		return false, common.CodeServerError, err.Error()
	}
	if !ok {
		return false, common.CodeOperatingError, "Make sure you have permission to access the agent."
	}
	return true, common.CodeSuccess, ""
}

// ResetAgent clears the per-run state of a canvas (history, retrieval,
// memory, path) and zeroes every "sys.*" / "env.*" global. The handler
// serves POST /api/v1/agents/:canvas_id/reset and does not sync a Canvas
// replica: the Kvrocks-backed runtime replica (distributed lock + 3h TTL)
// is intentionally not used. The Go agent port runs every agent through
// eino's compose.Workflow.Invoke, which is reconstructed from the DSL on
// each run, so the replica's read-side acceleration is unnecessary and its
// write-side adds an out-of-band DB/cache sync for no benefit. UpdateAgent /
// CreateAgent follow the same convention — DSL write only, no Redis replica.
//
// The reset DSL is returned in the response body so the front-end
// can render the new state without an extra GET.
// @Summary Reset Agent
// @Tags agents
// @Produce json
// @Param canvas_id path string true "canvas id"
// @Success 200 {object} map[string]interface{}
// @Router /api/v1/agents/{canvas_id}/reset [post]
func (h *AgentHandler) ResetAgent(c *gin.Context) {
	common.StartOperationLog(c, "reset_agent")
	defer common.FinishOperationLog(c)

	canvasID := c.Param("canvas_id")
	dsl, err := h.agentService.ResetAgent(c.Request.Context(), canvasID)
	if err != nil {
		ec, em := mapAgentError(err)
		common.RespondError(c, ec, em)
		return
	}
	common.RespondSuccess(c, dsl, "success")
}

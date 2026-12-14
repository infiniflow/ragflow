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

// Package handler contains all HTTP request handlers
// This file implements Memory-related API endpoint handlers
// Each method corresponds to an API endpoint in the Python memory_api.py
package handler

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"ragflow/internal/common"
	"ragflow/internal/permission"
	permissionresponse "ragflow/internal/permission/response"
	"ragflow/internal/service"
)

const memoryFactTraceHeader = "X-RAGFlow-Fact-Trace"

// MemoryHandler handles Memory-related HTTP requests
// Responsible for processing all Memory-related HTTP requests
// Each method corresponds to an API endpoint, implementing the same logic as Python memory_api.py
type MemoryHandler struct {
	memoryService *service.MemoryService // Reference to Memory business service layer
}

// NewMemoryHandler creates a new MemoryHandler instance
//
// Parameters:
//   - memoryService: Pointer to MemoryService business service layer
//
// Returns:
//   - *MemoryHandler: Initialized handler instance
func NewMemoryHandler(memoryService *service.MemoryService) *MemoryHandler {
	return &MemoryHandler{
		memoryService: memoryService,
	}
}

// CreateMemory handles POST request for creating Memory
// API Path: POST /api/v1/memories
//
// Function:
//   - Creates a new memory record
//   - Supports automatic system_prompt generation
//   - Supports name deduplication (if name exists, adds sequence number)
//
// Request Parameters (JSON Body):
//   - name (required): Memory name, max 128 characters
//   - memory_type (optional): Memory type array, supports ["raw", "memory_facts"];
//     raw stores the conversation as it arrived, memory_facts compiles it into the
//     hindsight-style fact graph. An omitted list selects the default pipeline.
//   - embd_id (required): Embedding model ID
//   - llm_id (required): LLM model ID
//   - tenant_embd_id (optional): Tenant embedding model ID
//   - tenant_llm_id (optional): Tenant LLM model ID
//
// Response Format:
//   - code: Status code (0=success, other=error)
//   - message: "success" on success, error message on failure
//   - data: Memory object on success
//
// Business Logic:
//  1. Apply billing and application quotas
//  2. Parse and validate request parameters
//  3. Call service layer to create memory
//  4. Return creation result
func (h *MemoryHandler) CreateMemory(c *gin.Context) {
	common.StartOperationLog(c, "create_memory")
	defer common.FinishOperationLog(c)

	user, errorCode, err := billingQuotaUser(c)
	if err != nil {
		common.RespondError(c, errorCode, err.Error())
		return
	}
	if !billingEnforceApps(c, user.ID) {
		return
	}

	// Parse JSON request body
	var req service.CreateMemoryRequest
	if err = c.ShouldBindJSON(&req); err != nil {
		common.RespondError(c, common.CodeBadRequest, err.Error())
		return
	}

	// Validate required field: name
	if strings.TrimSpace(req.Name) == "" {
		common.RespondError(c, common.CodeArgumentError, "name is required")
		return
	}

	// memory_type is optional: an omitted or empty list selects the default
	// pipeline (memory_facts) inside the service, so the form can leave the
	// selector empty without failing the create.

	// Validate required field: embd_id
	if req.EmbdID == "" {
		common.RespondError(c, common.CodeArgumentError, "embedding model ID is required")
		return
	}

	// Validate required field: llm_id
	if req.LLMID == "" {
		common.RespondError(c, common.CodeArgumentError, "language model ID is required")
		return
	}

	// Record request parsing completion time (for timing)
	ctx := c.Request.Context()

	// Call service layer to create memory
	result, err := h.memoryService.CreateMemory(ctx, &req)
	if err != nil {
		errMsg := err.Error()
		// Determine if it's an argument error and return appropriate error code
		if isArgumentError(errMsg) {
			common.RespondError(c, common.CodeArgumentError, errMsg)
			return
		}

		// Other errors return server error
		common.RespondError(c, common.CodeServerError, errMsg)
		return
	}

	common.SetOperationResource(c, "memory_id", result.ID)

	// Return success response
	common.RespondSuccess(c, result, "success")
}

// UpdateMemory handles PUT request for updating Memory
// API Path: PUT /api/v1/memories/:memory_id
//
// Function:
//   - Updates configuration information for the specified memory
//   - Supports partial updates: only update passed fields
//
// Request Parameters (JSON Body):
//   - name (optional): Memory name
//   - permissions (optional): Permission setting ["me", "team", "all"]
//   - llm_id (optional): LLM model ID
//   - embd_id (optional): Embedding model ID
//   - tenant_llm_id (optional): Tenant LLM model ID
//   - tenant_embd_id (optional): Tenant embedding model ID
//   - memory_type (optional): Memory type array
//   - memory_size (optional): Memory size, range (0, 5242880]
//   - forgetting_policy (optional): Forgetting policy, default "FIFO"
//   - temperature (optional): Temperature parameter, range [0, 1]
//   - avatar (optional): Avatar URL
//   - description (optional): Description
//   - system_prompt (optional): System prompt
//   - user_prompt (optional): User prompt
//
// Business Rules:
//   - name length <= 128 characters
//   - Cannot update tenant_embd_id, embd_id, memory_type when memory_size > 0
//   - When updating memory_type, system_prompt is automatically regenerated if it's the default
func (h *MemoryHandler) UpdateMemory(c *gin.Context) {
	common.StartOperationLog(c, "update_memory")
	defer common.FinishOperationLog(c)

	// Get memory_id from URL path
	memoryID := c.Param("memory_id")
	if memoryID == "" {
		common.RespondError(c, common.CodeArgumentError, "memory ID is required")
		return
	}

	// Parse JSON request body
	var req service.UpdateMemoryRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		common.RespondError(c, common.CodeBadRequest, err.Error())
		return
	}

	ctx := c.Request.Context()

	// Call service layer to update memory
	result, err := h.memoryService.UpdateMemory(ctx, memoryID, &req)
	if err != nil {
		if respondPermissionErrorIf(c, err, true) {
			return
		}
		errMsg := err.Error()
		// Check if it's a "not found" error
		if strings.Contains(errMsg, "not found") {
			common.RespondError(c, common.CodeNotFound, errMsg)
			return
		}

		// Check if it's an argument error
		if isArgumentError(errMsg) {
			common.RespondError(c, common.CodeArgumentError, errMsg)
			return
		}

		// Other errors return server error
		common.RespondError(c, common.CodeServerError, errMsg)
		return
	}

	// Return success response
	common.RespondSuccess(c, result, "success")
}

// DeleteMemory handles DELETE request for deleting Memory
// API Path: DELETE /api/v1/memories/:memory_id
//
// Function:
//   - Deletes the specified memory record
//   - Also deletes associated message data
//
// Business Logic:
//  1. Check if memory exists
//  2. Delete memory record
//  3. Delete associated message index
func (h *MemoryHandler) DeleteMemory(c *gin.Context) {
	common.StartOperationLog(c, "delete_memory")
	defer common.FinishOperationLog(c)

	// Get memory_id from URL path
	memoryID := c.Param("memory_id")
	if memoryID == "" {
		common.RespondError(c, common.CodeArgumentError, "memory ID is required")
		return
	}

	ctx := c.Request.Context()

	// Call service layer to delete memory (with access control)
	err := h.memoryService.DeleteMemory(ctx, memoryID)
	if err != nil {
		if respondPermissionErrorIf(c, err, true) {
			return
		}
		errMsg := err.Error()
		// Check if it's a "not found" error
		if strings.Contains(errMsg, "not found") {
			common.RespondError(c, common.CodeNotFound, errMsg)
			return
		}

		// Other errors return server error
		common.RespondError(c, common.CodeServerError, errMsg)
		return
	}

	// Return success response
	common.RespondSuccess(c, nil, "success")
}

// splitQueryValues returns every value sent under the repeated query key,
// splitting each occurrence on commas, trimming whitespace and dropping empty
// entries. It returns nil when the key carries no values.
func splitQueryValues(c *gin.Context, key string) []string {
	var values []string
	for _, item := range c.QueryArray(key) {
		for _, value := range strings.Split(item, ",") {
			if trimmed := strings.TrimSpace(value); trimmed != "" {
				values = append(values, trimmed)
			}
		}
	}
	return values
}

// ListMemories handles GET request for listing Memories
// API Path: GET /api/v1/memories
//
// Function:
//   - Lists memories accessible to the current user
//   - Supports multiple filter conditions
//   - Supports pagination and keyword search
//
// Query Parameters:
//   - memory_type (optional): Memory type filter, supports repeated keys and comma-separated multiple types
//   - owner_ids (optional): Resource owner user IDs, supports repeated keys and comma-separated IDs
//   - storage_type (optional): Storage type filter
//   - keywords (optional): Keyword search (fuzzy match on name)
//   - access_user_id (optional): Also require the specified user's memory permissions
//   - page (optional): Page number, default 1
//   - page_size (optional): Items per page, default 30
//
// Response Format:
//   - code: Status code
//   - message: "success"
//   - data.memory_list: Array of Memory objects
//   - data.total_count: Total record count
func (h *MemoryHandler) ListMemories(c *gin.Context) {
	page, pageSize, err := common.ParsePagination(c.Request.URL.Query())
	if err != nil {
		common.RespondError(c, common.CodeArgumentError, err.Error())
		return
	}

	if c.Query("type") == "filter" {
		result, err := h.memoryService.ListMemoryFilters(c.Request.Context())
		if err != nil {
			common.RespondError(c, common.CodeServerError, err.Error())
			return
		}
		common.RespondSuccess(c, result, "success")
		return
	}

	permissionFilter, err := parsePermissionFilter(c)
	if err != nil {
		common.RespondError(c, common.CodeArgumentError, err.Error())
		return
	}

	// Parse query parameters
	storageType := c.Query("storage_type")
	keywords := c.Query("keywords")

	// Parse memory_type parameter (repeated query keys and comma separation)
	memoryTypes := splitQueryValues(c, "memory_type")

	ownerIDs := splitQueryValues(c, "owner_ids")

	ctx := c.Request.Context()

	// Call service layer to get memory list
	result, err := h.memoryService.ListMemories(ctx, ownerIDs, memoryTypes, storageType, keywords, page, pageSize, c.Query("access_user_id"), permissionFilter)
	if err != nil {
		code := common.CodeServerError
		if errors.Is(err, permission.ErrUnauthenticated) || errors.Is(err, permission.ErrPermissionDenied) ||
			errors.Is(err, permission.ErrMembershipNotFound) || errors.Is(err, permission.ErrResourceNotFound) {
			code, err = permissionresponse.Normalize(err)
		}
		common.RespondError(c, code, err.Error())
		return
	}

	// Return success response
	common.RespondSuccess(c, result, "success")
}

// GetMemoryConfig handles GET request for getting Memory configuration
// API Path: GET /api/v1/memories/:memory_id/config
//
// Function:
//   - Gets complete configuration information for the specified memory
//   - Includes owner name (obtained via JOIN with user table)
//
// Response Format:
//   - code: Status code
//   - message: "success"
//   - data: Memory object, including owner_name field
func (h *MemoryHandler) GetMemoryConfig(c *gin.Context) {
	// Get memory_id from URL path
	memoryID := c.Param("memory_id")
	if memoryID == "" {
		common.RespondError(c, common.CodeArgumentError, "memory ID is required")
		return
	}

	ctx := c.Request.Context()

	// Call service layer to get memory configuration (with access control)
	result, err := h.memoryService.GetMemoryConfig(ctx, memoryID)
	if err != nil {
		if respondPermissionErrorIf(c, err, true) {
			return
		}
		errMsg := err.Error()
		// Check if it's a "not found" error
		if strings.Contains(errMsg, "not found") {
			common.RespondError(c, common.CodeNotFound, errMsg)
			return
		}

		// Other errors return server error
		common.RespondError(c, common.CodeServerError, errMsg)
		return
	}

	// Return success response
	common.RespondSuccess(c, result, "success")
}

// GetMemoryConsolidation handles GET /api/v1/memories/:memory_id/consolidation.
//
// It reports the observation consolidation state: whether a pass is pending or
// running, when the last successful pass finished, and the last error when one
// failed. The durable retry lives in the memory task; this endpoint only reads.
func (h *MemoryHandler) GetMemoryConsolidation(c *gin.Context) {
	memoryID := strings.TrimSpace(c.Param("memory_id"))
	if memoryID == "" {
		common.RespondError(c, common.CodeArgumentError, "memory_id is required")
		return
	}
	result, err := h.memoryService.GetConsolidation(c.Request.Context(), memoryID)
	if err != nil {
		if respondPermissionErrorIf(c, err, true) {
			return
		}
		if strings.Contains(err.Error(), "not found") {
			common.RespondError(c, common.CodeNotFound, err.Error())
			return
		}
		common.RespondError(c, common.CodeServerError, err.Error())
		return
	}
	common.RespondSuccess(c, result, "success")
}

// TriggerMemoryConsolidation handles POST /api/v1/memories/:memory_id/consolidate.
//
// It queues one consolidation pass. Extraction queues the same pass after it
// stores rows, so this is the manual entry point used when a pass failed or when
// an operator wants the current rows folded immediately.
func (h *MemoryHandler) TriggerMemoryConsolidation(c *gin.Context) {
	memoryID := strings.TrimSpace(c.Param("memory_id"))
	if memoryID == "" {
		common.RespondError(c, common.CodeArgumentError, "memory_id is required")
		return
	}
	result, err := h.memoryService.RequestConsolidation(c.Request.Context(), memoryID)
	if err != nil {
		if respondPermissionErrorIf(c, err, false) {
			return
		}
		if strings.Contains(err.Error(), "not found") {
			common.RespondError(c, common.CodeNotFound, err.Error())
			return
		}
		common.RespondError(c, common.CodeServerError, err.Error())
		return
	}
	common.RespondSuccess(c, result, "success")
}

// ResetMemoryConsolidation handles POST /api/v1/memories/:memory_id/consolidation/reset.
//
// It clears the consolidation failure mark from the memory's rows and queues a
// pass. Without it a row a pass could not merge is skipped forever, so the UI's
// "retry failed rows" button needs this entry point rather than a plain
// consolidate trigger.
func (h *MemoryHandler) ResetMemoryConsolidation(c *gin.Context) {
	memoryID := strings.TrimSpace(c.Param("memory_id"))
	if memoryID == "" {
		common.RespondError(c, common.CodeArgumentError, "memory_id is required")
		return
	}
	result, err := h.memoryService.ResetConsolidation(c.Request.Context(), memoryID)
	if err != nil {
		if respondPermissionErrorIf(c, err, false) {
			return
		}
		if strings.Contains(err.Error(), "not found") {
			common.RespondError(c, common.CodeNotFound, err.Error())
			return
		}
		common.RespondError(c, common.CodeServerError, err.Error())
		return
	}
	common.RespondSuccess(c, result, "success")
}

// GetMemoryMessages handles GET request for getting Memory messages
// API Path: GET /api/v1/memories/:memory_id
//
// Function:
//   - Gets message list associated with the specified memory
//   - Supports filtering by agent_id
//   - Supports keyword search and pagination
//
// Query Parameters:
//   - agent_id (optional): Agent ID filter, supports comma-separated multiple
//   - keywords (optional): Keyword search
//   - page (optional): Page number, default 1
//   - page_size (optional): Items per page, default 30
//
// Response Format:
//   - code: Status code
//   - message: "success"
//   - data.messages: Array of message objects
//   - data.storage_type: Storage type
func (h *MemoryHandler) GetMemoryMessages(c *gin.Context) {

	memoryID := strings.TrimSpace(c.Param("memory_id"))
	if memoryID == "" {
		common.RespondError(c, common.CodeArgumentError, "memory_id is required")
		return
	}

	agentIDs := splitQueryValues(c, "agent_id")

	keywords := strings.TrimSpace(c.DefaultQuery("keywords", ""))
	page, pageSize, err := common.ParsePagination(c.Request.URL.Query())
	if err != nil {
		common.RespondError(c, common.CodeArgumentError, err.Error())
		return
	}

	data, err := h.memoryService.GetMemoryMessages(c.Request.Context(), memoryID, agentIDs, keywords, page, pageSize)
	if err != nil {
		if respondPermissionErrorIf(c, err, true) {
			return
		}
		if isMemoryServiceNotFound(err) {
			common.RespondError(c, common.CodeNotFound, err.Error())
			return
		}
		common.RespondError(c, common.CodeServerError, err.Error())
		return
	}

	common.RespondSuccess(c, data, "success")
}

type messageMemoryIDs []string

func (ids *messageMemoryIDs) UnmarshalJSON(data []byte) error {
	var single string
	if err := json.Unmarshal(data, &single); err == nil {
		if strings.TrimSpace(single) != "" {
			*ids = []string{single}
		}
		return nil
	}

	var many []string
	if err := json.Unmarshal(data, &many); err != nil {
		return err
	}
	*ids = many
	return nil
}

type AddMessageRequest struct {
	MemoryIDs     messageMemoryIDs `json:"memory_id" binding:"required"`
	AgentID       string           `json:"agent_id" binding:"required"`
	SessionID     string           `json:"session_id" binding:"required"`
	UserInput     string           `json:"user_input"`
	AgentResponse string           `json:"agent_response"`
	UserID        string           `json:"user_id"`
	// ConversationAt is when the turn happened (RFC 3339 or "2006-01-02
	// 15:04:05"). Omit it for a live turn; supply it when importing history so
	// extraction anchors relative dates to the conversation, not to now.
	ConversationAt string `json:"conversation_at"`
	// Messages submits a whole session in one call. Each turn keeps its own
	// timestamp, and extraction sees the turns together, which is how hindsight's
	// retain batch reads a conversation. When set, the single-turn fields above
	// are ignored.
	Messages []AddMessageTurnRequest `json:"messages"`
}

// AddMessageTurnRequest is one exchange inside a batched session submission.
type AddMessageTurnRequest struct {
	UserInput      string `json:"user_input"`
	AgentResponse  string `json:"agent_response"`
	ConversationAt string `json:"conversation_at"`
}

// AddMessage handles POST request for adding messages
// API Path: POST /api/v1/messages
//
// Function:
//   - Adds messages to one or more memories
//   - Messages will be embedded and saved to vector database
//   - Creates asynchronous task for processing
//
// Request Parameters (JSON Body):
//   - memory_id (required): Memory ID or ID array
//   - agent_id (required): Agent ID
//   - session_id (required): Session ID
//   - user_input (required): User input
//   - agent_response (required): Agent response
//   - user_id (optional): User ID
func (h *MemoryHandler) AddMessage(c *gin.Context) {
	common.StartOperationLog(c, "request_memory_message_add")
	defer common.FinishOperationLog(c)

	currentUserID := strings.TrimSpace(permission.UserIDFromContext(c.Request.Context()))

	var reqBody AddMessageRequest
	if err := c.ShouldBindJSON(&reqBody); err != nil {
		common.RespondError(c, common.CodeArgumentError, "body arguments is required: "+err.Error())
		return
	}
	if len(reqBody.MemoryIDs) == 0 {
		common.RespondError(c, common.CodeArgumentError, "memory_id is required")
		return
	}

	var memoryIDs []string
	for _, value := range reqBody.MemoryIDs {
		for id := range strings.SplitSeq(value, ",") {
			if id = strings.TrimSpace(id); id != "" {
				memoryIDs = append(memoryIDs, id)
			}
		}
	}
	common.SetOperationResource(c, "memory_ids", memoryIDs)
	if len(memoryIDs) == 1 {
		common.SetOperationResource(c, "memory_id", memoryIDs[0])
	}

	effectiveUserID := currentUserID
	if v, ok := c.Get("auth_via_api_token"); ok {
		if authViaAPIToken, ok := v.(bool); authViaAPIToken && ok {
			effectiveUserID = strings.TrimSpace(reqBody.UserID)
			if effectiveUserID == "" {
				common.RespondError(c, common.CodeArgumentError, "user_id is required")
				return
			}
		}
	}

	turns := make([]service.MemoryTurn, 0, len(reqBody.Messages))
	for index, turn := range reqBody.Messages {
		turnAt, err := service.NormalizeConversationAt(turn.ConversationAt)
		if err != nil {
			common.RespondError(c, common.CodeArgumentError, fmt.Sprintf("messages[%d]: %s", index, err.Error()))
			return
		}
		if strings.TrimSpace(turn.UserInput) == "" && strings.TrimSpace(turn.AgentResponse) == "" {
			common.RespondError(c, common.CodeArgumentError, fmt.Sprintf("messages[%d] is empty", index))
			return
		}
		turns = append(turns, service.MemoryTurn{
			UserInput:     turn.UserInput,
			AgentResponse: turn.AgentResponse,
			CreatedAt:     turnAt,
		})
	}
	if len(turns) == 0 && (strings.TrimSpace(reqBody.UserInput) == "" || strings.TrimSpace(reqBody.AgentResponse) == "") {
		common.RespondError(c, common.CodeArgumentError, "user_input and agent_response are required")
		return
	}

	conversationAt, err := service.NormalizeConversationAt(reqBody.ConversationAt)
	if err != nil {
		common.RespondError(c, common.CodeArgumentError, err.Error())
		return
	}

	msg := service.MemoryMessage{
		UserID:        effectiveUserID,
		AgentID:       reqBody.AgentID,
		SessionID:     reqBody.SessionID,
		UserInput:     reqBody.UserInput,
		AgentResponse: reqBody.AgentResponse,
		CreatedAt:     conversationAt,
		Turns:         turns,
	}
	// A batch is anchored to its newest turn so relative dates in the last
	// exchange resolve against the session's own clock.
	for _, turn := range turns {
		if turn.CreatedAt > msg.CreatedAt {
			msg.CreatedAt = turn.CreatedAt
		}
	}

	ok, message, err := h.memoryService.AddMessage(c.Request.Context(), []string(reqBody.MemoryIDs), msg)
	if err != nil || !ok {
		common.RespondError(c, common.CodeServerError, "Some messages failed to add. Detail:"+message)
		return
	}

	common.RespondSuccess(c, nil, message)
}

// ForgetMessage handles DELETE request for forgetting messages.
// API Path: DELETE /api/v1/messages/{memory_id}:{message_id}
//
// Function:
//   - Soft-deletes the specified message (sets forget_at timestamp)
//   - Message is not immediately deleted from database, but marked as "forgotten"
//
// Parameter Format:
//   - memory_id: Memory ID
//   - message_id: Message ID (integer)
func (h *MemoryHandler) ForgetMessage(c *gin.Context) {
	common.StartOperationLog(c, "forget_memory_message")
	defer common.FinishOperationLog(c)

	memoryID, messageID, err := parseMemoryMessagePath(c.Param("memory_message"))
	if err != nil {
		common.RespondError(c, common.CodeArgumentError, err.Error())
		return
	}

	common.SetOperationResource(c, "memory_id", memoryID)
	common.SetOperationResource(c, "message_id", messageID)

	if err = h.memoryService.ForgetMessage(c.Request.Context(), memoryID, messageID); err != nil {
		if respondPermissionErrorIf(c, err, true) {
			return
		}
		errMsg := err.Error()
		if isMemoryServiceNotFound(err) {
			common.RespondError(c, common.CodeNotFound, errMsg)
			return
		}

		common.RespondError(c, common.CodeServerError, "Internal server error:"+errMsg)
		return
	}

	common.RespondSuccess(c, nil, "success")
}

func isMemoryServiceNotFound(err error) bool {
	var notFoundErr *service.ResourceNotFoundError
	return errors.As(err, &notFoundErr) && notFoundErr.Resource == "Memory"
}

func parseMemoryMessagePath(memoryMessage string) (string, int64, error) {
	memoryMessage = strings.TrimSpace(memoryMessage)
	if memoryMessage == "" {
		return "", 0, errors.New("memory_id and message_id are required")
	}

	parts := strings.Split(memoryMessage, ":")
	if len(parts) != 2 {
		return "", 0, errors.New("message path must be formatted as memory_id:message_id")
	}

	memoryID := strings.TrimSpace(parts[0])
	messageIDText := strings.TrimSpace(parts[1])
	if memoryID == "" {
		return "", 0, errors.New("memory_id is required")
	}
	if messageIDText == "" {
		return "", 0, errors.New("message_id is required")
	}

	messageID, err := strconv.ParseInt(messageIDText, 10, 64)
	if err != nil || messageID < 0 {
		return "", 0, errors.New("message_id must be a non-negative integer")
	}

	return memoryID, messageID, nil
}

// UpdateMessage handles PUT request for updating message status
// API Path: PUT /api/v1/messages/:memory_id/:message_id
//
// Function:
//   - Updates status of the specified message
//   - status is a boolean, converted to integer for storage (true=1, false=0)
//
// Request Parameters (JSON Body):
//   - status (required): Message status, boolean
func (h *MemoryHandler) UpdateMessage(c *gin.Context) {
	common.StartOperationLog(c, "update_memory_message_status")
	defer common.FinishOperationLog(c)

	memoryID, messageID, err := parseMemoryMessagePath(c.Param("memory_message"))
	if err != nil {
		common.RespondError(c, common.CodeArgumentError, err.Error())
		return
	}

	common.SetOperationResource(c, "memory_id", memoryID)
	common.SetOperationResource(c, "message_id", messageID)

	var req map[string]interface{}
	if err = json.NewDecoder(c.Request.Body).Decode(&req); err != nil {
		common.Respond(c, http.StatusBadRequest, common.CodeArgumentError, nil, err.Error())
		return
	}

	status, ok := req["status"].(bool)
	if !ok {
		common.RespondError(c, common.CodeArgumentError, "Status must be a boolean.")
		return
	}

	ok, err = h.memoryService.UpdateMessageStatus(c.Request.Context(), memoryID, messageID, status)
	if err != nil || !ok {
		if respondPermissionErrorIf(c, err, true) {
			return
		}
		if isMemoryServiceNotFound(err) {
			common.RespondError(c, common.CodeNotFound, err.Error())
			return
		}
		common.RespondError(c, common.CodeServerError, "Internal server error:"+err.Error())
		return
	}

	common.RespondSuccess(c, nil, "success")
}

// GetMessageContent handles GET request for getting message content
// API Path: GET /api/v1/messages/:memory_id/:message_id/content
//
// Function:
//   - Gets complete content of the specified message
//   - doc_id format: memory_id + "_" + message_id
//
// Parameter Format:
//   - memory_id: Memory ID
//   - message_id: Message ID (integer)
//

func (h *MemoryHandler) GetMessageContent(c *gin.Context) {

	memoryID, messageID, err := parseMemoryMessagePath(c.Param("memory_message"))
	if err != nil {
		common.RespondError(c, common.CodeArgumentError, err.Error())
		return
	}

	data, err := h.memoryService.GetMessageContent(c.Request.Context(), memoryID, messageID)
	if err != nil {
		if respondPermissionErrorIf(c, err, true) {
			return
		}
		if _, ok := err.(*service.ResourceNotFoundError); ok {
			common.RespondError(c, common.CodeNotFound, err.Error())
			return
		}
		common.RespondError(c, common.CodeServerError, err.Error())
		return
	}

	common.RespondSuccess(c, data, "success")
}

// SearchMessage handles GET request for searching messages
// API Path: GET /api/v1/messages/search
//
// Function:
//   - Searches messages across multiple memories
//   - Supports vector similarity search and keyword search
//   - Fuses results from both search methods
//
// Query Parameters:
//   - memory_id (optional): Memory ID list, supports comma separation
//   - query (optional): Search query text
//   - similarity_threshold (optional): Similarity threshold, default 0.2
//   - keywords_similarity_weight (optional): Keyword weight, default 0.7
//   - top_n (optional): Number of results to return, default 5
//   - agent_id (optional): Agent ID filter
//   - session_id (optional): Session ID filter
//   - user_id (optional): User ID filter
func (h *MemoryHandler) SearchMessage(c *gin.Context) {

	memoryIDs := splitQueryValues(c, "memory_id")

	query := c.Query("query")

	similarityThreshold, err := strconv.ParseFloat(c.DefaultQuery("similarity_threshold", "0.2"), 64)
	if err != nil || math.IsNaN(similarityThreshold) || math.IsInf(similarityThreshold, 0) || similarityThreshold < 0 || similarityThreshold > 1 {
		common.RespondError(c, common.CodeArgumentError, "similarity_threshold must be a finite number between 0 and 1")
		return
	}
	keywordsSimilarityWeight, err := strconv.ParseFloat(c.DefaultQuery("keywords_similarity_weight", "0.7"), 64)
	if err != nil || math.IsNaN(keywordsSimilarityWeight) || math.IsInf(keywordsSimilarityWeight, 0) || keywordsSimilarityWeight < 0 || keywordsSimilarityWeight > 1 {
		common.RespondError(c, common.CodeArgumentError, "keywords_similarity_weight must be a finite number between 0 and 1")
		return
	}
	topN, _ := strconv.Atoi(c.DefaultQuery("top_n", "5"))
	if topN <= 0 || topN > 100 {
		common.RespondError(c, common.CodeArgumentError, "top_n must be between 1 and 100")
		return
	}

	agentID := c.DefaultQuery("agent_id", "")
	sessionID := c.DefaultQuery("session_id", "")

	filterDict := map[string]interface{}{
		"memory_id":  memoryIDs,
		"agent_id":   agentID,
		"session_id": sessionID,
		"user_id":    c.DefaultQuery("user_id", ""),
	}
	// message_type narrows the shared message index to one or more fact types
	// (semantic/episodic/procedural) or raw conversations.
	if messageTypes := splitQueryValues(c, "message_type"); len(messageTypes) > 0 {
		filterDict["message_type"] = messageTypes
	}

	params := map[string]interface{}{
		"query":                      query,
		"similarity_threshold":       similarityThreshold,
		"keywords_similarity_weight": keywordsSimilarityWeight,
		"top_n":                      topN,
		"offset":                     c.DefaultQuery("offset", "0"),
	}
	for _, key := range []string{"as_of", "valid_at_from", "valid_at_to"} {
		if value := strings.TrimSpace(c.Query(key)); value != "" {
			params[key] = value
		}
	}

	res, code, err := h.memoryService.SearchMessage(c.Request.Context(), filterDict, params)
	if err != nil {
		common.RespondError(c, code, err.Error())
		return
	}

	common.RespondSuccessList(c, res, "success")
}

// ListMemoryFacts handles GET /api/v1/memories/:memory_id/facts.
//
// It lists or searches only the extracted facts of one memory (every built-in
// pipeline), leaving the raw conversations out. Retrieval is the same hybrid
// vector+keyword path as the message search, plus the validity filters:
//   - message_type (optional): restrict to specific fact types
//   - query (optional): when empty the facts are listed newest-first
//   - as_of: facts that were true at that instant
//   - valid_at_from / valid_at_to: facts whose validity started in the window
func (h *MemoryHandler) ListMemoryFacts(c *gin.Context) {
	memoryID := strings.TrimSpace(c.Param("memory_id"))
	if memoryID == "" {
		common.RespondError(c, common.CodeArgumentError, "memory_id is required")
		return
	}
	filterDict, params, ok := parseListMemoryFactsParams(c)
	if !ok {
		return
	}

	res, code, err := h.memoryService.SearchFacts(c.Request.Context(), memoryID, filterDict, params)
	if err != nil {
		common.RespondError(c, code, err.Error())
		return
	}
	common.RespondSuccessList(c, res, "success")
}

// parseListMemoryFactsParams validates and builds the filter and search parameter
// maps for GET /api/v1/memories/:memory_id/facts.
func parseListMemoryFactsParams(c *gin.Context) (map[string]interface{}, map[string]interface{}, bool) {
	similarityThreshold, err := strconv.ParseFloat(c.DefaultQuery("similarity_threshold", "0.2"), 64)
	if err != nil || math.IsNaN(similarityThreshold) || math.IsInf(similarityThreshold, 0) || similarityThreshold < 0 || similarityThreshold > 1 {
		common.RespondError(c, common.CodeArgumentError, "similarity_threshold must be a finite number between 0 and 1")
		return nil, nil, false
	}
	keywordsSimilarityWeight, err := strconv.ParseFloat(c.DefaultQuery("keywords_similarity_weight", "0.7"), 64)
	if err != nil || math.IsNaN(keywordsSimilarityWeight) || math.IsInf(keywordsSimilarityWeight, 0) || keywordsSimilarityWeight < 0 || keywordsSimilarityWeight > 1 {
		common.RespondError(c, common.CodeArgumentError, "keywords_similarity_weight must be a finite number between 0 and 1")
		return nil, nil, false
	}
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "10"))
	if limit <= 0 || limit > 100 {
		common.RespondError(c, common.CodeArgumentError, "limit must be between 1 and 100")
		return nil, nil, false
	}
	offset, _ := strconv.Atoi(c.DefaultQuery("offset", "0"))
	if offset < 0 {
		common.RespondError(c, common.CodeArgumentError, "offset must be greater than or equal to 0")
		return nil, nil, false
	}

	filterDict := map[string]interface{}{
		"agent_id":   c.DefaultQuery("agent_id", ""),
		"session_id": c.DefaultQuery("session_id", ""),
		"user_id":    c.DefaultQuery("user_id", ""),
	}
	if messageTypes := splitQueryValues(c, "message_type"); len(messageTypes) > 0 {
		filterDict["message_type"] = messageTypes
	}
	params := map[string]interface{}{
		"query":                      c.Query("query"),
		"similarity_threshold":       similarityThreshold,
		"keywords_similarity_weight": keywordsSimilarityWeight,
		"top_n":                      limit,
		"offset":                     offset,
	}
	// arms restricts recall to a subset (semantic,lexical,graph,temporal). It
	// exists for offline ablations; the service rejects unknown names.
	for _, key := range []string{"as_of", "valid_at_from", "valid_at_to", "query_date", "arms", "boosts"} {
		if value := strings.TrimSpace(c.Query(key)); value != "" {
			params[key] = value
		}
	}
	// fusion selects how the arms combine: "rrf" (default) fuses four arms in Go,
	// "weighted_sum" keeps the pre-existing engine-side hybrid for an A/B.
	if fusion := strings.ToLower(strings.TrimSpace(c.Query("fusion"))); fusion != "" {
		if fusion != "rrf" && fusion != "weighted_sum" {
			common.RespondError(c, common.CodeArgumentError, "fusion must be rrf or weighted_sum")
			return nil, nil, false
		}
		params["fusion"] = fusion
	}
	// The context guards are optional cut-offs between fusion and the caller:
	// evidence_floor (absolute dense score, 0 disables) and observation_quota
	// (share of observation rows, 0..1). Both default to off so the ranking
	// stays exactly as the arms produced it.
	for _, key := range []string{"evidence_floor", "observation_quota"} {
		if value := strings.TrimSpace(c.Query(key)); value != "" {
			number, parseErr := strconv.ParseFloat(value, 64)
			if parseErr != nil || math.IsNaN(number) || math.IsInf(number, 0) || number < 0 || number > 1 {
				common.RespondError(c, common.CodeArgumentError, key+" must be a finite number between 0 and 1")
				return nil, nil, false
			}
			params[key] = number
		}
	}
	// pool pins the fused-list depth. It exists for offline ablations that have
	// to hold the pool fixed while the page size varies; absent, the depth
	// follows the page (offset + top_n x factor).
	if value := strings.TrimSpace(c.Query("pool")); value != "" {
		pool, parseErr := strconv.Atoi(value)
		if parseErr != nil || pool <= 0 {
			common.RespondError(c, common.CodeArgumentError, "pool must be a positive integer")
			return nil, nil, false
		}
		params["pool"] = pool
	}
	// topic_quota, entity_quota, and raw_quota allocate page slots to non-fact
	// channels. An omitted parameter keeps the channel's default policy, while
	// an explicit 0 must survive to disable auto-selection on the service path.
	for _, key := range []string{"topic_quota", "entity_quota", "raw_quota"} {
		if value := strings.TrimSpace(c.Query(key)); value != "" {
			quota, parseErr := strconv.Atoi(value)
			if parseErr != nil || quota < 0 {
				common.RespondError(c, common.CodeArgumentError, key+" must be a non-negative integer")
				return nil, nil, false
			}
			params[key] = quota
		}
	}
	// superseded_last=on puts the statements the memory closed (invalid_at)
	// behind the ones still in force, so a point-value question is answered
	// from the current value rather than from a superseded row that ranked
	// higher on wording alone.
	if value := strings.ToLower(strings.TrimSpace(c.Query("superseded_last"))); value != "" {
		if value != "on" && value != "off" {
			common.RespondError(c, common.CodeArgumentError, "superseded_last must be on or off")
			return nil, nil, false
		}
		params["superseded_last"] = value
	}
	if traceID := c.GetHeader(memoryFactTraceHeader); traceID != "" {
		params["fact_trace_id"] = traceID
	}
	return filterDict, params, true
}

// AnswerMemory handles POST /api/v1/memories/:memory_id/answer.
//
// It answers one question from one memory: the same four-arm recall a fact
// search runs, the memory's reranker, a token budget, and one chat completion
// grounded on the recalled rows. The rows travel back in `based_on`, so a caller
// can show what the answer rested on, and `context_truncated` distinguishes "the
// memory does not record it" from "the budget left it out".
//
// Request Body (JSON):
//   - question (required): the question to answer
//   - top_n (optional): rows considered, default 8, max 100
//   - max_tokens (optional): context budget, default 4096
//   - query_date (optional): anchor for relative dates instead of today
//   - llm_id (optional): answer with this chat model instead of the memory's
//   - arms (optional): restrict recall, e.g. "semantic,bm25,graph,temporal"
func (h *MemoryHandler) AnswerMemory(c *gin.Context) {
	memoryID := strings.TrimSpace(c.Param("memory_id"))
	if memoryID == "" {
		common.RespondError(c, common.CodeArgumentError, "memory_id is required")
		return
	}
	var reqBody service.AnswerMemoryRequest
	if err := c.ShouldBindJSON(&reqBody); err != nil {
		common.RespondError(c, common.CodeArgumentError, "body arguments is required: "+err.Error())
		return
	}
	reqBody.FactTraceID = c.GetHeader(memoryFactTraceHeader)
	result, err := h.memoryService.AnswerMemory(c.Request.Context(), memoryID, &reqBody)
	if err != nil {
		if respondPermissionErrorIf(c, err, true) {
			return
		}
		if strings.Contains(err.Error(), "not found") {
			common.RespondError(c, common.CodeNotFound, err.Error())
			return
		}
		respondCodedError(c, err)
		return
	}
	common.RespondSuccess(c, result, "success")
}

// GetMessages handles GET request for getting message list
// API Path: GET /api/v1/messages
//
// Function:
//   - Gets recent messages from specified memories
//   - Supports filtering by agent_id and session_id
//
// Query Parameters:
//   - memory_id (required): Memory ID list, supports comma separation
//   - agent_id (optional): Agent ID filter
//   - session_id (optional): Session ID filter
//   - limit (optional): Number of results to return, default 10
func (h *MemoryHandler) GetMessages(c *gin.Context) {

	memoryIDs := splitQueryValues(c, "memory_id")

	agentID := c.DefaultQuery("agent_id", "")
	sessionID := c.DefaultQuery("session_id", "")
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "10"))
	if limit <= 0 || limit > 100 {
		common.RespondError(c, common.CodeArgumentError, "limit must be between 1 and 100")
		return
	}
	if len(memoryIDs) == 0 {
		common.RespondError(c, common.CodeArgumentError, "memory_ids is required.")
		return
	}

	data, code, err := h.memoryService.GetMessages(c.Request.Context(), memoryIDs, agentID, sessionID, limit)
	if err != nil {
		common.RespondError(c, code, err.Error())
		return
	}

	common.RespondSuccessList(c, data, "success")
}

// isArgumentError determines if an error message is an argument error
//
// Function:
//   - Checks if the error message contains any argument validation-related prefixes
//   - Used to distinguish argument errors from server errors
//
// Parameters:
//   - msg: Error message string
//
// Returns:
//   - bool: true if it's an argument error, false otherwise
func isArgumentError(msg string) bool {
	// Define list of argument error prefixes
	// Matches Python ArgumentException error messages
	argumentErrorPrefixes := []string{
		"memory name cannot be empty",  // Python: "Memory name cannot be empty or whitespace."
		"name cannot be empty",         // ValidateName trimmed-empty case
		"memory name exceeds limit",    // Memory name exceeds limit
		"name length is",               // ValidateName exceeds limit
		"memory type must be a list",   // memory_type must be a list
		"memory type is not supported", // Unsupported memory_type
	}
	// Check if error message starts with any prefix
	for _, prefix := range argumentErrorPrefixes {
		if len(msg) >= len(prefix) && msg[:len(prefix)] == prefix {
			return true
		}
	}
	return false
}

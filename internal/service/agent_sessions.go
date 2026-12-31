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

package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"ragflow/internal/agent/component"
	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/permission"
	"ragflow/internal/service/historycodec"
)

const (
	agentTagsFieldMax = 512
	agentTagMaxLen    = 64
)

// ListAgentSessionsRequest are the parameters for ListAgentSessions.
type ListAgentSessionsRequest struct {
	SessionID        string
	UserID           string
	Page             int
	PageSize         int
	Keywords         string
	FromDate         string
	ToDate           string
	OrderBy          string
	Desc             bool
	ExpUserID        string
	IncludeDSL       bool
	NoHistory        bool
	IncludeReference bool
	IncludePrompt    bool
}

// ListAgentSessionsResponse is the response body for ListAgentSessions.
type ListAgentSessionsResponse struct {
	Data  []map[string]interface{} `json:"data"`
	Total int64                    `json:"total"`
}

// DeleteAgentSessionsResult wraps DeleteAgentSessionsResponse with a message.
type DeleteAgentSessionsResult struct {
	Data    *DeleteAgentSessionsResponse
	Message string
}

// DeleteAgentSessionsResponse summarises a multi-id delete.
type DeleteAgentSessionsResponse struct {
	SuccessCount int      `json:"success_count"`
	Errors       []string `json:"errors,omitempty"`
}

// CheckCanvasAccess returns true when the user is the canvas owner or
// holds team-level permission for the owner's tenant.
func (s *AgentService) CheckCanvasAccess(ctx context.Context, canvasID string) (bool, error) {
	err := permission.NewDatabaseChecker(dao.DB).CheckResource(ctx, permission.ResourceRef{Kind: permission.ResourceKindCanvas, ID: canvasID}, permission.OperationRead)
	if errors.Is(err, permission.ErrResourceNotFound) {
		return false, dao.ErrUserCanvasNotFound
	}
	if errors.Is(err, permission.ErrPermissionDenied) {
		return false, nil
	}
	return err == nil, err
}

func parseAgentSessionDate(value string, isEnd bool) (*time.Time, error) {
	if value == "" {
		return nil, nil
	}

	// Try flexible ISO 8601 / RFC3339 parsing first.
	if strings.Contains(value, "T") {
		parsed, err := common.ParseISO8601(value)
		if err != nil {
			return nil, err
		}
		local := parsed.Local()
		return &local, nil
	}

	if len(value) == 10 {
		if isEnd {
			value += " 23:59:59"
		} else {
			value += " 00:00:00"
		}
	}

	parsed, err := time.ParseInLocation("2006-01-02 15:04:05", value, time.Local)
	if err != nil {
		return nil, err
	}
	return &parsed, nil
}

func normalizeAgentSession(session *entity.API4Conversation, includeDSL bool) map[string]interface{} {
	messages := parseAgentSessionMessages(session.Message)

	result := map[string]interface{}{
		"agent_version_id": session.AgentVersionID,
		"id":               session.ID,
		"name":             session.Name,
		"agent_id":         session.DialogID,
		"user_id":          session.UserID,
		"exp_user_id":      session.ExpUserID,
		"message":          messages,
		"tokens":           session.Tokens,
		"source":           session.Source,
		"duration":         session.Duration,
		"round":            session.Round,
		"thumb_up":         session.ThumbUp,
		"errors":           session.Errors,
		"version_title":    session.VersionTitle,
		"create_time":      session.CreateTime,
		"create_date":      session.CreateDate,
		"update_time":      session.UpdateTime,
		"update_date":      session.UpdateDate,
	}
	if includeDSL {
		result["dsl"] = session.DSL
	}
	return result
}

func parseAgentSessionMessages(raw json.RawMessage) []map[string]interface{} {
	if len(raw) == 0 {
		return []map[string]interface{}{}
	}
	var messages []map[string]interface{}
	if err := json.Unmarshal(raw, &messages); err != nil {
		return []map[string]interface{}{}
	}
	for _, message := range messages {
		if reference, ok := message["reference"].(map[string]interface{}); ok {
			chunks, _ := reference["chunks"].([]interface{})
			reference["chunks"] = normalizeAgentReferenceChunks(chunks)
		}
	}
	return messages
}

func normalizeAgentReferenceEntry(reference map[string]interface{}) map[string]interface{} {
	if reference == nil {
		return map[string]interface{}{
			"chunks":   []interface{}{},
			"doc_aggs": []interface{}{},
		}
	}
	if _, ok := reference["chunks"]; ok {
		return map[string]interface{}{
			"chunks":   valueOrEmptySlice(reference["chunks"]),
			"doc_aggs": valueOrEmptySlice(reference["doc_aggs"]),
		}
	}
	if _, ok := reference["doc_aggs"]; ok {
		return map[string]interface{}{
			"chunks":   valueOrEmptySlice(reference["chunks"]),
			"doc_aggs": valueOrEmptySlice(reference["doc_aggs"]),
		}
	}
	return map[string]interface{}{
		"chunks":   valueOrEmptySlice(reference["reference"]),
		"doc_aggs": valueOrEmptySlice(reference["doc_aggs"]),
	}
}

func valueOrEmptySlice(value interface{}) interface{} {
	if value == nil {
		return []interface{}{}
	}
	return value
}

func normalizeAgentReferenceChunks(chunks []interface{}) []map[string]interface{} {
	result := make([]map[string]interface{}, 0, len(chunks))
	for _, rawChunk := range chunks {
		chunk, ok := rawChunk.(map[string]interface{})
		if !ok {
			continue
		}
		id := chunk["id"]
		if id == nil || id == "" {
			id = chunk["chunk_id"]
		}
		formatted := map[string]interface{}{
			"id":            id,
			"content":       firstNonNil(chunk["content_with_weight"], chunk["content"]),
			"document_id":   firstNonNil(chunk["doc_id"], chunk["document_id"]),
			"document_name": firstNonNil(chunk["docnm_kwd"], chunk["document_name"]),
			"dataset_id":    firstNonNil(chunk["kb_id"], chunk["dataset_id"]),
			"image_id":      firstNonNil(chunk["image_id"], chunk["img_id"]),
			"positions":     firstNonNil(chunk["positions"], chunk["position_int"]),
		}
		if chunkID := chunk["chunk_id"]; chunkID != nil {
			formatted["chunk_id"] = chunkID
		}
		if refs := entity.DecodeChunkImageRefs(chunk); len(refs) > 0 {
			formatted[entity.ChunkImageRefsKey] = refs
		}
		result = append(result, formatted)
	}
	return result
}

func firstNonNil(values ...interface{}) interface{} {
	for _, value := range values {
		if value != nil {
			return value
		}
	}
	return nil
}

// checkDuplicateSessionIDs returns the de-duplicated id list and a slice of
// human-readable duplicate messages.
func checkDuplicateSessionIDs(ids []string) ([]string, []string) {
	seen := make(map[string]int, len(ids))
	uniqueIDs := make([]string, 0, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		seen[id]++
		if seen[id] == 1 {
			uniqueIDs = append(uniqueIDs, id)
		}
	}

	duplicateMessages := make([]string, 0)
	for _, id := range uniqueIDs {
		if seen[id] > 1 {
			duplicateMessages = append(duplicateMessages, fmt.Sprintf("Duplicate session ids: %s", id))
		}
	}
	return uniqueIDs, duplicateMessages
}

// ListAgentSessions returns paginated agent sessions visible to the caller.
func (s *AgentService) ListAgentSessions(ctx context.Context, agentID string, req ListAgentSessionsRequest) (*ListAgentSessionsResponse, common.ErrorCode, error) {
	if agentID == "" {
		return nil, common.CodeArgumentError, errors.New("agent_id is required")
	}

	ok, err := s.CheckCanvasAccess(ctx, agentID)
	if err != nil {
		// The Python agent API folds "canvas does not exist" into
		// the same 103 access envelope as a permission mismatch
		// (see @_require_canvas_access_async). Surface that
		// shape here instead of a 500 record not found so the
		// front-end does not log a server error for unknown ids.
		if errors.Is(err, dao.ErrUserCanvasNotFound) {
			return nil, common.CodeOperatingError, errors.New("agent not found or no permission")
		}
		return nil, common.CodeServerError, fmt.Errorf("failed to check agent permission: %w", err)
	}
	if !ok {
		return nil, common.CodeOperatingError, errors.New("agent not found or no permission")
	}
	if err := permission.NewDatabaseChecker(dao.DB).CheckResourcePermission(ctx, permission.ResourceRef{
		Kind: permission.ResourceKindCanvas,
		ID:   agentID,
	}, permission.ResourcePermissionWrite); err != nil {
		if errors.Is(err, permission.ErrPermissionDenied) {
			req.ExpUserID = permission.UserIDFromContext(ctx)
		} else {
			return nil, common.CodeServerError, fmt.Errorf("failed to check access to other users' agent sessions: %w", err)
		}
	}

	sessionDAO := NewChatSessionHistoryStore()

	if req.ExpUserID != "" {
		total, rows, err := sessionDAO.ListAgentSessionNames(ctx, dao.DB, agentID, req.ExpUserID, req.Page, req.PageSize)
		if err != nil {
			return nil, common.CodeServerError, err
		}
		return &ListAgentSessionsResponse{Data: rows, Total: total}, common.CodeSuccess, nil
	}

	fromDate, err := parseAgentSessionDate(req.FromDate, false)
	if err != nil {
		return nil, common.CodeArgumentError, err
	}
	toDate, err := parseAgentSessionDate(req.ToDate, true)
	if err != nil {
		return nil, common.CodeArgumentError, err
	}

	total, sessions, err := sessionDAO.ListAgentSessions(ctx, dao.DB, ListAgentSessionsParams{
		ListAgentSessionsParams: dao.ListAgentSessionsParams{
			AgentID:   agentID,
			Page:      req.Page,
			PageSize:  req.PageSize,
			OrderBy:   req.OrderBy,
			Desc:      req.Desc,
			SessionID: req.SessionID,
			UserID:    req.UserID,
			Keywords:  req.Keywords,
			FromDate:  fromDate,
			ToDate:    toDate,
			ExpUserID: req.ExpUserID,
		},
		NoHistory:      req.NoHistory,
		HistoryOptions: sessionHistoryOptions(historycodec.ConversationHistoryOptions{IncludeReference: req.IncludeReference, IncludePrompt: req.IncludePrompt}),
	})
	if err != nil {
		return nil, common.CodeServerError, err
	}
	if err := s.loadAgentSessionVersions(ctx, agentID, sessions, req.IncludeDSL); err != nil {
		return nil, common.CodeServerError, err
	}

	data := make([]map[string]interface{}, 0, len(sessions))
	for _, session := range sessions {
		data = append(data, normalizeAgentSession(session, req.IncludeDSL))
		if req.NoHistory {
			delete(data[len(data)-1], "message")
		}
	}
	return &ListAgentSessionsResponse{Data: data, Total: total}, common.CodeSuccess, nil
}

// GetAgentSession fetches a single conversation belonging to agentID.
func (s *AgentService) GetAgentSession(ctx context.Context, agentID, sessionID string, includeDSL bool, options ...historycodec.ConversationHistoryOptions) (*entity.API4Conversation, common.ErrorCode, error) {
	if sessionID == "" {
		return nil, common.CodeArgumentError, fmt.Errorf("session_id is required")
	}
	ok, err := s.CheckCanvasAccess(ctx, agentID)
	if err != nil {
		if errors.Is(err, dao.ErrUserCanvasNotFound) {
			return nil, common.CodeOperatingError, errors.New("agent not found or no permission")
		}
		return nil, common.CodeServerError, fmt.Errorf("failed to check agent permission: %w", err)
	}
	if !ok {
		return nil, common.CodeOperatingError, errors.New("agent not found or no permission")
	}

	data, err := s.api4ConversationDAO.GetBySessionID(ctx, dao.DB, sessionID, agentID, sessionHistoryOptions(options...))
	if err != nil {
		return nil, common.CodeServerError, fmt.Errorf("failed to fetch session: %w", err)
	}
	if data == nil {
		return nil, common.CodeNotFound, fmt.Errorf("agent session not found")
	}
	if data.UserID != permission.UserIDFromContext(ctx) {
		if err := permission.NewDatabaseChecker(dao.DB).CheckResourcePermission(ctx, permission.ResourceRef{
			Kind: permission.ResourceKindCanvas,
			ID:   agentID,
		}, permission.ResourcePermissionWrite); err != nil {
			if errors.Is(err, permission.ErrResourceNotFound) || errors.Is(err, permission.ErrPermissionDenied) || errors.Is(err, permission.ErrMembershipNotFound) {
				return nil, common.CodeOperatingError, errors.New("agent not found or no permission")
			}
			return nil, common.CodeServerError, fmt.Errorf("failed to check access to another user's agent session: %w", err)
		}
	}
	if err := s.loadAgentSessionVersions(ctx, agentID, []*entity.API4Conversation{data}, includeDSL); err != nil {
		return nil, common.CodeServerError, err
	}
	data.Message, err = json.Marshal(parseAgentSessionMessages(data.Message))
	if err != nil {
		return nil, common.CodeServerError, fmt.Errorf("format session messages: %w", err)
	}
	return data, common.CodeSuccess, nil
}

// DeleteAgentSessionItem removes one conversation if it belongs to agentID.
func (s *AgentService) DeleteAgentSessionItem(ctx context.Context, agentID, sessionID string) (bool, common.ErrorCode, error) {
	if sessionID == "" {
		return false, common.CodeArgumentError, errors.New("session_id is required")
	}
	userID, canDeleteAll, err := checkAgentSessionDeleteAccess(ctx, agentID)
	if err != nil {
		if errors.Is(err, permission.ErrResourceNotFound) || errors.Is(err, permission.ErrPermissionDenied) {
			return false, common.CodeOperatingError, errors.New("agent not found or no permission to delete sessions")
		}
		return false, common.CodeServerError, fmt.Errorf("failed to check agent session deletion permission: %w", err)
	}

	conv, cerr := s.api4ConversationDAO.GetMetadataBySessionID(ctx, dao.DB, sessionID, agentID)
	if cerr != nil {
		return false, common.CodeServerError, cerr
	}
	if conv == nil {
		return false, common.CodeSuccess, nil
	}
	if !canDeleteAll && conv.UserID != userID {
		return false, common.CodeOperatingError, errors.New("you can only delete your own sessions")
	}
	if conv.IsEmbedWeb() {
		return false, common.CodeForbidden, errEmbedWebSessionReadOnly
	}
	row, err := s.api4ConversationDAO.DeleteBySessionIDAndAgentID(ctx, dao.DB, sessionID, agentID)
	if err != nil {
		return false, common.CodeServerError, err
	}
	if row == 0 {
		return false, common.CodeSuccess, nil
	}
	return true, common.CodeSuccess, nil
}

// DeleteAgentSessions removes selected conversations the caller may delete.
// When ids is empty and deleteAll is true, it removes all visible sessions.
func (s *AgentService) DeleteAgentSessions(ctx context.Context, agentID string, ids []string, deleteAll bool) (*DeleteAgentSessionsResult, common.ErrorCode, error) {
	if agentID == "" {
		return nil, common.CodeArgumentError, errors.New("agent_id is required")
	}
	userID, canDeleteAll, err := checkAgentSessionDeleteAccess(ctx, agentID)
	if err != nil {
		if errors.Is(err, permission.ErrResourceNotFound) || errors.Is(err, permission.ErrPermissionDenied) {
			return nil, common.CodeDataError, fmt.Errorf("you don't have permission to delete sessions for agent %s", agentID)
		}
		return nil, common.CodeServerError, fmt.Errorf("check agent session deletion permission: %w", err)
	}

	deletingAll := len(ids) == 0 && deleteAll
	if len(ids) == 0 {
		if !deleteAll {
			return &DeleteAgentSessionsResult{}, common.CodeSuccess, nil
		}

		var listedIDs []string
		if canDeleteAll {
			listedIDs, err = s.api4ConversationDAO.ListIDsByAgentID(ctx, dao.DB, agentID)
		} else {
			listedIDs, err = s.api4ConversationDAO.ListIDsByAgentIDAndUserID(ctx, dao.DB, agentID, userID)
		}
		if err != nil {
			return nil, common.CodeServerError, err
		}
		ids = listedIDs
		if len(ids) == 0 {
			return &DeleteAgentSessionsResult{}, common.CodeSuccess, nil
		}
	}

	sessionIDs, duplicateMessages := checkDuplicateSessionIDs(ids)
	errorsList := make([]string, 0)
	successCount := 0

	for _, sessionID := range sessionIDs {
		sessionID = strings.TrimSpace(sessionID)
		if sessionID == "" {
			errorsList = append(errorsList, "Session ID is empty")
			continue
		}

		conv, err := s.api4ConversationDAO.GetMetadataBySessionID(ctx, dao.DB, sessionID, agentID)
		if err != nil {
			return nil, common.CodeServerError, err
		}
		if conv == nil {
			errorsList = append(errorsList, fmt.Sprintf("The agent doesn't own the session %s", sessionID))
			continue
		}
		if !canDeleteAll && conv.UserID != userID {
			errorsList = append(errorsList, fmt.Sprintf("You can only delete your own session %s", sessionID))
			continue
		}
		if conv.IsEmbedWeb() {
			if !deletingAll {
				errorsList = append(errorsList, fmt.Sprintf("%s: %s", errEmbedWebSessionReadOnly, sessionID))
			}
			continue
		}

		if _, err = s.api4ConversationDAO.DeleteBySessionIDAndAgentID(ctx, dao.DB, sessionID, agentID); err != nil {
			return nil, common.CodeServerError, err
		}
		successCount++
	}

	if len(errorsList) > 0 {
		if successCount > 0 {
			return &DeleteAgentSessionsResult{
				Message: fmt.Sprintf("Partially deleted %d sessions with %d errors", successCount, len(errorsList)),
				Data: &DeleteAgentSessionsResponse{
					SuccessCount: successCount,
					Errors:       errorsList,
				},
			}, common.CodeSuccess, nil
		}
		return nil, common.CodeDataError, errors.New(strings.Join(errorsList, "; "))
	}

	if len(duplicateMessages) > 0 {
		return &DeleteAgentSessionsResult{
			Message: fmt.Sprintf("Partially deleted %d sessions with %d errors", successCount, len(duplicateMessages)),
			Data: &DeleteAgentSessionsResponse{
				SuccessCount: successCount,
				Errors:       duplicateMessages,
			},
		}, common.CodeSuccess, nil
	}

	return &DeleteAgentSessionsResult{}, common.CodeSuccess, nil
}

// ListAgentTags list agent tags
func (s *AgentService) ListAgentTags(ctx context.Context, canvasCategory string) ([]AgentTagCount, common.ErrorCode, error) {
	canvasScope, err := permission.NewDatabaseChecker(dao.DB).QueryScope(ctx, permission.ScopeQuery{
		Kind:      permission.ResourceKindCanvas,
		Operation: permission.OperationRead,
	})
	if err != nil {
		return nil, common.CodeServerError, err
	}
	query := canvasScope.Apply(dao.DB.Model(&entity.UserCanvas{}))
	counts, err := s.canvasDAO.ListTagsByQuery(ctx, query, canvasCategory)
	if err != nil {
		return nil, common.CodeServerError, err
	}

	tags := make([]AgentTagCount, 0, len(counts))
	for tag, count := range counts {
		tags = append(tags, AgentTagCount{Tag: tag, Count: count})
	}
	sort.Slice(tags, func(i, j int) bool {
		if tags[i].Count == tags[j].Count {
			return tags[i].Tag < tags[j].Tag
		}
		return tags[i].Count > tags[j].Count
	})
	return tags, common.CodeSuccess, nil
}

// normalizeAgentTags returns an error for unsupported tag payload types.
// The branch behavior intentionally mirrors the Python implementation:
//   - string: treat the value as a CSV — split on "," and use each piece
//     as a separate tag ("alpha,beta" → ["alpha", "beta"]).
//   - []string / []interface{}: the caller already chose the boundary;
//     embedded commas are therefore replaced with spaces rather than
//     re-split (["alpha,beta"] → ["alpha beta"]).
//
// This asymmetry is required to keep tag handling byte-identical with
// agent_api.update_agent in the Python service.
func normalizeAgentTags(rawTags interface{}) (string, error) {
	cleaned := make([]string, 0)
	switch tags := rawTags.(type) {
	case nil:
	case string:
		for _, tag := range strings.Split(tags, ",") {
			tag = strings.TrimSpace(tag)
			if tag != "" {
				cleaned = append(cleaned, tag)
			}
		}
	case []string:
		for _, tag := range tags {
			tag = strings.TrimSpace(strings.ReplaceAll(tag, ",", " "))
			if tag != "" {
				cleaned = append(cleaned, tag)
			}
		}
	case []interface{}:
		for _, value := range tags {
			if value == nil {
				continue
			}
			tag := strings.TrimSpace(strings.ReplaceAll(fmt.Sprint(value), ",", " "))
			if tag != "" {
				cleaned = append(cleaned, tag)
			}
		}
	default:
		return "", fmt.Errorf("tags must be a string or array")
	}

	seen := make(map[string]struct{}, len(cleaned))
	normalized := make([]string, 0, len(cleaned))
	used := 0
	for _, tag := range cleaned {
		tag = common.TruncateRunes(tag, agentTagMaxLen)
		key := strings.ToLower(tag)
		if _, ok := seen[key]; ok {
			continue
		}

		extra := len([]rune(tag))
		if len(normalized) > 0 {
			extra++
		}
		if used+extra > agentTagsFieldMax {
			break
		}

		seen[key] = struct{}{}
		normalized = append(normalized, tag)
		used += extra
	}
	return strings.Join(normalized, ","), nil
}

// UpdateAgentTags normalises tags and persists them on a single canvas.
func (s *AgentService) UpdateAgentTags(ctx context.Context, canvasID string, tags interface{}) (bool, common.ErrorCode, error) {
	if err := permission.NewDatabaseChecker(dao.DB).CheckResource(ctx, permission.ResourceRef{Kind: permission.ResourceKindCanvas, ID: canvasID}, permission.OperationUpdate); err != nil {
		if errors.Is(err, permission.ErrResourceNotFound) || errors.Is(err, permission.ErrPermissionDenied) {
			return false, common.CodeOperatingError, errors.New("agent not found or no permission")
		}
		return false, common.CodeServerError, fmt.Errorf("failed to check agent permission: %w", err)
	}
	normalized, nErr := normalizeAgentTags(tags)
	if nErr != nil {
		return false, common.CodeBadRequest, nErr
	}
	rows, err := s.canvasDAO.UpdateTags(ctx, dao.DB, canvasID, normalized)
	if err != nil {
		return false, common.CodeServerError, fmt.Errorf("failed to update agent tags: %w", err)
	}
	if rows == 0 {
		if _, getErr := s.canvasDAO.GetByCanvasID(ctx, dao.DB, canvasID); getErr != nil {
			return false, common.CodeOperatingError, errors.New("agent not found or no permission")
		}
		return true, common.CodeSuccess, nil
	}
	return true, common.CodeSuccess, nil
}

func (s *AgentService) getAgentSessionVersion(ctx context.Context, agentID, versionID string) (*entity.UserCanvasVersion, error) {
	version, err := s.versionDAO.GetByID(ctx, dao.DB, versionID)
	if err != nil {
		return nil, err
	}
	if version.UserCanvasID != agentID {
		return nil, dao.ErrUserCanvasVersionNotFound
	}
	return version, nil
}

func (s *AgentService) loadAgentSessionVersions(ctx context.Context, agentID string, sessions []*entity.API4Conversation, includeDSL bool) error {
	versionsByID := make(map[string]entity.UserCanvasVersion)
	var ids []string
	var draftSessions []*entity.API4Conversation
	for _, session := range sessions {
		if session.AgentVersionID == nil {
			if includeDSL {
				draftSessions = append(draftSessions, session)
			}
			continue
		}
		id := *session.AgentVersionID
		if _, exists := versionsByID[id]; !exists {
			ids = append(ids, id)
			versionsByID[id] = entity.UserCanvasVersion{}
		}
	}
	if len(draftSessions) > 0 {
		canvas, err := s.canvasDAO.GetByID(ctx, dao.DB, agentID)
		if err != nil {
			return fmt.Errorf("load agent session draft: %w", err)
		}
		for _, session := range draftSessions {
			session.DSL = canvas.DSL
		}
	}
	if len(ids) == 0 {
		return nil
	}
	versions, err := s.versionDAO.ListSessionVersions(ctx, dao.DB, agentID, ids, includeDSL)
	if err != nil {
		return fmt.Errorf("load agent session versions: %w", err)
	}
	if len(versions) != len(ids) {
		return dao.ErrUserCanvasVersionNotFound
	}
	for _, version := range versions {
		versionsByID[version.ID] = version
	}
	for _, session := range sessions {
		if session.AgentVersionID != nil {
			version := versionsByID[*session.AgentVersionID]
			session.DSL = version.DSL
			session.VersionTitle = version.Title
		}
	}
	return nil
}

// CreateAgentSessionRequest is the wire shape for POST
// /api/v1/agents/:agent_id/sessions.
type CreateAgentSessionRequest struct {
	AgentID        string
	Name           string
	Source         string
	DSL            json.RawMessage
	Messages       json.RawMessage
	AgentVersionID *string
}

// CreateAgentSession uses the current draft unless the caller pins a saved version.
func (s *AgentService) CreateAgentSession(ctx context.Context, req *CreateAgentSessionRequest) (*entity.API4Conversation, common.ErrorCode, error) {
	if req == nil {
		return nil, common.CodeArgumentError, errors.New("create agent session: nil request")
	}
	if req.AgentID == "" {
		return nil, common.CodeArgumentError, errors.New("create agent session: agent_id is required")
	}
	userID := permission.UserIDFromContext(ctx)
	if userID == "" {
		return nil, common.CodeUnauthorized, permission.ErrUnauthenticated
	}

	if err := permission.NewDatabaseChecker(dao.DB).CheckResource(ctx, permission.ResourceRef{Kind: permission.ResourceKindCanvas, ID: req.AgentID}, permission.OperationRun); err != nil {
		if errors.Is(err, permission.ErrResourceNotFound) || errors.Is(err, permission.ErrPermissionDenied) {
			return nil, common.CodeOperatingError, errors.New("agent not found or no permission")
		}
		return nil, common.CodeServerError, fmt.Errorf("check canvas access: %w", err)
	}
	canvas, err := s.canvasDAO.GetByID(ctx, dao.DB, req.AgentID)
	if err != nil {
		if errors.Is(err, dao.ErrUserCanvasNotFound) {
			return nil, common.CodeOperatingError, errors.New("agent not found or no permission")
		}
		return nil, common.CodeServerError, fmt.Errorf("load canvas dsl: %w", err)
	}
	messages := req.Messages
	if len(messages) == 0 {
		messages = json.RawMessage(`[]`)
	}

	dsl := canvas.DSL
	if len(req.DSL) > 0 {
		var supplied entity.JSONMap
		if err := json.Unmarshal(req.DSL, &supplied); err != nil || len(supplied) > 0 {
			return nil, common.CodeArgumentError, errors.New("use agent_version_id to select a saved workflow")
		}
	}
	var version *entity.UserCanvasVersion
	if req.AgentVersionID != nil {
		version, err = s.getAgentSessionVersion(ctx, req.AgentID, *req.AgentVersionID)
		if errors.Is(err, dao.ErrUserCanvasVersionNotFound) {
			return nil, common.CodeNotFound, err
		}
		if err != nil {
			return nil, common.CodeServerError, fmt.Errorf("load agent session version: %w", err)
		}
		dsl = version.DSL
	}
	if err := validateAgentChatModels(ctx, canvas.EffectiveTenantID(), dsl); err != nil {
		if errors.Is(err, ErrAgentStorageError) {
			return nil, common.CodeServerError, err
		}
		return nil, common.CodeDataError, err
	}
	if err := component.ValidateDynamicEntries(dsl); err != nil {
		return nil, common.CodeDataError, err
	}

	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = "session"
	}
	if err := common.ValidateNameRunes(name, common.NameLimit255); err != nil {
		return nil, common.CodeDataError, err
	}
	var namePtr = &name
	source := strings.TrimSpace(req.Source)
	if source == "" || source == string(entity.AgentSessionSourceChatChannel) || source == string(entity.AgentSessionSourceEmbedWeb) {
		source = string(entity.AgentSessionSourceAgent)
	}

	id := common.GenerateUUID()

	// CreateTime / UpdateTime / CreateDate / UpdateDate are filled in
	// by entity.BaseModel.BeforeCreate when the DAO Create() call runs,
	// so we do not set them explicitly here.
	row := &entity.API4Conversation{
		ID:             id,
		Name:           namePtr,
		DialogID:       req.AgentID,
		UserID:         userID,
		ExpUserID:      &userID,
		Message:        messages,
		Source:         &source,
		DSL:            dsl,
		AgentVersionID: req.AgentVersionID,
	}
	if version != nil {
		row.VersionTitle = version.Title
	}
	if err := s.api4ConversationDAO.Create(ctx, dao.DB, row); err != nil {
		if errors.Is(err, dao.ErrUserCanvasVersionNotFound) {
			return nil, common.CodeNotFound, err
		}
		return nil, common.CodeServerError, fmt.Errorf("create agent session: %w", err)
	}
	return row, common.CodeSuccess, nil
}

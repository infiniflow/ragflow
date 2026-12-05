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

package service

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"math"

	"ragflow/internal/common"
	"ragflow/internal/engine"
	"ragflow/internal/permission"
	"ragflow/internal/storage"
	"regexp"
	"strings"
	"time"

	"go.uber.org/zap"
	"gorm.io/gorm"

	"ragflow/internal/dao"
	"ragflow/internal/entity"
	modelModule "ragflow/internal/entity/models"
	permissionresponse "ragflow/internal/permission/response"
	"ragflow/internal/utility"
)

// Interfaces for testability — satisfied by the concrete DAO/pipeline types.

type chatSessionStore interface {
	GetByID(ctx context.Context, db *gorm.DB, id string, options ...dao.ConversationHistoryOptions) (*entity.ChatSession, error)
	GetBySessionIDAndChatID(ctx context.Context, db *gorm.DB, sessionID, chatID string, options ...dao.ConversationHistoryOptions) (*entity.ChatSession, error)
	Create(ctx context.Context, db *gorm.DB, conv *entity.ChatSession) error
	UpdateByID(ctx context.Context, db *gorm.DB, id string, updates map[string]interface{}) error
	DeleteByID(ctx context.Context, db *gorm.DB, id string) error
	ListByResourceIDs(ctx context.Context, db *gorm.DB, chatID string, sessionIDs []string, sessionID, name, sessionUserID string, terms []dao.OrderTerm, page, pageSize int, options ...dao.ConversationHistoryOptions) ([]*entity.ChatSession, int64, error)
	GetDialogByID(ctx context.Context, db *gorm.DB, chatID string) (*entity.Chat, error)
}

type chatSessionPermissionChecker interface {
	resourceScopeChecker
	FilterResources(context.Context, []permission.ResourceRef, permission.Operation) ([]permission.ResourceRef, error)
}

type chatPipelineRunner interface {
	AsyncChat(ctx context.Context, chat *entity.Chat, messages []map[string]interface{}, stream bool, kwargs map[string]interface{}) (<-chan AsyncChatResult, error)
}

type chatModelInfoResolver interface {
	ResolveInfo(ctx context.Context, modelType entity.ModelType, modelRef string) (*modelModule.ModelInfo, error)
	ResolveDefaultInfo(ctx context.Context, modelType entity.ModelType) (*modelModule.ModelInfo, error)
	ResolveModelType(ctx context.Context, modelRef string) ([]entity.ModelType, error)
}

// chunkFeedbackApplier is the dispatch seam for chunk-level feedback
// persistence. Mirrors the Python ChunkFeedbackService.apply_feedback
// (api/db/services/chunk_feedback_service.py) call site at
// api/apps/restful_apis/chat_api.py — that handler records the thumb
// vote against every chunk that produced the assistant message, in
// addition to the session-level thumbup field. Production uses
// *ChatSessionService itself via applyChunkFeedback; tests can swap
// in a fake by setting ChatSessionService.chunkFeedbackApplier.
type chunkFeedbackApplier interface {
	applyChunkFeedback(ctx context.Context, tenantID string, reference map[string]interface{}, isPositive bool) (map[string]interface{}, error)
}

type chunkPagerankAdjuster interface {
	AdjustChunkPagerank(ctx context.Context, indexName, chunkID, kbID string, delta, minWeight, maxWeight float64) error
}

// ChatSessionService chat session (conversation) service.
// The RAG pipeline is delegated to ChatPipelineService.
type ChatSessionService struct {
	chatSessionDAO       chatSessionStore
	permissionChecker    chatSessionPermissionChecker
	pipeline             chatPipelineRunner
	modelFactory         chatModelInfoResolver
	chunkFeedbackApplier chunkFeedbackApplier
	docEngine            engine.DocEngine
}

// NewChatSessionService create chat session service
func NewChatSessionService() *ChatSessionService {
	return &ChatSessionService{
		chatSessionDAO:    dao.NewChatSessionDAO(),
		permissionChecker: permission.NewDatabaseChecker(dao.DB),
		pipeline:          NewChatPipelineService(),
		modelFactory:      NewModelFactory(),
		docEngine:         engine.Get(),
	}
}

// ListChatSessionsRequest list chat sessions request.
type ListChatSessionsRequest struct {
	DialogID string `json:"dialog_id" binding:"required"`
}

// ListChatSessionsResponse list chat sessions response
type ListChatSessionsResponse struct {
	Sessions []*ChatSessionPayload
	Total    int64
}

type ChatSessionPayload struct {
	ID         string                   `json:"id"`
	ChatID     string                   `json:"chat_id"`
	Name       *string                  `json:"name,omitempty"`
	Messages   []map[string]interface{} `json:"messages"`
	UserID     *string                  `json:"user_id,omitempty"`
	Source     entity.ChatSessionSource `json:"source"`
	Avatar     *string                  `json:"avatar,omitempty"`
	CreateDate *time.Time               `json:"create_date,omitempty"`
	UpdateDate *time.Time               `json:"update_date,omitempty"`
	CreateTime *int64                   `json:"create_time,omitempty"`
	UpdateTime *int64                   `json:"update_time,omitempty"`
}

// ListChatSessions lists chat sessions for a dialog
func (s *ChatSessionService) ListChatSessions(ctx context.Context, chatID, sessionID, name, sessionUserID string, terms []dao.OrderTerm, page, pageSize int, options ...dao.ConversationHistoryOptions) (*ListChatSessionsResponse, error) {
	if err := s.permissionChecker.CheckResource(ctx, permission.ResourceRef{Kind: permission.ResourceKindChat, ID: chatID}, permission.OperationRead); err != nil {
		_, normalizedErr := permissionresponse.NormalizeHidden(err)
		return nil, normalizedErr
	}
	sessionUserID, err := chatSessionListOwner(ctx, chatID, sessionUserID, s.permissionChecker)
	if err != nil {
		_, normalizedErr := permissionresponse.NormalizeHidden(err)
		return nil, normalizedErr
	}

	// List chat sessions
	sessions, total, err := s.chatSessionDAO.ListByResourceIDs(ctx, dao.DB, chatID, nil, sessionID, name, sessionUserID, terms, page, pageSize, sessionHistoryOptions(options...))
	if err != nil {
		return nil, err
	}
	if len(sessions) == 0 {
		return &ListChatSessionsResponse{Sessions: []*ChatSessionPayload{}, Total: total}, nil
	}

	checker := s.permissionChecker
	if checker == nil {
		checker = permission.NewDatabaseChecker(dao.DB)
	}
	refs := make([]permission.ResourceRef, 0, len(sessions))
	for _, session := range sessions {
		refs = append(refs, permission.ResourceRef{Kind: permission.ResourceKindChatSession, ID: session.ID})
	}
	accessible, err := checker.FilterResources(ctx, refs, permission.OperationRead)
	if err != nil {
		_, normalizedErr := permissionresponse.NormalizeHidden(err)
		return nil, normalizedErr
	}
	allowedIDs := make(map[string]bool, len(accessible))
	for _, ref := range accessible {
		allowedIDs[ref.ID] = true
	}
	filtered := make([]*ChatSessionPayload, 0, len(accessible))
	for _, session := range sessions {
		if allowedIDs[session.ID] {
			filtered = append(filtered, s.buildSessionPayload(session, nil, false, options...))
		}
	}

	return &ListChatSessionsResponse{Sessions: filtered, Total: total}, nil
}

// GetSession returns one chat session after ownership validation.
func (s *ChatSessionService) GetSession(ctx context.Context, chatID, sessionID string, options ...dao.ConversationHistoryOptions) (*ChatSessionPayload, common.ErrorCode, error) {
	if err := s.permissionChecker.CheckResource(ctx, permission.ResourceRef{Kind: permission.ResourceKindChat, ID: chatID}, permission.OperationRead); err != nil {
		code, normalizedErr := permissionresponse.NormalizeHidden(err)
		return nil, code, normalizedErr
	}

	session, err := s.chatSessionDAO.GetByID(ctx, dao.DB, sessionID, sessionHistoryOptions(options...))
	if err != nil {
		if isChatSessionNotFound(err) {
			return nil, common.CodeDataError, errors.New("session not found")
		}
		return nil, common.CodeServerError, err
	}
	if session.DialogID != chatID {
		return nil, common.CodeDataError, errors.New("session does not belong to this chat")
	}
	ownerOperation := permission.OperationUpdate
	if session.Source == entity.ChatSessionSourceEmbedWeb {
		ownerOperation = permission.OperationRead
	}
	if err = authorizeChatSessionOwner(ctx, chatID, session, ownerOperation, s.permissionChecker); err != nil {
		code, normalizedErr := permissionresponse.NormalizeHidden(err)
		return nil, code, normalizedErr
	}
	if err = s.permissionChecker.CheckResource(ctx, permission.ResourceRef{Kind: permission.ResourceKindChatSession, ID: sessionID}, permission.OperationRead); err != nil {
		code, normalizedErr := permissionresponse.NormalizeHidden(err)
		return nil, code, normalizedErr
	}

	dialog, err := s.chatSessionDAO.GetDialogByID(ctx, dao.DB, chatID)
	if err != nil && !isChatSessionNotFound(err) {
		return nil, common.CodeServerError, err
	}

	return s.buildSessionPayload(session, dialog, true, options...), common.CodeSuccess, nil
}

// CreateSession create a session in a dialog
func (s *ChatSessionService) CreateSession(ctx context.Context, chatID string, req map[string]interface{}) (*ChatSessionPayload, common.ErrorCode, error) {
	userID := strings.TrimSpace(permission.UserIDFromContext(ctx))
	if userID == "" {
		return nil, common.CodeUnauthorized, permission.ErrUnauthenticated
	}
	if err := s.permissionChecker.CheckResource(ctx, permission.ResourceRef{Kind: permission.ResourceKindChat, ID: chatID}, permission.OperationUse); err != nil {
		code, normalizedErr := permissionresponse.NormalizeHidden(err)
		return nil, code, normalizedErr
	}

	dialog, err := s.chatSessionDAO.GetDialogByID(ctx, dao.DB, chatID)
	if err != nil {
		if isChatSessionNotFound(err) {
			return nil, common.CodeDataError, errors.New("chat not found")
		}
		return nil, common.CodeServerError, err
	}

	name := "New session"
	if rawName, exists := req["name"]; exists {
		nameStr, ok := rawName.(string)
		if !ok || strings.TrimSpace(nameStr) == "" {
			return nil, common.CodeDataError, errors.New("`name` can not be empty")
		}
		name = strings.TrimSpace(nameStr)
	}
	name = utility.TruncateRunes(name, 255)

	prologue := ""
	if dialog.PromptConfig != nil {
		if value, ok := dialog.PromptConfig["prologue"].(string); ok {
			prologue = value
		}
	}
	messagesJSON, _ := json.Marshal([]map[string]interface{}{
		{
			"role":       "assistant",
			"content":    prologue,
			"created_at": float64(time.Now().Unix()),
		},
	})

	conv := &entity.ChatSession{
		ID:       common.GenerateUUID(),
		DialogID: chatID,
		Name:     &name,
		Message:  messagesJSON,
		UserID:   &userID,
		Source:   entity.ChatSessionSourceNormal,
	}

	if err = s.chatSessionDAO.Create(ctx, dao.DB, conv); err != nil {
		return nil, common.CodeDataError, fmt.Errorf("fail to create a session: %w", err)
	}

	session, err := s.chatSessionDAO.GetByID(ctx, dao.DB, conv.ID, sessionHistoryOptions())
	if err != nil {
		return nil, common.CodeDataError, fmt.Errorf("fail to create a session: %w", err)
	}
	return s.buildSessionPayload(session, nil, false), common.CodeSuccess, nil
}

// DeleteSessions delete a session in a dialog
func (s *ChatSessionService) DeleteSessions(ctx context.Context, chatID string, req map[string]interface{}) (interface{}, string, common.ErrorCode, error) {
	if err := s.permissionChecker.CheckResource(ctx, permission.ResourceRef{Kind: permission.ResourceKindChat, ID: chatID}, permission.OperationRead); err != nil {
		code, normalizedErr := permissionresponse.NormalizeHidden(err)
		return nil, "", code, normalizedErr
	}
	if len(req) == 0 {
		return map[string]interface{}{}, "success", common.CodeSuccess, nil
	}

	sessionIDs, hasIDs := stringSliceFromValue(req["ids"])
	if !hasIDs || len(sessionIDs) == 0 {
		deleteAll, _ := req["delete_all"].(bool)
		if deleteAll {
			ownerFilter, err := chatSessionOwnerFilter(ctx, chatID, permission.OperationDelete, "", s.permissionChecker)
			if err != nil {
				code, normalizedErr := permissionresponse.NormalizeHidden(err)
				return nil, "", code, normalizedErr
			}
			sessions, _, err := s.chatSessionDAO.ListByResourceIDs(ctx, dao.DB, chatID, nil, "", "", ownerFilter, []dao.OrderTerm{{Column: "create_time", Desc: true}}, 0, -1, dao.ConversationHistoryOptions{NoHistory: true})
			if err != nil {
				return nil, "", common.CodeServerError, err
			}
			sessionIDs = sessionIDs[:0]
			for _, session := range sessions {
				if session.Source != entity.ChatSessionSourceEmbedWeb {
					sessionIDs = append(sessionIDs, session.ID)
				}
			}
			if len(sessionIDs) == 0 {
				return map[string]interface{}{}, "success", common.CodeSuccess, nil
			}
		} else {
			return map[string]interface{}{}, "success", common.CodeSuccess, nil
		}
	}

	uniqueIDs, duplicateMessages := checkDuplicateChatSessionIDs(sessionIDs)

	errorsList := make([]string, 0)
	successCount := 0

	for _, sid := range uniqueIDs {
		session, err := s.chatSessionDAO.GetBySessionIDAndChatID(ctx, dao.DB, sid, chatID)
		if err != nil {
			errorsList = append(errorsList, fmt.Sprintf("The chat doesn't own the session %s", sid))
			continue
		}

		if werr := authorizeChatSessionOwner(ctx, chatID, session, permission.OperationDelete, s.permissionChecker); werr != nil {
			_, normalizedErr := permissionresponse.NormalizeHidden(werr)
			errorsList = append(errorsList, fmt.Sprintf("%s: %s", normalizedErr, sid))
			continue
		}
		if session.Source == entity.ChatSessionSourceEmbedWeb {
			errorsList = append(errorsList, fmt.Sprintf("%s: %s", errEmbedWebSessionReadOnly, sid))
			continue
		}

		s.removeSessionUploadFiles(ctx, session)

		if err = s.chatSessionDAO.DeleteByID(ctx, dao.DB, sid); err != nil {
			return nil, "", common.CodeServerError, err
		}

		// Drop the mode 8 thread mapping and revoke its handle (see the plan, §5.2). The
		// in-flight turn (if any) is guarded at its mapping write, which checks the handle
		// is still alive.
		cleanupCodexThread(ctx, sid)

		successCount++
	}

	allErrors := append(errorsList, duplicateMessages...)

	if len(allErrors) > 0 {
		if successCount > 0 {
			return map[string]interface{}{
				"success_count": successCount,
				"errors":        allErrors,
			}, fmt.Sprintf("Partially deleted %d sessions with %d errors", successCount, len(allErrors)), common.CodeSuccess, nil
		}

		return nil, "", common.CodeDataError, errors.New(strings.Join(allErrors, "; "))
	}

	return nil, "success", common.CodeSuccess, nil
}

func stringSliceFromValue(value interface{}) ([]string, bool) {
	var raw []interface{}
	switch typed := value.(type) {
	case []interface{}:
		raw = typed
	case []string:
		raw = make([]interface{}, 0, len(typed))
		for _, item := range typed {
			raw = append(raw, item)
		}
	default:
		return nil, false
	}

	ids := make([]string, 0, len(raw))
	for _, item := range raw {
		id, ok := item.(string)
		if !ok {
			continue
		}
		if strings.TrimSpace(id) == "" {
			continue
		}
		ids = append(ids, id)
	}
	return ids, true
}

func (s *ChatSessionService) removeSessionUploadFiles(ctx context.Context, session *entity.ChatSession) {
	messages := parseMessages(session.Message)
	bucket := fmt.Sprintf("%s-downloads", strings.TrimSpace(permission.UserIDFromContext(ctx)))
	storageImpl := storage.GetStorageFactory().GetStorage()
	if storageImpl == nil {
		common.Warn("storage is not initialized; skip chat upload cleanup", zap.String("bucket", bucket))
		return
	}

	for _, msg := range messages {
		files, ok := msg["files"].([]interface{})
		if !ok {
			continue
		}

		for _, item := range files {
			file, ok := item.(map[string]interface{})
			if !ok {
				continue
			}

			fileID, ok := file["id"].(string)
			if !ok || fileID == "" {
				continue
			}

			if err := storageImpl.Remove(ctx, bucket, fileID); err != nil {
				common.Warn("Failed to delete chat upload blob",
					zap.String("bucket", bucket),
					zap.String("file_id", fileID),
					zap.Error(err),
				)
			}
		}
	}
}

func checkDuplicateChatSessionIDs(ids []string) ([]string, []string) {
	idCount := make(map[string]int, len(ids))
	uniqueIDs := make([]string, 0, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		idCount[id]++
		if idCount[id] == 1 {
			uniqueIDs = append(uniqueIDs, id)
		}
	}

	duplicateMessages := make([]string, 0)
	for id, count := range idCount {
		if count > 1 {
			duplicateMessages = append(duplicateMessages, fmt.Sprintf("Duplicate session ids: %s", id))
		}
	}
	return uniqueIDs, duplicateMessages
}

// UpdateSession updates one chat session after Python-style field validation.
func (s *ChatSessionService) UpdateSession(ctx context.Context, chatID, sessionID string, req map[string]interface{}) (*ChatSessionPayload, common.ErrorCode, error) {
	if err := s.permissionChecker.CheckResource(ctx, permission.ResourceRef{Kind: permission.ResourceKindChat, ID: chatID}, permission.OperationRead); err != nil {
		code, normalizedErr := permissionresponse.NormalizeHidden(err)
		return nil, code, normalizedErr
	}

	session, err := s.chatSessionDAO.GetBySessionIDAndChatID(ctx, dao.DB, sessionID, chatID)
	if err != nil {
		if isChatSessionNotFound(err) {
			return nil, common.CodeDataError, errors.New("Session not found!")
		}
		return nil, common.CodeServerError, err
	}

	if err = s.permissionChecker.CheckResource(ctx, permission.ResourceRef{Kind: permission.ResourceKindChatSession, ID: sessionID}, permission.OperationUpdate); err != nil {
		code, normalizedErr := permissionresponse.NormalizeHidden(err)
		return nil, code, normalizedErr
	}
	if session.Source == entity.ChatSessionSourceEmbedWeb {
		return nil, common.CodeForbidden, errEmbedWebSessionReadOnly
	}

	if _, ok := req["message"]; ok {
		return nil, common.CodeDataError, errors.New("`messages` cannot be changed")
	}
	if _, ok := req["messages"]; ok {
		return nil, common.CodeDataError, errors.New("`messages` cannot be changed")
	}
	if _, ok := req["reference"]; ok {
		return nil, common.CodeDataError, errors.New("`reference` cannot be changed")
	}

	if name, exists := req["name"]; exists && name != nil {
		nameStr, ok := name.(string)
		if !ok || strings.TrimSpace(nameStr) == "" {
			return nil, common.CodeDataError, errors.New("`name` can not be empty")
		}
		req["name"] = utility.TruncateRunes(strings.TrimSpace(nameStr), 255)
	}

	updateFields := make(map[string]interface{})
	for k, v := range req {
		switch k {
		case "id", "dialog_id", "chat_id", "user_id", "source", "Source":
			continue
		default:
			updateFields[k] = v
		}
	}

	// An empty payload is a no-op: skip the write and return the current state.
	if len(updateFields) > 0 {
		if err = s.chatSessionDAO.UpdateByID(ctx, dao.DB, sessionID, updateFields); err != nil {
			if isChatSessionNotFound(err) {
				return nil, common.CodeDataError, errors.New("Session not found!")
			}
			return nil, common.CodeServerError, err
		}
	}

	session, err = s.chatSessionDAO.GetByID(ctx, dao.DB, sessionID, sessionHistoryOptions())
	if err != nil {
		if isChatSessionNotFound(err) {
			return nil, common.CodeDataError, errors.New("fail to update a session")
		}
		return nil, common.CodeServerError, err
	}

	return s.buildSessionPayload(session, nil, false), common.CodeSuccess, nil
}

func (s *ChatSessionService) DeleteSessionMessage(ctx context.Context, chatID, sessionID, msgID string) (*ChatSessionPayload, common.ErrorCode, error) {
	if err := s.permissionChecker.CheckResource(ctx, permission.ResourceRef{Kind: permission.ResourceKindChat, ID: chatID}, permission.OperationRead); err != nil {
		code, normalizedErr := permissionresponse.NormalizeHidden(err)
		return nil, code, normalizedErr
	}
	session, err := s.chatSessionDAO.GetByID(ctx, dao.DB, sessionID, sessionHistoryOptions())
	if err != nil || session.DialogID != chatID {
		if err != nil && !isChatSessionNotFound(err) {
			return nil, common.CodeServerError, err
		}
		return nil, common.CodeDataError, errors.New("session not found")
	}

	if werr := authorizeChatSessionOwner(ctx, chatID, session, permission.OperationDelete, s.permissionChecker); werr != nil {
		code, normalizedErr := permissionresponse.NormalizeHidden(werr)
		return nil, code, normalizedErr
	}
	if session.Source == entity.ChatSessionSourceEmbedWeb {
		return nil, common.CodeForbidden, errEmbedWebSessionReadOnly
	}

	messages := parseMessages(session.Message)
	if len(session.Message) > 0 && messages == nil {
		return nil, common.CodeDataError, errors.New("invalid session messages")
	}
	found := false
	for i, msg := range messages {
		if msgID != stringValue(msg["id"]) {
			continue
		}
		if stringValue(msg["role"]) != "user" {
			return nil, common.CodeServerError, errors.New("message pair assertion failed")
		}
		end := i + 1
		if end < len(messages) && stringValue(messages[end]["role"]) == "assistant" && stringValue(messages[end]["id"]) == msgID {
			end++
		}
		messages = append(messages[:i], messages[end:]...)
		found = true
		break
	}
	if !found {
		return nil, common.CodeDataError, errors.New("message not found")
	}

	messageRaw, err := json.Marshal(messages)
	if err != nil {
		return nil, common.CodeServerError, err
	}
	if err = s.chatSessionDAO.UpdateByID(ctx, dao.DB, session.ID, map[string]interface{}{
		"history_update": dao.ConversationHistoryUpdate{DeleteMessageID: msgID},
	}); err != nil {
		if isChatSessionNotFound(err) {
			return nil, common.CodeDataError, errors.New("message not found")
		}
		return nil, common.CodeServerError, err
	}
	session.Message = messageRaw

	return s.buildSessionPayload(session, nil, false), common.CodeSuccess, nil
}

func (s *ChatSessionService) UpdateMessageFeedback(ctx context.Context, chatID, sessionID, msgID string, req map[string]interface{}) (*ChatSessionPayload, common.ErrorCode, error) {
	if err := s.permissionChecker.CheckResource(ctx, permission.ResourceRef{Kind: permission.ResourceKindChat, ID: chatID}, permission.OperationRead); err != nil {
		code, normalizedErr := permissionresponse.NormalizeHidden(err)
		return nil, code, normalizedErr
	}

	historyOptions := sessionHistoryOptions()
	historyOptions.IncludeReference = true
	session, err := s.chatSessionDAO.GetByID(ctx, dao.DB, sessionID, historyOptions)
	if err != nil || session.DialogID != chatID {
		if err != nil && !isChatSessionNotFound(err) {
			return nil, common.CodeServerError, err
		}
		return nil, common.CodeDataError, errors.New("session not found")
	}

	if err = authorizeChatSessionFeedback(ctx, chatID, session, s.permissionChecker); err != nil {
		code, normalizedErr := permissionresponse.NormalizeHidden(err)
		return nil, code, normalizedErr
	}
	if session.Source == entity.ChatSessionSourceEmbedWeb {
		return nil, common.CodeForbidden, errEmbedWebSessionReadOnly
	}
	dialog, err := s.chatSessionDAO.GetDialogByID(ctx, dao.DB, chatID)
	if err != nil {
		return nil, common.CodeServerError, err
	}

	thumbRaw, ok := req["thumbup"]
	if !ok {
		return nil, common.CodeDataError, errors.New("thumb-up must be a boolean")
	}
	thumbup, ok := thumbRaw.(bool)
	if !ok {
		return nil, common.CodeDataError, errors.New("thumb-up must be a boolean")
	}

	messages := parseMessages(session.Message)
	if len(session.Message) > 0 && messages == nil {
		return nil, common.CodeDataError, errors.New("invalid session messages")
	}
	messageIndex := -1
	var priorThumb interface{}
	applyChunkFeedback := false
	var feedbackReference map[string]interface{}
	for i, msg := range messages {
		if msgID != stringValue(msg["id"]) || stringValue(msg["role"]) != "assistant" {
			continue
		}
		priorThumb = msg["thumbup"]
		priorThumbBool, priorThumbIsBool := priorThumb.(bool)
		if thumbup {
			msg["thumbup"] = true
			delete(msg, "feedback")
			applyChunkFeedback = !priorThumbIsBool || !priorThumbBool
		} else {
			msg["thumbup"] = false
			if feedback, exists := req["feedback"]; exists && isTruthy(feedback) {
				msg["feedback"] = feedback
			}
			applyChunkFeedback = !priorThumbIsBool || priorThumbBool
		}
		messages[i] = msg
		messageIndex = i
		break
	}

	if messageIndex != -1 && applyChunkFeedback {
		feedbackReference, _ = messages[messageIndex]["reference"].(map[string]interface{})
	}

	messageRaw, err := json.Marshal(messages)
	if err != nil {
		return nil, common.CodeServerError, err
	}
	feedbackUpdate := map[string]interface{}{"thumb_up": thumbup}
	if thumbup {
		feedbackUpdate["feedback"] = nil
	} else if messageIndex != -1 && messages[messageIndex]["feedback"] != nil {
		feedbackUpdate["feedback"] = messages[messageIndex]["feedback"]
	}
	if err = s.chatSessionDAO.UpdateByID(ctx, dao.DB, session.ID, map[string]interface{}{"history_update": dao.ConversationHistoryUpdate{FeedbackMessageID: msgID, Feedback: feedbackUpdate}}); err != nil {
		return nil, common.CodeServerError, err
	}
	session.Message = messageRaw

	if feedbackReference != nil {
		applier := s.chunkFeedbackApplier
		if applier == nil {
			applier = s
		}
		if priorThumbBool, ok := priorThumb.(bool); ok && priorThumbBool != thumbup {
			result, _ := applier.applyChunkFeedback(ctx, dialog.TenantID, feedbackReference, !priorThumbBool)
			if result != nil {
				common.Debug("Chunk feedback undo applied",
					zap.Any("success_count", result["success_count"]),
					zap.Any("fail_count", result["fail_count"]),
				)
			}
		}
		result, _ := applier.applyChunkFeedback(ctx, dialog.TenantID, feedbackReference, thumbup)
		if result != nil {
			common.Debug("Chunk feedback applied",
				zap.Any("success_count", result["success_count"]),
				zap.Any("fail_count", result["fail_count"]),
			)
		}
	}

	return s.buildSessionPayload(session, nil, false), common.CodeSuccess, nil
}

const (
	upvoteWeightIncrement   = 1
	downvoteWeightDecrement = 1
	minPagerankWeight       = 0.0
	maxPagerankWeight       = 100.0
	chunkFeedbackTimeout    = 30 * time.Second
)

type feedbackChunkRow struct {
	chunkID string
	kbID    string
	chunk   map[string]interface{}
}

// applyChunkFeedback records a thumb vote against the chunks that produced a
// session message. It mirrors Python's ChunkFeedbackService.apply_feedback:
// feature-flagged by CHUNK_FEEDBACK_ENABLED, split by relevance unless
// CHUNK_FEEDBACK_WEIGHTING=uniform, and clamped through the document engine.
func (s *ChatSessionService) applyChunkFeedback(ctx context.Context, tenantID string, reference map[string]interface{}, isPositive bool) (map[string]interface{}, error) {
	if !chunkFeedbackEnabled() {
		common.Debug("Chunk feedback feature is disabled")
		return map[string]interface{}{
			"success_count": 0,
			"fail_count":    0,
			"chunk_ids":     []string{},
			"disabled":      true,
		}, nil
	}

	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, chunkFeedbackTimeout)
		defer cancel()
	}

	rows := feedbackRowsFromReference(reference)
	chunkIDs := make([]string, 0, len(rows))
	for _, row := range rows {
		chunkIDs = append(chunkIDs, row.chunkID)
	}
	if len(rows) == 0 {
		common.Debug("No chunk IDs found in reference for feedback")
		return map[string]interface{}{
			"success_count": 0,
			"fail_count":    0,
			"chunk_ids":     chunkIDs,
		}, nil
	}

	signedBudget := float64(upvoteWeightIncrement)
	if !isPositive {
		signedBudget = -float64(downvoteWeightDecrement)
	}
	deltas := allocateFeedbackDeltas(rows, signedBudget, chunkFeedbackWeighting())

	successCount := 0
	failCount := 0
	for _, delta := range deltas {
		if delta.delta == 0 {
			continue
		}
		if s.updateChunkWeight(ctx, tenantID, delta.chunkID, delta.kbID, delta.delta) {
			successCount++
		} else {
			failCount++
		}
	}

	common.Info("Applied chunk feedback",
		zap.Bool("is_positive", isPositive),
		zap.String("weighting", chunkFeedbackWeighting()),
		zap.Int("success_count", successCount),
		zap.Int("chunk_count", len(chunkIDs)),
	)
	return map[string]interface{}{
		"success_count": successCount,
		"fail_count":    failCount,
		"chunk_ids":     chunkIDs,
	}, nil
}

type feedbackDelta struct {
	chunkID string
	kbID    string
	delta   float64
}

func chunkFeedbackEnabled() bool {
	return common.GetEnv(common.EnvChunkFeedbackEnabled) == "true"
}

func chunkFeedbackWeighting() string {
	weighting := strings.TrimSpace(common.GetEnvSmall(common.EnvChunkFeedbackWeighting))
	if weighting == "uniform" || weighting == "relevance" {
		return weighting
	}
	return "relevance"
}

func feedbackRowsFromReference(reference map[string]interface{}) []feedbackChunkRow {
	if len(reference) == 0 {
		return nil
	}
	rawChunks, ok := reference["chunks"].([]interface{})
	if !ok {
		if chunks, ok := reference["chunks"].([]map[string]interface{}); ok {
			rows := make([]feedbackChunkRow, 0, len(chunks))
			for _, chunk := range chunks {
				if row, ok := feedbackRowFromChunk(chunk); ok {
					rows = append(rows, row)
				}
			}
			return rows
		}
		return nil
	}
	rows := make([]feedbackChunkRow, 0, len(rawChunks))
	for _, raw := range rawChunks {
		chunk, ok := raw.(map[string]interface{})
		if !ok {
			continue
		}
		if row, ok := feedbackRowFromChunk(chunk); ok {
			rows = append(rows, row)
		}
	}
	return rows
}

func feedbackRowFromChunk(chunk map[string]interface{}) (feedbackChunkRow, bool) {
	chunkID := stringValue(chunk["id"])
	if chunkID == "" {
		chunkID = stringValue(chunk["chunk_id"])
	}
	kbID := stringValue(chunk["dataset_id"])
	if kbID == "" {
		kbID = stringValue(chunk["kb_id"])
	}
	if chunkID == "" || kbID == "" {
		return feedbackChunkRow{}, false
	}
	return feedbackChunkRow{chunkID: chunkID, kbID: kbID, chunk: chunk}, true
}

func allocateFeedbackDeltas(rows []feedbackChunkRow, signedBudget float64, weighting string) []feedbackDelta {
	if len(rows) == 0 {
		return nil
	}
	if weighting == "uniform" {
		step := signedBudget / float64(len(rows))
		deltas := make([]feedbackDelta, 0, len(rows))
		for _, row := range rows {
			deltas = append(deltas, feedbackDelta{chunkID: row.chunkID, kbID: row.kbID, delta: step})
		}
		return deltas
	}

	magnitudes := make([]float64, 0, len(rows))
	for _, row := range rows {
		signal := retrievalSignal(row.chunk)
		if signal <= 0 {
			signal = 1
		}
		magnitudes = append(magnitudes, signal)
	}
	parts := splitFloatBudget(magnitudes, math.Abs(signedBudget))
	sign := math.Copysign(1, signedBudget)
	deltas := make([]feedbackDelta, 0, len(rows))
	for i, row := range rows {
		deltas = append(deltas, feedbackDelta{chunkID: row.chunkID, kbID: row.kbID, delta: sign * parts[i]})
	}
	return deltas
}

func retrievalSignal(chunk map[string]interface{}) float64 {
	best := 0.0
	for _, key := range []string{"similarity", "vector_similarity", "term_similarity"} {
		val, ok := floatValue(chunk[key])
		if ok && !math.IsInf(val, 0) && !math.IsNaN(val) && val > best {
			best = val
		}
	}
	return best
}

func splitFloatBudget(magnitudes []float64, budget float64) []float64 {
	n := len(magnitudes)
	out := make([]float64, n)
	if n == 0 || budget == 0 {
		return out
	}
	total := 0.0
	for _, magnitude := range magnitudes {
		total += magnitude
	}
	if total <= 0 {
		base := budget / float64(n)
		for i := range out {
			out[i] = base
		}
		return out
	}

	for i, magnitude := range magnitudes {
		out[i] = budget * magnitude / total
	}
	return out
}

func (s *ChatSessionService) updateChunkWeight(ctx context.Context, tenantID, chunkID, kbID string, delta float64) bool {
	docEngine := s.docEngine
	if docEngine == nil {
		docEngine = engine.Get()
	}
	if docEngine == nil {
		common.Warn("Document engine is not initialized; chunk feedback skipped",
			zap.String("chunk_id", chunkID),
			zap.String("kb_id", kbID),
		)
		return false
	}

	indexName := fmt.Sprintf("ragflow_%s", tenantID)
	if adjuster, ok := docEngine.(chunkPagerankAdjuster); ok {
		if err := adjuster.AdjustChunkPagerank(ctx, indexName, chunkID, kbID, delta, minPagerankWeight, maxPagerankWeight); err != nil {
			common.Warn("Failed atomic PageRank adjust for chunk",
				zap.String("chunk_id", chunkID),
				zap.Error(err),
			)
			return false
		}
		return true
	}

	rawChunk, err := docEngine.GetChunk(ctx, indexName, chunkID, []string{kbID})
	if err != nil {
		common.Warn("Chunk not found for feedback",
			zap.String("chunk_id", chunkID),
			zap.String("index", indexName),
			zap.Error(err),
		)
		return false
	}
	chunk, ok := rawChunk.(map[string]interface{})
	if !ok {
		common.Warn("Unexpected chunk shape for feedback",
			zap.String("chunk_id", chunkID),
			zap.String("kb_id", kbID),
			zap.String("index", indexName),
			zap.String("chunk_type", fmt.Sprintf("%T", rawChunk)),
		)
		return false
	}

	currentWeight, _ := floatValue(chunk[common.PAGERANK_FLD])
	nextWeight := currentWeight + delta
	if nextWeight < minPagerankWeight {
		nextWeight = minPagerankWeight
	}
	if nextWeight > maxPagerankWeight {
		nextWeight = maxPagerankWeight
	}

	newValue := map[string]interface{}{common.PAGERANK_FLD: nextWeight}
	engineType := strings.ToLower(docEngine.GetType())
	if nextWeight <= 0 && (engineType == string(engine.EngineElasticsearch) || engineType == string(engine.EngineOpenSearch)) {
		newValue = map[string]interface{}{"remove": common.PAGERANK_FLD}
	}
	if err := docEngine.UpdateChunks(ctx, map[string]interface{}{"id": chunkID}, newValue, indexName, kbID); err != nil {
		common.Warn("Failed to update chunk PageRank",
			zap.String("chunk_id", chunkID),
			zap.Error(err),
		)
		return false
	}
	return true
}

func floatValue(value interface{}) (float64, bool) {
	return common.ToFloat(value)
}

func sessionHistoryOptions(options ...dao.ConversationHistoryOptions) dao.ConversationHistoryOptions {
	var result dao.ConversationHistoryOptions
	if len(options) > 0 {
		result = options[0]
	}
	result.IncludeUsage = true
	result.IncludeElapsedMs = true
	return result
}

func (s *ChatSessionService) buildSessionPayload(session *entity.ChatSession, dialog *entity.Chat, includeAvatar bool, options ...dao.ConversationHistoryOptions) *ChatSessionPayload {
	var avatar *string
	if includeAvatar {
		value := ""
		if dialog != nil && dialog.Icon != nil {
			value = *dialog.Icon
		}
		avatar = &value
	}

	historyOptions := sessionHistoryOptions(options...)
	messages := parseMessages(session.Message)
	for _, message := range messages {
		if !historyOptions.IncludePrompt {
			delete(message, "prompt")
		}
		if !historyOptions.IncludeReference {
			delete(message, "reference")
		} else if reference, ok := message["reference"].(map[string]interface{}); ok {
			reference["chunks"] = formatReferenceChunks(reference)
		}
	}

	return &ChatSessionPayload{
		ID:         session.ID,
		ChatID:     session.DialogID,
		Name:       session.Name,
		Messages:   messagesForDisplay(messages),
		UserID:     session.UserID,
		Source:     session.Source,
		Avatar:     avatar,
		CreateDate: session.CreateDate,
		UpdateDate: session.UpdateDate,
		CreateTime: session.CreateTime,
		UpdateTime: session.UpdateTime,
	}
}

// parseMessages decodes a session.Message blob. Returns:
//   - nil                  — input was non-empty but malformed JSON;
//     callers should reject with "Invalid session messages".
//   - non-nil empty slice  — input was empty (no messages stored yet).
//   - non-nil slice        — successful decode.
//
// The nil-on-malformed contract is what makes the
// `if len(raw) > 0 && messages == nil` checks in
// DeleteSessionMessage / UpdateMessageFeedback fire — without it,
// a corrupted blob silently parses to an empty slice and the
// message-repair logic no-ops. PR review round 7 (CI red): the
// helpers previously returned `make([]T, 0)` on parse failure,
// so the upstream-introduced guards in a55388698 never matched.
func parseMessages(raw json.RawMessage) []map[string]interface{} {
	messages := make([]map[string]interface{}, 0)
	if len(raw) == 0 {
		return messages
	}
	if err := json.Unmarshal(raw, &messages); err == nil {
		if messages == nil {
			return make([]map[string]interface{}, 0)
		}
		return messages
	}

	var wrapped map[string]json.RawMessage
	if err := json.Unmarshal(raw, &wrapped); err != nil {
		return nil
	}
	wrappedMessages, ok := wrapped["messages"]
	if !ok {
		// Object without a "messages" key — wrong schema, not empty.
		return nil
	}
	if len(wrappedMessages) == 0 || string(wrappedMessages) == "null" {
		// Empty / explicit-null wrapped messages is a legitimate
		// empty form, not a parse failure. Return non-nil empty
		// so the service layer's `messages == nil` check
		// correctly distinguishes "no messages yet" from "corrupt
		// blob". (Upstream fix: the original code returned nil
		// here too, which made the test
		// TestParseCollections_ReturnEmptySlicesForMissingOrNull
		// fail — `{"messages":null}` is a valid empty form, not
		// a malformed blob.)
		return make([]map[string]interface{}, 0)
	}
	if err := json.Unmarshal(wrappedMessages, &messages); err != nil {
		return nil
	}
	if messages == nil {
		return make([]map[string]interface{}, 0)
	}
	return messages
}

func formatReferenceChunks(reference map[string]interface{}) []FormattedChunk {
	rawChunks, ok := reference["chunks"].([]interface{})
	if !ok {
		return []FormattedChunk{}
	}

	chunks := make([]map[string]interface{}, 0, len(rawChunks))
	for _, item := range rawChunks {
		chunk, ok := item.(map[string]interface{})
		if !ok {
			continue
		}
		chunks = append(chunks, chunk)
	}
	return formatChunks(chunks)
}

func isChatSessionNotFound(err error) bool {
	return errors.Is(err, gorm.ErrRecordNotFound)
}

// ChatCompletions handles chat completion matching Python's session_completion.
// When stream=true, returns nil result and streams SSE via streamChan.
// When stream=false, returns the structured answer map.
func (s *ChatSessionService) ChatCompletions(
	ctx context.Context,
	chatID string, sessionID string,
	messages []map[string]interface{}, question string, files []interface{},
	llmID string, genConfig map[string]interface{}, kwargs map[string]interface{},
	legacy bool,
	stream bool, streamChan chan<- string,
) (map[string]interface{}, error) {

	receivedAt := float64(time.Now().UnixNano()) / 1e9
	fail := func(err error) (map[string]interface{}, error) {
		if stream && streamChan != nil {
			s.sendSSEError(ctx, streamChan, err.Error())
		}
		return nil, err
	}
	userID := strings.TrimSpace(permission.UserIDFromContext(ctx))
	if userID == "" {
		return fail(common.NewCodedError(common.CodeUnauthorized, permission.ErrUnauthenticated.Error()))
	}

	sendOrCancel := func(data string) bool {
		if ctx.Err() != nil {
			return false
		}
		select {
		case streamChan <- data:
			return true
		case <-ctx.Done():
			return false
		}
	}

	// Correlate every log line this request emits (agent, delivery gate,
	// auditor, tools, retrieval) with the conversation turn's session id.
	ctx = common.WithSessionID(ctx, sessionID)

	common.Info("ChatCompletions started")

	// --- 1. Normalize messages ---
	storeHistoryMessages, err := ResolveStoreHistoryMessages(kwargs)
	if err != nil {
		return fail(common.NewCodedError(common.CodeArgumentError, err.Error()))
	}
	requestMsg, messageID, err := s.normalizeCompletionMessages(messages, question, files, storeHistoryMessages)
	if err != nil {
		return fail(common.NewCodedError(common.CodeArgumentError, err.Error()))
	}

	// --- 2. Validate ---
	if sessionID != "" && chatID == "" {
		return fail(common.NewCodedError(common.CodeDataError, "`chat_id` is required when `session_id` is provided."))
	}

	// --- 3. Resolve dialog and session ---
	var dialog *entity.Chat
	var session *entity.ChatSession
	if chatID != "" {
		if err = s.permissionChecker.CheckResource(ctx, permission.ResourceRef{Kind: permission.ResourceKindChat, ID: chatID}, permission.OperationRun); err != nil {
			code, normalizedErr := permissionresponse.NormalizeHidden(err)
			return fail(common.NewCodedError(code, normalizedErr.Error()))
		}
		dialog, err = s.chatSessionDAO.GetDialogByID(ctx, dao.DB, chatID)
		if err != nil {
			return fail(common.NewCodedError(common.CodeDataError, "Chat not found!"))
		}
		if sessionID != "" {
			session, err = s.chatSessionDAO.GetByID(ctx, dao.DB, sessionID)
			if err != nil {
				return fail(common.NewCodedError(common.CodeDataError, "Session not found!"))
			}
			if session.DialogID != chatID {
				return fail(common.NewCodedError(common.CodeDataError, "Session does not belong to this chat!"))
			}
			authorizedChannelSession, _ := ctx.Value(channelChatSessionContextKey{}).(string)
			// The validated channel grants use of its conversation across API key rotations.
			if authorizedChannelSession != sessionID || session.Source != entity.ChatSessionSourceChatChannel {
				if err = authorizeChatSessionConversation(ctx, chatID, session, s.permissionChecker); err != nil {
					code, normalizedErr := permissionresponse.NormalizeHidden(err)
					return fail(common.NewCodedError(code, normalizedErr.Error()))
				}
				if err = s.permissionChecker.CheckResource(ctx, permission.ResourceRef{Kind: permission.ResourceKindChatSession, ID: sessionID}, permission.OperationRun); err != nil {
					code, normalizedErr := permissionresponse.NormalizeHidden(err)
					return fail(common.NewCodedError(code, normalizedErr.Error()))
				}
			}
			if session.Source == entity.ChatSessionSourceEmbedWeb {
				return fail(common.NewCodedError(common.CodeForbidden, errEmbedWebSessionReadOnly.Error()))
			}
		} else if storeHistoryMessages {
			session, err = s.createSessionForCompletion(ctx, chatID, dialog)
			if err != nil {
				return fail(err)
			}
			sessionID = session.ID
			// Fresh-session requests (e.g. the benchmark) carry no session_id,
			// so the correlation tag has to be (re)applied with the id the
			// server just allocated.
			ctx = common.WithSessionID(ctx, sessionID)
		}

		if storeHistoryMessages {
			session = s.appendSessionMessage(session, requestMsg, receivedAt)
			requestMsg = s.filterSystemAndLeadingAssistant(session)
		} else {
			session = nil
		}
	} else {
		dialog = s.buildDefaultCompletionDialog(userID)
		if !stream {
			if genConfig == nil {
				genConfig = map[string]interface{}{}
			}
			genConfig["stream"] = false
		}
	}

	// --- 4. Initialize reference ---
	var reference []interface{}
	if session != nil {
		reference = s.initializeReference()
	} else if !storeHistoryMessages {
		reference = s.initializeReference()
	}

	// --- 5. LLM override ---
	if genConfig == nil {
		genConfig = map[string]interface{}{}
	}
	if llmID != "" {
		hasKey, err := s.checkTenantLLMAPIKey(ctx, dialog.TenantID, llmID)
		if err != nil || !hasKey {
			return fail(common.NewCodedError(common.CodeDataError, fmt.Sprintf("Cannot use specified model %s.", llmID)))
		}
		dialog.LLMID = llmID
		dialog.LLMSetting = genConfig
	} else if dialog.LLMID == "" {
		modelCtx := permission.WithTenantID(ctx, dialog.TenantID)
		// A gp- group default must stay un-picked: resolving it to a member
		// pins the dialog to one model at creation time and strips the chat
		// pipeline's group failover. The group reference flows into
		// dialog.LLMID verbatim (TenantLLMID stays nil — there is no single
		// member behind a group default).
		if groupRef, gerr := NewModelFactory().DefaultModelReference(modelCtx, entity.ModelTypeChat); gerr == nil {
			if _, isGroup := common.ParseGroupModelRef(groupRef); isGroup {
				dialog.LLMID = groupRef
				dialog.TenantLLMID = nil
				if dialog.LLMSetting == nil {
					dialog.LLMSetting = entity.JSONMap{}
				}
				for k, v := range genConfig {
					dialog.LLMSetting[k] = v
				}
			}
		}
		if dialog.LLMID == "" {
			modelInfo, err := NewModelFactory().ResolveDefaultInfo(modelCtx, entity.ModelTypeChat)
			if err != nil {
				return fail(errors.New("no default chat model for tenant"))
			}
			if modelInfo.InstanceName == "" {
				dialog.LLMID = fmt.Sprintf("%s@%s", modelInfo.Name, modelInfo.ProviderName)
			} else {
				dialog.LLMID = fmt.Sprintf("%s@%s@%s", modelInfo.Name, modelInfo.InstanceName, modelInfo.ProviderName)
			}
			dialog.TenantLLMID = nil
			if modelInfo.ID != "" {
				modelID := modelInfo.ID
				dialog.TenantLLMID = &modelID
			}
			if dialog.LLMSetting == nil {
				dialog.LLMSetting = entity.JSONMap{}
			}
			for k, v := range genConfig {
				dialog.LLMSetting[k] = v
			}
		}
	}

	if kwargs == nil {
		kwargs = map[string]interface{}{}
	}
	for k, v := range genConfig {
		kwargs[k] = v
	}

	// --- 6. Run pipeline ---
	if session != nil {
		updates := map[string]interface{}{"history_update": dao.ConversationHistoryUpdate{Message: requestMsg[len(requestMsg)-1]}}
		if err := s.chatSessionDAO.UpdateByID(ctx, dao.DB, session.ID, updates); err != nil {
			return fail(err)
		}
	}
	resultChan, err := s.pipeline.AsyncChat(ctx, dialog, requestMsg, stream, kwargs)
	if err != nil {
		return fail(err)
	}

	if stream && streamChan != nil {
		var fullAnswer strings.Builder
		var finalLegacyAnswer map[string]interface{}
		finished, failed := false, false
		// sentAnswer is fullAnswer as of the last delta the output channel
		// accepted. An interrupted turn keeps only this text, not the delta
		// whose send was rejected.
		sentAnswer := ""

		for result := range resultChan {
			// Checked before cancellation: an error final read after the
			// cut still makes this a failed turn, not an interrupted one.
			if result.Final {
				failed = strings.Contains(result.Answer, "**ERROR**")
			}
			if ctx.Err() != nil {
				break
			}
			if result.Reference != nil && len(reference) > 0 {
				reference[len(reference)-1] = result.Reference
			}
			if result.Final {
				finished = true
				if session != nil && !failed {
					// Store with <think>thinking content</think>
					content := fullAnswer.String()
					if content == "" || result.AnswerIsAuthoritative {
						content = result.Answer
					}
					s.appendAssistantToSession(session, content, messageID)
					// The stored content stays what the MODEL produced (the next turn
					// replays it), but the presentation copy is what the user actually saw:
					// the streamed reasoning plus the backend-rewritten answer, which is
					// what the client merges in (see mergeAnswerChunk). Without it a reload
					// would render the raw provenance text instead of the citations.
					s.setAssistantDisplay(session, displayText(fullAnswer.String(), result.Answer), messageID)
					messages := s.getSessionMessagesAsSlice(session)
					if len(messages) > 0 {
						message := messages[len(messages)-1]
						if result.Prompt != "" {
							message["prompt"] = result.Prompt
						}
						attachTurnCost(message, result)
					}
					saveCtx, saveCancel := context.WithTimeout(context.Background(), 5*time.Second)
					s.updateSessionMessages(saveCtx, session, messages, reference)
					saveCancel()
				}
				if result.AnswerIsAuthoritative {
					fullAnswer.Reset()
					fullAnswer.WriteString(result.Answer)
				}
			}
			if legacy {
				if result.Final {
					if strings.Contains(result.Answer, "**ERROR**") {
						ans := s.structureAnswer(session, result.Answer, messageID, sessionID, reference)
						if chatID != "" {
							ans["chat_id"] = chatID
						}
						if !sendOrCancel(fmt.Sprintf("data:%s\n\n", sseMarshalChunk(sanitizeJSONFloats(ans).(map[string]interface{}), chatID))) {
							break
						}
					}
					// Turn compaction: progressive persistence has been
					// writing every delta into the assistant message, and for
					// an agentic run those deltas are the WHOLE ReAct
					// trajectory — the intermediate narration between tool
					// calls, not just the answer. The next turn re-enters
					// AsyncChat with this session as its history, so the
					// stored message must end up holding the turn's final
					// answer alone.
					s.compactSessionAssistant(session, result.Answer, messageID)
					finalLegacyAnswer = s.structureAnswer(session, result.Answer, messageID, sessionID, reference)
					attachTurnCost(finalLegacyAnswer, result)
					continue
				}
				if result.StartToThink {
					fullAnswer.WriteString("<think>")
				} else if result.EndToThink {
					fullAnswer.WriteString("</think>")
				}
				if result.Reasoning != "" {
					// Same as the non-legacy branch: there is no reasoning
					// channel in this protocol, so thinking rides in `answer`
					// between the start/end flags.
					fullAnswer.WriteString(result.Reasoning)
				}
				if result.Answer != "" {
					// Marker and text can arrive together (see the note in the
					// non-legacy branch): never trade one for the other.
					fullAnswer.WriteString(result.Answer)
				}
				if session != nil {
					s.appendAssistantToSession(session, fullAnswer.String(), messageID)
				}
				ans := s.structureAnswer(session, fullAnswer.String(), messageID, sessionID, reference)
				ans["start_to_think"] = nil
				ans["end_to_think"] = nil
				delete(ans, "start_to_think")
				delete(ans, "end_to_think")
				// Same structured step channel as the non-legacy path.
				if result.ThinkEvent != nil {
					ans["think_event"] = result.ThinkEvent
				}
				if chatID != "" {
					ans["chat_id"] = chatID
				}
				if !sendOrCancel(fmt.Sprintf("data:%s\n\n", sseMarshalChunk(sanitizeJSONFloats(ans).(map[string]interface{}), chatID))) {
					break
				}
				sentAnswer = fullAnswer.String()
			} else {
				if result.Final {
					// Turn compaction, same as the legacy branch: progressive
					// persistence wrote every delta into the assistant
					// message, and for an agentic run those deltas are the
					// whole ReAct trajectory — the narration between tool
					// calls, not just the answer. The next user input
					// re-enters AsyncChat with this session as history, so the
					// stored message must hold the final answer alone.
					s.compactSessionAssistant(session, result.Answer, messageID)
					if strings.Contains(result.Answer, "**ERROR**") {
						ans := s.structureAnswer(session, result.Answer, messageID, sessionID, reference)
						if chatID != "" {
							ans["chat_id"] = chatID
						}
						if !sendOrCancel(fmt.Sprintf("data:%s\n\n", sseMarshalChunk(sanitizeJSONFloats(ans).(map[string]interface{}), chatID))) {
							break
						}
					} else {
						ans := s.structureAnswer(session, result.Answer, messageID, sessionID, reference)
						if result.Reference != nil {
							ans["reference"] = result.Reference
						}
						ans["audio_binary"] = result.AudioBinary
						ans["prompt"] = result.Prompt
						if result.CreatedAt != 0 {
							ans["created_at"] = result.CreatedAt
						}
						// Retrieval accounting, same rule as the non-stream path.
						if len(result.ToolCallCounts) > 0 {
							ans["tool_call_counts"] = result.ToolCallCounts
						}
						if len(result.ToolCallErrors) > 0 {
							ans["tool_call_errors"] = result.ToolCallErrors
						}
						if len(result.ToolErrorSamples) > 0 {
							ans["tool_error_samples"] = result.ToolErrorSamples
						}
						if len(result.RetrievedDocIDs) > 0 {
							ans["retrieved_docids"] = result.RetrievedDocIDs
						}
						if len(result.ServedDocIDs) > 0 {
							ans["served_docids"] = result.ServedDocIDs
						}
						if result.DeepReadChunks > 0 {
							ans["deep_read_chunks"] = result.DeepReadChunks
						}
						if result.ShallowReadChunks > 0 {
							ans["shallow_read_chunks"] = result.ShallowReadChunks
						}
						if len(result.DeepReadChunkIDs) > 0 {
							ans["deep_read_chunk_ids"] = result.DeepReadChunkIDs
						}
						if len(result.ShallowReadChunkIDs) > 0 {
							ans["shallow_read_chunk_ids"] = result.ShallowReadChunkIDs
						}
						if result.Compactions > 0 {
							ans["compactions"] = result.Compactions
						}
						if result.Usage != nil {
							ans["usage"] = result.Usage
						}
						if result.ElapsedSeconds > 0 {
							ans["elapsed_seconds"] = result.ElapsedSeconds
						}
						ans["final"] = true
						attachTurnCost(ans, result)
						if chatID != "" {
							ans["chat_id"] = chatID
						}
						if !sendOrCancel(fmt.Sprintf("data:%s\n\n", sseMarshalChunk(sanitizeJSONFloats(ans).(map[string]interface{}), chatID))) {
							break
						}
					}
					continue
				}
				deltaAnswer := ""
				if result.StartToThink {
					fullAnswer.WriteString("<think>")
					deltaAnswer = "<think>"
				} else if result.EndToThink {
					fullAnswer.WriteString("</think>")
					deltaAnswer = "</think>"
				}
				if result.Reasoning != "" {
					// The native protocol has NO reasoning channel: the UI
					// rebuilds the whole assistant message from `answer`
					// alone, wrapping the stretch between start_to_think and
					// end_to_think in <think>. Reasoning must therefore
					// travel in `answer` too — dropping it here is what left
					// the think panel empty while the run was in progress.
					fullAnswer.WriteString(result.Reasoning)
					deltaAnswer += result.Reasoning
				}
				if result.Answer != "" {
					// A marker and the text it delimits can ride on the SAME
					// result: the first content delta after a think block is
					// the EndToThink result. Treating the marker as an
					// alternative to the text drops that delta, which is how an
					// answer came out starting mid-sentence.
					fullAnswer.WriteString(result.Answer)
					deltaAnswer += result.Answer
				}
				if session != nil {
					s.appendAssistantToSession(session, fullAnswer.String(), messageID)
				}
				ans := s.structureAnswer(session, deltaAnswer, messageID, sessionID, reference)
				// Citations ship ONLY on the final event: the intermediate
				// deltas have nothing to cite yet, and an empty
				// `reference: {chunks: []}` on every chunk just buries the
				// real payload (and once the agentic reference exists it
				// would leak onto thinking deltas).
				delete(ans, "reference")
				ans["start_to_think"] = result.StartToThink
				ans["end_to_think"] = result.EndToThink
				// The structured twin of a reasoning step rides the chunk that
				// carries it. An event-only chunk (no delta) is a no-op for a
				// client that only reads answer/think markers, and gives a
				// step-rendering client the fields the sentence cannot convey
				// (tool, status, sources, duration).
				if result.ThinkEvent != nil {
					ans["think_event"] = result.ThinkEvent
				}
				if chatID != "" {
					ans["chat_id"] = chatID
				}
				if !sendOrCancel(fmt.Sprintf("data:%s\n\n", sseMarshalChunk(sanitizeJSONFloats(ans).(map[string]interface{}), chatID))) {
					break
				}
				sentAnswer = fullAnswer.String()
			}
		}
		if session != nil && !finished && !failed && !queuedFinalFailed(resultChan) {
			s.persistInterruptedAnswer(session, sentAnswer, messageID)
		}
		if legacy && finalLegacyAnswer != nil && ctx.Err() == nil {
			finalLegacyAnswer["answer"] = fullAnswer.String()
			delete(finalLegacyAnswer, "start_to_think")
			delete(finalLegacyAnswer, "end_to_think")
			finalChunk := sseWrapper{Code: 0, Message: "success", Data: sanitizeJSONFloats(finalLegacyAnswer)}
			sendOrCancel(fmt.Sprintf("data:%s\n\n", marshalJSONWithSpaces(finalChunk)))
		}

		if ctx.Err() == nil {
			wrapper := sseWrapper{Code: 0, Message: "success", Data: true}
			sendOrCancel(fmt.Sprintf("data:%s\n\n", marshalJSONWithSpaces(wrapper)))
		}
	} else {
		ans := accumulateNonStreamAnswer(resultChan)
		if session != nil {
			result := s.structureAnswerWithConv(session, ans, messageID, sessionID, reference)
			if chatID != "" {
				result["chat_id"] = chatID
			}
			if ctx.Err() == nil && !strings.Contains(stringValue(ans["answer"]), "**ERROR**") {
				saveCtx, saveCancel := context.WithTimeout(context.Background(), 5*time.Second)
				s.updateSessionMessages(saveCtx, session, s.getSessionMessagesAsSlice(session), reference)
				saveCancel()
			}
			return sanitizeJSONFloats(result).(map[string]interface{}), nil
		}
		ans["id"] = messageID
		ans["session_id"] = sessionID
		if chatID != "" {
			ans["chat_id"] = chatID
		}
		return sanitizeJSONFloats(ans).(map[string]interface{}), nil
	}

	return nil, nil
}

// --- Helpers for ChatCompletions ---

// accumulateNonStreamAnswer drains the pipeline result channel of a non-stream
// completion and builds the response answer map.
//
// Response metadata (audio_binary, prompt, created_at) is captured only from
// the final event, assigned as-is. Intermediate events may carry conflicting
// or placeholder metadata; accepting it would mix values from different events
// into one response. This mirrors the stream path, which reads these fields
// from result.Final.
func accumulateNonStreamAnswer(resultChan <-chan AsyncChatResult) map[string]interface{} {
	var answer strings.Builder
	var finalRef map[string]interface{}
	var audioBinary interface{}
	var prompt string
	var createdAt float64
	var usage *TurnUsage
	var elapsedMs float64
	var elapsedSeconds float64
	var toolCallCounts map[string]int
	var toolCallErrors map[string]int
	var toolErrorSamples map[string]string
	var retrievedDocIDs []string
	var servedDocIDs []string
	var deepReadChunks, shallowReadChunks int
	var deepReadChunkIDs, shallowReadChunkIDs []string
	var compactions int
	for result := range resultChan {
		if result.Final {
			// The final event carries the complete (decorated) answer;
			// it replaces any accumulated deltas rather than appending.
			if result.Answer != "" {
				answer.Reset()
				answer.WriteString(result.Answer)
			}
			audioBinary = result.AudioBinary
			prompt = result.Prompt
			createdAt = result.CreatedAt
			usage = result.Usage
			elapsedMs = result.ElapsedMs
			elapsedSeconds = result.ElapsedSeconds
			toolCallCounts = result.ToolCallCounts
			toolCallErrors = result.ToolCallErrors
			toolErrorSamples = result.ToolErrorSamples
			retrievedDocIDs = result.RetrievedDocIDs
			servedDocIDs = result.ServedDocIDs
			deepReadChunks = result.DeepReadChunks
			shallowReadChunks = result.ShallowReadChunks
			deepReadChunkIDs = result.DeepReadChunkIDs
			shallowReadChunkIDs = result.ShallowReadChunkIDs
			compactions = result.Compactions
		} else if result.Answer != "" {
			answer.WriteString(result.Answer)
		}
		if result.Reference != nil {
			finalRef = result.Reference
		}
	}
	// Mirror Python's non-stream response shape: decorate_answer's
	// {answer, reference, prompt, created_at} plus audio_binary.
	ans := map[string]interface{}{
		"answer":       answer.String(),
		"reference":    finalRef,
		"audio_binary": audioBinary,
		"prompt":       prompt,
		"final":        true,
	}
	if createdAt != 0 {
		ans["created_at"] = createdAt
	}
	// The SSE final event carries the turn's cost; the non-stream reply has to
	// carry it too, or a caller comparing runs has no way to read it at all.
	if usage != nil {
		ans["usage"] = usage
	}
	if elapsedMs > 0 {
		ans["elapsed_ms"] = elapsedMs
	}
	// Retrieval accounting for benchmark clients (agentic runs only). Omitted
	// when empty so a classic pipeline response keeps its historical shape.
	if len(toolCallCounts) > 0 {
		ans["tool_call_counts"] = toolCallCounts
	}
	if len(toolCallErrors) > 0 {
		ans["tool_call_errors"] = toolCallErrors
	}
	if len(toolErrorSamples) > 0 {
		ans["tool_error_samples"] = toolErrorSamples
	}
	if len(retrievedDocIDs) > 0 {
		ans["retrieved_docids"] = retrievedDocIDs
	}
	if len(servedDocIDs) > 0 {
		ans["served_docids"] = servedDocIDs
	}
	if deepReadChunks > 0 {
		ans["deep_read_chunks"] = deepReadChunks
	}
	if shallowReadChunks > 0 {
		ans["shallow_read_chunks"] = shallowReadChunks
	}
	// The chunk identifiers behind those counts: the counts say how much the
	// run read, the ids say which chunks — the one fact that separates a
	// passage read and never used from a passage never read.
	if len(deepReadChunkIDs) > 0 {
		ans["deep_read_chunk_ids"] = deepReadChunkIDs
	}
	if len(shallowReadChunkIDs) > 0 {
		ans["shallow_read_chunk_ids"] = shallowReadChunkIDs
	}
	if compactions > 0 {
		ans["compactions"] = compactions
	}
	if elapsedSeconds > 0 {
		ans["elapsed_seconds"] = elapsedSeconds
	}
	return ans
}

// normalizeCompletionMessages uses the full payload only for non-storing model tests.
func (s *ChatSessionService) normalizeCompletionMessages(
	messages []map[string]interface{}, question string, files []interface{}, storeHistoryMessages bool,
) (requestMsg []map[string]interface{}, messageID string, err error) {
	if !storeHistoryMessages && len(messages) == 0 {
		return nil, "", errors.New("`messages` is required when `store_history_messages` is false")
	}
	if storeHistoryMessages && (question != "" || len(messages) == 0) {
		if question == "" {
			return nil, "", errors.New("required argument are missing: messages")
		}
		messages = []map[string]interface{}{{"role": "user", "content": question}}
		if len(files) > 0 {
			messages[0]["files"] = files
		}
	}
	lastMessage := messages[len(messages)-1]
	if lastMessage["role"] != "user" {
		return nil, "", errors.New("the last content of this conversation is not from user")
	}
	if _, err := NormalizeOpenAIMessageContent(lastMessage["content"]); err != nil {
		return nil, "", err
	}
	if storeHistoryMessages {
		messages = messages[len(messages)-1:]
	}
	requestMsg = make([]map[string]interface{}, 0, len(messages))
	for _, msg := range messages {
		message := make(map[string]interface{}, len(msg))
		for key, value := range msg {
			if key == "prompt" || key == "usage" || key == "elapsed_ms" || key == "reference" {
				continue
			}
			message[key] = value
		}
		requestMsg = append(requestMsg, message)
	}
	message := requestMsg[len(requestMsg)-1]
	messageID, _ = message["id"].(string)
	if messageID == "" {
		messageID = common.GenerateToken()
		message["id"] = messageID
	}
	return requestMsg, messageID, nil
}

// buildDefaultCompletionDialog mirrors Python _build_default_completion_dialog.
func (s *ChatSessionService) buildDefaultCompletionDialog(tenantID string) *entity.Chat {
	return &entity.Chat{
		TenantID:               tenantID,
		LLMID:                  "",
		LLMSetting:             entity.JSONMap{},
		PromptConfig:           entity.JSONMap{},
		KBIDs:                  entity.JSONSlice{},
		TopN:                   6,
		RerankCandidatesCount:  64,
		TopK:                   1024,
		RerankID:               "",
		SimilarityThreshold:    0.1,
		VectorSimilarityWeight: 0.3,
	}
}

func (s *ChatSessionService) createSessionForCompletion(ctx context.Context, chatID string, dialog *entity.Chat) (*entity.ChatSession, error) {
	userID := strings.TrimSpace(permission.UserIDFromContext(ctx))
	if userID == "" {
		return nil, permission.ErrUnauthenticated
	}
	name := "New session"

	prologue := "Hi! I'm your assistant. What can I do for you?"
	if dialog.PromptConfig != nil {
		if p, ok := dialog.PromptConfig["prologue"].(string); ok && p != "" {
			prologue = p
		}
	}

	msg := []map[string]interface{}{
		{"role": "assistant", "content": prologue, "created_at": float64(time.Now().Unix())},
	}
	msgJSON, _ := json.Marshal(msg)

	session := &entity.ChatSession{
		DialogID: chatID,
		Name:     &name,
		Message:  msgJSON,
		UserID:   &userID,
		Source:   entity.ChatSessionSourceNormal,
	}
	session.ID = common.GenerateUUID()
	if err := s.chatSessionDAO.Create(ctx, dao.DB, session); err != nil {
		return nil, err
	}
	return session, nil
}

// GetOrCreateForChannel finds or creates the deterministic conversation for one external chat.
// firstQuery and channelName only affect the display name, and only when the
// conversation is created here; an existing conversation keeps its name.
func (s *ChatSessionService) GetOrCreateForChannel(ctx context.Context, dialogID, channelID, chatID, firstQuery, channelName string) (*entity.ChatSession, error) {
	sessionID := channelSessionID(dialogID, channelID, chatID)
	session, err := s.chatSessionDAO.GetByID(ctx, dao.DB, sessionID)
	if err == nil {
		return session, nil
	}
	if !dao.IsNotFoundErr(err) {
		return nil, err
	}

	messagesJSON, _ := json.Marshal([]map[string]interface{}{})
	name := channelSessionName(firstQuery, channelName)
	if name == "" {
		name = fmt.Sprintf("channel:%s:%s", channelID, chatID)
	}
	session = &entity.ChatSession{
		ID:       sessionID,
		DialogID: dialogID,
		Name:     &name,
		Message:  messagesJSON,
		Source:   entity.ChatSessionSourceChatChannel,
	}
	if userID := permission.UserIDFromContext(ctx); userID != "" {
		session.UserID = new(userID)
	}
	if err = s.chatSessionDAO.Create(ctx, dao.DB, session); err != nil {
		session, rereadErr := s.chatSessionDAO.GetByID(ctx, dao.DB, sessionID)
		if rereadErr == nil {
			return session, nil
		}
		return nil, err
	}
	return session, nil
}

// channelSessionID derives the stable SHA-256 conversation ID for a channel chat.
func channelSessionID(dialogID, channelID, chatID string) string {
	sum := sha256.Sum256([]byte(dialogID + ":" + channelID + ":" + chatID))
	return fmt.Sprintf("%x", sum[:])[:32]
}

// channelSessionNameMaxRunes matches the conversation.name column width.
const channelSessionNameMaxRunes = 255

// channelMentionMarkup matches platform mention markup that carries an opaque
// ID instead of readable text, such as Discord's <@123>, <@!123>, <@&123>, and
// <#123>.
var channelMentionMarkup = regexp.MustCompile(`<(?:@[!&]?|#)\d+>`)

// channelSessionName builds the display name for a newly created channel
// session: the chat-channel name in parentheses, then the first user query,
// as in "(channel: cc) who is Lin Daiyu". Mention markup is removed from the query,
// so a bot mention never shows up in the name. It returns the empty string
// when both inputs are blank, so the caller can fall back to the deterministic
// ID-based name.
func channelSessionName(firstQuery, channelName string) string {
	query := normalizeChannelSessionNameText(channelMentionMarkup.ReplaceAllString(firstQuery, " "))
	channel := normalizeChannelSessionNameText(channelName)
	if channel == "" {
		return utility.TruncateRunes(query, channelSessionNameMaxRunes)
	}

	prefix := "(channel: " + channel + ") "
	if query == "" {
		return utility.TruncateRunes(strings.TrimSpace(prefix), channelSessionNameMaxRunes)
	}
	prefixRunes := []rune(prefix)
	if len(prefixRunes) >= channelSessionNameMaxRunes {
		return string(prefixRunes[:channelSessionNameMaxRunes])
	}
	if room := channelSessionNameMaxRunes - len(prefixRunes); len([]rune(query)) > room {
		query = utility.TruncateRunes(query, room)
	}
	return prefix + query
}

// normalizeChannelSessionNameText collapses every whitespace run, including
// newlines, into one space and trims the ends.
func normalizeChannelSessionNameText(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// appendSessionMessage appends the last user message to the session's message history.
func (s *ChatSessionService) appendSessionMessage(session *entity.ChatSession, requestMsg []map[string]interface{}, receivedAt float64) *entity.ChatSession {
	msgs := parseMessages(session.Message)
	message := make(map[string]interface{}, len(requestMsg[len(requestMsg)-1])+1)
	for k, v := range requestMsg[len(requestMsg)-1] {
		message[k] = v
	}
	message["created_at"] = receivedAt
	msgs = append(msgs, message)
	session.Message, _ = json.Marshal(msgs)
	return session
}

// filterSystemAndLeadingAssistant builds the model context from session history:
// it filters system messages, leading assistant messages, and unanswered questions.
func (s *ChatSessionService) filterSystemAndLeadingAssistant(session *entity.ChatSession) []map[string]interface{} {
	messages := parseMessages(session.Message)
	var result []map[string]interface{}
	for _, msg := range messages {
		role, _ := msg["role"].(string)
		if role == "system" {
			continue
		}
		if role == "assistant" && len(result) == 0 {
			continue
		}
		message := make(map[string]interface{}, len(msg))
		for key, value := range msg {
			if key == "prompt" || key == "usage" || key == "elapsed_ms" || key == "reference" {
				continue
			}
			message[key] = value
		}
		result = append(result, message)
	}
	return dropUnansweredQuestions(result)
}

// dropUnansweredQuestions removes every user turn directly followed by another
// user turn. Such a question stays in the transcript when its turn was
// interrupted or failed before producing an answer, and the model would
// otherwise answer it again alongside the current question.
func dropUnansweredQuestions(messages []map[string]interface{}) []map[string]interface{} {
	kept := make([]map[string]interface{}, 0, len(messages))
	for i, message := range messages {
		if message["role"] == "user" && i+1 < len(messages) && messages[i+1]["role"] == "user" {
			continue
		}
		kept = append(kept, message)
	}
	return kept
}

// closedReasoningBlock matches one complete <think>...</think> block.
var closedReasoningBlock = regexp.MustCompile(`(?s)<think>.*?</think>`)

// interruptedAnswerText returns the part of a cut-off stream worth keeping as
// the turn's answer, or "" when the client received no visible text. Text on
// either side of a closed reasoning block counts as visible. A reasoning block
// still open at the cut is removed so it cannot swallow later rendering.
func interruptedAnswerText(streamed string) string {
	if open := strings.LastIndex(streamed, "<think>"); open >= 0 && !strings.Contains(streamed[open:], "</think>") {
		streamed = streamed[:open]
	}
	if strings.TrimSpace(ExtractVisibleAnswer(closedReasoningBlock.ReplaceAllString(streamed, ""))) == "" {
		return ""
	}
	return streamed
}

// persistInterruptedAnswer stores the text already streamed for a turn that
// ended before its final event, so the next turn can refer to it. The request
// context is usually cancelled by now, so the write uses its own.
func (s *ChatSessionService) persistInterruptedAnswer(session *entity.ChatSession, streamed, messageID string) {
	content := interruptedAnswerText(streamed)
	if content == "" {
		return
	}
	s.appendAssistantToSession(session, content, messageID)
	saveCtx, saveCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer saveCancel()
	s.updateSessionMessages(saveCtx, session, s.getSessionMessagesAsSlice(session), s.initializeReference())
}

// queuedFinalFailed reports whether the pipeline already queued an error final
// that an interrupted turn stopped reading before. Such a turn failed, and a
// failed turn stores no answer.
func queuedFinalFailed(results <-chan AsyncChatResult) bool {
	for {
		select {
		case result, ok := <-results:
			if !ok {
				return false
			}
			if result.Final {
				return strings.Contains(result.Answer, "**ERROR**")
			}
		default:
			return false
		}
	}
}

// appendAssistantToSession appends or updates the assistant message in session.Message.
func (s *ChatSessionService) appendAssistantToSession(session *entity.ChatSession, content string, messageID string) {
	messages := parseMessages(session.Message)
	if len(messages) == 0 || s.getLastRole(messages) != "assistant" {
		messages = append(messages, map[string]interface{}{
			"role":       "assistant",
			"content":    content,
			"created_at": float64(time.Now().UnixNano()) / 1e9,
			"id":         messageID,
		})
	} else {
		lastIdx := len(messages) - 1
		messages[lastIdx]["content"] = content
		messages[lastIdx]["created_at"] = float64(time.Now().UnixNano()) / 1e9
		messages[lastIdx]["id"] = messageID
	}
	session.Message, _ = json.Marshal(messages)
}

// compactSessionAssistant rewrites the session's stored assistant message to
// the turn's FINAL answer, which is what the next turn must see.
//
// Streaming persistence (appendAssistantToSession on every delta) deliberately
// keeps partial text in the session so a client that refreshes mid-stream still
// sees what was produced — but for an agentic run those deltas are the ReAct
// trajectory: the thinking and narration the agent emitted between tool calls,
// tens of thousands of tokens of it. The next user input re-enters
// AsyncChat with this session as its history, so leaving the trajectory there
// means every turn pays for, and is steered by, every earlier turn's dead ends.
//
// A turn therefore ends compacted to question + final answer. A blank final
// (an error result, or a run that produced nothing) leaves the streamed text
// standing rather than blanking the message the user can already see.
func (s *ChatSessionService) compactSessionAssistant(session *entity.ChatSession, final, messageID string) {
	if session == nil || strings.TrimSpace(final) == "" {
		return
	}
	s.appendAssistantToSession(session, final, messageID)
}

// displayText is the text the USER saw, as opposed to what the model produced: the
// streamed reasoning block (everything up to and including </think>) followed by the
// backend-rewritten answer. It mirrors how the client merges the final frame
// (mergeAnswerChunk, web/src/utils/chat.ts): the reasoning stays, the rest is replaced.
func displayText(raw, marked string) string {
	if marked == "" {
		return raw
	}
	if end := strings.LastIndex(raw, "</think>"); end >= 0 &&
		!strings.Contains(marked, "<think>") && !strings.Contains(marked, "</think>") {
		return raw[:end+len("</think>")] + "\n\n" + marked
	}
	return marked
}

// setAssistantDisplay records the presentation copy of the turn's assistant message: what
// the message should LOOK like when the session is read back, citations included. The
// message's CONTENT is left as the model produced it — that is what the next turn replays
// — and the read API swaps this in (see messagesForDisplay).
func (s *ChatSessionService) setAssistantDisplay(session *entity.ChatSession, display, messageID string) {
	if session == nil || strings.TrimSpace(display) == "" {
		return
	}
	messages := parseMessages(session.Message)
	if len(messages) == 0 || s.getLastRole(messages) != "assistant" {
		return
	}
	last := messages[len(messages)-1]
	if id := stringValue(last["id"]); id != "" && messageID != "" && id != messageID {
		return
	}
	last["content_display"] = display
	session.Message, _ = json.Marshal(messages)
}

// messagesForDisplay swaps each message's stored presentation copy over its content, so
// the read API shows the user exactly what the turn showed them (citations included)
// while the session row keeps the model's raw output for replay. Messages without a
// presentation copy are returned as stored.
func messagesForDisplay(messages []map[string]interface{}) []map[string]interface{} {
	for _, m := range messages {
		if display, ok := m["content_display"].(string); ok && display != "" {
			m["content"] = display
			delete(m, "content_display")
		}
	}
	return messages
}

// getSessionMessagesAsSlice returns the session's messages as a slice of maps.
func (s *ChatSessionService) getSessionMessagesAsSlice(session *entity.ChatSession) []map[string]interface{} {
	if session == nil {
		return nil
	}
	return parseMessages(session.Message)
}

// sendSSEError sends an error in SSE format through the stream channel.
func (s *ChatSessionService) sendSSEError(ctx context.Context, streamChan chan<- string, errMsg string) {
	wrapper := sseWrapper{
		Code:    500,
		Message: errMsg,
		Data: map[string]interface{}{
			"answer":    "**ERROR**: " + errMsg,
			"reference": []interface{}{},
		},
	}
	if ctx != nil && ctx.Err() != nil {
		return
	}
	select {
	case streamChan <- fmt.Sprintf("data:%s\n\n", marshalJSONWithSpaces(wrapper)):
	case <-ctx.Done():
	}
}

// Helper methods

func (s *ChatSessionService) initializeReference() []interface{} {
	return []interface{}{map[string]interface{}{
		"chunks":   []map[string]interface{}{},
		"doc_aggs": []interface{}{},
	}}
}

func (s *ChatSessionService) checkTenantLLMAPIKey(ctx context.Context, tenantID, modelName string) (bool, error) {
	modelFactory := s.modelFactory
	if modelFactory == nil {
		modelFactory = NewModelFactory()
	}
	ctx = permission.WithTenantID(ctx, tenantID)
	var err error
	if modelName == "" {
		_, err = modelFactory.ResolveDefaultInfo(ctx, entity.ModelTypeChat)
	} else {
		modelType := entity.ModelTypeChat
		if modelTypes, typeErr := modelFactory.ResolveModelType(ctx, modelName); typeErr == nil {
			for _, resolvedType := range modelTypes {
				if resolvedType.Has(entity.ModelTypeImage2Text) {
					modelType = entity.ModelTypeImage2Text
					break
				}
			}
		}
		_, err = modelFactory.ResolveInfo(ctx, modelType, modelName)
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// sseAnswerChunk has deterministic JSON field order matching Python's structure_answer output.
type sseAnswerChunk struct {
	Answer string `json:"answer"`
	// Reference is omitted from the JSON when the producer did not set one:
	// intermediate streaming deltas have nothing to cite yet, and only the
	// final event carries the citation payload (set explicitly by the
	// pipeline's Final branch). sseMarshalChunk leaves it nil in that case.
	Reference    map[string]interface{} `json:"reference,omitempty"`
	AudioBinary  interface{}            `json:"audio_binary"`
	Prompt       string                 `json:"prompt"`
	CreatedAt    float64                `json:"created_at"`
	Final        bool                   `json:"final"`
	ID           string                 `json:"id"`
	SessionID    string                 `json:"session_id"`
	ChatID       string                 `json:"chat_id,omitempty"`
	StartToThink bool                   `json:"start_to_think,omitempty"`
	EndToThink   bool                   `json:"end_to_think,omitempty"`
	ThinkEvent   interface{}            `json:"think_event,omitempty"`
	// What the turn cost. Only the final event carries it: a delta is partial
	// and would need merging, and a zero total would render as "0 tokens",
	// which reads as a measurement rather than an absence.
	Usage     *TurnUsage `json:"usage,omitempty"`
	ElapsedMs float64    `json:"elapsed_ms,omitempty"`
	// Agentic turn accounting (modes 5 and 8). The final DeltaResult carries
	// these, but this struct is hand-written: a field the producer sets and
	// this does not copy is silently dropped from the STREAM, even though the
	// non-stream path returns the map untouched.
	ElapsedSeconds      float64        `json:"elapsed_seconds,omitempty"`
	ToolCallCounts      map[string]int `json:"tool_call_counts,omitempty"`
	ToolCallErrors      map[string]int `json:"tool_call_errors,omitempty"`
	ToolErrorSamples    interface{}    `json:"tool_error_samples,omitempty"`
	RetrievedDocIDs     []string       `json:"retrieved_docids,omitempty"`
	ServedDocIDs        []string       `json:"served_docids,omitempty"`
	DeepReadChunks      int            `json:"deep_read_chunks,omitempty"`
	ShallowReadChunks   int            `json:"shallow_read_chunks,omitempty"`
	DeepReadChunkIDs    []string       `json:"deep_read_chunk_ids,omitempty"`
	ShallowReadChunkIDs []string       `json:"shallow_read_chunk_ids,omitempty"`
	// Compactions counts the context compactions an agentic engine performed this turn
	// (mode 8 only). The struct is hand-written, so a producer field not copied in
	// sseMarshalChunk is silently dropped from the stream.
	Compactions int `json:"compactions,omitempty"`
}

// sseWrapper wraps the SSE response with deterministic field order:
//
//	{"code": 0, "message": "success", "data": ...}
type sseWrapper struct {
	Code    int         `json:"code"`
	Message string      `json:"message"`
	Data    interface{} `json:"data"`
}

// marshalJSONWithSpaces marshals v to JSON and adds spaces after ':' and ','
// to match Python's json.dumps format.
func marshalJSONWithSpaces(v interface{}) string {
	data, err := json.Marshal(v)
	if err != nil {
		return "{}"
	}
	return addJSONSpacesOutsideStrings(data)
}

func addJSONSpacesOutsideStrings(data []byte) string {
	var b strings.Builder
	b.Grow(len(data) + 16)
	inString := false
	escaped := false
	for _, c := range data {
		b.WriteByte(c)
		if escaped {
			escaped = false
			continue
		}
		if inString && c == '\\' {
			escaped = true
			continue
		}
		if c == '"' {
			inString = !inString
			continue
		}
		if !inString && (c == ':' || c == ',') {
			b.WriteByte(' ')
		}
	}
	return b.String()
}

// sanitizeJSONFloats recursively replaces NaN/Infinity with nil.
// Matches Python's _sanitize_json_floats in chat_api.py.
func sanitizeJSONFloats(v interface{}) interface{} {
	switch val := v.(type) {
	case float64:
		if math.IsNaN(val) || math.IsInf(val, 0) {
			return nil
		}
		return val
	case float32:
		if math.IsNaN(float64(val)) || math.IsInf(float64(val), 0) {
			return nil
		}
		return val
	case map[string]interface{}:
		out := make(map[string]interface{}, len(val))
		for k, vv := range val {
			out[k] = sanitizeJSONFloats(vv)
		}
		return out
	case []interface{}:
		out := make([]interface{}, len(val))
		for i, vv := range val {
			out[i] = sanitizeJSONFloats(vv)
		}
		return out
	case []map[string]interface{}:
		out := make([]map[string]interface{}, len(val))
		for i, item := range val {
			sanitized, _ := sanitizeJSONFloats(item).(map[string]interface{})
			out[i] = sanitized
		}
		return out
	default:
		return v
	}
}

// sseMarshalChunk converts an answer map to the ordered sseAnswerChunk struct
// and marshals it with Python-compatible JSON formatting (spaces, field order).
func sseMarshalChunk(ans map[string]interface{}, chatID string) string {
	// Reference is emitted only when the producer set one: the agentic delta
	// branch deletes the key so intermediate chunks stay reference-free, and
	// silently re-adding an empty `{"chunks": []}` here would undo that —
	// every thinking chunk would carry a citation payload it cannot back.
	ref := map[string]interface{}{"chunks": []interface{}{}}
	if raw, hasRef := ans["reference"]; hasRef {
		if m, ok := raw.(map[string]interface{}); ok && m != nil {
			ref = m
		}
	} else {
		ref = nil // key absent → omit from the JSON entirely (omitempty)
	}
	answer, _ := ans["answer"].(string)
	prompt, _ := ans["prompt"].(string)
	id, _ := ans["id"].(string)
	sessionID, _ := ans["session_id"].(string)
	createdAt, _ := ans["created_at"].(float64)
	final, _ := ans["final"].(bool)

	startToThink, _ := ans["start_to_think"].(bool)
	endToThink, _ := ans["end_to_think"].(bool)

	// These two are built from the map rather than from a struct field, so a
	// value that is absent stays absent.
	var usage *TurnUsage
	if u, ok := ans["usage"].(*TurnUsage); ok {
		usage = u
	}
	elapsedMs, _ := ans["elapsed_ms"].(float64)

	chunk := sseAnswerChunk{
		Answer:       answer,
		Usage:        usage,
		ElapsedMs:    elapsedMs,
		Reference:    ref,
		AudioBinary:  ans["audio_binary"],
		Prompt:       prompt,
		CreatedAt:    createdAt,
		Final:        final,
		ID:           id,
		SessionID:    sessionID,
		ChatID:       chatID,
		StartToThink: startToThink,
		EndToThink:   endToThink,
		ThinkEvent:   ans["think_event"],
	}
	if v, ok := ans["elapsed_seconds"].(float64); ok {
		chunk.ElapsedSeconds = v
	}
	chunk.ToolCallCounts, _ = ans["tool_call_counts"].(map[string]int)
	chunk.ToolCallErrors, _ = ans["tool_call_errors"].(map[string]int)
	chunk.ToolErrorSamples = ans["tool_error_samples"]
	chunk.RetrievedDocIDs, _ = ans["retrieved_docids"].([]string)
	chunk.ServedDocIDs, _ = ans["served_docids"].([]string)
	if v, ok := ans["deep_read_chunks"].(int); ok {
		chunk.DeepReadChunks = v
	}
	if v, ok := ans["shallow_read_chunks"].(int); ok {
		chunk.ShallowReadChunks = v
	}
	chunk.DeepReadChunkIDs, _ = ans["deep_read_chunk_ids"].([]string)
	chunk.ShallowReadChunkIDs, _ = ans["shallow_read_chunk_ids"].([]string)
	if v, ok := ans["compactions"].(int); ok {
		chunk.Compactions = v
	}
	wrapper := sseWrapper{Code: 0, Message: "success", Data: chunk}
	return marshalJSONWithSpaces(wrapper)
}

// attachTurnCost copies a turn's cost onto an SSE payload.
//
// The payload is assembled field by field rather than marshalled from
// AsyncChatResult, so a field added to the result does not reach the wire on its
// own — it has to be copied here. Only the final event carries it; the deltas
// are partial and would each need merging.
func attachTurnCost(payload map[string]interface{}, result AsyncChatResult) {
	if payload == nil {
		return
	}
	if result.Usage != nil {
		payload["usage"] = result.Usage
	}
	if result.ElapsedMs > 0 {
		payload["elapsed_ms"] = result.ElapsedMs
	}
}

func (s *ChatSessionService) structureAnswer(session *entity.ChatSession, answer string, messageID, conversationID string, reference []interface{}) map[string]interface{} {
	// Match Python's structure_answer output:
	// {"answer", "reference": {"chunks": [...]}, "audio_binary": null, "prompt": "",
	//  "created_at": ..., "final": false, "id": "...", "session_id": "..."}
	refMap := map[string]interface{}{
		"chunks":   []interface{}{},
		"doc_aggs": []interface{}{},
	}
	if len(reference) > 0 {
		if latest, ok := reference[len(reference)-1].(map[string]interface{}); ok && latest != nil {
			refMap = latest
			if _, ok := refMap["chunks"]; !ok {
				refMap["chunks"] = []interface{}{}
			}
		}
	}
	return map[string]interface{}{
		"answer":       answer,
		"reference":    refMap,
		"audio_binary": nil,
		"prompt":       "",
		"created_at":   float64(time.Now().UnixNano()) / 1e9,
		"final":        false,
		"id":           messageID,
		"session_id":   conversationID,
	}
}

func (s *ChatSessionService) updateSessionMessages(ctx context.Context, session *entity.ChatSession, messages []map[string]interface{}, reference []interface{}) {
	if len(messages) == 0 || stringValue(messages[len(messages)-1]["role"]) != "assistant" {
		return
	}
	message := messages[len(messages)-1]
	if len(reference) > 0 {
		message["reference"] = reference[len(reference)-1]
	}
	messagesJSON, err := json.Marshal(messages)
	if err != nil {
		common.Warn("updateSessionMessages: failed to marshal messages", zap.Error(err))
		return
	}
	updates := map[string]interface{}{"history_update": dao.ConversationHistoryUpdate{Message: message, QuestionID: stringValue(message["id"])}}
	if err := s.chatSessionDAO.UpdateByID(ctx, dao.DB, session.ID, updates); err != nil {
		common.Warn("updateSessionMessages: DAO update failed", zap.Error(err))
		return
	}
	session.Message = messagesJSON
}

// structureAnswerWithConv structures the answer with conversation update (like Python's structure_answer)
func (s *ChatSessionService) structureAnswerWithConv(session *entity.ChatSession, ans map[string]interface{}, messageID, conversationID string, reference []interface{}) map[string]interface{} {
	// Extract reference from answer
	ref, _ := ans["reference"].(map[string]interface{})
	if ref == nil {
		ref = map[string]interface{}{
			"chunks":   []map[string]interface{}{},
			"doc_aggs": []interface{}{},
		}
		ans["reference"] = ref
	}

	// Format chunks
	chunkList := s.chunksFormat(ref)
	ref["chunks"] = chunkList

	// Add message ID and session ID
	ans["id"] = messageID
	ans["session_id"] = conversationID

	// Update session message
	content, _ := ans["answer"].(string)
	if ans["start_to_think"] != nil {
		content = "<think>"
	} else if ans["end_to_think"] != nil {
		content = "</think>"
	}

	// Parse existing messages. Keep backward compatibility with wrapped legacy rows.
	messages := parseMessages(session.Message)

	// Update or append assistant message
	if len(messages) == 0 || s.getLastRole(messages) != "assistant" {
		messages = append(messages, map[string]interface{}{
			"role":       "assistant",
			"content":    content,
			"created_at": float64(time.Now().UnixNano()) / 1e9,
			"id":         messageID,
		})
	} else {
		lastIdx := len(messages) - 1
		lastMsg := messages[lastIdx]
		if ans["final"] == true && ans["answer"] != nil {
			lastMsg["content"] = ans["answer"]
		} else {
			existing, _ := lastMsg["content"].(string)
			lastMsg["content"] = existing + content
		}
		lastMsg["created_at"] = float64(time.Now().UnixNano()) / 1e9
		lastMsg["id"] = messageID
		messages[lastIdx] = lastMsg
	}
	if prompt, _ := ans["prompt"].(string); prompt != "" {
		messages[len(messages)-1]["prompt"] = prompt
	}
	for _, key := range []string{"usage", "elapsed_ms"} {
		if value, ok := ans[key]; ok {
			messages[len(messages)-1][key] = value
		}
	}

	session.Message, _ = json.Marshal(messages)

	// Update reference
	if len(reference) > 0 {
		reference[len(reference)-1] = ref
	}

	return ans
}

// getLastRole gets the role of the last message
func (s *ChatSessionService) getLastRole(messages []map[string]interface{}) string {
	if len(messages) == 0 {
		return ""
	}
	role, _ := messages[len(messages)-1]["role"].(string)
	return role
}

// chunksFormat normalizes chunk fields to a canonical schema (matching
// formatChunks in openai_chat.go and Python's chunks_format), returning
// []map[string]interface{} for JSON serialization.
func (s *ChatSessionService) chunksFormat(reference map[string]interface{}) []map[string]interface{} {
	raw, ok := reference["chunks"].([]map[string]interface{})
	if !ok {
		// Coerce []interface{} → []map[string]interface{}
		if ifaces, ok2 := reference["chunks"].([]interface{}); ok2 {
			raw = make([]map[string]interface{}, 0, len(ifaces))
			for _, item := range ifaces {
				if m, ok3 := item.(map[string]interface{}); ok3 {
					raw = append(raw, m)
				}
			}
		}
	}
	if len(raw) == 0 {
		return []map[string]interface{}{}
	}
	out := make([]map[string]interface{}, 0, len(raw))
	for _, chunk := range raw {
		out = append(out, map[string]interface{}{
			"id":                getValue(chunk, "chunk_id", "id"),
			"content":           getValue(chunk, "content", "content_with_weight"),
			"document_id":       getValue(chunk, "doc_id", "document_id"),
			"document_name":     getValue(chunk, "docnm_kwd", "document_name"),
			"dataset_id":        getValue(chunk, "kb_id", "dataset_id"),
			"image_id":          getValue(chunk, "image_id", "img_id"),
			"positions":         getValue(chunk, "positions", "position_int"),
			"url":               chunk["url"],
			"similarity":        sanitizeJSONFloats(chunk["similarity"]),
			"vector_similarity": sanitizeJSONFloats(chunk["vector_similarity"]),
			"term_similarity":   sanitizeJSONFloats(chunk["term_similarity"]),
			"row_id":            chunk["row_id"],
			"doc_type":          getValue(chunk, "doc_type_kwd", "doc_type"),
			"document_metadata": chunk["document_metadata"],
		})
	}
	return out
}

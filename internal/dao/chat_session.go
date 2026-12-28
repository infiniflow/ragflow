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

package dao

import (
	"context"
	"errors"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"ragflow/internal/common"
	"ragflow/internal/entity"
)

// ChatSessionDAO chat session data access object
type ChatSessionDAO struct{}

type ListAgentSessionsParams struct {
	AgentID        string
	Page           int
	PageSize       int
	OrderBy        string
	Desc           bool
	SessionID      string
	UserID         string
	TenantID       string
	NoHistory      bool
	HistoryOptions entity.ConversationHistoryOptions
	Keywords       string
	FromDate       *time.Time
	ToDate         *time.Time
	ExpUserID      string
}

// NewChatSessionDAO create chat session DAO
func NewChatSessionDAO() *ChatSessionDAO {
	return &ChatSessionDAO{}
}

// GetByID gets chat session by ID
func (dao *ChatSessionDAO) GetByID(ctx context.Context, db *gorm.DB, id string, options ...entity.ConversationHistoryOptions) (*entity.ChatSession, error) {
	historyOptions := entity.ConversationHistoryOptions{}
	if len(options) > 0 {
		historyOptions = options[0]
	}
	var conv entity.ChatSession
	err := db.WithContext(ctx).Session(&gorm.Session{QueryFields: true}).Take(&conv, "id = ?", id).Error
	if err != nil {
		return nil, err
	}
	if err = hydrateChatSessions(ctx, db, []*entity.ChatSession{&conv}, historyOptions); err != nil {
		return nil, err
	}
	return &conv, nil
}

// GetBySessionIDAndChatID gets a chat session by session ID and chat ID.
func (dao *ChatSessionDAO) GetBySessionIDAndChatID(ctx context.Context, db *gorm.DB, sessionID, chatID string, options ...entity.ConversationHistoryOptions) (*entity.ChatSession, error) {
	historyOptions := entity.ConversationHistoryOptions{}
	if len(options) > 0 {
		historyOptions = options[0]
	}
	var conv entity.ChatSession
	err := db.WithContext(ctx).Session(&gorm.Session{QueryFields: true}).Where("id = ? AND dialog_id = ?", sessionID, chatID).First(&conv).Error
	if err != nil {
		return nil, err
	}
	if err = hydrateChatSessions(ctx, db, []*entity.ChatSession{&conv}, historyOptions); err != nil {
		return nil, err
	}
	return &conv, nil
}

// Create creates a new chat session
func (dao *ChatSessionDAO) Create(ctx context.Context, db *gorm.DB, conv *entity.ChatSession) error {
	return db.WithContext(ctx).Create(conv).Error
}

// UpdateByID updates a chat session by ID
func (dao *ChatSessionDAO) UpdateByID(ctx context.Context, db *gorm.DB, id string, updates map[string]interface{}) error {
	if updates == nil {
		updates = make(map[string]interface{})
	}

	historyUpdate, targeted := updates["history_update"].(ConversationHistoryUpdate)
	delete(updates, "history_update")
	for key := range updates {
		switch key {
		case "message", "Message", "messages", "Messages", "reference", "Reference":
			return errors.New("does not support")
		}
	}

	now := time.Now().Local()
	updates["update_time"] = now.UnixMilli()
	updates["update_date"] = now.Truncate(time.Second)

	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		result := tx.Session(&gorm.Session{SkipHooks: true}).Model(&entity.ChatSession{}).Where("id = ?", id).Updates(updates)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			var count int64
			if err := tx.Model(&entity.ChatSession{}).Where("id = ?", id).Count(&count).Error; err != nil {
				return err
			}
			if count == 0 {
				return gorm.ErrRecordNotFound
			}
		}
		if targeted {
			return updateConversationHistory(ctx, tx, conversationMessageTable, id, historyUpdate)
		}
		return nil
	})
}

// DeleteByID deletes a chat session by ID (hard delete)
func (dao *ChatSessionDAO) DeleteByID(ctx context.Context, db *gorm.DB, id string) error {
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var parent entity.ChatSession
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id").Where("id = ?", id).Take(&parent).Error; err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if err := deleteHistory(ctx, tx, []string{conversationMessageTable}, []string{id}); err != nil {
			return err
		}
		if err := DeleteChatTurns(tx, []string{id}); err != nil {
			return err
		}
		return tx.Where("id = ?", id).Delete(&entity.ChatSession{}).Error
	})
}

// ListByResourceIDs lists sessions for a chat, optionally restricted to sessionIDs.
func (dao *ChatSessionDAO) ListByResourceIDs(ctx context.Context, db *gorm.DB, chatID string, sessionIDs []string, sessionID, name, sessionUserID string, terms []OrderTerm, page, pageSize int, options ...entity.ConversationHistoryOptions) ([]*entity.ChatSession, int64, error) {
	if sessionIDs != nil && len(sessionIDs) == 0 {
		return []*entity.ChatSession{}, 0, nil
	}
	var chatSessions []*entity.ChatSession
	query := db.WithContext(ctx).Session(&gorm.Session{QueryFields: true}).Model(&entity.ChatSession{}).Where("dialog_id = ?", chatID)
	if sessionIDs != nil {
		query = query.Where("id IN ?", sessionIDs)
	}
	if sessionID != "" {
		query = query.Where("id = ?", sessionID)
	}
	if name != "" {
		query = query.Where("name = ?", name)
	}
	if sessionUserID != "" {
		query = query.Where("user_id = ?", sessionUserID)
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	if pageSize == 0 {
		return []*entity.ChatSession{}, total, nil
	}
	query = query.Order(chatSessionOrderClause(terms)).Order("id DESC")
	if pageSize > 0 {
		if page < 1 {
			page = common.DefaultPage
		}
		query = query.Offset((page - 1) * pageSize).Limit(pageSize)
	}
	err := query.Find(&chatSessions).Error
	if err != nil {
		return nil, 0, err
	}
	historyOptions := entity.ConversationHistoryOptions{}
	if len(options) > 0 {
		historyOptions = options[0]
	}
	if !historyOptions.NoHistory {
		if err = hydrateChatSessions(ctx, db, chatSessions, historyOptions); err != nil {
			return nil, 0, err
		}
	}
	return chatSessions, total, nil
}

// GetDialogByID gets dialog by ID
func (dao *ChatSessionDAO) GetDialogByID(ctx context.Context, db *gorm.DB, chatID string) (*entity.Chat, error) {
	var dialog entity.Chat
	err := db.WithContext(ctx).Where("id = ? AND status = ?", chatID, common.StatusDialogValid).First(&dialog).Error
	if err != nil {
		return nil, err
	}
	return &dialog, nil
}

// DeleteByDialogIDs deletes chat sessions by dialog IDs (hard delete)
func (dao *ChatSessionDAO) DeleteByDialogIDs(ctx context.Context, db *gorm.DB, dialogIDs []string) (int64, error) {
	if len(dialogIDs) == 0 {
		return 0, nil
	}
	var rowsAffected int64
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var ids []string
		if err := tx.Model(&entity.ChatSession{}).Clauses(clause.Locking{Strength: "UPDATE"}).Where("dialog_id IN ?", dialogIDs).Order("id").Pluck("id", &ids).Error; err != nil {
			return err
		}
		if err := deleteHistory(ctx, tx, []string{conversationMessageTable}, ids); err != nil {
			return err
		}
		if err := DeleteChatTurns(tx, ids); err != nil {
			return err
		}
		result := tx.Unscoped().Where("id IN ?", ids).Delete(&entity.ChatSession{})
		rowsAffected = result.RowsAffected
		return result.Error
	})
	return rowsAffected, err
}

func (dao *ChatSessionDAO) ListAgentSessionNames(ctx context.Context, db *gorm.DB, agentID, expUserID string, page, pageSize int) (int64, []map[string]interface{}, error) {
	query := db.WithContext(ctx).Model(&entity.API4Conversation{}).Where("dialog_id = ? AND exp_user_id = ?", agentID, expUserID)
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return 0, nil, err
	}

	if page <= 0 {
		page = common.DefaultPage
	}
	if pageSize <= 0 {
		pageSize = common.DefaultPageSize
	}

	var rows []map[string]interface{}
	err := query.
		Select("id", "name", "source").
		Order("create_date DESC, id DESC").
		Offset((page - 1) * pageSize).
		Limit(pageSize).
		Find(&rows).Error
	return total, rows, err
}

func normalizeAgentSessionOrderBy(orderBy string) string {
	switch orderBy {
	case "id":
		return "id"
	case "name":
		return "name"
	case "create_time":
		return "create_time"
	case "create_date":
		return "create_date"
	case "update_time":
		return "update_time"
	case "update_date":
		return "update_date"
	case "tokens":
		return "tokens"
	case "duration":
		return "duration"
	case "round":
		return "round"
	case "thumb_up":
		return "thumb_up"
	default:
		return "update_time"
	}
}

func (dao *ChatSessionDAO) ListAgentSessions(ctx context.Context, db *gorm.DB, params ListAgentSessionsParams) (int64, []*entity.API4Conversation, error) {
	query := db.WithContext(ctx).Model(&entity.API4Conversation{}).Omit("runtime_state").Where("dialog_id = ?", params.AgentID)

	if params.SessionID != "" {
		query = query.Where("id = ?", params.SessionID)
	}

	if params.UserID != "" {
		query = query.Where("user_id = ?", params.UserID)
	}

	if params.Keywords != "" {
		keywords := strings.ToLower(params.Keywords)
		keywordPattern := "%" + keywords + "%"
		query = query.Where("(LOWER(id) LIKE ? OR LOWER(name) LIKE ?)", keywordPattern, keywordPattern)
	}

	dateColumn := "create_date"
	if strings.HasPrefix(params.OrderBy, "update_") {
		dateColumn = "update_date"
	}

	if params.FromDate != nil {
		query = query.Where(dateColumn+" >= ?", *params.FromDate)
	}

	if params.ToDate != nil {
		query = query.Where(dateColumn+" <= ?", *params.ToDate)
	}

	if params.ExpUserID != "" {
		query = query.Where("exp_user_id = ?", params.ExpUserID)
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return 0, nil, err
	}

	orderBy := normalizeAgentSessionOrderBy(params.OrderBy)
	if params.Desc {
		orderBy += " DESC"
	} else {
		orderBy += " ASC"
	}

	page := params.Page
	if page <= 0 {
		page = common.DefaultPage
	}

	pageSize := params.PageSize
	if pageSize <= 0 {
		pageSize = common.DefaultPageSize
	}

	var sessions []*entity.API4Conversation
	err := query.
		Order(orderBy).
		Offset((page - 1) * pageSize).
		Limit(pageSize).
		Find(&sessions).Error
	if err != nil {
		return 0, nil, err
	}
	if !params.NoHistory {
		if err = hydrateAPIConversations(ctx, db, sessions, params.HistoryOptions); err != nil {
			return 0, nil, err
		}
	}

	return total, sessions, nil
}

// SetChatSessionTitle preserves manual renames and the conversation's sort order.
func SetChatSessionTitle(ctx context.Context, db *gorm.DB, session *entity.ChatSession, turnID, title string) (bool, error) {
	query := db.WithContext(ctx).Model(&entity.ChatSession{}).Where("id = ? AND dialog_id = ? AND user_id = ?", session.ID, session.DialogID, *session.UserID)
	if db.Dialector.Name() == "mysql" {
		query = query.Where("CAST(name AS BINARY) = ?", *session.Name)
	} else {
		query = query.Where("name = ?", *session.Name)
	}
	// The user can delete the source pair while the model is running.
	source := db.Model(&entity.ChatTurn{}).Select("1").
		Where("id = ? AND session_id = ? AND saved = ?", turnID, session.ID, true)
	result := query.Where("EXISTS (?)", source).UpdateColumn("name", title)
	return result.RowsAffected > 0, result.Error
}

// RecentChatText excludes files, prompts, references and turn views.
func RecentChatText(ctx context.Context, db *gorm.DB, turn *entity.ChatTurn, limit int) ([]entity.ConversationMessage, error) {
	var rows []entity.ConversationMessage
	// A deleted exchange can be replaced at the same position with the same message ID.
	source := db.Model(&entity.ChatTurn{}).Select("1").
		Where("id = ? AND session_id = ? AND position = ? AND message_id = ?", turn.ID, turn.SessionID, turn.Position, turn.MessageID).
		Where("saved = ? AND phase = ? AND active_session IS NULL", true, "completed")
	err := db.WithContext(ctx).Select("position", "message_id", "role", "content", "content_type", "status", "metadata").
		Where("conversation_id = ? AND EXISTS (?)", turn.SessionID, source).Order("position DESC").Limit(limit).Find(&rows).Error
	return rows, err
}

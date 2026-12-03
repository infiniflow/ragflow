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
	"ragflow/internal/entity"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// API4ConversationDAO API for conversation data access object
type API4ConversationDAO struct{}

// NewAPI4ConversationDAO create API4Conversation DAO
func NewAPI4ConversationDAO() *API4ConversationDAO {
	return &API4ConversationDAO{}
}

// ConversationStatsRow is one daily aggregate row for api_4_conversation.
type ConversationStatsRow struct {
	Dt       string  `gorm:"column:dt"`
	PV       int64   `gorm:"column:pv"`
	UV       int64   `gorm:"column:uv"`
	Tokens   float64 `gorm:"column:tokens"`
	Duration float64 `gorm:"column:duration"`
	Round    float64 `gorm:"column:round"`
	ThumbUp  int64   `gorm:"column:thumb_up"`
}

// Create inserts a new api_4_conversation row. The caller is responsible
// for setting ID, DialogID, UserID and the BaseModel time fields; the
// DAO does not assign defaults because callers own session IDs and timestamps.
func (dao *API4ConversationDAO) Create(ctx context.Context, db *gorm.DB, conv *entity.API4Conversation) error {
	if conv == nil {
		return errors.New("api4 conversation: nil row")
	}
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if conv.AgentVersionID != nil {
			version, err := lockAgentVersion(ctx, tx, *conv.AgentVersionID)
			if err != nil {
				return err
			}
			if version.UserCanvasID != conv.DialogID {
				return ErrUserCanvasVersionNotFound
			}
		}
		if err := tx.Create(conv).Error; err != nil {
			return err
		}
		return createHistory(ctx, tx, apiConversationMessageTable, "message", conv.ID, conv.Message)
	})
}

// UpdateHistory locks the parent before writing only the addressed child rows.
func (dao *API4ConversationDAO) UpdateHistory(ctx context.Context, db *gorm.DB, sessionID, agentID, userID string, updates map[string]interface{}, history ConversationHistoryUpdate) error {
	if updates == nil {
		updates = make(map[string]interface{})
	}
	for key := range updates {
		switch key {
		case "message", "Message", "messages", "Messages", "reference", "Reference":
			return errors.New("does not support")
		}
	}
	now := time.Now().Local()
	updates["update_time"], updates["update_date"] = now.UnixMilli(), now.Truncate(time.Second)
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		query := tx.Session(&gorm.Session{SkipHooks: true}).Model(&entity.API4Conversation{}).Where("id = ? AND dialog_id = ? AND user_id = ?", sessionID, agentID, userID)
		var parent entity.API4Conversation
		if err := query.Session(&gorm.Session{}).Clauses(clause.Locking{Strength: "UPDATE"}).Select("id").Take(&parent).Error; err != nil {
			return err
		}
		if err := query.Updates(updates).Error; err != nil {
			return err
		}
		return updateConversationHistory(ctx, tx, apiConversationMessageTable, sessionID, history)
	})
}

// Stats returns daily conversation aggregates for a tenant.
func (dao *API4ConversationDAO) Stats(ctx context.Context, db *gorm.DB, tenantID, fromDate, toDate string, source *string) ([]ConversationStatsRow, error) {
	var rows []ConversationStatsRow
	// Same shape as the MySQL expression; SQLite has no DATE_FORMAT, and the
	// 'localtime' modifier keeps a stored offset from being folded to UTC.
	dateExpr := "DATE_FORMAT(a.create_date, '%Y-%m-%d 00:00:00')"
	if db.Dialector.Name() == "sqlite" {
		dateExpr = "strftime('%Y-%m-%d 00:00:00', a.create_date, 'localtime')"
	}
	filter := func(table string) *gorm.DB {
		return db.WithContext(ctx).Table(table).
			Joins("JOIN dialog AS d ON a.dialog_id = d.id AND d.tenant_id = ?", tenantID).
			Where("a.create_date >= ? AND a.create_date <= ?", fromDate, toDate)
	}
	apiSessions := filter("api_4_conversation AS a").Select("a.id, a.user_id, a.create_date, a.tokens, a.duration, a.round, a.thumb_up")
	var sessions *gorm.DB
	if source == nil {
		embedSessions := filter("conversation AS a").
			Select("a.id, a.user_id, a.create_date, 0 AS tokens, 0 AS duration, 0 AS round, 0 AS thumb_up").
			Where("a.source = ?", entity.ChatSessionSourceEmbedWeb)
		sessions = db.Raw("? UNION ALL ?", apiSessions.Where("a.source IS NULL"), embedSessions)
	} else {
		sessions = apiSessions.Where("a.source = ?", *source)
	}

	err := db.WithContext(ctx).Table("(?) AS a", sessions).Select(dateExpr + ` AS dt,
			COUNT(a.id) AS pv,
			COUNT(DISTINCT a.user_id) AS uv,
			COALESCE(SUM(a.tokens), 0) AS tokens,
			COALESCE(SUM(a.duration), 0) AS duration,
			COALESCE(AVG(a.round), 0) AS round,
			COALESCE(SUM(a.thumb_up), 0) AS thumb_up
		`).Group(dateExpr).
		Order(dateExpr).
		Scan(&rows).Error
	return rows, err
}

func (dao *API4ConversationDAO) GetBySessionID(ctx context.Context, db *gorm.DB, sessionID, agentID string, options ...ConversationHistoryOptions) (*entity.API4Conversation, error) {
	historyOptions := ConversationHistoryOptions{}
	if len(options) > 0 {
		historyOptions = options[0]
	}
	result, err := dao.GetMetadataBySessionID(ctx, db, sessionID, agentID)
	if err != nil || result == nil {
		return result, err
	}
	if err := hydrateAPIConversations(ctx, db, []*entity.API4Conversation{result}, historyOptions); err != nil {
		return nil, err
	}
	return result, nil
}

// GetMetadataBySessionID loads session metadata without the runtime state or transcript.
func (dao *API4ConversationDAO) GetMetadataBySessionID(ctx context.Context, db *gorm.DB, sessionID, agentID string) (*entity.API4Conversation, error) {
	return dao.getSession(ctx, db.Omit("runtime_state"), sessionID, agentID)
}

// GetRunSession loads the metadata and state needed to continue a run.
func (dao *API4ConversationDAO) GetRunSession(ctx context.Context, db *gorm.DB, sessionID, agentID string) (*entity.API4Conversation, error) {
	return dao.getSession(ctx, db, sessionID, agentID)
}

func (dao *API4ConversationDAO) PinVersion(ctx context.Context, db *gorm.DB, sessionID, agentID, versionID string) error {
	result := db.WithContext(ctx).Model(&entity.API4Conversation{}).
		Where("id = ? AND dialog_id = ? AND agent_version_id IS NULL", sessionID, agentID).
		UpdateColumn("agent_version_id", versionID)
	if result.Error == nil && result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return result.Error
}

func (dao *API4ConversationDAO) getSession(ctx context.Context, db *gorm.DB, sessionID, agentID string) (*entity.API4Conversation, error) {
	var result entity.API4Conversation
	tx := db.WithContext(ctx).Session(&gorm.Session{QueryFields: true}).Where("id = ? AND dialog_id = ?", sessionID, agentID).Find(&result)
	if tx.Error != nil {
		return nil, tx.Error
	}
	if tx.RowsAffected == 0 {
		return nil, nil
	}
	return &result, nil
}

// GetByID returns a conversation without requiring the caller to know its
// agent. It is used when the session itself is the authorization resource.
func (dao *API4ConversationDAO) GetByID(ctx context.Context, db *gorm.DB, id string, options ...ConversationHistoryOptions) (*entity.API4Conversation, error) {
	historyOptions := ConversationHistoryOptions{}
	if len(options) > 0 {
		historyOptions = options[0]
	}
	var result entity.API4Conversation
	tx := db.WithContext(ctx).Session(&gorm.Session{QueryFields: true}).Take(&result, "id = ?", id)
	if tx.Error != nil {
		if errors.Is(tx.Error, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, tx.Error
	}
	if err := hydrateAPIConversations(ctx, db, []*entity.API4Conversation{&result}, historyOptions); err != nil {
		return nil, err
	}
	return &result, nil
}

// ListIDsByAgentID lists conversation IDs for one agent.
func (dao *API4ConversationDAO) ListIDsByAgentID(ctx context.Context, db *gorm.DB, agentID string) ([]string, error) {
	var ids []string
	err := db.WithContext(ctx).Model(&entity.API4Conversation{}).Where("dialog_id = ?", agentID).Pluck("id", &ids).Error
	return ids, err
}

// ListIDsByAgentIDAndUserID lists one user's conversation IDs for an agent.
func (dao *API4ConversationDAO) ListIDsByAgentIDAndUserID(ctx context.Context, db *gorm.DB, agentID, userID string) ([]string, error) {
	var ids []string
	err := db.WithContext(ctx).Model(&entity.API4Conversation{}).
		Where("dialog_id = ? AND user_id = ?", agentID, userID).
		Pluck("id", &ids).Error
	return ids, err
}

// DeleteBySessionIDAndAgentID deletes API4Conversations by sessionID and agentID
func (dao *API4ConversationDAO) DeleteBySessionIDAndAgentID(ctx context.Context, db *gorm.DB, sessionID, agentID string) (int64, error) {
	var rowsAffected int64
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var ids []string
		if err := tx.Model(&entity.API4Conversation{}).Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ? AND dialog_id = ?", sessionID, agentID).Order("id").Pluck("id", &ids).Error; err != nil {
			return err
		}
		if err := deleteHistory(ctx, tx, []string{apiConversationMessageTable}, ids); err != nil {
			return err
		}
		result := tx.Where("id = ? AND dialog_id = ?", sessionID, agentID).Delete(&entity.API4Conversation{})
		rowsAffected = result.RowsAffected
		return result.Error
	})
	return rowsAffected, err
}

// DeleteByDialogIDs deletes API4Conversations by dialog IDs (hard delete)
func (dao *API4ConversationDAO) DeleteByDialogIDs(ctx context.Context, db *gorm.DB, dialogIDs []string) (int64, error) {
	if len(dialogIDs) == 0 {
		return 0, nil
	}
	var rowsAffected int64
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var ids []string
		if err := tx.Model(&entity.API4Conversation{}).Clauses(clause.Locking{Strength: "UPDATE"}).Where("dialog_id IN ?", dialogIDs).Order("id").Pluck("id", &ids).Error; err != nil {
			return err
		}
		if err := deleteHistory(ctx, tx, []string{apiConversationMessageTable}, ids); err != nil {
			return err
		}
		result := tx.Where("dialog_id IN ?", dialogIDs).Delete(&entity.API4Conversation{})
		rowsAffected = result.RowsAffected
		return result.Error
	})
	return rowsAffected, err
}

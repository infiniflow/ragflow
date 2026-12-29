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
	"encoding/json"

	"gorm.io/gorm"

	"ragflow/internal/entity"
)

const (
	conversationMessageTable    = "conversation_message"
	apiConversationMessageTable = "api_4_conversation_message"
	conversationHistoryIDColumn = "conversation_id"
)

// historyModel returns the typed row model for a history child table. History
// inserts must carry it: GORM's create callback calls result.LastInsertId()
// on every schema-less (Table+map) insert, which MySQL answers with a silent
// 0 but lib/pq — the Vastbase driver — rejects with "LastInsertId is not
// supported by this driver", failing writes that actually succeeded. With the
// model attached GORM sees the composite string primary key and skips the
// read-back entirely.
func historyModel(table string) interface{} {
	switch table {
	case conversationMessageTable:
		return &entity.ConversationMessage{}
	case apiConversationMessageTable:
		return &entity.API4ConversationMessage{}
	default:
		panic("unknown conversation history table: " + table)
	}
}

func messageValues(fields entity.ConversationMessageFields) map[string]interface{} {
	var reference interface{}
	if len(fields.Reference) > 0 {
		reference = string(fields.Reference)
	}
	return map[string]interface{}{
		"message_id": fields.MessageID, "role": fields.Role, "content": fields.Content, "content_type": fields.ContentType,
		"status": fields.Status, "thumb_up": fields.ThumbUp, "feedback": fields.Feedback, "created_at": fields.CreatedAt, "metadata": fields.Metadata,
		"prompt": fields.Prompt, "usage": fields.Usage, "elapsed_ms": fields.ElapsedMs, "reference": reference,
	}
}

// ReadConversationHistory fetches ordered typed rows using the requested SQL projection.
func ReadConversationHistory(ctx context.Context, db *gorm.DB, table string, conversationIDs []string, options entity.ConversationHistoryOptions) ([]entity.ConversationMessage, error) {
	result := []entity.ConversationMessage{}
	if len(conversationIDs) == 0 {
		return result, nil
	}
	query := db.WithContext(ctx).Session(&gorm.Session{QueryFields: true}).Table(table).Where("conversation_id IN ?", conversationIDs).Order("conversation_id, position")
	omitted := []string{"turn_view"}
	for column, include := range map[string]bool{
		"reference": options.IncludeReference, "prompt": options.IncludePrompt,
		"usage": options.IncludeUsage, "elapsed_ms": options.IncludeElapsedMs,
	} {
		if !include {
			omitted = append(omitted, column)
		}
	}
	if len(omitted) > 0 {
		query = query.Omit(omitted...)
	}
	var rows []entity.ConversationMessage
	if err := query.Find(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

// InsertConversationMessages inserts prepared rows using a typed model on all drivers.
func InsertConversationMessages(ctx context.Context, db *gorm.DB, table string, rows []entity.ConversationMessage) error {
	if len(rows) == 0 {
		return nil
	}
	values := make([]map[string]interface{}, 0, len(rows))
	for _, row := range rows {
		value := messageValues(row.ConversationMessageFields)
		value["conversation_id"], value["position"] = row.ConversationID, row.Position
		if row.TurnView != nil {
			value["turn_view"] = *row.TurnView
		}
		values = append(values, value)
	}
	return db.WithContext(ctx).Model(historyModel(table)).CreateInBatches(values, 100).Error
}

// FindConversationMessage locates one message by its identity and role.
func FindConversationMessage(ctx context.Context, db *gorm.DB, table, conversationID, messageID, role string, descending bool) (*entity.ConversationMessage, error) {
	query := db.WithContext(ctx).Table(table).Select("position", "metadata").Where("conversation_id = ? AND message_id = ? AND role = ?", conversationID, messageID, role)
	if descending {
		query = query.Order("position DESC")
	} else {
		query = query.Order("position")
	}
	var row entity.ConversationMessage
	err := query.Take(&row).Error
	return &row, err
}

// ConversationMessageAt reads one reserved position with its identity predicate.
func ConversationMessageAt(ctx context.Context, db *gorm.DB, table, conversationID, messageID, role string, position int) (*entity.ConversationMessage, error) {
	var row entity.ConversationMessage
	err := db.WithContext(ctx).Table(table).Select("position", "metadata").Where("conversation_id = ? AND message_id = ? AND role = ? AND position = ?", conversationID, messageID, role, position).Take(&row).Error
	return &row, err
}

// NextConversationMessagePosition reads the next question slot.
func NextConversationMessagePosition(ctx context.Context, db *gorm.DB, table, conversationID string) (int, error) {
	var position int
	err := db.WithContext(ctx).Table(table).Select("COALESCE(MAX(position), -2) + 2").Where("conversation_id = ?", conversationID).Scan(&position).Error
	return position, err
}

// UpdateConversationMessage writes only the addressed message position.
func UpdateConversationMessage(ctx context.Context, db *gorm.DB, table, conversationID, messageID, role string, position int, updates map[string]interface{}) error {
	return db.WithContext(ctx).Table(table).Where("conversation_id = ? AND message_id = ? AND role = ? AND position = ?", conversationID, messageID, role, position).Updates(updates).Error
}

// DeleteConversationMessages deletes only the addressed exchange positions.
func DeleteConversationMessages(ctx context.Context, db *gorm.DB, table, conversationID, messageID string, positions []int) error {
	return db.WithContext(ctx).Table(table).Where("conversation_id = ? AND message_id = ? AND position IN ?", conversationID, messageID, positions).Delete(map[string]interface{}{}).Error
}

// loadHistory excludes answer details unless the caller needs them for display.
func loadHistory(ctx context.Context, db *gorm.DB, table string, ids []string, options entity.ConversationHistoryOptions) (map[string]json.RawMessage, error) {
	rows, err := ReadConversationHistory(ctx, db, table, ids, options)
	if err != nil {
		return nil, err
	}
	return entity.AssembleConversationHistory(ids, rows, options)
}

func hydrateChatSessions(ctx context.Context, db *gorm.DB, sessions []*entity.ChatSession, options entity.ConversationHistoryOptions) error {
	if options.NoHistory {
		return nil
	}
	ids := make([]string, 0, len(sessions))
	for _, session := range sessions {
		ids = append(ids, session.ID)
	}
	messages, err := loadHistory(ctx, db, conversationMessageTable, ids, options)
	if err != nil {
		return err
	}
	for _, session := range sessions {
		session.Message = messages[session.ID]
	}
	return nil
}

func hydrateAPIConversations(ctx context.Context, db *gorm.DB, sessions []*entity.API4Conversation, options entity.ConversationHistoryOptions) error {
	ids := make([]string, 0, len(sessions))
	for _, session := range sessions {
		ids = append(ids, session.ID)
	}
	messages, err := loadHistory(ctx, db, apiConversationMessageTable, ids, options)
	if err != nil {
		return err
	}
	for _, session := range sessions {
		session.Message = messages[session.ID]
	}
	return nil
}

func deleteHistory(ctx context.Context, db *gorm.DB, tables []string, conversationIDs []string) error {
	if len(conversationIDs) == 0 {
		return nil
	}
	for _, table := range tables {
		if err := db.WithContext(ctx).Table(table).Where(conversationHistoryIDColumn+" IN ?", conversationIDs).Delete(map[string]interface{}{}).Error; err != nil {
			return err
		}
	}
	return nil
}

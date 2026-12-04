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
	"errors"
	"fmt"

	"gorm.io/gorm"

	"ragflow/internal/entity"
)

// ConversationHistoryOptions selects message payloads needed by the caller.
// The zero value loads history without answer details.
type ConversationHistoryOptions struct {
	NoHistory        bool
	IncludeReference bool
	IncludePrompt    bool
	IncludeUsage     bool
	IncludeElapsedMs bool
}

type conversationHistoryRow struct {
	ConversationID string `gorm:"column:conversation_id"`
	Position       int    `gorm:"column:position"`
	Payload        string `gorm:"column:payload"`
	MessagePos     *int   `gorm:"column:message_position"`
}

// ConversationHistoryUpdate changes only the addressed turn, never synchronizing
// historical payloads. QuestionID places an answer in its question's reserved slot.
type ConversationHistoryUpdate struct {
	Message           map[string]interface{}
	QuestionID        string
	DeleteMessageID   string
	FeedbackMessageID string
	Feedback          map[string]interface{}
}

func updateConversationHistory(ctx context.Context, db *gorm.DB, messageTable, conversationID string, update ConversationHistoryUpdate) error {
	if update.DeleteMessageID != "" {
		var question entity.ConversationMessage
		query := db.WithContext(ctx).Table(messageTable).Where("conversation_id = ? AND message_id = ?", conversationID, update.DeleteMessageID)
		if err := query.Session(&gorm.Session{}).Select("position").Where("role = ?", "user").Order("position").Take(&question).Error; err != nil {
			return err
		}
		positions := []int{question.Position}
		var answer entity.ConversationMessage
		err := query.Session(&gorm.Session{}).Select("position").Where("role = ? AND position = ?", "assistant", question.Position+1).Take(&answer).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if err == nil {
			positions = append(positions, answer.Position)
		}
		return query.Where("position IN ?", positions).Delete(map[string]interface{}{}).Error
	}
	if update.FeedbackMessageID != "" {
		query := db.WithContext(ctx).Table(messageTable).Where("conversation_id = ? AND message_id = ? AND role = ?", conversationID, update.FeedbackMessageID, "assistant")
		var message entity.ConversationMessage
		if err := query.Session(&gorm.Session{}).Select("position", "metadata").Order("position").Take(&message).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
			return err
		}
		metadata := make(map[string]json.RawMessage)
		if message.Metadata != "" {
			if err := json.Unmarshal([]byte(message.Metadata), &metadata); err != nil {
				return err
			}
		}
		if metadata == nil {
			metadata = make(map[string]json.RawMessage)
		}
		delete(metadata, "thumbup")
		if feedback, ok := update.Feedback["feedback"]; ok {
			delete(metadata, "feedback")
			if _, isString := feedback.(string); feedback != nil && !isString {
				raw, err := json.Marshal(feedback)
				if err != nil {
					return err
				}
				metadata["feedback"] = raw
				update.Feedback["feedback"] = nil
			}
		}
		raw, err := json.Marshal(metadata)
		if err != nil {
			return err
		}
		update.Feedback["metadata"] = string(raw)
		return query.Where("position = ?", message.Position).Updates(update.Feedback).Error
	}
	if update.Message == nil {
		return nil
	}
	var fields entity.ConversationMessageFields
	if update.Message != nil {
		raw, err := json.Marshal(update.Message)
		if err != nil {
			return err
		}
		fields, err = entity.FlattenMessage(raw)
		if err != nil {
			return err
		}
	}
	position := 0
	if update.QuestionID != "" {
		var question entity.ConversationMessage
		if err := db.WithContext(ctx).Table(messageTable).Select("position").Where("conversation_id = ? AND message_id = ? AND role = ?", conversationID, update.QuestionID, "user").Order("position DESC").Take(&question).Error; err != nil {
			return err
		}
		position = question.Position + 1
	} else {
		var lastMessage int
		if err := db.WithContext(ctx).Table(messageTable).Select("COALESCE(MAX(position), -2)").Where("conversation_id = ?", conversationID).Scan(&lastMessage).Error; err != nil {
			return err
		}
		position = lastMessage + 2
	}
	if update.Message != nil {
		values := entity.MessageValues(fields)
		values["conversation_id"], values["position"] = conversationID, position
		// A reserved answer slot cannot overwrite a later question.
		if err := db.WithContext(ctx).Model(entity.HistoryModel(messageTable)).Create(values).Error; err != nil {
			return err
		}
	}
	return nil
}

func marshalMessage(fields entity.ConversationMessageFields, options ConversationHistoryOptions) (json.RawMessage, error) {
	metadata := make(map[string]json.RawMessage)
	if len(fields.Metadata) > 0 {
		if err := json.Unmarshal([]byte(fields.Metadata), &metadata); err != nil {
			return nil, err
		}
		if metadata == nil {
			metadata = make(map[string]json.RawMessage)
		}
	}
	raw, err := json.Marshal(fields)
	if err != nil {
		return nil, err
	}
	var values map[string]json.RawMessage
	if err := json.Unmarshal(raw, &values); err != nil {
		return nil, err
	}
	for key, value := range values {
		metadata[key] = value
	}
	if fields.Content != nil && fields.ContentType == "json" {
		metadata["content"] = json.RawMessage(*fields.Content)
	}
	for key, include := range map[string]bool{
		"reference": options.IncludeReference, "prompt": options.IncludePrompt,
		"usage": options.IncludeUsage, "elapsed_ms": options.IncludeElapsedMs,
	} {
		if !include {
			delete(metadata, key)
		}
	}
	return json.Marshal(metadata)
}

func createHistory(ctx context.Context, db *gorm.DB, table, kind, conversationID string, raw json.RawMessage) error {
	rows, err := entity.HistoryRows(kind, conversationID, raw)
	if err != nil {
		return err
	}
	if len(rows) == 0 {
		return nil
	}
	return db.WithContext(ctx).Model(entity.HistoryModel(table)).CreateInBatches(rows, 100).Error
}

// loadHistory excludes answer details unless the caller needs them for display.
func loadHistory(ctx context.Context, db *gorm.DB, table string, conversationIDs []string, options ConversationHistoryOptions) (map[string]json.RawMessage, error) {
	result := make(map[string]json.RawMessage, len(conversationIDs))
	if len(conversationIDs) == 0 {
		return result, nil
	}
	query := db.WithContext(ctx).Session(&gorm.Session{QueryFields: true}).Table(table).Where("conversation_id IN ?", conversationIDs).Order("conversation_id, position")
	var omitted []string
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
	itemsByConversation := make(map[string][]json.RawMessage, len(conversationIDs))
	for _, row := range rows {
		fields := row.ConversationMessageFields
		raw, err := marshalMessage(fields, options)
		if err != nil {
			return nil, fmt.Errorf("marshal message for conversation %s: %w", row.ConversationID, err)
		}
		itemsByConversation[row.ConversationID] = append(itemsByConversation[row.ConversationID], raw)
	}
	for _, id := range conversationIDs {
		items := itemsByConversation[id]
		if items == nil {
			items = []json.RawMessage{}
		}
		raw, err := json.Marshal(items)
		if err != nil {
			return nil, fmt.Errorf("marshal history for conversation %s: %w", id, err)
		}
		result[id] = raw
	}
	return result, nil
}

func hydrateChatSessions(ctx context.Context, db *gorm.DB, sessions []*entity.ChatSession, options ConversationHistoryOptions) error {
	ids := make([]string, 0, len(sessions))
	for _, session := range sessions {
		ids = append(ids, session.ID)
	}
	messages, err := loadHistory(ctx, db, entity.ConversationMessageTable, ids, options)
	if err != nil {
		return err
	}
	for _, session := range sessions {
		session.Message = messages[session.ID]
	}
	return nil
}

func hydrateAPIConversations(ctx context.Context, db *gorm.DB, sessions []*entity.API4Conversation, options ConversationHistoryOptions) error {
	ids := make([]string, 0, len(sessions))
	for _, session := range sessions {
		ids = append(ids, session.ID)
	}
	messages, err := loadHistory(ctx, db, entity.ApiConversationMessageTable, ids, options)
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
		if err := db.WithContext(ctx).Table(table).Where(entity.ConversationHistoryIDColumn+" IN ?", conversationIDs).Delete(map[string]interface{}{}).Error; err != nil {
			return err
		}
	}
	return nil
}

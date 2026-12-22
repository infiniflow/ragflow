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

// ConversationHistoryUpdate changes only the addressed turn, never synchronizing
// historical payloads. QuestionID places an answer in its question's reserved slot.
type ConversationHistoryUpdate struct {
	Turn     *entity.ChatTurn
	TurnView string
	// History receives the committed prefix inside the creation transaction.
	History           *json.RawMessage
	Replay            *map[string][]string
	CheckConfig       func(*gorm.DB, *entity.Chat) error
	Message           map[string]interface{}
	QuestionID        string
	DeleteMessageID   string
	FeedbackMessageID string
	Feedback          map[string]interface{}
}

func updateConversationHistory(ctx context.Context, db *gorm.DB, messageTable, conversationID string, update ConversationHistoryUpdate) error {
	if update.Turn != nil {
		if messageTable != conversationMessageTable || update.Turn.SessionID != conversationID {
			return errors.New("turn does not belong to the session")
		}
		if update.QuestionID != "" {
			return finishChatTurn(ctx, db, update)
		}
		if err := claimChatTurn(ctx, db, update); err != nil {
			return err
		}
	}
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
		if messageTable == conversationMessageTable && db.Migrator().HasTable(&entity.ChatTurn{}) {
			if err := deleteChatTurn(db, conversationID, question.Position); err != nil {
				return err
			}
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
		fields, err = entity.FlattenConversationMessage(raw)
		if err != nil {
			return err
		}
	}
	position := 0
	if update.Turn != nil {
		position = update.Turn.Position
	} else if update.QuestionID != "" {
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
		values := messageValues(fields)
		values["conversation_id"], values["position"] = conversationID, position
		// A reserved answer slot cannot overwrite a later question.
		if err := db.WithContext(ctx).Model(historyModel(messageTable)).Create(values).Error; err != nil {
			return err
		}
	}
	return nil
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

func createHistory(ctx context.Context, db *gorm.DB, table, conversationID string, raw json.RawMessage) error {
	rows, err := messageHistoryRows(conversationID, raw)
	if err != nil {
		return err
	}
	if len(rows) == 0 {
		return nil
	}
	return db.WithContext(ctx).Model(historyModel(table)).CreateInBatches(rows, 100).Error
}

// messageHistoryRows maps decoded messages to their SQL values.
func messageHistoryRows(conversationID string, raw json.RawMessage) ([]map[string]interface{}, error) {
	messages, err := entity.ParseConversationHistory(conversationID, raw)
	if err != nil {
		return nil, err
	}
	rows := make([]map[string]interface{}, 0, len(messages))
	for _, message := range messages {
		row := messageValues(message.ConversationMessageFields)
		row["conversation_id"], row["position"] = message.ConversationID, message.Position
		rows = append(rows, row)
	}
	return rows, nil
}

// loadHistory excludes answer details unless the caller needs them for display.
func loadHistory(ctx context.Context, db *gorm.DB, table string, conversationIDs []string, options entity.ConversationHistoryOptions) (map[string]json.RawMessage, error) {
	if len(conversationIDs) == 0 {
		return map[string]json.RawMessage{}, nil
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
	return entity.AssembleConversationHistory(conversationIDs, rows, options)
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

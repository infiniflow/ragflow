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
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"

	"ragflow/internal/dao"
	"ragflow/internal/entity"
)

const (
	conversationMessageTable    = "conversation_message"
	apiConversationMessageTable = "api_4_conversation_message"
)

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

func loadHistory(ctx context.Context, db *gorm.DB, table string, ids []string, options entity.ConversationHistoryOptions) (map[string]json.RawMessage, error) {
	rows, err := dao.ReadConversationHistory(ctx, db, table, ids, options)
	if err != nil {
		return nil, err
	}
	return assembleConversationHistory(ids, rows, options)
}

func createHistory(ctx context.Context, db *gorm.DB, table, id string, raw json.RawMessage) error {
	rows, err := entity.ParseConversationHistory(id, raw)
	if err != nil {
		return err
	}
	return dao.InsertConversationMessages(ctx, db, table, rows)
}

func updateConversationHistory(ctx context.Context, db *gorm.DB, table, id string, update ConversationHistoryUpdate) error {
	if update.Turn != nil {
		if table != conversationMessageTable || update.Turn.SessionID != id {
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
		question, err := dao.FindConversationMessage(ctx, db, table, id, update.DeleteMessageID, "user", false)
		if err != nil {
			return err
		}
		positions := []int{question.Position}
		answer, err := dao.ConversationMessageAt(ctx, db, table, id, update.DeleteMessageID, "assistant", question.Position+1)
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if err == nil {
			positions = append(positions, answer.Position)
		}
		if table == conversationMessageTable {
			if err := dao.DeleteChatTurn(db, id, question.Position); err != nil {
				return err
			}
		}
		return dao.DeleteConversationMessages(ctx, db, table, id, update.DeleteMessageID, positions)
	}
	if update.FeedbackMessageID != "" {
		message, err := dao.FindConversationMessage(ctx, db, table, id, update.FeedbackMessageID, "assistant", false)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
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
		return dao.UpdateConversationMessage(ctx, db, table, id, update.FeedbackMessageID, "assistant", message.Position, update.Feedback)
	}
	if update.Message == nil {
		return nil
	}
	raw, err := json.Marshal(update.Message)
	if err != nil {
		return err
	}
	fields, err := entity.FlattenConversationMessage(raw)
	if err != nil {
		return err
	}
	position := 0
	if update.Turn != nil {
		position = update.Turn.Position
	} else if update.QuestionID != "" {
		question, err := dao.FindConversationMessage(ctx, db, table, id, update.QuestionID, "user", true)
		if err != nil {
			return err
		}
		position = question.Position + 1
	} else {
		position, err = dao.NextConversationMessagePosition(ctx, db, table, id)
		if err != nil {
			return err
		}
	}
	return dao.InsertConversationMessages(ctx, db, table, []entity.ConversationMessage{{ConversationID: id, Position: position, ConversationMessageFields: fields}})
}

func claimChatTurn(ctx context.Context, db *gorm.DB, update ConversationHistoryUpdate) error {
	turn := update.Turn
	existing, err := dao.ReadTurnReceipt(db, turn)
	if err == nil {
		if existing.RequestHash != turn.RequestHash {
			return dao.ErrTurnConflict
		}
		*turn = *existing
		return dao.ErrTurnDuplicate
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	active, err := dao.CountActiveChatTurns(db, turn.SessionID)
	if err != nil {
		return err
	}
	if active != 0 {
		return dao.ErrTurnBusy
	}
	if update.CheckConfig != nil {
		dialog, lockedConfig, err := dao.LockChatTurnDialog(db, turn.SessionID)
		if err != nil {
			return err
		}
		if err := update.CheckConfig(lockedConfig, dialog); err != nil {
			return err
		}
	}
	turn.Generation, err = dao.NextChatTurnGeneration(db, turn.SessionID)
	if err != nil {
		return err
	}
	turn.Position, err = dao.NextConversationMessagePosition(ctx, db, conversationMessageTable, turn.SessionID)
	if err != nil {
		return err
	}
	turn.ActiveSession = &turn.SessionID
	turn.Heartbeat = time.Now().UnixMilli()
	if err := dao.CreateChatTurn(db, turn); err != nil {
		return err
	}
	if update.History != nil {
		history, err := loadHistory(ctx, db, conversationMessageTable, []string{turn.SessionID}, entity.ConversationHistoryOptions{})
		if err != nil {
			return err
		}
		*update.History = history[turn.SessionID]
	}
	if update.Replay != nil {
		rows, err := dao.ReadReplayInputs(ctx, db, turn.SessionID)
		if err != nil {
			return err
		}
		inputs := make(map[string][]string)
		for _, row := range rows {
			inputs[row.TurnID] = append(inputs[row.TurnID], row.Replay)
		}
		*update.Replay = inputs
	}
	return nil
}

func finishChatTurn(ctx context.Context, db *gorm.DB, update ConversationHistoryUpdate) error {
	turn := update.Turn
	if err := dao.LockOwnedChatTurn(db, turn); err != nil {
		return err
	}
	phase, err := dao.ReadChatTurnPhase(db, turn.ID)
	if err != nil {
		return err
	}
	if phase == "deleted" {
		turn.Phase = "deleted"
		return dao.UpdateChatTurn(db, turn.ID, map[string]interface{}{"active_session": nil, "heartbeat": 0, "remote": ""})
	}
	question, err := dao.ConversationMessageAt(ctx, db, conversationMessageTable, turn.SessionID, update.QuestionID, "user", turn.Position)
	if err != nil {
		return err
	}
	var meta map[string]json.RawMessage
	if err := json.Unmarshal([]byte(question.Metadata), &meta); err != nil {
		return err
	}
	var id string
	if json.Unmarshal(meta["turn_id"], &id) != nil || id != turn.ID {
		return dao.ErrTurnExpired
	}
	if turn.ErrorCode != "" {
		meta["error_code"], _ = json.Marshal(turn.ErrorCode)
	}
	metadata, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	if err := dao.UpdateConversationMessage(ctx, db, conversationMessageTable, turn.SessionID, update.QuestionID, "user", turn.Position, map[string]interface{}{"status": turn.Phase, "metadata": string(metadata)}); err != nil {
		return err
	}
	if update.Message != nil {
		raw, err := json.Marshal(update.Message)
		if err != nil {
			return err
		}
		fields, err := entity.FlattenConversationMessage(raw)
		if err != nil {
			return err
		}
		row := entity.ConversationMessage{ConversationID: turn.SessionID, Position: turn.Position + 1, ConversationMessageFields: fields}
		if update.TurnView != "" {
			row.TurnView = &update.TurnView
		}
		if err := dao.InsertConversationMessages(ctx, db, conversationMessageTable, []entity.ConversationMessage{row}); err != nil {
			return err
		}
	}
	return dao.UpdateChatTurn(db, turn.ID, map[string]interface{}{"active_session": nil, "saved": update.Message != nil, "phase": turn.Phase, "error_code": turn.ErrorCode, "last_seq": turn.LastSeq, "attempt_id": turn.AttemptID, "remote": "", "heartbeat": 0})
}

func chatTurnView(ctx context.Context, db *gorm.DB, sessionID, turnID string) (json.RawMessage, entity.JSONSlice, error) {
	row, err := dao.ReadChatTurnView(ctx, db, sessionID, turnID)
	if err != nil {
		return nil, nil, err
	}
	var scope struct {
		TurnID   string           `json:"turn_id"`
		Datasets entity.JSONSlice `json:"turn_dataset_ids"`
	}
	if row.TurnView == nil || json.Unmarshal([]byte(row.Metadata), &scope) != nil || scope.TurnID != turnID || scope.Datasets == nil {
		return nil, nil, gorm.ErrRecordNotFound
	}
	return json.RawMessage(*row.TurnView), scope.Datasets, nil
}

// assembleConversationHistory renders ordered rows, including empty conversation arrays.
func assembleConversationHistory(ids []string, rows []entity.ConversationMessage, options entity.ConversationHistoryOptions) (map[string]json.RawMessage, error) {
	result := make(map[string]json.RawMessage, len(ids))
	itemsByConversation := make(map[string][]json.RawMessage, len(ids))
	for _, row := range rows {
		raw, err := entity.MarshalConversationMessage(row.ConversationMessageFields, options)
		if err != nil {
			return nil, fmt.Errorf("marshal message for conversation %s: %w", row.ConversationID, err)
		}
		itemsByConversation[row.ConversationID] = append(itemsByConversation[row.ConversationID], raw)
	}
	for _, id := range ids {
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

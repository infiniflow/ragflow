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

	"gorm.io/gorm"

	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/service/historycodec"
	"ragflow/internal/transaction"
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

func hydrateChatSessions(ctx context.Context, db *gorm.DB, sessions []*entity.ChatSession, options historycodec.ConversationHistoryOptions) error {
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

func hydrateAPIConversations(ctx context.Context, db *gorm.DB, sessions []*entity.API4Conversation, options historycodec.ConversationHistoryOptions) error {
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

func loadHistory(ctx context.Context, db *gorm.DB, table string, ids []string, options historycodec.ConversationHistoryOptions) (map[string]json.RawMessage, error) {
	rows, err := dao.ReadConversationHistory(ctx, db, table, ids, dao.ConversationHistoryProjection{Reference: options.IncludeReference, Prompt: options.IncludePrompt, Usage: options.IncludeUsage, ElapsedMs: options.IncludeElapsedMs})
	if err != nil {
		return nil, err
	}
	return historycodec.AssembleConversationHistory(ids, rows, options)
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

func historyMutation(update ConversationHistoryUpdate) transaction.ConversationHistoryUpdate {
	mutation := transaction.ConversationHistoryUpdate{Turn: update.Turn, TurnView: update.TurnView, CheckConfig: update.CheckConfig, QuestionID: update.QuestionID, DeleteMessageID: update.DeleteMessageID, FeedbackMessageID: update.FeedbackMessageID}
	if update.Message != nil {
		mutation.Message = func() (entity.ConversationMessageFields, error) {
			raw, err := json.Marshal(update.Message)
			if err != nil {
				return entity.ConversationMessageFields{}, err
			}
			return historycodec.FlattenConversationMessage(raw)
		}
	}
	mutation.Receipt = func(existing *entity.ChatTurn) error {
		if existing.RequestHash != update.Turn.RequestHash {
			return dao.ErrTurnConflict
		}
		*update.Turn = *existing
		return dao.ErrTurnDuplicate
	}
	if update.History != nil {
		mutation.History = func(rows []entity.ConversationMessage) error {
			history, err := historycodec.AssembleConversationHistory([]string{update.Turn.SessionID}, rows, historycodec.ConversationHistoryOptions{})
			if err != nil {
				return err
			}
			*update.History = history[update.Turn.SessionID]
			return nil
		}
	}
	if update.Replay != nil {
		mutation.Replay = func(rows []entity.ChatTurnOperation) {
			inputs := make(map[string][]string)
			for _, row := range rows {
				inputs[row.TurnID] = append(inputs[row.TurnID], row.Replay)
			}
			*update.Replay = inputs
		}
	}
	mutation.Feedback = historyFeedbackCallback(update)
	mutation.Finish = historyFinishCallback(update)
	return mutation
}

func historyFeedbackCallback(update ConversationHistoryUpdate) func(string) (map[string]interface{}, error) {
	return func(metadataJSON string) (map[string]interface{}, error) {
		patch := update.Feedback
		metadata := make(map[string]json.RawMessage)
		if metadataJSON != "" {
			if err := json.Unmarshal([]byte(metadataJSON), &metadata); err != nil {
				return nil, err
			}
		}
		if metadata == nil {
			metadata = make(map[string]json.RawMessage)
		}
		delete(metadata, "thumbup")
		if feedback, ok := patch["feedback"]; ok {
			delete(metadata, "feedback")
			if _, isString := feedback.(string); feedback != nil && !isString {
				raw, err := json.Marshal(feedback)
				if err != nil {
					return nil, err
				}
				metadata["feedback"] = raw
				patch["feedback"] = nil
			}
		}
		raw, err := json.Marshal(metadata)
		if err != nil {
			return nil, err
		}
		patch["metadata"] = string(raw)
		return patch, nil
	}
}

func historyFinishCallback(update ConversationHistoryUpdate) func(string) (string, error) {
	return func(metadataJSON string) (string, error) {
		turn := update.Turn
		var meta map[string]json.RawMessage
		if err := json.Unmarshal([]byte(metadataJSON), &meta); err != nil {
			return "", err
		}
		var id string
		if json.Unmarshal(meta["turn_id"], &id) != nil || id != turn.ID {
			return "", dao.ErrTurnExpired
		}
		if turn.ErrorCode != "" {
			meta["error_code"], _ = json.Marshal(turn.ErrorCode)
		}
		metadata, err := json.Marshal(meta)
		if err != nil {
			return "", err
		}
		return string(metadata), nil
	}
}

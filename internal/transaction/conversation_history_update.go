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

package transaction

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"

	"ragflow/internal/dao"
	"ragflow/internal/entity"
)

const conversationMessageTable = "conversation_message"

// ConversationHistoryUpdate supplies policy transformations for locked history rows.
// Callbacks run inside the parent lock and must not perform external side effects.
type ConversationHistoryUpdate struct {
	Turn              *entity.ChatTurn
	TurnView          string
	History           func([]entity.ConversationMessage) error
	Replay            func([]entity.ChatTurnOperation)
	Receipt           func(*entity.ChatTurn) error
	CheckConfig       func(*gorm.DB, *entity.Chat) error
	Message           func() (entity.ConversationMessageFields, error)
	QuestionID        string
	DeleteMessageID   string
	FeedbackMessageID string
	Feedback          func(string) (map[string]interface{}, error)
	Finish            func(string) (string, error)
}

func UpdateChatSessionHistory(ctx context.Context, db *gorm.DB, sessions *dao.ChatSessionDAO, id string, updates map[string]interface{}, history *ConversationHistoryUpdate) error {
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := sessions.UpdateByID(ctx, tx, id, updates); err != nil {
			return err
		}
		if history != nil {
			return updateConversationHistory(ctx, tx, conversationMessageTable, id, *history)
		}
		return nil
	})
}
func UpdateAPIConversationHistory(ctx context.Context, db *gorm.DB, sessions *dao.API4ConversationDAO, id, agentID string, updates map[string]interface{}, history ConversationHistoryUpdate) error {
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := sessions.UpdateBySessionID(ctx, tx, id, agentID, updates); err != nil {
			return err
		}
		return updateConversationHistory(ctx, tx, "api_4_conversation_message", id, history)
	})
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
		return deleteConversationHistoryMessage(ctx, db, table, id, update.DeleteMessageID)
	}
	if update.FeedbackMessageID != "" {
		return updateConversationHistoryFeedback(ctx, db, table, id, update)
	}
	return insertConversationHistoryMessage(ctx, db, table, id, update)
}

func deleteConversationHistoryMessage(ctx context.Context, db *gorm.DB, table, id, messageID string) error {
	question, err := dao.FindConversationMessage(ctx, db, table, id, messageID, "user", false)
	if err != nil {
		return err
	}
	positions := []int{question.Position}
	answer, err := dao.ConversationMessageAt(ctx, db, table, id, messageID, "assistant", question.Position+1)
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	if err == nil {
		positions = append(positions, answer.Position)
	}
	if table == conversationMessageTable {
		turn, err := dao.LockChatTurnAtPosition(db, id, question.Position)
		if err != nil {
			return err
		}
		if turn != nil {
			if err := dao.NewChatTurnOperationDAO().DeleteByTurnIDs(db, []string{turn.ID}); err != nil {
				return err
			}
			if err := dao.UpdateChatTurn(db, turn.ID, map[string]interface{}{"phase": "deleted", "position": -1, "saved": false}); err != nil {
				return err
			}
		}
	}
	return dao.DeleteConversationMessages(ctx, db, table, id, messageID, positions)
}

func updateConversationHistoryFeedback(ctx context.Context, db *gorm.DB, table, id string, update ConversationHistoryUpdate) error {
	message, err := dao.FindConversationMessage(ctx, db, table, id, update.FeedbackMessageID, "assistant", false)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	patch, err := update.Feedback(message.Metadata)
	if err != nil {
		return err
	}
	return dao.UpdateConversationMessage(ctx, db, table, id, update.FeedbackMessageID, "assistant", message.Position, patch)
}

func insertConversationHistoryMessage(ctx context.Context, db *gorm.DB, table, id string, update ConversationHistoryUpdate) error {
	if update.Message == nil {
		return nil
	}
	fields, err := update.Message()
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
		return update.Receipt(existing)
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
	if err := checkChatTurnConfig(db, update); err != nil {
		return err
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
		rows, err := dao.ReadConversationHistory(ctx, db, conversationMessageTable, []string{turn.SessionID}, dao.ConversationHistoryProjection{})
		if err != nil {
			return err
		}
		if err := update.History(rows); err != nil {
			return err
		}
	}
	if update.Replay != nil {
		rows, err := dao.ReadReplayInputs(ctx, db, turn.SessionID)
		if err != nil {
			return err
		}
		update.Replay(rows)
	}
	return nil
}

func checkChatTurnConfig(db *gorm.DB, update ConversationHistoryUpdate) error {
	if update.CheckConfig == nil {
		return nil
	}
	dialog, lockedConfig, err := dao.LockChatTurnDialog(db, update.Turn.SessionID)
	if err != nil {
		return err
	}
	return update.CheckConfig(lockedConfig, dialog)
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
	metadata, err := update.Finish(question.Metadata)
	if err != nil {
		return err
	}
	if err := dao.UpdateConversationMessage(ctx, db, conversationMessageTable, turn.SessionID, update.QuestionID, "user", turn.Position, map[string]interface{}{"status": turn.Phase, "metadata": string(metadata)}); err != nil {
		return err
	}
	if update.Message != nil {
		fields, err := update.Message()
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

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
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"ragflow/internal/entity"
)

var (
	ErrTurnBusy      = errors.New("session is busy")
	ErrTurnDuplicate = errors.New("turn already created")
	ErrTurnConflict  = errors.New("client message ID already used with different content")
	ErrTurnExpired   = errors.New("turn no longer owns the session")
)

type turnOwnerKey struct{}

func WithTurnOwner(ctx context.Context, turn entity.ChatTurn) context.Context {
	return context.WithValue(ctx, turnOwnerKey{}, turn)
}

// ReplayInputs reads server-confirmed inputs for the next model request.
func ReplayInputs(ctx context.Context, db *gorm.DB, sessionID string) (map[string][]string, error) {
	var rows []entity.ChatTurnOperation
	err := db.WithContext(ctx).Model(&entity.ChatTurnOperation{}).Select("chat_turn_operation.turn_id, chat_turn_operation.replay").Joins("JOIN chat_turn ON chat_turn.id = chat_turn_operation.turn_id").Where("chat_turn.session_id = ? AND chat_turn.phase <> ? AND chat_turn_operation.status = ? AND chat_turn_operation.replay <> ?", sessionID, "deleted", "accepted", "").Order("chat_turn.position,chat_turn_operation.sequence").Find(&rows).Error
	if err != nil {
		return nil, err
	}
	inputs := make(map[string][]string)
	for _, row := range rows {
		inputs[row.TurnID] = append(inputs[row.TurnID], row.Replay)
	}
	return inputs, nil
}

// The caller has updated (and locked) the parent row. A duplicate request
// rolls the transaction back, including the update of the session timestamp.
func claimChatTurn(ctx context.Context, db *gorm.DB, update ConversationHistoryUpdate) error {
	turn := update.Turn
	var existing entity.ChatTurn
	err := db.Where("session_id = ? AND tenant_id = ? AND user_id = ? AND client_message_id = ?", turn.SessionID, turn.TenantID, turn.UserID, turn.ClientMessageID).Take(&existing).Error
	if err == nil {
		if existing.RequestHash != turn.RequestHash {
			return ErrTurnConflict
		}
		*turn = existing
		return ErrTurnDuplicate
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	var active int64
	if err := db.Model(&entity.ChatTurn{}).Where("active_session = ?", turn.SessionID).Count(&active).Error; err != nil {
		return err
	}
	if active != 0 {
		return ErrTurnBusy
	}
	if update.CheckConfig != nil {
		var dialog entity.Chat
		if err := db.Clauses(clause.Locking{Strength: "SHARE"}).Where("id = (SELECT dialog_id FROM conversation WHERE id = ?)", turn.SessionID).Take(&dialog).Error; err != nil {
			return err
		}
		if err := update.CheckConfig(db.Clauses(clause.Locking{Strength: "SHARE"}).Session(&gorm.Session{}), &dialog); err != nil {
			return err
		}
	}
	if err := db.Model(&entity.ChatTurn{}).Where("session_id = ?", turn.SessionID).Select("COALESCE(MAX(generation),0) + 1").Scan(&turn.Generation).Error; err != nil {
		return err
	}
	if err := db.Model(&entity.ConversationMessage{}).Where("conversation_id = ?", turn.SessionID).Select("COALESCE(MAX(position),-2) + 2").Scan(&turn.Position).Error; err != nil {
		return err
	}
	turn.ActiveSession = &turn.SessionID
	turn.Heartbeat = time.Now().UnixMilli()
	if err := db.Create(turn).Error; err != nil {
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
		inputs, err := ReplayInputs(ctx, db, turn.SessionID)
		if err != nil {
			return err
		}
		*update.Replay = inputs
	}
	return nil
}

// LockChatTurn fences writes from a superseded executor. Call inside the
// transaction that makes the protected write, including thread-map updates.
func LockChatTurn(db *gorm.DB, turn *entity.ChatTurn) error {
	return lockOwnedTurn(db.Where("phase <> ?", "deleted"), turn)
}

func lockOwnedTurn(db *gorm.DB, turn *entity.ChatTurn) error {
	var current entity.ChatTurn
	err := db.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id").Where("id = ? AND active_session = ? AND generation = ? AND owner = ?", turn.ID, turn.SessionID, turn.Generation, turn.Owner).Take(&current).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ErrTurnExpired
	}
	return err
}

func finishChatTurn(ctx context.Context, db *gorm.DB, update ConversationHistoryUpdate) error {
	turn := update.Turn
	if err := lockOwnedTurn(db, turn); err != nil {
		return err
	}
	// Deletion removes the question before the executor drains. Close the
	// slot without resurrecting either half of the deleted exchange.
	var current entity.ChatTurn
	if err := db.Select("phase").Where("id = ?", turn.ID).Take(&current).Error; err != nil {
		return err
	}
	if current.Phase == "deleted" {
		turn.Phase = "deleted"
		return db.Model(turn).Updates(map[string]any{"active_session": nil, "heartbeat": 0, "remote": ""}).Error
	}
	question := db.WithContext(ctx).Model(&entity.ConversationMessage{}).Where("conversation_id = ? AND position = ? AND role = ? AND message_id = ?", turn.SessionID, turn.Position, "user", update.QuestionID)
	var row entity.ConversationMessage
	if err := question.Session(&gorm.Session{}).Select("metadata").Take(&row).Error; err != nil {
		return err
	}
	var meta map[string]json.RawMessage
	if err := json.Unmarshal([]byte(row.Metadata), &meta); err != nil {
		return err
	}
	var id string
	if json.Unmarshal(meta["turn_id"], &id) != nil || id != turn.ID {
		return ErrTurnExpired
	}
	if turn.ErrorCode != "" {
		meta["error_code"], _ = json.Marshal(turn.ErrorCode)
	}
	metadata, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	if err := question.Updates(map[string]any{"status": turn.Phase, "metadata": string(metadata)}).Error; err != nil {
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
		values := messageValues(fields)
		values["conversation_id"], values["position"] = turn.SessionID, turn.Position+1
		if update.TurnView != "" {
			values["turn_view"] = update.TurnView
		}
		if err := db.Model(&entity.ConversationMessage{}).Create(values).Error; err != nil {
			return err
		}
	}
	return db.Model(&entity.ChatTurn{}).Where("id = ?", turn.ID).Updates(map[string]any{
		"active_session": nil, "saved": update.Message != nil, "phase": turn.Phase, "error_code": turn.ErrorCode,
		"last_seq": turn.LastSeq, "attempt_id": turn.AttemptID, "remote": "", "heartbeat": 0,
	}).Error
}

func deleteChatTurn(db *gorm.DB, sessionID string, position int) error {
	var turn entity.ChatTurn
	err := db.Clauses(clause.Locking{Strength: "UPDATE"}).Where("session_id = ? AND position = ? AND phase <> ?", sessionID, position, "deleted").Take(&turn).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := db.Where("turn_id = ?", turn.ID).Delete(&entity.ChatTurnOperation{}).Error; err != nil {
		return err
	}
	return db.Model(&turn).Updates(map[string]any{"phase": "deleted", "position": -1, "saved": false}).Error
}

// DeleteChatTurns removes operation inputs and receipts in the conversation deletion transaction.
func DeleteChatTurns(db *gorm.DB, ids []string) error {
	if len(ids) == 0 || !db.Migrator().HasTable(&entity.ChatTurn{}) {
		return nil
	}
	// Serialize with operation admission and settlement before deleting children.
	var turnIDs []string
	if err := db.Model(&entity.ChatTurn{}).Clauses(clause.Locking{Strength: "UPDATE"}).Where("session_id IN ?", ids).Order("id").Pluck("id", &turnIDs).Error; err != nil {
		return err
	}
	for len(turnIDs) > 0 {
		batch := turnIDs[:min(len(turnIDs), 1000)]
		if err := db.Where("turn_id IN ?", batch).Delete(&entity.ChatTurnOperation{}).Error; err != nil {
			return err
		}
		turnIDs = turnIDs[len(batch):]
	}
	return db.Where("session_id IN ?", ids).Delete(&entity.ChatTurn{}).Error
}

// ChatTurnView fetches only the requested snapshot, after service authorization.
func ChatTurnView(ctx context.Context, db *gorm.DB, sessionID, turnID string) (json.RawMessage, entity.JSONSlice, error) {
	var turn entity.ChatTurn
	if err := db.WithContext(ctx).Where("id = ? AND session_id = ? AND saved = ?", turnID, sessionID, true).Take(&turn).Error; err != nil {
		return nil, nil, err
	}
	var row entity.ConversationMessage
	err := db.WithContext(ctx).Select("turn_view", "metadata").Where("conversation_id = ? AND position = ? AND role = ? AND message_id = ?", sessionID, turn.Position+1, "assistant", turn.MessageID).Take(&row).Error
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

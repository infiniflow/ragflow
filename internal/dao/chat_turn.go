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

// LockChatTurn fences writes from a superseded executor. Call inside the
// transaction that makes the protected write, including thread-map updates.
func LockChatTurn(db *gorm.DB, turn *entity.ChatTurn) error {
	return LockOwnedChatTurn(db.Where("phase <> ?", "deleted"), turn)
}

// LockOwnedChatTurn fences settlement while allowing deleted turns to release their slot.
func LockOwnedChatTurn(db *gorm.DB, turn *entity.ChatTurn) error {
	var current entity.ChatTurn
	err := db.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id").Where("id = ? AND active_session = ? AND generation = ? AND owner = ?", turn.ID, turn.SessionID, turn.Generation, turn.Owner).Take(&current).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ErrTurnExpired
	}
	return err
}

// DeleteChatTurn locks and marks the receipt for an exchange deleted.
func DeleteChatTurn(db *gorm.DB, sessionID string, position int) error {
	if !db.Migrator().HasTable(&entity.ChatTurn{}) {
		return nil
	}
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

// ReadTurnReceipt finds a prior request in its caller scope before admission checks.
func ReadTurnReceipt(db *gorm.DB, turn *entity.ChatTurn) (*entity.ChatTurn, error) {
	var existing entity.ChatTurn
	err := db.Where("session_id = ? AND tenant_id = ? AND user_id = ? AND client_message_id = ?", turn.SessionID, turn.TenantID, turn.UserID, turn.ClientMessageID).Take(&existing).Error
	return &existing, err
}

// CountActiveChatTurns counts the receipts occupying a session.
func CountActiveChatTurns(db *gorm.DB, sessionID string) (int64, error) {
	var count int64
	err := db.Model(&entity.ChatTurn{}).Where("active_session = ?", sessionID).Count(&count).Error
	return count, err
}

// LockChatTurnDialog reads configuration and returns a shared-lock query context.
func LockChatTurnDialog(db *gorm.DB, sessionID string) (*entity.Chat, *gorm.DB, error) {
	var dialog entity.Chat
	err := db.Clauses(clause.Locking{Strength: "SHARE"}).Where("id = (SELECT dialog_id FROM conversation WHERE id = ?)", sessionID).Take(&dialog).Error
	return &dialog, db.Clauses(clause.Locking{Strength: "SHARE"}).Session(&gorm.Session{}), err
}

// NextChatTurnGeneration reads the next fencing generation.
func NextChatTurnGeneration(db *gorm.DB, sessionID string) (int64, error) {
	var generation int64
	err := db.Model(&entity.ChatTurn{}).Where("session_id = ?", sessionID).Select("COALESCE(MAX(generation),0) + 1").Scan(&generation).Error
	return generation, err
}

// CreateChatTurn inserts a prepared receipt.
func CreateChatTurn(db *gorm.DB, turn *entity.ChatTurn) error { return db.Create(turn).Error }

// ReadChatTurnPhase reads the stored settlement phase.
func ReadChatTurnPhase(db *gorm.DB, id string) (string, error) {
	var current entity.ChatTurn
	err := db.Select("phase").Where("id = ?", id).Take(&current).Error
	return current.Phase, err
}

// UpdateChatTurn writes prepared settlement fields within the caller transaction.
func UpdateChatTurn(db *gorm.DB, id string, updates map[string]interface{}) error {
	return db.Model(&entity.ChatTurn{}).Where("id = ?", id).Updates(updates).Error
}

// ReadReplayInputs reads accepted inputs in turn and operation order.
func ReadReplayInputs(ctx context.Context, db *gorm.DB, sessionID string) ([]entity.ChatTurnOperation, error) {
	var rows []entity.ChatTurnOperation
	err := db.WithContext(ctx).Model(&entity.ChatTurnOperation{}).Select("chat_turn_operation.turn_id, chat_turn_operation.replay").Joins("JOIN chat_turn ON chat_turn.id = chat_turn_operation.turn_id").Where("chat_turn.session_id = ? AND chat_turn.phase <> ? AND chat_turn_operation.status = ? AND chat_turn_operation.replay <> ?", sessionID, "deleted", "accepted", "").Order("chat_turn.position,chat_turn_operation.sequence").Find(&rows).Error
	return rows, err
}

// ReadChatTurnView reads the saved answer snapshot and its metadata.
func ReadChatTurnView(ctx context.Context, db *gorm.DB, sessionID, turnID string) (*entity.ConversationMessage, error) {
	var turn entity.ChatTurn
	if err := db.WithContext(ctx).Where("id = ? AND session_id = ? AND saved = ?", turnID, sessionID, true).Take(&turn).Error; err != nil {
		return nil, err
	}
	var row entity.ConversationMessage
	err := db.WithContext(ctx).Select("turn_view", "metadata").Where("conversation_id = ? AND position = ? AND role = ? AND message_id = ?", sessionID, turn.Position+1, "assistant", turn.MessageID).Take(&row).Error
	return &row, err
}

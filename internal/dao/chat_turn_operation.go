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

	"gorm.io/gorm"
	"ragflow/internal/entity"
)

// ChatTurnOperationDAO persists operation receipts and accepted input.
type ChatTurnOperationDAO struct{}

func NewChatTurnOperationDAO() *ChatTurnOperationDAO {
	return &ChatTurnOperationDAO{}
}

func (d *ChatTurnOperationDAO) Get(ctx context.Context, db *gorm.DB, turnID, operationID string) (*entity.ChatTurnOperation, error) {
	var op entity.ChatTurnOperation
	err := db.WithContext(ctx).Where("turn_id = ? AND operation_id = ?", turnID, operationID).Take(&op).Error
	return &op, err
}

func (d *ChatTurnOperationDAO) ListReceipts(ctx context.Context, db *gorm.DB, turnID string) ([]entity.ChatTurnOperation, error) {
	var ops []entity.ChatTurnOperation
	err := db.WithContext(ctx).Select("operation_id", "status").Where("turn_id = ?", turnID).Find(&ops).Error
	return ops, err
}

func (d *ChatTurnOperationDAO) Create(db *gorm.DB, op *entity.ChatTurnOperation) error {
	return db.Create(op).Error
}

func (d *ChatTurnOperationDAO) UpdateResult(db *gorm.DB, op *entity.ChatTurnOperation) error {
	return db.Model(op).Updates(map[string]any{"status": op.Status, "replay": op.Replay}).Error
}

func (d *ChatTurnOperationDAO) DeleteByTurnIDs(db *gorm.DB, turnIDs []string) error {
	return db.Where("turn_id IN ?", turnIDs).Delete(&entity.ChatTurnOperation{}).Error
}

// ReadReplayInputs reads accepted inputs in turn and operation order.
func ReadReplayInputs(ctx context.Context, db *gorm.DB, sessionID string) ([]entity.ChatTurnOperation, error) {
	var rows []entity.ChatTurnOperation
	err := db.WithContext(ctx).Model(&entity.ChatTurnOperation{}).Select("chat_turn_operation.turn_id, chat_turn_operation.replay").Joins("JOIN chat_turn ON chat_turn.id = chat_turn_operation.turn_id").Where("chat_turn.session_id = ? AND chat_turn.phase <> ? AND chat_turn_operation.status = ? AND chat_turn_operation.replay <> ?", sessionID, "deleted", "accepted", "").Order("chat_turn.position,chat_turn_operation.sequence").Find(&rows).Error
	return rows, err
}

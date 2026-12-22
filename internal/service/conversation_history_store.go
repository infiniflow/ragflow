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
)

const (
	conversationMessageTable    = "conversation_message"
	apiConversationMessageTable = "api_4_conversation_message"
)

// ChatSessionHistoryStore coordinates session persistence with its transcript.
type ChatSessionHistoryStore struct{ *dao.ChatSessionDAO }

func NewChatSessionHistoryStore() *ChatSessionHistoryStore {
	return &ChatSessionHistoryStore{dao.NewChatSessionDAO()}
}

func (s *ChatSessionHistoryStore) Create(ctx context.Context, db *gorm.DB, row *entity.ChatSession) error {
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := s.ChatSessionDAO.Create(ctx, tx, row); err != nil {
			return err
		}
		return createHistory(ctx, tx, conversationMessageTable, row.ID, row.Message)
	})
}

// APIConversationHistoryStore coordinates agent session persistence with its transcript.
type APIConversationHistoryStore struct{ *dao.API4ConversationDAO }

func NewAPIConversationHistoryStore() *APIConversationHistoryStore {
	return &APIConversationHistoryStore{dao.NewAPI4ConversationDAO()}
}

func (s *APIConversationHistoryStore) Create(ctx context.Context, db *gorm.DB, row *entity.API4Conversation) error {
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := s.API4ConversationDAO.Create(ctx, tx, row); err != nil {
			return err
		}
		return createHistory(ctx, tx, apiConversationMessageTable, row.ID, row.Message)
	})
}

func createHistory(ctx context.Context, db *gorm.DB, table, id string, raw json.RawMessage) error {
	rows, err := entity.ParseConversationHistory(id, raw)
	if err != nil {
		return err
	}
	return dao.InsertConversationMessages(ctx, db, table, rows)
}

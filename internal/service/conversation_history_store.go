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

	"gorm.io/gorm"

	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/transaction"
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
	return transaction.CreateChatSessionHistory(ctx, db, s.ChatSessionDAO, row, func() ([]entity.ConversationMessage, error) {
		return entity.ParseConversationHistory(row.ID, row.Message)
	})
}

// APIConversationHistoryStore coordinates agent session persistence with its transcript.
type APIConversationHistoryStore struct{ *dao.API4ConversationDAO }

func NewAPIConversationHistoryStore() *APIConversationHistoryStore {
	return &APIConversationHistoryStore{dao.NewAPI4ConversationDAO()}
}

func (s *APIConversationHistoryStore) Create(ctx context.Context, db *gorm.DB, row *entity.API4Conversation) error {
	return transaction.CreateAPIConversationHistory(ctx, db, s.API4ConversationDAO, row, func() ([]entity.ConversationMessage, error) {
		return entity.ParseConversationHistory(row.ID, row.Message)
	})
}
func (s *ChatSessionHistoryStore) UpdateByID(ctx context.Context, db *gorm.DB, id string, updates map[string]interface{}) error {
	history, targeted := updates["history_update"].(ConversationHistoryUpdate)
	delete(updates, "history_update")
	var mutation *transaction.ConversationHistoryUpdate
	if targeted {
		value := historyMutation(history)
		mutation = &value
	}
	return transaction.UpdateChatSessionHistory(ctx, db, s.ChatSessionDAO, id, updates, mutation)
}
func (s *APIConversationHistoryStore) UpdateHistory(ctx context.Context, db *gorm.DB, id, agentID string, updates map[string]interface{}, history ConversationHistoryUpdate) error {
	return transaction.UpdateAPIConversationHistory(ctx, db, s.API4ConversationDAO, id, agentID, updates, historyMutation(history))
}

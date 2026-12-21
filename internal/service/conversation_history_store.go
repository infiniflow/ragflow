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
)

// ChatSessionHistoryStore coordinates session persistence with its transcript.
type ChatSessionHistoryStore struct{ *dao.ChatSessionDAO }

func NewChatSessionHistoryStore() *ChatSessionHistoryStore {
	return &ChatSessionHistoryStore{dao.NewChatSessionDAO()}
}

func (s *ChatSessionHistoryStore) GetByID(ctx context.Context, db *gorm.DB, id string, options ...entity.ConversationHistoryOptions) (*entity.ChatSession, error) {
	row, err := s.ChatSessionDAO.GetByID(ctx, db, id)
	if err != nil {
		return nil, err
	}
	if err := hydrateChatSessions(ctx, db, []*entity.ChatSession{row}, historyReadOptions(options)); err != nil {
		return nil, err
	}
	return row, nil
}
func (s *ChatSessionHistoryStore) GetBySessionIDAndChatID(ctx context.Context, db *gorm.DB, id, chatID string, options ...entity.ConversationHistoryOptions) (*entity.ChatSession, error) {
	row, err := s.ChatSessionDAO.GetBySessionIDAndChatID(ctx, db, id, chatID)
	if err != nil {
		return nil, err
	}
	if err := hydrateChatSessions(ctx, db, []*entity.ChatSession{row}, historyReadOptions(options)); err != nil {
		return nil, err
	}
	return row, nil
}
func (s *ChatSessionHistoryStore) Create(ctx context.Context, db *gorm.DB, row *entity.ChatSession) error {
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := s.ChatSessionDAO.Create(ctx, tx, row); err != nil {
			return err
		}
		return createHistory(ctx, tx, conversationMessageTable, row.ID, row.Message)
	})
}
func (s *ChatSessionHistoryStore) UpdateByID(ctx context.Context, db *gorm.DB, id string, updates map[string]interface{}) error {
	history, targeted := updates["history_update"].(ConversationHistoryUpdate)
	delete(updates, "history_update")
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := s.ChatSessionDAO.UpdateByID(ctx, tx, id, updates); err != nil {
			return err
		}
		if targeted {
			return updateConversationHistory(ctx, tx, conversationMessageTable, id, history)
		}
		return nil
	})
}
func (s *ChatSessionHistoryStore) ListByResourceIDs(ctx context.Context, db *gorm.DB, chatID string, ids []string, id, name, userID string, terms []dao.OrderTerm, page, size int, options ...entity.ConversationHistoryOptions) ([]*entity.ChatSession, int64, error) {
	rows, count, err := s.ChatSessionDAO.ListByResourceIDs(ctx, db, chatID, ids, id, name, userID, terms, page, size)
	if err != nil {
		return nil, 0, err
	}
	if err := hydrateChatSessions(ctx, db, rows, historyReadOptions(options)); err != nil {
		return nil, 0, err
	}
	return rows, count, nil
}
func (s *ChatSessionHistoryStore) ListAgentSessions(ctx context.Context, db *gorm.DB, params dao.ListAgentSessionsParams) (int64, []*entity.API4Conversation, error) {
	count, rows, err := s.ChatSessionDAO.ListAgentSessions(ctx, db, params)
	if err != nil {
		return 0, nil, err
	}
	if !params.NoHistory {
		if err := hydrateAPIConversations(ctx, db, rows, params.HistoryOptions); err != nil {
			return 0, nil, err
		}
	}
	return count, rows, nil
}
func historyReadOptions(options []entity.ConversationHistoryOptions) entity.ConversationHistoryOptions {
	if len(options) > 0 {
		return options[0]
	}
	return entity.ConversationHistoryOptions{}
}

// APIConversationHistoryStore coordinates agent sessions and targeted message writes.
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
func (s *APIConversationHistoryStore) GetBySessionID(ctx context.Context, db *gorm.DB, id, agentID string, options ...entity.ConversationHistoryOptions) (*entity.API4Conversation, error) {
	row, err := s.API4ConversationDAO.GetMetadataBySessionID(ctx, db, id, agentID)
	if err != nil || row == nil {
		return row, err
	}
	if err := hydrateAPIConversations(ctx, db, []*entity.API4Conversation{row}, historyReadOptions(options)); err != nil {
		return nil, err
	}
	return row, nil
}
func (s *APIConversationHistoryStore) GetByID(ctx context.Context, db *gorm.DB, id string, options ...entity.ConversationHistoryOptions) (*entity.API4Conversation, error) {
	row, err := s.API4ConversationDAO.GetByID(ctx, db, id)
	if err != nil || row == nil {
		return row, err
	}
	if err := hydrateAPIConversations(ctx, db, []*entity.API4Conversation{row}, historyReadOptions(options)); err != nil {
		return nil, err
	}
	return row, nil
}
func (s *APIConversationHistoryStore) UpdateHistory(ctx context.Context, db *gorm.DB, id, agentID string, updates map[string]interface{}, history ConversationHistoryUpdate) error {
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := s.API4ConversationDAO.UpdateBySessionID(ctx, tx, id, agentID, updates); err != nil {
			return err
		}
		return updateConversationHistory(ctx, tx, apiConversationMessageTable, id, history)
	})
}

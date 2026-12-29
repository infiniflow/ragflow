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
	"ragflow/internal/service/historycodec"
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
		return historycodec.ParseConversationHistory(row.ID, row.Message)
	})
}

// APIConversationHistoryStore coordinates agent session persistence with its transcript.
type APIConversationHistoryStore struct{ *dao.API4ConversationDAO }

func NewAPIConversationHistoryStore() *APIConversationHistoryStore {
	return &APIConversationHistoryStore{dao.NewAPI4ConversationDAO()}
}

func (s *APIConversationHistoryStore) Create(ctx context.Context, db *gorm.DB, row *entity.API4Conversation) error {
	return transaction.CreateAPIConversationHistory(ctx, db, s.API4ConversationDAO, row, func() ([]entity.ConversationMessage, error) {
		return historycodec.ParseConversationHistory(row.ID, row.Message)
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

func (s *ChatSessionHistoryStore) GetByID(ctx context.Context, db *gorm.DB, id string, options ...historycodec.ConversationHistoryOptions) (*entity.ChatSession, error) {
	return readChatSession(ctx, db, historyReadOptions(options), func() (*entity.ChatSession, error) {
		return s.ChatSessionDAO.GetByID(ctx, db, id)
	})
}
func (s *ChatSessionHistoryStore) GetBySessionIDAndChatID(ctx context.Context, db *gorm.DB, id, chatID string, options ...historycodec.ConversationHistoryOptions) (*entity.ChatSession, error) {
	return readChatSession(ctx, db, historyReadOptions(options), func() (*entity.ChatSession, error) {
		return s.ChatSessionDAO.GetBySessionIDAndChatID(ctx, db, id, chatID)
	})
}

func (s *ChatSessionHistoryStore) ListByResourceIDs(ctx context.Context, db *gorm.DB, chatID string, ids []string, id, name, userID string, terms []dao.OrderTerm, page, size int, options ...historycodec.ConversationHistoryOptions) ([]*entity.ChatSession, int64, error) {
	rows, count, err := s.ChatSessionDAO.ListByResourceIDs(ctx, db, chatID, ids, id, name, userID, terms, page, size)
	if err != nil {
		return nil, 0, err
	}
	if err := hydrateChatSessions(ctx, db, rows, historyReadOptions(options)); err != nil {
		return nil, 0, err
	}
	return rows, count, nil
}

type ListAgentSessionsParams struct {
	dao.ListAgentSessionsParams
	NoHistory      bool
	HistoryOptions historycodec.ConversationHistoryOptions
}

func (s *ChatSessionHistoryStore) ListAgentSessions(ctx context.Context, db *gorm.DB, params ListAgentSessionsParams) (int64, []*entity.API4Conversation, error) {
	count, rows, err := s.ChatSessionDAO.ListAgentSessions(ctx, db, params.ListAgentSessionsParams)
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
func historyReadOptions(options []historycodec.ConversationHistoryOptions) historycodec.ConversationHistoryOptions {
	if len(options) > 0 {
		return options[0]
	}
	return historycodec.ConversationHistoryOptions{}
}

func (s *APIConversationHistoryStore) GetBySessionID(ctx context.Context, db *gorm.DB, id, agentID string, options ...historycodec.ConversationHistoryOptions) (*entity.API4Conversation, error) {
	return readAPIConversation(ctx, db, historyReadOptions(options), func() (*entity.API4Conversation, error) {
		return s.API4ConversationDAO.GetMetadataBySessionID(ctx, db, id, agentID)
	})
}
func (s *APIConversationHistoryStore) GetByID(ctx context.Context, db *gorm.DB, id string, options ...historycodec.ConversationHistoryOptions) (*entity.API4Conversation, error) {
	return readAPIConversation(ctx, db, historyReadOptions(options), func() (*entity.API4Conversation, error) {
		return s.API4ConversationDAO.GetByID(ctx, db, id)
	})
}

func readChatSession(ctx context.Context, db *gorm.DB, options historycodec.ConversationHistoryOptions, read func() (*entity.ChatSession, error)) (*entity.ChatSession, error) {
	row, err := read()
	if err != nil {
		return nil, err
	}
	if err := hydrateChatSessions(ctx, db, []*entity.ChatSession{row}, options); err != nil {
		return nil, err
	}
	return row, nil
}

func readAPIConversation(ctx context.Context, db *gorm.DB, options historycodec.ConversationHistoryOptions, read func() (*entity.API4Conversation, error)) (*entity.API4Conversation, error) {
	row, err := read()
	if err != nil || row == nil {
		return row, err
	}
	if err := hydrateAPIConversations(ctx, db, []*entity.API4Conversation{row}, options); err != nil {
		return nil, err
	}
	return row, nil
}

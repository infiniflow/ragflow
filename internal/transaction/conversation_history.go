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

	"gorm.io/gorm"

	"ragflow/internal/dao"
	"ragflow/internal/entity"
)

func CreateChatSessionHistory(ctx context.Context, db *gorm.DB, sessions *dao.ChatSessionDAO, row *entity.ChatSession, prepare func() ([]entity.ConversationMessage, error)) error {
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := sessions.Create(ctx, tx, row); err != nil {
			return err
		}
		messages, err := prepare()
		if err != nil {
			return err
		}
		return dao.InsertConversationMessages(ctx, tx, "conversation_message", messages)
	})
}
func CreateAPIConversationHistory(ctx context.Context, db *gorm.DB, sessions *dao.API4ConversationDAO, row *entity.API4Conversation, prepare func() ([]entity.ConversationMessage, error)) error {
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := sessions.Create(ctx, tx, row); err != nil {
			return err
		}
		messages, err := prepare()
		if err != nil {
			return err
		}
		return dao.InsertConversationMessages(ctx, tx, "api_4_conversation_message", messages)
	})
}

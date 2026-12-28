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
	"errors"
	"strings"
	"time"

	"go.uber.org/zap"
	"gorm.io/gorm"

	"ragflow/internal/common"
	"ragflow/internal/compliance"
	"ragflow/internal/dao"
	"ragflow/internal/engine/kvrocks"
	"ragflow/internal/entity"
	"ragflow/internal/entity/models"
	"ragflow/internal/permission"
)

// Both optional tasks share a bounded budget independent of the answer stream.
var chatSessionModelSlots = make(chan struct{}, 8)

// ChatTurnText uses only server-side history of a saved turn owned by the caller.
func (s *ChatSessionService) ChatTurnText(ctx context.Context, chatID, sessionID, turnID, kind string) (string, error) {
	if !ValidTurnID(turnID) || (kind != "title" && kind != "prediction") {
		return "", errTurnHidden
	}
	chat, session, err := s.authorizeTurn(ctx, chatID, sessionID)
	userID := permission.UserIDFromContext(ctx)
	if err != nil || session.UserID == nil || *session.UserID != userID || chat.TenantID == "" || validateChatDatasetAccess(ctx, chat.KBIDs) != nil {
		return "", errTurnHidden
	}
	if kind == "title" && authorizeChatSessionOwner(ctx, chatID, session, permission.OperationUpdate, s.permissionChecker) != nil {
		return "", errTurnHidden
	}
	return savedChatTurnText(ctx, chat, session, turnID, kind)
}

func savedChatTurnText(ctx context.Context, chat *entity.Chat, session *entity.ChatSession, turnID, kind string) (string, error) {
	userID := permission.UserIDFromContext(ctx)
	sessionID := session.ID
	var turn entity.ChatTurn
	err := dao.DB.WithContext(ctx).
		Select("id", "message_id", "position", "generation", "session_id", "tenant_id").
		Where("id = ? AND session_id = ? AND tenant_id = ? AND user_id = ?", turnID, sessionID, chat.TenantID, userID).
		Where("phase = ? AND saved = ? AND active_session IS NULL", turnCompleted, true).Take(&turn).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", errTurnHidden
	}
	if err != nil {
		return "", err
	}
	return runChatSessionTask(ctx, session, &turn, kind, false)
}

func runChatSessionTask(ctx context.Context, session *entity.ChatSession, turn *entity.ChatTurn, kind string, background bool) (string, error) {
	select {
	case chatSessionModelSlots <- struct{}{}:
	default:
		return "", nil
	}
	db := dao.DB
	run := func() (string, error) {
		defer func() { <-chatSessionModelSlots }()
		taskCtx, cancel := context.WithTimeout(permission.WithTenantID(ctx, turn.TenantID), 10*time.Second)
		defer cancel()
		taskCtx, err := compliance.WithOutputFilter(taskCtx)
		if err != nil {
			return "", err
		}
		model, err := NewModelFactory().NewDefaultChatModel(taskCtx)
		if err != nil {
			common.Warn("chat default model unavailable", zap.String("task", kind))
			return "", nil
		}
		if kind == "title" {
			return generateChatSessionTitle(taskCtx, db, model, session, turn)
		}
		return predictChatMessage(taskCtx, model, turn)
	}
	if background {
		go func() {
			if _, err := run(); err != nil {
				common.Warn("chat title generation failed")
			}
		}()
		return "", nil
	}
	return run()
}

func generateChatSessionText(ctx context.Context, model *models.ChatModel, kind, sessionID, turnID string, messages []models.Message) string {
	if kv := kvrocks.Get(); kv != nil {
		ok, err := kv.SetNX(ctx, "chat:"+kind+":"+sessionID+":"+turnID, "1", time.Minute)
		if err != nil {
			common.Warn("chat session deduplication failed", zap.String("task", kind))
			return ""
		}
		if !ok {
			return ""
		}
	}

	response, err := model.ChatWithMessages(ctx, messages, &models.ChatConfig{MaxTokens: new(64), Temperature: new(0.2), Thinking: new(false)}, nil)
	if err != nil || response == nil || response.Answer == nil || ctx.Err() != nil {
		if !errors.Is(ctx.Err(), context.Canceled) {
			common.Warn("chat session model request failed", zap.String("task", kind), zap.Bool("timeout", errors.Is(ctx.Err(), context.DeadlineExceeded)))
		}
		return ""
	}
	text, err := compliance.FilterOutput(ctx, *response.Answer)
	if err != nil {
		return ""
	}
	return text
}

func chatSessionExcerpt(text string, limit int) string {
	const marker = "\n[… excerpt omitted …]\n"
	if limit <= len([]rune(marker)) {
		return common.TruncateRunes(text, limit)
	}
	r := []rune(text)
	if len(r) <= limit {
		return text
	}
	available := limit - len([]rune(marker))
	head, tail := available/2, (available+1)/2
	return string(r[:head]) + marker + string(r[len(r)-tail:])
}

func chatVisibleText(raw string) string {
	text := strings.TrimSpace(common.StripThinkTrailing(raw))
	if strings.Contains(strings.ToLower(text), "<think>") {
		return ""
	}
	return text
}

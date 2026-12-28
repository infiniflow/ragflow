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

// ChatPrediction uses only server-side history of a saved turn owned by the caller.
func (s *ChatSessionService) ChatPrediction(ctx context.Context, chatID, sessionID, turnID string) (string, error) {
	if !ValidTurnID(turnID) {
		return "", errTurnHidden
	}
	chat, session, err := s.authorizeTurn(ctx, chatID, sessionID)
	userID := permission.UserIDFromContext(ctx)
	if err != nil || session.UserID == nil || *session.UserID != userID || chat.TenantID == "" || validateChatDatasetAccess(ctx, chat.KBIDs) != nil {
		return "", errTurnHidden
	}
	return savedChatPrediction(ctx, chat, session, turnID)
}

func savedChatPrediction(ctx context.Context, chat *entity.Chat, session *entity.ChatSession, turnID string) (string, error) {
	userID := permission.UserIDFromContext(ctx)
	sessionID := session.ID
	var turn entity.ChatTurn
	err := dao.DB.WithContext(ctx).
		Select("id", "message_id", "position", "session_id", "tenant_id").
		Where("id = ? AND session_id = ? AND tenant_id = ? AND user_id = ?", turnID, sessionID, chat.TenantID, userID).
		Where("phase = ? AND saved = ? AND active_session IS NULL", turnCompleted, true).Take(&turn).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", errTurnHidden
	}
	if err != nil {
		return "", err
	}
	return runChatSessionTask(ctx, &turn, func(ctx context.Context) (string, error) { return predictChatMessage(ctx, &turn) })
}

// A deleted turn can be replaced at the same position with the same message ID.
func chatMessageMatchesTurn(metadata, turnID string) bool {
	var meta struct {
		TurnID string `json:"turn_id"`
	}
	return turnID != "" && json.Unmarshal([]byte(metadata), &meta) == nil && meta.TurnID == turnID
}

func runChatSessionTask(ctx context.Context, turn *entity.ChatTurn, run func(context.Context) (string, error)) (string, error) {
	// Model resolution uses the active tenant, while failover uses the saved turn.
	ctx = permission.WithTenantID(ctx, turn.TenantID)
	if turn.TenantID == "" || permission.TenantIDFromContext(ctx) != turn.TenantID {
		return "", nil
	}
	select {
	case chatSessionModelSlots <- struct{}{}:
	default:
		return "", nil
	}
	defer func() { <-chatSessionModelSlots }()
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	ctx, err := compliance.WithOutputFilter(ctx)
	if err != nil {
		return "", err
	}
	return run(ctx)
}

func generateChatSessionText(ctx context.Context, turn *entity.ChatTurn, kind string, messages []models.Message) string {
	if kv := kvrocks.Get(); kv != nil {
		ok, err := kv.SetNX(ctx, "chat:"+kind+":"+turn.SessionID+":"+turn.ID, "1", time.Minute)
		if err != nil {
			common.Warn("chat session deduplication failed", zap.String("task", kind))
			return ""
		}
		if !ok {
			return ""
		}
	}

	ref := ChatModelRef{TenantID: turn.TenantID}
	var response *models.ChatResponse
	err := ref.Invoke(ctx, func(ctx context.Context, model *models.ChatModel) error {
		var err error
		response, err = model.ChatWithMessages(ctx, messages, &models.ChatConfig{MaxTokens: new(64), Temperature: new(0.2), Thinking: new(false)}, nil)
		return err
	})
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

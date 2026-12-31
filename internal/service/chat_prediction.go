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
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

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
	var turn entity.ChatTurn
	err := dao.DB.WithContext(ctx).
		Select("id", "message_id", "position", "session_id", "tenant_id").
		Where("id = ? AND session_id = ? AND tenant_id = ? AND user_id = ?", turnID, session.ID, chat.TenantID, userID).
		Where("phase = ? AND saved = ? AND active_session IS NULL", turnCompleted, true).Take(&turn).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", errTurnHidden
	}
	if err != nil {
		return "", err
	}
	return runChatSessionTask(ctx, &turn, chatPredictionSlots, func(ctx context.Context) (string, error) { return predictChatMessage(ctx, &turn, kvrocks.Get()) })
}

// Ask for a draft in the same conversation, without persisting the sampling request.
const chatPredictionPrompt = `Do not call any tools or continue the task.

Predict the message the user is most likely to send next.
Match the user's language and writing style.
Keep it short and direct, at most 20 words.

Prefer a concrete next step based on the latest reply.
Preserve the user's intent and relevant identifiers.

Do not repeat or paraphrase requests already attempted.
If a lookup failed, suggest a genuinely different approach
that has not been tried in the recent conversation.

Do not invent facts or grant approval.

Reply with only the predicted message, without quotes or preamble.
Reply NO_PREDICTION only if the user has said they are done.`

func predictChatMessage(ctx context.Context, turn *entity.ChatTurn, kv *kvrocks.Client) (string, error) {
	rows, err := dao.RecentChatText(ctx, dao.DB, turn, 6)
	modelRef := predictionModelRef(rows, turn)
	if err != nil || modelRef == "" {
		return "", err
	}
	messages := chatPredictionMessages(ctx, rows)
	if len(messages) == 0 {
		return "", nil
	}
	messages = append(messages, models.Message{Role: "user", Content: chatPredictionPrompt})
	// Only predictions can be requested repeatedly for the same saved turn.
	key := "chat:prediction:" + turn.SessionID + ":" + turn.ID
	var token string
	if kv != nil {
		token = common.GenerateToken()
		ok, err := kv.SetNX(ctx, key, token, time.Minute)
		if err != nil {
			common.Warn("chat prediction deduplication failed")
		}
		if !ok {
			return "", nil
		}
	}
	text := generateChatSessionText(ctx, modelRef, "prediction", messages)
	if text == "" {
		if kv != nil {
			cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
			defer cancel()
			_, _ = kv.DeleteIfEqual(cleanup, key, token)
		}
		return "", nil
	}
	suggestion := normalizeChatPrediction(text, *rows[1].Content)
	if suggestion == "" {
		return "", nil
	}
	if compliance.ValidateQuestion(ctx, suggestion) != nil {
		return rejectChatPrediction("question_validation_failed"), nil
	}

	latest, err := dao.RecentChatText(ctx, dao.DB, turn, 2)
	if err != nil || predictionModelRef(latest, turn) != modelRef || !canUsePredictionHistory(ctx, rows) {
		return "", err
	}
	return suggestion, nil
}

func predictionModelRef(rows []entity.ConversationMessage, turn *entity.ChatTurn) string {
	if len(rows) < 2 || !predictionPair(rows[0], rows[1]) || rows[1].Position != turn.Position || *rows[1].MessageID != turn.MessageID {
		return ""
	}
	answerID, _ := chatMessageTurn(rows[0].Metadata)
	questionID, modelRef := chatMessageTurn(rows[1].Metadata)
	if answerID != turn.ID || questionID != turn.ID {
		return ""
	}
	return modelRef
}

func predictionPair(a, q entity.ConversationMessage) bool {
	return q.MessageID != nil && a.MessageID != nil && *a.MessageID == *q.MessageID && a.Position == q.Position+1 &&
		q.Role != nil && *q.Role == "user" && a.Role != nil && *a.Role == "assistant" && a.Status != nil && *a.Status == "completed" &&
		q.ContentType == "text" && a.ContentType == "text" && q.Content != nil && a.Content != nil
}

// Explicit approval gates override the model, even when the next task is clear.
var pendingChatApproval = regexp.MustCompile(
	`(?i)(?:等待?|待|[经經])(?:我|你|您|用[户戶])(?:确认|確認|批准|同意)|` +
		`[请請](?:你|您|用[户戶])?(?:批准|同意)|(?:确认|確認)[^。！？\n]{0,32}[后後]再|` +
		`\b(?:please (?:approve|authorize)|(?:confirm|approve|authorize) before|before I (?:send|proceed|submit|delete))\b|` +
		`\b(?:wait for|after|pending) (?:my|your) (?:approval|confirmation)\b|\b(?:until|after) I (?:approve|confirm)\b`)

var chatApprovalDraft = regexp.MustCompile(
	`(?i)(?:^|[，。,.!！ ])(?:我(?:确认|確認|批准|同意)|已?(?:确认|確認|批准|同意)(?:$|[，。,.!！ 并並]|执行|執行|继续|繼續))|` +
		`\b(?:I (?:confirm|approve|agree)|go ahead)\b|^(?:approved|confirmed|yes|ok(?:ay)?|sure|send it|do it|proceed)(?:$|[,.!])`)

// Later answers can repeat earlier ones. Check the whole window, even when
// the prompt budget would cut off the original exchange.
func canUsePredictionHistory(ctx context.Context, rows []entity.ConversationMessage) bool {
	var ids entity.JSONSlice
	seen := make(map[string]bool)
	for _, row := range rows {
		if row.Position == 0 || row.Role == nil || *row.Role != "assistant" {
			continue // The leading assistant prologue has no dataset scope.
		}
		var scope struct {
			Datasets []string `json:"turn_dataset_ids"`
		}
		if json.Unmarshal([]byte(row.Metadata), &scope) != nil || scope.Datasets == nil {
			return false
		}
		for _, id := range scope.Datasets {
			if strings.TrimSpace(id) == "" {
				return false
			}
			if !seen[id] {
				seen[id] = true
				ids = append(ids, id)
			}
		}
	}
	return validateChatDatasetAccess(ctx, ids) == nil
}

func chatPredictionMessages(ctx context.Context, rows []entity.ConversationMessage) []models.Message {
	if !canUsePredictionHistory(ctx, rows) {
		return nil
	}
	var history []models.Message
	remaining := 6000
	for i := 0; i+1 < len(rows); i += 2 {
		a, q := rows[i], rows[i+1]
		if !predictionPair(a, q) {
			break
		}
		question := strings.TrimSpace(*q.Content)
		if question == "" || compliance.ValidateQuestion(ctx, question) != nil {
			break
		}
		answer, err := compliance.FilterOutput(ctx, chatVisibleText(*a.Content))
		if err != nil {
			break
		}
		// Preserve the latest pair first, then include only complete older turns.
		if i == 0 {
			if pendingChatApproval.MatchString(question) || pendingChatApproval.MatchString(answer) {
				return nil
			}
			question = chatSessionExcerpt(question, max(2000, remaining-utf8.RuneCountInString(answer)))
			answer = chatSessionExcerpt(answer, remaining-utf8.RuneCountInString(question))
		}
		remaining -= utf8.RuneCountInString(question) + utf8.RuneCountInString(answer)
		if answer == "" || remaining < 0 {
			break
		}
		history = append(history, models.Message{Role: "assistant", Content: answer}, models.Message{Role: "user", Content: question})
	}
	slices.Reverse(history)
	return history
}

func normalizeChatPrediction(raw, question string) string {
	text := chatVisibleText(raw)
	switch {
	case text == "":
		return rejectChatPrediction("no_visible_text")
	case strings.EqualFold(text, "NO_PREDICTION"):
		return ""
	case strings.EqualFold(text, strings.TrimSpace(question)):
		return rejectChatPrediction("duplicate_question")
	case utf8.RuneCountInString(text) > 100:
		return rejectChatPrediction("too_long")
	case strings.ContainsAny(text, "\r\n"):
		return rejectChatPrediction("multiline")
	case strings.Contains(text, "`"):
		return rejectChatPrediction("backtick")
	case strings.HasPrefix(text, "{") || strings.HasPrefix(text, "["):
		return rejectChatPrediction("json_prefix")
	case chatApprovalDraft.MatchString(text):
		return rejectChatPrediction("approval")
	}
	return text
}

func rejectChatPrediction(reason string) string {
	common.Warn("chat prediction rejected", zap.String("reason", reason))
	return ""
}

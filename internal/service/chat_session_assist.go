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

	"ragflow/internal/common"
	"ragflow/internal/compliance"
	"ragflow/internal/entity"
	"ragflow/internal/entity/models"
	"ragflow/internal/permission"
)

// Reserve title capacity even when predictions saturate their budget.
var (
	chatTitleSlots      = make(chan struct{}, 2)
	chatPredictionSlots = make(chan struct{}, 6)
)

// A deleted turn can be replaced at the same position with the same message ID.
func chatMessageTurn(metadata string) (turnID, modelRef string) {
	var meta struct {
		TurnID   string `json:"turn_id"`
		ModelRef string `json:"turn_model_ref"`
	}
	if json.Unmarshal([]byte(metadata), &meta) != nil {
		return "", ""
	}
	return meta.TurnID, meta.ModelRef
}

func runChatSessionTask(ctx context.Context, turn *entity.ChatTurn, slots chan struct{}, run func(context.Context) (string, error)) (string, error) {
	// A request with a different active tenant must never route this turn.
	ctx = permission.WithTenantID(ctx, turn.TenantID)
	if turn.TenantID == "" || permission.TenantIDFromContext(ctx) != turn.TenantID {
		return "", nil
	}
	select {
	case slots <- struct{}{}:
	default:
		return "", nil
	}
	defer func() { <-slots }()
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	ctx, err := compliance.WithOutputFilter(ctx)
	if err != nil {
		return "", err
	}
	return run(ctx)
}

func generateChatSessionText(ctx context.Context, modelRef, task string, messages []models.Message) string {
	config := &models.ChatConfig{MaxTokens: new(64), Temperature: new(0.2), Thinking: new(false)}
	response, _, err := NewModelCallService().ChatToModelWithMessages(ctx, modelRef, messages, config, nil)
	if err != nil || response.Answer == nil || ctx.Err() != nil {
		if !errors.Is(ctx.Err(), context.Canceled) {
			common.Warn("chat session model request failed", zap.String("task", task), zap.Bool("timeout", errors.Is(ctx.Err(), context.DeadlineExceeded)))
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

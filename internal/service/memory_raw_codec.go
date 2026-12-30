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
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"ragflow/internal/ingestion/component"
)

type memoryRawTurnMeta struct {
	UserStart      int
	UserEnd        int
	AssistantStart int
	AssistantEnd   int
	ConversationAt string
}

type memoryRenderedRaw struct {
	Content string
	Turns   []memoryRawTurnMeta
}

// Raw and the compiler share one transcript so evidence byte ranges address the stored text.
func renderMemoryRawContent(turns []MemoryTurn) memoryRenderedRaw {
	var b strings.Builder
	rendered := make([]memoryRawTurnMeta, 0, len(turns))
	for _, turn := range turns {
		userStart, userEnd, assistantStart, assistantEnd := component.AppendMemoryTranscriptTurn(&b, component.MemoryTranscriptTurn{UserInput: turn.UserInput, AgentResponse: turn.AgentResponse, CreatedAt: turn.CreatedAt})
		meta := memoryRawTurnMeta{
			UserStart:      userStart,
			UserEnd:        userEnd,
			AssistantStart: assistantStart,
			AssistantEnd:   assistantEnd,
			ConversationAt: memoryRawTurnTime(turn),
		}
		rendered = append(rendered, meta)
	}
	return memoryRenderedRaw{Content: b.String(), Turns: rendered}
}

func memoryRawTurnTime(turn MemoryTurn) string {
	if turn.OriginalConversationAt != "" {
		return turn.OriginalConversationAt
	}
	return turn.CreatedAt
}

// encodeMemoryRawMeta renders the raw row's meta JSON. Only parent Raw rows
// carry turn metadata; transcript chunks never call this helper.
func encodeMemoryRawMeta(turns []memoryRawTurnMeta, reference time.Time, original string) (string, error) {
	encoded := make([][]any, 0, len(turns))
	for _, turn := range turns {
		columns := []any{turn.UserStart, turn.UserEnd, turn.AssistantStart, turn.AssistantEnd, turn.ConversationAt}
		encoded = append(encoded, columns)
	}
	if len(encoded) == 0 {
		return "", nil
	}
	meta := map[string]any{"turns": encoded, "reference_at": reference}
	if original != "" {
		meta["original_conversation_at"] = original
	}
	data, err := json.Marshal(meta)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// decodeMemoryRawTurns restores the batch from a raw row's content and meta.
func decodeMemoryRawTurns(content, meta string) ([]MemoryTurn, memoryConversationClock, error) {
	if !utf8.ValidString(content) {
		return nil, memoryConversationClock{}, errors.New("memory raw: content is not valid UTF-8")
	}
	rawMeta := strings.TrimSpace(meta)
	if rawMeta == "" || rawMeta == "{}" {
		return nil, memoryConversationClock{}, errors.New("memory raw: missing meta.turns")
	}
	var envelope struct {
		Turns     [][]any   `json:"turns"`
		Reference time.Time `json:"reference_at"`
		Original  string    `json:"original_conversation_at"`
	}
	if err := json.Unmarshal([]byte(rawMeta), &envelope); err != nil {
		return nil, memoryConversationClock{}, fmt.Errorf("memory raw: decode meta.turns: %w", err)
	}
	if len(envelope.Turns) == 0 {
		return nil, memoryConversationClock{}, errors.New("memory raw: missing meta.turns")
	}
	turns := make([]MemoryTurn, 0, len(envelope.Turns))
	previousEnd := 0
	for index, columns := range envelope.Turns {
		turn, start, end, err := decodeMemoryTurn(content, columns, index)
		if err != nil {
			return nil, memoryConversationClock{}, err
		}
		if start < previousEnd {
			return nil, memoryConversationClock{}, errors.New("overlapping raw turn spans")
		}
		previousEnd = end
		turns = append(turns, turn)
	}
	return turns, memoryConversationClock{at: envelope.Reference, original: envelope.Original, valid: !envelope.Reference.IsZero()}, nil
}

func decodeMemoryTurn(content string, columns []any, index int) (MemoryTurn, int, int, error) {
	if len(columns) != 5 {
		return MemoryTurn{}, 0, 0, fmt.Errorf("memory raw: turn %d has invalid columns", index)
	}
	userStart, ok1 := memoryOffset(columns[0])
	userEnd, ok2 := memoryOffset(columns[1])
	assistantStart, ok3 := memoryOffset(columns[2])
	assistantEnd, ok4 := memoryOffset(columns[3])
	conversationAt, ok5 := columns[4].(string)
	if !ok1 || !ok2 || !ok3 || !ok4 || !ok5 {
		return MemoryTurn{}, 0, 0, fmt.Errorf("memory raw: turn %d has invalid fields", index)
	}
	if err := validateMemorySpan(content, userStart, userEnd); err != nil {
		return MemoryTurn{}, 0, 0, fmt.Errorf("memory raw: turn %d user span: %w", index, err)
	}
	if err := validateMemorySpan(content, assistantStart, assistantEnd); err != nil {
		return MemoryTurn{}, 0, 0, fmt.Errorf("memory raw: turn %d assistant span: %w", index, err)
	}
	turn := MemoryTurn{
		UserInput:     content[userStart:userEnd],
		AgentResponse: content[assistantStart:assistantEnd],
	}
	if assistantStart < userEnd {
		return MemoryTurn{}, 0, 0, errors.New("overlapping raw turn spans")
	}

	if conversationAt != "" {
		local, original, err := NormalizeConversationAt(conversationAt)
		if err != nil {
			return MemoryTurn{}, 0, 0, err
		}
		turn.CreatedAt, turn.OriginalConversationAt = local, original
	}
	return turn, userStart, assistantEnd, nil
}

func memoryOffset(value any) (int, bool) {
	n, ok := value.(float64)
	return int(n), ok && n >= 0 && n < math.MaxInt && math.Trunc(n) == n
}

func validateMemorySpan(content string, start, end int) error {
	if start < 0 || end < start || end > len(content) {
		return fmt.Errorf("range [%d,%d) is outside content length %d", start, end, len(content))
	}
	if start < len(content) && !utf8.RuneStart(content[start]) {
		return fmt.Errorf("start %d is not a UTF-8 boundary", start)
	}
	if end < len(content) && !utf8.RuneStart(content[end]) {
		return fmt.Errorf("end %d is not a UTF-8 boundary", end)
	}
	if !utf8.ValidString(content[start:end]) {
		return errors.New("range is not valid UTF-8")
	}
	return nil
}

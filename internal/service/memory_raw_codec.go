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
	"sort"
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
	Execution      map[string][][2]int
}

type memoryRenderedRaw struct {
	Content string
	Turns   []memoryRawTurnMeta
}

// renderMemoryRawContent renders a batch with the exact baseline transcript
// shape while recording each turn's answer spans. Optional execution evidence
// is appended inside its turn only when the input passes validation; malformed
// execution data is omitted without discarding the question and answer.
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
		if execution := normalizeMemoryTurnExecution(turn.Execution); len(execution) > 0 {
			meta.Execution = appendMemoryTurnExecution(&b, execution)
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

func validMemorySectionKind(kind string) bool {
	return kind != "" && strings.TrimSpace(kind) == kind && !strings.ContainsAny(kind, "[]\r\n") && utf8.ValidString(kind)
}

// Merge adjacent sections only. An intervening edit separates two reads,
// and repeated attempts remain visible in the text.
func normalizeMemoryTurnExecution(sections []MemoryExecutionSection) []MemoryExecutionSection {
	if len(sections) == 0 {
		return nil
	}
	var merged []MemoryExecutionSection
	for i := 0; i < len(sections); {
		kind := sections[i].Kind
		if !validMemorySectionKind(kind) {
			return nil
		}
		j := i
		var text strings.Builder
		for j < len(sections) && sections[j].Kind == kind {
			value := sections[j].Text
			if value == "" || !utf8.ValidString(value) {
				return nil
			}
			if j > i {
				text.WriteByte('\n')
			}
			text.WriteString(value)
			j++
		}
		merged = append(merged, MemoryExecutionSection{Kind: kind, Text: text.String()})
		i = j
	}
	return merged
}

func appendMemoryTurnExecution(b *strings.Builder, sections []MemoryExecutionSection) map[string][][2]int {
	spans := make(map[string][][2]int)
	for _, section := range sections {
		b.WriteString("\n[")
		b.WriteString(section.Kind)
		b.WriteString("]\n")
		start := b.Len()
		b.WriteString(section.Text)
		spans[section.Kind] = append(spans[section.Kind], [2]int{start, b.Len()})
	}
	return spans
}

// encodeMemoryRawMeta renders the raw row's meta JSON. Only parent Raw rows
// carry turn metadata; transcript chunks never call this helper.
func encodeMemoryRawMeta(turns []memoryRawTurnMeta, reference time.Time, original string) (string, error) {
	encoded := make([][]any, 0, len(turns))
	for _, turn := range turns {
		columns := []any{turn.UserStart, turn.UserEnd, turn.AssistantStart, turn.AssistantEnd, turn.ConversationAt}
		if execution := turn.Execution; execution != nil {
			columns = append(columns, execution)
		}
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

var errMissingRawTurns = errors.New("memory raw: missing meta.turns")

// decodeMemoryRawTurns restores the batch from a raw row's content and meta.
// Every range is validated against the full content and UTF-8 rune
// boundaries; an invalid optional execution object is ignored without
// discarding its valid question and answer.
func decodeMemoryRawTurns(content, meta string) ([]MemoryTurn, memoryConversationClock, error) {
	if !utf8.ValidString(content) {
		return nil, memoryConversationClock{}, errors.New("memory raw: content is not valid UTF-8")
	}
	rawMeta := strings.TrimSpace(meta)
	if rawMeta == "" || rawMeta == "{}" {
		return nil, memoryConversationClock{}, errMissingRawTurns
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
		if len(columns) == 6 {
			limit := len(content)
			if index+1 < len(envelope.Turns) {
				if next := envelope.Turns[index+1]; len(next) > 0 {
					limit, _ = memoryOffset(next[0])
				}
			}
			turn.Execution = decodeMemoryTurnExecution(content, columns[5], end, limit)
		}
		turns = append(turns, turn)
	}
	return turns, memoryConversationClock{at: envelope.Reference, original: envelope.Original, valid: !envelope.Reference.IsZero()}, nil
}

func decodeMemoryTurn(content string, columns []any, index int) (MemoryTurn, int, int, error) {
	if len(columns) < 5 || len(columns) > 6 {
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

func decodeMemoryTurnExecution(content string, raw any, lower, upper int) []MemoryExecutionSection {
	object, _ := raw.(map[string]any)
	type span struct {
		kind       string
		start, end int
	}
	var spans []span
	for kind, value := range object {
		ranges, _ := value.([]any)
		if !validMemorySectionKind(kind) || len(ranges) == 0 {
			return nil
		}
		for _, pair := range ranges {
			start, end, ok := decodeMemorySpanValue(pair)
			if !ok || start < lower || start >= end || end > upper || validateMemorySpan(content, start, end) != nil {
				return nil
			}
			spans = append(spans, span{kind, start, end})
		}
	}
	sort.Slice(spans, func(i, j int) bool { return spans[i].start < spans[j].start })
	var sections []MemoryExecutionSection
	for _, s := range spans {
		if s.start < lower {
			return nil
		}
		sections = append(sections, MemoryExecutionSection{Kind: s.kind, Text: content[s.start:s.end]})
		lower = s.end
	}
	return sections
}

func decodeMemorySpanValue(value any) (int, int, bool) {
	pair, ok := value.([]any)
	if !ok || len(pair) != 2 {
		return 0, 0, false
	}
	start, a := memoryOffset(pair[0])
	end, b := memoryOffset(pair[1])
	return start, end, a && b
}

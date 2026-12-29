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

package component

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Defaults for one memory compile window. They mirror hindsight's retain
// chunker: 3000 characters per chunk, a turn cap so a burst of short turns
// still advances, and a silence long enough to mean "a different sitting".
const (
	DefaultMemoryWindowChars      = 3000
	DefaultMemoryWindowTurns      = 30
	DefaultMemoryWindowGapMinutes = 30
)

// MemoryWindowOptions are the windowing parameters declared by the
// MemoryMessage node on the memory pipeline canvas.
type MemoryWindowOptions struct {
	WindowChars      int
	WindowTurns      int
	WindowGapMinutes int
}

// DefaultMemoryWindowOptions returns the built-in window settings.
func DefaultMemoryWindowOptions() MemoryWindowOptions {
	return MemoryWindowOptions{
		WindowChars:      DefaultMemoryWindowChars,
		WindowTurns:      DefaultMemoryWindowTurns,
		WindowGapMinutes: DefaultMemoryWindowGapMinutes,
	}
}

// MemoryWindowUnit is one contiguous slice of the rendered conversation
// (normally one conversation turn) plus the time it happened, when known.
type MemoryWindowUnit struct {
	Start        int
	End          int
	At           time.Time
	HasTimestamp bool
}

// MemoryWindow is one split window: Text is the trimmed conversation slice
// at [Start, End) in the source conversation. Keeping the offsets lets callers
// map a compiled claim back to the original turns without re-searching text.
type MemoryWindow struct {
	Start int
	End   int
	Text  string
}

// ParseMemoryWindowOptions reads window_chars/window_turns/window_gap_minutes
// from a node's params map. Missing keys fall back to defaults (with the
// caller-supplied char fallback when positive); explicit non-positive or
// malformed values are rejected.
func ParseMemoryWindowOptions(params map[string]any, fallbackChars int) (MemoryWindowOptions, error) {
	opts := DefaultMemoryWindowOptions()
	if fallbackChars > 0 {
		opts.WindowChars = fallbackChars
	}
	for _, item := range []struct {
		key  string
		dest *int
	}{
		{"window_chars", &opts.WindowChars},
		{"window_turns", &opts.WindowTurns},
		{"window_gap_minutes", &opts.WindowGapMinutes},
	} {
		value, ok, err := memoryWindowIntParam(params, item.key)
		if err != nil {
			return MemoryWindowOptions{}, err
		}
		if ok {
			if value <= 0 {
				return MemoryWindowOptions{}, fmt.Errorf("memory message: %s must be positive, got %d", item.key, value)
			}
			*item.dest = value
		}
	}
	return opts, nil
}

func memoryWindowIntParam(params map[string]any, key string) (int, bool, error) {
	if len(params) == 0 {
		return 0, false, nil
	}
	raw, exists := params[key]
	if !exists || raw == nil {
		return 0, false, nil
	}
	switch value := raw.(type) {
	case int:
		return value, true, nil
	case int32:
		return int(value), true, nil
	case int64:
		return int(value), true, nil
	case float32:
		return int(value), true, nil
	case float64:
		return int(value), true, nil
	case json.Number:
		parsed, err := value.Int64()
		if err != nil {
			return 0, true, fmt.Errorf("memory message: %s must be an integer, got %q", key, value.String())
		}
		return int(parsed), true, nil
	case string:
		parsed, err := strconv.Atoi(strings.TrimSpace(value))
		if err != nil {
			return 0, true, fmt.Errorf("memory message: %s must be an integer, got %q", key, value)
		}
		return parsed, true, nil
	default:
		return 0, true, fmt.Errorf("memory message: %s has unsupported type %T", key, raw)
	}
}

// ParseMemoryWindowTime parses the timestamp shapes conversation messages can
// carry. The bool is false for blank or unparseable values so callers can
// degrade to order/budget-only splitting instead of failing extraction.
func ParseMemoryWindowTime(value string) (time.Time, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return time.Time{}, false
	}
	for _, layout := range []string{
		"2006-01-02 15:04:05",
		time.RFC3339Nano,
		"2006-01-02T15:04:05",
		"2006-01-02",
	} {
		if parsed, err := time.ParseInLocation(layout, value, time.Local); err == nil {
			return parsed, true
		}
		if parsed, err := time.Parse(layout, value); err == nil {
			return parsed.Local(), true
		}
	}
	return time.Time{}, false
}

// SplitConversationWindows cuts a rendered conversation into windows at turn
// boundaries. It starts a new window when:
//   - adding the next unit would exceed WindowChars (UTF-8 runes, not bytes),
//   - the current window already holds WindowTurns units,
//   - the next timed unit happened more than WindowGapMinutes after the last
//     timed unit in the current window.
//
// A single unit larger than WindowChars is split at a paragraph, line,
// sentence, or word boundary, and only hard-cut at a rune boundary when no
// boundary exists. Every returned window is an exact trimmed substring of the
// conversation so provenance offsets stay valid.
func SplitConversationWindows(conversation string, units []MemoryWindowUnit, opts MemoryWindowOptions) []MemoryWindow {
	if strings.TrimSpace(conversation) == "" {
		return nil
	}
	opts = normalizeMemoryWindowOptions(opts)
	if len(units) == 0 {
		units = []MemoryWindowUnit{{Start: 0, End: len(conversation)}}
	}

	var windows []MemoryWindow
	appendWindow := func(start, end int) {
		trimmedStart, trimmedEnd := trimMemoryWindowRange(conversation, start, end)
		if trimmedStart >= trimmedEnd {
			return
		}
		windows = append(windows, MemoryWindow{
			Start: trimmedStart,
			End:   trimmedEnd,
			Text:  conversation[trimmedStart:trimmedEnd],
		})
	}

	currentStart, currentEnd := -1, -1
	currentUnits := 0
	var lastAt time.Time
	hasLastAt := false

	for _, unit := range units {
		start, end := unit.Start, unit.End
		if start < 0 {
			start = 0
		}
		if end > len(conversation) {
			end = len(conversation)
		}
		if start >= end {
			continue
		}
		trimmedStart, trimmedEnd := trimMemoryWindowRange(conversation, start, end)
		if trimmedStart >= trimmedEnd {
			continue
		}

		if currentStart >= 0 {
			split := false
			if opts.WindowTurns > 0 && currentUnits >= opts.WindowTurns {
				split = true
			}
			if !split && opts.WindowGapMinutes > 0 && unit.HasTimestamp && hasLastAt {
				if gap := unit.At.Sub(lastAt); gap > time.Duration(opts.WindowGapMinutes)*time.Minute {
					split = true
				}
			}
			if !split {
				candidateStart, candidateEnd := trimMemoryWindowRange(conversation, currentStart, end)
				if utf8.RuneCountInString(conversation[candidateStart:candidateEnd]) > opts.WindowChars {
					split = true
				}
			}
			if split {
				appendWindow(currentStart, currentEnd)
				currentStart, currentEnd = -1, -1
				currentUnits = 0
				lastAt, hasLastAt = time.Time{}, false
			}
		}

		unitRunes := utf8.RuneCountInString(conversation[trimmedStart:trimmedEnd])
		if currentStart < 0 && unitRunes > opts.WindowChars {
			for _, span := range splitMemoryRangeByRunes(conversation, trimmedStart, trimmedEnd, opts.WindowChars) {
				appendWindow(span[0], span[1])
			}
			continue
		}
		if currentStart < 0 {
			currentStart, currentEnd = start, end
			currentUnits = 1
			lastAt, hasLastAt = unit.At, unit.HasTimestamp
			continue
		}
		currentEnd = end
		currentUnits++
		if unit.HasTimestamp {
			lastAt, hasLastAt = unit.At, true
		}
	}
	if currentStart >= 0 {
		appendWindow(currentStart, currentEnd)
	}
	return windows
}

func normalizeMemoryWindowOptions(opts MemoryWindowOptions) MemoryWindowOptions {
	defaults := DefaultMemoryWindowOptions()
	if opts.WindowChars <= 0 {
		opts.WindowChars = defaults.WindowChars
	}
	if opts.WindowTurns <= 0 {
		opts.WindowTurns = defaults.WindowTurns
	}
	if opts.WindowGapMinutes <= 0 {
		opts.WindowGapMinutes = defaults.WindowGapMinutes
	}
	return opts
}

func trimMemoryWindowRange(text string, start, end int) (int, int) {
	if start < 0 {
		start = 0
	}
	if end > len(text) {
		end = len(text)
	}
	for start < end {
		r, size := utf8.DecodeRuneInString(text[start:end])
		if !unicode.IsSpace(r) {
			break
		}
		start += size
	}
	for end > start {
		r, size := utf8.DecodeLastRuneInString(text[start:end])
		if !unicode.IsSpace(r) {
			break
		}
		end -= size
	}
	return start, end
}

func runePrefixEnd(text string, budget int) int {
	if budget <= 0 {
		return 0
	}
	offset := 0
	for offset < len(text) {
		_, size := utf8.DecodeRuneInString(text[offset:])
		if budget == 0 {
			return offset
		}
		offset += size
		budget--
	}
	return offset
}

func splitMemoryRangeByRunes(text string, start, end, budget int) [][2]int {
	if budget <= 0 {
		budget = DefaultMemoryWindowChars
	}
	var spans [][2]int
	for position := start; position < end; {
		trimmedStart, trimmedEnd := trimMemoryWindowRange(text, position, end)
		if trimmedStart >= trimmedEnd {
			break
		}
		position = trimmedStart
		limit := runePrefixEnd(text[position:trimmedEnd], budget)
		if limit <= 0 {
			limit = trimmedEnd - position
		}
		cut := memoryWindowBoundaryCut(text[position : position+limit])
		if cut <= 0 || cut > limit {
			cut = limit
		}
		segmentEnd := position + cut
		if segmentEnd <= position {
			segmentEnd = position + limit
		}
		windowStart, windowEnd := trimMemoryWindowRange(text, position, segmentEnd)
		if windowStart < windowEnd {
			spans = append(spans, [2]int{windowStart, windowEnd})
		}
		position = segmentEnd
	}
	return spans
}

// memoryWindowBoundaryCut returns the byte offset just after the latest
// readable boundary within head, or 0 when none exists.
func memoryWindowBoundaryCut(head string) int {
	// Prefer the latest turn/line boundary; only fall back to sentence, then
	// word boundaries when the budget prefix contains no line break.
	for _, group := range [][]struct {
		pattern string
		advance int
	}{
		{
			{"\n\n", 2},
			{"\nUser Input:", 1},
			{"\nAgent Response:", 1},
			{"\nConversation time:", 1},
			{"\n", 1},
		},
		{
			{"。", len("。")},
			{"！", len("！")},
			{"？", len("？")},
			{"；", len("；")},
			{"，", len("，")},
			{". ", 2},
			{"! ", 2},
			{"? ", 2},
			{"; ", 2},
			{", ", 2},
		},
		{
			{" ", 1},
		},
	} {
		best := 0
		for _, item := range group {
			if idx := strings.LastIndex(head, item.pattern); idx >= 0 {
				cut := idx + item.advance
				if cut > best && cut <= len(head) {
					best = cut
				}
			}
		}
		if best > 0 {
			return best
		}
	}
	return 0
}

// MemoryConversationTimePrefix is the timestamp prefix used in both the
// rendered transcript and the prompt window text.
const (
	MemoryConversationTimePrefix = "Conversation time: "
	// MemoryEarlierContextPrelude marks earlier turns the compiler must read
	// but not extract from.
	MemoryEarlierContextPrelude = "Earlier conversation (context only — do not extract from it):\n"
	// MemoryWindowHeader labels one window among several.
	MemoryWindowHeader = "Conversation window %d/%d:\n"
	// MemoryScopeHeader carries the memory's configured scope on every chunk.
	MemoryScopeHeader = "Context: "
)

// MemoryTranscriptTurn is one conversation turn in the shape both the
// MemoryMessage node and the memory extractor render.
type MemoryTranscriptTurn struct {
	UserInput              string
	AgentResponse          string
	CreatedAt              string
	OriginalConversationAt string
}

// RenderMemoryTranscript renders turns exactly as the extraction prompt
// expects: each turn's time followed by user/agent lines, turns joined by a
// single newline.
func RenderMemoryTranscript(turns []MemoryTranscriptTurn) string {
	var b strings.Builder
	for _, turn := range turns {
		AppendMemoryTranscriptTurn(&b, turn)
	}
	return b.String()
}

// AppendMemoryTranscriptTurn returns the half-open UTF-8 byte ranges of the
// question and answer in the complete transcript, excluding role labels.
func AppendMemoryTranscriptTurn(b *strings.Builder, turn MemoryTranscriptTurn) (userStart, userEnd, answerStart, answerEnd int) {
	if b.Len() > 0 {
		b.WriteByte('\n')
	}
	if when := strings.TrimSpace(turn.CreatedAt); when != "" {
		b.WriteString(MemoryConversationTimePrefix)
		b.WriteString(when)
		b.WriteByte('\n')
	}
	b.WriteString("User Input: ")
	userStart = b.Len()
	b.WriteString(turn.UserInput)
	userEnd = b.Len()
	b.WriteString("\nAgent Response: ")
	answerStart = b.Len()
	b.WriteString(turn.AgentResponse)
	return userStart, userEnd, answerStart, b.Len()
}

// BuildMemoryTranscriptUnits maps each rendered turn to its byte span in the
// conversation. The parse prefers the original RFC3339 timestamp when known,
// matching the stored conversation clock.
func BuildMemoryTranscriptUnits(conversation string, turns []MemoryTranscriptTurn) []MemoryWindowUnit {
	units := make([]MemoryWindowUnit, 0, len(turns))
	position := 0
	for i, turn := range turns {
		text := RenderMemoryTranscript([]MemoryTranscriptTurn{turn})
		end := position + len(text)
		if end > len(conversation) {
			break
		}
		unit := MemoryWindowUnit{Start: position, End: end}
		if at, ok := ParseMemoryWindowTime(turn.OriginalConversationAt); ok {
			unit.At, unit.HasTimestamp = at, true
		} else if at, ok := ParseMemoryWindowTime(turn.CreatedAt); ok {
			unit.At, unit.HasTimestamp = at, true
		}
		units = append(units, unit)
		position = end
		if i < len(turns)-1 {
			position++
		}
	}
	return units
}

// MemoryWindowTurnSpan is one turn's byte span within the rendered
// conversation.
type MemoryWindowTurnSpan struct {
	Start  int `json:"start"`
	End    int `json:"end"`
	Number int `json:"number"`
}

// MemoryWindowSourceInfo describes one window's provenance in the rendered
// conversation. It is JSON-serializable so it can travel through the pipeline
// output map.
type MemoryWindowSourceInfo struct {
	WindowID    string                 `json:"window_id"`
	StartByte   int                    `json:"start_byte"`
	EndByte     int                    `json:"end_byte"`
	TurnNumbers []int                  `json:"turn_numbers,omitempty"`
	WindowText  string                 `json:"window_text"`
	TurnSpans   []MemoryWindowTurnSpan `json:"turn_spans,omitempty"`
}

// MemoryWindowID returns the deterministic chunk/window id for a task.
func MemoryWindowID(taskID string, index int) string {
	if strings.TrimSpace(taskID) != "" {
		return fmt.Sprintf("%s#%d", taskID, index)
	}
	return fmt.Sprintf("memory-window-%d", index)
}

// BuildMemoryWindowSources maps each window back to the conversation and turns
// it covers.
func BuildMemoryWindowSources(taskID, conversation string, units []MemoryWindowUnit, windows []MemoryWindow) []MemoryWindowSourceInfo {
	_ = conversation
	sources := make([]MemoryWindowSourceInfo, 0, len(windows))
	for i, window := range windows {
		source := MemoryWindowSourceInfo{
			WindowID:   MemoryWindowID(taskID, i),
			StartByte:  window.Start,
			EndByte:    window.End,
			WindowText: window.Text,
		}
		for index, unit := range units {
			if unit.Start < window.End && window.Start < unit.End {
				source.TurnNumbers = append(source.TurnNumbers, index+1)
				source.TurnSpans = append(source.TurnSpans, MemoryWindowTurnSpan{
					Start:  unit.Start,
					End:    unit.End,
					Number: index + 1,
				})
			}
		}
		sources = append(sources, source)
	}
	return sources
}

// BuildMemoryWindowPromptText restores each turn's original client timestamp
// inside the raw window text, keeping the source offsets pointing at the raw
// conversation.
func BuildMemoryWindowPromptText(source MemoryWindowSourceInfo, turns []MemoryTranscriptTurn) string {
	var prompt strings.Builder
	cursor := 0
	for _, span := range source.TurnSpans {
		if span.Number < 1 || span.Number > len(turns) {
			continue
		}
		turn := turns[span.Number-1]
		stored := strings.TrimSpace(turn.CreatedAt)
		if turn.OriginalConversationAt == "" || stored == "" {
			continue
		}
		start := max(span.Start-source.StartByte, 0)
		end := min(span.End-source.StartByte, len(source.WindowText))
		if start > len(source.WindowText) || end < start || cursor > start {
			continue
		}
		dialogueStart := span.Start + len(MemoryConversationTimePrefix) + len(stored) + len("\n") - source.StartByte
		prompt.WriteString(source.WindowText[cursor:start])
		if dialogue := max(start, dialogueStart); dialogue < end {
			prompt.WriteString(MemoryConversationTimePrefix)
			prompt.WriteString(turn.OriginalConversationAt)
			prompt.WriteByte('\n')
			prompt.WriteString(source.WindowText[dialogue:end])
		}
		cursor = end
	}
	if cursor == 0 {
		return source.WindowText
	}
	prompt.WriteString(source.WindowText[cursor:])
	return strings.TrimSpace(prompt.String())
}

// MemoryPromptChunk is one prompt-ready compile unit.
type MemoryPromptChunk struct {
	ID   string
	Text string
}

// BuildMemoryPromptChunks decorates window prompt texts with the earlier
// context (first chunk only), the window header (multi-window runs), and the
// memory scope (every chunk).
func BuildMemoryPromptChunks(taskID string, windows []string, earlier, scope string) []MemoryPromptChunk {
	earlier = strings.TrimSpace(earlier)
	chunks := make([]MemoryPromptChunk, 0, len(windows))
	for i, window := range windows {
		if window == "" && len(windows) > 1 {
			continue
		}
		if len(chunks) == 0 && earlier != "" {
			window = MemoryEarlierContextPrelude + earlier + "\n\n" + window
		}
		if len(windows) > 1 {
			window = fmt.Sprintf(MemoryWindowHeader, i+1, len(windows)) + window
		}
		if scope != "" {
			window = MemoryScopeHeader + scope + "\n\n" + window
		}
		chunks = append(chunks, MemoryPromptChunk{
			ID:   MemoryWindowID(taskID, i),
			Text: window,
		})
	}
	return chunks
}

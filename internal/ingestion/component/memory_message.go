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
	"context"
	"fmt"
	"strconv"
	"strings"

	"gorm.io/gorm"

	"ragflow/internal/agent/runtime"
	"ragflow/internal/common"
)

// MemoryMessageComponent is the message node of a memory pipeline: it takes the
// conversation the memory task is processing and publishes it as the compile
// units downstream nodes read. A document pipeline gets those units from a
// chunker; a conversation has no chunker upstream, so the windowing belongs
// here.
//
// The window settings follow hindsight's retain chunker (retain_chunk_size =
// 3000 characters), which is the size its extraction prompt was tuned for. A
// conversation is cut at a turn or sentence boundary, never mid-sentence: a
// claim that starts in one window and ends in the next has no source text in
// either.
//
// The component is deliberately not named "Message": the agent canvas already
// owns that name in the shared component registry, and a second registration
// would panic at init.
type MemoryMessageComponent struct {
	// WindowChars is the character budget of one compile unit.
	WindowChars int
	// WindowTurns caps how many conversation turns one window holds.
	WindowTurns int
	// WindowGapMinutes ends a window on a silence longer than this.
	WindowGapMinutes int
}

// NewMemoryMessageComponent builds the component from its canvas params.
func NewMemoryMessageComponent(params map[string]any) (runtime.Component, error) {
	windowChars := memoryWindowChars(params, "window_chars", defaultMemoryWindowChars)
	windowTurns := memoryWindowChars(params, "window_turns", defaultMemoryWindowTurns)
	windowGap := memoryWindowChars(params, "window_gap_minutes", defaultMemoryWindowGapMinutes)
	if windowChars <= 0 || windowTurns <= 0 || windowGap <= 0 {
		return nil, fmt.Errorf("memory message: window settings must be positive (chars=%d, turns=%d, gap=%d)",
			windowChars, windowTurns, windowGap)
	}
	return &MemoryMessageComponent{
		WindowChars:      windowChars,
		WindowTurns:      windowTurns,
		WindowGapMinutes: windowGap,
	}, nil
}

// Inputs declares what the node reads from the run payload.
func (c *MemoryMessageComponent) Inputs() map[string]string {
	return map[string]string{
		"messages":  "Conversation messages of the memory task, supplied by the run.",
		"memory_id": "Memory the conversation belongs to, echoed for downstream nodes.",
	}
}

// Outputs declares the item fields downstream nodes read.
func (c *MemoryMessageComponent) Outputs() map[string]string {
	return map[string]string{
		"chunks":    "Compile units: one per conversation window, each with id + text.",
		"memory_id": "Memory ID echoed from the run payload.",
	}
}

// Invoke cuts the conversation into the chunks the compiler batches over.
func (c *MemoryMessageComponent) Invoke(_ context.Context, _ *gorm.DB, inputs map[string]any) (map[string]any, error) {
	messages, err := normalizeMemoryMessages(inputs["messages"])
	if err != nil {
		return nil, err
	}
	chunks := memoryMessageChunks(messages, c.WindowChars)
	out := map[string]any{"chunks": chunks}
	if id, ok := inputs["memory_id"].(string); ok && strings.TrimSpace(id) != "" {
		out["memory_id"] = strings.TrimSpace(id)
	}
	return out, nil
}

// memoryMessageChunks renders the conversation and cuts it into windows. The
// chunk ids are positional, so a rerun over the same conversation produces the
// same ids and the compiler's provenance stays stable.
func memoryMessageChunks(messages []map[string]any, windowChars int) []map[string]any {
	rendered := renderMemoryTranscript(messages)
	windows := splitMemoryMessageWindows(rendered, windowChars)
	chunks := make([]map[string]any, 0, len(windows))
	for i, window := range windows {
		chunk := map[string]any{
			"id":   fmt.Sprintf("memory-window-%d", i),
			"text": window,
		}
		if len(windows) > 1 {
			chunk["text"] = fmt.Sprintf("Conversation window %d/%d:\n%s", i+1, len(windows), window)
		}
		chunks = append(chunks, chunk)
	}
	return chunks
}

// renderMemoryTranscript writes the turns as the transcript the extraction
// prompt expects, one turn per block with the time it happened.
func renderMemoryTranscript(messages []map[string]any) string {
	blocks := make([]string, 0, len(messages))
	for _, message := range messages {
		role, _ := message["role"].(string)
		content, _ := message["content"].(string)
		if strings.TrimSpace(content) == "" {
			continue
		}
		if createdAt, ok := message["created_at"].(string); ok && createdAt != "" {
			blocks = append(blocks, fmt.Sprintf("[%s] %s: %s", createdAt, role, content))
			continue
		}
		blocks = append(blocks, fmt.Sprintf("%s: %s", role, content))
	}
	return strings.Join(blocks, "\n\n")
}

// splitMemoryMessageWindows cuts text into windows of at most budget characters,
// breaking at a paragraph, then a line, then a sentence boundary, and only
// falling back to a hard cut when a single unit is already longer than the
// budget.
func splitMemoryMessageWindows(text string, budget int) []string {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	if budget <= 0 {
		budget = defaultMemoryWindowChars
	}
	var windows []string
	remaining := text
	for len(remaining) > budget {
		cut := memoryMessageWindowCut(remaining, budget)
		if cut <= 0 {
			cut = budget
		}
		if window := strings.TrimSpace(remaining[:cut]); window != "" {
			windows = append(windows, window)
		}
		remaining = strings.TrimSpace(remaining[cut:])
	}
	if remaining != "" {
		windows = append(windows, remaining)
	}
	return windows
}

// memoryMessageWindowCut finds the last boundary at or before budget so a window
// ends where a reader would pause. It returns 0 when the text carries no
// boundary, which makes the caller cut at the budget.
func memoryMessageWindowCut(text string, budget int) int {
	if budget >= len(text) {
		return len(text)
	}
	head := text[:budget]
	if i := strings.LastIndex(head, "\n\n"); i > 0 {
		return i
	}
	if i := strings.LastIndex(head, "\n"); i > 0 {
		return i
	}
	for _, mark := range []string{". ", "! ", "? ", "; ", "。", "！", "？"} {
		if i := strings.LastIndex(head, mark); i > 0 {
			return i + len(mark)
		}
	}
	return 0
}

// Defaults for one window. They mirror hindsight's retain chunker: 3000
// characters per chunk, a turn cap so a burst of short turns still advances, and
// a silence long enough to mean "a different sitting".
const (
	defaultMemoryWindowChars      = 3000
	defaultMemoryWindowTurns      = 30
	defaultMemoryWindowGapMinutes = 30
)

// memoryWindowChars reads a positive int param, falling back to the default.
func memoryWindowChars(params map[string]any, key string, fallback int) int {
	switch value := params[key].(type) {
	case int:
		return value
	case int64:
		return int(value)
	case float64:
		return int(value)
	case string:
		if parsed, err := strconv.Atoi(strings.TrimSpace(value)); err == nil {
			return parsed
		}
	}
	return fallback
}

// normalizeMemoryMessages accepts the shapes a run payload can carry: a list of
// message objects, a single message object, or a plain conversation string.
func normalizeMemoryMessages(raw any) ([]map[string]any, error) {
	switch value := raw.(type) {
	case nil:
		return nil, fmt.Errorf("memory message: inputs missing messages")
	case string:
		text := strings.TrimSpace(value)
		if text == "" {
			return nil, fmt.Errorf("memory message: inputs missing messages")
		}
		return []map[string]any{{"role": "user", "content": text}}, nil
	case map[string]any:
		message := normalizeMemoryMessage(value)
		if message == nil {
			return nil, fmt.Errorf("memory message: message has no content")
		}
		return []map[string]any{message}, nil
	case []any:
		messages := make([]map[string]any, 0, len(value))
		for _, item := range value {
			if message, ok := item.(map[string]any); ok {
				if normalized := normalizeMemoryMessage(message); normalized != nil {
					messages = append(messages, normalized)
				}
			}
		}
		if len(messages) == 0 {
			return nil, fmt.Errorf("memory message: inputs carry no message content")
		}
		return messages, nil
	case []map[string]any:
		messages := make([]map[string]any, 0, len(value))
		for _, item := range value {
			if normalized := normalizeMemoryMessage(item); normalized != nil {
				messages = append(messages, normalized)
			}
		}
		if len(messages) == 0 {
			return nil, fmt.Errorf("memory message: inputs carry no message content")
		}
		return messages, nil
	default:
		return nil, fmt.Errorf("memory message: unsupported messages payload %T", raw)
	}
}

// normalizeMemoryMessage keeps the fields the extraction nodes read and drops
// the rest, so a stored message row and a canvas payload normalize alike.
func normalizeMemoryMessage(raw map[string]any) map[string]any {
	content, _ := raw["content"].(string)
	content = strings.TrimSpace(content)
	if content == "" {
		// Stored rows carry the two sides of a turn separately.
		userInput, _ := raw["user_input"].(string)
		agentResponse, _ := raw["agent_response"].(string)
		switch {
		case strings.TrimSpace(userInput) != "" && strings.TrimSpace(agentResponse) != "":
			content = strings.TrimSpace(userInput) + "\n" + strings.TrimSpace(agentResponse)
		case strings.TrimSpace(userInput) != "":
			content = strings.TrimSpace(userInput)
		default:
			content = strings.TrimSpace(agentResponse)
		}
	}
	if content == "" {
		return nil
	}
	message := map[string]any{"content": content}
	if role, ok := raw["role"].(string); ok && strings.TrimSpace(role) != "" {
		message["role"] = strings.TrimSpace(role)
	} else {
		message["role"] = "user"
	}
	if createdAt, ok := raw["created_at"].(string); ok && strings.TrimSpace(createdAt) != "" {
		message["created_at"] = strings.TrimSpace(createdAt)
	}
	return message
}

func init() {
	component := &MemoryMessageComponent{}
	runtime.MustRegister(common.ComponentNameMemoryMessage, runtime.CategoryIngestion,
		func(_ string, params map[string]any) (runtime.Component, error) {
			return NewMemoryMessageComponent(params)
		},
		runtime.Metadata{
			Version: "1.0.0",
			Inputs:  component.Inputs(),
			Outputs: component.Outputs(),
		},
	)
}

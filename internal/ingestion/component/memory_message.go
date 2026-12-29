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
	"strings"

	"gorm.io/gorm"

	"ragflow/internal/agent/runtime"
	"ragflow/internal/common"
)

// MemoryConversationTimePrefix introduces the turn's clock in the rendered
// transcript both this node and the memory extractor hand to the compiler.
const MemoryConversationTimePrefix = "Conversation time: "

// MemoryMessageComponent is the message node of a memory pipeline: it takes the
// conversation the memory task is processing and publishes it as the compile
// units downstream nodes read. A document pipeline gets those units from a
// chunker; a conversation has no chunker upstream, so the windowing belongs
// here.
//
// The window settings follow hindsight's retain chunker (retain_chunk_size =
// 3000 characters), which is the size its extraction prompt was tuned for. A
// window ends at a turn, sentence, or line boundary, never mid-rune: a claim
// that starts in one window and ends in the next has no source text in either.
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

func (c *MemoryMessageComponent) windowOptions() MemoryWindowOptions {
	return MemoryWindowOptions{
		WindowChars:      c.WindowChars,
		WindowTurns:      c.WindowTurns,
		WindowGapMinutes: c.WindowGapMinutes,
	}
}

// NewMemoryMessageComponent builds the component from its canvas params.
func NewMemoryMessageComponent(params map[string]any) (runtime.Component, error) {
	opts, err := ParseMemoryWindowOptions(params, DefaultMemoryWindowChars)
	if err != nil {
		return nil, err
	}
	return &MemoryMessageComponent{
		WindowChars:      opts.WindowChars,
		WindowTurns:      opts.WindowTurns,
		WindowGapMinutes: opts.WindowGapMinutes,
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

// memoryMessageEntry is one rendered conversation block (normally one turn)
// plus its timestamp used by the gap splitter.
type memoryMessageEntry struct {
	text         string
	at           string
	hasTimestamp bool
}

// Invoke cuts the conversation into the chunks the compiler batches over.
func (c *MemoryMessageComponent) Invoke(_ context.Context, _ *gorm.DB, inputs map[string]any) (map[string]any, error) {
	entries, err := normalizeMemoryMessageEntries(inputs["messages"])
	if err != nil {
		return nil, err
	}
	chunks := memoryMessageChunks(entries, c.windowOptions())
	out := map[string]any{"chunks": chunks}
	if id, ok := inputs["memory_id"].(string); ok && strings.TrimSpace(id) != "" {
		out["memory_id"] = strings.TrimSpace(id)
	}
	return out, nil
}

// memoryMessageChunks renders the conversation and cuts it into windows. The
// chunk ids are positional, so a rerun over the same conversation produces the
// same ids and the compiler's provenance stays stable.
func memoryMessageChunks(entries []memoryMessageEntry, opts MemoryWindowOptions) []map[string]any {
	conversation, units := renderMemoryMessageEntries(entries)
	windows := SplitConversationWindows(conversation, units, opts)
	chunks := make([]map[string]any, 0, len(windows))
	for i, window := range windows {
		text := window.Text
		if len(windows) > 1 {
			text = fmt.Sprintf("Conversation window %d/%d:\n%s", i+1, len(windows), text)
		}
		chunks = append(chunks, map[string]any{
			"id":   fmt.Sprintf("memory-window-%d", i),
			"text": text,
		})
	}
	return chunks
}

// renderMemoryMessageEntries joins the rendered blocks with a blank line and
// keeps each block's byte span so the shared window splitter can cut only at
// turn boundaries (unless one block alone exceeds the character budget).
func renderMemoryMessageEntries(entries []memoryMessageEntry) (string, []MemoryWindowUnit) {
	var builder strings.Builder
	units := make([]MemoryWindowUnit, 0, len(entries))
	for _, entry := range entries {
		text := strings.TrimSpace(entry.text)
		if text == "" {
			continue
		}
		if builder.Len() > 0 {
			builder.WriteString("\n\n")
		}
		start := builder.Len()
		builder.WriteString(text)
		unit := MemoryWindowUnit{Start: start, End: builder.Len()}
		if entry.hasTimestamp {
			if at, ok := ParseMemoryWindowTime(entry.at); ok {
				unit.At, unit.HasTimestamp = at, true
			}
		}
		units = append(units, unit)
	}
	return builder.String(), units
}

func normalizeMemoryMessageEntries(raw any) ([]memoryMessageEntry, error) {
	switch value := raw.(type) {
	case nil:
		return nil, fmt.Errorf("memory message: inputs missing messages")
	case string:
		text := strings.TrimSpace(value)
		if text == "" {
			return nil, fmt.Errorf("memory message: inputs missing messages")
		}
		return []memoryMessageEntry{{text: "User Input: " + text}}, nil
	case map[string]any:
		entry, ok := normalizeMemoryMessageEntry(value)
		if !ok {
			return nil, fmt.Errorf("memory message: message has no content")
		}
		return []memoryMessageEntry{entry}, nil
	case []any:
		entries := make([]memoryMessageEntry, 0, len(value))
		for _, item := range value {
			message, ok := item.(map[string]any)
			if !ok {
				continue
			}
			if entry, ok := normalizeMemoryMessageEntry(message); ok {
				entries = append(entries, entry)
			}
		}
		if len(entries) == 0 {
			return nil, fmt.Errorf("memory message: inputs carry no message content")
		}
		return entries, nil
	case []map[string]any:
		entries := make([]memoryMessageEntry, 0, len(value))
		for _, item := range value {
			if entry, ok := normalizeMemoryMessageEntry(item); ok {
				entries = append(entries, entry)
			}
		}
		if len(entries) == 0 {
			return nil, fmt.Errorf("memory message: inputs carry no message content")
		}
		return entries, nil
	default:
		return nil, fmt.Errorf("memory message: unsupported messages payload %T", raw)
	}
}

// normalizeMemoryMessageEntry renders one message row into the transcript
// shape the compiler reads. Stored memory rows carry user_input and
// agent_response separately; chat-style messages carry role and content. Both
// keep created_at so the splitter can break windows at long silences.
func normalizeMemoryMessageEntry(raw map[string]any) (memoryMessageEntry, bool) {
	createdAt, _ := raw["created_at"].(string)
	if strings.TrimSpace(createdAt) == "" {
		createdAt, _ = raw["conversation_at"].(string)
	}
	createdAt = strings.TrimSpace(createdAt)

	content, _ := raw["content"].(string)
	content = strings.TrimSpace(content)
	userInput, _ := raw["user_input"].(string)
	agentResponse, _ := raw["agent_response"].(string)
	userInput = strings.TrimSpace(userInput)
	agentResponse = strings.TrimSpace(agentResponse)

	var lines []string
	if createdAt != "" {
		lines = append(lines, MemoryConversationTimePrefix+createdAt)
	}
	switch {
	case userInput != "" || agentResponse != "":
		if userInput != "" {
			lines = append(lines, "User Input: "+userInput)
		}
		if agentResponse != "" {
			lines = append(lines, "Agent Response: "+agentResponse)
		}
	case content != "":
		role, _ := raw["role"].(string)
		switch strings.ToLower(strings.TrimSpace(role)) {
		case "", "user":
			lines = append(lines, "User Input: "+content)
		case "assistant", "agent", "ai":
			lines = append(lines, "Agent Response: "+content)
		default:
			lines = append(lines, strings.ToLower(strings.TrimSpace(role))+": "+content)
		}
	}
	if len(lines) == 0 {
		return memoryMessageEntry{}, false
	}
	entry := memoryMessageEntry{text: strings.Join(lines, "\n")}
	if _, ok := ParseMemoryWindowTime(createdAt); ok {
		entry.at, entry.hasTimestamp = createdAt, true
	}
	return entry, true
}

func init() {
	component := &MemoryMessageComponent{
		WindowChars:      DefaultMemoryWindowChars,
		WindowTurns:      DefaultMemoryWindowTurns,
		WindowGapMinutes: DefaultMemoryWindowGapMinutes,
	}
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

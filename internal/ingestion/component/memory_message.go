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
	"encoding/json"
	"fmt"
	"strings"

	"gorm.io/gorm"

	"ragflow/internal/agent/runtime"
	"ragflow/internal/common"
	"ragflow/internal/ingestion/component/globals"
)

// MemoryMessageComponent is the message node of a memory pipeline: it takes the
// conversation the memory task is processing and publishes it as the compile
// units downstream nodes read. A document pipeline gets those units from a
// chunker; a conversation has no chunker upstream, so the windowing belongs
// here.
//
// The window settings follow hindsight's retain chunker (retain_chunk_size =
// 3000 characters), which is the size its extraction prompt was tuned for. A
// window ends at a turn, sentence, or line boundary, never mid-rune.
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
		"messages":        "Conversation messages of the memory task, supplied by the run.",
		"memory_id":       "Memory the conversation belongs to, echoed for downstream nodes.",
		"task_id":         "Memory task id, used for deterministic window/chunk ids.",
		"earlier_context": "Optional earlier session context attached to the first chunk.",
		"scope":           "Optional memory scope attached to every chunk.",
	}
}

// Outputs declares the item fields downstream nodes read.
func (c *MemoryMessageComponent) Outputs() map[string]string {
	return map[string]string{
		"chunks":         "Compile units: one per conversation window, each with id + text.",
		"window_sources": "JSON provenance metadata for every window.",
		"memory_id":      "Memory ID echoed from the run payload.",
	}
}

// Invoke cuts the conversation into the prompt chunks the compiler consumes
// and exposes each window's provenance offsets for the extraction worker.
func (c *MemoryMessageComponent) Invoke(ctx context.Context, _ *gorm.DB, inputs map[string]any) (map[string]any, error) {
	turns, err := normalizeMemoryTranscriptTurns(inputs["messages"])
	if err != nil {
		taskID := componentMemoryTaskID(ctx, inputs)
		if taskID == "" {
			return nil, err
		}
		// A memory task with no usable turns still reaches the compiler as one
		// empty window, matching the legacy extraction path so model/template
		// errors surface instead of a message-shape error.
		turns = nil
	}
	taskID := componentMemoryTaskID(ctx, inputs)
	earlier, _ := inputs["earlier_context"].(string)
	scope, _ := inputs["scope"].(string)

	conversation := RenderMemoryTranscript(turns)
	units := BuildMemoryTranscriptUnits(conversation, turns)
	windows := SplitConversationWindows(conversation, units, c.windowOptions())
	if len(windows) == 0 && taskID != "" {
		windows = []MemoryWindow{{Start: 0, End: 0, Text: ""}}
	}
	sources := BuildMemoryWindowSources(taskID, conversation, units, windows)
	promptWindows := make([]string, len(sources))
	for i, source := range sources {
		promptWindows[i] = BuildMemoryWindowPromptText(source, turns)
	}
	promptChunks := BuildMemoryPromptChunks(taskID, promptWindows, earlier, scope)
	chunks := make([]map[string]any, 0, len(promptChunks))
	for _, chunk := range promptChunks {
		chunks = append(chunks, map[string]any{
			"id":   chunk.ID,
			"text": chunk.Text,
		})
	}
	encodedSources, err := json.Marshal(sources)
	if err != nil {
		return nil, fmt.Errorf("memory message: encode window sources: %w", err)
	}
	out := map[string]any{
		"chunks":         chunks,
		"window_sources": string(encodedSources),
	}
	if id, ok := inputs["memory_id"].(string); ok && strings.TrimSpace(id) != "" {
		out["memory_id"] = strings.TrimSpace(id)
	}
	return out, nil
}

func componentMemoryTaskID(ctx context.Context, inputs map[string]any) string {
	if id, ok := inputs["task_id"].(string); ok && strings.TrimSpace(id) != "" {
		return strings.TrimSpace(id)
	}
	if id := globals.TaskID(ctx); id != "" {
		return id
	}
	return ""
}

func normalizeMemoryTranscriptTurns(raw any) ([]MemoryTranscriptTurn, error) {
	switch value := raw.(type) {
	case nil:
		return nil, fmt.Errorf("memory message: inputs missing messages")
	case string:
		text := strings.TrimSpace(value)
		if text == "" {
			return nil, fmt.Errorf("memory message: inputs missing messages")
		}
		return []MemoryTranscriptTurn{{UserInput: text}}, nil
	case map[string]any:
		turn, ok := normalizeMemoryTranscriptTurn(value)
		if !ok {
			return nil, fmt.Errorf("memory message: message has no content")
		}
		return []MemoryTranscriptTurn{turn}, nil
	case []any:
		turns := make([]MemoryTranscriptTurn, 0, len(value))
		for _, item := range value {
			message, ok := item.(map[string]any)
			if !ok {
				continue
			}
			if turn, ok := normalizeMemoryTranscriptTurn(message); ok {
				turns = append(turns, turn)
			}
		}
		if len(turns) == 0 {
			return nil, fmt.Errorf("memory message: inputs carry no message content")
		}
		return turns, nil
	case []map[string]any:
		turns := make([]MemoryTranscriptTurn, 0, len(value))
		for _, item := range value {
			if turn, ok := normalizeMemoryTranscriptTurn(item); ok {
				turns = append(turns, turn)
			}
		}
		if len(turns) == 0 {
			return nil, fmt.Errorf("memory message: inputs carry no message content")
		}
		return turns, nil
	default:
		return nil, fmt.Errorf("memory message: unsupported messages payload %T", raw)
	}
}

func normalizeMemoryTranscriptTurn(raw map[string]any) (MemoryTranscriptTurn, bool) {
	createdAt, _ := raw["created_at"].(string)
	if strings.TrimSpace(createdAt) == "" {
		createdAt, _ = raw["conversation_at"].(string)
	}
	original, _ := raw["original_conversation_at"].(string)
	createdAt = strings.TrimSpace(createdAt)
	original = strings.TrimSpace(original)

	userInput, _ := raw["user_input"].(string)
	agentResponse, _ := raw["agent_response"].(string)
	if strings.TrimSpace(userInput) != "" || strings.TrimSpace(agentResponse) != "" {
		return MemoryTranscriptTurn{
			UserInput:              userInput,
			AgentResponse:          agentResponse,
			CreatedAt:              createdAt,
			OriginalConversationAt: original,
		}, true
	}
	content, _ := raw["content"].(string)
	content = strings.TrimSpace(content)
	if content == "" {
		return MemoryTranscriptTurn{}, false
	}
	role, _ := raw["role"].(string)
	switch strings.ToLower(strings.TrimSpace(role)) {
	case "", "user":
		return MemoryTranscriptTurn{UserInput: content, CreatedAt: createdAt, OriginalConversationAt: original}, true
	case "assistant", "agent", "ai":
		return MemoryTranscriptTurn{AgentResponse: content, CreatedAt: createdAt, OriginalConversationAt: original}, true
	default:
		return MemoryTranscriptTurn{UserInput: strings.ToLower(strings.TrimSpace(role)) + ": " + content, CreatedAt: createdAt, OriginalConversationAt: original}, true
	}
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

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

// MemoryMessageComponent is the entry node of a memory pipeline. A document
// pipeline starts at File, which resolves a stored document; a memory pipeline
// has no document, so it starts at the conversation the memory task is
// processing and publishes it as items for the extraction nodes downstream.
//
// The component is deliberately not named "Message": the agent canvas already
// owns that name in the shared component registry, and a second registration
// would panic at init.
type MemoryMessageComponent struct{}

// NewMemoryMessageComponent builds the component from its canvas params.
func NewMemoryMessageComponent(_ map[string]any) (runtime.Component, error) {
	return &MemoryMessageComponent{}, nil
}

// Inputs declares what the entry node reads from the run payload.
func (c *MemoryMessageComponent) Inputs() map[string]string {
	return map[string]string{
		"messages":  "Conversation messages of the memory task, supplied by the run.",
		"memory_id": "Memory the conversation belongs to, echoed for downstream nodes.",
	}
}

// Outputs declares the item fields downstream nodes read.
func (c *MemoryMessageComponent) Outputs() map[string]string {
	return map[string]string{
		"messages":  "Normalized conversation messages ({role, content, created_at}).",
		"memory_id": "Memory ID echoed from the run payload.",
	}
}

// Invoke normalizes the conversation into message items.
func (c *MemoryMessageComponent) Invoke(_ context.Context, _ *gorm.DB, inputs map[string]any) (map[string]any, error) {
	messages, err := normalizeMemoryMessages(inputs["messages"])
	if err != nil {
		return nil, err
	}
	out := map[string]any{"messages": messages}
	if id, ok := inputs["memory_id"].(string); ok && strings.TrimSpace(id) != "" {
		out["memory_id"] = strings.TrimSpace(id)
	}
	return out, nil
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

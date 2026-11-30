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
	"testing"

	"ragflow/internal/agent/runtime"
	"ragflow/internal/common"
)

func TestMemoryMessageComponentNormalizesMessages(t *testing.T) {
	component, err := NewMemoryMessageComponent(nil)
	if err != nil {
		t.Fatalf("new component: %v", err)
	}

	out, err := component.Invoke(context.Background(), nil, map[string]any{
		"messages": []any{
			map[string]any{"role": "user", "content": "I like tea"},
			// A stored memory row carries the two sides of a turn separately.
			map[string]any{"user_input": "hi", "agent_response": "hello"},
			// Blank messages are dropped instead of producing empty items.
			map[string]any{"content": "   "},
		},
		"memory_id": "mem-1",
	})
	if err != nil {
		t.Fatalf("invoke: %v", err)
	}

	messages, ok := out["messages"].([]map[string]any)
	if !ok {
		t.Fatalf("messages has type %T", out["messages"])
	}
	if len(messages) != 2 {
		t.Fatalf("got %d messages, want 2: %#v", len(messages), messages)
	}
	if messages[0]["content"] != "I like tea" || messages[0]["role"] != "user" {
		t.Errorf("first message = %#v", messages[0])
	}
	if messages[1]["content"] != "hi\nhello" || messages[1]["role"] != "user" {
		t.Errorf("second message = %#v", messages[1])
	}
	if out["memory_id"] != "mem-1" {
		t.Errorf("memory_id = %v", out["memory_id"])
	}
}

func TestMemoryMessageComponentAcceptsPlainConversation(t *testing.T) {
	component, err := NewMemoryMessageComponent(nil)
	if err != nil {
		t.Fatalf("new component: %v", err)
	}

	out, err := component.Invoke(context.Background(), nil, map[string]any{
		"messages": "user: I like tea",
	})
	if err != nil {
		t.Fatalf("invoke: %v", err)
	}
	messages := out["messages"].([]map[string]any)
	if len(messages) != 1 || messages[0]["content"] != "user: I like tea" {
		t.Fatalf("messages = %#v", messages)
	}
}

func TestMemoryMessageComponentRejectsEmptyInput(t *testing.T) {
	component, err := NewMemoryMessageComponent(nil)
	if err != nil {
		t.Fatalf("new component: %v", err)
	}

	for name, inputs := range map[string]map[string]any{
		"missing":     {},
		"blank text":  {"messages": "  "},
		"empty list":  {"messages": []any{}},
		"empty entry": {"messages": []any{map[string]any{"content": ""}}},
	} {
		if _, err := component.Invoke(context.Background(), nil, inputs); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

func TestMemoryMessageComponentIsRegisteredAsIngestion(t *testing.T) {
	_, category, metadata, ok := runtime.DefaultRegistry.Lookup(common.ComponentNameMemoryMessage)
	if !ok {
		t.Fatalf("%q is not registered", common.ComponentNameMemoryMessage)
	}
	if category != runtime.CategoryIngestion {
		t.Errorf("category = %v, want ingestion", category)
	}
	if metadata.Version == "" {
		t.Error("registration carries no version")
	}
	if _, ok := metadata.Outputs["messages"]; !ok {
		t.Error("registration does not declare the messages output")
	}
}

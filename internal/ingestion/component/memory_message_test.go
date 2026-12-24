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

func TestMemoryMessageComponentRendersChunks(t *testing.T) {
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

	chunks, ok := out["chunks"].([]map[string]any)
	if !ok {
		t.Fatalf("chunks has type %T", out["chunks"])
	}
	if len(chunks) != 1 {
		t.Fatalf("got %d chunks, want 1: %#v", len(chunks), chunks)
	}
	if chunks[0]["id"] != "memory-window-0" {
		t.Errorf("chunk id = %v", chunks[0]["id"])
	}
	if want := "user: I like tea\n\nuser: hi\nhello"; chunks[0]["text"] != want {
		t.Errorf("chunk text = %q, want %q", chunks[0]["text"], want)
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
		"messages": "I like tea",
	})
	if err != nil {
		t.Fatalf("invoke: %v", err)
	}
	chunks, ok := out["chunks"].([]map[string]any)
	if !ok {
		t.Fatalf("chunks has type %T", out["chunks"])
	}
	if len(chunks) != 1 || chunks[0]["text"] != "user: I like tea" {
		t.Fatalf("chunks = %#v", chunks)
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
	if _, ok := metadata.Outputs["chunks"]; !ok {
		t.Error("registration does not declare the chunks output")
	}
}

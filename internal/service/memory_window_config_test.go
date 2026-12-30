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
	"strings"
	"testing"

	"ragflow/internal/ingestion/component"
)

func TestMemoryPipelineTemplateWindowDefaults(t *testing.T) {
	params := memoryMessageNodeParams(t, "memory_facts")
	for _, key := range []string{"window_chars", "window_turns", "window_gap_minutes"} {
		if _, ok := params[key]; !ok {
			t.Fatalf("builtin MemoryMessage params missing %s: %#v", key, params)
		}
	}
	opts, err := component.ParseMemoryWindowOptions(params, 1)
	if err != nil {
		t.Fatalf("parse template params: %v", err)
	}
	if opts.WindowChars != component.DefaultMemoryWindowChars ||
		opts.WindowTurns != component.DefaultMemoryWindowTurns ||
		opts.WindowGapMinutes != component.DefaultMemoryWindowGapMinutes {
		t.Fatalf("template window options = %+v, want 3000/30/30", opts)
	}
}

func memoryMessageNodeObj(t *testing.T, kind string) map[string]any {
	t.Helper()
	dsl := memoryPipelineDSLForKind(kind)
	components, _ := dsl["components"].(map[string]any)
	for _, raw := range components {
		comp, _ := raw.(map[string]any)
		obj, _ := comp["obj"].(map[string]any)
		name, _ := obj["component_name"].(string)
		if strings.EqualFold(strings.TrimSpace(name), "MemoryMessage") {
			return obj
		}
	}
	t.Fatalf("memory pipeline %q has no MemoryMessage node", kind)
	return nil
}

func memoryMessageNodeParams(t *testing.T, kind string) map[string]any {
	t.Helper()
	params, _ := memoryMessageNodeObj(t, kind)["params"].(map[string]any)
	if len(params) == 0 {
		t.Fatalf("memory pipeline %q MemoryMessage node has no params", kind)
	}
	return params
}

func setMemoryMessageNodeParams(t *testing.T, kind string, params map[string]any) {
	t.Helper()
	obj := memoryMessageNodeObj(t, kind)
	previous := obj["params"]
	obj["params"] = params
	t.Cleanup(func() {
		obj["params"] = previous
	})
}

func TestSplitMemoryWindowsWithTurnsHonorsTurnCapAndSilenceGap(t *testing.T) {
	turns := []MemoryTurn{
		{UserInput: "one", AgentResponse: "ok", CreatedAt: "2026-01-01 10:00:00"},
		{UserInput: "two", AgentResponse: "ok", CreatedAt: "2026-01-01 10:01:00"},
		{UserInput: "three", AgentResponse: "ok", CreatedAt: "2026-01-01 10:02:00"},
	}
	conversation := component.RenderMemoryTranscript(toComponentTranscriptTurns(turns))
	units := component.BuildMemoryTranscriptUnits(conversation, toComponentTranscriptTurns(turns))
	windows := component.SplitConversationWindows(conversation, units, component.MemoryWindowOptions{
		WindowChars: 3000, WindowTurns: 2, WindowGapMinutes: 30,
	})
	if len(windows) != 2 {
		t.Fatalf("turn-cap windows = %d, want 2: %#v", len(windows), windows)
	}
	if windows[0].Text == "" || windows[1].Text == "" {
		t.Fatalf("empty window in %#v", windows)
	}

	gapped := []MemoryTurn{
		{UserInput: "early", AgentResponse: "ok", CreatedAt: "2026-01-01 10:00:00"},
		{UserInput: "late", AgentResponse: "ok", CreatedAt: "2026-01-01 12:00:00"},
	}
	gapConversation := component.RenderMemoryTranscript(toComponentTranscriptTurns(gapped))
	gapUnits := component.BuildMemoryTranscriptUnits(gapConversation, toComponentTranscriptTurns(gapped))
	gapWindows := component.SplitConversationWindows(gapConversation, gapUnits, component.MemoryWindowOptions{
		WindowChars: 3000, WindowTurns: 30, WindowGapMinutes: 30,
	})
	if len(gapWindows) != 2 {
		t.Fatalf("silence-gap windows = %d, want 2: %#v", len(gapWindows), gapWindows)
	}
	if sources := component.BuildMemoryWindowSources("task-1", gapConversation, gapUnits, gapWindows); len(sources) != 2 {
		t.Fatalf("sources = %d, want 2: %#v", len(sources), sources)
	}
}

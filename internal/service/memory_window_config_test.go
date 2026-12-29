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
	"testing"

	"ragflow/internal/ingestion/component"
	"ragflow/internal/server/config"
)

func TestResolveMemoryWindowOptionsReadsPipelineNode(t *testing.T) {
	defaults := config.DefaultMemoryIngestConfig()
	dsl := memoryPipelineDSLForKind("memory_facts")
	if dsl == nil || len(memoryMessageParamsFromDSL(dsl)) == 0 {
		t.Fatal("builtin memory pipeline template did not expose MemoryMessage params")
	}
	opts := resolveMemoryWindowOptions("memory_facts", config.MemoryIngestConfig{WindowChars: defaults.WindowChars})
	if opts.WindowChars != component.DefaultMemoryWindowChars ||
		opts.WindowTurns != component.DefaultMemoryWindowTurns ||
		opts.WindowGapMinutes != component.DefaultMemoryWindowGapMinutes {
		t.Fatalf("resolved opts = %+v, want template defaults", opts)
	}

	overridden := defaults
	overridden.WindowChars = 123
	opts = resolveMemoryWindowOptions("memory_facts", overridden)
	if opts.WindowChars != 123 {
		t.Fatalf("explicit config WindowChars was ignored: %+v", opts)
	}
}

func TestMemoryMessageParamsFromDSL(t *testing.T) {
	dsl := map[string]any{
		"components": map[string]any{
			"MemoryMessage:memory_facts": map[string]any{
				"obj": map[string]any{
					"component_name": "MemoryMessage",
					"params": map[string]any{
						"window_chars":       json.Number("1200"),
						"window_turns":       json.Number("7"),
						"window_gap_minutes": "15",
					},
				},
			},
		},
	}
	params := memoryMessageParamsFromDSL(dsl)
	opts, err := component.ParseMemoryWindowOptions(params, 0)
	if err != nil {
		t.Fatalf("parse params: %v", err)
	}
	if opts.WindowChars != 1200 || opts.WindowTurns != 7 || opts.WindowGapMinutes != 15 {
		t.Fatalf("parsed opts = %+v, want 1200/7/15", opts)
	}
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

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
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"ragflow/internal/entity"
	"ragflow/internal/memoryagent"
	"ragflow/internal/server/config"
)

func intPtr(v int) *int { return &v }

func TestAgentFactsChunksFiltersCompressesBoundsAndTracksSources(t *testing.T) {
	turns := []MemoryTurn{
		{
			UserInput: "fix the retry behavior", AgentResponse: "done",
			CreatedAt: "2026-12-24 10:00:00", OriginalConversationAt: "2026-12-24T10:00:00+08:00",
			Progress: []string{"public step one", "public step two", "p3", "p4", "p5", "p6", "p7", "p8"},
			Execution: []memoryagent.ExecutionItem{
				{Type: "read", Path: "ok.go", Status: "completed", Output: "normal read body"},
				{Type: "read", Path: "bad.go", Status: "failed", Error: "permission denied"},
				{Type: "search", Query: "nomatch", Status: "completed", Output: "No matches found"},
				{Type: "search", Query: "boom", Status: "failed", Error: "search backend failed"},
				{Type: "test", Command: "go test ./...", Status: "failed", Error: "first failure Bearer abcdefghijklmnopqrstuvwxyz", Output: "--- FAIL: TestOne"},
				{Type: "test", Command: "go test ./...", Status: "failed", Error: "second failure", Output: "--- FAIL: TestTwo"},
				{Type: "test", Command: "go test ./...", Status: "completed", Output: "PASS final verification"},
				{Type: "edit", Path: "failed.go", Status: "failed", Diff: "+bad"},
				{Type: "edit", Path: "ok.go", Status: "completed", Added: intPtr(1), Removed: intPtr(1), Symbols: []string{"NewFn"}, Diff: "+func NewFn() {}"},
				{Type: "tool", Tool: "mcp__ragflow__memory_search_facts", Status: "completed", Input: "query secret", Output: "SECRET RECALL BODY"},
				{Type: "mcp", Tool: "external__lookup", Status: "completed", Input: "q", Summary: "external summary", Output: "external body"},
				{Type: "subagent", AgentType: "explore", Task: "inspect", Status: "completed", Summary: "agent report text", Output: "evidence"},
				{Type: "tool", Tool: "custom_tool", Status: "completed", Input: "input x", Output: "custom output"},
			},
		},
		{
			UserInput: "long task raw user input", AgentResponse: "long done",
			CreatedAt: "2026-12-24 10:01:00",
		},
	}
	var longItems []memoryagent.ExecutionItem
	for i := 0; i < 30; i++ {
		longItems = append(longItems, memoryagent.ExecutionItem{
			Type: "test", Command: fmt.Sprintf("go test ./pkg%d/...", i), Status: "completed",
			Output: strings.Repeat("x", 240),
		})
	}
	turns[1].Execution = longItems
	before, _ := json.Marshal(turns)

	chunks, sources := agentFactsChunks("task-1", turns, "earlier turn", "scope")
	if len(chunks) < 2 {
		t.Fatalf("long turn did not split into multiple windows: %d", len(chunks))
	}
	var all strings.Builder
	for _, chunk := range chunks {
		all.WriteString(chunk.Text)
		all.WriteString("\n")
	}
	text := all.String()
	for _, want := range []string{"fix the retry behavior", "Assistant Progress:", "public step one", "bad.go", "permission denied", "boom", "search backend failed", "first failure", "PASS final verification", "ok.go", "func NewFn", "MCP external__lookup", "external summary", "explore report", "agent report text", "custom_tool", "custom output", "input x"} {
		if !strings.Contains(text, want) {
			t.Fatalf("facts input missing %q:\n%s", want, text)
		}
	}
	for _, drop := range []string{"normal read body", "No matches found", "failed.go", "second failure", "SECRET RECALL BODY", "memory_search_facts", "abcdefghijklmnopqrstuvwxyz", "p7", "p8"} {
		if strings.Contains(text, drop) {
			t.Fatalf("facts input leaked %q:\n%s", drop, text)
		}
	}
	if strings.Count(text, "go test ./...") != 2 || !strings.Contains(text, "repeated x3") {
		t.Fatalf("same-target retries were not compressed to key failure + final:\n%s", text)
	}
	if !strings.Contains(text, agentFactsTaskContextLabel) || strings.Count(text, "long task raw user input") < 2 {
		t.Fatalf("continuation window missing limited read-only user task:\n%s", text)
	}

	processed := prepareAgentFactsTurns(turns)
	parts, conversation, _ := agentFactsParts(processed)
	if len(parts) == 0 || conversation == "" {
		t.Fatal("processed conversation is empty")
	}
	for id, source := range sources {
		if source.StartByte < 0 || source.EndByte > len(conversation) || source.StartByte >= source.EndByte {
			t.Fatalf("source %s offsets [%d,%d] out of conversation", id, source.StartByte, source.EndByte)
		}
		if got := conversation[source.StartByte:source.EndByte]; got != source.windowText {
			t.Fatalf("source %s windowText is not the exact conversation slice:\n got=%q\nwant=%q", id, got, source.windowText)
		}
		if len(source.TurnNumbers) == 0 || len(source.turnSpans) == 0 {
			t.Fatalf("source %s lost turn provenance: %+v", id, source)
		}
		if strings.Contains(source.windowText, agentFactsTaskContextLabel) || strings.Contains(source.windowText, "read-only context") {
			t.Fatalf("continuation context was counted as a source: %q", source.windowText)
		}
		lines := strings.Split(strings.TrimSpace(source.windowText), "\n")
		nonTime := false
		for _, line := range lines {
			if strings.TrimSpace(line) != "" && !strings.HasPrefix(line, memoryConversationTimePrefix) {
				nonTime = true
			}
		}
		if !nonTime {
			t.Fatalf("source %s is an orphan timestamp window: %q", id, source.windowText)
		}
	}
	after, _ := json.Marshal(turns)
	if string(before) != string(after) {
		t.Fatalf("Agent Facts preparation mutated Raw turns:\nbefore=%s\nafter=%s", before, after)
	}
	for _, chunk := range chunks {
		if !utf8.ValidString(chunk.Text) {
			t.Fatalf("chunk is not valid UTF-8")
		}
	}
}

func TestMemorySessionContextSplitsHistoryByOriginAndExcludesOwnRecall(t *testing.T) {
	hookRaw, _ := json.Marshal(MemoryMessage{
		Origin: memoryagent.OriginHook, SessionID: "session-1",
		Turns: []MemoryTurn{{
			UserInput: "hook prompt", AgentResponse: "hook answer", CreatedAt: "2026-03-01 09:59:00",
			Execution: []memoryagent.ExecutionItem{
				{Type: "tool", Tool: "mcp__ragflow__memory_search_facts", Status: "completed", Input: "q", Output: "SECRET RECALL"},
				{Type: "read", Path: "normal.go", Status: "completed", Output: "normal read body"},
				{Type: "test", Command: "go test ./...", Status: "failed", Error: "first"},
				{Type: "test", Command: "go test ./...", Status: "completed", Output: "PASS"},
			},
		}},
	})
	ordinaryRaw, _ := json.Marshal(MemoryMessage{
		SessionID: "session-1",
		Turns: []MemoryTurn{{
			UserInput: "ordinary prompt", AgentResponse: "ordinary answer", CreatedAt: "2026-03-01 09:58:00",
			Execution: []memoryagent.ExecutionItem{{Type: "test", Command: "go test", Status: "completed", Output: "PASS"}},
		}},
	})
	engine := &memoryGraphDocEngine{rows: []map[string]any{
		{"content": "hook old content", "valid_at": "2026-03-01 09:59:00", "raw_input_json": string(hookRaw)},
		{"content": "ordinary old content", "valid_at": "2026-03-01 09:58:00", "raw_input_json": string(ordinaryRaw)},
	}}
	cfg := config.DefaultMemoryIngestConfig()
	cfg.EarlierContextChars = 4000
	svc := NewMemoryMessageService(NewMemoryService(nil, engine, WithMemoryConfig(config.MemoryConfig{Ingest: cfg})))
	mem := &CreateMemoryResponse{Memory: entity.Memory{ID: "mem-1", TenantID: "tenant-1"}}
	current := MemoryMessage{SessionID: "session-1", CreatedAt: "2026-03-01 10:00:00", Origin: memoryagent.OriginHook}
	got := svc.memorySessionContext(t.Context(), mem, current, 42)
	if !strings.Contains(got, "User Input: ordinary prompt") || !strings.Contains(got, "[test] completed: go test") {
		t.Fatalf("ordinary history changed:\n%s", got)
	}
	if !strings.Contains(got, "User Input: hook prompt") || !strings.Contains(got, "hook answer") || !strings.Contains(got, "go test ./...") {
		t.Fatalf("hook history lost durable evidence:\n%s", got)
	}
	if strings.Contains(got, "SECRET RECALL") || strings.Contains(got, "memory_search_facts") || strings.Contains(got, "normal read body") {
		t.Fatalf("hook history kept own recall or normal read:\n%s", got)
	}
	if strings.Count(got, "go test ./...") != 2 || !strings.Contains(got, "repeated x2") {
		t.Fatalf("hook history did not compress same-target retry:\n%s", got)
	}
	if strings.Index(got, "ordinary prompt") > strings.Index(got, "hook prompt") {
		t.Fatalf("history order changed:\n%s", got)
	}
}

func TestMemoryMessageFromTaskInputKeepsOriginOnlyWhenPresent(t *testing.T) {
	hook, err := memoryMessageFromTaskInput(entity.JSONMap{
		"agent_id": "dsh", "session_id": "s1", "origin": memoryagent.OriginHook,
		"turns": []any{map[string]any{"user_input": "u", "agent_response": "a", "conversation_at": "2026-12-24 10:00:00"}},
	})
	if err != nil || hook.Origin != memoryagent.OriginHook {
		t.Fatalf("hook task input origin = %+v err=%v", hook, err)
	}
	ordinary, err := memoryMessageFromTaskInput(entity.JSONMap{
		"agent_id": "dsh", "session_id": "s1",
		"turns": []any{map[string]any{"user_input": "u", "agent_response": "a", "conversation_at": "2026-12-24 10:00:00"}},
	})
	if err != nil || ordinary.Origin != "" {
		t.Fatalf("ordinary task input origin = %+v err=%v", ordinary, err)
	}
}

func TestAgentFactsBudgetDropsLowPriorityAndKeepsFinalVerification(t *testing.T) {
	items := []memoryagent.ExecutionItem{
		{Type: "test", Command: "go test ./core/...", Status: "failed", Error: "first failure"},
		{Type: "edit", Path: "core.go", Status: "completed", Diff: "+func Core() {}"},
	}
	for i := 0; i < 120; i++ {
		items = append(items, memoryagent.ExecutionItem{
			Type: "tool", Tool: "unknown_tool", Status: "completed",
			Input: fmt.Sprintf("input-%d %s", i, strings.Repeat("x", 40)), Output: strings.Repeat("y", 80),
		})
	}
	items = append(items, memoryagent.ExecutionItem{
		Type: "test", Command: "go test ./final/...", Status: "completed", Output: "FINAL VERIFY PASS",
	})
	kept, omitted := budgetAgentFactsExecution(items, 1500)
	if omitted == 0 || len(kept) >= len(items) {
		t.Fatalf("budget did not trim low priority items: kept=%d omitted=%d", len(kept), omitted)
	}
	var all strings.Builder
	for _, item := range kept {
		all.WriteString(memoryagent.RenderExecutionLine(item))
		all.WriteString("\n")
	}
	text := all.String()
	if !strings.Contains(text, "first failure") || !strings.Contains(text, "core.go") || !strings.Contains(text, "FINAL VERIFY PASS") {
		t.Fatalf("budget dropped high priority or final verification:\n%s", text)
	}
	keptUnknown := 0
	for _, item := range kept {
		if item.Type == "tool" {
			keptUnknown++
		}
	}
	if keptUnknown >= 120 {
		t.Fatalf("low priority unknown tools were not dropped first: %d", keptUnknown)
	}
	processed := prepareAgentFactsTurns([]MemoryTurn{{
		UserInput: "budget check", AgentResponse: "done", CreatedAt: "2026-12-24 10:00:00", Execution: items,
	}})
	if processed[0].ExecutionOmitted == 0 {
		t.Fatalf("Facts view did not record omitted count: %+v", processed[0])
	}
}

func TestAgentFactsDistinctChangesAreNotRetries(t *testing.T) {
	const cmd = "go test ./..."
	items := []memoryagent.ExecutionItem{
		{Type: "edit", Path: "a.md", Status: "completed", Diff: "+first"},
		{Type: "test", Command: cmd, Status: "completed", Output: "first check"},
		{Type: "edit", Path: "a.md", Status: "completed", Diff: "+second"},
		{Type: "test", Command: cmd, Status: "failed", Error: "failure"},
		{Type: "test", Command: cmd, Status: "completed", Output: "second check"},
	}
	got := prepareAgentFactsTurns([]MemoryTurn{{Execution: items}})[0].Execution
	if len(got) != 5 || got[0].Diff != "+first" || got[2].Diff != "+second" || got[1].RepeatCount != 0 || got[4].RepeatCount != 2 {
		t.Fatalf("unexpected grouping: %+v", got)
	}
}

func TestAgentFactsStatusSharesWindow(t *testing.T) {
	for _, turn := range []MemoryTurn{
		{UserInput: strings.Repeat("问", 3100), TurnStatus: "completed", AgentResponse: strings.Repeat("答", 3400)},
		{UserInput: strings.Repeat("问", 3100), TurnStatus: "interrupted", Execution: []memoryagent.ExecutionItem{{Type: "test", Command: "go test", Status: "failed"}}},
	} {
		parts, body, _ := agentFactsParts([]MemoryTurn{turn})
		found := false
		for _, span := range agentFactsWindows(body, parts, 3000) {
			window := body[span.start:span.end]
			if strings.Contains(window, "Turn Status:") {
				found = true
				if !strings.Contains(window, "Agent Response: 答") && !strings.Contains(window, "go test") {
					t.Fatalf("isolated status: %q", window)
				}
			}
		}
		if !found {
			t.Fatal("lost status")
		}
	}
}

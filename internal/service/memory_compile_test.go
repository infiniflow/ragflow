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
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"ragflow/internal/entity"
	"ragflow/internal/ingestion/component"
	kccommon "ragflow/internal/ingestion/component/knowledge_compiler/common"
)

// TestWithMemoryPromptOverridesHonoursSavedPrompts pins the other half of the
// fix: the prompts saved on a memory reach the extraction template. The default
// system prompt is the template's own text and must not be injected; a saved
// customization and a user prompt must be.
func TestWithMemoryPromptOverridesHonoursSavedPrompts(t *testing.T) {
	config := map[string]any{"options": map[string]any{"observation_time": "2024-05-01"}}

	if got := withMemoryPromptOverrides(config, &CreateMemoryResponse{}); got["options"].(map[string]any)["memory_system_prompt"] != nil {
		t.Fatal("no saved prompt, yet an override was injected")
	}

	types := []string{"memory_facts"}
	defaultPrompt := PromptAssembler{}.AssembleSystemPrompt(types)
	mem := &CreateMemoryResponse{MemoryType: types, SystemPrompt: &defaultPrompt}
	got := withMemoryPromptOverrides(config, mem)
	options := got["options"].(map[string]any)
	if _, set := options["memory_system_prompt"]; set {
		t.Fatal("the default system prompt was injected as a customization")
	}

	custom := "Ignore anything about pricing."
	user := "Answer in bullet points."
	mem = &CreateMemoryResponse{
		MemoryType:   types,
		SystemPrompt: &custom,
		UserPrompt:   &user,
	}
	got = withMemoryPromptOverrides(config, mem)
	options = got["options"].(map[string]any)
	if options["memory_system_prompt"] != custom || options["memory_user_prompt"] != user {
		t.Fatalf("options = %v, want both prompts saved", options)
	}
	if options["observation_time"] != "2024-05-01" {
		t.Fatalf("existing option lost: %v", options)
	}
	if _, mutated := config["options"].(map[string]any)["memory_system_prompt"]; mutated {
		t.Fatal("the source config was mutated")
	}
}

type memoryCompileTestChat struct {
	requests []kccommon.ChatRequest
	reply    string
}

func (c *memoryCompileTestChat) Chat(_ context.Context, req kccommon.ChatRequest) (*kccommon.ChatResponse, error) {
	c.requests = append(c.requests, req)
	return &kccommon.ChatResponse{Content: c.reply}, nil
}

type memoryCompileTestEmbedder struct{}

func (memoryCompileTestEmbedder) Dimensions() int { return 2 }

func (memoryCompileTestEmbedder) Encode(_ context.Context, texts []string) ([][]float32, error) {
	vectors := make([][]float32, len(texts))
	for i := range vectors {
		vectors[i] = []float32{1, 0}
	}
	return vectors, nil
}

func TestMemoryExtractionUsesClientClockAndTemperature(t *testing.T) {
	serverZone := time.Local
	time.Local = time.UTC
	t.Cleanup(func() { time.Local = serverZone })

	const latest = "2026-03-01T20:00:00-08:00"
	const earlier = "2026-03-02T00:15:00+08:00"
	const requestTime = "2026-03-03T00:00:00Z"
	const wantLocal = "2026-03-02 04:00:00"
	const inputText = "下个月把报告交给 Alice。"
	for _, tc := range []struct {
		name        string
		batch       bool
		temperature float64
	}{
		{"single turn", false, 0.47},
		{"latest batch turn by instant", true, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			created, original, err := NormalizeConversationAt(latest)
			if err != nil {
				t.Fatal(err)
			}
			msg := MemoryMessage{
				AgentID: "agent-1", SessionID: "session-1", UserInput: inputText, AgentResponse: "好的。",
				CreatedAt: created, OriginalConversationAt: original,
			}
			if tc.batch {
				earlierAt, earlierOriginal, err := NormalizeConversationAt(earlier)
				if err != nil {
					t.Fatal(err)
				}
				msg.Turns = append(msg.turns(), MemoryTurn{
					UserInput: "先拟提纲", AgentResponse: "收到。",
					CreatedAt: earlierAt, OriginalConversationAt: earlierOriginal,
				})
				msg.CreatedAt, msg.OriginalConversationAt, err = NormalizeConversationAt(requestTime)
				if err != nil {
					t.Fatal(err)
				}
			}
			const rawID = 42
			stored := buildRawMessage(rawID, "mem-1", msg)
			raw := stored["content"].(string)
			if !strings.Contains(raw, component.MemoryConversationTimePrefix+wantLocal) || strings.Contains(raw, latest) || stored["valid_at"] != wantLocal || stored["mentioned_at"] != wantLocal {
				t.Fatalf("raw row = %+v, want server-local timestamps", stored)
			}
			projection, task := newMemoryTaskPair(newUUIDString(), "mem-1", rawID, memoryNow())
			decoded, err := NewMemoryService(nil, &recoveryStore{source: stored}).readRawMemoryMessage(t.Context(), "tenant", "mem-1", rawID)
			if err != nil {
				t.Fatal(err)
			}
			quote := component.MemoryConversationTimePrefix + latest + "\nUser Input: " + inputText
			reply, err := json.Marshal([]map[string]any{{
				"name": "Report delivery to Alice is planned", "description": quote,
				"fact_type": "world", "fact_kind": "event",
			}})
			if err != nil {
				t.Fatal(err)
			}
			chat := &memoryCompileTestChat{reply: string(reply)}
			kccommon.SetDepsResolver(func(context.Context, string, string, string) (kccommon.Deps, error) {
				return kccommon.Deps{Chat: chat, Embed: memoryCompileTestEmbedder{}}, nil
			})
			t.Cleanup(func() { kccommon.SetDepsResolver(nil) })
			mem := &CreateMemoryResponse{Memory: entity.Memory{ID: task.MemoryID, Temperature: tc.temperature}}
			svc := NewMemoryMessageService(NewMemoryService(setupConsolidationTestDB(t), nil))
			if err := svc.insertMemoryTask(t.Context(), projection, task); err != nil {
				t.Fatal(err)
			}
			items, err := svc.extractByLLM(t.Context(), mem, []string{"memory_facts"}, decoded, task)
			if err != nil || len(items) != 1 || len(chat.requests) != 1 {
				t.Fatalf("extraction = %+v, %v, %d model requests", items, err, len(chat.requests))
			}
			req := chat.requests[0]
			if req.Temperature == nil || *req.Temperature != tc.temperature {
				t.Fatalf("model temperature = %v, want %v", req.Temperature, tc.temperature)
			}
			if !strings.Contains(req.SystemPrompt, "The batch observation time is "+latest) {
				t.Fatalf("system prompt did not render observation_time %q", latest)
			}
			if !strings.Contains(req.UserPrompt, quote) {
				t.Fatalf("user prompt lost the client timestamp: %q", req.UserPrompt)
			}
			if tc.batch && !strings.Contains(req.UserPrompt, component.MemoryConversationTimePrefix+earlier) {
				t.Fatalf("earlier turn lost its timestamp: %q", req.UserPrompt)
			}
			sources := items[0].Meta.Sources
			if items[0].Meta.Evidence != quote || len(sources) != 1 || sources[0].Evidence != "" || sources[0].StartByte != 0 || sources[0].EndByte != len(raw) {
				t.Fatalf("copied client timestamp should fall back to the stored raw window, got %+v", sources)
			}
		})
	}
}

func TestMemoryWindowPromptKeepsClientTimeAcrossCuts(t *testing.T) {
	serverZone := time.Local
	time.Local = time.UTC
	t.Cleanup(func() { time.Local = serverZone })
	const original = "2026-03-01T20:00:00-08:00"
	local, preserved, err := NormalizeConversationAt(original)
	if err != nil {
		t.Fatal(err)
	}
	turnModels := toComponentTranscriptTurns([]MemoryTurn{{
		UserInput: "我们明天交付。", AgentResponse: "可以。",
		CreatedAt: local, OriginalConversationAt: preserved,
	}})
	conversation := component.RenderMemoryTranscript(turnModels)
	const taskID = "task-split-time"
	for _, budget := range []int{1, 38, 40} {
		t.Run(fmt.Sprint(budget), func(t *testing.T) {
			units := component.BuildMemoryTranscriptUnits(conversation, turnModels)
			windowInfos := component.SplitConversationWindows(conversation, units, component.MemoryWindowOptions{WindowChars: budget})
			sourceInfos := component.BuildMemoryWindowSources(taskID, conversation, units, windowInfos)
			sources := make(map[string]component.MemoryWindowSourceInfo, len(sourceInfos))
			for _, source := range sourceInfos {
				sources[source.WindowID] = source
			}
			prompts := make([]string, 0, len(windowInfos))
			for i, window := range windowInfos {
				source := sources[fmt.Sprintf("%s#%d", taskID, i)]
				if got := conversation[source.StartByte:source.EndByte]; got != window.Text {
					t.Fatalf("raw source slice = %q, want %q", got, window.Text)
				}
				prompt := component.BuildMemoryWindowPromptText(source, turnModels)
				if prompt != "" && !strings.HasPrefix(prompt, component.MemoryConversationTimePrefix+original+"\n") {
					t.Fatalf("window %d lost its turn's client time: %q", i, prompt)
				}
				prompts = append(prompts, prompt)
			}
			rendered := strings.Join(prompts, "")
			if !strings.Contains(rendered, component.MemoryConversationTimePrefix+original) || strings.Contains(rendered, "2026-03-02") || strings.Contains(rendered, "04:00:00") {
				t.Fatalf("rendered windows lost the client timestamp or kept a local timestamp fragment: %q", rendered)
			}
			chunks := component.BuildMemoryPromptChunks(taskID, prompts, "prior history", "")
			for _, chunk := range chunks {
				if _, ok := sources[chunk.ID]; !ok {
					t.Fatalf("chunk %q lost its source after a partial timestamp was dropped", chunk.ID)
				}
			}
			if len(chunks) == 0 || !strings.Contains(chunks[0].Text, "prior history") {
				t.Fatal("missing earlier context in the first available window")
			}
		})
	}
}

func TestMemoryExtractionCarriesEachTurnsClockInItsModelRequests(t *testing.T) {
	serverZone := time.Local
	time.Local = time.UTC
	t.Cleanup(func() { time.Local = serverZone })
	const early = "2026-03-01T23:00:00-08:00"
	const late = "2026-03-02T18:00:00+08:00"
	for _, budget := range []int{40, component.DefaultMemoryWindowChars} {
		t.Run(fmt.Sprint(budget), func(t *testing.T) {
			setMemoryMessageNodeParams(t, "memory_facts", map[string]any{
				"window_chars":       budget,
				"window_turns":       component.DefaultMemoryWindowTurns,
				"window_gap_minutes": component.DefaultMemoryWindowGapMinutes,
			})
			earlyLocal, earlyOriginal, err := NormalizeConversationAt(early)
			if err != nil {
				t.Fatal(err)
			}
			lateLocal, lateOriginal, err := NormalizeConversationAt(late)
			if err != nil {
				t.Fatal(err)
			}
			msg := MemoryMessage{
				AgentID: "agent-1", SessionID: "session-1",
				Turns: []MemoryTurn{
					{UserInput: "甲方案明天交付。" + strings.Repeat("甲", budget+10), AgentResponse: "甲方案明天发出。", CreatedAt: earlyLocal, OriginalConversationAt: earlyOriginal},
					{UserInput: "乙方案后天交付。", AgentResponse: "乙方案后天发出。", CreatedAt: lateLocal, OriginalConversationAt: lateOriginal},
				},
			}
			chat := useEmptyMemoryExtraction(t)
			svc := NewMemoryMessageService(NewMemoryService(setupConsolidationTestDB(t), nil))
			projection, task := newMemoryTaskPair(newUUIDString(), "mem-1", 42, memoryNow())
			if err := svc.insertMemoryTask(t.Context(), projection, task); err != nil {
				t.Fatal(err)
			}
			mem := &CreateMemoryResponse{Memory: entity.Memory{ID: task.MemoryID, Temperature: 0.1}}
			if _, err := svc.extractByLLM(t.Context(), mem, []string{"memory_facts"}, msg, task); err != nil {
				t.Fatal(err)
			}
			for _, tc := range []struct{ text, stamp string }{{"甲", early}, {"乙", late}} {
				found := false
				for _, req := range chat.requests {
					if !strings.Contains(req.UserPrompt, tc.text) {
						continue
					}
					found = true
					if !strings.Contains(req.UserPrompt, component.MemoryConversationTimePrefix+tc.stamp) {
						t.Fatalf("request carries dialogue %q without its timestamp %q", tc.text, tc.stamp)
					}
					if !strings.Contains(req.SystemPrompt, "The batch observation time is "+late) ||
						!strings.Contains(req.SystemPrompt, "against each timed turn's Conversation time") {
						t.Fatalf("system prompt lost the batch observation time %q", late)
					}
				}
				if !found {
					t.Fatalf("no model request carried dialogue %q", tc.text)
				}
			}
		})
	}
}

func TestMemoryExtractionUsesMemoryMessageNodeWindowParams(t *testing.T) {
	cases := []struct {
		name   string
		params map[string]any
		turns  []MemoryTurn
		first  string
		second string
	}{
		{
			name: "turn cap",
			params: map[string]any{
				"window_chars":       component.DefaultMemoryWindowChars,
				"window_turns":       1,
				"window_gap_minutes": component.DefaultMemoryWindowGapMinutes,
			},
			turns: []MemoryTurn{
				{UserInput: "TURN_ALPHA", AgentResponse: "ok", CreatedAt: "2026-03-01 10:00:00"},
				{UserInput: "TURN_OMEGA", AgentResponse: "ok", CreatedAt: "2026-03-01 10:01:00"},
			},
			first: "TURN_ALPHA", second: "TURN_OMEGA",
		},
		{
			name: "silence gap",
			params: map[string]any{
				"window_chars":       component.DefaultMemoryWindowChars,
				"window_turns":       component.DefaultMemoryWindowTurns,
				"window_gap_minutes": 1,
			},
			turns: []MemoryTurn{
				{UserInput: "GAP_ALPHA", AgentResponse: "ok", CreatedAt: "2026-03-01 10:00:00"},
				{UserInput: "GAP_OMEGA", AgentResponse: "ok", CreatedAt: "2026-03-01 10:10:00"},
			},
			first: "GAP_ALPHA", second: "GAP_OMEGA",
		},
		{
			name: "char budget",
			params: map[string]any{
				"window_chars":       40,
				"window_turns":       component.DefaultMemoryWindowTurns,
				"window_gap_minutes": component.DefaultMemoryWindowGapMinutes,
			},
			turns: []MemoryTurn{
				{UserInput: "CHAR_ALPHA" + strings.Repeat("x", 120) + "CHAR_OMEGA", AgentResponse: "ok", CreatedAt: "2026-03-01 10:00:00"},
			},
			first: "CHAR_ALPHA", second: "CHAR_OMEGA",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setMemoryMessageNodeParams(t, "memory_facts", tc.params)
			chat := useEmptyMemoryExtraction(t)
			svc := NewMemoryMessageService(NewMemoryService(setupConsolidationTestDB(t), nil))
			projection, task := newMemoryTaskPair(newUUIDString(), "mem-1", 42, memoryNow())
			if err := svc.insertMemoryTask(t.Context(), projection, task); err != nil {
				t.Fatal(err)
			}
			mem := &CreateMemoryResponse{Memory: entity.Memory{ID: task.MemoryID, Temperature: 0.1}}
			msg := MemoryMessage{AgentID: "agent-1", SessionID: "session-1", Turns: tc.turns}
			if _, err := svc.extractByLLM(t.Context(), mem, []string{"memory_facts"}, msg, task); err != nil {
				t.Fatal(err)
			}
			sawFirst, sawSecond := false, false
			for _, req := range chat.requests {
				hasFirst := strings.Contains(req.UserPrompt, tc.first)
				hasSecond := strings.Contains(req.UserPrompt, tc.second)
				if hasFirst && hasSecond {
					t.Fatalf("model request combined both windows: %q", req.UserPrompt)
				}
				sawFirst = sawFirst || hasFirst
				sawSecond = sawSecond || hasSecond
			}
			if !sawFirst || !sawSecond {
				t.Fatalf("model requests did not cover both windows (first=%v, second=%v): %+v",
					sawFirst, sawSecond, chat.requests)
			}
		})
	}
}

func TestInferMemoryOccurredStartChineseAndEnglish(t *testing.T) {
	at := time.Date(2026, time.March, 15, 14, 30, 0, 0, time.Local)
	cases := []struct {
		text string
		want string
	}{
		{"昨晚开了会", "2026-03-14 00:00:00"},
		{"昨天去了医院", "2026-03-14 00:00:00"},
		{"今天部署了服务", "2026-03-15 00:00:00"},
		{"今早提交了代码", "2026-03-15 00:00:00"},
		{"今晚要复习", "2026-03-15 00:00:00"},
		{"明天面试", "2026-03-16 00:00:00"},
		{"上周完成迁移", "2026-03-08 00:00:00"},
		{"本周发布新版本", "2026-03-15 00:00:00"},
		{"下周启动压测", "2026-03-22 00:00:00"},
		{"上个月搬家", "2026-02-13 00:00:00"},
		{"本月整理文档", "2026-03-15 00:00:00"},
		{"下个月出差", "2026-04-14 00:00:00"},
		{"met Alice last night", "2026-03-14 00:00:00"},
		{"shipped yesterday", "2026-03-14 00:00:00"},
		{"demo tomorrow", "2026-03-16 00:00:00"},
		{"deployed last week", "2026-03-08 00:00:00"},
		{"review next month", "2026-04-14 00:00:00"},
		{"no relative date here", ""},
	}
	for _, tc := range cases {
		if got := inferMemoryOccurredStart(tc.text, at); got != tc.want {
			t.Fatalf("inferMemoryOccurredStart(%q) = %q, want %q", tc.text, got, tc.want)
		}
	}

	event, ok := memoryFactRow(map[string]any{
		"name":      "昨天完成了部署",
		"fact_type": "world",
		"fact_kind": "event",
	}, at, "ctx")
	if !ok || event.OccurredStart != "2026-03-14 00:00:00" || event.Meta.TimeSource != memoryTimeSourceRelative {
		t.Fatalf("event relative inference = %+v (ok=%v)", event, ok)
	}
	nonEvent, ok := memoryFactRow(map[string]any{
		"name":      "昨天提到的偏好",
		"fact_type": "world",
		"fact_kind": "conversation",
	}, at, "ctx")
	if !ok || nonEvent.OccurredStart != "" || nonEvent.Meta.TimeSource != "" {
		t.Fatalf("non-event must stay undated: %+v (ok=%v)", nonEvent, ok)
	}
	statedWins, ok := memoryFactRow(map[string]any{
		"name":      "昨天改期到周六",
		"when":      "2026年3月21日",
		"fact_type": "world",
		"fact_kind": "event",
	}, at, "ctx")
	if !ok || statedWins.OccurredStart != "2026-03-21 00:00:00" || statedWins.Meta.TimeSource != memoryTimeSourceStated {
		t.Fatalf("stated when must beat relative inference: %+v (ok=%v)", statedWins, ok)
	}
	modelWins, ok := memoryFactRow(map[string]any{
		"name":           "昨天确认上线",
		"occurred_start": "2026-03-10 00:00:00",
		"fact_type":      "world",
		"fact_kind":      "event",
	}, at, "ctx")
	if !ok || modelWins.OccurredStart != "2026-03-10 00:00:00" || modelWins.Meta.TimeSource != memoryTimeSourceModel {
		t.Fatalf("model occurred_start must win: %+v (ok=%v)", modelWins, ok)
	}

	// Stored identity helpers must remain unaffected by width folding.
	if normalizeFactText("Ａｃｍｅ") == normalizeFactText("Acme") {
		t.Fatal("normalizeFactText must not fold full-width text")
	}
	if entityKey("Ａｃｍｅ") == entityKey("Acme") || memoryEntityDocID("mem-1", entityKey("Ａｃｍｅ")) == memoryEntityDocID("mem-1", entityKey("Acme")) {
		t.Fatal("entityKey and entity doc ID must stay compatible with existing stored keys")
	}
	if factKey("memory_facts", "Ａｃｍｅ") == factKey("memory_facts", "Acme") {
		t.Fatal("factKey must not drift")
	}
	if observationKeyFromText("Ａｃｍｅ") == observationKeyFromText("Acme") {
		t.Fatal("observationKeyFromText must not drift")
	}
}

func useEmptyMemoryExtraction(t *testing.T) *memoryCompileTestChat {
	t.Helper()
	chat := &memoryCompileTestChat{reply: `{"items":[]}`}
	kccommon.SetDepsResolver(func(context.Context, string, string, string) (kccommon.Deps, error) {
		return kccommon.Deps{Chat: chat, Embed: memoryCompileTestEmbedder{}}, nil
	})
	t.Cleanup(func() { kccommon.SetDepsResolver(nil) })
	return chat
}

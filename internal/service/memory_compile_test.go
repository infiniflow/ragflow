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
	kccommon "ragflow/internal/ingestion/component/knowledge_compiler/common"
	"ragflow/internal/server/config"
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
			if !strings.Contains(raw, memoryConversationTimePrefix+wantLocal) || strings.Contains(raw, latest) || stored["valid_at"] != wantLocal || stored["mentioned_at"] != wantLocal {
				t.Fatalf("raw row = %+v, want server-local timestamps", stored)
			}
			projection, task := buildMemoryTaskRecords(rawID, "mem-1", msg)
			input, err := json.Marshal(task.Input)
			if err != nil {
				t.Fatal(err)
			}
			var roundTrip entity.JSONMap
			if err := json.Unmarshal(input, &roundTrip); err != nil {
				t.Fatal(err)
			}
			decoded, err := memoryMessageFromTaskInput(roundTrip)
			if err != nil {
				t.Fatal(err)
			}
			quote := memoryConversationTimePrefix + latest + "\nUser Input: " + inputText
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
			if tc.batch && !strings.Contains(req.UserPrompt, memoryConversationTimePrefix+earlier) {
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
	turns := []MemoryTurn{{
		UserInput: "我们明天交付。", AgentResponse: "可以。",
		CreatedAt: local, OriginalConversationAt: preserved,
	}}
	conversation := renderTranscript(turns)
	const taskID = "task-split-time"
	for _, budget := range []int{1, 38, 40} {
		t.Run(fmt.Sprint(budget), func(t *testing.T) {
			windows := splitMemoryWindows(conversation, budget)
			sources := memoryWindowSources(taskID, conversation, turns, windows)
			for i, originalWindow := range windows {
				source := sources[fmt.Sprintf("%s#%d", taskID, i)]
				if got := conversation[source.StartByte:source.EndByte]; got != originalWindow {
					t.Fatalf("raw source slice = %q, want %q", got, originalWindow)
				}
				windows[i] = memoryWindowPromptText(source, turns)
				if windows[i] != "" && !strings.HasPrefix(windows[i], memoryConversationTimePrefix+original+"\n") {
					t.Fatalf("window %d lost its turn's client time: %q", i, windows[i])
				}
			}
			rendered := strings.Join(windows, "")
			if !strings.Contains(rendered, memoryConversationTimePrefix+original) || strings.Contains(rendered, "2026-03-02") || strings.Contains(rendered, "04:00:00") {
				t.Fatalf("rendered windows lost the client timestamp or kept a local timestamp fragment: %q", rendered)
			}
			chunks := memoryConversationChunks(taskID, windows, "prior history", "")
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
	for _, budget := range []int{40, config.DefaultMemoryIngestConfig().WindowChars} {
		t.Run(fmt.Sprint(budget), func(t *testing.T) {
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
			chat := &memoryCompileTestChat{reply: `{"items":[]}`}
			kccommon.SetDepsResolver(func(context.Context, string, string, string) (kccommon.Deps, error) {
				return kccommon.Deps{Chat: chat, Embed: memoryCompileTestEmbedder{}}, nil
			})
			t.Cleanup(func() { kccommon.SetDepsResolver(nil) })
			cfg := config.DefaultMemoryIngestConfig()
			cfg.WindowChars = budget
			svc := NewMemoryMessageService(NewMemoryService(setupConsolidationTestDB(t), nil, WithMemoryIngestConfig(cfg)))
			projection, task := buildMemoryTaskRecords(42, "mem-1", msg)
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
					if !strings.Contains(req.UserPrompt, memoryConversationTimePrefix+tc.stamp) {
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

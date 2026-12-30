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

	"ragflow/internal/entity"
)

// TestTaskInputCarriesASessionBatch pins the batched write path: every turn keeps
// its own clock, the batch is anchored to its newest turn, and the transcript the
// extractor reads carries the same per-turn timestamps.
func TestTaskInputCarriesASessionBatch(t *testing.T) {
	input := entity.JSONMap{
		"agent_id":        "agent-1",
		"session_id":      "conv-1-s1",
		"user_input":      "where should I go?",
		"agent_response":  "Lisbon.",
		"conversation_at": "2026-03-01 10:00:00",
		"turns": []any{
			map[string]any{
				"user_input":      "where should I go?",
				"agent_response":  "Lisbon.",
				"conversation_at": "2026-03-01 10:00:00",
			},
			map[string]any{
				"user_input":      "and in April?",
				"agent_response":  "Porto, for the festival.",
				"conversation_at": "2026-03-02 11:30:00",
			},
		},
	}
	row := buildRawMessage(7, "mem-1", MemoryMessage{AgentID: "a", Turns: decodeMemoryTurnsFromInput(input["turns"])})
	msg, err := NewMemoryService(nil, &recoveryStore{source: row}).readRawMemoryMessage(t.Context(), "tenant", "mem-1", 7)
	if err != nil {
		t.Fatalf("read raw batch: %v", err)
	}
	if len(msg.Turns) != 2 {
		t.Fatalf("turns = %d, want 2", len(msg.Turns))
	}
	if msg.Turns[1].UserInput != "and in April?" {
		t.Fatalf("second turn = %+v", msg.Turns[1])
	}
	// Relative dates in the last exchange resolve against the batch's own clock.
	if msg.CreatedAt != "2026-03-02 11:30:00" {
		t.Fatalf("batch anchor = %q, want the newest turn", msg.CreatedAt)
	}

	want := "Conversation time: 2026-03-01 10:00:00\n" +
		"User Input: where should I go?\n" +
		"Agent Response: Lisbon.\n" +
		"Conversation time: 2026-03-02 11:30:00\n" +
		"User Input: and in April?\n" +
		"Agent Response: Porto, for the festival."
	if got := renderTranscript(msg.turns()); got != want {
		t.Fatalf("transcript =\n%s\nwant\n%s", got, want)
	}
}

// TestSingleTurnMessageRendersLikeABatchOfOne keeps the pre-existing writer path
// byte-identical: a message without Turns is a one-turn transcript with the same
// header the extractor already expected.
func TestSingleTurnMessageRendersLikeABatchOfOne(t *testing.T) {
	msg := MemoryMessage{
		UserInput:     "hello",
		AgentResponse: "hi",
		CreatedAt:     "2026-03-01 10:00:00",
	}
	want := "Conversation time: 2026-03-01 10:00:00\nUser Input: hello\nAgent Response: hi"
	if got := renderTranscript(msg.turns()); got != want {
		t.Fatalf("transcript = %q, want %q", got, want)
	}
	if clock := msg.lastTurnAt(); !clock.valid || clock.at.Format(memoryTimeLayout) != msg.CreatedAt {
		t.Fatalf("lastTurnAt = %+v", clock)
	}
}

// TestConsolidationProbeTextUsesTheNewestRows pins the probe: the recall that
// finds an older observation for a subject must be driven by this batch's newest
// rows, and must not grow with the batch.
func TestConsolidationProbeTextUsesTheNewestRows(t *testing.T) {
	rows := make([]consolidationSourceRow, 0, memoryConsolidationProbeRows+3)
	for index := 0; index < memoryConsolidationProbeRows+3; index++ {
		rows = append(rows, consolidationSourceRow{
			MessageID: int64(index + 1),
			Content:   string(rune('a' + index)),
		})
	}
	probe := consolidationProbeText(rows)
	if probe == "" {
		t.Fatal("probe is empty")
	}
	// The newest rows (the tail of the batch) are the ones that describe what the
	// batch is about, so the oldest ones are the ones dropped.
	if got := len(splitProbe(probe)); got != memoryConsolidationProbeRows {
		t.Fatalf("probe rows = %d, want %d (%q)", got, memoryConsolidationProbeRows, probe)
	}
	if last := rows[len(rows)-1].Content; !containsProbePart(probe, last) {
		t.Fatalf("probe %q does not contain the newest row %q", probe, last)
	}
	if first := rows[0].Content; containsProbePart(probe, first) {
		t.Fatalf("probe %q kept the oldest row %q", probe, first)
	}
}

func splitProbe(probe string) []string {
	parts := strings.Split(probe, "|")
	for index := range parts {
		parts[index] = strings.TrimSpace(parts[index])
	}
	return parts
}

func containsProbePart(probe, part string) bool {
	for _, candidate := range splitProbe(probe) {
		if candidate == part {
			return true
		}
	}
	return false
}

// TestSingleTurnMessagesPayloadKeepsItsTurn pins the fix for a one-element
// messages array: the top-level user_input/agent_response are empty for that
// shape, so encoding turns only when there was more than one dropped the sole
// turn and extraction saw an empty conversation.
func TestSingleTurnMessagesPayloadKeepsItsTurn(t *testing.T) {
	at := "2026-03-01 10:00:00"
	msg := MemoryMessage{
		UserID:    "user-1",
		AgentID:   "agent-1",
		SessionID: "s-1",
		CreatedAt: at,
		Turns: []MemoryTurn{
			{UserInput: "where should I go?", AgentResponse: "Lisbon.", CreatedAt: at},
		},
	}
	task := &entity.MemoryTask{MemoryID: "mem-1", SourceID: 7}
	task.Input, _, _ = new(MemoryMessageService).buildMemoryRawTaskInput(t.Context(), "mem-1", 7, msg, "hash", false, 3000, false)
	raw, ok := task.Input["turns"]
	if !ok {
		t.Fatal("single-turn messages payload was not encoded as turns")
	}
	encoded, ok := raw.([]map[string]any)
	if !ok || len(encoded) != 1 {
		t.Fatalf("turns = %#v, want one encoded turn", raw)
	}
	write, err := decodeMemoryRawWrite(task)
	if err != nil {
		t.Fatalf("decode task input: %v", err)
	}
	if got := renderTranscript(write.Message.turns()); !strings.Contains(got, "Lisbon.") {
		t.Fatalf("transcript lost the turn: %q", got)
	}
}

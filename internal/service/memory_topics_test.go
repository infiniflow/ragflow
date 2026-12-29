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
	"strings"
	"testing"
	"time"

	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/server/config"
)

// TestParseSessionTopicsKeepsTheModelOrder pins the one property the sequence
// exists for: the array order is the answer, so nothing is sorted or merged.
func TestParseSessionTopicsKeepsTheModelOrder(t *testing.T) {
	reply := "```json\n" +
		`{"topics":["3. reduce API calls with a debounce timer","Handle slow API responses","- rapid input can bypass the debounce","\"dropdown limit and HTTP 401\""]}` +
		"\n```"
	headline, topics := parseSessionTopics(reply)
	if headline != "" {
		t.Fatalf("headline = %q, want none (the envelope carried no headline)", headline)
	}
	want := []string{
		"reduce API calls with a debounce timer",
		"Handle slow API responses",
		"rapid input can bypass the debounce",
		"dropdown limit and HTTP 401",
	}
	if len(topics) != len(want) {
		t.Fatalf("topics = %#v, want %#v", topics, want)
	}
	for i := range want {
		if topics[i] != want[i] {
			t.Fatalf("topics[%d] = %q, want %q (full: %#v)", i, topics[i], want[i], topics)
		}
	}
}

// TestParseSessionTopicsAcceptsPlainShapes covers the replies a model produces
// when it ignores the JSON envelope: a bare array or one topic per line.
func TestParseSessionTopicsAcceptsPlainShapes(t *testing.T) {
	if _, got := parseSessionTopics(`["first aspect","second aspect"]`); len(got) != 2 || got[1] != "second aspect" {
		t.Fatalf("bare array = %#v", got)
	}
	lines := "1. set up the CI pipeline\n2. fix the failing lint step\n\n"
	_, got := parseSessionTopics(lines)
	if len(got) != 2 || got[0] != "set up the CI pipeline" || got[1] != "fix the failing lint step" {
		t.Fatalf("line list = %#v", got)
	}
	zhLines := "1、配置登录\n2、部署服务\n"
	_, gotZh := parseSessionTopics(zhLines)
	if len(gotZh) != 2 || gotZh[0] != "配置登录" || gotZh[1] != "部署服务" {
		t.Fatalf("chinese line list = %#v", gotZh)
	}
	if _, got := parseSessionTopics("   "); len(got) != 0 {
		t.Fatalf("blank reply = %#v, want none", got)
	}
}

// TestParseSessionTopicsReadsTheHeadline pins the session headline: an ordering
// question asks for the N things the user worked on, and the dominating theme of
// a session is one line, not the sixteen positions of its aspect sequence.
func TestParseSessionTopicsReadsTheHeadline(t *testing.T) {
	reply := `{"headline":"Build the budget tracker's authentication, expense tracking and charts","topics":["set up Flask-Login","add the expense table"]}`
	headline, topics := parseSessionTopics(reply)
	if headline != "Build the budget tracker's authentication, expense tracking and charts" {
		t.Fatalf("headline = %q", headline)
	}
	if len(topics) != 2 {
		t.Fatalf("topics = %#v", topics)
	}
}

// TestCleanSessionTopicsStopsAtTheStorageBound keeps a model that ignores the
// prompt's cap from writing an unbounded sequence.
func TestCleanSessionTopicsStopsAtTheStorageBound(t *testing.T) {
	raw := make([]string, 0, memorySessionTopicMaxRows+5)
	for i := 0; i < memorySessionTopicMaxRows+5; i++ {
		raw = append(raw, "aspect")
	}
	if got := len(cleanSessionTopics(raw)); got != memorySessionTopicMaxRows {
		t.Fatalf("kept %d topics, want the storage bound %d", got, memorySessionTopicMaxRows)
	}
}

// TestCleanSessionTopicDropsDecoration keeps the label free of the numbering a
// model adds: the row order already carries the position.
func TestCleanSessionTopicDropsDecoration(t *testing.T) {
	cases := map[string]string{
		"- debounce the input":      "debounce the input",
		"12) cache the last cities": "cache the last cities",
		"* `guard the fetch call`":  "guard the fetch call",
		"a plain topic":             "a plain topic",
		"2026 roadmap for the app":  "2026 roadmap for the app",
		"1. 配置登录":                   "配置登录",
		"1、配置登录":                    "配置登录",
		"2、部署服务":                    "部署服务",
		"12、  验证回调":                 "验证回调",
		"1、":                        "",
		"300ms debounce on input":   "300ms debounce on input",
		"":                          "",
		"1.":                        "",
	}
	for raw, want := range cases {
		if got := cleanSessionTopic(raw); got != want {
			t.Fatalf("cleanSessionTopic(%q) = %q, want %q", raw, got, want)
		}
	}
}

// TestStoreSessionTopicsWritesAnOrderedSequence is the write-layer contract: one
// row per aspect, carrying the session and its position, in the model's order.
func TestStoreSessionTopicsWritesAnOrderedSequence(t *testing.T) {
	now := time.Date(2026, 11, 28, 10, 0, 0, 0, time.Local)
	pinMemoryNow(t, now)
	db := setupConsolidationTestDB(t)

	var saved []map[string]any
	svc := NewMemoryMessageService(NewMemoryService(db, nil))
	svc.saveMessages = func(_ context.Context, _ *CreateMemoryResponse, messages []map[string]any) error {
		saved = append(saved, messages...)
		return nil
	}
	svc.consolidationChat = func(_ context.Context, _ *CreateMemoryResponse, system, user string) (string, error) {
		if !strings.Contains(user, "debounce") {
			t.Fatalf("prompt does not carry the transcript: %q", user)
		}
		if !strings.Contains(system, "order") {
			t.Fatalf("system prompt does not state the ordering contract: %q", system)
		}
		return `{"topics":["reduce API calls with a debounce timer","handle slow API responses"]}`, nil
	}

	mem := &CreateMemoryResponse{MemoryType: []string{"memory_facts"}, Memory: entity.Memory{ID: "mem-1"}}
	msg := MemoryMessage{
		UserID: "user-1", AgentID: "agent-1", SessionID: "session-1",
		CreatedAt: "2026-11-20 00:00:00",
		Turns: []MemoryTurn{{
			UserInput:     "the autocomplete should debounce requests",
			AgentResponse: "here is how to debounce",
			CreatedAt:     "2026-11-20 00:00:00",
		}},
	}
	task := &entity.MemoryTask{TaskID: "task-1", MemoryID: "mem-1", SourceID: 42}

	svc.storeSessionTopics(t.Context(), mem, msg, task)

	if len(saved) != 2 {
		t.Fatalf("saved %d rows, want 2: %#v", len(saved), saved)
	}
	for index, row := range saved {
		if row["message_type"] != memoryTopicsMessageType {
			t.Fatalf("row %d message_type = %v, want %q", index, row["message_type"], memoryTopicsMessageType)
		}
		if row["session_id"] != "session-1" {
			t.Fatalf("row %d session_id = %v, want session-1", index, row["session_id"])
		}
		if row["source_id"] != int64(42) {
			t.Fatalf("row %d source_id = %v, want 42", index, row["source_id"])
		}
		if got := decodeMemoryRowMeta(row["meta"]).TopicSeq; got != index+1 {
			t.Fatalf("row %d topic_seq = %d, want %d", index, got, index+1)
		}
		if index > 0 && row["message_id"].(int64) <= saved[index-1]["message_id"].(int64) {
			t.Fatalf("row %d message id does not follow its predecessor: %v then %v",
				index, saved[index-1]["message_id"], row["message_id"])
		}
	}
	if !strings.Contains(saved[0]["content"].(string), "debounce") {
		t.Fatalf("first topic = %q, want the first aspect the user raised", saved[0]["content"])
	}
}

func TestMemoryExtractionTopicSetting(t *testing.T) {
	for _, tc := range []struct {
		name       string
		memoryType int64
		enabled    bool
		wantCalls  int
	}{
		{"default", dao.MemoryTypeRaw | dao.MemoryTypeFacts, false, 0},
		{"enabled", dao.MemoryTypeRaw | dao.MemoryTypeFacts, true, 1},
		{"raw only", dao.MemoryTypeRaw, true, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := setupConsolidationTestDB(t)
			if err := db.Model(&entity.Memory{}).Where("id = ?", "mem-1").Update("memory_type", tc.memoryType).Error; err != nil {
				t.Fatal(err)
			}
			cfg := config.DefaultMemoryIngestConfig()
			cfg.WriteTopics = tc.enabled
			cfg.WriteTranscript = tc.enabled
			svc := NewMemoryMessageService(NewMemoryService(db, nil, WithMemoryConfig(config.MemoryConfig{Ingest: cfg})))
			var calls int
			var saved []map[string]any
			svc.consolidationChat = func(context.Context, *CreateMemoryResponse, string, string) (string, error) {
				calls++
				return `{"topics":["plan the export"]}`, nil
			}
			svc.saveMessages = func(_ context.Context, _ *CreateMemoryResponse, messages []map[string]any) error {
				saved = append(saved, messages...)
				return nil
			}
			msg := MemoryMessage{AgentID: "agent-1", SessionID: "session-1", UserInput: "plan the export", AgentResponse: "draft it"}
			svc.memories.docEngine = &recoveryStore{source: buildRawMessage(42, "mem-1", msg)}
			task, record := newMemoryTaskPair(newUUIDString(), "mem-1", 42, memoryNow())
			record.State = entity.MemoryTaskStateExtracted
			record.LeaseOwner, record.LeaseExpiresAt = "", nil
			record.Extraction = entity.JSONSlice{}
			if err := svc.insertMemoryTask(t.Context(), task, record); err != nil {
				t.Fatal(err)
			}
			if disposition, err := svc.HandleSaveToMemoryTask(t.Context(), task.ID, "worker-1"); err != nil || disposition != MemoryTaskAcknowledge {
				t.Fatalf("HandleSaveToMemoryTask = %v, %v", disposition, err)
			}
			if calls != tc.wantCalls || len(saved) != tc.wantCalls {
				t.Fatalf("topic calls = %d, saved %d, want %d", calls, len(saved), tc.wantCalls)
			}
			if len(saved) > 0 && saved[0]["message_type"] != memoryTopicsMessageType {
				t.Fatalf("saved row = %v, want a topic", saved[0])
			}
		})
	}
}

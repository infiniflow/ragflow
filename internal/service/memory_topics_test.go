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
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"gorm.io/gorm"
	"ragflow/internal/dao"
	"ragflow/internal/engine/types"
	"ragflow/internal/entity"
	"ragflow/internal/server/config"
)

type memoryTopicsTestStore struct {
	fakeChatDocEngine
	rows      map[string]map[string]any
	searchErr error
	searches  []*types.SearchRequest
}

func newMemoryTopicsTestStore() *memoryTopicsTestStore {
	return &memoryTopicsTestStore{rows: map[string]map[string]any{}}
}

func (s *memoryTopicsTestStore) save(_ context.Context, _ *CreateMemoryResponse, rows []map[string]any) error {
	for _, row := range rows {
		id, _ := row["id"].(string)
		if id != "" {
			s.rows[id] = row
		}
	}
	return nil
}

func (s *memoryTopicsTestStore) GetChunk(_ context.Context, _, key string, _ []string) (any, error) {
	row := s.rows[key]
	if row == nil {
		return nil, nil
	}
	return row, nil
}

func (s *memoryTopicsTestStore) Search(_ context.Context, req *types.SearchRequest) (*types.SearchResult, error) {
	s.searches = append(s.searches, req)
	if s.searchErr != nil {
		return nil, s.searchErr
	}
	matched := make([]map[string]any, 0)
	for _, row := range s.rows {
		if memoryTopicRowMatchesFilter(row, req.Filter) {
			matched = append(matched, row)
		}
	}
	total := int64(len(matched))
	if req.Limit > 0 && len(matched) > req.Limit {
		matched = matched[:req.Limit]
	}
	return &types.SearchResult{Chunks: matched, Total: total}, nil
}

func memoryTopicRowMatchesFilter(row map[string]any, filter map[string]interface{}) bool {
	for key, expected := range filter {
		switch values := expected.(type) {
		case string:
			if memoryStringParam(row[key]) != values {
				return false
			}
		case []string:
			matched := false
			for _, value := range values {
				if memoryStringParam(row[key]) == value {
					matched = true
					break
				}
			}
			if !matched {
				return false
			}
		case []interface{}:
			matched := false
			for _, value := range values {
				switch typed := value.(type) {
				case string:
					matched = matched || memoryStringParam(row[key]) == typed
				case int64:
					matched = matched || memoryInt64Param(row[key]) == typed
				}
			}
			if !matched {
				return false
			}
		}
	}
	return true
}

func memoryTopicsRowTypeCounts(rows map[string]map[string]any) map[string]int {
	counts := map[string]int{}
	for _, row := range rows {
		counts[memoryStringParam(row["message_type"])]++
	}
	return counts
}

func memoryTopicSequences(rows map[string]map[string]any, sourceID int64) map[int]string {
	seqs := map[int]string{}
	for _, row := range rows {
		if memoryStringParam(row["message_type"]) != memoryTopicsMessageType ||
			memoryInt64Param(row["source_id"]) != sourceID {
			continue
		}
		seqs[decodeMemoryRowMeta(row["meta"]).TopicSeq] = memoryStringParam(row["content"])
	}
	return seqs
}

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

	if err := svc.storeSessionTopics(t.Context(), mem, msg, task); err != nil {
		t.Fatalf("storeSessionTopics: %v", err)
	}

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

func TestMemoryExtractionDoesNotStoreTopics(t *testing.T) {
	db := setupConsolidationTestDB(t)
	cfg := config.DefaultMemoryIngestConfig()
	cfg.WriteTopics = true
	svc := NewMemoryMessageService(NewMemoryService(db, nil, WithMemoryConfig(config.MemoryConfig{Ingest: cfg})))
	var calls, saved int
	svc.consolidationChat = func(context.Context, *CreateMemoryResponse, string, string) (string, error) {
		calls++
		return `{"topics":["plan the export"]}`, nil
	}
	svc.saveMessages = func(_ context.Context, _ *CreateMemoryResponse, _ []map[string]any) error {
		saved++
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
	if calls != 0 || saved != 0 {
		t.Fatalf("extract topic calls = %d, saved = %d, want none", calls, saved)
	}
}

func TestMemoryRawOnlyIngestSwitches(t *testing.T) {
	for _, tc := range []struct {
		name            string
		writeTranscript bool
		writeTopics     bool
	}{
		{"both off", false, false},
		{"transcript only", true, false},
		{"topics only", false, true},
		{"both on", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := setupConsolidationTestDB(t)
			if err := db.Model(&entity.Memory{}).Where("id = ?", "mem-1").Update("memory_type", dao.MemoryTypeRaw).Error; err != nil {
				t.Fatal(err)
			}
			cfg := config.DefaultMemoryIngestConfig()
			cfg.WriteTranscript, cfg.WriteTopics = tc.writeTranscript, tc.writeTopics
			cfg.TranscriptWindowChars = 32
			store := newMemoryTopicsTestStore()
			svc := NewMemoryMessageService(NewMemoryService(db, store, WithMemoryConfig(config.MemoryConfig{Ingest: cfg})))
			svc.taskPublisher = &recordingTaskPublisher{}
			svc.saveMessages = store.save
			chatCalls := 0
			svc.consolidationChat = func(context.Context, *CreateMemoryResponse, string, string) (string, error) {
				chatCalls++
				return `{"headline":"Track milestones","topics":["added the first milestone","reviewed the export"]}`, nil
			}
			msg := MemoryMessage{
				UserID: "user-1", AgentID: "agent-1", SessionID: "session-1",
				Turns: []MemoryTurn{
					{UserInput: "add the first milestone", AgentResponse: "done"},
					{UserInput: "now review the export", AgentResponse: "reviewed"},
				},
			}
			res, err := svc.queueSaveToMemoryTask(t.Context(), []string{"mem-1"}, msg, "raw-only-switches")
			if err != nil || len(res.Tasks) != 1 {
				t.Fatalf("queue = %+v, %v", res, err)
			}
			disposition, err := svc.HandleSaveToMemoryTask(t.Context(), res.Tasks[0].TaskID, "worker-1")
			if err != nil || disposition != MemoryTaskAcknowledge {
				t.Fatalf("handle = %v, %v", disposition, err)
			}
			task, err := svc.memoryTaskDAO.GetByID(t.Context(), db, res.Tasks[0].TaskID)
			if err != nil || task.State != entity.MemoryTaskStateCompleted {
				t.Fatalf("raw task = %+v, %v", task, err)
			}
			counts := memoryTopicsRowTypeCounts(store.rows)
			if counts["raw"] != 1 {
				t.Fatalf("raw rows = %d, want 1", counts["raw"])
			}
			if got := counts[memoryTranscriptMessageType] > 0; got != tc.writeTranscript {
				t.Fatalf("transcript rows = %d, want presence %v", counts[memoryTranscriptMessageType], tc.writeTranscript)
			}
			wantTopicCalls := 0
			if tc.writeTopics {
				wantTopicCalls = 1
			}
			if chatCalls != wantTopicCalls {
				t.Fatalf("topic model calls = %d, want %d", chatCalls, wantTopicCalls)
			}
			if tc.writeTopics {
				if counts[memoryTopicsMessageType] != 3 {
					t.Fatalf("topic rows = %d, want headline and two aspects", counts[memoryTopicsMessageType])
				}
				seqs := memoryTopicSequences(store.rows, task.SourceID)
				if len(seqs) != 3 || seqs[0] != "Track milestones" || seqs[1] != "added the first milestone" || seqs[2] != "reviewed the export" {
					t.Fatalf("topic sequence = %#v", seqs)
				}
			} else if counts[memoryTopicsMessageType] != 0 {
				t.Fatalf("topic rows = %d, want none", counts[memoryTopicsMessageType])
			}
			var extractTasks int64
			if err := db.Model(&entity.MemoryTask{}).Where("kind = ?", entity.MemoryTaskKindExtract).Count(&extractTasks).Error; err != nil || extractTasks != 0 {
				t.Fatalf("extract tasks = %d, %v", extractTasks, err)
			}
			for _, row := range store.rows {
				switch memoryStringParam(row["message_type"]) {
				case memoryTranscriptMessageType:
					if memoryInt64Param(row["source_id"]) != task.SourceID {
						t.Fatalf("transcript source_id = %v, want %d", row["source_id"], task.SourceID)
					}
				case memoryTopicsMessageType:
					if memoryInt64Param(row["source_id"]) != task.SourceID || memoryStringParam(row["session_id"]) != "session-1" {
						t.Fatalf("topic source/session = %v/%v", row["source_id"], row["session_id"])
					}
				}
			}
		})
	}
}

func TestMemoryRawFactsWritesTopicsBeforeExtract(t *testing.T) {
	db := rawFactsTestDB(t)
	cfg := config.DefaultMemoryIngestConfig()
	cfg.WriteTopics = true
	store := newMemoryTopicsTestStore()
	svc := NewMemoryMessageService(NewMemoryService(db, store, WithMemoryConfig(config.MemoryConfig{Ingest: cfg})))
	svc.taskPublisher = &recordingTaskPublisher{}
	svc.saveMessages = store.save
	var prompts []string
	svc.consolidationChat = func(_ context.Context, _ *CreateMemoryResponse, _, user string) (string, error) {
		prompts = append(prompts, user)
		return `{"topics":["first aspect","second aspect"]}`, nil
	}
	msg := MemoryMessage{
		UserID: "user-1", AgentID: "agent-1", SessionID: "session-1",
		Turns: []MemoryTurn{
			{UserInput: "first question", AgentResponse: "first answer"},
			{UserInput: "second question", AgentResponse: "second answer"},
		},
	}
	res, err := svc.queueSaveToMemoryTask(t.Context(), []string{"mem-1"}, msg, "facts-topics")
	if err != nil || len(res.Tasks) != 1 {
		t.Fatalf("queue = %+v, %v", res, err)
	}
	raw := res.Tasks[0]
	if disposition, err := svc.HandleSaveToMemoryTask(t.Context(), raw.TaskID, "worker-1"); err != nil || disposition != MemoryTaskAcknowledge {
		t.Fatalf("raw handle = %v, %v", disposition, err)
	}
	if len(prompts) != 1 || !strings.Contains(prompts[0], "first question") || !strings.Contains(prompts[0], "second question") {
		t.Fatalf("topic prompt = %#v, want complete batch", prompts)
	}
	rawTask, err := svc.memoryTaskDAO.GetByID(t.Context(), db, raw.TaskID)
	if err != nil || rawTask.State != entity.MemoryTaskStateCompleted {
		t.Fatalf("raw task = %+v, %v", rawTask, err)
	}
	seqs := memoryTopicSequences(store.rows, rawTask.SourceID)
	if len(seqs) != 2 || seqs[1] != "first aspect" || seqs[2] != "second aspect" {
		t.Fatalf("topic sequence = %#v", seqs)
	}
	for _, row := range store.rows {
		if memoryStringParam(row["message_type"]) == memoryTopicsMessageType &&
			(memoryStringParam(row["session_id"]) != "session-1" || memoryInt64Param(row["source_id"]) != rawTask.SourceID) {
			t.Fatalf("topic row source/session = %v/%v", row["source_id"], row["session_id"])
		}
	}
	extractID := memoryExtractionTaskID(raw.TaskID)
	extract, err := svc.memoryTaskDAO.GetByID(t.Context(), db, extractID)
	if err != nil || extract.State != entity.MemoryTaskStatePending {
		t.Fatalf("extract task = %+v, %v", extract, err)
	}
	useEmptyMemoryExtraction(t)
	if disposition, err := svc.HandleSaveToMemoryTask(t.Context(), extractID, "extract-1"); err != nil || disposition != MemoryTaskAcknowledge {
		t.Fatalf("extract handle = %v, %v", disposition, err)
	}
	if len(prompts) != 1 {
		t.Fatalf("extract repeated topic model calls: %d", len(prompts))
	}
	if got := memoryTopicsRowTypeCounts(store.rows)[memoryTopicsMessageType]; got != 2 {
		t.Fatalf("topic rows = %d, want 2", got)
	}
}

func TestMemoryRawTopicsFrozenAtAcceptance(t *testing.T) {
	for _, tc := range []struct {
		name        string
		accepted    bool
		workerStart bool
	}{
		{name: "enabled then disabled", accepted: true, workerStart: false},
		{name: "disabled then enabled", accepted: false, workerStart: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := rawFactsTestDB(t)
			store := newMemoryTopicsTestStore()
			acceptCfg := config.DefaultMemoryIngestConfig()
			acceptCfg.WriteTopics = tc.accepted
			accepter := NewMemoryMessageService(NewMemoryService(db, store, WithMemoryConfig(config.MemoryConfig{Ingest: acceptCfg})))
			accepter.taskPublisher = &recordingTaskPublisher{}
			msg := MemoryMessage{
				UserID: "user-1", AgentID: "agent-1", SessionID: "session-1",
				UserInput: "plan the export", AgentResponse: "draft it",
			}
			res, err := accepter.queueSaveToMemoryTask(t.Context(), []string{"mem-1"}, msg, "topics-freeze")
			if err != nil || len(res.Tasks) != 1 {
				t.Fatalf("queue = %+v, %v", res, err)
			}
			rawID := res.Tasks[0].TaskID
			record, err := accepter.memoryTaskDAO.GetByID(t.Context(), db, rawID)
			if err != nil {
				t.Fatal(err)
			}
			write, err := decodeMemoryRawWrite(record)
			if err != nil || write.Plan.WriteTopics != tc.accepted {
				t.Fatalf("frozen raw plan = %+v, %v", write, err)
			}

			workerCfg := config.DefaultMemoryIngestConfig()
			workerCfg.WriteTopics = tc.workerStart
			worker := NewMemoryMessageService(NewMemoryService(db, store, WithMemoryConfig(config.MemoryConfig{Ingest: workerCfg})))
			worker.taskPublisher = &recordingTaskPublisher{}
			worker.saveMessages = store.save
			chatCalls := 0
			worker.consolidationChat = func(context.Context, *CreateMemoryResponse, string, string) (string, error) {
				chatCalls++
				return `{"headline":"Track milestones","topics":["planned the export"]}`, nil
			}
			disposition, err := worker.HandleSaveToMemoryTask(t.Context(), rawID, "worker-1")
			if err != nil || disposition != MemoryTaskAcknowledge {
				t.Fatalf("raw handle = %v, %v", disposition, err)
			}
			rawTask, err := worker.memoryTaskDAO.GetByID(t.Context(), db, rawID)
			if err != nil || rawTask.State != entity.MemoryTaskStateCompleted {
				t.Fatalf("raw task = %+v, %v", rawTask, err)
			}
			counts := memoryTopicsRowTypeCounts(store.rows)
			if counts["raw"] != 1 {
				t.Fatalf("raw rows = %d, want 1", counts["raw"])
			}
			if tc.accepted {
				if chatCalls != 1 || counts[memoryTopicsMessageType] != 2 {
					t.Fatalf("topic calls/rows = %d/%d, want 1/2", chatCalls, counts[memoryTopicsMessageType])
				}
			} else if chatCalls != 0 || counts[memoryTopicsMessageType] != 0 {
				t.Fatalf("topic calls/rows = %d/%d, want 0/0", chatCalls, counts[memoryTopicsMessageType])
			}
			extract, err := worker.memoryTaskDAO.GetByID(t.Context(), db, memoryExtractionTaskID(rawID))
			if err != nil || extract.State != entity.MemoryTaskStatePending {
				t.Fatalf("extract task = %+v, %v", extract, err)
			}
		})
	}
}

func TestMemoryRawTopicsFailuresDoNotBlock(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, db *gorm.DB, svc *MemoryMessageService, store *memoryTopicsTestStore)
	}{
		{"model failure", func(_ *testing.T, _ *gorm.DB, svc *MemoryMessageService, _ *memoryTopicsTestStore) {
			svc.consolidationChat = func(context.Context, *CreateMemoryResponse, string, string) (string, error) {
				return "", errors.New("model down")
			}
		}},
		{"lookup failure", func(_ *testing.T, _ *gorm.DB, _ *MemoryMessageService, store *memoryTopicsTestStore) {
			store.searchErr = errors.New("lookup failed")
		}},
		{"no model", func(t *testing.T, db *gorm.DB, _ *MemoryMessageService, _ *memoryTopicsTestStore) {
			if err := db.Model(&entity.Memory{}).Where("id = ?", "mem-1").Update("llm_id", "").Error; err != nil {
				t.Fatal(err)
			}
		}},
		{"store failure", func(_ *testing.T, _ *gorm.DB, svc *MemoryMessageService, store *memoryTopicsTestStore) {
			svc.consolidationChat = func(context.Context, *CreateMemoryResponse, string, string) (string, error) {
				return `{"topics":["plan the export"]}`, nil
			}
			svc.saveMessages = func(ctx context.Context, mem *CreateMemoryResponse, rows []map[string]any) error {
				for _, row := range rows {
					if memoryStringParam(row["message_type"]) == memoryTopicsMessageType {
						return errors.New("topic store down")
					}
				}
				return store.save(ctx, mem, rows)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := rawFactsTestDB(t)
			cfg := config.DefaultMemoryIngestConfig()
			cfg.WriteTopics = true
			store := newMemoryTopicsTestStore()
			svc := NewMemoryMessageService(NewMemoryService(db, store, WithMemoryConfig(config.MemoryConfig{Ingest: cfg})))
			svc.taskPublisher = &recordingTaskPublisher{}
			svc.saveMessages = store.save
			tc.setup(t, db, svc, store)
			msg := MemoryMessage{UserID: "user-1", AgentID: "agent-1", SessionID: "session-1", UserInput: "plan the export", AgentResponse: "draft it"}
			res, err := svc.queueSaveToMemoryTask(t.Context(), []string{"mem-1"}, msg, "topics-failures")
			if err != nil || len(res.Tasks) != 1 {
				t.Fatalf("queue = %+v, %v", res, err)
			}
			raw := res.Tasks[0]
			if disposition, err := svc.HandleSaveToMemoryTask(t.Context(), raw.TaskID, "worker-1"); err != nil || disposition != MemoryTaskAcknowledge {
				t.Fatalf("handle = %v, %v", disposition, err)
			}
			rawTask, err := svc.memoryTaskDAO.GetByID(t.Context(), db, raw.TaskID)
			if err != nil || rawTask.State != entity.MemoryTaskStateCompleted {
				t.Fatalf("raw task = %+v, %v", rawTask, err)
			}
			extract, err := svc.memoryTaskDAO.GetByID(t.Context(), db, memoryExtractionTaskID(raw.TaskID))
			if err != nil || extract.State != entity.MemoryTaskStatePending {
				t.Fatalf("extract task = %+v, %v", extract, err)
			}
			if got := memoryTopicsRowTypeCounts(store.rows)[memoryTopicsMessageType]; got != 0 {
				t.Fatalf("topic rows = %d, want none", got)
			}
		})
	}
}

func TestMemoryRawTopicsSaveTaskErrorsStopHandoff(t *testing.T) {
	for _, tc := range []struct {
		name    string
		saveErr error
	}{
		{"canceled", context.Canceled},
		{"lease lost", dao.ErrMemoryTaskLeaseLost},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := rawFactsTestDB(t)
			cfg := config.DefaultMemoryIngestConfig()
			cfg.WriteTopics = true
			store := newMemoryTopicsTestStore()
			svc := NewMemoryMessageService(NewMemoryService(db, store, WithMemoryConfig(config.MemoryConfig{Ingest: cfg})))
			svc.taskPublisher = &recordingTaskPublisher{}
			svc.consolidationChat = func(context.Context, *CreateMemoryResponse, string, string) (string, error) {
				return `{"topics":["plan the export"]}`, nil
			}
			svc.saveMessages = func(ctx context.Context, mem *CreateMemoryResponse, rows []map[string]any) error {
				for _, row := range rows {
					if memoryStringParam(row["message_type"]) == memoryTopicsMessageType {
						return tc.saveErr
					}
				}
				return store.save(ctx, mem, rows)
			}
			msg := MemoryMessage{UserID: "user-1", AgentID: "agent-1", SessionID: "session-1", UserInput: "save fails", AgentResponse: "retry"}
			res, err := svc.queueSaveToMemoryTask(t.Context(), []string{"mem-1"}, msg, "topic-save-errors")
			if err != nil || len(res.Tasks) != 1 {
				t.Fatalf("queue = %+v, %v", res, err)
			}
			_, err = svc.HandleSaveToMemoryTask(t.Context(), res.Tasks[0].TaskID, "worker-1")
			if err == nil || !errors.Is(err, tc.saveErr) {
				t.Fatalf("handle error = %v, want %v", err, tc.saveErr)
			}
			rawTask, err := svc.memoryTaskDAO.GetByID(t.Context(), db, res.Tasks[0].TaskID)
			if err != nil || rawTask.State == entity.MemoryTaskStateCompleted {
				t.Fatalf("raw task = %+v, %v", rawTask, err)
			}
			if got := memoryTopicsRowTypeCounts(store.rows)[memoryTopicsMessageType]; got != 0 {
				t.Fatalf("topic rows = %d, want none", got)
			}
			var extractTasks int64
			if err := db.Model(&entity.MemoryTask{}).Where("kind = ?", entity.MemoryTaskKindExtract).Count(&extractTasks).Error; err != nil || extractTasks != 0 {
				t.Fatalf("extract tasks = %d, %v", extractTasks, err)
			}
		})
	}
}

func TestMemoryRawWriteFailureSkipsTopics(t *testing.T) {
	for _, failType := range []string{"raw", memoryTranscriptMessageType} {
		t.Run(failType, func(t *testing.T) {
			db := rawFactsTestDB(t)
			cfg := config.DefaultMemoryIngestConfig()
			cfg.WriteTopics = true
			cfg.WriteTranscript = failType == memoryTranscriptMessageType
			store := newMemoryTopicsTestStore()
			svc := NewMemoryMessageService(NewMemoryService(db, store, WithMemoryConfig(config.MemoryConfig{Ingest: cfg})))
			svc.taskPublisher = &recordingTaskPublisher{}
			svc.saveMessages = func(ctx context.Context, mem *CreateMemoryResponse, rows []map[string]any) error {
				for _, row := range rows {
					if memoryStringParam(row["message_type"]) == failType {
						return errors.New("source write failed")
					}
				}
				return store.save(ctx, mem, rows)
			}
			chatCalls := 0
			svc.consolidationChat = func(context.Context, *CreateMemoryResponse, string, string) (string, error) {
				chatCalls++
				return `{"topics":["should not run"]}`, nil
			}
			msg := MemoryMessage{UserID: "user-1", AgentID: "agent-1", SessionID: "session-1", UserInput: "write fails", AgentResponse: "retry"}
			res, err := svc.queueSaveToMemoryTask(t.Context(), []string{"mem-1"}, msg, "source-failure")
			if err != nil || len(res.Tasks) != 1 {
				t.Fatalf("queue = %+v, %v", res, err)
			}
			if _, err := svc.HandleSaveToMemoryTask(t.Context(), res.Tasks[0].TaskID, "worker-1"); err == nil {
				t.Fatal("expected raw write failure")
			}
			rawTask, err := svc.memoryTaskDAO.GetByID(t.Context(), db, res.Tasks[0].TaskID)
			if err != nil || rawTask.State == entity.MemoryTaskStateCompleted {
				t.Fatalf("raw task = %+v, %v", rawTask, err)
			}
			if chatCalls != 0 {
				t.Fatalf("topic model calls = %d, want none after source write failure", chatCalls)
			}
			if got := memoryTopicsRowTypeCounts(store.rows)[memoryTopicsMessageType]; got != 0 {
				t.Fatalf("topic rows = %d, want none", got)
			}
			var extractTasks int64
			if err := db.Model(&entity.MemoryTask{}).Where("kind = ?", entity.MemoryTaskKindExtract).Count(&extractTasks).Error; err != nil || extractTasks != 0 {
				t.Fatalf("extract tasks = %d, %v", extractTasks, err)
			}
		})
	}
}

func TestMemoryRawTopicsCancellationStopsHandoff(t *testing.T) {
	db := rawFactsTestDB(t)
	cfg := config.DefaultMemoryIngestConfig()
	cfg.WriteTopics = true
	store := newMemoryTopicsTestStore()
	svc := NewMemoryMessageService(NewMemoryService(db, store, WithMemoryConfig(config.MemoryConfig{Ingest: cfg})))
	svc.taskPublisher = &recordingTaskPublisher{}
	svc.saveMessages = store.save
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	svc.consolidationChat = func(context.Context, *CreateMemoryResponse, string, string) (string, error) {
		cancel()
		return `{"topics":["must not persist"]}`, nil
	}
	msg := MemoryMessage{UserID: "user-1", AgentID: "agent-1", SessionID: "session-1", UserInput: "cancel me", AgentResponse: "ok"}
	res, err := svc.queueSaveToMemoryTask(t.Context(), []string{"mem-1"}, msg, "cancel-topics")
	if err != nil || len(res.Tasks) != 1 {
		t.Fatalf("queue = %+v, %v", res, err)
	}
	_, err = svc.HandleSaveToMemoryTask(ctx, res.Tasks[0].TaskID, "worker-1")
	if err == nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("handle error = %v, want cancellation", err)
	}
	rawTask, err := svc.memoryTaskDAO.GetByID(t.Context(), db, res.Tasks[0].TaskID)
	if err != nil || rawTask.State == entity.MemoryTaskStateCompleted {
		t.Fatalf("raw task = %+v, %v", rawTask, err)
	}
	if got := memoryTopicsRowTypeCounts(store.rows)[memoryTopicsMessageType]; got != 0 {
		t.Fatalf("topic rows = %d, want none", got)
	}
	var extractTasks int64
	if err := db.Model(&entity.MemoryTask{}).Where("kind = ?", entity.MemoryTaskKindExtract).Count(&extractTasks).Error; err != nil || extractTasks != 0 {
		t.Fatalf("extract tasks = %d, %v", extractTasks, err)
	}
}

func TestMemoryRawTopicsLeaseLossStopsHandoff(t *testing.T) {
	db := rawFactsTestDB(t)
	cfg := config.DefaultMemoryIngestConfig()
	cfg.WriteTopics = true
	store := newMemoryTopicsTestStore()
	svc := NewMemoryMessageService(NewMemoryService(db, store, WithMemoryConfig(config.MemoryConfig{Ingest: cfg})))
	svc.taskPublisher = &recordingTaskPublisher{}
	svc.saveMessages = store.save
	msg := MemoryMessage{UserID: "user-1", AgentID: "agent-1", SessionID: "session-1", UserInput: "lease loss", AgentResponse: "ok"}
	res, err := svc.queueSaveToMemoryTask(t.Context(), []string{"mem-1"}, msg, "lease-loss-topics")
	if err != nil || len(res.Tasks) != 1 {
		t.Fatalf("queue = %+v, %v", res, err)
	}
	claim, ok, err := svc.memoryTaskDAO.Claim(t.Context(), db, res.Tasks[0].TaskID, "worker-1", memoryNow(), memoryTaskLeaseTTL, memoryTaskMaxAttempts)
	if err != nil || !ok {
		t.Fatalf("claim = %v, %v", ok, err)
	}
	expiry := &atomic.Int64{}
	expiry.Store(memoryNow().Add(time.Minute).UnixNano())
	ctx := context.WithValue(t.Context(), memoryLeaseKey{}, expiry)
	svc.consolidationChat = func(context.Context, *CreateMemoryResponse, string, string) (string, error) {
		expiry.Store(memoryNow().Add(-time.Minute).UnixNano())
		return `{"topics":["must not persist"]}`, nil
	}
	err = svc.resumeRawMemoryTask(ctx, claim.MemoryTask, "worker-1")
	if !errors.Is(err, dao.ErrMemoryTaskLeaseLost) {
		t.Fatalf("resume error = %v, want lease lost", err)
	}
	rawTask, err := svc.memoryTaskDAO.GetByID(t.Context(), db, res.Tasks[0].TaskID)
	if err != nil || rawTask.State == entity.MemoryTaskStateCompleted {
		t.Fatalf("raw task = %+v, %v", rawTask, err)
	}
	if got := memoryTopicsRowTypeCounts(store.rows)[memoryTopicsMessageType]; got != 0 {
		t.Fatalf("topic rows = %d, want none", got)
	}
	var extractTasks int64
	if err := db.Model(&entity.MemoryTask{}).Where("kind = ?", entity.MemoryTaskKindExtract).Count(&extractTasks).Error; err != nil || extractTasks != 0 {
		t.Fatalf("extract tasks = %d, %v", extractTasks, err)
	}
}

func TestMemoryRawTopicsRetrySkipsExistingSameSource(t *testing.T) {
	db := rawFactsTestDB(t)
	cfg := config.DefaultMemoryIngestConfig()
	cfg.WriteTopics = true
	store := newMemoryTopicsTestStore()
	svc := NewMemoryMessageService(NewMemoryService(db, store, WithMemoryConfig(config.MemoryConfig{Ingest: cfg})))
	svc.taskPublisher = &recordingTaskPublisher{}
	svc.saveMessages = store.save
	chatCalls := 0
	svc.consolidationChat = func(context.Context, *CreateMemoryResponse, string, string) (string, error) {
		chatCalls++
		return `{"topics":["first aspect","second aspect"]}`, nil
	}
	msg := MemoryMessage{UserID: "user-1", AgentID: "agent-1", SessionID: "session-1", UserInput: "retry me", AgentResponse: "ok"}
	res, err := svc.queueSaveToMemoryTask(t.Context(), []string{"mem-1"}, msg, "retry-topics")
	if err != nil || len(res.Tasks) != 1 {
		t.Fatalf("queue = %+v, %v", res, err)
	}
	raw := res.Tasks[0]
	if err := db.Exec("CREATE TRIGGER reject_extract BEFORE INSERT ON memory_task WHEN NEW.kind='extract' BEGIN SELECT RAISE(ABORT,'no facts'); END").Error; err != nil {
		t.Fatal(err)
	}
	if _, err := svc.HandleSaveToMemoryTask(t.Context(), raw.TaskID, "worker-1"); err == nil {
		t.Fatal("expected handoff failure")
	}
	if chatCalls != 1 || memoryTopicsRowTypeCounts(store.rows)[memoryTopicsMessageType] != 2 {
		t.Fatalf("first attempt topic calls = %d, rows = %v", chatCalls, memoryTopicsRowTypeCounts(store.rows))
	}
	rawTask, err := svc.memoryTaskDAO.GetByID(t.Context(), db, raw.TaskID)
	if err != nil || rawTask.State != entity.MemoryTaskStatePreparing || rawTask.NextRetryAt == nil {
		t.Fatalf("raw task after failed handoff = %+v, %v", rawTask, err)
	}
	if err := db.Model(rawTask).Update("next_retry_at", nil).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("DROP TRIGGER reject_extract").Error; err != nil {
		t.Fatal(err)
	}
	if disposition, err := svc.HandleSaveToMemoryTask(t.Context(), raw.TaskID, "worker-2"); err != nil || disposition != MemoryTaskAcknowledge {
		t.Fatalf("retry handle = %v, %v", disposition, err)
	}
	if chatCalls != 1 {
		t.Fatalf("retry called topic model again: %d", chatCalls)
	}
	if got := memoryTopicsRowTypeCounts(store.rows)[memoryTopicsMessageType]; got != 2 {
		t.Fatalf("topic rows after retry = %d, want 2", got)
	}
	rawTask, err = svc.memoryTaskDAO.GetByID(t.Context(), db, raw.TaskID)
	if err != nil || rawTask.State != entity.MemoryTaskStateCompleted {
		t.Fatalf("raw task after retry = %+v, %v", rawTask, err)
	}
	if _, err := svc.memoryTaskDAO.GetByID(t.Context(), db, memoryExtractionTaskID(raw.TaskID)); err != nil {
		t.Fatalf("extract task after retry: %v", err)
	}
}

func TestMemoryRawTopicsPerSourceInSameSession(t *testing.T) {
	db := rawFactsTestDB(t)
	cfg := config.DefaultMemoryIngestConfig()
	cfg.WriteTopics = true
	store := newMemoryTopicsTestStore()
	svc := NewMemoryMessageService(NewMemoryService(db, store, WithMemoryConfig(config.MemoryConfig{Ingest: cfg})))
	svc.taskPublisher = &recordingTaskPublisher{}
	svc.saveMessages = store.save
	chatCalls := 0
	svc.consolidationChat = func(context.Context, *CreateMemoryResponse, string, string) (string, error) {
		chatCalls++
		return `{"topics":["aspect"]}`, nil
	}
	for _, input := range []string{"first raw", "second raw"} {
		msg := MemoryMessage{UserID: "user-1", AgentID: "agent-1", SessionID: "shared-session", UserInput: input, AgentResponse: "ok"}
		res, err := svc.queueSaveToMemoryTask(t.Context(), []string{"mem-1"}, msg, input)
		if err != nil || len(res.Tasks) != 1 {
			t.Fatalf("queue %q = %+v, %v", input, res, err)
		}
		if disposition, err := svc.HandleSaveToMemoryTask(t.Context(), res.Tasks[0].TaskID, "worker-"+input); err != nil || disposition != MemoryTaskAcknowledge {
			t.Fatalf("handle %q = %v, %v", input, disposition, err)
		}
	}
	if chatCalls != 2 {
		t.Fatalf("topic model calls = %d, want 2 for two raw sources in one session", chatCalls)
	}
	sources := map[int64]int{}
	for _, row := range store.rows {
		if memoryStringParam(row["message_type"]) == memoryTopicsMessageType {
			sources[memoryInt64Param(row["source_id"])]++
		}
	}
	if len(sources) != 2 {
		t.Fatalf("topic sources = %v, want two raw sources", sources)
	}
	for source, count := range sources {
		if count != 1 {
			t.Fatalf("source %d topic rows = %d, want 1", source, count)
		}
	}
}

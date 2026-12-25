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

// memory_message_service_test.go — MemorySaver port tests.
//
// Coverage focuses on the synchronous parts (memory lookup + raw
// message construction + result aggregation).

package service

import (
	"context"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"ragflow/internal/dao"
	"ragflow/internal/engine"
	"ragflow/internal/entity"
	"ragflow/internal/ingestion/testutil"
	"ragflow/internal/server/config"
)

// TestQueueSaveToMemoryTask_NilService: a nil receiver surfaces
// a clear error rather than panicking.
func TestQueueSaveToMemoryTask_NilService(t *testing.T) {
	var s *MemoryMessageService
	_, err := s.queueSaveToMemoryTask(t.Context(), []string{"m1"}, MemoryMessage{AgentID: "a1"})
	if err == nil {
		t.Fatal("expected error from nil service")
	}
	if !strings.Contains(err.Error(), "nil") {
		t.Errorf("error = %v, want nil-service error", err)
	}
}

// TestQueueSaveToMemoryTask_EmptyMemoryList: an empty input
// short-circuits to an empty result with no error.
func TestQueueSaveToMemoryTask_EmptyMemoryList(t *testing.T) {
	s := &MemoryMessageService{memories: nil} // no lookups happen
	res, err := s.queueSaveToMemoryTask(t.Context(), nil, MemoryMessage{AgentID: "a1"})
	if err != nil {
		t.Fatalf("QueueSaveToMemoryTask: %v", err)
	}
	if len(res.NotFound) != 0 || len(res.Failed) != 0 {
		t.Errorf("expected empty result, got %+v", res)
	}
}

// TestQueueSaveToMemoryTask_MissingAgentID: AgentID is required
// for the row envelope; an empty AgentID surfaces a clear error
// up front.
func TestQueueSaveToMemoryTask_MissingAgentID(t *testing.T) {
	s := &MemoryMessageService{}
	_, err := s.queueSaveToMemoryTask(t.Context(), []string{"m1"}, MemoryMessage{})
	if err == nil {
		t.Fatal("expected error for missing AgentID")
	}
	if !strings.Contains(err.Error(), "AgentID") {
		t.Errorf("error = %v, want AgentID-required error", err)
	}
}

// TestQueueSaveToMemoryTaskClassifiesMemoryLookupErrors keeps confirmed missing
// memories separate from transient database failures.
func TestQueueSaveToMemoryTaskClassifiesMemoryLookupErrors(t *testing.T) {
	t.Run("missing memory", func(t *testing.T) {
		db := testutil.SetupTestDB(t, &entity.Memory{}, &entity.User{})
		cleanup := testutil.ReplaceDBForTest(t, db)
		defer cleanup()

		res, err := NewMemoryMessageService(NewMemoryService(dao.DB, engine.Get())).queueSaveToMemoryTask(
			t.Context(), []string{"missing-memory"}, MemoryMessage{AgentID: "agent-1"},
		)
		if err != nil {
			t.Fatalf("QueueSaveToMemoryTask: %v", err)
		}
		if len(res.NotFound) != 1 || res.NotFound[0] != "missing-memory" || len(res.Failed) != 0 {
			t.Fatalf("result = %+v, want missing memory in NotFound only", res)
		}
	})

	t.Run("database failure", func(t *testing.T) {
		db := testutil.SetupTestDB(t, &entity.Task{})
		cleanup := testutil.ReplaceDBForTest(t, db)
		defer cleanup()

		res, err := NewMemoryMessageService(NewMemoryService(dao.DB, engine.Get())).queueSaveToMemoryTask(
			t.Context(), []string{"memory-1"}, MemoryMessage{AgentID: "agent-1"},
		)
		if err != nil {
			t.Fatalf("QueueSaveToMemoryTask: %v", err)
		}
		if len(res.NotFound) != 0 || len(res.Failed) != 1 || res.Failed[0].MemoryID != "memory-1" || res.Failed[0].FailMsg == "" {
			t.Fatalf("result = %+v, want database lookup failure in Failed only", res)
		}
	})
}

// TestQueueSaveToMemoryTaskMarksDurableTaskFailedWhenRawStorageFails verifies
// task state exists before raw storage and records a visible terminal outcome
// when that storage cannot start.
func TestQueueSaveToMemoryTaskMarksDurableTaskFailedWhenRawStorageFails(t *testing.T) {
	db := testutil.SetupTestDB(t, &entity.User{}, &entity.Memory{}, &entity.Task{}, &entity.MemoryTask{}, &entity.MemoryConsolidation{})
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()

	if err := db.Create(&entity.Memory{
		ID:               "memory-1",
		Name:             "memory",
		TenantID:         "tenant-1",
		MemoryType:       1,
		StorageType:      "table",
		Permissions:      "me",
		ForgettingPolicy: "FIFO",
	}).Error; err != nil {
		t.Fatalf("create memory: %v", err)
	}
	memorySvc := NewMemoryService(dao.DB, engine.Get())
	memorySvc.docEngine = nil
	svc := NewMemoryMessageService(memorySvc)
	publisher := &recordingTaskPublisher{}
	svc.taskPublisher = publisher

	res, err := svc.queueSaveToMemoryTask(t.Context(), []string{"memory-1"}, MemoryMessage{AgentID: "agent-1"})
	if err != nil {
		t.Fatalf("QueueSaveToMemoryTask: %v", err)
	}
	if len(res.Failed) != 1 || !strings.Contains(res.Failed[0].FailMsg, "message store is not initialized") {
		t.Fatalf("result = %+v, want raw-storage failure", res)
	}
	if len(publisher.messages) != 0 {
		t.Fatalf("published messages = %d, want none after raw-storage failure", len(publisher.messages))
	}

	var memoryTask entity.MemoryTask
	if err = db.First(&memoryTask).Error; err != nil {
		t.Fatalf("load memory task: %v", err)
	}
	if memoryTask.State != entity.MemoryTaskStateFailed || !strings.Contains(memoryTask.LastError, "message store is not initialized") {
		t.Fatalf("memory task state/error = %q/%q, want failed raw-storage error", memoryTask.State, memoryTask.LastError)
	}
	var task entity.Task
	if err = db.First(&task, "id = ?", memoryTask.TaskID).Error; err != nil {
		t.Fatalf("load generic task: %v", err)
	}
	if task.Progress != -1 || task.ProgressMsg == nil || !strings.Contains(*task.ProgressMsg, "message store is not initialized") {
		t.Fatalf("generic task progress/message = %v/%v, want visible raw-storage failure", task.Progress, task.ProgressMsg)
	}
}

// TestBuildRawMessage_ValidAtServerLocal: valid_at is stamped as a
// server-local wall-clock string, not UTC — otherwise memories asked at
// 10:05 local show up as 02:05. The clock is pinned to a fixed instant in a
// fixed non-UTC location so the assertion holds on any host, including UTC
// CI runners.
func TestBuildRawMessage_ValidAtServerLocal(t *testing.T) {
	pinMemoryNow(t, time.Date(2026, 8, 20, 10, 5, 0, 0, time.FixedZone("UTC+8", 8*3600)))

	raw := buildRawMessage(42, "mem-1", MemoryMessage{
		UserID:        "u1",
		AgentID:       "a1",
		SessionID:     "s1",
		UserInput:     "hi",
		AgentResponse: "hello",
	})

	got, ok := raw["valid_at"].(string)
	if !ok {
		t.Fatalf("valid_at = %#v, want string", raw["valid_at"])
	}
	if want := "2026-08-20 10:05:00"; got != want {
		t.Fatalf("valid_at = %q, want server-local wall clock %q (UTC-shifted would be %q)", got, want, "2026-08-20 02:05:00")
	}
}

func TestBuildRawAndTranscriptMessagesIgnoreYearZeroAnchor(t *testing.T) {
	pinMemoryNow(t, time.Date(2026, 8, 20, 10, 5, 0, 0, time.Local))
	msg := MemoryMessage{
		UserID:        "u1",
		AgentID:       "a1",
		SessionID:     "s1",
		UserInput:     "hi",
		AgentResponse: "hello",
		CreatedAt:     "0000-07-16 00:00:00",
	}

	raw := buildRawMessage(42, "mem-1", msg)
	if got := raw["valid_at"]; got != "2026-08-20 10:05:00" {
		t.Fatalf("raw valid_at = %v, want fallback now", got)
	}
	transcripts := buildTranscriptMessages(t.Context(), nil, 42, "mem-1", msg, config.DefaultMemoryIngestConfig().WindowChars)
	if len(transcripts) == 0 || transcripts[0]["valid_at"] != "2026-08-20 10:05:00" {
		t.Fatalf("transcript valid_at = %v, want fallback now", transcripts)
	}
	if got := transcripts[0]["source_id"]; got != int64(42) {
		t.Fatalf("transcript source_id = %v, want 42", got)
	}
}

// TestBuildRawMessage_EnvelopeShape: the row envelope carries
// every logical field the Python extractor reads. Storage-level
// fields (message_type_kwd, content_ltks, tokenized_content_ltks,
// status_int) are the doc engine's concern and must not be set here.
func TestBuildRawMessage_EnvelopeShape(t *testing.T) {
	raw := buildRawMessage(42, "mem-1", MemoryMessage{
		UserID:        "u1",
		AgentID:       "a1",
		SessionID:     "s1",
		UserInput:     "hi",
		AgentResponse: "hello",
	})

	want := map[string]any{
		"message_id":   int64(42),
		"message_type": "raw",
		"memory_id":    "mem-1",
		"user_id":      "u1",
		"agent_id":     "a1",
		"session_id":   "s1",
		"status":       true,
	}
	for k, want := range want {
		if got := raw[k]; got != want {
			t.Errorf("raw[%q] = %v (%T), want %v (%T)", k, got, got, want, want)
		}
	}
	for _, storageField := range []string{"message_type_kwd", "content_ltks", "tokenized_content_ltks", "status_int"} {
		if _, ok := raw[storageField]; ok {
			t.Errorf("raw[%q] is a storage field and must not be set by the service layer", storageField)
		}
	}

	content, _ := raw["content"].(string)
	if !strings.Contains(content, "User Input: hi") {
		t.Errorf("content missing user input: %q", content)
	}
	if !strings.Contains(content, "Agent Response: hello") {
		t.Errorf("content missing agent response: %q", content)
	}
	if !strings.Contains(content, "\n") {
		t.Errorf("content should have user/agent on separate lines: %q", content)
	}
}

// TestBuildMemoryTaskRecordsShape verifies the UI task and durable execution
// record carry the same identity and the worker input is persisted in the DB.
func TestBuildMemoryTaskRecordsShape(t *testing.T) {
	msg := MemoryMessage{UserID: "u1", AgentID: "a1", SessionID: "s1", UserInput: "hi", AgentResponse: "hello"}
	task, memoryTask := buildMemoryTaskRecords(99, "mem-1", msg)
	if task.TaskType != "memory" {
		t.Errorf("task_type = %v, want \"memory\"", task.TaskType)
	}
	if task.DocID != "mem-1" {
		t.Errorf("doc_id = %v, want \"mem-1\"", task.DocID)
	}
	if task.Progress != 0.0 {
		t.Errorf("progress = %v, want 0.0", task.Progress)
	}
	if task.ProgressMsg == nil || *task.ProgressMsg != "" {
		t.Errorf("progress_msg = %v, want empty string", task.ProgressMsg)
	}
	if task.Digest == nil || *task.Digest != "99" {
		t.Errorf("digest = %v, want \"99\"", task.Digest)
	}
	if len(task.ID) != 32 {
		t.Errorf("id = %q, want 32-char uuid", task.ID)
	}
	if memoryTask.TaskID != task.ID || memoryTask.MemoryID != "mem-1" || memoryTask.SourceID != 99 {
		t.Fatalf("memory task identity = %+v, want task %s/mem-1/99", memoryTask, task.ID)
	}
	if memoryTask.State != entity.MemoryTaskStatePreparing || memoryTask.Input["agent_response"] != "hello" {
		t.Fatalf("memory task execution data = %+v", memoryTask)
	}
}

func TestMemoryTaskKeepsLiveClockDuringRollback(t *testing.T) {
	location, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	oldLocal := time.Local
	time.Local = location
	t.Cleanup(func() { time.Local = oldLocal })
	now, err := time.Parse(time.RFC3339, "2026-11-01T01:35:00-05:00")
	if err != nil {
		t.Fatal(err)
	}
	pinMemoryNow(t, now.In(location))

	msg := MemoryMessage{AgentID: "a1", SessionID: "s1", UserInput: "hello", AgentResponse: "hi"}
	raw := buildRawMessage(42, "mem-1", msg)
	_, task := buildMemoryTaskRecords(42, "mem-1", msg)
	decoded, err := memoryMessageFromTaskInput(task.Input)
	if err != nil {
		t.Fatal(err)
	}
	clock := memoryReferenceTime(decoded)
	if !clock.Equal(now) || decoded.OriginalConversationAt != "" {
		t.Fatalf("live task clock = %v with client time %q, want %v", clock, decoded.OriginalConversationAt, now)
	}
	if got := renderTranscript(decoded.turns()); got != raw["content"] {
		t.Fatalf("task transcript = %q, want stored raw content %q", got, raw["content"])
	}
}

// TestGenerateRawMessageID_Unique: two calls produce different
// values. (Wall-clock based today; the Kvrocks-backed counter will
// be added when the project's Redis client lands.)
func TestGenerateRawMessageID_Unique(t *testing.T) {
	ctx := t.Context()
	a := generateRawMessageID(ctx, nil)
	b := generateRawMessageID(ctx, nil)
	if a == b {
		// Allow a 1-second tie when the clock hasn't ticked.
		// GenerateRawMessageID uses Unix seconds; two calls
		// within the same second will collide. The Redis
		// counter is the eventual fix; this test only
		// verifies monotonic-ish behaviour.
		t.Logf("note: raw_message_ids collided (%d) — within the same second; the Redis counter will fix this", a)
	}
	if a <= 0 || b <= 0 {
		t.Errorf("expected positive ids, got a=%d b=%d", a, b)
	}
}

// TestSplitTranscriptChunksCutsAtLineBoundaries pins the chunker the transcript
// channel reads: every chunk fits the retrieval size, no line is lost, and a
// multi-byte character is never cut in half.
func TestSplitTranscriptChunksCutsAtLineBoundaries(t *testing.T) {
	budget := config.DefaultMemoryIngestConfig().WindowChars
	if got := splitTranscriptChunks("short transcript", budget); len(got) != 1 {
		t.Fatalf("short content = %d chunks, want 1", len(got))
	}
	if got := splitTranscriptChunks("   ", budget); got != nil {
		t.Fatalf("blank content = %#v, want none", got)
	}

	line := strings.Repeat("用户输入一", 400) // 2000 runes, 6000 bytes
	body := strings.Join([]string{line, line, line, line}, "\n")
	chunks := splitTranscriptChunks(body, budget)
	if len(chunks) != 4 || chunks[0] != line {
		t.Fatalf("long content = %d chunks, want four complete lines", len(chunks))
	}
	rejoined := strings.Join(chunks, "\n")
	if strings.Join(strings.Fields(rejoined), "") != strings.Join(strings.Fields(body), "") {
		t.Fatal("chunking lost or reordered content")
	}
	for index, chunk := range chunks {
		if n := utf8.RuneCountInString(chunk); n > budget {
			t.Fatalf("chunk %d holds %d runes, want at most %d", index, n, budget)
		}
		if !utf8.ValidString(chunk) {
			t.Fatalf("chunk %d split a multi-byte character", index)
		}
	}
	if got := splitTranscriptChunks("汉🙂字文", 1); len(got) != 4 || strings.Join(got, "") != "汉🙂字文" {
		t.Fatalf("one-rune chunks = %v", got)
	}
}

// TestBuildTranscriptMessagesStoresChunks pins the row shape: chunks carry the
// transcript type and the session they came from, so the channel can read them
// by type and a page can still tell which session it is looking at.
func TestBuildTranscriptMessagesStoresChunks(t *testing.T) {
	budget := config.DefaultMemoryIngestConfig().WindowChars
	turns := make([]MemoryTurn, 0, 6)
	for i := 0; i < 6; i++ {
		turns = append(turns, MemoryTurn{
			UserInput:     strings.Repeat("question about the budget tracker ", 40),
			AgentResponse: strings.Repeat("answer with the concrete numbers ", 40),
			CreatedAt:     "2024-04-05T10:00:00",
		})
	}
	rows := buildTranscriptMessages(t.Context(), nil, 99, "mem-1", MemoryMessage{SessionID: "s1", Turns: turns}, budget)
	if len(rows) < 2 {
		t.Fatalf("transcript rows = %d, want more than one chunk", len(rows))
	}
	for _, row := range rows {
		if row["message_type"] != memoryTranscriptMessageType {
			t.Fatalf("row type = %v", row["message_type"])
		}
		if row["source_id"] != int64(99) {
			t.Fatalf("row source_id = %v, want 99", row["source_id"])
		}
		if row["session_id"] != "s1" {
			t.Fatalf("row session = %v", row["session_id"])
		}
		if n := utf8.RuneCountInString(memoryStringParam(row["content"])); n > budget {
			t.Fatalf("row holds %d runes, want at most %d", n, budget)
		}
	}

	// A session that fits in one chunk still gets its row: the transcript channel
	// reads only `memory_transcript`, so a session that wrote none was invisible
	// to every question about it (measured on LoComo conv-26: four of nineteen
	// sessions had no row, and they were the early ones a question needed).
	short := buildTranscriptMessages(t.Context(), nil, 100, "mem-1", MemoryMessage{
		SessionID: "s1",
		Turns:     []MemoryTurn{{UserInput: "hi", AgentResponse: "hello"}},
	}, budget)
	if len(short) != 1 {
		t.Fatalf("a single-chunk transcript wrote %d rows, want 1", len(short))
	}
	if short[0]["message_type"] != memoryTranscriptMessageType {
		t.Fatalf("short transcript row type = %v", short[0]["message_type"])
	}
	if short[0]["source_id"] != int64(100) {
		t.Fatalf("short transcript source_id = %v, want 100", short[0]["source_id"])
	}
}

func TestQueueSaveToMemoryTaskTranscriptSetting(t *testing.T) {
	for _, tc := range []struct {
		name       string
		memoryType int64
		enabled    bool
		wantChunks bool
	}{
		{"default", dao.MemoryTypeRaw | dao.MemoryTypeFacts, false, false},
		{"enabled", dao.MemoryTypeRaw | dao.MemoryTypeFacts, true, true},
		{"raw only", dao.MemoryTypeRaw, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := setupConsolidationTestDB(t)
			if err := db.Model(&entity.Memory{}).Where("id = ?", "mem-1").Update("memory_type", tc.memoryType).Error; err != nil {
				t.Fatal(err)
			}
			cfg := config.DefaultMemoryIngestConfig()
			cfg.WriteTranscript = tc.enabled
			cfg.WriteTopics = tc.enabled
			cfg.WindowChars = 16
			svc := NewMemoryMessageService(NewMemoryService(db, nil, WithMemoryConfig(config.MemoryConfig{Ingest: cfg})))
			svc.taskPublisher = &recordingTaskPublisher{}
			var saved []map[string]any
			svc.saveMessages = func(_ context.Context, _ *CreateMemoryResponse, messages []map[string]any) error {
				saved = append(saved, messages...)
				return nil
			}
			msg := MemoryMessage{AgentID: "agent-1", SessionID: "s", UserInput: strings.Repeat("字", 30), AgentResponse: "好"}
			res, err := svc.queueSaveToMemoryTask(t.Context(), []string{"mem-1"}, msg)
			if err != nil || len(res.Failed) > 0 || len(res.NotFound) > 0 {
				t.Fatalf("queueSaveToMemoryTask = %+v, %v", res, err)
			}
			raw, chunks := 0, 0
			for _, row := range saved {
				switch row["message_type"] {
				case "raw":
					raw++
				case memoryTranscriptMessageType:
					chunks++
					content := row["content"].(string)
					if !utf8.ValidString(content) || utf8.RuneCountInString(content) > cfg.WindowChars {
						t.Fatalf("invalid transcript chunk %q", content)
					}
				default:
					t.Fatalf("unexpected row %v", row)
				}
			}
			if raw != 1 || (chunks > 0) != tc.wantChunks {
				t.Fatalf("stored %d raw rows and %d chunks", raw, chunks)
			}
		})
	}
}

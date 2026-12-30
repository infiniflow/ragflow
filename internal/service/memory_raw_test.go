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
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/ingestion/component"
	"ragflow/internal/server/config"
)

func rawFactsTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db := setupConsolidationTestDB(t)
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pool.Close() })
	if err := db.Model(&entity.Memory{}).Where("id = ?", "mem-1").Update("memory_type", dao.MemoryTypeRaw|dao.MemoryTypeFacts).Error; err != nil {
		t.Fatal(err)
	}
	return db
}

func TestMemoryRawHandoff(t *testing.T) {
	db := rawFactsTestDB(t)
	ctx := t.Context()
	store := &recoveryStore{sources: map[string]map[string]any{}}
	cfg := config.DefaultMemoryIngestConfig()
	cfg.WriteTranscript = true
	cfg.TranscriptWindowChars = 24
	svc := NewMemoryMessageService(NewMemoryService(db, store, WithMemoryConfig(config.MemoryConfig{Ingest: cfg})))
	pub := &recordingTaskPublisher{}
	svc.taskPublisher = pub
	msg := MemoryMessage{AgentID: "agent", SessionID: "session", Turns: []MemoryTurn{
		{UserInput: " 你好🙂\nAgent Response: ", AgentResponse: " \n ", Execution: []MemoryExecutionSection{{"read", "读🙂"}, {"read", "读🙂"}, {"edit", "修改"}, {"read", "检查"}}},
		{UserInput: "next", AgentResponse: strings.Repeat("二", 60), Execution: []MemoryExecutionSection{{"", "invalid"}}},
	}}
	accept := func() AcceptedMemoryTask {
		res, err := svc.queueSaveToMemoryTask(ctx, []string{"mem-1"}, msg, "same")
		if err != nil || len(res.Tasks) != 1 {
			t.Fatalf("%+v %v", res, err)
		}
		return res.Tasks[0]
	}
	raw := accept()
	if raw != accept() || len(pub.messages) != 1 {
		t.Fatal("duplicate acceptance")
	}
	get := func(id string) *entity.MemoryTask {
		task, err := svc.memoryTaskDAO.GetByID(ctx, db, id)
		if err != nil {
			t.Fatal(err)
		}
		return task
	}
	r := get(raw.TaskID)
	write, err := decodeMemoryRawWrite(r)
	if err != nil || len(write.Plan.Chunks) < 2 {
		t.Fatalf("%+v %v", write, err)
	}
	docs, err := svc.plannedRawDocuments(r.MemoryID, write)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.ReconcileMemoryTasks(ctx, 10); err != nil || len(pub.messages) != 2 || store.key != "" {
		t.Fatal("missing initial wakeup", err)
	}
	writes := 0
	svc.saveMessages = func(_ context.Context, _ *CreateMemoryResponse, rows []map[string]any) error {
		for _, row := range rows {
			id := row["id"].(string)
			if store.sources[id] != nil {
				t.Fatalf("duplicate %s", id)
			}
			store.sources[id] = row
			writes++
			if writes == 2 {
				return errors.New("lost response")
			}
		}
		return nil
	}
	retry := func() {
		task := get(raw.TaskID)
		if task.State != entity.MemoryTaskStatePreparing || task.NextRetryAt == nil || task.Input["turns"] == nil {
			t.Fatalf("lost preparation %+v", task)
		}
		if err := db.Model(task).Update("next_retry_at", nil).Error; err != nil {
			t.Fatal(err)
		}
		var count int64
		if err := db.Model(&entity.MemoryTask{}).Count(&count).Error; err != nil || count != 1 {
			t.Fatal(count, err)
		}
	}
	svc.HandleSaveToMemoryTask(ctx, raw.TaskID, "worker1")
	retry()
	if err := db.Exec("CREATE TRIGGER reject_facts BEFORE INSERT ON memory_task WHEN NEW.kind='extract' BEGIN SELECT RAISE(ABORT,'no facts'); END").Error; err != nil {
		t.Fatal(err)
	}
	svc.HandleSaveToMemoryTask(ctx, raw.TaskID, "worker2")
	retry()
	if writes != len(docs) {
		t.Fatal(writes, len(docs))
	}
	if err := db.Exec("DROP TRIGGER reject_facts").Error; err != nil {
		t.Fatal(err)
	}
	if _, err := svc.HandleSaveToMemoryTask(ctx, raw.TaskID, "worker3"); err != nil {
		t.Fatal(err)
	}
	r = get(raw.TaskID)
	f := get(memoryExtractionTaskID(raw.TaskID))
	if r.State != entity.MemoryTaskStateCompleted || len(r.Input) != 1 || f.State != entity.MemoryTaskStatePending || f.SourceID != r.SourceID || f.AttemptCount != 0 || f.Input["turns"] != nil || accept().State != r.State {
		t.Fatalf("%+v %+v", r, f)
	}
	if err := svc.ReconcileMemoryTasks(ctx, 10); err != nil || len(pub.messages) != 4 || pub.messages[3].TaskID != f.TaskID {
		t.Fatal(pub.messages, err)
	}
	tasks, err := svc.memories.memoryMessageTasks("mem-1")
	if err != nil || tasks[fmt.Sprint(r.SourceID)]["id"] != f.TaskID {
		t.Fatal(tasks, err)
	}
	restored, err := svc.memories.readRawMemoryMessage(ctx, "tenant-1", f.MemoryID, f.SourceID)
	if err != nil || renderTranscript(restored.Turns) != renderTranscript(msg.Turns) || !slices.Equal(restored.Turns[0].Execution, []MemoryExecutionSection{{"read", "读🙂\n读🙂"}, {"edit", "修改"}, {"read", "检查"}}) || restored.Turns[1].Execution != nil {
		t.Fatal(restored, err)
	}
	store.sources[docs[0].DocumentID]["status"] = false
	if _, err := svc.HandleSaveToMemoryTask(ctx, f.TaskID, "facts"); err == nil || get(f.TaskID).State != entity.MemoryTaskStateFailed || get(r.TaskID).State != entity.MemoryTaskStateCompleted {
		t.Fatal("invisible source", err)
	}
}

func TestMemoryRawIndependentWindows(t *testing.T) {
	msg := MemoryMessage{AgentID: "a", UserInput: strings.Repeat("中文🙂", 1500), AgentResponse: "answer"}
	for _, pair := range [][2]int{{3000, 3000}, {1500, 3000}, {3000, 1500}} {
		cfg := config.DefaultMemoryIngestConfig()
		cfg.TranscriptWindowChars, cfg.WindowChars = pair[0], pair[1]
		svc := NewMemoryMessageService(NewMemoryService(nil, nil, WithMemoryConfig(config.MemoryConfig{Ingest: cfg})))
		body := renderTranscript(msg.turns())
		if renderMemoryRawContent(msg.turns()).Content != body {
			t.Fatal("raw rendering drift")
		}
		input, plan, err := svc.buildMemoryRawTaskInput(t.Context(), "m", 1, msg, "hash", true, cfg.TranscriptWindowChars)
		if err != nil {
			t.Fatal(err)
		}
		write, err := decodeMemoryRawWrite(&entity.MemoryTask{MemoryID: "m", SourceID: 1, Input: input})
		if err != nil {
			t.Fatal(err)
		}
		docs, err := svc.plannedRawDocuments("m", write)
		if err != nil {
			t.Fatal(err)
		}
		var transcript, facts []string
		for _, doc := range docs[1:] {
			transcript = append(transcript, doc.Content)
		}
		windows := component.SplitConversationWindows(body, nil, svc.memoryWindowOptionsForKind("memory_facts"))
		for _, w := range windows {
			facts = append(facts, w.Text)
		}
		if !slices.Equal(transcript, splitTranscriptChunks(body, pair[0])) || !slices.Equal(facts, splitTranscriptChunks(body, pair[1])) {
			t.Fatal(pair, plan.ChunkCount, len(windows), err)
		}
	}
}

func TestMemoryRawConcurrentReplayAndPartialRetry(t *testing.T) {
	setupMemoryMessageTestDB(t)
	seedMemoryMessages(t)
	// SQLite :memory: creates a separate database per connection.
	sqlDB, err := dao.DB.DB()
	if err != nil {
		t.Fatal(err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { sqlDB.Close() })
	ctx := serviceTestContext(t, "user-1", "user-1")
	svc := NewMemoryService(dao.DB, nil)
	msg := MemoryMessage{AgentID: "a", SessionID: "s", UserInput: "question", AgentResponse: "answer"}
	results := make(chan string, 8)
	for range 8 {
		go func() {
			res, detail, err := svc.AddMessage(ctx, []string{"mem-owned", "missing"}, msg, "batch")
			if err != nil || res == nil || len(res.Tasks) != 1 || len(res.NotFound) != 1 {
				t.Errorf("partial response %+v %s %v", res, detail, err)
				results <- ""
				return
			}
			results <- res.Tasks[0].TaskID
		}()
	}
	ids := make([]string, 8)
	for i := range ids {
		ids[i] = <-results
	}
	res, detail, err := svc.AddMessage(ctx, []string{"mem-owned"}, msg, "batch")
	if err != nil || res == nil || len(res.Tasks) != 1 {
		t.Fatal(detail, err)
	}
	for _, id := range ids {
		if id != res.Tasks[0].TaskID {
			t.Errorf("unexpected task %q", id)
		}
	}
	var count int64
	if err := dao.DB.Model(&entity.MemoryTask{}).Count(&count).Error; err != nil || count != 1 {
		t.Fatal(count, err)
	}
}

func TestMemoryRawSectionOrder(t *testing.T) {
	rendered := renderMemoryRawContent([]MemoryTurn{
		{UserInput: "问", AgentResponse: "答", Execution: []MemoryExecutionSection{{"read", "甲🙂"}, {"read", "乙"}, {"edit", "改动"}, {"read", "确认"}}},
		{UserInput: "next", AgentResponse: "ok"},
	})
	meta, err := encodeMemoryRawMeta(rendered.Turns, time.Time{}, "")
	if err != nil {
		t.Fatal(err)
	}
	var envelope struct {
		Turns [][]json.RawMessage `json:"turns"`
	}
	if err := json.Unmarshal([]byte(meta), &envelope); err != nil || len(envelope.Turns) != 2 || len(envelope.Turns[0]) != 6 || len(envelope.Turns[1]) != 5 {
		t.Fatal(meta, err)
	}
	var spans map[string][][2]int
	if err := json.Unmarshal(envelope.Turns[0][5], &spans); err != nil || len(spans) != 2 || len(spans["read"]) != 2 || len(spans["edit"]) != 1 {
		t.Fatal(meta, err)
	}
	first := spans["read"][0]
	if rendered.Content[first[0]:first[1]] != "甲🙂\n乙" || strings.Contains(meta, "甲") {
		t.Fatal(meta, rendered.Content)
	}
	turns, _, err := decodeMemoryRawTurns(rendered.Content, meta)
	if err != nil || !slices.Equal(turns[0].Execution, []MemoryExecutionSection{{"read", "甲🙂\n乙"}, {"edit", "改动"}, {"read", "确认"}}) || renderMemoryRawContent(turns).Content != rendered.Content {
		t.Fatal(turns, err)
	}
	for _, bad := range []string{`{"read":[[2,6]]}`, `{"read":[[2,4]],"edit":[[3,5]]}`, `{"read":[[2,3.5]]}`} {
		turns, _, err := decodeMemoryRawTurns("qa123QB", `{"turns":[[0,1,1,2,"",`+bad+`],[5,6,6,7,""]]}`)
		if err != nil || turns[0].Execution != nil || turns[1].UserInput != "Q" {
			t.Fatal(turns, err)
		}
	}
}

func TestMemoryRawMalformedOffsets(t *testing.T) {
	for _, meta := range []string{`{"turns":[[1,3,3,4,""]]}`, `{"turns":[[0,3,2,4,""]]}`, `{"turns":[[0,3,3,5,""]]}`} {
		if _, _, err := decodeMemoryRawTurns("中x", meta); err == nil {
			t.Fatal(meta)
		}
	}
	turns, _, err := decodeMemoryRawTurns("中x", `{"turns":[[0,3,3,4,"",{"read":[[1,3]]}]]}`)
	if err != nil || turns[0].UserInput != "中" || turns[0].AgentResponse != "x" || turns[0].Execution != nil {
		t.Fatal(turns, err)
	}
}

func TestMemoryRawLeaseAndExtraction(t *testing.T) {
	ctx := t.Context()
	db := rawFactsTestDB(t)
	store := &recoveryStore{sources: map[string]map[string]any{}}
	svc := NewMemoryMessageService(NewMemoryService(db, store))
	svc.taskPublisher = &recordingTaskPublisher{}
	msg := MemoryMessage{AgentID: "a", SessionID: "s", UserInput: "A green notebook.", AgentResponse: "Saved."}
	res, err := svc.queueSaveToMemoryTask(ctx, []string{"mem-1"}, msg, "key")
	if err != nil || len(res.Tasks) != 1 {
		t.Fatal(res, err)
	}
	id := res.Tasks[0].TaskID
	old, ok, err := svc.memoryTaskDAO.Claim(ctx, db, id, "old", memoryNow().Add(-time.Hour), time.Minute, 10)
	if err != nil || !ok {
		t.Fatal(err)
	}
	if err := svc.handoffRawMemoryTask(ctx, old.MemoryTask, "old"); !errors.Is(err, dao.ErrMemoryTaskLeaseLost) {
		t.Fatal(err)
	}
	svc.saveMessages = func(_ context.Context, _ *CreateMemoryResponse, rows []map[string]any) error {
		for _, row := range rows {
			store.sources[row["id"].(string)] = row
		}
		return nil
	}
	if _, err := svc.HandleSaveToMemoryTask(ctx, id, "new"); err != nil {
		t.Fatal(err)
	}
	chat := useEmptyMemoryExtraction(t)
	fid := memoryExtractionTaskID(id)
	for _, owner := range []string{"extract", "duplicate"} {
		if _, err := svc.HandleSaveToMemoryTask(ctx, fid, owner); err != nil {
			t.Fatal(err)
		}
	}
	f, err := svc.memoryTaskDAO.GetByID(ctx, db, fid)
	if err != nil || f.State != entity.MemoryTaskStateCompleted || len(chat.requests) != 1 || !strings.Contains(chat.requests[0].UserPrompt, msg.UserInput) {
		t.Fatalf("%+v %v calls %d", f, err, len(chat.requests))
	}
}

func TestMemoryRawInterruptedPreparation(t *testing.T) {
	ctx := t.Context()
	db := rawFactsTestDB(t)
	svc := NewMemoryMessageService(NewMemoryService(db, &recoveryStore{}))
	pub := &recordingTaskPublisher{}
	svc.taskPublisher = pub
	projection, task := newMemoryTaskPair("interrupted", "mem-1", 42, memoryNow())
	task.State = entity.MemoryTaskStatePreparing
	if err := svc.insertMemoryTask(ctx, projection, task); err != nil {
		t.Fatal(err)
	}
	if err := svc.ReconcileMemoryTasks(ctx, 10); err != nil || len(pub.messages) != 1 || pub.messages[0].TaskID != task.TaskID {
		t.Fatal(pub.messages, err)
	}
	if _, err := svc.HandleSaveToMemoryTask(ctx, task.TaskID, "worker"); !errors.Is(err, errPermanentMemoryTask) {
		t.Fatal(err)
	}
	got, err := svc.memoryTaskDAO.GetByID(ctx, db, task.TaskID)
	if err != nil || got.State != entity.MemoryTaskStateFailed || got.LeaseOwner != "" {
		t.Fatal(got, err)
	}
	if n, err := svc.memoryTaskDAO.CountOutstanding(ctx, db, "mem-1"); err != nil || n != 0 {
		t.Fatal(n, err)
	}
}

func TestMemoryRawUpgradeInput(t *testing.T) {
	ctx := t.Context()
	db := rawFactsTestDB(t)
	row := buildRawMessage(42, "mem-1", MemoryMessage{AgentID: "a", UserInput: "question", AgentResponse: "answer"})
	delete(row, "meta")
	store := &recoveryStore{source: row}
	svc := NewMemoryMessageService(NewMemoryService(db, store))
	projection, task := newMemoryTaskPair("pending", "mem-1", 42, memoryNow())
	task.Input = entity.JSONMap{"agent_id": "a", "user_input": "question", "agent_response": "answer"}
	if err := svc.insertMemoryTask(ctx, projection, task); err != nil {
		t.Fatal(err)
	}
	chat := useEmptyMemoryExtraction(t)
	if _, err := svc.HandleSaveToMemoryTask(ctx, task.TaskID, "worker"); err != nil {
		t.Fatal(err)
	}
	if len(chat.requests) != 1 || !strings.Contains(chat.requests[0].UserPrompt, "question") {
		t.Fatal("missing original question")
	}
	m, err := svc.extractionInput(ctx, task)
	if err != nil || m.UserInput != "question" || m.AgentResponse != "answer" {
		t.Fatal(m, err)
	}
	task.State = entity.MemoryTaskStateExtracted
	task.Input = entity.JSONMap{"agent_id": "a", "turns": []any{map[string]any{"user_input": "batch", "agent_response": "reply"}}, "original_conversation_at": "2026-03-01T23:30:00-08:00"}
	m, err = svc.extractionInput(ctx, task)
	if err != nil || len(m.Turns) != 1 || m.Turns[0].UserInput != "batch" || m.lastTurnAt().original == "" {
		t.Fatal(m, err)
	}
	for key, value := range map[string]any{"status": false, "forget_at": "2026-01-01 00:00:00", "meta": `{"turns":[[1,999,0,0,""]]}`} {
		old := row[key]
		row[key] = value
		if _, err := svc.extractionInput(ctx, task); !errors.Is(err, errPermanentMemoryTask) {
			t.Fatalf("unexpected fallback for %s: %v", key, err)
		}
		row[key] = old
	}
	task.Input = entity.JSONMap{"source_id": 42}
	if _, err := svc.extractionInput(ctx, task); !errors.Is(err, errPermanentMemoryTask) {
		t.Fatal(err)
	}
}

func TestMemoryRawBatchFallbackTime(t *testing.T) {
	ctx := t.Context()
	db := rawFactsTestDB(t)
	store := &recoveryStore{}
	svc := NewMemoryMessageService(NewMemoryService(db, store))
	svc.taskPublisher = &recordingTaskPublisher{}
	const original = "2026-03-01T23:30:00-08:00"
	msg := MemoryMessage{AgentID: "a", SessionID: "s", Turns: []MemoryTurn{{UserInput: "tomorrow", AgentResponse: "ok"}}}
	submit := func(key, at string) *QueueSaveResult {
		t.Helper()
		local, offset, err := NormalizeConversationAt(at)
		if err != nil {
			t.Fatal(err)
		}
		msg.CreatedAt, msg.OriginalConversationAt = local, offset
		res, err := svc.queueSaveToMemoryTask(ctx, []string{"mem-1"}, msg, key)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	first := submit("batch", original)
	if len(first.Tasks) != 1 || !slices.Equal(first.Tasks, submit("batch", original).Tasks) || !submit("batch", "2026-03-08T23:30:00-08:00").Conflict {
		t.Fatal(first)
	}
	record, err := svc.memoryTaskDAO.GetByID(ctx, db, first.Tasks[0].TaskID)
	if err != nil {
		t.Fatal(err)
	}
	write, err := decodeMemoryRawWrite(record)
	if err != nil {
		t.Fatal(err)
	}
	docs, err := svc.plannedRawDocuments(record.MemoryID, write)
	if err != nil {
		t.Fatal(err)
	}
	store.source = docs[0].Row
	m, err := svc.memories.readRawMemoryMessage(ctx, "tenant-1", record.MemoryID, record.SourceID)
	if err != nil {
		t.Fatal(err)
	}
	options := withObservationTime(nil, m.lastTurnAt())["options"].(map[string]any)
	if options["observation_time"] != original {
		t.Fatal(options)
	}
	msg.Turns[0].CreatedAt = "2026-03-04 00:00:00"
	if !slices.Equal(submit("timed", original).Tasks, submit("timed", "2026-03-08").Tasks) {
		t.Fatal("timed turn should override batch fallback")
	}
}

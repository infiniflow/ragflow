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
	"os"
	"reflect"
	"runtime"
	"runtime/metrics"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"gorm.io/gorm"

	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/entity/models"
	"ragflow/internal/permission"
	"ragflow/internal/storage"
)

func TestNativeChatWebOutcomes(t *testing.T) {
	var fixture struct {
		Frames   []sseAnswerChunk
		Receipts []map[string]any
	}
	raw, err := os.ReadFile("../../web/src/pages/next-chats/chat-stream/turn-results.fixture.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	for _, frame := range fixture.Frames {
		wire := sseMarshalChunk(map[string]any{"turn_frame": frame.turnFrame, "final": frame.Final, "answer": frame.Answer}, "")
		var result struct{ Data sseAnswerChunk }
		if err := json.Unmarshal([]byte(wire), &result); err != nil || turnDigest(result.Data) != turnDigest(frame) {
			t.Fatalf("frame %d: %v %s", frame.Seq, err, wire)
		}
	}
	s, ctx := turnTestSession(t)
	missing, err := s.ChatTurn(ctx, "chat", "session", "", TurnAction{ClientMessageID: "missing"})
	if err != nil {
		t.Fatal(err)
	}
	writer := completionWriter{native: true, ctx: ctx}
	busy, _ := writer.fail(dao.ErrTurnBusy)
	conflict, _ := writer.fail(dao.ErrTurnConflict)
	for i, got := range []map[string]any{busy, conflict, missing, turnReceipt(&entity.ChatTurn{Phase: "deleted"}), turnReceipt(&entity.ChatTurn{ID: "t1", MessageID: "q1", Phase: turnFailed, ErrorCode: "save_failed"})} {
		for key, value := range fixture.Receipts[i] {
			if !reflect.DeepEqual(got[key], value) {
				t.Fatalf("receipt %d %s: %v", i, key, got)
			}
		}
	}
}

func TestNativeChatWebFrames(t *testing.T) {
	raw, err := os.ReadFile("../../web/src/pages/next-chats/chat-stream/turn.fixture.json")
	if err != nil {
		t.Fatal(err)
	}
	var frames []sseAnswerChunk
	if err := json.Unmarshal(raw, &frames); err != nil {
		t.Fatal(err)
	}
	var transcript turnTranscript
	for i, frame := range frames {
		if frame.Seq != i+1 {
			t.Fatal(frame.Seq)
		}
		wire := sseMarshalChunk(map[string]any{"turn_frame": frame.turnFrame, "answer": frame.Answer, "think_event": frame.ThinkEvent, "final": frame.Final, "start_to_think": frame.StartToThink, "end_to_think": frame.EndToThink}, "chat")
		var envelope struct{ Data sseAnswerChunk }
		if err := json.Unmarshal([]byte(wire), &envelope); err != nil {
			t.Fatal(err)
		}
		got := envelope.Data
		if got.Seq != frame.Seq || got.BlockID != frame.BlockID || got.AttemptID != frame.AttemptID || got.DeltaKind != frame.DeltaKind {
			t.Fatalf("lost identity: %s", wire)
		}
		if got.Final {
			view, tail := transcript.finish(got.TurnID, got.AttemptID, got.Phase, time.Second)
			if tail != "本季度" || got.Capabilities == nil || got.Capabilities.Interrupt || len(view.Blocks) != 2 || view.Blocks[1].BlockID != got.View.Blocks[1].BlockID || view.Blocks[1].Status != "completed" {
				t.Fatal(wire)
			}
			continue
		}
		r := AsyncChatResult{BlockID: got.BlockID, AttemptID: got.AttemptID, DeltaKind: got.DeltaKind, Answer: got.Answer, StartToThink: got.StartToThink, EndToThink: got.EndToThink}
		if got.ThinkEvent != nil {
			raw, _ := json.Marshal(got.ThinkEvent)
			if err := json.Unmarshal(raw, &r.ThinkEvent); err != nil {
				t.Fatal(err)
			}
		}
		transcript.add(r)
	}
}

func turnTestSession(t testing.TB, results ...AsyncChatResult) (*ChatSessionService, context.Context) {
	t.Helper()
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	t.Cleanup(chatTitleTasks.Wait)
	if err := db.AutoMigrate(&entity.Chat{}, &entity.ChatTurn{}, &entity.ChatTurnOperation{}); err != nil {
		t.Fatal(err)
	}
	chat := &entity.Chat{ID: "chat", UserID: "user", TenantID: "user", LLMID: "model", PromptConfig: entity.JSONMap{}, LLMSetting: entity.JSONMap{}, KBIDs: entity.JSONSlice{}, Status: sptr("1")}
	if err := db.Create(chat).Error; err != nil {
		t.Fatal(err)
	}
	session := &entity.ChatSession{ID: "session", DialogID: chat.ID, Source: entity.ChatSessionSourceNormal, UserID: sptr("user"), Message: json.RawMessage(`[{"role":"assistant","content":"Hello"}]`)}
	store := NewChatSessionHistoryStore()
	if err := store.Create(t.Context(), db, session); err != nil {
		t.Fatal(err)
	}
	checker := newFakeSessionStore()
	checker.dialogExists["user|chat"] = true
	checker.sessions[session.ID] = session
	s := &ChatSessionService{chatSessionDAO: store, permissionChecker: checker, pipeline: &fakePipeline{resultChan: makeResultChan(results...)}}
	ctx := serviceTestContext(t, "user", "user")
	return s, WithTurnOptions(ctx, TurnOptions{Version: 1, ClientMessageID: "m1", ConfigVersion: chatConfigVersion(ctx, chat)})
}

func readNativeTurnFrames(t *testing.T, stream <-chan string) sseAnswerChunk {
	t.Helper()
	var final sseAnswerChunk
	seq := 0
	for len(stream) > 0 {
		var event struct {
			Data json.RawMessage `json:"data"`
		}
		if err := json.Unmarshal([]byte(strings.TrimPrefix(<-stream, "data:")), &event); err != nil {
			t.Fatal(err)
		}
		if string(event.Data) == "true" {
			continue
		}
		var chunk sseAnswerChunk
		if err := json.Unmarshal(event.Data, &chunk); err != nil {
			t.Fatal(err)
		}
		seq++
		if chunk.Seq != seq || strings.Contains(chunk.Answer, "<think>") {
			t.Fatalf("bad frame: %s", event.Data)
		}
		if chunk.Final {
			final = chunk
		}
	}
	if !final.TitlePending || final.Phase != turnCompleted || final.Saved == nil || !*final.Saved || !*final.Released || final.Answer != "首字 **ERROR**" {
		t.Fatalf("bad final: %+v", final)
	}
	return final
}

func checkNativeTurnReceipt(t *testing.T, s *ChatSessionService, ctx context.Context, final sseAnswerChunk) {
	t.Helper()
	if final.View == nil || len(final.View.Blocks) != 1 || final.View.Blocks[0].Text != "核对" {
		t.Fatalf("bad view: %+v", final.View)
	}
	view, err := s.TurnView(ctx, "chat", "session", final.TurnID, true)
	if err != nil || view.Blocks[0].BlockID != final.View.Blocks[0].BlockID {
		t.Fatalf("bad history: %v / %v", view, err)
	}
	entry, err := s.ChatTurn(ctx, "chat", "session", "", TurnAction{ClientMessageID: "m1"})
	if err != nil || entry["turn_id"] != final.TurnID || entry["title_pending"] != true {
		t.Fatalf("lookup %v: %v", entry, err)
	}
}

func TestNativeChatTurnReceiptAndHistory(t *testing.T) {
	s, ctx := turnTestSession(t, AsyncChatResult{StartToThink: true, Answer: "核对"}, AsyncChatResult{EndToThink: true, Answer: "首字"}, AsyncChatResult{Final: true, Answer: "首字 **ERROR**"})
	if err := dao.DB.Model(&entity.ChatSession{}).Where("id = ?", "session").Update("name", "test").Error; err != nil {
		t.Fatal(err)
	}
	stream := make(chan string, 16)
	send := func(text string) (map[string]any, error) {
		return s.ChatCompletions(ctx, "chat", "session", nil, text, nil, "", nil, nil, false, true, stream)
	}
	if _, err := send("test"); err != nil {
		t.Fatal(err)
	}
	final := readNativeTurnFrames(t, stream)
	checkNativeTurnReceipt(t, s, ctx, final)
	if receipt, err := send("test"); err != nil || receipt["duplicate"] != true {
		t.Fatalf("replay %v: %v", receipt, err)
	}
	if _, err := send("other"); !errors.Is(err, dao.ErrTurnConflict) {
		t.Fatalf("conflict: %v", err)
	}
	payload, _, err := s.GetSession(ctx, "chat", "session")
	if err != nil || len(payload.Messages) != 3 || payload.Messages[2]["turn_view"] != nil || payload.Messages[2]["content"] != final.Answer {
		t.Fatalf("history: %v %v", payload, err)
	}
	if _, _, err = s.DeleteSessionMessage(ctx, "chat", "session", final.ID); err != nil {
		t.Fatal(err)
	}
	if receipt, err := send("test"); err != nil || receipt["creation"] != "deleted" {
		t.Fatalf("deleted receipt %v: %v", receipt, err)
	}
}

func TestNativeChatPromptPreferenceDoesNotChangeTurnIdentity(t *testing.T) {
	s, ctx := turnTestSession(t, AsyncChatResult{Answer: "hello", Prompt: "system", Final: true})
	send := func(ctx context.Context, templateValue bool) (map[string]any, error) {
		return s.ChatCompletions(ctx, "chat", "session", nil, "question", nil, "", nil,
			map[string]any{"include_prompt": templateValue}, false, false, nil)
	}
	first, err := send(ctx, true)
	if err != nil || first["prompt"] != "system" {
		t.Fatalf("first response: %v, %v", first, err)
	}

	options := ctx.Value(turnOptionsKey{}).(TurnOptions)
	options.IncludePrompt = new(false)
	retry := WithTurnOptions(ctx, options)
	receipt, err := send(retry, true)
	if err != nil || receipt["duplicate"] != true || receipt["turn_id"] != first["turn_id"] {
		t.Fatalf("retry changed the turn: %v, %v", receipt, err)
	}
	if _, err := send(retry, false); !errors.Is(err, dao.ErrTurnConflict) {
		t.Fatalf("changed template value should conflict, got %v", err)
	}
}

func TestNativeChatCanceledAfterClaim(t *testing.T) {
	s, ctx := turnTestSession(t)
	request, cancel := context.WithCancel(ctx)
	defer cancel()
	results := make(chan AsyncChatResult)
	s.pipeline = &fakePipeline{resultChan: results}
	frames := make(chan string, 4)
	done := make(chan error, 1)
	go func() {
		_, err := s.ChatCompletions(request, "chat", "session", nil, "hello", nil, "", nil, nil, false, true, frames)
		done <- err
	}()
	select {
	case <-frames:
	case err := <-done:
		t.Fatalf("missing creation receipt: %v", err)
	}
	cancel()
	close(results)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	var turn entity.ChatTurn
	if err := dao.DB.Where("client_message_id = ?", "m1").Take(&turn).Error; err != nil || turn.ActiveSession != nil || turn.Phase != turnInterrupted {
		t.Fatalf("canceled turn: %+v %v", turn, err)
	}
}

func TestNativeChatConfirmExits(t *testing.T) {
	_, ctx := turnTestSession(t)
	for _, phase := range []string{"recovering", "deleted", turnRunning} {
		turn := newChatTurn(phase, "user", "user", phase)
		turn.ID, turn.Phase, turn.ActiveSession = phase, phase, &turn.SessionID
		if err := dao.DB.Create(turn).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, want := range []int64{2, 0} {
		if n, err := ConfirmChatTurnExits(ctx, []string{"recovering", "deleted", turnRunning}); err != nil || n != want {
			t.Fatalf("confirmed %d, want %d: %v", n, want, err)
		}
	}
}

func TestNativeChatDeletedTurnFencesActionsButCanRelease(t *testing.T) {
	s, ctx := turnTestSession(t)
	turn := newChatTurn("session", "user", "user", "question")
	claim := ConversationHistoryUpdate{Turn: turn, Message: map[string]any{"id": turn.MessageID, "role": "user", "turn_id": turn.ID, "content": "question"}}
	if err := s.chatSessionDAO.UpdateByID(ctx, dao.DB, "session", map[string]any{"history_update": claim}); err != nil {
		t.Fatal(err)
	}
	if err := s.chatSessionDAO.UpdateByID(ctx, dao.DB, "session", map[string]any{"history_update": ConversationHistoryUpdate{DeleteMessageID: turn.MessageID}}); err != nil {
		t.Fatal(err)
	}
	if err := dao.LockChatTurn(dao.DB, turn); !errors.Is(err, dao.ErrTurnExpired) {
		t.Fatalf("deleted turn admitted an action: %v", err)
	}
	frames := make(chan string, 8)
	s.pipeline = &fakePipeline{resultChan: makeResultChan(AsyncChatResult{Final: true, Answer: "deleted reply"})}
	w := &completionWriter{ctx: ctx, turn: turn, native: true, sessionID: turn.SessionID, messageID: turn.MessageID, stream: frames}
	if _, err := s.runCompletion(w, &entity.Chat{ID: "chat", LLMID: "model"}, nil, nil); err != nil || turn.ActiveSession != nil || turn.Phase != "deleted" {
		t.Fatalf("deleted turn was not released: %+v %v", turn, err)
	}
	close(frames)
	var final sseAnswerChunk
	for raw := range frames {
		var envelope struct {
			Data sseAnswerChunk `json:"data"`
		}
		if json.Unmarshal([]byte(strings.TrimPrefix(raw, "data:")), &envelope) == nil && envelope.Data.Final {
			final = envelope.Data
		}
	}
	if final.Creation != "deleted" || final.Answer != "" || final.View != nil {
		t.Fatalf("invalid deletion frame: %+v", final)
	}
}

func TestNativeChatSaveFailure(t *testing.T) {
	s, ctx := turnTestSession(t, AsyncChatResult{Final: true, Answer: "response"})
	if err := dao.DB.Exec(`CREATE TRIGGER refuse_answer BEFORE INSERT ON conversation_message WHEN NEW.role = 'assistant' BEGIN SELECT RAISE(ABORT, 'test'); END`).Error; err != nil {
		t.Fatal(err)
	}
	result, err := s.ChatCompletions(ctx, "chat", "session", nil, "test", nil, "", nil, nil, false, false, nil)
	if err != nil || result["saved"] != false || result["released"] != true || result["error_code"] != "save_failed" {
		t.Fatalf("%v / %v", result, err)
	}
	history, _, err := s.GetSession(ctx, "chat", "session")
	if err != nil || len(history.Messages) != 2 || history.Messages[1]["error_code"] != "save_failed" {
		t.Fatalf("%v / %v", history, err)
	}
}

func setupChatDatasetScope(t *testing.T) (entity.Knowledgebase, func(entity.JSONSlice)) {
	t.Helper()
	kb := entity.Knowledgebase{ID: "original", TenantID: "user", UserID: "user", CreatedBy: "user", Name: "contracts", Status: sptr("1"), ParserConfig: entity.JSONMap{}}
	if err := dao.DB.Create(&kb).Error; err != nil {
		t.Fatal(err)
	}
	setScope := func(ids entity.JSONSlice) {
		t.Helper()
		if err := dao.DB.Model(&entity.Chat{}).Where("id = ?", "chat").Update("kb_ids", ids).Error; err != nil {
			t.Fatal(err)
		}
	}
	setScope(entity.JSONSlice{kb.ID})
	return kb, setScope
}

func TestNativeChatHistoryScopeAndRollback(t *testing.T) {
	s, _ := turnTestSession(t, AsyncChatResult{Reasoning: "private step"}, AsyncChatResult{Final: true, Answer: "visible"})
	ctx := serviceTestContext(t, "user", "user")
	s.permissionChecker = permission.NewDatabaseChecker(dao.DB)
	kb, setScope := setupChatDatasetScope(t)
	t.Setenv("RAGFLOW_CHAT_DISABLED", "other:view,user:queue")
	request := WithTurnOptions(ctx, TurnOptions{Version: 1, ClientMessageID: "m1"})
	frames := make(chan string, 10)
	if _, err := s.ChatCompletions(request, "chat", "session", nil, "test", nil, "", nil, nil, false, true, frames); err != nil {
		t.Fatal(err)
	}
	var first struct{ Data sseAnswerChunk }
	if err := json.Unmarshal([]byte(strings.TrimPrefix(<-frames, "data:")), &first); err != nil || first.Data.QueueEnabled == nil || *first.Data.QueueEnabled {
		t.Fatal("queue still enabled", err)
	}
	id := first.Data.TurnID
	read := func() {
		t.Helper()
		view, err := s.TurnView(ctx, "chat", "session", id, true)
		if err != nil || len(view.Blocks) != 1 || view.Blocks[0].Text != "private step" {
			t.Fatalf("view: %v %v", view, err)
		}
	}
	read()
	t.Setenv("RAGFLOW_CHAT_DISABLED", "user:view")
	history, _, err := s.GetSession(ctx, "chat", "session")
	if err != nil || len(history.Messages) != 3 || history.Messages[2]["content"] != "visible" || history.Messages[2]["has_turn_view"] != nil || history.Messages[2]["turn_dataset_ids"] != nil || history.Messages[1]["turn_model_ref"] != nil {
		t.Fatal(history, err)
	}
	if _, err := s.TurnView(ctx, "chat", "session", id, true); !errors.Is(err, errTurnHidden) {
		t.Fatal("disabled snapshot available", err)
	}
	if receipt, err := s.ChatTurn(ctx, "chat", "session", id, TurnAction{}); err != nil || receipt["saved"] != true || receipt["released"] != true {
		t.Fatal(receipt, err)
	}
	t.Setenv("RAGFLOW_CHAT_DISABLED", "")
	setScope(entity.JSONSlice{})
	read()
	if err := dao.DB.Delete(&kb).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := s.TurnView(ctx, "chat", "session", id, true); !errors.Is(err, errTurnHidden) {
		t.Fatal("old dataset was not reauthorized", err)
	}
}

type staleDialogStore struct{ chatSessionStore }

func TestNativeChatReadsDefaultFromClaimTransaction(t *testing.T) {
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	seedModelProviderServiceScope(t, db)
	ctx, cancel := context.WithTimeout(serviceTestContext(t, "user-1", "user-1"), 5*time.Second)
	defer cancel()
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&entity.UserTenant{}).Where("id = ?", "user-tenant-1").Update("llm_id", "changed").Error; err != nil {
			return err
		}
		ref, err := NewModelFactory().defaultModelReferenceIn(ctx, tx, entity.ModelTypeChat)
		if err == nil && ref != "changed" {
			t.Errorf("unexpected default %q", ref)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func (s staleDialogStore) GetDialogByID(ctx context.Context, db *gorm.DB, id string) (*entity.Chat, error) {
	chat, err := s.chatSessionStore.GetDialogByID(ctx, db, id)
	if err == nil {
		chat.PromptConfig = entity.JSONMap{"system": "stale prompt"}
	}
	return chat, err
}

func TestNativeChatRejectsStaleExecutionSnapshot(t *testing.T) {
	s, ctx := turnTestSession(t, AsyncChatResult{Final: true, Answer: "ok"})
	store := s.chatSessionDAO
	s.chatSessionDAO = staleDialogStore{store}
	send := func() (map[string]any, error) {
		return s.ChatCompletions(ctx, "chat", "session", nil, "hello", []any{}, "", nil, nil, false, false, nil)
	}
	if data, err := send(); !errors.Is(err, errChatConfigChanged) || data["creation"] != "rejected" {
		t.Fatalf("stale snapshot: %v %v", data, err)
	}
	s.chatSessionDAO = store
	if data, err := send(); err != nil || data["saved"] != true {
		t.Fatalf("current snapshot: %v %v", data, err)
	}
}

func TestNativeChatAttachmentAdmission(t *testing.T) {
	s, ctx := turnTestSession(t, AsyncChatResult{Final: true, Answer: "file read"})
	factory := storage.GetStorageFactory()
	previous := factory.GetStorage()
	defer factory.SetStorage(previous)
	objects := storage.NewMemoryStorage()
	factory.SetStorage(objects)
	files := []any{map[string]any{"id": "file", "created_by": "user"}}
	send := func() (map[string]any, error) {
		return s.ChatCompletions(ctx, "chat", "session", nil, "read", files, "", nil, nil, false, false, nil)
	}
	if rejected, err := send(); !errors.Is(err, errChatAttachment) || rejected["creation"] != "rejected" {
		t.Fatal(rejected, err)
	}
	if err := objects.Put(ctx, "user-downloads", "file", []byte("hello")); err != nil {
		t.Fatal(err)
	}
	if created, err := send(); err != nil || created["saved"] != true {
		t.Fatal(created, err)
	}
	if err := objects.Remove(ctx, "user-downloads", "file"); err != nil {
		t.Fatal(err)
	}
	if prior, err := send(); err != nil || prior["duplicate"] != true {
		t.Fatal(prior, err)
	}
}

func TestNativeChatNonStreamingAndDisabledView(t *testing.T) {
	for _, disabled := range []bool{false, true} {
		s, ctx := turnTestSession(t, AsyncChatResult{Answer: "hello", Final: true})
		if disabled {
			t.Setenv("RAGFLOW_CHAT_DISABLED", "user:view")
		}
		data, err := s.ChatCompletions(ctx, "chat", "session", nil, "question", nil, "", nil, nil, false, false, nil)
		if err != nil || data["answer"] != "hello" || data["seq"] != nil {
			t.Fatalf("%v / %v", data, err)
		}
		if disabled {
			if data["turn_view"] != nil {
				t.Fatal("disabled view returned a snapshot")
			}
		} else if data["saved"] != true || data["released"] != true || data["phase"] != turnCompleted {
			t.Fatal(data)
		}
	}
}

func TestNativeChatHistoryAndMixedEntryExclusion(t *testing.T) {
	s, ctx := turnTestSession(t, AsyncChatResult{Final: true, Answer: "second"})
	turn := newChatTurn("session", "user", "user", "first")
	claim := ConversationHistoryUpdate{Turn: turn, Message: map[string]any{"turn_id": turn.ID, "role": "user", "content": "first question", "id": turn.MessageID}}
	if err := s.chatSessionDAO.UpdateByID(ctx, dao.DB, "session", map[string]any{"history_update": claim}); err != nil {
		t.Fatal(err)
	}
	for _, stream := range []bool{false, true} {
		_, err := s.ChatCompletions(permission.WithIdentity(t.Context(), "user", "user"), "chat", "session", nil, "other", nil, "", nil, nil, false, stream, make(chan string, 5))
		if !errors.Is(err, dao.ErrTurnBusy) {
			t.Fatal(err)
		}
	}
	turn.Phase = turnCompleted
	if err := s.saveTurn(ctx, turn, map[string]any{"turn_id": turn.ID, "role": "assistant", "content": "first answer", "id": turn.MessageID}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ChatCompletions(ctx, "chat", "session", nil, "second question", nil, "", nil, nil, false, false, nil); err != nil {
		t.Fatal(err)
	}
	got := s.pipeline.(*fakePipeline).messages
	if len(got) != 3 || got[1]["content"] != "first answer" || got[2]["content"] != "second question" {
		t.Fatal(got)
	}
}

func TestNativeChatBlocks(t *testing.T) {
	var blocks turnBlocks
	var transcript turnTranscript
	for _, event := range []ThinkEvent{{Kind: "tool_call", CallID: "a", Status: "running"}, {Kind: "tool_call", CallID: "b", Status: "running"}, {Kind: "tool_result", CallID: "b", Status: "failed"}, {Kind: "tool_result", CallID: "a", Status: "completed", Summary: strings.Repeat("好", 2000)}} {
		r := AsyncChatResult{ThinkEvent: &event}
		blocks.identify(&r)
		transcript.add(r)
	}
	transcript.add(AsyncChatResult{BlockID: "large", DeltaKind: "reasoning", Reasoning: strings.Repeat("&", maxTurnView)})
	view, _ := transcript.finish("turn", blocks.attempt, turnCompleted, time.Second)
	raw, err := json.Marshal(view)
	if err != nil || len(raw) > maxTurnView || len(view.Blocks) != 3 || view.Blocks[2].Kind != "truncated" || view.Blocks[0].Status != "completed" || view.Blocks[1].Status != "failed" || !utf8.ValidString(view.Blocks[0].Summary) {
		t.Fatalf("unexpected turn: %v size=%d", err, len(raw))
	}
}

type testChatTools struct{}

func (testChatTools) ToolCall(context.Context, string, map[string]any) (string, error) {
	return "ok", nil
}

func TestNativeChatToolBindingAndFailover(t *testing.T) {
	var model models.ChatModel
	if err := bindToolSession(&model, nil); err != nil || model.ToolConfig != nil {
		t.Fatal("unexpected tool session", err)
	}
	args := map[string]any{"toolcall_session": struct{}{}, "tools": []any{"search"}}
	if err := bindToolSession(&model, args); err == nil {
		t.Fatal("invalid session accepted")
	}
	args["toolcall_session"] = testChatTools{}
	if err := bindToolSession(&model, args); err != nil || model.ToolConfig == nil {
		t.Fatal("missing tool binding", err)
	}
	e := &turnExecution{events: make(chan turnFrame, 1), phase: turnRunning, caps: turnCapabilities{Interrupt: true}}
	blocks := turnBlocks{attempt: "old", execution: e}
	first := AsyncChatResult{ThinkEvent: &ThinkEvent{Kind: "tool_call", CallID: "same"}}
	blocks.identify(&first)
	blocks.retry()
	second := AsyncChatResult{ThinkEvent: first.ThinkEvent}
	blocks.identify(&second)
	if first.BlockID == second.BlockID || first.AttemptID == second.AttemptID || second.AttemptID != e.owner.AttemptID || !e.capabilities().Interrupt || len(e.events) != 0 {
		t.Fatal("retry lost attempt boundary")
	}
}

func TestNativeChatConfigAndReservedFields(t *testing.T) {
	chat := &entity.Chat{LLMID: "model", KBIDs: entity.JSONSlice{"a", "b"}, PromptConfig: entity.JSONMap{"tavily_api_key": "first"}}
	version := chatConfigVersion(t.Context(), chat)
	chat.Name = sptr("renamed")
	chat.KBIDs = entity.JSONSlice{"b", "a", "b"}
	chat.PromptConfig["tavily_api_key"] = "second"
	if version != chatConfigVersion(t.Context(), chat) {
		t.Fatal("equivalent config changed")
	}
	chat.LLMID = "other"
	if version == chatConfigVersion(t.Context(), chat) {
		t.Fatal("model change missed")
	}
	msg := map[string]any{"role": "user", "content": "question", "turn_id": "forged", "turn_model_ref": "forged", "TURN_MODEL_REF": "forged", "turn_view": "bad", "replay": "bad", "status": "failed", "error_code": "bad", "content_display": "forged"}
	if got := modelMessage(msg); len(got) != 2 || got["content"] != "question" {
		t.Fatal(got)
	}
	got := messagesForDisplay([]map[string]any{{"content_display": "", "content": "internal"}})
	if got[0]["content"] != "" {
		t.Fatal("empty display exposed internal text")
	}
}

func measureTurnStage(b *testing.B, run func()) {
	b.Helper()
	b.ReportAllocs()
	samples := []metrics.Sample{{Name: "/cpu/classes/user:cpu-seconds"}, {Name: "/gc/cycles/total:gc-cycles"}}
	runtime.GC()
	metrics.Read(samples)
	cpu, cycles := samples[0].Value.Float64(), samples[1].Value.Uint64()
	b.ResetTimer()
	for b.Loop() {
		run()
	}
	metrics.Read(samples)
	b.ReportMetric((samples[0].Value.Float64()-cpu)*1000/float64(b.N), "CPU-ms/op")
	b.ReportMetric(float64(samples[1].Value.Uint64()-cycles)/float64(b.N), "GC/op")
}

func BenchmarkNativeChatTurn(b *testing.B) {
	for _, size := range []int{0, 100} {
		b.Run(strconv.Itoa(size), func(b *testing.B) {
			s, ctx := turnTestSession(b)
			snapshot := strings.Repeat("x", maxTurnView-512)
			persist := func(turn *entity.ChatTurn, view *turnView) {
				turn.Phase = turnCompleted
				if err := s.saveTurn(ctx, turn, map[string]any{"id": turn.MessageID, "role": "assistant", "content": "answer", "turn_id": turn.ID}, view); err != nil {
					b.Fatal(err)
				}
			}
			claim := func(id string) *entity.ChatTurn {
				turn := newChatTurn("session", "user", "user", id)
				update := ConversationHistoryUpdate{Turn: turn, Message: map[string]any{"id": id, "role": "user", "content": "question", "turn_id": turn.ID}}
				if err := s.chatSessionDAO.UpdateByID(ctx, dao.DB, "session", map[string]any{"history_update": update}); err != nil {
					b.Fatal(err)
				}
				return turn
			}
			for i := range size {
				turn := claim(strconv.Itoa(i))
				view := turnView{Version: 1, TurnID: turn.ID, Phase: turnCompleted, Blocks: []turnBlock{{AttemptID: turn.AttemptID, BlockID: "r", Kind: "reasoning", Text: snapshot}}}
				persist(turn, &view)
			}
			load := func() {
				row, err := s.chatSessionDAO.GetBySessionIDAndChatID(ctx, dao.DB, "session", "chat")
				if err != nil || len(row.Message) > maxTurnView || len(parseMessages(row.Message)) != 1+2*size {
					b.Fatal("history loaded a snapshot or lost a message", err)
				}
			}
			b.Run("load", func(b *testing.B) { measureTurnStage(b, load) })
			turn := claim("current")
			var view turnView
			b.Run("deltas", func(b *testing.B) {
				frames := make(chan string, 1)
				measureTurnStage(b, func() {
					writer := completionWriter{ctx: ctx, stream: frames, native: true, turn: turn}
					for range 1000 {
						writer.delta(AsyncChatResult{AttemptID: turn.AttemptID, BlockID: "b", DeltaKind: "reasoning", Reasoning: "streaming text"})
						<-frames
					}
					view, _ = writer.transcript.finish(turn.ID, turn.AttemptID, turnCompleted, time.Second)
					if len(view.Blocks) != 1 || len(view.Blocks[0].Text) != 14000 {
						b.Fatal("lost delta")
					}
				})
			})
			b.Run("commit", func(b *testing.B) {
				db := dao.DB
				defer func() { dao.DB = db }()
				measureTurnStage(b, func() {
					b.StopTimer()
					dao.DB = db.Begin()
					current := *turn
					b.StartTimer()
					persist(&current, &view)
					b.StopTimer()
					if err := dao.DB.Rollback().Error; err != nil {
						b.Fatal(err)
					}
					b.StartTimer()
				})
			})
		})
	}
}

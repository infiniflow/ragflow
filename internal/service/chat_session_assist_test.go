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
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"go.uber.org/zap/zapcore"

	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/permission"
	"ragflow/internal/testutil/kvrockstest"
)

func configureChatAssistantModel(t *testing.T, handler http.HandlerFunc) {
	t.Helper()
	t.Setenv("ALLOW_ANY_HOST", "1")
	provider := httptest.NewServer(handler)
	t.Cleanup(provider.Close)
	db := dao.DB
	if err := db.AutoMigrate(&entity.TenantModelProvider{}, &entity.TenantModelInstance{}, &entity.TenantModel{}); err != nil {
		t.Fatal(err)
	}
	records := []any{
		&entity.TenantModelProvider{ID: "provider", UserID: "user", TenantID: "user", ProviderName: "OpenAI-API-Compatible"},
		&entity.TenantModelInstance{ID: "instance", InstanceName: "test", ProviderID: "provider", APIKey: "test-key", Status: "active", Extra: `{"base_url":"` + provider.URL + `"}`},
	}
	for _, id := range []string{"tenant-default", "model", "override"} {
		records = append(records, &entity.TenantModel{ID: id, ModelName: id, ProviderID: "provider", InstanceID: "instance", ModelType: int(entity.ModelTypeChat), Status: "active", Extra: "{}"})
	}
	for _, record := range records {
		if err := db.Create(record).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Model(&entity.UserTenant{}).Where("tenant_id = ?", "user").Update("llm_id", "tenant-default").Error; err != nil {
		t.Fatal(err)
	}
}

func waitForChatTitle(t *testing.T, id, want string) {
	t.Helper()
	chatTitleTasks.Wait()
	var name string
	if err := dao.DB.Model(&entity.ChatSession{}).Where("id = ?", id).Select("name").Scan(&name).Error; err != nil || name != want {
		t.Fatalf("title %q, want %q, err %v", name, want, err)
	}
}

func saveAssistantTurn(t *testing.T, s *ChatSessionService, ctx context.Context, question, model string) entity.ChatTurn {
	t.Helper()
	if _, err := s.ChatCompletions(ctx, "chat", "session", nil, question, nil, model, nil, nil, false, true, make(chan string, 16)); err != nil {
		t.Fatal(err)
	}
	chatTitleTasks.Wait()
	var turn entity.ChatTurn
	if err := dao.DB.Where("session_id = ?", "session").Take(&turn).Error; err != nil {
		t.Fatal(err)
	}
	return turn
}

func configureOverrideModel(t *testing.T, q string, calls *atomic.Int32) {
	t.Helper()
	configureChatAssistantModel(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		raw, _ := io.ReadAll(r.Body)
		body := string(raw)
		if !strings.Contains(body, `"model":"override"`) || strings.Contains(body, "private") || strings.Contains(body, "Hello") || !strings.Contains(body, q) {
			t.Error("unexpected model history")
		}
		answer := "翻译成葡萄牙语。"
		if strings.Contains(body, "message_to_title") {
			answer = "电站维修报告"
			if strings.Contains(body, "draft") {
				t.Error("sent answer to title model")
			}
		} else {
			var req struct {
				Messages []struct{ Role, Content string }
			}
			if err := json.Unmarshal(raw, &req); err != nil {
				t.Error(err)
				return
			}
			m := req.Messages
			if len(m) != 3 || m[0].Role != "user" || m[0].Content != q || m[1].Role != "assistant" || m[1].Content != "draft" || m[2].Role != "user" ||
				!strings.Contains(m[2].Content, "Reply NO_PREDICTION only if the user has said they are done.") {
				t.Error("expected a prediction request after the original exchange, without requiring an explicit next step")
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"fixture","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"`+answer+`"},"finish_reason":"stop"}]}`)
	})
}

func TestNativeChatAutomaticTitleAndPrediction(t *testing.T) {
	q := strings.Repeat("站", 631)
	s, ctx := turnTestSession(t, AsyncChatResult{Final: true, Answer: "draft"})
	var calls atomic.Int32
	configureOverrideModel(t, q, &calls)
	if err := dao.DB.Model(&entity.ChatSession{}).Where("id = ?", "session").Update("name", strings.Repeat("站", 30)).Error; err != nil {
		t.Fatal(err)
	}
	turn := saveAssistantTurn(t, s, ctx, q, "override")
	waitForChatTitle(t, "session", "电站维修报告")
	if receipt, err := s.ChatCompletions(ctx, "chat", "session", nil, q, nil, "override", nil, nil, false, true, make(chan string, 16)); err != nil || receipt["duplicate"] != true {
		t.Fatalf("replay: %v, %v", receipt, err)
	}
	chatTitleTasks.Wait()
	if calls.Load() != 1 {
		t.Fatal("expected a single automatic title request")
	}
	if err := dao.DB.Model(&entity.ConversationMessage{}).Where("conversation_id = ? AND role = ?", "session", "assistant").Update("prompt", "private").Error; err != nil {
		t.Fatal(err)
	}
	prediction, err := s.ChatPrediction(ctx, "chat", "session", turn.ID)
	if err != nil || prediction != "翻译成葡萄牙语。" {
		t.Fatalf("draft %q, %v", prediction, err)
	}
	if err := dao.DB.Where("id = ?", "override").Delete(&entity.TenantModel{}).Error; err != nil {
		t.Fatal(err)
	}
	if p, err := s.ChatPrediction(ctx, "chat", "session", turn.ID); err != nil || p != "" || calls.Load() != 2 {
		t.Fatalf("unavailable turn model fell back: %q, %v, %d calls", p, err, calls.Load())
	}

}

func TestChatPredictionAccess(t *testing.T) {
	s, ctx := turnTestSession(t, AsyncChatResult{Final: true, Answer: "draft"})
	turn := saveAssistantTurn(t, s, ctx, "test", "")
	configureChatAssistantModel(t, func(http.ResponseWriter, *http.Request) { t.Error("unauthorized prediction reached model") })
	if _, err := s.ChatPrediction(permission.WithIdentity(ctx, "other", "user"), "chat", "session", turn.ID); err == nil {
		t.Fatal("non-owner")
	}
	if _, err := s.ChatPrediction(ctx, "chat", "session", "wrong"); err == nil {
		t.Fatal("wrong turn")
	}
	if err := dao.DB.Model(&entity.ChatTurn{}).Where("id = ?", turn.ID).Update("phase", turnInterrupted).Error; err != nil {
		t.Fatal(err)
	}
	if p, err := s.ChatPrediction(ctx, "chat", "session", turn.ID); err != errTurnHidden || p != "" {
		t.Fatalf("interrupted turn: %q, %v", p, err)
	}
}

func TestChatPredictionDeduplication(t *testing.T) {
	s, ctx := turnTestSession(t, AsyncChatResult{Final: true, Answer: "Answer"})
	turn := saveAssistantTurn(t, s, ctx, "Question", "")
	_, kv := kvrockstest.New(t)
	var calls atomic.Int32
	configureChatAssistantModel(t, func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) == 1 {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"choices":[{"index":0,"message":{"role":"assistant","content":"Explain more"},"finish_reason":"stop"}]}`)
	})
	for i, want := range []string{"", "Explain more", ""} {
		if got, err := predictChatMessage(ctx, &turn, kv); err != nil || got != want {
			t.Fatalf("attempt %d: got %q, %v, want %q", i+1, got, err, want)
		}
	}
	if calls.Load() != 2 {
		t.Fatalf("duplicate prediction reached the provider: %d calls", calls.Load())
	}
}

func TestChatPredictionOutput(t *testing.T) {
	logs := captureServiceLogs(t, zapcore.WarnLevel)

	for _, tc := range []struct{ raw, reason string }{
		{"", "no_visible_text"},
		{"<think>hidden", "no_visible_text"},
		{"NO_PREDICTION", ""},
		{"Q", "duplicate_question"},
		{strings.Repeat("电", 101), "too_long"},
		{"one\ntwo", "multiline"},
		{"```code```", "backtick"},
		{`{"question":"what?"}`, "json_prefix"},
		{"[1]", "json_prefix"},
		{"确认，生成表格。", "approval"},
		{"确认并执行。", "approval"},
		{"第三条先删掉，我确认前两条。", "approval"},
		{"I approve, go ahead.", "approval"},
		{"Approved.", "approval"},
		{"Confirmed, proceed.", "approval"},
		{"Yes, send the email.", "approval"},
		{"OK, proceed.", "approval"},
		{"Sure, do it.", "approval"},
		{"Send it.", "approval"},
		{"已确认，继续。", "approval"},
	} {
		if got := normalizeChatPrediction(tc.raw, "Q"); got != "" {
			t.Errorf("accepted %q", got)
		}
		entries := logs.TakeAll()
		if tc.reason == "" {
			if len(entries) != 0 {
				t.Errorf("unexpected warning for %q: %+v", tc.raw, entries)
			}
			continue
		}
		if len(entries) != 1 || entries[0].Message != "chat prediction rejected" ||
			len(entries[0].Context) != 1 || entries[0].ContextMap()["reason"] != tc.reason {
			t.Errorf("prediction %q: want reason %q, got %+v", tc.raw, tc.reason, entries)
		}
	}
}

func predictionHistoryRows() []entity.ConversationMessage {
	var rows []entity.ConversationMessage
	for _, id := range []string{"last", "previous", "first"} {
		rows = append(rows, entity.ConversationMessage{Position: 1, ConversationMessageFields: entity.ConversationMessageFields{
			Metadata: `{"turn_id":"` + id + `","turn_dataset_ids":[]}`, Role: new("assistant"), MessageID: new(id), ContentType: "text", Content: new("answer " + id), Status: new("completed"),
		}}, entity.ConversationMessage{Position: 0, ConversationMessageFields: entity.ConversationMessageFields{
			Metadata: `{"turn_id":"` + id + `"}`, Role: new("user"), MessageID: new(id), ContentType: "text", Content: new(id),
		}})
	}
	return rows
}

func TestChatPredictionHistory(t *testing.T) {
	ctx := t.Context()
	rows := predictionHistoryRows()
	for _, tc := range []struct {
		index  int
		prompt string
	}{
		{1, "先写摘要等我确认再生成表格"},
		{1, "先給我三點，等我確認後再寫郵件。"},
		{1, "Wait for my approval before sending."},
		{0, "请确认摘要后再生成表格。"},
		{0, "Please confirm before I send the email."},
		{0, "Please approve this transfer."},
	} {
		pending := append([]entity.ConversationMessage(nil), rows...)
		pending[tc.index].Content = new(tc.prompt)
		if len(chatPredictionMessages(ctx, pending)) != 0 {
			t.Errorf("predicted a pending decision: %q", tc.prompt)
		}
	}
	got := chatPredictionMessages(ctx, rows)
	if len(got) != 6 || got[0].Content != "first" || got[5].Content != "answer last" {
		t.Fatalf("wrong history order: %+v", got)
	}
	for _, meta := range []string{"", "{}", `{"turn_id":"previous"}`, `{"turn_id":"previous","turn_dataset_ids":null}`, `{"turn_id":"previous","turn_dataset_ids":[1]}`, `{"turn_dataset_ids":[null]}`, `{"turn_dataset_ids":[" "]}`} {
		copyRows := append([]entity.ConversationMessage(nil), rows...)
		copyRows[2].Metadata = meta
		if got := chatPredictionMessages(ctx, copyRows); len(got) != 0 {
			t.Errorf("included history with unknown scope %q", meta)
		}
	}
	rows[2].Status = nil
	if got := chatPredictionMessages(ctx, rows); len(got) != 2 {
		t.Fatal("included incomplete history")
	}
}

func TestChatPredictionHistoryBudget(t *testing.T) {
	ctx := t.Context()
	rows := predictionHistoryRows()
	for i := range rows {
		rows[i].Content = new(strings.Repeat("电", 3000))
	}
	got := chatPredictionMessages(ctx, rows)
	if len(got) != 2 || got[0].Content != *rows[1].Content || got[1].Content != *rows[0].Content {
		t.Fatal("history budget exceeded")
	}
	rows[1].Content = new(strings.Repeat("电", 631))
	rows[0].Content = new(strings.Repeat("a", 3302) + "已完成全部巡检")
	if got := chatPredictionMessages(ctx, rows); len(got) != 2 || got[1].Content != *rows[0].Content {
		t.Fatal("report was cut")
	}
	rows[0].Content = new("start" + strings.Repeat("电", 8000) + "end")
	got = chatPredictionMessages(ctx, rows)
	answer := got[1].Content.(string)
	if len([]rune(answer))+631 > 6000 || !strings.HasPrefix(answer, "start") || !strings.HasSuffix(answer, "end") {
		t.Fatal("bad excerpt")
	}
	rows[1].MessageID = new("different")
	if len(chatPredictionMessages(ctx, rows)) != 0 {
		t.Fatal("joined unrelated turns")
	}
}

func TestChatTitleRejectsReplacedQuestion(t *testing.T) {
	s, ctx := turnTestSession(t, AsyncChatResult{Final: true, Answer: "Done"})
	turn := saveAssistantTurn(t, s, ctx, "replacement", "")
	configureChatAssistantModel(t, func(http.ResponseWriter, *http.Request) {
		t.Error("sent a replacement question to the title model")
	})
	// Simulate a delayed task with the original turn ID but a reused message ID and position.
	turn.ID = "old-turn"
	session := &entity.ChatSession{ID: "session", DialogID: "chat", Source: entity.ChatSessionSourceNormal, UserID: new("user"), Name: new("New session")}
	if _, err := s.generateChatSessionTitle(ctx, session, &turn); err != nil {
		t.Fatal(err)
	}
}

func TestChatTitleWhileGenerating(t *testing.T) {
	for _, tc := range []struct{ action, initial, expected string }{
		{"rename", "question", "Manual"},
		{"delete", "question", "question"},
		{"upload", "report.pdf", "Generated"},
		{"custom", "Custom", "Custom"},
		{"missing", "question", "question"},
	} {
		t.Run(tc.action, func(t *testing.T) {
			s, ctx := turnTestSession(t, AsyncChatResult{Final: true, Answer: "Done"})
			configureChatAssistantModel(t, func(w http.ResponseWriter, r *http.Request) {
				if tc.action == "delete" {
					if _, _, err := s.DeleteSessionMessage(ctx, "chat", "session", "question-id"); err != nil {
						t.Error(err)
					}
				} else if tc.action == "rename" {
					if err := dao.DB.Model(&entity.ChatSession{}).Where("id = ?", "session").Update("name", "Manual").Error; err != nil {
						t.Error(err)
					}
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"choices":[{"index":0,"message":{"role":"assistant","content":"Generated"},"finish_reason":"stop"}]}`)
			})
			if err := dao.DB.Model(&entity.ChatSession{}).Where("id = ?", "session").Update("name", tc.initial).Error; err != nil {
				t.Fatal(err)
			}
			if tc.action == "missing" {
				if err := dao.DB.Model(&entity.Chat{}).Where("id = ?", "chat").Update("llm_id", "missing").Error; err != nil {
					t.Fatal(err)
				}
			}
			msg := map[string]any{"role": "user", "content": "question", "id": "question-id", "turn_model_ref": "tenant-default"}
			if tc.action == "upload" || tc.action == "custom" {
				msg["files"] = []any{map[string]any{"name": "report.pdf"}}
			}
			ctx = WithTurnOptions(ctx, TurnOptions{})
			if _, err := s.ChatCompletions(ctx, "chat", "session", []map[string]any{msg}, "", nil, "", nil, nil, false, true, make(chan string, 16)); err != nil {
				t.Fatal(err)
			}
			waitForChatTitle(t, "session", tc.expected)
		})
	}
}

func TestChatPredictionVerificationRequest(t *testing.T) {
	for _, q := range []string{"请确认325222号柱的型号。", "請確認合約期限。", "请确认这份合同的有效期。", "已经确认编号，请查型号。", "统计状态为“待确认”的订单数量"} {
		if pendingChatApproval.MatchString(q) {
			t.Errorf("factual question treated as approval: %s", q)
		}
	}
	for _, draft := range []string{"确认一下编号是否有前缀。", "List all confirmed orders.", "Show approved invoices.", "已确认的订单有多少？", "Please confirm the invoice number.", "Send it as a table."} {
		if normalizeChatPrediction(draft, "q") != draft {
			t.Errorf("discarded a verification request: %s", draft)
		}
	}
}

func TestBackgroundTitleDoesNotBlockOnModelSetup(t *testing.T) {
	s, ctx := turnTestSession(t)
	// Occupy the only SQLite connection so even the first model lookup must wait.
	pool, err := dao.DB.DB()
	if err != nil {
		t.Fatal(err)
	}
	conn, err := pool.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.startChatSessionTitle(ctx, &entity.ChatSession{ID: "session", Name: new("New session"), UserID: new("user")},
			&entity.ChatTurn{ID: "turn", SessionID: "session", TenantID: "user", UserID: "user", Saved: true, Phase: turnCompleted, Generation: 1})
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("title setup blocked the response")
	}
}

func TestPredictionRejectsReplacedTurn(t *testing.T) {
	s, ctx := turnTestSession(t, AsyncChatResult{Final: true, Answer: "First"})
	send := func(clientID string) error {
		req := WithTurnOptions(ctx, TurnOptions{Version: 1, ClientMessageID: clientID})
		_, err := s.ChatCompletions(req, "chat", "session", []map[string]any{{"id": "same", "role": "user", "content": clientID}}, "", nil, "", nil, nil, false, true, make(chan string, 16))
		return err
	}
	if err := send("first"); err != nil {
		t.Fatal(err)
	}
	var turn entity.ChatTurn
	if err := dao.DB.Where("session_id = ?", "session").Take(&turn).Error; err != nil {
		t.Fatal(err)
	}
	configureChatAssistantModel(t, func(w http.ResponseWriter, _ *http.Request) {
		if _, _, err := s.DeleteSessionMessage(ctx, "chat", "session", turn.MessageID); err != nil {
			t.Error(err)
			return
		}
		s.pipeline = &fakePipeline{resultChan: makeResultChan(AsyncChatResult{Final: true, Answer: "Second"})}
		if err := send("second"); err != nil {
			t.Error(err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"choices":[{"index":0,"message":{"role":"assistant","content":"Explain the first answer"},"finish_reason":"stop"}]}`)
	})
	got, err := s.ChatPrediction(ctx, "chat", "session", turn.ID)
	if err != nil || got != "" {
		t.Fatalf("stale prediction %q, err %v", got, err)
	}
	var replacement entity.ChatTurn
	if err := dao.DB.Where("session_id = ? AND id <> ?", "session", turn.ID).Take(&replacement).Error; err != nil || replacement.MessageID != turn.MessageID || replacement.Position != turn.Position {
		t.Fatalf("expected the same message ID and position, err %v", err)
	}
}

func TestPredictionRechecksSavedDatasetScope(t *testing.T) {
	for _, version := range []int{0, 1} {
		t.Run([]string{"plain", "native"}[version], func(t *testing.T) {
			s, ctx := turnTestSession(t, AsyncChatResult{Final: true, Answer: "Private answer"})
			kb, setScope := setupChatDatasetScope(t)
			ctx = WithTurnOptions(ctx, TurnOptions{Version: version, ClientMessageID: "m1"})
			turn := saveAssistantTurn(t, s, ctx, "test", "")
			rows, err := dao.RecentChatText(ctx, dao.DB, &turn, 2)
			if err != nil || len(chatPredictionMessages(ctx, rows)) != 2 {
				t.Fatalf("missing authorized pair: %v", err)
			}
			setScope(entity.JSONSlice{})
			configureChatAssistantModel(t, func(w http.ResponseWriter, _ *http.Request) {
				if err := dao.DB.Delete(&kb).Error; err != nil {
					t.Error(err)
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"choices":[{"index":0,"message":{"role":"assistant","content":"Explain the private answer"},"finish_reason":"stop"}]}`)
			})
			if got, err := s.ChatPrediction(ctx, "chat", "session", turn.ID); err != nil || got != "" {
				t.Fatalf("dataset revoked during prediction: got %q, %v", got, err)
			}
			if len(chatPredictionMessages(ctx, rows)) != 0 {
				t.Fatal("revoked dataset still enters prediction history")
			}
			// A new answer can repeat an older reply even after the chat drops its dataset.
			newer := append([]entity.ConversationMessage(nil), rows...)
			newer[0].Metadata = `{"turn_id":"newer","turn_dataset_ids":[]}`
			if len(chatPredictionMessages(ctx, append(newer, rows...))) != 0 {
				t.Fatal("predicted from a later reply after losing access to its history")
			}
		})
	}
}

func TestChatSessionTaskTenant(t *testing.T) {
	for _, active := range []string{"", "owner", "other"} {
		ctx := permission.WithIdentity(t.Context(), "user", active)
		turn := &entity.ChatTurn{TenantID: "owner"}
		got, err := runChatSessionTask(ctx, turn, chatTitleSlots, func(ctx context.Context) (string, error) {
			return permission.TenantIDFromContext(ctx), nil
		})
		want := turn.TenantID
		if active == "other" {
			want = ""
		}
		if err != nil || got != want {
			t.Fatalf("active tenant %q: got %q, %v, want %q", active, got, err, want)
		}
	}
}

func TestChatTitlePreviewWhitespace(t *testing.T) {
	name := strings.Repeat("🚆", 29)
	session := &entity.ChatSession{Name: &name}
	for _, space := range []string{"\u0085", "\uFEFF"} {
		if _, ok := chatTitlePrefix(t.Context(), session, space+name+space+"more", ""); !ok {
			t.Errorf("preview ending in %q treated as a manual rename", space)
		}
	}
}

func TestChatTitleCapacity(t *testing.T) {
	for range cap(chatPredictionSlots) {
		chatPredictionSlots <- struct{}{}
		defer func() { <-chatPredictionSlots }()
	}
	turn := &entity.ChatTurn{TenantID: "owner"}
	run := func(context.Context) (string, error) { return "ok", nil }
	if got, err := runChatSessionTask(t.Context(), turn, chatPredictionSlots, run); err != nil || got != "" {
		t.Fatal("expected saturated prediction slots", got, err)
	}
	if got, err := runChatSessionTask(t.Context(), turn, chatTitleSlots, run); err != nil || got != "ok" {
		t.Fatal("predictions blocked title", got, err)
	}
}

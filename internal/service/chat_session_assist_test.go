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
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/permission"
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
	for _, record := range []any{
		&entity.TenantModelProvider{ID: "provider", UserID: "user", TenantID: "user", ProviderName: "OpenAI-API-Compatible"},
		&entity.TenantModelInstance{ID: "instance", InstanceName: "test", ProviderID: "provider", APIKey: "test-key", Status: "active", Extra: `{"base_url":"` + provider.URL + `"}`},
		&entity.TenantModel{ID: "title-model", ModelName: "title-model", ProviderID: "provider", InstanceID: "instance", ModelType: int(entity.ModelTypeChat), Status: "active", Extra: "{}"},
	} {
		if err := db.Create(record).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Model(&entity.UserTenant{}).Where("tenant_id = ?", "user").Update("llm_id", "title-model").Error; err != nil {
		t.Fatal(err)
	}
}

func TestChatSessionAssistance(t *testing.T) {
	q := strings.Repeat("站", 631)
	s, ctx := turnTestSession(t, AsyncChatResult{Final: true, Answer: "draft"})
	var calls atomic.Int32
	configureChatAssistantModel(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		raw, _ := io.ReadAll(r.Body)
		body := string(raw)
		if strings.Contains(body, "private") || strings.Contains(body, "Hello") || !strings.Contains(body, q) {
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
	if err := dao.DB.Model(&entity.ChatSession{}).Where("id = ?", "session").Update("name", strings.Repeat("站", 30)).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := s.ChatCompletions(ctx, "chat", "session", nil, q, nil, "", nil, nil, false, true, make(chan string, 16)); err != nil {
		t.Fatal(err)
	}
	var turn entity.ChatTurn
	if err := dao.DB.Where("session_id = ?", "session").Take(&turn).Error; err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 0 {
		t.Fatal("ordinary chat initiated an extra model request")
	}
	if _, err := s.ChatTurnText(permission.WithIdentity(ctx, "other", "user"), "chat", "session", turn.ID, "prediction"); err == nil {
		t.Fatal("non-owner")
	}
	if _, err := s.ChatTurnText(ctx, "chat", "session", "wrong", "title"); err == nil {
		t.Fatal("wrong turn")
	}
	if err := dao.DB.Model(&entity.ConversationMessage{}).Where("conversation_id = ? AND role = ?", "session", "assistant").Update("prompt", "private").Error; err != nil {
		t.Fatal(err)
	}
	title, err := s.ChatTurnText(ctx, "chat", "session", turn.ID, "title")
	if err != nil || title != "电站维修报告" {
		t.Fatalf("title %q, %v", title, err)
	}
	if again, err := s.ChatTurnText(ctx, "chat", "session", turn.ID, "title"); err != nil || again != "" {
		t.Fatal("replaced existing title", err)
	}
	prediction, err := s.ChatTurnText(ctx, "chat", "session", turn.ID, "prediction")
	if err != nil || prediction != "翻译成葡萄牙语。" {
		t.Fatalf("draft %q, %v", prediction, err)
	}
	if err := dao.DB.Model(&entity.ChatTurn{}).Where("id = ?", turn.ID).Update("phase", turnInterrupted).Error; err != nil {
		t.Fatal(err)
	}
	if p, _ := s.ChatTurnText(ctx, "chat", "session", turn.ID, "prediction"); p != "" || calls.Load() != 2 {
		t.Fatal("interrupted turn triggered model", calls.Load())
	}
}

func TestChatPredictionOutput(t *testing.T) {
	for _, raw := range []string{"", "NO_PREDICTION", "确认，生成表格。", "确认并执行。", "第三条先删掉，我确认前两条。", "I approve, go ahead.", "Approved.", "Confirmed, proceed.", "已确认，继续。", "<think>hidden", "one\ntwo", "```code```", `{"question":"what?"}`, "Q", strings.Repeat("电", 101)} {
		if got := normalizeChatPrediction(raw, "Q"); got != "" {
			t.Errorf("accepted %q", got)
		}
	}
}

func TestChatPredictionHistory(t *testing.T) {
	ctx := t.Context()
	var rows []entity.ConversationMessage
	for _, id := range []string{"last", "previous", "first"} {
		rows = append(rows, entity.ConversationMessage{Position: 1, ConversationMessageFields: entity.ConversationMessageFields{
			Role: new("assistant"), MessageID: new(id), ContentType: "text", Content: new("answer " + id), Status: new("completed"),
		}}, entity.ConversationMessage{Position: 0, ConversationMessageFields: entity.ConversationMessageFields{
			Role: new("user"), MessageID: new(id), ContentType: "text", Content: new(id),
		}})
	}
	for _, tc := range []struct {
		index  int
		prompt string
	}{
		{1, "先写摘要等我确认再生成表格"},
		{1, "先給我三點，等我確認後再寫郵件。"},
		{1, "Wait for my approval before sending."},
		{0, "请确认摘要后再生成表格。"},
	} {
		pending := append([]entity.ConversationMessage(nil), rows...)
		pending[tc.index].Content = new(tc.prompt)
		if len(chatPredictionMessages(ctx, pending)) != 0 {
			t.Fatalf("predicted a pending decision: %q", tc.prompt)
		}
	}
	got := chatPredictionMessages(ctx, rows)
	if len(got) != 6 || got[0].Content != "first" || got[5].Content != "answer last" {
		t.Fatalf("wrong history order: %+v", got)
	}
	rows[2].Status = nil
	if got := chatPredictionMessages(ctx, rows); len(got) != 2 {
		t.Fatal("included incomplete history")
	}
	rows[2].Status = new("completed")
	for i := range rows {
		rows[i].Content = new(strings.Repeat("电", 3000))
	}
	got = chatPredictionMessages(ctx, rows)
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

func TestChatTitleWhileGenerating(t *testing.T) {
	for _, tc := range []struct{ action, initial, expected string }{
		{"rename", "question", "Manual"},
		{"delete", "question", "question"},
		{"upload", "report.pdf", "Generated"},
		{"custom", "Custom", "Custom"},
	} {
		t.Run(tc.action, func(t *testing.T) {
			var turn entity.ChatTurn
			s, ctx := turnTestSession(t, AsyncChatResult{Final: true, Answer: "Done"})
			configureChatAssistantModel(t, func(w http.ResponseWriter, r *http.Request) {
				if tc.action == "delete" {
					if _, _, err := s.DeleteSessionMessage(ctx, "chat", "session", turn.MessageID); err != nil {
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
			if _, err := s.ChatCompletions(ctx, "chat", "session", nil, "question", nil, "", nil, nil, false, true, make(chan string, 16)); err != nil {
				t.Fatal(err)
			}

			if err := dao.DB.Where("session_id = ?", "session").Take(&turn).Error; err != nil {
				t.Fatal(err)
			}
			if tc.action == "upload" || tc.action == "custom" {
				if err := dao.DB.Model(&entity.ConversationMessage{}).Where("conversation_id = ? AND role = ?", "session", "user").Update("metadata", `{"files":[{"name":"report.pdf"}]}`).Error; err != nil {
					t.Fatal(err)
				}
			}
			title, err := s.ChatTurnText(ctx, "chat", "session", turn.ID, "title")
			wantTitle := ""
			if tc.action == "upload" {
				wantTitle = "Generated"
			}
			if title != wantTitle || err != nil {
				t.Fatalf("title %q, %v", title, err)
			}
			var name string
			if err := dao.DB.Model(&entity.ChatSession{}).Select("name").Where("id = ?", "session").Scan(&name).Error; err != nil || name != tc.expected {
				t.Fatalf("got %q, want %q, err %v", name, tc.expected, err)
			}
		})
	}
}

func TestChatPredictionVerificationRequest(t *testing.T) {
	for _, q := range []string{"请确认325222号柱的型号。", "請確認合約期限。", "请确认这份合同的有效期。", "已经确认编号，请查型号。", "统计状态为“待确认”的订单数量"} {
		if pendingChatApproval.MatchString(q) {
			t.Errorf("factual question treated as approval: %s", q)
		}
	}
	for _, draft := range []string{"确认一下编号是否有前缀。", "List all confirmed orders.", "Show approved invoices.", "已确认的订单有多少？"} {
		if normalizeChatPrediction(draft, "q") != draft {
			t.Errorf("discarded a verification request: %s", draft)
		}
	}
}

func TestBackgroundTitleDoesNotBlockOnModelSetup(t *testing.T) {
	_, ctx := turnTestSession(t)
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
		startChatSessionTitle(ctx, &entity.ChatSession{ID: "session", Name: new("New session"), UserID: new("user")},
			&entity.ChatTurn{ID: "turn", SessionID: "session", TenantID: "user", UserID: "user", Saved: true, Phase: turnCompleted, Generation: 1})
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("title setup blocked the response")
	}
}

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

//go:build !desktop

package channels

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"ragflow/internal/channels/core"
)

func TestNewLineChannelFromConfigRequiresCredentials(t *testing.T) {
	if _, err := newLineChannelFromConfig("account-1", map[string]any{"channel_secret": "secret"}); err == nil {
		t.Fatal("newLineChannelFromConfig succeeded without channel_access_token")
	}
}

func TestNewLineChannelFromConfigNormalizesConfig(t *testing.T) {
	ch, err := newLineChannelFromConfig("account-1", map[string]any{
		"channel_secret":       "secret-1",
		"channel_access_token": "token-1",
		"webhook_host":         "127.0.0.1",
		"webhook_port":         "3011",
		"timeout_secs":         "7",
	})
	if err != nil {
		t.Fatalf("newLineChannelFromConfig returned error: %v", err)
	}
	if ch.account.ChannelSecret != "secret-1" {
		t.Fatalf("channel secret = %q, want secret-1", ch.account.ChannelSecret)
	}
	if ch.account.ChannelAccessToken != "token-1" {
		t.Fatalf("channel access token = %q, want token-1", ch.account.ChannelAccessToken)
	}
	if ch.account.WebhookHost != "127.0.0.1" {
		t.Fatalf("webhook host = %q, want 127.0.0.1", ch.account.WebhookHost)
	}
	if ch.account.WebhookPort != 3011 {
		t.Fatalf("webhook port = %d, want 3011", ch.account.WebhookPort)
	}
	if ch.account.Timeout != 7*time.Second {
		t.Fatalf("timeout = %s, want 7s", ch.account.Timeout)
	}
}

func TestLineWebhookRejectsBadSignature(t *testing.T) {
	ch := newLineChannel(lineAccount{AccountID: "account-1", ChannelSecret: "secret", ChannelAccessToken: "token"})
	server := &lineWebhookServer{channels: map[string]*lineChannel{"account-1": ch}}
	req := httptest.NewRequest(http.MethodPost, "/line/account-1/webhook", strings.NewReader(`{"events":[]}`))
	req.Header.Set("X-Line-Signature", "bad")
	rec := httptest.NewRecorder()

	server.handleRequest(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusForbidden)
	}
}

func TestLineWebhookDispatchesTextMessage(t *testing.T) {
	body := `{"events":[{"type":"message","replyToken":"reply-1","source":{"type":"user","userId":"user-1"},"message":{"id":"message-1","type":"text","text":"hello"}}]}`
	ch := newLineChannel(lineAccount{AccountID: "account-1", ChannelSecret: "secret", ChannelAccessToken: "token"})
	server := &lineWebhookServer{channels: map[string]*lineChannel{"account-1": ch}}

	var got core.IncomingMessage
	handled := make(chan struct{}, 1)
	ch.SetMessageHandler(func(ctx context.Context, msg core.IncomingMessage) error {
		got = msg
		handled <- struct{}{}
		return nil
	})

	req := httptest.NewRequest(http.MethodPost, "/line/account-1/webhook", strings.NewReader(body))
	req.Header.Set("X-Line-Signature", lineSignature("secret", body))
	rec := httptest.NewRecorder()

	server.handleRequest(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	select {
	case <-handled:
	case <-time.After(time.Second):
		t.Fatal("message handler was not invoked")
	}
	if got.Channel != "line" || got.AccountID != "account-1" || got.ChatID != "user-1" || got.ChatType != "p2p" || got.MessageID != "message-1" || got.Text != "hello" {
		t.Fatalf("incoming message = %#v", got)
	}
	if token := ch.takeReplyToken("message-1"); token != "reply-1" {
		t.Fatalf("reply token = %q, want reply-1", token)
	}
	if token := ch.takeReplyToken("message-1"); token != "" {
		t.Fatalf("reply token was not single-use: %q", token)
	}
}

// TestLineTurnOutlivesAPITimeout checks that a chat turn is not bounded by the
// LINE API client timeout: answering can take far longer than one HTTP call.
func TestLineTurnOutlivesAPITimeout(t *testing.T) {
	ch := newLineChannel(lineAccount{AccountID: "account-1", ChannelSecret: "secret", ChannelAccessToken: "token"})
	type budget struct {
		left time.Duration
		ok   bool
	}
	got := make(chan budget, 1)
	ch.SetMessageHandler(func(ctx context.Context, msg core.IncomingMessage) error {
		deadline, ok := ctx.Deadline()
		got <- budget{left: time.Until(deadline), ok: ok}
		return nil
	})

	ch.enqueueIncoming(core.IncomingMessage{Channel: "line", AccountID: "account-1", ChatID: "user-1", MessageID: "message-1", Text: "hello"})

	select {
	case b := <-got:
		if !b.ok {
			t.Fatal("turn context has no deadline, want lineTurnBudget")
		}
		if b.left <= ch.account.Timeout || b.left > lineTurnBudget || b.left < lineTurnBudget-10*time.Second {
			t.Fatalf("turn budget = %v, want about %v (more than the %v API timeout)", b.left.Round(time.Second), lineTurnBudget, ch.account.Timeout)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("message handler was not invoked")
	}
}

// lineRoundTrip answers LINE API calls in tests and records their paths.
type lineRoundTrip struct {
	status map[string]int
	errs   map[string]error
	paths  []string
}

func (rt *lineRoundTrip) RoundTrip(req *http.Request) (*http.Response, error) {
	rt.paths = append(rt.paths, req.URL.Path)
	if err := rt.errs[req.URL.Path]; err != nil {
		return nil, err
	}
	return &http.Response{StatusCode: rt.status[req.URL.Path], Body: io.NopCloser(strings.NewReader("{}")), Header: http.Header{}, Request: req}, nil
}

// TestLineSendFallsBackToPushWhenReplyTokenRejected: LINE answers 400 and
// delivers nothing when a reply token is no longer valid, which a turn longer
// than about a minute can hit. The answer must then be pushed to the chat; a
// server error or a transport failure (timeout, reset) on /reply may have been
// delivered, so it must not be pushed.
func TestLineSendFallsBackToPushWhenReplyTokenRejected(t *testing.T) {
	for _, c := range []struct {
		replyStatus int
		replyErr    error
		wantPaths   []string
		wantErr     bool
	}{
		{replyStatus: http.StatusBadRequest, wantPaths: []string{"/v2/bot/message/reply", "/v2/bot/message/push"}},
		{replyStatus: http.StatusInternalServerError, wantPaths: []string{"/v2/bot/message/reply"}, wantErr: true},
		{replyErr: context.DeadlineExceeded, wantPaths: []string{"/v2/bot/message/reply"}, wantErr: true},
		{replyErr: io.ErrUnexpectedEOF, wantPaths: []string{"/v2/bot/message/reply"}, wantErr: true},
	} {
		ch := newLineChannel(lineAccount{AccountID: "account-1", ChannelSecret: "secret", ChannelAccessToken: "token"})
		rt := &lineRoundTrip{status: map[string]int{"/v2/bot/message/reply": c.replyStatus, "/v2/bot/message/push": http.StatusOK},
			errs: map[string]error{"/v2/bot/message/reply": c.replyErr}}
		ch.client = &http.Client{Transport: rt}
		ch.storeReplyToken("message-1", "reply-1")

		err := ch.Send(context.Background(), core.OutgoingMessage{ChatID: "user-1", ReplyToMessageID: "message-1", Text: "answer"})
		if (err != nil) != c.wantErr {
			t.Fatalf("reply %d (%v): err = %v, want error %v", c.replyStatus, c.replyErr, err, c.wantErr)
		}
		if strings.Join(rt.paths, ",") != strings.Join(c.wantPaths, ",") {
			t.Fatalf("reply %d (%v): called %v, want %v", c.replyStatus, c.replyErr, rt.paths, c.wantPaths)
		}
	}
}

func TestLineEnqueueDoesNotMarkDroppedMessageSeen(t *testing.T) {
	ch := newLineChannel(lineAccount{AccountID: "account-1", ChannelSecret: "secret", ChannelAccessToken: "token"})
	worker := &lineWorker{queue: make(chan core.IncomingMessage, 1)}
	worker.queue <- core.IncomingMessage{MessageID: "queued"}
	ch.workers["chat-1"] = worker

	ok := ch.enqueueIncoming(core.IncomingMessage{
		ChatID:    "chat-1",
		MessageID: "dropped",
	})

	if ok {
		t.Fatal("enqueueIncoming succeeded for a full queue")
	}
	if _, seen := ch.seen["dropped"]; seen {
		t.Fatal("dropped message was marked seen")
	}
}

func lineSignature(secret, body string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(body))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

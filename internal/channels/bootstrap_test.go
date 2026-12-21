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
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"ragflow/internal/channels/core"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/testutil"
)

func TestStartIsolatesMalformedChannelAndKeepsReconciling(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: testutil.NewDBLogger()})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&entity.ChatChannel{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&entity.ChatChannel{
		ID: "invalid", TenantID: "tenant", Name: "invalid", Channel: "telegram",
		Config: entity.JSONMap{}, Status: 1,
	}).Error; err != nil {
		t.Fatal(err)
	}
	originalDB := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = originalDB })
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	runtime, err := Start(ctx, "http://127.0.0.1:9380")
	if err != nil {
		t.Fatalf("Start() error = %v, want isolated channel failure", err)
	}
	defer runtime.Stop()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for {
		runtime.mu.Lock()
		failure, ok := runtime.failed["invalid"]
		if ok {
			cancel()
			runtime.mu.Unlock()
			if failure.attempts != 1 {
				t.Fatalf("failed channel attempts = %d, want 1", failure.attempts)
			}
			break
		}
		runtime.mu.Unlock()
		select {
		case <-ticker.C:
		case <-deadline.C:
			t.Fatal("background reconciliation did not record channel failure")
		}
	}
}

func TestStartReturnsDatabaseFailure(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: testutil.NewDBLogger()})
	if err != nil {
		t.Fatal(err)
	}
	originalDB := dao.DB
	dao.DB = db
	defer func() { dao.DB = originalDB }()
	if _, err := Start(t.Context(), "http://127.0.0.1:9380"); err == nil {
		t.Fatal("Start() succeeded without the channel table")
	}
}

func TestChannelRetryDelay(t *testing.T) {
	tests := []struct {
		name     string
		attempts int
		want     time.Duration
	}{
		{name: "zero attempt uses first delay", attempts: 0, want: 5 * time.Second},
		{name: "first attempt", attempts: 1, want: 5 * time.Second},
		{name: "second attempt doubles", attempts: 2, want: 10 * time.Second},
		{name: "third attempt", attempts: 3, want: 20 * time.Second},
		{name: "fourth attempt", attempts: 4, want: time.Minute},
		{name: "fifth attempt", attempts: 5, want: 3 * time.Minute},
		{name: "sixth attempt", attempts: 6, want: 10 * time.Minute},
		{name: "seventh attempt", attempts: 7, want: 30 * time.Minute},
		{name: "eighth attempt", attempts: 8, want: time.Hour},
		{name: "ninth attempt", attempts: 9, want: 6 * time.Hour},
		{name: "reaches cap", attempts: 10, want: 24 * time.Hour},
		{name: "bounded", attempts: 20, want: 24 * time.Hour},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := channelRetryDelay(tt.attempts); got != tt.want {
				t.Fatalf("channelRetryDelay(%d) = %s, want %s", tt.attempts, got, tt.want)
			}
		})
	}
}

func TestRecordStartFailure(t *testing.T) {
	rt := NewRuntime()
	now := time.Unix(100, 0)

	rt.recordStartFailure("account-1", "fp-1", now)
	first := rt.failed["account-1"]
	if first.attempts != 1 {
		t.Fatalf("attempts after first failure = %d, want 1", first.attempts)
	}
	if !first.nextRetryAt.Equal(now.Add(initialChannelRetryDelay)) {
		t.Fatalf("nextRetryAt after first failure = %s, want %s", first.nextRetryAt, now.Add(initialChannelRetryDelay))
	}

	rt.recordStartFailure("account-1", "fp-1", now)
	second := rt.failed["account-1"]
	if second.attempts != 2 {
		t.Fatalf("attempts after second failure = %d, want 2", second.attempts)
	}
	if !second.nextRetryAt.Equal(now.Add(2 * initialChannelRetryDelay)) {
		t.Fatalf("nextRetryAt after second failure = %s, want %s", second.nextRetryAt, now.Add(2*initialChannelRetryDelay))
	}

	rt.recordStartFailure("account-1", "fp-2", now)
	changed := rt.failed["account-1"]
	if changed.attempts != 1 {
		t.Fatalf("attempts after fingerprint change = %d, want 1", changed.attempts)
	}
}

func TestClearStartFailure(t *testing.T) {
	rt := NewRuntime()
	rt.recordStartFailure("account-1", "fp-1", time.Unix(100, 0))

	rt.clearStartFailure("account-1")

	if _, ok := rt.failed["account-1"]; ok {
		t.Fatal("clearStartFailure left failed entry behind")
	}
}

func TestGatewayWorkdirDefaultContainsNodeEntrypoint(t *testing.T) {
	t.Setenv("WHATSAPP_GATEWAY_WORKDIR", "")

	entry := filepath.Join(gatewayWorkdir(), "index.js")
	if _, err := os.Stat(entry); err != nil {
		t.Fatalf("default gateway entry %s is not available: %v", entry, err)
	}
}

func TestGatewayEnabledDefaultsToUserManaged(t *testing.T) {
	t.Setenv("WHATSAPP_GATEWAY_ENABLED", "")

	if gatewayEnabled() {
		t.Fatal("gatewayEnabled() = true, want false by default")
	}
}

func TestGatewayEnabledCanBeExplicitlyEnabled(t *testing.T) {
	t.Setenv("WHATSAPP_GATEWAY_ENABLED", "true")

	if !gatewayEnabled() {
		t.Fatal("gatewayEnabled() = false, want true")
	}
}

func TestGatewayEnabledRejectsInvalidValue(t *testing.T) {
	t.Setenv("WHATSAPP_GATEWAY_ENABLED", "maybe")

	if gatewayEnabled() {
		t.Fatal("gatewayEnabled() = true for invalid value, want false")
	}
}

func TestGatewayHealthURLUsesLoopbackForWildcardBind(t *testing.T) {
	t.Setenv("WHATSAPP_GATEWAY_HOST", "0.0.0.0")
	t.Setenv("WHATSAPP_GATEWAY_PORT", "3005")

	if got, want := gatewayHealthURL(), "http://127.0.0.1:3005/health"; got != want {
		t.Fatalf("gatewayHealthURL() = %q, want %q", got, want)
	}
}

func TestGatewayHealthURLRejectsRemoteHost(t *testing.T) {
	t.Setenv("WHATSAPP_GATEWAY_HOST", "gateway.example")
	t.Setenv("WHATSAPP_GATEWAY_PORT", "3005")

	if got := gatewayHealthURL(); got != "" {
		t.Fatalf("gatewayHealthURL() = %q, want empty URL for a non-loopback host", got)
	}
}

func TestThinkingNotifierOnlySendsForWeCom(t *testing.T) {
	msg := core.IncomingMessage{ChatID: "user-1", MessageID: "message-1"}
	wecom := &recordingChannel{channelID: "wecom"}
	notify := thinkingNotifier(t.Context(), wecom, msg)
	if notify == nil {
		t.Fatal("WeCom must have a thinking notifier")
	}
	if err := notify(); err != nil {
		t.Fatalf("thinking notifier error = %v", err)
	}
	if len(wecom.sent) != 1 || wecom.sent[0].ChatID != msg.ChatID ||
		wecom.sent[0].Text != thinkingPlaceholder || wecom.sent[0].ReplyToMessageID != msg.MessageID {
		t.Fatalf("thinking message = %+v", wecom.sent)
	}

	if notify := thinkingNotifier(t.Context(), &recordingChannel{channelID: "telegram"}, msg); notify != nil {
		t.Fatal("non-WeCom channels must not send the thinking placeholder")
	}
}

func TestSendChannelAnswerRetriesWeComFinalDelivery(t *testing.T) {
	ch := &recordingChannel{
		channelID:  "wecom",
		sendErrors: []error{retryableChannelSendTestError{}, retryableChannelSendTestError{}},
	}
	msg := core.OutgoingMessage{ChatID: "user-1", Text: "answer", ReplyToMessageID: "message-1"}
	if err := sendChannelAnswer(t.Context(), ch, msg); err != nil {
		t.Fatalf("sendChannelAnswer() error = %v", err)
	}
	if ch.sendCalls != weComFinalSendAttempts {
		t.Fatalf("send calls = %d, want %d", ch.sendCalls, weComFinalSendAttempts)
	}
	if len(ch.sent) != 1 || ch.sent[0] != msg {
		t.Fatalf("sent messages = %+v", ch.sent)
	}
}

func TestSendChannelAnswerMarksExhaustedRetriesNonRetryable(t *testing.T) {
	ch := &recordingChannel{
		channelID: "wecom",
		sendErrors: []error{
			retryableChannelSendTestError{},
			retryableChannelSendTestError{},
			retryableChannelSendTestError{},
		},
	}
	err := sendChannelAnswer(t.Context(), ch, core.OutgoingMessage{ChatID: "user-1", Text: "answer"})
	if err == nil {
		t.Fatal("sendChannelAnswer() succeeded after every delivery attempt failed")
	}
	if isRetryableChannelMessageError(err) {
		t.Fatalf("exhausted final delivery remained retryable: %v", err)
	}
	if ch.sendCalls != weComFinalSendAttempts {
		t.Fatalf("send calls = %d, want %d", ch.sendCalls, weComFinalSendAttempts)
	}
}

type retryableChannelSendTestError struct{}

func (retryableChannelSendTestError) Error() string   { return "retryable send failure" }
func (retryableChannelSendTestError) Retryable() bool { return true }

type recordingChannel struct {
	channelID  string
	sendErrors []error
	sendCalls  int
	sent       []core.OutgoingMessage
}

func (c *recordingChannel) ChannelID() string                     { return c.channelID }
func (c *recordingChannel) AccountID() string                     { return "account-1" }
func (c *recordingChannel) SetMessageHandler(core.MessageHandler) {}
func (c *recordingChannel) Start(context.Context) error           { return nil }
func (c *recordingChannel) Stop(context.Context) error            { return nil }
func (c *recordingChannel) Send(_ context.Context, msg core.OutgoingMessage) error {
	c.sendCalls++
	if len(c.sendErrors) >= c.sendCalls {
		return c.sendErrors[c.sendCalls-1]
	}
	c.sent = append(c.sent, msg)
	return nil
}

func TestGatewayReachableUsesSafeLoopbackProbe(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/health" {
			t.Errorf("health request path = %q, want /health", r.URL.Path)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	serverURL, err := url.Parse(server.URL)
	if err != nil {
		t.Fatalf("parse test server URL: %v", err)
	}
	t.Setenv("WHATSAPP_GATEWAY_HOST", "127.0.0.1")
	t.Setenv("WHATSAPP_GATEWAY_PORT", serverURL.Port())

	if !gatewayReachable(context.Background()) {
		t.Fatal("gatewayReachable() = false for a local healthy gateway")
	}
}

func TestWhatsAppEnqueueDoesNotMarkDroppedMessageSeen(t *testing.T) {
	ch := newWhatsAppChannel(whatsappAccount{AccountID: "account-1"})
	worker := &whatsappChatWorker{queue: make(chan core.IncomingMessage, 1)}
	worker.queue <- core.IncomingMessage{MessageID: "queued"}
	ch.workers["chat-1"] = worker

	ok := ch.enqueueIncoming(context.Background(), core.IncomingMessage{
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

func TestWhatsAppEnqueueMarksSeenAfterSuccessfulHandoff(t *testing.T) {
	ch := newWhatsAppChannel(whatsappAccount{AccountID: "account-1"})
	ch.workers["chat-1"] = &whatsappChatWorker{queue: make(chan core.IncomingMessage, 1)}
	msg := core.IncomingMessage{ChatID: "chat-1", MessageID: "message-1"}

	if ok := ch.enqueueIncoming(context.Background(), msg); !ok {
		t.Fatal("enqueueIncoming failed for an empty queue")
	}
	if _, seen := ch.seen[msg.MessageID]; !seen {
		t.Fatal("successfully handed off message was not marked seen")
	}
	if ok := ch.enqueueIncoming(context.Background(), msg); ok {
		t.Fatal("duplicate message was enqueued")
	}
}

func TestWhatsAppRetireChatWorkerRequiresCurrentEmptyWorker(t *testing.T) {
	ch := newWhatsAppChannel(whatsappAccount{AccountID: "account-1"})
	worker := &whatsappChatWorker{queue: make(chan core.IncomingMessage, 1)}
	worker.queue <- core.IncomingMessage{ChatID: "chat-1", MessageID: "message-1"}
	ch.workers["chat-1"] = worker

	if ch.retireChatWorker("chat-1", worker) {
		t.Fatal("retireChatWorker retired a non-empty worker")
	}
	if ch.workers["chat-1"] != worker {
		t.Fatal("non-empty worker was removed from ownership map")
	}

	<-worker.queue
	if !ch.retireChatWorker("chat-1", worker) {
		t.Fatal("retireChatWorker did not retire an empty current worker")
	}
	if _, ok := ch.workers["chat-1"]; ok {
		t.Fatal("empty retired worker remains in ownership map")
	}
}

func TestRuntimeStopWaitsForAdapterCleanup(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: testutil.NewDBLogger()})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&entity.ChatChannel{}); err != nil {
		t.Fatal(err)
	}
	originalDB := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = originalDB })
	runtime := NewRuntime()
	adapter := &shutdownChannel{stopping: make(chan struct{}), release: make(chan struct{})}
	runtime.running["account"] = runningChannel{channel: adapter}
	ctx, cancel := context.WithCancel(t.Context())
	// Enter shutdown without racing normal reconciliation of the unconfigured adapter.
	cancel()
	go runtime.Run(ctx)
	stopped := make(chan struct{})
	go func() { runtime.Stop(); close(stopped) }()
	select {
	case <-adapter.stopping:
	case <-time.After(5 * time.Second):
		t.Fatal("adapter cleanup never started")
	}
	select {
	case <-stopped:
		t.Fatal("Stop returned before adapter cleanup")
	default:
	}
	close(adapter.release)
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("Stop did not finish after adapter cleanup")
	}
	if adapter.canceled {
		t.Fatal("adapter cleanup received a canceled context")
	}
}

type shutdownChannel struct {
	stopping chan struct{}
	release  chan struct{}
	canceled bool
}

func (*shutdownChannel) ChannelID() string                                { return "test" }
func (*shutdownChannel) AccountID() string                                { return "account" }
func (*shutdownChannel) SetMessageHandler(core.MessageHandler)            {}
func (*shutdownChannel) Start(context.Context) error                      { return nil }
func (*shutdownChannel) Send(context.Context, core.OutgoingMessage) error { return nil }
func (c *shutdownChannel) Stop(ctx context.Context) error {
	c.canceled = ctx.Err() != nil
	close(c.stopping)
	select {
	case <-c.release:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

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
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"ragflow/internal/channels/core"
)

const weComCryptoTestBlockSize = 32

func TestNewWeComChannelFromConfigValidatesConnectionFields(t *testing.T) {
	if _, err := newWeComChannelFromConfig("account-1", map[string]any{
		"connection_type": "websocket",
		"secret":          "secret",
	}); err == nil {
		t.Fatal("websocket config accepted a missing bot_id")
	}

	channel, err := newWeComChannelFromConfig("account-1", map[string]any{
		"connection_type": "websocket",
		"bot_id":          "bot-id",
		"secret":          "secret",
	})
	if err != nil {
		t.Fatalf("valid websocket config error = %v", err)
	}
	if channel.ChannelID() != "wecom" || channel.AccountID() != "account-1" {
		t.Fatalf("unexpected channel identity: %s:%s", channel.ChannelID(), channel.AccountID())
	}

	if _, err := newWeComChannelFromConfig("account-2", map[string]any{
		"corp_id":  "corp-id",
		"agent_id": "1000001",
		"secret":   "secret",
		"token":    "token",
		"aes_key":  "too-short",
	}); err == nil {
		t.Fatal("webhook config accepted an invalid aes_key")
	}
}

func TestNewWeComChannelFromConfigTreatsUnknownConnectionTypeAsWebhook(t *testing.T) {
	encodingAESKey, _ := testWeComAESKey()
	channel, err := newWeComChannelFromConfig("account-1", map[string]any{
		"connection_type": "unexpected",
		"corp_id":         "corp-id",
		"agent_id":        "1000001",
		"secret":          "secret",
		"token":           "token",
		"aes_key":         encodingAESKey,
	})
	if err != nil {
		t.Fatalf("unknown connection type error = %v", err)
	}
	if channel.account.ConnectionType != "webhook" || channel.crypto == nil {
		t.Fatalf("unknown connection type did not use webhook mode: %+v", channel.account)
	}
}

func TestNewWeComChannelFromConfigAcceptsIntegerAgentIDAndDefaultsListener(t *testing.T) {
	encodingAESKey, _ := testWeComAESKey()
	channel, err := newWeComChannelFromConfig("account-1", map[string]any{
		"corp_id":  "corp-id",
		"agent_id": 0,
		"secret":   "secret",
		"token":    "token",
		"aes_key":  encodingAESKey,
	})
	if err != nil {
		t.Fatalf("agent_id=0 error = %v", err)
	}
	if channel.account.AgentID != 0 {
		t.Fatalf("agent_id = %d, want 0", channel.account.AgentID)
	}
	if channel.account.WebhookPort != defaultWeComWebhookPort {
		t.Fatalf("webhook_port = %d, want %d", channel.account.WebhookPort, defaultWeComWebhookPort)
	}
	if channel.account.WebhookHost != defaultWeComWebhookHost {
		t.Fatalf("webhook_host = %q, want %q", channel.account.WebhookHost, defaultWeComWebhookHost)
	}
}

func TestNewWeComChannelFromConfigRejectsTenantControlledListener(t *testing.T) {
	encodingAESKey, _ := testWeComAESKey()
	baseConfig := map[string]any{
		"corp_id":  "corp-id",
		"agent_id": "1000001",
		"secret":   "secret",
		"token":    "token",
		"aes_key":  encodingAESKey,
	}
	for _, tc := range []struct {
		name  string
		field string
		value any
	}{
		{name: "ephemeral port", field: "webhook_port", value: 0},
		{name: "out of range port", field: "webhook_port", value: 65536},
		{name: "tenant selected port", field: "webhook_port", value: 3003},
		{name: "loopback host", field: "webhook_host", value: "127.0.0.1"},
		{name: "hostname", field: "webhook_host", value: "localhost"},
		{name: "non-string host", field: "webhook_host", value: []string{"0.0.0.0"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			config := make(map[string]any, len(baseConfig)+1)
			for key, value := range baseConfig {
				config[key] = value
			}
			config[tc.field] = tc.value
			if _, err := newWeComChannelFromConfig("account-1", config); err == nil {
				t.Fatalf("accepted tenant controlled %s=%v", tc.field, tc.value)
			}
		})
	}
}

func TestNewWeComChannelFromConfigAllowsSharedListenerConfig(t *testing.T) {
	encodingAESKey, _ := testWeComAESKey()
	channel, err := newWeComChannelFromConfig("account-1", map[string]any{
		"corp_id":      "corp-id",
		"agent_id":     "1000001",
		"secret":       "secret",
		"token":        "token",
		"aes_key":      encodingAESKey,
		"webhook_host": defaultWeComWebhookHost,
		"webhook_port": defaultWeComWebhookPort,
	})
	if err != nil {
		t.Fatalf("shared listener config error = %v", err)
	}
	if channel.account.WebhookHost != defaultWeComWebhookHost || channel.account.WebhookPort != defaultWeComWebhookPort {
		t.Fatalf("listener address = %s:%d, want %s:%d", channel.account.WebhookHost, channel.account.WebhookPort, defaultWeComWebhookHost, defaultWeComWebhookPort)
	}
}

func TestWeComCryptoDecryptsAndValidatesReceiveID(t *testing.T) {
	encodingAESKey, aesKey := testWeComAESKey()
	crypto, err := newWeComCrypto("token", encodingAESKey, "corp-id")
	if err != nil {
		t.Fatalf("newWeComCrypto() error = %v", err)
	}
	encrypted := encryptWeComTestPayload(t, aesKey, []byte("hello"), "corp-id")
	signature := testWeComSignature("token", "123", "nonce", encrypted)

	plaintext, err := crypto.decrypt(signature, "123", "nonce", encrypted)
	if err != nil {
		t.Fatalf("decrypt() error = %v", err)
	}
	if string(plaintext) != "hello" {
		t.Fatalf("decrypt() = %q, want hello", plaintext)
	}
	if _, err := crypto.decrypt("bad-signature", "123", "nonce", encrypted); err == nil {
		t.Fatal("decrypt() accepted an invalid signature")
	}

	wrongReceiveID := encryptWeComTestPayload(t, aesKey, []byte("hello"), "other-corp")
	wrongSignature := testWeComSignature("token", "123", "nonce", wrongReceiveID)
	if _, err := crypto.decrypt(wrongSignature, "123", "nonce", wrongReceiveID); err == nil {
		t.Fatal("decrypt() accepted a mismatched receive ID")
	}
}

func TestWeComWebhookHandlesVerificationAndTextMessage(t *testing.T) {
	encodingAESKey, aesKey := testWeComAESKey()
	channel, err := newWeComChannel(wecomAccount{
		AccountID:      "account-1",
		ConnectionType: "webhook",
		CorpID:         "corp-id",
		AgentID:        1000001,
		Secret:         "secret",
		Token:          "token",
		AESKey:         encodingAESKey,
	})
	if err != nil {
		t.Fatalf("newWeComChannel() error = %v", err)
	}
	messages := make(chan core.IncomingMessage, 1)
	channel.SetMessageHandler(func(_ context.Context, msg core.IncomingMessage) error {
		messages <- msg
		return nil
	})
	server := &wecomWebhookServer{channels: map[string]*wecomChannel{"account-1": channel}}

	echo := encryptWeComTestPayload(t, aesKey, []byte("verified"), "corp-id")
	echoQuery := url.Values{
		"msg_signature": {testWeComSignature("token", "123", "nonce", echo)},
		"timestamp":     {"123"},
		"nonce":         {"nonce"},
		"echostr":       {echo},
	}
	echoRequest := httptest.NewRequest(http.MethodGet, "/wecom/account-1/callback?"+echoQuery.Encode(), nil)
	echoResponse := httptest.NewRecorder()
	server.handleRequest(echoResponse, echoRequest)
	if echoResponse.Code != http.StatusOK || echoResponse.Body.String() != "verified" {
		t.Fatalf("verification response = %d %q", echoResponse.Code, echoResponse.Body.String())
	}

	plaintext := []byte(`<xml><ToUserName>corp-id</ToUserName><FromUserName>user-1</FromUserName><CreateTime>123</CreateTime><MsgType>text</MsgType><Content>hello wecom</Content><MsgId>message-1</MsgId></xml>`)
	encrypted := encryptWeComTestPayload(t, aesKey, plaintext, "corp-id")
	body, err := xml.Marshal(wecomEncryptedXML{Encrypt: encrypted})
	if err != nil {
		t.Fatalf("marshal encrypted XML: %v", err)
	}
	query := url.Values{
		"msg_signature": {testWeComSignature("token", "124", "nonce-2", encrypted)},
		"timestamp":     {"124"},
		"nonce":         {"nonce-2"},
	}
	request := httptest.NewRequest(http.MethodPost, "/wecom/account-1/callback?"+query.Encode(), bytes.NewReader(body))
	response := httptest.NewRecorder()
	server.handleRequest(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("message response status = %d, body=%q", response.Code, response.Body.String())
	}

	select {
	case msg := <-messages:
		if msg.ChatID != "user-1" || msg.SenderID != "user-1" || msg.MessageID != "message-1" || msg.Text != "hello wecom" || msg.ChatType != "p2p" {
			t.Fatalf("unexpected webhook message: %+v", msg)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for webhook message")
	}
}

func TestWeComWebhookAcceptsMalformedEncryptedMessage(t *testing.T) {
	encodingAESKey, _ := testWeComAESKey()
	channel, err := newWeComChannel(wecomAccount{
		AccountID:      "account-1",
		ConnectionType: "webhook",
		CorpID:         "corp-id",
		AgentID:        1000001,
		Secret:         "secret",
		Token:          "token",
		AESKey:         encodingAESKey,
	})
	if err != nil {
		t.Fatalf("newWeComChannel() error = %v", err)
	}
	server := &wecomWebhookServer{channels: map[string]*wecomChannel{"account-1": channel}}
	request := httptest.NewRequest(http.MethodPost, "/wecom/account-1/callback", strings.NewReader("not xml"))
	response := httptest.NewRecorder()
	server.handleRequest(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("malformed webhook response = %d, want 200", response.Code)
	}
}

func TestWeComWebhookServerSharesListener(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve webhook port: %v", err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	if err := listener.Close(); err != nil {
		t.Fatalf("release webhook port: %v", err)
	}

	encodingAESKey, _ := testWeComAESKey()
	newChannel := func(accountID string) *wecomChannel {
		channel, err := newWeComChannel(wecomAccount{
			AccountID:      accountID,
			ConnectionType: "webhook",
			CorpID:         "corp-id",
			AgentID:        1000001,
			Secret:         "secret",
			Token:          "token",
			AESKey:         encodingAESKey,
			WebhookHost:    "127.0.0.1",
			WebhookPort:    port,
		})
		if err != nil {
			t.Fatalf("newWeComChannel(%s) error = %v", accountID, err)
		}
		return channel
	}
	first := newChannel("account-1")
	second := newChannel("account-2")
	if err := first.Start(context.Background()); err != nil {
		t.Fatalf("first Start() error = %v", err)
	}
	defer first.Stop(context.Background())
	if err := second.Start(context.Background()); err != nil {
		t.Fatalf("second Start() error = %v", err)
	}
	defer second.Stop(context.Background())

	first.mu.Lock()
	firstServer := first.server
	first.mu.Unlock()
	second.mu.Lock()
	secondServer := second.server
	second.mu.Unlock()
	if firstServer == nil || firstServer != secondServer {
		t.Fatal("webhook channels did not share one listener")
	}
	firstServer.mu.RLock()
	refs := firstServer.refs
	registered := len(firstServer.channels)
	firstServer.mu.RUnlock()
	if refs != 2 || registered != 2 {
		t.Fatalf("shared server refs=%d channels=%d, want 2 and 2", refs, registered)
	}

	if err := first.Stop(context.Background()); err != nil {
		t.Fatalf("first Stop() error = %v", err)
	}
	firstServer.mu.RLock()
	refs = firstServer.refs
	registered = len(firstServer.channels)
	firstServer.mu.RUnlock()
	if refs != 1 || registered != 1 {
		t.Fatalf("shared server after first stop refs=%d channels=%d, want 1 and 1", refs, registered)
	}
	if err := second.Stop(context.Background()); err != nil {
		t.Fatalf("second Stop() error = %v", err)
	}
}

func TestWeComApplicationSendCachesAccessToken(t *testing.T) {
	getTokenCalls := 0
	sendCalls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/gettoken":
			getTokenCalls++
			if r.URL.Query().Get("corpid") != "corp-id" || r.URL.Query().Get("corpsecret") != "secret" {
				t.Errorf("unexpected gettoken query: %s", r.URL.RawQuery)
			}
			_, _ = w.Write([]byte(`{"errcode":0,"errmsg":"ok","access_token":"access-token","expires_in":7200}`))
		case "/message/send":
			sendCalls++
			if r.URL.Query().Get("access_token") != "access-token" {
				t.Errorf("unexpected access_token query: %s", r.URL.RawQuery)
			}
			var payload map[string]any
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				t.Errorf("decode send payload: %v", err)
				http.Error(w, "invalid payload", http.StatusBadRequest)
				return
			}
			if payload["touser"] != "user-1" || payload["agentid"] != float64(1000001) || weComMapValue(payload["text"])["content"] != "answer" {
				t.Errorf("unexpected send payload: %+v", payload)
			}
			_, _ = w.Write([]byte(`{"errcode":0,"errmsg":"ok"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	allowChannelURLForTest(t, server.URL)

	encodingAESKey, _ := testWeComAESKey()
	channel, err := newWeComChannel(wecomAccount{
		AccountID:      "account-1",
		ConnectionType: "webhook",
		CorpID:         "corp-id",
		AgentID:        1000001,
		Secret:         "secret",
		Token:          "token",
		AESKey:         encodingAESKey,
		APIBaseURL:     server.URL,
	})
	if err != nil {
		t.Fatalf("newWeComChannel() error = %v", err)
	}
	message := core.OutgoingMessage{ChatID: "user-1", Text: "answer"}
	if err := channel.Send(context.Background(), message); err != nil {
		t.Fatalf("first Send() error = %v", err)
	}
	if err := channel.Send(context.Background(), message); err != nil {
		t.Fatalf("second Send() error = %v", err)
	}
	if getTokenCalls != 1 || sendCalls != 2 {
		t.Fatalf("gettoken calls = %d, send calls = %d", getTokenCalls, sendCalls)
	}
}

func TestSendChannelAnswerRetriesRejectedWeComToken(t *testing.T) {
	var getTokenCalls atomic.Int32
	var sendCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/gettoken":
			getTokenCalls.Add(1)
			_, _ = w.Write([]byte(`{"errcode":0,"errmsg":"ok","access_token":"renewed-token","expires_in":7200}`))
		case "/message/send":
			if sendCalls.Add(1) == 1 {
				_, _ = w.Write([]byte(`{"errcode":40014,"errmsg":"invalid token"}`))
				return
			}
			if r.URL.Query().Get("access_token") != "renewed-token" {
				t.Errorf("retry access_token = %q, want renewed token", r.URL.Query().Get("access_token"))
			}
			_, _ = w.Write([]byte(`{"errcode":0,"errmsg":"ok"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	allowChannelURLForTest(t, server.URL)

	encodingAESKey, _ := testWeComAESKey()
	channel, err := newWeComChannel(wecomAccount{
		AccountID:      "account-1",
		ConnectionType: "webhook",
		CorpID:         "corp-id",
		AgentID:        1000001,
		Secret:         "secret",
		Token:          "token",
		AESKey:         encodingAESKey,
		APIBaseURL:     server.URL,
	})
	if err != nil {
		t.Fatalf("newWeComChannel() error = %v", err)
	}
	channel.accessToken = "expired-token"
	channel.tokenExpiry = time.Now().Add(time.Hour)

	if err := sendChannelAnswer(t.Context(), channel, core.OutgoingMessage{ChatID: "user-1", Text: "answer"}); err != nil {
		t.Fatalf("sendChannelAnswer() error = %v", err)
	}
	if getTokenCalls.Load() != 1 || sendCalls.Load() != 2 {
		t.Fatalf("gettoken calls = %d, send calls = %d, want 1 and 2", getTokenCalls.Load(), sendCalls.Load())
	}
}

func TestSendChannelAnswerDoesNotRetryAmbiguousWeComSend(t *testing.T) {
	var sendCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/message/send" {
			http.NotFound(w, r)
			return
		}
		sendCalls.Add(1)
		panic(http.ErrAbortHandler)
	}))
	defer server.Close()
	allowChannelURLForTest(t, server.URL)

	encodingAESKey, _ := testWeComAESKey()
	channel, err := newWeComChannel(wecomAccount{
		AccountID:      "account-1",
		ConnectionType: "webhook",
		CorpID:         "corp-id",
		AgentID:        1000001,
		Secret:         "secret",
		Token:          "token",
		AESKey:         encodingAESKey,
		APIBaseURL:     server.URL,
	})
	if err != nil {
		t.Fatalf("newWeComChannel() error = %v", err)
	}
	channel.accessToken = "access-token"
	channel.tokenExpiry = time.Now().Add(time.Hour)

	err = sendChannelAnswer(t.Context(), channel, core.OutgoingMessage{ChatID: "user-1", Text: "answer"})
	if err == nil {
		t.Fatal("sendChannelAnswer() succeeded after the response was lost")
	}
	if sendCalls.Load() != 1 {
		t.Fatalf("send calls = %d, want 1 after an ambiguous response", sendCalls.Load())
	}
}

func TestWeComSendPreservesRetryabilityAfterRedactingTokenURL(t *testing.T) {
	const secret = "TOKEN_FETCH_SECRET"
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	apiURL := server.URL
	server.Close()
	allowChannelURLForTest(t, apiURL)

	encodingAESKey, _ := testWeComAESKey()
	channel, err := newWeComChannel(wecomAccount{
		AccountID:      "account-1",
		ConnectionType: "webhook",
		CorpID:         "corp-id",
		AgentID:        1000001,
		Secret:         secret,
		Token:          "token",
		AESKey:         encodingAESKey,
		APIBaseURL:     apiURL,
	})
	if err != nil {
		t.Fatalf("newWeComChannel() error = %v", err)
	}

	err = channel.Send(t.Context(), core.OutgoingMessage{ChatID: "user-1", Text: "answer"})
	if err == nil {
		t.Fatal("Send() succeeded with an unavailable token endpoint")
	}
	if !isRetryableChannelMessageError(err) {
		t.Fatalf("token fetch failure lost its retry marker: %v", err)
	}
	if strings.Contains(err.Error(), secret) {
		t.Fatalf("redacted error leaked corpsecret: %v", err)
	}
}

func TestWeComWebSocketSubscribesHandlesAndSends(t *testing.T) {
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	outgoing := make(chan map[string]any, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Errorf("upgrade websocket: %v", err)
			return
		}
		defer conn.Close()

		var subscribe map[string]any
		if err := conn.ReadJSON(&subscribe); err != nil {
			t.Errorf("read subscribe: %v", err)
			return
		}
		if subscribe["cmd"] != "aibot_subscribe" || weComMapValue(subscribe["body"])["bot_id"] != "bot-id" {
			t.Errorf("unexpected subscribe payload: %+v", subscribe)
		}
		if err := conn.WriteJSON(map[string]any{"cmd": "aibot_subscribe", "errcode": 0, "errmsg": "ok"}); err != nil {
			t.Errorf("write subscribe response: %v", err)
			return
		}
		if err := conn.WriteJSON(map[string]any{
			"cmd":     "aibot_msg_callback",
			"headers": map[string]any{"req_id": "request-1"},
			"body": map[string]any{
				"msgid":    "message-1",
				"msgtype":  "text",
				"chattype": "group",
				"chatid":   "chat-1",
				"from":     map[string]any{"userid": "user-1"},
				"text":     map[string]any{"content": "question"},
			},
		}); err != nil {
			t.Errorf("write callback: %v", err)
			return
		}
		var response map[string]any
		if err := conn.ReadJSON(&response); err != nil {
			t.Errorf("read outgoing response: %v", err)
			return
		}
		outgoing <- response
	}))
	defer server.Close()

	wsURL := "ws" + strings.TrimPrefix(server.URL, "http")
	allowChannelURLForTest(t, wsURL)
	channel, err := newWeComChannel(wecomAccount{
		AccountID:      "account-1",
		ConnectionType: "websocket",
		BotID:          "bot-id",
		Secret:         "secret",
		WSURL:          wsURL,
	})
	if err != nil {
		t.Fatalf("newWeComChannel() error = %v", err)
	}
	incoming := make(chan core.IncomingMessage, 1)
	channel.SetMessageHandler(func(ctx context.Context, msg core.IncomingMessage) error {
		incoming <- msg
		return channel.Send(ctx, core.OutgoingMessage{ChatID: msg.ChatID, Text: "answer", ReplyToMessageID: msg.MessageID})
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := channel.Start(ctx); err != nil {
		t.Fatalf("Start() error = %v", err)
	}

	select {
	case msg := <-incoming:
		if msg.ChatID != "chat-1" || msg.ChatType != "group" || msg.SenderID != "user-1" || msg.MessageID != "request-1" || msg.Text != "question" {
			t.Fatalf("unexpected websocket message: %+v", msg)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for websocket message")
	}
	select {
	case response := <-outgoing:
		body := weComMapValue(response["body"])
		if response["cmd"] != "aibot_send_msg" || body["chatid"] != "chat-1" || weComMapValue(body["markdown"])["content"] != "answer" {
			t.Fatalf("unexpected websocket response: %+v", response)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for websocket response")
	}
	if err := channel.Stop(context.Background()); err != nil {
		t.Fatalf("Stop() error = %v", err)
	}
}

func TestWeComWebSocketMessagePreservesWhitespaceAndFallsBackToSender(t *testing.T) {
	channel, err := newWeComChannel(wecomAccount{
		AccountID:      "account-1",
		ConnectionType: "websocket",
		BotID:          "bot-id",
		Secret:         "secret",
	})
	if err != nil {
		t.Fatalf("newWeComChannel() error = %v", err)
	}
	messages := make(chan core.IncomingMessage, 1)
	channel.SetMessageHandler(func(_ context.Context, msg core.IncomingMessage) error {
		messages <- msg
		return nil
	})
	channel.handleWebSocketMessage(context.Background(), map[string]any{
		"headers": map[string]any{"req_id": "request-1"},
		"body": map[string]any{
			"msgtype": "text",
			"from":    map[string]any{"userid": "user-1"},
			"text":    map[string]any{"content": "  question\n"},
		},
	})
	select {
	case message := <-messages:
		if message.ChatID != "user-1" || message.Text != "  question\n" {
			t.Fatalf("unexpected websocket message: %+v", message)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for websocket message")
	}
}

func TestWeComSendReturnsTransportErrors(t *testing.T) {
	channel, err := newWeComChannel(wecomAccount{
		AccountID:      "account-1",
		ConnectionType: "websocket",
		BotID:          "bot-id",
		Secret:         "secret",
	})
	if err != nil {
		t.Fatalf("newWeComChannel() error = %v", err)
	}
	if err := channel.Send(t.Context(), core.OutgoingMessage{ChatID: "chat-1", Text: "answer"}); err == nil {
		t.Fatal("Send() succeeded without a websocket connection")
	}
}

func TestWeComSendRedactsApplicationTransportError(t *testing.T) {
	aesKey, _ := testWeComAESKey()
	channel, err := newWeComChannel(wecomAccount{
		AccountID: "account-1", CorpID: "corp", AgentID: 1, Secret: "secret",
		Token: "token", AESKey: aesKey,
	})
	if err != nil {
		t.Fatal(err)
	}
	channel.accessToken = "sensitive-access-token"
	channel.tokenExpiry = time.Now().Add(time.Hour)
	channel.client = &http.Client{Transport: telegramRoundTripperFunc(func(req *http.Request) (*http.Response, error) {
		return nil, &url.Error{Op: "Post", URL: req.URL.String(), Err: net.ErrClosed}
	})}
	err = channel.Send(t.Context(), core.OutgoingMessage{ChatID: "user-1", Text: "answer"})
	if err == nil {
		t.Fatal("Send() succeeded after a transport failure")
	}
	if strings.Contains(err.Error(), channel.accessToken) {
		t.Fatalf("Send() exposed access token: %v", err)
	}
}

func testWeComAESKey() (string, []byte) {
	key := []byte("0123456789abcdef0123456789abcdef")
	return strings.TrimSuffix(base64.StdEncoding.EncodeToString(key), "="), key
}

func encryptWeComTestPayload(t *testing.T, key, message []byte, receiveID string) string {
	t.Helper()
	payload := make([]byte, 20+len(message)+len(receiveID))
	copy(payload[:16], []byte("0123456789abcdef"))
	binary.BigEndian.PutUint32(payload[16:20], uint32(len(message)))
	copy(payload[20:], message)
	copy(payload[20+len(message):], receiveID)
	padding := weComCryptoTestBlockSize - len(payload)%weComCryptoTestBlockSize
	payload = append(payload, bytes.Repeat([]byte{byte(padding)}, padding)...)

	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatalf("create test cipher: %v", err)
	}
	ciphertext := make([]byte, len(payload))
	cipher.NewCBCEncrypter(block, key[:block.BlockSize()]).CryptBlocks(ciphertext, payload)
	return base64.StdEncoding.EncodeToString(ciphertext)
}

func testWeComSignature(token, timestamp, nonce, encrypted string) string {
	parts := []string{token, timestamp, nonce, encrypted}
	sort.Strings(parts)
	hash := sha1.Sum([]byte(strings.Join(parts, "")))
	return hex.EncodeToString(hash[:])
}

func TestWeComStreamEnabledOnlyForWebSocket(t *testing.T) {
	for _, test := range []struct {
		name           string
		connectionType string
		stream         any
		want           bool
	}{
		{name: "websocket with the switch on", connectionType: "websocket", stream: true, want: true},
		{name: "websocket without the switch", connectionType: "websocket", stream: nil, want: false},
		{name: "webhook ignores the switch", connectionType: "webhook", stream: true, want: false},
	} {
		t.Run(test.name, func(t *testing.T) {
			cfg := map[string]any{
				"connection_type": test.connectionType,
				"secret":          "secret",
				"bot_id":          "bot-id",
				"corp_id":         "corp-id",
				"token":           "token",
				"aes_key":         strings.Repeat("a", 43),
				"agent_id":        1000001,
			}
			if test.stream != nil {
				cfg["stream"] = test.stream
			}
			ch, err := newWeComChannelFromConfig("account-1", cfg)
			if err != nil {
				t.Fatalf("newWeComChannelFromConfig() error = %v", err)
			}
			if got := ch.StreamEnabled(); got != test.want {
				t.Fatalf("StreamEnabled() = %t, want %t", got, test.want)
			}
		})
	}
}

func TestWeComSendStreamPushesAndFinishes(t *testing.T) {
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	frames := make(chan map[string]any, 8)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Errorf("upgrade websocket: %v", err)
			return
		}
		defer conn.Close()

		var subscribe map[string]any
		if err := conn.ReadJSON(&subscribe); err != nil {
			t.Errorf("read subscribe: %v", err)
			return
		}
		if err := conn.WriteJSON(map[string]any{"cmd": "aibot_subscribe", "errcode": 0, "errmsg": "ok"}); err != nil {
			t.Errorf("write subscribe response: %v", err)
			return
		}
		if err := conn.WriteJSON(map[string]any{
			"cmd":     "aibot_msg_callback",
			"headers": map[string]any{"req_id": "request-1"},
			"body": map[string]any{
				"msgid":    "message-1",
				"msgtype":  "text",
				"chattype": "group",
				"chatid":   "chat-1",
				"from":     map[string]any{"userid": "user-1"},
				"text":     map[string]any{"content": "question"},
			},
		}); err != nil {
			t.Errorf("write callback: %v", err)
			return
		}
		for {
			var frame map[string]any
			if err := conn.ReadJSON(&frame); err != nil {
				return
			}
			frames <- frame
			stream := weComMapValue(weComMapValue(frame["body"])["stream"])
			if finished, _ := stream["finish"].(bool); finished {
				return
			}
		}
	}))
	defer server.Close()

	wsURL := "ws" + strings.TrimPrefix(server.URL, "http")
	allowChannelURLForTest(t, wsURL)
	channel, err := newWeComChannel(wecomAccount{
		AccountID:      "account-1",
		ConnectionType: "websocket",
		BotID:          "bot-id",
		Secret:         "secret",
		WSURL:          wsURL,
		Stream:         true,
	})
	if err != nil {
		t.Fatalf("newWeComChannel() error = %v", err)
	}
	handlerErr := make(chan error, 1)
	channel.SetMessageHandler(func(ctx context.Context, msg core.IncomingMessage) error {
		text := make(chan string, 2)
		text <- "Hel"
		text <- "Hello"
		close(text)
		err := channel.SendStream(ctx, core.OutgoingMessage{ChatID: msg.ChatID, ReplyToMessageID: msg.MessageID}, text)
		handlerErr <- err
		return err
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := channel.Start(ctx); err != nil {
		t.Fatalf("Start() error = %v", err)
	}

	var got []map[string]any
	for len(got) < 2 {
		select {
		case frame := <-frames:
			got = append(got, frame)
		case <-time.After(3 * time.Second):
			t.Fatalf("timed out waiting for stream frames, got %d", len(got))
		}
	}
	if err := <-handlerErr; err != nil {
		t.Fatalf("SendStream() error = %v", err)
	}

	var streamID string
	for index, frame := range got {
		if frame["cmd"] != "aibot_respond_msg" {
			t.Fatalf("frame %d cmd = %v, want aibot_respond_msg", index, frame["cmd"])
		}
		if reqID := weComMapValue(frame["headers"])["req_id"]; reqID != "request-1" {
			t.Fatalf("frame %d req_id = %v, want the callback request id", index, reqID)
		}
		body := weComMapValue(frame["body"])
		if body["msgtype"] != "stream" {
			t.Fatalf("frame %d msgtype = %v, want stream", index, body["msgtype"])
		}
		stream := weComMapValue(body["stream"])
		id, _ := stream["id"].(string)
		if id == "" {
			t.Fatalf("frame %d is missing the stream id", index)
		}
		if streamID == "" {
			streamID = id
		} else if id != streamID {
			t.Fatalf("frame %d stream id = %q, want the same id as the first push", index, id)
		}
		if stream["content"] != "Hello" {
			t.Fatalf("frame %d content = %v, want the complete answer", index, stream["content"])
		}
		if finish, _ := stream["finish"].(bool); finish != (index == len(got)-1) {
			t.Fatalf("frame %d finish = %v, want the last frame to finish the stream", index, finish)
		}
	}
	if err := channel.Stop(context.Background()); err != nil {
		t.Fatalf("Stop() error = %v", err)
	}
}

func TestWeComSendStreamFinishesWhenCancelled(t *testing.T) {
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	frames := make(chan map[string]any, 8)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Errorf("upgrade websocket: %v", err)
			return
		}
		defer conn.Close()
		for {
			var frame map[string]any
			if err := conn.ReadJSON(&frame); err != nil {
				return
			}
			frames <- frame
		}
	}))
	defer server.Close()

	wsURL := "ws" + strings.TrimPrefix(server.URL, "http")
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("dial websocket: %v", err)
	}
	defer conn.Close()

	channel, err := newWeComChannel(wecomAccount{
		AccountID:      "account-1",
		ConnectionType: "websocket",
		BotID:          "bot-id",
		Secret:         "secret",
		Stream:         true,
	})
	if err != nil {
		t.Fatalf("newWeComChannel() error = %v", err)
	}
	channel.ws = conn

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	text := make(chan string, 1)
	text <- "Hello"
	errCh := make(chan error, 1)
	go func() {
		errCh <- channel.SendStream(ctx, core.OutgoingMessage{ChatID: "chat-1", ReplyToMessageID: "request-1"}, text)
	}()

	readFrame := func() map[string]any {
		select {
		case frame := <-frames:
			return frame
		case err := <-errCh:
			t.Fatalf("SendStream returned before the expected frame: %v", err)
			return nil
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for a stream frame")
			return nil
		}
	}

	first := readFrame()
	if stream := weComMapValue(weComMapValue(first["body"])["stream"]); stream["finish"] != false {
		t.Fatalf("first frame finish = %v, want an unfinished update", stream["finish"])
	}

	cancel()

	select {
	case sendErr := <-errCh:
		if !errors.Is(sendErr, context.Canceled) {
			t.Fatalf("SendStream error = %v, want context.Canceled", sendErr)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("SendStream did not return after the context was cancelled")
	}

	last := readFrame()
	stream := weComMapValue(weComMapValue(last["body"])["stream"])
	if stream["finish"] != true {
		t.Fatalf("last frame finish = %v, want the stream to be closed", stream["finish"])
	}
	if stream["content"] != "Hello" {
		t.Fatalf("finish content = %v, want the last shown text", stream["content"])
	}
}

func TestWeComWebhookWaitsForRuntimeAdmissionBeforeAcknowledging(t *testing.T) {
	resetWeComDedupeForTest(t)
	channel, aesKey := newWeComWebhookTestChannel(t, "account-admission")
	server := &wecomWebhookServer{channels: map[string]*wecomChannel{"account-admission": channel}}
	runtime := NewRuntime()

	var handlerCalls atomic.Int32
	channel.SetMessageHandler(func(context.Context, core.IncomingMessage) error {
		handlerCalls.Add(1)
		return nil
	})
	admissionStarted := make(chan struct{})
	releaseAdmission := make(chan struct{})
	defer func() {
		select {
		case <-releaseAdmission:
		default:
			close(releaseAdmission)
		}
	}()
	channel.setMessageAdmission(func(ctx context.Context) (context.Context, func(), error) {
		close(admissionStarted)
		<-releaseAdmission
		return runtime.admitChannelMessage(ctx)
	})

	const messageID = "message-admission"
	codes := make(chan int, 1)
	go func() {
		response := httptest.NewRecorder()
		server.handleRequest(response, newWeComTextWebhookRequest(t, aesKey, "account-admission", messageID, "hello"))
		codes <- response.Code
	}()

	select {
	case <-admissionStarted:
	case <-time.After(time.Second):
		t.Fatal("callback did not reach runtime admission")
	}
	select {
	case code := <-codes:
		t.Fatalf("callback was acknowledged with status %d before admission completed", code)
	case <-time.After(50 * time.Millisecond):
	}

	runtime.mu.Lock()
	runtime.stopping = true
	runtime.mu.Unlock()
	close(releaseAdmission)

	select {
	case code := <-codes:
		if code != http.StatusServiceUnavailable {
			t.Fatalf("callback status after closed admission = %d, want 503", code)
		}
	case <-time.After(time.Second):
		t.Fatal("callback did not return after admission failed")
	}
	if handlerCalls.Load() != 0 {
		t.Fatalf("handler calls = %d, want 0", handlerCalls.Load())
	}
	if inFlight, seen := weComDedupeState("account-admission:" + messageID); inFlight || seen {
		t.Fatal("closed admission must clear the message reservation for retry")
	}
	if !waitForWeComWorkSlots(t, 0) {
		t.Fatal("failed admission did not release the callback work slot")
	}
}

func TestWeComWebhookRecoversPanickingHandlerAndKeepsReservation(t *testing.T) {
	resetWeComDedupeForTest(t)
	channel, aesKey := newWeComWebhookTestChannel(t, "account-panic")

	called := make(chan struct{}, 1)
	channel.SetMessageHandler(func(_ context.Context, _ core.IncomingMessage) error {
		called <- struct{}{}
		panic("boom")
	})
	server := &wecomWebhookServer{channels: map[string]*wecomChannel{"account-panic": channel}}

	const messageID = "message-panic"
	const dedupeKey = "account-panic:" + messageID
	request := newWeComTextWebhookRequest(t, aesKey, "account-panic", messageID, "hello")
	response := httptest.NewRecorder()
	server.handleRequest(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("message response status = %d, body=%q", response.Code, response.Body.String())
	}

	select {
	case <-called:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for the panicking handler")
	}
	if !waitForWeComDedupeState(t, dedupeKey, false, true) {
		t.Fatal("dedupe entry must be retained after a handler panic")
	}
	if !waitForWeComWorkSlots(t, 0) {
		t.Fatal("panic recovery must release the callback work slot")
	}
}

func TestWeComWebhookAcknowledgesBeforeHandlerFinishesAndDeduplicatesRetry(t *testing.T) {
	resetWeComDedupeForTest(t)
	channel, aesKey := newWeComWebhookTestChannel(t, "account-async")
	server := &wecomWebhookServer{channels: map[string]*wecomChannel{"account-async": channel}}

	started := make(chan struct{}, 2)
	release := make(chan struct{})
	channel.SetMessageHandler(func(_ context.Context, _ core.IncomingMessage) error {
		started <- struct{}{}
		<-release
		return nil
	})

	const messageID = "message-async"
	firstRequest := newWeComTextWebhookRequest(t, aesKey, "account-async", messageID, "hello")
	firstCode := make(chan int, 1)
	go func() {
		response := httptest.NewRecorder()
		server.handleRequest(response, firstRequest)
		firstCode <- response.Code
	}()
	select {
	case code := <-firstCode:
		if code != http.StatusOK {
			t.Fatalf("first callback status = %d, want 200", code)
		}
	case <-time.After(time.Second):
		close(release)
		t.Fatal("callback was not acknowledged before the handler completed")
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		close(release)
		t.Fatal("timed out waiting for the first handler")
	}

	secondRequest := newWeComTextWebhookRequest(t, aesKey, "account-async", messageID, "hello")
	secondCode := make(chan int, 1)
	go func() {
		response := httptest.NewRecorder()
		server.handleRequest(response, secondRequest)
		secondCode <- response.Code
	}()
	select {
	case code := <-secondCode:
		if code != http.StatusServiceUnavailable {
			t.Fatalf("in-flight duplicate callback status = %d, want 503", code)
		}
	case <-time.After(time.Second):
		close(release)
		t.Fatal("in-flight duplicate callback did not return")
	}
	select {
	case <-started:
		close(release)
		t.Fatal("duplicate callback started a concurrent handler")
	default:
	}

	close(release)
	const dedupeKey = "account-async:" + messageID
	if !waitForWeComDedupeState(t, dedupeKey, false, true) {
		t.Fatal("successfully processed callback was not retained in the dedupe window")
	}

	response := httptest.NewRecorder()
	server.handleRequest(response, newWeComTextWebhookRequest(t, aesKey, "account-async", messageID, "hello"))
	if response.Code != http.StatusOK {
		t.Fatalf("processed duplicate status = %d, want 200", response.Code)
	}
	select {
	case <-started:
		t.Fatal("processed duplicate callback started another handler")
	default:
	}
	if !waitForWeComWorkSlots(t, 0) {
		t.Fatal("successful handler did not release its callback work slot")
	}
}

func TestWeComWebhookRetriesAfterPreExecutionFailure(t *testing.T) {
	resetWeComDedupeForTest(t)
	channel, aesKey := newWeComWebhookTestChannel(t, "account-retry")
	server := &wecomWebhookServer{channels: map[string]*wecomChannel{"account-retry": channel}}

	var calls atomic.Int32
	called := make(chan int32, 2)
	channel.SetMessageHandler(func(_ context.Context, _ core.IncomingMessage) error {
		call := calls.Add(1)
		called <- call
		if call == 1 {
			return retryableWeComTestError{}
		}
		return nil
	})

	const messageID = "message-retry"
	const dedupeKey = "account-retry:" + messageID
	response := httptest.NewRecorder()
	server.handleRequest(response, newWeComTextWebhookRequest(t, aesKey, "account-retry", messageID, "hello"))
	if response.Code != http.StatusOK {
		t.Fatalf("first callback status = %d, want 200", response.Code)
	}
	select {
	case call := <-called:
		if call != 1 {
			t.Fatalf("first handler call = %d", call)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for the failed handler")
	}
	if !waitForWeComDedupeState(t, dedupeKey, false, false) {
		t.Fatal("retryable failure must clear the dedupe entry")
	}

	response = httptest.NewRecorder()
	server.handleRequest(response, newWeComTextWebhookRequest(t, aesKey, "account-retry", messageID, "hello"))
	if response.Code != http.StatusOK {
		t.Fatalf("retry callback status = %d, want 200", response.Code)
	}
	select {
	case call := <-called:
		if call != 2 {
			t.Fatalf("retry handler call = %d, want 2", call)
		}
	case <-time.After(time.Second):
		t.Fatal("retry callback did not run the handler again")
	}
	if !waitForWeComDedupeState(t, dedupeKey, false, true) {
		t.Fatal("successful retry must be retained in the dedupe window")
	}
	if !waitForWeComWorkSlots(t, 0) {
		t.Fatal("successful retry did not release its callback work slot")
	}
}

func TestWeComWebhookKeepsCompletedTurnDeduplicatedAfterFinalSendRetriesFail(t *testing.T) {
	resetWeComDedupeForTest(t)
	channel, aesKey := newWeComWebhookTestChannel(t, "account-completed")
	server := &wecomWebhookServer{channels: map[string]*wecomChannel{"account-completed": channel}}

	var calls atomic.Int32
	called := make(chan struct{}, 2)
	channel.SetMessageHandler(func(ctx context.Context, _ core.IncomingMessage) error {
		calls.Add(1)
		called <- struct{}{}
		sender := &recordingChannel{
			channelID: "wecom",
			sendErrors: []error{
				retryableChannelSendTestError{},
				retryableChannelSendTestError{},
				retryableChannelSendTestError{},
			},
		}
		return sendChannelAnswer(ctx, sender, core.OutgoingMessage{ChatID: "user-1", Text: "answer"})
	})

	const messageID = "message-completed"
	const dedupeKey = "account-completed:" + messageID
	response := httptest.NewRecorder()
	server.handleRequest(response, newWeComTextWebhookRequest(t, aesKey, "account-completed", messageID, "hello"))
	if response.Code != http.StatusOK {
		t.Fatalf("first callback status = %d, want 200", response.Code)
	}
	select {
	case <-called:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for the handler")
	}
	if !waitForWeComDedupeState(t, dedupeKey, false, true) {
		t.Fatal("completed turn must stay deduplicated after final delivery retries fail")
	}
	if !waitForWeComWorkSlots(t, 0) {
		t.Fatal("completed turn did not release its callback work slot")
	}

	response = httptest.NewRecorder()
	server.handleRequest(response, newWeComTextWebhookRequest(t, aesKey, "account-completed", messageID, "hello"))
	if response.Code != http.StatusOK {
		t.Fatalf("duplicate callback status = %d, want 200", response.Code)
	}
	select {
	case <-called:
		t.Fatal("duplicate callback reran a completed turn")
	default:
	}
	if calls.Load() != 1 {
		t.Fatalf("handler calls = %d, want 1", calls.Load())
	}
}

func TestWeComWebhookRequestsRetryWhenHandlerCapacityIsExhausted(t *testing.T) {
	resetWeComDedupeForTest(t)
	channel, aesKey := newWeComWebhookTestChannel(t, "account-full")
	server := &wecomWebhookServer{channels: map[string]*wecomChannel{"account-full": channel}}
	called := make(chan struct{}, 1)
	channel.SetMessageHandler(func(_ context.Context, _ core.IncomingMessage) error {
		called <- struct{}{}
		return nil
	})

	if len(weComWorkSlots) != 0 {
		t.Fatalf("callback work slots were not empty: %d", len(weComWorkSlots))
	}
	acquired := 0
	t.Cleanup(func() {
		for acquired > 0 {
			releaseWeComWork()
			acquired--
		}
	})
	for acquired < cap(weComWorkSlots) {
		if !tryAcquireWeComWork() {
			t.Fatalf("failed to fill callback work slot %d", acquired+1)
		}
		acquired++
	}

	const messageID = "message-full"
	response := httptest.NewRecorder()
	server.handleRequest(response, newWeComTextWebhookRequest(t, aesKey, "account-full", messageID, "hello"))
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("saturated callback status = %d, want 503", response.Code)
	}
	select {
	case <-called:
		t.Fatal("saturated callback ran the handler")
	default:
	}
	if inFlight, seen := weComDedupeState("account-full:" + messageID); inFlight || seen {
		t.Fatal("saturated callback must not record the message id")
	}
}

type retryableWeComTestError struct{}

func (retryableWeComTestError) Error() string   { return "retryable failure" }
func (retryableWeComTestError) Retryable() bool { return true }

func newWeComWebhookTestChannel(t *testing.T, accountID string) (*wecomChannel, []byte) {
	t.Helper()
	encodingAESKey, aesKey := testWeComAESKey()
	channel, err := newWeComChannel(wecomAccount{
		AccountID:      accountID,
		ConnectionType: "webhook",
		CorpID:         "corp-id",
		AgentID:        1000001,
		Secret:         "secret",
		Token:          "token",
		AESKey:         encodingAESKey,
	})
	if err != nil {
		t.Fatalf("newWeComChannel() error = %v", err)
	}
	return channel, aesKey
}

func newWeComTextWebhookRequest(t *testing.T, aesKey []byte, accountID, messageID, content string) *http.Request {
	t.Helper()
	plaintext, err := xml.Marshal(struct {
		XMLName      xml.Name `xml:"xml"`
		ToUserName   string   `xml:"ToUserName"`
		FromUserName string   `xml:"FromUserName"`
		CreateTime   int64    `xml:"CreateTime"`
		MsgType      string   `xml:"MsgType"`
		Content      string   `xml:"Content"`
		MsgID        string   `xml:"MsgId"`
	}{
		ToUserName:   "corp-id",
		FromUserName: "user-1",
		CreateTime:   123,
		MsgType:      "text",
		Content:      content,
		MsgID:        messageID,
	})
	if err != nil {
		t.Fatalf("marshal webhook message: %v", err)
	}
	encrypted := encryptWeComTestPayload(t, aesKey, plaintext, "corp-id")
	body, err := xml.Marshal(wecomEncryptedXML{Encrypt: encrypted})
	if err != nil {
		t.Fatalf("marshal encrypted XML: %v", err)
	}
	query := url.Values{
		"msg_signature": {testWeComSignature("token", "124", "nonce-2", encrypted)},
		"timestamp":     {"124"},
		"nonce":         {"nonce-2"},
	}
	return httptest.NewRequest(
		http.MethodPost,
		fmt.Sprintf("/wecom/%s/callback?%s", accountID, query.Encode()),
		bytes.NewReader(body),
	)
}

func waitForWeComDedupeState(t *testing.T, key string, wantInFlight, wantSeen bool) bool {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for {
		inFlight, seen := weComDedupeState(key)
		if inFlight == wantInFlight && seen == wantSeen {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func weComDedupeState(key string) (bool, bool) {
	weComSeenMessagesMu.Lock()
	_, inFlight := weComInFlightMessages[key]
	_, seen := weComSeenMessages[key]
	weComSeenMessagesMu.Unlock()
	return inFlight, seen
}

func waitForWeComWorkSlots(t *testing.T, want int) bool {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for {
		if len(weComWorkSlots) == want {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(5 * time.Millisecond)
	}
}

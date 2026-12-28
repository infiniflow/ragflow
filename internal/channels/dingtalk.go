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
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/open-dingtalk/dingtalk-stream-sdk-go/chatbot"
	"github.com/open-dingtalk/dingtalk-stream-sdk-go/client"
	"github.com/open-dingtalk/dingtalk-stream-sdk-go/payload"
	"github.com/open-dingtalk/dingtalk-stream-sdk-go/utils"
	"go.uber.org/zap"

	"ragflow/internal/channels/core"
	"ragflow/internal/common"
)

const (
	defaultDingTalkAPIBaseURL = "https://api.dingtalk.com"
	defaultDingTalkTimeout    = 30 * time.Second
	dingTalkMessageTTL        = time.Hour
	dingTalkQueueSize         = 64
	dingTalkWorkerIdle        = 5 * time.Minute
	dingTalkStreamTick        = 100 * time.Millisecond
	dingTalkTokenMargin       = 60 * time.Second
	dingTalkCardFailTimeout   = 10 * time.Second
	dingTalkStreamAttempts    = 3
	dingTalkStreamBackoff     = 300 * time.Millisecond
	dingTalkStreamCallLimit   = 10 * time.Second
)

// errDingTalkNothingStreamed reports that no text was available for a streamed card, so
// the caller still has to deliver the answer.
var errDingTalkNothingStreamed = errors.New("dingtalk: no streamed text to display")

type dingTalkAccount struct {
	AccountID        string
	ClientID         string
	ClientSecret     string
	APIBaseURL       string
	Timeout          time.Duration
	Stream           bool
	CardTemplateID   string
	StreamContentKey string
}

// dingTalkPeer remembers where a conversation lives so an AI card can be delivered to it.
type dingTalkPeer struct {
	chatType      string
	senderStaffID string
}

type dingTalkChannel struct {
	account dingTalkAccount

	mu              sync.Mutex
	ctx             context.Context
	cancel          context.CancelFunc
	handler         core.MessageHandler
	client          *http.Client
	stream          *client.StreamClient
	sessionWebhooks map[string]string
	peers           map[string]dingTalkPeer
	processed       map[string]time.Time
	inflight        map[string]time.Time
	workers         map[string]*dingTalkWorker
	retryAttempts   int
	tokenMu         sync.Mutex
	accessToken     string
	tokenExpiry     time.Time
}

type dingTalkWorker struct {
	queue chan dingTalkQueuedMessage
}

type dingTalkQueuedMessage struct {
	incoming core.IncomingMessage
	dedupKey string
}

// newDingTalkChannel creates a DingTalk stream channel backed by the official SDK.
func newDingTalkChannel(account dingTalkAccount) (*dingTalkChannel, error) {
	if account.APIBaseURL == "" {
		account.APIBaseURL = defaultDingTalkAPIBaseURL
	}
	if account.Timeout <= 0 {
		account.Timeout = defaultDingTalkTimeout
	}
	if account.StreamContentKey == "" {
		account.StreamContentKey = "content"
	}
	proxyURL, err := dingTalkSafeProxyURL()
	if err != nil {
		return nil, err
	}
	ch := &dingTalkChannel{
		account:         account,
		client:          newSafeChannelHTTPClient(account.Timeout, channelURLPolicy{exactHosts: []string{"oapi.dingtalk.com", "api.dingtalk.com"}}),
		sessionWebhooks: map[string]string{},
		peers:           map[string]dingTalkPeer{},
		processed:       map[string]time.Time{},
		inflight:        map[string]time.Time{},
		workers:         map[string]*dingTalkWorker{},
	}
	ch.stream = client.NewStreamClient(
		client.WithAppCredential(client.NewAppCredentialConfig(account.ClientID, account.ClientSecret)),
		client.WithProxy(proxyURL),
		client.WithAutoReconnect(false),
	)
	ch.stream.RegisterChatBotCallbackRouter(ch.handleBotCallback)
	return ch, nil
}

// newDingTalkChannelFromConfig builds a DingTalk channel from chat_channel.config.credential.
func newDingTalkChannelFromConfig(accountID string, cfg map[string]any) (*dingTalkChannel, error) {
	clientID := firstString(cfg, "client_id", "clientId")
	clientSecret := firstString(cfg, "client_secret", "clientSecret")
	if clientID == "" || clientSecret == "" {
		return nil, fmt.Errorf("dingtalk account %q is missing client_id or client_secret", accountID)
	}

	timeout := defaultDingTalkTimeout
	if raw, ok := cfg["timeout_secs"]; ok {
		if parsed := dingTalkDurationSeconds(raw); parsed > 0 {
			timeout = parsed
		}
	}

	return newDingTalkChannel(dingTalkAccount{
		AccountID:        accountID,
		ClientID:         clientID,
		ClientSecret:     clientSecret,
		APIBaseURL:       firstString(cfg, "api_base_url", "api_url"),
		Timeout:          timeout,
		Stream:           cfg["stream"] == true,
		CardTemplateID:   firstString(cfg, "card_template_id"),
		StreamContentKey: firstString(cfg, "stream_content_key"),
	})
}

// ChannelID returns the platform identifier used by the chat-channel runtime.
func (c *dingTalkChannel) ChannelID() string {
	return "dingtalk"
}

// AccountID returns the chat_channel.id bound to this DingTalk runtime instance.
func (c *dingTalkChannel) AccountID() string {
	return c.account.AccountID
}

// SetMessageHandler installs the RAGFlow bridge invoked for inbound DingTalk messages.
func (c *dingTalkChannel) SetMessageHandler(handler core.MessageHandler) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.handler = handler
}

// Start begins the DingTalk official stream client.
func (c *dingTalkChannel) Start(ctx context.Context) error {
	c.mu.Lock()
	if c.cancel != nil {
		c.mu.Unlock()
		return nil
	}
	runCtx, cancel := context.WithCancel(ctx)
	c.ctx = runCtx
	c.cancel = cancel
	c.mu.Unlock()

	go c.run(runCtx)
	return nil
}

// Stop cancels the DingTalk stream client and clears transient runtime state.
func (c *dingTalkChannel) Stop(ctx context.Context) error {
	c.mu.Lock()
	cancel := c.cancel
	c.cancel = nil
	c.ctx = nil
	c.sessionWebhooks = map[string]string{}
	c.peers = map[string]dingTalkPeer{}
	c.processed = map[string]time.Time{}
	c.inflight = map[string]time.Time{}
	c.workers = map[string]*dingTalkWorker{}
	c.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	return nil
}

// Send posts an outgoing RAGFlow answer to DingTalk through the cached sessionWebhook.
func (c *dingTalkChannel) Send(ctx context.Context, msg core.OutgoingMessage) error {
	if strings.TrimSpace(msg.ChatID) == "" {
		return errors.New("chat_id is required")
	}
	if strings.TrimSpace(msg.Text) == "" {
		return nil
	}

	c.mu.Lock()
	sessionWebhook := c.sessionWebhooks[msg.ChatID]
	c.mu.Unlock()
	if strings.TrimSpace(sessionWebhook) == "" {
		common.Warn("dingtalk: no sessionWebhook cached, dropping reply", zap.String("account_id", c.account.AccountID), zap.String("chat_id", msg.ChatID))
		return nil
	}

	p := map[string]any{
		"msgtype": "markdown",
		"markdown": map[string]string{
			"title": "RAGFlow",
			"text":  msg.Text,
		},
	}
	return redactURLError(c.postWebhook(ctx, sessionWebhook, p))
}

// run reconnects the DingTalk stream until the channel stops.
func (c *dingTalkChannel) run(ctx context.Context) {
	defer func() {
		var runCancel context.CancelFunc
		c.mu.Lock()
		if c.ctx == ctx {
			runCancel = c.cancel
		}
		c.mu.Unlock()
		if runCancel != nil {
			runCancel()
		}

		c.mu.Lock()
		if c.ctx == ctx {
			c.cancel = nil
			c.ctx = nil
		}
		c.mu.Unlock()
	}()
	if c.stream == nil {
		common.Warn("dingtalk: stream client is not initialized", zap.String("account_id", c.account.AccountID))
		return
	}
	c.mu.Lock()
	c.retryAttempts = 0
	c.mu.Unlock()
	for ctx.Err() == nil {
		err := c.runStreamSession(ctx)
		if ctx.Err() != nil {
			return
		}
		c.mu.Lock()
		c.retryAttempts++
		delay := channelRetryDelay(c.retryAttempts)
		c.mu.Unlock()
		if err != nil {
			common.Error("dingtalk: stream client exited", redactURLError(err), zap.String("account_id", c.account.AccountID), zap.Duration("retry_delay", delay))
		}
		if !waitForContext(ctx, delay) {
			return
		}
	}
}

// runStreamSession uses the SDK's endpoint and frame handlers while owning the
// connection lifecycle so its detached fixed-delay reconnect loop is never used.
func (c *dingTalkChannel) runStreamSession(ctx context.Context) error {
	endpoint, err := c.stream.GetConnectionEndpoint(ctx)
	if err != nil {
		return err
	}
	gatewayURL, err := url.Parse(endpoint.Endpoint)
	if err != nil {
		return err
	}
	query := gatewayURL.Query()
	query.Set("ticket", endpoint.Ticket)
	gatewayURL.RawQuery = query.Encode()
	conn, _, err := dialSafeChannelWebSocket(ctx, gatewayURL.String(), nil, c.account.Timeout, channelURLPolicy{exactHosts: []string{"wss-open-connection.dingtalk.com"}})
	if err != nil {
		return err
	}
	defer conn.Close()
	c.mu.Lock()
	c.retryAttempts = 0
	c.mu.Unlock()
	sessionCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		<-sessionCtx.Done()
		_ = conn.Close()
	}()
	conn.SetPongHandler(func(string) error {
		return conn.SetReadDeadline(time.Now().Add(2 * time.Minute))
	})
	go func() {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-sessionCtx.Done():
				return
			case <-ticker.C:
				if err := conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(10*time.Second)); err != nil {
					_ = conn.Close()
					return
				}
			}
		}
	}()
	for ctx.Err() == nil {
		if err := conn.SetReadDeadline(time.Now().Add(2 * time.Minute)); err != nil {
			return err
		}
		_, data, err := conn.ReadMessage()
		if err != nil {
			return err
		}
		frame, err := payload.DecodeDataFrame(data)
		if err != nil {
			common.Warn("dingtalk: invalid stream frame", zap.String("account_id", c.account.AccountID), zap.Error(err))
			continue
		}
		if frame.Type == utils.SubscriptionTypeKSystem && frame.GetTopic() == "disconnect" {
			return errors.New("stream requested reconnect")
		}
		handler, err := c.stream.GetHandler(frame.Type, frame.GetTopic())
		var response *payload.DataFrameResponse
		if err != nil || handler == nil {
			response = payload.NewDataFrameResponse(payload.DataFrameResponseStatusCodeKHandlerNotFound)
		} else {
			response, err = handler(ctx, frame)
			if err != nil && response == nil {
				response = payload.NewErrorDataFrameResponse(err)
			}
		}
		if response == nil {
			response = payload.NewSuccessDataFrameResponse()
		}
		if response.GetHeader(payload.DataFrameHeaderKMessageId) == "" {
			response.SetHeader(payload.DataFrameHeaderKMessageId, frame.GetMessageId())
		}
		if response.GetHeader(payload.DataFrameHeaderKContentType) == "" {
			response.SetHeader(payload.DataFrameHeaderKContentType, payload.DataFrameContentTypeKJson)
		}
		if err := conn.SetWriteDeadline(time.Now().Add(c.account.Timeout)); err != nil {
			return err
		}
		if err := conn.WriteJSON(response); err != nil {
			return err
		}
	}
	return ctx.Err()
}

// handleBotCallback receives DingTalk bot messages from the official stream SDK.
func (c *dingTalkChannel) handleBotCallback(ctx context.Context, data *chatbot.BotCallbackDataModel) ([]byte, error) {
	c.mu.Lock()
	runCtx := c.ctx
	c.mu.Unlock()
	if runCtx != nil {
		ctx = runCtx
	} else if ctx == nil {
		ctx = context.Background()
	}
	incoming, dedupKey, ok := c.normalizeBotMessage(data)
	if !ok {
		return []byte(`{"response":{}}`), nil
	}
	if dedupKey != "" && !c.beginMessage(dedupKey) {
		common.Info("dingtalk: skipping duplicate message", zap.String("account_id", c.account.AccountID), zap.String("dedup_key", dedupKey))
		return []byte(`{"response":{}}`), nil
	}
	if !c.enqueueIncoming(ctx, dingTalkQueuedMessage{incoming: incoming, dedupKey: dedupKey}) && dedupKey != "" {
		c.cancelInflight(dedupKey)
	}
	return []byte(`{"response":{}}`), nil
}

// normalizeBotMessage converts DingTalk SDK bot callback data to the chat-channel message model.
func (c *dingTalkChannel) normalizeBotMessage(data *chatbot.BotCallbackDataModel) (core.IncomingMessage, string, bool) {
	if data == nil {
		return core.IncomingMessage{}, "", false
	}
	chatID := common.FirstNonEmpty(data.ConversationId)
	senderID := common.FirstNonEmpty(data.SenderId, data.SenderStaffId)
	text := strings.TrimSpace(data.Text.Content)
	if text == "" {
		text = dingTalkExtractText(data.Content)
	}
	if data.SessionWebhook != "" && chatID != "" {
		c.saveSessionWebhook(chatID, data.SessionWebhook)
	}
	if chatID != "" {
		c.savePeer(chatID, data.ConversationType, data.SenderStaffId)
	}
	if text == "" || chatID == "" || senderID == "" {
		return core.IncomingMessage{}, "", false
	}

	raw := map[string]any{}
	if encoded, err := json.Marshal(data); err == nil {
		_ = json.Unmarshal(encoded, &raw)
	}
	dedupKey := dingTalkBotDedupKey(data, text)
	return core.IncomingMessage{
		Channel:   c.ChannelID(),
		AccountID: c.account.AccountID,
		ChatID:    chatID,
		ChatType:  data.ConversationType,
		MessageID: common.FirstNonEmpty(data.MsgId, dedupKey),
		SenderID:  senderID,
		Text:      text,
		Raw:       raw,
	}, dedupKey, true
}

// enqueueIncoming schedules DingTalk message handling and marks duplicates as processed after handling.
func (c *dingTalkChannel) enqueueIncoming(ctx context.Context, item dingTalkQueuedMessage) bool {
	if ctx.Err() != nil {
		return false
	}

	var worker *dingTalkWorker
	startWorker := false
	queueFull := false

	c.mu.Lock()
	if c.workers == nil {
		c.workers = map[string]*dingTalkWorker{}
	}
	worker = c.workers[item.incoming.ChatID]
	if worker == nil {
		worker = &dingTalkWorker{queue: make(chan dingTalkQueuedMessage, dingTalkQueueSize)}
		c.workers[item.incoming.ChatID] = worker
		startWorker = true
	}
	select {
	case worker.queue <- item:
		c.mu.Unlock()
		if startWorker {
			go c.runWorker(ctx, item.incoming.ChatID, worker)
		}
		return true
	case <-ctx.Done():
		c.mu.Unlock()
	default:
		queueFull = true
		c.mu.Unlock()
	}
	if startWorker {
		go c.runWorker(ctx, item.incoming.ChatID, worker)
	}
	if queueFull {
		common.Warn("dingtalk: dropping message, queue is full", zap.String("account_id", c.account.AccountID), zap.String("message_id", item.incoming.MessageID), zap.String("chat_id", item.incoming.ChatID))
	}
	return false
}

// runWorker processes one DingTalk chat's inbound messages sequentially.
func (c *dingTalkChannel) runWorker(ctx context.Context, chatID string, worker *dingTalkWorker) {
	idle := time.NewTimer(dingTalkWorkerIdle)
	defer idle.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case item := <-worker.queue:
			if ctx.Err() != nil {
				return
			}
			c.handleIncoming(ctx, item.incoming)
			if item.dedupKey != "" {
				c.finishMessage(item.dedupKey)
			}
			resetTimer(idle, dingTalkWorkerIdle)
		case <-idle.C:
			if c.retireWorker(chatID, worker) {
				return
			}
			resetTimer(idle, dingTalkWorkerIdle)
		}
	}
}

// retireWorker removes an idle DingTalk chat worker only while it is current and empty.
func (c *dingTalkChannel) retireWorker(chatID string, worker *dingTalkWorker) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	current := c.workers[chatID]
	if current != worker {
		return true
	}
	if len(worker.queue) > 0 {
		return false
	}
	delete(c.workers, chatID)
	return true
}

// handleIncoming invokes the installed RAGFlow bridge for one queued DingTalk message.
func (c *dingTalkChannel) handleIncoming(ctx context.Context, incoming core.IncomingMessage) {
	c.mu.Lock()
	handler := c.handler
	c.mu.Unlock()
	if handler == nil {
		return
	}
	if err := handler(ctx, incoming); err != nil {
		common.Error("dingtalk: message handler error", err, zap.String("account_id", c.account.AccountID))
	}
}

// beginMessage marks a DingTalk message as in-flight if it is not a processed duplicate.
func (c *dingTalkChannel) beginMessage(dedupKey string) bool {
	now := time.Now()
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pruneMessageCacheLocked(now)
	if _, ok := c.processed[dedupKey]; ok {
		return false
	}
	if _, ok := c.inflight[dedupKey]; ok {
		return false
	}
	c.inflight[dedupKey] = now
	return true
}

// finishMessage moves a DingTalk message from in-flight to processed after handling.
func (c *dingTalkChannel) finishMessage(dedupKey string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.inflight, dedupKey)
	c.processed[dedupKey] = time.Now()
}

// cancelInflight removes an in-flight duplicate key when enqueue fails.
func (c *dingTalkChannel) cancelInflight(dedupKey string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.inflight, dedupKey)
}

// pruneMessageCacheLocked removes expired duplicate-tracking entries while c.mu is held.
func (c *dingTalkChannel) pruneMessageCacheLocked(now time.Time) {
	cutoff := now.Add(-dingTalkMessageTTL)
	for key, ts := range c.processed {
		if ts.Before(cutoff) {
			delete(c.processed, key)
		}
	}
	for key, ts := range c.inflight {
		if ts.Before(cutoff) {
			delete(c.inflight, key)
		}
	}
}

// saveSessionWebhook caches the DingTalk reply webhook for one conversation.
func (c *dingTalkChannel) saveSessionWebhook(chatID, sessionWebhook string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sessionWebhooks[chatID] = sessionWebhook
}

// savePeer caches where a conversation lives so streamed cards can be delivered to it.
func (c *dingTalkChannel) savePeer(chatID, chatType, senderStaffID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.peers[chatID] = dingTalkPeer{chatType: chatType, senderStaffID: senderStaffID}
}

// chatPeer returns the cached delivery target of one conversation.
func (c *dingTalkChannel) chatPeer(chatID string) dingTalkPeer {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.peers[chatID]
}

// StreamEnabled reports whether this account asked for streamed card replies. Streaming
// needs the AI card template that carries the streaming markdown variable.
func (c *dingTalkChannel) StreamEnabled() bool {
	return c.account.Stream && c.account.CardTemplateID != ""
}

// SendStream replies with an AI card: the card is created on the first text, the answer is
// appended to its streaming variable, and the last update closes the card.
func (c *dingTalkChannel) SendStream(ctx context.Context, msg core.OutgoingMessage, text <-chan string) error {
	if strings.TrimSpace(msg.ChatID) == "" {
		return errors.New("chat_id is required")
	}

	var first string
	select {
	case <-ctx.Done():
		return ctx.Err()
	case value, open := <-text:
		if !open || strings.TrimSpace(value) == "" {
			return errDingTalkNothingStreamed
		}
		first = value
	}

	outTrackID, err := c.createAICard(ctx, msg.ChatID)
	if err != nil {
		return err
	}

	latest, sent := first, ""
	// The card is visible from here on, so a broken stream marks it as failed instead of
	// leaving it in the processing state.
	fail := func(err error) error {
		c.markCardFailed(ctx, outTrackID, sent)
		return err
	}
	ticker := time.NewTicker(dingTalkStreamTick)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return fail(ctx.Err())
		case value, open := <-text:
			if !open {
				// A closed channel returns immediately forever, so stop selecting on it and
				// let the ticker drain what is still unsent.
				text = nil
				continue
			}
			latest = value
		case <-ticker.C:
			if sent != latest {
				delta, replace := dingTalkStreamDelta(sent, latest)
				if err := c.pushCardDelta(ctx, outTrackID, delta, replace, false); err != nil {
					return fail(err)
				}
				sent = latest
				continue
			}
			if text == nil {
				if err := c.pushCardDelta(ctx, outTrackID, "", false, true); err != nil {
					return fail(err)
				}
				return nil
			}
		}
	}
}

// markCardFailed switches the AI card to its failed state. The card keeps whatever it
// already showed; only the flow status moves to failed, which the platform requires the
// application to set.
func (c *dingTalkChannel) markCardFailed(ctx context.Context, outTrackID, content string) {
	failCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), dingTalkCardFailTimeout)
	defer cancel()
	token, err := c.openAPIToken(failCtx)
	if err != nil {
		common.Error("dingtalk: failed card could not get an access token", err, zap.String("account_id", c.account.AccountID), zap.String("card_id", outTrackID))
		return
	}
	body := map[string]any{
		"outTrackId": outTrackID,
		"cardData": map[string]any{"cardParamMap": map[string]any{
			"flowStatus":               "5",
			c.account.StreamContentKey: content,
		}},
		"cardUpdateOptions": map[string]any{"updateCardDataByKey": true},
	}
	if err := c.doOpenAPI(failCtx, http.MethodPut, "/v1.0/card/instances", token, body, nil); err != nil {
		common.Error("dingtalk: marking the card as failed failed", err, zap.String("account_id", c.account.AccountID), zap.String("card_id", outTrackID))
	}
}

// dingTalkStreamDelta returns the text the card still needs and whether it replaces the
// card content. A rewritten answer has to replace: the streaming API appends whenever
// isFull is false, which would leave the stale answer in front of the new one.
func dingTalkStreamDelta(shown, target string) (string, bool) {
	if strings.HasPrefix(target, shown) {
		return target[len(shown):], false
	}
	return target, true
}

// createAICard delivers an empty AI card to the conversation and returns its instance id.
func (c *dingTalkChannel) createAICard(ctx context.Context, chatID string) (string, error) {
	peer := c.chatPeer(chatID)
	outTrackID := "ragflow_" + common.GenerateToken()
	body := map[string]any{
		"cardTemplateId": c.account.CardTemplateID,
		"outTrackId":     outTrackID,
		"cardData": map[string]any{"cardParamMap": map[string]any{
			"flowStatus":               "1",
			c.account.StreamContentKey: "",
		}},
		"callbackType":          "STREAM",
		"imGroupOpenSpaceModel": map[string]any{"supportForward": true},
		"imRobotOpenSpaceModel": map[string]any{"supportForward": true},
	}
	if peer.chatType == "2" {
		body["openSpaceId"] = "dtv1.card//IM_GROUP." + chatID
		body["imGroupOpenDeliverModel"] = map[string]any{"robotCode": c.account.ClientID}
	} else {
		if peer.senderStaffID == "" {
			return "", errors.New("dingtalk stream card needs the sender staff id of a one-to-one chat")
		}
		body["openSpaceId"] = "dtv1.card//IM_ROBOT." + peer.senderStaffID
		body["imRobotOpenDeliverModel"] = map[string]any{"spaceType": "IM_ROBOT"}
	}
	token, err := c.openAPIToken(ctx)
	if err != nil {
		return "", err
	}
	if err := c.doOpenAPI(ctx, http.MethodPost, "/v1.0/card/instances/createAndDeliver", token, body, nil); err != nil {
		return "", err
	}
	return outTrackID, nil
}

// pushCardDelta writes content to the card's streaming variable: replace decides between a
// full rewrite and an append, finalize closes the stream. Every push is one request, so a
// transient failure is retried with the same idempotency id instead of failing the reply.
func (c *dingTalkChannel) pushCardDelta(ctx context.Context, outTrackID, content string, replace, finalize bool) error {
	guid := common.GenerateToken()
	return retryChannelCall(ctx, dingTalkStreamAttempts, dingTalkStreamCallLimit, dingTalkStreamBackoff, func(callCtx context.Context) error {
		token, err := c.openAPIToken(callCtx)
		if err != nil {
			return err
		}
		return c.doOpenAPI(callCtx, http.MethodPut, "/v1.0/card/streaming", token, map[string]any{
			"outTrackId": outTrackID,
			"guid":       guid,
			"key":        c.account.StreamContentKey,
			"content":    content,
			"isFull":     replace,
			"isFinalize": finalize,
			"isError":    false,
		}, nil)
	})
}

// openAPIToken returns a cached DingTalk open API access token.
func (c *dingTalkChannel) openAPIToken(ctx context.Context) (string, error) {
	c.tokenMu.Lock()
	defer c.tokenMu.Unlock()
	if c.accessToken != "" && time.Now().Before(c.tokenExpiry) {
		return c.accessToken, nil
	}
	var response struct {
		AccessToken string `json:"accessToken"`
		ExpireIn    int64  `json:"expireIn"`
	}
	if err := c.doOpenAPI(ctx, http.MethodPost, "/v1.0/oauth2/accessToken", "", map[string]any{
		"appKey":    c.account.ClientID,
		"appSecret": c.account.ClientSecret,
	}, &response); err != nil {
		return "", err
	}
	if response.AccessToken == "" {
		return "", errors.New("dingtalk open api returned no access token")
	}
	expiry := time.Duration(response.ExpireIn) * time.Second
	if expiry <= 0 {
		expiry = time.Hour
	}
	c.accessToken = response.AccessToken
	c.tokenExpiry = time.Now().Add(expiry - dingTalkTokenMargin)
	return c.accessToken, nil
}

// doOpenAPI calls the DingTalk open API and reports the platform error payload.
func (c *dingTalkChannel) doOpenAPI(ctx context.Context, method, path, token string, body map[string]any, out any) error {
	payload, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(c.account.APIBaseURL, "/")+path, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("x-acs-dingtalk-access-token", token)
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1024*1024))
	if resp.StatusCode >= 400 {
		return fmt.Errorf("dingtalk open api %s status: %d, response: %s", path, resp.StatusCode, string(data))
	}
	var envelope struct {
		Success *bool  `json:"success"`
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	_ = json.Unmarshal(data, &envelope)
	if envelope.Success != nil && !*envelope.Success {
		return fmt.Errorf("dingtalk open api %s failed: code=%s message=%s", path, envelope.Code, envelope.Message)
	}
	if out != nil {
		return json.Unmarshal(data, out)
	}
	return nil
}

// postWebhook posts a Markdown reply payload to a DingTalk sessionWebhook.
func (c *dingTalkChannel) postWebhook(ctx context.Context, sessionWebhook string, payload map[string]any) error {
	body, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, sessionWebhook, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 1024*1024))
	if resp.StatusCode >= 400 {
		return fmt.Errorf("dingtalk reply status: %d, response: %s", resp.StatusCode, string(respBody))
	}
	return nil
}

// dingTalkExtractText extracts user text from DingTalk message payload variants.
func dingTalkExtractText(data any) string {
	dataMap := dingTalkMap(data)
	text := dataMap["text"]
	if textMap := dingTalkMap(text); len(textMap) > 0 {
		if content := dingTalkString(textMap["content"]); content != "" {
			return content
		}
	}
	if content := dingTalkString(text); content != "" {
		return content
	}
	// Existing content shapes keep precedence over the new top-level
	// richText/recognition fields, so a payload carrying both still
	// resolves the way it did before richText support.
	content := dataMap["content"]
	if contentMap := dingTalkMap(content); len(contentMap) > 0 {
		for _, key := range []string{"text", "content", "recognition"} {
			if value := dingTalkString(contentMap[key]); strings.TrimSpace(value) != "" {
				return value
			}
		}
	}
	if value, ok := content.(string); ok && strings.TrimSpace(value) != "" {
		return value
	}
	if richText := dingTalkRichText(dataMap["richText"]); richText != "" {
		return richText
	}
	if recognition := dingTalkString(dataMap["recognition"]); recognition != "" {
		return recognition
	}
	if contentMap := dingTalkMap(content); len(contentMap) > 0 {
		if richText := dingTalkRichText(contentMap["richText"]); richText != "" {
			return richText
		}
		return ""
	}
	return dingTalkString(content)
}

// dingTalkRichText joins the text segments of a DingTalk richText payload,
// e.g. [{"text": "hello "}, {"text": "world"}] from a formatted message.
func dingTalkRichText(value any) string {
	items, ok := value.([]any)
	if !ok {
		return ""
	}
	var builder strings.Builder
	for _, item := range items {
		if segment, ok := dingTalkMap(item)["text"].(string); ok {
			builder.WriteString(segment)
		}
	}
	return strings.TrimSpace(builder.String())
}

// dingTalkBotDedupKey builds a stable duplicate key for a DingTalk bot callback payload.
func dingTalkBotDedupKey(data *chatbot.BotCallbackDataModel, text string) string {
	if data == nil {
		return ""
	}
	if data.MsgId != "" {
		return "msg:" + data.MsgId
	}
	if data.ConversationId != "" && common.FirstNonEmpty(data.SenderId, data.SenderStaffId) != "" && strings.TrimSpace(text) != "" {
		sum := sha1.Sum([]byte(text))
		eventTS := ""
		if data.CreateAt > 0 {
			eventTS = ":" + strconv.FormatInt(data.CreateAt, 10)
		}
		return fmt.Sprintf("fallback:%s:%s%s:%s", data.ConversationId, common.FirstNonEmpty(data.SenderId, data.SenderStaffId), eventTS, hex.EncodeToString(sum[:])[:16])
	}
	return ""
}

// dingTalkDurationSeconds converts a config value measured in seconds to a duration.
func dingTalkDurationSeconds(value any) time.Duration {
	switch v := value.(type) {
	case int:
		return time.Duration(v) * time.Second
	case int64:
		return time.Duration(v) * time.Second
	case float64:
		return time.Duration(v) * time.Second
	case json.Number:
		n, err := v.Int64()
		if err != nil {
			return 0
		}
		return time.Duration(n) * time.Second
	case string:
		n, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil {
			return 0
		}
		return time.Duration(n) * time.Second
	default:
		return 0
	}
}

// dingTalkString converts common JSON values to strings.
func dingTalkString(value any) string {
	text := strings.TrimSpace(fmt.Sprint(value))
	if text == "" || text == "<nil>" {
		return ""
	}
	return text
}

// dingTalkMap returns value as a string-keyed map when possible.
func dingTalkMap(value any) map[string]any {
	if out, ok := value.(map[string]any); ok {
		return out
	}
	return map[string]any{}
}

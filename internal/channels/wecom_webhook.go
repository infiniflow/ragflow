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
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"go.uber.org/zap"

	"ragflow/internal/common"
)

const (
	weComWebhookBodyLimit       = 1024 * 1024
	weComWebhookShutdownTimeout = 5 * time.Second
	weComPKCS7BlockSize         = 32
)

type wecomCrypto struct {
	token     string
	aesKey    []byte
	receiveID string
}

type wecomEncryptedXML struct {
	Encrypt string `xml:"Encrypt"`
}

type wecomXMLMessage struct {
	ToUserName   string `xml:"ToUserName"`
	FromUserName string `xml:"FromUserName"`
	CreateTime   int64  `xml:"CreateTime"`
	MsgType      string `xml:"MsgType"`
	Content      string `xml:"Content"`
	MsgID        string `xml:"MsgId"`
}

type wecomWebhookServerKey struct {
	host string
	port int
}

type wecomWebhookServer struct {
	key      wecomWebhookServerKey
	server   *http.Server
	listener net.Listener

	mu       sync.RWMutex
	channels map[string]*wecomChannel
	refs     int
}

var sharedWeComWebhookServers = struct {
	sync.Mutex
	servers map[wecomWebhookServerKey]*wecomWebhookServer
}{
	servers: map[wecomWebhookServerKey]*wecomWebhookServer{},
}

func newWeComCrypto(token, encodingAESKey, receiveID string) (*wecomCrypto, error) {
	if len(encodingAESKey) != 43 {
		return nil, fmt.Errorf("WeCom EncodingAESKey must be 43 characters, got %d", len(encodingAESKey))
	}
	aesKey, err := base64.StdEncoding.DecodeString(encodingAESKey + "=")
	if err != nil {
		return nil, fmt.Errorf("decode WeCom EncodingAESKey: %w", err)
	}
	if len(aesKey) != 32 {
		return nil, fmt.Errorf("decoded WeCom AES key must be 32 bytes, got %d", len(aesKey))
	}
	return &wecomCrypto{
		token:     token,
		aesKey:    aesKey,
		receiveID: receiveID,
	}, nil
}

func (c *wecomCrypto) decrypt(signature, timestamp, nonce, encrypted string) ([]byte, error) {
	if signature == "" || timestamp == "" || nonce == "" || encrypted == "" {
		return nil, errors.New("missing WeCom signature parameters")
	}
	if !c.hasValidSignature(signature, timestamp, nonce, encrypted) {
		return nil, errors.New("invalid WeCom message signature")
	}
	ciphertext, err := base64.StdEncoding.DecodeString(encrypted)
	if err != nil {
		return nil, fmt.Errorf("decode WeCom ciphertext: %w", err)
	}
	block, err := aes.NewCipher(c.aesKey)
	if err != nil {
		return nil, err
	}
	if len(ciphertext) == 0 || len(ciphertext)%block.BlockSize() != 0 {
		return nil, errors.New("invalid WeCom ciphertext length")
	}
	plaintext := make([]byte, len(ciphertext))
	cipher.NewCBCDecrypter(block, c.aesKey[:block.BlockSize()]).CryptBlocks(plaintext, ciphertext)
	plaintext, err = removeWeComPKCS7Padding(plaintext)
	if err != nil {
		return nil, err
	}
	if len(plaintext) < 20 {
		return nil, errors.New("invalid WeCom decrypted payload")
	}
	messageLength := int(binary.BigEndian.Uint32(plaintext[16:20]))
	messageEnd := 20 + messageLength
	if messageLength < 0 || messageEnd > len(plaintext) {
		return nil, errors.New("invalid WeCom decrypted message length")
	}
	if receiveID := string(plaintext[messageEnd:]); c.receiveID != "" && receiveID != c.receiveID {
		return nil, fmt.Errorf("WeCom receive ID mismatch: got %q", receiveID)
	}
	return plaintext[20:messageEnd], nil
}

func (c *wecomCrypto) hasValidSignature(signature, timestamp, nonce, encrypted string) bool {
	parts := []string{c.token, timestamp, nonce, encrypted}
	sort.Strings(parts)
	hash := sha1.Sum([]byte(strings.Join(parts, "")))
	expected := hex.EncodeToString(hash[:])
	return subtle.ConstantTimeCompare([]byte(strings.ToLower(signature)), []byte(expected)) == 1
}

func removeWeComPKCS7Padding(payload []byte) ([]byte, error) {
	if len(payload) == 0 {
		return nil, errors.New("empty WeCom padded payload")
	}
	padding := int(payload[len(payload)-1])
	if padding < 1 || padding > weComPKCS7BlockSize || padding > len(payload) {
		return nil, errors.New("invalid WeCom PKCS#7 padding")
	}
	for _, value := range payload[len(payload)-padding:] {
		if int(value) != padding {
			return nil, errors.New("invalid WeCom PKCS#7 padding bytes")
		}
	}
	return payload[:len(payload)-padding], nil
}

func acquireWeComWebhookServer(channel *wecomChannel) (*wecomWebhookServer, error) {
	key := wecomWebhookServerKey{
		host: channel.account.WebhookHost,
		port: channel.account.WebhookPort,
	}
	sharedWeComWebhookServers.Lock()
	defer sharedWeComWebhookServers.Unlock()

	if server := sharedWeComWebhookServers.servers[key]; server != nil {
		server.mu.Lock()
		server.channels[channel.account.AccountID] = channel
		server.refs++
		server.mu.Unlock()
		return server, nil
	}

	listener, err := net.Listen("tcp", net.JoinHostPort(key.host, strconv.Itoa(key.port)))
	if err != nil {
		return nil, fmt.Errorf("start WeCom webhook listener: %w", err)
	}
	server := &wecomWebhookServer{
		key:      key,
		listener: listener,
		channels: map[string]*wecomChannel{
			channel.account.AccountID: channel,
		},
		refs: 1,
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/wecom/", server.handleRequest)
	server.server = &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}
	sharedWeComWebhookServers.servers[key] = server

	go func() {
		if err := server.server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			common.Error("wecom: webhook server stopped", err, zap.String("addr", listener.Addr().String()))
		}
	}()
	common.Info("wecom: webhook listening", zap.String("addr", listener.Addr().String()))
	return server, nil
}

func releaseWeComWebhookServer(ctx context.Context, server *wecomWebhookServer, accountID string) error {
	sharedWeComWebhookServers.Lock()
	server.mu.Lock()
	delete(server.channels, accountID)
	if server.refs > 0 {
		server.refs--
	}
	remaining := server.refs
	server.mu.Unlock()
	if remaining > 0 {
		sharedWeComWebhookServers.Unlock()
		return nil
	}
	if sharedWeComWebhookServers.servers[server.key] == server {
		delete(sharedWeComWebhookServers.servers, server.key)
	}
	sharedWeComWebhookServers.Unlock()

	shutdownCtx, cancel := context.WithTimeout(ctx, weComWebhookShutdownTimeout)
	defer cancel()
	return server.server.Shutdown(shutdownCtx)
}

func (s *wecomWebhookServer) handleRequest(w http.ResponseWriter, r *http.Request) {
	accountID, ok := weComAccountIDFromPath(r.URL.Path)
	if !ok {
		http.NotFound(w, r)
		return
	}
	s.mu.RLock()
	channel := s.channels[accountID]
	s.mu.RUnlock()
	if channel == nil {
		http.Error(w, "unknown account", http.StatusNotFound)
		return
	}

	query := r.URL.Query()
	signature := query.Get("msg_signature")
	timestamp := query.Get("timestamp")
	nonce := query.Get("nonce")
	if r.Method == http.MethodGet {
		plaintext, err := channel.crypto.decrypt(signature, timestamp, nonce, query.Get("echostr"))
		if err != nil {
			http.Error(w, "bad signature", http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write(plaintext)
		return
	}
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	body, err := io.ReadAll(io.LimitReader(r.Body, weComWebhookBodyLimit))
	if err != nil {
		common.Warn("wecom: failed to read request body", zap.String("account_id", accountID), zap.Error(err))
		w.WriteHeader(http.StatusOK)
		return
	}
	var envelope wecomEncryptedXML
	if err := xml.Unmarshal(body, &envelope); err != nil || strings.TrimSpace(envelope.Encrypt) == "" {
		common.Warn("wecom: invalid encrypted message", zap.String("account_id", accountID), zap.Error(err))
		w.WriteHeader(http.StatusOK)
		return
	}
	plaintext, err := channel.crypto.decrypt(signature, timestamp, nonce, envelope.Encrypt)
	if err != nil {
		http.Error(w, "bad signature", http.StatusForbidden)
		return
	}
	var message wecomXMLMessage
	if err := xml.Unmarshal(plaintext, &message); err != nil {
		common.Warn("wecom: failed to parse decrypted message", zap.String("account_id", accountID), zap.Error(err))
		w.WriteHeader(http.StatusOK)
		return
	}
	if message.MsgType == "text" && message.FromUserName != "" {
		if !tryAcquireWeComWork() {
			// Acknowledging a message we cannot schedule would drop it: there
			// is no retry once WeCom sees 200. Ask WeCom to deliver it again.
			common.Warn("wecom: handler capacity exhausted; requesting retry", zap.String("account_id", accountID), zap.String("message_id", message.MsgID))
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		switch weComReserveMessage(accountID, message.MsgID) {
		case weComMessageInFlight:
			releaseWeComWork()
			common.Info("wecom: callback already in flight; requesting retry", zap.String("account_id", accountID), zap.String("message_id", message.MsgID))
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		case weComMessageProcessed:
			releaseWeComWork()
			common.Info("wecom: skipping processed duplicate callback", zap.String("account_id", accountID), zap.String("message_id", message.MsgID))
		default:
			// WeCom retries callbacks that are not acknowledged within a few
			// seconds, while answering runs an LLM completion that takes far
			// longer. Admit the work to the runtime before acknowledging, then
			// answer in the background; the message id guard above keeps a
			// retry from answering twice.
			chatID := message.FromUserName
			senderID := message.FromUserName
			messageID := message.MsgID
			content := message.Content
			raw := map[string]any{
				"to_user_name":   message.ToUserName,
				"from_user_name": message.FromUserName,
				"create_time":    message.CreateTime,
				"msg_type":       message.MsgType,
				"content":        message.Content,
				"msg_id":         message.MsgID,
				"xml":            string(plaintext),
			}
			runCtx, release, err := channel.admitMessage(r.Context())
			if err != nil {
				releaseWeComWork()
				weComForgetMessage(accountID, messageID)
				common.Warn("wecom: handler admission failed; requesting retry", zap.String("account_id", accountID), zap.String("message_id", messageID), zap.Error(err))
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			go func() {
				defer releaseWeComWork()
				defer release()
				defer func() {
					if recovered := recover(); recovered != nil {
						common.Error(
							"wecom: panic while handling message",
							fmt.Errorf("panic: %v", recovered),
							zap.String("account_id", accountID),
							zap.String("message_id", messageID),
							zap.Stack("stack"),
						)
						// A panic may happen after the turn or reply has side
						// effects, so retain the reservation instead of rerunning.
						weComMarkMessageProcessed(accountID, messageID)
					}
				}()
				// The request context is cancelled as soon as this handler
				// returns, so the background reply must not inherit it.
				runCtx, cancel := context.WithTimeout(context.WithoutCancel(runCtx), weComHandlerTimeout)
				defer cancel()
				if err := channel.handleTextMessage(runCtx, chatID, senderID, messageID, content, "p2p", raw); err != nil {
					if isRetryableChannelMessageError(err) {
						// The bridge failed before execution could have side effects,
						// so allow a later delivery to run it again.
						weComForgetMessage(accountID, messageID)
					} else {
						// The turn may already be stored or have produced side
						// effects. Keep the reservation to avoid executing it twice.
						weComMarkMessageProcessed(accountID, messageID)
					}
					return
				}
				weComMarkMessageProcessed(accountID, messageID)
			}()
		}
	}
	w.WriteHeader(http.StatusOK)
}

func isRetryableChannelMessageError(err error) bool {
	var retryable interface{ Retryable() bool }
	return errors.As(err, &retryable) && retryable.Retryable()
}

// WeCom retries unacknowledged callbacks, so recently handled message ids are
// remembered and the retries dropped instead of answered twice.
const (
	weComDedupeWindow          = 30 * time.Second
	weComDedupeMax             = 2000
	weComHandlerTimeout        = 10 * time.Minute
	weComMaxConcurrentHandlers = 16
)

var (
	weComSeenMessagesMu   sync.Mutex
	weComSeenMessages     = map[string]time.Time{}
	weComInFlightMessages = map[string]struct{}{}
	// weComWorkSlots bounds detached callback handlers so a burst cannot spawn
	// unbounded concurrent completions in one process.
	weComWorkSlots = make(chan struct{}, weComMaxConcurrentHandlers)
)

func tryAcquireWeComWork() bool {
	return tryAcquireSlot(weComWorkSlots)
}

func tryAcquireSlot(slots chan struct{}) bool {
	select {
	case slots <- struct{}{}:
		return true
	default:
		return false
	}
}

func releaseWeComWork() {
	releaseSlot(weComWorkSlots)
}

func releaseSlot(slots chan struct{}) {
	<-slots
}

type weComMessageState uint8

const (
	weComMessageAccepted weComMessageState = iota
	weComMessageInFlight
	weComMessageProcessed
)

// weComReserveMessage records an inbound message id. In-flight retries receive
// 503 until the first delivery completes, so they remain retryable if it fails.
func weComReserveMessage(accountID, messageID string) weComMessageState {
	messageID = strings.TrimSpace(messageID)
	if messageID == "" {
		return weComMessageAccepted
	}
	key := accountID + ":" + messageID
	now := time.Now()

	weComSeenMessagesMu.Lock()
	defer weComSeenMessagesMu.Unlock()

	if _, ok := weComInFlightMessages[key]; ok {
		return weComMessageInFlight
	}
	if seenAt, ok := weComSeenMessages[key]; ok && now.Sub(seenAt) < weComDedupeWindow {
		return weComMessageProcessed
	}
	for existing, seenAt := range weComSeenMessages {
		if now.Sub(seenAt) >= weComDedupeWindow {
			delete(weComSeenMessages, existing)
		}
	}
	for len(weComSeenMessages) >= weComDedupeMax {
		oldestKey := ""
		oldestAt := now
		for existing, seenAt := range weComSeenMessages {
			if oldestKey == "" || seenAt.Before(oldestAt) {
				oldestKey, oldestAt = existing, seenAt
			}
		}
		delete(weComSeenMessages, oldestKey)
	}
	weComInFlightMessages[key] = struct{}{}
	return weComMessageAccepted
}

// weComMarkMessageProcessed keeps a successfully handled message id in the
// dedupe window. The window starts after processing, so a long completion stays
// protected from a concurrent retry for its entire lifetime.
func weComMarkMessageProcessed(accountID, messageID string) {
	messageID = strings.TrimSpace(messageID)
	if messageID == "" {
		return
	}
	key := accountID + ":" + messageID
	weComSeenMessagesMu.Lock()
	delete(weComInFlightMessages, key)
	weComSeenMessages[key] = time.Now()
	weComSeenMessagesMu.Unlock()
}

// weComForgetMessage clears a dedupe entry after a retryable handler failure so
// a later delivery can run instead of being skipped for the whole window.
func weComForgetMessage(accountID, messageID string) {
	messageID = strings.TrimSpace(messageID)
	if messageID == "" {
		return
	}
	weComSeenMessagesMu.Lock()
	key := accountID + ":" + messageID
	delete(weComSeenMessages, key)
	delete(weComInFlightMessages, key)
	weComSeenMessagesMu.Unlock()
}

func weComAccountIDFromPath(path string) (string, bool) {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) != 3 || parts[0] != "wecom" || parts[2] != "callback" {
		return "", false
	}
	accountID, err := url.PathUnescape(parts[1])
	return accountID, err == nil && accountID != ""
}

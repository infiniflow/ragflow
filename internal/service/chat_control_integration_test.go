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

//go:build integration

package service

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"ragflow/internal/dao"
	"ragflow/internal/engine/kvrocks"
	"ragflow/internal/engine/nats"
	"ragflow/internal/entity"
	"ragflow/internal/server/config"
)

func TestChatTurnExecutorExit(t *testing.T) {
	const childDB = "RAGFLOW_TEST_TURN_EXECUTOR_DB"
	path := os.Getenv(childDB)
	child := path != ""
	if !child {
		path = filepath.Join(t.TempDir(), "executor.db")
	}
	db, err := gorm.Open(sqlite.Open(path), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	pushServiceDB(t, db)
	s := NewChatSessionService()
	if child {
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		defer cancel()
		turn := newChatTurn("session", "tenant", "user", "question")
		update := dao.ConversationHistoryUpdate{Turn: turn, Message: map[string]any{"id": turn.MessageID, "role": "user", "turn_id": turn.ID, "content": "question"}}
		if err := s.chatSessionDAO.UpdateByID(ctx, db, "session", map[string]any{"history_update": update}); err != nil {
			t.Fatal(err)
		}
		s.startExecution(&completionWriter{ctx: ctx, turn: turn}, &entity.Chat{ID: "chat"})
		if err := os.WriteFile(path+".ready", []byte(turn.ID), 0600); err != nil {
			t.Fatal(err)
		}
		<-ctx.Done()
		t.Fatal("executor was not terminated")
	}
	if err := db.AutoMigrate(&entity.ChatSession{}, &entity.ConversationMessage{}, &entity.ChatTurn{}, &entity.ChatTurnOperation{}); err != nil {
		t.Fatal(err)
	}
	if err := s.chatSessionDAO.Create(t.Context(), db, &entity.ChatSession{ID: "session", DialogID: "chat", UserID: sptr("user")}); err != nil {
		t.Fatal(err)
	}
	// The budget below belongs to the executor exchange, not to schema setup:
	// on a loaded CI runner SQLite DDL can take tens of seconds, which expired
	// the context before the child process was ever started.
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestChatTurnExecutorExit$")
	cmd.Env = append(os.Environ(), childDB+"="+path)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	var id []byte
	for len(id) == 0 {
		select {
		case <-ctx.Done():
			_ = cmd.Wait()
			t.Fatal("executor did not claim the session")
		case <-time.After(20 * time.Millisecond):
			id, _ = os.ReadFile(path + ".ready")
		}
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err == nil {
		t.Fatal("expected an interrupted executor")
	}
	// The operator can now confirm the exact turn after observing process exit.
	t.Setenv("RAGFLOW_CHAT_CONFIRMED_EXIT", string(id))
	if err := db.Model(&entity.ChatTurn{}).Where("id = ?", string(id)).Update("heartbeat", 0).Error; err != nil {
		t.Fatal(err)
	}
	s.control = &turnControl{instance: turnInstance}
	s.recoverTurns(ctx, "session")
	var turn entity.ChatTurn
	if err := db.Where("id = ?", string(id)).Take(&turn).Error; err != nil {
		t.Fatal(err)
	}
	if turn.ActiveSession != nil || turn.ErrorCode != "executor_lost" || turn.MessageID != "question" || turn.Saved {
		t.Fatal("bad recovered receipt")
	}
}

func TestChatTurnControlAcrossInstances(t *testing.T) {
	natsPort, _ := strconv.Atoi(os.Getenv("RAGFLOW_CHAT_TEST_NATS_PORT"))
	kvPort, _ := strconv.Atoi(os.Getenv("RAGFLOW_CHAT_TEST_KVROCKS_PORT"))
	if natsPort == 0 || kvPort == 0 {
		t.Skip("dedicated local NATS and Kvrocks required")
	}
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	if err := db.AutoMigrate(&entity.Chat{}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(serviceTestContext(t, "owner", "owner"), time.Minute)
	defer cancel()
	chat := &entity.Chat{ID: "test-chat", TenantID: "owner", UserID: "owner", LLMID: "m", PromptConfig: entity.JSONMap{}, LLMSetting: entity.JSONMap{}, KBIDs: entity.JSONSlice{}, Status: sptr("1")}
	if err := db.Create(chat).Error; err != nil {
		t.Fatal(err)
	}
	newInstance := func() *ChatSessionService {
		bus := nats.NewNatsEngine("127.0.0.1", natsPort)
		if err := bus.Init(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { bus.Close() })
		client, err := kvrocks.Dial(ctx, config.KvrocksConfig{Host: "127.0.0.1", Port: kvPort})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { client.GetClient().Close() })
		s := NewChatSessionService()
		s.startTurnControl(ctx, bus, client)
		t.Cleanup(s.control.scanner.Wait)
		return s
	}
	a, b := newInstance(), newInstance()
	sess, _, err := a.CreateSession(ctx, chat.ID, map[string]any{"name": "control"})
	if err != nil {
		t.Fatal(err)
	}
	turn := newChatTurn(sess.ID, "owner", "owner", "question")
	turn.Owner = a.control.instance
	if err := a.chatSessionDAO.UpdateByID(ctx, db, sess.ID, map[string]any{"history_update": dao.ConversationHistoryUpdate{Turn: turn, Message: map[string]any{"role": "user", "content": "test", "id": turn.MessageID, "turn_id": turn.ID}}}); err != nil {
		t.Fatal(err)
	}
	run, e := a.startExecution(&completionWriter{turn: turn, native: true, ctx: ctx, stream: make(chan string)}, chat)
	e.ready(true)
	operation := TurnAction{Kind: "interrupt", OperationID: "op1", AttemptID: turn.AttemptID}
	staleAttempt := operation
	staleAttempt.AttemptID = "previous"
	if data, err := b.ChatTurn(ctx, chat.ID, sess.ID, turn.ID, staleAttempt); err != nil || data["error_code"] != "stale_attempt" || run.Err() != nil {
		t.Fatalf("unexpected stale interrupt: %v %v", data, err)
	}
	for range 2 {
		data, err := b.ChatTurn(ctx, chat.ID, sess.ID, turn.ID, operation)
		if err != nil || data["status"] != turnStopping {
			t.Fatalf("interrupt: %v %v", data, err)
		}
	}
	if !errors.Is(run.Err(), context.Canceled) {
		t.Fatal("execution still active")
	}
	second := operation
	second.OperationID = "second-stop"
	if rejected, err := b.ChatTurn(ctx, chat.ID, sess.ID, turn.ID, second); err != nil || rejected["status"] != "rejected" {
		t.Fatalf("lost rejection: %v %v", rejected, err)
	}
	a.stopExecution(e)
	// The executor has relinquished its route, but has not committed a terminal
	// receipt. A second instance can still report the confirmed interrupt.
	status, err := b.ChatTurn(ctx, chat.ID, sess.ID, turn.ID, TurnAction{})
	if err != nil || status["released"] != false || status["capabilities"] != (turnCapabilities{}) {
		t.Fatalf("unreachable owner: %v %v", status, err)
	}
	ops, ok := status["operations"].(map[string]string)
	if !ok || ops[operation.OperationID] != turnStopping {
		t.Fatalf("lost interrupt receipt: %v", ops)
	}
	active, _, err := b.GetSession(ctx, chat.ID, sess.ID)
	if err != nil || active.ActiveTurnID != turn.ID {
		t.Fatal("missing pending turn", err)
	}
	stale := *turn
	past := time.Now().Add(-time.Hour).UnixMilli()
	if err := db.Model(turn).Updates(map[string]any{"heartbeat": past, "deadline": past}).Error; err != nil {
		t.Fatal(err)
	}
	b.recoverTurns(ctx, sess.ID)
	if err := dao.LockChatTurn(db, &stale); !errors.Is(err, dao.ErrTurnExpired) {
		t.Fatalf("stale writer retained ownership during recovery: %v", err)
	}
	pending, err := b.ChatTurn(ctx, chat.ID, sess.ID, turn.ID, TurnAction{})
	if err != nil || pending["phase"] != "recovering" || pending["released"] != false {
		t.Fatalf("timeout alone released the session: %v %v", pending, err)
	}
	if n, err := ConfirmChatTurnExits(ctx, []string{turn.ID}); err != nil || n != 1 {
		t.Fatalf("exit confirmation: %d %v", n, err)
	}
	b.recoverTurns(ctx, sess.ID)
	if err := dao.LockChatTurn(db, &stale); !errors.Is(err, dao.ErrTurnExpired) {
		t.Fatalf("stale writer: %v", err)
	}
	data, err := b.ChatTurn(ctx, chat.ID, sess.ID, turn.ID, TurnAction{})
	if err != nil || data["released"] != true || data["error_code"] != "executor_lost" {
		t.Fatalf("recovery: %v %v", data, err)
	}
	idle, _, err := b.GetSession(ctx, chat.ID, sess.ID)
	if err != nil || idle.ActiveTurnID != "" {
		t.Fatal("stale turn on idle session", err)
	}
}

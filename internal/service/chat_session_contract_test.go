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
	"strings"
	"testing"

	"ragflow/internal/common"
	"ragflow/internal/entity"
	"ragflow/internal/permission"
)

type emptyChatSessionScopeChecker struct {
	checkErr error
}

func (c emptyChatSessionScopeChecker) CheckResource(context.Context, permission.ResourceRef, permission.Operation) error {
	return c.checkErr
}

func (c emptyChatSessionScopeChecker) CheckFeature(context.Context, permission.Feature, permission.Action) error {
	return c.checkErr
}

func (c emptyChatSessionScopeChecker) CheckTenant(context.Context, string, permission.TenantRequirement) error {
	return c.checkErr
}

func (c emptyChatSessionScopeChecker) CheckResourcePermission(context.Context, permission.ResourceRef, int32) error {
	return c.checkErr
}

func (emptyChatSessionScopeChecker) Scope(context.Context, permission.ScopeQuery) (permission.Scope, error) {
	return permission.Scope{Mode: permission.ScopeNone}, nil
}

func (c emptyChatSessionScopeChecker) FilterResources(context.Context, []permission.ResourceRef, permission.Operation) ([]permission.ResourceRef, error) {
	return nil, c.checkErr
}

// ---------------------------------------------------------------------------
// CreateSession contract — mirrors the assertions in
// test_session_create_validation_and_deleted_chat_contract that exercise the
// Go service layer (name validation, permission denial, truncation, success).
// ---------------------------------------------------------------------------

func TestCreateSession_Success(t *testing.T) {
	store := newFakeSessionStore()
	store.dialogExists["user-1|chat-1"] = true
	store.dialogs["chat-1"] = &entity.Chat{ID: "chat-1", PromptConfig: entity.JSONMap{"prologue": "hi"}}

	svc := &ChatSessionService{
		chatSessionDAO:    store,
		permissionChecker: store,
		pipeline:          &fakePipeline{},
	}

	ctx := permission.WithIdentity(t.Context(), "user-1", "user-1")
	resp, code, err := svc.CreateSession(ctx, "chat-1", map[string]interface{}{"name": "valid"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("code=%v", code)
	}
	if resp.Name == nil || *resp.Name != "valid" {
		t.Fatalf("name=%v", resp.Name)
	}
	if resp.ChatID != "chat-1" {
		t.Fatalf("chat_id=%q", resp.ChatID)
	}
	if resp.Source != entity.ChatSessionSourceNormal {
		t.Fatalf("source=%q, want %q", resp.Source, entity.ChatSessionSourceNormal)
	}
	if len(store.sessions) != 1 {
		t.Fatalf("expected 1 session created, got %d", len(store.sessions))
	}
}

func TestCreateSession_RejectsEmptyOrNonStringName(t *testing.T) {
	store := newFakeSessionStore()
	store.dialogExists["user-1|chat-1"] = true
	store.dialogs["chat-1"] = &entity.Chat{ID: "chat-1"}

	svc := &ChatSessionService{
		chatSessionDAO:    store,
		permissionChecker: store,
		pipeline:          &fakePipeline{},
	}

	ctx := permission.WithIdentity(t.Context(), "user-1", "user-1")
	for _, name := range []interface{}{"", "   ", 1} {
		_, code, err := svc.CreateSession(ctx, "chat-1", map[string]interface{}{"name": name})
		if err == nil || err.Error() != "`name` can not be empty" {
			t.Fatalf("name=%#v err=%v", name, err)
		}
		if code != common.CodeDataError {
			t.Fatalf("name=%#v code=%v", name, code)
		}
	}
}

func TestCreateSession_TruncatesLongName(t *testing.T) {
	store := newFakeSessionStore()
	store.dialogExists["user-1|chat-1"] = true
	store.dialogs["chat-1"] = &entity.Chat{ID: "chat-1"}

	svc := &ChatSessionService{
		chatSessionDAO:    store,
		permissionChecker: store,
		pipeline:          &fakePipeline{},
	}

	ctx := permission.WithIdentity(t.Context(), "user-1", "user-1")
	longName := strings.Repeat("a", 300)
	resp, code, err := svc.CreateSession(ctx, "chat-1", map[string]interface{}{"name": longName})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("code=%v", code)
	}
	if resp.Name == nil || len([]rune(*resp.Name)) != 255 {
		t.Fatalf("expected name truncated to 255 runes, got %v", resp.Name)
	}
}

func TestCreateSession_NotOwner(t *testing.T) {
	store := newFakeSessionStore()
	svc := &ChatSessionService{
		chatSessionDAO:    store,
		permissionChecker: store,
		pipeline:          &fakePipeline{},
	}

	ctx := permission.WithIdentity(t.Context(), "user-1", "user-1")
	_, code, err := svc.CreateSession(ctx, "chat-1", map[string]interface{}{"name": "x"})
	if err == nil || err.Error() != "Resource not found" {
		t.Fatalf("err=%v", err)
	}
	if code != common.CodeNotFound {
		t.Fatalf("code=%v", code)
	}
}

func TestListChatSessionsChecksChatPermissionWhenThereAreNoSessions(t *testing.T) {
	svc := &ChatSessionService{
		chatSessionDAO:    newFakeSessionStore(),
		permissionChecker: emptyChatSessionScopeChecker{checkErr: permission.ErrPermissionDenied},
	}

	result, err := svc.ListChatSessions(t.Context(), "chat-1", "", "", "", nil, 1, 20)
	if result != nil {
		t.Fatalf("expected no response for unauthorized chat, got %+v", result)
	}
	if err == nil || err.Error() != "Resource not found" {
		t.Fatalf("expected hidden permission error, got %v", err)
	}
}

// ---------------------------------------------------------------------------
// DeleteSessions contract — mirrors the service-layer assertions in
// test_session_delete_basic_scenarios.
// ---------------------------------------------------------------------------

func TestDeleteSessions_SuccessByIDs(t *testing.T) {
	store := newFakeSessionStore()
	store.dialogExists["user-1|chat-1"] = true
	store.sessions["s1"] = &entity.ChatSession{ID: "s1", DialogID: "chat-1"}
	store.sessions["s2"] = &entity.ChatSession{ID: "s2", DialogID: "chat-1"}

	svc := &ChatSessionService{
		chatSessionDAO:    store,
		permissionChecker: store,
		pipeline:          &fakePipeline{},
	}

	ctx := permission.WithIdentity(t.Context(), "user-1", "user-1")
	result, message, code, err := svc.DeleteSessions(ctx, "chat-1", map[string]interface{}{"ids": []interface{}{"s1"}})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("code=%v", code)
	}
	if message != "success" {
		t.Fatalf("message=%q", message)
	}
	if result != nil {
		t.Fatalf("result=%v", result)
	}
	if len(store.sessions) != 1 {
		t.Fatalf("expected 1 session remaining, got %d", len(store.sessions))
	}
}

func TestDeleteSessions_DeleteAllAndInvalidID(t *testing.T) {
	store := newFakeSessionStore()
	store.dialogExists["user-1|chat-1"] = true

	svc := &ChatSessionService{
		chatSessionDAO:    store,
		permissionChecker: store,
		pipeline:          &fakePipeline{},
	}

	// Empty payload -> success with empty result map.
	ctx := permission.WithIdentity(t.Context(), "user-1", "user-1")
	if _, _, code, err := svc.DeleteSessions(ctx, "chat-1", map[string]interface{}{}); err != nil || code != common.CodeSuccess {
		t.Fatalf("empty payload: code=%v err=%v", code, err)
	}

	// delete_all removes every session for the chat.
	store.sessions["s1"] = &entity.ChatSession{ID: "s1", DialogID: "chat-1"}
	if _, _, code, err := svc.DeleteSessions(ctx, "chat-1", map[string]interface{}{"delete_all": true}); err != nil || code != common.CodeSuccess {
		t.Fatalf("delete_all: code=%v err=%v", code, err)
	}
	if len(store.sessions) != 0 {
		t.Fatalf("delete_all should remove all, got %d", len(store.sessions))
	}

	// Unknown id -> DataError reporting the unowned session.
	store.sessions["s1"] = &entity.ChatSession{ID: "s1", DialogID: "chat-1"}
	_, _, code, err := svc.DeleteSessions(ctx, "chat-1", map[string]interface{}{"ids": []interface{}{"missing"}})
	if err == nil || !strings.Contains(err.Error(), "The chat doesn't own the session missing") {
		t.Fatalf("invalid id: err=%v", err)
	}
	if code != common.CodeDataError {
		t.Fatalf("invalid id code=%v", code)
	}
}

func TestDeleteSessions_NotOwner(t *testing.T) {
	store := newFakeSessionStore()
	svc := &ChatSessionService{
		chatSessionDAO:    store,
		permissionChecker: store,
		pipeline:          &fakePipeline{},
	}

	ctx := t.Context()
	_, _, code, err := svc.DeleteSessions(ctx, "chat-1", map[string]interface{}{"ids": []interface{}{"s1"}})
	if err == nil || err.Error() != "Resource not found" {
		t.Fatalf("err=%v", err)
	}
	if code != common.CodeNotFound {
		t.Fatalf("code=%v", code)
	}
}

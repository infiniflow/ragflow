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

package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"ragflow/internal/agent/canvas"
	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/permission"
	"ragflow/internal/service/historycodec"
)

func TestBuildAgentMessageEventsThinkingProtocol(t *testing.T) {
	events := buildAgentMessageEvents("final answer", "think step", nil)
	if len(events) < 4 {
		t.Fatalf("events len = %d, want at least start, thinking, end, answer", len(events))
	}
	if !events[0].StartToThink {
		t.Fatalf("first event StartToThink = false")
	}
	if events[0].Content != "" {
		t.Fatalf("start event content = %q, want empty", events[0].Content)
	}

	endIdx := -1
	for i, ev := range events {
		if ev.EndToThink {
			endIdx = i
			break
		}
	}
	if endIdx < 0 {
		t.Fatal("missing EndToThink event")
	}
	var thinking strings.Builder
	for _, ev := range events[1:endIdx] {
		thinking.WriteString(ev.Content)
	}
	if got := thinking.String(); got != "think step" {
		t.Fatalf("thinking stream = %q, want %q", got, "think step")
	}
	var answer strings.Builder
	for _, ev := range events[endIdx+1:] {
		answer.WriteString(ev.Content)
	}
	if got := answer.String(); got != "final answer" {
		t.Fatalf("answer stream = %q, want %q", got, "final answer")
	}
}

func TestBuildAgentMessageEventsSplitsInlineThink(t *testing.T) {
	events := buildAgentMessageEvents("<think>plan</think>\nanswer", "", nil)
	if len(events) < 4 || !events[0].StartToThink {
		t.Fatalf("inline think events malformed: %+v", events)
	}

	endIdx := -1
	for i, ev := range events {
		if ev.EndToThink {
			endIdx = i
			break
		}
	}
	if endIdx < 0 {
		t.Fatal("missing EndToThink event")
	}
	if got := events[1].Content; got != "plan" {
		t.Fatalf("inline thinking = %q, want plan", got)
	}
	var answer strings.Builder
	for _, ev := range events[endIdx+1:] {
		answer.WriteString(ev.Content)
	}
	if got := answer.String(); got != "answer" {
		t.Fatalf("inline answer = %q, want answer", got)
	}
}

func TestBuildAgentMessageEventsWithoutThinkingKeepsSingleMessage(t *testing.T) {
	ref := map[string]any{"total": 1}
	events := buildAgentMessageEvents("answer", "", ref)
	if len(events) != 1 {
		t.Fatalf("events len = %d, want 1", len(events))
	}
	if events[0].Content != "answer" {
		t.Fatalf("content = %q, want answer", events[0].Content)
	}
	if events[0].Reference == nil {
		t.Fatal("reference missing")
	}
}

func TestAgentMessageDeltaEmitterStreamsInlineThink(t *testing.T) {
	var events []canvas.MessageEvent
	emit := makeAgentMessageDeltaEmitter(func(event, data string) {
		if event != "message" {
			t.Fatalf("event = %q, want message", event)
		}
		var ev canvas.MessageEvent
		if err := json.Unmarshal([]byte(data), &ev); err != nil {
			t.Fatalf("unmarshal event: %v", err)
		}
		events = append(events, ev)
	})

	emit("<thi", "")
	if len(events) != 0 {
		t.Fatalf("events after partial tag = %+v, want none", events)
	}
	emit("nk>plan", "")
	emit("</thi", "")
	emit("nk>answer", "")

	if len(events) != 4 {
		t.Fatalf("events len = %d, want 4: %+v", len(events), events)
	}
	if !events[0].StartToThink {
		t.Fatalf("first event = %+v, want StartToThink", events[0])
	}
	if events[1].Content != "plan" {
		t.Fatalf("thinking content = %q, want plan", events[1].Content)
	}
	if !events[2].EndToThink {
		t.Fatalf("third event = %+v, want EndToThink", events[2])
	}
	if events[3].Content != "answer" {
		t.Fatalf("answer content = %q, want answer", events[3].Content)
	}
}

func TestAgentMessageDeltaEmitterStreamsReasoningBeforeAnswer(t *testing.T) {
	var events []canvas.MessageEvent
	emit := makeAgentMessageDeltaEmitter(func(event, data string) {
		if event != "message" {
			t.Fatalf("event = %q, want message", event)
		}
		var ev canvas.MessageEvent
		if err := json.Unmarshal([]byte(data), &ev); err != nil {
			t.Fatalf("unmarshal event: %v", err)
		}
		events = append(events, ev)
	})

	emit("", "step 1")
	emit("", " step 2")
	emit("answer", "")

	if len(events) != 5 {
		t.Fatalf("events len = %d, want 5: %+v", len(events), events)
	}
	if !events[0].StartToThink {
		t.Fatalf("first event = %+v, want StartToThink", events[0])
	}
	if events[1].Content+events[2].Content != "step 1 step 2" {
		t.Fatalf("thinking content = %q, want step 1 step 2", events[1].Content+events[2].Content)
	}
	if !events[3].EndToThink {
		t.Fatalf("fourth event = %+v, want EndToThink", events[3])
	}
	if events[4].Content != "answer" {
		t.Fatalf("answer content = %q, want answer", events[4].Content)
	}
}

func TestAgentMessageDeltaEmitterProcessesThinkingAndContentTogether(t *testing.T) {
	var events []canvas.MessageEvent
	emit, finalize, _ := makeAgentMessageDeltaEmitterWithFinalizer(func(event, data string) {
		if event != "message" {
			t.Fatalf("event = %q, want message", event)
		}
		var ev canvas.MessageEvent
		if err := json.Unmarshal([]byte(data), &ev); err != nil {
			t.Fatalf("unmarshal event: %v", err)
		}
		events = append(events, ev)
	})

	emit("answer", "think")
	finalize()

	if len(events) != 4 {
		t.Fatalf("events len = %d, want 4: %+v", len(events), events)
	}
	if !events[0].StartToThink {
		t.Fatalf("first event = %+v, want StartToThink", events[0])
	}
	if events[1].Content != "think" {
		t.Fatalf("thinking content = %q, want think", events[1].Content)
	}
	if !events[2].EndToThink {
		t.Fatalf("third event = %+v, want EndToThink", events[2])
	}
	if events[3].Content != "answer" {
		t.Fatalf("answer content = %q, want answer", events[3].Content)
	}
}

func TestAgentMessageDeltaEmitterFinalizeClosesReasoning(t *testing.T) {
	var events []canvas.MessageEvent
	emit, finalize, _ := makeAgentMessageDeltaEmitterWithFinalizer(func(event, data string) {
		if event != "message" {
			t.Fatalf("event = %q, want message", event)
		}
		var ev canvas.MessageEvent
		if err := json.Unmarshal([]byte(data), &ev); err != nil {
			t.Fatalf("unmarshal event: %v", err)
		}
		events = append(events, ev)
	})

	emit("", "think only")
	finalize()

	if len(events) != 3 {
		t.Fatalf("events len = %d, want 3: %+v", len(events), events)
	}
	if !events[0].StartToThink {
		t.Fatalf("first event = %+v, want StartToThink", events[0])
	}
	if events[1].Content != "think only" {
		t.Fatalf("thinking content = %q, want think only", events[1].Content)
	}
	if !events[2].EndToThink {
		t.Fatalf("third event = %+v, want EndToThink", events[2])
	}
}

// TestListVersions_Success verifies that ListVersions returns all versions
// for a canvas, ordered by update_time DESC.
func TestListVersions_Success(t *testing.T) {
	testDB := setupServiceTestDB(t)
	t.Helper()

	// Migrate tables needed for agent versions
	if err := testDB.AutoMigrate(
		&entity.UserCanvas{},
		&entity.UserCanvasVersion{},
		&entity.UserTenant{},
	); err != nil {
		t.Fatalf("failed to migrate: %v", err)
	}

	orig := dao.DB
	dao.DB = testDB
	t.Cleanup(func() { dao.DB = orig })

	now := time.Now()

	// Insert canvas owner
	testDB.Create(&entity.User{ID: "user-1", Nickname: "owner", Email: "owner@test.com"})

	// Insert canvas
	testDB.Create(&entity.UserCanvas{
		ID:     "canvas-1",
		UserID: "user-1",
		Title:  sptr("Test Agent"),
	})

	// Insert 3 versions with staggered timestamps
	testDB.Create(&entity.UserCanvasVersion{
		ID:           "v1",
		UserCanvasID: "canvas-1",
		Title:        sptr("v1_oldest"),
		BaseModel: entity.BaseModel{
			CreateTime: ptr(now.Add(-2 * time.Hour).UnixMilli()),
			UpdateTime: ptr(now.Add(-2 * time.Hour).UnixMilli()),
		},
	})
	testDB.Create(&entity.UserCanvasVersion{
		ID:           "v2",
		UserCanvasID: "canvas-1",
		Title:        sptr("v2_middle"),
		BaseModel: entity.BaseModel{
			CreateTime: ptr(now.Add(-1 * time.Hour).UnixMilli()),
			UpdateTime: ptr(now.Add(-1 * time.Hour).UnixMilli()),
		},
	})
	testDB.Create(&entity.UserCanvasVersion{
		ID:           "v3",
		UserCanvasID: "canvas-1",
		Title:        sptr("v3_newest"),
		BaseModel: entity.BaseModel{
			CreateTime: ptr(now.UnixMilli()),
			UpdateTime: ptr(now.UnixMilli()),
		},
	})

	ctx := serviceTestContext(t, "user-1", "user-1")
	svc := NewAgentService()
	versions, err := svc.ListVersions(ctx, "canvas-1")
	if err != nil {
		t.Fatalf("ListVersions failed: %v", err)
	}
	if len(versions) != 3 {
		t.Fatalf("expected 3 versions, got %d", len(versions))
	}
	// Verify DESC order
	if *versions[0].Title != "v3_newest" {
		t.Errorf("expected v3_newest first, got %s", *versions[0].Title)
	}
	if *versions[1].Title != "v2_middle" {
		t.Errorf("expected v2_middle second, got %s", *versions[1].Title)
	}
	if *versions[2].Title != "v1_oldest" {
		t.Errorf("expected v1_oldest last, got %s", *versions[2].Title)
	}
}

// TestListVersions_Empty verifies that ListVersions returns an empty slice
// when no versions exist.
func TestListVersions_Empty(t *testing.T) {
	testDB := setupServiceTestDB(t)
	t.Helper()

	if err := testDB.AutoMigrate(
		&entity.UserCanvas{},
		&entity.UserCanvasVersion{},
	); err != nil {
		t.Fatalf("failed to migrate: %v", err)
	}

	orig := dao.DB
	dao.DB = testDB
	t.Cleanup(func() { dao.DB = orig })

	// Insert canvas with no versions
	testDB.Create(&entity.UserCanvas{
		ID:     "canvas-empty",
		UserID: "user-1",
		Title:  sptr("Empty Agent"),
	})

	ctx := serviceTestContext(t, "user-1", "user-1")
	svc := NewAgentService()
	versions, err := svc.ListVersions(ctx, "canvas-empty")
	if err != nil {
		t.Fatalf("ListVersions failed: %v", err)
	}
	if len(versions) != 0 {
		t.Errorf("expected 0 versions, got %d", len(versions))
	}
}

func TestWorkflowOutputs_WithDownloads(t *testing.T) {
	downloads := []map[string]any{
		{
			"doc_id":    "d1",
			"filename":  "report.pdf",
			"mime_type": "application/pdf",
		},
	}

	out, ok := workflowOutputs("", downloads, nil).(map[string]any)
	if !ok {
		t.Fatalf("workflowOutputs type = %T, want map", workflowOutputs("", downloads, nil))
	}
	if out["content"] != "" {
		t.Fatalf("content = %v, want empty string", out["content"])
	}
	if got := out["downloads"]; !reflect.DeepEqual(got, downloads) {
		t.Fatalf("downloads = %#v, want %#v", got, downloads)
	}
	if _, has := out["attachment"]; has {
		t.Fatalf("attachment unexpectedly present: %#v", out["attachment"])
	}
}

func TestWorkflowOutputs_NoDownloadsKeepsString(t *testing.T) {
	if got := workflowOutputs("answer", nil, nil); got != "answer" {
		t.Fatalf("workflowOutputs without downloads = %#v, want string answer", got)
	}
}

func TestWorkflowOutputs_WithAttachment(t *testing.T) {
	attachment := map[string]any{"doc_id": "d2", "format": "markdown", "file_name": "d2.markdown"}

	out, ok := workflowOutputs("answer", nil, attachment).(map[string]any)
	if !ok {
		t.Fatalf("workflowOutputs type = %T, want map", workflowOutputs("answer", nil, attachment))
	}
	if out["content"] != "answer" {
		t.Fatalf("content = %v, want answer", out["content"])
	}
	if got := out["attachment"]; !reflect.DeepEqual(got, attachment) {
		t.Fatalf("attachment = %#v, want %#v", got, attachment)
	}
}

func TestWorkflowOutputsFromTerminalUsesMessageContent(t *testing.T) {
	output := map[string]any{
		"content":   "****\nvisible answer\n++++",
		"downloads": []any{},
	}
	if got := workflowOutputsFromTerminal(output); got != "****\nvisible answer\n++++" {
		t.Fatalf("workflowOutputsFromTerminal = %#v, want complete Message content", got)
	}
}

func TestPartialAssistantOutputExcludesMessagePresentation(t *testing.T) {
	state := canvas.NewCanvasState("run-history", "session-history")
	appendAssistantHistory(state, partialAssistantOutput("model answer", nil, nil))

	history := state.SnapshotHistory()
	if len(history) != 1 {
		t.Fatalf("history length = %d, want 1", len(history))
	}
	if history[0]["content"] != "model answer" {
		t.Fatalf("history content = %#v, want raw Agent answer", history[0]["content"])
	}
	payload, _ := history[0]["payload"].(map[string]any)
	if _, ok := payload["downloads"]; ok {
		t.Fatalf("history payload unexpectedly contains Message presentation fields: %#v", payload)
	}
}

// TestGetVersion_Success verifies getting a specific version by ID.
func TestGetVersion_Success(t *testing.T) {
	testDB := setupServiceTestDB(t)
	t.Helper()

	if err := testDB.AutoMigrate(
		&entity.UserCanvas{},
		&entity.UserCanvasVersion{},
		&entity.UserTenant{},
	); err != nil {
		t.Fatalf("failed to migrate: %v", err)
	}

	orig := dao.DB
	dao.DB = testDB
	t.Cleanup(func() { dao.DB = orig })

	testDB.Create(&entity.UserCanvas{
		ID:     "canvas-1",
		UserID: "user-1",
		Title:  sptr("Test Agent"),
	})

	testDB.Create(&entity.UserCanvasVersion{
		ID:           "v1",
		UserCanvasID: "canvas-1",
		Title:        sptr("version-1"),
		DSL:          entity.JSONMap{"model": "gpt-4"},
	})

	ctx := serviceTestContext(t, "user-1", "user-1")
	svc := NewAgentService()
	v, err := svc.GetVersion(ctx, "canvas-1", "v1")
	if err != nil {
		t.Fatalf("GetVersion failed: %v", err)
	}
	if *v.Title != "version-1" {
		t.Errorf("expected title 'version-1', got %s", *v.Title)
	}
}

// TestGetVersion_WrongCanvas verifies version belonging to another canvas returns error.
func TestGetVersion_WrongCanvas(t *testing.T) {
	testDB := setupServiceTestDB(t)
	t.Helper()

	if err := testDB.AutoMigrate(
		&entity.UserCanvas{},
		&entity.UserCanvasVersion{},
		&entity.UserTenant{},
	); err != nil {
		t.Fatalf("failed to migrate: %v", err)
	}

	orig := dao.DB
	dao.DB = testDB
	t.Cleanup(func() { dao.DB = orig })

	testDB.Create(&entity.UserCanvasVersion{
		ID:           "v1",
		UserCanvasID: "canvas-1",
		Title:        sptr("version-1"),
	})

	ctx := serviceTestContext(t, "user-other", "user-other")
	svc := NewAgentService()
	_, err := svc.GetVersion(ctx, "canvas-other", "v1")
	if err == nil {
		t.Error("expected error for version belonging to another canvas")
	}
}

// TestGetVersion_NotFound verifies error for non-existent version.
func TestGetVersion_NotFound(t *testing.T) {
	testDB := setupServiceTestDB(t)
	t.Helper()

	if err := testDB.AutoMigrate(
		&entity.UserCanvas{},
		&entity.UserCanvasVersion{},
		&entity.UserTenant{},
	); err != nil {
		t.Fatalf("failed to migrate: %v", err)
	}

	orig := dao.DB
	dao.DB = testDB
	t.Cleanup(func() { dao.DB = orig })

	ctx := serviceTestContext(t, "user-1", "user-1")
	svc := NewAgentService()
	_, err := svc.GetVersion(ctx, "canvas-1", "non-existent")
	if err == nil {
		t.Error("expected error for non-existent version")
	}
}

// TestRunAgent_VersionBelongsToOtherCanvas pins the v3.5.2 IDOR
// fix: when the caller supplies an explicit version id, RunAgent
// must verify that the row belongs to the canvas being run, not
// to some other canvas whose id the caller happens to know. The
// previous code did `versionRow, _ = s.versionDAO.GetByID(version)`
// and used whatever row came back, letting any caller run any
// canvas's DSL against their own canvas.
//
// We set up two canvases owned by the same user (user-1 owns
// canvas-1 and canvas-2), create a version v1 on canvas-2, and
// try to run canvas-1 with version=v1. RunAgent must refuse with
// dao.ErrUserCanvasVersionNotFound.
func TestRunAgent_VersionBelongsToOtherCanvas(t *testing.T) {
	testDB := setupServiceTestDB(t)
	t.Helper()

	if err := testDB.AutoMigrate(
		&entity.UserCanvas{},
		&entity.UserCanvasVersion{},
		&entity.UserTenant{},
	); err != nil {
		t.Fatalf("failed to migrate: %v", err)
	}

	orig := dao.DB
	dao.DB = testDB
	t.Cleanup(func() { dao.DB = orig })

	testDB.Create(&entity.User{ID: "user-1", Nickname: "owner", Email: "owner@test.com"})
	testDB.Create(&entity.UserCanvas{
		ID:     "canvas-1",
		UserID: "user-1",
		Title:  sptr("Canvas 1"),
	})
	testDB.Create(&entity.UserCanvas{
		ID:     "canvas-2",
		UserID: "user-1",
		Title:  sptr("Canvas 2"),
	})
	// Version row that belongs to canvas-2, NOT canvas-1.
	testDB.Create(&entity.UserCanvasVersion{
		ID:           "v-on-canvas-2",
		UserCanvasID: "canvas-2",
		Title:        sptr("foreign version"),
		DSL:          entity.JSONMap{"components": map[string]any{}},
	})

	ctx := serviceTestContext(t, "user-1", "user-1")
	svc := NewAgentService()
	_, err := svc.RunAgent(
		ctx,
		"canvas-1",      // we're running canvas-1…
		"",              // session ID auto-generated
		"v-on-canvas-2", // …with a version that belongs to canvas-2
		"hi", nil)
	if err == nil {
		t.Fatal("expected error when version belongs to a different canvas (IDOR guard)")
	}
	if !errors.Is(err, dao.ErrUserCanvasVersionNotFound) {
		t.Errorf("expected ErrUserCanvasVersionNotFound, got %v", err)
	}
}

// TestRunAgent_VersionNotFound pins the v3.5.2 DAO-error
// visibility fix: when the caller supplies an explicit version id
// and the row does not exist, RunAgent must return the DAO error
// (not swallow it as the V1 placeholder). The previous code
// silenced the error and proceeded with a "no version published"
// placeholder answer, hiding real storage/DAO failures from the
// caller.
func TestRunAgent_VersionNotFound(t *testing.T) {
	testDB := setupServiceTestDB(t)
	t.Helper()

	if err := testDB.AutoMigrate(
		&entity.UserCanvas{},
		&entity.UserCanvasVersion{},
		&entity.UserTenant{},
	); err != nil {
		t.Fatalf("failed to migrate: %v", err)
	}

	orig := dao.DB
	dao.DB = testDB
	t.Cleanup(func() { dao.DB = orig })

	testDB.Create(&entity.User{ID: "user-1", Nickname: "owner", Email: "owner@test.com"})
	testDB.Create(&entity.UserCanvas{
		ID:     "canvas-1",
		UserID: "user-1",
		Title:  sptr("Canvas 1"),
	})

	ctx := serviceTestContext(t, "user-1", "user-1")
	svc := NewAgentService()
	_, err := svc.RunAgent(
		ctx,
		"canvas-1",
		"",
		"does-not-exist",
		"hi", nil)
	if err == nil {
		t.Fatal("expected error when explicit version id does not exist")
	}
	if !errors.Is(err, dao.ErrUserCanvasVersionNotFound) {
		t.Errorf("expected ErrUserCanvasVersionNotFound, got %v", err)
	}
}

// TestRunAgent_NoVersionPublishedPlaceholder pins the legitimate
// "no version published" branch: when version is empty AND
// GetLatest returns ErrUserCanvasVersionNotFound (no rows), the
// run proceeds with the V1 echo placeholder answer rather than
// failing the whole RunAgent call. This is intentional — the SSE
// surface still flows and the caller sees a "no published version"
// message.
//
// (Distinct from TestRunAgent_VersionNotFound above, which tests
// the explicit-version case where the error must surface.)
//
// v3.5.2 hardening: the v3.5.2 review noted the prior version of
// this test only asserted "non-nil channel, no immediate error"
// — a spec that would pass for many wrong implementations
// (channel with only a done event, channel with malformed events,
// etc.). The hardened test now drains the channel synchronously
// and asserts at least one MessageEvent carries Content whose
// payload contains the canonical placeholder text.
func TestRunAgent_NoVersionPublishedPlaceholder(t *testing.T) {
	testDB := setupServiceTestDB(t)
	t.Helper()

	if err := testDB.AutoMigrate(
		&entity.UserCanvas{},
		&entity.UserCanvasVersion{},
		&entity.UserTenant{},
	); err != nil {
		t.Fatalf("failed to migrate: %v", err)
	}

	orig := dao.DB
	dao.DB = testDB
	t.Cleanup(func() { dao.DB = orig })

	testDB.Create(&entity.User{ID: "user-1", Nickname: "owner", Email: "owner@test.com"})
	testDB.Create(&entity.UserCanvas{
		ID:     "canvas-empty",
		UserID: "user-1",
		Title:  sptr("Canvas With No Version"),
	})

	ctx := serviceTestContext(t, "user-1", "user-1")
	svc := NewAgentService()
	events, err := svc.RunAgent(
		WithAgentSessionID(ctx, "test-session"),
		"canvas-empty",
		"test-session",
		"", // no explicit version → draft DSL, which is empty here
		"hi", nil)
	if err != nil {
		t.Fatalf("RunAgent should proceed with placeholder when no version published: %v", err)
	}
	if events == nil {
		t.Fatal("RunAgent returned nil event channel for legitimate 'no version published'")
	}

	// Drain the channel synchronously and assert the placeholder
	// answer text is present. The driver emits at least one
	// orchestrator (canvas.Runner) RunEvent with Type=="message" whose Data is a
	// JSON-encoded MessageEvent with the placeholder Content, plus
	// the handler writes the final data:[DONE] frame after the channel closes.
	var (
		gotAnswer       string
		gotMessageEvent bool
	)
	deadline := time.After(5 * time.Second)
	for {
		select {
		case ev, ok := <-events:
			if !ok {
				if !gotMessageEvent {
					t.Fatal("placeholder channel closed before any MessageEvent was received")
				}
				if gotAnswer == "" {
					t.Fatal("placeholder MessageEvent had empty Content")
				}
				if !strings.Contains(gotAnswer, "canvas-empty") {
					t.Errorf("placeholder answer %q does not mention canvas ID", gotAnswer)
				}
				if !strings.Contains(gotAnswer, "No published version") {
					t.Errorf("placeholder answer %q does not contain 'No published version'", gotAnswer)
				}
				return
			}
			switch ev.Type {
			case "message":
				gotMessageEvent = true
				var msg canvas.MessageEvent
				if err := json.Unmarshal([]byte(ev.Data), &msg); err != nil {
					t.Fatalf("message RunEvent had un-decodable Data %q: %v", ev.Data, err)
				}
				gotAnswer = msg.Content
			}
		case <-deadline:
			t.Fatal("placeholder channel did not close within 5s — driver deadlocked?")
		}
	}
}

func TestRunAgentRejectsUntrustedSessionContinuation(t *testing.T) {
	setupAgentSessionServiceTest(t)
	createAgentSessionTestCanvas(t, "canvas-1", "user-1")
	createAgentSessionTestCanvas(t, "canvas-2", "user-1")
	createAgentSessionTestConversation(t, "session-other-agent", "canvas-2", "user-1", 1000)
	createAgentSessionTestConversation(t, "session-other-user", "canvas-1", "user-2", 1000)
	createAgentSessionTestConversation(t, "session-valid", "canvas-1", "user-1", 1000)

	svc := NewAgentService()
	for _, tc := range []struct {
		name      string
		sessionID string
		userID    string
		wantErr   bool
	}{
		{name: "unknown", sessionID: "session-missing", userID: "user-1", wantErr: true},
		{name: "wrong agent", sessionID: "session-other-agent", userID: "user-1", wantErr: true},
		{name: "foreign owner", sessionID: "session-other-user", userID: "user-1", wantErr: true},
		{name: "valid resume", sessionID: "session-valid", userID: "user-1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			events, err := svc.RunAgent(serviceTestContext(t, tc.userID, "user-1"), "canvas-1", tc.sessionID, "", "hello", nil)
			if tc.wantErr {
				if !errors.Is(err, dao.ErrUserCanvasNotFound) {
					t.Fatalf("RunAgent error = %v, want ErrUserCanvasNotFound", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("RunAgent valid resume failed: %v", err)
			}
			for range events {
			}
		})
	}
}

// TestRunAgent_StorageErrorFromCanvasAccess pins the v3.5.2
// follow-up: when loadCanvasForUser's underlying DAO surfaces a
// real DB error (NOT the ErrUserCanvasNotFound sentinel), RunAgent
// must return an error wrapped with ErrAgentStorageError so the
// handler maps it to CodeServerError (500) with the underlying cause.
//
// We simulate a real DB failure by closing the underlying sql.DB
// connection mid-test. The next query against the test SQLite DB
// returns a "sql: database is closed" error, which is the
// closest thing to a real production DB outage we can stage
// without monkey-patching the DAO.
//
// This complements TestMapAgentError's wrapped-storage case (which
// pins the HTTP-layer mapping) by pinning the service-layer
// wrapping contract itself.
func TestRunAgent_StorageErrorFromCanvasAccess(t *testing.T) {
	testDB := setupServiceTestDB(t)
	t.Helper()

	if err := testDB.AutoMigrate(
		&entity.UserCanvas{},
		&entity.UserCanvasVersion{},
		&entity.UserTenant{},
	); err != nil {
		t.Fatalf("failed to migrate: %v", err)
	}

	orig := dao.DB
	dao.DB = testDB
	t.Cleanup(func() { dao.DB = orig })

	testDB.Create(&entity.User{ID: "user-1", Nickname: "owner", Email: "owner@test.com"})
	testDB.Create(&entity.UserCanvas{
		ID:     "canvas-1",
		UserID: "user-1",
		Title:  sptr("Test Canvas"),
	})

	// Close the underlying sql.DB to make the next DAO query fail
	// with a real storage error. We restore dao.DB after the test
	// via t.Cleanup above so the close doesn't leak across tests.
	sqlDB, sErr := testDB.DB()
	if sErr != nil {
		t.Fatalf("failed to obtain sql.DB: %v", sErr)
	}
	if cErr := sqlDB.Close(); cErr != nil {
		t.Fatalf("failed to close sql.DB: %v", cErr)
	}

	ctx := permission.WithIdentity(t.Context(), "user-1", "user-1")
	svc := NewAgentService()
	_, err := svc.RunAgent(
		ctx,
		"canvas-1",
		"",
		"",
		"hi", nil)
	if err == nil {
		t.Fatal("expected storage error from closed DB")
	}
	if !errors.Is(err, ErrAgentStorageError) {
		t.Errorf("expected ErrAgentStorageError in chain, got %v", err)
	}
}

// TestLoadCanvasForUser_StorageErrorWrap pins the same wrapping
// contract at the loadCanvasForUser level (not just through
// RunAgent). loadCanvasForUser is shared by GetAgent, UpdateAgent,
// DeleteAgent, PublishAgent, ListVersions, GetVersion, and
// Session cancellation — its DAO errors retain the same classification in all
// eight call sites.
func TestLoadCanvasForUser_StorageErrorWrap(t *testing.T) {
	testDB := setupServiceTestDB(t)
	t.Helper()

	if err := testDB.AutoMigrate(
		&entity.UserCanvas{},
		&entity.UserTenant{},
	); err != nil {
		t.Fatalf("failed to migrate: %v", err)
	}

	orig := dao.DB
	dao.DB = testDB
	t.Cleanup(func() { dao.DB = orig })

	// Close the underlying sql.DB before any query — this is the
	// cleanest way to force a non-sentinel DAO error out of
	// userTenantDAO.GetTenantIDsByUserID.
	sqlDB, sErr := testDB.DB()
	if sErr != nil {
		t.Fatalf("failed to obtain sql.DB: %v", sErr)
	}
	if cErr := sqlDB.Close(); cErr != nil {
		t.Fatalf("failed to close sql.DB: %v", cErr)
	}

	ctx := permission.WithIdentity(t.Context(), "user-1", "user-1")
	svc := NewAgentService()
	_, err := svc.loadCanvasForUser(ctx, "canvas-1", permission.OperationRead)
	if err == nil {
		t.Fatal("expected storage error from closed DB")
	}
	if !errors.Is(err, ErrAgentStorageError) {
		t.Errorf("expected ErrAgentStorageError in chain, got %v", err)
	}
	// Also assert the sentinel ErrUserCanvasNotFound did NOT
	// leak — it must not appear in the chain because the error
	// is a real storage failure, not a permission miss.
	if errors.Is(err, dao.ErrUserCanvasNotFound) {
		t.Errorf("storage error chain should not include ErrUserCanvasNotFound; got %v", err)
	}
}

func setupAgentSessionServiceTest(t *testing.T) {
	t.Helper()

	testDB := setupServiceTestDB(t)
	sqlDB, err := testDB.DB()
	if err != nil {
		t.Fatalf("failed to access sqlite handle: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	if err = testDB.AutoMigrate(
		&entity.UserCanvas{},
		&entity.UserCanvasVersion{},
		&entity.UserTenant{},
		&entity.API4Conversation{},
		// The merged /agents list reads compilation template groups (and their
		// children) alongside canvases, so those tables must exist too.
		&entity.CompilationTemplateGroup{},
		&entity.CompilationTemplate{},
	); err != nil {
		t.Fatalf("failed to migrate: %v", err)
	}

	orig := dao.DB
	dao.DB = testDB
	t.Cleanup(func() { dao.DB = orig })
}

func createAgentSessionTestCanvas(t *testing.T, id, userID string) {
	t.Helper()
	if err := dao.DB.Create(&entity.UserCanvas{
		ID:             id,
		UserID:         userID,
		Title:          sptr("Test Agent"),
		CanvasCategory: "agent_canvas",
	}).Error; err != nil {
		t.Fatalf("failed to create canvas %s: %v", id, err)
	}
}

func TestMergedAgentsRespectRequestedTimestamp(t *testing.T) {
	setupAgentSessionServiceTest(t)
	ctx := serviceTestContext(t, "user-1", "user-1")
	createAgentSessionTestCanvas(t, "old", "user-1")
	createAgentSessionTestCanvas(t, "new", "user-1")
	for _, row := range []struct {
		id                     string
		createTime, updateTime int64
	}{{"old", 1, 20}, {"new", 2, 10}} {
		if err := dao.DB.Model(&entity.UserCanvas{}).Where("id = ?", row.id).
			UpdateColumns(map[string]any{"create_time": row.createTime, "update_time": row.updateTime}).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name  string
		terms []dao.OrderTerm
		first string
	}{
		{"created ascending", []dao.OrderTerm{{Column: "create_time"}}, "old"},
		{"created descending", []dao.OrderTerm{{Column: "create_time", Desc: true}}, "new"},
		{"updated ascending", []dao.OrderTerm{{Column: "update_time"}}, "new"},
		{"updated descending", []dao.OrderTerm{{Column: "update_time", Desc: true}}, "old"},
		{"default", nil, "new"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp, code, err := NewAgentService().ListAgents(ctx, "", 1, 1, tc.terms, nil, "", "", nil, 0)
			if err != nil || code != common.CodeSuccess || resp.Total != 2 || len(resp.Canvas) != 1 {
				t.Fatalf("merge: response=%+v code=%v err=%v", resp, code, err)
			}
			var first AgentItem
			if err := json.Unmarshal(resp.Canvas[0], &first); err != nil {
				t.Fatal(err)
			}
			if first.ID != tc.first {
				t.Fatalf("first=%q, want %q", first.ID, tc.first)
			}
		})
	}
}

func createAgentSessionTestConversation(t *testing.T, id, agentID, userID string, updateTime int64) {
	t.Helper()
	updateDate := time.UnixMilli(updateTime)
	if err := NewAPIConversationHistoryStore().Create(t.Context(), dao.DB, &entity.API4Conversation{
		ID:       id,
		DialogID: agentID,
		UserID:   userID,
		Message:  json.RawMessage(`[{"role":"assistant","content":"hello","prompt":"hidden"}]`),
		BaseModel: entity.BaseModel{
			CreateTime: ptr(updateTime),
			CreateDate: &updateDate,
			UpdateTime: ptr(updateTime),
			UpdateDate: &updateDate,
		},
	}); err != nil {
		t.Fatalf("failed to create session %s: %v", id, err)
	}
}

func TestListAgentSessionsServiceSuccess(t *testing.T) {
	setupAgentSessionServiceTest(t)

	createAgentSessionTestCanvas(t, "canvas-1", "user-1")
	createAgentSessionTestConversation(t, "session-old", "canvas-1", "user-1", 1000)
	createAgentSessionTestConversation(t, "session-new", "canvas-1", "user-1", 3000)
	createAgentSessionTestConversation(t, "session-team", "canvas-1", "team-user", 2000)
	createAgentSessionTestConversation(t, "session-other-agent", "canvas-other", "user-1", 9999)

	ctx := serviceTestContext(t, "user-1", "user-1")
	resp, code, err := NewAgentService().ListAgentSessions(ctx, "canvas-1", ListAgentSessionsRequest{
		Page:       1,
		PageSize:   10,
		OrderBy:    "update_time",
		Desc:       true,
		IncludeDSL: false,
	})
	if err != nil {
		t.Fatalf("ListAgentSessions failed: %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("expected code %d, got %d", common.CodeSuccess, code)
	}
	if resp.Total != 3 {
		t.Fatalf("expected total 3, got %d", resp.Total)
	}
	if len(resp.Data) != 3 {
		t.Fatalf("expected 3 sessions, got %d", len(resp.Data))
	}
	if resp.Data[0]["id"] != "session-new" {
		t.Fatalf("expected newest session first, got %v", resp.Data[0]["id"])
	}
	if resp.Data[0]["agent_id"] != "canvas-1" {
		t.Fatalf("expected agent_id canvas-1, got %v", resp.Data[0]["agent_id"])
	}
	messages, ok := resp.Data[0]["message"].([]map[string]interface{})
	if !ok || len(messages) != 1 {
		t.Fatalf("expected normalized message slice, got %T %v", resp.Data[0]["message"], resp.Data[0]["message"])
	}
	if _, ok := messages[0]["prompt"]; ok {
		t.Fatal("expected prompt to be removed from normalized session message")
	}

	createdAt := time.Unix(1, 0)
	for i := 0; i < 41; i++ {
		id := fmt.Sprintf("exp-session-%02d", i)
		var source *string
		if i == 40 {
			source = sptr(string(entity.AgentSessionSourceEmbedWeb))
		}
		if err := dao.DB.Create(&entity.API4Conversation{
			ID: id, Name: sptr(id), DialogID: "canvas-1", UserID: "user-1", ExpUserID: sptr("exp-user"),
			Source:    source,
			BaseModel: entity.BaseModel{CreateDate: &createdAt},
		}).Error; err != nil {
			t.Fatalf("failed to create explore session: %v", err)
		}
	}
	for _, page := range []struct{ number, size, count int }{{1, 30, 30}, {4, 10, 10}, {5, 10, 1}, {6, 10, 0}} {
		resp, code, err := NewAgentService().ListAgentSessions(ctx, "canvas-1", ListAgentSessionsRequest{
			Page: page.number, PageSize: page.size, ExpUserID: "exp-user",
		})
		if err != nil || code != common.CodeSuccess {
			t.Fatalf("explore page %d: code=%d err=%v", page.number, code, err)
		}
		if resp.Total != 41 || len(resp.Data) != page.count {
			t.Fatalf("explore page %d: total=%d rows=%d, want total=41 rows=%d", page.number, resp.Total, len(resp.Data), page.count)
		}
		for i, row := range resp.Data {
			wantID := fmt.Sprintf("exp-session-%02d", 40-(page.number-1)*page.size-i)
			wantSource := ""
			if wantID == "exp-session-40" {
				wantSource = string(entity.AgentSessionSourceEmbedWeb)
			}
			name, _ := row["name"].(*string)
			source, _ := row["source"].(*string)
			if len(row) != 3 || row["id"] != wantID || botDerefStr(name) != wantID || botDerefStr(source) != wantSource {
				t.Fatalf("explore page %d row %d: id=%v name=%q source=%q, want %s %q %q", page.number, i, row["id"], botDerefStr(name), botDerefStr(source), wantID, wantID, wantSource)
			}
		}
	}
}

func TestListAgentSessionsServiceDenied(t *testing.T) {
	setupAgentSessionServiceTest(t)

	createAgentSessionTestCanvas(t, "canvas-1", "user-2")

	ctx := serviceTestContext(t, "user-1", "user-1")
	resp, code, err := NewAgentService().ListAgentSessions(ctx, "canvas-1", ListAgentSessionsRequest{})
	if err == nil {
		t.Fatal("expected permission error")
	}
	if code != common.CodeOperatingError {
		t.Fatalf("expected code %d, got %d", common.CodeOperatingError, code)
	}
	if resp != nil {
		t.Fatalf("expected nil response, got %+v", resp)
	}
}

func TestGetAgentSessionServiceSuccess(t *testing.T) {
	setupAgentSessionServiceTest(t)

	createAgentSessionTestCanvas(t, "canvas-1", "user-1")
	createAgentSessionTestConversation(t, "session-1", "canvas-1", "user-1", 1000)

	ctx := serviceTestContext(t, "user-1", "user-1")
	if err := NewAPIConversationHistoryStore().UpdateHistory(ctx, dao.DB, "session-1", "canvas-1", nil, ConversationHistoryUpdate{
		Message: map[string]interface{}{"role": "assistant", "content": "answer", "reference": map[string]interface{}{
			"chunks": []interface{}{
				map[string]interface{}{
					"chunk_id": "chunk", "doc_id": "document", "content_with_weight": "evidence",
					"extra": map[string]interface{}{entity.ChunkImageRefsKey: []entity.ChunkImageRef{{ImageID: "dataset-image", TextOffset: 2}}},
				},
				map[string]interface{}{"id": "a81bbd7997f7c9f0", "chunk_id": "4230998055aafcb5", "doc_id": "4230998055aafcb5", "content": "web result"},
			},
			"doc_aggs": []interface{}{},
		}},
	}); err != nil {
		t.Fatal(err)
	}
	session, code, err := NewAgentService().GetAgentSession(ctx, "canvas-1", "session-1", false, historycodec.ConversationHistoryOptions{IncludeReference: true})
	if err != nil {
		t.Fatalf("GetAgentSession failed: %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("expected code %d, got %d", common.CodeSuccess, code)
	}
	if session == nil {
		t.Fatal("expected session, got nil")
	}
	if session.ID != "session-1" {
		t.Fatalf("expected session-1, got %s", session.ID)
	}
	if session.DialogID != "canvas-1" {
		t.Fatalf("expected dialog_id canvas-1, got %s", session.DialogID)
	}
	messages := parseMessages(session.Message)
	reference, ok := messages[1]["reference"].(map[string]interface{})
	if !ok {
		t.Fatalf("answer reference is not an object: %v", messages[1])
	}
	chunks := reference["chunks"].([]interface{})
	if len(chunks) != 2 || chunks[0].(map[string]interface{})["document_id"] != "document" || chunks[0].(map[string]interface{})["id"] != "chunk" {
		t.Fatalf("unexpected reference chunks: %v", chunks)
	}
	images := entity.DecodeChunkImageRefs(chunks[0].(map[string]interface{}))
	if len(images) != 1 || images[0].ImageID != "dataset-image" || images[0].TextOffset != 2 {
		t.Fatalf("saved chunk lost its image references: %v", images)
	}
	web := chunks[1].(map[string]interface{})
	if web["id"] != "a81bbd7997f7c9f0" || web["chunk_id"] != "4230998055aafcb5" || web["document_id"] != "4230998055aafcb5" {
		t.Fatalf("saved web reference lost a citation or document identifier: %v", web)
	}
	body, err := json.Marshal(session)
	if err != nil {
		t.Fatal(err)
	}
	var payload map[string]interface{}
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatal(err)
	}
	if _, ok := payload["reference"]; ok {
		t.Fatalf("session contains reference array: %s", body)
	}

}

// TestCreateAgentSessionLeavesVersionTitleNilWithVersions pins the
// log-truthfulness rule: a session created against the draft DSL must
// not be stamped with a version title, even when version rows exist —
// otherwise the agent log's Version column would name a version whose
// DSL the session never ran.
func TestCreateAgentSessionLeavesVersionTitleNilWithVersions(t *testing.T) {
	setupAgentSessionServiceTest(t)

	createAgentSessionTestCanvas(t, "canvas-1", "user-1")

	now := time.Now()
	if err := dao.DB.Create(&entity.UserCanvasVersion{
		ID:           "version-old",
		UserCanvasID: "canvas-1",
		Title:        sptr("owner_Test Agent_old"),
		BaseModel: entity.BaseModel{
			CreateTime: ptr(now.Add(-time.Hour).UnixMilli()),
			UpdateTime: ptr(now.Add(-time.Hour).UnixMilli()),
		},
	}).Error; err != nil {
		t.Fatalf("failed to create old version: %v", err)
	}
	if err := dao.DB.Create(&entity.UserCanvasVersion{
		ID:           "version-newest",
		UserCanvasID: "canvas-1",
		Title:        sptr("owner_Test Agent_newest"),
		BaseModel: entity.BaseModel{
			CreateTime: ptr(now.UnixMilli()),
			UpdateTime: ptr(now.UnixMilli()),
		},
	}).Error; err != nil {
		t.Fatalf("failed to create newest version: %v", err)
	}

	ctx := serviceTestContext(t, "user-1", "user-1")
	svc := NewAgentService()
	session, code, err := svc.CreateAgentSession(ctx, &CreateAgentSessionRequest{
		AgentID: "canvas-1",
		Name:    "hello",
	})
	if err != nil {
		t.Fatalf("CreateAgentSession failed: %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("expected code %d, got %d", common.CodeSuccess, code)
	}
	if session.VersionTitle != nil {
		t.Fatalf("expected nil version_title for draft session, got %q", *session.VersionTitle)
	}

	stored, err := dao.NewAPI4ConversationDAO().GetMetadataBySessionID(ctx, dao.DB, session.ID, "canvas-1")
	if err != nil {
		t.Fatalf("failed to reload session: %v", err)
	}
	if stored == nil {
		t.Fatal("expected persisted session")
	}
	if stored.VersionTitle != nil {
		t.Fatalf("expected persisted nil version_title, got %q", *stored.VersionTitle)
	}

	// The list surface used by the agent log page must expose nil too.
	resp, code, err := svc.ListAgentSessions(ctx, "canvas-1", ListAgentSessionsRequest{Page: 1, PageSize: 10})
	if err != nil {
		t.Fatalf("ListAgentSessions failed: %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("expected code %d, got %d", common.CodeSuccess, code)
	}
	if len(resp.Data) != 1 {
		t.Fatalf("expected 1 session, got %d", len(resp.Data))
	}
	if listed, _ := resp.Data[0]["version_title"].(*string); listed != nil {
		t.Fatalf("expected list version_title nil, got %q", *listed)
	}
}

func TestCreateAgentSessionNoVersionLeavesTitleNil(t *testing.T) {
	setupAgentSessionServiceTest(t)

	createAgentSessionTestCanvas(t, "canvas-1", "user-1")

	ctx := serviceTestContext(t, "user-1", "user-1")
	session, code, err := NewAgentService().CreateAgentSession(ctx, &CreateAgentSessionRequest{
		AgentID: "canvas-1",
	})
	if err != nil {
		t.Fatalf("CreateAgentSession failed: %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("expected code %d, got %d", common.CodeSuccess, code)
	}
	if session.VersionTitle != nil {
		t.Fatalf("expected nil version_title, got %q", *session.VersionTitle)
	}
}

func TestAgentModelValidationUsesCanvasTenant(t *testing.T) {
	ctx, canvasID, dsl := setupAgentModelValidationFixture(t)
	svc := NewAgentService()
	if _, code, err := svc.CreateAgentSession(ctx, &CreateAgentSessionRequest{AgentID: canvasID}); err != nil || code != common.CodeSuccess {
		t.Fatalf("CreateAgentSession with tenant model = (%d, %v), want success", code, err)
	}
	if err := svc.UpdateAgent(ctx, canvasID, map[string]any{"dsl": dsl}); err != nil {
		t.Fatalf("UpdateAgent with tenant model: %v", err)
	}
}

func setupAgentModelValidationFixture(t *testing.T) (context.Context, string, entity.JSONMap) {
	t.Helper()
	setupAgentSessionServiceTest(t)
	migrateAgentModelValidationTables(t)
	seedAgentModelValidationTenant(t)
	seedAgentTenantModels(t)
	dsl := tenantModelAgentDSL()
	createSharedTenantModelCanvas(t, dsl)
	return permission.WithIdentity(t.Context(), "tenant-owner", "tenant-scope"), "shared-canvas", dsl
}

func migrateAgentModelValidationTables(t *testing.T) {
	t.Helper()
	if err := dao.DB.AutoMigrate(&entity.TenantModelProvider{}, &entity.TenantModelInstance{}, &entity.TenantModel{}); err != nil {
		t.Fatalf("migrate model tables: %v", err)
	}
	statements := []string{
		`CREATE TABLE permission (
			id TEXT PRIMARY KEY, member_id TEXT, group_id TEXT, tenant_id TEXT NOT NULL,
			resource_type TEXT NOT NULL, resource_id TEXT, permission INTEGER NOT NULL DEFAULT 0,
			status TEXT, create_time INTEGER, create_date DATETIME, update_time INTEGER, update_date DATETIME
		)`,
		`CREATE TABLE group_member (id TEXT PRIMARY KEY, member_id TEXT, group_id TEXT, status TEXT)`,
		`CREATE TABLE group_info (id TEXT PRIMARY KEY, tenant_id TEXT, status TEXT)`,
	}
	for _, statement := range statements {
		if err := dao.DB.Exec(statement).Error; err != nil {
			t.Fatalf("create permission test table: %v", err)
		}
	}
	if models := permissionChangeLogTestModels(); len(models) > 0 {
		if err := dao.DB.AutoMigrate(models...); err != nil {
			t.Fatalf("migrate enterprise permission tables: %v", err)
		}
	}
}

func seedAgentModelValidationTenant(t *testing.T) {
	t.Helper()
	valid := string(entity.StatusValid)
	if err := dao.DB.Create(&entity.Tenant{ID: "tenant-scope", ParserIDs: ""}).Error; err != nil {
		t.Fatalf("create Tenant: %v", err)
	}
	if err := dao.DB.Exec("INSERT INTO user (id, email, nickname) VALUES (?, ?, ?)", "tenant-owner", "owner@example.test", "Tenant owner").Error; err != nil {
		t.Fatalf("create tenant owner: %v", err)
	}
	membership := entity.UserTenant{
		ID: "tenant-owner-membership", UserID: "tenant-owner", TenantID: "tenant-scope",
		Role: string(permission.RoleOwner), Status: &valid,
	}
	if err := dao.DB.Create(&membership).Error; err != nil {
		t.Fatalf("create tenant owner membership: %v", err)
	}
}

func seedAgentTenantModels(t *testing.T) {
	t.Helper()
	rows := []any{
		&entity.TenantModelProvider{ID: "tenant-provider", UserID: "tenant-owner", TenantID: "tenant-scope", ProviderName: "OpenAI"},
		&entity.TenantModelInstance{ID: "tenant-instance", ProviderID: "tenant-provider", InstanceName: "default", APIKey: "test-key", Status: "active", Extra: "{}"},
		&entity.TenantModel{ID: "tenant-model", ProviderID: "tenant-provider", InstanceID: "tenant-instance", ModelName: "gpt-test", ModelType: int(entity.ModelTypeChat), Status: "active", Extra: "{}"},
	}
	for _, row := range rows {
		if err := dao.DB.Create(row).Error; err != nil {
			t.Fatalf("create tenant model row %T: %v", row, err)
		}
	}
}

func tenantModelAgentDSL() entity.JSONMap {
	return entity.JSONMap{
		"components": map[string]any{
			"agent_1": map[string]any{
				"obj": map[string]any{
					"component_name": "Agent",
					"params":         map[string]any{"model_id": "tenant-model"},
				},
			},
		},
	}
}

func createSharedTenantModelCanvas(t *testing.T, dsl entity.JSONMap) {
	t.Helper()
	tenantID := "tenant-scope"
	valid := string(entity.StatusValid)
	membershipID := "tenant-owner-membership"
	canvas := entity.UserCanvas{
		ID: "shared-canvas", UserID: "creator-user", TenantID: &tenantID,
		Permission: string(entity.TenantPermissionTeam), DSL: dsl,
	}
	if err := dao.DB.Create(&canvas).Error; err != nil {
		t.Fatalf("create shared canvas: %v", err)
	}
	if err := dao.DB.Exec(
		"INSERT INTO permission (id, member_id, tenant_id, resource_type, resource_id, permission, status) VALUES (?, ?, ?, ?, ?, ?, ?)",
		"canvas-read-write", membershipID, tenantID, "canvas", canvas.ID, 3, valid,
	).Error; err != nil {
		t.Fatalf("grant canvas access: %v", err)
	}
}

func TestGetAgentSessionServiceNotFoundWhenSessionBelongsToAnotherAgent(t *testing.T) {
	setupAgentSessionServiceTest(t)

	createAgentSessionTestCanvas(t, "canvas-1", "user-1")
	createAgentSessionTestConversation(t, "session-other", "canvas-other", "user-1", 1000)

	ctx := serviceTestContext(t, "user-1", "user-1")
	session, code, err := NewAgentService().GetAgentSession(ctx, "canvas-1", "session-other", false)
	if err == nil {
		t.Fatal("expected not found error")
	}
	if code != common.CodeNotFound {
		t.Fatalf("expected code %d, got %d", common.CodeNotFound, code)
	}
	if session != nil {
		t.Fatalf("expected nil session, got %+v", session)
	}
}

func TestDeleteAgentSessionItemServiceDeletesMatchingSession(t *testing.T) {
	setupAgentSessionServiceTest(t)

	createAgentSessionTestCanvas(t, "canvas-1", "user-1")
	createAgentSessionTestConversation(t, "session-1", "canvas-1", "user-1", 1000)
	createAgentSessionTestConversation(t, "session-other", "canvas-other", "user-1", 2000)

	ctx := serviceTestContext(t, "user-1", "user-1")
	deleted, code, err := NewAgentService().DeleteAgentSessionItem(ctx, "canvas-1", "session-1")
	if err != nil {
		t.Fatalf("DeleteAgentSessionItem failed: %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("expected code %d, got %d", common.CodeSuccess, code)
	}
	if !deleted {
		t.Fatal("expected session to be deleted")
	}

	var count int64
	if err = dao.DB.WithContext(ctx).Model(&entity.API4Conversation{}).Where("id = ?", "session-1").Count(&count).Error; err != nil {
		t.Fatalf("failed to count deleted session: %v", err)
	}
	if count != 0 {
		t.Fatalf("expected session-1 to be deleted, count=%d", count)
	}

	if err = dao.DB.WithContext(ctx).Model(&entity.API4Conversation{}).Where("id = ?", "session-other").Count(&count).Error; err != nil {
		t.Fatalf("failed to count other session: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected other agent session to remain, count=%d", count)
	}
}

func TestDeleteAgentSessionItemServiceNoopForSessionFromAnotherAgent(t *testing.T) {
	setupAgentSessionServiceTest(t)

	createAgentSessionTestCanvas(t, "canvas-1", "user-1")
	createAgentSessionTestConversation(t, "session-other", "canvas-other", "user-1", 1000)

	ctx := serviceTestContext(t, "user-1", "user-1")
	deleted, code, err := NewAgentService().DeleteAgentSessionItem(ctx, "canvas-1", "session-other")
	if err != nil {
		t.Fatalf("DeleteAgentSessionItem failed: %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("expected code %d, got %d", common.CodeSuccess, code)
	}
	if deleted {
		t.Fatal("expected cross-agent session delete to be a noop")
	}

	var count int64
	if err = dao.DB.WithContext(ctx).Model(&entity.API4Conversation{}).Where("id = ?", "session-other").Count(&count).Error; err != nil {
		t.Fatalf("failed to count other session: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected cross-agent session to remain, count=%d", count)
	}
}

func TestDeleteAgentSessionsServiceDeleteAll(t *testing.T) {
	setupAgentSessionServiceTest(t)

	createAgentSessionTestCanvas(t, "canvas-1", "user-1")
	createAgentSessionTestConversation(t, "session-1", "canvas-1", "user-1", 1000)
	createAgentSessionTestConversation(t, "session-2", "canvas-1", "user-1", 2000)
	createAgentSessionTestConversation(t, "session-other", "canvas-other", "user-1", 3000)

	ctx := serviceTestContext(t, "user-1", "user-1")
	result, code, err := NewAgentService().DeleteAgentSessions(ctx, "canvas-1", nil, true)
	if err != nil {
		t.Fatalf("DeleteAgentSessions failed: %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("expected code %d, got %d", common.CodeSuccess, code)
	}
	if result == nil {
		t.Fatal("expected non-nil result")
	}
	if result.Data != nil {
		t.Fatalf("expected no partial data on full success, got %+v", result.Data)
	}

	var ownCount int64
	if err = dao.DB.WithContext(ctx).Model(&entity.API4Conversation{}).Where("dialog_id = ?", "canvas-1").Count(&ownCount).Error; err != nil {
		t.Fatalf("failed to count own sessions: %v", err)
	}
	if ownCount != 0 {
		t.Fatalf("expected all canvas-1 sessions to be deleted, count=%d", ownCount)
	}

	var otherCount int64
	if err = dao.DB.WithContext(ctx).Model(&entity.API4Conversation{}).Where("id = ?", "session-other").Count(&otherCount).Error; err != nil {
		t.Fatalf("failed to count other session: %v", err)
	}
	if otherCount != 1 {
		t.Fatalf("expected other agent session to remain, count=%d", otherCount)
	}
}

func TestDeleteAgentSessionsServiceDuplicateIDsPartial(t *testing.T) {
	setupAgentSessionServiceTest(t)

	createAgentSessionTestCanvas(t, "canvas-1", "user-1")
	createAgentSessionTestConversation(t, "session-1", "canvas-1", "user-1", 1000)

	ctx := serviceTestContext(t, "user-1", "user-1")
	result, code, err := NewAgentService().DeleteAgentSessions(ctx, "canvas-1", []string{"session-1", "session-1"}, false)
	if err != nil {
		t.Fatalf("DeleteAgentSessions failed: %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("expected code %d, got %d", common.CodeSuccess, code)
	}
	if result == nil || result.Data == nil {
		t.Fatalf("expected partial result data, got %+v", result)
	}
	if result.Data.SuccessCount != 1 {
		t.Fatalf("expected success_count 1, got %d", result.Data.SuccessCount)
	}
	if len(result.Data.Errors) != 1 || result.Data.Errors[0] != "Duplicate session ids: session-1" {
		t.Fatalf("unexpected duplicate errors: %v", result.Data.Errors)
	}

	var count int64
	if err = dao.DB.WithContext(ctx).Model(&entity.API4Conversation{}).Where("id = ?", "session-1").Count(&count).Error; err != nil {
		t.Fatalf("failed to count deleted session: %v", err)
	}
	if count != 0 {
		t.Fatalf("expected session-1 to be deleted, count=%d", count)
	}
}

func TestDeleteAgentSessionsServiceMissingSessionError(t *testing.T) {
	setupAgentSessionServiceTest(t)

	createAgentSessionTestCanvas(t, "canvas-1", "user-1")

	ctx := serviceTestContext(t, "user-1", "user-1")
	result, code, err := NewAgentService().DeleteAgentSessions(ctx, "canvas-1", []string{"missing-session"}, false)
	if err == nil {
		t.Fatal("expected missing session error")
	}
	if code != common.CodeDataError {
		t.Fatalf("expected code %d, got %d", common.CodeDataError, code)
	}
	if result != nil {
		t.Fatalf("expected nil result, got %+v", result)
	}
	if !strings.Contains(err.Error(), "The agent doesn't own the session missing-session") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestDeleteAgentSessionsServiceRequiresOwner(t *testing.T) {
	setupAgentSessionServiceTest(t)

	createAgentSessionTestCanvas(t, "canvas-1", "user-2")
	createAgentSessionTestConversation(t, "session-1", "canvas-1", "user-1", 1000)

	ctx := serviceTestContext(t, "user-1", "user-1")
	result, code, err := NewAgentService().DeleteAgentSessions(ctx, "canvas-1", []string{"session-1"}, false)
	if err == nil {
		t.Fatal("expected owner error")
	}
	if code != common.CodeDataError {
		t.Fatalf("expected code %d, got %d", common.CodeDataError, code)
	}
	if result != nil {
		t.Fatalf("expected nil result, got %+v", result)
	}

	var count int64
	if err = dao.DB.WithContext(ctx).Model(&entity.API4Conversation{}).Where("id = ?", "session-1").Count(&count).Error; err != nil {
		t.Fatalf("failed to count session: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected session to remain, count=%d", count)
	}
}

func TestUpdateAgentTagsServiceSuccess(t *testing.T) {
	setupAgentSessionServiceTest(t)

	createAgentSessionTestCanvas(t, "canvas-1", "user-1")

	ctx := serviceTestContext(t, "user-1", "user-1")
	ok, code, err := NewAgentService().UpdateAgentTags(ctx, "canvas-1", []interface{}{"alpha", "beta", "alpha", "with,comma"})
	if err != nil {
		t.Fatalf("UpdateAgentTags failed: %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("expected code %d, got %d", common.CodeSuccess, code)
	}
	if !ok {
		t.Fatal("expected update to succeed")
	}

	canvasInstance, err := dao.NewUserCanvasDAO().GetByID(ctx, dao.DB, "canvas-1")
	if err != nil {
		t.Fatalf("failed to get agent: %v", err)
	}
	if canvasInstance.Tags != "alpha,beta,with comma" {
		t.Fatalf("expected normalized tags, got %q", canvasInstance.Tags)
	}
}

func TestUpdateAgentTagsServiceInvalidPayload(t *testing.T) {
	setupAgentSessionServiceTest(t)

	createAgentSessionTestCanvas(t, "canvas-1", "user-1")

	ctx := serviceTestContext(t, "user-1", "user-1")
	ok, code, err := NewAgentService().UpdateAgentTags(ctx, "canvas-1", map[string]string{"tag": "alpha"})
	if err == nil {
		t.Fatal("expected invalid tags error")
	}
	if code != common.CodeBadRequest {
		t.Fatalf("expected code %d, got %d", common.CodeBadRequest, code)
	}
	if ok {
		t.Fatal("expected update to fail")
	}

	canvasInstance, err := dao.NewUserCanvasDAO().GetByID(ctx, dao.DB, "canvas-1")
	if err != nil {
		t.Fatalf("failed to get agent: %v", err)
	}
	if canvasInstance.Tags != "" {
		t.Fatalf("expected tags to remain unchanged, got %q", canvasInstance.Tags)
	}
}

func TestUpdateAgentTagsServiceNoPermission(t *testing.T) {
	setupAgentSessionServiceTest(t)

	createAgentSessionTestCanvas(t, "canvas-1", "user-2")

	ctx := serviceTestContext(t, "user-1", "user-1")
	ok, code, err := NewAgentService().UpdateAgentTags(ctx, "canvas-1", []string{"alpha"})
	if err == nil {
		t.Fatal("expected permission error")
	}
	if code != common.CodeOperatingError {
		t.Fatalf("expected code %d, got %d", common.CodeOperatingError, code)
	}
	if ok {
		t.Fatal("expected update to fail")
	}

	canvasInstance, err := dao.NewUserCanvasDAO().GetByID(ctx, dao.DB, "canvas-1")
	if err != nil {
		t.Fatalf("failed to get agent: %v", err)
	}
	if canvasInstance.Tags != "" {
		t.Fatalf("expected tags to remain unchanged, got %q", canvasInstance.Tags)
	}
}

func TestIsPublicAddr(t *testing.T) {
	tests := []struct {
		name string
		addr string
		want bool
	}{
		{name: "public IPv4", addr: "8.8.8.8", want: true},
		{name: "loopback", addr: "127.0.0.1", want: false},
		{name: "private", addr: "192.168.1.1", want: false},
		{name: "carrier NAT", addr: "100.64.0.1", want: false},
		{name: "documentation", addr: "203.0.113.1", want: false},
		{name: "IPv4 mapped loopback", addr: "::ffff:127.0.0.1", want: false},
		{name: "IPv6 documentation", addr: "2001:db8::1", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := isPublicAddr(netip.MustParseAddr(tt.addr))
			if got != tt.want {
				t.Fatalf("isPublicAddr(%s): expected %v, got %v", tt.addr, tt.want, got)
			}
		})
	}
}

// TestAssertHostIsSafeRejectsLocalhost checks that a loopback name stays
// blocked when ALLOW_ANY_HOST is unset.
func TestAssertHostIsSafeRejectsLocalhost(t *testing.T) {
	t.Setenv(common.EnvAllowAnyHost, "")
	_, err := AssertHostIsSafe("localhost")
	if err == nil {
		t.Fatal("expected localhost to be rejected")
	}
	if !strings.Contains(err.Error(), "non-public address") {
		t.Fatalf("expected non-public address error, got %v", err)
	}
}

// TestAssertHostIsSafeAllowsPrivateHostWhenConfigured checks that
// ALLOW_ANY_HOST pins a private database host and still rejects a name
// that does not resolve.
func TestAssertHostIsSafeAllowsPrivateHostWhenConfigured(t *testing.T) {
	t.Setenv(common.EnvAllowAnyHost, "1")
	orig := common.LookupHost
	common.LookupHost = func(host string) ([]string, error) {
		if host == "host.docker.internal" {
			return []string{"192.168.65.254"}, nil
		}
		return nil, errors.New("no such host")
	}
	t.Cleanup(func() { common.LookupHost = orig })

	got, err := AssertHostIsSafe("host.docker.internal")
	if err != nil {
		t.Fatalf("AssertHostIsSafe(host.docker.internal) = %v", err)
	}
	if got != "192.168.65.254" {
		t.Fatalf("AssertHostIsSafe(host.docker.internal) = %q, want 192.168.65.254", got)
	}

	literal, err := AssertHostIsSafe("10.1.2.3")
	if err != nil || literal != "10.1.2.3" {
		t.Fatalf("AssertHostIsSafe(10.1.2.3) = %q, %v", literal, err)
	}
	if _, err = AssertHostIsSafe("missing.internal"); err == nil {
		t.Fatal("unresolvable host must still fail when ALLOW_ANY_HOST is set")
	}
}

func TestTestDBConnectionMissingFields(t *testing.T) {
	ctx := t.Context()
	code, err := NewAgentService().TestDBConnection(ctx, &TestDBConnectionRequest{DBType: "mysql"})
	if err == nil {
		t.Fatal("expected missing field error")
	}
	if code != common.CodeArgumentError {
		t.Fatalf("expected code %d, got %d", common.CodeArgumentError, code)
	}
	want := "required argument are missing: database,username,host,port,password; "
	if err.Error() != want {
		t.Fatalf("expected %q, got %q", want, err.Error())
	}
}

func TestTestDBConnectionUnsupportedDatabaseType(t *testing.T) {
	ctx := t.Context()
	code, err := NewAgentService().TestDBConnection(ctx, &TestDBConnectionRequest{
		DBType:   "unsupported",
		Database: "rag_flow",
		Username: "root",
		Host:     "8.8.8.8",
		Port:     5432,
		Password: "password",
	})
	if err == nil {
		t.Fatal("expected unsupported database type error")
	}
	if code != common.CodeExceptionError {
		t.Fatalf("expected code %d, got %d", common.CodeExceptionError, code)
	}
	if err.Error() != "unsupported database type" {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestDBConnectionPortAcceptsStringAndNumber(t *testing.T) {
	if got := dbConnectionPort("3306"); got != "3306" {
		t.Fatalf("expected string port 3306, got %q", got)
	}
	if got := dbConnectionPort(float64(3306)); got != "3306" {
		t.Fatalf("expected numeric port 3306, got %q", got)
	}
}

// ptr returns a pointer to the given int64.
func ptr(v int64) *int64 { return &v }

// TestResetAgentServiceClearsPerRunState asserts the happy path: a
// canvas that already accumulated per-run state (history, retrieval,
// memory, path, dirty sys.* globals) comes back from ResetAgent with
// every accumulator emptied, every sys.* key zeroed, and every env.*
// key restored from its declared default — and the row in the DB is
// updated in place (release flipped to false, no new version row).
func TestResetAgentServiceClearsPerRunState(t *testing.T) {
	setupAgentSessionServiceTest(t)

	ctx := serviceTestContext(t, "user-1", "user-1")
	initialDSL := entity.JSONMap{
		"graph": map[string]any{
			"nodes": []any{map[string]any{"id": "begin"}},
			"edges": []any{},
		},
		"components": map[string]any{
			"begin": map[string]any{
				"obj": map[string]any{"component_name": "Begin"},
			},
		},
		"history":   []any{"m1", "m2"},
		"retrieval": []any{map[string]any{"doc": "x"}},
		"memory":    []any{"mem"},
		"path":      []any{"begin", "llm"},
		"variables": map[string]any{
			"answer": map[string]any{
				"type":  "string",
				"value": "default-answer",
			},
		},
		"globals": map[string]any{
			"sys.query":    "stale query",
			"sys.history":  []any{"a", "b"},
			"env.answer":   "stale answer",
			"env.leftover": "stale",
		},
	}
	row := &entity.UserCanvas{
		ID:             "canvas-1",
		UserID:         "user-1",
		Title:          sptr("Test Agent"),
		CanvasCategory: "agent_canvas",
		Release:        true, // pre-reset draft has a published version
		DSL:            initialDSL,
	}
	if err := dao.DB.WithContext(ctx).Create(row).Error; err != nil {
		t.Fatalf("failed to seed agent: %v", err)
	}

	got, err := NewAgentService().ResetAgent(ctx, "canvas-1")
	if err != nil {
		t.Fatalf("ResetAgent failed: %v", err)
	}

	gotMap := map[string]any(got)
	// Per-run accumulators.
	if v, ok := gotMap["history"].([]any); !ok || len(v) != 0 {
		t.Errorf("history = %v (%T), want empty []any", gotMap["history"], gotMap["history"])
	}
	if v, ok := gotMap["retrieval"].([]any); !ok || len(v) != 0 {
		t.Errorf("retrieval = %v (%T), want empty []any", gotMap["retrieval"], gotMap["retrieval"])
	}
	if v, ok := gotMap["memory"].([]any); !ok || len(v) != 0 {
		t.Errorf("memory = %v (%T), want empty []any", gotMap["memory"], gotMap["memory"])
	}
	if v, ok := gotMap["path"].([]any); !ok || len(v) != 0 {
		t.Errorf("path = %v (%T), want empty []any", gotMap["path"], gotMap["path"])
	}
	globals, ok := gotMap["globals"].(map[string]any)
	if !ok {
		t.Fatalf("globals missing or wrong type: %T", gotMap["globals"])
	}
	if globals["sys.query"] != "" {
		t.Errorf("sys.query = %v, want \"\"", globals["sys.query"])
	}
	if v, ok := globals["sys.history"].([]any); !ok || len(v) != 0 {
		t.Errorf("sys.history = %v (%T), want empty []any", globals["sys.history"], globals["sys.history"])
	}
	if globals["env.answer"] != "default-answer" {
		t.Errorf("env.answer = %v, want \"default-answer\" (restored from variables)", globals["env.answer"])
	}
	if globals["env.leftover"] != "" {
		t.Errorf("env.leftover = %v, want \"\" (no declared default)", globals["env.leftover"])
	}
	// Static DSL must survive.
	if gotMap["graph"] == nil {
		t.Errorf("graph was removed by reset")
	}
	if gotMap["components"] == nil {
		t.Errorf("components was removed by reset")
	}

	// DB row was updated in place; release flipped back to false.
	persisted, err := dao.NewUserCanvasDAO().GetByID(ctx, dao.DB, "canvas-1")
	if err != nil {
		t.Fatalf("failed to reload agent: %v", err)
	}
	if persisted.Release {
		t.Errorf("Release = true after reset, want false")
	}
	if persisted.DSL == nil {
		t.Fatal("persisted DSL is nil after reset")
	}
	if v, ok := persisted.DSL["history"].([]any); !ok || len(v) != 0 {
		t.Errorf("persisted history = %v (%T), want empty []any", persisted.DSL["history"], persisted.DSL["history"])
	}
}

// TestResetAgentServiceNotFound asserts the same 404 path
// loadCanvasForUser exposes for GetAgent / UpdateAgent: a missing
// canvas surfaces as dao.ErrUserCanvasNotFound.
func TestResetAgentServiceNotFound(t *testing.T) {
	setupAgentSessionServiceTest(t)

	ctx := serviceTestContext(t, "user-1", "user-1")
	_, err := NewAgentService().ResetAgent(ctx, "missing")
	if err == nil {
		t.Fatal("expected error for missing canvas")
	}
	if !errors.Is(err, dao.ErrUserCanvasNotFound) {
		t.Errorf("expected ErrUserCanvasNotFound, got %v", err)
	}
}

func TestUpdateAgentSettingsPreservesDSL(t *testing.T) {
	setupAgentSessionServiceTest(t)

	originalDSL := entity.JSONMap{
		"graph": map[string]any{
			"nodes": []any{map[string]any{"id": "begin"}},
			"edges": []any{},
		},
		"components": map[string]any{
			"begin": map[string]any{
				"obj": map[string]any{"component_name": "Begin"},
			},
		},
	}
	ctx := serviceTestContext(t, "user-1", "user-1")
	if err := dao.DB.WithContext(ctx).Create(&entity.UserCanvas{
		ID:             "canvas-settings",
		UserID:         "user-1",
		Title:          sptr("Settings Agent"),
		Description:    sptr("old description"),
		CanvasCategory: "agent_canvas",
		DSL:            originalDSL,
	}).Error; err != nil {
		t.Fatalf("failed to seed agent: %v", err)
	}

	err := NewAgentService().UpdateAgent(ctx, "canvas-settings", map[string]interface{}{
		"description": "new description",
	})
	if err != nil {
		t.Fatalf("UpdateAgent failed: %v", err)
	}

	persisted, err := dao.NewUserCanvasDAO().GetByID(ctx, dao.DB, "canvas-settings")
	if err != nil {
		t.Fatalf("failed to reload agent: %v", err)
	}
	if persisted.Description == nil || *persisted.Description != "new description" {
		t.Fatalf("Description = %v, want new description", persisted.Description)
	}
	if _, ok := persisted.DSL["graph"]; !ok {
		t.Fatalf("DSL graph was removed: %#v", persisted.DSL)
	}
	if _, ok := persisted.DSL["components"]; !ok {
		t.Fatalf("DSL components were removed: %#v", persisted.DSL)
	}
}

func TestUpdateAgentAllowsExistingTitleForSameCanvas(t *testing.T) {
	setupAgentSessionServiceTest(t)
	ctx := serviceTestContext(t, "user-1", "user-1")

	if err := dao.DB.WithContext(ctx).Create(&entity.UserCanvas{
		ID:             "canvas-same-title",
		UserID:         "user-1",
		Title:          sptr("Same Title"),
		Description:    sptr("old description"),
		CanvasCategory: "agent_canvas",
		DSL:            entity.JSONMap{},
	}).Error; err != nil {
		t.Fatalf("failed to seed agent: %v", err)
	}

	err := NewAgentService().UpdateAgent(ctx, "canvas-same-title", map[string]interface{}{
		"title":       "Same Title",
		"description": "new description",
	})
	if err != nil {
		t.Fatalf("UpdateAgent failed for unchanged title: %v", err)
	}
}

func TestUpdateAgentTeamMemberCannotUpdateSettings(t *testing.T) {
	setupAgentSessionServiceTest(t)
	ctx := t.Context()

	status := "1"
	for _, row := range []*entity.UserCanvas{
		{
			ID:             "canvas-team-edit",
			UserID:         "owner-1",
			Title:          sptr("Editable Title"),
			Permission:     string(entity.TenantPermissionTeam),
			CanvasCategory: "agent_canvas",
			DSL:            entity.JSONMap{},
		},
		{
			ID:             "canvas-owner-duplicate",
			UserID:         "owner-1",
			Title:          sptr("Owner Duplicate"),
			Permission:     string(entity.TenantPermissionMe),
			CanvasCategory: "agent_canvas",
			DSL:            entity.JSONMap{},
		},
	} {
		if err := dao.DB.WithContext(ctx).Create(row).Error; err != nil {
			t.Fatalf("failed to seed canvas %s: %v", row.ID, err)
		}
	}
	if err := dao.DB.WithContext(ctx).Create(&entity.UserTenant{
		ID:        "ut-agent-team",
		UserID:    "member-1",
		TenantID:  "owner-1",
		Role:      "normal",
		InvitedBy: "owner-1",
		Status:    &status,
	}).Error; err != nil {
		t.Fatalf("failed to seed user tenant: %v", err)
	}

	memberCtx := serviceTestContext(t, "member-1", "owner-1", "owner-1")
	samePermission := " TEAM "
	if err := NewAgentService().UpdateAgent(memberCtx, "canvas-team-edit", map[string]interface{}{
		"description": "member edit",
		"permission":  samePermission,
	}); err == nil {
		t.Fatal("UpdateAgent allowed a team member to update agent settings")
	}

	if err := NewAgentService().UpdateAgent(memberCtx, "canvas-team-edit", map[string]interface{}{
		"title": "Owner Duplicate",
	}); err == nil {
		t.Fatal("UpdateAgent allowed a team member to change the title")
	}

	ownerCtx := serviceTestContext(t, "owner-1", "owner-1", "member-1")
	nextPermission := "me"
	if err := NewAgentService().UpdateAgent(memberCtx, "canvas-team-edit", map[string]interface{}{
		"permission": nextPermission,
	}); err == nil {
		t.Fatal("UpdateAgent allowed shared member to change canvas permission")
	}
	var canvas entity.UserCanvas
	if err := dao.DB.WithContext(ctx).Where("id = ?", "canvas-team-edit").Take(&canvas).Error; err != nil {
		t.Fatalf("reload canvas: %v", err)
	}
	if canvas.Permission != string(entity.TenantPermissionTeam) {
		t.Fatalf("canvas permission = %q, want unchanged %q", canvas.Permission, entity.TenantPermissionTeam)
	}
	if err := NewAgentService().UpdateAgent(ownerCtx, "canvas-team-edit", map[string]interface{}{
		"description": "owner edit",
	}); err != nil {
		t.Fatalf("canvas owner could not update settings: %v", err)
	}
	if err := NewAgentService().UpdateAgent(ownerCtx, "canvas-team-edit", map[string]interface{}{
		"title": "Owner Duplicate",
	}); err == nil || err.Error() != "Owner Duplicate already exists." {
		t.Fatalf("UpdateAgent duplicate title error = %v, want Owner Duplicate already exists.", err)
	}
	if err := NewAgentService().UpdateAgent(ownerCtx, "canvas-team-edit", map[string]interface{}{
		"permission": nextPermission,
	}); err != nil {
		t.Fatalf("canvas owner could not change permission: %v", err)
	}
}

func TestUpdateAgentRejectsDuplicateTitleInDestinationCategory(t *testing.T) {
	setupAgentSessionServiceTest(t)
	ctx := serviceTestContext(t, "user-1", "user-1")

	if err := dao.DB.WithContext(ctx).Create(&entity.UserCanvas{
		ID:             "canvas-source-category",
		UserID:         "user-1",
		Title:          sptr("Source Title"),
		CanvasCategory: "agent_canvas",
		DSL:            entity.JSONMap{},
	}).Error; err != nil {
		t.Fatalf("failed to seed source agent: %v", err)
	}
	if err := dao.DB.WithContext(ctx).Create(&entity.UserCanvas{
		ID:             "canvas-destination-duplicate",
		UserID:         "user-1",
		Title:          sptr("Duplicate Title"),
		CanvasCategory: "dataflow_canvas",
		DSL:            entity.JSONMap{},
	}).Error; err != nil {
		t.Fatalf("failed to seed duplicate agent: %v", err)
	}

	err := NewAgentService().UpdateAgent(ctx, "canvas-source-category", map[string]interface{}{
		"title":           "Duplicate Title",
		"canvas_category": "dataflow_canvas",
	})
	if err == nil || err.Error() != "Duplicate Title already exists." {
		t.Fatalf("UpdateAgent error = %v, want Duplicate Title already exists.", err)
	}
}

func TestUpdateAgentRejectsCategoryOnlyDuplicateTitleInDestinationCategory(t *testing.T) {
	setupAgentSessionServiceTest(t)

	if err := dao.DB.Create(&entity.UserCanvas{
		ID:             "canvas-category-only-source",
		UserID:         "user-1",
		Title:          sptr("Shared Title"),
		CanvasCategory: "agent_canvas",
		DSL:            entity.JSONMap{},
	}).Error; err != nil {
		t.Fatalf("failed to seed source agent: %v", err)
	}
	if err := dao.DB.Create(&entity.UserCanvas{
		ID:             "canvas-category-only-duplicate",
		UserID:         "user-1",
		Title:          sptr("Shared Title"),
		CanvasCategory: "dataflow_canvas",
		DSL:            entity.JSONMap{},
	}).Error; err != nil {
		t.Fatalf("failed to seed duplicate agent: %v", err)
	}

	ctx := serviceTestContext(t, "user-1", "user-1")
	err := NewAgentService().UpdateAgent(ctx, "canvas-category-only-source", map[string]interface{}{
		"canvas_category": "dataflow_canvas",
	})
	if err == nil || err.Error() != "Shared Title already exists." {
		t.Fatalf("UpdateAgent error = %v, want Shared Title already exists.", err)
	}
}

func TestUpdateAgentAllowsCaseOnlyTitleChange(t *testing.T) {
	setupAgentSessionServiceTest(t)
	ctx := serviceTestContext(t, "user-1", "user-1")

	if err := dao.DB.WithContext(ctx).Create(&entity.UserCanvas{
		ID:             "canvas-case-only-title",
		UserID:         "user-1",
		Title:          sptr("Case Title"),
		CanvasCategory: "agent_canvas",
		DSL:            entity.JSONMap{},
	}).Error; err != nil {
		t.Fatalf("failed to seed agent: %v", err)
	}

	if err := NewAgentService().UpdateAgent(ctx, "canvas-case-only-title", map[string]interface{}{
		"title": "case title",
	}); err != nil {
		t.Fatalf("UpdateAgent failed for case-only title change: %v", err)
	}

	persisted, err := dao.NewUserCanvasDAO().GetByID(ctx, dao.DB, "canvas-case-only-title")
	if err != nil {
		t.Fatalf("failed to reload agent: %v", err)
	}
	if persisted.Title == nil || *persisted.Title != "case title" {
		t.Fatalf("persisted title = %v, want %q", persisted.Title, "case title")
	}
}

func TestCreateAgentDedupesDuplicateTitle(t *testing.T) {
	setupAgentSessionServiceTest(t)
	ctx := seedAgentServiceCreateContext(t)

	if err := dao.DB.WithContext(ctx).Create(&entity.UserCanvas{
		ID:             "canvas-dup-title",
		UserID:         "user-1",
		Title:          sptr("Dup Title"),
		CanvasCategory: "agent_canvas",
		DSL:            entity.JSONMap{},
	}).Error; err != nil {
		t.Fatalf("failed to seed agent: %v", err)
	}

	row, code, err := NewAgentService().CreateAgent(ctx, &CreateAgentRequest{
		Title: sptr("Dup Title"),
		DSL:   entity.JSONMap{},
	})
	if err != nil {
		t.Fatalf("expected deduped create to succeed, got %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("expected success code, got %d", code)
	}
	if row.Title == nil || *row.Title != "Dup Title(1)" {
		t.Fatalf("created title = %v, want %q", row.Title, "Dup Title(1)")
	}

	var created entity.UserCanvas
	if err := dao.DB.WithContext(ctx).Where("user_id = ? AND title = ?", "user-1", "Dup Title(1)").First(&created).Error; err != nil {
		t.Fatalf("expected a persisted agent named %q: %v", "Dup Title(1)", err)
	}
}

func seedAgentServiceCreateContext(t *testing.T) context.Context {
	t.Helper()
	active := string(entity.StatusValid)
	if err := dao.DB.Create(&entity.Tenant{ID: "tenant-agent", ParserIDs: ""}).Error; err != nil {
		t.Fatalf("create agent Tenant: %v", err)
	}
	if err := dao.DB.Create(&entity.User{ID: "user-1", Email: "user-1@example.test", Nickname: "user-1"}).Error; err != nil {
		t.Fatalf("create agent owner: %v", err)
	}
	if err := dao.DB.Create(&entity.UserTenant{
		ID: "agent-owner-link", UserID: "user-1", TenantID: "tenant-agent", Role: string(permission.RoleOwner), Status: &active,
	}).Error; err != nil {
		t.Fatalf("create agent owner membership: %v", err)
	}
	for _, statement := range []string{
		`CREATE TABLE permission (
			id TEXT PRIMARY KEY, member_id TEXT, group_id TEXT, tenant_id TEXT NOT NULL,
			resource_type TEXT NOT NULL, resource_id TEXT, permission INTEGER NOT NULL DEFAULT 0,
			status TEXT, create_time INTEGER, create_date DATETIME, update_time INTEGER, update_date DATETIME
		)`,
		`CREATE TABLE permission_change_log (
			id TEXT PRIMARY KEY, tenant_id TEXT NOT NULL, operator_id TEXT NOT NULL,
			target_type TEXT NOT NULL, target_id TEXT NOT NULL, resource_type TEXT NOT NULL,
			resource_id TEXT NOT NULL, old_permission INTEGER NOT NULL DEFAULT 0,
			new_permission INTEGER NOT NULL DEFAULT 0, action_type TEXT NOT NULL, reason TEXT,
			event_type TEXT NOT NULL DEFAULT '', actor_user_id TEXT,
			scope_type TEXT NOT NULL DEFAULT 'tenant', before_data TEXT, after_data TEXT,
			status TEXT, create_time INTEGER, create_date DATETIME, update_time INTEGER, update_date DATETIME
		)`,
	} {
		if err := dao.DB.Exec(statement).Error; err != nil {
			t.Fatalf("create Agent permission test table: %v", err)
		}
	}
	return permission.WithIdentity(t.Context(), "user-1", "tenant-agent")
}

func TestCreateAgentRejectsOverlongTitle(t *testing.T) {
	setupAgentSessionServiceTest(t)
	ctx := seedAgentServiceCreateContext(t)

	title := strings.Repeat("a", common.NameLimit255+1)
	row, code, err := NewAgentService().CreateAgent(ctx, &CreateAgentRequest{
		Title: &title,
		DSL:   entity.JSONMap{},
	})
	if row != nil || code != common.CodeArgumentError || err == nil {
		t.Fatalf("CreateAgent overlong title = (%+v, %d, %v), want argument error", row, code, err)
	}
}

func TestUpdateAgentRejectsOverlongTitle(t *testing.T) {
	setupAgentSessionServiceTest(t)
	ctx := serviceTestContext(t, "user-1", "user-1")

	if err := dao.DB.WithContext(ctx).Create(&entity.UserCanvas{
		ID:             "canvas-overlong-title",
		UserID:         "user-1",
		Title:          sptr("Short Title"),
		CanvasCategory: "agent_canvas",
		DSL:            entity.JSONMap{},
	}).Error; err != nil {
		t.Fatalf("failed to seed agent: %v", err)
	}

	err := NewAgentService().UpdateAgent(ctx, "canvas-overlong-title", map[string]interface{}{
		"title": strings.Repeat("a", common.NameLimit255+1),
	})
	if err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Fatalf("UpdateAgent overlong title error = %v, want length error", err)
	}
}

func TestUpdateAgentRejectsOverlongAlias(t *testing.T) {
	setupAgentSessionServiceTest(t)
	ctx := serviceTestContext(t, "user-1", "user-1")

	if err := dao.DB.WithContext(ctx).Create(&entity.UserCanvas{
		ID:             "canvas-overlong-alias",
		UserID:         "user-1",
		Title:          sptr("Short Title"),
		CanvasCategory: "agent_canvas",
		DSL:            entity.JSONMap{},
	}).Error; err != nil {
		t.Fatalf("failed to seed agent: %v", err)
	}

	err := NewAgentService().UpdateAgent(ctx, "canvas-overlong-alias", map[string]interface{}{
		"alias": strings.Repeat("a", common.NameLimit255+1),
	})
	if err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Fatalf("UpdateAgent overlong alias error = %v, want length error", err)
	}
}

func TestBuildVersionTitleRespectsColumnWidth(t *testing.T) {
	got := buildVersionTitle(strings.Repeat("a", common.NameLimit255), time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	if length := utf8.RuneCountInString(got); length > common.VersionTitleLimit {
		t.Fatalf("buildVersionTitle length = %d, want <= %d", length, common.VersionTitleLimit)
	}
}

func TestCreateAgentRequiresAuthenticatedUserID(t *testing.T) {
	row, code, err := NewAgentService().CreateAgent(t.Context(), &CreateAgentRequest{
		Title: sptr("Agent"),
		DSL:   entity.JSONMap{},
	})
	if row != nil || code != common.CodeUnauthorized || err == nil {
		t.Fatalf("CreateAgent without user ID = (%+v, %d, %v), want unauthorized", row, code, err)
	}
}

func TestUpdateAgentPersistsDSLAsJSONMap(t *testing.T) {
	setupAgentSessionServiceTest(t)

	ctx := serviceTestContext(t, "user-1", "user-1")
	if err := dao.DB.WithContext(ctx).Create(&entity.UserCanvas{
		ID:             "canvas-dsl-update",
		UserID:         "user-1",
		Title:          sptr("DSL Agent"),
		CanvasCategory: "agent_canvas",
		DSL:            entity.JSONMap{},
	}).Error; err != nil {
		t.Fatalf("failed to seed agent: %v", err)
	}

	err := NewAgentService().UpdateAgent(ctx, "canvas-dsl-update", map[string]interface{}{
		"dsl": map[string]interface{}{
			"graph": map[string]interface{}{
				"nodes": []interface{}{map[string]interface{}{"id": "begin"}},
				"edges": []interface{}{},
			},
			"components": map[string]interface{}{
				"begin": map[string]interface{}{
					"obj": map[string]interface{}{"component_name": "Begin"},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("UpdateAgent failed: %v", err)
	}

	persisted, err := dao.NewUserCanvasDAO().GetByID(ctx, dao.DB, "canvas-dsl-update")
	if err != nil {
		t.Fatalf("failed to reload agent: %v", err)
	}
	if _, ok := persisted.DSL["graph"]; !ok {
		t.Fatalf("DSL graph was not persisted: %#v", persisted.DSL)
	}
}

func TestUpdateAgentDSLCreatesAndReplacesDraftVersion(t *testing.T) {
	setupAgentSessionServiceTest(t)

	ctx := serviceTestContext(t, "user-1", "user-1")
	if err := dao.DB.WithContext(ctx).Where("id = ?", "user-1").FirstOrCreate(&entity.User{ID: "user-1", Nickname: "owner", Email: "owner@test.com"}).Error; err != nil {
		t.Fatalf("failed to seed user: %v", err)
	}
	if err := dao.DB.WithContext(ctx).Model(&entity.User{}).Where("id = ?", "user-1").Update("nickname", "owner").Error; err != nil {
		t.Fatalf("failed to set user nickname: %v", err)
	}
	if err := dao.DB.WithContext(ctx).Create(&entity.UserCanvas{
		ID:             "canvas-version-draft",
		UserID:         "user-1",
		Title:          sptr("Draft Agent"),
		CanvasCategory: "agent_canvas",
		DSL:            entity.JSONMap{},
	}).Error; err != nil {
		t.Fatalf("failed to seed agent: %v", err)
	}

	patch := map[string]interface{}{
		"title": "Draft Agent",
		"dsl": map[string]interface{}{
			"graph": map[string]interface{}{
				"nodes": []interface{}{map[string]interface{}{"id": "begin"}},
				"edges": []interface{}{},
			},
			"components": map[string]interface{}{
				"begin": map[string]interface{}{
					"obj": map[string]interface{}{"component_name": "Begin"},
				},
			},
		},
	}
	if err := NewAgentService().UpdateAgent(ctx, "canvas-version-draft", patch); err != nil {
		t.Fatalf("first UpdateAgent failed: %v", err)
	}
	secondPatch := map[string]interface{}{
		"title": "Renamed Agent",
		"dsl":   patch["dsl"],
	}
	if err := NewAgentService().UpdateAgent(ctx, "canvas-version-draft", secondPatch); err != nil {
		t.Fatalf("second UpdateAgent failed: %v", err)
	}

	versions, err := dao.NewUserCanvasVersionDAO().ListByCanvasID(ctx, dao.DB, "canvas-version-draft")
	if err != nil {
		t.Fatalf("failed to list versions: %v", err)
	}
	// v5.2 §5.1: a manual Save always INSERTs a new version, even when the DSL
	// is identical to the previous one (no same-DSL in-place refresh dedup).
	if len(versions) != 2 {
		t.Fatalf("expected every manual save to mint a new version, got %d versions", len(versions))
	}
	// create_time may tie within the same second, so select the version from the
	// second ("Renamed Agent") save by its title instead of relying on list order.
	var latest *entity.UserCanvasVersion
	for _, v := range versions {
		if v.Title != nil && strings.HasPrefix(*v.Title, "Renamed Agent_") {
			latest = v
		}
	}
	if latest == nil {
		t.Fatalf("could not find the renamed-agent version among %d versions", len(versions))
	}
	if latest.Title == nil || !strings.HasPrefix(*latest.Title, "Renamed Agent_") {
		t.Fatalf("unexpected version title: %v", latest.Title)
	}
	var release bool
	if err = dao.DB.WithContext(ctx).Table("user_canvas_version").Select("release").Where("id = ?", latest.ID).Scan(&release).Error; err != nil {
		t.Fatalf("failed to read release flag: %v", err)
	}
	if release {
		t.Fatal("draft update saved a released version")
	}
}

func TestUpdateAgentReleaseTrueMarksCanvasAndVersionReleased(t *testing.T) {
	setupAgentSessionServiceTest(t)

	if err := dao.DB.Create(&entity.User{ID: "user-1", Nickname: "owner", Email: "owner@test.com"}).Error; err != nil {
		t.Fatalf("failed to seed user: %v", err)
	}
	if err := dao.DB.Create(&entity.UserCanvas{
		ID:             "canvas-update-release",
		UserID:         "user-1",
		Title:          sptr("Release Agent"),
		CanvasCategory: "agent_canvas",
		DSL:            entity.JSONMap{},
	}).Error; err != nil {
		t.Fatalf("failed to seed agent: %v", err)
	}

	ctx := serviceTestContext(t, "user-1", "user-1")
	// The front-end publish flow sends release as the string "true".
	if err := NewAgentService().UpdateAgent(ctx, "canvas-update-release", map[string]interface{}{
		"title":   "Release Agent",
		"release": "true",
		"dsl": map[string]interface{}{
			"graph": map[string]interface{}{
				"nodes": []interface{}{map[string]interface{}{"id": "begin"}},
				"edges": []interface{}{},
			},
			"components": map[string]interface{}{
				"begin": map[string]interface{}{
					"obj": map[string]interface{}{"component_name": "Begin"},
				},
			},
		},
	}); err != nil {
		t.Fatalf("UpdateAgent failed: %v", err)
	}
	persisted, err := dao.NewUserCanvasDAO().GetByID(ctx, dao.DB, "canvas-update-release")
	if err != nil {
		t.Fatalf("failed to reload agent: %v", err)
	}
	if !persisted.Release {
		t.Fatal("canvas release flag was not set after publish update")
	}
	versions, err := dao.NewUserCanvasVersionDAO().ListByCanvasID(ctx, dao.DB, "canvas-update-release")
	if err != nil {
		t.Fatalf("failed to list versions: %v", err)
	}
	if len(versions) != 1 {
		t.Fatalf("expected 1 version, got %d", len(versions))
	}
	if !versions[0].Release {
		t.Fatal("version created by publish update is not marked released")
	}
	lastPublishTime, err := NewAgentService().GetLastPublishTime(ctx, "canvas-update-release")
	if err != nil {
		t.Fatalf("GetLastPublishTime failed: %v", err)
	}
	if lastPublishTime == nil {
		t.Fatal("GetLastPublishTime returned nil after publish")
	}
	if versions[0].UpdateTime == nil || *lastPublishTime != *versions[0].UpdateTime {
		t.Fatalf("last publish time = %v, want version update_time %v", lastPublishTime, versions[0].UpdateTime)
	}
}

func TestUpdateAgentWithoutReleaseKeepsCanvasUnreleased(t *testing.T) {
	setupAgentSessionServiceTest(t)

	if err := dao.DB.Create(&entity.User{ID: "user-1", Nickname: "owner", Email: "owner@test.com"}).Error; err != nil {
		t.Fatalf("failed to seed user: %v", err)
	}
	if err := dao.DB.Create(&entity.UserCanvas{
		ID:             "canvas-update-draft",
		UserID:         "user-1",
		Title:          sptr("Draft Agent"),
		CanvasCategory: "agent_canvas",
		DSL:            entity.JSONMap{},
		Release:        true,
	}).Error; err != nil {
		t.Fatalf("failed to seed agent: %v", err)
	}

	// Python parity: update_agent coerces a missing release to False and
	// always writes it back to the canvas row.
	ctx := serviceTestContext(t, "user-1", "user-1")
	if err := NewAgentService().UpdateAgent(ctx, "canvas-update-draft", map[string]interface{}{
		"title": "Draft Agent",
		"dsl": map[string]interface{}{
			"graph": map[string]interface{}{
				"nodes": []interface{}{map[string]interface{}{"id": "begin"}},
				"edges": []interface{}{},
			},
			"components": map[string]interface{}{
				"begin": map[string]interface{}{
					"obj": map[string]interface{}{"component_name": "Begin"},
				},
			},
		},
	}); err != nil {
		t.Fatalf("UpdateAgent failed: %v", err)
	}
	persisted, err := dao.NewUserCanvasDAO().GetByID(ctx, dao.DB, "canvas-update-draft")
	if err != nil {
		t.Fatalf("failed to reload agent: %v", err)
	}
	if persisted.Release {
		t.Fatal("canvas release flag should be reset to false when release is absent")
	}
	if lastPublishTime, err := NewAgentService().GetLastPublishTime(ctx, "canvas-update-draft"); err != nil {
		t.Fatalf("GetLastPublishTime failed: %v", err)
	} else if lastPublishTime != nil {
		t.Fatalf("GetLastPublishTime = %v, want nil without released version", lastPublishTime)
	}
}

func TestListAgentsIncludesReleaseTime(t *testing.T) {
	setupAgentSessionServiceTest(t)

	if err := dao.DB.Create(&entity.User{ID: "user-1", Nickname: "owner", Email: "owner@test.com"}).Error; err != nil {
		t.Fatalf("failed to seed user: %v", err)
	}
	createAgentSessionTestCanvas(t, "canvas-listed-released", "user-1")
	createAgentSessionTestCanvas(t, "canvas-listed-draft", "user-1")

	releaseTime := int64(1753335149000)
	if err := dao.DB.Create(&entity.UserCanvasVersion{
		ID:           "version-listed-released",
		UserCanvasID: "canvas-listed-released",
		Title:        sptr("owner_Test Agent_2026-07-24 00:00:00"),
		Release:      true,
		DSL:          entity.JSONMap{},
		BaseModel:    entity.BaseModel{CreateTime: &releaseTime},
	}).Error; err != nil {
		t.Fatalf("failed to seed released version: %v", err)
	}
	ctx := serviceTestContext(t, "user-1", "user-1")
	resp, code, err := NewAgentService().ListAgents(ctx, "", 1, 30, []dao.OrderTerm{{Column: "create_time", Desc: true}}, nil, "", "", nil, 0)
	if err != nil || code != common.CodeSuccess {
		t.Fatalf("ListAgents failed: code=%v err=%v", code, err)
	}

	var released, draft *AgentItem
	for _, raw := range resp.Canvas {
		var item AgentItem
		if err := json.Unmarshal(raw, &item); err != nil {
			t.Fatalf("unmarshal canvas item: %v", err)
		}
		switch item.ID {
		case "canvas-listed-released":
			released = &item
		case "canvas-listed-draft":
			draft = &item
		}
	}
	if released == nil || draft == nil {
		t.Fatalf("expected both canvases in list, got %s", resp.Canvas)
	}
	if released.ReleaseTime == nil || *released.ReleaseTime != releaseTime {
		t.Fatalf("ReleaseTime = %v, want %d", released.ReleaseTime, releaseTime)
	}
	if draft.ReleaseTime != nil {
		t.Fatalf("draft canvas ReleaseTime = %v, want nil", draft.ReleaseTime)
	}
}

// TestListAgents_MultiCategoryFilter verifies that a comma-separated
// canvas_category query (the agents page multi-select filter) returns the
// union of the selected categories instead of an exact string match.
func TestListAgents_MultiCategoryFilter(t *testing.T) {
	setupAgentSessionServiceTest(t)

	if err := dao.DB.Create(&entity.User{ID: "user-1", Nickname: "owner", Email: "owner@test.com"}).Error; err != nil {
		t.Fatalf("failed to seed user: %v", err)
	}
	canvases := []entity.UserCanvas{
		{ID: "canvas-wf-1", UserID: "user-1", Title: sptr("Workflow One"), CanvasCategory: "agent_canvas"},
		{ID: "canvas-wf-2", UserID: "user-1", Title: sptr("Workflow Two"), CanvasCategory: "agent_canvas"},
		{ID: "canvas-df-1", UserID: "user-1", Title: sptr("Pipeline One"), CanvasCategory: "dataflow_canvas"},
	}
	for i := range canvases {
		if err := dao.DB.Create(&canvases[i]).Error; err != nil {
			t.Fatalf("failed to create canvas %s: %v", canvases[i].ID, err)
		}
	}

	ctx := serviceTestContext(t, "user-1", "user-1")
	resp, code, err := NewAgentService().ListAgents(ctx, "", 1, 30, []dao.OrderTerm{{Column: "create_time", Desc: true}}, nil, "dataflow_canvas,agent_canvas", "", nil, 0)
	if err != nil || code != common.CodeSuccess {
		t.Fatalf("ListAgents failed: code=%v err=%v", code, err)
	}
	if resp.Total != 3 || len(resp.Canvas) != 3 {
		t.Fatalf("multi-category filter returned total=%d rows=%d, want 3/3", resp.Total, len(resp.Canvas))
	}

	single, code, err := NewAgentService().ListAgents(ctx, "", 1, 30, []dao.OrderTerm{{Column: "create_time", Desc: true}}, nil, "agent_canvas", "", nil, 0)
	if err != nil || code != common.CodeSuccess {
		t.Fatalf("ListAgents (single category) failed: code=%v err=%v", code, err)
	}
	if single.Total != 2 || len(single.Canvas) != 2 {
		t.Fatalf("single-category filter returned total=%d rows=%d, want 2/2", single.Total, len(single.Canvas))
	}
}

// TestListAgents_MergesCompilationTemplateGroups verifies that a compilation
// template group owned by the caller appears in the merged /agents list
// (no canvas_category filter), carrying the "compilation_template_group" type
// discriminator and its title = name. Groups owned by another user or tenant
// must NOT leak in.
func TestListAgents_MergesCompilationTemplateGroups(t *testing.T) {
	setupAgentSessionServiceTest(t)

	base := time.Now().UnixMilli()
	groupUpdate := base + 1000  // group updated most recently
	canvasUpdate := base + 5000 // agent updated most recently
	if err := dao.DB.Create(&entity.User{ID: "user-1", Nickname: "owner", Email: "owner@test.com"}).Error; err != nil {
		t.Fatalf("failed to seed user: %v", err)
	}
	// Agent updated most recently (canvasUpdate > groupUpdate).
	if err := dao.DB.Create(&entity.UserCanvas{
		ID: "canvas-1", UserID: "user-1", TenantID: sptr("tenant-1"), Title: sptr("Agent canvas"),
		CanvasCategory: "agent_canvas",
		BaseModel:      entity.BaseModel{CreateTime: &canvasUpdate, UpdateTime: &canvasUpdate},
	}).Error; err != nil {
		t.Fatalf("failed to seed agent: %v", err)
	}
	if err := dao.DB.AutoMigrate(&entity.Tenant{}); err != nil {
		t.Fatalf("failed to migrate Tenant: %v", err)
	}
	valid := string(entity.StatusValid)
	if err := dao.DB.Create(&entity.Tenant{ID: "tenant-1", Status: &valid}).Error; err != nil {
		t.Fatalf("failed to seed tenant: %v", err)
	}
	if err := dao.DB.Create(&entity.UserTenant{
		ID: "agent-list-owner-membership", UserID: "user-1", TenantID: "tenant-1",
		Role: string(permission.RoleOwner), Status: &valid,
	}).Error; err != nil {
		t.Fatalf("failed to seed owner membership: %v", err)
	}
	// The caller's own group (must appear), updated before the canvas.
	createAgentSessionTestCompilationGroup(t, "group-own", "user-1", "tenant-1", groupUpdate)
	// An unowned group with empty tenant_id (must NOT appear).
	if err := dao.DB.Create(&entity.CompilationTemplateGroup{
		ID: "group-builtin", TenantID: "", Name: "Built-in templates",
		Scope: "file", BaseModel: entity.BaseModel{CreateTime: &base},
	}).Error; err != nil {
		t.Fatalf("failed to seed builtin group: %v", err)
	}

	resp, code, err := NewAgentService().ListAgents(serviceTestContext(t, "user-1", "tenant-1"), "", 1, 30, []dao.OrderTerm{{Column: "create_time", Desc: true}}, nil, "", "", nil, 0)
	if err != nil || code != common.CodeSuccess {
		t.Fatalf("ListAgents failed: code=%v err=%v", code, err)
	}

	var sawAgent, sawOwnGroup, sawBuiltin bool
	var prevCat, prevName string
	orderOK := true
	for i, raw := range resp.Canvas {
		var item map[string]interface{}
		if err := json.Unmarshal(raw, &item); err != nil {
			t.Fatalf("unmarshal canvas item: %v", err)
		}
		// Sort category: agents carry canvas_category; groups are classified by
		// the "compilation_template_group" type discriminator (mirroring the
		// frontend AgentListItem union).
		cat := "agent"
		if item["type"] == AgentItemTypeGroup {
			cat = CompilationTemplateGroupCategory
		} else if cc, ok := item["canvas_category"].(string); ok {
			cat = cc
		}
		name, _ := item["title"].(string)
		if i > 0 {
			if cat < prevCat || (cat == prevCat && strings.ToLower(name) < strings.ToLower(prevName)) {
				orderOK = false
			}
		}
		prevCat, prevName = cat, name
		switch item["type"] {
		case AgentItemTypeAgent:
			if item["id"] == "canvas-1" {
				sawAgent = true
			}
		case AgentItemTypeGroup:
			if item["id"] == "group-own" {
				sawOwnGroup = true
				if item["title"] != "own-group" || item["name"] != "own-group" {
					t.Errorf("group title/name = %v/%v, want own-group", item["title"], item["name"])
				}
				if item["templates"] == nil {
					t.Errorf("group item missing templates")
				}
			}
			if item["id"] == "group-builtin" {
				sawBuiltin = true
			}
		}
	}
	if !sawAgent {
		t.Fatal("agent canvas-1 not in merged list")
	}
	if !sawOwnGroup {
		t.Fatal("caller's compilation template group not in merged list")
	}
	if sawBuiltin {
		t.Fatal("built-in catalogue group leaked into merged list")
	}
	if !orderOK {
		t.Fatal("merged list is not ordered by (canvas_category, name) ascending")
	}
	// agent_canvas < compilation_template_group, so the canvas must be first.
	var first map[string]interface{}
	if err := json.Unmarshal(resp.Canvas[0], &first); err != nil {
		t.Fatalf("unmarshal first item: %v", err)
	}
	if first["id"] != "canvas-1" {
		t.Fatalf("first merged item = %v, want canvas-1 (agent_canvas category)", first["id"])
	}
}

func TestListAgents_MergedPagesKeepTimestampTiesAndTotal(t *testing.T) {
	setupAgentSessionServiceTest(t)
	const userID, tenantID = "user-1", "tenant-1"
	ctx := serviceTestContext(t, userID, tenantID)
	for _, row := range []struct {
		id   string
		time *int64
	}{
		{"canvas-a", new(int64(-1))}, {"canvas-b", nil}, {"canvas-c", new(int64(0))},
		{"group-a", new(int64(-2))}, {"group-b", new(int64(0))}, {"group-c", new(int64(9))},
	} {
		var model any
		if strings.HasPrefix(row.id, "canvas") {
			createAgentSessionTestCanvas(t, row.id, userID)
			model = &entity.UserCanvas{}
		} else {
			createAgentSessionTestCompilationGroup(t, row.id, userID, tenantID, 10)
			model = &entity.CompilationTemplateGroup{}
		}
		fields := map[string]any{"create_time": 10, "update_time": row.time}
		if strings.HasPrefix(row.id, "canvas") {
			fields["tenant_id"] = tenantID
		}
		if err := dao.DB.Model(model).Where("id = ?", row.id).UpdateColumns(fields).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		terms []dao.OrderTerm
		want  []string
	}{
		{nil, []string{"group-a", "canvas-a", "canvas-b", "canvas-c", "group-b", "group-c"}},
		{[]dao.OrderTerm{{Column: "update_time", Desc: true}}, []string{"group-c", "canvas-c", "canvas-b", "group-b", "canvas-a", "group-a"}},
		{[]dao.OrderTerm{{Column: "create_time"}, {Column: "id", Desc: true}}, []string{"canvas-c", "canvas-b", "canvas-a", "group-a", "group-b", "group-c"}},
	} {
		for page := 1; page <= 4; page++ {
			resp, code, err := NewAgentService().ListAgents(ctx, "", page, 2, tc.terms, nil, "", "", nil, 0)
			if err != nil || code != common.CodeSuccess {
				t.Fatalf("page %d with %v: code=%v, err=%v", page, tc.terms, code, err)
			}
			var got []string
			for _, raw := range resp.Canvas {
				var row struct{ ID string }
				if err := json.Unmarshal(raw, &row); err != nil {
					t.Fatal(err)
				}
				got = append(got, row.ID)
			}
			var want []string
			if start := (page - 1) * 2; start < len(tc.want) {
				want = tc.want[start:min(start+2, len(tc.want))]
			}
			if resp.Total != 6 || !reflect.DeepEqual(got, want) {
				t.Fatalf("page %d with %v: got %v, total %d; want %v, total 6", page, tc.terms, got, resp.Total, want)
			}
		}
	}
}

func TestMergedAgentsPaginationRejectsOverflow(t *testing.T) {
	setupAgentSessionServiceTest(t)
	ctx := serviceTestContext(t, "user-1", "user-1")
	createAgentSessionTestCanvas(t, "canvas", "user-1")
	createAgentSessionTestCompilationGroup(t, "group", "user-1", "user-1", 10)
	for _, category := range []string{"", CompilationTemplateGroupCategory} {
		resp, code, err := NewAgentService().ListAgents(ctx, "", 1<<40, 1<<40, nil, nil, category, "", nil, 0)
		if err != nil || code != common.CodeSuccess || len(resp.Canvas) != 0 || resp.Total == 0 {
			t.Fatalf("overflow page for category %q: response=%+v code=%v err=%v", category, resp, code, err)
		}
	}
}

func createAgentSessionTestCompilationGroup(t *testing.T, id, ownerUserID, tenantID string, now int64) {
	t.Helper()
	if err := dao.DB.Create(&entity.CompilationTemplateGroup{
		ID: id, UserID: ownerUserID, TenantID: tenantID, Name: "own-group", Scope: "file",
		BaseModel: entity.BaseModel{CreateTime: &now, UpdateTime: &now},
	}).Error; err != nil {
		t.Fatalf("failed to seed group %s: %v", id, err)
	}
	if err := dao.DB.Create(&entity.CompilationTemplate{
		ID: id + "-tpl", GroupID: &id, Name: "tree tpl", Kind: "tree",
		Config:    entity.JSONMap{},
		BaseModel: entity.BaseModel{CreateTime: &now},
	}).Error; err != nil {
		t.Fatalf("failed to seed template for %s: %v", id, err)
	}
}

func TestPublishAgentUpdatesCanvasAndReleasedVersion(t *testing.T) {
	setupAgentSessionServiceTest(t)

	ctx := serviceTestContext(t, "user-1", "user-1")
	if err := dao.DB.WithContext(ctx).Where("id = ?", "user-1").FirstOrCreate(&entity.User{ID: "user-1", Nickname: "owner", Email: "owner@test.com"}).Error; err != nil {
		t.Fatalf("failed to seed user: %v", err)
	}
	if err := dao.DB.WithContext(ctx).Model(&entity.User{}).Where("id = ?", "user-1").Update("nickname", "owner").Error; err != nil {
		t.Fatalf("failed to set user nickname: %v", err)
	}
	initialDSL := entity.JSONMap{
		"components": map[string]any{},
	}
	if err := dao.DB.WithContext(ctx).Create(&entity.UserCanvas{
		ID:             "canvas-publish",
		UserID:         "user-1",
		Title:          sptr("Draft Agent"),
		CanvasCategory: "agent_canvas",
		DSL:            initialDSL,
	}).Error; err != nil {
		t.Fatalf("failed to seed agent: %v", err)
	}

	description := "published description"
	publishTitle := "  Published Agent  "
	publishDSL := entity.JSONMap{
		"graph": map[string]any{
			"nodes": []any{map[string]any{"id": "begin"}},
			"edges": []any{},
		},
		"components": map[string]any{
			"begin": map[string]any{
				"obj": map[string]any{"component_name": "Begin"},
			},
		},
	}
	row, err := NewAgentService().PublishAgent(ctx, "canvas-publish", &PublishAgentRequest{
		Title:       &publishTitle,
		Description: &description,
		DSL:         publishDSL,
	})
	if err != nil {
		t.Fatalf("PublishAgent failed: %v", err)
	}
	if row == nil {
		t.Fatal("PublishAgent returned nil version")
	}
	if !row.Release {
		t.Fatal("published version release flag is false")
	}
	if row.Description == nil || *row.Description != description {
		t.Fatalf("published version description = %v", row.Description)
	}
	if row.Title == nil || !strings.HasPrefix(*row.Title, "Published Agent_") {
		t.Fatalf("unexpected published version title: %v", row.Title)
	}

	persisted, err := dao.NewUserCanvasDAO().GetByID(ctx, dao.DB, "canvas-publish")
	if err != nil {
		t.Fatalf("failed to reload agent: %v", err)
	}
	if !persisted.Release {
		t.Fatal("publish did not mark canvas released")
	}
	if persisted.Title == nil || *persisted.Title != "Published Agent" {
		t.Fatalf("published canvas title = %v", persisted.Title)
	}
	if persisted.Description == nil || *persisted.Description != description {
		t.Fatalf("published canvas description = %v", persisted.Description)
	}
	if _, ok := persisted.DSL["graph"]; !ok {
		t.Fatalf("published canvas DSL was not persisted: %#v", persisted.DSL)
	}

	versions, err := dao.NewUserCanvasVersionDAO().ListByCanvasID(ctx, dao.DB, "canvas-publish")
	if err != nil {
		t.Fatalf("failed to list versions: %v", err)
	}
	if len(versions) != 1 {
		t.Fatalf("expected one published version, got %d", len(versions))
	}
	if versions[0].ID != row.ID {
		t.Fatalf("listed version id = %q, want %q", versions[0].ID, row.ID)
	}
	if !versions[0].Release {
		t.Fatal("listed version release flag is false")
	}
}

func TestUpdateAgentDSLDoesNotOverwriteLatestReleasedVersion(t *testing.T) {
	setupAgentSessionServiceTest(t)

	ctx := t.Context()
	if err := dao.DB.WithContext(ctx).Create(&entity.User{ID: "user-1", Nickname: "owner", Email: "owner@test.com"}).Error; err != nil {
		t.Fatalf("failed to seed user: %v", err)
	}
	ctx = serviceTestContext(t, "user-1", "user-1")
	dsl := entity.JSONMap{
		"graph": map[string]any{
			"nodes": []any{map[string]any{"id": "begin"}},
			"edges": []any{},
		},
		"components": map[string]any{
			"begin": map[string]any{
				"obj": map[string]any{"component_name": "Begin"},
			},
		},
	}
	if err := dao.DB.WithContext(ctx).Create(&entity.UserCanvas{
		ID:             "canvas-released-latest",
		UserID:         "user-1",
		Title:          sptr("Released Agent"),
		CanvasCategory: "agent_canvas",
		DSL:            dsl,
	}).Error; err != nil {
		t.Fatalf("failed to seed agent: %v", err)
	}
	releasedAt := time.Now().Add(-time.Minute)
	if err := dao.DB.WithContext(ctx).Create(&entity.UserCanvasVersion{
		ID:           "released-version",
		UserCanvasID: "canvas-released-latest",
		Title:        sptr("released"),
		Release:      true,
		DSL:          dsl,
		BaseModel: entity.BaseModel{
			CreateTime: ptr(releasedAt.UnixMilli()),
			UpdateTime: ptr(releasedAt.UnixMilli()),
		},
	}).Error; err != nil {
		t.Fatalf("failed to seed released version: %v", err)
	}

	if err := NewAgentService().UpdateAgent(ctx, "canvas-released-latest", map[string]interface{}{"dsl": map[string]interface{}(dsl)}); err != nil {
		t.Fatalf("UpdateAgent failed: %v", err)
	}

	versions, err := dao.NewUserCanvasVersionDAO().ListByCanvasID(ctx, dao.DB, "canvas-released-latest")
	if err != nil {
		t.Fatalf("failed to list versions: %v", err)
	}
	if len(versions) != 2 {
		t.Fatalf("expected draft save to create a new version beside the released one, got %d", len(versions))
	}
	var releasedCount int64
	if err = dao.DB.WithContext(ctx).Table("user_canvas_version").Where("user_canvas_id = ? AND release = ?", "canvas-released-latest", true).Count(&releasedCount).Error; err != nil {
		t.Fatalf("failed to count released versions: %v", err)
	}
	if releasedCount != 1 {
		t.Fatalf("released version count = %d, want 1", releasedCount)
	}
	var draftCount int64
	if err = dao.DB.WithContext(ctx).Table("user_canvas_version").Where("user_canvas_id = ? AND release = ?", "canvas-released-latest", false).Count(&draftCount).Error; err != nil {
		t.Fatalf("failed to count draft versions: %v", err)
	}
	if draftCount != 1 {
		t.Fatalf("draft version count = %d, want 1", draftCount)
	}
}

// TestResetAgentServiceOtherTenant asserts the access-denied path:
// a canvas owned by user-2 is not visible to user-1, so the same
// not-found error type is returned. The service layer does not
// distinguish "missing" from "not yours": both surface as
// "canvas not found."
func TestResetAgentServiceOtherTenant(t *testing.T) {
	setupAgentSessionServiceTest(t)
	createAgentSessionTestCanvas(t, "canvas-1", "user-2")

	ctx := serviceTestContext(t, "user-1", "user-1")
	_, err := NewAgentService().ResetAgent(ctx, "canvas-1")
	if !errors.Is(err, dao.ErrUserCanvasNotFound) {
		t.Errorf("expected ErrUserCanvasNotFound for cross-tenant access, got %v", err)
	}
}

// TestGetAgentSession_RejectsIDOR mirrors the Python regression
// test for PR #15374: a session that exists for agent-A must NOT
// be returned when the URL path asks for agent-B. The Go
// protection is enforced inside the DAO query
// (`WHERE id = ? AND dialog_id = ?`), so the service sees nil and
// returns CodeNotFound. This is a stronger guarantee than the
// Python "post-fetch dialog_id check" — the SQL simply cannot
// return a row whose dialog_id does not match the URL.
//
// The test exercises the full service path: it constructs a
// session under agent-1, then asks the service for that session
// ID under agent-2. The service must respond with CodeNotFound
// and a nil data pointer.
func TestGetAgentSession_RejectsIDOR(t *testing.T) {
	setupAgentSessionServiceTest(t)

	createAgentSessionTestCanvas(t, "agent-1", "user-1")
	createAgentSessionTestCanvas(t, "agent-2", "user-1")
	createAgentSessionTestConversation(t, "session-1", "agent-1", "user-1", 1000)

	ctx := serviceTestContext(t, "user-1", "user-1")
	data, code, err := NewAgentService().GetAgentSession(ctx, "agent-2", "session-1", false)
	if err == nil {
		t.Fatal("expected non-nil error for cross-agent session access")
	}
	if code != common.CodeNotFound {
		t.Fatalf("expected code %d (CodeNotFound), got %d", common.CodeNotFound, code)
	}
	if data != nil {
		t.Errorf("expected nil data, got %+v", data)
	}
}

// TestGetAgentSession_SuccessWhenAgentMatches is the negative
// control: the same session ID IS returned when the URL path's
// agent_id matches the row's dialog_id. Without this, the IDOR
// test could pass trivially if the protection were too broad.
func TestGetAgentSession_SuccessWhenAgentMatches(t *testing.T) {
	setupAgentSessionServiceTest(t)

	createAgentSessionTestCanvas(t, "agent-1", "user-1")
	createAgentSessionTestConversation(t, "session-1", "agent-1", "user-1", 1000)

	ctx := serviceTestContext(t, "user-1", "user-1")
	data, code, err := NewAgentService().GetAgentSession(ctx, "agent-1", "session-1", false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("expected code %d, got %d", common.CodeSuccess, code)
	}
	if data == nil {
		t.Fatal("expected non-nil data")
	}
	if data.ID != "session-1" {
		t.Errorf("expected ID=session-1, got %s", data.ID)
	}
}

// TestDeleteAgentSessionItem_RejectsIDOR mirrors the IDOR test for
// DELETE: a session under agent-A must NOT be deleted when the URL
// path asks for agent-B. The DAO's `WHERE id = ? AND dialog_id = ?`
// is a no-op in this case (rows affected = 0), and the service
// returns (false, CodeSuccess, nil) so the API replies with an
// "empty" success rather than 404 — same trade-off the Python
// fix chose by returning the generic "Session not found!".
func TestDeleteAgentSessionItem_RejectsIDOR(t *testing.T) {
	setupAgentSessionServiceTest(t)

	createAgentSessionTestCanvas(t, "agent-1", "user-1")
	createAgentSessionTestCanvas(t, "agent-2", "user-1")
	createAgentSessionTestConversation(t, "session-1", "agent-1", "user-1", 1000)

	ctx := serviceTestContext(t, "user-1", "user-1")
	deleted, code, err := NewAgentService().DeleteAgentSessionItem(ctx, "agent-2", "session-1")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("expected code %d, got %d", common.CodeSuccess, code)
	}
	if deleted {
		t.Fatal("expected deleted=false for cross-agent delete")
	}

	// The session must still exist — the cross-agent delete was a no-op.
	verify, _, err := NewAgentService().GetAgentSession(ctx, "agent-1", "session-1", false)
	if err != nil {
		t.Fatalf("session should still exist for the legitimate owner: %v", err)
	}
	if verify == nil || verify.ID != "session-1" {
		t.Fatalf("session was deleted despite IDOR rejection: %+v", verify)
	}
}

func TestAgentHistoryRenderingMatchesPythonShapes(t *testing.T) {
	user := renderUserHistoryValue(map[string]any{
		"content": "你好",
		"count":   2,
	})
	if user != `{"content":"你好","count":2}` {
		t.Fatalf("rendered user history = %q", user)
	}

	assistant := pythonHistoryRepr(map[string]any{
		"content": "it's ready\nnext",
		"ok":      true,
	})
	want := `{'content': 'it\'s ready\nnext', 'ok': True}`
	if assistant != want {
		t.Fatalf("rendered assistant history = %q, want %q", assistant, want)
	}
}

func TestAgentRunQueryUsesConversationQueryFromNamedInputs(t *testing.T) {
	query := agentRunQuery(map[string]any{"name": "Alice", "query": "Hello"})
	if query != "Hello" {
		t.Fatalf("query = %v, want Hello", query)
	}
}

func TestOpenAICompatPriorHistoryPreservesConversation(t *testing.T) {
	messages := []map[string]interface{}{
		{"role": "system", "content": "Be concise."},
		{"role": "user", "content": "What is 1+1?"},
		{"role": "assistant", "content": "2"},
		{"role": "user", "content": "What is 2+2?"},
	}

	history := openAICompatPriorHistory(messages)
	want := []map[string]any{
		{"role": "system", "content": "Be concise."},
		{"role": "user", "content": "What is 1+1?"},
		{"role": "assistant", "content": "2"},
	}
	if !reflect.DeepEqual(history, want) {
		t.Fatalf("prior history = %#v, want %#v", history, want)
	}
}

func TestOpenAICompatPriorHistoryPreservesToolCallsAndToolResults(t *testing.T) {
	toolCall := map[string]interface{}{
		"id":   "call_1",
		"type": "function",
		"function": map[string]interface{}{
			"name":      "get_weather",
			"arguments": `{"city":"Tokyo"}`,
		},
	}
	messages := []map[string]interface{}{
		{"role": "user", "content": "Weather in Tokyo?"},
		{"role": "assistant", "content": nil, "tool_calls": []interface{}{toolCall}},
		{"role": "tool", "tool_call_id": "call_1", "name": "get_weather", "content": "22C sunny"},
		{"role": "assistant", "content": "It is 22C and sunny in Tokyo."},
		{"role": "user", "content": "Should I bring a coat?"},
	}

	history := openAICompatPriorHistory(messages)
	want := []map[string]any{
		{"role": "user", "content": "Weather in Tokyo?"},
		{"role": "assistant", "content": "", "tool_calls": []map[string]any{toolCall}},
		{"role": "tool", "content": "22C sunny", "tool_call_id": "call_1", "name": "get_weather"},
		{"role": "assistant", "content": "It is 22C and sunny in Tokyo."},
	}
	if !reflect.DeepEqual(history, want) {
		t.Fatalf("prior history = %#v, want %#v", history, want)
	}
}

func TestOpenAICompatSeedHistory(t *testing.T) {
	storedTurns := func() []map[string]any {
		return []map[string]any{
			{"role": "user", "content": "earlier question"},
			{"role": "assistant", "content": "earlier answer"},
		}
	}
	systemOnly := []map[string]interface{}{
		{"role": "system", "content": "Be concise."},
		{"role": "user", "content": "next question"},
	}
	greetingFirst := []map[string]interface{}{
		{"role": "assistant", "content": "Hi, how can I help?"},
		{"role": "user", "content": "next question"},
	}
	conversation := []map[string]interface{}{
		{"role": "user", "content": "q1"},
		{"role": "assistant", "content": "a1"},
		{"role": "user", "content": "q2"},
	}
	singleUser := []map[string]interface{}{{"role": "user", "content": "next question"}}

	cases := []struct {
		name     string
		stored   []map[string]any
		messages []map[string]interface{}
		want     []map[string]any
	}{
		{
			name:     "fresh session takes the system instructions",
			messages: systemOnly,
			want:     []map[string]any{{"role": "system", "content": "Be concise."}},
		},
		{
			name:     "fresh session takes a leading assistant greeting",
			messages: greetingFirst,
			want:     []map[string]any{{"role": "assistant", "content": "Hi, how can I help?"}},
		},
		{
			name:     "stored turns survive a system-only client context",
			stored:   storedTurns(),
			messages: systemOnly,
			want: []map[string]any{
				{"role": "user", "content": "earlier question"},
				{"role": "assistant", "content": "earlier answer"},
			},
		},
		{
			name:     "stored turns survive a client context without a user turn",
			stored:   storedTurns(),
			messages: greetingFirst,
			want: []map[string]any{
				{"role": "user", "content": "earlier question"},
				{"role": "assistant", "content": "earlier answer"},
			},
		},
		{
			name:     "client conversation replaces stored turns",
			stored:   storedTurns(),
			messages: conversation,
			want: []map[string]any{
				{"role": "user", "content": "q1"},
				{"role": "assistant", "content": "a1"},
			},
		},
		{
			name:     "single user message keeps stored turns",
			stored:   storedTurns(),
			messages: singleUser,
			want: []map[string]any{
				{"role": "user", "content": "earlier question"},
				{"role": "assistant", "content": "earlier answer"},
			},
		},
		{
			name:     "single user message on a fresh session seeds nothing",
			messages: singleUser,
			want:     nil,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := openAICompatSeedHistory(tc.stored, tc.messages)

			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("seed history = %#v, want %#v", got, tc.want)
			}
		})
	}
}

func createTeamSharedAgentTestFixtures(t *testing.T, canvasOwner, teammate, sessionID, sessionOwner string) {
	t.Helper()
	if err := dao.DB.Create(&entity.UserCanvas{
		ID:             "canvas-1",
		UserID:         canvasOwner,
		Title:          sptr("Shared Agent"),
		CanvasCategory: "agent_canvas",
		Permission:     string(entity.TenantPermissionTeam),
	}).Error; err != nil {
		t.Fatalf("failed to create agent: %v", err)
	}
	if err := dao.DB.Create(&entity.UserTenant{
		ID:       "ut-" + teammate + "-" + canvasOwner,
		UserID:   teammate,
		TenantID: canvasOwner,
		Role:     "normal",
		Status:   sptr("1"),
	}).Error; err != nil {
		t.Fatalf("failed to create user tenant: %v", err)
	}
	createAgentSessionTestConversation(t, sessionID, "canvas-1", sessionOwner, 1000)
}

func TestDeleteAgent_SharedCanvasMemberCannotDeleteAgent(t *testing.T) {
	setupAgentSessionServiceTest(t)
	createTeamSharedAgentTestFixtures(t, "owner-1", "user-1", "session-1", "owner-1")

	err := NewAgentService().DeleteAgent(serviceTestContext(t, "user-1", "owner-1", "owner-1", "user-1"), "canvas-1")
	if !errors.Is(err, ErrAgentNotOwner) {
		t.Fatalf("DeleteAgent error = %v, want ErrAgentNotOwner", err)
	}
	var count int64
	if err = dao.DB.Model(&entity.UserCanvas{}).Where("id = ?", "canvas-1").Count(&count).Error; err != nil {
		t.Fatalf("failed to count agent: %v", err)
	}
	if count != 1 {
		t.Fatalf("shared agent should remain, count=%d", count)
	}
}

func TestDeleteAgentSessionItem_SharedCanvasMemberCannotDeleteAnotherUsersSession(t *testing.T) {
	setupAgentSessionServiceTest(t)
	createTeamSharedAgentTestFixtures(t, "owner-1", "user-1", "session-1", "owner-1")

	ctx := serviceTestContext(t, "user-1", "owner-1", "owner-1", "user-1")
	_, canDeleteAll, accessErr := checkAgentSessionDeleteAccess(ctx, "canvas-1")

	deleted, code, err := NewAgentService().DeleteAgentSessionItem(ctx, "canvas-1", "session-1")
	switch {
	case accessErr != nil:
		if err == nil || deleted {
			t.Fatalf("member without delete access = (%v, %v, %v), want denial", deleted, code, err)
		}
	case canDeleteAll:
		if err != nil || code != common.CodeSuccess || !deleted {
			t.Fatalf("privileged member delete = (%v, %v, %v), want successful deletion", deleted, code, err)
		}
	default:
		if err == nil || deleted {
			t.Fatalf("member cannot delete another user's session = (%v, %v, %v), want denial", deleted, code, err)
		}
	}

	var count int64
	if err = dao.DB.Model(&entity.API4Conversation{}).Where("id = ?", "session-1").Count(&count).Error; err != nil {
		t.Fatalf("failed to count session: %v", err)
	}
	wantCount := int64(1)
	if deleted {
		wantCount = 0
	}
	if count != wantCount {
		t.Fatalf("session count = %d, want %d", count, wantCount)
	}
}

func TestDeleteAgentSessionItem_SessionCreatorCanDeleteOwnSession(t *testing.T) {
	setupAgentSessionServiceTest(t)
	createTeamSharedAgentTestFixtures(t, "owner-1", "user-1", "session-1", "user-1")

	deleted, code, err := NewAgentService().DeleteAgentSessionItem(serviceTestContext(t, "user-1", "owner-1", "owner-1", "user-1"), "canvas-1", "session-1")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("code=%v", code)
	}
	if !deleted {
		t.Fatal("session creator should be able to delete their own session")
	}
}

func TestDeleteAgentSessionItem_CanvasOwnerCanDeleteAnySession(t *testing.T) {
	setupAgentSessionServiceTest(t)
	createTeamSharedAgentTestFixtures(t, "owner-1", "user-1", "session-1", "user-1")

	deleted, code, err := NewAgentService().DeleteAgentSessionItem(serviceTestContext(t, "owner-1", "owner-1", "owner-1", "user-1"), "canvas-1", "session-1")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("code=%v", code)
	}
	if !deleted {
		t.Fatal("canvas owner should be able to delete any session of the shared agent")
	}
}

func TestImageStrategyDraftRelease(t *testing.T) {
	setupAgentSessionServiceTest(t)
	ctx := serviceTestContext(t, "user-1", "user-1")
	svc := NewAgentService()
	dsl := entity.JSONMap{"components": map[string]any{
		"TokenChunker:c": map[string]any{"obj": map[string]any{"component_name": "TokenChunker", "params": map[string]any{"image_strategy": "references"}}},
	}}
	row, _, err := svc.CreateAgent(ctx, &CreateAgentRequest{Title: sptr("Images"), DSL: dsl})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.UpdateAgent(ctx, row.ID, map[string]any{"dsl": dsl, "autosave": true}); err != nil {
		t.Fatal(err)
	}
	for _, patch := range []map[string]any{{"release": true, "dsl": dsl}, {"release": "true"}} {
		if err := svc.UpdateAgent(ctx, row.ID, patch); err == nil || !strings.Contains(err.Error(), "TokenChunker:c") {
			t.Errorf("released disconnected chunker with %v: %v", patch, err)
		}
	}
	if _, err := svc.PublishAgent(ctx, row.ID, nil); err == nil || !strings.Contains(err.Error(), "TokenChunker:c") {
		t.Errorf("published saved draft: %v", err)
	}
}

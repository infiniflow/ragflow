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
	"testing"

	"ragflow/internal/common"
	"ragflow/internal/entity"
)

func TestAgentSessionWorkflowSelection(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	ctx := serviceTestContext(t, "owner", "owner")
	makeCanvasWithDSL(t, "agent", "owner", "owner", "saved", channelMessageDSL("original"))
	makeCanvasWithDSL(t, "other", "owner", "owner", "foreign", channelMessageDSL("foreign"))
	svc := NewAgentService()
	create := func(versionID *string) *entity.API4Conversation {
		t.Helper()
		session, code, err := svc.CreateAgentSession(ctx, &CreateAgentSessionRequest{AgentID: "agent", AgentVersionID: versionID})
		if err != nil || code != common.CodeSuccess {
			t.Fatalf("create session = %d, %v", code, err)
		}
		return session
	}
	draft := create(nil)
	pinned := create(new("saved"))
	sameDraft := create(nil)
	if draft.AgentVersionID != nil || sameDraft.AgentVersionID != nil {
		t.Fatal("draft sessions should not have version IDs")
	}
	versions, err := svc.ListVersions(ctx, "agent")
	if err != nil || len(versions) != 1 || versions[0].ID != "saved" {
		t.Fatalf("public version history = %+v, err = %v", versions, err)
	}
	if _, code, err := svc.CreateAgentSession(ctx, &CreateAgentSessionRequest{AgentID: "agent", AgentVersionID: new("foreign")}); err == nil || code != common.CodeNotFound {
		t.Fatalf("foreign version = %d, %v", code, err)
	}
	if err := svc.DeleteVersion(ctx, "agent", "saved"); err == nil {
		t.Fatal("deleted a version pinned by a session")
	}

	run := func(sessionID, want string) {
		t.Helper()
		events, err := svc.RunAgent(ctx, "agent", sessionID, "", "question", nil)
		if err != nil {
			t.Fatal(err)
		}
		messages, waiting, runErrors, _, done := drainAgentEvents(t, events)
		if !done || len(waiting) != 0 || len(runErrors) != 0 || len(messages) != 1 || messages[0].Content != want {
			t.Fatalf("run %s = %+v, %v, %v, %v", sessionID, messages, waiting, runErrors, done)
		}
	}
	run(draft.ID, "original")
	if err := db.Model(&entity.UserCanvas{}).Where("id = ?", "agent").Update("dsl", entity.JSONMap(channelMessageDSL("updated"))).Error; err != nil {
		t.Fatal(err)
	}
	run(draft.ID, "updated")
	run(create(nil).ID, "updated")
	run(pinned.ID, "original")

	draft = getAPIConversationForTest(t, db, draft.ID)
	pinned = getAPIConversationForTest(t, db, pinned.ID)
	if draft.AgentVersionID != nil || pinned.AgentVersionID == nil || *pinned.AgentVersionID != "saved" {
		t.Fatalf("unexpected session pins: %v, %v", draft.AgentVersionID, pinned.AgentVersionID)
	}
	if history, _ := draft.RuntimeState["history"].([]any); len(history) != 4 {
		t.Fatalf("draft history = %#v", history)
	}
	var versionCount int64
	if err := db.Model(&entity.UserCanvasVersion{}).Where("user_canvas_id = ?", "agent").Count(&versionCount).Error; err != nil || versionCount != 1 {
		t.Fatalf("agent version count = %d, err = %v", versionCount, err)
	}
	if db.Migrator().HasColumn(&entity.API4Conversation{}, "dsl") {
		t.Fatal("new session schema contains a DSL column")
	}
}

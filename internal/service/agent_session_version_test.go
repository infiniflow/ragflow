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

func TestAgentSessionRestoresConversationVariables(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	ctx := serviceTestContext(t, "owner", "owner")
	draft := channelMessageDSL("{{env.remembered}}:{{env.counter}}")
	draft["globals"] = map[string]any{
		"env.counter": 0,
		"env.removed": "old",
		"env.retyped": "old",
	}
	variables := map[string]any{"remembered": map[string]any{"type": "string", "value": ""}}
	draft["variables"] = variables
	components := draft["components"].(map[string]any)
	components["begin"].(map[string]any)["downstream"] = []any{"assign"}
	components["message"].(map[string]any)["upstream"] = []any{"assign"}
	components["assign"] = map[string]any{
		"upstream":   []any{"begin"},
		"downstream": []any{"message"},
		"obj": map[string]any{
			"component_name": "VariableAssigner",
			"params": map[string]any{"variables": []any{
				map[string]any{"variable": "env.remembered", "operator": "set", "parameter": "kept"},
				map[string]any{"variable": "env.counter", "operator": "+=", "parameter": 1},
			}},
		},
	}
	makeCanvasWithDSL(t, "agent", "owner", "owner", "saved", draft)
	session, code, err := NewAgentService().CreateAgentSession(ctx, &CreateAgentSessionRequest{AgentID: "agent"})
	if err != nil || code != common.CodeSuccess {
		t.Fatalf("create session = %d, %v", code, err)
	}
	run := func(want string) {
		t.Helper()
		events, err := NewAgentService().RunAgent(ctx, "agent", session.ID, "", "question", nil)
		if err != nil {
			t.Fatal(err)
		}
		messages, waiting, runErrors, _, done := drainAgentEvents(t, events)
		if !done || len(waiting) != 0 || len(runErrors) != 0 || len(messages) != 1 || messages[0].Content != want {
			t.Fatalf("run = %+v, %v, %v, %v; want %q", messages, waiting, runErrors, done, want)
		}
	}

	run("kept:1")
	saved := getAPIConversationForTest(t, db, session.ID)
	globals, _ := saved.RuntimeState["globals"].(map[string]any)
	if globals["env.remembered"] != "kept" || globals["env.counter"] != float64(1) {
		t.Fatalf("saved conversation variables = %#v", globals)
	}
	run("kept:2")

	edited := channelMessageDSL("{{env.remembered}}:{{env.counter}}:{{env.retyped}}")
	edited["globals"] = map[string]any{"env.counter": 10, "env.retyped": 4}
	edited["variables"] = variables
	if err := db.Model(&entity.UserCanvas{}).Where("id = ?", "agent").
		Update("dsl", entity.JSONMap(edited)).Error; err != nil {
		t.Fatal(err)
	}
	run("kept:2:4")
	saved = getAPIConversationForTest(t, db, session.ID)
	globals, _ = saved.RuntimeState["globals"].(map[string]any)
	if _, exists := globals["env.removed"]; exists {
		t.Fatal("removed conversation variable was restored")
	}
}

// TestAgentSessionKeepsLargeNumbersAcrossTurns: a variable multiplied to
// exactly 2^70 and a large integer ID assigned to a variable initialized to
// zero come back unchanged on the next turn of a draft and of a pinned
// session (2^70 is stored as its exact digits). The DSL is decoded from raw JSON, so the numbers have the types
// a saved agent has.
func TestAgentSessionKeepsLargeNumbersAcrossTurns(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	ctx := serviceTestContext(t, "owner", "owner")
	var dsl entity.JSONMap
	if err := dsl.Scan(`{
		"globals": {"env.n": 34359738368, "env.id": 0},
		"components": {
			"begin": {"obj": {"component_name": "Begin", "params": {}}, "downstream": ["message"]},
			"message": {"obj": {"component_name": "Message", "params": {"text": "{{env.n}}:{{env.id}}"}},
				"upstream": ["begin"], "downstream": ["assign"]},
			"assign": {"obj": {"component_name": "VariableAssigner", "params": {"variables": [
				{"variable": "env.n", "operator": "*=", "parameter": 3.4359738368e10},
				{"variable": "env.id", "operator": "set", "parameter": 1.152921504606847e+18}
			]}}, "upstream": ["message"]}
		}
	}`); err != nil {
		t.Fatal(err)
	}
	makeCanvasWithDSL(t, "agent", "owner", "owner", "saved", dsl)
	svc := NewAgentService()
	for _, tc := range []struct {
		name    string
		version *string
	}{{"draft", nil}, {"pinned", new("saved")}} {
		t.Run(tc.name, func(t *testing.T) {
			session, code, err := svc.CreateAgentSession(ctx, &CreateAgentSessionRequest{AgentID: "agent", AgentVersionID: tc.version})
			if err != nil || code != common.CodeSuccess {
				t.Fatalf("create session = %d, %v", code, err)
			}
			run := func(want string) {
				t.Helper()
				events, err := svc.RunAgent(ctx, "agent", session.ID, "", "question", nil)
				if err != nil {
					t.Fatal(err)
				}
				messages, waiting, runErrors, _, done := drainAgentEvents(t, events)
				if !done || len(waiting) != 0 || len(runErrors) != 0 || len(messages) != 1 || messages[0].Content != want {
					t.Fatalf("run = %+v, %v, %v, %v; want %q", messages, waiting, runErrors, done, want)
				}
			}
			run("34359738368:0")
			saved := getAPIConversationForTest(t, db, session.ID)
			globals, _ := saved.RuntimeState["globals"].(map[string]any)
			if globals["env.n"] != json.Number("1180591620717411303424") || globals["env.id"] != json.Number("1152921504606847000") {
				t.Fatalf("saved variables = %#v (%T, %T)", globals, globals["env.n"], globals["env.id"])
			}
			run("1180591620717411303424:1152921504606847000")
		})
	}
}

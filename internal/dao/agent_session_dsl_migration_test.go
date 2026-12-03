//
// Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
//

package dao

import (
	"testing"

	"ragflow/internal/entity"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func TestMigrateAgentSessionVersions(t *testing.T) {
	ctx := t.Context()
	db, err := gorm.Open(sqlite.Open("file::memory:?_pragma=foreign_keys(1)"))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&entity.UserCanvas{}, &entity.UserCanvasVersion{}, &entity.API4Conversation{}, &entity.API4ConversationMessage{}, &entity.SystemSettings{}); err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{
		"ALTER TABLE api_4_conversation ADD COLUMN dsl TEXT",
		"ALTER TABLE api_4_conversation ADD COLUMN version_title TEXT",
		"CREATE TABLE agent_checkpoint_workflow (id TEXT PRIMARY KEY, agent_id TEXT, dsl TEXT)",
		"INSERT INTO agent_checkpoint_workflow VALUES ('checkpoint', 'agent', '{\"graph\":\"paused\"}')",
	} {
		if err := db.Exec(statement).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Create(&entity.UserCanvas{ID: "agent", UserID: "owner", DSL: entity.JSONMap{"graph": "draft"}}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&entity.UserCanvasVersion{ID: "saved", UserCanvasID: "agent", DSL: entity.JSONMap{"graph": "version"}}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&[]entity.API4Conversation{
		{ID: "legacy", DialogID: "agent", UserID: "owner"},
		{ID: "draft", DialogID: "agent", UserID: "owner"},
		{ID: "pinned", DialogID: "agent", UserID: "owner", AgentVersionID: new("saved")},
		{ID: "embedded", DialogID: "agent", UserID: "owner", RuntimeState: entity.JSONMap{"checkpoint_dsl": map[string]any{"graph": "paused"}}},
		{ID: "reference", DialogID: "agent", UserID: "owner", AgentVersionID: new("saved"), RuntimeState: entity.JSONMap{"checkpoint_workflow_id": "checkpoint", "history": []any{"history"}}},
	}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("UPDATE api_4_conversation SET dsl = ? WHERE id = ?", `{"graph":"legacy","memory":["memory"]}`, "legacy").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&entity.API4ConversationMessage{ConversationID: "legacy", Position: 0}).Error; err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := migrateAgentSessionVersions(ctx, db); err != nil {
			t.Fatal(err)
		}
	}
	if db.Migrator().HasTable("agent_checkpoint_workflow") || db.Migrator().HasColumn(&entity.API4Conversation{}, "dsl") || db.Migrator().HasColumn(&entity.API4Conversation{}, "version_title") {
		t.Fatal("obsolete session workflow storage remains")
	}
	var messages int64
	if err := db.Model(&entity.API4ConversationMessage{}).Count(&messages).Error; err != nil || messages != 1 {
		t.Fatalf("message count = %d, err = %v", messages, err)
	}

	ids := make(map[string]string)
	for id, graph := range map[string]string{"legacy": "legacy", "draft": "draft", "pinned": "version", "embedded": "paused", "reference": "paused"} {
		session, err := NewAPI4ConversationDAO().GetRunSession(ctx, db, id, "agent")
		if err != nil || session == nil || session.AgentVersionID == nil {
			t.Fatalf("session %s missing version: %+v %v", id, session, err)
		}
		ids[id] = *session.AgentVersionID
		version, err := NewUserCanvasVersionDAO().GetByID(ctx, db, ids[id])
		if err != nil || version.DSL["graph"] != graph {
			t.Fatalf("session %s: wanted graph %s, got %+v %v", id, graph, version, err)
		}
		if session.RuntimeState["checkpoint_dsl"] != nil || session.RuntimeState["checkpoint_workflow_id"] != nil {
			t.Fatalf("session %s retained old checkpoint fields", id)
		}
		if id == "legacy" && session.RuntimeState["memory"] == nil || id == "reference" && session.RuntimeState["history"] == nil {
			t.Fatalf("lost session state for %s", id)
		}
	}
	if ids["pinned"] != "saved" || ids["embedded"] != ids["reference"] {
		t.Fatalf("unexpected migrated version IDs: %#v", ids)
	}
}

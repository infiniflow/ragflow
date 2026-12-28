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

package dao

import (
	"testing"

	"ragflow/internal/entity"
	"ragflow/internal/testutil"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func TestMigrateAgentSessionVersions(t *testing.T) {
	ctx := t.Context()
	db, err := gorm.Open(sqlite.Open("file::memory:?_pragma=foreign_keys(1)"), &gorm.Config{Logger: testutil.NewDBLogger()})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&entity.UserCanvas{}, &entity.UserCanvasVersion{}, &entity.API4Conversation{}, &entity.API4ConversationMessage{}, &entity.SystemSettings{}); err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{
		"ALTER TABLE api_4_conversation ADD COLUMN dsl TEXT",
		"ALTER TABLE api_4_conversation ADD COLUMN version_title TEXT",
		"ALTER TABLE user_canvas_version ADD COLUMN session_snapshot BOOLEAN NOT NULL DEFAULT FALSE",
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
	if err := db.Exec("INSERT INTO user_canvas_version (id, user_canvas_id, dsl, session_snapshot) VALUES (?, ?, ?, ?)", "snapshot", "agent", `{"graph":"old draft"}`, true).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&[]entity.API4Conversation{
		{ID: "legacy", DialogID: "agent", UserID: "owner"},
		{ID: "draft", DialogID: "agent", UserID: "owner"},
		{ID: "auto-pinned", DialogID: "agent", UserID: "owner", AgentVersionID: new("snapshot")},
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

	for _, id := range []string{"legacy", "draft", "auto-pinned", "pinned", "embedded", "reference"} {
		session, err := NewAPI4ConversationDAO().GetRunSession(ctx, db, id, "agent")
		if err != nil || session == nil {
			t.Fatalf("session %s: %+v %v", id, session, err)
		}
		if id == "pinned" || id == "reference" {
			if session.AgentVersionID == nil || *session.AgentVersionID != "saved" {
				t.Fatalf("session %s lost its explicit version", id)
			}
		} else if session.AgentVersionID != nil {
			t.Fatalf("session %s should follow the draft", id)
		}
		if session.RuntimeState["checkpoint_dsl"] != nil || session.RuntimeState["checkpoint_workflow_id"] != nil {
			t.Fatalf("session %s retained old checkpoint fields", id)
		}
		if id == "legacy" && session.RuntimeState["memory"] == nil || id == "reference" && session.RuntimeState["history"] == nil {
			t.Fatalf("lost session state for %s", id)
		}
	}
	var count int64
	if err := db.Model(&entity.UserCanvasVersion{}).Count(&count).Error; err != nil || count != 1 || db.Migrator().HasColumn(&entity.UserCanvasVersion{}, "session_snapshot") {
		t.Fatalf("automatic versions or their column remain: %d, %v", count, err)
	}
}

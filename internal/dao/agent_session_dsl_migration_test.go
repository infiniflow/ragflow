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

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"ragflow/internal/entity"
)

func TestMigrateAgentSessionDSL(t *testing.T) {
	ctx := t.Context()
	db, err := gorm.Open(sqlite.Open(":memory:"))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&entity.UserCanvasVersion{}, &entity.SystemSettings{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("CREATE TABLE api_4_conversation (id text PRIMARY KEY, dialog_id text NOT NULL, user_id text NOT NULL, dsl text, version_title text)").Error; err != nil {
		t.Fatal(err)
	}
	if err := migrateSQLiteStore(ctx, db, []interface{}{&entity.API4Conversation{}}); err != nil {
		t.Fatal(err)
	}
	workflow := entity.JSONMap{"graph": map[string]any{"nodes": []any{}}, "variables": map[string]any{"topic": "draft"}}
	title := "saved version"
	versions := []entity.UserCanvasVersion{
		{ID: "version", UserCanvasID: "agent", Title: &title, DSL: workflow},
		{ID: "foreign", UserCanvasID: "other-agent", Title: &title, DSL: workflow},
	}
	if err := db.Create(&versions).Error; err != nil {
		t.Fatal(err)
	}
	sessions := []entity.API4Conversation{
		{ID: "pinned", DialogID: "agent", UserID: "owner", VersionTitle: &title},
		{ID: "draft", DialogID: "agent", UserID: "owner"},
		{ID: "missing-version", DialogID: "third-agent", UserID: "owner", VersionTitle: &title},
		{ID: "invalid", DialogID: "agent", UserID: "owner"},
	}
	if err := db.Create(&sessions).Error; err != nil {
		t.Fatal(err)
	}
	workflow["history"] = []any{"one turn"}
	workflow["memory"] = []any{"tool state"}
	if err := db.Table("api_4_conversation").Where("id <> ?", "invalid").Update("dsl", workflow).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Table("api_4_conversation").Where("id = ?", "invalid").Update("dsl", `"unreadable"`).Error; err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := migrateAgentSessionDSL(ctx, db); err != nil {
			t.Fatal(err)
		}
	}
	if version, err := GetDatabaseMigrationVersion(ctx, db); err != nil || version != agentSessionDSLTargetVersion {
		t.Fatalf("migration version = %q, err = %v", version, err)
	}
	var remaining int64
	if err := db.Table("api_4_conversation").Where("dsl IS NOT NULL").Count(&remaining).Error; err != nil || remaining != 0 {
		t.Fatalf("legacy DSL count = %d, err = %v", remaining, err)
	}
	for _, session := range sessions[:3] {
		got, err := NewAPI4ConversationDAO().GetRunSession(ctx, db, session.ID, session.DialogID)
		if err != nil || got == nil {
			t.Fatalf("load %s = %+v, %v", session.ID, got, err)
		}
		if session.ID == "pinned" {
			if got.AgentVersionID == nil || *got.AgentVersionID != "version" {
				t.Fatalf("pinned version = %v", got.AgentVersionID)
			}
		} else if got.AgentVersionID != nil {
			t.Fatalf("session %s pinned to %s", session.ID, *got.AgentVersionID)
		}
		workflow, _ := got.RuntimeState["checkpoint_dsl"].(map[string]any)
		if workflow["graph"] == nil || workflow["history"] != nil || got.RuntimeState["history"].([]any)[0] != "one turn" || got.RuntimeState["memory"].([]any)[0] != "tool state" {
			t.Fatalf("migrated state = %#v", got.RuntimeState)
		}
	}
}

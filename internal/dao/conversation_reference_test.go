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

package dao

import (
	"encoding/json"
	"fmt"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"ragflow/internal/entity"
	"strings"
	"testing"
)

func setupConversationHistoryMigrationDB(t *testing.T, legacyColumns bool) *gorm.DB {
	t.Helper()

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{
		TranslateError: true,
	})
	if err != nil {
		t.Fatalf("failed to open sqlite: %v", err)
	}

	models := []interface{}{
		&entity.ChatSession{},
		&entity.ConversationMessage{},
		&entity.ConversationReference{},
		&entity.API4Conversation{},
		&entity.API4ConversationMessage{},
		&entity.API4ConversationReference{},
		&entity.SystemSettings{},
	}
	if err := db.AutoMigrate(models...); err != nil {
		t.Fatalf("failed to migrate: %v", err)
	}

	if legacyColumns {
		for _, table := range []string{"conversation", "api_4_conversation"} {
			for _, column := range []string{"message", "reference"} {
				if err := db.Exec(fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s longtext", table, column)).Error; err != nil {
					t.Fatalf("failed to add %s.%s: %v", table, column, err)
				}
			}
		}
	}

	return db
}

// insertConversation adds a parent row with no payload columns at all, the way
// the Go schema creates them.
func insertConversation(t *testing.T, db *gorm.DB, table, id string) {
	t.Helper()
	if err := db.Exec(fmt.Sprintf("INSERT INTO %s (id, dialog_id, user_id) VALUES (?, ?, ?)", table),
		id, "dialog-"+id, "user-"+id).Error; err != nil {
		t.Fatalf("failed to insert %s %s: %v", table, id, err)
	}
}

func TestMessageReferencePersistenceAndProjection(t *testing.T) {
	for _, table := range []string{entity.ConversationMessageTable, entity.ApiConversationMessageTable} {
		t.Run(table, func(t *testing.T) {
			db := setupConversationHistoryMigrationDB(t, false)
			parent := "conversation"
			if table == entity.ApiConversationMessageTable {
				parent = "api_4_conversation"
			}
			insertConversation(t, db, parent, "session")
			for _, update := range []ConversationHistoryUpdate{
				{Message: map[string]interface{}{"id": "turn", "role": "user", "content": "question"}},
				{QuestionID: "turn", Message: map[string]interface{}{"id": "turn", "role": "assistant", "content": "answer", "prompt": "system prompt", "usage": map[string]interface{}{"total_tokens": 10}, "elapsed_ms": 50, "reference": map[string]interface{}{"chunks": []interface{}{map[string]interface{}{"id": "chunk"}}}}},
			} {
				if err := updateConversationHistory(t.Context(), db, table, "session", update); err != nil {
					t.Fatal(err)
				}
			}
			for _, options := range []ConversationHistoryOptions{
				{},
				{IncludeUsage: true, IncludeElapsedMs: true},
				{IncludeReference: true},
				{IncludePrompt: true},
				{IncludeReference: true, IncludePrompt: true, IncludeUsage: true, IncludeElapsedMs: true},
			} {
				var sql string
				capture := db.Session(&gorm.Session{DryRun: true})
				if err := capture.Callback().Query().After("gorm:query").Register("capture_history_sql", func(tx *gorm.DB) {
					sql = tx.Statement.SQL.String()
				}); err != nil {
					t.Fatal(err)
				}
				if _, err := loadHistory(t.Context(), capture, table, []string{"session"}, options); err != nil {
					t.Fatal(err)
				}
				if err := capture.Callback().Query().Remove("capture_history_sql"); err != nil {
					t.Fatal(err)
				}
				for column, include := range map[string]bool{"reference": options.IncludeReference, "prompt": options.IncludePrompt, "usage": options.IncludeUsage, "elapsed_ms": options.IncludeElapsedMs} {
					if strings.Contains(sql, column) != include {
						t.Fatalf("options=%+v projection %s: %s", options, column, sql)
					}
				}
				if strings.Contains(sql, "SELECT *") || !strings.Contains(sql, "content") {
					t.Fatalf("invalid projection: %s", sql)
				}

				history, err := loadHistory(t.Context(), db, table, []string{"session"}, options)
				if err != nil {
					t.Fatal(err)
				}
				var messages []map[string]interface{}
				if err := json.Unmarshal(history["session"], &messages); err != nil {
					t.Fatal(err)
				}
				for key, include := range map[string]bool{"reference": options.IncludeReference, "prompt": options.IncludePrompt, "usage": options.IncludeUsage, "elapsed_ms": options.IncludeElapsedMs} {
					if _, ok := messages[1][key]; ok != include {
						t.Fatalf("options=%+v key %s in %s", options, key, history["session"])
					}
				}
			}
		})
	}
}

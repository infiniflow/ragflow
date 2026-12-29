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
	"gorm.io/gorm"
	"ragflow/internal/entity"
	"strings"
	"testing"
)

func TestMessageReferencePersistenceAndProjection(t *testing.T) {
	for _, table := range []string{conversationMessageTable, apiConversationMessageTable} {
		t.Run(table, func(t *testing.T) {
			db := setupServiceTestDB(t)
			parent := "conversation"
			if table == apiConversationMessageTable {
				parent = "api_4_conversation"
			}
			if err := db.Table(parent).Create(map[string]interface{}{"id": "session", "dialog_id": "dialog", "user_id": "user"}).Error; err != nil {
				t.Fatal(err)
			}
			for _, update := range []ConversationHistoryUpdate{
				{Message: map[string]interface{}{"id": "turn", "role": "user", "content": "question"}},
				{QuestionID: "turn", Message: map[string]interface{}{"id": "turn", "role": "assistant", "content": "answer", "prompt": "system prompt", "usage": map[string]interface{}{"total_tokens": 10}, "elapsed_ms": 50, "reference": map[string]interface{}{"chunks": []interface{}{map[string]interface{}{"id": "chunk"}}}}},
			} {
				var err error
				if table == conversationMessageTable {
					err = NewChatSessionHistoryStore().UpdateByID(t.Context(), db, "session", map[string]interface{}{"history_update": update})
				} else {
					err = NewAPIConversationHistoryStore().UpdateHistory(t.Context(), db, "session", "dialog", nil, update)
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			for _, options := range []entity.ConversationHistoryOptions{
				{},
				{IncludeUsage: true, IncludeElapsedMs: true},
				{IncludeReference: true},
				{IncludePrompt: true},
				{IncludeReference: true, IncludePrompt: true, IncludeUsage: true, IncludeElapsedMs: true},
			} {
				assertHistoryProjection(t, db, table, options)
			}
		})
	}
}

func assertHistoryProjection(t *testing.T, db *gorm.DB, table string, options entity.ConversationHistoryOptions) {
	t.Helper()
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

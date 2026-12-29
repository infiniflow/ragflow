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
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/service/historycodec"
	"reflect"
	"strings"
	"testing"
)

func TestMessageReferencePersistenceAndProjection(t *testing.T) {
	runHistoryTableTests(t, func(t *testing.T, db *gorm.DB, table, parent string) {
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
		for _, options := range []historycodec.ConversationHistoryOptions{{}, {IncludeUsage: true, IncludeElapsedMs: true}, {IncludeReference: true}, {IncludePrompt: true}, {IncludeReference: true, IncludePrompt: true, IncludeUsage: true, IncludeElapsedMs: true}} {
			assertHistoryProjection(t, db, table, options)
		}
	})
}

func assertHistoryProjection(t *testing.T, db *gorm.DB, table string, options historycodec.ConversationHistoryOptions) {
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

func TestFlattenedMessagePersistence(t *testing.T) {
	runHistoryTableTests(t, func(t *testing.T, db *gorm.DB, table, parent string) {
		if err := db.Table(parent).Create(map[string]interface{}{"id": "session-1", "dialog_id": "dialog-1", "user_id": "user-1"}).Error; err != nil {
			t.Fatal(err)
		}
		raw := json.RawMessage(`[{"id":"turn-1","role":"assistant","content":"searchable content","thumbup":false,"feedback":"bad","created_at":123.25,"attachment":"file-1","prompt":"system prompt","usage":{"prompt_tokens":896,"completion_tokens":71,"total_tokens":967},"elapsed_ms":4168.774506},{"id":"turn-2","role":"assistant","content":"agentic answer","usage":{"prompt_tokens":896,"completion_tokens":71,"total_tokens":967},"elapsed_ms":4168.774506}]`)
		historyMessages, err := historycodec.ParseConversationHistory("session-1", raw)
		if err != nil {
			t.Fatal(err)
		}
		if err := dao.InsertConversationMessages(t.Context(), db, table, historyMessages); err != nil {
			t.Fatal(err)
		}
		assertFlattenedHistoryRows(t, db, table)
		assertHistoryRoundTrip(t, db, table, raw)
	})
}

func assertFlattenedHistoryRows(t *testing.T, db *gorm.DB, table string) {
	t.Helper()
	var row entity.ConversationMessage
	if err := db.Table(table).Where("conversation_id = ? AND role = ? AND content LIKE ?", "session-1", "assistant", "%searchable%").First(&row).Error; err != nil {
		t.Fatal(err)
	}
	assertFlattenedAnswer(t, row)
	var agenticRow entity.ConversationMessage
	if err := db.Table(table).Where("conversation_id = ? AND position = ?", "session-1", 1).Take(&agenticRow).Error; err != nil {
		t.Fatal(err)
	}
	if agenticRow.Prompt != nil || !reflect.DeepEqual(agenticRow.Usage, row.Usage) || agenticRow.ElapsedMs == nil || *agenticRow.ElapsedMs != *row.ElapsedMs || agenticRow.Metadata != "{}" {
		t.Fatalf("unexpected agentic answer details: %+v", agenticRow.ConversationMessageFields)
	}
}
func assertFlattenedAnswer(t *testing.T, row entity.ConversationMessage) {
	t.Helper()
	if row.MessageID == nil || *row.MessageID != "turn-1" || row.ThumbUp == nil || *row.ThumbUp || row.CreatedAt == nil || *row.CreatedAt != 123.25 {
		t.Fatalf("unexpected flattened fields: %+v", row.ConversationMessageFields)
	}
	if string(row.Metadata) != `{"attachment":"file-1"}` {
		t.Fatalf("metadata contains flattened fields: %s", row.Metadata)
	}
	if row.Prompt == nil || *row.Prompt != "system prompt" || row.ElapsedMs == nil || *row.ElapsedMs != 4168.774506 {
		t.Fatalf("missing answer details: %+v", row.ConversationMessageFields)
	}
	if row.Usage["total_tokens"] != float64(967) || row.Usage["prompt_tokens"] != float64(896) || row.Usage["completion_tokens"] != float64(71) {
		t.Fatalf("unexpected usage: %v", row.Usage)
	}
}

func assertHistoryRoundTrip(t *testing.T, db *gorm.DB, table string, raw json.RawMessage) {
	t.Helper()
	histories, err := loadHistory(t.Context(), db, table, []string{"session-1"}, historycodec.ConversationHistoryOptions{IncludeReference: true, IncludePrompt: true, IncludeUsage: true, IncludeElapsedMs: true})
	if err != nil {
		t.Fatal(err)
	}
	var want, got interface{}
	if err := json.Unmarshal(raw, &want); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(histories["session-1"], &got); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("loaded history = %s, want %s", histories["session-1"], raw)
	}
}

func runHistoryTableTests(t *testing.T, test func(*testing.T, *gorm.DB, string, string)) {
	t.Helper()
	for _, table := range []string{conversationMessageTable, apiConversationMessageTable} {
		t.Run(table, func(t *testing.T) {
			db, parent := setupHistoryTable(t, table)
			test(t, db, table, parent)
		})
	}
}

func setupHistoryTable(t *testing.T, table string) (*gorm.DB, string) {
	t.Helper()
	db := setupServiceTestDB(t)
	parent := "conversation"
	if table == apiConversationMessageTable {
		parent = "api_4_conversation"
	}
	return db, parent
}

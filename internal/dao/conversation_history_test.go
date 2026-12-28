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
	"reflect"
	"testing"

	"ragflow/internal/entity"
)

func TestFlattenedMessagePersistence(t *testing.T) {
	for _, table := range []string{conversationMessageTable, apiConversationMessageTable} {
		t.Run(table, func(t *testing.T) {
			db := setupChatSessionDAOTestDB(t)
			parent := "conversation"
			if table == apiConversationMessageTable {
				parent = "api_4_conversation"
			}
			values := map[string]interface{}{"id": "session-1", "dialog_id": "dialog-1"}
			if parent == "api_4_conversation" {
				values["user_id"] = "user-1"
			}
			if err := db.Table(parent).Create(values).Error; err != nil {
				t.Fatal(err)
			}
			raw := json.RawMessage(`[{"id":"turn-1","role":"assistant","content":"searchable content","thumbup":false,"feedback":"bad","created_at":123.25,"attachment":"file-1","prompt":"system prompt","usage":{"prompt_tokens":896,"completion_tokens":71,"total_tokens":967},"elapsed_ms":4168.774506},{"id":"turn-2","role":"assistant","content":"agentic answer","usage":{"prompt_tokens":896,"completion_tokens":71,"total_tokens":967},"elapsed_ms":4168.774506}]`)
			historyMessages, err := entity.ParseConversationHistory("session-1", raw)
			if err != nil {
				t.Fatal(err)
			}
			if err := InsertConversationMessages(t.Context(), db, table, historyMessages); err != nil {
				t.Fatal(err)
			}
			var row entity.ConversationMessage
			if err := db.Table(table).Where("conversation_id = ? AND role = ? AND content LIKE ?", "session-1", "assistant", "%searchable%").First(&row).Error; err != nil {
				t.Fatal(err)
			}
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
			var agenticRow entity.ConversationMessage
			if err := db.Table(table).Where("conversation_id = ? AND position = ?", "session-1", 1).Take(&agenticRow).Error; err != nil {
				t.Fatal(err)
			}
			if agenticRow.Prompt != nil || !reflect.DeepEqual(agenticRow.Usage, row.Usage) || agenticRow.ElapsedMs == nil || *agenticRow.ElapsedMs != *row.ElapsedMs || agenticRow.Metadata != "{}" {
				t.Fatalf("unexpected agentic answer details: %+v", agenticRow.ConversationMessageFields)
			}
			histories, err := loadHistory(t.Context(), db, table, []string{"session-1"}, entity.ConversationHistoryOptions{IncludeReference: true, IncludePrompt: true, IncludeUsage: true, IncludeElapsedMs: true})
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
		})
	}
}

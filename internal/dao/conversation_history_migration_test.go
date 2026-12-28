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
	"fmt"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
	"gorm.io/gorm"

	"ragflow/internal/common"
	"ragflow/internal/entity"
	"ragflow/internal/testutil"
)

// setupConversationHistoryMigrationDB builds a schema that mirrors a database
// created before the split: the Go entities drop the message and reference
// columns, so add them back the way the previous schema had them.
func setupConversationHistoryMigrationDB(t *testing.T, legacyColumns bool) *gorm.DB {
	t.Helper()

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{
		Logger:         testutil.NewDBLogger(),
		TranslateError: true,
	})
	if err != nil {
		t.Fatalf("failed to open sqlite: %v", err)
	}

	models := []interface{}{
		&entity.ChatSession{},
		&entity.ConversationMessage{},
		&entity.API4Conversation{},
		&entity.API4ConversationMessage{},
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

func insertLegacyConversation(t *testing.T, db *gorm.DB, table, id string, message, reference string) {
	t.Helper()
	if err := db.Exec(fmt.Sprintf("INSERT INTO %s (id, dialog_id, user_id, message, reference) VALUES (?, ?, ?, ?, ?)", table),
		id, "dialog-"+id, "user-"+id, message, reference).Error; err != nil {
		t.Fatalf("failed to insert %s %s: %v", table, id, err)
	}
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

func countHistoryRows(t *testing.T, db *gorm.DB, table string) int64 {
	t.Helper()
	var count int64
	if err := db.Table(table).Count(&count).Error; err != nil {
		t.Fatalf("failed to count %s: %v", table, err)
	}
	return count
}

func databaseVersion(t *testing.T, db *gorm.DB) string {
	t.Helper()
	version, err := GetDatabaseMigrationVersion(t.Context(), db)
	if err != nil {
		t.Fatalf("failed to read database version: %v", err)
	}
	return version
}

func writeDatabaseVersion(t *testing.T, db *gorm.DB, version string) {
	t.Helper()
	if err := setDatabaseMigrationVersion(t.Context(), db, version); err != nil {
		t.Fatalf("failed to write database version %s: %v", version, err)
	}
}

func TestConversationMessageDetailsSchemaMigration(t *testing.T) {
	for _, model := range []interface{}{&entity.ConversationMessage{}, &entity.API4ConversationMessage{}} {
		t.Run(fmt.Sprintf("%T", model), func(t *testing.T) {
			db := setupConversationHistoryMigrationDB(t, false)
			table, parent := conversationMessageTable, "conversation"
			if _, ok := model.(*entity.API4ConversationMessage); ok {
				table, parent = apiConversationMessageTable, "api_4_conversation"
			}
			for _, column := range []string{"prompt", "usage", "elapsed_ms", "reference"} {
				if err := db.Migrator().DropColumn(model, column); err != nil {
					t.Fatal(err)
				}
			}
			insertConversation(t, db, parent, "session-1")
			if err := db.Table(table).Create(map[string]interface{}{
				"conversation_id": "session-1", "position": 0, "role": "assistant", "content": "old answer",
			}).Error; err != nil {
				t.Fatal(err)
			}
			for range 2 {
				if err := autoMigrateSafely(t.Context(), db, model); err != nil {
					t.Fatal(err)
				}
			}
			for _, column := range []string{"prompt", "usage", "elapsed_ms", "reference"} {
				if !db.Migrator().HasColumn(model, column) {
					t.Fatalf("missing column %s", column)
				}
			}
			var row entity.ConversationMessage
			if err := db.Table(table).Where("conversation_id = ?", "session-1").Take(&row).Error; err != nil {
				t.Fatal(err)
			}
			if row.Content == nil || *row.Content != "old answer" || row.Prompt != nil || len(row.Usage) != 0 || row.ElapsedMs != nil || len(row.Reference) != 0 {
				t.Fatalf("migration changed old answer: %+v", row)
			}
		})
	}
}

func TestMigrateConversationHistoryWritesReferencesDirectly(t *testing.T) {
	message := `[
		{"role":"assistant","content":"prologue"},
		{"role":"user","content":"unanswered"},
		{"role":"user","content":"hi","id":"m1"},
		{"role":"assistant","content":"<think>reasoning</think>hello","id":"m2","reference":[{"chunk-0":{"content":"chunk"}}]},
		{"role":"assistant","reference":{"chunks":["saved"]}},
		{"role":"assistant","reference":null,"attachment":"file"}
	]`
	reference := `{"2":{"chunks":["c"]},"0":{"chunks":["a"]},"1":{"chunks":["b"]},"3":{"chunks":["surplus"]}}`
	db := setupConversationHistoryMigrationDB(t, true)
	insertLegacyConversation(t, db, "conversation", "c1", message, reference)
	insertLegacyConversation(t, db, "api_4_conversation", "a1", message, reference)
	if err := db.Callback().Raw().Before("gorm:raw").Register("test_reject_reference_table_creation", func(tx *gorm.DB) {
		sql := tx.Statement.SQL.String()
		if strings.HasPrefix(sql, "CREATE TABLE") && strings.Contains(sql, "conversation_reference") {
			tx.AddError(fmt.Errorf("unexpected reference table creation: %s", sql))
		}
	}); err != nil {
		t.Fatal(err)
	}

	if err := migrateConversationHistory(t.Context(), db); err != nil {
		t.Fatalf("migrateConversationHistory: %v", err)
	}

	for _, table := range []string{conversationReferenceTable, apiConversationReferenceTable} {
		if db.Migrator().HasTable(table) {
			t.Fatalf("unexpected reference table %s", table)
		}
	}

	for _, tc := range []struct{ table, conversationID string }{
		{conversationMessageTable, "c1"},
		{apiConversationMessageTable, "a1"},
	} {
		var rows []entity.ConversationMessage
		if err := db.Table(tc.table).Where("conversation_id = ?", tc.conversationID).Order("position").Find(&rows).Error; err != nil {
			t.Fatalf("load messages from %s: %v", tc.table, err)
		}
		wantReferences := []string{"", "", "", `{"chunks":["a"]}`, `{"chunks":["saved"]}`, `{"chunks":["c"]}`}
		if len(rows) != len(wantReferences) {
			t.Fatalf("%s: expected %d messages, got %d", tc.table, len(wantReferences), len(rows))
		}
		for i, row := range rows {
			if row.Position != i || string(row.Reference) != wantReferences[i] {
				t.Fatalf("%s: message %d has position %d and reference %s, want %s", tc.table, i, row.Position, row.Reference, wantReferences[i])
			}
		}
		msg := rows[3]
		if derefString(msg.Role) != "assistant" || derefString(msg.Content) != "<think>reasoning</think>hello" || derefString(msg.MessageID) != "m2" {
			t.Fatalf("unexpected assistant message in %s: %+v", tc.table, msg)
		}
		if rows[5].Metadata != `{"attachment":"file"}` {
			t.Fatalf("%s: unexpected metadata: %s", tc.table, rows[5].Metadata)
		}
	}

	if got := databaseVersion(t, db); got != conversationHistoryTargetVersion {
		t.Fatalf("expected database version %s, got %s", conversationHistoryTargetVersion, got)
	}
}

func TestMigrateConversationHistoryIsIdempotent(t *testing.T) {
	message := `[{"role":"user","content":"hi","id":"m1"},{"role":"assistant","content":"hello","id":"m2"}]`
	db := setupConversationHistoryMigrationDB(t, true)
	insertLegacyConversation(t, db, "conversation", "c1", message, `[{"chunks":["a"]}]`)
	insertLegacyConversation(t, db, "conversation", "c2", `[]`, `[]`)

	for range 2 {
		// Rewind the marker so the second pass really reruns the backfill
		// instead of short-circuiting on the recorded version.
		writeDatabaseVersion(t, db, modelMigrationTargetVersion)
		if err := migrateConversationHistory(t.Context(), db); err != nil {
			t.Fatalf("migrateConversationHistory: %v", err)
		}
	}

	if got := countHistoryRows(t, db, conversationMessageTable); got != 2 {
		t.Fatalf("expected 2 messages after rerun, got %d", got)
	}
	var answer entity.ConversationMessage
	if err := db.Where("conversation_id = ? AND position = ?", "c1", 1).Take(&answer).Error; err != nil {
		t.Fatal(err)
	}
	if string(answer.Reference) != `{"chunks":["a"]}` {
		t.Fatalf("reference after rerun: %s", answer.Reference)
	}
}

func TestMigrateConversationHistoryBatchesConversations(t *testing.T) {
	db := setupConversationHistoryMigrationDB(t, true)
	small := `[{"role":"user"},{"role":"assistant"}]`
	insertLegacyConversation(t, db, "conversation", "a", small, `[{"chunks":["a"]}]`)
	insertLegacyConversation(t, db, "conversation", "b", small, `[{"chunks":["b"]}]`)
	large := `[{"role":"user","content":"` + strings.Repeat("x", conversationHistoryInsertBatchBytes) + `"}]`
	insertLegacyConversation(t, db, "conversation", "c", large, `[]`)
	insertLegacyConversation(t, db, "conversation", "d", small, `[{"chunks":["d"]}]`)
	var writes []int64
	if err := db.Callback().Create().After("gorm:create").Register("test:count_history_inserts", func(tx *gorm.DB) {
		if tx.Statement.Table == conversationMessageTable {
			writes = append(writes, tx.RowsAffected)
		}
	}); err != nil {
		t.Fatal(err)
	}
	if err := migrateConversationHistory(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	if len(writes) != 3 || writes[0] != 4 || writes[1] != 1 || writes[2] != 2 {
		t.Fatalf("message insert sizes = %v, want [4 1 2]", writes)
	}
	if got := countHistoryRows(t, db, conversationMessageTable); got != 7 {
		t.Fatalf("migrated %d messages, want 7", got)
	}
}

func TestMigrateConversationHistorySkipsMalformedPayloads(t *testing.T) {
	core, logs := observer.New(zap.WarnLevel)
	previous := common.Logger
	common.Logger = zap.New(core)
	t.Cleanup(func() { common.Logger = previous })

	db := setupConversationHistoryMigrationDB(t, true)
	message := `[{"role":"user","content":"question"},{"role":"assistant","content":"answer"}]`
	insertLegacyConversation(t, db, "conversation", "c0", message, `[{"score":NaN}]`)
	insertLegacyConversation(t, db, "conversation", "c1", `[null]`, `[]`)
	insertLegacyConversation(t, db, "conversation", "c2", message, `{"unexpected":{}}`)
	insertLegacyConversation(t, db, "conversation", "c3", message, `[{"chunks":["valid"]}]`)

	if err := migrateConversationHistory(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	var rows []entity.ConversationMessage
	if err := db.Order("conversation_id, position").Find(&rows).Error; err != nil {
		t.Fatal(err)
	}
	if count := len(rows); count != 6 {
		t.Fatalf("migrated %d messages, want 6", count)
	}
	if rows[1].ConversationID != "c0" || rows[3].ConversationID != "c2" ||
		derefString(rows[1].Content) != "answer" || len(rows[1].Reference) != 0 || len(rows[3].Reference) != 0 ||
		rows[5].ConversationID != "c3" || string(rows[5].Reference) != `{"chunks":["valid"]}` {
		t.Fatalf("unexpected migrated history: %+v", rows)
	}
	if got := databaseVersion(t, db); got != conversationHistoryTargetVersion {
		t.Fatalf("migration version = %s, want %s", got, conversationHistoryTargetVersion)
	}
	warnings := logs.All()
	if len(warnings) != 1 {
		t.Fatalf("expected one summary warning, got %+v", warnings)
	}
	fields := warnings[0].ContextMap()
	if fields["table"] != "conversation" || fields["message_payloads"] != int64(1) || fields["reference_payloads"] != int64(2) {
		t.Fatalf("unexpected warning summary: %+v", fields)
	}
}

func TestMigrateConversationHistoryRetriesFailedBatch(t *testing.T) {
	db := setupConversationHistoryMigrationDB(t, true)
	writeDatabaseVersion(t, db, modelMigrationTargetVersion)
	message := `[{"role":"user"},{"role":"assistant"}]`
	reference := `[{"chunks":["a"]}]`
	for i := range conversationHistoryBatchSize + 1 {
		insertLegacyConversation(t, db, "conversation", fmt.Sprintf("c%03d", i), message, reference)
	}
	insertLegacyConversation(t, db, "conversation", "z-blocked", message, reference)
	if err := db.Exec(`CREATE TRIGGER reject_history_insert BEFORE INSERT ON conversation_message
		WHEN NEW.conversation_id = 'z-blocked' BEGIN SELECT RAISE(ABORT, 'blocked history insert'); END`).Error; err != nil {
		t.Fatal(err)
	}

	if err := migrateConversationHistory(t.Context(), db); err == nil || !strings.Contains(err.Error(), "blocked history insert") {
		t.Fatalf("expected database write to fail the migration, got %v", err)
	}
	if got := countHistoryRows(t, db, conversationMessageTable); got != 2*conversationHistoryBatchSize {
		t.Fatalf("expected only the first batch to commit, got %d messages", got)
	}
	if got := databaseVersion(t, db); got != modelMigrationTargetVersion {
		t.Fatalf("advanced migration version after failure: %s", got)
	}
	if err := db.Exec("DROP TRIGGER reject_history_insert").Error; err != nil {
		t.Fatal(err)
	}
	if err := migrateConversationHistory(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	var count int64
	if err := db.Table(conversationMessageTable).Where("role = ? AND reference = ?", "assistant", `{"chunks":["a"]}`).Count(&count).Error; err != nil {
		t.Fatal(err)
	}
	if count != conversationHistoryBatchSize+2 {
		t.Fatalf("expected a reference for each answer after retry, got %d", count)
	}
}

func TestMigrateConversationHistoryKeepsRowsWrittenAfterSplit(t *testing.T) {
	db := setupConversationHistoryMigrationDB(t, true)
	insertLegacyConversation(t, db, "conversation", "c1", `[{"role":"user","content":"hi","id":"m1"}]`, `[]`)
	if err := db.Table(conversationMessageTable).Create(map[string]interface{}{
		"conversation_id": "c1", "position": 0, "role": "assistant", "content": "written by the runtime",
	}).Error; err != nil {
		t.Fatalf("seed message: %v", err)
	}

	if err := migrateConversationHistory(t.Context(), db); err != nil {
		t.Fatalf("migrateConversationHistory: %v", err)
	}

	var msg entity.ConversationMessage
	if err := db.Table(conversationMessageTable).Where("conversation_id = ? AND position = ?", "c1", 0).Take(&msg).Error; err != nil {
		t.Fatalf("load message: %v", err)
	}
	if derefString(msg.Content) != "written by the runtime" {
		t.Fatalf("expected the runtime row to win, got %q", derefString(msg.Content))
	}
}

func TestMigrateConversationHistoryCompletesInterruptedSplit(t *testing.T) {
	db := setupConversationHistoryMigrationDB(t, true)
	if err := db.AutoMigrate(&entity.ConversationReference{}); err != nil {
		t.Fatal(err)
	}
	message := `[{"role":"user"},{"role":"assistant"}]`
	insertLegacyConversation(t, db, "conversation", "pending", message, `[{"chunks":["parent"]}]`)
	insertLegacyConversation(t, db, "conversation", "split", message, `[{"chunks":["stale"]}]`)
	if err := db.Exec("INSERT INTO conversation_message (conversation_id, position, role, content) VALUES (?, ?, ?, ?)",
		"split", 1, "assistant", "stored answer").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("INSERT INTO conversation_reference (conversation_id, position, message_position, reference) VALUES (?, ?, ?, ?)",
		"split", 0, 1, `{"chunks":["child"]}`).Error; err != nil {
		t.Fatal(err)
	}
	if err := migrateConversationHistory(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	var answers []entity.ConversationMessage
	if err := db.Where("role = ?", "assistant").Order("conversation_id").Find(&answers).Error; err != nil {
		t.Fatal(err)
	}
	if len(answers) != 2 || answers[0].ConversationID != "pending" || string(answers[0].Reference) != `{"chunks":["parent"]}` ||
		answers[1].ConversationID != "split" || string(answers[1].Reference) != `{"chunks":["child"]}` || derefString(answers[1].Content) != "stored answer" {
		t.Fatalf("unexpected migrated answers: %+v", answers)
	}
}

func derefString(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func TestMigrateConversationHistorySkipsTablesWithoutPayloadColumns(t *testing.T) {
	db := setupConversationHistoryMigrationDB(t, false)
	insertConversation(t, db, "conversation", "c1")

	if err := migrateConversationHistory(t.Context(), db); err != nil {
		t.Fatalf("migrateConversationHistory: %v", err)
	}

	if got := countHistoryRows(t, db, conversationMessageTable); got != 0 {
		t.Fatalf("expected no backfill without payload columns, got %d", got)
	}
	// The step still advances the marker: a schema without the payload columns
	// has nothing left to split, ever.
	if got := databaseVersion(t, db); got != conversationHistoryTargetVersion {
		t.Fatalf("expected database version %s, got %s", conversationHistoryTargetVersion, got)
	}
}

func TestMigrateConversationHistoryHonoursRecordedVersion(t *testing.T) {
	for _, tc := range []struct {
		name    string
		current string
		migrate bool
	}{
		{"no recorded version", "", true},
		{"release line below the split", "v0.27.2", true},
		{"earlier dev build", "v1.0.0-rc1.dev0", true},
		{"the split version itself", conversationHistoryTargetVersion, false},
		{"release the dev build leads to", "v1.0.0-rc1", false},
		{"dev build before the split", "v1.0.0-rc1.dev2", true},
		{"later release candidate", "v1.0.0-rc2", false},
		{"final release", "v1.0.0", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := setupConversationHistoryMigrationDB(t, true)
			insertLegacyConversation(t, db, "conversation", "c1", `[{"role":"user","content":"hi"}]`, `[]`)
			if tc.current != "" {
				writeDatabaseVersion(t, db, tc.current)
			}

			if err := migrateConversationHistory(t.Context(), db); err != nil {
				t.Fatalf("migrateConversationHistory: %v", err)
			}

			var wantMessages int64
			wantVersion := tc.current
			if tc.migrate {
				wantMessages = 1
				wantVersion = conversationHistoryTargetVersion
			}
			if got := countHistoryRows(t, db, conversationMessageTable); got != wantMessages {
				t.Fatalf("expected %d messages, got %d", wantMessages, got)
			}
			if got := databaseVersion(t, db); got != wantVersion {
				t.Fatalf("expected database version %s, got %s", wantVersion, got)
			}
		})
	}
}

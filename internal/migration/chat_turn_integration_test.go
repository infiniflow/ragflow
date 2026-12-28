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

//go:build integration

package migration

import (
	"os"
	"testing"

	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"ragflow/internal/entity"
)

// The supplied DSNs must name dedicated, empty test databases.
func TestChatTurnUpgrade(t *testing.T) {
	for _, dialect := range []string{"MYSQL", "POSTGRES"} {
		t.Run(dialect, func(t *testing.T) {
			dsn := os.Getenv("RAGFLOW_CHAT_TEST_" + dialect + "_DSN")
			if dsn == "" {
				t.Skip("dedicated chat migration database required")
			}
			var driver gorm.Dialector = mysql.Open(dsn)
			if dialect == "POSTGRES" {
				driver = postgres.Open(dsn)
			}
			db, err := gorm.Open(driver, &gorm.Config{})
			if err != nil {
				t.Fatal(err)
			}
			pool, err := db.DB()
			if err != nil {
				t.Fatal(err)
			}
			defer pool.Close()
			for _, table := range []string{"conversation_message", "api_4_conversation_message", "chat_turn", "chat_turn_operation"} {
				if db.Migrator().HasTable(table) {
					t.Fatal("chat migration test requires empty database")
				}
			}
			defer db.Migrator().DropTable("chat_turn_operation", "chat_turn", "conversation_message", "api_4_conversation_message")
			for _, table := range []string{"conversation_message", "api_4_conversation_message"} {
				if err := db.Exec("CREATE TABLE " + table + " (conversation_id VARCHAR(32), position INTEGER, content TEXT, PRIMARY KEY (conversation_id,position))").Error; err != nil {
					t.Fatal(err)
				}
			}
			if err := db.Exec("INSERT INTO conversation_message (conversation_id, position, content) VALUES ('session',0,'hello')").Error; err != nil {
				t.Fatal(err)
			}
			for range 2 {
				if err := addTurnView(t.Context(), db); err != nil {
					t.Fatal(err)
				}
				if err := createChatTurns(t.Context(), db); err != nil {
					t.Fatal(err)
				}
			}
			if db.Migrator().HasColumn(&entity.API4ConversationMessage{}, "turn_view") {
				t.Fatal("snapshot leaked to API table")
			}
			var old entity.ConversationMessage
			if err := db.Select("content", "turn_view").Take(&old).Error; err != nil || old.TurnView != nil || old.Content == nil || *old.Content != "hello" {
				t.Fatalf("upgrade: %+v, %v", old, err)
			}
			sessionID := "s"
			if err := db.Create(&entity.ChatTurn{ID: "first", SessionID: "s", ActiveSession: &sessionID, ClientMessageID: "m"}).Error; err != nil {
				t.Fatal(err)
			}
			if err := db.Create(&entity.ChatTurn{ID: "second", SessionID: "s", ActiveSession: &sessionID, ClientMessageID: "m2"}).Error; err == nil {
				t.Fatal("two active turns")
			}
			if err := db.Create(&entity.ChatTurn{ID: "replay", SessionID: "s", ClientMessageID: "m"}).Error; err == nil {
				t.Fatal("duplicate receipt")
			}
			if err := db.Create(&entity.ChatTurn{ID: "upper", SessionID: "s", ClientMessageID: "M"}).Error; err != nil {
				t.Fatal(err)
			}
			for _, id := range []string{"Stop", "stop"} {
				if err := db.Create(&entity.ChatTurnOperation{TurnID: "first", OperationID: id}).Error; err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

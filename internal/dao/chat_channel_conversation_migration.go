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
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"

	"gorm.io/gorm"

	"ragflow/internal/entity"
)

// ChatChannelConversationNeedsMigration detects historical channel conversations
// that received the ordinary-session default when source was introduced.
func ChatChannelConversationNeedsMigration(ctx context.Context, db *gorm.DB) (bool, error) {
	return visitChatChannelConversations(ctx, db, func(query *gorm.DB) (bool, error) {
		var count int64
		err := query.Count(&count).Error
		return count != 0, err
	})
}

// MigrateChatChannelConversations restores only proven channel sources without
// changing conversation identity, ownership, timestamps, or history.
func MigrateChatChannelConversations(ctx context.Context, db *gorm.DB) error {
	_, err := visitChatChannelConversations(ctx, db, func(query *gorm.DB) (bool, error) {
		return false, query.UpdateColumn("source", entity.ChatSessionSourceChatChannel).Error
	})
	return err
}

// RepairChatChannelConversation repairs a deterministic session only after the
// caller has authorized use of the channel and execution of its bound target.
func RepairChatChannelConversation(ctx context.Context, db *gorm.DB, targetID, channelID, externalID string, agent bool) error {
	if strings.TrimSpace(targetID) == "" || strings.TrimSpace(channelID) == "" || strings.TrimSpace(externalID) == "" {
		return fmt.Errorf("repair channel conversation: target, channel, and external chat are required")
	}
	table, targetTable, binding := "conversation", "dialog", "chat_id"
	source := string(entity.ChatSessionSourceNormal)
	tenant := "d.tenant_id"
	if agent {
		table, targetTable, binding = "api_4_conversation", "user_canvas", "agent_id"
		source = string(entity.AgentSessionSourceAgent)
		tenant = "COALESCE(NULLIF(TRIM(d.tenant_id), ''), TRIM(d.user_id))"
	}
	db = db.WithContext(ctx)
	id := chatChannelConversationID(targetID, channelID, externalID)
	var row struct {
		Name string
	}
	query := db.Table(table).Where("id = ? AND dialog_id = ? AND source = ?", id, targetID, source)
	result := query.Select("name").Limit(1).Find(&row)
	if result.Error != nil {
		return fmt.Errorf("read channel conversation %s: %w", id, result.Error)
	}
	if result.RowsAffected == 0 {
		return nil
	}
	rawName := "channel:" + channelID + ":" + externalID
	displayName, display := strings.CutPrefix(row.Name, "(channel: ")
	display = display && (strings.Index(displayName, ") ") > 0 ||
		(len(displayName) > 1 && strings.HasSuffix(displayName, ")")))
	if row.Name != rawName && !display {
		return nil
	}
	relationship := db.Table(targetTable+" AS d").Select("1").
		Joins("JOIN chat_channel AS ch ON ch.tenant_id = "+tenant).
		Where("d.id = ? AND "+tenant+" <> ? AND ch.id = ? AND ch.status = ? AND ch."+binding+" = d.id", targetID, "", channelID, 1)
	return db.Table(table).
		Where("id = ? AND dialog_id = ? AND source = ? AND name = ?", id, targetID, source, row.Name).
		Where("EXISTS (?)", relationship).
		UpdateColumn("source", entity.ChatSessionSourceChatChannel).Error
}

func chatChannelConversationID(targetID, channelID, externalID string) string {
	hash := sha256.Sum256([]byte(targetID + ":" + channelID + ":" + externalID))
	return hex.EncodeToString(hash[:16])
}

func visitChatChannelConversations(ctx context.Context, db *gorm.DB, visit func(*gorm.DB) (bool, error)) (bool, error) {
	db = db.WithContext(ctx)
	for _, table := range []struct {
		name    string
		columns []string
	}{
		{"conversation", []string{"id", "dialog_id", "name", "source", "user_id"}},
		{"dialog", []string{"id", "tenant_id"}},
		{"chat_channel", []string{"id", "tenant_id"}},
	} {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		if !db.Migrator().HasTable(table.name) {
			return false, ctx.Err()
		}
		columns, err := db.Migrator().ColumnTypes(table.name)
		if err != nil {
			return false, fmt.Errorf("inspect channel conversation table %s: %w", table.name, err)
		}
		present := make(map[string]bool, len(columns))
		for _, column := range columns {
			present[column.Name()] = true
		}
		for _, column := range table.columns {
			if !present[column] {
				return false, nil
			}
		}
	}

	type conversation struct {
		ID       string
		DialogID string
		Name     string
	}
	lastID := ""
	for {
		var rows []conversation
		err := db.Table("conversation").
			Select("id", "dialog_id", "name").
			Where("id > ? AND source = ? AND (user_id IS NULL OR user_id = ?)", lastID, entity.ChatSessionSourceNormal, "").
			Where("name LIKE ?", "channel:%").
			Order("id").Limit(100).Find(&rows).Error
		if err != nil {
			return false, fmt.Errorf("read historical channel conversations: %w", err)
		}
		if len(rows) == 0 {
			return false, nil
		}
		for _, row := range rows {
			if err := ctx.Err(); err != nil {
				return false, err
			}
			name, ok := strings.CutPrefix(row.Name, "channel:")
			if !ok {
				continue
			}
			channelID, externalID, ok := strings.Cut(name, ":")
			if !ok || channelID == "" || externalID == "" {
				continue
			}
			if row.ID != chatChannelConversationID(row.DialogID, channelID, externalID) {
				continue
			}
			// Use the original dialog so channel rebinding does not discard history.
			relationship := db.Table("dialog AS d").Select("1").
				Joins("JOIN chat_channel AS ch ON ch.tenant_id = d.tenant_id").
				Where("d.id = conversation.dialog_id AND d.tenant_id <> ? AND ch.id = ?", "", channelID)
			query := db.Table("conversation").
				Where("id = ? AND dialog_id = ? AND name = ? AND source = ?", row.ID, row.DialogID, row.Name, entity.ChatSessionSourceNormal).
				Where("user_id IS NULL OR user_id = ?", "").
				Where("EXISTS (?)", relationship)
			stop, err := visit(query)
			if err != nil {
				return false, fmt.Errorf("migrate channel conversation %s: %w", row.ID, err)
			}
			if stop {
				return true, nil
			}
		}
		lastID = rows[len(rows)-1].ID
	}
}

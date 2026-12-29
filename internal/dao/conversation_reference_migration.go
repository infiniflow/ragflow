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
	"context"
	"encoding/json"
	"errors"

	"go.uber.org/zap"
	"gorm.io/gorm"

	"ragflow/internal/common"
	"ragflow/internal/migration/progress"
)

const (
	conversationReferenceVersion  = "v1.0.0-rc3.dev7"
	conversationReferenceTable    = "conversation_reference"
	apiConversationReferenceTable = "api_4_conversation_reference"
)

func migrateMessageReferences(ctx context.Context, db *gorm.DB, messageTable, referenceTable string) error {
	db = db.WithContext(ctx)
	type referenceRow struct {
		ConversationID string
		Position       int
		MessagePos     *int `gorm:"column:message_position"`
		Reference      string
	}
	lastConversation, activeConversation := "", ""
	lastPosition, lastAssistant := -1, -1
	unmatched, invalid := 0, 0
	tracker := progress.TrackRows(db.Table(referenceTable).
		Where("conversation_id > ? OR (conversation_id = ? AND position > ?)", lastConversation, lastConversation, lastPosition), referenceTable)
	defer tracker.Close()
	for {
		var rows []referenceRow
		if err := db.Table(referenceTable).
			Select("conversation_id", "position", "message_position", "reference").
			Where("conversation_id > ? OR (conversation_id = ? AND position > ?)", lastConversation, lastConversation, lastPosition).
			Order("conversation_id, position").Limit(conversationHistoryBatchSize).Find(&rows).Error; err != nil {
			return err
		}
		if len(rows) == 0 {
			break
		}
		if err := db.Transaction(func(tx *gorm.DB) error {
			for _, row := range rows {
				if row.ConversationID != activeConversation {
					activeConversation, lastAssistant = row.ConversationID, -1
				}
				position := row.MessagePos
				if position == nil {
					// Array references follow assistant order after the first user.
					// Explicit associations belong to later targeted writes and must
					// not consume an entry from the old reference array. A malformed
					// entry still consumes its slot to keep later citations aligned.
					var answer struct{ Position int }
					err := tx.Table(messageTable).Select("position").
						Where("conversation_id = ? AND role = ? AND position > ?", row.ConversationID, "assistant", lastAssistant).
						Where("position >= (SELECT MIN(position) FROM "+messageTable+" WHERE conversation_id = ? AND role = ?)", row.ConversationID, "user").
						Where("NOT EXISTS (SELECT 1 FROM "+referenceTable+" r WHERE r.conversation_id = ? AND r.message_position = "+messageTable+".position)", row.ConversationID).
						Order("position").Take(&answer).Error
					if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
						return err
					}
					if err == nil {
						lastAssistant = answer.Position
						position = &answer.Position
					}
				}
				if !json.Valid([]byte(row.Reference)) {
					invalid++
					continue
				}
				if position == nil {
					unmatched++
					continue
				}
				query := tx.Table(messageTable).Where("conversation_id = ? AND position = ? AND role = ?", row.ConversationID, *position, "assistant")
				result := query.Session(&gorm.Session{}).Where("reference IS NULL OR reference = ? OR reference = ? OR TRIM(reference) LIKE ?", "", "null", "[%").Update("reference", row.Reference)
				if result.Error != nil {
					return result.Error
				}
				if result.RowsAffected == 0 {
					var count int64
					if err := query.Count(&count).Error; err != nil {
						return err
					}
					if count == 0 {
						unmatched++
					}
				}
			}
			return nil
		}); err != nil {
			return err
		}
		last := rows[len(rows)-1]
		lastConversation, lastPosition = last.ConversationID, last.Position
		tracker.Add(int64(len(rows)))
	}
	if invalid > 0 {
		common.Warn("Skipped malformed references during migration",
			zap.String("table", referenceTable), zap.Int("references", invalid))
	}
	if unmatched > 0 {
		// References can outlive deleted messages or unsuccessful turns. They
		// cannot be attached to another answer without changing its citations.
		common.Warn("Skipped references without assistant messages during migration", zap.String("table", referenceTable), zap.Int("references", unmatched))
	}
	return nil
}

// Older message rows can carry a second copy in metadata. Move that value when
// there is no reference column value, then remove it so lean SQL reads stay lean.
func migrateMessageReferenceMetadata(ctx context.Context, db *gorm.DB, table string) error {
	db = db.WithContext(ctx)
	if !db.Migrator().HasTable(table) {
		return nil
	}
	lastConversation, lastPosition := "", -1
	invalid := 0
	query := db.Table(table).Where("metadata LIKE ?", `%"reference"%`)
	tracker := progress.TrackRows(query.Session(&gorm.Session{}).
		Where("conversation_id > ? OR (conversation_id = ? AND position > ?)", lastConversation, lastConversation, lastPosition), table)
	defer tracker.Close()
	for {
		var rows []struct {
			ConversationID string
			Position       int
			Metadata       string
		}
		if err := query.Session(&gorm.Session{}).Select("conversation_id", "position", "metadata").
			Where("conversation_id > ? OR (conversation_id = ? AND position > ?)", lastConversation, lastConversation, lastPosition).
			Order("conversation_id, position").Limit(conversationHistoryBatchSize).Find(&rows).Error; err != nil {
			return err
		}
		if len(rows) == 0 {
			break
		}
		if err := db.Transaction(func(tx *gorm.DB) error {
			for _, row := range rows {
				var metadata map[string]json.RawMessage
				if err := json.Unmarshal([]byte(row.Metadata), &metadata); err != nil {
					invalid++
					continue
				}
				reference, ok := metadata["reference"]
				if !ok {
					continue
				}
				delete(metadata, "reference")
				raw, err := json.Marshal(metadata)
				if err != nil {
					return err
				}
				query := tx.Table(table).Where("conversation_id = ? AND position = ?", row.ConversationID, row.Position)
				if err := query.Session(&gorm.Session{}).Where("reference IS NULL OR reference = ? OR reference = ?", "", "null").Update("reference", string(reference)).Error; err != nil {
					return err
				}
				if err := query.Update("metadata", string(raw)).Error; err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			return err
		}
		last := rows[len(rows)-1]
		lastConversation, lastPosition = last.ConversationID, last.Position
		tracker.Add(int64(len(rows)))
	}
	if invalid > 0 {
		common.Warn("Skipped malformed message metadata during migration",
			zap.String("table", table), zap.Int("messages", invalid))
	}
	return nil
}

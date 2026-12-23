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
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"go.uber.org/zap"
	"gorm.io/gorm"

	"ragflow/internal/common"
	"ragflow/internal/entity"
)

// conversationHistoryTargetVersion is the first version that stored messages
// outside the parent rows. Once reached, the parent payloads may be stale.
const conversationHistoryTargetVersion = "v1.0.0-rc1"

// conversationHistoryBatchSize bounds how many source rows are read at a time.
const conversationHistoryBatchSize = 100

// legacyHistoryRow is one parent row read for backfill. Columns that the
// parent table does not carry stay nil.
type legacyHistoryRow struct {
	ID        string  `gorm:"column:id"`
	Message   *string `gorm:"column:message"`
	Reference *string `gorm:"column:reference"`
}

type conversationHistoryTables struct {
	parentTable    string
	messageTable   string
	referenceTable string
}

// migrateConversationHistory writes legacy history directly to the message
// tables and consumes reference tables left by previous versions.
func migrateConversationHistory(ctx context.Context, db *gorm.DB) error {
	version, err := GetDatabaseMigrationVersion(ctx, db)
	if err != nil {
		return fmt.Errorf("read database migration version: %w", err)
	}
	histories := []conversationHistoryTables{
		{
			parentTable:    "conversation",
			messageTable:   conversationMessageTable,
			referenceTable: conversationReferenceTable,
		},
		{
			parentTable:    "api_4_conversation",
			messageTable:   apiConversationMessageTable,
			referenceTable: apiConversationReferenceTable,
		},
	}
	scoped := db.WithContext(ctx)
	var referenceTables []string
	for _, tables := range histories {
		if scoped.Migrator().HasTable(tables.referenceTable) {
			referenceTables = append(referenceTables, tables.referenceTable)
			if err := migrateMessageReferences(ctx, db, tables.messageTable, tables.referenceTable); err != nil {
				return fmt.Errorf("migrate %s references: %w", tables.messageTable, err)
			}
		}
	}
	if shouldSkipMigration(version, conversationReferenceVersion) && len(referenceTables) == 0 {
		return nil
	}
	// Clean existing rows before inserting the direct backfill, so newly
	// migrated message rows don't need to be scanned again.
	backfillPayloads := !shouldSkipMigration(version, conversationHistoryTargetVersion)
	for _, tables := range histories {
		if err := migrateMessageReferenceMetadata(ctx, db, tables.messageTable); err != nil {
			return fmt.Errorf("migrate %s reference metadata: %w", tables.messageTable, err)
		}
		if backfillPayloads {
			if err := migrateConversationPayloads(ctx, db, tables); err != nil {
				return err
			}
		}
	}
	if backfillPayloads {
		// Record completion before dropping any source table. A retry after a
		// drop must not restore stale payloads for conversations it had protected.
		if err := setDatabaseMigrationVersion(ctx, db, conversationHistoryTargetVersion); err != nil {
			return fmt.Errorf("mark database migration version %s: %w", conversationHistoryTargetVersion, err)
		}
	}
	for _, table := range referenceTables {
		if err := scoped.Migrator().DropTable(table); err != nil {
			return fmt.Errorf("drop migrated table %s: %w", table, err)
		}
	}
	return nil
}

func migrateConversationPayloads(ctx context.Context, db *gorm.DB, tables conversationHistoryTables) error {
	scoped := db.WithContext(ctx)
	if !scoped.Migrator().HasTable(tables.parentTable) {
		return nil
	}
	// MySQL's HasColumn requires a model schema, even with an explicit table name.
	migrator := scoped.Table(tables.parentTable).Migrator()
	hasMessage := migrator.HasColumn(&legacyHistoryRow{}, "Message")
	hasReference := migrator.HasColumn(&legacyHistoryRow{}, "Reference")
	if !hasMessage && !hasReference {
		return nil
	}
	columns := []string{"id"}
	if hasMessage {
		columns = append(columns, "message")
	}
	if hasReference {
		columns = append(columns, "reference")
	}

	// Exclude migrated rows in SQL so retries do not read their large payloads.
	query := scoped.Table(tables.parentTable).Select(columns).
		Where("NOT EXISTS (SELECT 1 FROM " + tables.messageTable + " WHERE conversation_id = " + tables.parentTable + ".id)")
	if scoped.Migrator().HasTable(tables.referenceTable) {
		query = query.Where("NOT EXISTS (SELECT 1 FROM " + tables.referenceTable + " WHERE conversation_id = " + tables.parentTable + ".id)")
	}

	lastID := ""
	migrated, unmatched := 0, 0
	for {
		var batch []legacyHistoryRow
		err := query.Session(&gorm.Session{}).
			Where("id > ?", lastID).Order("id").Limit(conversationHistoryBatchSize).Find(&batch).Error
		if err != nil {
			return fmt.Errorf("read %s history payloads: %w", tables.parentTable, err)
		}
		if len(batch) == 0 {
			break
		}
		err = scoped.Transaction(func(tx *gorm.DB) error {
			for _, row := range batch {
				written, skipped, err := migrateConversationPayload(tx, tables, row)
				if err != nil {
					return err
				}
				unmatched += skipped
				if written {
					migrated++
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
		lastID = batch[len(batch)-1].ID
	}
	common.Info("Migrated conversation history",
		zap.String("table", tables.parentTable), zap.Int("conversations", migrated))
	if unmatched > 0 {
		common.Warn("Skipped references without assistant messages during migration",
			zap.String("table", tables.parentTable), zap.Int("references", unmatched))
	}
	return nil
}

func migrateConversationPayload(db *gorm.DB, tables conversationHistoryTables, row legacyHistoryRow) (bool, int, error) {
	var messages []map[string]interface{}
	var references []json.RawMessage
	var err error
	if row.Message != nil {
		messages, err = messageHistoryRows(row.ID, json.RawMessage(*row.Message))
		if err != nil {
			return false, 0, fmt.Errorf("split %s %s message payload: %w", tables.parentTable, row.ID, err)
		}
	}
	if row.Reference != nil {
		references, err = splitLegacyReferences(json.RawMessage(*row.Reference))
		if err != nil {
			return false, 0, fmt.Errorf("split %s %s reference payload: %w", tables.parentTable, row.ID, err)
		}
	}
	// Parent references follow assistant order after the first user message.
	// An assistant with a saved object still consumes its array entry.
	seenUser := false
	for _, message := range messages {
		if len(references) == 0 {
			break
		}
		role, _ := message["role"].(*string)
		if role == nil {
			continue
		}
		if *role == "user" {
			seenUser = true
		}
		if seenUser && *role == "assistant" {
			current, _ := message["reference"].(string)
			if current == "" || current == "null" || strings.HasPrefix(strings.TrimSpace(current), "[") {
				message["reference"] = string(references[0])
			}
			references = references[1:]
		}
	}
	if len(messages) == 0 {
		return false, len(references), nil
	}
	if err := db.Model(historyModel(tables.messageTable)).CreateInBatches(messages, conversationHistoryBatchSize).Error; err != nil {
		return false, 0, fmt.Errorf("write %s %s messages: %w", tables.parentTable, row.ID, err)
	}
	return true, len(references), nil
}

func splitLegacyReferences(raw json.RawMessage) ([]json.RawMessage, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return []json.RawMessage{}, nil
	}
	if raw[0] == '[' {
		var items []json.RawMessage
		if err := json.Unmarshal(raw, &items); err != nil {
			return nil, err
		}
		return items, nil
	}
	if raw[0] != '{' {
		return nil, errors.New("conversation history must be a JSON array or object")
	}

	var object map[string]json.RawMessage
	if err := json.Unmarshal(raw, &object); err != nil {
		return nil, err
	}
	if len(object) == 0 {
		return []json.RawMessage{}, nil
	}
	if _, ok := object["chunks"]; ok {
		return []json.RawMessage{raw}, nil
	}
	if _, ok := object["doc_aggs"]; ok {
		return []json.RawMessage{raw}, nil
	}

	positions := make([]int, 0, len(object))
	byPosition := make(map[int]json.RawMessage, len(object))
	for key, value := range object {
		position, err := strconv.Atoi(key)
		if err != nil {
			return nil, fmt.Errorf("conversation reference key %q is not numeric", key)
		}
		positions = append(positions, position)
		byPosition[position] = value
	}
	sort.Ints(positions)
	items := make([]json.RawMessage, 0, len(positions))
	for _, position := range positions {
		items = append(items, byPosition[position])
	}
	return items, nil
}

// messageHistoryRows maps decoded legacy messages to their SQL values.
func messageHistoryRows(conversationID string, raw json.RawMessage) ([]map[string]interface{}, error) {
	messages, err := entity.ParseConversationHistory(conversationID, raw)
	if err != nil {
		return nil, err
	}
	rows := make([]map[string]interface{}, 0, len(messages))
	for _, message := range messages {
		row := messageValues(message.ConversationMessageFields)
		row["conversation_id"], row["position"] = message.ConversationID, message.Position
		rows = append(rows, row)
	}
	return rows, nil
}

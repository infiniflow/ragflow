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

//go:build desktop

package localsource

import (
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"sync"
	"time"

	"github.com/zeebo/xxh3"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"ragflow/internal/entity"
)

var schemaState struct {
	mu    sync.Mutex
	sqlDB *sql.DB
}

// KeyFor computes the deterministic primary key of a (connector, rel) skip row.
func KeyFor(connectorID, rel string) string {
	h := xxh3.Hash128([]byte(connectorID + "\x00" + rel)).Bytes()
	return hex.EncodeToString(h[:])
}

// desktopSchemaDDL creates only the three desktop-local tables and their
// indexes. Repo migration policy (tools/migrationcheck) reserves AutoMigrate
// for the historical metadata baseline in database.go, and versioned
// migrations cannot carry a desktop build tag without touching server schema;
// explicit idempotent DDL here gives desktop its own tables while leaving the
// server baseline, migration versions and tables completely untouched.
// Column types/sizes and index names match the GORM model definitions above.
var desktopSchemaDDL = []string{
	`CREATE TABLE IF NOT EXISTS desktop_local_source_files (
		doc_id varchar(64) PRIMARY KEY,
		connector_id varchar(64),
		source_id varchar(512),
		rel varchar(1024),
		content_hash varchar(128),
		state varchar(32),
		updated_at datetime
	)`,
	`CREATE INDEX IF NOT EXISTS idx_desktop_local_source_files_connector_id ON desktop_local_source_files (connector_id)`,
	`CREATE INDEX IF NOT EXISTS idx_desktop_local_source_files_rel ON desktop_local_source_files (rel)`,
	`CREATE INDEX IF NOT EXISTS idx_desktop_local_source_files_state ON desktop_local_source_files (state)`,

	`CREATE TABLE IF NOT EXISTS desktop_local_source_skips (
		id varchar(64) PRIMARY KEY,
		connector_id varchar(64),
		rel varchar(1024),
		reason_code varchar(32),
		reason varchar(1024),
		revision varchar(128),
		size integer,
		updated_at datetime
	)`,
	`CREATE UNIQUE INDEX IF NOT EXISTS idx_local_skip_conn_rel ON desktop_local_source_skips (connector_id, rel)`,
	`CREATE INDEX IF NOT EXISTS idx_desktop_local_source_skips_reason_code ON desktop_local_source_skips (reason_code)`,

	`CREATE TABLE IF NOT EXISTS desktop_local_source_meta (
		"key" varchar(191) PRIMARY KEY,
		"value" varchar(512),
		updated_at datetime
	)`,
}

// EnsureSchema creates the desktop tables if needed and runs crash recovery
// once per database handle. Recovery clears the acknowledgement hash of
// documents left mid-replacement by a killed process and drops their unfinished
// journal rows, so the next scan re-processes them instead of skipping them.
func EnsureSchema(ctx context.Context, db *gorm.DB) error {
	if db == nil {
		return nil
	}
	sqlDB, err := db.WithContext(ctx).DB()
	if err != nil {
		return err
	}
	schemaState.mu.Lock()
	defer schemaState.mu.Unlock()
	if schemaState.sqlDB == sqlDB {
		return nil
	}
	if err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for _, stmt := range desktopSchemaDDL {
			if err := tx.Exec(stmt).Error; err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return err
	}
	if err := recoverUnfinishedLocked(ctx, db); err != nil {
		return err
	}
	schemaState.sqlDB = sqlDB
	return nil
}

func recoverUnfinishedLocked(ctx context.Context, db *gorm.DB) error {
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var unfinished []FileState
		if err := tx.Where("state != ?", StateClean).Limit(5000).Find(&unfinished).Error; err != nil {
			return err
		}
		if len(unfinished) == 0 {
			return nil
		}
		ids := make([]string, 0, len(unfinished))
		docIDs := make([]string, 0, len(unfinished))
		for _, row := range unfinished {
			ids = append(ids, row.DocID)
			docIDs = append(docIDs, row.DocID)
		}
		for start := 0; start < len(docIDs); start += 400 {
			end := min(start+400, len(docIDs))
			if err := tx.Model(&entity.Document{}).
				Where("id IN ?", docIDs[start:end]).
				Update("content_hash", "").Error; err != nil {
				return err
			}
		}
		return tx.Where("doc_id IN ?", ids).Delete(&FileState{}).Error
	})
}

// UpsertSkipInTx deletes or records a skip entry inside a caller transaction.
// Used when a file that previously failed admission succeeds on publication.
func ClearSkip(ctx context.Context, tx *gorm.DB, connectorID, rel string) error {
	if tx == nil || connectorID == "" || rel == "" {
		return nil
	}
	return tx.WithContext(ctx).
		Where("connector_id = ? AND rel = ?", connectorID, rel).
		Delete(&SkipEntry{}).Error
}

// RecordSkip upserts a single skip entry (used by runner-level skips such as a
// file that grew past the size limit between scan and read). It reports whether
// this skip is new or changed (i.e. worth logging once) versus already recorded.
func RecordSkip(ctx context.Context, db *gorm.DB, entry SkipEntry) (bool, error) {
	if db == nil || entry.ConnectorID == "" || entry.Rel == "" {
		return false, nil
	}
	if err := EnsureSchema(ctx, db); err != nil {
		return false, err
	}
	entry.ID = KeyFor(entry.ConnectorID, entry.Rel)
	entry.UpdatedAt = time.Now()
	changed := true
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var existing SkipEntry
		err := tx.Where("connector_id = ? AND rel = ?", entry.ConnectorID, entry.Rel).Take(&existing).Error
		if err == nil {
			changed = existing.ReasonCode != entry.ReasonCode || existing.Revision != entry.Revision
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		return tx.Clauses(clause.OnConflict{
			Columns: []clause.Column{{Name: "id"}},
			DoUpdates: clause.AssignmentColumns([]string{
				"reason_code", "reason", "revision", "size", "updated_at",
			}),
		}).Create(&entry).Error
	})
	return changed, err
}

// SyncScanSkips reconciles one source's skip ledger with the full set of
// non-ignored regular files seen in a completed scan. It returns the number of
// newly added or reason-changed skips (for once-only logging).
func SyncScanSkips(ctx context.Context, db *gorm.DB, connectorID string, current []SkipEntry, seenRels map[string]bool) (int, error) {
	if db == nil || connectorID == "" {
		return 0, nil
	}
	if err := EnsureSchema(ctx, db); err != nil {
		return 0, err
	}
	var existing []SkipEntry
	if err := db.WithContext(ctx).Where("connector_id = ?", connectorID).Find(&existing).Error; err != nil {
		return 0, err
	}
	byRel := make(map[string]SkipEntry, len(existing))
	for _, row := range existing {
		byRel[row.Rel] = row
	}
	now := time.Now()
	upserts := make([]SkipEntry, 0, len(current))
	for _, row := range current {
		row.ID = KeyFor(connectorID, row.Rel)
		row.ConnectorID = connectorID
		row.UpdatedAt = now
		if old, ok := byRel[row.Rel]; !ok || old.ReasonCode != row.ReasonCode || old.Revision != row.Revision {
			upserts = append(upserts, row)
		}
	}
	var removedIDs []string
	for _, row := range existing {
		if !seenRels[row.Rel] {
			removedIDs = append(removedIDs, row.ID)
		}
	}
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for start := 0; start < len(removedIDs); start += 400 {
			end := min(start+400, len(removedIDs))
			if err := tx.Where("id IN ?", removedIDs[start:end]).Delete(&SkipEntry{}).Error; err != nil {
				return err
			}
		}
		if len(upserts) > 0 {
			if err := tx.Clauses(clause.OnConflict{
				Columns: []clause.Column{{Name: "id"}},
				DoUpdates: clause.AssignmentColumns([]string{
					"reason_code", "reason", "revision", "size", "updated_at",
				}),
			}).CreateInBatches(&upserts, 200).Error; err != nil {
				return err
			}
		}
		return nil
	})
	return len(upserts), err
}

// ClearSkipsForMissing deletes skip rows of files no longer on disk (used by
// prune when pruning is enabled and the source scan succeeded).
func ClearSkipsForMissing(ctx context.Context, db *gorm.DB, connectorID string, seenRels map[string]bool) error {
	if db == nil || connectorID == "" {
		return nil
	}
	var existing []SkipEntry
	if err := db.WithContext(ctx).Select("id", "rel").Where("connector_id = ?", connectorID).Find(&existing).Error; err != nil {
		return err
	}
	var ids []string
	for _, row := range existing {
		if !seenRels[row.Rel] {
			ids = append(ids, row.ID)
		}
	}
	for start := 0; start < len(ids); start += 400 {
		end := min(start+400, len(ids))
		if err := db.WithContext(ctx).Where("id IN ?", ids[start:end]).Delete(&SkipEntry{}).Error; err != nil {
			return err
		}
	}
	return nil
}

// SkipSummary summarizes a source's skip ledger for the status API.
func SkipSummary(ctx context.Context, db *gorm.DB, connectorID string) (int64, map[string]int64, []SkipEntry, error) {
	byReason := map[string]int64{}
	var examples []SkipEntry
	if db == nil || connectorID == "" {
		return 0, byReason, examples, nil
	}
	if err := EnsureSchema(ctx, db); err != nil {
		return 0, byReason, examples, err
	}
	var rows []struct {
		ReasonCode string
		Count      int64
	}
	if err := db.WithContext(ctx).Model(&SkipEntry{}).
		Select("reason_code, COUNT(*) AS count").
		Where("connector_id = ?", connectorID).
		Group("reason_code").
		Scan(&rows).Error; err != nil {
		return 0, byReason, examples, err
	}
	var total int64
	for _, r := range rows {
		byReason[r.ReasonCode] = r.Count
		total += r.Count
	}
	if err := db.WithContext(ctx).Where("connector_id = ?", connectorID).
		Order("updated_at DESC").Limit(20).Find(&examples).Error; err != nil {
		return 0, byReason, examples, err
	}
	return total, byReason, examples, nil
}

func GetMeta(ctx context.Context, db *gorm.DB, key string) (string, error) {
	if db == nil || key == "" {
		return "", nil
	}
	var row Meta
	err := db.WithContext(ctx).Where("key = ?", key).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return row.Value, nil
}

func SetMetaInTx(ctx context.Context, tx *gorm.DB, key, value string) error {
	if tx == nil || key == "" {
		return nil
	}
	return tx.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "key"}},
		DoUpdates: clause.AssignmentColumns([]string{"value", "updated_at"}),
	}).Create(&Meta{Key: key, Value: value, UpdatedAt: time.Now()}).Error
}

// DeleteForConnector removes all desktop-local-source bookkeeping rows for a
// connector after it has been unbound.
func DeleteForConnector(ctx context.Context, db *gorm.DB, connectorID string) error {
	if db == nil || connectorID == "" {
		return nil
	}
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("connector_id = ?", connectorID).Delete(&FileState{}).Error; err != nil {
			return err
		}
		if err := tx.Where("connector_id = ?", connectorID).Delete(&SkipEntry{}).Error; err != nil {
			return err
		}
		return tx.Where("key = ?", "embd:"+connectorID).Delete(&Meta{}).Error
	})
}

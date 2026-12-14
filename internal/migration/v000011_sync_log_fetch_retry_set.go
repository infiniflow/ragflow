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

package migration

import (
	"context"

	"gorm.io/gorm"
)

func init() {
	register("Add the sync task fetch retry set", addSyncLogFetchRetrySet)
}

// syncLogFetchRetrySet keeps the column definition local to the step: a later
// change to the entity must not change what this version adds.
type syncLogFetchRetrySet struct {
	FetchRetrySet string `gorm:"column:fetch_retry_set;type:longtext;not null"`
}

func (syncLogFetchRetrySet) TableName() string { return "sync_logs" }

// addSyncLogFetchRetrySet upgrades a database that already recorded a version
// before the column existed. A database created by the current baseline gets
// the column from AutoMigrate, so the step only fills the upgrade gap.
func addSyncLogFetchRetrySet(ctx context.Context, db *gorm.DB) error {
	db = db.WithContext(ctx)
	model := &syncLogFetchRetrySet{}
	if !db.Migrator().HasTable(model) || db.Migrator().HasColumn(model, "FetchRetrySet") {
		return nil
	}
	if stmt, ok := syncLogFetchRetrySetAddColumnSQL(db.Dialector.Name()); ok {
		return db.Exec(stmt).Error
	}
	return db.Migrator().AddColumn(model, "FetchRetrySet")
}

// syncLogFetchRetrySetAddColumnSQL returns the explicit ALTER TABLE for
// dialects whose ADD COLUMN does not give existing rows a value on its own.
// SQLite and PostgreSQL (Vastbase reports this dialect) check NOT NULL against
// existing rows, so a populated sync_logs table rejects the column unless it
// carries an empty-string default. Vastbase B mode parses MySQL DDL
// verbatim, hence the longtext type. MySQL fills an added NOT NULL text
// column with an empty string itself.
func syncLogFetchRetrySetAddColumnSQL(dialect string) (string, bool) {
	switch dialect {
	case "sqlite":
		return "ALTER TABLE sync_logs ADD COLUMN fetch_retry_set TEXT NOT NULL DEFAULT ''", true
	case "postgres":
		return "ALTER TABLE sync_logs ADD COLUMN fetch_retry_set longtext NOT NULL DEFAULT ''", true
	}
	return "", false
}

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
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"

	"ragflow/internal/entity"
)

func withMigrationLock(ctx context.Context, db *gorm.DB, run func(*gorm.DB) error) error {
	db = db.WithContext(ctx)
	var lock, unlock string
	switch db.Dialector.Name() {
	case "sqlite":
		return db.Transaction(func(tx *gorm.DB) error {
			// SQLite allows a single writer. Upgrade to a write transaction before
			// inspecting the history. On a fresh store, CREATE TABLE takes the lock.
			if tx.Migrator().HasTable(&entity.DatabaseVersion{}) {
				if err := tx.Exec("UPDATE database_version SET id = id WHERE 1 = 0").Error; err != nil {
					return fmt.Errorf("lock SQLite migration history: %w", err)
				}
			}
			return run(tx)
		})
	case "mysql":
		const name = "CONCAT('ragflow:migrate:', MD5(DATABASE()))"
		lock = "SELECT GET_LOCK(" + name + ", 0)"
		unlock = "SELECT RELEASE_LOCK(" + name + ")"
	case "postgres":
		const key = "hashtext(concat('ragflow:migrate:', current_database()))"
		lock = "SELECT pg_try_advisory_lock(" + key + ")"
		unlock = "SELECT pg_advisory_unlock(" + key + ")"
	default:
		return fmt.Errorf("unsupported metadata database dialect %q", db.Dialector.Name())
	}

	// Keep the advisory lock on its own connection. The MySQL migrator
	// opens pooled connections for DDL such as DropTable.
	pool, err := db.DB()
	if err != nil {
		return fmt.Errorf("open database migration lock session: %w", err)
	}
	if pool.Stats().MaxOpenConnections == 1 {
		pool.SetMaxOpenConns(2)
		defer pool.SetMaxOpenConns(1)
	}
	return db.Connection(func(conn *gorm.DB) (err error) {
		var acquired bool
		if err := conn.Raw(lock).Row().Scan(&acquired); err != nil {
			return fmt.Errorf("acquire database migration lock: %w", err)
		}
		if !acquired {
			return errors.New("another RAGFlow database migration is running")
		}
		defer func() {
			cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			var released bool
			if releaseErr := conn.WithContext(cleanup).Raw(unlock).Row().Scan(&released); releaseErr != nil {
				err = errors.Join(err, fmt.Errorf("release database migration lock: %w", releaseErr))
			} else if !released {
				err = errors.Join(err, errors.New("database migration lock was not released"))
			}
		}()
		return run(db)
	})
}

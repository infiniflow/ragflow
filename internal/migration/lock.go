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

func withMigrationLock(ctx context.Context, db *gorm.DB, run func(context.Context, *gorm.DB) error) error {
	db = db.WithContext(ctx)
	var lock, unlock, check string
	heartbeatInterval := 30 * time.Second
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
			return run(ctx, tx)
		})
	case "mysql":
		const name = "CONCAT('ragflow:migrate:', MD5(DATABASE()))"
		lock = "SELECT GET_LOCK(" + name + ", 0)"
		unlock = "SELECT RELEASE_LOCK(" + name + ")"
		check = "SELECT COALESCE(IS_USED_LOCK(" + name + ") = CONNECTION_ID(), 0)"
	case "postgres":
		const key = "hashtext(concat('ragflow:migrate:', current_database()))"
		lock = "SELECT pg_try_advisory_lock(" + key + ")"
		unlock = "SELECT pg_advisory_unlock(" + key + ")"
		check = "SELECT true"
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
		if db.Dialector.Name() == "mysql" {
			var timeoutSeconds int64
			if err := conn.Raw("SELECT @@SESSION.wait_timeout").Row().Scan(&timeoutSeconds); err != nil {
				return fmt.Errorf("read migration lock session timeout: %w", err)
			}
			// Keep the connection active well before MySQL's idle timeout,
			// even on servers configured with a very short wait_timeout.
			heartbeatInterval = min(heartbeatInterval, time.Duration(timeoutSeconds)*time.Second/3)
		}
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
		runCtx, cancelRun := context.WithCancelCause(ctx)
		defer cancelRun(nil)
		stopHeartbeat := make(chan struct{})
		heartbeatDone := make(chan error, 1)
		go func() {
			ticker := time.NewTicker(heartbeatInterval)
			defer ticker.Stop()
			for {
				select {
				case <-stopHeartbeat:
					heartbeatDone <- nil
					return
				case <-runCtx.Done():
					heartbeatDone <- nil
					return
				case <-ticker.C:
					checkCtx, cancelCheck := context.WithTimeout(runCtx, 5*time.Second)
					var held bool
					checkErr := conn.WithContext(checkCtx).Raw(check).Row().Scan(&held)
					cancelCheck()
					if runCtx.Err() != nil {
						heartbeatDone <- nil
						return
					}
					if checkErr == nil && held {
						continue
					}
					if checkErr == nil {
						checkErr = errors.New("migration advisory lock is no longer held")
					}
					checkErr = fmt.Errorf("check migration lock: %w", checkErr)
					cancelRun(checkErr)
					heartbeatDone <- checkErr
					return
				}
			}
		}()
		// Stop before releasing the lock, since both queries use the same
		// dedicated connection.
		defer func() {
			close(stopHeartbeat)
			err = errors.Join(err, <-heartbeatDone)
		}()
		return run(runCtx, db.WithContext(runCtx))
	})
}

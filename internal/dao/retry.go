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
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"net"
	"syscall"
	"time"

	mysqldriver "github.com/go-sql-driver/mysql"
)

// writeRetryAttempts counts the first try plus its retries. Three in total, which
// is what a write that only has to survive a deadlock or a dropped connection
// needs; anything longer is a symptom the caller should hear about, not paper
// over.
const writeRetryAttempts = 3

// RetryWrite runs fn, retrying the errors a second attempt can fix: a deadlock, a
// lock wait timeout, a lost or refused connection, a busy SQLite database.
//
// It is meant for the history writes on the parse and compile paths - the ones
// recording a snapshot of engine rows for a later restore. Those writes carry
// best-effort semantics (the rows themselves are already in the engine), but
// losing one silently costs a restore the exact state of that version, so a
// transient failure is worth a second try. Connector task cancellation uses it
// too: both of its writes are idempotent, and a deadlock victim that gives up
// leaves the connector enabled.
//
// The retry has to stay in the same call stack: the snapshot content was read
// from the engine at the moment of the write, and if the document were compiled
// again before the retry ran, the later body would be recorded under the earlier
// version. That is why the bound is short and why there is no queue behind it.
func RetryWrite(ctx context.Context, fn func() error) error {
	var err error
	for attempt := 0; attempt < writeRetryAttempts; attempt++ {
		if attempt > 0 {
			timer := time.NewTimer(writeRetryBackoff(attempt))
			select {
			case <-ctx.Done():
				// The write error is what the caller logs; the cancellation only
				// says why there is no next attempt.
				timer.Stop()
				return err
			case <-timer.C:
			}
		}
		if err = fn(); err == nil {
			return nil
		}
		if !isRetryableWriteError(err) {
			return err
		}
	}
	return err
}

// writeRetryBackoff is the wait before the given attempt: 50ms, then 200ms. Short
// enough that a compile batch does not stall on it, long enough for a deadlock
// victim or a reconnecting pool to clear.
func writeRetryBackoff(attempt int) time.Duration {
	if attempt <= 1 {
		return 50 * time.Millisecond
	}
	return 200 * time.Millisecond
}

// isRetryableWriteError reports whether the error describes a transient condition
// rather than a rejected write.
//
// Deliberately narrow: a constraint violation, a validation error, and a canceled
// context are all returned as they are. Retrying those would turn one logged
// failure into three.
func isRetryableWriteError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	if errors.Is(err, driver.ErrBadConn) || errors.Is(err, sql.ErrConnDone) {
		return true
	}
	var mysqlErr *mysqldriver.MySQLError
	if errors.As(err, &mysqlErr) {
		switch mysqlErr.Number {
		case 1205, // lock wait timeout
			1213, // deadlock, chosen as the rollback victim
			2006, // server has gone away
			2013: // lost connection during query
			return true
		}
		return false
	}
	// Both SQLite drivers this build can use report codes through Code() int.
	// Mask to the primary result code: extended codes such as SQLITE_BUSY_RECOVERY
	// (261) and SQLITE_BUSY_SNAPSHOT (517) keep 5 (SQLITE_BUSY) or 6 (SQLITE_LOCKED)
	// in the low 8 bits.
	var coded interface{ Code() int }
	if errors.As(err, &coded) {
		switch coded.Code() & 0xff {
		case 5, 6:
			return true
		}
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		return true
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	return errors.Is(err, syscall.ECONNRESET) ||
		errors.Is(err, syscall.EPIPE) ||
		errors.Is(err, syscall.ECONNREFUSED)
}

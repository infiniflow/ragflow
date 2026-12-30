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
	"fmt"
	"net"
	"syscall"
	"testing"
	"time"

	mysqldriver "github.com/go-sql-driver/mysql"
)

func deadlockError() error {
	return &mysqldriver.MySQLError{Number: 1213, Message: "Deadlock found when trying to get lock"}
}

// codedError stands in for a SQLite error: both drivers this build can use report
// their code through Code() int.
type codedError int

func (e codedError) Error() string { return fmt.Sprintf("sqlite error %d", int(e)) }
func (e codedError) Code() int     { return int(e) }

func TestRetryWriteRetriesTransientError(t *testing.T) {
	attempts := 0
	err := RetryWrite(context.Background(), func() error {
		attempts++
		if attempts < 3 {
			return deadlockError()
		}
		return nil
	})
	if err != nil {
		t.Fatalf("RetryWrite() = %v, want nil after a retried deadlock", err)
	}
	if attempts != 3 {
		t.Fatalf("attempts = %d, want 3", attempts)
	}
}

func TestRetryWriteRetriesSQLiteBusyBeyondThreeAttempts(t *testing.T) {
	attempts := 0
	err := RetryWrite(context.Background(), func() error {
		attempts++
		if attempts <= 8 {
			return codedError(517) // SQLITE_BUSY_SNAPSHOT
		}
		return nil
	})
	if err != nil {
		t.Fatalf("RetryWrite() = %v, want nil after SQLite busy retries", err)
	}
	if attempts != 9 {
		t.Fatalf("attempts = %d, want 9 (SQLite busy must not stop at %d attempts)", attempts, writeRetryAttempts)
	}
}

func TestRetryWriteSQLiteBusyGivesUpAfterWindow(t *testing.T) {
	origWindow := sqliteBusyRetryWindow
	sqliteBusyRetryWindow = 300 * time.Millisecond
	defer func() { sqliteBusyRetryWindow = origWindow }()

	attempts := 0
	started := time.Now()
	err := RetryWrite(context.Background(), func() error {
		attempts++
		return codedError(5)
	})
	if err == nil {
		t.Fatal("RetryWrite() = nil, want the last SQLITE_BUSY")
	}
	if attempts < 2 {
		t.Fatalf("attempts = %d, want at least 2 within the busy window", attempts)
	}
	if elapsed := time.Since(started); elapsed > 3*time.Second {
		t.Fatalf("elapsed = %v, want it bounded near the 300ms busy window", elapsed)
	}
}

func TestRetryWriteStopsOnPermanentError(t *testing.T) {
	attempts := 0
	err := RetryWrite(context.Background(), func() error {
		attempts++
		return &mysqldriver.MySQLError{Number: 1062, Message: "Duplicate entry"}
	})
	if err == nil {
		t.Fatal("RetryWrite() = nil, want the duplicate key error")
	}
	if attempts != 1 {
		t.Fatalf("attempts = %d, want 1: a rejected write is not retried", attempts)
	}
}

func TestRetryWriteGivesUpAfterAttempts(t *testing.T) {
	attempts := 0
	started := time.Now()
	err := RetryWrite(context.Background(), func() error {
		attempts++
		return deadlockError()
	})
	if err == nil {
		t.Fatal("RetryWrite() = nil, want the last deadlock")
	}
	if attempts != writeRetryAttempts {
		t.Fatalf("attempts = %d, want %d", attempts, writeRetryAttempts)
	}
	if elapsed := time.Since(started); elapsed < 250*time.Millisecond {
		t.Fatalf("elapsed = %v, want the 50ms+200ms backoff before giving up", elapsed)
	}
}

func TestRetryWriteStopsWhenContextCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	attempts := 0
	err := RetryWrite(ctx, func() error {
		attempts++
		cancel()
		return deadlockError()
	})
	if err == nil {
		t.Fatal("RetryWrite() = nil, want the deadlock")
	}
	if attempts != 1 {
		t.Fatalf("attempts = %d, want 1: a canceled context ends the retry", attempts)
	}
}

func TestIsRetryableWriteError(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"deadlock", deadlockError(), true},
		{"wrapped deadlock", fmt.Errorf("record the wiki history: %w", deadlockError()), true},
		{"lock wait timeout", &mysqldriver.MySQLError{Number: 1205}, true},
		{"duplicate key", &mysqldriver.MySQLError{Number: 1062}, false},
		{"bad connection", driver.ErrBadConn, true},
		{"connection closed", sql.ErrConnDone, true},
		{"canceled", context.Canceled, false},
		{"deadline", context.DeadlineExceeded, false},
		{"network write", &net.OpError{Op: "write", Err: syscall.EPIPE}, true},
		{"connection reset", syscall.ECONNRESET, true},
		{"connection refused", syscall.ECONNREFUSED, true},
		{"sqlite busy", codedError(5), true},
		{"sqlite locked", codedError(6), true},
		{"sqlite busy recovery extended", codedError(261), true},
		{"sqlite busy snapshot extended", codedError(517), true},
		{"sqlite locked shared cache extended", codedError(262), true},
		{"sqlite busy timeout extended", codedError(773), true},
		{"sqlite constraint", codedError(19), false},
		{"sqlite foreign key extended", codedError(787), false},
		{"plain", errors.New("boom"), false},
		{"nil", nil, false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := isRetryableWriteError(test.err); got != test.want {
				t.Fatalf("isRetryableWriteError(%v) = %t, want %t", test.err, got, test.want)
			}
		})
	}
}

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
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
)

func TestBuildSQLiteMetaDSNEscapesPath(t *testing.T) {
	// Escape URI delimiters but preserve existing escapes so upgrades
	// continue to open the same file.
	dsn := buildSQLiteMetaDSN("data?copy/notes#1%20.db")
	if !strings.HasPrefix(dsn, "file:data%3Fcopy/notes%231%20.db?") {
		t.Fatalf("unexpected SQLite URI: %q", dsn)
	}
}

func TestSQLiteMetaTransactionReservesWriterBeforeReading(t *testing.T) {
	ctx := t.Context()
	db, err := openSQLiteMetaDB(filepath.Join(t.TempDir(), "metadata.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.ExecContext(ctx, "CREATE TABLE runs (id INTEGER PRIMARY KEY)"); err != nil {
		t.Fatal(err)
	}
	// Keep a second connection available to interleave writes without sleeps.
	other, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if _, err := other.ExecContext(ctx, "PRAGMA busy_timeout = 0"); err != nil {
		t.Fatal(err)
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	var count int
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM runs").Scan(&count); err != nil {
		t.Fatal(err)
	}

	// A deferred transaction lets this insert commit and invalidates the
	// snapshot the first connection needs to finish its read-modify-write.
	_, err = other.ExecContext(ctx, "INSERT INTO runs VALUES (2)")
	var coded interface{ Code() int }
	if !errors.As(err, &coded) || coded.Code() != sqliteBusy {
		t.Errorf("competing insert = %v, want SQLITE_BUSY", err)
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO runs VALUES (1)"); err != nil {
		t.Fatalf("write after reading: %v", err)
	}

	// WAL readers can still see the last committed state.
	if err := other.QueryRowContext(ctx, "SELECT COUNT(*) FROM runs").Scan(&count); err != nil || count != 0 {
		t.Fatalf("concurrent read = %d, %v, want 0 rows", count, err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if _, err := other.ExecContext(ctx, "INSERT INTO runs VALUES (2)"); err != nil {
		t.Fatalf("write after commit: %v", err)
	}
}

func TestSQLiteMetadataExtendedBusy(t *testing.T) {
	// A deferred WAL reader gives us a deterministic extended busy error
	// without racing another process during WAL recovery.
	db, err := sql.Open(sqlite.DriverName, filepath.Join(t.TempDir(), "metadata.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("PRAGMA journal_mode=WAL; CREATE TABLE runs(id)"); err != nil {
		t.Fatal(err)
	}
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec("SELECT * FROM runs"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO runs VALUES (1)"); err != nil {
		t.Fatal(err)
	}
	_, err = tx.Exec("INSERT INTO runs VALUES (2)")
	var coded interface{ Code() int }
	if !errors.As(err, &coded) || coded.Code() != 517 { // SQLITE_BUSY_SNAPSHOT
		t.Fatalf("stale write = %v, want SQLITE_BUSY_SNAPSHOT", err)
	}
	if !hasSQLitePrimaryCode(err, sqliteBusy) {
		t.Fatalf("expected primary code SQLITE_BUSY for %v", err)
	}
}

func TestSQLiteMetadataRegexp(t *testing.T) {
	if err := registerSQLiteRegexp(); err != nil {
		t.Fatal(err)
	}
	db, err := openSQLiteMetaDB(filepath.Join(t.TempDir(), "metadata.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var match bool
	if err := db.QueryRow("SELECT 'go,sql' REGEXP '(^|,)sql$'").Scan(&match); err != nil || !match {
		t.Fatalf("metadata REGEXP = %v, %v", match, err)
	}
}

func TestSQLiteMetadataReopensLegacyPath(t *testing.T) {
	for _, tc := range []struct{ name, uri, file, sep string }{
		{"query", "workspace", "workspace", "?"},
		{"fragment", "workspace", "workspace", "#"},
		{"mixed", "work%20%oops", "work %oops", "#"},
		{"nul", "work%00suffix", "work", "#"},
		{"literal", "work%2500", "work%00", "#"},
		{"parent", "missing%2F..%2Fwork", "work", "#"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			physical := filepath.Join(dir, tc.file)
			path := filepath.Join(dir, tc.uri+tc.sep+"copy", "metadata.db")
			full := filepath.Join(physical+tc.sep+"copy", "metadata.db")
			if err := os.Mkdir(filepath.Dir(full), 0700); err != nil {
				if tc.sep == "?" && runtime.GOOS == "windows" {
					t.Skip("Windows does not allow '?' in a directory name")
				}
				t.Fatal(err)
			}
			// The raw URI used by older desktop versions opened the prefix.
			old, err := sql.Open(sqlite.DriverName, physical)
			if err != nil {
				t.Fatal(err)
			}
			defer old.Close()
			if _, err := old.Exec("CREATE TABLE user(id); CREATE TABLE knowledgebase(id); INSERT INTO knowledgebase VALUES (7)"); err != nil {
				t.Fatal(err)
			}
			db, err := openSQLiteMetaDB(path)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			var id int
			if err := db.QueryRow("SELECT id FROM knowledgebase").Scan(&id); err != nil || id != 7 {
				t.Fatalf("legacy dataset = %d, %v", id, err)
			}
			if _, err := os.Stat(full); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("unexpected second store at %s: %v", full, err)
			}
		})
	}
}

func TestSQLiteMetadataWriterDeadline(t *testing.T) {
	db, err := openSQLiteMetaDB(filepath.Join(t.TempDir(), "metadata.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	writer, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Rollback()
	other, err := db.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()

	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	if tx, err := other.BeginTx(ctx, nil); tx != nil || !errors.Is(err, context.DeadlineExceeded) {
		if tx != nil {
			tx.Rollback()
		}
		t.Fatalf("waiting writer returned %v, want deadline exceeded", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("waiting for the writer took %s after a 50ms deadline", elapsed)
	}
	if err := writer.Rollback(); err != nil {
		t.Fatal(err)
	}
	var timeout int
	if err := other.QueryRowContext(t.Context(), "PRAGMA busy_timeout").Scan(&timeout); err != nil || timeout != 5000 {
		t.Fatalf("busy_timeout = %d, %v", timeout, err)
	}
	if _, err := other.ExecContext(t.Context(), "CREATE TABLE after_cancel(id)"); err != nil {
		t.Fatal(err)
	}
}

func TestSQLiteMetadataPathDoesNotAdoptUnrelatedFiles(t *testing.T) {
	dir := t.TempDir()
	prefix := filepath.Join(dir, "work %oops")
	path := filepath.Join(dir, "work%20%oops#copy", "metadata.db")
	if err := os.Mkdir(prefix+"#copy", 0700); err != nil {
		t.Fatal(err)
	}
	check := func() {
		t.Helper()
		if got, err := sqliteMetaPath(path); err != nil || got != path {
			t.Fatalf("selected %q, %v, want %q", got, err, path)
		}
	}
	check()
	if err := os.WriteFile(prefix, []byte("unrelated"), 0600); err != nil {
		t.Fatal(err)
	}
	check()
	if err := os.Remove(prefix); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open(sqlite.DriverName, prefix)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("CREATE TABLE user(id)"); err != nil {
		t.Fatal(err)
	}
	check()
	// One directory can have a persistent ingestion queue. If two distinct
	// stores exist, startup cannot safely guess which one owns that queue.
	if _, err := db.Exec("CREATE TABLE knowledgebase(id)"); err != nil {
		t.Fatal(err)
	}
	t.Run("same file via symlink", func(t *testing.T) {
		full := filepath.Join(prefix+"#copy", "metadata.db")
		if err := os.Symlink(prefix, full); err != nil {
			if runtime.GOOS == "windows" {
				t.Skipf("cannot create symlink: %v", err)
			}
			t.Fatal(err)
		}
		defer os.Remove(full)
		want, _, _ := strings.Cut(path, "#")
		if got, err := sqliteMetaPath(path); err != nil || got != want {
			t.Fatalf("selected %q, %v, want %q", got, err, want)
		}
	})
	current, err := sql.Open(sqlite.DriverName, buildSQLiteMetaDSN(path))
	if err != nil {
		t.Fatal(err)
	}
	defer current.Close()
	if _, err := current.Exec("CREATE TABLE user(id); CREATE TABLE knowledgebase(id)"); err != nil {
		t.Fatal(err)
	}
	if _, err := sqliteMetaPath(path); err == nil || !strings.Contains(err.Error(), "ambiguous SQLite metadata") {
		t.Fatalf("expected conflicting stores to stop startup, got %v", err)
	}
}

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
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/glebarez/sqlite"
)

const (
	sqliteWriterTimeout = 5 * time.Second
	sqliteBusy          = 5
	sqliteNotADB        = 26
)

// SQLite keeps the primary result in the low byte of extended errors
// such as SQLITE_BUSY_RECOVERY returned while another process recovers a WAL.
func hasSQLitePrimaryCode(err error, want int) bool {
	var code interface{ Code() int }
	return errors.As(err, &code) && code.Code()&0xff == want
}

var sqliteBusyPragma = fmt.Sprintf("busy_timeout(%d)", sqliteWriterTimeout.Milliseconds())

var sqliteURIEscape = regexp.MustCompile(`%[[:xdigit:]]{2}`)

// SQLite stops the filename at %00 and decodes each valid escape once,
// even next to a literal '%'. The driver still takes the original URI.
func statSQLiteFile(name string) (os.FileInfo, error) {
	name, _, _ = strings.Cut(name, "%00")
	path := sqliteURIEscape.ReplaceAllStringFunc(name, func(escape string) string {
		decoded, _ := url.PathUnescape(escape) // always a valid %HH
		return decoded
	})
	// Let the OS resolve links before "..". SQLite also collapses a
	// missing directory followed by "..", where Stat returns ENOENT.
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		if clean := filepath.Clean(path); clean != path {
			return os.Stat(clean)
		}
	}
	return info, err
}

// A raw file: URI used to stop at the first '?' or '#'. A desktop upgrade
// must reopen that database before the persistent ingestion queue starts.
// Only reuse a regular file with the metadata schema, never an arbitrary
// file or directory that happens to share the prefix.
func sqliteMetaPath(path string) (string, error) {
	i := strings.IndexAny(path, "?#")
	if i <= 0 {
		return path, nil
	}
	legacy := path[:i]
	info, err := statSQLiteFile(legacy)
	if errors.Is(err, os.ErrNotExist) || (err == nil && !info.Mode().IsRegular()) {
		return path, nil
	}
	if err != nil {
		return "", err
	}
	db, err := sql.Open(sqlite.DriverName, "file:"+filepath.ToSlash(legacy)+"?mode=ro")
	if err != nil {
		return "", err
	}
	defer db.Close()
	var tables int
	err = db.QueryRow("SELECT count(*) FROM sqlite_master WHERE type='table' AND name IN ('user', 'knowledgebase')").Scan(&tables)
	if err != nil {
		if hasSQLitePrimaryCode(err, sqliteNotADB) {
			return path, nil
		}
		return "", fmt.Errorf("inspect legacy metadata file %q: %w", legacy, err)
	}
	if tables != 2 {
		return path, nil
	}
	// Follow links as SQLite does. A second populated file could belong to
	// a different store, but both would use the same persistent queue.
	full, err := statSQLiteFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return legacy, nil
	}
	if err != nil {
		return "", err
	}
	if os.SameFile(info, full) || (full.Mode().IsRegular() && full.Size() == 0) {
		return legacy, nil
	}
	return "", fmt.Errorf("ambiguous SQLite metadata: both %q and %q exist, check which belongs to this workspace", legacy, path)
}

// Reserve the SQLite writer at BEGIN for read-write transactions. Otherwise
// a worker can commit between a read and its dependent write, leaving a stale
// WAL snapshot (SQLITE_BUSY_SNAPSHOT) that busy_timeout cannot fix.
func buildSQLiteMetaDSN(path string) string {
	// Escape URI delimiters without re-encoding existing %xx sequences.
	// Otherwise an upgrade could open a different database.
	file := strings.NewReplacer("?", "%3F", "#", "%23").Replace(filepath.ToSlash(path))
	return "file:" + file +
		"?_txlock=immediate&_pragma=" + sqliteBusyPragma + "&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)"
}

func openSQLiteMetaDB(path string) (*sql.DB, error) {
	path, err := sqliteMetaPath(path)
	if err != nil {
		return nil, err
	}
	dsn := buildSQLiteMetaDSN(path)
	// Use the registered driver so the REGEXP function remains available.
	db, err := sql.Open(sqlite.DriverName, dsn)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	return sql.OpenDB(sqliteMetaConnector{driver: db.Driver(), dsn: dsn}), nil
}

type sqliteMetaConnector struct {
	driver driver.Driver
	dsn    string
}

func (c sqliteMetaConnector) Driver() driver.Driver { return c.driver }

// Preserve the optional driver methods used by database/sql.
type sqliteConn interface {
	driver.Conn
	driver.ConnBeginTx
	driver.ConnPrepareContext
	driver.ExecerContext
	driver.QueryerContext
	driver.Pinger
}

func (c sqliteMetaConnector) Connect(_ context.Context) (driver.Conn, error) {
	raw, err := c.driver.Open(c.dsn)
	if err != nil {
		return nil, err
	}
	conn, ok := raw.(sqliteConn)
	if !ok {
		raw.Close()
		return nil, fmt.Errorf("unexpected SQLite metadata driver connection %T", raw)
	}
	return sqliteMetaConn{conn}, nil
}

type sqliteMetaConn struct{ sqliteConn }

// glebarez/go-sqlite runs BEGIN with a background context. Keep the existing
// five-second busy timeout for statements, but let callers cancel a wait for
// the writer. Only retry BEGIN, before any transaction callback has run.
func (c sqliteMetaConn) BeginTx(ctx context.Context, opts driver.TxOptions) (tx driver.Tx, err error) {
	if opts.ReadOnly || ctx.Done() == nil {
		return c.sqliteConn.BeginTx(ctx, opts)
	}
	// database/sql owns this connection exclusively until BeginTx returns.
	if _, err = c.ExecContext(context.Background(), "PRAGMA busy_timeout(0)", nil); err != nil {
		return nil, err
	}
	defer func() {
		if _, restoreErr := c.ExecContext(context.Background(), "PRAGMA "+sqliteBusyPragma, nil); restoreErr != nil {
			if err == nil && tx != nil {
				_ = tx.Rollback()
			}
			tx, err = nil, driver.ErrBadConn
		}
	}()

	until := time.Now().Add(sqliteWriterTimeout)
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		tx, err = c.sqliteConn.BeginTx(ctx, opts)
		if !hasSQLitePrimaryCode(err, sqliteBusy) || !time.Now().Before(until) {
			return tx, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(10 * time.Millisecond):
		}
	}
}

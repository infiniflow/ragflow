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

//go:build integration

package connector

import (
	"database/sql"
	"errors"
	"io"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
)

func TestMySQLConnectorIncrementalWindowTimeZone_Integration(t *testing.T) {
	for _, timeZone := range []string{"-05:00", "+00:00", "+08:00"} {
		for _, column := range []string{"timestamp_at", "utc_datetime_at"} {
			t.Run(timeZone+"/"+column, func(t *testing.T) {
				connector := newMySQLProductsConnector(t, timeZone, column, map[string]string{
					"before": "2026-07-01T09:59:59Z",
					"inside": "2026-07-01T10:30:00Z",
					"after":  "2026-07-01T11:00:01Z",
				})

				got := syncMySQLProducts(t, connector, "2026-07-01T10:00:00Z", "2026-07-01T11:00:00Z")

				if want := []string{"mysql:shop:inside"}; !slices.Equal(got, want) {
					t.Fatalf("documents = %v, want %v", got, want)
				}
			})
		}
	}
}

// A server east of UTC delivered each change late, by its UTC offset. Changes
// that were still waiting at the time of an upgrade must still arrive.
func TestMySQLConnectorIncrementalWindowWaitingChange_Integration(t *testing.T) {
	connector := newMySQLProductsConnector(t, "+08:00", "timestamp_at", map[string]string{
		"waiting": "2026-07-01T02:30:00Z",
	})

	got := syncMySQLProducts(t, connector, "2026-07-01T10:00:00Z", "2026-07-01T11:00:00Z")

	if want := []string{"mysql:shop:waiting"}; !slices.Equal(got, want) {
		t.Fatalf("documents = %v, want %v", got, want)
	}
}

// newMySQLProductsConnector creates products that changed at the given times,
// and a connector whose sessions get timeZone as the server default.
func newMySQLProductsConnector(t *testing.T, timeZone, timestampColumn string, changedAt map[string]string) *MySQLConnector {
	t.Helper()
	dsn := os.Getenv("RAGFLOW_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("RAGFLOW_TEST_MYSQL_DSN unset: this test needs a throwaway MySQL database")
	}
	open := func(string) (*sql.DB, error) {
		cfg, err := mysql.ParseDSN(dsn)
		if err != nil {
			return nil, err
		}
		cfg.ParseTime = true
		cfg.Params = map[string]string{"time_zone": "'" + timeZone + "'"}
		return sql.Open("mysql", cfg.FormatDSN())
	}
	db, err := open("")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.Exec("CREATE TABLE connector_sync_products (id VARCHAR(20) PRIMARY KEY, timestamp_at TIMESTAMP, utc_datetime_at DATETIME)"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := db.Exec("DROP TABLE connector_sync_products"); err != nil {
			t.Errorf("drop table: %v", err)
		}
	})
	for id, changed := range changedAt {
		at := mustTime(t, changed)
		if _, err := db.Exec("INSERT INTO connector_sync_products VALUES (?, FROM_UNIXTIME(?), ?)", id, at.Unix(), at.UTC().Format(time.DateTime)); err != nil {
			t.Fatal(err)
		}
	}
	return &MySQLConnector{
		database:        "shop",
		query:           "SELECT * FROM connector_sync_products",
		idColumn:        "id",
		timestampColumn: timestampColumn,
		batchSize:       10,
		openDB:          open,
	}
}

// syncMySQLProducts returns the source IDs that one sync window selects.
func syncMySQLProducts(t *testing.T, connector *MySQLConnector, windowStart, windowEnd string) []string {
	t.Helper()
	start := mustTime(t, windowStart)
	session, err := connector.OpenSync(t.Context(), SyncRequest{WindowStart: &start, WindowEnd: mustTime(t, windowEnd)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { session.Close() })
	batch, err := session.NextBatch(t.Context())
	if err != nil && !errors.Is(err, io.EOF) {
		t.Fatal(err)
	}
	var ids []string
	for _, document := range batch.Documents {
		ids = append(ids, document.SourceID)
	}
	return ids
}

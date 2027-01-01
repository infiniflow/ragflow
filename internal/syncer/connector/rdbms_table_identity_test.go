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

package connector

import (
	"context"
	"crypto/md5"
	"database/sql/driver"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"slices"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
)

type rdbmsDialectFixture struct {
	name            string
	tablePrefix     string
	customPrefix    string
	showTablesSQL   string
	tableListCol    string
	selectTableSQL  func(table string) string
	orderedTableSQL func(table string) string
	pruneTableSQL   func(table string) string
	newConnector    func(t *testing.T, cfg map[string]any, expect func(sqlmock.Sqlmock)) Connector
}

func rdbmsDialects() []rdbmsDialectFixture {
	return []rdbmsDialectFixture{
		{
			name:          "mysql",
			tablePrefix:   "mysql-table",
			customPrefix:  "mysql",
			showTablesSQL: "SHOW TABLES",
			tableListCol:  "Tables_in_demo",
			selectTableSQL: func(table string) string {
				return fmt.Sprintf("SELECT * FROM `%s`", table)
			},
			orderedTableSQL: func(table string) string {
				return fmt.Sprintf("SELECT * FROM (SELECT * FROM `%s` ) AS ragflow_src ORDER BY ragflow_src.id ASC", table)
			},
			pruneTableSQL: func(table string) string {
				return fmt.Sprintf("SELECT ragflow_src.id FROM (SELECT * FROM `%s` ) AS ragflow_src", table)
			},
			newConnector: func(t *testing.T, cfg map[string]any, expect func(sqlmock.Sqlmock)) Connector {
				return newFixtureMySQLConnector(t, cfg, expect)
			},
		},
		{
			name:          "postgresql",
			tablePrefix:   "postgresql-table",
			customPrefix:  "postgresql",
			showTablesSQL: "SELECT table_name FROM information_schema.tables WHERE table_schema = 'public' AND table_type = 'BASE TABLE'",
			tableListCol:  "table_name",
			selectTableSQL: func(table string) string {
				return fmt.Sprintf(`SELECT * FROM "public".%s`, quotePostgresIdentifier(table))
			},
			orderedTableSQL: func(table string) string {
				return fmt.Sprintf(`SELECT * FROM (SELECT * FROM "public".%s ) AS ragflow_src ORDER BY ragflow_src.id ASC`, quotePostgresIdentifier(table))
			},
			pruneTableSQL: func(table string) string {
				return fmt.Sprintf(`SELECT ragflow_src.id FROM (SELECT * FROM "public".%s ) AS ragflow_src`, quotePostgresIdentifier(table))
			},
			newConnector: func(t *testing.T, cfg map[string]any, expect func(sqlmock.Sqlmock)) Connector {
				return newFixturePostgresConnector(t, cfg, expect)
			},
		},
	}
}

func baseRDBMSConfig(overrides map[string]any) map[string]any {
	cfg := map[string]any{
		"host":            "127.0.0.1",
		"database":        "demo",
		"id_column":       "id",
		"content_columns": "body",
		"batch_size":      1,
		"credentials": map[string]any{
			"username": "tester",
			"password": "secret",
		},
	}
	for k, v := range overrides {
		if v == nil {
			delete(cfg, k)
			continue
		}
		cfg[k] = v
	}
	return cfg
}

type rdbmsTableExpectation struct {
	querySQL string
	columns  []string
	rows     [][]driver.Value
}

func expectRDBMSTableScan(
	d rdbmsDialectFixture,
	tables []string,
	expectations ...rdbmsTableExpectation,
) func(sqlmock.Sqlmock) {
	return func(mock sqlmock.Sqlmock) {
		tableRows := sqlmock.NewRows([]string{d.tableListCol})
		for _, table := range tables {
			tableRows.AddRow(table)
		}
		mock.ExpectQuery(regexp.QuoteMeta(d.showTablesSQL)).WillReturnRows(tableRows)
		for _, exp := range expectations {
			rows := sqlmock.NewRows(exp.columns)
			for _, vals := range exp.rows {
				rows.AddRow(vals...)
			}
			mock.ExpectQuery(regexp.QuoteMeta(exp.querySQL)).WillReturnRows(rows)
		}
		mock.ExpectClose()
	}
}

func newTwoTableSyncConnector(t *testing.T, d rdbmsDialectFixture) Connector {
	t.Helper()
	return d.newConnector(t, baseRDBMSConfig(nil), expectRDBMSTableScan(
		d,
		[]string{"policies", "articles"},
		rdbmsTableExpectation{
			querySQL: d.orderedTableSQL("articles"),
			columns:  []string{"id", "body"},
			rows:     [][]driver.Value{{1, "Article A"}},
		},
		rdbmsTableExpectation{
			querySQL: d.orderedTableSQL("policies"),
			columns:  []string{"id", "body"},
			rows:     [][]driver.Value{{1, "Policy B"}},
		},
	))
}

func drainBatches[B any](
	t *testing.T,
	closer io.Closer,
	next func(context.Context) (B, error),
) []B {
	t.Helper()
	t.Cleanup(func() { _ = closer.Close() })
	var batches []B
	for {
		batch, err := next(t.Context())
		if errors.Is(err, io.EOF) {
			return batches
		}
		if err != nil {
			t.Fatalf("read batch %d: %v", len(batches)+1, err)
		}
		batches = append(batches, batch)
	}
}

func collectSyncBatches(t *testing.T, conn Connector, req SyncRequest) []SyncBatch {
	t.Helper()
	session, err := conn.OpenSync(t.Context(), req)
	if err != nil {
		t.Fatalf("open sync session: %v", err)
	}
	return drainBatches(t, session, session.NextBatch)
}

func collectPruneIDs(t *testing.T, conn Connector) []string {
	t.Helper()
	session, err := conn.OpenPrune(t.Context(), PruneRequest{})
	if err != nil {
		t.Fatalf("open prune session: %v", err)
	}
	batches := drainBatches(t, session, session.NextBatch)
	var ids []string
	for _, batch := range batches {
		for _, doc := range batch.Documents {
			ids = append(ids, doc.SourceID)
		}
	}
	return ids
}

func extractSyncSourceIDs(batches []SyncBatch) []string {
	var ids []string
	for _, batch := range batches {
		for _, doc := range batch.Documents {
			ids = append(ids, doc.SourceID)
		}
	}
	return ids
}

func assertStringSliceEqual(t *testing.T, label string, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("%s = %v, want %v", label, got, want)
	}
}

func assertSyncBatchSourceIDs(t *testing.T, batch SyncBatch, want ...string) {
	t.Helper()
	got := make([]string, len(batch.Documents))
	for i, doc := range batch.Documents {
		got[i] = doc.SourceID
	}
	assertStringSliceEqual(t, "source ids", got, want)
}

func assertSyncBatchThenEOF(t *testing.T, session SyncSession, want ...string) {
	t.Helper()
	batch, err := session.NextBatch(t.Context())
	if err != nil {
		t.Fatalf("NextBatch failed: %v", err)
	}
	assertSyncBatchSourceIDs(t, batch, want...)
	if _, err := session.NextBatch(t.Context()); !errors.Is(err, io.EOF) {
		t.Fatalf("NextBatch EOF = %v", err)
	}
}

func resumeSyncRequest(query, anchor string) SyncRequest {
	return SyncRequest{
		FromBeginning: true,
		Resume: &SyncCheckpoint{
			Cursor:   encodeRDBMSCursor(query, "id", anchor),
			SourceID: anchor,
		},
	}
}

func TestRDBMSTableScanDistinctIDsAcrossTables(t *testing.T) {
	for _, d := range rdbmsDialects() {
		t.Run(d.name, func(t *testing.T) {
			batches := collectSyncBatches(t, newTwoTableSyncConnector(t, d), SyncRequest{FromBeginning: true})
			wantFirst := fmt.Sprintf("%s:demo:articles:1", d.tablePrefix)
			wantSecond := fmt.Sprintf("%s:demo:policies:1", d.tablePrefix)

			if len(batches) != 2 {
				t.Fatalf("batch count = %d, want 2", len(batches))
			}
			assertSyncBatchSourceIDs(t, batches[0], wantFirst)
			assertSyncBatchSourceIDs(t, batches[1], wantSecond)
			if batches[0].Checkpoint == nil || batches[0].Checkpoint.SourceID != wantFirst {
				t.Fatalf("batch 1 checkpoint = %+v, want SourceID %q", batches[0].Checkpoint, wantFirst)
			}
		})
	}
}

func TestRDBMSTableScanResumeAcrossTableBoundary(t *testing.T) {
	for _, d := range rdbmsDialects() {
		t.Run(d.name, func(t *testing.T) {
			anchor := fmt.Sprintf("%s:demo:articles:1", d.tablePrefix)
			wantNext := fmt.Sprintf("%s:demo:policies:1", d.tablePrefix)
			batches := collectSyncBatches(t, newTwoTableSyncConnector(t, d), resumeSyncRequest("articles", anchor))
			assertStringSliceEqual(t, "resumed ids", extractSyncSourceIDs(batches), []string{wantNext})
		})
	}
}

func TestRDBMSTableScanPruneMatchesTableScopedIDs(t *testing.T) {
	for _, d := range rdbmsDialects() {
		t.Run(d.name, func(t *testing.T) {
			conn := d.newConnector(t, baseRDBMSConfig(nil), expectRDBMSTableScan(
				d,
				[]string{"policies", "articles"},
				rdbmsTableExpectation{
					querySQL: d.pruneTableSQL("articles"),
					columns:  []string{"id"},
					rows:     [][]driver.Value{{1}},
				},
				rdbmsTableExpectation{
					querySQL: d.pruneTableSQL("policies"),
					columns:  []string{"id"},
					rows:     [][]driver.Value{{1}},
				},
			))
			want := []string{
				fmt.Sprintf("%s:demo:articles:1", d.tablePrefix),
				fmt.Sprintf("%s:demo:policies:1", d.tablePrefix),
			}
			assertStringSliceEqual(t, "prune ids", collectPruneIDs(t, conn), want)
		})
	}
}

func TestRDBMSTableScanContentHashFallbackDistinctAcrossTables(t *testing.T) {
	sum := md5.Sum([]byte("【body】:\nIdentical text"))
	digest := hex.EncodeToString(sum[:])

	for _, d := range rdbmsDialects() {
		t.Run(d.name, func(t *testing.T) {
			cfg := baseRDBMSConfig(map[string]any{"id_column": nil, "batch_size": 10})
			conn := d.newConnector(t, cfg, expectRDBMSTableScan(
				d,
				[]string{"articles", "policies"},
				rdbmsTableExpectation{
					querySQL: d.selectTableSQL("articles"),
					columns:  []string{"body"},
					rows:     [][]driver.Value{{"Identical text"}},
				},
				rdbmsTableExpectation{
					querySQL: d.selectTableSQL("policies"),
					columns:  []string{"body"},
					rows:     [][]driver.Value{{"Identical text"}},
				},
			))
			batches := collectSyncBatches(t, conn, SyncRequest{FromBeginning: true})
			want := []string{
				fmt.Sprintf("%s:demo:articles:%s", d.tablePrefix, digest),
				fmt.Sprintf("%s:demo:policies:%s", d.tablePrefix, digest),
			}
			assertStringSliceEqual(t, "hash fallback ids", extractSyncSourceIDs(batches), want)
		})
	}
}

func TestRDBMSTableScanEscapesSpecialTableNamesAndResumes(t *testing.T) {
	specialTable := "team:alpha 100%"
	escaped := url.QueryEscape(specialTable)

	for _, d := range rdbmsDialects() {
		t.Run(d.name, func(t *testing.T) {
			cfg := baseRDBMSConfig(map[string]any{"batch_size": 10})
			anchor := fmt.Sprintf("%s:demo:%s:1", d.tablePrefix, escaped)
			wantNext := fmt.Sprintf("%s:demo:%s:2", d.tablePrefix, escaped)

			conn := d.newConnector(t, cfg, expectRDBMSTableScan(
				d,
				[]string{specialTable},
				rdbmsTableExpectation{
					querySQL: d.orderedTableSQL(specialTable),
					columns:  []string{"id", "body"},
					rows:     [][]driver.Value{{1, "First"}, {2, "Second"}},
				},
			))
			batches := collectSyncBatches(t, conn, resumeSyncRequest(specialTable, anchor))
			assertStringSliceEqual(t, "escaped table ids", extractSyncSourceIDs(batches), []string{wantNext})
		})
	}
}

func TestRDBMSTableScanRejectsInvalidResumeAnchorAtOpenSync(t *testing.T) {
	for _, d := range rdbmsDialects() {
		cases := []struct {
			name   string
			anchor string
		}{
			{name: "legacy table-less anchor", anchor: fmt.Sprintf("%s:demo:1", d.customPrefix)},
			{name: "legacy anchor with colon in row key", anchor: fmt.Sprintf("%s:demo:articles:1", d.customPrefix)},
			{name: "wrong table anchor", anchor: fmt.Sprintf("%s:demo:policies:1", d.tablePrefix)},
			{name: "wrong database anchor", anchor: fmt.Sprintf("%s:other:articles:1", d.tablePrefix)},
		}

		for _, tc := range cases {
			t.Run(d.name+"/"+tc.name, func(t *testing.T) {
				// No table-row SELECT should execute; connection closes immediately on rejection.
				conn := d.newConnector(t, baseRDBMSConfig(nil), expectRDBMSTableScan(d, []string{"articles"}))
				session, err := conn.OpenSync(t.Context(), resumeSyncRequest("articles", tc.anchor))
				if !errors.Is(err, ErrSyncResumeInvalid) {
					t.Fatalf("OpenSync error = %v, want ErrSyncResumeInvalid", err)
				}
				if session != nil {
					t.Fatalf("expected nil session on invalid resume anchor")
				}
			})
		}
	}
}

func TestRDBMSCustomQueryPreservesDatabaseScopedIdentity(t *testing.T) {
	customSQL := "SELECT id, body FROM articles UNION ALL SELECT id, body FROM policies"
	orderedCustom := "SELECT * FROM (" + customSQL + " ) AS ragflow_src ORDER BY ragflow_src.id ASC"
	pruneCustom := "SELECT ragflow_src.id FROM (" + customSQL + " ) AS ragflow_src"

	for _, d := range rdbmsDialects() {
		t.Run(d.name, func(t *testing.T) {
			cfg := baseRDBMSConfig(map[string]any{"query": customSQL, "batch_size": 10})
			anchor := fmt.Sprintf("%s:demo:1", d.customPrefix)
			wantSecond := fmt.Sprintf("%s:demo:2", d.customPrefix)

			syncConn := d.newConnector(t, cfg, func(mock sqlmock.Sqlmock) {
				mock.ExpectQuery(regexp.QuoteMeta(orderedCustom)).WillReturnRows(
					sqlmock.NewRows([]string{"id", "body"}).AddRow(1, "One").AddRow(2, "Two"),
				)
				mock.ExpectClose()
			})
			batches := collectSyncBatches(t, syncConn, resumeSyncRequest("", anchor))
			assertStringSliceEqual(t, "custom sync ids", extractSyncSourceIDs(batches), []string{wantSecond})

			pruneConn := d.newConnector(t, cfg, func(mock sqlmock.Sqlmock) {
				mock.ExpectQuery(regexp.QuoteMeta(pruneCustom)).WillReturnRows(
					sqlmock.NewRows([]string{"id"}).AddRow(2),
				)
				mock.ExpectClose()
			})
			assertStringSliceEqual(t, "custom prune ids", collectPruneIDs(t, pruneConn), []string{wantSecond})
		})
	}
}

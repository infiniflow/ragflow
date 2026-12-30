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
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"regexp"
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

func TestRDBMSTableScanDistinctIDsAcrossTablesSyncAndPrune(t *testing.T) {
	for _, d := range rdbmsDialects() {
		t.Run(d.name, func(t *testing.T) {
			cfg := baseRDBMSConfig(nil)
			syncConn := d.newConnector(t, cfg, func(mock sqlmock.Sqlmock) {
				mock.ExpectQuery(regexp.QuoteMeta(d.showTablesSQL)).WillReturnRows(
					sqlmock.NewRows([]string{d.tableListCol}).AddRow("policies").AddRow("articles"),
				)
				mock.ExpectQuery(regexp.QuoteMeta(d.orderedTableSQL("articles"))).WillReturnRows(
					sqlmock.NewRows([]string{"id", "body"}).AddRow(1, "Article A"),
				)
				mock.ExpectQuery(regexp.QuoteMeta(d.orderedTableSQL("policies"))).WillReturnRows(
					sqlmock.NewRows([]string{"id", "body"}).AddRow(1, "Policy B"),
				)
				mock.ExpectClose()
			})

			syncSession, err := syncConn.OpenSync(t.Context(), SyncRequest{FromBeginning: true})
			if err != nil {
				t.Fatalf("OpenSync failed: %v", err)
			}
			defer syncSession.Close()

			b1, err := syncSession.NextBatch(context.Background())
			if err != nil {
				t.Fatalf("batch 1 failed: %v", err)
			}
			b2, err := syncSession.NextBatch(context.Background())
			if err != nil {
				t.Fatalf("batch 2 failed: %v", err)
			}
			if _, err := syncSession.NextBatch(context.Background()); !errors.Is(err, io.EOF) {
				t.Fatalf("expected EOF, got %v", err)
			}

			wantFirst := fmt.Sprintf("%s:demo:articles:1", d.tablePrefix)
			wantSecond := fmt.Sprintf("%s:demo:policies:1", d.tablePrefix)
			if len(b1.Documents) != 1 || b1.Documents[0].SourceID != wantFirst {
				t.Fatalf("batch 1 docs = %+v, want SourceID %q", b1.Documents, wantFirst)
			}
			if len(b2.Documents) != 1 || b2.Documents[0].SourceID != wantSecond {
				t.Fatalf("batch 2 docs = %+v, want SourceID %q", b2.Documents, wantSecond)
			}
			if b1.Checkpoint == nil || b1.Checkpoint.SourceID != wantFirst {
				t.Fatalf("batch 1 checkpoint = %+v, want SourceID %q", b1.Checkpoint, wantFirst)
			}

			// Resume from batch 1 checkpoint across the table boundary into policies.
			resumeConn := d.newConnector(t, cfg, func(mock sqlmock.Sqlmock) {
				mock.ExpectQuery(regexp.QuoteMeta(d.showTablesSQL)).WillReturnRows(
					sqlmock.NewRows([]string{d.tableListCol}).AddRow("policies").AddRow("articles"),
				)
				mock.ExpectQuery(regexp.QuoteMeta(d.orderedTableSQL("articles"))).WillReturnRows(
					sqlmock.NewRows([]string{"id", "body"}).AddRow(1, "Article A"),
				)
				mock.ExpectQuery(regexp.QuoteMeta(d.orderedTableSQL("policies"))).WillReturnRows(
					sqlmock.NewRows([]string{"id", "body"}).AddRow(1, "Policy B"),
				)
				mock.ExpectClose()
			})
			resumed, err := resumeConn.OpenSync(t.Context(), SyncRequest{
				FromBeginning: true,
				Resume:        b1.Checkpoint,
			})
			if err != nil {
				t.Fatalf("resumed OpenSync failed: %v", err)
			}
			defer resumed.Close()

			rb, err := resumed.NextBatch(context.Background())
			if err != nil {
				t.Fatalf("resumed batch failed: %v", err)
			}
			if len(rb.Documents) != 1 || rb.Documents[0].SourceID != wantSecond {
				t.Fatalf("resumed docs = %+v, want SourceID %q", rb.Documents, wantSecond)
			}
			if _, err := resumed.NextBatch(context.Background()); !errors.Is(err, io.EOF) {
				t.Fatalf("resumed expected EOF, got %v", err)
			}

			// Prune must emit the exact same table-scoped SourceIDs.
			pruneConn := d.newConnector(t, cfg, func(mock sqlmock.Sqlmock) {
				mock.ExpectQuery(regexp.QuoteMeta(d.showTablesSQL)).WillReturnRows(
					sqlmock.NewRows([]string{d.tableListCol}).AddRow("policies").AddRow("articles"),
				)
				mock.ExpectQuery(regexp.QuoteMeta(d.pruneTableSQL("articles"))).WillReturnRows(
					sqlmock.NewRows([]string{"id"}).AddRow(1),
				)
				mock.ExpectQuery(regexp.QuoteMeta(d.pruneTableSQL("policies"))).WillReturnRows(
					sqlmock.NewRows([]string{"id"}).AddRow(1),
				)
				mock.ExpectClose()
			})
			pruneSession, err := pruneConn.OpenPrune(t.Context(), PruneRequest{})
			if err != nil {
				t.Fatalf("OpenPrune failed: %v", err)
			}
			defer pruneSession.Close()

			var pruneIDs []string
			for {
				pb, err := pruneSession.NextBatch(context.Background())
				if errors.Is(err, io.EOF) {
					break
				}
				if err != nil {
					t.Fatalf("prune NextBatch failed: %v", err)
				}
				for _, doc := range pb.Documents {
					pruneIDs = append(pruneIDs, doc.SourceID)
				}
			}
			if len(pruneIDs) != 2 || pruneIDs[0] != wantFirst || pruneIDs[1] != wantSecond {
				t.Fatalf("prune IDs = %v, want [%q %q]", pruneIDs, wantFirst, wantSecond)
			}
		})
	}
}

func TestRDBMSTableScanContentHashFallbackDistinctAcrossTables(t *testing.T) {
	for _, d := range rdbmsDialects() {
		t.Run(d.name, func(t *testing.T) {
			cfg := baseRDBMSConfig(map[string]any{
				"id_column":  nil,
				"batch_size": 10,
			})
			conn := d.newConnector(t, cfg, func(mock sqlmock.Sqlmock) {
				mock.ExpectQuery(regexp.QuoteMeta(d.showTablesSQL)).WillReturnRows(
					sqlmock.NewRows([]string{d.tableListCol}).AddRow("articles").AddRow("policies"),
				)
				mock.ExpectQuery(regexp.QuoteMeta(d.selectTableSQL("articles"))).WillReturnRows(
					sqlmock.NewRows([]string{"body"}).AddRow("Identical text"),
				)
				mock.ExpectQuery(regexp.QuoteMeta(d.selectTableSQL("policies"))).WillReturnRows(
					sqlmock.NewRows([]string{"body"}).AddRow("Identical text"),
				)
				mock.ExpectClose()
			})

			session, err := conn.OpenSync(t.Context(), SyncRequest{FromBeginning: true})
			if err != nil {
				t.Fatalf("OpenSync failed: %v", err)
			}
			defer session.Close()

			batch, err := session.NextBatch(context.Background())
			if err != nil {
				t.Fatalf("NextBatch failed: %v", err)
			}
			sum := md5.Sum([]byte("【body】:\nIdentical text"))
			digest := hex.EncodeToString(sum[:])
			wantA := fmt.Sprintf("%s:demo:articles:%s", d.tablePrefix, digest)
			wantB := fmt.Sprintf("%s:demo:policies:%s", d.tablePrefix, digest)
			if len(batch.Documents) != 2 || batch.Documents[0].SourceID != wantA || batch.Documents[1].SourceID != wantB {
				t.Fatalf("docs = %+v, want [%q %q]", batch.Documents, wantA, wantB)
			}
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

			conn := d.newConnector(t, cfg, func(mock sqlmock.Sqlmock) {
				mock.ExpectQuery(regexp.QuoteMeta(d.showTablesSQL)).WillReturnRows(
					sqlmock.NewRows([]string{d.tableListCol}).AddRow(specialTable),
				)
				mock.ExpectQuery(regexp.QuoteMeta(d.orderedTableSQL(specialTable))).WillReturnRows(
					sqlmock.NewRows([]string{"id", "body"}).
						AddRow(1, "First").
						AddRow(2, "Second"),
				)
				mock.ExpectClose()
			})

			session, err := conn.OpenSync(t.Context(), SyncRequest{
				FromBeginning: true,
				Resume: &SyncCheckpoint{
					Cursor:   encodeRDBMSCursor(specialTable, "id", anchor),
					SourceID: anchor,
				},
			})
			if err != nil {
				t.Fatalf("OpenSync failed: %v", err)
			}
			defer session.Close()

			batch, err := session.NextBatch(context.Background())
			if err != nil {
				t.Fatalf("NextBatch failed: %v", err)
			}
			if len(batch.Documents) != 1 || batch.Documents[0].SourceID != wantNext {
				t.Fatalf("docs = %+v, want %q", batch.Documents, wantNext)
			}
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
				cfg := baseRDBMSConfig(nil)
				conn := d.newConnector(t, cfg, func(mock sqlmock.Sqlmock) {
					mock.ExpectQuery(regexp.QuoteMeta(d.showTablesSQL)).WillReturnRows(
						sqlmock.NewRows([]string{d.tableListCol}).AddRow("articles"),
					)
					// No table-row SELECT should execute; connection closes immediately on rejection.
					mock.ExpectClose()
				})

				session, err := conn.OpenSync(t.Context(), SyncRequest{
					FromBeginning: true,
					Resume: &SyncCheckpoint{
						Cursor:   encodeRDBMSCursor("articles", "id", tc.anchor),
						SourceID: tc.anchor,
					},
				})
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
			cfg := baseRDBMSConfig(map[string]any{
				"query":      customSQL,
				"batch_size": 10,
			})
			anchor := fmt.Sprintf("%s:demo:1", d.customPrefix)
			wantSecond := fmt.Sprintf("%s:demo:2", d.customPrefix)

			syncConn := d.newConnector(t, cfg, func(mock sqlmock.Sqlmock) {
				mock.ExpectQuery(regexp.QuoteMeta(orderedCustom)).WillReturnRows(
					sqlmock.NewRows([]string{"id", "body"}).
						AddRow(1, "One").
						AddRow(2, "Two"),
				)
				mock.ExpectClose()
			})
			syncSession, err := syncConn.OpenSync(t.Context(), SyncRequest{
				FromBeginning: true,
				Resume: &SyncCheckpoint{
					Cursor:   encodeRDBMSCursor("", "id", anchor),
					SourceID: anchor,
				},
			})
			if err != nil {
				t.Fatalf("OpenSync custom query failed: %v", err)
			}
			defer syncSession.Close()

			batch, err := syncSession.NextBatch(context.Background())
			if err != nil {
				t.Fatalf("NextBatch failed: %v", err)
			}
			if len(batch.Documents) != 1 || batch.Documents[0].SourceID != wantSecond {
				t.Fatalf("docs = %+v, want %q", batch.Documents, wantSecond)
			}

			pruneConn := d.newConnector(t, cfg, func(mock sqlmock.Sqlmock) {
				mock.ExpectQuery(regexp.QuoteMeta(pruneCustom)).WillReturnRows(
					sqlmock.NewRows([]string{"id"}).AddRow(2),
				)
				mock.ExpectClose()
			})
			pruneSession, err := pruneConn.OpenPrune(t.Context(), PruneRequest{})
			if err != nil {
				t.Fatalf("OpenPrune custom query failed: %v", err)
			}
			defer pruneSession.Close()

			pb, err := pruneSession.NextBatch(context.Background())
			if err != nil {
				t.Fatalf("prune NextBatch failed: %v", err)
			}
			if len(pb.Documents) != 1 || pb.Documents[0].SourceID != wantSecond {
				t.Fatalf("prune docs = %+v, want %q", pb.Documents, wantSecond)
			}
		})
	}
}

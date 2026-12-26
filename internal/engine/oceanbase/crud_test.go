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

package oceanbase

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"

	"ragflow/internal/engine/types"
)

func TestInsertChunksFindsLaterVectorAndWaitsForSeekDBIndexRefresh(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	engine := newEngineWithDB("seekdb", "legacy_doc", db)
	engine.flags.enableFullTextSearch = false
	engine.indexRefreshEnabled = true

	tableName := "memory_tenant_1"
	mock.ExpectQuery(regexp.QuoteMeta("SELECT COUNT(*) FROM INFORMATION_SCHEMA.TABLES WHERE TABLE_SCHEMA = ? AND TABLE_NAME = ?")).
		WithArgs("legacy_doc", tableName).
		WillReturnRows(sqlmock.NewRows([]string{"COUNT(*)"}).AddRow(1))
	for _, column := range memoryIndexColumns {
		mock.ExpectQuery(regexp.QuoteMeta("SELECT COUNT(*) FROM INFORMATION_SCHEMA.STATISTICS WHERE TABLE_SCHEMA = ? AND TABLE_NAME = ? AND INDEX_NAME = ?")).
			WithArgs("legacy_doc", tableName, regularIndexName(tableName, column)).
			WillReturnRows(sqlmock.NewRows([]string{"COUNT(*)"}).AddRow(1))
	}
	mock.ExpectQuery(regexp.QuoteMeta("SELECT COUNT(*) FROM INFORMATION_SCHEMA.COLUMNS WHERE TABLE_SCHEMA = ? AND TABLE_NAME = ? AND COLUMN_NAME = ?")).
		WithArgs("legacy_doc", tableName, "q_2_vec").
		WillReturnRows(sqlmock.NewRows([]string{"COUNT(*)"}).AddRow(1))
	mock.ExpectQuery(regexp.QuoteMeta("SELECT COUNT(*) FROM INFORMATION_SCHEMA.STATISTICS WHERE TABLE_SCHEMA = ? AND TABLE_NAME = ? AND INDEX_NAME = ?")).
		WithArgs("legacy_doc", tableName, "q_2_vec_idx").
		WillReturnRows(sqlmock.NewRows([]string{"COUNT(*)"}).AddRow(1))
	mock.ExpectBegin()
	mock.ExpectExec("REPLACE INTO `memory_tenant_1`").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec("REPLACE INTO `memory_tenant_1`").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	mock.ExpectExec(regexp.QuoteMeta("CALL DBMS_INDEX_MANAGER.REFRESH()")).
		WillReturnResult(sqlmock.NewResult(0, 0))

	_, err = engine.InsertChunks(t.Context(), []map[string]interface{}{
		{
			"id": "memory-1_1", "message_id": "1", "memory_id": "memory-1",
			"content": "without a vector",
		},
		{
			"id": "memory-1_2", "message_id": "2", "memory_id": "memory-1",
			"content": "hello", "content_embed": []float64{0.1, 0.2},
		},
	}, tableName, "memory-1", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

// The transaction commits before the SeekDB refresh runs, so a refresh failure
// leaves the rows stored and must be reported as an unknown outcome.
func TestInsertChunksMarksRefreshFailureAfterCommitAsUnknownOutcome(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	engine := newEngineWithDB("seekdb", "legacy_doc", db)
	engine.flags.enableFullTextSearch = false
	engine.indexRefreshEnabled = true
	tableName := "memory_tenant_1"
	mock.ExpectQuery(regexp.QuoteMeta("SELECT COUNT(*) FROM INFORMATION_SCHEMA.TABLES WHERE TABLE_SCHEMA = ? AND TABLE_NAME = ?")).
		WithArgs("legacy_doc", tableName).
		WillReturnRows(sqlmock.NewRows([]string{"COUNT(*)"}).AddRow(1))
	for _, column := range memoryIndexColumns {
		mock.ExpectQuery(regexp.QuoteMeta("SELECT COUNT(*) FROM INFORMATION_SCHEMA.STATISTICS WHERE TABLE_SCHEMA = ? AND TABLE_NAME = ? AND INDEX_NAME = ?")).
			WithArgs("legacy_doc", tableName, regularIndexName(tableName, column)).
			WillReturnRows(sqlmock.NewRows([]string{"COUNT(*)"}).AddRow(1))
	}
	mock.ExpectQuery(regexp.QuoteMeta("SELECT COUNT(*) FROM INFORMATION_SCHEMA.COLUMNS WHERE TABLE_SCHEMA = ? AND TABLE_NAME = ? AND COLUMN_NAME = ?")).
		WithArgs("legacy_doc", tableName, "q_2_vec").
		WillReturnRows(sqlmock.NewRows([]string{"COUNT(*)"}).AddRow(1))
	mock.ExpectQuery(regexp.QuoteMeta("SELECT COUNT(*) FROM INFORMATION_SCHEMA.STATISTICS WHERE TABLE_SCHEMA = ? AND TABLE_NAME = ? AND INDEX_NAME = ?")).
		WithArgs("legacy_doc", tableName, "q_2_vec_idx").
		WillReturnRows(sqlmock.NewRows([]string{"COUNT(*)"}).AddRow(1))
	mock.ExpectBegin()
	mock.ExpectExec("REPLACE INTO `memory_tenant_1`").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	mock.ExpectExec(regexp.QuoteMeta("CALL DBMS_INDEX_MANAGER.REFRESH()")).
		WillReturnError(errors.New("refresh failed"))

	_, err = engine.InsertChunks(t.Context(), []map[string]interface{}{{
		"id": "memory-1_1", "message_id": "1", "memory_id": "memory-1",
		"content": "hello", "content_embed": []float64{0.1, 0.2},
	}}, tableName, "memory-1", "")
	if !errors.Is(err, types.ErrInsertOutcomeUnknown) {
		t.Fatalf("InsertChunks() error = %v, want ErrInsertOutcomeUnknown", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

// A lost COMMIT acknowledgement does not prove the rows were rejected: the
// server may have applied the commit. The failure must be reported as an
// unknown outcome so callers keep the reservation instead of releasing it.
func TestInsertChunksMarksCommitFailureAsUnknownOutcome(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	engine := newEngineWithDB("seekdb", "legacy_doc", db)
	engine.flags.enableFullTextSearch = false
	tableName := "memory_tenant_1"
	mock.ExpectQuery(regexp.QuoteMeta("SELECT COUNT(*) FROM INFORMATION_SCHEMA.TABLES WHERE TABLE_SCHEMA = ? AND TABLE_NAME = ?")).
		WithArgs("legacy_doc", tableName).
		WillReturnRows(sqlmock.NewRows([]string{"COUNT(*)"}).AddRow(1))
	for _, column := range memoryIndexColumns {
		mock.ExpectQuery(regexp.QuoteMeta("SELECT COUNT(*) FROM INFORMATION_SCHEMA.STATISTICS WHERE TABLE_SCHEMA = ? AND TABLE_NAME = ? AND INDEX_NAME = ?")).
			WithArgs("legacy_doc", tableName, regularIndexName(tableName, column)).
			WillReturnRows(sqlmock.NewRows([]string{"COUNT(*)"}).AddRow(1))
	}
	mock.ExpectQuery(regexp.QuoteMeta("SELECT COUNT(*) FROM INFORMATION_SCHEMA.COLUMNS WHERE TABLE_SCHEMA = ? AND TABLE_NAME = ? AND COLUMN_NAME = ?")).
		WithArgs("legacy_doc", tableName, "q_2_vec").
		WillReturnRows(sqlmock.NewRows([]string{"COUNT(*)"}).AddRow(1))
	mock.ExpectQuery(regexp.QuoteMeta("SELECT COUNT(*) FROM INFORMATION_SCHEMA.STATISTICS WHERE TABLE_SCHEMA = ? AND TABLE_NAME = ? AND INDEX_NAME = ?")).
		WithArgs("legacy_doc", tableName, "q_2_vec_idx").
		WillReturnRows(sqlmock.NewRows([]string{"COUNT(*)"}).AddRow(1))
	mock.ExpectBegin()
	mock.ExpectExec("REPLACE INTO `memory_tenant_1`").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit().WillReturnError(errors.New("commit acknowledgement lost"))

	_, err = engine.InsertChunks(t.Context(), []map[string]interface{}{{
		"id": "memory-1_1", "message_id": "1", "memory_id": "memory-1",
		"content": "hello", "content_embed": []float64{0.1, 0.2},
	}}, tableName, "memory-1", "")
	if !errors.Is(err, types.ErrInsertOutcomeUnknown) {
		t.Fatalf("InsertChunks() error = %v, want ErrInsertOutcomeUnknown", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestInsertChunksReturnsNormalizationErrorWithoutPanic(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	engine := newEngineWithDB("seekdb", "legacy_doc", db)
	engine.flags.enableFullTextSearch = false
	tableName := "memory_tenant_1"
	mock.ExpectQuery(regexp.QuoteMeta("SELECT COUNT(*) FROM INFORMATION_SCHEMA.TABLES WHERE TABLE_SCHEMA = ? AND TABLE_NAME = ?")).
		WithArgs("legacy_doc", tableName).
		WillReturnRows(sqlmock.NewRows([]string{"COUNT(*)"}).AddRow(1))
	for _, column := range memoryIndexColumns {
		mock.ExpectQuery(regexp.QuoteMeta("SELECT COUNT(*) FROM INFORMATION_SCHEMA.STATISTICS WHERE TABLE_SCHEMA = ? AND TABLE_NAME = ? AND INDEX_NAME = ?")).
			WithArgs("legacy_doc", tableName, regularIndexName(tableName, column)).
			WillReturnRows(sqlmock.NewRows([]string{"COUNT(*)"}).AddRow(1))
	}
	mock.ExpectQuery(regexp.QuoteMeta("SELECT COUNT(*) FROM INFORMATION_SCHEMA.COLUMNS WHERE TABLE_SCHEMA = ? AND TABLE_NAME = ? AND COLUMN_NAME = ?")).
		WithArgs("legacy_doc", tableName, "q_2_vec").
		WillReturnRows(sqlmock.NewRows([]string{"COUNT(*)"}).AddRow(1))
	mock.ExpectQuery(regexp.QuoteMeta("SELECT COUNT(*) FROM INFORMATION_SCHEMA.STATISTICS WHERE TABLE_SCHEMA = ? AND TABLE_NAME = ? AND INDEX_NAME = ?")).
		WithArgs("legacy_doc", tableName, "q_2_vec_idx").
		WillReturnRows(sqlmock.NewRows([]string{"COUNT(*)"}).AddRow(1))
	mock.ExpectBegin()
	mock.ExpectRollback()

	_, err = engine.InsertChunks(t.Context(), []map[string]interface{}{{
		"id": "memory-1_1", "message_id": "1", "q_2_vec": "invalid",
	}}, tableName, "memory-1", "")
	if err == nil {
		t.Fatal("InsertChunks() error = nil, want vector normalization error")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestUpdateChunksRejectsUnsupportedRemoveType(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	engine := newEngineWithDB("oceanbase", "legacy_doc", db)
	tableName := "memory_tenant_1"
	mock.ExpectQuery(regexp.QuoteMeta("SELECT COUNT(*) FROM INFORMATION_SCHEMA.TABLES WHERE TABLE_SCHEMA = ? AND TABLE_NAME = ?")).
		WithArgs("legacy_doc", tableName).
		WillReturnRows(sqlmock.NewRows([]string{"COUNT(*)"}).AddRow(1))

	err = engine.UpdateChunks(t.Context(), map[string]interface{}{"id": "memory-1_1"},
		map[string]interface{}{"remove": []string{"forget_at"}}, tableName, "memory-1")
	if err == nil {
		t.Fatal("UpdateChunks() error = nil, want unsupported remove type error")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestUpdateChunksBindsLegacyExtraPatch(t *testing.T) {
	db, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherEqual))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	engine := newEngineWithDB("seekdb", "legacy_doc", db)

	const table = "ragflow_tenant_1"
	mock.ExpectQuery("SELECT COUNT(*) FROM INFORMATION_SCHEMA.TABLES WHERE TABLE_SCHEMA = ? AND TABLE_NAME = ?").
		WithArgs("legacy_doc", table).
		WillReturnRows(sqlmock.NewRows([]string{"COUNT(*)"}).AddRow(1))
	mock.ExpectQuery(chunkTableSchemaSQL).
		WithArgs("legacy_doc", table).
		WillReturnRows(sqlmock.NewRows([]string{"COLUMN_NAME", "TABLE_COLLATION"}).
			AddRow("id", "utf8mb4_unicode_ci").AddRow("kb_id", "utf8mb4_unicode_ci").
			AddRow("available_int", "utf8mb4_unicode_ci").AddRow("extra", "utf8mb4_unicode_ci"))

	mock.ExpectExec("UPDATE `ragflow_tenant_1` SET `available_int` = ?, `extra` = "+
		"JSON_REMOVE(JSON_SET(COALESCE(CASE WHEN JSON_TYPE(`extra`) <> 'NULL' THEN `extra` END, JSON_OBJECT()), "+
		"?, CAST(? AS JSON), ?, CAST(? AS JSON)), ?) WHERE `kb_id` = ?").
		WithArgs(0, "$.children_kwd", `["child"]`, "$.token_num", "12", "$.compile_kwd", "kb-1").
		WillReturnResult(sqlmock.NewResult(0, 2))
	err = engine.UpdateChunks(t.Context(), nil, map[string]interface{}{
		"available_int": 0,
		"children_kwd":  []string{"child"},
		"token_num":     12,
		"remove":        "compile_kwd",
	}, table, "kb-1")
	if err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestWaitForIndexRefreshIsNoOpWhenDisabled(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	engine := newEngineWithDB("seekdb", "legacy_doc", db)
	if err := engine.waitForIndexRefresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

// The insert path resolves fields against the table that exists: a field the
// table has no column for must reach extra instead of appearing in REPLACE.
func TestInsertChunksRoutesMissingColumnToExtra(t *testing.T) {
	var replaceSQL string
	db, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherFunc(
		func(expectedSQL, actualSQL string) error {
			if strings.HasPrefix(actualSQL, "REPLACE INTO ") {
				replaceSQL = actualSQL
				return nil
			}
			return sqlmock.QueryMatcherRegexp.Match(expectedSQL, actualSQL)
		})))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	engine := newEngineWithDB("seekdb", "legacy_doc", db)
	engine.flags.enableFullTextSearch = false
	tableName := "ragflow_tenant_1"

	mock.ExpectQuery(regexp.QuoteMeta("SELECT COUNT(*) FROM INFORMATION_SCHEMA.TABLES WHERE TABLE_SCHEMA = ? AND TABLE_NAME = ?")).
		WithArgs("legacy_doc", tableName).
		WillReturnRows(sqlmock.NewRows([]string{"COUNT(*)"}).AddRow(1))
	for _, column := range chunkExtraColumns {
		mock.ExpectQuery(regexp.QuoteMeta("SELECT COUNT(*) FROM INFORMATION_SCHEMA.COLUMNS WHERE TABLE_SCHEMA = ? AND TABLE_NAME = ? AND COLUMN_NAME = ?")).
			WithArgs("legacy_doc", tableName, column.name).
			WillReturnRows(sqlmock.NewRows([]string{"COUNT(*)"}).AddRow(1))
	}
	for _, column := range chunkIndexColumns {
		mock.ExpectQuery(regexp.QuoteMeta("SELECT COUNT(*) FROM INFORMATION_SCHEMA.STATISTICS WHERE TABLE_SCHEMA = ? AND TABLE_NAME = ? AND INDEX_NAME = ?")).
			WithArgs("legacy_doc", tableName, regularIndexName(tableName, column)).
			WillReturnRows(sqlmock.NewRows([]string{"COUNT(*)"}).AddRow(1))
	}
	columnRows := sqlmock.NewRows([]string{"COLUMN_NAME", "TABLE_COLLATION"})
	for _, column := range chunkColumns {
		if column.name != "compile_kwd" {
			columnRows.AddRow(column.name, "utf8mb4_general_ci")
		}
	}
	mock.ExpectQuery(regexp.QuoteMeta(chunkTableSchemaSQL)).
		WithArgs("legacy_doc", tableName).
		WillReturnRows(columnRows)
	mock.ExpectBegin()
	mock.ExpectExec("REPLACE INTO").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	_, err = engine.InsertChunks(t.Context(), []map[string]interface{}{{
		"id": "chunk-1", "compile_kwd": "wiki", "content_with_weight": "hello",
	}}, tableName, "kb-1", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(replaceSQL, "`extra`") {
		t.Errorf("REPLACE did not write extra: %s", replaceSQL)
	}
	if strings.Contains(replaceSQL, "`compile_kwd`") {
		t.Errorf("REPLACE named a column the table lacks: %s", replaceSQL)
	}
}

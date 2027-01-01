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

package vastbase

import (
	"context"
	"database/sql/driver"
	"reflect"
	"regexp"
	"testing"

	"ragflow/internal/server/config"

	"github.com/DATA-DOG/go-sqlmock"
)

// TestChunkKeywordFieldClassification checks the chunk-only keyword columns
// added for the knowledge compiler's list values.
func TestChunkKeywordFieldClassification(t *testing.T) {
	for field, want := range map[string]bool{
		"source_doc_ids": true, "source_chunk_ids": true, "compilation_template_ids": true,
		"source_id": true, "important_kwd": true,
		"docnm_kwd": false, "title_tks": false,
	} {
		if got := chunkKeywordField(field); got != want {
			t.Fatalf("chunkKeywordField(%q) = %v, want %v", field, got, want)
		}
	}
}

// TestNormalizeChunkEncodesChunkIDLists pins issue #24466 point 1: the
// knowledge compiler stores these fields as slices, which database/sql rejects
// for a text column unless they are ###-joined first.
func TestNormalizeChunkEncodesChunkIDLists(t *testing.T) {
	got, err := normalizeChunk(map[string]interface{}{
		"id":                       "chunk-1",
		"source_doc_ids":           []string{"doc-1", "doc-2"},
		"source_chunk_ids":         []interface{}{"chunk-a", "chunk-b"},
		"compilation_template_ids": []string{"template-7"},
	})
	if err != nil {
		t.Fatal(err)
	}
	for field, want := range map[string]string{
		"source_doc_ids":           "doc-1###doc-2",
		"source_chunk_ids":         "chunk-a###chunk-b",
		"compilation_template_ids": "template-7",
	} {
		if got[field] != want {
			t.Fatalf("%s = %#v, want %q", field, got[field], want)
		}
		if _, err := driver.DefaultParameterConverter.ConvertValue(got[field]); err != nil {
			t.Fatalf("%s must be bindable after normalization: %v", field, err)
		}
	}
}

// TestDecodeChunkIDListColumns checks the knowledge compiler's list columns
// decode back to slices on chunk rows while memory rows keep scalars.
func TestDecodeChunkIDListColumns(t *testing.T) {
	for _, column := range []string{"source_doc_ids", "source_chunk_ids", "compilation_template_ids"} {
		if got := decodeColumnValue("chunk", column, "a###b"); !reflect.DeepEqual(got, []string{"a", "b"}) {
			t.Fatalf("decodeColumnValue(chunk, %q) = %#v", column, got)
		}
		if got := decodeColumnValue("memory", column, "a###b"); got != "a###b" {
			t.Fatalf("memory %q must stay scalar: %#v", column, got)
		}
	}
}

// TestBuildFilterChunkIDListColumns checks that the knowledge compiler's list
// columns filter through the same separator-padded containment as *_kwd.
func TestBuildFilterChunkIDListColumns(t *testing.T) {
	columns := testColumns()
	for _, name := range []string{"source_doc_ids", "source_chunk_ids", "compilation_template_ids"} {
		columns[name] = columnMeta{name: name, dataType: "text"}
	}
	sqlText, args, err := buildFilter(map[string]interface{}{
		"source_chunk_ids":         "src",
		"compilation_template_ids": []interface{}{"t1", "t2"},
	}, "chunk", columns)
	if err != nil {
		t.Fatal(err)
	}
	want := `(('###' || "compilation_template_ids" || '###') LIKE $1 OR ('###' || "compilation_template_ids" || '###') LIKE $2) AND (('###' || "source_chunk_ids" || '###') LIKE $3)`
	if sqlText != want {
		t.Fatalf("filter = %q", sqlText)
	}
	if !reflect.DeepEqual(args, []interface{}{"%###t1###%", "%###t2###%", "%###src###%"}) {
		t.Fatalf("args = %#v", args)
	}
}

// TestInsertChunksDeduplicatesRepeatedIDs verifies issue #24466 point 2: two
// chunks with the same id in one batch would otherwise hit the primary key on
// the multi-row INSERT. The last document wins, matching the openGauss upsert.
func TestInsertChunksDeduplicatesRepeatedIDs(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	engine := newEngineWithDB(config.VastbaseConfig{DBCompatibility: compatPG}, db)

	expectExistingChunkStore(mock, "t1")
	expectCount(mock, columnCountQuery(), "t1", "q_3_vec")
	expectCount(mock, indexCountQuery(), "t1", regularIndexName("t1", "q_3_vec_graph"))
	expectCount(mock, columnCountQuery(), "t1", "q_3_vec")
	expectListColumns(mock, "t1",
		[2]string{"id", "varchar"}, [2]string{"kb_id", "varchar"},
		[2]string{"content_ltks", "text"}, [2]string{"q_3_vec", "text"},
	)

	mock.ExpectBegin()
	mock.ExpectExec(regexp.QuoteMeta(`DELETE FROM "t1" WHERE "id" IN ($1)`)).
		WithArgs("c1").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(regexp.QuoteMeta(
		`INSERT INTO "t1" ("content_ltks", "id", "kb_id", "q_3_vec") VALUES ($1,$2,$3,$4)`)).
		WithArgs("second", "c1", "kb-1", "[0.1,0.2,0.3]").
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	_, err = engine.InsertChunks(context.Background(), []map[string]interface{}{
		{"id": "c1", "content_ltks": "first", "q_3_vec": []interface{}{0.1, 0.2, 0.3}},
		{"id": "c1", "content_ltks": "second", "q_3_vec": []interface{}{0.1, 0.2, 0.3}},
	}, "t1", "kb-1", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

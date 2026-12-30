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

package knowledge_compile

import (
	"context"
	"slices"
	"testing"

	"ragflow/internal/testutil"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func openCompileTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := "file:" + t.Name() + "?mode=memory&cache=shared"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: testutil.NewDBLogger()})
	if err != nil {
		t.Fatalf("open in-memory compilation database: %v", err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatalf("access compilation database pool: %v", err)
	}
	t.Cleanup(func() { _ = pool.Close() })
	return db
}

func TestStructureRecoveryRequiresCompletedDocuments(t *testing.T) {
	db := openCompileTestDB(t)
	if err := db.Exec(`
		CREATE TABLE document (id TEXT PRIMARY KEY, kb_id TEXT, status TEXT, chunk_num INTEGER, restored_version INTEGER);
		CREATE TABLE ingestion_task (id TEXT PRIMARY KEY, dataset_id TEXT, document_id TEXT, status TEXT, create_time INTEGER);
		INSERT INTO document VALUES
			('done', 'kb', '1', 1, NULL), ('disabled', 'kb', '0', 1, NULL),
			('failed', 'kb', '1', 1, NULL), ('running', 'kb', '1', 1, NULL),
			('restored', 'kb', '1', 1, 7), ('unknown', 'kb', '1', 1, NULL),
			('foreign', 'other', '1', 1, NULL), ('refreshing', 'kb', '1', 1, 7);
		INSERT INTO ingestion_task VALUES
			('1', 'kb', 'done', 'COMPLETED', 1), ('2', 'kb', 'disabled', 'COMPLETED', 1),
			('3', 'kb', 'failed', 'COMPLETED', 1), ('4', 'kb', 'failed', 'FAILED', 2),
			('5', 'kb', 'running', 'RUNNING', 1), ('6', 'kb', 'restored', 'FAILED', 1),
			('7', 'other', 'foreign', 'COMPLETED', 1), ('8', 'kb', 'refreshing', 'SCHEDULED', 1);
	`).Error; err != nil {
		t.Fatal(err)
	}

	for _, test := range []struct {
		name      string
		confirmed bool
		want      []string
	}{
		{"discover", false, []string{"done", "restored"}},
		{"keep_confirmed_source_without_task", true, []string{"unknown"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			eng := &fakeEngine{engineType: "infinity"}
			docs := []string{"done", "disabled", "failed", "running", "restored", "unknown", "foreign", "refreshing"}
			if test.confirmed {
				docs = []string{"unknown"}
				eng.searchChunks = append(eng.searchChunks, map[string]any{
					"id": "aggregate", "doc_id": "kb", "scope_kwd": "dataset", "source_doc_ids": []string{"unknown", "removed"},
					"compile_kwd": "graph", "type_kwd": "entity", "name_kwd": "a",
				})
			}
			for _, doc := range docs {
				eng.searchChunks = append(eng.searchChunks, map[string]any{
					"id": doc, "doc_id": doc, "scope_kwd": "doc", "available_int": 1,
					"compile_kwd": "graph", "type_kwd": "entity", "name_kwd": "a", "content_with_weight": doc,
				})
			}
			w := engineWriter{eng: eng, db: db, resolveLanguage: func(context.Context, string) (string, error) { return "English", nil }}
			if err := w.MergeStructure(t.Context(), "tenant", "kb", nil, map[string][]string{"removed": nil}); err != nil {
				t.Fatal(err)
			}
			for _, row := range eng.insertedChunks {
				if row["type_kwd"] == "entity" {
					if got := firstStringSlice(row["source_doc_ids"]); !slices.Equal(got, test.want) {
						t.Fatalf("recovered sources = %v, want %v", got, test.want)
					}
					return
				}
			}
			t.Fatal("missing recovered entity")
		})
	}
}

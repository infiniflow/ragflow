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

package testutil

import (
	"context"
	"database/sql/driver"
	"testing"

	"ragflow/internal/common"
	"ragflow/internal/engine/types"
	"ragflow/internal/entity"

	"github.com/DATA-DOG/go-sqlmock"
)

// ParentFields lists the stored fields required to promote a matched child.
func ParentFields(vector bool) []string {
	fields := []string{"doc_id", "docnm_kwd", "kb_id", "content_with_weight", "doc_type_kwd", "img_id", "position_int", "extra", "available_int", "chunk_order_int"}
	if vector {
		fields = append(fields, "q_3_vec")
	}
	return append(fields, "id")
}

// ParentColumnRows models the column metadata read by the SQL engines.
func ParentColumnRows(fields []string) *sqlmock.Rows {
	rows := sqlmock.NewRows([]string{"column_name", "data_type", "column_default", "is_nullable"})
	for _, field := range fields {
		dataType := "text"
		if field == "available_int" || field == "chunk_order_int" {
			dataType = "integer"
		}
		rows.AddRow(field, dataType, nil, "YES")
	}
	return rows
}

// ParentRows supplies the stored passage, image reference, and optional embedding.
func ParentRows(vector bool) *sqlmock.Rows {
	values := []driver.Value{"doc", "title", "kb", "parent text", "text", "", "{}", `{"image_refs":[{"image_id":"kb-fig"}]}`, 0, 7}
	if vector {
		values = append(values, "[1,0,0]")
	}
	return sqlmock.NewRows(ParentFields(vector)).AddRow(append(values, "parent")...)
}

type parentSearcher interface {
	Search(context.Context, *types.SearchRequest) (*types.SearchResult, error)
}

// CheckParentSearch exercises Search and checks the shared promotion contract.
func CheckParentSearch(t *testing.T, engine parentSearcher) map[string]any {
	t.Helper()
	res, err := engine.Search(t.Context(), &types.SearchRequest{
		IndexNames: []string{"t1"}, KbIDs: []string{"kb"}, IncludeUnavailable: true, Limit: 1,
		Filter: map[string]any{"id": "parent", "doc_id": "doc"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Chunks) != 1 {
		t.Fatalf("chunks = %v", res.Chunks)
	}
	row := res.Chunks[0]
	refs := entity.StoredChunkImageRefs(row)
	available, hasAvailable := common.GetInt(row["available_int"])
	order, hasOrder := common.GetInt(row["chunk_order_int"])
	if row["content_with_weight"] != "parent text" || len(refs) != 1 || refs[0].ImageID != "kb-fig" ||
		!hasAvailable || available != 0 || !hasOrder || order != 7 {
		t.Fatalf("parent = %v", row)
	}
	return row
}

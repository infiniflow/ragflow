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

package elasticsearch

import (
	"reflect"
	"testing"

	"ragflow/internal/engine/internal/esoscommon"
	"ragflow/internal/engine/types"
)

// TestParseOrderByExprSkipsLogicalID guards that the logical "id" column is NOT
// translated into an Elasticsearch _id sort. Ordering on _id requires
// indices.id_field_data, which is disabled by default on the bundled
// Elasticsearch 8.x deployment; emitting a _id sort would make every id-ordered
// query (knowledge_compile merge reads, dataset structure graph) fail at runtime.
// The caller that needs deep pagination must supply a real stored, sortable field
// instead of relying on the logical id.
func TestParseOrderByExprSkipsLogicalID(t *testing.T) {
	cases := []struct {
		name string
		expr *types.OrderByExpr
		want []map[string]interface{}
	}{
		{
			name: "asc id is skipped (no _id sort)",
			expr: (&types.OrderByExpr{}).Asc("id"),
			want: nil,
		},
		{
			name: "desc id is skipped (no _id sort)",
			expr: (&types.OrderByExpr{}).Desc("id"),
			want: nil,
		},
		{
			name: "stored chunk id is sortable",
			expr: (&types.OrderByExpr{}).AscStored("id"),
			want: []map[string]interface{}{
				{"id": map[string]interface{}{"order": "asc", "unmapped_type": "keyword"}},
			},
		},
		{
			name: "id mixed with other fields keeps the others, drops id",
			expr: (&types.OrderByExpr{}).Asc("weight_flt").Asc("id"),
			want: []map[string]interface{}{
				{"weight_flt": map[string]interface{}{"order": "asc", "unmapped_type": "float"}},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := esoscommon.ParseOrderByExpr(tc.expr)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("esoscommon.ParseOrderByExpr(%v) = %#v, want %#v", tc.expr, got, tc.want)
			}
		})
	}
}

// TestParseOrderByExprIDNotDroppedToIDMetadata is the explicit regression guard:
// parseOrderByExpr must never emit a {"_id": ...} sort for the logical id column.
func TestParseOrderByExprIDNotDroppedToIDMetadata(t *testing.T) {
	got := esoscommon.ParseOrderByExpr((&types.OrderByExpr{}).Asc("id"))
	for _, sort := range got {
		if _, ok := sort["_id"]; ok {
			t.Fatalf("esoscommon.ParseOrderByExpr(id) emitted a _id sort %#v; this breaks on default ES 8.x", sort)
		}
	}
}

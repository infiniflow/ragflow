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

package pgcommon

import (
	"reflect"
	"slices"
	"testing"

	"ragflow/internal/engine/types"
)

func TestGraphTextPerTable(t *testing.T) {
	fields := []string{"name_kwd^10", "entity_kwd^10", "content_ltks^2"}
	text := &types.MatchTextExpr{Fields: slices.Clone(fields), MatchingText: "orion", TopN: 10}
	columns := map[string]bool{"entity_kwd": true, "content_ltks": true}
	check := func(indexed, want []string) {
		t.Helper()
		got := GraphText(text, columns, indexed)
		if got == nil || !slices.Equal(got.Fields, want) || got.MatchingText != "orion" || got.TopN != 10 {
			t.Fatalf("graph text = %+v, want fields %v", got, want)
		}
	}
	check(nil, fields[1:])
	columns["name_kwd"] = true
	check(nil, fields)
	check([]string{"content_ltks"}, fields[2:])
	if !slices.Equal(text.Fields, fields) {
		t.Fatalf("modified shared request: %v", text.Fields)
	}
}

func TestSearchFilterGraphRoles(t *testing.T) {
	columns := map[string]bool{"type_kwd": true, "knowledge_graph_kwd": true}
	roles := []any{"entity", "relation"}
	condition := map[string]any{"kb_id": "kb", "knowledge_graph_kwd": roles}
	build := func(scope map[string]any, kind string, _ map[string]bool) (string, []any, error) {
		if kind != "chunk" || !reflect.DeepEqual(scope, map[string]any{"kb_id": "kb"}) {
			t.Fatalf("unexpected scope: %v, %v", kind, scope)
		}
		return `"kb_id" = $1`, []any{"kb"}, nil
	}
	sql, args, err := SearchFilter(condition, "chunk", columns, build)
	const want = `"kb_id" = $1 AND ("type_kwd" IN ($2, $3) OR "knowledge_graph_kwd" IN ($2, $3))`
	if err != nil || sql != want || !reflect.DeepEqual(args, []any{"kb", "entity", "relation"}) {
		t.Fatalf("SQL = %s, args = %v, err = %v", sql, args, err)
	}
	if !reflect.DeepEqual(condition["knowledge_graph_kwd"], roles) {
		t.Fatalf("modified shared filter: %v", condition)
	}
}

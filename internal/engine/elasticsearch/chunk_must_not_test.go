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
	"testing"

	"ragflow/internal/engine/internal/esoscommon"
)

// TestMustNotListKeepsExclusionsIndependent pins the list form of must_not: each
// element becomes its own must_not clause. Folding them into one map would read
// NOT(scaffolding AND forgotten), which lets a forgotten message that is not
// scaffolding through — the memory recall default.
func TestMustNotListKeepsExclusionsIndependent(t *testing.T) {
	condition := map[string]interface{}{
		"must_not": []interface{}{
			map[string]interface{}{"exists": "forget_at"},
			map[string]interface{}{"message_type": []string{"entity", "link"}},
		},
	}
	query := buildBoolQueryFromCondition(condition, nil, false, false)
	boolQuery, ok := query["bool"].(map[string]interface{})
	if !ok {
		t.Fatalf("query = %#v, want a bool query", query)
	}
	clauses, ok := boolQuery["must_not"].([]interface{})
	if !ok || len(clauses) != 2 {
		t.Fatalf("must_not = %#v, want two independent clauses", boolQuery["must_not"])
	}
	first, ok := clauses[0].(map[string]interface{})
	if !ok {
		t.Fatalf("first exclusion = %#v", clauses[0])
	}
	exists, ok := first["exists"].(map[string]interface{})
	if !ok || exists["field"] != "forget_at" {
		t.Fatalf("first exclusion = %#v, want exists forget_at", first)
	}
	second, ok := clauses[1].(map[string]interface{})
	if !ok {
		t.Fatalf("second exclusion = %#v", clauses[1])
	}
	inner, ok := second["bool"].(map[string]interface{})
	if !ok {
		t.Fatalf("second exclusion = %#v, want its own bool query", second)
	}
	filters, ok := inner["filter"].([]interface{})
	if !ok || len(filters) != 1 {
		t.Fatalf("second exclusion filter = %#v", inner["filter"])
	}
	terms, ok := filters[0].(map[string]interface{})["terms"].(map[string]interface{})
	if !ok || terms["message_type"] == nil {
		t.Fatalf("second exclusion = %#v, want a terms clause on message_type", filters[0])
	}
}

// TestMustNotMapStaysOneExclusion keeps the map form's historical reading: the
// whole condition is negated, so the compiler's page_type_kwd alternative
// ("not a wiki entity page") keeps its meaning.
func TestMustNotMapStaysOneExclusion(t *testing.T) {
	condition := map[string]interface{}{
		"must_not": map[string]interface{}{
			"compile_kwd": "wiki",
			"exists":      "entity_type_kwd",
		},
	}
	query := buildBoolQueryFromCondition(condition, nil, false, false)
	boolQuery, ok := query["bool"].(map[string]interface{})
	if !ok {
		t.Fatalf("query = %#v, want a bool query", query)
	}
	clauses, ok := boolQuery["must_not"].([]interface{})
	if !ok || len(clauses) != 1 {
		t.Fatalf("must_not = %#v, want the condition negated as a whole", boolQuery["must_not"])
	}
	exclusion, ok := clauses[0].(map[string]interface{})
	if !ok {
		t.Fatalf("exclusion = %#v", clauses[0])
	}
	if _, ok := exclusion["bool"]; !ok {
		t.Fatalf("exclusion = %#v, want a nested bool query", exclusion)
	}
}

// TestMemoryMessageMustNotListMapsStoredFields checks that a memory index maps
// the logical names inside the list form (and the exists operand) onto the
// stored ones before rendering.
func TestMemoryMessageMustNotListMapsStoredFields(t *testing.T) {
	mapped := esoscommon.MapMemoryMessageESExclusions([]interface{}{
		map[string]interface{}{"exists": "status"},
		map[string]interface{}{"message_type": []string{"entity", "link"}},
	})
	items, ok := mapped.([]interface{})
	if !ok || len(items) != 2 {
		t.Fatalf("mapped = %#v, want two elements", mapped)
	}
	exists, ok := items[0].(map[string]interface{})
	if !ok || exists["exists"] != "status_int" {
		t.Fatalf("mapped exists operand = %#v, want status_int", items[0])
	}
	graph, ok := items[1].(map[string]interface{})
	if !ok || graph["message_type_kwd"] == nil {
		t.Fatalf("mapped message type = %#v, want message_type_kwd", items[1])
	}

	query := buildBoolQueryFromCondition(map[string]interface{}{"must_not": mapped}, nil, false, true)
	boolQuery, _ := query["bool"].(map[string]interface{})
	clauses, ok := boolQuery["must_not"].([]interface{})
	if !ok || len(clauses) != 2 {
		t.Fatalf("must_not = %#v, want two clauses", boolQuery["must_not"])
	}
}

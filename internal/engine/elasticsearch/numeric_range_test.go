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

func TestBuildBoolQueryPushesNumericRange(t *testing.T) {
	query := buildBoolQueryFromConditionRaw(map[string]interface{}{
		"valid_at_flt":   map[string]interface{}{"gte": float64(100), "lt": float64(200)},
		"invalid_at_flt": map[string]interface{}{"gt": float64(150)},
	}, nil, false, true)

	clauses, _ := query["bool"].(map[string]interface{})["filter"].([]interface{})
	if len(clauses) != 2 {
		t.Fatalf("filter clauses = %#v", query)
	}
	for _, clause := range clauses {
		body, ok := clause.(map[string]interface{})["range"].(map[string]interface{})
		if !ok {
			t.Fatalf("clause is not a range: %#v", clause)
		}
		for _, bounds := range body {
			if _, ok := bounds.(map[string]interface{}); !ok {
				t.Fatalf("range body = %#v", bounds)
			}
		}
	}
}

func TestBuildBoolQueryRejectsUnknownRangeOperator(t *testing.T) {
	query := buildBoolQueryFromConditionRaw(map[string]interface{}{
		"valid_at_flt": map[string]interface{}{"approximately": float64(100)},
	}, nil, false, true)
	inner, ok := query["bool"].(map[string]interface{})
	if !ok {
		return
	}
	if clauses, present := inner["filter"]; present && clauses != nil {
		t.Fatalf("unknown operator produced a clause: %#v", clauses)
	}
}

func TestMemoryIndexMustNotMapsItsFieldNames(t *testing.T) {
	query := buildBoolQueryFromConditionRaw(map[string]interface{}{
		"must_not": map[string]interface{}{
			"message_type": []string{"entity", "link"},
		},
	}, nil, false, true)

	mustNot, _ := query["bool"].(map[string]interface{})["must_not"].([]interface{})
	if len(mustNot) != 1 {
		t.Fatalf("must_not = %#v", query)
	}
	terms, ok := mustNot[0].(map[string]interface{})["bool"].(map[string]interface{})["filter"].([]interface{})
	if !ok || len(terms) != 1 {
		t.Fatalf("exclusion clause = %#v", mustNot[0])
	}
	body, _ := terms[0].(map[string]interface{})["terms"].(map[string]interface{})
	if _, mapped := body["message_type_kwd"]; !mapped {
		t.Fatalf("exclusion did not map the storage field: %#v", body)
	}
}

// TestMemoryIndexKeepsRowsWithoutCompanions pins the absent-column arm of the
// as-of / window pushdown: a document written before the numeric companions
// existed has no value to compare, and Elasticsearch cannot match a range on an
// absent field, so only an existence check keeps the row for the Go post-filter.
func TestMemoryIndexKeepsRowsWithoutCompanions(t *testing.T) {
	query := buildBoolQueryFromConditionRaw(map[string]interface{}{
		"or": []interface{}{
			map[string]interface{}{"valid_at_flt": map[string]interface{}{"lte": float64(100), "gt": 0}},
			map[string]interface{}{"must_not": map[string]interface{}{"exists": "valid_at_flt"}},
		},
	}, nil, false, true)

	outer, _ := query["bool"].(map[string]interface{})["filter"].([]interface{})
	if len(outer) != 1 {
		t.Fatalf("filter clauses = %#v", query)
	}
	should, _ := outer[0].(map[string]interface{})["bool"].(map[string]interface{})["should"].([]interface{})
	if len(should) != 2 {
		t.Fatalf("or arms = %#v", outer[0])
	}
	filters, _ := should[0].(map[string]interface{})["bool"].(map[string]interface{})["filter"].([]interface{})
	if len(filters) != 1 {
		t.Fatalf("range arm = %#v", should[0])
	}
	if _, ok := filters[0].(map[string]interface{})["range"]; !ok {
		t.Fatalf("range arm = %#v", should[0])
	}
	mustNot, ok := should[1].(map[string]interface{})["bool"].(map[string]interface{})["must_not"].([]interface{})
	if !ok || len(mustNot) != 1 {
		t.Fatalf("absent-column arm = %#v", should[1])
	}
	exists, _ := mustNot[0].(map[string]interface{})["exists"].(map[string]interface{})
	if exists["field"] != "valid_at_flt" {
		t.Fatalf("absent-column arm checks %#v", exists)
	}
}

func TestMemoryMappingDeclaresNumericCompanions(t *testing.T) {
	properties := esoscommon.MemoryMessageExtraProperties()
	for _, field := range []string{"valid_at_flt", "invalid_at_flt"} {
		property, ok := properties[field].(map[string]interface{})
		if !ok || property["type"] != "double" {
			t.Fatalf("%s = %#v", field, properties[field])
		}
	}
}

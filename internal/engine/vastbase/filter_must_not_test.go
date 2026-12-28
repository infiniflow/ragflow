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
	"slices"
	"testing"
)

// TestBuildFilterMustNotListNegatesEachExclusion pins the list form of must_not:
// each element becomes its own negated predicate. Memory recall sends the
// forgotten-message exclusion and the graph-scaffolding exclusion side by side,
// and folding them into one map would let a forgotten message through.
func TestBuildFilterMustNotListNegatesEachExclusion(t *testing.T) {
	memory := make(map[string]columnMeta)
	for _, column := range memoryColumns {
		memory[column.name] = columnMeta{name: column.name, dataType: column.typeSQL}
	}
	sqlText, args, err := buildFilter(map[string]interface{}{
		"must_not": []interface{}{
			map[string]interface{}{"exists": "forget_at"},
			map[string]interface{}{"message_type": []string{"entity", "link"}},
		},
	}, "memory", memory)
	if err != nil {
		t.Fatal(err)
	}
	const want = `("forget_at" IS NULL OR "forget_at" = '') AND NOT ("message_type_kwd" IN ($1, $2))`
	if sqlText != want {
		t.Fatalf("must_not list filter = %q, want %q", sqlText, want)
	}
	if !slices.Equal(args, []interface{}{"entity", "link"}) {
		t.Fatalf("args = %#v, want the message types", args)
	}
}

// TestBuildFilterMustNotMapStaysOneExclusion keeps the map form negated as a
// whole, the reading the compiler's page_type_kwd alternative depends on.
func TestBuildFilterMustNotMapStaysOneExclusion(t *testing.T) {
	memory := make(map[string]columnMeta)
	for _, column := range memoryColumns {
		memory[column.name] = columnMeta{name: column.name, dataType: column.typeSQL}
	}
	sqlText, _, err := buildFilter(map[string]interface{}{
		"must_not": map[string]interface{}{
			"message_type": "entity",
			"exists":       "forget_at",
		},
	}, "memory", memory)
	if err != nil {
		t.Fatal(err)
	}
	const want = `NOT (("forget_at" IS NOT NULL AND "forget_at" <> '') AND "message_type_kwd" = $1)`
	if sqlText != want {
		t.Fatalf("must_not map filter = %q, want %q", sqlText, want)
	}
}

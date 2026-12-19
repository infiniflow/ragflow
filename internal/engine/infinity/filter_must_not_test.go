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

package infinity

import (
	"strings"
	"testing"
)

// TestMustNotListNegatesEachExclusion pins the list form of must_not: every
// element becomes its own NOT(...) clause. Building one NOT(...) around the
// conjunction would read NOT(scaffolding AND forgotten) and let a forgotten
// message that is not scaffolding through — the memory recall default.
func TestMustNotListNegatesEachExclusion(t *testing.T) {
	condition := map[string]interface{}{
		"must_not": []interface{}{
			map[string]interface{}{"exists": "forget_at"},
			map[string]interface{}{"message_type": []string{"entity", "link"}},
		},
	}
	for name, got := range map[string]string{
		"search":   equivalentConditionToStrRaw(condition, nil),
		"mutation": buildFilterFromConditionRaw(condition, nil),
	} {
		t.Run(name, func(t *testing.T) {
			if strings.Count(got, "NOT (") != 2 {
				t.Fatalf("%s = %q, want one NOT clause per exclusion", name, got)
			}
			if !strings.Contains(got, "NOT (forget_at") {
				t.Fatalf("%s = %q, want a NOT clause for forget_at", name, got)
			}
			if !strings.Contains(got, "NOT (message_type") {
				t.Fatalf("%s = %q, want a separate NOT clause for message_type", name, got)
			}
		})
	}
}

// TestMustNotMapStaysOneExclusion keeps the map form's historical reading: the
// whole condition is negated as one clause.
func TestMustNotMapStaysOneExclusion(t *testing.T) {
	condition := map[string]interface{}{
		"must_not": map[string]interface{}{
			"compile_kwd": "wiki",
			"exists":      "entity_type_kwd",
		},
	}
	got := buildFilterFromConditionRaw(condition, nil)
	if strings.Count(got, "NOT (") != 1 {
		t.Fatalf("filter = %q, want the condition negated as one clause", got)
	}
}

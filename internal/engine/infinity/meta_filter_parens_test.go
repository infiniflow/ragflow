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

	infinity "github.com/infiniflow/infinity-go-sdk"
)

var parenTestOps = []string{"=", "≠", ">", "contains", "not contains", "start with", "end with", "in", "not in"}

func parenTestFilter(op, value string) map[string]interface{} {
	var input interface{} = value
	if op == "in" || op == "not in" {
		input = []interface{}{value}
	}
	return map[string]interface{}{"key": "author", "op": op, "value": input}
}

// TestTenantMetadataFilterDeclinesUnbalancedParentheses covers values whose
// parentheses do not pair up. The SDK filter parser counts parentheses inside
// string literals when it groups the dataset-scoped filter, so such a value
// used to parse as `kb_id IN ()` with the metadata predicate dropped, an
// empty result that retrieval treats as definitive. Declining the push-down
// leaves the condition to the in-memory filter.
func TestTenantMetadataFilterDeclinesUnbalancedParentheses(t *testing.T) {
	for _, value := range []string{"draft (v2", "v2)", "((", "a) or (b", ")("} {
		for _, op := range parenTestOps {
			t.Run(op+"/"+value, func(t *testing.T) {
				where, err := BuildInfinityFilter([]map[string]interface{}{parenTestFilter(op, value)}, "and")
				if err == nil {
					expr, parseErr := infinity.ParseFilter(buildTenantMetadataFilter([]string{"kb1"}, where))
					got := "<parse error>"
					if parseErr == nil {
						got = infinity.ParsedExprToString(expr)
					}
					t.Fatalf("expected push-down to be declined, got filter %q (SDK parsed %s)", where, got)
				}
			})
		}
	}

	// One unpushable condition declines the whole plan, as for other
	// unpushable values.
	_, err := BuildInfinityFilter([]map[string]interface{}{
		{"key": "status", "op": "=", "value": "done"},
		parenTestFilter("=", "draft (v2"),
	}, "and")
	if err == nil {
		t.Fatal("expected a mixed plan with an unbalanced value to be declined")
	}
}

// TestTenantMetadataFilterKeepsBalancedParentheses checks that values whose
// parentheses pair up are still pushed down, and that the complete filter
// passed to Table.Filter keeps both the dataset clause and the value.
func TestTenantMetadataFilterKeepsBalancedParentheses(t *testing.T) {
	for _, value := range []string{"ok (fine)", "(a)(b)", "x ((y))", "no parens"} {
		for _, op := range parenTestOps {
			t.Run(op+"/"+value, func(t *testing.T) {
				where, err := BuildInfinityFilter([]map[string]interface{}{parenTestFilter(op, value)}, "and")
				if err != nil {
					t.Fatalf("unexpected decline: %v", err)
				}
				full := buildTenantMetadataFilter([]string{"kb1", "kb2"}, where)
				expr, err := infinity.ParseFilter(full)
				if err != nil {
					t.Fatalf("SDK cannot parse %q: %v", full, err)
				}
				got := infinity.ParsedExprToString(expr)
				if !strings.HasPrefix(got, "and(kb_id IN ('kb1', 'kb2'), ") {
					t.Fatalf("dataset clause lost: %s (filter %q)", got, full)
				}
				if !strings.Contains(got, value) {
					t.Fatalf("value %q missing from parsed filter %s", value, got)
				}
			})
		}
	}
}

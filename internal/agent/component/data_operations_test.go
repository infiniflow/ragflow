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

package component

import (
	"encoding/json"
	"reflect"
	"testing"

	"ragflow/internal/agent/canvas"
)

func TestDataOperations_GetInputForm(t *testing.T) {
	c, err := NewDataOperationsComponent(map[string]any{
		"query": []string{
			"{{sys.query}}",
			"{{CodeExec:Run@result}}",
			"{{sys.query}}",
		},
	})
	if err != nil {
		t.Fatalf("NewDataOperationsComponent: %v", err)
	}

	got := c.(*DataOperationsComponent).GetInputForm()
	want := map[string]any{
		"sys.query": map[string]any{
			"name": "sys.query",
			"type": "line",
		},
		"CodeExec:Run@result": map[string]any{
			"name": "CodeExec:Run@result",
			"type": "line",
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("GetInputForm = %#v, want %#v", got, want)
	}
}

// TestDataOperations_SelectKeys: keep only specified keys.
func TestDataOperations_SelectKeys(t *testing.T) {
	c, err := NewDataOperationsComponent(map[string]any{
		"query":       []string{"cpn_0@items"},
		"operations":  "select_keys",
		"select_keys": []string{"a", "c"},
	})
	if err != nil {
		t.Fatalf("NewDataOperationsComponent: %v", err)
	}
	state := canvas.NewCanvasState("run-1", "task-1")
	state.Outputs["cpn_0"] = map[string]any{"items": []any{
		map[string]any{"a": 1, "b": 2, "c": 3},
	}}
	ctx := canvas.WithState(t.Context(), state)

	out, err := c.Invoke(ctx, nil, nil)
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	got, _ := out["result"].([]any)
	if len(got) != 1 {
		t.Fatalf("expected 1 element, got %d", len(got))
	}
	item, _ := got[0].(map[string]any)
	if _, ok := item["b"]; ok {
		t.Errorf("b should have been removed; got %v", item)
	}
	if got, want := item["a"], 1; got != want {
		t.Errorf("a: got %v, want %v", got, want)
	}
	if got, want := item["c"], 3; got != want {
		t.Errorf("c: got %v, want %v", got, want)
	}
}

// TestDataOperations_Combine merges duplicate keys for every scalar/list shape.
func TestDataOperations_Combine(t *testing.T) {
	c, _ := NewDataOperationsComponent(map[string]any{
		"query":      []string{"cpn_0@d1", "cpn_1@d2"},
		"operations": "combine",
	})
	state := canvas.NewCanvasState("run-2", "task-2")
	state.Outputs["cpn_0"] = map[string]any{"d1": map[string]any{
		"scalar_list":   1,
		"scalar_scalar": "a",
		"list_list":     []any{2},
		"list_scalar":   []any{4},
	}}
	state.Outputs["cpn_1"] = map[string]any{"d2": map[string]any{
		"scalar_list":   []any{2, 3},
		"scalar_scalar": "b",
		"list_list":     []any{3, 4},
		"list_scalar":   5,
	}}
	ctx := canvas.WithState(t.Context(), state)

	out, err := c.Invoke(ctx, nil, nil)
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	merged, _ := out["result"].(map[string]any)
	if merged == nil {
		t.Fatalf("expected map result, got %T", out["result"])
	}
	for key, want := range map[string][]any{
		"scalar_list":   {1, 2, 3},
		"scalar_scalar": {"a", "b"},
		"list_list":     {2, 3, 4},
		"list_scalar":   {4, 5},
	} {
		if got := merged[key]; !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %v, want %v", key, got, want)
		}
	}
}

// TestDataOperations_CombineSharedList: two combine nodes that start from the
// same list must not write into each other's result.
func TestDataOperations_CombineSharedList(t *testing.T) {
	var base any
	if err := json.Unmarshal([]byte(`{"tags": ["x", "y", "z"]}`), &base); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		one  any
		two  any
	}{
		{name: "scalar", one: "for one", two: "for two"},
		{name: "list", one: []any{"for one"}, two: []any{"for two"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := canvas.NewCanvasState("run-combine", "task-combine")
			state.Outputs["cpn_0"] = map[string]any{
				"base": base,
				"one":  map[string]any{"tags": tc.one},
				"two":  map[string]any{"tags": tc.two},
			}
			combine := func(ref string) any {
				c, err := NewDataOperationsComponent(map[string]any{
					"query":      []string{"cpn_0@base", ref},
					"operations": "combine",
				})
				if err != nil {
					t.Fatalf("NewDataOperationsComponent: %v", err)
				}
				out, err := c.Invoke(canvas.WithState(t.Context(), state), nil, nil)
				if err != nil {
					t.Fatalf("Invoke: %v", err)
				}
				return out["result"].(map[string]any)["tags"]
			}
			one, two := combine("cpn_0@one"), combine("cpn_0@two")
			if want := []any{"x", "y", "z", "for one"}; !reflect.DeepEqual(one, want) {
				t.Errorf("first result = %v, want %v", one, want)
			}
			if want := []any{"x", "y", "z", "for two"}; !reflect.DeepEqual(two, want) {
				t.Errorf("second result = %v, want %v", two, want)
			}
		})
	}
}

// TestDataOperations_CombineManyItems: the input list is copied once, not on
// every conflict, and its spare capacity is never written to.
func TestDataOperations_CombineManyItems(t *testing.T) {
	source := append(make([]any, 0, 8), "x")
	// An empty list first: appending it does not move the list to new memory.
	items := []map[string]any{{"tags": source}, {"tags": []any{}}}
	want := []any{"x"}
	for range 1000 {
		items = append(items, map[string]any{"tags": "y"})
		want = append(want, "y")
	}
	c := &DataOperationsComponent{}
	if got := c.opCombine(items)["tags"]; !reflect.DeepEqual(got, want) {
		t.Errorf("tags = %v, want x and 1000 times y", got)
	}
	if spare := source[:cap(source)][1:]; !reflect.DeepEqual(spare, make([]any, 7)) {
		t.Errorf("spare capacity of the source = %v, want it untouched", spare)
	}
	// Storing a result allocates once per conflict. A copy would double that.
	if allocs := testing.AllocsPerRun(5, func() { c.opCombine(items) }); allocs > 1500 {
		t.Errorf("allocations = %.0f, want about 1000", allocs)
	}
}

// TestDataOperations_RemoveKeys: copy and remove specified keys.
func TestDataOperations_RemoveKeys(t *testing.T) {
	c, _ := NewDataOperationsComponent(map[string]any{
		"query":       []string{"cpn_0@items"},
		"operations":  "remove_keys",
		"remove_keys": []string{"secret", "internal"},
	})
	state := canvas.NewCanvasState("run-3", "task-3")
	state.Outputs["cpn_0"] = map[string]any{"items": []any{
		map[string]any{
			"name":   "alpha",
			"secret": "shh",
			"value":  42,
		},
	}}
	ctx := canvas.WithState(t.Context(), state)

	out, err := c.Invoke(ctx, nil, nil)
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	got, _ := out["result"].([]any)
	if len(got) != 1 {
		t.Fatalf("expected 1 element, got %d", len(got))
	}
	item, _ := got[0].(map[string]any)
	if _, ok := item["secret"]; ok {
		t.Errorf("secret should have been removed; got %v", item)
	}
	if _, ok := item["internal"]; ok {
		t.Errorf("internal should have been removed; got %v", item)
	}
	if got, want := item["name"], "alpha"; got != want {
		t.Errorf("name: got %v, want %v", got, want)
	}
	if got, want := item["value"], 42; got != want {
		t.Errorf("value: got %v, want %v", got, want)
	}
}

// TestDataOperations_LiteralEval: a string leaf that's a JSON literal
// gets parsed.
func TestDataOperations_LiteralEval(t *testing.T) {
	c, _ := NewDataOperationsComponent(map[string]any{
		"query":      []string{"cpn_0@items"},
		"operations": "literal_eval",
	})
	state := canvas.NewCanvasState("run-4", "task-4")
	state.Outputs["cpn_0"] = map[string]any{"items": []any{
		map[string]any{
			"plain":  "hello",
			"json":   `{"k": 1, "nested": [2, 3]}`,
			"number": "42",
			"bool":   "true",
		},
	}}
	ctx := canvas.WithState(t.Context(), state)

	out, err := c.Invoke(ctx, nil, nil)
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	got, _ := out["result"].([]any)
	if len(got) != 1 {
		t.Fatalf("expected 1 element, got %d", len(got))
	}
	item, _ := got[0].(map[string]any)
	if got, want := item["plain"], "hello"; got != want {
		t.Errorf("plain: got %v, want %v", got, want)
	}
	// json should be decoded into a map
	if jm, ok := item["json"].(map[string]any); !ok {
		t.Errorf("json: not a map, got %T (%v)", item["json"], item["json"])
	} else if got, want := jm["k"], 1.0; got != want {
		t.Errorf("json.k: got %v, want %v", got, want)
	}
	if got, want := item["number"], 42.0; got != want {
		t.Errorf("number: got %v, want %v", got, want)
	}
	if got, want := item["bool"], true; got != want {
		t.Errorf("bool: got %v, want %v", got, want)
	}
}

// TestDataOperations_FilterValues: keep dicts that match the rule.
func TestDataOperations_FilterValues(t *testing.T) {
	c, _ := NewDataOperationsComponent(map[string]any{
		"query":         []string{"cpn_0@items"},
		"operations":    "filter_values",
		"filter_values": []map[string]any{{"key": "k", "operator": "contains", "value": "1"}},
	})
	state := canvas.NewCanvasState("run-5", "task-5")
	state.Outputs["cpn_0"] = map[string]any{"items": []any{
		map[string]any{"k": "1-abc"},
		map[string]any{"k": "2-abc"},
		map[string]any{"k": "3-1abc"},
	}}
	ctx := canvas.WithState(t.Context(), state)

	out, err := c.Invoke(ctx, nil, nil)
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	got, _ := out["result"].([]any)
	if len(got) != 2 {
		t.Fatalf("expected 2 kept dicts, got %d: %v", len(got), got)
	}
}

// TestDataOperations_FilterValuesTemplateRefKeepsFormatting: a filter value
// written as a {{ref}} is compared with the item value formatted the same way,
// so a whole-number float64 reference still matches the same item number after
// ResolveTemplate started writing non-string values as JSON.
func TestDataOperations_FilterValuesTemplateRefKeepsFormatting(t *testing.T) {
	c, _ := NewDataOperationsComponent(map[string]any{
		"query":         []string{"cpn_0@items"},
		"operations":    "filter_values",
		"filter_values": []map[string]any{{"key": "id", "operator": "=", "value": "{{begin_0@id}}"}},
	})
	state := canvas.NewCanvasState("run-5b", "task-5b")
	state.SetVar("begin_0", "id", float64(1234567))
	state.Outputs["cpn_0"] = map[string]any{"items": []any{
		map[string]any{"id": float64(1234567)},
		map[string]any{"id": float64(7654321)},
	}}
	ctx := canvas.WithState(t.Context(), state)

	out, err := c.Invoke(ctx, nil, nil)
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	got, _ := out["result"].([]any)
	if len(got) != 1 {
		t.Fatalf("expected 1 kept dict, got %d: %v", len(got), got)
	}
}

// TestDataOperations_FilterValuesOperands: the operand matrix of a filter rule,
// for a literal value and for a {{ref}}. 1152921504606846976 (2^60) and
// 1152921504606847000 are different IDs with the same float64.
func TestDataOperations_FilterValuesOperands(t *testing.T) {
	number, bigNumber, list := float64(1234567), float64(1<<60), []any{"a", "b"}
	for _, tc := range []struct {
		name  string
		field any
		value any
		want  bool
	}{
		{"number, digits", number, "1234567", true},
		{"number, old text", number, "1.234567e+06", true},
		{"number, other digits", number, "1234568", false},
		{"number, number", number, number, true},
		{"number, ref to number", number, "{{begin_0@id}}", true},
		{"string, number", "1234567", number, true},
		{"string, ref to number", "1234567", "{{begin_0@id}}", true},
		{"string, text with ref to number", "ORD-1234567", "ORD-{{begin_0@id}}", true},
		{"string, old text of number", "1.234567e+06", "1234567", false},
		{"largest exact number, digits", float64(1<<53 - 1), "9007199254740991", true},
		{"first inexact number, digits", float64(1 << 53), "9007199254740992", false},
		{"big number, digits of another ID", bigNumber, "1152921504606847000", false},
		{"big number, old text", bigNumber, "1.152921504606847e+18", true},
		{"big number, ref to it", bigNumber, "{{begin_0@big}}", true},
		{"string of another ID, ref to big number", "1152921504606847000", "{{begin_0@big}}", false},
		{"json.Number of another ID, ref to big number", json.Number("1152921504606847000"), "{{begin_0@big}}", false},
		{"json.Number, digits", json.Number("1152921504606847000"), "1152921504606847000", true},
		{"json.Number, digits of another ID", json.Number("1152921504606847000"), "1152921504606846976", false},
		{"bool, text", true, "True", true},
		{"bool, ref to bool", true, "{{begin_0@flag}}", true},
		{"list, ref to list", list, "{{begin_0@tags}}", true},
		{"list, ref to number", list, "{{begin_0@id}}", false},
	} {
		operators := map[string]bool{"=": tc.want, "equals": tc.want, "≠": !tc.want, "!=": !tc.want}
		if tc.want {
			operators["contains"], operators["start with"], operators["end with"] = true, true, true
		}
		for operator, want := range operators {
			t.Run(tc.name+" "+operator, func(t *testing.T) {
				c, err := NewDataOperationsComponent(map[string]any{
					"query":         []string{"cpn_0@items"},
					"operations":    "filter_values",
					"filter_values": []map[string]any{{"key": "k", "operator": operator, "value": tc.value}},
				})
				if err != nil {
					t.Fatalf("NewDataOperationsComponent: %v", err)
				}
				state := canvas.NewCanvasState("run", "task")
				state.SetVar("begin_0", "id", number)
				state.SetVar("begin_0", "big", bigNumber)
				state.SetVar("begin_0", "tags", list)
				state.SetVar("begin_0", "flag", true)
				state.SetVar("cpn_0", "items", []any{map[string]any{"k": tc.field}})
				out, err := c.Invoke(canvas.WithState(t.Context(), state), nil, nil)
				if err != nil {
					t.Fatalf("Invoke: %v", err)
				}
				rows, _ := out["result"].([]any)
				if got := len(rows) == 1; got != want {
					t.Errorf("row kept = %v, want %v", got, want)
				}
			})
		}
	}
}

// TestDataOperations_AppendOrUpdate: applies updates and resolves
// {{ref}} placeholders against state.
func TestDataOperations_AppendOrUpdate(t *testing.T) {
	c, _ := NewDataOperationsComponent(map[string]any{
		"query":      []string{"cpn_0@items"},
		"operations": "append_or_update",
		"updates":    []map[string]any{{"key": "owner", "value": "sys.user_id"}},
	})
	state := canvas.NewCanvasState("run-6", "task-6")
	state.Sys["user_id"] = "tenant-7"
	state.Outputs["cpn_0"] = map[string]any{"items": []any{
		map[string]any{"name": "x"},
	}}
	ctx := canvas.WithState(t.Context(), state)

	out, err := c.Invoke(ctx, nil, nil)
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	got, _ := out["result"].([]any)
	if len(got) != 1 {
		t.Fatalf("expected 1 element, got %d", len(got))
	}
	item, _ := got[0].(map[string]any)
	if got, want := item["owner"], "tenant-7"; got != want {
		t.Errorf("owner: got %v, want %v", got, want)
	}
}

// TestDataOperations_RenameKeys: rename per the configured pairs.
func TestDataOperations_RenameKeys(t *testing.T) {
	c, _ := NewDataOperationsComponent(map[string]any{
		"query":       []string{"cpn_0@items"},
		"operations":  "rename_keys",
		"rename_keys": []map[string]any{{"old_key": "k", "new_key": "key"}},
	})
	state := canvas.NewCanvasState("run-7", "task-7")
	state.Outputs["cpn_0"] = map[string]any{"items": []any{
		map[string]any{"k": 1, "other": "x"},
	}}
	ctx := canvas.WithState(t.Context(), state)

	out, err := c.Invoke(ctx, nil, nil)
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	got, _ := out["result"].([]any)
	if len(got) != 1 {
		t.Fatalf("expected 1 element, got %d", len(got))
	}
	item, _ := got[0].(map[string]any)
	if _, ok := item["k"]; ok {
		t.Errorf("k should have been renamed away; got %v", item)
	}
	if got, want := item["key"], 1; got != want {
		t.Errorf("key: got %v, want %v", got, want)
	}
	if got, want := item["other"], "x"; got != want {
		t.Errorf("other: got %v, want %v", got, want)
	}
}

// TestDataOperations_ParamCheck: bad operation rejected.
func TestDataOperations_ParamCheck(t *testing.T) {
	_, err := NewDataOperationsComponent(map[string]any{
		"query":      []string{"cpn_0@x"},
		"operations": "bogus",
	})
	if err == nil {
		t.Fatal("expected error for bad operations, got nil")
	}
}

// TestDataOperations_Registered: factory lookup.
func TestDataOperations_Registered(t *testing.T) {
	c, err := New("DataOperations", map[string]any{
		"query":      []string{"sys.x"},
		"operations": "select_keys",
	})
	if err != nil {
		t.Fatalf("registry lookup: %v", err)
	}
	if c.Name() != "DataOperations" {
		t.Errorf("Name()=%q, want DataOperations", c.Name())
	}
}

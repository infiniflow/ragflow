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
	"math"
	"reflect"
	"testing"

	"ragflow/internal/agent/canvas"
	"ragflow/internal/agent/runtime"
	"ragflow/internal/common"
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

// TestDataOperations_FilterValuesLargeNumbers: a whole-number value stored as
// float64 must compare equal to the same number given literally or through a
// {{...}} reference, on both sides of the rule.
func TestDataOperations_FilterValuesLargeNumbers(t *testing.T) {
	for _, value := range []string{"1234567", "{{begin_0@order_id}}"} {
		c, _ := NewDataOperationsComponent(map[string]any{
			"query":         []string{"cpn_0@items"},
			"operations":    "filter_values",
			"filter_values": []map[string]any{{"key": "id", "operator": "=", "value": value}},
		})
		state := canvas.NewCanvasState("run-5n", "task-5n")
		state.Outputs["begin_0"] = map[string]any{"order_id": float64(1234567)}
		state.Outputs["cpn_0"] = map[string]any{"items": []any{
			map[string]any{"id": float64(1234567)},
			map[string]any{"id": float64(7654321)},
		}}
		ctx := canvas.WithState(t.Context(), state)

		out, err := c.Invoke(ctx, nil, nil)
		if err != nil {
			t.Fatalf("value %q: Invoke: %v", value, err)
		}
		got, _ := out["result"].([]any)
		if len(got) != 1 {
			t.Errorf("value %q: expected 1 kept dict, got %d: %v", value, len(got), got)
		}
	}
}

// TestDataOperations_FilterValuesListReference: a rule whose value is a whole
// {{...}} reference to a list must keep the row whose field holds an equal
// list. Both operands have to be compared the same way.
func TestDataOperations_FilterValuesListReference(t *testing.T) {
	c, _ := NewDataOperationsComponent(map[string]any{
		"query":         []string{"begin_0@rows"},
		"operations":    "filter_values",
		"filter_values": []map[string]any{{"key": "tags", "operator": "=", "value": "{{begin_0@tags}}"}},
	})
	state := canvas.NewCanvasState("run-5l", "task-5l")
	state.Outputs["begin_0"] = map[string]any{
		"tags": []any{"a", "b"},
		"rows": []any{
			map[string]any{"id": "keep", "tags": []any{"a", "b"}},
			map[string]any{"id": "drop", "tags": []any{"c"}},
		},
	}
	ctx := canvas.WithState(t.Context(), state)

	out, err := c.Invoke(ctx, nil, nil)
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	got, _ := out["result"].([]any)
	if len(got) != 1 {
		t.Fatalf("expected 1 kept dict, got %d: %v", len(got), got)
	}
	if row, _ := got[0].(map[string]any); row["id"] != "keep" {
		t.Errorf("kept row: got %v, want id=keep", got[0])
	}
}

// TestDataOperations_FilterValuesExponentNumber: a numeric field must still
// match an equality rule configured in exponent notation (how %v used to
// print it), and != must exclude it.
func TestDataOperations_FilterValuesExponentNumber(t *testing.T) {
	for _, tc := range []struct {
		op   string
		want string
	}{{"=", "a"}, {"≠", "b"}, {"!=", "b"}} {
		c, _ := NewDataOperationsComponent(map[string]any{
			"query":         []string{"cpn_0@items"},
			"operations":    "filter_values",
			"filter_values": []map[string]any{{"key": "id", "operator": tc.op, "value": "1.234567e+06"}},
		})
		state := canvas.NewCanvasState("run-5e", "task-5e")
		state.Outputs["cpn_0"] = map[string]any{"items": []any{
			map[string]any{"name": "a", "id": float64(1234567)},
			map[string]any{"name": "b", "id": float64(7654321)},
		}}
		ctx := canvas.WithState(t.Context(), state)

		out, err := c.Invoke(ctx, nil, nil)
		if err != nil {
			t.Fatalf("op %q: Invoke: %v", tc.op, err)
		}
		got, _ := out["result"].([]any)
		if len(got) != 1 {
			t.Fatalf("op %q: expected 1 kept dict, got %d: %v", tc.op, len(got), got)
		}
		if row, _ := got[0].(map[string]any); row["name"] != tc.want {
			t.Errorf("op %q: kept %v, want name=%s", tc.op, got[0], tc.want)
		}
	}
}

// TestDataOperations_FilterValuesAdjacentIDs: equality on a numeric field is
// exact. 9007199254740993 rounds to 9007199254740992 as a float64, so a
// float comparison would select the wrong row.
func TestDataOperations_FilterValuesAdjacentIDs(t *testing.T) {
	for _, tc := range []struct {
		op    string
		value string
		want  []string
	}{
		{"=", "9007199254740993", []string{"json"}},
		{"=", "9007199254740992", []string{"float"}},
		{"=", "9.007199254740992e+15", []string{"float"}},
		{"≠", "9007199254740993", []string{"float"}},
		{"!=", "9007199254740992", []string{"json"}},
	} {
		c, _ := NewDataOperationsComponent(map[string]any{
			"query":         []string{"begin_0@rows"},
			"operations":    "filter_values",
			"filter_values": []map[string]any{{"key": "id", "operator": tc.op, "value": tc.value}},
		})
		state := canvas.NewCanvasState("run-5i", "task-5i")
		state.Outputs["begin_0"] = map[string]any{"rows": []any{
			map[string]any{"name": "float", "id": float64(9007199254740992)},
			map[string]any{"name": "json", "id": json.Number("9007199254740993")},
		}}
		ctx := canvas.WithState(t.Context(), state)

		out, err := c.Invoke(ctx, nil, nil)
		if err != nil {
			t.Fatalf("%s %s: Invoke: %v", tc.op, tc.value, err)
		}
		got, _ := out["result"].([]any)
		names := make([]string, 0, len(got))
		for _, row := range got {
			names = append(names, row.(map[string]any)["name"].(string))
		}
		if !reflect.DeepEqual(names, tc.want) {
			t.Errorf("%s %s: kept %v, want %v", tc.op, tc.value, names, tc.want)
		}
	}
}

// TestDataOperations_FilterValuesReferenceWithLiteralSpaces: text around a
// {{...}} reference, including spaces, is part of the rule value.
func TestDataOperations_FilterValuesReferenceWithLiteralSpaces(t *testing.T) {
	c, _ := NewDataOperationsComponent(map[string]any{
		"query":         []string{"begin_0@rows"},
		"operations":    "filter_values",
		"filter_values": []map[string]any{{"key": "text", "operator": "contains", "value": " {{begin_0@word}} "}},
	})
	state := canvas.NewCanvasState("run-5s", "task-5s")
	state.Outputs["begin_0"] = map[string]any{
		"word": "cat",
		"rows": []any{
			map[string]any{"text": "a cat sleeps"},
			map[string]any{"text": "a category label"},
		},
	}
	ctx := canvas.WithState(t.Context(), state)

	out, err := c.Invoke(ctx, nil, nil)
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	got, _ := out["result"].([]any)
	want := []any{map[string]any{"text": "a cat sleeps"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("kept %v, want %v", got, want)
	}
}

// TestDataOperations_FilterValuesDecimalFloat: a float field equals the
// decimal rule value it prints as, given literally or through a whole
// reference to the same float.
func TestDataOperations_FilterValuesDecimalFloat(t *testing.T) {
	for _, tc := range []struct {
		op, value, want string
	}{
		{"=", "0.1", "a"},
		{"=", "{{begin_0@n}}", "a"},
		{"≠", "0.1", "b"},
		{"!=", "{{begin_0@n}}", "b"},
	} {
		c, _ := NewDataOperationsComponent(map[string]any{
			"query":         []string{"begin_0@rows"},
			"operations":    "filter_values",
			"filter_values": []map[string]any{{"key": "score", "operator": tc.op, "value": tc.value}},
		})
		state := canvas.NewCanvasState("run-5d", "task-5d")
		state.Outputs["begin_0"] = map[string]any{
			"n": 0.1,
			"rows": []any{
				map[string]any{"name": "a", "score": 0.1},
				map[string]any{"name": "b", "score": 0.2},
			},
		}
		ctx := canvas.WithState(t.Context(), state)

		out, err := c.Invoke(ctx, nil, nil)
		if err != nil {
			t.Fatalf("%s %s: Invoke: %v", tc.op, tc.value, err)
		}
		got, _ := out["result"].([]any)
		if len(got) != 1 || got[0].(map[string]any)["name"] != tc.want {
			t.Errorf("%s %s: kept %v, want name=%s", tc.op, tc.value, got, tc.want)
		}
	}
}

// TestDataOperations_FilterValuesIntegralFloatIDs: an integer field that
// arrives as an exact float64 (2^60) matches only its own digits, given
// literally or through a whole reference, and != keeps the other row.
func TestDataOperations_FilterValuesIntegralFloatIDs(t *testing.T) {
	for _, tc := range []struct {
		op, value string
		want      []string
	}{
		{"=", "1152921504606846976", []string{"p60"}},
		{"=", "1152921504606847000", []string{}},
		{"=", "{{begin_0@id}}", []string{"p60"}},
		{"=", "{{begin_0@p70}}", []string{"p70"}},
		{"≠", "1152921504606846976", []string{"p53", "p70"}},
		{"!=", "1152921504606847000", []string{"p53", "p60", "p70"}},
		{"=", "9007199254740992", []string{"p53"}},
	} {
		c, _ := NewDataOperationsComponent(map[string]any{
			"query":         []string{"begin_0@rows"},
			"operations":    "filter_values",
			"filter_values": []map[string]any{{"key": "id", "operator": tc.op, "value": tc.value}},
		})
		state := canvas.NewCanvasState("run-5f", "task-5f")
		state.Outputs["begin_0"] = map[string]any{
			"id":  float64(1 << 60),
			"p70": math.Ldexp(1, 70),
			"rows": []any{
				map[string]any{"name": "p53", "id": float64(1 << 53)},
				map[string]any{"name": "p60", "id": float64(1 << 60)},
				map[string]any{"name": "p70", "id": math.Ldexp(1, 70)},
			},
		}
		ctx := canvas.WithState(t.Context(), state)

		out, err := c.Invoke(ctx, nil, nil)
		if err != nil {
			t.Fatalf("%s %s: Invoke: %v", tc.op, tc.value, err)
		}
		got, _ := out["result"].([]any)
		names := make([]string, 0, len(got))
		for _, row := range got {
			names = append(names, row.(map[string]any)["name"].(string))
		}
		if !reflect.DeepEqual(names, tc.want) {
			t.Errorf("%s %s: kept %v, want %v", tc.op, tc.value, names, tc.want)
		}
	}
}

// TestDataOperations_FilterValuesNumericReferenceStringField: a whole
// reference to an integral float (2^60 from Begin inputs) compared with a
// string field uses the number's exact digits, so only the row with the same
// ID is kept, and != keeps only the other one.
func TestDataOperations_FilterValuesNumericReferenceStringField(t *testing.T) {
	for _, tc := range []struct {
		op   string
		want string
	}{{"=", "1152921504606846976"}, {"!=", "1152921504606847000"}} {
		c, _ := NewDataOperationsComponent(map[string]any{
			"query":         []string{"begin_0@rows"},
			"operations":    "filter_values",
			"filter_values": []map[string]any{{"key": "id", "operator": tc.op, "value": "{{begin_0@id}}"}},
		})
		state := canvas.NewCanvasState("run-5r", "task-5r")
		state.Outputs["begin_0"] = map[string]any{
			"id": float64(1 << 60),
			"rows": []any{
				map[string]any{"id": "1152921504606846976"},
				map[string]any{"id": "1152921504606847000"},
			},
		}
		ctx := canvas.WithState(t.Context(), state)

		out, err := c.Invoke(ctx, nil, nil)
		if err != nil {
			t.Fatalf("%s: Invoke: %v", tc.op, err)
		}
		want := []any{map[string]any{"id": tc.want}}
		if got := out["result"]; !reflect.DeepEqual(got, want) {
			t.Errorf("%s: kept %v, want %v", tc.op, got, want)
		}
	}
}

// TestDataOperations_FilterValuesBoolReference: a whole reference to a bool
// renders as template text ("true"), as it did before, so it matches a
// string field "true" for = and contains.
func TestDataOperations_FilterValuesBoolReference(t *testing.T) {
	for _, tc := range []struct {
		op   string
		want []any
	}{
		{"=", []any{map[string]any{"s": "true"}}},
		{"contains", []any{map[string]any{"s": "true"}, map[string]any{"s": "state=true"}}},
	} {
		c, _ := NewDataOperationsComponent(map[string]any{
			"query":         []string{"begin_0@rows"},
			"operations":    "filter_values",
			"filter_values": []map[string]any{{"key": "s", "operator": tc.op, "value": "{{begin_0@flag}}"}},
		})
		state := canvas.NewCanvasState("run-5b", "task-5b")
		state.Outputs["begin_0"] = map[string]any{
			"flag": true,
			"rows": []any{
				map[string]any{"s": "true"},
				map[string]any{"s": "state=true"},
				map[string]any{"s": "false"},
			},
		}
		ctx := canvas.WithState(t.Context(), state)

		out, err := c.Invoke(ctx, nil, nil)
		if err != nil {
			t.Fatalf("%s: Invoke: %v", tc.op, err)
		}
		if got := out["result"]; !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: kept %v, want %v", tc.op, got, tc.want)
		}
	}
}

// TestDataOperations_FilterAfterUpdateWithSameReference: append_or_update
// writes a whole list or map reference as template text; a following
// filter_values on the updated rows with the same reference must keep the
// row. A row whose field is the list or map itself also matches. The canvas
// state goes through a JSON round trip between the two calls, as Iteration
// and Loop clone it, so a preserved json.Number spelling such as
// 1.1805916207174113e+21 must render the same digits before and after.
func TestDataOperations_FilterAfterUpdateWithSameReference(t *testing.T) {
	for _, tc := range []struct {
		name  string
		value any
	}{
		{"list", []any{"a", "b"}},
		{"map", map[string]any{"k": "v", "n": float64(1 << 60)}},
		{"list with 2^60", []any{float64(1 << 60)}},
		{"map with preserved exponent above 1e21", map[string]any{"id": json.Number("1.1805916207174113e+21")}},
	} {
		state := canvas.NewCanvasState("run-5u", "task-5u")
		state.Outputs["begin_0"] = map[string]any{
			"tags": tc.value,
			"rows": []any{map[string]any{"id": float64(1)}, map[string]any{"id": float64(2), "tags": tc.value}},
		}
		ctx := canvas.WithState(t.Context(), state)

		update, _ := NewDataOperationsComponent(map[string]any{
			"query":      []string{"begin_0@rows"},
			"operations": "append_or_update",
			"updates":    []map[string]any{{"key": "tags", "value": "{{begin_0@tags}}"}},
		})
		updated, err := update.Invoke(ctx, nil, nil)
		if err != nil {
			t.Fatalf("%s: update Invoke: %v", tc.name, err)
		}
		state.Outputs["update_0"] = updated

		raw, err := json.Marshal(state)
		if err != nil {
			t.Fatalf("%s: marshal state: %v", tc.name, err)
		}
		state = canvas.NewCanvasState("run-5u", "task-5u")
		if err := json.Unmarshal(raw, state); err != nil {
			t.Fatalf("%s: unmarshal state: %v", tc.name, err)
		}
		ctx = canvas.WithState(t.Context(), state)

		filter, _ := NewDataOperationsComponent(map[string]any{
			"query":         []string{"update_0@result"},
			"operations":    "filter_values",
			"filter_values": []map[string]any{{"key": "tags", "operator": "=", "value": "{{begin_0@tags}}"}},
		})
		out, err := filter.Invoke(ctx, nil, nil)
		if err != nil {
			t.Fatalf("%s: filter Invoke: %v", tc.name, err)
		}
		got, _ := out["result"].([]any)
		if len(got) != 2 {
			t.Errorf("%s: kept %v, want both updated rows", tc.name, got)
		}

		// The original rows: only the one holding the structured value.
		filter2, _ := NewDataOperationsComponent(map[string]any{
			"query":         []string{"begin_0@rows"},
			"operations":    "filter_values",
			"filter_values": []map[string]any{{"key": "tags", "operator": "=", "value": "{{begin_0@tags}}"}},
		})
		out, err = filter2.Invoke(ctx, nil, nil)
		if err != nil {
			t.Fatalf("%s: filter Invoke: %v", tc.name, err)
		}
		if got, _ := out["result"].([]any); len(got) != 1 || got[0].(map[string]any)["id"] != float64(2) {
			t.Errorf("%s: original rows kept %v, want id 2", tc.name, got)
		}
	}
}

// TestDataOperations_StructuredEqualityKeepsArrayBoundaries: lists compare
// by their JSON text, so ["order",1234567] does not equal
// ["order 1234567"], and a literal array target matches a row whose field
// append_or_update wrote from a reference to the same array.
func TestDataOperations_StructuredEqualityKeepsArrayBoundaries(t *testing.T) {
	run := func(t *testing.T, state *canvas.CanvasState, query string, op string, value any) []any {
		t.Helper()
		c, _ := NewDataOperationsComponent(map[string]any{
			"query":         []string{query},
			"operations":    "filter_values",
			"filter_values": []map[string]any{{"key": "tags", "operator": op, "value": value}},
		})
		out, err := c.Invoke(canvas.WithState(t.Context(), state), nil, nil)
		if err != nil {
			t.Fatalf("Invoke: %v", err)
		}
		got, _ := out["result"].([]any)
		return got
	}
	ids := func(rows []any) []any {
		out := []any{}
		for _, r := range rows {
			out = append(out, r.(map[string]any)["id"])
		}
		return out
	}

	state := canvas.NewCanvasState("run-5a", "task-5a")
	state.Outputs["begin_0"] = map[string]any{
		"tags": []any{"order", float64(1234567)},
		"rows": []any{
			map[string]any{"id": "two", "tags": []any{"order", float64(1234567)}},
			map[string]any{"id": "one", "tags": []any{"order 1234567"}},
		},
	}
	if got := ids(run(t, state, "begin_0@rows", "=", "{{begin_0@tags}}")); !reflect.DeepEqual(got, []any{"two"}) {
		t.Errorf("= reference: kept %v, want [two]", got)
	}
	if got := ids(run(t, state, "begin_0@rows", "!=", "{{begin_0@tags}}")); !reflect.DeepEqual(got, []any{"one"}) {
		t.Errorf("!= reference: kept %v, want [one]", got)
	}

	state.Outputs["begin_0"]["tags"] = []any{"a", "b"}
	state.Outputs["begin_0"]["rows"] = []any{map[string]any{"id": float64(1)}}
	update, _ := NewDataOperationsComponent(map[string]any{
		"query":      []string{"begin_0@rows"},
		"operations": "append_or_update",
		"updates":    []map[string]any{{"key": "tags", "value": "{{begin_0@tags}}"}},
	})
	updated, err := update.Invoke(canvas.WithState(t.Context(), state), nil, nil)
	if err != nil {
		t.Fatalf("update Invoke: %v", err)
	}
	state.Outputs["update_0"] = updated
	if got := ids(run(t, state, "update_0@result", "=", []any{"a", "b"})); !reflect.DeepEqual(got, []any{float64(1)}) {
		t.Errorf("= literal array after update: kept %v, want [1]", got)
	}
	if got := ids(run(t, state, "update_0@result", "!=", []any{"a", "b"})); len(got) != 0 {
		t.Errorf("!= literal array after update: kept %v, want none", got)
	}
}

// TestDataOperations_UpdatedObjectReadBackByPath: an object written by
// append_or_update and read back by path, directly or after literal_eval,
// keeps a preserved json.Number ID.
func TestDataOperations_UpdatedObjectReadBackByPath(t *testing.T) {
	const searchID = "11099848653006015581"
	state := canvas.NewCanvasState("run-5p", "task-5p")
	state.Outputs["search_0"] = map[string]any{"json": map[string]any{"search_id": json.Number(searchID)}}
	state.Outputs["begin_0"] = map[string]any{"rows": []any{map[string]any{}}}
	ctx := canvas.WithState(t.Context(), state)

	update, _ := NewDataOperationsComponent(map[string]any{
		"query":      []string{"begin_0@rows"},
		"operations": "append_or_update",
		"updates":    []map[string]any{{"key": "payload", "value": "{{search_0@json}}"}},
	})
	updated, err := update.Invoke(ctx, nil, nil)
	if err != nil {
		t.Fatalf("update Invoke: %v", err)
	}
	state.Outputs["update_0"] = updated

	eval, _ := NewDataOperationsComponent(map[string]any{
		"query":      []string{"update_0@result"},
		"operations": "literal_eval",
	})
	evaluated, err := eval.Invoke(ctx, nil, nil)
	if err != nil {
		t.Fatalf("literal_eval Invoke: %v", err)
	}
	state.Outputs["eval_0"] = evaluated

	for _, tpl := range []string{
		"{{search_0@json.search_id}}",
		"{{update_0@result.0.payload.search_id}}",
		"{{eval_0@result.0.payload.search_id}}",
	} {
		got, err := runtime.ResolveTemplate("id = '"+tpl+"'", state)
		if err != nil {
			t.Fatalf("%s: %v", tpl, err)
		}
		if want := "id = '" + searchID + "'"; got != want {
			t.Errorf("%s: got %q, want %q", tpl, got, want)
		}
	}
}

// TestDataOperations_FilterValuesBoundInputSpellings: chat inputs decoded the
// way request binding decodes them keep the row when the target is the same
// large integer written in exponent or decimal form.
func TestDataOperations_FilterValuesBoundInputSpellings(t *testing.T) {
	for _, wanted := range []string{"1152921504606847000", "1.152921504606847e+18", "1152921504606847000.0", "11529215046068470e2"} {
		var inputs map[string]any
		raw := `{"rows":[{"id":1152921504606847000},{"id":1152921504606846976}],"wanted":` + wanted + `}`
		if err := common.UnmarshalJSONPreservingLargeInts([]byte(raw), &inputs); err != nil {
			t.Fatalf("decode %s: %v", raw, err)
		}
		state := canvas.NewCanvasState("run-5w", "task-5w")
		state.Outputs["begin_0"] = inputs
		for _, tc := range []struct {
			op   string
			want any
		}{{"=", json.Number("1152921504606847000")}, {"!=", json.Number("1152921504606846976")}} {
			c, _ := NewDataOperationsComponent(map[string]any{
				"query":         []string{"begin_0@rows"},
				"operations":    "filter_values",
				"filter_values": []map[string]any{{"key": "id", "operator": tc.op, "value": "{{begin_0@wanted}}"}},
			})
			out, err := c.Invoke(canvas.WithState(t.Context(), state), nil, nil)
			if err != nil {
				t.Fatalf("Invoke: %v", err)
			}
			got, _ := out["result"].([]any)
			if len(got) != 1 || got[0].(map[string]any)["id"] != tc.want {
				t.Errorf("wanted %s %s: kept %v, want id %v", wanted, tc.op, got, tc.want)
			}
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

// TestDataOperations_FilterValuesJSONTextSpellings: a large integer ID
// read from JSON text, by path traversal or after literal_eval, equals the
// row ID bound from the same request whatever the spelling, and the
// adjacent float64 neighbour is not selected.
func TestDataOperations_FilterValuesJSONTextSpellings(t *testing.T) {
	for _, token := range []string{"1152921504606847000", "1.152921504606847e+18", "1152921504606847000.0", "11529215046068470e2"} {
		raw := `{"rows":[{"id":` + token + `},{"id":1152921504606846976}],"lookup":{"payload":"{\"id\":` + token + `}"}}`
		var inputs map[string]any
		if err := common.UnmarshalJSONPreservingLargeInts([]byte(raw), &inputs); err != nil {
			t.Fatalf("decode %s: %v", raw, err)
		}
		state := canvas.NewCanvasState("run-5j", "task-5j")
		state.Outputs["begin_0"] = inputs
		ctx := canvas.WithState(t.Context(), state)
		eval, _ := NewDataOperationsComponent(map[string]any{
			"query":      []string{"begin_0@lookup"},
			"operations": "literal_eval",
		})
		evaluated, err := eval.Invoke(ctx, nil, nil)
		if err != nil {
			t.Fatalf("literal_eval Invoke: %v", err)
		}
		state.Outputs["eval_0"] = evaluated
		for _, ref := range []string{"{{begin_0@lookup.payload.id}}", "{{eval_0@result.0.payload.id}}"} {
			for _, tc := range []struct {
				op   string
				want any
			}{{"=", json.Number("1152921504606847000")}, {"!=", json.Number("1152921504606846976")}} {
				c, _ := NewDataOperationsComponent(map[string]any{
					"query":         []string{"begin_0@rows"},
					"operations":    "filter_values",
					"filter_values": []map[string]any{{"key": "id", "operator": tc.op, "value": ref}},
				})
				out, err := c.Invoke(ctx, nil, nil)
				if err != nil {
					t.Fatalf("Invoke: %v", err)
				}
				got, _ := out["result"].([]any)
				if len(got) != 1 || got[0].(map[string]any)["id"] != tc.want {
					t.Errorf("%s %s %s: kept %v, want id %v", token, ref, tc.op, got, tc.want)
				}
			}
		}
	}
}

// TestDataOperations_FilterValuesSpellingsAbove1e21: chat inputs decoded the
// way request binding decodes them keep the row whose ID is the same integer
// beyond 1e21 in another spelling, directly and from JSON text, and do not
// select the adjacent float64 2^70.
func TestDataOperations_FilterValuesSpellingsAbove1e21(t *testing.T) {
	const id = "1180591620717411300000"
	for _, pair := range [][2]string{
		{id, id + ".0"},
		{id + ".0", id},
		{id, "1.1805916207174113e+21"},
		{"1.1805916207174113e+21", "118059162071741130e4"},
	} {
		row, wanted := pair[0], pair[1]
		raw := `{"rows":[{"id":` + row + `},{"id":1180591620717411303424}],"wanted":` + wanted + `,"lookup":{"payload":"{\"id\":` + wanted + `}"}}`
		var inputs map[string]any
		if err := common.UnmarshalJSONPreservingLargeInts([]byte(raw), &inputs); err != nil {
			t.Fatalf("decode %s: %v", raw, err)
		}
		state := canvas.NewCanvasState("run-5k", "task-5k")
		state.Outputs["begin_0"] = inputs
		ctx := canvas.WithState(t.Context(), state)
		for _, ref := range []string{"{{begin_0@wanted}}", "{{begin_0@lookup.payload.id}}"} {
			for _, tc := range []struct {
				op   string
				want any
			}{{"=", json.Number(id)}, {"!=", json.Number("1180591620717411303424")}} {
				c, _ := NewDataOperationsComponent(map[string]any{
					"query":         []string{"begin_0@rows"},
					"operations":    "filter_values",
					"filter_values": []map[string]any{{"key": "id", "operator": tc.op, "value": ref}},
				})
				out, err := c.Invoke(ctx, nil, nil)
				if err != nil {
					t.Fatalf("Invoke: %v", err)
				}
				got, _ := out["result"].([]any)
				if len(got) != 1 || got[0].(map[string]any)["id"] != tc.want {
					t.Errorf("row %s wanted %s %s %s: kept %v, want id %v", row, wanted, ref, tc.op, got, tc.want)
				}
			}
		}
	}
}

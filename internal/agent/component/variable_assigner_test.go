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
	"strings"
	"testing"

	"ragflow/internal/agent/canvas"
)

// TestVariableAssigner_Append: list append, verify state updated.
func TestVariableAssigner_Append(t *testing.T) {
	state := canvas.NewCanvasState("run-1", "task-1")
	state.Outputs["cpn_0"] = map[string]any{"xs": []any{1, 2}}
	ctx := canvas.WithState(t.Context(), state)

	vars := []map[string]any{
		{
			"variable":  "cpn_0@xs",
			"operator":  "append",
			"parameter": 3,
		},
	}
	c, err := NewVariableAssignerComponent(map[string]any{"variables": vars})
	if err != nil {
		t.Fatalf("NewVariableAssignerComponent: %v", err)
	}
	out, err := c.Invoke(ctx, nil, nil)
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	got := state.Outputs["cpn_0"]["xs"]
	want := []any{1, 2, 3}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("state.Outputs[cpn_0][xs]: got %v, want %v", got, want)
	}
	assigns, _ := out["assignments"].([]string)
	if len(assigns) != 1 || assigns[0] != "cpn_0@xs" {
		t.Errorf("assignments: got %v, want [cpn_0@xs]", assigns)
	}
}

// TestVariableAssigner_CopiedListsStayIndependent: overwrite copies a list
// variable, and growing one copy must not change an item of the other.
func TestVariableAssigner_CopiedListsStayIndependent(t *testing.T) {
	for _, tc := range []struct {
		name  string
		steps []map[string]any
		want  map[string]any
	}{
		{
			name: "append to both copies",
			steps: []map[string]any{
				{"variable": "env.a", "operator": "overwrite", "parameter": "cpn_0@xs"},
				{"variable": "env.b", "operator": "overwrite", "parameter": "cpn_0@xs"},
				{"variable": "env.a", "operator": "append", "parameter": "for a"},
				{"variable": "env.b", "operator": "append", "parameter": "for b"},
			},
			want: map[string]any{"a": []any{"x", "y", "z", "for a"}, "b": []any{"x", "y", "z", "for b"}},
		},
		{
			name: "extend both copies",
			steps: []map[string]any{
				{"variable": "env.a", "operator": "overwrite", "parameter": "cpn_0@xs"},
				{"variable": "env.b", "operator": "overwrite", "parameter": "cpn_0@xs"},
				{"variable": "env.a", "operator": "extend", "parameter": []any{"for a"}},
				{"variable": "env.b", "operator": "extend", "parameter": []any{"for b"}},
			},
			want: map[string]any{"a": []any{"x", "y", "z", "for a"}, "b": []any{"x", "y", "z", "for b"}},
		},
		{
			name: "replace the last item of one copy",
			steps: []map[string]any{
				{"variable": "env.a", "operator": "overwrite", "parameter": "cpn_0@xs"},
				{"variable": "env.a", "operator": "remove_last"},
				{"variable": "env.a", "operator": "append", "parameter": "new"},
			},
			want: map[string]any{"a": []any{"x", "y", "new"}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Decoded from JSON, as a component output or a saved variable is.
			var xs any
			if err := json.Unmarshal([]byte(`["x", "y", "z"]`), &xs); err != nil {
				t.Fatal(err)
			}
			state := canvas.NewCanvasState("run-copy", "task-copy")
			state.Outputs["cpn_0"] = map[string]any{"xs": xs}
			c, err := NewVariableAssignerComponent(map[string]any{"variables": tc.steps})
			if err != nil {
				t.Fatalf("NewVariableAssignerComponent: %v", err)
			}
			if _, err := c.Invoke(canvas.WithState(t.Context(), state), nil, nil); err != nil {
				t.Fatalf("Invoke: %v", err)
			}
			for name, want := range tc.want {
				if got := state.Env[name]; !reflect.DeepEqual(got, want) {
					t.Errorf("env.%s = %v, want %v", name, got, want)
				}
			}
			if got, want := state.Outputs["cpn_0"]["xs"], []any{"x", "y", "z"}; !reflect.DeepEqual(got, want) {
				t.Errorf("source list = %v, want %v", got, want)
			}
		})
	}
}

// TestVariableAssigner_Overwrite: variable="cpn_0@x", operator="overwrite",
// parameter="cpn_1@y" → cpn_0@x = cpn_1@y value.
func TestVariableAssigner_Overwrite(t *testing.T) {
	state := canvas.NewCanvasState("run-2", "task-2")
	state.Outputs["cpn_0"] = map[string]any{"x": "old"}
	state.Outputs["cpn_1"] = map[string]any{"y": "fresh"}
	ctx := canvas.WithState(t.Context(), state)

	vars := []map[string]any{
		{
			"variable":  "cpn_0@x",
			"operator":  "overwrite",
			"parameter": "cpn_1@y",
		},
	}
	c, err := NewVariableAssignerComponent(map[string]any{"variables": vars})
	if err != nil {
		t.Fatalf("NewVariableAssignerComponent: %v", err)
	}
	if _, err = c.Invoke(ctx, nil, nil); err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if got, want := state.Outputs["cpn_0"]["x"], "fresh"; got != want {
		t.Errorf("state.Outputs[cpn_0][x]: got %v, want %v", got, want)
	}
}

// TestVariableAssigner_SetBoolean: boolean spellings are normalized
// case-insensitively, while native booleans are passed through unchanged.
func TestVariableAssigner_SetBoolean(t *testing.T) {
	tests := []struct {
		name      string
		parameter any
		want      bool
	}{
		{name: "native true", parameter: true, want: true},
		{name: "native false", parameter: false, want: false},
		{name: "legacy yes", parameter: "yes", want: true},
		{name: "legacy no", parameter: "no", want: false},
		{name: "uppercase yes", parameter: "YES", want: true},
		{name: "mixed-case no", parameter: "No", want: false},
		{name: "true spelling", parameter: "true", want: true},
		{name: "uppercase false spelling", parameter: "FALSE", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			state := canvas.NewCanvasState("run-set-boolean", "task-set-boolean")
			state.Outputs["cpn_0"] = map[string]any{"flag": false}
			ctx := canvas.WithState(t.Context(), state)

			vars := []map[string]any{
				{
					"variable":  "cpn_0@flag",
					"operator":  "set",
					"parameter": tt.parameter,
				},
			}
			c, err := NewVariableAssignerComponent(map[string]any{"variables": vars})
			if err != nil {
				t.Fatalf("NewVariableAssignerComponent: %v", err)
			}
			if _, err = c.Invoke(ctx, nil, nil); err != nil {
				t.Fatalf("Invoke: %v", err)
			}

			got, ok := state.Outputs["cpn_0"]["flag"].(bool)
			if !ok {
				t.Fatalf("flag has type %T, want bool", state.Outputs["cpn_0"]["flag"])
			}
			if got != tt.want {
				t.Errorf("flag: got %v, want %v", got, tt.want)
			}
		})
	}
}

// TestVariableAssigner_DivideByZero: assert "ERROR:DIVIDE_BY_ZERO"
// returned, state unchanged.
func TestVariableAssigner_DivideByZero(t *testing.T) {
	state := canvas.NewCanvasState("run-3", "task-3")
	state.Outputs["cpn_0"] = map[string]any{"n": 6.0}
	ctx := canvas.WithState(t.Context(), state)

	vars := []map[string]any{
		{
			"variable":  "cpn_0@n",
			"operator":  "/=",
			"parameter": 0,
		},
	}
	c, err := NewVariableAssignerComponent(map[string]any{"variables": vars})
	if err != nil {
		t.Fatalf("NewVariableAssignerComponent: %v", err)
	}
	out, err := c.Invoke(ctx, nil, nil)
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	errs, ok := out["errors"].([]string)
	if !ok || len(errs) == 0 {
		t.Fatalf("expected errors in outputs, got %v", out)
	}
	found := false
	for _, e := range errs {
		if strings.Contains(e, "DIVIDE_BY_ZERO") {
			found = true
		}
	}
	if !found {
		t.Errorf("expected DIVIDE_BY_ZERO error, got %v", errs)
	}
	// state must be unchanged
	if got, want := state.Outputs["cpn_0"]["n"], 6.0; got != want {
		t.Errorf("state.Outputs[cpn_0][n]: got %v, want %v (unchanged)", got, want)
	}
}

// TestVariableAssigner_Clear: list/str/dict/int → empty values.
func TestVariableAssigner_Clear(t *testing.T) {
	state := canvas.NewCanvasState("run-4", "task-4")
	state.Outputs["cpn_0"] = map[string]any{
		"a": []any{1, 2},
		"b": "hello",
		"c": map[string]any{"k": "v"},
		"d": 42,
	}
	ctx := canvas.WithState(t.Context(), state)

	vars := []map[string]any{
		{"variable": "cpn_0@a", "operator": "clear", "parameter": "x"},
		{"variable": "cpn_0@b", "operator": "clear", "parameter": "x"},
		{"variable": "cpn_0@c", "operator": "clear", "parameter": "x"},
		{"variable": "cpn_0@d", "operator": "clear", "parameter": "x"},
	}
	c, err := NewVariableAssignerComponent(map[string]any{"variables": vars})
	if err != nil {
		t.Fatalf("NewVariableAssignerComponent: %v", err)
	}
	if _, err = c.Invoke(ctx, nil, nil); err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if got := state.Outputs["cpn_0"]["a"]; reflect.DeepEqual(got, []any{1, 2}) {
		t.Errorf("cpn_0@a not cleared: %v", got)
	}
	if got, _ := state.Outputs["cpn_0"]["b"].(string); got != "" {
		t.Errorf("cpn_0@b: got %q, want \"\"", got)
	}
	if got, ok := state.Outputs["cpn_0"]["c"].(map[string]any); !ok || len(got) != 0 {
		t.Errorf("cpn_0@c: got %v, want empty map", state.Outputs["cpn_0"]["c"])
	}
	if got, _ := state.Outputs["cpn_0"]["d"].(int); got != 0 {
		t.Errorf("cpn_0@d: got %v, want 0", got)
	}
}

// TestVariableAssigner_Arithmetic: += -= *= /= on numeric values.
func TestVariableAssigner_Arithmetic(t *testing.T) {
	state := canvas.NewCanvasState("run-5", "task-5")
	state.Outputs["cpn_0"] = map[string]any{"n": 10.0}
	ctx := canvas.WithState(t.Context(), state)

	vars := []map[string]any{
		{"variable": "cpn_0@n", "operator": "+=", "parameter": 5},
		{"variable": "cpn_0@n", "operator": "-=", "parameter": 3},
		{"variable": "cpn_0@n", "operator": "*=", "parameter": 2},
		{"variable": "cpn_0@n", "operator": "/=", "parameter": 4},
	}
	c, err := NewVariableAssignerComponent(map[string]any{"variables": vars})
	if err != nil {
		t.Fatalf("NewVariableAssignerComponent: %v", err)
	}
	if _, err = c.Invoke(ctx, nil, nil); err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	// 10 + 5 = 15, 15 - 3 = 12, 12 * 2 = 24, 24 / 4 = 6
	if got, want := state.Outputs["cpn_0"]["n"], 6.0; got != want {
		t.Errorf("after +5 -3 *2 /4: got %v, want %v", got, want)
	}
}

// TestVariableAssigner_RemoveFirstLast: list slicing.
func TestVariableAssigner_RemoveFirstLast(t *testing.T) {
	state := canvas.NewCanvasState("run-6", "task-6")
	state.Outputs["cpn_0"] = map[string]any{"xs": []any{"a", "b", "c", "d"}}
	ctx := canvas.WithState(t.Context(), state)

	vars := []map[string]any{
		{"variable": "cpn_0@xs", "operator": "remove_first", "parameter": "x"},
	}
	c, _ := NewVariableAssignerComponent(map[string]any{"variables": vars})
	if _, err := c.Invoke(ctx, nil, nil); err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if got, want := state.Outputs["cpn_0"]["xs"], []any{"b", "c", "d"}; !reflect.DeepEqual(got, want) {
		t.Errorf("after remove_first: got %v, want %v", got, want)
	}

	vars = []map[string]any{
		{"variable": "cpn_0@xs", "operator": "remove_last", "parameter": "x"},
	}
	c, _ = NewVariableAssignerComponent(map[string]any{"variables": vars})
	if _, err := c.Invoke(ctx, nil, nil); err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if got, want := state.Outputs["cpn_0"]["xs"], []any{"b", "c"}; !reflect.DeepEqual(got, want) {
		t.Errorf("after remove_last: got %v, want %v", got, want)
	}
}

// TestVariableAssigner_SysTarget: variable="sys.x" → state.Sys is written.
func TestVariableAssigner_SysTarget(t *testing.T) {
	state := canvas.NewCanvasState("run-7", "task-7")
	ctx := canvas.WithState(t.Context(), state)

	vars := []map[string]any{
		{"variable": "sys.x", "operator": "set", "parameter": "hello"},
	}
	c, _ := NewVariableAssignerComponent(map[string]any{"variables": vars})
	if _, err := c.Invoke(ctx, nil, nil); err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if got, want := state.Sys["x"], "hello"; got != want {
		t.Errorf("state.Sys[x]: got %v, want %v", got, want)
	}
}

// TestVariableAssigner_Registered: factory lookup.
func TestVariableAssigner_Registered(t *testing.T) {
	c, err := New("VariableAssigner", map[string]any{
		"variables": []map[string]any{},
	})
	if err != nil {
		t.Fatalf("registry lookup: %v", err)
	}
	if c.Name() != "VariableAssigner" {
		t.Errorf("Name()=%q, want VariableAssigner", c.Name())
	}
}

func TestVariableAssignerGetInputForm(t *testing.T) {
	c, err := New("VariableAssigner", map[string]any{
		"variables": []map[string]any{},
	})
	if err != nil {
		t.Fatalf("New(VariableAssigner): %v", err)
	}
	getter, ok := c.(interface{ GetInputForm() map[string]any })
	if !ok {
		t.Fatal("VariableAssigner component does not expose GetInputForm")
	}
	items, ok := getter.GetInputForm()["items"].(map[string]any)
	if !ok || items["type"] != "line" || items["name"] != "Items" {
		t.Errorf("GetInputForm()[items] = %#v", items)
	}
}

// TestVariableAssigner_RestoredNumbers covers operators after checkpoint restore.
func TestVariableAssigner_RestoredNumbers(t *testing.T) {
	const id = "11099848653006015581"
	for _, op := range []string{"+=", "-=", "*=", "/=", "clear", "append", "extend"} {
		t.Run(op, func(t *testing.T) {
			var state canvas.CanvasState
			if err := json.Unmarshal([]byte(`{"outputs":{"source":{"id":`+id+`,"small":2,"ids":[`+id+`,2],"small_list":[3]}}}`), &state); err != nil {
				t.Fatal(err)
			}
			ref, param := "source@id", any("source@small")
			if op == "append" || op == "extend" {
				ref = "source@ids"
				if op == "extend" {
					param = "source@small_list"
				}
			}
			c, err := NewVariableAssignerComponent(map[string]any{"variables": []map[string]any{{
				"variable": ref, "operator": op, "parameter": param,
			}}})
			if err != nil {
				t.Fatal(err)
			}
			out, err := c.Invoke(canvas.WithState(t.Context(), &state), nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			if failures, ok := out["errors"]; ok {
				t.Fatalf("operator errors: %v", failures)
			}
			got, err := state.GetVar(ref)
			if err != nil {
				t.Fatal(err)
			}
			switch op {
			case "clear":
				if got != 0 {
					t.Fatalf("clear = %v (%T), want numeric zero", got, got)
				}
			case "append", "extend":
				list := got.([]any)
				wantLast := float64(2)
				if op == "extend" {
					wantLast = 3
				}
				if len(list) != 3 || list[0] != json.Number(id) || list[2] != wantLast {
					t.Fatalf("list = %#v, want exact ID and appended number", list)
				}
			default:
				number, _ := json.Number(id).Float64()
				want := map[string]float64{"+=": number + 2, "-=": number - 2, "*=": number * 2, "/=": number / 2}[op]
				if got != want {
					t.Fatalf("arithmetic = %v (%T), want %v (float64)", got, got, want)
				}
			}
		})
	}
}

// TestVariableAssigner_InvalidJSONNumberDoesNotWrite rejects failed conversions.
func TestVariableAssigner_InvalidJSONNumberDoesNotWrite(t *testing.T) {
	for _, op := range []string{"+=", "-=", "*=", "/="} {
		for _, invalid := range []json.Number{"invalid", "1e400", "NaN", "+1"} {
			for _, invalidOld := range []bool{false, true} {
				state := canvas.NewCanvasState("run", "session")
				old, param := any(float64(4)), any(invalid)
				if invalidOld {
					old, param = invalid, float64(2)
				}
				state.SetVar("source", "value", old)
				c, err := NewVariableAssignerComponent(map[string]any{"variables": []map[string]any{{
					"variable": "source@value", "operator": op, "parameter": param,
				}}})
				if err != nil {
					t.Fatal(err)
				}
				out, err := c.Invoke(canvas.WithState(t.Context(), state), nil, nil)
				if err != nil {
					t.Fatal(err)
				}
				failures, ok := out["errors"].([]string)
				if !ok || len(failures) != 1 || !strings.Contains(failures[0], "NOT_NUMBER") {
					t.Fatalf("%s invalid %q errors = %#v", op, invalid, out)
				}
				if got, _ := state.GetVar("source@value"); got != old {
					t.Fatalf("invalid arithmetic changed value to %v", got)
				}
			}
		}
	}
}

// TestVariableAssigner_JSONNumberParameter keeps numeric parameters usable too.
func TestVariableAssigner_JSONNumberParameter(t *testing.T) {
	const id = json.Number("11099848653006015581")
	number, _ := id.Float64()
	for _, tc := range []struct {
		op                   string
		old, parameter, want any
	}{
		{"+=", float64(4), id, float64(4) + number},
		{"-=", float64(4), id, float64(4) - number},
		{"*=", float64(4), id, float64(4) * number},
		{"/=", float64(4), id, float64(4) / number},
		{"append", []any{float64(2)}, id, []any{float64(2), id}},
		{"extend", []any{float64(2)}, []any{id}, []any{float64(2), id}},
	} {
		t.Run(tc.op, func(t *testing.T) {
			state := canvas.NewCanvasState("run", "session")
			state.SetVar("source", "value", tc.old)
			c, err := NewVariableAssignerComponent(map[string]any{"variables": []map[string]any{{
				"variable": "source@value", "operator": tc.op, "parameter": tc.parameter,
			}}})
			if err != nil {
				t.Fatal(err)
			}
			out, err := c.Invoke(canvas.WithState(t.Context(), state), nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			if failures, ok := out["errors"]; ok {
				t.Fatalf("operator errors: %v", failures)
			}
			if got, _ := state.GetVar("source@value"); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %#v, want %#v", got, tc.want)
			}
		})
	}
}

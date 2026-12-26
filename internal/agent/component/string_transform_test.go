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
	"errors"
	"reflect"
	"testing"

	"ragflow/internal/agent/canvas"
)

// TestStringTransform_SplitBasic: "a,b;c" with delimiters=[",", ";"] → ["a", "b", "c"].
func TestStringTransform_SplitBasic(t *testing.T) {
	c, err := NewStringTransformComponent(map[string]any{
		"method":     "split",
		"delimiters": []string{",", ";"},
	})
	if err != nil {
		t.Fatalf("NewStringTransformComponent: %v", err)
	}
	state := canvas.NewCanvasState("run-1", "task-1")
	ctx := canvas.WithState(t.Context(), state)

	out, err := c.Invoke(ctx, nil, map[string]any{"line": "a,b;c"})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	got, _ := out["result"].([]any)
	want := []any{"a", "b", "c"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("split: got %v, want %v", got, want)
	}
}

// TestStringTransform_SplitNoDelim: "abc" with delimiters=[","] → ["abc"].
func TestStringTransform_SplitNoDelim(t *testing.T) {
	c, _ := NewStringTransformComponent(map[string]any{
		"method":     "split",
		"delimiters": []string{","},
	})
	state := canvas.NewCanvasState("run-2", "task-2")
	ctx := canvas.WithState(t.Context(), state)

	out, err := c.Invoke(ctx, nil, map[string]any{"line": "abc"})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	got, _ := out["result"].([]any)
	want := []any{"abc"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("split: got %v, want %v", got, want)
	}
}

// TestStringTransform_Merge: script="{{x}} and {{y}}", inputs={x: "foo", y: "bar"} → "foo and bar".
func TestStringTransform_Merge(t *testing.T) {
	c, _ := NewStringTransformComponent(map[string]any{
		"method":     "merge",
		"delimiters": []string{","},
		"script":     "{{x}} and {{y}}",
	})
	state := canvas.NewCanvasState("run-3", "task-3")
	ctx := canvas.WithState(t.Context(), state)

	out, err := c.Invoke(ctx, nil, map[string]any{"x": "foo", "y": "bar"})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if got, want := out["result"], "foo and bar"; got != want {
		t.Errorf("merge: got %v, want %v", got, want)
	}
}

func TestStringTransform_MergeIterationAliases(t *testing.T) {
	c, _ := NewStringTransformComponent(map[string]any{
		"method":     "merge",
		"delimiters": []string{","},
		"script":     "{index}: {item}",
	})
	state := canvas.NewCanvasState("run-iter", "task-iter")
	state.Globals["__item__"] = "beta"
	state.Globals["__index__"] = 1
	ctx := canvas.WithState(t.Context(), state)

	out, err := c.Invoke(ctx, nil, map[string]any{})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if got, want := out["result"], "1: beta"; got != want {
		t.Errorf("merge iteration aliases: got %v, want %v", got, want)
	}
}

// TestStringTransform_SplitFromStateRef: when "line" is absent, the
// component reads the value from state[split_ref].
func TestStringTransform_SplitFromStateRef(t *testing.T) {
	c, _ := NewStringTransformComponent(map[string]any{
		"method":     "split",
		"delimiters": []string{","},
		"split_ref":  "cpn_0@x",
	})
	state := canvas.NewCanvasState("run-4", "task-4")
	state.Outputs["cpn_0"] = map[string]any{"x": "alpha,beta,gamma"}
	ctx := canvas.WithState(t.Context(), state)

	out, err := c.Invoke(ctx, nil, nil)
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	got, _ := out["result"].([]any)
	want := []any{"alpha", "beta", "gamma"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("split from state: got %v, want %v", got, want)
	}
}

// TestStringTransform_MergeMissingPlaceholder: a placeholder not in
// inputs or state resolves to "" (matches Python's v is None branch).
func TestStringTransform_MergeMissingPlaceholder(t *testing.T) {
	c, _ := NewStringTransformComponent(map[string]any{
		"method":     "merge",
		"delimiters": []string{","},
		"script":     "hello {{name}}",
	})
	state := canvas.NewCanvasState("run-5", "task-5")
	ctx := canvas.WithState(t.Context(), state)

	out, err := c.Invoke(ctx, nil, map[string]any{})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if got, want := out["result"], "hello "; got != want {
		t.Errorf("merge missing: got %q, want %q", got, want)
	}
}

// TestStringTransform_ParamCheck: bad method rejected.
func TestStringTransform_ParamCheck(t *testing.T) {
	_, err := NewStringTransformComponent(map[string]any{
		"method":     "bogus",
		"delimiters": []string{","},
	})
	if err == nil {
		t.Fatal("expected error for bad method, got nil")
	}
}

// TestStringTransform_MergeStringDelimiter: the agent UI saves merge-mode
// delimiters as a single string (","), which must build and merge.
func TestStringTransform_MergeStringDelimiter(t *testing.T) {
	c, err := NewStringTransformComponent(map[string]any{
		"method":     "merge",
		"delimiters": ",",
		"script":     "{{x}} and {{y}}",
	})
	if err != nil {
		t.Fatalf("NewStringTransformComponent: %v", err)
	}
	state := canvas.NewCanvasState("run-6", "task-6")
	ctx := canvas.WithState(t.Context(), state)

	out, err := c.Invoke(ctx, nil, map[string]any{"x": "foo", "y": "bar"})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if got, want := out["result"], "foo and bar"; got != want {
		t.Errorf("merge: got %v, want %v", got, want)
	}
}

// TestStringTransform_WhitespaceStringDelimiter: a whitespace string
// delimiter ("\n") is kept as is, not trimmed away.
func TestStringTransform_WhitespaceStringDelimiter(t *testing.T) {
	c, err := NewStringTransformComponent(map[string]any{
		"method":     "merge",
		"delimiters": "\n",
	})
	if err != nil {
		t.Fatalf("NewStringTransformComponent: %v", err)
	}
	got := c.(*StringTransformComponent).param.Delimiters
	want := []string{"\n"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("delimiters: got %q, want %q", got, want)
	}
}

// TestStringTransform_SplitStringDelimiter: "a;b" with delimiters=";" → ["a", "b"].
func TestStringTransform_SplitStringDelimiter(t *testing.T) {
	c, err := NewStringTransformComponent(map[string]any{
		"method":     "split",
		"delimiters": ";",
	})
	if err != nil {
		t.Fatalf("NewStringTransformComponent: %v", err)
	}
	state := canvas.NewCanvasState("run-7", "task-7")
	ctx := canvas.WithState(t.Context(), state)

	out, err := c.Invoke(ctx, nil, map[string]any{"line": "a;b"})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	got, _ := out["result"].([]any)
	want := []any{"a", "b"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("split: got %v, want %v", got, want)
	}
}

// splitIntoState runs a split of line on "," and stores the outputs under
// cpnID, the way the canvas records a node's outputs for later nodes.
func splitIntoState(t *testing.T, state *canvas.CanvasState, cpnID, line string) {
	t.Helper()
	c, err := NewStringTransformComponent(map[string]any{
		"method":     "split",
		"delimiters": []string{","},
	})
	if err != nil {
		t.Fatalf("NewStringTransformComponent: %v", err)
	}
	out, err := c.Invoke(canvas.WithState(t.Context(), state), nil, map[string]any{"line": line})
	if err != nil {
		t.Fatalf("split Invoke: %v", err)
	}
	state.Outputs[cpnID] = out
}

// TestStringTransform_SplitFeedsListOperations: a split result is a list
// that ListOperations accepts in the same run.
func TestStringTransform_SplitFeedsListOperations(t *testing.T) {
	state := canvas.NewCanvasState("run-8", "task-8")
	splitIntoState(t, state, "st_0", "a,b,c")

	c, err := NewListOperationsComponent(map[string]any{
		"query":      "st_0@result",
		"operations": "head",
		"n":          2,
	})
	if err != nil {
		t.Fatalf("NewListOperationsComponent: %v", err)
	}
	out, err := c.Invoke(canvas.WithState(t.Context(), state), nil, nil)
	if err != nil {
		t.Fatalf("ListOperations Invoke: %v", err)
	}
	got, _ := out["result"].([]any)
	want := []any{"a", "b"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("head: got %v, want %v", got, want)
	}
}

// TestStringTransform_SplitFeedsVariableAssignerAppend: a split result is a
// list that the VariableAssigner append operator accepts in the same run.
func TestStringTransform_SplitFeedsVariableAssignerAppend(t *testing.T) {
	state := canvas.NewCanvasState("run-9", "task-9")
	splitIntoState(t, state, "st_0", "a,b,c")

	c, err := NewVariableAssignerComponent(map[string]any{"variables": []map[string]any{
		{"variable": "st_0@result", "operator": "append", "parameter": "d"},
	}})
	if err != nil {
		t.Fatalf("NewVariableAssignerComponent: %v", err)
	}
	if _, err := c.Invoke(canvas.WithState(t.Context(), state), nil, nil); err != nil {
		t.Fatalf("VariableAssigner Invoke: %v", err)
	}
	got := state.Outputs["st_0"]["result"]
	want := []any{"a", "b", "c", "d"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("st_0@result: got %v, want %v", got, want)
	}
}

// TestStringTransform_EmptyStringDelimiter: delimiters="" is rejected.
func TestStringTransform_EmptyStringDelimiter(t *testing.T) {
	_, err := NewStringTransformComponent(map[string]any{
		"method":     "merge",
		"delimiters": "",
	})
	var pe *ParamError
	if !errors.As(err, &pe) {
		t.Fatalf("err=%v, want *ParamError", err)
	}
	if pe.Field != "delimiters" {
		t.Errorf("ParamError.Field=%q, want delimiters", pe.Field)
	}
}

// TestStringTransform_Registered: factory lookup.
func TestStringTransform_Registered(t *testing.T) {
	c, err := New("StringTransform", map[string]any{
		"method":     "split",
		"delimiters": []string{","},
	})
	if err != nil {
		t.Fatalf("registry lookup: %v", err)
	}
	if c.Name() != "StringTransform" {
		t.Errorf("Name()=%q, want StringTransform", c.Name())
	}
}

func TestStringTransform_GetInputFormSplit(t *testing.T) {
	c, err := NewStringTransformComponent(map[string]any{
		"method":     "split",
		"delimiters": []string{","},
	})
	if err != nil {
		t.Fatalf("NewStringTransformComponent: %v", err)
	}

	got := c.(*StringTransformComponent).GetInputForm()
	want := map[string]any{
		"line": map[string]any{
			"name": "String",
			"type": "line",
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("GetInputForm split = %#v, want %#v", got, want)
	}
}

func TestStringTransform_GetInputFormMerge(t *testing.T) {
	c, err := NewStringTransformComponent(map[string]any{
		"method":     "merge",
		"delimiters": []string{","},
		"script":     "{{sys.query}} - {{CodeExec:Run@result}} - {{sys.query}}",
	})
	if err != nil {
		t.Fatalf("NewStringTransformComponent: %v", err)
	}

	got := c.(*StringTransformComponent).GetInputForm()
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
		t.Errorf("GetInputForm merge = %#v, want %#v", got, want)
	}
}

func TestGetInputElementsFromText(t *testing.T) {
	got := getInputElementsFromText("{{ sys.query }} {{env.foo}} {{Node_1@answer.text}} {{sys.query}}")
	want := map[string]map[string]any{
		"sys.query": {
			"name":       "sys.query",
			"value":      nil,
			"_retrieval": nil,
			"_cpn_id":    "",
		},
		"env.foo": {
			"name":       "env.foo",
			"value":      nil,
			"_retrieval": nil,
			"_cpn_id":    "",
		},
		"Node_1@answer.text": {
			"name":       "Node_1@answer.text",
			"value":      nil,
			"_retrieval": nil,
			"_cpn_id":    "Node_1",
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("getInputElementsFromText = %#v, want %#v", got, want)
	}
}

// TestStringTransform_MergePaddedPlaceholder: the merge placeholder pattern accepts
// whitespace inside the braces, so "{{ name }}" must resolve exactly like "{{name}}".
func TestStringTransform_MergePaddedPlaceholder(t *testing.T) {
	c, err := NewStringTransformComponent(map[string]any{
		"method":     "merge",
		"delimiters": []string{","},
		"script":     "hello {{ name }}!",
	})
	if err != nil {
		t.Fatalf("NewStringTransformComponent: %v", err)
	}
	state := canvas.NewCanvasState("run-pad", "task-pad")
	ctx := canvas.WithState(t.Context(), state)

	out, err := c.Invoke(ctx, nil, map[string]any{"name": "World"})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if got, want := out["result"], "hello World!"; got != want {
		t.Errorf("padded placeholder: got %q, want %q", got, want)
	}
}

// TestStringTransform_MergeValueKeepsDollarSyntax: a substituted value is data, so
// "$1" must survive instead of being expanded as a replacement group.
func TestStringTransform_MergeValueKeepsDollarSyntax(t *testing.T) {
	c, err := NewStringTransformComponent(map[string]any{
		"method":     "merge",
		"delimiters": []string{","},
		"script":     "price {{ amount }}",
	})
	if err != nil {
		t.Fatalf("NewStringTransformComponent: %v", err)
	}
	state := canvas.NewCanvasState("run-dollar", "task-dollar")
	ctx := canvas.WithState(t.Context(), state)

	out, err := c.Invoke(ctx, nil, map[string]any{"amount": "$1.00"})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if got, want := out["result"], "price $1.00"; got != want {
		t.Errorf("dollar value: got %q, want %q", got, want)
	}
}

// TestStringTransform_MergeDoesNotRescanSubstitutedValues: a value is data, so a
// value that itself looks like "{{ y }}" must survive verbatim instead of being
// resolved when a later placeholder is processed.
func TestStringTransform_MergeDoesNotRescanSubstitutedValues(t *testing.T) {
	c, err := NewStringTransformComponent(map[string]any{
		"method":     "merge",
		"delimiters": []string{","},
		"script":     "{{x}} and {{y}}",
	})
	if err != nil {
		t.Fatalf("NewStringTransformComponent: %v", err)
	}
	state := canvas.NewCanvasState("run-rescan", "task-rescan")
	ctx := canvas.WithState(t.Context(), state)

	out, err := c.Invoke(ctx, nil, map[string]any{"x": "{{ y }}", "y": "bar"})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if got, want := out["result"], "{{ y }} and bar"; got != want {
		t.Errorf("substituted value was rescanned: got %q, want %q", got, want)
	}
}

// TestStringTransform_MergeDoesNotRescanFirstPassValues: a value inserted by the
// runtime-ref pass (here the iteration alias) is data too, so the placeholder
// pass must not expand it a second time.
func TestStringTransform_MergeDoesNotRescanFirstPassValues(t *testing.T) {
	c, err := NewStringTransformComponent(map[string]any{
		"method":     "merge",
		"delimiters": []string{","},
		"script":     "{item} {{y}}",
	})
	if err != nil {
		t.Fatalf("NewStringTransformComponent: %v", err)
	}
	state := canvas.NewCanvasState("run-mixed", "task-mixed")
	state.Globals["__item__"] = "{{ y }}"
	ctx := canvas.WithState(t.Context(), state)

	out, err := c.Invoke(ctx, nil, map[string]any{"y": "bar"})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if got, want := out["result"], "{{ y }} bar"; got != want {
		t.Errorf("first-pass value was rescanned: got %q, want %q", got, want)
	}
}

// TestStringTransform_MergeUnsetRefDoesNotBlockOthers: a ref with no value,
// such as a webhook body field the caller left out, renders as "" and every
// other ref is still resolved, instead of the raw {{cpn@var}} text reaching
// the next node.
func TestStringTransform_MergeUnsetRefDoesNotBlockOthers(t *testing.T) {
	cases := []struct {
		name   string
		script string
		want   string
	}{
		{"one of two unset", "Name: {{begin@body.name}}, note: {{begin@body.note}}", "Name: Ada, note: "},
		{"only ref unset", "Note: {{begin@body.note}}", "Note: "},
		{"unset sys ref", "{{sys.missing}}-{{begin@body.name}}", "-Ada"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, err := NewStringTransformComponent(map[string]any{
				"method":     "merge",
				"delimiters": []string{","},
				"script":     tc.script,
			})
			if err != nil {
				t.Fatalf("NewStringTransformComponent: %v", err)
			}
			state := canvas.NewCanvasState("run-unset", "task-unset")
			state.Outputs["begin"] = map[string]any{"body": map[string]any{"name": "Ada"}}
			ctx := canvas.WithState(t.Context(), state)

			out, err := c.Invoke(ctx, nil, map[string]any{})
			if err != nil {
				t.Fatalf("Invoke: %v", err)
			}
			if got := out["result"]; got != tc.want {
				t.Errorf("merge %q: got %q, want %q", tc.script, got, tc.want)
			}
		})
	}
}

// TestStringTransform_MergeKeepsAliasTextOutsideIteration: with no iteration
// running, {item} and {index} are plain text, and they must not stop the real
// reference next to them from resolving.
func TestStringTransform_MergeKeepsAliasTextOutsideIteration(t *testing.T) {
	c, err := NewStringTransformComponent(map[string]any{
		"method":     "merge",
		"delimiters": []string{","},
		"script":     "{item}/{index} {{Agent:A@content}}",
	})
	if err != nil {
		t.Fatalf("NewStringTransformComponent: %v", err)
	}
	state := canvas.NewCanvasState("run-alias", "task-alias")
	state.Outputs["Agent:A"] = map[string]any{"content": "alpha"}
	ctx := canvas.WithState(t.Context(), state)

	out, err := c.Invoke(ctx, nil, map[string]any{})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if got, want := out["result"], "{item}/{index} alpha"; got != want {
		t.Errorf("merge outside an iteration: got %q, want %q", got, want)
	}
}

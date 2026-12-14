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
	goruntime "runtime"
	"sort"
	"strings"
	"testing"

	"ragflow/internal/agent/canvas"
)

// TestListOperations_Head: [1,2,3,4,5] op=head n=3 → [1,2,3], first=1, last=3.
func TestListOperations_Head(t *testing.T) {
	c, err := NewListOperationsComponent(map[string]any{
		"query":      "cpn_0@xs",
		"operations": "head",
		"n":          3,
	})
	if err != nil {
		t.Fatalf("NewListOperationsComponent: %v", err)
	}
	state := canvas.NewCanvasState("run-1", "task-1")
	state.Outputs["cpn_0"] = map[string]any{"xs": []any{1, 2, 3, 4, 5}}
	ctx := canvas.WithState(t.Context(), state)

	out, err := c.Invoke(ctx, nil, nil)
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	got, _ := out["result"].([]any)
	want := []any{1, 2, 3}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("result: got %v, want %v", got, want)
	}
	if got, want := out["first"], 1; got != want {
		t.Errorf("first: got %v, want %v", got, want)
	}
	if got, want := out["last"], 3; got != want {
		t.Errorf("last: got %v, want %v", got, want)
	}
}

// TestListOperations_TopNLegacyAlias pins the legacy DSL alias used by
// all.json: operations=topN should behave like head with n items so old
// imported workflows keep compiling and running unchanged.
func TestListOperations_TopNLegacyAlias(t *testing.T) {
	c, err := NewListOperationsComponent(map[string]any{
		"query":      "cpn_0@xs",
		"operations": "topN",
		"n":          2,
	})
	if err != nil {
		t.Fatalf("NewListOperationsComponent: %v", err)
	}
	state := canvas.NewCanvasState("run-topn", "task-topn")
	state.Outputs["cpn_0"] = map[string]any{"xs": []any{1, 2, 3, 4}}
	ctx := canvas.WithState(t.Context(), state)

	out, err := c.Invoke(ctx, nil, nil)
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	got, _ := out["result"].([]any)
	want := []any{1, 2}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("result: got %v, want %v", got, want)
	}
}

// TestListOperations_Filter: items ["foo", "bar", "foobar"], op=filter,
// operator="contains", value="bar" → ["bar", "foobar"].
func TestListOperations_Filter(t *testing.T) {
	c, _ := NewListOperationsComponent(map[string]any{
		"query":      "cpn_0@xs",
		"operations": "filter",
		"filter":     map[string]any{"operator": "contains", "value": "bar"},
	})
	state := canvas.NewCanvasState("run-2", "task-2")
	state.Outputs["cpn_0"] = map[string]any{"xs": []any{"foo", "bar", "foobar"}}
	ctx := canvas.WithState(t.Context(), state)

	out, err := c.Invoke(ctx, nil, nil)
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	got, _ := out["result"].([]any)
	want := []any{"bar", "foobar"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("filter: got %v, want %v", got, want)
	}
}

// TestListOperations_DropDuplicates: [{"k":1},{"k":1},{"k":2}] → [{"k":1},{"k":2}].
func TestListOperations_DropDuplicates(t *testing.T) {
	c, _ := NewListOperationsComponent(map[string]any{
		"query":      "cpn_0@xs",
		"operations": "drop_duplicates",
	})
	state := canvas.NewCanvasState("run-3", "task-3")
	state.Outputs["cpn_0"] = map[string]any{"xs": []any{
		map[string]any{"k": 1},
		map[string]any{"k": 1},
		map[string]any{"k": 2},
	}}
	ctx := canvas.WithState(t.Context(), state)

	out, err := c.Invoke(ctx, nil, nil)
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	got, _ := out["result"].([]any)
	if len(got) != 2 {
		t.Fatalf("expected 2 elements, got %d: %v", len(got), got)
	}
	if !reflect.DeepEqual(got[0], map[string]any{"k": 1}) {
		t.Errorf("got[0]: %v, want {k:1}", got[0])
	}
	if !reflect.DeepEqual(got[1], map[string]any{"k": 2}) {
		t.Errorf("got[1]: %v, want {k:2}", got[1])
	}
}

// TestListOperations_Tail: [1,2,3,4,5] op=tail n=2 → [4,5].
func TestListOperations_Tail(t *testing.T) {
	c, _ := NewListOperationsComponent(map[string]any{
		"query":      "cpn_0@xs",
		"operations": "tail",
		"n":          2,
	})
	state := canvas.NewCanvasState("run-4", "task-4")
	state.Outputs["cpn_0"] = map[string]any{"xs": []any{1, 2, 3, 4, 5}}
	ctx := canvas.WithState(t.Context(), state)

	out, err := c.Invoke(ctx, nil, nil)
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	got, _ := out["result"].([]any)
	want := []any{4, 5}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("tail: got %v, want %v", got, want)
	}
}

// TestListOperations_NthPositive: [a,b,c,d] n=3 → [c].
func TestListOperations_NthPositive(t *testing.T) {
	c, _ := NewListOperationsComponent(map[string]any{
		"query":      "cpn_0@xs",
		"operations": "nth",
		"n":          3,
	})
	state := canvas.NewCanvasState("run-5", "task-5")
	state.Outputs["cpn_0"] = map[string]any{"xs": []any{"a", "b", "c", "d"}}
	ctx := canvas.WithState(t.Context(), state)

	out, err := c.Invoke(ctx, nil, nil)
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	got, _ := out["result"].([]any)
	want := []any{"c"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("nth: got %v, want %v", got, want)
	}
}

// TestListOperations_SortDesc: numeric sort with sort_method=desc.
func TestListOperations_SortDesc(t *testing.T) {
	c, _ := NewListOperationsComponent(map[string]any{
		"query":       "cpn_0@xs",
		"operations":  "sort",
		"sort_method": "desc",
	})
	state := canvas.NewCanvasState("run-6", "task-6")
	state.Outputs["cpn_0"] = map[string]any{"xs": []any{3, 1, 4, 1, 5, 9, 2, 6}}
	ctx := canvas.WithState(t.Context(), state)

	out, err := c.Invoke(ctx, nil, nil)
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	got, _ := out["result"].([]any)
	sortedAsc := append([]any{}, got...)
	sort.Slice(sortedAsc, func(i, j int) bool {
		af, _ := sortedAsc[i].(int)
		bf, _ := sortedAsc[j].(int)
		return af < bf
	})
	// Reverse for desc
	for i, j := 0, len(sortedAsc)-1; i < j; i, j = i+1, j-1 {
		sortedAsc[i], sortedAsc[j] = sortedAsc[j], sortedAsc[i]
	}
	if !reflect.DeepEqual(got, sortedAsc) {
		t.Errorf("sort desc: got %v, want %v", got, sortedAsc)
	}
}

// TestListOperations_SortByFieldList: with sort_by="score" the sort
// key is the value of the "score" map key, not the full hashable
// tuple. desc + score picks the row with the highest score first
// regardless of id ordering. Empty sort_by falls back to the legacy
// hashableKey (alphabetically first key) so existing DSLs keep
// working.
func TestListOperations_SortByFieldList(t *testing.T) {
	state := canvas.NewCanvasState("run-sort-by", "task-sort-by")
	state.Outputs["cpn_0"] = map[string]any{
		"rows": []any{
			map[string]any{"id": 1, "score": 0.91, "title": "Alpha"},
			map[string]any{"id": 2, "score": 0.88, "title": "Beta"},
			map[string]any{"id": 3, "score": 0.76, "title": "Gamma"},
		},
	}
	ctx := canvas.WithState(t.Context(), state)

	// sort_by="score", desc → Alpha(0.91), Beta(0.88), Gamma(0.76)
	cSortDesc, err := NewListOperationsComponent(map[string]any{
		"query":       "cpn_0@rows",
		"operations":  "sort",
		"sort_method": "desc",
		"sort_by":     "score",
	})
	if err != nil {
		t.Fatalf("NewListOperationsComponent: %v", err)
	}
	out, err := cSortDesc.Invoke(ctx, nil, nil)
	if err != nil {
		t.Fatalf("Invoke sort_by=score desc: %v", err)
	}
	got, _ := out["result"].([]any)
	wantOrder := []any{
		map[string]any{"id": 1, "score": 0.91, "title": "Alpha"},
		map[string]any{"id": 2, "score": 0.88, "title": "Beta"},
		map[string]any{"id": 3, "score": 0.76, "title": "Gamma"},
	}
	if !reflect.DeepEqual(got, wantOrder) {
		t.Errorf("sort_by=score desc: got %v, want %v", got, wantOrder)
	}

	// sort_by="" — falls back to hashableKey (alphabetically first
	// field = id). desc → Gamma(id:3), Beta(id:2), Alpha(id:1).
	cLegacy, err := NewListOperationsComponent(map[string]any{
		"query":       "cpn_0@rows",
		"operations":  "sort",
		"sort_method": "desc",
		"sort_by":     "",
	})
	if err != nil {
		t.Fatalf("NewListOperationsComponent (legacy): %v", err)
	}
	out, err = cLegacy.Invoke(ctx, nil, nil)
	if err != nil {
		t.Fatalf("Invoke sort_by=\"\" desc: %v", err)
	}
	got, _ = out["result"].([]any)
	wantLegacy := []any{
		map[string]any{"id": 3, "score": 0.76, "title": "Gamma"},
		map[string]any{"id": 2, "score": 0.88, "title": "Beta"},
		map[string]any{"id": 1, "score": 0.91, "title": "Alpha"},
	}
	if !reflect.DeepEqual(got, wantLegacy) {
		t.Errorf("sort_by=\"\" desc: got %v, want %v", got, wantLegacy)
	}

	// sort_by="score,title" — primary score, tiebreak title.
	cTiebreak, err := NewListOperationsComponent(map[string]any{
		"query":       "cpn_0@rows",
		"operations":  "sort",
		"sort_method": "asc",
		"sort_by":     "score,title",
	})
	if err != nil {
		t.Fatalf("NewListOperationsComponent (tiebreak): %v", err)
	}
	out, err = cTiebreak.Invoke(ctx, nil, nil)
	if err != nil {
		t.Fatalf("Invoke sort_by=score,title asc: %v", err)
	}
	got, _ = out["result"].([]any)
	wantTiebreak := []any{
		map[string]any{"id": 3, "score": 0.76, "title": "Gamma"},
		map[string]any{"id": 2, "score": 0.88, "title": "Beta"},
		map[string]any{"id": 1, "score": 0.91, "title": "Alpha"},
	}
	if !reflect.DeepEqual(got, wantTiebreak) {
		t.Errorf("sort_by=score,title asc: got %v, want %v", got, wantTiebreak)
	}
}

// TestListOperations_NotAList: returns a clear error.
func TestListOperations_NotAList(t *testing.T) {
	c, _ := NewListOperationsComponent(map[string]any{
		"query":      "cpn_0@x",
		"operations": "head",
		"n":          1,
	})
	state := canvas.NewCanvasState("run-7", "task-7")
	state.Outputs["cpn_0"] = map[string]any{"x": "not-a-list"}
	ctx := canvas.WithState(t.Context(), state)

	_, err := c.Invoke(ctx, nil, nil)
	if err == nil {
		t.Fatal("expected error for non-list input, got nil")
	}
}

// TestListOperations_ParamCheck: empty query rejected.
func TestListOperations_ParamCheck(t *testing.T) {
	_, err := NewListOperationsComponent(map[string]any{
		"query":      "",
		"operations": "head",
	})
	if err == nil {
		t.Fatal("expected error for empty query, got nil")
	}
}

// TestListOperations_Registered: factory lookup.
func TestListOperations_Registered(t *testing.T) {
	c, err := New("ListOperations", map[string]any{
		"query":      "sys.x",
		"operations": "head",
		"n":          1,
	})
	if err != nil {
		t.Fatalf("registry lookup: %v", err)
	}
	if c.Name() != "ListOperations" {
		t.Errorf("Name()=%q, want ListOperations", c.Name())
	}
}

// TestListOperations_StrictMode_ReturnsError pins Change #2 (panic →
// recoverable error). Strict mode with n=0 must surface a *listOpPanic
// error from Invoke() (not a goroutine-level panic). The Python
// reference raises ValueError, which the canvas framework catches.
func TestListOperations_StrictMode_ReturnsError(t *testing.T) {
	c, err := NewListOperationsComponent(map[string]any{
		"query":      "cpn_0@xs",
		"operations": "nth",
		"n":          0,
		"strict":     true,
	})
	if err != nil {
		t.Fatalf("NewListOperationsComponent: %v", err)
	}
	state := canvas.NewCanvasState("run-strict", "task-strict")
	state.Outputs["cpn_0"] = map[string]any{"xs": []any{1, 2, 3}}
	ctx := canvas.WithState(t.Context(), state)

	_, err = c.Invoke(ctx, nil, nil)
	if err == nil {
		t.Fatal("expected error from strict-mode nth with n=0, got nil")
	}
	if !strings.Contains(err.Error(), "strict mode") {
		t.Errorf("error %q should mention 'strict mode'", err)
	}
}

// TestListOperations_StrictStringCoercion pins Change #3: passing
// "strict" as a string ("true"/"1"/"yes"/"on") must be coerced to a
// true bool, matching Python's _is_strict accept-list.
func TestListOperations_StrictStringCoercion(t *testing.T) {
	for _, v := range []string{"true", "TRUE", "True", "1", "yes", "on"} {
		c, err := NewListOperationsComponent(map[string]any{
			"query":      "cpn_0@xs",
			"operations": "nth",
			"n":          0,
			"strict":     v,
		})
		if err != nil {
			t.Fatalf("[strict=%q] NewListOperationsComponent: %v", v, err)
		}
		state := canvas.NewCanvasState("run-str-"+v, "task-str-"+v)
		state.Outputs["cpn_0"] = map[string]any{"xs": []any{1, 2, 3}}
		ctx := canvas.WithState(t.Context(), state)

		_, err = c.Invoke(ctx, nil, nil)
		if err == nil {
			t.Errorf("[strict=%q] expected error from strict-mode nth with n=0, got nil", v)
		}
	}
}

// TestListOperations_StrictFalseStringsIgnored pins the negative case
// for Change #3: strings other than the accept-list must coerce to
// false (no strict-mode error).
func TestListOperations_StrictFalseStringsIgnored(t *testing.T) {
	for _, v := range []string{"false", "FALSE", "0", "no", "off", "random"} {
		c, err := NewListOperationsComponent(map[string]any{
			"query":      "cpn_0@xs",
			"operations": "nth",
			"n":          99, // out-of-range, but non-strict → empty
			"strict":     v,
		})
		if err != nil {
			t.Fatalf("[strict=%q] NewListOperationsComponent: %v", v, err)
		}
		state := canvas.NewCanvasState("run-strf-"+v, "task-strf-"+v)
		state.Outputs["cpn_0"] = map[string]any{"xs": []any{1, 2, 3}}
		ctx := canvas.WithState(t.Context(), state)

		out, err := c.Invoke(ctx, nil, nil)
		if err != nil {
			t.Errorf("[strict=%q] expected non-error (coerced to false), got %v", v, err)
		}
		got, _ := out["result"].([]any)
		if len(got) != 0 {
			t.Errorf("[strict=%q] expected empty result, got %v", v, got)
		}
	}
}

// TestListOperations_FilterEqBool pins Change #5: normValue must render
// Go's bool as Python's str(bool) ("True"/"False") so filter `=` matches
// the Python DSL
func TestListOperations_FilterEqBool(t *testing.T) {
	c, err := NewListOperationsComponent(map[string]any{
		"query":      "cpn_0@xs",
		"operations": "filter",
		"filter":     map[string]any{"operator": "=", "value": "True"},
	})
	if err != nil {
		t.Fatalf("NewListOperationsComponent: %v", err)
	}
	state := canvas.NewCanvasState("run-feq", "task-feq")
	state.Outputs["cpn_0"] = map[string]any{"xs": []any{true, false, true, "True"}}
	ctx := canvas.WithState(t.Context(), state)

	out, err := c.Invoke(ctx, nil, nil)
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	got, _ := out["result"].([]any)
	// Both true values plus the "True" string should match.
	if len(got) != 3 {
		t.Errorf("expected 3 matches (true, true, 'True'), got %d: %v", len(got), got)
	}
}

// TestListOperations_FilterEqLargeNumber: JSON numbers decode as float64, and
// a filter value typed as "1234567" must match the number 1234567. %v renders
// it as 1.234567e+06.
func TestListOperations_FilterEqLargeNumber(t *testing.T) {
	c, err := NewListOperationsComponent(map[string]any{
		"query":      "cpn_0@xs",
		"operations": "filter",
		"filter":     map[string]any{"operator": "=", "value": "1234567"},
	})
	if err != nil {
		t.Fatalf("NewListOperationsComponent: %v", err)
	}
	state := canvas.NewCanvasState("run-fnum", "task-fnum")
	state.Outputs["cpn_0"] = map[string]any{"xs": []any{float64(1234567), float64(7654321), "1234567", 2.5}}
	ctx := canvas.WithState(t.Context(), state)

	out, err := c.Invoke(ctx, nil, nil)
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	got, _ := out["result"].([]any)
	if len(got) != 2 {
		t.Errorf("expected 2 matches (1234567 and \"1234567\"), got %d: %v", len(got), got)
	}
}

// TestListOperations_FilterEqExponentNumber: a numeric item must still match
// an equality filter configured in exponent notation (how %v used to print
// 1234567), and ≠ must exclude it. A string item keeps text comparison.
func TestListOperations_FilterEqExponentNumber(t *testing.T) {
	for _, tc := range []struct {
		op   string
		want []any
	}{
		{"=", []any{float64(1234567)}},
		{"≠", []any{float64(7654321), "1234567"}},
	} {
		c, err := NewListOperationsComponent(map[string]any{
			"query":      "cpn_0@xs",
			"operations": "filter",
			"filter":     map[string]any{"operator": tc.op, "value": "1.234567e+06"},
		})
		if err != nil {
			t.Fatalf("NewListOperationsComponent: %v", err)
		}
		state := canvas.NewCanvasState("run-fexp", "task-fexp")
		state.Outputs["cpn_0"] = map[string]any{"xs": []any{float64(1234567), float64(7654321), "1234567"}}
		ctx := canvas.WithState(t.Context(), state)

		out, err := c.Invoke(ctx, nil, nil)
		if err != nil {
			t.Fatalf("op %q: Invoke: %v", tc.op, err)
		}
		if got := out["result"]; !reflect.DeepEqual(got, tc.want) {
			t.Errorf("op %q: got %v, want %v", tc.op, got, tc.want)
		}
	}
}

// TestListOperations_FilterEqAdjacentIDs: equality on numeric items is exact.
// 9007199254740993 rounds to 9007199254740992 as a float64.
func TestListOperations_FilterEqAdjacentIDs(t *testing.T) {
	items := []any{float64(9007199254740992), json.Number("9007199254740993")}
	for _, tc := range []struct {
		op    string
		value string
		want  []any
	}{
		{"=", "9007199254740993", []any{json.Number("9007199254740993")}},
		{"=", "9007199254740992", []any{float64(9007199254740992)}},
		{"=", "9.007199254740992e+15", []any{float64(9007199254740992)}},
		{"≠", "9007199254740993", []any{float64(9007199254740992)}},
	} {
		c, err := NewListOperationsComponent(map[string]any{
			"query":      "begin_0@ids",
			"operations": "filter",
			"filter":     map[string]any{"operator": tc.op, "value": tc.value},
		})
		if err != nil {
			t.Fatalf("NewListOperationsComponent: %v", err)
		}
		state := canvas.NewCanvasState("run-fids", "task-fids")
		state.Outputs["begin_0"] = map[string]any{"ids": items}
		ctx := canvas.WithState(t.Context(), state)

		out, err := c.Invoke(ctx, nil, nil)
		if err != nil {
			t.Fatalf("%s %s: Invoke: %v", tc.op, tc.value, err)
		}
		if got := out["result"]; !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s %s: got %v, want %v", tc.op, tc.value, got, tc.want)
		}
	}
}

// TestListOperations_FilterEqDecimalFloat: a float item equals the decimal
// filter value it prints as. float64(0.1) is not exactly 1/10, but it must
// still match "0.1".
func TestListOperations_FilterEqDecimalFloat(t *testing.T) {
	for _, tc := range []struct {
		op   string
		want []any
	}{
		{"=", []any{0.1}},
		{"≠", []any{0.2, "0.10"}},
	} {
		c, err := NewListOperationsComponent(map[string]any{
			"query":      "cpn_0@xs",
			"operations": "filter",
			"filter":     map[string]any{"operator": tc.op, "value": "0.1"},
		})
		if err != nil {
			t.Fatalf("NewListOperationsComponent: %v", err)
		}
		state := canvas.NewCanvasState("run-fdec", "task-fdec")
		state.Outputs["cpn_0"] = map[string]any{"xs": []any{0.1, 0.2, "0.10"}}
		ctx := canvas.WithState(t.Context(), state)

		out, err := c.Invoke(ctx, nil, nil)
		if err != nil {
			t.Fatalf("op %q: Invoke: %v", tc.op, err)
		}
		if got := out["result"]; !reflect.DeepEqual(got, tc.want) {
			t.Errorf("op %q: got %v, want %v", tc.op, got, tc.want)
		}
	}
}

// TestListOperations_FilterEqIntegralFloatIDs: an integer that arrives as an
// exact float64 (2^53, 2^60) matches only its own digits. Its shortest
// decimal 1.152921504606847e+18 is 24 more than 2^60 and must not match.
func TestListOperations_FilterEqIntegralFloatIDs(t *testing.T) {
	p53, p60 := float64(1<<53), float64(1<<60)
	for _, tc := range []struct {
		op, value string
		want      []any
	}{
		{"=", "1152921504606846976", []any{p60}},
		{"=", "1152921504606847000", []any{}},
		{"=", "1.152921504606847e+18", []any{}},
		{"≠", "1152921504606846976", []any{p53}},
		{"≠", "1152921504606847000", []any{p53, p60}},
		{"=", "9007199254740992", []any{p53}},
		{"=", "9.007199254740992e+15", []any{p53}},
	} {
		c, err := NewListOperationsComponent(map[string]any{
			"query":      "begin_0@ids",
			"operations": "filter",
			"filter":     map[string]any{"operator": tc.op, "value": tc.value},
		})
		if err != nil {
			t.Fatalf("NewListOperationsComponent: %v", err)
		}
		state := canvas.NewCanvasState("run-fint", "task-fint")
		state.Outputs["begin_0"] = map[string]any{"ids": []any{p53, p60}}
		ctx := canvas.WithState(t.Context(), state)

		out, err := c.Invoke(ctx, nil, nil)
		if err != nil {
			t.Fatalf("%s %s: Invoke: %v", tc.op, tc.value, err)
		}
		if got := out["result"]; !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s %s: got %v, want %v", tc.op, tc.value, got, tc.want)
		}
	}
}

// TestListOperations_FilterEqHugeExponentTarget: a filter value with a huge
// exponent is not expanded into a giant rational for every item. It matches
// nothing, as text equality did before.
func TestListOperations_FilterEqHugeExponentTarget(t *testing.T) {
	items := make([]any, 200)
	for i := range items {
		items[i] = float64(i)
	}
	c, err := NewListOperationsComponent(map[string]any{
		"query":      "cpn_0@xs",
		"operations": "filter",
		"filter":     map[string]any{"operator": "=", "value": "1e1000000"},
	})
	if err != nil {
		t.Fatalf("NewListOperationsComponent: %v", err)
	}
	state := canvas.NewCanvasState("run-fhuge", "task-fhuge")
	state.Outputs["cpn_0"] = map[string]any{"xs": items}
	ctx := canvas.WithState(t.Context(), state)

	var before, after goruntime.MemStats
	goruntime.ReadMemStats(&before)
	out, err := c.Invoke(ctx, nil, nil)
	goruntime.ReadMemStats(&after)
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if got := out["result"]; !reflect.DeepEqual(got, []any{}) {
		t.Errorf("got %v, want no matches", got)
	}
	if alloc := after.TotalAlloc - before.TotalAlloc; alloc > 16<<20 {
		t.Errorf("filter allocated %d bytes for a huge-exponent target", alloc)
	}
}

// TestNumericFilterEquality_EdgeValues runs the filter equality used by
// ListOperations and DataOperations over the number shapes from review:
// fractional floats, integral floats beyond 2^53, json.Number IDs, exponent
// spellings, huge exponents and non-numbers.
func TestNumericFilterEquality_EdgeValues(t *testing.T) {
	p53, p60, p70 := float64(1<<53), float64(1<<60), math.Ldexp(1, 70)
	for _, tc := range []struct {
		raw    any
		target string
		want   bool
	}{
		{0.1, "0.1", true},
		{0.1, "0.10", true},
		{0.1, "1e-1", true},
		{0.1, "0.1000000000000000055511151231257827", false},
		{0.2, "0.1", false},
		{float32(0.1), "0.1", true},
		{float64(1234567), "1234567", true},
		{float64(1234567), "1.234567e+06", true},
		{float64(1234567), "1234568", false},
		{p53, "9007199254740992", true},
		{p53, "9.007199254740992e+15", true},
		{p53, "9007199254740993", false},
		{p60, "1152921504606846976", true},
		{p60, "1152921504606847000", false},
		{p60, "1.152921504606847e+18", false},
		{p70, "1180591620717411303424", true},
		{p70, "1.1805916207174113e+21", false},
		{json.Number("9007199254740993"), "9007199254740993", true},
		{json.Number("9007199254740993"), "9007199254740992", false},
		{json.Number("11099848653006015581"), "11099848653006015581", true},
		{json.Number("11099848653006015581"), "11099848653006015580", false},
		{json.Number("0.1"), "0.1", true},
		{int64(1 << 60), "1152921504606846976", true},
		{int64(1 << 60), "1152921504606846977", false},
		{7, "7.0", true},
		{float64(0), "-0", true},
		{float64(5), "1e10000", false},
		{float64(5), "1e-10000", false},
		{json.Number("1e10000"), "1e10000", true},
		{float64(5), "5 ", false},
		{float64(5), "0x5", false},
		{float64(5), "abc", false},
		{"1234567", "1.234567e+06", false},
		{"0.10", "0.1", false},
		{true, "True", true},
	} {
		got := newFilterTarget(tc.target).equal(tc.raw)
		if got != tc.want {
			t.Errorf("%T(%v) = %q: got %v, want %v", tc.raw, tc.raw, tc.target, got, tc.want)
		}
	}
}

// TestListOperations_UnknownOp_ReturnsError pins Change #1: the
// defensive default: branch in Invoke() must surface an explicit
// error for any operation name that bypasses the allowlist. We
// construct the struct directly (same package) to skip Check().
func TestListOperations_UnknownOp_ReturnsError(t *testing.T) {
	c := &ListOperationsComponent{
		name: "ListOperations",
		param: listOperationsParam{
			Query:      "cpn_0@xs",
			Operations: "bogus",
			N:          1,
		},
	}
	state := canvas.NewCanvasState("run-bogus", "task-bogus")
	state.Outputs["cpn_0"] = map[string]any{"xs": []any{1, 2, 3}}
	ctx := canvas.WithState(t.Context(), state)

	_, err := c.Invoke(ctx, nil, nil)
	if err == nil {
		t.Fatal("expected error for unknown operation, got nil")
	}
	if !strings.Contains(err.Error(), "unsupported operation") {
		t.Errorf("error %q should mention 'unsupported operation'", err)
	}
	if !strings.Contains(err.Error(), "bogus") {
		t.Errorf("error %q should mention the bad op name 'bogus'", err)
	}
}

// TestListOperations_InputsDocMatchesAllowlist pins Change #6: the
// Inputs() docstring must not claim support for operations that are
// not in the Check() allowlist (slice/shuffle/take/reverse/deduplicate).
// A bug here misleads the editor dropdown and the agent developer.
func TestListOperations_InputsDocMatchesAllowlist(t *testing.T) {
	c, err := NewListOperationsComponent(map[string]any{
		"query": "cpn_0@xs",
	})
	if err != nil {
		t.Fatalf("NewListOperationsComponent: %v", err)
	}
	doc := c.Inputs()
	for _, banned := range []string{"slice", "shuffle", "reverse"} {
		if strings.Contains(doc["operations"], banned) {
			t.Errorf("Inputs()[operations] doc must not mention %q (not in allowlist): %q", banned, doc["operations"])
		}
	}
	// The doc must mention the six operations that are actually supported.
	for _, op := range []string{"nth", "head", "tail", "filter", "sort", "drop_duplicates"} {
		if !strings.Contains(doc["operations"], op) {
			t.Errorf("Inputs()[operations] doc must mention %q: %q", op, doc["operations"])
		}
	}
}

// TestListOperations_MissingInputOperatesOnEmptyList pins the fix for
// "ListOperations errors when no variable is passed in": when the query
// variable resolves to nil (the referenced upstream node never ran, e.g.
// it was routed around by a conditional branch), the component must
// operate on an empty list instead of failing the whole canvas run.
func TestListOperations_MissingInputOperatesOnEmptyList(t *testing.T) {
	for _, op := range []string{"nth", "head", "tail", "filter", "sort", "drop_duplicates"} {
		c, err := NewListOperationsComponent(map[string]any{
			"query":      "cpn_never_ran@result",
			"operations": op,
			"n":          1,
		})
		if err != nil {
			t.Fatalf("op %s: NewListOperationsComponent: %v", op, err)
		}
		state := canvas.NewCanvasState("run-1", "task-1")
		ctx := canvas.WithState(t.Context(), state)

		out, err := c.Invoke(ctx, nil, nil)
		if err != nil {
			t.Fatalf("op %s: Invoke: %v", op, err)
		}
		got, ok := out["result"].([]any)
		if !ok || got == nil {
			t.Fatalf("op %s: result should be a non-nil empty list, got %#v", op, out["result"])
		}
		if len(got) != 0 {
			t.Errorf("op %s: result should be empty, got %v", op, got)
		}
		if out["first"] != nil || out["last"] != nil {
			t.Errorf("op %s: first/last should be nil for empty result, got %v/%v", op, out["first"], out["last"])
		}
	}
}

// TestListOperations_TypedNilSliceInputOperatesOnEmptyList pins the second
// nil form: a typed nil []any written into state (e.g. an upstream
// component's never-appended `var out []any`) satisfies the []any assertion
// and bypasses the unset-variable branch. Invoke must normalize it to the
// same non-nil empty list and keep first/last nil.
func TestListOperations_TypedNilSliceInputOperatesOnEmptyList(t *testing.T) {
	for _, op := range []string{"nth", "head", "tail", "filter", "sort", "drop_duplicates"} {
		c, err := NewListOperationsComponent(map[string]any{
			"query":      "cpn_nil@xs",
			"operations": op,
			"n":          1,
		})
		if err != nil {
			t.Fatalf("op %s: NewListOperationsComponent: %v", op, err)
		}
		state := canvas.NewCanvasState("run-tnil", "task-tnil")
		state.Outputs["cpn_nil"] = map[string]any{"xs": []any(nil)}
		ctx := canvas.WithState(t.Context(), state)

		out, err := c.Invoke(ctx, nil, nil)
		if err != nil {
			t.Fatalf("op %s: Invoke: %v", op, err)
		}
		got, ok := out["result"].([]any)
		if !ok || got == nil {
			t.Fatalf("op %s: result should be a non-nil empty list, got %#v", op, out["result"])
		}
		if len(got) != 0 {
			t.Errorf("op %s: result should be empty, got %v", op, got)
		}
		if out["first"] != nil || out["last"] != nil {
			t.Errorf("op %s: first/last should be nil for empty result, got %v/%v", op, out["first"], out["last"])
		}
	}
}

// TestListOperations_NonListInputStillErrors: a non-nil, non-list value is
// a real misconfiguration and must keep failing loudly (#11364 contract).
func TestListOperations_NonListInputStillErrors(t *testing.T) {
	c, err := NewListOperationsComponent(map[string]any{
		"query":      "cpn_0@xs",
		"operations": "head",
		"n":          1,
	})
	if err != nil {
		t.Fatalf("NewListOperationsComponent: %v", err)
	}
	state := canvas.NewCanvasState("run-1", "task-1")
	state.Outputs["cpn_0"] = map[string]any{"xs": "not-a-list"}
	ctx := canvas.WithState(t.Context(), state)

	_, err = c.Invoke(ctx, nil, nil)
	if err == nil {
		t.Fatal("expected error for non-list input")
	}
	if !strings.Contains(err.Error(), "input is not a list") {
		t.Fatalf("unexpected error: %v", err)
	}
}

// TestListOperations_RestoredNumericSort keeps numeric order after checkpoints.
func TestListOperations_RestoredNumericSort(t *testing.T) {
	const id = json.Number("11099848653006015581")
	for _, desc := range []bool{false, true} {
		var state canvas.CanvasState
		if err := json.Unmarshal([]byte(`{"outputs":{"source":{"xs":[2,11099848653006015581]}}}`), &state); err != nil {
			t.Fatal(err)
		}
		order := "asc"
		want := []any{float64(2), id}
		if desc {
			order = "desc"
			want = []any{id, float64(2)}
		}
		c, err := NewListOperationsComponent(map[string]any{"query": "source@xs", "operations": "sort", "sort_method": order})
		if err != nil {
			t.Fatal(err)
		}
		out, err := c.Invoke(canvas.WithState(t.Context(), &state), nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(out["result"], want) {
			t.Fatalf("%s sorted=%#v, want %#v", order, out["result"], want)
		}
	}
}

// TestListOperations_AdjacentLargeIDsSort keeps distinctions above 2^53.
func TestListOperations_AdjacentLargeIDsSort(t *testing.T) {
	for _, desc := range []bool{false, true} {
		var state canvas.CanvasState
		if err := json.Unmarshal([]byte(`{"outputs":{"source":{"xs":[9007199254740993,9007199254740992]}}}`), &state); err != nil {
			t.Fatal(err)
		}
		order := "asc"
		want := []any{json.Number("9007199254740992"), json.Number("9007199254740993")}
		if desc {
			order = "desc"
			want[0], want[1] = want[1], want[0]
		}
		c, err := NewListOperationsComponent(map[string]any{"query": "source@xs", "operations": "sort", "sort_method": order})
		if err != nil {
			t.Fatal(err)
		}
		out, err := c.Invoke(canvas.WithState(t.Context(), &state), nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(out["result"], want) {
			t.Fatalf("%s sorted=%#v, want %#v", order, out["result"], want)
		}
	}
}

// TestListOperations_RestoredMixedNumberSort covers signed IDs and stable keys.
func TestListOperations_RestoredMixedNumberSort(t *testing.T) {
	var state canvas.CanvasState
	if err := json.Unmarshal([]byte(`{"outputs":{"source":{"xs":[9007199254740993,-9007199254740992,2.5,9007199254740992,-9007199254740993,2],"rows":[{"id":"a","score":9007199254740993},{"id":"b","score":2.5},{"id":"c","score":9007199254740993},{"id":"d","score":9007199254740992}]}}}`), &state); err != nil {
		t.Fatal(err)
	}
	ctx := canvas.WithState(t.Context(), &state)
	c, err := NewListOperationsComponent(map[string]any{"query": "source@xs", "operations": "sort", "sort_method": "asc"})
	if err != nil {
		t.Fatal(err)
	}
	out, err := c.Invoke(ctx, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := []any{json.Number("-9007199254740993"), json.Number("-9007199254740992"), float64(2), float64(2.5), json.Number("9007199254740992"), json.Number("9007199254740993")}
	if !reflect.DeepEqual(out["result"], want) {
		t.Fatalf("mixed sort = %#v, want %#v", out["result"], want)
	}
	c, err = NewListOperationsComponent(map[string]any{"query": "source@rows", "operations": "sort", "sort_method": "asc", "sort_by": "score"})
	if err != nil {
		t.Fatal(err)
	}
	out, err = c.Invoke(ctx, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	rows := out["result"].([]any)
	for i, wantID := range []string{"b", "d", "a", "c"} {
		if got := rows[i].(map[string]any)["id"]; got != wantID {
			t.Fatalf("sorted row %d = %v, want %s", i, got, wantID)
		}
	}
}

// TestListOperations_MixedNativeNumberOrder keeps comparison equivalence transitive.
func TestListOperations_MixedNativeNumberOrder(t *testing.T) {
	a := int64(9007199254740993)
	b := float64(9007199254740992)
	c := json.Number("9007199254740993")
	if lessScalar(a, b) || lessScalar(b, a) {
		t.Fatal("ordinary comparison changed")
	}
	if !lessScalar(a, c) || !lessScalar(b, c) || lessScalar(c, a) || lessScalar(c, b) {
		t.Fatal("precise comparisons do not consistently order equivalent ordinary values")
	}
}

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
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"
	"testing"

	"ragflow/internal/agent/canvas"
)

// modelOperand is one operand kind with its expected forms, written out by
// hand from the model in compare_values.go (not computed by the helpers
// under test).
type modelOperand struct {
	name    string
	value   any
	field   string // normValue: field text, literal non-string filter value
	ref     string // template text of a whole reference
	sw      string // switchText
	num     string // exact value as a big.Rat string; "" when not a number
	isNum   bool   // a number type (not a string)
	isStr   bool
	isList  bool
	notNull bool
}

func modelOperands() []modelOperand {
	p53, p60, p70 := float64(1<<53), float64(1<<60), math.Ldexp(1, 70)
	str := func(name, s, num string) modelOperand {
		return modelOperand{name: name, value: s, field: s, ref: s, sw: s, num: num, isStr: true, notNull: true}
	}
	number := func(name string, v any, text, num string) modelOperand {
		return modelOperand{name: name, value: v, field: text, ref: text, sw: text, num: num, isNum: true, notNull: true}
	}
	return []modelOperand{
		str("abc", "abc", ""),
		str("ABC", "ABC", ""),
		str(`"1234567"`, "1234567", "1234567"),
		str(`"1.234567e+06"`, "1.234567e+06", "1234567"),
		str(`"0.1"`, "0.1", "1/10"),
		str(`"true"`, "true", ""),
		str(`"2^60 digits"`, "1152921504606846976", "1152921504606846976"),
		str(`"2^60 rounded"`, "1152921504606847000", "1152921504606847000"),
		str(`"1e10000"`, "1e10000", ""),
		str(`"01"`, "01", ""),
		str(`"-0"`, "-0", "0"),
		number("0.1", 0.1, "0.1", "1/10"),
		number("float32 0.1", float32(0.1), "0.1", "1/10"),
		number("1234567", float64(1234567), "1234567", "1234567"),
		number("2^53", p53, "9007199254740992", "9007199254740992"),
		number("2^60", p60, "1152921504606846976", "1152921504606846976"),
		number("2^70", p70, "1.1805916207174113e+21", "1180591620717411303424"),
		number("-0", math.Copysign(0, -1), "-0", "0"),
		number("0", float64(0), "0", "0"),
		number("int64 7", int64(7), "7", "7"),
		number("int32 0", int32(0), "0", "0"),
		number("json 2^53+1", json.Number("9007199254740993"), "9007199254740993", "9007199254740993"),
		number("json 2^53", json.Number("9007199254740992"), "9007199254740992", "9007199254740992"),
		{name: "true", value: true, field: "True", ref: "true", sw: "true", notNull: true},
		{name: "false", value: false, field: "False", ref: "false", sw: "false", notNull: true},
		{name: "list", value: []any{"a", "b"}, field: "[a b]", ref: "[a b]", sw: "[a b]", isList: true, notNull: true},
		{name: "nil", value: nil},
	}
}

func modelRat(s string) *big.Rat {
	r, ok := new(big.Rat).SetString(s)
	if !ok {
		panic("bad rat " + s)
	}
	return r
}

// modelFloat is the legacy float64 of an operand's text (numbers and strings
// only), as strconv.ParseFloat reads it.
func modelFloat(o modelOperand, text string) (float64, bool) {
	if !(o.isNum || o.isStr) {
		return 0, false
	}
	f, err := strconv.ParseFloat(text, 64)
	if err != nil || math.IsInf(f, 0) || math.IsNaN(f) {
		return 0, false
	}
	return f, true
}

// modelFilter is the expected result of a filter operator for field f and a
// target with the given text and exact value.
func modelFilter(f modelOperand, op, targetText, targetNum string) bool {
	switch op {
	case "=", "≠", "!=":
		eq := f.field == targetText
		if f.isNum && targetNum != "" {
			eq = modelRat(f.num).Cmp(modelRat(targetNum)) == 0
		}
		return eq == (op == "=")
	case "contains":
		return strings.Contains(f.field, targetText)
	case "start with":
		return strings.HasPrefix(f.field, targetText)
	case "end with":
		return strings.HasSuffix(f.field, targetText)
	}
	panic(op)
}

// filterTargetForms returns the expected text and exact value of target t
// given literally or as a whole reference.
func filterTargetForms(t modelOperand, ref bool) (string, string) {
	switch {
	case ref && !t.isList:
		return t.ref, t.num
	case t.isStr:
		return t.value.(string), t.num
	default:
		return t.field, t.num
	}
}

// TestCompareModel_Filters runs every field kind against every target kind,
// operator and source through ListOperations.Invoke and
// DataOperations.Invoke, and checks the result against the model.
func TestCompareModel_Filters(t *testing.T) {
	operands := modelOperands()
	failures := 0
	report := func(format string, args ...any) {
		failures++
		if failures <= 40 {
			t.Errorf(format, args...)
		}
	}
	for _, f := range operands {
		for _, tg := range operands {
			// ListOperations: the filter value is a literal string.
			if tg.isStr {
				for _, op := range []string{"=", "≠", "contains", "start with", "end with"} {
					text, num := filterTargetForms(tg, false)
					want := modelFilter(f, op, text, num)
					c, err := NewListOperationsComponent(map[string]any{
						"query":      "begin_0@xs",
						"operations": "filter",
						"filter":     map[string]any{"operator": op, "value": tg.value},
					})
					if err != nil {
						t.Fatalf("NewListOperationsComponent: %v", err)
					}
					state := canvas.NewCanvasState("run-model-l", "task-model-l")
					state.Outputs["begin_0"] = map[string]any{"xs": []any{f.value}}
					out, err := c.Invoke(canvas.WithState(t.Context(), state), nil, nil)
					if err != nil {
						t.Fatalf("ListOperations Invoke: %v", err)
					}
					got := len(out["result"].([]any)) == 1
					if got != want {
						report("ListOperations item %s %s literal %s: got %v, want %v", f.name, op, tg.name, got, want)
					}
				}
			}
			// DataOperations: literal rule value, and a whole reference.
			for _, ref := range []bool{false, true} {
				if !tg.notNull {
					continue // a nil rule value is rejected as incomplete; nil cannot be referenced
				}
				for _, op := range []string{"=", "≠", "!=", "contains", "start with", "end with"} {
					text, num := filterTargetForms(tg, ref)
					want := modelFilter(f, op, text, num)
					value := tg.value
					if ref {
						value = "{{begin_0@target}}"
					}
					c, err := NewDataOperationsComponent(map[string]any{
						"query":         []string{"begin_0@rows"},
						"operations":    "filter_values",
						"filter_values": []map[string]any{{"key": "f", "operator": op, "value": value}},
					})
					if err != nil {
						t.Fatalf("NewDataOperationsComponent(%s %s %v): %v", f.name, op, value, err)
					}
					state := canvas.NewCanvasState("run-model-d", "task-model-d")
					state.Outputs["begin_0"] = map[string]any{
						"target": tg.value,
						"rows":   []any{map[string]any{"f": f.value}},
					}
					out, err := c.Invoke(canvas.WithState(t.Context(), state), nil, nil)
					if err != nil {
						t.Fatalf("DataOperations Invoke: %v", err)
					}
					got := len(out["result"].([]any)) == 1
					if got != want {
						report("DataOperations field %s %s %s %s: got %v, want %v", f.name, op, map[bool]string{false: "literal", true: "reference"}[ref], tg.name, got, want)
					}
				}
			}
		}
	}
	if failures > 40 {
		t.Errorf("%d failures in total", failures)
	}
}

// TestCompareModel_Switch runs every left kind (literal string or whole
// reference) against every right kind and operator through Switch.Invoke and
// checks the selected branch against the model.
func TestCompareModel_Switch(t *testing.T) {
	operands := modelOperands()
	ops := []string{"==", "!=", ">", "<", ">=", "<=", "contains", "not contains", "start with", "end with"}
	failures := 0
	for _, l := range operands {
		for _, ref := range []bool{false, true} {
			if (!ref && !l.isStr) || (ref && !l.notNull) {
				continue // a literal left is a string; nil cannot be referenced
			}
			// A whole reference to a bool renders as text, so it is a plain
			// string on the left.
			left := l
			if ref && !l.isNum && !l.isStr && !l.isList {
				left = modelOperand{name: l.name, value: l.ref, sw: l.ref, isStr: true, notNull: true}
			}
			for _, r := range operands {
				for _, op := range ops {
					want := modelSwitch(left, r, op)
					leftText := l.sw
					if ref {
						leftText = "{{begin_0@left}}"
					}
					s, _ := NewSwitchComponent(nil)
					state := canvas.NewCanvasState("run-model-s", "task-model-s")
					state.Outputs["begin_0"] = map[string]any{"left": l.value}
					inputs := map[string]any{
						"conditions": []any{map[string]any{
							"op": "and", "to": "match_route",
							"clauses": []any{map[string]any{"left": leftText, "op": op, "right": r.value}},
						}},
						"default": "fallback",
					}
					out, err := s.Invoke(withStateForTest(t.Context(), state), nil, inputs)
					if err != nil {
						t.Fatalf("Switch Invoke: %v", err)
					}
					targets := nextTargets(out)
					got := len(targets) == 1 && targets[0] == "match_route"
					if got != want {
						failures++
						if failures <= 40 {
							t.Errorf("Switch %s left %s %s %s: got %v, want %v", map[bool]string{false: "literal", true: "reference"}[ref], l.name, op, r.name, got, want)
						}
					}
				}
			}
		}
	}
	if failures > 40 {
		t.Errorf("%d failures in total", failures)
	}
}

// modelSwitch is the expected clause result for operands l and r.
func modelSwitch(l, r modelOperand, op string) bool {
	lf, lok := modelFloat(l, l.sw)
	rf, rok := modelFloat(r, r.sw)
	exact := l.num != "" && r.num != ""
	cmp := func() (int, bool) {
		if exact {
			return modelRat(l.num).Cmp(modelRat(r.num)), true
		}
		if lok && rok {
			switch {
			case lf < rf:
				return -1, true
			case lf > rf:
				return 1, true
			}
			return 0, true
		}
		return 0, false
	}
	ls, rs := strings.ToLower(l.sw), strings.ToLower(r.sw)
	switch op {
	case "==", "!=":
		var eq bool
		if !r.notNull || !l.notNull {
			eq = !r.notNull && !l.notNull
		} else if c, ok := cmp(); ok {
			eq = c == 0
		} else {
			eq = ls == rs
		}
		return eq == (op == "==")
	case ">", "<", ">=", "<=":
		c, ok := cmp()
		if !ok {
			return false
		}
		switch op {
		case ">":
			return c > 0
		case "<":
			return c < 0
		case ">=":
			return c >= 0
		}
		return c <= 0
	case "contains":
		return strings.Contains(ls, rs)
	case "not contains":
		return !strings.Contains(ls, rs)
	case "start with":
		return strings.HasPrefix(ls, rs)
	case "end with":
		return strings.HasSuffix(ls, rs)
	}
	panic(fmt.Sprint("unknown op ", op))
}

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
	"testing"

	"ragflow/internal/agent/canvas"
)

// Switch conditions used to compare numbers through float64, so integers
// from 2^53 on lost their low bits and neighbouring IDs took the wrong
// branch. These cases pin exact comparison for large integers while keeping
// the previous behaviour for ordinary numbers, strings and bad operands.
func TestSwitch_LargeIntegerComparisons(t *testing.T) {
	const (
		snowflake     = "11099848653006015581"
		snowflakeNext = "11099848653006015582"
	)
	cases := []struct {
		name  string
		left  any
		op    string
		right any
		want  bool
	}{
		{name: "adjacent snowflake strings are not equal", left: snowflake, op: "==", right: snowflakeNext, want: false},
		{name: "adjacent snowflake strings are not equal reversed", left: snowflakeNext, op: "==", right: snowflake, want: false},
		{name: "adjacent snowflake strings differ", left: snowflake, op: "!=", right: snowflakeNext, want: true},
		{name: "same snowflake string is equal", left: snowflake, op: "==", right: snowflake, want: true},
		{name: "same snowflake string is not different", left: snowflake, op: "!=", right: snowflake, want: false},
		{name: "larger snowflake string is greater", left: snowflakeNext, op: ">", right: snowflake, want: true},
		{name: "smaller snowflake string is not greater", left: snowflake, op: ">", right: snowflakeNext, want: false},
		{name: "smaller snowflake string is less", left: snowflake, op: "<", right: snowflakeNext, want: true},
		{name: "larger snowflake string is not less", left: snowflakeNext, op: "<", right: snowflake, want: false},
		{name: "larger snowflake string is greater or equal", left: snowflakeNext, op: ">=", right: snowflake, want: true},
		{name: "smaller snowflake string is not greater or equal", left: snowflake, op: ">=", right: snowflakeNext, want: false},
		{name: "smaller snowflake string is less or equal", left: snowflake, op: "<=", right: snowflakeNext, want: true},
		{name: "larger snowflake string is not less or equal", left: snowflakeNext, op: "<=", right: snowflake, want: false},
		{name: "equal snowflake strings are greater or equal", left: snowflake, op: ">=", right: snowflake, want: true},
		{name: "equal snowflake strings are less or equal", left: snowflake, op: "<=", right: snowflake, want: true},

		{name: "2^53+1 string is not equal to 2^53", left: "9007199254740993", op: "==", right: "9007199254740992", want: false},
		{name: "2^53+1 string is greater than 2^53", left: "9007199254740993", op: ">", right: "9007199254740992", want: true},
		{name: "2^53 string is less than 2^53+1", left: "9007199254740992", op: "<", right: "9007199254740993", want: true},
		{name: "negative adjacent large integers are not equal", left: "-9007199254740993", op: "==", right: "-9007199254740992", want: false},
		{name: "negative larger magnitude is smaller", left: "-9007199254740993", op: "<", right: "-9007199254740992", want: true},
		{name: "negative smaller magnitude is greater", left: "-9007199254740992", op: ">", right: "-9007199254740993", want: true},

		{name: "uint64 snowflake is not equal to adjacent string", left: uint64(11099848653006015581), op: "==", right: snowflakeNext, want: false},
		{name: "uint64 snowflake equals its own digits", left: uint64(11099848653006015581), op: "==", right: snowflake, want: true},
		{name: "uint64 2^53+1 is greater than uint64 2^53", left: uint64(9007199254740993), op: ">", right: uint64(9007199254740992), want: true},
		{name: "int64 2^53+1 is not equal to int64 2^53", left: int64(9007199254740993), op: "==", right: int64(9007199254740992), want: false},
		{name: "int64 2^53+1 is greater than string 2^53", left: int64(9007199254740993), op: ">", right: "9007199254740992", want: true},

		{name: "checkpoint json.Number snowflake is not equal to adjacent json.Number", left: json.Number(snowflake), op: "==", right: json.Number(snowflakeNext), want: false},
		{name: "checkpoint json.Number snowflake equals same json.Number", left: json.Number(snowflake), op: "==", right: json.Number(snowflake), want: true},
		{name: "checkpoint json.Number 2^53+1 differs from 2^53", left: json.Number("9007199254740993"), op: "!=", right: json.Number("9007199254740992"), want: true},
		{name: "checkpoint json.Number 2^53+1 is greater than json.Number 2^53", left: json.Number("9007199254740993"), op: ">", right: json.Number("9007199254740992"), want: true},
		{name: "checkpoint json.Number equals the same digits as string", left: json.Number(snowflake), op: "==", right: snowflake, want: true},
		{name: "checkpoint json.Number is at least itself", left: json.Number(snowflake), op: ">=", right: json.Number(snowflake), want: true},
		{name: "checkpoint json.Number is at most itself", left: json.Number(snowflake), op: "<=", right: json.Number(snowflake), want: true},
		{name: "checkpoint json.Number smaller is less", left: json.Number(snowflake), op: "<", right: json.Number(snowflakeNext), want: true},

		{name: "decimal string equals integer", left: "1", op: "==", right: 1, want: true},
		{name: "one point zero equals one", left: "1.0", op: "==", right: 1, want: true},
		{name: "scientific notation equals integer", left: "1e3", op: "==", right: 1000, want: true},
		{name: "negative equals negative", left: "-2", op: "==", right: -2, want: true},
		{name: "decimal fraction equals float", left: "0.5", op: "==", right: 0.5, want: true},
		{name: "ordinary greater", left: 5, op: ">", right: 3, want: true},
		{name: "ordinary less", left: 3, op: "<", right: 5, want: true},
		{name: "case insensitive text still equal", left: "Hello", op: "==", right: "hello", want: true},
		{name: "different text is not equal", left: "Hello", op: "==", right: "world", want: false},
		{name: "fraction text is not numeric equality with one half", left: "1/2", op: "==", right: 0.5, want: false},
		{name: "ordered comparison with text is false", left: 5, op: ">", right: "abc", want: false},
		{name: "ordered comparison with empty is false", left: 5, op: ">=", right: "", want: false},
		{name: "NaN text is not ordered", left: "NaN", op: ">", right: 1, want: false},
		{name: "Inf text is not ordered", left: "Inf", op: ">", right: 1, want: false},
		{name: "NaN equals NaN only as text", left: "NaN", op: "==", right: "nan", want: true},
		{name: "float NaN is not ordered", left: math.NaN(), op: "<", right: 1, want: false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := runOp(t, "{{sys.val}}", c.op, c.right, map[string]any{"val": c.left})
			if got != c.want {
				t.Errorf("%#v %s %#v = %v, want %v", c.left, c.op, c.right, got, c.want)
			}
		})
	}
}

func TestSwitch_LargeIntegerRoutesToMatchingBranch(t *testing.T) {
	cases := []struct {
		name  string
		left  any
		op    string
		right any
		want  string
	}{
		{name: "adjacent snowflake strings take else", left: "11099848653006015581", op: "==", right: "11099848653006015582", want: "fallback"},
		{name: "same snowflake string takes branch", left: "11099848653006015581", op: "==", right: "11099848653006015581", want: "same_id"},
		{name: "adjacent snowflake strings match not equal", left: "11099848653006015581", op: "!=", right: "11099848653006015582", want: "same_id"},
		{name: "larger snowflake routes greater", left: "11099848653006015582", op: ">", right: "11099848653006015581", want: "same_id"},
		{name: "smaller snowflake does not route greater", left: "11099848653006015581", op: ">", right: "11099848653006015582", want: "fallback"},
		{name: "checkpoint json.Number adjacent ids take else", left: json.Number("11099848653006015581"), op: "==", right: json.Number("11099848653006015582"), want: "fallback"},
		{name: "checkpoint json.Number larger routes greater", left: json.Number("9007199254740993"), op: ">", right: json.Number("9007199254740992"), want: "same_id"},
		{name: "uint64 adjacent ids take else", left: uint64(11099848653006015581), op: "==", right: uint64(11099848653006015582), want: "fallback"},
		{name: "ordinary equality still routes", left: "1", op: "==", right: 1, want: "same_id"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s, err := NewSwitchComponent(nil)
			if err != nil {
				t.Fatalf("NewSwitchComponent: %v", err)
			}
			state := canvas.NewCanvasState("run-large-id", "task-large-id")
			state.Sys["id"] = c.left
			ctx := withStateForTest(t.Context(), state)
			inputs := map[string]any{
				"conditions": []any{
					map[string]any{
						"op": "and",
						"clauses": []any{
							map[string]any{"left": "{{sys.id}}", "op": c.op, "right": c.right},
						},
						"to": "same_id",
					},
				},
				"default": "fallback",
			}
			out, err := s.Invoke(ctx, nil, inputs)
			if err != nil {
				t.Fatalf("Invoke: %v", err)
			}
			targets := nextTargets(out)
			if len(targets) != 1 || targets[0] != c.want {
				t.Errorf("%#v %s %#v routed %v, want %s", c.left, c.op, c.right, targets, c.want)
			}
		})
	}
}

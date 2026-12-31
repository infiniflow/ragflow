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
	"testing"
)

func TestSwitch_TypedFloat64References(t *testing.T) {
	f := float64(1 << 60)
	cases := []struct {
		name  string
		left  any
		right any
		order int
	}{
		{"identical float64", f, f, 0},
		{"exact binary digits", f, "1152921504606846976", 0},
		{"json number exact digits", f, json.Number("1152921504606846976"), 0},
		{"integer", f, int64(1 << 60), 0},
		{"integer above", f, int64(1<<60 + 1), -1},
		{"rendered decimal", f, "1152921504606847000", -1},
		{"negative identical float64", -f, -f, 0},
		{"negative exact binary digits", -f, "-1152921504606846976", 0},
		{"large decimal float", float64(1e23), float64(1e23), 0},
		{"large decimal string remains decimal", float64(1e23), "100000000000000000000000", -1},
		{"left decimal string remains decimal", "100000000000000000000000", float64(1e23), 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			checkSwitchOperators(t, c.left, c.right, c.order)
		})
	}
}

func TestSwitch_TypedFloat64PreservesTextBehavior(t *testing.T) {
	f := float64(1 << 60)
	rendered := fmt.Sprintf("%v", f)
	mixed := map[string]any{"val": f, "empty": ""}
	cases := []struct {
		left  string
		op    string
		right any
		sys   map[string]any
		want  bool
	}{
		{left: "{{sys.val}}{{sys.empty}}", op: "==", right: rendered, sys: mixed, want: true},
		{left: "{{sys.val}}", op: "contains", right: "e+18", sys: mixed, want: true},
		{left: "{{sys.val}}", op: "not contains", right: "xyz", sys: mixed, want: true},
		{left: "{{sys.val}}", op: "start with", right: "1.152", sys: mixed, want: true},
		{left: "{{sys.val}}", op: "end with", right: "E+18", sys: mixed, want: true},
		{left: "{{sys.val}}", op: "==", right: rendered, sys: map[string]any{"val": rendered}, want: true},
		{left: "{{sys.missing}}", op: "==", right: "{{sys.missing}}", sys: mixed, want: true},
		{left: "{{sys.val}}", op: "==", right: "nil-value", sys: map[string]any{"val": nil}, want: false},
		{left: "{{sys.val}}", op: "==", right: "+Inf", sys: map[string]any{"val": math.Inf(1)}, want: true},
		{left: "{{sys.val}}", op: ">", right: float64(1), sys: map[string]any{"val": math.Inf(1)}, want: false},
		{left: "{{sys.val}}", op: "!=", right: "x", sys: map[string]any{"val": math.NaN()}, want: true},
		{left: "{{sys.val}}", op: "==", right: float64(1.5), sys: map[string]any{"val": float64(1.5)}, want: true},
	}
	for i, c := range cases {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			if got := runOp(t, c.left, c.op, c.right, c.sys); got != c.want {
				t.Errorf("%s %s %#v = %v, want %v", c.left, c.op, c.right, got, c.want)
			}
		})
	}
}

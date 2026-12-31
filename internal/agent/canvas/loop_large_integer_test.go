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

package canvas

import (
	"encoding/json"
	"testing"
)

// Loop termination used to exact-compare large integers only when at least
// one side was json.Number. Native int64 values and decimal string
// constants still rounded through float64, so neighbouring IDs from 2^53
// on took the wrong branch. These cases pin the same exact comparison
// Switch already has after #24485.
func TestLoopConditionLargeIntegerExactComparison(t *testing.T) {
	const (
		pow53     = int64(1 << 53)     // 9007199254740992
		pow53Next = int64(1<<53 + 1) // 9007199254740993
	)
	for _, tc := range []struct {
		name  string
		left  any
		op    string
		right any
		want  bool
	}{
		{"adjacent int64 not equal", pow53Next, "=", pow53, false},
		{"adjacent int64 differ", pow53Next, "≠", pow53, true},
		{"larger int64 greater", pow53Next, ">", pow53, true},
		{"smaller int64 less", pow53, "<", pow53Next, true},
		{"larger int64 greater or equal", pow53Next, "≥", pow53, true},
		{"smaller int64 not greater or equal", pow53, "≥", pow53Next, false},
		{"int64 equals matching string", pow53Next, "=", "9007199254740993", true},
		{"int64 not equal adjacent string", pow53Next, "=", "9007199254740992", false},
		{"int64 greater than adjacent string", pow53Next, ">", "9007199254740992", true},
		{"int64 equals matching json.Number", pow53Next, "=", json.Number("9007199254740993"), true},
		{"json.Number not equal adjacent int64", json.Number("9007199254740993"), "=", pow53, false},
		{"json.Number greater than string", json.Number("9007199254740993"), ">", "9007199254740992", true},
		{"same int64 equal", pow53, "=", pow53, true},
		{"ordinary small ints unchanged", int64(3), ">", int64(2), true},
		{"ordinary small int vs string", int64(3), "=", "3", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := evaluateCondition(tc.left, tc.op, tc.right)
			if err != nil {
				t.Fatalf("%v %s %v: %v", tc.left, tc.op, tc.right, err)
			}
			if got != tc.want {
				t.Fatalf("%v %s %v = %v, want %v", tc.left, tc.op, tc.right, got, tc.want)
			}
		})
	}
}

func TestLoopConditionLargeIntegerPreservedPathsStillWork(t *testing.T) {
	id := json.Number("9007199254740993")
	got, err := evaluateCondition(id, "=", "9007199254740993")
	if err != nil || !got {
		t.Fatalf("json.Number vs matching string = %v (%v), want true", got, err)
	}
	got, err = evaluateCondition(id, "≠", json.Number("9007199254740992"))
	if err != nil || !got {
		t.Fatalf("adjacent json.Number ≠ = %v (%v), want true", got, err)
	}
}

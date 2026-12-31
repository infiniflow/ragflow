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
	"math"
	"strings"
	"testing"
)

// Loop termination used to exact-compare large integers only when at least
// one side was json.Number. Native int64 values and decimal string
// constants still rounded through float64, so neighbouring IDs from 2^53
// on took the wrong branch. These cases pin the same exact comparison
// Switch already has after #24485.
func TestLoopConditionLargeIntegerExactComparison(t *testing.T) {
	const (
		pow53     = int64(1 << 53)   // 9007199254740992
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

// CodeRabbit review on #24661: the 512-character literal limit ran before
// redundant zeros were dropped, so a valid decimal padded with trailing
// fractional zeros past the limit fell back to float64 and compared equal
// to the adjacent integer, which base main kept unequal. A string left
// operand is dispatched to the string operators, so the padded literals
// are exercised on the right-hand side and as json.Number on the left.
func TestLoopConditionLongLiteralsWithRedundantZerosStayExact(t *testing.T) {
	id := json.Number("9007199254740993")
	longTrailing := "9007199254740992." + strings.Repeat("0", 496)    // 513 characters
	longerTrailing := "9007199254740992." + strings.Repeat("0", 4000) // 4017 characters
	longLeading := strings.Repeat("0", 600) + "9007199254740992"
	longExponent := "9.007199254740992" + strings.Repeat("0", 600) + "e15"
	longNegative := "-9007199254740992." + strings.Repeat("0", 600)
	for _, tc := range []struct {
		name  string
		left  any
		op    string
		right any
		want  bool
	}{
		{"513-char trailing zeros on the right not equal", id, "=", longTrailing, false},
		{"513-char trailing zeros on the right differ", id, "≠", longTrailing, true},
		{"513-char trailing zeros on the right smaller", id, ">", longTrailing, true},
		{"513-char trailing zeros on the right not greater or equal", id, "≤", longTrailing, false},
		{"int64 left vs 513-char trailing zeros not equal", int64(9007199254740993), "=", longTrailing, false},
		{"json.Number with 513-char trailing zeros on the left not equal", json.Number(longTrailing), "=", int64(9007199254740993), false},
		{"json.Number with 513-char trailing zeros equals its own value", json.Number(longTrailing), "=", "9007199254740992", true},
		{"4017-char trailing zeros not equal", id, "=", longerTrailing, false},
		{"600 leading zeros not equal", id, "=", longLeading, false},
		{"600 leading zeros equal their own value", id, "≠", strings.Repeat("0", 600) + "9007199254740993", false},
		{"scientific notation with long trailing zeros not equal", id, "=", longExponent, false},
		{"scientific notation with long trailing zeros equal", json.Number("9007199254740992"), "=", longExponent, true},
		{"negative long trailing zeros not equal", json.Number("-9007199254740993"), "=", longNegative, false},
		{"negative long trailing zeros less", json.Number("-9007199254740993"), "<", longNegative, true},
		{"short scientific notation unchanged", int64(100000), "=", "1.000e5", true},
		{"scientific notation keeps exponent", int64(100000), "=", "1.000e+05", true},
		{"scientific notation adjacent not equal", id, "=", "9.007199254740992e15", false},
		{"fractional trailing zeros keep fraction", json.Number("0.5"), "=", "0.50" + strings.Repeat("0", 600), true},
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

// Literals that are still long after redundant zeros are dropped, and
// non-decimal spellings, keep the float64 comparison.
func TestLoopConditionLongSignificantLiteralsKeepFloatComparison(t *testing.T) {
	longFraction := "9007199254740992." + strings.Repeat("0", 495) + "1" // 513 significant characters
	if r := exactLoopNumber(longFraction); r != nil {
		t.Fatalf("513-character significant literal parsed exactly: %v", r)
	}
	longInteger := "9" + strings.Repeat("1", 600)
	if r := exactLoopNumber(longInteger); r != nil {
		t.Fatalf("601-digit integer parsed exactly: %v", r)
	}
	for _, text := range []string{"0x1p4", "1/3", "1_000", ".", "abc", ""} {
		if got := normalizeLoopNumericLiteral(text); got != text {
			t.Errorf("normalizeLoopNumericLiteral(%q) = %q, want unchanged", text, got)
		}
	}
	for text, want := range map[string]string{
		"1.000e5": "1e5",
		"9007199254740992." + strings.Repeat("0", 496): "9007199254740992",
		"000123.4500":       "123.45",
		"000.500":           "0.5",
		".500":              "0.5",
		"-0.000":            "-0",
		"+001.10E+02":       "+1.1E+02",
		"9007199254740992.": "9007199254740992",
	} {
		if got := normalizeLoopNumericLiteral(text); got != want {
			t.Errorf("normalizeLoopNumericLiteral(%q) = %q, want %q", text, got, want)
		}
	}
}

// CodeRabbit review on #24661: #24660 asks for uint64, but a uint64 left
// operand was rejected by evaluateCondition and a uint64 right operand by
// common.ToFloat, so the uint64 branch of exactLoopNumber was unreachable.
func TestLoopConditionUint64ExactComparison(t *testing.T) {
	const (
		pow53     = uint64(1 << 53)
		pow53Next = uint64(1<<53 + 1)
		maxUint   = uint64(math.MaxUint64)
	)
	for _, tc := range []struct {
		name  string
		left  any
		op    string
		right any
		want  bool
	}{
		{"uint64 left not equal adjacent int64", pow53Next, "=", int64(pow53), false},
		{"uint64 left differs from adjacent string", pow53Next, "≠", "9007199254740992", true},
		{"uint64 left greater than adjacent json.Number", pow53Next, ">", json.Number("9007199254740992"), true},
		{"uint64 left equals matching string", pow53Next, "=", "9007199254740993", true},
		{"uint64 right not equal adjacent int64", int64(pow53Next), "=", pow53, false},
		{"uint64 right differs from adjacent json.Number", json.Number("9007199254740993"), "≠", pow53, true},
		{"uint64 right not less or equal", json.Number("9007199254740993"), "≤", pow53, false},
		{"uint64 right equals matching int64", int64(pow53Next), "=", pow53Next, true},
		{"uint64 both sides not equal", pow53Next, "=", pow53, false},
		{"uint64 both sides greater", pow53Next, ">", pow53, true},
		{"uint64 both sides equal", pow53, "=", pow53, true},
		{"max uint64 left not equal max-1", maxUint, "=", maxUint - 1, false},
		{"max uint64 left greater than max-1", maxUint, ">", maxUint - 1, true},
		{"max uint64 right not equal max-1", maxUint - 1, "=", maxUint, false},
		{"max uint64 right less", maxUint - 1, "<", maxUint, true},
		{"max uint64 equals its decimal string", maxUint, "=", "18446744073709551615", true},
		{"max uint64 not equal adjacent string", maxUint, "=", "18446744073709551614", false},
		{"max uint64 json.Number not equal uint64 max-1", json.Number("18446744073709551615"), "=", maxUint - 1, false},
		{"small uint64 unchanged", uint64(3), ">", uint64(2), true},
		{"small uint64 equals string", uint64(3), "=", "3", true},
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
	if _, err := evaluateCondition(pow53, "=", "not a number"); err == nil {
		t.Fatalf("uint64 compared with non-numeric string: expected error")
	}
}

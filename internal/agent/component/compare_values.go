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

// Shared value comparison for ListOperations filter, DataOperations
// filter_values and Switch. All three components use only these helpers, so
// numbers and text are treated the same way everywhere.
//
// Operand sources
//
//   - field: a ListOperations item or a DataOperations row field.
//   - literal: a configured value (filter value, rule value, Switch right
//     operand, Switch left without {{...}}), in whatever JSON type the DSL
//     loaded it (string, float64, bool, ...).
//   - whole reference: a value that is exactly one {{...}} reference
//     (runtime.ResolveWholeVar). Lists, maps and numbers keep the referenced
//     value; strings and bools use the rendered template text. A reference
//     mixed with other text is rendered by runtime.ResolveTemplate and is
//     then an ordinary string.
//
// Exact numeric value (numberRatio), used by every numeric comparison
//
//   - int, int32, int64: exact.
//   - json.Number and strings: exact when the text is a JSON number of at
//     most maxNumberTextLen characters with |exponent| <= maxNumberExponent;
//     otherwise not a number ("1e10000", "01", "+0.1", " 5", "0x5").
//   - float64/float32, finite and whole: the exact value (2^60 stays
//     1152921504606846976).
//   - float64/float32, finite and fractional: the shortest decimal it prints
//     as (float64(0.1) is 1/10).
//   - NaN, Inf, bool, nil, lists and maps: not a number.
//
// Text (for string operators and text equality)
//
//   - every renderer uses runtime.FormatDisplayValue, the template renderer:
//     strings as-is; numbers by runtime.FormatNumber (1234567,
//     1152921504606846976, 0.1, -0, 1.1805916207174113e+21 at 1e21 and
//     above); lists and maps as JSON, with nested whole floats above 2^53
//     written with exact digits. JSON keeps element boundaries
//     (["order",1234567] differs from ["order 1234567"]) and matches what
//     append_or_update writes, so a literal array, a referenced array, a
//     list field and a string field holding the same JSON all compare equal.
//   - field text and literal non-string filter values: normValue, which
//     differs from the template renderer only for nil ("") and bools
//     ("True"/"False", as Python's str()).
//   - whole-reference filter values: the template renderer (bools "true").
//   - Switch operands: switchText, the template renderer with nil -> "".
//
// Precision boundaries
//
//   - JSON from clients (chat request inputs, JSON text read back by path
//     or literal_eval) is decoded by common.UnmarshalJSONPreservingLargeInts:
//     integers beyond 2^53 become json.Number with canonical digits in any
//     spelling (1152921504606847000, 1.152921504606847e+18,
//     1180591620717411300000.0), within a 400-character / |exponent| <= 400
//     bound; other numbers stay float64.
//   - The writers (JSON columns such as the DSL and session state,
//     CanvasState, loop and parallel snapshots, the template renderer) write
//     every integer beyond 2^53, whole float or json.Number, as exact plain
//     digits (common.ExactJSONNumbers, runtime.FormatNumber).
//   - A saved DSL and other client-written JSON columns (entity.JSONMap)
//     are decoded with the client rule, so a DSL saved before the exact
//     writers keeps the client's own token (1180591620717411300000.0,
//     1.1805916207174113e+21) as that integer.
//   - State the server wrote (runtime_state via entity.StateJSONMap,
//     checkpoints, CanvasState clones) is decoded by
//     common.UnmarshalStoredJSONPreservingLargeInts, the client rule except
//     that a decimal or exponent token from 1e21 up reads back as float64:
//     rows written before the exact writers hold 2^70 as
//     1.1805916207174113e+21. So a restored value equals the live value.
//   - A float64 beyond 2^53 is compared as its exact binary value; the digits
//     a client sent for it are only known if they were kept as json.Number
//     at the boundary.
//
// Operators
//
//   - filter = / ≠ / != (filterTarget.equal): when the field is a number
//     (not a string) and the target has an exact value, compare exactly;
//     otherwise compare field text with target text. String fields always
//     compare as text.
//   - filter contains / start with / end with: field text against target
//     text, case-sensitive.
//   - Switch == / !=: nil equals only nil; then exact values when both sides
//     have one (strings included, so "1" == 1); then the legacy float64 of
//     each side's text (compareFloat); then case-insensitive switchText.
//   - Switch > < >= <=: exact values when both have one, else compareFloat
//     on both, else no match.
//   - Switch contains / not contains / start with / end with:
//     case-insensitive on switchText of both operands (nil -> "").
//   - Switch empty / not empty: the raw referenced value (unchanged).

import (
	"encoding/json"
	"math"
	"math/big"
	"reflect"
	"strconv"
	"strings"

	"ragflow/internal/agent/runtime"
)

// normValue is the Python _norm helper: "" for nil, else str(v).
// Bools are rendered as "True" / "False" (Python's str() output) so
// filter `=` comparisons match the Python DSL. Mirrors
// agent/component/list_operations.py:151-153. Numbers use
// runtime.FormatNumber: %v would print 1234567 as 1.234567e+06.
func normValue(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case bool:
		if x {
			return "True"
		}
		return "False"
	}
	return runtime.FormatDisplayValue(v)
}

// switchText is the text of a Switch operand for the string operators and
// case-insensitive equality.
func switchText(v any) string {
	if v == nil {
		return ""
	}
	return runtime.FormatDisplayValue(v)
}

// filterTarget is a filter value prepared once per filter call: its text and
// its exact numeric value when it has one.
type filterTarget struct {
	text  string
	ratio *big.Rat
}

// newFilterTarget prepares a literal filter value, or one rendered from a
// template.
func newFilterTarget(v any) filterTarget {
	return filterTarget{text: normValue(v), ratio: numberRatio(v)}
}

// newReferenceTarget prepares the value of a whole {{...}} reference: its
// template text (bools "true", lists and maps JSON) and exact value.
func newReferenceTarget(v any) filterTarget {
	return filterTarget{text: runtime.FormatDisplayValue(v), ratio: numberRatio(v)}
}

// equal reports whether a field value equals the target (see the model
// above).
func (t filterTarget) equal(raw any) bool {
	if t.ratio != nil {
		if _, isString := raw.(string); !isString {
			if n := numberRatio(raw); n != nil {
				return n.Cmp(t.ratio) == 0
			}
		}
	}
	return normValue(raw) == t.text
}

// matchText evaluates a text operator on a field value.
func (t filterTarget) matchText(raw any, op string) bool {
	v, text := normValue(raw), t.text
	switch op {
	case "contains":
		return strings.Contains(v, text)
	case "start with":
		return strings.HasPrefix(v, text)
	case "end with":
		return strings.HasSuffix(v, text)
	}
	return false
}

// maxNumberTextLen and maxNumberExponent bound the numeric text that
// numberRatio turns into an exact rational. A value such as "1e1000000"
// would otherwise expand to a million-digit integer; outside the bounds it
// is treated as non-numeric.
const (
	maxNumberTextLen  = 400
	maxNumberExponent = 400
)

// numberRatio returns v as an exact rational, or nil when v is not a number
// (see the model above).
func numberRatio(v any) *big.Rat {
	switch x := v.(type) {
	case string:
		return decimalTextRatio(x)
	case json.Number:
		return decimalTextRatio(x.String())
	case float64:
		return floatRatio(x, 64)
	case float32:
		return floatRatio(float64(x), 32)
	}
	return runtime.ExactNumberRatio(v)
}

func floatRatio(f float64, bitSize int) *big.Rat {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return nil
	}
	if f == math.Trunc(f) {
		return new(big.Rat).SetFloat64(f)
	}
	return decimalTextRatio(strconv.FormatFloat(f, 'g', -1, bitSize))
}

// decimalTextRatio parses s when it is a JSON number within the
// maxNumberTextLen / maxNumberExponent bounds.
func decimalTextRatio(s string) *big.Rat {
	if s == "" || len(s) > maxNumberTextLen {
		return nil
	}
	if c := s[0]; c != '-' && (c < '0' || c > '9') {
		return nil
	}
	if !json.Valid([]byte(s)) {
		return nil
	}
	if i := strings.IndexAny(s, "eE"); i >= 0 {
		exp, err := strconv.Atoi(s[i+1:])
		if err != nil || exp > maxNumberExponent || exp < -maxNumberExponent {
			return nil
		}
	}
	r, ok := new(big.Rat).SetString(s)
	if !ok {
		return nil
	}
	return r
}

// compareFloat is the legacy float64 form of a Switch operand: a number's
// text or a string, parsed with strconv.ParseFloat. It accepts spellings the
// exact path rejects ("01", "+0.1") and reads float32(0.1) as 0.1, not
// 0.10000000149011612.
func compareFloat(v any) (float64, bool) {
	if text, ok := runtime.FormatNumber(v); ok {
		return numericize(text)
	}
	if s, ok := v.(string); ok {
		return numericize(s)
	}
	return 0, false
}

// isNumberValue reports whether v is a number numberRatio and
// runtime.FormatNumber handle.
func isNumberValue(v any) bool {
	switch v.(type) {
	case int, int32, int64, float32, float64, json.Number:
		return true
	}
	return false
}

// isStructuredValue reports whether v is a list or map.
func isStructuredValue(v any) bool {
	if v == nil {
		return false
	}
	switch reflect.TypeOf(v).Kind() {
	case reflect.Slice, reflect.Array, reflect.Map:
		return true
	}
	return false
}

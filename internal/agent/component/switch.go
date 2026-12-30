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

// Package component — Switch component (T2).
//
// Switch is a multi-condition router implemented in pure Go (no eino
// Lambda dependency). It walks a list of AND/OR-combined condition
// groups against the current *CanvasState, picks the first matching
// group's downstream cpn_id, and returns it as outputs["_next"]. The
// downstream cpn_id for a matching group is taken from the optional
// "to" field; if absent, the fallback is the index-based
// "matched_<i>" naming used in the spec's example assertions.
//
// Switch's runtime choice is consumed by the canvas scheduler's
// MultiBranch wiring (see canvas/multibranch.go). The eino
// `compose.NewGraphMultiBranch` integration is a thin pass-through:
// the routing decision lives here, MultiBranch just wires the edges.
package component

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"

	"ragflow/internal/agent/runtime"
	"ragflow/internal/common"

	"gorm.io/gorm"
)

const componentNameSwitch = "Switch"

// SwitchComponent implements the Switch routing node. It is stateless
// across invocations: the inputs map carries everything it needs.
type SwitchComponent struct {
	name   string
	params map[string]any
}

// NewSwitchComponent constructs a Switch component from the DSL params.
// Invoke merges these static params with any dynamic input overrides.
func NewSwitchComponent(params map[string]any) (Component, error) {
	cp := make(map[string]any, len(params))
	for k, v := range params {
		cp[k] = v
	}
	return &SwitchComponent{name: componentNameSwitch, params: cp}, nil
}

// Name returns the registered component name.
func (s *SwitchComponent) Name() string { return s.name }

// Invoke evaluates the conditions list in order, returns the first
// matching group's downstream cpn_ids at outputs["_next"]. If no
// group matches, outputs["_next"] is the explicit "default" cpn_id
// when set; otherwise it is every non-empty end_cpn_ids entry — the
// legacy ELSE/Other destinations, which may fan out to several
// targets (see switchDefaultTargets).
// Unknown / empty inputs are tolerated: an absent "conditions"
// list yields the default / end_cpn_ids routing described above.
//
// The "to" field in each condition group can be a single string
// or a list of strings — Switch routes to ALL targets in the "to"
// list simultaneously by returning "_next" as a []any (list of
// cpn_ids). The canvas scheduler's MultiBranch condition consumes
// this list via NewGraphMultiBranch so every declared target fires.
func (s *SwitchComponent) Invoke(ctx context.Context, db *gorm.DB, inputs map[string]any) (map[string]any, error) {
	state, err := runtime.GetStateFromContext(ctx)
	if err != nil {
		return nil, fmt.Errorf("Switch: %w", err)
	}
	if state == nil {
		return nil, fmt.Errorf("Switch: nil canvas state")
	}

	merged := make(map[string]any, len(s.params)+len(inputs))
	for k, v := range s.params {
		merged[k] = v
	}
	for k, v := range inputs {
		merged[k] = v
	}

	defaultTargets := switchDefaultTargets(merged)
	if raw, ok := merged["conditions"].([]any); ok {
		for i, item := range raw {
			group, ok := item.(map[string]any)
			if !ok {
				continue
			}
			matched, evalErr := evaluateGroup(group, state)
			if evalErr != nil {
				return nil, fmt.Errorf("Switch: condition[%d]: %w", i, evalErr)
			}
			if !matched {
				continue
			}
			targets := switchGroupTargets(group)
			if len(targets) == 0 {
				targets = []string{"matched_" + strconv.Itoa(i)}
			}
			// Return all targets as a list so the canvas scheduler's
			// MultiBranch condition fires every cpn_id in "to" via
			// NewGraphMultiBranch.
			nextAny := make([]any, len(targets))
			for j, t := range targets {
				nextAny[j] = t
			}
			return map[string]any{"_next": nextAny}, nil
		}
	}
	// No condition matched: route to the default / ELSE targets.
	// Wrapped as a list so the MultiBranch condition can consume it
	// uniformly — the same shape the matched-condition path above
	// returns, so an ELSE branch fanning out to several end_cpn_ids
	// fires all of them.
	nextAny := make([]any, len(defaultTargets))
	for i, t := range defaultTargets {
		nextAny[i] = t
	}
	return map[string]any{"_next": nextAny}, nil
}

// Stream is a synchronous facade over Invoke for P0. Switch is a
// routing decision, not a stream of partial results; the channel
// receives one payload and closes.
func (s *SwitchComponent) Stream(ctx context.Context, db *gorm.DB, inputs map[string]any) (<-chan map[string]any, error) {
	out, err := s.Invoke(ctx, db, inputs)
	if err != nil {
		return nil, err
	}
	ch := make(chan map[string]any, 1)
	ch <- out
	close(ch)
	return ch, nil
}

// Inputs returns the public parameter surface.
func (s *SwitchComponent) Inputs() map[string]string {
	return map[string]string{
		"conditions": "Ordered list of condition groups; each is {op: \"and\"|\"or\", to?: cpn_id, clauses: [{left, op, right?}]}.",
		"default":    "Downstream cpn_id used when no condition matches.",
	}
}

// Outputs returns the chosen cpn_id.
func (s *SwitchComponent) Outputs() map[string]string {
	return map[string]string{
		"_next": "The cpn_id of the downstream node to route to.",
	}
}

// evaluateGroup applies the group's op (and/or) to its clauses and
// returns true if the group matches. It is the lock-free inner of
// Switch.Invoke; caller must not hold state.mu.
func evaluateGroup(group map[string]any, state *runtime.CanvasState) (bool, error) {
	op, clauses := normalizeLegacyGroup(group)
	if op == "" {
		op = "and"
	}
	if len(clauses) == 0 {
		// An empty group must NOT match — otherwise a Switch with
		// no clauses (or all skipped `cpn_id`s) routes to the empty
		// group's `to` target before reaching the else / end_cpn_ids
		// branch. Mirrors Python's `if res and all(res):` tightening
		// (since bare `all([])` is True). The Go fix is the
		// empty-clauses short-circuit: an un-matchable group falls
		// through to the next condition or the end targets.
		return false, nil
	}
	for i, raw := range clauses {
		c, ok := raw.(map[string]any)
		if !ok {
			return false, fmt.Errorf("clause[%d] not a map", i)
		}
		matched, err := evaluateClause(c, state)
		if err != nil {
			return false, fmt.Errorf("clause[%d]: %w", i, err)
		}
		if op == "or" && matched {
			return true, nil
		}
		if op == "and" && !matched {
			return false, nil
		}
	}
	// For "and" with no early false: matched. For "or" with no early true: not matched.
	return op == "and", nil
}

func normalizeLegacyGroup(group map[string]any) (string, []any) {
	if group == nil {
		return "", nil
	}
	if clauses, ok := group["clauses"].([]any); ok {
		op, _ := group["op"].(string)
		return op, clauses
	}

	op, _ := group["logical_operator"].(string)
	rawItems, _ := group["items"].([]any)
	if len(rawItems) == 0 {
		return op, nil
	}
	clauses := make([]any, 0, len(rawItems))
	for _, raw := range rawItems {
		item, ok := raw.(map[string]any)
		if !ok || item == nil {
			continue
		}
		left := legacySwitchLeft(item)
		if left == "" {
			// No operand: neither the legacy `cpn_id` nor the newer `left`
			// field names what to compare. Python skips such an item
			// (`if not item["cpn_id"]: continue`), and the front end creates
			// one whenever "Add" is pressed and the row is left unfilled — it
			// appends `{operator}` only. Keeping the clause would compare ""
			// against "", which satisfies `contains`, `=` and `empty` and
			// routes the run to a branch whose condition was never configured.
			continue
		}
		operator, _ := item["operator"].(string)
		clause := map[string]any{
			"left": left,
			"op":   operator,
		}
		if v, ok := item["value"]; ok {
			clause["right"] = v
		}
		clauses = append(clauses, clause)
	}
	return op, clauses
}

func legacySwitchLeft(item map[string]any) string {
	left, _ := item["left"].(string)
	if left != "" {
		return left
	}
	cpnRef, _ := item["cpn_id"].(string)
	if cpnRef == "" {
		return ""
	}
	if runtime.VarRefPattern.MatchString(cpnRef) {
		return "{{" + cpnRef + "}}"
	}
	if strings.Contains(cpnRef, "@") || strings.HasPrefix(cpnRef, "sys.") || strings.HasPrefix(cpnRef, "env.") {
		return "{{" + cpnRef + "}}"
	}
	return cpnRef
}

func normalizeSwitchOperator(op string) string {
	switch op {
	case "", "=", "==":
		return "=="
	case "<>", "≠", "!=":
		return "!="
	case "≥":
		return ">="
	case "≤":
		return "<="
	default:
		return op
	}
}

// switchGroupTargets returns all cpn_ids from the group's "to" field.
// The "to" field can be a single string or a list of strings — Switch
// routes to ALL targets simultaneously via NewGraphMultiBranch in the
// canvas scheduler. Returns nil when "to" is absent or empty.
func switchGroupTargets(group map[string]any) []string {
	if group == nil {
		return nil
	}
	// Single string: "to": "DataOperations:UpdateSample"
	if next, ok := group["to"].(string); ok && next != "" {
		return []string{next}
	}
	// List: "to": ["DataOperations:UpdateSample", "ListOperations:Top2"]
	if raw, ok := group["to"].([]any); ok {
		out := make([]string, 0, len(raw))
		for _, item := range raw {
			if next, ok := item.(string); ok && next != "" {
				out = append(out, next)
			}
		}
		return out
	}
	if raw, ok := group["to"].([]string); ok {
		out := make([]string, 0, len(raw))
		for _, next := range raw {
			if next != "" {
				out = append(out, next)
			}
		}
		return out
	}
	return nil
}

// switchGroupTarget returns the first cpn_id from the group's "to"
// field. Kept for backward compat with single-target callers; the
// main Invoke path now uses switchGroupTargets.
func switchGroupTarget(group map[string]any) (string, bool) {
	targets := switchGroupTargets(group)
	if len(targets) > 0 {
		return targets[0], true
	}
	return "", false
}

// switchDefaultTargets resolves the no-match routing set: the
// explicit "default" cpn_id when set, otherwise every non-empty
// end_cpn_ids entry in configuration order, mirroring the
// matched-condition path, which returns every "to" target. Entries
// that are empty or not strings are skipped. When neither source
// yields a target, the single-empty-string shape is kept so
// downstream consumers see the "no successor" signal.
func switchDefaultTargets(merged map[string]any) []string {
	if next, _ := merged["default"].(string); next != "" {
		return []string{next}
	}
	var targets []string
	if merged == nil {
		return []string{""}
	}
	if raw, ok := merged["end_cpn_ids"].([]any); ok {
		for _, item := range raw {
			if next, ok := item.(string); ok && next != "" {
				targets = append(targets, next)
			}
		}
	}
	if raw, ok := merged["end_cpn_ids"].([]string); ok {
		for _, next := range raw {
			if next != "" {
				targets = append(targets, next)
			}
		}
	}
	if len(targets) == 0 {
		return []string{""}
	}
	return targets
}

// evaluateClause resolves a single clause. left is a {{...}} reference
// (passed through runtime.ResolveTemplate); op is one of
// "==", "!=", ">", "<", ">=", "<=", "contains", "not contains",
// "start with", "end with", "empty", "not empty". The "empty" /
// "not empty" operators ignore right.
//
// String operators (==, !=, contains, not contains, start with,
// end with) are case-insensitive — they lowercase both sides
// before comparing. The Python agent's Categorize / Switch
// nodes do the same; v1 ported case-insensitive matching for
// user-facing labels where "Hello" and "hello" should be
// treated as the same value.
func evaluateClause(clause map[string]any, state *runtime.CanvasState) (bool, error) {
	left, _ := clause["left"].(string)
	op, _ := clause["op"].(string)
	op = normalizeSwitchOperator(op)

	// "empty" / "not empty" don't read `right`.
	if op == "empty" {
		return isEmptyValue(leftValueForEmpty(left, state)), nil
	}
	if op == "not empty" {
		return !isEmptyValue(leftValueForEmpty(left, state)), nil
	}

	right := clause["right"]
	lv := leftValue(left, state)
	switch op {
	case "==":
		return equalFoldValues(preserveFloat64Operand(left, state, lv), right), nil
	case "!=":
		return !equalFoldValues(preserveFloat64Operand(left, state, lv), right), nil
	case ">", "<", ">=", "<=":
		return evaluateSwitchOrderedComparison(op, preserveFloat64Operand(left, state, lv), right), nil
	case "contains", "not contains", "start with", "end with":
		return evaluateSwitchStringOperator(op, lv, right), nil
	}
	return false, fmt.Errorf("unknown operator %q", op)
}

// preserveFloat64Operand keeps a sole float64 reference's binary value:
// rendering it as text writes the shortest decimal form, which can denote a
// different number.
func preserveFloat64Operand(left string, state *runtime.CanvasState, fallback any) any {
	match := runtime.VarRefPattern.FindStringSubmatch(left)
	if len(match) <= 1 || match[0] != left {
		return fallback
	}
	value, err := state.GetVar(match[1])
	if err != nil {
		return fallback
	}
	if f, ok := value.(float64); ok && !math.IsNaN(f) && !math.IsInf(f, 0) {
		return f
	}
	return fallback
}

func evaluateSwitchOrderedComparison(op string, lv, right any) bool {
	// An operand that does not parse as a number makes the clause a
	// non-match instead of an error: the comparison value comes
	// straight from the condition config and defaults to "" (the
	// component's check() only requires a branch target), so a
	// numeric variable against an empty or text value used to abort
	// the whole canvas run. Falling through to the next condition or
	// the else targets matches how the string operators already
	// tolerate unparseable operands.
	cmp, ok := compareSwitchNumbers(lv, right)
	if !ok {
		return false
	}
	switch op {
	case ">":
		return cmp > 0
	case "<":
		return cmp < 0
	case ">=":
		return cmp >= 0
	default:
		return cmp <= 0
	}
}

func evaluateSwitchStringOperator(op string, lv, right any) bool {
	// For the four string operators, coerce nil on either side to "".
	// In Python this avoids AttributeError on `.lower()`; in Go there's
	// no crash (fmt renders nil as "<nil>"), but Python's semantic —
	// where "foo" contains None is True — diverges from Go's "<nil>"
	// rendering. Coercing to "" aligns the Go port with Python.
	if lv == nil {
		lv = ""
	}
	if right == nil {
		right = ""
	}
	ls, rs := fmt.Sprintf("%v", lv), fmt.Sprintf("%v", right)
	switch op {
	case "contains":
		return common.ContainsFold(ls, rs)
	case "not contains":
		return !common.ContainsFold(ls, rs)
	case "start with":
		return strings.HasPrefix(strings.ToLower(ls), strings.ToLower(rs))
	default:
		return strings.HasSuffix(strings.ToLower(ls), strings.ToLower(rs))
	}
}

// leftValue resolves a {{...}} reference against state. References
// without braces are returned as a literal (matches ResolveTemplate's
// pre-check behavior).
func leftValue(left string, state *runtime.CanvasState) any {
	if left == "" {
		return ""
	}
	// If the caller supplied an un-resolved literal (no {{...}}), pass
	// it through unchanged so operators like "==" can compare against
	// the raw value (e.g. left="raw string" → returned as "raw string").
	if !runtime.VarRefPattern.MatchString(left) {
		return left
	}
	resolved, err := runtime.ResolveTemplateOperand(left, state)
	if err != nil {
		// On resolution failure, return the raw string so == can still
		// operate; we don't want a misconfigured ref to crash the run.
		return left
	}
	return resolved
}

func leftValueForEmpty(left string, state *runtime.CanvasState) any {
	if !runtime.VarRefPattern.MatchString(left) {
		return left
	}
	match := runtime.VarRefPattern.FindStringSubmatch(left)
	if len(match) < 2 {
		return left
	}
	value, err := state.GetVar(match[1])
	if err != nil {
		return left
	}
	return value
}

// equalValues compares two any values with a forgiving type coercion
// (string ↔ fmt-rendered, int ↔ float64). Returns false on type
// mismatches that don't coerce cleanly.
func equalValues(a, b any) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	// Stringify then compare — covers most canvas-DSL comparisons.
	return fmt.Sprintf("%v", a) == fmt.Sprintf("%v", b)
}

// equalFoldValues is the case-insensitive variant of equalValues.
// Used by the "==" / "!=" operators in evaluateClause so user-facing
// labels like "Hello" and "hello" compare equal (consistent with
// Categorize / Switch node semantics).
func equalFoldValues(a, b any) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	as := fmt.Sprintf("%v", a)
	bs := fmt.Sprintf("%v", b)
	// Numeric strings should still numeric-compare (so "1" == 1 holds
	// at the DSL level), but otherwise fall back to case-folded string
	// compare.
	if _, ok := numericize(as); ok {
		if _, ok2 := numericize(bs); ok2 {
			// Keep float64 operands as they are: %v renders their shortest
			// decimal form, which need not be the binary value that the
			// ordered operators compare.
			left, right := any(as), any(bs)
			if _, ok := a.(float64); ok {
				left = a
			}
			if _, ok := b.(float64); ok {
				right = b
			}
			cmp, _ := compareSwitchNumbers(left, right)
			return cmp == 0
		}
	}
	return strings.EqualFold(as, bs)
}

// compareSwitchNumbers orders two Switch operands numerically. ok is false
// when either operand is not a finite number, which ordered operators treat
// as a non-match.
//
// numericize rounds through float64, so distinct integers from 2^53 on can
// compare equal (and an ordered comparison of neighbours then reports no
// difference). When the float64 values are equal and at least that large,
// the exact decimal values decide the order instead. Float rounding is
// monotonic, so operands whose float64 values already differ keep that order.
func compareSwitchNumbers(a, b any) (int, bool) {
	af, aok := switchNumericFloat(a)
	bf, bok := switchNumericFloat(b)
	if !aok || !bok {
		return 0, false
	}
	switch {
	case af < bf:
		return -1, true
	case af > bf:
		return 1, true
	}
	if math.Abs(af) >= 1<<53 {
		ar, br := exactSwitchNumber(a), exactSwitchNumber(b)
		if ar != nil && br != nil {
			return ar.Cmp(br), true
		}
	}
	return 0, true
}

// switchNumericFloat applies numericize, and also accepts the integer kinds
// numericize leaves out: json.Number, which checkpoint restore keeps for
// integers outside float64's safe range, and uint64.
func switchNumericFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case json.Number:
		return numericize(x.String())
	case uint64:
		return numericize(strconv.FormatUint(x, 10))
	}
	return numericize(v)
}

// maxExactSwitchLiteral bounds the cost of exact rational parsing. Longer
// literals keep the float64 comparison.
const maxExactSwitchLiteral = 512

// exactSwitchNumber returns the exact value of a Switch operand that
// switchNumericFloat accepted. Numeric strings are parsed as decimals;
// other kinds go through runtime.ExactNumberRatio. It returns nil when the
// value cannot be represented exactly, so the caller keeps the float64 result.
func exactSwitchNumber(v any) *big.Rat {
	switch x := v.(type) {
	case string:
		if len(x) > maxExactSwitchLiteral {
			return nil
		}
		ratio, ok := new(big.Rat).SetString(x)
		if !ok {
			return nil
		}
		return ratio
	case json.Number:
		if len(x) > maxExactSwitchLiteral {
			return nil
		}
		return runtime.ExactNumberRatio(x)
	case uint64:
		return new(big.Rat).SetUint64(x)
	}
	return runtime.ExactNumberRatio(v)
}

// numericize attempts to convert v to float64. Returns ok=false if v
// is a string that doesn't parse as a number (e.g. an LLM response);
// numeric operators treat that as a non-match rather than an error.
func numericize(v any) (float64, bool) {
	var n float64
	switch x := v.(type) {
	case int:
		n = float64(x)
	case int64:
		n = float64(x)
	case float64:
		n = x
	case float32:
		n = float64(x)
	case string:
		f, err := strconv.ParseFloat(x, 64)
		if err != nil {
			return 0, false
		}
		n = f
	default:
		return 0, false
	}
	return n, !math.IsNaN(n) && !math.IsInf(n, 0)
}

// isEmptyValue reports whether a value is "empty" by the canvas DSL
// definition: nil, empty string, empty slice, empty map.
func isEmptyValue(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case string:
		return x == ""
	case []any:
		return len(x) == 0
	case map[string]any:
		return len(x) == 0
	}
	return false
}

func init() {
	Register(componentNameSwitch, NewSwitchComponent)
}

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
	"strings"
	"testing"

	"ragflow/internal/agent/canvas"
	"ragflow/internal/common"
	"ragflow/internal/entity"
)

// nextTargets extracts the _next field as a list of target cpn_ids.
// Switch.Invoke now returns _next as []any (list of strings) to
// support Python's multi-target "to" field.
func nextTargets(out map[string]any) []string {
	raw, ok := out["_next"]
	if !ok {
		return nil
	}
	switch v := raw.(type) {
	case []any:
		targets := make([]string, 0, len(v))
		for _, item := range v {
			if s, ok := item.(string); ok && s != "" {
				targets = append(targets, s)
			}
		}
		return targets
	case string:
		if v != "" {
			return []string{v}
		}
		return nil
	}
	return nil
}

// TestSwitch_AndMatches: a single-condition AND group with a sys
// reference that matches the state must route to "matched_0" (the
// fallback name when no explicit "to" is provided).
func TestSwitch_AndMatches(t *testing.T) {
	s, _ := NewSwitchComponent(nil)
	state := canvas.NewCanvasState("run-1", "task-1")
	state.Sys["x"] = "yes"
	ctx := withStateForTest(t.Context(), state)

	inputs := map[string]any{
		"conditions": []any{
			map[string]any{
				"op": "and",
				"clauses": []any{
					map[string]any{"left": "{{sys.x}}", "op": "==", "right": "yes"},
				},
			},
		},
		"default": "fallback",
	}
	out, err := s.Invoke(ctx, nil, inputs)
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	targets := nextTargets(out)
	if len(targets) != 1 || targets[0] != "matched_0" {
		t.Errorf("_next: got %v, want [\"matched_0\"]", targets)
	}
}

// TestSwitch_OrMatches: an OR group with one false clause and one
// true clause must match. Also covers explicit "to" routing and
// multi-clause groups.
func TestSwitch_OrMatches(t *testing.T) {
	s, _ := NewSwitchComponent(nil)
	state := canvas.NewCanvasState("run-2", "task-2")
	state.Sys["score"] = "85"
	state.Sys["flag"] = "no"
	ctx := withStateForTest(t.Context(), state)

	inputs := map[string]any{
		"conditions": []any{
			// First group: AND of two clauses, both must be true.
			// score != "85" is false → AND fails → no match.
			map[string]any{
				"op": "and",
				"clauses": []any{
					map[string]any{"left": "{{sys.score}}", "op": "==", "right": "100"},
					map[string]any{"left": "{{sys.flag}}", "op": "==", "right": "yes"},
				},
			},
			// Second group: OR; first clause is false but second
			// is true → match → route to "match_route".
			map[string]any{
				"op": "or",
				"to": "match_route",
				"clauses": []any{
					map[string]any{"left": "{{sys.flag}}", "op": "==", "right": "yes"},
					map[string]any{"left": "{{sys.score}}", "op": "==", "right": "85"},
				},
			},
		},
		"default": "fallback",
	}
	out, err := s.Invoke(ctx, nil, inputs)
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	targets := nextTargets(out)
	if len(targets) != 1 || targets[0] != "match_route" {
		t.Errorf("_next: got %v, want [\"match_route\"]", targets)
	}
}

// TestSwitch_DefaultFallback: when no condition matches, the default
// cpn_id from inputs["default"] is returned.
func TestSwitch_DefaultFallback(t *testing.T) {
	s, _ := NewSwitchComponent(nil)
	state := canvas.NewCanvasState("run-3", "task-3")
	state.Sys["x"] = "no"
	ctx := withStateForTest(t.Context(), state)

	inputs := map[string]any{
		"conditions": []any{
			map[string]any{
				"op": "and",
				"clauses": []any{
					map[string]any{"left": "{{sys.x}}", "op": "==", "right": "yes"},
				},
			},
		},
		"default": "fallback_0",
	}
	out, err := s.Invoke(ctx, nil, inputs)
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	targets := nextTargets(out)
	if len(targets) != 1 || targets[0] != "fallback_0" {
		t.Errorf("_next: got %v, want [\"fallback_0\"]", targets)
	}
}

func TestSwitch_LegacyEndCpnIDsFallback(t *testing.T) {
	s, _ := NewSwitchComponent(nil)
	state := canvas.NewCanvasState("run-end-cpn", "task-end-cpn")
	state.Sys["x"] = "no"
	ctx := withStateForTest(t.Context(), state)

	inputs := map[string]any{
		"conditions": []any{
			map[string]any{
				"logical_operator": "and",
				"items": []any{
					map[string]any{"cpn_id": "sys.x", "operator": "=", "value": "yes"},
				},
			},
		},
		"end_cpn_ids": []any{"legacy_fallback"},
	}
	out, err := s.Invoke(ctx, nil, inputs)
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	targets := nextTargets(out)
	if len(targets) != 1 || targets[0] != "legacy_fallback" {
		t.Errorf("_next: got %v, want [\"legacy_fallback\"]", targets)
	}
}

// TestSwitch_LegacyEndCpnIDsMultiTargetFallback pins #22314: the
// "ELSE"/"Other" branch (end_cpn_ids) fans out to every configured
// target. The matched-condition path returns every "to" target, and
// the scheduler side (makeSwitchBranchCondition) fires every
// whitelisted entry of a multi-element _next list.
func TestSwitch_LegacyEndCpnIDsMultiTargetFallback(t *testing.T) {
	s, _ := NewSwitchComponent(nil)
	state := canvas.NewCanvasState("run-else-multi", "task-else-multi")
	state.Sys["query"] = "nothing matches"
	ctx := withStateForTest(t.Context(), state)

	inputs := map[string]any{
		"conditions": []any{
			map[string]any{
				"logical_operator": "and",
				"items": []any{
					map[string]any{"cpn_id": "sys.query", "operator": "contains", "value": "X"},
				},
				"to": []any{"Message:1"},
			},
		},
		"end_cpn_ids": []any{"Retrieval:A", "Retrieval:B"},
	}
	out, err := s.Invoke(ctx, nil, inputs)
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	targets := nextTargets(out)
	if len(targets) != 2 || targets[0] != "Retrieval:A" || targets[1] != "Retrieval:B" {
		t.Errorf("_next: got %v, want [\"Retrieval:A\", \"Retrieval:B\"] (the ELSE branch must route to every end_cpn_ids entry, in order)", targets)
	}
}

// TestSwitch_DefaultParamWinsOverEndCpnIDs pins the precedence between
// the two no-match sources: an explicit "default" cpn_id (v1 DSL) beats
// the legacy end_cpn_ids list and stays a single target.
func TestSwitch_DefaultParamWinsOverEndCpnIDs(t *testing.T) {
	s, _ := NewSwitchComponent(nil)
	state := canvas.NewCanvasState("run-else-precedence", "task-else-precedence")
	state.Sys["query"] = "nothing matches"
	ctx := withStateForTest(t.Context(), state)

	inputs := map[string]any{
		"conditions": []any{
			map[string]any{
				"logical_operator": "and",
				"items": []any{
					map[string]any{"cpn_id": "sys.query", "operator": "contains", "value": "X"},
				},
				"to": []any{"Message:1"},
			},
		},
		"default":     "explicit_default",
		"end_cpn_ids": []any{"Retrieval:A", "Retrieval:B"},
	}
	out, err := s.Invoke(ctx, nil, inputs)
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	targets := nextTargets(out)
	if len(targets) != 1 || targets[0] != "explicit_default" {
		t.Errorf("_next: got %v, want [\"explicit_default\"] (explicit default must take precedence over end_cpn_ids)", targets)
	}
}

// TestSwitch_LegacyEndCpnIDsStringSliceAndEmptyFallback covers the two
// remaining shapes of switchDefaultTargets: a []string end_cpn_ids
// (typed-DSL form) routes to every entry, and a fully-empty
// configuration keeps the legacy single-empty-string _next shape so
// the scheduler still sees "no successor" (makeSwitchBranchCondition
// skips empty entries).
func TestSwitch_LegacyEndCpnIDsStringSliceAndEmptyFallback(t *testing.T) {
	state := canvas.NewCanvasState("run-else-shapes", "task-else-shapes")
	state.Sys["x"] = "no"
	ctx := withStateForTest(t.Context(), state)
	conditions := []any{
		map[string]any{
			"op": "and",
			"clauses": []any{
				map[string]any{"left": "{{sys.x}}", "op": "==", "right": "yes"},
			},
		},
	}

	t.Run("string slice routes to every entry", func(t *testing.T) {
		s, _ := NewSwitchComponent(map[string]any{
			"conditions":  conditions,
			"end_cpn_ids": []string{"Retrieval:A", "Retrieval:B"},
		})
		out, err := s.Invoke(ctx, nil, nil)
		if err != nil {
			t.Fatalf("Invoke: %v", err)
		}
		targets := nextTargets(out)
		if len(targets) != 2 || targets[0] != "Retrieval:A" || targets[1] != "Retrieval:B" {
			t.Errorf("_next: got %v, want [\"Retrieval:A\", \"Retrieval:B\"]", targets)
		}
	})

	t.Run("all-empty entries keep the legacy no-successor shape", func(t *testing.T) {
		s, _ := NewSwitchComponent(map[string]any{
			"conditions":  conditions,
			"end_cpn_ids": []any{"", ""},
		})
		out, err := s.Invoke(ctx, nil, nil)
		if err != nil {
			t.Fatalf("Invoke: %v", err)
		}
		raw, ok := out["_next"].([]any)
		if !ok || len(raw) != 1 || raw[0] != "" {
			t.Errorf("_next: got %v, want [\"\"] (legacy empty shape)", out["_next"])
		}
	})
}

// TestSwitch_ContainsAndEmpty covers two operators that are easy to
// regress: "contains" (substring match) and "empty" (nil/empty test).
func TestSwitch_ContainsAndEmpty(t *testing.T) {
	s, _ := NewSwitchComponent(nil)
	state := canvas.NewCanvasState("run-4", "task-4")
	state.Sys["body"] = "hello world"
	state.Sys["opt"] = ""
	ctx := withStateForTest(t.Context(), state)

	inputs := map[string]any{
		"conditions": []any{
			map[string]any{
				"op": "and",
				"clauses": []any{
					map[string]any{"left": "{{sys.body}}", "op": "contains", "right": "world"},
					map[string]any{"left": "{{sys.opt}}", "op": "empty"},
				},
			},
		},
		"default": "x",
	}
	out, err := s.Invoke(ctx, nil, inputs)
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	targets := nextTargets(out)
	if len(targets) != 1 || targets[0] != "matched_0" {
		t.Errorf("_next: got %v, want [\"matched_0\"]", targets)
	}
}

func TestSwitch_LegacyConditionsAndArrayTo(t *testing.T) {
	s, _ := NewSwitchComponent(map[string]any{
		"conditions": []any{
			map[string]any{
				"logical_operator": "and",
				"items": []any{
					map[string]any{
						"cpn_id":   "UserFillUp:Menu@demo",
						"operator": "=",
						"value":    "loop",
					},
				},
				"to": []any{"Loop:InputUntil1"},
			},
		},
		"default": "Message:Help",
	})
	state := canvas.NewCanvasState("run-legacy", "task-legacy")
	state.SetVar("UserFillUp:Menu", "demo", "loop")
	ctx := withStateForTest(t.Context(), state)

	out, err := s.Invoke(ctx, nil, nil)
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	targets := nextTargets(out)
	if len(targets) != 1 || targets[0] != "Loop:InputUntil1" {
		t.Errorf("_next: got %v, want [\"Loop:InputUntil1\"]", targets)
	}
}

func TestSwitch_EmptyConditionUsesLatestExplicitBeginInput(t *testing.T) {
	begin, _ := NewBeginComponent(map[string]any{
		"inputs": map[string]any{"a": map[string]any{}},
	})
	switchNode, _ := NewSwitchComponent(map[string]any{
		"conditions": []any{
			map[string]any{
				"logical_operator": "and",
				"items": []any{
					map[string]any{"cpn_id": "begin@a", "operator": "empty"},
				},
				"to": []any{"if_target"},
			},
		},
		"end_cpn_ids": []any{"else_target"},
	})
	state := canvas.NewCanvasState("run-begin-switch", "task-begin-switch")
	ctx := withStateForTest(t.Context(), state)

	for _, tc := range []struct {
		name  string
		value string
		want  string
	}{
		{name: "non-empty", value: "hello", want: "else_target"},
		{name: "empty", value: "", want: "if_target"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			beginOut, err := begin.Invoke(ctx, nil, map[string]any{"query": map[string]any{"a": tc.value}})
			if err != nil {
				t.Fatalf("Begin.Invoke: %v", err)
			}
			state.SetVar("begin", "a", beginOut["a"])
			out, err := switchNode.Invoke(ctx, nil, nil)
			if err != nil {
				t.Fatalf("Switch.Invoke: %v", err)
			}
			targets := nextTargets(out)
			if len(targets) != 1 || targets[0] != tc.want {
				t.Fatalf("_next = %v, want [%q]", targets, tc.want)
			}
		})
	}
}

// TestSwitch_NilUpstreamContainsEmptyNeedleMatches ports the
// regression covered by python PR #16320: when an upstream
// component yields nil and the configured value is the empty
// string, the "contains" operator must match (Python semantics
// after the fix: "" in "anything"). Pre-fix Python crashed with
// AttributeError; pre-port Go returned false because fmt rendered
// nil as "<nil>" instead of "". The fix coerces nil → "" before
// formatting, restoring parity with the Python workflow.
func TestSwitch_NilUpstreamContainsEmptyNeedleMatches(t *testing.T) {
	s, _ := NewSwitchComponent(nil)
	state := canvas.NewCanvasState("run-nil-contains", "task-nil-contains")
	state.Sys["answer"] = nil
	ctx := withStateForTest(t.Context(), state)

	inputs := map[string]any{
		"conditions": []any{
			map[string]any{
				"op": "and",
				"to": []any{"case_target"},
				"clauses": []any{
					map[string]any{"left": "{{sys.answer}}", "op": "contains", "right": ""},
				},
			},
		},
		"default": "else_target",
	}
	out, err := s.Invoke(ctx, nil, inputs)
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	targets := nextTargets(out)
	if len(targets) != 1 || targets[0] != "case_target" {
		t.Errorf("_next: got %v, want [\"case_target\"] (nil coerced to \"\" should match empty needle)", targets)
	}
}

// TestSwitch_NilUpstreamContainsNonEmptyDoesNotMatch verifies
// the inverse: nil coerced to "" still must NOT match a
// non-empty needle (we only coerce, we don't synthesize a match).
func TestSwitch_NilUpstreamContainsNonEmptyDoesNotMatch(t *testing.T) {
	s, _ := NewSwitchComponent(nil)
	state := canvas.NewCanvasState("run-nil-needle", "task-nil-needle")
	state.Sys["answer"] = nil
	ctx := withStateForTest(t.Context(), state)

	inputs := map[string]any{
		"conditions": []any{
			map[string]any{
				"op": "and",
				"to": []any{"case_target"},
				"clauses": []any{
					map[string]any{"left": "{{sys.answer}}", "op": "contains", "right": "foo"},
				},
			},
		},
		"default": "else_target",
	}
	out, err := s.Invoke(ctx, nil, inputs)
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	targets := nextTargets(out)
	if len(targets) != 1 || targets[0] != "else_target" {
		t.Errorf("_next: got %v, want [\"else_target\"] (\"\" does not contain \"foo\")", targets)
	}
}

// TestSwitch_NilValueContainsDoesNotRaise mirrors python test
// "test_switch_none_value_contains_does_not_raise": the configured
// value can also be nil and the operator must not crash. With
// nil coerced to "" on both sides, "foobar" contains "" matches.
func TestSwitch_NilValueContainsDoesNotRaise(t *testing.T) {
	s, _ := NewSwitchComponent(nil)
	state := canvas.NewCanvasState("run-nil-value", "task-nil-value")
	state.Sys["answer"] = "foobar"
	ctx := withStateForTest(t.Context(), state)

	inputs := map[string]any{
		"conditions": []any{
			map[string]any{
				"op": "and",
				"to": []any{"case_target"},
				"clauses": []any{
					map[string]any{"left": "{{sys.answer}}", "op": "contains", "right": nil},
				},
			},
		},
		"default": "else_target",
	}
	out, err := s.Invoke(ctx, nil, inputs)
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	targets := nextTargets(out)
	if len(targets) != 1 || targets[0] != "case_target" {
		t.Errorf("_next: got %v, want [\"case_target\"] (nil value coerced to \"\" matches any string)", targets)
	}
}

// TestSwitch_NilUpstreamStartWithEndWithDoNotCrash guards the
// remaining two string operators covered by PR #16320. They were
// crash-prone in Python for the same reason; in Go they don't
// crash but the nil → "" coercion still applies, so a nil
// upstream with an empty prefix/suffix must match (rather than
// being rendered as "<nil>" and silently missing).
func TestSwitch_NilUpstreamStartWithEndWithDoNotCrash(t *testing.T) {
	s, _ := NewSwitchComponent(nil)
	state := canvas.NewCanvasState("run-nil-start-end", "task-nil-start-end")
	state.Sys["answer"] = nil
	ctx := withStateForTest(t.Context(), state)

	for _, tc := range []struct {
		name string
		op   string
	}{
		{name: "start with", op: "start with"},
		{name: "end with", op: "end with"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			inputs := map[string]any{
				"conditions": []any{
					map[string]any{
						"op": "and",
						"to": []any{"case_target"},
						"clauses": []any{
							map[string]any{"left": "{{sys.answer}}", "op": tc.op, "right": ""},
						},
					},
				},
				"default": "else_target",
			}
			out, err := s.Invoke(ctx, nil, inputs)
			if err != nil {
				t.Fatalf("Invoke: %v", err)
			}
			targets := nextTargets(out)
			if len(targets) != 1 || targets[0] != "case_target" {
				t.Errorf("_next: got %v, want [\"case_target\"] (nil coerced to \"\" %s \"\")", targets, tc.op)
			}
		})
	}
}

// TestSwitch_MultiTargetTo verifies that Switch returns all cpn_ids
// from a multi-element "to" field. This mirrors Python's behavior
// where a condition can route to multiple downstream nodes
// simultaneously (e.g. "data_ops" → ["DataOperations:UpdateSample",
// "ListOperations:Top2"]).
func TestSwitch_MultiTargetTo(t *testing.T) {
	s, _ := NewSwitchComponent(nil)
	state := canvas.NewCanvasState("run-multi", "task-multi")
	state.SetVar("UserFillUp:Menu", "demo", "data_ops")
	ctx := withStateForTest(t.Context(), state)

	inputs := map[string]any{
		"conditions": []any{
			map[string]any{
				"logical_operator": "and",
				"items": []any{
					map[string]any{
						"cpn_id":   "UserFillUp:Menu@demo",
						"operator": "=",
						"value":    "data_ops",
					},
				},
				"to": []any{"DataOperations:UpdateSample", "CodeExec:FunnyBronsShare"},
			},
		},
		"default": "Message:Help",
	}
	out, err := s.Invoke(ctx, nil, inputs)
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	targets := nextTargets(out)
	if len(targets) != 2 || targets[0] != "DataOperations:UpdateSample" || targets[1] != "CodeExec:FunnyBronsShare" {
		t.Errorf("_next: got %v, want [\"DataOperations:UpdateSample\", \"CodeExec:FunnyBronsShare\"]", targets)
	}
}

// TestSwitch_EmptyAndConditionFallsThrough guards PR #15644 port:
// an "and" condition with no clauses (or all clauses filtered out
// by the legacy normaliser) must NOT match. Previously the empty
// `clauses` short-circuit returned `true` (vacuously), routing the
// Switch to the empty group's `to` target before reaching the
// default / end_cpn_ids branch.
func TestSwitch_EmptyAndConditionFallsThrough(t *testing.T) {
	s, _ := NewSwitchComponent(nil)
	state := canvas.NewCanvasState("run-empty-and", "task-1")
	ctx := withStateForTest(t.Context(), state)

	// Empty clauses: must not match. Should fall through to default.
	inputs := map[string]any{
		"conditions": []any{
			map[string]any{
				"op":      "and",
				"clauses": []any{},
				"to":      "WRONG_TARGET",
			},
		},
		"default": "DEFAULT",
	}
	out, err := s.Invoke(ctx, nil, inputs)
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	targets := nextTargets(out)
	for _, tgt := range targets {
		if tgt == "WRONG_TARGET" {
			t.Errorf("empty and-condition must not match, but Switch routed to %q", tgt)
		}
	}
}

// TestSwitch_LegacyEmptyItemsFallsThrough covers the legacy
// "logical_operator" / "items" form, where every item has an
// empty `cpn_id` (the bug scenario from the Python PR: items
// list non-empty but every item skipped, so clauses is empty).
func TestSwitch_LegacyEmptyItemsFallsThrough(t *testing.T) {
	s, _ := NewSwitchComponent(nil)
	state := canvas.NewCanvasState("run-legacy-empty", "task-1")
	ctx := withStateForTest(t.Context(), state)

	inputs := map[string]any{
		"conditions": []any{
			map[string]any{
				"logical_operator": "and",
				"items": []any{
					map[string]any{"cpn_id": "", "operator": "contains", "value": "x"},
				},
				"to": "WRONG_TARGET",
			},
		},
		"default": "DEFAULT",
	}
	out, err := s.Invoke(ctx, nil, inputs)
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	targets := nextTargets(out)
	for _, tgt := range targets {
		if tgt == "WRONG_TARGET" {
			t.Errorf("all-skipped and-condition must not match, but Switch routed to %q", tgt)
		}
	}
}

// TestSwitch_LegacyIncompleteItemFallsThrough covers the row the
// front end's "Add" button creates: it appends `{operator}` and nothing
// else, so `cpn_id` and `value` are absent until the user fills them in.
// Python skips such an item (`if not item["cpn_id"]: continue`), leaving
// the group with no clause, which cannot match. Go appended the clause
// anyway, and "" compared against "" satisfies contains, "=" and empty,
// so the run was routed to a branch whose condition was never configured.
func TestSwitch_LegacyIncompleteItemFallsThrough(t *testing.T) {
	cases := []struct {
		name  string
		item  map[string]any
		state func(*canvas.CanvasState)
	}{
		{
			name: "contains without value",
			item: map[string]any{"operator": "contains"},
		},
		{
			name: "equals an empty value",
			item: map[string]any{"operator": "=", "value": ""},
		},
		{
			name: "empty operator",
			item: map[string]any{"operator": "empty"},
		},
		{
			name: "not empty operator",
			item: map[string]any{"operator": "not empty"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := NewSwitchComponent(nil)
			state := canvas.NewCanvasState("run-legacy-incomplete", "task-1")
			ctx := withStateForTest(t.Context(), state)

			inputs := map[string]any{
				"conditions": []any{
					map[string]any{
						"logical_operator": "and",
						"items":            []any{tc.item},
						"to":               []any{"WRONG_TARGET"},
					},
				},
				"default": "DEFAULT",
			}
			out, err := s.Invoke(ctx, nil, inputs)
			if err != nil {
				t.Fatalf("Invoke: %v", err)
			}
			targets := nextTargets(out)
			if len(targets) != 1 || targets[0] != "DEFAULT" {
				t.Errorf("an item with no operand reference must not match, got _next = %v, want [\"DEFAULT\"]", targets)
			}
		})
	}
}

// TestSwitch_IncompleteItemDoesNotDisableSiblingClauses pins that skipping an
// incomplete row leaves a sibling, fully configured clause in force — the skip
// must not short-circuit the whole group.
func TestSwitch_IncompleteItemDoesNotDisableSiblingClauses(t *testing.T) {
	s, _ := NewSwitchComponent(nil)
	state := canvas.NewCanvasState("run-legacy-mixed", "task-1")
	state.Sys["greeting"] = "hello world"
	ctx := withStateForTest(t.Context(), state)

	inputs := map[string]any{
		"conditions": []any{
			map[string]any{
				"logical_operator": "and",
				"items": []any{
					map[string]any{"operator": "contains"},
					map[string]any{"cpn_id": "sys.greeting", "operator": "contains", "value": "hello"},
				},
				"to": []any{"CORRECT_TARGET"},
			},
		},
		"default": "DEFAULT",
	}
	out, err := s.Invoke(ctx, nil, inputs)
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	targets := nextTargets(out)
	if len(targets) != 1 || targets[0] != "CORRECT_TARGET" {
		t.Errorf("skipping the incomplete item must leave the real clause in force, got _next = %v", targets)
	}
}

// TestSwitch_SatisfiedAndConditionStillRoutes is the negative
// control: a genuinely satisfied "and" condition MUST still match
// after the fix. Without this guard, a refactor that breaks the
// real all() path would slip through.
func TestSwitch_SatisfiedAndConditionStillRoutes(t *testing.T) {
	s, _ := NewSwitchComponent(nil)
	state := canvas.NewCanvasState("run-and-ok", "task-1")
	state.Sys["greeting"] = "hello world"
	ctx := withStateForTest(t.Context(), state)

	inputs := map[string]any{
		"conditions": []any{
			map[string]any{
				"logical_operator": "and",
				"items": []any{
					map[string]any{"cpn_id": "sys.greeting", "operator": "contains", "value": "hello"},
				},
				"to": "CORRECT_TARGET",
			},
		},
		"default": "DEFAULT",
	}
	out, err := s.Invoke(ctx, nil, inputs)
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	targets := nextTargets(out)
	if len(targets) == 0 {
		t.Fatalf("expected non-empty _next, got nothing (out=%v)", out)
	}
	found := false
	for _, tgt := range targets {
		if tgt == "CORRECT_TARGET" {
			found = true
		}
	}
	if !found {
		t.Errorf("satisfied and-condition must route to CORRECT_TARGET, got %v", targets)
	}
}

// TestSwitch_NumericOperatorUnparseableOperandFallsThrough pins #19416: the
// comparison value comes straight from the condition config and defaults to
// "" (check() only requires a branch target), so a numeric variable compared
// with an empty or non-numeric value must be a non-match that falls through
// to the default — not an error that aborts the canvas run. The == case is
// already safe via equalFoldValues; the ordered operators are the fix.
func TestSwitch_NumericOperatorUnparseableOperandFallsThrough(t *testing.T) {
	cases := []struct {
		name  string
		op    string
		value any
	}{
		{name: "empty value", op: ">", value: ""},
		{name: "text value", op: ">", value: "abc"},
		{name: "less than empty", op: "<", value: ""},
		{name: "gte text", op: ">=", value: "high"},
		{name: "lte nil", op: "<=", value: nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s, _ := NewSwitchComponent(nil)
			state := canvas.NewCanvasState("run-num", "task-num")
			state.Sys["score"] = 5
			ctx := withStateForTest(t.Context(), state)

			inputs := map[string]any{
				"conditions": []any{
					map[string]any{
						"op": "and",
						"clauses": []any{
							map[string]any{"left": "{{sys.score}}", "op": c.op, "right": c.value},
						},
						"to": "numeric_target",
					},
				},
				"default": "fallback",
			}
			out, err := s.Invoke(ctx, nil, inputs)
			if err != nil {
				t.Fatalf("Invoke must not fail on an unparseable comparison value: %v", err)
			}
			targets := nextTargets(out)
			if len(targets) != 1 || targets[0] != "fallback" {
				t.Errorf("unparseable operand must fall through to the default, got %v", targets)
			}
		})
	}
}

// TestSwitch_NumericOperatorsStillCompare verifies the ordered operators
// keep working when both operands parse, so the fall-through change cannot
// regress the matching path.
func TestSwitch_NumericOperatorsStillCompare(t *testing.T) {
	cases := []struct {
		name  string
		op    string
		right any
		want  bool
	}{
		{name: "5 > 3", op: ">", right: 3, want: true},
		{name: "5 > 9", op: ">", right: 9, want: false},
		{name: "5 < 9", op: "<", right: 9, want: true},
		{name: "5 >= 5", op: ">=", right: 5, want: true},
		{name: "5 <= 4", op: "<=", right: 4, want: false},
		{name: "numeric string right", op: ">", right: "4", want: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s, _ := NewSwitchComponent(nil)
			state := canvas.NewCanvasState("run-num2", "task-num2")
			state.Sys["score"] = 5
			ctx := withStateForTest(t.Context(), state)

			inputs := map[string]any{
				"conditions": []any{
					map[string]any{
						"op": "and",
						"clauses": []any{
							map[string]any{"left": "{{sys.score}}", "op": c.op, "right": c.right},
						},
						"to": "numeric_target",
					},
				},
				"default": "fallback",
			}
			out, err := s.Invoke(ctx, nil, inputs)
			if err != nil {
				t.Fatalf("Invoke: %v", err)
			}
			targets := nextTargets(out)
			matched := len(targets) == 1 && targets[0] == "numeric_target"
			if matched != c.want {
				t.Errorf("5 %s %v: routed %v, want match=%v", c.op, c.right, targets, c.want)
			}
		})
	}
}

// TestSwitch_WholeReferenceComparesValue: a clause whose left side is a whole
// {{...}} reference must compare the referenced value, not its JSON text, so
// an equal array-valued right side selects the branch. Numeric and
// case-insensitive equality keep working.
func TestSwitch_WholeReferenceComparesValue(t *testing.T) {
	for _, tc := range []struct {
		name  string
		left  string
		op    string
		right any
		want  string
	}{
		{"list ==", "{{begin_0@tags}}", "==", []any{"a", "b"}, "match_route"},
		{"list !=", "{{begin_0@tags}}", "!=", []any{"a", "b"}, "fallback"},
		{"number == exponent", "{{begin_0@n}}", "==", "1.234567e+06", "match_route"},
		{"number == decimal", "{{begin_0@n}}", "==", "1234567", "match_route"},
		{"string case-insensitive", "{{begin_0@name}}", "==", "hello", "match_route"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := NewSwitchComponent(nil)
			state := canvas.NewCanvasState("run-whole-ref", "task-whole-ref")
			state.Outputs["begin_0"] = map[string]any{
				"tags": []any{"a", "b"},
				"n":    float64(1234567),
				"name": "Hello",
			}
			ctx := withStateForTest(t.Context(), state)

			inputs := map[string]any{
				"conditions": []any{
					map[string]any{
						"op": "and",
						"to": "match_route",
						"clauses": []any{
							map[string]any{"left": tc.left, "op": tc.op, "right": tc.right},
						},
					},
				},
				"default": "fallback",
			}
			out, err := s.Invoke(ctx, nil, inputs)
			if err != nil {
				t.Fatalf("Invoke: %v", err)
			}
			if targets := nextTargets(out); len(targets) != 1 || targets[0] != tc.want {
				t.Errorf("_next: got %v, want [%q]", targets, tc.want)
			}
		})
	}
}

// TestSwitch_PreservedNumberAndLiteralText: a json.Number reference (how
// QueritSearch exposes json.search_id) works with the ordering operators and
// compares exactly, and text around a reference stays part of the operand.
func TestSwitch_PreservedNumberAndLiteralText(t *testing.T) {
	for _, tc := range []struct {
		name  string
		left  string
		op    string
		right any
		want  string
	}{
		{"json number > 0", "{{search_0@json.search_id}}", ">", "0", "match_route"},
		{"json number >= itself", "{{search_0@json.search_id}}", ">=", "11099848653006015581", "match_route"},
		{"json number < next id", "{{search_0@json.search_id}}", "<", "11099848653006015582", "match_route"},
		{"json number <= previous id", "{{search_0@json.search_id}}", "<=", "11099848653006015580", "fallback"},
		{"json number == previous id", "{{search_0@json.search_id}}", "==", "11099848653006015580", "fallback"},
		{"json number == itself", "{{search_0@json.search_id}}", "==", "11099848653006015581", "match_route"},
		{"literal spaces ==", " {{begin_0@word}} ", "==", "cat", "fallback"},
		{"literal spaces == spaced", " {{begin_0@word}} ", "==", " cat ", "match_route"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := NewSwitchComponent(nil)
			state := canvas.NewCanvasState("run-json-number", "task-json-number")
			state.Outputs["search_0"] = map[string]any{
				"json": map[string]any{"search_id": json.Number("11099848653006015581")},
			}
			state.Outputs["begin_0"] = map[string]any{"word": "cat"}
			ctx := withStateForTest(t.Context(), state)

			inputs := map[string]any{
				"conditions": []any{
					map[string]any{
						"op": "and",
						"to": "match_route",
						"clauses": []any{
							map[string]any{"left": tc.left, "op": tc.op, "right": tc.right},
						},
					},
				},
				"default": "fallback",
			}
			out, err := s.Invoke(ctx, nil, inputs)
			if err != nil {
				t.Fatalf("Invoke: %v", err)
			}
			if targets := nextTargets(out); len(targets) != 1 || targets[0] != tc.want {
				t.Errorf("_next: got %v, want [%q]", targets, tc.want)
			}
		})
	}
}

// TestSwitch_FloatOperandsCompareAsDecimals: a float reference and a float
// right operand with the same value compare equal for every operator, even
// though the reference renders as decimal text.
func TestSwitch_FloatOperandsCompareAsDecimals(t *testing.T) {
	for _, tc := range []struct {
		name  string
		op    string
		right any
		want  string
	}{
		{"== float", "==", 0.1, "match_route"},
		{">= float", ">=", 0.1, "match_route"},
		{"<= float", "<=", 0.1, "match_route"},
		{"< float", "<", 0.1, "fallback"},
		{"> float", ">", 0.1, "fallback"},
		{"< larger float", "<", 0.2, "match_route"},
		{">= string", ">=", "0.1", "match_route"},
		{"< string", "<", "0.1", "fallback"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := NewSwitchComponent(nil)
			state := canvas.NewCanvasState("run-float", "task-float")
			state.Outputs["begin_0"] = map[string]any{"n": 0.1}
			ctx := withStateForTest(t.Context(), state)

			inputs := map[string]any{
				"conditions": []any{
					map[string]any{
						"op": "and",
						"to": "match_route",
						"clauses": []any{
							map[string]any{"left": "{{begin_0@n}}", "op": tc.op, "right": tc.right},
						},
					},
				},
				"default": "fallback",
			}
			out, err := s.Invoke(ctx, nil, inputs)
			if err != nil {
				t.Fatalf("Invoke: %v", err)
			}
			if targets := nextTargets(out); len(targets) != 1 || targets[0] != tc.want {
				t.Errorf("_next: got %v, want [%q]", targets, tc.want)
			}
		})
	}
}

// TestSwitch_IntegralFloatThreshold: an integer threshold stored as an exact
// float64 (how the DSL reloads a numeric right operand) compares as that
// integer, against a string reference and against a float reference, also
// past 1e21.
func TestSwitch_IntegralFloatThreshold(t *testing.T) {
	p60, p70 := float64(1<<60), math.Ldexp(1, 70)
	for _, tc := range []struct {
		name  string
		left  string
		op    string
		right any
		want  string
	}{
		{"string id == float", "{{begin_0@id}}", "==", p60, "match_route"},
		{"string id >= float", "{{begin_0@id}}", ">=", p60, "match_route"},
		{"string id < float", "{{begin_0@id}}", "<", p60, "fallback"},
		{"string id != float", "{{begin_0@id}}", "!=", p60, "fallback"},
		{"string id == rounded text", "{{begin_0@id}}", "==", "1152921504606847000", "fallback"},
		{"float ref == digits", "{{begin_0@p70}}", "==", "1180591620717411303424", "match_route"},
		{"float ref >= float", "{{begin_0@p70}}", ">=", p70, "match_route"},
		{"float ref < float", "{{begin_0@p70}}", "<", p70, "fallback"},
		{"float ref contains digits", "{{begin_0@small}}", "contains", "234", "match_route"},
		{"huge exponent >", "{{begin_0@id}}", ">", "1e10000", "fallback"},
		{"huge exponent <", "{{begin_0@id}}", "<", "1e10000", "fallback"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := NewSwitchComponent(nil)
			state := canvas.NewCanvasState("run-int-threshold", "task-int-threshold")
			state.Outputs["begin_0"] = map[string]any{
				"id":    "1152921504606846976",
				"p70":   p70,
				"small": float64(1234567),
			}
			ctx := withStateForTest(t.Context(), state)

			inputs := map[string]any{
				"conditions": []any{
					map[string]any{
						"op": "and",
						"to": "match_route",
						"clauses": []any{
							map[string]any{"left": tc.left, "op": tc.op, "right": tc.right},
						},
					},
				},
				"default": "fallback",
			}
			out, err := s.Invoke(ctx, nil, inputs)
			if err != nil {
				t.Fatalf("Invoke: %v", err)
			}
			if targets := nextTargets(out); len(targets) != 1 || targets[0] != tc.want {
				t.Errorf("_next: got %v, want [%q]", targets, tc.want)
			}
		})
	}
}

// TestSwitch_NumericTextOperatorsAndFloatFallback: the string operators
// format both operands the same way, so a number reference and an unquoted
// numeric right operand (reloaded as float64) with the same value agree.
// Ordering keeps the float fallback on the rendered text for values the
// exact path rejects ("01", "+0.1").
func TestSwitch_NumericTextOperatorsAndFloatFallback(t *testing.T) {
	for _, tc := range []struct {
		name  string
		left  string
		op    string
		right any
		want  string
	}{
		{"contains same number", "{{begin_0@n}}", "contains", float64(1234567), "match_route"},
		{"not contains same number", "{{begin_0@n}}", "not contains", float64(1234567), "fallback"},
		{"start with same number", "{{begin_0@n}}", "start with", float64(1234567), "match_route"},
		{"end with same number", "{{begin_0@n}}", "end with", float64(1234567), "match_route"},
		{"contains 2^60", "{{begin_0@id}}", "contains", float64(1 << 60), "match_route"},
		{"int32 < 01", "{{begin_0@zero}}", "<", "01", "match_route"},
		{"float32 <= +0.1", "{{begin_0@f32}}", "<=", "+0.1", "match_route"},
		{"float32 >= +0.1", "{{begin_0@f32}}", ">=", "+0.1", "match_route"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := NewSwitchComponent(nil)
			state := canvas.NewCanvasState("run-num-text", "task-num-text")
			state.Outputs["begin_0"] = map[string]any{
				"n":    float64(1234567),
				"id":   float64(1 << 60),
				"zero": int32(0),
				"f32":  float32(0.1),
			}
			ctx := withStateForTest(t.Context(), state)

			inputs := map[string]any{
				"conditions": []any{
					map[string]any{
						"op": "and",
						"to": "match_route",
						"clauses": []any{
							map[string]any{"left": tc.left, "op": tc.op, "right": tc.right},
						},
					},
				},
				"default": "fallback",
			}
			out, err := s.Invoke(ctx, nil, inputs)
			if err != nil {
				t.Fatalf("Invoke: %v", err)
			}
			if targets := nextTargets(out); len(targets) != 1 || targets[0] != tc.want {
				t.Errorf("_next: got %v, want [%q]", targets, tc.want)
			}
		})
	}
}

// TestSwitch_AfterStateRoundTrip: a canvas state saved and restored through
// its checkpoint JSON routes the same way as the live state. 2^60 as a
// float64 must not come back as the different integer 1152921504606847000.
func TestSwitch_AfterStateRoundTrip(t *testing.T) {
	live := canvas.NewCanvasState("run-rt", "task-rt")
	live.Outputs["begin_0"] = map[string]any{"id": float64(1 << 60), "small": 0.1, "big": math.Ldexp(1, 70)}
	data, err := json.Marshal(live)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	restored := canvas.NewCanvasState("", "")
	if err := json.Unmarshal(data, restored); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	for _, tc := range []struct {
		left  string
		op    string
		right any
	}{
		{"{{begin_0@id}}", "==", "1152921504606846976"},
		{"{{begin_0@id}}", "==", float64(1 << 60)},
		{"{{begin_0@id}}", "contains", "1152921504606846976"},
		{"{{begin_0@id}}", "<", "1152921504606846977"},
		{"{{begin_0@small}}", "==", "0.1"},
		{"{{begin_0@big}}", "==", math.Ldexp(1, 70)},
	} {
		for name, state := range map[string]*canvas.CanvasState{"live": live, "restored": restored} {
			s, _ := NewSwitchComponent(nil)
			inputs := map[string]any{
				"conditions": []any{map[string]any{
					"op": "and", "to": "match_route",
					"clauses": []any{map[string]any{"left": tc.left, "op": tc.op, "right": tc.right}},
				}},
				"default": "fallback",
			}
			out, err := s.Invoke(withStateForTest(t.Context(), state), nil, inputs)
			if err != nil {
				t.Fatalf("Invoke: %v", err)
			}
			if targets := nextTargets(out); len(targets) != 1 || targets[0] != "match_route" {
				t.Errorf("%s %s %s %v: _next %v, want match_route", name, tc.left, tc.op, tc.right, targets)
			}
		}
	}
}

// TestSwitch_StructuredOperandsAndSavedThreshold: lists compare by JSON
// text, so different arrays do not match and a literal array matches the
// JSON text append_or_update stores; an unquoted threshold beyond 2^53
// reloaded from the saved DSL keeps its digits.
func TestSwitch_StructuredOperandsAndSavedThreshold(t *testing.T) {
	var dsl entity.JSONMap
	if err := dsl.Scan(`{"right":1152921504606847000,"right_exp":1.152921504606847e+18,"right_dec":1152921504606847000.0}`); err != nil {
		t.Fatalf("Scan: %v", err)
	}
	for _, tc := range []struct {
		name  string
		left  string
		op    string
		right any
		want  string
	}{
		{"different arrays ==", "{{begin_0@tags}}", "==", []any{"order 1234567"}, "fallback"},
		{"different arrays !=", "{{begin_0@tags}}", "!=", []any{"order 1234567"}, "match_route"},
		{"equal arrays ==", "{{begin_0@tags}}", "==", []any{"order", float64(1234567)}, "match_route"},
		{"stored JSON text == literal array", "{{update_0@result.0.tags}}", "==", []any{"a", "b"}, "match_route"},
		{"stored JSON text != literal array", "{{update_0@result.0.tags}}", "!=", []any{"a", "b"}, "fallback"},
		{"saved threshold == string id", "{{begin_0@id}}", "==", dsl["right"], "match_route"},
		{"saved threshold == 2^60 string", "{{begin_0@exact}}", "==", dsl["right"], "fallback"},
		{"saved exponent threshold == row id", "{{begin_0@rows.0.id}}", "==", dsl["right_exp"], "match_route"},
		{"saved decimal threshold == row id", "{{begin_0@rows.0.id}}", "==", dsl["right_dec"], "match_route"},
		{"saved exponent threshold == 2^60", "{{begin_0@exact}}", "==", dsl["right_exp"], "fallback"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := NewSwitchComponent(nil)
			state := canvas.NewCanvasState("run-structured", "task-structured")
			state.Outputs["begin_0"] = map[string]any{
				"tags":  []any{"order", float64(1234567)},
				"id":    "1152921504606847000",
				"exact": "1152921504606846976",
				"rows":  []any{map[string]any{"id": json.Number("1152921504606847000")}},
			}
			state.Outputs["update_0"] = map[string]any{"result": []any{map[string]any{"tags": `["a","b"]`}}}
			inputs := map[string]any{
				"conditions": []any{map[string]any{
					"op": "and", "to": "match_route",
					"clauses": []any{map[string]any{"left": tc.left, "op": tc.op, "right": tc.right}},
				}},
				"default": "fallback",
			}
			out, err := s.Invoke(withStateForTest(t.Context(), state), nil, inputs)
			if err != nil {
				t.Fatalf("Invoke: %v", err)
			}
			if targets := nextTargets(out); len(targets) != 1 || targets[0] != tc.want {
				t.Errorf("_next: got %v, want [%q]", targets, tc.want)
			}
		})
	}
}

// TestSwitch_JSONTextIDAgainstSavedExponentThreshold: an ID read from JSON
// text by path traversal or after literal_eval matches a saved threshold
// written as 1.152921504606847e+18, and the adjacent 2^60 does not.
func TestSwitch_JSONTextIDAgainstSavedExponentThreshold(t *testing.T) {
	var dsl entity.JSONMap
	if err := dsl.Scan(`{"right":1.152921504606847e+18}`); err != nil {
		t.Fatalf("Scan: %v", err)
	}
	for _, tc := range []struct {
		token string
		want  string
	}{
		{"1.152921504606847e+18", "match_route"},
		{"1152921504606847000.0", "match_route"},
		{"1152921504606847000", "match_route"},
		{"1152921504606846976", "fallback"},
	} {
		raw := `{"lookup":{"payload":"{\"id\":` + tc.token + `}"}}`
		var inputs map[string]any
		if err := common.UnmarshalJSONPreservingLargeInts([]byte(raw), &inputs); err != nil {
			t.Fatalf("decode %s: %v", raw, err)
		}
		state := canvas.NewCanvasState("run-switch-text", "task-switch-text")
		state.Outputs["begin_0"] = inputs
		eval, _ := NewDataOperationsComponent(map[string]any{
			"query":      []string{"begin_0@lookup"},
			"operations": "literal_eval",
		})
		evaluated, err := eval.Invoke(withStateForTest(t.Context(), state), nil, nil)
		if err != nil {
			t.Fatalf("literal_eval Invoke: %v", err)
		}
		state.Outputs["eval_0"] = evaluated
		for _, left := range []string{"{{begin_0@lookup.payload.id}}", "{{eval_0@result.0.payload.id}}"} {
			s, _ := NewSwitchComponent(nil)
			inputs := map[string]any{
				"conditions": []any{map[string]any{
					"op": "and", "to": "match_route",
					"clauses": []any{map[string]any{"left": left, "op": "==", "right": dsl["right"]}},
				}},
				"default": "fallback",
			}
			out, err := s.Invoke(withStateForTest(t.Context(), state), nil, inputs)
			if err != nil {
				t.Fatalf("Invoke: %v", err)
			}
			if targets := nextTargets(out); len(targets) != 1 || targets[0] != tc.want {
				t.Errorf("%s via %s: _next %v, want [%q]", tc.token, left, targets, tc.want)
			}
		}
	}
}

// TestSwitch_SavedThresholdAbove1e21: a numeric right operand saved as
// 1.1805916207174113e+21 (the agent save path keeps the client token as
// json.Number, JSONMap.Value writes it, Scan reloads it) equals a row ID
// bound as 1180591620717411300000 and not the float64 2^70. A float64 2^70
// variable stored the same way still equals 2^70.
func TestSwitch_SavedThresholdAbove1e21(t *testing.T) {
	var saved map[string]any
	dec := json.NewDecoder(strings.NewReader(`{"right":1.1805916207174113e+21,"right_dec":1180591620717411300000.0}`))
	dec.UseNumber()
	if err := dec.Decode(&saved); err != nil {
		t.Fatal(err)
	}
	saved["p70"] = math.Ldexp(1, 70)
	raw, err := entity.JSONMap(saved).Value()
	if err != nil {
		t.Fatal(err)
	}
	var dsl entity.JSONMap
	if err := dsl.Scan(raw); err != nil {
		t.Fatal(err)
	}
	var inputs map[string]any
	if err := common.UnmarshalJSONPreservingLargeInts([]byte(`{"rows":[{"id":1180591620717411300000.0}],"p70":1180591620717411303424}`), &inputs); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		left  string
		right any
		want  string
	}{
		{"{{begin_0@rows.0.id}}", dsl["right"], "match_route"},
		{"{{begin_0@rows.0.id}}", dsl["right_dec"], "match_route"},
		{"{{begin_0@p70}}", dsl["right"], "fallback"},
		{"{{begin_0@p70}}", dsl["p70"], "match_route"},
		{"{{begin_0@rows.0.id}}", dsl["p70"], "fallback"},
	} {
		s, _ := NewSwitchComponent(nil)
		state := canvas.NewCanvasState("run-1e21", "task-1e21")
		state.Outputs["begin_0"] = inputs
		out, err := s.Invoke(withStateForTest(t.Context(), state), nil, map[string]any{
			"conditions": []any{map[string]any{
				"op": "and", "to": "match_route",
				"clauses": []any{map[string]any{"left": tc.left, "op": "==", "right": tc.right}},
			}},
			"default": "fallback",
		})
		if err != nil {
			t.Fatalf("Invoke: %v", err)
		}
		if targets := nextTargets(out); len(targets) != 1 || targets[0] != tc.want {
			t.Errorf("%s == %#v: _next %v, want [%q]", tc.left, tc.right, targets, tc.want)
		}
	}
}

// TestSwitch_PreUpgradeSavedDSLAbove1e21: a DSL saved before exact digits
// were written holds the client's own token for a numeric right operand
// (1180591620717411300000.0 or 1.1805916207174113e+21). Reloaded from the
// raw row, it equals the input ID 1180591620717411300000 and not its 2^70
// neighbour 1180591620717411303424.
func TestSwitch_PreUpgradeSavedDSLAbove1e21(t *testing.T) {
	for _, token := range []string{"1180591620717411300000.0", "1.1805916207174113e+21"} {
		var dsl entity.JSONMap
		raw := `{"components":{"switch_0":{"obj":{"params":{"conditions":[{"op":"and","to":"match_route","clauses":[{"left":"{{begin_0@id}}","op":"==","right":` + token + `}]}],"default":"fallback"}}}}}`
		if err := dsl.Scan(raw); err != nil {
			t.Fatalf("Scan(%s): %v", raw, err)
		}
		params := dsl["components"].(map[string]any)["switch_0"].(map[string]any)["obj"].(map[string]any)["params"].(map[string]any)
		for _, tc := range []struct {
			input string
			want  string
		}{
			{"1180591620717411300000.0", "match_route"},
			{"1180591620717411303424", "fallback"},
		} {
			var inputs map[string]any
			if err := common.UnmarshalJSONPreservingLargeInts([]byte(`{"id":`+tc.input+`}`), &inputs); err != nil {
				t.Fatal(err)
			}
			state := canvas.NewCanvasState("run-pre-upgrade", "task-pre-upgrade")
			state.Outputs["begin_0"] = inputs
			s, _ := NewSwitchComponent(nil)
			out, err := s.Invoke(withStateForTest(t.Context(), state), nil, params)
			if err != nil {
				t.Fatalf("Invoke: %v", err)
			}
			if targets := nextTargets(out); len(targets) != 1 || targets[0] != tc.want {
				t.Errorf("saved %s, input %s: _next %v, want [%q]", token, tc.input, targets, tc.want)
			}
		}
	}
}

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
	"testing"

	_ "ragflow/internal/agent/component"
)

// exitLoopCanvas builds the canvas the editor produces for "repeat until
// a Switch decides to exit": each iteration bumps `counter`, then a
// Switch routes to ExitLoop once counter >= exitAt, otherwise to a
// VariableAssigner that bumps `ticks`. maxCount <= 0 leaves
// maximum_loop_count unset.
func exitLoopCanvas(exitAt string, maxCount int) *Canvas {
	loopParams := map[string]any{
		"loop_variables": []any{
			map[string]any{"variable": "counter", "input_mode": "constant", "value": 0, "type": "number"},
			map[string]any{"variable": "ticks", "input_mode": "constant", "value": 0, "type": "number"},
		},
		"loop_termination_condition": []any{},
		"logical_operator":           "and",
	}
	if maxCount > 0 {
		loopParams["maximum_loop_count"] = maxCount
	}
	return &Canvas{
		Components: map[string]CanvasComponent{
			"begin": {
				Obj:        CanvasComponentObj{ComponentName: "Begin", Params: map[string]any{}},
				Downstream: []string{"Loop:Main"},
			},
			"Loop:Main": {
				Obj:        CanvasComponentObj{ComponentName: "Loop", Params: loopParams},
				Upstream:   []string{"begin"},
				Downstream: []string{"VariableAssigner:Bump"},
			},
			"VariableAssigner:Bump": {
				Obj: CanvasComponentObj{ComponentName: "VariableAssigner", Params: map[string]any{
					"variables": []any{map[string]any{"variable": "Loop:Main@counter", "operator": "+=", "parameter": 1}},
				}},
				Upstream:   []string{"Loop:Main"},
				Downstream: []string{"Switch:Check"},
			},
			"Switch:Check": {
				Obj: CanvasComponentObj{ComponentName: "Switch", Params: map[string]any{
					"conditions": []any{map[string]any{
						"logical_operator": "and",
						"items":            []any{map[string]any{"cpn_id": "Loop:Main@counter", "operator": "≥", "value": exitAt}},
						"to":               []any{"ExitLoop:Done"},
					}},
					"end_cpn_ids": []any{"VariableAssigner:Tick"},
				}},
				Upstream:   []string{"VariableAssigner:Bump"},
				Downstream: []string{"ExitLoop:Done", "VariableAssigner:Tick"},
			},
			"VariableAssigner:Tick": {
				Obj: CanvasComponentObj{ComponentName: "VariableAssigner", Params: map[string]any{
					"variables": []any{map[string]any{"variable": "Loop:Main@ticks", "operator": "+=", "parameter": 1}},
				}},
				Upstream: []string{"Switch:Check"},
			},
			"ExitLoop:Done": {
				Obj:      CanvasComponentObj{ComponentName: "ExitLoop"},
				Upstream: []string{"Switch:Check"},
			},
		},
		NodeParents: map[string]string{
			"VariableAssigner:Bump": "Loop:Main",
			"Switch:Check":          "Loop:Main",
			"ExitLoop:Done":         "Loop:Main",
			"VariableAssigner:Tick": "Loop:Main",
		},
		Path: []string{"begin", "Loop:Main"},
	}
}

func assertLoopVar(t *testing.T, state *CanvasState, ref string, want float64) {
	t.Helper()
	got, err := state.GetVar(ref)
	if err != nil {
		t.Fatalf("GetVar(%q): %v", ref, err)
	}
	if got != want {
		t.Fatalf("%s = %v, want %v", ref, got, want)
	}
}

// TestLoop_ExitLoopEndsLoop: reaching ExitLoop ends the loop after the
// current iteration, before maximum_loop_count.
func TestLoop_ExitLoopEndsLoop(t *testing.T) {
	state, err := runLoopCanvas(t, exitLoopCanvas("2", 10))
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	assertLoopVar(t, state, "Loop:Main@counter", 2)
	// The Switch took the other branch only in the first iteration.
	assertLoopVar(t, state, "Loop:Main@ticks", 1)
}

// TestLoop_ExitLoopEndsLoopWithoutMaximumCount: with no
// maximum_loop_count, ExitLoop is what ends the loop, so the run
// finishes normally instead of hitting the runaway-loop safety cap.
func TestLoop_ExitLoopEndsLoopWithoutMaximumCount(t *testing.T) {
	state, err := runLoopCanvas(t, exitLoopCanvas("3", 0))
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	assertLoopVar(t, state, "Loop:Main@counter", 3)
}

// TestLoop_ExitLoopNotReachedRunsToMaximumCount: an ExitLoop member that
// never runs does not end the loop early.
func TestLoop_ExitLoopNotReachedRunsToMaximumCount(t *testing.T) {
	state, err := runLoopCanvas(t, exitLoopCanvas("100", 4))
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	assertLoopVar(t, state, "Loop:Main@counter", 4)
	assertLoopVar(t, state, "Loop:Main@ticks", 4)
}

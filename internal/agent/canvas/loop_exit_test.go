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
	"context"
	"testing"
	"time"

	"github.com/cloudwego/eino/compose"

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

// TestLoop_ExitLoopSurvivesInterruptAndResume: when the iteration that
// reached ExitLoop also pauses for user input, the break request is kept
// in the loop checkpoint, so the resumed run ends the loop instead of
// starting another iteration.
func TestLoop_ExitLoopSurvivesInterruptAndResume(t *testing.T) {
	c := &Canvas{
		Components: map[string]CanvasComponent{
			"loop": {Obj: CanvasComponentObj{ComponentName: "Loop", Params: map[string]any{
				"maximum_loop_count":         3,
				"loop_termination_condition": []any{},
				"loop_variables": []any{
					map[string]any{"variable": "counter", "input_mode": "constant", "value": 0, "type": "number"},
				},
			}}, Downstream: []string{"bump"}},
			"bump": {Obj: CanvasComponentObj{ComponentName: "VariableAssigner", Params: map[string]any{
				"variables": []any{map[string]any{"variable": "loop@counter", "operator": "+=", "parameter": 1}},
			}}, Upstream: []string{"loop"}, Downstream: []string{"exit", "input"}},
			"exit": {Obj: CanvasComponentObj{ComponentName: "ExitLoop"}, Upstream: []string{"bump"}},
			"input": {Obj: CanvasComponentObj{ComponentName: "UserFillUp", Params: map[string]any{
				"inputs": map[string]any{"value": map[string]any{"type": "line"}},
			}}, Upstream: []string{"bump"}},
		},
		NodeParents: map[string]string{"bump": "loop", "exit": "loop", "input": "loop"},
	}
	store, _ := newTestStore(t, time.Minute)
	compiled, err := Compile(t.Context(), c, WithCheckPointStore(store))
	if err != nil {
		t.Fatal(err)
	}
	newContext := func() context.Context {
		return WithState(t.Context(), NewCanvasState("run-exit-loop", "session-exit-loop"))
	}
	const checkpoint = "loop-exit-resume"
	_, err = compiled.Workflow.Invoke(newContext(), map[string]any{}, compose.WithCheckPointID(checkpoint))
	if !IsInterruptError(err) {
		t.Fatalf("first run: want interrupt, got %v", err)
	}
	interruptID := FirstInterruptID(ExtractInterruptContexts(err))
	if interruptID == "" {
		t.Fatal("missing interrupt ID")
	}
	resumedCtx := newContext()
	_, err = compiled.Workflow.Invoke(compose.ResumeWithData(resumedCtx, interruptID, "answer"), map[string]any{}, compose.WithCheckPointID(checkpoint))
	if err != nil {
		t.Fatalf("resumed run should finish after the iteration that reached ExitLoop, got %v", err)
	}
	state, _ := GetStateFromContext(resumedCtx)
	assertLoopVar(t, state, "loop@counter", 1)
}

// TestLoop_CanvasGlobalCannotRequestExitLoop: only a running ExitLoop
// node ends the loop. AgentService seeds DSL globals into
// CanvasState.Globals; a global named like the internal request must not
// stand in for ExitLoop.
func TestLoop_CanvasGlobalCannotRequestExitLoop(t *testing.T) {
	cc, err := Compile(t.Context(), exitLoopCanvas("100", 4))
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	state := NewCanvasState("run-loop", "task-loop")
	state.SetGlobal("__exit_loop__:Loop:Main", true)
	if _, err := cc.Workflow.Invoke(WithState(t.Context(), state), map[string]any{"query": "go"}); err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	assertLoopVar(t, state, "Loop:Main@counter", 4)
}

// TestLoop_ExitLoopCheckpointKeepsVariableNamedLikeTheRequest: the
// pending request is stored apart from the loop variables in the loop
// checkpoint, so any variable name round-trips unchanged and only a real
// ExitLoop run is restored as a request.
func TestLoop_ExitLoopCheckpointKeepsVariableNamedLikeTheRequest(t *testing.T) {
	const name = "__exit_loop_requested__"
	for _, tc := range []struct {
		label         string
		exitRequested bool
	}{
		{"no pending exit", false},
		{"pending exit", true},
	} {
		t.Run(tc.label, func(t *testing.T) {
			saved := NewCanvasState("run", "session")
			saved.SetVar("loop", name, true)
			saved.SetVar("loop", "counter", float64(1))
			if tc.exitRequested {
				saved.SetVar(exitLoopBucket("loop"), exitLoopRequestedKey, true)
			}
			data, err := snapshotLoopVariables(WithState(t.Context(), saved), "loop")
			if err != nil {
				t.Fatal(err)
			}
			restored := NewCanvasState("run", "session")
			if err := restoreLoopVariables(WithState(t.Context(), restored), "loop", data); err != nil {
				t.Fatal(err)
			}
			if got, _ := restored.GetVar("loop@" + name); got != true {
				t.Fatalf("loop@%s = %v, want true", name, got)
			}
			assertLoopVar(t, restored, "loop@counter", 1)
			if got := exitLoopRequested(restored, "loop"); got != tc.exitRequested {
				t.Fatalf("exit requested after restore = %v, want %v", got, tc.exitRequested)
			}
		})
	}
	t.Run("checkpoint written before ExitLoop was supported", func(t *testing.T) {
		restored := NewCanvasState("run", "session")
		data := []byte(`{"` + name + `":true,"counter":1}`)
		if err := restoreLoopVariables(WithState(t.Context(), restored), "loop", data); err != nil {
			t.Fatal(err)
		}
		if got, _ := restored.GetVar("loop@" + name); got != true {
			t.Fatalf("loop@%s = %v, want true", name, got)
		}
		if exitLoopRequested(restored, "loop") {
			t.Fatal("a loop variable must not be restored as an exit request")
		}
	})
}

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

package workflowx

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/cloudwego/eino/compose"
)

// runTagKey tags a test context with the name of the current parallel run.
type runTagKey struct{}

// phaseKey tags a test context with the current multi-interrupt phase.
type phaseKey struct{}

func allRootInterruptIDs(t *testing.T, err error) []string {
	t.Helper()
	info, ok := extractInterruptInfoDeep(err)
	if !ok {
		t.Fatalf("ExtractInterruptInfo: got %v", err)
	}
	var ids []string
	for _, ic := range info.InterruptContexts {
		if ic.IsRootCause {
			ids = append(ids, ic.ID)
		}
	}
	if len(ids) == 0 {
		for _, ic := range info.InterruptContexts {
			ids = append(ids, ic.ID)
		}
	}
	if len(ids) == 0 {
		t.Fatal("InterruptContexts is empty")
	}
	return ids
}

func requireInterrupt(t *testing.T, label string, err error) {
	t.Helper()
	if _, ok := compose.ExtractInterruptInfo(err); !ok {
		t.Fatalf("%s: expected interrupt, got %v", label, err)
	}
}

func requireInts(t *testing.T, label string, got, want []int) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s = %v, want %v", label, got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("%s = %v, want %v", label, got, want)
		}
	}
}

// compileParallelOuter wires inner as the single "par" node of a fresh
// outer workflow and compiles it against store.
func compileParallelOuter(
	t *testing.T,
	ctx context.Context,
	inner Compilable[int, int],
	store compose.CheckPointStore,
	opts ...ParallelOption,
) compose.Runnable[[]int, []int] {
	t.Helper()
	outer := compose.NewWorkflow[[]int, []int]()
	parNode, err := AddParallelNode(ctx, outer, "par", inner, opts...)
	if err != nil {
		t.Fatalf("AddParallelNode: %v", err)
	}
	parNode.AddInput(compose.START)
	outer.End().AddInput("par")
	compiled, err := outer.Compile(ctx, compose.WithCheckPointStore(store))
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	return compiled
}

// newTwoStepSubWorkflow builds a sub-workflow with first -> second -> END
// wired from START.
func newTwoStepSubWorkflow(
	firstName string,
	first func(ctx context.Context, in int) (int, error),
	secondName string,
	second func(ctx context.Context, in int) (int, error),
) *compose.Workflow[int, int] {
	sub := compose.NewWorkflow[int, int]()
	n1 := sub.AddLambdaNode(firstName, compose.InvokableLambda(first))
	n2 := sub.AddLambdaNode(secondName, compose.InvokableLambda(second))
	n1.AddInput(compose.START)
	n2.AddInput(firstName)
	sub.End().AddInput(secondName)
	return sub
}

// newMultiplySubWorkflow builds the sub-workflow shared by the isolation
// tests: step1 multiplies the item by 100, step2 delegates to onStep2.
func newMultiplySubWorkflow(
	onStep1 func(in int),
	onStep2 func(ctx context.Context, in int) (int, error),
) *compose.Workflow[int, int] {
	step1 := func(_ context.Context, in int) (int, error) {
		if onStep1 != nil {
			onStep1(in)
		}
		return in * 100, nil
	}
	return newTwoStepSubWorkflow("step1", step1, "step2", onStep2)
}

// resumeOrInterrupt is the shared step2 behaviour: a resumed invocation
// returns saved+1; an input matching shouldInterrupt interrupts with
// label(in); anything else returns in+1.
func resumeOrInterrupt(
	ctx context.Context,
	in int,
	shouldInterrupt func(in int) bool,
	label func(in int) string,
	onInterrupt func(in int),
) (int, error) {
	was, hasState, saved := compose.GetInterruptState[int](ctx)
	if was && hasState {
		return saved + 1, nil
	}
	if shouldInterrupt != nil && shouldInterrupt(in) {
		if onInterrupt != nil {
			onInterrupt(in)
		}
		return 0, compose.StatefulInterrupt(ctx, label(in), in)
	}
	return in + 1, nil
}

// bridgeRecorder captures each run's per-run parallelBridgeState from the
// item context, keyed by the string tag the test placed on the outer ctx.
type bridgeRecorder struct {
	mu    sync.Mutex
	byTag map[string]*parallelBridgeState
}

func newBridgeRecorder() *bridgeRecorder {
	return &bridgeRecorder{byTag: map[string]*parallelBridgeState{}}
}

func (r *bridgeRecorder) record(tagKey any, itemCtx context.Context) {
	tag, ok := itemCtx.Value(tagKey).(string)
	if !ok {
		return
	}
	br, ok := itemCtx.Value(parallelBridgeStoreKey{}).(*parallelBridgeState)
	if !ok {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.byTag[tag] = br
}

func (r *bridgeRecorder) builder(tagKey any) ParallelOption {
	return WithParallelContextBuilder(func(itemCtx context.Context, _ any, _ int) (context.Context, error) {
		r.record(tagKey, itemCtx)
		return itemCtx, nil
	})
}

func (r *bridgeRecorder) bridge(tag string) *parallelBridgeState {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.byTag[tag]
}

func (r *bridgeRecorder) snapshot(t *testing.T, tag string) map[string][]byte {
	t.Helper()
	br := r.bridge(tag)
	if br == nil {
		t.Fatalf("no bridge recorded for %q", tag)
	}
	return br.snapshot()
}

func requireCheckpointPresent(t *testing.T, rec *bridgeRecorder, tag, key string) {
	t.Helper()
	if _, ok := rec.snapshot(t, tag)[key]; !ok {
		t.Fatalf("bridge %q missing sub-checkpoint %s", tag, key)
	}
}

func requireCheckpointAbsent(t *testing.T, rec *bridgeRecorder, tag, key, msg string) {
	t.Helper()
	if _, ok := rec.snapshot(t, tag)[key]; ok {
		t.Error(msg)
	}
}

// freshRunState is the shared state for the fresh-run isolation scenario.
type freshRunState struct {
	step1Calls            sync.Map // int -> *atomic.Int32
	run2ObservedInterrupt atomic.Bool
	activeRun             atomic.Int32
}

func (s *freshRunState) countStep1(in int) {
	v, _ := s.step1Calls.LoadOrStore(in, &atomic.Int32{})
	v.(*atomic.Int32).Add(1)
}

func (s *freshRunState) step1CallsFor(in int) int32 {
	v, ok := s.step1Calls.Load(in)
	if !ok {
		return 0
	}
	return v.(*atomic.Int32).Load()
}

func (s *freshRunState) step2(ctx context.Context, in int) (int, error) {
	was, _, _ := compose.GetInterruptState[int](ctx)
	if s.activeRun.Load() == 2 && was {
		s.run2ObservedInterrupt.Store(true)
	}
	return resumeOrInterrupt(ctx, in,
		func(in int) bool { return in == 100 },
		func(int) string { return "pause-item-0" },
		nil,
	)
}

func runFreshRunIsolationScenario(t *testing.T, concurrency int) {
	t.Helper()
	ctx := t.Context()
	store := newInMemoryStore()
	state := &freshRunState{}
	sub := newMultiplySubWorkflow(state.countStep1, state.step2)
	compiled := compileParallelOuter(t, ctx, sub, store, WithParallelMaxConcurrency(concurrency))

	// Run 1 interrupts inside item 0 (input 1 -> step1 100 -> interrupt).
	state.activeRun.Store(1)
	_, err1 := compiled.Invoke(ctx, []int{1, 2}, compose.WithCheckPointID("run-1"))
	requireInterrupt(t, "run 1", err1)
	if got := state.step1CallsFor(1); got != 1 {
		t.Fatalf("run 1 step1(1) calls = %d, want 1", got)
	}

	// Run 2 is an independent fresh run with a distinct outer checkpoint ID.
	state.activeRun.Store(2)
	out2, err2 := compiled.Invoke(ctx, []int{5, 6}, compose.WithCheckPointID("run-2"))
	if err2 != nil {
		t.Fatalf("run 2: unexpected error: %v", err2)
	}
	if state.run2ObservedInterrupt.Load() {
		t.Error("run 2 observed stale interrupt state from run 1")
	}
	if got := state.step1CallsFor(5); got != 1 {
		t.Errorf("run 2 step1(5) calls = %d, want 1 (step1 skipped due to stale sub-checkpoint)", got)
	}
	requireInts(t, "run 2 output", out2, []int{501, 601})

	// Run 1 must still resume cleanly from its own outer checkpoint without re-running step1(1).
	state.activeRun.Store(3)
	resumeCtx := compose.Resume(ctx, firstRootInterruptID(t, err1))
	out1, errResume := compiled.Invoke(resumeCtx, nil, compose.WithCheckPointID("run-1"))
	if errResume != nil {
		t.Fatalf("run 1 resume: %v", errResume)
	}
	requireInts(t, "run 1 resumed output", out1, []int{101, 201})
	if got := state.step1CallsFor(1); got != 1 {
		t.Errorf("run 1 step1(1) calls after resume = %d, want 1", got)
	}
}

func TestParallel_FreshRunIsolatedFromPriorInterruptedRun(t *testing.T) {
	for _, concurrency := range []int{0, 2} {
		name := "sequential"
		if concurrency > 1 {
			name = "concurrent"
		}
		t.Run(name, func(t *testing.T) {
			runFreshRunIsolationScenario(t, concurrency)
		})
	}
}

func TestParallel_ForceNewRunDoesNotReuseSubCheckpoints(t *testing.T) {
	ctx := t.Context()
	store := newInMemoryStore()

	var step1Calls atomic.Int32
	var interrupts atomic.Int32

	step2 := func(ctx context.Context, in int) (int, error) {
		return resumeOrInterrupt(ctx, in,
			func(in int) bool { return in == 100 },
			func(int) string { return "force-new" },
			func(int) { interrupts.Add(1) },
		)
	}
	sub := newMultiplySubWorkflow(func(int) { step1Calls.Add(1) }, step2)
	compiled := compileParallelOuter(t, ctx, sub, store)

	const cpID = "force-new-cp"
	_, err := compiled.Invoke(ctx, []int{1, 2}, compose.WithCheckPointID(cpID))
	requireInterrupt(t, "first run", err)

	// Force a brand-new run with the same checkpoint ID and same input: item 0 must interrupt again.
	_, err = compiled.Invoke(ctx, []int{1, 2}, compose.WithCheckPointID(cpID), compose.WithForceNewRun())
	requireInterrupt(t, "forced new run (same input)", err)
	if got := interrupts.Load(); got != 2 {
		t.Errorf("interrupt count = %d, want 2", got)
	}
	if got := step1Calls.Load(); got != 4 {
		t.Errorf("step1 calls = %d, want 4 (2 per fresh run)", got)
	}

	// Force a brand-new run with different inputs: must compute fresh outputs rather than reusing run 1's item 0.
	out, err := compiled.Invoke(ctx, []int{7, 8}, compose.WithCheckPointID(cpID), compose.WithForceNewRun())
	if err != nil {
		t.Fatalf("forced new run (new input): unexpected error: %v", err)
	}
	requireInts(t, "forced new run output", out, []int{701, 801})
}

func buildConcurrentSub(runAItem0Once *sync.Once, runAItem0Interrupted, releaseRunAItem1 chan struct{}) *compose.Workflow[int, int] {
	onStep1 := func(in int) {
		if in == 2 {
			<-releaseRunAItem1
		}
	}
	onStep2 := func(ctx context.Context, in int) (int, error) {
		return resumeOrInterrupt(ctx, in,
			func(in int) bool { return in == 100 || in == 600 },
			func(in int) string { return fmt.Sprintf("pause-%d", in) },
			func(in int) {
				if in == 100 {
					runAItem0Once.Do(func() { close(runAItem0Interrupted) })
				}
			},
		)
	}
	return newMultiplySubWorkflow(onStep1, onStep2)
}

func runConcurrentPair(ctx context.Context, compiled compose.Runnable[[]int, []int], runAItem0Interrupted, releaseRunAItem1 chan struct{}) (error, error) {
	var errA error
	doneA := make(chan struct{})
	go func() {
		defer close(doneA)
		ctxA := context.WithValue(ctx, runTagKey{}, "A")
		_, errA = compiled.Invoke(ctxA, []int{1, 2}, compose.WithCheckPointID("concurrent-A"))
	}()

	// Wait until Run A has interrupted item 0 (persisting workflowx-parallel:par:0) while Run A is still in flight.
	<-runAItem0Interrupted

	// Run B runs concurrently while Run A is still open: item 0 (5) should complete, item 1 (6) should interrupt.
	ctxB := context.WithValue(ctx, runTagKey{}, "B")
	_, errB := compiled.Invoke(ctxB, []int{5, 6}, compose.WithCheckPointID("concurrent-B"))
	close(releaseRunAItem1)
	<-doneA
	return errA, errB
}

func checkConcurrentBridges(t *testing.T, rec *bridgeRecorder) {
	t.Helper()
	bridgeA := rec.bridge("A")
	bridgeB := rec.bridge("B")
	if bridgeA == nil || bridgeB == nil {
		t.Fatalf("expected non-nil bridge states, got A=%v B=%v", bridgeA, bridgeB)
	}
	if bridgeA == bridgeB {
		t.Error("concurrent fresh runs shared the same parallelBridgeState instance")
	}
	if _, hasItem1 := bridgeA.snapshot()["workflowx-parallel:par:1"]; hasItem1 {
		t.Error("run A bridge leaked run B's item 1 checkpoint")
	}
	if _, hasItem0 := bridgeB.snapshot()["workflowx-parallel:par:0"]; hasItem0 {
		t.Error("run B bridge leaked run A's item 0 checkpoint")
	}
}

func resumeAndRequire(t *testing.T, ctx context.Context, compiled compose.Runnable[[]int, []int], interruptErr error, cpID string, want []int) {
	t.Helper()
	out, err := compiled.Invoke(compose.Resume(ctx, firstRootInterruptID(t, interruptErr)), nil, compose.WithCheckPointID(cpID))
	if err != nil {
		t.Fatalf("resume %s: %v", cpID, err)
	}
	requireInts(t, "resumed output "+cpID, out, want)
}

func TestParallel_ConcurrentFreshRunsIsolateSubCheckpoints(t *testing.T) {
	ctx := t.Context()
	store := newInMemoryStore()
	runAItem0Interrupted := make(chan struct{})
	releaseRunAItem1 := make(chan struct{})
	var runAItem0Once sync.Once

	sub := buildConcurrentSub(&runAItem0Once, runAItem0Interrupted, releaseRunAItem1)
	rec := newBridgeRecorder()
	compiled := compileParallelOuter(t, ctx, sub, store,
		WithParallelMaxConcurrency(2),
		rec.builder(runTagKey{}),
	)

	errA, errB := runConcurrentPair(ctx, compiled, runAItem0Interrupted, releaseRunAItem1)
	requireInterrupt(t, "run A", errA)
	requireInterrupt(t, "run B", errB)
	checkConcurrentBridges(t, rec)

	resumeAndRequire(t, ctx, compiled, errA, "concurrent-A", []int{101, 201})
	resumeAndRequire(t, ctx, compiled, errB, "concurrent-B", []int{501, 601})
}

func TestParallel_MultiInterruptResumeDropsCompletedItemCheckpoints(t *testing.T) {
	ctx := t.Context()
	store := newInMemoryStore()

	var gateACalls [2]atomic.Int32
	var gateBCalls [2]atomic.Int32

	gateA := func(ctx context.Context, in int) (int, error) {
		was, hasState, saved := compose.GetInterruptState[int](ctx)
		if was && hasState {
			return saved + 10, nil
		}
		gateACalls[in].Add(1)
		return 0, compose.StatefulInterrupt(ctx, "gateA", in)
	}
	gateB := func(ctx context.Context, in int) (int, error) {
		was, hasState, saved := compose.GetInterruptState[int](ctx)
		if was && hasState {
			return saved + 100, nil
		}
		idx := in - 10
		if idx == 1 {
			gateBCalls[idx].Add(1)
			return 0, compose.StatefulInterrupt(ctx, "gateB", in)
		}
		return in + 100, nil
	}
	sub := newTwoStepSubWorkflow("gateA", gateA, "gateB", gateB)

	rec := newBridgeRecorder()
	compiled := compileParallelOuter(t, ctx, sub, store, rec.builder(phaseKey{}))

	const cpID = "multi-int-cp"
	// Run 1: both items 0 and 1 interrupt at gateA.
	_, err1 := compiled.Invoke(context.WithValue(ctx, phaseKey{}, "run1"), []int{0, 1}, compose.WithCheckPointID(cpID))
	requireInterrupt(t, "run 1", err1)
	requireCheckpointPresent(t, rec, "run1", "workflowx-parallel:par:0")
	requireCheckpointPresent(t, rec, "run1", "workflowx-parallel:par:1")

	// Resume 1: item 0 finishes; item 1 advances past gateA and interrupts at gateB.
	resume1 := compose.Resume(context.WithValue(ctx, phaseKey{}, "resume1"), allRootInterruptIDs(t, err1)...)
	_, err2 := compiled.Invoke(resume1, nil, compose.WithCheckPointID(cpID))
	requireInterrupt(t, "resume 1", err2)
	requireCheckpointAbsent(t, rec, "resume1", "workflowx-parallel:par:0",
		"resume 1 bridge retained stale sub-checkpoint workflowx-parallel:par:0 for completed item 0")
	requireCheckpointPresent(t, rec, "resume1", "workflowx-parallel:par:1")

	// Resume 2: item 1 completes past gateB without re-running gateA for either item.
	resume2 := compose.Resume(context.WithValue(ctx, phaseKey{}, "resume2"), allRootInterruptIDs(t, err2)...)
	out, err := compiled.Invoke(resume2, nil, compose.WithCheckPointID(cpID))
	if err != nil {
		t.Fatalf("resume 2: %v", err)
	}
	requireInts(t, "final output", out, []int{110, 111})
	if gateACalls[0].Load() != 1 || gateACalls[1].Load() != 1 {
		t.Errorf("gateA initial calls = [%d %d], want [1 1]", gateACalls[0].Load(), gateACalls[1].Load())
	}
	if gateBCalls[1].Load() != 1 {
		t.Errorf("gateB initial calls for item 1 = %d, want 1", gateBCalls[1].Load())
	}
	if snap3 := rec.snapshot(t, "resume2"); len(snap3) != 0 {
		t.Errorf("resume 2 bridge still holds %d completed sub-checkpoints, want 0", len(snap3))
	}
}

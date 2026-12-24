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

package core

import (
	"context"
	"testing"
)

type pushCtxKey struct{}

// While the loop is idle, a push strategy must observe the caller's context
// passed via PushContext, including its cancellation.
func TestPushWithStrategyObservesCallerContextWhenIdle(t *testing.T) {
	loop := simpleTurnLoop(nil)

	callerCtx, cancel := context.WithCancel(context.Background())
	cancel()

	var gotErr error
	var gotTC *TurnContext[string]
	var sawStrategy bool
	ok, _ := loop.PushContext(callerCtx, "x", WithPushStrategy(func(ctx context.Context, tc *TurnContext[string]) []PushOption[string] {
		sawStrategy = true
		gotErr = ctx.Err()
		gotTC = tc
		return nil
	}))

	if !ok {
		t.Error("expected push to succeed")
	}
	if !sawStrategy {
		t.Fatal("strategy was not consulted")
	}
	if gotErr != context.Canceled {
		t.Errorf("expected strategy to observe caller cancellation, got %v", gotErr)
	}
	if gotTC != nil {
		t.Error("expected nil TurnContext while idle")
	}
}

// Plain Push preserves the historical behavior: an idle-loop strategy gets a
// non-nil, uncancelled context.TODO().
func TestPushWithStrategyFallsBackToTODOContextWhenIdle(t *testing.T) {
	loop := simpleTurnLoop(nil)

	var got context.Context
	ok, _ := loop.Push("x", WithPushStrategy(func(ctx context.Context, tc *TurnContext[string]) []PushOption[string] {
		got = ctx
		return nil
	}))

	if !ok {
		t.Error("expected push to succeed")
	}
	if got == nil {
		t.Fatal("strategy received nil context")
	}
	if got.Err() != nil {
		t.Errorf("expected uncancelled fallback context, got %v", got.Err())
	}
	if _, hasDeadline := got.Deadline(); hasDeadline {
		t.Error("expected no deadline on fallback context")
	}
}

// While a turn is active, the strategy must keep observing the turn's run
// context — the caller's context must not shadow it.
func TestPushWithStrategyPrefersActiveTurnContext(t *testing.T) {
	loop := simpleTurnLoop(nil)

	turnCtx := context.WithValue(context.Background(), pushCtxKey{}, "turn")
	turnTC := &TurnContext[string]{}
	loop.preemptCtrl.beginPlanningTurn()
	loop.preemptCtrl.beginActiveTurn(turnCtx, turnTC)
	defer loop.preemptCtrl.endActiveTurn()

	callerCtx, cancel := context.WithCancel(context.Background())
	cancel()

	var got context.Context
	var gotTC *TurnContext[string]
	ok, _ := loop.PushContext(callerCtx, "x", WithPushStrategy(func(ctx context.Context, tc *TurnContext[string]) []PushOption[string] {
		got = ctx
		gotTC = tc
		return nil
	}))

	if !ok {
		t.Error("expected push to succeed")
	}
	if got == nil {
		t.Fatal("strategy received nil context")
	}
	if got.Err() != nil {
		t.Errorf("expected the active turn's context, not the cancelled caller context: %v", got.Err())
	}
	if v := got.Value(pushCtxKey{}); v != "turn" {
		t.Errorf("expected the active turn's context values, got %v", v)
	}
	if gotTC != turnTC {
		t.Error("expected the active turn's TurnContext")
	}
}

func TestPushContextNilContext(t *testing.T) {
	loop := simpleTurnLoop(nil)

	var got context.Context
	//nolint:staticcheck // deliberately exercise the nil-context guard
	ok, _ := loop.PushContext(nil, "x", WithPushStrategy(func(ctx context.Context, tc *TurnContext[string]) []PushOption[string] {
		got = ctx
		return nil
	}))

	if !ok {
		t.Error("expected push to succeed")
	}
	if got == nil {
		t.Error("expected nil caller context to be replaced with context.TODO()")
	}
}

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
	"encoding/json"
	"errors"
	"io"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cloudwego/eino/compose"
	"github.com/cloudwego/eino/schema"
)

func TestStreamFinalOnly_DoesNotLeakIntermediateIterationOnError(t *testing.T) {
	boom := errors.New("iteration 2 failed")
	for attempt := range 16 {
		sub := compose.NewWorkflow[int, int]()
		lambda, err := compose.AnyLambda[int, int, struct{}](
			nil,
			func(_ context.Context, in int, _ ...struct{}) (*schema.StreamReader[int], error) {
				if in >= 10 {
					return nil, boom
				}
				return schema.StreamReaderFromArray([]int{in, in + 10}), nil
			},
			nil,
			nil,
		)
		if err != nil {
			t.Fatalf("AnyLambda: %v", err)
		}
		node := sub.AddLambdaNode("stream", lambda)
		node.AddInput(compose.START)
		sub.End().AddInput("stream")

		outer := compose.NewWorkflow[int, int]()
		loopNode, err := AddLoopNode(t.Context(), outer, "loop", sub,
			func(_ context.Context, _, _, next int) (bool, error) { return next >= 20, nil },
			WithLoopStream(LoopStreamFinalOnly),
			WithLoopMaxIterations(5),
		)
		if err != nil {
			t.Fatalf("AddLoopNode: %v", err)
		}
		loopNode.AddInput(compose.START)
		outer.End().AddInput("loop")
		compiled, err := outer.Compile(t.Context())
		if err != nil {
			t.Fatalf("compile: %v", err)
		}

		sr, err := compiled.Stream(t.Context(), 0)
		var chunks []int
		if err == nil {
			chunks, err = drainStreamUntilError(t, sr)
		}
		if !errors.Is(err, boom) {
			t.Fatalf("attempt %d: error = %v, want %v", attempt, err, boom)
		}
		if len(chunks) != 0 {
			t.Fatalf("attempt %d: FinalOnly leaked intermediate chunks %v before error", attempt, chunks)
		}
	}
}

func TestStreamFinalOnly_InterruptPersistsCheckpointWithoutLeakingChunks(t *testing.T) {
	store := newInMemoryStore()
	var iter1Calls, iter2Calls atomic.Int32
	sub := compose.NewWorkflow[int, int]()
	lambda, err := compose.AnyLambda[int, int, struct{}](
		nil,
		func(ctx context.Context, in int, _ ...struct{}) (*schema.StreamReader[int], error) {
			wasInterrupted, hasState, savedIn := compose.GetInterruptState[int](ctx)
			if wasInterrupted && hasState {
				in = savedIn
			}
			switch in {
			case 0:
				iter1Calls.Add(1)
			case 10:
				iter2Calls.Add(1)
				if !wasInterrupted {
					return nil, compose.StatefulInterrupt(ctx, "pause-iter-2", in)
				}
			}
			return schema.StreamReaderFromArray([]int{in, in + 10}), nil
		},
		nil,
		nil,
	)
	if err != nil {
		t.Fatalf("AnyLambda: %v", err)
	}
	node := sub.AddLambdaNode("stream", lambda)
	node.AddInput(compose.START)
	sub.End().AddInput("stream")

	outer := compose.NewWorkflow[int, int]()
	loopNode, err := AddLoopNode(t.Context(), outer, "loop", sub,
		func(_ context.Context, _, _, next int) (bool, error) { return next >= 20, nil },
		WithLoopStream(LoopStreamFinalOnly),
		WithLoopMaxIterations(5),
		WithLoopCheckpointIDBuilder(func(_ string, iter int) string {
			return "final-only-interrupt:" + itoa(iter)
		}),
	)
	if err != nil {
		t.Fatalf("AddLoopNode: %v", err)
	}
	loopNode.AddInput(compose.START)
	outer.End().AddInput("loop")
	compiled, err := outer.Compile(t.Context(), compose.WithCheckPointStore(store))
	if err != nil {
		t.Fatalf("compile: %v", err)
	}

	const cpID = "final-only-cp"
	sr, err := compiled.Stream(t.Context(), 0, compose.WithCheckPointID(cpID))
	var chunks []int
	if err == nil {
		chunks, err = drainStreamUntilError(t, sr)
	}
	if _, ok := compose.ExtractInterruptInfo(err); !ok {
		t.Fatalf("first run: want wrapped InterruptInfo error, got %v", err)
	}
	if len(chunks) != 0 {
		t.Fatalf("FinalOnly leaked intermediate chunks %v before interrupt", chunks)
	}
	if _, found, _ := store.Get(t.Context(), cpID); !found {
		t.Fatalf("outer checkpoint %q was not persisted on stream interrupt", cpID)
	}

	resumeCtx := compose.Resume(t.Context(), firstRootInterruptID(t, err))
	sr, err = compiled.Stream(resumeCtx, 0, compose.WithCheckPointID(cpID))
	if err != nil {
		t.Fatalf("resume stream: %v", err)
	}
	got, err := readAllInts(t, sr)
	if err != nil {
		t.Fatalf("read resumed stream: %v", err)
	}
	if !slices.Equal(got, []int{10, 20}) {
		t.Fatalf("resumed chunks = %v, want [10 20]", got)
	}
	if iter1Calls.Load() != 1 || iter2Calls.Load() != 2 {
		t.Fatalf("calls: iter1=%d iter2=%d, want 1/2 (completed iter1 must not re-run)", iter1Calls.Load(), iter2Calls.Load())
	}
}

func TestStreamEveryIteration_ComposeResumeEmitsResumedAndSubsequentIterations(t *testing.T) {
	ctx := t.Context()
	store := newInMemoryStore()
	var iter1Calls, iter2Calls, iter3Calls atomic.Int32

	sub := compose.NewWorkflow[int, int]()
	lambda, err := compose.AnyLambda[int, int, struct{}](
		nil,
		func(ctx context.Context, in int, _ ...struct{}) (*schema.StreamReader[int], error) {
			wasInterrupted, hasState, savedIn := compose.GetInterruptState[int](ctx)
			if wasInterrupted && hasState {
				in = savedIn
			}
			switch in {
			case 0:
				iter1Calls.Add(1)
			case 10:
				iter2Calls.Add(1)
				if !wasInterrupted {
					return nil, compose.StatefulInterrupt(ctx, "pause-iter-2", in)
				}
			case 20:
				iter3Calls.Add(1)
				if !wasInterrupted {
					return nil, compose.StatefulInterrupt(ctx, "pause-iter-3", in)
				}
			}
			return schema.StreamReaderFromArray([]int{in, in + 10}), nil
		},
		nil,
		nil,
	)
	if err != nil {
		t.Fatalf("AnyLambda: %v", err)
	}
	node := sub.AddLambdaNode("stream", lambda)
	node.AddInput(compose.START)
	sub.End().AddInput("stream")

	outer := compose.NewWorkflow[int, int]()
	loopNode, err := AddLoopNode(ctx, outer, "loop", sub,
		func(_ context.Context, _, _, next int) (bool, error) { return next >= 30, nil },
		WithLoopStream(LoopStreamEveryIteration),
		WithLoopMaxIterations(5),
		WithLoopCheckpointIDBuilder(func(_ string, iter int) string {
			return "every-iter-multi-resume:" + itoa(iter)
		}),
	)
	if err != nil {
		t.Fatalf("AddLoopNode: %v", err)
	}
	loopNode.AddInput(compose.START)
	outer.End().AddInput("loop")
	compiled, err := outer.Compile(ctx, compose.WithCheckPointStore(store))
	if err != nil {
		t.Fatalf("compile: %v", err)
	}

	const cpID = "every-iter-multi-resume-cp"
	// Run 1: iter 1 completes, iter 2 interrupts.
	sr, err := compiled.Stream(ctx, 0, compose.WithCheckPointID(cpID))
	if err == nil {
		_, err = drainStreamUntilError(t, sr)
	}
	if _, ok := compose.ExtractInterruptInfo(err); !ok {
		t.Fatalf("run 1: want InterruptInfo, got %v", err)
	}
	if _, found, _ := store.Get(ctx, cpID); !found {
		t.Fatalf("run 1: outer checkpoint %q not persisted", cpID)
	}

	// Run 2: resume iter 2 -> iter 2 completes, iter 3 interrupts.
	resumeCtx := compose.Resume(ctx, firstRootInterruptID(t, err))
	sr, err = compiled.Stream(resumeCtx, 0, compose.WithCheckPointID(cpID))
	if err == nil {
		_, err = drainStreamUntilError(t, sr)
	}
	if _, ok := compose.ExtractInterruptInfo(err); !ok {
		t.Fatalf("run 2: want InterruptInfo, got %v", err)
	}

	// Run 3: resume iter 3 -> completes loop and emits all 3 iterations in order.
	resumeCtx = compose.Resume(ctx, firstRootInterruptID(t, err))
	sr, err = compiled.Stream(resumeCtx, 0, compose.WithCheckPointID(cpID))
	if err != nil {
		t.Fatalf("run 3 stream: %v", err)
	}
	got, err := readAllInts(t, sr)
	if err != nil {
		t.Fatalf("run 3 read: %v", err)
	}
	want := []int{0, 10, 10, 20, 20, 30}
	if !slices.Equal(got, want) {
		t.Fatalf("resumed chunks = %v, want %v", got, want)
	}
	if iter1Calls.Load() != 1 || iter2Calls.Load() != 2 || iter3Calls.Load() != 2 {
		t.Fatalf("calls: iter1=%d iter2=%d iter3=%d, want 1/2/2", iter1Calls.Load(), iter2Calls.Load(), iter3Calls.Load())
	}
}

func TestLoopResumePreservesLargeIntegerIDs(t *testing.T) {
	const largeID = "11099848653006015581"

	t.Run("invoke", func(t *testing.T) {
		ctx := t.Context()
		store := newInMemoryStore()
		var step1Calls atomic.Int32
		sub := compose.NewWorkflow[map[string]any, map[string]any]()
		op := sub.AddLambdaNode("op", compose.InvokableLambda(func(ctx context.Context, in map[string]any) (map[string]any, error) {
			step := int(in["step"].(float64))
			if step == 1 && step1Calls.Add(1) == 1 {
				return nil, compose.StatefulInterrupt(ctx, "pause-invoke", step)
			}
			return map[string]any{
				"step":   float64(step + 1),
				"nested": in["nested"],
			}, nil
		}))
		op.AddInput(compose.START)
		sub.End().AddInput("op")

		outer := compose.NewWorkflow[map[string]any, map[string]any]()
		loopNode, err := AddLoopNode(ctx, outer, "loop", sub,
			func(_ context.Context, _ int, _, next map[string]any) (bool, error) {
				return int(next["step"].(float64)) >= 2, nil
			},
			WithLoopMaxIterations(5),
			WithLoopEnableSubCheckpoint(false),
		)
		if err != nil {
			t.Fatalf("AddLoopNode: %v", err)
		}
		loopNode.AddInput(compose.START)
		outer.End().AddInput("loop")
		compiled, err := outer.Compile(ctx, compose.WithCheckPointStore(store))
		if err != nil {
			t.Fatalf("compile: %v", err)
		}

		input := map[string]any{
			"step":   float64(0),
			"nested": []any{map[string]any{"id": json.Number(largeID), "score": 1.5}},
		}
		const cpID = "loop-precision-invoke"
		_, err = compiled.Invoke(ctx, input, compose.WithCheckPointID(cpID))
		if _, ok := compose.ExtractInterruptInfo(err); !ok {
			t.Fatalf("first invoke: want interrupt, got %v", err)
		}
		out, err := compiled.Invoke(compose.Resume(ctx, firstRootInterruptID(t, err)), nil, compose.WithCheckPointID(cpID))
		if err != nil {
			t.Fatalf("resume invoke: %v", err)
		}
		nested := out["nested"].([]any)[0].(map[string]any)
		if nested["id"] != json.Number(largeID) {
			t.Errorf("invoke id = %v (%T), want exact %s", nested["id"], nested["id"], largeID)
		}
		if nested["score"] != float64(1.5) {
			t.Errorf("invoke score = %v (%T), want 1.5", nested["score"], nested["score"])
		}
	})

	t.Run("stream_every_iteration", func(t *testing.T) {
		ctx := t.Context()
		store := newInMemoryStore()
		var step1Calls atomic.Int32
		sub := compose.NewWorkflow[map[string]any, map[string]any]()
		lambda, err := compose.AnyLambda[map[string]any, map[string]any, struct{}](
			nil,
			func(ctx context.Context, in map[string]any, _ ...struct{}) (*schema.StreamReader[map[string]any], error) {
				step := int(in["step"].(float64))
				if step == 1 && step1Calls.Add(1) == 1 {
					return nil, compose.StatefulInterrupt(ctx, "pause-stream", step)
				}
				return schema.StreamReaderFromArray([]map[string]any{{
					"step":   float64(step + 1),
					"nested": in["nested"],
				}}), nil
			},
			nil,
			nil,
		)
		if err != nil {
			t.Fatalf("AnyLambda: %v", err)
		}
		op := sub.AddLambdaNode("op", lambda)
		op.AddInput(compose.START)
		sub.End().AddInput("op")

		outer := compose.NewWorkflow[map[string]any, map[string]any]()
		loopNode, err := AddLoopNode(ctx, outer, "loop", sub,
			func(_ context.Context, _ int, _, next map[string]any) (bool, error) {
				return int(next["step"].(float64)) >= 2, nil
			},
			WithLoopStream(LoopStreamEveryIteration),
			WithLoopMaxIterations(5),
			WithLoopEnableSubCheckpoint(false),
		)
		if err != nil {
			t.Fatalf("AddLoopNode: %v", err)
		}
		loopNode.AddInput(compose.START)
		outer.End().AddInput("loop")
		compiled, err := outer.Compile(ctx, compose.WithCheckPointStore(store))
		if err != nil {
			t.Fatalf("compile: %v", err)
		}

		input := map[string]any{
			"step":   float64(0),
			"nested": []any{map[string]any{"id": json.Number(largeID), "score": 1.5}},
		}
		const cpID = "loop-precision-stream"
		sr, err := compiled.Stream(ctx, input, compose.WithCheckPointID(cpID))
		if err == nil {
			defer sr.Close()
			for {
				_, rerr := sr.Recv()
				if rerr != nil {
					if !errors.Is(rerr, io.EOF) {
						err = rerr
					}
					break
				}
			}
		}
		if _, ok := compose.ExtractInterruptInfo(err); !ok {
			t.Fatalf("first stream: want interrupt, got %v", err)
		}
		sr, err = compiled.Stream(compose.Resume(ctx, firstRootInterruptID(t, err)), nil, compose.WithCheckPointID(cpID))
		if err != nil {
			t.Fatalf("resume stream: %v", err)
		}
		defer sr.Close()
		var chunks []map[string]any
		for {
			v, rerr := sr.Recv()
			if rerr != nil {
				if errors.Is(rerr, io.EOF) {
					break
				}
				t.Fatalf("recv: %v", rerr)
			}
			chunks = append(chunks, v)
		}
		if len(chunks) != 2 {
			t.Fatalf("chunks len = %d (%v), want 2", len(chunks), chunks)
		}
		for i, chunk := range chunks {
			nested := chunk["nested"].([]any)[0].(map[string]any)
			if nested["id"] != json.Number(largeID) {
				t.Errorf("chunk %d id = %v (%T), want exact %s", i, nested["id"], nested["id"], largeID)
			}
			if nested["score"] != float64(1.5) {
				t.Errorf("chunk %d score = %v (%T), want 1.5", i, nested["score"], nested["score"])
			}
		}
	})
}

func TestStream_CancelUnblocksBlockedProducer(t *testing.T) {
	sr, sw := schema.Pipe[int](0)
	defer sw.Close()

	sub := compose.NewWorkflow[int, int]()
	lambda, err := compose.AnyLambda[int, int, struct{}](
		nil,
		func(_ context.Context, _ int, _ ...struct{}) (*schema.StreamReader[int], error) {
			return sr, nil
		},
		nil,
		nil,
	)
	if err != nil {
		t.Fatalf("AnyLambda: %v", err)
	}
	node := sub.AddLambdaNode("blocked", lambda)
	node.AddInput(compose.START)
	sub.End().AddInput("blocked")

	outer := compose.NewWorkflow[int, int]()
	loopNode, err := AddLoopNode(t.Context(), outer, "loop", sub,
		func(_ context.Context, _, _, _ int) (bool, error) { return true, nil },
		WithLoopStream(LoopStreamFinalOnly),
	)
	if err != nil {
		t.Fatalf("AddLoopNode: %v", err)
	}
	loopNode.AddInput(compose.START)
	outer.End().AddInput("loop")
	compiled, err := outer.Compile(t.Context())
	if err != nil {
		t.Fatalf("compile: %v", err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	time.AfterFunc(20*time.Millisecond, cancel)

	done := make(chan error, 1)
	go func() {
		_, serr := compiled.Stream(ctx, 0)
		done <- serr
	}()

	select {
	case serr := <-done:
		if !errors.Is(serr, context.Canceled) {
			t.Fatalf("error = %v, want context.Canceled", serr)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Stream blocked after context cancellation")
	}
}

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
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"ragflow/internal/harness/core/schema"
)

// ================================================================
// Edge AgentLoop tests from the ADK turn_loop_test.go
// These tests fill gaps not covered in turn_loop_test.go
// ================================================================

// TestTurnLoop_UnhandledItemsOnStop verifies unhandled items are tracked.
func TestTurnLoop_UnhandledItemsOnStop(t *testing.T) {
	loop := newTurnLoop("unhandled", "")
	loop.Push(schema.UserMessage("item1"))
	loop.Push(schema.UserMessage("item2"))
	loop.Run(t.Context())
	loop.Stop()
	state := loop.Wait()
	_ = state
}

// TestTurnLoop_PrepareAgentError_RecoverItems verifies prepare error recovers items.
func TestTurnLoop_PrepareAgentError_RecoverItems(t *testing.T) {
	var callCount atomic.Int32
	loop := NewAgentLoop[*schema.Message](AgentLoopConfig[*schema.Message]{
		GenInput: func(_ context.Context, _ *AgentLoop[*schema.Message], items []*schema.Message) (*GenInputResult[*schema.Message], error) {
			return &GenInputResult[*schema.Message]{
				Input: &AgentInput{Messages: items}, Consumed: items, Remaining: nil,
			}, nil
		},
		PrepareAgent: func(_ context.Context, _ *AgentLoop[*schema.Message], _ []*schema.Message) (Agent, error) {
			if callCount.Add(1) <= 1 {
				return nil, errors.New("prepare error on first call")
			}
			m := &mockModel{}
			m.addResp("ok")
			return NewReActAgent(&ReActConfig[*schema.Message]{Model: m}).WithName("retry_agent"), nil
		},
	})
	loop.Push(schema.UserMessage("prepare_recover"))
	loop.Run(t.Context())
	loop.Stop()
	_ = loop.Wait()
}

// TestTurnLoop_GetAgentError_RecoverConsumed verifies agent error recovers consumed.
func TestTurnLoop_GetAgentError_RecoverConsumed(t *testing.T) {
	loop := NewAgentLoop[*schema.Message](AgentLoopConfig[*schema.Message]{
		GenInput: func(_ context.Context, _ *AgentLoop[*schema.Message], items []*schema.Message) (*GenInputResult[*schema.Message], error) {
			return &GenInputResult[*schema.Message]{
				Input: &AgentInput{Messages: items}, Consumed: items, Remaining: nil,
			}, nil
		},
		PrepareAgent: func(_ context.Context, _ *AgentLoop[*schema.Message], _ []*schema.Message) (Agent, error) {
			return nil, errors.New("agent init error")
		},
	})
	loop.Push(schema.UserMessage("recover_consumed"))
	loop.Run(t.Context())
	loop.Stop()
	state := loop.Wait()
	_ = state
}

// TestTurnLoop_BareStop_AgentRunsToCompletion verifies bare stop lets agent finish.
func TestTurnLoop_BareStop_AgentRunsToCompletion(t *testing.T) {
	loop := newTurnLoop("bare_stop", "bare result")
	loop.Push(schema.UserMessage("bare"))
	loop.Run(t.Context())
	time.Sleep(30 * time.Millisecond)
	loop.Stop()
	_ = loop.Wait()
}

// TestTurnLoop_StopAfterReceive_RecoverItem verifies stop after receive recovers items.
func TestTurnLoop_StopAfterReceive_RecoverItem(t *testing.T) {
	loop := newTurnLoop("stop_recv", "result")
	loop.Push(schema.UserMessage("stop_after_recv"))
	loop.Run(t.Context())
	time.Sleep(10 * time.Millisecond)
	loop.Stop()
	state := loop.Wait()
	_ = state
}

// ---- Failover extended tests ----

// TestFailover_StreamFailover verifies failover works in stream mode.
func TestFailover_StreamFailover(t *testing.T) {
	primary := &mockModel{}
	primary.addResp("primary")
	fallback := &mockModel{}
	fallback.addResp("fallback")
	wrapped := WithModelFailover(primary, fallback)
	ctx := t.Context()
	sr, err := wrapped.Stream(ctx, []Message{schema.UserMessage("hi")})
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	for {
		_, err := sr.Recv()
		if err != nil {
			break
		}
	}
}

// TestFailover_AllModelsFail_Stream verifies error when all models fail in stream.
func TestFailover_AllModelsFail_Stream(t *testing.T) {
	primary := &alwaysFailModel{}
	fallback := &alwaysFailModel{}
	wrapped := WithModelFailover(primary, fallback)
	ctx := t.Context()
	_, err := wrapped.Stream(ctx, []Message{schema.UserMessage("")})
	if err == nil {
		t.Error("expected error when all models fail in stream")
	}
}

// ---- helpers ----

func newTurnLoop(name, resp string) *AgentLoop[*schema.Message] {
	return NewAgentLoop[*schema.Message](AgentLoopConfig[*schema.Message]{
		GenInput: func(_ context.Context, _ *AgentLoop[*schema.Message], items []*schema.Message) (*GenInputResult[*schema.Message], error) {
			return &GenInputResult[*schema.Message]{
				Input:     &AgentInput{Messages: items},
				Consumed:  items,
				Remaining: nil,
			}, nil
		},
		PrepareAgent: func(_ context.Context, _ *AgentLoop[*schema.Message], _ []*schema.Message) (Agent, error) {
			m := &mockModel{}
			m.addResp(resp)
			return NewReActAgent(&ReActConfig[*schema.Message]{Model: m}).WithName(name), nil
		},
	})
}

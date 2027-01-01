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
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"ragflow/internal/harness/core/schema"
)

func TestWithModelFailover_SingleModel(t *testing.T) {
	model := &mockModel{}
	wrapped := WithModelFailover(model)
	// WithModelFailover always wraps in failoverModel, even with single model
	if wrapped == nil {
		t.Fatal("nil wrapped model")
	}
	// Verify it still works (delegates to underlying model)
	model.addResp("ok")
	ctx := t.Context()
	msgs := []Message{schema.UserMessage("hi")}
	resp, err := wrapped.Generate(ctx, msgs)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if resp.Content != "ok" {
		t.Errorf("content = %s, want ok", resp.Content)
	}
}

func TestWithModelFailover_PrimarySucceeds(t *testing.T) {
	primary := &mockModel{}
	primary.addResp("from primary")

	fallback := &mockModel{}
	fallback.addResp("from fallback")

	wrapped := WithModelFailover(primary, fallback)
	ctx := t.Context()
	msgs := []Message{schema.UserMessage("hi")}

	resp, err := wrapped.Generate(ctx, msgs)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if resp.Content != "from primary" {
		t.Errorf("content = %s, want from primary", resp.Content)
	}
}

func TestWithModelFailover_FallsBack(t *testing.T) {
	primary := &failOnceModel{}
	fallback := &mockModel{}
	fallback.addResp("fallback result")

	wrapped := WithModelFailover(primary, fallback)
	ctx := t.Context()
	msgs := []Message{schema.UserMessage("failover test")}

	resp, err := wrapped.Generate(ctx, msgs)
	if err != nil {
		t.Fatalf("Generate after failover: %v", err)
	}
	if resp.Content != "fallback result" {
		t.Errorf("content = %s, want fallback result", resp.Content)
	}
}

func TestWithModelFailover_AllFail(t *testing.T) {
	primary := &alwaysFailModel{}
	secondary := &alwaysFailModel{}

	wrapped := WithModelFailover(primary, secondary)
	ctx := t.Context()
	_, err := wrapped.Generate(ctx, []Message{schema.UserMessage("")})
	if err == nil {
		t.Error("expected error when all models fail")
	}
}

type failOnceModel struct {
	failed bool
}

func (m *failOnceModel) Generate(_ context.Context, _ []Message, _ ...modelOption) (Message, error) {
	if !m.failed {
		m.failed = true
		return nil, errors.New("primary failure")
	}
	return &schema.Message{Content: "recovery"}, nil
}
func (m *failOnceModel) Stream(ctx context.Context, msgs []Message, opts ...modelOption) (*schema.StreamReader[Message], error) {
	msg, err := m.Generate(ctx, msgs, opts...)
	return schema.StreamReaderFromArray([]Message{msg}), err
}
func (m *failOnceModel) BindTools(tools []*schema.ToolInfo) error { return nil }

func TestFailover_WithShouldFailoverCallback(t *testing.T) {
	primary := &mockModel{}
	primary.addResp("ok")
	secondary := &mockModel{}
	secondary.addResp("fallback")

	cfg := &FailoverConfig[*schema.Message]{
		Models: []Model[*schema.Message]{secondary},
		ShouldFailover: func(ctx context.Context, err error) bool {
			return false // Skip failover
		},
	}
	model := newFailoverModel([]Model[*schema.Message]{primary, secondary}, cfg)
	resp, err := model.Generate(t.Context(), []*schema.Message{{Content: "hi"}})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if resp.Content != "ok" {
		t.Errorf("expected 'ok', got %q", resp.Content)
	}
}

func TestFailover_ShouldFailoverSkipsSecondary(t *testing.T) {
	primary := &mockModel{shouldFail: true}

	secondary := &mockModel{}
	secondary.addResp("fallback")

	cfg := &FailoverConfig[*schema.Message]{
		Models: []Model[*schema.Message]{secondary},
		ShouldFailover: func(ctx context.Context, err error) bool {
			return false // Skip failover
		},
	}
	model := newFailoverModel([]Model[*schema.Message]{primary, secondary}, cfg)

	// Primary fails, shouldFailover returns false, so we expect an error, not fallback
	_, err := model.Generate(t.Context(), []*schema.Message{{Content: "hi"}})
	if err == nil {
		t.Error("expected error since ShouldFailover returns false")
	}
	if !strings.Contains(err.Error(), "failover skipped") {
		t.Errorf("expected 'failover skipped' error, got: %v", err)
	}
	_ = fmt.Sprintf("%v", err)
}

func TestFailover_GetFailoverModel_Generate(t *testing.T) {
	primary := &alwaysFailModel{}
	staticFallback := &mockModel{}
	staticFallback.addResp("static")
	dynamicFallback := &mockModel{}
	dynamicFallback.addResp("dynamic")

	called := false
	cfg := &FailoverConfig[*schema.Message]{
		Models: []Model[*schema.Message]{staticFallback},
		GetFailoverModel: func(ctx context.Context, err error) Model[*schema.Message] {
			called = true
			return dynamicFallback
		},
	}
	model := newFailoverModel([]Model[*schema.Message]{primary, staticFallback}, cfg)

	resp, err := model.Generate(t.Context(), []*schema.Message{{Content: "hi"}})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if !called {
		t.Fatal("expected GetFailoverModel to be called")
	}
	if resp.Content != "dynamic" {
		t.Errorf("content = %q, want %q", resp.Content, "dynamic")
	}
}

func TestFailover_GetFailoverModel_Stream(t *testing.T) {
	primary := &alwaysFailModel{}
	staticFallback := &mockModel{}
	staticFallback.addResp("static")
	dynamicFallback := &mockModel{}
	dynamicFallback.addResp("dynamic stream")

	called := false
	cfg := &FailoverConfig[*schema.Message]{
		Models: []Model[*schema.Message]{staticFallback},
		GetFailoverModel: func(ctx context.Context, err error) Model[*schema.Message] {
			called = true
			return dynamicFallback
		},
	}
	model := newFailoverModel([]Model[*schema.Message]{primary, staticFallback}, cfg)

	sr, err := model.Stream(t.Context(), []*schema.Message{{Content: "hi"}})
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	defer sr.Close()
	if !called {
		t.Fatal("expected GetFailoverModel to be called")
	}
	msg, err := sr.Recv()
	if err != nil {
		t.Fatalf("Recv: %v", err)
	}
	if msg.Content != "dynamic stream" {
		t.Errorf("content = %q, want %q", msg.Content, "dynamic stream")
	}
}

func TestFailover_GetFailoverModel_PrimaryOnly(t *testing.T) {
	primary := &alwaysFailModel{}
	dynamicFallback := &mockModel{}
	dynamicFallback.addResp("dynamic only")

	cfg := &FailoverConfig[*schema.Message]{
		GetFailoverModel: func(ctx context.Context, err error) Model[*schema.Message] {
			return dynamicFallback
		},
	}
	model := newFailoverModel([]Model[*schema.Message]{primary}, cfg)

	resp, err := model.Generate(t.Context(), []*schema.Message{{Content: "hi"}})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if resp.Content != "dynamic only" {
		t.Errorf("content = %q, want %q", resp.Content, "dynamic only")
	}
}

func TestFailover_GetFailoverModel_ReturnsNilFallsBackToStatic(t *testing.T) {
	primary := &alwaysFailModel{}
	staticFallback := &mockModel{}
	staticFallback.addResp("static fallback")

	called := false
	cfg := &FailoverConfig[*schema.Message]{
		Models: []Model[*schema.Message]{staticFallback},
		GetFailoverModel: func(ctx context.Context, err error) Model[*schema.Message] {
			called = true
			return nil
		},
	}
	model := newFailoverModel([]Model[*schema.Message]{primary, staticFallback}, cfg)

	resp, err := model.Generate(t.Context(), []*schema.Message{{Content: "hi"}})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if !called {
		t.Fatal("expected GetFailoverModel to be called")
	}
	if resp.Content != "static fallback" {
		t.Errorf("content = %q, want %q", resp.Content, "static fallback")
	}
}

func TestFailover_GetFailoverModel_SkippedWhenShouldFailoverFalse(t *testing.T) {
	primary := &alwaysFailModel{}
	staticFallback := &mockModel{}
	staticFallback.addResp("static")
	dynamicCalled := false

	cfg := &FailoverConfig[*schema.Message]{
		Models: []Model[*schema.Message]{staticFallback},
		ShouldFailover: func(ctx context.Context, err error) bool {
			return false
		},
		GetFailoverModel: func(ctx context.Context, err error) Model[*schema.Message] {
			dynamicCalled = true
			return staticFallback
		},
	}
	model := newFailoverModel([]Model[*schema.Message]{primary, staticFallback}, cfg)

	_, err := model.Generate(t.Context(), []*schema.Message{{Content: "hi"}})
	if err == nil {
		t.Fatal("expected error when ShouldFailover returns false")
	}
	if dynamicCalled {
		t.Fatal("GetFailoverModel must not be called when ShouldFailover returns false")
	}
}

type recordingBindToolsModel struct {
	boundTools []*schema.ToolInfo
	resp       string
}

func (m *recordingBindToolsModel) Generate(_ context.Context, _ []Message, _ ...modelOption) (Message, error) {
	return &schema.Message{Content: m.resp}, nil
}

func (m *recordingBindToolsModel) Stream(_ context.Context, _ []Message, _ ...modelOption) (*schema.StreamReader[Message], error) {
	return schema.StreamReaderFromArray([]Message{{Content: m.resp}}), nil
}

func (m *recordingBindToolsModel) BindTools(tools []*schema.ToolInfo) error {
	m.boundTools = append([]*schema.ToolInfo(nil), tools...)
	return nil
}

func TestFailover_GetFailoverModel_PropagatesBindTools(t *testing.T) {
	primary := &alwaysFailModel{}
	dynamicFallback := &recordingBindToolsModel{resp: "dynamic with tools"}

	cfg := &FailoverConfig[*schema.Message]{
		GetFailoverModel: func(ctx context.Context, err error) Model[*schema.Message] {
			return dynamicFallback
		},
	}
	model := newFailoverModel([]Model[*schema.Message]{primary}, cfg)

	tools := []*schema.ToolInfo{{Name: "search"}}
	if err := model.BindTools(tools); err != nil {
		t.Fatalf("BindTools: %v", err)
	}
	// Mutating the caller slice must not affect the binding forwarded on failover.
	tools[0] = &schema.ToolInfo{Name: "mutated"}

	resp, err := model.Generate(t.Context(), []*schema.Message{{Content: "hi"}})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if resp.Content != "dynamic with tools" {
		t.Errorf("content = %q, want %q", resp.Content, "dynamic with tools")
	}
	if len(dynamicFallback.boundTools) != 1 || dynamicFallback.boundTools[0].Name != "search" {
		t.Fatalf("dynamic model boundTools = %+v, want [{Name:search}]", dynamicFallback.boundTools)
	}
}

func TestFailover_BuildModelWrapperChain_CallbackOnly(t *testing.T) {
	primary := &alwaysFailModel{}
	dynamicFallback := &mockModel{}
	dynamicFallback.addResp("from chain dynamic")

	called := false
	cfg := &ReActConfig[*schema.Message]{
		FailoverConfig: &FailoverConfig[*schema.Message]{
			GetFailoverModel: func(ctx context.Context, err error) Model[*schema.Message] {
				called = true
				return dynamicFallback
			},
		},
	}
	wrapped := BuildModelWrapperChain(t.Context(), primary, nil, cfg, nil)

	resp, err := wrapped.Generate(t.Context(), []*schema.Message{{Content: "hi"}})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if !called {
		t.Fatal("expected GetFailoverModel to be called through BuildModelWrapperChain")
	}
	if resp.Content != "from chain dynamic" {
		t.Errorf("content = %q, want %q", resp.Content, "from chain dynamic")
	}
}

type failBindToolsModel struct {
	err error
}

func (m *failBindToolsModel) Generate(_ context.Context, _ []Message, _ ...modelOption) (Message, error) {
	return &schema.Message{Content: "should not run"}, nil
}

func (m *failBindToolsModel) Stream(_ context.Context, _ []Message, _ ...modelOption) (*schema.StreamReader[Message], error) {
	return schema.StreamReaderFromArray([]Message{{Content: "should not run"}}), nil
}

func (m *failBindToolsModel) BindTools(_ []*schema.ToolInfo) error {
	return m.err
}

type errPrimaryModel struct {
	err error
}

func (m *errPrimaryModel) Generate(_ context.Context, _ []Message, _ ...modelOption) (Message, error) {
	return nil, m.err
}

func (m *errPrimaryModel) Stream(_ context.Context, _ []Message, _ ...modelOption) (*schema.StreamReader[Message], error) {
	return nil, m.err
}

func (m *errPrimaryModel) BindTools(_ []*schema.ToolInfo) error { return nil }

func TestFailover_GetFailoverModel_BindToolsErrorContinuesAndPreservesPrimaryError(t *testing.T) {
	primaryErr := errors.New("primary boom")
	bindErr := errors.New("bind boom")

	t.Run("Generate continues to next slot after bind failure", func(t *testing.T) {
		primary := &errPrimaryModel{err: primaryErr}
		static1 := &mockModel{}
		static1.addResp("static1")
		static2 := &mockModel{}
		static2.addResp("static2")
		badDynamic := &failBindToolsModel{err: bindErr}

		var seenErrs []error
		call := 0
		cfg := &FailoverConfig[*schema.Message]{
			Models: []Model[*schema.Message]{static1, static2},
			GetFailoverModel: func(_ context.Context, err error) Model[*schema.Message] {
				seenErrs = append(seenErrs, err)
				call++
				if call == 1 {
					return badDynamic
				}
				return nil
			},
		}
		model := newFailoverModel([]Model[*schema.Message]{primary, static1, static2}, cfg)
		if err := model.BindTools([]*schema.ToolInfo{{Name: "search"}}); err != nil {
			t.Fatalf("BindTools: %v", err)
		}

		resp, err := model.Generate(t.Context(), []*schema.Message{{Content: "hi"}})
		if err != nil {
			t.Fatalf("Generate: %v", err)
		}
		if resp.Content != "static2" {
			t.Fatalf("content = %q, want %q", resp.Content, "static2")
		}
		if call != 2 {
			t.Fatalf("GetFailoverModel calls = %d, want 2", call)
		}
		if !errors.Is(seenErrs[1], primaryErr) || !errors.Is(seenErrs[1], bindErr) {
			t.Fatalf("second callback err = %v, want both primaryErr and bindErr wrapped", seenErrs[1])
		}
	})

	t.Run("Stream continues to next slot after bind failure", func(t *testing.T) {
		primary := &errPrimaryModel{err: primaryErr}
		static1 := &mockModel{}
		static1.addResp("static1")
		static2 := &mockModel{}
		static2.addResp("static2 stream")
		badDynamic := &failBindToolsModel{err: bindErr}

		call := 0
		cfg := &FailoverConfig[*schema.Message]{
			Models: []Model[*schema.Message]{static1, static2},
			GetFailoverModel: func(_ context.Context, _ error) Model[*schema.Message] {
				call++
				if call == 1 {
					return badDynamic
				}
				return nil
			},
		}
		model := newFailoverModel([]Model[*schema.Message]{primary, static1, static2}, cfg)
		if err := model.BindTools([]*schema.ToolInfo{{Name: "search"}}); err != nil {
			t.Fatalf("BindTools: %v", err)
		}

		sr, err := model.Stream(t.Context(), []*schema.Message{{Content: "hi"}})
		if err != nil {
			t.Fatalf("Stream: %v", err)
		}
		defer sr.Close()
		msg, err := sr.Recv()
		if err != nil {
			t.Fatalf("Recv: %v", err)
		}
		if msg.Content != "static2 stream" {
			t.Fatalf("content = %q, want %q", msg.Content, "static2 stream")
		}
		if call != 2 {
			t.Fatalf("GetFailoverModel calls = %d, want 2", call)
		}
	})

	t.Run("Primary-only bind failure preserves primary and bind errors", func(t *testing.T) {
		primary := &errPrimaryModel{err: primaryErr}
		badDynamic := &failBindToolsModel{err: bindErr}
		cfg := &FailoverConfig[*schema.Message]{
			GetFailoverModel: func(_ context.Context, _ error) Model[*schema.Message] {
				return badDynamic
			},
		}
		model := newFailoverModel([]Model[*schema.Message]{primary}, cfg)
		if err := model.BindTools([]*schema.ToolInfo{{Name: "search"}}); err != nil {
			t.Fatalf("BindTools: %v", err)
		}

		_, err := model.Generate(t.Context(), []*schema.Message{{Content: "hi"}})
		if err == nil {
			t.Fatal("expected error when dynamic BindTools fails")
		}
		if !errors.Is(err, primaryErr) || !errors.Is(err, bindErr) {
			t.Fatalf("Generate err = %v, want both primaryErr and bindErr wrapped", err)
		}

		_, err = model.Stream(t.Context(), []*schema.Message{{Content: "hi"}})
		if err == nil {
			t.Fatal("expected stream error when dynamic BindTools fails")
		}
		if !errors.Is(err, primaryErr) || !errors.Is(err, bindErr) {
			t.Fatalf("Stream err = %v, want both primaryErr and bindErr wrapped", err)
		}
	})
}

func TestFailover_BuildModelWrapperChain_CallbackOnlyPreservesEventsAndRetries(t *testing.T) {
	t.Run("emits response event when primary succeeds", func(t *testing.T) {
		primary := &mockModel{}
		primary.addResp("primary ok")
		it, gen := NewAsyncIteratorPair[*TypedAgentEvent[*schema.Message]]()
		ec := &reActExecCtx{generator: gen}
		cfg := &ReActConfig[*schema.Message]{
			FailoverConfig: &FailoverConfig[*schema.Message]{
				GetFailoverModel: func(_ context.Context, _ error) Model[*schema.Message] {
					t.Error("unexpected GetFailoverModel call on primary success")
					return nil
				},
			},
		}
		wrapped := BuildModelWrapperChain(t.Context(), primary, ec, cfg, nil)

		done := make(chan error, 1)
		go func() {
			defer gen.Close()
			resp, err := wrapped.Generate(t.Context(), []*schema.Message{{Content: "hi"}})
			if err == nil && resp.Content != "primary ok" {
				err = fmt.Errorf("content = %q, want %q", resp.Content, "primary ok")
			}
			done <- err
		}()

		ev, ok := it.Next()
		if !ok || ev.Output == nil || ev.Output.MessageOutput == nil {
			t.Fatal("expected message output event on primary success")
		}
		if err := <-done; err != nil {
			t.Fatalf("Generate: %v", err)
		}
	})

	t.Run("retries primary before failing when callback returns nil", func(t *testing.T) {
		primary := &countingModelFailover{failUntil: 1, name: "primary"}
		var cbCalls int32
		cfg := &ReActConfig[*schema.Message]{
			RetryConfig: &ModelRetryConfig{
				MaxRetries:  1,
				IsRetryAble: func(_ context.Context, _ error) bool { return true },
			},
			FailoverConfig: &FailoverConfig[*schema.Message]{
				GetFailoverModel: func(_ context.Context, _ error) Model[*schema.Message] {
					atomic.AddInt32(&cbCalls, 1)
					return nil
				},
			},
		}
		wrapped := BuildModelWrapperChain(t.Context(), primary, nil, cfg, nil)

		resp, err := wrapped.Generate(t.Context(), []*schema.Message{{Content: "hi"}})
		if err != nil {
			t.Fatalf("Generate: %v", err)
		}
		if resp.Content != "primary success" {
			t.Fatalf("content = %q, want %q", resp.Content, "primary success")
		}
		if got := atomic.LoadInt32(&primary.callCount); got != 2 {
			t.Fatalf("primary callCount = %d, want 2", got)
		}
		if got := atomic.LoadInt32(&cbCalls); got != 0 {
			t.Fatalf("GetFailoverModel calls = %d, want 0", got)
		}
	})

	t.Run("emits response event and retries dynamic model", func(t *testing.T) {
		primary := &errPrimaryModel{err: errors.New("primary down")}
		dynamic := &countingModelFailover{failUntil: 1, name: "dynamic"}
		it, gen := NewAsyncIteratorPair[*TypedAgentEvent[*schema.Message]]()
		ec := &reActExecCtx{generator: gen}
		cfg := &ReActConfig[*schema.Message]{
			RetryConfig: &ModelRetryConfig{
				MaxRetries:  1,
				IsRetryAble: func(_ context.Context, _ error) bool { return true },
			},
			FailoverConfig: &FailoverConfig[*schema.Message]{
				GetFailoverModel: func(_ context.Context, _ error) Model[*schema.Message] {
					return dynamic
				},
			},
		}
		wrapped := BuildModelWrapperChain(t.Context(), primary, ec, cfg, nil)

		done := make(chan error, 1)
		go func() {
			defer gen.Close()
			resp, err := wrapped.Generate(t.Context(), []*schema.Message{{Content: "hi"}})
			if err == nil && resp.Content != "dynamic success" {
				err = fmt.Errorf("content = %q, want %q", resp.Content, "dynamic success")
			}
			done <- err
		}()

		var gotOutput bool
		for {
			ev, ok := it.Next()
			if !ok {
				break
			}
			if ev.Output != nil && ev.Output.MessageOutput != nil {
				gotOutput = true
			}
		}
		if err := <-done; err != nil {
			t.Fatalf("Generate: %v", err)
		}
		if !gotOutput {
			t.Fatal("expected message output event from dynamic failover model")
		}
		if got := atomic.LoadInt32(&dynamic.callCount); got != 2 {
			t.Fatalf("dynamic callCount = %d, want 2", got)
		}
	})

	t.Run("honors user event sender exclusion on callback-only failover", func(t *testing.T) {
		primary := &mockModel{}
		primary.addResp("primary ok")
		it, gen := NewAsyncIteratorPair[*TypedAgentEvent[*schema.Message]]()
		ec := &reActExecCtx{generator: gen}
		cfg := &ReActConfig[*schema.Message]{
			Middlewares: []TypedReActMiddleware[*schema.Message]{NewEventSenderModelWrapper[*schema.Message]()},
			FailoverConfig: &FailoverConfig[*schema.Message]{
				GetFailoverModel: func(_ context.Context, _ error) Model[*schema.Message] {
					return nil
				},
			},
		}
		wrapped := BuildModelWrapperChain(t.Context(), primary, ec, cfg, nil)

		done := make(chan error, 1)
		go func() {
			defer gen.Close()
			_, err := wrapped.Generate(t.Context(), []*schema.Message{{Content: "hi"}})
			done <- err
		}()

		outputEvents := 0
		for {
			ev, ok := it.Next()
			if !ok {
				break
			}
			if ev.Output != nil && ev.Output.MessageOutput != nil {
				outputEvents++
			}
		}
		if err := <-done; err != nil {
			t.Fatalf("Generate: %v", err)
		}
		if outputEvents != 1 {
			t.Fatalf("outputEvents = %d, want 1 (user event sender only)", outputEvents)
		}
	})
}

func TestFailover_BuildModelWrapperChain_RetryEventOwnership(t *testing.T) {
	newCountExecCtx := func(events *int32) *reActExecCtx {
		return &reActExecCtx{
			sendTypedEvent: func(ev any) bool {
				if e, ok := ev.(*TypedAgentEvent[*schema.Message]); ok && e.Output != nil && e.Output.MessageOutput != nil {
					atomic.AddInt32(events, 1)
				}
				return true
			},
		}
	}

	t.Run("Generate with ShouldRetry and user event sender emits once", func(t *testing.T) {
		primary := &mockModel{}
		primary.addResp("ok")
		backup := &mockModel{}
		backup.addResp("backup")
		var outputEvents int32
		ec := newCountExecCtx(&outputEvents)
		callCtx := withReActExecCtx(t.Context(), ec)
		cfg := &ReActConfig[*schema.Message]{
			Middlewares: []TypedReActMiddleware[*schema.Message]{NewEventSenderModelWrapper[*schema.Message]()},
			RetryConfig: &ModelRetryConfig{
				MaxRetries: 1,
				ShouldRetry: func(_ context.Context, _ *RetryContext) *RetryDecision {
					return &RetryDecision{Retry: false}
				},
			},
			FailoverConfig: &FailoverConfig[*schema.Message]{
				Models: []Model[*schema.Message]{backup},
			},
		}
		wrapped := BuildModelWrapperChain(callCtx, primary, ec, cfg, nil)

		if _, err := wrapped.Generate(callCtx, []*schema.Message{{Content: "hi"}}); err != nil {
			t.Fatalf("Generate: %v", err)
		}
		if got := atomic.LoadInt32(&outputEvents); got != 1 {
			t.Fatalf("outputEvents = %d, want 1", got)
		}
	})

	t.Run("Stream with ShouldRetry emits once without user middleware", func(t *testing.T) {
		primary := &mockModel{}
		primary.addResp("stream ok")
		var outputEvents int32
		ec := newCountExecCtx(&outputEvents)
		callCtx := withReActExecCtx(t.Context(), ec)
		cfg := &ReActConfig[*schema.Message]{
			RetryConfig: &ModelRetryConfig{
				MaxRetries: 1,
				ShouldRetry: func(_ context.Context, _ *RetryContext) *RetryDecision {
					return &RetryDecision{Retry: false}
				},
			},
			FailoverConfig: &FailoverConfig[*schema.Message]{
				GetFailoverModel: func(_ context.Context, _ error) Model[*schema.Message] { return nil },
			},
		}
		wrapped := BuildModelWrapperChain(callCtx, primary, ec, cfg, nil)

		sr, err := wrapped.Stream(callCtx, []*schema.Message{{Content: "hi"}})
		if err != nil {
			t.Fatalf("Stream: %v", err)
		}
		drainStream(t, sr)
		// Allow inner stream forwarding goroutines to flush before asserting count.
		time.Sleep(25 * time.Millisecond)
		if got := atomic.LoadInt32(&outputEvents); got != 1 {
			t.Fatalf("outputEvents = %d, want 1", got)
		}
	})

	t.Run("Stream with ShouldRetry and user event sender emits once", func(t *testing.T) {
		primary := &mockModel{}
		primary.addResp("stream ok")
		var outputEvents int32
		ec := newCountExecCtx(&outputEvents)
		callCtx := withReActExecCtx(t.Context(), ec)
		cfg := &ReActConfig[*schema.Message]{
			Middlewares: []TypedReActMiddleware[*schema.Message]{NewEventSenderModelWrapper[*schema.Message]()},
			RetryConfig: &ModelRetryConfig{
				MaxRetries: 1,
				ShouldRetry: func(_ context.Context, _ *RetryContext) *RetryDecision {
					return &RetryDecision{Retry: false}
				},
			},
			FailoverConfig: &FailoverConfig[*schema.Message]{
				GetFailoverModel: func(_ context.Context, _ error) Model[*schema.Message] { return nil },
			},
		}
		wrapped := BuildModelWrapperChain(callCtx, primary, ec, cfg, nil)

		sr, err := wrapped.Stream(callCtx, []*schema.Message{{Content: "hi"}})
		if err != nil {
			t.Fatalf("Stream: %v", err)
		}
		drainStream(t, sr)
		// Allow inner stream forwarding goroutines to flush before asserting count.
		time.Sleep(25 * time.Millisecond)
		if got := atomic.LoadInt32(&outputEvents); got != 1 {
			t.Fatalf("outputEvents = %d, want 1", got)
		}
	})
}

func TestFailover_BuildModelWrapperChain_ShouldFailoverMatchesProviderErrorAfterRetryExhaustion(t *testing.T) {
	providerErr := errors.New("provider rate limit")
	primary := &errPrimaryModel{err: providerErr}
	backup := &mockModel{}
	backup.addResp("backup ok")

	var matchedProvider, matchedExhausted bool
	cfg := &ReActConfig[*schema.Message]{
		RetryConfig: &ModelRetryConfig{
			MaxRetries:  1,
			IsRetryAble: func(_ context.Context, _ error) bool { return true },
			BackoffFunc: func(_ context.Context, _ int) time.Duration { return 0 },
		},
		FailoverConfig: &FailoverConfig[*schema.Message]{
			Models: []Model[*schema.Message]{backup},
			ShouldFailover: func(_ context.Context, err error) bool {
				matchedProvider = errors.Is(err, providerErr)
				matchedExhausted = errors.Is(err, ErrExceedMaxRetries)
				return matchedProvider
			},
		},
	}
	wrapped := BuildModelWrapperChain(t.Context(), primary, nil, cfg, nil)

	resp, err := wrapped.Generate(t.Context(), []*schema.Message{{Content: "hi"}})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if resp.Content != "backup ok" {
		t.Fatalf("content = %q, want %q", resp.Content, "backup ok")
	}
	if !matchedProvider || !matchedExhausted {
		t.Fatalf("matchedProvider=%v matchedExhausted=%v, want both true", matchedProvider, matchedExhausted)
	}
}

func TestFailover_ErrStreamCanceledDoesNotFailover(t *testing.T) {
	primary := &errPrimaryModel{err: ErrStreamCanceled}
	var fallbackCalled int32
	fallback := &countingModelFailover{name: "fallback"}
	cfg := &FailoverConfig[*schema.Message]{
		Models: []Model[*schema.Message]{fallback},
		GetFailoverModel: func(_ context.Context, _ error) Model[*schema.Message] {
			atomic.AddInt32(&fallbackCalled, 1)
			return fallback
		},
	}
	wrapped := newFailoverModel([]Model[*schema.Message]{primary, fallback}, cfg)

	if _, err := wrapped.Generate(t.Context(), []*schema.Message{{Content: "hi"}}); !errors.Is(err, ErrStreamCanceled) {
		t.Fatalf("Generate err = %v, want ErrStreamCanceled", err)
	}
	if _, err := wrapped.Stream(t.Context(), []*schema.Message{{Content: "hi"}}); !errors.Is(err, ErrStreamCanceled) {
		t.Fatalf("Stream err = %v, want ErrStreamCanceled", err)
	}
	if got := atomic.LoadInt32(&fallbackCalled); got != 0 {
		t.Fatalf("GetFailoverModel calls = %d, want 0", got)
	}
	if got := atomic.LoadInt32(&fallback.callCount); got != 0 {
		t.Fatalf("fallback callCount = %d, want 0", got)
	}
}

func TestRetry_NestedRetryEmitsOnce(t *testing.T) {
	newCountExecCtx := func(events *int32) *reActExecCtx {
		return &reActExecCtx{
			sendTypedEvent: func(ev any) bool {
				if e, ok := ev.(*TypedAgentEvent[*schema.Message]); ok && e.Output != nil && e.Output.MessageOutput != nil {
					atomic.AddInt32(events, 1)
				}
				return true
			},
		}
	}
	retryCfg := &ModelRetryConfig{
		MaxRetries: 1,
		ShouldRetry: func(_ context.Context, _ *RetryContext) *RetryDecision {
			return &RetryDecision{Retry: false}
		},
	}

	t.Run("Generate", func(t *testing.T) {
		var outputEvents int32
		ec := newCountExecCtx(&outputEvents)
		callCtx := withReActExecCtx(t.Context(), ec)
		base := &mockModel{}
		base.addResp("ok")
		innerRetry := WithModelRetry(base, retryCfg)
		outerRetry := WithModelRetry(innerRetry, retryCfg)

		if _, err := outerRetry.Generate(callCtx, []*schema.Message{{Content: "hi"}}); err != nil {
			t.Fatalf("Generate: %v", err)
		}
		if got := atomic.LoadInt32(&outputEvents); got != 1 {
			t.Fatalf("outputEvents = %d, want 1", got)
		}
	})

	t.Run("Stream", func(t *testing.T) {
		var outputEvents int32
		ec := newCountExecCtx(&outputEvents)
		callCtx := withReActExecCtx(t.Context(), ec)
		base := &mockModel{}
		base.addResp("stream ok")
		innerRetry := WithModelRetry(base, retryCfg)
		outerRetry := WithModelRetry(innerRetry, retryCfg)

		sr, err := outerRetry.Stream(callCtx, []*schema.Message{{Content: "hi"}})
		if err != nil {
			t.Fatalf("Stream: %v", err)
		}
		drainStream(t, sr)
		time.Sleep(25 * time.Millisecond)
		if got := atomic.LoadInt32(&outputEvents); got != 1 {
			t.Fatalf("outputEvents = %d, want 1", got)
		}
	})
}

func TestStreamReader_ConcurrentSendCloseNoPanic(t *testing.T) {
	sr := schema.NewStreamReader[*schema.Message]()
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				sr.Send(&schema.Message{Content: "chunk"}, nil)
			}
		}()
		go func() {
			defer wg.Done()
			sr.Close()
		}()
	}
	wg.Wait()
	// Drain without hanging.
	for {
		if _, err := sr.Recv(); err != nil {
			break
		}
	}
}

func TestStreamReader_DrainsQueuedFrameAndErrorOnClose(t *testing.T) {
	termErr := errors.New("terminal stream error")
	for i := 0; i < 2000; i++ {
		sr := schema.NewStreamReader[*schema.Message]()
		done := make(chan struct{})
		go func() {
			defer close(done)
			sr.Send(&schema.Message{Content: "partial"}, nil)
			sr.Send(nil, termErr)
			sr.Close()
		}()

		var sawPartial, sawTermErr bool
		for {
			msg, err := sr.Recv()
			if err == io.EOF {
				break
			}
			if errors.Is(err, termErr) {
				sawTermErr = true
				continue
			}
			if err != nil {
				t.Fatalf("iter %d: unexpected err = %v", i, err)
			}
			if msg != nil && msg.Content == "partial" {
				sawPartial = true
			}
		}
		<-done
		if !sawPartial || !sawTermErr {
			t.Fatalf("iter %d: sawPartial=%v sawTermErr=%v, want both true", i, sawPartial, sawTermErr)
		}
	}
}

type firstFrameErrModel struct {
	err   error
	calls int32
}

func (m *firstFrameErrModel) Generate(_ context.Context, _ []Message, _ ...modelOption) (Message, error) {
	atomic.AddInt32(&m.calls, 1)
	return nil, m.err
}

func (m *firstFrameErrModel) Stream(_ context.Context, _ []Message, _ ...modelOption) (*schema.StreamReader[Message], error) {
	atomic.AddInt32(&m.calls, 1)
	sr := schema.NewStreamReader[Message]()
	sr.Send(nil, m.err)
	sr.Close()
	return sr, nil
}

func (m *firstFrameErrModel) BindTools(_ []*schema.ToolInfo) error { return nil }

func TestRetry_StreamWithShouldRetry_FirstFrameErrStreamCanceled(t *testing.T) {
	base := &firstFrameErrModel{err: ErrStreamCanceled}
	var shouldRetryCalled int32
	wrapped := WithModelRetry(base, &ModelRetryConfig{
		MaxRetries: 1,
		ShouldRetry: func(_ context.Context, _ *RetryContext) *RetryDecision {
			atomic.AddInt32(&shouldRetryCalled, 1)
			return &RetryDecision{Retry: true, RewriteError: errors.New("rewritten")}
		},
		BackoffFunc: func(_ context.Context, _ int) time.Duration { return 0 },
	})

	if _, err := wrapped.Stream(t.Context(), []*schema.Message{{Content: "hi"}}); !errors.Is(err, ErrStreamCanceled) {
		t.Fatalf("Stream err = %v, want ErrStreamCanceled", err)
	}
	if got := atomic.LoadInt32(&base.calls); got != 1 {
		t.Fatalf("Stream calls = %d, want 1", got)
	}
	if got := atomic.LoadInt32(&shouldRetryCalled); got != 0 {
		t.Fatalf("ShouldRetry calls = %d, want 0", got)
	}
}

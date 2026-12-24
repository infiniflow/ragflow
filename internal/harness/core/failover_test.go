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
	"strings"
	"testing"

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

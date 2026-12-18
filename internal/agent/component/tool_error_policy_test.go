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
	"context"
	"errors"
	"strings"
	"testing"

	einotool "github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
)

// errorTool is a minimal InvokableTool that always returns the given error.
type errorTool struct {
	name string
	err  error
}

func (t *errorTool) Info(_ context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{Name: t.name}, nil
}

func (t *errorTool) InvokableRun(_ context.Context, _ string, _ ...einotool.Option) (string, error) {
	return "", t.err
}

// successTool is a minimal InvokableTool that returns a fixed result.
type successTool struct {
	name   string
	result string
}

func (t *successTool) Info(_ context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{Name: t.name}, nil
}

func (t *successTool) InvokableRun(_ context.Context, _ string, _ ...einotool.Option) (string, error) {
	return t.result, nil
}

func TestWrapToolErrorsAsResults_ConvertsToolError(t *testing.T) {
	tool := &errorTool{name: "failing_tool", err: errors.New("connection refused")}
	wrapped := wrapToolErrorsAsResults([]einotool.BaseTool{tool})
	result, err := wrapped[0].(einotool.InvokableTool).InvokableRun(context.Background(), "{}")
	if err != nil {
		t.Fatalf("expected nil error, got %v", err)
	}
	if result == "" {
		t.Fatal("expected non-empty result")
	}
	// The result should contain the original error message.
	if !strings.Contains(result, "connection refused") {
		t.Errorf("result %q does not contain the error message", result)
	}
	// The result should contain the _ERROR marker.
	if !strings.Contains(result, "_ERROR") {
		t.Errorf("result %q does not contain _ERROR marker", result)
	}
}

func TestWrapToolErrorsAsResults_PassesThroughSuccess(t *testing.T) {
	tool := &successTool{name: "ok_tool", result: "all good"}
	wrapped := wrapToolErrorsAsResults([]einotool.BaseTool{tool})
	result, err := wrapped[0].(einotool.InvokableTool).InvokableRun(context.Background(), "{}")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result != "all good" {
		t.Errorf("result = %q, want %q", result, "all good")
	}
}

func TestWrapToolErrorsAsResults_PropagatesContextCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	tool := &errorTool{name: "ctx_tool", err: context.Canceled}
	wrapped := wrapToolErrorsAsResults([]einotool.BaseTool{tool})
	_, err := wrapped[0].(einotool.InvokableTool).InvokableRun(ctx, "{}")
	if !errors.Is(err, context.Canceled) {
		t.Errorf("expected context.Canceled, got %v", err)
	}
}

func TestWrapToolErrorsAsResults_PropagatesDeadlineExceeded(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 0)
	defer cancel()
	<-ctx.Done()
	tool := &errorTool{name: "dl_tool", err: context.DeadlineExceeded}
	wrapped := wrapToolErrorsAsResults([]einotool.BaseTool{tool})
	_, err := wrapped[0].(einotool.InvokableTool).InvokableRun(ctx, "{}")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("expected context.DeadlineExceeded, got %v", err)
	}
}

func TestWrapToolErrorsAsResults_PreservesToolInfo(t *testing.T) {
	tool := &successTool{name: "info_tool", result: "ok"}
	wrapped := wrapToolErrorsAsResults([]einotool.BaseTool{tool})
	info, err := wrapped[0].Info(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if info.Name != "info_tool" {
		t.Errorf("tool name = %q, want %q", info.Name, "info_tool")
	}
}

func TestWrapToolErrorsAsResults_SkipsNonInvokableTools(t *testing.T) {
	// A BaseTool that does not implement InvokableTool should be left as-is.
	nonInvokable := &nonInvokableBaseTool{name: "stream_only"}
	wrapped := wrapToolErrorsAsResults([]einotool.BaseTool{nonInvokable})
	if wrapped[0] != nonInvokable {
		t.Error("non-invokable tool was replaced")
	}
}

// nonInvokableBaseTool implements only BaseTool (Info), not InvokableTool.
type nonInvokableBaseTool struct {
	name string
}

func (t *nonInvokableBaseTool) Info(_ context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{Name: t.name}, nil
}

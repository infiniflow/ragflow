//go:build !desktop

// Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package handler

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"ragflow/internal/agent/canvas"
)

// webhookWorkflowLoader runs real canvas nodes while replacing database-backed canvas loading.
type webhookWorkflowLoader struct{ *fakeCanvasLoader }

// RunAgentWithWebhook forwards the cleaned HTTP payload into a compiled Begin-to-Message workflow.
func (f *webhookWorkflowLoader) RunAgentWithWebhook(ctx context.Context, _ string, payload map[string]any) (<-chan canvas.RunEvent, error) {
	raw, err := json.Marshal(f.canvas.DSL)
	if err != nil {
		return nil, err
	}
	var workflow canvas.Canvas
	if err := json.Unmarshal(raw, &workflow); err != nil {
		return nil, err
	}
	compiled, err := canvas.Compile(ctx, &workflow)
	if err != nil {
		return nil, err
	}
	state := canvas.NewCanvasState("header-run", "header-session")
	ctx = canvas.WithState(ctx, state)
	if _, err := compiled.Workflow.Invoke(ctx, map[string]any{"query": "", "webhook_payload": payload}); err != nil {
		return nil, err
	}
	content, err := state.GetVar("message@content")
	if err != nil {
		return nil, err
	}
	data, err := json.Marshal(map[string]any{"content": content})
	if err != nil {
		return nil, err
	}
	events := make(chan canvas.RunEvent, 1)
	events <- canvas.RunEvent{Type: "message", Data: string(data)}
	close(events)
	return events, nil
}

// TestWebhookHeaderReachesDownstreamMessage covers HTTP parsing, schema extraction, Begin outputs and Message resolution.
func TestWebhookHeaderReachesDownstreamMessage(t *testing.T) {
	for _, field := range []string{"x-request-id", "X-Request-ID", "request_id"} {
		t.Run(field, func(t *testing.T) {
			cv := makeWebhookCanvas("c1", "u-1", "Webhook", map[string]any{
				"execution_mode": "Streaming",
				"schema": map[string]any{"headers": map[string]any{
					"properties": map[string]any{field: map[string]any{"type": "string"}},
					"required":   []any{field},
				}},
			})
			components := cv.DSL["components"].(map[string]any)
			components["begin"].(map[string]any)["downstream"] = []string{"message"}
			components["message"] = map[string]any{
				"obj":      map[string]any{"component_name": "Message", "params": map[string]any{"content": "{{begin@headers." + field + "}}"}},
				"upstream": []string{"begin"},
			}
			h := newWebhookTestAgentHandler(&webhookWorkflowLoader{&fakeCanvasLoader{canvas: cv}})
			h.webhookTraceAppender = func(context.Context, string, time.Time, canvas.RunEvent) {}
			c, w := webhookCtx("POST", "/api/v1/agents/c1/webhook/test", `{}`, "application/json")
			c.Request.Header.Set(field, "request-123")
			h.Webhook(c)
			var result struct {
				Message string `json:"message"`
				Success bool   `json:"success"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
			if !result.Success || result.Message != "request-123" {
				t.Fatalf("downstream response = %s, want original header value", w.Body.String())
			}
		})
	}
}

// TestWebhookOutOfRangeExponentSurvivesIteration pins the 6ba3i review
// finding (2026-12-16): a payload carrying `1e400` passes schema
// validation, and the Iteration must not abort because of it — even
// though Iteration (the Go runtime's Parallel) clones the ENTIRE parent
// state per item, and that clone round-trips CanvasState through
// JSON. The clone used to die restoring the oversized literal
// ("checkpoint: decode number ... value out of range"), failing every
// item for a field none of them reads.
//
// The canvas is Begin(Webhook) → Parallel → Message. The body member
// formats each item with the iteration alias, and the Parallel's
// output feeds the closing Message. With the fix, the clone keeps the
// untouched literal as a json.Number and both items render.
func TestWebhookOutOfRangeExponentSurvivesIteration(t *testing.T) {
	cv := makeWebhookCanvas("c1", "u-1", "Webhook", map[string]any{
		"execution_mode": "Streaming",
		"schema": map[string]any{"body": map[string]any{
			"properties": map[string]any{
				"amount": map[string]any{"type": "number"},
				"items":  map[string]any{"type": "array<string>"},
			},
			"required": []any{"amount", "items"},
		}},
	})
	components := cv.DSL["components"].(map[string]any)
	components["begin"].(map[string]any)["downstream"] = []string{"iterate"}
	components["iterate"] = map[string]any{
		// The runtime name is "Parallel": the service layer folds the front-end's
		// "Iteration" via dslpkg.NormalizeForRun before compiling, and this loader
		// compiles the DSL as the folded form does.
		"obj": map[string]any{"component_name": "Parallel", "params": map[string]any{
			"items_ref": "begin@body.items",
			"outputs": map[string]any{
				"lines": map[string]any{"ref": "fmt@result"},
			},
		}},
		"upstream":   []string{"begin"},
		"downstream": []string{"fmt"},
	}
	components["fmt"] = map[string]any{
		"obj": map[string]any{"component_name": "StringTransform", "params": map[string]any{
			"method": "merge", "script": "{item}:{index}", "delimiters": []any{"|"},
		}},
		"upstream": []string{"iterate"},
	}
	components["message"] = map[string]any{
		"obj": map[string]any{"component_name": "Message", "params": map[string]any{
			"content": "{{iterate@lines}}",
		}},
		"upstream": []string{"iterate"},
	}
	cv.DSL["graph"].(map[string]any)["nodes"] = []any{
		map[string]any{"id": "begin", "type": "beginNode", "position": map[string]any{"x": 0, "y": 0}, "data": map[string]any{"label": "Begin", "name": "Begin"}},
		map[string]any{"id": "fmt", "type": "stringTransformNode", "parentId": "iterate", "position": map[string]any{"x": 0, "y": 0}, "data": map[string]any{"label": "Fmt", "name": "Fmt"}},
	}
	h := newWebhookTestAgentHandler(&webhookWorkflowLoader{&fakeCanvasLoader{canvas: cv}})
	h.webhookTraceAppender = func(context.Context, string, time.Time, canvas.RunEvent) {}
	c, w := webhookCtx("POST", "/api/v1/agents/c1/webhook/test",
		`{"amount":1e400,"items":["a","b"]}`, "application/json")

	h.Webhook(c)

	var result struct {
		Message string `json:"message"`
		Success bool   `json:"success"`
		Code    int    `json:"code"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatalf("decode response: %v; body=%s", err, w.Body.String())
	}
	if !result.Success {
		t.Fatalf("webhook failed (%d): %s — the 1e400 field aborted the Iteration clone", result.Code, w.Body.String())
	}
	if result.Message != `["a:0","b:1"]` {
		t.Fatalf("message = %q, want the items formatted per iteration", result.Message)
	}
}

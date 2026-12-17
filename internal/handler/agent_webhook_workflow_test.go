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

//go:build !desktop

package handler

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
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

// TestWebhookHeaderReachesInvokeVariable pins the configured-header path:
// the node configuration references a per-run webhook header, Invoke resolves
// it against the canvas state, and the outbound request carries the value.
func TestWebhookHeaderReachesInvokeVariable(t *testing.T) {
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		_, _ = w.Write([]byte("authorized"))
	}))
	defer srv.Close()
	t.Setenv("ALLOW_ANY_HOST", "true")

	cv := makeWebhookCanvas("c1", "u-1", "Webhook", map[string]any{
		"execution_mode": "Streaming",
		"schema": map[string]any{"headers": map[string]any{
			"properties": map[string]any{"x-api-token": map[string]any{"type": "string"}},
			"required":   []any{"x-api-token"},
		}},
	})
	components := cv.DSL["components"].(map[string]any)
	components["begin"].(map[string]any)["downstream"] = []string{"workorder"}
	components["workorder"] = map[string]any{
		"obj": map[string]any{"component_name": "Invoke", "params": map[string]any{
			"url":     srv.URL,
			"method":  "GET",
			"timeout": 10,
			"headers": map[string]any{
				"Authorization": "Bearer {{begin@headers.x-api-token}}",
			},
		}},
		"upstream":   []string{"begin"},
		"downstream": []string{"message"},
	}
	components["message"] = map[string]any{
		"obj": map[string]any{"component_name": "Message", "params": map[string]any{
			"content": "{{workorder@result}}",
		}},
		"upstream": []string{"workorder"},
	}
	h := newWebhookTestAgentHandler(&webhookWorkflowLoader{&fakeCanvasLoader{canvas: cv}})
	h.webhookTraceAppender = func(context.Context, string, time.Time, canvas.RunEvent) {}
	c, w := webhookCtx("POST", "/api/v1/agents/c1/webhook/test", `{}`, "application/json")
	c.Request.Header.Set("x-api-token", "webhook-token")

	h.Webhook(c)

	if w.Code != http.StatusOK {
		t.Fatalf("webhook status = %d; body=%s", w.Code, w.Body.String())
	}
	var result struct {
		Message string `json:"message"`
		Success bool   `json:"success"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatalf("decode response: %v; body=%s", err, w.Body.String())
	}
	if !result.Success || result.Message != "authorized" {
		t.Fatalf("downstream response = %s, want authorized", w.Body.String())
	}
	if gotAuth != "Bearer webhook-token" {
		t.Fatalf("Invoke sent Authorization = %q, want the resolved webhook header", gotAuth)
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

// TestWebhookRequestSectionReachesDownstreamMessage covers Begin's `request`
// output. `begin@request.*` is the whole parsed request — including fields the
// operator did not declare in the schema, which is the reason it exists at all.
// Without it, imported canvases that reference
// `begin@request.body.<field>` fail with "Can't find variable" even though
// `begin@body.<field>` works.
func TestWebhookRequestSectionReachesDownstreamMessage(t *testing.T) {
	cv := makeWebhookCanvas("c1", "u-1", "Webhook", map[string]any{
		"execution_mode": "Streaming",
		// schema declares only order_id, so `amount` and `content_type` are
		// reachable *only* through the raw request section.
		"schema": map[string]any{"body": map[string]any{
			"properties": map[string]any{"order_id": map[string]any{"type": "string"}},
			"required":   []any{"order_id"},
		}},
	})
	components := cv.DSL["components"].(map[string]any)
	components["begin"].(map[string]any)["downstream"] = []string{"message"}
	components["message"] = map[string]any{
		"obj": map[string]any{"component_name": "Message", "params": map[string]any{
			"content": "{{begin@request.body.order_id}}/{{begin@request.body.amount}}/{{begin@request.content_type}}",
		}},
		"upstream": []string{"begin"},
	}
	h := newWebhookTestAgentHandler(&webhookWorkflowLoader{&fakeCanvasLoader{canvas: cv}})
	h.webhookTraceAppender = func(context.Context, string, time.Time, canvas.RunEvent) {}
	c, w := webhookCtx("POST", "/api/v1/agents/c1/webhook/test", `{"order_id":"A-1001","amount":12.5}`, "application/json")

	h.Webhook(c)

	var result struct {
		Message string `json:"message"`
		Success bool   `json:"success"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatalf("decode response: %v; body=%s", err, w.Body.String())
	}
	// 12.5 arrives as a float from JSON; the template prints it as %v.
	if !result.Success || result.Message != "A-1001/12.5/application/json" {
		t.Fatalf("downstream response = %s, want the raw request fields", w.Body.String())
	}
}

// TestWebhookRepeatedFormFieldIsIndexableDownstream covers the second half of
// `tag=urgent&tag=erp`: it is not enough for the schema to accept the repeated
// field, the value Begin hands on has to be the shape the next node can index.
//
// Variable traversal walks []any, so an extracted []string validated fine and
// then resolved to nothing: the Message node failed with "Can't find variable"
// for a field the schema had just accepted. The extraction normalises repeated
// form fields to a JSON array, which is what the caller sent.
func TestWebhookRepeatedFormFieldIsIndexableDownstream(t *testing.T) {
	cv := makeWebhookCanvas("c1", "u-1", "Webhook", map[string]any{
		"execution_mode": "Streaming",
		"schema": map[string]any{"body": map[string]any{
			"properties": map[string]any{
				"tag":      map[string]any{"type": "array<string>"},
				"order_id": map[string]any{"type": "string"},
			},
			"required": []any{"tag", "order_id"},
		}},
	})
	components := cv.DSL["components"].(map[string]any)
	components["begin"].(map[string]any)["downstream"] = []string{"message"}
	components["message"] = map[string]any{
		"obj": map[string]any{"component_name": "Message", "params": map[string]any{
			"content": "{{begin@body.order_id}}:{{begin@body.tag.0}}/{{begin@body.tag.1}}",
		}},
		"upstream": []string{"begin"},
	}
	h := newWebhookTestAgentHandler(&webhookWorkflowLoader{&fakeCanvasLoader{canvas: cv}})
	h.webhookTraceAppender = func(context.Context, string, time.Time, canvas.RunEvent) {}
	c, w := webhookCtx("POST", "/api/v1/agents/c1/webhook/test",
		"order_id=A-1001&tag=urgent&tag=erp", "application/x-www-form-urlencoded")

	h.Webhook(c)

	var result struct {
		Message string `json:"message"`
		Success bool   `json:"success"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatalf("decode response: %v; body=%s", err, w.Body.String())
	}
	if !result.Success || result.Message != "A-1001:urgent/erp" {
		t.Fatalf("downstream response = %s, want the repeated field indexed in order", w.Body.String())
	}
}

// TestWebhookRepeatedFormFieldIsIndexableInRawRequest covers the *raw* copy of
// the request, not the schema-cleaned one.
//
// The cleaned body was normalised, but `begin@request.body` is the parsed request
// before extraction and it still carried the []string a repeated form field
// produces. `{{begin@request.body.tag.0}}` walked []any only and resolved to
// nothing. Both copies describe the same JSON document, so both are normalised.
func TestWebhookRepeatedFormFieldIsIndexableInRawRequest(t *testing.T) {
	cv := makeWebhookCanvas("c1", "u-1", "Webhook", map[string]any{
		"execution_mode": "Streaming",
		"schema": map[string]any{"body": map[string]any{
			"properties": map[string]any{
				"tag":      map[string]any{"type": "array<string>"},
				"order_id": map[string]any{"type": "string"},
			},
			"required": []any{"tag", "order_id"},
		}},
	})
	components := cv.DSL["components"].(map[string]any)
	components["begin"].(map[string]any)["downstream"] = []string{"message"}
	components["message"] = map[string]any{
		"obj": map[string]any{"component_name": "Message", "params": map[string]any{
			"content": "{{begin@request.body.order_id}}:{{begin@request.body.tag.0}}/{{begin@request.body.tag.1}}",
		}},
		"upstream": []string{"begin"},
	}
	h := newWebhookTestAgentHandler(&webhookWorkflowLoader{&fakeCanvasLoader{canvas: cv}})
	h.webhookTraceAppender = func(context.Context, string, time.Time, canvas.RunEvent) {}
	c, w := webhookCtx("POST", "/api/v1/agents/c1/webhook/test",
		"order_id=A-1001&tag=urgent&tag=erp", "application/x-www-form-urlencoded")

	h.Webhook(c)

	var result struct {
		Message string `json:"message"`
		Success bool   `json:"success"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatalf("decode response: %v; body=%s", err, w.Body.String())
	}
	if !result.Success || result.Message != "A-1001:urgent/erp" {
		t.Fatalf("raw request response = %s, want the repeated field indexed in order", w.Body.String())
	}
}

// TestWebhookNumericFormFieldKeepsItsDigits covers the coercion of a form-encoded
// number: `order_id=1234567890123456789` arrives as text and is converted by the
// schema. Converting it through float64 rounds anything above 2^53, so an ID the
// caller sent exactly reached the canvas wrong.
func TestWebhookNumericFormFieldKeepsItsDigits(t *testing.T) {
	cv := makeWebhookCanvas("c1", "u-1", "Webhook", map[string]any{
		"execution_mode": "Streaming",
		"schema": map[string]any{"body": map[string]any{
			"properties": map[string]any{
				"order_id": map[string]any{"type": "number"},
			},
			"required": []any{"order_id"},
		}},
	})
	components := cv.DSL["components"].(map[string]any)
	components["begin"].(map[string]any)["downstream"] = []string{"message"}
	components["message"] = map[string]any{
		"obj": map[string]any{"component_name": "Message", "params": map[string]any{
			"content": "{{begin@body.order_id}}",
		}},
		"upstream": []string{"begin"},
	}
	h := newWebhookTestAgentHandler(&webhookWorkflowLoader{&fakeCanvasLoader{canvas: cv}})
	h.webhookTraceAppender = func(context.Context, string, time.Time, canvas.RunEvent) {}
	c, w := webhookCtx("POST", "/api/v1/agents/c1/webhook/test",
		"order_id=1234567890123456789", "application/x-www-form-urlencoded")

	h.Webhook(c)

	var result struct {
		Message string `json:"message"`
		Success bool   `json:"success"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatalf("decode response: %v; body=%s", err, w.Body.String())
	}
	if !result.Success || result.Message != "1234567890123456789" {
		t.Fatalf("numeric form field = %s, want the exact digits", w.Body.String())
	}
}

// TestWebhookBodyReachesDownstreamMessage covers the `begin@body.*` path the
// 151 lab canvas renders ({begin@body.device_id} in the Invoke). request.* and
// headers.* have their own tests; body is the one the workorder scenario
// actually types into the template, so it gets pinned at the same layer too.
func TestWebhookBodyReachesDownstreamMessage(t *testing.T) {
	cv := makeWebhookCanvas("c1", "u-1", "Webhook", map[string]any{
		"execution_mode": "Streaming",
		"schema": map[string]any{"body": map[string]any{
			"properties": map[string]any{
				"device_id":  map[string]any{"type": "string"},
				"alert_code": map[string]any{"type": "string"},
			},
			"required": []any{"device_id"},
		}},
	})
	components := cv.DSL["components"].(map[string]any)
	components["begin"].(map[string]any)["downstream"] = []string{"message"}
	components["message"] = map[string]any{
		"obj": map[string]any{"component_name": "Message", "params": map[string]any{
			"content": "{{begin@body.device_id}}/{{begin@body.alert_code}}",
		}},
		"upstream": []string{"begin"},
	}
	h := newWebhookTestAgentHandler(&webhookWorkflowLoader{&fakeCanvasLoader{canvas: cv}})
	h.webhookTraceAppender = func(context.Context, string, time.Time, canvas.RunEvent) {}
	c, w := webhookCtx("POST", "/api/v1/agents/c1/webhook/test", `{"device_id":"CNC-07","alert_code":"E-1042"}`, "application/json")

	h.Webhook(c)

	var result struct {
		Message string `json:"message"`
		Success bool   `json:"success"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatalf("decode response: %v; body=%s", err, w.Body.String())
	}
	if !result.Success || result.Message != "CNC-07/E-1042" {
		t.Fatalf("downstream response = %s, want the body fields", w.Body.String())
	}
}

// TestWebhookQueryReachesDownstreamMessage covers `begin@query.*`: the third
// sibling section of the same Begin output map. Same code path in Begin, but
// the three sections are what the editor exposes one by one — pinning one and
// calling the others covered is how the 500 above stayed invisible.
func TestWebhookQueryReachesDownstreamMessage(t *testing.T) {
	cv := makeWebhookCanvas("c1", "u-1", "Webhook", map[string]any{
		"execution_mode": "Streaming",
		"schema": map[string]any{"query": map[string]any{
			"properties": map[string]any{"source": map[string]any{"type": "string"}},
			"required":   []any{"source"},
		}},
	})
	components := cv.DSL["components"].(map[string]any)
	components["begin"].(map[string]any)["downstream"] = []string{"message"}
	components["message"] = map[string]any{
		"obj": map[string]any{"component_name": "Message", "params": map[string]any{
			"content": "from {{begin@query.source}}",
		}},
		"upstream": []string{"begin"},
	}
	h := newWebhookTestAgentHandler(&webhookWorkflowLoader{&fakeCanvasLoader{canvas: cv}})
	h.webhookTraceAppender = func(context.Context, string, time.Time, canvas.RunEvent) {}
	c, w := webhookCtx("POST", "/api/v1/agents/c1/webhook/test", `{}`, "application/json")
	c.Request.URL.RawQuery = "source=erp"

	h.Webhook(c)

	var result struct {
		Message string `json:"message"`
		Success bool   `json:"success"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatalf("decode response: %v; body=%s", err, w.Body.String())
	}
	if !result.Success || result.Message != "from erp" {
		t.Fatalf("downstream response = %s, want the query field", w.Body.String())
	}
}

// TestWebhookUnknownTemplateFieldIsAnErrorNotSilence pins the failure shape the
// negative direction needs: a template referencing a field the payload does not
// carry must fail the call with a named variable, not render as empty string.
// "Rendered successfully but nothing is there" is the disguise the 500 above
// wore for weeks — a canvas that only asserts 200 would call that pass.
func TestWebhookUnknownTemplateFieldIsAnErrorNotSilence(t *testing.T) {
	cv := makeWebhookCanvas("c1", "u-1", "Webhook", map[string]any{
		"execution_mode": "Streaming",
		"schema": map[string]any{"body": map[string]any{
			"properties": map[string]any{"device_id": map[string]any{"type": "string"}},
			"required":   []any{"device_id"},
		}},
	})
	components := cv.DSL["components"].(map[string]any)
	components["begin"].(map[string]any)["downstream"] = []string{"message"}
	components["message"] = map[string]any{
		"obj": map[string]any{"component_name": "Message", "params": map[string]any{
			// alert_code is not in the schema, so no output carries it.
			"content": "code={{begin@body.alert_code}}",
		}},
		"upstream": []string{"begin"},
	}
	h := newWebhookTestAgentHandler(&webhookWorkflowLoader{&fakeCanvasLoader{canvas: cv}})
	h.webhookTraceAppender = func(context.Context, string, time.Time, canvas.RunEvent) {}
	c, w := webhookCtx("POST", "/api/v1/agents/c1/webhook/test", `{"device_id":"CNC-07"}`, "application/json")

	h.Webhook(c)

	var result struct {
		Message string `json:"message"`
		Success bool   `json:"success"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatalf("decode response: %v; body=%s", err, w.Body.String())
	}
	if result.Success {
		t.Fatalf("missing field must fail the call, got message=%q", result.Message)
	}
	if strings.Contains(result.Message, "code=") {
		t.Fatalf("the template must not render: message=%q", result.Message)
	}
}

// TestWebhookBodyReachesInvokeVariables is a Begin(Webhook) → Invoke canvas
// whose Invoke fills its request from `variables` rows bound by
// `ref: begin@body.*` rather than a literal. The webhook body reaches Begin
// fine; what this pins is that it survives the next hop, where the payload
// used to be mistaken for a configured request body.
func TestWebhookBodyReachesInvokeVariables(t *testing.T) {
	var gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		gotBody = string(raw)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"accepted":true,"workorder_id":"WO-0001"}`))
	}))
	defer srv.Close()
	// Invoke's SSRF guard refuses loopback unless ALLOW_ANY_HOST is on; the
	// existing component tests use the same switch.
	t.Setenv("ALLOW_ANY_HOST", "true")

	cv := makeWebhookCanvas("c1", "u-1", "Webhook", map[string]any{
		"execution_mode": "Streaming",
		"schema": map[string]any{"body": map[string]any{
			"properties": map[string]any{
				"device_id":  map[string]any{"type": "string"},
				"alert_code": map[string]any{"type": "string"},
			},
		}},
	})
	components := cv.DSL["components"].(map[string]any)
	components["begin"].(map[string]any)["downstream"] = []string{"workorder"}
	components["workorder"] = map[string]any{
		"obj": map[string]any{"component_name": "Invoke", "params": map[string]any{
			"url":     srv.URL,
			"method":  "POST",
			"timeout": 10,
			"variables": []any{
				map[string]any{"key": "device_id", "type": "string", "value": "",
					"ref": "begin@body.device_id"},
				map[string]any{"key": "alert_code", "type": "string", "value": "",
					"ref": "begin@body.alert_code"},
			},
		}},
		"upstream":   []string{"begin"},
		"downstream": []string{"message"},
	}
	components["message"] = map[string]any{
		"obj": map[string]any{"component_name": "Message", "params": map[string]any{
			"content": "{{workorder@result}}",
		}},
		"upstream": []string{"workorder"},
	}
	h := newWebhookTestAgentHandler(&webhookWorkflowLoader{&fakeCanvasLoader{canvas: cv}})
	h.webhookTraceAppender = func(context.Context, string, time.Time, canvas.RunEvent) {}
	c, w := webhookCtx("POST", "/api/v1/agents/c1/webhook/test",
		`{"device_id":"CNC-07","alert_code":"E-1042"}`, "application/json")

	h.Webhook(c)

	if w.Code != http.StatusOK {
		t.Fatalf("webhook status = %d; body=%s", w.Code, w.Body.String())
	}
	var sent map[string]any
	if err := json.Unmarshal([]byte(gotBody), &sent); err != nil {
		t.Fatalf("Invoke sent %q, want JSON: %v", gotBody, err)
	}
	if sent["device_id"] != "CNC-07" || sent["alert_code"] != "E-1042" {
		t.Fatalf("Invoke sent %q, want the request body fields", gotBody)
	}
}

// TestWebhookZeroPaddedIntegerReachesInvoke pins the end of the padded-number
// path: `order_id=00018446744073709551615` overflows int64 with a range error,
// and keeping the padded text as a json.Number made the value un-serializable,
// so the downstream Invoke died at json.Marshal before any outbound request
// left. The coercion normalises the digits, as the reference does, so the
// Invoke POSTs the canonical value.
func TestWebhookZeroPaddedIntegerReachesInvoke(t *testing.T) {
	var gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		gotBody = string(raw)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"accepted":true}`))
	}))
	defer srv.Close()
	t.Setenv("ALLOW_ANY_HOST", "true")

	cv := makeWebhookCanvas("c1", "u-1", "Webhook", map[string]any{
		"execution_mode": "Streaming",
		"schema": map[string]any{"body": map[string]any{
			"properties": map[string]any{
				"order_id": map[string]any{"type": "number"},
			},
			"required": []any{"order_id"},
		}},
	})
	components := cv.DSL["components"].(map[string]any)
	components["begin"].(map[string]any)["downstream"] = []string{"workorder"}
	components["workorder"] = map[string]any{
		"obj": map[string]any{"component_name": "Invoke", "params": map[string]any{
			"url":    srv.URL,
			"method": "POST",
			"variables": []any{
				map[string]any{"key": "order_id", "type": "number", "value": "",
					"ref": "begin@body.order_id"},
			},
		}},
		"upstream": []string{"begin"},
	}
	h := newWebhookTestAgentHandler(&webhookWorkflowLoader{&fakeCanvasLoader{canvas: cv}})
	h.webhookTraceAppender = func(context.Context, string, time.Time, canvas.RunEvent) {}
	c, w := webhookCtx("POST", "/api/v1/agents/c1/webhook/test",
		"order_id=00018446744073709551615", "application/x-www-form-urlencoded")

	h.Webhook(c)

	var result struct {
		Message string `json:"message"`
		Success bool   `json:"success"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatalf("decode response: %v; body=%s", err, w.Body.String())
	}
	if !result.Success {
		t.Fatalf("webhook failed: %s — the padded integer broke the Invoke encode", w.Body.String())
	}
	// UseNumber keeps the server-side assertion exact: a float64 decode would
	// round 18446744073709551615 and mask a fidelity regression.
	var sent map[string]any
	decoder := json.NewDecoder(strings.NewReader(gotBody))
	decoder.UseNumber()
	if err := decoder.Decode(&sent); err != nil {
		t.Fatalf("Invoke sent %q, want JSON: %v", gotBody, err)
	}
	// The number must arrive as the exact canonical integer, not the padded
	// text and not a rounded float.
	number, ok := sent["order_id"].(json.Number)
	if !ok {
		t.Fatalf("Invoke sent order_id = %#v (%T), want the exact integer", sent["order_id"], sent["order_id"])
	}
	if number.String() != "18446744073709551615" {
		t.Fatalf("Invoke sent order_id = %s, want the canonical digits", number)
	}
}

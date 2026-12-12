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

// Package component — Begin component (T3).
//
// Begin is the DSL entry node. It injects the request's query into
// the shared *CanvasState.Sys namespace and passes the input map
// through to its downstream unchanged. File-input handling
// (FileService.get_files) handles `query`, `user_id`, and file
// inputs alike.
package component

import (
	"context"
	"fmt"
	"maps"
	"sort"

	"ragflow/internal/agent/runtime"

	"gorm.io/gorm"
)

// mapsCopy is a thin alias for the stdlib maps.Copy to keep the call
// sites uniform with the rest of the package (which uses the same name
// in switch.go and message.go).
func mapsCopy(dst, src map[string]any) {
	maps.Copy(dst, src)
}

const componentNameBegin = "Begin"

// BeginComponent is the canvas entry node with its declared input metadata.
type BeginComponent struct {
	name             string
	inputFields      []string
	inputDefinitions map[string]any
}

// NewBeginComponent constructs a Begin component from its declared inputs.
func NewBeginComponent(params map[string]any) (Component, error) {
	definitions, _ := params["inputs"].(map[string]any)
	return &BeginComponent{
		name:             componentNameBegin,
		inputFields:      beginInputFields(params),
		inputDefinitions: definitions,
	}, nil
}

// Name returns the registered component name. Used by the registry and
// the eino node-name injection in BuildWorkflow.
func (b *BeginComponent) Name() string { return b.name }

// Invoke writes inputs["query"] into the shared *CanvasState.Sys namespace,
// then returns the input map as outputs, exposing structured webhook
// sections at top level. Other inputs, including user_id, remain ordinary
// Begin outputs and cannot override the authenticated runtime identity.
// The input map is shallow-copied to avoid aliasing
// surprises across concurrent goroutines that share an inputs map.
func (b *BeginComponent) Invoke(ctx context.Context, db *gorm.DB, inputs map[string]any) (map[string]any, error) {
	state, err := runtime.GetStateFromContext(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin: %w", err)
	}
	if state == nil {
		return nil, fmt.Errorf("begin: nil canvas state")
	}

	// Query: required to drive downstream components.
	query, _ := inputs["query"].(string)
	state.SetSys("query", query)

	// Webhook payload injection. The webhook HTTP handler puts the request in
	// root["webhook_payload"] (service/agent.go RunAgentWithWebhook) and
	// workflowInputFromRoot joins it into the workflow input, which is what
	// arrives here as inputs["webhook_payload"]. Do not look for it in the
	// runner root: root is the runner's state, inputs are this component's view
	// (doc/370 root cause A was exactly that confusion). Surfacing it on
	// state.Sys lets downstream components read sys.webhook_payload the same way
	// they read sys.query / sys.user_id. The chat path never sets this key, so
	// existing tests stay green.
	if payload, ok := inputs["webhook_payload"].(map[string]any); ok && len(payload) > 0 {
		state.SetSys("webhook_payload", payload)
	}

	// Passthrough: a shallow copy keeps the caller's map un-aliased.
	out := make(map[string]any, len(inputs))
	mapsCopy(out, inputs)
	singleField := len(b.inputFields) == 1
	for _, field := range b.inputFields {
		definition, _ := b.inputDefinitions[field].(map[string]any)
		optional, _ := definition["optional"].(bool)
		value, supplied := beginInputValue(inputs, field, singleField)
		if _, direct := inputs[field]; !direct {
			if _, scalar := inputs["query"].(string); scalar {
				if optional && len(b.inputFields) > 1 {
					// A conversational query must not fill omitted optional fields.
					value, supplied = nil, false
				} else if previous, initialized := state.GetGlobal("begin@" + field); initialized {
					value, supplied = previous, true
				}
			}
		}
		if !supplied {
			value, supplied = state.GetGlobal("begin@" + field)
		}
		if optional && value == nil {
			value, supplied = "", true
		}
		if supplied {
			out[field] = value
			state.SetGlobal("begin@"+field, value)
		}
	}
	// Webhook fields are public Begin outputs referenced as Begin@headers.key,
	// Begin@query.key and Begin@body.key by the workflow editor.
	if payload, ok := inputs["webhook_payload"].(map[string]any); ok {
		for _, section := range []string{"query", "headers", "body"} {
			if fields, ok := payload[section].(map[string]any); ok {
				out[section] = maps.Clone(fields)
			}
		}
		// `request` is the whole parsed request — query, headers, body and the
		// media type — not the schema-filtered view above. Python exposes it for
		// workflows that need a field the schema does not declare
		// (api/apps/canvas.py:509-510), and webhook canvases imported from
		// RAGFlow reference `begin@request.*`, so without it those references
		// resolve to nothing.
		if request, ok := payload["input"].(map[string]any); ok {
			out["request"] = maps.Clone(request)
		}
	}
	return out, nil
}

// beginInputFields returns the custom input names declared by the Begin DSL
// node. The frontend stores one entry per user-facing input under
// params.inputs. Sorting keeps the single-field fallback deterministic.
func beginInputFields(params map[string]any) []string {
	if params == nil {
		return nil
	}
	declared, ok := params["inputs"].(map[string]any)
	if !ok || len(declared) == 0 {
		return nil
	}
	fields := make([]string, 0, len(declared))
	for field := range declared {
		if field != "" {
			fields = append(fields, field)
		}
	}
	sort.Strings(fields)
	return fields
}

// beginInputValue maps the workflow's canonical query input to a Begin DSL
// field. A scalar query is valid when the Begin node has one declared field;
// a map query can populate several named fields. Directly supplied named
// inputs are also accepted for webhook and programmatic callers.
func beginInputValue(inputs map[string]any, field string, singleField bool) (any, bool) {
	if value, ok := inputs[field]; ok {
		return unwrapBeginInputValue(value), true
	}
	query, ok := inputs["query"]
	if !ok {
		return nil, false
	}
	if values, ok := query.(map[string]any); ok {
		value, exists := values[field]
		if !exists {
			return nil, false
		}
		return unwrapBeginInputValue(value), true
	}
	// A scalar query is ambiguous when the Begin node declares several
	// inputs: the Python component maps it only to a single-field node and
	// leaves every field unset otherwise. Mirror that instead of copying
	// the whole query into every declared field.
	if !singleField {
		return nil, false
	}
	return query, true
}

func unwrapBeginInputValue(value any) any {
	if wrapper, ok := value.(map[string]any); ok {
		if unwrapped, exists := wrapper["value"]; exists {
			return unwrapped
		}
	}
	return value
}

// Stream is a synchronous facade over Invoke for P0. SSE streaming of
// Begin output is not meaningful (Begin has no I/O), so the channel
// receives a single payload and closes — same shape as Invoke's return.
func (b *BeginComponent) Stream(ctx context.Context, db *gorm.DB, inputs map[string]any) (<-chan map[string]any, error) {
	out, err := b.Invoke(ctx, db, inputs)
	if err != nil {
		return nil, err
	}
	ch := make(chan map[string]any, 1)
	ch <- out
	close(ch)
	return ch, nil
}

// Inputs returns parameter metadata. Descriptions are short; the doc
// strings live on the struct / method above.
func (b *BeginComponent) Inputs() map[string]string {
	return map[string]string{
		"query":           "User query string (the chat input).",
		"user_id":         "Optional user identifier passed through as a Begin input.",
		"webhook_payload": "Optional structured webhook request (set by the webhook HTTP handler; absent on chat flows).",
		"inputs":          "Optional free-form inputs map; passthrough only.",
	}
}

// Outputs describes the entry inputs and structured webhook request sections.
func (b *BeginComponent) Outputs() map[string]string {
	return map[string]string{
		"query":           "Query string, or structured query fields for webhook runs.",
		"headers":         "Schema-extracted webhook headers.",
		"body":            "Schema-extracted webhook body fields.",
		"user_id":         "User id, if provided (passthrough).",
		"webhook_payload": "Webhook request payload, if provided (passthrough; also written to state.Sys[webhook_payload]).",
		"inputs":          "Raw inputs map (passthrough).",
	}
}

func init() {
	Register(componentNameBegin, NewBeginComponent)
}

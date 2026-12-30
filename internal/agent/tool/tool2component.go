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

package tool

import (
	"context"
	"encoding/json"

	einotool "github.com/cloudwego/eino/components/tool"
)

// ToolInvoker is the invocation seam shared by Eino tools and Canvas
// components backed by those tools.
type ToolInvoker interface {
	InvokableRun(ctx context.Context, argsJSON string, opts ...einotool.Option) (string, error)
}

// ComponentSpec describes the Canvas-facing surface of a tool. It is kept
// separate from Info(), whose schema contains only model-emitted arguments.
type ComponentSpec struct {
	Inputs    map[string]string
	Outputs   map[string]string
	InputForm map[string]any
	// PreserveJSONNumbers keeps numeric response tokens as json.Number when
	// Canvas must expose the upstream JSON without float64 precision loss.
	PreserveJSONNumbers bool
}

// ToolComponent is the required Canvas adaptation contract implemented by a
// tool that can back a Canvas component.
type ToolComponent interface {
	ToolInvoker
	ComponentSpec() ComponentSpec
	// BuildComponentOutputs converts the complete decoded tool envelope into
	// the component's public Canvas outputs.
	BuildComponentOutputs(envelope map[string]any) map[string]any
}

// ComponentInputResolver is an optional capability for tools whose Canvas node
// settings choose their own inputs. It runs only for standalone Canvas nodes;
// Agent tool calls keep the model-supplied arguments.
type ComponentInputResolver interface {
	ResolveComponentInputs(ctx context.Context, inputs map[string]any) (map[string]any, error)
}

// ReferenceBuilder is an optional capability for tools that add retrieval
// references to Canvas state.
type ReferenceBuilder interface {
	BuildReferences(ctx context.Context, envelope map[string]any) (chunks []map[string]any, docAggs []map[string]any)
}

func envelopeSlice(envelope map[string]any, key string) []any {
	switch values := envelope[key].(type) {
	case []any:
		return values
	case []map[string]any:
		result := make([]any, 0, len(values))
		for _, value := range values {
			result = append(result, value)
		}
		return result
	default:
		return []any{}
	}
}

// componentErrorOutputs maps a tool envelope's _ERROR field to Canvas outputs,
// so API failures stay visible as formalized_content instead of failing the
// node. ok is false when the envelope carries no error.
func componentErrorOutputs(envelope map[string]any) (map[string]any, bool) {
	msg, ok := envelope["_ERROR"].(string)
	if !ok || msg == "" {
		return nil, false
	}
	return map[string]any{"formalized_content": msg, "json": map[string]any{"_ERROR": msg}}, true
}

// componentJSONOutputs maps a tool envelope to Canvas outputs, encoding value
// as formalized content unless the envelope carries an error.
func componentJSONOutputs(envelope map[string]any, value any) map[string]any {
	if outputs, ok := componentErrorOutputs(envelope); ok {
		return outputs
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		encoded = []byte("{}")
	}
	return map[string]any{"formalized_content": string(encoded), "json": value}
}

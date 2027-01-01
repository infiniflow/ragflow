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

//go:build desktop

package component

import (
	"context"
	"fmt"
	"maps"
	"sort"

	"gorm.io/gorm"

	"ragflow/internal/agent/runtime"
)

const componentNameBegin = "Begin"

type beginComponent struct {
	inputFields      []string
	inputDefinitions map[string]any
}

func newBeginComponent(_ string, params map[string]any) (runtime.Component, error) {
	definitions, _ := params["inputs"].(map[string]any)
	return &beginComponent{
		inputFields:      beginInputFields(params),
		inputDefinitions: definitions,
	}, nil
}

func (b *beginComponent) Invoke(ctx context.Context, _ *gorm.DB, inputs map[string]any) (map[string]any, error) {
	state, err := runtime.GetStateFromContext(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin: %w", err)
	}
	if state == nil {
		return nil, fmt.Errorf("begin: nil canvas state")
	}
	query, _ := inputs["query"].(string)
	state.SetSys("query", query)
	if payload, ok := inputs["webhook_payload"].(map[string]any); ok && len(payload) > 0 {
		state.SetSys("webhook_payload", payload)
	}
	out := make(map[string]any, len(inputs))
	maps.Copy(out, inputs)
	singleField := len(b.inputFields) == 1
	for _, field := range b.inputFields {
		definition, _ := b.inputDefinitions[field].(map[string]any)
		optional, _ := definition["optional"].(bool)
		value, supplied := beginInputValue(inputs, field, singleField)
		if _, direct := inputs[field]; !direct {
			if _, scalar := inputs["query"].(string); scalar {
				if optional && len(b.inputFields) > 1 {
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
	if payload, ok := inputs["webhook_payload"].(map[string]any); ok {
		for _, section := range []string{"query", "headers", "body"} {
			if fields, ok := payload[section].(map[string]any); ok {
				out[section] = maps.Clone(fields)
			}
		}
	}
	return out, nil
}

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

func init() {
	runtime.MustRegister(componentNameBegin, runtime.CategoryAgent, newBeginComponent, runtime.Metadata{Version: "desktop"})
}

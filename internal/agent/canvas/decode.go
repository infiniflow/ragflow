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

package canvas

import (
	"fmt"
	"strings"
)

// DecodeFromDSL converts a canonical canvas DSL map into a Canvas.
// It accepts both canonical IMPORT shape (`obj.component_name`) and the
// normalized flat shape (`name`/`params`) that NormalizeForCanvas emits.
func DecodeFromDSL(dsl map[string]any) (*Canvas, error) {
	if len(dsl) == 0 {
		return nil, fmt.Errorf("agent: empty DSL")
	}
	rawComps, ok := dsl["components"].(map[string]any)
	if !ok || len(rawComps) == 0 {
		return nil, fmt.Errorf("agent: no components")
	}
	c := &Canvas{
		Components:  make(map[string]CanvasComponent, len(rawComps)),
		NodeParents: make(map[string]string),
	}
	displayNames := make(map[string]string)
	if p, ok := dsl["path"].([]any); ok {
		c.Path = make([]string, 0, len(p))
		for _, v := range p {
			if s, ok := v.(string); ok {
				c.Path = append(c.Path, s)
			}
		}
	}
	if p, ok := dsl["globals"].(map[string]any); ok {
		c.Globals = p
	}
	c.History = decodeHistory(dsl["history"])
	c.Memory = decodeMemory(dsl["memory"])
	if graph, ok := dsl["graph"].(map[string]any); ok {
		if nodes, ok := graph["nodes"].([]any); ok {
			for _, raw := range nodes {
				node, ok := raw.(map[string]any)
				if !ok || node == nil {
					continue
				}
				id, _ := node["id"].(string)
				parentID, _ := node["parentId"].(string)
				if id != "" && parentID != "" {
					c.NodeParents[id] = parentID
				}
				data, _ := node["data"].(map[string]any)
				displayName, _ := data["name"].(string)
				if id != "" && strings.TrimSpace(displayName) != "" {
					displayNames[id] = displayName
				}
			}
		}
	}
	for cpnID, raw := range rawComps {
		comp, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		node := DecodeComponent(comp)
		if node.Obj.ComponentName == "" {
			return nil, fmt.Errorf("agent: component %q has empty component_name", cpnID)
		}
		node.DisplayName = displayNames[cpnID]
		c.Components[cpnID] = node
	}
	if len(c.Components) == 0 {
		return nil, fmt.Errorf("agent: no components")
	}
	return c, nil
}

func decodeHistory(raw any) []map[string]any {
	items, ok := raw.([]any)
	if !ok || len(items) == 0 {
		return []map[string]any{}
	}
	history := make([]map[string]any, 0, len(items))
	for _, item := range items {
		var role string
		var payload any
		switch value := item.(type) {
		case []any: // Persisted Canvas shape: [role, payload].
			if len(value) < 2 {
				continue
			}
			role, _ = value[0].(string)
			payload = value[1]
		case map[string]any: // Runtime shape: {role, content/payload}.
			role, _ = value["role"].(string)
			if preserved, exists := value["payload"]; exists {
				payload = preserved
			} else {
				payload = value["content"]
			}
		default:
			continue
		}
		if role == "" {
			continue
		}
		history = append(history, map[string]any{
			"role":    role,
			"content": decodedHistoryContent(payload),
			"payload": payload,
		})
	}
	return history
}

// decodeMemory restores [user, assistant, tool summary] entries.
func decodeMemory(raw any) []map[string]any {
	items, ok := raw.([]any)
	if !ok || len(items) == 0 {
		return []map[string]any{}
	}
	memory := make([]map[string]any, 0, len(items))
	for _, item := range items {
		switch value := item.(type) {
		case []any: // [[user_query, assistant_response, tool_summary], ...]
			if len(value) < 3 {
				continue
			}
			memory = append(memory, map[string]any{
				"user":      value[0],
				"assistant": value[1],
				"summary":   value[2],
			})
		case map[string]any:
			memory = append(memory, map[string]any{
				"user":      value["user"],
				"assistant": value["assistant"],
				"summary":   value["summary"],
			})
		}
	}
	return memory
}

func decodedHistoryContent(payload any) string {
	switch value := payload.(type) {
	case nil:
		return ""
	case string:
		return value
	case map[string]any:
		content, _ := value["content"].(string)
		return content
	default:
		return fmt.Sprint(value)
	}
}

// EncodeHistory converts runtime conversation entries back to the Python DSL
// list-of-pairs shape: [[role, payload], ...].
func EncodeHistory(history []map[string]any) []any {
	out := make([]any, 0, len(history))
	for _, entry := range history {
		role, _ := entry["role"].(string)
		if role == "" {
			continue
		}
		payload, exists := entry["payload"]
		if !exists {
			payload = entry["content"]
		}
		out = append(out, []any{role, payload})
	}
	return out
}

// EncodeMemory converts runtime tool-call memory back to the
// [[user, assistant, summary], ...] DSL shape.
func EncodeMemory(memory []map[string]any) []any {
	out := make([]any, 0, len(memory))
	for _, entry := range memory {
		out = append(out, []any{entry["user"], entry["assistant"], entry["summary"]})
	}
	return out
}

// DecodeComponent reads a single component in nested or flat canvas form.
func DecodeComponent(comp map[string]any) CanvasComponent {
	obj, _ := comp["obj"].(map[string]any)
	var node CanvasComponent
	node.Obj.ComponentName, _ = obj["component_name"].(string)
	if node.Obj.ComponentName == "" {
		node.Obj.ComponentName, _ = comp["name"].(string)
	}
	node.Obj.Params, _ = obj["params"].(map[string]any)
	if node.Obj.Params == nil {
		node.Obj.Params, _ = comp["params"].(map[string]any)
	}
	node.Downstream = decodeStringSlice(obj["downstream"])
	if len(node.Downstream) == 0 {
		node.Downstream = decodeStringSlice(comp["downstream"])
	}
	node.Upstream = decodeStringSlice(comp["upstream"])
	return node
}

func decodeStringSlice(raw any) []string {
	if ids, ok := raw.([]string); ok {
		return ids
	}
	in, _ := raw.([]any)
	if len(in) == 0 {
		return nil
	}
	out := make([]string, 0, len(in))
	for _, v := range in {
		if s, ok := v.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

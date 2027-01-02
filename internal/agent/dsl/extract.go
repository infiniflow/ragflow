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

// Package dsl contains pure-function helpers for working with the agent
// canvas DSL map structure (`map[string]any`). It is intentionally
// runtime-free: no Canvas instantiation, no component factories, no
// database access. The agent_component handlers use it to introspect
// the DSL before deciding whether to wire up a runtime component.
package dsl

import (
	"fmt"
	"strings"
)

// ExtractComponentInputForm returns the component's params.inputs. Malformed
// params and inputs are errors, not missing forms.
func ExtractComponentInputForm(dsl map[string]any, componentID string) (map[string]any, error) {
	params, err := ExtractComponentParams(dsl, componentID)
	if err != nil {
		return nil, err
	}
	rawForm, exists := params["inputs"]
	if !exists || rawForm == nil {
		return nil, fmt.Errorf("%w: component %q has no params.inputs", ErrMissingInputForm, componentID)
	}
	form, ok := rawForm.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%w: component %q params.inputs is not a dict", ErrMalformedDSL, componentID)
	}
	return form, nil
}

// ExtractComponentParams returns params from either the stored obj or the
// flat component emitted by NormalizeForCanvas.
func ExtractComponentParams(dsl map[string]any, componentID string) (map[string]any, error) {
	comp, err := navigateToComponent(dsl, componentID)
	if err != nil {
		return nil, err
	}
	_, fields := componentFields(comp)
	if fields == nil {
		return nil, fmt.Errorf("%w: component %q has no valid obj or flat name", ErrMalformedDSL, componentID)
	}
	rawParams, exists := fields["params"]
	if !exists || rawParams == nil {
		return nil, nil
	}
	params, ok := rawParams.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%w: component %q params is not a dict", ErrMalformedDSL, componentID)
	}
	return params, nil
}

// ExtractComponentName returns the class name used by the runtime factory.
func ExtractComponentName(dsl map[string]any, componentID string) (string, error) {
	comp, err := navigateToComponent(dsl, componentID)
	if err != nil {
		return "", err
	}
	name, _ := componentFields(comp)
	if name == "" {
		return "", fmt.Errorf("%w: component %q has no component name", ErrMalformedDSL, componentID)
	}
	return name, nil
}

// componentFields reads the two component shapes accepted by the canvas
// decoder. If obj is present it remains authoritative, including errors.
func componentFields(comp map[string]any) (string, map[string]any) {
	if raw, exists := comp["obj"]; exists {
		fields, _ := raw.(map[string]any)
		name, _ := fields["component_name"].(string)
		return name, fields
	}
	if name, _ := comp["name"].(string); name != "" {
		return name, comp
	}
	return "", nil
}

// navigateToComponent walks dsl["components"][componentID] and
// returns the inner dict. Centralised so the three extractors above
// share a single traversal path. (Renamed from extractComponent to
// avoid colliding with the same-named helper in normalize.go.)
func navigateToComponent(dsl map[string]any, componentID string) (map[string]any, error) {
	if dsl == nil {
		return nil, fmt.Errorf("%w: nil dsl", ErrMalformedDSL)
	}
	comps, ok := dsl["components"].(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%w: missing components map", ErrMalformedDSL)
	}
	comp, ok := comps[componentID]
	if !ok {
		for _, raw := range comps {
			cm, _ := raw.(map[string]any)
			name, fields := componentFields(cm)
			if nested := findAgentTool(name, fields, componentID); nested != nil {
				return map[string]any{"obj": nested}, nil
			}
		}
		return nil, fmt.Errorf("%w: %q", ErrComponentNotFound, componentID)
	}
	cm, ok := comp.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%w: %q is not a dict", ErrMalformedDSL, componentID)
	}
	return cm, nil
}

// findAgentTool follows the same params.tools nesting used to serialize Subagents.
func findAgentTool(name string, fields map[string]any, componentID string) map[string]any {
	if name != "Agent" {
		return nil
	}
	params, _ := fields["params"].(map[string]any)
	tools, _ := params["tools"].([]any)
	for _, raw := range tools {
		tool, _ := raw.(map[string]any)
		childName, _ := tool["component_name"].(string)
		if childName != "Agent" {
			continue
		}
		if tool["id"] == componentID {
			return tool
		}
		if nested := findAgentTool(childName, tool, componentID); nested != nil {
			return nested
		}
	}
	return nil
}

// FindBeginComponentID returns the component_id of the canvas component
// whose obj.component_name == "Begin". Returns ErrComponentNotFound if
// no such component exists.
//
// `Begin` is a component NAME (stored at obj.component_name), not a
// component ID. The two are related but not identical; a canvas can
// have a component named "Begin" whose ID is e.g. "sally:0". Callers
// that need to read fields off the begin component must use this
// helper to resolve the name to the ID, then pass the ID to
// navigateToComponent (or any of the ExtractComponent* helpers).
func FindBeginComponentID(dsl map[string]any) (string, error) {
	if dsl == nil {
		return "", fmt.Errorf("%w: nil dsl", ErrMalformedDSL)
	}
	comps, ok := dsl["components"].(map[string]any)
	if !ok {
		return "", fmt.Errorf("%w: missing components map", ErrMalformedDSL)
	}
	for id, raw := range comps {
		cm, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		obj, _ := cm["obj"].(map[string]any)
		name, _ := obj["component_name"].(string)
		if name == "Begin" {
			return id, nil
		}
	}
	return "", fmt.Errorf("%w: Begin component", ErrComponentNotFound)
}

// ExtractPrologue returns the Begin component's prologue:
// dsl["components"][<begin_id>]["obj"]["params"]["prologue"].
func ExtractPrologue(dsl map[string]any) (string, error) {
	id, err := FindBeginComponentID(dsl)
	if err != nil {
		return "", err
	}
	comp, err := navigateToComponent(dsl, id)
	if err != nil {
		return "", err
	}
	obj, _ := comp["obj"].(map[string]any)
	params, _ := obj["params"].(map[string]any)
	s, _ := params["prologue"].(string)
	return s, nil
}

// ExtractMode returns the Begin component's execution mode:
// dsl["components"][<begin_id>]["obj"]["params"]["mode"].
func ExtractMode(dsl map[string]any) (string, error) {
	id, err := FindBeginComponentID(dsl)
	if err != nil {
		return "", err
	}
	comp, err := navigateToComponent(dsl, id)
	if err != nil {
		return "", err
	}
	obj, _ := comp["obj"].(map[string]any)
	params, _ := obj["params"].(map[string]any)
	s, _ := params["mode"].(string)
	return s, nil
}

// ExtractReferencedDatasetIDs returns all unique non-empty dataset/knowledge-base
// IDs referenced by components (and nested agent tools) in a canvas DSL.
func ExtractReferencedDatasetIDs(dsl map[string]any) []string {
	if dsl == nil {
		return nil
	}
	comps, ok := dsl["components"].(map[string]any)
	if !ok {
		return nil
	}
	seen := make(map[string]struct{})
	var ids []string
	appendIDs := func(raw any) {
		switch typed := raw.(type) {
		case string:
			if v := strings.TrimSpace(typed); v != "" {
				if _, exists := seen[v]; !exists {
					seen[v] = struct{}{}
					ids = append(ids, v)
				}
			}
		case []string:
			for _, item := range typed {
				if v := strings.TrimSpace(item); v != "" {
					if _, exists := seen[v]; !exists {
						seen[v] = struct{}{}
						ids = append(ids, v)
					}
				}
			}
		case []any:
			for _, item := range typed {
				s, ok := item.(string)
				if !ok {
					continue
				}
				if v := strings.TrimSpace(s); v != "" {
					if _, exists := seen[v]; !exists {
						seen[v] = struct{}{}
						ids = append(ids, v)
					}
				}
			}
		}
	}

	var walkParams func(params map[string]any)
	walkParams = func(params map[string]any) {
		if params == nil {
			return
		}
		appendIDs(params["kb_ids"])
		appendIDs(params["dataset_ids"])
		tools, _ := params["tools"].([]any)
		for _, rawTool := range tools {
			tool, ok := rawTool.(map[string]any)
			if !ok {
				continue
			}
			if toolParams, ok := tool["params"].(map[string]any); ok {
				walkParams(toolParams)
			}
		}
	}

	for _, raw := range comps {
		cm, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		_, fields := componentFields(cm)
		if fields == nil {
			continue
		}
		params, _ := fields["params"].(map[string]any)
		walkParams(params)
	}
	return ids
}

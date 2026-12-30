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

package pipeline

import (
	"fmt"
	"sort"
	"strings"

	"ragflow/internal/agent/canvas"
)

// ExtractPayload extracts the terminal component's output from a pipeline run
// result, keyed by the DSL's single terminal component id.
func ExtractPayload(dsl string, out map[string]any) (map[string]any, error) {
	if out == nil {
		return nil, nil
	}
	terminalIDs, err := TerminalComponentIDs([]byte(dsl))
	if err != nil {
		return nil, err
	}
	return extractPayload(terminalIDs, out)
}

func extractPayload(terminalIDs []string, out map[string]any) (map[string]any, error) {
	if len(terminalIDs) != 1 {
		return nil, fmt.Errorf("pipeline requires exactly 1 terminal, got %d: %v", len(terminalIDs), terminalIDs)
	}
	payload, ok := out[terminalIDs[0]].(map[string]any)
	if !ok {
		if state, stateOK := out["state"].(map[string]any); stateOK {
			payload, ok = state[terminalIDs[0]].(map[string]any)
		} else if state, stateOK := out["state"].(map[string]map[string]any); stateOK {
			payload, ok = state[terminalIDs[0]]
		}
	}
	if !ok {
		return nil, fmt.Errorf("run output missing terminal payload %q", terminalIDs[0])
	}
	return payload, nil
}

// TerminalComponentIDs walks the execution graph from its entry component(s)
// and returns the sorted ids of reachable components that have no downstream
// connections (terminals / sinks). Disconnected canvas components are not part
// of a run and therefore must not affect terminal selection.
func TerminalComponentIDs(raw []byte) ([]string, error) {
	root, err := UnwrapCanvasDSL(raw)
	if err != nil {
		return nil, fmt.Errorf("unmarshal canvas dsl: %w", err)
	}
	rawComponents, ok := root["components"].(map[string]any)
	if !ok {
		return nil, fmt.Errorf("canvas dsl missing components map")
	}
	components := make(map[string]canvas.CanvasComponent, len(rawComponents))
	for id, raw := range rawComponents {
		comp, ok := raw.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("component %q has invalid type %T", id, raw)
		}
		components[id] = canvas.DecodeComponent(comp)
	}
	ids, _ := resolveTerminals(components)
	return ids, nil
}

// resolveTerminals follows the same edges as the canvas runtime for both
// payload selection and deciding whether a Tokenizer can defer its vectors.
func resolveTerminals(components map[string]canvas.CanvasComponent) ([]string, bool) {
	var queue []string
	for id, comp := range components {
		switch strings.ToLower(comp.Obj.ComponentName) {
		case "file", "begin", "memorymessage":
			queue = append(queue, id)
		}
	}
	// A graph without an explicit entry is scanned for all sinks.
	if len(queue) == 0 {
		for id := range components {
			queue = append(queue, id)
		}
	}

	var terminals, tokenizers []string
	visited := make(map[string]bool, len(components))
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		comp, ok := components[id]
		if !ok || visited[id] {
			continue
		}
		visited[id] = true
		if strings.EqualFold(comp.Obj.ComponentName, "Tokenizer") {
			tokenizers = append(tokenizers, id)
		}
		if len(comp.Downstream) == 0 {
			terminals = append(terminals, id)
		}
		queue = append(queue, comp.Downstream...)
	}
	sort.Strings(terminals)
	return terminals, len(terminals) == 1 && len(tokenizers) == 1 && terminals[0] == tokenizers[0]
}

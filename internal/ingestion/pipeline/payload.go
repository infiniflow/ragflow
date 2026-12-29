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
	ids, _, err := resolveTerminals(root)
	return ids, err
}

// resolveTerminals uses the same reachable graph for payload selection and
// deciding whether an intermediate Tokenizer needs its vectors inline.
func resolveTerminals(root map[string]any) ([]string, bool, error) {
	components, ok := root["components"].(map[string]any)
	if !ok {
		return nil, false, fmt.Errorf("canvas dsl missing components map")
	}
	roots := make([]string, 0, 2)
	for id, rawComp := range components {
		comp, ok := rawComp.(map[string]any)
		if !ok {
			return nil, false, fmt.Errorf("component %q has invalid type %T", id, rawComp)
		}
		// File starts a document pipeline and MemoryMessage starts a memory
		// pipeline; Begin is the agent canvas entry. All three have no
		// upstream, so the reachability walk has to start at each of them.
		switch componentName(comp) {
		case "file", "begin", "memorymessage":
			roots = append(roots, id)
		}
	}
	// Minimal/raw DSLs used by older callers may omit component metadata. Keep
	// their historical sink scan rather than inventing an entry point.
	if len(roots) == 0 {
		roots = make([]string, 0, len(components))
		for id := range components {
			roots = append(roots, id)
		}
	}

	var terminals, tokenizers []string
	visited := make(map[string]bool, len(components))
	for queue := roots; len(queue) > 0; {
		id := queue[0]
		queue = queue[1:]
		comp, ok := components[id].(map[string]any)
		if !ok || visited[id] {
			continue
		}
		visited[id] = true
		if componentName(comp) == "tokenizer" {
			tokenizers = append(tokenizers, id)
		}
		downstream, ok := comp["downstream"].([]any)
		if comp["downstream"] == nil || (ok && len(downstream) == 0) {
			terminals = append(terminals, id)
		}
		for _, child := range downstream {
			if childID, ok := child.(string); ok {
				queue = append(queue, childID)
			}
		}
	}
	sort.Strings(terminals)
	terminalTokenizer := len(terminals) == 1 && len(tokenizers) == 1 && terminals[0] == tokenizers[0]
	return terminals, terminalTokenizer, nil
}

func componentName(comp map[string]any) string {
	if obj, ok := comp["obj"].(map[string]any); ok {
		if name, ok := obj["component_name"].(string); ok {
			return strings.ToLower(name)
		}
	}
	if name, ok := comp["name"].(string); ok {
		return strings.ToLower(name)
	}
	return ""
}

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

// Package dsl — single-shape canvas normalizer.

package dsl

var sessionStateFields = [...]string{"globals", "history", "memory"}

// ExtractSessionState retains the mutable state and, for an interrupted turn,
// the workflow needed to resume its checkpoint.
func ExtractSessionState(dsl map[string]any, interrupted bool) map[string]any {
	state := make(map[string]any)
	for _, key := range sessionStateFields {
		if value, ok := dsl[key]; ok {
			state[key] = value
		}
	}
	if variables, ok := dsl["variables"]; ok {
		state["variables"] = variables
	}
	if interrupted {
		graph := make(map[string]any, len(dsl))
		for key, value := range dsl {
			graph[key] = value
		}
		for _, key := range sessionStateFields {
			delete(graph, key)
		}
		state["checkpoint_dsl"] = graph
	}
	return state
}

// RestoreSessionState overlays mutable state on the selected workflow.
func RestoreSessionState(dsl, state map[string]any) {
	for _, key := range sessionStateFields {
		if value, ok := state[key]; ok {
			dsl[key] = value
		}
	}
}

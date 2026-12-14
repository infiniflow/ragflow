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

import (
	"encoding/json"
	"reflect"
	"strings"
)

var sessionStateFields = [...]string{"globals", "history", "memory"}

// ExtractSessionState retains the mutable state carried across turns.
func ExtractSessionState(dsl map[string]any) map[string]any {
	state := make(map[string]any)
	for _, key := range sessionStateFields {
		if value, ok := dsl[key]; ok {
			state[key] = value
		}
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

// RestoreConversationState overlays history and compatible variables onto the live draft.
func RestoreConversationState(dsl, state map[string]any) {
	for _, key := range []string{"history", "memory"} {
		if value, ok := state[key]; ok {
			dsl[key] = value
		}
	}
	globals, _ := dsl["globals"].(map[string]any)
	previous, _ := state["globals"].(map[string]any)
	for _, key := range []string{"sys.history", "sys.conversation_turns"} {
		if value, ok := previous[key]; ok {
			globals[key] = value
		}
	}
	variables, _ := dsl["variables"].(map[string]any)
	for key, value := range previous {
		name, isEnv := strings.CutPrefix(key, "env.")
		if !isEnv {
			continue
		}
		initial, hasGlobal := globals[key]
		definition, hasDefinition := variables[name].(map[string]any)
		if !hasGlobal && !hasDefinition {
			continue
		}
		if initial == nil {
			initial = definition["value"]
		}
		if initial == nil || value == nil || reflect.TypeOf(initial) == reflect.TypeOf(value) ||
			isJSONNumber(initial) && isJSONNumber(value) {
			globals[key] = value
		}
	}
}

// isJSONNumber reports whether v is a JSON number in any of the Go types
// decoding produces: a large integer saved as json.Number is still a number
// for a variable whose default decoded as float64.
func isJSONNumber(v any) bool {
	switch v.(type) {
	case float64, float32, int, int32, int64, json.Number:
		return true
	}
	return false
}

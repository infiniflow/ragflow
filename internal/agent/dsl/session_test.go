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

package dsl

import (
	"reflect"
	"testing"
)

func TestRestoreConversationStateArrays(t *testing.T) {
	oldStops := []any{map[string]any{"city": "Shanghai"}}
	newStops := []any{map[string]any{"city": "Hangzhou"}}
	for _, tc := range []struct {
		name, declaration    string
		initial, saved, want []any
	}{
		{"retyped", "array<object>", newStops, []any{"Shanghai"}, newStops},
		{"same type", "array<object>", newStops, oldStops, oldStops},
		{"strings", "array<string>", []any{}, []any{"Shanghai"}, []any{"Shanghai"}},
		{"mixed", "array<string>", []any{}, []any{"first", false}, []any{}},
		{"numbers", "array<number>", []any{}, []any{1.5}, []any{1.5}},
		{"numeric string", "array<number>", []any{}, []any{"1"}, []any{}},
		{"boolean", "array<boolean>", []any{false}, []any{true}, []any{true}},
		{"null element", "array<boolean>", []any{}, []any{nil}, []any{}},
		{"empty saved array", "array<object>", newStops, []any{}, []any{}},
		{"no declaration", "", newStops, []any{"Shanghai"}, []any{"Shanghai"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			draft := map[string]any{"globals": map[string]any{"env.stops": tc.initial}}
			if tc.declaration != "" {
				draft["variables"] = map[string]any{"stops": map[string]any{"type": tc.declaration, "value": tc.initial}}
			}
			state := map[string]any{"globals": map[string]any{"env.stops": tc.saved}}
			RestoreConversationState(draft, state)
			if got := draft["globals"].(map[string]any)["env.stops"]; !reflect.DeepEqual(got, tc.want) {
				t.Errorf("restored stops = %#v, want %#v", got, tc.want)
			}
		})
	}
}

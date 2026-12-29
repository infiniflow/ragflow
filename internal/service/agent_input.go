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

//go:build !desktop

package service

// NormalizeAgentInput preserves named Begin fields alongside the conversational
// query. Form descriptors contribute their submitted value, including false
// and zero, rather than the descriptor object itself.
func NormalizeAgentInput(query string, inputs map[string]any) any {
	if len(inputs) == 0 {
		if query == "" {
			return nil
		}
		return query
	}
	values := make(map[string]any, len(inputs)+1)
	for name, raw := range inputs {
		if field, ok := raw.(map[string]any); ok {
			if value, exists := field["value"]; exists {
				values[name] = value
				continue
			}
			if _, descriptor := field["type"]; descriptor {
				values[name] = nil
				continue
			}
		}
		values[name] = raw
	}
	if query != "" {
		values["query"] = query
	}
	return values
}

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

package common

import "slices"

// DeepCopyMap recursively copies JSON maps and arrays, including typed
// vectors, keyword lists, integer slices and bytes. Other values are shared.
// A nil input returns nil.
func DeepCopyMap(src map[string]any) map[string]any {
	if src == nil {
		return nil
	}
	out := make(map[string]any, len(src))
	for k, v := range src {
		out[k] = deepCopyValue(v)
	}
	return out
}

// DeepCopySlice returns a deep copy of a slice. See DeepCopyMap for the
// recursion and value-copy semantics. A nil input returns nil.
func DeepCopySlice(src []any) []any {
	if src == nil {
		return nil
	}
	out := make([]any, len(src))
	for i, v := range src {
		out[i] = deepCopyValue(v)
	}
	return out
}

// DeepCopyValue returns a deep copy of an arbitrary value using the same
// recursion and value-copy rules as DeepCopyMap/DeepCopySlice. It is the
// value-level entry point used when a single value (rather than a container)
// must be deep-copied.
func DeepCopyValue(v any) any {
	return deepCopyValue(v)
}

func deepCopyValue(v any) any {
	if v == nil {
		return nil
	}
	switch typed := v.(type) {
	case map[string]any:
		return DeepCopyMap(typed)
	case []any:
		return DeepCopySlice(typed)
	case []float64:
		return slices.Clone(typed)
	case []float32:
		return slices.Clone(typed)
	case []int:
		return slices.Clone(typed)
	case []string:
		return slices.Clone(typed)
	case []byte:
		return slices.Clone(typed)
	default:
		return v
	}
}

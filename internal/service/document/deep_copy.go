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

package document

import "ragflow/internal/entity"

// deepCopyJSONMap returns an independent copy of in, including all nested
// maps and slices. A nil input yields nil.
func deepCopyJSONMap(in entity.JSONMap) entity.JSONMap {
	if in == nil {
		return nil
	}
	out := make(entity.JSONMap, len(in))
	for k, v := range in {
		out[k] = deepCopyValue(v)
	}
	return out
}

// deepCopyValue recursively copies maps and slices; scalar values are shared
// (they are immutable from the caller's perspective).
func deepCopyValue(v any) any {
	switch val := v.(type) {
	case nil:
		return nil
	case entity.JSONMap:
		out := make(entity.JSONMap, len(val))
		for k, vv := range val {
			out[k] = deepCopyValue(vv)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(val))
		for k, vv := range val {
			out[k] = deepCopyValue(vv)
		}
		return out
	case []any:
		out := make([]any, len(val))
		for i, vv := range val {
			out[i] = deepCopyValue(vv)
		}
		return out
	case []map[string]any:
		out := make([]map[string]any, len(val))
		for i, vv := range val {
			out[i] = deepCopyValue(vv).(map[string]any)
		}
		return out
	default:
		return v
	}
}

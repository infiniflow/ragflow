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

package esoscommon

import "strings"

// ChunkGroupValueScript encodes a single string or list field from _source into
// a composite-bucket keyword key that preserves original source list order and
// distinguishes scalars from lists.
const ChunkGroupValueScript = `
def value = params['_source'][params.field];
if (value instanceof String) {
    emit('s' + value);
} else if (value instanceof List) {
    StringBuilder key = new StringBuilder('l');
    for (def item : value) {
        if (item instanceof String) {
            key.append('s').append(item.replace('%', '%25').replace(params.separator, '%0A'));
        }
        key.append(params.separator);
    }
    emit(key.toString());
}`

// ChunkGroupHasContentScript emits whether _source.content_with_weight holds a
// non-empty string. An indexed-field exists check also matches empty strings.
const ChunkGroupHasContentScript = `def value = params['_source']['content_with_weight']; emit(value instanceof String && !value.isEmpty());`

var chunkGroupUnescape = strings.NewReplacer("%0A", "\n", "%25", "%")

// DecodeChunkGroupValue reverses ChunkGroupValueScript into its original scalar
// string or []any slice representation.
func DecodeChunkGroupValue(key any) any {
	value, ok := key.(string)
	if !ok || value == "" {
		return nil
	}
	if value[0] == 's' {
		return value[1:]
	}
	items := make([]any, 0)
	if len(value) == 1 {
		return items
	}
	for item := range strings.SplitSeq(strings.TrimSuffix(value[1:], "\n"), "\n") {
		if text, ok := strings.CutPrefix(item, "s"); ok {
			items = append(items, chunkGroupUnescape.Replace(text))
		} else {
			items = append(items, nil)
		}
	}
	return items
}

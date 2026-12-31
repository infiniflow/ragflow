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

package chunk

import (
	"slices"
	"strings"
	"unicode/utf8"

	"ragflow/internal/entity"
)

// reanchorChunkImages preserves an anchor relative to an unchanged, unique
// line. An edited or ambiguous line places its image after the new text.
func reanchorChunkImages(existing, update map[string]any) error {
	before, after := chunkStoredContent(existing), chunkStoredContent(update)
	refs := entity.StoredChunkImageRefs(existing)
	if len(refs) == 0 || before == after {
		return nil
	}

	newOffsets := make(map[string]int)
	newOffset := 0
	for _, line := range strings.Split(after, "\n") {
		if _, exists := newOffsets[line]; exists {
			newOffsets[line] = -1
		} else {
			newOffsets[line] = newOffset
		}
		newOffset += utf8.RuneCountInString(line) + 1
	}
	newEnd := utf8.RuneCountInString(after)
	oldLines := strings.Split(before, "\n")
	oldCounts := make(map[string]int)
	for _, line := range oldLines {
		oldCounts[line]++
	}
	for i := range refs {
		remaining := refs[i].TextOffset
		refs[i].TextOffset = newEnd
		for _, line := range oldLines {
			length := utf8.RuneCountInString(line)
			if remaining <= length {
				if offset, ok := newOffsets[line]; ok && offset >= 0 && oldCounts[line] == 1 && strings.TrimSpace(line) != "" {
					refs[i].TextOffset = offset + remaining
				}
				break
			}
			remaining -= length + 1
		}
	}
	slices.SortStableFunc(refs, func(a, b entity.ChunkImageRef) int { return a.TextOffset - b.TextOffset })
	update["extra"] = existing["extra"]
	return entity.SetChunkImageRefs(update, refs)
}

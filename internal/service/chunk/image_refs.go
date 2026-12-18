package chunk

import (
	"slices"
	"strings"
	"unicode/utf8"

	"ragflow/internal/entity"
)

// reanchorChunkImages preserves an anchor relative to an unchanged, unique
// line. An edited or ambiguous line places its image after the new text.
func reanchorChunkImages(existing, update map[string]any) {
	before, after := chunkStoredContent(existing), chunkStoredContent(update)
	refs := entity.StoredChunkImageRefs(existing)
	if len(refs) == 0 || before == after {
		return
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
	entity.SetChunkImageRefs(update, refs)
}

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

package indexdoc

import (
	"fmt"

	"ragflow/internal/common"
	"ragflow/internal/entity"
	"ragflow/internal/ingestion/component/schema"
	"ragflow/internal/parser/parser"
)

// NormalizeChunks converts pipeline output into a uniform []map[string]any slice.
// The returned rows can be edited, but their dense vectors are shared read-only.
func NormalizeChunks(output map[string]any) ([]map[string]any, error) {
	rows := CloneChunksForIndex(chunkRows(output))
	for i, row := range rows {
		if err := entity.NormalizeChunkMetadata(row); err != nil {
			return nil, fmt.Errorf("chunk %d: %w", i, err)
		}
	}
	return rows, nil
}

func chunkRows(output map[string]any) []map[string]any {
	if chunks, ok := output["chunks"].([]map[string]any); ok {
		return chunks
	}
	// Route only typed chunks through ChunkDoc to preserve unknown fields on maps.
	if typed, ok := output["chunks"].([]schema.ChunkDoc); ok {
		return schema.ChunkDocsToMaps(typed)
	}
	if chunks, ok := toChunkMaps(output["chunks"]); ok {
		return chunks
	}
	if json, ok := output["json"].([]map[string]any); ok {
		return json
	}
	if docs, ok := output["json"].([]parser.DocItem); ok {
		return parser.ItemsToMaps(docs)
	}
	if json, ok := toChunkMaps(output["json"]); ok {
		return json
	}
	if md, ok := output["markdown"].(string); ok && md != "" {
		return []map[string]any{{"text": md}}
	}
	if txt, ok := output["text"].(string); ok && txt != "" {
		return []map[string]any{{"text": txt}}
	}
	if html, ok := output["html"].(string); ok && html != "" {
		return []map[string]any{{"text": html}}
	}
	return nil
}

func toChunkMaps(v any) ([]map[string]any, bool) {
	items, ok := v.([]any)
	if !ok {
		return nil, false
	}
	out := make([]map[string]any, 0, len(items))
	for _, item := range items {
		m, ok := item.(map[string]any)
		if !ok {
			return nil, false
		}
		out = append(out, m)
	}
	return out, true
}

// CloneChunksForIndex copies rows without changing their metadata layout.
// Dense vectors are shared read-only. Clone the slice before modifying it.
func CloneChunksForIndex(chunks []map[string]any) []map[string]any {
	if chunks == nil {
		return nil
	}
	out := make([]map[string]any, len(chunks))
	for i, c := range chunks {
		cp := make(map[string]any, len(c))
		for k, v := range c {
			switch val := v.(type) {
			case []float64:
				if dim, ok := common.VectorColumnDim(k); ok && dim > 0 && dim == len(val) {
					cp[k] = v
					continue
				}
				dst := make([]float64, len(val))
				copy(dst, val)
				cp[k] = dst
			case []int:
				sl := make([]int, len(val))
				copy(sl, val)
				cp[k] = sl
			case []string:
				sl := make([]string, len(val))
				copy(sl, val)
				cp[k] = sl
			default:
				cp[k] = common.DeepCopyValue(v)
			}
		}
		out[i] = cp
	}
	return out
}

// GetChunkTextString returns chunk["text"] when it is a string.
// Missing text is allowed and returns empty string. A present-but-non-string
// value is an upstream contract violation and returns an error; the caller
// decides whether to fail the task or skip the chunk.
func GetChunkTextString(chunk map[string]any) (string, error) {
	val, exists := chunk["text"]
	if !exists || val == nil {
		return "", nil
	}
	text, ok := val.(string)
	if ok {
		return text, nil
	}
	return "", fmt.Errorf("invalid chunk text type %T, expected string", val)
}

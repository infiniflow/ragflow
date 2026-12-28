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

package types

import (
	"encoding/json"
	"fmt"
	"maps"
)

const chunkEmbeddingInputKey = "embedding_input"

// ChunkEmbeddingInput records the title and tokenizer settings that produced
// the vector on a chunk. Document names and parser settings can change later.
type ChunkEmbeddingInput struct {
	Title       string   `json:"title"`
	Fields      []string `json:"fields"`
	TitleWeight float64  `json:"title_weight"`
}

// MergeChunkEmbeddingInput adds the vector settings without mutating the original chunk.
func MergeChunkEmbeddingInput(extra map[string]any, input ChunkEmbeddingInput) map[string]any {
	out := maps.Clone(extra)
	if out == nil {
		out = make(map[string]any, 1)
	}
	out[chunkEmbeddingInputKey] = input
	return out
}

// ReadChunkEmbeddingInput reads the input stored under the chunk's extra field.
// A nil input means the chunk predates recording the settings.
func ReadChunkEmbeddingInput(extra map[string]any) (*ChunkEmbeddingInput, error) {
	value, ok := extra[chunkEmbeddingInputKey]
	if !ok {
		return nil, nil
	}
	input, typed := value.(ChunkEmbeddingInput)
	if !typed {
		raw, err := json.Marshal(value)
		if err != nil {
			return nil, err
		}
		if err := json.Unmarshal(raw, &input); err != nil {
			return nil, fmt.Errorf("decode chunk embedding input: %w", err)
		}
	}
	if len(input.Fields) == 0 {
		return nil, fmt.Errorf("chunk embedding input has no tokenizer fields")
	}
	return &input, nil
}

// StripChunkEmbeddingInput removes the ingestion-time title and settings from
// the public chunk response while preserving other extra data.
func StripChunkEmbeddingInput(row map[string]any) {
	extra, _ := row["extra"].(map[string]any)
	if _, ok := extra[chunkEmbeddingInputKey]; !ok {
		return
	}
	if len(extra) == 1 {
		delete(row, "extra")
		return
	}
	visible := maps.Clone(extra)
	delete(visible, chunkEmbeddingInputKey)
	row["extra"] = visible
}

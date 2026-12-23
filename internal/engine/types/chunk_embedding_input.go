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
	"strings"
)

const chunkEmbeddingInputKey = "embedding_input"

// ChunkEmbeddingInput records the title and tokenizer settings that produced
// the vector on a chunk. Document names and parser settings can change later.
type ChunkEmbeddingInput struct {
	Title       string   `json:"title"`
	Fields      []string `json:"fields"`
	TitleWeight float64  `json:"title_weight"`
}

// MergeChunkEmbeddingInput sets the embedding input while preserving other
// members and the existing string or map representation of the chunk's extra field.
func MergeChunkEmbeddingInput(value any, input json.RawMessage) (any, error) {
	preserveString := chunkExtraIsJSONString(value)
	extra, err := decodeChunkExtra(value)
	if err != nil {
		return nil, err
	}
	if extra == nil {
		extra = make(map[string]json.RawMessage, 1)
	}
	extra[chunkEmbeddingInputKey] = input
	if preserveString {
		encoded, err := json.Marshal(extra)
		if err != nil {
			return nil, err
		}
		return string(encoded), nil
	}
	return extra, nil
}

func chunkExtraIsJSONString(value any) bool {
	switch v := value.(type) {
	case string:
		return true
	case json.RawMessage:
		var text string
		return json.Unmarshal(v, &text) == nil
	case []byte:
		var text string
		return json.Unmarshal(v, &text) == nil
	default:
		return false
	}
}

// ReadChunkEmbeddingInput reads the input stored under the chunk's extra field.
// A nil input means the chunk predates recording the settings.
func ReadChunkEmbeddingInput(value any) (*ChunkEmbeddingInput, error) {
	extra, err := decodeChunkExtra(value)
	if err != nil {
		// Some older rows have a free-form extra value.
		return nil, nil
	}
	raw, ok := extra[chunkEmbeddingInputKey]
	if !ok {
		return nil, nil
	}
	var input ChunkEmbeddingInput
	if err := json.Unmarshal(raw, &input); err != nil {
		return nil, fmt.Errorf("decode chunk embedding input: %w", err)
	}
	if len(input.Fields) == 0 {
		return nil, fmt.Errorf("chunk embedding input has no tokenizer fields")
	}
	return &input, nil
}

// StripChunkEmbeddingInput removes the ingestion-time title and settings from
// the public chunk response while preserving other extra data.
func StripChunkEmbeddingInput(value any) any {
	extra, err := decodeChunkExtra(value)
	if err != nil {
		return value
	}
	if _, ok := extra[chunkEmbeddingInputKey]; !ok {
		return value
	}
	delete(extra, chunkEmbeddingInputKey)
	if len(extra) == 0 {
		return nil
	}
	if _, ok := value.(string); ok {
		if encoded, err := json.Marshal(extra); err == nil {
			return string(encoded)
		}
		return nil
	}
	return extra
}

func decodeChunkExtra(value any) (map[string]json.RawMessage, error) {
	var raw json.RawMessage
	switch v := value.(type) {
	case nil:
		return nil, nil
	case json.RawMessage:
		raw = v
	case []byte:
		raw = v
	case string:
		raw = json.RawMessage(v)
	default:
		var err error
		raw, err = json.Marshal(value)
		if err != nil {
			return nil, err
		}
	}
	text := strings.TrimSpace(string(raw))
	if strings.HasPrefix(text, "\"") {
		if err := json.Unmarshal(raw, &text); err != nil {
			return nil, err
		}
		text = strings.TrimSpace(text)
	}
	if text == "" {
		return nil, nil
	}
	var extra map[string]json.RawMessage
	if err := json.Unmarshal([]byte(text), &extra); err != nil {
		return nil, err
	}
	return extra, nil
}

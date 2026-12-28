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

package entity

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
)

// ChunkExtraObject validates a write. A present nil value clears the object.
func ChunkExtraObject(value any) (map[string]any, error) {
	var extra map[string]any
	switch v := value.(type) {
	case nil:
	case map[string]any:
		extra = v
	case JSONMap:
		extra = v
	default:
		return nil, fmt.Errorf("chunk extra must be an object, got %T", value)
	}
	if extra == nil {
		extra = map[string]any{}
	}
	return extra, nil
}

// EncodeChunkExtra serializes a metadata object once at the storage boundary.
func EncodeChunkExtra(value any) (string, error) {
	extra, err := ChunkExtraObject(value)
	if err != nil {
		return "", err
	}
	data, err := json.Marshal(extra)
	if err != nil {
		return "", fmt.Errorf("encode chunk extra: %w", err)
	}
	return string(data), nil
}

// NormalizeChunkExtra decodes stored rows without changing them on error.
func NormalizeChunkExtra(row map[string]any) error {
	value, ok := row["extra"]
	if !ok {
		return nil
	}
	extra, err := DecodeChunkExtra(value)
	if err != nil {
		return fmt.Errorf("chunk extra: %w", err)
	}
	if extra == nil {
		delete(row, "extra")
	} else {
		row["extra"] = extra
	}
	return nil
}

// DecodeChunkExtra reads index rows and checkpoints. Decode
// numbers without rounding large identifiers through float64.
func DecodeChunkExtra(value any) (map[string]any, error) {
	var raw []byte
	quotes := 1 // Stored text can have an additional JSON string wrapper.
	switch v := value.(type) {
	case nil:
		return nil, nil
	case map[string]any:
		return v, nil
	case JSONMap:
		return v, nil
	case json.RawMessage:
		// Checkpoints wrap stored text in a JSON token.
		raw = bytes.TrimSpace(v)
		if len(raw) == 0 || raw[0] != '"' {
			return decodeExtraObject(raw)
		}
		quotes++
	case []byte:
		raw = v
	case string:
		raw = []byte(v)
	default:
		return nil, fmt.Errorf("expected object or JSON text, got %T", value)
	}
	return decodeExtraText(raw, quotes)
}

func decodeExtraText(raw []byte, quotes int) (map[string]any, error) {
	trimmed := bytes.TrimSpace(raw)
	for ; quotes > 0 && len(trimmed) > 0 && trimmed[0] == '"'; quotes-- {
		var text string
		if err := json.Unmarshal(trimmed, &text); err != nil {
			return nil, err
		}
		raw = []byte(text)
		trimmed = bytes.TrimSpace(raw)
	}
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return nil, nil
	}
	if trimmed[0] != '{' && trimmed[0] != '[' {
		return map[string]any{"raw": string(raw)}, nil
	}
	return decodeExtraObject(trimmed)
}

func decodeExtraObject(raw []byte) (map[string]any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var extra map[string]any
	if err := dec.Decode(&extra); err != nil {
		return nil, err
	}
	if len(bytes.TrimSpace(raw[dec.InputOffset():])) != 0 {
		return nil, errors.New("trailing data in chunk extra")
	}
	return extra, nil
}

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

func chunkObject(value any) (map[string]any, bool) {
	switch v := value.(type) {
	case map[string]any:
		return v, true
	case JSONMap:
		return v, true
	default:
		return nil, false
	}
}

// EncodeChunkObject accepts only JSON objects, including typed struct payloads.
// Callers clear an object with {} and omit a field to leave it untouched.
func EncodeChunkObject(value any) (json.RawMessage, error) {
	data, encoded := value.(json.RawMessage)
	if encoded {
		data = bytes.TrimSpace(data)
		if !json.Valid(data) {
			return nil, errors.New("invalid JSON object")
		}
	} else {
		var err error
		data, err = json.Marshal(value)
		if err != nil {
			return nil, err
		}
	}
	if len(data) == 0 || data[0] != '{' {
		return nil, fmt.Errorf("expected a JSON object, got %T", value)
	}
	return data, nil
}

// DecodeChunkObject reads a present metadata field. Only extra accepts opaque text.
// An explicit null in a stored object column masks any older nested value.
func DecodeChunkObject(key string, value any) (map[string]any, error) {
	if key == "extra" {
		return DecodeChunkExtra(value)
	}
	obj, mapped := chunkObject(value)
	if !mapped && value != nil {
		raw, ok := value.(json.RawMessage)
		var err error
		if !ok {
			raw, err = EncodeChunkObject(value)
			if err != nil {
				return nil, err
			}
		}
		obj, err = decodeObject(raw)
		if err != nil {
			return nil, err
		}
	}
	if obj == nil {
		obj = map[string]any{}
	}
	return obj, nil
}

func decodeObject(raw []byte) (map[string]any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var obj map[string]any
	if err := dec.Decode(&obj); err != nil {
		return nil, err
	}
	if len(bytes.TrimSpace(raw[dec.InputOffset():])) != 0 {
		return nil, errors.New("trailing data in chunk object")
	}
	return obj, nil
}

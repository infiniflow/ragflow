//
//  Copyright 2025 The InfiniFlow Authors. All Rights Reserved.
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

package schema

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
)

// Canonical envelope keys. The canvas Component.Invoke contract keeps the
// envelope as map[string]any, but each well-known key carries a single typed
// payload. The "chunks" key (chunker/tokenizer output) has a typed accessor,
// GetChunks, so downstream components read []ChunkDoc instead of bare type
// assertions, eliminating the silent type-mismatch skips that the untyped map
// form allowed. The "json" key (parser output) remains a plain wire key.
//
// These live in the schema package because it owns ChunkDoc and is imported by
// every component subpackage (component, chunker, knowledge_compiler) without
// introducing an import cycle.
const (
	KeyParseItems = "json"
	KeyChunks     = "chunks"
)

// GetChunks reads the canonical "chunks" envelope key. It accepts either a
// typed []ChunkDoc or the legacy []map[string]any / []any form via
// ChunkDocsFromAny, so migration can proceed producer-by-producer without a
// flag day. A missing key, nil input, or a non-chunk carrier returns
// (nil, false). For the []map[string]any form a malformed entry rejects the
// whole carrier (nil, false) rather than being skipped; []any non-map entries
// are skipped. It never panics.
func GetChunks(in map[string]any) ([]ChunkDoc, bool) {
	if in == nil {
		return nil, false
	}
	v, ok := in[KeyChunks]
	if !ok {
		return nil, false
	}
	docs, ok, err := ChunkDocsFromAny(v)
	if err != nil || !ok {
		return nil, false
	}
	return docs, true
}

// ChunkCarrierToMaps returns a "chunks" carrier value as []map[string]any,
// bridging every form losslessly: []map[string]any is returned verbatim (no
// ChunkDoc round-trip, so non-ChunkDoc fields like content_with_weight
// survive), []ChunkDoc is converted via ChunkDocsToMaps, and []any is
// unwrapped to its map elements. Any other value, or a []any carrying a
// non-map element, returns (nil, false).
func ChunkCarrierToMaps(v any) ([]map[string]any, bool) {
	switch t := v.(type) {
	case []map[string]any:
		return t, true
	case []ChunkDoc:
		return ChunkDocsToMaps(t), true
	case []any:
		out := make([]map[string]any, 0, len(t))
		for _, it := range t {
			m, ok := it.(map[string]any)
			if !ok {
				return nil, false
			}
			out = append(out, m)
		}
		return out, true
	default:
		return nil, false
	}
}

func chunkInputFields(inputs map[string]any) map[string]any {
	fields := maps.Clone(inputs)
	delete(fields, "_created_time")
	delete(fields, "_elapsed_time")
	return fields
}

// decodeChunkInputs consumes a private field map. Each decoded row's mutable
// fields belong to the consumer. Other input shapes follow JSON decoding rules.
func decodeChunkInputs(metadata map[string]any, dest any, chunks, items *[]ChunkDoc) error {
	for _, field := range []struct {
		key string
		out *[]ChunkDoc
	}{{KeyChunks, chunks}, {KeyParseItems, items}} {
		// Leave case-insensitive aliases together for encoding/json to resolve.
		if hasChunkKeyAlias(metadata, field.key) {
			continue
		}
		switch rows := metadata[field.key].(type) {
		case []map[string]any:
			if rows != nil {
				docs, _, err := ChunkDocsFromAny(rows)
				if err != nil {
					return err
				}
				*field.out = docs
			}
		case []ChunkDoc:
			if rows != nil {
				docs := make([]ChunkDoc, len(rows))
				if err := decodeChunkRows(docs, rows); err != nil {
					return err
				}
				*field.out = docs
			}
		default:
			continue
		}
		delete(metadata, field.key)
	}
	data, err := json.Marshal(metadata)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, dest)
}

// dst may be src when the caller owns its backing array.
func decodeChunkRows(dst, src []ChunkDoc) error {
	for i, row := range src {
		m, err := row.wireMapErr()
		if err != nil {
			return err
		}
		dst[i], err = ChunkDocFromMap(m)
		if err != nil {
			return err
		}
		// Figures are runtime-only and do not pass through the wire format.
		dst[i].Figures = slices.Clone(row.Figures)
	}
	return nil
}

func hasChunkKeyAlias(fields map[string]any, key string) bool {
	for k := range fields {
		if k != key && strings.EqualFold(k, key) {
			return true
		}
	}
	return false
}

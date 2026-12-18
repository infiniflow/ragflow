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

package common

import (
	"fmt"
	"sort"
	"strings"
)

// IndexExcludedKeys names payload keys that must never reach the embedding or
// the BM25 columns.
//
// "evidence" carries verbatim source quotes for claim/evidence compilation
// (see rag/advanced_rag/knowlege_compile/claim_evidence.md). Feeding it into
// the vector would embed a mixed "claim + raw source" unit instead of the
// claim the geometric layer is meant to index, and a []any of maps would
// stringify to Go map syntax and pollute the tokens. It is kept out of BM25 in
// the first phase too, so the payload change stays isolated from any recall
// change.
// "source_chunk_ids" and "mention_count" are bookkeeping, not semantics: the
// ids are opaque hex that tokenizes into garbage terms and drifts the vector,
// and the count is a number every row shares. They must stay in lockstep with
// _STRUCT_INDEX_EXCLUDED_KEYS in
// , or the index
// the same payload into different vectors.
var IndexExcludedKeys = map[string]bool{
	"evidence":         true,
	"source_chunk_ids": true,
	"mention_count":    true,
}

// PayloadDescription is the single source of truth for the text a compiled row
// is indexed by. It mirrors _struct_payload_description in
// the concatenated string
// values of every payload field, with slices flattened.
//
// Go maps lose JSON insertion order, so keys are sorted to keep the embedding
// deterministic across runs.
//
// excluded names additional payload keys to skip. A nil map means "use
// IndexExcludedKeys". Callers that build the embedding and the BM25 columns
// may pass different sets, which lets evidence stay out of the vector while a
// separate BM25 trial remains possible.
//
// NOTE: the tree variant used to skip "description" here while claiming to
// match ; that dropped the primary semantic content from every tree row
// vector and diverged from the structure variant. Both variants now share this
// implementation.
func PayloadDescription(payload map[string]any, excluded map[string]bool) string {
	if excluded == nil {
		excluded = IndexExcludedKeys
	}
	keys := make([]string, 0, len(payload))
	for k := range payload {
		if !excluded[k] {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	var parts []string
	for _, k := range keys {
		switch v := payload[k].(type) {
		case []any:
			for _, item := range v {
				if s := strings.TrimSpace(StringOf(item)); s != "" {
					parts = append(parts, s)
				}
			}
		case []string:
			for _, item := range v {
				if s := strings.TrimSpace(item); s != "" {
					parts = append(parts, s)
				}
			}
		default:
			if s := strings.TrimSpace(StringOf(v)); s != "" {
				parts = append(parts, s)
			}
		}
	}
	return strings.Join(parts, " ")
}

// StringOf renders a scalar payload value for index text. Maps and slices
// render as "" because they are not scalar text; callers flatten them
// themselves.
func StringOf(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case float64:
		return strings.TrimSuffix(fmt.Sprintf("%v", x), ".0")
	case float32:
		return strings.TrimSuffix(fmt.Sprintf("%v", x), ".0")
	case int:
		return fmt.Sprintf("%v", x)
	case int64:
		return fmt.Sprintf("%v", x)
	case bool:
		if x {
			return "true"
		}
		return "false"
	}
	return ""
}

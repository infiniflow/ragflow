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

package handler

import (
	"encoding/json"
	"fmt"
	"unicode/utf8"

	"ragflow/internal/mcp"
	"ragflow/internal/utility"
)

// limitRetrieval measures the actual JSON text, including escaped passages,
// shared citations and the pagination state of each candidate.
func limitRetrieval(out *mcp.RetrievalOutput, req mcp.RetrievalRequest) error {
	if !req.Compact && req.MaxChars == 0 {
		return nil
	}
	chunks := out.Chunks
	texts := make([]string, len(chunks))
	for i, chunk := range chunks {
		texts[i], _ = chunk["content"].(string)
	}

	// Apply one common passage cap to the next group. Only the leading
	// compact previews are grouped; subsequent passages are added in order.
	used, shortened := 0, false
	apply := func(end, capRunes int) bool {
		cut := shortened
		for i := used; i < end; i++ {
			if texts[i] != "" {
				s := utility.TruncateRunes(texts[i], capRunes)
				chunks[i]["content"] = s
				cut = cut || s != texts[i]
			}
		}
		out.Chunks = chunks[:end]
		out.Pagination["returned_count"] = end
		out.Pagination["omitted_chunks"] = len(chunks) - end
		out.Pagination["truncated"] = cut || end < len(chunks)
		return cut
	}
	fits := func() (bool, error) {
		data, err := json.Marshal(out)
		return utf8.RuneCount(data) <= req.MaxChars, err
	}
	maxRunes := req.MaxChars
	if req.Compact {
		maxRunes = 500
	}
	if req.MaxChars == 0 {
		apply(len(chunks), maxRunes)
		return nil
	}
	tooSmall := fmt.Errorf("max_chars=%d is too small for the result and its citations; increase max_chars or enable compact mode", req.MaxChars)
	if len(chunks) == 0 {
		apply(0, 0)
		if ok, err := fits(); err != nil {
			return err
		} else if !ok {
			return tooSmall
		}
		return nil
	}

	end := 1
	if req.Compact {
		// Keep the largest leading set of up to three 80-rune previews.
		for end = min(3, len(chunks)); end > 1; end-- {
			apply(end, 80)
			ok, err := fits()
			if err != nil {
				return err
			}
			if ok {
				break
			}
		}
	}
	for ; end <= len(chunks); end++ {
		// A longer prefix can only grow the encoded result. Try the full
		// cap first, then find the longest fitting prefix if necessary.
		low, high := 0, maxRunes
		for n := high; low < high; n = (low + high + 1) / 2 {
			apply(end, n)
			ok, err := fits()
			if err != nil {
				return err
			}
			if ok {
				low = n
			} else {
				high = n - 1
			}
		}
		if low == 0 {
			if used == 0 {
				return tooSmall
			}
			apply(used, 0)
			break
		}
		shortened = apply(end, low)
		used = end
		if low < maxRunes {
			break
		}
	}
	return nil
}

// shareRetrievalSource moves the citation only if every passage has the
// same complete source. The budget must include the citation exactly once.
func shareRetrievalSource(out *mcp.RetrievalOutput) {
	if len(out.Chunks) < 2 {
		return
	}
	source := make(map[string]any, 4)
	for _, key := range []string{"dataset_id", "dataset_name", "document_id", "document_name"} {
		value, ok := out.Chunks[0][key].(string)
		if !ok || value == "" {
			return
		}
		for _, chunk := range out.Chunks[1:] {
			if chunk[key] != value {
				return
			}
		}
		source[key] = value
	}
	for _, chunk := range out.Chunks {
		for key := range source {
			delete(chunk, key)
		}
	}
	out.Source = source
}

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

// PackBatches groups chunks into LLM-context-window-sized batches using greedy
// bin-packing by token budget. It mirrors split_chunks / build_chunk_batches
// a single chunk is NEVER split, even when it exceeds maxTokens — in that case it
// is placed alone in its own batch. Returns nil when there are no chunks.
func PackBatches(chunks []Chunk, maxTokens int, tok Tokenizer) [][]Chunk {
	if len(chunks) == 0 {
		return nil
	}
	if maxTokens <= 0 {
		return [][]Chunk{chunks}
	}
	var batches [][]Chunk
	var cur []Chunk
	curTokens := 0

	flush := func() {
		if len(cur) > 0 {
			batches = append(batches, cur)
			cur = nil
			curTokens = 0
		}
	}

	for _, c := range chunks {
		text := c.Text
		if text == "" {
			text = c.Content
		}
		t := numTokens(tok, text)
		if t > maxTokens {
			// Oversized chunk: emit current batch, then the chunk alone.
			flush()
			batches = append(batches, []Chunk{c})
			continue
		}
		if curTokens+t > maxTokens && len(cur) > 0 {
			flush()
		}
		cur = append(cur, c)
		curTokens += t
	}
	flush()
	return batches
}

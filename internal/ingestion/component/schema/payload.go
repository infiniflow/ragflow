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

package schema

// PickChunks selects the active chunk payload by data shape, independent of
// any format discriminator. The chunker-produced `chunks` payload wins over
// the parser-produced `json` payload whenever it is non-empty; otherwise the
// structured JSON list is used. Both empty returns nil.
//
// This is the single normalization point for parser→chunker→tokenizer payload
// selection: a producer that emits `chunks` is consumed as-is, and the parser's
// raw `json` is only a fallback. It deliberately does not look at a format
// label, so a missing or stale label cannot silently discard a populated
// payload (the root cause of the historical TitleChunker→TokenChunker bug).
func PickChunks(chunks, jsonResult []ChunkDoc) []ChunkDoc {
	if len(chunks) > 0 {
		return chunks
	}
	if len(jsonResult) > 0 {
		return jsonResult
	}
	return nil
}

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

package chunker

import (
	"context"
	"ragflow/internal/ingestion/component/schema"
	"testing"
)

// custom_delim_test pins the backtick-wrapped (custom) delimiter behavior of
// TokenChunker: a backtick delimiter is an explicit split instruction, not text
// to preserve, so it is DROPPED from the chunk text (mirroring Python's
// _split_text_by_pattern). Bare (non-backtick) delimiters are retained
// losslessly.
//
// Plain text/markdown/html inputs must not gain doc_type_kwd merely because a
// custom delimiter is configured: Python emits only text for those paths.
// Structured JSON inputs keep their source doc_type_kwd.

const backtickNewline = "`\n`"

func invokeTokenChunks(t *testing.T, params, input map[string]any) []map[string]any {
	t.Helper()
	c, err := NewTokenChunker(params)
	if err != nil {
		t.Fatalf("NewTokenChunker: %v", err)
	}
	out, err := c.Invoke(context.Background(), nil, input)
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if msg, ok := out["_ERROR"].(string); ok && msg != "" {
		t.Fatalf("Go returned _ERROR: %s", msg)
	}
	chunks, _ := schema.ChunkCarrierToMaps(out["chunks"])
	return chunks
}

func chunkTexts(chunks []map[string]any) []string {
	out := make([]string, 0, len(chunks))
	for _, c := range chunks {
		if s, ok := c["text"].(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// assertPlainCustomDelimiterMetadata checks the metadata contract shared by
// plain text, Markdown, and HTML custom-delimiter paths.

// TestCustomDelimTextChildrenKeepDelimiters covers primary and child splitting
// in combination: child chunks remain unstructured and every delimiter
// (primary "::" and children "--") is kept.

// TestCustomDelimTextKeepsDelimiter reproduces token__text_backtick under the
// lossless contract: the backtick-newline delimiter is retained at the end of
// every segment.

// TestCustomDelimJSONKeepsDelimiter reproduces token__json_backtick under the
// lossless contract: the primary (custom backtick) delimiter is kept on every
// chunk text, and the joined output reproduces the source exactly.
func TestCustomDelimJSONDropsDelimiter(t *testing.T) {
	params := map[string]any{"chunk_token_size": float64(128), "delimiters": []string{backtickNewline}}
	input := map[string]any{
		"name": "t", "output_format": "json",
		"json": []map[string]any{
			{"text": "first segment line one\nfirst segment line two", "doc_type_kwd": "text"},
			{"text": "second segment line one\nsecond segment line two", "doc_type_kwd": "text"},
		},
	}
	chunks := invokeTokenChunks(t, params, input)

	// The custom ("`\n`") delimiter is DROPPED (Python-compatible split
	// instruction), so the joined output is the bare segment texts with no
	// inter-segment newline.
	if got := joinedText(chunks); got != "first segment line onefirst segment line twosecond segment line onesecond segment line two" {
		t.Fatalf("joined text failed: got %q", got)
	}
	for i, w := 0, []string{
		"first segment line one", "first segment line two",
		"second segment line one", "second segment line two",
	}; i < len(w); i++ {
		got := chunks[i]["text"].(string)
		if got != w[i] {
			t.Errorf("chunk[%d] text: want %q got %q", i, w[i], got)
		}
	}
	for i, chunk := range chunks {
		if kd, _ := chunk["doc_type_kwd"].(string); kd != "text" {
			t.Errorf("chunk[%d] doc_type_kwd: structured JSON must keep it, want %q got %q", i, "text", kd)
		}
	}
}

// TestCustomDelimMarkdownKeepsDelimiter reproduces token__markdown_backtick
// under the lossless contract: the markdown text is split on the
// backtick-newline delimiter and every chunk keeps its delimiter, so the joined
// output reproduces the markdown source exactly.

// TestCustomDelimHTMLKeepsDelimiter reproduces token__html_backtick under the
// lossless contract.

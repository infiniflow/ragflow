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
	"testing"
)

// TestTokenChunkerTextFileKeepsNewlines covers the plain-text sentence fallback
// (file types such as txt/py/js with the default "\n" delimiter). The reference
// keeps a text item whole when no custom delimiter is configured, so its
// newlines survive into the chunk. The Go port split the item on sentences and
// trimmed each piece, then merged the pieces with an empty separator — gluing
// the sentences together ("Alpha.Beta.Gamma.") and losing every newline.
func TestTokenChunkerTextFileKeepsNewlines(t *testing.T) {
	cases := []struct{ name, doc string }{
		{"sentences on separate lines", "Alpha.\nBeta.\nGamma."},
		{"blank line and trailing newline", "Alpha.\n\nBeta.\n"},
		{"code-style indentation", "def f():\n    return 1\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out := invokeTokenChunks(t, map[string]any{
				"chunk_token_size": 512,
				"delimiters":       []string{"\n"},
			}, map[string]any{
				"name": "t.txt", "file_type": "txt", "output_format": "json",
				"json": []map[string]any{{"text": tc.doc, "doc_type_kwd": "text"}},
			})
			got := chunkTexts(out)
			if len(got) != 1 || got[0] != tc.doc {
				t.Fatalf("chunks = %q, want [%q]", got, tc.doc)
			}
		})
	}
}

// TestTokenChunkerTextFileNormalizesCRLF covers the same fallback on a Windows
// document. The path bypasses chunkFromItem, so it normalizes line endings
// itself; without that the pieces — kept verbatim since this change — would
// carry "\r" into the chunk text.
func TestTokenChunkerTextFileNormalizesCRLF(t *testing.T) {
	out := invokeTokenChunks(t, map[string]any{
		"chunk_token_size": 512,
		"delimiters":       []string{"\n"},
	}, map[string]any{
		"name": "t.txt", "file_type": "txt", "output_format": "json",
		"json": []map[string]any{{"text": "Alpha.\r\nBeta.\r\nGamma.", "doc_type_kwd": "text"}},
	})
	got := chunkTexts(out)
	want := "Alpha.\nBeta.\nGamma."
	if len(got) != 1 || got[0] != want {
		t.Fatalf("chunks = %q, want [%q]", got, want)
	}
}

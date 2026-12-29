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

	"ragflow/internal/ingestion/component/schema"
)

// A PDF parsed with the Q&A chunk method arrives as paragraph blocks, one
// labelled question or answer per block, with no delimiter for
// extractQAText to split on. Those blocks must still pair up instead of
// silently producing zero chunks (#23118).
func TestQAChunker_PDFParagraphBlocks(t *testing.T) {
	comp, err := NewQAChunker(map[string]any{"lang": "chinese"})
	if err != nil {
		t.Fatal(err)
	}
	inputs := map[string]any{
		"name":      "qa.pdf",
		"file_type": "pdf",
		"json": []map[string]any{
			{"text": "问题：什么是RAG？", "doc_type_kwd": "text"},
			{"text": "回答：检索增强生成。", "doc_type_kwd": "text"},
			{"text": "问题：RAG 有什么用？", "doc_type_kwd": "text"},
			{"text": "回答：减少幻觉。", "doc_type_kwd": "text"},
			{"text": "也能让答案可溯源。", "doc_type_kwd": "text"},
		},
	}
	out, err := comp.Invoke(t.Context(), nil, inputs)
	if err != nil {
		t.Fatalf("Invoke failed: %v", err)
	}
	chunks, _ := schema.ChunkCarrierToMaps(out["chunks"])
	if len(chunks) != 2 {
		t.Fatalf("expected 2 chunks, got %d: %v", len(chunks), chunks)
	}
	want := []string{
		"问题：什么是RAG？\t回答：检索增强生成。",
		"问题：RAG 有什么用？\t回答：减少幻觉。\n也能让答案可溯源。",
	}
	for i, w := range want {
		if got, _ := chunks[i]["text"].(string); got != w {
			t.Fatalf("chunk %d = %q, want %q", i, got, w)
		}
	}
}

// The same labelled lines inside a single block pair up too, and a
// question with no answer does not become a chunk.
func TestQAChunker_LabelledLinesInOneBlock(t *testing.T) {
	comp, err := NewQAChunker(map[string]any{"lang": "english"})
	if err != nil {
		t.Fatal(err)
	}
	inputs := map[string]any{
		"name":      "qa.pdf",
		"file_type": "pdf",
		"json": []map[string]any{
			{"text": "Question: What is RAG?\nAnswer: Retrieval-augmented generation.\nQuestion: Unanswered?", "doc_type_kwd": "text"},
		},
	}
	out, err := comp.Invoke(t.Context(), nil, inputs)
	if err != nil {
		t.Fatalf("Invoke failed: %v", err)
	}
	chunks, _ := schema.ChunkCarrierToMaps(out["chunks"])
	if len(chunks) != 1 {
		t.Fatalf("expected 1 chunk, got %d: %v", len(chunks), chunks)
	}
	if got, _ := chunks[0]["text"].(string); got != "Question: What is RAG?\tAnswer: Retrieval-augmented generation." {
		t.Fatalf("chunk = %q", got)
	}
}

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
	"encoding/json"
	"testing"

	"ragflow/internal/ingestion/component/schema"
)

const qaFigureBase64 = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="

func qaItemsChunks(t *testing.T, items []map[string]any, fileType string) []map[string]any {
	t.Helper()
	comp, err := NewQAChunker(map[string]any{"lang": "english"})
	if err != nil {
		t.Fatal(err)
	}
	out, err := comp.Invoke(t.Context(), nil, map[string]any{
		"name":      "qa.pdf",
		"file_type": fileType,
		"lang":      "english",
		"json":      items,
	})
	if err != nil {
		t.Fatal(err)
	}
	chunks, ok := schema.ChunkCarrierToMaps(out["chunks"])
	if !ok {
		t.Fatalf("chunks carrier = %#v", out["chunks"])
	}
	return chunks
}

func qaFigureItem(caption string, page int) map[string]any {
	return map[string]any{
		"doc_type_kwd": "image",
		"page_number":  page,
		"text":         caption,
		"image":        qaFigureBase64,
	}
}

func TestQAChunkerLabelledItemsPairAcrossFiguresAndPages(t *testing.T) {
	chunks := qaItemsChunks(t, []map[string]any{
		{
			"doc_type_kwd":   "text",
			"page_number":    1,
			"text":           "Question: What is shown?",
			"_pdf_positions": [][]int{{1, 10, 100, 10, 20}},
		},
		qaFigureItem("figure", 1),
		{
			"doc_type_kwd":   "text",
			"page_number":    2,
			"text":           "Answer: A circuit.",
			"_pdf_positions": [][]int{{2, 10, 100, 10, 20}},
		},
	}, "pdf")

	if len(chunks) != 1 {
		t.Fatalf("chunks = %d, want 1: %#v", len(chunks), chunks)
	}
	if got := chunks[0]["text"]; got != "Question: What is shown?\tAnswer: A circuit." {
		t.Fatalf("text = %q", got)
	}
	raw, err := json.Marshal(chunks[0]["_pdf_positions"])
	if err != nil {
		t.Fatal(err)
	}
	var rows [][]float64
	if err := json.Unmarshal(raw, &rows); err != nil {
		t.Fatalf("_pdf_positions = %v: %v", chunks[0]["_pdf_positions"], err)
	}
	if len(rows) != 2 || rows[0][0] != 1 || rows[1][0] != 2 {
		t.Fatalf("_pdf_positions = %v, want both source pages", rows)
	}
}

func TestQAChunkerLabelledItemsSkipFigureCaptions(t *testing.T) {
	chunks := qaItemsChunks(t, []map[string]any{
		{"doc_type_kwd": "text", "page_number": 1, "text": "Question: What is shown?"},
		qaFigureItem("Answer: a figure caption", 1),
		qaFigureItem("Figure 1: circuit", 1),
		{"doc_type_kwd": "text", "page_number": 2, "text": "Answer: A circuit."},
	}, "pdf")

	if len(chunks) != 1 {
		t.Fatalf("chunks = %d, want 1: %#v", len(chunks), chunks)
	}
	if got := chunks[0]["text"]; got != "Question: What is shown?\tAnswer: A circuit." {
		t.Fatalf("figure caption changed the pair: %q", got)
	}
}

func TestQAChunkerSecondQuestionDoesNotClaimFollowingAnswer(t *testing.T) {
	chunks := qaItemsChunks(t, []map[string]any{
		{"doc_type_kwd": "text", "page_number": 1, "text": "Question: First?"},
		qaFigureItem("figure 1", 1),
		{"doc_type_kwd": "text", "page_number": 1, "text": "Question: Second?"},
		qaFigureItem("figure 2", 1),
		{"doc_type_kwd": "text", "page_number": 2, "text": "Answer: Second answer."},
	}, "pdf")

	if len(chunks) != 1 {
		t.Fatalf("chunks = %d, want only the answered pair: %#v", len(chunks), chunks)
	}
	if got := chunks[0]["text"]; got != "Question: Second?\tAnswer: Second answer." {
		t.Fatalf("text = %q", got)
	}
}

func TestQAChunkerUnansweredLabelledQuestionIsDropped(t *testing.T) {
	chunks := qaItemsChunks(t, []map[string]any{
		{"doc_type_kwd": "text", "page_number": 1, "text": "Question: Unanswered?"},
		qaFigureItem("figure", 1),
	}, "pdf")
	if len(chunks) != 0 {
		t.Fatalf("chunks = %#v, want none", chunks)
	}
}

func TestQAChunkerDelimitedPairBeforeFigureStillPairs(t *testing.T) {
	for _, tc := range []struct {
		name     string
		fileType string
		text     string
	}{
		{"tab", "pdf", "What is shown?\tA circuit."},
		{"csv", "csv", "What is shown?,A circuit."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			chunks := qaItemsChunks(t, []map[string]any{
				{"doc_type_kwd": "text", "page_number": 1, "text": tc.text},
				qaFigureItem("figure", 1),
			}, tc.fileType)
			if len(chunks) != 1 {
				t.Fatalf("chunks = %d, want 1: %#v", len(chunks), chunks)
			}
			if got := chunks[0]["text"]; got != "Question: What is shown?\tAnswer: A circuit." {
				t.Fatalf("text = %q", got)
			}
		})
	}
}

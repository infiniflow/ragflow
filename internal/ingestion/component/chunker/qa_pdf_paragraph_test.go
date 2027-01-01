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
	"reflect"
	"testing"

	"ragflow/internal/ingestion/component"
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

func qaFigureBlocks(t *testing.T, strategy string, items ...map[string]any) []map[string]any {
	t.Helper()
	c, err := NewQAChunker(map[string]any{"lang": "english", schema.ImageStrategyKey: strategy})
	if err != nil {
		t.Fatal(err)
	}
	ctx := component.WithImageUploadRun(t.Context(), &component.ImageUploadRun{})
	out, err := c.Invoke(ctx, nil, map[string]any{"name": "qa.pdf", "file_type": "pdf", "json": items})
	if err != nil {
		t.Fatal(err)
	}
	return outputChunks(t, out)
}

func TestQAChunkerLabelledFigures(t *testing.T) {
	const question = "Question: What is shown?"
	const answer = "Answer: A circuit."
	for _, tc := range []struct {
		name                  string
		first, second, answer int
		caption1, caption2    string
	}{
		{"same page", 1, 1, 1, "first", "second"},
		{"before page break", 1, 1, 2, "first", "second"},
		{"both sides of page break", 1, 2, 2, "Q: caption", "Answer: caption"},
		{"before answer", 2, 2, 2, "first", "second"},
		{"figures on their own page", 2, 2, 3, "Q: caption", "Answer: caption"},
	} {
		box := func(page, top int) [][]int { return [][]int{{page, 0, 100, top, top + 10}} }
		items := []map[string]any{
			{"text": question, "_pdf_positions": box(1, 10), "positions": box(1, 10)},
			{"doc_type_kwd": "image", "image": pngBase64, "text": tc.caption1, "_pdf_positions": box(tc.first, 30)},
			{"doc_type_kwd": "image", "image": pngBase64, "text": tc.caption2, "_pdf_positions": box(tc.second, 50)},
			{"text": answer, "_pdf_positions": box(tc.answer, 70), "positions": box(tc.answer, 70)},
		}
		for _, mode := range []string{schema.ImageStandard, schema.ImageReferences} {
			t.Run(tc.name+"/"+mode, func(t *testing.T) {
				rows := qaFigureBlocks(t, mode, items...)
				if len(rows) != 1 || rows[0]["text"] != question+"\t"+answer {
					t.Fatalf("expected one pair without captions, got %v", rows)
				}
				want := [][]float64{{1, 0, 100, 10, 20}, {float64(tc.answer), 0, 100, 70, 80}}
				for _, key := range []string{"positions", "_pdf_positions"} {
					if !reflect.DeepEqual(rows[0][key], want) {
						t.Errorf("%s = %v, want %v", key, rows[0][key], want)
					}
				}
				figs, _ := rows[0][schema.ChunkFiguresKey].([]schema.ChunkFigure)
				if mode == schema.ImageStandard {
					if len(figs) != 0 {
						t.Errorf("unexpected references: %v", figs)
					}
					return
				}
				if len(figs) != 2 || figs[0].Source.Text != tc.caption1 || figs[1].Source.Text != tc.caption2 {
					t.Fatalf("expected both figures in reading order: %+v", figs)
				}
				for _, f := range figs {
					if f.Offset != len(question) {
						t.Errorf("%q anchored at %d, want %d", f.Source.Text, f.Offset, len(question))
					}
				}
			})
		}
	}
}

// Some PDF parsers emit figures after all the text, in a different
// order from the page boxes. The table's own image is not a QA figure.
func TestQAChunkerLabelledLateFigures(t *testing.T) {
	figure := func(caption string, top int) map[string]any {
		return map[string]any{"doc_type_kwd": "image", "image": pngBase64, "text": caption,
			"_pdf_positions": [][]int{{2, 0, 100, top, top + 10}}}
	}
	cell := figure("cell", 20)
	cell["parent_table_id"] = "table-1"
	rows := qaFigureBlocks(t, schema.ImageReferences,
		map[string]any{"text": "问：图中有什么？", "_pdf_positions": [][]int{{1, 0, 100, 10, 20}}},
		map[string]any{"text": "答：电路。", "_pdf_positions": [][]int{{3, 0, 100, 10, 20}}},
		figure("later", 40), cell, figure("earlier", 5),
	)
	if len(rows) != 2 || rows[0]["text"] != "Question: 图中有什么？\tAnswer: 电路。" || rows[1]["text"] != "cell" {
		t.Fatalf("unexpected QA and table image: %v", rows)
	}
	figs, _ := rows[0][schema.ChunkFiguresKey].([]schema.ChunkFigure)
	if len(figs) != 2 || figs[0].Source.Text != "earlier" || figs[1].Source.Text != "later" {
		t.Fatalf("wrong PDF reading order: %+v", figs)
	}
	for _, f := range figs {
		if f.Offset != len([]rune("Question: 图中有什么？")) {
			t.Errorf("wrong visible question length: %d", f.Offset)
		}
	}
}

func TestQAChunkerLabelledInlineFigure(t *testing.T) {
	// The answer also appears in the question. An explicit inline offset
	// still refers to the source question, even when a diagram follows it.
	rows := qaFigureBlocks(t, schema.ImageReferences,
		map[string]any{"text": "Q: red or blue?"},
		map[string]any{"doc_type_kwd": "image", "image": pngBase64, "text": "inline", "text_offset": 6},
		map[string]any{"doc_type_kwd": "image", "image": pngBase64, "text": "diagram"},
		map[string]any{"text": "A: red"},
	)
	if len(rows) != 1 {
		t.Fatalf("expected one pair, got %v", rows)
	}
	figs, _ := rows[0][schema.ChunkFiguresKey].([]schema.ChunkFigure)
	if len(figs) != 2 || figs[0].Offset != len("Question: red") || figs[1].Offset != len("Question: red or blue?") {
		t.Fatalf("wrong inline and diagram offsets: %+v", figs)
	}
}

// All diagrams attach to continuation blocks. PDF order still governs
// the figures, while the question text follows the parser's block order.
func TestQAChunkerLabelledAttachedFigureOrder(t *testing.T) {
	box := func(top int) [][]int { return [][]int{{1, 0, 100, top, top + 5}} }
	items := []map[string]any{
		{"text": "Q: Compare", "_pdf_positions": box(10)},
		{"text": "bottom", "_pdf_positions": box(70)},
		{"text": "top", "_pdf_positions": box(40)},
		{"text": "A: Done.", "_pdf_positions": box(100)},
		{"doc_type_kwd": "image", "text": "first", "image": pngBase64, "_pdf_positions": box(50)},
		{"doc_type_kwd": "image", "text": "second", "image": pngBase64, "_pdf_positions": box(80)},
	}
	rows := qaFigureBlocks(t, schema.ImageReferences, items...)
	if len(rows) != 1 || rows[0]["text"] != "Question: Compare\nbottom\ntop\tAnswer: Done." {
		t.Fatalf("expected one pair in parser text order, got %v", rows)
	}
	figs, _ := rows[0][schema.ChunkFiguresKey].([]schema.ChunkFigure)
	if len(figs) != 2 {
		t.Fatalf("got %d figures, want 2", len(figs))
	}
	if figs[0].Source.Text != "first" || figs[1].Source.Text != "second" {
		t.Fatalf("expected PDF order, got %q then %q", figs[0].Source.Text, figs[1].Source.Text)
	}
}

func TestQAChunkerLabelledInlineOwnership(t *testing.T) {
	t.Run("question continuation", func(t *testing.T) {
		const question = "Question: What is shown?\nSee this diagram here"
		rows := qaFigureBlocks(t, schema.ImageReferences,
			map[string]any{"text": "Q: What is shown?"},
			map[string]any{"text": "See this diagram here"},
			map[string]any{"doc_type_kwd": "image", "image": pngBase64, "text": "diagram", "text_offset": 4},
			map[string]any{"text": "A: A circuit."},
		)
		if len(rows) != 1 || rows[0]["text"] != question+"\tAnswer: A circuit." {
			t.Fatalf("expected one pair with its diagram, got %v", rows)
		}
		figs, _ := rows[0][schema.ChunkFiguresKey].([]schema.ChunkFigure)
		if len(figs) != 1 || figs[0].Offset != len(question) || figs[0].Leading {
			t.Fatalf("expected diagram at the question boundary, got %+v", figs)
		}
	})

	t.Run("answer also starts next question", func(t *testing.T) {
		rows := qaFigureBlocks(t, schema.ImageReferences,
			map[string]any{"text": "Q: First?"},
			map[string]any{"text": "A: One.\nQ: Second?"},
			map[string]any{"doc_type_kwd": "image", "image": pngBase64, "text": "diagram", "text_offset": 0},
			map[string]any{"text": "A: Two."},
		)
		if len(rows) != 2 || rows[0]["text"] != "Question: First?\tAnswer: One." || rows[1]["text"] != "Question: Second?\tAnswer: Two." {
			t.Fatalf("expected two pairs, got %v", rows)
		}
		first, _ := rows[0][schema.ChunkFiguresKey].([]schema.ChunkFigure)
		second, _ := rows[1][schema.ChunkFiguresKey].([]schema.ChunkFigure)
		if len(first) != 1 || first[0].Offset != len("Question: First?") || first[0].Leading || len(second) != 0 {
			t.Fatalf("only the first pair should own the diagram, got %+v and %+v", first, second)
		}
	})
}

// A parser item can end one answer and start the next question. The
// offsets are relative to the whole item, including the labels and newline.
func TestQAChunkerSharedBlockInlineFigures(t *testing.T) {
	for _, tc := range []struct {
		name, block, answerPrefix, questionPrefix string
		wantFirst, wantSecond                     string
	}{
		{"shared block", "A: red blue.\nQ: Second?", "A: red ", "A: red blue.\nQ: S",
			"Question: First?\tAnswer: red ", "Question: S"},
		{"repeated Unicode text", "答：图🙂例。\n问：图🙂例。", "答：图🙂", "答：图🙂例。\n问：图",
			"Question: First?\tAnswer: 图🙂", "Question: 图"},
		{"wrapped and padded", " A: red  \r\n  blue.\n  Q: Next?", " A: red  \r\n  bl", " A: red  \r\n  blue.\n  Q: N",
			"Question: First?\tAnswer: red\nbl", "Question: N"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			inline := func(label, prefix string) map[string]any {
				return map[string]any{"doc_type_kwd": "image", "image": pngBase64, "text": label, "text_offset": len([]rune(prefix))}
			}
			rows := qaFigureBlocks(t, schema.ImageReferences,
				map[string]any{"text": "Q: First?"},
				map[string]any{"text": tc.block},
				inline("answer", tc.answerPrefix), inline("question", tc.questionPrefix),
				map[string]any{"text": "A: Two."},
			)
			if len(rows) != 2 {
				t.Fatalf("got %d chunks, want two pairs", len(rows))
			}
			check := func(row map[string]any, caption, prefix string) {
				t.Helper()
				figs, _ := row[schema.ChunkFiguresKey].([]schema.ChunkFigure)
				if len(figs) != 1 {
					t.Errorf("%q owns %d figures, want only %q", row["text"], len(figs), caption)
					return
				}
				if f := figs[0]; f.Source.Text != caption || f.Offset != len([]rune(prefix)) {
					t.Errorf("got %q at %d, want %q after %q", f.Source.Text, f.Offset, caption, prefix)
				}
			}
			check(rows[0], "answer", tc.wantFirst)
			check(rows[1], "question", tc.wantSecond)
		})
	}
}

func TestQAChunkerUnansweredInlineFigure(t *testing.T) {
	rows := qaFigureBlocks(t, schema.ImageReferences,
		map[string]any{"text": "Q: No answer?\nQ: Second?"},
		map[string]any{"doc_type_kwd": "image", "image": pngBase64, "text": "unclaimed", "text_offset": 6},
		map[string]any{"text": "A: Yes."},
	)
	if len(rows) != 2 || rows[0]["text"] != "Question: Second?\tAnswer: Yes." || rows[1]["text"] != "unclaimed" {
		t.Fatalf("expected a pair and a standalone diagram, got %v", rows)
	}
	if figs, _ := rows[0][schema.ChunkFiguresKey].([]schema.ChunkFigure); len(figs) != 0 {
		t.Fatalf("second question claimed the unanswered question's figure: %+v", figs)
	}
}

func TestQAChunkerUnansweredFigure(t *testing.T) {
	rows := qaFigureBlocks(t, schema.ImageReferences,
		map[string]any{"text": "Q: Unanswered?", "page_number": 1},
		map[string]any{"doc_type_kwd": "image", "text": "unclaimed", "image": pngBase64, "page_number": 2},
		map[string]any{"text": "Q: Second?", "page_number": 2},
		map[string]any{"doc_type_kwd": "image", "text": "diagram", "image": pngBase64, "page_number": 3},
		map[string]any{"text": "A: Yes.", "page_number": 3},
		map[string]any{"doc_type_kwd": "image", "text": "after", "image": pngBase64, "page_number": 3},
	)
	if len(rows) != 3 || rows[0]["text"] != "unclaimed" || rows[1]["text"] != "Question: Second?\tAnswer: Yes." || rows[2]["text"] != "after" {
		t.Fatalf("expected standalone image, second pair, standalone image: %v", rows)
	}
	if figs, _ := rows[1][schema.ChunkFiguresKey].([]schema.ChunkFigure); len(figs) != 1 || figs[0].Source.Text != "diagram" {
		t.Fatalf("wrong figures for the second pair: %+v", figs)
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

// A comma inside a labelled question is punctuation, not a CSV delimiter:
// the labelled blocks must win over comma splitting, or the question is cut
// at the comma and the answer block is dropped. The chunk also carries the
// positions of the question, answer and continuation blocks, not just the
// question's.
func TestQAChunker_LabelledBlocksWithComma(t *testing.T) {
	comp, err := NewQAChunker(map[string]any{"lang": "english"})
	if err != nil {
		t.Fatal(err)
	}
	inputs := map[string]any{
		"name":      "qa.pdf",
		"file_type": "pdf",
		"json": []map[string]any{
			{"text": "Question: What is RAG, and why?", "doc_type_kwd": "text",
				"_pdf_positions": [][]int{{1, 10, 110, 20, 40}}, "positions": [][]int{{1, 10, 110, 20, 40}}},
			{"text": "Answer: Retrieval-augmented generation, with citations.", "doc_type_kwd": "text",
				"_pdf_positions": [][]int{{1, 10, 110, 50, 70}}, "positions": [][]int{{1, 10, 110, 50, 70}}},
			{"text": "It grounds answers, too.", "doc_type_kwd": "text",
				"_pdf_positions": [][]int{{2, 10, 110, 20, 40}}, "positions": [][]int{{2, 10, 110, 20, 40}}},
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
	want := "Question: What is RAG, and why?\tAnswer: Retrieval-augmented generation, with citations.\nIt grounds answers, too."
	if got, _ := chunks[0]["text"].(string); got != want {
		t.Fatalf("chunk = %q, want %q", got, want)
	}
	for _, key := range []string{"_pdf_positions", "positions"} {
		rows, ok := chunks[0][key].([][]float64)
		if !ok || len(rows) != 3 {
			t.Fatalf("%s = %v, want 3 rows (question, answer, continuation)", key, chunks[0][key])
		}
	}
}

// Tab-delimited rows keep working, including rows whose fields carry the
// labels themselves: a labelled line with a TAB is a delimiter row, not a
// labelled block pair.
func TestQAChunker_TabDelimitedRowsStillPair(t *testing.T) {
	comp, err := NewQAChunker(map[string]any{"lang": "english"})
	if err != nil {
		t.Fatal(err)
	}
	inputs := map[string]any{
		"name":      "qa.txt",
		"file_type": "txt",
		"json": []map[string]any{
			{"text": "Question: What is RAG, and why?\tAnswer: Retrieval-augmented generation.\nWhat is a chunk, then?\tA slice of a document.", "doc_type_kwd": "text"},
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
		"Question: What is RAG, and why?\tAnswer: Retrieval-augmented generation.",
		"Question: What is a chunk, then?\tAnswer: A slice of a document.",
	}
	for i, w := range want {
		if got, _ := chunks[i]["text"].(string); got != w {
			t.Fatalf("chunk %d = %q, want %q", i, got, w)
		}
	}
}

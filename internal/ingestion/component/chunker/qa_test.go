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
	"strings"
	"testing"

	"ragflow/internal/agent/runtime"
	"ragflow/internal/entity"
	"ragflow/internal/ingestion/component/schema"
	"ragflow/internal/parser/tableutil"
)

// mustTableData parses markup into the structured TableData contract a
// post-migration producer emits, failing the test on error.
func mustTableData(t *testing.T, html string) *entity.TableData {
	t.Helper()
	td, err := tableutil.ParseTableHTML(html)
	if err != nil {
		t.Fatalf("ParseTableHTML(%q): %v", html, err)
	}
	return td
}

func TestQAChunker_Registered(t *testing.T) {
	factory, _, _, ok := runtime.DefaultRegistry.Lookup("QAChunker")
	if !ok {
		t.Fatal("QAChunker not found in registry")
	}
	comp, err := factory("QAChunker", nil)
	if err != nil {
		t.Fatalf("factory failed: %v", err)
	}
	if comp == nil {
		t.Fatal("component is nil")
	}
}

func TestQAChunker_DelimiterTab(t *testing.T) {
	comp, err := NewQAChunker(map[string]any{"lang": "english"})
	if err != nil {
		t.Fatal(err)
	}
	inputs := map[string]any{
		"name": "test.txt",
		"json": []map[string]any{{"text": "What is Go?\tGo is a programming language.", "doc_type_kwd": "text"}},
	}
	out, err := comp.Invoke(t.Context(), nil, inputs)
	if err != nil {
		t.Fatalf("Invoke failed: %v", err)
	}
	chunks, _ := schema.ChunkCarrierToMaps(out["chunks"])
	if len(chunks) != 1 {
		t.Fatalf("expected 1 chunk, got %d", len(chunks))
	}
	chunk := chunks[0]
	cww, _ := chunk["text"].(string)
	if cww != "Question: What is Go?\tAnswer: Go is a programming language." {
		t.Fatalf("unexpected content: %q", cww)
	}
}

func TestQAChunker_DelimiterComma(t *testing.T) {
	comp, err := NewQAChunker(map[string]any{"lang": "english"})
	if err != nil {
		t.Fatal(err)
	}
	inputs := map[string]any{
		"name": "test.csv",
		"json": []map[string]any{{"text": "What is Rust?,Rust is a systems language.", "doc_type_kwd": "text"}},
	}
	out, err := comp.Invoke(t.Context(), nil, inputs)
	if err != nil {
		t.Fatalf("Invoke failed: %v", err)
	}
	chunks, _ := schema.ChunkCarrierToMaps(out["chunks"])
	if len(chunks) != 1 {
		t.Fatalf("expected 1 chunk, got %d", len(chunks))
	}
	chunk := chunks[0]
	cww, _ := chunk["text"].(string)
	if cww != "Question: What is Rust?\tAnswer: Rust is a systems language." {
		t.Fatalf("unexpected content: %q", cww)
	}
}

// TestQAChunker_QuotedCommaCSVKeepsPairs covers a comma-separated text Q&A file
// whose fields are quoted and contain commas — the shape a CSV export produces
// when the questions themselves contain punctuation. Python decides the
// delimiter with csv_pair_delimiter: a file with no TAB is comma separated, read
// with csv.reader so quoting is honoured. The Go port counted lines that split
// into exactly two on a raw "," split, so every quoted row counted as neither
// comma nor tab separated and the file fell through to the TAB reader, which
// found one field per line and produced no chunks at all.
func TestQAChunker_QuotedCommaCSVKeepsPairs(t *testing.T) {
	comp, err := NewQAChunker(map[string]any{"lang": "english"})
	if err != nil {
		t.Fatal(err)
	}
	inputs := map[string]any{
		"name": "faq.txt",
		"json": []map[string]any{{"text": "\"What is Go, really?\",\"Go is a compiled language.\"\n" +
			"\"What is Rust, really?\",\"Rust is a systems language.\"\n", "doc_type_kwd": "text"}},
	}
	out, err := comp.Invoke(t.Context(), nil, inputs)
	if err != nil {
		t.Fatalf("Invoke failed: %v", err)
	}
	chunks, _ := schema.ChunkCarrierToMaps(out["chunks"])
	if len(chunks) != 2 {
		t.Fatalf("expected 2 chunks, got %d: %v", len(chunks), chunks)
	}
	first, _ := chunks[0]["text"].(string)
	if first != "Question: What is Go, really?\tAnswer: Go is a compiled language." {
		t.Fatalf("unexpected first chunk: %q", first)
	}
}

func TestQAChunker_QuotedMultilineCSVKeepsPairs(t *testing.T) {
	// A quoted field may span physical lines while another field carries a TAB.
	// Delimiter detection reads the payload as one CSV stream, as the extractor
	// does, so the file stays comma separated and every pair survives.
	comp, err := NewQAChunker(map[string]any{"lang": "english"})
	if err != nil {
		t.Fatal(err)
	}
	inputs := map[string]any{
		"name": "faq.txt",
		"json": []map[string]any{{"text": "\"Q1\",\"first line\nsecond line\"\n" +
			"\"Q2\",\"plain\"\n" +
			"\"Q3\",\"has\ttab\"\n", "doc_type_kwd": "text"}},
	}
	out, err := comp.Invoke(t.Context(), nil, inputs)
	if err != nil {
		t.Fatalf("Invoke failed: %v", err)
	}
	chunks, _ := schema.ChunkCarrierToMaps(out["chunks"])
	if len(chunks) != 3 {
		t.Fatalf("expected 3 chunks, got %d: %v", len(chunks), chunks)
	}
	first, _ := chunks[0]["text"].(string)
	if first != "Question: Q1\tAnswer: first line\nsecond line" {
		t.Fatalf("unexpected first chunk: %q", first)
	}
	last, _ := chunks[2]["text"].(string)
	if last != "Question: Q3\tAnswer: has\ttab" {
		t.Fatalf("unexpected last chunk: %q", last)
	}
}

func TestQAChunker_HTMLTable(t *testing.T) {
	comp, err := NewQAChunker(nil)
	if err != nil {
		t.Fatal(err)
	}
	inputs := map[string]any{
		"name": "test.xlsx",
		"json": []map[string]any{{"table": mustTableData(t, "<table><tr><td>Q1</td><td>A1</td></tr><tr><td>Q2</td><td>A2</td></tr></table>"), "doc_type_kwd": "table"}},
	}
	out, err := comp.Invoke(t.Context(), nil, inputs)
	if err != nil {
		t.Fatalf("Invoke failed: %v", err)
	}
	chunks, _ := schema.ChunkCarrierToMaps(out["chunks"])
	if len(chunks) != 2 {
		t.Fatalf("expected 2 chunks, got %d", len(chunks))
	}
}

func TestQAChunker_CSVStrictPairRejectsThreeCells(t *testing.T) {
	comp, err := NewQAChunker(map[string]any{"lang": "english"})
	if err != nil {
		t.Fatal(err)
	}
	inputs := map[string]any{
		"name": "test.CSV",
		"json": []map[string]any{{"table": mustTableData(t, "<table><tr><td>question</td><td></td><td>extra</td></tr></table>"), "doc_type_kwd": "table"}},
	}
	out, err := comp.Invoke(t.Context(), nil, inputs)
	if err != nil {
		t.Fatalf("Invoke failed: %v", err)
	}
	chunks, _ := schema.ChunkCarrierToMaps(out["chunks"])
	if len(chunks) != 0 {
		t.Fatalf("expected 0 chunks, got %d", len(chunks))
	}
}

func TestQAChunker_CSVStrictPairAcceptsTwoCells(t *testing.T) {
	comp, err := NewQAChunker(map[string]any{"lang": "english"})
	if err != nil {
		t.Fatal(err)
	}
	inputs := map[string]any{
		"name": "test.csv",
		"json": []map[string]any{{"table": mustTableData(t, "<table><tr><td>question</td><td>answer</td></tr></table>"), "doc_type_kwd": "table"}},
	}
	out, err := comp.Invoke(t.Context(), nil, inputs)
	if err != nil {
		t.Fatalf("Invoke failed: %v", err)
	}
	chunks, _ := schema.ChunkCarrierToMaps(out["chunks"])
	if len(chunks) != 1 {
		t.Fatalf("expected 1 chunk, got %d", len(chunks))
	}
	cww, _ := chunks[0]["text"].(string)
	if cww != "Question: question\tAnswer: answer" {
		t.Fatalf("unexpected content: %q", cww)
	}
}

func TestQAChunker_JSONCSVNameUsesStrictRowShapeWithoutFileType(t *testing.T) {
	comp, err := NewQAChunker(map[string]any{"lang": "english"})
	if err != nil {
		t.Fatal(err)
	}
	inputs := map[string]any{
		"name":          "questions.csv",
		"output_format": "json",
		"json": []map[string]any{{
			"text":         "<table><tr><td>question</td><td></td><td>unexpected</td></tr></table>",
			"doc_type_kwd": "table",
		}},
	}
	out, err := comp.Invoke(t.Context(), nil, inputs)
	if err != nil {
		t.Fatalf("Invoke failed: %v", err)
	}
	chunks, _ := schema.ChunkCarrierToMaps(out["chunks"])
	if len(chunks) != 0 {
		t.Fatalf("chunks = %#v, want malformed CSV row rejected", chunks)
	}
}

// Non-CSV names keep the old "first two non-empty cells" rule on the HTML
// table path. Since #18800 an .xlsx file reaches the chunker as "json", not
// "html", so this covers the shared HTML branch and not the XLSX pipeline.
func TestQAChunker_NonCSVHTMLThreeCellsKeepsFirstTwo(t *testing.T) {
	comp, err := NewQAChunker(map[string]any{"lang": "english"})
	if err != nil {
		t.Fatal(err)
	}
	inputs := map[string]any{
		"name": "test.xls",
		"json": []map[string]any{{"table": mustTableData(t, "<table><tr><td>question</td><td></td><td>extra</td></tr></table>"), "doc_type_kwd": "table"}},
	}
	out, err := comp.Invoke(t.Context(), nil, inputs)
	if err != nil {
		t.Fatalf("Invoke failed: %v", err)
	}
	chunks, _ := schema.ChunkCarrierToMaps(out["chunks"])
	if len(chunks) != 1 {
		t.Fatalf("expected 1 chunk, got %d", len(chunks))
	}
	cww, _ := chunks[0]["text"].(string)
	if cww != "Question: question\tAnswer: extra" {
		t.Fatalf("unexpected content: %q", cww)
	}
}

func TestQAChunker_RmQAPrefix(t *testing.T) {
	comp, err := NewQAChunker(map[string]any{"lang": "english"})
	if err != nil {
		t.Fatal(err)
	}
	inputs := map[string]any{
		"name": "test.txt",
		"json": []map[string]any{{"text": "Question: What is Go?\tAnswer: Go is a language.", "doc_type_kwd": "text"}},
	}
	out, err := comp.Invoke(t.Context(), nil, inputs)
	if err != nil {
		t.Fatalf("Invoke failed: %v", err)
	}
	chunks, _ := schema.ChunkCarrierToMaps(out["chunks"])
	cww, _ := chunks[0]["text"].(string)
	if cww != "Question: What is Go?\tAnswer: Go is a language." {
		t.Fatalf("prefix not stripped: %q", cww)
	}
}

func TestQAChunker_Empty(t *testing.T) {
	comp, err := NewQAChunker(nil)
	if err != nil {
		t.Fatal(err)
	}
	inputs := map[string]any{
		"name": "empty.txt",
		"json": []map[string]any{{"text": "", "doc_type_kwd": "text"}},
	}
	out, err := comp.Invoke(t.Context(), nil, inputs)
	if err != nil {
		t.Fatalf("Invoke failed: %v", err)
	}
	chunks, _ := schema.ChunkCarrierToMaps(out["chunks"])
	if len(chunks) != 0 {
		t.Fatalf("expected 0 chunks, got %d", len(chunks))
	}
}

func TestQAChunker_CaseInsensitivePrefix(t *testing.T) {
	comp, err := NewQAChunker(map[string]any{"lang": "english"})
	if err != nil {
		t.Fatal(err)
	}
	inputs := map[string]any{
		"name": "test.txt",
		"json": []map[string]any{{"text": "QUESTION: Hello\tANSWER: World", "doc_type_kwd": "text"}},
	}
	out, err := comp.Invoke(t.Context(), nil, inputs)
	if err != nil {
		t.Fatalf("Invoke failed: %v", err)
	}
	chunks, _ := schema.ChunkCarrierToMaps(out["chunks"])
	if len(chunks) != 1 {
		t.Fatalf("expected 1 chunk, got %d", len(chunks))
	}
	cww, _ := chunks[0]["text"].(string)
	if cww != "Question: Hello\tAnswer: World" {
		t.Fatalf("case-insensitive prefix not stripped: %q", cww)
	}
}

func TestQAChunker_PrefixSpaceSeparatorStrips(t *testing.T) {
	comp, err := NewQAChunker(map[string]any{"lang": "english"})
	if err != nil {
		t.Fatal(err)
	}
	inputs := map[string]any{
		"name": "test.txt",
		"json": []map[string]any{{"text": "A language model is useful\tQ How does it work", "doc_type_kwd": "text"}},
	}
	out, err := comp.Invoke(t.Context(), nil, inputs)
	if err != nil {
		t.Fatalf("Invoke failed: %v", err)
	}
	chunks, _ := schema.ChunkCarrierToMaps(out["chunks"])
	if len(chunks) != 1 {
		t.Fatalf("expected 1 chunk, got %d", len(chunks))
	}
	cww, _ := chunks[0]["text"].(string)
	// Python qa.py:241 uses `[\t:： ]+`, so a space is a valid separator:
	// a leading "A"/"Q" followed by a space is stripped.
	if cww != "Question: language model is useful\tAnswer: How does it work" {
		t.Fatalf("space-separator prefix not stripped: %q", cww)
	}
}

func TestQAChunker_ChineseLang(t *testing.T) {
	comp, err := NewQAChunker(map[string]any{"lang": "Chinese"})
	if err != nil {
		t.Fatal(err)
	}
	inputs := map[string]any{
		"name": "test.txt",
		"json": []map[string]any{{"text": "什么是Go？\tGo是一种编程语言。", "doc_type_kwd": "text"}},
	}
	out, err := comp.Invoke(t.Context(), nil, inputs)
	if err != nil {
		t.Fatalf("Invoke failed: %v", err)
	}
	chunks, _ := schema.ChunkCarrierToMaps(out["chunks"])
	if len(chunks) != 1 {
		t.Fatalf("expected 1 chunk, got %d", len(chunks))
	}
	cww, _ := chunks[0]["text"].(string)
	if want := "问题：什么是Go？\t回答：Go是一种编程语言。"; cww != want {
		t.Fatalf("unexpected content: %q, want %q", cww, want)
	}
}

func TestQAChunker_XLSXJSONRegression(t *testing.T) {
	comp, err := NewQAChunker(map[string]any{"lang": "english"})
	if err != nil {
		t.Fatal(err)
	}
	inputs := map[string]any{
		"name":          "qa.xlsx",
		"output_format": "json",
		"json": []map[string]any{
			{
				"table":        mustTableData(t, "<table><caption>Sheet1</caption><tr><th>question</th><th>answer</th></tr><tr><td>What is RAGFlow?</td><td>A RAG engine.</td></tr><tr><td>Where are the docs?</td><td>On the website.</td></tr></table>"),
				"doc_type_kwd": "table",
			},
		},
	}
	out, err := comp.Invoke(t.Context(), nil, inputs)
	if err != nil {
		t.Fatalf("Invoke failed: %v", err)
	}
	chunks, _ := schema.ChunkCarrierToMaps(out["chunks"])
	if len(chunks) != 3 {
		t.Fatalf("expected 3 chunks, got %d", len(chunks))
	}
	expected := []string{
		"Question: question\tAnswer: answer",
		// rmQAPrefix strips a leading "A " answer marker from "A RAG engine."
		"Question: What is RAGFlow?\tAnswer: RAG engine.",
		"Question: Where are the docs?\tAnswer: On the website.",
	}
	for i, want := range expected {
		cww, _ := chunks[i]["text"].(string)
		if cww != want {
			t.Fatalf("chunk[%d] text = %q, want %q", i, cww, want)
		}
	}
}

func TestQAChunkerSpreadsheetWireTreatsFirstRowAsQAData(t *testing.T) {
	comp, err := NewQAChunker(map[string]any{"lang": "english"})
	if err != nil {
		t.Fatal(err)
	}
	out, err := comp.Invoke(t.Context(), nil, map[string]any{
		"name":          "orders.xlsx",
		"file_type":     "xlsx",
		"output_format": "json",
		"json": []map[string]any{
			spreadsheetSegmentItem("Sheet1", []string{"ID", "Status"}, [][]string{{"A-100", "paid"}}, 1, 2),
		},
	})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	chunks, ok := schema.ChunkCarrierToMaps(out["chunks"])
	if !ok || len(chunks) != 2 {
		t.Fatalf("chunks = %#v, want both QA rows", out["chunks"])
	}
	if got, _ := chunks[0]["text"].(string); got != "Question: ID\tAnswer: Status" {
		t.Fatalf("first-row QA = %q", got)
	}
	if got, _ := chunks[1]["text"].(string); got != "Question: A-100\tAnswer: paid" {
		t.Fatalf("second-row QA = %q", got)
	}
	// top_int keeps the legacy 0-based record index: rowStart - 1.
	for i, want := range []any{float64(0), float64(1)} {
		top, _ := chunks[i]["top_int"].([]any)
		if len(top) != 1 || top[0] != want {
			t.Errorf("chunk[%d] top_int = %v, want [%v]", i, chunks[i]["top_int"], want)
		}
	}
	// R1: each pair carries only its own row's tuple, not the segment matrix.
	for i, wantRow := range []float64{1, 2} {
		raw, _ := json.Marshal(chunks[i]["positions"])
		var matrix [][]float64
		if err := json.Unmarshal(raw, &matrix); err != nil {
			t.Fatalf("chunk[%d] positions = %v: %v", i, chunks[i]["positions"], err)
		}
		if len(matrix) != 1 {
			t.Fatalf("chunk[%d] positions = %v, want one tuple", i, chunks[i]["positions"])
		}
		if tuple := matrix[0]; len(tuple) != 5 || tuple[1] != wantRow {
			t.Errorf("chunk[%d] tuple = %v, want rowStart %v", i, tuple, wantRow)
		}
	}
}

// TestQAChunker_PlainTablePayloadNotSwallowed: a doc_type:"table" item whose
// payload is plain delimited text (the shape of a PDF table item) used to
// enter the HTML table extractor, find no <tr>, and lose every pair silently.
// Routing on what the row walker can read sends it to the text extractor
// instead.
func TestQAChunker_PlainTablePayloadNotSwallowed(t *testing.T) {
	items := []schema.ChunkDoc{
		{Text: "what is it\tit is a thing\nwho comes\tbob", DocType: "table"},
	}
	pairs := extractQAJSON(items, "")
	if len(pairs) != 2 {
		t.Fatalf("got %d pairs, want 2 (plain payload under a table label must still yield pairs)", len(pairs))
	}
	if pairs[0].Question != "what is it" || pairs[0].Answer != "it is a thing" {
		t.Errorf("pair0 = %q/%q", pairs[0].Question, pairs[0].Answer)
	}
}

// TestQAChunker_TextLabelledHTMLTableReadAsTable documents the accepted
// non-monotonic side of payload routing: a text-labelled block that
// genuinely holds table markup is now read as a table.
func TestQAChunker_TextLabelledHTMLTableReadAsTable(t *testing.T) {
	items := []schema.ChunkDoc{
		{TableData: mustTableData(t, "<table><tr><td>q1</td><td>a1</td></tr><tr><td>q2</td><td>a2</td></tr></table>"), DocType: "text"},
	}
	pairs := extractQAJSON(items, "")
	if len(pairs) != 2 {
		t.Fatalf("got %d pairs, want 2", len(pairs))
	}
	if pairs[1].Question != "q2" || pairs[1].Answer != "a2" {
		t.Errorf("pair1 = %q/%q", pairs[1].Question, pairs[1].Answer)
	}
}

// TestQAChunker_RowlessTableTextStaysProse: text that merely opens with
// "<table" — a table element without rows, or a "<tableau>" token — must
// stay on the prose path. The table extractor would find nothing to pair
// there, so routing it by prefix alone would silently turn readable text
// into zero pairs.
func TestQAChunker_RowlessTableTextStaysProse(t *testing.T) {
	items := []schema.ChunkDoc{
		{Text: "<table><caption>schema</caption></table>\nwhat is it\tit is a thing", DocType: "table"},
		{Text: "<tableau>\nwhat is it\tit is a thing", DocType: "table"},
	}
	pairs := extractQAJSON(items, "")
	if len(pairs) != 2 {
		t.Fatalf("got %d pairs, want one from each item via the prose path", len(pairs))
	}
	for i, pair := range pairs {
		if pair.Question != "what is it" || pair.Answer != "it is a thing" {
			t.Errorf("pair%d = %q/%q", i, pair.Question, pair.Answer)
		}
	}
}

// TestQAChunkerPositionsRequireSpreadsheetIdentityAndFiveFields: a positions
// matrix is read as per-row spreadsheet tuples only when the item carries
// spreadsheet identity and every tuple has the five wire fields. A short tuple
// must not panic the pair builder, and a matrix without identity must not move
// the row numbers (PDF items write layout boxes into the same field).
func TestQAChunkerPositionsRequireSpreadsheetIdentityAndFiveFields(t *testing.T) {
	table := "<table><tr><th>q</th><th>a</th></tr></table>"
	cases := []struct {
		name       string
		positions  string
		sheetIndex *int
		wantRowNum int
	}{
		{"aligned sheet matrix", `[[1,5,5,1,2]]`, intPtr(1), 4},
		{"short tuple", `[[1]]`, intPtr(1), 0},
		{"sheet matrix without identity", `[[1,5,5,1,2]]`, nil, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			item := schema.ChunkDoc{
				TableData:  mustTableData(t, table),
				DocType:    "table",
				Positions:  json.RawMessage(tc.positions),
				SheetIndex: tc.sheetIndex,
			}
			pairs := extractQAJSON([]schema.ChunkDoc{item}, "")
			if len(pairs) != 1 {
				t.Fatalf("got %d pairs, want 1", len(pairs))
			}
			if pairs[0].RowNum != tc.wantRowNum {
				t.Errorf("RowNum = %d, want %d", pairs[0].RowNum, tc.wantRowNum)
			}
		})
	}
}

// TestQAChunkerLabelledPDFBlocksPairAcrossItems is issue #23118: a PDF parser
// hands over one item per layout block, so "问题：…" and its "回答：…" arrive as
// separate items whose text holds no delimiter. Every per-item extractor found
// nothing and the document chunked to zero pairs.
func TestQAChunkerLabelledPDFBlocksPairAcrossItems(t *testing.T) {
	items := []schema.ChunkDoc{
		{Text: "问题：什么是RAG？", DocType: "text"},
		{Text: "回答：检索增强生成。", DocType: "text"},
		{Text: "问题：RAG 有什么用？", DocType: "text"},
		{Text: "回答：减少幻觉。", DocType: "text"},
	}
	pairs := extractQAJSON(items, "pdf")
	if len(pairs) != 2 {
		t.Fatalf("got %d pairs, want 2", len(pairs))
	}
	// The pair keeps the label the parser read; invoke strips it once.
	if pairs[0].Question != "问题：什么是RAG？" || pairs[0].Answer != "回答：检索增强生成。" {
		t.Errorf("pair0 = %q/%q", pairs[0].Question, pairs[0].Answer)
	}
	if pairs[1].Question != "问题：RAG 有什么用？" || pairs[1].Answer != "回答：减少幻觉。" {
		t.Errorf("pair1 = %q/%q", pairs[1].Question, pairs[1].Answer)
	}
}

// TestQAChunkerLabelledProseContinuation: an unlabelled line below an answer
// belongs to that answer, and a question that never gets an answer yields no
// pair instead of an empty one.
func TestQAChunkerLabelledProseContinuation(t *testing.T) {
	items := []schema.ChunkDoc{
		{Text: "Question: what is RAG?", DocType: "text"},
		{Text: "Answer: retrieval augmented generation.\r", DocType: "text"},
		{Text: "It grounds the model in retrieved text.\r", DocType: "text"},
		{Text: "Question: unanswered?", DocType: "text"},
	}
	pairs := extractQAJSON(items, "pdf")
	if len(pairs) != 1 {
		t.Fatalf("got %d pairs, want 1", len(pairs))
	}
	want := "Answer: retrieval augmented generation.\nIt grounds the model in retrieved text."
	if pairs[0].Question != "Question: what is RAG?" || pairs[0].Answer != want {
		t.Errorf("pair0 = %q/%q, want %q", pairs[0].Question, pairs[0].Answer, want)
	}
}

// TestQAChunkerLabelledProseNeedsAnAnswerLabel: an unlabelled line below a
// question is not its answer. A page footer under an unanswered question must
// not turn into a pair.
func TestQAChunkerLabelledProseNeedsAnAnswerLabel(t *testing.T) {
	items := []schema.ChunkDoc{
		{Text: "Question: what is RAG?", DocType: "text"},
		{Text: "Page 2", DocType: "text"},
	}
	if pairs := extractQAJSON(items, "pdf"); len(pairs) != 0 {
		t.Fatalf("got %d pairs, want 0: %q", len(pairs), pairs[0].Answer)
	}
}

// TestQAChunkerLabelledProseNeedsALabel: a payload without a Q/A label is
// prose, not a pair, so an unstructured PDF still reports zero pairs instead
// of swallowing the first block as a question.
func TestQAChunkerLabelledProseNeedsALabel(t *testing.T) {
	items := []schema.ChunkDoc{
		{Text: "RAG grounds the model in retrieved text.", DocType: "text"},
		{Text: "A dog is an animal.", DocType: "text"},
	}
	if pairs := extractQAJSON(items, "pdf"); len(pairs) != 0 {
		t.Fatalf("got %d pairs, want 0", len(pairs))
	}
}

// TestQAChunkerLabelledProseKeepsSourcePositions: the pair carries the layout
// boxes of both contributing blocks, so a hit can still be highlighted in the
// PDF it came from.
func TestQAChunkerLabelledProseKeepsSourcePositions(t *testing.T) {
	items := []schema.ChunkDoc{
		{Text: "问题：什么是RAG？", DocType: "text", PDFPositions: json.RawMessage("[[1,10,10,100,20]]")},
		{Text: "回答：检索增强生成。", DocType: "text", PDFPositions: json.RawMessage("[[2,10,30,100,40]]")},
	}
	pairs := extractQAJSON(items, "pdf")
	if len(pairs) != 1 {
		t.Fatalf("got %d pairs, want 1", len(pairs))
	}
	var matrix [][]float64
	if err := json.Unmarshal(pairs[0].PDFPositions, &matrix); err != nil {
		t.Fatalf("_pdf_positions = %s: %v", pairs[0].PDFPositions, err)
	}
	if len(matrix) != 2 || matrix[0][0] != 1 || matrix[1][0] != 2 {
		t.Errorf("_pdf_positions = %v, want both source boxes", matrix)
	}
}

// TestQAChunkerDelimitedPayloadStaysDelimited: a payload the delimiter walker
// can read keeps its own pairing and never reaches the labelled accumulator,
// so a stray "Q:" line cannot regroup a tab table.
func TestQAChunkerDelimitedPayloadStaysDelimited(t *testing.T) {
	items := []schema.ChunkDoc{
		{Text: "Q: first\tA: one\nQ: second\tA: two", DocType: "text"},
	}
	pairs := extractQAJSON(items, "")
	if len(pairs) != 2 {
		t.Fatalf("got %d pairs, want 2", len(pairs))
	}
	// extractQAJSON keeps the raw cell text; invoke strips the Q/A prefix.
	if pairs[1].Question != "Q: second" || pairs[1].Answer != "A: two" {
		t.Errorf("pair1 = %q/%q", pairs[1].Question, pairs[1].Answer)
	}
}

// TestQAChunkerLabelledAnswerKeepsCommas: an answer that reads as two CSV
// fields stays one answer. The label decides the shape of the block, not the
// punctuation inside it.
func TestQAChunkerLabelledAnswerKeepsCommas(t *testing.T) {
	items := []schema.ChunkDoc{
		{Text: "Question: what is RAG?", DocType: "text"},
		{Text: "Answer: retrieval, generation.", DocType: "text"},
	}
	pairs := extractQAJSON(items, "pdf")
	if len(pairs) != 1 {
		t.Fatalf("got %d pairs, want 1", len(pairs))
	}
	if pairs[0].Question != "Question: what is RAG?" || pairs[0].Answer != "Answer: retrieval, generation." {
		t.Errorf("pair0 = %q/%q", pairs[0].Question, pairs[0].Answer)
	}
}

// TestQAChunkerLabelledProseChunkKeepsOneLabel: the label the accumulator
// keeps on the pair is stripped exactly once when the chunk text is built, so
// the question is neither doubled nor eaten down to its leading article, and
// the label never reaches content_ltks.
func TestQAChunkerLabelledProseChunkKeepsOneLabel(t *testing.T) {
	comp, err := NewQAChunker(map[string]any{"lang": "english"})
	if err != nil {
		t.Fatal(err)
	}
	inputs := map[string]any{
		"name":          "qa.pdf",
		"file_type":     "pdf",
		"output_format": "json",
		"json": []map[string]any{
			{"text": "Question: what is RAG?", "doc_type_kwd": "text"},
			{"text": "Answer: A mammal.", "doc_type_kwd": "text"},
		},
	}
	out, err := comp.Invoke(t.Context(), nil, inputs)
	if err != nil {
		t.Fatalf("Invoke failed: %v", err)
	}
	chunks, _ := schema.ChunkCarrierToMaps(out["chunks"])
	if len(chunks) != 1 {
		t.Fatalf("chunks = %#v, want 1", chunks)
	}
	if got := chunks[0]["text"]; got != "Question: what is RAG?\tAnswer: A mammal." {
		t.Fatalf("text = %q", got)
	}
	ltks, _ := chunks[0]["content_ltks"].(string)
	if strings.Contains(strings.ToLower(ltks), "question") {
		t.Fatalf("content_ltks = %q, want the label stripped before tokenizing", ltks)
	}
}

// TestQAChunkerLabelledEmptyQuestionIsDropped: a label with no body behind it
// is not a question. The pair would chunk to an empty question once invoke
// strips the label, so it is dropped instead.
func TestQAChunkerLabelledEmptyQuestionIsDropped(t *testing.T) {
	items := []schema.ChunkDoc{
		{Text: "问题：", DocType: "text"},
		{Text: "回答：检索增强生成。", DocType: "text"},
	}
	if pairs := extractQAJSON(items, "pdf"); len(pairs) != 0 {
		t.Fatalf("got %d pairs, want 0: %q/%q", len(pairs), pairs[0].Question, pairs[0].Answer)
	}
}

// TestQAChunkerLabelledTwoCellRowStaysDelimited: a single line that reads as
// two labelled cells is a row, not prose, so the comma keeps its meaning as a
// field separator.
func TestQAChunkerLabelledTwoCellRowStaysDelimited(t *testing.T) {
	items := []schema.ChunkDoc{
		{Text: "Question: first,Answer: one", DocType: "text"},
	}
	pairs := extractQAJSON(items, "")
	if len(pairs) != 1 {
		t.Fatalf("got %d pairs, want 1", len(pairs))
	}
	if pairs[0].Question != "Question: first" || pairs[0].Answer != "Answer: one" {
		t.Errorf("pair0 = %q/%q", pairs[0].Question, pairs[0].Answer)
	}
}

// TestQAChunkerLabelledAnswerContinuationKeepsCommas: an unlabelled block that
// follows an open answer continues it, so a comma inside the continuation is
// not read as a field separator and the block does not become its own pair.
func TestQAChunkerLabelledAnswerContinuationKeepsCommas(t *testing.T) {
	items := []schema.ChunkDoc{
		{Text: "Question: explain?", DocType: "text"},
		{Text: "Answer: supported methods.", DocType: "text"},
		{Text: "These include retrieval, generation.", DocType: "text"},
	}
	pairs := extractQAJSON(items, "pdf")
	if len(pairs) != 1 {
		t.Fatalf("got %d pairs, want 1", len(pairs))
	}
	want := "Answer: supported methods.\nThese include retrieval, generation."
	if pairs[0].Question != "Question: explain?" || pairs[0].Answer != want {
		t.Errorf("pair0 = %q/%q, want %q", pairs[0].Question, pairs[0].Answer, want)
	}
}

// TestQAChunkerLabelledRowAfterOpenAnswerKeepsBothPairs: an open answer must
// not absorb a following two-cell row. The row goes to the comma walker and the
// pending pair is flushed first, so both survive in reading order.
func TestQAChunkerLabelledRowAfterOpenAnswerKeepsBothPairs(t *testing.T) {
	items := []schema.ChunkDoc{
		{Text: "Question: previous", DocType: "text"},
		{Text: "Answer: previous", DocType: "text"},
		{Text: "Question: first,Answer: one", DocType: "text"},
	}
	pairs := extractQAJSON(items, "pdf")
	if len(pairs) != 2 {
		t.Fatalf("got %d pairs, want 2", len(pairs))
	}
	if pairs[0].Question != "Question: previous" || pairs[0].Answer != "Answer: previous" {
		t.Errorf("pair0 = %q/%q", pairs[0].Question, pairs[0].Answer)
	}
	if pairs[1].Question != "Question: first" || pairs[1].Answer != "Answer: one" {
		t.Errorf("pair1 = %q/%q", pairs[1].Question, pairs[1].Answer)
	}
}

// TestQAChunkerCSVSingleFieldRecordsStayUnpaired: a CSV file keeps the CSV
// walker's contract. Records that hold one field are not pairs, and the prose
// accumulator must not join them across rows.
func TestQAChunkerCSVSingleFieldRecordsStayUnpaired(t *testing.T) {
	items := []schema.ChunkDoc{
		{Text: "Question: first", DocType: "text"},
		{Text: "Answer: one", DocType: "text"},
	}
	if pairs := extractQAJSON(items, "csv"); len(pairs) != 0 {
		t.Fatalf("got %d pairs, want 0: %q/%q", len(pairs), pairs[0].Question, pairs[0].Answer)
	}
}

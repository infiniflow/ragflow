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
	goruntime "runtime"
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

func TestQAChunker_PrefixSpaceIsNotASeparator(t *testing.T) {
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
	// A leading "A"/"Q" followed only by a space is a word of the text, not a
	// label, so it stays in the chunk.
	if cww != "Question: A language model is useful\tAnswer: Q How does it work" {
		t.Fatalf("leading word was stripped as a label: %q", cww)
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
		// "A " is the article here, not an answer label: it must survive.
		"Question: What is RAGFlow?\tAnswer: A RAG engine.",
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
	pairs := extractQAJSON(items, "", false)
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
	pairs := extractQAJSON(items, "", false)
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
	pairs := extractQAJSON(items, "", false)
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
			pairs := extractQAJSON([]schema.ChunkDoc{item}, "", false)
			if len(pairs) != 1 {
				t.Fatalf("got %d pairs, want 1", len(pairs))
			}
			if pairs[0].RowNum != tc.wantRowNum {
				t.Errorf("RowNum = %d, want %d", pairs[0].RowNum, tc.wantRowNum)
			}
		})
	}
}

// TestQAContinuationRowsAllocateLinearly: rows that are not a Q/A pair are
// appended to the previous answer. Growing the answer with += copied it for
// every row, so a few thousand continuation lines allocated hundreds of MiB
// and a large upload took quadratic time.
func TestQAContinuationRowsAllocateLinearly(t *testing.T) {
	const n = 5000
	line := "a continuation line that carries no separator at all\n"
	measure := func(f func()) uint64 {
		var before, after goruntime.MemStats
		goruntime.GC()
		goruntime.ReadMemStats(&before)
		f()
		goruntime.ReadMemStats(&after)
		return after.TotalAlloc - before.TotalAlloc
	}
	for _, head := range []string{"question,answer\n", "question\tanswer\n"} {
		text := head + strings.Repeat(line, n)
		var pairs []qaPair
		if got := measure(func() { pairs = extractQAText(text) }); got > 32<<20 {
			t.Fatalf("head %q: extractQAText allocated %d MiB for a %d KiB input", head, got>>20, len(text)>>10)
		}
		if len(pairs) != 1 || strings.Count(pairs[0].Answer, "continuation line") != n {
			t.Fatalf("head %q: got %d pairs, want 1 holding all %d continuation lines", head, len(pairs), n)
		}
	}

	rows := [][]string{{"q", "a"}}
	for i := 0; i < n; i++ {
		rows = append(rows, []string{"continuation", "row", "with three cells"})
	}
	var pairs []qaPair
	if got := measure(func() { pairs = qaPairsFromRows(rows, ",", nil, false) }); got > 32<<20 {
		t.Fatalf("qaPairsFromRows allocated %d MiB for %d continuation rows", got>>20, n)
	}
	if len(pairs) != 1 || !strings.HasPrefix(pairs[0].Answer, "a\ncontinuation,row,with three cells\n") || strings.Count(pairs[0].Answer, "\n") != n {
		t.Fatalf("qaPairsFromRows: got %d pairs, answer prefix %q", len(pairs), pairs[0].Answer[:min(60, len(pairs[0].Answer))])
	}
}

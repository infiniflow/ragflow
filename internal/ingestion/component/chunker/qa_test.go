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

func TestQAChunkerLabelledPDF(t *testing.T) {
	items := []schema.ChunkDoc{
		{Text: "问题：什么是RAG？", Positions: json.RawMessage("[[1,1,2,3,4]]"), PDFPositions: json.RawMessage("[[1,1,2,3,4]]")},
		{Text: "回答：检索增强生成。", Positions: json.RawMessage("[[2,1,2,3,4]]"), PDFPositions: json.RawMessage("[[2,1,2,3,4]]")},
		{Text: "问题：RAG 有什么用？"}, {Text: "回答：减少幻觉。"},
		{Text: "Question: What, exactly?"}, {Text: "Answer: A circuit, in series."},
		{Text: "Q: existing\tA: tab"}, {Text: "existing,csv"},
		{TableData: mustTableData(t, "<table><tr><td>existing</td><td>table</td></tr></table>")},
	}
	pairs := extractQAJSON(items, "pdf", false)
	want := [][2]string{
		{"什么是RAG？", "检索增强生成。"},
		{"RAG 有什么用？", "减少幻觉。"},
		{"What, exactly?", "A circuit, in series."},
		{"existing", "tab"},
		{"existing", "csv"},
		{"existing", "table"},
	}
	if len(pairs) != len(want) {
		t.Fatalf("got %+v", pairs)
	}
	for i, pair := range pairs {
		if rmQAPrefix(pair.Question) != want[i][0] || rmQAPrefix(pair.Answer) != want[i][1] {
			t.Fatalf("pair %d = %+v", i, pair)
		}
	}
	for _, positions := range []json.RawMessage{pairs[0].Positions, pairs[0].PDFPositions} {
		if string(positions) != "[[1,1,2,3,4],[2,1,2,3,4]]" {
			t.Errorf("lost positions: %s", positions)
		}
	}
}

func TestQAChunkerPDFCompleteRecordBeforeAnswer(t *testing.T) {
	for _, tc := range []struct{ text, question, answer string }{
		{"Q: Capital of France?,Paris", "Capital of France?", "Paris"},
		{"Question: Capital, Paris", "Capital", "Paris"},
		{"Q: Capital of France, Paris", "Capital of France", "Paris"},
		{"问题：首都,北京", "首都", "北京"},
		{"Q: Greeting,\"Hello, world\"", "Greeting", "Hello, world"},
		{"Q: Status?,Are you sure?", "Status?", "Are you sure?"},
		{"Q: Status,A: Are you sure?", "Status", "Are you sure?"},
		{"Q: Count, 42.", "Count", "42."},
		{"Q: Status, Ready.", "Status", "Ready."},
	} {
		for _, refs := range []bool{false, true} {
			items := []schema.ChunkDoc{
				{Text: tc.text, Positions: json.RawMessage("[[1,2,3,4,5]]")},
				{DocType: "image", Image: "YWJj"},
				{Text: "A: unrelated", Positions: json.RawMessage("[[2,2,3,4,5]]")},
				{Text: "Q: Next?"}, {Text: "A: Next answer"},
			}
			pairs := extractQAJSON(items, "pdf", refs)
			if len(pairs) != 2 || rmQAPrefix(pairs[0].Question) != tc.question ||
				rmQAPrefix(pairs[0].Answer) != tc.answer || pairs[0].answerSource != 0 ||
				string(pairs[0].Positions) != string(items[0].Positions) || pairs[1].answerSource != 4 {
				t.Errorf("refs=%t, %q: %+v", refs, tc.text, pairs)
			}
		}
	}
}

func TestQAChunkerPDFCommaInQuestion(t *testing.T) {
	for _, question := range []string{
		"Q: What, exactly?", "问题：哪种,为什么？", "Question: Red, green, or blue?",
		"Q: Compare red, green.", "Q: Is it safe? If so, why?", "Q: Compare red, green",
		"Q: Ready?, what next",
	} {
		items := []schema.ChunkDoc{{Text: question}, {Text: "A: One, two."}}
		for _, refs := range []bool{false, true} {
			pairs := extractQAJSON(items, "pdf", refs)
			if len(pairs) != 1 || pairs[0].Question != question || pairs[0].Answer != items[1].Text {
				t.Errorf("refs=%t, %q: %+v", refs, question, pairs)
			}
		}
	}
}

func TestQAChunkerPDFWrappedCommaProse(t *testing.T) {
	for _, tc := range []struct{ question, answer string }{
		{"Q: How does it work?", "A: First, retrieve the documents.\nThen, generate the answer."},
		{"Q: Ready?, what next", "A: Start it."},
		{"Q: First, what happens?\r\nThen, what follows?", "A: One, two."},
	} {
		for _, refs := range []bool{false, true} {
			items := []schema.ChunkDoc{{Text: tc.question}, {Text: tc.answer}}
			got := extractQAJSON(items, "pdf", refs)
			if len(got) != 1 || got[0].Question != tc.question || got[0].Answer != tc.answer || got[0].answerSource != 1 {
				t.Errorf("refs=%t: %+v produced %+v", refs, tc, got)
			}
		}
	}
}

func TestQAChunkerPDFAnswerBlockWithCSVRows(t *testing.T) {
	for _, refs := range []bool{false, true} {
		for _, text := range []string{
			"A: one,first\ntwo,second", "A: one,\"first, value\"\r\ntwo,second",
			"A: one, first\ntwo, second", "A: one, first.\ntwo, second.",
			"Answer: Status,\"All clear\"", "A: Status,\"All clear,\nno warnings\"",
		} {
			block := schema.ChunkDoc{Text: text, Positions: json.RawMessage("[[2,1,2,3,4]]")}
			items := []schema.ChunkDoc{{Text: "Q: Unanswered?"}, block, {Text: "Q: Next?"}, {Text: "A: Done."}}
			pairs := extractQAJSON(items, "pdf", refs)
			want := extractQAText(text)
			if len(want) == 0 || len(pairs) != len(want)+1 || pairs[len(want)].answerSource != 3 {
				t.Errorf("refs=%t: lost CSV or following pair: %+v", refs, pairs)
				continue
			}
			for i, row := range want {
				got := pairs[i]
				if got.Question != row.Question || got.Answer != row.Answer || got.source != 1 ||
					got.RowNum != row.RowNum || string(got.Positions) != string(block.Positions) {
					t.Errorf("refs=%t row %d: %+v", refs, i, got)
				}
			}
		}
	}
}

func TestQAChunkerLabelledFigureOrder(t *testing.T) {
	question := schema.ChunkDoc{Text: "Question: What is shown?"}
	answer := schema.ChunkDoc{Text: "Answer: A circuit."}
	first := schema.ChunkDoc{DocType: "image", Image: "1", Text: "Answer: caption, not text"}
	second := schema.ChunkDoc{DocType: "image", Image: "2", Text: "Q: caption"}
	for _, refs := range []bool{false, true} {
		items := []schema.ChunkDoc{{Text: "Q: Unanswered?"}, first, question, second, answer}
		pairs := extractQAJSON(items, "pdf", refs)
		if !refs {
			// Standard extraction also reads the first image's two CSV fields.
			if len(pairs) != 2 || pairs[0].source != 1 || pairs[0].Image != first.Image {
				t.Fatalf("missing standalone image record: %+v", pairs)
			}
			pairs = pairs[1:]
		}
		if len(pairs) != 1 || pairs[0].source != 2 || pairs[0].answerSource != 4 {
			t.Fatalf("refs=%t: %+v", refs, pairs)
		}
	}
	question.Figures = []schema.ChunkFigure{{Source: &first}}
	answer.Figures = []schema.ChunkFigure{{Source: &second, Leading: true}}
	doc := schema.ChunkDoc{Text: question.Text + "\t" + answer.Text}
	attachLabelledFigures(&doc, []schema.ChunkDoc{question, answer}, qaPair{answerSource: 1}, nil)
	if len(doc.Figures) != 2 || doc.Figures[0].Source != &first || doc.Figures[1].Source != &second {
		t.Fatalf("figures = %+v", doc.Figures)
	}
	for _, fig := range doc.Figures {
		if fig.Offset != visibleLength(question.Text) || fig.Leading {
			t.Errorf("bad anchor %+v", fig)
		}
	}
}

func TestQAChunkerPDFFileNameFallback(t *testing.T) {
	comp, err := NewQAChunker(map[string]any{"lang": "english"})
	if err != nil {
		t.Fatal(err)
	}
	out, err := comp.Invoke(t.Context(), nil, map[string]any{
		"name":      "  ",
		"file_type": "  ",
		"file":      map[string]any{"name": "manual.PDF"},
		"json":      []map[string]any{{"text": "Q: How does\nit work?"}, {"text": "A: Like\nthis."}},
	})
	if err != nil {
		t.Fatal(err)
	}
	rows := outputChunks(t, out)
	if len(rows) != 1 || rows[0]["text"] != "Question: How does\nit work?\tAnswer: Like\nthis." {
		t.Fatalf("unexpected wrapped PDF output: %+v", rows)
	}
}

func TestQAChunkerWrappedLabels(t *testing.T) {
	items := []schema.ChunkDoc{
		{Text: "Question: How does\nthis work?"},
		{Text: "Answer: First step.\nSecond step."},
	}
	for _, refs := range []bool{false, true} {
		pairs := extractQAJSON(items, "pdf", refs)
		if len(pairs) != 1 || pairs[0].Question != items[0].Text || pairs[0].Answer != items[1].Text {
			t.Fatalf("refs=%t: wrapped fields lost: %+v", refs, pairs)
		}
	}
	for _, text := range []string{"Q: first\nQ: second", "Q: first\nA: answer", "Q: first\nnext\trow"} {
		if hasQALabel(schema.ChunkDoc{Text: text}, true) {
			t.Errorf("combined records treated as a single question: %q", text)
		}
	}
}

func TestQAChunkerPDFDelimitedFigures(t *testing.T) {
	for _, text := range []string{"diagram\tcaption", "diagram,caption"} {
		fig := schema.ChunkDoc{DocType: "image", Image: "YWJj", Text: text, Positions: json.RawMessage("[[1,2,3,4,5]]")}
		items := []schema.ChunkDoc{{Text: "Q: Which?"}, fig, {Text: "A: This."}, fig}
		pairs := extractQAJSON(items, "pdf", false)
		if len(pairs) != 3 || pairs[0].answerSource != 2 {
			t.Fatalf("expected labelled pair and both figure records: %+v", pairs)
		}
		for i, pair := range pairs[1:] {
			if pair.source != 1+2*i || pair.Question != "diagram" || pair.Answer != "caption" ||
				pair.Image != fig.Image || string(pair.Positions) != string(fig.Positions) {
				t.Errorf("lost figure record: %+v", pair)
			}
		}
		if got := extractQAJSON(items, "pdf", true); len(got) != 1 {
			t.Errorf("reference mode duplicated figure text: %+v", got)
		}
	}
}

func TestQAChunkerLabelledInlineAnchors(t *testing.T) {
	inline := func(offset int) schema.ChunkFigure {
		return schema.ChunkFigure{Source: &schema.ChunkDoc{Fields: map[string]any{"text_offset": offset}}, Offset: offset}
	}
	span := []schema.ChunkDoc{
		{Text: "  Q: 猫在哪？", Figures: []schema.ChunkFigure{inline(6)}},
		{DocType: "image", Image: "YWJj"},
		{Text: "答：桌上。", Figures: []schema.ChunkFigure{inline(3)}},
	}
	doc := schema.ChunkDoc{Text: "Question: 猫在哪？\tAnswer: 桌上。"}
	pair := qaPair{answerSource: 2}
	middle, _ := labelledFigureSpans(span, []qaPair{pair})
	attachLabelledFigures(&doc, span, pair, middle[0])
	if len(doc.Figures) != 3 || doc.Figures[1].Source != &span[1] || doc.Figures[1].Index != 1 {
		t.Fatalf("missing intermediate figure: %+v", doc.Figures)
	}
	for i, before := range []string{"Question: 猫", "Question: 猫在哪？", "Question: 猫在哪？\tAnswer: 桌"} {
		if fig := doc.Figures[i]; fig.Offset != visibleLength(before) || fig.Leading {
			t.Errorf("figure %d = %+v, want after %q", i, fig, before)
		}
	}
}

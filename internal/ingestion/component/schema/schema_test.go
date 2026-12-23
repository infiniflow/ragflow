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

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// ---------------------------------------------------------------------------
// File
// ---------------------------------------------------------------------------

func TestFileParamDefaults(t *testing.T) {
	p := FileParam{}.Defaults()
	if err := p.Validate(); err != nil {
		t.Fatalf("default FileParam failed Validate: %v", err)
	}
}

func TestFileFromUpstreamValidate(t *testing.T) {
	// Empty upstream: nothing to bind to -> error.
	if err := (&FileFromUpstream{}).Validate(); err == nil {
		t.Fatal("expected Validate to fail when neither doc_id nor file is set")
	}

	// DocID path: valid.
	docID := "doc-123"
	fu := FileFromUpstream{DocID: &docID}
	if err := fu.Validate(); err != nil {
		t.Fatalf("FileFromUpstream with DocID unexpectedly failed Validate: %v", err)
	}

	// File path: valid.
	fu = FileFromUpstream{File: []map[string]any{{"name": "input.pdf"}}}
	if err := fu.Validate(); err != nil {
		t.Fatalf("FileFromUpstream with File unexpectedly failed Validate: %v", err)
	}
}

func TestFileFromUpstreamJSONRoundTrip(t *testing.T) {
	created := 1.5
	elapsed := 0.25
	docID := "doc-abc"
	original := FileFromUpstream{
		CreatedTime: &created,
		ElapsedTime: &elapsed,
		DocID:       &docID,
		File:        []map[string]any{{"name": "input.pdf"}},
	}
	data, err := json.Marshal(original)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(data), `"_created_time":1.5`) {
		t.Errorf("expected _created_time alias in JSON, got %s", data)
	}
	if !strings.Contains(string(data), `"doc_id":"doc-abc"`) {
		t.Errorf("expected doc_id in JSON, got %s", data)
	}

	var decoded FileFromUpstream
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if decoded.DocID == nil || *decoded.DocID != docID {
		t.Errorf("DocID round-trip mismatch: got %v", decoded.DocID)
	}
	if len(decoded.File) != 1 {
		t.Errorf("File round-trip mismatch: got %d", len(decoded.File))
	}
}

func TestFileOutputsJSONRoundTrip(t *testing.T) {
	original := FileOutputs{
		Name:  "input.pdf",
		File:  map[string]any{"id": "f-1"},
		Error: "doc not found",
	}
	data, err := json.Marshal(original)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(data), `"name":"input.pdf"`) {
		t.Errorf("expected name in JSON, got %s", data)
	}
	// _ERROR non-empty should be emitted.
	if !strings.Contains(string(data), `"_ERROR":"doc not found"`) {
		t.Errorf("expected _ERROR in JSON, got %s", data)
	}

	var decoded FileOutputs
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if decoded.Name != original.Name {
		t.Errorf("Name round-trip mismatch: got %q", decoded.Name)
	}
	if decoded.Error != original.Error {
		t.Errorf("Error round-trip mismatch: got %q", decoded.Error)
	}
}

// ---------------------------------------------------------------------------
// Parser
// ---------------------------------------------------------------------------

func TestParserOutputsJSONRoundTrip(t *testing.T) {
	original := ParserOutputs{
		Name:     "input.pdf",
		FileType: "pdf",
		JSON:     []map[string]any{{"text": "hello", "doc_type_kwd": "text"}},
		Lang:     "English",
		File:     map[string]any{"name": "input.pdf", "page_count": float64(1)},
		DocID:    "doc-1",
		Bucket:   "bucket-1",
		Path:     "tenant/doc-1.pdf",
	}
	data, err := json.Marshal(original)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(data), `"file_type":"pdf"`) {
		t.Errorf("expected file_type in JSON, got %s", data)
	}
	var decoded ParserOutputs
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if decoded.FileType != "pdf" {
		t.Errorf("FileType round-trip mismatch: got %q", decoded.FileType)
	}
	if len(decoded.JSON) != 1 {
		t.Errorf("JSON round-trip mismatch: got %d", len(decoded.JSON))
	}
	if decoded.Name != original.Name || decoded.Lang != original.Lang {
		t.Errorf("parser identity round-trip mismatch: got name=%q lang=%q", decoded.Name, decoded.Lang)
	}
	if decoded.DocID != original.DocID || decoded.Bucket != original.Bucket || decoded.Path != original.Path {
		t.Errorf("parser storage round-trip mismatch: got doc_id=%q bucket=%q path=%q", decoded.DocID, decoded.Bucket, decoded.Path)
	}
	if decoded.File["name"] != "input.pdf" {
		t.Errorf("parser file metadata round-trip mismatch: got %#v", decoded.File)
	}
}

func TestParserOutputsJSONRoundTripPreservesEmptyItems(t *testing.T) {
	original := ParserOutputs{
		Name: "empty.txt",
		JSON: []map[string]any{},
	}
	data, err := json.Marshal(original)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(data), `"json":[]`) {
		t.Fatalf("empty JSON payload omitted: %s", data)
	}
	var decoded ParserOutputs
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if decoded.JSON == nil || len(decoded.JSON) != 0 {
		t.Fatalf("empty JSON payload round-trip mismatch: %#v", decoded.JSON)
	}
}

// ---------------------------------------------------------------------------
// Chunker
// ---------------------------------------------------------------------------

func TestChunkerFromUpstreamValidate(t *testing.T) {
	if err := (&ChunkerFromUpstream{}).Validate(); err == nil {
		t.Fatal("expected Validate to fail when Name is empty")
	}
	if err := (&ChunkerFromUpstream{Name: "doc.pdf"}).Validate(); err != nil {
		t.Fatalf("Validate with Name unexpectedly failed: %v", err)
	}
}

func TestChunkerFromUpstreamJSONRoundTrip(t *testing.T) {
	original := ChunkerFromUpstream{
		Name:     "doc.pdf",
		FileType: "pdf",
		Chunks:   []ChunkDoc{{Text: "alpha"}},
	}
	data, err := json.Marshal(original)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(data), `"file_type":"pdf"`) {
		t.Errorf("expected file_type in JSON, got %s", data)
	}
	var decoded ChunkerFromUpstream
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if decoded.Name != "doc.pdf" {
		t.Errorf("round-trip mismatch: %+v", decoded)
	}
	if decoded.FileType != "pdf" {
		t.Errorf("FileType round-trip mismatch: got %q", decoded.FileType)
	}
	if len(decoded.Chunks) != 1 {
		t.Errorf("Chunks round-trip mismatch: got %d", len(decoded.Chunks))
	}
}

func TestChunkDocSpreadsheetFieldsRoundTrip(t *testing.T) {
	sheetIndex := 2
	original := ChunkDoc{
		Text:       "<table><tr><th>ID</th></tr></table>",
		DocType:    "table",
		Sheet:      "Orders",
		SheetIndex: &sheetIndex,
	}

	data, err := json.Marshal(original)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var decoded ChunkDoc
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if decoded.Sheet != original.Sheet {
		t.Fatalf("sheet mismatch: got %q", decoded.Sheet)
	}
	if decoded.SheetIndex == nil || *decoded.SheetIndex != sheetIndex {
		t.Fatalf("sheet index mismatch: got %v", decoded.SheetIndex)
	}
}

// TestChunkDocLegacyRowIRKeysPassThrough: the deleted row-IR keys (table_id,
// headers, cells and the per-row coordinate fields) are no longer typed
// fields, but payloads that still carry them must survive a decode/encode
// round trip through Extra; the index boundary strips them from the store.
func TestChunkDocLegacyRowIRKeysPassThrough(t *testing.T) {
	var decoded ChunkDoc
	raw := `{"text":"row","doc_type_kwd":"text","table_id":"sheet-2","headers":["ID","Status"],"cells":["A-100","paid"],"row_start":42,"row_end":42,"col_start":1,"col_end":3}`
	if err := json.Unmarshal([]byte(raw), &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	out := decoded.ToMap()
	for _, key := range []string{"table_id", "headers", "cells", "row_start", "row_end", "col_start", "col_end"} {
		if _, ok := out[key]; !ok {
			t.Errorf("legacy key %q lost in round trip: %#v", key, out)
		}
	}
}

func TestChunkDocVisualParentMetadataRoundTrip(t *testing.T) {
	imageItem := map[string]any{
		"text":            "caption",
		"doc_type_kwd":    "image",
		"image":           "aGVsbG8=",
		"parent_table_id": "docx-table-1",
		"row_index":       2,
		"column_index":    3,
		"media_order":     4,
	}
	doc, err := ChunkDocFromMap(imageItem)
	if err != nil {
		t.Fatalf("ChunkDocFromMap: %v", err)
	}
	got := doc.ToMap()
	for key, want := range map[string]any{
		"parent_table_id": "docx-table-1",
		"row_index":       float64(2),
		"column_index":    float64(3),
		"media_order":     float64(4),
	} {
		if got[key] != want {
			t.Errorf("metadata %q = %v, want %v", key, got[key], want)
		}
	}
}

func TestChunkerOutputsJSONRoundTrip(t *testing.T) {
	original := ChunkerOutputs{
		Chunks: []ChunkDoc{{Text: "alpha"}, {Text: "beta"}},
	}
	data, err := json.Marshal(original)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var decoded ChunkerOutputs
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(decoded.Chunks) != 2 {
		t.Errorf("Chunks round-trip mismatch: got %d", len(decoded.Chunks))
	}
}

func TestTokenChunkerParamDefaults(t *testing.T) {
	p := TokenChunkerParam{}.Defaults()
	if p.DelimiterMode != "delimiter" {
		t.Errorf("default delimiter_mode = %q, want delimiter", p.DelimiterMode)
	}
	if p.ChunkTokenSize != 512 {
		t.Errorf("default chunk_token_size = %d, want 512", p.ChunkTokenSize)
	}
	if len(p.Delimiters) != 1 || p.Delimiters[0] != "\n" {
		t.Errorf("default delimiters = %v, want [\\n]", p.Delimiters)
	}
	if p.OverlappedPercent != 0 {
		t.Errorf("default overlapped_percent = %f, want 0", p.OverlappedPercent)
	}
	if err := p.Validate(); err != nil {
		t.Fatalf("default TokenChunkerParam failed Validate: %v", err)
	}
}

func TestTitleChunkerParamDefaults(t *testing.T) {
	p := TitleChunkerParam{}.Defaults()
	if p.Hierarchy != nil {
		t.Errorf("default hierarchy should be nil, got %v", *p.Hierarchy)
	}
	if p.IncludeHeadingContent {
		t.Errorf("default include_heading_content should be false")
	}
	// Default has no method set; Validate must accept it (the empty
	// method is the uninitialized state, not an enum violation).
	if err := p.Validate(); err != nil {
		t.Fatalf("default TitleChunkerParam failed Validate: %v", err)
	}
}

func TestTitleChunkerParamValidate(t *testing.T) {
	// Method=hierarchy with no levels -> error.
	p := TitleChunkerParam{Method: "hierarchy", ChunkTokenCap: 512}
	if err := p.Validate(); err == nil {
		t.Fatal("expected error when Method=hierarchy with no levels")
	}
	// Method=hierarchy with levels but no hierarchy number -> error.
	p.Levels = [][]string{{"^# "}}
	if err := p.Validate(); err == nil {
		t.Fatal("expected error when Method=hierarchy with no hierarchy number")
	}
	// Method=hierarchy with levels, a positive hierarchy and the default cap
	// -> OK.
	h := 2
	p.Hierarchy = &h
	if err := p.Validate(); err != nil {
		t.Fatalf("Validate unexpectedly failed: %v", err)
	}
	// Method=group with levels and the default cap -> OK.
	p = TitleChunkerParam{Method: "group", Levels: [][]string{{"^# "}}, ChunkTokenCap: 512}
	if err := p.Validate(); err != nil {
		t.Fatalf("Validate unexpectedly failed: %v", err)
	}
	// Method=group with no levels -> error.
	p = TitleChunkerParam{Method: "group", ChunkTokenCap: 512}
	if err := p.Validate(); err == nil {
		t.Fatal("expected error when Method=group with no levels")
	}
}

func TestGroupTitleChunkerParamAlias(t *testing.T) {
	// The alias must be assignable from a TitleChunkerParam value.
	var gp GroupTitleChunkerParam = TitleChunkerParam{Method: "group", Levels: [][]string{{"^# "}}, ChunkTokenCap: 512}
	if err := gp.Validate(); err != nil {
		t.Fatalf("group param via alias failed Validate: %v", err)
	}
}

func TestHierarchyTitleChunkerParamAlias(t *testing.T) {
	h := 1
	var hp HierarchyTitleChunkerParam = TitleChunkerParam{Method: "hierarchy", Levels: [][]string{{"^# "}}, Hierarchy: &h, ChunkTokenCap: 512}
	if err := hp.Validate(); err != nil {
		t.Fatalf("hierarchy param via alias failed Validate: %v", err)
	}
}

func TestTableChunkerParamDefaultsAndValidate(t *testing.T) {
	p := TableChunkerParam{}.Defaults()
	if p.RowsPerChunk != 1 {
		t.Fatalf("default rows_per_chunk = %d, want 1", p.RowsPerChunk)
	}
	if err := p.Validate(); err != nil {
		t.Fatalf("default TableChunkerParam failed Validate: %v", err)
	}

	raw, err := json.Marshal(TableChunkerParam{RowsPerChunk: 5})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var decoded TableChunkerParam
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if decoded.RowsPerChunk != 5 {
		t.Fatalf("decoded rows_per_chunk = %d, want 5", decoded.RowsPerChunk)
	}
	if err := decoded.Validate(); err != nil {
		t.Fatalf("valid TableChunkerParam failed Validate: %v", err)
	}

	for _, good := range []int{1, 5, MaxTableChunkerRowsPerChunk} {
		valid := TableChunkerParam{RowsPerChunk: good}
		if err := valid.Validate(); err != nil {
			t.Errorf("RowsPerChunk=%d: unexpected Validate error: %v", good, err)
		}
	}

	for _, bad := range []int{0, -1, MaxTableChunkerRowsPerChunk + 1} {
		invalid := TableChunkerParam{RowsPerChunk: bad}
		if err := invalid.Validate(); err == nil {
			t.Errorf("RowsPerChunk=%d: expected Validate error", bad)
		}
	}
}

// ---------------------------------------------------------------------------
// Tokenizer
// ---------------------------------------------------------------------------

func TestTokenizerFromUpstreamJSONRoundTrip(t *testing.T) {
	original := TokenizerFromUpstream{
		Name:   "doc.pdf",
		Chunks: []ChunkDoc{{Text: "alpha"}},
	}
	data, err := json.Marshal(original)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var decoded TokenizerFromUpstream
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
}

func TestTokenizerParamDefaults(t *testing.T) {
	p := TokenizerParam{}.Defaults()
	if len(p.SearchMethod) != 2 || p.SearchMethod[0] != "full_text" || p.SearchMethod[1] != "embedding" {
		t.Errorf("default search_method = %v, want [full_text embedding]", p.SearchMethod)
	}
	if p.FilenameEmbdWeight != 0.1 {
		t.Errorf("default filename_embd_weight = %f, want 0.1", p.FilenameEmbdWeight)
	}
	if len(p.Fields) != 1 || p.Fields[0] != "text" {
		t.Errorf("default fields = %v, want [text]", p.Fields)
	}
	if err := p.Validate(); err != nil {
		t.Fatalf("default TokenizerParam failed Validate: %v", err)
	}
}

func TestTokenizerParamValidate(t *testing.T) {
	// Empty search_method -> error.
	if err := (&TokenizerParam{}).Validate(); err == nil {
		t.Fatal("expected error for empty search_method")
	}
	// Invalid search_method entry -> error.
	if err := (&TokenizerParam{SearchMethod: []string{"unknown"}}).Validate(); err == nil {
		t.Fatal("expected error for unknown search_method entry")
	}
	// Valid search_method -> OK.
	if err := (&TokenizerParam{SearchMethod: []string{"embedding"}}).Validate(); err != nil {
		t.Fatalf("embedding search_method should be valid, got %v", err)
	}
}

func TestTokenizerOutputsJSONRoundTrip(t *testing.T) {
	tokens := 256
	original := TokenizerOutputs{
		Chunks:                    []ChunkDoc{{Text: "alpha"}},
		EmbeddingTokenConsumption: &tokens,
	}
	data, err := json.Marshal(original)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(data), `"embedding_token_consumption":256`) {
		t.Errorf("expected embedding_token_consumption in JSON, got %s", data)
	}
	var decoded TokenizerOutputs
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if decoded.EmbeddingTokenConsumption == nil || *decoded.EmbeddingTokenConsumption != 256 {
		t.Errorf("EmbeddingTokenConsumption round-trip mismatch: got %v", decoded.EmbeddingTokenConsumption)
	}
}

// ---------------------------------------------------------------------------
// Extractor
// ---------------------------------------------------------------------------

func TestExtractorParamDefaults(t *testing.T) {
	p := ExtractorParam{}.Defaults()
	if p.LLMID != "" {
		t.Errorf("default llm_id should be empty, got %q", p.LLMID)
	}
	if err := p.Validate(); err != nil {
		t.Fatalf("default ExtractorParam should pass Validate, got %v", err)
	}
}

func TestExtractorParamValidate(t *testing.T) {
	if err := (&ExtractorParam{}).Validate(); err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if err := (&ExtractorParam{LLMID: "model@provider"}).Validate(); err != nil {
		t.Fatalf("Validate should pass, got %v", err)
	}
}

func TestExtractorFromUpstreamJSONRoundTrip(t *testing.T) {
	original := ExtractorFromUpstream{
		Chunks: []map[string]any{{"text": "alpha"}},
	}
	data, err := json.Marshal(original)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(data), `"chunks"`) {
		t.Errorf("expected chunks in JSON, got %s", data)
	}
	var decoded ExtractorFromUpstream
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(decoded.Chunks) != 1 {
		t.Errorf("Chunks round-trip mismatch: got %d", len(decoded.Chunks))
	}
}

func TestExtractorOutputsJSONRoundTrip(t *testing.T) {
	original := ExtractorOutputs{
		Chunks: []map[string]any{{"summary": "x"}},
	}
	data, err := json.Marshal(original)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var decoded ExtractorOutputs
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
}

// ---------------------------------------------------------------------------
// ContextualText
// ---------------------------------------------------------------------------

// TestContextualTextConcatenatesMediaContext pins the single join rule shared
// by the chunker's output fold and the tokenizer's retrieval text: the context
// boundaries are concatenated as-is, mirroring Python's finalize
// (rag/flow/chunker/token_chunker.py:343) — no separator is inserted.
func TestContextualTextConcatenatesMediaContext(t *testing.T) {
	cases := []struct {
		name string
		doc  ChunkDoc
		want string
	}{
		{"body only", ChunkDoc{Text: "body"}, "body"},
		{"both sides", ChunkDoc{ContextAbove: "before", Text: "<table/>", ContextBelow: "after"}, "before<table/>after"},
		{"keeps producer whitespace", ChunkDoc{ContextAbove: "before ", Text: "body", ContextBelow: " after"}, "before body after"},
		{"above only", ChunkDoc{ContextAbove: "before", Text: "body"}, "beforebody"},
		{"below only", ChunkDoc{Text: "body", ContextBelow: "after"}, "bodyafter"},
		{"empty chunk", ChunkDoc{}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ContextualText(tc.doc); got != tc.want {
				t.Errorf("ContextualText() = %q, want %q", got, tc.want)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// helpers
// ---------------------------------------------------------------------------

func TestFlattenLegacyParserSetups(t *testing.T) {
	cases := []struct {
		name   string
		params map[string]any
		want   map[string]any
	}{
		{
			name: "nested setups lifted",
			params: map[string]any{
				"outputs": map[string]any{"html": map[string]any{"type": "string"}},
				"setups": map[string]any{
					"pdf": map[string]any{"parse_method": "vision"},
				},
			},
			want: map[string]any{
				"outputs": map[string]any{"html": map[string]any{"type": "string"}},
				"pdf":     map[string]any{"parse_method": "vision"},
			},
		},
		{
			name: "flat params unchanged",
			params: map[string]any{
				"pdf": map[string]any{"parse_method": "deepdoc"},
			},
			want: map[string]any{
				"pdf": map[string]any{"parse_method": "deepdoc"},
			},
		},
		{
			name: "empty setups map removed",
			params: map[string]any{
				"setups": map[string]any{},
			},
			want: map[string]any{},
		},
		{
			name: "same family field-merged with top-level winning",
			params: map[string]any{
				"pdf":    map[string]any{"lang": "English"},
				"setups": map[string]any{"pdf": map[string]any{"parse_method": "vision", "lang": "Chinese"}},
			},
			want: map[string]any{
				"pdf": map[string]any{"parse_method": "vision", "lang": "English"},
			},
		},
		{
			name: "non-map setups value left alone",
			params: map[string]any{
				"setups": "bogus",
			},
			want: map[string]any{
				"setups": "bogus",
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := FlattenLegacyParserSetups(tc.params)
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("FlattenLegacyParserSetups() = %#v, want %#v", got, tc.want)
			}
		})
	}
}

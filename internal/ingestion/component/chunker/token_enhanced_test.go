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
	"reflect"
	"strings"
	"testing"

	"ragflow/internal/entity"
	"ragflow/internal/ingestion/component/schema"
	"ragflow/internal/parser/parser"
	"ragflow/internal/parser/tableutil"
)

func TestTokenChunkerContractMixedBareAndCustomDelimiters(t *testing.T) {
	chunks := invokeTokenChunks(t, map[string]any{
		"chunk_token_size":   512,
		"overlapped_percent": 30,
		"delimiters":         []string{"\n", "`---`"},
	}, map[string]any{
		"name":          "doc.txt",
		"file_type":     "txt",
		"output_format": "json",
		"json": []map[string]any{
			{"text": "line one\nline two\n---\nline three\nline four", "doc_type_kwd": "text"},
		},
	})
	want := []string{"line one\nline two", "line three\nline four"}
	if got := chunkTexts(chunks); !reflect.DeepEqual(got, want) {
		t.Fatalf("texts = %q, want %q", got, want)
	}
}

func TestTokenChunkerContractMixedBareAndCustomChildrenDelimiters(t *testing.T) {
	chunks := invokeTokenChunks(t, map[string]any{
		"chunk_token_size":    512,
		"delimiters":          []string{"\n"},
		"children_delimiters": []string{"\n", "`###`"},
	}, map[string]any{
		"name":          "doc.txt",
		"file_type":     "txt",
		"output_format": "json",
		"json": []map[string]any{
			{"text": "a1\na2###b1\nb2", "doc_type_kwd": "text"},
		},
	})
	want := []string{"a1\na2", "b1\nb2"}
	if got := chunkTexts(chunks); !reflect.DeepEqual(got, want) {
		t.Fatalf("child texts = %q, want %q", got, want)
	}
}

func TestTokenChunkerContractHardCapAndAtomicMedia(t *testing.T) {
	longText := strings.Repeat("alpha beta gamma delta ", 40)
	chunks := invokeTokenChunks(t, map[string]any{
		"chunk_token_size":   24,
		"overlapped_percent": 25,
		"delimiters":         []string{"\n", "。"},
	}, map[string]any{
		"name":          "doc.docx",
		"file_type":     "docx",
		"output_format": "json",
		"json": []map[string]any{
			{"text": "before one", "doc_type_kwd": "text"},
			{"text": "<table><tr><td>cell</td></tr></table>", "doc_type_kwd": "table"},
			{"text": longText, "doc_type_kwd": "text"},
			{"text": "figure caption", "doc_type_kwd": "image", "image": "img-bytes"},
			{"text": "after one", "doc_type_kwd": "text"},
		},
	})

	var types []string
	for i, ck := range chunks {
		dt, _ := ck["doc_type_kwd"].(string)
		types = append(types, dt)
		if dt == "text" {
			text, _ := ck["text"].(string)
			if tk := tokenizeStr(text); tk > 24 {
				t.Errorf("text chunk[%d] exceeded hard cap: %d > 24 (%q)", i, tk, text)
			}
		}
	}
	if len(types) < 5 {
		t.Fatalf("expected >= 5 chunks (before, table, split long text, image, after), got %d: %v", len(types), types)
	}
	if types[0] != "text" || types[1] != "table" || types[len(types)-2] != "image" || types[len(types)-1] != "text" {
		t.Fatalf("media chunks did not stay atomic in order: %v", types)
	}
	if chunks[0]["text"] != "before one" || chunks[len(chunks)-1]["text"] != "after one" {
		t.Fatalf("text bled across media boundaries: first=%q last=%q", chunks[0]["text"], chunks[len(chunks)-1]["text"])
	}
}

func TestTokenChunkerDOCXCustomRecords(t *testing.T) {
	t.Run("multi-paragraph records with mixed bare newline", func(t *testing.T) {
		chunks := invokeTokenChunks(t, map[string]any{
			"chunk_token_size":   512,
			"overlapped_percent": 30,
			"delimiters":         []string{"\n", "`问：`"},
		}, map[string]any{
			"name":          "qa.docx",
			"file_type":     "docx",
			"output_format": "json",
			"json": []map[string]any{
				{"text": "前言一", "doc_type_kwd": "text"},
				{"text": "前言二", "doc_type_kwd": "text"},
				{"text": "问：第一题", "doc_type_kwd": "text"},
				{"text": "名　称：条目一", "doc_type_kwd": "text"},
				{"text": "答：第一题答案", "doc_type_kwd": "text"},
				{"text": "问：第二题", "doc_type_kwd": "text"},
				{"text": "答：第二题答案", "doc_type_kwd": "text"},
			},
		})
		want := []string{
			"前言一\n前言二",
			"第一题\n名　称：条目一\n答：第一题答案",
			"第二题\n答：第二题答案",
		}
		if got := chunkTexts(chunks); !reflect.DeepEqual(got, want) {
			t.Fatalf("records = %q, want %q", got, want)
		}
	})

	t.Run("drops standalone and trailing custom delimiter records", func(t *testing.T) {
		chunks := invokeTokenChunks(t, map[string]any{
			"chunk_token_size": 512,
			"delimiters":       []string{"\n", "`AAA`"},
		}, map[string]any{
			"name":          "records.docx",
			"file_type":     "docx",
			"output_format": "json",
			"json": []map[string]any{
				{"text": "AAAfirst", "doc_type_kwd": "text"},
				{"text": "AAA", "doc_type_kwd": "text"},
				{"text": "before AAA after", "doc_type_kwd": "text"},
				{"text": "AAA", "doc_type_kwd": "text"},
			},
		})
		want := []string{"first", "before", "after"}
		if got := chunkTexts(chunks); !reflect.DeepEqual(got, want) {
			t.Fatalf("records = %q, want %q", got, want)
		}
	})
}

func TestTokenChunkerDOCXTableImageCellLocalContext(t *testing.T) {
	chunks := invokeTokenChunks(t, map[string]any{
		"chunk_token_size":   512,
		"image_context_size": 10,
	}, map[string]any{
		"name":          "table.docx",
		"file_type":     "docx",
		"output_format": "json",
		"json": []map[string]any{
			{"text": "distant document paragraph before", "doc_type_kwd": "text"},
			{
				"text":                    "cell image caption",
				"image":                   "img-bytes",
				"doc_type_kwd":            "image",
				entity.DOCXCellContextKey: "local cell description",
			},
			{"text": "distant document paragraph after", "doc_type_kwd": "text"},
		},
	})
	var imgChunk map[string]any
	for _, ck := range chunks {
		if ck["doc_type_kwd"] == "image" {
			imgChunk = ck
			break
		}
	}
	if imgChunk == nil {
		t.Fatalf("image chunk missing: %#v", chunks)
	}
	text, _ := imgChunk["text"].(string)
	if !strings.Contains(text, "local cell description") {
		t.Fatalf("missing cell-local context: %q", text)
	}
	if strings.Contains(text, "distant document paragraph") {
		t.Fatalf("cell-local image leaked surrounding document context: %q", text)
	}
	if _, leaked := imgChunk[entity.DOCXCellContextKey]; leaked {
		t.Fatalf("internal cell context key leaked onto output: %#v", imgChunk)
	}
}

func TestTokenChunkerSplitsLargeSpreadsheetTableWithChainedRowspan(t *testing.T) {
	td := &entity.TableData{
		Caption:    "Sales",
		HeaderRows: 1,
		Grid: [][]entity.TableCell{
			{{Text: "Region"}, {Text: "Item"}, {Text: "Notes"}},
			{{Text: "North", RowSpan: 2}, {Text: "A1"}, {Text: strings.Repeat("noteA ", 12)}},
			{{Covered: true, OriginRow: 1, OriginCol: 0}, {Text: "A2", RowSpan: 2}, {Text: strings.Repeat("noteB ", 12)}},
			{{Text: "North-sub"}, {Covered: true, OriginRow: 2, OriginCol: 1}, {Text: strings.Repeat("noteC ", 12)}},
			{{Text: "South"}, {Text: "B1"}, {Text: strings.Repeat("noteD ", 12)}},
			{{Text: "West"}, {Text: "C1"}, {Text: strings.Repeat("noteE ", 12)}},
		},
	}
	positions := [][]float64{
		{1, 1, 1, 1, 3},
		{1, 2, 2, 1, 3},
		{1, 3, 3, 1, 3},
		{1, 4, 4, 1, 3},
		{1, 5, 5, 1, 3},
		{1, 6, 6, 1, 3},
	}

	chunks := invokeTokenChunks(t, map[string]any{
		"chunk_token_size": 30,
	}, map[string]any{
		"name":          "sales.xlsx",
		"file_type":     "xlsx",
		"output_format": "json",
		"json": []map[string]any{{
			"doc_type_kwd": "table",
			"table":        td,
			"sheet":        "Sheet1",
			"sheet_index":  1,
			"positions":    positions,
		}},
	})

	if len(chunks) < 2 {
		t.Fatalf("expected large spreadsheet table to split, got %d chunk(s)", len(chunks))
	}
	for i, ck := range chunks {
		if ck["table"] != nil {
			t.Errorf("chunk[%d] leaked raw TableData onto wire output", i)
		}
		text, _ := ck["text"].(string)
		if !strings.Contains(text, "<caption>Sales</caption>") || !strings.Contains(text, "<th>Region</th>") {
			t.Errorf("chunk[%d] missing replicated caption/header: %q", i, text)
		}
		// Preview positions put the first data row ahead of the header row.
		raw, err := json.Marshal(ck["positions"])
		if err != nil {
			t.Fatal(err)
		}
		var mat [][]float64
		if err := json.Unmarshal(raw, &mat); err != nil {
			t.Fatal(err)
		}
		if len(mat) < 2 || mat[0][1] <= 1 {
			t.Errorf("chunk[%d] positions = %v, want first data row (>1) as scroll target", i, mat)
		}
	}
	// Chained rowspan rows A1, A2, North-sub must stay together in chunk 0.
	firstText, _ := chunks[0]["text"].(string)
	for _, token := range []string{"A1", "A2", "North-sub"} {
		if !strings.Contains(firstText, token) {
			t.Fatalf("chained rowspan split across parts; chunk[0] missing %q: %q", token, firstText)
		}
	}
}

func TestTokenChunkerSplitsLargeCSVTable(t *testing.T) {
	rows := make([][]string, 0, 12)
	for i := 0; i < 12; i++ {
		rows = append(rows, []string{"row-" + string(rune('a'+i)), strings.Repeat("csvdata ", 10)})
	}
	td := &entity.TableData{Grid: gridOf([]string{"id", "payload"}, rows...), HeaderRows: 1}
	chunks := invokeTokenChunks(t, map[string]any{
		"chunk_token_size": 40,
	}, map[string]any{
		"name":          "big.csv",
		"file_type":     "csv",
		"output_format": "json",
		"json": []map[string]any{{
			"doc_type_kwd": "table",
			"table":        td,
			"sheet":        "big.csv",
			"sheet_index":  1,
		}},
	})
	if len(chunks) < 2 {
		t.Fatalf("expected large CSV table to split, got %d", len(chunks))
	}
	for i, ck := range chunks {
		text, _ := ck["text"].(string)
		if !strings.Contains(text, "<th>id</th>") || !strings.Contains(text, "<th>payload</th>") {
			t.Errorf("csv chunk[%d] missing replicated header: %q", i, text)
		}
	}
}

func TestTokenChunkerSplitsCrossPagePDFTable(t *testing.T) {
	rows := make([][]string, 0, 8)
	for i := 0; i < 8; i++ {
		rows = append(rows, []string{"item-" + string(rune('1'+i)), strings.Repeat("pdfcell ", 10)})
	}
	td := &entity.TableData{
		Caption:    "Cross-Page Schedule",
		HeaderRows: 1,
		Grid:       gridOf([]string{"Item", "Detail"}, rows...),
	}
	chunks := invokeTokenChunks(t, map[string]any{
		"chunk_token_size": 45,
	}, map[string]any{
		"name":          "report.pdf",
		"file_type":     "pdf",
		"output_format": "json",
		"json": []map[string]any{{
			"doc_type_kwd": "table",
			"table":        td,
			"_pdf_positions": [][]float64{
				{1, 40, 500, 100, 500},
				{2, 40, 500, 100, 500},
			},
		}},
	})
	if len(chunks) < 2 {
		t.Fatalf("expected cross-page PDF table to split, got %d chunk(s)", len(chunks))
	}
	for i, ck := range chunks {
		if ck["table"] != nil {
			t.Errorf("pdf table chunk[%d] leaked TableData", i)
		}
		text, _ := ck["text"].(string)
		if !strings.Contains(text, "<caption>Cross-Page Schedule</caption>") || !strings.Contains(text, "<th>Item</th>") {
			t.Errorf("pdf table chunk[%d] missing replicated caption/header: %q", i, text)
		}
		if ck["_pdf_positions"] == nil {
			t.Errorf("pdf table chunk[%d] lost _pdf_positions", i)
		}
	}
	// First part should start on page 1 and last part should reach page 2.
	firstPos := decodeChunkMatrix(t, chunks[0]["_pdf_positions"])
	lastPos := decodeChunkMatrix(t, chunks[len(chunks)-1]["_pdf_positions"])
	if firstPos[0][0] != 1 {
		t.Errorf("first sub-table starts on page %v, want 1", firstPos[0][0])
	}
	if lastPos[len(lastPos)-1][0] != 2 {
		t.Errorf("last sub-table ends on page %v, want 2", lastPos[len(lastPos)-1][0])
	}
}

func TestTokenChunkerSpreadsheetMediaContextRespectsSheetBoundaries(t *testing.T) {
	sheet1Table := &entity.TableData{Grid: gridOf([]string{"Col"}, []string{"sheet one data"}), HeaderRows: 1}
	headerOnly := &entity.TableData{Grid: gridOf([]string{"OnlyHeader"}), HeaderRows: 1}
	sheet2Table := &entity.TableData{Grid: gridOf([]string{"Col"}, []string{"sheet two secret"}), HeaderRows: 1}

	chunks := invokeTokenChunks(t, map[string]any{
		"chunk_token_size":   512,
		"image_context_size": 20,
	}, map[string]any{
		"name":          "sheets.xlsx",
		"file_type":     "xlsx",
		"output_format": "json",
		"json": []map[string]any{
			{"doc_type_kwd": "table", "table": sheet1Table, "sheet": "S1", "sheet_index": 1},
			{"doc_type_kwd": "table", "table": headerOnly, "sheet": "S1", "sheet_index": 1},
			{"doc_type_kwd": "image", "image": "img-bytes", "text": "chart", "sheet": "S1", "sheet_index": 1},
			{"doc_type_kwd": "table", "table": sheet2Table, "sheet": "S2", "sheet_index": 2},
		},
	})
	var imgChunk map[string]any
	for _, ck := range chunks {
		if ck["doc_type_kwd"] == "image" {
			imgChunk = ck
			break
		}
	}
	if imgChunk == nil {
		t.Fatalf("spreadsheet image chunk missing: %#v", chunks)
	}
	text, _ := imgChunk["text"].(string)
	if !strings.Contains(text, "sheet one data") {
		t.Fatalf("missing same-sheet data-row context: %q", text)
	}
	if strings.Contains(text, "OnlyHeader") {
		t.Fatalf("header-only table leaked into image context: %q", text)
	}
	if strings.Contains(text, "sheet two secret") {
		t.Fatalf("cross-sheet context leaked into image: %q", text)
	}
}

func TestTokenChunkerMediaContextUsesConfiguredDelimiters(t *testing.T) {
	chunks := invokeTokenChunks(t, map[string]any{
		"chunk_token_size":   512,
		"delimiters":         []string{"\n", "。END"},
		"table_context_size": 1,
	}, map[string]any{
		"name":          "doc.pdf",
		"file_type":     "pdf",
		"output_format": "json",
		"json": []map[string]any{
			{"text": "first。ENDmiddle。ENDlast。END", "doc_type_kwd": "text"},
			{"text": "<table><tr><td>A</td></tr></table>", "doc_type_kwd": "table"},
		},
	})
	var tbl map[string]any
	for _, ck := range chunks {
		if ck["doc_type_kwd"] == "table" {
			tbl = ck
		}
	}
	if tbl == nil {
		t.Fatalf("table chunk missing: %#v", chunks)
	}
	assertMaterializedMediaContext(t, tbl, "last。END<table><tr><td>A</td></tr></table>")
}

func TestTokenChunkerPDFPhysicalOrderAndOutline(t *testing.T) {
	chunks := invokeTokenChunks(t, map[string]any{
		"chunk_token_size": 512,
	}, map[string]any{
		"name":          "book.pdf",
		"file_type":     "pdf",
		"output_format": "json",
		"file": map[string]any{
			"name": "book.pdf",
			"outline": []map[string]any{
				{"title": "Chapter 1", "level": 1},
			},
		},
		"json": []map[string]any{
			{"text": "second page text", "doc_type_kwd": "text", "positions": [][]float64{{2, 10, 100, 10, 20}}},
			{"text": "first page text", "doc_type_kwd": "text", "positions": [][]float64{{1, 10, 100, 10, 20}}},
		},
	})
	if len(chunks) != 1 {
		t.Fatalf("chunks = %#v, want 1 merged chunk", chunks)
	}
	if got := chunks[0]["text"].(string); got != "first page text\nsecond page text" {
		t.Fatalf("text = %q, want physical page order", got)
	}
	outline, ok := chunks[0]["__outline__"].([]any)
	if !ok || len(outline) != 1 {
		t.Fatalf("outline = %#v, want 1 entry", chunks[0]["__outline__"])
	}
}

func TestTokenChunkerPDFChildPositionsFollowSourceText(t *testing.T) {
	chunks := invokeTokenChunks(t, map[string]any{
		"chunk_token_size":    512,
		"delimiters":          []string{"#"},
		"children_delimiters": []string{"#"},
	}, map[string]any{
		"name":          "source.pdf",
		"file_type":     "pdf",
		"output_format": "json",
		"json": []map[string]any{
			{"text": "上一段的长长长长长长长长长长长长长长长长长长长长长长长长长长长句。", "doc_type_kwd": "text", "positions": [][]float64{{1, 10, 200, 10, 40}}},
			{"text": "#", "doc_type_kwd": "text", "positions": [][]float64{{1, 10, 20, 45, 55}}},
			{"text": "本段第一句。", "doc_type_kwd": "text", "positions": [][]float64{{1, 10, 200, 60, 75}}},
			{"text": "本段第二句。", "doc_type_kwd": "text", "positions": [][]float64{{1, 10, 200, 80, 95}}},
		},
	})
	if len(chunks) != 2 {
		t.Fatalf("got %d chunks, want 2: %#v", len(chunks), chunks)
	}
	wantPos := [][][]float64{
		{{1, 10, 200, 10, 40}, {1, 10, 20, 45, 55}},
		{{1, 10, 200, 60, 75}, {1, 10, 200, 80, 95}},
	}
	for i, want := range wantPos {
		if got := decodeChunkMatrix(t, chunks[i]["positions"]); !reflect.DeepEqual(got, want) {
			t.Errorf("chunk %d positions = %v, want %v", i, got, want)
		}
	}
}

func TestTokenChunkerPDFChildPositionsFollowPageOrder(t *testing.T) {
	chunks := invokeTokenChunks(t, map[string]any{
		"chunk_token_size":    512,
		"delimiters":          []string{"#"},
		"children_delimiters": []string{"#"},
	}, map[string]any{
		"name":          "source.pdf",
		"file_type":     "pdf",
		"output_format": "json",
		"json": []map[string]any{
			{"text": "second page", "doc_type_kwd": "text", "positions": [][]float64{{2, 10, 100, 10, 20}}},
			{"text": "first page", "doc_type_kwd": "text", "positions": [][]float64{{1, 10, 100, 10, 20}}},
			{"text": "#", "doc_type_kwd": "text", "positions": [][]float64{{1, 10, 20, 25, 35}}},
		},
	})
	if len(chunks) != 2 {
		t.Fatalf("got %d chunks, want 2: %#v", len(chunks), chunks)
	}
	wantPos := [][][]float64{
		{{1, 10, 100, 10, 20}, {1, 10, 20, 25, 35}},
		{{2, 10, 100, 10, 20}},
	}
	for i, want := range wantPos {
		if got := decodeChunkMatrix(t, chunks[i]["positions"]); !reflect.DeepEqual(got, want) {
			t.Errorf("chunk %d positions = %v, want %v", i, got, want)
		}
	}
}

func TestTokenChunkerPDFOverlapChildPositionsIncludeSourceTail(t *testing.T) {
	// Two paragraphs that cannot merge under budget=8, producing an overlap on
	// chunk 1, then split into children by "#".
	p1 := "alpha beta gamma delta epsilon"
	p2 := "zeta eta#theta iota"
	budget := tokenizeStr(p1) + 4
	chunks := invokeTokenChunks(t, map[string]any{
		"chunk_token_size":    budget,
		"overlapped_percent":  40,
		"delimiters":          []string{"\n"},
		"children_delimiters": []string{"#"},
	}, map[string]any{
		"name":          "overlap.pdf",
		"file_type":     "pdf",
		"output_format": "json",
		"json": []map[string]any{
			{"text": p1, "doc_type_kwd": "text", "positions": [][]float64{{1, 10, 200, 0, 100}}},
			{"text": p2, "doc_type_kwd": "text", "positions": [][]float64{{1, 10, 200, 200, 300}}},
		},
	})
	if len(chunks) != 3 {
		t.Fatalf("got %d chunks, want 3 (p1 + 2 children of overlapped p2): %q", len(chunks), chunkTexts(chunks))
	}
	// First child of chunk 1 contains the overlap tail from p1 plus "zeta eta#",
	// so its positions must carry p1's tail (top > 0, bottom == 100) AND p2's head.
	child1Pos := decodeChunkMatrix(t, chunks[1]["positions"])
	if len(child1Pos) < 2 {
		t.Fatalf("overlapped child 1 positions = %v, want tail of p1 plus head of p2", child1Pos)
	}
	if child1Pos[0][3] <= 0 || child1Pos[0][4] != 100 {
		t.Errorf("overlapped child 1 p1-tail box = %v, want top>0 bottom=100", child1Pos[0])
	}
	// Second child of chunk 1 ("theta iota") lies strictly inside p2, so it must
	// NOT inherit p1's box.
	child2Pos := decodeChunkMatrix(t, chunks[2]["positions"])
	if len(child2Pos) != 1 || child2Pos[0][3] < 200 || child2Pos[0][4] != 300 {
		t.Errorf("child 2 positions = %v, want strictly inside p2 [200..300]", child2Pos)
	}
}

func TestTokenChunkerPDFCustomChildrenPositionsFollowSourceText(t *testing.T) {
	chunks := invokeTokenChunks(t, map[string]any{
		"chunk_token_size":    512,
		"delimiters":          []string{"\n"},
		"children_delimiters": []string{"`##`"},
	}, map[string]any{
		"name":          "custom_child.pdf",
		"file_type":     "pdf",
		"output_format": "json",
		"json": []map[string]any{
			{"text": "a###", "doc_type_kwd": "text", "positions": [][]float64{{1, 10, 200, 0, 100}}},
		},
	})
	if want := []string{"a", "#"}; !reflect.DeepEqual(chunkTexts(chunks), want) {
		t.Fatalf("texts = %q, want %q", chunkTexts(chunks), want)
	}
	wantBounds := [][2]float64{{0, 25}, {75, 100}}
	for i, want := range wantBounds {
		pos := decodeChunkMatrix(t, chunks[i]["positions"])
		if len(pos) != 1 || pos[0][3] != want[0] || pos[0][4] != want[1] {
			t.Errorf("child %d positions = %v, want bounds %v", i, pos, want)
		}
	}
}

func TestTokenChunkerMarkdownCodeBlock(t *testing.T) {
	p, err := parser.NewMarkdownParser(parser.GoMarkdown)
	if err != nil {
		t.Fatal(err)
	}
	const code = "if enabled:\n    print(\"SEP\")"
	run := func(t *testing.T, before, after, delimiter string, size int) []string {
		t.Helper()
		md := before + "~~~python\n" + code + "\n~~~\n" + after
		parsed := p.ParseWithResult(t.Context(), "example.md", []byte(md))
		if parsed.Err != nil {
			t.Fatal(parsed.Err)
		}
		return chunkTexts(invokeTokenChunks(t, map[string]any{
			"chunk_token_size": size, "delimiters": []string{delimiter},
		}, map[string]any{
			"name": "example.md", "file_type": "md", "output_format": "json", "json": parsed.JSON,
		}))
	}

	const size = 4
	t.Run("custom delimiters preserve oversized records", func(t *testing.T) {
		const prose = "This prose record exceeds four tokens"
		got := run(t, prose+"SEPright\n\n", "\ntail", "`SEP`", size)
		if want := []string{prose, "right", code, "tail"}; !reflect.DeepEqual(got, want) {
			t.Fatalf("got %q, want %q", got, want)
		}
	})
	t.Run("newline keeps fitting code together", func(t *testing.T) {
		got := run(t, "Introduction to the following example\n\n", "", "\n", tokenizeStr("\n"+code))
		if len(got) != 2 || got[1] != "\n"+code {
			t.Fatalf("got %q, want introduction followed by intact code", got)
		}
	})
	t.Run("bare delimiter enforces token cap on oversized code", func(t *testing.T) {
		got := run(t, "", "", "\n", size)
		if strings.Join(got, "") != code {
			t.Fatalf("got %q, want lossless split of %q", got, code)
		}
		for _, part := range got {
			if tokenizeStr(part) > size {
				t.Fatalf("chunk %q exceeds %d tokens", part, size)
			}
		}
	})
}

func TestTokenChunkerMarkdownHeadingsTablesAndImages(t *testing.T) {
	td := &entity.TableData{Grid: gridOf([]string{"K", "V"}, []string{"a", "1"}, []string{"b", "2"}), HeaderRows: 1}
	chunks := invokeTokenChunks(t, map[string]any{
		"chunk_token_size": 512,
	}, map[string]any{
		"name":          "readme.md",
		"file_type":     "md",
		"output_format": "json",
		"json": []map[string]any{
			{"text": "# Heading", "doc_type_kwd": "text", "layout": "heading"},
			{"text": "Body paragraph.", "doc_type_kwd": "text"},
			{"table": td, "doc_type_kwd": "table"},
			{"text": "diagram", "image": "img-bytes", "doc_type_kwd": "image"},
		},
	})
	if len(chunks) != 3 {
		t.Fatalf("chunks = %#v, want 3 (heading+body, table, image)", chunks)
	}
	if chunks[0]["doc_type_kwd"] != "text" || chunks[1]["doc_type_kwd"] != "table" || chunks[2]["doc_type_kwd"] != "image" {
		t.Fatalf("unexpected chunk types: %#v", chunks)
	}
	if got := chunks[1]["text"].(string); got != tableutil.RenderTableHTML(td) {
		t.Fatalf("markdown table HTML = %q, want %q", got, tableutil.RenderTableHTML(td))
	}
}

func TestTokenChunkerSplitTableRoutesDOCXRowIndexFigures(t *testing.T) {
	td := &entity.TableData{
		HeaderRows: 1,
		Grid: gridOf([]string{"Col", "Val"},
			[]string{"r1", strings.Repeat("alpha ", 12)},
			[]string{"r2", strings.Repeat("beta ", 12)},
			[]string{"r3", strings.Repeat("gamma ", 12)},
			[]string{"r4", strings.Repeat("delta ", 12)},
		),
	}
	// Producers (docx_ir / html_parser) emit 1-based grid row_index:
	// 1 = header, 2 = r1 (data 0), 3 = r2 (data 1), 4 = r3 (data 2), 5 = r4 (data 3).
	cases := []struct {
		name       string
		rowIndex   string
		wantMarker string
	}{
		{name: "header row lands on first part", rowIndex: "1", wantMarker: "<td>r1</td>"},
		{name: "first data row", rowIndex: "2", wantMarker: "<td>r1</td>"},
		{name: "middle data row", rowIndex: "4", wantMarker: "<td>r3</td>"},
		{name: "last data row", rowIndex: "5", wantMarker: "<td>r4</td>"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			figSrc := schema.ChunkDoc{
				DocType: "image",
				Image:   "img-bytes",
				Extra:   map[string]json.RawMessage{"row_index": json.RawMessage(tc.rowIndex)},
			}
			unit := schema.ChunkDoc{
				DocType:   "table",
				TableData: td,
				Figures:   []schema.ChunkFigure{{Source: &figSrc, Index: 1}},
			}
			parts := splitTokenTable(unit, 25, "doc-1")
			if len(parts) < 3 {
				t.Fatalf("expected split into >=3 parts, got %d", len(parts))
			}
			figPart := -1
			for i, part := range parts {
				if len(part.Figures) > 0 {
					if figPart != -1 {
						t.Fatalf("figure duplicated across parts %d and %d", figPart, i)
					}
					figPart = i
				}
			}
			if figPart < 0 {
				t.Fatal("figure dropped during table split")
			}
			if !strings.Contains(parts[figPart].Text, tc.wantMarker) {
				t.Fatalf("row_index=%s figure routed to part %d (%q), want part carrying %s", tc.rowIndex, figPart, parts[figPart].Text, tc.wantMarker)
			}
		})
	}
}

func TestTokenChunkerBareDelimiterMediaContextStaysLossless(t *testing.T) {
	chunks := invokeTokenChunks(t, map[string]any{
		"chunk_token_size":   512,
		"delimiters":         []string{"。"},
		"table_context_size": 20,
	}, map[string]any{
		"name":          "doc.txt",
		"file_type":     "txt",
		"output_format": "json",
		"json": []map[string]any{
			{"text": "第一句。第二句。", "doc_type_kwd": "text"},
			{"text": "<table><tr><td>A</td></tr></table>", "doc_type_kwd": "table"},
		},
	})
	var tbl map[string]any
	for _, ck := range chunks {
		if ck["doc_type_kwd"] == "table" {
			tbl = ck
		}
	}
	if tbl == nil {
		t.Fatalf("table chunk missing: %#v", chunks)
	}
	// Bare "。" fragments from the same paragraph must stay concatenated
	// without injecting a synthetic newline.
	assertMaterializedMediaContext(t, tbl, "第一句。第二句。<table><tr><td>A</td></tr></table>")
}

func TestTokenChunkerPDFGeometryDrivenByDataShapeNotFileType(t *testing.T) {
	t.Run("spreadsheet items are never sorted as PDF boxes", func(t *testing.T) {
		chunks := invokeTokenChunks(t, map[string]any{
			"chunk_token_size": 512,
		}, map[string]any{
			"name":          "unnamed",
			"output_format": "json",
			"json": []map[string]any{
				{"text": "first item", "doc_type_kwd": "text", "sheet": "Sheet1", "sheet_index": 1, "positions": [][]float64{{1, 1, 1, 5, 6}}},
				{"text": "second item", "doc_type_kwd": "text", "sheet": "Sheet1", "sheet_index": 1, "positions": [][]float64{{1, 2, 2, 1, 2}}},
			},
		})
		if len(chunks) != 1 || chunks[0]["text"] != "first item\nsecond item" {
			t.Fatalf("spreadsheet items were unexpectedly reordered: %#v", chunks)
		}
	})

	t.Run("layout-positioned JSON items sort in physical order regardless of file_type", func(t *testing.T) {
		chunks := invokeTokenChunks(t, map[string]any{
			"chunk_token_size": 512,
		}, map[string]any{
			"name":          "docling.json",
			"file_type":     "json",
			"output_format": "json",
			"json": []map[string]any{
				{"text": "page two", "doc_type_kwd": "text", "positions": [][]float64{{2, 10, 100, 10, 20}}},
				{"text": "page one", "doc_type_kwd": "text", "positions": [][]float64{{1, 10, 100, 10, 20}}},
			},
		})
		if len(chunks) != 1 || chunks[0]["text"] != "page one\npage two" {
			t.Fatalf("layout-positioned items not ordered by page: %#v", chunks)
		}
	})
}

func TestTokenChunkerDecodeSkipsEagerTableHTMLMaterialization(t *testing.T) {
	td := &entity.TableData{
		HeaderRows: 1,
		Grid:       gridOf([]string{"K", "V"}, []string{"a", "1"}, []string{"b", "2"}),
	}
	up, err := decodeChunkerFromUpstreamRaw(map[string]any{
		"name":          "big.xlsx",
		"file_type":     "xlsx",
		"output_format": "json",
		"json": []map[string]any{{
			"doc_type_kwd": "table",
			"table":        td,
		}},
	})
	if err != nil {
		t.Fatalf("decodeChunkerFromUpstreamRaw: %v", err)
	}
	if len(up.JSONResult) != 1 || up.JSONResult[0].TableData == nil {
		t.Fatalf("expected structured TableData preserved: %+v", up.JSONResult)
	}
	if up.JSONResult[0].Text != "" {
		t.Fatalf("expected raw decode to skip eager full-table HTML render, got %q", up.JSONResult[0].Text)
	}
}

func TestTokenChunkerStructuredTableOverridesStaleText(t *testing.T) {
	td := &entity.TableData{
		HeaderRows: 1,
		Grid:       gridOf([]string{"Col"}, []string{"authoritative"}),
	}
	chunks := invokeTokenChunks(t, map[string]any{
		"chunk_token_size": 512,
	}, map[string]any{
		"name":          "sheet.xlsx",
		"file_type":     "xlsx",
		"output_format": "json",
		"json": []map[string]any{{
			"doc_type_kwd": "table",
			"text":         "<table><tr><td>stale-text</td></tr></table>",
			"table":        td,
		}},
	})
	if len(chunks) != 1 {
		t.Fatalf("chunks = %#v, want 1", chunks)
	}
	got, _ := chunks[0]["text"].(string)
	want := tableutil.RenderTableHTML(td)
	if got != want {
		t.Fatalf("table text = %q, want authoritative TableData HTML %q", got, want)
	}
}

func TestTokenChunkerSplitTableFigureWithoutRowIndexFallsBackToFirstPart(t *testing.T) {
	td := &entity.TableData{
		HeaderRows: 1,
		Grid: gridOf([]string{"Col", "Val"},
			[]string{"r1", strings.Repeat("alpha ", 12)},
			[]string{"r2", strings.Repeat("beta ", 12)},
			[]string{"r3", strings.Repeat("gamma ", 12)},
		),
	}
	figSrc := schema.ChunkDoc{DocType: "image", Image: "img-bytes"}
	unit := schema.ChunkDoc{
		DocType:   "table",
		TableData: td,
		Figures:   []schema.ChunkFigure{{Source: &figSrc, Index: 0}},
	}
	parts := splitTokenTable(unit, 25, "doc-1")
	if len(parts) < 2 {
		t.Fatalf("expected split into >=2 parts, got %d", len(parts))
	}
	if len(parts[0].Figures) != 1 {
		t.Fatalf("part 0 figures = %d, want 1 fallback figure", len(parts[0].Figures))
	}
	for i := 1; i < len(parts); i++ {
		if len(parts[i].Figures) != 0 {
			t.Errorf("part %d unexpectedly received fallback figure", i)
		}
	}
}

func TestTokenChunkerSingleChunkSpreadsheetPreservesSourcePositions(t *testing.T) {
	td := &entity.TableData{
		HeaderRows: 1,
		Grid:       gridOf([]string{"Q", "A"}, []string{"q1", "a1"}),
	}
	positions := [][]float64{
		{1, 1, 1, 1, 2},
		{1, 42, 42, 1, 2},
	}
	chunks := invokeTokenChunks(t, map[string]any{
		"chunk_token_size": 512,
	}, map[string]any{
		"name":          "small.xlsx",
		"file_type":     "xlsx",
		"output_format": "json",
		"json": []map[string]any{{
			"doc_type_kwd": "table",
			"table":        td,
			"sheet":        "Sheet1",
			"sheet_index":  1,
			"positions":    positions,
		}},
	})
	if len(chunks) != 1 {
		t.Fatalf("chunks = %#v, want 1", chunks)
	}
	if got := decodeChunkMatrix(t, chunks[0]["positions"]); !reflect.DeepEqual(got, positions) {
		t.Fatalf("single-chunk spreadsheet positions = %v, want original order %v", got, positions)
	}
}

func TestTokenChunkerCrossItemCustomDelimiterPreservesPDFChildPositions(t *testing.T) {
	chunks := invokeTokenChunks(t, map[string]any{
		"chunk_token_size":    512,
		"delimiters":          []string{"\n", "`段\n落`"},
		"children_delimiters": []string{"#"},
	}, map[string]any{
		"name":          "cross.pdf",
		"file_type":     "pdf",
		"output_format": "json",
		"json": []map[string]any{
			{"text": "A段", "doc_type_kwd": "text", "positions": [][]float64{{1, 10, 200, 0, 50}}},
			{"text": "落B#C", "doc_type_kwd": "text", "positions": [][]float64{{1, 10, 200, 100, 200}}},
		},
	})
	if want := []string{"A", "B#", "C"}; !reflect.DeepEqual(chunkTexts(chunks), want) {
		t.Fatalf("texts = %q, want %q", chunkTexts(chunks), want)
	}
	// Child "C" lies strictly in the tail of item 2 ([100..200]), never item 1.
	posC := decodeChunkMatrix(t, chunks[2]["positions"])
	if len(posC) != 1 || posC[0][3] <= 100 || posC[0][4] != 200 {
		t.Fatalf("child C positions = %v, want tail slice inside [100..200]", posC)
	}
}

func TestTokenChunkerPDFCRLFChildPositionsFollowSourceText(t *testing.T) {
	chunks := invokeTokenChunks(t, map[string]any{
		"chunk_token_size":    512,
		"delimiters":          []string{"#"},
		"children_delimiters": []string{"#"},
	}, map[string]any{
		"name":          "crlf.pdf",
		"file_type":     "pdf",
		"output_format": "json",
		"json": []map[string]any{
			{"text": "line1\r\n#line2\r\n", "doc_type_kwd": "text", "positions": [][]float64{{1, 10, 200, 0, 100}}},
		},
	})
	if len(chunks) != 2 {
		t.Fatalf("chunks = %q, want 2", chunkTexts(chunks))
	}
	pos0 := decodeChunkMatrix(t, chunks[0]["positions"])
	pos1 := decodeChunkMatrix(t, chunks[1]["positions"])
	if len(pos0) != 1 || len(pos1) != 1 || pos0[0][4] > pos1[0][3]+0.01 {
		t.Fatalf("CRLF child positions did not split cleanly: pos0=%v pos1=%v", pos0, pos1)
	}
}

func TestTokenChunkerStructuredTableDispatchesWithoutDocType(t *testing.T) {
	td := &entity.TableData{
		HeaderRows: 1,
		Grid: [][]entity.TableCell{
			{{Text: "Col"}, {Text: "Value"}},
			{{Text: "r1"}, {Text: strings.Repeat("alpha ", 16)}},
			{{Text: "r2"}, {Text: strings.Repeat("beta ", 16)}},
			{{Text: "r3"}, {Text: strings.Repeat("gamma ", 16)}},
		},
	}

	t.Run("bare delimiter mode", func(t *testing.T) {
		chunks := invokeTokenChunks(t, map[string]any{
			"chunk_token_size": 30,
			"delimiters":       []string{"\n"},
		}, map[string]any{
			"name":          "table.xlsx",
			"output_format": "json",
			"json":          []map[string]any{{"table": td}},
		})
		if len(chunks) < 2 {
			t.Fatalf("expected split table chunks when doc_type_kwd omitted, got %d: %#v", len(chunks), chunks)
		}
		for i, ck := range chunks {
			if ck["doc_type_kwd"] != "table" {
				t.Fatalf("chunk[%d] doc_type_kwd = %v, want table", i, ck["doc_type_kwd"])
			}
			txt, _ := ck["text"].(string)
			if !strings.Contains(txt, "<th>Col</th>") {
				t.Fatalf("chunk[%d] missing replicated header: %q", i, txt)
			}
		}
	})

	t.Run("custom delimiter mode", func(t *testing.T) {
		chunks := invokeTokenChunks(t, map[string]any{
			"chunk_token_size": 30,
			"delimiters":       []string{"\n", "`---`"},
		}, map[string]any{
			"name":          "mixed.json",
			"output_format": "json",
			"json": []map[string]any{
				{"text": "before"},
				{"table": td},
				{"text": "after"},
			},
		})
		tableCount := 0
		for _, ck := range chunks {
			if ck["doc_type_kwd"] == "table" {
				tableCount++
				txt, _ := ck["text"].(string)
				if !strings.Contains(txt, "<th>Col</th>") {
					t.Fatalf("table chunk missing header: %q", txt)
				}
			}
		}
		if tableCount < 2 {
			t.Fatalf("expected split table chunks in custom delimiter mode, got %d tables in %#v", tableCount, chunks)
		}
	})
}

func TestTokenChunkerRejectsNegativeTableHeaderRows(t *testing.T) {
	c, err := NewTokenChunker(map[string]any{
		"chunk_token_size": 30,
		"delimiters":       []string{"\n"},
	})
	if err != nil {
		t.Fatal(err)
	}
	out, err := c.Invoke(t.Context(), nil, map[string]any{
		"name":          "bad.json",
		"output_format": "json",
		"json": []map[string]any{{
			"table": map[string]any{
				"header_rows": -1,
				"grid":        [][]map[string]any{{{"text": "x"}}},
			},
		}},
	})
	if err != nil {
		t.Fatalf("unexpected Go error: %v", err)
	}
	errMsg, _ := out["_ERROR"].(string)
	if !strings.Contains(errMsg, "header_rows") {
		t.Fatalf("_ERROR = %q, want negative header_rows error", errMsg)
	}

	// Zero-header tables remain valid.
	chunks := invokeTokenChunks(t, map[string]any{
		"chunk_token_size": 30,
		"delimiters":       []string{"\n"},
	}, map[string]any{
		"name":          "zero_header.json",
		"output_format": "json",
		"json": []map[string]any{{
			"table": &entity.TableData{
				HeaderRows: 0,
				Grid: [][]entity.TableCell{
					{{Text: strings.Repeat("row1 ", 16)}},
					{{Text: strings.Repeat("row2 ", 16)}},
				},
			},
		}},
	})
	if len(chunks) < 2 {
		t.Fatalf("zero-header table chunks = %d, want >= 2", len(chunks))
	}
}

func TestTokenChunkerCRLFCustomDelimiterBoundary(t *testing.T) {
	chunks := invokeTokenChunks(t, map[string]any{
		"chunk_token_size": 512,
		"delimiters":       []string{"`A\nB`"},
	}, map[string]any{
		"name":          "records.txt",
		"output_format": "json",
		"json": []map[string]any{
			{"text": "first", "doc_type_kwd": "text"},
			{"text": "A\r\nBsecond", "doc_type_kwd": "text"},
		},
	})
	if want := []string{"first", "second"}; !reflect.DeepEqual(chunkTexts(chunks), want) {
		t.Fatalf("texts = %q, want %q", chunkTexts(chunks), want)
	}
}

func TestTokenChunkerNamedSheetTableUsesSpreadsheetPositionSlicing(t *testing.T) {
	td := &entity.TableData{
		HeaderRows: 1,
		Grid: [][]entity.TableCell{
			{{Text: "Col"}, {Text: "Value"}},
			{{Text: "r1"}, {Text: strings.Repeat("alpha ", 16)}},
			{{Text: "r2"}, {Text: strings.Repeat("beta ", 16)}},
			{{Text: "r3"}, {Text: strings.Repeat("gamma ", 16)}},
		},
	}
	positions := [][]float64{
		{0, 1, 1, 1, 2},
		{0, 2, 2, 1, 2},
		{0, 3, 3, 1, 2},
		{0, 4, 4, 1, 2},
	}
	chunks := invokeTokenChunks(t, map[string]any{
		"chunk_token_size": 30,
		"delimiters":       []string{"\n"},
	}, map[string]any{
		"name":          "named_sheet.xlsx",
		"output_format": "json",
		"json": []map[string]any{{
			"doc_type_kwd": "table",
			"table":        td,
			"sheet":        "Sheet1", // no sheet_index
			"positions":    positions,
		}},
	})
	if len(chunks) < 2 {
		t.Fatalf("chunks = %d, want >= 2", len(chunks))
	}
	rowLabels := []struct {
		marker string
		tuple  []float64
	}{
		{"<td>r1</td>", positions[1]},
		{"<td>r2</td>", positions[2]},
		{"<td>r3</td>", positions[3]},
	}
	seen := make(map[string]bool, len(rowLabels))
	for i, ck := range chunks {
		txt, _ := ck["text"].(string)
		var dataTuples [][]float64
		for _, rl := range rowLabels {
			if strings.Contains(txt, rl.marker) {
				if seen[rl.marker] {
					t.Fatalf("chunk[%d] duplicated data row %s", i, rl.marker)
				}
				seen[rl.marker] = true
				dataTuples = append(dataTuples, rl.tuple)
			}
		}
		if len(dataTuples) == 0 {
			t.Fatalf("chunk[%d] contains no expected data rows: %q", i, txt)
		}
		// Preview order places the first data row first, followed by the
		// replicated header row, then any remaining data rows in this part.
		want := append([][]float64{dataTuples[0], positions[0]}, dataTuples[1:]...)
		if got := decodeChunkMatrix(t, ck["positions"]); !reflect.DeepEqual(got, want) {
			t.Fatalf("chunk[%d] positions = %v, want %v", i, got, want)
		}
	}
	for _, rl := range rowLabels {
		if !seen[rl.marker] {
			t.Fatalf("data row %s missing from split parts", rl.marker)
		}
	}
}

func TestTokenChunkerSpreadsheetTextPositionsNotSlicedByPDFRatio(t *testing.T) {
	wantPos := [][]float64{{0, 2, 2, 1, 4}}
	cases := []struct {
		name   string
		params map[string]any
		text   string
	}{
		{
			name:   "delimiter split",
			params: map[string]any{"chunk_token_size": 512, "delimiters": []string{"`---`"}},
			text:   "first cell---second cell",
		},
		{
			name:   "oversized hard split",
			params: map[string]any{"chunk_token_size": 10, "delimiters": []string{"\n"}},
			text:   strings.Repeat("word ", 25),
		},
		{
			name:   "children delimiter split",
			params: map[string]any{"chunk_token_size": 512, "delimiters": []string{"\n"}, "children_delimiters": []string{"#"}},
			text:   "part1#part2#part3",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			chunks := invokeTokenChunks(t, tc.params, map[string]any{
				"name":          "sheet.xlsx",
				"output_format": "json",
				"json": []map[string]any{{
					"doc_type_kwd": "text",
					"text":         tc.text,
					"sheet":        "Sheet1",
					"sheet_index":  0,
					"positions":    wantPos,
				}},
			})
			if len(chunks) < 2 {
				t.Fatalf("chunks = %d, want >= 2", len(chunks))
			}
			for i, ck := range chunks {
				if got := decodeChunkMatrix(t, ck["positions"]); !reflect.DeepEqual(got, wantPos) {
					t.Fatalf("chunk[%d] positions = %v, want intact spreadsheet tuple %v", i, got, wantPos)
				}
			}
		})
	}
}

func decodeChunkMatrix(t *testing.T, v any) [][]float64 {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out [][]float64
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("decode matrix %s: %v", string(raw), err)
	}
	return out
}

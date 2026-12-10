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
	"fmt"
	"reflect"
	"strings"
	"testing"

	"ragflow/internal/ingestion/component/schema"
)

func TestMergeGeneralUnitsAllowsOneBoundaryOverflow(t *testing.T) {
	units := []schema.ChunkDoc{
		{Text: "alpha", DocType: "text", TKNums: intPtr(2)},
		{Text: "beta", DocType: "text", TKNums: intPtr(2)},
		{Text: "gamma", DocType: "text", TKNums: intPtr(2)},
	}

	got := mergeGeneralUnits(units, 3, 0, "\n")
	if texts := generalChunkTexts(got); !reflect.DeepEqual(texts, []string{"alpha\nbeta", "gamma"}) {
		t.Fatalf("texts = %q, want [alpha\\nbeta gamma]", texts)
	}
	if count := intValue(got[0].TKNums); count != 4 {
		t.Errorf("first chunk tokens = %d, want running sum 4", count)
	}
}

func TestMergeGeneralUnitsWithSourcesCompactsRowsAndTracksPDFSpans(t *testing.T) {
	page1 := json.RawMessage(`[[1,10,20,30,40]]`)
	page2 := json.RawMessage(`[[2,11,21,31,41]]`)
	page3 := json.RawMessage(`[[3,12,22,32,42]]`)
	units := []schema.ChunkDoc{
		{Text: " "},
		{Text: "甲", TKNums: intPtr(2), PDFPositions: page1},
		{Text: "beta", TKNums: intPtr(2), PDFPositions: page2},
		{Text: "tail", TKNums: intPtr(2), PDFPositions: page3},
	}
	first := &units[0]
	rows, spans := mergeGeneralUnitsWithSources(units, pdfUnitSources(units), 3, 0, "\n")
	if got := generalChunkTexts(rows); !reflect.DeepEqual(got, []string{"甲\nbeta", "tail"}) {
		t.Fatalf("merged text = %q", got)
	}
	if &rows[0] != first {
		t.Fatal("merged rows did not reuse the input backing array")
	}
	want := [][]pdfSourceSpan{
		{{start: 0, end: len("甲"), pdfPositions: page1}, {start: len("甲\n"), end: len("甲\nbeta"), pdfPositions: page2}},
		{{start: 0, end: len("tail"), pdfPositions: page3}},
	}
	if !reflect.DeepEqual(spans, want) {
		t.Fatalf("source spans = %+v, want %+v", spans, want)
	}
}

// TestSameSpreadsheetTableUsesPositionSheet covers the media-context sheet
// guard once carried by merged row runs: identity falls through to the
// positions matrix when the sheet fields are absent.
func TestSameSpreadsheetTableUsesPositionSheet(t *testing.T) {
	one := schema.ChunkDoc{Text: "sheet-1", Positions: json.RawMessage(`[[1,2,2,1,2]]`)}
	two := schema.ChunkDoc{Text: "sheet-2", Positions: json.RawMessage(`[[2,2,2,1,2]]`)}
	if !sameSpreadsheetTable(one, one) {
		t.Errorf("same position sheet rejected")
	}
	if sameSpreadsheetTable(one, two) {
		t.Errorf("different position sheets accepted")
	}
}

func TestMergeGeneralUnitsMergesWhenCurrentEqualsCap(t *testing.T) {
	units := []schema.ChunkDoc{
		{Text: "at cap", DocType: "text", TKNums: intPtr(3)},
		{Text: "overflow", DocType: "text", TKNums: intPtr(1)},
	}

	got := mergeGeneralUnits(units, 3, 0, "\n")
	if texts := generalChunkTexts(got); !reflect.DeepEqual(texts, []string{"at cap\noverflow"}) {
		t.Fatalf("texts = %q, want one overflow chunk", texts)
	}
}

func TestMergeGeneralUnitsKeepsOversizedAtomWhole(t *testing.T) {
	units := []schema.ChunkDoc{
		{Text: "before", DocType: "text", TKNums: intPtr(2)},
		{Text: "oversized atom stays whole", DocType: "text", TKNums: intPtr(8)},
		{Text: "after", DocType: "text", TKNums: intPtr(1)},
	}

	got := mergeGeneralUnits(units, 3, 0, "\n")
	if texts := generalChunkTexts(got); !reflect.DeepEqual(texts, []string{"before", "oversized atom stays whole", "after"}) {
		t.Fatalf("texts = %q", texts)
	}
}

func TestMergeGeneralUnitsAppliesUnconditionalCharacterOverlap(t *testing.T) {
	units := []schema.ChunkDoc{
		{Text: "abcdefghij@@1\t0\t1\t2\t3##", DocType: "text", TKNums: intPtr(2)},
		{Text: "klmnopqrst", DocType: "text", TKNums: intPtr(2)},
		{Text: "uvwxyzABCD", DocType: "text", TKNums: intPtr(2)},
	}

	got := mergeGeneralUnits(units, 2, 50, "\n")
	if texts := generalChunkTexts(got); !reflect.DeepEqual(texts, []string{
		"abcdefghij@@1\t0\t1\t2\t3##",
		"fghij\nklmnopqrst",
		"mnopqrst\nuvwxyzABCD",
	}) {
		t.Fatalf("texts = %q", texts)
	}
	if intValue(got[1].TKNums) <= 2 {
		t.Errorf("overlap was trimmed to cap: token count = %d", intValue(got[1].TKNums))
	}
}

func TestApplyGeneralOverlapDoesNotAccumulatePositions(t *testing.T) {
	position := func(page int) json.RawMessage {
		return json.RawMessage(fmt.Sprintf("[[%d,0,10,0,5]]", page))
	}
	chunks := []schema.ChunkDoc{
		{Text: "alpha beta", DocType: "text", PDFPositions: position(1), Positions: position(1)},
		{Text: "gamma delta", DocType: "text", PDFPositions: position(2), Positions: position(2)},
		{Text: "epsilon zeta", DocType: "text", PDFPositions: position(3), Positions: position(3)},
	}

	got := applyGeneralOverlap(chunks, 50, "\n")
	if len(got) != 3 {
		t.Fatalf("chunks = %d, want 3", len(got))
	}
	if string(got[1].PDFPositions) != string(position(2)) || string(got[1].Positions) != string(position(2)) {
		t.Fatalf("second overlap chunk inherited prior positions: pdf=%s positions=%s", got[1].PDFPositions, got[1].Positions)
	}
	if string(got[2].PDFPositions) != string(position(3)) || string(got[2].Positions) != string(position(3)) {
		t.Fatalf("third overlap chunk accumulated prior positions: pdf=%s positions=%s", got[2].PDFPositions, got[2].Positions)
	}
}

func TestMergeMarkdownUnitsCarriesCharacterOverlapIntoNextBudget(t *testing.T) {
	units := []schema.ChunkDoc{
		{Text: "alpha beta", DocType: "text"},
		{Text: "gamma delta", DocType: "text"},
		{Text: "epsilon zeta", DocType: "text"},
		{Text: "eta theta", DocType: "text"},
	}
	for i := range units {
		units[i].TKNums = intPtr(tokenizeStr(units[i].Text))
	}
	target := intValue(units[0].TKNums) + intValue(units[1].TKNums)

	got := mergeMarkdownUnits(markdownSplit{chunks: units, blockStarts: []bool{true, true, true, true}, shortHeadings: []bool{false, false, false, false}}, target, 50)
	want := []string{
		"alpha beta\ngamma delta",
		"gamma delta\nepsilon zeta",
		"epsilon zeta\neta theta",
	}
	if texts := generalChunkTexts(got); !reflect.DeepEqual(texts, want) {
		t.Fatalf("markdown overlap = %q, want %q", texts, want)
	}
}

func TestMergeMarkdownUnitsOverlapKeepsCurrentChunkMetadata(t *testing.T) {
	previousPage := 4
	currentPage := 5
	units := []schema.ChunkDoc{
		{
			Text:       "alpha beta",
			DocType:    "text",
			Image:      "previous-image",
			ImgID:      "previous-image-id",
			PageNumber: &previousPage,
			Positions:  json.RawMessage(`[[0,0,10,0,10]]`),
			Extra:      map[string]json.RawMessage{"previous": json.RawMessage(`true`)},
		},
		{
			Text:       "gamma delta",
			DocType:    "text",
			PageNumber: &currentPage,
			Positions:  json.RawMessage(`[[0,0,10,20,30]]`),
			Extra:      map[string]json.RawMessage{"current": json.RawMessage(`true`)},
		},
	}
	for i := range units {
		units[i].TKNums = intPtr(tokenizeStr(units[i].Text))
	}

	target := intValue(units[0].TKNums)
	got := mergeMarkdownUnits(markdownSplit{chunks: units, blockStarts: []bool{true, true}, shortHeadings: []bool{false, false}}, target, 50)
	if len(got) != 2 {
		t.Fatalf("chunks = %#v, want previous and overlapped current chunks", got)
	}
	if got[1].Text == "gamma delta" || !strings.HasSuffix(got[1].Text, "\ngamma delta") {
		t.Fatalf("overlapped text = %q, want a prefix followed by current text", got[1].Text)
	}
	if got[1].Image != "" {
		t.Errorf("overlap chunk inherited previous image %q", got[1].Image)
	}
	if got[1].ImgID != "" {
		t.Errorf("overlap chunk inherited previous image id %q", got[1].ImgID)
	}
	if got[1].PageNumber == nil || *got[1].PageNumber != currentPage {
		t.Errorf("overlap chunk page number = %v, want current page %d", got[1].PageNumber, currentPage)
	}
	if string(got[1].Positions) != `[[0,0,10,0,10],[0,0,10,20,30]]` {
		t.Errorf("overlap chunk positions = %s, want previous and current positions", got[1].Positions)
	}
	if _, ok := got[1].Extra["previous"]; ok {
		t.Errorf("overlap chunk inherited previous extra metadata: %#v", got[1].Extra)
	}
	if _, ok := got[1].Extra["current"]; !ok {
		t.Errorf("overlap chunk lost current extra metadata: %#v", got[1].Extra)
	}
}

func TestMergeMarkdownUnitsStripsFoldedHeadingFromTableContextAbove(t *testing.T) {
	units := []schema.ChunkDoc{
		{Text: "## Section", DocType: "text", Layout: "heading", TKNums: intPtr(1)},
		{
			Text:         "<table></table>",
			DocType:      "table",
			ContextAbove: "## Section",
			TKNums:       intPtr(1),
		},
	}
	got := mergeMarkdownUnits(markdownSplit{chunks: units, blockStarts: []bool{true, true}, shortHeadings: []bool{true, false}}, 10, 0)
	if len(got) != 1 {
		t.Fatalf("chunks = %#v, want one table chunk", got)
	}
	if got[0].ContextAbove != "" {
		t.Fatalf("ContextAbove = %q, want empty after heading fold", got[0].ContextAbove)
	}
	if got[0].Text != "## Section\n<table></table>" {
		t.Fatalf("text = %q, want heading folded into body", got[0].Text)
	}
}

func TestMergeMarkdownUnitsStripsOnlyFoldedHeadingFromTableContextAbove(t *testing.T) {
	units := []schema.ChunkDoc{
		{Text: "intro", DocType: "text", TKNums: intPtr(1)},
		{Text: "## Section", DocType: "text", Layout: "heading", TKNums: intPtr(1)},
		{
			Text:         "<table></table>",
			DocType:      "table",
			ContextAbove: "intro\n## Section",
			TKNums:       intPtr(1),
		},
	}
	got := mergeMarkdownUnits(markdownSplit{chunks: units, blockStarts: []bool{true, true, true}, shortHeadings: []bool{false, true, false}}, 10, 0)
	if len(got) != 2 {
		t.Fatalf("chunks = %#v, want intro text and table", got)
	}
	if got[1].ContextAbove != "intro" {
		t.Fatalf("ContextAbove = %q, want intro only", got[1].ContextAbove)
	}
}

func TestMergeMarkdownUnitsKeepsImageWithMediaContextStandalone(t *testing.T) {
	units := []schema.ChunkDoc{
		{Text: "before", DocType: "text", TKNums: intPtr(1)},
		{
			Text:         "figure",
			DocType:      "image",
			ContextAbove: "before",
			ContextBelow: "after",
			Image:        "data:image/png;base64,AAAA",
			TKNums:       intPtr(1),
		},
		{Text: "after", DocType: "text", TKNums: intPtr(1)},
	}
	got := mergeMarkdownUnits(markdownSplit{chunks: units, blockStarts: []bool{true, true, true}, shortHeadings: []bool{false, false, false}}, 10, 0)
	if len(got) != 3 {
		t.Fatalf("chunks = %d, want text, image, text", len(got))
	}
	if itemDocType(got[1]) != "image" || got[1].ContextAbove != "before" || got[1].ContextBelow != "after" {
		t.Fatalf("image chunk = %#v, want preserved media context", got[1])
	}
}

func TestMergeMarkdownUnitsStartsNewChunkForIncomingHeading(t *testing.T) {
	units := []schema.ChunkDoc{
		{Text: "Background details", DocType: "text", TKNums: intPtr(1)},
		{Text: "## Architecture", DocType: "text", Layout: "heading", TKNums: intPtr(1)},
		{Text: "The architecture is split into parser and chunker.", DocType: "text", TKNums: intPtr(1)},
	}

	got := mergeMarkdownUnits(markdownSplit{chunks: units, blockStarts: []bool{true, true, true}, shortHeadings: []bool{false, true, false}}, 3, 0)
	if texts := generalChunkTexts(got); !reflect.DeepEqual(texts, []string{
		"Background details",
		"## Architecture\nThe architecture is split into parser and chunker.",
	}) {
		t.Fatalf("markdown chunks = %q, want body and heading/body chunks", texts)
	}
	if got[1].Layout != "" {
		t.Fatalf("heading/body chunk Layout = %q, want cleared after heading absorption", got[1].Layout)
	}
}

func TestShortMarkdownHeadingBudgetIgnoresATXMarker(t *testing.T) {
	content := strings.TrimSpace(strings.Repeat("word ", 49))
	unit := schema.ChunkDoc{Layout: "heading", Text: "## " + content}
	if tokenizeStr(content) >= 50 {
		t.Fatalf("test heading content unexpectedly reached threshold: %d", tokenizeStr(content))
	}
	if tokenizeStr(unit.Text) < 50 {
		t.Fatalf("test ATX heading did not cross raw threshold: %d", tokenizeStr(unit.Text))
	}
	if !isShortMarkdownHeading(unit) {
		t.Fatalf("heading %q was not classified short after removing ATX marker", unit.Text)
	}
}

func TestMergeGeneralUnitsOverlapDoesNotCopyPreviousMediaMetadata(t *testing.T) {
	previousPage := 4
	units := []schema.ChunkDoc{
		{Text: "first", DocType: "text", TKNums: intPtr(2), Image: "previous-image", ImgID: "previous-image-id", PageNumber: &previousPage, Extra: map[string]json.RawMessage{"source": json.RawMessage(`"previous"`)}},
		{Text: "second", DocType: "text", TKNums: intPtr(2)},
		{Text: "third", DocType: "text", TKNums: intPtr(2)},
	}

	got := mergeGeneralUnits(units, 4, 50, "\n")
	if len(got) != 2 {
		t.Fatalf("chunks = %#v, want two chunks", got)
	}
	current := got[1]
	if current.Image != "" || current.ImgID != "" {
		t.Fatalf("overlap chunk copied previous media: image=%q img_id=%q", current.Image, current.ImgID)
	}
	if current.PageNumber != nil {
		t.Fatalf("overlap chunk copied previous page number: %v", current.PageNumber)
	}
	if _, ok := current.Extra["source"]; ok {
		t.Fatalf("overlap chunk copied previous extra metadata: %#v", current.Extra)
	}
}

func TestTakeContextSentencesPreservesBoundarySelection(t *testing.T) {
	text := "one!two!three!"
	if got, want := takeContextSentences(text, tokenizeStr("two!three!"), true, contextSentencePattern), "two!three!"; got != want {
		t.Fatalf("suffix context = %q, want %q", got, want)
	}
	if got, want := takeContextSentences(text, tokenizeStr("one!two!"), false, contextSentencePattern), "one!two!"; got != want {
		t.Fatalf("prefix context = %q, want %q", got, want)
	}
}

func TestMergeGeneralUnitsKeepsMediaAtomicAndBreaksTextRun(t *testing.T) {
	units := []schema.ChunkDoc{
		{Text: "before", DocType: "text", TKNums: intPtr(1)},
		{Text: "A|B", DocType: "table", TKNums: intPtr(2)},
		{Text: "after", DocType: "text", TKNums: intPtr(1)},
	}

	got := mergeGeneralUnits(units, 10, 0, "\n")
	if texts := generalChunkTexts(got); !reflect.DeepEqual(texts, []string{"before", "A|B", "after"}) {
		t.Fatalf("texts = %q", texts)
	}
	if itemDocType(got[1]) != "table" {
		t.Errorf("table type changed: %#v", got[1])
	}
}

func TestMergeGeneralUnitsCombinesPositionsAndMetadata(t *testing.T) {
	first := schema.ChunkDoc{
		Text:         "alpha",
		DocType:      "text",
		TKNums:       intPtr(1),
		Image:        "image-a",
		Positions:    json.RawMessage(`[[0,0,10,0,10]]`),
		PDFPositions: json.RawMessage(`[[0,0,10,0,10]]`),
		Extra:        map[string]json.RawMessage{"source_order": json.RawMessage(`1`)},
		PageNumber:   intPtr(4),
	}
	second := schema.ChunkDoc{
		Text:         "beta",
		DocType:      "text",
		TKNums:       intPtr(1),
		Positions:    json.RawMessage(`[[0,0,10,20,30]]`),
		PDFPositions: json.RawMessage(`[[0,0,10,20,30]]`),
		Extra:        map[string]json.RawMessage{"heading_level": json.RawMessage(`2`)},
	}

	got := mergeGeneralUnits([]schema.ChunkDoc{first, second}, 1, 0, "\n")
	if len(got) != 1 {
		t.Fatalf("chunks = %d, want 1", len(got))
	}
	if got[0].Image != "image-a" {
		t.Errorf("image = %q, want image-a", got[0].Image)
	}
	if got[0].PageNumber == nil || *got[0].PageNumber != 4 {
		t.Errorf("page number = %v, want 4", got[0].PageNumber)
	}
	if string(got[0].Positions) != `[[0,0,10,0,10],[0,0,10,20,30]]` {
		t.Errorf("positions = %s", got[0].Positions)
	}
	if string(got[0].PDFPositions) != `[[0,0,10,0,10],[0,0,10,20,30]]` {
		t.Errorf("PDF positions = %s", got[0].PDFPositions)
	}
	if string(got[0].Extra["source_order"]) != "1" || string(got[0].Extra["heading_level"]) != "2" {
		t.Errorf("extra metadata = %#v", got[0].Extra)
	}
}

func TestGeneralChunkerPreservesImageWithoutText(t *testing.T) {
	component, err := NewGeneralChunker(nil)
	if err != nil {
		t.Fatalf("NewGeneralChunker: %v", err)
	}
	out, err := component.Invoke(t.Context(), nil, map[string]any{
		"name":          "document.pdf",
		"file_type":     "pdf",
		"output_format": "json",
		"json": []map[string]any{{
			"doc_type_kwd": "image",
			"image":        "image-payload",
		}},
	})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	chunks := outputChunks(t, out)
	if len(chunks) != 1 || chunks[0]["image"] != "image-payload" {
		t.Fatalf("chunks = %#v, want image-only unit", chunks)
	}
}

func TestGeneralChunkerCustomDelimiterBypassesMerge(t *testing.T) {
	component, err := NewGeneralChunker(map[string]any{
		"chunk_token_size": 1,
		"delimiters":       []string{"`||`"},
	})
	if err != nil {
		t.Fatalf("NewGeneralChunker: %v", err)
	}
	out, err := component.Invoke(t.Context(), nil, generalTextInput("alpha beta||gamma delta"))
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if texts := outputTexts(t, out); !reflect.DeepEqual(texts, []string{"alpha beta", "gamma delta"}) {
		t.Fatalf("texts = %q", texts)
	}
}

func TestGeneralChunkerBareDelimiterCreatesMergeAtoms(t *testing.T) {
	component, err := NewGeneralChunker(map[string]any{
		"chunk_token_size": 0,
		"delimiters":       []string{"|"},
	})
	if err != nil {
		t.Fatalf("NewGeneralChunker: %v", err)
	}
	out, err := component.Invoke(t.Context(), nil, generalTextInput("alpha|beta"))
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if texts := outputTexts(t, out); !reflect.DeepEqual(texts, []string{"alpha|", "beta"}) {
		t.Fatalf("texts = %q", texts)
	}
}

func TestGeneralChunkerSplitsChildrenAfterParentMerge(t *testing.T) {
	component, err := NewGeneralChunker(map[string]any{
		"chunk_token_size":    100,
		"delimiters":          []string{},
		"children_delimiters": []string{"|"},
	})
	if err != nil {
		t.Fatalf("NewGeneralChunker: %v", err)
	}
	out, err := component.Invoke(t.Context(), nil, generalTextInput("alpha|beta"))
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	chunks := outputChunks(t, out)
	if texts := outputTexts(t, out); !reflect.DeepEqual(texts, []string{"alpha|", "beta"}) {
		t.Fatalf("texts = %q", texts)
	}
	for i, chunk := range chunks {
		if chunk["mom"] != "alpha|beta" {
			t.Errorf("chunk[%d].mom = %q", i, chunk["mom"])
		}
	}
}

func generalChunkTexts(chunks []schema.ChunkDoc) []string {
	texts := make([]string, len(chunks))
	for i := range chunks {
		texts[i] = chunks[i].Text
	}
	return texts
}

func generalTextInput(text string) map[string]any {
	return map[string]any{
		"name":          "document.txt",
		"file_type":     "txt",
		"output_format": "json",
		"json":          []map[string]any{{"text": text, "doc_type_kwd": "text"}},
	}
}

func outputChunks(t *testing.T, out map[string]any) []map[string]any {
	t.Helper()
	chunks, ok := schema.ChunkCarrierToMaps(out["chunks"])
	if !ok {
		t.Fatalf("chunks = %T, want []map[string]any", out["chunks"])
	}
	return chunks
}

func outputTexts(t *testing.T, out map[string]any) []string {
	t.Helper()
	chunks := outputChunks(t, out)
	texts := make([]string, len(chunks))
	for i := range chunks {
		texts[i], _ = chunks[i]["text"].(string)
	}
	return texts
}

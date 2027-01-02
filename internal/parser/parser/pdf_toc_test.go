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

package parser

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	deepdoctype "ragflow/internal/deepdoc/parser/type"
)

var tocLines = []string{
	"Contents",
	"1 Introduction to the system ............ 3",
	"2 Installing and configuring the server ............ 5",
	"3 Operating the service in production ............ 9",
	"4 Troubleshooting common failures ............ 14",
}

var bodyParagraph = strings.Repeat("The service reads its configuration once at startup. ", 6)

func pageItem(page int, text string) map[string]any {
	return map[string]any{"text": text, "doc_type_kwd": "text", "page_number": page}
}

func tocItems(page int) []map[string]any {
	items := make([]map[string]any, 0, len(tocLines))
	for _, line := range tocLines {
		items = append(items, pageItem(page, line))
	}
	return items
}

func pdfTOCResult(pageCount int, outline []deepdoctype.Outline, items ...map[string]any) ParseResult {
	result := pdfItemsToResult("book.pdf", items, pageCount)
	result.File["outline"] = outlinesToFileMeta(outline)
	return result
}

func resultTexts(result ParseResult) []string {
	var texts []string
	for _, item := range ItemsToMaps(result.JSON) {
		texts = append(texts, itemText(item))
	}
	return texts
}

func hasText(result ParseResult, want string) bool {
	return strings.Contains(strings.Join(resultTexts(result), "\n"), want)
}

func TestRemovePDFTOC(t *testing.T) {
	bookmarks := []deepdoctype.Outline{
		{Title: "Contents", Level: 0, PageNumber: 2},
		{Title: "1 Introduction", Level: 0, PageNumber: 3},
	}
	title := pageItem(1, "Service handbook")
	body := pageItem(3, bodyParagraph)
	table := map[string]any{"doc_type_kwd": "table", "text": "<table><tr><td>a</td></tr></table>", "page_number": 2}
	spanning := map[string]any{
		"text": "Preface note", "doc_type_kwd": "text",
		"_pdf_positions": [][]any{{2, 1.0, 2.0, 3.0, 4.0}, {3, 1.0, 2.0, 3.0, 4.0}},
	}
	longTitles := []map[string]any{title}
	for _, line := range tocLines[1:] {
		number, rest, _ := strings.Cut(line, " ")
		longTitles = append(longTitles, pageItem(2, number+" "+strings.Repeat("Notes on deployment and ", 5)+rest))
	}
	shortParagraph := strings.Repeat("The service restarts. ", 9)
	cases := []struct {
		name    string
		outline []deepdoctype.Outline
		items   []map[string]any
		pages   int
		removed bool
		keep    []string
	}{
		{"one item per entry, bookmarked", bookmarks, append(append([]map[string]any{title}, tocItems(2)...), body), 3, true, []string{"Service handbook", "configuration"}},
		{"one item per entry, no bookmarks", nil, append(append([]map[string]any{title}, tocItems(2)...), body), 3, true, []string{"Service handbook", "configuration"}},
		{"one item per page", nil, []map[string]any{title, pageItem(2, strings.Join(tocLines, "\n")), body}, 3, true, []string{"Service handbook", "configuration"}},
		{"TOC page that also holds one long paragraph", bookmarks, append(append([]map[string]any{pageItem(2, bodyParagraph)}, tocItems(2)...), body), 3, false, nil},
		{"entries and a paragraph on one line", bookmarks, []map[string]any{pageItem(2, bodyParagraph+strings.Join(tocLines, " ")), body}, 3, false, nil},
		{"paragraph ending in a single entry", bookmarks, append(append([]map[string]any{title}, tocItems(2)...), pageItem(2, bodyParagraph+"Glossary ........ 21"), body), 3, false, nil},
		{"three-line paragraph ending in one entry", bookmarks, append(append([]map[string]any{title}, tocItems(2)...), pageItem(2, shortParagraph+"Glossary ........ 21"), body), 3, false, nil},
		{"three-line paragraph ending in two entries", bookmarks, append(append([]map[string]any{title}, tocItems(2)...), pageItem(2, shortParagraph+"Glossary ........ 21 Index ........ 25"), body), 3, false, nil},
		{"numbered three-line paragraph ending in one entry", bookmarks, append(append([]map[string]any{title}, tocItems(2)...), pageItem(2, "2.1 "+shortParagraph+"Glossary ........ 21"), body), 3, false, nil},
		{"numbered entries with long titles", nil, append(longTitles, body), 3, true, []string{"Service handbook", "configuration once"}},
		{"document that is only a TOC", bookmarks, tocItems(2), 1, false, nil},
		{"table and page-spanning items stay", bookmarks, append(append([]map[string]any{table, spanning}, tocItems(2)...), body), 3, true, []string{"<table>", "Preface note", "configuration"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := RemovePDFTOC(pdfTOCResult(tc.pages, tc.outline, tc.items...))
			if removed := !hasText(got, "Troubleshooting"); removed != tc.removed {
				t.Fatalf("TOC removed = %v, want %v; texts = %q", removed, tc.removed, resultTexts(got))
			}
			for _, want := range tc.keep {
				if !hasText(got, want) {
					t.Errorf("%q was removed; texts = %q", want, resultTexts(got))
				}
			}
			if !tc.removed && len(got.JSON) != len(tc.items) {
				t.Errorf("kept %d of %d items", len(got.JSON), len(tc.items))
			}
		})
	}
}

// A malformed bookmark or backend item can name a page billions of pages past
// the document. The work must scale with the items, not with those numbers.
func TestRemovePDFTOCBoundsBookmarkPages(t *testing.T) {
	outline := []deepdoctype.Outline{
		{Title: "Contents", Level: 0, PageNumber: 2},
		{Title: "End", Level: 0, PageNumber: 1 << 30},
	}
	items := append(append([]map[string]any{pageItem(1, "Service handbook")}, tocItems(2)...), pageItem(3, bodyParagraph), pageItem(1<<30, "Colophon"))
	got := RemovePDFTOC(pdfTOCResult(3, outline, items...))
	if hasText(got, "Troubleshooting") || !hasText(got, "configuration") {
		t.Fatalf("texts = %q, want the TOC page removed and the body kept", resultTexts(got))
	}
}

// Backends that return Markdown report no pages, so the DOCX/HTML heading
// heuristic is the only evidence available.
func TestRemovePDFTOCWithoutPages(t *testing.T) {
	text := func(s string) map[string]any { return map[string]any{"text": s, "doc_type_kwd": "text"} }
	got := RemovePDFTOC(pdfTOCResult(0, nil, text("目录"), text("第一章 总则"), text("第一章 总则"), text("本法自公布之日起施行。")))
	if texts := resultTexts(got); len(texts) != 2 || texts[0] != "第一章 总则" {
		t.Fatalf("texts = %q, want the chapter heading and its body", texts)
	}
	if got := RemovePDFTOC(pdfTOCResult(0, nil, text("Contents"))); len(got.JSON) != 1 {
		t.Fatalf("a document holding only a TOC was emptied")
	}
	onlyTOC := []map[string]any{text("Contents"), text("Chapter 1 ........ 1"), text("Chapter 2 ........ 2"), text("Chapter 3 ........ 3")}
	if got := RemovePDFTOC(pdfTOCResult(0, nil, onlyTOC...)); len(got.JSON) != len(onlyTOC) {
		t.Fatalf("texts = %q, want a document that is only a TOC left as it was", resultTexts(got))
	}
	if got := RemovePDFTOC(pdfTOCResult(0, nil, append(onlyTOC, text("The service reads its configuration once."))...)); hasText(got, "Contents") {
		t.Fatalf("texts = %q, want the TOC heading removed when body text follows", resultTexts(got))
	}
	table := map[string]any{"text": "<table><tr><td>a</td></tr></table>", "doc_type_kwd": "table"}
	got = RemovePDFTOC(pdfTOCResult(0, nil, text("目录"), text("第一章 总则"), table, text("第一章 总则"), text("本法自公布之日起施行。")))
	if texts := resultTexts(got); len(texts) != 3 || texts[0] != table["text"] || texts[1] != "第一章 总则" {
		t.Fatalf("texts = %q, want the table, the chapter heading and its body", texts)
	}
}

// Vision models return a page as Markdown, where the entries can be headings.
func TestRemovePDFTOCMarkdownHeadingsWithPages(t *testing.T) {
	toc := "## Contents\n## Chapter 1 Scope\n## Chapter 2 Limits\n## Chapter 3 Setup"
	body := "## Chapter 1 Scope\n" + bodyParagraph
	got := resultTexts(RemovePDFTOC(pdfTOCResult(2, nil, pageItem(1, toc), pageItem(2, body))))
	if want := []string{strings.TrimSpace(body)}; !slices.Equal(got, want) {
		t.Fatalf("texts = %q, want %q", got, want)
	}
}

// Without pages nothing bounds the heading heuristic, so it must not reach past
// a table or an image, nor take a paragraph for an entry.
func TestRemovePDFTOCWithoutPagesKeepsBody(t *testing.T) {
	text := func(s string) map[string]any { return map[string]any{"text": s, "doc_type_kwd": "text"} }
	table := map[string]any{"text": "<table><tr><td>Chapter 1</td><td>3</td></tr></table>", "doc_type_kwd": "table"}
	entries := strings.Join(tocLines[1:], "\n")
	cases := []struct {
		name  string
		items []map[string]any
		keep  []string
	}{
		{"TOC rendered as a table", []map[string]any{text("Contents"), table, text("The service starts."), text("It reads a file."), text("The service stops.")}, []string{"<table>", "The service starts.", "It reads a file.", "The service stops."}},
		{"entries and body text in one item", []map[string]any{text("Contents"), text(entries + "\n" + bodyParagraph), text("It reads a file.")}, []string{"configuration once", "It reads a file."}},
		{"entries and short body lines in one item", []map[string]any{text("Contents"), text(entries + strings.Repeat("\nThe service reads its configuration file.", 4)), text("It reads a file.")}, []string{"its configuration file", "It reads a file."}},
		{"an entry and one short sentence in one item", []map[string]any{text("Contents"), text("Chapter 1 ........ 3\nThe service starts."), text("Body follows.")}, []string{"The service starts.", "Body follows."}},
		{"paragraph between the entries and the first chapter", []map[string]any{text("Contents"), text("Chapter 1 Scope"), text("Chapter 2 Limits"), text(bodyParagraph), text("Chapter 1 Scope"), text("It reads a file.")}, []string{"configuration once", "It reads a file."}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := RemovePDFTOC(pdfTOCResult(0, nil, tc.items...))
			for _, want := range tc.keep {
				if !hasText(got, want) {
					t.Errorf("%q was removed; texts = %q", want, resultTexts(got))
				}
			}
		})
	}
}

// The text decides whether pages are known, and Markdown headings keep their
// marker in the output.
func TestRemovePDFTOCWithoutTextPages(t *testing.T) {
	text := func(s string) map[string]any { return map[string]any{"text": s, "doc_type_kwd": "text"} }
	image := map[string]any{"text": "", "doc_type_kwd": "image", "page_number": 1}
	cases := []struct {
		name  string
		items []map[string]any
		want  []string
	}{
		{"only an image has a page", []map[string]any{text("Contents"), text("Chapter 1 Scope"), text("Chapter 1 Scope"), text("It reads a file."), image}, []string{"Chapter 1 Scope", "It reads a file.", ""}},
		{"Markdown headings", []map[string]any{text("# Contents"), text("Chapter 1 Scope"), text("Chapter 2 Limits"), text("## Chapter 1 Scope"), text("It reads a file.")}, []string{"## Chapter 1 Scope", "It reads a file."}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := resultTexts(RemovePDFTOC(pdfTOCResult(0, nil, tc.items...))); !slices.Equal(got, tc.want) {
				t.Errorf("texts = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestParseWithResultRemoveTOC drives a non-DeepDoc parse method end to end.
func TestParseWithResultRemoveTOC(t *testing.T) {
	withSSRFBypass(t)
	stubPDFOutlines(t, nil)
	kids := []map[string]any{{"type": "paragraph", "page number": 1, "content": "Service handbook"}}
	for _, line := range tocLines {
		kids = append(kids, map[string]any{"type": "paragraph", "page number": 2, "content": line})
	}
	kids = append(kids, map[string]any{"type": "paragraph", "page number": 3, "content": bodyParagraph})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"json_doc": map[string]any{"type": "document", "number of pages": 3, "kids": kids}})
	}))
	defer server.Close()

	for _, removeTOC := range []bool{false, true} {
		p := NewPDFParser()
		p.ConfigureFromSetup(map[string]any{
			"parse_method": "opendataloader", "opendataloader_apiserver": server.URL, "remove_toc": removeTOC,
		})
		result := p.ParseWithResult(t.Context(), "book.pdf", []byte("%PDF-1.4"))
		if result.Err != nil {
			t.Fatalf("ParseWithResult: %v", result.Err)
		}
		if got := hasText(result, "Troubleshooting"); got == removeTOC {
			t.Errorf("remove_toc=%v: TOC present = %v; texts = %q", removeTOC, got, resultTexts(result))
		}
		if !hasText(result, "Service handbook") || !hasText(result, "configuration once") {
			t.Errorf("remove_toc=%v: body text was removed; texts = %q", removeTOC, resultTexts(result))
		}
	}
}

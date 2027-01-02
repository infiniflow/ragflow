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
	"regexp"

	pdflayout "ragflow/internal/deepdoc/parser/pdf/layout"
	deepdoctype "ragflow/internal/deepdoc/parser/type"
)

// markdownHeadingMarker matches the marker in front of a Markdown heading, which
// MarkdownParser and the vision models keep in the text.
var markdownHeadingMarker = regexp.MustCompile(`(?m)^[ \t]*#{1,6}[ \t]+`)

// RemovePDFTOC applies remove_toc to a normalized result of a PDF backend
// other than DeepDoc, which removes the TOC from its own boxes before merging
// them. Call it after AttachPDFOutlines, so that the bookmarks are available.
//
// Pages are selected by DeepDoc's detector. Only text items are removed from
// them: a table or an image is never a TOC entry. When the backend reports no
// page for any text, the heading heuristic used for DOCX and HTML applies
// instead.
func RemovePDFTOC(result ParseResult) ParseResult {
	if result.Err != nil || len(result.JSON) == 0 {
		return result
	}
	fields := ItemsToMaps(result.JSON)
	itemPages := make([][]int, len(fields))
	var boxes []deepdoctype.TextBox
	firstPage := -1
	textHasPages := false
	tocFirst, tocEnd := pdflayout.TOCOutlineRange(pdfOutlinesFromFileMeta(result.File))
	outlinePages := map[int]bool{}
	for i, item := range fields {
		itemPages[i] = pdfItemPages(item)
		textHasPages = textHasPages || (len(itemPages[i]) > 0 && isPDFTextItem(item))
		for _, page := range itemPages[i] {
			if firstPage < 0 || page < firstPage {
				firstPage = page
			}
			if page >= tocFirst && page < tocEnd {
				outlinePages[page] = true
			}
			if isPDFTextItem(item) {
				boxes = append(boxes, pdflayout.TextLineBoxes(page, plainItemText(item))...)
			}
		}
	}
	if !textHasPages {
		return removePagelessPDFTOC(result, fields)
	}

	pageCount := int(numberValue(result.File["page_count"]))
	toc := pdflayout.TOCPages(boxes, outlinePages, firstPage, pageCount)
	if len(toc) == 0 {
		return result
	}
	kept := make([]DocItem, 0, len(result.JSON))
	for i, item := range result.JSON {
		if isPDFTextItem(fields[i]) && onlyOnPages(itemPages[i], toc) {
			continue
		}
		kept = append(kept, item)
	}
	result.JSON = kept
	return result
}

// removePagelessPDFTOC applies the heading heuristic to each run of consecutive
// text items. The heuristic takes whatever follows the heading for an entry, so
// a run ends at a table or an image: the TOC may be that table, and the text
// behind it is body text.
func removePagelessPDFTOC(result ParseResult, fields []map[string]any) ParseResult {
	var texts []map[string]any
	for _, item := range fields {
		if isPDFTextItem(item) {
			texts = append(texts, map[string]any{"text": plainItemText(item)})
		}
	}
	english := isEnglishItems(texts)
	kept := make([]DocItem, 0, len(result.JSON))
	// A document that is only a TOC stays as it is. The heuristic stops at the
	// first entry with a different prefix, so entries can remain there too.
	hasBody := false
	for i := 0; i < len(fields); {
		if !isPDFTextItem(fields[i]) {
			kept = append(kept, result.JSON[i])
			i++
			continue
		}
		end := i
		for end < len(fields) && isPDFTextItem(fields[end]) {
			end++
		}
		for _, k := range textRunWithoutTOC(fields, i, end, english) {
			kept = append(kept, result.JSON[k])
			text := itemText(fields[k])
			hasBody = hasBody || (text != "" && !pdflayout.IsTOCEntryText(text))
		}
		i = end
	}
	if hasBody {
		result.JSON = kept
	}
	return result
}

// textRunWithoutTOC returns the indexes of fields[start:end] that remain after
// the heading heuristic. All of them remain when it would take a paragraph.
func textRunWithoutTOC(fields []map[string]any, start, end int, english bool) []int {
	all := make([]int, 0, end-start)
	run := make([]map[string]any, 0, end-start)
	for i := start; i < end; i++ {
		all = append(all, i)
		run = append(run, map[string]any{"text": plainItemText(fields[i]), "index": i})
	}
	var kept []int
	isKept := map[int]bool{}
	for _, item := range removeContentsTable(run, english) {
		index := item["index"].(int)
		kept = append(kept, index)
		isKept[index] = true
	}
	for _, i := range all {
		if !isKept[i] && pdflayout.HasProse(itemText(fields[i])) {
			return all
		}
	}
	return kept
}

// plainItemText returns an item's text without Markdown heading markers.
func plainItemText(item map[string]any) string {
	return markdownHeadingMarker.ReplaceAllString(itemText(item), "")
}

func isPDFTextItem(item map[string]any) bool {
	kind, _ := item["doc_type_kwd"].(string)
	return kind == "" || kind == "text"
}

// pdfItemPages returns the distinct 0-based pages an item lies on.
func pdfItemPages(item map[string]any) []int {
	var pages []int
	seen := map[int]bool{}
	add := func(raw any) {
		if page := int(numberValue(raw)) - 1; page >= 0 && !seen[page] {
			seen[page] = true
			pages = append(pages, page)
		}
	}
	for _, row := range PDFPositionRows(item["_pdf_positions"]) {
		add(row[0])
	}
	if len(pages) == 0 {
		add(item["page_number"])
	}
	return pages
}

func onlyOnPages(pages []int, set map[int]bool) bool {
	for _, page := range pages {
		if !set[page] {
			return false
		}
	}
	return len(pages) > 0
}

// pdfOutlinesFromFileMeta reverses outlinesToFileMeta.
func pdfOutlinesFromFileMeta(file map[string]any) []deepdoctype.Outline {
	entries, _ := file["outline"].([]map[string]any)
	outlines := make([]deepdoctype.Outline, 0, len(entries))
	for _, entry := range entries {
		title, _ := entry["title"].(string)
		outlines = append(outlines, deepdoctype.Outline{
			Title:      title,
			Level:      int(numberValue(entry["level"])),
			PageNumber: int(numberValue(entry["page_number"])),
		})
	}
	return outlines
}

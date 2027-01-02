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
	"slices"

	pdflayout "ragflow/internal/deepdoc/parser/pdf/layout"
	deepdoctype "ragflow/internal/deepdoc/parser/type"
)

// RemovePDFTOC applies remove_toc to a normalized result of a PDF backend
// other than DeepDoc, which removes the TOC from its own boxes before merging
// them. Call it after AttachPDFOutlines, so that the bookmarks are available.
//
// Pages are selected by DeepDoc's detector. Only text items are removed from
// them: a table or an image is never a TOC entry. When the backend reports no
// pages at all, the heading heuristic used for DOCX and HTML applies instead.
func RemovePDFTOC(result ParseResult) ParseResult {
	if result.Err != nil || len(result.JSON) == 0 {
		return result
	}
	fields := ItemsToMaps(result.JSON)
	itemPages := make([][]int, len(fields))
	var boxes []deepdoctype.TextBox
	firstPage := -1
	tocFirst, tocEnd := pdflayout.TOCOutlineRange(pdfOutlinesFromFileMeta(result.File))
	outlinePages := map[int]bool{}
	for i, item := range fields {
		itemPages[i] = pdfItemPages(item)
		for _, page := range itemPages[i] {
			if firstPage < 0 || page < firstPage {
				firstPage = page
			}
			if page >= tocFirst && page < tocEnd {
				outlinePages[page] = true
			}
			if isPDFTextItem(item) {
				boxes = append(boxes, pdflayout.TextLineBoxes(page, itemText(item))...)
			}
		}
	}
	if firstPage < 0 {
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

// removePagelessPDFTOC runs the heading heuristic on the text items alone: it
// deletes whole ranges, which would take a table or an image with them.
func removePagelessPDFTOC(result ParseResult, fields []map[string]any) ParseResult {
	var texts []map[string]any
	for i, item := range fields {
		if isPDFTextItem(item) {
			texts = append(texts, map[string]any{"text": item["text"], "index": i})
		}
	}
	textCount := len(texts)
	texts = removeContentsTable(texts, isEnglishItems(texts))
	if len(texts) == textCount {
		return result
	}
	// The heuristic stops at the first entry with a different prefix, so the
	// remainder of a document that is only a TOC can be more entries.
	if !slices.ContainsFunc(texts, func(item map[string]any) bool {
		text := itemText(item)
		return text != "" && !pdflayout.IsTOCEntryText(text)
	}) {
		return result
	}
	keep := make(map[int]bool, len(texts))
	for _, item := range texts {
		keep[item["index"].(int)] = true
	}
	kept := make([]DocItem, 0, len(result.JSON))
	for i, item := range result.JSON {
		if keep[i] || !isPDFTextItem(fields[i]) {
			kept = append(kept, item)
		}
	}
	result.JSON = kept
	return result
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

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
	"fmt"
	"strings"

	"ragflow/internal/entity"
	"ragflow/internal/parser/tableutil"
)

// buildPPTXJSONSections emits text runs, tables and images in slide order.
// Every item retains its slide number; a blank slide emits an empty text item.
// Container elements are traversed recursively so grouped tables remain structured.
// Image bytes are stored in the run media cache and emitted as media_ref (reused
// by digest in officeMediaSink), and image items carry the slide's native text
// context in SlideVisionContextKey for incremental VLM enhancement.
func buildPPTXJSONSections(irJSON string, sink *officeMediaSink) ([]map[string]any, error) {
	var ir docxIRDocument
	if err := json.Unmarshal([]byte(irJSON), &ir); err != nil {
		return nil, fmt.Errorf("presentation ir-json decode: %w", err)
	}
	items := make([]map[string]any, 0, len(ir.Sections))
	for i, sec := range ir.Sections {
		var slideItems []map[string]any
		var lines []string
		flushText := func() {
			if len(lines) > 0 {
				slideItems = append(slideItems, map[string]any{"text": strings.Join(lines, "\n"), "doc_type_kwd": "text"})
				lines = nil
			}
		}
		tableSequence := 0
		var emitElements func([]docxIRElement)
		emitElements = func(elements []docxIRElement) {
			for _, el := range elements {
				if sink != nil && sink.err != nil {
					return
				}
				var units []map[string]any
				switch el.Type {
				case "table":
					if len(el.Rows) == 0 {
						continue
					}
					flushText()
					tableSequence++
					slideItems = appendOfficeTableSections(slideItems, el, "", fmt.Sprintf("pptx-slide-%d-table-%d", i+1, tableSequence), sink)
					continue
				case "text_box":
					emitElements(el.contentBlocks())
					continue
				case "list":
					for _, item := range el.Items {
						emitElements(item.Content)
						if item.Nested != nil {
							emitElements([]docxIRElement{{Type: "list", Items: item.Nested.Items}})
						}
					}
					continue
				case "paragraph", "heading":
					units = appendDOCXParagraphSections(nil, el, false, sink)
				case "image":
					units = appendDOCXImageSection(nil, el.Data, sink, nil)
				default:
					if text := strings.TrimSpace(docxElementText(el, "\n")); text != "" {
						lines = append(lines, text)
					}
				}
				for _, unit := range units {
					if unit["doc_type_kwd"] == "text" {
						lines = append(lines, unit["text"].(string))
						continue
					}
					flushText()
					slideItems = append(slideItems, unit)
				}
			}
		}
		emitElements(sec.Elements)
		flushText()
		items = append(items, finalizeSlideItems(i+1, slideItems)...)
	}
	return items, nil
}

// finalizeSlideItems stamps slide_number, media_order, and SlideVisionContextKey
// onto a single slide's items, guaranteeing an empty slide still emits a blank
// placeholder item at the parser boundary.
func finalizeSlideItems(slideNum int, slideItems []map[string]any) []map[string]any {
	if len(slideItems) == 0 {
		slideItems = []map[string]any{{"text": "", "doc_type_kwd": "text"}}
	}
	var slideContext string
	contextBuilt := false
	mediaOrder := 0
	for _, item := range slideItems {
		item["slide_number"] = slideNum
		if item["doc_type_kwd"] == "image" {
			if !contextBuilt {
				slideContext = collectSlideItemsContext(slideItems)
				contextBuilt = true
			}
			mediaOrder++
			item["media_order"] = mediaOrder
			if slideContext != "" {
				item[entity.SlideVisionContextKey] = slideContext
			}
		}
	}
	return slideItems
}

// collectSlideItemsContext assembles a slide's native text and table text so
// VLM enhancement receives the slide's already-extracted content as context.
func collectSlideItemsContext(slideItems []map[string]any) string {
	var parts []string
	for _, item := range slideItems {
		switch item["doc_type_kwd"] {
		case "text":
			if text, _ := item["text"].(string); strings.TrimSpace(text) != "" {
				parts = append(parts, strings.TrimSpace(text))
			}
		case "table":
			if td, ok := item["table"].(*entity.TableData); ok && td != nil {
				if rendered := strings.TrimSpace(tableutil.RenderTableHTML(td)); rendered != "" {
					parts = append(parts, rendered)
				}
			}
		}
	}
	return strings.Join(parts, "\n")
}

// itemsAllEmpty reports whether a presentation has no text, tables or images.
func itemsAllEmpty(items []map[string]any) bool {
	for _, it := range items {
		if table, ok := it["table"].(*entity.TableData); ok && table != nil && len(table.Grid) > 0 {
			return false
		}
		if text, _ := it["text"].(string); strings.TrimSpace(text) != "" {
			return false
		}
		if entity.MediaRefFromAny(it["media_ref"]) != nil {
			return false
		}
	}
	return true
}

// itemsFromPlainText wraps whole-document plain text as a single JSON
// item. It salvages a still-readable deck when the structured IR cannot
// be used (IR serialization failure or a sectionless IR); a document
// without extractable text yields an empty, non-nil item slice.
func itemsFromPlainText(text string) []map[string]any {
	items := []map[string]any{}
	if trimmed := strings.TrimSpace(text); trimmed != "" {
		items = append(items, map[string]any{"text": trimmed, "doc_type_kwd": "text"})
	}
	return items
}

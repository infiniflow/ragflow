//
// Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
//

package parser

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"strings"

	"ragflow/internal/entity"
	"ragflow/internal/parser/tableutil"
)

const (
	repeatedSlideImageMinSlides = 3
	// repeatedLogoMaxPixels bounds the raster area of repeated images filtered
	// as decorative logos/badges, so substantive reused diagrams are retained.
	repeatedLogoMaxPixels = 64_000
)

// buildPPTXJSONSections emits text runs, tables and images in slide order.
// Every item retains its slide number; a blank slide emits an empty text item.
// Container elements are traversed recursively so grouped tables remain structured.
// Small decorative images repeated across >= 3 slides are filtered out, and
// retained images carry the slide's native text context in SlideVisionContextKey
// for incremental VLM enhancement.
func buildPPTXJSONSections(irJSON string, sink *officeMediaSink) ([]map[string]any, error) {
	var ir docxIRDocument
	if err := json.Unmarshal([]byte(irJSON), &ir); err != nil {
		return nil, fmt.Errorf("presentation ir-json decode: %w", err)
	}
	repeatedDigests := collectRepeatedIRImageDigests(ir.Sections)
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
					if len(el.Data) > 0 && repeatedDigests[officeMediaSource(el.Data)] {
						continue
					}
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
					if unit["doc_type_kwd"] == "image" {
						if ref := entity.MediaRefFromAny(unit["media_ref"]); ref != nil && repeatedDigests[ref.SHA256] {
							continue
						}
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
	slideContext := collectSlideItemsContext(slideItems)
	mediaOrder := 0
	for _, item := range slideItems {
		item["slide_number"] = slideNum
		if item["doc_type_kwd"] == "image" {
			mediaOrder++
			item["media_order"] = mediaOrder
			if slideContext != "" {
				item[entity.SlideVisionContextKey] = slideContext
			}
		}
	}
	return slideItems
}

// collectRepeatedIRImageDigests finds small decorative images (logos/badges)
// repeated across at least repeatedSlideImageMinSlides distinct slides. Images
// whose raster dimensions exceed repeatedLogoMaxPixels or cannot be decoded
// are retained so reused substantive diagrams are never dropped.
func collectRepeatedIRImageDigests(sections []docxIRSection) map[string]bool {
	if len(sections) < repeatedSlideImageMinSlides {
		return nil
	}
	counts := make(map[string]int)
	samples := make(map[string][]byte)
	for _, sec := range sections {
		seen := make(map[string]struct{})
		record := func(data []byte) {
			if len(data) == 0 {
				return
			}
			digest := officeMediaSource(data)
			seen[digest] = struct{}{}
			if _, ok := samples[digest]; !ok {
				samples[digest] = data
			}
		}
		var walk func([]docxIRElement)
		walk = func(elements []docxIRElement) {
			for _, el := range elements {
				switch el.Type {
				case "image":
					record(el.Data)
				case "paragraph", "heading":
					for _, run := range el.contentRuns() {
						if run.Type == "image" {
							record(run.Data)
						}
					}
				case "text_box":
					walk(el.contentBlocks())
				case "list":
					for _, it := range el.Items {
						walk(it.Content)
						if it.Nested != nil {
							walk([]docxIRElement{{Type: "list", Items: it.Nested.Items}})
						}
					}
				case "table":
					for _, row := range el.Rows {
						for _, cell := range row.Cells {
							walk(cell.Content)
						}
					}
				}
			}
		}
		walk(sec.Elements)
		for digest := range seen {
			counts[digest]++
		}
	}
	repeated := make(map[string]bool)
	for digest, count := range counts {
		if count < repeatedSlideImageMinSlides {
			continue
		}
		cfg, _, err := image.DecodeConfig(bytes.NewReader(samples[digest]))
		if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
			continue
		}
		if cfg.Width*cfg.Height <= repeatedLogoMaxPixels {
			repeated[digest] = true
		}
	}
	return repeated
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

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
	"regexp"
	"slices"
	"strings"
)

// docxOutline is a heading outline entry (title and 0-based level)
// extracted from the office_oxide IR.
type docxOutline struct {
	Title string `json:"title"`
	Level int    `json:"level"`
}

// dotPageNumberPattern matches ".... 123" / "·····5" style TOC
// leader lines ending in a page number.
var dotPageNumberPattern = regexp.MustCompile(`(\.{2,}|…{2,}|·{2,}|[ ]{2,})\s*\d+\s*$`)

var (
	docxTOCEntryStylePattern = regexp.MustCompile(`(?i)^toc\s*\d+$`)
	docxTOCTitleStylePattern = regexp.MustCompile(`(?i)^toc\s*heading$`)
	docxTOCPageNumberPattern = regexp.MustCompile(`\t *(?:\d+|(?i:[ivxlcdm]+))\s*$`)
)

func (ir docxIRDocument) hasTOCEntries(fields map[docxTOCEntryKey]int) bool {
	for _, section := range ir.Sections {
		for _, el := range section.Elements {
			if el.isTOCEntry(fields) {
				return true
			}
		}
	}
	return false
}

func (el docxIRElement) isTOCEntry(fields map[docxTOCEntryKey]int) bool {
	return el.Type == "paragraph" && (docxTOCEntryStylePattern.MatchString(strings.TrimSpace(el.Style)) ||
		(len(fields) > 0 && fields[el.tocEntryKey()] > 0))
}

func (el docxIRElement) tocEntryKey() docxTOCEntryKey {
	runs := el.contentRuns()
	for _, run := range runs {
		label, _, _ := strings.Cut(run.Text, "\t")
		if run.Type == "text" && strings.HasPrefix(run.Hyperlink, "#_Toc") && strings.TrimSpace(label) != "" {
			text := joinDOCXIRRuns(runs)
			if docxTOCPageNumberPattern.MatchString(text) {
				return docxTOCEntryKey{anchor: run.Hyperlink, text: strings.TrimSpace(text)}
			}
			break
		}
	}
	return docxTOCEntryKey{}
}

// Match field results to IR conservatively: if Word also put an identical
// paragraph outside the field, there is no way to tell which IR copy is which.
func (ir docxIRDocument) unambiguousTOCFieldEntries(data []byte) map[docxTOCEntryKey]int {
	if len(data) == 0 {
		return nil
	}
	counts := make(map[docxTOCEntryKey]int)
	for _, sec := range ir.Sections {
		for _, el := range sec.Elements {
			if el.Type == "paragraph" || el.Type == "heading" {
				key := el.tocEntryKey()
				if key.anchor != "" {
					counts[key]++
				}
			}
		}
	}
	if len(counts) == 0 {
		return nil
	}
	fields := readDOCXTOCFieldEntries(data)
	for key, count := range fields {
		if counts[key] != count {
			delete(fields, key)
		}
	}
	return fields
}

// extractDOCXOutlines parses the office_oxide IR JSON and returns
// heading outlines (title + 0-based level).
func extractDOCXOutlines(irJSON string) []docxOutline {
	var ir docxIRDocument
	if err := json.Unmarshal([]byte(irJSON), &ir); err != nil {
		return nil
	}
	return ir.outlines()
}

func (ir docxIRDocument) outlines() []docxOutline {
	var outlines []docxOutline
	for _, sec := range ir.Sections {
		for _, el := range sec.Elements {
			if el.Type != "heading" {
				continue
			}
			title := strings.TrimSpace(joinDOCXIRRuns(el.contentRuns()))
			if title == "" {
				continue
			}
			level := el.Level - 1 // 0-based
			if level < 0 {
				level = 0
			}
			outlines = append(outlines, docxOutline{
				Title: title,
				Level: level,
			})
		}
	}
	return outlines
}

func docxOutlinesToFileMeta(outlines []docxOutline) []map[string]any {
	if len(outlines) == 0 {
		return nil
	}
	result := make([]map[string]any, 0, len(outlines))
	for _, o := range outlines {
		result = append(result, map[string]any{
			"title": o.Title,
			"level": o.Level,
		})
	}
	return result
}

// removeTOCWord filters TOC entries from docx items using heading outlines.
//
// Algorithm:
//  1. No outlines → delegate to removeContentsTable (text heuristic).
//  2. With outlines → locate the "目录/Contents" heading, drop it,
//     then drop following entries that match an outline-title prefix
//     or the "dots + page number" regex.
//  3. Finally run removeContentsTable as a fallback sweep.
func removeTOCWord(items []map[string]any, outlines []docxOutline, eng bool) []map[string]any {
	items, _ = removeTOCWordOutline(items, outlines)
	return removeContentsTable(items, eng)
}

// removeTOCWordOutline reports whether it consumed the first TOC heading,
// so DOCX section boundaries do not restart this pass.
func removeTOCWordOutline(items []map[string]any, outlines []docxOutline) ([]map[string]any, bool) {
	outlineTitles := make([]string, 0, len(outlines))
	for _, o := range outlines {
		if title := strings.ToLower(strings.TrimSpace(o.Title)); title != "" {
			outlineTitles = append(outlineTitles, title)
		}
	}
	if len(outlineTitles) == 0 {
		return items, false
	}

	for i, item := range items {
		text := strings.ToLower(strings.TrimSpace(itemText(item)))
		normalized := whitespacePattern.ReplaceAllString(strings.SplitN(text, "@@", 2)[0], "")
		if !tocHeadingPattern.MatchString(normalized) {
			continue
		}
		end := i + 1
		for ; end < len(items); end++ {
			raw := itemText(items[end])
			normalized := strings.ToLower(strings.TrimSpace(strings.SplitN(raw, "@@", 2)[0]))
			if normalized != "" && !dotPageNumberPattern.MatchString(raw) && !slices.ContainsFunc(outlineTitles, func(title string) bool {
				return strings.HasPrefix(normalized, title) || strings.HasPrefix(title, normalized)
			}) {
				break
			}
		}
		return slices.Delete(items, i, end), true
	}
	return items, false
}

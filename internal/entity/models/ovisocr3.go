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

package models

import (
	"regexp"
	"strings"
	"unicode/utf8"

	"ragflow/internal/common"

	"go.uber.org/zap"
	"golang.org/x/net/html"
)

// The document_markdown mode returns HTML tables and LaTeX directly.
// https://huggingface.co/ATH-MaaS/OvisOCR3#document-parsing
const ovisOCR3Prompt = `Transcribe this page faithfully in natural reading order as a single Markdown document. Keep the original language and wording. Use LaTeX for formulas, HTML <table>...</table> for tables and <img src="images/bbox_{left}_{top}_{right}_{bottom}.jpg" /> for figures with coordinates normalized to [0, 1000).`

func newOvisOCR3Model(urls map[string]string, suffix URLSuffix) *pageOCRModel {
	return &pageOCRModel{
		VllmModel:      NewVllmModel(urls, suffix),
		provider:       "OvisOCR3",
		prompt:         ovisOCR3Prompt,
		settings:       map[string]any{"temperature": 0, "max_tokens": 16384},
		markdown:       ovisOCR3Markdown,
		collectUsage:   collectModelUsage,
		sameOriginOnly: true,
	}
}

// The model names regions of the input image, not files a reader can open.
var ovisOCR3Region = regexp.MustCompile(`<img\s+src="images/bbox_\d+_\d+_\d+_\d+\.jpg"\s*/?>`)
var ovisOCR3TableEnd = regexp.MustCompile(`(?i)</table\s*>`)
var ovisOCR3ClosingTag = regexp.MustCompile(`(?i)^\s*</table\s*>$`)

// Count only the runes after the last matched table close. A run of
// identical closing groups can finish several nested tables.
func ovisOCR3RunesAfterTable(text string) int {
	tokens := html.NewTokenizer(strings.NewReader(text))
	depth, offset, last := 0, 0, 0
	for {
		kind := tokens.Next()
		if kind == html.ErrorToken {
			return utf8.RuneCountInString(text[last:])
		}
		offset += len(tokens.Raw())
		if kind != html.StartTagToken && kind != html.EndTagToken {
			continue
		}
		name, _ := tokens.TagName()
		if string(name) != "table" {
			continue
		}
		if kind == html.StartTagToken {
			depth++
		} else if depth > 0 {
			depth--
			last = offset
		}
	}
}

func ovisOCR3Markdown(text string) string {
	text = strings.TrimSpace(ovisOCR3Region.ReplaceAllString(text, ""))
	return collapseOvisRepeatedTail("OvisOCR3", text)
}

func collapseOvisRepeatedTail(provider, text string) string {
	// Use the model card's repeated-tail thresholds on Unicode characters.
	if len(text) < 8000 {
		return text
	}
	chars := []rune(text)
	n := len(chars)
	if n < 8000 {
		return text
	}
	for period := 1; period <= 200; period++ {
		start := n - period
		for start > 0 && chars[start-1] == chars[start-1+period] {
			start--
		}
		length := n - start
		if length >= 100 && length/period >= 5 {
			removed := length/period - 1
			// TrimSpace can leave a full closing tag as the partial period
			// when only its trailing separator is missing.
			split := start + length%period
			if ovisOCR3ClosingTag.MatchString(string(chars[start:split])) &&
				strings.TrimSpace(string(chars[split:start+period])) == "" {
				removed++
			}
			// A closing tag can cross the period boundary. Only scan the
			// whole page for nesting when the repeated tail contains one.
			if ovisOCR3TableEnd.MatchString(string(chars[n-2*period:])) {
				removed = min(removed, ovisOCR3RunesAfterTable(text)/period)
				if removed == 0 {
					return text
				}
			}
			common.Info(provider+" collapsed a repeated tail",
				zap.Int("period_runes", period), zap.Int("removed_repeats", removed))
			return string(chars[:n-removed*period])
		}
	}
	return text
}

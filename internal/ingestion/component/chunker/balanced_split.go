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
	"regexp"
	"sort"
	"unicode/utf8"
)

func closingForOpener(r rune) rune {
	switch r {
	case '(':
		return ')'
	case '（':
		return '）'
	case '[':
		return ']'
	case '【':
		return '】'
	case '「':
		return '」'
	case '『':
		return '』'
	case '《':
		return '》'
	case '“':
		return '”'
	case '‘':
		return '’'
	default:
		return 0
	}
}

func isEnclosureCloser(r rune) bool {
	switch r {
	case ')', '）', ']', '】', '」', '』', '》', '”', '’':
		return true
	default:
		return false
	}
}

// closedEnclosureSpans returns sorted, non-overlapping [openByte, closeByte]
// byte spans for properly matched bracket and directional quote pairs in text.
//
// Unclosed openers are dropped at blank lines ("\n\n") and at end of text so a
// stray opener cannot suppress sentence splitting across the rest of a
// document. ASCII straight quotes (' and ") are intentionally excluded because
// contractions and possessives are not paired enclosures.
func closedEnclosureSpans(text string) [][2]int {
	type openEntry struct {
		want rune
		pos  int
	}
	var stack []openEntry
	var spans [][2]int

	prevNewline := false
	for i := 0; i < len(text); {
		r, size := utf8.DecodeRuneInString(text[i:])
		if r == '\n' {
			if prevNewline {
				stack = stack[:0]
			}
			prevNewline = true
			i += size
			continue
		}
		if r != ' ' && r != '\t' && r != '\r' {
			prevNewline = false
		}

		if closer := closingForOpener(r); closer != 0 {
			stack = append(stack, openEntry{want: closer, pos: i})
		} else if isEnclosureCloser(r) {
			for j := len(stack) - 1; j >= 0; j-- {
				if stack[j].want == r {
					spans = append(spans, [2]int{stack[j].pos, i})
					stack = stack[:j]
					break
				}
			}
		}
		i += size
	}

	if len(spans) <= 1 {
		return spans
	}
	sort.Slice(spans, func(i, j int) bool {
		if spans[i][0] != spans[j][0] {
			return spans[i][0] < spans[j][0]
		}
		return spans[i][1] > spans[j][1]
	})
	merged := spans[:0]
	for _, s := range spans {
		if n := len(merged); n > 0 && s[0] <= merged[n-1][1] {
			if s[1] > merged[n-1][1] {
				merged[n-1][1] = s[1]
			}
			continue
		}
		merged = append(merged, s)
	}
	return merged
}

// findBalancedSplitIndices returns all matches of pattern in text whose start
// does not fall inside a closed bracket or directional quote pair.
func findBalancedSplitIndices(text string, pattern *regexp.Regexp) [][]int {
	if pattern == nil || text == "" {
		return nil
	}
	raw := pattern.FindAllStringIndex(text, -1)
	if len(raw) == 0 {
		return nil
	}
	spans := closedEnclosureSpans(text)
	if len(spans) == 0 {
		return raw
	}
	out := make([][]int, 0, len(raw))
	spanIdx := 0
	for _, idx := range raw {
		pos := idx[0]
		for spanIdx < len(spans) && spans[spanIdx][1] <= pos {
			spanIdx++
		}
		if spanIdx < len(spans) && pos > spans[spanIdx][0] && pos < spans[spanIdx][1] {
			continue
		}
		out = append(out, idx)
	}
	return out
}

// splitBalancedDropped splits text on balanced matches of pattern, dropping the
// matched delimiters (matching regexp.Split semantics outside closed pairs).
func splitBalancedDropped(text string, pattern *regexp.Regexp) []string {
	idxs := findBalancedSplitIndices(text, pattern)
	if len(idxs) == 0 {
		return []string{text}
	}
	out := make([]string, 0, len(idxs)+1)
	cursor := 0
	for _, idx := range idxs {
		out = append(out, text[cursor:idx[0]])
		cursor = idx[1]
	}
	out = append(out, text[cursor:])
	return out
}

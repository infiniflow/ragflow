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
	"unicode"
	"unicode/utf8"
)

const enclosureSlotCount = 9

// isApostropheWordLetter reports whether r can flank a word-internal curly
// apostrophe (U+2019, e.g. "It’s"). CJK scripts write directional single quotes
// directly against characters without spaces, so Han/Kana/Hangul characters
// flanking U+2019 remain quotation boundaries rather than apostrophes.
func isApostropheWordLetter(r rune) bool {
	return unicode.IsLetter(r) &&
		!unicode.Is(unicode.Han, r) &&
		!unicode.Is(unicode.Hiragana, r) &&
		!unicode.Is(unicode.Katakana, r) &&
		!unicode.Is(unicode.Hangul, r)
}

func openerSlot(r rune) int {
	switch r {
	case '(':
		return 0
	case '（':
		return 1
	case '[':
		return 2
	case '【':
		return 3
	case '「':
		return 4
	case '『':
		return 5
	case '《':
		return 6
	case '“':
		return 7
	case '‘':
		return 8
	default:
		return -1
	}
}

func closerSlot(r rune) int {
	switch r {
	case ')':
		return 0
	case '）':
		return 1
	case ']':
		return 2
	case '】':
		return 3
	case '」':
		return 4
	case '』':
		return 5
	case '》':
		return 6
	case '”':
		return 7
	case '’':
		return 8
	default:
		return -1
	}
}

// closedEnclosureSpans returns sorted, non-overlapping [openByte, closeByte]
// byte spans for properly matched bracket and directional quote pairs in text.
//
// Unclosed openers are dropped at blank lines ("\n\n") and at end of text so a
// stray opener cannot suppress sentence splitting across the rest of a
// document. ASCII straight quotes (' and ") are intentionally excluded, and a
// curly right single quote (U+2019) flanked by letters is treated as an
// apostrophe rather than a closing quote. Pending openers are indexed by slot
// so unmatched closers are skipped in O(1) time and the whole scan runs in
// amortized O(len(text)) time.
func closedEnclosureSpans(text string) [][2]int {
	type openEntry struct {
		slot int
		pos  int
	}
	var stack []openEntry
	var bySlot [enclosureSlotCount][]int
	var spans [][2]int

	clearStack := func() {
		stack = stack[:0]
		for s := range bySlot {
			bySlot[s] = bySlot[s][:0]
		}
	}

	prevNewline := false
	var prevRune rune
	for i := 0; i < len(text); {
		r, size := utf8.DecodeRuneInString(text[i:])
		if r == '\n' {
			if prevNewline {
				clearStack()
			}
			prevNewline = true
			prevRune = r
			i += size
			continue
		}
		if r != ' ' && r != '\t' && r != '\r' {
			prevNewline = false
		}

		if slot := openerSlot(r); slot >= 0 {
			bySlot[slot] = append(bySlot[slot], len(stack))
			stack = append(stack, openEntry{slot: slot, pos: i})
		} else if slot := closerSlot(r); slot >= 0 {
			isWordApostrophe := false
			if r == '’' && isApostropheWordLetter(prevRune) && i+size < len(text) {
				nextRune, _ := utf8.DecodeRuneInString(text[i+size:])
				isWordApostrophe = isApostropheWordLetter(nextRune)
			}
			if !isWordApostrophe && len(bySlot[slot]) > 0 {
				j := bySlot[slot][len(bySlot[slot])-1]
				spans = append(spans, [2]int{stack[j].pos, i})
				for k := len(stack) - 1; k >= j; k-- {
					s := stack[k].slot
					bySlot[s] = bySlot[s][:len(bySlot[s])-1]
				}
				stack = stack[:j]
			}
		}
		prevRune = r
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

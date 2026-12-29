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

type enclosureOpen struct {
	slot int
	pos  int
}

type enclosureStack struct {
	entries []enclosureOpen
	bySlot  [enclosureSlotCount][]int
}

func (s *enclosureStack) clear() {
	s.entries = s.entries[:0]
	for slot := range s.bySlot {
		s.bySlot[slot] = s.bySlot[slot][:0]
	}
}

func (s *enclosureStack) push(slot, pos int) {
	s.bySlot[slot] = append(s.bySlot[slot], len(s.entries))
	s.entries = append(s.entries, enclosureOpen{slot: slot, pos: pos})
}

func (s *enclosureStack) close(slot, pos int) ([2]int, bool) {
	positions := s.bySlot[slot]
	if len(positions) == 0 {
		return [2]int{}, false
	}
	j := positions[len(positions)-1]
	span := [2]int{s.entries[j].pos, pos}
	for k := len(s.entries) - 1; k >= j; k-- {
		sl := s.entries[k].slot
		s.bySlot[sl] = s.bySlot[sl][:len(s.bySlot[sl])-1]
	}
	s.entries = s.entries[:j]
	return span, true
}

func isCurlyWordApostrophe(r, prevRune rune, rest string) bool {
	if r != '’' || !isApostropheWordLetter(prevRune) || rest == "" {
		return false
	}
	nextRune, _ := utf8.DecodeRuneInString(rest)
	return isApostropheWordLetter(nextRune)
}

func mergeEnclosureSpans(spans [][2]int) [][2]int {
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
	for _, sp := range spans {
		if n := len(merged); n > 0 && sp[0] <= merged[n-1][1] {
			if sp[1] > merged[n-1][1] {
				merged[n-1][1] = sp[1]
			}
			continue
		}
		merged = append(merged, sp)
	}
	return merged
}

// closedEnclosureSpans returns sorted, non-overlapping [openByte, closeByte]
// byte spans for properly matched bracket and directional quote pairs in text.
//
// Unclosed openers are dropped at blank lines ("\n\n") and at end of text so a
// stray opener cannot suppress sentence splitting across the rest of a
// document. ASCII straight quotes (' and ") are intentionally excluded, and a
// curly right single quote (U+2019) flanked by non-CJK letters is treated as an
// apostrophe rather than a closing quote. Pending openers are indexed by slot
// so unmatched closers are skipped in O(1) time and the whole scan runs in
// amortized O(len(text)) time.
func closedEnclosureSpans(text string) [][2]int {
	var stack enclosureStack
	var spans [][2]int

	prevNewline := false
	var prevRune rune
	for i := 0; i < len(text); {
		r, size := utf8.DecodeRuneInString(text[i:])
		if r == '\n' {
			if prevNewline {
				stack.clear()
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
			stack.push(slot, i)
		} else if slot := closerSlot(r); slot >= 0 && !isCurlyWordApostrophe(r, prevRune, text[i+size:]) {
			if span, ok := stack.close(slot, i); ok {
				spans = append(spans, span)
			}
		}
		prevRune = r
		i += size
	}
	return mergeEnclosureSpans(spans)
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

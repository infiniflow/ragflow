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
)

var (
	ocrDisplayMath = regexp.MustCompile(`(?s)\\\[(.*?)\\\]`)
	ocrInlineMath  = regexp.MustCompile(`(?s)\\\((.*?)\\\)`)
	ocrListMarker  = regexp.MustCompile(`^(?:[-*+]|\d{1,9}[.)])[ \t]`)
)

// ocrBlockTransform optionally consumes a custom block starting at lines[i],
// returning the replacement output lines, the next line index, and whether a
// custom block was matched.
type ocrBlockTransform func(lines []string, i int) ([]string, int, bool)

// normalizeOCRMarkdown normalizes LaTeX delimiters in Markdown prose while
// preserving fenced code blocks (including inside blockquotes), indented code
// lines, and inline backtick code spans verbatim.
func normalizeOCRMarkdown(text string, transform ocrBlockTransform) string {
	return normalizeOCRMarkdownWithProse(text, transform, nil)
}

func normalizeOCRMarkdownWithProse(text string, transform ocrBlockTransform, proseTransform func(string) string) string {
	lines := strings.Split(text, "\n")
	var out []string
	var prose []string
	flushProse := func() {
		if len(prose) == 0 {
			return
		}
		out = append(out, normalizeInlineProse(strings.Join(prose, "\n"), proseTransform))
		prose = prose[:0]
	}

	fence := ""
	fenceDepth := 0
	for i := 0; i < len(lines); {
		depth, rest := stripBlockquotePrefix(lines[i])
		if fence != "" {
			if depth < fenceDepth {
				fence = ""
				fenceDepth = 0
				continue
			}
			out = append(out, lines[i])
			if depth == fenceDepth && isClosingCodeFence(rest, fence) {
				fence = ""
				fenceDepth = 0
			}
			i++
			continue
		}
		if marker := openingCodeFence(rest); marker != "" {
			flushProse()
			fence = marker
			fenceDepth = depth
			out = append(out, lines[i])
			i++
			continue
		}
		if isIndentedCodeLine(rest) {
			flushProse()
			out = append(out, lines[i])
			i++
			continue
		}
		if depth == 0 && transform != nil {
			if replaced, next, ok := transform(lines, i); ok {
				flushProse()
				out = append(out, replaced...)
				i = next
				continue
			}
		}
		prose = append(prose, lines[i])
		i++
	}
	flushProse()
	return strings.Join(out, "\n")
}

func stripUpToThreeSpaces(s string) string {
	n := 0
	for n < 3 && n < len(s) && s[n] == ' ' {
		n++
	}
	return s[n:]
}

func stripBlockquotePrefix(line string) (int, string) {
	depth := 0
	rest := line
	for {
		trimmed := stripUpToThreeSpaces(rest)
		if !strings.HasPrefix(trimmed, ">") {
			return depth, rest
		}
		depth++
		rest = trimmed[1:]
		if strings.HasPrefix(rest, " ") {
			rest = rest[1:]
		}
	}
}

func openingCodeFence(rest string) string {
	s := stripUpToThreeSpaces(rest)
	if len(s) < 3 || (s[0] != '`' && s[0] != '~') {
		return ""
	}
	n := countRun(s, 0, s[0])
	if n < 3 {
		return ""
	}
	if s[0] == '`' && strings.ContainsRune(s[n:], '`') {
		return ""
	}
	return s[:n]
}

func isClosingCodeFence(rest, fence string) bool {
	s := strings.TrimRight(stripUpToThreeSpaces(rest), " \t")
	return len(s) >= len(fence) && strings.HasPrefix(s, fence) && strings.Trim(s, fence[:1]) == ""
}

func isIndentedCodeLine(rest string) bool {
	if strings.HasPrefix(rest, "\t") {
		return strings.TrimSpace(rest) != ""
	}
	if !strings.HasPrefix(rest, "    ") {
		return false
	}
	trimmed := strings.TrimSpace(rest)
	return trimmed != "" && !isMarkdownListMarker(trimmed)
}

func isMarkdownListMarker(trimmed string) bool {
	return ocrListMarker.MatchString(trimmed)
}

func normalizeInlineMath(prose string) string {
	return normalizeInlineProse(prose, nil)
}

func normalizeInlineProse(prose string, extra func(string) string) string {
	if !strings.ContainsRune(prose, '`') {
		return applyProseTransforms(prose, extra)
	}
	var out strings.Builder
	plainStart := 0
	for i := 0; i < len(prose); {
		if prose[i] != '`' {
			i++
			continue
		}
		ticks := countRun(prose, i, '`')
		end := findClosingBackticks(prose, i+ticks, ticks)
		if end < 0 {
			i += ticks
			continue
		}
		out.WriteString(applyProseTransforms(prose[plainStart:i], extra))
		out.WriteString(prose[i:end])
		i = end
		plainStart = end
	}
	out.WriteString(applyProseTransforms(prose[plainStart:], extra))
	return out.String()
}

func applyProseTransforms(text string, extra func(string) string) string {
	if extra != nil {
		text = extra(text)
	}
	return replaceMathDelimiters(text)
}

func trimOuterBlankLines(text string) string {
	lines := strings.Split(text, "\n")
	start := 0
	for start < len(lines) && strings.TrimSpace(lines[start]) == "" {
		start++
	}
	end := len(lines)
	for end > start && strings.TrimSpace(lines[end-1]) == "" {
		end--
	}
	if start >= end {
		return ""
	}
	return strings.Join(lines[start:end], "\n")
}

func countRun(s string, start int, ch byte) int {
	n := 0
	for start+n < len(s) && s[start+n] == ch {
		n++
	}
	return n
}

func findClosingBackticks(s string, start, ticks int) int {
	for i := start; i < len(s); {
		if s[i] != '`' {
			i++
			continue
		}
		run := countRun(s, i, '`')
		if run == ticks {
			return i + run
		}
		i += run
	}
	return -1
}

func replaceMathDelimiters(text string) string {
	text = ocrDisplayMath.ReplaceAllString(text, "$$$$$1$$$$")
	return ocrInlineMath.ReplaceAllString(text, "$$${1}$$")
}

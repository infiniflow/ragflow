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

package service

import (
	"context"
	"math"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// sentenceSplitRE splits text on Chinese / English / Arabic sentence-ending
// punctuation for citation alignment.
var sentenceSplitRE = regexp.MustCompile(`([^\|][；。？!！,؛؟.\n]|[a-z؀-ۿ][.?;!،؛؟][ \n])`)

const minSentenceLen = 5

// Embedder abstracts embedding-model access so InsertCitations is testable.
type Embedder interface {
	Encode(ctx context.Context, texts []string) ([][]float64, error)
}

// CitationMarkerPattern matches "[ID:N]" or bare "[N]" with Arabic digit support,
// allowing optional whitespace after "ID:" (e.g. "[ID: 12]").
var CitationMarkerPattern = regexp.MustCompile(`\[(?:ID:\s*)?([0-9\x{0660}-\x{0669}\x{06F0}-\x{06F9}]+)\]`)

// badCitationPatterns match malformed citation shapes that LLMs sometimes emit:
// the delimited shapes plus the bare "ref12" shape.
var badCitationPatterns = append(append([]*regexp.Regexp{}, delimitedBadCitationPatterns...), refCitationPattern)

// refCitationPattern matches the bare "ref12" citation shape. Unlike the
// delimited shapes it also matches ordinary text such as "The filing is ref123".
var refCitationPattern = regexp.MustCompile(`(?i)\bref\s*([0-9\x{0660}-\x{0669}\x{06F0}-\x{06F9}]+)\b`) // ref12

// delimitedBadCitationPatterns match the malformed citation shapes that carry
// "ID" or "ref" inside brackets or parentheses, so they cannot be ordinary text.
var delimitedBadCitationPatterns = []*regexp.Regexp{
	regexp.MustCompile(`\(\s*ID\s*[:： ]*\s*([0-9\x{0660}-\x{0669}\x{06F0}-\x{06F9}]+)\s*\)`),            // (ID: 12)
	regexp.MustCompile(`\[\s*ID\s*[:： ]*\s*([0-9\x{0660}-\x{0669}\x{06F0}-\x{06F9}]+)\s*\]`),            // [ID: 12]
	regexp.MustCompile(`【\s*ID\s*[:： ]*\s*([0-9\x{0660}-\x{0669}\x{06F0}-\x{06F9}]+)\s*】`),              // 【ID: 12】
	regexp.MustCompile(`(?i)\[\s*ref\s*(?:[:=]\s*|\s+)([0-9\x{0660}-\x{0669}\x{06F0}-\x{06F9}]+)\s*\]`), // [ref=12], [ref: 12], [ref 12]
	regexp.MustCompile(`(?i)\[\s*ref\s*([0-9\x{0660}-\x{0669}\x{06F0}-\x{06F9}]+)\s*\]`),                // [ref12]
	// (**ID:5**) / (*ID: 5*) — markdown-asterisk-wrapped parenthetical cites that
	// models sometimes emit instead of [ID:5], normalized before the final answer
	// reaches the UI.
	regexp.MustCompile(`\(\s*\**\s*ID\s*[:： ]*\s*([0-9\x{0660}-\x{0669}\x{06F0}-\x{06F9}]+)\s*\**\s*\)`), // (**ID: 12**)
}

// standaloneRefCitationPattern covers the unbracketed ref=12/ref:12 forms.
// It is applied separately so URL query parameters such as ?ref=12 are left
// untouched.
var standaloneRefCitationPattern = regexp.MustCompile(`(?i)\bref\s*[:=]\s*([0-9\x{0660}-\x{0669}\x{06F0}-\x{06F9}]+)\b`)
var citationURLPattern = regexp.MustCompile(`(?i)\bhttps?://[^\s<>()]+`)

func citationIndexInsideURL(text string, index int) bool {
	for _, span := range citationURLPattern.FindAllStringIndex(text, -1) {
		if index >= span[0] && index < span[1] {
			return true
		}
	}
	return false
}

func replaceStandaloneRefCitations(text string, replacement func(string) string) string {
	matches := standaloneRefCitationPattern.FindAllStringSubmatchIndex(text, -1)
	if len(matches) == 0 {
		return text
	}
	var b strings.Builder
	b.Grow(len(text))
	last := 0
	for _, m := range matches {
		b.WriteString(text[last:m[0]])
		if citationIndexInsideURL(text, m[0]) {
			b.WriteString(text[m[0]:m[1]])
		} else {
			b.WriteString(replacement(normalizeArabicDigits(text[m[2]:m[3]])))
		}
		last = m[1]
	}
	b.WriteString(text[last:])
	return b.String()
}

// InsertCitations decorates answer with [ID:n] citation markers.
//
// Algorithm:
//  1. Split into sentences, preserving ``` code blocks.
//  2. Drop sentences shorter than minSentenceLen.
//  3. Encode sentences → sentence vectors.
//  4. Compute cosine similarity between each sentence and each chunk vector.
//  5. Threshold descent (0.63 → 0.3, ×0.8 per round): find chunks where
//     similarity > max*0.99.  Up to 4 chunks per sentence.
//  6. Rebuild answer text with [ID:n] markers inserted after cited sentences,
//     where n is the cited chunk's position in chunks (see applyCitations).
//
// Returns the decorated answer and the set of cited chunk indices.
func InsertCitations(ctx context.Context, answer string, chunks []SourcedChunk, embedder Embedder, chunkVectors [][]float64) (string, []int) {
	sentences, sentenceIdx := splitAnswer(answer)
	if len(sentences) == 0 || len(chunks) == 0 || len(chunkVectors) == 0 {
		return answer, nil
	}

	sentenceVecs, err := embedder.Encode(ctx, sentences)
	if err != nil || len(sentenceVecs) == 0 {
		return answer, nil
	}

	return InsertCitationsWithVectors(answer, chunks, sentenceVecs, chunkVectors, sentences, sentenceIdx)
}

// InsertCitationsWithVectors is the pure core: pre-split sentences, pre-encoded
// vectors.  Separated from the encoding step for testability.
func InsertCitationsWithVectors(
	answer string,
	chunks []SourcedChunk,
	sentenceVecs, chunkVectors [][]float64,
	sentences []string,
	sentenceIdx []int,
) (string, []int) {
	if len(sentences) != len(sentenceVecs) {
		n := len(sentenceVecs)
		if n < len(sentences) {
			sentences = sentences[:n]
			sentenceIdx = sentenceIdx[:n]
		}
	}

	sim := cosineSimMatrix(sentenceVecs, chunkVectors)
	cites := findCitations(sim)

	return applyCitations(answer, sentences, sentenceIdx, cites, chunks)
}

// splitAnswer splits answer text into sentences, preserving ``` code blocks.
func splitAnswer(answer string) ([]string, []int) {
	blocks := strings.Split(answer, "```")
	var rawPieces []string
	for i, block := range blocks {
		if i%2 == 1 {
			// Code block — keep intact, won't receive citations.
			rawPieces = append(rawPieces, "```"+block+"```\n")
		} else {
			// Regular text — split on sentence boundaries.
			rawPieces = append(rawPieces, sentenceSplit(block)...)
		}
	}
	// Filter out short pieces.
	var sentences []string
	var sentenceIdx []int
	for i, t := range rawPieces {
		if len(strings.TrimSpace(t)) >= minSentenceLen {
			sentences = append(sentences, t)
			sentenceIdx = append(sentenceIdx, i)
		}
	}
	return sentences, sentenceIdx
}

func sentenceSplit(text string) []string {
	indices := sentenceSplitRE.FindAllStringIndex(text, -1)
	if len(indices) == 0 {
		return []string{text}
	}
	var result []string
	prev := 0
	for _, idx := range indices {
		if isNumberSeparator(text, idx[1]-1) {
			continue
		}
		result = append(result, text[prev:idx[1]])
		prev = idx[1]
	}
	if prev < len(text) {
		result = append(result, text[prev:])
	}
	return result
}

// isNumberSeparator reports whether text[i] is a '.' or ',' with a digit on
// both sides, as in 3.5 or 1,000. Splitting there would cut the number in two.
func isNumberSeparator(text string, i int) bool {
	if i < 1 || i+1 >= len(text) || (text[i] != '.' && text[i] != ',') {
		return false
	}
	isDigit := func(c byte) bool { return c >= '0' && c <= '9' }
	return isDigit(text[i-1]) && isDigit(text[i+1])
}

// applyCitations rebuilds the answer text with [ID:n] markers inserted after
// each cited sentence position.
//
// n is the cited chunk's POSITION in chunks, not its chunk id: the caller returns
// that same list as the reference, and the client resolves a marker by indexing it
// with the number the marker carries. A chunk id (opaque text, only digits parse)
// would come back as a dead marker on both consumers.
func applyCitations(answer string, sentences []string, sentenceIdx []int, cites map[int][]int, chunks []SourcedChunk) (string, []int) {
	blocks := strings.Split(answer, "```")
	var rawPieces []string
	for i, block := range blocks {
		if i%2 == 1 {
			rawPieces = append(rawPieces, "```"+block+"```\n")
		} else {
			rawPieces = append(rawPieces, sentenceSplit(block)...)
		}
	}
	// Map sentence position → chunk IDs to insert.
	citedChunks := make(map[int]string)
	seenChunks := make(map[int]bool)
	var citedIndices []int
	for i, rawIdx := range sentenceIdx {
		if chunkIdxs, ok := cites[i]; ok {
			var markers []string
			for _, ci := range chunkIdxs {
				if ci < len(chunks) && !seenChunks[ci] {
					seenChunks[ci] = true
					markers = append(markers, " [ID:"+strconv.Itoa(ci)+"]")
					citedIndices = append(citedIndices, ci)
				}
			}
			citedChunks[rawIdx] = strings.Join(markers, "")
		}
	}

	var b strings.Builder
	for i, p := range rawPieces {
		// The marker belongs to the sentence, so it goes before the whitespace
		// that separates the sentence from the next one (a newline ends a list
		// item, and a marker after it would start the next line). A fenced code
		// block keeps its trailing newline: a marker on the closing fence line
		// would stop the fence from closing.
		body := p
		if !strings.HasPrefix(p, "```") {
			body = strings.TrimRight(p, " \t\r\n")
			// A backslash right before the newline is a Markdown hard break;
			// keep the backslash-newline pair together, marker in front.
			if rest := p[len(body):]; (strings.HasPrefix(rest, "\n") || strings.HasPrefix(rest, "\r\n")) && endsWithUnescapedBackslash(body) {
				body = body[:len(body)-1]
			}
		}
		b.WriteString(body)
		if markers, ok := citedChunks[i]; ok {
			b.WriteString(markers)
		}
		b.WriteString(p[len(body):])
	}
	return b.String(), citedIndices
}

// endsWithUnescapedBackslash reports whether s ends in a backslash that is not
// itself escaped by the one before it.
func endsWithUnescapedBackslash(s string) bool {
	n := 0
	for i := len(s) - 1; i >= 0 && s[i] == '\\'; i-- {
		n++
	}
	return n%2 == 1
}

// ---- Pure computation helpers ----

func cosineSimMatrix(a, b [][]float64) [][]float64 {
	m := make([][]float64, len(a))
	for i := range a {
		m[i] = make([]float64, len(b))
		na := vecNorm(a[i])
		if na == 0 {
			continue
		}
		for j := range b {
			nb := vecNorm(b[j])
			if nb == 0 {
				continue
			}
			m[i][j] = dot(a[i], b[j]) / (na * nb)
		}
	}
	return m
}

func vecNorm(v []float64) float64 {
	var s float64
	for _, x := range v {
		s += x * x
	}
	return math.Sqrt(s)
}

func dot(a, b []float64) float64 {
	n := len(a)
	if len(b) < n {
		n = len(b)
	}
	var s float64
	for i := 0; i < n; i++ {
		s += a[i] * b[i]
	}
	return s
}

func findCitations(sim [][]float64) map[int][]int {
	cites := make(map[int][]int)
	thr := 0.63
	for thr > 0.3 && len(cites) == 0 {
		for i := range sim {
			mx := maxRow(sim[i]) * 0.99
			if mx < thr {
				continue
			}
			var matches []int
			for j, s := range sim[i] {
				if s > mx {
					matches = append(matches, j)
				}
			}
			if len(matches) > 4 {
				matches = matches[:4]
			}
			if len(matches) > 0 {
				cites[i] = matches
			}
		}
		thr *= 0.8
	}
	return cites
}

func maxRow(row []float64) float64 {
	if len(row) == 0 {
		return 0
	}
	mx := row[0]
	for _, v := range row[1:] {
		if v > mx {
			mx = v
		}
	}
	return mx
}

// normalizeArabicDigits converts Arabic-Indic (U+0660-0669) and
// Eastern Arabic-Indic (U+06F0-06F9) digits to ASCII.
func normalizeArabicDigits(s string) string {
	if s == "" {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r >= 0x0660 && r <= 0x0669:
			b.WriteRune(r - 0x0660 + '0')
		case r >= 0x06F0 && r <= 0x06F9:
			b.WriteRune(r - 0x06F0 + '0')
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// HasCitationMarkers reports whether answer already contains canonical citation markers.
func HasCitationMarkers(answer string) bool {
	if answer == "" {
		return false
	}
	return CitationMarkerPattern.MatchString(normalizeArabicDigits(answer))
}

// ExtractCitationMarkers returns chunk indices from citation markers within [0, maxIndex).
// Preserves first-seen order, no duplicates.
func ExtractCitationMarkers(answer string, maxIndex int) []int {
	if answer == "" || maxIndex <= 0 {
		return nil
	}
	seen := make(map[int]struct{})
	var out []int
	for _, m := range CitationMarkerPattern.FindAllStringSubmatch(normalizeArabicDigits(answer), -1) {
		if len(m) < 2 {
			continue
		}
		var n int
		for _, r := range m[1] {
			if r < '0' || r > '9' {
				n = 0
				break
			}
			n = n*10 + int(r-'0')
		}
		if n < 0 || n >= maxIndex {
			continue
		}
		if _, ok := seen[n]; ok {
			continue
		}
		seen[n] = struct{}{}
		out = append(out, n)
	}
	return out
}

// RepairBadCitationFormats rewrites bad citation shapes into canonical "[ID:N]" form
func RepairBadCitationFormats(answer string) string {
	if answer == "" {
		return answer
	}
	working := answer
	for _, pat := range badCitationPatterns {
		matches := pat.FindAllStringSubmatchIndex(working, -1)
		if len(matches) == 0 {
			continue
		}
		var b strings.Builder
		b.Grow(len(working))
		last := 0
		for _, m := range matches {
			b.WriteString(working[last:m[0]])
			digits := normalizeArabicDigits(working[m[2]:m[3]])
			b.WriteString("[ID:")
			b.WriteString(digits)
			b.WriteString("]")
			last = m[1]
		}
		b.WriteString(working[last:])
		working = b.String()
	}
	working = replaceStandaloneRefCitations(working, func(digits string) string { return "[ID:" + digits + "]" })
	return working
}

// slotCitationPattern matches slot-table citations that leak into the final
// answer. The compose prompt's Research Summary renders the slot draft
// ("- slot 0 [entity]: ..."), and models occasionally cite those internal
// lines with the citation format instead of the evidence blocks:
// "[ID:Slot 0]", "[ID: slot 0]", "[Slot 0]". Such markers index the internal
// slot table — no chunk the user can open — so they must be rewritten into
// citations of the chunk the slot was filled from, or dropped.
var slotCitationPattern = regexp.MustCompile(`(?i)\[\s*(?:ID\s*[:： ]*\s*)?slot\s*([0-9]+)\s*\]`)

// rangeCitationPattern matches range-merged citations: "[ID:1-3]", "[ID: 1 - 3]",
// "[ID:1~3]". Models sometimes compress consecutive individual citations
// ([ID:1][ID:2][ID:3]) into such a range on their own — no code path produces
// it, and no chunk resolves through it, so it must be normalized defensively.
var rangeCitationPattern = regexp.MustCompile(`(?i)\[\s*ID\s*[:： ]*\s*([0-9]+)\s*[-–—~～]\s*([0-9]+)\s*\]`)

// Keep an unfinished citation until its closing delimiter arrives. Retaining
// the trailing word also preserves the word boundaries used by refN markers.
var citationStreamTailPattern = regexp.MustCompile(`(?i)[\[(【][\s*idslotref:=：0-9\x{0660}-\x{0669}\x{06F0}-\x{06F9}–—~～-]*$|#{1,2}(?:[0-9]+\$?)?$|\bref\s*[:=]?\s*[0-9\x{0660}-\x{0669}\x{06F0}-\x{06F9}]*$|\w+$`)

// bareCitationPattern matches the bare "[n]" citation shape, with the same
// digits CitationMarkerPattern accepts.
var bareCitationPattern = regexp.MustCompile(`\[([0-9\x{0660}-\x{0669}\x{06F0}-\x{06F9}]+)\]`)

// codeRegionPattern matches the Markdown code regions a bare "[n]" belongs to
// as source text: both fence characters CommonMark defines, and inline spans.
// A tilde fence needs three of them, so it cannot be read as the two of
// ~~strikethrough~~. An unterminated fence runs to the end of the message, as
// it renders.
var codeRegionPattern = regexp.MustCompile("(?s)```.*?(?:```|$)|~~~.*?(?:~~~|$)|`[^`\n]*`")

// citationIndexPatterns are the citation shapes that cannot be ordinary text,
// each capturing the index it cites in its first group. The bare "ref12" is
// not among them: stripDelimitedCitations keeps it because it may be ordinary
// text, and a shape that survives as text proves nothing about what the
// answer cited. Its bracketed forms are in delimitedBadCitationPatterns and
// the "ref=12" one is removed, so both remain evidence.
var citationIndexPatterns = append(
	append([]*regexp.Regexp{}, delimitedBadCitationPatterns...),
	slotCitationPattern, standaloneRefCitationPattern,
)

// citedIndices collects the indices text cites in a shape that cannot be
// ordinary text. A bare "[n]" repeats one of those indices; a number the
// answer never cited, such as the [2024] of "the allowed years are [2024]",
// does not. It must read the answer as it was written, before
// stripDelimitedCitations removes the shapes this evidence comes from.
func citedIndices(text string) map[string]struct{} {
	cited := make(map[string]struct{})
	add := func(digits string) {
		if digits != "" {
			cited[normalizeArabicDigits(digits)] = struct{}{}
		}
	}
	// citationMarkerRe carries no capture group: its digits are what the
	// delimiters enclose.
	for _, marker := range citationMarkerRe.FindAllString(text, -1) {
		add(strings.TrimSuffix(strings.TrimPrefix(marker, "##"), "$$"))
	}
	// canonicalIDMarkerPattern carries no capture group either. "ID" holds no
	// digit, so a match is its index once the other characters are dropped.
	for _, match := range canonicalIDMarkerPattern.FindAllString(text, -1) {
		add(digitsOf(match))
	}
	for _, pattern := range citationIndexPatterns {
		for _, match := range pattern.FindAllStringSubmatch(text, -1) {
			add(match[1])
		}
	}
	// A range cites every index it spans.
	for _, match := range rangeCitationPattern.FindAllStringSubmatch(text, -1) {
		low, lowErr := strconv.Atoi(match[1])
		high, highErr := strconv.Atoi(match[2])
		if lowErr != nil || highErr != nil || high-low > maxCitationRangeSpan {
			continue
		}
		for i := low; i <= high; i++ {
			add(strconv.Itoa(i))
		}
	}
	return cited
}

// digitsOf returns the ASCII digits of s, Arabic-Indic ones converted.
func digitsOf(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range normalizeArabicDigits(s) {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// maxCitationRangeSpan bounds how many indices one range contributes, so a
// malformed "[ID:1-999999999]" cannot cost a long loop.
const maxCitationRangeSpan = 128

// stripBareCitations removes the bare "[n]" citation markers of text, which
// ExtractCitationMarkers reads as citations through CitationMarkerPattern.
// Only a cited index is removed: a number the answer did not cite is its own
// content, which the model may need to answer a follow-up about it.
// Subscripts keep their markers ("arr[0]", "x[12]") whether or not the index
// was cited: an identifier character precedes them, which a citation never
// follows. Code blocks and spans are copied verbatim.
func stripBareCitations(text string, cited map[string]struct{}) string {
	var b strings.Builder
	b.Grow(len(text))
	last := 0
	for _, span := range codeRegionPattern.FindAllStringIndex(text, -1) {
		b.WriteString(stripBareCitationsInProse(text[last:span[0]], cited))
		b.WriteString(text[span[0]:span[1]])
		last = span[1]
	}
	b.WriteString(stripBareCitationsInProse(text[last:], cited))
	return b.String()
}

// stripBareCitationsInProse removes the cited bare "[n]" markers of a run of
// text that holds no code region.
func stripBareCitationsInProse(text string, cited map[string]struct{}) string {
	matches := bareCitationPattern.FindAllStringSubmatchIndex(text, -1)
	if len(matches) == 0 {
		return text
	}
	var b strings.Builder
	b.Grow(len(text))
	last := 0
	for _, m := range matches {
		b.WriteString(text[last:m[0]])
		_, isCited := cited[normalizeArabicDigits(text[m[2]:m[3]])]
		r, _ := utf8.DecodeLastRuneInString(text[:m[0]])
		if !isCited || isIdentifierRune(r) {
			b.WriteString(text[m[0]:m[1]])
		}
		last = m[1]
	}
	b.WriteString(text[last:])
	return b.String()
}

// isIdentifierRune reports whether r can carry an identifier a subscript
// follows, so "arr[0]" is read as indexing rather than as a citation. Only
// ASCII counts: an indexed expression is written in it, while a letter of a
// script that puts no space before its punctuation says nothing about
// indexing - reading it as an identifier is what kept a citation in
// "决议已通过[3]。". Prose in that script relies on the turn's citations
// instead, which is the stronger evidence anyway.
func isIdentifierRune(r rune) bool {
	return r == '_' || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
}

// stripCitations removes every citation shape the answer path accepts,
// including the bare "ref12" shape.
func stripCitations(text string) string {
	return refCitationPattern.ReplaceAllString(stripDelimitedCitations(text), "")
}

// stripDelimitedCitations removes the citation shapes that cannot be ordinary
// text: ##n$$, [ID:n] and its slot/range variants, and the delimited bad
// shapes. It keeps "ref12", which a previous answer may use as plain text.
func stripDelimitedCitations(text string) string {
	text = cleanCitationMarkers(text)
	text = canonicalIDMarkerPattern.ReplaceAllString(text, "")
	text = slotCitationPattern.ReplaceAllString(text, "")
	text = rangeCitationPattern.ReplaceAllString(text, "")
	for _, pattern := range delimitedBadCitationPatterns {
		text = pattern.ReplaceAllString(text, "")
	}
	text = replaceStandaloneRefCitations(text, func(string) string { return "" })
	return text
}

type citationStreamFilter struct {
	pending string
}

func (f *citationStreamFilter) write(delta string) string {
	f.pending += delta
	end := len(f.pending)
	if tail := citationStreamTailPattern.FindStringIndex(f.pending); tail != nil {
		// A complete URL can end in a query parameter such as `?ref=12`.
		// Keep that span together so URL context is still available when
		// stripCitations checks the standalone ref marker.
		if !citationIndexInsideURL(f.pending, tail[0]) {
			end = tail[0]
		}
	}
	text := stripCitations(f.pending[:end])
	f.pending = f.pending[end:]
	return text
}

func (f *citationStreamFilter) flush() string {
	text := stripCitations(f.pending)
	f.pending = ""
	return text
}

// canonicalIDMarkerPattern matches a citation marker that carries the literal
// "ID:" prefix — the form the citation rules prescribe, and the only one that can
// be removed from the answer without risking ordinary text like "[2024]".
var canonicalIDMarkerPattern = regexp.MustCompile(
	`(?i)\[\s*ID\s*[:： ]*\s*[0-9\x{0660}-\x{0669}\x{06F0}-\x{06F9}]+\s*\]`)

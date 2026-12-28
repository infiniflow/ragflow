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

// SCOPE (honest) for title.go:
//
//   - TitleChunker is the dispatcher for the three Go chunks: this
//     file holds the TitleChunker variant itself, which mirrors the upstream
//     TitleChunker — it
//
//     holds no business logic of its own; the actual chunking
//     happens in group.go / hierarchy.go depending on the
//     `method` param.
//
//     TitleChunker.Invoke dispatches synchronously to group.go or
//     hierarchy.go.
//
//   - HEADING DETECTION PARITY:
//
// The Go side uses two heading-detection strategies:
//
//	(1) PDF outlines   (extract_pdf_outlines, requires deepdoc/parser)
//	(2) Regex families (the user's `levels` param) with a layout-hint
//	fallback (layout field matches section/title/head).
//	The Go port ships strategy (2) IN FULL, including the
//	match_layout_level fallback (Gap C closed).
//
//	A non-regex text record whose layout flags it as a
//	section/title/head and whose text passes not_title is promoted to
//	fallback_level = len(selected_group) + 1. Strategy (1) —
//	PDF-outline detection — is also ported: newLevelContext
//	(title.go) reads the Parser-supplied file.outline via
//	outlineFromUpstream / resolveOutlineLevels / outlineSimilarity
//
// before falling back to the regex/layout branch, wired into group.go /
// hierarchy.go (Chunker omission 1.5, Gap C closed).
//
//   - The Go port SHIPS a hardcoded BULLET_PATTERN fallback
//     (Chunker omission 1.7, Gap C closed): when the regex/layout
//     branch yields BODY_LEVEL-only records, resolveTitleLevels
//     (title.go) calls bulletsCategory over bulletPatterns (title.go,
//     matching the shipped BULLET_PATTERN) to recover structure from
//     numbered/bulleted list entries, before the layout-title fallback.
//     It never overrides an existing level assignment.
//
//   - Two Go-side guards narrow the regex branch: level patterns are
//
// compiled with `{,n}` repetition rewritten to RE2's
//
//	  `{0,n}` (the shipped templates use it, and RE2 reads the braces
//	  literally), and a matched line that is too long to be a heading
//	  stays body text so include_heading_content cannot copy a body
//	  paragraph into every chunk below it.
//
//	- GROUP-TITLE and HIERARCHY-TITLE are separate Go files
//	  (`group.go`, `hierarchy.go`); they share the resolve_levels
//	  path with TitleChunker but their build_chunks logic differs.
package chunker

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"ragflow/internal/agent/runtime"
	"ragflow/internal/common"
	"ragflow/internal/entity"
	"ragflow/internal/ingestion/component/globals"
	"ragflow/internal/ingestion/component/schema"

	"gorm.io/gorm"
)

type titleChunkerParam struct {
	chunkerImageParam
	schema.TitleChunkerParam
}

// Update applies title/manual heading settings and independent media windows.
func (p *titleChunkerParam) Update(conf map[string]any) error {
	p.updateImageOptions(conf)

	if conf == nil {
		return nil
	}
	if v, ok := conf["method"].(string); ok {
		p.TitleChunkerParam.Method = v
	}
	if v, ok := conf["levels"].([]any); ok {
		p.TitleChunkerParam.Levels = parseLevels(v)
	} else if v, ok := conf["levels"].([][]string); ok {
		p.TitleChunkerParam.Levels = v
	}
	if v, ok := schema.NumericFromAny(conf["hierarchy"]); ok {
		n := int(v)
		p.TitleChunkerParam.Hierarchy = &n
	}
	if v, ok := conf["include_heading_content"].(bool); ok {
		p.TitleChunkerParam.IncludeHeadingContent = v
	}
	if v, ok := conf["root_chunk_as_heading"].(bool); ok {
		p.TitleChunkerParam.RootChunkAsHeading = v
	}
	if v, ok := schema.NumericFromAny(conf["chunk_token_cap"]); ok {
		p.TitleChunkerParam.ChunkTokenCap = int(v)
	}
	for _, field := range []struct {
		name   string
		target *int
	}{
		{"table_context_size", &p.TableContextSize},
		{"image_context_size", &p.ImageContextSize},
	} {
		raw, exists := conf[field.name]
		if !exists {
			continue
		}
		value, ok := schema.NumericFromAny(raw)
		if !ok || math.IsNaN(value) || math.IsInf(value, 0) || value < 0 ||
			math.Trunc(value) != value || value >= float64(^uint(0)>>1) {
			return fmt.Errorf("%s must be a non-negative integer", field.name)
		}
		*field.target = int(value)
	}
	return nil
}

// parseLevels accepts a [[string]] representation — the natural
// JSON form — and rebroadcasts the strings verbatim. Stricter
// validation lives in schema.TitleChunkerParam.Validate.
func parseLevels(in []any) [][]string {
	out := make([][]string, 0, len(in))
	for _, lvl := range in {
		group, ok := lvl.([]any)
		if !ok {
			continue
		}
		row := make([]string, 0, len(group))
		for _, pat := range group {
			if s, ok := pat.(string); ok && s != "" {
				row = append(row, s)
			}
		}
		if len(row) > 0 {
			out = append(out, row)
		}
	}
	return out
}

func defaultsTitle() titleChunkerParam {
	return titleChunkerParam{TitleChunkerParam: schema.TitleChunkerParam{}.Defaults()}
}

// selectLevelGroup returns the regex-list family (rawLevels) with the
// highest heading hit count across the input lines. When allowInlineClauses is
// true, a long Chinese "一、" clause still counts as a heading hit.
func selectLevelGroup(lines []string, rawLevels [][]string, allowInlineClauses bool) []string {
	if len(rawLevels) == 0 {
		return nil
	}
	hits := make([]int, len(rawLevels))
	for i, group := range rawLevels {
		for _, line := range lines {
			if matchRegexLevel(line, group, allowInlineClauses) != 0 {
				hits[i]++
			}
		}
	}
	bestIdx := -1
	best := 0
	for i, h := range hits {
		if h > best {
			best = h
			bestIdx = i
		}
	}
	if bestIdx < 0 {
		return nil
	}
	group := make([]string, 0, len(rawLevels[bestIdx]))
	for _, p := range rawLevels[bestIdx] {
		if p != "" {
			group = append(group, p)
		}
	}
	return group
}

// matchRegexLevel returns the 1-indexed heading level matched by the regex
// family; "" or no-match returns 0 (BODY). When allowInlineClauses is true, a
// long Chinese clause stays a heading: its body is inline and heading content
// is not prepended to descendant chunks.
func matchRegexLevel(text string, group []string, allowInlineClauses bool) int {
	stripped := trim(text)
	if stripped == "" || notHeadingCandidate(stripped, allowInlineClauses) {
		return 0
	}
	for lvl, pattern := range group {
		re := compileLevelPattern(pattern)
		if re != nil && re.MatchString(stripped) {
			return lvl + 1
		}
	}
	return 0
}

// inlineChineseClause matches a Chinese enumeration marker that introduces a
// clause whose body starts on the same line.
var inlineChineseClause = regexp.MustCompile(`^[零一二三四五六七八九十百]+、`)

// notBulletPatterns flags a line that looks like a numbered/bulleted list
// item rather than a section heading, so it must not be promoted to a title
// level by the regex families.
var notBulletPatterns = []*regexp.Regexp{
	regexp.MustCompile(`^0`),
	regexp.MustCompile(`^[0-9]+ +[0-9~个只-]`),
	regexp.MustCompile(`^[0-9]+\.{2,}`),
	regexp.MustCompile(`^[0-9]+(\.[0-9]+){2,}[的中]`),
}

// notBullet reports whether a line looks like a numbered/bulleted list entry
// rather than a genuine section heading.
func notBullet(s string) bool {
	for _, re := range notBulletPatterns {
		if re.MatchString(s) {
			return true
		}
	}
	return false
}

// notHeadingCandidate reports whether a line matched by a level pattern must
// still not be promoted to a heading. When allowInlineClauses is true, an
// inline Chinese clause stays a heading candidate because its body is inline
// and heading content is not prepended to descendant chunks.
func notHeadingCandidate(s string, allowInlineClauses bool) bool {
	if notBullet(s) {
		return true
	}
	if allowInlineClauses && inlineChineseClause.MatchString(s) {
		return false
	}
	return headingTooLong(s) || hasBodySentencePunct(s)
}

// isLongMixedHanLine reports whether s contains Han characters and at least 32
// non-whitespace runes. Mixed CJK/ASCII prose often contains spaces around
// acronyms or numbers, which bypasses the space-free rune guard while still
// having far fewer than 12 whitespace-delimited fields.
func isLongMixedHanLine(s string) bool {
	hasHan := false
	nonSpace := 0
	for _, r := range s {
		if unicode.IsSpace(r) {
			continue
		}
		nonSpace++
		if unicode.Is(unicode.Han, r) {
			hasHan = true
		}
	}
	return hasHan && nonSpace >= 32
}

// hasBodySentencePunct reports whether a regex-matched candidate reads as a
// declarative or multi-sentence body line rather than a heading. Chinese
// periods and semicolons mark prose sentences; question and exclamation marks
// are allowed at the end of a short heading and rejected when further sentence
// text follows them.
func hasBodySentencePunct(s string) bool {
	if strings.HasPrefix(s, "#") || notTitleException.MatchString(s) {
		return false
	}
	rest := strings.TrimSpace(numberedMarkerRe.ReplaceAllString(s, ""))
	if strings.ContainsAny(rest, "。；") {
		return true
	}
	seenTermPunct := false
	for _, r := range rest {
		if !seenTermPunct {
			if r == '！' || r == '？' || r == '!' || r == '?' {
				seenTermPunct = true
			}
			continue
		}
		if !unicode.IsSpace(r) && !strings.ContainsRune(`!?！？"'”’）)]】》」』`, r) {
			return true
		}
	}
	return false
}

// numberedMarkerRe matches a numbering prefix followed by whitespace: "(1) ",
// "（一）", "1. ", "一、", "第三章 ". The whitespace after such a marker is
// structural, not word separation, so headingTooLong must look past it.
var numberedMarkerRe = regexp.MustCompile(`^(?:[\(（][0-9零一二三四五六七八九十百]{1,3}[\)）]|[0-9]{1,3}[\.、．\)）]|[零一二三四五六七八九十百]{1,4}[、.．]|第[零一二三四五六七八九十百0-9]+[章节])[ \t\x{3000}]+`)

// headingTooLong reports whether a line is too long to be a heading. A numbered
// body paragraph that happens to start like a heading — "(1)社区口腔健康教育：
// 是在社区范围内…" of ~300 runes — is not a heading: with
// include_heading_content its text would be prepended to every chunk below it.
// Only notTitle's length test applies here. Its punctuation test is
// skipped because numbering families legitimately match headings carrying a
// comma or colon ("Chapter 3: Methods, Results and Evaluation"), and an
// explicit Markdown ATX marker is structural at any length.
func headingTooLong(s string) bool {
	if strings.HasPrefix(s, "#") || notTitleException.MatchString(s) {
		return false
	}
	if len(strings.Fields(s)) > 12 {
		return true
	}
	if !strings.Contains(s, " ") && utf8.RuneCountInString(s) >= 32 {
		return true
	}
	// The marker delimiter is often the only space on a numbered CJK paragraph,
	// which hid it from the rune cap above. Measure the text after the marker;
	// a pure multi-word Latin heading keeps its spaces and stays a heading,
	// while a long mixed CJK/ASCII paragraph with spaces around acronyms is
	// still rejected.
	rest := numberedMarkerRe.ReplaceAllString(s, "")
	if !strings.Contains(rest, " ") && !strings.Contains(rest, "\u3000") && utf8.RuneCountInString(rest) >= 32 {
		return true
	}
	return isLongMixedHanLine(rest)
}

// notTitlePatterns holds the matchers that decide whether a line is body
// text rather than a heading:
//   - notTitleException: `第...条` is always a title (never "not a title").
//   - notTitlePunct: a body line typically carries one of these punctuation
//     marks, so their presence flags the line as body text.
var (
	notTitleException = regexp.MustCompile(`^第[零一二三四五六七八九十百0-9]+条`)
	notTitlePunct     = regexp.MustCompile(`[,;，。；！!]`)
	layoutHeadingRe   = regexp.MustCompile(`(?i)(section|title|head)`)
	bulletLayoutRe    = regexp.MustCompile(`(?i)(title|head)`)
	numericOnly       = regexp.MustCompile(`^[0-9]+$`)
)

// notTitle reports whether a line looks like body text rather than a section
// heading, so layout-based heading detection must skip it.
func notTitle(s string) bool {
	if notTitleException.MatchString(s) {
		return false
	}
	if len(strings.Fields(s)) > 12 || (!strings.Contains(s, " ") && utf8.RuneCountInString(s) >= 32) {
		return true
	}
	return notTitlePunct.MatchString(s)
}

// beforeAt mirrors `text.split("@")[0]` (used by
// match_layout_level / not_title): the part of the line before the first
// "@" separator, whitespace-trimmed.
func beforeAt(s string) string {
	if i := strings.Index(s, "@"); i >= 0 {
		return strings.TrimSpace(s[:i])
	}
	return strings.TrimSpace(s)
}

// matchLayoutLevel promotes a record to fallback_level when its layout field
// flags it as a section/title/head and the text is title-like (not not_title);
// otherwise it stays BODY_LEVEL. fallback_level is len(level_group) + 1.
func matchLayoutLevel(text, layout string, fallbackLevel int) int {
	if layoutHeadingRe.MatchString(layout) && !notTitle(beforeAt(text)) {
		return fallbackLevel
	}
	return bodyLevel
}

// resolveTitleLevels is the "frequency" branch of level detection over the
// full record stream. The outline branch is handled by resolveOutlineLevels
// and tried first in newLevelContext.
//
// For each record:
//   - a non-text record is pinned to BODY_LEVEL directly ( skips
//     regex/layout detection for doc_type_kwd != "text");
//   - a text record first tries the selected regex group (match_regex_level);
//     on no match it falls back to match_layout_level (layout hint), else
//     BODY_LEVEL.
//
// isColonTitle reports whether a line is a colon-title: it returns true
// when a line ends with colon, has sentence-ending punctuation before
// the colon, and the text between them is at least 32 runes long.
func isColonTitle(s string) bool {
	if s == "" {
		return false
	}
	if !strings.HasSuffix(s, ":") && !strings.HasSuffix(s, "：") {
		return false
	}
	body := strings.TrimSuffix(s, ":")
	body = strings.TrimSuffix(body, "：")
	if body == s {
		return false
	}
	lastPunct := strings.LastIndexAny(body, "。？！!?;；.")
	if lastPunct < 0 {
		return false
	}
	// Use rune-aware slicing: body[lastPunct+1] would be wrong for CJK
	// punctuation (e.g. "。" is 3 bytes in UTF-8). Decode the rune at
	// lastPunct to get the correct byte width and skip the full rune.
	_, runeLen := utf8.DecodeRuneInString(body[lastPunct:])
	between := strings.TrimSpace(body[lastPunct+runeLen:])
	return utf8.RuneCountInString(between) >= 32
}

func resolveTitleLevels(records []lineRecord, p *titleChunkerParam) []int {
	lines := make([]string, len(records))
	for i, r := range records {
		lines[i] = r.text
	}
	allowInlineClauses := !p.IncludeHeadingContent
	group := selectLevelGroup(lines, p.Levels, allowInlineClauses)
	fallbackLevel := len(group) + 1
	out := make([]int, len(records))
	for i, rec := range records {
		if !rec.isText() {
			out[i] = bodyLevel
			continue
		}
		// tree_merge short/numeric line filter
		// sections = [s for s in sections if len(s.split("@")[0].strip()) > 1
		//             and not re.match(r"[0-9]+$", s.split("@")[0].strip())]
		if text := beforeAt(rec.text); utf8.RuneCountInString(text) <= 1 || numericOnly.MatchString(text) {
			out[i] = bodyLevel
			continue
		}
		if lvl := matchRegexLevel(rec.text, group, allowInlineClauses); lvl != 0 {
			out[i] = lvl
			continue
		}
		// Only the asserted "heading" marker bypasses the notTitle guard;
		// model heuristics use "title" and go through matchLayoutLevel below.
		if isHeadingLayout(rec.layout) {
			out[i] = fallbackLevel
			continue
		}
		// make_colon_as_title: promote lines ending with colon
		// that have sentence-ending punctuation before it and at least
		// 32 chars between the punctuation and the colon.
		if text := beforeAt(rec.text); isColonTitle(text) {
			out[i] = fallbackLevel
			continue
		}
		out[i] = matchLayoutLevel(rec.text, rec.layout, fallbackLevel)
	}

	// Fallback 4: bullet-pattern detection (Chunker-1.7).
	// When frequency-based detection assigns bodyLevel to every record
	// (no regex matched a single line), use BULLET_PATTERN
	// heuristic ( bullets_category +
	// title_frequency) to recover structure from numbered/bulleted
	// list entries. This only fires when user levels are empty or
	// matched nothing — never overrides an existing level assignment.
	if len(group) == 0 || allBodyLevel(out) {
		if bull := bulletsCategory(records); bull >= 0 {
			bulletsSize := len(bulletPatterns[bull])
			for i, rec := range records {
				if out[i] != bodyLevel || !rec.isText() {
					continue
				}
				trimmed := strings.TrimSpace(rec.text)
				matched := false
				for j, pat := range bulletPatterns[bull] {
					if pat.MatchString(trimmed) && !notHeadingCandidate(trimmed, allowInlineClauses) {
						out[i] = j + 1
						matched = true
						break
					}
				}
				if matched {
					continue
				}
				// layout-title fallback: bulletsSize + 1 (mirrors
				// len(BULLET_PATTERN[bull]) + 1)
				if bulletLayoutRe.MatchString(rec.layout) && !notTitle(beforeAt(rec.text)) {
					out[i] = bulletsSize + 1
				}
			}
		}
	}
	return out
}

// allBodyLevel returns true when every level equals the bodyLevel
// sentinel. Used by the bullet fallback guard to detect the "no
// structure found" state where BULLET_PATTERN should kick in.
func allBodyLevel(levels []int) bool {
	for _, l := range levels {
		if l < bodyLevel {
			return false
		}
	}
	return true
}

// bulletPatterns mirrors BULLET_PATTERN.
// Group 4 (markdown headings) is omitted — DSL levels cover that case.
// Each group is depth-ordered: index 0 is the topmost level.
var bulletPatterns = [][]*regexp.Regexp{
	// Group 0 — Chinese legal (编/章/节/条)
	{
		regexp.MustCompile(`^第[零一二三四五六七八九十百0-9]+(分?编|部分)`),
		regexp.MustCompile(`^第[零一二三四五六七八九十百0-9]+章`),
		regexp.MustCompile(`^第[零一二三四五六七八九十百0-9]+节`),
		regexp.MustCompile(`^第[零一二三四五六七八九十百0-9]+条`),
		regexp.MustCompile(`^[\(（][零一二三四五六七八九十百]+[\)）]`),
	},
	// Group 1 — Numbering (1., 1.1, 1.1.1)
	{
		regexp.MustCompile(`^第[0-9]+章`),
		regexp.MustCompile(`^第[0-9]+节`),
		regexp.MustCompile(`^[0-9]{0,2}[\. 、]`),
		regexp.MustCompile(`^[0-9]{0,2}\.[0-9]{0,2}[^a-zA-Z/%~-]`),
		regexp.MustCompile(`^[0-9]{0,2}\.[0-9]{0,2}\.[0-9]{0,2}`),
		regexp.MustCompile(`^[0-9]{0,2}\.[0-9]{0,2}\.[0-9]{0,2}\.[0-9]{0,2}`),
	},
	// Group 2 — Chinese numbering (一、, (一))
	{
		regexp.MustCompile(`^第[零一二三四五六七八九十百0-9]+章`),
		regexp.MustCompile(`^第[零一二三四五六七八九十百0-9]+节`),
		regexp.MustCompile(`^[零一二三四五六七八九十百]+[ 、]`),
		regexp.MustCompile(`^[\(（][零一二三四五六七八九十百]+[\)）]`),
		regexp.MustCompile(`^[\(（][0-9]{0,2}[\)）]`),
	},
	// Group 3 — English legal
	{
		regexp.MustCompile(`^PART (ONE|TWO|THREE|FOUR|FIVE|SIX|SEVEN|EIGHT|NINE|TEN)`),
		regexp.MustCompile(`^Chapter (I+V?|VI*|XI|IX|X)`),
		regexp.MustCompile(`^Section [0-9]+`),
		regexp.MustCompile(`^Article [0-9]+`),
	},
}

// bulletsCategory mirrors the upstream bullets_category over bulletPatterns.
// Counts hits per bullet-pattern group across all text records,
// excluding not-bullet lines. Returns the group index with the highest
// hit count, or -1 if no group matched any line.
func bulletsCategory(records []lineRecord) int {
	hits := make([]int, len(bulletPatterns))
	for grpIdx, group := range bulletPatterns {
		for _, rec := range records {
			if !rec.isText() {
				continue
			}
			txt := strings.TrimSpace(rec.text)
			for _, pat := range group {
				if pat.MatchString(txt) && !notBullet(txt) {
					hits[grpIdx]++
					break
				}
			}
		}
	}
	best, bestHits := -1, 0
	for i, h := range hits {
		if h > bestHits {
			bestHits = h
			best = i
		}
	}
	return best
}

// outlineEntry is one PDF bookmark/heading from the parser-supplied
// outline, mirroring extract_pdf_outlines' (text, level, page)
// tuple. The page is unused by title detection.
type outlineEntry struct {
	title string
	level int
}

// outlineSimilarity returns the Jaccard overlap of character bigrams between
// two strings. It is rune-based so it matches code-point indexing (str[i] is a
// Unicode character, not a byte). The right-hand bigram set is capped at
// min(len(left), len(right)-1) runes.
func outlineSimilarity(left, right string) float64 {
	if trimmedLeft := strings.TrimSpace(left); trimmedLeft != "" && trimmedLeft == strings.TrimSpace(right) {
		return 1
	}
	lr := []rune(left)
	rr := []rune(right)
	leftPairs := make(map[string]struct{}, max(0, len(lr)-1))
	for i := 0; i+1 < len(lr); i++ {
		leftPairs[string(lr[i])+string(lr[i+1])] = struct{}{}
	}
	n := len(lr)
	if m := len(rr) - 1; m < n {
		n = m
	}
	if n < 0 {
		n = 0
	}
	rightPairs := make(map[string]struct{}, n)
	for i := 0; i < n; i++ {
		rightPairs[string(rr[i])+string(rr[i+1])] = struct{}{}
	}
	denom := len(leftPairs)
	if len(rightPairs) > denom {
		denom = len(rightPairs)
	}
	if denom == 0 {
		return 0
	}
	inter := 0
	for k := range leftPairs {
		if _, ok := rightPairs[k]; ok {
			inter++
		}
	}
	return float64(inter) / float64(denom)
}

// resolveOutlineLevels matches each text record against the outline by
// character-bigram similarity (>0.8 assigns level+1); unmatched records stay
// BODY_LEVEL. It returns ok=false when there is no outline, or when the
// outline is too sparse relative to the record count
// (len(outlines)/len(records) <= 0.03), in which case the caller falls back
// to frequency-based detection. mostLevel is max(1, max_outline_level).
func resolveOutlineLevels(records []lineRecord, outline []outlineEntry) (levels []int, mostLevel int, ok bool) {
	return resolveOutlineLevelsWithMode(records, outline, false)
}

// resolveOutlineLevelsWithMode resolves heading levels from a document outline.
// When structuredOutline is true (DOC/DOCX parsers that guarantee complete
// layout="heading" markers in document order), only asserted heading records
// match outline entries, multi-level outlines bypass the 3% sparsity guard,
// and matching prefers unused exact titles in document order before fuzzy
// similarity so similar or repeated Word headings retain their native levels.
func resolveOutlineLevelsWithMode(records []lineRecord, outline []outlineEntry, structuredOutline bool) (levels []int, mostLevel int, ok bool) {
	if len(outline) == 0 || len(records) == 0 {
		return nil, 0, false
	}
	hasStructuredHeadings := false
	if structuredOutline {
		for _, rec := range records {
			if rec.isText() && isHeadingLayout(rec.layout) {
				hasStructuredHeadings = true
				break
			}
		}
	}
	distinctLevels := make(map[int]struct{}, len(outline))
	for _, o := range outline {
		distinctLevels[o.level] = struct{}{}
	}
	// A parser that emits complete heading layout markers alongside a
	// multi-level document outline (such as DOCX/DOC Word Heading styles)
	// carries authoritative hierarchy even on long documents where headings
	// represent fewer than 3% of paragraphs.
	structuredMultiLevel := hasStructuredHeadings && len(distinctLevels) >= 2
	if float64(len(outline))/float64(len(records)) <= 0.03 && !structuredMultiLevel {
		return nil, 0, false
	}
	maxLevel := 0
	for _, o := range outline {
		if o.level > maxLevel {
			maxLevel = o.level
		}
	}
	fallbackHeadingLevel := max(1, maxLevel+1)
	levels = make([]int, len(records))
	matchedCount := 0
	var used []bool
	if hasStructuredHeadings {
		used = make([]bool, len(outline))
	}
	cursor := 0
	for i, rec := range records {
		if !rec.isText() {
			levels[i] = bodyLevel
			continue
		}
		if hasStructuredHeadings && !isHeadingLayout(rec.layout) {
			levels[i] = bodyLevel
			continue
		}
		matched := 0
		if hasStructuredHeadings {
			if lvl, idx, found := matchStructuredOutline(rec.text, outline, used, cursor); found {
				matched = lvl
				if !used[idx] {
					used[idx] = true
					cursor = idx + 1
				}
			}
		} else {
			for _, o := range outline {
				if outlineSimilarity(o.title, rec.text) > 0.8 {
					matched = o.level + 1
					break
				}
			}
		}
		if matched == 0 {
			if hasStructuredHeadings {
				levels[i] = fallbackHeadingLevel
			} else {
				levels[i] = bodyLevel
			}
		} else {
			levels[i] = matched
			matchedCount++
		}
	}
	if hasStructuredHeadings && matchedCount == 0 {
		return nil, 0, false
	}
	if hasStructuredHeadings {
		return levels, fallbackHeadingLevel, true
	}
	return levels, max(1, maxLevel), true
}

// matchStructuredOutline resolves a structured Word heading against outline
// entries in document order, preferring unused exact matches over fuzzy
// candidates so similar or repeated titles preserve their native levels.
func matchStructuredOutline(text string, outline []outlineEntry, used []bool, cursor int) (level int, idx int, ok bool) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return 0, -1, false
	}
	for i := cursor; i < len(outline); i++ {
		if !used[i] && strings.TrimSpace(outline[i].title) == trimmed {
			return outline[i].level + 1, i, true
		}
	}
	for i := 0; i < cursor && i < len(outline); i++ {
		if !used[i] && strings.TrimSpace(outline[i].title) == trimmed {
			return outline[i].level + 1, i, true
		}
	}
	bestIdx := -1
	bestSim := 0.8
	for off := 0; off < len(outline); off++ {
		i := (cursor + off) % len(outline)
		if used[i] {
			continue
		}
		if sim := outlineSimilarity(outline[i].title, text); sim > bestSim {
			bestSim = sim
			bestIdx = i
		}
	}
	if bestIdx >= 0 {
		return outline[bestIdx].level + 1, bestIdx, true
	}
	for i, o := range outline {
		if strings.TrimSpace(o.title) == trimmed {
			return o.level + 1, i, true
		}
	}
	bestIdx = -1
	bestSim = 0.8
	for i, o := range outline {
		if sim := outlineSimilarity(o.title, text); sim > bestSim {
			bestSim = sim
			bestIdx = i
		}
	}
	if bestIdx >= 0 {
		return outline[bestIdx].level + 1, bestIdx, true
	}
	return 0, -1, false
}

// isWordOutlineSource reports whether upstream file metadata was produced by
// the DOC or DOCX parser, which emits complete layout="heading" markers in
// document order alongside file.outline.
func isWordOutlineSource(upstream schema.ChunkerFromUpstream) bool {
	if upstream.File == nil || len(upstream.File.Extra) == 0 {
		return false
	}
	raw, ok := upstream.File.Extra["format"]
	if !ok || len(raw) == 0 {
		return false
	}
	var format string
	if err := json.Unmarshal(raw, &format); err != nil {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "doc", "docx":
		return true
	default:
		return false
	}
}

// outlineFromUpstream reads the parser-supplied PDF outline from the decoded
// upstream file metadata (file.outline, written by the ingestion PDF parser's
// outlinesToFileMeta and kept verbatim in ChunkerFileMeta.Extra) and normalizes
// it into the chunker's outlineEntry shape. Returns nil when no outline is
// present, so callers fall back to frequency-based title detection. Numbers
// are coerced from int/float64 because the runtime may hand the chunker a
// JSON-decoded payload.
func outlineFromUpstream(upstream schema.ChunkerFromUpstream) []outlineEntry {
	if upstream.File == nil {
		return nil
	}
	raw, ok := upstream.File.Extra["outline"]
	if !ok || len(raw) == 0 {
		return nil
	}
	var items []map[string]any
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil
	}
	out := make([]outlineEntry, 0, len(items))
	for _, m := range items {
		title, _ := m["title"].(string)
		if title == "" {
			continue
		}
		out = append(out, outlineEntry{title: title, level: anyToInt(m["level"])})
	}
	return out
}

func anyToInt(v any) int {
	n, _ := common.ToIntNum(v)
	return n
}

// bodyLevel is the sentinel uses for non-heading lines. We use
// the same large int (sys.maxsize - 1) for parity. Practically this
// just needs to be "larger than any realistic heading level"; tests
// only check relative ordering.
const bodyLevel = 1<<31 - 1

// lineRecord is the internal common shape — same fields as
// extract_line_records yields. Used by Group/Hierarchy
// chunk-builders.
type lineRecord struct {
	text          string
	docType       string
	imgID         *string
	image         string
	mediaRef      *entity.MediaRef
	extra         map[string]json.RawMessage
	layout        string
	pdfPositions  json.RawMessage
	positions     json.RawMessage
	preserveOrder bool
	sheet         string
	sheetIndex    *int
	figures       []schema.ChunkFigure
	contextAbove  string
	contextBelow  string
}

func (r lineRecord) textOrEmpty() string { return r.text }
func (r lineRecord) isText() bool        { return r.docType == "text" }

// trim mirrors str.strip(): remove leading/trailing Unicode
// whitespace. Used for emptiness checks and regex matching so the Go
// port matches `text.strip()` exactly
func trim(s string) string {
	return strings.TrimSpace(s)
}

// pythonRepetitionRe rewrites `{,n}` repetition to RE2's `{0,n}`
// re reads `{,2}` as "zero to two"; RE2 reads the braces literally
// so a pattern copied from a config compiled but never matched. The
// Book, Paper, Laws and Manual templates all ship `[\(（][0-9]{,2}[\)）]`,
// whose `(1)` level was silently dead.
var pythonRepetitionRe = regexp.MustCompile(`\{,(\d+)\}`)

// compileLevelPattern returns a compiled regex for `pattern`. Returns
// nil on empty/error to skip the entry — same effect as a regex
// mismatch in (the row falls through to body)
//
// match_regex_level / select_level_group use `re.match`, which
// anchors at the START of the string (not the end). We mirror that by
// prepending `^` (unless the caller already anchored) so Go's
// MatchString behaves exactly like re.match.
func compileLevelPattern(pattern string) *regexp.Regexp {
	if pattern == "" {
		return nil
	}
	pattern = pythonRepetitionRe.ReplaceAllString(pattern, "{0,$1}")
	anchored := pattern
	if !strings.HasPrefix(pattern, "^") {
		anchored = "^(?:" + pattern + ")"
	}
	re, err := regexp.Compile(anchored)
	if err != nil {
		return nil
	}
	return re
}

// LevelContext groups the level-detection artefacts (per-line levels
// + the most-common heading level) so the strategy implementations
// don't recompute.
type LevelContext struct {
	levels    []int
	mostLevel int
}

// newLevelContext resolves per-line heading levels, mirroring
// resolve_title_levels: try the PDF outline branch first (when an outline is
// supplied and dense enough), otherwise fall back to frequency detection.
func newLevelContext(records []lineRecord, outline []outlineEntry, p *titleChunkerParam) LevelContext {
	return newLevelContextWithOutlineMode(records, outline, false, p)
}

func newLevelContextForUpstream(records []lineRecord, upstream schema.ChunkerFromUpstream, p *titleChunkerParam) LevelContext {
	return newLevelContextWithOutlineMode(records, outlineFromUpstream(upstream), isWordOutlineSource(upstream), p)
}

func newLevelContextWithOutlineMode(records []lineRecord, outline []outlineEntry, structuredOutline bool, p *titleChunkerParam) LevelContext {
	if levels, mostLevel, ok := resolveOutlineLevelsWithMode(records, outline, structuredOutline); ok {
		return LevelContext{levels: levels, mostLevel: mostLevel}
	}
	levels := resolveTitleLevels(records, p)
	// most_level is the most-frequent non-body heading level. It is
	// computed by counting heading levels in input order so ties resolve
	// to the first-encountered level.
	counts := make(map[int]int)
	for _, lvl := range levels {
		if lvl < bodyLevel {
			counts[lvl]++
		}
	}
	most := 0
	best := 0
	for _, lvl := range levels {
		if c := counts[lvl]; c > best {
			best = c
			most = lvl
		}
	}
	return LevelContext{levels: levels, mostLevel: most}
}

func (lc LevelContext) Levels() []int {
	out := make([]int, len(lc.levels))
	copy(out, lc.levels)
	return out
}

// ---------------------------------------------------------------------------
// Component implementations
// ---------------------------------------------------------------------------

// TitleChunkerComponent dispatches based on `param.method`. Heading
// detection is shared (resolveTitleLevels); the actual chunk-build
// logic lives in group.go / hierarchy.go.
type TitleChunkerComponent struct {
	name  string
	param titleChunkerParam
}

// NewTitleChunker constructs a TitleChunker from the DSL param map.
// Errors here surface as canvas compile failures.
func NewTitleChunker(params map[string]any) (runtime.Component, error) {
	p := defaultsTitle()
	p.Method = "group" // default to group
	if err := p.Update(params); err != nil {
		return nil, fmt.Errorf("TitleChunker: %w", err)
	}
	if err := p.TitleChunkerParam.Validate(); err != nil {
		return nil, fmt.Errorf("TitleChunker: %w", err)
	}
	return &TitleChunkerComponent{
		name:  ComponentNameTitleChunker,
		param: p,
	}, nil
}

// Inputs is exposed so callers can introspect.
func (c *TitleChunkerComponent) Inputs() map[string]string { return ChunkerInputs }

// Outputs is exposed so callers can introspect.
func (c *TitleChunkerComponent) Outputs() map[string]string { return ChunkerOutputs }

// Invoke delegates to the chosen strategy (group or hierarchy).
func (c *TitleChunkerComponent) Invoke(ctx context.Context, db *gorm.DB, inputs map[string]any) (map[string]any, error) {
	if inputs == nil {
		inputs = map[string]any{}
	}
	// `name` is read from the workflow-wide Globals bag (seeded at
	// pipeline start, published by the File component), not from the
	// upstream output map.
	name := globals.GlobalOrInput(ctx, inputs, "name", "")
	if name == "" {
		return map[string]any{
			"chunks": []map[string]any{},
			"_ERROR": "TitleChunker: missing required upstream field \"name\"",
		}, nil
	}
	switch c.param.Method {
	case "hierarchy":
		return invokeHierarchy(ctx, db, withName(inputs, name), &c.param)
	case "group":
		return invokeGroup(ctx, db, withName(inputs, name), &c.param)
	default:
		return map[string]any{
			"chunks": []map[string]any{},
			"_ERROR": fmt.Sprintf("TitleChunker: unsupported method %q", c.param.Method),
		}, nil
	}
}

// init registers TitleChunker under CategoryIngestion.
func init() {
	MustRegisterChunker(ComponentNameTitleChunker)
}

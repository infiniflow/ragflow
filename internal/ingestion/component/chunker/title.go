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

// TitleChunker resolves heading levels from document outlines or configured
// regex families, then dispatches to group or hierarchy chunking.
package chunker

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"ragflow/internal/agent/runtime"
	"ragflow/internal/common"
	"ragflow/internal/entity"
	"ragflow/internal/ingestion/component/globals"
	"ragflow/internal/ingestion/component/schema"
	"ragflow/internal/parser/chunk"

	"gorm.io/gorm"
)

type titleChunkerParam struct {
	schema.TitleChunkerParam
}

// Update applies title/manual heading settings and independent media windows.
func (p *titleChunkerParam) Update(conf map[string]any) error {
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

// Select the family that explains the most explicit headings, then the most
// supported boundaries. Equal scores keep configuration order.
func selectHeadingLevels(records []lineRecord, groups [][]*regexp.Regexp, fallbackLevels []int) (levels []int, depth int) {
	bestExplicit, bestTotal := 0, 0
	for _, group := range groups {
		matches, explicit, total := matchHeadingGroup(records, group, fallbackLevels)
		if explicit > bestExplicit || (explicit == bestExplicit && total > bestTotal) {
			levels, depth = matches, len(group)
			bestExplicit, bestTotal = explicit, total
		}
	}
	return levels, depth
}

type headingMatch struct {
	level  int
	marker string
}

// matchHeadingGroup matches the rule before applying the prose heuristic.
// A parser-asserted heading keeps the level of the expression it matched.
func matchHeadingGroup(records []lineRecord, group []*regexp.Regexp, fallbackLevels []int) ([]int, int, int) {
	matches := make([]headingMatch, len(records))
	levels := make([]int, len(records))
	needsContext := make([]bool, len(group))
	explicit := 0
	for i, rec := range records {
		if !rec.canBeHeading() {
			continue
		}
		// An unmatched layout heading bounds sibling runs in the built-in
		// rules, but does not count as a hit for any numbering family.
		if fallbackLevels != nil && fallbackLevels[i] != bodyLevel {
			matches[i].level = fallbackLevels[i]
		}
		text := trim(rec.text)
		asserted := isHeadingLayout(rec.layout)
		if !asserted && notBullet(text) {
			continue
		}
		for j, re := range group {
			if re == nil {
				continue
			}
			span := re.FindStringIndex(text)
			if span == nil {
				continue
			}
			level := j + 1
			if asserted || !headingTooLong(text) {
				levels[i] = level
				if asserted || markdownHeading.MatchString(text) {
					explicit++
				}
			} else if rec.layout == "list" {
				// A parser-identified list item needs more than its neighbours
				// to establish a section boundary.
				break
			} else {
				needsContext[j] = true
			}
			matches[i] = headingMatch{level: level, marker: text[span[0]:span[1]]}
			break
		}
	}
	for j, needed := range needsContext {
		if needed {
			confirmSiblingHeadings(records, matches, levels, j+1)
		}
	}
	hits := 0
	for _, level := range levels {
		if level != 0 {
			hits++
		}
	}
	return levels, explicit, hits
}

// A long line may introduce a section when the same rule identifies siblings
// under one parent. An immediately following body line or subheading supplies
// evidence of section content. In a numbered series, inline-only members can
// also sit between two siblings with content.
func confirmSiblingHeadings(records []lineRecord, matches []headingMatch, levels []int, level int) {
	var siblings []int
	previous := -1
	firstContent, lastContent := -1, -1
	hasHeading := false
	crossedLayoutHeading := false
	hasContent := func(i int) bool {
		next := i + 1
		return next < len(records) && records[next].isText() && trim(records[next].text) != "" &&
			(matches[next].level == 0 || matches[next].level > level)
	}
	flush := func() {
		if len(siblings) >= 2 && hasHeading && firstContent >= 0 {
			numbered := numberedHeadingPrefix.MatchString(matches[siblings[0]].marker)
			for _, idx := range siblings[firstContent : lastContent+1] {
				if numbered || hasContent(idx) {
					levels[idx] = level
				}
			}
		}
		siblings = siblings[:0]
		previous = -1
		firstContent, lastContent = -1, -1
		hasHeading = false
		crossedLayoutHeading = false
	}
	for i, match := range matches {
		if !records[i].isText() || (match.level > 0 && match.level < level) {
			flush()
			continue
		}
		if match.level != level {
			if match.level == 0 && isHeadingLayout(records[i].layout) && records[i].canBeHeading() {
				// An unnumbered subheading can sit between numbered sections.
				// Only carry numbering across it when both sides have heading evidence.
				if !hasHeading {
					flush()
				}
				crossedLayoutHeading = hasHeading
			}
			continue
		}
		matches[i].marker = completeHeadingMarker(trim(records[i].text), match.marker)
		if previous >= 0 && !siblingMarkers(matches[previous].marker, matches[i].marker) {
			flush()
		}
		previous = i
		content := hasContent(i)
		headingEvidence := levels[i] == level || (content && (!endsInStatement(records[i].text) || levels[i+1] > level))
		if crossedLayoutHeading && !headingEvidence {
			continue
		}
		crossedLayoutHeading = false
		if content {
			lastContent = len(siblings)
			if firstContent < 0 {
				firstContent = lastContent
			}
		}
		hasHeading = hasHeading || headingEvidence
		siblings = append(siblings, i)
	}
	flush()
}

// Only the leading ordinal belongs to the marker. Digits in the heading
// text, such as product versions, are outside this expression.
const headingOrdinalPattern = `((?:[\p{L}]+[-_\t\p{Zs}]+|[A-Za-z]+)?[(（\[]?(?:[0-9]+[.．])*)(?:([0-9]+)|([零〇一二两三四五六七八九十百千]+))`
const headingDelimiterPattern = `[.．、:：)）\]]|[\t\p{Zs}]|$`

var (
	numberedHeadingPrefix = regexp.MustCompile(`^` + headingOrdinalPattern + `(` + headingDelimiterPattern + `)`)
	leadingOrdinal        = regexp.MustCompile(`^(` + headingOrdinalPattern + `)(?:` + headingDelimiterPattern + `|\p{Han})`)
)

// A broad rule can stop at "1." in both "1.1 Overview" and "1.2采购".
// Keep literal labels and complete markers, including their chosen delimiters.
func completeHeadingMarker(text, marker string) string {
	if len(marker) >= len(text) || !numberedHeadingPrefix.MatchString(marker) {
		return marker
	}
	match := leadingOrdinal.FindStringSubmatch(text)
	if match != nil && len(match[1]) > len(marker) && strings.HasPrefix(match[1], marker) {
		return match[1]
	}
	return marker
}

// Siblings advance one ordinal with the same prefix and delimiter, e.g.
// 2.9 → 2.10 or （九） → （十）.
func siblingMarkers(previous, next string) bool {
	if previous == "" || next == "" {
		return false
	}
	a := numberedHeadingPrefix.FindStringSubmatch(previous)
	b := numberedHeadingPrefix.FindStringSubmatch(next)
	if a == nil || b == nil {
		// A repeated literal such as "Note:" can label sections with
		// their own content. Repeated chapter references cannot.
		if previous != next || sectionLabel.MatchString(previous) {
			return false
		}
		return strings.ContainsFunc(previous, unicode.IsLetter) && !strings.ContainsFunc(previous, unicode.IsDigit)
	}
	if a[1] != b[1] || a[4] != b[4] {
		return false
	}
	if a[3] != "" && b[3] != "" {
		left, right := chineseOrdinal(a[3]), chineseOrdinal(b[3])
		return left > 0 && right-1 == left
	}
	left, errLeft := strconv.Atoi(a[2])
	right, errRight := strconv.Atoi(b[2])
	return errLeft == nil && errRight == nil && right-1 == left
}

var chineseNumerals = map[rune]int{
	'零': 0, '〇': 0, '一': 1, '二': 2, '两': 2, '三': 3, '四': 4, '五': 5, '六': 6, '七': 7, '八': 8, '九': 9,
	'十': 10, '百': 100, '千': 1000,
}

// chineseOrdinal reads section numbers such as 十一 and 一百零二. The units
// descend from left to right. Zero signals an unusable ordinal.
func chineseOrdinal(s string) int {
	total, digit, lastUnit := 0, -1, 10000
	for _, r := range s {
		value := chineseNumerals[r] // the marker expression bounds the alphabet
		if value < 10 {
			if digit > 0 {
				return 0
			}
			digit = value
			continue
		}
		if digit < 0 && total == 0 && value == 10 {
			digit = 1
		}
		if digit <= 0 || value >= lastUnit {
			return 0
		}
		total += digit * value
		digit, lastUnit = -1, value
	}
	return total + max(0, digit)
}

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

// numberedMarkerRe matches a numbering prefix followed by whitespace: "(1) ",
// "（一）", "1. ", "一、", "第三章 ". The whitespace after such a marker is
// structural, not word separation, so headingTooLong must look past it.
var numberedMarkerRe = regexp.MustCompile(`^(?:[\(（][0-9零一二三四五六七八九十百]{1,3}[\)）]|[0-9]{1,3}[\.、．\)）]|[零一二三四五六七八九十百]{1,4}[、.．]|第[零一二三四五六七八九十百0-9]+[章节])[ \t\x{3000}]+`)

// headingTooLong flags regex matches that need structural evidence before
// they can introduce a section. This keeps isolated numbered prose in its
// parent section. Markdown headings and legal article markers are explicit.
func headingTooLong(s string) bool {
	if strings.HasPrefix(s, "#") || notTitleException.MatchString(s) {
		return false
	}
	if sectionLabel.MatchString(s) && !endsInStatement(s) {
		return false
	}
	if strings.Contains(s, "@@") {
		s = strings.TrimSpace(removeTag(s))
	}
	words := strings.Fields(s)
	if len(words) > 12 {
		return true
	}
	if len(words) == 1 {
		return utf8.RuneCountInString(words[0]) >= 32
	}
	// A space inside a Chinese paragraph should not exempt the entire line.
	if chunk.DetectLanguage(s) == "zh" {
		n := 0
		for _, word := range words {
			n += utf8.RuneCountInString(word)
		}
		return n >= 32
	}
	rest := numberedMarkerRe.ReplaceAllString(s, "")
	return !strings.ContainsFunc(rest, unicode.IsSpace) && utf8.RuneCountInString(rest) >= 32
}

func endsInStatement(text string) bool {
	text = strings.TrimSpace(text)
	if strings.HasSuffix(text, "##") {
		text = strings.TrimSpace(removeTag(text))
	}
	last, _ := utf8.DecodeLastRuneInString(text)
	return strings.ContainsRune(".。;；!！", last)
}

// notTitlePatterns holds the matchers that decide whether a line is body
// text rather than a heading:
//   - notTitleException: `第...条` is always a title (never "not a title").
//   - notTitlePunct: a body line typically carries one of these punctuation
//     marks, so their presence flags the line as body text.
var (
	notTitleException = regexp.MustCompile(`^第[零一二三四五六七八九十百0-9]+条`)
	sectionLabel      = regexp.MustCompile(`(?i)^(?:第[零〇一二三四五六七八九十百千万两0-9]+(?:[章节篇卷]|分?编|部分)|(?:chapter|section|part|article|appendix)[\t\p{Zs}]+(?:[0-9]+(?:[.][0-9]+)*|[ivxlcdm]+)\b)`)
	markdownHeading   = regexp.MustCompile(`^#{1,6}(?:[\t ]|$)`)
	notTitlePunct     = regexp.MustCompile(`[,;，。；！!]`)
	layoutHeadingRe   = regexp.MustCompile(`(?i)(section|title|head)`)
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
	var groups [][]*regexp.Regexp
	for _, patterns := range p.Levels {
		var group []*regexp.Regexp
		for _, pattern := range patterns {
			if pattern != "" {
				group = append(group, compileLevelPattern(pattern))
			}
		}
		groups = append(groups, group)
	}
	levels, depth := selectHeadingLevels(records, groups, nil)

	out := make([]int, len(records))
	for i, rec := range records {
		text := beforeAt(rec.text)
		switch {
		case !rec.canBeHeading():
			out[i] = bodyLevel
		case levels != nil && levels[i] != 0:
			out[i] = levels[i]
		case isHeadingLayout(rec.layout) || (rec.layout != "list" && isColonTitle(text)):
			out[i] = depth + 1
		default:
			out[i] = matchLayoutLevel(rec.text, rec.layout, depth+1)
		}
	}
	if depth == 0 {
		bullets, _ := selectHeadingLevels(records, bulletPatterns, out)
		for i, level := range bullets {
			if level != 0 {
				out[i] = level
			}
		}
	}
	return out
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
	if len(outline) == 0 || len(records) == 0 {
		return nil, 0, false
	}
	if float64(len(outline))/float64(len(records)) <= 0.03 {
		return nil, 0, false
	}
	maxLevel := 0
	for _, o := range outline {
		if o.level > maxLevel {
			maxLevel = o.level
		}
	}
	levels = make([]int, len(records))
	for i, rec := range records {
		if !rec.isText() {
			levels[i] = bodyLevel
			continue
		}
		matched := 0
		for _, o := range outline {
			if outlineSimilarity(o.title, rec.text) > 0.8 {
				matched = o.level + 1
				break
			}
		}
		if matched == 0 {
			levels[i] = bodyLevel
		} else {
			levels[i] = matched
		}
	}
	return levels, max(1, maxLevel), true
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

// lineRecords mirrors extract_line_records' markdown/text/html
// branch. Returns one record per non-empty input line.
func lineRecordsFromText(text string) []lineRecord {
	if text == "" {
		return nil
	}
	out := make([]lineRecord, 0)
	for _, ln := range strings.Split(text, "\n") {
		if trim(ln) == "" {
			continue
		}
		out = append(out, lineRecord{
			text:         ln,
			docType:      "text",
			imgID:        nil,
			layout:       "",
			pdfPositions: nil,
			positions:    nil,
		})
	}
	return out
}

// lineRecord is the internal common shape — same fields as
// extract_line_records yields. Used by Group/Hierarchy
// chunk-builders.
type lineRecord struct {
	text          string
	docType       string
	imgID         *string
	image         string
	mediaRef      *entity.MediaRef
	layout        string
	pdfPositions  json.RawMessage
	positions     json.RawMessage
	preserveOrder bool
	sheet         string
	sheetIndex    *int
	parentMeta    map[string]any
	contextAbove  string
	contextBelow  string
}

func (r lineRecord) textOrEmpty() string { return r.text }
func (r lineRecord) isText() bool        { return r.docType == "text" }

func (r lineRecord) canBeHeading() bool {
	if !r.isText() || r.layout == "code" || r.layout == "quote" {
		return false
	}
	text := beforeAt(r.text)
	return utf8.RuneCountInString(text) > 1 && !numericOnly.MatchString(text)
}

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
	if levels, mostLevel, ok := resolveOutlineLevels(records, outline); ok {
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
			"output_format": "chunks",
			"chunks":        []map[string]any{},
			"_ERROR":        "TitleChunker: missing required upstream field \"name\"",
		}, nil
	}
	switch c.param.Method {
	case "hierarchy":
		return invokeHierarchy(ctx, db, withName(inputs, name), &c.param)
	case "group":
		return invokeGroup(ctx, db, withName(inputs, name), &c.param)
	default:
		return map[string]any{
			"output_format": "chunks",
			"chunks":        []map[string]any{},
			"_ERROR":        fmt.Sprintf("TitleChunker: unsupported method %q", c.param.Method),
		}, nil
	}
}

// init registers TitleChunker under CategoryIngestion.
func init() {
	MustRegisterChunker(ComponentNameTitleChunker)
}

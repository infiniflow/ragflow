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

// memory_query_analysis.go — what the question itself says about time.
//
// A fact's window is only useful if the question has one too: "what happened in
// March" needs the rows of March ranked above the rows of June, and "in 2019"
// needs a range filter, not a keyword. The analysis is deliberately narrow — it
// only accepts what it can read unambiguously. A wrong window is worse than no
// window: it silently excludes the answer, while a missing window only leaves the
// ranking to the other arms.

package service

import (
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// memoryTimeWindow is the period a question names. A window with only From set is
// open-ended in the future, only To set is open-ended in the past.
type memoryTimeWindow struct {
	From    time.Time
	To      time.Time
	HasFrom bool
	HasTo   bool
}

func (w memoryTimeWindow) active() bool { return w.HasFrom || w.HasTo }

// memoryRelativeWindow is the half-open [Start, End) calendar period a relative
// question expression resolves to against an explicit query_date. Unlike the
// question's absolute window it is an eligibility range for the temporal arm:
// rows outside it are dropped before fusion, and a row without a stored
// valid_at cannot match.
type memoryRelativeWindow struct {
	Start time.Time
	End   time.Time
}

func (w memoryRelativeWindow) active() bool {
	return !w.Start.IsZero() && w.End.After(w.Start)
}

// contains reports whether the row's own valid_at falls inside the window.
func (w memoryRelativeWindow) contains(row map[string]interface{}) bool {
	if !w.active() {
		return false
	}
	validAt, ok := memoryParseStoredTime(row["valid_at"])
	if !ok {
		return false
	}
	return !validAt.Before(w.Start) && validAt.Before(w.End)
}

// tightness scores how well a row's validity window fits the question's window:
// a row inside the period is favoured, a row outside it is mildly penalised. The
// penalty is never zero, because the question's window may be inferred and a
// genuinely relevant row must still be able to win.
func (w memoryTimeWindow) tightness(row map[string]interface{}) float64 {
	if !w.active() {
		return 1
	}
	rowFrom, ok := memoryRowAnchor(row)
	if !ok {
		return 1
	}
	rowTo := rowFrom
	if end, ok := memoryRowEnd(row); ok && end.After(rowFrom) {
		rowTo = end
	}
	// A point-in-time row (an event with no end) still belongs to a period when
	// its instant falls inside it, so the overlap test is on the closed interval,
	// not on positive-length overlap.
	if (w.HasFrom && rowTo.Before(w.From)) || (w.HasTo && rowFrom.After(w.To)) {
		return 0.85
	}
	from := rowFrom
	if w.HasFrom && w.From.After(from) {
		from = w.From
	}
	to := rowTo
	if w.HasTo && w.To.Before(to) {
		to = w.To
	}
	if to.Before(from) {
		to = from
	}
	span := to.Sub(from)
	windowSpan := span
	if w.HasFrom && w.HasTo && w.To.After(w.From) {
		windowSpan = w.To.Sub(w.From)
	}
	ratio := 1.0
	if windowSpan > 0 {
		ratio = float64(span) / float64(windowSpan)
	}
	if ratio > 1 {
		ratio = 1
	}
	return 1 + 0.5*ratio
}

// memoryRowEnd is when the row stopped being true, when it says so.
func memoryRowEnd(row map[string]interface{}) (time.Time, bool) {
	value := strings.TrimSpace(memoryStringParam(row["invalid_at"]))
	if value == "" {
		return time.Time{}, false
	}
	parsed, err := time.ParseInLocation(memoryTimeLayout, value, time.Local)
	if err != nil {
		return time.Time{}, false
	}
	return parsed, true
}

const (
	memoryEnglishShortMonthNames = `jan|feb|mar|apr|jun|jul|aug|sep|sept|oct|nov|dec`
	memoryEnglishMonthNames      = `january|february|march|april|may|june|july|august|september|october|november|december|` + memoryEnglishShortMonthNames
)

var (
	// memoryISODate matches a full or partial ISO date: 2026-03, 2026-03-14.
	memoryISODate = regexp.MustCompile(`\b((?:19|20)\d{2})-(\d{1,2})(?:-(\d{1,2}))?\b`)
	// memoryChineseYearMonthDay matches "2026年3月14日", "2026年3月14号", and "2026年3月".
	memoryChineseYearMonthDay = regexp.MustCompile(`((?:19|20)\d{2})\s*年\s*(\d{1,2})\s*月(?:\s*(\d{1,2})\s*[日号])?`)
	// memoryProperNoun matches a capitalised span: a name, an organisation or a
	// place. It is a heuristic, not NER — the graph arm only uses it to prefer
	// the entity rows the question actually names, and falls back to every seed
	// when nothing matches, so a missed name costs ranking, not recall.
	memoryProperNoun = regexp.MustCompile(`[A-Z][\p{L}\p{N}'’.-]*(?:\s+[A-Z][\p{L}\p{N}'’.-]*)*`)
	// memoryQuotedName matches a name the question quoted (ASCII/curly quotes or
	// paired Chinese book/corner brackets), which is how a user names an entity
	// the capitalisation heuristic would miss.
	memoryQuotedName = regexp.MustCompile(`["“']([^"”']{2,60})["”']|《([^《》]{2,60})》|「([^「」]{2,60})」|『([^『』]{2,60})』`)
	// memoryMonthYear matches "March 2026" / "Mar 2026".
	memoryMonthYear = regexp.MustCompile(`(?i)\b(` + memoryEnglishMonthNames + `)\s+((?:19|20)\d{2})\b`)
	// memoryBareYear matches a year that a time preposition introduces. A year
	// standing on its own is too often a title or an ordinal ("the 2019 report",
	// "Apollo 11"), so the preposition is what makes it a period.
	memoryBareYear = regexp.MustCompile(`(?i)\b(?:in|during|since|before|after|until|from|between|by|around|and)\s+((?:19|20)\d{2})\b`)
	// memoryChineseBareYear matches a Chinese year framed by a time preposition
	// or trailing marker so standalone titles ("2026年报告") stay unfiltered.
	memoryChineseBareYear = regexp.MustCompile(`(?:在|于|从|自|截至|截止|直到|自从|到|至)\s*((?:19|20)\d{2})\s*年|((?:19|20)\d{2})\s*年\s*(?:以来|之前|之后|以前|以后|为止|期间|左右|前后|内|中)`)
)

// memoryQuestionEntityKeys reads the entity keys the question names, using the
// extractor's own entityKey() so a key produced here is comparable with the keys
// the write path stored. It only collects capitalised spans and quoted names;
// an entity the question names in lower case is not detected, which is why the
// graph arm treats an empty result as "no anchor" rather than "no entity".
func memoryQuestionEntityKeys(question string) []string {
	question = strings.TrimSpace(memoryFoldWidth(question))
	if question == "" {
		return nil
	}
	keys := make([]string, 0, 4)
	seen := make(map[string]struct{}, 4)
	add := func(name string) {
		key := entityKey(name)
		if key == "" || len([]rune(key)) < 2 {
			return
		}
		if _, duplicate := seen[key]; duplicate {
			return
		}
		seen[key] = struct{}{}
		keys = append(keys, key)
	}
	for _, match := range memoryProperNoun.FindAllString(question, -1) {
		add(match)
	}
	for _, match := range memoryQuotedName.FindAllStringSubmatch(question, -1) {
		for _, group := range match[1:] {
			if group != "" {
				add(group)
				break
			}
		}
	}
	return keys
}

func memoryNormalizedEntityKeySet(keys []string) map[string]struct{} {
	if len(keys) == 0 {
		return nil
	}
	wanted := make(map[string]struct{}, len(keys))
	for _, key := range keys {
		if norm := entityKeyNormalized(key); norm != "" {
			wanted[norm] = struct{}{}
		}
	}
	return wanted
}

func memoryEntityRowNames(row map[string]interface{}) []string {
	names := []string{memoryStringParam(row["content"])}
	return append(names, decodeMemoryRowMeta(row["meta"]).Aliases...)
}

// memoryQuestionNamesEntity reports whether one entity row (its canonical name
// or one of its aliases) is named by the question's keys.
func memoryQuestionNamesEntity(row map[string]interface{}, keys []string) bool {
	return memoryQuestionMatchesEntity(row, "", memoryNormalizedEntityKeySet(keys))
}

// memoryQuestionMatchesEntity reports whether an entity row matches either the
// question's extracted entity keys (via normalized exact match, keeping short
// Latin names like "AI" from matching "email") or, for CJK names/aliases of at
// least 2 normalized runes, a normalized substring of the question.
func memoryQuestionMatchesEntity(row map[string]interface{}, normalizedQuestion string, wanted map[string]struct{}) bool {
	if len(wanted) == 0 && normalizedQuestion == "" {
		return false
	}
	for _, name := range memoryEntityRowNames(row) {
		norm := entityKeyNormalized(name)
		if norm == "" {
			continue
		}
		if _, ok := wanted[norm]; ok {
			return true
		}
		if normalizedQuestion != "" && utf8.RuneCountInString(norm) >= 2 && memoryEntityHasCJK(norm) && strings.Contains(normalizedQuestion, norm) {
			return true
		}
	}
	return false
}

// memoryQuestionWindow reads the period the question names. Caller-supplied
// bounds win: when the request already carries valid_at_from/to, the analysis
// does not second-guess it.
func memoryQuestionWindow(question string, validity memoryValidityFilter) (memoryTimeWindow, bool) {
	if validity.hasFrom || validity.hasTo {
		return memoryTimeWindow{From: validity.from, HasFrom: validity.hasFrom, To: validity.to, HasTo: validity.hasTo}, true
	}
	question = strings.TrimSpace(memoryFoldWidth(question))
	if question == "" {
		return memoryTimeWindow{}, false
	}
	var (
		from, to       time.Time
		hasFrom, hasTo bool
	)
	record := func(start, end time.Time) {
		if !hasFrom || start.Before(from) {
			from, hasFrom = start, true
		}
		if !hasTo || end.After(to) {
			to, hasTo = end, true
		}
	}
	for _, match := range memoryISODate.FindAllStringSubmatch(question, -1) {
		year := match[1]
		month := match[2]
		day := match[3]
		layout := "2006-01"
		value := year + "-" + padMemoryMonth(month)
		if day != "" {
			layout = "2006-01-02"
			value = value + "-" + padMemoryMonth(day)
		}
		if start, err := time.ParseInLocation(layout, value, time.Local); err == nil {
			record(start, memoryPeriodEnd(start, layout))
		}
	}
	for _, match := range memoryChineseYearMonthDay.FindAllStringSubmatch(question, -1) {
		year := match[1]
		month := match[2]
		day := match[3]
		layout := "2006-01"
		value := year + "-" + padMemoryMonth(month)
		if day != "" {
			layout = "2006-01-02"
			value = value + "-" + padMemoryMonth(day)
		}
		if start, err := time.ParseInLocation(layout, value, time.Local); err == nil {
			record(start, memoryPeriodEnd(start, layout))
		}
	}
	for _, match := range memoryMonthYear.FindAllStringSubmatch(question, -1) {
		value := memoryCapitalizeMonth(match[1]) + " " + match[2]
		if start, err := time.ParseInLocation("January 2006", value, time.Local); err == nil {
			record(start, memoryPeriodEnd(start, "January 2006"))
		}
	}
	if !hasFrom && !hasTo {
		for _, match := range memoryBareYear.FindAllStringSubmatch(question, -1) {
			if start, err := time.ParseInLocation("2006", match[1], time.Local); err == nil {
				record(start, memoryPeriodEnd(start, "2006"))
			}
		}
		for _, match := range memoryChineseBareYear.FindAllStringSubmatch(question, -1) {
			year := match[1]
			if year == "" {
				year = match[2]
			}
			if start, err := time.ParseInLocation("2006", year, time.Local); err == nil {
				record(start, memoryPeriodEnd(start, "2006"))
			}
		}
	}
	if !hasFrom && !hasTo {
		return memoryTimeWindow{}, false
	}
	return memoryTimeWindow{From: from, HasFrom: hasFrom, To: to, HasTo: hasTo}, true
}

// memoryRelativeExpressionKind names the single relative calendar expression a
// question may carry. Only unambiguous, whole-period expressions are listed;
// mixed ranges or user-defined spans stay with the existing absolute parsing.
type memoryRelativeExpressionKind string

const (
	memoryRelativeToday     memoryRelativeExpressionKind = "today"
	memoryRelativeYesterday memoryRelativeExpressionKind = "yesterday"
	memoryRelativeThisMonth memoryRelativeExpressionKind = "this_month"
	memoryRelativeLastMonth memoryRelativeExpressionKind = "last_month"
)

const (
	memoryEnglishRelativePeriod = `(?:today|yesterday|this\s+month|last\s+month)`
	memoryChineseRelativePeriod = `(?:今天|昨天|本月|上个月)`
	// Keep both half-width and full-width sentence terminators so width folding
	// cannot turn a full-width separator into a character ignored by the span.
	memoryRelativeSpanBody = `[^.?!;。！？；\r\n]*`
)

var (
	memoryRelativePeriod           = regexp.MustCompile(`(?i)\b` + memoryEnglishRelativePeriod + `\b|` + memoryChineseRelativePeriod)
	memoryEnglishMonthAbbreviation = regexp.MustCompile(`(?i)\b(` + memoryEnglishShortMonthNames + `)\.(\s+|\d|$)`)
	// A supported period must be an endpoint of a span, not merely present
	// in a question that also mentions a route, comparison, or ordinary list.
	memoryRelativeSpan = regexp.MustCompile(`(?i)\b(?:before|after|since|until|through|as\s+of|up\s+to)\s+` + memoryEnglishRelativePeriod + `\b|\b` +
		memoryEnglishRelativePeriod + `\s+(?:until|through|onwards?)\b|\bfrom\s+` + memoryEnglishRelativePeriod + `\b` + memoryRelativeSpanBody + `\b(?:to|until|through)\s+(?:noon|midnight|` + memoryEnglishMonthNames + `)\b|\bfrom\b` + memoryRelativeSpanBody + `\b(?:to|until|through)\s+` + memoryEnglishRelativePeriod + `\b|\bbetween\s+` +
		memoryEnglishRelativePeriod + `\b` + memoryRelativeSpanBody + `\band\b|\bbetween\b` + memoryRelativeSpanBody + `\band\s+` + memoryEnglishRelativePeriod + `\b|` +
		`(?:截至|直到|自从)` + memoryChineseRelativePeriod + `|` + memoryChineseRelativePeriod + `(?:之前|之后|以前|以后|以来|为止)|(?:从|自)` + memoryChineseRelativePeriod + memoryRelativeSpanBody + `(?:到|至)(?:凌晨|中午|下午|傍晚|午夜)|(?:从|自)` + memoryRelativeSpanBody + `(?:到|至)` + memoryChineseRelativePeriod)
	// A conjunction matters only if the question contains a second time
	// reference. Recognize common date forms without resolving their dates.
	memoryOtherTimeReference = regexp.MustCompile(`(?i)\b(?:now|tomorrow|tonight|(?:next|previous)\s+month|(?:this|next|last|previous)\s+(?:week|weekend|year)|(?:days?|weeks?|months?|years?)\s+ago|monday|tuesday|wednesday|thursday|friday|saturday|sunday)\b|\b(?:` +
		memoryEnglishMonthNames + `)\s+\d{1,2}(?:st|nd|rd|th)?\b|\b\d{1,2}(?:st|nd|rd|th)?\s+(?:` + memoryEnglishMonthNames + `)\b|` +
		`前天|明天|后天|现在|下个月|上周|本周|下周|去年|今年|明年|(?:周|星期|礼拜)[一二三四五六七日天1-7]|[0-9一二两三四五六七八九十]+(?:天|周|个月|年)前|(?:[0-9]{1,2}|[一二三四五六七八九十]{1,3})\s*月`)
)

// memoryQuestionRelativeKind recognizes one supported whole period. Absolute
// dates, multiple mentions and common compound spans use the existing recall.
func memoryQuestionRelativeKind(question string) memoryRelativeExpressionKind {
	question = memoryFoldWidth(question)
	matches := memoryRelativePeriod.FindAllString(question, 2)
	if len(matches) != 1 {
		return ""
	}
	// The dot in an abbreviated month is part of the date, not a separator
	// between the endpoints of a span.
	question = memoryEnglishMonthAbbreviation.ReplaceAllString(question, "${1} ${2}")
	if memoryISODate.MatchString(question) || memoryChineseYearMonthDay.MatchString(question) ||
		memoryMonthYear.MatchString(question) || memoryBareYear.MatchString(question) ||
		memoryChineseBareYear.MatchString(question) || memoryRelativeSpan.MatchString(question) ||
		memoryOtherTimeReference.MatchString(question) {
		return ""
	}
	switch strings.Join(strings.Fields(strings.ToLower(matches[0])), " ") {
	case "今天", "today":
		return memoryRelativeToday
	case "昨天", "yesterday":
		return memoryRelativeYesterday
	case "本月", "this month":
		return memoryRelativeThisMonth
	case "上个月", "last month":
		return memoryRelativeLastMonth
	}
	return ""
}

// parseMemoryQueryDate reads the date reference carried by query_date. A value
// with an explicit offset keeps that offset's calendar; a zone-less value uses
// the server's local timezone, matching how stored timestamps are read.
func parseMemoryQueryDate(value string) (time.Time, bool) {
	value = strings.TrimSpace(value)
	// ParseInLocation with UTC keeps explicit offsets independent of the
	// server's daylight-saving changes.
	if parsed, err := time.ParseInLocation(time.RFC3339, value, time.UTC); err == nil {
		return parsed, true
	}
	for _, layout := range []string{memoryTimeLayout, "2006-01-02"} {
		if parsed, err := time.ParseInLocation(layout, value, time.Local); err == nil {
			return parsed, true
		}
	}
	return time.Time{}, false
}

// memoryQuestionRelativeWindow resolves the question's single relative
// expression against query_date into a half-open calendar window [Start, End).
// Explicit valid_at_from/to always win and keep their original bounds; an
// explicit as_of is a separate hard condition that still applies alongside the
// relative window.
func memoryQuestionRelativeWindow(question, queryDate string, validity memoryValidityFilter) memoryRelativeWindow {
	if validity.hasFrom || validity.hasTo {
		return memoryRelativeWindow{}
	}
	anchor, ok := parseMemoryQueryDate(queryDate)
	if !ok {
		return memoryRelativeWindow{}
	}
	kind := memoryQuestionRelativeKind(question)
	if kind == "" {
		return memoryRelativeWindow{}
	}
	location := anchor.Location()
	year, month, day := anchor.Date()
	dayStart := time.Date(year, month, day, 0, 0, 0, 0, location)
	monthStart := time.Date(year, month, 1, 0, 0, 0, 0, location)
	switch kind {
	case memoryRelativeToday:
		return memoryRelativeWindow{Start: dayStart, End: dayStart.AddDate(0, 0, 1)}
	case memoryRelativeYesterday:
		return memoryRelativeWindow{Start: dayStart.AddDate(0, 0, -1), End: dayStart}
	case memoryRelativeThisMonth:
		return memoryRelativeWindow{Start: monthStart, End: monthStart.AddDate(0, 1, 0)}
	case memoryRelativeLastMonth:
		previousMonth := monthStart.AddDate(0, -1, 0)
		return memoryRelativeWindow{Start: previousMonth, End: monthStart}
	default:
		return memoryRelativeWindow{}
	}
}

// memoryPeriodEnd is the last instant of the period a parsed value names: a year
// covers the whole year, a month the whole month, a day the whole day.
func memoryPeriodEnd(start time.Time, layout string) time.Time {
	switch layout {
	case "2006":
		return time.Date(start.Year(), time.December, 31, 23, 59, 59, 0, start.Location())
	case "2006-01":
		return start.AddDate(0, 1, 0).Add(-time.Second)
	case "January 2006":
		return start.AddDate(0, 1, 0).Add(-time.Second)
	default:
		return start.AddDate(0, 0, 1).Add(-time.Second)
	}
}

// memoryCapitalizeMonth turns "march" into "March" so time.Parse accepts it.
func memoryCapitalizeMonth(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	if value == "" {
		return value
	}
	return strings.ToUpper(value[:1]) + value[1:]
}

// padMemoryMonth makes "3" parse as "03" so one regexp can serve both.
func padMemoryMonth(value string) string {
	if len(value) == 1 {
		return "0" + value
	}
	return value
}

// parseMemoryTimeValue accepts the timestamp forms the memory API accepts.
func parseMemoryTimeValue(value string) (time.Time, error) {
	value = strings.TrimSpace(value)
	for _, layout := range []string{
		memoryTimeLayout,
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02T15:04:05",
		"2006-01-02",
	} {
		if parsed, err := time.ParseInLocation(layout, value, time.Local); err == nil {
			return parsed, nil
		}
	}
	return time.Time{}, errInvalidMemoryTime(value)
}

// errInvalidMemoryTime is the parse failure seen by the caller.
func errInvalidMemoryTime(value string) error {
	return &memoryTimeParseError{value: value}
}

type memoryTimeParseError struct{ value string }

func (e *memoryTimeParseError) Error() string {
	return "not a timestamp: " + e.value
}

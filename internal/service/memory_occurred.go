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

// memory_occurred.go reads the absolute date a fact states about itself.
//
// The extraction template asks for occurred_start/occurred_end, but a model
// that writes the date only into `when` ("March 29", "by April 19, 2024")
// leaves the row undated, and a missing window cannot be repaired at recall
// time: the conversation it was relative to is gone. The parser here is
// deterministic - it reads the row's own wording, resolves a year-less date
// against the conversation, and never invents a day the text does not name.

package service

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Where a row's occurrence window came from. The value rides in meta so a
// recalled row can be checked later instead of trusted blindly.
const (
	// memoryTimeSourceModel is a window the extractor named itself.
	memoryTimeSourceModel = "model"
	// memoryTimeSourceStated is a window read from the row's own wording.
	memoryTimeSourceStated = "stated"
	// memoryTimeSourceRelative is a window inferred from a relative phrase.
	memoryTimeSourceRelative = "relative"
)

var (
	// memoryISODatePattern matches "2024-05-03", with an optional clock suffix.
	memoryISODatePattern = regexp.MustCompile(`\b(\d{4})-(\d{1,2})-(\d{1,2})(?:[ t]\d{1,2}:\d{2}(?::\d{2})?)?`)
	// memoryChineseDatePattern matches "2026年3月14日", "2026年3月14号", "3月14日", and "3月14号".
	// Year-month values without a day ("2026年3月") are deliberately omitted so the parser never invents day 1.
	memoryChineseDatePattern = regexp.MustCompile(`(?:(\d{4})\s*年\s*)?(\d{1,2})\s*月\s*(\d{1,2})\s*[日号]`)
	// memoryExplicitYearPattern reports whether a date side names a four-digit year.
	memoryExplicitYearPattern = regexp.MustCompile(`\d{4}`)
	// memoryMonthDayPattern matches "March 29", "Mar 29, 2024", "March 29th".
	memoryMonthDayPattern = regexp.MustCompile(`(?i)\b([a-z]{3,9})\.?\s+(\d{1,2})(?:st|nd|rd|th)?(?:,?\s+(\d{4}))?\b`)
	// memoryDayMonthPattern matches "29 March" and "29 March 2024".
	memoryDayMonthPattern = regexp.MustCompile(`(?i)\b(\d{1,2})(?:st|nd|rd|th)?\s+([a-z]{3,9})\.?(?:,?\s+(\d{4}))?\b`)
	// memoryDayOnlyPattern matches the second half of "May 21-25, 2024".
	memoryDayOnlyPattern = regexp.MustCompile(`(?i)^(\d{1,2})(?:st|nd|rd|th)?(?:,?\s+(\d{4}))?$`)
	// memoryChineseDayOnlyPattern matches the second half of "2026年3月14日至18日".
	memoryChineseDayOnlyPattern = regexp.MustCompile(`^(\d{1,2})\s*[日号]$`)
	// memoryRangePattern splits "A to B", "A through B", dash ranges, and Chinese "至/到" ranges.
	memoryRangePattern = regexp.MustCompile(`\s+(?:to|through|until)\s+|–|—|\s+-\s+|\s*[至到]\s*`)
	// memoryChineseHyphenRangePattern splits unspaced hyphen ranges whose left side ends in 日/号
	// (such as "2026年3月14日-18日") without touching ISO dates like "2026-03-14".
	memoryChineseHyphenRangePattern = regexp.MustCompile(`^(.+[日号])\s*-\s*(.+)$`)
	// memoryEnglishHyphenRangePattern splits unspaced ASCII hyphen ranges whose left side is a month
	// and day (such as "May 21-25, 2024" or "February 16-April 15, 2024"), with an optional year
	// on either side.
	memoryEnglishHyphenRangePattern = regexp.MustCompile(`(?i)^([a-z]{3,9})\.?\s+(\d{1,2})(?:st|nd|rd|th)?(?:\s*,?\s*(\d{4}))?\s*-\s*(?:([a-z]{3,9})\.?\s+)?(\d{1,2})(?:st|nd|rd|th)?(?:,?\s+(\d{4}))?\z`)
	// memoryMonthPrefixes maps the first three letters of a month name.
	memoryMonthPrefixes = map[string]time.Month{
		"jan": time.January,
		"feb": time.February,
		"mar": time.March,
		"apr": time.April,
		"may": time.May,
		"jun": time.June,
		"jul": time.July,
		"aug": time.August,
		"sep": time.September,
		"oct": time.October,
		"nov": time.November,
		"dec": time.December,
	}
	// memoryWhenPrefixes are the wordings a `when` facet puts in front of a date.
	// Deadlines ("by April 19", "due ...", "before ...") are deliberately absent:
	// they name a due date, and turning one into the event's occurrence window
	// invents a date the event does not claim.
	memoryWhenPrefixes = []string{
		"the week of", "week of", "on", "after", "from",
		"starting", "around", "during", "in", "at",
	}
	// memoryChineseWhenPrefixes are the Chinese prepositions that may precede a date directly.
	memoryChineseWhenPrefixes = []string{"在", "于", "从", "自"}
	// memoryDeadlinePrefixes are the wordings that name a due date instead of an
	// occurrence; the parser refuses them so the row stays undated.
	memoryDeadlinePrefixes = []string{"by", "due", "before", "until"}
	// memoryChineseDeadlinePrefixes name a Chinese due date or upper bound.
	memoryChineseDeadlinePrefixes = []string{"截至", "截止", "之前", "以前", "不晚于", "到期"}
	// memoryChineseDeadlineSuffixes mark a trailing Chinese upper bound such as "2026年4月19日之前".
	memoryChineseDeadlineSuffixes = []string{"之前", "以前", "前", "到期", "截止", "为止"}
)

// parseMemoryStatedWindow reads a start (and end) from a fact's own `when`
// wording, e.g. "March 29", "by April 19, 2024", "February 16-April 15, 2024",
// or "2026年3月14日". A value that names no usable day returns ok=false, so the
// row stays undated instead of receiving a guessed date.
func parseMemoryStatedWindow(value string, at time.Time) (start, end string, ok bool) {
	text := strings.ToLower(strings.TrimSpace(memoryFoldWidth(value)))
	if text == "" || at.IsZero() || text == "n/a" || text == "-" || text == "none" {
		return "", "", false
	}
	for _, prefix := range memoryDeadlinePrefixes {
		if strings.HasPrefix(text, prefix+" ") {
			return "", "", false
		}
	}
	for _, prefix := range memoryChineseDeadlinePrefixes {
		if strings.HasPrefix(text, prefix) {
			return "", "", false
		}
	}
	trimmed := strings.TrimRight(text, " .。!！?？,，;；")
	for _, suffix := range memoryChineseDeadlineSuffixes {
		if strings.HasSuffix(trimmed, suffix) {
			return "", "", false
		}
	}
	text = trimmed
	if text == "" {
		return "", "", false
	}
	for changed := true; changed; {
		changed = false
		for _, prefix := range memoryWhenPrefixes {
			if !strings.HasPrefix(text, prefix+" ") {
				continue
			}
			text = strings.TrimSpace(strings.TrimPrefix(text, prefix))
			text = strings.TrimSpace(strings.TrimPrefix(text, ","))
			changed = true
		}
		for _, prefix := range memoryChineseWhenPrefixes {
			if !strings.HasPrefix(text, prefix) {
				continue
			}
			text = strings.TrimSpace(strings.TrimPrefix(text, prefix))
			text = strings.TrimLeft(text, " ,，、")
			text = strings.TrimSpace(text)
			changed = true
		}
	}
	if first, last, found, invalid := parseMemoryStatedRange(text, at); invalid {
		return "", "", false
	} else if found {
		return first.Format(memoryTimeLayout), last.Format(memoryTimeLayout), true
	}
	if day, found := parseMemoryStatedDate(text, at); found {
		stamp := day.Format(memoryTimeLayout)
		return stamp, stamp, true
	}
	return "", "", false
}

// parseMemoryStatedRange reads "A-B" ranges. The side that names a year anchors
// the other side, so "February 16-April 15, 2024" and "May 21-25, 2024" both
// resolve without guessing a year from the wall clock. invalid is true when the
// text clearly names a range whose endpoint is out of calendar bounds or inverted,
// preventing parseMemoryStatedWindow from silently keeping only the left date.
func parseMemoryStatedRange(text string, at time.Time) (start, end time.Time, ok, invalid bool) {
	parts := memoryRangePattern.Split(text, 2)
	if len(parts) != 2 {
		if left, right, found := splitMemoryEnglishHyphenRange(text); found {
			parts = []string{left, right}
		} else {
			match := memoryChineseHyphenRangePattern.FindStringSubmatch(text)
			if match == nil {
				return time.Time{}, time.Time{}, false, false
			}
			parts = []string{match[1], match[2]}
		}
	}
	left := strings.TrimSpace(parts[0])
	right := strings.TrimSpace(parts[1])
	if match := memoryDayOnlyPattern.FindStringSubmatch(right); match != nil {
		day, _ := strconv.Atoi(match[1])
		year := 0
		if match[2] != "" {
			year, _ = strconv.Atoi(match[2])
			start, ok = parseMemoryStatedDateInYear(left, year, at)
		} else {
			start, ok = parseMemoryStatedDate(left, at)
			if ok {
				year = start.Year()
			}
		}
		if !ok {
			return time.Time{}, time.Time{}, false, memoryStatedDateLike(left)
		}
		end, ok = memoryStatedDate(year, start.Month(), day, at)
		if !ok || end.Before(start) {
			return time.Time{}, time.Time{}, false, true
		}
		return start, end, true, false
	}
	if match := memoryChineseDayOnlyPattern.FindStringSubmatch(right); match != nil {
		start, ok = parseMemoryStatedDate(left, at)
		if !ok {
			return time.Time{}, time.Time{}, false, memoryStatedDateLike(left)
		}
		day, _ := strconv.Atoi(match[1])
		end, ok = memoryStatedDate(start.Year(), start.Month(), day, at)
		if !ok || end.Before(start) {
			return time.Time{}, time.Time{}, false, true
		}
		return start, end, true, false
	}
	leftHasYear := memoryExplicitYearPattern.MatchString(left)
	rightHasYear := memoryExplicitYearPattern.MatchString(right)
	// When only the left endpoint names a year, anchor the right endpoint to it
	// (rolling forward a year when needed) instead of anchoring right to `at`.
	if leftHasYear && !rightHasYear {
		start, ok = parseMemoryStatedDate(left, at)
		if !ok {
			return time.Time{}, time.Time{}, false, memoryStatedDateLike(left)
		}
		end, ok = parseMemoryStatedDate(right, start)
		if !ok {
			return time.Time{}, time.Time{}, false, memoryStatedDateLike(right)
		}
		if end.Before(start) {
			end, ok = memoryStatedDate(end.Year()+1, end.Month(), end.Day(), at)
			if !ok || end.Before(start) {
				return time.Time{}, time.Time{}, false, true
			}
		}
		return start, end, true, false
	}
	end, ok = parseMemoryStatedDate(right, at)
	if !ok {
		return time.Time{}, time.Time{}, false, memoryStatedDateLike(right)
	}
	start, ok = parseMemoryStatedDate(left, end)
	if !ok {
		return time.Time{}, time.Time{}, false, memoryStatedDateLike(left)
	}
	if start.After(end) {
		// Never rewrite explicit years to make an inverted range fit.
		if leftHasYear && rightHasYear {
			return time.Time{}, time.Time{}, false, true
		}
		start = start.AddDate(-1, 0, 0)
	}
	if start.After(end) {
		return time.Time{}, time.Time{}, false, true
	}
	return start, end, true, false
}

// memoryStatedDateLike reports whether a range endpoint has the shape of a
// stated date (Chinese, ISO, or English month/day). A failed parse of such an
// endpoint is an invalid range, not a missing range to fall back from.
func memoryStatedDateLike(value string) bool {
	return memoryChineseDatePattern.MatchString(value) ||
		memoryISODatePattern.MatchString(value) ||
		memoryMonthDayPattern.MatchString(value) ||
		memoryDayMonthPattern.MatchString(value)
}

// parseMemoryStatedDateInYear reads a month/day endpoint in the explicitly named
// year, avoiding nearest-year inference that can move a year-end day into the
// adjacent year.
func parseMemoryStatedDateInYear(value string, year int, at time.Time) (time.Time, bool) {
	if year < 1 || year > 9999 {
		return time.Time{}, false
	}
	text := strings.ToLower(strings.TrimSpace(value))
	text = strings.TrimSuffix(text, ".")
	if match := memoryMonthDayPattern.FindStringSubmatch(text); match != nil {
		month, ok := memoryMonthFromName(match[1])
		if !ok {
			return time.Time{}, false
		}
		day, _ := strconv.Atoi(match[2])
		return memoryStatedDate(year, month, day, at)
	}
	if match := memoryDayMonthPattern.FindStringSubmatch(text); match != nil {
		month, ok := memoryMonthFromName(match[2])
		if !ok {
			return time.Time{}, false
		}
		day, _ := strconv.Atoi(match[1])
		return memoryStatedDate(year, month, day, at)
	}
	parsed, ok := parseMemoryStatedDate(value, at)
	if !ok {
		return time.Time{}, false
	}
	return memoryStatedDate(year, parsed.Month(), parsed.Day(), at)
}

// splitMemoryEnglishHyphenRange splits an unspaced ASCII hyphen date range into
// its two endpoint texts after validating the month/day shape, so ISO dates and
// already-spaced hyphen ranges are left to the other parsers.
func splitMemoryEnglishHyphenRange(text string) (string, string, bool) {
	match := memoryEnglishHyphenRangePattern.FindStringSubmatch(strings.TrimSpace(text))
	if match == nil {
		return "", "", false
	}
	left := match[1] + " " + match[2]
	if match[3] != "" {
		left += ", " + match[3]
	}
	right := match[5]
	if match[4] != "" {
		right = match[4] + " " + right
	}
	if match[6] != "" {
		right += ", " + match[6]
	}
	return left, right, true
}

// parseMemoryStatedDate reads one absolute date. at anchors a year-less date:
// the year is chosen so the date sits closest to the conversation, which keeps
// "March 29" in an April conversation in the same year and "December 15" in a
// March conversation in the year before.
func parseMemoryStatedDate(value string, at time.Time) (time.Time, bool) {
	text := strings.ToLower(strings.TrimSpace(value))
	text = strings.TrimSuffix(text, ".")
	if text == "" {
		return time.Time{}, false
	}
	if match := memoryISODatePattern.FindStringSubmatch(text); match != nil {
		year, _ := strconv.Atoi(match[1])
		month, _ := strconv.Atoi(match[2])
		day, _ := strconv.Atoi(match[3])
		return memoryStatedDate(year, time.Month(month), day, at)
	}
	if match := memoryChineseDatePattern.FindStringSubmatch(text); match != nil {
		month, _ := strconv.Atoi(match[2])
		day, _ := strconv.Atoi(match[3])
		year := resolveMemoryYear(time.Month(month), day, at)
		if match[1] != "" {
			year, _ = strconv.Atoi(match[1])
		}
		return memoryStatedDate(year, time.Month(month), day, at)
	}
	if match := memoryMonthDayPattern.FindStringSubmatch(text); match != nil {
		month, ok := memoryMonthFromName(match[1])
		if !ok {
			return time.Time{}, false
		}
		day, _ := strconv.Atoi(match[2])
		year := resolveMemoryYear(month, day, at)
		if match[3] != "" {
			year, _ = strconv.Atoi(match[3])
		}
		return memoryStatedDate(year, month, day, at)
	}
	if match := memoryDayMonthPattern.FindStringSubmatch(text); match != nil {
		month, ok := memoryMonthFromName(match[2])
		if !ok {
			return time.Time{}, false
		}
		day, _ := strconv.Atoi(match[1])
		year := resolveMemoryYear(month, day, at)
		if match[3] != "" {
			year, _ = strconv.Atoi(match[3])
		}
		return memoryStatedDate(year, month, day, at)
	}
	return time.Time{}, false
}

// memoryStatedDate builds midnight of the named day and rejects a day the
// calendar does not have (time.Date would otherwise roll it into the next
// month).
func memoryStatedDate(year int, month time.Month, day int, at time.Time) (time.Time, bool) {
	if year < 1 || year > 9999 || month < time.January || month > time.December || day < 1 || day > 31 {
		return time.Time{}, false
	}
	stamp := time.Date(year, month, day, 0, 0, 0, 0, at.Location())
	if stamp.Year() != year || stamp.Month() != month || stamp.Day() != day {
		return time.Time{}, false
	}
	return stamp, true
}

// resolveMemoryYear picks the year that puts a year-less month/day closest to
// the conversation. It looks one year either side so a December date mentioned
// in January, or a January date mentioned in December, still lands correctly.
func resolveMemoryYear(month time.Month, day int, at time.Time) int {
	best := at.Year()
	bestDistance := time.Duration(1) << 62
	for _, year := range []int{at.Year() - 1, at.Year(), at.Year() + 1} {
		candidate, ok := memoryStatedDate(year, month, day, at)
		if !ok {
			continue
		}
		distance := candidate.Sub(at)
		if distance < 0 {
			distance = -distance
		}
		if distance < bestDistance {
			best, bestDistance = year, distance
		}
	}
	return best
}

// memoryMonthFromName resolves a month name or its three-letter abbreviation.
func memoryMonthFromName(name string) (time.Month, bool) {
	if len(name) < 3 {
		return 0, false
	}
	month, ok := memoryMonthPrefixes[name[:3]]
	return month, ok
}

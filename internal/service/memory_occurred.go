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
	// memoryMonthDayPattern matches "March 29", "Mar 29, 2024", "March 29th".
	memoryMonthDayPattern = regexp.MustCompile(`(?i)\b([a-z]{3,9})\.?\s+(\d{1,2})(?:st|nd|rd|th)?(?:,?\s+(\d{4}))?\b`)
	// memoryDayMonthPattern matches "29 March" and "29 March 2024".
	memoryDayMonthPattern = regexp.MustCompile(`(?i)\b(\d{1,2})(?:st|nd|rd|th)?\s+([a-z]{3,9})\.?(?:,?\s+(\d{4}))?\b`)
	// memoryDayOnlyPattern matches the second half of "May 21-25, 2024".
	memoryDayOnlyPattern = regexp.MustCompile(`(?i)^(\d{1,2})(?:st|nd|rd|th)?(?:,?\s+(\d{4}))?$`)
	// memoryRangePattern splits "A to B", "A through B" and dash ranges.
	memoryRangePattern = regexp.MustCompile(`\s+(?:to|through|until)\s+|–|—|\s+-\s+`)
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
	// memoryDeadlinePrefixes are the wordings that name a due date instead of an
	// occurrence; the parser refuses them so the row stays undated.
	memoryDeadlinePrefixes = []string{"by", "due", "before", "until"}
)

// parseMemoryStatedWindow reads a start (and end) from a fact's own `when`
// wording, e.g. "March 29", "by April 19, 2024" or "February 16-April 15,
// 2024". A value that names no usable day returns ok=false, so the row stays
// undated instead of receiving a guessed date.
func parseMemoryStatedWindow(value string, at time.Time) (start, end string, ok bool) {
	text := strings.ToLower(strings.TrimSpace(value))
	if text == "" || at.IsZero() || text == "n/a" || text == "-" || text == "none" {
		return "", "", false
	}
	for _, prefix := range memoryDeadlinePrefixes {
		if strings.HasPrefix(text, prefix+" ") {
			return "", "", false
		}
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
	}
	if first, last, found := parseMemoryStatedRange(text, at); found {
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
// resolve without guessing a year from the wall clock.
func parseMemoryStatedRange(text string, at time.Time) (time.Time, time.Time, bool) {
	parts := memoryRangePattern.Split(text, 2)
	if len(parts) != 2 {
		return time.Time{}, time.Time{}, false
	}
	left := strings.TrimSpace(parts[0])
	right := strings.TrimSpace(parts[1])
	if match := memoryDayOnlyPattern.FindStringSubmatch(right); match != nil {
		start, ok := parseMemoryStatedDate(left, at)
		if !ok {
			return time.Time{}, time.Time{}, false
		}
		day, _ := strconv.Atoi(match[1])
		year := start.Year()
		if match[2] != "" {
			year, _ = strconv.Atoi(match[2])
		}
		end := time.Date(year, start.Month(), day, 0, 0, 0, 0, at.Location())
		if end.Before(start) {
			return time.Time{}, time.Time{}, false
		}
		return start, end, true
	}
	end, ok := parseMemoryStatedDate(right, at)
	if !ok {
		return time.Time{}, time.Time{}, false
	}
	start, ok := parseMemoryStatedDate(left, end)
	if !ok {
		return time.Time{}, time.Time{}, false
	}
	if start.After(end) {
		start = start.AddDate(-1, 0, 0)
	}
	if start.After(end) {
		return time.Time{}, time.Time{}, false
	}
	return start, end, true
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

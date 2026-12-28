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
	"testing"
	"time"
)

func TestParseMemoryStatedWindow(t *testing.T) {
	at := time.Date(2024, time.April, 5, 0, 0, 0, 0, time.Local)
	cases := []struct {
		when  string
		start string
		end   string
	}{
		{"March 29", "2024-03-29 00:00:00", "2024-03-29 00:00:00"},
		{"March 29, 2024", "2024-03-29 00:00:00", "2024-03-29 00:00:00"},
		{"on April 2, 2024", "2024-04-02 00:00:00", "2024-04-02 00:00:00"},
		// A deadline names a due date, not when the event happened: it must not
		// become the row's occurrence window.
		{"by April 19, 2024", "", ""},
		{"due May 1, 2024", "", ""},
		{"before June 1, 2024", "", ""},
		{"until July 1, 2024", "", ""},
		{"the week of May 6, 2024", "2024-05-06 00:00:00", "2024-05-06 00:00:00"},
		{"starting May 18, at 10 AM", "2024-05-18 00:00:00", "2024-05-18 00:00:00"},
		{"2024-05-03 03:00:28", "2024-05-03 00:00:00", "2024-05-03 00:00:00"},
		{"February 16–April 15, 2024", "2024-02-16 00:00:00", "2024-04-15 00:00:00"},
		{"May 21–25, 2024", "2024-05-21 00:00:00", "2024-05-25 00:00:00"},
		{"December 16, 2023–January 15, 2024", "2023-12-16 00:00:00", "2024-01-15 00:00:00"},
		{"N/A", "", ""},
		{"next week", "", ""},
		{"before the code review next week", "", ""},
		{"February 30, 2024", "", ""},
		// Chinese absolute dates, ranges, prepositions, full-width digits, deadlines, and missing-day rejections.
		{"2026年3月14日", "2026-03-14 00:00:00", "2026-03-14 00:00:00"},
		{"2026年3月14号", "2026-03-14 00:00:00", "2026-03-14 00:00:00"},
		{"在3月14日", "2024-03-14 00:00:00", "2024-03-14 00:00:00"},
		{"于2026年3月14日", "2026-03-14 00:00:00", "2026-03-14 00:00:00"},
		{"3月14日", "2024-03-14 00:00:00", "2024-03-14 00:00:00"},
		{"2026年3月14日至18日", "2026-03-14 00:00:00", "2026-03-18 00:00:00"},
		{"2026年3月14日至18号", "2026-03-14 00:00:00", "2026-03-18 00:00:00"},
		{"2026年3月14日-18日", "2026-03-14 00:00:00", "2026-03-18 00:00:00"},
		{"2026年3月14日－１８日", "2026-03-14 00:00:00", "2026-03-18 00:00:00"},
		{"自2026年3月14日至4月2日", "2026-03-14 00:00:00", "2026-04-02 00:00:00"},
		{"3月14日到4月2日", "2024-03-14 00:00:00", "2024-04-02 00:00:00"},
		{"２０２６年３月１４日", "2026-03-14 00:00:00", "2026-03-14 00:00:00"},
		{"２０２６－０３－１４", "2026-03-14 00:00:00", "2026-03-14 00:00:00"},
		{"截至2026年4月19日", "", ""},
		{"截止3月1日", "", ""},
		{"2026年4月19日之前", "", ""},
		{"2026年4月19日以前", "", ""},
		{"2026年4月19日前", "", ""},
		{"不晚于4月1日", "", ""},
		{"到期2026年4月19日", "", ""},
		{"2026年4月19日到期", "", ""},
		{"2026年4月19日为止", "", ""},
		{"3月1日截止", "", ""},
		{"之前2026年4月19日", "", ""},
		{"以前2026年4月19日", "", ""},
		{"2026年3月", "", ""},
		{"在2026年3月", "", ""},
		{"2026年2月30日", "", ""},
		{"2026年3月14日至32日", "", ""},
	}
	for _, c := range cases {
		start, end, ok := parseMemoryStatedWindow(c.when, at)
		if !ok {
			if c.start != "" || c.end != "" {
				t.Fatalf("%q: parsed no date, want %q..%q", c.when, c.start, c.end)
			}
			continue
		}
		if start != c.start || end != c.end {
			t.Fatalf("%q: got %q..%q, want %q..%q", c.when, start, end, c.start, c.end)
		}
	}
}

// A year-less date belongs to the conversation it was said in, not to the day
// the extraction ran.
func TestParseMemoryStatedWindowResolvesYearAgainstConversation(t *testing.T) {
	january := time.Date(2024, time.January, 10, 0, 0, 0, 0, time.Local)
	start, _, ok := parseMemoryStatedWindow("December 15", january)
	if !ok || start != "2023-12-15 00:00:00" {
		t.Fatalf("December 15 in January = %q (ok=%v), want the year before", start, ok)
	}
}

func TestParseMemoryStatedWindowLateYearAndExplicitRange(t *testing.T) {
	at := time.Date(2026, time.December, 23, 0, 0, 0, 0, time.Local)
	cases := []struct {
		when  string
		start string
		end   string
		ok    bool
	}{
		{"2026年3月14日至18日", "2026-03-14 00:00:00", "2026-03-18 00:00:00", true},
		{"2026年12月28日至1月3日", "2026-12-28 00:00:00", "2027-01-03 00:00:00", true},
		{"2026年3月14日至4月2日", "2026-03-14 00:00:00", "2026-04-02 00:00:00", true},
		{"2026年6月1日至1月15日", "2026-06-01 00:00:00", "2027-01-15 00:00:00", true},
		{"2026年3月14日至2026年3月12日", "", "", false},
		{"2026年3月14日至18日。", "2026-03-14 00:00:00", "2026-03-18 00:00:00", true},
		{"2026年3月14日至4月2日！", "2026-03-14 00:00:00", "2026-04-02 00:00:00", true},
		{"March 14, 2026 to April 2", "2026-03-14 00:00:00", "2026-04-02 00:00:00", true},
		{"December 16, 2024–December 10, 2024", "", "", false},
	}
	for _, tc := range cases {
		start, end, ok := parseMemoryStatedWindow(tc.when, at)
		if ok != tc.ok || start != tc.start || end != tc.end {
			t.Fatalf("%q: got (%q, %q, ok=%v), want (%q, %q, ok=%v)",
				tc.when, start, end, ok, tc.start, tc.end, tc.ok)
		}
	}
}

func TestParseMemoryStatedWindowEnglishHyphenRanges(t *testing.T) {
	at := time.Date(2026, time.December, 23, 0, 0, 0, 0, time.Local)
	cases := []struct {
		when  string
		start string
		end   string
		ok    bool
	}{
		{"May 21-25, 2024", "2024-05-21 00:00:00", "2024-05-25 00:00:00", true},
		{"February 16-April 15, 2024", "2024-02-16 00:00:00", "2024-04-15 00:00:00", true},
		{"December 28-January 3, 2025", "2024-12-28 00:00:00", "2025-01-03 00:00:00", true},
		{"May 21-25", "2027-05-21 00:00:00", "2027-05-25 00:00:00", true},
		{"May 21 - 25", "2027-05-21 00:00:00", "2027-05-25 00:00:00", true},
		{"February 28-30, 2024", "", "", false},
		{"February 16-April 31, 2024", "", "", false},
		{"February 30-March 1, 2024", "", "", false},
		{"May 21, 2024 - June 31", "", "", false},
		{"May 21, 2024-June 15, 2024", "2024-05-21 00:00:00", "2024-06-15 00:00:00", true},
		{"February 16, 2024-April 31, 2024", "", "", false},
		{"February 29-29, 2024", "2024-02-29 00:00:00", "2024-02-29 00:00:00", true},
		{"December 31-31, 2023", "2023-12-31 00:00:00", "2023-12-31 00:00:00", true},
		{"January 1-1, 2025", "2025-01-01 00:00:00", "2025-01-01 00:00:00", true},
		{"December 31-January 1, 2024", "2023-12-31 00:00:00", "2024-01-01 00:00:00", true},
		{"2024-05-03", "2024-05-03 00:00:00", "2024-05-03 00:00:00", true},
	}
	for _, tc := range cases {
		start, end, ok := parseMemoryStatedWindow(tc.when, at)
		if ok != tc.ok || start != tc.start || end != tc.end {
			t.Fatalf("%q: got (%q, %q, ok=%v), want (%q, %q, ok=%v)",
				tc.when, start, end, ok, tc.start, tc.end, tc.ok)
		}
	}
}

// A row that states its date keeps it even when the extractor left
// occurred_start empty, and the meta says where the window came from.
func TestMemoryFactRowReadsStatedDateIntoOccurred(t *testing.T) {
	at := time.Date(2024, time.April, 5, 0, 0, 0, 0, time.Local)
	item, ok := memoryFactRow(map[string]any{
		"name":      "The user completed sprint 1 on March 29.",
		"when":      "March 29",
		"fact_type": "world",
		"fact_kind": "conversation",
	}, at, "context")
	if !ok {
		t.Fatal("memoryFactRow dropped a row that has a statement")
	}
	if item.OccurredStart != "2024-03-29 00:00:00" {
		t.Fatalf("occurred_start = %q, want 2024-03-29", item.OccurredStart)
	}
	if item.OccurredEnd != item.OccurredStart {
		t.Fatalf("occurred_end = %q, want the same point event", item.OccurredEnd)
	}
	if item.Meta.TimeSource != memoryTimeSourceStated {
		t.Fatalf("time_source = %q, want %q", item.Meta.TimeSource, memoryTimeSourceStated)
	}
}

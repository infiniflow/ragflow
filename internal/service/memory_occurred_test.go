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

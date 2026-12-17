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

//go:build !desktop

package handler

import (
	"encoding/json"
	"strconv"
	"testing"
	"time"
)

// recentWebhookTraceBase returns a whole-second timestamp inside the
// ten-minute readability window for poll fixtures.
func recentWebhookTraceBase() float64 {
	return float64(time.Now().Add(-time.Minute).Unix())
}

// TestPollWebhookTraceKeepsTerminalState verifies completion survives advancing the event cursor.
func TestPollWebhookTraceKeepsTerminalState(t *testing.T) {
	for _, outcome := range []struct {
		name    string
		success bool
	}{
		{"successful run", true},
		{"failed run", false},
	} {
		t.Run(outcome.name, func(t *testing.T) {
			base := recentWebhookTraceBase()
			key := strconv.FormatFloat(base, 'f', -1, 64)
			store := webhookTraceStore{Webhooks: map[string]webhookTraceRun{
				key: {StartTS: base, Events: []map[string]any{
					{"ts": base + 1, "event": "message"},
					{"ts": base + 2, "event": "finished", "data": map[string]any{"success": outcome.success}},
					{"ts": base + 3, "event": "message", "data": map[string]any{"content": "late"}},
				}},
			}}
			raw, err := json.Marshal(store)
			if err != nil {
				t.Fatal(err)
			}
			id := encodeWebhookID(key)
			first, err := pollWebhookTrace(string(raw), base, id)
			if err != nil || !first.Finished || len(first.Events) != 2 || first.NextSinceTS != base+2 {
				t.Fatalf("first poll = %+v, error = %v", first, err)
			}
			data := first.Events[1]["data"].(map[string]any)
			if data["success"] != outcome.success {
				t.Fatalf("terminal outcome = %#v, want success=%t", data, outcome.success)
			}
			for _, cursor := range []float64{first.NextSinceTS, base + 10} {
				repeated, err := pollWebhookTrace(string(raw), cursor, id)
				if err != nil || !repeated.Finished || repeated.NextSinceTS != cursor {
					t.Fatalf("repeat at %v = %+v, error = %v", cursor, repeated, err)
				}
				if repeated.WebhookID == nil || *repeated.WebhookID != id || repeated.Events == nil || len(repeated.Events) != 0 {
					t.Fatalf("repeat at %v = %+v, want same run and no replayed or trailing events", cursor, repeated)
				}
			}
		})
	}
}

// TestPollWebhookTraceExhaustedActiveRun does not infer completion merely from an empty event delta.
func TestPollWebhookTraceExhaustedActiveRun(t *testing.T) {
	base := recentWebhookTraceBase()
	key := strconv.FormatFloat(base, 'f', -1, 64)
	raw, err := json.Marshal(webhookTraceStore{Webhooks: map[string]webhookTraceRun{
		key: {StartTS: base, Events: []map[string]any{
			{"ts": base + 1, "event": "message"},
		}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	result, err := pollWebhookTrace(string(raw), base+1, encodeWebhookID(key))
	if err != nil || result.Finished || result.NextSinceTS != base+1 || result.Events == nil || len(result.Events) != 0 {
		t.Fatalf("active run = %+v, error = %v, want unfinished with no new events", result, err)
	}
}

// TestPollWebhookTraceMissingRun distinguishes waiting for a trigger from losing an already selected trace.
func TestPollWebhookTraceMissingRun(t *testing.T) {
	base := recentWebhookTraceBase()
	baseKey := strconv.FormatFloat(base, 'f', -1, 64)
	id := encodeWebhookID(baseKey)
	marshalStore := func(webhooks map[string]webhookTraceRun) string {
		raw, err := json.Marshal(webhookTraceStore{Webhooks: webhooks})
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	tests := []struct {
		name      string
		raw       string
		webhookID string
		finished  bool
	}{
		{"waiting without logs", "", "", false},
		{"waiting with blank logs", " \n", "", false},
		{"expired selected trace", "", id, true},
		{"blank selected trace", " \n", id, true},
		{"empty store", `{"webhooks":{}}`, id, true},
		{"another run remains", marshalStore(map[string]webhookTraceRun{
			strconv.FormatFloat(base+10, 'f', -1, 64): {StartTS: base + 10, Events: []map[string]any{
				{"ts": base + 11, "event": "finished"},
			}},
		}), id, true},
		{"selected run still active", marshalStore(map[string]webhookTraceRun{
			baseKey: {StartTS: base, Events: []map[string]any{}},
		}), id, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := pollWebhookTrace(tt.raw, base+1, tt.webhookID)
			if err != nil {
				t.Fatal(err)
			}
			if result.Finished != tt.finished || result.NextSinceTS != base+1 {
				t.Fatalf("result = %+v, want finished=%t with unchanged cursor", result, tt.finished)
			}
			if tt.webhookID == "" {
				if result.WebhookID != nil {
					t.Fatalf("unexpected webhook ID: %v", result.WebhookID)
				}
			} else if result.WebhookID == nil || *result.WebhookID != tt.webhookID {
				t.Fatalf("result = %+v, want selected webhook ID preserved", result)
			}
			// Ending trace polling must not synthesize a successful execution event.
			if result.Events == nil || len(result.Events) != 0 {
				t.Fatalf("events = %#v, want an empty non-nil slice", result.Events)
			}
		})
	}
}

// TestPollWebhookTraceWithoutACursorStartsAtTheNewestRun pins the two questions a poll can ask.
//
// "No cursor" is an operator opening the panel: the run they want is the last one. "A cursor" is
// a walk continuing from where it stopped. Answering the first one by walking forward from zero
// returned the oldest run the store still held - and nothing in the answer said so, so a reader
// looking at yesterday's failure believed it was last night's.
func TestPollWebhookTraceWithoutACursorStartsAtTheNewestRun(t *testing.T) {
	base := recentWebhookTraceBase()
	olderKey := strconv.FormatFloat(base, 'f', -1, 64)
	middleKey := strconv.FormatFloat(base+10, 'f', -1, 64)
	newestKey := strconv.FormatFloat(base+20, 'f', -1, 64)
	store := webhookTraceStore{Webhooks: map[string]webhookTraceRun{
		olderKey: {StartTS: base, Events: []map[string]any{
			{"ts": base + 1, "event": "finished", "data": map[string]any{"success": false}},
		}},
		middleKey: {StartTS: base + 10, Events: []map[string]any{
			{"ts": base + 11, "event": "finished", "data": map[string]any{"success": false}},
		}},
		newestKey: {StartTS: base + 20, IsTest: true, Events: []map[string]any{
			{"ts": base + 21, "event": "finished", "data": map[string]any{"success": true}},
		}},
	}}
	raw, err := json.Marshal(store)
	if err != nil {
		t.Fatal(err)
	}

	discovery, err := pollWebhookTrace(string(raw), 0, "")
	if err != nil {
		t.Fatal(err)
	}
	if discovery.WebhookID == nil || *discovery.WebhookID != encodeWebhookID(newestKey) || discovery.NextSinceTS != base+20 {
		t.Fatalf("first read = %+v, want the newest run as an empty-id discovery step", discovery)
	}
	if len(discovery.Events) != 0 {
		t.Fatalf("first read = %+v, want no events before the run was selected", discovery)
	}

	// Step two: the id from step one addresses that run, and the cursor it came with reaches
	// events that are strictly older than nothing - the run's own events.
	poll, err := pollWebhookTrace(string(raw), discovery.NextSinceTS, *discovery.WebhookID)
	if err != nil {
		t.Fatal(err)
	}
	if poll.WebhookID == nil || *poll.WebhookID != *discovery.WebhookID {
		t.Fatalf("second step = %+v, want the selected run echoed back", poll)
	}
	if len(poll.Events) != 1 || !poll.IsTest {
		t.Fatalf("second step = %+v, want that run's one event and its test mark", poll)
	}

	// A cursor still walks forward: this is what a refresh means once a run is on screen.
	walk, err := pollWebhookTrace(string(raw), base+10, "")
	if err != nil {
		t.Fatal(err)
	}
	if walk.WebhookID == nil || *walk.WebhookID != encodeWebhookID(newestKey) || walk.NextSinceTS != base+20 {
		t.Fatalf("walk from the middle run = %+v, want the next run after the cursor", walk)
	}

	// A cursor at or past the last run walks off the end: "the newest run" and "the run after
	// my cursor" agree on this fixture only until the cursor is the last one, and answering the
	// second question with the first one is precisely the bug this file is about.
	past, err := pollWebhookTrace(string(raw), base+20, "")
	if err != nil {
		t.Fatal(err)
	}
	if past.WebhookID != nil || past.Finished || len(past.Events) != 0 || past.NextSinceTS != base+20 {
		t.Fatalf("walk from the last run = %+v, want no run and an unchanged cursor", past)
	}

	// And an explicitly named older run is still readable - "newest by default" is not
	// "oldest is gone".
	older, err := pollWebhookTrace(string(raw), base, encodeWebhookID(olderKey))
	if err != nil {
		t.Fatal(err)
	}
	if len(older.Events) != 1 || older.NextSinceTS != base+1 {
		t.Fatalf("older run = %+v, want its own event", older)
	}
}

// TestPollWebhookTraceWithoutACursorAndNoRuns stays quiet instead of inventing a run.
func TestPollWebhookTraceWithoutACursorAndNoRuns(t *testing.T) {
	for _, raw := range []string{"", " \n", `{"webhooks":{}}`} {
		result, err := pollWebhookTrace(raw, 0, "")
		if err != nil {
			t.Fatalf("raw %q: %v", raw, err)
		}
		if result.WebhookID != nil || result.Finished || len(result.Events) != 0 || result.NextSinceTS != 0 {
			t.Fatalf("raw %q = %+v, want an empty answer with no run named", raw, result)
		}
	}
}

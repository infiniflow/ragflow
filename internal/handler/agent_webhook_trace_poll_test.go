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
	"testing"
)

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
			store := webhookTraceStore{Webhooks: map[string]webhookTraceRun{
				"50": {StartTS: 50, Events: []map[string]any{
					{"ts": 51, "event": "message"},
					{"ts": 52, "event": "finished", "data": map[string]any{"success": outcome.success}},
					{"ts": 53, "event": "message", "data": map[string]any{"content": "late"}},
				}},
			}}
			raw, err := json.Marshal(store)
			if err != nil {
				t.Fatal(err)
			}
			id := encodeWebhookID("50")
			first, err := pollWebhookTrace(string(raw), 50, id)
			if err != nil || !first.Finished || len(first.Events) != 2 || first.NextSinceTS != 52 {
				t.Fatalf("first poll = %+v, error = %v", first, err)
			}
			data := first.Events[1]["data"].(map[string]any)
			if data["success"] != outcome.success {
				t.Fatalf("terminal outcome = %#v, want success=%t", data, outcome.success)
			}
			for _, cursor := range []float64{first.NextSinceTS, 60} {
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
	raw := `{"webhooks":{"50":{"start_ts":50,"events":[{"ts":51,"event":"message"}]}}}`
	result, err := pollWebhookTrace(raw, 51, encodeWebhookID("50"))
	if err != nil || result.Finished || result.NextSinceTS != 51 || result.Events == nil || len(result.Events) != 0 {
		t.Fatalf("active run = %+v, error = %v, want unfinished with no new events", result, err)
	}
}

// TestPollWebhookTraceMissingRun distinguishes waiting for a trigger from losing an already selected trace.
func TestPollWebhookTraceMissingRun(t *testing.T) {
	id := encodeWebhookID("50")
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
		{"another run remains", `{"webhooks":{"60":{"start_ts":60,"events":[]}}}`, id, true},
		{"selected run still active", `{"webhooks":{"50":{"start_ts":50,"events":[]}}}`, id, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := pollWebhookTrace(tt.raw, 51, tt.webhookID)
			if err != nil {
				t.Fatal(err)
			}
			if result.Finished != tt.finished || result.NextSinceTS != 51 {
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
	store := webhookTraceStore{Webhooks: map[string]webhookTraceRun{
		"50": {StartTS: 50, Events: []map[string]any{
			{"ts": 51, "event": "finished", "data": map[string]any{"success": false}},
		}},
		"60": {StartTS: 60, Events: []map[string]any{
			{"ts": 61, "event": "finished", "data": map[string]any{"success": false}},
		}},
		"70": {StartTS: 70, IsTest: true, Events: []map[string]any{
			{"ts": 71, "event": "finished", "data": map[string]any{"success": true}},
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
	if discovery.WebhookID == nil || *discovery.WebhookID != encodeWebhookID("70") || discovery.NextSinceTS != 70 {
		t.Fatalf("first read = %+v, want the newest run (70) as an empty-id discovery step", discovery)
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
	walk, err := pollWebhookTrace(string(raw), 60, "")
	if err != nil {
		t.Fatal(err)
	}
	if walk.WebhookID == nil || *walk.WebhookID != encodeWebhookID("70") || walk.NextSinceTS != 70 {
		t.Fatalf("walk from 60 = %+v, want the next run after the cursor", walk)
	}

	// A cursor at or past the last run walks off the end: "the newest run" and "the run after
	// my cursor" agree on this fixture only until the cursor is the last one, and answering the
	// second question with the first one is precisely the bug this file is about.
	past, err := pollWebhookTrace(string(raw), 70, "")
	if err != nil {
		t.Fatal(err)
	}
	if past.WebhookID != nil || past.Finished || len(past.Events) != 0 || past.NextSinceTS != 70 {
		t.Fatalf("walk from the last run = %+v, want no run and an unchanged cursor", past)
	}

	// And an explicitly named older run is still readable - "newest by default" is not
	// "oldest is gone".
	older, err := pollWebhookTrace(string(raw), 50, encodeWebhookID("50"))
	if err != nil {
		t.Fatal(err)
	}
	if len(older.Events) != 1 || older.NextSinceTS != 51 {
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

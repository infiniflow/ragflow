// Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package handler

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
)

const webhookIDSecret = "webhook_id_secret"

type webhookTracePoll struct {
	WebhookID   *string          `json:"webhook_id"`
	Events      []map[string]any `json:"events"`
	NextSinceTS float64          `json:"next_since_ts"`
	Finished    bool             `json:"finished"`
	// IsTest says who triggered the run. The panel shows the same event list
	// either way, but "the operator pressed Test" and "a customer's system did"
	// are different facts and the reader must not have to guess.
	IsTest bool `json:"is_test"`
}

type webhookTraceStore struct {
	Webhooks map[string]webhookTraceRun `json:"webhooks"`
}

type webhookTraceRun struct {
	StartTS float64          `json:"start_ts"`
	Events  []map[string]any `json:"events"`
	// IsTest is written with the first event of the run and never changes.
	IsTest bool `json:"is_test"`
}

// parseWebhookSinceTS parses an optional finite timestamp cursor.
func parseWebhookSinceTS(raw string) (float64, bool) {
	if strings.TrimSpace(raw) == "" {
		return 0, false
	}
	value, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
		return 0, false
	}
	return value, true
}

// pollWebhookTrace advances one webhook trace polling step.
// Missing data ends polling for a selected run without implying execution success.
func pollWebhookTrace(raw string, sinceTS float64, webhookID string) (webhookTracePoll, error) {
	empty := newWebhookTracePoll(nil, sinceTS, false, false)
	var store webhookTraceStore
	if strings.TrimSpace(raw) != "" {
		if err := json.Unmarshal([]byte(raw), &store); err != nil {
			return webhookTracePoll{}, fmt.Errorf("decode webhook trace: %w", err)
		}
	}
	if webhookID == "" {
		// Two questions end up here, and the cursor is what tells them apart:
		//   since_ts == 0 -> "how did the last run go" (a first read)
		//   since_ts >  0 -> "what came after this"    (a refresh)
		// Walking forward from zero answered the first question with the *oldest* run still in
		// the store, which on a busy canvas is a run from yesterday - and nothing in the answer
		// said so. A caller that sends no since_ts at all never reaches this function: the
		// handler answers it with a cursor from now, which is a third question ("a live tail")
		// with a spelling of its own.
		startKey, startTS, ok := latestWebhookTraceRun(store.Webhooks)
		if sinceTS > 0 {
			startKey, startTS, ok = nextWebhookTraceRun(store.Webhooks, sinceTS)
		}
		if !ok {
			return empty, nil
		}
		encodedID := encodeWebhookID(startKey)
		run := store.Webhooks[startKey]
		return newWebhookTracePoll(&encodedID, startTS, false, run.IsTest), nil
	}

	realID, ok := decodeWebhookID(webhookID, store.Webhooks)
	if !ok {
		return newWebhookTracePoll(&webhookID, sinceTS, true, false), nil
	}
	return collectWebhookTraceEvents(store.Webhooks[realID], sinceTS, webhookID), nil
}

// newWebhookTracePoll keeps empty event lists serialized as [] instead of null.
func newWebhookTracePoll(webhookID *string, nextSinceTS float64, finished, isTest bool) webhookTracePoll {
	return webhookTracePoll{
		WebhookID:   webhookID,
		Events:      make([]map[string]any, 0),
		NextSinceTS: nextSinceTS,
		Finished:    finished,
		IsTest:      isTest,
	}
}

// nextWebhookTraceRun selects the earliest run that started after the cursor.
func nextWebhookTraceRun(webhooks map[string]webhookTraceRun, sinceTS float64) (string, float64, bool) {
	var selectedKey string
	var selectedTS float64
	found := false
	for startKey := range webhooks {
		startTS, err := strconv.ParseFloat(startKey, 64)
		if err != nil || startTS <= sinceTS || (found && startTS >= selectedTS) {
			continue
		}
		selectedKey, selectedTS, found = startKey, startTS, true
	}
	return selectedKey, selectedTS, found
}

// latestWebhookTraceRun selects the most recent run in the store.
//
// It is what a poll without a cursor means: the store keeps a bounded number of runs
// (webhookTraceMaxRuns), and the one an operator opens the panel to read is the last one.
func latestWebhookTraceRun(webhooks map[string]webhookTraceRun) (string, float64, bool) {
	var selectedKey string
	var selectedTS float64
	found := false
	for startKey := range webhooks {
		startTS, err := strconv.ParseFloat(startKey, 64)
		if err != nil || (found && startTS <= selectedTS) {
			continue
		}
		selectedKey, selectedTS, found = startKey, startTS, true
	}
	return selectedKey, selectedTS, found
}

// encodeWebhookID creates an opaque run cursor. Canvas ownership is checked
// before the cursor is decoded.
func encodeWebhookID(startTS string) string {
	mac := hmac.New(sha256.New, []byte(webhookIDSecret))
	_, _ = mac.Write([]byte(startTS))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// decodeWebhookID resolves an opaque cursor without exposing trace timestamps.
func decodeWebhookID(webhookID string, webhooks map[string]webhookTraceRun) (string, bool) {
	for startTS := range webhooks {
		if hmac.Equal([]byte(encodeWebhookID(startTS)), []byte(webhookID)) {
			return startTS, true
		}
	}
	return "", false
}

// collectWebhookTraceEvents returns only events newer than the supplied cursor.
// Completion depends on the stored terminal event, even when it was already read.
func collectWebhookTraceEvents(run webhookTraceRun, sinceTS float64, webhookID string) webhookTracePoll {
	result := newWebhookTracePoll(&webhookID, sinceTS, false, run.IsTest)
	for _, event := range run.Events {
		eventTS := webhookTraceEventTimestamp(event)
		if eventTS > sinceTS {
			result.Events = append(result.Events, event)
			if eventTS > result.NextSinceTS {
				result.NextSinceTS = eventTS
			}
		}
		if eventType, _ := event["event"].(string); eventType == "finished" {
			result.Finished = true
			break
		}
	}
	return result
}

// webhookTraceEventTimestamp returns zero when an event has no numeric timestamp.
func webhookTraceEventTimestamp(event map[string]any) float64 {
	switch value := event["ts"].(type) {
	case float64:
		return value
	case float32:
		return float64(value)
	case int:
		return float64(value)
	case int64:
		return float64(value)
	case json.Number:
		parsed, _ := value.Float64()
		return parsed
	default:
		return 0
	}
}

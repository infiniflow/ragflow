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

// Who a trace run belongs to, and how much of it is kept.
//
// An Immediately-mode webhook answers before the canvas runs, so for a
// production caller the trace is the only record of what happened. Three
// properties make that record trustworthy:
//
//   - production runs are written at all (they used to be dropped, which made
//     the panel's "nothing recorded" look like "nothing ran");
//   - each run says whether it was a test, so "the operator pressed Test" is
//     never confused with "a customer's system called us";
//   - the store is bounded, so a busy webhook cannot grow one Redis value
//     without limit.

import (
	"context"
	"encoding/json"
	"strconv"
	"sync"
	"testing"
	"time"

	"ragflow/internal/agent/canvas"

	"github.com/alicebob/miniredis/v2"
	goredis "github.com/redis/go-redis/v9"
)

// TestDetachedProductionRunIsTraced pins that an Immediately-mode run is traced
// for both entry points and that each run says which one it was.
func TestDetachedProductionRunIsTraced(t *testing.T) {
	for _, testRun := range []bool{false, true} {
		t.Run("test="+strconv.FormatBool(testRun), func(t *testing.T) {
			path := "/api/v1/agents/c1/webhook"
			if testRun {
				path = "/api/v1/agents/c1/webhook/test"
			}
			cv := makeWebhookCanvas("c1", "u-1", "Webhook", map[string]any{
				"execution_mode": "Immediately",
				"response":       map[string]any{"status": 200},
			})
			loader := &fakeCanvasLoader{
				canvas:     cv,
				events:     []canvas.RunEvent{{Type: "message", Data: `{"content":"done"}`}},
				runStarted: make(chan string, 1),
			}
			h := newWebhookTestAgentHandler(t, loader)
			var mu sync.Mutex
			var events []canvas.RunEvent
			var flags []bool
			done := make(chan struct{})
			h.webhookTraceAppender = func(_ context.Context, _ string, _ time.Time, isTest bool, ev canvas.RunEvent) {
				mu.Lock()
				events = append(events, ev)
				flags = append(flags, isTest)
				if ev.Type == "finished" {
					mu.Unlock()
					select {
					case <-done:
					default:
						close(done)
					}
					return
				}
				mu.Unlock()
			}
			c, w := webhookCtx("POST", path, `{}`, "application/json")

			h.Webhook(c)
			if w.Code != 200 {
				t.Fatalf("status = %d, want the Immediately answer; body=%s", w.Code, w.Body.String())
			}
			select {
			case <-done:
			case <-time.After(2 * time.Second):
				mu.Lock()
				defer mu.Unlock()
				t.Fatalf("no finished event was traced; got %+v", events)
			}

			mu.Lock()
			defer mu.Unlock()
			if len(events) < 2 || events[len(events)-1].Type != "finished" {
				t.Fatalf("traced events = %+v, want message…finished", events)
			}
			for index, flag := range flags {
				if flag != testRun {
					t.Fatalf("event %d is_test = %t, want %t — the reader cannot tell who called",
						index, flag, testRun)
				}
			}
		})
	}
}

// TestAppendWebhookTraceKeepsTheNewestRuns pins the retention bound: the store
// never grows past the cap and it is the oldest runs that go.
func TestAppendWebhookTraceKeepsTheNewestRuns(t *testing.T) {
	mr, err := miniredis.Run()
	if err != nil {
		t.Fatalf("miniredis.Run: %v", err)
	}
	t.Cleanup(mr.Close)
	rdb := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })

	ctx := t.Context()
	base := time.Unix(1_700_000_000, 0)
	total := webhookTraceMaxRuns + 5
	for index := range total {
		start := base.Add(time.Duration(index) * time.Second)
		if err = appendWebhookTraceWithClient(ctx, rdb, "c1", start, false, canvas.RunEvent{
			Type: "message",
		}); err != nil {
			t.Fatalf("append run %d: %v", index, err)
		}
	}

	raw, err := rdb.Get(ctx, "webhook-trace-c1-logs").Result()
	if err != nil {
		t.Fatalf("read trace: %v", err)
	}
	var store webhookTraceStore
	if err = json.Unmarshal([]byte(raw), &store); err != nil {
		t.Fatalf("decode trace: %v", err)
	}
	if len(store.Webhooks) != webhookTraceMaxRuns {
		t.Fatalf("runs = %d, want the cap %d", len(store.Webhooks), webhookTraceMaxRuns)
	}
	// The five oldest runs must be the ones that went.
	for index := 0; index < 5; index++ {
		key := strconv.FormatFloat(float64(base.Add(time.Duration(index)*time.Second).UnixNano())/1e9, 'f', -1, 64)
		if _, kept := store.Webhooks[key]; kept {
			t.Fatalf("run %d survived eviction", index)
		}
	}
	newest := strconv.FormatFloat(float64(base.Add(time.Duration(total-1)*time.Second).UnixNano())/1e9, 'f', -1, 64)
	if _, kept := store.Webhooks[newest]; !kept {
		t.Fatal("the newest run was evicted instead of the oldest")
	}
}

// TestWebhookTracePollReportsWhoTriggeredIt pins the field the panel needs to
// distinguish a test click from a customer call.
func TestWebhookTracePollReportsWhoTriggeredIt(t *testing.T) {
	start := time.Unix(int64(recentWebhookTraceBase()), 0)
	startKey := strconv.FormatFloat(float64(start.UnixNano())/1e9, 'f', -1, 64)
	for _, isTest := range []bool{true, false} {
		raw, err := json.Marshal(webhookTraceStore{Webhooks: map[string]webhookTraceRun{
			startKey: {StartTS: float64(start.UnixNano()) / 1e9, IsTest: isTest},
		}})
		if err != nil {
			t.Fatalf("marshal store: %v", err)
		}
		discovery, err := pollWebhookTrace(string(raw), float64(start.Unix()-1), "")
		if err != nil || discovery.WebhookID == nil {
			t.Fatalf("discovery = %+v, err = %v", discovery, err)
		}
		if discovery.IsTest != isTest {
			t.Fatalf("discovery is_test = %t, want %t", discovery.IsTest, isTest)
		}
		poll, err := pollWebhookTrace(string(raw), float64(start.Unix()-1), *discovery.WebhookID)
		if err != nil {
			t.Fatalf("poll: %v", err)
		}
		if poll.IsTest != isTest {
			t.Fatalf("poll is_test = %t, want %t", poll.IsTest, isTest)
		}
	}
}

// TestPollWebhookTraceDefaultsLegacyTestRunsToTest pins that a run persisted
// before is_test existed is still reported as a test run: those stores held
// test traces only, so an absent field means true while an explicit false stays
// a production run. The legacy payload keeps a wide number to pin that the
// defaulting decode still preserves json.Number.
func TestPollWebhookTraceDefaultsLegacyTestRunsToTest(t *testing.T) {
	start := time.Unix(int64(recentWebhookTraceBase()), 0)
	startTS := float64(start.UnixNano()) / 1e9
	startKey := strconv.FormatFloat(startTS, 'f', -1, 64)
	legacy := `{"webhooks":{"` + startKey + `":{"start_ts":` + startKey +
		`,"events":[{"event":"message","ts":` + startKey + `,"data":{"amount":1e400}}]}}}`
	discovery, err := pollWebhookTrace(legacy, startTS-1, "")
	if err != nil || discovery.WebhookID == nil {
		t.Fatalf("legacy discovery = %+v, err = %v", discovery, err)
	}
	if !discovery.IsTest {
		t.Fatal("legacy discovery is_test = false, want true")
	}
	poll, err := pollWebhookTrace(legacy, startTS-1, *discovery.WebhookID)
	if err != nil {
		t.Fatalf("legacy poll: %v", err)
	}
	if !poll.IsTest {
		t.Fatal("legacy poll is_test = false, want true")
	}
	if len(poll.Events) != 1 {
		t.Fatalf("legacy events = %+v, want 1", poll.Events)
	}
	data, ok := poll.Events[0]["data"].(map[string]any)
	if !ok {
		t.Fatalf("legacy event data = %#v, want an object", poll.Events[0]["data"])
	}
	if amount, ok := data["amount"].(json.Number); !ok || amount.String() != "1e400" {
		t.Fatalf("legacy amount = %#v (%T), want the exact digits", data["amount"], data["amount"])
	}

	explicit := `{"webhooks":{"` + startKey + `":{"start_ts":` + startKey +
		`,"is_test":false,"events":[{"event":"message","ts":` + startKey + `}]}}}`
	discovery, err = pollWebhookTrace(explicit, startTS-1, "")
	if err != nil || discovery.WebhookID == nil {
		t.Fatalf("production discovery = %+v, err = %v", discovery, err)
	}
	if discovery.IsTest {
		t.Fatal("explicit production discovery is_test = true, want false")
	}
	poll, err = pollWebhookTrace(explicit, startTS-1, *discovery.WebhookID)
	if err != nil {
		t.Fatalf("production poll: %v", err)
	}
	if poll.IsTest {
		t.Fatal("explicit production poll is_test = true, want false")
	}
}

// TestAppendWebhookTraceExpiresRunsByAge pins that the key's sliding TTL does
// not extend an individual run forever: appending a new run drops runs whose
// newest event is already outside the ten-minute window, even below the cap.
func TestAppendWebhookTraceExpiresRunsByAge(t *testing.T) {
	mr, err := miniredis.Run()
	if err != nil {
		t.Fatalf("miniredis.Run: %v", err)
	}
	t.Cleanup(mr.Close)
	rdb := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })

	keyOf := func(at time.Time) string {
		return strconv.FormatFloat(float64(at.UnixNano())/1e9, 'f', -1, 64)
	}
	ctx := t.Context()
	now := time.Now()
	oldStart := now.Add(-webhookTraceTTL - time.Minute)
	recentStart := now.Add(-webhookTraceTTL + time.Minute)
	oldKey, recentKey := keyOf(oldStart), keyOf(recentStart)
	oldTS, recentTS := float64(oldStart.UnixNano())/1e9, float64(recentStart.UnixNano())/1e9
	payload, err := json.Marshal(webhookTraceStore{Webhooks: map[string]webhookTraceRun{
		oldKey: {StartTS: oldTS, IsTest: false, Events: []map[string]any{
			{"event": "finished", "ts": oldTS},
		}},
		recentKey: {StartTS: recentTS, IsTest: false, Events: []map[string]any{
			{"event": "finished", "ts": recentTS},
		}},
	}})
	if err != nil {
		t.Fatalf("marshal seed store: %v", err)
	}
	if err = rdb.Set(ctx, "webhook-trace-c1-logs", payload, 0).Err(); err != nil {
		t.Fatalf("seed store: %v", err)
	}

	if err = appendWebhookTraceWithClient(ctx, rdb, "c1", now, false, canvas.RunEvent{
		Type: "message",
	}); err != nil {
		t.Fatalf("append current run: %v", err)
	}
	raw, err := rdb.Get(ctx, "webhook-trace-c1-logs").Result()
	if err != nil {
		t.Fatalf("read trace: %v", err)
	}
	store, err := decodeWebhookTraceStore([]byte(raw))
	if err != nil {
		t.Fatalf("decode trace: %v", err)
	}
	if _, kept := store.Webhooks[oldKey]; kept {
		t.Fatal("run outside the ten-minute window survived a later append")
	}
	if _, kept := store.Webhooks[recentKey]; !kept {
		t.Fatal("run inside the ten-minute window was evicted by age")
	}
	if _, kept := store.Webhooks[keyOf(now)]; !kept {
		t.Fatal("the current run was not stored")
	}
}

// TestPollWebhookTraceHidesExpiredRuns pins the readability window at read
// time, not only at append time: run A's last event at minute 0 survives a run
// B append at minute 9 because it is still inside the window then, and the
// shared key's TTL moves to minute 19. A poll at minute 11 must still drop A
// before discovery and before a named lookup, while B remains readable.
func TestPollWebhookTraceHidesExpiredRuns(t *testing.T) {
	keyOf := func(at time.Time) string {
		return strconv.FormatFloat(float64(at.UnixNano())/1e9, 'f', -1, 64)
	}
	now := time.Now()
	expiredStart := now.Add(-webhookTraceTTL - time.Minute)
	recentStart := now.Add(-2 * time.Minute)
	expiredKey, recentKey := keyOf(expiredStart), keyOf(recentStart)
	expiredTS, recentTS := float64(expiredStart.UnixNano())/1e9, float64(recentStart.UnixNano())/1e9
	expiredRun := webhookTraceRun{StartTS: expiredTS, Events: []map[string]any{
		{"event": "finished", "ts": expiredTS, "data": map[string]any{"old": true}},
	}}
	recentRun := webhookTraceRun{StartTS: recentTS, Events: []map[string]any{
		{"event": "finished", "ts": recentTS, "data": map[string]any{"fresh": true}},
	}}

	onlyExpired, err := json.Marshal(webhookTraceStore{Webhooks: map[string]webhookTraceRun{
		expiredKey: expiredRun,
	}})
	if err != nil {
		t.Fatalf("marshal expired store: %v", err)
	}
	discovery, err := pollWebhookTrace(string(onlyExpired), 0, "")
	if err != nil {
		t.Fatalf("poll only-expired store: %v", err)
	}
	if discovery.WebhookID != nil {
		t.Fatalf("discovery returned expired run %q, want none", *discovery.WebhookID)
	}

	store, err := json.Marshal(webhookTraceStore{Webhooks: map[string]webhookTraceRun{
		expiredKey: expiredRun,
		recentKey:  recentRun,
	}})
	if err != nil {
		t.Fatalf("marshal mixed store: %v", err)
	}
	expiredPoll, err := pollWebhookTrace(string(store), expiredTS-1, encodeWebhookID(expiredKey))
	if err != nil {
		t.Fatalf("poll expired named run: %v", err)
	}
	if len(expiredPoll.Events) != 0 {
		t.Fatalf("expired named poll events = %+v, want none", expiredPoll.Events)
	}
	discovery, err = pollWebhookTrace(string(store), 0, "")
	if err != nil || discovery.WebhookID == nil {
		t.Fatalf("discovery over mixed store = %+v, err = %v", discovery, err)
	}
	if *discovery.WebhookID != encodeWebhookID(recentKey) {
		t.Fatal("discovery did not select the recent run")
	}
	recentPoll, err := pollWebhookTrace(string(store), recentTS-1, *discovery.WebhookID)
	if err != nil {
		t.Fatalf("poll recent run: %v", err)
	}
	if len(recentPoll.Events) != 1 || !recentPoll.Finished {
		t.Fatalf("recent poll = %+v, want one finished event", recentPoll)
	}
}

// TestAppendWebhookTraceKeepsAnUnfinishedRun pins that the cap is spent on runs
// that already have their outcome: an Immediately-mode caller is answered
// before the canvas starts, so while a run is still going its trace is the only
// record of it. Twenty newer finished runs must evict finished ones instead.
func TestAppendWebhookTraceKeepsAnUnfinishedRun(t *testing.T) {
	mr, err := miniredis.Run()
	if err != nil {
		t.Fatalf("miniredis.Run: %v", err)
	}
	t.Cleanup(mr.Close)
	rdb := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })

	ctx := t.Context()
	base := time.Unix(1_700_000_000, 0)
	active := base
	if err = appendWebhookTraceWithClient(ctx, rdb, "c1", active, false, canvas.RunEvent{
		Type: "message",
	}); err != nil {
		t.Fatalf("append active run: %v", err)
	}
	for index := 1; index <= webhookTraceMaxRuns; index++ {
		start := base.Add(time.Duration(index) * time.Second)
		if err = appendWebhookTraceWithClient(ctx, rdb, "c1", start, false, canvas.RunEvent{
			Type: "finished",
		}); err != nil {
			t.Fatalf("append finished run %d: %v", index, err)
		}
	}

	raw, err := rdb.Get(ctx, "webhook-trace-c1-logs").Result()
	if err != nil {
		t.Fatalf("read trace: %v", err)
	}
	var store webhookTraceStore
	if err = json.Unmarshal([]byte(raw), &store); err != nil {
		t.Fatalf("decode trace: %v", err)
	}
	if len(store.Webhooks) != webhookTraceMaxRuns {
		t.Fatalf("runs = %d, want the cap %d", len(store.Webhooks), webhookTraceMaxRuns)
	}
	activeKey := strconv.FormatFloat(float64(active.UnixNano())/1e9, 'f', -1, 64)
	run, kept := store.Webhooks[activeKey]
	if !kept {
		t.Fatal("the run that had not finished yet was evicted")
	}
	if len(run.Events) != 1 {
		t.Fatalf("active run events = %+v, want its one event", run.Events)
	}
}

// TestDetachedOutcomeTraceOutlivesTheRunContext pins that the last write of a
// run does not inherit the cancellation that ended it: a deadline that fired
// just before the write must not also erase the record of the outcome.
func TestDetachedOutcomeTraceOutlivesTheRunContext(t *testing.T) {
	cv := makeWebhookCanvas("c1", "u-1", "Webhook", nil)
	h := newWebhookTestAgentHandler(t, &fakeCanvasLoader{canvas: cv})
	var mu sync.Mutex
	var live []bool
	h.webhookTraceAppender = func(ctx context.Context, _ string, _ time.Time, _ bool, _ canvas.RunEvent) {
		mu.Lock()
		live = append(live, ctx.Err() == nil)
		mu.Unlock()
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	h.appendWebhookOutcomeTrace(ctx, cv.ID, time.Unix(1_700_000_000, 0), false, "task-1", nil, true)

	mu.Lock()
	defer mu.Unlock()
	if len(live) != 1 {
		t.Fatalf("trace writes = %d, want the finished marker written once", len(live))
	}
	if !live[0] {
		t.Fatal("the outcome trace inherited the run's cancellation")
	}
}

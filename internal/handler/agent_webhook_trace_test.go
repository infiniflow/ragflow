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
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	goredis "github.com/redis/go-redis/v9"

	"ragflow/internal/agent/canvas"
	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/permission"
	"ragflow/internal/permission/testsupport"
	"ragflow/internal/service"
)

type webhookTraceResponseData struct {
	WebhookID   *string          `json:"webhook_id"`
	Events      []map[string]any `json:"events"`
	NextSinceTS float64          `json:"next_since_ts"`
	Finished    bool             `json:"finished"`
}

type webhookTraceResponse struct {
	Code    int                       `json:"code"`
	Data    *webhookTraceResponseData `json:"data"`
	Message string                    `json:"message"`
}

// newWebhookTraceTestHandler wires ownership storage and miniredis for HTTP tests.
func newWebhookTraceTestHandler(t *testing.T) (*AgentHandler, *goredis.Client) {
	t.Helper()
	gin.SetMode(gin.TestMode)

	db := setupHandlerAgentsTestDB(t)
	originalDB := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = originalDB })
	if err := testsupport.PrepareEnterprisePermissionFixture(db, "u1", "u1"); err != nil {
		t.Fatalf("prepare webhook trace permission fixture: %v", err)
	}
	if err := db.Create(&entity.UserCanvas{ID: "c1", UserID: "u1", Title: sptr("Test")}).Error; err != nil {
		t.Fatalf("create agent: %v", err)
	}

	mr, err := miniredis.Run()
	if err != nil {
		t.Fatalf("miniredis.Run: %v", err)
	}
	t.Cleanup(mr.Close)
	rdb := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })

	ctx := t.Context()
	h := NewAgentHandler(ctx, service.NewAgentService(), nil).
		WithRedisGetter(func(_ context.Context, key string) (string, error) {
			value, getErr := rdb.Get(ctx, key).Result()
			if errors.Is(getErr, goredis.Nil) {
				return "", nil
			}
			return value, getErr
		})
	return h, rdb
}

// requestWebhookTrace invokes the real Gin handler and decodes its envelope.
func requestWebhookTrace(t *testing.T, h *AgentHandler, canvasID, userID string, query url.Values) webhookTraceResponse {
	t.Helper()
	path := "/api/v1/agents/" + canvasID + "/webhook/logs"
	if encoded := query.Encode(); encoded != "" {
		path += "?" + encoded
	}
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("GET", path, nil)
	var user entity.User
	if err := dao.DB.Where("id = ?", userID).FirstOrCreate(&user, entity.User{ID: userID}).Error; err != nil {
		t.Fatalf("ensure webhook trace caller: %v", err)
	}
	if err := testsupport.PrepareEnterprisePermissionFixture(dao.DB, "u1", userID, "u1"); err != nil {
		t.Fatalf("prepare webhook trace caller permission: %v", err)
	}
	c.Request = c.Request.WithContext(permission.WithIdentity(c.Request.Context(),
		userID, "u1",
	))
	c.Set("user", &entity.User{ID: userID})
	c.Set("user_id", userID)
	c.Params = gin.Params{{Key: "canvas_id", Value: canvasID}}

	h.GetAgentWebhookLogs(c)

	var response webhookTraceResponse
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode response: %v; body=%s", err, w.Body.String())
	}
	return response
}

// seedWebhookTrace writes the same Redis shape produced by appendWebhookTrace.
func seedWebhookTrace(t *testing.T, rdb *goredis.Client, canvasID string, webhooks map[string]any) {
	t.Helper()
	payload, err := json.Marshal(map[string]any{"webhooks": webhooks})
	if err != nil {
		t.Fatalf("marshal trace: %v", err)
	}
	if err = rdb.Set(t.Context(), "webhook-trace-"+canvasID+"-logs", payload, 0).Err(); err != nil {
		t.Fatalf("seed trace: %v", err)
	}
}

// TestAppendWebhookTracePersistsReadableEvents covers sequential appends and polling.
func TestAppendWebhookTracePersistsReadableEvents(t *testing.T) {
	mr, err := miniredis.Run()
	if err != nil {
		t.Fatalf("miniredis.Run: %v", err)
	}
	t.Cleanup(mr.Close)
	rdb := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })

	ctx := t.Context()
	start := time.Unix(1_700_000_000, 0)
	if err = appendWebhookTraceWithClient(ctx, rdb, "c1", start, false, canvas.RunEvent{
		Type:      "message",
		Data:      `{"content":"hello"}`,
		SessionID: "task-1",
	}); err != nil {
		t.Fatalf("append message trace: %v", err)
	}
	if err = appendWebhookTraceWithClient(ctx, rdb, "c1", start, false, canvas.RunEvent{
		Type: "finished",
		Data: `{"success":true}`,
	}); err != nil {
		t.Fatalf("append finished trace: %v", err)
	}

	const key = "webhook-trace-c1-logs"
	raw, err := rdb.Get(ctx, key).Result()
	if err != nil {
		t.Fatalf("read persisted trace: %v", err)
	}
	sinceTS := float64(start.Unix() - 1)
	discovery, err := pollWebhookTrace(raw, sinceTS, "")
	if err != nil || discovery.WebhookID == nil {
		t.Fatalf("discover persisted trace: result=%+v err=%v", discovery, err)
	}
	poll, err := pollWebhookTrace(raw, sinceTS, *discovery.WebhookID)
	if err != nil {
		t.Fatalf("poll persisted trace: %v", err)
	}
	if len(poll.Events) != 2 || poll.Events[0]["event"] != "message" || poll.Events[1]["event"] != "finished" {
		t.Fatalf("persisted events = %+v, want message and finished", poll.Events)
	}
	if !poll.Finished {
		t.Fatal("persisted trace should be finished")
	}
	if ttl := mr.TTL(key); ttl != webhookTraceTTL {
		t.Fatalf("trace TTL = %s, want 10m0s", ttl)
	}
}

// TestAppendWebhookTracePreservesConcurrentRuns covers overlapping runs on one agent key.
func TestAppendWebhookTracePreservesConcurrentRuns(t *testing.T) {
	mr, err := miniredis.Run()
	if err != nil {
		t.Fatalf("miniredis.Run: %v", err)
	}
	t.Cleanup(mr.Close)
	rdb := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })

	// Below the retention cap on purpose: this test is about overlapping writers,
	// not about eviction (see TestAppendWebhookTraceKeepsTheNewestRuns).
	const runCount = 12
	ctx := t.Context()
	errorsByRun := make(chan error, runCount)
	var wg sync.WaitGroup
	for index := range runCount {
		wg.Add(1)
		go func() {
			defer wg.Done()
			start := time.Unix(1_700_000_000, int64(index)*int64(time.Millisecond))
			errorsByRun <- appendWebhookTraceWithClient(ctx, rdb, "c1", start, false, canvas.RunEvent{
				Type:      "message",
				SessionID: "task-" + strconv.Itoa(index),
			})
		}()
	}
	wg.Wait()
	close(errorsByRun)
	for appendErr := range errorsByRun {
		if appendErr != nil {
			t.Fatalf("append concurrent trace: %v", appendErr)
		}
	}

	const key = "webhook-trace-c1-logs"
	raw, err := rdb.Get(ctx, key).Result()
	if err != nil {
		t.Fatalf("read concurrent trace: %v", err)
	}
	var persisted webhookTraceStore
	if err = json.Unmarshal([]byte(raw), &persisted); err != nil {
		t.Fatalf("decode concurrent trace: %v", err)
	}
	if got := len(persisted.Webhooks); got != runCount {
		t.Fatalf("persisted runs = %d, want %d", got, runCount)
	}
	for runID, run := range persisted.Webhooks {
		if len(run.Events) != 1 {
			t.Errorf("run %s events = %d, want 1", runID, len(run.Events))
		}
	}
	if ttl := mr.TTL(key); ttl != webhookTraceTTL {
		t.Fatalf("trace TTL = %s, want 10m0s", ttl)
	}
}

// TestAppendWebhookTraceOrdersConcurrentEvents protects incremental polling cursors.
func TestAppendWebhookTraceOrdersConcurrentEvents(t *testing.T) {
	mr, err := miniredis.Run()
	if err != nil {
		t.Fatalf("miniredis.Run: %v", err)
	}
	t.Cleanup(mr.Close)
	rdb := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })

	const eventCount = 32
	ctx := t.Context()
	start := time.Unix(1_700_000_000, 0)
	errorsByEvent := make(chan error, eventCount)
	var wg sync.WaitGroup
	for index := range eventCount {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errorsByEvent <- appendWebhookTraceWithClient(ctx, rdb, "c1", start, false, canvas.RunEvent{
				Type:      "message",
				SessionID: "task-" + strconv.Itoa(index),
			})
		}()
	}
	wg.Wait()
	close(errorsByEvent)
	for appendErr := range errorsByEvent {
		if appendErr != nil {
			t.Fatalf("append concurrent event: %v", appendErr)
		}
	}

	raw, err := rdb.Get(ctx, "webhook-trace-c1-logs").Result()
	if err != nil {
		t.Fatalf("read concurrent events: %v", err)
	}
	var persisted webhookTraceStore
	if err = json.Unmarshal([]byte(raw), &persisted); err != nil {
		t.Fatalf("decode concurrent events: %v", err)
	}
	runID := strconv.FormatFloat(float64(start.UnixNano())/1e9, 'f', -1, 64)
	events := persisted.Webhooks[runID].Events
	if len(events) != eventCount {
		t.Fatalf("persisted events = %d, want %d", len(events), eventCount)
	}
	previousTimestamp := float64(0)
	for index, event := range events {
		timestamp := webhookTraceEventTimestamp(event)
		if timestamp <= previousTimestamp {
			t.Fatalf("event %d timestamp = %v, want greater than %v", index, timestamp, previousTimestamp)
		}
		previousTimestamp = timestamp
	}
}

// TestGetAgentWebhookLogsPollsTraceIncrementally covers the complete UI poll flow.
func TestGetAgentWebhookLogsPollsTraceIncrementally(t *testing.T) {
	h, rdb := newWebhookTraceTestHandler(t)

	before := float64(time.Now().UnixNano()) / 1e9
	initial := requestWebhookTrace(t, h, "c1", "u1", url.Values{})
	after := float64(time.Now().UnixNano()) / 1e9
	if initial.Code != int(common.CodeSuccess) || initial.Data == nil {
		t.Fatalf("initial response = %+v", initial)
	}
	if initial.Data.WebhookID != nil || len(initial.Data.Events) != 0 || initial.Data.Finished {
		t.Fatalf("initial data = %+v, want empty unfinished cursor", initial.Data)
	}
	if initial.Data.NextSinceTS < before || initial.Data.NextSinceTS > after {
		t.Fatalf("initial next_since_ts = %f, want between %f and %f", initial.Data.NextSinceTS, before, after)
	}

	startTS := initial.Data.NextSinceTS + 1
	messageTS := startTS + 1
	finishedTS := startTS + 2
	trailingTS := startTS + 3
	startKey := strconv.FormatFloat(startTS, 'f', -1, 64)
	laterKey := strconv.FormatFloat(startTS+10, 'f', -1, 64)
	seedWebhookTrace(t, rdb, "c1", map[string]any{
		laterKey: map[string]any{
			"start_ts": startTS + 10,
			"events":   []any{},
		},
		startKey: map[string]any{
			"start_ts": startTS,
			"events": []any{
				map[string]any{
					"ts":      messageTS,
					"event":   "message",
					"data":    map[string]any{"content": "done"},
					"task_id": "task-1",
				},
				map[string]any{
					"ts":    finishedTS,
					"event": "finished",
					"data":  map[string]any{"success": true},
				},
				map[string]any{
					"ts":    trailingTS,
					"event": "message",
					"data":  map[string]any{"content": "late"},
				},
			},
		},
	})

	discovery := requestWebhookTrace(t, h, "c1", "u1", url.Values{
		"since_ts": {strconv.FormatFloat(initial.Data.NextSinceTS, 'f', -1, 64)},
	})
	if discovery.Data == nil || discovery.Data.WebhookID == nil {
		t.Fatalf("discovery data = %+v, want webhook id", discovery.Data)
	}
	if discovery.Data.NextSinceTS != startTS || len(discovery.Data.Events) != 0 || discovery.Data.Finished {
		t.Fatalf("discovery data = %+v, want earliest run cursor", discovery.Data)
	}

	poll := requestWebhookTrace(t, h, "c1", "u1", url.Values{
		"since_ts":   {strconv.FormatFloat(initial.Data.NextSinceTS, 'f', -1, 64)},
		"webhook_id": {*discovery.Data.WebhookID},
	})
	if poll.Data == nil ||
		len(poll.Data.Events) != 2 ||
		poll.Data.Events[1]["event"] != "finished" ||
		!poll.Data.Finished {
		t.Fatalf("poll data = %+v, want two events and finished", poll.Data)
	}
	if poll.Data.NextSinceTS != finishedTS {
		t.Errorf("poll next_since_ts = %f, want %f", poll.Data.NextSinceTS, finishedTS)
	}
	messageData, ok := poll.Data.Events[0]["data"].(map[string]any)
	if !ok {
		t.Fatalf("message data = %T, want object", poll.Data.Events[0]["data"])
	}
	if content, _ := messageData["content"].(string); content != "done" {
		t.Errorf("message content = %q, want done", content)
	}

	incremental := requestWebhookTrace(t, h, "c1", "u1", url.Values{
		"since_ts":   {strconv.FormatFloat(messageTS, 'f', -1, 64)},
		"webhook_id": {*discovery.Data.WebhookID},
	})
	if incremental.Data == nil || len(incremental.Data.Events) != 1 || incremental.Data.Events[0]["event"] != "finished" {
		t.Fatalf("incremental data = %+v, want only finished event", incremental.Data)
	}
	if !incremental.Data.Finished || incremental.Data.NextSinceTS != finishedTS {
		t.Fatalf("incremental completion = %+v", incremental.Data)
	}
	for _, cursor := range []float64{incremental.Data.NextSinceTS, trailingTS} {
		repeated := requestWebhookTrace(t, h, "c1", "u1", url.Values{
			"since_ts":   {strconv.FormatFloat(cursor, 'f', -1, 64)},
			"webhook_id": {*discovery.Data.WebhookID},
		})
		if repeated.Code != int(common.CodeSuccess) || repeated.Data == nil || !repeated.Data.Finished {
			t.Fatalf("repeat at %f = %+v, want completed trace", cursor, repeated)
		}
		if repeated.Data.WebhookID == nil || *repeated.Data.WebhookID != *discovery.Data.WebhookID || repeated.Data.NextSinceTS != cursor {
			t.Fatalf("repeat data = %+v, want unchanged run and cursor", repeated.Data)
		}
		if repeated.Data.Events == nil || len(repeated.Data.Events) != 0 {
			t.Fatalf("repeat events = %#v, want no replayed or trailing events", repeated.Data.Events)
		}
	}
}

// TestGetAgentWebhookLogsHandlesMissingAndInvalidState covers empty and stale cursors.
func TestGetAgentWebhookLogsHandlesMissingAndInvalidState(t *testing.T) {
	h, rdb := newWebhookTraceTestHandler(t)

	missing := requestWebhookTrace(t, h, "c1", "u1", url.Values{"since_ts": {"42"}})
	if missing.Data == nil || missing.Data.WebhookID != nil || missing.Data.NextSinceTS != 42 || missing.Data.Finished {
		t.Fatalf("missing trace data = %+v", missing.Data)
	}

	seedWebhookTrace(t, rdb, "c1", map[string]any{
		"50": map[string]any{"start_ts": 50, "events": []any{}},
	})
	forged := requestWebhookTrace(t, h, "c1", "u1", url.Values{
		"since_ts":   {"42"},
		"webhook_id": {"forged-id"},
	})
	if forged.Data == nil || forged.Data.WebhookID == nil || *forged.Data.WebhookID != "forged-id" || !forged.Data.Finished {
		t.Fatalf("forged id data = %+v, want finished invalid cursor", forged.Data)
	}

	invalidSince := requestWebhookTrace(t, h, "c1", "u1", url.Values{"since_ts": {"not-a-number"}})
	if invalidSince.Data == nil || invalidSince.Data.NextSinceTS <= 0 || invalidSince.Data.Finished {
		t.Fatalf("invalid since_ts data = %+v, want a fresh cursor", invalidSince.Data)
	}
}

// TestGetAgentWebhookLogsStopsAfterExpiry checks the lifecycle of an expired selected trace.
func TestGetAgentWebhookLogsStopsAfterExpiry(t *testing.T) {
	h, rdb := newWebhookTraceTestHandler(t)
	base := recentWebhookTraceBase()
	baseKey := strconv.FormatFloat(base, 'f', -1, 64)
	seedWebhookTrace(t, rdb, "c1", map[string]any{
		baseKey: map[string]any{"start_ts": base, "events": []any{}},
	})
	discovery := requestWebhookTrace(t, h, "c1", "u1", url.Values{
		"since_ts": {strconv.FormatFloat(base-1, 'f', -1, 64)},
	})
	if discovery.Data == nil || discovery.Data.WebhookID == nil || discovery.Data.Finished {
		t.Fatalf("discovery = %+v, want an active trace", discovery)
	}
	id := *discovery.Data.WebhookID
	query := url.Values{"since_ts": {baseKey}, "webhook_id": {id}}
	key := "webhook-trace-c1-logs"
	// Expire deterministically without sleeping or changing the wall clock.
	if err := rdb.ExpireAt(t.Context(), key, time.Unix(1, 0)).Err(); err != nil {
		t.Fatal(err)
	}
	if exists, err := rdb.Exists(t.Context(), key).Result(); err != nil || exists != 0 {
		t.Fatalf("trace key exists = %d, err = %v, want expired", exists, err)
	}
	for range 2 {
		poll := requestWebhookTrace(t, h, "c1", "u1", query)
		if poll.Code != int(common.CodeSuccess) || poll.Data == nil {
			t.Fatalf("expired trace response = %+v", poll)
		}
		data := poll.Data
		if !data.Finished || data.WebhookID == nil || *data.WebhookID != id || data.NextSinceTS != base {
			t.Fatalf("expired trace = %+v, want finished with original ID and cursor", data)
		}
		if data.Events == nil || len(data.Events) != 0 {
			t.Fatalf("expired trace events = %#v, want []", data.Events)
		}
	}
}

// TestGetAgentWebhookLogsRedactsRedisFailures covers corrupt data and backend errors.
func TestGetAgentWebhookLogsRedactsRedisFailures(t *testing.T) {
	h, rdb := newWebhookTraceTestHandler(t)
	if err := rdb.Set(t.Context(), "webhook-trace-c1-logs", `{"webhooks":`, 0).Err(); err != nil {
		t.Fatalf("seed corrupt trace: %v", err)
	}

	corrupt := requestWebhookTrace(t, h, "c1", "u1", url.Values{"since_ts": {"0"}})
	if corrupt.Code != int(common.CodeServerError) || corrupt.Message != common.CodeServerError.Message() {
		t.Fatalf("corrupt response = %+v", corrupt)
	}

	h.WithRedisGetter(func(context.Context, string) (string, error) {
		return "", errors.New("redis: connection refused")
	})
	failed := requestWebhookTrace(t, h, "c1", "u1", url.Values{"since_ts": {"0"}})
	if failed.Code != int(common.CodeServerError) || failed.Message != common.CodeServerError.Message() {
		t.Fatalf("redis failure response = %+v", failed)
	}
}

// TestGetAgentWebhookLogsChecksOwnershipBeforeRedis prevents cross-user trace probes.
func TestGetAgentWebhookLogsChecksOwnershipBeforeRedis(t *testing.T) {
	h, _ := newWebhookTraceTestHandler(t)
	redisCalls := 0
	h.WithRedisGetter(func(context.Context, string) (string, error) {
		redisCalls++
		return "", nil
	})

	response := requestWebhookTrace(t, h, "c1", "other-user", url.Values{"since_ts": {"0"}})
	if response.Code != int(common.CodeDataError) || response.Message != "Canvas not found." {
		t.Fatalf("ownership response = %+v", response)
	}
	if redisCalls != 0 {
		t.Fatalf("redis calls = %d, want 0 before ownership succeeds", redisCalls)
	}
}

// TestEncodeWebhookIDUsesStableEncoding pins deterministic cursor output.
func TestEncodeWebhookIDUsesStableEncoding(t *testing.T) {
	const want = "7a7-Rfe0PSB5OwV10qD7SWcmrtbFhfQKTZajRny8STM"
	if got := encodeWebhookID("123.5"); got != want {
		t.Fatalf("encodeWebhookID = %q, want %q", got, want)
	}
}

// TestAppendWebhookTraceKeepsNumbersWiderThanFloat64 pins that a traced payload
// is a JSON document, not a float64 one.
//
// Two things went wrong when both trace paths decoded with json.Unmarshal:
// an ID above 2^53 was rounded on the way back out, and a literal wider than
// float64 (10^400, accepted by the schema) failed to decode at all - so one
// accepted request made every later append and poll for that canvas fail until
// the trace key expired. The read-modify-write has to preserve the digits.
func TestAppendWebhookTraceKeepsNumbersWiderThanFloat64(t *testing.T) {
	mr, err := miniredis.Run()
	if err != nil {
		t.Fatalf("miniredis.Run: %v", err)
	}
	t.Cleanup(mr.Close)
	rdb := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })

	ctx := t.Context()
	start := time.Unix(1_700_000_000, 0)
	wide := "1" + strings.Repeat("0", 400)
	if err = appendWebhookTraceWithClient(ctx, rdb, "c1", start, false, canvas.RunEvent{
		Type: "message",
		Data: `{"order_id":1234567890123456789,"amount":` + wide + `}`,
	}); err != nil {
		t.Fatalf("append wide-number trace: %v", err)
	}
	// A second append is the regression: the first event's numbers have to
	// survive the read-modify-write, or tracing stays broken for the TTL.
	if err = appendWebhookTraceWithClient(ctx, rdb, "c1", start, false, canvas.RunEvent{
		Type: "finished",
		Data: `{"success":true}`,
	}); err != nil {
		t.Fatalf("append after a wide number: %v", err)
	}

	raw, err := rdb.Get(ctx, "webhook-trace-c1-logs").Result()
	if err != nil {
		t.Fatalf("read persisted trace: %v", err)
	}
	sinceTS := float64(start.Unix() - 1)
	poll, err := pollWebhookTrace(raw, sinceTS, encodeWebhookID(strconv.FormatFloat(float64(start.UnixNano())/1e9, 'f', -1, 64)))
	if err != nil {
		t.Fatalf("poll persisted trace: %v", err)
	}
	if len(poll.Events) != 2 {
		t.Fatalf("events = %+v, want 2", poll.Events)
	}
	data, ok := poll.Events[0]["data"].(map[string]any)
	if !ok {
		t.Fatalf("first event data = %#v, want an object", poll.Events[0]["data"])
	}
	if id, ok := data["order_id"].(int64); !ok || id != 1234567890123456789 {
		t.Fatalf("order_id = %#v (%T), want the exact int64", data["order_id"], data["order_id"])
	}
	if amount, ok := data["amount"].(json.Number); !ok || amount.String() != wide {
		t.Fatalf("amount = %#v (%T), want the exact digits", data["amount"], data["amount"])
	}
}

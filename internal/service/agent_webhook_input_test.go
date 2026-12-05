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

// The webhook payload used to travel only as far as the runner root:
// RunAgentWithWebhook stored it as root["webhook_payload"], RunAgent built the
// workflow input from the user input alone, and the Begin component read
// inputs["webhook_payload"] — a key nobody had put there. Every webhook canvas
// whose workflow referenced `begin@body.*` therefore failed with
// "Can't find variable" *after* the run had started successfully (doc/370).
//
// The handler-side test (internal/handler/agent_webhook_workflow_test.go) passes
// `webhook_payload` into Invoke itself, which is exactly why the suite stayed
// green: it reproduced the payload's shape but performed the production step by
// hand. These tests drive the production entry point instead.

package service

import (
	"testing"
	"time"

	"ragflow/internal/agent/canvas"
	"ragflow/internal/dao"
	"ragflow/internal/entity"

	"github.com/redis/go-redis/v9"
)

// TestRunAgentWithWebhookDeliversPayloadToBegin is the regression test for root
// cause A: it runs the real RunAgentWithWebhook → RunAgent → Begin → Message
// chain and asserts the payload arrived, not merely that the call returned.
func TestRunAgentWithWebhookDeliversPayloadToBegin(t *testing.T) {
	testDB := setupServiceTestDB(t)
	if err := testDB.AutoMigrate(
		&entity.UserCanvas{},
		&entity.UserCanvasVersion{},
		&entity.APIToken{},
		&entity.API4Conversation{},
		&entity.TenantModelProvider{},
		&entity.TenantModelInstance{},
		&entity.TenantModel{},
	); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	orig := dao.DB
	dao.DB = testDB
	t.Cleanup(func() { dao.DB = orig })

	dsl := map[string]any{
		"components": map[string]any{
			"begin": map[string]any{
				"obj": map[string]any{
					"component_name": "Begin",
					"params":         map[string]any{"mode": "Webhook"},
				},
				"downstream": []any{"message"},
			},
			"message": map[string]any{
				"obj": map[string]any{
					"component_name": "Message",
					// The references the defect broke: `begin@body.*`,
					// `begin@headers.*` and `begin@query.*` are what the operator
					// types in the canvas, and they are the variables that came
					// back undefined.
					"params": map[string]any{
						"text": "order {{begin@body.order_id}}/{{begin@headers.x-order-id}}/{{begin@query.source}}",
					},
				},
				"upstream": []any{"begin"},
			},
		},
		"path": []any{"begin", "message"},
	}
	makeCanvasWithDSL(t, "canvas-webhook", "user-1", "tenant-1", "v-webhook", dsl)

	tracker, mr := newRunTrackerForTest(t, 30*24*time.Hour)
	cpClient := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = cpClient.Close() })
	cp := canvas.NewKvrocksCheckPointStoreWithClient(cpClient, 30*24*time.Hour)
	svc := NewAgentServiceWithOptions(cp, nil, tracker)

	// The shape internal/handler/agent_webhook.go hands over: the schema-clean
	// sections plus the raw request under "input".
	payload := map[string]any{
		"query":   map[string]any{"source": "erp"},
		"headers": map[string]any{"x-order-id": "A-1001"},
		"body":    map[string]any{"order_id": "A-1001", "amount": 12.5},
		"input": map[string]any{
			"query":        map[string]any{"source": "erp"},
			"headers":      map[string]any{"x-order-id": "A-1001"},
			"body":         map[string]any{"order_id": "A-1001", "amount": 12.5},
			"content_type": "application/json",
		},
	}
	events, err := svc.RunAgentWithWebhook(
		WithAgentSessionID(serviceTestContext(t, "user-1", "tenant-1"), "session-webhook"),
		"canvas-webhook", payload)
	if err != nil {
		t.Fatalf("RunAgentWithWebhook: %v", err)
	}
	messages, waiting, errs, _, done := drainAgentEvents(t, events)
	if len(errs) > 0 {
		t.Fatalf("unexpected error events: %+v", errs)
	}
	if len(waiting) > 0 {
		t.Fatalf("unexpected waiting_for_user events: %+v", waiting)
	}
	if len(messages) != 1 {
		t.Fatalf("expected 1 message event, got %d", len(messages))
	}
	// All three sections, not just body: A dropped the whole payload, and a fix
	// that only forwarded `body` would leave the other two undefined.
	const want = "order A-1001/A-1001/erp"
	if messages[0].Content != want {
		t.Fatalf("message content = %q, want %q — the payload never reached Begin",
			messages[0].Content, want)
	}
	if !done {
		t.Error("missing terminator done event")
	}
}

// TestWorkflowInputFromRootJoinsThePayload pins the join itself, including the
// two properties a naive merge would break: the caller's map must not gain a
// key, and a run without a payload must be byte-identical to the old input.
func TestWorkflowInputFromRootJoinsThePayload(t *testing.T) {
	userInput := map[string]any{"query": "hello"}
	root := map[string]any{"user_input": userInput}

	if got := workflowInputFromRoot(root); got["webhook_payload"] != nil || len(got) != 1 || got["query"] != "hello" {
		t.Fatalf("no payload: got %#v, want the plain input", got)
	}
	if _, leaked := userInput["webhook_payload"]; leaked {
		t.Fatal("the caller's input map was mutated")
	}

	payload := map[string]any{"body": map[string]any{"order_id": "A-1001"}}
	root["webhook_payload"] = payload
	got := workflowInputFromRoot(root)
	joined, ok := got["webhook_payload"].(map[string]any)
	if !ok || joined["body"].(map[string]any)["order_id"] != "A-1001" {
		t.Fatalf("payload not joined: %#v", got)
	}
	if got["query"] != "hello" {
		t.Fatalf("the plain input was dropped: %#v", got)
	}
	// The join writes into the fresh map, not into the one the caller handed to
	// RunAgent: the chat path reuses it (doc/370 §7.2.2).
	if _, leaked := userInput["webhook_payload"]; leaked {
		t.Fatal("the join wrote into the caller's map")
	}
}

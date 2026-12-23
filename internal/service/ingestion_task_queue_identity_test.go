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
	"errors"
	"testing"
	"time"

	"ragflow/internal/common"
	"ragflow/internal/observability"
	"ragflow/internal/permission"
)

func scheduledEventOrNil(rec *recordingEmitter) *common.IngestionLog {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	for i := range rec.events {
		if rec.events[i].Status == common.SCHEDULED {
			ev := rec.events[i]
			return &ev
		}
	}
	return nil
}

func waitForScheduledEvent(t *testing.T, rec *recordingEmitter) common.IngestionLog {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if ev := scheduledEventOrNil(rec); ev != nil {
			return *ev
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("no SCHEDULED lifecycle event emitted within timeout")
	return common.IngestionLog{}
}

// The SCHEDULED event must carry the exact subject the task was published to.
func TestScheduledEventCarriesPublishedQueue(t *testing.T) {
	publisher := &recordingTaskPublisher{}
	rec := &recordingEmitter{}
	svc := newTierTestSvc(t, &fakeTierResolver{tier: common.TierDefault}, publisher)
	svc.eventEmitter = rec

	if _, err := svc.CreateForDocuments(permission.WithIdentity(t.Context(), "user-1", ""), "kb-1", []string{"doc-1"}); err != nil {
		t.Fatalf("CreateForDocuments: %v", err)
	}

	ev := waitForScheduledEvent(t, rec)
	if publisher.subject == "" {
		t.Fatal("test setup: publisher did not record a subject")
	}
	if ev.NatsQueue != publisher.subject {
		t.Fatalf("SCHEDULED NatsQueue = %q, want published subject %q", ev.NatsQueue, publisher.subject)
	}
}

// Injecting the queue must not drop identity values already on the context.
func TestScheduledQueueInjectionPreservesCtxIdentity(t *testing.T) {
	publisher := &recordingTaskPublisher{}
	rec := &recordingEmitter{}
	svc := newTierTestSvc(t, &fakeTierResolver{tier: common.TierDefault}, publisher)
	svc.eventEmitter = rec

	ctx := observability.WithIngestIdentity(
		permission.WithIdentity(t.Context(), "user-1", ""),
		observability.IngestIdentity{
			UserName:     "alice",
			TenantName:   "Acme",
			IngestorName: "ing-7",
			WorkerName:   "worker-3",
		},
	)
	if _, err := svc.CreateForDocuments(ctx, "kb-1", []string{"doc-1"}); err != nil {
		t.Fatalf("CreateForDocuments: %v", err)
	}

	ev := waitForScheduledEvent(t, rec)
	if ev.NatsQueue != publisher.subject {
		t.Fatalf("SCHEDULED NatsQueue = %q, want %q", ev.NatsQueue, publisher.subject)
	}
	if ev.UserName != "alice" || ev.TenantName != "Acme" || ev.IngestorName != "ing-7" || ev.Worker != "worker-3" {
		t.Fatalf("queue injection dropped other identity fields: %+v", ev)
	}
}

// The startup recovery path enqueues from a different call site.
func TestScheduleCreatedTasksEmitsScheduledWithPublishedQueue(t *testing.T) {
	publisher := &recordingTaskPublisher{}
	rec := &recordingEmitter{}
	svc := newTierTestSvc(t, &fakeTierResolver{tier: common.TierDefault}, publisher)
	svc.eventEmitter = rec
	insertTestIngestionTaskWithStatus(t, "task-rec", "user-1", "doc-1", "kb-1", common.CREATED)

	if err := svc.ScheduleCreatedTasks(t.Context()); err != nil {
		t.Fatalf("ScheduleCreatedTasks: %v", err)
	}

	task, err := svc.GetTask(t.Context(), "task-rec")
	if err != nil || task.PipelineLogID == nil || len(publisher.messages) != 1 || publisher.messages[0].RunID != *task.PipelineLogID {
		t.Fatalf("recovery published %+v for task %+v, err=%v", publisher.messages, task, err)
	}
	ev := waitForScheduledEvent(t, rec)
	if ev.NatsQueue != publisher.subject {
		t.Fatalf("recovery SCHEDULED NatsQueue = %q, want %q", ev.NatsQueue, publisher.subject)
	}
}

// A failed publish must not emit a SCHEDULED event at all.
func TestPublishFailureEmitsNoScheduledEvent(t *testing.T) {
	publisher := &recordingTaskPublisher{err: errors.New("publish failed")}
	rec := &recordingEmitter{}
	svc := newTierTestSvc(t, &fakeTierResolver{tier: common.TierDefault}, publisher)
	svc.eventEmitter = rec

	_, _ = svc.CreateForDocuments(permission.WithIdentity(t.Context(), "user-1", ""), "kb-1", []string{"doc-1"})

	if !waitForEmitCount(rec.count, 1) {
		t.Fatalf("expected a CREATED event, got %d", rec.count())
	}
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if ev := scheduledEventOrNil(rec); ev != nil {
			t.Fatalf("SCHEDULED event must not be emitted on publish failure, got %+v", ev)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

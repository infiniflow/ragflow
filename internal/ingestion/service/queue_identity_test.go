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
	"context"
	"sync/atomic"
	"testing"
	"time"

	"ragflow/internal/common"
	"ragflow/internal/entity"
	"ragflow/internal/ingestion/testutil"
	"ragflow/internal/observability"
)

// subjectTaskHandle is a TaskHandle that reports the broker subject the message
// actually arrived on. It intentionally carries no relation to the ingestor's
// configured tier: routing metadata belongs to the message, not the consumer.
type subjectTaskHandle struct {
	msg      common.TaskMessage
	subject  string
	acks     atomic.Int64
	nacks    atomic.Int64
	progress atomic.Int64
}

func (h *subjectTaskHandle) GetMessage() common.TaskMessage { return h.msg }
func (h *subjectTaskHandle) NumDelivered() uint64           { return 1 }
func (h *subjectTaskHandle) MaxDeliver() uint64             { return common.TaskMaxDeliver }
func (h *subjectTaskHandle) Ack() error                     { h.acks.Add(1); return nil }
func (h *subjectTaskHandle) Nack() error                    { h.nacks.Add(1); return nil }
func (h *subjectTaskHandle) InProgress() error              { h.progress.Add(1); return nil }
func (h *subjectTaskHandle) Subject() string                { return h.subject }

func setupRunningTaskForQueueIdentity(t *testing.T, emitter *runningEventRecorder, ingestor *Ingestor) string {
	t.Helper()
	db := testutil.SetupTestDB(t)
	cleanup := testutil.ReplaceDBForTest(t, db)
	t.Cleanup(cleanup)

	_, _, _, taskID := testutil.SeedTestData(t, db)
	if err := db.Model(&entity.IngestionTask{}).Where("id = ?", taskID).
		Update("status", common.RUNNING).Error; err != nil {
		t.Fatalf("set task RUNNING: %v", err)
	}
	ingestor.ingestionTaskSvc.SetEventEmitter(emitter)
	return taskID
}

// TestHandleAndExecute_EventSubjectComesFromMessage is the adversarial case
// that distinguishes observing the consumed lane from deriving it from the
// consumer's configuration. The ingestor is built with TierDefault (whose
// root context carries tasks.RAGFLOW), but the handle reports high.tasks.RAGFLOW.
// A configuration-derived implementation would record tasks.RAGFLOW and fail.
func TestHandleAndExecute_EventSubjectComesFromMessage(t *testing.T) {
	rec := &runningEventRecorder{}
	ingestor := newUnitIngestor("test-queue-identity-msg", 1)
	taskID := setupRunningTaskForQueueIdentity(t, rec, ingestor)
	ingestor.runDocumentTask = func(context.Context, *entity.IngestionTask) error { return nil }

	handle := &subjectTaskHandle{
		msg:     common.TaskMessage{TaskID: taskID, TaskType: common.TaskTypeIngestionTask},
		subject: "high.tasks.RAGFLOW",
	}
	ingestor.handleAndExecute(nil, handle)

	ev, ok := rec.waitForRunning(2 * time.Second)
	if !ok {
		t.Fatal("expected a running lifecycle event")
	}
	if ev.NatsQueue != "high.tasks.RAGFLOW" {
		t.Errorf("running event NatsQueue = %q, want %q (must come from the consumed message, not the ingestor's configured tier)", ev.NatsQueue, "high.tasks.RAGFLOW")
	}
}

// TestHandleAndExecute_PipelineContextCarriesMessageSubject guards the other
// half of the propagation: component/progress events are emitted downstream of
// runDocumentTask, so the per-task context handed to the pipeline must also
// carry the observed subject.
func TestHandleAndExecute_PipelineContextCarriesMessageSubject(t *testing.T) {
	rec := &runningEventRecorder{}
	ingestor := newUnitIngestor("test-queue-identity-ctx", 1)
	taskID := setupRunningTaskForQueueIdentity(t, rec, ingestor)

	var seen string
	ingestor.runDocumentTask = func(ctx context.Context, _ *entity.IngestionTask) error {
		seen = observability.NatsQueue(ctx)
		return nil
	}

	handle := &subjectTaskHandle{
		msg:     common.TaskMessage{TaskID: taskID, TaskType: common.TaskTypeIngestionTask},
		subject: "medium.tasks.RAGFLOW",
	}
	ingestor.handleAndExecute(nil, handle)

	if seen != "medium.tasks.RAGFLOW" {
		t.Errorf("pipeline context NatsQueue = %q, want %q", seen, "medium.tasks.RAGFLOW")
	}
}

// TestHandleAndExecute_EmptySubjectPreservesRootContext is the corner case:
// handles from brokers without subject metadata return an empty string, which
// must not clobber the ingestor-level identity already on the root context.
func TestHandleAndExecute_EmptySubjectPreservesRootContext(t *testing.T) {
	rec := &runningEventRecorder{}
	ingestor := newUnitIngestor("test-queue-identity-empty", 1)
	taskID := setupRunningTaskForQueueIdentity(t, rec, ingestor)
	ingestor.runDocumentTask = func(context.Context, *entity.IngestionTask) error { return nil }

	handle := &subjectTaskHandle{
		msg:     common.TaskMessage{TaskID: taskID, TaskType: common.TaskTypeIngestionTask},
		subject: "",
	}
	ingestor.handleAndExecute(nil, handle)

	ev, ok := rec.waitForRunning(2 * time.Second)
	if !ok {
		t.Fatal("expected a running lifecycle event")
	}
	if ev.NatsQueue != common.TaskSubject {
		t.Errorf("running event NatsQueue = %q, want %q (empty subject must keep the root identity)", ev.NatsQueue, common.TaskSubject)
	}
}

// TestHandleAndExecute_TerminalEventCarriesMessageSubject guards the terminal
// branch: MarkFailed emits FAILED through the same per-task context, so it must
// report the observed subject too.
func TestHandleAndExecute_TerminalEventCarriesMessageSubject(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()

	_, _, _, taskID := testutil.SeedTestData(t, db)
	if err := db.Model(&entity.IngestionTask{}).Where("id = ?", taskID).Updates(map[string]interface{}{
		"status":          common.SCHEDULED,
		"pipeline_log_id": nil,
	}).Error; err != nil {
		t.Fatalf("invalidate run binding: %v", err)
	}

	rec := &runningEventRecorder{}
	ingestor := newUnitIngestor("test-queue-identity-terminal", 1)
	ingestor.ingestionTaskSvc.SetEventEmitter(rec)
	ingestor.runDocumentTask = func(context.Context, *entity.IngestionTask) error {
		t.Fatal("pipeline must not run for an invalid run identity")
		return nil
	}

	handle := &subjectTaskHandle{
		msg:     common.TaskMessage{TaskID: taskID, TaskType: common.TaskTypeIngestionTask},
		subject: "high.tasks.RAGFLOW",
	}
	ingestor.handleAndExecute(nil, handle)

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		rec.mu.Lock()
		for _, ev := range rec.events {
			if ev.Status == common.FAILED {
				rec.mu.Unlock()
				if ev.NatsQueue != "high.tasks.RAGFLOW" {
					t.Errorf("terminal event NatsQueue = %q, want %q", ev.NatsQueue, "high.tasks.RAGFLOW")
				}
				return
			}
		}
		rec.mu.Unlock()
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("expected a terminal FAILED lifecycle event")
}

// TestHandleAndExecute_CancelPathEventCarriesMessageSubject guards the
// cancel-before-pipeline branch: its terminal STOPPED event must still report
// the observed subject. A detached context must preserve values, not drop them.
func TestHandleAndExecute_CancelPathEventCarriesMessageSubject(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()

	_, _, _, taskID := testutil.SeedTestData(t, db)
	if err := db.Model(&entity.IngestionTask{}).Where("id = ?", taskID).
		Update("status", common.RUNNING).Error; err != nil {
		t.Fatalf("set task RUNNING: %v", err)
	}

	rec := &runningEventRecorder{}
	ingestor := newUnitIngestor("test-queue-identity-cancel", 1)
	ingestor.ingestionTaskSvc.SetEventEmitter(rec)
	ingestor.cancelCheck = func(context.Context, string) bool { return true }
	ingestor.runDocumentTask = func(context.Context, *entity.IngestionTask) error {
		t.Fatal("pipeline must not run when cancelled before start")
		return nil
	}

	handle := &subjectTaskHandle{
		msg:     common.TaskMessage{TaskID: taskID, TaskType: common.TaskTypeIngestionTask},
		subject: "high.tasks.RAGFLOW",
	}
	ingestor.handleAndExecute(nil, handle)

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		rec.mu.Lock()
		for _, ev := range rec.events {
			if ev.Status == common.STOPPED {
				rec.mu.Unlock()
				if ev.NatsQueue != "high.tasks.RAGFLOW" {
					t.Errorf("cancel-path STOPPED event NatsQueue = %q, want %q", ev.NatsQueue, "high.tasks.RAGFLOW")
				}
				return
			}
		}
		rec.mu.Unlock()
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("expected a STOPPED lifecycle event on the cancel path")
}

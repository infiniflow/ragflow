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
	"sync"
	"testing"

	"ragflow/internal/common"
	"ragflow/internal/entity"
)

// recordingEmitter captures emitted ingest logs for assertions.
type recordingEmitter struct {
	mu     sync.Mutex
	events []common.IngestionLog
}

func (r *recordingEmitter) EmitIngestLog(_ context.Context, log common.IngestionLog) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, log)
}

func (r *recordingEmitter) last() common.IngestionLog {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.events) == 0 {
		return common.IngestionLog{}
	}
	return r.events[len(r.events)-1]
}

// count returns the number of recorded events under the lock, so assertions do
// not read the slice directly.
func (r *recordingEmitter) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.events)
}

// TestEmitLifecycleEventForwardsToEmitter verifies the service builds an
// observability event from the task and forwards it to the configured emitter.
func TestEmitLifecycleEventForwardsToEmitter(t *testing.T) {
	rec := &recordingEmitter{}
	svc := &IngestionTaskService{eventEmitter: rec}

	task := &entity.IngestionTask{
		ID:         "task-1",
		DocumentID: "doc-1",
		DatasetID:  "kb-1",
		UserID:     "u-1",
	}
	svc.emitLifecycleEvent(context.Background(), task, "COMPLETED", "boom")

	if !waitForEmitCount(rec.count, 1) {
		t.Fatalf("event not emitted (async) within timeout")
	}
	got := rec.last()
	if got.EventType != "task" {
		t.Errorf("EventType = %q, want task (scope)", got.EventType)
	}
	if got.Status != "COMPLETED" {
		t.Errorf("Status = %q, want COMPLETED", got.Status)
	}
	if got.ErrorInfo != "boom" {
		t.Errorf("ErrorInfo = %q, want boom", got.ErrorInfo)
	}
	if got.TaskID != "task-1" || got.DocID != "doc-1" || got.DatasetID != "kb-1" || got.UserID != "u-1" {
		t.Errorf("identity mismatch: %+v", got)
	}
}

// TestEmitLifecycleEventNilEmitterIsNoop verifies a nil emitter never panics and
// a nil task is ignored (best-effort contract).
func TestEmitLifecycleEventNilEmitterIsNoop(t *testing.T) {
	svc := &IngestionTaskService{}
	task := &entity.IngestionTask{ID: "t", DocumentID: "d"}
	svc.emitLifecycleEvent(context.Background(), task, "CREATED", "")
	svc.emitLifecycleEvent(context.Background(), nil, "CREATED", "")
}

// TestSetEventEmitterSwapsSink verifies SetEventEmitter installs a new sink and
// that a nil argument is ignored (cannot disable emission by accident).
func TestSetEventEmitterSwapsSink(t *testing.T) {
	svc := &IngestionTaskService{}
	rec := &recordingEmitter{}
	svc.SetEventEmitter(nil) // ignored
	svc.SetEventEmitter(rec)

	task := &entity.IngestionTask{ID: "t2", DocumentID: "d2", DatasetID: "kb2", UserID: "u2"}
	svc.emitLifecycleEvent(context.Background(), task, "RUNNING", "")

	if !waitForEmitCount(rec.count, 1) {
		t.Fatalf("event not emitted (async) within timeout")
	}
	if len(rec.events) != 1 {
		t.Fatalf("expected 1 emitted event, got %d", len(rec.events))
	}
	if rec.last().EventType != "task" {
		t.Errorf("EventType = %q, want task (scope)", rec.last().EventType)
	}
}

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
	"errors"
	"testing"
	"time"

	"ragflow/internal/common"
	"ragflow/internal/entity"
	"ragflow/internal/ingestion/testutil"
)

// An unresolved tenant still receives a wake-up on the default lane.
func TestReconcileMemoryTasksNeverStrandsOnLookupFailure(t *testing.T) {
	now := time.Date(2026, 9, 10, 12, 0, 0, 0, time.UTC)
	pinMemoryNow(t, now)
	db := testutil.SetupTestDB(t, &entity.MemoryTask{})
	if err := db.Create(&entity.MemoryTask{
		TaskID: "due", MemoryID: "memory-broken", Kind: entity.MemoryTaskKindExtract, SourceID: 1,
		Input: entity.JSONMap{}, State: entity.MemoryTaskStatePending,
	}).Error; err != nil {
		t.Fatalf("create memory task: %v", err)
	}

	publisher := &recordingTaskPublisher{}
	svc := NewMemoryMessageService(NewMemoryService(db, nil))
	svc.taskPublisher = publisher
	svc.tierResolver = (&fakeTierResolver{tier: common.TierDefault}).resolve
	svc.memoryConfigFn = func(_ context.Context, _ string) (*CreateMemoryResponse, error) {
		// A deleted memory (or any unresolvable lookup) returns an error; the
		// reconcile path must fall back to the default lane, not fail.
		return nil, errors.New("memory not found")
	}

	if err := svc.ReconcileMemoryTasks(t.Context(), 100); err != nil {
		t.Fatalf("ReconcileMemoryTasks error = %v, want nil (lookup failure is a benign fallback)", err)
	}
	if publisher.subject != common.TaskSubject || len(publisher.messages) != 1 {
		t.Fatalf("wake-up not published to default lane: subject=%q messages=%d", publisher.subject, len(publisher.messages))
	}
	if publisher.messages[0].TaskID != "due" {
		t.Fatalf("published wake-up TaskID = %q, want %q", publisher.messages[0].TaskID, "due")
	}
}

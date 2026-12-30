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
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"ragflow/internal/dao"
	"ragflow/internal/entity"
)

func seedSourceTaskForTest(t *testing.T, id, memID, kind string, sourceID int64, state entity.MemoryTaskState) *entity.MemoryTask {
	t.Helper()
	task := &entity.MemoryTask{
		TaskID: id, MemoryID: memID, Kind: kind, SourceID: sourceID, State: state,
		Input: entity.JSONMap{"k": "secret-text"}, LastError: "secret-err",
	}
	if err := dao.DB.Create(task).Error; err != nil {
		t.Fatal(err)
	}
	return task
}

func TestSourceMutationGuard(t *testing.T) {
	for _, tc := range []struct {
		name    string
		memType int64
		kind    string
		state   entity.MemoryTaskState
		retry   bool
		blocked bool
	}{
		{"raw preparing", dao.MemoryTypeRaw | dao.MemoryTypeFacts, entity.MemoryTaskKindRaw, entity.MemoryTaskStatePreparing, false, true},
		{"raw-only preparing", dao.MemoryTypeRaw, entity.MemoryTaskKindRaw, entity.MemoryTaskStatePreparing, false, true},
		{"raw-only completed", dao.MemoryTypeRaw, entity.MemoryTaskKindRaw, entity.MemoryTaskStateCompleted, false, false},
		{"raw failed", dao.MemoryTypeRaw | dao.MemoryTypeFacts, entity.MemoryTaskKindRaw, entity.MemoryTaskStateFailed, false, false},
		{"extract pending", dao.MemoryTypeRaw | dao.MemoryTypeFacts, entity.MemoryTaskKindExtract, entity.MemoryTaskStatePending, false, true},
		{"extract pending retry", dao.MemoryTypeRaw | dao.MemoryTypeFacts, entity.MemoryTaskKindExtract, entity.MemoryTaskStatePending, true, true},
		{"extract extracted", dao.MemoryTypeRaw | dao.MemoryTypeFacts, entity.MemoryTaskKindExtract, entity.MemoryTaskStateExtracted, false, true},
		{"extract stored retry", dao.MemoryTypeRaw | dao.MemoryTypeFacts, entity.MemoryTaskKindExtract, entity.MemoryTaskStateStored, true, true},
		{"extract completed", dao.MemoryTypeRaw | dao.MemoryTypeFacts, entity.MemoryTaskKindExtract, entity.MemoryTaskStateCompleted, false, false},
		{"extract failed", dao.MemoryTypeRaw | dao.MemoryTypeFacts, entity.MemoryTaskKindExtract, entity.MemoryTaskStateFailed, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setupMemoryMessageTestDB(t)
			seedMemoryMessages(t)
			if err := dao.DB.Model(&entity.Memory{}).Where("id = ?", "mem-owned").Update("memory_type", tc.memType).Error; err != nil {
				t.Fatal(err)
			}
			ctx := serviceTestContext(t, "user-1", "user-1")
			store := &cascadeRecordingDocEngine{rows: map[string]map[string]any{
				"mem-owned_100": {"id": "mem-owned_100", "message_id": int64(100), "message_type": "raw", "source_id": int64(0), "status": 1},
				"mem-owned_201": {"id": "mem-owned_201", "message_id": int64(201), "message_type": "memory_facts", "source_id": int64(100), "status": 1},
			}}
			// Unfinished consolidate, other-source, and other-memory tasks are seeded alongside the subject task.
			subject := seedSourceTaskForTest(t, "subject", "mem-owned", tc.kind, 100, tc.state)
			seedSourceTaskForTest(t, "consolidate", "mem-owned", entity.MemoryTaskKindConsolidate, 100, entity.MemoryTaskStatePending)
			seedSourceTaskForTest(t, "other-src", "mem-owned", entity.MemoryTaskKindRaw, 300, entity.MemoryTaskStatePreparing)
			seedSourceTaskForTest(t, "other-mem", "mem-other", entity.MemoryTaskKindRaw, 100, entity.MemoryTaskStatePreparing)
			if tc.retry {
				next := time.Now().Add(time.Hour)
				if err := dao.DB.Model(subject).Update("next_retry_at", next).Error; err != nil {
					t.Fatal(err)
				}
			}
			svc := NewMemoryService(dao.DB, store)
			// Re-enabling and disabling a non-raw row are never guarded.
			if ok, err := svc.UpdateMessageStatus(ctx, "mem-owned", 100, true); err != nil || !ok {
				t.Fatalf("re-enable = (%v, %v)", ok, err)
			}
			if ok, err := svc.UpdateMessageStatus(ctx, "mem-owned", 201, false); err != nil || !ok {
				t.Fatalf("disable fact = (%v, %v)", ok, err)
			}
			store.updates = nil

			ok, disableErr := svc.UpdateMessageStatus(ctx, "mem-owned", 100, false)
			forgetErr := svc.ForgetMessage(ctx, "mem-owned", 100)
			if tc.blocked {
				if ok || !errors.Is(disableErr, ErrMemorySourceTaskConflict) || !errors.Is(forgetErr, ErrMemorySourceTaskConflict) ||
					len(store.updates) != 0 || store.rows["mem-owned_100"]["status"] != 1 || store.rows["mem-owned_100"]["forget_at"] != nil {
					t.Fatalf("block = (ok=%v, dis=%v, forg=%v, updates=%d)", ok, disableErr, forgetErr, len(store.updates))
				}
				return
			}
			if disableErr != nil || !ok || forgetErr != nil || store.rows["mem-owned_201"]["forget_at"] == nil {
				t.Fatalf("allow = (ok=%v, dis=%v, forg=%v)", ok, disableErr, forgetErr)
			}
		})
	}

	t.Run("other source guarded and query failure closed", func(t *testing.T) {
		setupMemoryMessageTestDB(t)
		seedMemoryMessages(t)
		ctx := serviceTestContext(t, "user-1", "user-1")
		store := &cascadeRecordingDocEngine{rows: map[string]map[string]any{
			"mem-owned_100": {"id": "mem-owned_100", "message_id": int64(100), "message_type": "raw", "status": 1},
		}}
		svc := NewMemoryService(dao.DB, store)
		seedSourceTaskForTest(t, "t300", "mem-owned", entity.MemoryTaskKindRaw, 300, entity.MemoryTaskStatePreparing)
		if err := svc.ForgetMessage(ctx, "mem-owned", 300); !errors.Is(err, ErrMemorySourceTaskConflict) {
			t.Fatalf("other source task should block its own source: %v", err)
		}
		if err := dao.DB.Migrator().DropTable(&entity.MemoryTask{}); err != nil {
			t.Fatal(err)
		}
		if ok, err := svc.UpdateMessageStatus(ctx, "mem-owned", 100, false); ok || err == nil {
			t.Fatal("disable allowed on task query error")
		}
		if err := svc.ForgetMessage(ctx, "mem-owned", 100); err == nil || len(store.updates) != 0 {
			t.Fatal("forget allowed or wrote on task query error")
		}
	})
}

func TestGetMemoryTaskStatus(t *testing.T) {
	const rawID = "raw-task-status"
	for _, tc := range []struct {
		name, rawState, extState, want string
		hasExtract                     bool
	}{
		{"raw-only completed", "completed", "", "completed", false},
		{"extract pending retry", "completed", "pending", "processing", true},
		{"extract stored retry", "completed", "stored", "processing", true},
		{"both completed", "completed", "completed", "completed", true},
		{"extract failed", "completed", "failed", "failed", true},
		{"raw failed", "failed", "", "failed", false},
		{"raw preparing", "preparing", "", "processing", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setupMemoryMessageTestDB(t)
			seedMemoryMessages(t)
			// Set Facts type even when no extract row exists: state must follow rows, not config.
			if err := dao.DB.Model(&entity.Memory{}).Where("id = ?", "mem-owned").Update("memory_type", dao.MemoryTypeRaw|dao.MemoryTypeFacts).Error; err != nil {
				t.Fatal(err)
			}
			ctx := serviceTestContext(t, "user-1", "user-1")
			future := time.Now().Add(time.Hour)
			tasks := []*entity.MemoryTask{seedSourceTaskForTest(t, rawID, "mem-owned", entity.MemoryTaskKindRaw, 321, entity.MemoryTaskState(tc.rawState))}
			if tc.hasExtract {
				tasks = append(tasks, seedSourceTaskForTest(t, memoryExtractionTaskID(rawID), "mem-owned", entity.MemoryTaskKindExtract, 321, entity.MemoryTaskState(tc.extState)))
			}
			for _, task := range tasks {
				if err := dao.DB.Model(task).Update("next_retry_at", future).Error; err != nil {
					t.Fatal(err)
				}
			}
			store := &recoveryStore{searchErr: errors.New("unexpected doc engine call")}
			got, err := NewMemoryService(dao.DB, store).GetMemoryTaskStatus(ctx, "mem-owned", rawID)
			if err != nil || got["state"] != tc.want || got["raw"] != tc.rawState || got["task_id"] != rawID || got["source_id"] != int64(321) {
				t.Fatalf("status = (%v, %v)", got, err)
			}
			if _, ok := got["extract"]; ok != tc.hasExtract {
				t.Fatalf("extract field presence = %v", ok)
			}
			encoded, _ := json.Marshal(got)
			if strings.Contains(string(encoded), "secret") || (tc.want == "failed") != (got["error"] != nil) {
				t.Fatalf("error field or leak check failed: %s", encoded)
			}
			if store.index != "" {
				t.Fatal("task status called GetChunk on document engine")
			}
		})
	}

	t.Run("not found and access", func(t *testing.T) {
		setupMemoryMessageTestDB(t)
		seedMemoryMessages(t)
		ctx := serviceTestContext(t, "user-1", "user-1")
		extractID := memoryExtractionTaskID(rawID)
		seedSourceTaskForTest(t, rawID, "mem-owned", entity.MemoryTaskKindRaw, 1, entity.MemoryTaskStateCompleted)
		seedSourceTaskForTest(t, extractID, "mem-owned", entity.MemoryTaskKindExtract, 1, entity.MemoryTaskStatePending)
		seedSourceTaskForTest(t, "other-mem", "mem-other", entity.MemoryTaskKindRaw, 2, entity.MemoryTaskStateCompleted)
		svc := NewMemoryService(dao.DB, &recoveryStore{})
		for _, id := range []string{"missing", extractID, "other-mem", "  "} {
			got, err := svc.GetMemoryTaskStatus(ctx, "mem-owned", id)
			var notFound *ResourceNotFoundError
			if got != nil || !errors.As(err, &notFound) {
				t.Fatalf("%q = (%v, %v), want not found", id, got, err)
			}
		}
		if got, err := svc.GetMemoryTaskStatus(serviceTestContext(t, "user-2", "user-2"), "mem-owned", rawID); err == nil || got != nil {
			t.Fatalf("unauthorized read: %v %v", got, err)
		}
	})
}

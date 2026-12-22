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
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"gorm.io/gorm"

	"ragflow/internal/dao"
	enginetypes "ragflow/internal/engine/types"
	"ragflow/internal/entity"
	"ragflow/internal/entity/models"
	"ragflow/internal/server/config"
)

func TestMemoryRecoveryBlocksExtractionUntilRawSave(t *testing.T) {
	db := setupConsolidationTestDB(t)
	svc := NewMemoryMessageService(NewMemoryService(db, &consolidationDocEngine{}))
	pub := &recordingTaskPublisher{}
	svc.taskPublisher = pub
	svc.saveMessages = func(ctx context.Context, _ *CreateMemoryResponse, _ []map[string]any) error {
		var task entity.MemoryTask
		if err := db.Take(&task).Error; err != nil {
			t.Fatal(err)
		}
		if n, err := svc.memoryTaskDAO.CountOutstanding(ctx, db, task.MemoryID); err != nil || n != 1 {
			t.Fatalf("outstanding %d, err %v", n, err)
		}
		if err := svc.ReconcileMemoryTasks(ctx, 100); err != nil || len(pub.messages) != 0 {
			t.Errorf("wake-ups during raw save %v, err %v", pub.messages, err)
		}
		if _, acquired, err := svc.memoryTaskDAO.Claim(ctx, db, task.TaskID, "early", memoryNow(), memoryTaskLeaseTTL, memoryTaskMaxAttempts); err != nil || acquired {
			t.Errorf("claimed before raw save %v, err %v", acquired, err)
		}
		return nil
	}
	res, err := svc.queueSaveToMemoryTask(t.Context(), []string{"mem-1"}, MemoryMessage{AgentID: "a"})
	if err != nil || len(res.Failed) > 0 || len(pub.messages) != 1 {
		t.Fatalf("save %+v, err %v, wake-ups %v", res, err, pub.messages)
	}
}

func TestMemoryRecoveryStoredHandsOff(t *testing.T) {
	db := setupConsolidationTestDB(t)
	svc := NewMemoryMessageService(NewMemoryService(db, &consolidationDocEngine{}))
	pub := &recordingTaskPublisher{}
	svc.taskPublisher = pub
	seedStoredRecovery(t, db, "stored", true)
	if d, err := svc.HandleSaveToMemoryTask(t.Context(), "stored", "w"); err != nil || d != MemoryTaskAcknowledge {
		t.Fatalf("resume %v, err %v", d, err)
	}
	if len(pub.messages) != 1 {
		t.Fatalf("consolidation wake-ups %v", pub.messages)
	}
}

func seedStoredRecovery(t *testing.T, db *gorm.DB, id string, nonempty bool) {
	t.Helper()
	task := &entity.MemoryTask{TaskID: id, MemoryID: "mem-1", SourceID: 42, Input: entity.JSONMap{}, State: entity.MemoryTaskStateStored}
	if nonempty {
		task.Extraction = entity.JSONSlice{map[string]any{"message_id": "23"}}
	}
	if err := db.Create(task).Error; err != nil {
		t.Fatal(err)
	}
}

type recoveryStore struct {
	consolidationDocEngine
	source     map[string]any
	searchErr  error
	sources    map[string]map[string]any
	readErr    error
	index, key string
	datasets   []string
	counts     map[string]int64
}

func (e *recoveryStore) GetChunk(_ context.Context, index, key string, datasets []string) (any, error) {
	e.index, e.key, e.datasets = index, key, datasets
	if e.sources != nil {
		return e.sources[key], e.readErr
	}
	return e.source, e.readErr
}

func (e *recoveryStore) Search(ctx context.Context, req *enginetypes.SearchRequest) (*enginetypes.SearchResult, error) {
	if e.searchErr != nil {
		return nil, e.searchErr
	}
	if e.consolidationDocEngine.rows != nil {
		return e.consolidationDocEngine.Search(ctx, req)
	}
	key := "failed"
	if types, ok := req.Filter["message_type"].([]string); ok {
		key = types[0]
	}
	return &enginetypes.SearchResult{Total: e.counts[key]}, nil
}

func TestMemoryRecoveryChecksAbandonedSource(t *testing.T) {
	const sourceID int64 = 9007199254740993
	for _, tc := range []struct {
		name    string
		readErr error
		other   bool
		want    entity.MemoryTaskState
	}{
		{"saved", nil, false, entity.MemoryTaskStatePending},
		{"wrong source", nil, true, entity.MemoryTaskStateFailed},
		{"missing", enginetypes.ErrDocumentNotFound, false, entity.MemoryTaskStateFailed},
		{"read timeout", context.DeadlineExceeded, false, entity.MemoryTaskStatePreparing},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := setupConsolidationTestDB(t)
			msg := MemoryMessage{AgentID: "agent-1"}
			task, record := buildMemoryTaskRecords(sourceID, "mem-1", msg)
			expired := memoryNow().Add(-time.Minute)
			record.LeaseExpiresAt = &expired
			store := &recoveryStore{source: buildRawMessage(sourceID, "mem-1", msg), readErr: tc.readErr}
			if tc.other {
				store.source["message_id"] = sourceID - 1
			}
			svc := NewMemoryMessageService(NewMemoryService(db, store))
			pub := &recordingTaskPublisher{}
			svc.taskPublisher = pub
			if err := svc.insertMemoryTask(t.Context(), task, record); err != nil {
				t.Fatal(err)
			}
			if d, err := svc.HandleSaveToMemoryTask(t.Context(), task.ID, "early"); err != nil || d != MemoryTaskLeaveUnsettled {
				t.Fatalf("early claim %v, %v", d, err)
			}
			err := svc.ReconcileMemoryTasks(t.Context(), 1)
			if (err != nil) != (tc.want == entity.MemoryTaskStatePreparing) {
				t.Fatalf("scan %v", err)
			}
			if store.index != "memory_tenant-1" || store.key != "mem-1_9007199254740993" || len(store.datasets) != 1 || store.datasets[0] != "mem-1" {
				t.Fatalf("wrong read %s %s %v", store.index, store.key, store.datasets)
			}
			saved, err := svc.memoryTaskDAO.GetByID(t.Context(), db, task.ID)
			if err != nil || saved.State != tc.want || saved.AttemptCount != 0 || (len(pub.messages) == 1) != (tc.want == entity.MemoryTaskStatePending) {
				t.Fatalf("state %+v, publications %v, err %v", saved, pub.messages, err)
			}
			if ok, err := svc.memoryTaskDAO.Activate(t.Context(), db, record.TaskID, record.LeaseOwner, memoryNow()); err != nil || ok {
				t.Fatalf("stale writer activated %v, %v", ok, err)
			}
		})
	}
}

func TestMemoryRecoveryLegacyPendingChecksSource(t *testing.T) {
	for _, tc := range []struct {
		name         string
		prepared     bool
		sourceExists bool
		readErr      error
		want         entity.MemoryTaskState
	}{
		{name: "confirmed by preparation", prepared: true, want: entity.MemoryTaskStateCompleted},
		{name: "legacy source exists", sourceExists: true, want: entity.MemoryTaskStateCompleted},
		{name: "legacy source missing", want: entity.MemoryTaskStateFailed},
		{name: "legacy source read failed", readErr: context.DeadlineExceeded, want: entity.MemoryTaskStatePending},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := setupConsolidationTestDB(t)
			if err := db.Model(&entity.Memory{}).Where("id = ?", "mem-1").Update("memory_type", dao.MemoryTypeRaw).Error; err != nil {
				t.Fatal(err)
			}
			const id int64 = 9007199254740993
			msg := MemoryMessage{AgentID: "a", UserInput: "A source."}
			task, pending := buildMemoryTaskRecords(id, "mem-1", msg)
			pending.State, pending.LeaseOwner, pending.LeaseExpiresAt = entity.MemoryTaskStatePending, "", nil
			if !tc.prepared {
				delete(pending.Input, memorySourcePreparationKey)
			}
			store := &recoveryStore{readErr: tc.readErr}
			if tc.sourceExists {
				store.source = buildRawMessage(id, "mem-1", msg)
			}
			svc := NewMemoryMessageService(NewMemoryService(db, store))
			if err := svc.insertMemoryTask(t.Context(), task, pending); err != nil {
				t.Fatal(err)
			}
			d, runErr := svc.HandleSaveToMemoryTask(t.Context(), task.ID, "worker")
			if d != MemoryTaskAcknowledge || (runErr == nil) != (tc.want == entity.MemoryTaskStateCompleted) {
				t.Fatalf("execution %v %v", d, runErr)
			}
			if tc.prepared && store.key != "" || !tc.prepared && store.key != "mem-1_9007199254740993" {
				t.Fatalf("unexpected source read %q", store.key)
			}
			got, err := svc.memoryTaskDAO.GetByID(t.Context(), db, task.ID)
			if err != nil || got.State != tc.want || (got.NextRetryAt != nil) != (tc.readErr != nil) {
				t.Fatalf("task %+v %v", got, err)
			}
		})
	}
}

func TestMemoryRecoveryLastExtractionWakesWaitingFacts(t *testing.T) {
	for _, last := range []string{"empty", "permanent", "exhausted", "saved", "raw failure"} {
		t.Run(last, func(t *testing.T) {
			db := setupConsolidationTestDB(t)
			svc := NewMemoryMessageService(NewMemoryService(db, &consolidationDocEngine{rows: consolidationTestRows(1)}))
			pub := &recordingTaskPublisher{}
			svc.taskPublisher = pub
			seedStoredRecovery(t, db, "first", true)
			switch last {
			case "permanent", "exhausted":
				seedExtractTask(t, db, "last", "mem-1", entity.MemoryTaskStatePending)
				if last == "exhausted" {
					if err := db.Model(&entity.MemoryTask{}).Where("task_id = ?", "last").Update("attempt_count", memoryTaskMaxAttempts-1).Error; err != nil {
						t.Fatal(err)
					}
				}
			case "raw failure":
				if err := dao.NewMemoryConsolidationDAO().Save(t.Context(), db, &entity.MemoryConsolidation{MemoryID: "mem-1", Status: entity.MemoryConsolidationIdle}, memoryNow()); err != nil {
					t.Fatal(err)
				}
				seedExtractTask(t, db, "last", "mem-1", entity.MemoryTaskStatePreparing)
			default:
				seedStoredRecovery(t, db, "last", last == "saved")
			}
			if _, err := svc.HandleSaveToMemoryTask(t.Context(), "first", "w1"); err != nil {
				t.Fatal(err)
			}
			if last == "exhausted" {
				svc.resumeTask = func(context.Context, *entity.MemoryTask, string) error { return context.DeadlineExceeded }
			}
			if state := consolidationState(t, db, "mem-1"); state == nil || state.Status != entity.MemoryConsolidationWaiting || len(pub.messages) != 0 {
				t.Fatalf("waiting state %+v, publications %v", state, pub.messages)
			}
			if last == "raw failure" {
				expiry := memoryNow().Add(time.Minute)
				if err := db.Model(&entity.MemoryTask{}).Where("task_id = ?", "last").Updates(map[string]any{"lease_owner": "writer", "lease_expires_at": expiry}).Error; err != nil {
					t.Fatal(err)
				}
				work, err := svc.memoryTaskDAO.GetByID(t.Context(), db, "last")
				if err != nil {
					t.Fatal(err)
				}
				if err := svc.prepareMemorySource(t.Context(), work, func(context.Context) error { return errors.New("unavailable") }); err == nil {
					t.Fatal("missing write failure")
				}
			} else {
				d, err := svc.HandleSaveToMemoryTask(t.Context(), "last", "w2")
				if d != MemoryTaskAcknowledge || (err != nil) != (last == "permanent" || last == "exhausted") {
					t.Fatalf("finish %v, %v", d, err)
				}
			}
			work, err := svc.memoryTaskDAO.GetByID(t.Context(), db, "last")
			if err != nil {
				t.Fatal(err)
			}
			if last != "saved" && last != "empty" && (work.State != entity.MemoryTaskStateFailed || work.LastError == "") {
				t.Fatalf("failure lost %+v", work)
			}
			if state := consolidationState(t, db, "mem-1"); state.Status != entity.MemoryConsolidationPending || len(pub.messages) != 1 {
				t.Fatalf("pending state %+v, publications %v", state, pub.messages)
			}
		})
	}
}

func TestMemoryRecoveryAtomicHandoffAndLostNotification(t *testing.T) {
	db := setupConsolidationTestDB(t)
	svc := NewMemoryMessageService(NewMemoryService(db, &consolidationDocEngine{}))
	pub := &recordingTaskPublisher{err: errors.New("broker unavailable")}
	svc.taskPublisher = pub
	seedStoredRecovery(t, db, "source", true)
	if err := db.Exec("CREATE TRIGGER reject_pass BEFORE INSERT ON memory_task WHEN NEW.kind = 'consolidate' BEGIN SELECT RAISE(FAIL, 'injected insert failure'); END").Error; err != nil {
		t.Fatal(err)
	}
	d, err := svc.HandleSaveToMemoryTask(t.Context(), "source", "first")
	if err == nil || d != MemoryTaskAcknowledge {
		t.Fatalf("retry %v, %v", d, err)
	}
	saved, err := svc.memoryTaskDAO.GetByID(t.Context(), db, "source")
	if err != nil || saved.State != entity.MemoryTaskStateStored || saved.NextRetryAt == nil || consolidationState(t, db, "mem-1") != nil || len(pub.messages) != 0 {
		t.Fatalf("incomplete rollback %+v %v", saved, err)
	}
	if err := db.Exec("DROP TRIGGER reject_pass").Error; err != nil {
		t.Fatal(err)
	}
	pinMemoryNow(t, saved.NextRetryAt.Add(time.Second))
	if _, err := svc.HandleSaveToMemoryTask(t.Context(), "source", "second"); err != nil {
		t.Fatal(err)
	}
	pub.err = nil
	if err := svc.ReconcileMemoryTasks(t.Context(), 100); err != nil {
		t.Fatal(err)
	}
	if len(pub.messages) != 2 || pub.messages[0].TaskID != pub.messages[1].TaskID {
		t.Fatalf("redelivery %+v", pub.messages)
	}
}

func TestMemoryRecoveryProviderFailuresShareAttemptLimit(t *testing.T) {
	now := time.Now()
	prev := memoryNow
	memoryNow = func() time.Time { return now }
	t.Cleanup(func() { memoryNow = prev })
	db := setupConsolidationTestDB(t)
	store := &consolidationDocEngine{rows: consolidationTestRows(4)}
	svc := NewMemoryMessageService(NewMemoryService(db, store))
	pub := &recordingTaskPublisher{}
	svc.taskPublisher = pub
	calls := 0
	svc.consolidationChat = func(context.Context, *CreateMemoryResponse, string, string) (string, error) {
		calls++
		if calls%2 == 0 {
			return "", &models.APIStatusError{Status: 429, Body: "too many requests"}
		}
		return "", context.DeadlineExceeded
	}
	mem := &CreateMemoryResponse{Memory: entity.Memory{ID: "mem-1"}}
	if err := svc.requestMemoryConsolidation(t.Context(), mem); err != nil {
		t.Fatal(err)
	}
	id := pub.messages[0].TaskID
	for n := 1; n <= 10; n++ {
		d, err := svc.HandleSaveToMemoryTask(t.Context(), id, "w")
		if err == nil || d != MemoryTaskAcknowledge || calls != n || len(store.updates) != 0 {
			t.Fatalf("pass %d disposition %v err %v calls %d updates %v", n, d, err, calls, store.updates)
		}
		task, err := svc.memoryTaskDAO.GetByID(t.Context(), db, id)
		if err != nil {
			t.Fatal(err)
		}
		state := consolidationState(t, db, "mem-1")
		if task.AttemptCount != n || state.AttemptCount != n || state.LastError == "" {
			t.Fatalf("attempt %d task %+v state %+v", n, task, state)
		}
		if n < 10 {
			if state.Status != entity.MemoryConsolidationFailed || task.NextRetryAt == nil || !task.NextRetryAt.Equal(now.Add(memoryTaskRetryDelay(n))) {
				t.Fatalf("bad backoff %+v %+v", task, state)
			}
			now = task.NextRetryAt.Add(time.Second)
		} else if state.Status != entity.MemoryConsolidationExhausted || task.State != entity.MemoryTaskStateFailed || !strings.Contains(state.LastError, "429") {
			t.Fatalf("final failure %+v %+v", task, state)
		}
		if err := svc.ReconcileMemoryConsolidations(t.Context(), 100); err != nil {
			t.Fatal(err)
		}
	}
	now = now.Add(time.Hour)
	if err := svc.ReconcileMemoryConsolidations(t.Context(), 100); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.HandleSaveToMemoryTask(t.Context(), id, "late"); err != nil || calls != 10 || len(pub.messages) != 1 {
		t.Fatalf("extra attempt: %d, %v %v", calls, pub.messages, err)
	}
	if err := svc.requestMemoryConsolidation(t.Context(), mem); err != nil {
		t.Fatal(err)
	}
	if len(pub.messages) != 2 || consolidationState(t, db, "mem-1").AttemptCount != 0 {
		t.Fatal("manual retry did not start a fresh pass")
	}
}

func TestMemoryRecoveryFinalLeaseOnlyFinalizes(t *testing.T) {
	for _, kind := range []string{"stored", "pending", "consolidate", "config"} {
		t.Run(kind, func(t *testing.T) {
			db := setupConsolidationTestDB(t)
			svc := NewMemoryMessageService(NewMemoryService(db, &consolidationDocEngine{}))
			pub := &recordingTaskPublisher{}
			svc.taskPublisher = pub
			task := entity.MemoryTask{TaskID: "final", MemoryID: "mem-1", Kind: entity.MemoryTaskKindExtract, State: entity.MemoryTaskStatePending, AttemptCount: 10, Input: entity.JSONMap{}}
			switch kind {
			case "stored":
				task.State = entity.MemoryTaskStateStored
				task.Extraction = entity.JSONSlice{map[string]any{"message_id": "45"}}
			case "config", "consolidate":
				task.Kind = entity.MemoryTaskKindConsolidate
				if kind == "config" {
					task.AttemptCount = 9
					if err := db.Migrator().DropTable(&entity.User{}); err != nil {
						t.Fatal(err)
					}
				}
			}
			if err := db.Create(&task).Error; err != nil {
				t.Fatal(err)
			}
			svc.resumeTask = func(context.Context, *entity.MemoryTask, string) error {
				t.Fatal("executed an eleventh attempt")
				return nil
			}
			d, err := svc.HandleSaveToMemoryTask(t.Context(), task.TaskID, "w")
			if d != MemoryTaskAcknowledge || (err == nil) != (kind == "stored") {
				t.Fatalf("recovery %v %v", d, err)
			}
			saved, err := svc.memoryTaskDAO.GetByID(t.Context(), db, task.TaskID)
			if err != nil || saved.AttemptCount != 10 {
				t.Fatalf("task %+v err %v", saved, err)
			}
			if kind == "stored" {
				if saved.State != entity.MemoryTaskStateCompleted || len(pub.messages) != 1 {
					t.Fatalf("stored handoff %+v %v", saved, pub.messages)
				}
			} else if saved.State != entity.MemoryTaskStateFailed || saved.LastError == "" {
				t.Fatalf("failure %+v", saved)
			}
			if task.Kind == entity.MemoryTaskKindConsolidate {
				if state := consolidationState(t, db, "mem-1"); state == nil || state.Status != entity.MemoryConsolidationExhausted || state.AttemptCount != 10 || state.LastError == "" {
					t.Fatalf("state %+v", state)
				}
			}
		})
	}
}

func TestMemoryRecoveryLeaseFencesCompletionAndProgress(t *testing.T) {
	now := time.Now()
	pinMemoryNow(t, now)
	db := setupConsolidationTestDB(t)
	svc := NewMemoryMessageService(NewMemoryService(db, &consolidationDocEngine{}))
	pub := &recordingTaskPublisher{}
	svc.taskPublisher = pub
	if err := svc.requestMemoryConsolidation(t.Context(), &CreateMemoryResponse{Memory: entity.Memory{ID: "mem-1"}}); err != nil {
		t.Fatal(err)
	}
	id := pub.messages[0].TaskID
	old, ok, err := svc.memoryTaskDAO.Claim(t.Context(), db, id, "old", now.Add(-2*memoryTaskLeaseTTL), memoryTaskLeaseTTL, memoryTaskMaxAttempts)
	if err != nil || !ok {
		t.Fatalf("old claim %v %v", ok, err)
	}
	if ok, err := dao.NewMemoryConsolidationDAO().MarkRunning(t.Context(), db, "mem-1", id, 1, now); err != nil || !ok {
		t.Fatalf("mark running %v %v", ok, err)
	}
	stale := func() {
		t.Helper()
		if err := svc.finishConsolidation(t.Context(), old.MemoryTask, "old", "late", true, ""); err == nil {
			t.Fatal("stale completion succeeded")
		}
		if d, err := svc.persistMemoryTaskFailure(t.Context(), old.MemoryTask, "old", errPermanentMemoryTask); err == nil || d != MemoryTaskLeaveUnsettled {
			t.Fatalf("stale failure disposition %v err %v", d, err)
		}
		if err := svc.updateTaskProgress(t.Context(), old.MemoryTask, .5, "late"); err == nil {
			t.Fatal("stale progress succeeded")
		}
	}
	stale()
	next, ok, err := svc.memoryTaskDAO.Claim(t.Context(), db, id, "new", now, memoryTaskLeaseTTL, memoryTaskMaxAttempts)
	if err != nil || !ok {
		t.Fatalf("new claim %v %v", ok, err)
	}
	stale()
	if err := svc.consolidateMemory(t.Context(), next.MemoryTask, "new"); err != nil {
		t.Fatal(err)
	}
	stale()
	var task entity.Task
	if err := db.Take(&task, "id = ?", id).Error; err != nil || task.Progress != 1 || len(pub.messages) != 1 || consolidationState(t, db, "mem-1").Status != entity.MemoryConsolidationIdle {
		t.Fatalf("new result overwritten %+v %v %v", task, pub.messages, err)
	}
}

func TestMemoryRecoveryFactsAfterFinalRead(t *testing.T) {
	db := setupConsolidationTestDB(t)
	svc := NewMemoryMessageService(NewMemoryService(db, &consolidationDocEngine{rows: consolidationTestRows(1)}))
	pub := &recordingTaskPublisher{}
	svc.taskPublisher = pub
	if err := svc.requestMemoryConsolidation(t.Context(), &CreateMemoryResponse{Memory: entity.Memory{ID: "mem-1"}}); err != nil {
		t.Fatal(err)
	}
	id := pub.messages[0].TaskID
	claim, ok, err := svc.memoryTaskDAO.Claim(t.Context(), db, id, "worker", memoryNow(), memoryTaskLeaseTTL, memoryTaskMaxAttempts)
	if err != nil || !ok {
		t.Fatalf("claim %v %v", ok, err)
	}
	if ok, err := dao.NewMemoryConsolidationDAO().MarkRunning(t.Context(), db, "mem-1", id, 1, memoryNow()); err != nil || !ok {
		t.Fatalf("mark running %v %v", ok, err)
	}
	seedStoredRecovery(t, db, "late", true)
	if _, err := svc.HandleSaveToMemoryTask(t.Context(), "late", "writer"); err != nil {
		t.Fatal(err)
	}
	if len(pub.messages) != 1 {
		t.Fatal("queued a concurrent pass")
	}
	if err := svc.finishConsolidation(t.Context(), claim.MemoryTask, "worker", "empty", false, ""); err != nil {
		t.Fatal(err)
	}
	if len(pub.messages) != 2 || pub.messages[1].TaskID == id {
		t.Fatalf("lost followup %+v", pub.messages)
	}
	if state := consolidationState(t, db, "mem-1"); state.Status != entity.MemoryConsolidationPending || state.AttemptCount != 0 || state.OwnerTaskID != pub.messages[1].TaskID {
		t.Fatalf("next pass %+v", state)
	}
}

func TestMemoryRecoveryStatus(t *testing.T) {
	setupMemoryMessageTestDB(t)
	seedMemoryMessages(t)
	ctx := serviceTestContext(t, "user-1", "user-1")
	store := &recoveryStore{counts: map[string]int64{}}
	svc := NewMemoryService(dao.DB, store)
	check := func(want bool, outstanding int64) {
		t.Helper()
		got, err := svc.GetMemoryStatus(ctx, "mem-owned")
		if err != nil || got["settled"] != want || got["tasks"].(map[string]any)["outstanding"] != outstanding || got["consolidation"].(map[string]any)["failed_rows"] != store.counts["failed"] {
			t.Fatalf("status %+v %v want settled %v, outstanding %d", got, err, want, outstanding)
		}
	}
	check(false, 0)
	store.searchErr = context.DeadlineExceeded
	if _, err := svc.GetMemoryStatus(ctx, "mem-owned"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("required search error %v", err)
	}
	store.searchErr = nil
	store.source = buildRawMessage(42, "mem-owned", MemoryMessage{AgentID: "agent"})
	store.source["message_id"] = int32(42)
	seedExtractTask(t, dao.DB, "failed", "mem-owned", entity.MemoryTaskStateFailed)
	store.counts[memoryTranscriptMessageType] = 1
	check(false, 0)
	store.counts[memoryTranscriptMessageType] = 0
	if err := dao.DB.Create(&entity.MemoryTask{TaskID: "success", MemoryID: "mem-owned", SourceID: 42, Input: entity.JSONMap{}, State: entity.MemoryTaskStateCompleted}).Error; err != nil {
		t.Fatal(err)
	}
	check(true, 0)
	if err := dao.DB.Model(&entity.Memory{}).Where("id = ?", "mem-owned").Update("memory_type", dao.MemoryTypeRaw|dao.MemoryTypeFacts).Error; err != nil {
		t.Fatal(err)
	}
	check(true, 0)
	store.source["forget_at"] = "2026-01-01 00:00:00"
	check(false, 0)
	store.readErr = context.DeadlineExceeded
	if _, err := svc.GetMemoryStatus(ctx, "mem-owned"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("read failure %v", err)
	}
	store.counts["memory_facts"] = 1
	store.counts["failed"] = 1
	check(true, 0)
	for _, status := range []entity.MemoryConsolidationStatus{entity.MemoryConsolidationFailed, entity.MemoryConsolidationWaiting, entity.MemoryConsolidationExhausted, entity.MemoryConsolidationPending, entity.MemoryConsolidationRunning, entity.MemoryConsolidationIdle} {
		if err := dao.NewMemoryConsolidationDAO().Save(ctx, dao.DB, &entity.MemoryConsolidation{MemoryID: "mem-owned", Status: status}, memoryNow()); err != nil {
			t.Fatal(err)
		}
		check(status == entity.MemoryConsolidationIdle, 0)
	}
	seedExtractTask(t, dao.DB, "preparing", "mem-owned", entity.MemoryTaskStatePreparing)
	if err := dao.DB.Create(&entity.MemoryTask{TaskID: "queued", MemoryID: "mem-owned", Kind: entity.MemoryTaskKindConsolidate, Input: entity.JSONMap{}}).Error; err != nil {
		t.Fatal(err)
	}
	check(false, 2)
}

func TestMemoryRecoveryStatusReadErrors(t *testing.T) {
	for _, table := range []any{&entity.MemoryTask{}, &entity.MemoryConsolidation{}} {
		t.Run(fmt.Sprintf("%T", table), func(t *testing.T) {
			setupMemoryMessageTestDB(t)
			seedMemoryMessages(t)
			ctx := serviceTestContext(t, "user-1", "user-1")
			svc := NewMemoryService(dao.DB, &recoveryStore{counts: map[string]int64{"memory_facts": 1}})
			if err := dao.DB.Migrator().DropTable(table); err != nil {
				t.Fatal(err)
			}
			if got, err := svc.GetMemoryStatus(ctx, "mem-owned"); err == nil || got != nil {
				t.Fatalf("unreadable status %+v %v", got, err)
			}
		})
	}
}

func TestMemoryRecoveryConcurrentFirstConsolidations(t *testing.T) {
	db := setupConsolidationTestDB(t)
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	sqlDB.SetMaxOpenConns(1)
	svc := NewMemoryMessageService(NewMemoryService(db, &recoveryStore{}))
	for i := 0; i < 4; i++ {
		id := fmt.Sprintf("other-%d", i)
		if err := db.Create(&entity.Memory{ID: id, Name: id, TenantID: "tenant-1", UserID: "user-1", StorageType: "table", Permissions: "me", ForgettingPolicy: "FIFO"}).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Create(&entity.MemoryTask{TaskID: id, MemoryID: id, Kind: entity.MemoryTaskKindConsolidate, Input: entity.JSONMap{}}).Error; err != nil {
			t.Fatal(err)
		}
	}
	var wg sync.WaitGroup
	for i := range 4 {
		wg.Go(func() {
			id := fmt.Sprintf("other-%d", i)
			if d, err := svc.HandleSaveToMemoryTask(t.Context(), id, id); err != nil || d != MemoryTaskAcknowledge {
				t.Errorf("concurrent first pass %s: %v %v", id, d, err)
			}
		})
	}
	wg.Wait()
}

func TestMemoryRecoveryCancellationStopsSplit(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	store := &consolidationDocEngine{rows: consolidationTestRows(4)}
	svc := NewMemoryMessageService(NewMemoryService(setupConsolidationTestDB(t), store))
	calls := 0
	svc.consolidationChat = func(context.Context, *CreateMemoryResponse, string, string) (string, error) {
		calls++
		cancel()
		return "bad reply", nil
	}
	mem := &CreateMemoryResponse{Memory: entity.Memory{ID: "mem-1", TenantID: "tenant-1"}}
	rows, err := svc.memories.loadUnconsolidatedRows(ctx, mem)
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = svc.consolidateMergeExchange(ctx, mem, rows, memoryNow())
	if !errors.Is(err, context.Canceled) || calls != 1 || len(store.updates) > 0 {
		t.Fatalf("canceled exchange err %v, calls %d, updates %v", err, calls, store.updates)
	}
}

func TestMemoryRecoveryScanPreservesAttemptsAndLimit(t *testing.T) {
	now := memoryNow()
	db := setupConsolidationTestDB(t)
	for i := range 6 {
		id := fmt.Sprintf("orphan-%d", i)
		if err := db.Create(&entity.Memory{ID: id, Name: id, TenantID: "tenant-1", UserID: "user-1", StorageType: "table", Permissions: "me", ForgettingPolicy: "FIFO"}).Error; err != nil {
			t.Fatal(err)
		}
		if err := dao.NewMemoryConsolidationDAO().Save(t.Context(), db, &entity.MemoryConsolidation{MemoryID: id, Status: entity.MemoryConsolidationFailed, AttemptCount: 6, LastError: "transient"}, now.Add(-time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	pub := &recordingTaskPublisher{}
	svc := NewMemoryMessageService(NewMemoryService(db, &consolidationDocEngine{rows: consolidationTestRows(1)}))
	svc.taskPublisher = pub
	for _, want := range []int{4, 6, 6} {
		if err := svc.ReconcileMemoryConsolidations(t.Context(), 100); err != nil || len(pub.messages) != want {
			t.Fatalf("queued %d want %d err %v", len(pub.messages), want, err)
		}
	}
	for _, message := range pub.messages {
		claim, ok, err := svc.memoryTaskDAO.Claim(t.Context(), db, message.TaskID, "w", now, memoryTaskLeaseTTL, memoryTaskMaxAttempts)
		if err != nil || !ok || claim.AttemptCount != 7 || claim.FinalizeOnly {
			t.Fatalf("attempt 7 %+v %v", claim, err)
		}
	}
}

func TestMemoryRecoveryRetriesOnlyUnstampedRows(t *testing.T) {
	db := setupConsolidationTestDB(t)
	store := &consolidationDocEngine{rows: consolidationTestRows(4)}
	svc := NewMemoryMessageService(NewMemoryService(db, store, WithMemoryConsolidationConfig(config.MemoryConsolidationConfig{MergeBatchSize: 2})))
	pub := &recordingTaskPublisher{}
	svc.taskPublisher = pub
	var batches [][]int64
	svc.consolidationChat = func(_ context.Context, _ *CreateMemoryResponse, _, prompt string) (string, error) {
		ids := consolidationPromptRowIDs(prompt)
		batches = append(batches, ids)
		if len(batches) == 2 {
			return "", &models.APIStatusError{Status: 503, Body: "unavailable"}
		}
		if len(ids) != 2 {
			return "", fmt.Errorf("unexpected batch %v", ids)
		}
		return fmt.Sprintf(`{"actions":[{"action":"skip","source_message_ids":[%d,%d]}]}`, ids[0], ids[1]), nil
	}
	if err := svc.requestMemoryConsolidation(t.Context(), &CreateMemoryResponse{Memory: entity.Memory{ID: "mem-1"}}); err != nil {
		t.Fatal(err)
	}
	id := pub.messages[0].TaskID
	if d, err := svc.HandleSaveToMemoryTask(t.Context(), id, "worker-1"); err == nil || d != MemoryTaskAcknowledge || len(store.rows) != 2 {
		t.Fatalf("first attempt %v %v, remaining %v", d, err, store.rows)
	}
	task, err := svc.memoryTaskDAO.GetByID(t.Context(), db, id)
	if err != nil || task.NextRetryAt == nil {
		t.Fatalf("task %+v err %v", task, err)
	}
	pinMemoryNow(t, task.NextRetryAt.Add(time.Second))
	if _, err := svc.HandleSaveToMemoryTask(t.Context(), id, "worker-2"); err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(batches) != "[[1 2] [3 4] [3 4]]" || len(store.rows) != 0 {
		t.Fatalf("batches %v remaining %v", batches, store.rows)
	}
	if state := consolidationState(t, db, "mem-1"); state.Status != entity.MemoryConsolidationIdle || state.AttemptCount != 0 {
		t.Fatalf("state %+v", state)
	}
}

func TestMemoryRecoveryRawFailureAfterDisconnect(t *testing.T) {
	db := setupConsolidationTestDB(t)
	svc := NewMemoryMessageService(NewMemoryService(db, nil))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	svc.saveMessages = func(context.Context, *CreateMemoryResponse, []map[string]any) error {
		cancel()
		return errors.New("raw insert failed")
	}
	res, err := svc.queueSaveToMemoryTask(ctx, []string{"mem-1"}, MemoryMessage{AgentID: "agent"})
	if err != nil || len(res.Failed) != 1 {
		t.Fatalf("result %+v err %v", res, err)
	}
	var record entity.MemoryTask
	if err := db.Take(&record).Error; err != nil || record.State != entity.MemoryTaskStateFailed || record.AttemptCount != 0 || !strings.Contains(record.LastError, "raw insert failed") {
		t.Fatalf("outcome %+v %v", record, err)
	}
	if state := consolidationState(t, db, "mem-1"); state != nil {
		t.Fatalf("empty pass %+v", state)
	}
}

func TestMemoryRecoveryRejectedRequestStopsEarly(t *testing.T) {
	db := setupConsolidationTestDB(t)
	store := &consolidationDocEngine{rows: consolidationTestRows(3)}
	svc := NewMemoryMessageService(NewMemoryService(db, store))
	pub := &recordingTaskPublisher{}
	svc.taskPublisher = pub
	calls := 0
	svc.consolidationChat = func(context.Context, *CreateMemoryResponse, string, string) (string, error) {
		calls++
		return "", &models.APIStatusError{Status: 400, Body: "unsupported parameter"}
	}
	if err := svc.requestMemoryConsolidation(t.Context(), &CreateMemoryResponse{Memory: entity.Memory{ID: "mem-1"}}); err != nil {
		t.Fatal(err)
	}
	d, err := svc.HandleSaveToMemoryTask(t.Context(), pub.messages[0].TaskID, "worker")
	if d != MemoryTaskAcknowledge || !errors.Is(err, errPermanentMemoryTask) || calls != 1 || len(store.updates) != 0 {
		t.Fatalf("rejected request %v %v calls %d", d, err, calls)
	}
	if state := consolidationState(t, db, "mem-1"); state.Status != entity.MemoryConsolidationExhausted || state.AttemptCount != 1 {
		t.Fatalf("pass %+v", state)
	}
}

func TestMemoryRecoveryFindsOlderLiveCompletedSource(t *testing.T) {
	setupMemoryMessageTestDB(t)
	seedMemoryMessages(t)
	ctx := serviceTestContext(t, "user-1", "user-1")
	store := &recoveryStore{sources: map[string]map[string]any{}}
	svc := NewMemoryService(dao.DB, store)
	const sourceCount = 25
	for i := int64(1); i <= sourceCount; i++ {
		doc := buildRawMessage(i, "mem-owned", MemoryMessage{AgentID: "a"})
		if i > 1 {
			doc["forget_at"] = "2026-12-01 00:00:00"
		}
		store.sources[fmt.Sprintf("mem-owned_%d", i)] = doc
		if err := dao.DB.Create(&entity.MemoryTask{TaskID: fmt.Sprintf("extract-%02d", i), MemoryID: "mem-owned", SourceID: i,
			State: entity.MemoryTaskStateCompleted, Input: entity.JSONMap{}}).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, want := range []bool{true, false} {
		status, err := svc.GetMemoryStatus(ctx, "mem-owned")
		if err != nil || status["settled"] != want {
			t.Fatalf("status %v, err %v, want settled %v", status, err, want)
		}
		store.sources["mem-owned_1"]["status"] = false
	}
}

func TestMemoryRecoveryClearsEmptyWaiting(t *testing.T) {
	for _, trigger := range []string{"legacy scanner", "last extraction"} {
		t.Run(trigger, func(t *testing.T) {
			db := setupConsolidationTestDB(t)
			svc := NewMemoryMessageService(NewMemoryService(db, &consolidationDocEngine{}))
			pub := &recordingTaskPublisher{}
			svc.taskPublisher = pub
			state := &entity.MemoryConsolidation{MemoryID: "mem-1", Status: entity.MemoryConsolidationWaiting}
			if err := dao.NewMemoryConsolidationDAO().Save(t.Context(), db, state, memoryNow().Add(-time.Hour)); err != nil {
				t.Fatal(err)
			}
			if trigger == "last extraction" {
				seedStoredRecovery(t, db, "empty", false)
				if _, err := svc.HandleSaveToMemoryTask(t.Context(), "empty", "worker"); err != nil {
					t.Fatal(err)
				}
			} else if err := svc.ReconcileMemoryConsolidations(t.Context(), 100); err != nil {
				t.Fatal(err)
			}
			if state := consolidationState(t, db, "mem-1"); state.Status != entity.MemoryConsolidationIdle || len(pub.messages) != 0 {
				t.Fatalf("state %+v, queue %+v", state, pub.messages)
			}
		})
	}
}

func TestMemoryRecoveryManualReusesRunningPass(t *testing.T) {
	db := setupConsolidationTestDB(t)
	svc := NewMemoryMessageService(NewMemoryService(db, &consolidationDocEngine{}))
	pub := &recordingTaskPublisher{}
	svc.taskPublisher = pub
	mem := &CreateMemoryResponse{Memory: entity.Memory{ID: "mem-1"}}
	if err := svc.requestMemoryConsolidation(t.Context(), mem); err != nil {
		t.Fatal(err)
	}
	id := pub.messages[0].TaskID
	claim, ok, err := svc.memoryTaskDAO.Claim(t.Context(), db, id, "worker", memoryNow(), memoryTaskLeaseTTL, memoryTaskMaxAttempts)
	if err != nil || !ok {
		t.Fatalf("claim %v %v", ok, err)
	}
	if ok, err := dao.NewMemoryConsolidationDAO().MarkRunning(t.Context(), db, mem.ID, id, 1, memoryNow()); err != nil || !ok {
		t.Fatalf("running %v %v", ok, err)
	}
	if err := svc.requestMemoryConsolidation(t.Context(), mem); err != nil {
		t.Fatal(err)
	}
	if err := svc.finishConsolidation(t.Context(), claim.MemoryTask, "worker", "done", false, ""); err != nil {
		t.Fatal(err)
	}
	if len(pub.messages) != 1 || consolidationState(t, db, mem.ID).Status != entity.MemoryConsolidationIdle {
		t.Fatalf("unnecessary pass %+v", pub.messages)
	}
}

func TestMemoryRecoveryFreshRequestSurvivesBackoffAndOldDuplicates(t *testing.T) {
	for _, trigger := range []string{"none", "new facts", "manual retry"} {
		t.Run(trigger, func(t *testing.T) {
			db := setupConsolidationTestDB(t)
			svc := NewMemoryMessageService(NewMemoryService(db, &consolidationDocEngine{rows: consolidationTestRows(2)}))
			pub := &recordingTaskPublisher{}
			svc.taskPublisher = pub
			calls := 0
			svc.consolidationChat = func(context.Context, *CreateMemoryResponse, string, string) (string, error) {
				calls++
				return "", context.DeadlineExceeded
			}
			mem := &CreateMemoryResponse{Memory: entity.Memory{ID: "mem-1"}}
			if err := svc.requestMemoryConsolidation(t.Context(), mem); err != nil {
				t.Fatal(err)
			}
			id := pub.messages[0].TaskID
			if err := db.Model(&entity.MemoryTask{}).Where("task_id = ?", id).Update("attempt_count", 8).Error; err != nil {
				t.Fatal(err)
			}
			if d, err := svc.HandleSaveToMemoryTask(t.Context(), id, "w9"); d != MemoryTaskAcknowledge || err == nil {
				t.Fatalf("attempt nine %v %v", d, err)
			}
			for _, duplicate := range []string{"old-during-retry", "old-after-exhaustion"} {
				if err := db.Create(&entity.MemoryTask{TaskID: duplicate, MemoryID: mem.ID, Kind: entity.MemoryTaskKindConsolidate, Input: entity.JSONMap{}}).Error; err != nil {
					t.Fatal(err)
				}
			}
			if _, err := svc.HandleSaveToMemoryTask(t.Context(), "old-during-retry", "w"); err != nil || calls != 1 {
				t.Fatalf("backoff bypassed: %v, %d calls", err, calls)
			}
			switch trigger {
			case "new facts":
				seedStoredRecovery(t, db, "next-facts", true)
				if _, err := svc.HandleSaveToMemoryTask(t.Context(), "next-facts", "w"); err != nil {
					t.Fatal(err)
				}
			case "manual retry":
				if err := svc.requestMemoryConsolidation(t.Context(), mem); err != nil {
					t.Fatal(err)
				}
			}
			if len(pub.messages) != 1 {
				t.Fatal("queued a parallel pass")
			}
			prior, err := svc.memoryTaskDAO.GetByID(t.Context(), db, id)
			if err != nil || prior.NextRetryAt == nil {
				t.Fatalf("no retry %+v %v", prior, err)
			}
			pinMemoryNow(t, prior.NextRetryAt.Add(time.Second))
			if d, err := svc.HandleSaveToMemoryTask(t.Context(), id, "w10"); d != MemoryTaskAcknowledge || err == nil {
				t.Fatalf("attempt ten %v %v", d, err)
			}
			state := consolidationState(t, db, mem.ID)
			if trigger == "none" {
				if state.Status != entity.MemoryConsolidationExhausted || state.AttemptCount != 10 || len(pub.messages) != 1 {
					t.Fatalf("exhaustion %+v %v", state, pub.messages)
				}
			} else if state.Status != entity.MemoryConsolidationPending || state.AttemptCount != 0 || len(pub.messages) != 2 {
				t.Fatalf("new request lost %+v %v", state, pub.messages)
			}
			if _, err := svc.HandleSaveToMemoryTask(t.Context(), "old-after-exhaustion", "w"); err != nil || calls != 2 {
				t.Fatalf("duplicate executed after exhaustion: %v, %d calls", err, calls)
			}
		})
	}
}

func TestMemoryRecoveryEmptyChatReplyUsesParseFailure(t *testing.T) {
	for _, tc := range []struct{ name, body string }{
		{"empty content", `{"id":"empty","choices":[{"index":0,"message":{"role":"assistant","content":""},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":0,"total_tokens":1}}`},
		{"no choices", `{"id":"empty","choices":[]}`},
		{"malformed envelope", `{"choices":"`},
		{"wrong envelope", `[]`},
	} {
		t.Run(tc.name, func(t *testing.T) { testMemoryRecoveryMalformedReply(t, tc.body) })
	}
}

func testMemoryRecoveryMalformedReply(t *testing.T, body string) {
	t.Helper()
	setupMemoryMessageTestDB(t)
	seedMemoryMessages(t)
	t.Setenv("ALLOW_ANY_HOST", "1")
	var calls atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, body)
	}))
	defer provider.Close()
	modelID := "recovery-chat"
	extra, err := json.Marshal(map[string]string{"base_url": provider.URL})
	if err != nil {
		t.Fatal(err)
	}
	for _, record := range []any{
		&entity.TenantModelProvider{ID: "chat-provider", UserID: "user-1", TenantID: "user-1", ProviderName: "OpenAI-API-Compatible"},
		&entity.TenantModelInstance{ID: "chat-instance", ProviderID: "chat-provider", InstanceName: "recovery", APIKey: "fixture-key", Status: "active", Extra: string(extra)},
		&entity.TenantModel{ID: modelID, ModelName: modelID, ProviderID: "chat-provider", InstanceID: "chat-instance", ModelType: int(entity.ModelTypeChat), Status: "active", Extra: "{}"},
	} {
		if err := dao.DB.Create(record).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := dao.DB.Model(&entity.Memory{}).Where("id = ?", "mem-owned").Update("llm_id", modelID).Error; err != nil {
		t.Fatal(err)
	}
	rows := consolidationTestRows(1)
	rows[0]["id"] = "mem-owned_1"
	store := &consolidationDocEngine{rows: rows}
	svc := NewMemoryMessageService(NewMemoryService(dao.DB, store))
	pub := &recordingTaskPublisher{}
	svc.taskPublisher = pub
	if err := svc.requestMemoryConsolidation(t.Context(), &CreateMemoryResponse{Memory: entity.Memory{ID: "mem-owned"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.HandleSaveToMemoryTask(t.Context(), pub.messages[0].TaskID, "worker"); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 1 || len(store.updates) != 1 || store.updates[0].value["consolidation_failed_at"] == nil {
		t.Fatalf("empty reply calls %d, updates %+v", calls.Load(), store.updates)
	}
}

func TestMemoryRecoveryTriageProviderErrorStopsPass(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
	}{
		{"rate limit", &models.APIStatusError{Status: http.StatusTooManyRequests}},
		{"truncated unavailable response", fmt.Errorf("API request failed with status 503; failed to read error response: %w", io.ErrUnexpectedEOF)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := setupConsolidationTestDB(t)
			store := &consolidationDocEngine{rows: consolidationTestRows(2)}
			svc := NewMemoryMessageService(NewMemoryService(db, store))
			pub := &recordingTaskPublisher{}
			svc.taskPublisher = pub
			svc.triageTarget = func(context.Context, *CreateMemoryResponse) (*modelTarget, error) {
				return &modelTarget{ModelName: "judge"}, nil
			}
			calls := 0
			svc.triageJudge = func(context.Context, *modelTarget, consolidationSourceRow, []consolidationObservation) (*triageDecision, error) {
				calls++
				return nil, fmt.Errorf("judge request: %w", tc.err)
			}
			svc.consolidationChat = func(context.Context, *CreateMemoryResponse, string, string) (string, error) {
				t.Fatal("continued the pass after the provider error")
				return "", nil
			}
			if err := svc.requestMemoryConsolidation(t.Context(), &CreateMemoryResponse{Memory: entity.Memory{ID: "mem-1"}}); err != nil {
				t.Fatal(err)
			}
			if d, err := svc.HandleSaveToMemoryTask(t.Context(), pub.messages[0].TaskID, "worker"); d != MemoryTaskAcknowledge || err == nil {
				t.Fatalf("provider failure %v %v", d, err)
			}
			if calls != 1 || len(store.updates) > 0 || consolidationState(t, db, "mem-1").Status != entity.MemoryConsolidationFailed {
				t.Fatalf("calls %d updates %v", calls, store.updates)
			}
		})
	}
}

func TestMemoryRecoveryLeaseExpiryStopsModelCalls(t *testing.T) {
	now := memoryNow()
	previous := memoryNow
	var clock atomic.Int64
	clock.Store(now.UnixNano())
	memoryNow = func() time.Time { return time.Unix(0, clock.Load()).In(now.Location()) }
	t.Cleanup(func() { memoryNow = previous })
	db := setupConsolidationTestDB(t)
	store := &consolidationDocEngine{rows: consolidationTestRows(3)}
	svc := NewMemoryMessageService(NewMemoryService(db, store))
	pub := &recordingTaskPublisher{}
	svc.taskPublisher = pub
	calls := 0
	svc.consolidationChat = func(context.Context, *CreateMemoryResponse, string, string) (string, error) {
		calls++
		clock.Store(now.Add(memoryTaskLeaseTTL).UnixNano())
		return "malformed", nil
	}
	if err := svc.requestMemoryConsolidation(t.Context(), &CreateMemoryResponse{Memory: entity.Memory{ID: "mem-1"}}); err != nil {
		t.Fatal(err)
	}
	if d, err := svc.HandleSaveToMemoryTask(t.Context(), pub.messages[0].TaskID, "worker"); d != MemoryTaskLeaveUnsettled || !errors.Is(err, dao.ErrMemoryTaskLeaseLost) {
		t.Fatalf("lease expiry %v %v", d, err)
	}
	if calls != 1 || len(store.updates) != 0 {
		t.Fatalf("continued after expiry, calls %d updates %v", calls, store.updates)
	}
}

func TestMemoryRecoveryLeaseExpiryStopsLaterStamps(t *testing.T) {
	now := time.Now()
	pinMemoryNow(t, now)
	var expiry atomic.Int64
	expiry.Store(now.Add(memoryTaskLeaseTTL).UnixNano())
	ctx := context.WithValue(t.Context(), memoryLeaseKey{}, &expiry)
	store := &consolidationDocEngine{afterUpdate: func() { expiry.Store(now.UnixNano()) }}
	svc := NewMemoryMessageService(NewMemoryService(setupConsolidationTestDB(t), store))
	mem := &CreateMemoryResponse{Memory: entity.Memory{ID: "mem-1"}}
	rowByID := map[string]consolidationSourceRow{"mem-1_1": {ID: "mem-1_1"}, "mem-1_2": {ID: "mem-1_2"}}
	assigned := map[string]string{"mem-1_1": "obs-1", "mem-1_2": "obs-2"}
	err := svc.stampObservationRows(ctx, mem, "memory_t", rowByID, assigned, now.Format(memoryTimeLayout))
	if !errors.Is(err, dao.ErrMemoryTaskLeaseLost) || len(store.updates) != 1 {
		t.Fatalf("stamping after expiry produced %d updates and error %v", len(store.updates), err)
	}
}

func TestMemoryRecoveryLateRequestAlreadyHandled(t *testing.T) {
	db := setupConsolidationTestDB(t)
	svc := NewMemoryMessageService(NewMemoryService(db, &consolidationDocEngine{}))
	pub := &recordingTaskPublisher{}
	svc.taskPublisher = pub
	mem := &CreateMemoryResponse{Memory: entity.Memory{ID: "mem-1"}}
	if err := svc.requestMemoryConsolidation(t.Context(), mem); err != nil {
		t.Fatal(err)
	}
	id := pub.messages[0].TaskID
	claim, ok, err := svc.memoryTaskDAO.Claim(t.Context(), db, id, "old", memoryNow(), memoryTaskLeaseTTL, memoryTaskMaxAttempts)
	if err != nil || !ok {
		t.Fatalf("claim %v %v", ok, err)
	}
	if ok, err := dao.NewMemoryConsolidationDAO().MarkRunning(t.Context(), db, mem.ID, id, 1, memoryNow()); err != nil || !ok {
		t.Fatalf("running %v %v", ok, err)
	}
	seedStoredRecovery(t, db, "earlier", true)
	if _, err := svc.HandleSaveToMemoryTask(t.Context(), "earlier", "w"); err != nil {
		t.Fatal(err)
	}
	// The document set is empty after this pass handled the new row.
	if err := svc.finishConsolidation(t.Context(), claim.MemoryTask, "old", "done", false, ""); err != nil {
		t.Fatal(err)
	}
	if state := consolidationState(t, db, mem.ID); state.Status != entity.MemoryConsolidationIdle || len(pub.messages) != 1 {
		t.Fatalf("an empty batch was scheduled: %+v %v", state, pub.messages)
	}
}

func TestMemoryRecoverySearchErrorLeavesWaiting(t *testing.T) {
	db := setupConsolidationTestDB(t)
	store := &recoveryStore{searchErr: context.DeadlineExceeded}
	svc := NewMemoryMessageService(NewMemoryService(db, store))
	pub := &recordingTaskPublisher{}
	svc.taskPublisher = pub
	old := memoryNow().Add(-time.Hour)
	state := &entity.MemoryConsolidation{MemoryID: "mem-1", Status: entity.MemoryConsolidationWaiting}
	if err := dao.NewMemoryConsolidationDAO().Save(t.Context(), db, state, old); err != nil {
		t.Fatal(err)
	}
	if err := svc.ReconcileMemoryConsolidations(t.Context(), 100); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("read error %v", err)
	}
	if state := consolidationState(t, db, "mem-1"); state.Status != entity.MemoryConsolidationWaiting || len(pub.messages) != 0 {
		t.Fatalf("lost waiting request %+v", state)
	}
	store.searchErr = nil
	store.rows = consolidationTestRows(1)
	if err := svc.ReconcileMemoryConsolidations(t.Context(), 100); err != nil || len(pub.messages) != 1 {
		t.Fatalf("recovery %v %v", err, pub.messages)
	}
}

func TestMemoryRecoveryCandidateEmbeddingRateLimit(t *testing.T) {
	setupMemoryMessageTestDB(t)
	seedMemoryMessages(t)
	t.Setenv("ALLOW_ANY_HOST", "1")
	var calls atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = io.WriteString(w, `{"error":{"message":"traffic exceeds quota"}}`)
	}))
	defer provider.Close()
	extra, err := json.Marshal(map[string]string{"base_url": provider.URL})
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range []any{
		&entity.TenantModelProvider{ID: "emb-provider", UserID: "user-1", TenantID: "user-1", ProviderName: "OpenAI-API-Compatible"},
		&entity.TenantModelInstance{ID: "emb-instance", ProviderID: "emb-provider", InstanceName: "recovery", APIKey: "fixture-key", Status: "active", Extra: string(extra)},
		&entity.TenantModel{ID: "embd-1", ModelName: "embd-1", ProviderID: "emb-provider", InstanceID: "emb-instance", ModelType: int(entity.ModelTypeEmbedding), Status: "active", Extra: "{}"},
	} {
		if err := dao.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	rows := consolidationTestRows(1)
	rows[0]["id"] = "mem-owned_1"
	store := &consolidationDocEngine{rows: rows}
	svc := NewMemoryMessageService(NewMemoryService(dao.DB, store))
	pub := &recordingTaskPublisher{}
	svc.taskPublisher = pub
	svc.consolidationChat = func(context.Context, *CreateMemoryResponse, string, string) (string, error) {
		t.Fatal("continued merge after embedding rate limit")
		return "", nil
	}
	if err := svc.requestMemoryConsolidation(t.Context(), &CreateMemoryResponse{Memory: entity.Memory{ID: "mem-owned"}}); err != nil {
		t.Fatal(err)
	}
	d, err := svc.HandleSaveToMemoryTask(t.Context(), pub.messages[0].TaskID, "worker")
	if err == nil || d != MemoryTaskAcknowledge || calls.Load() == 0 || len(store.updates) != 0 {
		t.Fatalf("embedding failure %v %v, calls %d, updates %v", d, err, calls.Load(), store.updates)
	}
	if state := consolidationState(t, dao.DB, "mem-owned"); state.Status != entity.MemoryConsolidationFailed {
		t.Fatalf("state %+v", state)
	}
}

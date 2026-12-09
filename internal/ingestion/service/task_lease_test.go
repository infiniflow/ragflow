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
	"time"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/ingestion/testutil"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

func TestStaleReaperSkipsWorkerOnAnotherIngestor(t *testing.T) {
	db := testutil.SetupTestDB(t)
	defer testutil.ReplaceDBForTest(t, db)()
	_, _, docID, taskID := testutil.SeedTestData(t, db)
	kv := miniredis.RunT(t)
	worker := newUnitIngestor("worker", 1)
	worker.taskLeaseClient = redis.NewClient(&redis.Options{Addr: kv.Addr()})
	defer worker.taskLeaseClient.Close()
	sweeper := newUnitIngestor("sweeper", 1)
	sweeper.taskLeaseClient = redis.NewClient(&redis.Options{Addr: kv.Addr()})
	defer sweeper.taskLeaseClient.Close()

	started := make(chan struct{})
	done := make(chan struct{})
	worker.runDocumentTask = func(ctx context.Context, _ *entity.IngestionTask) error {
		close(started)
		<-ctx.Done()
		return ctx.Err()
	}
	handle := &fakeTaskHandle{msg: common.TaskMessage{TaskID: taskID, TaskType: common.TaskTypeIngestionTask}}
	go func() {
		defer close(done)
		worker.handleAndExecute(nil, handle)
	}()
	defer func() {
		worker.cancel()
		<-done
	}()
	select {
	case <-started:
	case <-done:
		t.Fatal("worker settled before starting the pipeline")
	case <-time.After(5 * time.Second):
		t.Fatal("worker did not start")
	}

	if err := db.Model(&entity.IngestionTask{}).Where("id = ?", taskID).
		UpdateColumn("update_time", time.Now().Add(-2*time.Hour).UnixMilli()).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&entity.Document{}).Where("id = ?", docID).
		UpdateColumn("progress", 0.5).Error; err != nil {
		t.Fatal(err)
	}
	if err := sweeper.reapStaleRunningTasks(t.Context()); err != nil {
		t.Fatal(err)
	}
	taskDAO := dao.NewIngestionTaskDAO()
	active, err := taskDAO.GetByID(t.Context(), db, taskID)
	if err != nil {
		t.Fatal(err)
	}
	if active.Status != common.RUNNING {
		t.Fatalf("active task status = %s, want RUNNING", active.Status)
	}
	doc, err := dao.NewDocumentDAO().GetByID(t.Context(), db, docID)
	if err != nil {
		t.Fatal(err)
	}
	if doc.Progress != 0.5 {
		t.Fatalf("active document progress = %v, want 0.5", doc.Progress)
	}
	run, err := dao.NewPipelineOperationLogDAO().GetByID(t.Context(), db, *active.PipelineLogID)
	if err != nil {
		t.Fatal(err)
	}
	if run.OperationStatus != string(entity.TaskStatusRunning) {
		t.Fatalf("active run status = %s, want running", run.OperationStatus)
	}

	// Let Redis observe the passage of half the TTL and wait for a live
	// worker heartbeat to renew it. Then remove the lease to force a loss.
	key := taskLeaseKeyPrefix + taskID
	kv.FastForward(taskLeaseTTL / 2)
	for deadline := time.Now().Add(taskLeaseRenewInterval + 5*time.Second); kv.TTL(key) <= taskLeaseTTL/2; {
		if time.Now().After(deadline) {
			t.Fatal("worker did not renew its execution lease")
		}
		time.Sleep(10 * time.Millisecond)
	}
	kv.Del(key)
	select {
	case <-done:
	case <-time.After(taskLeaseRenewInterval + 5*time.Second):
		t.Fatal("worker did not stop after losing its execution lease")
	}
	abandoned, err := taskDAO.GetByID(t.Context(), db, taskID)
	if err != nil {
		t.Fatal(err)
	}
	if abandoned.Status != common.RUNNING {
		t.Fatalf("worker changed status after lease loss: got %s, want RUNNING", abandoned.Status)
	}
	if err := sweeper.reapStaleRunningTasks(t.Context()); err != nil {
		t.Fatal(err)
	}
	reaped, err := taskDAO.GetByID(t.Context(), db, taskID)
	if err != nil {
		t.Fatal(err)
	}
	if reaped.Status != common.FAILED {
		t.Fatalf("abandoned task status = %s, want FAILED", reaped.Status)
	}
}

func TestExpiredTaskLeaseCannotReleaseReplacement(t *testing.T) {
	kv := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: kv.Addr()})
	defer client.Close()
	first := &Ingestor{taskLeaseClient: client}
	second := &Ingestor{taskLeaseClient: client}
	_, releaseFirst, err := first.tryTaskLease(t.Context(), "task")
	if err != nil || releaseFirst == nil {
		t.Fatalf("first claim: release=%v, err=%v", releaseFirst != nil, err)
	}
	kv.FastForward(taskLeaseTTL)
	_, releaseSecond, err := second.tryTaskLease(t.Context(), "task")
	if err != nil || releaseSecond == nil {
		releaseFirst()
		t.Fatalf("replacement claim: release=%v, err=%v", releaseSecond != nil, err)
	}
	defer releaseSecond()
	releaseFirst()
	if _, release, err := first.tryTaskLease(t.Context(), "task"); err != nil || release != nil {
		if release != nil {
			release()
		}
		t.Fatalf("claim after stale release: release=%v, err=%v", release != nil, err)
	}
}

// pauseAfterLeaseClaim holds the reaper before it can start its database
// transaction. Each ingestor still uses the real Redis client and worker path.
type pauseAfterLeaseClaim struct {
	claimed chan struct{}
	resume  <-chan struct{}
}

func (h pauseAfterLeaseClaim) DialHook(next redis.DialHook) redis.DialHook { return next }

func (h pauseAfterLeaseClaim) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return next
}

func (h pauseAfterLeaseClaim) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		err := next(ctx, cmd)
		if err == nil && cmd.Name() == "set" {
			close(h.claimed)
			<-h.resume
		}
		return err
	}
}

func TestExpiredReaperCannotSettleReplacementWorker(t *testing.T) {
	db := testutil.SetupTestDB(t)
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	defer testutil.ReplaceDBForTest(t, db)()
	_, _, docID, taskID := testutil.SeedTestData(t, db)
	oldTime := time.Now().Add(-2 * time.Hour).UnixMilli()
	if err := db.Model(&entity.IngestionTask{}).Where("id = ?", taskID).
		Updates(map[string]any{"status": common.RUNNING, "update_time": oldTime}).Error; err != nil {
		t.Fatal(err)
	}

	kv := miniredis.RunT(t)
	sweeper := newUnitIngestor("sweeper", 1)
	sweeper.staleTaskTimeout = time.Minute
	sweeper.taskLeaseClient = redis.NewClient(&redis.Options{Addr: kv.Addr()})
	defer sweeper.taskLeaseClient.Close()
	claimed := make(chan struct{})
	resume := make(chan struct{})
	resumeReaper := sync.OnceFunc(func() { close(resume) })
	sweeper.taskLeaseClient.AddHook(pauseAfterLeaseClaim{claimed: claimed, resume: resume})
	sweepResult := make(chan error, 1)
	go func() { sweepResult <- sweeper.reapStaleRunningTasks(t.Context()) }()
	defer resumeReaper()
	select {
	case <-claimed:
	case err := <-sweepResult:
		t.Fatalf("reaper exited before claiming the lease: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("reaper did not acquire the lease")
	}

	kv.FastForward(taskLeaseTTL + time.Second)
	worker := newUnitIngestor("worker", 1)
	worker.taskLeaseClient = redis.NewClient(&redis.Options{Addr: kv.Addr()})
	defer worker.taskLeaseClient.Close()
	started := make(chan struct{})
	done := make(chan struct{})
	worker.runDocumentTask = func(ctx context.Context, _ *entity.IngestionTask) error {
		close(started)
		<-ctx.Done()
		return ctx.Err()
	}
	handle := &fakeTaskHandle{msg: common.TaskMessage{TaskID: taskID, TaskType: common.TaskTypeIngestionTask}}
	go func() {
		defer close(done)
		worker.handleAndExecute(nil, handle)
	}()
	defer func() {
		worker.cancel()
		<-done
	}()
	select {
	case <-started:
	case <-done:
		t.Fatal("replacement worker settled without starting the pipeline")
	case <-time.After(5 * time.Second):
		t.Fatal("replacement worker did not start")
	}

	resumeReaper()
	select {
	case err := <-sweepResult:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("reaper did not finish after resuming")
	}
	task, err := dao.NewIngestionTaskDAO().GetByID(t.Context(), db, taskID)
	if err != nil {
		t.Fatal(err)
	}
	if task.Status != common.RUNNING || task.UpdateTime == nil || *task.UpdateTime <= oldTime {
		t.Fatalf("replacement task lost its claim: %+v", task)
	}
	doc, err := dao.NewDocumentDAO().GetByID(t.Context(), db, docID)
	if err != nil {
		t.Fatal(err)
	}
	if doc.Progress < 0 {
		t.Fatalf("reaper changed replacement document progress to %v", doc.Progress)
	}
	run, err := dao.NewPipelineOperationLogDAO().GetByID(t.Context(), db, *task.PipelineLogID)
	if err != nil {
		t.Fatal(err)
	}
	if run.OperationStatus != string(entity.TaskStatusRunning) {
		t.Fatalf("replacement run status = %s, want running", run.OperationStatus)
	}
}

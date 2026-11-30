//go:build integration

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
	"net"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/engine"
	natsengine "ragflow/internal/engine/nats"
	"ragflow/internal/entity"
	"ragflow/internal/ingestion/testutil"
	servicepkg "ragflow/internal/service"

	"github.com/nats-io/nats-server/v2/server"
)

func setupRealNatsCluster(t *testing.T) (host string, port int) {
	t.Helper()
	// JetStream can still write consumer state while the store is being removed,
	// which surfaced as "directory not empty" from t.TempDir's cleanup and
	// failed the test after it had passed. Own the directory and retry the
	// removal instead.
	storeDir, err := os.MkdirTemp("", "ragflow-nats-store-")
	if err != nil {
		t.Fatalf("create JetStream store dir: %v", err)
	}
	// Registered before the server cleanup so it runs after it.
	t.Cleanup(func() { removeStoreDir(t, storeDir) })
	opts := &server.Options{
		Port:      -1,
		JetStream: true,
		StoreDir:  storeDir,
		NoLog:     true,
		NoSigs:    true,
	}
	ns, err := server.NewServer(opts)
	if err != nil {
		t.Fatalf("create embedded NATS server: %v", err)
	}
	ns.Start()
	if !ns.ReadyForConnections(10 * time.Second) {
		ns.Shutdown()
		ns.WaitForShutdown()
		t.Fatal("embedded NATS server did not become ready within 10s")
	}
	t.Cleanup(func() {
		ns.Shutdown()
		ns.WaitForShutdown()
	})
	addr := ns.Addr().(*net.TCPAddr)
	return "127.0.0.1", addr.Port
}

func removeStoreDir(t *testing.T, dir string) {
	t.Helper()
	var err error
	for attempt := 0; attempt < 20; attempt++ {
		if err = os.RemoveAll(dir); err == nil {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Errorf("remove JetStream store dir %s: %v", dir, err)
}

type recordingSettlementHandle struct {
	common.TaskHandle
	ackCalls  int
	nackCalls int
	ackErr    error
}

func (h *recordingSettlementHandle) Ack() error {
	h.ackCalls++
	h.ackErr = h.TaskHandle.Ack()
	return h.ackErr
}

func (h *recordingSettlementHandle) Nack() error {
	h.nackCalls++
	return h.TaskHandle.Nack()
}

func TestIntegration_IngestionDeliveryLimit(t *testing.T) {
	host, port := setupRealNatsCluster(t)
	queue := natsengine.NewNatsEngine(host, port)
	if err := queue.Init(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = queue.Close() })
	if err := queue.InitConsumer(common.TaskSubject); err != nil {
		t.Fatal(err)
	}
	publisher := servicepkg.NewMessageQueueTaskPublisherWithEngine(queue)
	for _, tc := range []struct {
		name     string
		delivery int
		status   string
		want     string
		wantRuns int
	}{
		{name: "penultimate delivery retries", delivery: 15, status: common.RUNNING, want: common.COMPLETED, wantRuns: 1},
		{name: "last delivery settles interrupted task", delivery: 16, status: common.RUNNING, want: common.FAILED},
		{name: "last delivery preserves completed task", delivery: 16, status: common.COMPLETED, want: common.COMPLETED},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testutil.SetupTestDB(t)
			t.Cleanup(testutil.ReplaceDBForTest(t, db))
			_, _, docID, taskID := testutil.SeedTestData(t, db)
			if err := db.Model(&entity.IngestionTask{}).Where("id = ?", taskID).Update("status", tc.status).Error; err != nil {
				t.Fatal(err)
			}

			if err := publisher.PublishTaskMessage(common.DefaultTierSubject(), common.TaskMessage{
				TaskID: taskID, TaskType: common.TaskTypeIngestionTask,
			}); err != nil {
				t.Fatal(err)
			}
			ingestor := newUnitIngestor("test-delivery-limit", 1)
			t.Cleanup(ingestor.cancel)
			runs := 0
			ingestor.runDocumentTask = func(context.Context, *entity.IngestionTask) error {
				runs++
				if tc.want == common.FAILED {
					// Another interruption leaves RUNNING without committing a terminal state.
					ingestor.cancel()
					return context.Canceled
				}
				return nil
			}
			var lastHandle *recordingSettlementHandle
			for delivery := 1; delivery <= tc.delivery; delivery++ {
				ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
				handle, err := queue.PullMessageForTier(ctx, common.TierDefault)
				cancel()
				if err != nil || handle == nil {
					t.Fatalf("pull delivery %d: handle=%v err=%v", delivery, handle, err)
				}
				if delivery == tc.delivery {
					lastHandle = &recordingSettlementHandle{TaskHandle: handle}
					ingestor.handleAndExecute(nil, lastHandle)
					break
				}
				// Use Nack to advance the real delivery counter without waiting for AckWait.
				if err := handle.Nack(); err != nil {
					t.Fatalf("nack delivery %d: %v", delivery, err)
				}
			}

			var task entity.IngestionTask
			if err := db.First(&task, "id = ?", taskID).Error; err != nil {
				t.Fatal(err)
			}
			if task.Status != tc.want {
				t.Fatalf("after delivery %d, ingestion task status = %q, want %q", tc.delivery, task.Status, tc.want)
			}
			if runs != tc.wantRuns {
				t.Errorf("pipeline runs = %d, want %d", runs, tc.wantRuns)
			}
			if lastHandle.ackCalls != 1 || lastHandle.nackCalls != 0 || lastHandle.ackErr != nil {
				t.Errorf("want one successful Ack and no Nack, got Ack=%d Nack=%d Ack error=%v",
					lastHandle.ackCalls, lastHandle.nackCalls, lastHandle.ackErr)
			}
			if tc.want == common.FAILED {
				var doc entity.Document
				if err := db.First(&doc, "id = ?", docID).Error; err != nil {
					t.Fatal(err)
				}
				if doc.Progress != -1 {
					t.Errorf("document progress = %v, want -1", doc.Progress)
				}
				var run entity.PipelineOperationLog
				if err := db.First(&run, "id = ?", *task.PipelineLogID).Error; err != nil {
					t.Fatal(err)
				}
				if run.OperationStatus != string(entity.TaskStatusFail) {
					t.Errorf("pipeline run status = %q, want FAIL", run.OperationStatus)
				}
				var terminal entity.IngestionTaskLog
				if err := db.Where("pipeline_log_id = ? AND event_type = ?", run.ID, dao.EventTypeTerminal).First(&terminal).Error; err != nil {
					t.Fatal(err)
				}
				if !strings.Contains(terminal.Message, "delivery limit") {
					t.Errorf("terminal message lacks delivery limit reason: %q", terminal.Message)
				}
			}
		})
	}
}

// TestIntegration_MultiInstanceSharedConsumerNoOverExecution verifies TaskRP.md §6.2:
// Multiple ingestor instances sharing the same JetStream durable consumer (RAGFLOW_CONSUMER)
// compete for tasks without duplicate or overlapping execution while the broker is healthy.
func TestIntegration_MultiInstanceSharedConsumerNoOverExecution(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()

	host, port := setupRealNatsCluster(t)

	// Engine 1 initializes stream and consumer
	engine1 := natsengine.NewNatsEngine(host, port)
	if err := engine1.Init(); err != nil {
		t.Fatalf("engine1.Init: %v", err)
	}
	if err := engine1.InitConsumer(common.TaskSubject); err != nil {
		t.Fatalf("engine1.InitConsumer: %v", err)
	}

	// Engine 2 connects to the same stream and consumer
	engine2 := natsengine.NewNatsEngine(host, port)
	if err := engine2.Init(); err != nil {
		t.Fatalf("engine2.Init: %v", err)
	}
	if err := engine2.InitConsumer(common.TaskSubject); err != nil {
		t.Fatalf("engine2.InitConsumer: %v", err)
	}

	const taskCount = 6
	taskIDs := seedBurstTasks(t, db, taskCount)
	for _, id := range taskIDs {
		if err := db.Model(&entity.IngestionTask{}).Where("id = ?", id).
			Update("status", common.SCHEDULED).Error; err != nil {
			t.Fatalf("schedule task %s: %v", id, err)
		}
	}

	var mu sync.Mutex
	executionCounts := make(map[string]int)
	var activeConcurrentRuns atomic.Int32
	var maxConcurrentObserved atomic.Int32

	runner := func(ctx context.Context, task *entity.IngestionTask) error {
		cur := activeConcurrentRuns.Add(1)
		defer activeConcurrentRuns.Add(-1)
		for {
			oldMax := maxConcurrentObserved.Load()
			if cur <= oldMax || maxConcurrentObserved.CompareAndSwap(oldMax, cur) {
				break
			}
		}

		mu.Lock()
		executionCounts[task.ID]++
		mu.Unlock()

		time.Sleep(30 * time.Millisecond)
		return nil
	}

	// Point the global MQ engine to engine1 then construct ingestor1, then to
	// engine2 and construct ingestor2. newUnitIngestor snapshots the global MQ
	// engine at construction time and Start reads the injected deps.MQ, so the
	// engine must be set on the global before each ingestor is built (not after).
	previousEngine := engine.GetMessageQueueEngine()
	t.Cleanup(func() { engine.SetMessageQueueEngine(previousEngine) })

	engine.SetMessageQueueEngine(engine1)
	ingestor1 := newUnitIngestor("instance-1", 2)
	ingestor1.runDocumentTask = runner

	engine.SetMessageQueueEngine(engine2)
	ingestor2 := newUnitIngestor("instance-2", 2)
	ingestor2.runDocumentTask = runner

	if err := ingestor1.Start(); err != nil {
		t.Fatalf("ingestor1.Start: %v", err)
	}
	t.Cleanup(func() { ingestor1.Stop(context.Background()) })

	if err := ingestor2.Start(); err != nil {
		t.Fatalf("ingestor2.Start: %v", err)
	}
	t.Cleanup(func() { ingestor2.Stop(context.Background()) })

	// Publish tasks
	for _, id := range taskIDs {
		payload, err := json.Marshal(common.TaskMessage{
			TaskID:   id,
			TaskType: common.TaskTypeIngestionTask,
		})
		if err != nil {
			t.Fatalf("marshal task %s: %v", id, err)
		}
		if err := engine1.PublishTask(common.TaskSubject, payload); err != nil {
			t.Fatalf("publish task %s: %v", id, err)
		}
	}

	// Wait for all tasks to be completed in DB
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		var completedCount int64
		db.Model(&entity.IngestionTask{}).Where("id IN ? AND status = ?", taskIDs, common.COMPLETED).Count(&completedCount)
		if int(completedCount) == taskCount {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}

	mu.Lock()
	defer mu.Unlock()
	for _, id := range taskIDs {
		if count := executionCounts[id]; count != 1 {
			t.Fatalf("task %s execution count = %d, want 1 during healthy shared-consumer delivery", id, count)
		}
	}
	t.Logf("Multi-instance executed %d tasks cleanly. Max concurrency across instances = %d", taskCount, maxConcurrentObserved.Load())
}

// TestIntegration_SlowTaskHeartbeatPreventsPrematureRedelivery verifies TaskRP.md §6.2:
// Under the NATS consumer's BackOff schedule (first retry window = 5s), a task whose execution
// takes longer than 5s is NOT redelivered mid-flight because the worker's heartbeat calls InProgress.
func TestIntegration_SlowTaskHeartbeatPreventsPrematureRedelivery(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()

	host, port := setupRealNatsCluster(t)
	mq := natsengine.NewNatsEngine(host, port)
	if err := mq.Init(); err != nil {
		t.Fatalf("mq.Init: %v", err)
	}
	if err := mq.InitConsumer(common.TaskSubject); err != nil {
		t.Fatalf("mq.InitConsumer: %v", err)
	}

	_, _, _, taskID := testutil.SeedTestData(t, db)
	if err := db.Model(&entity.IngestionTask{}).Where("id = ?", taskID).
		Update("status", common.SCHEDULED).Error; err != nil {
		t.Fatalf("schedule task %s: %v", taskID, err)
	}

	// Set the global MQ engine before constructing the ingestor: newUnitIngestor
	// snapshots the global at construction and Start reads the injected deps.MQ.
	previousEngine := engine.GetMessageQueueEngine()
	engine.SetMessageQueueEngine(mq)
	t.Cleanup(func() { engine.SetMessageQueueEngine(previousEngine) })

	ingestor := newUnitIngestor("slow-task-ingestor", 1)
	ingestor.heartbeatInterval = 1 * time.Second // comfortably below BackOff[0] = 5s

	taskExecutionStarted := make(chan struct{})
	var executions atomic.Int32

	ingestor.runDocumentTask = func(ctx context.Context, task *entity.IngestionTask) error {
		executions.Add(1)
		close(taskExecutionStarted)
		// Simulate a slow task that runs for 6 seconds (> 5s BackOff[0])
		select {
		case <-time.After(6 * time.Second):
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}

	if err := ingestor.Start(); err != nil {
		t.Fatalf("ingestor.Start: %v", err)
	}
	t.Cleanup(func() { ingestor.Stop(context.Background()) })

	payload, err := json.Marshal(common.TaskMessage{
		TaskID:   taskID,
		TaskType: common.TaskTypeIngestionTask,
	})
	if err != nil {
		t.Fatalf("marshal task: %v", err)
	}
	if err := mq.PublishTask(common.TaskSubject, payload); err != nil {
		t.Fatalf("publish task: %v", err)
	}

	select {
	case <-taskExecutionStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("task execution did not start")
	}

	// While task is still running at t = 5.5s (after BackOff[0] elapsed):
	// A manual pull on the same consumer must find NO messages available,
	// because the heartbeat extended the lease.
	time.Sleep(5500 * time.Millisecond)

	pullCtx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	handles, err := mq.PullMessages(pullCtx, 1)
	if err != nil {
		t.Fatalf("PullMessages: %v", err)
	}
	if len(handles) != 0 {
		t.Fatalf("expected 0 redelivered messages while task is running with heartbeat, got %d", len(handles))
	}

	// Wait for task completion
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		var task entity.IngestionTask
		if err := db.Where("id = ?", taskID).First(&task).Error; err == nil && task.Status == common.COMPLETED {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}

	if executions.Load() != 1 {
		t.Fatalf("task executions = %d, want 1 (heartbeat should prevent second delivery)", executions.Load())
	}
}

// TestIntegration_ShutdownRedeliveryRecovery verifies TaskRP.md §6.2 item 4:
// After an ingestor shutdown times out under full load (SIGTERM simulation):
//   - Already finished tasks are settled (Acked) and never redelivered;
//   - In-flight uncompleted tasks have their leases abandoned (stopActiveLeases),
//     and are redelivered by the broker to a successor ingestor and completed.
func TestIntegration_ShutdownRedeliveryRecovery(t *testing.T) {
	db := testutil.SetupTestDB(t)
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("get test database: %v", err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	cleanup := testutil.ReplaceDBForTest(t, db)
	t.Cleanup(cleanup)

	host, port := setupRealNatsCluster(t)
	mq := natsengine.NewNatsEngine(host, port)
	if err := mq.Init(); err != nil {
		t.Fatalf("mq.Init: %v", err)
	}
	if err := mq.InitConsumer(common.TaskSubject); err != nil {
		t.Fatalf("mq.InitConsumer: %v", err)
	}

	previousEngine := engine.GetMessageQueueEngine()
	engine.SetMessageQueueEngine(mq)
	t.Cleanup(func() { engine.SetMessageQueueEngine(previousEngine) })

	// Seed two tasks: taskA (fast) and taskB (slow, will be in-flight during SIGTERM)
	taskIDs := seedBurstTasks(t, db, 2)
	taskIDA := taskIDs[0]
	taskIDB := taskIDs[1]

	for _, id := range []string{taskIDA, taskIDB} {
		if err := db.Model(&entity.IngestionTask{}).Where("id = ?", id).
			Update("status", common.SCHEDULED).Error; err != nil {
			t.Fatalf("schedule task %s: %v", id, err)
		}
	}

	ingestor1 := newUnitIngestor("shutdown-ingestor-1", 2)
	ingestor1.heartbeatInterval = 500 * time.Millisecond

	taskBStarted := make(chan struct{})
	releaseTaskB := make(chan struct{})
	var releaseTaskBOnce sync.Once
	var (
		taskAExecutions atomic.Int32
		taskBExecutions atomic.Int32
	)

	ingestor1.runDocumentTask = func(ctx context.Context, task *entity.IngestionTask) error {
		if task.ID == taskIDA {
			taskAExecutions.Add(1)
			return nil
		}
		if task.ID == taskIDB {
			taskBExecutions.Add(1)
			close(taskBStarted)
			// Keep the worker in flight until Stop has abandoned its lease,
			// as with a native parser that cannot honor cancellation immediately.
			<-releaseTaskB
			return ctx.Err()
		}
		return nil
	}

	if err := ingestor1.Start(); err != nil {
		t.Fatalf("ingestor1.Start: %v", err)
	}
	t.Cleanup(func() {
		releaseTaskBOnce.Do(func() { close(releaseTaskB) })
		stopCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		ingestor1.Stop(stopCtx)
		if stopCtx.Err() != nil {
			t.Error("ingestor1 workers did not exit during cleanup")
		}
	})

	// Publish taskA and taskB
	for _, id := range []string{taskIDA, taskIDB} {
		payload, err := json.Marshal(common.TaskMessage{
			TaskID:   id,
			TaskType: common.TaskTypeIngestionTask,
		})
		if err != nil {
			t.Fatalf("marshal %s: %v", id, err)
		}
		if err := mq.PublishTask(common.TaskSubject, payload); err != nil {
			t.Fatalf("publish %s: %v", id, err)
		}
	}

	// Wait for taskB to start execution and taskA to complete
	select {
	case <-taskBStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("taskB execution did not start")
	}
	deadlineA := time.Now().Add(5 * time.Second)
	taskACompleted := false
	for time.Now().Before(deadlineA) {
		var taskA entity.IngestionTask
		if err := db.Where("id = ?", taskIDA).First(&taskA).Error; err == nil && taskA.Status == common.COMPLETED {
			taskACompleted = true
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !taskACompleted {
		t.Fatal("taskA did not complete before shutdown")
	}

	// Simulate SIGTERM with 200ms graceful shutdown timeout (which will time out for taskB)
	stopCtx, stopCancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer stopCancel()
	ingestor1.Stop(stopCtx)
	if !ingestor1.stopLeases.Load() {
		t.Fatal("shutdown did not abandon the in-flight broker lease")
	}
	// Join the abandoned worker before starting its successor. It must leave
	// taskB RUNNING and unacknowledged so that the broker can redeliver it.
	releaseTaskBOnce.Do(func() { close(releaseTaskB) })
	joinCtx, joinCancel := context.WithTimeout(context.Background(), 5*time.Second)
	ingestor1.Stop(joinCtx)
	joinCancel()
	if joinCtx.Err() == context.DeadlineExceeded {
		t.Fatal("abandoned ingestor1 worker did not exit")
	}
	var interruptedTask entity.IngestionTask
	if err := db.Where("id = ?", taskIDB).First(&interruptedTask).Error; err != nil {
		t.Fatalf("read interrupted taskB: %v", err)
	}
	if interruptedTask.Status != common.RUNNING {
		t.Fatalf("interrupted taskB status = %s, want %s", interruptedTask.Status, common.RUNNING)
	}

	// Ingestor1 timed out and cancelled taskB, calling stopActiveLeases().
	// Now start ingestor2 to recover un-acked tasks from the shared consumer.
	ingestor2 := newUnitIngestor("recovery-ingestor-2", 2)
	ingestor2.heartbeatInterval = 500 * time.Millisecond

	var (
		taskAExec2 atomic.Int32
		taskBExec2 atomic.Int32
	)
	ingestor2.runDocumentTask = func(ctx context.Context, task *entity.IngestionTask) error {
		if task.ID == taskIDA {
			taskAExec2.Add(1)
			return nil
		}
		if task.ID == taskIDB {
			taskBExec2.Add(1)
			return nil
		}
		return nil
	}

	if err := ingestor2.Start(); err != nil {
		t.Fatalf("ingestor2.Start: %v", err)
	}
	defer ingestor2.Stop(context.Background())

	// Wait for taskB to be redelivered and completed by ingestor2
	deadlineB := time.Now().Add(12 * time.Second)
	taskBCompleted := false
	for time.Now().Before(deadlineB) {
		var taskB entity.IngestionTask
		if err := db.Where("id = ?", taskIDB).First(&taskB).Error; err == nil && taskB.Status == common.COMPLETED {
			taskBCompleted = true
			break
		}
		time.Sleep(100 * time.Millisecond)
	}

	if !taskBCompleted {
		var taskB entity.IngestionTask
		_ = db.Where("id = ?", taskIDB).First(&taskB).Error
		t.Fatalf("taskB was not redelivered and completed after ingestor1 shutdown: status=%s, original executions=%d, recovery executions=%d",
			taskB.Status, taskBExecutions.Load(), taskBExec2.Load())
	}

	// Assertions:
	if taskAExecutions.Load() != 1 || taskBExecutions.Load() != 1 {
		t.Fatalf("original executions: taskA=%d taskB=%d, want one each", taskAExecutions.Load(), taskBExecutions.Load())
	}
	// 1. taskA was settled by ingestor1 and NEVER executed by ingestor2 (no duplicate delivery)
	if taskAExec2.Load() != 0 {
		t.Fatalf("taskA was redelivered to ingestor2 (%d times), but it was already completed and Acked", taskAExec2.Load())
	}
	// 2. taskB was executed once on ingestor2 to completion
	if taskBExec2.Load() != 1 {
		t.Fatalf("taskB executions on ingestor2 = %d, want 1", taskBExec2.Load())
	}
}

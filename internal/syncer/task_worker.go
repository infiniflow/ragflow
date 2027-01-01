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

package syncer

import (
	"context"
	"errors"
	"fmt"
	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/service"
	"sync"
	"time"

	"go.uber.org/zap"
)

// TaskWorker consumes claimed task envelopes and runs coordinators.
type TaskWorker struct {
	queue       <-chan TaskEnvelope
	taskDAO     *dao.SyncTaskDAO
	taskService *service.SyncTaskService
	coordinator *TaskCoordinator
	locker      ConnectorLocker
	scheduler   *Scheduler
}

const (
	rescheduleClaimedAttempts   = 3
	rescheduleClaimedRetryDelay = 50 * time.Millisecond
)

// NewTaskWorker creates a bounded task worker pool.
func NewTaskWorker(queue <-chan TaskEnvelope, taskDAO *dao.SyncTaskDAO, taskService *service.SyncTaskService, coordinator *TaskCoordinator, locker ConnectorLocker) *TaskWorker {
	return &TaskWorker{queue: queue, taskDAO: taskDAO, taskService: taskService, coordinator: coordinator, locker: locker}
}

// WithScheduler attaches the event scheduler used for one-shot task publishing.
func (w *TaskWorker) WithScheduler(scheduler *Scheduler) *TaskWorker {
	w.scheduler = scheduler
	return w
}

// Run starts worker goroutines and blocks until context cancellation.
func (w *TaskWorker) Run(ctx context.Context, concurrency int) {
	var wg sync.WaitGroup
	for i := 0; i < concurrency; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			w.loop(ctx)
		}()
	}
	<-ctx.Done()
	wg.Wait()
}

// loop handles queue messages until cancellation.
func (w *TaskWorker) loop(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case envelope := <-w.queue:
			w.handle(ctx, envelope)
		}
	}
}

// handle loads a claimed task and executes it under the connector lock.
func (w *TaskWorker) handle(ctx context.Context, envelope TaskEnvelope) {
	// start heartbeat, communication with nats
	if envelope.Handle != nil && envelope.stopHeartbeat == nil {
		envelope.stopHeartbeat = startHandleHeartbeat(ctx, envelope.Handle)
	}
	defer stopEnvelopeHeartbeat(envelope)

	if envelope.Handle != nil {
		// claim a task(sync/ prune)
		claimed, err := w.taskService.Claim(ctx, envelope.TaskID)
		if err != nil {
			_ = envelope.Handle.Nack()
			return
		}
		if !claimed {
			status, found, statusErr := w.taskDAO.GetTaskStatus(ctx, envelope.TaskID)
			if statusErr != nil {
				common.Warn("syncer unclaimed task status lookup failed", zap.String("task_id", envelope.TaskID), zap.Error(statusErr))
				_ = envelope.Handle.Nack()
				return
			}
			if status == dao.SyncStatusRunning {
				_ = envelope.Handle.Nack()
				return
			}
			_ = envelope.Handle.Ack()
			if found && status == dao.SyncStatusSchedule {
				w.scheduleRetry(ctx, envelope.TaskID, 3*time.Second)
			}
			return
		}
	}

	// get the whole context by task_id from nats
	taskContext, err := w.taskDAO.GetTaskContext(ctx, envelope.TaskID)
	if err != nil {
		if ctx.Err() != nil { // exiting
			if _, err = w.rescheduleClaimed(context.WithoutCancel(ctx), envelope.TaskID, nil); err != nil {
				common.Warn("syncer task reschedule failed after context cancellation", zap.String("task_id", envelope.TaskID), zap.Error(err))
			}
			nackEnvelope(envelope)
			return
		}
		if failErr := w.taskDAO.FailTask(ctx, envelope.TaskID, syncTaskErrorMessage(err), 1); failErr != nil { // getContext failed
			if _, err = w.rescheduleClaimed(context.WithoutCancel(ctx), envelope.TaskID, nil); err != nil {
				common.Warn("syncer task reschedule failed after context load failure", zap.String("task_id", envelope.TaskID), zap.Error(err))
			}
			nackEnvelope(envelope)
			return
		}
		recordTaskEvent(envelope.TaskID, dao.EventTypeTerminal, "setup", "[ERROR] Could not load sync task configuration")
		ackEnvelope(envelope)
		return
	}

	// lock the connector and the KB
	lease, locked, lockErr := w.locker.TryLock(taskContext.Connector.ID, taskContext.Knowledgebase.ID)
	if lockErr != nil {
		recordTaskEvent(taskContext.Task.ID, dao.EventTypeSystem, "setup", "[WARN] Could not acquire connector lock")
		common.Warn("syncer connector lock acquisition failed", zap.String("task_id", taskContext.Task.ID), zap.Error(lockErr))
		restored, rescheduleErr := w.rescheduleClaimed(context.WithoutCancel(ctx), taskContext.Task.ID, taskContext.Task.TimeStarted)
		if rescheduleErr != nil {
			common.Warn("syncer task reschedule failed after lock error", zap.String("task_id", taskContext.Task.ID), zap.Error(rescheduleErr))
			nackEnvelope(envelope)
			return
		}
		if restored {
			w.scheduleRetry(context.WithoutCancel(ctx), taskContext.Task.ID, connectorLockRetryDelay)
		}
		ackEnvelope(envelope)
		return
	}
	if !locked {
		restored, rescheduleErr := w.rescheduleClaimed(context.WithoutCancel(ctx), taskContext.Task.ID, taskContext.Task.TimeStarted)
		if rescheduleErr != nil {
			common.Warn("syncer task reschedule failed after lock contention", zap.String("task_id", taskContext.Task.ID), zap.Error(rescheduleErr))
			nackEnvelope(envelope)
			return
		}
		if restored {
			w.scheduleRetry(ctx, taskContext.Task.ID, connectorLockRetryDelay)
		}
		ackEnvelope(envelope)
		return
	}
	defer w.locker.Unlock(taskContext.Connector.ID, taskContext.Knowledgebase.ID)

	startedAt := time.Now()
	recordTaskEvent(envelope.TaskID, dao.EventTypeSystem, taskContext.Task.TaskType, "Task started")
	outcome, err := w.coordinator.Execute(ctx, taskContext, lease)
	if err != nil { // execute the task(sync/ prune)
		logSyncTaskDuration(taskContext, startedAt) // test sync task run time
		if errors.Is(err, errSyncTaskCanceled) {    // task is canceled by the user
			recordTaskEvent(envelope.TaskID, dao.EventTypeTerminal, taskContext.Task.TaskType, "Task cancelled")
			ackEnvelope(envelope)
			return
		}
		if lost := lease.isLost(); lost || ctx.Err() != nil { // the task is canceled by system, this need to rerun
			w.handleInterruptedExecution(ctx, envelope, taskContext, lost)
			return
		}
		maxRetries := maxTaskRetries(err)
		attempts, failed, transientErr := w.taskDAO.HandleTransientFailure(ctx, taskContext.Task.ID, taskContext.Connector.ID, syncTaskErrorMessage(err), taskErrorClass(err), maxRetries)
		if transientErr != nil {
			if _, rescheduleErr := w.rescheduleClaimed(context.WithoutCancel(ctx), taskContext.Task.ID, taskContext.Task.TimeStarted); rescheduleErr != nil {
				common.Warn("syncer task reschedule failed after failure handling error", zap.String("task_id", taskContext.Task.ID), zap.Error(rescheduleErr))
			}
			nackEnvelope(envelope)
			return
		}
		logSyncRetry(taskContext, attempts, failed, maxRetries, err)
		if failed {
			recordTaskEvent(envelope.TaskID, dao.EventTypeTerminal, taskContext.Task.TaskType, fmt.Sprintf("[ERROR] Task failed after %d attempts", attempts))
		} else if attempts > 0 {
			delay := transientRetryDelay(attempts)
			recordTaskEvent(envelope.TaskID, dao.EventTypeSystem, taskContext.Task.TaskType, fmt.Sprintf("[WARN] Attempt %d failed. Retrying in %s", attempts, delay))
			w.scheduleRetry(ctx, taskContext.Task.ID, delay)
		} else {
			w.scheduleRetry(ctx, taskContext.Task.ID, transientRetryDelay(attempts))
		}
		ackEnvelope(envelope)
		return
	}
	logSyncTaskDuration(taskContext, startedAt)
	recordTaskEvent(envelope.TaskID, dao.EventTypeTerminal, taskContext.Task.TaskType, "Task completed")
	w.scheduleNext(ctx, outcome.NextTaskID)
	ackEnvelope(envelope)
}

// handleInterruptedExecution queues a claimed task to run again after a shutdown
// or, when lost is set, after its connector lock was lost. Neither uses a retry.
func (w *TaskWorker) handleInterruptedExecution(ctx context.Context, envelope TaskEnvelope, taskContext dao.SyncTaskContext, lost bool) {
	restored, rescheduleErr := w.rescheduleClaimed(context.WithoutCancel(ctx), taskContext.Task.ID, taskContext.Task.TimeStarted)
	if rescheduleErr != nil {
		common.Warn("syncer task reschedule failed after execution cancellation", zap.String("task_id", taskContext.Task.ID), zap.Error(rescheduleErr))
		nackEnvelope(envelope)
		return
	}
	if restored {
		message, delay := "[WARN] Worker stopped. Task queued to resume", 3*time.Second
		if lost {
			message, delay = "[WARN] Connector lock lost. Task queued to resume", connectorLockRetryDelay
		}
		recordTaskEvent(envelope.TaskID, dao.EventTypeSystem, taskContext.Task.TaskType, message)
		w.scheduleRetry(context.WithoutCancel(ctx), taskContext.Task.ID, delay)
	}
	ackEnvelope(envelope)
}

func (w *TaskWorker) scheduleNext(ctx context.Context, taskID string) {
	if w.scheduler == nil || taskID == "" {
		return
	}
	task, err := w.taskDAO.GetScheduledTask(ctx, taskID)
	if err != nil {
		common.Warn("syncer schedule next task lookup failed", zap.String("task_id", taskID), zap.Error(err))
		return
	}
	if err = w.scheduler.ScheduleTask(ctx, task); err != nil {
		common.Warn("syncer schedule next task failed", zap.String("task_id", taskID), zap.Error(err))
	}
}

// scheduleRetry schedule retry when web error occurred
func (w *TaskWorker) scheduleRetry(ctx context.Context, taskID string, delay time.Duration) {
	if w.scheduler == nil || taskID == "" {
		return
	}
	if err := w.scheduler.ScheduleTaskAfter(ctx, taskID, delay); err != nil {
		common.Warn("syncer retry task publish failed", zap.String("task_id", taskID), zap.Duration("delay", delay), zap.Error(err))
	}
}

func (w *TaskWorker) rescheduleClaimed(ctx context.Context, taskID string, startedAt *time.Time) (bool, error) {
	if w == nil || w.taskDAO == nil || taskID == "" {
		return false, nil
	}
	var err error
	for attempt := 0; attempt < rescheduleClaimedAttempts; attempt++ {
		var restored bool
		restored, err = w.taskDAO.RescheduleClaimed(ctx, taskID, startedAt)
		if err == nil {
			return restored, nil
		}
		if attempt == rescheduleClaimedAttempts-1 {
			break
		}
		select {
		case <-ctx.Done():
			return false, errors.Join(err, ctx.Err())
		case <-time.After(rescheduleClaimedRetryDelay):
		}
	}
	return false, err
}

func syncTaskErrorMessage(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// transientRetryDelay returns the exponential backoff before the next task
// retry: 10s, 20s, 40s, ... capped at 320s.
func transientRetryDelay(attempts int64) time.Duration {
	if attempts < 1 {
		attempts = 1
	}

	shift := attempts - 1
	if shift > 5 {
		shift = 5
	}
	return time.Duration(1<<shift) * 10 * time.Second
}

func logSyncRetry(taskContext dao.SyncTaskContext, attempts int64, failed bool, maxRetries int64, err error) {
	message := "sync task retry scheduled"
	if failed {
		message = "sync task failed after retries"
	}
	common.Warn(
		message,
		zap.String("task_id", taskContext.Task.ID),
		zap.String("connector_id", taskContext.Connector.ID),
		zap.String("kb_id", taskContext.Knowledgebase.ID),
		zap.String("source", taskContext.Connector.Source),
		zap.Int64("attempts", attempts),
		zap.Int64("max_retries", maxRetries),
		zap.Error(err),
	)
}

func ackEnvelope(envelope TaskEnvelope) {
	if envelope.Handle != nil {
		_ = envelope.Handle.Ack()
	}
}

func nackEnvelope(envelope TaskEnvelope) {
	if envelope.Handle != nil {
		_ = envelope.Handle.Nack()
	}
}

func stopEnvelopeHeartbeat(envelope TaskEnvelope) {
	if envelope.stopHeartbeat != nil {
		envelope.stopHeartbeat()
	}
}

// startHandleHeartbeat start handle heartbeat
func startHandleHeartbeat(ctx context.Context, handle common.TaskHandle) func() {
	if handle == nil {
		return func() {}
	}

	done := make(chan struct{})
	stopped := make(chan struct{})

	go func() {
		defer close(stopped)
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()

		for {
			select {
			case <-done:
				return
			case <-ctx.Done():
				return
			case <-ticker.C:
				_ = handle.InProgress()
			}
		}
	}()
	return func() {
		close(done)
		<-stopped
	}
}

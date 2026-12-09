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
	"sync/atomic"
	"time"

	"go.uber.org/zap"
)

// TaskWorker consumes claimed task envelopes and runs coordinators.
type TaskWorker struct {
	queue          <-chan TaskEnvelope
	taskDAO        *dao.SyncTaskDAO
	taskService    *service.SyncTaskService
	coordinator    *TaskCoordinator
	locker         ConnectorLocker
	scheduler      *Scheduler
	leaseHeartbeat time.Duration
	// leaseLostHook runs when the claim lease is lost; tests use it to wait
	// for detection instead of sleeping.
	leaseLostHook func()
}

const (
	rescheduleClaimedAttempts   = 3
	rescheduleClaimedRetryDelay = 50 * time.Millisecond
)

// NewTaskWorker creates a bounded task worker pool.
func NewTaskWorker(queue <-chan TaskEnvelope, taskDAO *dao.SyncTaskDAO, taskService *service.SyncTaskService, coordinator *TaskCoordinator, locker ConnectorLocker) *TaskWorker {
	return &TaskWorker{queue: queue, taskDAO: taskDAO, taskService: taskService, coordinator: coordinator, locker: locker, leaseHeartbeat: dao.SyncClaimLeaseTTL / 3}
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

	var claimToken string
	if envelope.Handle != nil {
		// claim a task(sync/ prune)
		token, claimed, err := w.taskService.Claim(ctx, envelope.TaskID)
		if err != nil {
			// The claim may already be committed (for example a failure after
			// the CAS). Release it before the Nack so the row does not stay
			// RUNNING until startup recovery.
			if claimed && token != "" {
				if _, rescheduleErr := w.rescheduleClaimed(context.WithoutCancel(ctx), envelope.TaskID, token); rescheduleErr != nil {
					common.Warn("syncer task reschedule failed after claim error", zap.String("task_id", envelope.TaskID), zap.Error(rescheduleErr))
				}
			}
			_ = envelope.Handle.Nack()
			return
		}
		claimToken = token
		if !claimed {
			status, found, statusErr := w.taskDAO.GetTaskStatus(ctx, envelope.TaskID)
			if statusErr != nil {
				common.Warn("syncer unclaimed task status lookup failed", zap.String("task_id", envelope.TaskID), zap.Error(statusErr))
				_ = envelope.Handle.Nack()
				return
			}
			if status == dao.SyncStatusRunning {
				reclaimed, reclaimErr := w.taskDAO.ReclaimExpired(ctx, envelope.TaskID, time.Now())
				if reclaimErr != nil {
					common.Warn("syncer expired claim reclaim failed", zap.String("task_id", envelope.TaskID), zap.Error(reclaimErr))
					_ = envelope.Handle.Nack()
					return
				}
				if reclaimed {
					_ = envelope.Handle.Ack()
					w.scheduleRetry(ctx, envelope.TaskID, 3*time.Second)
					return
				}
				// The lease is still live: another instance owns the claim.
				// Keep a recovery trigger for after it expires instead of
				// spending this redelivery; NATS caps deliveries, so burning
				// them now could leave the row RUNNING until the next restart.
				if w.scheduleLeaseRetry(ctx, envelope.TaskID) {
					_ = envelope.Handle.Ack()
					return
				}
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

	execCtx, cancelExec := context.WithCancel(ctx)
	defer cancelExec()
	leaseLost := make(chan struct{})
	var leaseLostOnce sync.Once
	leaseLostNow := func() bool {
		select {
		case <-leaseLost:
			return true
		default:
			return false
		}
	}
	onLeaseLost := func() {
		leaseLostOnce.Do(func() {
			close(leaseLost)
			if w.leaseLostHook != nil {
				w.leaseLostHook()
			}
		})
		cancelExec()
	}
	// Renew the claim before the context reload and lock acquisition: both can
	// stall on a slow database, and the lease must not expire before the first
	// heartbeat touch.
	var stopLeaseHb func()
	if claimToken != "" {
		stopLeaseHb = w.startClaimHeartbeat(execCtx, envelope.TaskID, claimToken, onLeaseLost)
		defer stopLeaseHb()
	}

	// get the whole context by task_id from nats
	taskContext, err := w.taskDAO.GetTaskContext(ctx, envelope.TaskID)
	if err != nil {
		// Stop renewal before settling or restoring the row so the heartbeat
		// cannot race the setup-failure write.
		if stopLeaseHb != nil {
			stopLeaseHb()
		}
		if ctx.Err() != nil { // exiting
			if _, err = w.rescheduleClaimed(context.WithoutCancel(ctx), envelope.TaskID, claimToken); err != nil {
				common.Warn("syncer task reschedule failed after context cancellation", zap.String("task_id", envelope.TaskID), zap.Error(err))
			}
			nackEnvelope(envelope)
			return
		}
		if leaseLostNow() {
			// The claim expired while setup was stalled; another worker owns
			// the row now, so this worker must not settle it.
			nackEnvelope(envelope)
			return
		}
		if failErr := w.taskDAO.FailTask(ctx, envelope.TaskID, claimToken, syncTaskErrorMessage(err), 1); failErr != nil { // getContext failed
			if _, err = w.rescheduleClaimed(context.WithoutCancel(ctx), envelope.TaskID, claimToken); err != nil {
				common.Warn("syncer task reschedule failed after context load failure", zap.String("task_id", envelope.TaskID), zap.Error(err))
			}
			nackEnvelope(envelope)
			return
		}
		recordTaskEvent(envelope.TaskID, dao.EventTypeTerminal, "setup", "[ERROR] Could not load sync task configuration")
		// FailTask keeps the connector SCHEDULE while siblings are pending,
		// but GetTaskContext failed so no connector id is available from the
		// loaded context. Read it from the task row and reopen discovery now;
		// without this the siblings wait for a later publish or restart.
		if connectorID, idErr := w.taskDAO.GetTaskConnectorID(context.WithoutCancel(ctx), envelope.TaskID); idErr != nil {
			common.Warn("syncer task connector lookup failed after setup failure", zap.String("task_id", envelope.TaskID), zap.Error(idErr))
		} else {
			w.scheduleConnectorPending(context.WithoutCancel(ctx), connectorID)
		}
		ackEnvelope(envelope)
		return
	}

	// The row may have been reclaimed between the claim CAS and this reload;
	// settlement reads the token from the context, so refuse a context that
	// belongs to another worker instead of settling its claim.
	if claimToken != "" && taskContext.Task.ClaimToken != claimToken {
		common.Warn("syncer task claim changed before execution", zap.String("task_id", envelope.TaskID))
		nackEnvelope(envelope)
		return
	}

	if claimToken == "" {
		claimToken = taskContext.Task.ClaimToken
	}
	if stopLeaseHb == nil && claimToken != "" {
		stopLeaseHb = w.startClaimHeartbeat(execCtx, taskContext.Task.ID, claimToken, onLeaseLost)
		defer stopLeaseHb()
	}
	if leaseLostNow() {
		nackEnvelope(envelope)
		return
	}

	// lock the connector and the KB
	lease, locked, lockErr := w.locker.TryLock(taskContext.Connector.ID, taskContext.Knowledgebase.ID)
	if lockErr != nil {
		if stopLeaseHb != nil {
			stopLeaseHb()
		}
		recordTaskEvent(taskContext.Task.ID, dao.EventTypeSystem, "setup", "[WARN] Could not acquire connector lock")
		common.Warn("syncer connector lock acquisition failed", zap.String("task_id", taskContext.Task.ID), zap.Error(lockErr))
		restored, rescheduleErr := w.rescheduleClaimed(context.WithoutCancel(ctx), taskContext.Task.ID, claimToken)
		if rescheduleErr != nil {
			common.Warn("syncer task reschedule failed after lock error", zap.String("task_id", taskContext.Task.ID), zap.Error(rescheduleErr))
			nackEnvelope(envelope)
			return
		}
		if restored {
			w.scheduleRetry(context.WithoutCancel(ctx), taskContext.Task.ID, 3*time.Second)
			w.scheduleConnectorPendingExcept(context.WithoutCancel(ctx), taskContext.Connector.ID, taskContext.Task.ID)
		}
		ackEnvelope(envelope)
		return
	}
	if !locked {
		if stopLeaseHb != nil {
			stopLeaseHb()
		}
		restored, rescheduleErr := w.rescheduleClaimed(context.WithoutCancel(ctx), taskContext.Task.ID, claimToken)
		if rescheduleErr != nil {
			common.Warn("syncer task reschedule failed after lock contention", zap.String("task_id", taskContext.Task.ID), zap.Error(rescheduleErr))
			nackEnvelope(envelope)
			return
		}
		if restored {
			w.scheduleRetry(ctx, taskContext.Task.ID, 3*time.Second)
			w.scheduleConnectorPendingExcept(ctx, taskContext.Connector.ID, taskContext.Task.ID)
		}
		ackEnvelope(envelope)
		return
	}
	defer w.locker.Unlock(taskContext.Connector.ID, taskContext.Knowledgebase.ID)

	startedAt := time.Now()
	recordTaskEvent(envelope.TaskID, dao.EventTypeSystem, taskContext.Task.TaskType, "Task started")
	outcome, err := w.coordinator.Execute(execCtx, taskContext, lease)
	if stopLeaseHb != nil {
		stopLeaseHb()
	}
	select {
	case <-leaseLost:
		common.Warn("syncer claim lease lost; leaving task for reclaim", zap.String("task_id", taskContext.Task.ID))
		nackEnvelope(envelope)
		return
	default:
	}
	if err != nil { // execute the task(sync/ prune)
		logSyncTaskDuration(taskContext, startedAt) // test sync task run time
		if errors.Is(err, errSyncTaskCanceled) {    // task is canceled by the user
			recordTaskEvent(envelope.TaskID, dao.EventTypeTerminal, taskContext.Task.TaskType, "Task cancelled")
			ackEnvelope(envelope)
			return
		}
		if ctx.Err() != nil { // the task is canceled by system, this need to rerun
			restored, rescheduleErr := w.rescheduleClaimed(context.WithoutCancel(ctx), taskContext.Task.ID, claimToken)
			if rescheduleErr != nil {
				common.Warn("syncer task reschedule failed after execution cancellation", zap.String("task_id", taskContext.Task.ID), zap.Error(rescheduleErr))
				nackEnvelope(envelope)
				return
			}
			if restored {
				recordTaskEvent(envelope.TaskID, dao.EventTypeSystem, taskContext.Task.TaskType, "[WARN] Worker stopped. Task queued to resume")
				w.scheduleRetry(context.WithoutCancel(ctx), taskContext.Task.ID, 3*time.Second)
				w.scheduleConnectorPending(context.WithoutCancel(ctx), taskContext.Connector.ID)
			}
			ackEnvelope(envelope)
			return
		}
		maxRetries := maxTaskRetries(err)
		attempts, failed, transientErr := w.taskDAO.HandleTransientFailure(ctx, taskContext.Task.ID, taskContext.Connector.ID, claimToken, syncTaskErrorMessage(err), taskErrorClass(err), maxRetries)
		if transientErr != nil {
			restored, rescheduleErr := w.rescheduleClaimed(context.WithoutCancel(ctx), taskContext.Task.ID, claimToken)
			if rescheduleErr != nil {
				common.Warn("syncer task reschedule failed after failure handling error", zap.String("task_id", taskContext.Task.ID), zap.Error(rescheduleErr))
			} else if restored {
				w.scheduleConnectorPending(context.WithoutCancel(ctx), taskContext.Connector.ID)
			}
			nackEnvelope(envelope)
			return
		}
		logSyncRetry(taskContext, attempts, failed, maxRetries, err)
		if failed {
			recordTaskEvent(envelope.TaskID, dao.EventTypeTerminal, taskContext.Task.TaskType, fmt.Sprintf("[ERROR] Task failed after %d attempts", attempts))
			// Settlement keeps the connector SCHEDULE while siblings remain
			// pending; publish them now instead of waiting for a restart.
			w.scheduleConnectorPending(ctx, taskContext.Connector.ID)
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
	// The connector may have reopened the discovery gate with sibling tasks
	// that were not published while this one ran (a live-lease recovery skips
	// the startup scan). Publish them before acking.
	w.scheduleConnectorPending(ctx, taskContext.Connector.ID)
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

// scheduleConnectorPending publishes the connector's SCHEDULE tasks after a
// settlement reopened the discovery gate. A task that held a live lease at
// startup is skipped by recovery, so the startup scan never published its
// siblings; this is the discovery path that picks them up without a restart.
func (w *TaskWorker) scheduleConnectorPending(ctx context.Context, connectorID string) {
	w.scheduleConnectorPendingExcept(ctx, connectorID, "")
}

// scheduleConnectorPendingExcept publishes pending siblings while leaving one
// task's timer alone. A restored task already has a three-second retry; using
// its connector frequency here could push it a full refresh interval out.
func (w *TaskWorker) scheduleConnectorPendingExcept(ctx context.Context, connectorID, exceptTaskID string) {
	if w.scheduler == nil || connectorID == "" {
		return
	}
	tasks, err := w.taskDAO.ListScheduledTasksByConnector(ctx, connectorID)
	if err != nil {
		common.Warn("syncer connector pending task lookup failed", zap.String("connector_id", connectorID), zap.Error(err))
		return
	}
	for _, task := range tasks {
		if task.ID == exceptTaskID {
			continue
		}
		if err := w.scheduler.ScheduleTask(ctx, task); err != nil {
			common.Warn("syncer connector pending task schedule failed", zap.String("task_id", task.ID), zap.Error(err))
			// A due task whose immediate publish failed has no timer; arm one
			// so a transient broker failure does not strand it until restart.
			w.scheduleRetry(ctx, task.ID, 3*time.Second)
		}
	}
}

// scheduleLeaseRetry republishes a task once its live claim lease can expire.
// Startup recovery skips rows whose lease is still live and the NATS delivery
// count is bounded, so a redelivery must not be spent while another instance
// holds the claim: without this the row could stay RUNNING until the next
// syncer restart.
func (w *TaskWorker) scheduleLeaseRetry(ctx context.Context, taskID string) bool {
	if w.scheduler == nil || w.scheduler.broker == nil {
		return false
	}
	remaining, err := w.taskDAO.ClaimLeaseRemaining(ctx, taskID, time.Now())
	if err != nil {
		common.Warn("syncer task lease lookup failed", zap.String("task_id", taskID), zap.Error(err))
		return false
	}
	if err := w.scheduler.ScheduleTaskAfter(ctx, taskID, remaining+time.Second); err != nil {
		common.Warn("syncer lease retry publish failed", zap.String("task_id", taskID), zap.Duration("delay", remaining), zap.Error(err))
		return false
	}
	return true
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

func (w *TaskWorker) rescheduleClaimed(ctx context.Context, taskID, claimToken string) (bool, error) {
	if w == nil || w.taskDAO == nil || taskID == "" {
		return false, nil
	}
	var err error
	for attempt := 0; attempt < rescheduleClaimedAttempts; attempt++ {
		var restored bool
		restored, err = w.taskDAO.RescheduleClaimed(ctx, taskID, claimToken)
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

// startClaimHeartbeat keeps the DB claim lease alive while the task executes.
// A failed touch means the lease was reclaimed by another instance: onLost
// fires so the worker aborts without settling a row it no longer owns.
func (w *TaskWorker) startClaimHeartbeat(ctx context.Context, taskID, token string, onLost func()) func() {
	if token == "" {
		return func() {}
	}
	hbCtx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	var stopped atomic.Bool
	wg.Add(1)
	go func() {
		defer wg.Done()
		interval := w.leaseHeartbeat
		if interval <= 0 {
			interval = dao.SyncClaimLeaseTTL / 3
		}
		touch := func() bool {
			alive, err := w.taskDAO.TouchClaim(hbCtx, taskID, token, dao.SyncClaimLeaseTTL)
			// Cancelling the heartbeat is not lease loss: the worker stopped
			// it after settling the task or during shutdown.
			if hbCtx.Err() != nil {
				return true
			}
			return err == nil && alive
		}
		// Renew once before the first interval so setup cannot consume the
		// whole lease before the heartbeat's first touch.
		if !touch() {
			if !stopped.Load() {
				onLost()
			}
			return
		}
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-hbCtx.Done():
				return
			case <-ticker.C:
				if !touch() {
					if !stopped.Load() {
						onLost()
					}
					return
				}
			}
		}
	}()
	var once sync.Once
	return func() {
		once.Do(func() {
			stopped.Store(true)
			cancel()
			wg.Wait()
		})
	}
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

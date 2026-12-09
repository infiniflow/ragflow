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
	"ragflow/internal/common"
	"ragflow/internal/dao"
	"sync"
	"time"

	"go.uber.org/zap"
)

const scheduledTaskStartupPageSize = 4096

// TaskEnvelope is the only payload sent through the task queue.
type TaskEnvelope struct {
	TaskID        string
	Handle        common.TaskHandle
	stopHeartbeat func()
}

// SyncTaskBroker publishes and subscribes to syncer task wake-up messages.
type SyncTaskBroker interface {
	InitSyncerStream() error
	InitSyncerConsumer() error
	PublishSyncerTask(taskID string) error
	PublishSyncerTaskWakeup(taskID string) error
	SubscribeSyncerTasks(ctx context.Context, handler func(common.TaskHandle)) error
}

// Scheduler discovers due work and enqueues task IDs for workers.
type Scheduler struct {
	queue     chan<- TaskEnvelope
	taskDAO   *dao.SyncTaskDAO
	broker    SyncTaskBroker
	timerMu   sync.Mutex
	timers    map[string]*time.Timer
	deadlines map[string]time.Time
}

// NewScheduler creates a global scheduler for datasource sync tasks.
func NewScheduler(queue chan<- TaskEnvelope, taskDAO *dao.SyncTaskDAO) *Scheduler {
	return &Scheduler{queue: queue, taskDAO: taskDAO, timers: map[string]*time.Timer{}, deadlines: map[string]time.Time{}}
}

// NewNATSScheduler creates a JetStream-driven scheduler with DB reconciliation.
func NewNATSScheduler(queue chan<- TaskEnvelope, taskDAO *dao.SyncTaskDAO, broker SyncTaskBroker) *Scheduler {
	return &Scheduler{
		queue:     queue,
		taskDAO:   taskDAO,
		broker:    broker,
		timers:    map[string]*time.Timer{},
		deadlines: map[string]time.Time{},
	}
}

// Run starts the NATS listener.
func (s *Scheduler) Run(ctx context.Context) error {
	if s.broker != nil {
		return s.runNATS(ctx)
	}
	return errors.New("syncer scheduler requires a NATS broker")
}

func (s *Scheduler) runNATS(ctx context.Context) error {
	if err := s.broker.InitSyncerStream(); err != nil {
		return err
	}
	if err := s.broker.InitSyncerConsumer(); err != nil {
		return err
	}
	if err := s.broker.SubscribeSyncerTasks(ctx, func(handle common.TaskHandle) {
		if err := s.enqueueHandle(ctx, handle); err != nil && ctx.Err() == nil {
			common.Error("syncer scheduler enqueue failed", err)
		}
	}); err != nil {
		return err
	}

	// scan DB for first time run
	if err := s.publishStartupTasks(ctx); err != nil && ctx.Err() == nil {
		common.Error("syncer scheduler startup publish failed", err)
	}

	<-ctx.Done()
	s.stopTimers()
	return ctx.Err()
}

func (s *Scheduler) enqueueHandle(ctx context.Context, handle common.TaskHandle) error {
	message := handle.GetMessage()
	if message.TaskID == "" {
		_ = handle.Ack()
		return nil
	}

	stopHeartbeat := startHandleHeartbeat(ctx, handle)
	select {
	case <-ctx.Done():
		stopHeartbeat()
		_ = handle.Nack()
		return ctx.Err()
	case s.queue <- TaskEnvelope{TaskID: message.TaskID, Handle: handle, stopHeartbeat: stopHeartbeat}:
		return nil
	}
}

func (s *Scheduler) queueAvailable() int {
	return cap(s.queue) - len(s.queue)
}

// publishStartupTasks scans DB once for startup reconciliation.
func (s *Scheduler) publishStartupTasks(ctx context.Context) error {
	if _, err := s.taskDAO.RecoverRunning(ctx); err != nil {
		return err
	}

	// Desktop builds catch up on changes that happened while the process was
	// not running, and keep a watcher for the ones that happen now. The server
	// build registers nothing here.
	startLocalSourceWatcher(ctx, s.taskDAO)

	var cursor *dao.ScheduledSyncTaskCursor
	for {
		tasks, err := s.taskDAO.ListScheduledTasks(ctx, scheduledTaskStartupPageSize, cursor)
		if err != nil {
			return err
		}
		if len(tasks) == 0 {
			return nil
		}

		for _, task := range tasks {
			if err = s.ScheduleTask(ctx, task); err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				common.Warn("syncer scheduler startup task publish failed", zap.String("task_id", task.ID), zap.Error(err))
				s.ScheduleTaskAfter(ctx, task.ID, 3*time.Second)
			}
		}
		if len(tasks) < scheduledTaskStartupPageSize {
			return nil
		}
		nextCursor := tasks[len(tasks)-1].Cursor()
		cursor = &nextCursor
	}
}

// ScheduleTask publishes a due scheduled task or arms a one-shot timer.
func (s *Scheduler) ScheduleTask(ctx context.Context, task dao.ScheduledSyncTask) error {
	delay, schedule := s.taskDelay(task, time.Now())
	if !schedule {
		return nil
	}
	return s.ScheduleTaskAfter(ctx, task.ID, delay)
}

// ScheduleTaskAfter publishes a task after delay.
func (s *Scheduler) ScheduleTaskAfter(ctx context.Context, taskID string, delay time.Duration) error {
	if s == nil || s.broker == nil || taskID == "" {
		return nil
	}
	if delay <= 0 {
		if err := s.publish(ctx, taskID, false); err != nil {
			return err
		}
		// The task is published now; a previously armed timer would only
		// publish it a second time.
		s.clearTimer(taskID)
		return nil
	}
	s.timerMu.Lock()
	defer s.timerMu.Unlock()
	now := time.Now()
	deadline := now.Add(delay)
	if existing, ok := s.deadlines[taskID]; ok && existing.After(now) && existing.Before(deadline) {
		// An earlier wake-up is already armed (for example a restored task's
		// three-second retry). Discovery must not push it out to the connector
		// refresh interval.
		return nil
	}
	s.scheduleTimerLocked(ctx, taskID, delay)
	return nil
}

func (s *Scheduler) clearTimer(taskID string) {
	s.timerMu.Lock()
	defer s.timerMu.Unlock()
	if timer := s.timers[taskID]; timer != nil {
		timer.Stop()
		delete(s.timers, taskID)
	}
	delete(s.deadlines, taskID)
}

// scheduleTimerLocked replaces a timer while holding timerMu.
func (s *Scheduler) scheduleTimerLocked(ctx context.Context, taskID string, delay time.Duration) {
	if existing := s.timers[taskID]; existing != nil {
		existing.Stop()
	}
	var timer *time.Timer
	timer = time.AfterFunc(delay, func() {
		s.handleTimerWakeup(ctx, taskID, &timer)
	})
	s.timers[taskID] = timer
	s.deadlines[taskID] = time.Now().Add(delay)
}

// handleTimerWakeup is also exercised directly by callback-path unit tests.
// The timer pointer is only read while holding timerMu, which also protects
// the assignment made by scheduleTimerLocked.
func (s *Scheduler) handleTimerWakeup(ctx context.Context, taskID string, timer **time.Timer) {
	if err := s.publish(ctx, taskID, true); err != nil && ctx.Err() == nil {
		common.Warn("syncer scheduler timer publish failed", zap.String("task_id", taskID), zap.Error(err))
		s.retryTimerIfCurrent(ctx, taskID, timer)
		return
	}
	s.retireTimer(taskID, timer)
}

// retryTimerIfCurrent prevents an outdated callback's failure from replacing
// a newer schedule. The identity check and replacement are one critical section.
func (s *Scheduler) retryTimerIfCurrent(ctx context.Context, taskID string, timer **time.Timer) {
	s.timerMu.Lock()
	defer s.timerMu.Unlock()
	if ctx.Err() != nil || s.timers[taskID] != *timer {
		return
	}
	s.scheduleTimerLocked(ctx, taskID, 3*time.Second)
}

// retireTimer removes only the timer whose callback finished. A newer
// schedule for the same task must remain registered for replacement/shutdown.
func (s *Scheduler) retireTimer(taskID string, timer **time.Timer) {
	s.timerMu.Lock()
	defer s.timerMu.Unlock()
	if s.timers[taskID] == *timer {
		delete(s.timers, taskID)
		delete(s.deadlines, taskID)
	}
}

func (s *Scheduler) publish(ctx context.Context, taskID string, wakeup bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	var err error
	if wakeup {
		err = s.broker.PublishSyncerTaskWakeup(taskID)
	} else {
		err = s.broker.PublishSyncerTask(taskID)
	}
	if err != nil {
		message := "syncer task publish failed"
		if wakeup {
			message = "syncer task wakeup publish failed"
		}
		common.Warn(message, zap.String("task_id", taskID), zap.Error(err))
		return err
	}
	return nil
}

func (s *Scheduler) stopTimers() {
	s.timerMu.Lock()
	defer s.timerMu.Unlock()
	for taskID, timer := range s.timers {
		timer.Stop()
		delete(s.timers, taskID)
		delete(s.deadlines, taskID)
	}
}

// taskDelay reports the delay before publication and whether the task must be scheduled at all.
// A non-positive frequency disables periodic rescheduling (fail-closed):
// the task runs at most once (when never run before) instead of being
// republished with no interval, which would hot-loop sync workers, NATS,
// and the upstream source.
func (s *Scheduler) taskDelay(task dao.ScheduledSyncTask, now time.Time) (time.Duration, bool) {
	freq := int64(0)
	switch task.TaskType {
	case dao.TaskTypeSync:
		freq = task.ConnectorRefreshFreq
	case dao.TaskTypePrune:
		if !dao.SyncDeletedFilesEnabled(task.ConnectorSource, task.ConnectorConfig) {
			return 0, false
		}
		freq = task.ConnectorPruneFreq
	}
	if task.UpdateDate == nil {
		return 0, true
	}
	if freq <= 0 {
		common.Warn("syncer task not scheduled: non-positive frequency",
			zap.String("task_id", task.ID),
			zap.String("connector_id", task.ConnectorID),
			zap.String("task_type", task.TaskType),
			zap.Int64("frequency_minutes", freq))
		return 0, false
	}
	return task.UpdateDate.Add(time.Duration(freq) * time.Minute).Sub(now), true
}

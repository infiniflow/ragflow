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
	"fmt"
	"time"

	"gorm.io/gorm"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
)

// withMemoryWork commits the task, UI projection and consolidation decision
// together. The callback returns the ID of a newly inserted task, if any.
// Broker delivery is best effort and always happens after the transaction.
func (s *MemoryMessageService) withMemoryWork(ctx context.Context, memoryID string, fn func(*gorm.DB, *entity.Memory) (string, error)) (bool, error) {
	var tenantID, taskID string
	err := s.memoryTaskDAO.WithMemoryLock(ctx, s.memories.db, memoryID, func(tx *gorm.DB, memory *entity.Memory) error {
		if memory != nil {
			tenantID = memory.TenantID
		}
		var err error
		taskID, err = fn(tx, memory)
		return err
	})
	if err != nil || taskID == "" {
		return false, err
	}
	if err := publishMemoryTaskWakeup(ctx, s.taskPublisher, s.tierResolver, tenantID, taskID); err != nil {
		common.Warn(fmt.Sprintf("memory: publish consolidation task %s failed: %v", taskID, err))
	}
	return true, nil
}

// withOwnedMemoryWork acquires the memory row before the task row. The
// follow-up notification is sent only after both the writes and lease check commit.
func (s *MemoryMessageService) withOwnedMemoryWork(ctx context.Context, task *entity.MemoryTask, owner string,
	work func(*gorm.DB, *entity.Memory, *entity.MemoryTask) (string, error)) error {
	_, err := s.withMemoryWork(ctx, task.MemoryID, func(tx *gorm.DB, memory *entity.Memory) (string, error) {
		var followup string
		err := s.memoryTaskDAO.WithOwnedTask(ctx, tx, task.TaskID, owner, memoryNow, func(tx *gorm.DB, current *entity.MemoryTask) error {
			var err error
			followup, err = work(tx, memory, current)
			return err
		})
		return followup, err
	})
	return err
}

type consolidationTrigger int

const (
	consolidationNewFacts consolidationTrigger = iota
	consolidationExtractionEnded
	consolidationManual
	consolidationReset
	consolidationNextBatch
	consolidationRecovery
)

const consolidationRequestKey = "requested_revision"

type waitingConsolidationCheck struct {
	state   *entity.MemoryConsolidation
	hasRows bool
}

func (s *MemoryMessageService) requestMemoryConsolidation(ctx context.Context, mem *CreateMemoryResponse) error {
	return s.requestConsolidation(ctx, mem.ID, consolidationManual)
}

func (s *MemoryMessageService) requestConsolidation(ctx context.Context, memoryID string, trigger consolidationTrigger) error {
	_, err := s.withMemoryWork(ctx, memoryID, func(tx *gorm.DB, memory *entity.Memory) (string, error) {
		if memory == nil {
			return "", gorm.ErrRecordNotFound
		}
		return s.scheduleConsolidation(ctx, tx, memory.ID, trigger, "", nil)
	})
	return err
}

func waitingForConsolidation(state *entity.MemoryConsolidation) bool {
	return state != nil && (state.Status == entity.MemoryConsolidationWaiting || state.Status == entity.MemoryConsolidationPending)
}

// scheduleConsolidation runs under the memory lock. Fresh requests join a
// durable task while it is active and survive its retry or last document read.
func (s *MemoryMessageService) scheduleConsolidation(ctx context.Context, tx *gorm.DB, memoryID string, trigger consolidationTrigger,
	extractionID string, check *waitingConsolidationCheck) (string, error) {
	states := dao.NewMemoryConsolidationDAO()
	state, err := states.Get(ctx, tx, memoryID)
	if err != nil {
		return "", err
	}
	now := memoryNow()
	switch trigger {
	case consolidationExtractionEnded:
		if !waitingForConsolidation(state) {
			return "", nil
		}
	case consolidationRecovery:
		if state == nil || state.Status == entity.MemoryConsolidationIdle || state.Status == entity.MemoryConsolidationExhausted ||
			state.UpdateTime == nil || *state.UpdateTime >= now.Add(-memoryConsolidationStaleAfter).UnixMilli() {
			return "", nil
		}
	}

	// Historical duplicates of a completed round cannot become its next
	// attempt. A new task takes ownership when this round has ended.
	closed := state != nil && (state.Status == entity.MemoryConsolidationIdle || state.Status == entity.MemoryConsolidationExhausted)
	if !closed && trigger != consolidationNextBatch {
		active, err := s.activeConsolidation(ctx, tx, memoryID, state)
		if err != nil {
			return "", err
		}
		if active != nil && !legacyConsolidationDuplicate(state, active, active.AttemptCount+1) {
			newInput := trigger == consolidationNewFacts || trigger == consolidationReset
			manualRetry := trigger == consolidationManual && state != nil && state.Status == entity.MemoryConsolidationFailed
			if (newInput || manualRetry) && active.AttemptCount > 0 {
				return "", s.memoryTaskDAO.SetConsolidationInput(ctx, tx, active.TaskID, consolidationRequestKey, newUUIDString())
			}
			return "", nil
		}
	}

	next := &entity.MemoryConsolidation{MemoryID: memoryID, Status: entity.MemoryConsolidationPending}
	recovering := trigger == consolidationRecovery || trigger == consolidationExtractionEnded
	if recovering {
		next.AttemptCount, next.LastError = state.AttemptCount, state.LastError
		if next.AttemptCount >= memoryTaskMaxAttempts {
			next.Status = entity.MemoryConsolidationExhausted
			if next.LastError == "" {
				next.LastError = fmt.Sprintf("memory: interrupted after %d attempts", next.AttemptCount)
			}
			return "", states.Save(ctx, tx, next, now)
		}
		if trigger == consolidationRecovery && now.Before(time.UnixMilli(*state.UpdateTime).Add(consolidationRetryDelay(next.AttemptCount))) {
			return "", nil
		}
	}
	if trigger != consolidationManual && trigger != consolidationReset {
		peer, err := s.memoryTaskDAO.FindActiveByMemory(ctx, tx, memoryID, entity.MemoryTaskKindExtract)
		if err != nil {
			return "", err
		}
		if peer != nil {
			if state != nil && state.Status == entity.MemoryConsolidationWaiting && recovering {
				return "", nil
			}
			next.Status = entity.MemoryConsolidationWaiting
			next.OwnerTaskID = extractionID
			return "", states.Save(ctx, tx, next, now)
		}
	}
	if recovering {
		// Only the document read took place outside the lock. A newly stored
		// extraction changes the waiting owner, so an older result cannot
		// clear its request.
		if check == nil || !sameWaitingRequest(state, check.state) {
			return "", nil
		}
		if !check.hasRows {
			return "", states.Save(ctx, tx, &entity.MemoryConsolidation{MemoryID: memoryID, Status: entity.MemoryConsolidationIdle}, now)
		}
	}
	id := newUUIDString()
	next.OwnerTaskID = id
	if err := states.Save(ctx, tx, next, now); err != nil {
		return "", err
	}
	msg, digest := "Queued memory consolidation.", "consolidate"
	task := &entity.Task{ID: id, DocID: memoryID, TaskType: common.TaskTypeMemory, ProgressMsg: &msg, BeginAt: &now, Digest: &digest}
	work := &entity.MemoryTask{TaskID: id, MemoryID: memoryID, Kind: entity.MemoryTaskKindConsolidate, Input: entity.JSONMap{"memory_id": memoryID},
		State: entity.MemoryTaskStatePending, AttemptCount: next.AttemptCount, LastError: next.LastError}
	if err := s.memoryTaskDAO.CreateWithTask(ctx, tx, task, work); err != nil {
		return "", err
	}
	return id, nil
}

func (s *MemoryMessageService) activeConsolidation(ctx context.Context, db *gorm.DB, memoryID string, state *entity.MemoryConsolidation) (*entity.MemoryTask, error) {
	if state != nil && state.OwnerTaskID != "" && state.Status != entity.MemoryConsolidationWaiting {
		task, err := s.memoryTaskDAO.GetByID(ctx, db, state.OwnerTaskID)
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, err
		}
		if task != nil && task.MemoryID == memoryID && task.Kind == entity.MemoryTaskKindConsolidate && task.State == entity.MemoryTaskStatePending {
			return task, nil
		}
	}
	return s.memoryTaskDAO.FindActiveByMemory(ctx, db, memoryID, entity.MemoryTaskKindConsolidate)
}

// Before the memory was serialized, the state could outlive the task that
// used its attempts. A later duplicate must not retry with its lower count.
func legacyConsolidationDuplicate(state *entity.MemoryConsolidation, task *entity.MemoryTask, claimedAttempt int) bool {
	return state != nil && state.Status != entity.MemoryConsolidationWaiting && state.OwnerTaskID != task.TaskID &&
		state.AttemptCount >= claimedAttempt
}

func sameWaitingRequest(current, checked *entity.MemoryConsolidation) bool {
	return current != nil && checked != nil &&
		current.Status == checked.Status && current.OwnerTaskID == checked.OwnerTaskID &&
		current.AttemptCount == checked.AttemptCount && current.LastError == checked.LastError &&
		(current.UpdateTime == nil && checked.UpdateTime == nil ||
			current.UpdateTime != nil && checked.UpdateTime != nil && *current.UpdateTime == *checked.UpdateTime)
}

// recoverConsolidation checks pending work outside the SQL transaction. This
// avoids a no-op for legacy waiting rows and facts since removed from the store.
func (s *MemoryMessageService) recoverConsolidation(ctx context.Context, memoryID string, trigger consolidationTrigger) (bool, error) {
	states := dao.NewMemoryConsolidationDAO()
	state, err := states.Get(ctx, s.memories.db, memoryID)
	if err != nil || state == nil {
		return false, err
	}
	if trigger == consolidationExtractionEnded && !waitingForConsolidation(state) {
		return false, nil
	}
	var check *waitingConsolidationCheck
	if state.Status == entity.MemoryConsolidationIdle || state.Status == entity.MemoryConsolidationExhausted {
		return false, nil
	}
	if trigger == consolidationRecovery && state.AttemptCount < memoryTaskMaxAttempts && state.UpdateTime != nil &&
		memoryNow().Before(time.UnixMilli(*state.UpdateTime).Add(consolidationRetryDelay(state.AttemptCount))) {
		return false, nil
	}
	if state.AttemptCount < memoryTaskMaxAttempts {
		active, err := s.activeConsolidation(ctx, s.memories.db, memoryID, state)
		if err != nil || active != nil {
			return false, err
		}
		peer, err := s.memoryTaskDAO.FindActiveByMemory(ctx, s.memories.db, memoryID, entity.MemoryTaskKindExtract)
		if err != nil {
			return false, err
		}
		if peer == nil {
			memory, err := s.memories.memoryDAO.GetByIDWithContext(ctx, s.memories.db, memoryID)
			if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
				return false, err
			}
			if memory != nil {
				hasRows, err := s.memories.hasUnconsolidatedRows(ctx, formatRetDataFromMemory(memory))
				if err != nil {
					return false, err
				}
				check = &waitingConsolidationCheck{state: state, hasRows: hasRows}
			}
		}
	}
	return s.withMemoryWork(ctx, memoryID, func(tx *gorm.DB, memory *entity.Memory) (string, error) {
		if memory == nil {
			return "", states.Delete(ctx, tx, memoryID)
		}
		return s.scheduleConsolidation(ctx, tx, memory.ID, trigger, "", check)
	})
}

func (s *MemoryMessageService) wakeWaitingConsolidation(ctx context.Context, memoryID string) {
	if _, err := s.recoverConsolidation(ctx, memoryID, consolidationExtractionEnded); err != nil {
		// The waiting record already exists. The scanner can retry the read.
		common.Warn(fmt.Sprintf("memory: wake consolidation for %s: %v", memoryID, err))
	}
}

func (s *MemoryMessageService) completeExtraction(ctx context.Context, task *entity.MemoryTask, owner string) error {
	hasFacts := len(task.Extraction) > 0
	err := s.withOwnedMemoryWork(ctx, task, owner, func(tx *gorm.DB, memory *entity.Memory, _ *entity.MemoryTask) (string, error) {
		msg := memoryNoExtractionProgress
		if hasFacts {
			msg = "Message saved successfully."
		}
		ok, err := s.memoryTaskDAO.Complete(ctx, tx, task, owner, msg, memoryNow())
		if err != nil {
			return "", err
		}
		if !ok {
			return "", dao.ErrMemoryTaskLeaseLost
		}
		if memory == nil || !hasFacts {
			return "", nil
		}
		return s.scheduleConsolidation(ctx, tx, task.MemoryID, consolidationNewFacts, task.TaskID, nil)
	})
	if err == nil && !hasFacts {
		s.wakeWaitingConsolidation(ctx, task.MemoryID)
	}
	return err
}

func (s *MemoryMessageService) finishConsolidation(ctx context.Context, task *entity.MemoryTask, owner, msg string, more bool, requestAtStart string) error {
	var recheck bool
	err := s.withOwnedMemoryWork(ctx, task, owner, func(tx *gorm.DB, memory *entity.Memory, current *entity.MemoryTask) (string, error) {
		states := dao.NewMemoryConsolidationDAO()
		state, err := states.Get(ctx, tx, task.MemoryID)
		if err != nil {
			return "", err
		}
		if state == nil || state.OwnerTaskID != task.TaskID {
			return "", errors.New("memory: consolidation owner changed")
		}
		ok, err := s.memoryTaskDAO.Complete(ctx, tx, task, owner, msg, memoryNow())
		if err != nil {
			return "", err
		}
		if !ok {
			return "", dao.ErrMemoryTaskLeaseLost
		}
		if memory == nil {
			return "", states.Delete(ctx, tx, task.MemoryID)
		}
		if more {
			return s.scheduleConsolidation(ctx, tx, task.MemoryID, consolidationNextBatch, "", nil)
		}
		now := memoryNow()
		next := &entity.MemoryConsolidation{MemoryID: task.MemoryID, Status: entity.MemoryConsolidationIdle, ConsolidatedAt: &now}
		if revision := memoryStringParam(current.Input[consolidationRequestKey]); revision != requestAtStart {
			// The revision might have arrived early enough for the
			// finished pass to include it. Preserve the request and
			// confirm there are outstanding rows before creating a task.
			next.Status = entity.MemoryConsolidationWaiting
			next.OwnerTaskID = revision
			recheck = true
		}
		return "", states.Save(ctx, tx, next, now)
	})
	if err == nil && recheck {
		s.wakeWaitingConsolidation(ctx, task.MemoryID)
	}
	return err
}

func (s *MemoryMessageService) recordMemoryFailure(ctx context.Context, task *entity.MemoryTask, owner, reason string, terminal bool) error {
	consolidating := memoryTaskKind(task) == entity.MemoryTaskKindConsolidate
	update := func(tx *gorm.DB) error {
		now := memoryNow()
		var ok bool
		var err error
		if terminal {
			ok, err = s.memoryTaskDAO.MarkFailed(ctx, tx, task.TaskID, owner, reason, now)
		} else {
			ok, err = s.memoryTaskDAO.ScheduleRetry(ctx, tx, task.TaskID, owner, now, now.Add(memoryTaskRetryDelay(task.AttemptCount)), reason)
		}
		if err != nil {
			return err
		}
		if !ok {
			return dao.ErrMemoryTaskLeaseLost
		}
		return nil
	}
	if !terminal && !consolidating {
		return s.memoryTaskDAO.WithOwnedTask(ctx, s.memories.db, task.TaskID, owner, memoryNow, func(tx *gorm.DB, _ *entity.MemoryTask) error {
			return update(tx)
		})
	}
	err := s.withOwnedMemoryWork(ctx, task, owner, func(tx *gorm.DB, memory *entity.Memory, current *entity.MemoryTask) (string, error) {
		if err := update(tx); err != nil {
			return "", err
		}
		if !consolidating {
			return "", nil
		}
		states := dao.NewMemoryConsolidationDAO()
		state, err := states.Get(ctx, tx, task.MemoryID)
		if err != nil {
			return "", err
		}
		if state != nil && (state.Status == entity.MemoryConsolidationExhausted || state.Status == entity.MemoryConsolidationIdle ||
			(state.OwnerTaskID != "" && state.OwnerTaskID != task.TaskID)) {
			return "", nil
		}
		status := entity.MemoryConsolidationFailed
		if terminal {
			if memory != nil && memoryStringParam(current.Input[consolidationRequestKey]) != "" {
				return s.scheduleConsolidation(ctx, tx, task.MemoryID, consolidationNextBatch, "", nil)
			}
			status = entity.MemoryConsolidationExhausted
		}
		return "", states.Save(ctx, tx, &entity.MemoryConsolidation{MemoryID: task.MemoryID, Status: status, OwnerTaskID: task.TaskID,
			AttemptCount: task.AttemptCount, LastError: reason}, memoryNow())
	})
	if err == nil && !consolidating {
		s.wakeWaitingConsolidation(ctx, task.MemoryID)
	}
	return err
}

// prepareMemorySource keeps a slow synchronous write out of the worker queue.
// Persist the outcome even if the caller disconnected during the write.
func (s *MemoryMessageService) prepareMemorySource(ctx context.Context, task *entity.MemoryTask, write func(context.Context) error) error {
	runCtx, stop, _ := s.startMemoryLease(ctx, task, task.LeaseOwner)
	defer stop()
	if err := memoryTaskContextError(runCtx); err != nil {
		return err
	}
	writeErr := write(runCtx)
	persistCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), memoryTaskFailureWriteTimeout)
	defer cancel()
	if writeErr != nil {
		failure := fmt.Errorf("store raw memory message: %w", writeErr)
		return errors.Join(failure, s.recordMemoryFailure(persistCtx, task, task.LeaseOwner, failure.Error(), true))
	}
	return s.activateMemorySource(persistCtx, task)
}

func (s *MemoryMessageService) activateMemorySource(ctx context.Context, task *entity.MemoryTask) error {
	return s.memoryTaskDAO.WithOwnedTask(ctx, s.memories.db, task.TaskID, task.LeaseOwner, memoryNow, func(tx *gorm.DB, _ *entity.MemoryTask) error {
		ok, err := s.memoryTaskDAO.Activate(ctx, tx, task.TaskID, task.LeaseOwner, memoryNow())
		if err != nil {
			return fmt.Errorf("memory: activate extraction: %w", err)
		}
		if !ok {
			return dao.ErrMemoryTaskLeaseLost
		}
		return nil
	})
}

// recoverMemorySource reads only abandoned writes. A transient read error
// leaves the verification lease to expire without consuming a worker attempt.
func (s *MemoryMessageService) recoverMemorySource(ctx context.Context, task *entity.MemoryTask, tenants map[string]string) (bool, error) {
	task.LeaseOwner = newUUIDString()
	ok, err := s.memoryTaskDAO.TakePreparation(ctx, s.memories.db, task.TaskID, task.LeaseOwner, memoryNow(), memoryTaskLeaseTTL)
	if err != nil || !ok {
		return false, err
	}
	tenantID := tenants[task.MemoryID]
	if tenantID == "" {
		mem, err := s.memoryConfigFn(ctx, task.MemoryID)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return false, s.recordMemoryFailure(ctx, task, task.LeaseOwner, "memory: source memory deleted", true)
		}
		if err != nil {
			return false, err
		}
		if mem == nil || mem.TenantID == "" {
			return false, errors.New("memory: missing source tenant")
		}
		tenantID = mem.TenantID
		tenants[task.MemoryID] = tenantID
	}
	found, err := s.memories.hasMemorySource(ctx, tenantID, task.MemoryID, task.SourceID)
	if err != nil {
		return false, err
	}
	if !found {
		return false, s.recordMemoryFailure(ctx, task, task.LeaseOwner, "memory: raw message missing after interrupted write", true)
	}
	if err := s.activateMemorySource(ctx, task); err != nil {
		return false, err
	}
	return true, nil
}

// verifyLegacyMemorySource protects tasks queued before preparing existed.
func (s *MemoryMessageService) verifyLegacyMemorySource(ctx context.Context, task *entity.MemoryTask) error {
	memory, err := s.memories.memoryDAO.GetByIDWithContext(ctx, s.memories.db, task.MemoryID)
	if err != nil {
		return classifyMemoryTaskDependencyError(err)
	}
	found, err := s.memories.hasMemorySource(ctx, memory.TenantID, task.MemoryID, task.SourceID)
	if err != nil {
		return fmt.Errorf("memory: check legacy task %s source: %w", task.TaskID, err)
	}
	if !found {
		return fmt.Errorf("%w: raw source %d missing for task %s", errPermanentMemoryTask, task.SourceID, task.TaskID)
	}
	return nil
}

// hasMemorySource uses a real-time document read. Keep the source ID as an
// integer all the way to the document key, including nanosecond fallback IDs.
func (s *MemoryService) hasMemorySource(ctx context.Context, tenantID, memoryID string, id int64) (bool, error) {
	row, err := s.getMemoryDocument(ctx, tenantID, memoryID, id)
	if err != nil || row == nil {
		return false, err
	}
	status := memoryStringParam(row["status"])
	return row["message_type"] == "raw" && memoryStringParam(row["forget_at"]) == "" &&
		(status == "1" || status == "true"), nil
}

// getMemoryDocument reads by the exact composite key used on writes. The
// fields also have to match before this row can confirm a durable checkpoint.
func (s *MemoryService) getMemoryDocument(ctx context.Context, tenantID, memoryID string, id int64) (map[string]any, error) {
	if id <= 0 {
		return nil, nil
	}
	if s.docEngine == nil {
		return nil, errors.New("message store is not initialized")
	}
	docID := fmt.Sprintf("%s_%d", memoryID, id)
	result, err := s.docEngine.GetChunk(ctx, MemoryIndexName(tenantID), docID, []string{memoryID})
	if isMessageDocumentNotFound(err) {
		return nil, nil
	}
	if err != nil || result == nil {
		return nil, err
	}
	row, ok := result.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("unexpected memory document %T", result)
	}
	if key := memoryStringParam(row["id"]); key != "" && key != docID {
		return nil, nil
	}
	if memoryStringParam(row["memory_id"]) != memoryID || memoryInt64Param(row["message_id"]) != id {
		return nil, nil
	}
	return row, nil
}

// finalizeMemoryTask handles an expired final attempt from its SQL state.
func (s *MemoryMessageService) finalizeMemoryTask(ctx context.Context, task *entity.MemoryTask, owner string) (MemoryTaskDisposition, error) {
	if memoryTaskKind(task) == entity.MemoryTaskKindExtract && task.State == entity.MemoryTaskStateStored {
		if err := s.completeExtraction(ctx, task, owner); err != nil {
			return MemoryTaskLeaveUnsettled, err
		}
		return MemoryTaskAcknowledge, nil
	}
	failure := errors.New("memory: interrupted on the final attempt")
	if task.LastError != "" {
		failure = fmt.Errorf("%w, previous error: %s", failure, task.LastError)
	}
	return s.persistMemoryTaskFailure(ctx, task, owner, failure)
}

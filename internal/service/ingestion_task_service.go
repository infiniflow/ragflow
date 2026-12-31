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
	"strings"
	"sync"
	"time"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/engine"
	"ragflow/internal/entity"
	"ragflow/internal/ingestion/chunkcache"
	"ragflow/internal/ingestion/component"
	ingestionpipeline "ragflow/internal/ingestion/pipeline"
	"ragflow/internal/observability"
	"ragflow/internal/permission"
	"ragflow/internal/service/chunkversion"

	"go.uber.org/zap"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ingestionEventKind intentionally has an invalid zero value. The persisted
// event protocol starts at zero for lifecycle events, so callers cannot pass a
// Go zero value and silently create a lifecycle row.
type ingestionEventKind uint8

const (
	ingestionEventInvalid ingestionEventKind = iota
	ingestionEventLifecycle
	ingestionEventMessage
	ingestionEventTerminal
	ingestionEventSystem
)

const (
	taskStateCleanupTimeout     = 5 * time.Second
	taskStateCleanupCapacity    = 1024
	taskTerminalMessageComplete = "Task completed."
	taskTerminalMessageFailed   = "Task failed."
)

type taskStatePurgeRequest struct {
	ctx       context.Context
	taskID    string
	purgeTask func(context.Context, string) error
}

var taskStateCleanupQueue = struct {
	once  sync.Once
	queue chan taskStatePurgeRequest
}{
	queue: make(chan taskStatePurgeRequest, taskStateCleanupCapacity),
}

func scheduleTaskStatePurge(req taskStatePurgeRequest) bool {
	taskStateCleanupQueue.once.Do(func() {
		go func() {
			for req := range taskStateCleanupQueue.queue {
				started := time.Now()
				ctx, cancel := context.WithTimeout(context.WithoutCancel(req.ctx), taskStateCleanupTimeout)
				err := req.purgeTask(ctx, req.taskID)
				cancel()
				elapsed := time.Since(started)
				if err != nil {
					common.Warn("purge task state after delete",
						zap.String("task_id", req.taskID),
						zap.Duration("elapsed", elapsed),
						zap.Error(err),
					)
					continue
				}
				common.Debug("purged task state after delete",
					zap.String("task_id", req.taskID),
					zap.Duration("elapsed", elapsed),
				)
			}
		}()
	})
	select {
	case taskStateCleanupQueue.queue <- req:
		return true
	default:
		return false
	}
}

type InvalidTaskTransitionError struct {
	TaskID string
	From   string
	To     string
}

func (e *InvalidTaskTransitionError) Error() string {
	return fmt.Sprintf("task %s status cannot transition from %s to %s", e.TaskID, e.From, e.To)
}

// ErrTaskRunReplaced reports that a re-parse bound the task to a newer run, so
// the caller's run may no longer settle it.
var ErrTaskRunReplaced = errors.New("ingestion task has moved to another run")

type TaskStatusConflictError struct {
	TaskID        string
	ExpectedFrom  string
	AttemptedTo   string
	ActualCurrent string
}

// InvalidRunIdentityError reports a durable invariant violation discovered
// after a worker moves a task to RUNNING. Callers distinguish it from storage
// errors: the former must be settled as FAILED, while the latter is retried.
type InvalidRunIdentityError struct {
	TaskID string
	Reason string
}

func (e *InvalidRunIdentityError) Error() string {
	return fmt.Sprintf("task %s has invalid run identity: %s", e.TaskID, e.Reason)
}

func (e *TaskStatusConflictError) Error() string {
	return fmt.Sprintf("task %s status conflict: expected %s -> %s, actual current %s", e.TaskID, e.ExpectedFrom, e.AttemptedTo, e.ActualCurrent)
}

// tierResolver resolves the ingestion queue tier for a tenant. It is an
// injected seam so tests can drive paid/free/error outcomes without a live
// billing service. A nil field falls back to defaultTierResolver, whose
// implementation is edition-specific (ee uses billing; community is single
// tier).
type tierResolver func(ctx context.Context, tenantID string) (common.Tier, error)

type IngestionTaskService struct {
	documentDAO      *dao.DocumentDAO
	ingestionTaskDAO *dao.IngestionTaskDAO
	pipelineLogDAO   *dao.PipelineOperationLogDAO
	kbDAO            *dao.KnowledgebaseDAO
	userCanvasDAO    *dao.UserCanvasDAO
	taskPublisher    TaskPublisher
	logSettings      IngestionLogSettings
	eventEmitter     observability.IngestionEventEmitter
	// purgeTaskState removes the deleted task's run-scoped media cache state.
	// Nil resolves to the process-wide implementation.
	purgeTaskState func(context.Context, string) error
	tierResolver   tierResolver
}

func NewIngestionTaskService() *IngestionTaskService {
	return &IngestionTaskService{
		documentDAO:      dao.NewDocumentDAO(),
		ingestionTaskDAO: dao.NewIngestionTaskDAO(),
		pipelineLogDAO:   dao.NewPipelineOperationLogDAO(),
		kbDAO:            dao.NewKnowledgebaseDAO(),
		userCanvasDAO:    dao.NewUserCanvasDAO(),
		taskPublisher:    NewMessageQueueTaskPublisher(),
		logSettings:      DefaultIngestionLogSettings(),
		eventEmitter:     &observability.CommonLogEmitter{},
	}
}

func (s *IngestionTaskService) SetTaskPublisher(taskPublisher TaskPublisher) {
	if taskPublisher == nil {
		return
	}
	s.taskPublisher = taskPublisher
}

// SetTierResolver swaps the tenant->tier resolver. A nil argument is ignored so
// callers cannot accidentally drop back to the edition-specific default.
// Tests inject a deterministic resolver to keep routing assertions
// edition-independent.
func (s *IngestionTaskService) SetTierResolver(resolver tierResolver) {
	if resolver == nil {
		return
	}
	s.tierResolver = resolver
}

// SetEventEmitter swaps the lifecycle event sink. A nil argument is ignored so
// callers cannot accidentally disable emission by passing nil.
func (s *IngestionTaskService) SetEventEmitter(emitter observability.IngestionEventEmitter) {
	if emitter == nil {
		return
	}
	s.eventEmitter = emitter
}

// emitLifecycleEvent builds and emits a structured observability event for a
// task lifecycle transition. It is best-effort: any lookup failure or a nil
// emitter is silently ignored so the parse pipeline is never disrupted by
// observability. Enrichment reads the document (file name/type/size/parser) and
// the bound pipeline run (run number, begin/end, progress) and forwards them to
// observability.BuildIngestLog, which owns the field mapping onto common.IngestionLog.
// emitIngestLogTimeout bounds the lifetime of the background instrumentation
// goroutine so a hung DB cannot leak it. It is a single coarse bound for the
// whole emit, not a per-field timeout on the business path.
const emitIngestLogTimeout = 3 * time.Second

// emitLifecycleEvent forwards a task lifecycle transition to the observability
// sink. It is fire-and-forget: the business flow (e.g. task creation) must never
// block on or be affected by instrumentation work, regardless of what happens
// inside it (slow sink, DB error, panic). The caller snapshots the identity
// scalars and returns immediately; enrichment + emit run on a detached,
// panic-recovered goroutine.
func (s *IngestionTaskService) emitLifecycleEvent(ctx context.Context, task *entity.IngestionTask, status, errorInfo string, causes ...error) {
	if s.eventEmitter == nil || task == nil {
		return
	}
	// Snapshot the database handle synchronously, at emit time. The background
	// goroutine must read the store the business event fired against, not
	// whatever global dao.DB a later test (or caller) has since swapped in via
	// pushServiceDB. Reading a stale/missing global handle is what let a prior
	// test's instrumentation goroutine corrupt or race a later test's database.
	// Capturing the value here keeps each goroutine isolated to its own emit-time
	// store; if that store is later closed by teardown the best-effort read
	// simply fails instead of reaching into another test's data.
	db := dao.DB
	snap := ingestEventSnapshot{
		taskID:        task.ID,
		documentID:    task.DocumentID,
		userID:        task.UserID,
		datasetID:     task.DatasetID,
		pipelineLogID: task.PipelineLogID,
		status:        status,
		errorInfo:     errorInfo,
		errorCode:     ingestionErrorCode(errors.Join(causes...)),
	}
	go s.emitLifecycleEventAsync(ctx, snap, db)
}

// ingestEventSnapshot carries the immutable identity values needed to build an
// ingest log. It is copied at emit time so the background goroutine never shares
// the caller's *entity.IngestionTask (which the business flow may mutate after
// emitLifecycleEvent returns).
type ingestEventSnapshot struct {
	taskID        string
	documentID    string
	userID        string
	datasetID     string
	pipelineLogID *string
	status        string
	errorInfo     string
	errorCode     string
}

// emitLifecycleEventAsync performs the actual enrichment + emit off the business
// path. It is intentionally isolated: any panic is recovered (instrumentation
// must never crash the caller), and the context is detached from the caller's
// cancellation while preserving upstream-injected identity values.
func (s *IngestionTaskService) emitLifecycleEventAsync(parentCtx context.Context, snap ingestEventSnapshot, db *gorm.DB) {
	defer func() {
		if r := recover(); r != nil {
			common.Warn("ingest lifecycle emit panicked; isolated, business flow unaffected",
				zap.Any("panic", r))
		}
	}()
	// Detach from the caller's cancellation/deadline so the emit completes even
	// after the business request returns, keeping upstream-injected identity
	// (ingestor name, NATS subject, worker). A single coarse timeout bounds the
	// goroutine's lifetime; this is goroutine hygiene, not per-field processing.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parentCtx), emitIngestLogTimeout)
	defer cancel()

	task := &entity.IngestionTask{
		ID:            snap.taskID,
		DocumentID:    snap.documentID,
		UserID:        snap.userID,
		DatasetID:     snap.datasetID,
		PipelineLogID: snap.pipelineLogID,
	}
	var doc *entity.Document
	if s.documentDAO != nil && db != nil {
		doc, _ = s.documentDAO.GetByID(ctx, db, task.DocumentID)
	}
	logID := task.PipelineLogID
	if (logID == nil || *logID == "") && s.ingestionTaskDAO != nil && db != nil {
		if fresh, err := s.ingestionTaskDAO.GetByID(ctx, db, task.ID); err == nil {
			logID = fresh.PipelineLogID
		}
	}
	var run *entity.PipelineOperationLog
	if logID != nil && *logID != "" && s.pipelineLogDAO != nil && db != nil {
		run, _ = s.pipelineLogDAO.GetByID(ctx, db, *logID)
	}
	ctx = s.EnrichIngestIdentity(ctx, db, task, doc)
	// event_type now carries the event scope, which for lifecycle events is
	// always "task"; the lifecycle state itself is carried by status.
	log := observability.BuildIngestLog(ctx, task, doc, run, "task", snap.status, snap.errorInfo)
	if snap.errorCode != "" {
		log.Operation = map[string]any{"error_code": snap.errorCode}
	}
	s.eventEmitter.EmitIngestLog(ctx, log)
}

// EnrichIngestIdentity attaches the owning user and tenant display names to the
// context from which observability.BuildIngestLog reads them. The ingestor name,
// NATS subject and worker are injected upstream on the ingestor's own context;
// this completes the user/tenant half, which is only knowable from the task's
// owner id and its document's knowledgebase. Resolution is best-effort: a missing
// dao handle, an unresolvable id, or an empty name leaves the field empty so the
// sink omits it rather than disrupting the parse pipeline.
func (s *IngestionTaskService) EnrichIngestIdentity(ctx context.Context, db *gorm.DB, task *entity.IngestionTask, doc *entity.Document) context.Context {
	if db == nil {
		return ctx
	}
	if task != nil && task.UserID != "" {
		if nick, err := dao.NewUserDAO().GetNicknameByID(ctx, db, task.UserID); err == nil && nick != "" {
			ctx = observability.WithUserName(ctx, nick)
		}
	}
	if doc != nil && doc.KbID != "" {
		tenantID, err := dao.GetTenantIDByKBID(ctx, db, doc.KbID)
		if err == nil && tenantID != "" {
			if t, err := dao.NewTenantDAO().GetByID(ctx, db, tenantID); err == nil && t != nil && t.Name != nil && *t.Name != "" {
				ctx = observability.WithTenantName(ctx, *t.Name)
			}
		}
	}
	return ctx
}

func (s *IngestionTaskService) List(ctx context.Context, datasetID *string, page, pageSize int) ([]*entity.IngestionTask, error) {
	userID := permission.UserIDFromContext(ctx)
	if userID == "" {
		return nil, permission.ErrUnauthenticated
	}
	if datasetID == nil {
		return s.ingestionTaskDAO.ListByUserID(ctx, dao.DB, userID, page, pageSize)
	}
	return s.ingestionTaskDAO.ListByUserIDAndDatasetID(ctx, dao.DB, userID, *datasetID, page, pageSize)
}

func (s *IngestionTaskService) CreateForDocuments(ctx context.Context, datasetID string, docIDs []string) ([]*ParseDocumentResponse, error) {
	userID := permission.UserIDFromContext(ctx)
	if userID == "" {
		return nil, permission.ErrUnauthenticated
	}
	uniqueDocIDs := common.Deduplicate(docIDs)
	if len(uniqueDocIDs) == 0 {
		return nil, fmt.Errorf("no documents to parse")
	}

	// Populate this cache lazily so a batch avoids repeated knowledge-base reads.
	kbCache := make(map[string]*entity.Knowledgebase)

	responses := make([]*ParseDocumentResponse, 0, len(uniqueDocIDs))
	for _, docID := range uniqueDocIDs {
		// Validate dataset membership before creating or reusing a task.
		_, err := s.documentDAO.GetByDocumentIDAndDatasetID(ctx, dao.DB, docID, datasetID)
		if err != nil {
			responses = append(responses, &ParseDocumentResponse{
				DocumentID: docID,
				Result:     err.Error(),
			})
			continue
		}
		task := &entity.IngestionTask{
			DocumentID: docID,
			UserID:     userID,
			DatasetID:  datasetID,
			Schema:     nil,
			Status:     common.CREATED,
		}
		task, err = s.createAndEnqueueWithKBCache(ctx, task, kbCache)
		if err != nil {
			responses = append(responses, &ParseDocumentResponse{
				DocumentID: docID,
				Result:     err.Error(),
			})
			continue
		}

		responses = append(responses, &ParseDocumentResponse{
			DocumentID: docID,
			Result:     fmt.Sprintf("task_id: %s", task.ID),
		})
	}
	return responses, nil
}

func (s *IngestionTaskService) RequestStopMany(ctx context.Context, tasks []string, ownerUserID *string) ([]*entity.IngestionTask, error) {
	taskResponses := make([]*entity.IngestionTask, 0, len(tasks))
	for _, taskID := range tasks {
		if ownerUserID != nil {
			task, err := s.GetTask(ctx, taskID)
			if err != nil {
				return nil, err
			}
			if task.UserID != *ownerUserID {
				return nil, errors.New("task does not belong to the user")
			}
		}
		task, err := s.RequestStop(ctx, taskID)
		if err != nil {
			return nil, err
		}
		taskResponses = append(taskResponses, task)
	}
	return taskResponses, nil
}

func (s *IngestionTaskService) RemoveMany(ctx context.Context, tasks []string, ownerUserID *string) ([]map[string]string, error) {
	deletedTasks := make([]map[string]string, 0, len(tasks))
	for _, taskID := range tasks {
		taskRecord := map[string]string{"task_id": taskID}
		if _, err := s.Remove(ctx, taskID, ownerUserID); err != nil {
			taskRecord["remove"] = fmt.Sprintf("fail: %s", err.Error())
		} else {
			taskRecord["remove"] = "success"
		}
		deletedTasks = append(deletedTasks, taskRecord)
	}
	return deletedTasks, nil
}

// TransitionTaskToRunning performs only the task-state transition required
// before worker identity validation. It intentionally does not reset the
// document or advance a pipeline log. A STOPPING task is returned as is: only
// the caller knows whether a worker still owns it and will settle the stop.
func (s *IngestionTaskService) TransitionTaskToRunning(ctx context.Context, taskID string) (*entity.IngestionTask, error) {
	task, err := s.GetTask(ctx, taskID)
	if err != nil {
		return nil, err
	}
	switch task.Status {
	case common.CREATED, common.SCHEDULED:
		task, err = s.transitionFrom(ctx, taskID, []string{common.CREATED, common.SCHEDULED}, common.RUNNING)
		if err != nil {
			return nil, err
		}
		return task, nil
	case common.RUNNING, common.STOPPING, common.COMPLETED, common.STOPPED, common.FAILED:
		return task, nil
	default:
		return task, fmt.Errorf("task %s has unsupported status %s", taskID, task.Status)
	}
}

// PrepareValidatedRun performs the document and run-log initialization only
// after ReloadAndValidateRunIdentity has accepted the task's captured binding.
// Committed chunk/token counts must survive redelivery so ApplyDocCounts rolls
// only the result's delta into the knowledge base aggregate.
func (s *IngestionTaskService) PrepareValidatedRun(ctx context.Context, task *entity.IngestionTask) {
	if task == nil {
		return
	}
	if err := s.documentDAO.UpdateByID(ctx, dao.DB, task.DocumentID, map[string]interface{}{
		"progress":         float64(0),
		"process_duration": float64(0),
		"process_begin_at": time.Now(),
	}); err != nil {
		common.Warn(fmt.Sprintf("prepare validated run: mark document %s running for task %s: %v", task.DocumentID, task.ID, err))
	}
	s.advanceOpenLog(ctx, task, logFromUnstartOrScheduled, string(entity.TaskStatusRunning))
	s.recordRunMessage(ctx, task, "Task is running...")
	// Emit the running lifecycle event only after the document's worker-claim
	// time has been stamped, so the event's BeginTime (and wait_duration_s)
	// reflect this run rather than a zero or previous-run value. Emitting here
	// (guarded by a successful claim in the caller) keeps one running event per
	// actual run start.
	s.emitLifecycleEvent(ctx, task, common.RUNNING, "")
}

// ErrTaskNotInScope indicates RequestStopScoped was asked to stop a task whose
// current status is not among the caller-supplied allowed statuses. It is not a
// failure of the stop operation itself; callers treat it as a no-op for that task
// and may still count an already-stopped task as an idempotent success.
var ErrTaskNotInScope = errors.New("task status is not within the requested cancel scope")

// RequestStop stops a task unconditionally (as long as its status is one it can
// act on: CREATED/SCHEDULED/RUNNING). It is the per-task cancel path.
func (s *IngestionTaskService) RequestStop(ctx context.Context, taskID string) (*entity.IngestionTask, error) {
	task, err := s.GetTask(ctx, taskID)
	if err != nil {
		return nil, err
	}
	return s.stopActiveTask(ctx, task, nil)
}

// stopActiveTask performs the state transition for a task already loaded and known
// to be in a stoppable state. It centralizes the CREATED/SCHEDULED -> STOPPED and
// RUNNING -> STOPPING logic so RequestStop (unconditional) and RequestStopScoped
// (scope-checked) share one implementation and cannot drift apart. A nil allowed
// set means no scope restriction; otherwise a redirect to RUNNING is permitted
// only when RUNNING is in the caller's scope.
func (s *IngestionTaskService) stopActiveTask(ctx context.Context, task *entity.IngestionTask, allowed []string) (*entity.IngestionTask, error) {
	switch stopTargetStatus(task.Status) {
	case common.STOPPED:
		stopped, err := s.transitionToWithRun(ctx, dao.DB, task, []string{common.CREATED, common.SCHEDULED}, common.STOPPED, "")
		if err != nil {
			// The CAS can lose a race with the worker promoting the task to
			// RUNNING between the caller's read and this transition. The
			// conflict error already re-read the live status; when it is
			// RUNNING and within the caller's scope, follow the running-stop
			// path so the user's stop still takes effect instead of failing
			// spuriously. A narrow scope that excludes RUNNING must leave the
			// drifted task untouched. Every queued-stop side effect below runs
			// only after a successful CAS, so redirecting cannot duplicate any.
			var conflict *TaskStatusConflictError
			if errors.As(err, &conflict) && conflict.ActualCurrent == common.RUNNING &&
				(allowed == nil || statusInSet(common.RUNNING, allowed)) {
				return s.stopRunningTask(ctx, task.ID)
			}
			return nil, err
		}
		// The stop finalizes without a worker (no RUNNING phase, so no
		// terminal pipeline-log writer will run). Advance the open row to
		// CANCEL here, otherwise the detail page keeps a queued entry.
		s.finishQueuedTaskStop(ctx, stopped)
		return stopped, nil
	case common.STOPPING:
		return s.stopRunningTask(ctx, task.ID)
	default:
		return task, nil
	}
}

// stopTargetStatus owns the cancellation transition policy; empty means inactive.
func stopTargetStatus(status string) string {
	switch status {
	case common.CREATED, common.SCHEDULED:
		return common.STOPPED
	case common.RUNNING:
		return common.STOPPING
	default:
		return ""
	}
}

// transitionToWithRun applies the shared status CAS, optionally bound to one run.
func (s *IngestionTaskService) transitionToWithRun(ctx context.Context, db *gorm.DB, task *entity.IngestionTask, fromStatuses []string, to, pipelineLogID string) (*entity.IngestionTask, error) {
	if task == nil {
		return nil, errors.New("cannot transition a nil ingestion task")
	}
	var transitioned *entity.IngestionTask
	err := dao.RetryWrite(ctx, func() error {
		return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			if tx.Dialector.Name() == "sqlite" {
				// SQLite ignores FOR UPDATE; acquire its writer lock before reading.
				if err := tx.Exec("UPDATE ingestion_task SET id = id WHERE id = ?", task.ID).Error; err != nil {
					return err
				}
			}
			current, err := s.ingestionTaskDAO.GetByIDForUpdate(ctx, tx, task.ID)
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return common.ErrTaskNotFound
			}
			if err != nil {
				return err
			}
			transitioned, err = s.transitionLockedTask(ctx, tx, current, fromStatuses, to, pipelineLogID)
			return err
		})
	})
	return transitioned, err
}

// transitionLockedTask requires the caller to hold the task row lock.
func (s *IngestionTaskService) transitionLockedTask(ctx context.Context, tx *gorm.DB, task *entity.IngestionTask, fromStatuses []string, to, pipelineLogID string) (*entity.IngestionTask, error) {
	for _, from := range fromStatuses {
		if err := validateTransition(from, to); err != nil {
			return nil, &InvalidTaskTransitionError{TaskID: task.ID, From: from, To: to}
		}
	}
	query := tx
	if pipelineLogID != "" {
		query = query.Where("pipeline_log_id = ?", pipelineLogID)
	}
	updated, err := s.ingestionTaskDAO.UpdateStatusIfCurrent(ctx, query, task.ID, fromStatuses, to)
	if err != nil {
		return nil, err
	}
	current, err := s.ingestionTaskDAO.GetByID(ctx, tx, task.ID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, common.ErrTaskNotFound
	}
	if err != nil {
		return nil, err
	}
	if !updated {
		return nil, &TaskStatusConflictError{TaskID: task.ID, ExpectedFrom: strings.Join(fromStatuses, "/"), AttemptedTo: to, ActualCurrent: current.Status}
	}
	return current, nil
}

func (s *IngestionTaskService) finishQueuedTaskStop(ctx context.Context, task *entity.IngestionTask) {
	s.advanceOpenLog(ctx, task, logFromUnstartOrScheduled, string(entity.TaskStatusCancel))
	s.recordRunTerminal(ctx, task, "Task stopped by user.")
	s.emitLifecycleEvent(ctx, task, common.STOPPED, "Task stopped by user.")
}

// stopRunningTask moves an already-running task to STOPPING, the single
// cancel signal the worker polls. It serves both the direct RUNNING branch
// and the redirect taken when a queued-stop CAS loses the race to the
// worker's RUNNING transition.
func (s *IngestionTaskService) stopRunningTask(ctx context.Context, taskID string) (*entity.IngestionTask, error) {
	task, err := s.transition(ctx, taskID, common.STOPPING)
	if err != nil {
		// A task that reached a terminal state between the decision and the
		// STOPPING CAS has already satisfied the stop request. Report the live
		// terminal task as a no-op success rather than a status conflict.
		var conflict *TaskStatusConflictError
		var invalid *InvalidTaskTransitionError
		terminal := ""
		switch {
		case errors.As(err, &conflict) && common.IsTerminalTaskStatus(conflict.ActualCurrent):
			terminal = conflict.ActualCurrent
		case errors.As(err, &invalid) && common.IsTerminalTaskStatus(invalid.From):
			terminal = invalid.From
		}
		if terminal != "" {
			live, getErr := s.GetTask(ctx, taskID)
			if getErr != nil {
				return nil, getErr
			}
			return live, nil
		}
		return nil, err
	}
	return task, nil
}

// RequestStopScoped stops a task only when its current status is among allowed.
// The scope check runs after the task is loaded (GetTask) and before any
// transition, so a status that drifts between the caller's list/lookup query and
// this call cannot cause an out-of-scope stop: the TOCTOU window the caller's
// earlier read opened is closed here, atomically with the CAS that performs the
// transition. A status outside allowed returns the loaded task and
// ErrTaskNotInScope without any state change. An empty allowed set permits no
// status, so every task is out of scope.
func (s *IngestionTaskService) RequestStopScoped(ctx context.Context, taskID string, allowed []string) (*entity.IngestionTask, error) {
	task, err := s.GetTask(ctx, taskID)
	if err != nil {
		return nil, err
	}
	if !statusInSet(task.Status, allowed) {
		return task, ErrTaskNotInScope
	}
	return s.stopActiveTask(ctx, task, allowed)
}

// statusInSet reports whether status equals one of the members of set.
func statusInSet(status string, set []string) bool {
	for _, s := range set {
		if s == status {
			return true
		}
	}
	return false
}

// SupersedeUnstartedTask closes a queued run before a replacement parse is
// created. A numbered pipeline log is an immutable run ledger, so this must
// record its cancellation rather than deleting the row with the task.
func (s *IngestionTaskService) SupersedeUnstartedTask(ctx context.Context, taskID string) error {
	_, err := s.supersedeUnstartedTask(ctx, taskID, "Task superseded by a new parse request.")
	return err
}

func (s *IngestionTaskService) supersedeUnstartedTask(ctx context.Context, taskID, terminalMessage string) (*entity.IngestionTask, error) {
	task, err := s.GetTask(ctx, taskID)
	if err != nil {
		return nil, err
	}
	switch task.Status {
	case common.CREATED, common.SCHEDULED:
		stopped, err := s.transition(ctx, taskID, common.STOPPED)
		if err != nil {
			return nil, err
		}
		if err := s.settleTaskRun(ctx, stopped, entity.TaskStatusCancel, terminalMessage); err != nil {
			return nil, err
		}
		s.emitLifecycleEvent(ctx, stopped, common.STOPPED, terminalMessage)
		return stopped, nil
	case common.RUNNING, common.STOPPING:
		return nil, fmt.Errorf("task %s is %s and cannot be superseded", taskID, task.Status)
	default:
		return task, nil
	}
}

// PruneDocumentTaskTx commits the run ledger and task deletion with the
// document. The caller may purge cached state only after commit.
func (s *IngestionTaskService) PruneDocumentTaskTx(ctx context.Context, tx *gorm.DB, documentID, message string) (*entity.IngestionTask, error) {
	task, err := s.ingestionTaskDAO.GetByDocumentID(ctx, tx, documentID)
	if err != nil || task == nil {
		return nil, err
	}
	task, err = s.ingestionTaskDAO.GetByIDForUpdate(ctx, tx, task.ID)
	if err != nil {
		return nil, err
	}
	status := entity.TaskStatusCancel
	queued := task.Status == common.CREATED || task.Status == common.SCHEDULED
	switch task.Status {
	case common.CREATED, common.SCHEDULED:
		task, err = s.transitionLockedTask(ctx, tx, task, []string{task.Status}, common.STOPPED, "")
		if err != nil {
			return nil, err
		}
	case common.STOPPED:
	case common.COMPLETED:
		status, message = entity.TaskStatusDone, taskTerminalMessageComplete
	case common.FAILED:
		status, message = entity.TaskStatusFail, taskTerminalMessageFailed
	default:
		return nil, fmt.Errorf("cannot prune document %s with task in state %s", documentID, task.Status)
	}
	if task.PipelineLogID != nil && *task.PipelineLogID != "" {
		id := *task.PipelineLogID
		_, err = s.pipelineLogDAO.AdvanceOpenLog(ctx, tx, id, dao.OpenPipelineOperationStatuses(), string(status))
		if err == nil {
			err = s.ensureTerminalEvent(ctx, tx, id, task.ID, message, "")
		}
		if err != nil && (queued || !errors.Is(err, gorm.ErrRecordNotFound)) {
			return nil, err
		}
	}
	// Leave time in the connector transaction for the remaining metadata writes.
	settleCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	err = s.settleImageUploads(settleCtx, tx, task)
	cancel()
	if err != nil {
		return nil, err
	}
	deleted, err := s.ingestionTaskDAO.DeleteIfTerminal(ctx, tx, task.ID)
	if err != nil {
		return nil, err
	}
	if deleted != 1 {
		return nil, fmt.Errorf("task %s changed during prune", task.ID)
	}
	return task, nil
}

// PrepareDocumentTaskForCleanup rejects an active task and freezes a queued
// task before destructive document cleanup. The caller deletes the returned
// terminal task after purging its run-scoped cache state.
func (s *IngestionTaskService) PrepareDocumentTaskForCleanup(ctx context.Context, documentID, terminalMessage string) (*entity.IngestionTask, error) {
	task, err := s.ingestionTaskDAO.GetByDocumentID(ctx, dao.DB, documentID)
	if err != nil {
		return nil, err
	}
	if task == nil {
		return nil, nil
	}
	switch task.Status {
	case common.CREATED, common.SCHEDULED:
		return s.supersedeUnstartedTask(ctx, task.ID, terminalMessage)
	case common.RUNNING, common.STOPPING:
		return nil, fmt.Errorf("document %s ingestion task %s is %s; stop it and wait for a terminal state before cleanup", documentID, task.ID, task.Status)
	// Terminal cleanup can proceed when its ledger has already been deleted.
	// Queued tasks above must still settle successfully before becoming removable.
	case common.STOPPED:
		if err := s.settleTaskRun(ctx, task, entity.TaskStatusCancel, terminalMessage); err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, err
		}
		return task, nil
	case common.COMPLETED:
		if err := s.settleTaskRun(ctx, task, entity.TaskStatusDone, taskTerminalMessageComplete); err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, err
		}
		return task, nil
	case common.FAILED:
		if err := s.settleTaskRun(ctx, task, entity.TaskStatusFail, taskTerminalMessageFailed); err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, err
		}
		return task, nil
	default:
		return nil, fmt.Errorf("document %s ingestion task %s has unrecognized status %q", documentID, task.ID, task.Status)
	}
}

// transitionRun moves a task to the given status on behalf of one run. It
// returns ErrTaskRunReplaced when the task is bound to another run, and a nil
// task when the run is already terminal. An empty pipelineLogID skips the run
// check, for tasks that carry no run identity.
func (s *IngestionTaskService) transitionRun(ctx context.Context, taskID, pipelineLogID, to string) (*entity.IngestionTask, error) {
	task, err := s.GetTask(ctx, taskID)
	if err != nil {
		return nil, err
	}
	if pipelineLogID != "" && (task.PipelineLogID == nil || *task.PipelineLogID != pipelineLogID) {
		return nil, fmt.Errorf("task %s, run %s: %w", taskID, pipelineLogID, ErrTaskRunReplaced)
	}
	if isTerminalIngestionTask(task.Status) {
		return nil, nil
	}
	return s.transitionToWithRun(ctx, dao.DB, task, []string{task.Status}, to, pipelineLogID)
}

// MarkCompleted transitions the run's task to COMPLETED. It is a no-op when the
// task is already terminal.
func (s *IngestionTaskService) MarkCompleted(ctx context.Context, taskID, pipelineLogID string) error {
	updated, err := s.transitionRun(ctx, taskID, pipelineLogID, common.COMPLETED)
	if err != nil || updated == nil {
		return err
	}
	s.emitLifecycleEvent(ctx, updated, common.COMPLETED, "")
	return nil
}

// MarkFailed transitions the run's task to FAILED and emits a lifecycle event
// carrying the terminal reason. It is a no-op when the task is already
// terminal. Causes preserve structured classification independently of the
// event's ErrorInfo text.
func (s *IngestionTaskService) MarkFailed(ctx context.Context, taskID, pipelineLogID, reason string, causes ...error) error {
	updated, err := s.transitionRun(ctx, taskID, pipelineLogID, common.FAILED)
	if err != nil || updated == nil {
		return err
	}
	s.emitLifecycleEvent(ctx, updated, common.FAILED, reason, causes...)
	return nil
}

// MarkStopped transitions the run's task to STOPPED, passing through STOPPING
// when it is still RUNNING. It is a no-op when the task is already terminal.
func (s *IngestionTaskService) MarkStopped(ctx context.Context, taskID, pipelineLogID string) error {
	task, err := s.GetTask(ctx, taskID)
	if err != nil {
		return err
	}
	if task.Status == common.RUNNING {
		if _, err = s.transitionRun(ctx, taskID, pipelineLogID, common.STOPPING); err != nil {
			return err
		}
	}
	updated, err := s.transitionRun(ctx, taskID, pipelineLogID, common.STOPPED)
	if err != nil || updated == nil {
		return err
	}
	s.emitLifecycleEvent(ctx, updated, common.STOPPED, "")
	return nil
}

func (s *IngestionTaskService) Remove(ctx context.Context, taskID string, userID *string) (*dao.TaskInfo, error) {
	task, err := s.GetTask(ctx, taskID)
	if err != nil {
		return nil, err
	}
	if userID != nil && task.UserID != *userID {
		return nil, errors.New("task does not belong to the user")
	}
	// Numbered pipeline logs are immutable run ledgers. A queued run must be
	// settled before its task row is deleted, otherwise no worker remains to
	// write the cancellation terminal event and the log stays open forever.
	if task.Status == common.CREATED || task.Status == common.SCHEDULED {
		if task.PipelineLogID != nil && *task.PipelineLogID != "" {
			run, runErr := s.pipelineLogDAO.GetByID(ctx, dao.DB, *task.PipelineLogID)
			if runErr != nil {
				return nil, runErr
			}
			if run.RunCount != nil && *run.RunCount > 0 {
				if err := s.SupersedeUnstartedTask(ctx, taskID); err != nil {
					return nil, err
				}
			}
		}
	}
	// A terminal task normally closes its own run, but that terminal write is
	// best-effort: when it was lost the ledger stays open with no worker left to
	// settle it. Settlement is idempotent, so finish it before deleting the row
	// — the same rule PrepareDocumentTaskForCleanup applies to document cleanup.
	if runStatus, message, ok := terminalRunSettlement(task.Status); ok && task.PipelineLogID != nil && *task.PipelineLogID != "" {
		run, runErr := s.pipelineLogDAO.GetByID(ctx, dao.DB, *task.PipelineLogID)
		if runErr != nil && !errors.Is(runErr, gorm.ErrRecordNotFound) {
			return nil, runErr
		}
		if run != nil && run.RunCount != nil && *run.RunCount > 0 {
			if err := s.settleTaskRun(ctx, task, runStatus, message); err != nil {
				return nil, err
			}
		}
	}
	if _, _, terminal := terminalRunSettlement(task.Status); terminal {
		if err := s.SettleImageUploads(ctx, task); err != nil {
			return nil, err
		}
	}
	info, err := s.ingestionTaskDAO.Delete(ctx, dao.DB, taskID, userID)
	if err != nil {
		return nil, err
	}
	// The row is gone, so purge failures cannot be retried by the caller and
	// TTL remains the backstop. Keep backend I/O off the request path; RemoveMany
	// may otherwise accumulate one slow Kvrocks round-trip per deleted task.
	purgeTaskState := s.purgeTaskState
	if purgeTaskState == nil {
		purgeTaskState = ingestionpipeline.PurgeTaskState
	}
	if !scheduleTaskStatePurge(taskStatePurgeRequest{
		ctx:       ctx,
		taskID:    taskID,
		purgeTask: purgeTaskState,
	}) {
		common.Warn("task-state cleanup queue is full",
			zap.String("task_id", taskID),
			zap.Int("capacity", taskStateCleanupCapacity),
		)
	}
	return info, nil
}

// terminalRunSettlement maps a terminal task to the run status and terminal
// message its ledger should carry.
func terminalRunSettlement(taskStatus string) (entity.TaskStatus, string, bool) {
	switch taskStatus {
	case common.STOPPED:
		return entity.TaskStatusCancel, "Task superseded by a new parse request.", true
	case common.COMPLETED:
		return entity.TaskStatusDone, taskTerminalMessageComplete, true
	case common.FAILED:
		return entity.TaskStatusFail, taskTerminalMessageFailed, true
	default:
		return "", "", false
	}
}

func (s *IngestionTaskService) GetTask(ctx context.Context, taskID string) (*entity.IngestionTask, error) {
	if dao.DB == nil {
		// Every task-status write funnels through here (MarkFailed/Stopped/
		// Completed), and that includes the panic-recovery path in the ingestor
		// worker. Dereferencing a nil handle there turns a recovered task panic
		// into a panicking recovery handler, which kills the worker process.
		return nil, errors.New("ingestion task: nil database")
	}
	task, err := s.ingestionTaskDAO.GetByID(ctx, dao.DB, taskID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, common.ErrTaskNotFound
		}
		return nil, err
	}
	return task, nil
}

// ReloadAndValidateRunIdentity reloads a worker task and verifies that its
// immutable run binding exists, belongs to the same document/dataset, and has
// a positive Go-owned display number. It performs no writes and never creates
// a replacement row; callers can safely retry transient database errors.
func (s *IngestionTaskService) ReloadAndValidateRunIdentity(ctx context.Context, taskID string) (*entity.IngestionTask, error) {
	task, err := s.GetTask(ctx, taskID)
	if err != nil {
		return nil, err
	}
	if task.PipelineLogID == nil || *task.PipelineLogID == "" {
		return nil, &InvalidRunIdentityError{TaskID: taskID, Reason: "missing_pipeline_log_id"}
	}
	run, err := s.pipelineLogDAO.GetByID(ctx, dao.DB, *task.PipelineLogID)
	if err != nil {
		if dao.IsNotFoundErr(err) {
			return nil, &InvalidRunIdentityError{TaskID: taskID, Reason: "pipeline_log_not_found"}
		}
		return nil, err
	}
	if run.DocumentID != task.DocumentID {
		return nil, &InvalidRunIdentityError{TaskID: taskID, Reason: "pipeline_log_document_mismatch"}
	}
	if run.KbID != task.DatasetID {
		return nil, &InvalidRunIdentityError{TaskID: taskID, Reason: "pipeline_log_dataset_mismatch"}
	}
	if run.RunCount == nil || *run.RunCount <= 0 {
		return nil, &InvalidRunIdentityError{TaskID: taskID, Reason: "invalid_run_count"}
	}
	return task, nil
}

// GetTaskByDocument returns the document's latest ingestion task. A document
// may be parsed multiple times over its lifetime; the newest task (by
// create_time) is the current parse round, so doc-level run state derives from
// it alone.
func (s *IngestionTaskService) GetTaskByDocument(ctx context.Context, documentID string) (*entity.IngestionTask, error) {
	return s.ingestionTaskDAO.GetByDocumentID(ctx, dao.DB, documentID)
}

func validateTransition(from, to string) error {
	switch from {
	case common.CREATED:
		if to == common.SCHEDULED || to == common.RUNNING || to == common.STOPPED || to == common.FAILED {
			return nil
		}
	case common.SCHEDULED:
		if to == common.RUNNING || to == common.STOPPED || to == common.FAILED {
			return nil
		}
	case common.RUNNING:
		if to == common.STOPPING || to == common.COMPLETED || to == common.FAILED {
			return nil
		}
	case common.STOPPING:
		if to == common.STOPPED {
			return nil
		}
	case common.FAILED, common.STOPPED:
		if to == common.CREATED {
			return nil
		}
	}
	return &InvalidTaskTransitionError{From: from, To: to}
}

func (s *IngestionTaskService) newTaskStatusConflictError(ctx context.Context, taskID, expectedFrom, attemptedTo string) error {
	current, err := s.GetTask(ctx, taskID)
	if err != nil {
		return err
	}
	return &TaskStatusConflictError{
		TaskID:        taskID,
		ExpectedFrom:  expectedFrom,
		AttemptedTo:   attemptedTo,
		ActualCurrent: current.Status,
	}
}

func (s *IngestionTaskService) transitionFrom(ctx context.Context, taskID string, fromStatuses []string, to string) (*entity.IngestionTask, error) {
	task, err := s.GetTask(ctx, taskID)
	if err != nil {
		return nil, err
	}
	return s.transitionToWithRun(ctx, dao.DB, task, fromStatuses, to, "")
}

func (s *IngestionTaskService) transition(ctx context.Context, taskID string, to string) (*entity.IngestionTask, error) {
	task, err := s.GetTask(ctx, taskID)
	if err != nil {
		return nil, err
	}
	if err = validateTransition(task.Status, to); err != nil {
		var transitionErr *InvalidTaskTransitionError
		if errors.As(err, &transitionErr) {
			return task, &InvalidTaskTransitionError{TaskID: taskID, From: transitionErr.From, To: transitionErr.To}
		}
		return task, err
	}
	return s.transitionToWithRun(ctx, dao.DB, task, []string{task.Status}, to, "")
}

func (s *IngestionTaskService) CreateAndEnqueue(ctx context.Context, task *entity.IngestionTask) (*entity.IngestionTask, error) {
	return s.createAndEnqueueWithKBCache(ctx, task, nil)
}

// createAndEnqueueWithKBCache is CreateAndEnqueue with an optional
// knowledge-base cache for batch callers (CreateForDocuments resolves one kb
// for the whole batch). A nil cache behaves exactly like CreateAndEnqueue.
func (s *IngestionTaskService) createAndEnqueueWithKBCache(ctx context.Context, task *entity.IngestionTask, kbCache map[string]*entity.Knowledgebase) (*entity.IngestionTask, error) {
	existing, err := s.ingestionTaskDAO.GetByDocumentID(ctx, dao.DB, task.DocumentID)
	if err != nil {
		return nil, err
	}
	if existing != nil {
		if existing.DatasetID != task.DatasetID {
			return nil, fmt.Errorf("document id %s has an ingestion task in a different dataset", task.DocumentID)
		}
		switch existing.Status {
		case common.CREATED:
			if err = s.ensureRunIdentity(ctx, existing, kbCache); err != nil {
				return nil, fmt.Errorf("ensure run identity for task %s: %w", existing.ID, err)
			}
			s.emitLifecycleEvent(ctx, existing, common.CREATED, "")
			subject, err := s.enqueueTask(ctx, existing, kbCache)
			if err != nil {
				s.settlePublishFailure(ctx, existing)
				return nil, err
			}
			return s.markScheduledAfterPublish(observability.WithNatsQueue(ctx, subject), existing.ID)
		case common.FAILED, common.STOPPED:
			if err := s.SettleImageUploads(ctx, existing); err != nil {
				return nil, fmt.Errorf("settle previous image uploads: %w", err)
			}
			boundLogID, err := s.retryWithFreshRunIdentity(ctx, existing, kbCache)
			if err != nil {
				return nil, fmt.Errorf("retry run identity for task %s: %w", existing.ID, err)
			}
			existing.PipelineLogID = &boundLogID
			existing.Status = common.CREATED
			s.emitLifecycleEvent(ctx, existing, common.CREATED, "")
			subject, err := s.enqueueTask(ctx, existing, kbCache)
			if err != nil {
				s.settlePublishFailure(ctx, existing)
				return nil, err
			}
			return s.markScheduledAfterPublish(observability.WithNatsQueue(ctx, subject), existing.ID)
		default:
			return nil, fmt.Errorf("document id %s already exists, status: %s, task id: %s", task.DocumentID, existing.Status, existing.ID)
		}
	}
	// Once CREATED is visible the task guard takes over. Never wait for queue
	// publication while holding a document's admission lock.
	unlock, err := LockDocumentIngestion(ctx, task.DocumentID)
	if err != nil {
		return nil, err
	}
	task.Status = common.CREATED
	created, err := s.createDocumentIngestionTask(ctx, task)
	unlock()
	if err != nil {
		return nil, err
	}
	if err = s.ensureRunIdentity(ctx, created, kbCache); err != nil {
		if rollbackErr := s.rollbackCreatedTask(ctx, created.ID); rollbackErr != nil {
			return nil, fmt.Errorf("ensure run identity for task %s: %w (rollback failed: %v)", created.ID, err, rollbackErr)
		}
		return nil, fmt.Errorf("ensure run identity for task %s: %w", created.ID, err)
	}
	s.emitLifecycleEvent(ctx, created, common.CREATED, "")
	subject, err := s.enqueueTask(ctx, created, kbCache)
	if err != nil {
		s.settlePublishFailure(ctx, created)
		return nil, err
	}
	return s.markScheduledAfterPublish(observability.WithNatsQueue(ctx, subject), created.ID)
}

// retryWithFreshRunIdentity reopens a terminal task for a new run. The status
// transition, old-binding release, and new-run creation/binding all commit in
// one short transaction, so an external observer never sees a runnable task
// whose replacement run identity is not ready yet. On any failure the whole
// transaction rolls back, leaving the task terminal with its prior binding and
// run count intact.
func (s *IngestionTaskService) retryWithFreshRunIdentity(ctx context.Context, task *entity.IngestionTask, kbCache map[string]*entity.Knowledgebase) (string, error) {
	if task == nil || task.ID == "" || task.DocumentID == "" || s.pipelineLogDAO == nil {
		return "", errors.New("run identity requires a task, document, and pipeline log DAO")
	}
	input, err := s.buildOpenLogInput(ctx, task, kbCache)
	if err != nil {
		return "", err
	}
	input.OperationStatus = string(entity.TaskStatusUnstart)
	unlock, err := LockDocumentIngestion(ctx, task.DocumentID)
	if err != nil {
		return "", err
	}
	defer unlock()
	var boundLogID string
	err = dao.RetryWrite(ctx, func() error {
		boundLogID = ""
		return dao.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			if err := lockIngestionTaskRowForWrite(tx, task.ID); err != nil {
				return err
			}
			if err := lockDatasetForDocumentIngestion(ctx, tx, task.DatasetID); err != nil {
				return err
			}
			lockedDocument, err := s.documentDAO.GetByIDForUpdate(ctx, tx, task.DocumentID)
			if err != nil {
				return err
			}
			lockedTask, err := s.ingestionTaskDAO.GetByIDForUpdate(ctx, tx, task.ID)
			if err != nil {
				return err
			}
			if lockedTask.DocumentID != lockedDocument.ID || lockedTask.DatasetID != input.KbID {
				return fmt.Errorf("task %s no longer matches document or dataset", lockedTask.ID)
			}
			if !statusInSet(lockedTask.Status, []string{common.FAILED, common.STOPPED}) {
				return &TaskStatusConflictError{TaskID: task.ID, ExpectedFrom: "FAILED/STOPPED", AttemptedTo: common.CREATED, ActualCurrent: lockedTask.Status}
			}
			if err := s.ingestionTaskDAO.ClearPipelineLogID(ctx, tx, lockedTask.ID); err != nil {
				return err
			}
			updated, err := s.ingestionTaskDAO.UpdateStatusIfCurrent(ctx, tx, lockedTask.ID, []string{common.FAILED, common.STOPPED}, common.CREATED)
			if err != nil {
				return err
			}
			if !updated {
				return &TaskStatusConflictError{TaskID: task.ID, ExpectedFrom: "FAILED/STOPPED", AttemptedTo: common.CREATED, ActualCurrent: lockedTask.Status}
			}
			runCount, err := s.pipelineLogDAO.NextRunCount(ctx, tx, lockedTask.DocumentID)
			if err != nil {
				return err
			}
			input.RunCount = runCount
			log, err := s.pipelineLogDAO.CreateOpenLog(ctx, tx, input)
			if err != nil {
				return err
			}
			if err := s.ingestionTaskDAO.UpdatePipelineLogID(ctx, tx, lockedTask.ID, log.ID); err != nil {
				return err
			}
			boundLogID = log.ID
			return nil
		})
	})
	if err != nil {
		return "", err
	}
	return boundLogID, nil
}

func (s *IngestionTaskService) rollbackCreatedTask(ctx context.Context, taskID string) error {
	return dao.RetryWrite(ctx, func() error {
		_, err := s.ingestionTaskDAO.Delete(ctx, dao.DB, taskID, nil)
		return err
	})
}

// lockIngestionTaskRowForWrite takes the SQLite write lock before any SELECT in
// a transaction that also writes, avoiding deferred read-to-write upgrade
// failures (SQLITE_BUSY / SQLITE_BUSY_SNAPSHOT 517).
func lockIngestionTaskRowForWrite(tx *gorm.DB, taskID string) error {
	if tx.Dialector.Name() != "sqlite" {
		return nil
	}
	return tx.Exec("UPDATE ingestion_task SET id = id WHERE id = ?", taskID).Error
}

// markScheduledAfterPublish records a successful NATS publish. A worker may
// claim the task first and move it to RUNNING; the log write below is scoped to
// the unstarted from-state, so it never regresses a row the worker already
// advanced.
func (s *IngestionTaskService) markScheduledAfterPublish(ctx context.Context, taskID string) (*entity.IngestionTask, error) {
	updated, err := s.ingestionTaskDAO.UpdateStatusIfCurrent(ctx, dao.DB, taskID, []string{common.CREATED}, common.SCHEDULED)
	if err != nil {
		return nil, err
	}
	if updated {
		task, err := s.GetTask(ctx, taskID)
		if err != nil {
			return nil, err
		}
		s.advanceOpenLog(ctx, task, logFromUnstart, string(entity.TaskStatusSchedule))
		s.recordRunMessage(ctx, task, "Task is queued...")
		s.emitLifecycleEvent(ctx, task, common.SCHEDULED, "")
		return task, nil
	}

	task, err := s.GetTask(ctx, taskID)
	if err != nil {
		return nil, err
	}
	switch task.Status {
	case common.SCHEDULED, common.RUNNING, common.STOPPING, common.COMPLETED, common.FAILED, common.STOPPED:
		return task, nil
	default:
		return nil, s.newTaskStatusConflictError(ctx, taskID, common.CREATED, common.SCHEDULED)
	}
}

// ScheduleCreatedTasks publishes the tasks that were persisted before a
// process stopped but were not confirmed as scheduled. It is intended for the
// single startup recovery pass; a publish error leaves the task CREATED for a
// future startup or explicit parse request to retry.
//
// A recovered task may already carry a queued row written before the crash;
// markScheduledAfterPublish advances it in place instead of opening a second
// row, so startup recovery never duplicates the open row.
func (s *IngestionTaskService) ScheduleCreatedTasks(ctx context.Context) error {
	tasks, err := s.ingestionTaskDAO.ListByStatus(ctx, dao.DB, common.CREATED)
	if err != nil {
		return err
	}
	var recoveryErr error
	// Shared across the loop so repeated tasks for the same dataset resolve the
	// KB once rather than once per task.
	kbCache := make(map[string]*entity.Knowledgebase)
	for _, task := range tasks {
		if err := s.ensureRunIdentity(ctx, task, nil); err != nil {
			recoveryErr = errors.Join(recoveryErr, fmt.Errorf("ensure run identity for created task %s: %w", task.ID, err))
			continue
		}
		subject, err := s.enqueueTask(ctx, task, kbCache)
		if err != nil {
			s.settlePublishFailure(ctx, task)
			recoveryErr = errors.Join(recoveryErr, fmt.Errorf("schedule created task %s: %w", task.ID, err))
			continue
		}
		if _, err := s.markScheduledAfterPublish(observability.WithNatsQueue(ctx, subject), task.ID); err != nil {
			recoveryErr = errors.Join(recoveryErr, fmt.Errorf("mark task %s scheduled: %w", task.ID, err))
		}
	}
	return recoveryErr
}

// RepublishStaleScheduledTasks republishes SCHEDULED tasks whose last status
// write predates beforeMillis.
//
// A SCHEDULED row can outlive its broker message: JetStream stops redelivering
// after MaxDeliver, or the row was routed to a lane no ingestor drains. The row
// is then stranded — no consumer will ever see it again, and the document
// cannot be re-parsed because the ingest path treats SCHEDULED as in-flight.
//
// The caller must only invoke this while the broker holds no pending or
// unacknowledged messages. A SCHEDULED row that is merely waiting in a backlog
// is legitimate, and claimTask deduplicates only within one process, so
// republishing it would let a second ingestor execute the same document.
//
// ClaimStaleStatus makes the republish exclusive across ingestor replicas.
func (s *IngestionTaskService) RepublishStaleScheduledTasks(ctx context.Context, beforeMillis int64, batchSize int, kbCache map[string]*entity.Knowledgebase) (int, error) {
	tasks, err := s.ingestionTaskDAO.ListByStatusUpdatedBefore(ctx, dao.DB, common.SCHEDULED, beforeMillis, batchSize)
	if err != nil {
		return 0, err
	}
	if kbCache == nil {
		kbCache = make(map[string]*entity.Knowledgebase)
	}

	republished := 0
	for _, task := range tasks {
		// Read the clock per task: a batch can spend time publishing earlier
		// rows, and a claim stamped with the batch start would already look
		// stale to another ingestor by the time it was written.
		nowMillis := time.Now().UnixMilli()
		won, err := s.ingestionTaskDAO.ClaimStaleStatus(ctx, dao.DB, task.ID, common.SCHEDULED, beforeMillis, nowMillis)
		if err != nil {
			common.Warn(fmt.Sprintf("claim stranded SCHEDULED task %s: %v", task.ID, err))
			continue
		}
		if !won {
			continue
		}
		subject, err := s.enqueueTask(ctx, task, kbCache)
		if err != nil {
			// Keep the row SCHEDULED. The claim already pushed update_time
			// forward, which spaces retries out, and a transient broker outage
			// must not mark queued work FAILED.
			common.Warn(fmt.Sprintf("republish stranded SCHEDULED task %s: %v", task.ID, err))
			continue
		}
		republished++
		common.Warn(fmt.Sprintf("republished stranded SCHEDULED task %s for document %s on subject %s", task.ID, task.DocumentID, subject))
	}
	return republished, nil
}

// settlePublishFailure closes the already-numbered run after a broker publish
// failure. The number is an immutable document ledger entry, so rolling the
// task back or deleting the log would allow a future request to reuse it.
func (s *IngestionTaskService) settlePublishFailure(ctx context.Context, task *entity.IngestionTask) {
	if task == nil {
		return
	}
	pipelineLogID := ""
	if task.PipelineLogID != nil {
		pipelineLogID = *task.PipelineLogID
	}
	if err := s.MarkFailed(ctx, task.ID, pipelineLogID, "Task publish failed."); err != nil {
		common.Error(fmt.Sprintf("mark task %s failed after publish failure", task.ID), err)
		return
	}
	task.Status = common.FAILED
	s.advanceOpenLog(ctx, task, dao.OpenPipelineOperationStatuses(), string(entity.TaskStatusFail))
	s.recordRunTerminal(ctx, task, "Task publish failed.")
}

// resolveTier determines the priority lane for a task by resolving the tenant
// that owns its dataset. A resolver error (knowledgebase lookup failure,
// unknown tier) propagates so the caller settles the task as FAILED instead of
// silently dropping it onto a default lane.
//
// kbCache is an optional per-batch map of datasetID -> knowledgebase. Callers
// that enqueue many tasks for the same dataset (CreateForDocuments, the
// ScheduleCreatedTasks recovery loop) supply one so the KB lookup is done once
// per dataset, not once per task. A nil cache always queries the DAO; a cache
// miss falls back to the DAO and fills the (non-nil) cache on success.
func (s *IngestionTaskService) resolveTier(ctx context.Context, datasetID string, kbCache map[string]*entity.Knowledgebase) (common.Tier, error) {
	kb := kbCache[datasetID]
	if kb == nil {
		var err error
		kb, err = s.kbDAO.GetByID(ctx, dao.DB, datasetID)
		if err != nil {
			return "", fmt.Errorf("resolve tier: load knowledgebase %s: %w", datasetID, err)
		}
		if kb == nil {
			return "", fmt.Errorf("resolve tier: knowledgebase %s not found", datasetID)
		}
		if kbCache != nil {
			kbCache[datasetID] = kb
		}
	}
	resolver := s.tierResolver
	if resolver == nil {
		resolver = defaultTierResolver
	}
	return resolver(ctx, kb.TenantID)
}

func (s *IngestionTaskService) enqueueTask(ctx context.Context, task *entity.IngestionTask, kbCache map[string]*entity.Knowledgebase) (string, error) {
	tier, err := s.resolveTier(ctx, task.DatasetID, kbCache)
	if err != nil {
		return "", err
	}
	subject, err := common.SubjectForTier(tier)
	if err != nil {
		return "", err
	}
	taskMessage := common.TaskMessage{
		TaskID:   task.ID,
		TaskType: ingestionMessageType(task),
	}
	if err := s.taskPublisher.PublishTaskMessage(subject, taskMessage); err != nil {
		return "", err
	}
	return subject, nil
}

// logFromUnstart and logFromUnstartOrScheduled are the operation_status values
// an open pipeline-log row may carry when a stage advances it. Scoping each
// advance to its valid from-states keeps the transitions monotonic
// (unstart -> schedule -> running), so a late queued write cannot regress a row
// a worker already moved to running. Closing a row to a terminal status accepts
// any open state, i.e. dao.OpenPipelineOperationStatuses itself.
var (
	logFromUnstart            = []string{string(entity.TaskStatusUnstart)}
	logFromUnstartOrScheduled = []string{string(entity.TaskStatusUnstart), string(entity.TaskStatusSchedule)}
)

// ensureRunIdentity is the only creation path for a Go ingestion run. It is
// called before publication, never by a worker. A document row lock serializes
// MAX(run_count)+1 allocation, then the task is bound to the created row in
// the same short transaction.
func (s *IngestionTaskService) ensureRunIdentity(ctx context.Context, task *entity.IngestionTask, kbCache map[string]*entity.Knowledgebase) error {
	if task == nil || task.ID == "" || task.DocumentID == "" || s.pipelineLogDAO == nil {
		return errors.New("run identity requires a task, document, and pipeline log DAO")
	}
	if datasetRun, err := s.hasDatasetRunIdentity(ctx, task); datasetRun {
		return err
	}
	input, err := s.buildOpenLogInput(ctx, task, kbCache)
	if err != nil {
		return err
	}
	input.OperationStatus = string(entity.TaskStatusUnstart)
	var boundLogID string
	err = dao.RetryWrite(ctx, func() error {
		boundLogID = ""
		return dao.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			if err := lockIngestionTaskRowForWrite(tx, task.ID); err != nil {
				return err
			}
			lockedDocument, err := s.documentDAO.GetByIDForUpdate(ctx, tx, task.DocumentID)
			if err != nil {
				return err
			}
			lockedTask, err := s.ingestionTaskDAO.GetByIDForUpdate(ctx, tx, task.ID)
			if err != nil {
				return err
			}
			if lockedTask.DocumentID != lockedDocument.ID || lockedTask.DatasetID != input.KbID {
				return fmt.Errorf("task %s no longer matches document or dataset", lockedTask.ID)
			}
			if isTerminalIngestionTask(lockedTask.Status) {
				return fmt.Errorf("task %s is terminal", lockedTask.ID)
			}
			if lockedTask.PipelineLogID != nil && *lockedTask.PipelineLogID != "" {
				bound, err := s.pipelineLogDAO.GetByID(ctx, tx, *lockedTask.PipelineLogID)
				if err != nil {
					return err
				}
				if bound.DocumentID != lockedTask.DocumentID || bound.KbID != input.KbID || bound.RunCount == nil || *bound.RunCount <= 0 {
					return fmt.Errorf("task %s has invalid pipeline run binding %s", lockedTask.ID, bound.ID)
				}
				boundLogID = bound.ID
				return nil
			}

			runCount, err := s.pipelineLogDAO.NextRunCount(ctx, tx, lockedTask.DocumentID)
			if err != nil {
				return err
			}
			input.RunCount = runCount
			log, err := s.pipelineLogDAO.CreateOpenLog(ctx, tx, input)
			if err != nil {
				return err
			}
			if err := s.ingestionTaskDAO.UpdatePipelineLogID(ctx, tx, lockedTask.ID, log.ID); err != nil {
				return err
			}
			boundLogID = log.ID
			return nil
		})
	})
	if err != nil {
		return err
	}
	if boundLogID == "" {
		return errors.New("run identity was not bound")
	}
	task.PipelineLogID = &boundLogID
	return nil
}

func isTerminalIngestionTask(status string) bool {
	return status == common.COMPLETED || status == common.STOPPED || status == common.FAILED
}

// advanceOpenLog performs a best-effort ledger advance for non-cleanup flows.
func (s *IngestionTaskService) advanceOpenLog(ctx context.Context, task *entity.IngestionTask, fromStatuses []string, operationStatus string) {
	_, _ = s.advanceOpenLogIfOpen(ctx, task, fromStatuses, operationStatus)
}

// advanceOpenLogIfOpen moves a task's already-bound row to operationStatus and
// reports whether this call changed it. It never creates or adopts a row, so a
// worker cannot repair a missing identity or affect a newer run.
func (s *IngestionTaskService) advanceOpenLogIfOpen(ctx context.Context, task *entity.IngestionTask, fromStatuses []string, operationStatus string) (bool, error) {
	if task == nil || task.DocumentID == "" || s.pipelineLogDAO == nil {
		return false, nil
	}
	logID := ""
	if task.PipelineLogID != nil {
		logID = *task.PipelineLogID
	}
	if logID == "" {
		common.Warn(fmt.Sprintf("advance open pipeline log for task %s: missing run identity", task.ID))
		return false, nil
	}
	advanced, err := s.pipelineLogDAO.AdvanceOpenLog(ctx, dao.DB, logID, fromStatuses, operationStatus)
	if err != nil {
		common.Warn(fmt.Sprintf("advance open pipeline log for document %s to %s: %v", task.DocumentID, operationStatus, err))
	}
	return advanced, err
}

// settleTaskRun closes a terminal task's run ledger and ensures its terminal
// event exists. The event write is retried even when a previous attempt already
// advanced the operation row, so a partial settlement never becomes permanent.
func (s *IngestionTaskService) settleTaskRun(ctx context.Context, task *entity.IngestionTask, operationStatus entity.TaskStatus, terminalMessage string) error {
	if task == nil || task.PipelineLogID == nil || *task.PipelineLogID == "" {
		return nil
	}
	if _, err := s.advanceOpenLogIfOpen(ctx, task, dao.OpenPipelineOperationStatuses(), string(operationStatus)); err != nil {
		return err
	}
	if err := s.RecordTerminal(ctx, *task.PipelineLogID, task.ID, terminalMessage); err != nil {
		return fmt.Errorf("record terminal event for task %s run %s: %w", task.ID, *task.PipelineLogID, err)
	}
	return nil
}

func (s *IngestionTaskService) recordRunMessage(ctx context.Context, task *entity.IngestionTask, message string) {
	if task == nil || task.PipelineLogID == nil || *task.PipelineLogID == "" {
		return
	}
	if err := s.RecordMessage(ctx, *task.PipelineLogID, task.ID, message); err != nil {
		common.Warn(fmt.Sprintf("record run message for task %s: %v", task.ID, err))
	}
}

func (s *IngestionTaskService) recordRunTerminal(ctx context.Context, task *entity.IngestionTask, message string) {
	if task == nil || task.PipelineLogID == nil || *task.PipelineLogID == "" {
		return
	}
	if err := s.RecordTerminal(ctx, *task.PipelineLogID, task.ID, message); err != nil {
		common.Warn(fmt.Sprintf("record run terminal event for task %s: %v", task.ID, err))
	}
}

// buildOpenLogInput resolves immutable run metadata from the document and its
// knowledge base. The queued status and allocated run number are assigned by
// EnsureRunIdentity in its short database transaction.
func (s *IngestionTaskService) buildOpenLogInput(ctx context.Context, task *entity.IngestionTask, kbCache map[string]*entity.Knowledgebase) (dao.OpenLogInput, error) {
	var input dao.OpenLogInput
	doc, err := s.documentDAO.GetByID(ctx, dao.DB, task.DocumentID)
	if err != nil {
		return input, err
	}
	kbID := task.DatasetID
	if kbID == "" {
		kbID = doc.KbID
	}
	kb := kbCache[kbID]
	if kb == nil {
		kb, err = s.kbDAO.GetByID(ctx, dao.DB, kbID)
		if err != nil {
			return input, err
		}
		if kb == nil {
			return input, fmt.Errorf("knowledgebase %s not found", kbID)
		}
		if kbCache != nil {
			kbCache[kbID] = kb
		}
	}
	input = dao.OpenLogInput{
		DocumentID:     doc.ID,
		KbID:           kbID,
		TenantID:       kb.TenantID,
		ParserID:       doc.ParserID,
		DocumentSuffix: doc.Suffix,
		DocumentType:   doc.Type,
		PipelineTitle:  doc.ParserID,
		Avatar:         doc.Thumbnail,
	}
	if doc.Name != nil {
		input.DocumentName = *doc.Name
	}
	// SplitN always returns at least one part, so the prefix before "/" is
	// always available.
	input.SourceFrom = strings.SplitN(doc.SourceType, "/", 2)[0]
	if doc.PipelineID != nil {
		if pipelineID := strings.TrimSpace(*doc.PipelineID); pipelineID != "" {
			input.PipelineID = pipelineID
			if doc.PipelineVersionID != nil {
				input.PipelineVersionID = strings.TrimSpace(*doc.PipelineVersionID)
			}
			if canvas, err := s.userCanvasDAO.GetByID(ctx, dao.DB, pipelineID); err == nil && canvas != nil {
				if canvas.Title != nil && *canvas.Title != "" {
					input.PipelineTitle = *canvas.Title
				}
				input.Avatar = canvas.Avatar
			} else if err != nil && !errors.Is(err, dao.ErrUserCanvasNotFound) {
				common.Warn(fmt.Sprintf("CreateAndEnqueue: load pipeline %s for open log: %v", pipelineID, err))
			}
		}
	}
	input.PipelineTitle = common.TruncateRunes(input.PipelineTitle, common.PipelineTitleLimit)
	return input, nil
}

// UpdateComponentTotal records the number of components in the task's DSL
// graph - the authoritative denominator for progress percentage.
func (s *IngestionTaskService) UpdateComponentTotal(ctx context.Context, taskID string, total int) error {
	return s.ingestionTaskDAO.UpdateComponentTotal(ctx, dao.DB, taskID, total)
}

// RecordLifecycle writes one component lifecycle event for an already
// validated run. The worker supplies the captured pipeline log ID, never a
// value reloaded from the mutable task row.
func (s *IngestionTaskService) RecordLifecycle(ctx context.Context, pipelineLogID, taskID, component string, phase int, message string) error {
	if component == "" {
		return rejectIngestionEvent("missing_component", pipelineLogID, taskID, errors.New("ingestion lifecycle event requires a component"))
	}
	if phase < 0 || phase > 2 {
		return rejectIngestionEvent("invalid_phase", pipelineLogID, taskID, fmt.Errorf("ingestion lifecycle event has invalid phase %d", phase))
	}
	return s.insertEvent(ctx, ingestionEventLifecycle, pipelineLogID, taskID, component, phase, message)
}

// RecordMessage writes supplemental process detail without affecting component
// progress aggregation.
func (s *IngestionTaskService) RecordMessage(ctx context.Context, pipelineLogID, taskID, message string) error {
	return s.insertEvent(ctx, ingestionEventMessage, pipelineLogID, taskID, "", 0, message)
}

// RecordTerminal writes a run's terminal explanation and classifies any supplied causes.
func (s *IngestionTaskService) RecordTerminal(ctx context.Context, pipelineLogID, taskID, message string, causes ...error) error {
	errorCode := ingestionErrorCode(errors.Join(causes...))
	if err := s.ensureTerminalEvent(ctx, dao.DB, pipelineLogID, taskID, message, errorCode); err != nil {
		return err
	}
	foldContext := context.WithoutCancel(ctx)
	foldStarted := time.Now()
	foldResult, foldErr := s.foldIngestionRun(foldContext, pipelineLogID, s.logSettings.MaxRowsPerRun)
	logIngestionFoldResult(taskID, pipelineLogID, foldResult, time.Since(foldStarted), foldErr)
	if foldErr != nil {
		common.Warn(fmt.Sprintf("fold terminal ingestion run %s: %v", pipelineLogID, foldErr))
	}
	run, err := s.pipelineLogDAO.GetByID(foldContext, dao.DB, pipelineLogID)
	if err != nil {
		common.Warn(fmt.Sprintf("load terminal ingestion run %s for document trimming: %v", pipelineLogID, err))
		logIngestionTrimResult("", taskID, pipelineLogID, ingestionDocumentTrimResult{}, 0, err)
		return nil
	}
	trimStarted := time.Now()
	trimResult, trimErr := s.trimIngestionDocument(foldContext, run.DocumentID, pipelineLogID, s.logSettings.MaxRowsPerDocument)
	logIngestionTrimResult(run.DocumentID, taskID, pipelineLogID, trimResult, time.Since(trimStarted), trimErr)
	if trimErr != nil {
		common.Warn(fmt.Sprintf("trim ingestion document %s after terminal run %s: %v", run.DocumentID, pipelineLogID, trimErr))
	}
	return nil
}

// ensureTerminalEvent serializes terminal writers on the run row and inserts
// the terminal event only when one is not already present. This makes retrying
// settlement safe after the operation status has already advanced.
func (s *IngestionTaskService) ensureTerminalEvent(ctx context.Context, db *gorm.DB, pipelineLogID, taskID, message, errorCode string) error {
	if db == nil {
		return errors.New("ingestion task: nil database")
	}
	return dao.RetryWrite(ctx, func() error {
		return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			if tx.Dialector.Name() == "sqlite" {
				if err := tx.Exec("UPDATE ingestion_task SET id = id WHERE id = ?", taskID).Error; err != nil {
					return err
				}
			}
			// Pruning takes the task lock before updating its run ledger.
			_, taskErr := s.ingestionTaskDAO.GetByIDForUpdate(ctx, tx, taskID)
			if taskErr != nil && !errors.Is(taskErr, gorm.ErrRecordNotFound) {
				return taskErr
			}
			var run entity.PipelineOperationLog
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
				Take(&run, "id = ?", pipelineLogID).Error; err != nil {
				return err
			}
			if taskErr != nil {
				return nil
			}
			var count int64
			if err := tx.Model(&entity.IngestionTaskLog{}).
				Where("pipeline_log_id = ? AND event_type = ?", pipelineLogID, dao.EventTypeTerminal).
				Count(&count).Error; err != nil {
				return err
			}
			if count > 0 {
				return nil
			}
			return s.insertEventOnDB(ctx, tx, ingestionEventTerminal, pipelineLogID, taskID, "", 0, message, errorCode)
		})
	})
}

func rejectIngestionEvent(reason, pipelineLogID, taskID string, err error) error {
	common.Warn("ingestion_log_event_rejected",
		zap.String("event", "ingestion_log_event_rejected"),
		zap.String("reason", reason),
		zap.String("pipeline_log_id", pipelineLogID),
		zap.String("task_id", taskID),
	)
	return err
}

func (s *IngestionTaskService) insertEvent(ctx context.Context, kind ingestionEventKind, pipelineLogID, taskID, component string, phase int, message string) error {
	if dao.DB == nil {
		return errors.New("ingestion task: nil database")
	}
	return dao.RetryWrite(ctx, func() error {
		return dao.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			return s.insertEventOnDB(ctx, tx, kind, pipelineLogID, taskID, component, phase, message, "")
		})
	})
}

// insertEventOnDB holds the task lock through the insert in the caller's transaction.
func (s *IngestionTaskService) insertEventOnDB(ctx context.Context, db *gorm.DB, kind ingestionEventKind, pipelineLogID, taskID, component string, phase int, message, errorCode string) error {
	if pipelineLogID == "" {
		return rejectIngestionEvent("missing_pipeline_log_id", pipelineLogID, taskID, errors.New("ingestion event requires a pipeline log id"))
	}
	if taskID == "" {
		return rejectIngestionEvent("missing_task_id", pipelineLogID, taskID, errors.New("ingestion event requires a task id"))
	}
	eventType := 0
	switch kind {
	case ingestionEventLifecycle:
		eventType = dao.EventTypeLifecycle
	case ingestionEventMessage:
		eventType = dao.EventTypeMessage
	case ingestionEventTerminal:
		eventType = dao.EventTypeTerminal
	case ingestionEventSystem:
		eventType = dao.EventTypeSystem
	default:
		return rejectIngestionEvent("invalid_kind", pipelineLogID, taskID, errors.New("ingestion event has invalid kind"))
	}
	if kind != ingestionEventLifecycle {
		component = ""
		phase = 0
	}
	// Terminal recording already locked the task before locking the run.
	if kind != ingestionEventTerminal {
		if db.Dialector.Name() == "sqlite" {
			// SQLite ignores FOR UPDATE: take the writer lock before reading the
			// task so concurrent event inserts serialize instead of failing a
			// deferred read-then-write upgrade with SQLITE_BUSY.
			if err := db.Exec("UPDATE ingestion_task SET id = id WHERE id = ?", taskID).Error; err != nil {
				return err
			}
		}
		if _, err := s.ingestionTaskDAO.GetByIDForUpdate(ctx, db, taskID); err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
			return err
		}
	}
	message = s.truncateIngestionEventMessage(message)
	checkpoint := entity.JSONMap{}
	if errorCode != "" {
		checkpoint["error_code"] = errorCode
	}
	now := time.Now().Local()
	// EventTypeLifecycle is zero while the database default is the defensive
	// legacy value. A map keeps the explicitly mapped protocol value intact;
	// GORM otherwise substitutes a default-tag value for a zero struct field.
	return db.WithContext(ctx).Model(&entity.IngestionTaskLog{}).Create(map[string]interface{}{
		"task_id":         taskID,
		"pipeline_log_id": pipelineLogID,
		"checkpoint":      checkpoint,
		"phase":           phase,
		"event_type":      eventType,
		"component":       component,
		"message":         message,
		"create_time":     now.UnixMilli(),
		"create_date":     now.Truncate(time.Second),
		"update_time":     now.UnixMilli(),
		"update_date":     now.Truncate(time.Second),
	}).Error
}

// truncateIngestionEventMessage enforces both limits on the persisted text.
// The marker is part of the limit, and the dropped count is measured in runes
// so the result never splits a UTF-8 sequence or misreports multibyte text.
func (s *IngestionTaskService) truncateIngestionEventMessage(message string) string {
	limits := s.logSettings
	if limits.MaxMessageChars <= 0 || limits.MaxMessageBytes <= 0 {
		limits = DefaultIngestionLogSettings()
	}
	if len([]rune(message)) <= limits.MaxMessageChars && len([]byte(message)) <= limits.MaxMessageBytes {
		return message
	}

	runes := []rune(message)
	prefixLen := len(runes)
	if prefixLen > limits.MaxMessageChars {
		prefixLen = limits.MaxMessageChars
	}
	for prefixLen >= 0 {
		dropped := len(runes) - prefixLen
		marker := fmt.Sprintf("… [truncated, %d chars dropped]", dropped)
		candidate := string(runes[:prefixLen]) + marker
		if len([]rune(candidate)) <= limits.MaxMessageChars && len([]byte(candidate)) <= limits.MaxMessageBytes {
			return candidate
		}
		prefixLen--
	}

	// The marker is tiny relative to the configured limits for any practical
	// input. Keep a defensive fallback for an unexpectedly huge rune count.
	marker := fmt.Sprintf("… [truncated, %d chars dropped]", len(runes))
	return common.TruncateRunes(marker, limits.MaxMessageChars)
}

// FinalizeStoppingTask finalizes a task left in STOPPING after its worker
// disappeared — for example a shutdown race where the stop was accepted but
// no terminal state was durably written. Both the MQ redelivery path and the
// startup recovery path call this so the two share one implementation.
//
// It is idempotent: a terminal task is a no-op; a task that is not STOPPING
// is rejected so recovery never finalizes a still-running task by mistake.
func (s *IngestionTaskService) FinalizeStoppingTask(ctx context.Context, taskID string) error {
	task, err := s.GetTask(ctx, taskID)
	if err != nil {
		return err
	}
	if ingestionMessageType(task) != common.TaskTypeIngestionTask {
		// Its worker must settle the dataset log and undo any partial writes.
		return nil
	}
	if isTerminalIngestionTask(task.Status) {
		// A prior finalize may have written STOPPED but crashed before
		// resetting the document progress, leaving the UI stuck at 0. Repair
		// that leftover state; other terminal statuses are left untouched.
		if task.Status == common.STOPPED {
			s.resetStoppedDocumentProgress(ctx, task)
		}
		return nil
	}
	if task.Status != common.STOPPING {
		return s.newTaskStatusConflictError(ctx, taskID, common.STOPPING, common.STOPPED)
	}

	updated, err := s.transition(ctx, taskID, common.STOPPED)
	if err != nil {
		return err
	}
	s.advanceOpenLog(ctx, updated, dao.OpenPipelineOperationStatuses(), string(entity.TaskStatusCancel))
	s.recordRunTerminal(ctx, updated, "Task stopped by user.")
	s.emitLifecycleEvent(ctx, updated, common.STOPPED, "Task stopped by user.")

	// The UI reads document.progress for the in-progress bar; a finalized
	// task must leave it at -1 just like the worker-driven cancel path.
	s.resetStoppedDocumentProgress(ctx, updated)
	return nil
}

// resetStoppedDocumentProgress best-effort resets a stopped task's document
// progress to -1 so the UI no longer shows an in-progress bar. It mirrors
// DocumentService.UpdateRunState without importing that package (which would
// create an import cycle), and is safe to call repeatedly.
func (s *IngestionTaskService) resetStoppedDocumentProgress(ctx context.Context, task *entity.IngestionTask) {
	if task == nil || task.DocumentID == "" || s.documentDAO == nil {
		return
	}
	updates := map[string]interface{}{"progress": float64(-1)}
	if doc, docErr := s.documentDAO.GetByID(ctx, dao.DB, task.DocumentID); docErr == nil && doc != nil && doc.ProcessBeginAt != nil {
		duration := time.Since(*doc.ProcessBeginAt).Seconds()
		if duration < 0 {
			duration = 0
		}
		updates["process_duration"] = duration
	}
	if err := s.documentDAO.UpdateByID(ctx, dao.DB, task.DocumentID, updates); err != nil {
		common.Warn(fmt.Sprintf("reset progress for stopped task %s document %s: %v", task.ID, task.DocumentID, err))
	}
}

func (s *IngestionTaskService) SettleImageUploads(ctx context.Context, task *entity.IngestionTask) error {
	return s.settleImageUploads(ctx, dao.DB, task)
}

func (*IngestionTaskService) settleImageUploads(ctx context.Context, db *gorm.DB, task *entity.IngestionTask) error {
	run := component.NewImageUploadRun(task, chunkcache.Client())
	return run.Settle(ctx, func(refs []entity.ImageRefOwner) error {
		if db == nil {
			return errors.New("chunk image cleanup requires the dataset database")
		}
		tenantID, err := dao.GetTenantIDByKBID(ctx, db, task.DatasetID)
		if err != nil {
			return err
		}
		eng, index := engine.Get(), IndexName(tenantID)
		if err := chunkversion.RefreshImageOwners(ctx, eng, index); err != nil {
			return err
		}
		return chunkversion.ReclaimImageRefs(ctx, eng, index, task.DatasetID, task.DocumentID, refs)
	})
}

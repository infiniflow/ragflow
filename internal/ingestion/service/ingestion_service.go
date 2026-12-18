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
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	infinityengine "ragflow/internal/engine/infinity"
	"ragflow/internal/entity"
	"ragflow/internal/ingestion"
	"ragflow/internal/ingestion/knowledge_compile"
	pipelinepkg "ragflow/internal/ingestion/pipeline"
	taskpkg "ragflow/internal/ingestion/task"
	"ragflow/internal/observability"
	"ragflow/internal/permission"
	servicepkg "ragflow/internal/service"
	"ragflow/internal/service/chunkversion"
	"ragflow/internal/service/datasetversion"
	"ragflow/internal/service/ingestprogress"

	"github.com/cenkalti/backoff/v5"
	"github.com/google/uuid"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

// defaultHeartbeatInterval paces the InProgress() working pulse that keeps an
// in-flight message's ack deadline renewed while a worker parses. It MUST stay
// comfortably below the consumer's ack deadline, which the server normalizes
// to BackOff[0] = 5s (see NatsEngine.InitConsumer): a pulse slower than the
// deadline lets the broker redeliver mid-run. A duplicate delivery renews its
// lease but remains unsettled until the owning worker reaches a durable
// outcome. If the worker or process stops, the broker can redeliver the
// unsettled message after the ack deadline.
const defaultHeartbeatInterval = 2 * time.Second

type Ingestor struct {
	id     string
	name   string
	ctx    context.Context // execution context for handles already owned by workers
	cancel context.CancelFunc

	dispatchCtx    context.Context // worker queue registration and Pull lifecycle
	dispatchCancel context.CancelFunc

	// Configuration
	maxConcurrency           int32
	version                  string
	heartbeatInterval        time.Duration
	memoryReconcileInterval  time.Duration
	memoryReconcileBatchSize int

	// Stranded-SCHEDULED recovery. See startTaskReconciler.
	taskReconcileInterval  time.Duration
	taskStaleAge           time.Duration
	taskReconcileBatchSize int

	// ingestorTier restricts which ingestion lanes this ingestor consumes. It
	// is set at construction from --ingestor-tier / RAGFLOW_INGESTOR_TIER and
	// defaults to TierDefault. The consume loop pulls only the lanes this tier
	// allows (see the engine's tier-restricted pull); in the community build the
	// only lane is default, so it is equivalent to the legacy whole-queue pull.
	ingestorTier common.Tier

	// Runtime state
	currentTasks         map[string]struct{} // set of task IDs currently claimed by a worker
	tasksMu              sync.RWMutex
	pendingCompileEvents map[string]pendingDocumentCompileEvent
	compileEventsMu      sync.Mutex
	activeWorkers        atomic.Int32 // number of worker goroutines currently in workerLoop
	activeLeases         map[*Heartbeat]*activeLease
	leasesMu             sync.Mutex
	stopLeases           atomic.Bool

	// Shutdown channel - receive on this to trigger graceful shutdown
	ShutdownCh chan struct{}

	// Worker pool
	workerQueue  chan *worker
	dispatcherWg sync.WaitGroup
	workerWg     sync.WaitGroup
	startOnce    sync.Once
	startErr     error
	workerOnce   sync.Once // guards startWorkerPool; must NOT be startOnce (Start wraps start() in startOnce, and start() calls startWorkerPool -> re-entry deadlock)
	stopOnce     sync.Once // guards close(ShutdownCh) against double-close on repeated Stop

	ingestionTaskSvc *servicepkg.IngestionTaskService
	docState         *docStateUpdater
	// memorySvc runs async memory-extraction tasks (TaskKindMemory) that share
	// the worker pool with ingestion tasks. nil disables memory extraction
	// (e.g. tests that don't exercise it).
	memorySvc *servicepkg.MemoryMessageService

	// knowledgeCompile is the dataset-level post-processing consumer owned by
	// this ingestor. It is driven by kcConcurrency owned
	// worker goroutines, each running the Consumer's Run loop (poll MySQL
	// scheduling rows + NATS notify → claim closed batch → merge → ack). The
	// MySQL knowledge_compile_docs and its queue tables are the scheduling
	// system of record and the source of same-KB serialization, so different
	// datasets compile in parallel while the same dataset is serialized by its
	// claim row. The workers are started/joined within the ingestor (via
	// compileWg), so they share its lifecycle and goroutine set instead of
	// running as a separate service goroutine.
	knowledgeCompile *knowledge_compile.Consumer
	kcLLMID          string
	kcEmbedding      string
	kcConcurrency    int32 // number of parallel dataset-level compile workers

	compileWg         sync.WaitGroup
	memoryReconcileWg sync.WaitGroup
	taskReconcileWg   sync.WaitGroup

	// runDocumentTask dispatches to the migrated task handler path.
	// Tests may override this to verify branch routing without invoking
	// the full downstream stack.
	runDocumentTask func(ctx context.Context, ingestionTask *entity.IngestionTask) error

	// runMemoryTask dispatches one async memory-extraction task. Tests may
	// override this to inject a panicking/failing runner without a live DB or
	// real MemoryMessageService. Defaults to defaultRunMemoryTask, which calls
	// memorySvc.HandleSaveToMemoryTask with the envelope task id and a unique
	// database lease owner.
	runMemoryTask func(ctx context.Context, taskID, leaseOwner string) (servicepkg.MemoryTaskDisposition, error)

	// reconcileMemoryTasks republishes due durable memory task wake-ups. Tests
	// may replace it to verify lifecycle behavior without a database or broker.
	reconcileMemoryTasks func(ctx context.Context) error

	// lastConsolidationReconcile is the last time the loop also looked for
	// consolidation states without a durable task. The loop is single-goroutine,
	// so the field needs no lock.
	lastConsolidationReconcile time.Time

	// cancelCheck is polled periodically (pollCancelInterval) during task
	// execution. When it returns true the task's context is cancelled, which
	// causes the pipeline to stop at the next ctx.Err() check. Defaults to a
	// DB status check: STOPPING is the single cancel signal. Tests may
	// override this to simulate cancel.
	cancelCheck func(ctx context.Context, taskID string) bool

	// deps bundles the process-wide singletons the ingestor depends on
	// (document engine, relational handle, task broker, kvrocks). It is
	// injected at construction (NewIngestor) rather than read from the
	// package globals (arch_test.go guards that rule). A nil bundle is
	// normalized to an empty Deps; a nil sub-value disables the matching
	// capability (e.g. a nil DB skips startup task scheduling).
	deps *ingestion.Deps

	// progressAttemptStarter opens the KV progress window for a claimed task.
	// Production uses the store backed by deps.KV; tests inject an observer to
	// verify that each delivery opens a fresh attempt and propagates its token.
	progressAttemptStarter progressBeginner
}

type worker struct {
	id    int32
	inbox chan common.TaskHandle
}

type activeLease struct {
	abandoned atomic.Bool
}

type pendingDocumentCompileEvent struct {
	tenantID  string
	variants  []string
	taskTypes []string
}

// NewIngestor constructs the ingestion consumer. db, mq, and kv are the
// process-wide relational handle, message-queue engine, and kvrocks client;
// they are resolved once at the server assembly point and injected here rather
// than read from the package globals (arch_test.go guards that rule).
func NewIngestor(name string, maxConcurrency int32, tier common.Tier, deps *ingestion.Deps) *Ingestor {
	if maxConcurrency <= 0 {
		maxConcurrency = int32(runtime.NumCPU())
	}
	if deps == nil {
		deps = &ingestion.Deps{}
	}
	if tier == "" {
		tier = common.TierDefault
	}
	ctx, cancel := context.WithCancel(context.Background())
	// Carry process-level ingest identity on the ingestor's root context so that
	// every lifecycle event emitted through this ingestor (including scheduled/
	// created events raised outside a worker) attributes to this ingestor and the
	// NATS subject it consumes. The per-worker name is added per task on the
	// task context (see handleAndExecute). The EE build may layer additional,
	// per-execution identity onto the context upstream of the emit.
	ctx = observability.WithIngestIdentity(ctx, observability.IngestIdentity{
		IngestorName: name,
		NatsQueue:    common.TaskSubject,
	})
	dispatchCtx, dispatchCancel := context.WithCancel(context.Background())
	id := common.GenerateUUID()
	ingestor := &Ingestor{
		id:                       id,
		name:                     name,
		ctx:                      ctx,
		cancel:                   cancel,
		dispatchCtx:              dispatchCtx,
		dispatchCancel:           dispatchCancel,
		maxConcurrency:           maxConcurrency,
		version:                  "1.0.0",
		ingestorTier:             tier,
		currentTasks:             make(map[string]struct{}),
		pendingCompileEvents:     make(map[string]pendingDocumentCompileEvent),
		activeLeases:             make(map[*Heartbeat]*activeLease),
		workerQueue:              make(chan *worker, common.MaxIngestorWorkers),
		ShutdownCh:               make(chan struct{}, 1),
		ingestionTaskSvc:         servicepkg.NewIngestionTaskService(),
		docState:                 newDocStateUpdater(deps.DB, deps.Engine),
		heartbeatInterval:        defaultHeartbeatInterval,
		memoryReconcileInterval:  defaultMemoryTaskReconcileInterval,
		memoryReconcileBatchSize: defaultMemoryTaskReconcileBatchSize,
		deps:                     deps,
	}
	ingestor.runDocumentTask = ingestor.defaultRunDocumentTask
	ingestor.runMemoryTask = ingestor.defaultRunMemoryTask
	ingestor.reconcileMemoryTasks = ingestor.defaultReconcileMemoryTasks
	ingestor.cancelCheck = ingestor.defaultCancelCheck
	ingestor.kcConcurrency = maxConcurrency // parallel dataset-level compile workers default to the task width
	return ingestor
}

// ingestionDB is the relational handle injected at assembly time. The history
// writers on the task path use it; nil means this ingestor has no database and
// the history is not recorded.
func (e *Ingestor) ingestionDB() *gorm.DB {
	if e == nil || e.deps == nil {
		return nil
	}
	return e.deps.DB
}

func (e *Ingestor) ID() string {
	return e.id
}

// consumeErrorBackoff paces failed Pull requests so a persistent MQ failure
// does not pin a CPU. The backoff is cancellable and does not block another
// idle worker from making its own Pull request.
const consumeErrorBackoff = 1 * time.Second

const (
	defaultMemoryTaskReconcileInterval  = 10 * time.Second
	defaultMemoryTaskReconcileBatchSize = 100
	// consolidationReconcileEvery is how often the memory reconcile loop also
	// looks for consolidation states that never got a durable task. A lost
	// wake-up is rare, so the cadence is slow enough to stay a rounding error on
	// the task reconcile it rides along with.
	consolidationReconcileEvery = 5 * time.Minute
)

const (
	// defaultTaskReconcileInterval paces the stranded-SCHEDULED sweep. It is
	// cheap: one indexed query and, normally, no republish.
	defaultTaskReconcileInterval = 30 * time.Second
	// defaultStaleTaskAge is how long a SCHEDULED row must sit untouched before
	// it counts as stranded. It exceeds the broker's 60s AckWait so a task
	// mid-delivery is never touched, gives two ack cycles of margin for clock
	// skew in update_time, and stays well below the roughly 14 minutes
	// MaxDeliver takes to exhaust a message.
	defaultStaleTaskAge = 2 * time.Minute
	// defaultTaskReconcileBatchSize bounds one sweep so a large outage cannot
	// produce an unbounded republish burst.
	defaultTaskReconcileBatchSize = 100
)

func (e *Ingestor) Start() error {
	common.Info(fmt.Sprintf("Ingestor %s initialized", e.id))
	e.startOnce.Do(func() {
		e.startErr = e.start()
	})
	return e.startErr
}

// start runs the full startup sequence. It is invoked at most once (guarded by
// startOnce in Start) so repeated Start calls cannot launch duplicate worker
// pools, compile consumers, or consume loops, and the first initialization
// error is retained and returned to every later caller.
func (e *Ingestor) start() error {
	msgQueueEngine := e.deps.MQ
	if msgQueueEngine == nil {
		return fmt.Errorf("message queue engine not initialized; run engine.InitMessageQueue first")
	}
	if err := msgQueueEngine.InitConsumer(common.TaskSubject); err != nil {
		return err
	}
	if e.deps.DB != nil {
		if err := e.ingestionTaskSvc.ScheduleCreatedTasks(e.ctx); err != nil {
			common.Warn(fmt.Sprintf("schedule CREATED ingestion tasks at startup: %v", err))
		}
		// A task left in STOPPING has no worker to write the terminal state
		// after a restart; finalize it here so it cannot remain a permanent
		// active state with the document progress bar stuck.
		if err := e.recoverStoppingTasks(e.ctx); err != nil {
			common.Warn(fmt.Sprintf("recover STOPPING ingestion tasks at startup: %v", err))
		}
	}

	// Start the task workers, memory reconciler, and dataset compile consumer as
	// owned goroutines joined by Stop. Start follows
	// the standard lifecycle contract: it returns immediately after kicking
	// these off rather than blocking on the consume loop itself.
	e.startWorkerPool()
	e.startWorkerScaling()
	e.startMemoryTaskReconciler()
	e.startTaskReconciler()
	e.startEvaluationTaskReconciler()
	e.startDatasetKnowledgeCompile()

	// Run the main tasks.RAGFLOW dispatcher off the caller's goroutine so Start
	// returns promptly. Stop joins it before cancelling task execution.
	e.dispatcherWg.Add(1)
	go e.consumeLoop()

	return nil
}

// startMemoryTaskReconciler starts the owned loop that recovers durable memory
// tasks whose initial wake-up was lost or whose retry became due.
func (e *Ingestor) startMemoryTaskReconciler() {
	if e.memorySvc == nil || e.deps.DB == nil || e.reconcileMemoryTasks == nil {
		return
	}
	e.memoryReconcileWg.Add(1)
	go e.memoryTaskReconcileLoop()
}

// memoryTaskReconcileLoop performs one startup pass and then polls until the
// ingestor execution context is canceled.
func (e *Ingestor) memoryTaskReconcileLoop() {
	defer e.memoryReconcileWg.Done()
	reconcile := func() {
		if err := e.reconcileMemoryTasks(e.ctx); err != nil && !errors.Is(err, context.Canceled) {
			common.Warn(fmt.Sprintf("reconcile durable memory tasks: %v", err))
		}
	}

	reconcile()
	interval := e.memoryReconcileInterval
	if interval <= 0 {
		interval = defaultMemoryTaskReconcileInterval
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-e.ctx.Done():
			return
		case <-ticker.C:
			reconcile()
		}
	}
}

// startTaskReconciler starts the owned loop that republishes SCHEDULED tasks
// whose broker message no longer exists.
func (e *Ingestor) startTaskReconciler() {
	if e.deps == nil || e.deps.DB == nil || e.deps.MQ == nil || e.ingestionTaskSvc == nil {
		return
	}
	e.taskReconcileWg.Add(1)
	go e.taskReconcileLoop()
}

// taskReconcileLoop polls until the ingestor execution context is canceled.
// There is no startup pass: a republish before the consumer's first pull would
// race the messages already in the stream, and the idle gate would decline it
// anyway.
func (e *Ingestor) taskReconcileLoop() {
	defer e.taskReconcileWg.Done()
	interval := e.taskReconcileInterval
	if interval <= 0 {
		interval = defaultTaskReconcileInterval
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-e.ctx.Done():
			return
		case <-ticker.C:
			if err := e.reconcileStaleTasks(e.ctx); err != nil && !errors.Is(err, context.Canceled) {
				common.Warn(fmt.Sprintf("reconcile stranded SCHEDULED tasks: %v", err))
			}
			chunkversion.RetryImageCleanup(e.ctx, e.deps.Engine, e.deps.KV)
		}
	}
}

// reconcileStaleTasks republishes SCHEDULED rows whose message is gone.
//
// It runs only while the broker is idle. A SCHEDULED row that is still waiting
// in a backlog is legitimate, and republishing it would let a second ingestor
// execute the same document, because the claim guard is per process and
// TransitionTaskToRunning treats an already-RUNNING task as its own success.
func (e *Ingestor) reconcileStaleTasks(ctx context.Context) error {
	idle, err := e.brokerIdle()
	if err != nil {
		return err
	}
	if !idle {
		return nil
	}

	staleAge := e.taskStaleAge
	if staleAge <= 0 {
		staleAge = defaultStaleTaskAge
	}
	batchSize := e.taskReconcileBatchSize
	if batchSize <= 0 {
		batchSize = defaultTaskReconcileBatchSize
	}
	beforeMillis := time.Now().Add(-staleAge).UnixMilli()
	_, err = e.ingestionTaskSvc.RepublishStaleScheduledTasks(ctx, beforeMillis, batchSize, nil)
	return err
}

// brokerIdle reports whether the broker holds no undelivered and no
// unacknowledged task messages.
//
// waiting_count is deliberately ignored: an idle dispatcher keeps a pull
// outstanding, so it stays above zero even when the queue is empty, and gating
// on it would mean the recovery never fires. A stat the broker cannot report is
// treated as busy, so an unanswerable broker never triggers a republish.
func (e *Ingestor) brokerIdle() (bool, error) {
	stats, err := e.deps.MQ.ShowMessageQueue()
	if err != nil {
		return false, err
	}
	consumers, err := strconv.Atoi(stats["consumer_count"])
	if err != nil || consumers == 0 {
		return false, nil
	}
	pending, err := strconv.Atoi(stats["pending_count"])
	if err != nil {
		return false, nil
	}
	ackPending, err := strconv.Atoi(stats["ack_pending_count"])
	if err != nil {
		return false, nil
	}
	return pending == 0 && ackPending == 0, nil
}

// defaultReconcileMemoryTasks publishes one bounded batch of due wake-ups. On a
// slower cadence it also recovers consolidation states that never got a task:
// ReconcileMemoryTasks only republishes tasks that already exist, so a memory
// whose state row says pending but which has no task would otherwise wait for the
// next extraction to notice it.
func (e *Ingestor) defaultReconcileMemoryTasks(ctx context.Context) error {
	batchSize := e.memoryReconcileBatchSize
	if batchSize <= 0 {
		batchSize = defaultMemoryTaskReconcileBatchSize
	}
	err := e.memorySvc.ReconcileMemoryTasks(ctx, batchSize)

	now := time.Now()
	if !e.lastConsolidationReconcile.IsZero() && now.Sub(e.lastConsolidationReconcile) < consolidationReconcileEvery {
		return err
	}
	e.lastConsolidationReconcile = now
	if consolidateErr := e.memorySvc.ReconcileMemoryConsolidations(ctx, batchSize); consolidateErr != nil {
		err = errors.Join(err, consolidateErr)
	}
	return err
}

// tierPuller is implemented by message-queue engines that can drain only the
// lanes an ingestor tier is allowed to consume. The base MessageQueue interface
// does not require it, so engines without tier support (including the
// dispatcher test fake) keep using the legacy whole-queue PullMessage.
type tierPuller interface {
	PullMessageForTier(ctx context.Context, tier common.Tier) (common.TaskHandle, error)
}

// consumeLoop is the worker dispatcher for the tiered task lanes. It waits for
// an available worker before synchronously pulling one task, preventing prefetch
// and limiting this ingestor to one outstanding broker request. Priority
// (high -> medium -> low) is enforced by the engine's tier-restricted pull,
// which drains only the lanes this ingestor's tier allows.
func (e *Ingestor) consumeLoop() {
	defer e.dispatcherWg.Done()
	for {
		var w *worker
		select {
		case <-e.dispatchCtx.Done():
			return
		case w = <-e.workerQueue:
		}
		if e.dispatchCtx.Err() != nil {
			e.returnWorker(w)
			return
		}
		if e.retireIdleWorker(w) {
			continue
		}

		pullStart := time.Now()
		pullCtx, cancel := context.WithTimeout(e.dispatchCtx, taskPullRequestTimeout)
		handle, err := e.pullOneTask(pullCtx)
		cancel()
		if err != nil {
			e.returnWorker(w)
			e.logPullError(err)
			if !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
				e.waitAfterPullError()
			}
			continue
		}
		if handle == nil {
			e.returnWorker(w)
			continue
		}

		recvTime := time.Now()
		latency := time.Since(pullStart)
		common.Debug(fmt.Sprintf("Pull delivered handle in %v", latency),
			zap.Duration("pull_first_handle_latency", latency),
		)
		select {
		case w.inbox <- handle:
			handoffDuration := time.Since(recvTime)
			common.Debug(fmt.Sprintf("Handed off handle to worker %d in %v", w.id, handoffDuration),
				zap.Int32("worker_id", w.id),
				zap.Duration("handoff_duration", handoffDuration),
			)
		case <-e.dispatchCtx.Done():
			if err = handle.Nack(); err != nil {
				common.Error("nack task after shutdown interrupted handoff", err)
			}
			return
		}
	}
}

func (e *Ingestor) logPullError(err error) {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return
	}
	common.Error("error pulling task message", err)
}

func (e *Ingestor) waitAfterPullError() {
	select {
	case <-time.After(consumeErrorBackoff):
	case <-e.dispatchCtx.Done():
	}
}

func (e *Ingestor) returnWorker(w *worker) {
	select {
	case e.workerQueue <- w:
	case <-e.dispatchCtx.Done():
	}
}

// pullOneTask pulls a single task for this ingestor's tier. If the message-queue
// engine supports tier-restricted pulls it consumes only the lanes this ingestor
// tier allows (in priority order); otherwise it falls back to the legacy
// whole-queue PullMessage so engines without the capability behave as before.
func (e *Ingestor) pullOneTask(ctx context.Context) (common.TaskHandle, error) {
	if tp, ok := e.deps.MQ.(tierPuller); ok {
		return tp.PullMessageForTier(ctx, e.ingestorTier)
	}
	return e.deps.MQ.PullMessage(ctx)
}

// SetMemoryMessageService installs the memory-extraction service used by
// TaskKindMemory tasks that share the worker pool. Call it before Start; a nil
// value disables memory extraction (received memory tasks are ack-skipped).
func (e *Ingestor) SetMemoryMessageService(memorySvc *servicepkg.MemoryMessageService) {
	e.memorySvc = memorySvc
}

// SetKnowledgeCompileModelConfig supplies the default LLM/embedding model ids
// used by the dataset-level compile consumer's deduper. Call it before Start.
func (e *Ingestor) SetKnowledgeCompileModelConfig(llmID, embedding string) {
	e.kcLLMID = llmID
	e.kcEmbedding = embedding
}

// startDatasetKnowledgeCompile provisions the dataset-level compile scheduling
// store (MySQL scheduling tables + NATS notify subject), builds the
// Consumer, and starts the owned compile-worker pool. The consumer is driven by
// the ingestor's own goroutine set — kcConcurrency compileLoop workers, each
// running the Consumer's Run loop — so its lifecycle shares the ingestor's. Best-effort: any provisioning failure
// is logged and the pipeline continues to write available_int=0 compiled
// chunks; they just won't be merged until a scheduler is available.
func (e *Ingestor) startDatasetKnowledgeCompile() {
	mq := e.deps.MQ
	if mq == nil {
		common.Warn("message queue not initialized; dataset-level compile consumer disabled")
		return
	}
	knowledge_compile.SetModelConfig(e.kcLLMID, e.kcEmbedding)
	if err := knowledge_compile.Provision(e.ctx, mq, e.deps.DB); err != nil {
		common.Warn(fmt.Sprintf("dataset-level compile consumer unavailable; compiled chunks will not be merged: %v", err))
		return
	}
	e.knowledgeCompile = e.newKnowledgeCompileConsumer()
	n := e.kcConcurrency
	if n <= 0 {
		n = int32(runtime.NumCPU())
	}
	// kcConcurrency owned workers, each running its own Run loop. Concurrency is
	// bounded by the goroutine count itself (no extra semaphore). Different
	// datasets compile in parallel while the same dataset is serialized by its
	// MySQL claim row — preserving the invariant that merged dedup stays
	// O(unique pairs) instead of O(N).
	for i := int32(0); i < n; i++ {
		e.compileWg.Add(1)
		go e.compileLoop(i)
	}
}

// newKnowledgeCompileConsumer builds the dataset-level knowledge-compile
// consumer with its storage dependencies injected from the ingestor's Deps
// bundle. The consumer fails fast on storage access when WithStorage is omitted
// (see knowledge_compile.NewConsumer), so the doc engine + db MUST be threaded
// through here — never construct it with a bare NewConsumer in production. The
// assembly point can assert c.IsStorageConfigured() before relying on merges.
func (e *Ingestor) newKnowledgeCompileConsumer() *knowledge_compile.Consumer {
	return knowledge_compile.NewConsumer(
		knowledge_compile.DefaultClaimer(),
		knowledge_compile.WithStorage(e.deps.Engine, e.deps.DB),
	)
}

// compileLoop is one of the owned dataset-level compile workers. It runs the
// Consumer's Run loop (poll scheduling rows + NATS notify → claim closed batch
// → merge → ack). kcConcurrency such goroutines run in parallel, so different
// datasets compile concurrently while the same dataset is serialized by its
// claim row. All are joined in Stop via compileWg.
func (e *Ingestor) compileLoop(id int32) {
	defer e.compileWg.Done()
	if e.knowledgeCompile != nil {
		e.knowledgeCompile.Run(e.ctx)
	}
}

// handleAndExecute owns one handle from its hand-off to final settlement. It
// runs only in the worker that received the handle through its private inbox.
func (e *Ingestor) handleAndExecute(w *worker, handle common.TaskHandle) {
	startTime := time.Now()
	taskRootCtx := observability.WithNatsQueue(e.ctx, handle.Subject())
	taskMessage := handle.GetMessage()
	common.Info(fmt.Sprintf("Received task id: %s, type: %s", taskMessage.TaskID, taskMessage.TaskType),
		zap.String("task_id", taskMessage.TaskID),
		zap.String("task_type", taskMessage.TaskType),
	)
	defer func() {
		settlementDuration := time.Since(startTime)
		common.Debug(fmt.Sprintf("Task %s settlement finished in %v", taskMessage.TaskID, settlementDuration),
			zap.String("task_id", taskMessage.TaskID),
			zap.Duration("settlement_duration", settlementDuration),
		)
	}()

	hb := NewHeartbeat(taskMessage.TaskID, handle, e.heartbeatInterval).
		WithContext(context.Background())
	hb.Start()
	e.registerLease(hb)
	defer e.unregisterLease(hb)

	// Memory-extraction tasks share the tasks.RAGFLOW consumer and the worker
	// pool with ingestion tasks. They do NOT use the ingestion state machine.
	if taskMessage.TaskType == common.TaskTypeMemory {
		if e.memorySvc == nil {
			common.Warn(fmt.Sprintf("memory task %s received but memory extractor is disabled, ack", taskMessage.TaskID))
			e.ackHandle(hb, handle, taskMessage.TaskID)
			return
		}
		if taskMessage.TaskID == "" {
			common.Warn("memory task with empty task id received, ack")
			e.ackHandle(hb, handle, taskMessage.TaskID)
			return
		}
		taskCtx := taskpkg.NewMemoryTaskContextForScheduling(taskRootCtx, taskMessage.TaskID, handle)
		e.executeMemoryTaskWithHeartbeat(taskRootCtx, taskCtx, hb)
		return
	}

	if e.handleEvaluationTask(handle, hb) {
		return
	}
	if e.handleReembeddingTask(taskRootCtx, handle, hb) {
		return
	}

	if taskMessage.TaskType != common.TaskTypeIngestionTask {
		common.Info(fmt.Sprintf("task %s is not an ingestion task", taskMessage.TaskID))
		e.ackHandle(hb, handle, taskMessage.TaskID)
		return
	}

	task, err := e.ingestionTaskSvc.TransitionTaskToRunning(taskRootCtx, taskMessage.TaskID)
	if err != nil {
		if errors.Is(err, common.ErrTaskNotFound) {
			common.Warn(fmt.Sprintf("task %s not found, skipping", taskMessage.TaskID))
			e.ackHandle(hb, handle, taskMessage.TaskID)
			return
		}
		common.Error(fmt.Sprintf("error setting task %s to running", taskMessage.TaskID), err)
		e.nackHandle(hb, handle, taskMessage.TaskID)
		return
	}
	if task == nil {
		common.Info(fmt.Sprintf("task %s is already removed", taskMessage.TaskID))
		e.ackHandle(hb, handle, taskMessage.TaskID)
		return
	}

	// Carries the worker's attempt identity for RUNNING executions; other
	// branches settle the message without starting a progress window.
	runCtx := taskRootCtx
	switch task.Status {
	case common.COMPLETED, common.STOPPED, common.FAILED:
		common.Info(fmt.Sprintf("task %s is already %s", taskMessage.TaskID, task.Status))
		// The delivery that wrote this status may have died before closing the
		// run row (its worker stopped while the database refused the write,
		// which is why the message came back). Every later attempt stops here,
		// so this is the last chance to close that row: an open row would
		// otherwise keep the run listed as running forever. Both writes are
		// idempotent - a settled run costs one no-op update and no second
		// terminal event - so repeating them on a healthy run changes nothing.
		if !e.recordTerminalPipelineLog(taskRootCtx, task, ledgerStatusOfSettledTask(task.Status),
			fmt.Sprintf("Task was already %s when the delivery was redelivered.", task.Status)) {
			e.nackHandle(hb, handle, taskMessage.TaskID)
			return
		}
		// The delivery that wrote this status may also have died before it
		// cleared the document gauge, and every later attempt stops here, so
		// this is the last chance to clear it.
		e.retryGaugeReset(taskRootCtx, handle, task, func() bool { return e.settleGaugeOfSettledTask(task) })
		// Same reasoning for the progress snapshot: a run left RUNNING keeps
		// the document listed as executing until the key expires.
		e.settleProgressOfSettledTask(taskRootCtx, task, ledgerStatusOfSettledTask(task.Status))
		e.ackHandle(hb, handle, taskMessage.TaskID)
		return
	case common.RUNNING:
		validatedTask, validateErr := e.ingestionTaskSvc.ReloadAndValidateRunIdentity(taskRootCtx, task.ID)
		if validateErr != nil {
			var identityErr *servicepkg.InvalidRunIdentityError
			if errors.As(validateErr, &identityErr) {
				common.Error(fmt.Sprintf("task %s has permanent run identity error: %s", task.ID, identityErr.Reason), validateErr)
				reason := fmt.Sprintf("Task rejected: invalid run identity (%s).", identityErr.Reason)
				if written, changed := e.markFailed(taskRootCtx, task.ID, task.RunID(), reason); written {
					if changed {
						// A concurrent settle (STOPPED/COMPLETED/FAILED) already
						// logged its own terminal outcome; do not overwrite it.
						e.recordTerminalPipelineLog(taskRootCtx, task, string(entity.TaskStatusFail), reason)
					}
					e.ackHandle(hb, handle, taskMessage.TaskID)
				} else {
					e.nackHandle(hb, handle, taskMessage.TaskID)
				}
				return
			}
			common.Error(fmt.Sprintf("validate run identity for task %s", task.ID), validateErr)
			e.nackHandle(hb, handle, taskMessage.TaskID)
			return
		}
		task = validatedTask
		if task.Status != common.RUNNING {
			if task.Status == common.STOPPING {
				// The owning worker must observe STOPPING and settle cancellation.
				e.nackHandle(hb, handle, taskMessage.TaskID)
				return
			} else if !common.IsTerminalTaskStatus(task.Status) {
				e.nackHandle(hb, handle, taskMessage.TaskID)
				return
			}
			e.ackHandle(hb, handle, taskMessage.TaskID)
			return
		}
		if !e.claimTask(task.ID) {
			common.Warn(fmt.Sprintf("task %s redelivered while worker still processing, renew lease (task_id=%s doc_id=%s kb_id=%s)",
				taskMessage.TaskID, task.ID, task.DocumentID, task.DatasetID))
			e.renewDuplicateHandle(hb, handle, taskMessage.TaskID)
			return
		}
		// Claim the task before applying document/log side effects. A duplicate
		// delivery must only renew its broker lease; resetting the document here
		// would race the owning worker and erase its in-flight progress.
		//
		// The running lifecycle event emitted by PrepareValidatedRun must name
		// the worker that claimed this task, so we carry the per-task worker
		// identity on the context here (before the call) rather than only on the
		// task-scheduling context used for terminal events below.
		runCtx = ingestprogress.WithAttempt(taskRootCtx, uuid.NewString())
		if w != nil {
			runCtx = observability.WithWorkerName(runCtx, fmt.Sprintf("worker-%d", w.id))
		}
		e.ingestionTaskSvc.PrepareValidatedRun(runCtx, task)
		// Open a fresh progress window only after the claim succeeded and the
		// document was reset; every later write is fenced by this attempt.
		starter := e.progressAttemptStarter
		if starter == nil && e.deps != nil && e.deps.KV != nil {
			starter = ingestprogress.New(e.deps.KV)
		}
		if starter != nil {
			e.beginProgressAttempt(runCtx, task, starter)
		}
	default:
		common.Warn(fmt.Sprintf("task %s in unexpected status %s, ack-skip", taskMessage.TaskID, task.Status))
		e.ackHandle(hb, handle, taskMessage.TaskID)
		return
	}

	taskCtx := taskpkg.NewTaskContextForScheduling(runCtx, task)
	taskCtx.Handle = handle
	// Attribute the run to the user who created the task: the pipeline's model
	// resolutions and usage records (embedder, knowledge compiler) run on this
	// context, and without an authenticated user their usage rows carry an
	// empty user_id and user_email. WithIdentity keeps the tenant already on
	// the context (pipeline components re-scope it per dataset downstream).
	if task.UserID != "" {
		taskCtx.Ctx = permission.WithIdentity(taskCtx.Ctx, task.UserID, permission.TenantIDFromContext(taskCtx.Ctx))
	}
	// The ingestor name and NATS subject already ride on the root context
	// (set in NewIngestor); here we add the worker that claimed this task so the
	// emitted lifecycle event names it. An absent worker (e.g. test callers that
	// pass nil) simply yields an empty field.
	if w != nil {
		taskCtx.Ctx = observability.WithWorkerName(taskCtx.Ctx, fmt.Sprintf("worker-%d", w.id))
	}
	e.executeTaskWithHeartbeat(taskRootCtx, taskCtx, hb)
}

func (e *Ingestor) ackHandle(hb *Heartbeat, handle common.TaskHandle, taskID string) {
	hb.Stop()
	if e.leaseAbandoned(hb) {
		// Shutdown abandoned the lease — redeliver instead of acking a task
		// whose work may have been interrupted.
		if err := handle.Nack(); err != nil {
			common.Error(fmt.Sprintf("nack task %s after lease abandonment", taskID), err)
		}
		return
	}
	if err := handle.Ack(); err != nil {
		common.Error(fmt.Sprintf("ack task %s", taskID), err)
	}
}

func (e *Ingestor) nackHandle(hb *Heartbeat, handle common.TaskHandle, taskID string) {
	hb.Stop()
	// Nack even when the lease was abandoned at shutdown so the message
	// returns to the broker promptly rather than waiting out AckWait.
	if err := handle.Nack(); err != nil {
		common.Error(fmt.Sprintf("nack task %s", taskID), err)
	}
}

func (e *Ingestor) renewDuplicateHandle(hb *Heartbeat, handle common.TaskHandle, taskID string) {
	hb.Stop()
	if e.leaseAbandoned(hb) {
		// An abandoned lease must not be renewed — redeliver it instead.
		if err := handle.Nack(); err != nil {
			common.Error(fmt.Sprintf("nack task %s after lease abandonment", taskID), err)
		}
		return
	}
	if err := handle.InProgress(); err != nil {
		common.Error(fmt.Sprintf("renew redelivered task %s", taskID), err)
	}
}

func (e *Ingestor) registerLease(hb *Heartbeat) {
	lease := &activeLease{}
	e.leasesMu.Lock()
	stop := e.stopLeases.Load()
	if stop {
		lease.abandoned.Store(true)
	}
	e.activeLeases[hb] = lease
	e.leasesMu.Unlock()
	if stop {
		hb.Stop()
	}
}

func (e *Ingestor) unregisterLease(hb *Heartbeat) {
	e.leasesMu.Lock()
	delete(e.activeLeases, hb)
	e.leasesMu.Unlock()
}

func (e *Ingestor) leaseAbandoned(hb *Heartbeat) bool {
	e.leasesMu.Lock()
	lease := e.activeLeases[hb]
	e.leasesMu.Unlock()
	return lease != nil && lease.abandoned.Load()
}

func (e *Ingestor) stopActiveLeases() {
	e.leasesMu.Lock()
	e.stopLeases.Store(true)
	leases := make([]*Heartbeat, 0, len(e.activeLeases))
	for heartbeat, lease := range e.activeLeases {
		lease.abandoned.Store(true)
		leases = append(leases, heartbeat)
	}
	e.leasesMu.Unlock()

	for _, lease := range leases {
		lease.Stop()
	}
}

func (e *Ingestor) startWorkerPool() {
	e.workerOnce.Do(func() {
		for i := int32(0); i < e.maxConcurrency; i++ {
			e.workerWg.Add(1)
			w := &worker{id: i, inbox: make(chan common.TaskHandle)}
			go e.workerLoop(w)
		}
		common.Info(fmt.Sprintf("Worker pool started with %d workers", e.maxConcurrency))
	})
}

func (e *Ingestor) workerLoop(w *worker) {
	defer e.workerWg.Done()
	defer e.activeWorkers.Add(-1)
	defer e.onWorkerExit(w)
	e.activeWorkers.Add(1)
	common.Info(fmt.Sprintf("Worker %d started", w.id))
	for {
		select {
		case e.workerQueue <- w:
		case <-e.dispatchCtx.Done():
			return
		}

		select {
		case handle := <-w.inbox:
			if handle == nil {
				return
			}
			e.handleAndExecute(w, handle)
			if e.shouldRetireWorker(w) {
				return
			}
		case <-e.dispatchCtx.Done():
			return
		}
	}
}

func (e *Ingestor) executeMemoryTask(ctx context.Context, taskCtx *taskpkg.TaskContext) {
	hb := NewHeartbeat(taskCtx.ID(), taskCtx.Handle, e.heartbeatInterval).WithContext(ctx)
	hb.Start()
	e.executeMemoryTaskWithHeartbeat(ctx, taskCtx, hb)
}

// executeMemoryTaskWithHeartbeat settles a memory handle with the heartbeat
// that the receiving worker started before admission.
func (e *Ingestor) executeMemoryTaskWithHeartbeat(ctx context.Context, taskCtx *taskpkg.TaskContext, hb *Heartbeat) {
	taskID := taskCtx.ID()

	settleAck := false
	defer func() {
		hb.Stop()
		if r := recover(); r != nil {
			common.Error(fmt.Sprintf("memory task %s panicked: %v", taskID, r), fmt.Errorf("%v", r))
		}
		if taskCtx.Handle == nil || e.leaseAbandoned(hb) {
			return
		}
		if settleAck {
			if err := taskCtx.Handle.Ack(); err != nil {
				common.Error(fmt.Sprintf("ack memory task %s", taskID), err)
			}
		}
	}()

	common.Info(fmt.Sprintf("Starting memory task %s", taskID))
	if taskCtx.Handle == nil {
		common.Warn("memory task handle is nil, skip")
		return
	}
	if e.memorySvc == nil {
		common.Warn(fmt.Sprintf("memory task %s: memory extractor disabled, ack", taskID))
		settleAck = true
		return
	}
	leaseOwner := fmt.Sprintf("%s:%s", e.id, common.GenerateUUID())
	disposition, err := e.runMemoryTask(ctx, taskID, leaseOwner)
	if err != nil {
		common.Error(fmt.Sprintf("memory task %s execution failed", taskID), err)
	}
	if disposition == servicepkg.MemoryTaskAcknowledge {
		settleAck = true
		common.Info(fmt.Sprintf("Memory task %s delivery acknowledged", taskID))
		return
	}
	common.Warn(fmt.Sprintf("memory task %s delivery left unsettled for durable recovery", taskID))
}

// defaultRunMemoryTask is the production memory-task runner. It is held behind
// the runMemoryTask field so tests can substitute a panicking/failing runner
// without a live DB or real MemoryMessageService.
func (e *Ingestor) defaultRunMemoryTask(ctx context.Context, taskID, leaseOwner string) (servicepkg.MemoryTaskDisposition, error) {
	return e.memorySvc.HandleSaveToMemoryTask(ctx, taskID, leaseOwner)
}

func (e *Ingestor) executeTask(ctx context.Context, taskCtx *taskpkg.TaskContext) {
	hb := NewHeartbeat(taskCtx.ID(), taskCtx.Handle, e.heartbeatInterval).WithContext(taskCtx.Ctx)
	hb.Start()
	e.executeTaskWithHeartbeat(ctx, taskCtx, hb)
}

// executeTaskWithHeartbeat executes one document task using the lease already
// started by the worker that owns its Handle.
func (e *Ingestor) executeTaskWithHeartbeat(ctx context.Context, taskCtx *taskpkg.TaskContext, hb *Heartbeat) {
	task := taskCtx.IngestionTask
	common.Info(fmt.Sprintf("Starting task %s", task.ID))

	// Release the claim when executeTask returns so that a future
	// redelivery (after restart) can re-claim the task.
	defer e.releaseTask(task.ID)

	// Derive a per-task cancelable context so that an external cancel
	// signal (the task's STOPPING status) can stop only this task without
	// affecting the whole Ingestor.
	perTaskCtx, perTaskCancel := context.WithCancel(taskCtx.Ctx)
	taskCtx.Ctx = perTaskCtx
	cancelDone := make(chan struct{})
	pollExited := make(chan struct{})
	go func() {
		defer close(pollExited)
		e.pollCancel(task.ID, perTaskCancel, cancelDone)
	}()
	defer func() {
		close(cancelDone)
		<-pollExited
		perTaskCancel()
	}()

	// Synchronous check: if a stop was accepted between MQ delivery and
	// worker claim, stop before the pipeline even starts.
	if e.cancelCheck(ctx, task.ID) {
		common.Info(fmt.Sprintf("Task %s cancel detected before pipeline start, cancelling", task.ID))
		perTaskCancel()
	}

	e.settleMessage(ctx, taskCtx, hb, func(ctx context.Context) taskOutcome {
		return e.runTask(ctx, task)
	})
}

// stopOutcome is what a stop attempt achieved. The three "nothing written"
// answers are not interchangeable: two of them settle the delivery, and only
// stopWritten means this caller may record a cancellation for its run.
type stopOutcome int

const (
	// stopNotWritten means the write failed and nothing was settled: retry.
	stopNotWritten stopOutcome = iota
	// stopWritten means this caller moved the task to STOPPED, so it owns the
	// run's cancellation entry.
	stopWritten
	// stopAlreadyTerminal means the task had already reached a terminal state.
	// Nothing was written and nothing is owed: settle the delivery, but leave
	// the run's recorded outcome alone.
	stopAlreadyTerminal
	// stopRebound means the fence rejected the write because the task now
	// belongs to a replacement run. Settle the delivery and leave that run
	// alone.
	stopRebound
)

// settled reports whether the delivery can be acknowledged without a retry.
func (o stopOutcome) settled() bool { return o != stopNotWritten }

// markStopped transitions the task to STOPPED (terminal). It first calls
// RequestStopForRun to handle RUNNING → STOPPING, then MarkStopped for the
// final STOPPING → STOPPED transition.
// The caller's context is detached before touching the DB: markStopped runs
// on failure/cancel/shutdown paths whose context is typically already
// cancelled, and a contaminated context would make the terminal write fail
// exactly when it matters most.
// The outcome separates "this caller stopped the run" from "the run was
// already settled": only the former may write a cancellation entry, otherwise a
// stale worker would overwrite an outcome that already happened.
func (e *Ingestor) markStopped(ctx context.Context, taskID, runID string) stopOutcome {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	// The task may have been reopened for a replacement run since this worker
	// claimed it. The stop is fenced to runID inside the database write rather
	// than by a read here: a read would only move the window, leaving
	// RequestStopForRun free to move a replacement run to STOPPING — the
	// cancel signal its worker polls — before the fenced MarkStopped could
	// report the change.
	if _, err := e.ingestionTaskSvc.RequestStopForRun(ctx, taskID, runID); err != nil {
		var bindingErr *servicepkg.RunBindingChangedError
		if errors.As(err, &bindingErr) {
			common.Info(fmt.Sprintf("Task %s was rebound to run %s; leaving the replacement run alone", taskID, bindingErr.ActualRun))
			return stopRebound
		}
		common.Error(fmt.Sprintf("markStopped: RequestStop task %s: %v", taskID, err), err)
		return stopNotWritten
	}
	changed, err := e.ingestionTaskSvc.MarkStopped(ctx, taskID, runID)
	if err != nil {
		var bindingErr *servicepkg.RunBindingChangedError
		if errors.As(err, &bindingErr) {
			// The replacement run's stop is not this worker's to write.
			common.Info(fmt.Sprintf("Task %s was rebound to run %s; leaving the replacement run alone", taskID, bindingErr.ActualRun))
			return stopRebound
		}
		common.Error(fmt.Sprintf("markStopped: MarkStopped task %s: %v", taskID, err), err)
		return stopNotWritten
	}
	if !changed {
		common.Info(fmt.Sprintf("Task %s was already terminal; the stop wrote nothing", taskID))
		return stopAlreadyTerminal
	}
	return stopWritten
}

// markFailed persists FAILED status for the task and reports whether the
// terminal status was durably written, so the caller can decide Ack vs Nack.
// The caller's context is detached before touching the DB (see markStopped):
// failure paths usually carry an already-cancelled context, and losing the
// FAILED write would turn a settled task into a redelivery loop.
func (e *Ingestor) markFailed(ctx context.Context, taskID, runID, reason string, causes ...error) (written, changed bool) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	transitioned, uErr := e.ingestionTaskSvc.MarkFailed(ctx, taskID, runID, reason, causes...)
	if uErr != nil {
		var bindingErr *servicepkg.RunBindingChangedError
		if errors.As(uErr, &bindingErr) {
			// A re-parse reopened the task for a replacement run. The run this
			// worker executed is already terminal, so there is nothing left to
			// write and nothing to retry; settling the message is the whole
			// remaining job.
			common.Info(fmt.Sprintf("Task %s was rebound to run %s; leaving the replacement run alone", taskID, bindingErr.ActualRun))
			return true, false
		}
		common.Error(fmt.Sprintf("Failed to set task %s to FAILED", taskID), uErr)
		return false, false
	}
	// written=true even on the idempotent no-op: the task is terminal, so a
	// retry cannot improve on it. changed distinguishes that no-op from a
	// FAILED write performed here, and only the latter earns a failure log.
	return true, transitioned
}

// markFailedOrStopped persists FAILED, or STOPPED when a concurrent stop moved
// the task to STOPPING first. MarkFailed only accepts RUNNING, so without this a
// stop that lands after the run failed would keep the terminal-write retry loop
// running until shutdown and leave the task in STOPPING. It reports whether a
// terminal status is now persisted, whether this call wrote FAILED, and whether
// it settled the task STOPPED — the two flags tell the caller which terminal
// entry the run ledger still needs. The service returns (false, nil) when
// another worker already settled the task, and that no-op must not surface as a
// failure here.
//
// owned answers a different question: which terminal status the task carries
// for this delivery's run, when nothing was written by this call. It is
// non-empty when an earlier attempt of this same retry loop already wrote the
// terminal row (the commit landed but its response was lost), which is exactly
// the case where the document gauge and the run ledger still have to be closed.
// The value is what that confirmed status is, so the caller can settle the run
// with the status that actually landed instead of guessing. A rebound run, a
// deleted task and a run completed by someone else report "".
func (e *Ingestor) markFailedOrStopped(ctx context.Context, taskID, runID, reason string) (settled, failed, stopped bool, owned string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	changed, err := e.ingestionTaskSvc.MarkFailed(ctx, taskID, runID, reason)
	if err != nil {
		// A task deleted mid-retry has nothing left to settle. handleAndExecute
		// Acks a missing task, so report it settled; retrying would only renew
		// the delivery until the worker stops.
		if errors.Is(err, common.ErrTaskNotFound) {
			return true, false, false, ""
		}
		// A re-parse reopened the task for a replacement run while this write
		// was being retried. The failed run is already terminal (that is what
		// allowed the re-parse), so the message is settled and the replacement
		// run must not be touched.
		var bindingErr *servicepkg.RunBindingChangedError
		if errors.As(err, &bindingErr) {
			common.Info(fmt.Sprintf("Task %s was rebound to run %s; leaving the replacement run alone", taskID, bindingErr.ActualRun))
			return true, false, false, ""
		}
		if !isTerminalTransitionError(err) {
			common.Error(fmt.Sprintf("Failed to set task %s to FAILED", taskID), err)
			return false, false, false, ""
		}
		// The status moved on between the read and the CAS. Re-read it: STOPPING
		// must settle STOPPED, and an already-terminal task needs no write.
		task, getErr := e.ingestionTaskSvc.GetTask(ctx, taskID)
		if getErr != nil {
			if errors.Is(getErr, common.ErrTaskNotFound) {
				return true, false, false, ""
			}
			common.Error(fmt.Sprintf("Failed to re-read task %s after a rejected FAILED transition", taskID), getErr)
			return false, false, false, ""
		}
		if task.Status == common.STOPPING {
			switch e.markStopped(ctx, taskID, runID) {
			case stopRebound:
				// Settled, but not by this caller: the run's cancellation entry
				// belongs to whoever actually stopped it, and the document now
				// belongs to the replacement run.
				return true, false, false, ""
			case stopAlreadyTerminal:
				// The task is still bound to this run and is STOPPED, so the
				// gauge is this run's to clear even though the entry was written
				// elsewhere.
				return true, false, false, common.STOPPED
			case stopWritten:
				return true, false, true, common.STOPPED
			default:
				return false, false, false, ""
			}
		}
		switch task.Status {
		case common.FAILED, common.STOPPED:
			// An earlier attempt of this retry loop wrote the terminal row and
			// lost the response; the status is this run's, so the gauge and the
			// run ledger must still be closed, with the status that landed.
			// A status carried by another run's binding is that run's outcome:
			// this run's entry was already written when it went terminal.
			if task.RunID() != runID {
				common.Info(fmt.Sprintf("Task %s now carries run %s; leaving its outcome alone", taskID, task.RunID()))
				return true, false, false, ""
			}
			return true, false, false, task.Status
		case common.COMPLETED:
			// Someone completed the run; the success path owns the gauge.
			return true, false, false, ""
		default:
			// RUNNING again means another transition raced us; retry.
			return false, false, false, ""
		}
	}
	if changed {
		return true, true, false, common.FAILED
	}
	// MarkFailed answered its idempotent no-op: the task was already terminal
	// before this call, and that branch runs before the binding check. Whether
	// the gauge is ours to clear therefore depends on the status and the
	// binding the task actually carries - FAILED or STOPPED of this run is the
	// lost-response retry (the row landed, the response did not), which is the
	// case this reset exists for.
	status, resolved := e.gaugeOwnedStatus(ctx, taskID, runID)
	if !resolved {
		// An unreadable binding is not a confirmed nonmatch: the caller Acks
		// once this reports settled, so answering "not ours" here would settle
		// the message with the gauge still active and no later delivery to
		// clear it. Reporting unsettled keeps the retry loop going, which
		// renews the delivery between attempts.
		return false, false, false, ""
	}
	return true, false, false, status
}

// gaugeOwnedStatus reports which terminal status the task now carries for
// runID, so closing the document's gauge and the run ledger is the right
// follow-up. A task rebound to a replacement run, a run completed successfully,
// a deleted task and a status that is still active all answer "": in those
// cases the gauge is either the replacement run's live value or the success
// path's own result.
//
// A failed read is NOT a confirmed nonmatch: the caller Acks once this returns,
// and answering "" for a database error would settle the message with the gauge
// still active and no later delivery to clear it. The read is therefore retried
// on error, and an unreadable binding is reported as unresolved so the caller
// keeps the delivery instead of settling it.
func (e *Ingestor) gaugeOwnedStatus(ctx context.Context, taskID, runID string) (string, bool) {
	var task *entity.IngestionTask
	for attempt := 0; ; attempt++ {
		read, err := e.ingestionTaskSvc.GetTask(ctx, taskID)
		if err == nil {
			task = read
			break
		}
		if errors.Is(err, common.ErrTaskNotFound) {
			return "", true
		}
		if attempt >= len(gaugeOwnershipRetryDelays) {
			common.Error(fmt.Sprintf("Failed to read task %s to confirm which run settled it", taskID), err)
			return "", false
		}
		common.Warn(fmt.Sprintf("retry reading task %s to confirm which run settled it: %v", taskID, err))
		select {
		case <-ctx.Done():
			return "", false
		case <-time.After(gaugeOwnershipRetryDelays[attempt]):
		}
	}
	if task == nil {
		return "", true
	}
	if runID != "" && task.RunID() != runID {
		return "", true
	}
	if task.Status == common.FAILED || task.Status == common.STOPPED {
		return task.Status, true
	}
	return "", true
}

// gaugeOwnershipRetryDelays paces the retries of the ownership read above. The
// read runs once the terminal write is already confirmed, so the retries only
// cover a transient database error.
var gaugeOwnershipRetryDelays = []time.Duration{100 * time.Millisecond, 300 * time.Millisecond}

// taskOutcome is what runTask reports to settleMessage. A transient error
// means the work did not finish but can succeed later, so the message must be
// redelivered instead of Acked; the task stays RUNNING until then.
type taskOutcome struct {
	terminal     bool
	transientErr error
}

// transientRedeliveryDelays mirrors the ingestion consumer BackOff. A bare Nak
// is redelivered immediately (the consumer BackOff does not apply to it), so a
// paused retry has to pass the delay explicitly.
var transientRedeliveryDelays = []time.Duration{
	5 * time.Second, 15 * time.Second, 30 * time.Second, 60 * time.Second,
}

func transientRedeliveryDelay(delivered uint64) time.Duration {
	idx := 0
	if delivered > 1 {
		idx = int(delivered - 1)
	}
	if idx >= len(transientRedeliveryDelays) {
		idx = len(transientRedeliveryDelays) - 1
	}
	return transientRedeliveryDelays[idx]
}

// runTask executes the task's business logic — document pipeline and
// completion — behind the heartbeat. It reports whether the task reached a
// durably-persisted terminal status, or a transient failure that warrants a
// redelivery.
func (e *Ingestor) runTask(ctx context.Context, task *entity.IngestionTask) taskOutcome {
	// Read the claim stamp before the pipeline runs: it still belongs to this
	// run here, and the terminal resets below fence on it.
	claimAt := e.documentRunClaim(ctx, task.DocumentID)
	select {
	case <-ctx.Done():
		if e.ctx.Err() != nil || e.dispatchCtx.Err() != nil {
			common.Info(fmt.Sprintf("Task %s aborted due to ingestor shutdown, leaving for redelivery", task.ID))
			return taskOutcome{}
		}
		common.Info(fmt.Sprintf("Task %s cancelled", task.ID))
		e.markTerminalProgress(task, claimAt)
		// The cancel branch runs with an already-cancelled context. Detach it
		// without dropping per-task identity (e.g. the observed subject), so
		// terminal events keep their routing metadata.
		detachedCtx := context.WithoutCancel(ctx)
		outcome := e.markStopped(detachedCtx, task.ID, task.RunID())
		if outcome == stopWritten {
			e.recordTerminalPipelineLog(detachedCtx, task, string(entity.TaskStatusCancel), "Task stopped by user.")
		}
		// A rejected or already-settled stop still settles the message: another
		// worker owns the task now, and redelivering this one would only repeat
		// the same answer.
		return taskOutcome{terminal: outcome.settled()}
	default:
	}

	if err := e.runDocumentTask(ctx, task); err != nil {
		e.clearPendingCompileEvent(task.ID)
		if errors.Is(err, context.Canceled) {
			if e.ctx.Err() != nil || e.dispatchCtx.Err() != nil {
				common.Info(fmt.Sprintf("Task %s pipeline interrupted by ingestor shutdown, leaving for redelivery", task.ID))
				return taskOutcome{}
			}
			common.Info(fmt.Sprintf("Task %s cancelled during pipeline", task.ID))
			e.markTerminalProgress(task, claimAt)
			outcome := e.markStopped(ctx, task.ID, task.RunID())
			if outcome == stopWritten {
				e.recordTerminalPipelineLog(ctx, task, string(entity.TaskStatusCancel), "Task stopped by user.")
				e.markProgressTerminal(ctx, task, string(entity.TaskStatusCancel))
			}
			return taskOutcome{terminal: outcome.settled()}
		}
		if errors.Is(err, context.DeadlineExceeded) {
			common.Info(fmt.Sprintf("Task %s timed out during pipeline", task.ID))
			e.markTerminalProgress(task, claimAt)
			written, changed := e.markFailed(ctx, task.ID, task.RunID(), "Task timed out.", err)
			if changed {
				e.recordTerminalPipelineLog(ctx, task, string(entity.TaskStatusFail), "Task timed out.")
				e.markProgressTerminal(ctx, task, string(entity.TaskStatusFail))
			}
			return taskOutcome{terminal: written}
		}
		// Infinity answers 2007/2008 until its log replay completes, a window
		// that lasts minutes. Marking FAILED would Ack the message and kill a
		// task a later delivery would complete, so leave it RUNNING and let
		// settleMessage pace the redelivery.
		if infinityengine.IsTransientUnavailable(err) {
			common.Info(fmt.Sprintf("Task %s left for redelivery: document engine is still starting: %v", task.ID, err))
			return taskOutcome{transientErr: err}
		}
		common.Error(fmt.Sprintf("Task %s failed", task.ID), err)
		reason := fmt.Sprintf("Task failed: %v", err)
		written, changed := e.markFailed(ctx, task.ID, task.RunID(), reason, err)
		if changed {
			e.recordTerminalPipelineLog(ctx, task, string(entity.TaskStatusFail), reason, err)
			e.markProgressTerminal(ctx, task, string(entity.TaskStatusFail))
		}
		return taskOutcome{terminal: written}
	}

	completion, err := e.completeTask(ctx, task)
	if err != nil {
		common.Error(fmt.Sprintf("Task %s update status failed", task.ID), err)
		return taskOutcome{}
	}
	// completeTask may settle a concurrently stopped task to STOPPED instead of
	// COMPLETED. Both the run row and the progress snapshot must carry the
	// status that was actually persisted, not an unconditional DONE. The ledger
	// entry is only this run's to write when this delivery settled it: a stop
	// that another worker wrote, or a run already terminal before this attempt,
	// keeps its own recorded outcome.
	//
	// The snapshot is different. A COMPLETED write that landed and lost its
	// response leaves the retry with nothing to write, yet the snapshot for the
	// same run still shows an active phase - and the message is Acked right
	// after, so no later attempt can finalize it. completion.snapshot reports
	// that case; the write is idempotent, so repeating it is safe.
	if completion.owned {
		e.recordTerminalPipelineLog(ctx, task, string(completion.status), "Task completed.")
	}
	// A run completed by an earlier attempt whose ledger row never closed gets
	// that row closed now, with the duration measured from this run's claim:
	// the executor's DONE write is the one that would have carried it.
	if completion.closeRunLog {
		e.recordTerminalPipelineLogAt(ctx, task, string(completion.status), "Task completed.", terminalDuration(claimAt))
	}
	if completion.owned || completion.snapshot {
		e.markProgressTerminal(ctx, task, string(completion.status))
	}
	e.publishPendingCompileEvent(ctx, task)

	common.Info(fmt.Sprintf("Task %s completed", task.ID))
	return taskOutcome{terminal: true}
}

// documentRunClaim reads the claim stamp the current run wrote on the document
// row. Callers take it while the delivery still owns the run (before the
// pipeline runs, or before the terminal write is attempted), because the value
// fences the terminal reset later: a retry rebinds the document by stamping
// process_begin_at again, so a reset that carries the old stamp cannot land on
// the replacement run. Returns nil when the document carries no stamp. A nil
// stamp is only the whole fence when the caller has no run binding to offer:
// with a run ID the binding already proves ownership, so the reset then needs
// no timestamp predicate, while without one it applies only to a row that
// still carries no stamp.
func (e *Ingestor) documentRunClaim(ctx context.Context, docID string) *time.Time {
	if docID == "" || e == nil || e.deps == nil || e.deps.DB == nil {
		return nil
	}
	readCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	doc, err := dao.NewDocumentDAO().GetByID(readCtx, e.deps.DB, docID)
	if err != nil {
		common.Warn(fmt.Sprintf("read run claim for document %s: %v", docID, err))
		return nil
	}
	if doc == nil {
		return nil
	}
	return doc.ProcessBeginAt
}

// markTerminalProgress preserves the numeric document state used by existing
// status projections without rewriting the legacy progress_msg column. The
// human-readable explanation is written as a run-scoped terminal event.
//
// claimAt is the stamp the settling run wrote on the document, read while the
// delivery still owned the run. It only refines the fence: the reset is keyed on
// the task still naming this run, so a document rebound to a replacement run
// keeps that run's gauge even when the stamp could not be read (a failed read
// must not disable the reset, or the gauge would stay active for a task that is
// already terminal and Acked).
func (e *Ingestor) markTerminalProgress(task *entity.IngestionTask, claimAt *time.Time) bool {
	if task == nil || task.DocumentID == "" || e.deps == nil || e.deps.DB == nil {
		return true
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(e.ctx), 5*time.Second)
	defer cancel()
	// Only a stamp read while the delivery still owned the run yields a
	// measured duration. Without it the elapsed time is unknown, and writing
	// zero would erase a duration an earlier progress flush already stored.
	duration := terminalDuration(claimAt)
	changed, err := dao.NewDocumentDAO().ResetRunProgress(ctx, e.deps.DB, task.DocumentID, dao.RunProgressFence{
		TaskID:  task.ID,
		RunID:   task.RunID(),
		ClaimAt: claimAt,
	}, duration)
	if err != nil {
		common.Warn(fmt.Sprintf("mark terminal progress for document %s: %v", task.DocumentID, err))
		return false
	}
	if changed == 0 {
		common.Info(fmt.Sprintf("document %s no longer carries the claim of task %s; leaving its progress alone", task.DocumentID, task.ID))
	}
	return true
}

// ledgerStatusOfSettledTask maps a task that is already terminal to the run
// record status the delivery that settled it would have written. The task
// status is the coarse lifecycle state; the run record distinguishes a cancel
// from a failure.
func ledgerStatusOfSettledTask(status string) string {
	switch status {
	case common.COMPLETED:
		return string(entity.TaskStatusDone)
	case common.STOPPED:
		return string(entity.TaskStatusCancel)
	default:
		return string(entity.TaskStatusFail)
	}
}

// terminalDuration converts a claim stamp read while the delivery still owned
// the run into the run's measured duration. Nil means the elapsed time is
// unknown, and writing zero would erase a value an earlier progress flush
// already stored.
func terminalDuration(claimAt *time.Time) *float64 {
	if claimAt == nil {
		return nil
	}
	elapsed := time.Since(*claimAt).Seconds()
	if elapsed < 0 {
		elapsed = 0
	}
	return &elapsed
}

// resetRunGauge clears the gauge before the message is settled. The delivery
// limit leaves no later attempt, so giving up after a fixed number of tries
// would leave the document showing an active gauge for a terminal task with
// nothing left to clear it. The reset therefore keeps retrying while this
// worker owns the message and renews the in-flight deadline between attempts,
// the same contract the FAILED write above follows. Only a worker that is
// shutting down stops early, and that is logged: no later delivery can finish
// the reset, because a terminal task is ack-skipped on redelivery.
func (e *Ingestor) resetRunGauge(ctx context.Context, handle common.TaskHandle, task *entity.IngestionTask, claimAt *time.Time) {
	e.retryGaugeReset(ctx, handle, task, func() bool { return e.markTerminalProgress(task, claimAt) })
}

// retryGaugeReset holds the message until the gauge reset lands, so a caller
// that has no later attempt left does not Ack over a failed write.
func (e *Ingestor) retryGaugeReset(ctx context.Context, handle common.TaskHandle, task *entity.IngestionTask, write func() bool) {
	if !retryTerminalWrite(ctx, handle, write, gaugeResetRetryDelays) {
		common.Error(fmt.Sprintf("document %s keeps an active gauge: the terminal reset never landed", task.DocumentID), nil)
	}
}

// settleGaugeOfSettledTask clears the gauge a run left active when the delivery
// that wrote the terminal task status died before the reset. No claim stamp and
// no owning attempt survive on this path, so the fence is the task row still
// naming this run: a document rebound to a replacement run changes no row, and
// neither does one whose gauge an earlier attempt already cleared. Both are
// success here, because this branch runs on every redelivery of a task that is
// already terminal.
func (e *Ingestor) settleGaugeOfSettledTask(task *entity.IngestionTask) bool {
	if task == nil || task.DocumentID == "" || e.deps == nil || e.deps.DB == nil {
		return true
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(e.ctx), 5*time.Second)
	defer cancel()
	if _, err := dao.NewDocumentDAO().ResetRunProgress(ctx, e.deps.DB, task.DocumentID, dao.RunProgressFence{
		TaskID: task.ID,
		RunID:  task.RunID(),
	}, nil); err != nil {
		common.Warn(fmt.Sprintf("clear the gauge of document %s for task %s: %v", task.DocumentID, task.ID, err))
		return false
	}
	return true
}

// gaugeResetRetryDelays paces the retries of the terminal gauge reset. The
// window is short on purpose: it runs while the message is being settled.
var gaugeResetRetryDelays = []time.Duration{250 * time.Millisecond, time.Second}

// completionOutcome is what a completion attempt persisted and what is still
// owed to the run. status is the run status the task ended with, empty when
// this delivery has nothing left to settle; owned reports that this delivery
// wrote the run's terminal ledger entry; snapshot reports that the progress
// snapshot for the claimed run still has to be finalized to status.
// completionOutcome reports what a completion attempt wrote and what it still
// has to finalize.
type completionOutcome struct {
	status   entity.TaskStatus
	owned    bool
	snapshot bool
	// closeRunLog marks a run whose status was already COMPLETED by an earlier
	// attempt but whose ledger row may still be open: the executor's DONE write
	// is best-effort, so a failed one leaves the row open while the status
	// write still lands. Closing it is a CAS on the open status, so it is
	// idempotent and never adds a second entry when the executor did write.
	closeRunLog bool
}

// completeTask persists the task's terminal status after a successful pipeline.
// MarkCompleted is retried with backoff for transient (DB) failures only. A
// terminal transition failure - the task is no longer RUNNING because a
// concurrent stop (or another worker) moved it - is NOT retried: the pipeline
// already did the work, so completeOrSettle settles the task to its actual
// terminal state and the caller Acks instead of redelivering. owned reports
// whether this delivery wrote that state for its own run, which is what earns
// the run ledger entry; snapshot reports that the run's progress snapshot still
// has to be finalized, which also covers a write that landed and lost its
// response.
func (e *Ingestor) completeTask(ctx context.Context, task *entity.IngestionTask) (completionOutcome, error) {
	var completion completionOutcome
	_, err := backoff.Retry(ctx, func() (struct{}, error) {
		var retryErr error
		completion, retryErr = e.completeOrSettle(ctx, task)
		return struct{}{}, retryErr
	}, backoff.WithMaxTries(3))
	return completion, err
}

// completeOrSettle marks the task COMPLETED, or - if the transition is
// terminally invalid because the task is no longer RUNNING - settles it to its
// actual terminal state. It returns the run status corresponding to the state
// that was persisted once the task is terminal, and what is still owed to the
// run; it returns an empty status and a non-terminal (transient) error only for
// retry-worthy DB failures.
func (e *Ingestor) completeOrSettle(ctx context.Context, task *entity.IngestionTask) (completionOutcome, error) {
	performed, err := e.ingestionTaskSvc.MarkCompleted(ctx, task.ID, task.RunID())
	if err != nil {
		if isRunBindingChanged(err) {
			// A re-parse bound the task to a replacement run. This delivery's
			// own run is already terminal, so nothing is left to write, and the
			// replacement run's status is not ours to settle: reporting it
			// would answer for a run this worker never executed.
			return completionOutcome{}, nil
		}
		if isTerminalTransitionError(err) {
			return e.settleToTerminal(ctx, task)
		}
		return completionOutcome{}, err
	}
	if !performed {
		// The task was already terminal when this call read it, so another
		// worker (or a concurrent stop) recorded that run's outcome. A nil error
		// alone does not make it ours: settle to the state that exists and let
		// owned stay false, or the run would get a second terminal entry for an
		// outcome this delivery never wrote.
		return e.settleToTerminal(ctx, task)
	}
	return completionOutcome{status: entity.TaskStatusDone, owned: true, snapshot: true}, nil
}

// isRunBindingChanged reports whether err says the task moved on to a run other
// than the one this delivery executed.
func isRunBindingChanged(err error) bool {
	var bindingErr *servicepkg.RunBindingChangedError
	return errors.As(err, &bindingErr)
}

// isTerminalTransitionError reports whether err is a state-machine transition
// failure - an invalid transition or a lost optimistic CAS - meaning the task's
// status moved on and MarkCompleted will never succeed as-is. Not retry-worthy;
// the caller settles by the task's current status.
func isTerminalTransitionError(err error) bool {
	var ite *servicepkg.InvalidTaskTransitionError
	var tce *servicepkg.TaskStatusConflictError
	return errors.As(err, &ite) || errors.As(err, &tce)
}

// settleToTerminal finalizes a task whose MarkCompleted failed because it was
// no longer RUNNING. STOPPING is moved to STOPPED via markStopped;
// already-terminal states (COMPLETED/STOPPED/FAILED) need no further status
// write. An unexpected status returns an error so the caller nacks and
// redelivery settles it. The claimed task is carried through so markStopped can
// fence its writes to the run this worker executed.
//
// owned is true only when the STOPPING write landed here. The other outcomes
// mean another worker already recorded that run's terminal state, and a run
// that is already terminal keeps the entry it was given: writing CANCEL over it
// would replace a recorded outcome this delivery does not own.
func (e *Ingestor) settleToTerminal(ctx context.Context, claimed *entity.IngestionTask) (completionOutcome, error) {
	taskID := claimed.ID
	task, err := e.ingestionTaskSvc.GetTask(ctx, taskID)
	if err != nil {
		return completionOutcome{}, err
	}
	// A row that now points at another run settled this delivery's own run
	// already: the replacement run owns the task and its own delivery, so its
	// status must not be read as this delivery's terminal outcome. Reporting
	// RUNNING here would send the caller back to MarkCompleted, which - without
	// the run fence - would settle the replacement run. An empty claimed run id
	// means this delivery has no binding to compare, so the status is read as
	// before.
	if claimed.RunID() != "" && task.RunID() != claimed.RunID() {
		return completionOutcome{}, nil
	}
	switch task.Status {
	case common.STOPPING:
		outcome := e.markStopped(ctx, taskID, claimed.RunID())
		if outcome == stopNotWritten {
			return completionOutcome{}, fmt.Errorf("task %s: settle to STOPPED failed", taskID)
		}
		return completionOutcome{status: entity.TaskStatusCancel, owned: outcome == stopWritten, snapshot: outcome == stopWritten}, nil
	case common.COMPLETED:
		// This run is COMPLETED, and only a worker of this run can have written
		// that: either an earlier attempt of this delivery committed the write
		// and lost its response, or a duplicate delivery of the same message
		// landed first. Both leave the snapshot to finalize for this run, and
		// neither earns a second ledger entry - the executor already wrote the
		// DONE entry when the pipeline finished. That write is best-effort
		// though, so the row is closed again here: the write is a CAS on the
		// open status, which leaves an entry the executor did write untouched.
		return completionOutcome{status: entity.TaskStatusDone, snapshot: true, closeRunLog: true}, nil
	case common.STOPPED:
		return completionOutcome{status: entity.TaskStatusCancel}, nil
	case common.FAILED:
		return completionOutcome{status: entity.TaskStatusFail}, nil
	default:
		return completionOutcome{}, fmt.Errorf("task %s in unexpected status %s after transition failure", taskID, task.Status)
	}
}

// settleMessage runs body under an injected heartbeat lease, then settles the MQ message.
// The heartbeat is stopped (and waited on) before ack/nack — see Heartbeat.Stop.
// A panic in body is recovered: the task is marked FAILED and the message is
// Nacked for redelivery, so a single task's panic never crashes the worker.
// Settlement queries the DB for the task's actual status: a terminal state
// (COMPLETED/STOPPED/FAILED) means Ack; anything else means Nack. The body's
// return value is advisory only — DB truth is authoritative (BP1).
func (e *Ingestor) settleMessage(ctx context.Context, taskCtx *taskpkg.TaskContext, hb *Heartbeat, body func(context.Context) taskOutcome) (terminal bool) {
	outcome := taskOutcome{}
	defer func() {
		if r := recover(); r != nil {
			// Recover the panic so the worker process survives. Mark the
			// task FAILED so a redelivery does not re-run a poison message
			// (handleAndExecute Ack-skips an already-FAILED task); Nack for
			// redelivery. The broker's redelivery limit handles deterministic
			// poison messages.
			//
			// The bookkeeping below reaches the DB, so it is guarded in turn: a
			// panic raised inside a deferred function is unrecoverable and would
			// take the worker process down — the exact outcome this handler
			// exists to prevent. taskCtx is read defensively as well, since a
			// panic is proof that an assumption upstream already broke.
			var task *entity.IngestionTask
			if taskCtx != nil {
				task = taskCtx.IngestionTask
			}
			taskID := ""
			if task != nil {
				taskID = task.ID
			}
			// A nil task yields an empty run id, which keeps the status-only
			// write: there is no binding to fence against.
			runID := task.RunID()
			func() {
				defer func() {
					if r2 := recover(); r2 != nil {
						common.Error(fmt.Sprintf("task %s: failure handler panicked: %v", taskID, r2), fmt.Errorf("%v", r2))
					}
				}()
				common.Error(fmt.Sprintf("task %s panicked: %v", taskID, r), fmt.Errorf("%v", r))
				cause := fmt.Errorf("%v", r)
				if panicErr, ok := r.(error); ok {
					cause = panicErr
				}
				if _, changed := e.markFailed(ctx, taskID, runID, fmt.Sprintf("Task panicked: %v", r), cause); changed {
					// A concurrent settle already logged its own terminal
					// outcome; do not overwrite it with a FAILED entry.
					e.recordTerminalPipelineLog(ctx, task, string(entity.TaskStatusFail), fmt.Sprintf("Task panicked: %v", r), cause)
				}
			}()
			terminal = false
		}
		if e.leaseAbandoned(hb) {
			// Lease abandoned at shutdown: Nack explicitly so the broker
			// redelivers promptly (BackOff) instead of idling until AckWait.
			// The heartbeat is joined first for the same reason the ordinary
			// settlement joins it: a renewal still in flight would otherwise
			// race the Nack and could extend a lease this worker is giving up.
			hb.Stop()
			if taskCtx.Handle != nil {
				if err := taskCtx.Handle.Nack(); err != nil {
					common.Error(fmt.Sprintf("nack task %s after lease abandonment", taskCtx.IngestionTask.ID), err)
				}
			}
			return
		}
		// Settlement authority is the DB, not the in-memory bool (BP1).
		// Fall back to the in-memory bool only when the DB is unavailable.
		if dbTerminal, ok := e.safeGetTerminal(ctx, taskCtx.IngestionTask.ID, taskCtx.IngestionTask.RunID()); ok {
			terminal = dbTerminal
		}
		if !terminal && outcome.transientErr != nil {
			if e.deferTransientTask(ctx, taskCtx, hb, outcome.transientErr) {
				return
			}
			terminal = true
		}
		hb.Stop() // stop heartbeat (and wait) before ack/nack
		// Ownership can change after the check at the top of this block: the
		// retry wait plus the detached final write may outlive the shutdown
		// deadline, and that is what marks the lease abandoned. Acking a
		// delivery the broker has already taken back would drop it, so the
		// check is repeated at the settlement point itself. A write that
		// succeeded while the lease is still owned still Acks.
		if taskCtx.Handle != nil && e.leaseAbandoned(hb) {
			if err := taskCtx.Handle.Nack(); err != nil {
				common.Error(fmt.Sprintf("nack task %s after lease abandonment", taskCtx.IngestionTask.ID), err)
			}
			return
		}
		e.ackOrNack(taskCtx, terminal)
	}()
	outcome = body(taskCtx.Ctx)
	terminal = outcome.terminal
	return
}

// deferTransientTask settles a task whose run failed for a transient reason.
// It asks the broker for a paced redelivery: a bare Nak is redelivered
// immediately, so the delay is passed explicitly. Once the delivery budget is
// spent the broker will not deliver the message again, and a RUNNING row would
// be a dead end, so the task is marked FAILED instead. Returns true when the
// message was settled here (Nack sent), false when the task reached a terminal
// status and the caller should Ack. The heartbeat keeps renewing the delivery
// while a terminal write is retried, and is stopped just before this function
// settles the message, so no InProgress races the Ack/Nack.
func (e *Ingestor) deferTransientTask(ctx context.Context, taskCtx *taskpkg.TaskContext, hb *Heartbeat, cause error) bool {
	if taskCtx == nil || taskCtx.IngestionTask == nil {
		return false
	}
	task := taskCtx.IngestionTask
	// The task is still non-terminal here, so the document still carries this
	// run's claim; reading it now is what makes the reset below fenceable.
	claimAt := e.documentRunClaim(ctx, task.DocumentID)
	var delivered, limit uint64
	if counter, ok := taskCtx.Handle.(interface {
		RedeliveryBudget() (uint64, uint64, bool)
	}); ok {
		if d, l, known := counter.RedeliveryBudget(); known {
			delivered, limit = d, l
		}
	}
	if limit > 0 && delivered >= limit {
		reason := fmt.Sprintf("Task failed: document engine stayed unavailable: %v", cause)
		common.Error(fmt.Sprintf("Task %s exhausted its redelivery budget", task.ID), cause)
		// This is the last chance to move the task out of RUNNING: once the
		// broker stops delivering, no later attempt exists. The write is
		// therefore retried for as long as the worker lives, renewing the
		// delivery's in-flight deadline, so a database that recovers later
		// still settles the task instead of stranding it.
		settled, failed, stopped, owned := false, false, false, ""
		written := retryTerminalWrite(ctx, taskCtx.Handle, func() bool {
			settled, failed, stopped, owned = e.markFailedOrStopped(ctx, task.ID, task.RunID(), reason)
			return settled
		}, terminalWriteRetryDelays)
		if written {
			// Close the run and the snapshot for whichever status this run
			// actually settled with: the one written here, or - when an earlier
			// attempt committed the row and lost its response - the confirmed
			// status `owned` reports. Skipping that reconciliation would let the
			// message be Acked while the run log still shows RUNNING and the
			// progress snapshot still shows an active phase. Both writes are
			// idempotent, so repeating them on the retry loop is safe.
			//
			// A rebound or already-completed run answers "" here: another worker
			// owns its ledger and snapshot, and writing a failure entry into it
			// would overwrite the outcome that actually landed.
			settledStatus, settledMessage := "", ""
			switch {
			case failed:
				settledStatus, settledMessage = string(entity.TaskStatusFail), reason
			case stopped:
				// A concurrent stop settled the task here, so this worker owns
				// the run's terminal write; runTask's cancel path records the
				// same entry.
				settledStatus, settledMessage = string(entity.TaskStatusCancel), "Task stopped by user."
			case owned == common.FAILED:
				settledStatus, settledMessage = string(entity.TaskStatusFail), reason
			case owned == common.STOPPED:
				settledStatus, settledMessage = string(entity.TaskStatusCancel), "Task stopped by user."
			}
			if settledStatus != "" {
				// The task row is already terminal, and the delivery scan skips
				// bookkeeping for a terminal task, so this is the only chance to
				// close the run row: a ledger write that fails here would leave
				// it open forever while the message is Acked. The retry reuses
				// the same loop as the FAILED write above and renews the lease,
				// so a database that recovers a moment later still records the
				// outcome. Both writes behind it are idempotent - a closed row
				// and an existing terminal event are accepted as done.
				//
				// The duration comes from the claim stamp read above, not from
				// the document: this branch can settle a run that never flushed
				// progress, and the row would then record zero for a run that
				// ran for minutes.
				ledgerDone := retryTerminalWrite(ctx, taskCtx.Handle, func() bool {
					return e.recordTerminalPipelineLogAt(ctx, task, settledStatus, settledMessage, terminalDuration(claimAt))
				}, terminalWriteRetryDelays)
				if !ledgerDone {
					// The worker is stopping with the database still refusing
					// writes. Acking now would drop the only pending record of
					// this outcome, so keep the message in the stream: a later
					// delivery is what closes the run row.
					hb.Stop()
					common.Error(fmt.Sprintf("Task %s settled as %s but its run record did not land; leaving the message unsettled", task.ID, settledStatus), cause)
					e.nackTask(taskCtx, task.ID)
					return true
				}
				// The snapshot store rejects a terminal write whose attempt
				// token does not match the one the run opened, and that token
				// lives on taskCtx.Ctx - not on the root context this
				// settlement runs under. Passing the root context would leave
				// the snapshot at RUNNING for a task that is already terminal.
				e.markProgressTerminal(taskCtx.Ctx, task, settledStatus)
			}
			// The document's progress gauge lives on the document row, not on
			// the task, and the ordinary terminal paths reset it to -1 before
			// settling. This branch reaches a terminal status without passing
			// through them, so without the reset the document keeps the value
			// its run last wrote (0, set when the run was claimed) and shows an
			// active gauge for a FAILED or STOPPED task. The reset stays inside
			// this branch: a write that did not land must leave the message
			// unacked and the task retryable, gauge included.
			//
			// Only a settlement that belongs to this run resets the gauge. A
			// rebound run settles without a terminal write, and its document
			// already belongs to the replacement run, whose gauge must survive.
			// The reset is retried because this caller Acks next and no later
			// delivery exists to finish it.
			if settledStatus != "" {
				e.resetRunGauge(ctx, taskCtx.Handle, task, claimAt)
			}
			// The lease is released only after the bookkeeping above. Those
			// writes reach the database (run ledger, snapshot, gauge reset) and
			// can block for as long as a struggling database keeps them
			// waiting; releasing the lease first would let the broker's AckWait
			// expire mid-settlement and hand the message to another worker while
			// this one is still writing. Stop still runs before the caller
			// Acks, so no InProgress races the settlement.
			hb.Stop()
			return false
		}
		hb.Stop() // no InProgress may race the nack below
		// The worker is stopping and the FAILED write still did not land. Keep
		// the message in the stream rather than Acking it away.
		common.Error(fmt.Sprintf("Task %s stays RUNNING: FAILED write failed", task.ID), cause)
		e.nackTask(taskCtx, task.ID)
		return true
	}
	// A stop can land between the pipeline's cancellation poll and this
	// settlement, so a run the user already asked to stop arrives here as a
	// transient failure. The paced nack below would leave the row STOPPING for
	// a whole backoff interval with no worker watching it, and the stop would
	// only finish on a later delivery. Finish it here instead, through the
	// same run-fenced writes the exhausted branch uses. A row that is RUNNING,
	// rebound, unreadable or not writable keeps the delay.
	if e.settleRequestedStop(ctx, taskCtx, hb, claimAt) {
		return false
	}
	delay := transientRedeliveryDelay(delivered)
	hb.Stop() // no InProgress may race the nack below
	if nacker, ok := taskCtx.Handle.(interface{ NackWithDelay(time.Duration) error }); ok {
		if err := nacker.NackWithDelay(delay); err == nil {
			return true
		} else {
			common.Warn(fmt.Sprintf("task %s: delayed nack failed, falling back to a plain nack: %v", task.ID, err))
		}
	}
	e.nackTask(taskCtx, task.ID)
	return true
}

// settleRequestedStop finishes a stop that raced the transient settlement, so a
// stopped task does not wait for the next redelivery to leave STOPPING. It
// reports whether it settled the message; the caller then Acks. Only a row that
// is STOPPING and still bound to this delivery's run is touched: a rebound row
// belongs to the replacement run, and an already terminal row keeps the outcome
// it recorded. A write that does not land returns false, leaving the message to
// the ordinary paced redelivery, which re-reads the status.
func (e *Ingestor) settleRequestedStop(ctx context.Context, taskCtx *taskpkg.TaskContext, hb *Heartbeat, claimAt *time.Time) bool {
	if taskCtx == nil || taskCtx.IngestionTask == nil {
		return false
	}
	task := taskCtx.IngestionTask
	runID := task.RunID()
	readCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	current, err := e.ingestionTaskSvc.GetTask(readCtx, task.ID)
	if err != nil {
		// An unreadable row is not evidence of a stop.
		return false
	}
	if current.Status != common.STOPPING {
		return false
	}
	if runID != "" && current.RunID() != runID {
		// The replacement run owns the task and settles it on its own delivery.
		return false
	}
	switch outcome := e.markStopped(ctx, task.ID, runID); outcome {
	case stopWritten:
		// This delivery moved the run to STOPPED, so its ledger entry is this
		// delivery's to write. The duration comes from the claim stamp read
		// above: a run that never flushed progress would record zero otherwise.
		e.recordTerminalPipelineLogAt(ctx, task, string(entity.TaskStatusCancel), "Task stopped by user.", terminalDuration(claimAt))
	case stopAlreadyTerminal:
		// Still bound to this run and already STOPPED: the entry was written
		// elsewhere, and the snapshot and the gauge are this delivery's to close.
	case stopRebound:
		// Settled, but by the replacement run's worker, which owns its writes.
		hb.Stop()
		return true
	default:
		return false
	}
	e.markProgressTerminal(taskCtx.Ctx, task, string(entity.TaskStatusCancel))
	e.resetRunGauge(ctx, taskCtx.Handle, task, claimAt)
	hb.Stop()
	return true
}

// terminalWriteRetryDelays paces the FAILED write that is only attempted on the
// last delivery. The last entry repeats once the schedule is exhausted.
var terminalWriteRetryDelays = []time.Duration{250 * time.Millisecond, time.Second, 2 * time.Second, 15 * time.Second, 60 * time.Second}

// retryTerminalWrite keeps writing until it reports success or ctx is done.
// The delivery limit leaves no later delivery, so giving up after a few
// attempts would strand the task in RUNNING; between attempts it renews the
// in-flight deadline through InProgress so the broker keeps the message with
// this worker while the database is unavailable. The final attempt runs after
// cancellation because the write deliberately ignores it, letting a stopping
// worker settle the task instead of leaving it RUNNING.
func retryTerminalWrite(ctx context.Context, handle common.TaskHandle, write func() bool, delays []time.Duration) bool {
	if write() {
		return true
	}
	for attempt := 0; ; attempt++ {
		delay := time.Duration(0)
		if len(delays) > 0 {
			delay = delays[len(delays)-1]
			if attempt < len(delays)-1 {
				delay = delays[attempt]
			}
		}
		select {
		case <-ctx.Done():
			return write()
		case <-time.After(delay):
		}
		if handle != nil {
			if err := handle.InProgress(); err != nil {
				common.Warn(fmt.Sprintf("renew delivery while retrying the terminal write: %v", err))
			}
		}
		if write() {
			return true
		}
	}
}

// nackTask settles the message for redelivery. A nil handle (standalone/test
// path) is a no-op.
func (e *Ingestor) nackTask(taskCtx *taskpkg.TaskContext, taskID string) {
	if taskCtx == nil || taskCtx.Handle == nil {
		return
	}
	if err := taskCtx.Handle.Nack(); err != nil {
		common.Error(fmt.Sprintf("nack task %s", taskID), err)
	}
}

// safeGetTerminal queries the DB for the task's actual status and returns
// whether it is terminal (COMPLETED/STOPPED/FAILED). A recover guards
// against nil-DB panics in test environments — in that case (false, false)
// is returned so the caller falls back to the in-memory bool.
// safeGetTerminal reports whether the task reached a terminal state, and
// whether the read succeeded. The read is bound to claimedRun: once the row
// points at another run, this delivery has nothing left to settle, because the
// replacement run owns the task and its own delivery. Reporting that run's
// status would answer for a run this delivery never executed - a replacement
// run that is still CREATED or RUNNING would Nack a message the caller already
// answered, returning it to the stream to run the same document again.
func (e *Ingestor) safeGetTerminal(ctx context.Context, taskID, claimedRun string) (terminal bool, ok bool) {
	defer func() { recover() }()
	task, err := e.ingestionTaskSvc.GetTask(ctx, taskID)
	if err != nil {
		return false, false
	}
	if task.RunID() != claimedRun {
		return true, true
	}
	return task.Status == common.COMPLETED ||
		task.Status == common.STOPPED ||
		task.Status == common.FAILED, true
}

// ackOrNack settles the MQ message according to the terminal flag: Ack if the
// task reached a durably-persisted terminal status, Nack otherwise so the
// broker redelivers and resumes. A nil handle (standalone/test path) is a no-op.
func (e *Ingestor) ackOrNack(taskCtx *taskpkg.TaskContext, terminal bool) {
	if taskCtx.Handle == nil {
		return
	}
	if terminal {
		if err := taskCtx.Handle.Ack(); err != nil {
			common.Error(fmt.Sprintf("ack task %s", taskCtx.IngestionTask.ID), err)
		}
		return
	}
	if err := taskCtx.Handle.Nack(); err != nil {
		common.Error(fmt.Sprintf("nack task %s", taskCtx.IngestionTask.ID), err)
	}
}

// defaultCancelCheck reports whether the task's DB status is STOPPING, the
// single cancel signal set by RequestStop's RUNNING → STOPPING CAS. A
// detached Redis flag was removed: its write could land after a stop
// finalized and a retry opened a new run, spuriously cancelling the new run.
func (e *Ingestor) defaultCancelCheck(ctx context.Context, taskID string) bool {
	task, err := e.ingestionTaskSvc.GetTask(ctx, taskID)
	if err != nil {
		return false
	}
	return task.Status == common.STOPPING
}

const pollCancelInterval = 500 * time.Millisecond

// pollCancel ticks every pollCancelInterval to check the cancel signal. When
// cancelCheck returns true it cancels the per-task context, which causes the
// pipeline's next ctx.Err() check to abort and runTask to record progress=-1.
// The goroutine exits when done is closed (executeTask returns).
//
// Cost note: every tick reads the task status in defaultCancelCheck — two
// GetTask reads per second per running task. That is the accepted trade-off
// for fast cancel detection with a single authoritative signal.
func (e *Ingestor) pollCancel(taskID string, cancel context.CancelFunc, done <-chan struct{}) {
	// checkOnce runs cancelCheck in a goroutine so the caller can select
	// between the result and the done signal. This prevents a blocked
	// cancelCheck (e.g. stuck DB call) from blocking pollCancel itself,
	// which would cause executeTask's defer to deadlock on <-pollExited.
	checkOnce := func() <-chan bool {
		result := make(chan bool, 1)
		go func() {
			defer func() { recover() }() // goroutine may outlive pollCancel; must not crash process
			result <- e.cancelCheck(e.ctx, taskID)
		}()
		return result
	}

	// Initial check (immediately, for the test path).
	select {
	case <-done:
		return
	case ok := <-checkOnce():
		if ok {
			common.Info(fmt.Sprintf("Task %s cancel detected during polling, cancelling pipeline", taskID))
			cancel()
			return
		}
	}

	ticker := time.NewTicker(pollCancelInterval)
	defer ticker.Stop()
	for {
		select {
		case <-done:
			return
		case <-ticker.C:
			select {
			case <-done:
				return
			case ok := <-checkOnce():
				if ok {
					common.Info(fmt.Sprintf("Task %s cancel detected during polling, cancelling pipeline", taskID))
					cancel()
					return
				}
			}
		}
	}
}

// docRunFromTasks maps the doc's latest ingestion task to the document-level
// run label. tasks is a single-element slice holding the newest task (as
// returned by IngestionTaskDAO.GetByDocumentID, ordered by create_time DESC);
// tasks[0] is the current parse round and its status is authoritative. A
// document can be parsed multiple times over its lifetime, but document.run
// reflects the latest parse round, so historical tasks are ignored. An empty
// task set means UNSTART.
func docRunFromTasks(tasks []*entity.IngestionTask) string {
	if len(tasks) == 0 {
		return string(entity.TaskStatusUnstart)
	}
	latest := tasks[0]
	switch latest.Status {
	case common.CREATED, common.RUNNING, common.STOPPING:
		return string(entity.TaskStatusRunning)
	case common.FAILED:
		return string(entity.TaskStatusFail)
	case common.STOPPED:
		return string(entity.TaskStatusCancel)
	case common.COMPLETED:
		return string(entity.TaskStatusDone)
	default:
		return string(entity.TaskStatusUnstart)
	}
}

// claimTask registers a worker claim on a task ID. Returns false if another
// worker has already claimed it (e.g. MQ redelivery), true on first claim.
// The claim is released by releaseTask when the worker finishes, so a future
// redelivery (after restart) can re-claim the task. Broker lease renewal is a
// separate concern handled by the worker-owned Heartbeat until settlement.
func (e *Ingestor) claimTask(taskID string) bool {
	e.tasksMu.Lock()
	defer e.tasksMu.Unlock()
	if _, ok := e.currentTasks[taskID]; ok {
		return false
	}
	e.currentTasks[taskID] = struct{}{}
	return true
}

// releaseTask removes the claim so a future redelivery (after process restart)
// can re-claim the task.
func (e *Ingestor) releaseTask(taskID string) {
	e.tasksMu.Lock()
	delete(e.currentTasks, taskID)
	e.tasksMu.Unlock()
}

func (e *Ingestor) defaultRunDocumentTask(ctx context.Context, ingestionTask *entity.IngestionTask) error {
	const documentBulkSize = 32

	docTaskCtx, err := taskpkg.LoadFromIngestionTask(ctx, e.deps.DB, ingestionTask)
	if err != nil {
		return fmt.Errorf("load task context for %s: %w", ingestionTask.ID, err)
	}
	ctx = e.ingestionTaskSvc.EnrichIngestIdentity(ctx, e.deps.DB, ingestionTask, &docTaskCtx.Doc)

	pipelineID := strings.TrimSpace(docTaskCtx.PipelineID)
	parserID := strings.TrimSpace(docTaskCtx.Doc.ParserID)
	isBuiltin := pipelineID == ""

	if pipelineID == "" {
		if parserID == "" {
			return fmt.Errorf("ingestion task %s: no pipeline_id or parser_id configured for document %s", ingestionTask.ID, docTaskCtx.Doc.ID)
		}
		// The document parses with the selection on its own row, so a dataset
		// bound to a pipeline never reaches documents saved before the binding
		// (binding updates the dataset row only; documents are updated by the
		// explicit apply-parser-config step). A per-document built-in choice is
		// legitimate, so surface the fallback instead of rerouting or failing.
		if kbPipelineID := docTaskCtx.KB.PipelineID; kbPipelineID != nil && strings.TrimSpace(*kbPipelineID) != "" {
			common.Warn(fmt.Sprintf(
				"document %s has no pipeline selection; falling back to the built-in %s template while dataset %s is bound to pipeline %s (run POST /api/v1/datasets/{id}/documents/apply-parser-config to apply the dataset's parser settings to its documents)",
				docTaskCtx.Doc.ID, parserID, docTaskCtx.KB.ID, strings.TrimSpace(*kbPipelineID)))
		}
		pipelineID = parserID // builtin: parser_id acts as the logical pipeline identifier
	}

	docTaskCtx.Ctx = ctx
	// The sink owns all document/ingestion_task_log/ingestion_task.component_total
	// writes for this run; inject it into the executor so the pipeline reports
	// progress to the service layer instead of touching the DAO directly.
	// Keep the final document write bounded. Compiler products can contain large
	// text, source-chunk references, images, or vectors, so sending the whole
	// document through one Elasticsearch bulk request can exceed the request
	// size limit even when the individual chunks are valid.
	executor, err := taskpkg.NewPipelineExecutor(docTaskCtx, pipelineID, documentBulkSize, e.deps)
	if err != nil {
		return err
	}
	if isBuiltin {
		// Builtin path: load DSL from the embedded registry, skipping canvas DB lookup.
		executor.WithLoadDSLFunc(func(ctx context.Context, _ string) (string, string, error) {
			common.Info(fmt.Sprintf("load built in DSL for: %s", parserID))
			dsl, lerr := pipelinepkg.LoadBuiltinDSL(parserID)
			if lerr != nil {
				return "", "", lerr
			}
			return dsl, parserID, nil
		})
	}
	pipelineLogID := ""
	if ingestionTask.PipelineLogID != nil {
		pipelineLogID = *ingestionTask.PipelineLogID
	}
	sink := newProgressSink(ctx, e.ingestionTaskSvc, pipelineLogID)
	// Install the structured-progress emitter: component page/chunk positions
	// are forwarded to the ingestion log sink. Identity is captured once here
	// (the run row is loaded a single time) so the high-frequency callback never
	// touches the DB. A missing run still yields an event with task identity.
	var progressRun *entity.PipelineOperationLog
	if pipelineLogID != "" {
		progressRun, _ = dao.NewPipelineOperationLogDAO().GetByID(ctx, e.deps.DB, pipelineLogID)
	}
	// Progress positions/phases are buffered in memory and drained by the sink's
	// flusher, keeping KV I/O off the emitMu-guarded emit path. A nil/disabled
	// client degrades to a no-op inside the store.
	sink.installProgressWriter(ingestprogress.New(e.deps.KV), pipelineLogID, ingestionTask.DocumentID, ingestionTask.DatasetID, ingestprogress.AttemptFromContext(ctx))
	sink.detailEmitter = func(component, unit string, current, total uint32) {
		log := observability.BuildProgressIngestLog(ctx, ingestionTask, &docTaskCtx.Doc, progressRun, component, unit, current, total)
		common.LogIngest(&log)
	}
	sink.lifecycleEmitter = func(component string, phase uint8, message string) {
		log := observability.BuildComponentIngestLog(ctx, ingestionTask, &docTaskCtx.Doc, progressRun, component, phase, message)
		common.LogIngest(&log)
	}
	// Close is idempotent and intentionally called twice: the defer is the
	// panic backstop (an unwind out of Execute must still stop the flusher),
	// and the explicit call pins the final flush ahead of docState.apply,
	// whose terminal process_duration the flush would otherwise overwrite.
	defer sink.Close()
	result, err := executor.WithProgressSink(sink).Execute(docTaskCtx.Ctx)
	sink.Close()
	if err != nil {
		return err
	}
	if pipelineLogID != "" {
		found, err := dao.NewPipelineOperationLogDAO().UpdateCompletedProgress(ctx, e.deps.DB, pipelineLogID, sink.progress.Percent())
		if err != nil {
			common.Warn(fmt.Sprintf("update completed progress for run %s: %v", pipelineLogID, err))
		} else if !found {
			common.Warn(fmt.Sprintf("completed progress refresh found no run %s", pipelineLogID))
		}
	}
	e.stagePendingCompileEvent(ingestionTask.ID, docTaskCtx.Tenant.ID, result)
	// The run closes the history for whoever queued it. This context is the
	// worker's, not that request's, so the requester has to be named: without it
	// the parse version would be attributed to nobody and read as a system change,
	// even though a user pressed Parse. Only the history writes take this context;
	// the run itself keeps the worker's, whose model dispatch reads its own
	// identity.
	historyCtx := datasetversion.WithActor(ctx, ingestionTask.UserID)
	if result != nil {
		return e.docState.apply(historyCtx, result)
	}
	// A run that wrote no chunks still changes the history when it cleared the
	// chunks an earlier parse left behind. recordParseVersion works that out from
	// the document's chunk history, and records a version either way: the history
	// lists runs, so a parse that produced nothing is a version too. With no batch
	// there is no baseline to anchor, so the run reserves its own number.
	docName := ""
	if docTaskCtx.Doc.Name != nil {
		docName = *docTaskCtx.Doc.Name
	}
	dropped, err := recordParseVersion(historyCtx, e.ingestionDB(), docTaskCtx.Doc.ID, docTaskCtx.Doc.KbID, docName, nil, 0)
	if err != nil {
		return err
	}
	// The run wrote nothing, so every chunk the history still holds is one this
	// parse dropped: they leave the index with their tombstones.
	e.docState.removeDroppedChunks(historyCtx, &taskpkg.PipelineResult{
		DocID:    docTaskCtx.Doc.ID,
		KbID:     docTaskCtx.Doc.KbID,
		TenantID: docTaskCtx.Tenant.ID,
	}, dropped)
	return nil
}

func (e *Ingestor) stagePendingCompileEvent(taskID, tenantID string, result *taskpkg.PipelineResult) {
	if taskID == "" {
		return
	}
	e.compileEventsMu.Lock()
	defer e.compileEventsMu.Unlock()
	if result == nil || len(result.CompiledVariants) == 0 {
		delete(e.pendingCompileEvents, taskID)
		return
	}
	e.pendingCompileEvents[taskID] = pendingDocumentCompileEvent{
		tenantID:  tenantID,
		variants:  append([]string(nil), result.CompiledVariants...),
		taskTypes: append([]string(nil), result.CompiledTaskTypes...),
	}
}

func (e *Ingestor) clearPendingCompileEvent(taskID string) {
	e.compileEventsMu.Lock()
	delete(e.pendingCompileEvents, taskID)
	e.compileEventsMu.Unlock()
}

func (e *Ingestor) publishPendingCompileEvent(ctx context.Context, task *entity.IngestionTask) {
	if task == nil {
		return
	}
	e.compileEventsMu.Lock()
	event, ok := e.pendingCompileEvents[task.ID]
	delete(e.pendingCompileEvents, task.ID)
	e.compileEventsMu.Unlock()
	if !ok || len(event.variants) == 0 {
		return
	}
	if err := knowledge_compile.PublishCompleted(ctx, event.tenantID, task.DatasetID, task.DocumentID, event.variants, event.taskTypes); err != nil {
		common.Logger.Warn(fmt.Sprintf("knowledge_compile: publish doc_completed for %s failed: %v", task.DocumentID, err))
	}
}

func (e *Ingestor) recordTerminalPipelineLog(ctx context.Context, ingestionTask *entity.IngestionTask, status, message string, causes ...error) bool {
	return e.recordTerminalPipelineLogAt(ctx, ingestionTask, status, message, nil, causes...)
}

// recordTerminalPipelineLogAt is recordTerminalPipelineLog with the run's
// measured duration. The log row otherwise copies the document's current
// process_duration, which a run that never flushed progress leaves at zero -
// and once the run is terminal the progress API reads the row's value, so the
// row has to carry the duration the terminal reset is about to write to the
// document. A nil duration keeps the document's value.
//
// It reports whether the run record is settled: false only when a database
// error left the write undone, so the caller can retry while it still holds
// the delivery. A run row that is gone or already closed counts as settled -
// repeating the write cannot change either outcome.
func (e *Ingestor) recordTerminalPipelineLogAt(ctx context.Context, ingestionTask *entity.IngestionTask, status, message string, duration *float64, causes ...error) bool {
	if ingestionTask == nil || status == "" {
		return true
	}
	ctx = context.WithoutCancel(ctx)
	if ingestionTask.PipelineLogID == nil || *ingestionTask.PipelineLogID == "" {
		common.Warn(fmt.Sprintf("record terminal pipeline log for task %s: missing run identity", ingestionTask.ID))
		return true
	}
	run, err := dao.NewPipelineOperationLogDAO().GetByID(ctx, e.deps.DB, *ingestionTask.PipelineLogID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			// The run row was dropped with a superseded task; there is nothing
			// left to close and no retry can create it.
			common.Warn(fmt.Sprintf("record terminal pipeline log for task %s: run %s is gone", ingestionTask.ID, *ingestionTask.PipelineLogID))
			return true
		}
		common.Warn(fmt.Sprintf("record terminal pipeline log for task %s: load run %s: %v", ingestionTask.ID, *ingestionTask.PipelineLogID, err))
		return false
	}
	if run.DocumentID != ingestionTask.DocumentID || run.KbID != ingestionTask.DatasetID {
		common.Warn(fmt.Sprintf("record terminal pipeline log for task %s: run %s belongs to document %s/dataset %s, expected %s/%s", ingestionTask.ID, run.ID, run.DocumentID, run.KbID, ingestionTask.DocumentID, ingestionTask.DatasetID))
		return true
	}
	// Keep the run's own binding: the document may have been re-bound since.
	pipelineID := ""
	if run.PipelineID != nil {
		pipelineID = strings.TrimSpace(*run.PipelineID)
	}
	versionID := ""
	if pipelineID != "" && run.PipelineVersionID != nil {
		versionID = strings.TrimSpace(*run.PipelineVersionID)
	}
	input := taskpkg.PipelineLogInput{
		KbID:              ingestionTask.DatasetID,
		DocumentID:        ingestionTask.DocumentID,
		PipelineID:        pipelineID,
		PipelineVersionID: versionID,
		Status:            status,
		PipelineLogID:     *ingestionTask.PipelineLogID,
		TerminalDuration:  duration,
	}
	if err := taskpkg.RecordPipelineLog(ctx, e.deps.DB, input); err != nil {
		common.Warn(fmt.Sprintf("record terminal pipeline log for task %s document %s: %v", ingestionTask.ID, ingestionTask.DocumentID, err))
		return false
	}
	if err := e.ingestionTaskSvc.RecordTerminal(ctx, *ingestionTask.PipelineLogID, ingestionTask.ID, message, causes...); err != nil {
		common.Warn(fmt.Sprintf("record terminal event for task %s document %s: %v", ingestionTask.ID, ingestionTask.DocumentID, err))
		return false
	}
	return true
}

// Stop first stops worker registration and the dispatcher's Pull, then cancels
// execution. The caller's deadline bounds the wait for non-cooperative tasks.
func (e *Ingestor) Stop(ctx context.Context) {
	common.Info(fmt.Sprintf("Stopping ingestor %s", e.id))
	e.dispatchCancel()
	// The scaling reconciler is the last workerWg.Add source. Stop and join it
	// before the pool drain below so it cannot spawn workers afterwards.
	StopScalingReconciler(e)

	waitDone := make(chan struct{})
	go func() {
		e.dispatcherWg.Wait()
		e.cancel()
		e.workerWg.Wait()
		e.compileWg.Wait()
		e.memoryReconcileWg.Wait()
		e.taskReconcileWg.Wait()
		close(waitDone)
	}()

	select {
	case <-waitDone:
		common.Info("All tasks completed")
	case <-ctx.Done():
		e.stopActiveLeases()
		e.cancel()
		e.tasksMu.RLock()
		ids := make([]string, 0, len(e.currentTasks))
		for id := range e.currentTasks {
			ids = append(ids, id)
		}
		e.tasksMu.RUnlock()
		common.Warn(fmt.Sprintf("Stop timed out with %d task(s) still in-flight (will be redelivered by broker): %v", len(ids), ids))
	}

	// Signal shutdown completion so the cmd-side select on <-ShutdownCh
	// unblocks (the admin graceful-shutdown path). Guarded by stopOnce: a
	// repeated Stop must not double-close the channel.
	e.stopOnce.Do(func() { close(e.ShutdownCh) })
}

// recoverStoppingTasks finalizes tasks left in STOPPING at startup. STOPPING is
// a half-terminal state that relies on a worker to write STOPPED; if the
// process restarts inside a stop race no worker may redeliver the message, so
// the task would stay STOPPING forever and its document's progress bar would
// never clear. This is a one-shot startup pass; FinalizeStoppingTask is
// idempotent so re-running it is harmless.
func (e *Ingestor) recoverStoppingTasks(ctx context.Context) error {
	if e.deps == nil || e.deps.DB == nil || e.ingestionTaskSvc == nil {
		return nil
	}
	tasks, err := dao.NewIngestionTaskDAO().ListByStatus(ctx, e.deps.DB, common.STOPPING)
	if err != nil {
		return err
	}
	var errs []error
	for _, task := range tasks {
		if err := e.ingestionTaskSvc.FinalizeStoppingTask(ctx, task.ID); err != nil {
			errs = append(errs, fmt.Errorf("finalize stopping task %s: %w", task.ID, err))
		}
	}
	return errors.Join(errs...)
}

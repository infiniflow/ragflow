package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	taskpkg "ragflow/internal/ingestion/task"
	"ragflow/internal/ingestion/testutil"
)

// transientTaskHandle adds the optional broker capabilities the transient
// settle path uses (paced nack + delivery budget) on top of fakeTaskHandle.
type transientTaskHandle struct {
	fakeTaskHandle
	delivered   uint64
	limit       uint64
	budgetKnown bool
	delays      []time.Duration
	// renewed receives one token on the first InProgress call, so a test can
	// stop the worker only after the retry loop has renewed the delivery.
	renewed chan struct{}
}

func (h *transientTaskHandle) InProgress() error {
	if h.renewed != nil {
		select {
		case h.renewed <- struct{}{}:
		default:
		}
	}
	return h.fakeTaskHandle.InProgress()
}

func (h *transientTaskHandle) NackWithDelay(delay time.Duration) error {
	h.delays = append(h.delays, delay)
	h.nacks.Add(1)
	return nil
}

func (h *transientTaskHandle) RedeliveryBudget() (uint64, uint64, bool) {
	return h.delivered, h.limit, h.budgetKnown
}

func newTransientTaskCtx(ctx context.Context, taskID, docID string, handle *transientTaskHandle) *taskpkg.TaskContext {
	pipelineLogID := "run-" + taskID
	taskCtx := taskpkg.NewTaskContextForScheduling(ctx, &entity.IngestionTask{
		ID: taskID, DocumentID: docID, DatasetID: "kb-1", Status: common.RUNNING,
		PipelineLogID: &pipelineLogID,
	})
	taskCtx.Handle = handle
	return taskCtx
}

// A bare Nack is redelivered at once, so the transient path must ask for the
// paced delay that mirrors the consumer BackOff.
func TestDeferTransientTaskNacksWithPacedDelay(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()
	_, _, docID, taskID := testutil.SeedTestData(t, db, testutil.WithPipelineID("flow-1"))

	ingestor := newUnitIngestor("test", 1)
	handle := &transientTaskHandle{delivered: 2, limit: 16, budgetKnown: true}
	taskCtx := newTransientTaskCtx(t.Context(), taskID, docID, handle)

	if handled := ingestor.deferTransientTask(t.Context(), taskCtx, nil, errors.New("Infinity is initing")); !handled {
		t.Fatal("expected the transient failure to be settled with a nack")
	}
	if len(handle.delays) != 1 || handle.delays[0] != 15*time.Second {
		t.Fatalf("delays = %v, want one 15s delay for delivery 2", handle.delays)
	}
	if handle.nacks.Load() != 1 || handle.acks.Load() != 0 {
		t.Fatalf("expected 1 Nack / 0 Ack, got nacks=%d acks=%d", handle.nacks.Load(), handle.acks.Load())
	}
}

// The task row is already terminal when the run record is written, and the
// delivery scan skips bookkeeping for a terminal task, so no later delivery
// would close the run row. A failing ledger write must therefore be retried
// while this worker still holds the delivery, not logged and Acked away.
func TestDeferTransientTaskRetriesTheTerminalRunRecord(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()
	_, _, docID, taskID := testutil.SeedTestData(t, db, testutil.WithPipelineID("flow-1"))
	// A missing run table makes every run-record write fail, which is what a
	// database that is down looks like to the settlement path.
	if err := db.Migrator().DropTable(&entity.PipelineOperationLog{}); err != nil {
		t.Fatalf("drop run table: %v", err)
	}

	ingestor := newUnitIngestor("test", 1)
	handle := &transientTaskHandle{delivered: 16, limit: 16, budgetKnown: true, renewed: make(chan struct{}, 4)}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	taskCtx := newTransientTaskCtx(ctx, taskID, docID, handle)

	done := make(chan bool, 1)
	go func() { done <- ingestor.deferTransientTask(ctx, taskCtx, nil, errors.New("Infinity is initing")) }()

	select {
	case <-handle.renewed:
	case <-time.After(5 * time.Second):
		t.Fatal("the settlement never renewed the delivery while retrying the run record")
	}
	// The retry has already renewed the lease once, so returning here would
	// mean the failed write was accepted as final.
	select {
	case handled := <-done:
		t.Fatalf("settlement returned %v while the run record was still unwritten", handled)
	case <-time.After(400 * time.Millisecond):
	}
	cancel()
	select {
	case handled := <-done:
		if !handled {
			t.Fatal("expected an unsettled message to be nacked, not acked")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("settlement did not stop after cancellation")
	}
	if handle.nacks.Load() != 1 || handle.acks.Load() != 0 {
		t.Fatalf("expected 1 Nack / 0 Ack, got nacks=%d acks=%d", handle.nacks.Load(), handle.acks.Load())
	}
}

// Once the broker stops delivering, leaving the task RUNNING would be a dead
// end: the last delivery must mark it FAILED so the caller Acks.
func TestDeferTransientTaskFailsAtDeliveryLimit(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()
	_, _, docID, taskID := testutil.SeedTestData(t, db, testutil.WithPipelineID("flow-1"))

	ingestor := newUnitIngestor("test", 1)
	handle := &transientTaskHandle{delivered: 16, limit: 16, budgetKnown: true}
	taskCtx := newTransientTaskCtx(t.Context(), taskID, docID, handle)

	if handled := ingestor.deferTransientTask(t.Context(), taskCtx, nil, errors.New("Infinity is initing")); handled {
		t.Fatal("expected an exhausted budget to settle as terminal, not nack")
	}
	if handle.nacks.Load() != 0 || handle.acks.Load() != 0 {
		t.Fatalf("expected no direct settlement, got nacks=%d acks=%d", handle.nacks.Load(), handle.acks.Load())
	}

	task, err := dao.NewIngestionTaskDAO().GetByID(t.Context(), db, taskID)
	if err != nil {
		t.Fatalf("load task: %v", err)
	}
	if task.Status != common.FAILED {
		t.Fatalf("task status = %s, want FAILED at the delivery limit", task.Status)
	}
	// The task row alone is not what the user sees: the document's progress
	// gauge is a separate row that the ordinary terminal paths reset to -1.
	// A FAILED task whose document still shows an active gauge reads as "still
	// running" on the detail page.
	doc, err := dao.NewDocumentDAO().GetByID(t.Context(), db, docID)
	if err != nil {
		t.Fatalf("load document: %v", err)
	}
	if doc.Progress != -1 {
		t.Fatalf("document progress = %v, want -1: a terminal task must not leave an active gauge", doc.Progress)
	}
}

// The terminal write is the last chance to move the task out of RUNNING, so a
// single transient DB error must not be accepted as final.
func TestRetryTerminalWriteRecoversAfterTransientFailure(t *testing.T) {
	attempts := 0
	ok := retryTerminalWrite(t.Context(), nil, func() bool {
		attempts++
		return attempts == 2
	}, []time.Duration{time.Millisecond})
	if !ok || attempts != 2 {
		t.Fatalf("retryTerminalWrite = %v after %d attempts, want success on the second", ok, attempts)
	}
}

// The delivery limit leaves no later delivery, so the retry keeps going after
// the delay schedule is exhausted instead of giving up on the task.
func TestRetryTerminalWriteKeepsRetryingAfterTheSchedule(t *testing.T) {
	attempts := 0
	ok := retryTerminalWrite(t.Context(), nil, func() bool {
		attempts++
		return attempts == 5
	}, []time.Duration{time.Millisecond, time.Millisecond})
	if !ok || attempts != 5 {
		t.Fatalf("retryTerminalWrite = %v after %d attempts, want success on the fifth", ok, attempts)
	}
}

// Holding the last delivery means renewing its in-flight deadline; otherwise
// the broker would take the message back while the write is still retrying.
func TestRetryTerminalWriteRenewsTheDelivery(t *testing.T) {
	handle := &fakeTaskHandle{}
	attempts := 0
	ok := retryTerminalWrite(t.Context(), handle, func() bool {
		attempts++
		return attempts == 3
	}, []time.Duration{time.Millisecond})
	if !ok {
		t.Fatal("expected the write to succeed on the third attempt")
	}
	if got := handle.inProgress.Load(); got != 2 {
		t.Fatalf("InProgress calls = %d, want one per retry", got)
	}
}

func TestRetryTerminalWriteStopsOnCancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	attempts := 0
	ok := retryTerminalWrite(ctx, nil, func() bool {
		attempts++
		return false
	}, []time.Duration{time.Hour})
	if ok || attempts != 2 {
		t.Fatalf("retryTerminalWrite = %v after %d attempts, want the initial try plus one final try", ok, attempts)
	}
}

// When the broker metadata is unavailable there is no delivery budget to
// exhaust, so the failure stays on the paced-redelivery path.
func TestDeferTransientTaskUnknownBudgetNacksWithDelay(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()
	_, _, docID, taskID := testutil.SeedTestData(t, db, testutil.WithPipelineID("flow-1"))

	ingestor := newUnitIngestor("test", 1)
	handle := &transientTaskHandle{budgetKnown: false}
	taskCtx := newTransientTaskCtx(t.Context(), taskID, docID, handle)

	if handled := ingestor.deferTransientTask(t.Context(), taskCtx, nil, errors.New("Infinity is initing")); !handled {
		t.Fatal("expected an unknown budget to settle with a nack")
	}
	if len(handle.delays) != 1 || handle.delays[0] != 5*time.Second {
		t.Fatalf("delays = %v, want one 5s delay when the budget is unknown", handle.delays)
	}
	if handle.acks.Load() != 0 {
		t.Fatalf("expected no Ack, got %d", handle.acks.Load())
	}
}

// An unwritable terminal state keeps the message in the stream instead of
// Acking it away once the worker stops retrying.
func TestDeferTransientTaskKeepsMessageWhenTerminalWriteNeverLands(t *testing.T) {
	oldDelays := terminalWriteRetryDelays
	terminalWriteRetryDelays = nil
	t.Cleanup(func() { terminalWriteRetryDelays = oldDelays })

	defer testutil.ReplaceDBForTest(t, nil)()

	ingestor := newUnitIngestor("test", 1)
	handle := &transientTaskHandle{delivered: 16, limit: 16, budgetKnown: true, renewed: make(chan struct{}, 1)}
	// The worker is stopped explicitly once the retry loop has renewed the
	// delivery. A deadline can expire before the loop even starts on a loaded
	// CI host, which would take the final attempt and Nack without renewing -
	// the assertion below would then fail on a correct implementation.
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	taskCtx := newTransientTaskCtx(ctx, "task-1", "doc-1", handle)

	done := make(chan bool, 1)
	go func() {
		done <- ingestor.deferTransientTask(ctx, taskCtx, nil, errors.New("Infinity is initing"))
	}()
	select {
	case <-handle.renewed:
	case <-time.After(10 * time.Second):
		t.Fatal("the retry loop never renewed the delivery")
	}
	cancel()
	if handled := <-done; !handled {
		t.Fatal("expected the nack fallback when the FAILED write cannot land")
	}
	if handle.nacks.Load() != 1 || handle.acks.Load() != 0 {
		t.Fatalf("expected 1 Nack / 0 Ack, got nacks=%d acks=%d", handle.nacks.Load(), handle.acks.Load())
	}
	if handle.inProgress.Load() == 0 {
		t.Fatal("expected the delivery to be renewed while the write was retried")
	}
}

func TestTransientRedeliveryDelay(t *testing.T) {
	cases := map[uint64]time.Duration{
		0:  5 * time.Second,
		1:  5 * time.Second,
		2:  15 * time.Second,
		3:  30 * time.Second,
		4:  60 * time.Second,
		16: 60 * time.Second,
	}
	for delivered, want := range cases {
		if got := transientRedeliveryDelay(delivered); got != want {
			t.Fatalf("transientRedeliveryDelay(%d) = %v, want %v", delivered, got, want)
		}
	}
}

// A stop request that lands while the last delivery is failing must settle the
// task STOPPED. MarkFailed only accepts RUNNING, so without the re-read the
// retry loop would hold the worker until shutdown and leave the task STOPPING.
func TestDeferTransientTaskSettlesStoppingTaskAsStopped(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()
	_, _, docID, taskID := testutil.SeedTestData(t, db, testutil.WithPipelineID("flow-1"))
	if err := dao.DB.Model(&entity.IngestionTask{}).Where("id = ?", taskID).
		Update("status", common.STOPPING).Error; err != nil {
		t.Fatalf("set status STOPPING: %v", err)
	}

	ingestor := newUnitIngestor("test", 1)
	handle := &transientTaskHandle{delivered: 16, limit: 16, budgetKnown: true}
	taskCtx := newTransientTaskCtx(t.Context(), taskID, docID, handle)

	if handled := ingestor.deferTransientTask(t.Context(), taskCtx, nil, errors.New("Infinity is initing")); handled {
		t.Fatal("expected a stopped task to settle as terminal, not nack")
	}
	final, err := dao.NewIngestionTaskDAO().GetByID(t.Context(), db, taskID)
	if err != nil {
		t.Fatalf("load task: %v", err)
	}
	if final.Status != common.STOPPED {
		t.Fatalf("task status = %s, want STOPPED", final.Status)
	}
	if handle.acks.Load() != 0 || handle.nacks.Load() != 0 {
		t.Fatalf("deferTransientTask must not settle the message, got acks=%d nacks=%d", handle.acks.Load(), handle.nacks.Load())
	}

	// runTask's cancel path closes the run when it stops the task; settling it
	// here must not leave the run ledger open.
	var run entity.PipelineOperationLog
	if err := db.First(&run, "id = ?", "run-"+taskID).Error; err != nil {
		t.Fatalf("load pipeline log: %v", err)
	}
	if run.OperationStatus != string(entity.TaskStatusCancel) {
		t.Fatalf("run status = %q, want %q", run.OperationStatus, entity.TaskStatusCancel)
	}
	var terminal entity.IngestionTaskLog
	if err := db.Where("pipeline_log_id = ? AND event_type = ?", run.ID, dao.EventTypeTerminal).
		First(&terminal).Error; err != nil {
		t.Fatalf("terminal event missing: %v", err)
	}
}

// A stop that lands on a delivery with budget left must not wait for the next
// redelivery: the paced nack would leave the row STOPPING for the whole backoff
// interval with no worker watching it. The stop settles here and the caller
// Acks, so no delayed nack is recorded.
func TestDeferTransientTaskSettlesStoppingTaskBeforeTheBackoff(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()
	_, _, docID, taskID := testutil.SeedTestData(t, db, testutil.WithPipelineID("flow-1"))
	if err := dao.DB.Model(&entity.IngestionTask{}).Where("id = ?", taskID).
		Update("status", common.STOPPING).Error; err != nil {
		t.Fatalf("set status STOPPING: %v", err)
	}

	ingestor := newUnitIngestor("test", 1)
	handle := &transientTaskHandle{delivered: 4, limit: 16, budgetKnown: true}
	taskCtx := newTransientTaskCtx(t.Context(), taskID, docID, handle)

	if handled := ingestor.deferTransientTask(t.Context(), taskCtx, nil, errors.New("Infinity is initing")); handled {
		t.Fatal("expected a stopped task to settle as terminal, not to be nacked")
	}
	if len(handle.delays) != 0 || handle.nacks.Load() != 0 {
		t.Fatalf("a stop must not be delayed: delays=%v nacks=%d", handle.delays, handle.nacks.Load())
	}
	final, err := dao.NewIngestionTaskDAO().GetByID(t.Context(), db, taskID)
	if err != nil {
		t.Fatalf("load task: %v", err)
	}
	if final.Status != common.STOPPED {
		t.Fatalf("task status = %s, want STOPPED", final.Status)
	}

	var run entity.PipelineOperationLog
	if err := db.First(&run, "id = ?", "run-"+taskID).Error; err != nil {
		t.Fatalf("load pipeline log: %v", err)
	}
	if run.OperationStatus != string(entity.TaskStatusCancel) {
		t.Fatalf("run status = %q, want %q", run.OperationStatus, entity.TaskStatusCancel)
	}
}

// A task deleted while the last delivery retries has nothing left to settle.
// Retrying would renew the delivery until the worker stops, so the write must
// report settled on the first attempt and leave the message to the caller.
func TestDeferTransientTaskTreatsDeletedTaskAsSettled(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()
	_, _, docID, taskID := testutil.SeedTestData(t, db, testutil.WithPipelineID("flow-1"))
	if err := db.Delete(&entity.IngestionTask{}, "id = ?", taskID).Error; err != nil {
		t.Fatalf("delete task: %v", err)
	}

	ingestor := newUnitIngestor("test", 1)
	handle := &transientTaskHandle{delivered: 16, limit: 16, budgetKnown: true}
	taskCtx := newTransientTaskCtx(t.Context(), taskID, docID, handle)

	start := time.Now()
	if handled := ingestor.deferTransientTask(t.Context(), taskCtx, nil, errors.New("Infinity is initing")); handled {
		t.Fatal("a deleted task should settle without a nack")
	}
	if elapsed := time.Since(start); elapsed >= terminalWriteRetryDelays[0] {
		t.Fatalf("terminal write retried for %v after the task was gone", elapsed)
	}
	if handle.nacks.Load() != 0 || handle.acks.Load() != 0 {
		t.Fatalf("expected no direct settlement, got nacks=%d acks=%d", handle.nacks.Load(), handle.acks.Load())
	}
}

// A task another worker already settled (any terminal status) must settle the
// message without a failure record: the service's idempotent MarkFailed no-op
// reports changed=false, and surfacing that as a new failure would write a
// FAILED terminal entry over a status this worker never observed.
func TestMarkFailedOrStoppedSkipsFailureLogOnAlreadyTerminalTask(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()
	_, _, _, taskID := testutil.SeedTestData(t, db, testutil.WithPipelineID("flow-1"))
	if err := dao.DB.Model(&entity.IngestionTask{}).Where("id = ?", taskID).
		Update("status", common.COMPLETED).Error; err != nil {
		t.Fatalf("set status COMPLETED: %v", err)
	}

	ingestor := newUnitIngestor("test", 1)
	settled, failed, stopped, owned := ingestor.markFailedOrStopped(t.Context(), taskID, "run-"+taskID, "Task failed: timeout")
	if !settled {
		t.Fatal("an already-terminal task should settle without a retry")
	}
	if failed {
		t.Fatal("an idempotent MarkFailed no-op must not be reported as a new failure")
	}
	if stopped {
		t.Fatal("a pre-existing COMPLETED task must not be reported as settled STOPPED")
	}
	if owned != "" {
		t.Fatalf("a COMPLETED run's gauge belongs to the success path, not to this reset (owned=%q)", owned)
	}
	final, err := dao.NewIngestionTaskDAO().GetByID(t.Context(), db, taskID)
	if err != nil {
		t.Fatalf("load task: %v", err)
	}
	if final.Status != common.COMPLETED {
		t.Fatalf("task status = %s, want the pre-existing COMPLETED", final.Status)
	}
}

// A worker whose stop lost the binding still owns its delivery. Settlement
// reads the DB as the authority, but that read must answer for the run this
// delivery executed: the replacement run took the row and is still CREATED, so
// reporting its status would nack a message the worker already answered and
// return the same document to the stream to run twice.
func TestSettleMessageAcksAReboundTaskInsteadOfNackingIt(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()
	_, _, docID, taskID := testutil.SeedTestData(t, db, testutil.WithPipelineID("flow-1"))

	replacementRun := "run-replacement"
	if err := dao.DB.Model(&entity.IngestionTask{}).Where("id = ?", taskID).
		Updates(map[string]any{"status": common.CREATED, "pipeline_log_id": replacementRun}).Error; err != nil {
		t.Fatalf("rebind task to the replacement run: %v", err)
	}

	ingestor := newUnitIngestor("test", 1)
	handle := &transientTaskHandle{delivered: 3, limit: 16, budgetKnown: true}
	taskCtx := newTransientTaskCtx(t.Context(), taskID, docID, handle)
	hb := NewHeartbeat(taskID, handle, time.Minute)

	terminal := ingestor.settleMessage(t.Context(), taskCtx, hb, func(context.Context) taskOutcome {
		// markStopped reported stopRebound: the fence rejected the write
		// because the task now belongs to a replacement run.
		return taskOutcome{terminal: true}
	})
	if !terminal {
		t.Fatal("a stop rejected because the task was rebound must settle the delivery")
	}
	if handle.acks.Load() != 1 || handle.nacks.Load() != 0 {
		t.Fatalf("expected 1 Ack / 0 Nack, got acks=%d nacks=%d", handle.acks.Load(), handle.nacks.Load())
	}
}

// The last delivery has no successor, so retrying the terminal write must keep
// renewing the message's in-flight deadline; otherwise the broker takes the
// message back while the write is still running. The heartbeat stops only when
// the message is settled.
func TestSettleMessageRenewsDeliveryWhileTheTerminalWriteRetries(t *testing.T) {
	// A wait longer than the test: the heartbeat is the only renewal that can
	// fire while the retry sits in the delay, so a stopped heartbeat shows up
	// as a missing InProgress below.
	oldDelays := terminalWriteRetryDelays
	terminalWriteRetryDelays = []time.Duration{time.Hour}
	t.Cleanup(func() { terminalWriteRetryDelays = oldDelays })

	defer testutil.ReplaceDBForTest(t, nil)()

	ingestor := newUnitIngestor("test", 1)
	handle := &transientTaskHandle{delivered: 16, limit: 16, budgetKnown: true}
	taskCtx := newTransientTaskCtx(t.Context(), "task-1", "doc-1", handle)

	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	hb := NewHeartbeat("task-1", handle, 5*time.Millisecond)
	hb.Start()

	if terminal := ingestor.settleMessage(ctx, taskCtx, hb, func(context.Context) taskOutcome {
		return taskOutcome{transientErr: errors.New("Infinity is initing")}
	}); terminal {
		t.Fatal("expected the unsettled delivery to stay non-terminal")
	}
	if renewed := handle.inProgress.Load(); renewed < 5 {
		t.Fatalf("InProgress calls = %d, want the heartbeat to keep renewing during the retries", renewed)
	}
	after := handle.inProgress.Load()
	time.Sleep(30 * time.Millisecond)
	if got := handle.inProgress.Load(); got != after {
		t.Fatalf("heartbeat kept renewing after settlement: %d -> %d", after, got)
	}
	if handle.nacks.Load() != 1 || handle.acks.Load() != 0 {
		t.Fatalf("expected 1 Nack / 0 Ack, got nacks=%d acks=%d", handle.nacks.Load(), handle.acks.Load())
	}
}

// A re-parse can reopen the task for a replacement run while the last delivery
// retries its FAILED write. The retry must settle the message without touching
// the replacement run: the failed run is already terminal (that is what allowed
// the re-parse), and its own ledger entry is already written.
func TestDeferTransientTaskLeavesAReplacementRunAlone(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()
	_, _, docID, taskID := testutil.SeedTestData(t, db, testutil.WithPipelineID("flow-1"))

	replacementRun := "run-replacement"
	if err := dao.DB.Model(&entity.IngestionTask{}).Where("id = ?", taskID).
		Updates(map[string]any{"status": common.CREATED, "pipeline_log_id": replacementRun}).Error; err != nil {
		t.Fatalf("rebind task to the replacement run: %v", err)
	}
	// The replacement run has already claimed the document: progress 0 is its
	// live gauge, and the claim stamp is what marks the row as its own.
	replacementClaim := time.Now().Truncate(time.Second)
	if err := dao.DB.Model(&entity.Document{}).Where("id = ?", docID).
		Updates(map[string]any{"progress": float64(0), "process_begin_at": replacementClaim}).Error; err != nil {
		t.Fatalf("claim the document for the replacement run: %v", err)
	}

	ingestor := newUnitIngestor("test", 1)
	handle := &transientTaskHandle{delivered: 16, limit: 16, budgetKnown: true}
	// The worker still carries the run it executed, not the replacement.
	taskCtx := newTransientTaskCtx(t.Context(), taskID, docID, handle)

	if handled := ingestor.deferTransientTask(t.Context(), taskCtx, nil, errors.New("Infinity is initing")); handled {
		t.Fatal("a rebound task should settle the message instead of nacking it")
	}
	final, err := dao.NewIngestionTaskDAO().GetByID(t.Context(), db, taskID)
	if err != nil {
		t.Fatalf("load task: %v", err)
	}
	if final.Status != common.CREATED {
		t.Fatalf("task status = %s, want the replacement run's %s", final.Status, common.CREATED)
	}
	if final.RunID() != replacementRun {
		t.Fatalf("run binding = %q, want %q", final.RunID(), replacementRun)
	}
	// Settling without a terminal write must leave the replacement run's gauge
	// alone: resetting it to -1 would show its document as finished.
	doc, err := dao.NewDocumentDAO().GetByID(t.Context(), db, docID)
	if err != nil {
		t.Fatalf("load document: %v", err)
	}
	if doc.Progress != 0 {
		t.Fatalf("document progress = %v, want the replacement run's live 0", doc.Progress)
	}
	var terminalEvents int64
	if err := db.Model(&entity.IngestionTaskLog{}).
		Where("pipeline_log_id = ? AND event_type = ?", replacementRun, dao.EventTypeTerminal).
		Count(&terminalEvents).Error; err != nil {
		t.Fatalf("count terminal events: %v", err)
	}
	if terminalEvents != 0 {
		t.Fatalf("the failed run wrote %d terminal entries into the replacement run", terminalEvents)
	}
}

// The same binding change must keep a stale stop from settling the replacement
// run: RequestStop alone would move the reopened CREATED task straight to
// STOPPED and leave the replacement run with a cancel entry it never earned.
func TestMarkStoppedLeavesAReplacementRunAlone(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()
	_, _, _, taskID := testutil.SeedTestData(t, db, testutil.WithPipelineID("flow-1"))

	replacementRun := "run-replacement"
	if err := dao.DB.Model(&entity.IngestionTask{}).Where("id = ?", taskID).
		Updates(map[string]any{"status": common.CREATED, "pipeline_log_id": replacementRun}).Error; err != nil {
		t.Fatalf("rebind task to the replacement run: %v", err)
	}

	ingestor := newUnitIngestor("test", 1)
	if outcome := ingestor.markStopped(t.Context(), taskID, "run-"+taskID); outcome != stopRebound {
		t.Fatalf("a stale stop reported %v, want stopRebound", outcome)
	}
	final, err := dao.NewIngestionTaskDAO().GetByID(t.Context(), db, taskID)
	if err != nil {
		t.Fatalf("load task: %v", err)
	}
	if final.Status != common.CREATED {
		t.Fatalf("task status = %s, want the replacement run's %s", final.Status, common.CREATED)
	}
	// The rejected stop must not leave a cancellation entry behind: the run it
	// came from was settled by whoever rebound the task, and inventing a
	// cancel outcome here would rewrite that history.
	var cancelEntries int64
	if err := db.Model(&entity.IngestionTaskLog{}).
		Where("pipeline_log_id = ? AND event_type = ?", replacementRun, dao.EventTypeTerminal).
		Count(&cancelEntries).Error; err != nil {
		t.Fatalf("count terminal events: %v", err)
	}
	if cancelEntries != 0 {
		t.Fatalf("the rejected stop wrote %d terminal entries into the replacement run", cancelEntries)
	}
}

// A task that already reached a terminal state needs no stop write, and that
// answer must not be reported as one: the caller records a cancellation entry
// for the run it thinks it stopped, and a run that already finished would then
// carry a cancel outcome it never earned.
func TestMarkStoppedLeavesAnAlreadyTerminalRunAlone(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()
	_, _, _, taskID := testutil.SeedTestData(t, db, testutil.WithPipelineID("flow-1"))

	ownRun := "run-" + taskID
	if err := dao.DB.Model(&entity.IngestionTask{}).Where("id = ?", taskID).
		Update("status", common.COMPLETED).Error; err != nil {
		t.Fatalf("complete the task: %v", err)
	}

	ingestor := newUnitIngestor("test", 1)
	if outcome := ingestor.markStopped(t.Context(), taskID, ownRun); outcome != stopAlreadyTerminal {
		t.Fatalf("stop of a completed run reported %v, want stopAlreadyTerminal", outcome)
	}
	final, err := dao.NewIngestionTaskDAO().GetByID(t.Context(), db, taskID)
	if err != nil {
		t.Fatalf("load task: %v", err)
	}
	if final.Status != common.COMPLETED {
		t.Fatalf("task status = %s, want %s", final.Status, common.COMPLETED)
	}
	var cancelEntries int64
	if err := db.Model(&entity.IngestionTaskLog{}).
		Where("pipeline_log_id = ? AND event_type = ?", ownRun, dao.EventTypeTerminal).
		Count(&cancelEntries).Error; err != nil {
		t.Fatalf("count terminal events: %v", err)
	}
	if cancelEntries != 0 {
		t.Fatalf("the no-op stop wrote %d terminal entries into the finished run", cancelEntries)
	}
}

// A replacement run that already finished is not the stale worker's outcome to
// report. The stop has nothing to write either way, so the only evidence that
// the task moved on is the binding: without it the caller reads the other run's
// COMPLETED as "my run was already settled" and can still record a cancellation
// against the run it never owned.
func TestMarkStoppedLeavesATerminalReplacementRunAlone(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()
	_, _, _, taskID := testutil.SeedTestData(t, db, testutil.WithPipelineID("flow-1"))

	replacementRun := "run-replacement"
	if err := dao.DB.Model(&entity.IngestionTask{}).Where("id = ?", taskID).
		Updates(map[string]any{"status": common.COMPLETED, "pipeline_log_id": replacementRun}).Error; err != nil {
		t.Fatalf("complete the replacement run: %v", err)
	}

	ingestor := newUnitIngestor("test", 1)
	if outcome := ingestor.markStopped(t.Context(), taskID, "run-"+taskID); outcome != stopRebound {
		t.Fatalf("a stale stop of a finished replacement run reported %v, want stopRebound", outcome)
	}
	final, err := dao.NewIngestionTaskDAO().GetByID(t.Context(), db, taskID)
	if err != nil {
		t.Fatalf("load task: %v", err)
	}
	if final.Status != common.COMPLETED {
		t.Fatalf("task status = %s, want the replacement run's %s", final.Status, common.COMPLETED)
	}
	var cancelEntries int64
	if err := db.Model(&entity.IngestionTaskLog{}).
		Where("pipeline_log_id = ? AND event_type = ?", replacementRun, dao.EventTypeTerminal).
		Count(&cancelEntries).Error; err != nil {
		t.Fatalf("count terminal events: %v", err)
	}
	if cancelEntries != 0 {
		t.Fatalf("the stale stop wrote %d terminal entries into the finished replacement run", cancelEntries)
	}
}

// A retry can rebind the document between this delivery's terminal write and
// the progress reset. The reset carries the stamp the delivery read while it
// still owned the run, so it must leave the replacement run's gauge alone.
func TestMarkTerminalProgressKeepsADocumentReboundAfterTheWrite(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()
	_, _, docID, taskID := testutil.SeedTestData(t, db, testutil.WithPipelineID("flow-1"))

	staleClaim := time.Now().Add(-time.Minute).Truncate(time.Second)
	replacementClaim := time.Now().Truncate(time.Second)
	if err := dao.DB.Model(&entity.Document{}).Where("id = ?", docID).
		Updates(map[string]any{"progress": float64(0), "process_begin_at": replacementClaim}).Error; err != nil {
		t.Fatalf("claim the document for the replacement run: %v", err)
	}

	ingestor := newUnitIngestor("test", 1)
	ingestor.markTerminalProgress(&entity.IngestionTask{ID: taskID, DocumentID: docID}, &staleClaim)

	doc, err := dao.NewDocumentDAO().GetByID(t.Context(), db, docID)
	if err != nil {
		t.Fatalf("load document: %v", err)
	}
	if doc.Progress != 0 {
		t.Fatalf("document progress = %v, want the replacement run's live 0", doc.Progress)
	}
}

// A terminal write can land and lose its response. The retry then observes an
// already-FAILED task of this run, writes nothing, and would settle the message
// with the document's gauge still showing the claimed 0. The gauge belongs to
// this run, so the settlement must clear it.
func TestDeferTransientTaskClearsTheGaugeAfterAnUncertainTerminalWrite(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()
	_, _, docID, taskID := testutil.SeedTestData(t, db, testutil.WithPipelineID("flow-1"))

	claimAt := time.Now().Add(-time.Minute).Truncate(time.Second)
	if err := dao.DB.Model(&entity.Document{}).Where("id = ?", docID).
		Updates(map[string]any{"progress": float64(0), "process_begin_at": claimAt}).Error; err != nil {
		t.Fatalf("claim the document: %v", err)
	}
	// The FAILED row already landed in an earlier attempt; only its response
	// was lost, so this attempt's MarkFailed is an idempotent no-op.
	if err := dao.DB.Model(&entity.IngestionTask{}).Where("id = ?", taskID).
		Update("status", common.FAILED).Error; err != nil {
		t.Fatalf("settle the task: %v", err)
	}

	ingestor := newUnitIngestor("test", 1)
	handle := &transientTaskHandle{delivered: 16, limit: 16, budgetKnown: true}
	taskCtx := newTransientTaskCtx(t.Context(), taskID, docID, handle)

	if handled := ingestor.deferTransientTask(t.Context(), taskCtx, nil, errors.New("Infinity is initing")); handled {
		t.Fatal("a task an earlier attempt already settled should Ack, not Nack")
	}
	doc, err := dao.NewDocumentDAO().GetByID(t.Context(), db, docID)
	if err != nil {
		t.Fatalf("load document: %v", err)
	}
	if doc.Progress != -1 {
		t.Fatalf("document progress = %v, want -1 for the settled run", doc.Progress)
	}

	// The Ack that follows must not leave the run open: the confirmed status of
	// this run is what the ledger and the terminal event have to carry.
	runID := ""
	if task, err := dao.NewIngestionTaskDAO().GetByID(t.Context(), db, taskID); err != nil {
		t.Fatalf("load task: %v", err)
	} else if task.PipelineLogID != nil {
		runID = *task.PipelineLogID
	}
	if runID == "" {
		t.Fatal("seeded task carries no run identity")
	}
	run, err := dao.NewPipelineOperationLogDAO().GetByID(t.Context(), db, runID)
	if err != nil {
		t.Fatalf("load run: %v", err)
	}
	if run.OperationStatus != string(entity.TaskStatusFail) {
		t.Fatalf("run operation status = %q, want %q after an Acked settlement", run.OperationStatus, entity.TaskStatusFail)
	}
	var terminalEvents int64
	if err := db.Model(&entity.IngestionTaskLog{}).
		Where("pipeline_log_id = ? AND event_type = ?", runID, dao.EventTypeTerminal).
		Count(&terminalEvents).Error; err != nil {
		t.Fatalf("count terminal events: %v", err)
	}
	if terminalEvents != 1 {
		t.Fatalf("terminal events = %d, want exactly 1 for the settled run", terminalEvents)
	}
}

// An ownership read that never succeeds is not a confirmed nonmatch. The
// caller Acks once the terminal write reports settled, so answering "not ours"
// for a database error would settle the message with the gauge still active and
// no later delivery to clear it.
func TestGaugeOwnedStatusReportsAnUnreadableBinding(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()
	_, _, _, taskID := testutil.SeedTestData(t, db, testutil.WithPipelineID("flow-1"))

	ingestor := newUnitIngestor("test", 1)
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("underlying sql.DB: %v", err)
	}
	if err := sqlDB.Close(); err != nil {
		t.Fatalf("close the test database: %v", err)
	}

	status, resolved := ingestor.gaugeOwnedStatus(t.Context(), taskID, "")
	if resolved {
		t.Fatalf("gaugeOwnedStatus reported status %q as resolved although every read failed", status)
	}
	if status != "" {
		t.Fatalf("gaugeOwnedStatus status = %q, want empty for an unreadable binding", status)
	}
}

// The delivery limit leaves no later attempt, so the gauge reset keeps trying
// for as long as this worker owns the message instead of giving up after the
// delay schedule: a reset that only logged its error would leave a terminal
// task showing an active gauge forever.
func TestResetRunGaugeKeepsRetryingUntilTheWorkerStops(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()
	_, _, docID, taskID := testutil.SeedTestData(t, db, testutil.WithPipelineID("flow-1"))

	ingestor := newUnitIngestor("test", 1)
	handle := &fakeTaskHandle{}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("underlying sql.DB: %v", err)
	}
	if err := sqlDB.Close(); err != nil {
		t.Fatalf("close the test database: %v", err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan struct{})
	start := time.Now()
	go func() {
		defer close(done)
		ingestor.resetRunGauge(ctx, handle, &entity.IngestionTask{ID: taskID, DocumentID: docID}, nil)
	}()
	select {
	case <-done:
		t.Fatal("resetRunGauge returned while the worker still owned the delivery")
	case <-time.After(200 * time.Millisecond):
	}
	// Wait out the whole fixed schedule (250ms + 1s) the reset used to stop
	// after. A reset that gave up once that schedule ran out would have
	// returned by now; only one that repeats the last delay is still blocked.
	remaining := gaugeResetScheduleWindow - time.Since(start)
	if remaining <= 0 {
		t.Fatalf("the first checkpoint already outlasted the %s retry schedule", gaugeResetScheduleWindow)
	}
	select {
	case <-done:
		t.Fatal("resetRunGauge gave up once its delay schedule ran out while the worker still owned the delivery")
	case <-time.After(remaining):
	}
	cancel()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("resetRunGauge never returned after the worker stopped")
	}
	// Two retries fall inside that window, so the delivery must have been
	// renewed at least twice before the worker stopped.
	if got := handle.inProgress.Load(); got < 2 {
		t.Fatalf("in-flight renewals while the reset kept failing = %d, want the delivery renewed across the whole window", got)
	}
}

// gaugeResetScheduleWindow is the length of the retry schedule the gauge reset
// used to stop after. It is a lower bound for the blocking window the test
// above asserts, so a fixed-schedule implementation cannot pass it.
const gaugeResetScheduleWindow = 1500 * time.Millisecond

// The settlement bookkeeping - the run ledger, the snapshot and the gauge reset
// - reaches the database, and any of those writes can block long enough for the
// broker's AckWait to expire. The heartbeat therefore has to keep renewing the
// delivery until that work is done; releasing the lease first would let the
// message be redelivered to another worker while this one is still settling it.
func TestTerminalBookkeepingKeepsRenewingTheLease(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()
	_, _, docID, taskID := testutil.SeedTestData(t, db, testutil.WithPipelineID("flow-1"))
	// Dropping the document table keeps the gauge reset - the last write of the
	// settlement - failing, so the settlement is still running while the
	// renewal count is sampled below. The terminal task write and the run
	// ledger live in other tables and still land.
	if err := db.Migrator().DropTable(&entity.Document{}); err != nil {
		t.Fatalf("drop the document table: %v", err)
	}

	ingestor := newUnitIngestor("test", 1)
	handle := &transientTaskHandle{delivered: 16, limit: 16, budgetKnown: true}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	taskCtx := newTransientTaskCtx(ctx, taskID, docID, handle)
	hb := NewHeartbeat("test", handle, 5*time.Millisecond).WithContext(ctx)
	hb.Start()

	done := make(chan struct{})
	go func() {
		defer close(done)
		ingestor.deferTransientTask(ctx, taskCtx, hb, errors.New("Infinity is initing"))
	}()

	// Sample before the first gauge-reset retry delay (250ms) elapses: the
	// retry loop only renews between attempts, so a count this high can only
	// come from the heartbeat still running during the bookkeeping.
	time.Sleep(200 * time.Millisecond)
	if got := handle.inProgress.Load(); got < 10 {
		t.Fatalf("in-flight renewals during the terminal bookkeeping = %d, want the heartbeat to keep renewing the delivery", got)
	}
	select {
	case <-done:
		t.Fatal("the settlement returned while the worker still owned the delivery")
	default:
	}
	cancel()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("the settlement never returned after the worker stopped")
	}
}

// A stop that another worker already recorded must not be rewritten as this
// delivery's outcome. The pipeline finished, but MarkCompleted lost the race to
// a stop that now belongs to a replacement run: settling reports the status
// without owning it, so the successful path must leave the old run's recorded
// failure in place instead of appending a cancellation over it.
func TestRunTaskLeavesAStoppedReplacementRunAlone(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()
	_, _, docID, taskID := testutil.SeedTestData(t, db, testutil.WithPipelineID("flow-1"))

	ownRun := "run-" + taskID
	replacementRun := "run-replacement"
	if err := db.Model(&entity.PipelineOperationLog{}).Where("id = ?", ownRun).
		Update("operation_status", string(entity.TaskStatusFail)).Error; err != nil {
		t.Fatalf("settle the old run as FAILED: %v", err)
	}
	if err := db.Model(&entity.IngestionTask{}).Where("id = ?", taskID).
		Updates(map[string]any{"status": common.STOPPING, "pipeline_log_id": replacementRun}).Error; err != nil {
		t.Fatalf("rebind the task to the replacement run: %v", err)
	}

	ingestor := newUnitIngestor("test", 1)
	ingestor.runDocumentTask = func(context.Context, *entity.IngestionTask) error { return nil }

	outcome := ingestor.runTask(t.Context(), &entity.IngestionTask{
		ID: taskID, DocumentID: docID, DatasetID: "kb-1", Status: common.RUNNING,
		PipelineLogID: testutil.StrPtr(ownRun),
	})
	if !outcome.terminal {
		t.Fatal("a rebound run must settle the message instead of redelivering it")
	}

	var run entity.PipelineOperationLog
	if err := db.First(&run, "id = ?", ownRun).Error; err != nil {
		t.Fatalf("load pipeline log: %v", err)
	}
	if run.OperationStatus != string(entity.TaskStatusFail) {
		t.Fatalf("run status = %q, want the recorded %q kept", run.OperationStatus, entity.TaskStatusFail)
	}
	var terminalEvents int64
	if err := db.Model(&entity.IngestionTaskLog{}).
		Where("pipeline_log_id = ? AND event_type = ?", ownRun, dao.EventTypeTerminal).
		Count(&terminalEvents).Error; err != nil {
		t.Fatalf("count terminal events: %v", err)
	}
	if terminalEvents != 0 {
		t.Fatalf("the finished pipeline appended %d terminal entries to a run it no longer owns", terminalEvents)
	}
}

// A replacement run that already reached STOPPED is the harder half of the same
// question: MarkCompleted is idempotent on a terminal task and returns no error,
// so a caller that reads "nil error" as "I completed it" writes a completion onto
// a run that was cancelled. The no-op has to be reported, not inferred.
func TestRunTaskLeavesAnAlreadyStoppedReplacementRunAlone(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()
	_, _, docID, taskID := testutil.SeedTestData(t, db, testutil.WithPipelineID("flow-1"))

	ownRun := "run-" + taskID
	replacementRun := "run-replacement"
	if err := db.Model(&entity.PipelineOperationLog{}).Where("id = ?", ownRun).
		Update("operation_status", string(entity.TaskStatusCancel)).Error; err != nil {
		t.Fatalf("settle the old run as CANCEL: %v", err)
	}
	if err := db.Model(&entity.IngestionTask{}).Where("id = ?", taskID).
		Updates(map[string]any{"status": common.STOPPED, "pipeline_log_id": replacementRun}).Error; err != nil {
		t.Fatalf("settle the task as STOPPED on the replacement run: %v", err)
	}

	ingestor := newUnitIngestor("test", 1)
	ingestor.runDocumentTask = func(context.Context, *entity.IngestionTask) error { return nil }

	outcome := ingestor.runTask(t.Context(), &entity.IngestionTask{
		ID: taskID, DocumentID: docID, DatasetID: "kb-1", Status: common.RUNNING,
		PipelineLogID: testutil.StrPtr(ownRun),
	})
	if !outcome.terminal {
		t.Fatal("an already settled task must Ack instead of redelivering the message")
	}

	var run entity.PipelineOperationLog
	if err := db.First(&run, "id = ?", ownRun).Error; err != nil {
		t.Fatalf("load pipeline log: %v", err)
	}
	if run.OperationStatus != string(entity.TaskStatusCancel) {
		t.Fatalf("run status = %q, want the recorded %q kept", run.OperationStatus, entity.TaskStatusCancel)
	}
	var terminalEvents int64
	if err := db.Model(&entity.IngestionTaskLog{}).
		Where("pipeline_log_id = ? AND event_type = ?", ownRun, dao.EventTypeTerminal).
		Count(&terminalEvents).Error; err != nil {
		t.Fatalf("count terminal events: %v", err)
	}
	if terminalEvents != 0 {
		t.Fatalf("a no-op completion appended %d terminal entries to a run it does not own", terminalEvents)
	}
}

// A COMPLETED write can land and lose its response. The retry then observes an
// already-COMPLETED task of this run, writes nothing, and the message is Acked
// right after - so the run's progress snapshot must be finalized here or it
// keeps showing an active phase with no later attempt to clear it. The ledger
// entry is not repeated: the executor already wrote the DONE entry when the
// pipeline finished.
func TestCompleteTaskFinalizesTheSnapshotAfterAnUncertainCompletedWrite(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()
	_, _, docID, taskID := testutil.SeedTestData(t, db, testutil.WithPipelineID("flow-1"))

	ownRun := "run-" + taskID
	// The COMPLETED row already landed in an earlier attempt; only its response
	// was lost, so this attempt's MarkCompleted is an idempotent no-op.
	if err := db.Model(&entity.IngestionTask{}).Where("id = ?", taskID).
		Update("status", common.COMPLETED).Error; err != nil {
		t.Fatalf("settle the task: %v", err)
	}

	ingestor := newUnitIngestor("test", 1)
	completion, err := ingestor.completeTask(t.Context(), &entity.IngestionTask{
		ID: taskID, DocumentID: docID, DatasetID: "kb-1", Status: common.RUNNING,
		PipelineLogID: testutil.StrPtr(ownRun),
	})
	if err != nil {
		t.Fatalf("completeTask: %v", err)
	}
	if completion.status != entity.TaskStatusDone || !completion.snapshot {
		t.Fatalf("completion = %+v, want DONE with the snapshot left to finalize", completion)
	}
	if completion.owned {
		t.Fatal("a write this attempt did not make must not be claimed as its own ledger entry")
	}
}

// The executor's DONE ledger write is best-effort. When it fails, the run's row
// stays open while the status write lands; the retry that finds the task
// COMPLETED must close that row, because nothing else will and the detail page
// keeps showing a running entry for a finished run.
func TestRunTaskClosesARunRowLeftOpenByALostCompletionResponse(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()
	_, _, docID, taskID := testutil.SeedTestData(t, db, testutil.WithPipelineID("flow-1"))

	ownRun := "run-" + taskID
	// The earlier attempt committed the status and lost its response; the
	// executor never got to write the DONE row.
	if err := db.Model(&entity.IngestionTask{}).Where("id = ?", taskID).
		Update("status", common.COMPLETED).Error; err != nil {
		t.Fatalf("settle the task: %v", err)
	}

	ingestor := newUnitIngestor("test", 1)
	ingestor.runDocumentTask = func(context.Context, *entity.IngestionTask) error { return nil }

	outcome := ingestor.runTask(t.Context(), &entity.IngestionTask{
		ID: taskID, DocumentID: docID, DatasetID: "kb-1", Status: common.RUNNING,
		PipelineLogID: testutil.StrPtr(ownRun),
	})
	if !outcome.terminal {
		t.Fatal("an already completed task must Ack instead of redelivering the message")
	}

	var run entity.PipelineOperationLog
	if err := db.First(&run, "id = ?", ownRun).Error; err != nil {
		t.Fatalf("load pipeline log: %v", err)
	}
	if run.OperationStatus != string(entity.TaskStatusDone) {
		t.Fatalf("run operation status = %q, want %q", run.OperationStatus, entity.TaskStatusDone)
	}
}

// A completion retry must not settle the run the task is bound to now. A stop
// during completion rebinds the task to a replacement run, and a retry that
// reads its RUNNING status as "still to complete" would mark that run
// COMPLETED while its pipeline is still running - its later failure is then
// dropped as an idempotent no-op.
func TestCompleteTaskRefusesToCompleteAReplacementRun(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()
	_, _, docID, taskID := testutil.SeedTestData(t, db, testutil.WithPipelineID("flow-1"))

	ownRun := "run-" + taskID
	replacementRun := "run-replacement"
	if err := db.Model(&entity.IngestionTask{}).Where("id = ?", taskID).
		Updates(map[string]any{"status": common.RUNNING, "pipeline_log_id": replacementRun}).Error; err != nil {
		t.Fatalf("bind the replacement run: %v", err)
	}

	ingestor := newUnitIngestor("test", 1)
	completion, err := ingestor.completeTask(t.Context(), &entity.IngestionTask{
		ID: taskID, DocumentID: docID, DatasetID: "kb-1", Status: common.RUNNING,
		PipelineLogID: testutil.StrPtr(ownRun),
	})
	if err != nil {
		t.Fatalf("completeTask: %v", err)
	}
	if completion.status != "" || completion.owned || completion.snapshot {
		t.Fatalf("completion = %+v, want nothing written for a run this delivery never executed", completion)
	}

	task, err := dao.NewIngestionTaskDAO().GetByID(t.Context(), db, taskID)
	if err != nil {
		t.Fatalf("load task: %v", err)
	}
	if task.Status != common.RUNNING {
		t.Fatalf("task status = %q, want the replacement run left RUNNING", task.Status)
	}
}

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
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"strings"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/service"
	syncerconnector "ragflow/internal/syncer/connector"
	"sort"
	"sync"
	"time"

	"go.uber.org/zap"
)

var errSyncTaskCanceled = errors.New("sync task canceled")

const syncCancelCheckInterval = time.Second

// SyncRunnerConfig controls per-task document processing.
type SyncRunnerConfig struct {
	ItemRetryCount        int
	ItemRetryBaseDelay    time.Duration
	MaxAnchorRestartCount int
}

func checkTaskCanceled(taskDAO *dao.SyncTaskDAO, ctx context.Context, taskID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	canceled, err := taskDAO.IsTaskCanceled(ctx, taskID)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	if err != nil {
		return err
	}
	if canceled {
		return errSyncTaskCanceled
	}
	return nil
}

// SyncRunner executes one SYNC task by submitting source batches as BatchJobs.
type SyncRunner struct {
	config      SyncRunnerConfig
	taskDAO     *dao.SyncTaskDAO
	taskService *service.SyncTaskService
	sink        service.DocumentSink
	idResolver  *service.DocumentIDResolver
	deleter     service.SyncDocumentDeleter
	queue       *SyncJobQueue
	checkpoints SyncCheckpointStore
}

// NewSyncRunner creates a SYNC runner.
func NewSyncRunner(config SyncRunnerConfig, taskDAO *dao.SyncTaskDAO, taskService *service.SyncTaskService, sink service.DocumentSink, idResolver *service.DocumentIDResolver, deleter service.SyncDocumentDeleter, queue *SyncJobQueue, checkpoints SyncCheckpointStore) *SyncRunner {
	if config.ItemRetryCount <= 0 {
		config.ItemRetryCount = 1
	}
	if config.ItemRetryBaseDelay <= 0 {
		config.ItemRetryBaseDelay = time.Second
	}
	if config.MaxAnchorRestartCount <= 0 {
		config.MaxAnchorRestartCount = 2
	}
	if checkpoints == nil {
		checkpoints = newMemorySyncCheckpointStore()
	}
	return &SyncRunner{config: config, taskDAO: taskDAO, taskService: taskService, sink: sink, idResolver: idResolver, deleter: deleter, queue: queue, checkpoints: checkpoints}
}

// Run executes all sync batches and commits the final waterline.
func (r *SyncRunner) Run(ctx context.Context, taskContext dao.SyncTaskContext, connector syncerconnector.Connector) (string, error) {
	// sink is nil means this syncer task cannot write it to document, it will fail anyway
	if r.sink == nil {
		return "", errors.New("document sink is not configured")
	}
	var windowStart *time.Time // = nil if it is `Full synchronisation`
	if !service.IsFromBeginning(taskContext.Task.FromBeginning) {
		if pollRangeStart := taskContext.Task.PollRangeStart; pollRangeStart != nil {
			if start := pollRangeStart.Time(); !start.IsZero() {
				windowStart = &start
			}
		}
	}
	checkpointState, err := r.prepareCheckpoint(ctx, taskContext, windowStart, time.Now().UTC())
	if err != nil {
		recordTaskEvent(taskContext.Task.ID, dao.EventTypeMessage, "checkpoint", "[ERROR] Could not load or initialize sync checkpoint")
		return "", err
	}

	sourceType := service.SourceType(taskContext.Connector.Source, taskContext.Connector.ID)
	fingerprints, err := r.idResolver.ListFingerprintsBySourceType(ctx, taskContext.Knowledgebase.ID, sourceType)
	if err != nil {
		recordTaskEvent(taskContext.Task.ID, dao.EventTypeMessage, "sync", "[ERROR] Could not load existing file fingerprints")
		return "", err
	}
	session, err := r.openSyncSession(ctx, taskContext, sourceType, fingerprints, &checkpointState, connector)
	if err != nil {
		return "", err
	}
	defer func() {
		if session != nil {
			_ = session.Close()
		}
	}()
	localProgressSessionBegin(taskContext, session)

	// prepare sourceType, waterline, stats, resultChan
	if checkpointState.Checkpoint != nil {
		recordTaskEvent(taskContext.Task.ID, dao.EventTypeMessage, "checkpoint", "Resuming from saved checkpoint")
	}
	stats := statsFromCheckpointState(checkpointState) // count `add`, `updated`, `skipped`
	pendingBatches := make([]pendingBatchResult, 0)
	// processedSources records every source this run took ownership of: the
	// retries it started with plus every document emitted in its batches. The
	// completion merge keeps pending retries from a sibling scheduled row only
	// for sources absent from this set, so a resumed older scan never erases
	// another scan's obligation for a document it never visited.
	processedSources := make(map[string]struct{})
	if previous, parseErr := parseFetchRetrySet(taskContext.Task.FetchRetrySet); parseErr == nil {
		for _, source := range previous {
			processedSources[source.SourceID] = struct{}{}
		}
	}
	// firstBatchErr keeps the first per-batch processing error across every
	// drain. The runner still submits and drains later batches so a failure in
	// one batch cannot strand the files behind it, freezes checkpoint and
	// watermark advancement once it is set, and returns it after the scan.
	var firstBatchErr error
	// fetchSkipped collects documents whose fetch failed with
	// ErrDocumentSkipped across every batch of this run, restarts included:
	// the completion watermark is held behind the oldest of them so the next
	// sync's listing window still selects them (a failed document whose
	// modified time has left the window would otherwise be dropped silently).
	fetchSkipped := make([]syncerconnector.SourceDocument, 0)

	for {
		// check if task has been canceled
		if err := checkTaskCanceled(r.taskDAO, ctx, taskContext.Task.ID); err != nil {
			return "", err
		}

		// get a batch of files
		batch, nextErr := session.NextBatch(ctx)
		if errors.Is(nextErr, io.EOF) { // end of file
			break
		}
		if nextErr != nil {
			if !errors.Is(nextErr, syncerconnector.ErrSyncResumeInvalid) || checkpointState.RestartCount >= r.config.MaxAnchorRestartCount {
				recordTaskEvent(taskContext.Task.ID, dao.EventTypeMessage, "sync", "[ERROR] Could not read sync source batch")
			}
			if err = r.collectResults(ctx, taskContext.Task.ID, pendingBatches, &checkpointState, &stats, &fetchSkipped, &firstBatchErr); err != nil {
				return "", err
			}
			if errors.Is(nextErr, syncerconnector.ErrSyncResumeInvalid) {
				if checkpointState.RestartCount >= r.config.MaxAnchorRestartCount {
					return "", nextErr
				}
				_ = session.Close()
				session = nil
				pendingBatches = nil
				session, err = r.restartSyncSession(ctx, taskContext, sourceType, fingerprints, &checkpointState, connector)
				if err != nil {
					return "", err
				}
				stats = service.SyncStats{}
				continue
			}
			return "", nextErr
		}

		// a batch, a syncJob
		if pendingBatches, err = r.applyBatchBound(ctx, taskContext.Task.ID, session, pendingBatches, &checkpointState, &stats, &fetchSkipped, &firstBatchErr); err != nil {
			return "", err
		}
		for _, doc := range batch.Documents {
			processedSources[doc.SourceID] = struct{}{}
		}
		pending, err := r.submitBatch(ctx, taskContext, sourceType, session, batch)
		if err != nil {
			recordTaskEvent(taskContext.Task.ID, dao.EventTypeMessage, "batch", "[ERROR] Could not queue file batch")
			return "", err
		}
		pendingBatches = append(pendingBatches, pending)
	}

	if err = r.collectResults(ctx, taskContext.Task.ID, pendingBatches, &checkpointState, &stats, &fetchSkipped, &firstBatchErr); err != nil {
		return "", err
	}
	if firstBatchErr != nil {
		return "", firstBatchErr
	}

	if err := checkTaskCanceled(r.taskDAO, ctx, taskContext.Task.ID); err != nil {
		return "", err
	}
	// Hold the watermark behind failed fetches only when the connector cannot
	// re-select them: the next task starts its listing window at poll_range_end
	// minus the connector tolerance, so a watermark at or below the oldest
	// failed document keeps it listed even after its own modified time has aged
	// out. A connector that implements RetrySeedCapable instead carries the
	// failures on the next task row and lets the watermark advance, so a
	// permanently denied path costs one fetch per task rather than widening
	// every later window.
	completeEnd := checkpointState.WindowEnd
	nextRetrySet := ""
	if len(fetchSkipped) > 0 {
		if seedsRetries(connector) {
			previous, err := parseFetchRetrySet(taskContext.Task.FetchRetrySet)
			if err != nil {
				return "", err
			}
			nextRetrySet, err = encodeFetchRetrySet(nextFetchRetrySet(previous, fetchSkipped))
			if err != nil {
				return "", err
			}
		} else if oldest := oldestFetchSkip(fetchSkipped); oldest != nil {
			completeEnd = *oldest
		}
	}
	// Commit the resolved scope only alongside its successful polling boundary.
	if scoped, ok := session.(interface{ PollScope() string }); ok {
		taskContext.Task.PollScope = scoped.PollScope()
	}
	nextTaskID, err := r.taskService.CompleteSync(ctx, taskContext, completeEnd, nextRetrySet, processedSources, stats)
	if err != nil {
		recordTaskEvent(taskContext.Task.ID, dao.EventTypeMessage, "sync", "[ERROR] Could not save sync completion")
		return "", err
	}
	if err = r.checkpoints.DeleteSyncCheckpoint(context.WithoutCancel(ctx), taskContext.Task.ID); err != nil {
		recordTaskEvent(taskContext.Task.ID, dao.EventTypeSystem, "checkpoint", "[WARN] Could not remove completed sync checkpoint")
		common.Warn("delete sync checkpoint failed", zap.Error(err))
	} else {
		common.Info("delete sync checkpoint completed", zap.String("task_id", taskContext.Task.ID))
	}
	return nextTaskID, nil
}

func (r *SyncRunner) openSyncSession(ctx context.Context, taskContext dao.SyncTaskContext, sourceType string, fingerprints map[string]string, checkpointState *syncerconnector.SyncCheckpointState, connector syncerconnector.Connector) (syncerconnector.SyncSession, error) {
	retrySources, err := parseFetchRetrySet(taskContext.Task.FetchRetrySet)
	if err != nil {
		return nil, err
	}
	session, err := connector.OpenSync(ctx, syncerconnector.SyncRequest{
		TaskID:        taskContext.Task.ID,
		ConnectorID:   taskContext.Connector.ID,
		KBID:          taskContext.Knowledgebase.ID,
		SourceType:    sourceType,
		Fingerprints:  fingerprints,
		PollScope:     taskContext.Task.PollScope,
		FromBeginning: checkpointState.WindowStart == nil,
		WindowStart:   checkpointState.WindowStart,
		WindowEnd:     checkpointState.WindowEnd,
		Resume:        checkpointState.Checkpoint,
		ImportMode:    taskContext.Connector2Kb.ImportMode,
		RetrySources:  retrySources,
	})
	if err != nil {
		if errors.Is(err, syncerconnector.ErrSyncResumeInvalid) && checkpointState.RestartCount < r.config.MaxAnchorRestartCount {
			restartErr := r.resetCheckpointForRestart(ctx, taskContext.Task.ID, checkpointState)
			if restartErr != nil {
				return nil, restartErr
			}
			return r.openSyncSession(ctx, taskContext, sourceType, fingerprints, checkpointState, connector)
		}
		recordTaskEvent(taskContext.Task.ID, dao.EventTypeMessage, "sync", "[ERROR] Could not open sync source scan")
		return nil, err
	}
	return session, nil
}

func (r *SyncRunner) restartSyncSession(ctx context.Context, taskContext dao.SyncTaskContext, sourceType string, fingerprints map[string]string, checkpointState *syncerconnector.SyncCheckpointState, connector syncerconnector.Connector) (syncerconnector.SyncSession, error) {
	if err := r.resetCheckpointForRestart(ctx, taskContext.Task.ID, checkpointState); err != nil {
		return nil, err
	}
	return r.openSyncSession(ctx, taskContext, sourceType, fingerprints, checkpointState, connector)
}

// resetCheckpointForRestart discards committed progress and restarts the same
// source window when the resume anchor is no longer valid.
func (r *SyncRunner) resetCheckpointForRestart(ctx context.Context, taskID string, checkpointState *syncerconnector.SyncCheckpointState) error {
	recordTaskEvent(taskID, dao.EventTypeSystem, "checkpoint", "[WARN] Saved checkpoint is no longer valid. Restarting the source scan")
	checkpointState.RestartCount++
	return r.clearCheckpointProgress(ctx, taskID, checkpointState)
}

func (r *SyncRunner) clearCheckpointProgress(ctx context.Context, taskID string, checkpointState *syncerconnector.SyncCheckpointState) error {
	checkpointState.Checkpoint = nil
	checkpointState.NextCommitSeq = 1
	checkpointState.Added = 0
	checkpointState.Updated = 0
	checkpointState.Skipped = 0
	checkpointState.ErrorCount = 0
	checkpointState.ErrorMsg = ""
	return r.checkpoints.SaveSyncCheckpoint(ctx, taskID, *checkpointState)
}

func (r *SyncRunner) collectResults(ctx context.Context, taskID string, pendingBatches []pendingBatchResult, checkpointState *syncerconnector.SyncCheckpointState, stats *service.SyncStats, fetchSkipped *[]syncerconnector.SourceDocument, firstBatchErr *error) error {
	for _, pending := range pendingBatches {
		var jobResult syncJobResult
		select {
		case <-ctx.Done():
			return ctx.Err()
		case jobResult = <-pending.results:
		}
		stats.Add(jobResult.stats)
		// Move this batch's fetch skips into the run-wide ledger now so a
		// later session restart, which drops the pending list, cannot lose it.
		*fetchSkipped = append(*fetchSkipped, pending.fetchSkips.take()...)
		if jobResult.err != nil && *firstBatchErr == nil {
			*firstBatchErr = jobResult.err
		}
		// Hold the persisted anchor before the first fetch skip: the ledger
		// lives only in memory, so a checkpoint saved past a skipped document
		// would let a rescheduled run resume beyond it and age that document
		// out of the window without ever retrying its fetch. Resuming from the
		// earlier anchor relists it instead. Once any batch failed, later
		// successful batches must not advance the anchor either: the retry has
		// to re-list from before the failure.
		if *firstBatchErr == nil && jobResult.checkpoint != nil && len(*fetchSkipped) == 0 {
			checkpointState.Checkpoint = cloneSyncCheckpoint(jobResult.checkpoint)
			checkpointState.NextCommitSeq++
			applyStatsToCheckpointState(checkpointState, *stats)
			if err := r.checkpoints.SaveSyncCheckpoint(ctx, taskID, *checkpointState); err != nil {
				recordTaskEvent(taskID, dao.EventTypeMessage, "checkpoint", "[ERROR] Could not save sync checkpoint")
				return err
			}
		}
	}
	return nil
}

// sessionBatchBound reports how many of a session's batches may be in flight at
// once, or 0 when the session declares no bound.
func sessionBatchBound(session syncerconnector.SyncSession) int {
	if bounded, ok := session.(syncerconnector.BatchBound); ok {
		return bounded.MaxOutstandingBatches()
	}
	return 0
}

// applyBatchBound drains the oldest pending batches until fewer than the
// session's bound remain, so the next submission cannot push the source past
// it. Draining head-first keeps the checkpoint commit order unchanged.
func (r *SyncRunner) applyBatchBound(ctx context.Context, taskID string, session syncerconnector.SyncSession, pendingBatches []pendingBatchResult, checkpointState *syncerconnector.SyncCheckpointState, stats *service.SyncStats, fetchSkipped *[]syncerconnector.SourceDocument, firstBatchErr *error) ([]pendingBatchResult, error) {
	bound := sessionBatchBound(session)
	for bound > 0 && len(pendingBatches) >= bound {
		if err := r.collectResults(ctx, taskID, pendingBatches[:1], checkpointState, stats, fetchSkipped, firstBatchErr); err != nil {
			return pendingBatches, err
		}
		pendingBatches = append(pendingBatches[:0], pendingBatches[1:]...)
	}
	return pendingBatches, nil
}

// pendingBatchResult pairs one submitted batch's result channel with the
// collector its worker goroutine reports fetch skips into.
type pendingBatchResult struct {
	results    <-chan syncJobResult
	fetchSkips *fetchSkipCollector
}

// fetchSkipCollector accumulates ErrDocumentSkipped documents from a batch's
// worker goroutine; the runner goroutine drains it in collectResults.
type fetchSkipCollector struct {
	mu   sync.Mutex
	docs []syncerconnector.SourceDocument
}

func (c *fetchSkipCollector) add(docs []syncerconnector.SourceDocument) {
	if len(docs) == 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.docs = append(c.docs, docs...)
}

func (c *fetchSkipCollector) take() []syncerconnector.SourceDocument {
	c.mu.Lock()
	defer c.mu.Unlock()
	docs := c.docs
	c.docs = nil
	return docs
}

// oldestFetchSkip returns the earliest modified time among this run's failed
// fetches, or nil when every fetch succeeded.
func oldestFetchSkip(docs []syncerconnector.SourceDocument) *time.Time {
	var oldest time.Time
	for _, doc := range docs {
		if doc.UpdatedAt.IsZero() {
			continue
		}
		if oldest.IsZero() || doc.UpdatedAt.Before(oldest) {
			oldest = doc.UpdatedAt
		}
	}
	if oldest.IsZero() {
		return nil
	}
	return &oldest
}

// maxFetchRetryAttempts bounds how many consecutive runs keep re-selecting a
// document that fails to fetch. After the cap the entry is dropped: the
// document returns to normal window semantics and is selected again when its
// metadata changes, so a permanently denied path stops costing a fetch per task.
const maxFetchRetryAttempts = 3

// seedsRetries reports whether a connector re-selects documents listed in
// SyncRequest.RetrySources regardless of the window.
func seedsRetries(connector syncerconnector.Connector) bool {
	seedable, ok := connector.(syncerconnector.RetrySeedCapable)
	return ok && seedable.SeedsRetries()
}

// parseFetchRetrySet decodes the retry set stored on a task row. A malformed
// value is an error rather than an empty set: starting empty would advance the
// watermark past a document that still needs a retry.
func parseFetchRetrySet(raw string) ([]syncerconnector.RetrySource, error) {
	if raw == "" {
		return nil, nil
	}
	var sources []syncerconnector.RetrySource
	if err := json.Unmarshal([]byte(raw), &sources); err != nil {
		return nil, fmt.Errorf("decode fetch retry set: %w", err)
	}
	return sources, nil
}

// encodeFetchRetrySet serializes a retry set for the next task row. An empty
// set is stored as the empty string, which is how a cleared set round-trips.
func encodeFetchRetrySet(sources []syncerconnector.RetrySource) (string, error) {
	if len(sources) == 0 {
		return "", nil
	}
	encoded, err := json.Marshal(sources)
	if err != nil {
		return "", fmt.Errorf("encode fetch retry set: %w", err)
	}
	return string(encoded), nil
}

// nextFetchRetrySet returns the set for the next task: exactly the documents
// that failed this run, with the consecutive-failure count incremented. A
// document that recovered, disappeared, or exhausted maxFetchRetryAttempts
// drops out.
func nextFetchRetrySet(previous []syncerconnector.RetrySource, failed []syncerconnector.SourceDocument) []syncerconnector.RetrySource {
	counts := make(map[string]int, len(previous))
	for _, source := range previous {
		counts[source.SourceID] = source.Failures
	}
	next := make([]syncerconnector.RetrySource, 0, len(failed))
	seen := make(map[string]struct{}, len(failed))
	for _, doc := range failed {
		if doc.SourceID == "" {
			continue
		}
		if _, duplicate := seen[doc.SourceID]; duplicate {
			continue
		}
		seen[doc.SourceID] = struct{}{}
		failures := counts[doc.SourceID] + 1
		if failures > maxFetchRetryAttempts {
			continue
		}
		next = append(next, syncerconnector.RetrySource{
			SourceID:    doc.SourceID,
			UpdatedAt:   doc.UpdatedAt,
			SizeBytes:   doc.SizeBytes,
			Fingerprint: doc.Fingerprint,
			Failures:    failures,
		})
	}
	sort.Slice(next, func(i, j int) bool { return next[i].SourceID < next[j].SourceID })
	return next
}

func (r *SyncRunner) prepareCheckpoint(ctx context.Context, taskContext dao.SyncTaskContext, windowStart *time.Time, windowEnd time.Time) (syncerconnector.SyncCheckpointState, error) {
	state, err := r.checkpoints.LoadSyncCheckpoint(ctx, taskContext.Task.ID)
	if err != nil {
		return syncerconnector.SyncCheckpointState{}, err
	}
	// An unscoped drive cursor cannot certify the selected folders. Start a
	// fresh window even when the old task had exhausted its restart budget.
	if state != nil && taskContext.Connector.Source == "sharepoint" && state.Checkpoint != nil && strings.HasPrefix(state.Checkpoint.Cursor, "sharepoint_drive_") {
		state = nil
	}
	if state != nil && !state.WindowEnd.IsZero() && state.TaskID == taskContext.Task.ID && state.ConnectorID == taskContext.Connector.ID && state.KBID == taskContext.Knowledgebase.ID {
		return r.reconcileExistingCheckpoint(ctx, taskContext, state)
	}
	// if checkpoint is not exist
	initial := syncerconnector.SyncCheckpointState{
		Version:        1,
		TaskID:         taskContext.Task.ID,
		ConnectorID:    taskContext.Connector.ID,
		ConfigRevision: taskContext.Connector.ConfigRevision,
		KBID:           taskContext.Knowledgebase.ID,
		WindowStart:    windowStart,
		WindowEnd:      windowEnd,
		NextCommitSeq:  1,
	}
	if err = r.checkpoints.SaveSyncCheckpoint(ctx, taskContext.Task.ID, initial); err != nil {
		return syncerconnector.SyncCheckpointState{}, err
	}
	return initial, nil
}

func (r *SyncRunner) reconcileExistingCheckpoint(ctx context.Context, taskContext dao.SyncTaskContext, state *syncerconnector.SyncCheckpointState) (syncerconnector.SyncCheckpointState, error) {
	// A receipt-only scan may have skipped earlier edits. Migrate once
	// in the same window without consuming or replenishing anchor retries.
	if taskContext.Connector.Source == "outlook" && syncerconnector.IsReceiptOnlyOutlookCheckpoint(state.Checkpoint) {
		state.ConfigRevision = taskContext.Connector.ConfigRevision
		if err := r.clearCheckpointProgress(ctx, taskContext.Task.ID, state); err != nil {
			return syncerconnector.SyncCheckpointState{}, err
		}
	} else if state.ConfigRevision != taskContext.Connector.ConfigRevision {
		if state.RestartCount >= r.config.MaxAnchorRestartCount {
			return syncerconnector.SyncCheckpointState{}, fmt.Errorf("connector configuration changed beyond checkpoint restart limit")
		}
		state.ConfigRevision = taskContext.Connector.ConfigRevision
		if err := r.resetCheckpointForRestart(ctx, taskContext.Task.ID, state); err != nil {
			return syncerconnector.SyncCheckpointState{}, err
		}
	}
	if state.Version == 0 {
		state.Version = 1
	}
	if state.NextCommitSeq == 0 {
		state.NextCommitSeq = 1
	}
	return *state, nil
}

func statsFromCheckpointState(state syncerconnector.SyncCheckpointState) service.SyncStats {
	return service.SyncStats{
		Added:      state.Added,
		Updated:    state.Updated,
		Skipped:    state.Skipped,
		ErrorCount: state.ErrorCount,
		ErrorMsg:   state.ErrorMsg,
	}
}

// applyStatsToCheckpointState store checkpoint's state data
func applyStatsToCheckpointState(state *syncerconnector.SyncCheckpointState, stats service.SyncStats) {
	state.Added = stats.Added
	state.Updated = stats.Updated
	state.Skipped = stats.Skipped
	state.ErrorCount = stats.ErrorCount
	state.ErrorMsg = stats.ErrorMsg
}

// submitBatch submits one source batch as one BatchJob.
func (r *SyncRunner) submitBatch(ctx context.Context, taskContext dao.SyncTaskContext, sourceType string, session syncerconnector.SyncSession, batch syncerconnector.SyncBatch) (pendingBatchResult, error) {
	fetchSkips := &fetchSkipCollector{}
	resultChan, err := r.queue.submit(ctx, func(jobCtx context.Context) (service.SyncStats, error) {
		var stats service.SyncStats
		var skipped []syncerconnector.SourceDocument
		var err error
		runBatchWithSyncPriority(taskContext.Connector.Source, func() {
			stats, skipped, err = r.processDocuments(jobCtx, taskContext, sourceType, session, batch.Documents)
		})
		fetchSkips.add(skipped)
		message := fmt.Sprintf("Batch of %d files: %d added, %d updated, %d skipped", len(batch.Documents), stats.Added, stats.Updated, stats.Skipped)
		if err != nil {
			message = "[WARN] Batch encountered a processing error. " + message
		} else {
			message += fmt.Sprintf(", %d errors", stats.ErrorCount)
			if stats.ErrorCount > 0 {
				message = "[WARN] " + message
			}
		}
		recordTaskEvent(taskContext.Task.ID, dao.EventTypeMessage, "batch", message)
		return stats, err
	}, batch.Checkpoint)
	if err != nil {
		return pendingBatchResult{}, err
	}
	return pendingBatchResult{results: resultChan, fetchSkips: fetchSkips}, nil
}

// cloneSyncCheckpoint safe clone
func cloneSyncCheckpoint(checkpoint *syncerconnector.SyncCheckpoint) *syncerconnector.SyncCheckpoint {
	if checkpoint == nil {
		return nil
	}
	clone := &syncerconnector.SyncCheckpoint{
		Cursor:   checkpoint.Cursor,
		SourceID: checkpoint.SourceID,
	}
	if checkpoint.UpdatedAt != nil {
		updatedAt := *checkpoint.UpdatedAt
		clone.UpdatedAt = &updatedAt
	}
	return clone
}

// processDocuments
func (r *SyncRunner) processDocuments(ctx context.Context, taskContext dao.SyncTaskContext, sourceType string, session syncerconnector.SyncSession, documents []syncerconnector.SourceDocument) (service.SyncStats, []syncerconnector.SourceDocument, error) {
	stats := service.SyncStats{}
	fetchSkipped := make([]syncerconnector.SourceDocument, 0)

	var firstErr error
	lastCancelCheck := time.Time{}
	for _, sourceDocument := range documents {
		if err := ctx.Err(); err != nil {
			return stats, fetchSkipped, err
		}
		if lastCancelCheck.IsZero() || time.Since(lastCancelCheck) >= syncCancelCheckInterval {
			if err := checkTaskCanceled(r.taskDAO, ctx, taskContext.Task.ID); err != nil {
				return stats, fetchSkipped, err
			}
			lastCancelCheck = time.Now()
		}
		localProgressFileStart(taskContext, sourceDocument)
		result, err := r.processDocumentWithRetry(ctx, taskContext, sourceType, session, sourceDocument)
		if err != nil {
			// A file whose type the parser cannot read is skipped, never fatal.
			// Failing the task here is what leaves a folder half-indexed: every
			// retry stops at the same file, so the files after it are never
			// added and later changes are never picked up.
			if errors.Is(err, service.ErrUnsupportedDocumentType) {
				stats.Skipped++
				recordTaskEvent(taskContext.Task.ID, dao.EventTypeMessage, "file",
					"[WARN] Skipped unsupported file "+sourceDocumentName(sourceDocument)+": "+err.Error())
				recordLocalSyncSkip(taskContext, sourceDocument, "unsupported", err)
				localProgressFileDone(taskContext, sourceDocument, service.DocumentUpsertResult{}, err)
				continue
			}
			if errors.Is(err, service.ErrSourceDocumentTooLarge) {
				stats.Skipped++
				recordTaskEvent(taskContext.Task.ID, dao.EventTypeMessage, "file",
					"[WARN] Skipped oversized file "+sourceDocumentName(sourceDocument)+": "+err.Error())
				recordLocalSyncSkip(taskContext, sourceDocument, "oversized", err)
				localProgressFileDone(taskContext, sourceDocument, service.DocumentUpsertResult{}, err)
				continue
			}
			if errors.Is(err, service.ErrInvalidDocumentParser) {
				stats.Skipped++
				recordTaskEvent(taskContext.Task.ID, dao.EventTypeMessage, "file",
					"[WARN] Skipped document with invalid parser "+sourceDocumentName(sourceDocument)+": "+err.Error())
				recordLocalSyncSkip(taskContext, sourceDocument, "invalid_parser", err)
				localProgressFileDone(taskContext, sourceDocument, service.DocumentUpsertResult{}, err)
				continue
			}
			if isTransientSyncReadErr(err) {
				// File changed while its bytes were being read (desktop torn-read
				// guard): skip this revision and let the next scan re-read it.
				stats.Skipped++
				localProgressFileDone(taskContext, sourceDocument, service.DocumentUpsertResult{}, err)
				continue
			}
			localProgressFileDone(taskContext, sourceDocument, service.DocumentUpsertResult{}, err)
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		localProgressFileDone(taskContext, sourceDocument, result, nil)
		stats.AddResult(result)
		recordTaskEvent(taskContext.Task.ID, dao.EventTypeMessage, "file", "File "+result.DocID+" "+result.Action)
		if result.FetchSkipped {
			fetchSkipped = append(fetchSkipped, sourceDocument)
		}
	}
	return stats, fetchSkipped, firstErr
}

// sourceDocumentName names a source file in task events. The path inside the
// source wins when there is one, so two files sharing a base name stay
// distinguishable.
func sourceDocumentName(document syncerconnector.SourceDocument) string {
	if locator := strings.TrimSpace(document.Locator); locator != "" {
		return locator
	}
	return document.SemanticIdentifier
}

// processDocumentWithRetry retries transient item failures.
func (r *SyncRunner) processDocumentWithRetry(ctx context.Context, taskContext dao.SyncTaskContext, sourceType string, session syncerconnector.SyncSession, sourceDocument syncerconnector.SourceDocument) (service.DocumentUpsertResult, error) {
	var lastErr error
	for attempt := 1; attempt <= r.config.ItemRetryCount; attempt++ {
		if err := ctx.Err(); err != nil {
			return service.DocumentUpsertResult{}, err
		}
		result, err := r.processDocument(ctx, taskContext, sourceType, session, sourceDocument)
		if err == nil {
			return result, nil
		}

		lastErr = err
		if !service.IsRetryable(err) || attempt == r.config.ItemRetryCount {
			break
		}

		shift := attempt - 1
		if shift > 30 {
			shift = 30
		}
		delay := r.config.ItemRetryBaseDelay * time.Duration(1<<shift)
		if delay < 0 {
			delay = time.Hour
		}
		if jitterMax := r.config.ItemRetryBaseDelay / 2; jitterMax > 0 {
			delay += time.Duration(rand.Int63n(int64(jitterMax)))
		}

		recordTaskEvent(taskContext.Task.ID, dao.EventTypeMessage, "file", fmt.Sprintf("[WARN] Retrying file operation after attempt %d in %s", attempt, delay))
		select {
		case <-ctx.Done():
			return service.DocumentUpsertResult{}, ctx.Err()
		case <-time.After(delay):
		}
	}
	return service.DocumentUpsertResult{}, lastErr
}

// processDocument resolves IDs, skips unchanged fingerprints, fetches blobs, and upserts.
func (r *SyncRunner) processDocument(ctx context.Context, taskContext dao.SyncTaskContext, sourceType string, session syncerconnector.SyncSession, sourceDocument syncerconnector.SourceDocument) (_ service.DocumentUpsertResult, err error) {
	stage := "resolve file identity"
	var docID string
	defer func() {
		if err == nil {
			return
		}
		message := "[ERROR] Could not " + stage
		if docID != "" {
			message += " (" + docID + ")"
		}
		recordTaskEvent(taskContext.Task.ID, dao.EventTypeMessage, "file", message)
	}()
	identityPolicy := service.SyncIdentityPolicyFromContext(ctx)
	var resolved service.ResolvedDocumentID
	if identityPolicy != nil {
		resolved, err = identityPolicy.Resolve(ctx, sourceDocument.SourceID)
	} else {
		resolved, err = r.idResolver.Resolve(ctx, taskContext.Knowledgebase.ID, taskContext.Connector.ID, sourceType, sourceDocument.SourceID)
	}
	if err != nil {
		return service.DocumentUpsertResult{}, err
	}
	docID = resolved.DocID
	if r.deleter != nil {
		for _, obsoleteID := range resolved.ObsoleteIDs {
			if err := r.deleter.DeleteDocument(service.WithDeletionScope(ctx, taskContext), obsoleteID); err != nil {
				return service.DocumentUpsertResult{}, fmt.Errorf("delete obsolete document %s: %w", obsoleteID, err)
			}
		}
	}
	// The stored fingerprint is the cheap source revision when the document has
	// one (zero-copy sources), and the content hash otherwise, which is exactly
	// what every source compared before revision tracking existed. The address
	// is part of the comparison so a rename at the same revision becomes a
	// move, not a re-parse.
	stored := resolved.StoredRevision
	if stored == "" {
		stored = resolved.StoredFingerprint
	}
	if sourceDocument.Fingerprint != "" && stored == sourceDocument.Fingerprint && resolved.StoredLocator == sourceDocument.Locator &&
		(resolved.StoredRevision == "" || resolved.StoredFingerprint == resolved.StoredRevision) {
		if identityPolicy == nil {
			// For a reference document the revision matches the source but the
			// fingerprint column is the acknowledgement that file maintenance and
			// parse preparation finished. A crash before that must not skip the sink.
			return service.DocumentUpsertResult{DocID: resolved.DocID, Action: service.DocumentActionSkipped}, nil
		}
		if skipper, ok := identityPolicy.(service.UnchangedSkipper); ok && skipper.CanSkipUnchanged(sourceDocument, resolved) {
			return service.DocumentUpsertResult{DocID: resolved.DocID, Action: service.DocumentActionSkipped}, nil
		}
	}

	if len(sourceDocument.Blob) == 0 && sourceDocument.FetchRef != nil {
		stage = "fetch file contents"
		fetcher, ok := session.(syncerconnector.Fetcher)
		if !ok {
			return service.DocumentUpsertResult{}, fmt.Errorf("connector session cannot fetch %s", sourceDocument.FetchRef.Key)
		}
		blob, err := fetcher.Fetch(ctx, *sourceDocument.FetchRef)
		if errors.Is(err, syncerconnector.ErrDocumentIneligible) {
			// Nothing about this file can change until the file itself does,
			// and a change carries a new modified time into the next listing
			// window. Holding the watermark behind it would instead re-list
			// every later file on every poll.
			return service.DocumentUpsertResult{DocID: resolved.DocID, Action: service.DocumentActionSkipped}, nil
		}
		if errors.Is(err, syncerconnector.ErrDocumentSkipped) {
			// FetchSkipped keeps this run's watermark behind the document so a
			// later sync still lists it; see oldestFetchSkip.
			return service.DocumentUpsertResult{DocID: resolved.DocID, Action: service.DocumentActionSkipped, FetchSkipped: true}, nil
		}
		if err != nil {
			return service.DocumentUpsertResult{}, err
		}
		sourceDocument.Blob = blob
	}

	stage = "save file"
	return r.sink.Upsert(ctx, service.DocumentUpsertInput{
		TaskContext:    taskContext,
		SourceType:     sourceType,
		DocumentID:     resolved.DocID,
		LegacyID:       resolved.LegacyID,
		NewID:          resolved.NewID,
		SourceDocument: sourceDocument,
		AutoParse:      taskContext.Connector2Kb.AutoParse != "0",
		IdentityPolicy: identityPolicy,
		ImportMode:     taskContext.Connector2Kb.ImportMode,
	})
}

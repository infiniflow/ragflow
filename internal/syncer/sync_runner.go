//
// Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
//

package syncer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"net"
	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/service"
	syncerconnector "ragflow/internal/syncer/connector"
	"strings"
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
	queue       *SyncJobQueue
	checkpoints SyncCheckpointStore
}

// NewSyncRunner creates a SYNC runner.
func NewSyncRunner(config SyncRunnerConfig, taskDAO *dao.SyncTaskDAO, taskService *service.SyncTaskService, sink service.DocumentSink, idResolver *service.DocumentIDResolver, queue *SyncJobQueue, checkpoints SyncCheckpointStore) *SyncRunner {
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
	return &SyncRunner{config: config, taskDAO: taskDAO, taskService: taskService, sink: sink, idResolver: idResolver, queue: queue, checkpoints: checkpoints}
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
	storedDeferred, err := r.loadDeferredSources(ctx, taskContext)
	if err != nil {
		recordTaskEvent(taskContext.Task.ID, dao.EventTypeMessage, "sync", "[ERROR] Could not load deferred sync sources")
		return "", err
	}
	// A retried task restores the failures committed with its cursor as well as
	// the ones the last completed poll stored. They only drive selection: what
	// gets stored next is this poll's own failures, so a source that recovered
	// is retired instead of being selected again on every poll.
	deferredSources, tooManyDeferred := mergeDeferredSources(checkpointState.Deferred, storedDeferred)
	if tooManyDeferred {
		recordTaskEvent(taskContext.Task.ID, dao.EventTypeMessage, "sync", "[ERROR] Deferred sync sources exceed the supported limit")
		return "", fmt.Errorf("deferred sources for connector %s exceed the %d-source limit", taskContext.Connector.ID, deferredSourceLimit)
	}
	pollFailures := []string{}
	session, err := r.openSyncSession(ctx, taskContext, sourceType, fingerprints, &checkpointState, connector, deferredSources)
	if err != nil {
		return "", err
	}
	defer func() {
		if session != nil {
			_ = session.Close()
		}
	}()

	// prepare sourceType, waterline, stats, resultChan
	if checkpointState.Checkpoint != nil {
		recordTaskEvent(taskContext.Task.ID, dao.EventTypeMessage, "checkpoint", "Resuming from saved checkpoint")
	}
	stats := statsFromCheckpointState(checkpointState) // count `add`, `updated`, `skipped`
	batchLimit := 0
	if limiter, ok := session.(syncerconnector.BatchLimiter); ok {
		batchLimit = limiter.MaxOutstandingBatches()
	}
	batches := make([]batchJob, 0)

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
			if err = r.collectResults(ctx, taskContext.Task.ID, batches, &checkpointState, &stats, &pollFailures); err != nil {
				return "", err
			}
			if errors.Is(nextErr, syncerconnector.ErrSyncResumeInvalid) {
				if checkpointState.RestartCount >= r.config.MaxAnchorRestartCount {
					return "", nextErr
				}
				_ = session.Close()
				session = nil
				batches = nil
				session, err = r.restartSyncSession(ctx, taskContext, sourceType, fingerprints, &checkpointState, connector, deferredSources)
				if err != nil {
					return "", err
				}
				stats = service.SyncStats{}
				continue
			}
			return "", nextErr
		}

		// Keep at most batchLimit batches outstanding for a session that asks
		// for a bound, draining the oldest first so its worker is released
		// before the next batch is queued.
		if batchLimit > 0 && len(batches) >= batchLimit {
			if err = r.collectResults(ctx, taskContext.Task.ID, batches[:1], &checkpointState, &stats, &pollFailures); err != nil {
				return "", err
			}
			batches = batches[1:]
		}

		// a batch, a syncJob
		job, err := r.submitBatch(ctx, taskContext, sourceType, session, batch)
		if err != nil {
			recordTaskEvent(taskContext.Task.ID, dao.EventTypeMessage, "batch", "[ERROR] Could not queue file batch")
			return "", err
		}
		batches = append(batches, job)
	}

	if err = r.collectResults(ctx, taskContext.Task.ID, batches, &checkpointState, &stats, &pollFailures); err != nil {
		return "", err
	}

	if err := checkTaskCanceled(r.taskDAO, ctx, taskContext.Task.ID); err != nil {
		return "", err
	}
	// Persist this poll's failures before the window advances. A failed write
	// fails the poll, so the sources stay inside the window and are retried
	// instead of disappearing with the old checkpoint.
	if err := r.saveDeferredSources(ctx, taskContext, pollFailures); err != nil {
		recordTaskEvent(taskContext.Task.ID, dao.EventTypeMessage, "sync", "[ERROR] Could not save deferred sync sources")
		return "", err
	}
	nextTaskID, err := r.taskService.CompleteSync(ctx, taskContext, checkpointState.WindowEnd, stats)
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

func (r *SyncRunner) openSyncSession(ctx context.Context, taskContext dao.SyncTaskContext, sourceType string, fingerprints map[string]string, checkpointState *syncerconnector.SyncCheckpointState, connector syncerconnector.Connector, deferred []string) (syncerconnector.SyncSession, error) {
	session, err := connector.OpenSync(ctx, syncerconnector.SyncRequest{
		TaskID:        taskContext.Task.ID,
		ConnectorID:   taskContext.Connector.ID,
		KBID:          taskContext.Knowledgebase.ID,
		SourceType:    sourceType,
		Fingerprints:  fingerprints,
		FromBeginning: checkpointState.WindowStart == nil,
		WindowStart:   checkpointState.WindowStart,
		WindowEnd:     checkpointState.WindowEnd,
		Resume:        checkpointState.Checkpoint,
		Deferred:      deferred,
	})
	if err != nil {
		if errors.Is(err, syncerconnector.ErrSyncResumeInvalid) && checkpointState.RestartCount < r.config.MaxAnchorRestartCount {
			restartErr := r.resetCheckpointForRestart(ctx, taskContext.Task.ID, checkpointState)
			if restartErr != nil {
				return nil, restartErr
			}
			return r.openSyncSession(ctx, taskContext, sourceType, fingerprints, checkpointState, connector, deferred)
		}
		recordTaskEvent(taskContext.Task.ID, dao.EventTypeMessage, "sync", "[ERROR] Could not open sync source scan")
		return nil, err
	}
	return session, nil
}

func (r *SyncRunner) restartSyncSession(ctx context.Context, taskContext dao.SyncTaskContext, sourceType string, fingerprints map[string]string, checkpointState *syncerconnector.SyncCheckpointState, connector syncerconnector.Connector, deferred []string) (syncerconnector.SyncSession, error) {
	if err := r.resetCheckpointForRestart(ctx, taskContext.Task.ID, checkpointState); err != nil {
		return nil, err
	}
	return r.openSyncSession(ctx, taskContext, sourceType, fingerprints, checkpointState, connector, deferred)
}

// resetCheckpointForRestart discards committed progress and restarts the same
// source window when the resume anchor is no longer valid.
func (r *SyncRunner) resetCheckpointForRestart(ctx context.Context, taskID string, checkpointState *syncerconnector.SyncCheckpointState) error {
	recordTaskEvent(taskID, dao.EventTypeSystem, "checkpoint", "[WARN] Saved checkpoint is no longer valid. Restarting the source scan")
	checkpointState.RestartCount++
	checkpointState.Checkpoint = nil
	checkpointState.NextCommitSeq = 1
	checkpointState.Added = 0
	checkpointState.Updated = 0
	checkpointState.Skipped = 0
	checkpointState.ErrorCount = 0
	checkpointState.ErrorMsg = ""
	return r.checkpoints.SaveSyncCheckpoint(ctx, taskID, *checkpointState)
}

func (r *SyncRunner) collectResults(ctx context.Context, taskID string, batches []batchJob, checkpointState *syncerconnector.SyncCheckpointState, stats *service.SyncStats, deferred *[]string) error {
	var firstErr error
	for _, batch := range batches {
		var jobResult syncJobResult
		select {
		case <-ctx.Done():
			return ctx.Err()
		case jobResult = <-batch.results:
		}
		stats.Add(jobResult.stats)
		if batch.deferred != nil {
			*deferred = append(*deferred, *batch.deferred...)
		}
		if jobResult.err != nil && firstErr == nil {
			firstErr = jobResult.err
		}
		if firstErr == nil && jobResult.checkpoint != nil {
			checkpointState.Checkpoint = cloneSyncCheckpoint(jobResult.checkpoint)
			checkpointState.NextCommitSeq++
			applyStatsToCheckpointState(checkpointState, *stats)
			// The cursor and this poll's failures are committed together, so a
			// later batch that fails cannot advance past a deferred source.
			merged, tooMany := mergeDeferredSources(checkpointState.Deferred, *deferred)
			if tooMany {
				return fmt.Errorf("deferred sources exceed the %d-source limit", deferredSourceLimit)
			}
			checkpointState.Deferred = merged
			if err := r.checkpoints.SaveSyncCheckpoint(ctx, taskID, *checkpointState); err != nil {
				recordTaskEvent(taskID, dao.EventTypeMessage, "checkpoint", "[ERROR] Could not save sync checkpoint")
				return err
			}
		}
	}
	if firstErr != nil {
		return firstErr
	}
	return nil
}

func (r *SyncRunner) prepareCheckpoint(ctx context.Context, taskContext dao.SyncTaskContext, windowStart *time.Time, windowEnd time.Time) (syncerconnector.SyncCheckpointState, error) {
	state, err := r.checkpoints.LoadSyncCheckpoint(ctx, taskContext.Task.ID)
	if err != nil {
		return syncerconnector.SyncCheckpointState{}, err
	}
	if state != nil && !state.WindowEnd.IsZero() && state.TaskID == taskContext.Task.ID && state.ConnectorID == taskContext.Connector.ID && state.KBID == taskContext.Knowledgebase.ID {
		if state.Version == 0 {
			state.Version = 1
		}
		if state.NextCommitSeq == 0 {
			state.NextCommitSeq = 1
		}
		return *state, nil
	}
	// if checkpoint is not exist
	initial := syncerconnector.SyncCheckpointState{
		Version:       1,
		TaskID:        taskContext.Task.ID,
		ConnectorID:   taskContext.Connector.ID,
		KBID:          taskContext.Knowledgebase.ID,
		WindowStart:   windowStart,
		WindowEnd:     windowEnd,
		NextCommitSeq: 1,
	}
	if err = r.checkpoints.SaveSyncCheckpoint(ctx, taskContext.Task.ID, initial); err != nil {
		return syncerconnector.SyncCheckpointState{}, err
	}
	return initial, nil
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
func (r *SyncRunner) submitBatch(ctx context.Context, taskContext dao.SyncTaskContext, sourceType string, session syncerconnector.SyncSession, batch syncerconnector.SyncBatch) (batchJob, error) {
	var deferred []string
	resultChan, err := r.queue.submit(ctx, func(jobCtx context.Context) (service.SyncStats, error) {
		stats, batchDeferred, err := r.processDocuments(jobCtx, taskContext, sourceType, session, batch.Documents)
		// Read by collectResults only after the result channel hands over, so the
		// write is ordered by that receive.
		deferred = batchDeferred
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
		return batchJob{}, err
	}
	return batchJob{results: resultChan, deferred: &deferred}, nil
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
func (r *SyncRunner) processDocuments(ctx context.Context, taskContext dao.SyncTaskContext, sourceType string, session syncerconnector.SyncSession, documents []syncerconnector.SourceDocument) (service.SyncStats, []string, error) {
	stats := service.SyncStats{}

	var deferred []string
	var firstErr error
	lastCancelCheck := time.Time{}
	for _, sourceDocument := range documents {
		if err := ctx.Err(); err != nil {
			return stats, deferred, err
		}
		if lastCancelCheck.IsZero() || time.Since(lastCancelCheck) >= syncCancelCheckInterval {
			if err := checkTaskCanceled(r.taskDAO, ctx, taskContext.Task.ID); err != nil {
				return stats, deferred, err
			}
			lastCancelCheck = time.Now()
		}
		result, err := r.processDocumentWithRetry(ctx, taskContext, sourceType, session, sourceDocument)
		if err != nil {
			// A document whose body could not be fetched is deferred to a later
			// poll instead of failing the run, so the schedule keeps advancing
			// and healthy files still sync.
			// Only a session that reselects by ID may defer: for any other
			// connector the next query would not return the source again, so
			// the failure has to fail the task.
			var fetchErr *fetchFailure
			if errors.As(err, &fetchErr) && sessionReselectsDeferred(session) {
				stats.ErrorCount++
				deferred = append(deferred, sourceDocument.SourceID)
				recordTaskEvent(taskContext.Task.ID, dao.EventTypeMessage, "file", "[WARN] Deferred "+sourceDocument.SourceID+" to a later poll")
				continue
			}
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		stats.AddResult(result)
		recordTaskEvent(taskContext.Task.ID, dao.EventTypeMessage, "file", "File "+result.DocID+" "+result.Action)
	}
	return stats, deferred, firstErr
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

// isTransientFetchError reports whether a fetch error looks transient: an
// explicit Temporary() classification (such as a 429 or 5xx response) or a
// network timeout.
func isTransientFetchError(err error) bool {
	var transient interface{ Temporary() bool }
	if errors.As(err, &transient) && transient.Temporary() {
		return true
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		return netErr.Timeout()
	}
	return false
}

// retryableFetchError wraps a transient fetch failure so the per-document
// retry loop retries it; permanent failures pass through unchanged and stop
// after the first attempt.
func retryableFetchError(err error) error {
	if err == nil || service.IsRetryable(err) {
		return err
	}
	if isTransientFetchError(err) {
		return &service.RetryableError{Err: err}
	}
	return err
}

// fetchFailure marks a document whose body could not be fetched. It keeps the
// underlying classification, so a transient failure still retries, and lets the
// batch defer the document to a later poll instead of failing the task.
type fetchFailure struct{ err error }

func (f *fetchFailure) Error() string { return f.err.Error() }

func (f *fetchFailure) Unwrap() error { return f.err }

// batchJob is one queued batch: its result channel plus the deferred source IDs
// the batch collected, read only after the channel hands over.
type batchJob struct {
	results  <-chan syncJobResult
	deferred *[]string
}

// deferredSyncKey is the checkpoint-store key that keeps a connector's deferred
// sources between polls. It is deliberately not the task ID: Run deletes the
// task checkpoint when a poll completes and the deferred list has to outlive it.
//
// The store keeps every key in JetStream, which allows only [A-Za-z0-9_-] inside
// a dot-separated token. Connector and knowledge-base IDs are opaque, so each is
// reduced to one token and, when that reduction changed it, tagged with a hash of
// the original ID so two IDs can never share a key.
func deferredSyncKey(taskContext dao.SyncTaskContext) string {
	return deferredKeyPrefix +
		checkpointKeyToken(taskContext.Connector.ID) + "." +
		checkpointKeyToken(taskContext.Knowledgebase.ID)
}

const (
	// deferredKeyPrefix marks a checkpoint-store entry that holds deferred sources.
	deferredKeyPrefix = "deferred."
	// deferredSourceLimit bounds one connector's deferred set well under the
	// store's 1 MiB value limit. A poll that would exceed it fails instead of
	// dropping sources.
	deferredSourceLimit = 4096
)

// checkpointKeyToken renders an opaque ID as a single JetStream key token.
func checkpointKeyToken(id string) string {
	if isCheckpointKeyToken(id) {
		return id
	}
	sum := sha256.Sum256([]byte(id))
	return sanitizeCheckpointKeyToken(id) + "-" + hex.EncodeToString(sum[:4])
}

// isCheckpointKeyToken reports whether value is already a valid key token.
func isCheckpointKeyToken(value string) bool {
	if value == "" {
		return false
	}
	for _, r := range value {
		if !isCheckpointKeyRune(r) {
			return false
		}
	}
	return true
}

// sanitizeCheckpointKeyToken replaces every rune the store rejects with '-'.
func sanitizeCheckpointKeyToken(id string) string {
	var b strings.Builder
	for _, r := range id {
		if isCheckpointKeyRune(r) {
			b.WriteRune(r)
			continue
		}
		b.WriteByte('-')
	}
	if b.Len() == 0 {
		b.WriteByte('-')
	}
	return b.String()
}

// isCheckpointKeyRune reports whether r may appear in a key token.
func isCheckpointKeyRune(r rune) bool {
	return r == '-' || r == '_' ||
		(r >= '0' && r <= '9') ||
		(r >= 'a' && r <= 'z') ||
		(r >= 'A' && r <= 'Z')
}

// mergeDeferredSources returns the deduplicated union of the deferred source IDs,
// in first-seen order, and reports whether the result exceeds the set limit.
func mergeDeferredSources(groups ...[]string) ([]string, bool) {
	seen := make(map[string]struct{})
	merged := make([]string, 0, len(groups))
	for _, group := range groups {
		for _, sourceID := range group {
			if sourceID == "" {
				continue
			}
			if _, ok := seen[sourceID]; ok {
				continue
			}
			seen[sourceID] = struct{}{}
			merged = append(merged, sourceID)
		}
	}
	return merged, len(merged) > deferredSourceLimit
}

// sessionReselectsDeferred reports whether a failed fetch from this session may
// be deferred to a later poll.
func sessionReselectsDeferred(session syncerconnector.SyncSession) bool {
	reselector, ok := session.(syncerconnector.DeferredSourceReselector)
	return ok && reselector.ReselectsDeferredSources()
}

// loadDeferredSources returns the source IDs a previous poll could not fetch.
func (r *SyncRunner) loadDeferredSources(ctx context.Context, taskContext dao.SyncTaskContext) ([]string, error) {
	state, err := r.checkpoints.LoadSyncCheckpoint(ctx, deferredSyncKey(taskContext))
	if err != nil || state == nil {
		return nil, err
	}
	return state.Deferred, nil
}

// saveDeferredSources replaces the stored list with the sources this poll could
// not fetch, so a source that recovered is dropped and a new one is remembered.
// The list is written before the poll window advances: if it cannot be written
// the caller fails the poll instead, which keeps every source inside the window
// and retries it rather than losing it.
func (r *SyncRunner) saveDeferredSources(ctx context.Context, taskContext dao.SyncTaskContext, deferred []string) error {
	merged, tooMany := mergeDeferredSources(deferred)
	if tooMany {
		return fmt.Errorf("deferred sources for connector %s exceed the %d-source limit", taskContext.Connector.ID, deferredSourceLimit)
	}
	key := deferredSyncKey(taskContext)
	if len(merged) == 0 {
		return r.checkpoints.DeleteSyncCheckpoint(context.WithoutCancel(ctx), key)
	}
	return r.checkpoints.SaveSyncCheckpoint(context.WithoutCancel(ctx), key, syncerconnector.SyncCheckpointState{
		Version:     1,
		ConnectorID: taskContext.Connector.ID,
		KBID:        taskContext.Knowledgebase.ID,
		Deferred:    merged,
	})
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
	resolved, err := r.idResolver.Resolve(ctx, taskContext.Knowledgebase.ID, taskContext.Connector.ID, sourceType, sourceDocument.SourceID)
	if err != nil {
		return service.DocumentUpsertResult{}, err
	}
	docID = resolved.DocID
	if sourceDocument.Fingerprint != "" && resolved.StoredFingerprint == sourceDocument.Fingerprint {
		return service.DocumentUpsertResult{DocID: resolved.DocID, Action: service.DocumentActionSkipped}, nil
	}

	if len(sourceDocument.Blob) == 0 && sourceDocument.FetchRef != nil {
		stage = "fetch file contents"
		fetcher, ok := session.(syncerconnector.Fetcher)
		if !ok {
			return service.DocumentUpsertResult{}, fmt.Errorf("connector session cannot fetch %s", sourceDocument.FetchRef.Key)
		}
		blob, err := fetcher.Fetch(ctx, *sourceDocument.FetchRef)
		if err != nil {
			return service.DocumentUpsertResult{}, &fetchFailure{err: retryableFetchError(err)}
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
	})
}

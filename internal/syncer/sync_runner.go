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
	"errors"
	"fmt"
	"io"
	"math/rand"
	"strings"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/service"
	syncerconnector "ragflow/internal/syncer/connector"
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
	session, err := r.openSyncSession(ctx, taskContext, sourceType, fingerprints, &checkpointState, connector)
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
	resultChans := make([]<-chan syncJobResult, 0)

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
			if err = r.collectResults(ctx, taskContext.Task.ID, resultChans, &checkpointState, &stats); err != nil {
				return "", err
			}
			if errors.Is(nextErr, syncerconnector.ErrSyncResumeInvalid) {
				if checkpointState.RestartCount >= r.config.MaxAnchorRestartCount {
					return "", nextErr
				}
				_ = session.Close()
				session = nil
				resultChans = nil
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
		resultChan, err := r.submitBatch(ctx, taskContext, sourceType, session, batch)
		if err != nil {
			recordTaskEvent(taskContext.Task.ID, dao.EventTypeMessage, "batch", "[ERROR] Could not queue file batch")
			return "", err
		}
		resultChans = append(resultChans, resultChan)
	}

	if err = r.collectResults(ctx, taskContext.Task.ID, resultChans, &checkpointState, &stats); err != nil {
		return "", err
	}

	if err := checkTaskCanceled(r.taskDAO, ctx, taskContext.Task.ID); err != nil {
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

func (r *SyncRunner) openSyncSession(ctx context.Context, taskContext dao.SyncTaskContext, sourceType string, fingerprints map[string]string, checkpointState *syncerconnector.SyncCheckpointState, connector syncerconnector.Connector) (syncerconnector.SyncSession, error) {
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
		ImportMode:    taskContext.Connector2Kb.ImportMode,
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
	checkpointState.Checkpoint = nil
	checkpointState.NextCommitSeq = 1
	checkpointState.Added = 0
	checkpointState.Updated = 0
	checkpointState.Skipped = 0
	checkpointState.ErrorCount = 0
	checkpointState.ErrorMsg = ""
	return r.checkpoints.SaveSyncCheckpoint(ctx, taskID, *checkpointState)
}

func (r *SyncRunner) collectResults(ctx context.Context, taskID string, resultChans []<-chan syncJobResult, checkpointState *syncerconnector.SyncCheckpointState, stats *service.SyncStats) error {
	var firstErr error
	for _, resultChan := range resultChans {
		var jobResult syncJobResult
		select {
		case <-ctx.Done():
			return ctx.Err()
		case jobResult = <-resultChan:
		}
		stats.Add(jobResult.stats)
		if jobResult.err != nil && firstErr == nil {
			firstErr = jobResult.err
		}
		if firstErr == nil && jobResult.checkpoint != nil {
			checkpointState.Checkpoint = cloneSyncCheckpoint(jobResult.checkpoint)
			checkpointState.NextCommitSeq++
			applyStatsToCheckpointState(checkpointState, *stats)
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
func (r *SyncRunner) submitBatch(ctx context.Context, taskContext dao.SyncTaskContext, sourceType string, session syncerconnector.SyncSession, batch syncerconnector.SyncBatch) (<-chan syncJobResult, error) {
	resultChan, err := r.queue.submit(ctx, func(jobCtx context.Context) (service.SyncStats, error) {
		stats, err := r.processDocuments(jobCtx, taskContext, sourceType, session, batch.Documents)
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
		return nil, err
	}
	return resultChan, nil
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
func (r *SyncRunner) processDocuments(ctx context.Context, taskContext dao.SyncTaskContext, sourceType string, session syncerconnector.SyncSession, documents []syncerconnector.SourceDocument) (service.SyncStats, error) {
	stats := service.SyncStats{}

	var firstErr error
	lastCancelCheck := time.Time{}
	for _, sourceDocument := range documents {
		if err := ctx.Err(); err != nil {
			return stats, err
		}
		if lastCancelCheck.IsZero() || time.Since(lastCancelCheck) >= syncCancelCheckInterval {
			if err := checkTaskCanceled(r.taskDAO, ctx, taskContext.Task.ID); err != nil {
				return stats, err
			}
			lastCancelCheck = time.Now()
		}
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
				continue
			}
			if errors.Is(err, service.ErrSourceDocumentTooLarge) {
				stats.Skipped++
				recordTaskEvent(taskContext.Task.ID, dao.EventTypeMessage, "file",
					"[WARN] Skipped oversized file "+sourceDocumentName(sourceDocument)+": "+err.Error())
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
	return stats, firstErr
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
	resolved, err := r.idResolver.Resolve(ctx, taskContext.Knowledgebase.ID, taskContext.Connector.ID, sourceType, sourceDocument.SourceID)
	if err != nil {
		return service.DocumentUpsertResult{}, err
	}
	docID = resolved.DocID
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
		// For a reference document the revision matches the source but the
		// fingerprint column is the acknowledgement that file maintenance and
		// parse preparation finished. A crash before that must not skip the sink.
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
		ImportMode:     taskContext.Connector2Kb.ImportMode,
	})
}

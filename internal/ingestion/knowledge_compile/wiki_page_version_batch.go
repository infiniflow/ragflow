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

package knowledge_compile

import (
	"context"
	"errors"
	"maps"
	"sync"
	"time"

	"go.uber.org/zap"

	"ragflow/internal/common"
	"ragflow/internal/entity"
	kccommon "ragflow/internal/ingestion/component/knowledge_compiler/common"
)

// artifactVersionBatch collects the wiki page changes one compile batch produces
// - the pages it wrote and the pages it deleted - so the batch closes as ONE
// dataset version instead of one per writer call.
//
// A regeneration is one act: a reader who restores that version must get every
// page it moved, whether the page was created, rewritten or retracted. Writing a
// version per writer call would show three entries for one compile and let a
// restore stop half way between them.
//
// The accumulator rides on the batch's context rather than on the writer: one
// writer serves every dataset, and batches for different datasets run on
// different goroutines.
type artifactVersionBatch struct {
	mu      sync.Mutex
	kb      string
	changes []entity.DatasetVersionChange
	// index maps an entry identity to its position, so a page the batch wrote and
	// then removed is stored once, as the removal.
	index map[string]int
	// rows are the dataset-level compiled rows the same batch wrote (entities,
	// relations, skill/nav rows, structure buckets, graph projections). They are
	// not pages - a page has its own commit history - but they belong to the same
	// regeneration, so they close under the same version: the version is what a
	// restore anchors them to, and it does not exist until the batch flushes.
	rows  []map[string]any
	rowAt map[string]int
	// removals are the dataset-level rows the batch retracted. An id that is both
	// written and retracted in one batch keeps only its last state (see add).
	removals []string
	removed  map[string]struct{}
	// Pending graph removals need the final version and the IDs still
	// absent after same-batch replacements.
	graphRemovals map[string]*structureRemoval
	// stagingRows are the document-level wiki pages and sections the batch
	// rewrote. They keep a chunk history of their own - a page belongs to its
	// document's chunks, not to the page commit chain - and they are stamped with
	// the version the batch closes, the same one the dataset-level rows take.
	stagingRows []artifactStagingRows
	// stagingRemovals are the document-level pages the batch retracted.
	stagingRemovals []artifactStagingRemoval
	// activeStates are the compile pointers the batch moved. They belong to the
	// same version as the pages they point at: a pointer recorded later than the
	// rows it names is invisible to a restore of that version, and a compile
	// without a pointer regenerates the whole document.
	activeStates []kccommon.WikiMapActiveState
}

// artifactStagingRows is one document's worth of wiki rows waiting for the version
// its batch closes.
type artifactStagingRows struct {
	datasetID   string
	documentID  string
	embeddingID string
	language    string
	rows        []map[string]any
}

// artifactStagingRemoval is one document's retracted pages, waiting for the same
// version.
type artifactStagingRemoval struct {
	datasetID  string
	documentID string
	ids        []string
}

type artifactVersionBatchKey struct{}

// artifactRegenVersionTimeout bounds the version write a batch closes with, so a
// wedged database cannot stall the worker that is flushing it.
const artifactRegenVersionTimeout = 30 * time.Second

// withArtifactVersionBatch attaches a fresh accumulator to ctx for dataset kb and
// returns the flush that closes it.
//
// The flush is deferred rather than called on the success path: a batch that
// fails half way has already written the pages it got to, and by the time the
// batch is retried the engine holds their new bodies, so the diff that version
// describes is only readable now.
func withArtifactVersionBatch(ctx context.Context, kb string, guard func(context.Context, func() error) error) (context.Context, func() error) {
	batch := &artifactVersionBatch{
		kb:      kb,
		index:   make(map[string]int),
		rowAt:   make(map[string]int),
		removed: make(map[string]struct{}),
	}
	return context.WithValue(ctx, artifactVersionBatchKey{}, batch), func() error {
		// Pages already written need their history even on shutdown. Bound
		// both the lock acquisition and the writes by the same timeout.
		writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), artifactRegenVersionTimeout)
		defer cancel()
		batch.mu.Lock()
		needsLock := len(batch.graphRemovals) > 0
		batch.mu.Unlock()
		if guard != nil && needsLock {
			// A rebuild can revoke the claim after the last graph write.
			return guard(writeCtx, func() error { return batch.flush(writeCtx) })
		}
		return batch.flush(writeCtx)
	}
}

// recordArtifactPageChanges routes the page changes one writer call produced to
// the batch that owns them.
//
// A call outside any batch keeps a version of its own: the accumulation is what
// makes one compile one version, not a requirement on every caller.
func recordArtifactPageChanges(ctx context.Context, kb string, changes []entity.DatasetVersionChange) {
	if len(changes) == 0 {
		return
	}
	if batch, ok := ctx.Value(artifactVersionBatchKey{}).(*artifactVersionBatch); ok && batch != nil {
		batch.add(changes)
		return
	}
	writeArtifactRegenVersion(context.WithoutCancel(ctx), kb, changes)
}

// inArtifactVersionBatch reports whether ctx belongs to a compile batch. It is
// what tells a page retracted by the merge - part of the regeneration - from one
// removed because its document was deleted, which the document's own version
// already reports.
func inArtifactVersionBatch(ctx context.Context) bool {
	batch, ok := ctx.Value(artifactVersionBatchKey{}).(*artifactVersionBatch)
	return ok && batch != nil
}

// RecordWikiStagingChanges stages the document-level wiki rows one writer call
// produced for the version its compile batch will close, and reports whether it did.
//
// A caller outside a batch keeps its own path: it has no version to share, and the
// rows it writes still need one. Inside a batch, staging them here is what keeps the
// pages, their retractions and the compile pointer on a single version - a restore
// of that version then gets all three, instead of pages without the pointer that
// says which plan they came from.
func RecordWikiStagingChanges(ctx context.Context, datasetID, documentID, embeddingID, language string, rows []map[string]any) bool {
	batch, ok := ctx.Value(artifactVersionBatchKey{}).(*artifactVersionBatch)
	if !ok || batch == nil {
		return false
	}
	batch.addWikiStaging(datasetID, documentID, embeddingID, language, rows)
	return true
}

// RecordWikiStagingRemovals stages the document-level pages a merge retracted for
// the version its compile batch will close. It reports whether it did.
func RecordWikiStagingRemovals(ctx context.Context, datasetID, documentID string, ids []string) bool {
	batch, ok := ctx.Value(artifactVersionBatchKey{}).(*artifactVersionBatch)
	if !ok || batch == nil {
		return false
	}
	batch.addWikiStagingRemovals(datasetID, documentID, ids)
	return true
}

// RecordWikiActiveStates stages the compile pointers a merge moved for the version
// its compile batch will close. It reports whether it did.
func RecordWikiActiveStates(ctx context.Context, states []kccommon.WikiMapActiveState) bool {
	batch, ok := ctx.Value(artifactVersionBatchKey{}).(*artifactVersionBatch)
	if !ok || batch == nil {
		return false
	}
	batch.addWikiActiveStates(states)
	return true
}

func (b *artifactVersionBatch) add(changes []entity.DatasetVersionChange) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, change := range changes {
		key := change.Entity + "\x00" + change.DocID
		if at, exists := b.index[key]; exists {
			b.changes[at] = change
			continue
		}
		b.index[key] = len(b.changes)
		b.changes = append(b.changes, change)
	}
}

// addWikiStaging rows the document-level pages one writer call rewrote into this
// batch, so they land on the version the batch closes rather than on the version
// of the edit that scheduled the compile.
func (b *artifactVersionBatch) addWikiStaging(datasetID, documentID, embeddingID, language string, rows []map[string]any) {
	if len(rows) == 0 {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.stagingRows = append(b.stagingRows, artifactStagingRows{
		datasetID:   datasetID,
		documentID:  documentID,
		embeddingID: embeddingID,
		language:    language,
		rows:        append([]map[string]any(nil), rows...),
	})
}

// addWikiStagingRemovals routes the document-level pages a merge retracted to the
// batch, under the same version as the pages it rewrote.
func (b *artifactVersionBatch) addWikiStagingRemovals(datasetID, documentID string, ids []string) {
	if len(ids) == 0 {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.stagingRemovals = append(b.stagingRemovals, artifactStagingRemoval{
		datasetID:  datasetID,
		documentID: documentID,
		ids:        append([]string(nil), ids...),
	})
}

// addWikiActiveStates routes the compile pointers a merge moved to the batch.
func (b *artifactVersionBatch) addWikiActiveStates(states []kccommon.WikiMapActiveState) {
	if len(states) == 0 {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.activeStates = append(b.activeStates, states...)
}

func (b *artifactVersionBatch) flush(writeCtx context.Context) error {
	b.mu.Lock()
	changes := append([]entity.DatasetVersionChange(nil), b.changes...)
	rows := append([]map[string]any(nil), b.rows...)
	removals := append([]string(nil), b.removals...)
	graphRemovals := maps.Clone(b.graphRemovals)
	stagingRows := append([]artifactStagingRows(nil), b.stagingRows...)
	stagingRemovals := append([]artifactStagingRemoval(nil), b.stagingRemovals...)
	activeStates := append([]kccommon.WikiMapActiveState(nil), b.activeStates...)
	kb := b.kb
	b.mu.Unlock()
	if len(changes) == 0 && len(rows) == 0 && len(removals) == 0 && len(graphRemovals) == 0 &&
		len(stagingRows) == 0 && len(stagingRemovals) == 0 && len(activeStates) == 0 {
		return nil
	}
	// The version the history hangs on is resolved before the rows: rows and
	// tombstones are stamped with it, and it has to exist before they do.
	//
	// A batch that moved pages opens a version: the regeneration is an act of its
	// own and a reader restoring it must get every page it wrote or retracted.
	//
	// A batch that only rewrote or retracted dataset-level rows opens none. It has
	// nothing a reader can see - that is what would make the version show up with an
	// empty change list - and the rows still need a number. They take the dataset's
	// current one, which the mutation that enqueued the batch (a delete, a parse)
	// already wrote: a restore of any later version then sees these rows as they
	// now stand, and the history does not grow an entry no one can act on.
	var version int64
	var err error
	if len(changes) > 0 {
		version, err = writeArtifactRegenVersion(writeCtx, kb, changes)
	} else {
		version, err = artifactAnchorVersion(writeCtx, kb)
	}
	if err != nil || version <= 0 {
		// Only pending graph removals can be replayed on the next claim.
		if len(graphRemovals) > 0 {
			if err == nil {
				return errors.New("missing dataset version for pending graph removals")
			}
			return err
		}
		return nil
	}
	// Replay earlier removals before recording the current replacements.
	// Keep writing independent histories even if the handoff fails.
	var removalErr error
	if len(graphRemovals) > 0 && artifactRemovalRecorder != nil {
		removalErr = flushStructureRemovals(writeCtx, kb, version, removals, graphRemovals)
	}
	if artifactVersionRecorder != nil && len(rows) > 0 {
		if err := artifactVersionRecorder(writeCtx, kb, version, rows); err != nil {
			common.Warn("knowledge_compile: failed to record dataset artifact versions",
				zap.String("kb_id", kb),
				zap.Int("rows", len(rows)),
				zap.Error(err))
		}
	}
	if len(graphRemovals) == 0 && artifactRemovalRecorder != nil {
		// Other artifact history is best effort and has no retry record.
		_ = artifactRemovalRecorder.write(writeCtx, kb, version, removals)
	}
	// The document-level pages take the same version as the dataset-level rows
	// above: one regeneration, one version, for every state it moved.
	if wikiStagingVersionRecorder != nil {
		for _, staging := range stagingRows {
			if err := wikiStagingVersionRecorder(writeCtx, staging.datasetID, version,
				staging.embeddingID, staging.language, staging.rows); err != nil {
				common.Warn("knowledge_compile: failed to record the wiki staging versions",
					zap.String("dataset_id", staging.datasetID),
					zap.String("document_id", staging.documentID),
					zap.Int64("dataset_version", version),
					zap.Int("rows", len(staging.rows)),
					zap.Error(err))
			}
		}
	}
	if wikiStagingRemovalRecorder != nil {
		for _, removal := range stagingRemovals {
			if err := wikiStagingRemovalRecorder(writeCtx, removal.datasetID, removal.documentID,
				version, removal.ids); err != nil {
				common.Warn("knowledge_compile: failed to record the retracted wiki pages",
					zap.String("dataset_id", removal.datasetID),
					zap.String("document_id", removal.documentID),
					zap.Int64("dataset_version", version),
					zap.Int("rows", len(removal.ids)),
					zap.Error(err))
			}
		}
	}
	// Last, and on the same version: the pointer names the plan the pages above
	// were written from, so a restore that reads it back finds them together.
	if wikiActiveVersionRecorder != nil && len(activeStates) > 0 {
		if err := wikiActiveVersionRecorder(writeCtx, version, activeStates); err != nil {
			common.Warn("knowledge_compile: failed to record the active MAP state",
				zap.Int64("dataset_version", version),
				zap.Int("documents", len(activeStates)),
				zap.Error(err))
		}
	}
	return removalErr
}

// addRows stages dataset-level compiled rows for the batch's version.
func (b *artifactVersionBatch) addRows(rows []map[string]any) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, row := range rows {
		id, _ := row["id"].(string)
		if id == "" {
			continue
		}
		// A row the batch retracted earlier and re-wrote now exists again: the
		// write is its last state, so the pending tombstone is dropped - from the
		// staged list as well, or the flush would still record it.
		if _, wasRemoved := b.removed[id]; wasRemoved {
			delete(b.removed, id)
			pending := b.removals[:0]
			for _, removedID := range b.removals {
				if removedID != id {
					pending = append(pending, removedID)
				}
			}
			b.removals = pending
		}
		if at, exists := b.rowAt[id]; exists {
			b.rows[at] = row
			continue
		}
		b.rowAt[id] = len(b.rows)
		b.rows = append(b.rows, row)
	}
}

// addRemovals stages dataset-level ids the batch retracted. An id written earlier
// in the batch is dropped from the staged writes: a restore reading the batch's
// version must see it gone, not present.
func (b *artifactVersionBatch) addRemovals(ids []string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, id := range ids {
		if id == "" {
			continue
		}
		if at, wasWritten := b.rowAt[id]; wasWritten {
			b.rows = append(b.rows[:at], b.rows[at+1:]...)
			delete(b.rowAt, id)
			for moved := at; moved < len(b.rows); moved++ {
				if movedID, ok := b.rows[moved]["id"].(string); ok {
					b.rowAt[movedID] = moved
				}
			}
		}
		if _, exists := b.removed[id]; exists {
			continue
		}
		b.removed[id] = struct{}{}
		b.removals = append(b.removals, id)
	}
}

// artifactAnchorVersion answers the version a batch without page changes hangs its
// dataset-level rows on: the dataset's own, which the mutation that enqueued the
// batch already wrote. A build that installs no lookup falls back to opening a
// version, so the rows are never dropped.
func artifactAnchorVersion(ctx context.Context, kb string) (int64, error) {
	if artifactHeadVersion == nil {
		return writeArtifactRegenVersion(ctx, kb, nil)
	}
	version, err := artifactHeadVersion(ctx, kb)
	if err != nil {
		common.Warn("knowledge_compile: failed to read the dataset version for the artifact history",
			zap.String("kb_id", kb),
			zap.Error(err))
	}
	return version, err
}

// writeArtifactRegenVersion appends the dataset version a compilation's page
// writes deserve, through the writer the composition root installed.
//
// Best effort, unlike a hand edit: the merged rows and the page commits are
// already written when this runs, and a retry of the batch reads the engine as
// already regenerated - it records no commit and therefore no version. Failing
// the compile could not produce the missing version, only fail a compile whose
// pages are correct, so the failure is reported and the run keeps its result.
func writeArtifactRegenVersion(ctx context.Context, kb string, changes []entity.DatasetVersionChange) (int64, error) {
	if artifactRegenVersionRecorder == nil {
		return 0, nil
	}
	version, err := artifactRegenVersionRecorder(ctx, kb, changes)
	if err != nil {
		common.Warn("knowledge_compile: failed to record the Wiki page regeneration version",
			zap.String("kb_id", kb),
			zap.Int("pages", len(changes)),
			zap.Error(err))
		return 0, err
	}
	return version, nil
}

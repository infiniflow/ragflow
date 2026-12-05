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
	"sync"
	"time"

	"go.uber.org/zap"

	"ragflow/internal/common"
	"ragflow/internal/entity"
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
func withArtifactVersionBatch(ctx context.Context, kb string) (context.Context, func()) {
	batch := &artifactVersionBatch{
		kb:      kb,
		index:   make(map[string]int),
		rowAt:   make(map[string]int),
		removed: make(map[string]struct{}),
	}
	return context.WithValue(ctx, artifactVersionBatchKey{}, batch), func() {
		batch.flush(ctx)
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

func (b *artifactVersionBatch) flush(ctx context.Context) {
	b.mu.Lock()
	changes := append([]entity.DatasetVersionChange(nil), b.changes...)
	rows := append([]map[string]any(nil), b.rows...)
	removals := append([]string(nil), b.removals...)
	kb := b.kb
	b.mu.Unlock()
	if len(changes) == 0 && len(rows) == 0 && len(removals) == 0 {
		return
	}
	// The batch's context can already be cancelled (shutdown, lease lost): the
	// pages are written either way and the version describes them, so the write
	// must not inherit the cancellation. It is still bounded, because this runs in
	// the batch's defer and a wedged database would hold the worker there.
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), artifactRegenVersionTimeout)
	defer cancel()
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
	version := int64(0)
	if len(changes) > 0 {
		wrote, err := writeArtifactRegenVersion(writeCtx, kb, changes)
		if err != nil || wrote <= 0 {
			return
		}
		version = wrote
	} else {
		version = artifactAnchorVersion(writeCtx, kb)
		if version <= 0 {
			return
		}
	}
	if artifactVersionRecorder != nil && len(rows) > 0 {
		if err := artifactVersionRecorder(writeCtx, kb, version, rows); err != nil {
			common.Warn("knowledge_compile: failed to record dataset artifact versions",
				zap.String("kb_id", kb),
				zap.Int("rows", len(rows)),
				zap.Error(err))
		}
	}
	if artifactRemovalRecorder != nil && len(removals) > 0 {
		artifactRemovalRecorder(writeCtx, kb, version, removals)
	}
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
func artifactAnchorVersion(ctx context.Context, kb string) int64 {
	if artifactHeadVersion == nil {
		version, err := writeArtifactRegenVersion(ctx, kb, nil)
		if err != nil {
			return 0
		}
		return version
	}
	version, err := artifactHeadVersion(ctx, kb)
	if err != nil {
		common.Warn("knowledge_compile: failed to read the dataset version for the artifact history",
			zap.String("kb_id", kb),
			zap.Error(err))
		return 0
	}
	return version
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

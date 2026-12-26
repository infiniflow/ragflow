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

	"go.uber.org/zap"

	"ragflow/internal/common"
	"ragflow/internal/engine/types"
)

// ArtifactVersionRecorder records the dataset-level compiled rows a merge wrote,
// stamped with the dataset version the merge belongs to.
//
// The compile package keeps the dataset-level products in the document engine but
// not the history that would let a dataset restore put them back: a merged row
// has no document behind it and no chunk version, so "what did this row say at
// version N" has no answer. The recorder installs that history. It is a seam
// because the history writer lives in internal/service/chunkversion, which this
// package may not import (the service tree owns the version writers and imports
// the compile package).
type ArtifactVersionRecorder func(ctx context.Context, datasetID string, datasetVersion int64, rows []map[string]any) error

// ArtifactRemovalRecorder records the dataset-level compiled rows a merge
// retracted. A merged row the history still calls present is one a restore would
// bring back, so a deletion has to leave a row of its own. A failed handoff
// keeps pending graph removals available for the next attempt.
type ArtifactRemovalRecorder func(ctx context.Context, datasetID string, datasetVersion int64, ids []string) error

// ArtifactHeadVersion answers the dataset's current version. A merge that moved
// only dataset-level rows has nothing to version - no page changed, so a new
// version would read as an empty regeneration - and hangs its rows on the version
// the mutation that enqueued it already wrote instead.
type ArtifactHeadVersion func(ctx context.Context, datasetID string) (int64, error)

var (
	artifactVersionRecorder ArtifactVersionRecorder
	artifactRemovalRecorder ArtifactRemovalRecorder
	artifactHeadVersion     ArtifactHeadVersion
)

// SetArtifactVersionRecorder installs the dataset-level artifact history writer.
// Production wiring calls this from internal/ingestion/task; without it the
// history is simply not written (the merge itself is unaffected).
func SetArtifactVersionRecorder(recorder ArtifactVersionRecorder) {
	artifactVersionRecorder = recorder
}

// SetArtifactRemovalRecorder installs the dataset-level artifact tombstone
// writer, paired with SetArtifactVersionRecorder.
func SetArtifactRemovalRecorder(recorder ArtifactRemovalRecorder) {
	artifactRemovalRecorder = recorder
}

// SetArtifactHeadVersion installs the dataset version lookup a batch uses when it
// moved no page (see ArtifactHeadVersion). Without it such a batch falls back to
// opening a version of its own, which is correct but leaves an entry a reader has
// no change to read.
func SetArtifactHeadVersion(lookup ArtifactHeadVersion) {
	artifactHeadVersion = lookup
}

// artifactVersionKey carries the dataset version a merge belongs to through the
// writer, which would otherwise have to grow a version argument on every method
// (write, delete, strip, project) to pass it along.
type artifactVersionKey struct{}

// WithArtifactVersion annotates ctx with the dataset version the merge it drives
// belongs to: the version the mutation that enqueued the document events
// produced, not the one the dataset is on when the worker runs.
func WithArtifactVersion(ctx context.Context, version int64) context.Context {
	if version <= 0 {
		return ctx
	}
	return context.WithValue(ctx, artifactVersionKey{}, version)
}

// artifactVersionFrom returns the version the enclosing merge belongs to, or 0
// when the caller named none (a legacy backlog row, or a path that has no
// version to name).
func artifactVersionFrom(ctx context.Context) int64 {
	if ctx == nil {
		return 0
	}
	version, _ := ctx.Value(artifactVersionKey{}).(int64)
	return version
}

// artifactRecorders returns the recorders this writer uses: the ones a test
// injected, else the ones the build installed.
func (w engineWriter) artifactRecorders() (ArtifactVersionRecorder, ArtifactRemovalRecorder) {
	if w.artifactVersionRecorder != nil || w.artifactRemovalRecorder != nil {
		return w.artifactVersionRecorder, w.artifactRemovalRecorder
	}
	return artifactVersionRecorder, artifactRemovalRecorder
}

// datasetArtifactHistoryRows drops the Wiki page and section rows from a merged
// batch. Those rows already have a history of their own - the page commit chain a
// page edit, a regeneration and a page delete all append to - and recording them
// here as well would give one row two timelines that a restore could disagree
// about. Everything else a merge writes outside a document (entities,
// relations, skill and nav rows, structure buckets, graph projections, build
// markers) has no other history, so it is recorded here.
func datasetArtifactHistoryRows(rows []map[string]any) []map[string]any {
	kept := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		kind := types.CompilationRowType(row)
		if kind == compileKwdWikiPage || kind == compileKwdWikiSection {
			continue
		}
		kept = append(kept, row)
	}
	return kept
}

// recordArtifactVersions records the merged rows a write just produced, at the
// version the enclosing merge belongs to.
//
// Outside a batch the caller has to name the version (WithArtifactVersion). A call
// that names none is not recorded: falling back to the dataset's head would stamp
// the change onto a version that is already closed, and a restore of that version
// would then show a state it never had - worse than a missing history entry, which
// only costs the rows the replay cannot put back.
func (w engineWriter) recordArtifactVersions(ctx context.Context, datasetID string, rows []map[string]any) {
	// A build that installed no recorder keeps no history, so it must not pay for
	// the machinery either: return before the rows are filtered, before anything
	// is staged in the batch. The community compile path is the same work it did
	// before versions existed.
	record, _ := w.artifactRecorders()
	if record == nil {
		return
	}
	rows = datasetArtifactHistoryRows(rows)
	if len(rows) == 0 || datasetID == "" {
		return
	}
	// Inside a compile batch the rows wait for the version the batch closes with:
	// one compile is one version, and the number does not exist until the batch
	// flushes. Recording here would either stamp them with the wrong version or
	// write a version per writer call.
	if batch, ok := ctx.Value(artifactVersionBatchKey{}).(*artifactVersionBatch); ok && batch != nil {
		batch.addRows(rows)
		return
	}
	version := artifactVersionFrom(ctx)
	if version <= 0 {
		return
	}
	if err := record(ctx, datasetID, version, rows); err != nil {
		// The merged rows are already in the engine; a history that misses them
		// makes a later restore fall back to the last version that has them, which
		// is stale but not silent data loss.
		common.Warn("knowledge_compile: failed to record dataset artifact versions",
			zap.String("dataset_id", datasetID),
			zap.Int("rows", len(rows)),
			zap.Error(err))
	}
}

// recordArtifactRemovals records the merged rows a delete just retracted, at the
// version the enclosing merge belongs to. Like the write path, a call outside a
// batch has to name the version and is skipped when it does not.
func (w engineWriter) recordArtifactRemovals(ctx context.Context, datasetID string, ids []string) error {
	// Checked before the batch, not after: without a recorder a build keeps no
	// tombstones, and staging them anyway would grow the batch with rows the
	// flush then discards.
	_, record := w.artifactRecorders()
	if record == nil || len(ids) == 0 || datasetID == "" {
		return nil
	}
	if batch, ok := ctx.Value(artifactVersionBatchKey{}).(*artifactVersionBatch); ok && batch != nil {
		batch.addRemovals(ids)
		return nil
	}
	version := artifactVersionFrom(ctx)
	if version <= 0 {
		return nil
	}
	return record.write(ctx, datasetID, version, ids)
}

func (record ArtifactRemovalRecorder) write(ctx context.Context, datasetID string, version int64, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	err := record(ctx, datasetID, version, ids)
	if err != nil {
		common.Warn("knowledge_compile: failed to record dataset artifact removals",
			zap.String("dataset_id", datasetID), zap.Int64("dataset_version", version),
			zap.Int("rows", len(ids)), zap.Error(err))
	}
	return err
}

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

//go:build !ee

package chunk

import (
	"context"

	"ragflow/internal/common"
	"ragflow/internal/entity"
	"ragflow/internal/service/chunkversion"
)

// ensureLegacyChunkBaseline captures nothing: the community edition keeps no
// chunk history to baseline.
func (s *ChunkService) ensureLegacyChunkBaseline(context.Context, *entity.Knowledgebase, string) error {
	return nil
}

// recordChunkVersionEE keeps no history: the community edition edits a chunk in
// place.
func (s *ChunkService) recordChunkVersionEE(context.Context, string, string, string, int64, map[string]interface{}, map[string]interface{}, chunkversion.SnapshotMeta) {
}

// chunkHistoryVersion takes no version: without a chunk history there is nothing
// to anchor, and 0 tells the callers to skip the rows.
func chunkHistoryVersion(context.Context, string, []entity.DatasetVersionChange) (int64, error) {
	return 0, nil
}

// chunkHistoryVersionAt has the same answer: the community edition reserves no
// number for a write to land on, so there is no row to record at one.
func chunkHistoryVersionAt(context.Context, string, int64, []entity.DatasetVersionChange) (int64, error) {
	return 0, nil
}

// chunkEditMovesDataset cannot tell the two apart without a snapshot to compare,
// but it does not have to: chunkHistoryVersion records nothing here, so the
// caller's branch is a no-op either way.
func chunkEditMovesDataset(_, _ map[string]interface{}) bool { return true }

// chunkSwitchMoves reports whether a toggle changes visibility so SwitchChunks
// can track applied engine writes for its in-process rollback on failure.
func chunkSwitchMoves(existing map[string]interface{}, availableInt int) bool {
	if existing == nil {
		return false
	}
	return chunkSnapshotAvailability(existing) != availableInt
}

// beginChunkAddEE keeps no history: the chunk is inserted and nothing is
// recorded, so there is no transaction to hold open across the insert.
func (s *ChunkService) beginChunkAddEE(
	_ context.Context, _, _, _, _ string, _ map[string]interface{}, _ chunkversion.SnapshotMeta,
) (func(error) error, int64, error) {
	return nil, 0, nil
}

// beginChunkSwitchEE has no history to write, so a toggle holds no transaction:
// the caller flips the rows and records nothing. The notes of that write are still
// useful - a toggle that dies mid-list leaves the same half-applied store - so they
// are dropped on success and kept for the sweep on failure.
func (s *ChunkService) beginChunkSwitchEE(
	ctx context.Context, _, _ string, _ []chunkSwitchTarget, _ map[string]bool, _ int, _ string, _ chunkversion.SnapshotMeta,
	intents []string,
) (func(error) error, int64, error) {
	return chunkSwitchIntentsHook(ctx, intents), 0, nil
}

// beginChunkEditEE has no history counter to compare an expected version
// against, so a request that carries one is rejected instead of silently
// ignored: the caller would believe its edit was conflict-checked.
func (s *ChunkService) beginChunkEditEE(
	_ context.Context, _, _, _, _ string, expected *int, _, _ map[string]interface{}, _ chunkversion.SnapshotMeta,
) (func(error) error, int, error) {
	if expected == nil {
		return nil, 0, nil
	}
	return nil, 0, updateChunkError{
		code:    common.CodeArgumentError,
		message: "`expected_version` requires the enterprise edition, which keeps a chunk edit history",
	}
}

// precheckExpectedVersionEE surfaces the community edition's rejection of
// expected_version at the synchronous boundary. beginChunkEditEE would reject
// the same request in the background, but add/update edits are dispatched
// asynchronously and acknowledged first, so without this precheck the caller
// sees code 0 for an edit that is never applied.
func (s *ChunkService) precheckExpectedVersionEE(expected *int) error {
	if expected == nil {
		return nil
	}
	return updateChunkError{
		code:    common.CodeArgumentError,
		message: "`expected_version` requires the enterprise edition, which keeps a chunk edit history",
	}
}

// annotateChunkVersionsEE leaves the list untouched: without an edit history
// every chunk is still at the version the parser wrote, i.e. v0.
func (s *ChunkService) annotateChunkVersionsEE(context.Context, []map[string]interface{}) {}

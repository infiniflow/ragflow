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

package chunkversion

import (
	"context"

	"gorm.io/gorm"

	"ragflow/internal/engine"
	"ragflow/internal/entity"
)

// ChunkHistoryAvailable is false: the community edition keeps no chunk history.
func ChunkHistoryAvailable() bool {
	return false
}

// AppendParseBaseline records nothing: the community edition keeps no chunk
// history.
func AppendParseBaseline(context.Context, *gorm.DB, string, int64, SnapshotMeta, []map[string]interface{}) error {
	return nil
}

// AppendEmptyParseBaseline records nothing: the community edition keeps no chunk
// history, so there is no baseline to mark a document that parsed into no chunks.
func AppendEmptyParseBaseline(context.Context, *gorm.DB, string, int64, string) error {
	return nil
}

// HasEmptyParseMarker has no history to consult: the community edition keeps no
// parse marker, so a restored empty document reads as unparsed.
func HasEmptyParseMarker(context.Context, *gorm.DB, string) (bool, error) {
	return false, nil
}

// OpenChunkIDs has no history to consult.
func OpenChunkIDs(context.Context, *gorm.DB, string) ([]string, error) {
	return nil, nil
}

// MarkPreHistoryChunksRemoved records nothing in this edition.
func MarkPreHistoryChunksRemoved(context.Context, *gorm.DB, string, string, int64) error {
	return nil
}

// DeleteTombstonesAt records nothing in this edition.
func DeleteTombstonesAt(context.Context, *gorm.DB, string, string, int64) error {
	return nil
}

// FilterOpenChunkIDs keeps the input: this edition has no chunk history.
func FilterOpenChunkIDs(_ context.Context, _ *gorm.DB, _ string, chunkIDs []string) []string {
	return chunkIDs
}

// EnsureLegacyBaseline records nothing in this edition.
func EnsureLegacyBaseline(context.Context, *gorm.DB, engine.DocEngine, *entity.Knowledgebase, string) error {
	return nil
}

// ChunksModifiedAfter reports none: without a history there is no newer row to
// guard a tombstone against.
func ChunksModifiedAfter(context.Context, *gorm.DB, string, int64, []string) (map[string]struct{}, error) {
	return nil, nil
}

// AppendTombstones records nothing: without a history there is no timeline to
// keep straight.
func AppendTombstones(context.Context, *gorm.DB, string, string, int64, []string, string) error {
	return nil
}

// AppendDocumentTombstones records nothing: the community edition keeps no
// history to replay.
func AppendDocumentTombstones(context.Context, *gorm.DB, string, string, int64, string) error {
	return nil
}

// StatesAt has no history to replay.
func StatesAt(context.Context, *gorm.DB, string, int64) ([]ChunkState, error) {
	return nil, nil
}

// HasAnyHistory keeps no history: nothing reaches a document, so a replay has
// nothing to clear a document from.
func HasAnyHistory(context.Context, *gorm.DB, string) (bool, error) {
	return false, nil
}

// PurgeDocumentHistoryEE purges nothing: the community edition keeps no chunk
// history, so there is nothing to drop with a removed document.
func PurgeDocumentHistoryEE(_ context.Context, _ *gorm.DB, _, _ string) error { return nil }

// AppendWikiStagingVersions records nothing: the community edition keeps no
// chunk history for a restore to read.
func AppendWikiStagingVersions(context.Context, *gorm.DB, string, int64, SnapshotMeta, []map[string]interface{}) error {
	return nil
}

// AppendDatasetArtifactVersions records nothing: the community edition keeps no
// history for a restore to read.
func AppendDatasetArtifactVersions(context.Context, *gorm.DB, string, int64, SnapshotMeta, []map[string]interface{}) error {
	return nil
}

// AppendDatasetArtifactRemovals records nothing: the community edition keeps no
// history for a restore to read.
func AppendDatasetArtifactRemovals(context.Context, *gorm.DB, string, int64, []string) {}

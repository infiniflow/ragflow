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

package document

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"

	"go.uber.org/zap"
	"gorm.io/gorm"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/engine"
	"ragflow/internal/entity"
)

// ChunkProjection is one chunk's visibility a chunk-level switch is about to
// install, as the intent of that write describes it.
//
// It is the chunk half of projectionWrite: the value is not on the document row,
// so the intent names the chunk itself (see TargetID) and a repair decides the
// direction by reading that chunk's engine row.
type ChunkProjection struct {
	ChunkID string
	// Before is the availability the chunk held when the switch was planned, and
	// what a repair puts back for a switch that never committed.
	Before string
	// After is the availability the switch installs.
	After string
}

// BeginChunkAvailabilityIntents writes the intents of a chunk visibility switch,
// before its first value leaves the metadata database for the engine.
//
// A switch moves a list of chunks one at a time, and the engine cannot join the
// transaction that records its version - so a process that dies mid-list leaves
// the first chunks switched and nothing in the history saying so. These rows are
// what the sweep retries from, exactly as they are for a document status switch.
func BeginChunkAvailabilityIntents(ctx context.Context, datasetID, tenantID, documentID string, projections []ChunkProjection) ([]string, error) {
	writes := make([]projectionWrite, 0, len(projections))
	for _, projection := range projections {
		if projection.ChunkID == "" {
			continue
		}
		writes = append(writes, projectionWrite{
			docID:    documentID,
			targetID: projection.ChunkID,
			before:   projection.Before,
			after:    projection.After,
		})
	}
	return beginProjectionIntentRows(ctx, datasetID, tenantID,
		entity.ProjectionKindChunkAvailability, writes)
}

// ChunkDeleteScopeAll is the scope of a removal that clears a document's chunks
// rather than naming them one by one.
const ChunkDeleteScopeAll = "all"

// EncodeChunkDeleteScope names what a chunk removal is about to delete, in the
// form its note stores: the whole document when no id is given, the JSON list of
// ids otherwise. The caller has already ruled out that the two are set together.
func EncodeChunkDeleteScope(chunkIDs []string) (string, error) {
	if len(chunkIDs) == 0 {
		return ChunkDeleteScopeAll, nil
	}
	encoded, err := json.Marshal(chunkIDs)
	if err != nil {
		return "", fmt.Errorf("document projection: encode the chunk ids of a removal: %w", err)
	}
	return string(encoded), nil
}

// decodeChunkDeleteScope reads back what a removal's note says it deleted. An
// unreadable scope is reported as "not the whole document, no ids", which the
// repair treats as a removal with nothing left to record.
func decodeChunkDeleteScope(scope string) (chunkIDs []string, wholeDocument bool) {
	if scope == ChunkDeleteScopeAll || scope == "" {
		return nil, true
	}
	var ids []string
	if err := json.Unmarshal([]byte(scope), &ids); err != nil {
		return nil, false
	}
	return ids, false
}

// BeginChunkDeleteIntents writes the note of a chunk removal, before its engine
// rows go.
//
// A removal deletes the content first and records the version and the tombstones
// afterwards, and the engine cannot join that transaction: a process that dies in
// between leaves chunks that no longer exist with a timeline that never says so,
// and a later version would then read them as still present. The note is what the
// sweep finishes that removal from. Only a versioned removal leaves one - a build
// that keeps no dataset history has no timeline to repair.
func BeginChunkDeleteIntents(ctx context.Context, datasetID, tenantID, documentID, scope string, version int64) ([]string, error) {
	if documentID == "" || version <= 0 {
		return nil, nil
	}
	return beginProjectionIntentRows(ctx, datasetID, tenantID,
		entity.ProjectionKindChunkDelete, []projectionWrite{{
			docID:  documentID,
			before: scope,
			after:  strconv.FormatInt(version, 10),
		}})
}

// MarkProjectionIntentsRecorded retires the intents of a write inside the
// transaction that records its version, so a finished write can never look
// abandoned. A version zero means the caller records the number itself (a restore,
// or a build that keeps no dataset history).
func MarkProjectionIntentsRecorded(ctx context.Context, tx *gorm.DB, ids []string, version int64) error {
	return markProjectionIntentsRecorded(ctx, tx, ids, version)
}

// SweepChunkAvailabilityIntents repairs the chunk switches an earlier process left
// unfinished on the document, so the switch about to run builds on a store that
// agrees with the history. Best effort: a row it cannot repair is superseded by the
// intents the caller writes next.
func SweepChunkAvailabilityIntents(ctx context.Context, docEngine engine.DocEngine, documentID string) {
	if documentID == "" || docEngine == nil {
		return
	}
	// The caller already holds the engine, so the repair is built around it rather
	// than around a service that would look one up again.
	repairer := &DocumentService{
		documentDAO: dao.NewDocumentDAO(),
		kbDAO:       dao.NewKnowledgebaseDAO(),
		docEngine:   docEngine,
	}
	if _, err := repairer.sweepProjectionIntents(ctx, []string{documentID},
		[]string{entity.ProjectionKindChunkAvailability}); err != nil {
		common.Warn("document projection: failed to clear the unfinished chunk switches of the document",
			zap.String("docID", documentID), zap.Error(err))
	}
}

// SweepChunkDeleteIntents finishes the chunk removals an earlier process left
// unfinished on the document, so the removal about to run builds on a timeline
// that agrees with the store. Best effort: a removal it cannot finish keeps its
// note and is retried by the next sweep.
func SweepChunkDeleteIntents(ctx context.Context, docEngine engine.DocEngine, documentID string) {
	if documentID == "" || docEngine == nil {
		return
	}
	repairer := &DocumentService{
		documentDAO: dao.NewDocumentDAO(),
		kbDAO:       dao.NewKnowledgebaseDAO(),
		docEngine:   docEngine,
	}
	if _, err := repairer.sweepProjectionIntents(ctx, []string{documentID},
		[]string{entity.ProjectionKindChunkDelete}); err != nil {
		common.Warn("document projection: failed to finish the abandoned chunk removals of the document",
			zap.String("docID", documentID), zap.Error(err))
	}
}

// ChunkDeleteChanges is the change set a chunk removal records: one entry per
// chunk it named, or one document-level entry when it clears the document. A
// deletion carries no text - the reader replays it from the chunk history - and
// the document-level entry carries the name because the row it was read from is
// what a whole-document clear leaves behind.
func ChunkDeleteChanges(documentID, name string, chunkIDs []string, wholeDocument bool) []entity.DatasetVersionChange {
	if wholeDocument {
		return []entity.DatasetVersionChange{{
			Entity: entity.DatasetVersionChangeEntityDocument,
			Action: entity.DatasetVersionChangeActionDelete,
			DocID:  documentID,
			Name:   name,
		}}
	}
	changes := make([]entity.DatasetVersionChange, 0, len(chunkIDs))
	for _, chunkID := range chunkIDs {
		changes = append(changes, entity.DatasetVersionChange{
			Entity:  entity.DatasetVersionChangeEntityChunk,
			Action:  entity.DatasetVersionChangeActionDelete,
			DocID:   documentID,
			ChunkID: chunkID,
		})
	}
	return changes
}

// updateChunkAvailability writes one chunk's retrieval visibility, the way a
// chunk-level switch does.
func (s *DocumentService) updateChunkAvailability(ctx context.Context, tenantID, datasetID, documentID, chunkID string, available int) error {
	if s.docEngine == nil {
		return fmt.Errorf("document engine not initialized")
	}
	condition := map[string]interface{}{"id": chunkID}
	if documentID != "" {
		condition["doc_id"] = documentID
	}
	return s.docEngine.UpdateChunks(ctx, condition,
		map[string]interface{}{"id": chunkID, "available_int": available},
		chunkIndexName(tenantID), datasetID)
}

// chunkAvailabilityValue reads a chunk's availability as the switch writes it. An
// absent value means enabled, the same way chunkSnapshotAvailability reads it.
func chunkAvailabilityValue(row interface{}) (string, bool) {
	record, ok := row.(map[string]interface{})
	if !ok || len(record) == 0 {
		return "", false
	}
	if value, found := common.GetInt(record["available_int"]); found && value == 0 {
		return "0", true
	}
	return "1", true
}

func chunkIndexName(tenantID string) string {
	return fmt.Sprintf("ragflow_%s", tenantID)
}

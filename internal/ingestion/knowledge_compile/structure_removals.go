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

package knowledge_compile

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"

	"go.uber.org/zap"

	"ragflow/internal/common"
	"ragflow/internal/engine"
	"ragflow/internal/engine/types"
)

const pendingStructureRemoval = "kg_pending_removal"

func (w engineWriter) tracksStructureRemovals(ctx context.Context) bool {
	_, record := w.artifactRecorders()
	return record != nil && (inArtifactVersionBatch(ctx) || artifactVersionFrom(ctx) > 0)
}

// Before deleting, save the IDs that history will need if both the response
// and the confirmation read fail. A unique ID isolates retries from a previous
// batch's delayed flush. The hidden state sits outside the dataset graph.
func (w engineWriter) stageStructureRemoval(ctx context.Context, index, kb string, ids []string) (string, error) {
	if !w.tracksStructureRemovals(ctx) {
		return "", nil
	}
	body, err := json.Marshal(ids)
	if err != nil {
		return "", err
	}
	id := pendingStructureRemoval + "_" + common.GenerateUUID()
	row := map[string]any{
		"id":                  id,
		"kb_id":               kb,
		"doc_id":              pendingStructureRemoval + ":" + kb,
		"type_kwd":            pendingStructureRemoval,
		"scope_kwd":           "doc",
		"available_int":       0,
		"compile_kwd":         "graph",
		"content_with_weight": string(body),
	}
	_, err = w.eng.InsertChunks(ctx, []map[string]any{row}, index, kb, "")
	if err != nil {
		return "", fmt.Errorf("stage structure removal: %w", err)
	}
	return id, nil
}

// A retry checks for absence. The saved IDs never authorize another delete.
// If a row still exists the ordinary merge decides whether it should stay.
func (w engineWriter) reconcileStructureRemovals(ctx context.Context, tenant, kb string) error {
	if !w.tracksStructureRemovals(ctx) {
		return nil
	}
	index := "ragflow_" + tenant
	pending := map[string][]string{}
	err := engine.WalkRows(ctx, w.eng, &types.SearchRequest{
		IndexNames:   []string{index},
		KbIDs:        []string{kb},
		SelectFields: []string{"id", "content_with_weight"},
		Filter:       map[string]any{"kb_id": kb, "doc_id": pendingStructureRemoval + ":" + kb, "type_kwd": pendingStructureRemoval},
		OrderBy:      (&types.OrderByExpr{}).Asc("id"),
	}, func(rows []map[string]any) error {
		for _, row := range rows {
			var ids []string
			if err := json.Unmarshal([]byte(asString(row["content_with_weight"])), &ids); err != nil {
				return err
			}
			if len(ids) == 0 || len(ids) > writeMergedBatchSize {
				return fmt.Errorf("invalid pending structure removal size %d", len(ids))
			}
			pending[asString(row["id"])] = ids
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("read pending structure removals: %w", err)
	}
	// StripMergedSources may already have confirmed deletions in this
	// batch. Only older, unresolved records need a read-back.
	if batch, _ := ctx.Value(artifactVersionBatchKey{}).(*artifactVersionBatch); batch != nil {
		batch.mu.Lock()
		for id := range batch.afterRemovals {
			delete(pending, id)
		}
		batch.mu.Unlock()
	}
	for id, ids := range pending {
		removed, err := w.missingStructureRows(ctx, index, kb, ids)
		if err != nil {
			return err
		}
		if err := w.finishStructureRemoval(ctx, index, kb, id, removed); err != nil {
			return err
		}
	}
	return nil
}

func (w engineWriter) finishStructureRemoval(ctx context.Context, index, kb, pendingID string, removed []string) error {
	if pendingID == "" {
		return nil
	}
	ack := func(ctx context.Context) {
		if _, err := w.eng.DeleteChunks(ctx, map[string]any{"id": []string{pendingID}, "kb_id": kb, "type_kwd": pendingStructureRemoval}, index, kb); err != nil {
			common.Warn("knowledge_compile: failed to clear confirmed structure removal", zap.String("kb_id", kb), zap.Error(err))
		}
	}
	if len(removed) > 0 {
		if err := w.recordArtifactRemovals(ctx, kb, removed); err != nil {
			return fmt.Errorf("record structure removals: %w", err)
		}
		if batch, _ := ctx.Value(artifactVersionBatchKey{}).(*artifactVersionBatch); batch != nil {
			batch.mu.Lock()
			if batch.afterRemovals == nil {
				batch.afterRemovals = make(map[string]func(context.Context))
			}
			batch.afterRemovals[pendingID] = ack
			batch.mu.Unlock()
			return nil
		}
	}
	ack(ctx)
	return nil
}

func (w engineWriter) missingStructureRows(ctx context.Context, index, kb string, ids []string) ([]string, error) {
	remaining := map[string]bool{}
	err := engine.WalkRows(ctx, w.eng, &types.SearchRequest{
		IndexNames:   []string{index},
		KbIDs:        []string{kb},
		SelectFields: []string{"id"},
		Filter:       map[string]any{"id": ids, "kb_id": kb},
	}, func(rows []map[string]any) error {
		for _, row := range rows {
			remaining[structureString(row["id"])] = true
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("structure merge check partial deletion: %w", err)
	}
	return slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return remaining[id] }), nil
}

func (w engineWriter) removeStructureRows(ctx context.Context, tenant, kb string, stale map[string]bool) error {
	delete(stale, "")
	index := "ragflow_" + tenant
	for ids := range slices.Chunk(slices.Sorted(maps.Keys(stale)), writeMergedBatchSize) {
		pendingID, err := w.stageStructureRemoval(ctx, index, kb, ids)
		if err != nil {
			return err
		}
		deleted, err := w.eng.DeleteChunks(ctx, map[string]any{"id": ids, "kb_id": kb}, index, kb)
		if err == nil && deleted == int64(len(ids)) {
			if err := w.finishStructureRemoval(ctx, index, kb, pendingID, ids); err != nil {
				return err
			}
			continue
		}
		// A bulk delete can time out or fail after removing some rows.
		removed, readErr := w.missingStructureRows(ctx, index, kb, ids)
		if readErr != nil {
			return errors.Join(err, readErr)
		}
		if historyErr := w.finishStructureRemoval(ctx, index, kb, pendingID, removed); historyErr != nil {
			return errors.Join(err, historyErr)
		}
		if err != nil {
			return fmt.Errorf("structure merge remove superseded rows: %w", err)
		}
		if len(removed) != len(ids) {
			return fmt.Errorf("structure merge: %d rows remained after deletion", len(ids)-len(removed))
		}
	}
	return nil
}

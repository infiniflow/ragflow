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
	"cmp"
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

// A deletion attempt is not a tombstone until the engine confirms absence.
// Once the batch resolves its version, a retry must use that same version
// even if a later version has recreated the graph identity.
type structureRemoval struct {
	IDs       []string `json:"ids"`
	Version   int64    `json:"version"`
	Confirmed bool     `json:"confirmed"`

	id, index, kb string
	writer        engineWriter
}

func (w engineWriter) tracksStructureRemovals(ctx context.Context) bool {
	_, record := w.artifactRecorders()
	return record != nil && (inArtifactVersionBatch(ctx) || artifactVersionFrom(ctx) > 0)
}

// Before deleting, save the IDs that history will need if both the response
// and the confirmation read fail. A unique ID isolates retries from a previous
// batch's delayed flush. The hidden state sits outside the dataset graph.
func (w engineWriter) stageStructureRemoval(ctx context.Context, index, kb string, ids []string) (*structureRemoval, error) {
	if !w.tracksStructureRemovals(ctx) {
		return nil, nil
	}
	id := pendingStructureRemoval + "_" + common.GenerateUUID()
	r := &structureRemoval{IDs: ids, id: id, index: index, kb: kb, writer: w}
	if !inArtifactVersionBatch(ctx) {
		r.Version = artifactVersionFrom(ctx)
	}
	body, err := json.Marshal(r)
	if err != nil {
		return nil, err
	}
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
		return nil, fmt.Errorf("stage structure removal: %w", err)
	}
	return r, nil
}

// Only an interrupted delete needs an absence check. A confirmed removal
// belongs to its original version. Neither case authorizes another delete.
func (w engineWriter) reconcileStructureRemovals(ctx context.Context, tenant, kb string) error {
	if !w.tracksStructureRemovals(ctx) {
		return nil
	}
	index := "ragflow_" + tenant
	pending := map[string]*structureRemoval{}
	err := engine.WalkRows(ctx, w.eng, &types.SearchRequest{
		IndexNames:   []string{index},
		KbIDs:        []string{kb},
		SelectFields: []string{"id", "content_with_weight"},
		Filter:       map[string]any{"kb_id": kb, "doc_id": pendingStructureRemoval + ":" + kb, "type_kwd": pendingStructureRemoval},
		OrderBy:      (&types.OrderByExpr{}).Asc("id"),
	}, func(rows []map[string]any) error {
		for _, row := range rows {
			r := &structureRemoval{id: asString(row["id"]), index: index, kb: kb, writer: w}
			if err := json.Unmarshal([]byte(asString(row["content_with_weight"])), r); err != nil {
				return err
			}
			if len(r.IDs) == 0 || len(r.IDs) > writeMergedBatchSize || r.Version < 0 || (r.Confirmed && r.Version == 0) {
				return fmt.Errorf("invalid pending structure removal %q", r.id)
			}
			pending[r.id] = r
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
		for id := range batch.graphRemovals {
			delete(pending, id)
		}
		batch.mu.Unlock()
	}
	for _, r := range pending {
		if !r.Confirmed {
			removed, err := w.missingStructureRows(ctx, index, kb, r.IDs)
			if err != nil {
				return err
			}
			r.IDs = removed
		}
		if err := r.finish(ctx); err != nil {
			return err
		}
	}
	return nil
}

func (r *structureRemoval) clear(ctx context.Context) {
	if _, err := r.writer.eng.DeleteChunks(ctx, map[string]any{"id": []string{r.id}, "kb_id": r.kb, "type_kwd": pendingStructureRemoval}, r.index, r.kb); err != nil {
		common.Warn("knowledge_compile: failed to clear confirmed structure removal", zap.String("kb_id", r.kb), zap.Error(err))
	}
}

// Pin the final IDs before handing them to history. A failed recorder leaves
// a versioned record behind. An uncertain delete retains only its intent.
func (r *structureRemoval) save(ctx context.Context, version int64, confirmed bool) error {
	r.Version, r.Confirmed = version, confirmed
	body, err := json.Marshal(r)
	if err != nil {
		return err
	}
	if err := r.writer.eng.UpdateChunks(ctx, map[string]any{"id": r.id}, map[string]any{"content_with_weight": string(body)}, r.index, r.kb); err != nil {
		return fmt.Errorf("store structure removal version: %w", err)
	}
	return nil
}

func (r *structureRemoval) finish(ctx context.Context) error {
	if r == nil {
		return nil
	}
	if len(r.IDs) == 0 {
		r.clear(ctx)
		return nil
	}
	if batch, _ := ctx.Value(artifactVersionBatchKey{}).(*artifactVersionBatch); batch != nil {
		if r.Version == 0 {
			r.Confirmed = true
			batch.addRemovals(r.IDs)
		}
		batch.queueStructureRemoval(r)
		return nil
	}
	return r.deliver(ctx, artifactVersionFrom(ctx))
}

// A replacement cancels the deletion only within the same version. A
// replacement in a later version must leave the earlier interval intact.
func (r *structureRemoval) deliver(ctx context.Context, current int64) error {
	if r.Version == 0 {
		r.Version = current
	}
	if r.Confirmed && r.Version == current {
		missing, err := r.writer.missingStructureRows(ctx, r.index, r.kb, r.IDs)
		if err != nil {
			return err
		}
		if len(missing) == 0 {
			r.clear(ctx)
			return nil
		}
		if len(missing) != len(r.IDs) {
			r.IDs = missing
			if err := r.save(ctx, current, true); err != nil {
				return err
			}
		}
	}
	if !r.Confirmed {
		if err := r.save(ctx, r.Version, true); err != nil {
			return err
		}
	}
	_, record := r.writer.artifactRecorders()
	if err := record.write(ctx, r.kb, r.Version, r.IDs); err != nil {
		return fmt.Errorf("record structure removals: %w", err)
	}
	r.clear(ctx)
	return nil
}

func (b *artifactVersionBatch) queueStructureRemoval(r *structureRemoval) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.graphRemovals == nil {
		b.graphRemovals = make(map[string]*structureRemoval)
	}
	b.graphRemovals[r.id] = r
}

// Resolve the batch's final state before recording any tombstones. Records
// from older batches must not be included in the current version's removals.
func flushStructureRemovals(ctx context.Context, kb string, version int64, ids []string, pending map[string]*structureRemoval) error {
	var ready, prior []*structureRemoval
	final := make(map[string]bool, len(ids))
	for _, id := range ids {
		final[id] = true
	}
	for _, r := range pending {
		if r.Version > 0 {
			prior = append(prior, r)
			continue
		}
		if r.Confirmed {
			r.IDs = slices.DeleteFunc(slices.Clone(r.IDs), func(id string) bool { return !final[id] })
			if len(r.IDs) == 0 {
				r.clear(ctx)
				continue
			}
			ready = append(ready, r)
		}
		if err := r.save(ctx, version, r.Confirmed); err != nil {
			return err
		}
	}
	// Save all new records before a failure replaying an older version
	// can interrupt the batch. Replay multiple older versions in order.
	slices.SortFunc(prior, func(a, b *structureRemoval) int { return cmp.Compare(a.Version, b.Version) })
	for _, r := range prior {
		if err := r.deliver(ctx, version); err != nil {
			return err
		}
	}
	if err := artifactRemovalRecorder.write(ctx, kb, version, ids); err != nil {
		return err
	}
	for _, r := range ready {
		r.clear(ctx)
	}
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
		r, err := w.stageStructureRemoval(ctx, index, kb, ids)
		if err != nil {
			return err
		}
		deleted, err := w.eng.DeleteChunks(ctx, map[string]any{"id": ids, "kb_id": kb}, index, kb)
		if err == nil && deleted == int64(len(ids)) {
			if err := r.finish(ctx); err != nil {
				return err
			}
			continue
		}
		// A bulk delete can time out or fail after removing some rows.
		removed, readErr := w.missingStructureRows(ctx, index, kb, ids)
		if readErr != nil {
			if batch, _ := ctx.Value(artifactVersionBatchKey{}).(*artifactVersionBatch); batch != nil && r != nil {
				batch.queueStructureRemoval(r)
			}
			return errors.Join(err, readErr)
		}
		if r != nil {
			r.IDs = removed
		}
		if historyErr := r.finish(ctx); historyErr != nil {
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

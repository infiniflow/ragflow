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

package chunkversion

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"ragflow/internal/common"
	"ragflow/internal/engine"
	"ragflow/internal/engine/kvrocks"
	"ragflow/internal/engine/types"
	"ragflow/internal/entity"
	"ragflow/internal/storage"
)

// CollectImageRefs reads inline images from active rows, including the
// non-searchable parent rows used by parent-child chunking.
func CollectImageRefs(ctx context.Context, eng engine.DocEngine, index, datasetID, docID string) ([]entity.ImageRefOwner, error) {
	return collectImages(ctx, eng, index, datasetID, docID, nil)
}

func collectImages(ctx context.Context, eng engine.DocEngine, index, datasetID, docID string, liveIDs []string) ([]entity.ImageRefOwner, error) {
	if eng == nil {
		return nil, nil
	}
	filter := map[string]any{"doc_id": docID}
	fields := []string{"id", "doc_id", "extra"}
	if len(liveIDs) > 0 {
		filter["id"] = liveIDs
		fields = append(fields, "img_id")
	}

	var images []entity.ImageRefOwner
	err := engine.WalkRows(ctx, eng, &types.SearchRequest{
		IndexNames: []string{index}, KbIDs: []string{datasetID}, IncludeUnavailable: true,
		SelectFields: fields, Filter: filter,
	}, func(rows []map[string]any) error {
		for _, row := range rows {
			if common.FirstEngineString(row["doc_id"]) == docID {
				images = append(images, entity.ChunkImageOwners(row)...)
				if preview := common.FirstEngineString(row["img_id"]); len(liveIDs) > 0 && preview != "" {
					images = append(images, entity.ImageRefOwner{ChunkID: common.FirstEngineString(row["id"]), ImageID: preview})
				}
			}
		}
		return nil
	})
	if errors.Is(err, types.ErrIndexNotFound) {
		return nil, nil
	}
	return images, err
}

// RefreshImageOwners is only needed after an interrupted batch. Engines
// without deferred indexing already expose the rows to the cleanup query.
func RefreshImageOwners(ctx context.Context, eng engine.DocEngine, index, datasetID string) error {
	return engine.RefreshDatasetChunkIndex(ctx, eng, index, datasetID)
}

// ReclaimImageRefs checks live owners before deleting objects. A nil error
// means cleanup finished or the retry queue accepted the remaining work.
func ReclaimImageRefs(ctx context.Context, eng engine.DocEngine, index, datasetID, docID string, candidates []entity.ImageRefOwner) error {
	if len(candidates) == 0 {
		return nil
	}
	job := imageCleanup{Index: index, DatasetID: datasetID, DocID: docID, Images: candidates}
	if group, ok := common.DatasetPlacement(ctx, datasetID); ok {
		job.Placement = &group
	}
	return job.reclaim(ctx, eng, kvrocks.Get())
}

const pendingImages = "chunk-image-cleanup"

type imageCleanup struct {
	Index, DatasetID, DocID string
	Images                  []entity.ImageRefOwner
	Placement               *string `json:",omitempty"`
}

// Once the index rows are gone, only a failed cleanup needs a durable record.
func (job imageCleanup) reclaim(ctx context.Context, eng engine.DocEngine, kv *kvrocks.Client) error {
	err := job.remove(ctx, eng)
	if err == nil || kv == nil {
		return err
	}
	save, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	data, encodeErr := json.Marshal(job)
	if encodeErr != nil || !kv.SAdd(save, pendingImages, string(data)) {
		return errors.Join(err, errors.New("could not queue chunk image cleanup"))
	}
	common.Warn(fmt.Sprintf("queued cleanup for %d chunk images: %v", len(job.Images), err))
	return nil
}

// RetryImageCleanup runs on the ingestor's existing reconciliation tick.
// Recheck ownership every time, including after a document is re-parsed.
func RetryImageCleanup(ctx context.Context, eng engine.DocEngine, kv *kvrocks.Client) {
	if eng == nil || kv == nil || kv.GetClient() == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	jobs, err := kv.GetClient().SRandMemberN(ctx, pendingImages, 8).Result()
	if err != nil {
		common.Warn(fmt.Sprintf("read pending chunk images: %v", err))
		return
	}
	for _, raw := range jobs {
		var job imageCleanup
		if err := json.Unmarshal([]byte(raw), &job); err != nil {
			common.Warn(fmt.Sprintf("decode pending chunk images: %v", err))
			kv.SRem(ctx, pendingImages, raw)
			continue
		}
		count := len(job.Images)
		if err := job.remove(ctx, eng); err != nil {
			common.Warn(fmt.Sprintf("retry chunk image cleanup: %v", err))
			if len(job.Images) == count {
				continue
			}
			// Persist the remaining work before dropping the original member.
			remaining, err := json.Marshal(job)
			if err != nil || !kv.SAdd(ctx, pendingImages, string(remaining)) {
				continue
			}
		}
		kv.SRem(ctx, pendingImages, raw)
	}
}

func (job *imageCleanup) remove(ctx context.Context, eng engine.DocEngine) error {
	impl := storage.GetStorageFactory().GetStorage()
	if impl == nil || eng == nil {
		return errors.New("image cleanup requires the index and storage")
	}
	if job.Placement != nil {
		ctx = common.WithDatasetPlacement(ctx, job.DatasetID, *job.Placement)
	}
	chunks := make(map[string]struct{})
	for _, candidate := range job.Images {
		chunks[candidate.ChunkID] = struct{}{}
	}
	ids := slices.Collect(maps.Keys(chunks))
	protected := make(map[string]struct{})
	for batch := range slices.Chunk(ids, 512) {
		live, err := collectImages(ctx, eng, job.Index, job.DatasetID, job.DocID, batch)
		if err != nil {
			return err
		}
		for _, image := range live {
			protected[image.ImageID] = struct{}{}
		}
	}
	var failed []entity.ImageRefOwner
	var firstErr error
	for _, candidate := range job.Images {
		if _, keep := protected[candidate.ImageID]; keep {
			continue
		}
		key := entity.ChunkImageObjectKey(job.DatasetID, candidate.ImageID)
		if key == "" {
			continue
		}
		if err := impl.Remove(ctx, job.DatasetID, key); err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("remove chunk image %s: %w", candidate.ImageID, err)
			}
			failed = append(failed, candidate)
		}
		protected[candidate.ImageID] = struct{}{}
	}
	job.Images = failed
	return firstErr
}

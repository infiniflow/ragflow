package chunkversion

import (
	"context"
	"errors"
	"fmt"

	"ragflow/internal/common"
	"ragflow/internal/engine"
	"ragflow/internal/engine/types"
	"ragflow/internal/entity"
	"ragflow/internal/storage"
)

// CollectImageRefs reads inline images from active rows, including the
// non-searchable parent rows used by parent-child chunking.
func CollectImageRefs(ctx context.Context, eng engine.DocEngine, index, datasetID, docID string, chunkIDs []string) ([]entity.ImageRefOwner, error) {
	return collectImages(ctx, eng, index, datasetID, docID, chunkIDs, false)
}

func collectImages(ctx context.Context, eng engine.DocEngine, index, datasetID, docID string, chunkIDs []string, includePreview bool) ([]entity.ImageRefOwner, error) {
	if eng == nil {
		return nil, nil
	}
	filter := map[string]any{"doc_id": docID}
	if len(chunkIDs) > 0 {
		filter["id"] = chunkIDs
	}

	var images []entity.ImageRefOwner
	err := engine.WalkRows(ctx, eng, &types.SearchRequest{
		IndexNames: []string{index}, KbIDs: []string{datasetID}, IncludeUnavailable: true,
		SelectFields: []string{"id", "doc_id", "extra", "img_id"}, Filter: filter,
	}, func(rows []map[string]any) error {
		for _, row := range rows {
			if common.FirstEngineString(row["doc_id"]) == docID {
				images = append(images, entity.ChunkImageOwners(row)...)
				if preview := common.FirstEngineString(row["img_id"]); includePreview && preview != "" {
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

// ReclaimImageRefs removes candidates after checking current rows and
// preview images. Object keys are immutable and scoped to a chunk and run.
func ReclaimImageRefs(ctx context.Context, eng engine.DocEngine, index, datasetID, docID string, candidates []entity.ImageRefOwner) error {
	if len(candidates) == 0 {
		return nil
	}
	impl := storage.GetStorageFactory().GetStorage()
	if impl == nil || eng == nil {
		return errors.New("image cleanup requires the index and storage")
	}
	chunks := make(map[string]struct{})
	for _, candidate := range candidates {
		chunks[candidate.ChunkID] = struct{}{}
	}
	ids := make([]string, 0, len(chunks))
	for id := range chunks {
		ids = append(ids, id)
	}
	protected := make(map[string]struct{})
	const limit = 512
	for start := 0; start < len(ids); start += limit {
		batch := ids[start:min(start+limit, len(ids))]
		live, err := collectImages(ctx, eng, index, datasetID, docID, batch, true)
		if err != nil {
			return err
		}
		for _, image := range live {
			protected[image.ImageID] = struct{}{}
		}
	}
	for _, candidate := range candidates {
		if _, keep := protected[candidate.ImageID]; keep {
			continue
		}
		key := entity.ChunkImageObjectKey(datasetID, candidate.ImageID)
		if key == "" {
			continue
		}
		if err := impl.Remove(ctx, datasetID, key); err != nil {
			return fmt.Errorf("remove chunk image %s: %w", candidate.ImageID, err)
		}
		protected[candidate.ImageID] = struct{}{}
	}
	return nil
}

package chunkversion

import (
	"context"
	"testing"

	"ragflow/internal/engine"
	"ragflow/internal/engine/types"
	"ragflow/internal/entity"
)

type imageCursor struct{ engine.DocEngine }

func (imageCursor) Walk(_ context.Context, req *types.SearchRequest, visit func([]map[string]any) error) error {
	if !req.IncludeUnavailable {
		return nil
	}
	if err := visit(make([]map[string]any, 10000)); err != nil {
		return err
	}
	row := map[string]any{"id": "parent", "doc_id": "doc"}
	entity.SetChunkImageRefs(row, []entity.ChunkImageRef{{ImageID: "kb-img"}})
	return visit([]map[string]any{row})
}
func (imageCursor) Search(context.Context, *types.SearchRequest) (*types.SearchResult, error) {
	return nil, types.ErrIndexNotFound
}
func TestCollectImageRefsWalksHiddenParents(t *testing.T) {
	refs, err := CollectImageRefs(t.Context(), imageCursor{}, "idx", "kb", "doc", nil)
	if err != nil || len(refs) != 1 || refs[0].ImageID != "kb-img" {
		t.Fatalf("refs %v, err %v", refs, err)
	}
}

package chunkversion

import (
	"context"
	"errors"
	"strconv"
	"testing"

	"github.com/alicebob/miniredis/v2"

	"ragflow/internal/engine"
	"ragflow/internal/engine/kvrocks"
	"ragflow/internal/engine/types"
	"ragflow/internal/entity"
	"ragflow/internal/server/config"
	"ragflow/internal/storage"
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
	refs, err := CollectImageRefs(t.Context(), imageCursor{}, "idx", "kb", "doc")
	if err != nil || len(refs) != 1 || refs[0].ImageID != "kb-img" {
		t.Fatalf("refs %v, err %v", refs, err)
	}
}

type failingImageStore struct{ storage.Storage }

func (s failingImageStore) Remove(ctx context.Context, bucket, key string, tenantID ...string) error {
	if key == "old" {
		return errors.New("storage unavailable")
	}
	return s.Storage.Remove(ctx, bucket, key, tenantID...)
}

func TestRetryImageCleanup(t *testing.T) {
	ctx := t.Context()
	redis := miniredis.RunT(t)
	port, _ := strconv.Atoi(redis.Port())
	kv, err := kvrocks.Dial(ctx, config.KvrocksConfig{Host: redis.Host(), Port: port})
	if err != nil {
		t.Fatal(err)
	}
	defer kv.GetClient().Close()
	factory := storage.GetStorageFactory()
	defer factory.SetStorage(factory.GetStorage())
	store := storage.NewMemoryStorage()
	for _, key := range []string{"img", "old", "other"} {
		if err := store.Put(ctx, "kb", key, []byte("test")); err != nil {
			t.Fatal(err)
		}
	}
	factory.SetStorage(failingImageStore{store})
	job := imageCleanup{
		Index: "idx", DatasetID: "kb", DocID: "doc",
		Images: []entity.ImageRefOwner{
			{ChunkID: "parent", ImageID: "kb-old"},
			{ChunkID: "parent", ImageID: "kb-other"},
			{ChunkID: "parent", ImageID: "kb-img"},
		},
	}
	if err := job.reclaim(ctx, imageCursor{}, kv); err == nil {
		t.Fatal("expected a failed removal")
	}
	if store.ObjExist(ctx, "kb", "other") || !store.ObjExist(ctx, "kb", "img") {
		t.Fatal("failed removal blocked another removal or deleted a live image")
	}
	// An unavailable index leaves ownership unknown until the retry.
	job.Images = job.Images[:2]
	if err := job.reclaim(ctx, nil, kv); err == nil {
		t.Fatal("expected an unavailable index")
	}
	if pending, err := kv.SMembers(ctx, pendingImages); err != nil || len(pending) != 2 {
		t.Fatalf("pending %v, error %v", pending, err)
	}
	kv.SAdd(ctx, pendingImages, "{")
	RetryImageCleanup(ctx, imageCursor{}, kv)
	if pending, err := kv.SMembers(ctx, pendingImages); err != nil || len(pending) != 1 {
		t.Fatalf("only the failed image should remain: %v, error %v", pending, err)
	}
	factory.SetStorage(store)
	RetryImageCleanup(ctx, imageCursor{}, kv)
	if store.ObjExist(ctx, "kb", "old") || !store.ObjExist(ctx, "kb", "img") || len(redis.Keys()) != 0 {
		t.Fatalf("retry did not settle: %v", redis.Keys())
	}
}

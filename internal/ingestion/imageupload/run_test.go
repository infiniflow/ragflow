package imageupload

import (
	"context"
	"errors"
	"maps"
	"reflect"
	"slices"
	"testing"

	"ragflow/internal/entity"
	"ragflow/internal/ingestion/chunkcache"
)

type journalStore struct {
	chunkcache.Store
	keys map[string]map[string]bool
}

func (s *journalStore) SAdd(_ context.Context, key, member string) bool {
	if s.keys[key] == nil {
		s.keys[key] = make(map[string]bool)
	}
	s.keys[key][member] = true
	return true
}

func TestImageJournalUsesRunAndContentIdentity(t *testing.T) {
	cache := &journalStore{keys: make(map[string]map[string]bool)}
	runID := "parse-1"
	task := &entity.IngestionTask{ID: "task", DocumentID: "doc", DatasetID: "dataset", PipelineLogID: &runID}
	objectKey := func(task *entity.IngestionTask, index int, content string) string {
		t.Helper()
		run := &Run{Task: task, Cache: cache}
		key, err := run.Register(t.Context(), "chunk", index, []byte(content))
		if err != nil {
			t.Fatal(err)
		}
		return key
	}
	key := objectKey(task, 0, "image")
	if restarted := objectKey(task, 0, "image"); restarted != key {
		t.Fatalf("restart changed image identity from %s to %s", key, restarted)
	}
	if objectKey(task, 0, "new bytes") == key || objectKey(task, 1, "image") == key {
		t.Fatal("different slot or image bytes reused an object key")
	}
	logBefore := cache.keys[journalKey(task)]
	runID = "parse-2"
	if objectKey(task, 0, "image") == key || reflect.DeepEqual(logBefore, cache.keys[journalKey(task)]) {
		t.Fatal("new run reused an earlier run's key or journal")
	}
}

func (s *journalStore) SMembers(_ context.Context, key string) ([]string, error) {
	return slices.Collect(maps.Keys(s.keys[key])), nil
}

func (s *journalStore) Delete(_ context.Context, key string) bool {
	delete(s.keys, key)
	return true
}

func TestImageSettlement(t *testing.T) {
	ctx := t.Context()
	runID := "parse"
	task := &entity.IngestionTask{ID: "task", DocumentID: "doc", DatasetID: "kb", PipelineLogID: &runID}
	cache := &journalStore{keys: make(map[string]map[string]bool)}
	run := &Run{Cache: cache, Task: task}
	register := func(slot int) entity.ImageRefOwner {
		t.Helper()
		key, err := run.Register(ctx, "chunk", slot, []byte("image"))
		if err != nil {
			t.Fatal(err)
		}
		return entity.ImageRefOwner{ChunkID: "chunk", ImageID: "kb-" + key}
	}
	published, pending := register(0), register(1)
	row := map[string]any{"id": "chunk"}
	entity.SetChunkImageRefs(row, []entity.ChunkImageRef{{ImageID: published.ImageID}})
	run.MarkPublished([]map[string]any{row})

	failure := errors.New("storage unavailable")
	var reclaimed []entity.ImageRefOwner
	reclaim := func(refs []entity.ImageRefOwner) error {
		reclaimed = append(reclaimed, refs...)
		return failure
	}
	if err := run.Settle(ctx, reclaim); !errors.Is(err, failure) {
		t.Fatalf("settlement error = %v, want %v", err, failure)
	}
	if !slices.Equal(reclaimed, []entity.ImageRefOwner{pending}) {
		t.Fatalf("reclaim must exclude published images, got %v", reclaimed)
	}

	failure, reclaimed = nil, nil
	if err := run.Settle(ctx, reclaim); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(reclaimed, []entity.ImageRefOwner{pending}) || len(cache.keys) != 0 {
		t.Fatalf("retry reclaimed %v, remaining journal %v", reclaimed, cache.keys)
	}
}

func TestImageSettlementDeferredAfterFailedCompensation(t *testing.T) {
	runID := "parse"
	task := &entity.IngestionTask{ID: "task", DocumentID: "doc", DatasetID: "kb", PipelineLogID: &runID}
	cache := &journalStore{keys: make(map[string]map[string]bool)}
	run := &Run{Cache: cache, Task: task}
	if _, err := run.Register(t.Context(), "chunk", 0, []byte("image")); err != nil {
		t.Fatal(err)
	}
	run.DeferSettlement()
	err := run.Settle(t.Context(), func([]entity.ImageRefOwner) error {
		t.Fatal("must not reclaim images while index visibility is unknown")
		return nil
	})
	if err != nil || len(cache.keys[journalKey(task)]) != 1 {
		t.Fatalf("deferred settlement must retain the journal, got %v, %v", cache.keys, err)
	}
}

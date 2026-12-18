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

package component

import (
	"errors"
	"slices"
	"testing"

	"ragflow/internal/entity"
)

func TestImageJournalUsesRunAndContentIdentity(t *testing.T) {
	cache := newMemCacheStore()
	runID := "parse-1"
	task := &entity.IngestionTask{ID: "task", DocumentID: "doc", DatasetID: "dataset", PipelineLogID: &runID}
	objectKey := func(run *ImageUploadRun, index int, content string) string {
		t.Helper()
		key, err := run.Register(t.Context(), "chunk", index, []byte(content))
		if err != nil {
			t.Fatal(err)
		}
		return key
	}
	run := NewImageUploadRun(task, cache)
	key := objectKey(run, 0, "image")
	if restarted := objectKey(NewImageUploadRun(task, cache), 0, "image"); restarted != key {
		t.Fatalf("restart changed image identity from %s to %s", key, restarted)
	}
	if objectKey(run, 0, "new bytes") == key || objectKey(run, 1, "image") == key {
		t.Fatal("different slot or image bytes reused an object key")
	}
	runID = "parse-2"
	next := NewImageUploadRun(task, cache)
	if objectKey(next, 0, "image") == key || objectKey(run, 0, "image") != key || len(cache.sets) != 2 {
		t.Fatal("new run reused an earlier run's key or journal")
	}
}

func TestImageSettlement(t *testing.T) {
	ctx := t.Context()
	runID := "parse"
	task := &entity.IngestionTask{ID: "task", DocumentID: "doc", DatasetID: "kb", PipelineLogID: &runID}
	cache := newMemCacheStore()
	run := NewImageUploadRun(task, cache)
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
	if !slices.Equal(reclaimed, []entity.ImageRefOwner{pending}) || len(cache.sets) != 0 {
		t.Fatalf("retry reclaimed %v, remaining journal %v", reclaimed, cache.sets)
	}
}

func TestImageSettlementDeferredAfterFailedCompensation(t *testing.T) {
	runID := "parse"
	task := &entity.IngestionTask{ID: "task", DocumentID: "doc", DatasetID: "kb", PipelineLogID: &runID}
	cache := newMemCacheStore()
	run := NewImageUploadRun(task, cache)
	if _, err := run.Register(t.Context(), "chunk", 0, []byte("image")); err != nil {
		t.Fatal(err)
	}
	run.DeferSettlement()
	err := run.Settle(t.Context(), func([]entity.ImageRefOwner) error {
		t.Fatal("must not reclaim images while index visibility is unknown")
		return nil
	})
	if err != nil || len(cache.sets[run.journal]) != 1 {
		t.Fatalf("deferred settlement must retain the journal, got %v, %v", cache.sets, err)
	}
}

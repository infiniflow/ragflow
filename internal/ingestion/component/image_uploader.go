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
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"ragflow/internal/entity"
	"ragflow/internal/ingestion/chunkcache"
)

// ImageUploader stores a chunk's raw image bytes and returns the img_id
// reference to persist in the index. It is the write-side counterpart to
// FetchBinary: injected into the chunker so the chunker can upload cropped /
// extracted images on the spot and drop the bytes, instead of carrying them
// across the component boundary.
type ImageUploader func(ctx context.Context, kbID, chunkID string, data []byte) (imgID string, err error)

func chunkImageID(kbID, key string) string {
	return kbID + "-" + key
}

// DefaultImageUploader stores the original bytes and returns their index ID.
func DefaultImageUploader(ctx context.Context, kbID, chunkID string, data []byte) (string, error) {
	storageImpl := resolveStorage()
	if storageImpl == nil {
		return "", fmt.Errorf("no storage backend registered")
	}
	if err := storageImpl.Put(ctx, kbID, chunkID, data); err != nil {
		return "", fmt.Errorf("store chunk image (%q,%q): %w", kbID, chunkID, err)
	}
	return chunkImageID(kbID, chunkID), nil
}

type imageUploadRunKey struct{}

// ImageUploadRun tracks inline images until the index acknowledges their owners.
type ImageUploadRun struct {
	DatasetID, DocumentID string
	Enabled               bool
	journal               string
	cache                 chunkcache.Store
	published             map[string]struct{}
	deferSettlement       bool
}

func NewImageUploadRun(task *entity.IngestionTask, cache chunkcache.Store) *ImageUploadRun {
	run := &ImageUploadRun{cache: cache}
	if task != nil {
		run.DatasetID, run.DocumentID = task.DatasetID, task.DocumentID
		if task.ID != "" && task.PipelineLogID != nil && *task.PipelineLogID != "" {
			run.journal = "chunk-image-refs:" + task.ID + ":" + *task.PipelineLogID
		}
	}
	return run
}

func WithImageUploadRun(ctx context.Context, run *ImageUploadRun) context.Context {
	return context.WithValue(ctx, imageUploadRunKey{}, run)
}

func ImageUploadRunFromContext(ctx context.Context) *ImageUploadRun {
	run, _ := ctx.Value(imageUploadRunKey{}).(*ImageUploadRun)
	return run
}

// Register records the intended write before the object store receives bytes.
func (r *ImageUploadRun) Register(ctx context.Context, chunkID string, index int, data []byte) (string, error) {
	if r.journal == "" || r.DocumentID == "" || r.DatasetID == "" || r.cache == nil {
		return "", errors.New("chunk image upload requires an ingestion run and journal")
	}
	// Keep the content identity stable. A separate suffix isolates concurrent
	// writers so that a cancelled run cannot reclaim a later upload.
	h := sha256.New()
	fmt.Fprintf(h, "%s\x00%d\x00", chunkID, index)
	h.Write(data)
	run := sha256.Sum256([]byte(r.journal))
	key := fmt.Sprintf("chunk-image-%x.%x", h.Sum(nil), run[:16])
	entry, err := json.Marshal(entity.ImageRefOwner{ChunkID: chunkID, ImageID: chunkImageID(r.DatasetID, key)})
	if err != nil {
		return "", err
	}
	if !r.cache.SAdd(ctx, r.journal, string(entry)) {
		return "", errors.New("could not register chunk image upload")
	}
	return key, nil
}

// MarkPublished protects acknowledged rows even before the engine's search refresh.
func (r *ImageUploadRun) MarkPublished(rows []map[string]any) {
	if r == nil {
		return
	}
	r.published = make(map[string]struct{})
	for _, row := range rows {
		for _, ref := range entity.StoredChunkImageRefs(row) {
			r.published[ref.ImageID] = struct{}{}
		}
	}
}

// DeferSettlement keeps the journal when indexing ended with unknown visibility.
func (r *ImageUploadRun) DeferSettlement() {
	if r != nil {
		r.deferSettlement = true
	}
}

// Settle clears the journal once unpublished images have been reclaimed
// or handed off to the cleanup queue.
func (r *ImageUploadRun) Settle(ctx context.Context, reclaim func([]entity.ImageRefOwner) error) error {
	if r.deferSettlement || r.journal == "" || r.cache == nil {
		return nil
	}
	raw, err := r.cache.SMembers(ctx, r.journal)
	if err != nil || len(raw) == 0 {
		return err
	}
	entries := make([]entity.ImageRefOwner, 0, len(raw))
	for _, value := range raw {
		var entry entity.ImageRefOwner
		if err := json.Unmarshal([]byte(value), &entry); err != nil {
			return fmt.Errorf("decode pending chunk image: %w", err)
		}
		if _, ok := r.published[entry.ImageID]; !ok {
			entries = append(entries, entry)
		}
	}
	if len(entries) > 0 {
		if err := reclaim(entries); err != nil {
			return err
		}
	}
	// The cleanup queue can accept work after the original deadline.
	clear, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	if !r.cache.Delete(clear, r.journal) {
		return errors.New("could not clear chunk image upload journal")
	}
	return nil
}

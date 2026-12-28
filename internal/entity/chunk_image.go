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

package entity

import (
	"encoding/json"
	"fmt"
	"maps"
	"strings"
)

// ImageRefOwner identifies the indexed row an independently stored image belongs to.
type ImageRefOwner struct {
	ChunkID string `json:"chunk_id"`
	ImageID string `json:"image_id"`
}

// ChunkImageRef locates one stored image in a chunk's full text using a
// zero-based Unicode code point offset. PDF positions are optional.
type ChunkImageRef struct {
	ImageID     string      `json:"image_id"`
	TextOffset  int         `json:"text_offset"`
	Caption     string      `json:"caption,omitempty"`
	MatchRank   int         `json:"match_rank,omitempty"` // One-based retrieval rank among this passage’s matched images.
	Page        int         `json:"page,omitempty"`
	Positions   [][]float64 `json:"positions,omitempty"`
	RowIndex    *int        `json:"row_index,omitempty"`
	ColumnIndex *int        `json:"column_index,omitempty"`
}

const ChunkImageRefsKey = "image_refs"

// SourceImageID links a description child to an image owned by its parent.
// Unlike image_refs, this pointer never claims ownership of the object.
func SourceImageID(row map[string]any) string {
	extra, _ := row["extra"].(map[string]any)
	id, _ := extra["source_image_id"].(string)
	return id
}

// StoredChunkImages reads the image references and the source image ID.
func StoredChunkImages(row map[string]any) ([]ChunkImageRef, string) {
	extra, _ := row["extra"].(map[string]any)
	id, _ := extra["source_image_id"].(string)
	return decodeChunkImageRefs(extra[ChunkImageRefsKey]), id
}

// DecodeChunkImageRefs handles both indexed rows and formatted API references.
func DecodeChunkImageRefs(row map[string]any) []ChunkImageRef {
	if raw, ok := row[ChunkImageRefsKey]; ok {
		return decodeChunkImageRefs(raw)
	}
	return StoredChunkImageRefs(row)
}

// StoredChunkImageRefs reads the persisted representation of the image list.
func StoredChunkImageRefs(row map[string]any) []ChunkImageRef {
	refs, _ := StoredChunkImages(row)
	return refs
}

// SetChunkImageRefs updates a copy of the metadata so snapshots keep their original references.
func SetChunkImageRefs(row map[string]any, refs []ChunkImageRef) error {
	stored, err := ChunkExtraObject(row["extra"])
	if err != nil {
		return fmt.Errorf("update image refs: %w", err)
	}
	extra := maps.Clone(stored)
	if refs == nil {
		refs = []ChunkImageRef{}
	}
	extra[ChunkImageRefsKey] = refs
	row["extra"] = extra
	return nil
}

// ChunkImageObjectKey validates the dataset prefix before accessing storage.
func ChunkImageObjectKey(datasetID, imageID string) string {
	key, ok := strings.CutPrefix(imageID, datasetID+"-")
	if !ok || datasetID == "" || key == "" {
		return ""
	}
	return key
}

func decodeChunkImageRefs(value any) []ChunkImageRef {
	if value == nil {
		return nil
	}
	refs, ok := value.([]ChunkImageRef)
	if !ok {
		raw, err := json.Marshal(value)
		if err != nil || json.Unmarshal(raw, &refs) != nil {
			return nil
		}
	}
	var valid []ChunkImageRef
	for _, ref := range refs {
		if ref.ImageID != "" && ref.TextOffset >= 0 {
			valid = append(valid, ref)
		}
	}
	return valid
}

// ProjectChunkImageRefs moves inline references out of the storage envelope for display.
func ProjectChunkImageRefs(row map[string]any) {
	extra, _ := row["extra"].(map[string]any)
	if _, exists := extra[ChunkImageRefsKey]; !exists {
		return
	}
	if refs := decodeChunkImageRefs(extra[ChunkImageRefsKey]); len(refs) > 0 {
		row[ChunkImageRefsKey] = refs
	}
	extra = maps.Clone(extra)
	delete(extra, ChunkImageRefsKey)
	if len(extra) == 0 {
		delete(row, "extra")
	} else {
		row["extra"] = extra
	}
}

func ChunkImageOwners(row map[string]any) []ImageRefOwner {
	id, _ := row["id"].(string)
	if id == "" {
		return nil
	}
	var owners []ImageRefOwner
	for _, ref := range StoredChunkImageRefs(row) {
		owners = append(owners, ImageRefOwner{ChunkID: id, ImageID: ref.ImageID})
	}
	return owners
}

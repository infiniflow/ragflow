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

package indexdoc

import (
	"strings"

	"ragflow/internal/common"
	"ragflow/internal/entity"
	"ragflow/internal/ingestion/component/schema"
)

// MaterializeParentChunks turns the chunker's transient parent text into
// hidden index rows and links every child row to its parent. A parent ID is
// scoped to its dataset and document so equal parent text from separate
// documents or datasets cannot overwrite each other in a shared index.
//
// Every parent row also receives a chunk_order_int from the range reserved for
// parents (common.ParentChunkOrderBase + k, where k follows the order in which
// the parents are discovered, i.e. the reading order of the first child
// referencing each one), while source chunks stay in [0, ParentChunkOrderBase).
// That keeps every source chunk — the ones just ingested and the ones a user
// adds later through AddChunk — ahead of every parent on every engine:
// Elasticsearch already placed parents last because the field was simply absent
// on the parent row (a missing sort key counts as greatest), but Infinity cannot
// express "absent": an unwritten column falls back to the mapping default 0
// (conf/infinity_mapping.json), which tied every parent with the first source
// chunk, so the management chunk list listed parents first and sliced that tie
// group differently on every page (LIMIT/OFFSET).
//
// Unnumbered pipelines leave parent order unset unless an image owner needs
// the reserved range to identify it after a text edit.
func MaterializeParentChunks(datasetID string, chunks []map[string]any) []map[string]any {
	byID := make(map[string]map[string]any)
	parents := make([]map[string]any, 0)
	order := common.ParentChunkOrderBase
	ordered := chunksOrdered(chunks)

	for _, chunk := range chunks {
		mom := schema.ParentText(chunk)
		content, _ := chunk[schema.ParentContentKey].(string)
		delete(chunk, schema.ParentContentKey)
		delete(chunk, "mom")
		delete(chunk, "mom_with_weight")
		imageIdentity, _ := chunk[schema.ParentImageIdentityKey].(string)
		imageRefs := chunk[schema.ParentImageRefsKey]
		delete(chunk, schema.ParentImageIdentityKey)
		delete(chunk, schema.ParentImageRefsKey)
		if mom == "" {
			continue
		}

		docID, _ := chunk["doc_id"].(string)
		if docID == "" {
			continue
		}
		parentID := common.ParentChunkID(datasetID, docID, mom, imageIdentity)
		chunk["mom_id"] = parentID
		parent, exists := byID[parentID]
		if !exists {
			parent = map[string]any{
				"id":                  parentID,
				"content_with_weight": mom,
				"available_int":       0,
			}
			for _, field := range []string{
				"doc_id", "docnm_kwd", "position_int", "create_timestamp_flt",
				"page_num_int", "top_int",
			} {
				if value, exists := chunk[field]; exists {
					parent[field] = value
				}
			}
			if ordered || imageIdentity != "" {
				parent["chunk_order_int"] = order
				order++
			}
			byID[parentID] = parent
			parents = append(parents, parent)
		}
		if strings.TrimSpace(content) != "" {
			parent["content_with_weight"] = content
		}
		// Only one child carries the references, and it may arrive after its siblings.
		if imageRefs != nil || (!exists && imageIdentity != "") {
			refs := entity.DecodeChunkImageRefs(map[string]any{entity.ChunkImageRefsKey: imageRefs})
			if refs == nil {
				refs = []entity.ChunkImageRef{}
			}
			parent["extra"] = map[string]any{entity.ChunkImageRefsKey: refs}
		}
	}
	return parents
}

// chunksOrdered reports whether the document's source chunks are numbered at
// all. The tokenizer numbers every surviving chunk; a pipeline without one
// leaves the field unset, and those documents keep their previous placement
// instead of getting invented order values.
func chunksOrdered(chunks []map[string]any) bool {
	for _, chunk := range chunks {
		if _, ok := common.GetInt(chunk["chunk_order_int"]); ok {
			return true
		}
	}
	return false
}

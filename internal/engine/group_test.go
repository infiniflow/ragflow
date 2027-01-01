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

package engine

import (
	"context"
	"testing"

	"ragflow/internal/engine/opensearch"
	"ragflow/internal/engine/types"
)

// Compile-time capability assertions for OpenSearch parity with Elasticsearch.
var (
	_ ChunkGrouper            = (*opensearch.Engine)(nil)
	_ types.RowWalker         = (*opensearch.Engine)(nil)
	_ types.MetadataRowWalker = (*opensearch.Engine)(nil)
)

type unsupportedGrouperWithCursor struct {
	*cursorEngine
	groupAttempted bool
}

func (e *unsupportedGrouperWithCursor) GroupChunks(context.Context, types.ChunkGroupRequest, types.ChunkGroupVisitor) error {
	e.groupAttempted = true
	return types.ErrChunkGroupingUnsupported
}

func TestVisitChunkGroupsFallbackPrefersRowWalker(t *testing.T) {
	ce := &cursorEngine{
		page: []map[string]any{
			{"topic_kwd": "keep", "content_with_weight": "body"},
			{"topic_kwd": "skip-empty", "content_with_weight": ""},
		},
	}
	eng := &unsupportedGrouperWithCursor{cursorEngine: ce}

	var got []types.ChunkGroup
	err := VisitChunkGroups(context.Background(), eng, types.ChunkGroupRequest{
		IndexName:              "ragflow_t",
		DatasetID:              "kb-1",
		Fields:                 []string{"topic_kwd"},
		RequireNonEmptyContent: true,
	}, 0, func(g types.ChunkGroup) error {
		got = append(got, g)
		return nil
	})
	if err != nil {
		t.Fatalf("VisitChunkGroups: %v", err)
	}
	if !eng.groupAttempted || !ce.walked {
		t.Fatalf("groupAttempted=%t walked=%t, want both true", eng.groupAttempted, ce.walked)
	}
	if len(got) != 1 || got[0].Fields["topic_kwd"] != "keep" || got[0].Count != 1 {
		t.Fatalf("got = %+v, want single non-empty group for keep", got)
	}
	if _, leaked := got[0].Fields["content_with_weight"]; leaked {
		t.Fatalf("projected content_with_weight leaked into group fields: %+v", got[0].Fields)
	}
}

func TestVisitChunkGroupsOffsetFallbackAdvancesByReturnedRows(t *testing.T) {
	eng := &pagingEngine{
		rows:  walkRows(5),
		total: 5,
		cap:   2,
	}
	var ids []any
	err := VisitChunkGroups(context.Background(), eng, types.ChunkGroupRequest{
		IndexName: "ragflow_t",
		DatasetID: "kb-1",
		Fields:    []string{"id"},
	}, 0, func(g types.ChunkGroup) error {
		ids = append(ids, g.Fields["id"])
		return nil
	})
	if err != nil {
		t.Fatalf("VisitChunkGroups: %v", err)
	}
	if len(ids) != 5 {
		t.Fatalf("visited %v, want all 5 rows without skipping short-page gaps", ids)
	}
}

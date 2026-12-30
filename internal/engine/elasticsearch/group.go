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

package elasticsearch

import (
	"bytes"
	"context"
	"io"

	"ragflow/internal/engine/internal/esoscommon"
	"ragflow/internal/engine/types"
)

func (e *Engine) GroupChunks(ctx context.Context, req types.ChunkGroupRequest, visit types.ChunkGroupVisitor) error {
	return esoscommon.GroupChunks(ctx, esoscommon.GroupChunksConfig{
		EngineLabel:      "elasticsearch",
		ScriptedFieldKey: "runtime_mappings",
		BuildQuery: func(filter map[string]any, kbIDs []string) map[string]any {
			return buildBoolQueryFromCondition(filter, kbIDs, false, false)
		},
		PerformSearch: e.performChunkGroupSearch,
	}, req, visit)
}

func (e *Engine) performChunkGroupSearch(ctx context.Context, indexName string, payload []byte) (int, string, io.ReadCloser, error) {
	res, err := e.client.Search(
		e.client.Search.WithContext(ctx),
		e.client.Search.WithIndex(indexName),
		e.client.Search.WithBody(bytes.NewReader(payload)),
		e.client.Search.WithAllowPartialSearchResults(false),
	)
	if err != nil {
		return 0, "", nil, err
	}
	return res.StatusCode, res.Status(), res.Body, nil
}

func chunkGroupQuery(req types.ChunkGroupRequest, filter map[string]any) (body, composite map[string]any, scriptedFields []string) {
	query := buildBoolQueryFromCondition(filter, []string{req.DatasetID}, false, false)
	return esoscommon.BuildChunkGroupQuery(req, query, "runtime_mappings")
}

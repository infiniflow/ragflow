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

package agentic_rag

import (
	"context"
	"testing"

	"ragflow/internal/engine"
	enginetypes "ragflow/internal/engine/types"
)

type structureRouteEngine struct {
	engine.DocEngine
	name     string
	searches int
	kbIDs    []string
}

func (e *structureRouteEngine) Search(_ context.Context, req *enginetypes.SearchRequest) (*enginetypes.SearchResult, error) {
	e.searches++
	if req != nil {
		e.kbIDs = append([]string(nil), req.KbIDs...)
	}
	return &enginetypes.SearchResult{
		Chunks: []map[string]interface{}{{"id": "chunk-1", "content_with_weight": e.name}},
		Total:  1,
	}, nil
}

func TestStructureNodeLoaderReachesGroupEngine(t *testing.T) {
	primary := &structureRouteEngine{name: "primary"}
	grouped := &structureRouteEngine{name: "ictihat"}
	routing := engine.NewRoutingEngine(primary, map[string]engine.DocEngine{"ictihat": grouped}, func(_ context.Context, datasetID string) (string, error) {
		if datasetID == "kb-ictihat" {
			return "ictihat", nil
		}
		return "", nil
	})
	previous := engine.Get()
	engine.SetDocEngine(routing)
	t.Cleanup(func() { engine.SetDocEngine(previous) })

	ctx := WithDatasetTenants(context.Background(), map[string]string{"kb-ictihat": "t"})
	loaded := structureNodeLoader(ctx, []string{"kb-ictihat"}, []string{"chunk-1"})
	if len(loaded) != 1 || loaded[0].text != "ictihat" {
		t.Fatalf("loaded = %+v", loaded)
	}
	if primary.searches != 0 || grouped.searches != 1 || len(grouped.kbIDs) != 1 || grouped.kbIDs[0] != "kb-ictihat" {
		t.Fatalf("structure search primary=%d group=%d kbIDs=%v", primary.searches, grouped.searches, grouped.kbIDs)
	}
}

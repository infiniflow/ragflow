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

package enginetest

import (
	"context"

	"ragflow/internal/engine"
	"ragflow/internal/engine/types"
)

// RouteSearchEngine records dataset-scoped searches for routing tests.
type RouteSearchEngine struct {
	engine.DocEngine
	Name     string
	Searches int
	KbIDs    []string
}

func (e *RouteSearchEngine) GetType() string {
	if e.Name == "" {
		return string(engine.EngineElasticsearch)
	}
	return e.Name
}

func (e *RouteSearchEngine) Search(_ context.Context, req *types.SearchRequest) (*types.SearchResult, error) {
	e.Searches++
	if req != nil {
		e.KbIDs = append([]string(nil), req.KbIDs...)
	}
	return &types.SearchResult{
		Chunks: []map[string]interface{}{{
			"id":                  "chunk-1",
			"content_with_weight": e.Name,
			"q_2_vec":             []float64{0.2, 0.8},
		}},
		Total: 1,
	}, nil
}

// IctihatRouting sends kb-ictihat to grouped and every other dataset to primary.
func IctihatRouting(primary, grouped engine.DocEngine) *engine.RoutingEngine {
	return engine.NewRoutingEngine(primary, map[string]engine.DocEngine{"ictihat": grouped}, func(_ context.Context, datasetID string) (string, error) {
		if datasetID == "kb-ictihat" {
			return "ictihat", nil
		}
		return "", nil
	})
}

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
	"ragflow/internal/engine/enginetest"
)

func TestStructureNodeLoaderReachesGroupEngine(t *testing.T) {
	primary := &enginetest.RouteSearchEngine{Name: "primary"}
	grouped := &enginetest.RouteSearchEngine{Name: "ictihat"}
	routing := enginetest.IctihatRouting(primary, grouped)
	previous := engine.Get()
	engine.SetDocEngine(routing)
	t.Cleanup(func() { engine.SetDocEngine(previous) })

	ctx := WithDatasetTenants(context.Background(), map[string]string{"kb-ictihat": "t"})
	loaded := structureNodeLoader(ctx, []string{"kb-ictihat"}, []string{"chunk-1"})
	if len(loaded) != 1 || loaded[0].text != "ictihat" {
		t.Fatalf("loaded = %+v", loaded)
	}
	if primary.Searches != 0 || grouped.Searches != 1 || len(grouped.KbIDs) != 1 || grouped.KbIDs[0] != "kb-ictihat" {
		t.Fatalf("structure search primary=%d group=%d kbIDs=%v", primary.Searches, grouped.Searches, grouped.KbIDs)
	}
}

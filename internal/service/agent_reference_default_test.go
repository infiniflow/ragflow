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

package service

import (
	"testing"

	"ragflow/internal/agent/canvas"
	"ragflow/internal/agent/runtime"
)

func TestAgentRunReferencePayloadDefaultsCitationWhenParamOmitted(t *testing.T) {
	state := runtime.NewCanvasState("run", "session")
	state.SetRetrievalReferences(
		[]map[string]any{{"id": "c1", "content": "source content", "document_name": "source.pdf"}},
		[]map[string]any{{"doc_id": "d1", "doc_name": "source.pdf", "count": 1}},
	)
	c := &canvas.Canvas{Components: map[string]canvas.CanvasComponent{
		"agent_0": {Obj: canvas.CanvasComponentObj{ComponentName: "Agent", Params: map[string]any{}}},
	}}
	state.SetVar("agent_0", "content", "answer [ID:c1]")

	ref := agentRunReferencePayload(c, state, nil)
	chunks, _ := ref["chunks"].([]any)
	aggs, _ := ref["doc_aggs"].([]any)
	if len(chunks) != 1 || len(aggs) != 1 {
		t.Fatalf("reference = %#v, want citation chunks and document aggregates for Agent DSL without cite", ref)
	}

	explicitFalse := &canvas.Canvas{Components: map[string]canvas.CanvasComponent{
		"agent_0": {Obj: canvas.CanvasComponentObj{ComponentName: "Agent", Params: map[string]any{"cite": false}}},
	}}
	ref = agentRunReferencePayload(explicitFalse, state, nil)
	if _, hasAggs := ref["doc_aggs"]; hasAggs {
		t.Fatalf("explicit cite=false reference = %#v, want doc_aggs omitted", ref)
	}
}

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

	"ragflow/internal/agent/runtime"

	"gorm.io/gorm"
)

// PostChunkDirectRequest carries every input a single-chunk post-process needs
// as explicit fields. Nothing is hidden in the context: the caller supplies
// the tenant, model, language and DSL params directly. This is the seam the
// chunk edit path uses to run the same Extractor logic as the ingestion
// pipeline without going through a canvas (no progress windows, no per-run
// cache warmup).
type PostChunkDirectRequest struct {
	DB              *gorm.DB
	TenantID        string
	LLMID           string
	Lang            string
	ExtractorParams map[string]any
	Chunks          []map[string]any
}

// RunPostChunkDirect runs the production Extractor stage (Invoke) over an
// already-chunked set of rows, using explicit parameters. Model/target
// resolution is derived from the TenantID in the request (injected into a
// local state), so a caller never has to smuggle a CanvasState through the
// context. Delegating to Invoke — rather than re-listing phases locally — is
// what keeps the API edit path identical to the ingestion canvas: every phase
// (including Tags and any future one) runs, and disabled phases never touch
// the LLM.
func RunPostChunkDirect(ctx context.Context, req PostChunkDirectRequest) (map[string]any, error) {
	if len(req.Chunks) == 0 {
		return map[string]any{
			"chunks":        []map[string]any{},
			"output_format": "chunks",
		}, nil
	}

	// Build the one production Extractor component and invoke it as a whole.
	// Re-listing individual phases here (as an early version did) silently
	// dropped the Tags phase and would drop any future phase: the API edit path
	// must run the exact same Extractor the ingestion canvas runs.
	comp, err := NewExtractorComponent(req.ExtractorParams)
	if err != nil {
		return nil, err
	}

	// The production Extractor resolves its LLM target and tenant from the
	// CanvasState on the context. Inject the explicit tenant here so a caller
	// never has to smuggle a state through from the request handler.
	state := runtime.NewCanvasState("", "")
	state.SetGlobal("tenant_id", req.TenantID)
	runCtx := runtime.WithState(ctx, state)

	inputs := map[string]any{
		"llm_id":        req.LLMID,
		"lang":          req.Lang,
		"chunks":        req.Chunks,
		"output_format": "chunks",
	}
	return comp.Invoke(runCtx, req.DB, inputs)
}

// PostChunkDirectFunc is the seam type for the direct executor, injected by
// callers (and tests) so the chunk post-process path stays testable.
type PostChunkDirectFunc func(ctx context.Context, req PostChunkDirectRequest) (map[string]any, error)

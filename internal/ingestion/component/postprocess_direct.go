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
	"fmt"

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

// RunPostChunkDirect runs the Extractor stage over an already-chunked set of
// rows using explicit parameters. Model/target resolution is derived from the
// TenantID in the request (injected into a local state), so a caller never has
// to smuggle a CanvasState through the context. Only the extraction phases that
// are enabled in ExtractorParams run; disabled phases never touch the LLM.
func RunPostChunkDirect(ctx context.Context, req PostChunkDirectRequest) (map[string]any, error) {
	out := map[string]any{
		"chunks":        req.Chunks,
		"output_format": "chunks",
	}
	if len(req.Chunks) == 0 {
		return out, nil
	}

	// Reuse the production param parsing (toggles, top_n, prompts) rather than
	// duplicating it here; Param is the exported, already-parsed config.
	built, err := NewExtractorComponent(req.ExtractorParams)
	if err != nil {
		return nil, err
	}
	comp, ok := built.(*ExtractorComponent)
	if !ok {
		return nil, fmt.Errorf("extractor: unexpected component type %T", built)
	}
	param := comp.Param

	// Inject the explicit tenant into a local state so the existing,
	// well-tested model resolver sees it without the caller passing a state.
	state := runtime.NewCanvasState("", "")
	state.SetGlobal("tenant_id", req.TenantID)
	runCtx := runtime.WithState(ctx, state)

	in := extractorInputs{
		llmID:   req.LLMID,
		lang:    req.Lang,
		chunks:  req.Chunks,
		modelID: extractorCacheModelID(runCtx, req.DB, req.LLMID),
	}

	// Run only the enabled phases directly — no progress windows, no cache
	// warmup, matching the "single chunk edit" requirement.
	if param.Keywords.Enabled {
		for _, ck := range in.chunks {
			text := extractorChunkText(ck)
			if err := comp.runAutoKeywords(runCtx, req.DB, in, ck, text); err != nil {
				return nil, fmt.Errorf("extractor: keywords: %w", err)
			}
		}
	}
	if param.Questions.Enabled {
		for _, ck := range in.chunks {
			text := extractorChunkText(ck)
			if err := comp.runAutoQuestions(runCtx, req.DB, in, ck, text); err != nil {
				return nil, fmt.Errorf("extractor: questions: %w", err)
			}
		}
	}
	if param.Summary.Enabled {
		for _, ck := range in.chunks {
			text := extractorChunkText(ck)
			if err := comp.runAutoSummary(runCtx, req.DB, in, ck, text); err != nil {
				return nil, fmt.Errorf("extractor: summary: %w", err)
			}
		}
	}
	if param.Metadata.Enabled {
		for _, ck := range in.chunks {
			text := extractorChunkText(ck)
			if err := comp.runEnableMetadata(runCtx, req.DB, in, ck, text); err != nil {
				return nil, fmt.Errorf("extractor: metadata: %w", err)
			}
		}
	}
	out["chunks"] = in.chunks
	return out, nil
}

// PostChunkDirectFunc is the seam type for the direct executor, injected by
// callers (and tests) so the chunk post-process path stays testable.
type PostChunkDirectFunc func(ctx context.Context, req PostChunkDirectRequest) (map[string]any, error)

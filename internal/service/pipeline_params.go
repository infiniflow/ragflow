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
	"context"
	"fmt"
	"strings"

	"ragflow/internal/dao"
	"ragflow/internal/dao/transaction"
	"ragflow/internal/entity"
	pipelinepkg "ragflow/internal/ingestion/pipeline"
	"ragflow/internal/service/pipelineparams"

	"gorm.io/gorm"
)

// ErrPipelineVersionMissing identifies an unavailable or mis-owned pipeline version.
var ErrPipelineVersionMissing = pipelineparams.ErrPipelineVersionMissing

// ErrPipelineVersionEmpty is re-exported from dao so callers (dataset/document
// CRUD) keep a single stable symbol. It signals a Pipeline-mode Save with no
// concrete pinned version (design C5/G3: empty version is rejected, not silently
// backfilled to the canvas latest).
var ErrPipelineVersionEmpty = dao.ErrPipelineVersionEmpty

// loadCanvasDSLJSON returns the DSL JSON for a custom canvas pipeline.
// Dataflow canvases are versioned; agent canvases keep reading the live draft.
func loadCanvasDSLJSON(ctx context.Context, canvasID string, versionID *string) ([]byte, error) {
	return pipelineparams.LoadCanvasDSLJSON(ctx, canvasID, versionID)
}

// LoadCanvasVersionDSL resolves the DSL for a dataflow canvas version.
func LoadCanvasVersionDSL(ctx context.Context, db *gorm.DB, canvasID, versionID string) ([]byte, string, error) {
	return pipelineparams.LoadCanvasVersionDSL(ctx, db, canvasID, versionID)
}

// LoadPipelineDSL loads the DSL JSON for a pipeline identified by parserID
// (built-in) or pipelineID (custom canvas). When both are provided, isPipeline
// selects which one to use. versionID selects a specific canvas version; when nil
// the latest version (or legacy canvas dsl) is used.
func LoadPipelineDSL(ctx context.Context, isPipeline bool, parserID string, pipelineID *string, versionID *string) ([]byte, error) {
	if isPipeline {
		return loadCanvasDSLJSON(ctx, strings.TrimSpace(*pipelineID), versionID)
	}
	registry, err := pipelinepkg.DefaultRegistry()
	if err != nil {
		return nil, fmt.Errorf("builtin pipeline registry: %w", err)
	}
	if !registry.IsValid(parserID) {
		return nil, fmt.Errorf("unknown builtin parser_id: %s", parserID)
	}
	dslStr, err := pipelinepkg.LoadBuiltinDSL(parserID)
	if err != nil {
		return nil, fmt.Errorf("load builtin DSL for %q: %w", parserID, err)
	}
	return []byte(dslStr), nil
}

// ResolveComponentParamsDefaults loads the DSL for the target pipeline and
// returns the component params defaults as an entity.JSONMap {cpnID: {param: value}}.
func ResolveComponentParamsDefaults(ctx context.Context, parserID string, pipelineID *string, versionID *string) (entity.JSONMap, error) {
	return pipelineparams.ResolveComponentParamsDefaults(ctx, parserID, pipelineID, versionID)
}

// ValidateDatasetEmbeddingModels checks that all knowledge bases in the list
// either have an embedding model or none do, and that they all resolve to the
// same base embedding model name (e.g. "BAAI/bge-m3"). The tenant_embd_id
// column is authoritative; transaction.EmbeddingModelRef is the single reader
// shared with the resolver, so the "has embedding" decision and the resolved
// base name cannot disagree about which column carries the reference. Records
// still holding only a legacy "model@instance@provider" composite keep working
// through that reader's fallback.
func ValidateDatasetEmbeddingModels(ctx context.Context, db *gorm.DB, kbs []*entity.Knowledgebase) error {
	embdNames := make(map[string]struct{})
	hasEmbd := false
	noEmbd := false
	names := transaction.NewEmbeddingBaseNameResolver(dao.NewKnowledgebaseDAO().EmbeddingBaseName)
	for _, kb := range kbs {
		id, raw := transaction.EmbeddingModelRef(kb)
		if id != "" || raw != "" {
			hasEmbd = true
			embdNames[names.Resolve(ctx, db, kb)] = struct{}{}
		} else {
			noEmbd = true
		}
	}
	if hasEmbd && noEmbd {
		return fmt.Errorf("cannot search across datasets where some have embedding models and others do not")
	}
	if len(embdNames) > 1 {
		return fmt.Errorf("datasets use different embedding models: %v", getEmbdIDs(kbs))
	}
	return nil
}

func getEmbdIDs(kbs []*entity.Knowledgebase) []string {
	ids := make([]string, len(kbs))
	for i, kb := range kbs {
		id, raw := transaction.EmbeddingModelRef(kb)
		if id != "" {
			ids[i] = id
		} else {
			ids[i] = raw
		}
	}
	return ids
}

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

	"ragflow/internal/entity"
	"ragflow/internal/service/pipelineparams"

	"gorm.io/gorm"
)

// ErrPipelineVersionMissing identifies an unavailable or mis-owned pipeline version.
var ErrPipelineVersionMissing = pipelineparams.ErrPipelineVersionMissing

// ErrPipelineVersionEmpty is re-exported from dao so callers (dataset/document
// CRUD) keep a single stable symbol. It signals a Pipeline-mode Save with no
// concrete pinned version (design C5/G3: empty version is rejected, not silently
// backfilled to the canvas latest).
var ErrPipelineVersionEmpty = pipelineparams.ErrPipelineVersionEmpty

// loadCanvasDSLJSON returns the DSL JSON for a custom canvas pipeline.
func loadCanvasDSLJSON(ctx context.Context, canvasID string, versionID *string) ([]byte, error) {
	return pipelineparams.LoadCanvasDSLJSON(ctx, canvasID, versionID)
}

// LoadCanvasVersionDSL resolves the DSL for a dataflow canvas version.
func LoadCanvasVersionDSL(ctx context.Context, db *gorm.DB, canvasID, versionID string) ([]byte, string, error) {
	return pipelineparams.LoadCanvasVersionDSL(ctx, db, canvasID, versionID)
}

// LoadPipelineDSL loads the DSL JSON for a built-in or custom canvas pipeline.
func LoadPipelineDSL(ctx context.Context, isPipeline bool, parserID string, pipelineID *string, versionID *string) ([]byte, error) {
	return pipelineparams.LoadPipelineDSL(ctx, isPipeline, parserID, pipelineID, versionID)
}

// ResolveComponentParamsDefaults returns component params defaults for the
// target pipeline as {cpnID: {param: value}}.
func ResolveComponentParamsDefaults(ctx context.Context, parserID string, pipelineID *string, versionID *string) (entity.JSONMap, error) {
	return pipelineparams.ResolveComponentParamsDefaults(ctx, parserID, pipelineID, versionID)
}

// ValidateDatasetEmbeddingModels checks that all knowledge bases either have
// an embedding model or none do, and that they resolve to the same base model.
func ValidateDatasetEmbeddingModels(ctx context.Context, db *gorm.DB, kbs []*entity.Knowledgebase) error {
	return pipelineparams.ValidateDatasetEmbeddingModels(ctx, db, kbs)
}

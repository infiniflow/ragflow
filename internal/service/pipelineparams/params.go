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

package pipelineparams

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"ragflow/internal/dao"
	"ragflow/internal/entity"
	pipelinepkg "ragflow/internal/ingestion/pipeline"

	"gorm.io/gorm"
)

// ErrPipelineVersionMissing identifies an unavailable or mis-owned pipeline version.
var ErrPipelineVersionMissing = errors.New("pipeline version missing or not owned by canvas")

const userFacingVersionHint = "pipeline version does not exist. Please select a version again"

// LoadCanvasDSLJSON returns the DSL JSON for a custom canvas pipeline.
// Dataflow canvases are versioned; agent canvases keep reading the live draft.
func LoadCanvasDSLJSON(ctx context.Context, canvasID string, versionID *string) ([]byte, error) {
	if strings.TrimSpace(canvasID) == "" {
		return nil, fmt.Errorf("empty canvas id")
	}
	canvas, err := dao.NewUserCanvasDAO().GetByID(ctx, dao.DB, canvasID)
	if err != nil {
		if errors.Is(err, dao.ErrUserCanvasNotFound) {
			return nil, fmt.Errorf("canvas %s not found", canvasID)
		}
		return nil, fmt.Errorf("load canvas %s: %w", canvasID, err)
	}
	if canvas.CanvasCategory != "dataflow_canvas" {
		if len(canvas.DSL) == 0 {
			return nil, fmt.Errorf("canvas %s has no DSL", canvasID)
		}
		return marshalCanvasDSL(canvasID, canvas.DSL)
	}
	pin := ""
	if versionID != nil {
		pin = strings.TrimSpace(*versionID)
	}
	dsl, _, err := LoadCanvasVersionDSL(ctx, dao.DB, canvasID, pin)
	return dsl, err
}

// LoadCanvasVersionDSL resolves the DSL for a dataflow canvas version. When
// versionID is non-empty it pins that exact version; when empty it resolves the
// latest published version. A missing, mis-owned, or empty-DSL version returns
// ErrPipelineVersionMissing so callers can surface a Missing (unparseable) state.
// Both the service (component-param resolution) and task (runtime parse) layers
// delegate here, so the resolution logic and its error contract live in one place.
//
// The second result is the resolved version id, used by callers that record
// which version a run executed.
func LoadCanvasVersionDSL(ctx context.Context, db *gorm.DB, canvasID, versionID string) ([]byte, string, error) {
	versionDAO := dao.NewUserCanvasVersionDAO()
	if versionID != "" {
		v, err := versionDAO.GetByID(ctx, db, versionID)
		if err != nil {
			if errors.Is(err, dao.ErrUserCanvasVersionNotFound) {
				return nil, "", fmt.Errorf("%s (version %s): %w", userFacingVersionHint, versionID, ErrPipelineVersionMissing)
			}
			return nil, "", fmt.Errorf("load pipeline version %s: %w", versionID, err)
		}
		if v.UserCanvasID != canvasID {
			return nil, "", fmt.Errorf("%s (version %s does not belong to canvas %s): %w", userFacingVersionHint, versionID, canvasID, ErrPipelineVersionMissing)
		}
		if len(v.DSL) == 0 {
			return nil, "", fmt.Errorf("%s (version %s has no DSL): %w", userFacingVersionHint, versionID, ErrPipelineVersionMissing)
		}
		raw, err := marshalCanvasVersionDSL(versionID, v.DSL)
		if err != nil {
			return nil, "", err
		}
		return raw, versionID, nil
	}
	v, err := versionDAO.GetLatest(ctx, db, canvasID)
	if err != nil {
		if errors.Is(err, dao.ErrUserCanvasVersionNotFound) {
			return nil, "", fmt.Errorf("%s (canvas %s has no published version): %w", userFacingVersionHint, canvasID, ErrPipelineVersionMissing)
		}
		return nil, "", fmt.Errorf("load latest version for canvas %s: %w", canvasID, err)
	}
	if len(v.DSL) == 0 {
		return nil, "", fmt.Errorf("%s (latest version %s has no DSL): %w", userFacingVersionHint, v.ID, ErrPipelineVersionMissing)
	}
	raw, err := marshalCanvasVersionDSL(v.ID, v.DSL)
	if err != nil {
		return nil, "", err
	}
	return raw, v.ID, nil
}

func marshalCanvasVersionDSL(versionID string, dsl entity.JSONMap) ([]byte, error) {
	raw, err := json.Marshal(dsl)
	if err != nil {
		return nil, fmt.Errorf("marshal canvas version %s DSL: %w", versionID, err)
	}
	return raw, nil
}

func marshalCanvasDSL(canvasID string, dsl entity.JSONMap) ([]byte, error) {
	raw, err := json.Marshal(dsl)
	if err != nil {
		return nil, fmt.Errorf("marshal canvas %s DSL: %w", canvasID, err)
	}
	return raw, nil
}

// ResolveComponentParamsDefaults loads the DSL for the target pipeline and
// returns the component params defaults as an entity.JSONMap {cpnID: {param: value}}.
func ResolveComponentParamsDefaults(ctx context.Context, parserID string, pipelineID *string, versionID *string) (entity.JSONMap, error) {
	isPipeline := pipelineID != nil && strings.TrimSpace(*pipelineID) != ""
	var cp map[string]map[string]any
	var err error
	if isPipeline {
		dslJSON, lerr := LoadCanvasDSLJSON(ctx, strings.TrimSpace(*pipelineID), versionID)
		if lerr != nil {
			return nil, fmt.Errorf("load canvas DSL: %w", lerr)
		}
		cp, err = pipelinepkg.ComponentParamsDefaults(dslJSON)
	} else {
		registry, regErr := pipelinepkg.DefaultRegistry()
		if regErr != nil {
			return nil, fmt.Errorf("builtin registry: %w", regErr)
		}
		if !registry.IsValid(parserID) {
			return nil, fmt.Errorf("unknown builtin parser_id: %q", parserID)
		}
		dslStr, dslErr := pipelinepkg.LoadBuiltinDSL(parserID)
		if dslErr != nil {
			return nil, fmt.Errorf("load builtin DSL: %w", dslErr)
		}
		cp, err = pipelinepkg.ComponentParamsDefaults([]byte(dslStr))
	}
	if err != nil {
		return nil, err
	}
	out := make(entity.JSONMap, len(cp))
	for k, v := range cp {
		out[k] = v
	}
	return out, nil
}

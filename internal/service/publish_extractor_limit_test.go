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

//go:build !desktop

package service

import (
	"strings"
	"testing"

	"ragflow/internal/dao"
)

func extractorDSL(count int) map[string]any {
	components := map[string]any{
		"begin": map[string]any{"obj": map[string]any{"component_name": "Begin"}},
	}
	for _, key := range []string{"Extractor:s1", "Extractor:s2", "Extractor:s3"}[:count] {
		components[key] = map[string]any{"obj": map[string]any{"component_name": "Extractor"}}
	}
	return map[string]any{
		"graph":      map[string]any{"nodes": []any{}, "edges": []any{}},
		"components": components,
	}
}

func TestPublishRejectsMultipleExtractorsButDraftSaveAllows(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	seedSaveCanvas(t, db, "user-1", "pipe-multi-extractor")
	svc := NewAgentService()
	ctx := serviceTestContext(t, "user-1", "user-1")
	canvasID := "pipe-multi-extractor"

	badDSL := extractorDSL(2)
	if err := svc.UpdateAgent(ctx, canvasID, map[string]any{"dsl": badDSL, "autosave": true}); err != nil {
		t.Fatalf("draft save must remain allowed: %v", err)
	}
	if err := svc.UpdateAgent(ctx, canvasID, map[string]any{"dsl": badDSL, "release": true}); err == nil ||
		!strings.Contains(err.Error(), "at most 1 Extractor component") {
		t.Fatalf("PUT release error = %v, want extractor limit error", err)
	}
	if _, err := svc.PublishAgent(ctx, canvasID, &PublishAgentRequest{DSL: badDSL}); err == nil ||
		!strings.Contains(err.Error(), "at most 1 Extractor component") {
		t.Fatalf("PublishAgent error = %v, want extractor limit error", err)
	}
	// PUT release without a dsl patch must also check the stored draft.
	if err := svc.UpdateAgent(ctx, canvasID, map[string]any{"release": true}); err == nil ||
		!strings.Contains(err.Error(), "at most 1 Extractor component") {
		t.Fatalf("PUT release on stored bad draft error = %v, want extractor limit error", err)
	}

	goodDSL := extractorDSL(1)
	if _, err := svc.PublishAgent(ctx, canvasID, &PublishAgentRequest{DSL: goodDSL}); err != nil {
		t.Fatalf("PublishAgent with 1 extractor should succeed: %v", err)
	}
	if _, err := dao.NewUserCanvasVersionDAO().GetLatestReleased(ctx, dao.DB, canvasID); err != nil {
		t.Fatalf("expected a released version row: %v", err)
	}
}

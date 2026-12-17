//go:build !desktop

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
	"errors"
	"testing"

	"ragflow/internal/dao"
	"ragflow/internal/entity"
	_ "ragflow/internal/ingestion/component"
)

func TestRunAgentResolvesVersionBeforeInspectingDraft(t *testing.T) {
	db := setupServiceTestDB(t)
	if err := db.AutoMigrate(&entity.UserCanvas{}, &entity.UserCanvasVersion{}, &entity.UserTenant{}); err != nil {
		t.Fatal(err)
	}
	previous := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = previous })
	cv := entity.UserCanvas{ID: "draft-gate", UserID: "user-1", CanvasCategory: "agent_canvas", DSL: entity.JSONMap{"components": map[string]any{"parser": map[string]any{"obj": map[string]any{"component_name": "Parser"}}}}}
	if err := db.Create(&cv).Error; err != nil {
		t.Fatal(err)
	}
	_, err := NewAgentService().RunAgent(serviceTestContext(t, "user-1", "user-1"), cv.ID, "", "missing-version", "hi", nil)
	if !errors.Is(err, dao.ErrUserCanvasVersionNotFound) {
		t.Fatalf("version resolution bypassed: %v", err)
	}
}

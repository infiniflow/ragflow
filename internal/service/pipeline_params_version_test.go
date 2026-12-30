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
	"errors"
	"strings"
	"testing"

	"ragflow/internal/dao"
	"ragflow/internal/entity"
)

func assertContains(t *testing.T, haystack, needle string) {
	t.Helper()
	if !strings.Contains(haystack, needle) {
		t.Fatalf("expected output to contain %q, got: %s", needle, haystack)
	}
}

func assertMissing(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("expected ErrPipelineVersionMissing, got nil error")
	}
	if !errors.Is(err, ErrPipelineVersionMissing) {
		t.Fatalf("expected ErrPipelineVersionMissing, got: %v", err)
	}
}

func TestLoadCanvasDSLJSON_VersionedReadsVersionDSL(t *testing.T) {
	db := setupServiceTestDB(t)
	if err := db.AutoMigrate(&entity.UserCanvasVersion{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	orig := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = orig })

	ctx := context.Background()
	canvasID := "cv-versioned"
	if err := db.Create(&entity.UserCanvas{ID: canvasID, CanvasCategory: "dataflow_canvas", DSL: entity.JSONMap{"graph": "legacy"}}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&entity.UserCanvasVersion{ID: "ver-1", UserCanvasID: canvasID, DSL: entity.JSONMap{"graph": "versioned"}}).Error; err != nil {
		t.Fatal(err)
	}

	raw, err := loadCanvasDSLJSON(ctx, canvasID, sptr("ver-1"))
	if err != nil {
		t.Fatalf("loadCanvasDSLJSON: %v", err)
	}
	assertContains(t, string(raw), "versioned")
	if strings.Contains(string(raw), "legacy") {
		t.Fatalf("expected version DSL, got legacy: %s", string(raw))
	}
}

func TestLoadCanvasDSLJSON_VersionedMisownedIsMissing(t *testing.T) {
	db := setupServiceTestDB(t)
	if err := db.AutoMigrate(&entity.UserCanvasVersion{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	orig := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = orig })

	ctx := context.Background()
	if err := db.Create(&entity.UserCanvas{ID: "cv-a", CanvasCategory: "dataflow_canvas", DSL: entity.JSONMap{"graph": "a"}}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&entity.UserCanvas{ID: "cv-b", CanvasCategory: "dataflow_canvas", DSL: entity.JSONMap{"graph": "b"}}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&entity.UserCanvasVersion{ID: "ver-b", UserCanvasID: "cv-b", DSL: entity.JSONMap{"graph": "versioned-b"}}).Error; err != nil {
		t.Fatal(err)
	}

	// ver-b belongs to cv-b but is requested for cv-a -> Missing.
	_, err := loadCanvasDSLJSON(ctx, "cv-a", sptr("ver-b"))
	assertMissing(t, err)
}

func TestLoadCanvasDSLJSON_VersionedNotFoundIsMissing(t *testing.T) {
	db := setupServiceTestDB(t)
	if err := db.AutoMigrate(&entity.UserCanvasVersion{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	orig := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = orig })

	ctx := context.Background()
	if err := db.Create(&entity.UserCanvas{ID: "cv-x", CanvasCategory: "dataflow_canvas", DSL: entity.JSONMap{"graph": "x"}}).Error; err != nil {
		t.Fatal(err)
	}

	_, err := loadCanvasDSLJSON(ctx, "cv-x", sptr("no-such-version"))
	assertMissing(t, err)
}

func TestLoadCanvasDSLJSON_NilVersionFallsBackToLatestVersion(t *testing.T) {
	db := setupServiceTestDB(t)
	if err := db.AutoMigrate(&entity.UserCanvasVersion{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	orig := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = orig })

	ctx := context.Background()
	canvasID := "cv-fallback"
	if err := db.Create(&entity.UserCanvas{ID: canvasID, CanvasCategory: "dataflow_canvas", DSL: entity.JSONMap{"graph": "legacy"}}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&entity.UserCanvasVersion{ID: "ver-fb", UserCanvasID: canvasID, DSL: entity.JSONMap{"graph": "from-version"}}).Error; err != nil {
		t.Fatal(err)
	}

	raw, err := loadCanvasDSLJSON(ctx, canvasID, nil)
	if err != nil {
		t.Fatalf("loadCanvasDSLJSON: %v", err)
	}
	assertContains(t, string(raw), "from-version")
}

func TestLoadCanvasDSLJSON_AgentCanvasReadsCanvasDSL(t *testing.T) {
	db := setupServiceTestDB(t)
	if err := db.AutoMigrate(&entity.UserCanvasVersion{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	orig := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = orig })

	ctx := context.Background()
	// Agent canvases are out of the multi-version scope (design §1): they keep
	// reading the live draft column, even with no version rows.
	canvasID := "cv-agent"
	if err := db.Create(&entity.UserCanvas{ID: canvasID, CanvasCategory: "agent_canvas", DSL: entity.JSONMap{"graph": "agent-only"}}).Error; err != nil {
		t.Fatal(err)
	}

	raw, err := loadCanvasDSLJSON(ctx, canvasID, nil)
	if err != nil {
		t.Fatalf("loadCanvasDSLJSON: %v", err)
	}
	assertContains(t, string(raw), "agent-only")
}

func TestLoadCanvasDSLJSON_DataflowWithoutVersionIsMissing(t *testing.T) {
	db := setupServiceTestDB(t)
	if err := db.AutoMigrate(&entity.UserCanvasVersion{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	orig := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = orig })

	ctx := context.Background()
	// A dataflow canvas with a DSL but NO version rows must surface Missing
	// (design §6.1): the legacy draft column is not a fallback for dataflow.
	canvasID := "cv-dataflow-orphan"
	if err := db.Create(&entity.UserCanvas{ID: canvasID, CanvasCategory: "dataflow_canvas", DSL: entity.JSONMap{"graph": "legacy-only"}}).Error; err != nil {
		t.Fatal(err)
	}

	_, err := loadCanvasDSLJSON(ctx, canvasID, nil)
	assertMissing(t, err)
}

func TestLoadPipelineDSL_PassthroughVersion(t *testing.T) {
	db := setupServiceTestDB(t)
	if err := db.AutoMigrate(&entity.UserCanvasVersion{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	orig := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = orig })

	ctx := context.Background()
	canvasID := "cv-pipe"
	if err := db.Create(&entity.UserCanvas{ID: canvasID, CanvasCategory: "dataflow_canvas", DSL: entity.JSONMap{"graph": "legacy"}}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&entity.UserCanvasVersion{ID: "ver-pipe", UserCanvasID: canvasID, DSL: entity.JSONMap{"graph": "piped-version"}}).Error; err != nil {
		t.Fatal(err)
	}

	raw, err := LoadPipelineDSL(ctx, true, "", sptr(canvasID), sptr("ver-pipe"))
	if err != nil {
		t.Fatalf("LoadPipelineDSL: %v", err)
	}
	assertContains(t, string(raw), "piped-version")
}

func TestResolveComponentParamsDefaults_PassthroughVersion(t *testing.T) {
	db := setupServiceTestDB(t)
	if err := db.AutoMigrate(&entity.UserCanvasVersion{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	orig := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = orig })

	ctx := context.Background()
	canvasID := "cv-resolve"
	if err := db.Create(&entity.UserCanvas{ID: canvasID, CanvasCategory: "dataflow_canvas", DSL: entity.JSONMap{"graph": "legacy"}}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&entity.UserCanvasVersion{ID: "ver-resolve", UserCanvasID: canvasID, DSL: entity.JSONMap{"graph": "resolved-version"}}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&entity.UserCanvasVersion{ID: "ver-empty", UserCanvasID: canvasID, DSL: entity.JSONMap{}}).Error; err != nil {
		t.Fatal(err)
	}

	// Threading proof: an empty version DSL surfaces ErrPipelineVersionMissing.
	if _, err := ResolveComponentParamsDefaults(ctx, "", sptr(canvasID), sptr("ver-empty")); err != nil {
		assertMissing(t, err)
	}

	// A non-empty version DSL is loaded and parsed (not rejected as Missing),
	// even if the stub DSL has no extractable component params.
	if _, err := ResolveComponentParamsDefaults(ctx, "", sptr(canvasID), sptr("ver-resolve")); errors.Is(err, ErrPipelineVersionMissing) {
		t.Fatalf("non-empty version should not be Missing, got: %v", err)
	}
}

func TestLoadCanvasVersionDSLReturnsResolvedVersionID(t *testing.T) {
	db := setupServiceTestDB(t)
	if err := db.AutoMigrate(&entity.UserCanvasVersion{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	rows := []entity.UserCanvasVersion{
		{
			ID: "v-old", UserCanvasID: "canvas-1", DSL: entity.JSONMap{"version": "old"},
			BaseModel: entity.BaseModel{CreateTime: int64Ptr(1000)},
		},
		{
			ID: "v-new", UserCanvasID: "canvas-1", DSL: entity.JSONMap{"version": "new"},
			BaseModel: entity.BaseModel{CreateTime: int64Ptr(2000)},
		},
	}
	for i := range rows {
		if err := db.Create(&rows[i]).Error; err != nil {
			t.Fatalf("seed version %s: %v", rows[i].ID, err)
		}
	}

	if _, resolved, err := LoadCanvasVersionDSL(t.Context(), db, "canvas-1", "v-old"); err != nil || resolved != "v-old" {
		t.Fatalf("explicit pin resolved = %q, err = %v, want v-old", resolved, err)
	}
	if _, resolved, err := LoadCanvasVersionDSL(t.Context(), db, "canvas-1", ""); err != nil || resolved != "v-new" {
		t.Fatalf("latest pin resolved = %q, err = %v, want v-new", resolved, err)
	}
	if _, resolved, err := LoadCanvasVersionDSL(t.Context(), db, "canvas-1", "missing"); err == nil || resolved != "" {
		t.Fatalf("missing pin resolved = %q, err = %v, want empty + error", resolved, err)
	}
}

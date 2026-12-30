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
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"testing"

	"ragflow/internal/agent/runtime"
	agenttool "ragflow/internal/agent/tool"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/entity/models"
	"ragflow/internal/permission"
	"ragflow/internal/permission/testsupport"
	"ragflow/internal/testutil"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

type searchRecorder struct{ requests []agenttool.RetrievalRequest }

func (r *searchRecorder) Search(_ context.Context, _ *gorm.DB, req agenttool.RetrievalRequest) ([]agenttool.RetrievalChunk, error) {
	r.requests = append(r.requests, req)
	return nil, nil
}

func recordSearches(t *testing.T) (datasets, memories *searchRecorder) {
	t.Helper()
	datasets, memories = &searchRecorder{}, &searchRecorder{}
	previousDatasets, previousMemories := agenttool.GetRetrievalService(), agenttool.GetMemoryRetrievalService()
	agenttool.SetRetrievalService(datasets)
	agenttool.SetMemoryRetrievalService(memories)
	t.Cleanup(func() {
		agenttool.SetRetrievalService(previousDatasets)
		agenttool.SetMemoryRetrievalService(previousMemories)
	})
	return datasets, memories
}

func TestRetrievalComponent_DatasetVariables(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+url.QueryEscape(t.Name())+"?mode=memory&cache=shared"), &gorm.Config{Logger: testutil.NewDBLogger()})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&entity.UserCanvas{}, &entity.Knowledgebase{}, &entity.Memory{}, &entity.UserTenant{}); err != nil {
		t.Fatalf("migrate permission tables: %v", err)
	}
	valid := string(entity.StatusValid)
	team, me := string(entity.TenantPermissionTeam), string(entity.TenantPermissionMe)
	for _, row := range []any{
		&entity.UserCanvas{ID: "canvas-1", UserID: "owner", Permission: team},
		&entity.Knowledgebase{ID: "kb-north", Name: "North", TenantID: "owner", CreatedBy: "owner", Permission: team, Status: &valid},
		&entity.Knowledgebase{ID: "kb-south", Name: "South", TenantID: "owner", CreatedBy: "owner", Permission: team, Status: &valid},
		// Named like variables, which a node must not mistake for these datasets.
		&entity.Knowledgebase{ID: "kb-env", Name: "env.archive", TenantID: "owner", CreatedBy: "owner", Permission: team, Status: &valid},
		&entity.Knowledgebase{ID: "kb-sys", Name: "SYS.Query", TenantID: "owner", CreatedBy: "owner", Permission: team, Status: &valid},
		&entity.Knowledgebase{ID: "kb-item", Name: "item", TenantID: "owner", CreatedBy: "owner", Permission: team, Status: &valid},
		&entity.Knowledgebase{ID: "kb-index", Name: "index", TenantID: "owner", CreatedBy: "owner", Permission: team, Status: &valid},
		&entity.Knowledgebase{ID: "kb-unset", Name: "env.unset", TenantID: "owner", CreatedBy: "owner", Permission: team, Status: &valid},
		// Usable by the canvas owner, but not by the caller who runs the canvas.
		&entity.Knowledgebase{ID: "kb-private", Name: "Private", TenantID: "owner", CreatedBy: "owner", Permission: me, Status: &valid},
		&entity.Knowledgebase{ID: "kb-foreign", Name: "Foreign", TenantID: "stranger", CreatedBy: "stranger", Permission: me, Status: &valid},
		&entity.Memory{ID: "memory-1", Name: "Memory", TenantID: "owner", Permissions: team},
		&entity.UserTenant{ID: "m-owner", UserID: "owner", TenantID: "owner", Role: string(permission.RoleOwner), Status: &valid},
		&entity.UserTenant{ID: "m-caller", UserID: "caller", TenantID: "owner", Role: string(permission.RoleNormal), Status: &valid},
		&entity.UserTenant{ID: "m-stranger", UserID: "stranger", TenantID: "stranger", Role: string(permission.RoleOwner), Status: &valid},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("create %T: %v", row, err)
		}
	}
	if err := testsupport.PrepareEnterprisePermissionFixture(db, "owner", "owner", "caller"); err != nil {
		t.Fatalf("prepare permission fixture: %v", err)
	}

	state := runtime.NewCanvasState("run-1", "session-1")
	state.Sys["canvas_id"] = "canvas-1"
	state.Sys["user_id"] = "caller"
	state.Sys["tenant_id"] = "owner"
	state.Sys["query"] = "kb-north"
	for name, value := range map[string]any{
		"name": "south", "list": []any{"kb-north", "kb-south"}, "blank": "", "none": []any{}, "number": 7,
		"mixed": []any{"kb-north", 0}, "strings": []string{"kb-south", "kb-north"},
		"private": "kb-private", "private_name": "Private", "foreign": "kb-foreign",
		"archive": "kb-south", "indirect": "env.list", "indirect_name": "env.archive",
	} {
		state.Env[name] = value
	}
	state.SetVar("begin", "kb", "kb-south")
	state.SetVar("begin", "private", "kb-private")
	state.SetGlobal("__item__", "kb-south")
	state.SetGlobal("__index__", 0)
	ctx := permission.WithIdentity(runtime.WithState(t.Context(), state), "caller", "owner")
	previousDB := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = previousDB })
	datasets, memories := recordSearches(t)

	invoke := func(t *testing.T, params map[string]any) (map[string]any, error) {
		t.Helper()
		datasets.requests, memories.requests = nil, nil
		params["query"] = "vacation policy"
		component, err := newRetrievalComponent(params)
		if err != nil {
			t.Fatalf("newRetrievalComponent: %v", err)
		}
		return component.Invoke(ctx, db, nil)
	}

	for _, tc := range []struct {
		selected []any
		want     []string
	}{
		{[]any{"kb-north"}, []string{"kb-north"}},
		{[]any{"kb-north", "kb-south", "kb-north"}, []string{"kb-north", "kb-south", "kb-north"}},
		{[]any{"sys.query"}, []string{"kb-north"}},
		{[]any{"begin@kb"}, []string{"kb-south"}},
		{[]any{"item"}, []string{"kb-south"}},
		{[]any{"env.name"}, []string{"kb-south"}},
		{[]any{"env.list"}, []string{"kb-north", "kb-south"}},
		{[]any{"env.strings"}, []string{"kb-south", "kb-north"}},
		{[]any{"env.archive"}, []string{"kb-south"}},
		// What a variable holds is an ID or a name, not another variable.
		{[]any{"env.indirect_name"}, []string{"kb-env"}},
		{[]any{"kb-south", "env.blank", "env.list"}, []string{"kb-south", "kb-north"}},
	} {
		// kb_ids is the field name saved by older workflows.
		for _, field := range []string{"dataset_ids", "kb_ids"} {
			for _, source := range []string{"", "dataset"} {
				t.Run(fmt.Sprintf("%s=%v from %q", field, tc.selected, source), func(t *testing.T) {
					_, err := invoke(t, map[string]any{field: tc.selected, "retrieval_from": source, "memory_ids": []any{"memory-1"}})
					if err != nil {
						t.Fatalf("Invoke: %v", err)
					}
					if len(datasets.requests) != 1 || !slices.Equal(datasets.requests[0].DatasetIDs, tc.want) || len(memories.requests) != 0 {
						t.Fatalf("dataset searches = %v, memory searches = %v, want one search of %v", datasets.requests, memories.requests, tc.want)
					}
				})
			}
		}
	}

	for _, selected := range []string{"env.blank", "env.none"} {
		for _, source := range []string{"", "dataset"} {
			t.Run(fmt.Sprintf("%s from %q", selected, source), func(t *testing.T) {
				output, err := invoke(t, map[string]any{"dataset_ids": []any{selected}, "retrieval_from": source, "memory_ids": []any{"memory-1"}})
				if err != nil {
					t.Fatalf("Invoke: %v", err)
				}
				if output["_ERROR"] != "No dataset is selected." || len(datasets.requests)+len(memories.requests) != 0 {
					t.Fatalf("output = %v, dataset searches = %v, memory searches = %v", output, datasets.requests, memories.requests)
				}
			})
		}
	}

	// Switching a node from datasets to memories keeps its dataset selection.
	for _, selected := range []string{"begin@missing", "env.unset", "env.number"} {
		t.Run("memory source ignores "+selected, func(t *testing.T) {
			if _, err := invoke(t, map[string]any{
				"dataset_ids": []any{selected}, "retrieval_from": "memory", "memory_ids": []any{"memory-1"},
			}); err != nil {
				t.Fatalf("Invoke: %v", err)
			}
			if len(memories.requests) != 1 || len(datasets.requests) != 0 {
				t.Fatalf("dataset searches = %v, memory searches = %v", datasets.requests, memories.requests)
			}
		})
	}

	for _, tc := range []struct {
		selected []any
		entry    string
		want     error
	}{
		{[]any{"env.private"}, "env.private", permission.ErrPermissionDenied},
		{[]any{"env.private_name"}, "env.private_name", permission.ErrPermissionDenied},
		{[]any{"kb-north", "env.private"}, "env.private", permission.ErrPermissionDenied},
		{[]any{"env.foreign"}, "env.foreign", permission.ErrPermissionDenied},
		{[]any{"begin@private"}, "begin@private", permission.ErrPermissionDenied},
		{[]any{"kb-private"}, "kb-private", permission.ErrPermissionDenied},
		{[]any{"kb-missing"}, "kb-missing", permission.ErrResourceNotFound},
		{[]any{"North"}, "North", permission.ErrResourceNotFound},
		{[]any{"env.list", "North"}, "North", permission.ErrResourceNotFound},
	} {
		t.Run(fmt.Sprintf("reject %v", tc.selected), func(t *testing.T) {
			if _, err := invoke(t, map[string]any{"dataset_ids": tc.selected}); !errors.Is(err, tc.want) || len(datasets.requests) != 0 {
				t.Fatalf("error = %v, dataset searches = %v, want %v", err, datasets.requests, tc.want)
			} else if want := fmt.Sprintf("agent Retrieval dependency permission: dataset %q: %v", tc.entry, tc.want); err.Error() != want {
				t.Fatalf("error = %v, want %s", err, want)
			}
		})
	}
	for selected, want := range map[string]string{
		"env.unset":    `dataset variable "env.unset" is empty`,
		"env.number":   `dataset variable "env.number" must be a string or string list`,
		"env.mixed":    `dataset variable "env.mixed" contains non-string value`,
		"index":        `dataset variable "index" must be a string or string list`,
		"env.indirect": `dataset "env.indirect" was not found`,
	} {
		t.Run("invalid "+selected, func(t *testing.T) {
			if _, err := invoke(t, map[string]any{"dataset_ids": []any{selected}}); err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("error = %v, want %q", err, want)
			}
		})
	}

	t.Run("search error", func(t *testing.T) {
		agenttool.SetRetrievalService(agenttool.NewNLPRetrievalAdapterFromDeps(nil, dao.NewDocumentDAO(), agenttool.RetrievalModelConstructors{
			Embedding: func(context.Context, *entity.Knowledgebase) (*models.EmbeddingModel, error) {
				return nil, errors.New("no such model")
			},
		}, nil))
		defer agenttool.SetRetrievalService(datasets)
		for _, selected := range []string{"env.name", "env.list", "begin@kb", "item", "kb-south"} {
			want := "resolve embedding model for dataset " + selected + ": no such model"
			if _, err := invoke(t, map[string]any{"dataset_ids": []any{selected}}); err == nil || !strings.HasSuffix(err.Error(), want) {
				t.Fatalf("error = %v, want %q", err, want)
			}
		}
	})

	// The caller of a component can pass the selection as []string.
	t.Run("input []string", func(t *testing.T) {
		datasets.requests = nil
		component, err := newRetrievalComponent(map[string]any{"query": "vacation policy"})
		if err != nil {
			t.Fatalf("newRetrievalComponent: %v", err)
		}
		if _, err := component.Invoke(ctx, db, map[string]any{"dataset_ids": []string{"env.strings", "begin@kb"}}); err != nil {
			t.Fatalf("Invoke: %v", err)
		}
		if len(datasets.requests) != 1 || !slices.Equal(datasets.requests[0].DatasetIDs, []string{"kb-south", "kb-north"}) {
			t.Fatalf("searches = %v, want one search of what the variables hold", datasets.requests)
		}
	})

	// Debugging a single node can pass any JSON value as the selection.
	for _, selected := range []any{
		[]any{"sys.query", 0}, []any{0, "sys.query"}, []any{"kb-south", "sys.query", nil}, []any{"kb-north", 0},
		"sys.query", "kb-south,sys.query",
	} {
		t.Run(fmt.Sprintf("invalid input %#v", selected), func(t *testing.T) {
			datasets.requests = nil
			component, err := newRetrievalComponent(map[string]any{"dataset_ids": []any{"kb-south"}, "query": "vacation policy"})
			if err != nil {
				t.Fatalf("newRetrievalComponent: %v", err)
			}
			output, err := component.Invoke(ctx, db, map[string]any{"dataset_ids": selected})
			if err == nil || len(datasets.requests) != 0 {
				t.Fatalf("output = %v, dataset searches = %v, want an error", output, datasets.requests)
			}
		})
	}
}

// Without a canvas run or a database there is nothing to resolve against.
func TestRetrievalComponent_DatasetSelectionWithoutLookup(t *testing.T) {
	previousDB := dao.DB
	dao.DB = nil
	t.Cleanup(func() { dao.DB = previousDB })
	datasets, _ := recordSearches(t)
	component, err := newRetrievalComponent(map[string]any{"dataset_ids": []any{"env.kb"}, "query": "vacation policy"})
	if err != nil {
		t.Fatalf("newRetrievalComponent: %v", err)
	}
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: testutil.NewDBLogger()})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	for _, tc := range []struct {
		name string
		ctx  context.Context
		db   *gorm.DB
	}{
		{"neither", t.Context(), nil},
		{"database without canvas state", t.Context(), db},
		{"canvas state without database", runtime.WithState(t.Context(), runtime.NewCanvasState("run-1", "session-1")), nil},
	} {
		datasets.requests = nil
		if _, err := component.Invoke(tc.ctx, tc.db, nil); err != nil {
			t.Fatalf("%s: Invoke: %v", tc.name, err)
		}
		if len(datasets.requests) != 1 || !slices.Equal(datasets.requests[0].DatasetIDs, []string{"env.kb"}) {
			t.Fatalf("%s: searches = %v, want the selection unchanged", tc.name, datasets.requests)
		}
	}
}

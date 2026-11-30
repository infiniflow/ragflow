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

package bootstrap

import (
	"context"
	"errors"
	"strings"
	"testing"

	"ragflow/internal/agent/component"
	"ragflow/internal/agent/retrievalbridge"
	"ragflow/internal/agent/runtime"
	agenttool "ragflow/internal/agent/tool"
	"ragflow/internal/agentic_rag"
	"ragflow/internal/dao"
	"ragflow/internal/engine"
	"ragflow/internal/engine/types"
	"ragflow/internal/entity"
	"ragflow/internal/permission"
	"ragflow/internal/permission/testsupport"
	"ragflow/internal/service"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func TestInitializeRetrievalServices(t *testing.T) {
	installRetrievalServices(t, service.NewMetadataService())

	if _, ok := runtime.GetRetrievalService().(*retrievalbridge.RuntimeAdapter); !ok {
		t.Fatalf("retrieval service = %T, want runtime bridge", runtime.GetRetrievalService())
	}
	if _, ok := runtime.GetMemoryRetrievalService().(*retrievalbridge.MemoryAdapter); !ok {
		t.Errorf("memory service = %T, want memory adapter", runtime.GetMemoryRetrievalService())
	}
	if _, ok := runtime.GetGrepService().(*agentic_rag.GrepAdapter); !ok {
		t.Errorf("grep service = %T, want grep adapter", runtime.GetGrepService())
	}
	if _, ok := runtime.GetBm25Service().(*agentic_rag.Bm25Adapter); !ok {
		t.Errorf("BM25 service = %T, want BM25 adapter", runtime.GetBm25Service())
	}
	if _, ok := agentic_rag.GetKgService().(*agentic_rag.KgAdapter); !ok {
		t.Errorf("graph service = %T, want graph adapter", agentic_rag.GetKgService())
	}

	// Both registries share the runtime bridge, which must call the concrete NLP
	// adapter rather than look itself up and recurse.
	for _, svc := range []runtime.RetrievalService{runtime.GetRetrievalService(), agenttool.GetRetrievalService()} {
		chunks, err := svc.Search(t.Context(), nil, runtime.RetrievalRequest{})
		if err != nil || len(chunks) != 0 {
			t.Errorf("empty retrieval = %v, %v; want no chunks or error", chunks, err)
		}
		_, err = svc.Search(t.Context(), nil, runtime.RetrievalRequest{UseKG: true})
		if !errors.Is(err, agenttool.ErrGraphRAGNotSupported) {
			t.Errorf("GraphRAG retrieval error = %v, want NLP adapter validation", err)
		}
	}

	// A configured memory service reaches request validation, not the missing
	// service sentinel returned when the adapter has no memory backend.
	_, err := runtime.GetMemoryRetrievalService().Search(t.Context(), nil, runtime.RetrievalRequest{})
	if err == nil || err.Error() != "memory retrieval: memory_ids is required" {
		t.Errorf("memory retrieval error = %v, want missing memory IDs", err)
	}
}

func TestWorkflowRetrievalUsesSharedDatasetEmbedding(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	previousDB := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = previousDB; sqlDB.Close() })
	if err := db.AutoMigrate(&entity.UserCanvas{}, &entity.Knowledgebase{}, &entity.Document{}, &entity.UserTenant{},
		&entity.TenantModelProvider{}, &entity.TenantModelInstance{}, &entity.TenantModel{}); err != nil {
		t.Fatalf("migrate retrieval tables: %v", err)
	}
	member, owner := "member", "team-owner"
	valid := string(entity.StatusValid)
	modelID := "team-embedding"
	dataset := entity.Knowledgebase{
		ID: "team-dataset", TenantID: owner, CreatedBy: owner, Name: "Team knowledge",
		Permission: string(entity.TenantPermissionTeam), Status: &valid, TenantEmbdID: &modelID,
		EmbdID: "text-embedding-3-small@default@OpenAI",
	}
	canvas := entity.UserCanvas{ID: "workflow", UserID: member, TenantID: &member, Permission: string(entity.TenantPermissionMe)}
	teamCanvas := entity.UserCanvas{ID: "team-workflow", UserID: owner, TenantID: &owner, Permission: string(entity.TenantPermissionMe)}
	for _, row := range []any{
		&canvas, &teamCanvas, &dataset,
		&entity.UserTenant{ID: "member-owner", UserID: member, TenantID: member, Role: string(permission.RoleOwner), Status: &valid},
		&entity.UserTenant{ID: "team-owner", UserID: owner, TenantID: owner, Role: string(permission.RoleOwner), Status: &valid},
		&entity.UserTenant{ID: "team-member", UserID: member, TenantID: owner, Role: string(permission.RoleNormal), Status: &valid},
		&entity.TenantModelProvider{ID: "team-provider", UserID: owner, TenantID: owner, ProviderName: "OpenAI"},
		&entity.TenantModelInstance{ID: "team-instance", ProviderID: "team-provider", InstanceName: "default", APIKey: "test-key", Status: "active", Extra: "{}"},
		&entity.TenantModel{ID: modelID, ProviderID: "team-provider", InstanceID: "team-instance", ModelName: "text-embedding-3-small", ModelType: int(entity.ModelTypeEmbedding), Status: "active"},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("seed %T: %v", row, err)
		}
	}
	for _, tenant := range []string{member, owner} {
		if err := testsupport.PrepareEnterprisePermissionFixture(db, tenant, member, owner); err != nil {
			t.Fatalf("prepare permissions for %s: %v", tenant, err)
		}
	}
	installRetrievalServices(t, service.NewMetadataServiceForTest(dao.NewKnowledgebaseDAO(), emptyMetadataStore{}))
	runContext := func(t *testing.T, canvas entity.UserCanvas) context.Context {
		state := runtime.NewCanvasState("run", "session")
		state.Sys["canvas_id"] = canvas.ID
		state.Sys["user_id"] = canvas.UserID
		state.Sys["tenant_id"] = *canvas.TenantID
		return permission.WithIdentity(runtime.WithState(t.Context(), state), canvas.UserID, *canvas.TenantID)
	}

	// A manual filter that matches no documents still resolves the configured
	// embedding model, then exits without a chunk search or a provider call.
	params := map[string]any{
		"kb_ids": []any{dataset.ID}, "retrieval_from": "dataset", "empty_response": "No matching chunks.",
		"meta_data_filter": map[string]any{
			"method": "manual", "logic": "and",
			"manual": []any{map[string]any{"key": "author", "op": "=", "value": "nobody"}},
		},
	}
	node, err := component.New("Retrieval", params)
	if err != nil {
		t.Fatal(err)
	}
	built, err := agenttool.BuildByName("retrieval", params)
	if err != nil {
		t.Fatal(err)
	}
	tool := built.(*agenttool.RetrievalTool)
	const toolArguments = `{"query":"benefits"}`

	t.Run("retrieval_node", func(t *testing.T) {
		out, err := node.Invoke(runContext(t, canvas), db, map[string]any{"query": "benefits"})
		if err != nil {
			t.Fatalf("Retrieval node: %v", err)
		}
		if out["formalized_content"] != "No matching chunks." {
			t.Fatalf("Retrieval node output = %v", out)
		}
	})
	for _, tc := range []struct {
		name   string
		canvas entity.UserCanvas
	}{
		{"agent_tool", canvas},
		{"same_tenant", teamCanvas},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, err := tool.InvokableRun(runContext(t, tc.canvas), toolArguments)
			if err != nil || !strings.Contains(out, `"formalized_content":"No matching chunks."`) {
				t.Fatalf("Retrieval tool: %s, %v", out, err)
			}
		})
	}
	t.Run("private_dataset", func(t *testing.T) {
		if err := db.Model(&dataset).Update("permission", entity.TenantPermissionMe).Error; err != nil {
			t.Fatal(err)
		}
		if _, err := tool.InvokableRun(runContext(t, canvas), toolArguments); !errors.Is(err, permission.ErrPermissionDenied) {
			t.Fatalf("Retrieval tool error = %v, want permission denied", err)
		}
	})
}

type emptyMetadataStore struct{ engine.DocEngine }

func (emptyMetadataStore) SearchMetadata(context.Context, *types.SearchMetadataRequest) (*types.SearchMetadataResult, error) {
	return &types.SearchMetadataResult{}, nil
}

func installRetrievalServices(t *testing.T, metadata *service.MetadataService) {
	t.Helper()
	retrieval := runtime.GetRetrievalService()
	memory := runtime.GetMemoryRetrievalService()
	grep := runtime.GetGrepService()
	bm25 := runtime.GetBm25Service()
	kg := agentic_rag.GetKgService()
	t.Cleanup(func() {
		runtime.SetRetrievalService(retrieval)
		runtime.SetMemoryRetrievalService(memory)
		runtime.SetGrepService(grep)
		runtime.SetBm25Service(bm25)
		agentic_rag.SetKgService(kg)
	})
	InitializeRetrievalServices(metadata, service.NewMemoryService(nil, nil), service.NewModelFactory())
}

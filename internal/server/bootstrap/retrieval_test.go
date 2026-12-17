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
	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/engine"
	"ragflow/internal/engine/types"
	"ragflow/internal/entity"
	"ragflow/internal/permission"
	"ragflow/internal/permission/testsupport"
	"ragflow/internal/service"
	"ragflow/internal/testutil"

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
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{Logger: testutil.NewDBLogger()})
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
	member, owner := "member", "dataset-owner"
	modelOwner, modelTenant := "model-owner", "model-team"
	valid := string(entity.StatusValid)
	modelID, localModelID := "shared-embedding", "local-embedding"
	modelName := "text-embedding-3-small"
	legacyModelRef := modelName + "@default@OpenAI"
	dataset := entity.Knowledgebase{
		ID: "team-dataset", TenantID: owner, CreatedBy: owner, Name: "Team knowledge",
		Permission: string(entity.TenantPermissionMe), Status: &valid, TenantEmbdID: &modelID,
		EmbdID: legacyModelRef,
	}
	canvasTenant := member
	if common.GetRAGFlowType() == common.EnterpriseEdition {
		// Enterprise dataset grants are scoped to the workflow's active tenant.
		canvasTenant = owner
	}
	canvas := entity.UserCanvas{ID: "workflow", UserID: member, TenantID: &canvasTenant, Permission: string(entity.TenantPermissionMe)}
	teamCanvas := entity.UserCanvas{ID: "team-workflow", UserID: owner, TenantID: &owner, Permission: string(entity.TenantPermissionMe)}
	for _, row := range []any{
		&canvas, &teamCanvas, &dataset,
		&entity.UserTenant{ID: "member-owner", UserID: member, TenantID: member, Role: string(permission.RoleOwner), Status: &valid},
		&entity.UserTenant{ID: "team-owner", UserID: owner, TenantID: owner, Role: string(permission.RoleOwner), Status: &valid, TenantEmbdID: &localModelID},
		&entity.UserTenant{ID: "team-member", UserID: member, TenantID: owner, Role: string(permission.RoleNormal), Status: &valid},
		&entity.UserTenant{ID: "model-owner", UserID: modelOwner, TenantID: modelTenant, Role: string(permission.RoleOwner), Status: &valid},
		&entity.UserTenant{ID: "model-member", UserID: member, TenantID: modelTenant, Role: string(permission.RoleNormal), Status: &valid},
		&entity.TenantModelProvider{ID: "model-provider", UserID: modelOwner, TenantID: modelTenant, ProviderName: "OpenAI"},
		&entity.TenantModelInstance{ID: "model-instance", ProviderID: "model-provider", InstanceName: "default", APIKey: "test-key", Status: "active", Extra: "{}"},
		&entity.TenantModel{ID: modelID, ProviderID: "model-provider", InstanceID: "model-instance", ModelName: modelName, ModelType: int(entity.ModelTypeEmbedding), Status: "active"},
		&entity.TenantModelProvider{ID: "dataset-provider", UserID: owner, TenantID: owner, ProviderName: "OpenAI"},
		&entity.TenantModelInstance{ID: "dataset-instance", ProviderID: "dataset-provider", InstanceName: "default", APIKey: "test-key", Status: "active", Extra: "{}"},
		&entity.TenantModel{ID: localModelID, ProviderID: "dataset-provider", InstanceID: "dataset-instance", ModelName: modelName, ModelType: int(entity.ModelTypeEmbedding), Status: "active"},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("seed %T: %v", row, err)
		}
	}
	for tenant, members := range map[string][]string{
		owner:       {owner, member},
		modelTenant: {modelOwner, member},
	} {
		if err := testsupport.PrepareEnterprisePermissionFixture(db, tenant, members...); err != nil {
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

	setDatasetEmbedding := func(t *testing.T, id *string, ref string) {
		t.Helper()
		if err := db.Model(&dataset).Updates(map[string]any{"tenant_embd_id": id, "embd_id": ref}).Error; err != nil {
			t.Fatal(err)
		}
	}
	checkRetrieval := func(t *testing.T, canvas entity.UserCanvas, wantErr error, modelError bool) {
		t.Helper()
		checkError := func(t *testing.T, err error) {
			t.Helper()
			if !errors.Is(err, wantErr) || (modelError && !strings.Contains(err.Error(), "resolve embedding model")) {
				t.Fatalf("retrieval error = %v, want %v (model error: %t)", err, wantErr, modelError)
			}
		}
		t.Run("retrieval_node", func(t *testing.T) {
			out, err := node.Invoke(runContext(t, canvas), db, map[string]any{"query": "benefits"})
			checkError(t, err)
			if wantErr == nil && out["formalized_content"] != "No matching chunks." {
				t.Fatalf("Retrieval node output = %v", out)
			}
		})
		t.Run("agent_tool", func(t *testing.T) {
			out, err := tool.InvokableRun(runContext(t, canvas), toolArguments)
			checkError(t, err)
			if wantErr == nil && !strings.Contains(out, `"formalized_content":"No matching chunks."`) {
				t.Fatalf("Retrieval tool output = %s", out)
			}
		})
	}

	t.Run("denied_dataset_but_authorized_model", func(t *testing.T) {
		checkRetrieval(t, canvas, permission.ErrPermissionDenied, false)
	})
	if err := db.Model(&dataset).Update("permission", entity.TenantPermissionTeam).Error; err != nil {
		t.Fatal(err)
	}
	if err := testsupport.GrantTestResourcePermission(db, owner, "kb", dataset.ID, member, "read"); err != nil {
		t.Fatal(err)
	}
	t.Run("authorized_dataset_and_model", func(t *testing.T) {
		checkRetrieval(t, canvas, nil, false)
	})
	t.Run("authorized_dataset_but_denied_model", func(t *testing.T) {
		// The dataset owner may read the dataset but is not a member of the
		// model tenant. The matching legacy name must not provide a fallback.
		checkRetrieval(t, teamCanvas, permission.ErrMembershipNotFound, true)
	})
	t.Run("missing_saved_model", func(t *testing.T) {
		missingModelID := "missing-model"
		setDatasetEmbedding(t, &missingModelID, legacyModelRef)
		checkRetrieval(t, canvas, gorm.ErrRecordNotFound, true)
	})
	t.Run("saved_id_in_embd_id", func(t *testing.T) {
		setDatasetEmbedding(t, nil, modelID)
		checkRetrieval(t, canvas, nil, false)
	})
	t.Run("legacy_composite_name", func(t *testing.T) {
		setDatasetEmbedding(t, nil, legacyModelRef)
		checkRetrieval(t, canvas, nil, false)
	})
	t.Run("same_tenant", func(t *testing.T) {
		setDatasetEmbedding(t, &localModelID, legacyModelRef)
		checkRetrieval(t, teamCanvas, nil, false)
	})
	t.Run("default_when_dataset_has_no_embedding", func(t *testing.T) {
		setDatasetEmbedding(t, nil, "")
		checkRetrieval(t, teamCanvas, nil, false)
	})
}

type emptyMetadataStore struct{ engine.DocEngine }

func (emptyMetadataStore) GetType() string { return string(engine.EngineElasticsearch) }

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

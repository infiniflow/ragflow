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
	"testing"

	"ragflow/internal/dao"
	"ragflow/internal/engine"
	"ragflow/internal/entity"
)

func TestMemoryResponsesResolveAuthoritativeModelIDsToDisplayNames(t *testing.T) {
	setupMemoryMessageTestDB(t)

	const (
		tenantID   = "display-tenant"
		userID     = "display-tenant"
		providerID = "display-provider"
		instanceID = "display-instance"
		llmRowID1  = "tenant-llm-1"
		llmRowID2  = "tenant-llm-2"
		llmRef1    = "gpt-4o@default@OpenAI"
		llmRef2    = "gpt-4o-mini@default@OpenAI"
		builtinRef = "BAAI/bge-small-en-v1.5@Local@Builtin"
	)

	if err := dao.DB.Create(&entity.TenantModelProvider{
		ID: providerID, UserID: userID, ProviderName: "OpenAI", TenantID: tenantID,
	}).Error; err != nil {
		t.Fatalf("seed provider: %v", err)
	}
	if err := dao.DB.Create(&entity.TenantModelInstance{
		ID: instanceID, InstanceName: "default", ProviderID: providerID, APIKey: "test-key", Status: "active",
	}).Error; err != nil {
		t.Fatalf("seed instance: %v", err)
	}
	for _, row := range []struct{ id, modelName string }{
		{llmRowID1, "gpt-4o"},
		{llmRowID2, "gpt-4o-mini"},
	} {
		if err := dao.DB.Create(&entity.TenantModel{
			ID: row.id, ModelName: row.modelName, ProviderID: providerID, InstanceID: instanceID,
			ModelType: int(entity.ModelTypeChat), Status: "active",
		}).Error; err != nil {
			t.Fatalf("seed model %s: %v", row.id, err)
		}
	}

	ctx := serviceTestContext(t, userID, tenantID)
	svc := NewMemoryService(dao.DB, engine.Get())

	created, err := svc.CreateMemory(ctx, &CreateMemoryRequest{
		Name:       "display-name-memory",
		MemoryType: []string{"memory_facts"},
		EmbdID:     builtinRef,
		LLMID:      llmRef1,
	})
	if err != nil {
		t.Fatalf("CreateMemory error = %v", err)
	}
	if created.LLMID != llmRef1 {
		t.Fatalf("create response llm_id = %q, want caller reference %q", created.LLMID, llmRef1)
	}
	if created.EmbdID != builtinRef {
		t.Fatalf("create response embd_id = %q, want builtin reference %q", created.EmbdID, builtinRef)
	}

	stored, err := dao.NewMemoryDAO().GetByID(t.Context(), dao.DB, created.ID)
	if err != nil {
		t.Fatalf("get created memory: %v", err)
	}
	if stored.LLMID != llmRowID1 {
		t.Fatalf("stored llm_id = %q, want authoritative row id %q", stored.LLMID, llmRowID1)
	}
	if stored.Temperature != 0.1 || created.Temperature != 0.1 {
		t.Fatalf("stored temperature %g, response %g, want 0.1", stored.Temperature, created.Temperature)
	}
	if want := int64(dao.MemoryTypeRaw | dao.MemoryTypeFacts); stored.MemoryType != want {
		t.Fatalf("stored memory type = %d, want %d (raw + facts)", stored.MemoryType, want)
	}
	if stored.TenantLLMID == nil || *stored.TenantLLMID != llmRowID1 {
		t.Fatalf("stored tenant_llm_id = %v, want %q", stored.TenantLLMID, llmRowID1)
	}

	cfg, err := svc.GetMemoryConfig(ctx, created.ID)
	if err != nil {
		t.Fatalf("GetMemoryConfig error = %v", err)
	}
	if cfg.LLMID != llmRef1 {
		t.Fatalf("config response llm_id = %q, want caller reference %q", cfg.LLMID, llmRef1)
	}

	nextLLM := llmRef2
	updated, err := svc.UpdateMemory(ctx, created.ID, &UpdateMemoryRequest{LLMID: &nextLLM})
	if err != nil {
		t.Fatalf("UpdateMemory error = %v", err)
	}
	if updated.LLMID != llmRef2 {
		t.Fatalf("update response llm_id = %q, want caller reference %q", updated.LLMID, llmRef2)
	}
	stored, err = dao.NewMemoryDAO().GetByID(t.Context(), dao.DB, created.ID)
	if err != nil {
		t.Fatalf("get updated memory: %v", err)
	}
	if stored.LLMID != llmRowID2 {
		t.Fatalf("stored llm_id after update = %q, want authoritative row id %q", stored.LLMID, llmRowID2)
	}
}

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

//go:build !ee

package service

import (
	"testing"

	"ragflow/internal/dao"
	"ragflow/internal/engine"
	"ragflow/internal/entity"
)

func TestUpdateMemoryTeamMemberResolvesTenantVisibleOwnerModel(t *testing.T) {
	setupMemoryMessageTestDB(t)

	status := "1"
	if err := dao.DB.Create(&entity.Memory{
		ID: "mem-model", Name: "Shared model memory", TenantID: "owner-1", MemoryType: dao.MemoryTypeRaw,
		StorageType: "table", EmbdID: "old-embd", LLMID: "old-llm",
		Permissions: string(entity.TenantPermissionTeam), MemorySize: MemorySizeLimit,
	}).Error; err != nil {
		t.Fatalf("seed memory: %v", err)
	}
	if err := dao.DB.Create(&entity.UserTenant{
		ID: "ut-model", UserID: "member-1", TenantID: "owner-1", Role: "normal", InvitedBy: "owner-1", Status: &status,
	}).Error; err != nil {
		t.Fatalf("seed user tenant: %v", err)
	}
	ctx := serviceTestContext(t, "member-1", "owner-1", "owner-1")
	grantServiceTestResource(t, "owner-1", "memory", "mem-model", "member-1", testResourcePermissionRead|testResourcePermissionWrite)

	for _, row := range []struct {
		providerID string
		userID     string
		tenantID   string
		modelID    string
	}{
		{providerID: "provider-owner", userID: "owner-1", tenantID: "owner-1", modelID: "tenant-llm-owner"},
		{providerID: "provider-member", userID: "member-1", tenantID: "member-1", modelID: "tenant-llm-member"},
	} {
		if err := dao.DB.Create(&entity.TenantModelProvider{ID: row.providerID, UserID: row.userID, ProviderName: "OpenAI", TenantID: row.tenantID}).Error; err != nil {
			t.Fatalf("seed provider %s: %v", row.providerID, err)
		}
		instanceID := row.providerID + "-default"
		if err := dao.DB.Create(&entity.TenantModelInstance{ID: instanceID, InstanceName: "default", ProviderID: row.providerID, APIKey: "test-key", Status: "active"}).Error; err != nil {
			t.Fatalf("seed instance %s: %v", instanceID, err)
		}
		if err := dao.DB.Create(&entity.TenantModel{
			ID: row.modelID, ModelName: "gpt-4o", ProviderID: row.providerID, InstanceID: instanceID,
			ModelType: int(entity.ModelTypeChat), Status: "active",
		}).Error; err != nil {
			t.Fatalf("seed model %s: %v", row.modelID, err)
		}
	}

	llmID := "gpt-4o@default@OpenAI"
	if _, err := NewMemoryService(dao.DB, engine.Get()).UpdateMemory(ctx, "mem-model", &UpdateMemoryRequest{LLMID: &llmID}); err != nil {
		t.Fatalf("UpdateMemory model error = %v", err)
	}
	updated, err := dao.NewMemoryDAO().GetByID(t.Context(), dao.DB, "mem-model")
	if err != nil {
		t.Fatalf("get updated memory: %v", err)
	}
	if updated.TenantLLMID == nil || *updated.TenantLLMID != "tenant-llm-owner" {
		t.Fatalf("tenant_llm_id = %v, want owner-tenant model tenant-llm-owner", updated.TenantLLMID)
	}
	if updated.LLMID != *updated.TenantLLMID {
		t.Fatalf("llm_id = %q, want authoritative resolved id %q", updated.LLMID, *updated.TenantLLMID)
	}
}

// A round-tripped update sends both llm_id/embd_id (still a composite display
// name) and the paired tenant_*_id (the resolved row id). The authoritative
// *_id columns must be written from the paired id, not from the composite,
// otherwise the memory looks like its model changed and later saves are
// rejected with "can't update [embd_id] when memory isn't empty".
func TestUpdateMemoryRoundTripPairedIDsStayResolved(t *testing.T) {
	setupMemoryMessageTestDB(t)

	status := "1"
	if err := dao.DB.Create(&entity.Memory{
		ID: "mem-paired", Name: "Paired model memory", TenantID: "owner-1", MemoryType: dao.MemoryTypeRaw,
		StorageType: "table", EmbdID: "resolved-embd", LLMID: "resolved-llm",
		TenantEmbdID: ptrString("resolved-embd"), TenantLLMID: ptrString("resolved-llm"),
		Permissions: string(entity.TenantPermissionTeam), MemorySize: MemorySizeLimit,
	}).Error; err != nil {
		t.Fatalf("seed memory: %v", err)
	}
	if err := dao.DB.Create(&entity.UserTenant{
		ID: "ut-paired", UserID: "owner-1", TenantID: "owner-1", Role: "owner", InvitedBy: "owner-1", Status: &status,
	}).Error; err != nil {
		t.Fatalf("seed user tenant: %v", err)
	}
	if err := dao.DB.Create(&entity.TenantModelProvider{ID: "provider-paired", UserID: "owner-1", ProviderName: "OpenAI", TenantID: "owner-1"}).Error; err != nil {
		t.Fatalf("seed provider: %v", err)
	}
	if err := dao.DB.Create(&entity.TenantModelInstance{ID: "instance-paired", InstanceName: "default", ProviderID: "provider-paired", APIKey: "test-key", Status: "active"}).Error; err != nil {
		t.Fatalf("seed instance: %v", err)
	}
	for _, row := range []struct {
		id        string
		modelName string
		modelType entity.ModelType
	}{
		{id: "resolved-llm", modelName: "gpt-4o", modelType: entity.ModelTypeChat},
		{id: "resolved-embd", modelName: "text-embedding", modelType: entity.ModelTypeEmbedding},
	} {
		if err := dao.DB.Create(&entity.TenantModel{
			ID: row.id, ModelName: row.modelName, ProviderID: "provider-paired", InstanceID: "instance-paired",
			ModelType: int(row.modelType), Status: "active",
		}).Error; err != nil {
			t.Fatalf("seed model %s: %v", row.id, err)
		}
	}

	ctx := serviceTestContext(t, "owner-1", "owner-1", "owner-1")

	compositeLLM := "gpt-4o@default@OpenAI"
	resolvedLLM := "resolved-llm"
	compositeEmbd := "text-embedding@default@OpenAI"
	resolvedEmbd := "resolved-embd"
	if _, err := NewMemoryService(dao.DB, engine.Get()).UpdateMemory(ctx, "mem-paired", &UpdateMemoryRequest{
		LLMID:        &compositeLLM,
		TenantLLMID:  &resolvedLLM,
		EmbdID:       &compositeEmbd,
		TenantEmbdID: &resolvedEmbd,
	}); err != nil {
		t.Fatalf("UpdateMemory paired-ID error = %v", err)
	}
	updated, err := dao.NewMemoryDAO().GetByID(t.Context(), dao.DB, "mem-paired")
	if err != nil {
		t.Fatalf("get updated memory: %v", err)
	}
	if updated.LLMID != resolvedLLM || updated.TenantLLMID == nil || *updated.TenantLLMID != resolvedLLM {
		t.Fatalf("llm_id=%q tenant_llm_id=%v, want both %q", updated.LLMID, updated.TenantLLMID, resolvedLLM)
	}
	if updated.EmbdID != resolvedEmbd || updated.TenantEmbdID == nil || *updated.TenantEmbdID != resolvedEmbd {
		t.Fatalf("embd_id=%q tenant_embd_id=%v, want both %q", updated.EmbdID, updated.TenantEmbdID, resolvedEmbd)
	}
}

func ptrString(s string) *string { return &s }

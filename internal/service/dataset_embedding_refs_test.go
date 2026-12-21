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

	"ragflow/internal/common"
	"ragflow/internal/entity"
)

// Regression for upgraded datasets whose authoritative embd_id and legacy
// tenant_embd_id disagree. NewDatasetEmbeddingModel must resolve strictly from
// the authoritative column; the paired legacy value must never win.
func TestDatasetEmbeddingModelUsesAuthoritativeIDWhenPairedIDsDiffer(t *testing.T) {
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	seedModelProviderServiceScope(t, db)
	if err := db.Create(&entity.TenantModel{
		ID: "embd-authoritative", ProviderID: "provider-1", InstanceID: "instance-1",
		ModelName: "text-embedding-3-small", ModelType: int(entity.ModelTypeEmbedding), Status: "active",
	}).Error; err != nil {
		t.Fatalf("seed authoritative embedding model: %v", err)
	}

	// The legacy paired column carries a different (stale) row id.
	stale := "embd-stale"
	ctx := serviceTestContext(t, "user-1", "user-1")
	model, err := NewModelFactory().NewDatasetEmbeddingModel(ctx, &entity.Knowledgebase{
		TenantID: "user-1", EmbdID: "embd-authoritative", TenantEmbdID: &stale,
	})
	if err != nil {
		t.Fatalf("NewDatasetEmbeddingModel with differing paired ids: %v", err)
	}
	info := model.Info()
	if info == nil || info.Name != "text-embedding-3-small" {
		t.Fatalf("resolved model = %+v, want the authoritative text-embedding-3-small", info)
	}
}

// Regression for bare TEI model names stored in the authoritative embd_id.
// Such a reference has no tenant_model row; it must resolve through the
// builtin path instead of being looked up as a row id. This is the failure
// that removing the builtin check in NewDatasetEmbeddingModel introduced.
func TestDatasetEmbeddingModelResolvesBuiltinBareName(t *testing.T) {
	t.Setenv(common.EnvComposeProfiles, "tei-embedding")
	t.Setenv(common.EnvTEIModel, "BAAI/bge-m3")

	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	seedModelProviderServiceScope(t, db)

	ctx := serviceTestContext(t, "user-1", "user-1")
	model, err := NewModelFactory().NewDatasetEmbeddingModel(ctx, &entity.Knowledgebase{
		TenantID: "user-1", EmbdID: "BAAI/bge-m3",
	})
	if err != nil {
		t.Fatalf("NewDatasetEmbeddingModel bare builtin name: %v", err)
	}
	info := model.Info()
	if info == nil || info.Name != "BAAI/bge-m3" || info.ProviderName != "Builtin" {
		t.Fatalf("resolved model = %+v, want builtin BAAI/bge-m3", info)
	}
}

// A builtin composite name can be longer than the 35-char tenant_*_id columns
// (e.g. "BAAI/bge-small-en-v1.5@Local@Builtin"). It has no tenant_model row, so
// the authoritative embd_id keeps the full reference and tenant_embd_id stays
// NULL. Dual-writing the composite into tenant_embd_id overflowed the column on
// MySQL (Error 1406) and broke default-model selection.
func TestSetModelSettingsBuiltinEmbeddingLeavesTenantIDNull(t *testing.T) {
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	seedModelProviderServiceScope(t, db)
	ctx := serviceTestContext(t, "user-1", "user-1")

	const longBuiltinRef = "BAAI/bge-small-en-v1.5@Local@Builtin"
	code, err := NewUserTenantService().SetModelSettings(ctx, &SetModelSettingsRequest{
		DefaultModel: &DefaultModelSelection{ModelType: "embedding", ModelID: longBuiltinRef},
	})
	if err != nil || code != common.CodeSuccess {
		t.Fatalf("SetModelSettings(embedding, %q): code=%v err=%v", longBuiltinRef, code, err)
	}

	var saved entity.UserTenant
	if err := db.Where("id = ?", "user-tenant-1").Take(&saved).Error; err != nil {
		t.Fatal(err)
	}
	if saved.EmbdID != longBuiltinRef {
		t.Errorf("stored embd_id = %q, want the full builtin reference %q", saved.EmbdID, longBuiltinRef)
	}
	if saved.TenantEmbdID != nil {
		t.Errorf("stored tenant_embd_id = %q, want NULL for a builtin model", *saved.TenantEmbdID)
	}
}

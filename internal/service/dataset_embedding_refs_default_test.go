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
	"strings"
	"testing"

	"ragflow/internal/common"
	"ragflow/internal/entity"
)

// A gp- reference in the authoritative embd_id must be preserved as a group
// reference (not mistaken for a tenant_model row id). The community edition
// rejects model groups at resolution, but the error must be the group error —
// never a "row id not found" error, which would mean the reference was mangled.
func TestDatasetEmbeddingModelKeepsGroupReference(t *testing.T) {
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	seedModelProviderServiceScope(t, db)

	ctx := serviceTestContext(t, "user-1", "user-1")
	_, err := NewModelFactory().NewDatasetEmbeddingModel(ctx, &entity.Knowledgebase{
		TenantID: "user-1", EmbdID: common.GroupModelRefPrefix + "11111111111111111111111111111111",
	})
	if err == nil {
		t.Fatal("community edition must reject a group reference, got success")
	}
	if !strings.Contains(err.Error(), "model group") && !strings.Contains(err.Error(), "not supported") {
		t.Fatalf("error = %v, want a model-group resolution error, not a row-id lookup failure", err)
	}
}

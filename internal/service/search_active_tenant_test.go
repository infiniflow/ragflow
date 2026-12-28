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

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/permission"
)

func TestPrepareCompletionKeepsActiveTenantIdentity(t *testing.T) {
	setupSearchServiceTestDB(t)
	ctx := serviceTestContext(t, "user-1", "team-1")
	status := string(entity.StatusValid)
	if err := dao.DB.Create(&entity.UserTenant{
		ID: "team-owner", UserID: "team-1", TenantID: "team-1", Role: string(permission.RoleOwner), Status: &status,
	}).Error; err != nil {
		t.Fatalf("create tenant owner membership: %v", err)
	}
	if err := dao.DB.Create(&entity.Knowledgebase{
		ID: "kb-1", TenantID: "team-1", CreatedBy: "user-1", Name: "dataset", Permission: "team", Status: &status,
	}).Error; err != nil {
		t.Fatalf("create dataset: %v", err)
	}
	if err := dao.DB.Create(&entity.Search{
		ID: "search-1", TenantID: "team-1", CreatedBy: "user-1", Name: "search",
		SearchConfig: entity.JSONMap{"kb_ids": []interface{}{"kb-1"}}, Status: &status,
	}).Error; err != nil {
		t.Fatalf("create search: %v", err)
	}

	_, plan, code, err := NewSearchService().PrepareCompletion(ctx, "search-1", &SearchCompletionsRequest{Question: "question"})
	if err != nil {
		t.Fatalf("PrepareCompletion() error = %v", err)
	}
	if code != common.CodeSuccess {
		t.Fatalf("PrepareCompletion() code = %v, want success", code)
	}
	if plan.TenantID != "team-1" {
		t.Fatalf("TenantID = %q, want team-1", plan.TenantID)
	}
}

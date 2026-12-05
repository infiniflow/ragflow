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
	"errors"
	"testing"

	"ragflow/internal/entity"
	"ragflow/internal/permission"
)

func TestListSavedGroupsForAccessUserRequiresTenantMembership(t *testing.T) {
	db := setupCompilationGroupTestDB(t)
	if err := db.AutoMigrate(&entity.UserTenant{}); err != nil {
		t.Fatalf("migrate user tenant: %v", err)
	}
	svc := NewCompilationTemplateGroupService()
	ctx := permission.WithIdentity(t.Context(), "member-user", "current-tenant")

	valid := string(entity.StatusValid)
	if err := db.Create(&entity.CompilationTemplateGroup{
		ID: "group-1", UserID: "owner-user", TenantID: "owner-tenant", Name: "Owner group", Scope: groupScopeDataset, Status: &valid,
	}).Error; err != nil {
		t.Fatalf("seed group: %v", err)
	}

	if _, _, err := svc.listSavedGroupsForAccessUser(ctx, "owner-tenant", "", "", nil); !errors.Is(err, permission.ErrMembershipNotFound) {
		t.Fatalf("list without membership error = %v, want %v", err, permission.ErrMembershipNotFound)
	}

	if err := db.Create(&entity.UserTenant{
		ID: "membership-1", UserID: "member-user", TenantID: "owner-tenant", Role: "normal", Status: &valid,
	}).Error; err != nil {
		t.Fatalf("seed membership: %v", err)
	}
	_, groups, err := svc.listSavedGroupsForAccessUser(ctx, "owner-tenant", "", "", nil)
	if err != nil {
		t.Fatalf("list with membership: %v", err)
	}
	if len(groups) != 1 || groups[0].ID != "group-1" {
		t.Fatalf("groups = %#v, want group-1", groups)
	}
}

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

//go:build !enterprise

package permission

import (
	"context"
	"net/url"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"ragflow/internal/entity"
	"ragflow/internal/testutil"
)

func TestDatabaseCheckerScopesChatChannelsToTenantMembers(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+url.QueryEscape(t.Name())+"?mode=memory&cache=shared"), &gorm.Config{Logger: testutil.NewDBLogger()})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&entity.ChatChannel{}, &entity.UserTenant{}); err != nil {
		t.Fatalf("migrate chat-channel permission tables: %v", err)
	}

	valid := "1"
	channels := []entity.ChatChannel{
		{ID: "team-channel", TenantID: "tenant-a", Name: "team", Channel: "slack", Config: entity.JSONMap{}, Status: 1},
		{ID: "inactive-channel", TenantID: "tenant-a", Name: "inactive", Channel: "slack", Config: entity.JSONMap{}, Status: 1},
		{ID: "other-channel", TenantID: "tenant-b", Name: "other", Channel: "slack", Config: entity.JSONMap{}, Status: 1},
	}
	if err := db.Create(&channels).Error; err != nil {
		t.Fatalf("create chat channels: %v", err)
	}
	if err := db.Model(&entity.ChatChannel{}).Where("id = ?", "inactive-channel").Update("status", 0).Error; err != nil {
		t.Fatalf("deactivate chat channel: %v", err)
	}
	if err := db.Create(&entity.UserTenant{
		ID: "membership-a", UserID: "member-a", TenantID: "tenant-a", Role: string(RoleNormal), Status: &valid,
	}).Error; err != nil {
		t.Fatalf("create tenant membership: %v", err)
	}

	checker := newCommunityDatabaseChecker(db)
	member := permissionTestIdentity{UserID: "member-a"}
	for _, operation := range []Operation{OperationRead, OperationUpdate, OperationDelete, OperationUse} {
		if err := checker.CheckResource(WithIdentity(context.Background(), member.UserID, member.TenantID), ResourceRef{Kind: ResourceKindChatChannel, ID: "team-channel"}, operation); err != nil {
			t.Errorf("member cannot %s team channel: %v", operation, err)
		}
	}
	if err := checker.CheckResource(WithIdentity(context.Background(), member.UserID, member.TenantID), ResourceRef{Kind: ResourceKindChatChannel, ID: "other-channel"}, OperationRead); err != ErrPermissionDenied {
		t.Errorf("cross-tenant access error = %v, want %v", err, ErrPermissionDenied)
	}
	if err := checker.CheckResource(WithIdentity(context.Background(), member.UserID, member.TenantID), ResourceRef{Kind: ResourceKindChatChannel, ID: "inactive-channel"}, OperationRead); err != nil {
		t.Errorf("inactive channel should remain manageable: %v", err)
	}

	scope, err := checker.Scope(WithIdentity(context.Background(), member.UserID, member.TenantID), ScopeQuery{Kind: ResourceKindChatChannel, Operation: OperationRead})
	if err != nil {
		t.Fatalf("scope chat channels: %v", err)
	}
	if scope.Mode != ScopeIDs || len(scope.ResourceIDs) != 2 {
		t.Fatalf("chat-channel scope = %+v, want both tenant channels", scope)
	}
}

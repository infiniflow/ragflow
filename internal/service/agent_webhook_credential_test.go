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

//go:build !desktop

package service

import (
	"errors"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"ragflow/internal/entity"
	"ragflow/internal/permission"
	"ragflow/internal/permission/testsupport"
	"ragflow/internal/testutil"
)

func TestAgentWebhookCredentialUsesBoundPrincipalAndCanBeRotated(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: testutil.NewDBLogger(), TranslateError: true})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&entity.UserTenant{}, &entity.UserCanvas{}, &entity.AgentWebhookCredential{}); err != nil {
		t.Fatalf("migrate webhook credential tables: %v", err)
	}

	joined := entity.TenantMembershipStatusJoined
	tenantID := "tenant-1"
	if err := db.Create(&entity.UserTenant{
		ID: "membership-1", UserID: "caller-1", TenantID: tenantID, Role: "normal", Status: &joined,
	}).Error; err != nil {
		t.Fatalf("seed tenant membership: %v", err)
	}
	canvas := &entity.UserCanvas{
		ID: "canvas-1", UserID: "owner-1", TenantID: &tenantID,
		Permission: string(entity.TenantPermissionTeam), CanvasCategory: "agent_canvas",
	}
	if err := db.Create(canvas).Error; err != nil {
		t.Fatalf("seed canvas: %v", err)
	}
	if err := testsupport.PrepareEnterprisePermissionFixture(db, tenantID, "caller-1", "owner-1"); err != nil {
		t.Fatalf("prepare webhook permission fixture: %v", err)
	}

	svc := NewAgentWebhookCredentialService(db)
	ctx := permission.WithIdentity(t.Context(), "caller-1", tenantID)
	firstToken, err := svc.Issue(ctx, canvas)
	if err != nil {
		t.Fatalf("issue credential: %v", err)
	}
	if len(firstToken) != 43 {
		t.Fatalf("credential length = %d, want 43-character base64url token", len(firstToken))
	}
	var stored entity.AgentWebhookCredential
	if err := db.Where("canvas_id = ? AND user_id = ?", canvas.ID, "caller-1").Take(&stored).Error; err != nil {
		t.Fatalf("load stored credential: %v", err)
	}
	if stored.TokenHash == firstToken || len(stored.TokenHash) != 64 {
		t.Fatalf("stored hash = %q, raw token must not be stored", stored.TokenHash)
	}

	resolved, err := svc.Resolve(ctx, canvas.ID, firstToken)
	if err != nil {
		t.Fatalf("resolve credential: %v", err)
	}
	if resolved.UserID != "caller-1" || resolved.TenantID != tenantID {
		t.Fatalf("resolved principal = (%q, %q), want (caller-1, %q)", resolved.UserID, resolved.TenantID, tenantID)
	}

	secondToken, err := svc.Issue(ctx, canvas)
	if err != nil {
		t.Fatalf("rotate credential: %v", err)
	}
	if secondToken == firstToken {
		t.Fatal("rotating a credential returned the same token")
	}
	if _, err := svc.Resolve(ctx, canvas.ID, firstToken); !errors.Is(err, ErrInvalidAgentWebhookCredential) {
		t.Fatalf("old token resolution error = %v, want invalid credential", err)
	}
	if _, err := svc.Resolve(ctx, canvas.ID, secondToken); err != nil {
		t.Fatalf("resolve rotated token: %v", err)
	}
	if _, err := svc.Resolve(ctx, "different-canvas", secondToken); !errors.Is(err, ErrInvalidAgentWebhookCredential) {
		t.Fatalf("credential used for another canvas error = %v, want invalid credential", err)
	}
	var revokeErr error
	if db.Migrator().HasTable("permission") {
		revokeErr = db.Table("permission").
			Where("tenant_id = ? AND resource_type = ? AND resource_id = ? AND member_id = ?", tenantID, "canvas", canvas.ID, "membership-1").
			Update("status", entity.StatusInvalid).Error
	} else {
		revokeErr = db.Model(&entity.UserCanvas{}).Where("id = ?", canvas.ID).
			Update("permission", string(entity.TenantPermissionMe)).Error
	}
	if revokeErr != nil {
		t.Fatalf("revoke caller canvas permission: %v", revokeErr)
	}
	if _, err := svc.Resolve(ctx, canvas.ID, secondToken); !errors.Is(err, ErrInvalidAgentWebhookCredential) {
		t.Fatalf("revoked run permission error = %v, want invalid credential", err)
	}

	removed := entity.TenantMembershipStatusRemoved
	if err := db.Model(&entity.UserTenant{}).Where("user_id = ? AND tenant_id = ?", "caller-1", tenantID).Update("status", removed).Error; err != nil {
		t.Fatalf("remove caller membership: %v", err)
	}
	if _, err := svc.Resolve(ctx, canvas.ID, secondToken); !errors.Is(err, ErrInvalidAgentWebhookCredential) {
		t.Fatalf("removed member token resolution error = %v, want invalid credential", err)
	}
	if err := svc.Revoke(permission.WithIdentity(t.Context(), "", ""), canvas.ID); !errors.Is(err, permission.ErrUnauthenticated) {
		t.Fatalf("revoke without authenticated user error = %v, want unauthenticated", err)
	}
	if err := db.Model(&entity.UserTenant{}).Where("user_id = ? AND tenant_id = ?", "caller-1", tenantID).Update("status", joined).Error; err != nil {
		t.Fatalf("restore caller membership for credential revocation: %v", err)
	}
	if err := svc.Revoke(ctx, canvas.ID); err != nil {
		t.Fatalf("revoke credential: %v", err)
	}
	if err := svc.Revoke(ctx, canvas.ID); err != nil {
		t.Fatalf("repeat revoke: %v", err)
	}
	if _, err := svc.Resolve(ctx, canvas.ID, secondToken); !errors.Is(err, ErrInvalidAgentWebhookCredential) {
		t.Fatalf("revoked token resolution error = %v, want invalid credential", err)
	}
}

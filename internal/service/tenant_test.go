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
	"context"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/entity/models"
	"ragflow/internal/permission"
	"ragflow/internal/testutil"
)

func setupTenantPermissionTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{Logger: testutil.NewDBLogger(), TranslateError: true})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(append([]interface{}{&entity.UserTenant{}, &entity.User{}}, permissionChangeLogTestModels()...)...); err != nil {
		t.Fatalf("migrate tenant permission table: %v", err)
	}
	originalDB := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = originalDB })
	return db
}

func seedTenantMembership(t *testing.T, db *gorm.DB, id, userID, tenantID, role string) {
	t.Helper()
	status := "1"
	if err := db.Create(&entity.UserTenant{
		ID: id, UserID: userID, TenantID: tenantID, Role: role, Status: &status,
	}).Error; err != nil {
		t.Fatalf("seed membership: %v", err)
	}
}

func TestGetTenantListReturnsTenantName(t *testing.T) {
	db := setupTenantPermissionTestDB(t)
	if err := db.AutoMigrate(&entity.Tenant{}); err != nil {
		t.Fatal(err)
	}
	name := "Organization name"
	if err := db.Create(&[]entity.Tenant{{ID: "user-one", Name: &name}, {ID: "independent-tenant", Name: &name}, {ID: "unnamed-tenant"}}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&entity.User{ID: "user-one", Nickname: "Account nickname", Email: "owner@example.com"}).Error; err != nil {
		t.Fatal(err)
	}
	seedTenantMembership(t, db, "personal", "user-one", "user-one", "owner")
	seedTenantMembership(t, db, "joined", "user-one", "independent-tenant", "normal")
	seedTenantMembership(t, db, "unnamed", "user-one", "unnamed-tenant", "normal")
	list, err := NewTenantService().GetTenantList(permission.WithIdentity(t.Context(), "user-one", "user-one"))
	if err != nil || len(list) != 3 {
		t.Fatalf("list tenants: got %v, err %v", list, err)
	}
	byID := make(map[string]*TenantListItem)
	for _, tenant := range list {
		byID[tenant.TenantID] = tenant
	}
	if tenant := byID["user-one"]; tenant == nil || tenant.TenantName != name || tenant.Nickname != "Account nickname" {
		t.Fatalf("personal tenant: %+v", tenant)
	}
	if tenant := byID["independent-tenant"]; tenant == nil || tenant.TenantName != name {
		t.Fatalf("independent tenant: %+v", tenant)
	}
	if tenant := byID["unnamed-tenant"]; tenant == nil || tenant.TenantName != "" {
		t.Fatalf("unnamed tenant: %+v", tenant)
	}
}

// tenantServiceFor builds a TenantService and the identity context of userID
// in tenantID, the arrangement shared by the membership tests.
func tenantServiceFor(t *testing.T, userID, tenantID string) (*TenantService, context.Context) {
	t.Helper()
	s := &TenantService{userTenantDAO: dao.NewUserTenantDAO()}
	return s, permission.WithIdentity(t.Context(), userID, tenantID)
}

// requireMembershipStatus reads the membership row by id and asserts its status.
func requireMembershipStatus(t *testing.T, db *gorm.DB, id, want string) entity.UserTenant {
	t.Helper()
	var membership entity.UserTenant
	if err := db.Where("id = ?", id).Take(&membership).Error; err != nil {
		t.Fatalf("read membership %s: %v", id, err)
	}
	if membership.Status == nil || *membership.Status != want {
		t.Fatalf("membership status = %v, want %s", membership.Status, want)
	}
	return membership
}

// TestAddMemberAuthCheck verifies that a non-owner is denied by tenant policy.
func TestAddMemberAuthCheck(t *testing.T) {
	db := setupTenantPermissionTestDB(t)
	seedTenantMembership(t, db, "member", "user-abc", "tenant-xyz", "normal")
	seedTenantMembership(t, db, "owner", "owner-user", "tenant-xyz", "owner")
	s := &TenantService{userTenantDAO: dao.NewUserTenantDAO()}
	ctx := permission.WithIdentity(t.Context(), "user-abc", "tenant-xyz")
	_, code, err := s.AddMember(ctx, "tenant-xyz", &AddMemberRequest{Email: "a@b.com"})
	if err == nil {
		t.Fatal("expected error for non-owner, got nil")
	}
	if code != common.CodeForbidden {
		t.Errorf("expected CodeForbidden, got %v", code)
	}
}

// TestAddMemberEmailRequired verifies owner authorization runs before payload validation.
func TestAddMemberEmailRequired(t *testing.T) {
	db := setupTenantPermissionTestDB(t)
	seedTenantMembership(t, db, "owner", "owner-user", "tenant-xyz", "owner")
	s, ctx := tenantServiceFor(t, "owner-user", "tenant-xyz")
	_, code, err := s.AddMember(ctx, "tenant-xyz", &AddMemberRequest{Email: ""})
	if err == nil {
		t.Fatal("expected error for empty email, got nil")
	}
	if code != common.CodeArgumentError {
		t.Errorf("expected CodeArgumentError, got %v", code)
	}
}

// TestRemoveMemberAuthCheck verifies that a user outside the tenant is denied.
func TestRemoveMemberAuthCheck(t *testing.T) {
	db := setupTenantPermissionTestDB(t)
	seedTenantMembership(t, db, "owner", "owner-user", "tenant-xyz", "owner")
	s := &TenantService{userTenantDAO: dao.NewUserTenantDAO()}
	ctx := permission.WithIdentity(t.Context(), "user-abc", "tenant-xyz")
	code, err := s.RemoveMember(ctx, "tenant-xyz", "user-def")
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if code != common.CodeForbidden {
		t.Errorf("expected CodeForbidden, got %v", code)
	}
}

// TestRemoveMemberSelfAllowed verifies a tenant member can remove their own membership.
func TestRemoveMemberSelfAllowed(t *testing.T) {
	db := setupTenantPermissionTestDB(t)
	seedTenantMembership(t, db, "member", "user-abc", "tenant-xyz", "normal")
	s, ctx := tenantServiceFor(t, "user-abc", "tenant-xyz")
	code, err := s.RemoveMember(ctx, "tenant-xyz", "user-abc")
	if code != common.CodeSuccess {
		t.Errorf("expected CodeSuccess, got %v: %v", code, err)
	}
	if err != nil {
		t.Fatalf("self-removal failed: %v", err)
	}
	var membership entity.UserTenant
	if err := db.Where("user_id = ? AND tenant_id = ?", "user-abc", "tenant-xyz").Take(&membership).Error; err != nil {
		t.Fatalf("read self-membership after leaving: %v", err)
	}
	if membership.Status == nil || *membership.Status != entity.TenantMembershipStatusLeft {
		t.Fatalf("self-membership after leaving = %+v, want left status", membership)
	}
}

func TestDeclineOwnTenantInviteAllowed(t *testing.T) {
	db := setupTenantPermissionTestDB(t)
	status := entity.TenantMembershipStatusInvited
	if err := db.Create(&entity.UserTenant{ID: "invite", UserID: "invitee-user", TenantID: "tenant-xyz", Status: &status}).Error; err != nil {
		t.Fatalf("seed pending invitation: %v", err)
	}
	s := &TenantService{userTenantDAO: dao.NewUserTenantDAO()}

	code, err := s.RemoveMember(permission.WithIdentity(t.Context(), "invitee-user", "tenant-xyz"), "tenant-xyz", "invitee-user")
	if err != nil || code != common.CodeSuccess {
		t.Fatalf("RemoveMember(invitation self-decline) = (%v, %v), want success", code, err)
	}
	var membership entity.UserTenant
	if err := db.Where("user_id = ? AND tenant_id = ?", "invitee-user", "tenant-xyz").Take(&membership).Error; err != nil {
		t.Fatalf("read declined invitation: %v", err)
	}
	if membership.Status == nil || *membership.Status != entity.TenantMembershipStatusRejected || membership.Role != "" {
		t.Fatalf("declined invitation = %+v, want rejected status and empty role", membership)
	}
}

func TestRemoveMemberCannotRemoveTenantOwner(t *testing.T) {
	db := setupTenantPermissionTestDB(t)
	seedTenantMembership(t, db, "owner", "owner-user", "tenant-xyz", "owner")
	s := &TenantService{userTenantDAO: dao.NewUserTenantDAO()}

	code, err := s.RemoveMember(permission.WithIdentity(t.Context(), "owner-user", "tenant-xyz"), "tenant-xyz", "owner-user")
	if err == nil || code != common.CodeArgumentError {
		t.Fatalf("RemoveMember(owner) = (%v, %v), want argument error", code, err)
	}
}

// TestAcceptInviteAuthCheck verifies that AcceptInvite fails when DAO is not initialized.
func TestAcceptInviteAuthCheck(t *testing.T) {
	s := &TenantService{}
	// nil userTenantDAO: nil guard returns CodeServerError.
	ctx := t.Context()
	code, err := s.AcceptInvite(ctx, "tenant-xyz")
	if err == nil {
		t.Fatal("expected error when userTenantDAO is nil, got nil")
	}
	if code != common.CodeServerError {
		t.Errorf("expected CodeServerError (DAO not initialized), got %v", code)
	}
}

// TestTenantRoleConstants verifies the role string values match the Python enums.
func TestTenantRoleConstants(t *testing.T) {
	cases := map[string]string{
		TenantRoleOwner:  "owner",
		TenantRoleNormal: "normal",
		TenantRoleAdmin:  "admin",
	}
	for got, want := range cases {
		if got != want {
			t.Errorf("role constant = %q, want %q", got, want)
		}
	}
}

// TestSetModelSettings_WithModelID verifies that model IDs resolve to canonical references
// and are persisted on the caller's active tenant membership.
func TestSetModelSettings_WithModelID(t *testing.T) {
	// 1. Setup SQLite in-memory DB
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{
		Logger:         testutil.NewDBLogger(),
		TranslateError: true,
	})
	if err != nil {
		t.Fatalf("failed to open sqlite: %v", err)
	}

	err = models.InitProviderManager("../../conf/models")
	if err != nil {
		t.Fatalf("failed to init provider manager: %v", err)
	}

	// 2. Migrate tables
	err = db.AutoMigrate(
		&entity.Tenant{},
		&entity.TenantModelProvider{},
		&entity.TenantModelInstance{},
		&entity.TenantModel{},
		&entity.UserTenant{},
	)
	if err != nil {
		t.Fatalf("failed to auto migrate: %v", err)
	}

	// Swap dao.DB for the test
	origDB := dao.DB
	dao.DB = db
	defer func() { dao.DB = origDB }()

	// 3. Insert mock data
	tenantID := "tenant-123"
	userID := "user-123"
	statusVal := "1"

	// Insert UserTenant
	err = db.Create(&entity.UserTenant{
		ID:       "ut-1",
		UserID:   userID,
		TenantID: tenantID,
		Role:     "owner",
		Status:   &statusVal,
	}).Error
	if err != nil {
		t.Fatalf("failed to create user tenant: %v", err)
	}

	// Insert Tenant
	err = db.Create(&entity.Tenant{ID: tenantID, Status: &statusVal}).Error
	if err != nil {
		t.Fatalf("failed to create tenant: %v", err)
	}

	// Insert Provider
	providerID := "provider-1"
	err = db.Create(&entity.TenantModelProvider{
		ID:           providerID,
		TenantID:     tenantID,
		UserID:       userID,
		ProviderName: "OpenAI",
	}).Error
	if err != nil {
		t.Fatalf("failed to create provider: %v", err)
	}

	// Insert Dummy Instance (associated with the model record)
	err = db.Create(&entity.TenantModelInstance{
		ID:           "instance-dummy",
		ProviderID:   providerID,
		InstanceName: "dummy",
	}).Error
	if err != nil {
		t.Fatalf("failed to create dummy instance: %v", err)
	}

	// Insert Model pointing to instance-dummy
	modelID := "model-1"
	err = db.Create(&entity.TenantModel{
		ID:         modelID,
		ModelName:  "gpt-4o",
		ProviderID: providerID,
		InstanceID: "instance-dummy",
		ModelType:  int(entity.ModelTypeChat),
		Status:     "active",
	}).Error
	if err != nil {
		t.Fatalf("failed to create model: %v", err)
	}

	// 4. Run the unified Tenant model settings path.
	s := NewUserTenantService()
	ctx := serviceTestContext(t, userID, tenantID)
	code, err := s.SetModelSettings(ctx, &SetModelSettingsRequest{
		DefaultModel: &DefaultModelSelection{ModelType: "chat", ModelID: modelID},
	})
	if err != nil || code != common.CodeSuccess {
		t.Fatalf("SetModelSettings() = (%v, %v), want success", code, err)
	}

	// Verify the default is stored on the user's owner membership.
	var membership entity.UserTenant
	err = db.Where("id = ?", "ut-1").First(&membership).Error
	if err != nil {
		t.Fatalf("failed to retrieve owner membership: %v", err)
	}

	// The owner membership now stores the resolved row id in both the
	// authoritative llm_id and the dual-written tenant_llm_id column.
	if membership.LLMID != modelID {
		t.Errorf("expected owner default LLM to be %q, got %q", modelID, membership.LLMID)
	}
	if membership.TenantLLMID == nil || *membership.TenantLLMID != modelID {
		t.Errorf("expected owner tenant_llm_id to be %q, got %v", modelID, membership.TenantLLMID)
	}
}

// seedLegacyLeftMembership seeds a membership row carrying status "5", the
// legacy TenantMembershipStatusLeft value written by releases before Left was
// merged into Removed ("0") with no data migration for existing rows.
func seedLegacyLeftMembership(t *testing.T, db *gorm.DB, id, userID, tenantID string) {
	t.Helper()
	legacyLeft := "5"
	if err := db.Create(&entity.UserTenant{ID: id, UserID: userID, TenantID: tenantID, Status: &legacyLeft}).Error; err != nil {
		t.Fatalf("seed legacy left membership: %v", err)
	}
}

// TestAddMemberReinviteLegacyLeftStatus verifies re-inviting a member whose
// row carries the legacy left status succeeds instead of hitting the
// unsupported-status conflict.
func TestAddMemberReinviteLegacyLeftStatus(t *testing.T) {
	db := setupTenantPermissionTestDB(t)
	if err := db.Create(&entity.User{ID: "invitee-user", Nickname: "invitee", Email: "invitee@example.com"}).Error; err != nil {
		t.Fatalf("seed invitee: %v", err)
	}
	seedLegacyLeftMembership(t, db, "member", "invitee-user", "tenant-xyz")
	seedTenantMembership(t, db, "owner", "owner-user", "tenant-xyz", "owner")
	s, ctx := tenantServiceFor(t, "owner-user", "tenant-xyz")
	_, code, err := s.AddMember(ctx, "tenant-xyz", &AddMemberRequest{Email: "invitee@example.com"})
	if code != common.CodeSuccess || err != nil {
		t.Fatalf("re-invite legacy left member: code=%v err=%v", code, err)
	}
	membership := requireMembershipStatus(t, db, "member", entity.TenantMembershipStatusInvited)
	if membership.Role != "" {
		t.Errorf("membership role = %q, want empty on re-invite", membership.Role)
	}
}

// TestRemoveMemberSelfLegacyLeftIdempotent verifies self-removal on a row
// carrying the legacy left status stays a no-op success instead of failing
// with "no active Tenant membership or invitation".
func TestRemoveMemberSelfLegacyLeftIdempotent(t *testing.T) {
	db := setupTenantPermissionTestDB(t)
	seedLegacyLeftMembership(t, db, "member", "user-abc", "tenant-xyz")
	s, ctx := tenantServiceFor(t, "user-abc", "tenant-xyz")
	code, err := s.RemoveMember(ctx, "tenant-xyz", "user-abc")
	if code != common.CodeSuccess || err != nil {
		t.Fatalf("self-removal on legacy left row: code=%v err=%v", code, err)
	}
	requireMembershipStatus(t, db, "member", "5")
}

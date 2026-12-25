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
	"encoding/json"
	"strings"
	"testing"

	"gorm.io/gorm"

	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/permission"
)

func TestCreateAPIKeyStoresUserAndTenantContext(t *testing.T) {
	ctx := permission.WithIdentity(t.Context(), "user-1", "tenant-1")
	db := setupServiceTestDB(t)
	if err := db.AutoMigrate(&entity.APIToken{}, &entity.UserTenant{}, &entity.SystemSettings{}); err != nil {
		t.Fatalf("failed to migrate api_token and user_tenant: %v", err)
	}
	if err := db.Create(&entity.User{ID: "user-1", Email: "user-1@example.com", Nickname: "user-1"}).Error; err != nil {
		t.Fatalf("failed to create API key owner: %v", err)
	}
	if err := db.Create(&entity.Tenant{ID: "tenant-1", ParserIDs: ""}).Error; err != nil {
		t.Fatalf("failed to create Tenant: %v", err)
	}
	status := entity.TenantMembershipStatusJoined
	if err := db.Create(&entity.UserTenant{ID: "membership-1", UserID: "user-1", TenantID: "tenant-1", Role: "owner", Status: &status}).Error; err != nil {
		t.Fatalf("failed to create Tenant membership: %v", err)
	}
	pushServiceDB(t, db)

	key, err := (&SystemService{}).CreateAPIKey(ctx, &CreateAPIKeyRequest{})
	if err != nil {
		t.Fatalf("CreateAPIKey() error = %v", err)
	}
	if key.UserID != "user-1" || key.TenantID != "tenant-1" {
		t.Fatalf("CreateAPIKey() context = (%q, %q), want (user-1, tenant-1)", key.UserID, key.TenantID)
	}

	stored, err := dao.NewAPITokenDAO().GetByAPIToken(ctx, dao.DB, key.Token)
	if err != nil {
		t.Fatalf("GetByAPIToken() error = %v", err)
	}
	if stored == nil || stored.UserID == nil || *stored.UserID != "user-1" || stored.TenantID != "tenant-1" {
		t.Fatalf("stored API token context = %+v, want user-1 in tenant-1", stored)
	}
}

// TestMaskAPIToken pins the masking contract for the api_keys list leak fix
// (#20555): the masked form must never echo the body of the token, must keep
// the four-character prefix/suffix pair for realistic ragflow tokens, and
// must collapse empty secrets and anything a 4+4 split would fully reveal
// (eight characters or fewer) to constants, so a no-record field stays
// distinguishable from a masked one.
func TestMaskAPIToken(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{name: "empty stays empty", in: "", want: ""},
		{name: "one char is too short, never echoed", in: "x", want: "***"},
		{name: "seven chars is too short, never echoed", in: "abcdefg", want: "***"},
		{name: "eight chars would be fully revealed by a 4+4 split, collapse", in: "abcdefgh", want: "***"},
		{name: "nine chars exposes exactly 4+4", in: "abcdefghi", want: "abcd***fghi"},
		{name: "ragflow token keeps the ragf prefix and tail", in: "ragflow-AbCdEfGhIjKlMnOpQrStUvWxYz012345", want: "ragf***2345"},
		{name: "raw 32-char secret exposes only ends", in: "0123456789abcdef0123456789abcdef", want: "0123***cdef"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := maskAPIToken(c.in); got != c.want {
				t.Errorf("maskAPIToken(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}

// createAPITokenRow stores one API token for userID in tenantID.
func createAPITokenRow(t *testing.T, db *gorm.DB, tenantID, userID, token string, beta *string) {
	t.Helper()

	row := &entity.APIToken{
		TenantID: tenantID,
		UserID:   &userID,
		Token:    token,
		Beta:     beta,
	}
	if err := db.Create(row).Error; err != nil {
		t.Fatalf("failed to create api token: %v", err)
	}
}

// TestListAPIKeysMasksToken is the regression test for #20555: the list
// endpoint must never echo the full credential, while CreateAPIKey's
// one-time full-token response remains the copy-to-clipboard source. The
// stored row is untouched — masking happens only at response build time —
// and a beta-less legacy row still gets its lazily backfilled beta in full,
// because this list response is the only place that backfilled value is
// ever revealed.
func TestListAPIKeysMasksToken(t *testing.T) {
	db := setupServiceTestDB(t)
	if err := db.AutoMigrate(&entity.APIToken{}); err != nil {
		t.Fatalf("failed to migrate api_token: %v", err)
	}
	pushServiceDB(t, db)

	fullToken := "ragflow-ZxYwVuTsRqPoNmLkJiHgFeDcBa9876543210"
	existingBeta := "beta0123456789abcdef0123456789abcdef"
	// ListAPIKeys reads the caller from the context and returns only that
	// caller's keys, so both rows belong to user-1.
	createAPITokenRow(t, db, "tenant-1", "user-1", fullToken, &existingBeta)
	// A legacy row with no beta exercises the lazy-backfill path under masking.
	createAPITokenRow(t, db, "tenant-1", "user-1", "ragflow-legacy0123456789abcdefghij", nil)

	svc := NewSystemService()
	keys, err := svc.ListAPIKeys(serviceTestContext(t, "user-1", "tenant-1"))
	if err != nil {
		t.Fatalf("ListAPIKeys: %v", err)
	}
	if len(keys) != 2 {
		t.Fatalf("got %d keys, want 2", len(keys))
	}

	for _, key := range keys {
		if key.Token == fullToken || key.Token == "ragflow-legacy0123456789abcdefghij" {
			t.Errorf("list response echoes the full token %q", key.Token)
		}
		if !strings.Contains(key.Token, "***") {
			t.Errorf("token %q is not masked", key.Token)
		}
	}
	if want := "ragf***3210"; keys[0].Token != want {
		t.Errorf("masked token = %q, want %q", keys[0].Token, want)
	}

	if keys[0].Beta == nil || *keys[0].Beta != existingBeta {
		t.Errorf("existing beta = %v, want the stored value untouched", keys[0].Beta)
	}
	if keys[1].Beta == nil || *keys[1].Beta == "" {
		t.Error("legacy row did not get a backfilled beta in the response")
	}

	var stored entity.APIToken
	if err := db.Where("token = ?", fullToken).First(&stored).Error; err != nil {
		t.Fatalf("read back stored row: %v", err)
	}
	if stored.Token != fullToken {
		t.Errorf("stored token = %q, want the original %q (masking must not write back)", stored.Token, fullToken)
	}
}

// listAPIKeyRows serializes ListAPIKeys through JSON so these tests pin the
// wire contract the web and CLI clients consume, independently of the
// concrete response struct fields.
func listAPIKeyRows(t *testing.T, svc *SystemService, ctx context.Context) []map[string]interface{} {
	t.Helper()

	keys, err := svc.ListAPIKeys(ctx)
	if err != nil {
		t.Fatalf("ListAPIKeys: %v", err)
	}
	payload, err := json.Marshal(keys)
	if err != nil {
		t.Fatalf("marshal ListAPIKeys response: %v", err)
	}
	var rows []map[string]interface{}
	if err := json.Unmarshal(payload, &rows); err != nil {
		t.Fatalf("unmarshal ListAPIKeys response: %v", err)
	}
	return rows
}

func TestListAPIKeysIdentifierDeletesTheSelectedKey(t *testing.T) {
	db := setupServiceTestDB(t)
	if err := db.AutoMigrate(&entity.APIToken{}); err != nil {
		t.Fatalf("failed to migrate api_token: %v", err)
	}
	pushServiceDB(t, db)

	fullToken := "ragflow-ZxYwVuTsRqPoNmLkJiHgFeDcBa9876543210"
	createAPITokenRow(t, db, "tenant-1", "user-1", fullToken, nil)
	svc := NewSystemService()
	ctx := serviceTestContext(t, "user-1", "tenant-1")

	rows := listAPIKeyRows(t, svc, ctx)
	if len(rows) != 1 {
		t.Fatalf("got %d listed keys, want 1", len(rows))
	}
	keyID, ok := rows[0]["key_id"].(string)
	if !ok || keyID == "" {
		t.Fatalf("list response missing non-secret key_id: %v", rows[0])
	}
	if keyID == fullToken || strings.Contains(keyID, "ragflow-") {
		t.Fatalf("key_id %q must not expose the token", keyID)
	}
	if token, _ := rows[0]["token"].(string); token != "ragf***3210" {
		t.Fatalf("listed token = %q, want masked ragf***3210", token)
	}

	if err := svc.DeleteAPIKey(ctx, keyID); err != nil {
		t.Fatalf("DeleteAPIKey(key_id) error = %v", err)
	}
	var count int64
	if err := db.Model(&entity.APIToken{}).Where("token = ?", fullToken).Count(&count).Error; err != nil {
		t.Fatalf("count api_token rows: %v", err)
	}
	if count != 0 {
		t.Fatalf("key %s remained after deleting by key_id", keyID)
	}
}

func TestDeleteAPIKeyRejectsMaskedToken(t *testing.T) {
	db := setupServiceTestDB(t)
	if err := db.AutoMigrate(&entity.APIToken{}); err != nil {
		t.Fatalf("failed to migrate api_token: %v", err)
	}
	pushServiceDB(t, db)

	fullToken := "ragflow-ZxYwVuTsRqPoNmLkJiHgFeDcBa9876543210"
	createAPITokenRow(t, db, "tenant-1", "user-1", fullToken, nil)
	svc := NewSystemService()
	ctx := serviceTestContext(t, "user-1", "tenant-1")

	masked, _ := listAPIKeyRows(t, svc, ctx)[0]["token"].(string)
	if masked == "" || masked == fullToken {
		t.Fatalf("listed token = %q, want masked value", masked)
	}
	if err := svc.DeleteAPIKey(ctx, masked); err == nil {
		t.Fatal("DeleteAPIKey(masked token) = nil, want an error")
	}
	var count int64
	if err := db.Model(&entity.APIToken{}).Where("token = ?", fullToken).Count(&count).Error; err != nil {
		t.Fatalf("count api_token rows: %v", err)
	}
	if count != 1 {
		t.Fatalf("masked delete must leave the active key in place, count = %d", count)
	}
}

func TestDeleteAPIKeyUnknownIdentifierReturnsError(t *testing.T) {
	db := setupServiceTestDB(t)
	if err := db.AutoMigrate(&entity.APIToken{}); err != nil {
		t.Fatalf("failed to migrate api_token: %v", err)
	}
	pushServiceDB(t, db)

	createAPITokenRow(t, db, "tenant-1", "user-1", "ragflow-ZxYwVuTsRqPoNmLkJiHgFeDcBa9876543210", nil)
	svc := NewSystemService()
	ctx := serviceTestContext(t, "user-1", "tenant-1")

	if err := svc.DeleteAPIKey(ctx, "0000000000000000000000000000000000000000000000000000000000000000"); err == nil {
		t.Fatal("DeleteAPIKey(unknown key_id) = nil, want an error")
	}
	var count int64
	if err := db.Model(&entity.APIToken{}).Count(&count).Error; err != nil {
		t.Fatalf("count api_token rows: %v", err)
	}
	if count != 1 {
		t.Fatalf("unknown delete removed rows, count = %d", count)
	}
}

func TestDeleteAPIKeyStillAcceptsFullToken(t *testing.T) {
	db := setupServiceTestDB(t)
	if err := db.AutoMigrate(&entity.APIToken{}); err != nil {
		t.Fatalf("failed to migrate api_token: %v", err)
	}
	pushServiceDB(t, db)

	fullToken := "ragflow-ZxYwVuTsRqPoNmLkJiHgFeDcBa9876543210"
	createAPITokenRow(t, db, "tenant-1", "user-1", fullToken, nil)
	svc := NewSystemService()
	ctx := serviceTestContext(t, "user-1", "tenant-1")

	if err := svc.DeleteAPIKey(ctx, fullToken); err != nil {
		t.Fatalf("DeleteAPIKey(full token) error = %v", err)
	}
	var count int64
	if err := db.Model(&entity.APIToken{}).Where("token = ?", fullToken).Count(&count).Error; err != nil {
		t.Fatalf("count api_token rows: %v", err)
	}
	if count != 0 {
		t.Fatal("full-token delete no longer removes the key")
	}
}

func TestDeleteAPIKeyIdentifierIsScopedToCaller(t *testing.T) {
	db := setupServiceTestDB(t)
	if err := db.AutoMigrate(&entity.APIToken{}); err != nil {
		t.Fatalf("failed to migrate api_token: %v", err)
	}
	pushServiceDB(t, db)

	ownerToken := "ragflow-OwnerKey0123456789abcdefghijklmnopq"
	createAPITokenRow(t, db, "tenant-1", "user-2", ownerToken, nil)
	svc := NewSystemService()
	ownerCtx := serviceTestContext(t, "user-2", "tenant-1")
	otherCtx := serviceTestContext(t, "user-1", "tenant-1")

	ownerRows := listAPIKeyRows(t, svc, ownerCtx)
	if len(ownerRows) != 1 {
		t.Fatalf("owner listed %d keys, want 1", len(ownerRows))
	}
	keyID, _ := ownerRows[0]["key_id"].(string)
	if keyID == "" {
		t.Fatalf("owner list response missing key_id: %v", ownerRows[0])
	}
	if err := svc.DeleteAPIKey(otherCtx, keyID); err == nil {
		t.Fatal("another user deleted the key by key_id, want an error")
	}
	var count int64
	if err := db.Model(&entity.APIToken{}).Where("token = ?", ownerToken).Count(&count).Error; err != nil {
		t.Fatalf("count api_token rows: %v", err)
	}
	if count != 1 {
		t.Fatalf("cross-user delete removed the owner's key, count = %d", count)
	}
}
